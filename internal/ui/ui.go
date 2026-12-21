package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/medunes/gym/internal/pick"
	"github.com/medunes/gym/internal/tui"
)

var accent = lipgloss.AdaptiveColor{Light: "#5B3CC4", Dark: "#B4A0FF"}

type tickMsg struct{}

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

type Model struct {
	app     *pick.App
	w, h    int
	spin    spinner.Model
	in      textinput.Model
	editing bool
}

func New(app *pick.App) Model {
	s := spinner.New()
	s.Spinner = spinner.MiniDot
	s.Style = lipgloss.NewStyle().Foreground(accent)
	in := textinput.New()
	in.PromptStyle = lipgloss.NewStyle().Bold(true).Foreground(accent)
	return Model{app: app, spin: s, in: in}
}

func (m Model) Init() tea.Cmd { return tea.Batch(tick(), m.spin.Tick) }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		m.app.Tick()
		cmds = append(cmds, tick())
	case spinner.TickMsg:
		var c tea.Cmd
		m.spin, c = m.spin.Update(msg)
		cmds = append(cmds, c)
	case tea.MouseMsg:
		if msg.Action == tea.MouseActionPress {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				m.app.Key(tui.Key{Name: "up"})
			case tea.MouseButtonWheelDown:
				m.app.Key(tui.Key{Name: "down"})
			}
		}
	case tea.KeyMsg:
		if msg.String() == "ctrl+z" {
			return m, tea.Suspend
		}
		k, ok := convert(msg)
		switch {
		case m.editing && !(ok && passThrough(k)):
			var c tea.Cmd
			m.in, c = m.in.Update(msg)
			cmds = append(cmds, c)
			if _, v, open := m.app.Input(); open && v != m.in.Value() {
				m.app.SetInput(m.in.Value())
			}
		case ok:
			m.app.Key(k)
		}
	}
	cmds = append(cmds, m.syncInput())
	m.app.SetSpinner(m.spin.View())
	if m.app.Quit() {
		return m, tea.Quit
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) syncInput() tea.Cmd {
	label, value, open := m.app.Input()
	var c tea.Cmd
	switch {
	case open && !m.editing:
		m.in.Prompt = label
		m.in.SetValue(value)
		m.in.CursorEnd()
		c = m.in.Focus()
		m.editing = true
	case !open && m.editing:
		m.in.Blur()
		m.editing = false
	}
	if m.editing {
		m.in.Width = max(10, m.w-lipgloss.Width(m.in.Prompt)-3)
	}
	return c
}

func (m Model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	out := m.app.Render(m.w, m.h)
	if m.editing {
		lines := strings.Split(out, "\n")
		if len(lines) >= 2 {
			lines[len(lines)-2] = " " + m.in.View()
			out = strings.Join(lines, "\n")
		}
	}
	return out
}

func passThrough(k tui.Key) bool {
	switch k.Name {
	case "enter", "esc", "ctrl-c", "up", "down", "pgup", "pgdn":
		return true
	}
	return false
}

func convert(msg tea.KeyMsg) (tui.Key, bool) {
	switch s := msg.String(); s {
	case "up", "down", "left", "right", "enter", "esc", "tab", "home", "end", "backspace", "delete", "pgup":
		return tui.Key{Name: s}, true
	case "pgdown":
		return tui.Key{Name: "pgdn"}, true
	case "shift+tab":
		return tui.Key{Name: "backtab"}, true
	case "ctrl+c":
		return tui.Key{Name: "ctrl-c"}, true
	case " ":
		return tui.Key{Name: "rune", R: ' '}, true
	}
	if msg.Type == tea.KeySpace {
		return tui.Key{Name: "rune", R: ' '}, true
	}
	if msg.Type == tea.KeyRunes && !msg.Alt && !msg.Paste && len(msg.Runes) == 1 {
		return tui.Key{Name: "rune", R: msg.Runes[0]}, true
	}
	return tui.Key{}, false
}

// Call MarkdownStyle before Run: it asks the terminal for its background colour.
func MarkdownStyle() string {
	if lipgloss.HasDarkBackground() {
		return "dark"
	}
	return "light"
}

func Run(ctx context.Context, app *pick.App) error {
	p := tea.NewProgram(New(app), tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx))
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}
