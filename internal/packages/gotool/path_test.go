package gotool

import "testing"

func TestIsPath(t *testing.T) {
	for q, want := range map[string]bool{
		"github.com/charmbracelet/glow":                   true,
		"https://github.com/charmbracelet/glow/":          true,
		"go install github.com/charmbracelet/glow@latest": true,
		"rsc.io/2fa":                 true,
		"golang.org/x/example/hello": true,
		"github.com/charmbracelet":   false, // still being typed
		"golang.org/x":               false,
		"glow":                       false,
		"@angular/cli":               false,
		"node.js":                    false,
		"example.com/../x":           false,
		"example.com/x?tab=y":        false,
		"example.com/two words":      false,
	} {
		if isPath(CleanPath(q)) != want {
			t.Errorf("%q: want %v", q, want)
		}
	}
}

const pageVars = `<div class="js-playgroundVars" data-modulepath="one.org/x" data-version="v1.2.0" hidden></div>`

func TestParsePackagePage(t *testing.T) {
	got := parsePackagePage("one.org/x/cmd/a", `<h1 class="UnitHeader-titleHeading" data-test-id="UnitHeader-title">a</h1>

      <span class="go-Chip go-Chip--inverted">command</span>
  <span class="go-Main-headerDetailItem" data-test-id="UnitHeader-commitTime">
    Published: Nov 30, 2026
  </span>
    License: <a href="/x?tab=licenses" data-test-id="UnitHeader-license"
        data-gtmc="header link">MIT</a>`+pageVars)
	want := Program{Name: "a", Path: "one.org/x/cmd/a", Module: "one.org/x", Version: "v1.2.0", Published: "Nov 30, 2026", License: "MIT"}
	if len(got) != 1 || got[0].Name != want.Name || got[0].Path != want.Path || got[0].Module != want.Module ||
		got[0].Version != want.Version || got[0].Published != want.Published || got[0].License != want.License {
		t.Errorf("got %+v", got)
	}

	row := func(href string) string {
		return `<a href="` + href + `">n</a> <span class="go-Chip go-Chip--inverted">command</span> </span>`
	}
	got = parsePackagePage("one.org/x", row("/one.org/x@v1.2.0/cmd/a")+row("/one.org/x@v1.2.0/examples/b")+
		row("/one.org/x/nested@v0.3.0/cmd/c")+pageVars)
	if len(got) != 1 || got[0].Path != "one.org/x/cmd/a" {
		t.Errorf("a module without a program of its own: %+v", got)
	}
}
