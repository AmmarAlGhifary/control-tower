package mailbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "tower"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func msg(to, body string) *Message {
	return &Message{ID: NewID(), From: "a", Sender: "agent", To: to, Body: body, CreatedAt: time.Now().Format(time.RFC3339)}
}

func TestOpenRefusesOpenPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tower")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "chmod 700") {
		t.Fatalf("Open = %v, want a permissions error", err)
	}
}

func TestParallelEnqueueAndClaimIsExactlyOnce(t *testing.T) {
	s := newStore(t)
	target := &Target{Pane: "%1", PID: 100, Name: "dev"}
	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.Enqueue(msg("dev", fmt.Sprint("m", i)), target); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()

	var claimed atomic.Int32
	ids := map[string]bool{}
	for _, m := range s.Unread("%1") {
		ids[m.ID] = true
	}
	if len(ids) != n {
		t.Fatalf("unread = %d, want %d", len(ids), n)
	}
	for w := 0; w < 8; w++ { // eight deliverers race for every message
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ids {
				if s.Claim("%1", id) {
					claimed.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if claimed.Load() != n || len(s.Unread("%1")) != 0 || len(s.Log()) != n {
		t.Fatalf("claimed %d, unread %d, logged %d", claimed.Load(), len(s.Unread("%1")), len(s.Log()))
	}
}

func TestPendingMovesToNewAgentAndBackWhenItGoes(t *testing.T) {
	s := newStore(t)
	m := msg("Dev", "hello")
	if err := s.Enqueue(m, nil); err != nil {
		t.Fatal(err)
	}
	if p := s.Pending()["dev"]; len(p) != 1 {
		t.Fatalf("pending = %v", s.Pending())
	}

	dev := Target{Pane: "%4", PID: 400, Name: "dev"}
	if filled, err := s.Reconcile(map[string]int{"%4": 400}, []Target{dev}); err != nil || len(filled) != 1 || filled[0] != "%4" {
		t.Fatal(filled, err)
	}
	if u := s.Unread("%4"); len(u) != 1 || u[0].ID != m.ID || len(s.Pending()) != 0 {
		t.Fatalf("unread %v pending %v", u, s.Pending())
	}

	// The pane id is reused by a different process: the message goes back to pending.
	if _, err := s.Reconcile(map[string]int{"%4": 999}, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.Unread("%4")) != 0 || len(s.Pending()["dev"]) != 1 {
		t.Fatalf("after reuse: unread %v pending %v", s.Unread("%4"), s.Pending())
	}
}

func TestFindByPrefix(t *testing.T) {
	s := newStore(t)
	a, b := msg("x", "1"), msg("x", "2")
	a.ID, b.ID = "01AAAA0000000000000000000A", "01AAAB0000000000000000000B"
	for _, m := range []*Message{a, b} {
		if err := s.Enqueue(m, nil); err != nil {
			t.Fatal(err)
		}
	}
	if m, err := s.Find("01aaab"); err != nil || m.Body != "2" {
		t.Fatalf("Find = %v, %v", m, err)
	}
	if _, err := s.Find("01AAA"); err != ErrAmbiguousID {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Find("02"); err != ErrNoMessage {
		t.Fatalf("err = %v", err)
	}
}

func TestBodyLimit(t *testing.T) {
	s := newStore(t)
	if err := s.Enqueue(msg("x", strings.Repeat("a", MaxBody+1)), nil); err == nil {
		t.Fatal("oversized body accepted")
	}
}

func TestAgentsArePrunedWhenPaneGoesOrIsReused(t *testing.T) {
	s := newStore(t)
	for _, m := range []AgentMeta{{Pane: "%1", PID: 10, Name: "a"}, {Pane: "%2", PID: 20, Name: "b"}, {Pane: "%3", PID: 30, Name: "c"}} {
		if err := s.SaveAgent(m); err != nil {
			t.Fatal(err)
		}
	}
	got := s.Agents(map[string]int{"%1": 10, "%2": 99})
	if len(got) != 1 || got["%1"].Name != "a" {
		t.Fatalf("agents = %v", got)
	}
	if again := s.Agents(map[string]int{"%1": 10, "%2": 20, "%3": 30}); len(again) != 1 {
		t.Fatalf("pruned agents came back: %v", again)
	}
}
