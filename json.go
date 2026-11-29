package main

import (
	"bytes"
	"encoding/json"
	"errors"
)

// decodeJSON parses a request body into generic Go values. Numbers are kept as
// json.Number so a tool argument with an integer beyond 2^53 is sent to Factory
// unchanged instead of losing precision as a float64.
func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("json: trailing data")
	}
	return v, nil
}

// encodeJSON serializes a value the way it must reach Factory: no HTML
// escaping, so "<system-reminder>" stays readable, and no trailing newline.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// objectOf returns v as a JSON object, or nil when it is not one.
func objectOf(v any) map[string]any {
	obj, _ := v.(map[string]any)
	return obj
}

// arrayOf returns v as a JSON array, or nil when it is not one.
func arrayOf(v any) []any {
	arr, _ := v.([]any)
	return arr
}

// stringAt returns obj[key] when it is a string.
func stringAt(obj map[string]any, key string) (string, bool) {
	s, ok := obj[key].(string)
	return s, ok
}
