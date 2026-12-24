package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/pipx"
)

// The commands install the versions the safety check looked at.
func TestCommandsPinned(t *testing.T) {
	for _, c := range []struct {
		got  [][]string
		want string
	}{
		{cargo.Request{Install: []cargo.Crate{{Name: "a", Version: "1.0.0"}}, Update: []cargo.Crate{{Name: "b", Version: "2.0.0"}}}.Commands(),
			"[[cargo install --locked a@1.0.0 b@2.0.0]]"},
		{gotool.Request{Install: []gotool.Program{{Path: "one.org/a", Version: "v1.0.0"}}, Update: []gotool.Program{{Path: "two.org/b", Version: "v2.0.0"}}}.Commands(),
			"[[go install one.org/a@v1.0.0] [go install two.org/b@v2.0.0]]"},
		{pipx.Request{Install: []pipx.Package{{Name: "a", Version: "1.0"}}, Update: []pipx.Package{{Name: "b", Env: "b-old", Version: "2.0"}}}.Commands(),
			"[[pipx install a==1.0] [pipx upgrade b-old==2.0]]"},
	} {
		if got := fmt.Sprint(c.got); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}

func TestUpToDateNeedsEveryRepository(t *testing.T) {
	show := func(notes ...string) string {
		m := initialModel()
		m.width, m.height = 100, 20
		m.rv = review{req: plan{dnf: dnf.Request{All: true}}, tx: dnf.Transaction{NothingToDo: true, Notes: notes}}
		return ansi.Strip(strings.Join(m.reviewLines(98), "\n"))
	}
	if s := show(); !strings.Contains(s, "✓ the system is up to date") {
		t.Error(s)
	}
	if s := show("dnf warns: Usable URL not found"); strings.Contains(s, "up to date") || !strings.Contains(s, "not every repository") {
		t.Error(s)
	}
}
