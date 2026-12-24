package uv

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Which Python a tool runs on. uv refuses a tool that needs a newer one,
// but installs a tool that needs an older one without a word, so the review
// compares them itself.

// SystemPython is the version of the Python a new uv tool gets, "" when it
// can't be told.
func SystemPython() string {
	cmd := exec.Command("uv", "python", "find", "--system", "--no-managed-python", "--no-project")
	cmd.Dir = "/" // away from any project's .python-version
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return PythonVersion(strings.TrimSpace(string(out)))
}

// PythonVersion asks an interpreter for its version, e.g. "3.15.2".
func PythonVersion(python string) string {
	if python == "" {
		return ""
	}
	out, err := exec.Command(python, "-I", "-c", "import platform; print(platform.python_version())").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var venvVersionRe = regexp.MustCompile(`(?m)^version(?:_info)?\s*=\s*(\d+\.\d+\S*)`)

// venvPython is the version of the Python an environment was made with.
func venvPython(venv string) string {
	b, _ := os.ReadFile(filepath.Join(venv, "pyvenv.cfg"))
	if m := venvVersionRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// BrokenEnv: the environment is there but the Python it links to is gone,
// as after a Fedora upgrade to a new Python. uv and pipx then leave the
// tool out of their lists.
func BrokenEnv(venv string) bool {
	py := filepath.Join(venv, "bin", "python")
	if _, err := os.Lstat(py); err != nil {
		return false
	}
	_, err := os.Stat(py)
	return errors.Is(err, fs.ErrNotExist)
}

// EnvVersion is the version of a package in an environment.
func EnvVersion(venv, name string) string {
	for _, m := range VenvModules(venv, "") {
		if m.Name == normalize(name) {
			return m.Version
		}
	}
	return ""
}

var clauseRe = regexp.MustCompile(`^(~=|===|==|!=|<=|>=|<|>)\s*v?(\d+(?:\.\d+)*)(\.\*)?$`)

// pythonFits reports whether a Python version is one a project's
// requires_python (">=3.9,<3.13") allows. What it can't read it lets pass.
func pythonFits(requires, version string) bool {
	have, ok := release(version)
	if !ok {
		return true
	}
	for _, c := range strings.Split(requires, ",") {
		m := clauseRe.FindStringSubmatch(strings.TrimSpace(c))
		if m == nil {
			continue
		}
		want, _ := release(m[2])
		cmp := compare(have, want)
		same := compare(have[:min(len(have), len(want))], want) == 0 // 3.12.4 is a 3.12.*
		fits := true
		switch m[1] {
		case ">=":
			fits = cmp >= 0
		case ">":
			fits = cmp > 0
		case "<=":
			fits = cmp <= 0
		case "<":
			fits = cmp < 0
		case "==", "===":
			fits = cmp == 0 || m[3] != "" && same
		case "!=":
			fits = cmp != 0 && (m[3] == "" || !same)
		case "~=": // ~=3.9 is >=3.9,==3.*
			fits = cmp >= 0 && len(want) > 1 && compare(have[:min(len(have), len(want)-1)], want[:len(want)-1]) == 0
		}
		if !fits {
			return false
		}
	}
	return true
}

var releaseRe = regexp.MustCompile(`^\d+(?:\.\d+)*`)

// release is the numbers of a version: 3.15.0rc1 is 3, 15, 0.
func release(v string) ([]int, bool) {
	s := releaseRe.FindString(v)
	if s == "" {
		return nil, false
	}
	var out []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// compare is -1, 0 or 1; missing numbers count as 0.
func compare(a, b []int) int {
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
