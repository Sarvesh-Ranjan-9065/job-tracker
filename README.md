# Job Tracker

Local-first job application tracker and LaTeX resume tailorer (Arch Linux).
See `plans/job_tracker_project_plan.md` for the full plan (gitignored locally).

## Structure

```text
cmd/job-tracker/        CLI / local server entry point
internal/
  config/               App paths, port, local auth token, backup settings
  db/                   SQLite (WAL) connection, migrations/, VACUUM INTO backup
  profile/              Master YAML profile loader & ID/field validator
  resume/               Safe LaTeX escaping, bold spans, template render, latexmk build
  tailor/               PII redaction, Gemini provider, validator, snapshot writer (Phase 2)
  web/                  HTTP handlers, HTML templates/, static/ assets (Phase 3)
data/
  profile/              Master YAML profile (personal *.yaml gitignored; example tracked)
  templates/            LaTeX templates + local-only contact.tex (gitignored)
  drafts/               Generated .tex / .pdf / snapshot files (gitignored)
  fixtures/             Anonymized job descriptions for testing
scripts/                Arch .desktop launcher & helper scripts (Phase 4)
Makefile                Quick targets for building and running individual tests
```

## Phase 1 Quick Start

```bash
# 1. Run individual or all tests
make test
make test-db
make test-profile
make test-resume

# 2. Initialize the local SQLite database (WAL mode)
make init-db

# 3. Copy example files for your real data (both gitignored)
cp data/profile/profile.example.yaml data/profile/profile.yaml
cp data/templates/contact.example.tex data/templates/contact.tex

# 4. Build resume without AI
make render-tex   # writes data/drafts/base.tex (no latexmk needed)
make build-pdf    # compiles data/drafts/base.pdf via latexmk
```

Note: `latexmk` / TeX Live is required for `make build-pdf` (on Arch: `sudo pacman -S texlive-latex texlive-latexextra texlive-fontsrecommended texlive-binextra`).

## Phase 2 Tailoring CLI

```bash
# Run Phase 2 unit tests
make test-tailor

# Preview PII-redacted request without calling Gemini
make tailor-dry

# Run tailoring against a job description (requires GEMINI_API_KEY)
export GEMINI_API_KEY="your-api-key"
go run ./cmd/job-tracker tailor -jd data/fixtures/01_backend_intern.txt -out data/drafts/backend_intern.tex
```

Optional environment variables:
- `GEMINI_API_KEY`: required for live Gemini API calls (sent via `x-goog-api-key` header).
- `GEMINI_MODEL`: optional model override (default: `gemini-2.5-flash`).
