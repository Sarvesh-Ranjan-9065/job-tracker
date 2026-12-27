package resume

import "strings"

// Span represents a text segment where Bold=true is wrapped in \textbf{...}
// strictly after LaTeX escaping.
type Span struct {
	Text string
	Bold bool
}

var latexReplacer = strings.NewReplacer(
	`\`, `\textbackslash{}`,
	`&`, `\&`,
	`%`, `\%`,
	`$`, `\$`,
	`#`, `\#`,
	`_`, `\_`,
	`{`, `\{`,
	`}`, `\}`,
	`~`, `\textasciitilde{}`,
	`^`, `\textasciicircum{}`,
)

// EscapeLaTeX escapes LaTeX special characters in untrusted plain text.
func EscapeLaTeX(s string) string {
	return latexReplacer.Replace(s)
}

// RenderSpans escapes each span's text first, then wraps bold spans in \textbf{...}.
func RenderSpans(spans []Span) string {
	var b strings.Builder
	for _, sp := range spans {
		escaped := EscapeLaTeX(sp.Text)
		if sp.Bold {
			b.WriteString(`\textbf{`)
			b.WriteString(escaped)
			b.WriteByte('}')
		} else {
			b.WriteString(escaped)
		}
	}
	return b.String()
}
