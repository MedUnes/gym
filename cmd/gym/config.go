package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/medunes/gym/internal/agent"
)

func cmdConfig(args []string) error {
	switch len(args) {
	case 0:
		lines, err := agent.ConfigLines()
		if err != nil {
			return err
		}
		for _, l := range lines {
			fmt.Println(l)
		}
		if _, err := os.Stat(agent.ConfigPath()); err != nil {
			fmt.Println("\nno config file yet: run `gym setup`, or `gym config KEY VALUE`")
		} else {
			fmt.Println("\nfile:", agent.ConfigPath())
		}
		return nil
	case 1:
		lines, err := agent.ConfigLines()
		if err != nil {
			return err
		}
		key, err := agent.CanonicalKey(args[0])
		if err != nil {
			return err
		}
		for _, l := range lines {
			if f := strings.Fields(l); len(f) > 0 && f[0] == key {
				fmt.Println(l)
			}
		}
		return nil
	}
	v, err := agent.SetConfig(args[0], strings.Join(args[1:], " "))
	if err != nil {
		return err
	}
	if v == "" {
		fmt.Printf("%s: back to its default\n", args[0])
	} else {
		fmt.Printf("%s = %s\n", args[0], v)
	}
	return nil
}

type asker struct{ in *bufio.Reader }

func (a asker) ask(q string) (string, error) {
	fmt.Print(q)
	line, err := a.in.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("setup cancelled")
	}
	return strings.TrimSpace(line), nil
}

func cmdSetup() error {
	if !isTTY() {
		return errors.New("gym setup asks questions; without a terminal use `gym config KEY VALUE`")
	}
	a := asker{bufio.NewReader(os.Stdin)}
	cur := agent.LoadConfig()
	raw, err := agent.RawConfig()
	if err != nil {
		return err
	}
	fmt.Println("gym setup: Enter keeps the value in [brackets].")

	var found []string
	for _, b := range []string{"claude", "opencode"} {
		if _, err := exec.LookPath(b); err == nil {
			found = append(found, b)
		}
	}
	def, _ := raw["agent"].(string)
	if def == "" {
		switch {
		case contains(found, "opencode"):
			def = "opencode"
		case len(found) > 0:
			def = found[0]
		default:
			def = "manual"
		}
	}
	for {
		ans, err := a.ask(fmt.Sprintf("\nagent [%s]  installed: %s · also: api (any OpenAI-compatible endpoint), manual (you paste prompts), cmd\n> ", def, orNone(strings.Join(found, ", "))))
		if err != nil {
			return err
		}
		if ans == "" {
			ans = def
		}
		if (ans == "claude" || ans == "opencode") && !contains(found, ans) && len(cur.Launcher) == 0 {
			l, err := a.ask(fmt.Sprintf("\n%s is not on PATH. If a wrapper starts it, enter the wrapper, for example: wrapper\n> ", ans))
			if err != nil {
				return err
			}
			if l != "" {
				if _, err := agent.SetConfig("launcher", l); err != nil {
					fmt.Println("  ", err)
					continue
				}
				cur.Launcher = agent.LoadConfig().Launcher
			}
		}
		if _, err := agent.SetConfig("agent", ans); err != nil {
			fmt.Println("  ", err)
			continue
		}
		cur.Agent = ans
		break
	}

	switch cur.Agent {
	case "api":
		ask := func(key, q, def string) error {
			for {
				ans, err := a.ask(fmt.Sprintf("\n%s [%s]\n> ", q, def))
				if err != nil {
					return err
				}
				if ans == "" {
					ans = def
				}
				if ans == "" {
					fmt.Println("   needed")
					continue
				}
				if _, err := agent.SetConfig(key, ans); err != nil {
					fmt.Println("  ", err)
					continue
				}
				return nil
			}
		}
		if err := ask("api_base", "endpoint URL, e.g. https://openrouter.ai/api/v1 or http://localhost:11434/v1", cur.APIBase); err != nil {
			return err
		}
		keyEnv := cur.APIKeyEnv
		if keyEnv == "" {
			keyEnv = agent.DefaultKeyEnv
		}
		if err := ask("api_key_env", "environment variable that holds the key (the key itself is never stored; local endpoints may need none)", keyEnv); err != nil {
			return err
		}
		if err := ask("model", "model name at that endpoint", cur.Model); err != nil {
			return err
		}
	case "opencode":
		if err := setupOpencodeModel(a, cur.Model); err != nil {
			return err
		}
	case "claude":
		for {
			shown := cur.Model
			if shown == "" {
				shown = "Claude Code's default"
			}
			ans, err := a.ask(fmt.Sprintf("\nmodel [%s]  e.g. opus, sonnet; \"default\" for Claude Code's own\n> ", shown))
			if err != nil {
				return err
			}
			if ans == "" {
				break
			}
			if _, err := agent.SetConfig("model", ans); err != nil {
				fmt.Println("  ", err)
				continue
			}
			break
		}
	}

	for {
		ans, err := a.ask(fmt.Sprintf("\nscan window when you name no sessions [%s]  e.g. 36h, 14d, 2w\n> ", cur.Since))
		if err != nil {
			return err
		}
		if ans == "" {
			break
		}
		if _, err := agent.SetConfig("since", ans); err != nil {
			fmt.Println("  ", err)
			continue
		}
		break
	}

	lines, err := agent.ConfigLines()
	if err != nil {
		return err
	}
	fmt.Println()
	for _, l := range lines[:3] {
		fmt.Println(l)
	}
	fmt.Println("\nsaved to", agent.ConfigPath(), "· change one later with `gym config KEY VALUE` · check it: `gym doctor --ping`")
	return nil
}

func setupOpencodeModel(a asker, current string) error {
	fmt.Println("\nreading `opencode models` …")
	list, err := agent.OpencodeModels(agent.LoadConfig().Launcher)
	if err != nil {
		fmt.Println("  ", err, "— keeping opencode's default model")
		return nil
	}
	shown := current
	if shown == "" {
		shown = "opencode's default"
	}
	for {
		ans, err := a.ask(fmt.Sprintf("model [%s]  %d available: type part of a name to search, \"default\" for opencode's own\n> ", shown, len(list)))
		if err != nil {
			return err
		}
		switch {
		case ans == "":
			return nil
		case ans == "default" || contains(list, ans):
			if _, err := agent.SetConfig("model", ans); err != nil {
				fmt.Println("  ", err)
				continue
			}
			return nil
		}
		m := agent.MatchModels(list, ans)
		if len(m) == 0 {
			fmt.Println("   no model matches", strconv.Quote(ans))
			continue
		}
		for i, x := range m {
			fmt.Printf("   %d. %s\n", i+1, x)
		}
		pick, err := a.ask("number (Enter to search again)\n> ")
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(pick)
		if err != nil || n < 1 || n > len(m) {
			continue
		}
		if _, err := agent.SetConfig("model", m[n-1]); err != nil {
			fmt.Println("  ", err)
			continue
		}
		return nil
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
