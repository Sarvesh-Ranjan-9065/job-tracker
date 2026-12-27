BIN := bin/job-tracker

.PHONY: help build test test-db test-personal test-profile test-resume test-tailor test-store test-web init-db render-tex build-pdf tailor-dry serve vet clean

help:
	@echo "Targets:"
	@echo "  make test          Run all Go tests"
	@echo "  make test-db       Run SQLite schema/WAL/backup tests"
	@echo "  make test-personal Run local personal.env loader and redaction-term tests"
	@echo "  make test-profile  Run master YAML profile validation tests"
	@echo "  make test-resume   Run LaTeX escaping, rendering, and page-limit tests"
	@echo "  make test-tailor   Run redaction, validator, and tailoring engine tests"
	@echo "  make test-store    Run SQLite application/document repository tests"
	@echo "  make test-web      Run localhost web UI, CSRF, diff, and lock tests"
	@echo "  make vet           Run go vet"
	@echo "  make build         Build $(BIN)"
	@echo "  make serve         Run local tracker web UI on http://127.0.0.1:47311"
	@echo "  make init-db       Initialize data/tracker.db in WAL mode"
	@echo "  make render-tex    Render data/drafts/base.tex from YAML (no AI, no latexmk)"
	@echo "  make build-pdf     Render .tex and compile PDF via latexmk with page-limit check"
	@echo "  make tailor-dry    Show PII-redacted tailoring payload for fixture 01 (no API call)"
	@echo "  make clean         Remove bin/ and generated artifacts in data/drafts/"

build:
	go build -o $(BIN) ./cmd/job-tracker

test:
	go test -v ./...

test-db:
	go test -v ./internal/db

test-personal:
	go test -v ./internal/personal

test-profile:
	go test -v ./internal/profile

test-resume:
	go test -v ./internal/resume

test-tailor:
	go test -v ./internal/tailor

test-store:
	go test -v ./internal/store

test-web:
	go test -v ./internal/web

serve:
	go run ./cmd/job-tracker serve

vet:
	go vet ./...

init-db:
	go run ./cmd/job-tracker init-db

render-tex:
	go run ./cmd/job-tracker build -tex-only

build-pdf:
	go run ./cmd/job-tracker build

tailor-dry:
	go run ./cmd/job-tracker tailor -jd data/fixtures/01_backend_intern.txt -dry-run

clean:
	rm -rf bin
	find data/drafts -mindepth 1 ! -name '.gitkeep' -delete
