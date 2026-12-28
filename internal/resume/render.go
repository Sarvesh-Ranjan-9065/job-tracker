package resume

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"text/template"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
)

type renderData struct {
	Profile *profile.Profile
}

// Render renders a Profile into LaTeX using templatePath and local values from store.
// Personal contact fields and item-scoped links are substituted strictly at local render
// time so they remain isolated from the master YAML profile and any AI model requests.
// Template delimiters are [[ and ]] so LaTeX braces remain untouched.
func Render(p *profile.Profile, templatePath string, store *personal.Store) (string, error) {
	if p == nil {
		return "", fmt.Errorf("resume: nil profile")
	}
	if store == nil {
		return "", fmt.Errorf("resume: nil personal store")
	}
	tmplBytes, err := os.ReadFile(templatePath)
	if err != nil {
		return "", fmt.Errorf("resume: read template %s: %w", templatePath, err)
	}

	funcMap := template.FuncMap{
		"tex": EscapeLaTeX,
		"personal": func(key string) string {
			return EscapeLaTeX(store.Get(key))
		},
		"personalRaw": func(key string) string {
			return store.Get(key)
		},
		"personalURL": func(key string) string {
			return sanitizeURL(store.Get(key))
		},
		"linkURL": func(id string) string {
			url, _, ok := store.Link(id)
			if !ok {
				return ""
			}
			return sanitizeURL(url)
		},
		"linkLabel": func(id string) string {
			_, label, ok := store.Link(id)
			if !ok {
				return ""
			}
			return EscapeLaTeX(label)
		},
		"bulletTex": func(b profile.Bullet) string {
			if len(b.Spans) > 0 {
				spans := make([]Span, len(b.Spans))
				for i, sp := range b.Spans {
					spans[i] = Span{Text: sp.Text, Bold: sp.Bold, Italic: sp.Italic}
				}
				return RenderSpans(spans)
			}
			return RenderSpans(ParseInlineSpans(b.Text))
		},
		"joinTex": func(items []string) string {
			escaped := make([]string, len(items))
			for i, item := range items {
				escaped[i] = EscapeLaTeX(item)
			}
			return strings.Join(escaped, ", ")
		},
		"urlSafe": sanitizeURL,
	}

	tmpl, err := template.New("resume").Delims("[[", "]]").Funcs(funcMap).Parse(string(tmplBytes))
	if err != nil {
		return "", fmt.Errorf("resume: parse template %s: %w", templatePath, err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, renderData{Profile: p}); err != nil {
		return "", fmt.Errorf("resume: execute template %s: %w", templatePath, err)
	}

	return buf.String(), nil
}

func sanitizeURL(s string) string {
	r := strings.NewReplacer(`%`, `\%`, `#`, `\#`, `\`, ``)
	return r.Replace(strings.TrimSpace(s))
}
