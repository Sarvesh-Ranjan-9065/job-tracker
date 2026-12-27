package resume

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"text/template"

	"job-tracker/internal/profile"
)

type renderData struct {
	ContactHeader string
	Profile       *profile.Profile
}

// Render renders a Profile into LaTeX using the given template file and local contact header.
// Contact header content is injected verbatim so PII stays isolated in the local LaTeX file.
// Template delimiters are [[ and ]] so LaTeX braces remain untouched.
func Render(p *profile.Profile, templatePath, contactPath string) (string, error) {
	if p == nil {
		return "", fmt.Errorf("resume: nil profile")
	}
	tmplBytes, err := os.ReadFile(templatePath)
	if err != nil {
		return "", fmt.Errorf("resume: read template %s: %w", templatePath, err)
	}
	contactBytes, err := os.ReadFile(contactPath)
	if err != nil {
		return "", fmt.Errorf("resume: read contact header %s: %w", contactPath, err)
	}

	funcMap := template.FuncMap{
		"tex": EscapeLaTeX,
		"joinTex": func(items []string) string {
			escaped := make([]string, len(items))
			for i, item := range items {
				escaped[i] = EscapeLaTeX(item)
			}
			return strings.Join(escaped, ", ")
		},
		"urlSafe": func(s string) string {
			// Minimal escaping for URLs inside \href{...}{...}.
			r := strings.NewReplacer(`%`, `\%`, `#`, `\#`, `\`, ``)
			return r.Replace(strings.TrimSpace(s))
		},
	}

	tmpl, err := template.New("resume").Delims("[[", "]]").Funcs(funcMap).Parse(string(tmplBytes))
	if err != nil {
		return "", fmt.Errorf("resume: parse template %s: %w", templatePath, err)
	}

	var buf bytes.Buffer
	err = tmpl.Execute(&buf, renderData{
		ContactHeader: strings.TrimSpace(string(contactBytes)),
		Profile:       p,
	})
	if err != nil {
		return "", fmt.Errorf("resume: execute template %s: %w", templatePath, err)
	}

	return buf.String(), nil
}
