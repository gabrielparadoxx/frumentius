package dnf

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// A Transaction is what `dnf install` would do, worked out without doing
// it: the packages it would touch, grouped the way dnf prints them, and
// the size totals.
type Transaction struct {
	Notes    []string    // e.g. `Package "btop-…" is already installed.`
	Sections []TxSection // Installing, Installing dependencies, Upgrading, …

	// Sizes as dnf prints them ("2 MiB"); empty if dnf didn't say.
	Inbound  string // total size of the packages involved
	Download string // what actually has to be downloaded (cache excluded)
	Install  string // disk space taken by what gets installed
	Remove   string // disk space given back by what gets removed
	Net      string // the difference between the two
	Freed    bool   // Net is space freed rather than used

	Summary     []string // dnf's summary lines, raw, in case parsing missed
	NothingToDo bool     // everything asked for is already installed
}

// TxSection is one block of dnf's table, e.g. "Installing dependencies".
type TxSection struct {
	Title    string
	Packages []TxPackage
}

// TxPackage is one row of dnf's table.
type TxPackage struct {
	Name, Arch, Version, Repo, Size string
	Replacing                       []string // "name version" of what it replaces
}

// ResolveError is dnf refusing the transaction (missing package,
// conflict, …). Lines is dnf's explanation.
type ResolveError struct{ Lines []string }

func (e *ResolveError) Error() string { return strings.Join(e.Lines, "\n") }

var (
	inboundRe = regexp.MustCompile(`Total size of inbound packages is (.+?)\. Need to download (.+?)\.`)
	netRe     = regexp.MustCompile(`After this operation, (.+?) (extra will be used|will be freed)`)
	splitRe   = regexp.MustCompile(`\(install (.+?), remove (.+?)\)`)
)

// Request is what to do, as name.arch lists. It becomes one
// `dnf do --action=install … --action=upgrade … --action=remove …`, so
// dnf solves it as a single transaction.
type Request struct {
	Install, Upgrade, Remove []string

	// All is `dnf upgrade`: everything with an update waiting, whatever it
	// takes. It stands alone, the lists are not looked at.
	All bool
}

func (r Request) Len() int {
	if r.All {
		return 1
	}
	return len(r.Install) + len(r.Upgrade) + len(r.Remove)
}

// args returns the `dnf do` arguments, with opts right after "do".
func (r Request) args(opts ...string) []string {
	if r.All {
		// --refresh: the review reads the user's copy of the repositories
		// and the real thing root's; both have to be today's to agree
		return append([]string{"upgrade", "--refresh"}, opts...)
	}
	args := append([]string{"do"}, opts...)
	for _, a := range []struct {
		action string
		pkgs   []string
	}{{"install", r.Install}, {"upgrade", r.Upgrade}, {"remove", r.Remove}} {
		if len(a.pkgs) > 0 {
			args = append(args, "--action="+a.action)
			args = append(args, a.pkgs...)
		}
	}
	return args
}

// Resolve asks dnf what req would involve. It runs `dnf do --assumeno`,
// which resolves the whole transaction and then answers "no" itself, so
// nothing changes and no root is needed.
func Resolve(req Request) (Transaction, error) {
	cmd := exec.Command("dnf", req.args("--assumeno")...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8") // we parse English
	out, err := cmd.CombinedOutput()

	// --assumeno makes dnf exit 1 even when all went well, so judge by
	// what it printed; only a failure to run dnf at all is an error here.
	var execErr *exec.ExitError
	if err != nil && !errors.As(err, &execErr) {
		return Transaction{}, err
	}
	return outcome(string(out), err != nil)
}

// outcome reads what a dry run printed. dnf that failed without a plan and
// without "Nothing to do." has a problem of its own (no network, a broken
// repository): that must not look like a system with nothing to update.
func outcome(out string, failed bool) (Transaction, error) {
	tx, err := parseTransaction(out)
	if err == nil && failed && len(tx.Sections) == 0 && !tx.NothingToDo {
		return tx, &ResolveError{Lines: lastWords(out)}
	}
	return tx, err
}

// lastWords is the end of what dnf printed, where it says why it stopped,
// without progress bars and repository warnings.
func lastWords(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, ">>> ") || strings.Contains(l, "% |") ||
			l == "Updating and loading repositories:" || l == "Repositories loaded." {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return []string{"dnf failed without saying why"}
	}
	return lines[max(len(lines)-3, 0):]
}

// Warned: dnf had trouble with a repository, so something may be missing.
func (t Transaction) Warned() bool {
	return slices.ContainsFunc(t.Notes, func(n string) bool { return strings.HasPrefix(n, warning) })
}

// warning starts the notes about repositories.
const warning = "dnf warns: "

func parseTransaction(out string) (Transaction, error) {
	var (
		tx      Transaction
		inTable bool
		failed  []string
		failing bool
	)
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, " \r")
		trim := strings.TrimSpace(line)

		switch {
		case failing:
			if trim != "" {
				failed = append(failed, trim)
			}
			continue
		case strings.HasPrefix(trim, "Failed to resolve the transaction"):
			failing = true
			continue
		case trim == "Nothing to do.":
			tx.NothingToDo = true
			continue
		case strings.HasPrefix(trim, "Total size of inbound"),
			strings.HasPrefix(trim, "After this operation"):
			tx.Summary = append(tx.Summary, trim)
			if m := inboundRe.FindStringSubmatch(trim); m != nil {
				tx.Inbound, tx.Download = m[1], m[2]
			}
			if m := netRe.FindStringSubmatch(trim); m != nil {
				tx.Net, tx.Freed = m[1], m[2] == "will be freed"
			}
			if m := splitRe.FindStringSubmatch(trim); m != nil {
				tx.Install, tx.Remove = m[1], m[2]
			}
			continue
		}

		// the table: header row, then "Section:" lines and indented rows,
		// ending at "Transaction Summary:"
		if !inTable {
			f := strings.Fields(trim)
			if len(f) > 0 && f[0] == "Package" && strings.Contains(trim, "Repository") {
				inTable = true
				continue
			}
			if strings.HasPrefix(trim, "Package ") && strings.Contains(trim, "already installed") {
				tx.Notes = append(tx.Notes, trim)
			}
			// a repository with something wrong: its packages may be missing
			if w, ok := strings.CutPrefix(trim, ">>> "); ok && !slices.Contains(tx.Notes, warning+w) {
				tx.Notes = append(tx.Notes, warning+w)
			}
			continue
		}
		if trim == "" {
			continue
		}
		if strings.HasPrefix(trim, "Transaction Summary") {
			inTable = false
			continue
		}
		if !strings.HasPrefix(line, " ") && strings.HasSuffix(trim, ":") {
			tx.Sections = append(tx.Sections, TxSection{Title: strings.TrimSuffix(trim, ":")})
			continue
		}
		if len(tx.Sections) == 0 {
			continue
		}
		sec := &tx.Sections[len(tx.Sections)-1]
		f := strings.Fields(trim)
		if f[0] == "replacing" && len(sec.Packages) > 0 {
			p := &sec.Packages[len(sec.Packages)-1]
			r := strings.Join(f[1:], " ")
			if len(f) >= 4 {
				r = f[1] + " " + f[3] // name version
			}
			p.Replacing = append(p.Replacing, r)
			continue
		}
		p := TxPackage{Name: f[0]}
		if len(f) >= 6 { // name arch version repo size unit
			p.Arch, p.Version, p.Repo = f[1], f[2], f[3]
			p.Size = strings.Join(f[4:], " ")
		}
		sec.Packages = append(sec.Packages, p)
	}

	if failing {
		return tx, &ResolveError{Lines: failed}
	}
	return tx, nil
}

// Command returns the command that really carries out r: sudo (which
// asks for the password itself) and dnf, with -y because the plan was
// already reviewed.
func (r Request) Command() []string {
	return append([]string{"sudo", "dnf"}, r.args("-y")...)
}
