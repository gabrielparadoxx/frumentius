package pipx

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"frumentius/internal/packages/uv"
)

func TestParseList(t *testing.T) {
	got := parseList([]byte(`{"venvs":{
		"httpie":{"metadata":{"main_package":{"package":"httpie","package_version":"3.2.2","apps":["http","https"],"suffix":""}}},
		"pycowsay-old":{"metadata":{"main_package":{"package":"pycowsay","package_version":"0.0.0.2","apps":["pycowsay"],"suffix":"_old"}}}}}`))
	if h := got["httpie"]; h.Name != "httpie" || h.Version != "3.2.2" || h.Env != "" || !slices.Equal(h.Bins, []string{"http", "https"}) {
		t.Errorf("httpie = %+v", h)
	}
	if c := got["pycowsay-old"]; c.Name != "pycowsay" || c.Env != "pycowsay-old" || !slices.Equal(c.Bins, []string{"pycowsay_old"}) {
		t.Errorf("pycowsay-old = %+v", c)
	}
	r := Request{Remove: []Package{{Name: "pycowsay", Env: "pycowsay-old"}}}
	if cmd := r.Commands()[0]; !slices.Equal(cmd, []string{"pipx", "uninstall", "pycowsay-old"}) {
		t.Errorf("uninstall = %v", cmd)
	}
}

func TestBroken(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "x-old", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nowhere/python3", filepath.Join(dir, "x-old", "bin", "python")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x-old", "pipx_metadata.json"),
		[]byte(`{"main_package":{"package":"x","package_version":"1.0","apps":["x"],"suffix":"_old"},"injected_packages":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := map[string]uv.Tool{}
	addBroken(dir, tools)
	b := tools["x-old"]
	if !b.Broken || b.Env != "x-old" || !slices.Equal(b.Bins, []string{"x_old"}) {
		t.Fatalf("%+v", tools)
	}
	r := Request{Update: []Package{{Name: "x", Version: "1.1", Env: b.Env, Suffix: b.Suffix, Broken: true}}}
	if got := fmt.Sprint(r.Commands()); got != "[[pipx install --force --suffix=_old x==1.1]]" {
		t.Error(got)
	}
}
