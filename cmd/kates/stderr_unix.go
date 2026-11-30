//go:build darwin || linux

package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync"

	"golang.org/x/sys/unix"
)

// stderrTempDir is where the stderr temp file is created ("" = the system
// default); tests replace it.
var stderrTempDir = ""

// maxReplay is the most of the redirected output copied back to the terminal
// after a panic: its end, which holds the panic and its trace.
const maxReplay = 256 << 10

// redirectStderr points file descriptor 2 at path (appended to, created with
// mode 0600) until the returned func restores it. Redirecting the descriptor,
// not just os.Stderr, catches every writer: libraries that captured os.Stderr
// earlier, and child processes such as kubeconfig credential plugins, which
// inherit fd 2.
//
// With path empty, fd 2 points at a 0600 temp file that is unlinked at once,
// so it never outlives the process; restore(true) copies its end (only
// library output, never written by kates itself) to the restored terminal,
// for a panic that Bubble Tea recovered and printed there.
//
// While redirected, a fatal crash (an unrecovered panic in any goroutine) is
// also written to the terminal through runtime/debug.SetCrashOutput, so it is
// not lost.
//
// terminal is the original fd 2, open until restore: what a program the UI
// hands the terminal to, such as the editor, gets as its stderr.
func redirectStderr(path string) (restore func(replay bool), terminal *os.File, err error) {
	var target *os.File
	temp := path == ""
	if temp {
		target, err = os.CreateTemp(stderrTempDir, "kates-stderr-*")
		if err == nil {
			err = os.Remove(target.Name()) // the open descriptor keeps it readable
		}
	} else {
		target, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	}
	if err == nil {
		err = target.Chmod(0o600)
	}
	if err != nil {
		if target != nil {
			_ = target.Close()
		}
		return nil, nil, fmt.Errorf("redirect stderr: %w", err)
	}
	saved, err := unix.Dup(2)
	if err != nil {
		_ = target.Close()
		return nil, nil, fmt.Errorf("redirect stderr: %w", err)
	}
	unix.CloseOnExec(saved) // child processes get the redirected fd 2 only
	if err := setCrashOutput(saved); err != nil {
		_ = unix.Close(saved)
		_ = target.Close()
		return nil, nil, fmt.Errorf("redirect stderr: %w", err)
	}
	termFD, err := unix.Dup(saved)
	if err != nil {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		_ = unix.Close(saved)
		_ = target.Close()
		return nil, nil, fmt.Errorf("redirect stderr: %w", err)
	}
	unix.CloseOnExec(termFD) // given to a child only as its stderr, explicitly
	terminal = os.NewFile(uintptr(termFD), "terminal")
	if err := dupFD(int(target.Fd()), 2); err != nil {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		_ = unix.Close(saved)
		_ = terminal.Close()
		_ = target.Close()
		return nil, nil, fmt.Errorf("redirect stderr: %w", err)
	}
	var once sync.Once
	return func(replay bool) {
		once.Do(func() {
			_ = terminal.Close()
			_ = dupFD(saved, 2)
			_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
			_ = unix.Close(saved)
			if temp && replay {
				replayTail(target, os.Stderr)
			}
			_ = target.Close()
		})
	}, terminal, nil
}

// setCrashOutput sends fatal crash output to a copy of fd as well.
func setCrashOutput(fd int) error {
	dup, err := unix.Dup(fd)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(dup), "terminal")
	defer f.Close() // SetCrashOutput keeps its own copy
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// replayTail copies the last maxReplay bytes of f to w.
func replayTail(f *os.File, w io.Writer) {
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return
	}
	if _, err := f.Seek(max(end-maxReplay, 0), io.SeekStart); err != nil {
		return
	}
	_, _ = io.Copy(w, f)
}
