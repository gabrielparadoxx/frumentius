package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
)

// dnf is slow, so wait a moment after the last keystroke / cursor move
// before actually calling it. Tweak to taste.
const (
	searchDelay = 250 * time.Millisecond
	infoDelay   = 150 * time.Millisecond
)

var (
	accent      = lipgloss.Color("#C061CB") // purple: cursor, marks, titles; green is only for "✓ fine"
	cursorStyle = lipgloss.NewStyle().Foreground(accent).Bold(true)
	markStyle   = lipgloss.NewStyle().Foreground(accent)
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#77767B"))
	countStyle  = lipgloss.NewStyle().Foreground(accent).Bold(true)
	keyStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#C061CB"))            // key hints: the key, purple
	hintStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#9A86A4"))            // key hints: what it does, muted purple
	valueStyle  = lipgloss.NewStyle().Foreground(accent)                               // sizes, ids
	brandStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#C061CB")).Bold(true) // purple
)

// brand is the app name drawn on the top border, btop style.
var brand = brandStyle.Render(" frumentius ")

/* ---------- selection ---------- */

// action is what happens to a marked package on enter.
type action int

const (
	actNone    action = iota
	actInstall        // tab: install, or upgrade if already installed
	actRemove         // alt+x: uninstall
)

// selection holds the marked packages, shared by pointer with the views.
// It survives new searches: search "htop", tab, search "btop", tab, enter.
type selection struct {
	order  []string          // marked packages in the order they were marked
	marked map[string]action // fast lookup, and what to do with each
	items  map[string]item   // the marked items: source, status, flatpak details
}

func newSelection() *selection {
	return &selection{marked: map[string]action{}, items: map[string]item{}}
}

func (s *selection) unmark(name string) {
	delete(s.marked, name)
	delete(s.items, name)
	for i, n := range s.order {
		if n == name {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

// mark sets what to do with it: the same action again unmarks it, a
// different one switches it (keeping its place in the order).
func (s *selection) mark(it item, a action) {
	switch s.marked[it.name] {
	case a:
		s.unmark(it.name)
	case actNone:
		s.marked[it.name] = a
		s.items[it.name] = it
		s.order = append(s.order, it.name)
	default:
		s.marked[it.name] = a
	}
}

// toggle is tab: unmark whatever is marked, otherwise mark for install
// (an upgrade, for an installed package with an update waiting).
func (s *selection) toggle(it item) {
	if s.marked[it.name] != actNone {
		s.unmark(it.name)
		return
	}
	s.mark(it, actInstall)
}

// request turns the marks into one plan per source, in marking order.
// Install-marked packages that are installed with an update waiting
// become upgrades.
func (s *selection) request() plan {
	var p plan
	for _, n := range s.order {
		it := s.items[n]
		remove := s.marked[n] == actRemove
		upgrade := !remove && it.status == dnf.Upgradable
		if it.src == srcGo {
			switch {
			case remove:
				p.gop.Remove = append(p.gop.Remove, it.gop)
			case upgrade:
				p.gop.Update = append(p.gop.Update, it.gop)
			default:
				p.gop.Install = append(p.gop.Install, it.gop)
			}
			continue
		}
		if it.src == srcUv {
			switch {
			case remove:
				p.uv.Remove = append(p.uv.Remove, it.uv)
			case upgrade:
				p.uv.Update = append(p.uv.Update, it.uv)
			default:
				p.uv.Install = append(p.uv.Install, it.uv)
			}
			continue
		}
		if it.src == srcPipx {
			switch {
			case remove:
				p.pipx.Remove = append(p.pipx.Remove, it.uv)
			case upgrade:
				p.pipx.Update = append(p.pipx.Update, it.uv)
			default:
				p.pipx.Install = append(p.pipx.Install, it.uv)
			}
			continue
		}
		if it.src == srcNpm {
			switch {
			case remove:
				p.npm.Remove = append(p.npm.Remove, it.npm)
			case upgrade:
				p.npm.Update = append(p.npm.Update, it.npm)
			default:
				p.npm.Install = append(p.npm.Install, it.npm)
			}
			continue
		}
		if it.src == srcCargo {
			switch {
			case remove:
				p.cargo.Remove = append(p.cargo.Remove, it.crate)
			case upgrade:
				p.cargo.Update = append(p.cargo.Update, it.crate)
			default:
				p.cargo.Install = append(p.cargo.Install, it.crate)
			}
			continue
		}
		if it.src == srcFlatpak {
			switch {
			case remove:
				p.fp.Remove = append(p.fp.Remove, it.app)
			case upgrade:
				p.fp.Update = append(p.fp.Update, it.app)
			default:
				p.fp.Install = append(p.fp.Install, it.app)
			}
			continue
		}
		switch {
		case remove:
			p.dnf.Remove = append(p.dnf.Remove, n)
		case upgrade:
			p.dnf.Upgrade = append(p.dnf.Upgrade, n)
		default:
			p.dnf.Install = append(p.dnf.Install, n)
		}
	}
	return p
}

func (s *selection) clear() {
	s.order, s.marked, s.items = nil, map[string]action{}, map[string]item{}
}

// marker is the glyph in front of a marked package: ● install, ✗ remove.
func marker(a action) string {
	switch a {
	case actInstall:
		return markStyle.Render("● ")
	case actRemove:
		return removeStyle.Render("✗ ")
	}
	return "  "
}

/* ---------- model ---------- */

type layout int

const (
	layoutSplit     layout = iota // results + search + info
	layoutNoPreview               // info hidden, results fill the screen (alt+p)
	layoutZoomInfo                // results hidden, info fills the screen (alt+z)
)

type model struct {
	width  int
	height int
	layout layout

	textInput textinput.Model
	list      results
	sel       *selection

	focusSel  bool // the selected pane has the cursor (alt+l / alt+h)
	selCursor int  // index into sel.order while focusSel

	filtering    bool                     // the sources screen (alt+f) is open, see filter.go
	srcCursor    int                      // highlighted row there
	srcOff       [numSources]bool         // sources a search skips
	srcOffBefore [numSources]bool         // srcOff when the screen opened, to tell if it changed
	srcStatus    [numSources]sourceStatus // installed or not, with versions

	lastQuery    string             // query the current/pending search is for
	descriptions bool               // alt+s: search descriptions too, not only names
	cursorMoved  bool               // the user moved in the results since the search started
	searchID     int                // bumps on every query change, stale results are dropped
	noResults    bool               // last finished search found nothing
	srcErr       [numSources]error  // why a source has no answer to it
	perSrc       [numSources][]item // this search's results, per source
	cache        *searchCache       // earlier answers, see searchcache.go
	pending      int                // sources that haven't answered yet

	current    string // package the info pane is showing / loading
	info       string
	infoErr    error
	infoOffset int           // scroll position inside the info pane
	infoSel    infoSelection // mouse-dragged text in the info pane, see infosel.go
	vulnOffset int           // scroll position of the vulnerabilities beside it, see vulnpane.go
	vulnSel    infoSelection // mouse-dragged text in them, see vulncopy.go
	bar        dragBar       // the scrollbar being dragged, see scrollbar.go
	clicked    lastClick     // the last package clicked, see click.go
	vulnZoom   bool          // alt+w: the vulnerabilities fill the screen

	inst installedState // the installed screen (alt+i), see installed.go

	helping    bool // the key help (f1) is up, see help.go
	helpOffset int  // its scroll position

	reviewing bool   // the review screen is up (enter), see review.go
	rv        review // what it shows
	reviewID  int    // bumps per review, stale dnf results are dropped
	apply     apply  // the plan being carried out, see apply.go
	flash     string // one-off message on the bottom border, e.g. "✓ installed"
}

/* ---------- messages ---------- */

type searchTickMsg struct {
	id    int
	query string
}

/* ---------- setup ---------- */

func initialModel() model {
	ti := textinput.New()
	ti.Placeholder = searchPlaceholder(false)
	ti.Focus()
	ti.CharLimit = 100
	ti.SetWidth(50)

	sel := newSelection()

	return model{
		textInput: ti,
		sel:       sel,
		cache:     newSearchCache(),
		srcOff:    loadSourcesOff(),
	}
}

func searchPlaceholder(descriptions bool) string {
	if descriptions {
		return "Search names and descriptions..."
	}
	return "Search packages..."
}

func (m model) Init() tea.Cmd {
	// and in the background: is anything installed a known attack?
	return tea.Batch(textinput.Blink, checkSources(), loadInstalled(m.inst.id, watched...))
}

/* ---------- commands ---------- */

// startSearch clears the previous results and asks every source that is
// turned on; what the cache knows shows at once, and only sources without
// a fresh answer are asked (see searchcache.go).
func (m *model) startSearch(id int, query string) tea.Cmd {
	m.perSrc = [numSources][]item{}
	m.srcErr = [numSources]error{}
	m.pending = 0
	m.cursorMoved = false
	if m.sourcesOn() == 0 { // every source turned off (alt+f)
		m.list.setItems(nil)
		m.noResults = true
		return nil
	}
	var run [numSources]bool
	cached := false
	for s := range numSources {
		if m.srcOff[s] {
			continue
		}
		items, fresh, ok := m.cache.get(cacheKey{s, query, m.descriptions})
		if ok {
			m.perSrc[s], cached = items, true
		}
		if !fresh {
			run[s] = true
			m.pending++
		}
	}
	var cmds []tea.Cmd
	if cached {
		cmds = append(cmds, m.showResults())
	}
	if m.pending > 0 {
		cmds = append(cmds, searchAll(id, query, m.descriptions, run))
	}
	return tea.Batch(cmds...)
}

// showResults merges what the sources have answered so far into the list.
func (m *model) showResults() tea.Cmd {
	items := mergeResults(m.perSrc, m.lastQuery, m.descriptions)

	// while the installed screen is up the search list is put away;
	// it is kept up to date there
	list, noResults, moved := &m.list, &m.noResults, m.cursorMoved
	if m.inst.on {
		list, noResults, moved = &m.inst.saved.list, &m.inst.saved.noResults, m.inst.saved.cursorMoved
	}
	*noResults = len(items) == 0 && m.pending == 0

	// the cursor sits on the bottom row (best match, or "a" when
	// searching descriptions) until the user moves it; after that a
	// later source must not yank it away from what they are looking at
	prev, hadPrev := list.selected()
	list.setItems(items) // cursor on the bottom row
	if hadPrev && moved {
		for i, it := range items {
			if it.name == prev.name {
				list.selectIdx(i)
				break
			}
		}
	}
	if m.inst.on {
		return nil
	}
	return m.selectionChanged()
}

/* ---------- layout helpers ---------- */

// The frame is drawn as one table (see frame.go). Fixed rows: the top
// border, the separator above the search line, the search line itself and
// the bottom border, plus the separator below search when info is shown.

// rows of content in the results and info panes for the current layout;
// 0 means the pane is hidden.
func (m model) paneHeights() (results, info int) {
	h := m.height - m.bannerLines()
	switch m.layout {
	case layoutNoPreview:
		return max(h-4, 0), 0
	case layoutZoomInfo:
		return 0, max(h-4, 0)
	default:
		free := max(h-5, 0)
		results = max(free*2/5, 1)
		return results, max(free-results, 0)
	}
}

// inner widths of the results and selected panes; sel is 0 when hidden.
func (m model) paneWidths() (results, sel int) {
	selW := m.selectedWidth()
	if selW == 0 {
		return max(m.width-2, 0), 0
	}
	sel = selW - 2
	return max(m.width-3-sel, 0), sel
}

// lines available for info text
func (m model) infoLines() int {
	_, h := m.paneHeights()
	return max(h, 1)
}

func (m model) maxInfoOffset() int {
	return max(len(m.infoRows())-m.infoLines(), 0)
}

func (m *model) resize() {
	r, _ := m.paneHeights()
	w, _ := m.paneWidths()
	m.list.setSize(max(w-2, 1), r)
	m.textInput.SetWidth(max(m.width-6, 1))
	m.infoOffset = min(m.infoOffset, m.maxInfoOffset())
	m.clampSelCursor()
}

// highlighted is the package under whichever cursor has focus: the one in
// the selected pane, or the one in the results.
func (m model) highlighted() string {
	if m.focusSel && m.selCursor < len(m.sel.order) {
		return m.sel.order[m.selCursor]
	}
	if it, ok := m.list.selected(); ok {
		return it.name
	}
	return ""
}

// Call after anything that may move either cursor or change focus.
// Schedules (debounced) info loading for the newly highlighted package.
func (m *model) selectionChanged() tea.Cmd {
	pkg := m.highlighted()
	if pkg == "" {
		m.current, m.info, m.infoErr, m.infoOffset = "", "", nil, 0
		return nil
	}
	if pkg == m.current {
		return nil
	}
	m.vulnOffset = 0
	m.current = pkg
	m.infoOffset = 0
	return tea.Tick(infoDelay, func(time.Time) tea.Msg { return infoTickMsg{pkg: pkg} })
}

func (m *model) toggleLayout(l layout) {
	if m.layout == l {
		m.layout = layoutSplit
	} else {
		m.layout = l
	}
	m.resize()
}

/* ---------- update ---------- */

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil

	case tea.KeyPressMsg:
		// Keystroke, not String: with the kitty keyboard protocol String()
		// gives "u" for alt+u (it prefers the key's text), so alt keys
		// would end up typed into the search box.
		key := msg.Keystroke()
		if m.apply.job != nil {
			return m.updateApply(msg, key)
		}
		m.flash = "" // any key clears the last message

		if m.helping {
			return m.updateHelp(key)
		}
		if isHelpKey(key) {
			m.helping, m.helpOffset = true, 0
			return m, nil
		}
		if m.filtering {
			return m.updateSources(key)
		}
		if m.reviewing {
			return m.updateReview(key)
		}

		if m.focusSel {
			if model, cmd, ok := m.updateSelFocus(key); ok {
				return model, cmd
			}
			switch key {
			case "ctrl+c", "alt+q", "enter", "alt+p", "alt+z", "f5", "alt+c", "pgup", "pgdown", "alt+pgup", "alt+pgdown":
				// handled below as usual, focus stays
			default:
				m.focusSel = false // typing goes back to results/search
			}
		}

		if m.inst.on {
			if model, cmd, ok := m.updateInstalled(msg, key); ok {
				return model, cmd
			}
		}

		if m.infoKey(key) {
			return m, nil
		}

		switch key {

		// quit without doing anything
		case "ctrl+c", "alt+q", "esc":
			return m, tea.Quit

		// dnf upgrade: the whole system
		case "f5":
			return m, m.systemUpdate()

		// what is installed, with the updates waiting
		case "alt+i":
			return m, m.openInstalled()

		// pick which package managers a search asks
		case "alt+f":
			return m, m.openSources()

		// move into the selected pane
		case "alt+l":
			if m.selectedWidth() > 0 && m.layout != layoutZoomInfo && len(m.sel.order) > 0 {
				m.focusSel = true
				m.selCursor = len(m.sel.order) - 1 // newest, next to the search box
				return m, m.selectionChanged()
			}
			return m, nil

		// review what the marked packages (or installing the highlighted
		// one, if none are marked) would do; y there applies it
		case "enter":
			if len(m.sel.order) > 0 {
				return m, m.startReview(m.sel.request())
			}
			if it, ok := m.list.selected(); ok {
				one := newSelection()
				one.toggle(it)
				return m, m.startReview(one.request())
			}
			return m, nil

		// mark for removal (installed packages only); again to unmark
		case "alt+x":
			it, ok := m.list.selected()
			if !ok {
				return m, nil
			}
			if it.status == dnf.NotInstalled && m.sel.marked[it.name] != actRemove {
				m.flash = dimStyle.Render(" not installed, nothing to remove ")
				return m, nil
			}
			m.sel.mark(it, actRemove)
			m.cursorMoved = true
			m.resize()
			return m, m.selectionChanged()

		// multi-select: mark, the cursor stays; shift+tab also moves down
		case "tab":
			if it, ok := m.list.selected(); ok {
				m.sel.toggle(it)
				m.cursorMoved = true
				m.resize() // the selected pane may have appeared/vanished
			}
			return m, m.selectionChanged()
		case "shift+tab":
			if it, ok := m.list.selected(); ok {
				m.sel.toggle(it)
				m.list.down()
				m.cursorMoved = true
				m.resize()
			}
			return m, m.selectionChanged()

		// search descriptions too (or names only again), and redo the
		// current search that way
		case "alt+s":
			m.descriptions = !m.descriptions
			m.textInput.Placeholder = searchPlaceholder(m.descriptions)
			if m.lastQuery == "" {
				return m, nil
			}
			m.searchID++
			return m, m.startSearch(m.searchID, m.lastQuery)

		// layouts
		case "alt+p": // hide/show the info pane, results take the space
			m.toggleLayout(layoutNoPreview)
			return m, nil
		case "alt+z": // zoom the info pane to (almost) full screen
			m.toggleLayout(layoutZoomInfo) // drops selected-pane focus
			return m, m.selectionChanged()

		// move in results
		case "alt+k", "up":
			m.list.up()
			m.cursorMoved = true
			return m, m.selectionChanged()
		case "alt+j", "down":
			m.list.down()
			m.cursorMoved = true
			return m, m.selectionChanged()
		case "alt+g": // top
			m.list.first()
			m.cursorMoved = true
			return m, m.selectionChanged()
		case "alt+G", "alt+shift+g", "shift+alt+g": // bottom
			m.list.last()
			m.cursorMoved = true
			return m, m.selectionChanged()
		}

		// everything else goes to the search box
		var cmd tea.Cmd
		m.textInput, cmd = m.textInput.Update(msg)

		q := strings.TrimSpace(m.textInput.Value())
		if q == m.lastQuery {
			return m, cmd
		}
		m.lastQuery = q
		m.searchID++

		if q == "" { // cleared the box -> clear everything
			m.noResults, m.srcErr = false, [numSources]error{}
			m.list.setItems(nil)
			return m, tea.Batch(cmd, m.selectionChanged())
		}

		id := m.searchID
		if m.cache.allFresh(q, m.descriptions, m.srcOff) { // nothing to wait for
			return m, tea.Batch(cmd, m.startSearch(id, q))
		}
		return m, tea.Batch(cmd, tea.Tick(searchDelay, func(time.Time) tea.Msg {
			return searchTickMsg{id: id, query: q}
		}))

	case sourcesCheckedMsg:
		m.srcStatus = msg
		return m, nil

	case tea.PasteMsg:
		if m.apply.job != nil { // a password, from a password manager
			if m.apply.snap.Prompt != nil {
				m.apply.typed(msg.Content)
			}
			return m, nil
		}

	case applyTickMsg:
		return m.applyTicked(msg)

	case tea.MouseWheelMsg:
		if m.apply.job != nil {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.scrollOutput(-3)
			case tea.MouseWheelDown:
				m.scrollOutput(3)
			}
			return m, nil
		}
		if m.helping {
			step := 1
			if msg.Button == tea.MouseWheelUp {
				step = -1
			}
			m.helpOffset = min(max(m.helpOffset+step, 0), m.maxHelpOffset())
			return m, nil
		}
		if m.filtering {
			return m, nil
		}
		return m.wheel(msg)

	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg:
		return m.mouse(msg.(tea.MouseMsg))

	case searchTickMsg:
		if msg.id != m.searchID { // user kept typing
			return m, nil
		}
		return m, m.startSearch(msg.id, msg.query)

	case searchResultMsg:
		if msg.err == nil { // kept even when the user typed on: they may come back to it
			m.cache.put(cacheKey{msg.src, msg.query, msg.descriptions}, msg.items)
		}
		if msg.id != m.searchID { // stale result
			return m, nil
		}
		if msg.err == nil || m.perSrc[msg.src] == nil { // an error doesn't wipe a cached answer
			m.perSrc[msg.src] = msg.items
		}
		m.pending--
		m.srcErr[msg.src] = msg.err
		return m, m.showResults()

	case installedMsg:
		return m.installedDone(msg)

	case resolveResultMsg:
		if !m.reviewing || msg.id != m.rv.id { // left the review already
			return m, nil
		}
		m.rv.loading = false
		m.rv.tx, m.rv.err = msg.tx, msg.err
		m.rv.ftx, m.rv.ferr = msg.ftx, msg.ferr
		m.rv.ctx, m.rv.cerr = msg.ctx, msg.cerr
		m.rv.ntx, m.rv.nerr = msg.ntx, msg.nerr
		m.rv.utx, m.rv.uerr = msg.utx, msg.uerr
		m.rv.ptx, m.rv.perr = msg.ptx, msg.perr
		m.rv.gtx, m.rv.gerr = msg.gtx, msg.gerr
		return m, nil

	case safetyMsg:
		if m.reviewing && msg.id == m.rv.id {
			m.rv.safe = msg.safety
		}
		return m, nil

	case infoTickMsg:
		if msg.pkg != m.current { // cursor already moved on
			return m, nil
		}
		it, ok := m.itemOf(msg.pkg)
		if !ok {
			return m, nil
		}
		return m, infoPackage(it)

	case infoResultMsg:
		if msg.pkg != m.current {
			return m, nil
		}
		m.info = msg.info
		m.infoErr = msg.err
		m.infoOffset = 0
		return m, nil

	case vulnMsg:
		return m.vulnDone(msg)
	}

	// blink etc.
	var cmd tea.Cmd
	m.textInput, cmd = m.textInput.Update(msg)
	return m, cmd
}

// updateSelFocus handles keys while the selected pane has focus. ok is
// false for keys it leaves to the normal handling: enter, layouts, info
// scrolling, and anything typed (which also takes focus back to the results).
func (m model) updateSelFocus(key string) (tea.Model, tea.Cmd, bool) {
	switch key {
	case "esc", "alt+h": // back to the results
		m.focusSel = false
		return m, m.selectionChanged(), true

	case "tab": // unmark; the cursor lands on the next one down
		if m.selCursor < len(m.sel.order) {
			m.sel.unmark(m.sel.order[m.selCursor])
		}
		m.resize() // the pane may vanish, which also drops focus
		return m, m.selectionChanged(), true
	case "alt+x": // flip between install and remove
		if m.selCursor < len(m.sel.order) {
			n := m.sel.order[m.selCursor]
			if m.sel.marked[n] == actRemove {
				m.sel.marked[n] = actInstall
			} else if m.sel.items[n].status != dnf.NotInstalled {
				m.sel.marked[n] = actRemove
			} else {
				m.flash = dimStyle.Render(" not installed, nothing to remove ")
			}
		}
		return m, nil, true
	case "shift+tab": // unmark and move up
		if m.selCursor < len(m.sel.order) {
			m.sel.unmark(m.sel.order[m.selCursor])
			m.selCursor--
		}
		m.resize()
		return m, m.selectionChanged(), true

	case "alt+k", "up":
		m.selCursor = max(m.selCursor-1, 0)
		return m, m.selectionChanged(), true
	case "alt+j", "down":
		m.selCursor = min(m.selCursor+1, len(m.sel.order)-1)
		return m, m.selectionChanged(), true
	case "alt+g":
		m.selCursor = 0
		return m, m.selectionChanged(), true
	case "alt+G", "alt+shift+g", "shift+alt+g":
		m.selCursor = len(m.sel.order) - 1
		return m, m.selectionChanged(), true
	}
	return m, nil, false
}

/* ---------- mouse wheel ---------- */

// wheel scrolls by exactly one row per wheel event (without this the
// terminal turns each notch into several arrow keys). While the selected
// pane has focus (alt+l) it gets every wheel event, wherever the mouse
// is, and nothing else moves; otherwise whatever is under the mouse
// scrolls: the results (moving the cursor, like the arrow keys) or the
// info pane. The review screen scrolls as a whole.
func (m model) wheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	var step int
	switch msg.Button {
	case tea.MouseWheelUp:
		step = -1
	case tea.MouseWheelDown:
		step = 1
	default:
		return m, nil // sideways scrolling
	}

	if m.reviewing {
		m.rv.offset = min(max(m.rv.offset+step, 0), m.maxReviewOffset())
		return m, nil
	}

	if m.focusSel {
		m.selCursor = min(max(m.selCursor+step, 0), max(len(m.sel.order)-1, 0))
		return m, m.selectionChanged()
	}

	resultsH, infoH := m.paneHeights()
	resW, selW := m.paneWidths()
	infoTop := m.infoTop()
	msg.Y -= m.bannerLines() // frame rows start below the banner
	infoTop -= m.bannerLines()
	inResults := resultsH > 0 && msg.Y >= 1 && msg.Y <= resultsH
	inInfo := infoH > 0 && msg.Y >= infoTop && msg.Y < infoTop+infoH
	inSel := inResults && selW > 0 && msg.X >= resW+2

	switch {
	case inInfo:
		// the vulnerabilities side scrolls on its own (see vulnpane.go)
		if vw := m.vulnPaneWidth(); vw > 0 && msg.X >= m.width-1-vw {
			m.scrollVulns(step)
			return m, nil
		}
		m.scrollInfo(step)
		return m, nil
	case inSel:
		return m, nil // the selected pane only scrolls once focused (alt+l)
	case inResults:
		if step < 0 {
			m.list.up()
		} else {
			m.list.down()
		}
		m.cursorMoved = true
		return m, m.selectionChanged()
	}
	return m, nil
}

/* ---------- view ---------- */

// cut keeps long dnf lines from wrapping and pushing the layout around.
func cut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:max(w, 0)])
}

// searching: nothing found so far, and some sources are still to answer.
// The first flatpak search on a new system can take a good while.
func (m model) searching() bool {
	return !m.inst.on && m.lastQuery != "" && m.pending > 0 && len(m.list.items) == 0
}

// infoView returns the h content lines of the info pane, each w wide.
func (m model) infoView(w, h int) []string {
	switch {
	case m.searching():
		return fitLines(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, dimStyle.Render("searching…")), w, h)
	case m.lastQuery != "" && m.noResults:
		says := []string{brandStyle.Render(cut(fmt.Sprintf("no package found for %q", m.lastQuery), w))}
		if names := m.unanswered(); len(names) > 0 && !m.inst.on {
			why := "no answer from " + strings.Join(names, ", ") + ": no network?"
			if len(names) == 1 && errors.Is(m.srcErr[srcFlatpak], flatpak.ErrNoCatalogue) {
				why = flatpak.ErrNoCatalogue.Error()
			}
			says = append(says, strings.Split(lipgloss.Wrap(errStyle.Render(why), w, ""), "\n")...)
		}
		return fitLines(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, bishopSays(w, h, says...)), w, h)
	case m.infoErr != nil:
		return fitLines(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center,
			bishopSays(w, h, brandStyle.Render("no information found for this package"))), w, h)
	}

	lines := m.infoLinesExpanded()
	rows := wrapInfo(lines, w-len(textIndent)-1)
	start := min(m.infoOffset, max(len(rows)-h, 0))
	shown := make([]string, min(h, len(rows)-start))

	// does the package being shown have an update waiting?
	update := false
	for _, it := range m.list.items {
		if it.name == m.current {
			update = it.status == dnf.Upgradable
			break
		}
	}

	for i := range shown {
		r := rows[start+i]
		s, ok := m.styleInfoRow(r, lines[r.line])
		if !ok {
			s = infoHeader(s, update)
		}
		shown[i] = textIndent + strings.Repeat(" ", r.pad) + s
	}
	return withBar(fitLines(strings.Join(shown, "\n"), w, h), w, start, len(rows))
}

// infoHeader colours dnf's section headers the same way as the list tags:
// green ✓ for what is installed, amber ↑ for the newer build when there
// is an update. Any other line is returned unchanged.
func infoHeader(line string, update bool) string {
	switch strings.TrimSpace(line) {
	case "Installed packages":
		return installedStyle.Render("✓ Installed packages")
	case "Available packages":
		if update {
			return updateStyle.Render("↑ Available packages")
		}
	}
	return line
}

// helpLabel is the key list drawn on the bottom border, btop style,
// exactly w cells wide: the keys hug the left ("tab select ─ alt+x remove
// ─ …"), f1 and esc hug the right, with messages and modes (flash,
// "updates only", "descriptions on") next to them. Keys that don't fit are
// dropped from the end of the left part.
func (m model) helpLabel(w int) string {
	type key struct{ key, action string }

	// the info pane's two layout keys say what they will do
	zoom, preview := key{"alt+z", "expand info"}, key{"alt+p", "hide info"}
	if m.layout == layoutZoomInfo {
		zoom = key{"alt+z", "shrink info"}
	}
	if m.layout == layoutNoPreview {
		preview = key{"alt+p", "show info"}
	}
	_, selW := m.paneWidths()

	left := []key{{"tab", "select"}, {"alt+x", "remove"}, {"f5", "update system"}, zoom, preview}
	esc := key{"esc", "quit"}
	switch {
	case m.focusSel:
		left = []key{{"tab", "deselect"}, {"alt+x", "remove / install"}, {"alt+h", "results"}}
		esc = key{"esc", "back"}
	case m.vulnZoom:
		left = []key{{"tab", "select"}, {"alt+x", "remove"}, {"alt+w", "shrink vulns"}, {"alt+c", "copy vulns"}, {"↑↓", "scroll"}}
	case m.layout == layoutZoomInfo:
		left = []key{{"tab", "select"}, {"alt+x", "remove"}, zoom}
	case m.inst.on:
		if _, v, ok := m.currentVulns(); ok && len(v) > 0 {
			left = append(left, key{"alt+w", "expand vulns"}, key{"alt+c", "copy vulns"})
		}
		left = append(left, key{"alt+a", "mark updates"}, key{"alt+u", "updates only"}, key{"alt+v", "vulnerable"},
			key{"alt+←→", "tabs"})
		if selW > 0 {
			left = append(left, key{"alt+l", "selected"})
		}
		left = append(left, key{"alt+r", "reload"})
	default:
		if selW > 0 {
			left = append(left, key{"alt+l", "selected"})
		}
		left = append(left, key{"alt+i", "installed"}, key{"alt+f", "sources"})
	}
	if m.inst.on {
		esc = key{"esc", "back"}
	}
	if len(m.sel.order) > 0 {
		left = append([]key{{"enter", "review"}}, left...)
	}
	render := func(k key) string { return " " + keyStyle.Render(k.key) + " " + hintStyle.Render(k.action) + " " }

	// right: messages and modes, then f1 and esc at the very end
	var notes []string
	if n := m.attackNote(); n != "" {
		notes = append(notes, n)
	}
	if m.flash != "" {
		notes = append(notes, m.flash)
	}
	if n := m.searchNote(); n != "" {
		notes = append(notes, n)
	}
	if m.inst.on && m.inst.updatesOnly {
		notes = append(notes, updateStyle.Reverse(true).Render(" updates only "))
	}
	if m.inst.on && m.inst.vulnOnly {
		notes = append(notes, removeStyle.Reverse(true).Render(" vulnerable only "))
	}
	if m.descriptions {
		notes = append(notes, cursorStyle.Reverse(true).Render(" descriptions on "))
	}
	// the selected pane shows the count on its own border; say it here
	// only when that pane is not on screen
	if selW == 0 || m.layout == layoutZoomInfo {
		if n := len(m.sel.order); n > 0 {
			notes = append(notes, countStyle.Render(fmt.Sprintf(" %d selected ", n)))
		}
	}
	right := render(key{"f1", "help"}) + hLine + render(esc)
	for i := len(notes) - 1; i >= 0; i-- { // the first note is kept longest
		if next := notes[i] + hLine + right; lipgloss.Width(next) < w {
			right = next
		}
	}

	// left: as many keys as fit, keeping at least one ─ before the right part
	room := w - lipgloss.Width(right) - 1
	label := ""
	for _, k := range left {
		next := render(k)
		if label != "" {
			next = label + hLine + next
		}
		if lipgloss.Width(next) > room {
			break
		}
		label = next
	}
	if lipgloss.Width(right) > w {
		return label
	}
	return label + strings.Repeat(hLine, max(w-lipgloss.Width(label)-lipgloss.Width(right), 0)) + right
}

func (m model) View() tea.View {
	if m.width < 4 || m.height < 4 { // no size yet, or no room to draw
		return tea.NewView("")
	}
	if m.apply.job != nil {
		view := tea.NewView(m.applyView())
		view.AltScreen = true
		view.MouseMode = tea.MouseModeCellMotion
		return view
	}
	if m.helping {
		view := tea.NewView(m.helpView())
		view.AltScreen = true
		view.MouseMode = tea.MouseModeCellMotion
		return view
	}
	if m.filtering {
		view := tea.NewView(m.sourcesView())
		view.AltScreen = true
		view.MouseMode = tea.MouseModeCellMotion
		return view
	}
	if m.reviewing {
		view := tea.NewView(m.reviewView())
		view.AltScreen = true
		view.MouseMode = tea.MouseModeCellMotion // wheel events (wheel) and info selection (mouse)
		return view
	}

	resultsH, infoH := m.paneHeights()
	resW, selW := m.paneWidths()
	full := m.width - 2 // inner width of a full-width row

	var lines []string

	// pixel-art title sitting on the top border, when there is room for it;
	// the plain label stands in otherwise
	brand := brand
	if m.bannerLines() > 0 {
		var above []string
		above, brand = m.bannerView()
		lines = append(lines, above...)
	}

	// the installed screen's tabs follow the brand
	if m.inst.on {
		w := full
		if selW > 0 && resultsH > 0 {
			w = resW
		}
		if tabs := m.installedTabs(w - lipgloss.Width(brand) - 3); tabs != "" {
			brand += hLine + tabs
		}
	}

	// results (+ selected) on top
	if resultsH > 0 {
		if selW > 0 {
			lines = append(lines, rule("┌", "┬", "┐", []int{resW, selW}, brand, m.selectedTitle()))
			list := m.list
			list.blurred = m.focusSel
			res := fitLines(m.listView(list, resW, resultsH), resW, resultsH)
			sel := fitLines(m.selectedView(selW, resultsH), selW, resultsH)
			for i := range res {
				lines = append(lines, row(res[i], sel[i]))
			}
			lines = append(lines, rule("├", "┴", "┤", []int{resW, selW}))
		} else {
			lines = append(lines, rule("┌", "", "┐", []int{full}, brand))
			for _, l := range fitLines(m.listView(m.list, full, resultsH), full, resultsH) {
				lines = append(lines, row(l))
			}
			lines = append(lines, rule("├", "", "┤", []int{full}))
		}
	} else {
		lines = append(lines, rule("┌", "", "┐", []int{full}, brand))
	}

	// search
	lines = append(lines, row(fit(m.textInput.View(), full))) // prompt hugs the left border

	// info, with the vulnerabilities beside it on the installed screen
	if infoH > 0 {
		lines = append(lines, m.infoRule(full))
		for _, l := range m.infoPaneView(full, infoH) {
			lines = append(lines, row(l))
		}
	}

	// bottom border carries the key help
	lines = append(lines, rule("└", "", "┘", []int{full}, m.helpLabel(full-2)))

	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion // wheel events (wheel) and info selection (mouse)
	return view
}

// listView draws the results pane: the list, or on the installed screen
// a word on why it is empty.
func (m model) listView(list results, w, h int) string {
	if m.inst.on && len(list.items) == 0 {
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, m.installedEmpty())
	}
	return list.view(m.sel)
}

/* ---------- entry ---------- */

// Run starts the TUI. Installing happens from inside it (enter, review,
// y), so there is nothing to hand back.
func Run() error {
	_, err := tea.NewProgram(initialModel()).Run()
	return err
}
