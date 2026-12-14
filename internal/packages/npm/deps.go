package npm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Module is an npm package at one version: something a package brings along.
type Module struct{ Name, Version string }

// Deps lists every package installed below a global package.
func Deps(name string) []Module {
	state()
	stateMu.Lock()
	root := globalRoot
	stateMu.Unlock()
	if root == "" {
		return nil
	}
	seen := map[Module]bool{}
	walkModules(filepath.Join(root, name, "node_modules"), seen)
	out := make([]Module, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	return out
}

// walkModules collects the packages in a node_modules folder and in the
// ones nested inside them. Scoped packages sit one folder deeper
// (@scope/name); links (npm link) are somebody's own checkout.
func walkModules(dir string, seen map[Module]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if strings.HasPrefix(e.Name(), "@") {
			walkModules(p, seen)
			continue
		}
		var m struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if b, err := os.ReadFile(filepath.Join(p, "package.json")); err == nil &&
			json.Unmarshal(b, &m) == nil && m.Name != "" && m.Version != "" {
			seen[Module{m.Name, m.Version}] = true
		}
		walkModules(filepath.Join(p, "node_modules"), seen)
	}
}

// Plan works out what installing a package at that version would bring
// along: npm writes a lock file in an empty folder, downloading no
// package and running no install script.
func Plan(name, version string) ([]Module, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	tmp, err := os.MkdirTemp("", "frumentius-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, "package.json"), []byte(`{"private":true}`), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "npm", "install", "--package-lock-only", "--ignore-scripts",
		"--no-audit", "--no-fund", "--global=false", name+"@"+version)
	cmd.Dir = tmp
	if err := cmd.Run(); err != nil {
		return nil, errors.New("npm could not resolve " + name + "@" + version)
	}
	b, err := os.ReadFile(filepath.Join(tmp, "package-lock.json"))
	if err != nil {
		return nil, err
	}
	return parseLock(b, name)
}

func parseLock(b []byte, except string) ([]Module, error) {
	var l struct {
		Packages map[string]struct {
			Name    string `json:"name"` // only when the folder is called something else
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	var out []Module
	seen := map[Module]bool{}
	for path, p := range l.Packages {
		i := strings.LastIndex(path, "node_modules/")
		if i < 0 || p.Version == "" || path == "node_modules/"+except {
			continue
		}
		m := Module{path[i+len("node_modules/"):], p.Version}
		if p.Name != "" {
			m.Name = p.Name
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out, nil
}
