package tui

import (
	"fmt"
	//"log"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"charm.land/bubbles/v2/textinput"
	"frumentius/internal/packages/dnf"
)

type model struct{
	width     int
	height    int
	textInput textinput.Model
	err       error
	quitting  bool
	results   []string
	info      string
	resultPos  int
}

type searchResultMsg struct{
	results   []string
	err       error
}

type infoResultMsg struct{
	info      string
	err       error
}

func initialModel() model {
	ti := textinput.New()

	ti.Placeholder = "Search packages..."
	ti.Focus()
	ti.CharLimit = 100
	ti.SetWidth(50)

	return model{
		textInput: ti,
	}
}

func (m model) Init() tea.Cmd {
	return textinput.Blink
}

func searchPackages(query string) tea.Cmd {
	return func() tea.Msg {
		results, err := dnf.Search(query)

		return searchResultMsg{
			results: results,
			err:     err,
		}
	}
}

func infoPackages(query string) tea.Cmd {
	return func() tea.Msg {
		info, err := dnf.Info(query)

		return infoResultMsg{
			info: info,
			err: err,
		}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	
	var cmd tea.Cmd
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = int(float64(msg.Width) * 1)    //Change here for better looking tui
		m.height = int(float64(msg.Height)* 1) //Change here for better looking tui

	case tea.KeyPressMsg:
		
		//fmt.Printf("KEY: %q\n", msg.String())

		switch msg.String(){
		
		case "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit // Quit

		case "up":
		if m.resultPos > 0 {
			m.resultPos--
		}

		case "down":
			visibleResults := (m.height / 3) - 2

		if m.resultPos+visibleResults < len(m.results) {
			m.resultPos++
			}

		case "enter":
		query := m.textInput.Value()
		if query != "" {
			return m, tea.Batch(
				searchPackages(query),
				infoPackages(query),
				)
			}
		}

	
		
	case searchResultMsg:
		m.results = msg.results
		m.err = msg.err

		visibleResults := (m.height / 3) - 2
		if visibleResults < 1 {
			visibleResults = 1
		}

		m.resultPos = len(m.results) - visibleResults

		if m.resultPos < 0 {
			m.resultPos = 0
		}
		
	case infoResultMsg:
		m.info = msg.info
		m.err = msg.err

	}

	m.textInput, cmd = m.textInput.Update(msg) //keyboard input for textInput

	return m, cmd
}

func (m model) View() tea.View {
	/*
	tuiStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width).
		Height(m.height).
		Align(lipgloss.Center, lipgloss.Center)
	*/
	resultStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 3).
		Align(lipgloss.Left, lipgloss.Bottom)

	searchStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		//Height((m.height) / 12).
		PaddingLeft(1).
		PaddingRight(1).
		Align(lipgloss.Left, lipgloss.Top)
	
	infoStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 2).
		Align(lipgloss.Left, lipgloss.Top)

	infoerrStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height(m.height / 2).
		Align(lipgloss.Center, lipgloss.Center)



	results := ""

	visibleResults := (m.height / 3) - 2

	if visibleResults < 1 {
		visibleResults = 1
	}

	start := m.resultPos
	end := start + visibleResults

	if start > len(m.results) {
		start = len(m.results)
	}

	if end > len(m.results) {
		end = len(m.results)
	}

	for _, result := range m.results[start:end] {
		results += result + "\n"
	}

	
	var infoView string

	if m.err != nil {
	infoView = infoerrStyle.Render(m.info)
	} else {
	infoView = infoStyle.Render(m.info)
	}

	searchbox := searchStyle.Render(m.textInput.View())

	content := lipgloss.JoinVertical(
	lipgloss.Top,
	resultStyle.Render(results),
	searchbox,
	infoView,
	)

	view := tea.NewView(
		fmt.Sprintf(content),
	)

	view.AltScreen = true

	return view
}

func Run() {
	p := tea.NewProgram(initialModel())

	if _, err := p.Run(); err != nil {
		fmt.Println("Error:", err)
	}
}
