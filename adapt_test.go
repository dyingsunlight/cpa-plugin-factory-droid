package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The fixtures below are real client requests captured on 2026-11-29 through a
// logging endpoint, so the shapes (and the fixed text Factory refuses in them)
// are the ones Factory sees, not a reconstruction.

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return raw
}

// dumpForProbe writes an adapted body where the upstream probe can pick it up.
func dumpForProbe(t *testing.T, name string, body []byte) {
	t.Helper()
	if dir := os.Getenv("FACTORY_ADAPT_DUMP_DIR"); dir != "" {
		if err := os.WriteFile(dir+"/"+name, body, 0o644); err != nil {
			t.Fatalf("dump %s: %v", name, err)
		}
	}
}

// declaredToolNames lists the tool names a body declares, in order.
func declaredToolNames(t *testing.T, body []byte) []string {
	t.Helper()
	value, err := decodeJSON(body)
	if err != nil {
		t.Fatalf("decode adapted body: %v", err)
	}
	request := objectOf(value)
	var names []string
	for _, item := range arrayOf(request["tools"]) {
		tool := objectOf(item)
		if tool == nil {
			continue
		}
		if name, ok := stringAt(tool, "name"); ok {
			names = append(names, name)
		}
		if fn := objectOf(tool["function"]); fn != nil {
			if name, ok := stringAt(fn, "name"); ok {
				names = append(names, name)
			}
		}
	}
	return names
}

// systemTexts returns the text of every system block of a Messages body.
func systemTexts(t *testing.T, body []byte) []string {
	t.Helper()
	value, err := decodeJSON(body)
	if err != nil {
		t.Fatalf("decode adapted body: %v", err)
	}
	request := objectOf(value)
	var texts []string
	switch system := request["system"].(type) {
	case string:
		texts = append(texts, system)
	case []any:
		for _, item := range system {
			if block := objectOf(item); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					texts = append(texts, text)
				}
			}
		}
	}
	return texts
}

// TestAdaptClaudeCodeRequest adapts a captured Claude Code request and checks
// every adaptation Factory needs: droid's line first, the billing block gone,
// Claude Code's identity, environment and model lines rewritten, and no tool
// declared under a name Factory refuses.
func TestAdaptClaudeCodeRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-request.json")
	prepared, err := prepareUpstreamBody("anthropic", payload, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	dumpForProbe(t, "adapted-anthropic.json", prepared.Body)

	texts := systemTexts(t, prepared.Body)
	if len(texts) == 0 {
		t.Fatal("no system blocks in adapted body")
	}
	if texts[0] != droidLine {
		t.Errorf("first system block = %q, want droid's line", texts[0])
	}
	for _, text := range texts[1:] {
		if strings.HasPrefix(text, billingHeaderPrefix) {
			t.Error("billing header block survived adaptation")
		}
		for _, identity := range claudeIdentities {
			if strings.HasPrefix(text, identity) {
				t.Errorf("Claude Code identity survived adaptation: %q", text[:40])
			}
		}
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"# Runtime context", "The session environment is:", "Current model name: Sonnet 4.5.", "Model ID: claude-sonnet-4-5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "# Environment\n"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("system prompt still carries %q", unwanted)
		}
	}

	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
	wantAliases := map[string]string{"Bash": "Execute", "Write": "Create", "Agent": "Task"}
	byOriginal := map[string]string{}
	for alias, original := range prepared.Aliases {
		byOriginal[original] = alias
	}
	for original, alias := range wantAliases {
		if byOriginal[original] != alias {
			t.Errorf("tool %q aliased to %q, want %q", original, byOriginal[original], alias)
		}
	}
	for _, original := range []string{"NotebookEdit", "EnterPlanMode", "ExitPlanMode", "AskUserQuestion", "EnterWorktree", "ExitWorktree"} {
		if byOriginal[original] == "" {
			t.Errorf("tool %q was not aliased", original)
		}
	}

	value, err := decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	request := objectOf(value)
	if _, has := request["context_management"]; has {
		t.Error("context_management was not stripped")
	}
	if model, _ := stringAt(request, "model"); model != "claude-opus-5-5" {
		t.Errorf("model = %q", model)
	}
	if stream, ok := request["stream"].(bool); !ok || !stream {
		t.Errorf("stream = %v, want true", request["stream"])
	}
}

// TestRestoreClaudeCodeToolNames checks the reply speaks the caller's tool
// names again, so Claude Code runs its own tools rather than droid's.
func TestRestoreClaudeCodeToolNames(t *testing.T) {
	prepared := upstreamRequest{
		Aliases: map[string]string{"Execute": "Bash", "Create": "Write"},
		Wrapped: map[string]bool{},
	}
	reply := []byte(`{"type":"message","content":[{"type":"tool_use","id":"t1","name":"Execute","input":{"command":"ls"}},{"type":"tool_use","id":"t2","name":"Create","input":{"file_path":"/tmp/x"}},{"type":"text","text":"ok"}]}`)
	restored := restoreResponseToolNames(prepared, reply, "anthropic")
	var message struct {
		Content []struct {
			Name string `json:"name"`
		} `json:"content"`
	}
	if err := json.Unmarshal(restored, &message); err != nil {
		t.Fatalf("decode restored reply: %v", err)
	}
	if message.Content[0].Name != "Bash" || message.Content[1].Name != "Write" {
		t.Fatalf("restored names = %q, %q", message.Content[0].Name, message.Content[1].Name)
	}
	if strings.Contains(string(restored), `"Execute"`) {
		t.Error("alias leaked into the reply")
	}
}

// TestRestoreKeepsArgumentsIntact checks a tool call's arguments are the
// model's data and are not rewritten by the name mapping.
func TestRestoreKeepsArgumentsIntact(t *testing.T) {
	prepared := upstreamRequest{Aliases: map[string]string{"Execute": "Bash"}, Wrapped: map[string]bool{}}
	reply := []byte(`{"content":[{"type":"tool_use","name":"Execute","input":{"name":"Execute"}}]}`)
	restored := restoreResponseToolNames(prepared, reply, "anthropic")
	if !strings.Contains(string(restored), `"input":{"name":"Execute"}`) {
		t.Fatalf("arguments were rewritten: %s", restored)
	}
}

// TestChatRouteOpensWithDroidLine checks the chat and Responses routes open
// as droid's own client does and adapt the same fixed phrases.
func TestChatRouteOpensWithDroidLine(t *testing.T) {
	chat := []byte(`{"model":"glm-5.3","messages":[{"role":"system","content":"You are Claude Code, Anthropic's official CLI for Claude."},{"role":"user","content":"hi"}]}`)
	prepared, err := prepareUpstreamBody("chat", chat, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare chat: %v", err)
	}
	dumpForProbe(t, "adapted-chat.json", prepared.Body)
	value, err := decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode chat: %v", err)
	}
	messages := arrayOf(objectOf(value)["messages"])
	first := objectOf(messages[0])
	content, _ := stringAt(first, "content")
	if !strings.HasPrefix(content, droidLine) {
		t.Errorf("chat system message does not open with droid's line: %q", content)
	}
	if strings.Contains(content, "You are Claude Code, Anthropic's official CLI for Claude.") {
		t.Error("Claude Code identity survived in the chat system message")
	}

	responses := []byte(`{"model":"glm-5.3","instructions":"This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.","input":[{"role":"user","content":"hi"}]}`)
	prepared, err = prepareUpstreamBody("responses", responses, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare responses: %v", err)
	}
	dumpForProbe(t, "adapted-responses.json", prepared.Body)
	value, err = decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode responses: %v", err)
	}
	instructions, _ := stringAt(objectOf(value), "instructions")
	if !strings.HasPrefix(instructions, droidLine) {
		t.Errorf("responses instructions do not open with droid's line: %q", instructions)
	}
	if strings.Contains(instructions, compactHeader) {
		t.Error("compaction header survived in the instructions")
	}
}

// TestPrepareIsStable checks a second adaptation pass changes nothing more: the
// plugin re-prepares a payload on the rename-in-full retry.
func TestPrepareIsStable(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-request.json")
	first, err := prepareUpstreamBody("anthropic", payload, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	second, err := prepareUpstreamBody("anthropic", first.Body, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("re-prepare: %v", err)
	}
	if string(first.Body) != string(second.Body) {
		t.Error("adaptation is not idempotent")
	}
	if len(second.Aliases) != 0 {
		t.Errorf("an adapted body still needed aliases: %v", second.Aliases)
	}
}

// TestAdaptChatRouteTranslatedRequest adapts the chat-completions payload CPA
// builds from a Claude Code request: droid sends its system blocks as one
// string joined with "\n", and Factory refuses the same request with a parts
// array (probed 2026-11-29), so the blocks must be joined and Claude Code's
// fixed metadata rewritten.
func TestAdaptChatRouteTranslatedRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-chat-request.json")
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	dumpForProbe(t, "adapted-chat-translated.json", prepared.Body)

	value, err := decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	messages := arrayOf(objectOf(value)["messages"])
	if len(messages) == 0 {
		t.Fatal("no messages")
	}
	system, _ := stringAt(objectOf(messages[0]), "content")
	if _, isString := objectOf(messages[0])["content"].(string); !isString {
		t.Fatal("chat system message is not a string")
	}
	if !strings.HasPrefix(system, droidLine) {
		t.Errorf("chat system message does not open with droid's line: %q", system[:80])
	}
	for _, identity := range claudeIdentities {
		if strings.Contains(system, identity) {
			t.Errorf("Claude Code identity survived: %q", identity)
		}
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "You are powered by the model", "Fast mode for Claude Code"} {
		if strings.Contains(system, unwanted) {
			t.Errorf("chat system message still carries %q", unwanted)
		}
	}
	if !strings.Contains(system, "The session environment is:") {
		t.Error("environment paragraph was not adapted")
	}
	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
}

// TestAdaptResponsesRouteTranslatedRequest adapts the Responses payload CPA
// builds: the system prompt arrives as a developer item, and Claude Code's
// identity is the item's first text, so it must be replaced there too.
func TestAdaptResponsesRouteTranslatedRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-responses-request.json")
	prepared, err := prepareUpstreamBody("responses", payload, "gpt-5.4", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	dumpForProbe(t, "adapted-responses-translated.json", prepared.Body)

	value, err := decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	request := objectOf(value)
	instructions, _ := stringAt(request, "instructions")
	if !strings.HasPrefix(instructions, droidLine) {
		t.Errorf("instructions do not open with droid's line: %q", instructions)
	}
	var texts []string
	for _, item := range arrayOf(request["input"]) {
		message := objectOf(item)
		if message == nil {
			continue
		}
		role, _ := stringAt(message, "role")
		if role != "developer" && role != "system" {
			continue
		}
		for _, part := range arrayOf(message["content"]) {
			if block := objectOf(part); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					texts = append(texts, text)
				}
			}
		}
	}
	if len(texts) == 0 {
		t.Fatal("no developer text parts")
	}
	for _, identity := range claudeIdentities {
		if texts[0] == identity {
			t.Errorf("developer item still opens with Claude Code's identity: %q", identity)
		}
	}
	if texts[0] != droidLine {
		t.Errorf("developer item opens with %q, want droid's line", texts[0])
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "You are powered by the model"} {
		if strings.Contains(strings.Join(texts, "\n"), unwanted) {
			t.Errorf("developer item still carries %q", unwanted)
		}
	}
	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
}

// TestChatClientGetsDroidPreamble checks a native chat request (an OpenAI
// client, no system message at all) is opened with droid's line: Factory
// refuses a chat request that does not open that way, and the prepended message
// must reach the body, not only the local slice.
func TestChatClientGetsDroidPreamble(t *testing.T) {
	payload := []byte(`{"model":"glm-5.3","max_tokens":16,"messages":[{"role":"user","content":"say ok"}]}`)
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	value, err := decodeJSON(prepared.Body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	messages := arrayOf(objectOf(value)["messages"])
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2 (droid line + user)", len(messages))
	}
	first := objectOf(messages[0])
	if role, _ := stringAt(first, "role"); role != "system" {
		t.Errorf("first message role = %q, want system", role)
	}
	if content, _ := stringAt(first, "content"); content != droidLine {
		t.Errorf("first message content = %q, want droid's line", content)
	}
}
