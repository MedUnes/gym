package ui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/pick"
	"github.com/medunes/gym/internal/tui"
)

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func send(t *testing.T, m Model, msgs ...tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, msg := range msgs {
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(Model)
	}
	return m, cmd
}

func TestModel(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("GYM_OPENCODE_DB", filepath.Join(t.TempDir(), "none.db"))
	t.Setenv("GYM_CLIPBOARD_FILE", filepath.Join(t.TempDir(), "clip"))
	app := pick.New(pick.Env{Ctx: context.Background(), Cfg: agent.LoadConfig(), Clip: tui.DetectClipboard(),
		Exports: []string{"../../testdata/claudeai/conversations.json"}})
	m := New(app)
	if m.Init() == nil {
		t.Fatal("Init starts the tick")
	}
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 24})
	v := m.View()
	if n := len(strings.Split(v, "\n")); n != 24 || !strings.Contains(v, "sessions") {
		t.Fatalf("view has %d lines:\n%s", n, v)
	}

	m, _ = send(t, m, runes("/"))
	if !m.editing {
		t.Fatal("/ opens the input")
	}
	m, _ = send(t, m, runes("l"), runes("e"), runes("a"), runes("s"), runes("e"))
	if _, val, _ := app.Input(); val != "lease" || !strings.Contains(m.View(), "filter: lease") {
		t.Fatalf("input %q\n%s", val, m.View())
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyBackspace})
	if _, val, _ := app.Input(); val != "leas" {
		t.Fatalf("backspace: %q", val)
	}
	m, _ = send(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.editing || !strings.Contains(m.View(), "filter: leas (1)") {
		t.Fatalf("enter keeps the filter:\n%s", m.View())
	}

	m, _ = send(t, m, tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown}, tea.KeyMsg{Type: tea.KeyEsc})
	if strings.Contains(m.View(), "filter:") {
		t.Fatal("esc clears the filter")
	}
	_, cmd := send(t, m, runes("q"))
	if cmd == nil {
		t.Fatal("q quits")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q returns tea.Quit")
	}
}

func TestConvert(t *testing.T) {
	for _, c := range []struct {
		msg  tea.KeyMsg
		want string
	}{
		{tea.KeyMsg{Type: tea.KeyUp}, "up"},
		{tea.KeyMsg{Type: tea.KeyPgDown}, "pgdn"},
		{tea.KeyMsg{Type: tea.KeyShiftTab}, "backtab"},
		{tea.KeyMsg{Type: tea.KeyCtrlC}, "ctrl-c"},
		{tea.KeyMsg{Type: tea.KeySpace}, "rune "},
		{tea.KeyMsg{Type: tea.KeyEnter}, "enter"},
		{runes("q"), "rune q"},
	} {
		k, ok := convert(c.msg)
		got := k.Name
		if k.Name == "rune" {
			got += " " + string(k.R)
			got = strings.Replace(got, "rune  ", "rune ", 1)
		}
		if !ok || got != c.want {
			t.Fatalf("%v → %q, want %q", c.msg, got, c.want)
		}
	}
}
