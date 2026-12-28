package resume

import "strings"

// Span represents a text segment where Bold and Italic flags are applied as
// \textbf{...} and \textit{...} strictly after LaTeX escaping.
type Span struct {
	Text   string
	Bold   bool
	Italic bool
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

// RenderSpans escapes each span's text first, then wraps bold and italic spans
// in \textbf{...} and \textit{...}.
func RenderSpans(spans []Span) string {
	var b strings.Builder
	for _, sp := range spans {
		escaped := EscapeLaTeX(sp.Text)
		if sp.Bold {
			escaped = `\textbf{` + escaped + `}`
		}
		if sp.Italic {
			escaped = `\textit{` + escaped + `}`
		}
		b.WriteString(escaped)
	}
	return b.String()
}

// ParseInlineSpans parses simple inline emphasis markers (**bold**, *italic*, and
// ***bold italic***) into structured Span segments without interpreting arbitrary LaTeX.
// Unmatched asterisks are preserved literally so plain text such as "C* pointer" stays intact.
func ParseInlineSpans(input string) []Span {
	if input == "" {
		return nil
	}

	var spans []Span
	var buf strings.Builder
	flush := func(bold, italic bool) {
		if buf.Len() == 0 {
			return
		}
		spans = append(spans, Span{
			Text:   buf.String(),
			Bold:   bold,
			Italic: italic,
		})
		buf.Reset()
	}

	i := 0
	for i < len(input) {
		if input[i] == '*' {
			if strings.HasPrefix(input[i:], "***") {
				if end := strings.Index(input[i+3:], "***"); end > 0 {
					flush(false, false)
					spans = append(spans, Span{Text: input[i+3 : i+3+end], Bold: true, Italic: true})
					i += end + 6
					continue
				}
			}
			if strings.HasPrefix(input[i:], "**") {
				if end := strings.Index(input[i+2:], "**"); end > 0 {
					flush(false, false)
					spans = append(spans, Span{Text: input[i+2 : i+2+end], Bold: true})
					i += end + 4
					continue
				}
			}
			if end := strings.IndexByte(input[i+1:], '*'); end > 0 {
				content := input[i+1 : i+1+end]
				if !strings.HasPrefix(content, " ") && !strings.HasSuffix(content, " ") {
					flush(false, false)
					spans = append(spans, Span{Text: content, Italic: true})
					i += end + 2
					continue
				}
			}
		}
		buf.WriteByte(input[i])
		i++
	}
	flush(false, false)
	return spans
}

// SpansToMarkup converts structured spans into editable inline markup using ** and *.
func SpansToMarkup(spans []Span) string {
	var b strings.Builder
	for _, sp := range spans {
		switch {
		case sp.Bold && sp.Italic:
			b.WriteString("***")
			b.WriteString(sp.Text)
			b.WriteString("***")
		case sp.Bold:
			b.WriteString("**")
			b.WriteString(sp.Text)
			b.WriteString("**")
		case sp.Italic:
			b.WriteByte('*')
			b.WriteString(sp.Text)
			b.WriteByte('*')
		default:
			b.WriteString(sp.Text)
		}
	}
	return b.String()
}

// StripInlineMarkup removes supported inline emphasis markers and returns plain text
// suitable for validation checks.
func StripInlineMarkup(input string) string {
	spans := ParseInlineSpans(input)
	if len(spans) == 0 {
		return ""
	}
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}
