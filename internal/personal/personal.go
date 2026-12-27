// Package personal loads the single local key-value file holding personal contact
// details and links. Values are injected only at local LaTeX render time and are
// never transmitted to external language models.
package personal

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Store holds local personal contact fields and item-scoped links loaded from an env-style file.
type Store struct {
	values map[string]string
}

// Load reads and parses a KEY=VALUE personal info file from path.
func Load(path string) (*Store, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("personal: read %s: %w", path, err)
	}
	return Parse(data)
}

// Parse decodes KEY=VALUE lines into a Store.
// Blank lines and lines beginning with '#' are ignored. Optional surrounding single or double
// quotes and an optional leading "export " prefix are stripped from entries.
func Parse(data []byte) (*Store, error) {
	values := make(map[string]string)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")

		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			return nil, fmt.Errorf("personal: invalid entry on line %d (expected KEY=VALUE)", lineNum)
		}

		key := strings.ToUpper(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		values[key] = val
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("personal: scan input: %w", err)
	}

	return &Store{values: values}, nil
}

// Get returns the value associated with key (case-insensitive), or an empty string if unset.
func (s *Store) Get(key string) string {
	if s == nil {
		return ""
	}
	return s.values[strings.ToUpper(strings.TrimSpace(key))]
}

// Link looks up a link URL and optional label associated with a master profile item ID.
// For example, id "proj_01" maps to keys LINK_PROJ_01 and LINK_LABEL_PROJ_01.
// When no explicit label is configured, "Link" is returned as the default label.
func (s *Store) Link(id string) (url string, label string, ok bool) {
	if s == nil || strings.TrimSpace(id) == "" {
		return "", "", false
	}
	norm := normalizeID(id)
	url = s.values["LINK_"+norm]
	if url == "" {
		return "", "", false
	}
	label = s.values["LINK_LABEL_"+norm]
	if label == "" {
		label = "Link"
	}
	return url, label, true
}

// RedactionTerms returns sorted personal values suitable for scrubbing from prompts before
// sending text to an external model. Display label keys (*_LABEL) are excluded to avoid
// redacting generic platform names such as "GitHub" inside job descriptions.
func (s *Store) RedactionTerms() []string {
	if s == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(s.values))
	var terms []string

	for k, v := range s.values {
		if strings.HasSuffix(k, "_LABEL") || strings.Contains(k, "_LABEL_") {
			continue
		}
		clean := strings.TrimSpace(v)
		if len(clean) < 3 {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		terms = append(terms, clean)
	}

	sort.Strings(terms)
	return terms
}

func normalizeID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.ReplaceAll(id, "-", "_")
	id = strings.ReplaceAll(id, " ", "_")
	return strings.ToUpper(id)
}
