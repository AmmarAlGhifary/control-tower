package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestPrivateServerListsPanes(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	s := Server{Socket: fmt.Sprintf("tower-test-%d", os.Getpid()), Config: "/dev/null"}
	if _, err := s.Run("new-session", "-d", "-s", "t", "-x", "80", "-y", "24"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Run("kill-server") })

	ids, err := s.PaneIDs()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || !strings.HasPrefix(ids[0], "%") {
		t.Fatalf("want one pane id, got %q", ids)
	}
}
