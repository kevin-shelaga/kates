package ui

import (
	"go/build"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestImportBoundaries keeps the network and the generated API out of the
// UI and the domain model: they reach a cluster only through the interfaces
// of internal/substrate.
func TestImportBoundaries(t *testing.T) {
	forbidden := []string{"google.golang.org/grpc", "k8s.io/client-go", "k8s.io/apimachinery", "k8s.io/api/", "go.ate.dev/substrate/api"}
	for _, dir := range []string{".", "../substrate"} {
		pkg, err := build.ImportDir(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range pkg.Imports {
			for _, f := range forbidden {
				if strings.HasPrefix(imp, f) {
					t.Errorf("%s imports %s", pkg.ImportPath, imp)
				}
			}
		}
	}
}

// TestOnlyAppTouchesTheTeaView keeps Bubble Tea's view type in app.go.
func TestOnlyAppTouchesTheTeaView(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "app.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "tea.View") || strings.Contains(string(b), "tea.NewView") {
			t.Errorf("%s uses Bubble Tea's view type", f)
		}
	}
}
