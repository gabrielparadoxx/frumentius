package uv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Info describes p, laid out like `dnf info`. Everything comes from the
// search already, so there is nothing to wait for.
func Info(p Package) string {
	var b strings.Builder
	if p.Summary != "" {
		b.WriteString(p.Summary + "\n\n")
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
	field("Commands", wrapList(p.Bins, 60))
	field("License", p.License)
	field("Python", p.Python)
	if p.Size > 0 {
		field("Wheel size", FormatSize(p.Size))
	}
	if p.Releases > 0 {
		r := fmt.Sprintf("%d", p.Releases)
		if !p.FirstRelease.IsZero() {
			r += ", the first on " + p.FirstRelease.Format("2006-01-02")
		}
		field("Releases", r)
	}
	field("Repository", p.Repository)
	if p.Homepage != p.Repository {
		field("Homepage", p.Homepage)
	}
	field("pypi.org", "https://pypi.org/project/"+p.Name+"/")
	return strings.TrimRight(b.String(), "\n")
}

// wrapList joins items with commas, breaking lines past width, the
// following lines lined up under the first (after the "Key            : ").
func wrapList(items []string, width int) string {
	var lines []string
	cur := ""
	for i, it := range items {
		if i < len(items)-1 {
			it += ","
		}
		if cur != "" && len(cur)+1+len(it) > width {
			lines = append(lines, cur)
			cur = ""
		}
		if cur != "" {
			cur += " "
		}
		cur += it
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n"+strings.Repeat(" ", 17))
}

// Request is what to do with uv tools.
type Request struct {
	Install, Update, Remove []Package
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Transaction is what uv would do for a Request, worked out from what the
// search found and what is installed: the tools themselves, their
// commands, and the clashes uv would stop at.
type Transaction struct {
	Ops   []Op
	Notes []string // things to know before going ahead
	Size  int64    // wheels of the tools themselves
}

// Op is one tool in the plan.
type Op struct {
	Name     string
	Action   string // install, update or remove
	From, To string // versions; From only for updates and removals
	Bins     []string
	Size     int64
}

// ResolveError carries the reasons uv would refuse.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

// Commands returns the commands that carry out r. uv tool install takes
// one tool at a time; --managed-python builds the tool's environment on a
// Python uv downloads and keeps itself, never the system's, so a Fedora
// upgrade of Python can't break the tool. Updates and removals take
// several at once.
func (r Request) Commands() [][]string {
	var cmds [][]string
	for _, p := range r.Install {
		cmds = append(cmds, []string{"uv", "tool", "install", "--managed-python", p.Name})
	}
	if len(r.Update) > 0 {
		cmd := []string{"uv", "tool", "upgrade"}
		for _, p := range r.Update {
			cmd = append(cmd, p.Name)
		}
		cmds = append(cmds, cmd)
	}
	if len(r.Remove) > 0 {
		cmd := []string{"uv", "tool", "uninstall"}
		for _, p := range r.Remove {
			cmd = append(cmd, p.Name)
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

// Resolve lays out the plan for r and checks it the way uv would.
func Resolve(r Request) (Transaction, error) {
	return ResolveWith(r, state(), BinDir(), "uv tool",
		"each tool gets its own environment and uv's own Python, never the system's")
}

// ResolveWith is Resolve for the given installed tools (by Package.Key)
// and command folder; manager is what installs, note what to say about
// how it does.
func ResolveWith(r Request, inst map[string]Tool, bin, manager, note string) (Transaction, error) {
	var tx Transaction
	var errs []string

	// which tool already owns each installed command
	owner := map[string]string{}
	for key, t := range inst {
		for _, b := range t.Bins {
			owner[b] = key
		}
	}
	removing := map[string]bool{}
	for _, p := range r.Remove {
		removing[p.Key()] = true
	}

	build := func(p Package, action string) {
		op := Op{Name: p.Name, Action: action, To: p.Version, Bins: p.Bins, Size: p.Size}
		if action == "update" {
			op.From = p.InstalledVersion
		}
		tx.Ops = append(tx.Ops, op)
		tx.Size += p.Size
		for _, b := range p.Bins {
			if o, ok := owner[b]; ok && o != p.Key() && !removing[o] {
				errs = append(errs, fmt.Sprintf("%s installs %s, which %s already provides", p.Name, b, o))
				continue
			}
			if action == "update" {
				continue
			}
			// uv stops (and pipx skips the command) when a file of that name is already in its bin
			// folder and isn't one of its own
			if _, ok := owner[b]; !ok {
				if _, err := os.Lstat(filepath.Join(bin, b)); err == nil {
					errs = append(errs, fmt.Sprintf("%s installs %s, but %s already exists", p.Name, b, filepath.Join(bin, b)))
					continue
				}
			}
			// another program of that name elsewhere: the one earlier in
			// PATH wins
			if path, err := exec.LookPath(b); err == nil && filepath.Dir(path) != bin {
				tx.Notes = append(tx.Notes, fmt.Sprintf("%s installs %s, like %s: whichever comes first in PATH runs", p.Name, b, path))
			}
		}
		for _, b := range p.Bins {
			owner[b] = p.Key() // two picked tools clashing with each other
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
		if in, ok := inst[p.Key()]; ok {
			op.From, op.Bins = in.Version, in.Bins
		} else {
			errs = append(errs, p.Name+" is not installed with "+manager)
		}
		tx.Ops = append(tx.Ops, op)
	}

	if len(r.Install) > 0 {
		tx.Notes = append(tx.Notes, note)
	}
	if len(r.Install)+len(r.Update) > 0 && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), bin) {
		tx.Notes = append(tx.Notes, bin+" is not in PATH: the commands won't be found by name")
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}
