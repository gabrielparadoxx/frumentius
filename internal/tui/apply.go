package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/progress"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/run"
)

// The apply screen carries out a reviewed plan without leaving the app:
// the commands run in a terminal of their own (package run), their
// progress is drawn as bars, and when sudo or polkit asks for a password
// it is typed here and handed straight to them.
//
//	┌─ frumentius ─ applying · step 1 of 2 ───────────────────┐
//	│  ▸ sudo dnf install -y htop btop                        │
//	│    flatpak install --system -y flathub org.gimp.GIMP    │
//	│                                                         │
//	│  Downloading 2 of 3                                     │
//	│  ████████████████░░░░░░░░░░  61%                        │
//	│  1.9 MiB/s · 653.1 KiB · 00m02s left                    │
//	├─ output ────────────────────────────────────────────────┤
//	│  …                                                      │
//	└─ ctrl+c cancel ─────────────────────────────────────────┘

// apply is the state of that screen; it is up while job is set.
type apply struct {
	job  *run.Job
	req  plan
	cmds [][]string
	snap run.Snapshot
	prog run.Progress // of the command running

	// answer is what was typed at a question. Bytes, not a string, so a
	// password can be wiped from memory once it was handed over.
	answer    []byte
	cancelled bool
	warned    bool   // ctrl+c was refused, see cancelApply
	out       output // the pane with what is printed, see output.go
}

type applyTickMsg struct{ job *run.Job }

const applyTick = 80 * time.Millisecond

func applyPoll(j *run.Job) tea.Cmd {
	return tea.Tick(applyTick, func(time.Time) tea.Msg { return applyTickMsg{j} })
}

// startApply runs what the review showed.
func (m *model) startApply() tea.Cmd {
	cmds := m.rv.commands()
	j, err := run.Start(cmds)
	if err != nil {
		m.reviewing = false
		m.flash = errStyle.Render(" ✗ " + firstErrLine(err) + " ")
		return nil
	}
	m.apply = apply{job: j, req: m.rv.req, cmds: cmds}
	return applyPoll(j)
}

// applyTicked looks at how far things are.
func (m model) applyTicked(msg applyTickMsg) (tea.Model, tea.Cmd) {
	a := &m.apply
	if a.job == nil || msg.job != a.job {
		return m, nil
	}
	prev, step := a.prog, a.snap.Step
	a.snap = a.job.Snapshot()
	a.prog = run.ReadProgress(a.snap.Lines[min(a.snap.From, len(a.snap.Lines)):])
	if a.snap.Step == step {
		a.prog = a.prog.After(prev)
	}
	if a.snap.Prompt == nil {
		a.wipe()
	}
	if a.snap.Done {
		if a.snap.Err != nil && !a.cancelled && !a.out.sized { // it says why
			a.out.size = outputBig
		}
		if a.snap.Err != nil && a.out.sel == (infoSelection{}) { // at the end
			a.out.paused = false
		}
		return m, nil
	}
	return m, applyPoll(a.job)
}

func (a *apply) wipe() {
	clear(a.answer)
	a.answer = a.answer[:0]
}

// typed adds to the answer. The old bytes are wiped when it has to move.
func (a *apply) typed(s string) {
	for _, r := range s {
		if unicode.IsControl(r) { // a pasted newline would send it
			continue
		}
		if len(a.answer)+utf8.RuneLen(r) > cap(a.answer) {
			bigger := make([]byte, len(a.answer), 2*cap(a.answer)+64)
			copy(bigger, a.answer)
			clear(a.answer)
			a.answer = bigger
		}
		a.answer = utf8.AppendRune(a.answer, r)
	}
}

// updateApply handles keys on the apply screen. The app can't be quit
// from here: that would pull the terminal away from a running dnf.
func (m model) updateApply(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	a := &m.apply
	a.warned = false
	a.out.note = ""
	if cmd, ok := m.outputKey(key); ok {
		return m, cmd
	}
	if a.snap.Done {
		switch key {
		case "enter", "esc", "space", "q", "ctrl+c":
			err := a.snap.Err
			req := a.req
			m.apply = apply{}
			return m.installDone(installDoneMsg{req: req, err: err})
		}
	}
	if a.snap.Prompt != nil {
		switch key {
		case "enter":
			_ = a.job.Answer(a.answer) // wipes it; refused when the question is gone
			a.wipe()
			a.snap.Prompt = nil
		case "backspace":
			if _, n := utf8.DecodeLastRune(a.answer); n > 0 {
				clear(a.answer[len(a.answer)-n:])
				a.answer = a.answer[:len(a.answer)-n]
			}
		case "ctrl+u":
			a.wipe()
		case "esc", "ctrl+c":
			a.wipe()
			a.cancelled = true
			a.job.Interrupt()
		default:
			a.typed(msg.Text)
		}
		return m, nil
	}
	switch key {
	case "ctrl+c":
		if a.prog.Committing {
			a.warned = true
			return m, nil
		}
		if !a.snap.Done {
			a.cancelled = true
			a.job.Interrupt()
		}
	}
	return m, nil
}

/* ---------- drawing ---------- */

// applyHeights splits the screen between the steps and bars, and the
// output below them; out is 0 when that is hidden.
func (m model) applyHeights() (top, out int) {
	if m.apply.out.size == outputHidden || m.height < 5 {
		return max(m.height-2, 1), 0
	}
	free := m.height - 3
	out = min(max(free/4, 3), 8)
	if m.apply.out.size == outputBig {
		need := len(m.apply.steps(1)) + barThick + 4
		if m.apply.snap.Prompt != nil { // room for the password box
			need = max(need, 12)
		}
		out = max(free-need, free/3)
	}
	out = min(max(out, 1), free-1)
	return free - out, out
}

// purple bar, from the brand's light lilac to its deep purple
func bar(w int, part float64) string {
	p := progress.New(progress.WithColors(lipgloss.Color("#813D9C"), lipgloss.Color("#E7B8F0")),
		progress.WithScaled(true), progress.WithoutPercentage(), progress.WithWidth(w))
	return p.ViewAs(part)
}

// busyBar is a piece going back and forth: working, no telling how long.
func busyBar(w int, now time.Time) string {
	size := max(w/5, 1)
	span := max(w-size, 1)
	at := int(now.UnixMilli()/40) % (2 * span)
	if at > span {
		at = 2*span - at
	}
	return dimStyle.Render(strings.Repeat("░", at)) + cursorStyle.Render(strings.Repeat("█", size)) +
		dimStyle.Render(strings.Repeat("░", max(w-size-at, 0)))
}

const stepsShown = 6

// steps is the commands, with where things are; around the current one
// when there are many.
func (a apply) steps(w int) []string {
	from := min(max(a.snap.Step-stepsShown/2, 0), max(len(a.cmds)-stepsShown, 0))
	var lines []string
	for i := from; i < min(from+stepsShown, len(a.cmds)); i++ {
		mark, st := "  ", dimStyle
		switch {
		case i < a.snap.Step || a.snap.Done && a.snap.Err == nil:
			mark = installedStyle.Render("✓ ")
		case i == a.snap.Step && a.snap.Done:
			mark, st = errStyle.Render("✗ "), errStyle
		case i == a.snap.Step:
			mark, st = cursorStyle.Render("▸ "), cursorStyle
		}
		lines = append(lines, "  "+mark+st.Render(cut(strings.Join(a.cmds[i], " "), w-6)))
	}
	return lines
}

// asking is the box for a password or another question.
func (a apply) asking(w int) string {
	p := a.snap.Prompt
	inner := min(max(w-8, 10), 60)
	typed := string(a.answer)
	title, hint := "a question", "enter answer · esc cancel"
	if p.Secret {
		typed = strings.Repeat("•", utf8.RuneCount(a.answer))
		title = "password needed"
		hint = "passed on directly, never stored"
	}
	if r := []rune(typed); len(r) > inner-3 {
		typed = string(r[len(r)-(inner-3):])
	}
	lines := []string{brandStyle.Render(title), cut(p.Text, inner)}
	// who is asking, so that a package's own script can't pass for sudo
	if cmd := a.cmds[min(a.snap.Step, len(a.cmds)-1)]; p.Secret {
		st := dimStyle
		if cmd[0] != "sudo" && cmd[0] != "flatpak" {
			st = errStyle
			lines = append(lines, st.Render(cut("careful: "+cmd[0]+" normally needs no password", inner)))
		}
		lines = append(lines, st.Render(cut("asked during: "+strings.Join(cmd, " "), inner)))
	}
	// what sudo said about the last try: "Sorry, try again."
	if l := a.lastSaid(); strings.Contains(strings.ToLower(l), "try again") {
		lines = append(lines, errStyle.Render(cut(l, inner)))
	}
	lines = append(lines, "", cursorStyle.Render("> ")+typed+cursorStyle.Render("█"), "", dimStyle.Render(cut(hint, inner)))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).
		Padding(0, 1).Width(inner + 4).Render(strings.Join(lines, "\n"))
}

// barThick is the height of the main bar: the same for one package or a
// hundred, and whatever the size of the window.
const barThick = 2

// now is the part about the command running: its bars.
func (a apply) now(w, h int) []string {
	barW := max(w-12, 10)
	main := func(draw string, part string) []string {
		out := make([]string, barThick)
		for i := range out {
			out[i] = "  " + draw
			if i == 0 {
				out[i] += part
			}
		}
		return out
	}
	switch {
	case a.snap.Done && a.snap.Err == nil:
		return append([]string{"  " + installedStyle.Render("✓ done")}, main(bar(barW, 1), " 100%")...)
	case a.snap.Done && a.cancelled:
		return []string{"  " + errStyle.Render("✗ cancelled")}
	case a.snap.Done:
		return []string{"  " + errStyle.Render("✗ failed: the output below says why")}
	}
	p := a.prog
	what := p.What
	if what == "" {
		what = "starting…"
	}
	if p.Of > 1 {
		what += dimStyle.Render(fmt.Sprintf("  %d of %d", p.N, p.Of))
	}
	lines := []string{"  " + cut(p.What, w-4)}
	if len([]rune(p.What)) < w-20 {
		lines[0] = "  " + what
	}
	if p.Known {
		lines = append(lines, main(bar(barW, p.Part), fmt.Sprintf(" %3.0f%%", p.Part*100))...)
	} else {
		lines = append(lines, main(busyBar(barW, time.Now()), "")...)
	}
	lines = append(lines, "  "+dimStyle.Render(cut(p.Detail, w-4)))
	if a.warned {
		lines = append(lines, "  "+errStyle.Render(cut("not now: the system is being changed, stopping would leave packages half installed", w-4)))
	}
	if h >= 12 && len(p.Items) > 0 {
		lines = append(lines, "")
	}
	nameW := min(30, max(w/3, 8))
	for _, it := range p.Items {
		if len(lines) >= h || len(p.Items) < 2 && p.Of <= 1 {
			break
		}
		lines = append(lines, fmt.Sprintf("  %s %s %s", dimStyle.Render(fmt.Sprintf("%-*s", nameW, clip(it.Name, nameW))),
			bar(max(barW-nameW-1, 5), it.Part), dimStyle.Render(fmt.Sprintf("%3.0f%%", it.Part*100))))
	}
	return lines
}

func (m model) applyView() string {
	a := m.apply
	full := m.width - 2
	topH, outH := m.applyHeights()

	title := fmt.Sprintf(" applying · step %d of %d ", a.snap.Step+1, len(a.cmds))
	if a.snap.Done {
		title = " finished "
	}
	lines := []string{rule("┌", "", "┐", []int{full}, brand+hLine+countStyle.Render(title))}

	var top []string
	if a.snap.Prompt != nil {
		top = strings.Split(lipgloss.Place(full, topH, lipgloss.Center, lipgloss.Center, a.asking(full)), "\n")
	} else {
		top = append(a.steps(full), "")
		top = append(top, a.now(full, topH-len(top))...)
	}
	for _, l := range fitLines(strings.Join(top, "\n"), full, topH) {
		lines = append(lines, row(l))
	}

	if outH > 0 {
		label, out := m.outputView(full, outH)
		lines = append(lines, rule("├", "", "┤", []int{full}, label))
		for _, l := range fitLines(strings.Join(out, "\n"), full, outH) {
			lines = append(lines, row(l))
		}
	}

	keys := [][2]string{{"ctrl+c", "cancel"}}
	switch {
	case a.snap.Done:
		keys = [][2]string{{"enter", "back to frumentius"}}
	case a.snap.Prompt != nil:
		keys = [][2]string{{"enter", "send"}, {"esc", "cancel"}}
	}
	keys = append(keys, [2]string{"alt+o", [...]string{"bigger output", "hide output", "show output"}[a.out.size]})
	if outH > 0 {
		keys = append(keys, [2]string{"alt+c", "copy output"}, [2]string{"↑↓", "scroll"})
	}
	var foot []string
	for _, k := range keys {
		foot = append(foot, " "+keyStyle.Render(k[0])+" "+hintStyle.Render(k[1])+" ")
	}
	lines = append(lines, rule("└", "", "┘", []int{full}, strings.Join(foot, hLine)))
	return strings.Join(lines, "\n")
}
