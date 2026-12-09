// Package adapter holds the per-vendor quirks of each agent kind. The rest of tower never checks
// which agent it is talking to; it asks the adapter.
package adapter

import (
	"path/filepath"
	"time"
)

// Generic is the kind of any agent without its own adapter.
const Generic = "generic"

// Adapter describes how to start, recognize and stop one kind of agent.
type Adapter struct {
	Kind    string
	Command []string // argv that starts the agent with no prompt
	// QuitText is typed and submitted to quit; when empty, QuitKeys are sent instead.
	QuitText string
	QuitKeys []string // tmux key names, such as C-c
	Quiet    time.Duration
}

var known = map[string]Adapter{
	"claude": {Kind: "claude", Command: []string{"claude"}, QuitText: "/exit", Quiet: 1500 * time.Millisecond},
	"gemini": {Kind: "gemini", Command: []string{"gemini"}, QuitText: "/quit", Quiet: 1500 * time.Millisecond},
	"codex":  {Kind: "codex", Command: []string{"codex"}, QuitText: "/quit", Quiet: 1500 * time.Millisecond},
}

// For returns the adapter for an agent name as given to tower spawn: a known kind (claude, gemini,
// codex), or any other command, which gets the generic adapter.
func For(agent string) Adapter {
	if a, ok := known[agent]; ok {
		return a
	}
	return Adapter{Kind: Generic, Command: []string{agent}, QuitKeys: []string{"C-c", "C-c"}, Quiet: 3000 * time.Millisecond}
}

// ForKind returns the adapter of a detected or recorded kind.
func ForKind(kind string) Adapter {
	if a, ok := known[kind]; ok {
		return a
	}
	return For(kind)
}

// BaseName is the default name stem for a spawned agent: the kind, or the command's base name.
func (a Adapter) BaseName() string {
	if a.Kind != Generic {
		return a.Kind
	}
	return filepath.Base(a.Command[0])
}
