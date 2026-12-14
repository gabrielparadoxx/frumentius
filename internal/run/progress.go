package run

import (
	"regexp"
	"strconv"
	"strings"
)

// Item is one thing being downloaded or installed right now.
type Item struct {
	Name string
	Part float64 // 0 to 1
}

// Progress is how far the running command is, read from what it prints.
type Progress struct {
	Known  bool    // Part means something; otherwise it is just busy
	Part   float64 // 0 to 1
	What   string  // "Downloading", "Installing htop"…
	N, Of  int     // the how-manieth of how many, 0 when not said
	Detail string  // speed, size and time left
	Items  []Item  // what is being downloaded side by side

	// Committing: rpm is changing the system. Stopping now would leave
	// packages half installed.
	Committing bool
}

var (
	// "[ 2/10] setup-0:2.15.1-2.fc45.noarch   26% [=====   ] |  18.0   B/s |  42.0 KiB |  01h49m"
	dnfRe      = regexp.MustCompile(`^\[\s*(\d+)/(\d+)\]\s+(.+?)\s+(\d+|\?\?\?)%\s.*?\|\s*([^|]*?)\s*\|\s*([^|]*?)\s*\|\s*(\S+)\s*$`)
	dnfStartRe = regexp.MustCompile(`^\[\s*\d+/\d+\]`)
	// the same without a count: loading the repositories
	dnfRepoRe = regexp.MustCompile(`^(.+?)\s+(\d+|\?\?\?)%\s.*?\|.*\|.*\|\s*\S+\s*$`)
	// what dnf calls the steps that change the system, as opposed to a
	// package's bare name while it downloads
	dnfActRe = regexp.MustCompile(`^(Verify|Prepare|Installing|Upgrading|Downgrading|Reinstalling|Removing|Cleanup|Replacing|Running|Erasing)\b`)

	percentRe = regexp.MustCompile(`\b(\d{1,3})%`)
	// "Installing 1/3… ███▋  53%  3.1 MB/s  00:12" (flatpak)
	flatpakRe = regexp.MustCompile(`^(Installing|Updating|Uninstalling)(?: (\d+)/(\d+))?…?.*?(\d{1,3})%\s*(.*)$`)
	// "Building [====>   ] 12/88: serde, syn(build)" (cargo)
	cargoRe = regexp.MustCompile(`^(Building|Downloading|Compiling)\s+\[[=> ]*\]\s+(\d+)/(\d+)(?::\s*(.*))?`)
)

func num(s string) int { n, _ := strconv.Atoi(s); return n }

// shortNevra is "setup" for "setup-0:2.15.1-2.fc45.noarch".
func shortNevra(s string) string {
	for range 2 { // release.arch, then version
		i := strings.LastIndexByte(s, '-')
		if i <= 0 {
			return s
		}
		s = s[:i]
	}
	return s
}

// ReadProgress reads the progress of the command that printed lines.
func ReadProgress(lines []string) Progress {
	var p Progress
	if readDnf(lines, &p) {
		return p
	}
	// the last line that says how far it is, unless other output came well
	// after it
	for i, seen := len(lines)-1, 0; i >= 0 && seen < 6; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || dnfStartRe.MatchString(l) { // a line of dnf's still being drawn
			continue
		}
		seen++
		if f := flatpakRe.FindStringSubmatch(l); f != nil {
			p = Progress{Known: true, Part: float64(num(f[4])) / 100, What: f[1], N: num(f[2]), Of: num(f[3]), Detail: strings.Join(strings.Fields(f[5]), " · ")}
			if p.Of > 0 {
				p.Part = (float64(p.N-1) + p.Part) / float64(p.Of)
			}
			return clamp(p)
		}
		if f := cargoRe.FindStringSubmatch(l); f != nil && num(f[3]) > 0 {
			return clamp(Progress{Known: true, What: f[1], N: num(f[2]), Of: num(f[3]), Part: float64(num(f[2])) / float64(num(f[3])), Detail: f[4]})
		}
		if f := percentRe.FindStringSubmatch(l); f != nil && num(f[1]) <= 100 {
			return clamp(Progress{Known: true, Part: float64(num(f[1])) / 100, What: strings.TrimSpace(l[:strings.Index(l, f[0])])})
		}
	}
	// nothing to measure: say what it is doing
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" && !secretRe.MatchString(l) {
			p.What = l
			break
		}
	}
	return p
}

// After is p, seen after prev of the same command. A display caught while
// it was being redrawn has no total for a moment, and lines don't always
// finish in order: neither makes a bar go back.
func (p Progress) After(prev Progress) Progress {
	if p.Committing != prev.Committing || p.Of != prev.Of || !prev.Known {
		return p
	}
	if !p.Known {
		if p.What != prev.What {
			return p
		}
		return prev
	}
	if p.Part < prev.Part && (p.Committing || p.What == "Downloading") {
		prev.Items = p.Items
		return prev
	}
	return p
}

func clamp(p Progress) Progress {
	p.Part = min(max(p.Part, 0), 1)
	return p
}

// readDnf: while downloading dnf draws a line per package and a Total;
// after that one line per step of the transaction.
func readDnf(lines []string, p *Progress) bool {
	found := false
	for _, raw := range lines {
		l := strings.TrimSpace(raw)
		if l == "Running transaction" {
			*p = Progress{What: "Running transaction", Committing: true}
			found = true
			continue
		}
		f := dnfRe.FindStringSubmatch(l)
		if f == nil {
			continue
		}
		found = true
		part := min(float64(num(f[4]))/100, 1)
		name := f[3]
		switch {
		case name == "Total":
			p.Known, p.Part, p.N, p.Of = true, part, num(f[1]), num(f[2])
			p.What = "Downloading"
			p.Detail = strings.Join(strings.Fields(f[5]), " ") + " · " + strings.Join(strings.Fields(f[6]), " ")
			if part < 1 {
				p.Detail += " · " + f[7] + " left"
			}
		case dnfActRe.MatchString(name):
			verb, pkg, _ := strings.Cut(name, " ")
			if pkg != "" && !strings.Contains(pkg, " ") {
				name = verb + " " + shortNevra(pkg)
			}
			n, of := num(f[1]), num(f[2])
			*p = Progress{Known: of > 0, What: name, N: n, Of: of, Committing: true}
			if of > 0 {
				p.Part = (float64(n-1) + part) / float64(of)
			}
		default: // a package being downloaded
			if p.Committing {
				continue
			}
			p.What = "Downloading"
			if !p.Known {
				p.Of = num(f[2])
			}
			if part < 1 {
				p.Items = append(p.Items, Item{shortNevra(name), part})
			}
			if num(f[2]) == 1 { // a single package has no Total
				p.Known, p.Part, p.N, p.Of = true, part, 1, 1
				p.Detail = strings.Join(strings.Fields(f[5]), " ") + " · " + strings.Join(strings.Fields(f[6]), " ")
			}
		}
	}
	if found {
		*p = clamp(*p)
		return true
	}
	// not there yet: the repositories
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if f := dnfRepoRe.FindStringSubmatch(l); f != nil {
				*p = Progress{What: "Loading repositories: " + f[1]}
				return true
			}
			return false
		}
	}
	return false
}

// IsProgress: the line is a progress display, of no use in a log.
func IsProgress(l string) bool {
	l = strings.TrimSpace(l)
	return dnfRe.MatchString(l) || dnfRepoRe.MatchString(l) || cargoRe.MatchString(l) || flatpakRe.MatchString(l) ||
		l != "" && strings.Trim(l, "-") == ""
}
