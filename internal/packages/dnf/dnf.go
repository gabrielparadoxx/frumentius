// Package dnf provides the dnf package manager functionalites
package dnf

import (
	"os/exec"
	"regexp"
	"strconv"
	"sync"
)

var (
	availMu   sync.Mutex
	available bool
)

// Available reports whether dnf is on this system and is one frumentius can
// work with (see Supported); without it the searches and lists here quietly
// return nothing.
func Available() bool {
	availMu.Lock()
	defer availMu.Unlock()
	if !available { // asked again until it is there: it may get installed
		out, err := exec.Command("dnf", "--version").Output()
		available = err == nil && Supported(string(out))
	}
	return available
}

var majorRe = regexp.MustCompile(`(\d+)\.\d+`)

// Supported reports whether what `dnf --version` printed is from dnf5 or
// later. dnf 4 has the same name but other options and other output: its
// answers would be read wrong.
func Supported(version string) bool {
	m := majorRe.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	return major >= 5
}
