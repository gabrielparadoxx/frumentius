package tui

import (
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

/* ---------- list item ---------- */

type item struct {
	line string // full line shown in the list
	name string // package name (name.arch) passed to dnf info
}

func (i item) Title() string       { return i.line }
func (i item) Description() string { return "" }
func (i item) FilterValue() string { return i.name }

/* ---------- model ---------- */

type model struct {
	width  int
	height int

	textInput textinput.Model
	list      list.Model

	lastQuery string // query the current/pending search is for
	searchID  int    // bumps on every query change, stale results are dropped
	noResults bool   // last finished search found nothing
	searchErr error

	selected   string // package the info pane is showing / loading
	info       string
	infoErr    error
	infoOffset int // scroll position inside the info pane

	quitting bool
}

/* ---------- messages ---------- */

type searchTickMsg struct {
	id    int
	query string
}

type searchResultMsg struct {
	id      int
	results []string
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

	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	delegate.SetSpacing(0)

	l := list.New(nil, delegate, 0, 0)
	l.SetShowTitle(false)
	l.SetFilteringEnabled(false) // we feed results ourselves
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)

	return model{
		textInput: ti,
		list:      l,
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

// parseResults turns raw dnf search lines into list items.
// Keeps lines whose first field looks like "name.arch" and skips headers
// like "==== Name Matched ====", "Matched fields: ...", "Last metadata ...".
func parseResults(lines []string) []list.Item {
	items := make([]list.Item, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasPrefix(f[0], "=") ||
			strings.HasSuffix(f[0], ":") || !strings.Contains(f[0], ".") {
			continue
		}
		items = append(items, item{line: l, name: f[0]})
	}
	return items
}

/* ---------- helpers ---------- */

func (m model) resultsHeight() int { return m.height / 3 }
func (m model) infoHeight() int    { return m.height / 2 }

// inner lines available for info text (minus border)
func (m model) infoLines() int {
	h := m.infoHeight() - 2
	if h < 1 {
		h = 1
	}
	return h
}

func (m model) maxInfoOffset() int {
	n := len(strings.Split(m.info, "\n")) - m.infoLines()
	if n < 0 {
		return 0
	}
	return n
}

// Call after anything that may move the list cursor.
// Schedules (debounced) info loading for the newly highlighted package.
func (m *model) selectionChanged() tea.Cmd {
	it, ok := m.list.SelectedItem().(item)
	if !ok {
		m.selected, m.info, m.infoErr, m.infoOffset = "", "", nil, 0
		return nil
	}
	if it.name == m.selected {
		return nil
	}
	m.selected = it.name
	m.infoOffset = 0
	pkg := it.name
	return tea.Tick(infoDelay, func(time.Time) tea.Msg { return infoTickMsg{pkg: pkg} })
}

/* ---------- update ---------- */

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.list.SetSize(m.width-4, m.resultsHeight()-2)
		m.textInput.SetWidth(m.width - 8)
		return m, nil

	case tea.KeyPressMsg:
		switch msg.String() {

		// quit
		case "ctrl+c", "alt+q", "esc":
			m.quitting = true
			return m, tea.Quit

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
			m.infoOffset -= m.infoLines() / 2
			if m.infoOffset < 0 {
				m.infoOffset = 0
			}
			return m, nil
		case "alt+d":
			m.infoOffset += m.infoLines() / 2
			if mx := m.maxInfoOffset(); m.infoOffset > mx {
				m.infoOffset = mx
			}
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
		items := parseResults(msg.results)
		m.searchErr = msg.err
		m.noResults = len(items) == 0
		setCmd := m.list.SetItems(items)
		m.list.Select(0)
		return m, tea.Batch(setCmd, m.selectionChanged())

	case infoTickMsg:
		if msg.pkg != m.selected { // cursor already moved on
			return m, nil
		}
		return m, infoPackage(msg.pkg)

	case infoResultMsg:
		if msg.pkg != m.selected {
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

func (m model) View() tea.View {
	if m.width == 0 { // no size yet
		return tea.NewView("")
	}

	resultStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height(m.resultsHeight())

	searchStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		PaddingLeft(1).
		PaddingRight(1)

	infoStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height(m.infoHeight()).
		Align(lipgloss.Left, lipgloss.Top)

	infoErrStyle := infoStyle.Align(lipgloss.Center, lipgloss.Center)

	var infoView string
	switch {
	case m.lastQuery != "" && m.noResults:
		infoView = infoErrStyle.Render(confusedCat)
	case m.infoErr != nil:
		infoView = infoErrStyle.Render(m.info) // dnf.Info returns its own art
	default:
		lines := strings.Split(m.info, "\n")
		start := m.infoOffset
		if start > len(lines) {
			start = len(lines)
		}
		end := start + m.infoLines()
		if end > len(lines) {
			end = len(lines)
		}
		infoView = infoStyle.Render(strings.Join(lines[start:end], "\n"))
	}

	content := lipgloss.JoinVertical(
		lipgloss.Left,
		resultStyle.Render(m.list.View()),
		searchStyle.Render(m.textInput.View()),
		infoView,
	)

	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

/* ---------- entry ---------- */

func Run() {
	p := tea.NewProgram(initialModel())
	if _, err := p.Run(); err != nil {
		println("Error:", err.Error())
	}
}
