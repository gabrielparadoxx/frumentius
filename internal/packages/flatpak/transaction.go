package flatpak

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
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
	apps                         []App
	runtimes                     []string // dry run only: missing runtimes to plan along
}

func (s step) args(opts ...string) []string {
	verb := map[string]string{"install": "install", "update": "update", "remove": "uninstall"}[s.action]
	args := append([]string{verb, "--" + s.installation}, opts...)
	if s.action == "install" {
		args = append(args, s.remote)
	}
	args = append(args, s.runtimes...)
	for _, a := range s.apps {
		args = append(args, a.Ref())
	}
	return args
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
			out[i].apps = append(out[i].apps, a)
		}
	}
	add("install", r.Install, true)
	add("update", r.Update, false)
	add("remove", r.Remove, false)
	return out
}

// Commands returns the commands that carry out r. -y because the plan was
// already reviewed. With -y flatpak also never asks for a password: it
// downloads everything and then fails with "not allowed for user". Where
// polkit wants one, as over ssh, the command runs with sudo, which asks.
func (r Request) Commands() [][]string { return r.commands(allowed) }

// commands is Commands with asking polkit left to allowed.
func (r Request) commands(allowed func(action string) bool) [][]string {
	var cmds [][]string
	for _, s := range r.steps() {
		cmd := []string{"flatpak"}
		if s.installation != "user" && !allowed(s.action) {
			cmd = []string{"sudo", "flatpak"}
		}
		cmds = append(cmds, append(cmd, s.args("-y")...))
	}
	return cmds
}

// allowed reports whether polkit lets this process install, update or
// remove system apps without a password: on a desktop it does for
// administrators. When it can't be asked flatpak is left to try.
func allowed(action string) bool {
	id := map[string]string{"install": "app-install", "update": "app-update", "remove": "app-uninstall"}[action]
	if id == "" || os.Geteuid() == 0 {
		return true
	}
	err := exec.Command("pkcheck", "--action-id", "org.freedesktop.Flatpak."+id, "--process", strconv.Itoa(os.Getpid())).Run()
	var exit *exec.ExitError
	// 1: no, 2: only with a password, 3: the password was not given
	return !errors.As(err, &exit) || exit.ExitCode() < 1 || exit.ExitCode() > 3
}

// Resolve does a dry run of every step of r.
func Resolve(r Request) (Transaction, error) {
	return resolve(r, func(args []string) (string, error) {
		cmd := command(args...)
		// the dry run: without a terminal flatpak answers its own questions
		// with no, and this says no as well
		cmd.Stdin = strings.NewReader("n\n")
		out, err := cmd.CombinedOutput()
		return string(out), err
	})
}

// resolve is Resolve with the running of flatpak left to try.
func resolve(r Request, try func(args []string) (string, error)) (Transaction, error) {
	var tx Transaction
	var errs []string
	for _, s := range r.steps() {
		t, e := s.dryRun(try)
		errs = append(errs, e...)
		tx.add(t)
	}
	if len(errs) > 0 {
		return tx, &ResolveError{Lines: errs}
	}
	return tx, nil
}

// add puts the plan of another command into t. Two may bring along the same
// runtime; it is counted once.
func (t *Transaction) add(more Transaction) {
	for _, op := range more.Ops {
		if !slices.Contains(t.Ops, op) {
			t.Ops = append(t.Ops, op)
			t.Download += parseSize(op.Size)
		}
	}
	t.Permissions = append(t.Permissions, more.Permissions...)
	t.Notes = append(t.Notes, more.Notes...)
}

// missingRe: an app needs a runtime that isn't there. flatpak asks whether
// to install it too, and stops at the no of a dry run. The real command has
// -y, which says yes.
var missingRe = regexp.MustCompile(`requires the runtime (\S+) which is not installed`)

// dryRun asks flatpak for its plan. When a runtime is missing it asks again
// with the runtime named as well, so that there is no question about it and
// the plan shows everything. Nothing is ever answered with yes.
func (s step) dryRun(try func(args []string) (string, error)) (Transaction, []string) {
	tx, errs := s.attempt(try)
	first := missing(errs)
	if first == "" {
		return tx, errs
	}

	// update takes only what is installed; install --or-update does both,
	// for one remote at a time
	parts := []step{s}
	var opts []string
	if s.action == "update" {
		parts = Request{Install: s.apps}.steps()
		opts = []string{"--or-update"}
	} else {
		parts[0].runtimes = []string{first}
	}
	var all Transaction
	for _, p := range parts {
		var t Transaction
		var e []string
		for {
			t, e = p.attempt(try, opts...)
			rt := missing(e)
			if rt == "" || slices.Contains(p.runtimes, rt) {
				break
			}
			p.runtimes = append(p.runtimes, rt)
		}
		if len(e) > 0 {
			return tx, append(errs, e...)
		}
		all.add(t)
	}
	return all, nil
}

// missing is the runtime the errors say is missing, "" for none.
func missing(errs []string) string {
	for _, e := range errs {
		if m := missingRe.FindStringSubmatch(e); m != nil {
			return "runtime/" + m[1]
		}
	}
	return ""
}

// attempt is one dry run. flatpak failing without a plan or a word about it
// must not look like there is nothing to do.
func (s step) attempt(try func(args []string) (string, error), opts ...string) (Transaction, []string) {
	var tx Transaction
	out, err := try(s.args(opts...))
	errs := parse(out, s.installation, &tx)
	if err != nil && len(errs) == 0 && len(tx.Ops) == 0 && len(tx.Notes) == 0 {
		var exit *exec.ExitError
		if !errors.As(err, &exit) { // it didn't even start
			return tx, []string{err.Error()}
		}
		errs = lastWords(out)
	}
	return tx, errs
}

// lastWords is the end of what flatpak printed.
func lastWords(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "Looking for") {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return []string{"flatpak failed without saying why"}
	}
	return lines[max(len(lines)-3, 0):]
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
