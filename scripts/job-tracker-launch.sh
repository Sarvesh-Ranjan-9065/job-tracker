#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$ROOT_DIR"

# Read JT_PORT from .env if present without clobbering an explicit environment variable.
if [[ -z "${JT_PORT:-}" && -f "$ROOT_DIR/.env" ]]; then
  env_port="$(grep -E '^JT_PORT=' "$ROOT_DIR/.env" | tail -n 1 | cut -d'=' -f2- | tr -d "\"'[:space:]" || true)"
  if [[ -n "$env_port" ]]; then
    JT_PORT="$env_port"
  fi
fi

PORT="${JT_PORT:-47311}"
BASE_URL="http://127.0.0.1:${PORT}"
HEALTH_URL="${BASE_URL}/healthz"
BIN="$ROOT_DIR/bin/job-tracker"
LOG_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/job-tracker"
LOG_FILE="$LOG_DIR/server.log"

is_running() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsS --max-time 1 "$HEALTH_URL" >/dev/null 2>&1
  else
    python3 - <<PY >/dev/null 2>&1
import socket
s = socket.create_connection(("127.0.0.1", ${PORT}), timeout=0.5)
s.close()
PY
  fi
}

open_browser() {
  if command -v xdg-open >/dev/null 2>&1; then
    xdg-open "$BASE_URL" >/dev/null 2>&1 &
  else
    echo "Job Tracker is running at $BASE_URL"
  fi
}

# Single-instance behavior: open the browser directly when already listening.
if is_running; then
  open_browser
  exit 0
fi

if [[ ! -x "$BIN" ]]; then
  mkdir -p "$ROOT_DIR/bin"
  go build -o "$BIN" ./cmd/job-tracker
fi

mkdir -p "$LOG_DIR"
nohup "$BIN" serve >>"$LOG_FILE" 2>&1 </dev/null &

for _ in $(seq 1 50); do
  if is_running; then
    open_browser
    exit 0
  fi
  sleep 0.1
done

echo "job-tracker failed to become healthy on $BASE_URL; check $LOG_FILE" >&2
exit 1
