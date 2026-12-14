package gotool

import "strings"

// RequiredDeps lists the modules a module's go.mod asks for, what
// `go install` would build with. It holds more than what ends up in the
// program: tests' modules too.
func RequiredDeps(module, version string) ([]Module, error) {
	b, err := get("https://proxy.golang.org/" + escapePath(module) + "/@v/" + escapePath(version) + ".mod")
	if err != nil {
		return nil, err
	}
	return parseRequires(string(b)), nil
}

func parseRequires(mod string) []Module {
	var out []Module
	in := false
	for _, l := range strings.Split(mod, "\n") {
		l, _, _ = strings.Cut(l, "//")
		f := strings.Fields(l)
		switch {
		case len(f) == 0:
		case f[0] == ")":
			in = false
		case len(f) == 2 && f[1] == "(":
			in = f[0] == "require"
		case in && len(f) >= 2:
			out = append(out, Module{Path: f[0], Version: f[1]})
		case f[0] == "require" && len(f) >= 3:
			out = append(out, Module{Path: f[1], Version: f[2]})
		}
	}
	return out
}
