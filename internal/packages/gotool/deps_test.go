package gotool

import (
	"slices"
	"testing"
)

func TestParseRequires(t *testing.T) {
	got := parseRequires("module x\n\ngo 1.23\n\nrequire one.org/a v1.0.0\n\nrequire (\n\ttwo.org/b v2.0.0 // indirect\n)\n\nexclude (\n\tbad.org/c v3.0.0\n)\n")
	want := []Module{{Path: "one.org/a", Version: "v1.0.0"}, {Path: "two.org/b", Version: "v2.0.0"}}
	if !slices.Equal(got, want) {
		t.Errorf("parseRequires = %v, want %v", got, want)
	}
}
