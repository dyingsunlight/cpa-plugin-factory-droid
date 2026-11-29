package main

import (
	"os"
	"testing"
)

// TestAdaptFile is the offline bisect tool for a refusal Factory still answers.
// It adapts the request body named by FACTORY_IN into FACTORY_OUT, so the
// result can be sent to Factory (or bisected paragraph by paragraph) exactly
// as the plugin would send it:
//
//	FACTORY_IN=capture.json FACTORY_OUT=/tmp/adapted.json FACTORY_FLAVOR=anthropic \
//	  go test -run TestAdaptFile -v .
//
// FACTORY_FLAVOR is anthropic (default), chat or responses; FACTORY_EVERY=1
// renames every tool, as the rename-in-full retry does.
func TestAdaptFile(t *testing.T) {
	in := os.Getenv("FACTORY_IN")
	if in == "" {
		t.Skip("set FACTORY_IN to adapt a request body")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatalf("read %s: %v", in, err)
	}
	flavor := os.Getenv("FACTORY_FLAVOR")
	if flavor == "" {
		flavor = "anthropic"
	}
	every := os.Getenv("FACTORY_EVERY") == "1"
	prepared, err := prepareUpstreamBody(flavor, raw, "claude-opus-5-5", false, every)
	if err != nil {
		t.Fatalf("adapt: %v", err)
	}
	if out := os.Getenv("FACTORY_OUT"); out != "" {
		if err := os.WriteFile(out, prepared.Body, 0o644); err != nil {
			t.Fatalf("write %s: %v", out, err)
		}
	}
	t.Logf("aliases=%v wrapped=%v toolset_len=%d", prepared.Aliases, prepared.Wrapped, len(prepared.ToolSet))
}
