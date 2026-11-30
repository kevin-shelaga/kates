package substrate

import (
	"fmt"
	"strings"
)

// maxNameLen is the longest a DNS-1123 label may be.
const maxNameLen = 63

// ValidName reports whether name is a valid Substrate resource name: a
// lowercase RFC 1123 label, as kubectl ate and the server require.
func ValidName(name string) bool {
	if name == "" || len(name) > maxNameLen {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alnum && (c != '-' || i == 0 || i == len(name)-1) {
			return false
		}
	}
	return true
}

// NameProblem is why name cannot name a resource, or "" when it can. what
// names the field, as in "actor name".
func NameProblem(what, name string) string {
	switch {
	case name == "":
		return what + " is required"
	case !ValidName(name):
		return fmt.Sprintf("invalid %s %q: use a-z, 0-9 and '-', start and end with a letter or digit, at most %d characters", what, name, maxNameLen)
	}
	return ""
}

// ParseRef reads a reference to an atespace-scoped resource, either
// <atespace>/<name> or <name>, which is in defaultAtespace, as kubectl ate's
// --template and --tag flags do, with its wording.
func ParseRef(value, defaultAtespace string) (Ref, error) {
	atespace, name, ok := strings.Cut(value, "/")
	if !ok {
		atespace, name = defaultAtespace, value
	}
	if !ValidName(atespace) || !ValidName(name) {
		return Ref{}, fmt.Errorf("malformed reference %q (expected <name> or <atespace>/<name>)", value)
	}
	return Ref{Atespace: atespace, Name: name}, nil
}
