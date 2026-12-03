#!/usr/bin/env bash
# End-to-end test for bin/tower on a private tmux server. Receivers are `cat` processes writing to files.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TOWER="$ROOT/bin/tower"
SOCK="tower-test-$$"
WORK="$(mktemp -d)"
export TOWER_TMUX="tmux -L $SOCK -f /dev/null"
export TOWER_ENTER_DELAY=0.1
FAILS=0

cleanup() { tmux -L "$SOCK" kill-server 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT

ok() { echo "PASS  $1"; }
bad() { echo "FAIL  $1"; FAILS=$((FAILS + 1)); }
check() { if eval "$2"; then ok "$1"; else bad "$1"; fi; }

# Wait up to ~3s for a file to contain a fixed string.
wait_for() {
  local i=0
  while [ $i -lt 30 ]; do
    grep -qF -- "$2" "$1" 2>/dev/null && return 0
    sleep 0.1; i=$((i + 1))
  done
  return 1
}

tmux -L "$SOCK" -f /dev/null new-session -d -s t -x 200 -y 50 "stty -echo; cat > '$WORK/a.out'"
tmux -L "$SOCK" new-window -t t:1 "stty -echo; cat > '$WORK/b.out'"
A="$(tmux -L "$SOCK" display-message -p -t t:0 '#{pane_id}')"
B="$(tmux -L "$SOCK" display-message -p -t t:1 '#{pane_id}')"

out="$(TMUX_PANE=$A "$TOWER" callsign controller)"
check "callsign registers and uppercases" '[ "$out" = "callsign CONTROLLER on pane $A" ]'
TMUX_PANE=$B "$TOWER" callsign MAIN-DEV >/dev/null

check "whoami" '[ "$(TMUX_PANE=$A "$TOWER" whoami)" = CONTROLLER ]'
check "who lists both" '[ "$("$TOWER" who | grep -cE "^(CONTROLLER|MAIN-DEV) ")" = 2 ]'
check "pane title set" '[ "$(tmux -L "$SOCK" display-message -p -t "$B" "#{pane_title}")" = MAIN-DEV ]'

TMUX_PANE=$B "$TOWER" callsign CONTROLLER >/dev/null 2>&1; rc=$?
check "duplicate callsign rejected" '[ $rc -ne 0 ] && [ "$(TMUX_PANE=$A "$TOWER" whoami)" = CONTROLLER ]'

TMUX_PANE=$A "$TOWER" send main-dev "Build the login screen" >/dev/null
check "send delivers with sender prefix" 'wait_for "$WORK/b.out" "[TOWER from CONTROLLER] Build the login screen"'

printf 'line one\nline two\n' | TMUX_PANE=$B "$TOWER" send CONTROLLER >/dev/null
check "stdin multi-line delivered" 'wait_for "$WORK/a.out" "line two" && grep -qF "[TOWER from MAIN-DEV] line one" "$WORK/a.out"'

"$TOWER" send CONTROLLER "from outside tmux" >/dev/null
check "unregistered sender labelled" 'wait_for "$WORK/a.out" "[TOWER from UNREGISTERED] from outside tmux"'

TMUX_PANE=$A "$TOWER" send --flat MAIN-DEV "$(printf 'x\ny')" >/dev/null
check "--flat joins lines" 'wait_for "$WORK/b.out" "[TOWER from CONTROLLER] x y"'

"$TOWER" send NOBODY "hi" >/dev/null 2>&1; rc=$?
check "unknown target fails" '[ $rc -ne 0 ]'

TMUX_PANE=$A "$TOWER" send CONTROLLER "me" >/dev/null 2>&1; rc=$?
check "send to self refused" '[ $rc -ne 0 ]'

"$TOWER" send "bad name!" "hi" >/dev/null 2>&1; rc=$?
check "invalid callsign rejected" '[ $rc -ne 0 ]'

TMUX_PANE=$B "$TOWER" callsign CONTROLLER --force >/dev/null
check "--force takes callsign" '[ "$(TMUX_PANE=$B "$TOWER" whoami)" = CONTROLLER ] && ! TMUX_PANE=$A "$TOWER" whoami >/dev/null 2>&1'

TMUX_PANE=$B "$TOWER" off >/dev/null
check "off removes callsign" '! TMUX_PANE=$B "$TOWER" whoami >/dev/null 2>&1'

echo
if [ "$FAILS" = 0 ]; then echo "ALL PASS"; else echo "$FAILS FAILED"; exit 1; fi
