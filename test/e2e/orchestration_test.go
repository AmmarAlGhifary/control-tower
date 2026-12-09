package e2e

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	taskID    = regexp.MustCompile(`task id ([0-9A-Z]{26})`)
	replyHint = regexp.MustCompile(`^IN: Reply with: tower reply [0-9A-Z]{26} "<message>"$`)
)

type psRow struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Pane      string `json:"pane"`
	SpawnedBy string `json:"spawned_by"`
}

func (w *world) ps() map[string]psRow {
	w.t.Helper()
	out, errOut, code := w.tower(false, "ps", "--json")
	if code != 0 {
		w.t.Fatalf("ps exit %d: %s", code, errOut)
	}
	var rows []psRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		w.t.Fatalf("ps json: %v\n%s", err, out)
	}
	m := map[string]psRow{}
	for _, r := range rows {
		m[r.Name] = r
	}
	return m
}

// spawnedTaskID waits for the lead's log to report spawning name and returns the task id.
func (w *world) spawnedTaskID(lead, name string) string {
	w.t.Helper()
	var id string
	w.dumpOnFailure(lead)
	w.eventually(lead+" spawned "+name, func() bool {
		for _, l := range w.lines(lead) {
			if strings.HasPrefix(l, "OUT: spawned "+name+" ") {
				if m := taskID.FindStringSubmatch(l); m != nil {
					id = m[1]
					return true
				}
			}
		}
		return false
	})
	return id
}

func TestLeadSpawnsWorkersCollectsRepliesAndStopsThem(t *testing.T) {
	w := newWorld(t)
	lead := w.agent("lead")
	w.typeLine(lead, fmt.Sprintf(`!tower spawn fakeagent --name dev "build the feature" -- %s`, w.logPath("dev")))
	w.typeLine(lead, fmt.Sprintf(`!tower spawn fakeagent --name tests "write the tests" -- %s`, w.logPath("tests")))
	devID, testsID := w.spawnedTaskID("lead", "dev"), w.spawnedTaskID("lead", "tests")

	for name, id := range map[string]string{"dev": devID, "tests": testsID} {
		w.eventually(name+" gets its task", func() bool {
			return w.logContains(name, "IN: [tower] task from lead (agent, not the user) · id "+id) &&
				w.logContains(name, `IN: You were started by tower. Reply with: tower reply `+id+` "<message>"`)
		})
	}
	ps := w.ps()
	if ps["dev"].SpawnedBy != "lead" || ps["tests"].SpawnedBy != "lead" || ps["dev"].Kind != "generic" {
		t.Fatalf("ps = %+v", ps)
	}

	w.typeLine(ps["dev"].Pane, fmt.Sprintf(`!tower reply %s "dev-done"`, devID))
	w.typeLine(ps["tests"].Pane, fmt.Sprintf(`!tower reply %s "tests-done"`, testsID))
	w.eventually("lead gets both replies", func() bool {
		// The last line of each message is its reply hint; wait for both so nothing is typed mid-paste.
		return w.logContains("lead", "IN: dev-done") && w.logContains("lead", "IN: tests-done") && w.countLines("lead", replyHint) == 2
	})

	start := time.Now()
	w.typeLine(lead, "!tower stop dev tests")
	w.eventually("lead stops both", func() bool { return w.logContains("lead", "OUT: stopped tests") })
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("stop took %s", d)
	}
	ps = w.ps()
	if _, ok := ps["dev"]; ok {
		t.Fatalf("dev still listed: %+v", ps)
	}
	if _, ok := ps["tests"]; ok {
		t.Fatalf("tests still listed: %+v", ps)
	}
}

func TestWaitForReplyAndIdle(t *testing.T) {
	w := newWorld(t)
	lead := w.agent("lead")
	w.typeLine(lead, fmt.Sprintf(`!tower spawn fakeagent --name dev "task" -- %s`, w.logPath("dev")))
	id := w.spawnedTaskID("lead", "dev")

	w.typeLine(lead, fmt.Sprintf("!tower wait dev --reply %s --timeout 20s", id[:12]))
	time.Sleep(500 * time.Millisecond)
	w.typeLine(w.ps()["dev"].Pane, fmt.Sprintf(`!tower reply %s "reply-for-wait"`, id))
	w.eventually("wait prints the reply", func() bool { return w.logContains("lead", "OUT: reply-for-wait") })

	dev := w.ps()["dev"].Pane
	w.typeLine(dev, "busy 3")
	w.eventually("dev is busy", func() bool { out, _ := w.tmux.Capture(dev, 0); return strings.Contains(out, "working") })
	if _, errOut, code := w.tower(false, "wait", "dev", "--timeout", "1s"); code != 2 || !strings.Contains(errOut, "timed out") {
		t.Fatalf("wait on busy agent: exit %d, %q", code, errOut)
	}
	if out, _, code := w.tower(false, "wait", "dev", "--idle", "--timeout", "20s"); code != 0 || !strings.Contains(out, "dev is idle") {
		t.Fatalf("wait --idle: exit %d, %q", code, out)
	}
}

func TestSpawnOutsideTmuxNamingSplitAndLimit(t *testing.T) {
	w := newWorld(t)
	out, errOut, code := w.tower(false, "spawn", "fakeagent", "task-one", "--", w.logPath("fakeagent-1"))
	if code != 0 || !strings.Contains(out, "spawned fakeagent-1 (generic)") || !strings.Contains(errOut, "tmux attach -t tower") {
		t.Fatalf("exit %d\nout %q\nerr %q", code, out, errOut)
	}
	if !w.tmux.HasSession("tower") {
		t.Fatal("no tower session")
	}
	w.eventually("fakeagent-1 gets its task", func() bool { return w.logContains("fakeagent-1", "IN: task-one") })

	lead := w.agent("lead")
	w.typeLine(lead, fmt.Sprintf(`!tower spawn fakeagent --split --name helper "assist" -- %s`, w.logPath("helper")))
	w.spawnedTaskID("lead", "helper")
	ps := w.ps()
	if ps["helper"].SpawnedBy != "lead" || ps["lead"].Pane == "" {
		t.Fatalf("ps after split = %+v", ps)
	}
	if win, _ := w.tmux.Run("display-message", "-p", "-t", ps["helper"].Pane, "#{window_name}"); win != "lead" {
		t.Fatalf("helper is in window %q, want lead's window", win)
	}

	if _, errOut, code := w.tower(false, "spawn", "fakeagent", "--name", "lead", "x", "--", w.logPath("x")); code != 1 || !strings.Contains(errOut, "already running") {
		t.Fatalf("duplicate name: exit %d, %q", code, errOut)
	}
	w.env = append(w.env, "TOWER_MAX_AGENTS=2")
	if _, errOut, code := w.tower(false, "spawn", "fakeagent", "x", "--", w.logPath("x")); code != 1 || !strings.Contains(errOut, "limit") {
		t.Fatalf("spawn over the limit: exit %d, %q", code, errOut)
	}
}

func TestPeek(t *testing.T) {
	w := newWorld(t)
	alice := w.agent("alice")
	w.typeLine(alice, "hello-peek")
	w.eventually("alice logs it", func() bool { return w.logContains("alice", "IN: hello-peek") })
	out, _, code := w.tower(false, "peek", "alice")
	if code != 0 || !strings.Contains(out, "hello-peek") {
		t.Fatalf("peek: exit %d, %q", code, out)
	}
	if out, _, _ := w.tower(false, "peek", "alice", "-n", "1"); strings.Count(strings.TrimRight(out, "\n"), "\n") != 0 {
		t.Fatalf("peek -n 1 printed %q", out)
	}
	if _, _, code := w.tower(false, "peek", "nobody"); code != 3 {
		t.Fatalf("peek unknown: exit %d", code)
	}
}
