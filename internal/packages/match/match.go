// Package match is the text matching every source uses when searching
// descriptions (alt+s), so dnf, flatpak and cargo agree on what a match is.
package match

import "strings"

// Name reports whether query can be (the start of) a name in dnf or
// flatpak. A link and an option are not: dnf would try to download the one,
// and both fail on the other.
func Name(query string) bool {
	return !strings.HasPrefix(query, "-") && !strings.Contains(query, "://")
}

// Words reports whether every word of query appears somewhere in fields
// (a name, a summary…), ignoring case: "dns server" matches bind,
// whose summary is "The Berkeley Internet Name Domain (BIND) DNS (Domain
// Name System) server".
func Words(query string, fields ...string) bool {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return false
	}
	text := strings.ToLower(strings.Join(fields, " "))
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}
