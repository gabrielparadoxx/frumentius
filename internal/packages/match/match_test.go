package match

import "testing"

func TestName(t *testing.T) {
	for q, want := range map[string]bool{"htop": true, "gtk+": true, "github.com/a/b": true, "https://github.com/a/b": false, "--foo": false} {
		if Name(q) != want {
			t.Errorf("%q: want %v", q, want)
		}
	}
}
