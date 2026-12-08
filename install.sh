#!/usr/bin/env bash
# Link the tower CLI into ~/.local/bin (or $TOWER_BIN_DIR). Safe to re-run.
set -euo pipefail

REPO="$(cd "$(dirname "$0")" && pwd)"
BIN="${TOWER_BIN_DIR:-$HOME/.local/bin}"

mkdir -p "$BIN"
ln -sfn "$REPO/bin/tower" "$BIN/tower"
echo "cli    $BIN/tower"
case ":$PATH:" in *":$BIN:"*) ;; *) echo "note   add $BIN to PATH to use tower" ;; esac
command -v tmux >/dev/null || echo "note   tower needs tmux (brew install tmux / apt install tmux)"
