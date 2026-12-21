package agents

import (
	"errors"
	"strings"
	"testing"

	"github.com/AmmarAlGhifary/control-tower/internal/proc"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

func TestDetectAndName(t *testing.T) {
	panes := []tmux.Pane{
		{ID: "%1", PID: 100, Session: "s", WindowIndex: 0, WindowName: "Lead"},
		{ID: "%2", PID: 200, Session: "s", WindowIndex: 1, WindowName: "dev"},
		{ID: "%3", PID: 300, Session: "s", WindowIndex: 2, WindowName: "pair", PaneIndex: 0},
		{ID: "%4", PID: 400, Session: "s", WindowIndex: 2, WindowName: "pair", PaneIndex: 1},
		{ID: "%5", PID: 500, Session: "s", WindowIndex: 3, WindowName: "shell"},
	}
	tbl := proc.NewTable([]proc.Proc{
		{PID: 100, PPID: 1, Comm: "zsh"}, {PID: 101, PPID: 100, Comm: "claude"},
		{PID: 200, PPID: 1, Comm: "node"},
		{PID: 300, PPID: 1, Comm: "codex"},
		{PID: 400, PPID: 1, Comm: "bash"}, {PID: 401, PPID: 400, Comm: "node"},
		{PID: 500, PPID: 1, Comm: "zsh"}, {PID: 501, PPID: 500, Comm: "vim"},
	})
	argv := map[int][]string{
		200: {"node", "/opt/homebrew/lib/node_modules/@google/gemini-cli/dist/index.js"},
		401: {"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js", "--model", "x"},
	}
	spawned := map[string]Spawned{"%4": {Name: "helper", Kind: "codex", SpawnedBy: "Lead"}}
	got := Detect(panes, tbl, func(pid int) []string { return argv[pid] }, spawned)

	// %4 is a spawned split pane: it keeps its name, and pair.0 no longer shares its window with another detected agent.
	want := map[string]string{"Lead": "claude", "dev": "gemini", "pair": "codex", "helper": "codex"}
	if len(got) != len(want) {
		t.Fatalf("got %d agents: %+v", len(got), got)
	}
	for _, a := range got {
		if want[a.Name] != a.Kind {
			t.Errorf("agent %s kind %s, want %s", a.Name, a.Kind, want[a.Name])
		}
	}

	// Without the record, two agents share window "pair" and are named by pane index.
	var names []string
	for _, a := range Detect(panes, tbl, func(pid int) []string { return argv[pid] }, nil) {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "Lead,dev,pair.0,pair.1" {
		t.Errorf("names = %v", names)
	}
}

func TestResolve(t *testing.T) {
	agents := []Agent{
		{Name: "dev", Pane: tmux.Pane{ID: "%2"}},
		{Name: "dev-2", Pane: tmux.Pane{ID: "%3"}},
		{Name: "Lead", Pane: tmux.Pane{ID: "%1"}},
		{Name: "tests", Pane: tmux.Pane{ID: "%4"}},
		{Name: "tester", Pane: tmux.Pane{ID: "%6"}},
	}
	panes := []tmux.Pane{{ID: "%9"}}
	ok := map[string]string{"dev": "%2", "DEV": "%2", "lead": "%1", "le": "%1", "dev-": "%3", "%4": "%4", "%9": "%9", "tests": "%4"}
	for name, pane := range ok {
		a, err := Resolve(name, agents, panes)
		if err != nil || a.Pane.ID != pane {
			t.Errorf("Resolve(%q) = %s, %v; want %s", name, a.Pane.ID, err, pane)
		}
	}
	fail := map[string]error{"test": ErrAmbiguous, "nobody": ErrNotFound, "%77": ErrNotFound, "user": ErrReserved, "User": ErrReserved}
	for name, want := range fail {
		if _, err := Resolve(name, agents, panes); !errors.Is(err, want) {
			t.Errorf("Resolve(%q) err = %v, want %v", name, err, want)
		}
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"dev": true, "w.1": true, "": false, "%3": false, "user": false, "a b": false, "a/b": false, "..": false} {
		if ValidName(name) != want {
			t.Errorf("ValidName(%q) != %v", name, want)
		}
	}
}
