package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// logSaveDir is the directory under the temporary directory that ctrl+s
// saves logs to.
const logSaveDir = "kates-logs"

// logSavedMsg is the result of saving the logs view.
type logSavedMsg struct {
	path  string
	lines int
	err   error
}

// shifted writes a shifted letter as k9s does, "shift+c", whichever way the
// terminal reports it.
func shifted(k string) string {
	if len(k) == 1 && k[0] >= 'A' && k[0] <= 'Z' {
		return "shift+" + strings.ToLower(k)
	}
	return k
}

// handleLogsKey handles a key in the logs view: k9s's keys, then kates's
// shift+s and shift+n for the source and container. The digits pick a time
// range here, not an atespace.
func (m appModel) handleLogsKey(k string) (tea.Model, tea.Cmd) {
	v := m.viewer
	w, h := m.logPane()
	switch shifted(k) {
	case "q":
		cmd := m.quit()
		return m, cmd
	case "?":
		m.help = true
	case "esc":
		m.viewer = nil // the screen below is as it was left
	case "up", "k":
		v.ScrollLogs(-1, w, h)
	case "down", "j":
		v.ScrollLogs(1, w, h)
	case "pgup", "ctrl+b":
		v.ScrollLogs(-h, w, h)
	case "pgdown", "ctrl+f":
		v.ScrollLogs(h, w, h)
	case "g", "home", "1":
		v.LogsHead()
	case "shift+g", "end":
		v.LogsTail()
	case "0":
		v.LogsTail()
		f := v.logFilter
		f.Since = 0
		m.setLogFilter(f)
	case "2", "3", "4", "5", "6":
		f := v.logFilter
		f.Since = logRanges[k]
		m.setLogFilter(f)
	case "left", "h":
		v.ScrollLogsRight(-hScrollStep, w, h)
	case "right", "l":
		v.ScrollLogsRight(hScrollStep, w, h)
	case "s":
		v.ToggleAutoscroll(w, h)
	case "w":
		v.ToggleWrap()
	case "t":
		v.ToggleTimestamps()
	case "f":
		v.ToggleFullScreen()
	case "m":
		v.MarkLogs(m.now())
	case "shift+c":
		v.ClearLogs()
	case "c":
		return m.copyLogs()
	case "ctrl+s":
		return m.saveLogs()
	case "shift+s", "shift+n":
		cmd := m.cycleLogFilter(shifted(k))
		return m, cmd
	}
	return m, nil
}

// copyLogs copies the logs view's lines, as plain text, to the terminal's
// clipboard with OSC 52; a terminal without OSC 52 ignores it.
func (m appModel) copyLogs() (tea.Model, tea.Cmd) {
	v := m.viewer
	if len(v.logLines) == 0 {
		cmd := m.setNotice("no log lines to copy", false)
		return m, cmd
	}
	n := len(v.logLines)
	notice := m.setNotice(fmt.Sprintf("copied %d log lines to the clipboard", n), false)
	return m, tea.Batch(tea.SetClipboard(v.logPlain()), notice)
}

// saveLogs writes the logs view's lines, as plain text, to a new file under
// the temporary directory; the result says where.
func (m appModel) saveLogs() (tea.Model, tea.Cmd) {
	v := m.viewer
	if len(v.logLines) == 0 {
		cmd := m.setNotice("no log lines to save", false)
		return m, cmd
	}
	dir := filepath.Join(os.TempDir(), logSaveDir)
	name := fileSafe(v.ref.Atespace) + "-" + fileSafe(v.ref.Name) + "-" + m.now().Format("20060102-150405")
	text, n := v.logPlain(), len(v.logLines)
	return m, func() tea.Msg {
		path, err := writeLogFile(dir, name, text)
		return logSavedMsg{path: path, lines: n, err: err}
	}
}

func (m appModel) handleLogSaved(msg logSavedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		cmd := m.setNotice("save failed: "+Clean(msg.err.Error()), true)
		return m, cmd
	}
	cmd := m.setNotice(fmt.Sprintf("saved %d log lines to %s", msg.lines, Clean(msg.path)), false)
	return m, cmd
}

// fileSafe is s with every character but ASCII letters, digits, '_' and '-'
// replaced by '_', so a name cannot reach outside the save directory.
func fileSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		}
		return '_'
	}, s)
	if s == "" {
		return "_"
	}
	return s
}

// writeLogFile writes text to dir/name.log, or name-2.log and on when that
// exists, creating dir private to the user (0700) and the file readable by
// the user alone (0600). It refuses a dir that is not a directory of the
// user's own, such as a symbolic link another user left in a shared
// temporary directory.
func writeLogFile(dir, name, text string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	for i := 1; i < 100; i++ {
		file := name
		if i > 1 {
			file = fmt.Sprintf("%s-%d", name, i)
		}
		path := filepath.Join(dir, file+".log")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(text)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		return path, werr
	}
	return "", fmt.Errorf("too many saved logs named %s in %s", name, dir)
}
