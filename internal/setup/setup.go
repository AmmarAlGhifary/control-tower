// Package setup writes and removes agent hooks and permission settings.
package setup

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Subcommands lists the tower subcommands pre-approved by setup (stop is intentionally excluded).
var Subcommands = []string{"send", "reply", "ps", "peek", "wait", "inbox", "spawn"}

const backupSuffix = ".tower-bak"

// Options configures a setup or uninstall run.
type Options struct {
	DryRun     bool
	Uninstall  bool
	In         io.Reader
	Out        io.Writer
	Err        io.Writer
	LookPath   func(string) (string, error)
	Executable func() (string, error)
	HomeDir    string
	Getenv     func(string) string
}

type fileChange struct {
	Path        string
	Orig        []byte
	OrigExisted bool
	New         []byte
	Delete      bool
	Note        string
	SemanticEq  func(a, b []byte) bool
}

func (o *Options) withDefaults() error {
	if o.In == nil {
		o.In = os.Stdin
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Executable == nil {
		o.Executable = os.Executable
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.HomeDir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("home directory: %w", err)
		}
		o.HomeDir = h
	}
	return nil
}

func (o Options) getenv(key string) string {
	if o.Getenv != nil {
		return o.Getenv(key)
	}
	return os.Getenv(key)
}

func (o Options) hasBinary(name string) bool {
	_, err := o.LookPath(name)
	return err == nil
}

// Run executes tower setup or uninstall.
func Run(opts Options) error {
	if err := opts.withDefaults(); err != nil {
		return err
	}

	warnPathMismatch(opts)

	var changes []fileChange
	var err error

	if opts.Uninstall || opts.hasBinary("claude") {
		c, cerr := claudeChanges(opts)
		if cerr != nil {
			return cerr
		}
		changes = append(changes, c...)
	}
	if opts.Uninstall || opts.hasBinary("gemini") {
		c, cerr := geminiChanges(opts)
		if cerr != nil {
			return cerr
		}
		changes = append(changes, c...)
	}
	if opts.Uninstall || opts.hasBinary("agy") {
		c, cerr := agyChanges(opts)
		if cerr != nil {
			return cerr
		}
		changes = append(changes, c...)
	}
	if opts.Uninstall || opts.hasBinary("codex") {
		c, cerr := codexChanges(opts)
		if cerr != nil {
			return cerr
		}
		changes = append(changes, c...)
	}

	changes = resolveChanges(opts, changes)
	if len(changes) == 0 {
		fmt.Fprintln(opts.Out, "Nothing to change.")
		return nil
	}

	var notes []string
	for _, c := range changes {
		d := unifiedDiff(c.Path, c.Orig, c.New, c.OrigExisted, c.Delete)
		if d != "" {
			fmt.Fprint(opts.Out, d)
		}
		if c.Note != "" {
			notes = append(notes, c.Note)
		}
	}
	for _, n := range notes {
		fmt.Fprintln(opts.Out, n)
	}

	if opts.DryRun {
		fmt.Fprintln(opts.Out, "dry-run: no files modified")
		return nil
	}

	fmt.Fprint(opts.Out, "Apply these changes? [y/N] ")
	reader := bufio.NewReader(opts.In)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read confirmation: %w", err)
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans != "y" && ans != "yes" {
		fmt.Fprintln(opts.Out, "Aborted.")
		return nil
	}

	for _, c := range changes {
		if err := applyChange(opts, c); err != nil {
			return err
		}
	}
	return nil
}

func warnPathMismatch(opts Options) {
	exe, err := opts.Executable()
	if err != nil {
		return
	}
	evalExe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		evalExe = exe
	}
	pathTower, err := opts.LookPath("tower")
	if err != nil {
		fmt.Fprintf(opts.Err, "warning: tower not found on PATH (running %s)\n", evalExe)
		return
	}
	evalPath, err := filepath.EvalSymlinks(pathTower)
	if err != nil {
		evalPath = pathTower
	}
	if evalPath != evalExe {
		fmt.Fprintf(opts.Err, "warning: tower on PATH (%s -> %s) is not this binary (%s)\n", pathTower, evalPath, evalExe)
	}
}

func resolveChanges(opts Options, raw []fileChange) []fileChange {
	var out []fileChange
	for _, c := range raw {
		if opts.Uninstall {
			bakPath := c.Path + backupSuffix
			if bak, ok, err := readOptional(bakPath); err == nil && ok {
				if c.SemanticEq != nil && !c.Delete && c.SemanticEq(bak, c.New) {
					c.New = bak
				} else if c.Delete && len(bytes.TrimSpace(bak)) == 0 {
					c.New = bak
					c.Delete = false
				}
			}
		}
		if c.Delete {
			if c.OrigExisted {
				out = append(out, c)
			}
			continue
		}
		if c.OrigExisted && bytes.Equal(c.Orig, c.New) {
			continue
		}
		if c.OrigExisted && c.SemanticEq != nil && c.SemanticEq(c.Orig, c.New) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func applyChange(opts Options, c fileChange) error {
	bakPath := c.Path + backupSuffix
	if opts.Uninstall {
		if c.Delete {
			if err := os.Remove(c.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", c.Path, err)
			}
		} else {
			if err := writeFilePreserveMode(c.Path, c.New); err != nil {
				return err
			}
		}
		if err := os.Remove(bakPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove backup %s: %w", bakPath, err)
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(c.Path), err)
	}
	if c.OrigExisted {
		if _, err := os.Stat(bakPath); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(bakPath, c.Orig, 0o600); err != nil {
				return fmt.Errorf("write backup %s: %w", bakPath, err)
			}
		}
	}
	return writeFilePreserveMode(c.Path, c.New)
}

func writeFilePreserveMode(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func readOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	return data, true, nil
}

func jsonUninstallChange(path string, orig []byte, existed bool, root map[string]any) fileChange {
	if len(root) == 0 {
		if _, hasBak, _ := readOptional(path + backupSuffix); !hasBak {
			return fileChange{
				Path:        path,
				Orig:        orig,
				OrigExisted: existed,
				Delete:      true,
				SemanticEq:  jsonEqual,
			}
		}
	}
	updated, _ := marshalJSON(root)
	return fileChange{
		Path:        path,
		Orig:        orig,
		OrigExisted: existed,
		New:         updated,
		SemanticEq:  jsonEqual,
	}
}

func tomlUninstallChange(path string, orig []byte, existed bool, cfg map[string]any) fileChange {
	if len(cfg) == 0 {
		if _, hasBak, _ := readOptional(path + backupSuffix); !hasBak {
			return fileChange{
				Path:        path,
				Orig:        orig,
				OrigExisted: existed,
				Delete:      true,
				SemanticEq:  tomlEqual,
			}
		}
	}
	updated, _ := marshalTOML(cfg)
	return fileChange{
		Path:        path,
		Orig:        orig,
		OrigExisted: existed,
		New:         updated,
		SemanticEq:  tomlEqual,
	}
}
