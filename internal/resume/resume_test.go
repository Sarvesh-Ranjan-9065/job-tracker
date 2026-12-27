package resume

import (
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/profile"
)

func TestEscapeLaTeX(t *testing.T) {
	in := `Cut latency by 30% & saved $100 #1_dev {foo} ~ ^ \end`
	got := EscapeLaTeX(in)
	want := `Cut latency by 30\% \& saved \$100 \#1\_dev \{foo\} \textasciitilde{} \textasciicircum{} \textbackslash{}end`
	if got != want {
		t.Fatalf("EscapeLaTeX mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestRenderSpansEscapesBeforeBold(t *testing.T) {
	spans := []Span{
		{Text: "Used "},
		{Text: "Go & SQL_ite", Bold: true},
		{Text: " to cut latency by 30%."},
	}
	got := RenderSpans(spans)
	want := `Used \textbf{Go \& SQL\_ite} to cut latency by 30\%.`
	if got != want {
		t.Fatalf("RenderSpans mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestRenderExampleProfile(t *testing.T) {
	root := filepath.Join("..", "..")
	p, err := profile.Load(filepath.Join(root, "data", "profile", "profile.example.yaml"))
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	tex, err := Render(
		p,
		filepath.Join(root, "data", "templates", "base.tex"),
		filepath.Join(root, "data", "templates", "contact.example.tex"),
	)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if strings.Contains(tex, "[[") || strings.Contains(tex, "]]") {
		t.Fatalf("rendered tex still contains template delimiters")
	}
	if !strings.Contains(tex, `30\%`) {
		t.Fatalf("expected escaped percentage sign in rendered tex:\n%s", tex)
	}
	if !strings.Contains(tex, `Backend \& Tools`) {
		t.Fatalf("expected escaped ampersand in skills category:\n%s", tex)
	}
	if !strings.Contains(tex, `\textbf{Your Full Name}`) {
		t.Fatalf("expected injected contact header in rendered tex")
	}
}
