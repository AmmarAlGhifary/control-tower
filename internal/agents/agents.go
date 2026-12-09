// Package agents finds agents in tmux panes, names them and resolves names to panes.
package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AmmarAlGhifary/control-tower/internal/proc"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

// Known agent kinds, matched against executable names.
var knownKinds = []string{"claude", "gemini", "codex"}

// Interpreters whose argv is inspected, because agents are often launched through them.
var interpreters = map[string]bool{"node": true, "bun": true, "deno": true}

// KindUnknown marks a pane addressed by raw id that holds no recognized agent.
const KindUnknown = "unknown"

// Agent is a pane that holds an agent.
type Agent struct {
	Name      string
	Kind      string
	Pane      tmux.Pane
	SpawnedBy string // empty for agents the user started by hand
}

// Spawned is what tower recorded about an agent it started; it overrides detection and naming.
type Spawned struct {
	Name      string
	Kind      string
	SpawnedBy string
}

// Errors returned by Resolve.
var (
	ErrNotFound  = errors.New("no live agent with that name")
	ErrReserved  = errors.New(`"user" is reserved for messages from the user`)
	ErrAmbiguous = errors.New("name matches more than one agent")
)

// Detect returns the agents among panes, named and sorted by name. Spawned agents (keyed by pane
// id) keep their recorded name and kind; others are found by process and named after their window.
func Detect(panes []tmux.Pane, tbl *proc.Table, argsOf func(int) []string, spawned map[string]Spawned) []Agent {
	kinds := kindsFromEnv()
	var found []Agent
	perWindow := map[string]int{}
	for _, p := range panes {
		if s, ok := spawned[p.ID]; ok {
			found = append(found, Agent{Name: s.Name, Kind: s.Kind, Pane: p, SpawnedBy: s.SpawnedBy})
			continue
		}
		kind := detectKind(tbl.Descendants(p.PID), kinds, argsOf)
		if kind == "" {
			continue
		}
		found = append(found, Agent{Kind: kind, Pane: p})
		perWindow[windowKey(p)]++
	}
	for i := range found {
		p := found[i].Pane
		if found[i].Name != "" {
			continue
		}
		found[i].Name = p.WindowName
		if perWindow[windowKey(p)] > 1 {
			found[i].Name = fmt.Sprintf("%s.%d", p.WindowName, p.PaneIndex)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
	return found
}

// Resolve finds the target for name: a raw pane id (%17, any pane), else an exact
// case-insensitive name, else a unique prefix.
func Resolve(name string, agents []Agent, panes []tmux.Pane) (Agent, error) {
	if strings.HasPrefix(name, "%") {
		for _, a := range agents {
			if a.Pane.ID == name {
				return a, nil
			}
		}
		for _, p := range panes {
			if p.ID == name {
				return Agent{Name: p.ID, Kind: KindUnknown, Pane: p}, nil
			}
		}
		return Agent{}, ErrNotFound
	}
	if strings.EqualFold(name, "user") {
		return Agent{}, ErrReserved
	}
	if m := match(agents, func(n string) bool { return strings.EqualFold(n, name) }); len(m) > 0 {
		return single(m)
	}
	lower := strings.ToLower(name)
	return single(match(agents, func(n string) bool { return strings.HasPrefix(strings.ToLower(n), lower) }))
}

// ValidName reports whether name can be used to queue a message for an agent that is not running yet.
func ValidName(name string) bool {
	if name == "" || strings.HasPrefix(name, "%") || strings.EqualFold(name, "user") {
		return false
	}
	for _, r := range name {
		if r < 0x21 || r == '/' || r == 0x7f {
			return false
		}
	}
	return name != "." && name != ".."
}

func match(agents []Agent, ok func(string) bool) []Agent {
	var out []Agent
	for _, a := range agents {
		if ok(a.Name) {
			out = append(out, a)
		}
	}
	return out
}

func single(m []Agent) (Agent, error) {
	switch len(m) {
	case 0:
		return Agent{}, ErrNotFound
	case 1:
		return m[0], nil
	}
	names := make([]string, len(m))
	for i, a := range m {
		names[i] = a.Name + " (" + a.Pane.ID + ")"
	}
	return Agent{}, fmt.Errorf("%w: %s", ErrAmbiguous, strings.Join(names, ", "))
}

func detectKind(procs []proc.Proc, kinds []string, argsOf func(int) []string) string {
	for _, p := range procs {
		if k := kindOf(p.Comm, kinds); k != "" {
			return k
		}
		if !interpreters[filepath.Base(p.Comm)] {
			continue
		}
		args := argsOf(p.PID)
		for i := 1; i < len(args) && i <= 3; i++ {
			if k := kindOf(args[i], kinds); k != "" {
				return k
			}
		}
	}
	return ""
}

// kindOf matches an executable or script path such as /usr/bin/claude, .../gemini-cli/dist/index.js
// or .../@openai/codex/bin/codex.js.
func kindOf(path string, kinds []string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".js"), ".mjs")
	for _, k := range kinds {
		if base == k || base == k+"-cli" || strings.Contains(path, "/"+k+"-cli/") || strings.Contains(path, "/@openai/"+k+"/") {
			return k
		}
	}
	return ""
}

// kindsFromEnv adds TOWER_EXTRA_AGENTS (comma separated executable names), used by tests.
func kindsFromEnv() []string {
	kinds := knownKinds
	for _, k := range strings.Split(os.Getenv("TOWER_EXTRA_AGENTS"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			kinds = append(kinds[:len(kinds):len(kinds)], k)
		}
	}
	return kinds
}

func windowKey(p tmux.Pane) string {
	return fmt.Sprintf("%s:%d", p.Session, p.WindowIndex)
}
