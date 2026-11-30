//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// withFD2 points file descriptor 2 at a fresh file for the test, standing in
// for the terminal, and returns that file's path.
func withFD2(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "terminal")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := unix.Dup(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := dupFD(int(f.Fd()), 2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dupFD(saved, 2)
		_ = unix.Close(saved)
		_ = f.Close()
	})
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func childStderr(t *testing.T, msg string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", fmt.Sprintf("echo %s >&2", msg))
	cmd.Stderr = os.Stderr // what client-go hands an exec credential plugin
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestRedirectStderrToDebugLog(t *testing.T) {
	terminal := withFD2(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")
	restore, _, err := redirectStderr(logPath)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, "from-go")
	childStderr(t, "from-child")
	restore(false)
	fmt.Fprintln(os.Stderr, "after-restore")

	got := readFile(t, logPath)
	for _, want := range []string{"from-go", "from-child"} {
		if !strings.Contains(got, want) {
			t.Errorf("debug log lacks %q: %q", want, got)
		}
	}
	if strings.Contains(got, "after-restore") {
		t.Errorf("debug log got a write after restore: %q", got)
	}
	term := readFile(t, terminal)
	if strings.Contains(term, "from-go") || strings.Contains(term, "from-child") {
		t.Errorf("terminal got output while redirected: %q", term)
	}
	if !strings.Contains(term, "after-restore") {
		t.Errorf("terminal lacks the write after restore: %q", term)
	}
	st, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("debug log mode = %o, want 600", mode)
	}
}

// withTempDir points the stderr temp file at a fresh directory for the test
// and returns it.
func withTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := stderrTempDir
	stderrTempDir = dir
	t.Cleanup(func() { stderrTempDir = old })
	return dir
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func TestRedirectStderrWithoutDebugLog(t *testing.T) {
	terminal := withFD2(t)
	dir := withTempDir(t)
	restore, _, err := redirectStderr("")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, "from-go")
	childStderr(t, "from-child")
	restore(false)
	restore(false) // idempotent
	fmt.Fprintln(os.Stderr, "after-restore")
	if term := readFile(t, terminal); term != "after-restore\n" {
		t.Errorf("terminal = %q, want only the write after restore", term)
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Errorf("temp files left behind: %v", names)
	}
}

func TestRedirectStderrKeepsTerminalForChildren(t *testing.T) {
	terminal := withFD2(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")
	restore, term, err := redirectStderr(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "echo editor-error >&2")
	cmd.Stderr = term // what the UI gives the editor
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	restore(false)
	if got := readFile(t, terminal); !strings.Contains(got, "editor-error") {
		t.Errorf("terminal = %q, want the editor's stderr", got)
	}
	if got := readFile(t, logPath); strings.Contains(got, "editor-error") {
		t.Errorf("the editor's stderr went to the redirect: %q", got)
	}
	if _, err := term.Write([]byte("x")); err == nil {
		t.Error("terminal still open after restore")
	}
}

func TestRedirectStderrReplaysOnPanic(t *testing.T) {
	terminal := withFD2(t)
	dir := withTempDir(t)
	restore, _, err := redirectStderr("")
	if err != nil {
		t.Fatal(err)
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Errorf("temp file visible while redirected: %v", names)
	}
	fmt.Fprintln(os.Stderr, "Caught panic: boom")
	childStderr(t, "from-child")
	restore(true)
	restore(true) // idempotent: replayed once
	got := readFile(t, terminal)
	if strings.Count(got, "Caught panic: boom") != 1 || !strings.Contains(got, "from-child") {
		t.Errorf("terminal = %q, want the redirected output once", got)
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Errorf("temp files left behind: %v", names)
	}
}

// crashEnv makes the test binary act as a crashing kates in
// TestCrashOutputReachesTerminal.
const crashEnv = "KATES_TEST_CRASH_CHILD"

func TestCrashOutputReachesTerminal(t *testing.T) {
	if os.Getenv(crashEnv) == "1" {
		if _, _, err := redirectStderr(""); err != nil {
			fmt.Println("redirect:", err)
			os.Exit(3)
		}
		go func() { panic("boom-in-library-goroutine") }()
		select {} // the panic kills the process
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashOutputReachesTerminal$", "-test.count=1")
	cmd.Env = append(os.Environ(), crashEnv+"=1")
	var terminal strings.Builder // a pipe standing in for the terminal
	cmd.Stderr = &terminal
	err := cmd.Run()
	if err == nil {
		t.Fatal("child did not crash")
	}
	got := terminal.String()
	if !strings.Contains(got, "panic: boom-in-library-goroutine") || !strings.Contains(got, "goroutine ") {
		t.Errorf("terminal got %q, want the panic and its trace", got)
	}
}
