package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
)

func parseJSONObject(data []byte, path string) (map[string]any, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func marshalJSON(m map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func jsonEqual(a, b []byte) bool {
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok && m != nil {
		return m
	}
	return nil
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func ensureHookCommand(root map[string]any, event, command string, withMatcher bool) int {
	hooksMap := asMap(root["hooks"])
	if hooksMap == nil {
		hooksMap = map[string]any{}
		root["hooks"] = hooksMap
	}
	groups := asSlice(hooksMap[event])
	for idx, g := range groups {
		gm := asMap(g)
		if gm == nil {
			continue
		}
		for _, h := range asSlice(gm["hooks"]) {
			hm := asMap(h)
			if hm != nil && hm["type"] == "command" && hm["command"] == command {
				return idx
			}
		}
	}
	handler := map[string]any{
		"type":    "command",
		"command": command,
	}
	group := map[string]any{
		"hooks": []any{handler},
	}
	if withMatcher {
		group["matcher"] = ""
	}
	groups = append(groups, group)
	hooksMap[event] = groups
	return len(groups) - 1
}

func removeHookCommand(root map[string]any, event, command string) {
	hooksMap := asMap(root["hooks"])
	if hooksMap == nil {
		return
	}
	groups := asSlice(hooksMap[event])
	if len(groups) == 0 {
		return
	}
	var keptGroups []any
	for _, g := range groups {
		gm := asMap(g)
		if gm == nil {
			keptGroups = append(keptGroups, g)
			continue
		}
		var keptHandlers []any
		for _, h := range asSlice(gm["hooks"]) {
			hm := asMap(h)
			if hm != nil && hm["type"] == "command" && hm["command"] == command {
				continue
			}
			keptHandlers = append(keptHandlers, h)
		}
		if len(keptHandlers) == 0 {
			continue
		}
		gm["hooks"] = keptHandlers
		keptGroups = append(keptGroups, gm)
	}
	if len(keptGroups) == 0 {
		delete(hooksMap, event)
	} else {
		hooksMap[event] = keptGroups
	}
	if len(hooksMap) == 0 {
		delete(root, "hooks")
	}
}
