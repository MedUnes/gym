package install

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/medunes/gym/internal/paths"
)

const opencodeCmd = `---
description: Turn your agent sessions into GYM.md practice sets (gym)
---
Follow the instructions below exactly. They come from the installed gym binary.

Arguments: $ARGUMENTS

!` + "`gym skill`" + `
`

const claudeCmd = `---
description: Turn your agent sessions into GYM.md practice sets (gym)
argument-hint: "[--since 14d | session ids]"
allowed-tools: Bash(gym:*)
---
Follow the instructions below exactly. They come from the installed gym binary.
If the block below is empty, run ` + "`gym skill`" + ` with the Bash tool and follow its output.

Arguments: $ARGUMENTS

!` + "`gym skill`" + `
`

type Target struct {
	Label, Path, Content string
}

func Targets() []Target {
	return []Target{
		{"opencode /gym", filepath.Join(paths.OpencodeConfig(), "commands", "gym.md"), opencodeCmd},
		{"claude /gym", filepath.Join(paths.ClaudeHome(), "commands", "gym.md"), claudeCmd},
	}
}

func (t Target) State() string {
	b, err := os.ReadFile(t.Path)
	switch {
	case err != nil:
		return "missing"
	case string(b) == t.Content:
		return "current"
	}
	return "differs"
}

func Install(w io.Writer) error {
	for _, t := range Targets() {
		st := t.State()
		if st == "current" {
			fmt.Fprintf(w, "ok       %s  %s\n", t.Label, t.Path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(t.Path), 0o755); err != nil {
			return err
		}
		if st == "differs" {
			bak := fmt.Sprintf("%s.bak-%d", t.Path, time.Now().Unix())
			if err := os.Rename(t.Path, bak); err != nil {
				return err
			}
			fmt.Fprintf(w, "backup   %s\n", bak)
		}
		if err := os.WriteFile(t.Path, []byte(t.Content), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote    %s  %s\n", t.Label, t.Path)
	}
	return nil
}

func Uninstall(w io.Writer) error {
	for _, t := range Targets() {
		switch t.State() {
		case "current":
			if err := os.Remove(t.Path); err != nil {
				return err
			}
			fmt.Fprintf(w, "removed  %s\n", t.Path)
		case "missing":
			fmt.Fprintf(w, "absent   %s\n", t.Path)
		default:
			fmt.Fprintf(w, "kept     %s (edited locally; remove it by hand)\n", t.Path)
		}
	}
	return nil
}
