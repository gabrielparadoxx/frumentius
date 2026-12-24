package uv

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseReceipt(t *testing.T) {
	for in, want := range map[string][2]bool{
		`requirements = [{ name = "a-b" }]`:                                                        {false, false},
		`requirements = [{ name = "a_b", specifier = "==1.0" }]`:                                   {true, false},
		`requirements = [{ name = "a-b", specifier = ">=1.0" }]`:                                   {false, false},
		`requirements = [{ name = "a-b", extras = ["x"], specifier = "==1.0" }]`:                   {true, true},
		"requirements = [\n    { name = \"a-b\" },\n    { name = \"c\", specifier = \"==2\" },\n]": {false, true},
	} {
		p, e := parseReceipt("[tool]\n"+in+"\nentrypoints = [\n    { name = \"x\", from = \"a-b\" },\n]\n", "a-b")
		if p != want[0] || e != want[1] {
			t.Errorf("%s: pinned %v, extras %v", in, p, e)
		}
	}
}

// What is installed is the version that was reviewed, and a tool uv holds at
// a version still gets its updates.
func TestCommandsPinned(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "held", "uv-receipt.toml"),
		[]byte("[tool]\nrequirements = [{ name = \"held\", specifier = \"==1.0\" }]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateMu.Lock()
	stateReady, toolDir = true, dir
	stateMu.Unlock()
	t.Cleanup(func() { toolDir = ""; Refresh() })

	got := fmt.Sprint(Request{Install: []Package{{Name: "new", Version: "3.0"}},
		Update: []Package{{Name: "held", Version: "2.0"}, {Name: "free", Version: "2.1"}}}.Commands())
	want := "[[uv tool install --no-managed-python new==3.0] [uv tool install --no-managed-python held==2.0] [uv tool upgrade free==2.1]]"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestPythonFits(t *testing.T) {
	for _, c := range []struct {
		requires, have string
		want           bool
	}{
		{">=3.9", "3.15.2", true}, {">=3.16", "3.15.2", false},
		{">=3.9,<3.13", "3.15.2", false}, {">=3.9, <3.13", "3.12.9", true}, {"<4", "3.15.2", true}, {"<3.15", "3.15.0", false},
		{"~=3.9", "3.15.2", true}, {"~=3.9.1", "3.15.2", false}, {"~=3.9", "3.8.1", false},
		{"==3.12.*", "3.12.4", true}, {"==3.12.*", "3.15.2", false}, {"!=3.15.*,>=3.8", "3.15.2", false}, {"!=3.0.*,>=2.7", "3.15.2", true},
		{"", "3.15.2", true}, {">=3.9", "", true}, {"nonsense", "3.15.2", true}, {">=3.15", "3.15.0rc1", true},
	} {
		if got := pythonFits(c.requires, c.have); got != c.want {
			t.Errorf("%q on %s: %v", c.requires, c.have, got)
		}
	}
}

// An installed tool is judged by the Python it has, a new or a broken one by
// the Python it would get.
func TestResolvePython(t *testing.T) {
	envs := t.TempDir()
	if err := os.Mkdir(filepath.Join(envs, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(envs, "a", "pyvenv.cfg"), []byte("home = /usr/bin\nversion_info = 3.11.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Package{Name: "a", Version: "2.0", Python: "<3.12"}
	broken := p
	broken.Broken = true
	for _, c := range []struct {
		r  Request
		ok bool
	}{{Request{Update: []Package{p}}, true}, {Request{Install: []Package{p}}, false}, {Request{Update: []Package{broken}}, false}} {
		_, err := ResolveWith(c.r, nil, t.TempDir(), "uv tool", envs, func() string { return "3.15.2" }, "")
		if (err == nil) != c.ok || err != nil && !strings.Contains(err.Error(), "a 2.0 needs Python <3.12, but would run on 3.15.2") {
			t.Errorf("%+v: %v", c.r, err)
		}
	}
}

// uv does not list a tool whose Python is gone; it is found anyway.
func TestAddBroken(t *testing.T) {
	dir := t.TempDir()
	for name, py := range map[string]string{"gone": "/nowhere/python3", "fine": "/bin/sh"} {
		if err := os.MkdirAll(filepath.Join(dir, name, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, name, "lib", "python3.14", "site-packages", name+"-1.2.dist-info"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(py, filepath.Join(dir, name, "bin", "python")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "uv-receipt.toml"),
			[]byte("[tool]\nrequirements = [{ name = \"gone\" }]\nentrypoints = [\n    { name = \"g\", from = \"gone\" },\n]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tools := map[string]Tool{}
	addBroken(dir, tools)
	g := tools["gone"]
	if len(tools) != 1 || !g.Broken || g.Version != "1.2" || !slices.Equal(g.Bins, []string{"g"}) {
		t.Fatalf("%+v", tools)
	}
	p := Package{Name: "gone", Version: "1.2"}
	p.setInstalled(g)
	if got := fmt.Sprint(Request{Update: []Package{p}}.Commands()); p.Status != Upgradable || got != "[[uv tool install --no-managed-python gone==1.2]]" {
		t.Errorf("status %v, repaired with %s", p.Status, got)
	}
}
