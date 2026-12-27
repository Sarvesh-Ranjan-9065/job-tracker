package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"job-tracker/internal/backup"
	"job-tracker/internal/config"
	"job-tracker/internal/db"
	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
	"job-tracker/internal/resume"
	"job-tracker/internal/store"
	"job-tracker/internal/tailor"
	"job-tracker/internal/web"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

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
	case "tailor":
		err = runTailor(ctx, os.Args[2:])
	case "serve":
		err = runServe(ctx, os.Args[2:])
	case "backup":
		err = runBackup(ctx, os.Args[2:])
	case "verify-backup":
		err = runVerifyBackup(ctx, os.Args[2:])
	case "restore":
		err = runRestore(ctx, os.Args[2:])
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
	fmt.Println(`job-tracker CLI

Usage:
  job-tracker init-db       [-db data/tracker.db]
  job-tracker build         [-profile path] [-personal path] [-template data/templates/base.tex] [-out data/drafts/base.tex] [-tex-only]
  job-tracker tailor        -jd path [-profile path] [-personal path] [-template data/templates/base.tex] [-out data/drafts/tailored.tex] [-snapshot path] [-max-passes 3] [-redact term1,term2] [-tex-only] [-dry-run]
  job-tracker serve         [-port 47311] [-db data/tracker.db] [-profile path] [-personal path] [-template data/templates/base.tex] [-drafts data/drafts] [-backup-dir data/backups] [-offdisk-dir path]
  job-tracker backup        [-db data/tracker.db] [-backup-dir data/backups] [-offdisk-dir path]
  job-tracker verify-backup -file path
  job-tracker restore       -from path [-to data/tracker.db] [-force]`)
}

func runInitDB(ctx context.Context, args []string) error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("init-db", flag.ContinueOnError)
	dbPath := fs.String("db", cfg.DBPath, "path to SQLite database file")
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
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	profilePath := fs.String("profile", "", "master YAML profile path (default: config/env)")
	personalPath := fs.String("personal", "", "local personal.env path (default: config/env)")
	templatePath := fs.String("template", cfg.TemplatePath, "LaTeX template path")
	outTex := fs.String("out", filepath.Join(cfg.DraftsDir, "base.tex"), "output .tex path")
	texOnly := fs.Bool("tex-only", false, "write .tex without running latexmk")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedProfile := pickFile(*profilePath, cfg.ProfilePath, "data/profile/profile.example.yaml")
	resolvedPersonal := pickFile(*personalPath, cfg.PersonalPath, "data/personal.env.example")

	p, err := profile.Load(resolvedProfile)
	if err != nil {
		return err
	}
	pStore, err := personal.Load(resolvedPersonal)
	if err != nil {
		return err
	}

	if *texOnly {
		tex, err := resume.Render(p, *templatePath, pStore)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(*outTex), 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}
		if err := os.WriteFile(*outTex, []byte(tex), 0o644); err != nil {
			return fmt.Errorf("write tex %s: %w", *outTex, err)
		}
		fmt.Printf("rendered %s (from %s + %s)\n", *outTex, resolvedProfile, resolvedPersonal)
		return nil
	}

	res, err := resume.CompileWithPageLimit(ctx, p, *templatePath, pStore, *outTex, resume.DefaultMaxPagePasses)
	if err != nil {
		if errors.Is(err, resume.ErrLatexmkMissing) {
			fmt.Printf("rendered %s (from %s + %s)\n", *outTex, resolvedProfile, resolvedPersonal)
		}
		return err
	}

	fmt.Printf("built %s (pages=%d/%d, passes=%d, tex=%s)\n", res.PDFPath, res.Pages, res.MaxPages, res.Passes, res.TexPath)
	if len(res.DroppedIDs) > 0 {
		fmt.Printf("dropped IDs to meet page limit: %s\n", strings.Join(res.DroppedIDs, ", "))
	}
	if res.Warning != "" {
		fmt.Printf("warning: %s\n", res.Warning)
	}
	return nil
}

func runTailor(ctx context.Context, args []string) error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("tailor", flag.ContinueOnError)
	jdPath := fs.String("jd", "", "path to job description text file")
	profilePath := fs.String("profile", "", "master YAML profile path (default: config/env)")
	personalPath := fs.String("personal", "", "local personal.env path (default: config/env)")
	templatePath := fs.String("template", cfg.TemplatePath, "LaTeX template path")
	outTex := fs.String("out", filepath.Join(cfg.DraftsDir, "tailored.tex"), "output .tex path")
	snapshotPath := fs.String("snapshot", "", "output JSON snapshot path (default: <out>.json)")
	maxPasses := fs.Int("max-passes", resume.DefaultMaxPagePasses, "maximum page-limit compile passes")
	redactCSV := fs.String("redact", "", "comma-separated extra terms to redact before sending to the model")
	texOnly := fs.Bool("tex-only", false, "write .tex and snapshot without running latexmk")
	dryRun := fs.Bool("dry-run", false, "print redacted prompt summary without calling the LLM provider")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *jdPath == "" {
		return fmt.Errorf("-jd is required")
	}
	jdBytes, err := os.ReadFile(*jdPath)
	if err != nil {
		return fmt.Errorf("read jd %s: %w", *jdPath, err)
	}

	resolvedProfile := pickFile(*profilePath, cfg.ProfilePath, "data/profile/profile.example.yaml")
	resolvedPersonal := pickFile(*personalPath, cfg.PersonalPath, "data/personal.env.example")

	master, err := profile.Load(resolvedProfile)
	if err != nil {
		return err
	}
	pStore, err := personal.Load(resolvedPersonal)
	if err != nil {
		return err
	}

	// Always scrub personal.env values if they appear inside the JD or profile text.
	extraTerms := pStore.RedactionTerms()
	if *redactCSV != "" {
		for _, part := range strings.Split(*redactCSV, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				extraTerms = append(extraTerms, trimmed)
			}
		}
	}

	if *dryRun {
		engine := tailor.NewEngine(nil, tailor.ValidateOptions{}, extraTerms...)
		req, count, err := engine.PrepareRequest(master, string(jdBytes))
		if err != nil {
			return err
		}
		summary, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			return err
		}
		fmt.Printf("dry-run: prepared redacted prompt (%d redactions, profile=%s, personal=%s, jd=%s)\n",
			count, resolvedProfile, resolvedPersonal, *jdPath)
		fmt.Println(string(summary))
		return nil
	}

	provider, err := tailor.NewProviderFromEnv()
	if err != nil {
		return err
	}

	engine := tailor.NewEngine(provider, tailor.ValidateOptions{}, extraTerms...)
	result, err := engine.Run(ctx, master, string(jdBytes))
	if err != nil {
		return err
	}

	snap := *snapshotPath
	if snap == "" {
		snap = strings.TrimSuffix(*outTex, filepath.Ext(*outTex)) + ".json"
	}
	if err := tailor.SaveSnapshot(snap, result); err != nil {
		return err
	}

	fmt.Printf("model=%s redactions=%d diffs=%d warnings=%d snapshot=%s\n",
		result.Model, result.PromptRedactions, len(result.Diffs), len(result.Warnings), snap)
	for _, w := range result.Warnings {
		fmt.Printf("warning [%s]: %s\n", w.Code, w.Message)
	}
	for _, d := range result.Diffs {
		fmt.Printf("\n[%s / %s]\n  original : %s\n  rewritten: %s\n", d.Section, d.ID, d.Original, d.Rewritten)
	}

	if *texOnly {
		tex, err := resume.Render(result.Profile, *templatePath, pStore)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(*outTex), 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}
		if err := os.WriteFile(*outTex, []byte(tex), 0o644); err != nil {
			return fmt.Errorf("write tex %s: %w", *outTex, err)
		}
		fmt.Printf("\nrendered %s\n", *outTex)
		return nil
	}

	compileRes, err := resume.CompileWithPageLimit(ctx, result.Profile, *templatePath, pStore, *outTex, *maxPasses)
	if err != nil {
		return err
	}
	fmt.Printf("\nbuilt %s (pages=%d/%d, passes=%d, tex=%s)\n",
		compileRes.PDFPath, compileRes.Pages, compileRes.MaxPages, compileRes.Passes, compileRes.TexPath)
	if len(compileRes.DroppedIDs) > 0 {
		fmt.Printf("dropped IDs to meet page limit: %s\n", strings.Join(compileRes.DroppedIDs, ", "))
	}
	if compileRes.Warning != "" {
		fmt.Printf("warning: %s\n", compileRes.Warning)
	}
	return nil
}

func runServe(ctx context.Context, args []string) error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fs.Int("port", cfg.Port, "TCP port to listen on (always bound to 127.0.0.1)")
	dbPath := fs.String("db", cfg.DBPath, "SQLite database path")
	profilePath := fs.String("profile", cfg.ProfilePath, "master YAML profile path")
	personalPath := fs.String("personal", cfg.PersonalPath, "local personal.env path")
	templatePath := fs.String("template", cfg.TemplatePath, "LaTeX template path")
	draftsDir := fs.String("drafts", cfg.DraftsDir, "directory for generated drafts")
	backupDir := fs.String("backup-dir", cfg.BackupDir, "local directory for SQLite backups on stop")
	offDiskDir := fs.String("offdisk-dir", cfg.OffDiskBackupDir, "optional off-disk directory for backups on stop")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg.Host = config.DefaultHost
	cfg.Port = *port
	cfg.DBPath = *dbPath
	cfg.ProfilePath = *profilePath
	cfg.PersonalPath = *personalPath
	cfg.TemplatePath = *templatePath
	cfg.DraftsDir = *draftsDir
	cfg.BackupDir = *backupDir
	cfg.OffDiskBackupDir = *offDiskDir

	apiToken, err := cfg.LoadOrCreateAPIToken()
	if err != nil {
		return err
	}

	conn, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	srv, err := web.NewServer(cfg, store.New(conn), apiToken)
	if err != nil {
		return err
	}

	var backupOnce sync.Once
	var lastReport web.StopReport
	runBackupOnce := func(bCtx context.Context) web.StopReport {
		backupOnce.Do(func() {
			tCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
			defer cancel()
			res, bErr := backup.Run(tCtx, conn, cfg.BackupDir, cfg.OffDiskBackupDir)
			if bErr != nil {
				lastReport.Error = bErr.Error()
				fmt.Fprintf(os.Stderr, "warning: backup failed on stop: %v\n", bErr)
				return
			}
			lastReport.LocalBackup = res.LocalPath
			lastReport.OffDiskBackup = res.OffDiskPath
			lastReport.OffDiskWarning = res.OffDiskWarning
			fmt.Printf("backup saved: %s\n", res.LocalPath)
			if res.OffDiskPath != "" {
				fmt.Printf("off-disk backup saved: %s\n", res.OffDiskPath)
			}
			if res.OffDiskWarning != "" {
				fmt.Fprintf(os.Stderr, "warning: %s\n", res.OffDiskWarning)
			}
		})
		return lastReport
	}

	stopCh := make(chan struct{}, 1)
	srv.SetShutdownFunc(func(rCtx context.Context) web.StopReport {
		report := runBackupOnce(rCtx)
		go func() {
			time.Sleep(250 * time.Millisecond)
			select {
			case stopCh <- struct{}{}:
			default:
			}
		}()
		return report
	})

	sigCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	httpSrv := srv.HTTPServer()
	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("job-tracker listening on http://%s (db=%s, profile=%s, personal=%s)\n",
			cfg.Addr(), cfg.DBPath, cfg.ProfilePath, cfg.PersonalPath)
		errCh <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-stopCh:
	case <-sigCtx.Done():
		runBackupOnce(context.Background())
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		return err
	}
	return nil
}

func runBackup(ctx context.Context, args []string) error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	dbPath := fs.String("db", cfg.DBPath, "SQLite database path")
	backupDir := fs.String("backup-dir", cfg.BackupDir, "local directory for SQLite backups")
	offDiskDir := fs.String("offdisk-dir", cfg.OffDiskBackupDir, "optional off-disk directory for backups")
	if err := fs.Parse(args); err != nil {
		return err
	}

	conn, err := db.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	res, err := backup.Run(ctx, conn, *backupDir, *offDiskDir)
	if err != nil {
		return err
	}
	fmt.Printf("local backup: %s\n", res.LocalPath)
	if res.OffDiskPath != "" {
		fmt.Printf("off-disk backup: %s\n", res.OffDiskPath)
	}
	if res.OffDiskWarning != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", res.OffDiskWarning)
	}
	return nil
}

func runVerifyBackup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("verify-backup", flag.ContinueOnError)
	filePath := fs.String("file", "", "path to SQLite backup file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *filePath == "" {
		return fmt.Errorf("-file is required")
	}

	counts, err := backup.Verify(ctx, *filePath)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fmt.Printf("backup ok: %s\n", *filePath)
	for _, k := range keys {
		fmt.Printf("  %s: %d\n", k, counts[k])
	}
	return nil
}

func runRestore(ctx context.Context, args []string) error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fromPath := fs.String("from", "", "path to SQLite backup file")
	toPath := fs.String("to", cfg.DBPath, "destination database path")
	force := fs.Bool("force", false, "overwrite destination database if it already exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *fromPath == "" {
		return fmt.Errorf("-from is required")
	}

	if err := backup.Restore(ctx, *fromPath, *toPath, *force); err != nil {
		return err
	}
	fmt.Printf("restored %s -> %s\n", *fromPath, *toPath)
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
