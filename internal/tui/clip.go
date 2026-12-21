package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Clipboard struct {
	Name        string
	copy, paste []string
	file        string
}

func DetectClipboard() Clipboard {
	if f := os.Getenv("GYM_CLIPBOARD_FILE"); f != "" {
		return Clipboard{Name: "file " + f, file: f}
	}
	have := func(bins ...string) bool {
		for _, b := range bins {
			if _, err := exec.LookPath(b); err != nil {
				return false
			}
		}
		return true
	}
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "" && have("wl-copy", "wl-paste"):
		return Clipboard{Name: "wl-copy", copy: []string{"wl-copy"}, paste: []string{"wl-paste", "--no-newline"}}
	case os.Getenv("DISPLAY") != "" && have("xclip"):
		return Clipboard{Name: "xclip", copy: []string{"xclip", "-selection", "clipboard"}, paste: []string{"xclip", "-selection", "clipboard", "-o"}}
	case os.Getenv("DISPLAY") != "" && have("xsel"):
		return Clipboard{Name: "xsel", copy: []string{"xsel", "--clipboard", "--input"}, paste: []string{"xsel", "--clipboard", "--output"}}
	case have("pbcopy", "pbpaste"):
		return Clipboard{Name: "pbcopy", copy: []string{"pbcopy"}, paste: []string{"pbpaste"}}
	}
	return Clipboard{}
}

func (c Clipboard) Copy(s string) error {
	if c.file != "" {
		return os.WriteFile(c.file, []byte(s), 0o600)
	}
	if c.Name == "" {
		return errors.New("no clipboard tool (install wl-clipboard, xclip or xsel)")
	}
	cmd := exec.Command(c.copy[0], c.copy[1:]...)
	cmd.Stdin = strings.NewReader(s)
	return cmd.Run()
}

func (c Clipboard) Paste() (string, error) {
	if c.file != "" {
		b, err := os.ReadFile(c.file)
		return string(b), err
	}
	if c.Name == "" {
		return "", errors.New("no clipboard tool (install wl-clipboard, xclip or xsel)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, c.paste[0], c.paste[1:]...).Output()
	if err != nil {
		return "", errors.New(c.Name + ": the clipboard has no text")
	}
	return string(out), nil
}
