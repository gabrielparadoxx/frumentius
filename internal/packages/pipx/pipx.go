// Package pipx installs the same PyPI programs as package uv, with pipx:
// every tool gets its own virtual environment too, but on the system's
// Python. Searching PyPI and everything known about a project is package
// uv's work; only what is installed, and the commands, are pipx's own.
package pipx

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"frumentius/internal/packages/uv"
)

type (
	Package     = uv.Package
	Transaction = uv.Transaction
	Op          = uv.Op
)

// Available reports whether pipx exists at all; without it every function
// here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("pipx")
	return err == nil
}

// Search returns the PyPI projects matching query that install commands,
// plus installed tools matching it that the search didn't bring up.
func Search(query string, descriptions bool) ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	return uv.SearchWith(query, descriptions, state)
}

// ListInstalled lists every tool installed with pipx, with updates.
func ListInstalled() ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	return uv.ListWith(state()), nil
}

// Deps lists what is installed next to a tool in its environment.
func Deps(p Package) []uv.Module {
	state()
	stateMu.Lock()
	dir := venvs
	stateMu.Unlock()
	if dir == "" {
		return nil
	}
	return uv.VenvModules(filepath.Join(dir, p.Key()), p.Name)
}

/* ---------- transaction ---------- */

// Request is what to do with pipx tools.
type Request struct {
	Install, Update, Remove []Package
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Commands returns the commands that carry out r, one tool at a time:
// pipx uninstall takes only one, and older versions of upgrade too.
// Installs and updates are pinned to the version shown, and checked, in the
// review; pipx does not hold on to the pin at the next upgrade.
func (r Request) Commands() [][]string {
	var cmds [][]string
	for _, p := range r.Install {
		cmds = append(cmds, []string{"pipx", "install", p.Spec(p.Name)})
	}
	for _, p := range r.Update {
		if p.Broken { // upgrade can't repair it
			cmd := []string{"pipx", "install", "--force"}
			if p.Suffix != "" {
				cmd = append(cmd, "--suffix="+p.Suffix)
			}
			cmds = append(cmds, append(cmd, p.Spec(p.Name)))
			continue
		}
		cmds = append(cmds, []string{"pipx", "upgrade", p.Spec(p.Key())})
	}
	for _, p := range r.Remove {
		cmds = append(cmds, []string{"pipx", "uninstall", p.Key()})
	}
	return cmds
}

// Resolve lays out the plan for r and checks it for clashes.
func Resolve(r Request) (Transaction, error) {
	inst, bin := state(), BinDir()
	stateMu.Lock()
	dir := venvs
	stateMu.Unlock()
	tx, err := uv.ResolveWith(uv.Request(r), inst, bin, "pipx", dir,
		func() string { return uv.PythonVersion(environment("PIPX_DEFAULT_PYTHON")) },
		"each tool gets its own environment on the system's Python: if a Fedora upgrade brings a new Python, install the tool again")
	for _, p := range r.Update {
		if p.Broken && len(readMetadata(filepath.Join(dir, p.Key())).Injected) > 0 {
			tx.Notes = append(tx.Notes, p.Name+" is installed again: the packages injected into it are dropped")
		}
	}
	return tx, err
}

/* ---------- what is installed (cached) ---------- */

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]uv.Tool // by environment name
	venvs      string             // where the environments are
	binDir     string
)

// Refresh forgets what is installed; call it after a transaction so the
// next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

func environment(name string) string {
	out, err := exec.Command("pipx", "environment", "--value", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func state() map[string]uv.Tool {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed
	}
	venvs, binDir = environment("PIPX_LOCAL_VENVS"), environment("PIPX_BIN_DIR")
	// list exits non-zero when some environment is broken but still
	// prints the others, so the output counts either way
	out, _ := exec.Command("pipx", "list", "--json").Output()
	installed = parseList(out)
	addBroken(venvs, installed)
	stateReady = true
	return installed
}

// parseList reads `pipx list --json`. A tool installed with --suffix has
// an environment, and commands, named differently from its project.
func parseList(out []byte) map[string]uv.Tool {
	var l struct {
		Venvs map[string]struct {
			Metadata metadata `json:"metadata"`
		} `json:"venvs"`
	}
	tools := map[string]uv.Tool{}
	if json.Unmarshal(out, &l) != nil {
		return tools
	}
	for env, v := range l.Venvs {
		if v.Metadata.Main.Package != "" {
			tools[env] = v.Metadata.tool(env)
		}
	}
	return tools
}

// metadata is what pipx keeps about a tool.
type metadata struct {
	Main struct {
		Package string   `json:"package"`
		Version string   `json:"package_version"`
		Apps    []string `json:"apps"`
		Suffix  string   `json:"suffix"`
	} `json:"main_package"`
	Injected map[string]json.RawMessage `json:"injected_packages"`
}

func (md metadata) tool(env string) uv.Tool {
	m := md.Main
	t := uv.Tool{Name: m.Package, Version: m.Version, Suffix: m.Suffix}
	for _, a := range m.Apps {
		t.Bins = append(t.Bins, a+m.Suffix)
	}
	if env != (uv.Package{Name: m.Package}).Key() {
		t.Env = env
	}
	return t
}

func readMetadata(venv string) (md metadata) {
	b, _ := os.ReadFile(filepath.Join(venv, "pipx_metadata.json"))
	_ = json.Unmarshal(b, &md)
	return md
}

// addBroken adds the tools pipx leaves out of its list because their Python
// is gone.
func addBroken(dir string, tools map[string]uv.Tool) {
	if dir == "" {
		return
	}
	envs, _ := os.ReadDir(dir)
	for _, e := range envs {
		venv := filepath.Join(dir, e.Name())
		if !e.IsDir() || !uv.BrokenEnv(venv) {
			continue
		}
		if md := readMetadata(venv); md.Main.Package != "" {
			t := md.tool(e.Name())
			t.Broken = true
			tools[e.Name()] = t
		}
	}
}

// BinDir is where pipx puts tools' commands, usually ~/.local/bin.
func BinDir() string {
	state()
	stateMu.Lock()
	defer stateMu.Unlock()
	if binDir != "" {
		return binDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}
