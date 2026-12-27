package tailor

import (
	"regexp"
	"strings"

	"job-tracker/internal/profile"
)

var (
	emailRe      = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	profileURLRe = regexp.MustCompile(`(?i)\bhttps?://(?:www\.)?(?:linkedin\.com/in/|github\.com/|x\.com/|twitter\.com/)[^\s,;)]+`)
	// Matches international or local phone numbers containing at least 10 digits once separators are removed.
	phoneRe = regexp.MustCompile(`(?:\+?\d[\d\s().\-]{7,}\d)`)
	digitRe = regexp.MustCompile(`\d`)
)

// RedactResult holds sanitized text and the total number of replacements made.
type RedactResult struct {
	// Text is the sanitized output string.
	Text string
	// Count is the number of individual redactions performed.
	Count int
}

// RedactPII replaces email addresses, personal profile URLs, phone numbers, and any
// caller-supplied sensitive terms (for example, name or handle extracted locally) with
// deterministic placeholder tokens.
func RedactPII(text string, extraTerms ...string) RedactResult {
	count := 0

	text = emailRe.ReplaceAllStringFunc(text, func(string) string {
		count++
		return "[EMAIL]"
	})

	text = profileURLRe.ReplaceAllStringFunc(text, func(string) string {
		count++
		return "[PROFILE_URL]"
	})

	text = phoneRe.ReplaceAllStringFunc(text, func(match string) string {
		// Avoid redacting date ranges or short numeric IDs by requiring at least 10 digits.
		if len(digitRe.FindAllString(match, -1)) < 10 {
			return match
		}
		count++
		return "[PHONE]"
	})

	for _, raw := range extraTerms {
		term := strings.TrimSpace(raw)
		if len(term) < 3 {
			continue
		}
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(term))
		text = re.ReplaceAllStringFunc(text, func(string) string {
			count++
			return "[REDACTED]"
		})
	}

	return RedactResult{
		Text:  text,
		Count: count,
	}
}

// RedactProfile returns a deep copy of master with PII patterns scrubbed from free-text fields,
// along with the total number of redactions made.
func RedactProfile(master *profile.Profile, extraTerms ...string) (*profile.Profile, int) {
	if master == nil {
		return nil, 0
	}

	cp := cloneProfile(master)
	total := 0

	redactStr := func(s string) string {
		r := RedactPII(s, extraTerms...)
		total += r.Count
		return r.Text
	}

	cp.Summary.Text = redactStr(cp.Summary.Text)
	for i := range cp.Education {
		for j := range cp.Education[i].Bullets {
			cp.Education[i].Bullets[j].Text = redactStr(cp.Education[i].Bullets[j].Text)
		}
	}
	for i := range cp.Experience {
		for j := range cp.Experience[i].Bullets {
			cp.Experience[i].Bullets[j].Text = redactStr(cp.Experience[i].Bullets[j].Text)
		}
	}
	for i := range cp.Projects {
		for j := range cp.Projects[i].Bullets {
			cp.Projects[i].Bullets[j].Text = redactStr(cp.Projects[i].Bullets[j].Text)
		}
	}
	for i := range cp.Achievements {
		cp.Achievements[i].Text = redactStr(cp.Achievements[i].Text)
	}

	return cp, total
}

func cloneProfile(src *profile.Profile) *profile.Profile {
	if src == nil {
		return nil
	}
	cp := *src

	if src.Rules.MinItems != nil {
		cp.Rules.MinItems = make(map[string]int, len(src.Rules.MinItems))
		for k, v := range src.Rules.MinItems {
			cp.Rules.MinItems[k] = v
		}
	}
	if src.Rules.MinBulletsPerItem != nil {
		cp.Rules.MinBulletsPerItem = make(map[string]int, len(src.Rules.MinBulletsPerItem))
		for k, v := range src.Rules.MinBulletsPerItem {
			cp.Rules.MinBulletsPerItem[k] = v
		}
	}

	if src.Education != nil {
		cp.Education = make([]profile.Education, len(src.Education))
		for i, e := range src.Education {
			e.Bullets = cloneBullets(e.Bullets)
			cp.Education[i] = e
		}
	}
	if src.Skills != nil {
		cp.Skills = make([]profile.SkillGroup, len(src.Skills))
		for i, s := range src.Skills {
			s.Items = append([]string(nil), s.Items...)
			cp.Skills[i] = s
		}
	}
	if src.Experience != nil {
		cp.Experience = make([]profile.Experience, len(src.Experience))
		for i, e := range src.Experience {
			e.Bullets = cloneBullets(e.Bullets)
			cp.Experience[i] = e
		}
	}
	if src.Projects != nil {
		cp.Projects = make([]profile.Project, len(src.Projects))
		for i, p := range src.Projects {
			p.Bullets = cloneBullets(p.Bullets)
			cp.Projects[i] = p
		}
	}
	if src.Achievements != nil {
		cp.Achievements = append([]profile.Achievement(nil), src.Achievements...)
	}

	return &cp
}

func cloneBullets(src []profile.Bullet) []profile.Bullet {
	if src == nil {
		return nil
	}
	out := make([]profile.Bullet, len(src))
	for i, b := range src {
		b.Tags = append([]string(nil), b.Tags...)
		b.Spans = append([]profile.TextSpan(nil), b.Spans...)
		out[i] = b
	}
	return out
}
