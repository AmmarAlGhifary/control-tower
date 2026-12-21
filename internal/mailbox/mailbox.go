// Package mailbox stores messages in per-pane inboxes and a pending queue, and keeps the message log.
//
// Layout under the state directory (0700):
//
//	inbox/<pane>/owner        pane pid and agent name, to detect pane-id reuse
//	inbox/<pane>/{tmp,new,cur}/<id>.json
//	pending/<name>/{tmp,new}/<id>.json
//	log/messages.jsonl
//	lock
//
// Every write goes to tmp/ and is renamed into place. Renaming new/ to cur/ is the single act of
// delivery: whoever renames first delivers, so a message is never delivered twice.
package mailbox

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/oklog/ulid/v2"
	"golang.org/x/sys/unix"
)

// MaxBody is the largest message body accepted.
const MaxBody = 64 * 1024

const logRotateSize = 10 << 20

// Message is one message, stored as one JSON file named by its id.
type Message struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	FromPane  string `json:"from_pane,omitempty"`
	Sender    string `json:"sender"`
	To        string `json:"to"`
	ToPane    string `json:"to_pane,omitempty"`
	Body      string `json:"body"`
	ReplyTo   string `json:"reply_to,omitempty"`
	Task      bool   `json:"task,omitempty"` // the first message to a spawned agent
	CreatedAt string `json:"created_at"`
}

// Target is a live pane a message can be put in the inbox of.
type Target struct {
	Pane string // pane id such as %3
	PID  int    // the pane's root process, to tell a reused pane id from the original
	Name string
}

// Errors returned by Find.
var (
	ErrNoMessage   = errors.New("no message with that id")
	ErrAmbiguousID = errors.New("id prefix matches more than one message")
)

// Store is the state directory.
type Store struct {
	Dir string
}

// NewID returns a new message id (a ULID, so ids sort by time).
func NewID() string {
	return ulid.Make().String()
}

// DefaultDir is TOWER_HOME, else $XDG_STATE_HOME/tower, else the platform's state directory.
func DefaultDir() (string, error) {
	if d := os.Getenv("TOWER_HOME"); d != "" {
		return d, nil
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "tower"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "tower"), nil
	}
	return filepath.Join(home, ".local", "state", "tower"), nil
}

// Open creates the state directory if needed and refuses one that is owned by another user
// or open to group or others.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return nil, fmt.Errorf("state directory %s is owned by another user", dir)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("state directory %s has permissions %#o; run: chmod 700 %q", dir, perm, dir)
	}
	return &Store{Dir: dir}, nil
}

// Enqueue stores m in target's inbox, or in the pending queue for m.To when target is nil,
// and appends it to the log.
func (s *Store) Enqueue(m *Message, target *Target) error {
	if len(m.Body) > MaxBody {
		return fmt.Errorf("message body is %d bytes; the limit is %d (write it to a file and send the path)", len(m.Body), MaxBody)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	dir := s.pendingDir(m.To)
	if target != nil {
		if dir, err = s.ensureInbox(*target); err != nil {
			return err
		}
	}
	if err := writeAtomic(dir, m.ID, data); err != nil {
		return err
	}
	return s.appendLog(data)
}

// Reconcile moves unread messages of panes that are gone (or whose id was reused) to the pending
// queue under their name, and pending messages to the inbox of a live agent that now has that name.
// panes maps every live pane id to its root pid; named lists live agents. It returns the panes
// that received pending messages.
func (s *Store) Reconcile(panes map[string]int, named []Target) ([]string, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	inboxes, _ := os.ReadDir(filepath.Join(s.Dir, "inbox"))
	for _, e := range inboxes {
		dir := filepath.Join(s.Dir, "inbox", e.Name())
		pid, name := readOwner(dir)
		if livePID, ok := panes[e.Name()]; !ok || livePID != pid {
			if err := s.evict(dir, name); err != nil {
				return nil, err
			}
		}
	}

	var filled []string
	pendings, _ := os.ReadDir(filepath.Join(s.Dir, "pending"))
	for _, e := range pendings {
		var match []Target
		for _, t := range named {
			if strings.EqualFold(t.Name, e.Name()) {
				match = append(match, t)
			}
		}
		if len(match) != 1 {
			continue
		}
		inbox, err := s.ensureInbox(match[0])
		if err != nil {
			return nil, err
		}
		pdir := filepath.Join(s.Dir, "pending", e.Name())
		if err := moveAll(filepath.Join(pdir, "new"), filepath.Join(inbox, "new")); err != nil {
			return nil, err
		}
		_ = os.RemoveAll(pdir)
		filled = append(filled, match[0].Pane)
	}
	return filled, nil
}

// Unread returns the undelivered messages in a pane's inbox, oldest first.
func (s *Store) Unread(pane string) []Message {
	return readDir(filepath.Join(s.inboxDir(pane), "new"))
}

// Pending returns the queued messages for names with no live agent, oldest first.
func (s *Store) Pending() map[string][]Message {
	out := map[string][]Message{}
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "pending"))
	for _, e := range entries {
		if msgs := readDir(filepath.Join(s.Dir, "pending", e.Name(), "new")); len(msgs) > 0 {
			out[e.Name()] = msgs
		}
	}
	return out
}

// Claim marks a message delivered. It returns false if another process delivered it first.
func (s *Store) Claim(pane, id string) bool {
	dir := s.inboxDir(pane)
	return os.Rename(filepath.Join(dir, "new", id+".json"), filepath.Join(dir, "cur", id+".json")) == nil
}

// Unclaim returns a claimed message to the unread queue, after a failed paste.
func (s *Store) Unclaim(pane, id string) {
	dir := s.inboxDir(pane)
	_ = os.Rename(filepath.Join(dir, "cur", id+".json"), filepath.Join(dir, "new", id+".json"))
}

// Delivered reports whether a message has been delivered to a pane.
func (s *Store) Delivered(pane, id string) bool {
	_, err := os.Stat(filepath.Join(s.inboxDir(pane), "cur", id+".json"))
	return err == nil
}

// Find returns the logged message whose id starts with prefix (case-insensitive).
func (s *Store) Find(prefix string) (Message, error) {
	prefix = strings.ToUpper(prefix)
	var found []Message
	for _, m := range s.Log() {
		if strings.HasPrefix(m.ID, prefix) {
			found = append(found, m)
		}
	}
	switch len(found) {
	case 0:
		return Message{}, ErrNoMessage
	case 1:
		return found[0], nil
	}
	return Message{}, ErrAmbiguousID
}

// Log returns every logged message, oldest first, including the rotated file.
func (s *Store) Log() []Message {
	var out []Message
	for _, name := range []string{"messages.jsonl.1", "messages.jsonl"} {
		out = append(out, readLog(filepath.Join(s.LogPath(), "..", name))...)
	}
	return out
}

// LogPath is the current message log file.
func (s *Store) LogPath() string {
	return filepath.Join(s.Dir, "log", "messages.jsonl")
}

// ReadLogFrom parses log lines starting at byte offset off and returns the messages and the new offset.
func ReadLogFrom(path string, off int64) ([]Message, int64) {
	f, err := os.Open(path)
	if err != nil {
		return nil, off
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err == nil && fi.Size() < off {
		off = 0 // rotated
	}
	if _, err := f.Seek(off, 0); err != nil {
		return nil, off
	}
	var out []Message
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break // a partial last line is read next time
		}
		off += int64(len(line))
		var m Message
		if json.Unmarshal(line, &m) == nil {
			out = append(out, m)
		}
	}
	return out, off
}

func (s *Store) inboxDir(pane string) string {
	return filepath.Join(s.Dir, "inbox", pane)
}

func (s *Store) pendingDir(name string) string {
	return filepath.Join(s.Dir, "pending", strings.ToLower(name))
}

// ensureInbox creates t's inbox, first evicting an inbox left by an earlier pane with the same id.
// Callers hold the lock.
func (s *Store) ensureInbox(t Target) (string, error) {
	dir := s.inboxDir(t.Pane)
	if pid, name := readOwner(dir); pid != 0 && pid != t.PID {
		if err := s.evict(dir, name); err != nil {
			return "", err
		}
	}
	for _, sub := range []string{"tmp", "new", "cur"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return "", err
		}
	}
	if pid, name := readOwner(dir); pid != t.PID || name != t.Name {
		owner := fmt.Sprintf("%d\t%s\n", t.PID, t.Name)
		if err := writeFileAtomic(filepath.Join(dir, "owner"), []byte(owner)); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// evict moves an inbox's unread messages to the pending queue for its name and removes the inbox.
func (s *Store) evict(dir, name string) error {
	if name != "" {
		if err := moveAll(filepath.Join(dir, "new"), filepath.Join(s.pendingDir(name), "new")); err != nil {
			return err
		}
	}
	return os.RemoveAll(dir)
}

// LockPane serializes delivery to one pane across processes.
func (s *Store) LockPane(pane string) (func(), error) {
	if err := os.MkdirAll(filepath.Join(s.Dir, "locks"), 0o700); err != nil {
		return nil, err
	}
	return flock(filepath.Join(s.Dir, "locks", pane+".lock"))
}

func (s *Store) lock() (func(), error) {
	return flock(filepath.Join(s.Dir, "lock"))
}

func flock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() }, nil
}

// appendLog appends one line to the log, rotating it past logRotateSize. Callers hold the lock.
func (s *Store) appendLog(data []byte) error {
	path := s.LogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > logRotateSize {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func readOwner(dir string) (int, string) {
	data, err := os.ReadFile(filepath.Join(dir, "owner"))
	if err != nil {
		return 0, ""
	}
	pidStr, name, _ := strings.Cut(strings.TrimSpace(string(data)), "\t")
	pid, _ := strconv.Atoi(pidStr)
	return pid, name
}

// writeAtomic writes dir/tmp/<id>.json, then renames it into dir/new/.
func writeAtomic(dir, id string, data []byte) error {
	for _, sub := range []string{"tmp", "new"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return err
		}
	}
	tmp := filepath.Join(dir, "tmp", id+".json")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "new", id+".json"))
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func moveAll(from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil || len(entries) == 0 {
		return nil
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func readDir(dir string) []Message {
	entries, _ := os.ReadDir(dir)
	var out []Message
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // delivered by someone else meanwhile
		}
		var m Message
		if json.Unmarshal(data, &m) == nil {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func readLog(path string) []Message {
	msgs, _ := ReadLogFrom(path, 0)
	return msgs
}
