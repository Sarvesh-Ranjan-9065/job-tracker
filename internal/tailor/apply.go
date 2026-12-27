package tailor

import (
	"job-tracker/internal/profile"
)

// ApplySelection builds a filtered, span-annotated copy of master using only IDs present
// in master. Unknown IDs and empty bullet rewrites are skipped without error because
// Validate reports them as non-blocking warnings.
func ApplySelection(master *profile.Profile, resp TailorResponse) *profile.Profile {
	if master == nil {
		return nil
	}

	out := &profile.Profile{
		Rules: master.Rules,
		Summary: profile.Summary{
			Enabled: master.Summary.Enabled,
			Text:    master.Summary.Text,
		},
	}
	if master.Summary.Enabled && resp.Summary != "" {
		out.Summary.Text = resp.Summary
	}

	eduByID := make(map[string]profile.Education, len(master.Education))
	for _, e := range master.Education {
		eduByID[e.ID] = e
	}
	for _, id := range resp.SelectedEducationIDs {
		if e, ok := eduByID[id]; ok {
			e.Bullets = cloneBullets(e.Bullets)
			out.Education = append(out.Education, e)
		}
	}

	skillByID := make(map[string]profile.SkillGroup, len(master.Skills))
	for _, s := range master.Skills {
		skillByID[s.ID] = s
	}
	for _, id := range resp.SelectedSkillIDs {
		if s, ok := skillByID[id]; ok {
			s.Items = append([]string(nil), s.Items...)
			out.Skills = append(out.Skills, s)
		}
	}

	expByID := make(map[string]profile.Experience, len(master.Experience))
	for _, e := range master.Experience {
		expByID[e.ID] = e
	}
	for _, sel := range resp.SelectedExperience {
		orig, ok := expByID[sel.ID]
		if !ok {
			continue
		}
		orig.Bullets = selectBullets(orig.Bullets, sel.Bullets)
		out.Experience = append(out.Experience, orig)
	}

	projByID := make(map[string]profile.Project, len(master.Projects))
	for _, p := range master.Projects {
		projByID[p.ID] = p
	}
	for _, sel := range resp.SelectedProjects {
		orig, ok := projByID[sel.ID]
		if !ok {
			continue
		}
		orig.Bullets = selectBullets(orig.Bullets, sel.Bullets)
		out.Projects = append(out.Projects, orig)
	}

	achByID := make(map[string]profile.Achievement, len(master.Achievements))
	for _, a := range master.Achievements {
		achByID[a.ID] = a
	}
	for _, id := range resp.SelectedAchievementIDs {
		if a, ok := achByID[id]; ok {
			out.Achievements = append(out.Achievements, a)
		}
	}

	return out
}

func selectBullets(origBullets []profile.Bullet, selected []TailoredBullet) []profile.Bullet {
	origByID := make(map[string]profile.Bullet, len(origBullets))
	for _, b := range origBullets {
		origByID[b.ID] = b
	}

	var out []profile.Bullet
	for _, sb := range selected {
		orig, ok := origByID[sb.ID]
		if !ok {
			continue
		}
		plain := sb.PlainText()
		if plain == "" {
			continue
		}
		orig.Text = plain
		orig.Spans = append([]profile.TextSpan(nil), sb.Spans...)
		out = append(out, orig)
	}
	return out
}
