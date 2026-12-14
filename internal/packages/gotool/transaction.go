package gotool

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
func Info(p Program) string {
	var b strings.Builder
	if p.Synopsis != "" {
		b.WriteString(p.Synopsis + "\n\n")
	}
	field := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-15s: %s\n", k, v) // same column as dnf info
		}
	}
	field("Name", p.Name)
	field("Package", p.Path)
	if p.Module != "" && p.Module != p.Path {
		field("Module", p.Module)
	}
	v := p.Version
	if p.Published != "" {
		v += ", published " + p.Published
	}
	field("Version", v)
	if p.InstalledVersion != "" && p.InstalledVersion != p.Version {
		field("Installed", p.InstalledVersion)
	}
	field("License", p.License)
	if p.Versions > 0 {
		field("Versions", fmt.Sprintf("%d tagged", p.Versions))
	}
	if strings.HasPrefix(p.Path, "github.com/") || strings.HasPrefix(p.Path, "gitlab.com/") ||
		strings.HasPrefix(p.Path, "codeberg.org/") {
		repo := p.Module
		if repo == "" {
			repo = guessModule(p.Path)
		}
		if repo != "" {
			field("Repository", "https://"+repo)
		}
	}
	field("pkg.go.dev", "https://pkg.go.dev/"+p.Path)
	return strings.TrimRight(b.String(), "\n")
}

// Request is what to do with Go programs.
type Request struct {
	Install, Update, Remove []Program
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Transaction is what go would do for a Request.
type Transaction struct {
	Ops   []Op
	Notes []string // things to know before going ahead
}

// Op is one program in the plan.
type Op struct {
	Name     string
	Path     string
	Action   string // install, update or remove
	From, To string // versions; From only for updates and removals
}

// ResolveError carries the reasons it can't go ahead.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

// Commands returns the commands that carry out r: one go install for
// installs and updates (it takes several packages, each at its own latest
// version), and for removals deleting the programs from GOBIN, since Go
// has no uninstall.
func (r Request) Commands() [][]string {
	var cmds [][]string
	if len(r.Install)+len(r.Update) > 0 {
		cmd := []string{"go", "install"}
		for _, p := range append(append([]Program{}, r.Install...), r.Update...) {
			cmd = append(cmd, p.Path+"@latest")
		}
		cmds = append(cmds, cmd)
	}
	if len(r.Remove) > 0 {
		cmd := []string{"rm", "-f", "--"}
		for _, p := range r.Remove {
			cmd = append(cmd, filepath.Join(BinDir(), installedName(p)))
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

// installedName is the file of an installed program in GOBIN.
func installedName(p Program) string {
	if in, ok := state()[p.Path]; ok {
		return in.name
	}
	return p.Name
}

// Resolve lays out the plan for r and checks it the way go install would.
func Resolve(r Request) (Transaction, error) {
	var tx Transaction
	var errs []string
	inst := state()
	bin := BinDir()
	if bin == "" {
		return tx, &ResolveError{Lines: []string{"can't tell where go install puts programs (go env GOBIN GOPATH)"}}
	}

	// which package already owns each program name in GOBIN
	owner := map[string]string{}
	for p, in := range inst {
		owner[in.name] = p
	}
	removing := map[string]bool{}
	for _, p := range r.Remove {
		removing[p.Path] = true
	}

	build := func(p Program, action string) {
		op := Op{Name: p.Name, Path: p.Path, Action: action, To: p.Version}
		if action == "update" {
			op.From = p.InstalledVersion
		}
		tx.Ops = append(tx.Ops, op)
		if o, ok := owner[p.Name]; ok && o != p.Path && !removing[o] {
			// go install would silently overwrite it
			errs = append(errs, fmt.Sprintf("%s installs %s, which replaces %s's program of that name", p.Path, p.Name, o))
		} else if _, ok := owner[p.Name]; !ok && action == "install" {
			if _, err := os.Lstat(filepath.Join(bin, p.Name)); err == nil {
				errs = append(errs, fmt.Sprintf("%s installs %s, but %s already exists", p.Path, p.Name, filepath.Join(bin, p.Name)))
			}
		}
		if path, err := exec.LookPath(p.Name); err == nil && filepath.Dir(path) != bin {
			tx.Notes = append(tx.Notes, fmt.Sprintf("%s installs %s, like %s: whichever comes first in PATH runs", p.Path, p.Name, path))
		}
		owner[p.Name] = p.Path
	}
	for _, p := range r.Install {
		build(p, "install")
	}
	for _, p := range r.Update {
		build(p, "update")
	}
	for _, p := range r.Remove {
		op := Op{Name: p.Name, Path: p.Path, Action: "remove", From: p.InstalledVersion}
		if in, ok := inst[p.Path]; ok {
			op.From, op.Name = in.version, in.name
		} else {
			errs = append(errs, p.Path+" is not installed with go install")
		}
		tx.Ops = append(tx.Ops, op)
	}

	if len(r.Install)+len(r.Update) > 0 {
		tx.Notes = append(tx.Notes, "go builds from source: this can take a minute or two per program")
		if !slices.Contains(filepath.SplitList(os.Getenv("PATH")), bin) {
			tx.Notes = append(tx.Notes, bin+" is not in PATH: the programs won't be found by name")
		}
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}
