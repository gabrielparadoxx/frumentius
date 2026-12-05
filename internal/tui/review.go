package tui

import (
	"fmt"
	"os/exec"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
)

// The review screen sits between enter and the real change: it shows
// what dnf, flatpak and cargo would do (packages, dependencies, runtimes,
// permissions, sizes) and only y goes on.
//
//	┌─ frumentius ─ review · 6 packages ─────────────┐
//	│ dnf                                             │
//	│ Installing (1)                                  │
//	│  ● htop        3.5.3-1.fc45  fedora   520.8 KiB │
//	│ flatpak                                         │
//	│ Installing · system (1)                         │
//	│  ● org.gimp.GIMP   stable  flathub   102.6 MB   │
//	├─────────────────────────────────────────────────┤
//	│ 2 MiB to download · up to 1.3 GB from flatpak   │
//	│ +3 MiB installed · −0 B removed · net +3 MiB    │
//	└─ y apply ─ esc back ─ ↑↓ scroll ─ ctrl+c quit ──┘

// plan is what was marked, split per source.
type plan struct {
	dnf   dnf.Request
	fp    flatpak.Request
	cargo cargo.Request
}

type review struct {
	req     plan // what was asked for, also exactly what y applies
	id      int  // drops results of a review that was left already
	loading bool
	tx      dnf.Transaction
	err     error
	ftx     flatpak.Transaction
	ferr    error
	ctx     cargo.Transaction
	cerr    error
	offset  int // scroll position in the package list
}

type resolveResultMsg struct {
	id   int
	tx   dnf.Transaction
	err  error
	ftx  flatpak.Transaction
	ferr error
	ctx  cargo.Transaction
	cerr error
}

type installDoneMsg struct {
	req plan
	err error
}

var (
	removeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#E01B24")).Bold(true)
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E01B24"))
	sectionDim  = lipgloss.NewStyle().Foreground(lipgloss.Color("#77767B")).Bold(true)
)

// resolveTransaction runs the dry runs side by side.
func resolveTransaction(id int, req plan) tea.Cmd {
	return func() tea.Msg {
		msg := resolveResultMsg{id: id}
		var wg sync.WaitGroup
		if req.dnf.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.tx, msg.err = dnf.Resolve(req.dnf)
			}()
		}
		if req.fp.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.ftx, msg.ferr = flatpak.Resolve(req.fp)
			}()
		}
		if req.cargo.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.ctx, msg.cerr = cargo.Resolve(req.cargo)
			}()
		}
		wg.Wait()
		return msg
	}
}

// startReview opens the review screen for req and starts resolving.
func (m *model) startReview(req plan) tea.Cmd {
	m.reviewID++
	m.rv = review{req: req, id: m.reviewID, loading: true}
	m.reviewing = true
	m.flash = ""
	return resolveTransaction(m.rv.id, req)
}

func (r review) dnfWork() bool   { return !r.tx.NothingToDo && len(r.tx.Sections) > 0 }
func (r review) fpWork() bool    { return len(r.ftx.Ops) > 0 }
func (r review) cargoWork() bool { return len(r.ctx.Ops) > 0 }

// sources counts the sources with something to do.
func (r review) sources() int {
	n := 0
	for _, w := range []bool{r.dnfWork(), r.fpWork(), r.cargoWork()} {
		if w {
			n++
		}
	}
	return n
}

// canInstall: resolved, no errors, and there is something to do.
func (r review) canInstall() bool {
	return !r.loading && r.err == nil && r.ferr == nil && r.cerr == nil && r.sources() > 0
}

// commands is what y runs, one source after the other; a source with
// nothing to do is left out.
func (r review) commands() [][]string {
	var cmds [][]string
	if r.dnfWork() {
		cmds = append(cmds, r.req.dnf.Command())
	}
	if r.fpWork() {
		cmds = append(cmds, r.req.fp.Commands()...)
	}
	if r.cargoWork() {
		cmds = append(cmds, r.req.cargo.Commands()...)
	}
	return cmds
}

// applyCmd hands the terminal to the commands (sudo and polkit ask for
// passwords themselves), stops at the first failure, then waits for
// enter so the output can be read before going back to the TUI. Every
// argument is shell-quoted.
func applyCmd(cmds [][]string) *exec.Cmd {
	var lines []string
	for _, c := range cmds {
		q := make([]string, len(c))
		for i, a := range c {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		lines = append(lines, strings.Join(q, " "))
	}
	script := "( set -e\n" + strings.Join(lines, "\n") + "\n); s=$?\n" +
		`printf '\n\033[2mpress enter to go back to frumentius\033[0m'` + "\nread -r _\nexit $s"
	return exec.Command("sh", "-c", script)
}

// reviewBodyH is the number of package-list rows: everything except the
// top border, the separator, two summary rows and the bottom border.
func (m model) reviewBodyH() int { return max(m.height-5, 1) }

func (m model) maxReviewOffset() int {
	return max(len(m.reviewLines(m.width-2))-m.reviewBodyH(), 0)
}

// updateReview handles keys on the review screen. Everything not listed
// is ignored, so a stray key can't install anything.
func (m model) updateReview(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c", "alt+q":
		return m, tea.Quit
	case "esc", "n", "alt+h":
		m.reviewing = false
		return m, nil
	case "y":
		if !m.rv.canInstall() {
			return m, nil
		}
		req := m.rv.req
		return m, tea.ExecProcess(applyCmd(m.rv.commands()), func(err error) tea.Msg {
			return installDoneMsg{req: req, err: err}
		})
	case "alt+k", "up":
		m.rv.offset = max(m.rv.offset-1, 0)
	case "alt+j", "down":
		m.rv.offset = min(m.rv.offset+1, m.maxReviewOffset())
	}
	return m, nil
}

// installDone brings the TUI back after the commands ran: on success the
// selection is cleared and the search re-run so the tags are fresh.
func (m model) installDone(msg installDoneMsg) (tea.Model, tea.Cmd) {
	m.reviewing = false
	flatpak.Refresh() // installed/updates state changed, or may have
	cargo.Refresh()
	dnf.Refresh()
	if msg.err != nil {
		m.flash = errStyle.Render(" ✗ failed or cancelled, selection kept ")
		return m, nil
	}
	d, f, c := msg.req.dnf, msg.req.fp, msg.req.cargo
	var done []string
	for _, c := range []struct {
		n    int
		verb string
	}{
		{len(d.Install) + len(f.Install) + len(c.Install), "installed"},
		{len(d.Upgrade) + len(f.Update) + len(c.Update), "upgraded"},
		{len(d.Remove) + len(f.Remove) + len(c.Remove), "removed"},
	} {
		if c.n > 0 {
			done = append(done, fmt.Sprintf("%d %s", c.n, c.verb))
		}
	}
	m.flash = countStyle.Render(" ✓ " + strings.Join(done, ", ") + " ")
	m.sel.clear()
	m.focusSel = false
	m.resize()
	if m.lastQuery == "" {
		return m, nil
	}
	m.searchID++
	return m, m.startSearch(m.searchID, m.lastQuery)
}

// picked maps the names in the request to what was asked for them.
func (r review) picked() map[string]action {
	p := map[string]action{}
	for _, n := range append(append([]string{}, r.req.dnf.Install...), r.req.dnf.Upgrade...) {
		p[n] = actInstall
	}
	for _, n := range r.req.dnf.Remove {
		p[n] = actRemove
	}
	for _, a := range append(append([]flatpak.App{}, r.req.fp.Install...), r.req.fp.Update...) {
		p[a.ID] = actInstall
	}
	for _, a := range r.req.fp.Remove {
		p[a.ID] = actRemove
	}
	return p
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// sectionStyle colours a section title by what it does to the system.
func sectionStyle(title string) lipgloss.Style {
	switch {
	case strings.HasPrefix(title, "Removing"), strings.HasPrefix(title, "Replacing"):
		return removeStyle
	case strings.Contains(title, "dependencies"):
		return sectionDim
	case strings.HasPrefix(title, "Installing"), strings.HasPrefix(title, "Reinstalling"):
		return cursorStyle
	case strings.HasPrefix(title, "Upgrading"), strings.HasPrefix(title, "Updating"),
		strings.HasPrefix(title, "Downgrading"):
		return updateStyle
	default:
		return sectionDim
	}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:max(n-1, 0)] + "…"
	}
	return s
}

// table lays out rows of [mark, name, version, repo, size] so all of
// them line up, squeezing name and version when w is too narrow.
type tableRow struct {
	mark, name, ver, repo, size string
	extra                       []string // dim lines under the row
}

func layoutTable(rows []tableRow, w int) func(tableRow) []string {
	nameW, verW, repoW, sizeW := 0, 0, 0, 0
	for _, r := range rows {
		nameW = max(nameW, len(r.name))
		verW = max(verW, len(r.ver))
		repoW = max(repoW, lipgloss.Width(repoBadge(r.repo)))
		sizeW = max(sizeW, len(r.size))
	}
	fixed := 4 + 2 + repoW + 2 + sizeW + 1
	if over := nameW + 2 + verW + fixed - w; over > 0 {
		cutV := min(over, max(verW-8, 0))
		verW -= cutV
		nameW = max(nameW-(over-cutV), 4)
	}
	return func(r tableRow) []string {
		badge := ""
		if r.repo != "" {
			badge = repoBadge(r.repo)
		}
		out := []string{fmt.Sprintf("  %s%-*s  %-*s  %s%s  %*s",
			r.mark, nameW, clip(r.name, nameW), verW, clip(r.ver, verW),
			badge, strings.Repeat(" ", max(repoW-lipgloss.Width(badge), 0)),
			sizeW, r.size)}
		for _, e := range r.extra {
			out = append(out, "      "+dimStyle.Render(e))
		}
		return out
	}
}

// reviewLines is the scrollable body of the review screen, w cells wide.
func (m model) reviewLines(w int) []string {
	r := m.rv
	center := func(s string) []string {
		return strings.Split(lipgloss.Place(w, m.reviewBodyH(), lipgloss.Center, lipgloss.Center, s), "\n")
	}
	switch {
	case r.loading:
		return center(dimStyle.Render("resolving…"))
	case r.err != nil || r.ferr != nil:
		b := []string{confusedCat, ""}
		for _, e := range []struct {
			err error
			src source
		}{{r.err, srcDnf}, {r.ferr, srcFlatpak}, {r.cerr, srcCargo}} {
			if e.err == nil {
				continue
			}
			for _, l := range strings.Split(e.err.Error(), "\n") {
				b = append(b, sourceTag(e.src)+" "+errStyle.Render(l))
			}
		}
		return center(strings.Join(b, "\n"))
	case r.sources() == 0:
		lines := []string{countStyle.Render("nothing to do, the system already looks like that")}
		for _, n := range append(append([]string{}, r.tx.Notes...), r.ftx.Notes...) {
			lines = append(lines, dimStyle.Render(n))
		}
		return center(strings.Join(lines, "\n"))
	}

	picked := r.picked()
	both := r.sources() > 1 // say which source each part is from
	var lines []string
	gap := func() {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
	}

	if r.dnfWork() {
		if both {
			lines = append(lines, " "+sourceTag(srcDnf))
		}
		for _, n := range r.tx.Notes {
			lines = append(lines, " "+dimStyle.Render(n))
		}
		var rows []tableRow
		for _, s := range r.tx.Sections {
			for _, p := range s.Packages {
				rows = append(rows, tableRow{name: p.Name, ver: p.Version, repo: p.Repo, size: p.Size})
			}
		}
		draw := layoutTable(rows, w)
		for i, s := range r.tx.Sections {
			if i > 0 || len(r.tx.Notes) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, " "+sectionStyle(s.Title).Render(fmt.Sprintf("%s (%d)", s.Title, len(s.Packages))))
			for _, p := range s.Packages {
				a, ok := picked[p.Name+"."+p.Arch]
				if !ok {
					a = picked[p.Name]
				}
				row := tableRow{mark: marker(a), name: p.Name, ver: strings.TrimPrefix(p.Version, "0:"),
					repo: p.Repo, size: p.Size}
				for _, rep := range p.Replacing {
					row.extra = append(row.extra, "↳ replaces "+rep)
				}
				lines = append(lines, draw(row)...)
			}
		}
	}

	if r.fpWork() {
		gap()
		if both {
			lines = append(lines, " "+sourceTag(srcFlatpak))
		}
		for _, n := range r.ftx.Notes {
			lines = append(lines, " "+dimStyle.Render(n))
		}
		// group flatpak's plan the way dnf's is: per action and installation
		titles := map[string]string{"install": "Installing", "update": "Updating", "remove": "Removing"}
		var order []string
		groups := map[string][]flatpak.Op{}
		var rows []tableRow
		for _, op := range r.ftx.Ops {
			key := titles[op.Action] + " · " + op.Installation
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], op)
			rows = append(rows, tableRow{name: op.Ref, ver: op.Branch, repo: op.Remote, size: op.Size})
		}
		// the apps that were picked go by their real name, runtimes by ref
		names := map[string]string{}
		for _, a := range append(append(append([]flatpak.App{}, r.req.fp.Install...), r.req.fp.Update...), r.req.fp.Remove...) {
			if a.Name != "" {
				names[a.ID] = a.Name
			}
		}
		for i := range rows {
			if n, ok := names[rows[i].name]; ok {
				rows[i].name = n
			}
		}
		for _, op := range r.ftx.Ops {
			if _, ok := names[op.Ref]; !ok {
				names[op.Ref] = op.Ref
			}
		}
		draw := layoutTable(rows, w)
		for i, key := range order {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, " "+sectionStyle(key).Render(fmt.Sprintf("%s (%d)", key, len(groups[key]))))
			for _, op := range groups[key] {
				lines = append(lines, draw(tableRow{mark: marker(picked[op.Ref]), name: names[op.Ref],
					ver: op.Branch, repo: op.Remote, size: op.Size})...)
			}
		}
		// what the new apps may touch outside their sandbox
		for _, p := range r.ftx.Permissions {
			lines = append(lines, "", " "+sectionDim.Render(p.Header))
			for _, l := range p.Lines {
				lines = append(lines, "    "+dimStyle.Render(strings.ReplaceAll(l, "\t", "  ")))
			}
		}
	}

	if r.cargoWork() {
		gap()
		if both {
			lines = append(lines, " "+sourceTag(srcCargo))
		}
		for _, n := range r.ctx.Notes {
			lines = append(lines, " "+dimStyle.Render(n))
		}
		titles := map[string]string{"install": "Installing", "update": "Updating", "remove": "Removing"}
		row := func(op cargo.Op) tableRow {
			ver := op.To
			switch op.Action {
			case "update":
				ver = op.From + " → " + op.To
			case "remove":
				ver = op.From
			}
			size := ""
			if op.Size > 0 {
				size = cargo.FormatSize(op.Size)
			}
			a := actInstall
			if op.Action == "remove" {
				a = actRemove
			}
			t := tableRow{mark: marker(a), name: op.Name, ver: ver, repo: "crates.io", size: size}
			if len(op.Bins) > 0 {
				t.extra = []string{"↳ " + strings.Join(op.Bins, ", ")}
			}
			return t
		}
		var rows []tableRow
		for _, op := range r.ctx.Ops {
			rows = append(rows, row(op))
		}
		draw := layoutTable(rows, w)
		first := true
		for _, a := range []string{"install", "update", "remove"} {
			var ops []cargo.Op
			for _, op := range r.ctx.Ops {
				if op.Action == a {
					ops = append(ops, op)
				}
			}
			if len(ops) == 0 {
				continue
			}
			if !first || len(r.ctx.Notes) > 0 {
				lines = append(lines, "")
			}
			first = false
			lines = append(lines, " "+sectionStyle(titles[a]).Render(fmt.Sprintf("%s (%d)", titles[a], len(ops))))
			for _, op := range ops {
				lines = append(lines, draw(row(op))...)
			}
		}
	}
	return lines
}

// reviewSummary is the two lines under the list: download and disk use.
func (m model) reviewSummary() [2]string {
	r := m.rv
	if !r.canInstall() {
		return [2]string{}
	}
	tx := r.tx
	label := func(k, v string) string { return keyStyle.Render(v) + " " + dimStyle.Render(k) }

	var dl []string
	var disk string
	if r.dnfWork() {
		if tx.Download == "" && tx.Install == "" && tx.Net == "" {
			// dnf changed its wording: show what it said
			var s [2]string
			copy(s[:], tx.Summary)
			dl = append(dl, dimStyle.Render(s[0]))
			disk = dimStyle.Render(s[1])
		} else {
			d := label("to download", tx.Download)
			if tx.Inbound != "" && tx.Inbound != tx.Download {
				d += dimStyle.Render(fmt.Sprintf(" (of %s, the rest is cached)", tx.Inbound))
			}
			dl = append(dl, d)

			var parts []string
			if tx.Install != "" {
				parts = append(parts, cursorStyle.Render("+"+tx.Install)+" "+dimStyle.Render("installed"))
			}
			if tx.Remove != "" {
				parts = append(parts, removeStyle.Render("−"+tx.Remove)+" "+dimStyle.Render("removed"))
			}
			if tx.Net != "" {
				if tx.Freed {
					parts = append(parts, dimStyle.Render("net ")+countStyle.Render(tx.Net+" freed"))
				} else {
					parts = append(parts, dimStyle.Render("net ")+updateStyle.Render("+"+tx.Net))
				}
			}
			disk = strings.Join(parts, dimStyle.Render(" · "))
		}
	}
	if r.fpWork() {
		if r.ftx.Download > 0 {
			dl = append(dl, dimStyle.Render("up to ")+keyStyle.Render(flatpak.FormatSize(r.ftx.Download))+
				dimStyle.Render(" from ")+sourceTag(srcFlatpak))
		}
		if disk == "" {
			n := map[string]int{}
			for _, op := range r.ftx.Ops {
				n[op.Action]++
			}
			var parts []string
			for _, a := range []string{"install", "update", "remove"} {
				if n[a] > 0 {
					parts = append(parts, fmt.Sprintf("%d to %s", n[a], a))
				}
			}
			disk = sourceTag(srcFlatpak) + " " + dimStyle.Render(strings.Join(parts, " · "))
		}
	}
	if r.cargoWork() {
		n := map[string]int{}
		for _, op := range r.ctx.Ops {
			n[op.Action]++
		}
		if r.ctx.Size > 0 {
			dl = append(dl, keyStyle.Render(cargo.FormatSize(r.ctx.Size))+
				dimStyle.Render(" + dependencies from ")+sourceTag(srcCargo))
		}
		var parts []string
		if b := n["install"] + n["update"]; b > 0 {
			parts = append(parts, fmt.Sprintf("%d to build", b))
		}
		if n["remove"] > 0 {
			parts = append(parts, fmt.Sprintf("%d to remove", n["remove"]))
		}
		c := sourceTag(srcCargo) + " " + dimStyle.Render(strings.Join(parts, " · "))
		if disk == "" {
			disk = c
		} else {
			disk += dimStyle.Render(" · ") + c
		}
	}
	return [2]string{" " + strings.Join(dl, dimStyle.Render(" · ")), " " + disk}
}

func (m model) reviewTitle() string {
	if !m.rv.canInstall() {
		return countStyle.Render(" review ")
	}
	n := len(m.rv.ftx.Ops) + len(m.rv.ctx.Ops)
	if m.rv.dnfWork() {
		for _, s := range m.rv.tx.Sections {
			n += len(s.Packages)
		}
	}
	return countStyle.Render(fmt.Sprintf(" review · %d package%s ", n, plural(n)))
}

func (m model) reviewHelp(w int) string {
	keys := [][2]string{{"esc", "back"}, {"↑↓", "scroll"}, {"ctrl+c", "quit"}}
	if m.rv.canInstall() {
		keys = append([][2]string{{"y", "apply"}}, keys...)
	}
	label := ""
	for _, k := range keys {
		it := " " + keyStyle.Render(k[0]) + " " + dimStyle.Render(k[1]) + " "
		next := it
		if label != "" {
			next = label + hLine + it
		}
		if lipgloss.Width(next) > w {
			break
		}
		label = next
	}
	return label
}

// reviewView draws the whole review screen.
func (m model) reviewView() string {
	full := m.width - 2
	h := m.reviewBodyH()

	body := m.reviewLines(full)
	off := min(m.rv.offset, max(len(body)-h, 0))
	body = body[min(off, len(body)):]

	lines := []string{rule("┌", "", "┐", []int{full}, brand+hLine+m.reviewTitle())}
	for _, l := range fitLines(strings.Join(body, "\n"), full, h) {
		lines = append(lines, row(l))
	}
	lines = append(lines, rule("├", "", "┤", []int{full}))
	for _, s := range m.reviewSummary() {
		lines = append(lines, row(fit(s, full)))
	}
	lines = append(lines, rule("└", "", "┘", []int{full}, m.reviewHelp(full-2)))
	return strings.Join(lines, "\n")
}
