package proc

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestSnapshotSeesRealProcessTree(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	tbl, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	child := cmd.Process.Pid
	if p, ok := tbl.Get(child); !ok || p.Comm != "sleep" || p.PPID != os.Getpid() {
		t.Fatalf("child = %+v, %v", p, ok)
	}
	if chain := tbl.Ancestors(child); len(chain) < 2 || chain[1] != os.Getpid() {
		t.Fatalf("ancestors = %v", chain)
	}
	found := false
	for _, p := range tbl.Descendants(os.Getpid()) {
		found = found || p.PID == child
	}
	if !found {
		t.Fatal("child missing from descendants")
	}
	if a := Args(child); !slices.Equal(a, []string{"sleep", "30"}) {
		t.Fatalf("args = %q", a)
	}
}

func TestTableWalksSyntheticTree(t *testing.T) {
	tbl := NewTable([]Proc{{1, 0, "init"}, {10, 1, "tmux"}, {20, 10, "zsh"}, {30, 20, "node"}, {31, 20, "sleep"}, {40, 30, "sh"}})
	if got := tbl.Ancestors(40); !slices.Equal(got, []int{40, 30, 20, 10, 1}) {
		t.Fatalf("ancestors = %v", got)
	}
	var pids []int
	for _, p := range tbl.Descendants(20) {
		pids = append(pids, p.PID)
	}
	if !slices.Equal(pids, []int{20, 30, 31, 40}) {
		t.Fatalf("descendants = %v", pids)
	}
}
