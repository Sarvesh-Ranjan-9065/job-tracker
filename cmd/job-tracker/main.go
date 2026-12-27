package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"job-tracker/internal/db"
	"job-tracker/internal/profile"
	"job-tracker/internal/resume"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	ctx := context.Background()
	var err error

	switch os.Args[1] {
	case "init-db":
		err = runInitDB(ctx, os.Args[2:])
	case "build":
		err = runBuild(ctx, os.Args[2:])
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`job-tracker (Phase 1 CLI)

Usage:
  job-tracker init-db [-db data/tracker.db]
  job-tracker build   [-profile path] [-template data/templates/base.tex] [-contact path] [-out data/drafts/base.tex] [-tex-only]`)
}

func runInitDB(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("init-db", flag.ContinueOnError)
	dbPath := fs.String("db", "data/tracker.db", "path to SQLite database file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	conn, err := db.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	var mode string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil {
		return err
	}
	fmt.Printf("initialized %s (journal_mode=%s)\n", *dbPath, mode)
	return nil
}

func runBuild(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	profilePath := fs.String("profile", "", "master YAML profile path (default: data/profile/profile.yaml, else profile.example.yaml)")
	templatePath := fs.String("template", "data/templates/base.tex", "LaTeX template path")
	contactPath := fs.String("contact", "", "local contact header path (default: data/templates/contact.tex, else contact.example.tex)")
	outTex := fs.String("out", "data/drafts/base.tex", "output .tex path")
	texOnly := fs.Bool("tex-only", false, "write .tex without running latexmk")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedProfile := pickFile(*profilePath, "data/profile/profile.yaml", "data/profile/profile.example.yaml")
	resolvedContact := pickFile(*contactPath, "data/templates/contact.tex", "data/templates/contact.example.tex")

	p, err := profile.Load(resolvedProfile)
	if err != nil {
		return err
	}

	tex, err := resume.Render(p, *templatePath, resolvedContact)
	if err != nil {
		return err
	}

	if *texOnly {
		if err := os.MkdirAll(filepath.Dir(*outTex), 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}
		if err := os.WriteFile(*outTex, []byte(tex), 0o644); err != nil {
			return fmt.Errorf("write tex %s: %w", *outTex, err)
		}
		fmt.Printf("rendered %s (from %s + %s)\n", *outTex, resolvedProfile, resolvedContact)
		return nil
	}

	pdfPath, err := resume.Compile(ctx, tex, *outTex)
	if err != nil {
		if errors.Is(err, resume.ErrLatexmkMissing) {
			fmt.Printf("rendered %s (from %s + %s)\n", *outTex, resolvedProfile, resolvedContact)
		}
		return err
	}

	fmt.Printf("built %s (tex=%s, profile=%s)\n", pdfPath, *outTex, resolvedProfile)
	return nil
}

func pickFile(explicit, preferred, fallback string) string {
	if explicit != "" {
		return explicit
	}
	if _, err := os.Stat(preferred); err == nil {
		return preferred
	}
	return fallback
}
