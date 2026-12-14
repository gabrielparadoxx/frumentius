package uv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Module is a Python package at one version: something a tool brings along.
type Module struct{ Name, Version string }

// Deps lists what is installed next to a uv tool in its environment.
func Deps(p Package) []Module {
	state()
	stateMu.Lock()
	dir := toolDir
	stateMu.Unlock()
	if dir == "" {
		return nil
	}
	return VenvModules(filepath.Join(dir, p.Key()), p.Name)
}

// VenvModules lists the packages in a virtual environment, except the
// tool it was made for. Each has a <name>-<version>.dist-info folder.
func VenvModules(venv, except string) []Module {
	dirs, _ := filepath.Glob(filepath.Join(venv, "lib*", "python*", "site-packages", "*.dist-info"))
	var out []Module
	seen := map[Module]bool{} // lib64 is often a link to lib
	for _, d := range dirs {
		base := strings.TrimSuffix(filepath.Base(d), ".dist-info")
		i := strings.LastIndexByte(base, '-')
		if i <= 0 {
			continue
		}
		m := Module{normalize(base[:i]), base[i+1:]}
		if m.Name == normalize(except) || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// Plan works out what installing a project at that version would bring
// along, without installing anything. Only wheels are looked at: building
// a source package to learn its dependencies would run its code, the very
// thing to avoid before it has been checked.
func Plan(name, version string) ([]Module, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	tmp, err := os.MkdirTemp("", "frumentius-") // away from any project's settings
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	spec := name + "==" + version

	if Available() {
		cmd := exec.CommandContext(ctx, "uv", "pip", "compile", "-", "-q", "--no-header", "--no-annotate", "--only-binary", ":all:")
		cmd.Dir, cmd.Stdin = tmp, strings.NewReader(spec)
		out, err := cmd.Output()
		if err != nil {
			return nil, errors.New("uv could not resolve " + spec)
		}
		return parseRequirements(out, name), nil
	}

	// pipx without uv
	cmd := exec.CommandContext(ctx, "python3", "-m", "pip", "install", "--dry-run", "--ignore-installed", "-q",
		"--only-binary", ":all:", "--report", "-", spec)
	cmd.Dir = tmp
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New("pip could not resolve " + spec)
	}
	var r struct {
		Install []struct {
			Metadata struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"metadata"`
		} `json:"install"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	var mods []Module
	for _, in := range r.Install {
		if n := normalize(in.Metadata.Name); n != normalize(name) {
			mods = append(mods, Module{n, in.Metadata.Version})
		}
	}
	return mods, nil
}

// parseRequirements reads "name==version" lines, some followed by a
// marker ("; sys_platform == …").
func parseRequirements(b []byte, except string) []Module {
	var out []Module
	for _, l := range bytes.Split(b, []byte("\n")) {
		l, _, _ := strings.Cut(string(l), ";")
		n, v, ok := strings.Cut(strings.TrimSpace(l), "==")
		if !ok || strings.HasPrefix(n, "#") {
			continue
		}
		n, _, _ = strings.Cut(n, "[") // extras
		if n = normalize(n); n != normalize(except) {
			out = append(out, Module{n, strings.TrimSpace(v)})
		}
	}
	return out
}
