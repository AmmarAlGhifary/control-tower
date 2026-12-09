package e2e

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

var headerID = regexp.MustCompile(`· id ([0-9A-Z]{26})`)

func TestHandStartedAgentsExchangeMessageAndReply(t *testing.T) {
	w := newWorld(t)
	alice, bob := w.agent("alice"), w.agent("bob")

	w.typeLine(alice, `!tower send bob "hello bob"`)
	w.eventually("bob receives alice's message", func() bool { return w.logContains("bob", "IN: hello bob") && w.countLines("bob", replyHint) == 1 })
	if !w.logContains("bob", "IN: [tower] message from alice (agent, not the user)") {
		t.Fatalf("bob's log lacks the agent header:\n%s", strings.Join(w.lines("bob"), "\n"))
	}
	var id string
	for _, l := range w.lines("bob") {
		if m := headerID.FindStringSubmatch(l); m != nil {
			id = m[1]
		}
	}
	w.eventually("alice's send reports delivery", func() bool { return w.logContains("alice", "OUT: delivered to bob · id "+id) })

	w.typeLine(bob, fmt.Sprintf(`!tower reply %s "hi alice"`, id[:10]))
	w.eventually("alice receives the reply", func() bool { return w.logContains("alice", "IN: hi alice") })
	if !w.logContains("alice", "message from bob (agent, not the user)") || !w.logContains("alice", "reply to "+id) {
		t.Fatalf("reply is not labeled and threaded:\n%s", strings.Join(w.lines("alice"), "\n"))
	}
}

func TestSenderLabels(t *testing.T) {
	w := newWorld(t)
	w.agent("alice")
	shell := w.window("shell", "sh")

	w.typeLine(shell, "tower send alice from-the-shell")
	w.eventually("alice receives the shell message", func() bool { return w.logContains("alice", "IN: from-the-shell") })
	if !w.logContains("alice", "IN: [tower] message from the user (from the user)") {
		t.Fatalf("shell pane not labeled as the user:\n%s", strings.Join(w.lines("alice"), "\n"))
	}

	if out, errOut, code := w.tower(true, "send", "alice", "from-a-daemon"); code != 0 {
		t.Fatalf("detached send exit %d: %s %s", code, out, errOut)
	}
	if !w.logContains("alice", "IN: [tower] message from an unverified sender (unverified sender)") {
		t.Fatalf("detached process not labeled unverified:\n%s", strings.Join(w.lines("alice"), "\n"))
	}
}

func TestParallelSendsAreDeliveredExactlyOnce(t *testing.T) {
	w := newWorld(t)
	alice := w.agent("alice")
	const n = 50
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, codes[i] = w.tower(true, "send", "alice", fmt.Sprintf("payload-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != 0 && c != 2 {
			t.Fatalf("send %d exit %d", i, c)
		}
	}

	// Whatever is still queued is fetched by the agent itself.
	w.typeLine(alice, "!tower inbox")
	count := func(i int) int {
		c := 0
		for _, l := range w.lines("alice") {
			if l == fmt.Sprintf("IN: payload-%02d", i) || l == fmt.Sprintf("OUT: payload-%02d", i) {
				c++
			}
		}
		return c
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("find", filepath.Join(w.dir, "state", "inbox")).CombinedOutput()
			t.Logf("state:\n%s\nalice log:\n%s", out, strings.Join(w.lines("alice"), "\n"))
		}
	})
	w.eventually("all 50 payloads arrive", func() bool {
		for i := 0; i < n; i++ {
			if count(i) == 0 {
				return false
			}
		}
		return true
	})
	for i := 0; i < n; i++ {
		if c := count(i); c != 1 {
			t.Errorf("payload-%02d delivered %d times", i, c)
		}
	}
}

func TestMessageToMissingAgentWaitsUntilItAppears(t *testing.T) {
	w := newWorld(t)
	if out, _, code := w.tower(false, "send", "carol", "welcome-carol"); code != 2 || !strings.Contains(out, "queued for carol") {
		t.Fatalf("exit %d, out %q", code, out)
	}
	w.agent("carol")
	if _, _, code := w.tower(false, "ps"); code != 0 {
		t.Fatalf("ps exit %d", code)
	}
	w.eventually("carol receives the queued message", func() bool { return w.logContains("carol", "IN: welcome-carol") })
}

func TestBusyAgentGetsMessageQueued(t *testing.T) {
	w := newWorld(t)
	alice := w.agent("alice")
	w.typeLine(alice, "busy 4")
	w.eventually("alice is busy", func() bool { out, _ := w.tmux.Capture(alice, 0); return strings.Contains(out, "working") })
	out, _, code := w.tower(false, "send", "alice", "while-busy")
	if code != 2 || !strings.Contains(out, "queued for alice (busy)") {
		t.Fatalf("exit %d, out %q", code, out)
	}
	if w.logContains("alice", "IN: while-busy") {
		t.Fatal("pasted into a busy agent")
	}
}

func TestUnknownTargets(t *testing.T) {
	w := newWorld(t)
	w.agent("alice")
	for _, name := range []string{"%999", "user"} {
		if _, errOut, code := w.tower(false, "send", name, "x"); code != 3 || !strings.Contains(errOut, "NAME") {
			t.Errorf("send %s: exit %d, stderr %q", name, code, errOut)
		}
	}
	if _, _, code := w.tower(false, "reply", "01ZZZZ", "x"); code != 3 {
		t.Errorf("reply to unknown id: exit %d", code)
	}
}
