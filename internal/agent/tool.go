package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type tool struct {
	launcher []string
	bin      string
	sep      bool
	help     string
	version  string
	major    int
}

var (
	toolMu       sync.Mutex
	tools        = map[string]tool{}
	probeTimeout = 30 * time.Second
	namedVersion = regexp.MustCompile(`(?i)\bopencode\s+v?((\d+)\.\d+\.\d+)`)
	bareVersion  = regexp.MustCompile(`(?m)^\s*v?((\d+)\.\d+\.\d+)\S*\s*$`)
)

func (t tool) argv(args ...string) []string {
	out := append(append([]string{}, t.launcher...), t.bin)
	if t.sep {
		out = append(out, "--")
	}
	return append(out, args...)
}

func (t tool) cmd(ctx context.Context, args ...string) *exec.Cmd {
	argv := t.argv(args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader("")
	if len(t.launcher) > 0 {
		// SIGTERM lets the launcher stop its child. The child can still keep the pipes open.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 3 * time.Second
	}
	return cmd
}

func (t tool) has(flag string) bool { return strings.Contains(t.help, flag) }

// The words that the user typed, without the shell that runs an alias.
func (t tool) line(args ...string) string {
	l := t.launcher
	if len(l) > 2 && l[1] == "-ic" {
		l = []string{strings.TrimSuffix(strings.TrimSuffix(l[2], ` "$@"`), " $argv")}
	}
	t.launcher, t.bin = l, filepath.Base(t.bin)
	return strings.Join(t.argv(args...), " ")
}

func (t tool) read(ctx context.Context, args ...string) (stdout, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var out, errs bytes.Buffer
	cmd := t.cmd(ctx, args...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		err = fmt.Errorf("no answer in %s", probeTimeout)
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.Is(err, exec.ErrWaitDelay):
		err = nil
	}
	if err != nil {
		err = fmt.Errorf("`%s`: %w", t.line(args...), err)
	}
	return out.String(), errs.String(), err
}

func findTool(ctx context.Context, launcher []string, bin string, help []string, flags ...string) (tool, error) {
	t := tool{launcher: launcher, bin: bin}
	if len(launcher) == 0 {
		p, err := exec.LookPath(bin)
		if err != nil {
			return t, err
		}
		t.bin = p
	}
	key := strings.Join(t.argv(), "\x00")
	toolMu.Lock()
	defer toolMu.Unlock()
	if known, ok := tools[key]; ok {
		return known, nil
	}
	forms := []bool{false}
	if len(launcher) > 0 {
		forms = append(forms, true)
	}
	missing := flags
	var failed error
	for _, sep := range forms {
		try := t
		try.sep = sep
		stdout, stderr, err := try.read(ctx, help...)
		// opencode 1.x prints its help on stderr.
		try.help = stdout + "\n" + stderr
		var lost []string
		for _, f := range flags {
			if !try.has(f) {
				lost = append(lost, f)
			}
		}
		if len(lost) < len(missing) {
			t, missing = try, lost
		}
		if len(lost) == 0 {
			break
		}
		if err != nil {
			failed = err
		}
	}
	var exit *exec.ExitError
	switch {
	case len(missing) == 0:
	case t.help == "" && failed != nil && (len(launcher) == 0 || !errors.As(failed, &exit)):
		return t, failed
	case t.help == "" && len(launcher) > 0:
		t.sep = true
		check := t.line(help...)
		return t, fmt.Errorf("%s does not pass `%s` to %s, with or without `--`. Check `%s`", strings.Fields(check)[0], strings.Join(help, " "), bin, check)
	default:
		if t.readVersion(ctx) == nil {
			bin += " " + t.version
		}
		return t, fmt.Errorf("%s has no %s, so gym cannot run it without tools", bin, strings.Join(missing, " and no "))
	}
	if bin == "opencode" {
		if err := t.readVersion(ctx); err != nil {
			return t, err
		}
	}
	tools[key] = t
	return t, nil
}

func (t *tool) readVersion(ctx context.Context) error {
	stdout, stderr, err := t.read(ctx, "--version")
	if err != nil {
		return err
	}
	for _, out := range []string{stdout, stderr} {
		for _, re := range []*regexp.Regexp{namedVersion, bareVersion} {
			if all := re.FindAllStringSubmatch(out, -1); len(all) > 0 {
				last := all[len(all)-1]
				t.version = last[1]
				fmt.Sscan(last[2], &t.major)
				return nil
			}
		}
	}
	return fmt.Errorf("`%s` shows no opencode version", t.line("--version"))
}

func findOpencode(ctx context.Context, launcher []string) (tool, error) {
	return findTool(ctx, launcher, "opencode", []string{"run", "--help"}, "--agent", "--format")
}

func (t tool) opencodeArgs(dir, model string) []string {
	args := []string{"run"}
	if t.major < 2 {
		args = append(args, "<<gym:call>>")
	}
	if t.has("--dir") {
		args = append(args, "--dir", dir)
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
	dir, err := opencodeWorkdir()
	if err != nil {
		return "", "", err
	}
	if len(c.Launcher) == 0 {
		t.bin = "opencode"
	}
	var q []string
	for _, a := range t.argv(t.opencodeArgs(dir, c.Model)...) {
		q = append(q, shellQuote(a))
	}
	return t.version, "cd " + shellQuote(dir) + " && " + strings.Join(q, " "), nil
}
