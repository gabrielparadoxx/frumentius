package run

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// wait polls until ok, or fails.
func wait(t *testing.T, j *Job, ok func(Snapshot) bool) Snapshot {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s := j.Snapshot(); ok(s) {
			return s
		}
	}
	t.Fatalf("timed out at %+v", j.Snapshot())
	return Snapshot{}
}

func start(t *testing.T, cmds ...[]string) *Job {
	t.Helper()
	j, err := Start(cmds)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func done(s Snapshot) bool { return s.Done }

func TestPassword(t *testing.T) {
	ask := `stty -echo; printf '[sudo] password for me: '; read p; stty echo; echo; echo "length ${#p}"`
	j := start(t, []string{"sh", "-c", ask}, []string{"echo", "it's", "second"})
	s := wait(t, j, func(s Snapshot) bool { return s.Prompt != nil })
	if !s.Prompt.Secret || s.Step != 0 {
		t.Fatalf("prompt %+v at step %d", s.Prompt, s.Step)
	}
	pw := []byte("hunter2 é$")
	if err := j.Answer(pw); err != nil {
		t.Fatal(err)
	}
	if strings.Trim(string(pw), "\x00") != "" {
		t.Error("the password was not wiped")
	}
	s = wait(t, j, done)
	out := strings.Join(s.Lines, "\n")
	if s.Err != nil || s.Step != 1 || !strings.Contains(out, "it's second") || !strings.Contains(out, "length 1") {
		t.Errorf("err %v, step %d, output %q", s.Err, s.Step, out)
	}
	if strings.Contains(out, "hunter2") {
		t.Error("the password shows in the output")
	}
}

// Text that only looks like a password prompt must not ask for one.
func TestNoPromptWhileEchoing(t *testing.T) {
	j := start(t, []string{"sh", "-c", "printf 'Password: '; sleep 0.5"})
	for !j.Snapshot().Done {
		if p := j.Snapshot().Prompt; p != nil {
			t.Fatalf("asked %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := j.Answer([]byte("x")); err == nil {
		t.Error("answered a question nobody asked")
	}
}

func TestStopsAtFailure(t *testing.T) {
	s := wait(t, start(t, []string{"false"}, []string{"echo", "never"}), done)
	if s.Err == nil || s.Step != 0 {
		t.Errorf("err %v at step %d", s.Err, s.Step)
	}
}

func TestInterrupt(t *testing.T) {
	j := start(t, []string{"sleep", "30"}, []string{"echo", "never"})
	time.Sleep(200 * time.Millisecond)
	j.Interrupt()
	if s := wait(t, j, done); s.Err == nil || s.Step != 0 {
		t.Errorf("err %v at step %d", s.Err, s.Step)
	}
}

// What dnf printed installing ten packages, replayed in small pieces.
func TestDnfProgress(t *testing.T) {
	b, err := os.ReadFile("testdata/dnf-install.out")
	if err != nil {
		t.Fatal(err)
	}
	var s screen
	var last Progress
	downloading, installing := 0, 0
	// split where dnf starts to redraw, and halfway in between
	var pieces [][]byte
	for _, f := range bytes.SplitAfter(b, []byte("\r\x1b[0J")) {
		pieces = append(pieces, f[:len(f)/2], f[len(f)/2:])
	}
	for _, f := range pieces {
		f, redraw := bytes.CutSuffix(f, []byte("\r\x1b[0J"))
		s.write(f)
		p := ReadProgress(s.text()).After(last)
		if redraw {
			s.write([]byte("\r\x1b[0J"))
		}
		if !p.Known {
			continue
		}
		if p.Committing {
			installing++
			if p.Of != 12 {
				t.Errorf("transaction of %d steps, want 12", p.Of)
			}
		} else {
			downloading++
			if p.Of != 10 || installing > 0 {
				t.Errorf("download %+v", p)
			}
		}
		if p.Committing == last.Committing && p.Part < last.Part {
			t.Errorf("went back from %+v to %+v", last, p)
		}
		last = p
	}
	if downloading < 3 || installing < 2 {
		t.Errorf("saw %d downloading and %d installing states", downloading, installing)
	}
}

func TestOtherProgress(t *testing.T) {
	for _, c := range []struct {
		line string
		want Progress
	}{
		{"Installing 2/4… ████▌      50%  3.1 MB/s  00:12", Progress{Known: true, Part: 0.375, What: "Installing", N: 2, Of: 4, Detail: "3.1 · MB/s · 00:12"}},
		{"    Building [=====>      ] 22/88: serde, syn", Progress{Known: true, Part: 0.25, What: "Building", N: 22, Of: 88, Detail: "serde, syn"}},
		{"creating virtual environment...", Progress{What: "creating virtual environment..."}},
	} {
		got := ReadProgress([]string{c.line})
		if got.Known != c.want.Known || got.Part != c.want.Part || got.What != c.want.What || got.N != c.want.N || got.Of != c.want.Of {
			t.Errorf("%q: %+v, want %+v", c.line, got, c.want)
		}
	}
}
