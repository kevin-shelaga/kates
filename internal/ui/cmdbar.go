package ui

import (
	"errors"
	"strings"
)

// argKind is what a command takes after its name.
type argKind int

const (
	argNone  argKind = iota
	argScope         // an optional atespace, "all" or "-" for every atespace, as k9s's :pods <namespace>
)

// command is one command of the bar: its canonical name, every other
// spelling of it, and its argument.
type command struct {
	name    string
	aliases []string
	arg     argKind
}

// commands are the command bar's commands, in the order the inline
// suggestion prefers them.
var commands = []command{
	{name: "pulse", aliases: []string{"pulses", "pu", "home"}},
	{name: "actors", aliases: []string{"actor", "a", "ac"}, arg: argScope},
	{name: "atespaces", aliases: []string{"atespace", "as", "s", "ns"}},
	{name: "workers", aliases: []string{"worker", "w", "wk", "ws"}},
	{name: "pools", aliases: []string{"pool", "workerpools", "workerpool", "wp", "po"}},
	{name: "templates", aliases: []string{"template", "t", "tpl"}, arg: argScope},
	{name: "tags", aliases: []string{"tag", "tg", "g"}, arg: argScope},
	{name: "access", aliases: []string{"accesspolicy", "access-policy", "accesspolicies"}},
	{name: "portforwards", aliases: []string{"pf", "portforward", "port-forwards", "port-forward"}},
	{name: "floor"},
	{name: "q", aliases: []string{"quit", "q!"}},
}

// scopeWord is the spelling that, with an atespace, sets the scope:
// ":atespace <name>". Alone it is the atespaces table.
const scopeWord = "atespace"

// allScopes are the arguments that clear the scope.
var allScopes = map[string]bool{"all": true, "-": true}

// commandLine is a parsed command bar line.
type commandLine struct {
	cmd    string // canonical name, or "atespace" for ":atespace <name>"
	arg    string // the atespace; "" for every atespace
	hasArg bool   // an atespace argument was given
}

// lookup resolves a command word, case-insensitively: a name or alias, or
// else a prefix, which runs the command the inline suggestion offers for it:
// the first, in the order of commands, with a spelling it starts.
func lookup(word string) (command, bool) {
	word = strings.ToLower(word)
	var match *command
	for i, c := range commands {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if n == word {
				return c, true
			}
			if match == nil && strings.HasPrefix(n, word) {
				match = &commands[i]
			}
		}
	}
	if match == nil {
		return command{}, false
	}
	return *match, true
}

// parseCommand parses a command bar line.
func parseCommand(s string) (commandLine, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return commandLine{}, errors.New("unknown command: ")
	}
	word, args := strings.ToLower(fields[0]), fields[1:]
	c, ok := lookup(word)
	if !ok {
		msg := "unknown command: " + strings.TrimSpace(s)
		if near := closestCommand(word); near != "" {
			msg += " (did you mean " + near + "?)"
		}
		return commandLine{}, errors.New(msg)
	}
	arg := c.arg
	name := c.name
	if word == scopeWord {
		arg, name = argScope, scopeWord
	}
	switch {
	case len(args) == 0:
		return commandLine{cmd: c.name}, nil
	case arg == argNone:
		return commandLine{}, errors.New(name + " takes no atespace")
	case len(args) > 1:
		return commandLine{}, errors.New(name + " takes one atespace")
	}
	a := args[0]
	if allScopes[strings.ToLower(a)] {
		a = ""
	}
	return commandLine{cmd: name, arg: a, hasArg: true}, nil
}

// closestCommand is the name or alias nearest to word, within two edits,
// or "" when none is that close.
func closestCommand(word string) string {
	best, bestD := "", 3
	for _, c := range commands {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if len(n) < 3 {
				continue // too short to be a useful guess
			}
			if d := editDistance(word, n); d < bestD {
				best, bestD = n, d
			}
		}
	}
	return best
}

// editDistance is the optimal string alignment distance between a and b:
// insertions, deletions, substitutions and swaps of neighbours.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// completion is the line text completes to, or "" when there is nothing to
// add: the first command whose name or alias starts with the typed word, or,
// after a command that takes an atespace, the first atespace (or "all")
// that starts with the typed argument. Command words match without regard
// to case; atespace names exactly.
func completion(text string, atespaces []string) string {
	if text == "" {
		return ""
	}
	sp := strings.IndexByte(text, ' ')
	if sp < 0 {
		word := strings.ToLower(text)
		if len(word) != len(text) {
			return "" // lowercasing changed its length: no ASCII command matches
		}
		for _, c := range commands {
			for _, n := range append([]string{c.name}, c.aliases...) {
				if strings.HasPrefix(n, word) {
					if n == word {
						return ""
					}
					return n
				}
			}
		}
		return ""
	}
	word := strings.ToLower(text[:sp])
	c, ok := lookup(word)
	if !ok || (c.arg != argScope && word != scopeWord) {
		return ""
	}
	rest := strings.TrimLeft(text[sp:], " ")
	if rest == "" || strings.Contains(rest, " ") {
		return ""
	}
	cands := append([]string(nil), atespaces...)
	if word != scopeWord {
		cands = append(cands, "all")
	}
	for _, n := range cands {
		if strings.HasPrefix(n, rest) && n != rest {
			return text[:len(text)-len(rest)] + n
		}
	}
	return ""
}

// suggestion is what completion adds after text, or "".
func suggestion(text string, atespaces []string) string {
	full := completion(text, atespaces)
	if len(full) <= len(text) {
		return ""
	}
	return full[len(text):]
}

type inputKind int

const (
	inputCommand inputKind = iota // the ":" command bar
	inputFilter                   // the "/" filter
)

// inputModel is an open command bar or filter input. It captures every key
// but ctrl+c.
type inputModel struct {
	kind  inputKind
	text  string
	hist  int    // command bar: the history entry shown; len(history) = the draft
	draft string // command bar: what was typed before walking the history
}

// deleteWord removes the last word of s and the spaces after it, as ctrl+w.
func deleteWord(s string) string {
	s = strings.TrimRight(s, " ")
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		return s[:i+1]
	}
	return ""
}

// Render draws the input line, cut to width: the prompt, the typed text,
// the cursor and, dimmed after it, the suggestion.
func (in inputModel) Render(t Theme, width int, suggest string) string {
	prefix := ":"
	if in.kind == inputFilter {
		prefix = "/"
	}
	line := Clean(prefix+in.text) + "▏"
	if s := Clean(suggest); s != "" {
		line += t.dim.Render(s)
	}
	return fit(line, width)
}
