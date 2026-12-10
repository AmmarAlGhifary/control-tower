// Package tmux runs the tmux binary and parses its format-string output.
package tmux

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Server addresses one tmux server. An empty Server means the default server, or the one
// named by $TMUX when running inside a pane.
type Server struct {
	Socket string   // passed as -L
	Config string   // passed as -f; empty keeps tmux's default
	Extra  []string // extra global arguments, from TOWER_TMUX
	Env    []string // extra environment for the tmux client (and a server it starts)
}

// FromEnv returns the server named by TOWER_TMUX (extra global args such as "-L sock"), or the default.
func FromEnv() Server {
	return Server{Extra: strings.Fields(os.Getenv("TOWER_TMUX"))}
}

// Pane is one tmux pane as reported by list-panes.
type Pane struct {
	ID          string // such as %3
	PID         int    // the pane's root process
	Session     string
	WindowIndex int
	WindowName  string
	PaneIndex   int
	Command     string // pane_current_command
	Path        string // pane_current_path
	InMode      bool   // copy mode or another mode is active
}

const paneFormat = "#{pane_id}\t#{pane_pid}\t#{session_name}\t#{window_index}\t#{window_name}\t#{pane_index}\t#{pane_current_command}\t#{pane_current_path}\t#{pane_in_mode}"

// Panes lists every pane on the server. A server that is not running has no panes.
func (s Server) Panes() ([]Pane, error) {
	out, err := s.Run("list-panes", "-a", "-F", paneFormat)
	if err != nil {
		if strings.Contains(err.Error(), "no server running") || strings.Contains(err.Error(), "error connecting") {
			return nil, nil
		}
		return nil, err
	}
	var panes []Pane
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 9 {
			continue
		}
		pid, _ := strconv.Atoi(f[1])
		wi, _ := strconv.Atoi(f[3])
		pi, _ := strconv.Atoi(f[5])
		panes = append(panes, Pane{
			ID: f[0], PID: pid, Session: f[2], WindowIndex: wi, WindowName: f[4],
			PaneIndex: pi, Command: f[6], Path: f[7], InMode: f[8] == "1",
		})
	}
	return panes, nil
}

// PaneIDs lists the ids of every pane on the server, such as %3.
func (s Server) PaneIDs() ([]string, error) {
	panes, err := s.Panes()
	ids := make([]string, len(panes))
	for i, p := range panes {
		ids[i] = p.ID
	}
	return ids, err
}

// Capture returns the visible screen of a pane plus up to lines of history, as plain text.
func (s Server) Capture(pane string, lines int) (string, error) {
	return s.Run("capture-pane", "-p", "-J", "-t", pane, "-S", strconv.Itoa(-lines))
}

// Paste types text into a pane as one bracketed paste, waits submitDelay, then presses Enter.
func (s Server) Paste(pane, text string, submitDelay time.Duration, enter bool) error {
	buf := fmt.Sprintf("tower-%d-%d", os.Getpid(), time.Now().UnixNano())
	if _, err := s.RunInput(text, "load-buffer", "-b", buf, "-"); err != nil {
		return err
	}
	if _, err := s.Run("paste-buffer", "-p", "-d", "-b", buf, "-t", pane); err != nil {
		_, _ = s.Run("delete-buffer", "-b", buf)
		return err
	}
	if !enter {
		return nil
	}
	time.Sleep(submitDelay)
	_, err := s.Run("send-keys", "-t", pane, "Enter")
	return err
}

// RecentInput reports whether a client showing pane had keyboard or mouse input within d.
// tmux keeps client activity in whole seconds, so d is rounded up to a second.
func (s Server) RecentInput(pane string, d time.Duration) bool {
	out, err := s.Run("list-clients", "-F", "#{client_activity}\t#{pane_id}")
	if err != nil {
		return false
	}
	now := time.Now().Unix()
	for _, line := range strings.Split(out, "\n") {
		at, id, ok := strings.Cut(line, "\t")
		secs, err := strconv.ParseInt(at, 10, 64)
		if ok && err == nil && id == pane && now-secs <= int64((d+time.Second-1)/time.Second) {
			return true
		}
	}
	return false
}

// PanePID returns the root process of a pane.
func (s Server) PanePID(pane string) (int, error) {
	out, err := s.Run("display-message", "-p", "-t", pane, "#{pane_pid}")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// NewPane starts argv in a new pane and returns the pane's id and root pid. how is the tmux command
// and its placement flags, such as {"new-window", "-a", "-t", "%3", "-n", "dev"} or
// {"split-window", "-t", "%3"}; "-d" (keep focus), "-c cwd" and the output format are added here.
func (s Server) NewPane(how []string, cwd string, argv []string) (string, int, error) {
	args := append(append([]string{}, how...), "-d", "-P", "-F", "#{pane_id}\t#{pane_pid}")
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	out, err := s.Run(append(args, argv...)...)
	if err != nil {
		return "", 0, err
	}
	id, pidStr, _ := strings.Cut(out, "\t")
	pid, _ := strconv.Atoi(pidStr)
	return id, pid, nil
}

// HasSession reports whether a session exists.
func (s Server) HasSession(name string) bool {
	_, err := s.Run("has-session", "-t", "="+name)
	return err == nil
}

// Alive reports whether a pane still exists.
func (s Server) Alive(pane string) bool {
	panes, err := s.Panes()
	if err != nil {
		return false
	}
	for _, p := range panes {
		if p.ID == pane {
			return true
		}
	}
	return false
}

// TypeText types text literally into a pane, then presses Enter.
func (s Server) TypeText(pane, text string) error {
	if _, err := s.Run("send-keys", "-t", pane, "-l", text); err != nil {
		return err
	}
	_, err := s.Run("send-keys", "-t", pane, "Enter")
	return err
}

// SendKeys sends tmux key names, such as C-c, to a pane.
func (s Server) SendKeys(pane string, keys ...string) error {
	_, err := s.Run(append([]string{"send-keys", "-t", pane}, keys...)...)
	return err
}

// KillPane closes a pane and ends its processes.
func (s Server) KillPane(pane string) error {
	_, err := s.Run("kill-pane", "-t", pane)
	return err
}

// LeaveMode takes a pane out of copy mode (or any other mode) so pasted text reaches the program.
func (s Server) LeaveMode(pane string) error {
	_, err := s.Run("send-keys", "-X", "-t", pane, "cancel")
	return err
}

// Run executes a tmux command and returns its stdout without the trailing newline.
func (s Server) Run(args ...string) (string, error) {
	return s.RunInput("", args...)
}

// RunInput executes a tmux command with input on stdin.
func (s Server) RunInput(input string, args ...string) (string, error) {
	cmd := exec.Command("tmux", append(s.globalArgs(), args...)...)
	if len(s.Env) > 0 {
		cmd.Env = append(os.Environ(), s.Env...)
	}
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}

func (s Server) globalArgs() []string {
	var a []string
	if s.Socket != "" {
		a = append(a, "-L", s.Socket)
	}
	if s.Config != "" {
		a = append(a, "-f", s.Config)
	}
	return append(a, s.Extra...)
}
