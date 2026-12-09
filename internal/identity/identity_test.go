package identity

import (
	"testing"

	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

func TestIdentify(t *testing.T) {
	agentPane := tmux.Pane{ID: "%1", PID: 100}
	shellPane := tmux.Pane{ID: "%2", PID: 200}
	panes := []tmux.Pane{agentPane, shellPane}
	found := []agents.Agent{{Name: "dev", Kind: "claude", Pane: agentPane}}

	cases := []struct {
		name      string
		ancestors []int
		tty       bool
		kind      string
		sender    string
	}{
		{"agent shell command", []int{900, 101, 100, 1}, false, Agent, "dev"},
		{"agent hook with tty", []int{901, 100, 1}, true, Agent, "dev"},
		{"shell pane", []int{902, 200, 1}, true, User, "user"},
		{"outside tmux with tty", []int{903, 50, 1}, true, User, "user"},
		{"detached", []int{904, 1}, false, Unverified, "unverified"},
	}
	for _, c := range cases {
		s := Identify(c.ancestors, panes, found, c.tty)
		if s.Kind != c.kind || s.Name != c.sender {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, s.Kind, s.Name, c.kind, c.sender)
		}
	}
}
