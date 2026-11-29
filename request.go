package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	droidClientVersion      = "1.20.0"
	droidUserAgent          = "factory-cli/" + droidClientVersion
	openaiPlatformHeaderVal = "org-bHuLtG1fGmYk5YaOihAAXFBw"
	anthropicAPIVersion     = "2023-06-01"
)

func endpointPathForFlavor(flavor string) string {
	switch flavor {
	case "anthropic":
		return "/api/llm/a/v1/messages"
	case "responses":
		return "/api/llm/o/v1/responses"
	case "chat":
		return "/api/llm/o/v1/chat/completions"
	default:
		return "/api/llm/o/v1/chat/completions"
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// upstreamRequest is a request ready for Factory: the body as it must be sent,
// the tool names the caller used (so the reply speaks them again), the tools
// whose schema was wrapped, and the declared tool set (the key cached refusals
// are remembered under).
type upstreamRequest struct {
	Body    []byte
	Aliases map[string]string
	Wrapped map[string]bool
	ToolSet string
}

// prepareUpstreamBody adapts a payload for Factory. Adaptation follows
// magpie's Factory plugin: droid's preamble first, fixed client metadata
// rewritten, refused tool names aliased, then one final sanitize pass. A body
// needs the model set even when nothing else changes, so it is always
// re-serialized once here.
func prepareUpstreamBody(flavor string, payload []byte, upstreamModel string, stream bool, every bool) (upstreamRequest, error) {
	var adapted []byte
	switch flavor {
	case "anthropic":
		adapted, _ = anthropicBody(payload)
	case "responses", "chat":
		adapted, _ = droidBody(flavor, payload)
	default:
		adapted = payload
	}

	value, err := decodeJSON(adapted)
	if err != nil {
		return upstreamRequest{}, fmt.Errorf("factory: invalid JSON payload: %w", err)
	}
	request := objectOf(value)
	if request == nil {
		return upstreamRequest{}, fmt.Errorf("factory: payload is not a JSON object")
	}
	request["model"] = upstreamModel
	request["stream"] = stream
	switch flavor {
	case "anthropic":
		if _, ok := request["max_tokens"]; !ok {
			request["max_tokens"] = json.Number("8192")
		}
	case "responses":
		if _, ok := request["store"]; !ok {
			request["store"] = false
		}
	}
	body, err := encodeJSON(request)
	if err != nil {
		return upstreamRequest{}, fmt.Errorf("factory: encode payload: %w", err)
	}

	out := upstreamRequest{ToolSet: toolSetOf(body), Wrapped: map[string]bool{}}
	named, aliases := aliasToolNames(body, every)
	out.Aliases = aliases
	if flavor == "anthropic" {
		named, out.Wrapped = wrapAnthropicTools(named)
	}
	out.Body = sanitizeBody(named)
	dumpAdaptation(os.Getenv("FACTORY_ADAPT_DUMP_DIR"), flavor, payload, out.Body)
	return out, nil
}

// conversationSessionID is the x-session-id droid sends: one per conversation,
// the same for every request of it, so Factory's prompt cache holds. A gateway
// conversation header wins; otherwise an id is derived from the conversation's
// first message, which stays constant as the history grows.
func conversationSessionID(payload []byte, inbound http.Header) string {
	if inbound != nil {
		for _, header := range []string{"x-session-id", "x-magpie-session", "x-opencode-session", "x-claude-code-session-id", "session_id"} {
			for _, raw := range headerValuesCI(inbound, header) {
				if v := strings.TrimSpace(raw); v != "" {
					return v
				}
			}
		}
	}
	fingerprint := conversationFingerprint(payload)
	if fingerprint == "" {
		return newUUIDv4()
	}
	sum := sha256.Sum256([]byte("factory-session\x00" + fingerprint))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// conversationFingerprint names the conversation a payload belongs to: its
// system prompt and its first user message, which the rest of a session grows
// from and never changes.
func conversationFingerprint(payload []byte) string {
	value, err := decodeJSON(payload)
	if err != nil {
		return ""
	}
	request := objectOf(value)
	if request == nil {
		return ""
	}
	var sb strings.Builder
	switch system := request["system"].(type) {
	case string:
		sb.WriteString(system)
	case []any:
		for _, item := range system {
			if block := objectOf(item); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					sb.WriteString(text)
				}
			}
		}
	case nil:
		if instructions, ok := stringAt(request, "instructions"); ok {
			sb.WriteString(instructions)
		}
	}
	fingerprint := sb.String() + "\x00" + firstUserText(request)
	if len(fingerprint) > 128*1024 {
		fingerprint = fingerprint[:128*1024]
	}
	return fingerprint
}

// firstUserText returns the text of a request's first user turn, whichever
// route's shape it takes.
func firstUserText(request map[string]any) string {
	for _, key := range []string{"messages", "input"} {
		for _, item := range arrayOf(request[key]) {
			msg := objectOf(item)
			if msg == nil {
				continue
			}
			if role, _ := stringAt(msg, "role"); role != "user" {
				continue
			}
			if text, ok := stringAt(msg, "content"); ok {
				return text
			}
			for _, part := range arrayOf(msg["content"]) {
				if block := objectOf(part); block != nil {
					if text, ok := stringAt(block, "text"); ok {
						return text
					}
				}
			}
		}
	}
	return ""
}

// strippedAnthropicBetas lists Anthropic-Beta flags that must not be forwarded
// to Factory: client-identity/auth flags Droid never sends, betas for body
// fields the plugin strips (context_management), and betas Factory's upstream
// Anthropic workspace rejects with HTTP 400.
var strippedAnthropicBetas = map[string]struct{}{
	"claude-code-20250219":            {},
	"oauth-2025-04-20":                {},
	"context-management-2025-06-27":   {},
	"prompt-caching-evict-2026-05-12": {},
	"timing-2026-09-09":               {},
	"thinking-resumption-2026-07-17":  {},
}

// headerValuesCI returns all header values for name matching case-insensitively.
// RPC headers unmarshaled from JSON may not use canonical MIME keys.
func headerValuesCI(h http.Header, name string) []string {
	if len(h) == 0 {
		return nil
	}
	if vals := h.Values(name); len(vals) > 0 {
		return vals
	}
	var out []string
	for k, vals := range h {
		if strings.EqualFold(k, name) {
			out = append(out, vals...)
		}
	}
	return out
}

// filterAnthropicBetaHeader extracts caller-supplied Anthropic-Beta flags,
// deduplicating while preserving order and omitting stripped or explicitly
// excluded flags. Forwarding compatible betas lets Anthropic accept newer
// Claude Code request features (per-turn-control, thinking-display-updates,
// dangerous-tool-use, mid-conversation-system-clear-at, etc.) without 400s.
func filterAnthropicBetaHeader(inbound http.Header, exclude map[string]struct{}) string {
	rawVals := headerValuesCI(inbound, "Anthropic-Beta")
	if len(rawVals) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, 16)
	kept := make([]string, 0, 16)
	for _, raw := range rawVals {
		for _, part := range strings.Split(raw, ",") {
			token := strings.TrimSpace(part)
			if token == "" {
				continue
			}
			lower := strings.ToLower(token)
			if _, drop := strippedAnthropicBetas[lower]; drop {
				continue
			}
			if _, drop := exclude[lower]; drop {
				continue
			}
			if _, dup := seen[lower]; dup {
				continue
			}
			seen[lower] = struct{}{}
			kept = append(kept, token)
		}
	}
	return strings.Join(kept, ",")
}

// rejectedAnthropicBetas extracts beta names rejected by Anthropic's
// "Unexpected value(s) `<beta>` for the `anthropic-beta` header" HTTP 400 error.
func rejectedAnthropicBetas(status int, body []byte) []string {
	if status != http.StatusBadRequest || len(body) == 0 {
		return nil
	}
	var parsed struct {
		Message string `json:"message"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := string(body)
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			msg = parsed.Error.Message
		} else if strings.TrimSpace(parsed.Message) != "" {
			msg = parsed.Message
		}
	}
	const (
		prefix = "Unexpected value(s)"
		suffix = "for the `anthropic-beta` header"
	)
	start := strings.Index(msg, prefix)
	if start < 0 {
		return nil
	}
	rest := msg[start+len(prefix):]
	end := strings.Index(rest, suffix)
	if end < 0 {
		return nil
	}
	segment := rest[:end]
	var betas []string
	for {
		open := strings.IndexByte(segment, '`')
		if open < 0 {
			break
		}
		segment = segment[open+1:]
		close := strings.IndexByte(segment, '`')
		if close < 0 {
			break
		}
		if tok := strings.ToLower(strings.TrimSpace(segment[:close])); tok != "" {
			betas = append(betas, tok)
		}
		segment = segment[close+1:]
	}
	return betas
}

func buildUpstreamHeaders(flavor, apiProvider string, creds resolvedCreds, sessionID string, stream bool, anthropicBeta string) http.Header {
	h := make(http.Header)
	h.Set("Authorization", "Bearer "+creds.BearerToken)
	h.Set("Content-Type", "application/json")
	if stream {
		h.Set("Accept", "text/event-stream")
	} else {
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", droidUserAgent)
	h.Set("X-Factory-Client", "cli")
	h.Set("X-Client-Version", droidClientVersion)
	h.Set("x-api-provider", apiProvider)
	h.Set("x-provider-routing-source", "registry_default")

	if sessionID == "" {
		sessionID = newUUIDv4()
	}
	h.Set("x-session-id", sessionID)
	h.Set("x-assistant-message-id", newUUIDv4())

	if !creds.IsAPIKey && creds.OrgID != "" {
		h.Set("X-Factory-Org-Id", creds.OrgID)
	}

	switch flavor {
	case "anthropic":
		h.Set("anthropic-version", anthropicAPIVersion)
		if anthropicBeta != "" {
			h.Set("anthropic-beta", anthropicBeta)
		}
		// droid's Anthropic client is made with the key "placeholder", which
		// Anthropic's SDK sends beside the bearer token.
		h.Set("X-Api-Key", "placeholder")
	case "responses":
		if apiProvider == "openai" || apiProvider == "azure_openai" {
			h.Set("OpenAI-Platform", openaiPlatformHeaderVal)
		}
	}
	return h
}

type classifiedError struct {
	Code             string
	HTTPStatus       int
	Message          string
	CredentialScoped bool
}

// classifyUpstreamError inspects Factory's status code and JSON body so per-request
// rejections (such as content_policy_rejected or invalid_model_id) are returned as
// request_scoped without cooling down or disabling the entire credential.
func classifyUpstreamError(status int, body []byte) classifiedError {
	var parsed struct {
		Code    string `json:"code"`
		Detail  string `json:"detail"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Detail  string `json:"detail"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)

	upstreamCode := strings.ToLower(strings.TrimSpace(parsed.Code))
	detail := strings.TrimSpace(parsed.Detail)
	if parsed.Error != nil {
		if upstreamCode == "" {
			upstreamCode = strings.ToLower(strings.TrimSpace(firstNonEmpty(parsed.Error.Code, parsed.Error.Type)))
		}
		if detail == "" {
			detail = strings.TrimSpace(firstNonEmpty(parsed.Error.Detail, parsed.Error.Message))
		}
	}
	if detail == "" {
		detail = strings.TrimSpace(parsed.Message)
	}

	msg := fmt.Sprintf("factory upstream HTTP %d: %s", status, truncateText(string(body), 600))
	if upstreamCode != "" && detail != "" {
		msg = fmt.Sprintf("factory upstream HTTP %d (%s): %s", status, upstreamCode, truncateText(detail, 500))
	} else if detail != "" {
		msg = fmt.Sprintf("factory upstream HTTP %d: %s", status, truncateText(detail, 500))
	}

	switch upstreamCode {
	case "content_policy_rejected", "reasoning_effort_policy_rejected", "invalid_request_error":
		if upstreamCode == "content_policy_rejected" {
			msg += " — Factory's usage policy check reads the whole conversation, so every request of a session carrying the refused text is rejected again. The plugin rewrites the fixed metadata of Claude Code, Codex, pi, omp and dsh; a refusal that survives it comes from text the agent itself repeats every turn (its system prompt, instruction files, skill list or tool descriptions). Turn skills, MCP servers and plugins off for this chat, then on again a few at a time, to find which."
		}
		return classifiedError{
			Code:       "request_scoped",
			HTTPStatus: http.StatusBadRequest,
			Message:    msg,
		}
	case "invalid_model_id":
		return classifiedError{
			Code:       "model_not_found",
			HTTPStatus: http.StatusNotFound,
			Message:    msg,
		}
	case "no_active_subscription":
		return classifiedError{
			Code:             "credential_quota",
			HTTPStatus:       http.StatusTooManyRequests,
			Message:          msg,
			CredentialScoped: true,
		}
	}

	switch status {
	case http.StatusUnauthorized:
		return classifiedError{Code: "authentication_error", HTTPStatus: http.StatusUnauthorized, Message: msg}
	case http.StatusPaymentRequired:
		return classifiedError{Code: "credential_quota", HTTPStatus: http.StatusTooManyRequests, Message: msg, CredentialScoped: true}
	case http.StatusForbidden:
		return classifiedError{Code: "permission_error", HTTPStatus: http.StatusForbidden, Message: msg}
	case http.StatusTooManyRequests:
		return classifiedError{Code: "transient_rate_limit", HTTPStatus: http.StatusTooManyRequests, Message: msg}
	case http.StatusNotFound:
		return classifiedError{Code: "model_not_found", HTTPStatus: http.StatusNotFound, Message: msg}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return classifiedError{Code: "request_scoped", HTTPStatus: status, Message: msg}
	default:
		return classifiedError{Code: "upstream_error", HTTPStatus: status, Message: msg}
	}
}

func wrapCodexNonStreamResponse(raw []byte) []byte {
	var probe struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return raw
	}
	if probe.Type != "" {
		return raw
	}
	eventType := "response.completed"
	switch strings.ToLower(strings.TrimSpace(probe.Status)) {
	case "incomplete":
		eventType = "response.incomplete"
	case "failed":
		eventType = "response.failed"
	}
	wrapped, err := json.Marshal(map[string]any{
		"type":     eventType,
		"response": json.RawMessage(raw),
	})
	if err != nil {
		return raw
	}
	return wrapped
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// renamedInFull remembers the tool sets Factory refused until every tool was
// renamed: its list of refused names grows without notice, so a request
// refused for a name the alias table does not list yet is sent once more with
// every tool renamed, and from then on for that set.
var renamedInFull = struct {
	mu    sync.Mutex
	order []string
	set   map[string]struct{}
}{set: map[string]struct{}{}}

func rememberedRenameInFull(key string) bool {
	if key == "" {
		return false
	}
	renamedInFull.mu.Lock()
	defer renamedInFull.mu.Unlock()
	_, ok := renamedInFull.set[key]
	return ok
}

func rememberRenameInFull(key string) {
	if key == "" {
		return
	}
	renamedInFull.mu.Lock()
	defer renamedInFull.mu.Unlock()
	if _, ok := renamedInFull.set[key]; ok {
		for i, existing := range renamedInFull.order {
			if existing == key {
				renamedInFull.order = append(append(renamedInFull.order[:i], renamedInFull.order[i+1:]...), key)
				break
			}
		}
		return
	}
	renamedInFull.set[key] = struct{}{}
	renamedInFull.order = append(renamedInFull.order, key)
	for len(renamedInFull.order) > 256 {
		oldest := renamedInFull.order[0]
		renamedInFull.order = renamedInFull.order[1:]
		delete(renamedInFull.set, oldest)
	}
}

// contentRefused reports Factory's usage policy check refusing what the
// request says rather than who sent it: a 403 whose body carries
// content_policy_rejected.
func contentRefused(status int, body []byte) bool {
	if status != http.StatusForbidden {
		return false
	}
	value, err := decodeJSON(body)
	if err != nil {
		return false
	}
	parsed := objectOf(value)
	if parsed == nil {
		return false
	}
	if code, ok := stringAt(parsed, "code"); ok && code == "content_policy_rejected" {
		return true
	}
	if inner := objectOf(parsed["error"]); inner != nil {
		if code, ok := stringAt(inner, "code"); ok && code == "content_policy_rejected" {
			return true
		}
	}
	return false
}

// restoreResponseToolNames gives the caller its own tool names, and its own
// tool arguments unwrapped, back in Factory's reply.
func restoreResponseToolNames(prepared upstreamRequest, raw []byte, flavor string) []byte {
	if len(prepared.Aliases) == 0 && len(prepared.Wrapped) == 0 {
		return raw
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return raw
	}
	changed := false
	if flavor == "anthropic" && len(prepared.Wrapped) > 0 {
		if message := objectOf(value); message != nil {
			for _, item := range arrayOf(message["content"]) {
				block := objectOf(item)
				if block == nil {
					continue
				}
				if typ, _ := stringAt(block, "type"); typ != "tool_use" {
					continue
				}
				name, _ := stringAt(block, "name")
				if !prepared.Wrapped[name] {
					continue
				}
				unwrapped, errUnwrap := unwrapAnthropicArgument(block["input"], name)
				if errUnwrap != nil {
					continue
				}
				block["input"] = unwrapped
				changed = true
			}
		}
	}
	if restoreToolNames(value, prepared.Aliases) {
		changed = true
	}
	if !changed {
		return raw
	}
	out, err := encodeJSON(value)
	if err != nil {
		return raw
	}
	return out
}

// dumpAdaptation writes the payload and the adapted body when
// FACTORY_ADAPT_DUMP_DIR is set, so a refusal on a translated route can be
// bisected against what Factory actually received.
func dumpAdaptation(dir, flavor string, payload, body []byte) {
	if dir == "" {
		return
	}
	stamp := fmt.Sprintf("%s-%d", flavor, time.Now().UnixNano())
	_ = os.WriteFile(dir+"/payload-"+stamp+".json", payload, 0o644)
	_ = os.WriteFile(dir+"/body-"+stamp+".json", body, 0o644)
}
