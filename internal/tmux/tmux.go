// Package tmux runs the tmux binary and parses its format-string output.
package tmux

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// Server addresses one tmux server. An empty Socket means the user's default server.
type Server struct {
	Socket string // passed as -L
	Config string // passed as -f; empty keeps tmux's default
}

// Run executes a tmux command and returns its trimmed stdout.
func (s Server) Run(args ...string) (string, error) {
	cmd := exec.Command("tmux", append(s.globalArgs(), args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}

// PaneIDs lists the ids of every pane on the server, such as %3.
func (s Server) PaneIDs() ([]string, error) {
	out, err := s.Run("list-panes", "-a", "-F", "#{pane_id}")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

func (s Server) globalArgs() []string {
	var a []string
	if s.Socket != "" {
		a = append(a, "-L", s.Socket)
	}
	if s.Config != "" {
		a = append(a, "-f", s.Config)
	}
	return a
}
