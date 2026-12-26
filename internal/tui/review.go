package tui

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/npm"
	"frumentius/internal/packages/pipx"
	"frumentius/internal/packages/uv"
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
//	└─ y apply ─ esc back ─ alt+c copy ─ ↑↓ scroll ───┘

// plan is what was marked, split per source.
type plan struct {
	dnf   dnf.Request
	fp    flatpak.Request
	cargo cargo.Request
	npm   npm.Request
	uv    uv.Request
	pipx  pipx.Request
	gop   gotool.Request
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
	ntx     npm.Transaction
	nerr    error
	utx     uv.Transaction
	uerr    error
	ptx     pipx.Transaction
	perr    error
	gtx     gotool.Transaction
	gerr    error
	safe    safety        // supply chain attacks and vulnerabilities, see safety.go
	offset  int           // scroll position in the package list
	sel     infoSelection // dragged with the mouse, see reviewcopy.go
	note    string        // "copied", on the border until the next key
}

type resolveResultMsg struct {
	id   int
	tx   dnf.Transaction
	err  error
	ftx  flatpak.Transaction
	ferr error
	ctx  cargo.Transaction
	cerr error
	ntx  npm.Transaction
	nerr error
	utx  uv.Transaction
	uerr error
	ptx  pipx.Transaction
	perr error
	gtx  gotool.Transaction
	gerr error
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
		if req.npm.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.ntx, msg.nerr = npm.Resolve(req.npm)
			}()
		}
		if req.uv.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.utx, msg.uerr = uv.Resolve(req.uv)
			}()
		}
		if req.pipx.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.ptx, msg.perr = pipx.Resolve(req.pipx)
			}()
		}
		if req.gop.Len() > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg.gtx, msg.gerr = gotool.Resolve(req.gop)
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
	checks := checksFor(req)
	m.rv.safe.checking = len(checks) > 0
	return tea.Batch(resolveTransaction(m.rv.id, req), checkSafety(m.rv.id, checks))
}

// systemUpdate is f5: `dnf upgrade`, reviewed like everything else. What
// is marked stays marked, for later.
func (m *model) systemUpdate() tea.Cmd {
	// right after the start the tools are still being looked for: go ahead,
	// without dnf the review says what is wrong
	if st := m.srcStatus[srcDnf]; st.tooOld {
		m.flash = errStyle.Render(" frumentius needs dnf5, this is dnf " + st.version + " ")
		return nil
	} else if st.checked && !st.available {
		m.flash = dimStyle.Render(" no dnf on this system ")
		return nil
	}
	return m.startReview(plan{dnf: dnf.Request{All: true}})
}

func (r review) dnfWork() bool   { return !r.tx.NothingToDo && len(r.tx.Sections) > 0 }
func (r review) fpWork() bool    { return len(r.ftx.Ops) > 0 }
func (r review) cargoWork() bool { return len(r.ctx.Ops) > 0 }
func (r review) npmWork() bool   { return len(r.ntx.Ops) > 0 }
func (r review) uvWork() bool    { return len(r.utx.Ops) > 0 }
func (r review) pipxWork() bool  { return len(r.ptx.Ops) > 0 }
func (r review) goWork() bool    { return len(r.gtx.Ops) > 0 }

// sources counts the sources with something to do.
func (r review) sources() int {
	n := 0
	for _, w := range []bool{r.dnfWork(), r.fpWork(), r.cargoWork(), r.npmWork(), r.uvWork(), r.pipxWork(), r.goWork()} {
		if w {
			n++
		}
	}
	return n
}

// canInstall: resolved, no errors, and there is something to do.
func (r review) canInstall() bool {
	return !r.loading && r.err == nil && r.ferr == nil && r.cerr == nil && r.nerr == nil && r.uerr == nil && r.perr == nil && r.gerr == nil && r.sources() > 0
}

// canApply: y goes on. Not before the safety check has answered, and
// never with a known attack in the plan; when the check itself failed
// (offline), the screen says so and the choice is the user's.
func (r review) canApply() bool {
	return r.canInstall() && !r.safe.checking && !r.safe.malicious()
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
	// the rest may run code of the packages they install. sudo remembers
	// the password for a while, and that code must not find it open.
	add := func(more [][]string) {
		for _, c := range more {
			if n := len(cmds); n > 0 && slices.ContainsFunc(cmds[lastForget(cmds)+1:], isSudo) {
				cmds = append(cmds, sudoForget)
			}
			cmds = append(cmds, c)
		}
	}
	if r.cargoWork() {
		add(r.req.cargo.Commands())
	}
	if r.npmWork() {
		add(r.req.npm.Commands())
	}
	if r.uvWork() {
		add(r.req.uv.Commands())
	}
	if r.pipxWork() {
		add(r.req.pipx.Commands())
	}
	if r.goWork() {
		add(r.req.gop.Commands())
	}
	return cmds
}

// sudoForget makes sudo ask for the password again the next time.
var sudoForget = []string{"sudo", "-k"}

func isSudo(cmd []string) bool { return cmd[0] == "sudo" }

// lastForget is the index of the last sudoForget, -1 for none.
func lastForget(cmds [][]string) int {
	for i := len(cmds) - 1; i >= 0; i-- {
		if slices.Equal(cmds[i], sudoForget) {
			return i
		}
	}
	return -1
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
	m.rv.note = ""
	switch key {
	case "alt+c":
		text := m.reviewText()
		if text == "" {
			return m, nil
		}
		m.rv.note = "all of it copied"
		return m, copyText(text)
	case "ctrl+c", "alt+q":
		return m, tea.Quit
	case "esc", "n", "alt+h":
		m.reviewing = false
		return m, nil
	case "y":
		if !m.rv.canApply() {
			return m, nil
		}
		return m, m.startApply()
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
	npm.Refresh()
	uv.Refresh()
	pipx.Refresh()
	gotool.Refresh()
	dnf.Refresh()
	m.cache.clear() // the ✓ / ↑ tags of every cached search may be wrong now
	if msg.err != nil {
		m.flash = errStyle.Render(" ✗ failed or cancelled, selection kept ")
		return m, nil
	}
	if msg.req.dnf.All {
		return m.systemUpdated()
	}
	d, f, c, np, u, px, g := msg.req.dnf, msg.req.fp, msg.req.cargo, msg.req.npm, msg.req.uv, msg.req.pipx, msg.req.gop
	var done []string
	for _, c := range []struct {
		n    int
		verb string
	}{
		{len(d.Install) + len(f.Install) + len(c.Install) + len(np.Install) + len(u.Install) + len(px.Install) + len(g.Install), "installed"},
		{len(d.Upgrade) + len(f.Update) + len(c.Update) + len(np.Update) + len(u.Update) + len(px.Update) + len(g.Update), "upgraded"},
		{len(d.Remove) + len(f.Remove) + len(c.Remove) + len(np.Remove) + len(u.Remove) + len(px.Remove) + len(g.Remove), "removed"},
	} {
		if c.n > 0 {
			done = append(done, fmt.Sprintf("%d %s", c.n, c.verb))
		}
	}
	m.flash = installedStyle.Render(" ✓ " + strings.Join(done, ", ") + " ")
	m.sel.clear()
	return m, m.afterChange()
}

// systemUpdated: f5 went through. Marked updates of dnf packages came
// along with it; the other marks stay.
func (m model) systemUpdated() (tea.Model, tea.Cmd) {
	n := 0
	for _, s := range m.rv.tx.Sections {
		if s.Title == "Upgrading" {
			n += len(s.Packages)
		}
	}
	m.flash = installedStyle.Render(fmt.Sprintf(" ✓ system updated, %d package%s ", n, plural(n)))
	for _, name := range slices.Clone(m.sel.order) {
		if it := m.sel.items[name]; it.src == srcDnf && it.status == dnf.Upgradable && m.sel.marked[name] == actInstall {
			m.sel.unmark(name)
		}
	}
	return m, m.afterChange()
}

// afterChange reads the lists on screen again.
func (m *model) afterChange() tea.Cmd {
	m.focusSel = false
	m.resize()
	var cmds []tea.Cmd
	if m.inst.on {
		cmds = append(cmds, m.reloadInstalled())
	}
	if m.lastQuery != "" {
		m.searchID++
		cmds = append(cmds, m.startSearch(m.searchID, m.lastQuery))
	}
	return tea.Batch(cmds...)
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

// sizeOr is n written by format, or nothing when it isn't known: "0 bytes"
// would be wrong.
func sizeOr(n int64, format func(int64) string) string {
	if n <= 0 {
		return ""
	}
	return format(n)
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
			out = append(out, wrapLine(dimStyle.Render(e), 6, w)...)
		}
		return out
	}
}

// wrapLine breaks a styled line that is too long for w cells instead of
// letting the screen cut it off: often the reason is at its end. Every part
// is indented.
func wrapLine(s string, indent, w int) []string {
	lines := strings.Split(lipgloss.Wrap(s, max(w-indent, 1), ""), "\n")
	for i, l := range lines {
		lines[i] = strings.Repeat(" ", indent) + l
	}
	return lines
}

// errLines is what went wrong, each line with the source it is from.
func (r review) errLines() []string {
	var b []string
	for _, e := range []struct {
		err error
		src source
	}{{r.err, srcDnf}, {r.ferr, srcFlatpak}, {r.cerr, srcCargo}, {r.nerr, srcNpm}, {r.uerr, srcUv}, {r.perr, srcPipx}, {r.gerr, srcGo}} {
		if e.err == nil {
			continue
		}
		for _, l := range strings.Split(e.err.Error(), "\n") {
			b = append(b, sourceTag(e.src)+" "+errStyle.Render(l))
		}
	}
	return b
}

// reviewLines is the scrollable body of the review screen, w cells wide.
func (m model) reviewLines(w int) []string {
	r := m.rv
	center := func(s string) []string {
		return strings.Split(lipgloss.Place(w, m.reviewBodyH(), lipgloss.Center, lipgloss.Center, s), "\n")
	}
	switch {
	case r.loading:
		if r.req.dnf.All {
			return center(dimStyle.Render("looking for updates…"))
		}
		return center(dimStyle.Render("resolving…"))
	case r.err != nil || r.ferr != nil || r.cerr != nil || r.nerr != nil || r.uerr != nil || r.perr != nil || r.gerr != nil:
		var says []string
		for _, l := range r.errLines() {
			says = append(says, wrapLine(l, 0, w-2)...)
		}
		return center(bishopSays(w, m.reviewBodyH(), says...))
	case r.sources() == 0:
		lines := []string{countStyle.Render("nothing to do, the system already looks like that")}
		if r.req.dnf.All {
			lines[0] = installedStyle.Render("✓ the system is up to date")
			if r.tx.Warned() {
				lines[0] = updateStyle.Render("▲ no updates found, but not every repository could be read")
			}
		}
		for _, n := range append(append([]string{}, r.tx.Notes...), r.ftx.Notes...) {
			lines = append(lines, wrapLine(dimStyle.Render(n), 0, w-2)...)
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
	for _, l := range r.safe.lines() {
		text := strings.TrimLeft(l, " ")
		lines = append(lines, wrapLine(text, len(l)-len(text), w)...)
	}

	if r.dnfWork() {
		gap()
		if both {
			lines = append(lines, " "+sourceTag(srcDnf))
		}
		for _, n := range r.tx.Notes {
			lines = append(lines, wrapLine(dimStyle.Render(n), 1, w)...)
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
			lines = append(lines, wrapLine(dimStyle.Render(n), 1, w)...)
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
				lines = append(lines, wrapLine(dimStyle.Render(strings.ReplaceAll(l, "\t", "  ")), 4, w)...)
			}
		}
	}

	if r.cargoWork() {
		gap()
		lines = append(lines, binSourceLines(srcCargo, "crates.io", r.ctx.Notes, cargoOps(r.ctx.Ops), w, both)...)
	}
	if r.npmWork() {
		gap()
		lines = append(lines, binSourceLines(srcNpm, "npmjs", r.ntx.Notes, npmOps(r.ntx.Ops), w, both)...)
	}
	if r.uvWork() {
		gap()
		lines = append(lines, binSourceLines(srcUv, "pypi", r.utx.Notes, uvOps(r.utx.Ops), w, both)...)
	}
	if r.pipxWork() {
		gap()
		lines = append(lines, binSourceLines(srcPipx, "pypi", r.ptx.Notes, uvOps(r.ptx.Ops), w, both)...)
	}
	if r.goWork() {
		gap()
		lines = append(lines, binSourceLines(srcGo, "pkg.go.dev", r.gtx.Notes, goOps(r.gtx.Ops), w, both)...)
	}
	return lines
}

// binOp is one package of a source that installs programs (cargo, npm).
type binOp struct {
	name, action string // install, update or remove
	from, to     string
	bins         []string
	size         string
}

func cargoOps(ops []cargo.Op) []binOp {
	out := make([]binOp, len(ops))
	for i, op := range ops {
		out[i] = binOp{op.Name, op.Action, op.From, op.To, op.Bins, ""}
		if op.Size > 0 {
			out[i].size = cargo.FormatSize(op.Size)
		}
	}
	return out
}

func npmOps(ops []npm.Op) []binOp {
	out := make([]binOp, len(ops))
	for i, op := range ops {
		out[i] = binOp{op.Name, op.Action, op.From, op.To, op.Bins, ""}
		if op.Size > 0 {
			out[i].size = npm.FormatSize(op.Size)
		}
	}
	return out
}

func uvOps(ops []uv.Op) []binOp {
	out := make([]binOp, len(ops))
	for i, op := range ops {
		out[i] = binOp{op.Name, op.Action, op.From, op.To, op.Bins, ""}
		if op.Size > 0 {
			out[i].size = uv.FormatSize(op.Size)
		}
	}
	return out
}

// goOps shows each program with the package it is built from (go
// installs exactly one program per package).
func goOps(ops []gotool.Op) []binOp {
	out := make([]binOp, len(ops))
	for i, op := range ops {
		out[i] = binOp{op.Name, op.Action, op.From, op.To, []string{op.Path}, ""}
	}
	return out
}

// binSourceLines is the review section of a cargo-like source: its notes,
// then the packages grouped by what happens to them, each with the
// programs it brings.
func binSourceLines(src source, repo string, notes []string, ops []binOp, w int, both bool) []string {
	var lines []string
	if both {
		lines = append(lines, " "+sourceTag(src))
	}
	for _, n := range notes {
		lines = append(lines, wrapLine(dimStyle.Render(n), 1, w)...)
	}
	titles := map[string]string{"install": "Installing", "update": "Updating", "remove": "Removing"}
	row := func(op binOp) tableRow {
		ver := op.to
		switch op.action {
		case "update":
			ver = op.from + " → " + op.to
		case "remove":
			ver = op.from
		}
		a := actInstall
		if op.action == "remove" {
			a = actRemove
		}
		t := tableRow{mark: marker(a), name: op.name, ver: ver, repo: repo, size: op.size}
		if len(op.bins) > 0 {
			t.extra = []string{"↳ " + strings.Join(op.bins, ", ")}
		}
		return t
	}
	var rows []tableRow
	for _, op := range ops {
		rows = append(rows, row(op))
	}
	draw := layoutTable(rows, w)
	first := true
	for _, a := range []string{"install", "update", "remove"} {
		var group []binOp
		for _, op := range ops {
			if op.action == a {
				group = append(group, op)
			}
		}
		if len(group) == 0 {
			continue
		}
		if !first || len(notes) > 0 {
			lines = append(lines, "")
		}
		first = false
		lines = append(lines, " "+sectionStyle(titles[a]).Render(fmt.Sprintf("%s (%d)", titles[a], len(group))))
		for _, op := range group {
			lines = append(lines, draw(row(op))...)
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
	label := func(k, v string) string { return valueStyle.Render(v) + " " + dimStyle.Render(k) }

	var dl []string
	var disk string
	if r.dnfWork() {
		if tx.Download == "" && tx.Install == "" && tx.Remove == "" && tx.Net == "" {
			// dnf changed its wording: show what it said
			var s [2]string
			copy(s[:], tx.Summary)
			dl = append(dl, dimStyle.Render(s[0]))
			disk = dimStyle.Render(s[1])
		} else {
			if tx.Download != "" {
				d := label("to download", tx.Download)
				if tx.Inbound != "" && tx.Inbound != tx.Download {
					d += dimStyle.Render(fmt.Sprintf(" (of %s, the rest is cached)", tx.Inbound))
				}
				dl = append(dl, d)
			} else if r.sources() == 1 { // only removals
				dl = append(dl, dimStyle.Render("nothing to download"))
			}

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
			dl = append(dl, dimStyle.Render("up to ")+valueStyle.Render(flatpak.FormatSize(r.ftx.Download))+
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
			dl = append(dl, valueStyle.Render(cargo.FormatSize(r.ctx.Size))+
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
	for _, src := range []struct {
		work bool
		tag  source
		ops  []binOp
		size string
	}{
		{r.npmWork(), srcNpm, npmOps(r.ntx.Ops), sizeOr(r.ntx.Size, npm.FormatSize)},
		{r.uvWork(), srcUv, uvOps(r.utx.Ops), sizeOr(r.utx.Size, uv.FormatSize)},
		{r.pipxWork(), srcPipx, uvOps(r.ptx.Ops), sizeOr(r.ptx.Size, uv.FormatSize)},
		{r.goWork(), srcGo, goOps(r.gtx.Ops), ""}, // sizes are only known once built
	} {
		if !src.work {
			continue
		}
		n := map[string]int{}
		for _, op := range src.ops {
			n[op.action]++
		}
		if n["install"]+n["update"] > 0 && src.size != "" {
			dl = append(dl, valueStyle.Render(src.size)+dimStyle.Render(" + dependencies from ")+sourceTag(src.tag))
		}
		var parts []string
		for _, a := range []string{"install", "update", "remove"} {
			if n[a] > 0 {
				parts = append(parts, fmt.Sprintf("%d to %s", n[a], a))
			}
		}
		c := sourceTag(src.tag) + " " + dimStyle.Render(strings.Join(parts, " · "))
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
	n := len(m.rv.ftx.Ops) + len(m.rv.ctx.Ops) + len(m.rv.ntx.Ops) + len(m.rv.utx.Ops) + len(m.rv.ptx.Ops) + len(m.rv.gtx.Ops)
	if m.rv.dnfWork() {
		for _, s := range m.rv.tx.Sections {
			if !strings.HasPrefix(s.Title, "Skipping") {
				n += len(s.Packages)
			}
		}
	}
	if m.rv.req.dnf.All {
		return countStyle.Render(fmt.Sprintf(" system update · %d package%s ", n, plural(n)))
	}
	return countStyle.Render(fmt.Sprintf(" review · %d package%s ", n, plural(n)))
}

func (m model) reviewHelp(w int) string {
	keys := [][2]string{{"esc", "back"}, {"alt+c", "copy"}, {"↑↓", "scroll"}, {"f1", "help"}, {"ctrl+c", "quit"}}
	if m.rv.loading { // nothing to copy yet
		keys = slices.Delete(keys, 1, 2)
	}
	if m.rv.canApply() {
		keys = append([][2]string{{"y", "apply"}}, keys...)
	}
	label := ""
	for _, k := range keys {
		it := " " + keyStyle.Render(k[0]) + " " + hintStyle.Render(k[1]) + " "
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

	body := m.rv.sel.highlight(m.reviewLines(full))
	off := min(m.rv.offset, max(len(body)-h, 0))
	body = body[min(off, len(body)):]

	title := brand + hLine + m.reviewTitle()
	if m.rv.note != "" {
		note := hLine + installedStyle.Render(" ✓ "+m.rv.note+" ")
		if lipgloss.Width(title+note) >= full { // no room for both
			title = brand
		}
		title += note
	}
	lines := []string{rule("┌", "", "┐", []int{full}, title)}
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
