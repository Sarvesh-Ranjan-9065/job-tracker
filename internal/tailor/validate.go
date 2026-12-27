package tailor

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"job-tracker/internal/profile"
)

// DefaultBannedWords contains common filler or exaggerated terms flagged as non-blocking warnings.
var DefaultBannedWords = []string{
	"cutting-edge",
	"delve",
	"dynamic",
	"elevate",
	"empower",
	"game-changing",
	"guru",
	"holistic",
	"innovative",
	"leverage",
	"leveraged",
	"leveraging",
	"meticulous",
	"ninja",
	"passionate",
	"pivotal",
	"realm",
	"results-driven",
	"robust",
	"rockstar",
	"seamlessly",
	"spearhead",
	"spearheaded",
	"synergy",
	"tapestry",
	"underscore",
}

// DefaultSynonyms maps common abbreviations and aliases to canonical lowercase names
// to reduce false-positive tool warnings during validation.
var DefaultSynonyms = map[string]string{
	"k8s":         "kubernetes",
	"pg":          "postgresql",
	"postgres":    "postgresql",
	"js":          "javascript",
	"ts":          "typescript",
	"golang":      "go",
	"py":          "python",
	"aws":         "amazon web services",
	"gcp":         "google cloud",
	"ci/cd":       "continuous integration",
	"rest":        "http/rest",
	"ml":          "machine learning",
	"db":          "database",
	"docker":      "docker",
	"sqlite3":     "sqlite",
	"node":        "node.js",
	"nodejs":      "node.js",
	"reactjs":     "react",
	"nextjs":      "next.js",
	"tf":          "terraform",
	"gha":         "github actions",
	"k8":          "kubernetes",
	"prometheus":  "prometheus",
	"grafana":     "grafana",
	"redis":       "redis",
	"kafka":       "kafka",
	"graphql":     "graphql",
	"grpc":        "grpc",
	"linux":       "linux",
	"bash":        "bash",
	"git":         "git",
	"html":        "html",
	"css":         "css",
	"htmx":        "htmx",
	"latex":       "latex",
	"sql":         "sql",
	"c++":         "c++",
	"rust":        "rust",
	"java":        "java",
	"spring boot": "spring boot",
	"django":      "django",
	"fastapi":     "fastapi",
	"flask":       "flask",
}

var (
	numberTokenRe = regexp.MustCompile(`\b\d+(?:[.,]\d+)?(?:%|\+|x\b)?`)
	wordTokenRe   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+#./\-]*`)
)

// ValidateOptions configures non-blocking validation behavior.
type ValidateOptions struct {
	// BannedWords overrides DefaultBannedWords when non-empty.
	BannedWords []string
	// Synonyms merges additional synonym mappings on top of DefaultSynonyms.
	Synonyms map[string]string
}

// Validate inspects resp against master and returns side-by-side DiffEntry records
// plus non-blocking Warning findings. It never rejects or mutates the response.
func Validate(master *profile.Profile, resp TailorResponse, opts ValidateOptions) ([]DiffEntry, []Warning) {
	if master == nil {
		return nil, []Warning{{
			Code:    WarningUnknownID,
			Message: "master profile is nil; validation could not verify IDs",
		}}
	}

	banned := opts.BannedWords
	if len(banned) == 0 {
		banned = DefaultBannedWords
	}

	synonyms := make(map[string]string, len(DefaultSynonyms)+len(opts.Synonyms))
	for k, v := range DefaultSynonyms {
		synonyms[strings.ToLower(k)] = strings.ToLower(v)
	}
	for k, v := range opts.Synonyms {
		synonyms[strings.ToLower(k)] = strings.ToLower(v)
	}

	knownTools := buildKnownTools(master, synonyms)

	eduIDs := make(map[string]struct{}, len(master.Education))
	for _, e := range master.Education {
		eduIDs[e.ID] = struct{}{}
	}
	skillIDs := make(map[string]struct{}, len(master.Skills))
	for _, s := range master.Skills {
		skillIDs[s.ID] = struct{}{}
	}
	achIDs := make(map[string]struct{}, len(master.Achievements))
	for _, a := range master.Achievements {
		achIDs[a.ID] = struct{}{}
	}
	expByID := make(map[string]profile.Experience, len(master.Experience))
	for _, e := range master.Experience {
		expByID[e.ID] = e
	}
	projByID := make(map[string]profile.Project, len(master.Projects))
	for _, p := range master.Projects {
		projByID[p.ID] = p
	}

	var warnings []Warning
	var diffs []DiffEntry

	checkIDs := func(section string, ids []string, valid map[string]struct{}) {
		for _, id := range ids {
			if _, ok := valid[id]; !ok {
				warnings = append(warnings, Warning{
					Code:    WarningUnknownID,
					ItemID:  id,
					Token:   id,
					Message: fmt.Sprintf("unknown %s id %q not found in master profile", section, id),
				})
			}
		}
	}

	checkIDs("education", resp.SelectedEducationIDs, eduIDs)
	checkIDs("skills", resp.SelectedSkillIDs, skillIDs)
	checkIDs("achievements", resp.SelectedAchievementIDs, achIDs)

	validateBullets := func(section, parentID string, origBullets []profile.Bullet, rewritten []TailoredBullet) {
		origByID := make(map[string]string, len(origBullets))
		for _, b := range origBullets {
			origByID[b.ID] = b.Text
		}
		for _, rb := range rewritten {
			origText, ok := origByID[rb.ID]
			if !ok {
				warnings = append(warnings, Warning{
					Code:    WarningUnknownID,
					ItemID:  rb.ID,
					Token:   rb.ID,
					Message: fmt.Sprintf("unknown %s bullet id %q under %q", section, rb.ID, parentID),
				})
				continue
			}

			plain := rb.PlainText()
			bw := validateBulletText(rb.ID, origText, plain, banned, synonyms, knownTools)
			warnings = append(warnings, bw...)
			diffs = append(diffs, DiffEntry{
				ID:        rb.ID,
				Section:   section,
				ParentID:  parentID,
				Original:  origText,
				Rewritten: plain,
				Spans:     append([]profile.TextSpan(nil), rb.Spans...),
				Warnings:  bw,
			})
		}
	}

	for _, item := range resp.SelectedExperience {
		orig, ok := expByID[item.ID]
		if !ok {
			warnings = append(warnings, Warning{
				Code:    WarningUnknownID,
				ItemID:  item.ID,
				Token:   item.ID,
				Message: fmt.Sprintf("unknown experience id %q not found in master profile", item.ID),
			})
			continue
		}
		validateBullets("experience", item.ID, orig.Bullets, item.Bullets)
	}

	for _, item := range resp.SelectedProjects {
		orig, ok := projByID[item.ID]
		if !ok {
			warnings = append(warnings, Warning{
				Code:    WarningUnknownID,
				ItemID:  item.ID,
				Token:   item.ID,
				Message: fmt.Sprintf("unknown project id %q not found in master profile", item.ID),
			})
			continue
		}
		validateBullets("projects", item.ID, orig.Bullets, item.Bullets)
	}

	return diffs, warnings
}

func validateBulletText(id, original, rewritten string, banned []string, synonyms map[string]string, knownTools map[string]struct{}) []Warning {
	var warnings []Warning

	if strings.TrimSpace(rewritten) == "" {
		return []Warning{{
			Code:    WarningEmptyBullet,
			ItemID:  id,
			Message: fmt.Sprintf("bullet %q rewrite is empty", id),
		}}
	}

	origNumbers := extractNumbers(original)
	var extraNumbers []string
	for num := range extractNumbers(rewritten) {
		if _, ok := origNumbers[num]; !ok {
			extraNumbers = append(extraNumbers, num)
		}
	}
	sort.Strings(extraNumbers)
	for _, num := range extraNumbers {
		warnings = append(warnings, Warning{
			Code:    WarningUnverifiedNumber,
			ItemID:  id,
			Token:   num,
			Message: fmt.Sprintf("bullet %q introduces number %q not present in original", id, num),
		})
	}

	origTerms := extractCanonicalTerms(original, synonyms, knownTools)
	rewrittenTerms := extractCanonicalTerms(rewritten, synonyms, knownTools)
	var extraTools []string
	for term, raw := range rewrittenTerms {
		if _, ok := origTerms[term]; !ok {
			extraTools = append(extraTools, raw)
		}
	}
	sort.Strings(extraTools)
	for _, tool := range extraTools {
		warnings = append(warnings, Warning{
			Code:    WarningUnverifiedTool,
			ItemID:  id,
			Token:   tool,
			Message: fmt.Sprintf("bullet %q introduces tool or term %q not present in original", id, tool),
		})
	}

	lowerRewritten := strings.ToLower(rewritten)
	for _, word := range banned {
		w := strings.ToLower(strings.TrimSpace(word))
		if w == "" {
			continue
		}
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)
		if re.MatchString(lowerRewritten) {
			warnings = append(warnings, Warning{
				Code:    WarningBannedWord,
				ItemID:  id,
				Token:   word,
				Message: fmt.Sprintf("bullet %q uses discouraged word %q", id, word),
			})
		}
	}

	return warnings
}

func extractNumbers(text string) map[string]struct{} {
	matches := numberTokenRe.FindAllString(strings.ToLower(text), -1)
	out := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		out[strings.ReplaceAll(m, ",", "")] = struct{}{}
	}
	return out
}

func buildKnownTools(master *profile.Profile, synonyms map[string]string) map[string]struct{} {
	tools := make(map[string]struct{}, len(synonyms)*2)
	for k, v := range synonyms {
		tools[strings.ToLower(k)] = struct{}{}
		tools[strings.ToLower(v)] = struct{}{}
	}
	for _, sg := range master.Skills {
		for _, item := range sg.Items {
			clean := strings.ToLower(strings.TrimSpace(item))
			if clean != "" {
				tools[clean] = struct{}{}
			}
		}
	}
	return tools
}

func extractCanonicalTerms(text string, synonyms map[string]string, knownTools map[string]struct{}) map[string]string {
	out := make(map[string]string)
	tokens := wordTokenRe.FindAllString(text, -1)
	for _, tok := range tokens {
		norm := strings.ToLower(strings.Trim(tok, ".,;:()[]{}"))
		if norm == "" {
			continue
		}
		if _, isKnown := knownTools[norm]; !isKnown {
			continue
		}
		canon := norm
		if mapped, ok := synonyms[norm]; ok {
			canon = mapped
		}
		if _, exists := out[canon]; !exists {
			out[canon] = tok
		}
	}
	return out
}
