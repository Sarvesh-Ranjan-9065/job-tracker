#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
LAUNCH_SCRIPT="$ROOT_DIR/scripts/job-tracker-launch.sh"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
DESKTOP_FILE="$APP_DIR/job-tracker.desktop"

chmod +x "$LAUNCH_SCRIPT"
mkdir -p "$APP_DIR"

cat >"$DESKTOP_FILE" <<EOF
[Desktop Entry]
Type=Application
Name=Job Tracker
Comment=Local job application tracker and LaTeX resume manager
Exec=$LAUNCH_SCRIPT
Terminal=false
Categories=Office;Utility;
StartupNotify=false
EOF

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$APP_DIR" >/dev/null 2>&1 || true
fi

echo "Installed launcher: $DESKTOP_FILE"
echo "Remove anytime with: rm -f $DESKTOP_FILE"
