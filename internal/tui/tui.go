package tui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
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
)

/* ---------- list item ---------- */

type item struct {
	name string // package name (name.arch) passed to dnf info / install
	repo string // repo id it comes from
}

func (i item) FilterValue() string { return i.name }

/* ---------- list delegate ---------- */

// selection is shared (by pointer) between the model and the list delegate,
// so the delegate can draw marks without the list knowing about them.
// It survives new searches: search "htop", tab, search "btop", tab, enter.
type selection struct {
	order  []string        // marked packages in the order they were marked
	marked map[string]bool // fast lookup
	nameW  int             // name column width for the current results
}

func (s *selection) toggle(name string) {
	if s.marked[name] {
		delete(s.marked, name)
		for i, n := range s.order {
			if n == name {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
		return
	}
	s.marked[name] = true
	s.order = append(s.order, name)
}

type pkgDelegate struct{ sel *selection }

func (d pkgDelegate) Height() int                         { return 1 }
func (d pkgDelegate) Spacing() int                        { return 0 }
func (d pkgDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

// Render draws: "▌ ● name.arch          fedora "
func (d pkgDelegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
	it, ok := li.(item)
	if !ok {
		return
	}

	pointer, name := "  ", it.name
	if index == m.Index() {
		pointer = cursorStyle.Render("▌ ")
	}
	mark := "  "
	if d.sel.marked[it.name] {
		mark = markStyle.Render("● ")
	}

	badge := repoBadge(it.repo)
	nameW := min(d.sel.nameW, m.Width()-4-lipgloss.Width(badge)-1)
	if nameW < 1 {
		nameW = 1
	}
	if len(name) > nameW {
		name = name[:max(nameW-1, 0)] + "…"
	}
	pad := strings.Repeat(" ", max(nameW-lipgloss.Width(name), 0))
	if index == m.Index() {
		name = cursorStyle.Render(name)
	}

	fmt.Fprint(w, pointer+mark+name+pad+" "+badge)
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
	list      list.Model
	sel       *selection

	lastQuery string // query the current/pending search is for
	searchID  int    // bumps on every query change, stale results are dropped
	noResults bool   // last finished search found nothing
	searchErr error

	current    string // package the info pane is showing / loading
	info       string
	infoErr    error
	infoOffset int // scroll position inside the info pane

	chosen []string // packages to install, set when the user hits enter
}

/* ---------- messages ---------- */

type searchTickMsg struct {
	id    int
	query string
}

type searchResultMsg struct {
	id      int
	results []dnf.Package
	err     error
}

type infoTickMsg struct{ pkg string }

type infoResultMsg struct {
	pkg  string
	info string
	err  error
}

/* ---------- setup ---------- */

func initialModel() model {
	ti := textinput.New()
	ti.Placeholder = "Search packages..."
	ti.Focus()
	ti.CharLimit = 100
	ti.SetWidth(50)

	sel := &selection{marked: map[string]bool{}}

	l := list.New(nil, pkgDelegate{sel: sel}, 0, 0)
	l.SetShowTitle(false)
	l.SetFilteringEnabled(false) // we feed results ourselves
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)

	return model{
		textInput: ti,
		list:      l,
		sel:       sel,
	}
}

func (m model) Init() tea.Cmd {
	return textinput.Blink
}

/* ---------- commands ---------- */

func searchPackages(id int, query string) tea.Cmd {
	return func() tea.Msg {
		results, err := dnf.Search(query)
		return searchResultMsg{id: id, results: results, err: err}
	}
}

func infoPackage(pkg string) tea.Cmd {
	return func() tea.Msg {
		info, err := dnf.Info(pkg)
		return infoResultMsg{pkg: pkg, info: info, err: err}
	}
}

func toItems(pkgs []dnf.Package) ([]list.Item, int) {
	items := make([]list.Item, 0, len(pkgs))
	nameW := 0
	for _, p := range pkgs {
		items = append(items, item{name: p.Name, repo: p.Repo})
		nameW = max(nameW, len(p.Name))
	}
	return items, nameW
}

/* ---------- layout helpers ---------- */

const (
	searchHeight = 3 // bordered one-line input
	helpHeight   = 1
)

// heights of the results and info boxes (borders included) for the
// current layout; 0 means the box is hidden.
func (m model) paneHeights() (results, info int) {
	free := max(m.height-searchHeight-helpHeight, 0)
	switch m.layout {
	case layoutNoPreview:
		return free, 0
	case layoutZoomInfo:
		return 0, free
	default:
		results = max(free*2/5, 3)
		return results, max(free-results, 0)
	}
}

// inner lines available for info text (minus border)
func (m model) infoLines() int {
	_, h := m.paneHeights()
	return max(h-2, 1)
}

func (m model) maxInfoOffset() int {
	return max(len(strings.Split(m.info, "\n"))-m.infoLines(), 0)
}

func (m *model) resize() {
	r, _ := m.paneHeights()
	m.list.SetSize(max(m.width-4, 1), max(r-2, 0))
	m.textInput.SetWidth(max(m.width-8, 1))
	m.infoOffset = min(m.infoOffset, m.maxInfoOffset())
}

// Call after anything that may move the list cursor.
// Schedules (debounced) info loading for the newly highlighted package.
func (m *model) selectionChanged() tea.Cmd {
	it, ok := m.list.SelectedItem().(item)
	if !ok {
		m.current, m.info, m.infoErr, m.infoOffset = "", "", nil, 0
		return nil
	}
	if it.name == m.current {
		return nil
	}
	m.current = it.name
	m.infoOffset = 0
	pkg := it.name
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
		switch msg.String() {

		// quit without doing anything
		case "ctrl+c", "alt+q", "esc":
			return m, tea.Quit

		// install the marked packages, or the highlighted one if none marked
		case "enter":
			if len(m.sel.order) > 0 {
				m.chosen = append([]string(nil), m.sel.order...)
			} else if it, ok := m.list.SelectedItem().(item); ok {
				m.chosen = []string{it.name}
			} else {
				return m, nil
			}
			return m, tea.Quit

		// multi-select (fzf style): mark and move on
		case "tab":
			if it, ok := m.list.SelectedItem().(item); ok {
				m.sel.toggle(it.name)
				m.list.CursorDown()
			}
			return m, m.selectionChanged()
		case "shift+tab":
			if it, ok := m.list.SelectedItem().(item); ok {
				m.sel.toggle(it.name)
				m.list.CursorUp()
			}
			return m, m.selectionChanged()

		// layouts
		case "alt+p": // hide/show the info pane, results take the space
			m.toggleLayout(layoutNoPreview)
			return m, nil
		case "alt+z": // zoom the info pane to (almost) full screen
			m.toggleLayout(layoutZoomInfo)
			return m, nil

		// move in results
		case "alt+k", "up":
			m.list.CursorUp()
			return m, m.selectionChanged()
		case "alt+j", "down":
			m.list.CursorDown()
			return m, m.selectionChanged()
		case "alt+g": // top
			m.list.Select(0)
			return m, m.selectionChanged()
		case "alt+G", "alt+shift+g": // bottom
			if n := len(m.list.Items()); n > 0 {
				m.list.Select(n - 1)
			}
			return m, m.selectionChanged()

		// scroll the info pane (half page, like vim ctrl+u / ctrl+d)
		case "alt+u":
			m.infoOffset = max(m.infoOffset-m.infoLines()/2, 0)
			return m, nil
		case "alt+d":
			m.infoOffset = min(m.infoOffset+m.infoLines()/2, m.maxInfoOffset())
			return m, nil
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
			setCmd := m.list.SetItems(nil)
			return m, tea.Batch(cmd, setCmd, m.selectionChanged())
		}

		id := m.searchID
		return m, tea.Batch(cmd, tea.Tick(searchDelay, func(time.Time) tea.Msg {
			return searchTickMsg{id: id, query: q}
		}))

	case searchTickMsg:
		if msg.id != m.searchID { // user kept typing
			return m, nil
		}
		return m, searchPackages(msg.id, msg.query)

	case searchResultMsg:
		if msg.id != m.searchID { // stale result
			return m, nil
		}
		items, nameW := toItems(msg.results)
		m.sel.nameW = nameW
		m.searchErr = msg.err
		m.noResults = len(items) == 0
		setCmd := m.list.SetItems(items)
		m.list.Select(0)
		return m, tea.Batch(setCmd, m.selectionChanged())

	case infoTickMsg:
		if msg.pkg != m.current { // cursor already moved on
			return m, nil
		}
		return m, infoPackage(msg.pkg)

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

/* ---------- view ---------- */

// cut keeps long dnf lines from wrapping and pushing the layout around.
func cut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:max(w, 0)])
}

func (m model) infoView(h int) string {
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width).
		Height(h).
		PaddingLeft(1)
	centered := box.Align(lipgloss.Center, lipgloss.Center)

	switch {
	case m.lastQuery != "" && m.noResults:
		return centered.Render(confusedCat)
	case m.infoErr != nil:
		return centered.Render(m.info) // dnf.Info returns its own art
	}

	lines := strings.Split(m.info, "\n")
	start := min(m.infoOffset, len(lines))
	end := min(start+m.infoLines(), len(lines))
	shown := lines[start:end]
	for i, l := range shown {
		shown[i] = cut(strings.ReplaceAll(l, "\t", "    "), m.width-4)
	}
	return box.Render(strings.Join(shown, "\n"))
}

func (m model) helpView() string {
	keys := "tab select · enter install · alt+p preview · alt+z zoom · alt+u/d scroll · esc quit"
	if m.layout == layoutZoomInfo {
		keys = "alt+z back · alt+u/d scroll · tab select · enter install · esc quit"
	}
	count := ""
	if n := len(m.sel.order); n > 0 {
		count = countStyle.Render(fmt.Sprintf(" %d selected ·", n))
	}
	return count + dimStyle.Render(cut(" "+keys, m.width-lipgloss.Width(count)))
}

func (m model) View() tea.View {
	if m.width == 0 { // no size yet
		return tea.NewView("")
	}

	resultsH, infoH := m.paneHeights()

	resultStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width).
		Height(resultsH)

	searchStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width).
		PaddingLeft(1).
		PaddingRight(1)

	var parts []string
	if resultsH > 0 {
		parts = append(parts, resultStyle.Render(m.list.View()))
	}
	parts = append(parts, searchStyle.Render(m.textInput.View()))
	if infoH > 0 {
		parts = append(parts, m.infoView(infoH))
	}
	parts = append(parts, m.helpView())

	view := tea.NewView(lipgloss.JoinVertical(lipgloss.Left, parts...))
	view.AltScreen = true
	return view
}

/* ---------- entry ---------- */

// Run starts the TUI and returns the packages the user picked to install
// (empty if they quit with esc).
func Run() ([]string, error) {
	p := tea.NewProgram(initialModel())
	final, err := p.Run()
	if err != nil {
		return nil, err
	}
	if m, ok := final.(model); ok {
		return m.chosen, nil
	}
	return nil, nil
}
