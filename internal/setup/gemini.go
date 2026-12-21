package setup

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
)

func geminiDir(opts Options) string {
	if dir := opts.getenv("GEMINI_CLI_HOME"); dir != "" {
		return filepath.Join(dir, ".gemini")
	}
	return filepath.Join(opts.HomeDir, ".gemini")
}

func geminiPolicyContent() []byte {
	var sb strings.Builder
	sb.WriteString("# Managed by tower setup.\n")
	for _, sub := range Subcommands {
		fmt.Fprintf(&sb, "\n[[rule]]\ntoolName = \"run_shell_command\"\ncommandPrefix = \"tower %s\"\ndecision = \"allow\"\npriority = 100\n", sub)
	}
	return []byte(sb.String())
}

func geminiChanges(opts Options) ([]fileChange, error) {
	dir := geminiDir(opts)
	settingsPath := filepath.Join(dir, "settings.json")
	policyPath := filepath.Join(dir, "policies", "tower.toml")

	var changes []fileChange

	origSettings, existedSettings, err := readOptional(settingsPath)
	if err != nil {
		return nil, err
	}
	if !opts.Uninstall || existedSettings {
		root, err := parseJSONObject(origSettings, settingsPath)
		if err != nil {
			return nil, err
		}
		events := adapter.Hooks["gemini"]
		turnStartCmd := "tower status busy"
		turnEndCmd := "tower inbox --hook gemini"

		if opts.Uninstall {
			removeHookCommand(root, events.TurnStart, turnStartCmd)
			removeHookCommand(root, events.TurnEnd, turnEndCmd)
			changes = append(changes, jsonUninstallChange(settingsPath, origSettings, existedSettings, root))
		} else {
			ensureHookCommand(root, events.TurnStart, turnStartCmd, true)
			ensureHookCommand(root, events.TurnEnd, turnEndCmd, true)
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

	origPolicy, existedPolicy, err := readOptional(policyPath)
	if err != nil {
		return nil, err
	}
	if opts.Uninstall {
		if existedPolicy {
			changes = append(changes, fileChange{
				Path:        policyPath,
				Orig:        origPolicy,
				OrigExisted: true,
				Delete:      true,
			})
		}
	} else {
		changes = append(changes, fileChange{
			Path:        policyPath,
			Orig:        origPolicy,
			OrigExisted: existedPolicy,
			New:         geminiPolicyContent(),
		})
	}

	return changes, nil
}
