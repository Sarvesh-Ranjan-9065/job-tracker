package resume

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
)

const (
	// DefaultMaxPagePasses is the default maximum number of compile-and-trim iterations.
	DefaultMaxPagePasses = 3
)

var (
	pdfInfoPagesRe = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)
	latexLogPageRe = regexp.MustCompile(`Output written on .*?\((\d+)\s+page`)
)

// CompileResult reports the outcome of a bounded page-limit compilation loop.
type CompileResult struct {
	// TexPath is the final LaTeX source path written to disk.
	TexPath string
	// PDFPath is the final compiled PDF path.
	PDFPath string
	// Pages is the detected page count of the final PDF.
	Pages int
	// MaxPages is the configured page limit from the profile rules.
	MaxPages int
	// Passes is the number of compile attempts performed.
	Passes int
	// DroppedIDs lists IDs removed during page-limit trimming in drop order.
	DroppedIDs []string
	// OverLimit is true when the PDF still exceeds MaxPages after all allowed passes.
	OverLimit bool
	// Warning contains a non-empty message when OverLimit is true or trimming stopped early.
	Warning string
}

// CountPages returns the number of pages in pdfPath using pdfinfo when available,
// falling back to parsing the companion LaTeX log file.
func CountPages(ctx context.Context, pdfPath string) (int, error) {
	if pdfInfoBin, err := exec.LookPath("pdfinfo"); err == nil {
		cmd := exec.CommandContext(ctx, pdfInfoBin, pdfPath)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			if m := pdfInfoPagesRe.FindStringSubmatch(out.String()); len(m) == 2 {
				return strconv.Atoi(m[1])
			}
		}
	}

	logPath := strings.TrimSuffix(pdfPath, filepath.Ext(pdfPath)) + ".log"
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		return 0, fmt.Errorf("resume: unable to determine page count for %s (pdfinfo unavailable and log read failed: %w)", pdfPath, err)
	}
	if m := latexLogPageRe.FindStringSubmatch(string(logBytes)); len(m) == 2 {
		return strconv.Atoi(m[1])
	}
	return 0, fmt.Errorf("resume: unable to parse page count from %s or %s", pdfPath, logPath)
}

// DropLowestPriorityBullet removes the single lowest-priority droppable entry from p
// while respecting per-section minimum bullet and item rules. It checks experience and
// project bullets first, then achievements as a final fallback.
// It returns the dropped ID and true if an element was removed, or ("", false) otherwise.
func DropLowestPriorityBullet(p *profile.Profile) (string, bool) {
	if p == nil {
		return "", false
	}

	type candidate struct {
		section   string
		itemIdx   int
		bulletIdx int
		priority  int
		id        string
	}

	var best *candidate
	consider := func(c candidate) {
		if best == nil || c.priority < best.priority ||
			(c.priority == best.priority && c.section == best.section && (c.itemIdx > best.itemIdx || (c.itemIdx == best.itemIdx && c.bulletIdx > best.bulletIdx))) {
			cp := c
			best = &cp
		}
	}

	minExpBullets := p.Rules.MinBulletsPerItem["experience"]
	for i := range p.Experience {
		if len(p.Experience[i].Bullets) <= minExpBullets {
			continue
		}
		for j, b := range p.Experience[i].Bullets {
			consider(candidate{
				section:   "experience",
				itemIdx:   i,
				bulletIdx: j,
				priority:  b.Priority,
				id:        b.ID,
			})
		}
	}

	minProjBullets := p.Rules.MinBulletsPerItem["projects"]
	for i := range p.Projects {
		if len(p.Projects[i].Bullets) <= minProjBullets {
			continue
		}
		for j, b := range p.Projects[i].Bullets {
			consider(candidate{
				section:   "projects",
				itemIdx:   i,
				bulletIdx: j,
				priority:  b.Priority,
				id:        b.ID,
			})
		}
	}

	if best != nil {
		switch best.section {
		case "experience":
			bs := p.Experience[best.itemIdx].Bullets
			p.Experience[best.itemIdx].Bullets = append(bs[:best.bulletIdx], bs[best.bulletIdx+1:]...)
		case "projects":
			bs := p.Projects[best.itemIdx].Bullets
			p.Projects[best.itemIdx].Bullets = append(bs[:best.bulletIdx], bs[best.bulletIdx+1:]...)
		}
		return best.id, true
	}

	minAch := p.Rules.MinItems["achievements"]
	if len(p.Achievements) > minAch {
		idx := 0
		for i := 1; i < len(p.Achievements); i++ {
			if p.Achievements[i].Priority <= p.Achievements[idx].Priority {
				idx = i
			}
		}
		id := p.Achievements[idx].ID
		p.Achievements = append(p.Achievements[:idx], p.Achievements[idx+1:]...)
		return id, true
	}

	return "", false
}

// CompileWithPageLimit renders and compiles p repeatedly up to maxPasses times until
// the PDF fits within p.Rules.MaxPages. If maxPasses is <= 0, DefaultMaxPagePasses is used.
// It mutates a working drop order directly on p so callers retain the exact trimmed profile.
func CompileWithPageLimit(ctx context.Context, p *profile.Profile, templatePath string, store *personal.Store, texPath string, maxPasses int) (CompileResult, error) {
	if p == nil {
		return CompileResult{}, fmt.Errorf("resume: nil profile")
	}
	if maxPasses <= 0 {
		maxPasses = DefaultMaxPagePasses
	}
	maxPages := p.Rules.MaxPages
	if maxPages < 1 {
		maxPages = 1
	}

	res := CompileResult{
		TexPath:  texPath,
		MaxPages: maxPages,
	}

	for pass := 1; pass <= maxPasses; pass++ {
		tex, err := Render(p, templatePath, store)
		if err != nil {
			return res, err
		}

		pdfPath, err := Compile(ctx, tex, texPath)
		if err != nil {
			return res, err
		}

		pages, err := CountPages(ctx, pdfPath)
		if err != nil {
			return res, err
		}

		res.PDFPath = pdfPath
		res.Pages = pages
		res.Passes = pass

		if pages <= maxPages {
			return res, nil
		}

		if pass == maxPasses {
			res.OverLimit = true
			res.Warning = fmt.Sprintf("resume still has %d pages (limit %d) after %d passes", pages, maxPages, maxPasses)
			return res, nil
		}

		droppedID, ok := DropLowestPriorityBullet(p)
		if !ok {
			res.OverLimit = true
			res.Warning = fmt.Sprintf("resume has %d pages (limit %d) and no more bullets can be dropped without violating section minimums", pages, maxPages)
			return res, nil
		}
		res.DroppedIDs = append(res.DroppedIDs, droppedID)
	}

	return res, nil
}
