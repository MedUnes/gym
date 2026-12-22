package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/medunes/gym/internal/paths"
)

// A form is the place of the agent's arguments in the launcher's command line.
type form int

const (
	direct       form = iota // wrapper opencode run --agent gym
	afterTool                // wrapper opencode -- run --agent gym
	ownRun                   // wrapper opencode run run --agent gym
	afterCommand             // wrapper opencode run -- --agent gym
)

type tool struct {
	launcher []string
	bin, dir string
	form     form
	help     string
	version  string
}

const badValue = "gym-probe"

var (
	toolMu       sync.Mutex
	tools        = map[string]tool{}
	probeTimeout = 30 * time.Second
	errNoAnswer  = errors.New("no answer")
	runUsage     = regexp.MustCompile(`(?m)\brun( \[flags\])? \[<?message\.+>?\]\s*$`)
	badFlag      = regexp.MustCompile(`(?m)Unrecognized flag: --` + badValue + ` in command \S+ models|^opencode models \[provider\]\s*$`)
	namedVersion = regexp.MustCompile(`(?i)\bopencode\s+v?(\d+\.\d+\.\d+)`)
	bareVersion  = regexp.MustCompile(`(?m)^\s*v?(\d+\.\d+\.\d+)\S*\s*$`)
)

// SetupError says that gym cannot start the agent. Detail shows each attempt.
type SetupError struct{ Msg, Detail string }

func (e *SetupError) Error() string { return e.Msg }

func DetailPath() string { return filepath.Join(paths.Gym(), "agent-check.log") }

type attempt struct {
	line, stdout, stderr string
	err                  error
}

func (a attempt) text() string { return ansi.Strip(a.stdout + "\n" + a.stderr) }

func (a attempt) String() string {
	var b strings.Builder
	result := "exit status 0"
	if a.err != nil {
		result = a.err.Error()
	}
	fmt.Fprintf(&b, "$ %s\n%s\n", a.line, result)
	for _, s := range []struct{ name, text string }{{"stdout", a.stdout}, {"stderr", a.stderr}} {
		lines := strings.Split(strings.TrimSpace(ansi.Strip(s.text)), "\n")
		if lines[0] == "" {
			fmt.Fprintf(&b, "%s: empty\n", s.name)
			continue
		}
		fmt.Fprintf(&b, "%s:\n", s.name)
		for i, l := range lines {
			if i == 20 {
				fmt.Fprintf(&b, "  … %d more lines\n", len(lines)-i)
				break
			}
			fmt.Fprintf(&b, "  %s\n", strings.TrimRight(l, " \r"))
		}
	}
	return b.String()
}

func setupError(tried []attempt, format string, args ...any) error {
	var b strings.Builder
	for i, a := range tried {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(a.String())
	}
	if len(tried) > 0 && paths.MkPrivate(paths.Gym()) == nil {
		_ = os.WriteFile(DetailPath(), []byte(b.String()), 0o600)
	}
	return &SetupError{Msg: fmt.Sprintf(format, args...), Detail: b.String()}
}

// A launcher that names the agent is the full command, up to the agent's arguments.
func (t tool) named() bool {
	for _, w := range strings.Fields(strings.Join(t.launcher, " ")) {
		if filepath.Base(w) == t.bin {
			return true
		}
	}
	return false
}

func (t tool) argv(args ...string) []string {
	out := append([]string{}, t.launcher...)
	if !t.named() {
		out = append(out, t.bin)
	}
	switch t.form {
	case afterTool:
		out = append(out, "--")
	case ownRun:
		out = append(out, "run")
	case afterCommand:
		if len(args) > 0 {
			out, args = append(out, args[0], "--"), args[1:]
		}
	}
	return append(out, args...)
}

func (t tool) cmd(ctx context.Context, args ...string) *exec.Cmd {
	argv := t.argv(args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = t.dir
	cmd.Stdin = strings.NewReader("")
	if len(t.launcher) > 0 {
		// SIGTERM lets the launcher stop its child. The child can still keep the pipes open.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 3 * time.Second
	}
	return cmd
}

func (t tool) has(flag string) bool {
	return regexp.MustCompile(`(?m)^\s*(-\w, *)?` + regexp.QuoteMeta(flag)).MatchString(t.help)
}

// The words that the user typed, without the shell that runs an alias.
func (t tool) line(args ...string) string {
	if l := t.launcher; len(l) > 2 && l[1] == "-ic" {
		t.launcher = strings.Fields(strings.TrimSuffix(strings.TrimSuffix(l[2], ` "$@"`), " $argv"))
	}
	if len(t.launcher) == 0 {
		t.bin = filepath.Base(t.bin)
	}
	return strings.Join(t.argv(args...), " ")
}

func (t tool) try(ctx context.Context, args ...string) attempt {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var out, errs bytes.Buffer
	cmd := t.cmd(ctx, args...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		err = fmt.Errorf("%w in %s", errNoAnswer, probeTimeout)
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.Is(err, exec.ErrWaitDelay):
		err = nil
	}
	return attempt{t.line(args...), out.String(), errs.String(), err}
}

func findTool(launcher []string, bin, dir string, probe func(*tool) error) (tool, error) {
	t := tool{launcher: launcher, bin: bin, dir: dir}
	if len(launcher) == 0 {
		p, err := exec.LookPath(bin)
		if err != nil {
			return t, setupError(nil, "%s is not on PATH", bin)
		}
		t.bin = p
	}
	key := strings.Join(t.argv(), "\x00")
	toolMu.Lock()
	defer toolMu.Unlock()
	if known, ok := tools[key]; ok {
		return known, nil
	}
	if err := probe(&t); err != nil {
		return t, err
	}
	tools[key] = t
	return t, nil
}

func (t tool) forms(all ...form) []form {
	if len(t.launcher) == 0 || t.named() {
		return []form{direct}
	}
	return append([]form{direct}, all...)
}

func (t *tool) noAnswer(tried []attempt) error {
	name := strings.Fields(tried[0].line)[0]
	var exit *exec.ExitError
	for _, a := range tried {
		if a.err == nil || errors.As(a.err, &exit) {
			if len(t.launcher) == 0 {
				return setupError(tried, "`%s` does not show the help of opencode", a.line)
			}
			return setupError(tried, "%s does not pass `run` to opencode", name)
		}
	}
	return setupError(tried, "%s does not start: %v", name, tried[0].err)
}

func findOpencode(ctx context.Context, launcher []string) (tool, error) {
	dir, err := opencodeWorkdir()
	if err != nil {
		return tool{}, err
	}
	return findTool(launcher, "opencode", dir, func(t *tool) error {
		// Launchers answer --help themselves. For a bad --format value, opencode shows the
		// same help and starts no agent.
		probe := []string{"run", "--format", badValue}
		if len(launcher) == 0 {
			probe = []string{"run", "--help"}
		}
		var tried []attempt
		for _, f := range t.forms(afterTool, ownRun, afterCommand) {
			t.form = f
			if f != direct {
				// If an extra word reaches opencode, run takes it as a message and can start an agent.
				// Test the form first with a command that has no message.
				a := t.try(ctx, "models", "--"+badValue)
				if tried = append(tried, a); !badFlag.MatchString(a.text()) {
					continue
				}
			}
			a := t.try(ctx, probe...)
			if tried = append(tried, a); ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(a.err, errNoAnswer) {
				break
			}
			if !runUsage.MatchString(a.text()) {
				continue
			}
			t.help = a.text()
			t.readVersion(ctx)
			var lost []string
			for _, flag := range []string{"--agent", "--format"} {
				if !t.has(flag) {
					lost = append(lost, flag)
				}
			}
			if len(lost) > 0 {
				return setupError(tried, "%s has no %s, so gym cannot run it without tools",
					strings.TrimSpace("opencode "+t.version), strings.Join(lost, " and no "))
			}
			return nil
		}
		return t.noAnswer(tried)
	})
}

func (t *tool) readVersion(ctx context.Context) {
	plain := *t
	plain.form = direct
	for _, v := range []tool{plain, *t} {
		a := v.try(ctx, "--version")
		for _, out := range []string{a.stdout, a.stderr} {
			for _, re := range []*regexp.Regexp{namedVersion, bareVersion} {
				if all := re.FindAllStringSubmatch(ansi.Strip(out), -1); len(all) > 0 {
					t.version = all[len(all)-1][1]
					return
				}
			}
		}
		if t.form == direct {
			return
		}
	}
}

func (t tool) opencodeArgs(model string) []string {
	args := []string{"run"}
	// opencode 1.x shows its arguments as [message..], and 2.x as [<message...>].
	if strings.Contains(t.help, "[message..]") {
		args = append(args, "<<gym:call>>")
	}
	if t.has("--dir") {
		args = append(args, "--dir", t.dir)
	}
	args = append(args, "--agent", "gym", "--format", "json")
	if t.has("--title") {
		args = append(args, "--title", "gym")
	}
	if t.has("--archived") {
		args = append(args, "--archived")
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func OpencodeCommand(ctx context.Context, c Config) (version, line string, err error) {
	t, err := findOpencode(ctx, c.Launcher)
	if err != nil {
		return "", "", err
	}
	if len(c.Launcher) == 0 {
		t.bin = "opencode"
	}
	var q []string
	for _, a := range t.argv(t.opencodeArgs(c.Model)...) {
		q = append(q, shellQuote(a))
	}
	return t.version, "cd " + shellQuote(t.dir) + " && " + strings.Join(q, " "), nil
}

func findClaude(ctx context.Context, launcher []string) tool {
	t, err := findTool(launcher, "claude", "", func(t *tool) error {
		if len(launcher) > 0 {
			var tried []attempt
			for _, f := range t.forms(afterTool, ownRun) {
				t.form = f
				a := t.try(ctx, "--output-format", badValue)
				if tried = append(tried, a); strings.Contains(a.text(), "stream-json") {
					tried = nil
					break
				}
			}
			if tried != nil {
				return t.noAnswer(tried)
			}
		}
		t.help = t.try(ctx, "--help").text()
		return nil
	})
	// Without an answer, gym still runs claude, with the flags that every version has.
	if err != nil {
		return tool{launcher: launcher, bin: "claude"}
	}
	return t
}
