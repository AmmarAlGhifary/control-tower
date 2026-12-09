package mailbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// AgentMeta is what tower remembers about an agent it spawned.
type AgentMeta struct {
	Pane      string `json:"pane"`
	PID       int    `json:"pid"` // the pane's root process, to tell a reused pane id from the original
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	SpawnedBy string `json:"spawned_by"`
	Cwd       string `json:"cwd"`
	StartedAt string `json:"started_at"`
}

// SaveAgent records a spawned agent.
func (s *Store) SaveAgent(m AgentMeta) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	dir := filepath.Join(s.Dir, "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, m.Pane+".json"), data)
}

// RemoveAgent forgets a spawned agent.
func (s *Store) RemoveAgent(pane string) {
	_ = os.Remove(filepath.Join(s.Dir, "agents", pane+".json"))
}

// Agents returns the spawned agents whose pane is still live with the same root process, and
// forgets the others. panes maps live pane ids to their root pid.
func (s *Store) Agents(panes map[string]int) map[string]AgentMeta {
	out := map[string]AgentMeta{}
	dir := filepath.Join(s.Dir, "agents")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		var m AgentMeta
		if err != nil || json.Unmarshal(data, &m) != nil {
			continue
		}
		if pid, ok := panes[m.Pane]; !ok || pid != m.PID {
			_ = os.Remove(path)
			continue
		}
		out[m.Pane] = m
	}
	return out
}
