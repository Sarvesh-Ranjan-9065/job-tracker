package resume

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"job-tracker/internal/profile"
)

func TestDropLowestPriorityBulletRespectsMinimums(t *testing.T) {
	p := &profile.Profile{
		Rules: profile.Rules{
			MaxPages: 1,
			MinBulletsPerItem: map[string]int{
				"experience": 1,
				"projects":   1,
			},
			MinItems: map[string]int{
				"achievements": 0,
			},
		},
		Experience: []profile.Experience{
			{
				ID: "exp_01",
				Bullets: []profile.Bullet{
					{ID: "exp_b1", Priority: 100, Text: "High"},
					{ID: "exp_b2", Priority: 40, Text: "Low"},
				},
			},
		},
		Projects: []profile.Project{
			{
				ID: "proj_01",
				Bullets: []profile.Bullet{
					{ID: "proj_b1", Priority: 90, Text: "Keep"},
					{ID: "proj_b2", Priority: 60, Text: "Medium"},
				},
			},
		},
		Achievements: []profile.Achievement{
			{ID: "ach_01", Priority: 10, Text: "Achievement"},
		},
	}

	// First drop removes lowest experience/project bullet (exp_b2, priority 40).
	id, ok := DropLowestPriorityBullet(p)
	if !ok || id != "exp_b2" {
		t.Fatalf("expected first drop exp_b2, got (%q, %v)", id, ok)
	}

	// Second drop removes proj_b2 (priority 60); exp_b1 is protected by min_bullets_per_item=1.
	id, ok = DropLowestPriorityBullet(p)
	if !ok || id != "proj_b2" {
		t.Fatalf("expected second drop proj_b2, got (%q, %v)", id, ok)
	}

	// Third drop falls back to achievement once bullets reach minimums.
	id, ok = DropLowestPriorityBullet(p)
	if !ok || id != "ach_01" {
		t.Fatalf("expected third drop ach_01, got (%q, %v)", id, ok)
	}

	// Fourth drop stops cleanly without violating minimums.
	id, ok = DropLowestPriorityBullet(p)
	if ok || id != "" {
		t.Fatalf("expected no further drops, got (%q, %v)", id, ok)
	}
}

func TestCountPagesOnExistingBasePDF(t *testing.T) {
	pdfPath := filepath.Join("..", "..", "data", "drafts", "base.pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		t.Skip("base.pdf not present; skipping page count check")
	}

	pages, err := CountPages(context.Background(), pdfPath)
	if err != nil {
		t.Fatalf("CountPages failed: %v", err)
	}
	if pages != 1 {
		t.Fatalf("expected base.pdf to be 1 page, got %d", pages)
	}
}
