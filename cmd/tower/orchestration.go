package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/deliver"
	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
	"github.com/AmmarAlGhifary/control-tower/internal/sanitize"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

const (
	defaultMaxAgents = 8
	readyTimeout     = 60 * time.Second
	minStartup       = 2 * time.Second
	stopGrace        = 10 * time.Second
	outsideSession   = "tower"
)

func newSpawnCmd() *cobra.Command {
	var name, cwd string
	var split bool
	c := &cobra.Command{
		Use:   `spawn <agent> "<task>"|- [-- <agent args>]`,
		Short: "Start an agent in a new tmux window and hand it a task",
		Long: "Start an agent (claude, gemini, codex or any other command) in a new tmux window of the\n" +
			"caller's session, wait until it is ready, then give it the task. Outside tmux it uses a\n" +
			"session named \"tower\". Arguments after -- go to the agent unchanged.",
		Example: `  tower spawn gemini --name dev "Implement requirement 1 from SPEC.md. Report back when done."
  tower spawn codex --name tests --cwd ../app "Write tests for the parser"`,
		Args: func(cmd *cobra.Command, args []string) error {
			if n := cmd.ArgsLenAtDash(); n >= 0 && n != 2 || n < 0 && len(args) != 2 {
				return errors.New(`want: tower spawn <agent> "<task>" [-- <agent args>]`)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			task, err := readBody(args[1], cmd.InOrStdin())
			if err != nil {
				return err
			}
			e, err := loadEnv()
			if err != nil {
				return err
			}
			return e.spawn(cmd.OutOrStdout(), spawnRequest{agent: args[0], extra: args[2:], task: task, name: name, cwd: cwd, split: split})
		},
	}
	c.Flags().StringVar(&name, "name", "", "name for the agent (default <kind>-<n>)")
	c.Flags().StringVar(&cwd, "cwd", "", "working directory for the agent (default: the current one)")
	c.Flags().BoolVar(&split, "split", false, "open in a split of the caller's pane instead of a new window")
	return c
}

func newPeekCmd() *cobra.Command {
	var lines int
	c := &cobra.Command{
		Use:   "peek <name>",
		Short: "Print the last lines of an agent's screen",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := loadEnv()
			if err != nil {
				return err
			}
			target, err := e.resolve(args[0])
			if err != nil {
				return err
			}
			screen, err := e.tmux.Capture(target.Pane.ID, lines)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), lastLines(sanitize.String(screen), lines))
			return nil
		},
	}
	c.Flags().IntVarP(&lines, "lines", "n", 40, "number of lines")
	return c
}

func newWaitCmd() *cobra.Command {
	var idle bool
	var reply string
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "wait <name>",
		Short: "Wait until an agent is idle (default) or until it replies to a message",
		Long: "Block until the agent is idle, or with --reply until it replies to message <id>.\n" +
			"Exit codes: 0 done, 2 timed out, 1 other error. Keep the timeout short: agents' shell tools\n" +
			"time out on long commands. For long work, end your turn and let the reply arrive as a prompt.",
		Example: `  tower wait dev --idle --timeout 60s
  tower wait dev --reply 01JF8Z3K`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if idle && reply != "" {
				return errors.New("use --idle or --reply, not both")
			}
			e, err := loadEnv()
			if err != nil {
				return err
			}
			target, err := e.resolve(args[0])
			if err != nil {
				return err
			}
			if reply != "" {
				return e.waitReply(cmd.OutOrStdout(), target, reply, timeout)
			}
			return e.waitIdle(cmd.OutOrStdout(), target, timeout)
		},
	}
	c.Flags().BoolVar(&idle, "idle", false, "wait until the agent is idle (the default)")
	c.Flags().StringVar(&reply, "reply", "", "wait for the agent's reply to this message id")
	c.Flags().DurationVar(&timeout, "timeout", 90*time.Second, "give up after this long")
	return c
}

func newStopCmd() *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "stop <name>...",
		Short: "Stop agents and close their panes",
		Long:  "Send each agent its quit command, wait up to 10 s for it to exit, then close its pane.\n--force closes the pane at once.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := loadEnv()
			if err != nil {
				return err
			}
			var failed []string
			for _, name := range args {
				if err := e.stop(cmd.OutOrStdout(), name, force); err != nil {
					fmt.Fprintf(os.Stderr, "tower: %s: %v\n", name, err)
					failed = append(failed, name)
				}
			}
			if len(failed) > 0 {
				return &exitError{1, ""}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "close the pane at once")
	return c
}

type spawnRequest struct {
	agent, task, name, cwd string
	extra                  []string
	split                  bool
}

func (e *env) spawn(out io.Writer, r spawnRequest) error {
	ad := adapter.For(r.agent)
	if max := maxAgents(); e.spawnedCount() >= max {
		return fmt.Errorf("%d spawned agents are running, the limit (TOWER_MAX_AGENTS=%d); stop one first", e.spawnedCount(), max)
	}
	name, err := e.pickName(r.name, ad.BaseName())
	if err != nil {
		return err
	}
	cwd := r.cwd
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return err
		}
	}
	if cwd, err = filepath.Abs(cwd); err != nil {
		return err
	}

	var how []string
	switch {
	case r.split && e.me.Pane.ID == "":
		return errors.New("--split needs a caller inside a tmux pane")
	case r.split:
		how = []string{"split-window", "-t", e.me.Pane.ID}
	case e.me.Pane.ID != "":
		win, err := e.tmux.Run("display-message", "-p", "-t", e.me.Pane.ID, "#{window_id}")
		if err != nil {
			return err
		}
		how = []string{"new-window", "-a", "-t", win, "-n", name}
	case e.tmux.HasSession(outsideSession):
		how = []string{"new-window", "-t", outsideSession + ":", "-n", name}
	default:
		how = []string{"new-session", "-s", outsideSession, "-n", name}
	}
	argv := append(append([]string{}, ad.Command...), r.extra...)
	paneID, pid, err := e.tmux.NewPane(how, cwd, argv)
	if err != nil {
		return err
	}
	started := time.Now()
	meta := mailbox.AgentMeta{Pane: paneID, PID: pid, Name: name, Kind: ad.Kind, SpawnedBy: e.me.Name, Cwd: cwd, StartedAt: started.Format(time.RFC3339)}
	if err := e.store.SaveAgent(meta); err != nil {
		return err
	}
	if e.me.Pane.ID == "" {
		fmt.Fprintf(os.Stderr, "agents run in tmux session %q; watch them with: tmux attach -t %s\n", outsideSession, outsideSession)
	}

	m := &mailbox.Message{
		ID: mailbox.NewID(), From: e.me.Name, FromPane: e.me.Pane.ID, Sender: e.me.Kind, To: name, ToPane: paneID,
		Body: r.task, Task: true, CreatedAt: time.Now().Format(time.RFC3339),
	}
	if err := e.store.Enqueue(m, &mailbox.Target{Pane: paneID, PID: pid, Name: name}); err != nil {
		return err
	}
	if err := e.deliverTask(paneID, pid, ad.Kind, m.ID, started); err != nil {
		return err
	}
	if e.store.Delivered(paneID, m.ID) {
		fmt.Fprintf(out, "spawned %s (%s) in %s · task id %s\n", name, ad.Kind, paneID, m.ID)
		return nil
	}
	if err := startCourier(agents.Agent{Name: name, Kind: ad.Kind, Pane: tmux.Pane{ID: paneID, PID: pid}}, m.ID); err != nil {
		fmt.Fprintln(os.Stderr, "tower: could not start background delivery:", err)
	}
	fmt.Fprintf(out, "spawned %s (%s) in %s, but it did not become ready within %s; the task is queued · task id %s\n", name, ad.Kind, paneID, readyTimeout, m.ID)
	return &exitError{code: exitQueued}
}

// deliverTask waits until the new agent's screen has settled, then pastes its task.
func (e *env) deliverTask(pane string, pid int, kind, id string, started time.Time) error {
	d := e.deliverer(kind)
	for deadline := started.Add(readyTimeout); time.Now().Before(deadline); {
		if !e.tmux.Alive(pane) {
			return errors.New("the agent exited during startup; run the same command in a shell to see why")
		}
		if wait := minStartup - time.Since(started); wait > 0 {
			time.Sleep(wait)
			continue
		}
		if screen, err := e.tmux.Capture(pane, 0); err != nil || strings.TrimSpace(screen) == "" {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if _, err := d.Flush(tmux.Pane{ID: pane, PID: pid}); err != nil {
			return err
		}
		if e.store.Delivered(pane, id) {
			return nil
		}
	}
	return nil
}

func (e *env) waitIdle(out io.Writer, target agents.Agent, timeout time.Duration) error {
	d := e.deliverer(target.Kind)
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); {
		if !e.tmux.Alive(target.Pane.ID) {
			return fmt.Errorf("%s is gone", target.Name)
		}
		if idle, err := d.Idle(target.Pane); err == nil && idle {
			fmt.Fprintf(out, "%s is idle\n", target.Name)
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return &exitError{exitQueued, fmt.Sprintf("timed out after %s; %s is still busy", timeout, target.Name)}
}

func (e *env) waitReply(out io.Writer, target agents.Agent, id string, timeout time.Duration) error {
	orig, err := e.store.Find(id)
	if err != nil {
		return &exitError{exitUnknown, fmt.Sprintf("%v: %s", err, id)}
	}
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		for _, m := range e.store.Log() {
			fromTarget := m.FromPane == target.Pane.ID || strings.EqualFold(m.From, target.Name)
			if m.ReplyTo != orig.ID || !fromTarget {
				continue
			}
			if m.ToPane != "" && m.ToPane == e.me.Pane.ID {
				e.store.Claim(m.ToPane, m.ID) // printed here, so it is not pasted as well
			}
			fmt.Fprintln(out, deliver.Format(m))
			return nil
		}
	}
	return &exitError{exitQueued, fmt.Sprintf("timed out after %s; no reply from %s to %s yet", timeout, target.Name, orig.ID)}
}

func (e *env) stop(out io.Writer, name string, force bool) error {
	target, err := e.resolve(name)
	if err != nil {
		return err
	}
	if target.Pane.ID == e.me.Pane.ID {
		return errors.New("that is this pane; an agent cannot stop itself")
	}
	pane := target.Pane.ID
	if !force {
		ad := adapter.ForKind(target.Kind)
		if target.Pane.InMode {
			_ = e.tmux.LeaveMode(pane)
		}
		if ad.QuitText != "" {
			err = e.tmux.TypeText(pane, ad.QuitText)
		} else {
			for _, k := range ad.QuitKeys {
				if err = e.tmux.SendKeys(pane, k); err != nil {
					break
				}
				time.Sleep(300 * time.Millisecond)
			}
		}
		for deadline := time.Now().Add(stopGrace); err == nil && time.Now().Before(deadline) && e.tmux.Alive(pane) && e.stillRunning(target); {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if e.tmux.Alive(pane) {
		if err := e.tmux.KillPane(pane); err != nil {
			return err
		}
	}
	e.store.RemoveAgent(pane)
	fmt.Fprintf(out, "stopped %s\n", target.Name)
	return nil
}

// stillRunning reports whether a hand-started agent still runs in its pane (a spawned agent's
// pane closes by itself when the agent exits).
func (e *env) stillRunning(a agents.Agent) bool {
	if a.SpawnedBy != "" || a.Kind == agents.KindUnknown {
		return true
	}
	fresh, err := loadEnv()
	if err != nil {
		return true
	}
	for _, f := range fresh.agents {
		if f.Pane.ID == a.Pane.ID {
			return true
		}
	}
	return false
}

func (e *env) resolve(name string) (agents.Agent, error) {
	a, err := agents.Resolve(name, e.agents, e.panes)
	if err != nil {
		e.printPs(os.Stderr, e.psRows())
		return a, &exitError{exitUnknown, fmt.Sprintf("%v: %s", err, name)}
	}
	return a, nil
}

func (e *env) pickName(want, base string) (string, error) {
	taken := func(n string) bool {
		for _, a := range e.agents {
			if strings.EqualFold(a.Name, n) {
				return true
			}
		}
		return false
	}
	if want != "" {
		if !agents.ValidName(want) || strings.Contains(want, ".") || strings.Contains(want, ":") {
			return "", fmt.Errorf("invalid name %q: use letters, digits, - and _", want)
		}
		if taken(want) {
			return "", fmt.Errorf("an agent named %s is already running", want)
		}
		return want, nil
	}
	for n := 1; ; n++ {
		if name := fmt.Sprintf("%s-%d", base, n); !taken(name) {
			return name, nil
		}
	}
}

func (e *env) spawnedCount() int {
	n := 0
	for _, a := range e.agents {
		if a.SpawnedBy != "" {
			n++
		}
	}
	return n
}

func maxAgents() int {
	if n, err := strconv.Atoi(os.Getenv("TOWER_MAX_AGENTS")); err == nil && n > 0 {
		return n
	}
	return defaultMaxAgents
}

// lastLines returns the last n lines of s, ignoring trailing blank lines.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n "), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
