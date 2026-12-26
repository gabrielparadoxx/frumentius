package main

import (
	"strings"
	"testing"
)

func TestFlags(t *testing.T) {
	version = "v1.2.3"
	defer func() { version = "" }()
	for _, c := range []struct {
		args     string
		code     int
		out, err string
	}{
		{"--version", 0, "frumentius v1.2.3\n", ""},
		{"-v", 0, "frumentius v1.2.3\n", ""},
		{"--help", 0, "usage: frumentius", ""},
		{"htop", 2, "", `got ["htop"]`},
		{"--version htop", 2, "", "takes no arguments"},
	} {
		var out, errOut strings.Builder
		if code := flags(strings.Fields(c.args), &out, &errOut); code != c.code ||
			!strings.Contains(out.String(), c.out) || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("%s: exit %d, printed %q and %q", c.args, code, out.String(), errOut.String())
		}
	}
}
