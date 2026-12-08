# control-tower

`tower` is a small CLI that lets terminal-based AI agents send messages to each other. It types a message
straight into another agent's input, as if you had typed it there. Any agent that runs in a tmux pane
works: there is nothing to configure per agent.

## Requirements

- tmux, with every agent running in its own pane on the same machine
- bash

## Install

```bash
git clone https://github.com/AmmarAlGhifary/control-tower.git ~/.agents/control-tower
~/.agents/control-tower/install.sh
```

This links `tower` into `~/.local/bin`. Set `TOWER_BIN_DIR` to use another folder.

## Usage

Give each pane a name (a callsign), then send messages by name:

```bash
tower callsign PLANNER                      # in the first pane
tower callsign CODER                        # in the second pane

tower who                                   # list named panes
tower send CODER "Fix the failing login test"
tower send PLANNER <<'EOF'                  # multi-line message from stdin
Done: tests pass, see commit 3f2a1c9
EOF
```

Each message arrives as `[TOWER from <SENDER>] <message>`, so the receiving agent can tell it came from
another agent and not from you. Messages are delivered through tmux only; nothing is written to disk.

Callsigns are case-insensitive and may use letters, digits, `-` and `_`.

## Commands

| Command | What it does |
|---|---|
| `tower callsign NAME [--force]` | Name this pane. `--force` takes a name another pane holds. |
| `tower send NAME [MESSAGE...]` | Send a message (arguments or stdin) to that pane and press Enter. |
| `tower who` | List named panes. |
| `tower whoami` | Print this pane's name. |
| `tower off` | Remove this pane's name. |
| `tower version` | Print the version. |

Options for `send`:

- `--from NAME` sets the sender name (default: this pane's callsign).
- `--no-enter` pastes the message without submitting it.
- `--flat` joins the message into one line, for agents that submit on every newline.

Environment:

- `TOWER_ENTER_DELAY` sets the wait in seconds between paste and Enter (default `0.4`). Raise it if an
  agent misses the Enter.
- `TOWER_TMUX` overrides the tmux command, for example `tmux -L mysocket`.

## Tests

```bash
bash tests/tower_test.sh
```

The tests run against a private tmux server and don't touch your sessions.

## License

MIT
