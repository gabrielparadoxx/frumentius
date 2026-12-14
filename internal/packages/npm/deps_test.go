package npm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func sorted(m []Module) []Module {
	slices.SortFunc(m, func(a, b Module) int { return strings.Compare(a.Name+a.Version, b.Name+b.Version) })
	return m
}

func TestParseLock(t *testing.T) {
	got, err := parseLock([]byte(`{"packages":{"":{},"node_modules/cowsay":{"version":"1.6.0"},
		"node_modules/@a/b":{"version":"2.0.0"},"node_modules/@a/b/node_modules/c":{"version":"3.0.0"},
		"node_modules/alias":{"name":"real","version":"4.0.0"}}}`), "cowsay")
	want := []Module{{"@a/b", "2.0.0"}, {"c", "3.0.0"}, {"real", "4.0.0"}}
	if err != nil || !slices.Equal(sorted(got), want) {
		t.Errorf("parseLock = %v, %v, want %v", got, err, want)
	}
}

func TestWalkModules(t *testing.T) {
	root := t.TempDir()
	for dir, pkg := range map[string]string{
		"@a/b":                `{"name":"@a/b","version":"2.0.0"}`,
		"@a/b/node_modules/c": `{"name":"c","version":"3.0.0"}`,
		".bin":                `{"name":"no","version":"1.0.0"}`,
	} {
		d := filepath.Join(root, dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "package.json"), []byte(pkg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[Module]bool{}
	walkModules(root, seen)
	if len(seen) != 2 || !seen[Module{"@a/b", "2.0.0"}] || !seen[Module{"c", "3.0.0"}] {
		t.Errorf("walkModules found %v", seen)
	}
}
