package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

var binDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tower-e2e-bin")
	if err != nil {
		panic(err)
	}
	binDir = dir
	for _, pkg := range []string{"cmd/tower", "test/fakeagent"} {
		out, err := exec.Command("go", "build", "-o", binDir, "../../"+pkg).CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "build %s: %v\n%s", pkg, err, out)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(binDir)
	os.Exit(code)
}

// world is a private tmux server plus a private tower state directory.
type world struct {
	t      *testing.T
	dumped map[string]bool
	tmux   tmux.Server
	dir    string
	env    []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := t.TempDir()
	sock := fmt.Sprintf("tower-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	env := []string{
		"TOWER_HOME=" + filepath.Join(dir, "state"),
		"TOWER_TMUX=-L " + sock,
		"TOWER_EXTRA_AGENTS=fakeagent",
		"TOWER_QUIET_MS=300",
		"TOWER_RATE_LIMIT=1000",
		"XDG_CONFIG_HOME=" + dir,
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	w := &world{t: t, dumped: map[string]bool{}, dir: dir, env: env, tmux: tmux.Server{Socket: sock, Config: "/dev/null", Env: env}}
	if _, err := w.tmux.Run("new-session", "-d", "-s", "main", "-n", "home", "-x", "160", "-y", "50", "sleep", "3600"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = w.tmux.Run("kill-server") })
	return w
}

// agent starts a fakeagent in a new window called name and returns its pane id.
func (w *world) agent(name string) string {
	return w.window(name, filepath.Join(binDir, "fakeagent"), w.logPath(name))
}

func (w *world) window(name string, argv ...string) string {
	w.t.Helper()
	args := append([]string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "main", "-n", name}, argv...)
	id, err := w.tmux.Run(args...)
	if err != nil {
		w.t.Fatal(err)
	}
	w.eventually(fmt.Sprintf("%s shows a prompt", name), func() bool {
		out, _ := w.tmux.Capture(id, 0)
		return strings.Contains(out, ">") || strings.Contains(out, "$")
	})
	return id
}

// typeLine types text into a pane, as a user would, and presses Enter.
func (w *world) typeLine(pane, text string) {
	w.t.Helper()
	if _, err := w.tmux.Run("send-keys", "-t", pane, "-l", text); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.tmux.Run("send-keys", "-t", pane, "Enter"); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) logPath(name string) string {
	return filepath.Join(w.dir, name+".log")
}

// lines returns the logged lines of a fakeagent.
func (w *world) lines(name string) []string {
	data, _ := os.ReadFile(w.logPath(name))
	return strings.Split(string(data), "\n")
}

func (w *world) logContains(name, sub string) bool {
	for _, l := range w.lines(name) {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// tower runs the tower binary from the test process and returns stdout, stderr and the exit code.
func (w *world) tower(detached bool, args ...string) (string, string, int) {
	cmd := exec.Command(filepath.Join(binDir, "tower"), args...)
	cmd.Env = append(os.Environ(), w.env...)
	if detached {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		w.t.Fatal(err)
	}
	return stdout.String(), stderr.String(), code
}

func (w *world) countLines(name string, re *regexp.Regexp) int {
	n := 0
	for _, l := range w.lines(name) {
		if re.MatchString(l) {
			n++
		}
	}
	return n
}

// dumpOnFailure logs a fakeagent's log if the test fails.
func (w *world) dumpOnFailure(name string) {
	if w.dumped[name] {
		return
	}
	w.dumped[name] = true
	w.t.Cleanup(func() {
		if w.t.Failed() {
			w.t.Logf("%s log:\n%s", name, strings.Join(w.lines(name), "\n"))
		}
	})
}

func (w *world) eventually(what string, ok func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting until %s", what)
}
