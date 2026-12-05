// Package flatpak is the flatpak counterpart of package dnf: search, info,
// a dry run of a transaction, and the command that carries it out.
//
// Remotes can exist in both the system and the user installation (flathub
// often does), and flatpak then stops to ask which one is meant, so every
// command here names the installation explicitly.
package flatpak

import (
	"os"
	"os/exec"
	"strings"
	"sync"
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

func run(args ...string) (string, error) {
	cmd := exec.Command("flatpak", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	out, err := cmd.Output()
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
	wg.Add(3)
	go func() {
		defer wg.Done()
		// runtimes and extensions too, they show up in searches
		list, _ = run("list", "--columns=application,branch,installation,origin,version")
	}()
	go func() {
		defer wg.Done()
		ups, _ = run("remote-ls", "--updates", "--columns=application,branch")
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
	for _, f := range rows(ups) {
		if len(f) >= 2 {
			upgradable[f[0]+"//"+f[1]] = true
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
	stateReady = true
	return installed, upgradable, remoteInst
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

/* ---------- search ---------- */

// Search returns the apps whose id or name contains query. flatpak's own
// search also matches descriptions, which floods the list, so those are
// dropped. Every branch is its own result (extensions and runtimes come
// in one branch per runtime version); flatpak lists the newest first.
func Search(query string) ([]App, error) {
	if !Available() {
		return nil, nil
	}
	var (
		out string
		err error
		wg  sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		out, err = run("search", "--columns=application,name,version,branch,remotes", query)
	}()
	inst, ups, remInst := state() // usually cached, else loads alongside
	wg.Wait()
	if err != nil {
		// "No matches found" exits non-zero
		return nil, nil
	}

	q := strings.ToLower(query)
	seen := map[string]bool{}
	branches := map[string]int{}
	var apps []App
	for _, f := range rows(out) {
		if len(f) < 5 {
			continue
		}
		a := App{ID: f[0], Name: f[1], Version: f[2], Branch: f[3]}
		if seen[a.Ref()] {
			continue
		}
		if !strings.Contains(strings.ToLower(a.ID), q) && !strings.Contains(strings.ToLower(a.Name), q) {
			continue
		}
		seen[a.Ref()] = true
		branches[a.ID]++
		a.Remote, a.Installation = pickRemote(strings.Split(f[4], ","), remInst)
		if in, ok := inst[a.Ref()]; ok {
			a.Status = Installed
			a.Remote, a.Installation = in.origin, in.installation
			if ups[a.Ref()] {
				a.Status = Upgradable
			}
		}
		apps = append(apps, a)
	}
	for i := range apps {
		apps[i].MultiBranch = branches[apps[i].ID] > 1
	}
	return apps, nil
}

/* ---------- info ---------- */

// Info returns flatpak's description of app: `flatpak info` when it is
// installed, `flatpak remote-info` otherwise.
func Info(app App) (string, error) {
	flag := "--" + app.Installation
	var out []byte
	var err error
	if app.Status != NotInstalled {
		out, err = exec.Command("flatpak", "info", flag, app.Ref()).CombinedOutput()
	} else {
		out, err = exec.Command("flatpak", "remote-info", flag, app.Remote, app.Ref()).CombinedOutput()
	}
	return strings.Trim(string(out), "\n"), err
}
