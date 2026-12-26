package npm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Info describes p, laid out like `dnf info`. Everything comes from the
// search already, so there is nothing to wait for.
func Info(p Package) string {
	var b strings.Builder
	if p.Description != "" {
		b.WriteString(p.Description + "\n\n")
	}
	field := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-15s: %s\n", k, v) // same column as dnf info
		}
	}
	field("Name", p.Name)
	field("Version", p.Version)
	if p.InstalledVersion != "" && p.InstalledVersion != p.Version {
		field("Installed", p.InstalledVersion)
	}
	field("Commands", strings.Join(p.Bins, ", "))
	field("License", p.License)
	field("Node version", p.Node)
	if p.Downloads > 0 {
		field("Downloads", groupDigits(p.Downloads)+" a week")
	}
	if p.Size > 0 {
		field("Unpacked size", FormatSize(p.Size))
	}
	field("Repository", p.Repository)
	if p.Homepage != p.Repository && strings.TrimSuffix(p.Homepage, "#readme") != p.Repository {
		field("Homepage", p.Homepage)
	}
	field("npmjs.com", "https://www.npmjs.com/package/"+p.Name)
	return strings.TrimRight(b.String(), "\n")
}

// groupDigits prints 1234567 as 1,234,567.
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Request is what to do with npm packages.
type Request struct {
	Install, Update, Remove []Package
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Transaction is what npm would do for a Request, worked out from what
// the search found and what is installed: the packages themselves, their
// commands, and the clashes npm would stop at.
type Transaction struct {
	Ops   []Op
	Notes []string // things to know before going ahead
	Size  int64    // unpacked size of the packages themselves
}

// Op is one package in the plan.
type Op struct {
	Name     string
	Action   string // install, update or remove
	From, To string // versions; From only for updates and removals
	Bins     []string
	Size     int64
}

// ResolveError carries the reasons npm would refuse.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

// Commands returns the commands that carry out r: one `npm install -g`
// for installs and updates (pinned to the version shown in the review),
// one `npm uninstall -g`. When the global prefix belongs to root they
// run with sudo.
func (r Request) Commands() [][]string {
	var pre []string
	if needsRoot() {
		pre = []string{"sudo"}
	}
	var cmds [][]string
	if len(r.Install)+len(r.Update) > 0 {
		cmd := append(slices.Clone(pre), "npm", "install", "-g")
		for _, p := range append(append([]Package{}, r.Install...), r.Update...) {
			cmd = append(cmd, p.Name+"@"+p.Version)
		}
		cmds = append(cmds, cmd)
	}
	if len(r.Remove) > 0 {
		cmd := append(slices.Clone(pre), "npm", "uninstall", "-g")
		for _, p := range r.Remove {
			cmd = append(cmd, p.Name)
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

// BinDir is where npm puts commands: <global prefix>/bin.
func BinDir() string {
	if p := Prefix(); p != "" {
		return filepath.Join(p, "bin")
	}
	return ""
}

// Resolve lays out the plan for r and checks it the way npm would.
func Resolve(r Request) (Transaction, error) {
	var tx Transaction
	var errs []string
	inst := state()
	binDir := BinDir()

	// which package already owns each installed command
	owner := map[string]string{}
	for name, p := range inst {
		for _, b := range p.bins {
			owner[b] = name
		}
	}
	removing := map[string]bool{}
	for _, p := range r.Remove {
		removing[p.Name] = true
	}

	build := func(p Package, action string) {
		op := Op{Name: p.Name, Action: action, To: p.Version, Bins: p.Bins, Size: p.Size}
		if action == "update" {
			op.From = p.InstalledVersion
		}
		tx.Ops = append(tx.Ops, op)
		tx.Size += p.Size
		for _, b := range p.Bins {
			if o, ok := owner[b]; ok && o != p.Name && !removing[o] {
				errs = append(errs, fmt.Sprintf("%s installs %s, which %s already provides", p.Name, b, o))
				continue
			}
			// npm stops when a file of that name is already in its bin folder
			// and isn't one of its own: ~/.local/bin is shared with uv and pipx
			if _, ok := owner[b]; !ok && binDir != "" {
				if _, err := os.Lstat(filepath.Join(binDir, b)); err == nil {
					errs = append(errs, fmt.Sprintf("%s installs %s, but %s already exists", p.Name, b, filepath.Join(binDir, b)))
					continue
				}
			}
			// another program of that name outside npm's folder: the one
			// earlier in PATH wins
			if path, err := exec.LookPath(b); err == nil && filepath.Dir(path) != binDir {
				tx.Notes = append(tx.Notes, fmt.Sprintf("%s installs %s, like %s: whichever comes first in PATH runs", p.Name, b, path))
			}
		}
		for _, b := range p.Bins {
			owner[b] = p.Name // two picked packages clashing with each other
		}
	}
	for _, p := range r.Install {
		build(p, "install")
	}
	for _, p := range r.Update {
		build(p, "update")
	}
	for _, p := range r.Remove {
		op := Op{Name: p.Name, Action: "remove", From: p.InstalledVersion, Bins: p.Bins}
		if in, ok := inst[p.Name]; ok {
			op.From, op.Bins = in.version, in.bins
		} else {
			errs = append(errs, p.Name+" is not installed with npm -g")
		}
		tx.Ops = append(tx.Ops, op)
	}

	if len(r.Install)+len(r.Update) > 0 {
		if needsRoot() {
			tx.Notes = append(tx.Notes, fmt.Sprintf(
				"npm's global folder %s belongs to root: this runs with sudo, and so do the packages' install scripts "+
					"(npm config set prefix ~/.local avoids that)", Prefix()))
		}
		if binDir != "" && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), binDir) {
			tx.Notes = append(tx.Notes, binDir+" is not in PATH: the commands won't be found by name")
		}
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}
