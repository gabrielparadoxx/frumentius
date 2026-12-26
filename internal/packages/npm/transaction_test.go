package npm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// npm refuses to replace a command it didn't install itself, such as one
// pipx put in ~/.local/bin; the review has to say so before anything runs.
func TestResolveExistingCommand(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"cowsay", "prettier"} {
		if err := os.WriteFile(filepath.Join(dir, "bin", f), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stateMu.Lock()
	installed = map[string]installedPkg{"prettier": {version: "3.0.0", bins: []string{"prettier"}}}
	prefix, stateReady = dir, true
	stateMu.Unlock()
	t.Cleanup(Refresh)

	_, err := Resolve(Request{Install: []Package{{Name: "cowsay", Version: "1.6.0", Bins: []string{"cowsay", "cowthink"}}}})
	if err == nil || !strings.Contains(err.Error(), "bin/cowsay already exists") || strings.Contains(err.Error(), "cowthink") {
		t.Errorf("another manager's cowsay: %v", err)
	}
	// its own command is replaced, and a free name is fine
	if _, err := Resolve(Request{
		Update:  []Package{{Name: "prettier", Version: "3.1.0", InstalledVersion: "3.0.0", Bins: []string{"prettier"}}},
		Install: []Package{{Name: "serve", Version: "14.0.0", Bins: []string{"serve"}}},
	}); err != nil {
		t.Errorf("own and new commands: %v", err)
	}
}
