package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	v1Flags = "--model --agent --format --title --dir"
	v2Flags = "--model --agent --format --title --archived"
	launch  = `echo 'Version check: OK (0.35.1 >= minimum 0.31.0)' >&2; exec "$@"`
	usage   = `echo "Usage: wrapper $tool $1 [OPTIONS] [ARGS]..."; exit 0`

	passesAll = launch

	// Each command of the agent is a command of the wrapper, and the wrapper answers --help.
	dispatches = `tool=$1; shift; [ "$1" = -- ] && shift
[ "$2" = --help ] && { ` + usage + `; }
set -- "$tool" "$@"; ` + launch

	// The wrapper has a run command of its own.
	hasOwnRun = `tool=$1; shift; [ "$1" = -- ] && shift
[ "$2" = --help ] && { ` + usage + `; }
[ "$1" = run ] && shift
set -- "$tool" "$@"; ` + launch

	// The wrapper refuses unknown flags before "--" or before the first argument.
	refusesFlags = `tool=$1; shift; [ "$1" = --version ] && { set -- "$tool" "$@"; ` + launch + `; }
[ "$1" = -- ] && shift
cmd=$1; shift
case "$1" in
--) shift;;
-*) echo "Error: No such option: $1" >&2; exit 2;;
esac
set -- "$tool" "$cmd" "$@"; ` + launch

	needsSeparator = `tool=$1; shift
case "$1" in
--) shift;;
--version) ;;
*) ` + usage + `;;
esac
set -- "$tool" "$@"; ` + launch

	keepsSeparator = `[ "$2" != -- ] && [ "$3" = --format ] && { echo "Usage: wrapper"; exit 0; }
` + launch
)

func logged(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLauncherForms(t *testing.T) {
	versions := []struct{ version, flags, args string }{
		{"1.19.6", v1Flags, "<<gym:call>> --dir DIR --agent gym --format json --title gym"},
		{"opencode v2.5.1", v2Flags, "--agent gym --format json --title gym --archived"},
	}
	for _, tc := range []struct{ name, wrapper, launcher, line string }{
		{"passes all", passesAll, "wrapper", "wrapper opencode run "},
		{"banner on stdout", "echo 0.35.1; " + passesAll, "wrapper", "wrapper opencode run "},
		{"dispatches", dispatches, "wrapper", "wrapper opencode run "},
		{"needs the separator", needsSeparator, "wrapper", "wrapper opencode -- run "},
		{"own run", hasOwnRun, "wrapper", "wrapper opencode run run "},
		{"refuses flags", refusesFlags, "wrapper", "wrapper opencode run -- "},
		{"launcher names the agent", hasOwnRun, "wrapper opencode run", "wrapper opencode run run "},
	} {
		for _, v := range versions {
			t.Run(tc.name+" "+v.version, func(t *testing.T) {
				t.Setenv("GYM_HOME", filepath.Join(t.TempDir(), "my gym"))
				log := filepath.Join(t.TempDir(), "call")
				fakeOpencode(t, v.version, v.flags, log, okEvents)
				fakeBin(t, "wrapper", tc.wrapper)
				c := Config{TimeoutSec: 10, Launcher: strings.Fields(tc.launcher)}

				r, _ := New(c, "opencode", "", "")
				out, err := r.Run(context.Background(), "prompt")
				if err != nil || out != `{"episodes":[]}` {
					t.Fatalf("out=%q err=%v", out, err)
				}
				want := "args: run " + strings.ReplaceAll(v.args, "DIR", OpencodeDir()) + "\ncwd: " + OpencodeDir() + "\nstdin:\n"
				if got := logged(t, log); got != want+"prompt" {
					t.Fatalf("one call with these arguments:\n%s\ngot:\n%s", want, got)
				}
				if got := logged(t, log+".del"); got != "deleted ses_abc123\n" {
					t.Fatalf("session delete: %q", got)
				}
				if m, err := OpencodeModels(c.Launcher); err != nil || strings.Join(m, " ") != "vendor/model-x" {
					t.Fatalf("models: %v %v", m, err)
				}

				ver, line, err := OpencodeCommand(context.Background(), c)
				if err != nil || !strings.Contains(line, " && "+tc.line) || ver != strings.TrimPrefix(v.version, "opencode v") {
					t.Fatalf("%q %q %v", ver, line, err)
				}
				os.Remove(log)
				sh := exec.Command("sh", "-c", line)
				sh.Stdin = strings.NewReader("pasted")
				if b, err := sh.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v %s", line, err, b)
				}
				if got := logged(t, log); got != want+"pasted" {
					t.Fatalf("pasted command: %q", got)
				}
			})
		}
	}
}

func TestProbeStartsNoAgent(t *testing.T) {
	for _, version := range []string{"1.19.6", "opencode v2.5.1"} {
		t.Setenv("GYM_HOME", t.TempDir())
		log := filepath.Join(t.TempDir(), "call")
		fakeOpencode(t, version, v2Flags, log, okEvents)
		fakeBin(t, "wrapper", keepsSeparator+`; [ "$3" = -- ] && "$@"`)
		_, _ = findOpencode(context.Background(), []string{"wrapper"})
		if b, err := os.ReadFile(log); err == nil {
			t.Fatalf("%s: the probe started an agent: %s", version, b)
		}
	}
}

func TestProbeErrors(t *testing.T) {
	old := probeTimeout
	defer func() { probeTimeout = old }()
	for _, tc := range []struct {
		name, wrapper, opencode, want, detail string
		limit                                 time.Duration
	}{
		{"arguments do not arrive", `echo "Usage: wrapper"; echo banner >&2`, "exit 0", "wrapper does not pass `run` to opencode",
			"$ wrapper opencode run --format gym-probe\nexit status 0\nstdout:\n  Usage: wrapper\nstderr:\n  banner\n", old},
		{"the wrapper refuses", `echo "not allowed here" >&2; exit 3`, "exit 0", "wrapper does not pass `run` to opencode",
			"$ wrapper opencode -- models --gym-probe\nexit status 3\nstdout: empty\nstderr:\n  not allowed here\n", old},
		{"both flags missing", "", `case "$1" in --version) echo 0.9.0;; *) echo "opencode run [message..]";; esac`,
			"opencode 0.9.0 has no --agent and no --format, so gym cannot run it without tools", "$ opencode run --help\n", old},
		{"opencode fails", "", "exit 3", "`opencode run --help` does not show the help of opencode", "exit status 3", old},
		{"no answer", "sleep 5", "exit 0", "wrapper does not start: no answer in 100ms", "no answer in 100ms", 100 * time.Millisecond},
		{"long output", `i=0; while [ $i -lt 30 ]; do echo "line $i"; i=$((i+1)); done`, "exit 0", "wrapper does not pass `run` to opencode",
			"  line 19\n  … 10 more lines\nstderr: empty\n", old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GYM_HOME", t.TempDir())
			probeTimeout = tc.limit
			fakeBin(t, "opencode", tc.opencode)
			var launcher []string
			if tc.wrapper != "" {
				fakeBin(t, "wrapper", tc.wrapper)
				launcher = []string{"wrapper"}
			}
			_, err := findOpencode(context.Background(), launcher)
			var setup *SetupError
			if !errors.As(err, &setup) || setup.Msg != tc.want {
				t.Fatalf("got  %v\nwant %s", err, tc.want)
			}
			if !strings.Contains(setup.Detail, tc.detail) || logged(t, DetailPath()) != setup.Detail {
				t.Fatalf("detail:\n%s", setup.Detail)
			}
		})
	}
}

func TestFailedProbeIsTriedAgain(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fakeOpencode(t, "opencode v2.5.1", v2Flags, os.DevNull, okEvents)
	fakeBin(t, "wrapper", `[ -e `+broken+` ] && exit 1; `+passesAll)
	if _, err := findOpencode(context.Background(), []string{"wrapper"}); err == nil {
		t.Fatal("expected an error")
	}
	os.Remove(broken)
	if p, err := findOpencode(context.Background(), []string{"wrapper"}); err != nil || p.version != "2.5.1" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestClaudeThroughLauncher(t *testing.T) {
	full := "-p --output-format json --max-turns 2 --strict-mcp-config --tools \n"
	basic := "-p --output-format json --max-turns 2 --disallowedTools Bash Edit Write MultiEdit NotebookEdit WebFetch WebSearch Task Read Glob Grep\n"
	for name, tc := range map[string]struct{ wrapper, want string }{
		"passes all":          {passesAll, full},
		"needs the separator": {needsSeparator, full},
		"answers --help":      {`[ "$2" = --help ] && { echo "Usage: wrapper"; exit 0; }; ` + passesAll, basic},
	} {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "call")
			fakeBin(t, "claude", `case "$*" in
*gym-probe*) echo "error: option '--output-format <format>' argument 'gym-probe' is invalid. Allowed choices are text, json, stream-json." >&2; exit 1;;
--help) printf '  --output-format <format>\n  --strict-mcp-config\n  --tools <tools...>\n'; exit 0;;
esac
echo "$*" >> `+log+`; echo '{"type":"result","result":"ok"}'`)
			fakeBin(t, "wrapper", tc.wrapper)
			r, _ := New(Config{TimeoutSec: 10, Launcher: []string{"wrapper"}}, "claude", "", "")
			out, err := r.Run(context.Background(), "p")
			if err != nil || out != "ok" {
				t.Fatalf("out=%q err=%v", out, err)
			}
			if got := logged(t, log); got != tc.want {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestCancelStopsTheLauncher(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	log := filepath.Join(t.TempDir(), "stopped")
	fakeOpencode(t, "opencode v2.5.1", v2Flags, os.DevNull, "sleep 20")
	fakeBin(t, "wrapper", `trap 'echo yes > `+log+`; exit 1' TERM
case "$*" in *json*) "$@" & wait; exit;; esac
"$@"`)
	r, _ := New(Config{TimeoutSec: 60, Launcher: []string{"wrapper"}}, "opencode", "", "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if _, err := r.Run(ctx, "p"); err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("returned after %s: %v", time.Since(start), err)
	}
	if got := logged(t, log); got != "yes\n" {
		t.Fatalf("got %q", got)
	}
}
