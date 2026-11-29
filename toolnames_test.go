package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func decodeObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	value, err := decodeJSON(raw)
	if err != nil {
		t.Fatalf("decodeJSON(%s): %v", raw, err)
	}
	object := objectOf(value)
	if object == nil {
		t.Fatalf("decodeJSON(%s): not an object", raw)
	}
	return object
}

// toolNameAt walks a decoded body and returns the name of the nth tool.
func toolNameAt(t *testing.T, raw []byte, index int) string {
	t.Helper()
	tools := arrayOf(decodeObject(t, raw)["tools"])
	if index >= len(tools) {
		t.Fatalf("tool %d missing from %s", index, raw)
	}
	name, _ := stringAt(objectOf(tools[index]), "name")
	return name
}

func TestRefusedToolName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"Bash", true},
		{"bash", true},
		{"BASH", false}, // matched case-sensitively
		{"_read", true},
		{"__read", true},
		{"___Bash", true},
		{"omp_read", false},
		{"advisor", true},
		{"ADVISOR", false}, // taken, not refused
		{"TaskCreate", true},
		{"read_file", true},
		{"StrReplace", true},
		{"ReportFindings", true},
		{"ScheduleWakeup", true},
		{"DesignSync", true},
		{"PushNotification", true},
		{"_", false},
		{"", false},
		{"MyTool", false},
	}
	for _, c := range cases {
		if got := refusedToolName(c.name); got != c.want {
			t.Errorf("refusedToolName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSaltShape(t *testing.T) {
	if toolNameSaltSeed == "" {
		t.Fatal("no process salt")
	}
	// The suffix is fixed for the process, so a conversation reads one name.
	if a, b := saltedName("TaskCreate"), saltedName("TaskCreate"); a != b {
		t.Errorf("saltedName is not stable: %q vs %q", a, b)
	}
	// The suffix is FNV-1a of the salt and the name, as four hex digits.
	alias := saltedName("TaskCreate")
	parts := strings.SplitN(alias, "_", 2)
	if len(parts) != 2 || len(parts[1]) != 4 {
		t.Fatalf("saltedName(%q) = %q, want a four-digit suffix", "TaskCreate", alias)
	}
	for _, c := range parts[1] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("saltedName(%q) = %q, want a hex suffix", "TaskCreate", alias)
		}
	}
}

// TestSaltedNameHidesPrefix checks the property the salt exists for: an alias
// never begins with the declared name nor with a refused one, since Factory
// matches some names as a prefix (advisor was refused like advisor_tool).
func TestSaltedNameHidesPrefix(t *testing.T) {
	for _, name := range []string{"advisor", "Bash", "TaskCreate", "read_file", "StrReplace", "MyTool"} {
		alias := saltedName(name)
		if strings.HasPrefix(alias, name) {
			t.Errorf("saltedName(%q) = %q begins with the declared name", name, alias)
		}
		if beginsRefusedName(alias) {
			t.Errorf("saltedName(%q) = %q begins with a refused name", name, alias)
		}
	}
	// A name with no small letters goes in title case.
	alias := saltedName("ADVISOR")
	if !strings.HasPrefix(alias, "Advisor_") {
		t.Errorf("saltedName(%q) = %q, want the title-case form", "ADVISOR", alias)
	}
	if strings.HasPrefix(alias, "ADVISOR") {
		t.Errorf("saltedName(%q) = %q begins with the declared name", "ADVISOR", alias)
	}
}

func TestAliasToolNamesUnchanged(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"MyTool","input_schema":{"type":"object"}}],"messages":[]}`)
	out, aliases := aliasToolNames(raw, false)
	if string(out) != string(raw) {
		t.Errorf("body changed with nothing to rename:\n got %s\nwant %s", out, raw)
	}
	if len(aliases) != 0 {
		t.Errorf("aliases = %v, want none", aliases)
	}
	if _, aliases := aliasToolNames([]byte("not json"), false); len(aliases) != 0 {
		t.Errorf("aliases for a malformed body = %v, want none", aliases)
	}
	if out, _ := aliasToolNames([]byte("not json"), false); string(out) != "not json" {
		t.Errorf("malformed body changed to %s", out)
	}
}

func TestAliasToolNamesDroidNames(t *testing.T) {
	cases := []struct{ declared, want, original string }{
		{"Bash", "Execute", "Bash"},
		{"bash_tool", "Execute", "bash_tool"},
		{"Write", "Create", "Write"},
		{"agent", "Task", "agent"},
		{"_read", "Read", "_read"}, // a refused name behind underscores
		{"web_search", "WebSearch", "web_search"},
		{"read_file", "Read", "read_file"},
	}
	for _, c := range cases {
		raw := []byte(fmt.Sprintf(`{"tools":[{"name":%q,"input_schema":{"type":"object"}}]}`, c.declared))
		out, aliases := aliasToolNames(raw, false)
		if got := toolNameAt(t, out, 0); got != c.want {
			t.Errorf("declared %q went out as %q, want %q", c.declared, got, c.want)
		}
		if aliases[c.want] != c.original {
			t.Errorf("declared %q: aliases = %v, want %q -> %q", c.declared, aliases, c.want, c.original)
		}
	}
}

func TestAliasToolNamesSaltedWhenDroidNameTaken(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"Bash"},{"name":"Execute"}]}`)
	out, aliases := aliasToolNames(raw, false)
	salted := saltedName("Bash")
	if got := toolNameAt(t, out, 0); got != salted {
		t.Errorf("Bash went out as %q, want the salted %q", got, salted)
	}
	if aliases[salted] != "Bash" {
		t.Errorf("aliases = %v, want %q -> Bash", aliases, salted)
	}
	if got := toolNameAt(t, out, 1); got != "Execute" {
		t.Errorf("the taken name Execute was renamed to %q", got)
	}
}

// TestAliasToolNamesGrowth checks the loop that grows an alias with underscores
// while the request already declares it.
func TestAliasToolNamesGrowth(t *testing.T) {
	salted := saltedName("TaskCreate")
	raw := []byte(fmt.Sprintf(`{"tools":[{"name":"TaskCreate"},{"name":%q}]}`, salted))
	out, aliases := aliasToolNames(raw, false)
	alias := salted + "_"
	if got := toolNameAt(t, out, 0); got != alias {
		t.Errorf("TaskCreate went out as %q, want %q", got, alias)
	}
	if aliases[alias] != "TaskCreate" {
		t.Errorf("aliases = %v, want %q -> TaskCreate", aliases, alias)
	}
	if got := toolNameAt(t, out, 1); got != salted {
		t.Errorf("the declared name %q was renamed to %q", salted, got)
	}
}

func TestAliasToolNamesEvery(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"MyTool"},{"name":"Read"},{"name":"Bash"}]}`)
	out, aliases := aliasToolNames(raw, true)
	if got := toolNameAt(t, out, 0); got != saltedName("MyTool") {
		t.Errorf("MyTool went out as %q, want a salted name", got)
	}
	if got := toolNameAt(t, out, 1); got != "Read" {
		t.Errorf("Read went out as %q, want it kept", got)
	}
	if got := toolNameAt(t, out, 2); got != "Execute" {
		t.Errorf("Bash went out as %q, want Execute", got)
	}
	if aliases[saltedName("MyTool")] != "MyTool" {
		t.Errorf("aliases = %v, want MyTool restored", aliases)
	}
}

func TestAliasToolNamesMentions(t *testing.T) {
	raw := []byte(`{
		"tools":[{"name":"Bash","description":"d","input_schema":{"type":"object"}}],
		"tool_choice":{"type":"tool","name":"Bash"},
		"messages":[
			{"role":"user","content":[{"type":"text","text":"hi"}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]},
			{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"Bash","arguments":"{}"}}]}
		],
		"input":[{"type":"function_call","name":"Bash","arguments":"{}"}],
		"contents":[{"role":"user","parts":[{"functionCall":{"name":"Bash","args":{}}},{"functionResponse":{"name":"Bash","response":{}}}]}],
		"toolConfig":{"functionCallingConfig":{"allowedFunctionNames":["Bash"]}}
	}`)
	out, aliases := aliasToolNames(raw, false)
	if aliases["Execute"] != "Bash" {
		t.Fatalf("aliases = %v, want Execute -> Bash", aliases)
	}
	body := decodeObject(t, out)
	if name, _ := stringAt(objectOf(body["tool_choice"]), "name"); name != "Execute" {
		t.Errorf("tool_choice name = %q, want Execute", name)
	}
	messages := arrayOf(body["messages"])
	if name, _ := stringAt(objectOf(arrayOf(objectOf(messages[1])["content"])[0]), "name"); name != "Execute" {
		t.Errorf("history tool_use name = %q, want Execute", name)
	}
	call := objectOf(arrayOf(objectOf(messages[2])["tool_calls"])[0])
	if name, _ := stringAt(objectOf(call["function"]), "name"); name != "Execute" {
		t.Errorf("history tool_calls name = %q, want Execute", name)
	}
	if name, _ := stringAt(objectOf(arrayOf(body["input"])[0]), "name"); name != "Execute" {
		t.Errorf("input function_call name = %q, want Execute", name)
	}
	parts := arrayOf(objectOf(arrayOf(body["contents"])[0])["parts"])
	if name, _ := stringAt(objectOf(objectOf(parts[0])["functionCall"]), "name"); name != "Execute" {
		t.Errorf("functionCall name = %q, want Execute", name)
	}
	if name, _ := stringAt(objectOf(objectOf(parts[1])["functionResponse"]), "name"); name != "Execute" {
		t.Errorf("functionResponse name = %q, want Execute", name)
	}
	allowed := arrayOf(objectOf(objectOf(body["toolConfig"])["functionCallingConfig"])["allowedFunctionNames"])
	if name, _ := allowed[0].(string); name != "Execute" {
		t.Errorf("allowedFunctionNames = %v, want Execute", allowed)
	}
	if !strings.Contains(string(out), `"input":{"command":"ls"}`) {
		t.Errorf("a call's own input was rewritten: %s", out)
	}
}

func TestAliasToolNamesGeminiFunctionDeclarations(t *testing.T) {
	raw := []byte(`{"tools":[{"functionDeclarations":[{"name":"run_shell"},{"name":"MyTool"}]}],"messages":[]}`)
	out, aliases := aliasToolNames(raw, false)
	if aliases["Execute"] != "run_shell" {
		t.Errorf("aliases = %v, want Execute -> run_shell", aliases)
	}
	if !strings.Contains(string(out), `"name":"MyTool"`) {
		t.Errorf("MyTool was renamed: %s", out)
	}
}

func TestToolSetOf(t *testing.T) {
	cases := []struct{ raw, want string }{
		{`{"tools":[{"name":"Bash"},{"name":"Read"}]}`, "Bash\nRead"},
		{`{"tools":[{"type":"function","function":{"name":"shell"}}]}`, "shell"},
		{`{"tools":[{"functionDeclarations":[{"name":"one"},{"name":"two"}]}]}`, "one\ntwo"},
		{`{"messages":[]}`, ""},
		{`{}`, ""},
		{`not json`, ""},
		{`[]`, ""},
	}
	for _, c := range cases {
		if got := toolSetOf([]byte(c.raw)); got != c.want {
			t.Errorf("toolSetOf(%s) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestRestoreToolNames(t *testing.T) {
	aliases := map[string]string{"Execute": "Bash", "TASKCREATE_3f9a": "TaskCreate"}
	value, err := decodeJSON([]byte(`{
		"content":[
			{"type":"tool_use","name":"Execute","input":{"name":"Execute"}},
			{"type":"tool_use","name":"TASKCREATE_3f9a","arguments":{"name":"Execute"},"args":{"name":"Execute"}},
			{"type":"text","text":"Execute"}
		]
	}`))
	if err != nil {
		t.Fatalf("decodeJSON: %v", err)
	}
	if !restoreToolNames(value, aliases) {
		t.Fatal("restoreToolNames reported no change")
	}
	content := arrayOf(objectOf(value)["content"])
	if name, _ := stringAt(objectOf(content[0]), "name"); name != "Bash" {
		t.Errorf("tool_use name = %q, want Bash", name)
	}
	// A call's arguments are the model's data: not descended into.
	if name, _ := stringAt(objectOf(objectOf(content[0])["input"]), "name"); name != "Execute" {
		t.Errorf("input.name = %q, want it untouched", name)
	}
	if name, _ := stringAt(objectOf(objectOf(content[1])["arguments"]), "name"); name != "Execute" {
		t.Errorf("arguments.name = %q, want it untouched", name)
	}
	if name, _ := stringAt(objectOf(objectOf(content[1])["args"]), "name"); name != "Execute" {
		t.Errorf("args.name = %q, want it untouched", name)
	}
	// Text that happens to hold an alias is not a name field.
	if text, _ := stringAt(objectOf(content[2]), "text"); text != "Execute" {
		t.Errorf("text = %q, want it untouched", text)
	}
	if restoreToolNames(value, nil) {
		t.Error("restoreToolNames with no aliases reported a change")
	}
}

// TestStreamRewriterAnthropic replays a captured-shaped Anthropic stream: a
// wrapped tool named by an alias goes back to the caller under its own name
// with its arguments unwrapped into one delta before the stop.
func TestStreamRewriterAnthropic(t *testing.T) {
	lines := []string{
		"event: message_start\n",
		`data: {"type":"message_start","message":{"id":"msg_1"}}` + "\n",
		"\n",
		"event: content_block_start\n",
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"BASH_ab12","input":{}}}` + "\n",
		"\n",
		"event: content_block_delta\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"arguments\":{\"comm"}}` + "\n",
		"\n",
		"event: content_block_delta\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"and\":\"ls -la\"}}"}}` + "\n",
		"\n",
		"event: content_block_stop\n",
		`data: {"type":"content_block_stop","index":1}` + "\n",
		"\n",
		"event: message_stop\n",
		`data: {"type":"message_stop"}` + "\n",
		"\n",
	}
	rewriter := newStreamRewriter(map[string]string{"BASH_ab12": "Bash"}, map[string]bool{"BASH_ab12": true})
	var out strings.Builder
	for _, line := range lines {
		for _, emitted := range rewriter.line([]byte(line)) {
			out.Write(emitted)
		}
	}
	want := "" +
		"event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1"}}` + "\n" +
		"\n" +
		"event: content_block_start\n" +
		`data: {"content_block":{"id":"toolu_1","input":{},"name":"Bash","type":"tool_use"},"index":1,"type":"content_block_start"}` + "\n" +
		"\n" +
		"event: content_block_delta\n" +
		"\n" +
		"event: content_block_delta\n" +
		"\n" +
		"event: content_block_stop\n" +
		"event: content_block_delta\n" +
		`data: {"delta":{"partial_json":"{\"command\":\"ls -la\"}","type":"input_json_delta"},"index":1,"type":"content_block_delta"}` + "\n" +
		"\n" +
		`data: {"type":"content_block_stop","index":1}` + "\n" +
		"\n" +
		"event: message_stop\n" +
		`data: {"type":"message_stop"}` + "\n" +
		"\n"
	if out.String() != want {
		t.Errorf("stream rewrote to:\n%q\nwant:\n%q", out.String(), want)
	}
	if rewriter.parseErr {
		t.Error("parseErr set on a well-formed stream")
	}
	if len(rewriter.pending) != 0 {
		t.Errorf("pending blocks left: %v", rewriter.pending)
	}
}

// TestStreamRewriterAnthropicInitialInput covers a start block that already
// carries the whole wrapped input, with no deltas at all.
func TestStreamRewriterAnthropicInitialInput(t *testing.T) {
	rewriter := newStreamRewriter(nil, map[string]bool{"Tool_x": true})
	var out strings.Builder
	for _, line := range []string{
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{"arguments":{"a":1}}}}` + "\n",
		`data: {"type":"content_block_stop","index":0}` + "\n",
	} {
		for _, emitted := range rewriter.line([]byte(line)) {
			out.Write(emitted)
		}
	}
	if !strings.Contains(out.String(), `"partial_json":"{\"a\":1}"`) {
		t.Errorf("unwrapped delta missing from:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `{"type":"content_block_stop","index":0}`) {
		t.Errorf("stop line missing from:\n%s", out.String())
	}
}

func TestStreamRewriterOpenAI(t *testing.T) {
	rewriter := newStreamRewriter(map[string]string{"BASH_ab12": "Bash"}, nil)
	line := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"","name":"BASH_ab12"}}]},"index":0}]}` + "\n"
	emitted := rewriter.line([]byte(line))
	if len(emitted) != 1 {
		t.Fatalf("emitted %d lines, want 1", len(emitted))
	}
	if !strings.Contains(string(emitted[0]), `"name":"Bash"`) {
		t.Errorf("chat delta = %s, want the caller's name", emitted[0])
	}
	// Responses' stream names a tool in an output item.
	responses := `data: {"type":"response.output_item.added","item":{"type":"function_call","name":"BASH_ab12","arguments":""}}` + "\n"
	emitted = rewriter.line([]byte(responses))
	if !strings.Contains(string(emitted[0]), `"name":"Bash"`) {
		t.Errorf("output item = %s, want the caller's name", emitted[0])
	}
}

func TestStreamRewriterPassthrough(t *testing.T) {
	rewriter := newStreamRewriter(map[string]string{"BASH_ab12": "Bash"}, nil)
	for _, line := range []string{
		": keep-alive\n",
		"\n",
		"event: ping\n",
		"data: [DONE]\n",
		"data: \n",
		"data: not json\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"BASH_ab12"}}` + "\n",
	} {
		emitted := rewriter.line([]byte(line))
		if len(emitted) != 1 || string(emitted[0]) != line {
			t.Errorf("line %q became %q, want it unchanged", line, emitted)
		}
	}
	// An unknown payload must not be dropped even mid-block.
	rewriter = newStreamRewriter(nil, map[string]bool{"W": true})
	rewriter.line([]byte(`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"W","input":{}}}` + "\n"))
	if emitted := rewriter.line([]byte("data: broken\n")); len(emitted) != 1 {
		t.Errorf("unparseable data line was dropped")
	}
	if !rewriter.parseErr {
		t.Error("parseErr not set for an unparseable data line")
	}
}

func TestStreamRewriterNil(t *testing.T) {
	var rewriter *streamRewriter
	line := []byte("data: {}\n")
	emitted := rewriter.line(line)
	if len(emitted) != 1 || !strings.EqualFold(string(emitted[0]), string(line)) {
		t.Errorf("nil rewriter changed a line: %q", emitted)
	}
}

// TestAliasNumbersPreserved guards the UseNumber path the JS keeps a tool's
// large integers on.
func TestAliasNumbersPreserved(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"Bash","input_schema":{"type":"object","properties":{"n":{"default":9007199254740993}}}}]}`)
	out, _ := aliasToolNames(raw, false)
	if !strings.Contains(string(out), "9007199254740993") {
		t.Errorf("large integer changed: %s", out)
	}
	var probe any
	if err := json.Unmarshal(out, &probe); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
}

// TestRefusedToolNamesRemeasured covers the names re-measured as refused on
// 2026-11-29, which magpie's list had dropped: droid has no tool for any of
// them, so each goes out salted, under a name that begins with neither the
// declared name nor a refused one.
func TestRefusedToolNamesRemeasured(t *testing.T) {
	names := []string{
		"NotebookEdit", "EnterPlanMode", "ExitPlanMode",
		"AskUserQuestion", "EnterWorktree", "ExitWorktree",
	}
	for _, name := range names {
		if !refusedToolName(name) {
			t.Errorf("refusedToolName(%q) = false, want true", name)
		}
		if alias, ok := droidNames[name]; ok {
			t.Errorf("droidNames[%q] = %q, want none", name, alias)
		}
		raw := []byte(fmt.Sprintf(`{"tools":[{"name":%q}],"tool_choice":{"type":"tool","name":%q}}`, name, name))
		out, aliases := aliasToolNames(raw, false)
		alias := saltedName(name)
		if got := toolNameAt(t, out, 0); got != alias {
			t.Errorf("%q went out as %q, want the salted %q", name, got, alias)
		}
		if aliases[alias] != name {
			t.Errorf("%q: aliases = %v, want %q -> %q", name, aliases, alias, name)
		}
		if choice, _ := stringAt(objectOf(decodeObject(t, out)["tool_choice"]), "name"); choice != alias {
			t.Errorf("%q: tool_choice name = %q, want %q", name, choice, alias)
		}
		if strings.HasPrefix(alias, name) || beginsRefusedName(alias) {
			t.Errorf("saltedName(%q) = %q begins with a declared or refused name", name, alias)
		}
	}
}

// TestStreamRewriterWrappedFallback checks that arguments which do not arrive in
// the expected envelope are still handed on instead of dropped.
func TestStreamRewriterWrappedFallback(t *testing.T) {
	cases := []struct {
		name     string
		partials []string
		want     string
	}{
		// The model sent its arguments unwrapped after all.
		{"unwrapped", []string{`{"a":`, `1}`}, `"partial_json":"{\"a\":1}"`},
		// Not JSON at all: the text itself is what the caller concatenates.
		{"broken", []string{`{"a"`, `:`}, `"partial_json":"{\"a\":"`},
	}
	for _, c := range cases {
		rewriter := newStreamRewriter(nil, map[string]bool{"Tool_x": true})
		var out strings.Builder
		lines := []string{`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{}}}` + "\n"}
		for _, partial := range c.partials {
			lines = append(lines, fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, partial)+"\n")
		}
		lines = append(lines, `data: {"type":"content_block_stop","index":0}`+"\n")
		for _, line := range lines {
			for _, emitted := range rewriter.line([]byte(line)) {
				out.Write(emitted)
			}
		}
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: arguments lost from stream:\n%s", c.name, out.String())
		}
		if !strings.Contains(out.String(), `{"type":"content_block_stop","index":0}`) {
			t.Errorf("%s: stop line missing:\n%s", c.name, out.String())
		}
		if !rewriter.parseErr {
			t.Errorf("%s: parseErr not set", c.name)
		}
		if len(rewriter.pending) != 0 {
			t.Errorf("%s: pending blocks left", c.name)
		}
	}
}

// TestStreamRewriterTruncated checks an unfinished block is reported, not lost.
func TestStreamRewriterTruncated(t *testing.T) {
	rewriter := newStreamRewriter(nil, map[string]bool{"Tool_x": true})
	rewriter.line([]byte(`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{}}}` + "\n"))
	emitted := rewriter.line([]byte(`data: {"type":"message_stop"}` + "\n"))
	if len(emitted) != 1 {
		t.Errorf("message_stop was not passed through")
	}
	if !rewriter.parseErr {
		t.Error("parseErr not set for an unfinished wrapped block")
	}
}

// TestStreamRewriterErrorClearsPending checks an upstream error drops the held
// block rather than unwrapping it later.
func TestStreamRewriterErrorClearsPending(t *testing.T) {
	rewriter := newStreamRewriter(nil, map[string]bool{"Tool_x": true})
	rewriter.line([]byte(`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{}}}` + "\n"))
	rewriter.line([]byte(`data: {"type":"error","error":{"type":"overloaded_error"}}` + "\n"))
	if len(rewriter.pending) != 0 {
		t.Errorf("pending left after an error event: %v", rewriter.pending)
	}
}
