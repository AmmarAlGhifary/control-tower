package setup

import (
	"fmt"
	"path/filepath"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
)

func claudeConfigPath(opts Options) string {
	if dir := opts.getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	return filepath.Join(opts.HomeDir, ".claude", "settings.json")
}

func claudeAllowEntries() []string {
	out := make([]string, len(Subcommands))
	for i, sub := range Subcommands {
		out[i] = fmt.Sprintf("Bash(tower %s *)", sub)
	}
	return out
}

func claudeChanges(opts Options) ([]fileChange, error) {
	path := claudeConfigPath(opts)
	orig, existed, err := readOptional(path)
	if err != nil {
		return nil, err
	}
	if opts.Uninstall && !existed {
		return nil, nil
	}

	root, err := parseJSONObject(orig, path)
	if err != nil {
		return nil, err
	}

	events := adapter.Hooks["claude"]
	turnStartCmd := "tower status busy"
	turnEndCmd := "tower inbox --hook claude"

	if opts.Uninstall {
		removeHookCommand(root, events.TurnStart, turnStartCmd)
		removeHookCommand(root, events.TurnEnd, turnEndCmd)
		removeStringListEntries(root, "permissions", "allow", claudeAllowEntries())
		return []fileChange{jsonUninstallChange(path, orig, existed, root)}, nil
	}

	ensureHookCommand(root, events.TurnStart, turnStartCmd, true)
	ensureHookCommand(root, events.TurnEnd, turnEndCmd, true)
	ensureStringListEntries(root, "permissions", "allow", claudeAllowEntries())

	updated, err := marshalJSON(root)
	if err != nil {
		return nil, err
	}
	return []fileChange{{
		Path:        path,
		Orig:        orig,
		OrigExisted: existed,
		New:         updated,
		SemanticEq:  jsonEqual,
	}}, nil
}

func ensureStringListEntries(root map[string]any, section, key string, entries []string) {
	sec := asMap(root[section])
	if sec == nil {
		sec = map[string]any{}
		root[section] = sec
	}
	list := asSlice(sec[key])
	have := make(map[string]bool, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok {
			have[s] = true
		}
	}
	for _, e := range entries {
		if !have[e] {
			list = append(list, e)
			have[e] = true
		}
	}
	sec[key] = list
}

func removeStringListEntries(root map[string]any, section, key string, entries []string) {
	sec := asMap(root[section])
	if sec == nil {
		return
	}
	list := asSlice(sec[key])
	if len(list) == 0 {
		return
	}
	drop := make(map[string]bool, len(entries))
	for _, e := range entries {
		drop[e] = true
	}
	var kept []any
	for _, v := range list {
		if s, ok := v.(string); ok && drop[s] {
			continue
		}
		kept = append(kept, v)
	}
	if len(kept) == 0 {
		delete(sec, key)
	} else {
		sec[key] = kept
	}
	if len(sec) == 0 {
		delete(root, section)
	}
}
