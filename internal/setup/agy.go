package setup

import (
	"fmt"
	"path/filepath"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
)

func agySettingsPath(opts Options) string {
	return filepath.Join(opts.HomeDir, ".gemini", "antigravity-cli", "settings.json")
}

func agyHooksPath(opts Options) string {
	return filepath.Join(opts.HomeDir, ".gemini", "config", "hooks.json")
}

func agyAllowEntries() []string {
	out := make([]string, len(Subcommands))
	for i, sub := range Subcommands {
		out[i] = fmt.Sprintf("command(tower %s)", sub)
	}
	return out
}

func agyChanges(opts Options) ([]fileChange, error) {
	var changes []fileChange

	// 1. ~/.gemini/antigravity-cli/settings.json (permissions.allow)
	settingsPath := agySettingsPath(opts)
	origSettings, existedSettings, err := readOptional(settingsPath)
	if err != nil {
		return nil, err
	}
	if !opts.Uninstall || existedSettings {
		root, err := parseJSONObject(origSettings, settingsPath)
		if err != nil {
			return nil, err
		}
		if opts.Uninstall {
			removeStringListEntries(root, "permissions", "allow", agyAllowEntries())
			changes = append(changes, jsonUninstallChange(settingsPath, origSettings, existedSettings, root))
		} else {
			ensureStringListEntries(root, "permissions", "allow", agyAllowEntries())
			updated, err := marshalJSON(root)
			if err != nil {
				return nil, err
			}
			changes = append(changes, fileChange{
				Path:        settingsPath,
				Orig:        origSettings,
				OrigExisted: existedSettings,
				New:         updated,
				SemanticEq:  jsonEqual,
			})
		}
	}

	// 2. ~/.gemini/config/hooks.json (top-level "tower" entry with flat PreInvocation and Stop arrays)
	hooksPath := agyHooksPath(opts)
	origHooks, existedHooks, err := readOptional(hooksPath)
	if err != nil {
		return nil, err
	}
	if !opts.Uninstall || existedHooks {
		root, err := parseJSONObject(origHooks, hooksPath)
		if err != nil {
			return nil, err
		}
		if opts.Uninstall {
			delete(root, "tower")
			changes = append(changes, jsonUninstallChange(hooksPath, origHooks, existedHooks, root))
		} else {
			events := adapter.Hooks["agy"]
			root["tower"] = map[string]any{
				events.TurnStart: []any{
					map[string]any{
						"type":    "command",
						"command": "tower status busy",
					},
				},
				events.TurnEnd: []any{
					map[string]any{
						"type":    "command",
						"command": "tower inbox --hook agy",
					},
				},
			}
			updated, err := marshalJSON(root)
			if err != nil {
				return nil, err
			}
			changes = append(changes, fileChange{
				Path:        hooksPath,
				Orig:        origHooks,
				OrigExisted: existedHooks,
				New:         updated,
				SemanticEq:  jsonEqual,
			})
		}
	}

	return changes, nil
}
