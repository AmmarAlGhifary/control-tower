# control-tower

`tower` lets AI coding agents message each other. It types a message straight into another agent's
terminal, as if you had typed it. It works with any agent that runs in a tmux pane: Claude Code, Codex,
Gemini CLI, Kimi and others.

It pairs with [control](https://github.com/AmmarAlGhifary/control), the agent system skills
(one CONTROLLER plus workers in their own git worktrees), but works on its own too.

## Install

```bash
git clone https://github.com/AmmarAlGhifary/control-tower.git ~/.agents/control-tower
~/.agents/control-tower/install.sh
```

This links `tower` into `~/.local/bin` (change it with `TOWER_BIN_DIR`). You need tmux.

## Use it

```bash
tower callsign CONTROLLER                   # name this pane
tower who                                   # who is online
tower send MAIN-DEV "Fix the failing login test"
tower send CONTROLLER <<'EOT'               # longer messages
PASS | 3f2a1c9 | src/login/* | ./gradlew test
EOT
```

The message lands in the other agent's input, starting with `[TOWER from <SENDER>]` so the agent knows
it came from another agent and not from you. Nothing is saved to disk. Both agents must be in tmux on
the same machine.

Options:

- `--no-enter` pastes the message without submitting it.
- `--flat` sends it as one line, for agents that submit on every newline.
- `tower callsign NAME --force` takes a name another pane holds.
- `tower whoami` and `tower off` show or drop this pane's name.
- `TOWER_ENTER_DELAY` (default `0.4`) is the wait in seconds between paste and Enter.

## Tests

```bash
bash tests/tower_test.sh
```

## License

MIT
