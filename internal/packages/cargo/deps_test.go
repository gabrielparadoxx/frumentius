package cargo

import (
	"slices"
	"testing"
)

func TestParseLock(t *testing.T) {
	got := parseLock(`version = 3

[[package]]
name = "ripgrep"
version = "14.1.0"
dependencies = [
 "anyhow",
]

[[package]]
name = "anyhow"
version = "1.0.79"
source = "registry+https://github.com/rust-lang/crates.io-index"
checksum = "abc"
`)
	if want := []Module{{"anyhow", "1.0.79"}}; !slices.Equal(got, want) {
		t.Errorf("parseLock = %v, want %v", got, want)
	}
}
