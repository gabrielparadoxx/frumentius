package tui

import (
	"fmt"
	//"log"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"charm.land/bubbles/v2/textinput"
)

type model struct{
	width int
	height int
	textInput textinput.Model
	err error
	quitting bool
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
		}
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
		Align(lipgloss.Center, lipgloss.Center)

	searchStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		//Height((m.height) / 12).
		PaddingLeft(1).
		PaddingRight(1).
		Align(lipgloss.Center, lipgloss.Center)
	
	infoStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(m.width - 2).
		Height((m.height) / 2).
		Align(lipgloss.Center, lipgloss.Center)	

	/*
	tui := tuiStyle.Render(
		resultStyle.Render("Results"),
		searchStyle.Render(m.textInput,View()),
		infoStyle.Render("Info"))
	*/

	searchbox := searchStyle.Render(m.textInput.View())

	content := lipgloss.JoinVertical(
	lipgloss.Top,
	resultStyle.Render("Results"),
	searchbox,
	infoStyle.Render("Info"),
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
