package profile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadExampleProfile(t *testing.T) {
	path := filepath.Join("..", "..", "data", "profile", "profile.example.yaml")
	p, err := Load(path)
	if err != nil {
		t.Fatalf("Load example profile failed: %v", err)
	}
	if p.Rules.MaxPages != 1 {
		t.Fatalf("expected max_pages=1, got %d", p.Rules.MaxPages)
	}
	if len(p.Experience) == 0 || len(p.Projects) == 0 || len(p.Education) == 0 {
		t.Fatalf("expected example profile to have education, experience, and projects")
	}
	ids := p.AllBulletIDs()
	if len(ids) == 0 {
		t.Fatalf("expected bullet IDs in example profile")
	}
}

func TestParseRejectsDuplicateIDs(t *testing.T) {
	raw := []byte(`
education:
  - id: dup_1
    institution: Foo Uni
    degree: B.Tech
projects:
  - id: dup_1
    name: Bar
    bullets: []
`)
	_, err := Parse(raw)
	if err == nil || !strings.Contains(err.Error(), "duplicate id") {
		t.Fatalf("expected duplicate id error, got %v", err)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	raw := []byte(`
email: leak@example.com
education: []
`)
	_, err := Parse(raw)
	if err == nil {
		t.Fatalf("expected error for unknown PII field, got nil")
	}
}
