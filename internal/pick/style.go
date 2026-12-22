package pick

import (
	"strings"

	"github.com/charmbracelet/bubbles/help"
	kbind "github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type lipglossStyle = lipgloss.Style

var (
	accent = lipgloss.AdaptiveColor{Light: "#5B3CC4", Dark: "#B4A0FF"}

	stBar    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#16121F"}).Background(accent)
	stHead   = lipgloss.NewStyle().Bold(true).Foreground(accent)
	stDim    = lipgloss.NewStyle().Faint(true)
	stCursor = lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#16121F", Dark: "#FFFFFF"}).
			Background(lipgloss.AdaptiveColor{Light: "#E2DAFF", Dark: "#3C3170"})
	stOK   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#2E7D32", Dark: "#7BD88F"})
	stBad  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#C62828", Dark: "#FF7B72"})
	stAsk  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#A35C00", Dark: "#FFC46B"})
	stBusy = lipgloss.NewStyle().Foreground(accent)

	kindColor = map[string]lipgloss.AdaptiveColor{
		"claude-code": {Light: "#B5501F", Dark: "#F0946C"},
		"claude.ai":   {Light: "#8A4FBF", Dark: "#D2A8FF"},
		"opencode":    {Light: "#1F6FB5", Dark: "#79C0FF"},
		"codex":       {Light: "#2E7D32", Dark: "#7BD88F"},
	}
)

func fit(s string, n int) string {
	if n <= 0 {
		return ""
	}
	s = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(s)
	if ansi.StringWidth(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", max(0, n-ansi.StringWidth(s)))
}

func listRow(cur bool, plain, styled string, w int) string {
	if cur {
		return stCursor.Render("›" + fit(ansi.Strip(plain), w-1))
	}
	return " " + fit(styled, w-1)
}

func kindBadge(k string, width int) string {
	t := fit(k, width)
	if c, ok := kindColor[k]; ok {
		return lipgloss.NewStyle().Foreground(c).Render(t)
	}
	return t
}

func kb(keys, desc string) kbind.Binding {
	return kbind.NewBinding(kbind.WithKeys(keys), kbind.WithHelp(keys, desc))
}

var (
	helpSessions = []kbind.Binding{kb("↑↓", "move"), kb("/", "filter"), kb("space", "select"), kb("⏎", "open or plan"), kb("n", "new scan"), kb("i", "import"), kb("s", "settings"), kb("q", "quit")}
	helpPlanErr  = []kbind.Binding{kb("esc", "back")}
	helpMap      = []kbind.Binding{kb("↑↓", "move"), kb("space", "tick"), kb("⏎", "write ticked labs"), kb("f", "focus"), kb("o", "open lab"), kb("esc", "back")}
	helpPlan     = []kbind.Binding{kb("↑↓", "choose"), kb("f", "focus"), kb("⏎", "start"), kb("esc", "back")}
	helpScan     = []kbind.Binding{kb("⏎", "copy prompt, then paste reply"), kb("c", "copy prompt"), kb("v", "paste reply"), kb("a", "agent does the rest"), kb("r", "rewrite GYM.md"), kb("esc", "back")}
	helpRunning  = []kbind.Binding{kb("esc", "stops the agent (finished steps are kept)")}
	helpView     = []kbind.Binding{kb("↑↓/pgup/pgdn", "scroll"), kb("tab", "next hidden part"), kb("⏎", "open or close it"), kb("esc", "back")}
	helpSettings = []kbind.Binding{kb("↑↓", "move"), kb("⏎", "edit"), kb("esc", "back")}
	helpInput    = []kbind.Binding{kb("⏎", "confirm"), kb("esc", "cancel")}
)

func helpLine(b []kbind.Binding, w int) string {
	h := help.New()
	h.Width = max(10, w-1)
	return " " + fit(h.ShortHelpView(b), w-1)
}
