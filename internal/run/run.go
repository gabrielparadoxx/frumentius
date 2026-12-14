// Package run carries out commands inside the app. They get a terminal of
// their own (a pty), so they behave as if started from a shell: dnf and
// the others draw their progress, and sudo or polkit can ask for a
// password. What they print is read back as a screen; the caller polls
// Snapshot to show it, and answers questions with Answer.
package run

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The size of the pty. Wide, so that dnf has room for every column.
const (
	cols = 160
	rows = 50
)

// Prompt is a question a command is waiting on.
type Prompt struct {
	Text   string
	Secret bool // a password: what is typed must not be shown
}

// Snapshot is how far things are.
type Snapshot struct {
	Step   int      // index of the command running, or that ran last
	Lines  []string // what it and the ones before printed
	From   int      // Lines of the current command start here
	Prompt *Prompt
	Done   bool
	Err    error
}

// Job is a list of commands being run one after the other.
type Job struct {
	mu     sync.Mutex
	pty    *os.File
	scr    screen
	last   time.Time // when something was printed
	done   bool
	err    error
	closed bool
}

// Start runs cmds in order, stopping at the first that fails.
func Start(cmds [][]string) (*Job, error) {
	master, slave, err := openPty()
	if err != nil {
		return nil, fmt.Errorf("no terminal to run in: %w", err)
	}
	defer slave.Close()

	// one shell runs them all: sudo remembers a password per session, so
	// it is asked for once
	cmd := exec.Command("sh", "-c", script(cmds))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LC_ALL=C.UTF-8",
		fmt.Sprintf("COLUMNS=%d", cols), fmt.Sprintf("LINES=%d", rows))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}

	j := &Job{pty: master, last: time.Now()}
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				j.mu.Lock()
				j.scr.write(buf[:n])
				j.last = time.Now()
				j.mu.Unlock()
			}
			if err != nil { // EIO: nobody has the other end open any more
				return
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		select { // the rest of the output; something left running may hold it open
		case <-read:
		case <-time.After(500 * time.Millisecond):
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		j.done, j.err, j.closed = true, err, true
		master.Close()
	}()
	return j, nil
}

// stepMark announces command i on the pty, as an escape sequence no
// terminal program prints by itself.
const stepMark = "frumentius-step="

// script is cmds as a shell script, every argument quoted.
func script(cmds [][]string) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for i, c := range cmds {
		q := make([]string, len(c))
		for k, a := range c {
			q[k] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		fmt.Fprintf(&b, "printf '\\033]%s%d\\007'\n%s\n", stepMark, i, strings.Join(q, " "))
	}
	return b.String()
}

func openPty() (master, slave *os.File, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	defer func() {
		if err != nil {
			master.Close()
		}
	}()
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		return nil, nil, err
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	return master, slave, err
}

/* ---------- questions ---------- */

var (
	secretRe   = regexp.MustCompile(`(?i)(password|passphrase|passcode|\bpin\b|verification code)[^:]*:\s*$`)
	questionRe = regexp.MustCompile(`(?i)(\[y/n\]|\(y/n\)|\(yes/no[^)]*\)|\(1-\d+\)[^:]*)\s*[:?]?\s*$`)
)

// IsPasswordPrompt: the line asks for a password, or did.
func IsPasswordPrompt(l string) bool { return secretRe.MatchString(l) }

// promptIdle is how long a line has to stand there before it counts as a
// question and not as output still being written.
const promptIdle = 120 * time.Millisecond

// prompt is what is being asked, if anything. A password is recognised by
// its wording and by the terminal no longer echoing what is typed: both,
// so a password is never asked for, or sent, because of mere output.
func (j *Job) prompt() *Prompt {
	if j.done || time.Since(j.last) < promptIdle {
		return nil
	}
	line := strings.TrimSpace(j.scr.current())
	switch {
	case secretRe.MatchString(line) && !j.echoes():
		return &Prompt{Text: line, Secret: true}
	case questionRe.MatchString(line):
		return &Prompt{Text: line}
	}
	return nil
}

func (j *Job) echoes() bool {
	echo := true
	if c, err := j.pty.SyscallConn(); err == nil {
		_ = c.Control(func(fd uintptr) {
			if t, err := unix.IoctlGetTermios(int(fd), unix.TCGETS); err == nil {
				echo = t.Lflag&unix.ECHO != 0
			}
		})
	}
	return echo
}

var errNoPrompt = errors.New("nothing is being asked")

// Answer types b and enter at the question being asked, and wipes b.
func (j *Job) Answer(b []byte) error {
	defer clear(b)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.prompt() == nil {
		return errNoPrompt
	}
	msg := append(append(make([]byte, 0, len(b)+1), b...), '\n')
	defer clear(msg)
	j.last = time.Now() // answered: not a question until something new comes
	j.scr.newline()
	_, err := j.pty.Write(msg)
	return err
}

// Interrupt is ctrl+c.
func (j *Job) Interrupt() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.closed {
		_, _ = j.pty.Write([]byte{3})
	}
}

// Snapshot is the state now.
func (j *Job) Snapshot() Snapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Snapshot{Step: j.scr.step, Lines: j.scr.text(), From: j.scr.from, Prompt: j.prompt(), Done: j.done, Err: j.err}
}
