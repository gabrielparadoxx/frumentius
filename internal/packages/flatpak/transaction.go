package flatpak

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Request is what to do with flatpak apps.
type Request struct {
	Install, Update, Remove []App
}

func (r Request) Len() int { return len(r.Install) + len(r.Update) + len(r.Remove) }

// Transaction is what flatpak would do for a Request, worked out by
// running each command and answering "n" at its prompt.
type Transaction struct {
	Ops         []Op
	Permissions []Permissions // sandbox access of what gets installed
	Notes       []string      // "Skipping…", "Nothing to do." and such
	Download    int64         // bytes, an upper bound (flatpak says "< 391 MB")
}

// Op is one row of flatpak's plan.
type Op struct {
	Ref, Branch  string
	Action       string // install, update or remove
	Remote, Size string // empty for removals
	Installation string
}

// Permissions is one "<app> permissions:" block, as flatpak prints it.
type Permissions struct {
	Header string
	Lines  []string
}

// ResolveError carries flatpak's "error:" lines.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

// step is one flatpak command: an action on some apps in one
// installation (and, for installs, from one remote).
type step struct {
	action, installation, remote string
	ids                          []string
}

func (s step) args(opts ...string) []string {
	verb := map[string]string{"install": "install", "update": "update", "remove": "uninstall"}[s.action]
	args := append([]string{verb, "--" + s.installation}, opts...)
	if s.action == "install" {
		args = append(args, s.remote)
	}
	return append(args, s.ids...)
}

// steps groups the request into as few flatpak commands as possible.
func (r Request) steps() []step {
	var out []step
	add := func(action string, apps []App, byRemote bool) {
		idx := map[string]int{}
		for _, a := range apps {
			key := a.Installation
			if byRemote {
				key += "\x00" + a.Remote
			}
			i, ok := idx[key]
			if !ok {
				i = len(out)
				idx[key] = i
				out = append(out, step{action: action, installation: a.Installation, remote: a.Remote})
			}
			out[i].ids = append(out[i].ids, a.Ref())
		}
	}
	add("install", r.Install, true)
	add("update", r.Update, false)
	add("remove", r.Remove, false)
	return out
}

// Commands returns the commands that carry out r, each starting with
// "flatpak". -y because the plan was already reviewed.
func (r Request) Commands() [][]string {
	var cmds [][]string
	for _, s := range r.steps() {
		cmds = append(cmds, append([]string{"flatpak"}, s.args("-y")...))
	}
	return cmds
}

// Resolve does a dry run of every step of r.
func Resolve(r Request) (Transaction, error) {
	var tx Transaction
	var errs []string
	for _, s := range r.steps() {
		cmd := exec.Command("flatpak", s.args()...)
		cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
		cmd.Stdin = strings.NewReader("n\n") // the dry run: say no at the prompt
		out, _ := cmd.CombinedOutput()       // answering no exits non-zero
		errs = append(errs, parse(string(out), s.installation, &tx)...)
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}

func parse(out, installation string, tx *Transaction) (errs []string) {
	var perm *Permissions
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, " \r")
		trim := strings.TrimSpace(line)
		switch {
		case trim == "", strings.HasPrefix(trim, "Looking for"), strings.HasPrefix(trim, "Proceed with"):
			continue
		case strings.HasPrefix(trim, "error:"):
			errs = append(errs, strings.TrimSpace(strings.TrimPrefix(trim, "error:")))
			continue
		case strings.HasPrefix(trim, "Skipping"), strings.HasPrefix(trim, "warning:"),
			strings.HasPrefix(trim, "Nothing to do"):
			tx.Notes = append(tx.Notes, trim)
			continue
		case strings.HasSuffix(trim, "permissions:"):
			tx.Permissions = append(tx.Permissions, Permissions{Header: strings.TrimSuffix(trim, ":")})
			perm = &tx.Permissions[len(tx.Permissions)-1]
			continue
		}

		// plan rows: " 1.\t   \tref\tbranch\top\tremote\t< size"
		f := strings.Split(line, "\t")
		if len(f) >= 5 && strings.HasSuffix(strings.TrimSpace(f[0]), ".") {
			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}
			op := Op{Ref: f[2], Branch: f[3], Installation: installation}
			switch f[4] {
			case "i":
				op.Action = "install"
			case "u":
				op.Action = "update"
			case "r":
				op.Action = "remove"
			default:
				op.Action = f[4]
			}
			if len(f) >= 6 {
				op.Remote = f[5]
			}
			if len(f) >= 7 {
				op.Size = strings.TrimSpace(strings.TrimPrefix(f[6], "<"))
				tx.Download += parseSize(op.Size)
			}
			tx.Ops = append(tx.Ops, op)
			perm = nil
			continue
		}
		if perm != nil {
			perm.Lines = append(perm.Lines, trim)
		}
	}
	return errs
}

// parseSize reads "391.0 MB" or "1.2 GB (partial)" into bytes; 0 if it
// can't.
func parseSize(s string) int64 {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"bytes": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12}[f[1]]
	return int64(n * mult)
}

// FormatSize prints bytes the way flatpak does (decimal units).
func FormatSize(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	case b >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(b)/1e3)
	}
	return fmt.Sprintf("%d bytes", b)
}
