package flatpak

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// What flatpak 1.18 printed, without a terminal.
const (
	calc = "org.example.Calc"
	sdk  = "runtime/org.freedesktop.Sdk/x86_64/26.08"

	asksRuntime = `Looking for matches…
Required runtime for org.example.Calc/x86_64/stable (runtime/org.freedesktop.Sdk/x86_64/26.08) found in remote flathub
Do you want to install it? [Y/n]: n
error: The application org.example.Calc/x86_64/stable requires the runtime org.freedesktop.Sdk/x86_64/26.08 which is not installed
`
	fullPlan = "Looking for matches…\n\norg.example.Calc permissions:\n    ipc\tx11\tdri\n\n\n\n" +
		" 1.\t   \torg.freedesktop.Sdk.Locale\t26.08\ti\tflathub\t< 401.7\u00a0MB (partial)\n" +
		" 2.\t   \torg.freedesktop.Sdk\t26.08\ti\tflathub\t< 660.1\u00a0MB\n" +
		" 3.\t   \torg.example.Calc\tstable\ti\tflathub\t< 60.2\u00a0MB\n" +
		"\nProceed with these changes to the system installation? [Y/n]: n\n"
)

var errExit = &exec.ExitError{}

func app(remote string) App {
	return App{ID: calc, Branch: "stable", Remote: remote, Installation: "system"}
}

func TestMissingRuntime(t *testing.T) {
	for name, c := range map[string]struct {
		r    Request
		want []string
	}{
		"install": {Request{Install: []App{app("flathub")}}, []string{
			"install --system flathub org.example.Calc//stable",
			"install --system flathub " + sdk + " org.example.Calc//stable"}},
		"update": {Request{Update: []App{app("flathub")}}, []string{
			"update --system org.example.Calc//stable",
			"install --system --or-update flathub org.example.Calc//stable",
			"install --system --or-update flathub " + sdk + " org.example.Calc//stable"}},
	} {
		var asked []string
		tx, err := resolve(c.r, func(args []string) (string, error) {
			asked = append(asked, strings.Join(args, " "))
			if slices.Contains(args, sdk) {
				return fullPlan, errExit
			}
			return asksRuntime, errExit
		})
		if err != nil || !slices.Equal(asked, c.want) {
			t.Errorf("%s: %v, ran %q", name, err, asked)
		}
		if len(tx.Ops) != 3 || len(tx.Permissions) != 1 || tx.Download != 1122000000 {
			t.Errorf("%s: %+v", name, tx)
		}
		for _, a := range asked {
			if strings.Contains(a, "-y") {
				t.Errorf("%s: a dry run said yes: %s", name, a)
			}
		}
	}
	// the real command leaves the runtime to flatpak, so that it goes again
	// with the app
	if got := strings.Join(Request{Install: []App{app("flathub")}}.commands(func(string) bool { return true })[0], " "); got != "flatpak install --system -y flathub org.example.Calc//stable" {
		t.Error(got)
	}
}

// With -y flatpak can't ask for a password, so sudo has to where one is
// needed; the user's own apps never need it.
func TestSudoWherePolkitRefuses(t *testing.T) {
	mine := app("flathub")
	mine.Installation = "user"
	r := Request{Install: []App{app("flathub"), mine}, Remove: []App{app("flathub")}}
	var got []string
	for _, c := range r.commands(func(action string) bool { return action == "remove" }) {
		got = append(got, strings.Join(c, " "))
	}
	want := []string{
		"sudo flatpak install --system -y flathub org.example.Calc//stable",
		"flatpak install --user -y flathub org.example.Calc//stable",
		"flatpak uninstall --system -y org.example.Calc//stable",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestRuntimeNowhere(t *testing.T) {
	n := 0
	_, err := resolve(Request{Install: []App{app("flathub")}}, func([]string) (string, error) {
		n++
		return asksRuntime, errExit
	})
	if err == nil || !strings.Contains(err.Error(), "requires the runtime") || n != 2 {
		t.Errorf("%d runs: %v", n, err)
	}
}

// flatpak that failed must never pass for "nothing to do".
func TestFailureShows(t *testing.T) {
	for _, c := range []struct {
		out  string
		err  error
		want string
	}{
		{"", errors.New("flatpak: not found"), "flatpak: not found"},
		{"", errExit, "flatpak failed without saying why"},
		{"Looking for matches…\nF: something odd\n", errExit, "F: something odd"},
		{"error: No such remote\n", errExit, "No such remote"},
	} {
		if _, err := resolve(Request{Update: []App{app("flathub")}}, func([]string) (string, error) { return c.out, c.err }); err == nil || err.Error() != c.want {
			t.Errorf("%q: %v, want %s", c.out, err, c.want)
		}
	}
	tx, err := resolve(Request{Update: []App{app("flathub")}}, func([]string) (string, error) { return "Looking for updates…\nNothing to do.\n", nil })
	if err != nil || len(tx.Ops) != 0 || len(tx.Notes) != 1 {
		t.Errorf("nothing to do: %+v, %v", tx, err)
	}
}

func TestSharedRuntimeOnce(t *testing.T) {
	op := Op{Ref: "rt", Branch: "1", Action: "install", Size: "10 MB"}
	var tx Transaction
	tx.add(Transaction{Ops: []Op{op}})
	tx.add(Transaction{Ops: []Op{op, {Ref: "b", Size: "1 MB"}}})
	if len(tx.Ops) != 2 || tx.Download != 11000000 {
		t.Errorf("%+v", tx)
	}
}
