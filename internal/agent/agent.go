package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/medunes/gym/internal/paths"
)

type Runner interface {
	Name() string
	Run(ctx context.Context, prompt string) (string, error)
}

func IsAuth(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	for _, k := range []string{"failed to authenticate", "oauth", "invalid api key", "not logged in", "please run /login", "authentication_error", "401 unauthorized", "no credentials", "[401 ", "[401]", "[403]", "api key", "providerautherror"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

func IsQuota(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	for _, k := range []string{"free-limit", "usage limit", "insufficient_quota", "quota exceeded", "exceeded your current quota", "credit balance", "billing", "[402 ", "[402]"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

func QuotaHint(name string) string {
	if name == "opencode" {
		return "connect a provider in opencode (`opencode auth login`) or set a model you have access to as opencode's default, or wait for the limit to reset; then `gym doctor --ping`"
	}
	return "wait for the usage limit to reset or use another plan or model; then `gym doctor --ping`"
}

func LoginHint(name string) string {
	switch name {
	case "claude":
		return "run `claude`, type /login and finish the browser step, then check with `gym doctor --ping`"
	case "opencode":
		return "run `opencode auth login` (or set the provider's API key), then check with `gym doctor --ping`"
	case "api":
		return "export the key in the variable named by api_key_env (default " + DefaultKeyEnv + "), or fix api_base/model, then check with `gym doctor --ping`"
	}
	return "sign the agent CLI in again, then check with `gym doctor --ping`"
}

// The gym agent has no tools and no custom system prompt. OpenCode Zen free models refuse a
// request with a replaced system prompt.
const OpencodeAgent = `{
  "$schema": "https://opencode.ai/config.json",
  "agent": {
    "gym": {
      "description": "gym: reads session transcripts, uses no tools",
      "mode": "primary",
      "tools": {"*": false},
      "permission": {"edit": "deny", "bash": "deny", "webfetch": "deny"}
    }
  }
}
`

func OpencodeDir() string { return filepath.Join(paths.Gym(), "opencode-agent") }

func opencodeWorkdir() (string, error) {
	dir := OpencodeDir()
	if err := paths.MkPrivate(paths.Gym()); err != nil {
		return "", err
	}
	if err := paths.MkPrivate(dir); err != nil {
		return "", err
	}
	f := filepath.Join(dir, "opencode.json")
	if b, err := os.ReadFile(f); err != nil || string(b) != OpencodeAgent {
		if err := os.WriteFile(f, []byte(OpencodeAgent), 0o600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func parseOpencode(out string) (string, string, error) {
	var text []string
	sid := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionID"`
			Part      struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"part"`
			Error struct {
				Name    string `json:"name"`
				Type    string `json:"type"`
				Message string `json:"message"`
				Status  int    `json:"status"`
				Retry   int64  `json:"retryAfterMs"`
				Data    struct {
					Message    string `json:"message"`
					StatusCode int    `json:"statusCode"`
				} `json:"data"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if sid == "" {
			sid = ev.SessionID
		}
		switch ev.Type {
		case "text":
			text = append(text, ev.Part.Text)
		case "error":
			e := ev.Error
			why, status, msg := e.Name, e.Data.StatusCode, e.Data.Message
			if why == "" {
				why = e.Type
			}
			if status == 0 {
				status = e.Status
			}
			if msg == "" {
				msg = e.Message
			}
			if status != 0 {
				why = fmt.Sprintf("%d %s", status, why)
			}
			if msg == "" {
				msg = "(no message)"
			}
			if e.Retry > 0 {
				msg += fmt.Sprintf(" (resets in ~%d min)", (e.Retry+59999)/60000)
			}
			return "", sid, fmt.Errorf("opencode [%s]: %s", why, msg)
		}
	}
	return strings.TrimSpace(strings.Join(text, "\n")), sid, nil
}

type ocCLI struct {
	major int
	help  string
	err   error
}

var (
	ocMu    sync.Mutex
	ocProbe = map[string]ocCLI{}
	verRe   = regexp.MustCompile(`(\d+)\.\d+\.\d+`)
)

func toolCmd(ctx context.Context, launcher []string, bin string, args ...string) *exec.Cmd {
	if len(launcher) == 0 {
		return exec.CommandContext(ctx, bin, args...)
	}
	argv := append(append(append([]string{}, launcher[1:]...), bin), args...)
	return exec.CommandContext(ctx, launcher[0], argv...)
}

func probeOpencode(launcher []string, bin string) ocCLI {
	path := bin
	if len(launcher) == 0 {
		p, err := exec.LookPath(bin)
		if err != nil {
			return ocCLI{err: err}
		}
		path = p
	}
	key := strings.Join(append(append([]string{}, launcher...), path), "\x00")
	ocMu.Lock()
	defer ocMu.Unlock()
	if p, ok := ocProbe[key]; ok {
		return p
	}
	run := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := toolCmd(ctx, launcher, path, args...)
		cmd.Stdin = strings.NewReader("")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	p := ocCLI{help: run("run", "--help")}
	if m := verRe.FindStringSubmatch(run("--version")); m != nil {
		fmt.Sscanf(m[1], "%d", &p.major)
	}
	for _, f := range []string{"--agent", "--format"} {
		if !strings.Contains(p.help, f) {
			p.err = fmt.Errorf("this opencode (%s) has no `run %s`: gym needs it to run opencode without tools, so it won't run it", strings.TrimSpace(run("--version")), f)
		}
	}
	ocProbe[key] = p
	return p
}

func opencodeArgs(launcher []string, bin, dir, model string) ([]string, error) {
	p := probeOpencode(launcher, bin)
	if p.err != nil {
		return nil, p.err
	}
	args := []string{"run"}
	if p.major < 2 {
		args = append(args, "<<gym:call>>")
	}
	if strings.Contains(p.help, "--dir") {
		args = append(args, "--dir", dir)
	}
	args = append(args, "--agent", "gym", "--format", "json")
	if strings.Contains(p.help, "--title") {
		args = append(args, "--title", "gym")
	}
	if strings.Contains(p.help, "--archived") {
		args = append(args, "--archived")
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args, nil
}

func OpencodeCommand(c Config) (string, error) {
	args, err := opencodeArgs(c.Launcher, "opencode", OpencodeDir(), c.Model)
	if err != nil {
		return "", err
	}
	line := strings.Join(append(append(append([]string{}, c.Launcher...), "opencode"), args...), " ")
	return fmt.Sprintf("opencode %d.x: `%s` < prompt", probeOpencode(c.Launcher, "opencode").major, line), nil
}

func dropOpencodeSession(launcher []string, bin, dir, sid string) {
	if !safeSession.MatchString(sid) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := toolCmd(ctx, launcher, bin, "session", "delete", sid)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("")
	_ = cmd.Run()
}

var safeSession = regexp.MustCompile(`^ses_[A-Za-z0-9_-]+$`)

var ErrManual = errors.New("manual mode: answer pending prompts, then resume")

func New(c Config, agentFlag, modelFlag, sourceAgent string) (Runner, error) {
	name := agentFlag
	if name == "" {
		name = c.Agent
	}
	model := modelFlag
	if model == "" && (agentFlag == "" || c.Agent == "" || agentFlag == c.Agent) {
		model = c.Model
	}
	if model == "" && name == "api" {
		model = c.APIModel
	}
	timeout := time.Duration(c.TimeoutSec) * time.Second
	if name == "" && len(c.Launcher) > 0 {
		return nil, errors.New("with a launcher, gym cannot see which agents exist: set one with `gym config agent claude` or `gym config agent opencode`")
	}
	if name == "" {
		for _, cand := range []string{sourceAgent, "claude", "opencode"} {
			if cand == "" {
				continue
			}
			if _, err := exec.LookPath(cand); err == nil {
				name = cand
				break
			}
		}
		if name == "" {
			return nil, errors.New("no agent found on PATH (claude, opencode): run `gym setup`, or answer prompts yourself with --agent manual")
		}
	}
	switch name {
	case "claude":
		return &cli{name: "claude", bin: "claude", model: model, timeout: timeout, launcher: c.Launcher}, nil
	case "opencode":
		return &cli{name: "opencode", bin: "opencode", model: model, timeout: timeout, launcher: c.Launcher}, nil
	case "cmd":
		if len(c.Command) == 0 {
			return nil, errors.New("agent=cmd needs \"command\" in ~/gym/config.json")
		}
		return &cli{name: "cmd", bin: c.Command[0], args: c.Command[1:], timeout: timeout}, nil
	case "manual", "none":
		return manual{}, nil
	case "api":
		return newAPI(c, model)
	}
	return nil, fmt.Errorf("unknown agent %q (claude | opencode | api | cmd | manual)", name)
}

type manual struct{}

func (manual) Name() string                                { return "manual" }
func (manual) Run(context.Context, string) (string, error) { return "", ErrManual }

type cli struct {
	name, bin, model string
	args, launcher   []string
	timeout          time.Duration
}

func (c *cli) Name() string { return c.name }

func (c *cli) Run(ctx context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var cmd *exec.Cmd
	switch c.name {
	case "claude":
		cmd = toolCmd(ctx, c.launcher, c.bin, claudeArgs(c.launcher, c.bin, c.model)...)
		cmd.Stdin = strings.NewReader(prompt)
	case "opencode":
		dir, err := opencodeWorkdir()
		if err != nil {
			return "", err
		}
		args, err := opencodeArgs(c.launcher, c.bin, dir, c.model)
		if err != nil {
			return "", err
		}
		cmd = toolCmd(ctx, c.launcher, c.bin, args...)
		cmd.Dir = dir
		// opencode run waits for stdin to close. Version 2 reads stdin only when the
		// command has no message argument.
		cmd.Stdin = strings.NewReader(prompt)
	default:
		cmd = exec.CommandContext(ctx, c.bin, c.args...)
		cmd.Stdin = strings.NewReader(prompt)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	out := stdout.String()
	if c.name == "opencode" {
		text, sid, oerr := parseOpencode(out)
		if sid != "" {
			// Delete each call's session, so that the user's opencode history stays clean.
			dropOpencodeSession(c.launcher, c.bin, cmd.Dir, sid)
		}
		if oerr != nil {
			return "", oerr
		}
		if runErr != nil || text == "" {
			msg := lastLines(stderr.String(), 5)
			if msg == "" {
				msg = lastLines(out, 5)
			}
			if runErr == nil {
				runErr = errors.New("empty reply")
			}
			return "", fmt.Errorf("opencode: %v: %s", runErr, msg)
		}
		return text, nil
	}
	if c.name == "claude" {

		var env struct {
			Type           string `json:"type"`
			Subtype        string `json:"subtype"`
			Result         string `json:"result"`
			IsError        bool   `json:"is_error"`
			TerminalReason string `json:"terminal_reason"`
		}
		if json.Unmarshal([]byte(lastJSONLine(out)), &env) == nil && env.Type == "result" {
			if runErr != nil || env.IsError || env.Result == "" {
				why := env.TerminalReason
				if why == "" {
					why = env.Subtype
				}
				msg := lastLines(env.Result, 5)
				if msg == "" {
					msg = "(no message)"
				}
				return "", fmt.Errorf("claude [%s]: %s", why, msg)
			}
			return env.Result, nil
		}
	}
	if runErr != nil {
		detail := lastLines(stderr.String(), 5)
		if detail == "" {
			detail = "stdout: " + lastLines(out, 5)
		}
		if ctx.Err() == context.DeadlineExceeded {
			detail = fmt.Sprintf("timed out after %s (raise timeout_sec in ~/gym/config.json)", c.timeout)
		}
		return "", fmt.Errorf("%s: %v: %s", c.name, runErr, detail)
	}
	if c.name == "cmd" {
		switch {
		case strings.TrimSpace(out) == "":
			return "", fmt.Errorf("cmd: %s printed nothing. agent=cmd needs a command that reads the prompt on stdin and prints the reply. To start claude or opencode through a wrapper, set launcher instead", c.bin)
		case strings.Count(out, "\x1b[") > 20:
			return "", fmt.Errorf("cmd: %s printed terminal control codes, so it looks like an interactive program. To start claude or opencode through a wrapper, set launcher instead", c.bin)
		}
	}
	return out, nil
}

// An interactive shell that runs a launcher alias can print its own lines before the reply.
func lastJSONLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "{") {
			return l
		}
	}
	return strings.TrimSpace(out)
}

var (
	helpOnce sync.Once
	helpText string
)

func claudeArgs(launcher []string, bin, model string) []string {
	helpOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := toolCmd(ctx, launcher, bin, "--help")
		cmd.Stdin = strings.NewReader("")
		out, _ := cmd.CombinedOutput()
		helpText = string(out)
	})
	has := func(flag string) bool { return strings.Contains(helpText, flag) }
	args := []string{"-p", "--output-format", "json", "--max-turns", "2"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if has("--no-session-persistence") {
		args = append(args, "--no-session-persistence")
	}
	if has("--strict-mcp-config") {
		args = append(args, "--strict-mcp-config")
	}
	if has("--tools <") {
		args = append(args, "--tools", "")
	} else {
		args = append(args, "--disallowedTools", "Bash", "Edit", "Write", "MultiEdit", "NotebookEdit",
			"WebFetch", "WebSearch", "Task", "Read", "Glob", "Grep")
	}
	return args
}

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, " | ")
}

func ExtractJSON(reply string) ([]byte, error) {
	s := reply
	if i := strings.Index(s, "```json"); i >= 0 {
		rest := s[i+7:]
		if j := strings.Index(rest, "```"); j >= 0 {
			if b := strings.TrimSpace(rest[:j]); json.Valid([]byte(b)) {
				return []byte(b), nil
			}
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == nil {
			return raw, nil
		}
	}
	return nil, errors.New("no JSON object found in reply")
}

func ExtractMarkdown(reply string) string {
	s := strings.TrimSpace(reply)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl > 0 {
			body := s[nl+1:]
			if j := strings.LastIndex(body, "```"); j >= 0 {
				return strings.TrimSpace(body[:j])
			}
		}
	}
	if i := strings.Index(s, "\n# "); i >= 0 && !strings.HasPrefix(s, "# ") {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}
