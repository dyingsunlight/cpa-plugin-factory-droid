package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	droidSystemPromptPrefix = "You are Droid, an AI software engineering agent built by Factory."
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

func prepareUpstreamBody(flavor string, payload []byte, upstreamModel string, stream bool) ([]byte, error) {
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("factory: invalid JSON payload: %w", err)
	}
	if body == nil {
		body = map[string]any{}
	}
	body["model"] = upstreamModel
	body["stream"] = stream

	switch flavor {
	case "anthropic":
		if _, ok := body["max_tokens"]; !ok {
			body["max_tokens"] = 8192
		}
		injectAnthropicSystemPrefix(body)
	case "responses":
		if _, ok := body["store"]; !ok {
			body["store"] = false
		}
		injectResponsesInstructionsPrefix(body)
	case "chat":
		injectChatSystemPrefix(body)
	}

	return json.Marshal(body)
}

func injectAnthropicSystemPrefix(body map[string]any) {
	prefixBlock := map[string]any{
		"type": "text",
		"text": droidSystemPromptPrefix,
	}
	rawSys, exists := body["system"]
	if !exists || rawSys == nil {
		body["system"] = []any{prefixBlock}
		return
	}
	switch s := rawSys.(type) {
	case string:
		if strings.Contains(s, "You are Droid") {
			return
		}
		if strings.TrimSpace(s) == "" {
			body["system"] = []any{prefixBlock}
			return
		}
		body["system"] = []any{
			prefixBlock,
			map[string]any{"type": "text", "text": s},
		}
	case []any:
		for _, item := range s {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok && strings.Contains(txt, "You are Droid") {
					return
				}
			}
		}
		body["system"] = append([]any{prefixBlock}, s...)
	}
}

func injectResponsesInstructionsPrefix(body map[string]any) {
	rawInst, exists := body["instructions"]
	if !exists || rawInst == nil {
		body["instructions"] = droidSystemPromptPrefix
		return
	}
	if s, ok := rawInst.(string); ok {
		if strings.Contains(s, "You are Droid") {
			return
		}
		if strings.TrimSpace(s) == "" {
			body["instructions"] = droidSystemPromptPrefix
			return
		}
		body["instructions"] = droidSystemPromptPrefix + "\n\n" + s
	}
}

func injectChatSystemPrefix(body map[string]any) {
	rawMsgs, ok := body["messages"].([]any)
	if !ok {
		return
	}
	for _, item := range rawMsgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		if role == "system" || role == "developer" {
			if content, ok := m["content"].(string); ok && strings.Contains(content, "You are Droid") {
				return
			}
		}
	}
	// Merge into the leading system message when present so backends requiring a
	// single system message receive a clean message sequence.
	if len(rawMsgs) > 0 {
		if first, ok := rawMsgs[0].(map[string]any); ok {
			role, _ := first["role"].(string)
			if role == "system" {
				if content, ok := first["content"].(string); ok {
					if strings.TrimSpace(content) == "" {
						first["content"] = droidSystemPromptPrefix
					} else {
						first["content"] = droidSystemPromptPrefix + "\n\n" + content
					}
					return
				}
			}
		}
	}
	prefixMsg := map[string]any{
		"role":    "system",
		"content": droidSystemPromptPrefix,
	}
	body["messages"] = append([]any{prefixMsg}, rawMsgs...)
}

func buildUpstreamHeaders(flavor, apiProvider string, creds resolvedCreds, inbound http.Header, stream bool) http.Header {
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

	sessionID := ""
	if inbound != nil {
		sessionID = strings.TrimSpace(inbound.Get("x-session-id"))
	}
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
		ver := ""
		if inbound != nil {
			ver = strings.TrimSpace(inbound.Get("anthropic-version"))
		}
		if ver == "" {
			ver = anthropicAPIVersion
		}
		h.Set("anthropic-version", ver)
		if inbound != nil {
			if beta := strings.TrimSpace(inbound.Get("anthropic-beta")); beta != "" {
				h.Set("anthropic-beta", beta)
			}
		}
	case "responses":
		if apiProvider == "openai" || apiProvider == "azure_openai" {
			h.Set("OpenAI-Platform", openaiPlatformHeaderVal)
		}
		if inbound != nil {
			if beta := strings.TrimSpace(inbound.Get("openai-beta")); beta != "" {
				h.Set("openai-beta", beta)
			}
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
