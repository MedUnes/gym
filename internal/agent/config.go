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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/medunes/gym/internal/paths"
)

type Config struct {
	Agent        string   `json:"agent,omitempty"`
	Model        string   `json:"model,omitempty"`
	Since        string   `json:"since,omitempty"`
	Passes       int      `json:"passes,omitempty"`
	Parallel     int      `json:"parallel,omitempty"`
	MaxProposals int      `json:"max_proposals,omitempty"`
	ChunkBytes   int      `json:"chunk_bytes,omitempty"`
	MaxChunks    int      `json:"max_chunks,omitempty"`
	TimeoutSec   int      `json:"timeout_sec,omitempty"`
	Command      []string `json:"command,omitempty"`
	Launcher     []string `json:"launcher,omitempty"`
	APIBase      string   `json:"api_base,omitempty"`
	APIKeyEnv    string   `json:"api_key_env,omitempty"`
	APIModel     string   `json:"api_model,omitempty"`
	APIMaxTokens int      `json:"api_max_tokens,omitempty"`

	OldMergeSamples int `json:"merge_samples,omitempty"`
}

type Key struct {
	Name, Default, Help string
}

var Keys = []Key{
	{"agent", "", "claude | opencode | api | cmd | manual (empty: the first of claude, opencode on PATH)"},
	{"model", "", "model for the agent (empty: the agent's own default)"},
	{"since", "14d", "scan window when no sessions are named, e.g. 36h, 14d, 2w"},
	{"passes", "3", "merge passes per scan; 1 when one chat answers every prompt"},
	{"parallel", "3", "agent calls at once"},
	{"max_proposals", "5", "most labs that gym suggests per scan"},
	{"chunk_bytes", "90000", "transcript bytes per agent call"},
	{"max_chunks", "300", "safety cap on agent calls per scan"},
	{"timeout_sec", "900", "seconds per agent call"},
	{"command", "", "for agent=cmd: a command that reads the prompt on stdin and prints the reply"},
	{"launcher", "", "a wrapper that starts claude or opencode, for example: wrapper"},
	{"api_base", "", "for agent=api: OpenAI-compatible URL, e.g. https://openrouter.ai/api/v1"},
	{"api_model", "", "for agent=api: the model name at that endpoint"},
	{"api_key_env", DefaultKeyEnv, "for agent=api: the environment variable holding the key (the key is never stored)"},
	{"api_max_tokens", "", "for agent=api: reply length cap sent to the endpoint (empty: its default)"},
}

func LoadConfig() Config {
	var c Config
	if b, err := os.ReadFile(paths.Config()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Passes <= 0 {
		c.Passes = c.OldMergeSamples
	}
	if c.Agent == "none" {
		c.Agent = "manual"
	}
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	if c.Since == "" {
		c.Since = "14d"
	}
	def(&c.Passes, 3)
	def(&c.Parallel, 3)
	def(&c.MaxProposals, 5)
	def(&c.ChunkBytes, 90000)
	def(&c.MaxChunks, 300)
	def(&c.TimeoutSec, 900)
	return c
}

var durRe = regexp.MustCompile(`^(\d+)([hdw])$`)

func ParseSince(s string) (time.Duration, error) {
	m := durRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%q is not a window: use e.g. 36h, 14d, 2w", s)
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
	return time.Duration(n) * unit, nil
}

func RawConfig() (map[string]any, error) {
	raw := map[string]any{}
	b, err := os.ReadFile(paths.Config())
	if errors.Is(err, os.ErrNotExist) {
		return raw, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return raw, nil
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", paths.Config(), err)
	}
	return raw, nil
}

func writeConfig(raw map[string]any) error {
	if err := paths.MkPrivate(paths.Gym()); err != nil {
		return err
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	tmp := paths.Config() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, paths.Config())
}

func findKey(name string) (Key, bool) {
	name = strings.ReplaceAll(strings.ToLower(name), "-", "_")
	if name == "merge_samples" {
		name = "passes"
	}
	for _, k := range Keys {
		if k.Name == name {
			return k, true
		}
	}
	return Key{}, false
}

func CanonicalKey(name string) (string, error) {
	k, ok := findKey(name)
	if !ok {
		return "", fmt.Errorf("unknown setting %q (settings: %s)", name, keyNames())
	}
	return k.Name, nil
}

func keyNames() string {
	var n []string
	for _, k := range Keys {
		n = append(n, k.Name)
	}
	return strings.Join(n, ", ")
}

func SetConfig(key, value string) (string, error) {
	k, ok := findKey(key)
	if !ok {
		return "", fmt.Errorf("unknown setting %q (settings: %s)", key, keyNames())
	}
	raw, err := RawConfig()
	if err != nil {
		return "", err
	}
	if k.Name == "passes" {
		delete(raw, "merge_samples")
	}
	value = strings.TrimSpace(value)
	if value == "" || value == "default" {
		delete(raw, k.Name)
		return "", writeConfig(raw)
	}
	var v any
	switch k.Name {
	case "agent":
		if value == "none" {
			value = "manual"
		}
		switch value {
		case "claude", "opencode":
			if _, err := exec.LookPath(value); err != nil && raw["launcher"] == nil {
				return "", fmt.Errorf("%s is not on PATH. If a wrapper starts it, run `gym config launcher <wrapper>` first", value)
			}
		case "cmd", "manual", "api":
		default:
			return "", fmt.Errorf("agent %q: use claude, opencode, api, cmd or manual", value)
		}
		v = value
	case "model":
		agent, _ := raw["agent"].(string)
		if err := CheckModel(agent, value, LoadConfig().Launcher); err != nil {
			return "", err
		}
		v = value
	case "since":
		if _, err := ParseSince(value); err != nil {
			return "", err
		}
		v = value
	case "api_base":
		if err := CheckAPIBase(value); err != nil {
			return "", err
		}
		v = strings.TrimRight(value, "/")
	case "api_model":
		if !modelToken.MatchString(value) {
			return "", fmt.Errorf("api_model %q doesn't look like a model id", value)
		}
		v = value
	case "api_key_env":
		if !envName.MatchString(value) {
			return "", fmt.Errorf("api_key_env is the NAME of an environment variable (e.g. OPENROUTER_API_KEY), not the key itself")
		}
		v = value
	case "command", "launcher":
		cmd, err := parseArgv(value)
		if err != nil {
			return "", fmt.Errorf("%s: %w", k.Name, err)
		}
		if _, err := exec.LookPath(cmd[0]); err != nil {
			if k.Name == "command" {
				return "", fmt.Errorf("command %s is not on PATH", cmd[0])
			}
			if cmd, err = shellLauncher(cmd); err != nil {
				return "", err
			}
		}
		v, value = cmd, strings.Join(cmd, " ")
	default:
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			return "", fmt.Errorf("%s must be a positive whole number", k.Name)
		}
		v = n
	}
	raw[k.Name] = v
	return value, writeConfig(raw)
}

func Remember(agentName, model string) error {
	raw, err := RawConfig()
	if err != nil {
		return err
	}
	raw["agent"] = agentName
	if model == "" {
		delete(raw, "model")
	} else {
		raw["model"] = model
	}
	return writeConfig(raw)
}

func DetectAgent() string {
	for _, a := range []string{"claude", "opencode"} {
		if _, err := exec.LookPath(a); err == nil {
			return a
		}
	}
	return ""
}

func parseArgv(value string) ([]string, error) {
	var cmd []string
	if strings.HasPrefix(value, "[") {
		if err := json.Unmarshal([]byte(value), &cmd); err != nil {
			return nil, err
		}
	} else {
		cmd = strings.Fields(value)
	}
	if len(cmd) == 0 || cmd[0] == "" {
		return nil, errors.New("it is empty")
	}
	return cmd, nil
}

// A launcher can be a shell alias or function. gym then runs it through the user's interactive shell.
func shellLauncher(l []string) ([]string, error) {
	sh := os.Getenv("SHELL")
	notFound := fmt.Errorf("launcher %s is not on PATH, and your shell does not know it", l[0])
	if sh == "" {
		return nil, notFound
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-ic", "type "+shellQuote(l[0]))
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err != nil || !(strings.Contains(string(out), "alias") || strings.Contains(string(out), "function")) {
		return nil, notFound
	}
	var q []string
	for _, a := range l {
		q = append(q, shellQuote(a))
	}
	if filepath.Base(sh) == "fish" {
		return []string{sh, "-ic", strings.Join(q, " ") + " $argv"}, nil
	}
	return []string{sh, "-ic", strings.Join(q, " ") + ` "$@"`, "gym"}, nil
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./=:@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var modelToken = regexp.MustCompile(`^[A-Za-z0-9._:/@#+-]+$`)

func CheckModel(agent, model string, launcher []string) error {
	if agent == "" {
		agent = DetectAgent()
	}
	if !modelToken.MatchString(model) {
		return fmt.Errorf("model %q doesn't look like a model id", model)
	}
	if agent != "opencode" {
		return nil
	}
	if !strings.Contains(model, "/") {
		return fmt.Errorf("opencode models are written provider/model, e.g. from `opencode models`")
	}
	list, err := OpencodeModels(launcher)
	if err != nil {
		return fmt.Errorf("can't check the model: %w", err)
	}
	for _, m := range list {
		if m == model {
			return nil
		}
	}
	if near := MatchModels(list, model); len(near) > 0 {
		return fmt.Errorf("opencode doesn't list %q; did you mean: %s", model, strings.Join(near, ", "))
	}
	return fmt.Errorf("opencode doesn't list %q (see `opencode models`)", model)
}

func OpencodeModels(launcher []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t := tool{bin: "opencode"}
	if len(launcher) > 0 {
		var err error
		if t, err = findOpencode(ctx, launcher); err != nil {
			return nil, err
		}
	} else if _, err := exec.LookPath("opencode"); err != nil {
		return nil, errors.New("opencode is not on PATH")
	}
	cmd := t.cmd(ctx, "models")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("opencode models: %v", err)
	}
	seen := map[string]bool{}
	var list []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.Contains(f[0], "/") || !modelToken.MatchString(f[0]) || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		list = append(list, f[0])
	}
	if len(list) == 0 {
		return nil, errors.New("opencode models listed nothing")
	}
	return list, nil
}

func MatchModels(list []string, query string) []string {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return r == ' ' || r == '/' || r == '-' })
	var out []string
	for _, m := range list {
		lm := strings.ToLower(m)
		ok := len(words) > 0
		for _, w := range words {
			if !strings.Contains(lm, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

type Entry struct{ Key, Value, Source, Help string }

func ConfigEntries() ([]Entry, error) {
	lines, err := RawConfig()
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, k := range Keys {
		val, src := k.Default, "default"
		if v, ok := lines[k.Name]; ok {
			val, src = fmtVal(v), "config"
		} else if k.Name == "passes" {
			if v, ok := lines["merge_samples"]; ok {
				val, src = fmtVal(v), "config"
			}
		}
		out = append(out, Entry{k.Name, val, src, k.Help})
	}
	return out, nil
}

func ConfigLines() ([]string, error) {
	raw, err := RawConfig()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, k := range Keys {
		val, src := k.Default, "default"
		if v, ok := raw[k.Name]; ok {
			val, src = fmtVal(v), "config"
		} else if k.Name == "passes" {
			if v, ok := raw["merge_samples"]; ok {
				val, src = fmtVal(v), "config (as merge_samples)"
			}
		}
		if val == "" {
			switch k.Name {
			case "agent":
				val = "(detected: " + orNone(DetectAgent()) + ")"
			case "model":
				val = "(the agent's default)"
			default:
				val = "(unset)"
			}
		}
		out = append(out, fmt.Sprintf("%-14s %-42s %-8s %s", k.Name, val, src, k.Help))
	}
	for name := range raw {
		if _, ok := findKey(name); !ok {
			out = append(out, fmt.Sprintf("%-14s %-42s %-8s %s", name, fmtVal(raw[name]), "config", "unknown setting, ignored"))
		}
	}
	return out, nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func fmtVal(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		var p []string
		for _, e := range x {
			p = append(p, fmt.Sprint(e))
		}
		return strings.Join(p, " ")
	}
	return fmt.Sprint(v)
}

func ConfigPath() string { return filepath.Clean(paths.Config()) }
