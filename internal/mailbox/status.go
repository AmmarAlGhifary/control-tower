package mailbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Agent states reported by turn hooks.
const (
	StateIdle = "idle"
	StateBusy = "busy"
)

// Status is an agent's state as its turn hooks last reported it.
type Status struct {
	State string    `json:"state"`
	PID   int       `json:"pid"` // the pane's root process when it was written
	At    time.Time `json:"at"`
}

// SetStatus records pane's hook-reported state.
func (s *Store) SetStatus(pane string, pid int, state string) error {
	if state != StateIdle && state != StateBusy {
		return fmt.Errorf("status must be %s or %s", StateIdle, StateBusy)
	}
	dir := filepath.Join(s.Dir, "status")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(Status{State: state, PID: pid, At: time.Now()})
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, pane), data)
}

// GetStatus returns pane's hook-reported state. A status written for an earlier pane with the same id
// (another root pid) does not count.
func (s *Store) GetStatus(pane string, pid int) (Status, bool) {
	data, err := os.ReadFile(filepath.Join(s.Dir, "status", pane))
	if err != nil {
		return Status{}, false
	}
	var st Status
	if json.Unmarshal(data, &st) != nil || pid != 0 && st.PID != 0 && st.PID != pid {
		return Status{}, false
	}
	return st, true
}

// SentWithin counts logged messages from sender to receiver created in the last d.
func (s *Store) SentWithin(from, fromPane, to, toPane string, d time.Duration) int {
	since := time.Now().Add(-d)
	n := 0
	for _, m := range s.Log() {
		t, err := time.Parse(time.RFC3339, m.CreatedAt)
		if err != nil || t.Before(since) {
			continue
		}
		sameFrom := fromPane != "" && m.FromPane == fromPane || fromPane == "" && m.FromPane == "" && strings.EqualFold(m.From, from)
		sameTo := toPane != "" && m.ToPane == toPane || strings.EqualFold(m.To, to)
		if sameFrom && sameTo {
			n++
		}
	}
	return n
}

// CourierLock takes the single courier slot of pane without waiting. ok is false when another
// courier holds it. The pid file couriers/<id>.pid names the message that started the courier.
func (s *Store) CourierLock(pane, id string) (release func(), ok bool, err error) {
	dir := filepath.Join(s.Dir, "couriers")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(dir, pane+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, false, nil
	}
	pidFile := filepath.Join(dir, id+".pid")
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\t"+pane+"\n"), 0o600)
	return func() {
		_ = os.Remove(pidFile)
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, true, nil
}
