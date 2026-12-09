// Package identity works out who is sending a message from where the sending process runs,
// never from a name or flag it is given.
package identity

import (
	"os"

	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

// Sender kinds, as stored in a message's "sender" field.
const (
	Agent      = "agent"
	User       = "user"
	Unverified = "unverified"
)

// Sender is the identity of the process sending a message.
type Sender struct {
	Kind string    // Agent, User or Unverified
	Name string    // agent name, "user" or "unverified"
	Pane tmux.Pane // the pane the process runs in; zero outside tmux
}

// Label is the provenance shown in a delivered message's header.
func (s Sender) Label() string {
	switch s.Kind {
	case Agent:
		return "agent, not the user"
	case User:
		return "from the user"
	}
	return "unverified sender"
}

// Identify decides the sender from the process's ancestor chain (itself first):
// inside an agent's pane it is that agent; inside any other pane, or outside tmux with a
// controlling terminal, it is the user; otherwise it is unverified.
func Identify(ancestors []int, panes []tmux.Pane, found []agents.Agent, hasTTY bool) Sender {
	byPID := make(map[int]tmux.Pane, len(panes))
	for _, p := range panes {
		byPID[p.PID] = p
	}
	for _, pid := range ancestors {
		pane, ok := byPID[pid]
		if !ok {
			continue
		}
		for _, a := range found {
			if a.Pane.ID == pane.ID {
				return Sender{Kind: Agent, Name: a.Name, Pane: pane}
			}
		}
		return Sender{Kind: User, Name: "user", Pane: pane}
	}
	if hasTTY {
		return Sender{Kind: User, Name: "user"}
	}
	return Sender{Kind: Unverified, Name: "unverified"}
}

// HasControllingTTY reports whether this process has a controlling terminal.
func HasControllingTTY() bool {
	f, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
