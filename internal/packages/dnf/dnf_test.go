package dnf

import "testing"

func TestSupported(t *testing.T) {
	for out, want := range map[string]bool{
		"dnf5 version 5.4.10.0\ndnf5 plugin API version 2.0\n": true,
		"4.25.0\n  Installed: dnf-0:4.25.0-1.el9.noarch\n":     false,
		"4.14.0\n": false,
		"":         false,
	} {
		if Supported(out) != want {
			t.Errorf("%q: want %v", out, want)
		}
	}
}
