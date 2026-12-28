package profile

import (
	"bytes"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Profile is the ID-locked master resume profile stored as YAML.
// Personal contact info (name, phone, email, profile links) stays isolated
// in the local LaTeX contact header and is intentionally absent here.
type Profile struct {
	Summary      Summary       `yaml:"summary" json:"summary"`
	Rules        Rules         `yaml:"rules" json:"rules"`
	Education    []Education   `yaml:"education" json:"education"`
	Skills       []SkillGroup  `yaml:"skills" json:"skills"`
	Experience   []Experience  `yaml:"experience" json:"experience"`
	Projects     []Project     `yaml:"projects" json:"projects"`
	Achievements []Achievement `yaml:"achievements" json:"achievements"`
}

// Summary holds optional summary text shown above education when enabled.
type Summary struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Text    string `yaml:"text" json:"text"`
}

// Rules defines page limits and minimum retained counts for trimming.
type Rules struct {
	MaxPages          int            `yaml:"max_pages" json:"max_pages"`
	MinItems          map[string]int `yaml:"min_items" json:"min_items"`
	MinBulletsPerItem map[string]int `yaml:"min_bullets_per_item" json:"min_bullets_per_item"`
}

// TextSpan represents a contiguous segment of bullet text with optional bold or italic emphasis.
// Spans are populated in memory by the tailoring engine or inline markup parser and are not stored in the master YAML.
type TextSpan struct {
	Text   string `json:"text"`
	Bold   bool   `json:"bold,omitempty"`
	Italic bool   `json:"italic,omitempty"`
}

// Bullet represents a single achievement or responsibility line with a stable ID.
type Bullet struct {
	ID       string     `yaml:"id" json:"id"`
	Priority int        `yaml:"priority" json:"priority"`
	Tags     []string   `yaml:"tags,omitempty" json:"tags,omitempty"`
	Text     string     `yaml:"text" json:"text"`
	Spans    []TextSpan `yaml:"-" json:"spans,omitempty"`
}

// Education represents a single academic entry in the master profile.
type Education struct {
	ID          string   `yaml:"id" json:"id"`
	Institution string   `yaml:"institution" json:"institution"`
	Degree      string   `yaml:"degree" json:"degree"`
	Location    string   `yaml:"location,omitempty" json:"location,omitempty"`
	DateRange   string   `yaml:"date_range" json:"date_range"`
	Score       string   `yaml:"score,omitempty" json:"score,omitempty"`
	Priority    int      `yaml:"priority" json:"priority"`
	Bullets     []Bullet `yaml:"bullets,omitempty" json:"bullets,omitempty"`
}

// SkillGroup represents a labeled list of skills with a shared selection ID.
type SkillGroup struct {
	ID       string   `yaml:"id" json:"id"`
	Category string   `yaml:"category" json:"category"`
	Items    []string `yaml:"items" json:"items"`
	Priority int      `yaml:"priority" json:"priority"`
}

// Experience represents a work or internship role and its associated bullets.
type Experience struct {
	ID        string   `yaml:"id" json:"id"`
	Role      string   `yaml:"role" json:"role"`
	Company   string   `yaml:"company" json:"company"`
	Location  string   `yaml:"location,omitempty" json:"location,omitempty"`
	DateRange string   `yaml:"date_range" json:"date_range"`
	Priority  int      `yaml:"priority" json:"priority"`
	Bullets   []Bullet `yaml:"bullets" json:"bullets"`
}

// Project represents a technical project entry and its associated bullets.
// Project URLs live in data/personal.env (LINK_<UPPERCASE_ID>), not in this struct.
type Project struct {
	ID        string   `yaml:"id" json:"id"`
	Name      string   `yaml:"name" json:"name"`
	Tech      string   `yaml:"tech,omitempty" json:"tech,omitempty"`
	DateRange string   `yaml:"date_range,omitempty" json:"date_range,omitempty"`
	Priority  int      `yaml:"priority" json:"priority"`
	Bullets   []Bullet `yaml:"bullets" json:"bullets"`
}

// Achievement represents a standalone achievement line with a unique ID.
type Achievement struct {
	ID       string `yaml:"id" json:"id"`
	Priority int    `yaml:"priority" json:"priority"`
	Text     string `yaml:"text" json:"text"`
}

// Load reads, parses, and validates a master profile YAML file.
func Load(path string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("profile: read %s: %w", path, err)
	}
	return Parse(data)
}

// Parse unmarshals and validates YAML bytes into a Profile.
func Parse(data []byte) (*Profile, error) {
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("profile: parse yaml: %w", err)
	}
	if p.Rules.MaxPages == 0 {
		p.Rules.MaxPages = 1
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Validate checks ID uniqueness, required fields, and sane rule defaults.
func (p *Profile) Validate() error {
	if p.Rules.MaxPages < 1 {
		return fmt.Errorf("profile: rules.max_pages must be >= 1, got %d", p.Rules.MaxPages)
	}

	seen := make(map[string]string)
	register := func(id, where string) error {
		if id == "" {
			return fmt.Errorf("profile: %s is missing an id", where)
		}
		if prev, dup := seen[id]; dup {
			return fmt.Errorf("profile: duplicate id %q in %s and %s", id, prev, where)
		}
		seen[id] = where
		return nil
	}

	for i, e := range p.Education {
		where := fmt.Sprintf("education[%d]", i)
		if err := register(e.ID, where); err != nil {
			return err
		}
		if e.Institution == "" || e.Degree == "" {
			return fmt.Errorf("profile: %s (%s) requires institution and degree", where, e.ID)
		}
		for j, b := range e.Bullets {
			bw := fmt.Sprintf("%s.bullets[%d]", where, j)
			if err := register(b.ID, bw); err != nil {
				return err
			}
			if b.Text == "" {
				return fmt.Errorf("profile: %s (%s) has empty text", bw, b.ID)
			}
		}
	}

	for i, s := range p.Skills {
		where := fmt.Sprintf("skills[%d]", i)
		if err := register(s.ID, where); err != nil {
			return err
		}
		if s.Category == "" || len(s.Items) == 0 {
			return fmt.Errorf("profile: %s (%s) requires category and at least one item", where, s.ID)
		}
	}

	for i, e := range p.Experience {
		where := fmt.Sprintf("experience[%d]", i)
		if err := register(e.ID, where); err != nil {
			return err
		}
		if e.Role == "" || e.Company == "" {
			return fmt.Errorf("profile: %s (%s) requires role and company", where, e.ID)
		}
		for j, b := range e.Bullets {
			bw := fmt.Sprintf("%s.bullets[%d]", where, j)
			if err := register(b.ID, bw); err != nil {
				return err
			}
			if b.Text == "" {
				return fmt.Errorf("profile: %s (%s) has empty text", bw, b.ID)
			}
		}
	}

	for i, proj := range p.Projects {
		where := fmt.Sprintf("projects[%d]", i)
		if err := register(proj.ID, where); err != nil {
			return err
		}
		if proj.Name == "" {
			return fmt.Errorf("profile: %s (%s) requires name", where, proj.ID)
		}
		for j, b := range proj.Bullets {
			bw := fmt.Sprintf("%s.bullets[%d]", where, j)
			if err := register(b.ID, bw); err != nil {
				return err
			}
			if b.Text == "" {
				return fmt.Errorf("profile: %s (%s) has empty text", bw, b.ID)
			}
		}
	}

	for i, a := range p.Achievements {
		where := fmt.Sprintf("achievements[%d]", i)
		if err := register(a.ID, where); err != nil {
			return err
		}
		if a.Text == "" {
			return fmt.Errorf("profile: %s (%s) has empty text", where, a.ID)
		}
	}

	return nil
}

// AllBulletIDs returns a map of every valid bullet ID to its original text.
func (p *Profile) AllBulletIDs() map[string]string {
	out := make(map[string]string)
	for _, e := range p.Education {
		for _, b := range e.Bullets {
			out[b.ID] = b.Text
		}
	}
	for _, e := range p.Experience {
		for _, b := range e.Bullets {
			out[b.ID] = b.Text
		}
	}
	for _, proj := range p.Projects {
		for _, b := range proj.Bullets {
			out[b.ID] = b.Text
		}
	}
	for _, a := range p.Achievements {
		out[a.ID] = a.Text
	}
	return out
}
