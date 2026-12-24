package cargo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Request is what to do with crates.
type Request struct {
	Install, Update, Remove []Crate
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Transaction is what cargo would do for a Request. cargo has no dry
// run, so it is worked out from what the search found and what is
// installed: the crates themselves, their programs, and the clashes
// cargo would stop at.
type Transaction struct {
	Ops   []Op
	Notes []string // things to know before going ahead
	Size  int64    // source downloads of the crates themselves
}

// Op is one crate in the plan.
type Op struct {
	Name     string
	Action   string // install, update or remove
	From, To string // versions; From only for updates and removals
	Bins     []string
	Size     int64
}

// ResolveError carries the reasons cargo would refuse.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

// Commands returns the commands that carry out r, each starting with
// "cargo". Installs and updates are one `cargo install` (cargo replaces
// an older version by itself); --locked builds with the dependency
// versions the author tested. Each crate is pinned to the version shown,
// and checked, in the review.
func (r Request) Commands() [][]string {
	var cmds [][]string
	if len(r.Install)+len(r.Update) > 0 {
		cmd := []string{"cargo", "install", "--locked"}
		for _, c := range append(append([]Crate{}, r.Install...), r.Update...) {
			spec := c.Name
			if c.Version != "" {
				spec += "@" + c.Version
			}
			cmd = append(cmd, spec)
		}
		cmds = append(cmds, cmd)
	}
	if len(r.Remove) > 0 {
		cmd := []string{"cargo", "uninstall"}
		for _, c := range r.Remove {
			cmd = append(cmd, c.Name)
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

// BinDir is where cargo puts programs: $CARGO_INSTALL_ROOT/bin,
// $CARGO_HOME/bin, or ~/.cargo/bin.
func BinDir() string {
	if d := os.Getenv("CARGO_INSTALL_ROOT"); d != "" {
		return filepath.Join(d, "bin")
	}
	if d := os.Getenv("CARGO_HOME"); d != "" {
		return filepath.Join(d, "bin")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cargo", "bin")
}

// Resolve lays out the plan for r and checks it the way cargo would.
func Resolve(r Request) (Transaction, error) {
	var tx Transaction
	var errs []string
	inst := state()
	binDir := BinDir()

	// which crate already owns each installed program
	owner := map[string]string{}
	for name, c := range inst {
		for _, b := range c.bins {
			owner[b] = name
		}
	}
	removing := map[string]bool{}
	for _, c := range r.Remove {
		removing[c.Name] = true
	}

	build := func(c Crate, action string) {
		op := Op{Name: c.Name, Action: action, To: c.Version, Bins: c.Bins, Size: c.Size}
		if action == "update" {
			op.From = c.InstalledVersion
		}
		tx.Ops = append(tx.Ops, op)
		tx.Size += c.Size
		for _, b := range c.Bins {
			if o, ok := owner[b]; ok && o != c.Name && !removing[o] {
				errs = append(errs, fmt.Sprintf("%s installs %s, which %s already provides", c.Name, b, o))
				continue
			}
			// another program of that name outside cargo's folder: the
			// one earlier in PATH wins
			if p, err := exec.LookPath(b); err == nil && filepath.Dir(p) != binDir {
				tx.Notes = append(tx.Notes, fmt.Sprintf("%s installs %s, like %s: whichever comes first in PATH runs", c.Name, b, p))
			}
		}
		for _, b := range c.Bins {
			owner[b] = c.Name // two picked crates clashing with each other
		}
	}
	for _, c := range r.Install {
		build(c, "install")
	}
	for _, c := range r.Update {
		build(c, "update")
	}
	for _, c := range r.Remove {
		op := Op{Name: c.Name, Action: "remove", From: c.InstalledVersion, Bins: c.Bins}
		if in, ok := inst[c.Name]; ok {
			op.From, op.Bins = in.version, in.bins
		} else {
			errs = append(errs, c.Name+" is not installed with cargo")
		}
		tx.Ops = append(tx.Ops, op)
	}

	if len(r.Install)+len(r.Update) > 0 {
		tx.Notes = append(tx.Notes, "cargo builds from source: this can take a few minutes per crate")
		if !slices.Contains(filepath.SplitList(os.Getenv("PATH")), binDir) {
			tx.Notes = append(tx.Notes, binDir+" is not in PATH: the programs won't be found by name")
		}
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}
