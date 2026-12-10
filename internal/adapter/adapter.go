// Package adapter holds the per-vendor quirks of each agent kind. The rest of tower never checks
// which agent it is talking to; it asks the adapter.
package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Generic is the kind of any agent without its own adapter.
const Generic = "generic"

// Paste modes.
const (
	PasteBracketed = "bracketed"
	PasteFlat      = "flat" // newlines become spaces, for TUIs that submit on a pasted newline
)

// screenTail is how many non-blank lines at the bottom of the screen the patterns look at.
const screenTail = 15

// Adapter describes how to start, recognize, feed and stop one kind of agent.
type Adapter struct {
	Kind    string
	Command []string // argv that starts the agent with no prompt
	// QuitText is typed and submitted to quit; when empty, QuitKeys are sent instead.
	QuitText    string
	QuitKeys    []string // tmux key names, such as C-c
	Quiet       time.Duration
	SubmitDelay time.Duration
	PasteMode   string
	// Ready matches the agent's empty input prompt; Busy matches its working indicator. Prompts match
	// permission and confirmation dialogs, which nothing may be pasted into.
	Ready   *regexp.Regexp
	Busy    *regexp.Regexp
	Prompts []*regexp.Regexp
	// HookDecision is the decision word the turn-end hook prints to keep the agent going; empty when
	// the agent has no turn hooks.
	HookDecision string
	StaleBusy    time.Duration // a hook-reported busy older than this, on a quiet ready screen, is idle
}

// Turn-hook event names per kind, for tower setup.
var Hooks = map[string]struct{ TurnStart, TurnEnd, Interrupt string }{
	"claude": {"UserPromptSubmit", "Stop", ""},
	"gemini": {"BeforeAgent", "AfterAgent", ""},
	"agy":    {"PreInvocation", "Stop", ""},
	"codex":  {"UserPromptSubmit", "Stop", "Interrupt"},
}

func defaults() map[string]Adapter {
	const quiet, submit, stale = 1500 * time.Millisecond, 150 * time.Millisecond, 60 * time.Second
	return map[string]Adapter{
		// Patterns from a captured Claude Code 2.1 screen (testdata/screens/claude-idle.txt).
		"claude": {
			Kind: "claude", Command: []string{"claude"}, QuitText: "/exit", Quiet: quiet, SubmitDelay: submit,
			PasteMode: PasteBracketed, HookDecision: "block", StaleBusy: stale,
			Ready: re(`(?m)^─{10,}\s*\n❯[ \x{a0}]`),
			Busy:  re(`(?i)esc to interrupt`),
			Prompts: res(
				`Do you want to (proceed|make this edit|create|allow)`,
				`Do you trust the files in this folder\?`,
				`(?m)^\s*❯[\s\x{a0}]*1\.\s+Yes`,
			),
		},
		// Gemini CLI and Codex are not installed on the dev machine; these patterns follow their docs and
		// UI text and are unverified against captured screens.
		"gemini": {
			Kind: "gemini", Command: []string{"gemini"}, QuitText: "/quit", Quiet: quiet, SubmitDelay: submit,
			PasteMode: PasteBracketed, HookDecision: "deny", StaleBusy: stale,
			Ready: re(`(?m)^\s*│?\s*>\s+(Type your message|\S)`),
			Busy:  re(`(?i)esc to cancel`),
			Prompts: res(
				`(?i)allow execution`,
				`(?i)apply this change\?`,
				`(?i)waiting for user confirmation`,
				`(?m)^\s*│?\s*●\s*1\.\s+(Yes|Allow)`,
				`(?i)do you trust (this|the files in this) folder`,
			),
		},
		"agy": {
			Kind: "agy", Command: []string{"agy"}, QuitText: "/exit", Quiet: quiet, SubmitDelay: submit,
			PasteMode: PasteBracketed, HookDecision: "continue", StaleBusy: stale,
			Ready: re(`(?m)^\s*[>❯][ \x{a0}]`),
			Busy:  re(`(?i)esc to (interrupt|cancel)`),
			Prompts: res(
				`(?i)allow execution`,
				`(?i)do you want to (proceed|allow)`,
				`(?i)do you trust (this|the files in this) folder`,
			),
		},
		"codex": {
			Kind: "codex", Command: []string{"codex"}, QuitText: "/quit", Quiet: quiet, SubmitDelay: submit,
			PasteMode: PasteBracketed, HookDecision: "block", StaleBusy: stale,
			Ready: re(`(?m)^\s*›[ \x{a0}]`),
			Busy:  re(`(?i)esc to interrupt`),
			Prompts: res(
				`(?i)would you like to (run the following command|make the following edits)`,
				`(?i)allow command\?`,
				`(?m)^\s*›[\s\x{a0}]*1\.\s+Yes`,
				`(?i)do you trust the contents of this directory`,
			),
		},
	}
}

var (
	loadOnce sync.Once
	table    map[string]Adapter
	generic  map[string]override
)

// For returns the adapter for an agent name as given to tower spawn: a known kind (claude, gemini,
// codex), or any other command, which gets the generic adapter.
func For(agent string) Adapter {
	load()
	if a, ok := table[agent]; ok {
		return a
	}
	a := Adapter{
		Kind: Generic, Command: []string{agent}, QuitKeys: []string{"C-c", "C-c"},
		Quiet: 3000 * time.Millisecond, SubmitDelay: 150 * time.Millisecond, PasteMode: PasteBracketed,
	}
	for _, key := range []string{Generic, filepath.Base(agent)} {
		if o, ok := generic[key]; ok {
			_ = o.apply(&a)
		}
	}
	return a
}

// ForKind returns the adapter of a detected or recorded kind.
func ForKind(kind string) Adapter {
	return For(kind)
}

// BaseName is the default name stem for a spawned agent: the kind, or the command's base name.
func (a Adapter) BaseName() string {
	if a.Kind != Generic {
		return a.Kind
	}
	return filepath.Base(a.Command[0])
}

// HasHooks reports whether this kind reports turn start and end through hooks.
func (a Adapter) HasHooks() bool { return a.HookDecision != "" }

// IsReady reports whether the bottom of the screen shows the empty prompt and no working indicator.
// An adapter without a ready pattern is always ready.
func (a Adapter) IsReady(screen string) bool {
	tail := Tail(screen)
	if a.Busy != nil && a.Busy.MatchString(tail) {
		return false
	}
	return a.Ready == nil || a.Ready.MatchString(tail)
}

// Blocking returns the permission or confirmation prompt on screen, or "" when there is none.
func (a Adapter) Blocking(screen string) string {
	tail := Tail(screen)
	for _, p := range a.Prompts {
		if m := p.FindString(tail); m != "" {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

// Flatten applies the paste mode to text.
func (a Adapter) Flatten(text string) string {
	if a.PasteMode != PasteFlat {
		return text
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", " ")), " ")
}

// HookOutput is what the turn-end hook prints to keep the agent working on reason.
func (a Adapter) HookOutput(reason string) (string, error) {
	if !a.HasHooks() {
		return "", fmt.Errorf("agent kind %s has no turn hooks", a.Kind)
	}
	out, err := json.Marshal(map[string]string{"decision": a.HookDecision, "reason": reason})
	return string(out), err
}

// Tail returns the last non-blank lines of a screen, trailing spaces trimmed.
func Tail(screen string) string {
	lines := strings.Split(screen, "\n")
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < screenTail; i-- {
		if l := strings.TrimRight(lines[i], " "); strings.TrimSpace(l) != "" {
			keep = append(keep, l)
		}
	}
	for i, j := 0, len(keep)-1; i < j; i, j = i+1, j-1 {
		keep[i], keep[j] = keep[j], keep[i]
	}
	return strings.Join(keep, "\n")
}

// ConfigPath is TOWER_CONFIG, else $XDG_CONFIG_HOME/tower/config.toml, else ~/.config/tower/config.toml.
func ConfigPath() string {
	if p := os.Getenv("TOWER_CONFIG"); p != "" {
		return p
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "tower", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "tower", "config.toml")
}

// override is one [agents.<kind>] table of config.toml; every field is optional.
type override struct {
	Command      []string `toml:"command"`
	Quit         *string  `toml:"quit"`
	QuitKeys     []string `toml:"quit_keys"`
	QuietMS      *int     `toml:"quiet_ms"`
	SubmitMS     *int     `toml:"submit_delay_ms"`
	Paste        *string  `toml:"paste"`
	Ready        *string  `toml:"ready"`
	Busy         *string  `toml:"busy"`
	Prompts      []string `toml:"prompts"`
	HookDecision *string  `toml:"hook_decision"`
	StaleBusyS   *int     `toml:"stale_busy_s"`
}

func load() {
	loadOnce.Do(func() {
		table, generic = defaults(), map[string]override{}
		path := ConfigPath()
		if path == "" {
			return
		}
		var cfg struct {
			Agents map[string]override `toml:"agents"`
		}
		if _, err := toml.DecodeFile(path, &cfg); err != nil {
			if !os.IsNotExist(err) {
				fmt.Fprintf(os.Stderr, "tower: ignoring %s: %v\n", path, err)
			}
			return
		}
		for kind, o := range cfg.Agents {
			a, known := table[kind]
			if !known {
				generic[kind] = o
				continue
			}
			if err := o.apply(&a); err != nil {
				fmt.Fprintf(os.Stderr, "tower: %s [agents.%s]: %v\n", path, kind, err)
				continue
			}
			table[kind] = a
		}
	})
}

func (o override) apply(a *Adapter) error {
	compile := func(s string) (*regexp.Regexp, error) {
		if s == "" {
			return nil, nil
		}
		return regexp.Compile(s)
	}
	if o.Ready != nil {
		r, err := compile(*o.Ready)
		if err != nil {
			return err
		}
		a.Ready = r
	}
	if o.Busy != nil {
		r, err := compile(*o.Busy)
		if err != nil {
			return err
		}
		a.Busy = r
	}
	if o.Prompts != nil {
		a.Prompts = nil
		for _, s := range o.Prompts {
			r, err := regexp.Compile(s)
			if err != nil {
				return err
			}
			a.Prompts = append(a.Prompts, r)
		}
	}
	if o.Paste != nil {
		if *o.Paste != PasteBracketed && *o.Paste != PasteFlat {
			return fmt.Errorf("paste must be %q or %q", PasteBracketed, PasteFlat)
		}
		a.PasteMode = *o.Paste
	}
	if len(o.Command) > 0 {
		a.Command = o.Command
	}
	if o.Quit != nil {
		a.QuitText = *o.Quit
	}
	if o.QuitKeys != nil {
		a.QuitKeys = o.QuitKeys
	}
	if o.QuietMS != nil {
		a.Quiet = time.Duration(*o.QuietMS) * time.Millisecond
	}
	if o.SubmitMS != nil {
		a.SubmitDelay = time.Duration(*o.SubmitMS) * time.Millisecond
	}
	if o.HookDecision != nil {
		a.HookDecision = *o.HookDecision
	}
	if o.StaleBusyS != nil {
		a.StaleBusy = time.Duration(*o.StaleBusyS) * time.Second
	}
	return nil
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(s) }

func res(ss ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(ss))
	for i, s := range ss {
		out[i] = re(s)
	}
	return out
}
