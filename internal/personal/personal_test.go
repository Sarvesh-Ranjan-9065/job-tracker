package personal

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadExamplePersonalEnv(t *testing.T) {
	path := filepath.Join("..", "..", "data", "personal.env.example")
	store, err := Load(path)
	if err != nil {
		t.Fatalf("Load example personal.env failed: %v", err)
	}

	if got := store.Get("FULL_NAME"); got == "" {
		t.Fatalf("expected FULL_NAME in example personal.env")
	}
	if got := store.Get("email"); !strings.Contains(got, "@") {
		t.Fatalf("expected case-insensitive EMAIL lookup, got %q", got)
	}

	url, label, ok := store.Link("proj_01")
	if !ok || url == "" || label == "" {
		t.Fatalf("expected LINK_PROJ_01 in example personal.env, got (%q, %q, %v)", url, label, ok)
	}

	terms := store.RedactionTerms()
	if len(terms) == 0 {
		t.Fatalf("expected non-empty redaction terms")
	}
	for _, term := range terms {
		if term == "GitHub" || term == "LinkedIn" {
			t.Fatalf("label value %q should not be included in redaction terms", term)
		}
	}
}

func TestParseQuotesAndInvalidLine(t *testing.T) {
	raw := []byte(`
# Comment line
export FULL_NAME="Alice Example"
PHONE='+91-98765-43210'
LINK_PROJ_02=https://example.com/demo
`)
	store, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := store.Get("FULL_NAME"); got != "Alice Example" {
		t.Fatalf("expected unquoted FULL_NAME, got %q", got)
	}
	if got := store.Get("PHONE"); got != "+91-98765-43210" {
		t.Fatalf("expected unquoted PHONE, got %q", got)
	}
	url, label, ok := store.Link("proj-02")
	if !ok || url != "https://example.com/demo" || label != "Link" {
		t.Fatalf("expected default Link label for proj-02, got (%q, %q, %v)", url, label, ok)
	}

	if _, err := Parse([]byte("MALFORMED_LINE")); err == nil {
		t.Fatalf("expected error for malformed line")
	}
}
