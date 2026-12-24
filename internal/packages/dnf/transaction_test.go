package dnf

import (
	"strings"
	"testing"
)

const badRepo = `Updating and loading repositories:
 updates                                ???% |   0.0   B/s |  -1.0   B |  ?
>>> Usable URL not found
`

// dnf that could not look must never pass for "up to date".
func TestFailureIsNotUpToDate(t *testing.T) {
	why := `Failed to download metadata (baseurl: "http://x/") for repository "updates": Usable URL not found`
	for out, want := range map[string]string{
		badRepo + why + "\n": why,
		badRepo:              "dnf failed without saying why",
		"Failed to resolve the transaction:\nNo match for argument: nope\n": "No match for argument: nope",
	} {
		if _, err := outcome(out, true); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %s", out, err, want)
		}
	}
}

func TestOutcome(t *testing.T) {
	tx, err := outcome(badRepo+"Repositories loaded.\nNothing to do.\n", false)
	if err != nil || !tx.NothingToDo || !tx.Warned() {
		t.Errorf("nothing to do: %+v, %v", tx, err)
	}
	// --assumeno exits 1 when all went well
	tx, err = outcome(`Repositories loaded.
Package  Arch    Version       Repository      Size
Installing:
 htop    x86_64  3.5.3-1.fc45  fedora     520.8 KiB

Transaction Summary:
 Installing:         1 package

Operation aborted by the user.
`, true)
	if err != nil || tx.Warned() || len(tx.Sections) != 1 || tx.Sections[0].Packages[0].Name != "htop" {
		t.Errorf("a plan: %+v, %v", tx, err)
	}
}

func TestCommand(t *testing.T) {
	if got := strings.Join(Request{Install: []string{"a"}, Remove: []string{"b"}}.Command(), " "); got != "sudo dnf do -y --action=install a --action=remove b" {
		t.Error(got)
	}
}
