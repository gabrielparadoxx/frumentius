package uv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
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
	if p.Broken {
		field("Problem", "broken, its Python is gone: select it to install it again")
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
// one tool at a time; --no-managed-python builds the tool's environment on
// the system's Python, which gets its security fixes with the system and
// which a tool can't write to. Everything is pinned to the
// version shown, and checked, in the review. uv keeps the pin of an install
// and then refuses to upgrade past it, so such a tool is updated by
// installing it again at the new version, and so is a broken one.
func (r Request) Commands() [][]string {
	var cmds [][]string
	for _, p := range r.Install {
		cmds = append(cmds, []string{"uv", "tool", "install", "--no-managed-python", p.Spec(p.Name)})
	}
	upgrade := []string{"uv", "tool", "upgrade"}
	for _, p := range r.Update {
		if pinned, _ := pin(p); pinned || p.Broken {
			cmds = append(cmds, []string{"uv", "tool", "install", "--no-managed-python", p.Spec(p.Name)})
		} else {
			upgrade = append(upgrade, p.Spec(p.Name))
		}
	}
	if len(upgrade) > 3 {
		cmds = append(cmds, upgrade)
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
	inst, bin := state(), BinDir()
	stateMu.Lock()
	dir := toolDir
	stateMu.Unlock()
	tx, err := ResolveWith(r, inst, bin, "uv tool", dir, SystemPython,
		"each tool gets its own environment on the system's Python: if a Fedora upgrade brings a new Python, install the tool again")
	for _, p := range r.Update {
		if pinned, extras := pin(p); (pinned || p.Broken) && extras {
			tx.Notes = append(tx.Notes, p.Name+" is installed again: the extras or --with packages it was installed with are dropped")
		}
	}
	return tx, err
}

// pin looks up how an installed tool was asked for.
func pin(p Package) (pinned, extras bool) {
	state()
	stateMu.Lock()
	dir := toolDir
	stateMu.Unlock()
	b, err := os.ReadFile(filepath.Join(dir, p.Key(), "uv-receipt.toml"))
	if dir == "" || err != nil {
		return false, false
	}
	return parseReceipt(string(b), p.Key())
}

var (
	requirementsRe = regexp.MustCompile(`(?ms)^requirements = \[(.*?)\]\s*$`)
	requirementRe  = regexp.MustCompile(`\{[^}]*\}`)
	reqNameRe      = regexp.MustCompile(`\bname = "([^"]*)"`)
)

var entrypointsRe = regexp.MustCompile(`(?ms)^entrypoints = \[(.*?)\]\s*$`)

// receiptBins is the commands a receipt lists.
func receiptBins(receipt string) []string {
	m := entrypointsRe.FindStringSubmatch(receipt)
	if m == nil {
		return nil
	}
	var bins []string
	for _, e := range requirementRe.FindAllString(m[1], -1) {
		if n := reqNameRe.FindStringSubmatch(e); n != nil {
			bins = append(bins, n[1])
		}
	}
	return bins
}

// parseReceipt reads the requirements in uv's receipt of a tool: whether it
// is held at an exact version, and whether it came with extras or --with.
//
//	requirements = [{ name = "httpie", specifier = "==3.2.4" }, { name = "rich" }]
func parseReceipt(receipt, key string) (pinned, extras bool) {
	m := requirementsRe.FindStringSubmatch(receipt)
	if m == nil {
		return false, false
	}
	for _, q := range requirementRe.FindAllString(m[1], -1) {
		if n := reqNameRe.FindStringSubmatch(q); n == nil || normalize(n[1]) != key {
			extras = true
			continue
		}
		pinned = pinned || strings.Contains(q, `specifier = "==`)
		extras = extras || strings.Contains(q, "extras = ")
	}
	return pinned, extras
}

// ResolveWith is Resolve for the given installed tools (by Package.Key)
// and command folder; manager is what installs, envs where it keeps the
// environments, python tells the version of the Python new ones get, note
// is what to say about how it installs.
func ResolveWith(r Request, inst map[string]Tool, bin, manager, envs string, python func() string, note string) (Transaction, error) {
	var tx Transaction
	var errs []string
	python = sync.OnceValue(python) // asked only when needed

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
		if p.Python != "" {
			have := ""
			if action == "update" && !p.Broken { // it keeps its environment
				have = venvPython(filepath.Join(envs, p.Key()))
			}
			if have == "" {
				have = python()
			}
			if !pythonFits(p.Python, have) {
				errs = append(errs, fmt.Sprintf("%s %s needs Python %s, but would run on %s", p.Name, p.Version, p.Python, have))
			}
		}
		if p.Broken {
			tx.Notes = append(tx.Notes, p.Name+" is broken, the Python it ran on is gone: it is installed again")
		}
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
