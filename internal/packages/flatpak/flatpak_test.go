package flatpak

import "testing"

// polkit must have no terminal to ask for a password on.
func TestAwayFromTerminal(t *testing.T) {
	if a := command("search", "x").SysProcAttr; a == nil || !a.Setsid {
		t.Error("flatpak runs on the terminal of the screen")
	}
}
