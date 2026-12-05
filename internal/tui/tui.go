package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/dnf"
)

// dnf is slow, so wait a moment after the last keystroke / cursor move
// before actually calling it. Tweak to taste.
const (
	searchDelay = 250 * time.Millisecond
	infoDelay   = 150 * time.Millisecond
)

const confusedCat = ` /\_/\
( o.o )  ?
 > ^ <`

var (
	accent      = lipgloss.Color("#26A269") // fzf-ish green for pointer & marks
	cursorStyle = lipgloss.NewStyle().Foreground(accent).Bold(true)
	markStyle   = lipgloss.NewStyle().Foreground(accent)
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#77767B"))
	countStyle  = lipgloss.NewStyle().Foreground(accent).Bold(true)
	keyStyle    = lipgloss.NewStyle().Foreground(accent)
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
	nameW  int               // name column width for the current results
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

	lastQuery    string // query the current/pending search is for
	descriptions bool   // alt+s: search descriptions too, not only names
	cursorMoved  bool   // the user moved in the results since the search started
	searchID     int    // bumps on every query change, stale results are dropped
	noResults    bool   // last finished search found nothing
	searchErr    error
	perSrc       [numSources][]item // this search's results, per source
	pending      int                // sources that haven't answered yet

	current    string // package the info pane is showing / loading
	info       string
	infoErr    error
	infoOffset int // scroll position inside the info pane

	reviewing bool   // the review screen is up (enter), see review.go
	rv        review // what it shows
	reviewID  int    // bumps per review, stale dnf results are dropped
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
	}
}

func searchPlaceholder(descriptions bool) string {
	if descriptions {
		return "Search names and descriptions..."
	}
	return "Search packages..."
}

func (m model) Init() tea.Cmd {
	return textinput.Blink
}

/* ---------- commands ---------- */

// startSearch clears the previous results and asks every source.
func (m *model) startSearch(id int, query string) tea.Cmd {
	m.perSrc = [numSources][]item{}
	m.pending = int(numSources)
	m.cursorMoved = false
	return searchAll(id, query, m.descriptions)
}

/* ---------- layout helpers ---------- */

// The frame is drawn as one table (see frame.go). Fixed rows: the top
// border, the separator above the search line, the search line itself and
// the bottom border, plus the separator below search when info is shown.

// rows of content in the results and info panes for the current layout;
// 0 means the pane is hidden.
func (m model) paneHeights() (results, info int) {
	switch m.layout {
	case layoutNoPreview:
		return max(m.height-4, 0), 0
	case layoutZoomInfo:
		return 0, max(m.height-4, 0)
	default:
		free := max(m.height-5, 0)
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
	return max(len(strings.Split(m.info, "\n"))-m.infoLines(), 0)
}

func (m *model) resize() {
	r, _ := m.paneHeights()
	w, _ := m.paneWidths()
	m.list.setSize(max(w-2, 1), r)
	m.textInput.SetWidth(max(m.width-8, 1))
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
		m.flash = "" // any key clears the last message

		if m.reviewing {
			return m.updateReview(key)
		}

		if m.focusSel {
			if model, cmd, ok := m.updateSelFocus(key); ok {
				return model, cmd
			}
			switch key {
			case "ctrl+c", "alt+q", "enter", "alt+p", "alt+z":
				// handled below as usual, focus stays
			default:
				m.focusSel = false // typing goes back to results/search
			}
		}

		switch key {

		// quit without doing anything
		case "ctrl+c", "alt+q", "esc":
			return m, tea.Quit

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
			m.list.up() // like tab
			m.cursorMoved = true
			m.resize()
			return m, m.selectionChanged()

		// multi-select (fzf style): mark and move on
		case "tab":
			if it, ok := m.list.selected(); ok {
				m.sel.toggle(it)
				m.list.up() // away from the prompt, like fzf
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
			m.noResults, m.searchErr = false, nil
			m.list.setItems(nil)
			return m, tea.Batch(cmd, m.selectionChanged())
		}

		id := m.searchID
		return m, tea.Batch(cmd, tea.Tick(searchDelay, func(time.Time) tea.Msg {
			return searchTickMsg{id: id, query: q}
		}))

	case tea.MouseWheelMsg:
		return m.wheel(msg)

	case searchTickMsg:
		if msg.id != m.searchID { // user kept typing
			return m, nil
		}
		return m, m.startSearch(msg.id, msg.query)

	case searchResultMsg:
		if msg.id != m.searchID { // stale result
			return m, nil
		}
		m.perSrc[msg.src] = msg.items
		m.pending--
		if msg.src == srcDnf {
			m.searchErr = msg.err
		}
		items := mergeResults(m.perSrc, m.lastQuery, m.descriptions)
		m.sel.nameW = 0
		for _, it := range items {
			m.sel.nameW = max(m.sel.nameW, lipgloss.Width(it.label()))
		}
		m.noResults = len(items) == 0 && m.pending == 0

		// the cursor sits on the bottom row (best match, or "a" when
		// searching descriptions) until the user moves it; after that a
		// later source must not yank it away from what they are looking at
		prev, hadPrev := m.list.selected()
		m.list.setItems(items) // cursor on the bottom row
		if hadPrev && m.cursorMoved {
			for i, it := range items {
				if it.name == prev.name {
					m.list.selectIdx(i)
					break
				}
			}
		}
		return m, m.selectionChanged()

	case resolveResultMsg:
		if !m.reviewing || msg.id != m.rv.id { // left the review already
			return m, nil
		}
		m.rv.loading = false
		m.rv.tx, m.rv.err = msg.tx, msg.err
		m.rv.ftx, m.rv.ferr = msg.ftx, msg.ferr
		m.rv.ctx, m.rv.cerr = msg.ctx, msg.cerr
		return m, nil

	case installDoneMsg:
		return m.installDone(msg)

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
	// rows of the frame (see View): top border, results, separator,
	// search, separator, info
	inResults := resultsH > 0 && msg.Y >= 1 && msg.Y <= resultsH
	infoTop := resultsH + 4
	if resultsH == 0 {
		infoTop = 3
	}
	inInfo := infoH > 0 && msg.Y >= infoTop && msg.Y < infoTop+infoH
	inSel := inResults && selW > 0 && msg.X >= resW+2

	switch {
	case inInfo:
		m.infoOffset = min(max(m.infoOffset+step, 0), m.maxInfoOffset())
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

// infoView returns the h content lines of the info pane, each w wide.
func (m model) infoView(w, h int) []string {
	switch {
	case m.lastQuery != "" && m.noResults:
		return fitLines(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, confusedCat), w, h)
	case m.infoErr != nil: // dnf.Info returns its own art
		return fitLines(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, m.info), w, h)
	}

	lines := strings.Split(m.info, "\n")
	start := min(m.infoOffset, len(lines))
	end := min(start+h, len(lines))
	shown := lines[start:end]

	// does the package being shown have an update waiting?
	update := false
	for _, it := range m.list.items {
		if it.name == m.current {
			update = it.status == dnf.Upgradable
			break
		}
	}

	for i, l := range shown {
		l = cut(strings.ReplaceAll(l, "\t", "    "), w-len(textIndent)-1)
		shown[i] = textIndent + infoHeader(l, update)
	}
	return fitLines(strings.Join(shown, "\n"), w, h)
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

// helpLabel is the key list drawn on the bottom border, btop style:
// "─ tab select ─ enter install ─ …". Items that don't fit in w are dropped
// from the end.
func (m model) helpLabel(w int) string {
	type key struct{ key, action string }
	keys := []key{
		{"tab", "select"}, {"alt+x", "remove"}, {"enter", "review"}, {"alt+s", "descriptions"},
	}
	if _, selW := m.paneWidths(); selW > 0 {
		keys = append(keys, key{"alt+l", "selected"})
	}
	keys = append(keys, []key{{"alt+p", "preview"},
		{"alt+z", "zoom"}, {"esc", "quit"},
	}...)
	if m.focusSel {
		keys = []key{
			{"tab", "deselect"}, {"alt+x", "remove"}, {"alt+h", "back"}, {"enter", "review"},
			{"esc", "back"},
		}
	}
	if m.layout == layoutZoomInfo {
		keys = []key{
			{"alt+z", "back"}, {"tab", "select"},
			{"enter", "review"}, {"esc", "quit"},
		}
	}

	var items []string
	if m.flash != "" {
		items = append(items, m.flash)
	}
	if m.descriptions {
		items = append(items, cursorStyle.Reverse(true).Render(" descriptions on "))
	}
	// the selected pane shows the count on its own border; say it here
	// only when that pane is not on screen
	if _, selW := m.paneWidths(); selW == 0 || m.layout == layoutZoomInfo {
		if n := len(m.sel.order); n > 0 {
			items = append(items, countStyle.Render(fmt.Sprintf(" %d selected ", n)))
		}
	}
	for _, k := range keys {
		items = append(items, " "+keyStyle.Render(k.key)+" "+dimStyle.Render(k.action)+" ")
	}

	label := ""
	for _, it := range items {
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

func (m model) View() tea.View {
	if m.width < 4 || m.height < 4 { // no size yet, or no room to draw
		return tea.NewView("")
	}
	if m.reviewing {
		view := tea.NewView(m.reviewView())
		view.AltScreen = true
		view.MouseMode = tea.MouseModeCellMotion // wheel events, see wheel()
		return view
	}

	resultsH, infoH := m.paneHeights()
	resW, selW := m.paneWidths()
	full := m.width - 2 // inner width of a full-width row

	var lines []string

	// results (+ selected) on top
	if resultsH > 0 {
		if selW > 0 {
			lines = append(lines, rule("┌", "┬", "┐", []int{resW, selW}, brand, m.selectedTitle()))
			list := m.list
			list.blurred = m.focusSel
			res := fitLines(list.view(m.sel), resW, resultsH)
			sel := fitLines(m.selectedView(selW, resultsH), selW, resultsH)
			for i := range res {
				lines = append(lines, row(res[i], sel[i]))
			}
			lines = append(lines, rule("├", "┴", "┤", []int{resW, selW}))
		} else {
			lines = append(lines, rule("┌", "", "┐", []int{full}, brand))
			for _, l := range fitLines(m.list.view(m.sel), full, resultsH) {
				lines = append(lines, row(l))
			}
			lines = append(lines, rule("├", "", "┤", []int{full}))
		}
	} else {
		lines = append(lines, rule("┌", "", "┐", []int{full}, brand))
	}

	// search
	lines = append(lines, row(fit(textIndent+m.textInput.View(), full)))

	// info
	if infoH > 0 {
		lines = append(lines, rule("├", "", "┤", []int{full}))
		for _, l := range m.infoView(full, infoH) {
			lines = append(lines, row(l))
		}
	}

	// bottom border carries the key help
	lines = append(lines, rule("└", "", "┘", []int{full}, m.helpLabel(full-2)))

	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion // wheel events, see wheel()
	return view
}

/* ---------- entry ---------- */

// Run starts the TUI. Installing happens from inside it (enter, review,
// y), so there is nothing to hand back.
func Run() error {
	_, err := tea.NewProgram(initialModel()).Run()
	return err
}
