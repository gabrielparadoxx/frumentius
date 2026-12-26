package flatpak

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// polkit must have no terminal to ask for a password on.
func TestAwayFromTerminal(t *testing.T) {
	if a := command("search", "x").SysProcAttr; a == nil || !a.Setsid {
		t.Error("flatpak runs on the terminal of the screen")
	}
}

// One remote that can't be read must not hide the updates of the others.
func TestUpdatesByRemote(t *testing.T) {
	out := updatesByRemote(map[string][]string{"fedora": {"system"}, "flathub": {"system", "user"}},
		func(args ...string) (string, error) {
			switch strings.Join(slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "--columns") }), " ") {
			case "remote-ls --system --updates flathub":
				return "org.gnome.Clocks\tstable\n", nil
			case "remote-ls --user --updates flathub":
				return "org.gimp.GIMP\tstable\n", nil
			}
			return "", errors.New("not allowed for user")
		})
	var got []string
	for _, r := range rows(out) {
		got = append(got, strings.Join(r, "//"))
	}
	slices.Sort(got)
	if want := []string{"org.gimp.GIMP//stable", "org.gnome.Clocks//stable"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestHasCatalogue(t *testing.T) {
	system, user := t.TempDir(), t.TempDir()
	if hasCatalogue(system, user) {
		t.Error("found one in empty folders")
	}
	if err := os.MkdirAll(filepath.Join(user, "appstream", "flathub", "x86_64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !hasCatalogue(system, user) {
		t.Error("missed the user's")
	}
}
