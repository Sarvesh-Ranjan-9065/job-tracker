package resume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrLatexmkMissing is returned when latexmk is not installed or not on PATH.
var ErrLatexmkMissing = errors.New("resume: latexmk not found on PATH (install TeX Live, e.g. pacman -S texlive-latex texlive-latexextra texlive-fontsrecommended texlive-binextra)")

// Compile writes texContent to texPath and compiles it to PDF using latexmk.
// Returns the resulting PDF path.
func Compile(ctx context.Context, texContent, texPath string) (string, error) {
	outDir := filepath.Dir(texPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", fmt.Errorf("resume: create output dir %s: %w", outDir, err)
	}
	if err := os.WriteFile(texPath, []byte(texContent), 0o644); err != nil {
		return "", fmt.Errorf("resume: write tex %s: %w", texPath, err)
	}

	latexmkBin, err := exec.LookPath("latexmk")
	if err != nil {
		return "", ErrLatexmkMissing
	}

	cmd := exec.CommandContext(
		ctx,
		latexmkBin,
		"-pdf",
		"-interaction=nonstopmode",
		"-halt-on-error",
		"-output-directory="+outDir,
		texPath,
	)

	var stderr, stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("resume: latexmk failed: %w\n%s%s", err, stdout.String(), stderr.String())
	}

	pdfPath := strings.TrimSuffix(texPath, filepath.Ext(texPath)) + ".pdf"
	if _, err := os.Stat(pdfPath); err != nil {
		return "", fmt.Errorf("resume: expected pdf missing at %s: %w", pdfPath, err)
	}
	return pdfPath, nil
}
