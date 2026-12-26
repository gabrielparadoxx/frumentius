// Package flatpak is the flatpak counterpart of package dnf: search, info,
// a dry run of a transaction, and the command that carries it out.
//
// Remotes can exist in both the system and the user installation (flathub
// often does), and flatpak then stops to ask which one is meant, so every
// command here names the installation explicitly.
package flatpak

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// Status mirrors dnf.Status: not installed, installed, update waiting.
type Status int

const (
	NotInstalled Status = iota
	Installed
	Upgradable
)

// App is one search result.
type App struct {
	ID           string // e.g. org.gimp.GIMP
	Name         string // e.g. GNU Image Manipulation Program
	Version      string
	Branch       string // e.g. stable, or 25.08 for runtimes and extensions
	MultiBranch  bool   // the search found this id in more than one branch
	Summary      string // one line, e.g. "High-end photo editor"
	Remote       string // where it would be installed from, or where it came from
	Installation string // "system" or "user": where it is / would go
	Status       Status
}

// Ref is what flatpak commands get: "id//branch". Extensions and
// runtimes often exist in several branches, and with a bare id flatpak
// stops with "Multiple branches available".
func (a App) Ref() string {
	if a.Branch == "" {
		return a.ID
	}
	return a.ID + "//" + a.Branch
}

// Available reports whether the flatpak command exists at all; without
// it every function here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("flatpak")
	return err == nil
}

// command is a flatpak that runs behind the screen, away from the terminal.
// Over ssh flatpak needs a password even to refresh a remote, and polkit
// would ask for it on /dev/tty, right across the screen and taking the keys
// typed there. In a session of its own there is no /dev/tty to ask on.
func command(args ...string) *exec.Cmd {
	cmd := exec.Command("flatpak", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func run(args ...string) (string, error) {
	out, err := command(args...).Output()
	return string(out), err
}

// rows splits flatpak's tab-separated --columns output.
func rows(out string) [][]string {
	var r [][]string
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Split(l, "\t")
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		r = append(r, f)
	}
	return r
}

/* ---------- what is installed / upgradable (cached) ---------- */

type installedApp struct {
	installation string
	origin       string
	version      string
}

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]installedApp // "id//branch" -> where it is
	upgradable map[string]bool         // "id//branch"
	remoteInst map[string][]string     // remote name -> installations having it
)

// Refresh forgets the cached installed/updates state; call it after a
// transaction so the next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

// state loads (once, until Refresh) what is installed, what has updates
// and which installation each remote lives in. remote-ls --updates goes
// to the network, so it is not repeated on every keystroke.
func state() (map[string]installedApp, map[string]bool, map[string][]string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed, upgradable, remoteInst
	}
	installed = map[string]installedApp{}
	upgradable = map[string]bool{}
	remoteInst = map[string][]string{}

	var wg sync.WaitGroup
	var list, ups, remotes string
	var upsErr error
	wg.Add(3)
	go func() {
		defer wg.Done()
		// runtimes and extensions too, they show up in searches
		list, _ = run("list", "--columns=application,branch,installation,origin,version")
	}()
	go func() {
		defer wg.Done()
		ups, upsErr = run("remote-ls", "--updates", "--columns=application,branch")
	}()
	go func() {
		defer wg.Done()
		remotes, _ = run("remotes", "--columns=name,options")
	}()
	wg.Wait()

	for _, f := range rows(list) {
		if len(f) >= 4 {
			a := installedApp{installation: f[2], origin: f[3]}
			if len(f) >= 5 {
				a.version = f[4]
			}
			installed[f[0]+"//"+f[1]] = a
		}
	}
	for _, f := range rows(remotes) {
		if len(f) < 2 {
			continue
		}
		inst := "system"
		if strings.Contains(f[1], "user") {
			inst = "user"
		}
		remoteInst[f[0]] = append(remoteInst[f[0]], inst)
	}
	if upsErr != nil {
		ups += updatesByRemote(remoteInst, run)
	}
	for _, f := range rows(ups) {
		if len(f) >= 2 {
			upgradable[f[0]+"//"+f[1]] = true
		}
	}
	stateReady = true
	return installed, upgradable, remoteInst
}

// updatesByRemote asks every remote on its own for its updates. Asked about
// all of them together flatpak stops at the first it can't read, such as
// Fedora's over ssh, and the updates of the others would be missed.
func updatesByRemote(remotes map[string][]string, run func(args ...string) (string, error)) string {
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		all strings.Builder
	)
	for name, insts := range remotes {
		for _, inst := range insts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, err := run("remote-ls", "--"+inst, "--updates", "--columns=application,branch", name)
				if err != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				all.WriteString(out + "\n")
			}()
		}
	}
	wg.Wait()
	return all.String()
}

// ErrNoCatalogue: flatpak has remotes but never downloaded the list of what
// they offer, which is what it searches. It then finds nothing, whatever is
// asked, without saying why. A desktop's software centre fetches the list;
// on a server, or over ssh, nothing does.
var ErrNoCatalogue = errors.New("flatpak has no list of apps yet, get it with: sudo flatpak update --appstream")

// hasCatalogue reports whether the list of any remote is in one of the
// installations at dirs.
func hasCatalogue(dirs ...string) bool {
	for _, d := range dirs {
		if m, _ := filepath.Glob(filepath.Join(d, "appstream", "*", "*")); len(m) > 0 {
			return true
		}
	}
	return false
}

// installationDirs is where flatpak keeps the system's and the user's apps.
func installationDirs() []string {
	system, user := os.Getenv("FLATPAK_SYSTEM_DIR"), os.Getenv("FLATPAK_USER_DIR")
	if system == "" {
		system = "/var/lib/flatpak"
	}
	if user == "" {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			home, _ := os.UserHomeDir()
			data = filepath.Join(home, ".local", "share")
		}
		user = filepath.Join(data, "flatpak")
	}
	return []string{system, user}
}

// pickRemote chooses where to install from: flathub if offered, then
// whatever comes first; system installation over user.
func pickRemote(remotes []string, inst map[string][]string) (remote, installation string) {
	if len(remotes) == 0 {
		return "", "system"
	}
	remote = remotes[0]
	for _, r := range remotes {
		if r == "flathub" {
			remote = r
		}
	}
	installation = "system"
	if in := inst[remote]; len(in) > 0 && !contains(in, "system") {
		installation = in[0]
	}
	return remote, installation
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
