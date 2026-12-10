package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func testOpts(home string, installed ...string) Options {
	have := make(map[string]bool, len(installed))
	for _, k := range installed {
		have[k] = true
	}
	return Options{
		HomeDir: home,
		Getenv:  func(string) string { return "" },
		LookPath: func(name string) (string, error) {
			if name == "tower" || have[name] {
				return "/usr/local/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		Executable: func() (string, error) {
			return "/usr/local/bin/tower", nil
		},
	}
}

func TestSetupAndUninstallRoundTripEmptyHome(t *testing.T) {
	home := t.TempDir()
	var out, errBuf bytes.Buffer
	opts := testOpts(home, "claude", "gemini", "agy", "codex")
	opts.In = strings.NewReader("y\n")
	opts.Out = &out
	opts.Err = &errBuf

	if err := Run(opts); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "outside the sandbox") {
		t.Fatalf("expected Codex sandbox note in diff output, got:\n%s", out.String())
	}

	// Verify stop is never pre-approved.
	for _, p := range []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".gemini", "policies", "tower.toml"),
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(home, ".codex", "rules", "tower.rules"),
	} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if strings.Contains(string(data), "tower stop") || strings.Contains(string(data), `"stop"`) {
			t.Fatalf("%s must not pre-approve stop:\n%s", p, string(data))
		}
	}

	// Idempotent second run.
	out.Reset()
	opts.In = strings.NewReader("")
	if err := Run(opts); err != nil {
		t.Fatalf("second setup failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "Nothing to change." {
		t.Fatalf("expected no changes on second run, got:\n%s", out.String())
	}

	// Uninstall removes all created files.
	out.Reset()
	opts.Uninstall = true
	opts.In = strings.NewReader("y\n")
	if err := Run(opts); err != nil {
		t.Fatalf("uninstall failed: %v", err)
	}
	for _, p := range []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".gemini", "settings.json"),
		filepath.Join(home, ".gemini", "policies", "tower.toml"),
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(home, ".gemini", "config", "hooks.json"),
		filepath.Join(home, ".codex", "hooks.json"),
		filepath.Join(home, ".codex", "config.toml"),
		filepath.Join(home, ".codex", "rules", "tower.rules"),
	} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be removed after uninstall, stat err=%v", p, err)
		}
	}
}

func TestSetupAndUninstallByteIdenticalExistingConfigs(t *testing.T) {
	home := t.TempDir()

	claudeOrig := []byte("{\n  \"theme\": \"dark\",\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(git status)\"\n    ]\n  }\n}\n")
	geminiOrig := []byte("{\n  \"general\": { \"vimMode\": true }\n}\n")
	agySettingsOrig := []byte("{\n  \"agentMode\": \"auto\",\n  \"permissions\": {\n    \"allow\": [\n      \"command(git status)\"\n    ]\n  }\n}\n")
	agyHooksOrig := []byte("{\n  \"other\": { \"Stop\": [] }\n}\n")
	codexHooksOrig := []byte("{\n  \"hooks\": {\n    \"Stop\": [\n      {\n        \"hooks\": [\n          { \"type\": \"command\", \"command\": \"echo user-hook\" }\n        ]\n      }\n    ]\n  }\n}\n")
	codexCfgOrig := []byte("# user comment\nmodel = \"gpt-5\"\n")

	files := map[string][]byte{
		filepath.Join(home, ".claude", "settings.json"):                    claudeOrig,
		filepath.Join(home, ".gemini", "settings.json"):                    geminiOrig,
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"): agySettingsOrig,
		filepath.Join(home, ".gemini", "config", "hooks.json"):             agyHooksOrig,
		filepath.Join(home, ".codex", "hooks.json"):                        codexHooksOrig,
		filepath.Join(home, ".codex", "config.toml"):                       codexCfgOrig,
	}
	for p, data := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out, errBuf bytes.Buffer
	opts := testOpts(home, "claude", "gemini", "agy", "codex")
	opts.In = strings.NewReader("y\n")
	opts.Out = &out
	opts.Err = &errBuf

	if err := Run(opts); err != nil {
		t.Fatalf("setup failed: %v", err)
	}

	// Verify Codex config.toml has group index 1 for Stop (after existing user group 0).
	cfgData, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if _, err := toml.Decode(string(cfgData), &parsed); err != nil {
		t.Fatal(err)
	}
	hooksPath := filepath.Join(home, ".codex", "hooks.json")
	stopKey := hooksPath + ":stop:1:0"
	state := asMap(asMap(parsed["hooks"])["state"])
	if asMap(state[stopKey]) == nil {
		t.Fatalf("expected Codex trust entry %q in config.toml, got state=%v", stopKey, state)
	}

	// Uninstall and verify every existing file is byte-identical to its original.
	out.Reset()
	opts.Uninstall = true
	opts.In = strings.NewReader("y\n")
	if err := Run(opts); err != nil {
		t.Fatalf("uninstall failed: %v", err)
	}
	for p, orig := range files {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s after uninstall: %v", p, err)
		}
		if !bytes.Equal(got, orig) {
			t.Fatalf("%s not byte-identical after uninstall:\ngot:\n%s\nwant:\n%s", p, got, orig)
		}
		if _, err := os.Stat(p + backupSuffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected backup %s to be removed", p+backupSuffix)
		}
	}
}

func TestDryRunAndDeclineWriteNothing(t *testing.T) {
	home := t.TempDir()
	var out, errBuf bytes.Buffer
	opts := testOpts(home, "claude")
	opts.DryRun = true
	opts.Out = &out
	opts.Err = &errBuf

	if err := Run(opts); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), "dry-run: no files modified") {
		t.Fatalf("expected dry-run message, got:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry-run must not write files")
	}

	// Decline confirmation.
	out.Reset()
	opts.DryRun = false
	opts.In = strings.NewReader("n\n")
	if err := Run(opts); err != nil {
		t.Fatalf("decline failed: %v", err)
	}
	if !strings.Contains(out.String(), "Aborted.") {
		t.Fatalf("expected Aborted., got:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("declining confirmation must not write files")
	}
}

func TestWarnPathMismatch(t *testing.T) {
	home := t.TempDir()
	var out, errBuf bytes.Buffer
	opts := testOpts(home)
	opts.Out = &out
	opts.Err = &errBuf
	opts.Executable = func() (string, error) { return "/opt/homebrew/bin/tower", nil }
	opts.LookPath = func(name string) (string, error) {
		if name == "tower" {
			return "/Users/test/.local/bin/tower", nil
		}
		return "", errors.New("not found")
	}

	if err := Run(opts); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !strings.Contains(errBuf.String(), "is not this binary") {
		t.Fatalf("expected PATH mismatch warning, got: %q", errBuf.String())
	}
}

func TestCodexHookHashMatchesCanonicalJSON(t *testing.T) {
	got := codexHookHash("stop", "tower inbox --hook codex")
	raw := `{"event_name":"stop","hooks":[{"async":false,"command":"tower inbox --hook codex","type":"command"}]}`
	sum := sha256.Sum256([]byte(raw))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
