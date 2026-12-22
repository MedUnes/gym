package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeBin(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	tools = map[string]tool{}
}

func TestClaudeEnvelope(t *testing.T) {
	fakeBin(t, "claude", `cat >/dev/null; echo '{"type":"result","is_error":false,"result":"ok {\"a\":1}"}'`)
	r, err := New(Config{TimeoutSec: 10}, "", "", "claude")
	if err != nil || r.Name() != "claude" {
		t.Fatalf("runner %v %v", r, err)
	}
	out, err := r.Run(context.Background(), "p")
	if err != nil || out != `ok {"a":1}` {
		t.Fatalf("out=%q err=%v", out, err)
	}
	fakeBin(t, "claude", `cat >/dev/null; echo '{"type":"result","is_error":true,"terminal_reason":"api_error","result":"not signed in"}'`)
	if _, err := r.Run(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("error envelope not surfaced: %v", err)
	}

	fakeBin(t, "claude", `cat >/dev/null; echo '{"type":"result","subtype":"error_max_turns","is_error":true,"result":"limit hit"}'; exit 1`)
	if _, err := r.Run(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "error_max_turns") || !strings.Contains(err.Error(), "limit hit") {
		t.Fatalf("exit-1 envelope not surfaced: %v", err)
	}

	fakeBin(t, "claude", `cat >/dev/null; echo 'something broke'; exit 1`)
	if _, err := r.Run(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "something broke") {
		t.Fatalf("stdout fallback missing: %v", err)
	}
}

// The fake follows the parsers of opencode 1.19.6 and 2.5.1. Text after "--" is a message and starts an agent.
func fakeOpencode(t *testing.T, version, flags, log, events string) {
	t.Helper()
	help := "opencode run [message..]\n\nrun opencode with a message\n\nOptions:\n"
	root := "Commands:\n  opencode run [message..]  run opencode with a message\n\nOptions:\n      --agent  agent to use  [string]\n"
	badModels, out := "opencode models [provider]\n", ">&2"
	if strings.HasPrefix(version, "opencode v2") {
		help = "DESCRIPTION\n  Run OpenCode with a message\n\nUSAGE\n  opencode run [flags] [<message...>]\n\nFLAGS\n"
		root = "USAGE\n  opencode <subcommand> [flags] [<directory>]\n\nSUBCOMMANDS\n  run    Run OpenCode with a message\n\nERROR\n  Unrecognized flag: --format in command opencode\n"
		badModels, out = "USAGE\n  opencode models [flags]\n\nERROR\n  Unrecognized flag: --gym-probe in command opencode models\n", ""
	}
	for _, f := range strings.Fields(flags) {
		help += "      " + f + "  text  [string]\n"
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"help": help, "root": root, "models": badModels} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fakeBin(t, "opencode", `show() { cat `+dir+`/$1 `+out+`; exit 1; }
case "$1" in
--version) echo '`+version+`'; exit 0;;
session) echo "deleted $3" >> `+log+`.del; exit 0;;
models) [ "$2" = --gym-probe ] && show models; echo vendor/model-x; exit 0;;
run) case "$*" in *" -- "*) ;; *gym-probe*|*--help*) show help;; esac;;
*) show root;;
esac
{ echo "args: $*"; echo "cwd: $(pwd)"; echo "stdin:"; cat; } >> `+log+`
`+events)
}

const okEvents = `echo '{"type":"step_start","sessionID":"ses_abc123","part":{"type":"step-start"}}'
echo '{"type":"text","sessionID":"ses_abc123","part":{"type":"text","text":"{\"episodes\":[]}"}}'
echo '{"type":"step_finish","sessionID":"ses_abc123","part":{"type":"step-finish","reason":"stop"}}'`

func TestOpencodeRunner(t *testing.T) {
	prompt := "<<gym:chapter v1>>\n" + strings.Repeat("x", 200000)
	cases := []struct {
		name, version, help, args string
	}{
		{"1.x", "1.19.6", "--dir --agent --format --file --title --model",
			"run <<gym:call>> --dir DIR --agent gym --format json --title gym --model anthropic/x"},
		{"2.x", "opencode v2.6.6", "--continue --session --model --agent --format --file --title --archived",
			"run --agent gym --format json --title gym --archived --model anthropic/x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GYM_HOME", t.TempDir())
			log := filepath.Join(t.TempDir(), "call")
			fakeOpencode(t, tc.version, tc.help, log, okEvents)
			r, _ := New(Config{TimeoutSec: 10, Model: "anthropic/x"}, "opencode", "", "")
			out, err := r.Run(context.Background(), prompt)
			if err != nil || out != `{"episodes":[]}` {
				t.Fatalf("out=%q err=%v", out, err)
			}
			b, _ := os.ReadFile(log)
			got := string(b)
			want := "args: " + strings.ReplaceAll(tc.args, "DIR", OpencodeDir()) + "\n"
			for _, w := range []string{want, "cwd: " + OpencodeDir(), "stdin:\n" + prompt} {
				if !strings.Contains(got, w) {
					t.Fatalf("missing %q in\n%.300s", w, got)
				}
			}
			if del, _ := os.ReadFile(log + ".del"); string(del) != "deleted ses_abc123\n" {
				t.Fatalf("scratch session not deleted: %q", del)
			}
			cfg, err := os.ReadFile(filepath.Join(OpencodeDir(), "opencode.json"))
			if err != nil || !strings.Contains(string(cfg), `"tools": {"*": false}`) || strings.Contains(string(cfg), `"prompt"`) {
				t.Fatalf("agent definition: %v %s", err, cfg)
			}
		})
	}
}

func TestOpencodeErrors(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	log := filepath.Join(t.TempDir(), "call")
	r, _ := New(Config{TimeoutSec: 10}, "opencode", "", "")

	fakeOpencode(t, "1.19.6", "--dir --agent --format --title", log,
		`echo '{"type":"error","error":{"name":"APIError","data":{"message":"Incorrect API key provided","statusCode":401}}}'; exit 1`)
	if _, err := r.Run(context.Background(), "p"); !IsAuth(err) || !strings.Contains(err.Error(), "opencode [401 APIError]: Incorrect API key provided") {
		t.Fatalf("1.x auth error: %v", err)
	}

	fakeOpencode(t, "opencode v2.6.6", "--agent --format --title --archived", log,
		`echo '{"type":"error","sessionID":"ses_x","error":{"type":"provider","message":"invalid x-api-key","status":401}}'; exit 1`)
	if _, err := r.Run(context.Background(), "p"); !IsAuth(err) || !strings.Contains(err.Error(), "opencode [401 provider]: invalid x-api-key") {
		t.Fatalf("2.x auth error: %v", err)
	}

	fakeOpencode(t, "opencode v2.6.6", "--agent --format --title --archived", log,
		`echo '{"type":"error","sessionID":"ses_x","error":{"type":"provider.free-limit","message":"Free usage limit reached. Connect a provider or subscribe to OpenCode Go to keep going, or switch models.","status":429,"retryAfterMs":4115000}}'; exit 1`)
	if _, err := r.Run(context.Background(), "p"); !IsQuota(err) || !strings.Contains(err.Error(), "[429 provider.free-limit]") || !strings.Contains(err.Error(), "(resets in ~69 min)") {
		t.Fatalf("2.x free-limit: %v", err)
	}

	fakeOpencode(t, "opencode v2.6.6", "--agent --format", log, `echo 'Error: model not found' >&2; exit 1`)
	if _, err := r.Run(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("stderr: %v", err)
	}

	fakeOpencode(t, "0.9.0", "--format", log, okEvents)
	if _, err := r.Run(context.Background(), "p"); err == nil || err.Error() != "opencode 0.9.0 has no --agent, so gym cannot run it without tools" {
		t.Fatalf("missing --agent must refuse: %v", err)
	}
}

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		"```json\n{\"a\":1}\n```":          `{"a":1}`,
		"Sure! {\"a\":{\"b\":2}} trailing": `{"a":{"b":2}}`,
		"text {broken then {\"ok\":true}":  `{"ok":true}`,
	}
	for in, want := range cases {
		got, err := ExtractJSON(in)
		if err != nil || string(got) != want {
			t.Fatalf("%q -> %q, %v (want %q)", in, got, err, want)
		}
	}
	if _, err := ExtractJSON("no json here"); err == nil {
		t.Fatal("expected error")
	}
}

func TestExtractMarkdown(t *testing.T) {
	if got := ExtractMarkdown("```markdown\n# T\nbody\n```"); got != "# T\nbody" {
		t.Fatalf("fenced: %q", got)
	}
	if got := ExtractMarkdown("Here is the file:\n# T\nbody"); got != "# T\nbody" {
		t.Fatalf("preamble: %q", got)
	}
}

func TestModelBelongsToItsAgent(t *testing.T) {
	fakeBin(t, "claude", `echo '{"type":"result","result":"ok"}'`)
	cfg := Config{Agent: "opencode", Model: "opencode/deepseek-v4.1-flash-free", TimeoutSec: 5}
	r, err := New(cfg, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := r.(*cli); !ok || c.model != "" {
		t.Fatalf("claude must not get opencode's model: %+v", r)
	}
}

func TestAPIRunner(t *testing.T) {
	var got map[string]any
	var auth string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		switch status {
		case 200:
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"episodes\":[]}"},"finish_reason":"stop"}]}`)
		case 401:
			io.WriteString(w, `{"error":{"message":"Unauthorized"}}`)
		case 429:
			io.WriteString(w, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details."}}`)
		}
	}))
	defer srv.Close()
	t.Setenv("MY_KEY", "sk-test")
	r, err := New(Config{Agent: "api", APIBase: srv.URL + "/v1/", APIKeyEnv: "MY_KEY", APIModel: "vendor/model-x", TimeoutSec: 10}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), "<<gym:chapter v1>> hi")
	if err != nil || out != `{"episodes":[]}` {
		t.Fatalf("%q %v", out, err)
	}
	msgs, _ := got["messages"].([]any)
	if got["model"] != "vendor/model-x" || auth != "Bearer sk-test" || len(msgs) != 1 || got["tools"] != nil {
		t.Fatalf("request %v auth %q", got, auth)
	}
	status = 401
	if _, err := r.Run(context.Background(), "p"); !IsAuth(err) {
		t.Fatalf("401 must be a sign-in error: %v", err)
	}
	status = 429
	if _, err := r.Run(context.Background(), "p"); !IsQuota(err) {
		t.Fatalf("quota 429 must stop the scan: %v", err)
	}
	if _, err := New(Config{Agent: "api", TimeoutSec: 5}, "", "", ""); err == nil || !strings.Contains(err.Error(), "api_base") {
		t.Fatalf("missing api_base: %v", err)
	}
}
