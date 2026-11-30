package substrate

import (
	"errors"
	"time"
)

// LogClass is a class of lines in an actor's log stream: kubectl ate logs
// actor --source. Container output carries its container's name; the
// lifecycle events the worker emits around a start, checkpoint, restore or
// termination carry none.
type LogClass int

const (
	LogAll        LogClass = iota // every line: --source all, the default
	LogContainers                 // container output, no lifecycle events
	LogLifecycle                  // only the actor's lifecycle events
)

func (c LogClass) String() string {
	switch c {
	case LogContainers:
		return "containers"
	case LogLifecycle:
		return "lifecycle"
	}
	return "all"
}

// SandboxContainer is the container name of the runsc diagnostics, which
// are hidden unless asked for by name, as kubectl ate logs actor -c does.
const SandboxContainer = "_sandbox"

// LogFilter selects which of an actor's log lines are shown, as kubectl ate
// logs actor --source and -c do, and how far back the stream starts, as
// kubectl logs --since does. The zero value shows every line but the
// sandbox's from the usual tail, the plugin's default.
type LogFilter struct {
	Source    LogClass
	Container string        // "" = every container but _sandbox
	Since     time.Duration // > 0: start with the lines of this last span instead of the tail
}

// ErrLifecycleContainer is why a container cannot be picked with the
// lifecycle source, in kubectl ate's words.
var ErrLifecycleContainer = errors.New("a container cannot be combined with source lifecycle: lifecycle events are not emitted by a container")

// Problem reports a combination that could never match, as kubectl ate's
// newLogLineFilter rejects it, or nil.
func (f LogFilter) Problem() error {
	if f.Source == LogLifecycle && f.Container != "" {
		return ErrLifecycleContainer
	}
	return nil
}

// Matches reports whether a line of the actor's own, from container ("" for
// a lifecycle event), is shown: kubectl ate's logLineFilter.matches.
func (f LogFilter) Matches(container string) bool {
	switch f.Source {
	case LogLifecycle:
		return container == ""
	case LogContainers:
		if container == "" {
			return false
		}
	}
	if f.Container == "" {
		return container != SandboxContainer
	}
	return container == f.Container
}
