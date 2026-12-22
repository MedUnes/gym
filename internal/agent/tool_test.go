package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	banner   = "Version check: OK (0.35.1 >= minimum 0.31.0)"
	v2Help   = "--model --agent --format --title --archived"
	needsSep = `tool=$1; shift
case "$1" in
--) shift;;
--version) ;;
*) echo "Usage: wrapper $tool $1 [OPTIONS] [ARGS]..."; exit 0;;
esac
echo '` + banner + `' >&2
"$tool" "$@"`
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
	for _, tc := range []struct {
		name, wrapper, version, help, want string
		sep                                bool
	}{
		{"flags need the separator", needsSep, "opencode v2.5.1", v2Help, "run --agent gym --format json --title gym --archived", true},
		{"flags pass", "exec \"$@\"", "opencode v2.5.1", v2Help, "run --agent gym --format json --title gym --archived", false},
		{"banner on stdout", "echo '" + banner + "'; exec \"$@\"", "opencode v2.5.1", v2Help, "run --agent gym --format json --title gym --archived", false},
		{"1.x needs the separator", needsSep, "1.19.6", "--agent --format --title", "run <<gym:call>> --agent gym --format json --title gym", true},
		{"1.x, banner on stdout", "echo '" + banner + "'; exec \"$@\"", "1.19.6", "--agent --format --title", "run <<gym:call>> --agent gym --format json --title gym", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GYM_HOME", filepath.Join(t.TempDir(), "my gym"))
			log := filepath.Join(t.TempDir(), "call")
			fakeOpencode(t, tc.version, tc.help, log, okEvents)
			fakeBin(t, "wrapper", tc.wrapper)
			c := Config{TimeoutSec: 10, Launcher: []string{"wrapper"}}
			r, _ := New(c, "opencode", "", "")
			out, err := r.Run(context.Background(), "prompt")
			if err != nil || out != `{"episodes":[]}` {
				t.Fatalf("out=%q err=%v", out, err)
			}
			if got := logged(t, log); !strings.HasPrefix(got, "args: "+tc.want+"\n") {
				t.Fatalf("got %q", got)
			}
			if got := logged(t, log+".del"); got != "deleted ses_abc123\n" {
				t.Fatalf("session delete: %q", got)
			}

			_, line, err := OpencodeCommand(context.Background(), c)
			if err != nil || strings.Contains(line, " opencode -- run ") != tc.sep {
				t.Fatalf("%q %v", line, err)
			}
			os.Remove(log)
			sh := exec.Command("sh", "-c", line)
			sh.Stdin = strings.NewReader("pasted")
			if b, err := sh.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", line, err, b)
			}
			if got := logged(t, log); got != "args: "+tc.want+"\ncwd: "+OpencodeDir()+"\nstdin:\npasted" {
				t.Fatalf("pasted command: %q", got)
			}
		})
	}
}

func TestHelpOnStderr(t *testing.T) {
	fakeBin(t, "opencode", `case "$1" in --version) echo 1.19.6;; *) echo "--agent --format --dir" >&2;; esac`)
	p, err := findOpencode(context.Background(), nil)
	if err != nil || p.major != 1 || !p.has("--dir") {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestProbeErrors(t *testing.T) {
	old := probeTimeout
	defer func() { probeTimeout = old }()
	for _, tc := range []struct {
		name, wrapper, opencode, want string
		limit                         time.Duration
	}{
		{"no separator support", `echo "Usage: wrapper"; echo '` + banner + `' >&2`, "exit 0",
			"wrapper does not pass `run --help` to opencode, with or without `--`. Check `wrapper opencode -- run --help`", old},
		{"the separator is an error", `[ "$2" = -- ] && exit 2; echo "Usage: wrapper"`, "exit 0",
			"wrapper does not pass `run --help` to opencode, with or without `--`. Check `wrapper opencode -- run --help`", old},
		{"both flags missing", "", `case "$1" in --version) echo 0.9.0;; esac`,
			"opencode 0.9.0 has no --agent and no --format, so gym cannot run it without tools", old},
		{"opencode fails", "", "exit 3", "`opencode run --help`: exit status 3", old},
		{"no version", "", `[ "$1" = run ] && echo "--agent --format"; exit 0`, "`opencode --version` shows no opencode version", old},
		{"no answer", "sleep 5", "exit 0", "`wrapper opencode -- run --help`: no answer in 100ms", 100 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probeTimeout = tc.limit
			fakeBin(t, "opencode", tc.opencode)
			var launcher []string
			if tc.wrapper != "" {
				fakeBin(t, "wrapper", tc.wrapper)
				launcher = []string{"wrapper"}
			}
			_, err := findOpencode(context.Background(), launcher)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got  %v\nwant %s", err, tc.want)
			}
		})
	}
}

func TestFailedProbeIsTriedAgain(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fakeBin(t, "opencode", `[ -e `+broken+` ] && exit 1; echo "opencode v2.5.1 --agent --format"`)
	if _, err := findOpencode(context.Background(), nil); err == nil {
		t.Fatal("expected an error")
	}
	os.Remove(broken)
	if p, err := findOpencode(context.Background(), nil); err != nil || p.major != 2 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestClaudeThroughLauncher(t *testing.T) {
	log := filepath.Join(t.TempDir(), "call")
	fakeBin(t, "claude", `[ "$1" = --help ] && { echo "--output-format --strict-mcp-config --tools <tools...>"; exit 0; }
echo "$*" > `+log+`; echo '{"type":"result","result":"ok"}'`)
	fakeBin(t, "wrapper", needsSep)
	r, _ := New(Config{TimeoutSec: 10, Launcher: []string{"wrapper"}}, "claude", "", "")
	out, err := r.Run(context.Background(), "p")
	if err != nil || out != "ok" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if got := logged(t, log); got != "-p --output-format json --max-turns 2 --strict-mcp-config --tools \n" {
		t.Fatalf("got %q", got)
	}
}

func TestModelsThroughLauncher(t *testing.T) {
	fakeBin(t, "opencode", `case "$1" in --version) echo "opencode v2.5.1";; models) echo vendor/model-x;; *) echo "`+v2Help+`";; esac`)
	fakeBin(t, "wrapper", needsSep)
	list, err := OpencodeModels([]string{"wrapper"})
	if err != nil || strings.Join(list, " ") != "vendor/model-x" {
		t.Fatalf("%v %v", list, err)
	}
}

func TestCancelStopsTheLauncher(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	log := filepath.Join(t.TempDir(), "stopped")
	fakeOpencode(t, "opencode v2.5.1", v2Help, os.DevNull, "sleep 20")
	fakeBin(t, "wrapper", `trap 'echo yes > `+log+`; exit 1' TERM
[ "$2" = run ] && [ "$3" != --help ] && { "$@" & wait; exit; }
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
