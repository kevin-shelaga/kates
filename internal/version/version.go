// Package version holds build-time version information.
package version

// Version is set at build time with -ldflags -X.
var Version = "dev"

// Substrate is the Agent Substrate release kates is built against.
const Substrate = "v1.0.0"

// String returns the human-readable version line.
func String() string {
	return "kates " + Version + " (substrate " + Substrate + ")"
}
