package resume

import (
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/personal"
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
		{Text: " with "},
		{Text: "100% tests", Italic: true},
		{Text: "."},
	}
	got := RenderSpans(spans)
	want := `Used \textbf{Go \& SQL\_ite} with \textit{100\% tests}.`
	if got != want {
		t.Fatalf("RenderSpans mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestParseInlineSpansAndMarkup(t *testing.T) {
	raw := `Built **Go & SQL** service with *low latency* and ***30% gain*** using a*b.`
	spans := ParseInlineSpans(raw)
	got := RenderSpans(spans)
	want := `Built \textbf{Go \& SQL} service with \textit{low latency} and \textit{\textbf{30\% gain}} using a*b.`
	if got != want {
		t.Fatalf("inline markup render mismatch:\n got: %s\nwant: %s", got, want)
	}

	plain := StripInlineMarkup(raw)
	if strings.Contains(plain, "**") {
		t.Fatalf("expected markup stripped from plain text, got %q", plain)
	}
	if round := SpansToMarkup(spans); round != raw {
		t.Fatalf("round-trip mismatch:\n got: %s\nwant: %s", round, raw)
	}
}

func TestRenderExampleProfile(t *testing.T) {
	root := filepath.Join("..", "..")
	p, err := profile.Load(filepath.Join(root, "data", "profile", "profile.example.yaml"))
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	store, err := personal.Load(filepath.Join(root, "data", "personal.env.example"))
	if err != nil {
		t.Fatalf("load personal store: %v", err)
	}
	tex, err := Render(
		p,
		filepath.Join(root, "data", "templates", "base.tex"),
		store,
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
		t.Fatalf("expected injected personal header in rendered tex")
	}
	if !strings.Contains(tex, `\href{https://github.com/yourhandle/job-tracker}{GitHub}`) {
		t.Fatalf("expected injected project link from personal.env in rendered tex:\n%s", tex)
	}
}
