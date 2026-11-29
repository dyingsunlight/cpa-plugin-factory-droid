package main

import (
	"encoding/json"
	"testing"
)

// requireJSON makes a malformed fixture fail loudly instead of reading as a
// body that was left unchanged.
func requireJSON(t *testing.T, raw string) {
	t.Helper()
	if !json.Valid([]byte(raw)) {
		t.Fatalf("fixture is not JSON: %s", raw)
	}
}

// at walks a decoded value along keys and array indexes.
func at(t *testing.T, value any, path ...any) any {
	t.Helper()
	for _, step := range path {
		switch key := step.(type) {
		case string:
			object := objectOf(value)
			if object == nil {
				t.Fatalf("at %v: %v is not an object", path, value)
			}
			value = object[key]
		case int:
			array := arrayOf(value)
			if key >= len(array) {
				t.Fatalf("at %v: index %d out of range in %v", path, key, value)
			}
			value = array[key]
		}
	}
	return value
}

func TestWrapAnthropicToolsUnchanged(t *testing.T) {
	cases := []string{
		// No composition at the root.
		`{"tools":[{"name":"T","input_schema":{"type":"object","properties":{"a":{"type":"string"}}}}],"messages":[]}`,
		// Composition below the root only.
		`{"tools":[{"name":"T","input_schema":{"type":"object","properties":{"a":{"anyOf":[{"type":"string"}]}}}}],"messages":[]}`,
		// No messages: Factory's endpoint shape is not this one.
		`{"tools":[{"name":"T","input_schema":{"anyOf":[{"type":"string"}]}}]}`,
		`not json`,
		`[]`,
	}
	for _, raw := range cases {
		if raw != "not json" {
			requireJSON(t, raw)
		}
		out, wrapped, err := wrapAnthropicToolsError([]byte(raw))
		if err != nil {
			t.Errorf("%s: unexpected error %v", raw, err)
		}
		if string(out) != raw {
			t.Errorf("%s: body changed to %s", raw, out)
		}
		if len(wrapped) != 0 {
			t.Errorf("%s: wrapped %v, want none", raw, wrapped)
		}
	}
}

func TestWrapAnthropicTools(t *testing.T) {
	raw := []byte(`{
		"tools":[{
			"name":"T",
			"description":"d",
			"input_schema":{
				"$schema":"https://json-schema.org/draft/2020-12/schema",
				"anyOf":[{"$ref":"#/definitions/A"},{"$ref":"#"},{"$ref":"other.json#/x"},{"$ref":"#anchor"}],
				"definitions":{"A":{"type":"string"},"B":{"$id":"https://example.com/b","anyOf":[{"$ref":"#/inner"}]}}
			},
			"input_examples":[{"a":1}]
		}],
		"messages":[
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"T","input":{"a":1}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}
		]
	}`)
	out, wrapped, err := wrapAnthropicToolsError(raw)
	if err != nil {
		t.Fatalf("wrapAnthropicToolsError: %v", err)
	}
	if !wrapped["T"] {
		t.Fatalf("wrapped = %v, want T", wrapped)
	}
	body := decodeObject(t, out)
	schema := at(t, body, "tools", 0, "input_schema").(map[string]any)
	if typ, _ := stringAt(schema, "type"); typ != "object" {
		t.Errorf("envelope type = %q", typ)
	}
	if required := arrayOf(schema["required"]); len(required) != 1 || required[0] != "arguments" {
		t.Errorf("envelope required = %v", schema["required"])
	}
	if additional, _ := schema["additionalProperties"].(bool); additional {
		t.Error("envelope additionalProperties should be false")
	}
	if version, _ := stringAt(schema, "$schema"); version != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("$schema not carried over: %q", version)
	}
	arguments := at(t, schema, "properties", "arguments").(map[string]any)
	for i, want := range []string{
		"#/properties/arguments/definitions/A", // a JSON pointer moves under the wrapper
		"#/properties/arguments",               // the root becomes the wrapper's arguments
		"other.json#/x",                        // another resource is left alone
		"#anchor",                              // a plain-name anchor is left alone
	} {
		if got, _ := stringAt(at(t, arguments, "anyOf", i).(map[string]any), "$ref"); got != want {
			t.Errorf("anyOf[%d].$ref = %q, want %q", i, got, want)
		}
	}
	// A subschema with its own $id is a resource root: its refs keep resolving
	// against it.
	if got, _ := at(t, arguments, "definitions", "B", "anyOf", 0).(map[string]any)["$ref"].(string); got != "#/inner" {
		t.Errorf("under $id, $ref = %q, want #/inner", got)
	}
	// input_examples are wrapped too, since the wire schema now takes one
	// argument.
	examples := arrayOf(at(t, body, "tools", 0, "input_examples"))
	if len(examples) != 1 {
		t.Fatalf("input_examples = %v", examples)
	}
	if example := objectOf(examples[0]); len(example) != 1 || objectOf(example["arguments"]) == nil {
		t.Errorf("input_example = %v, want {arguments: ...}", examples[0])
	}
	// The next turn's history is wrapped, so the model reads the wire shape.
	input := at(t, body, "messages", 0, "content", 0, "input")
	if args := objectOf(input); len(args) != 1 || objectOf(args["arguments"]) == nil {
		t.Errorf("history input = %v, want {arguments: ...}", input)
	}
	if number, _ := stringAt(objectOf(objectOf(input)["arguments"]), "a"); number != "" {
		t.Errorf("history arguments rewritten: %v", input)
	}
	// A non-assistant tool block is not touched.
	if _, has := objectOf(at(t, body, "messages", 1, "content", 0))["input"]; has {
		t.Error("a tool_result block gained an input")
	}
}

// TestWrapAnthropicToolsSkipsDataNamedLikeSchemaKeywords makes sure const,
// default and examples holding ordinary data are not rewritten.
func TestWrapAnthropicToolsSkipsDataNamedLikeSchemaKeywords(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"T","input_schema":{
		"anyOf":[
			{"type":"object","const":{"$ref":"#/keep"},"default":{"anyOf":[]},"examples":[{"$ref":"#/keep"}]}
		]
	}}],"messages":[]}`)
	out, _, err := wrapAnthropicToolsError(raw)
	if err != nil {
		t.Fatalf("wrapAnthropicToolsError: %v", err)
	}
	body := decodeObject(t, out)
	schema := at(t, body, "tools", 0, "input_schema", "properties", "arguments", "anyOf", 0).(map[string]any)
	if constValue, _ := stringAt(objectOf(schema["const"]), "$ref"); constValue != "#/keep" {
		t.Errorf("const.$ref = %q, want it untouched", constValue)
	}
	if example, _ := stringAt(objectOf(arrayOf(schema["examples"])[0]), "$ref"); example != "#/keep" {
		t.Errorf("examples[0].$ref = %q, want it untouched", example)
	}
	if defaults := arrayOf(objectOf(schema["default"])["anyOf"]); defaults == nil {
		t.Errorf("default.anyOf was rewritten: %v", schema["default"])
	}
}

func TestWrapAnthropicToolsRecursiveAnchorRefused(t *testing.T) {
	cases := []string{
		// At the root.
		`{"tools":[{"name":"T","input_schema":{"anyOf":[{"type":"string"}],"$recursiveAnchor":true}}],"messages":[]}`,
		// A $recursiveRef anywhere the walker visits.
		`{"tools":[{"name":"T","input_schema":{"anyOf":[{"$recursiveRef":"#"}]}}],"messages":[]}`,
		// Below the root, where it would have to move with the schema.
		`{"tools":[{"name":"T","input_schema":{"anyOf":[{"type":"object","definitions":{"n":{"$recursiveAnchor":true}}}]}}],"messages":[]}`,
	}
	for _, raw := range cases {
		requireJSON(t, raw)
		out, wrapped, err := wrapAnthropicToolsError([]byte(raw))
		if err == nil {
			t.Errorf("%s: no error for a recursive schema", raw)
		}
		if string(out) != raw {
			t.Errorf("%s: body changed although refused", raw)
		}
		if len(wrapped) != 0 {
			t.Errorf("%s: wrapped %v although refused", raw, wrapped)
		}
	}
	// The contract's two-value form reports the refusal separately.
	if out, wrapped := wrapAnthropicTools([]byte(cases[0])); len(wrapped) != 0 || string(out) != cases[0] {
		t.Errorf("wrapAnthropicTools did not refuse: %s %v", out, wrapped)
	}
	if wrapAnthropicToolsRefused() == nil {
		t.Error("wrapAnthropicToolsRefused reported no refusal")
	}
}

// TestWrapAnthropicToolsRecursiveAnchorWithID checks that a recursive anchor
// that stays a resource root needs no relocation and is accepted.
func TestWrapAnthropicToolsRecursiveAnchorWithID(t *testing.T) {
	raw := []byte(`{"tools":[{"name":"T","input_schema":{"$id":"https://example.com/r","$recursiveAnchor":true,"anyOf":[{"type":"string"}]}}],"messages":[]}`)
	out, wrapped, err := wrapAnthropicToolsError(raw)
	if err != nil {
		t.Fatalf("unexpected refusal: %v", err)
	}
	if !wrapped["T"] {
		t.Fatalf("wrapped = %v, want T", wrapped)
	}
	if string(out) == string(raw) {
		t.Error("body unchanged")
	}
}

func TestWrapAnthropicToolsLegacyDraft(t *testing.T) {
	// Draft-04 spells a schema's id "id"; a subschema with one is a resource
	// root, so its local refs are not rebased.
	raw := []byte(`{"tools":[{"name":"T","input_schema":{
		"$schema":"http://json-schema.org/draft-04/schema#",
		"anyOf":[{"$ref":"#/definitions/A"}],
		"definitions":{"A":{"id":"https://example.com/a","oneOf":[{"$ref":"#/local"}]}}
	}}],"messages":[]}`)
	out, _, err := wrapAnthropicToolsError(raw)
	if err != nil {
		t.Fatalf("wrapAnthropicToolsError: %v", err)
	}
	body := decodeObject(t, out)
	arguments := at(t, body, "tools", 0, "input_schema", "properties", "arguments").(map[string]any)
	if ref, _ := stringAt(objectOf(arrayOf(arguments["anyOf"])[0]), "$ref"); ref != "#/properties/arguments/definitions/A" {
		t.Errorf("draft-04 anyOf[0].$ref = %q", ref)
	}
	if ref, _ := stringAt(objectOf(at(t, arguments, "definitions", "A", "oneOf", 0)), "$ref"); ref != "#/local" {
		t.Errorf("draft-04 ref under id = %q, want it untouched", ref)
	}
}

func TestUnwrapAnthropicArgument(t *testing.T) {
	value, err := decodeJSON([]byte(`{"arguments":{"command":"ls"}}`))
	if err != nil {
		t.Fatalf("decodeJSON: %v", err)
	}
	input, err := unwrapAnthropicArgument(value, "Bash")
	if err != nil {
		t.Fatalf("unwrapAnthropicArgument: %v", err)
	}
	if command, _ := stringAt(objectOf(input), "command"); command != "ls" {
		t.Errorf("unwrapped input = %v", input)
	}
	for _, bad := range []string{
		`{"command":"ls"}`,           // not the envelope
		`{"arguments":{},"extra":1}`, // more than one key
		`{}`,                         // empty
		`[]`,                         // not an object
		`"ls"`,                       // not an object
		`null`,                       // not an object
	} {
		invalid, err := decodeJSON([]byte(bad))
		if err != nil {
			t.Fatalf("decodeJSON(%s): %v", bad, err)
		}
		if _, err := unwrapAnthropicArgument(invalid, "Bash"); err == nil {
			t.Errorf("unwrapAnthropicArgument(%s) accepted a bad envelope", bad)
		}
	}
}
