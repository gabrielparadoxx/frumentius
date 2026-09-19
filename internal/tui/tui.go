package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type model struct{
	width int
	height int
}

func (m model) Init() tea.Cmd {
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = int(float64(msg.Width) * 1)    //Change here for better looking tui
		m.height = int(float64(msg.Height)* 1) //Change here for better looking tui

	case tea.KeyPressMsg:
		switch msg.String(){
		case "q":
			return m, tea.Quit // Quit
		}
		
	}

	return m, nil
}

func (m model) View() tea.View {

	tuiStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width).
		Height(m.height).
		Align(lipgloss.Center, lipgloss.Center)

	resultStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 3).
		Align(lipgloss.Center, lipgloss.Center)

	searchStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 12).
		Align(lipgloss.Center, lipgloss.Center)
	
	infoStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 2).
		Align(lipgloss.Center, lipgloss.Center)	

	tui := tuiStyle.Render(resultStyle.Render("TEST 3"), searchStyle.Render("Search"), infoStyle.Render("TEST 2"))

	content := lipgloss.JoinVertical(
	lipgloss.Top,
		tui,
	)

	view := tea.NewView(
		fmt.Sprintf(content),
	)

	view.AltScreen = true

	return view
}

func Run() {
	p := tea.NewProgram(model{})

	if _, err := p.Run(); err != nil {
		fmt.Println("Error:", err)
	}
}
