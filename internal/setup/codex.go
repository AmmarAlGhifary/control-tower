package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
)

func codexDir(opts Options) string {
	if dir := opts.getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(opts.HomeDir, ".codex")
}

type codexHookSpec struct {
	event   string
	label   string
	command string
}

func codexHookSpecs() []codexHookSpec {
	events := adapter.Hooks["codex"]
	return []codexHookSpec{
		{event: events.TurnStart, label: "user_prompt_submit", command: "tower status busy"},
		{event: events.TurnEnd, label: "stop", command: "tower inbox --hook codex"},
		{event: events.Interrupt, label: "interrupt", command: "tower status idle"},
	}
}

// codexHookHash computes Codex's NormalizedHookIdentity SHA-256 fingerprint
// (compact, key-sorted JSON of the TOML-normalized hook identity).
func codexHookHash(eventLabel, command string) string {
	identity := map[string]any{
		"event_name": eventLabel,
		"hooks": []map[string]any{
			{
				"async":   false,
				"command": command,
				"type":    "command",
			},
		},
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(identity)
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func codexRulesContent() []byte {
	var sb strings.Builder
	sb.WriteString("# Managed by tower setup.\n")
	for _, sub := range Subcommands {
		fmt.Fprintf(&sb, "prefix_rule(pattern=[\"tower\", %q], decision=\"allow\")\n", sub)
	}
	return []byte(sb.String())
}

func codexChanges(opts Options) ([]fileChange, error) {
	dir := codexDir(opts)
	hooksPath := filepath.Join(dir, "hooks.json")
	configPath := filepath.Join(dir, "config.toml")
	rulesPath := filepath.Join(dir, "rules", "tower.rules")

	var changes []fileChange
	specs := codexHookSpecs()

	// 1. hooks.json
	origHooks, existedHooks, err := readOptional(hooksPath)
	if err != nil {
		return nil, err
	}
	groupIndices := make(map[string]int, len(specs))
	if !opts.Uninstall || existedHooks {
		root, err := parseJSONObject(origHooks, hooksPath)
		if err != nil {
			return nil, err
		}
		if opts.Uninstall {
			for _, sp := range specs {
				removeHookCommand(root, sp.event, sp.command)
			}
			changes = append(changes, jsonUninstallChange(hooksPath, origHooks, existedHooks, root))
		} else {
			for _, sp := range specs {
				groupIndices[sp.event] = ensureHookCommand(root, sp.event, sp.command, false)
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

	// 2. config.toml (hook trust hashes)
	origCfg, existedCfg, err := readOptional(configPath)
	if err != nil {
		return nil, err
	}
	if !opts.Uninstall || existedCfg {
		cfg, err := parseTOMLMap(origCfg, configPath)
		if err != nil {
			return nil, err
		}
		if opts.Uninstall {
			removeCodexHookTrust(cfg, hooksPath, specs)
			changes = append(changes, tomlUninstallChange(configPath, origCfg, existedCfg, cfg))
		} else {
			setCodexHookTrust(cfg, hooksPath, specs, groupIndices)
			updated, err := marshalTOML(cfg)
			if err != nil {
				return nil, err
			}
			changes = append(changes, fileChange{
				Path:        configPath,
				Orig:        origCfg,
				OrigExisted: existedCfg,
				New:         updated,
				SemanticEq:  tomlEqual,
			})
		}
	}

	// 3. rules/tower.rules
	origRules, existedRules, err := readOptional(rulesPath)
	if err != nil {
		return nil, err
	}
	if opts.Uninstall {
		if existedRules {
			changes = append(changes, fileChange{
				Path:        rulesPath,
				Orig:        origRules,
				OrigExisted: true,
				Delete:      true,
			})
		}
	} else {
		changes = append(changes, fileChange{
			Path:        rulesPath,
			Orig:        origRules,
			OrigExisted: existedRules,
			New:         codexRulesContent(),
			Note:        "Note: Codex prefix_rule also allows running matching commands outside the sandbox.",
		})
	}

	return changes, nil
}

func setCodexHookTrust(cfg map[string]any, hooksPath string, specs []codexHookSpec, groupIndices map[string]int) {
	hooksTbl := asMap(cfg["hooks"])
	if hooksTbl == nil {
		hooksTbl = map[string]any{}
		cfg["hooks"] = hooksTbl
	}
	stateTbl := asMap(hooksTbl["state"])
	if stateTbl == nil {
		stateTbl = map[string]any{}
		hooksTbl["state"] = stateTbl
	}
	for _, sp := range specs {
		key := fmt.Sprintf("%s:%s:%d:0", hooksPath, sp.label, groupIndices[sp.event])
		entry := asMap(stateTbl[key])
		if entry == nil {
			entry = map[string]any{}
		}
		entry["trusted_hash"] = codexHookHash(sp.label, sp.command)
		stateTbl[key] = entry
	}
}

func removeCodexHookTrust(cfg map[string]any, hooksPath string, specs []codexHookSpec) {
	hooksTbl := asMap(cfg["hooks"])
	if hooksTbl == nil {
		return
	}
	stateTbl := asMap(hooksTbl["state"])
	if stateTbl == nil {
		return
	}
	towerHashes := make(map[string]bool, len(specs))
	for _, sp := range specs {
		towerHashes[codexHookHash(sp.label, sp.command)] = true
	}
	prefix := hooksPath + ":"
	for k, v := range stateTbl {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		entry := asMap(v)
		if entry == nil {
			continue
		}
		if h, ok := entry["trusted_hash"].(string); ok && towerHashes[h] {
			delete(stateTbl, k)
		}
	}
	if len(stateTbl) == 0 {
		delete(hooksTbl, "state")
	}
	if len(hooksTbl) == 0 {
		delete(cfg, "hooks")
	}
}

func parseTOMLMap(data []byte, path string) (map[string]any, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if _, err := toml.Decode(string(data), &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func marshalTOML(m map[string]any) ([]byte, error) {
	if len(m) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func tomlEqual(a, b []byte) bool {
	ma, errA := parseTOMLMap(a, "")
	mb, errB := parseTOMLMap(b, "")
	if errA != nil || errB != nil {
		return false
	}
	return reflect.DeepEqual(ma, mb)
}
