package source

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/medunes/gym/internal/paths"
)

const AgentCodex = "codex"

func CodexHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return paths.Expand(h)
	}
	return paths.Expand("~/.codex")
}

func codexSessionsDir() string { return filepath.Join(CodexHome(), "sessions") }

var (
	rolloutRe  = regexp.MustCompile(`^rollout-.*?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:_[^.]*)?\.jsonl(\.zst)?$`)
	exitCodeRe = regexp.MustCompile(`(?m)^(?:Exit code|Process exited with code):?\s*(-?\d+)`)
)

var ErrNoZstd = errors.New("compressed Codex session: install zstd to read it")

func IsCodexRollout(p string) bool {
	base := filepath.Base(p)
	if rolloutRe.MatchString(base) {
		return true
	}
	if !strings.HasSuffix(p, ".jsonl") {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		if l := bytes.TrimSpace(sc.Bytes()); len(l) > 0 {
			return bytes.Contains(l, []byte(`"type":"session_meta"`)) || bytes.Contains(l, []byte(`"type": "session_meta"`))
		}
	}
	return false
}

func openRollout(p string, limit int64) (io.ReadCloser, error) {
	if !strings.HasSuffix(p, ".zst") {
		f, err := os.Open(p)
		if err != nil || limit <= 0 {
			return f, err
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(f, limit), f}, nil
	}
	bin, err := exec.LookPath("zstd")
	if err != nil {
		return nil, ErrNoZstd
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, bin, "-dcq", p)
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	var r io.Reader = out
	if limit > 0 {
		r = io.LimitReader(out, limit)
	}
	return struct {
		io.Reader
		io.Closer
	}{r, closerFunc(func() error { cancel(); _ = cmd.Wait(); return nil })}, nil
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexItem struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     string          `json:"input"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
	Action    struct {
		Command []string `json:"command"`
	} `json:"action"`

	ID  string `json:"id"`
	Cwd string `json:"cwd"`

	Message string `json:"message"`
}

func codexInjected(t string) bool {
	t = strings.TrimSpace(t)
	return strings.HasPrefix(t, "<environment_context>") || strings.HasPrefix(t, "<user_instructions>") ||
		strings.HasPrefix(t, "# AGENTS.md instructions") || strings.HasPrefix(t, "<turn_aborted>")
}

func codexOutput(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var items []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &items) == nil {
			var b []string
			for _, it := range items {
				if it.Text != "" {
					b = append(b, it.Text)
				}
			}
			s = strings.Join(b, "\n")
		}
	}
	if strings.HasPrefix(strings.TrimSpace(s), "{") {
		var o struct {
			Output   string `json:"output"`
			Metadata struct {
				ExitCode *int `json:"exit_code"`
			} `json:"metadata"`
		}
		if json.Unmarshal([]byte(s), &o) == nil && (o.Output != "" || o.Metadata.ExitCode != nil) {
			return o.Output, o.Metadata.ExitCode != nil && *o.Metadata.ExitCode != 0
		}
	}
	if m := exitCodeRe.FindStringSubmatch(s); m != nil && m[1] != "0" {
		return s, true
	}
	return s, false
}

func codexCommand(name, args string) string {
	var a map[string]any
	if json.Unmarshal([]byte(args), &a) != nil {
		return Clip(args, 400)
	}
	for _, k := range []string{"command", "cmd"} {
		switch v := a[k].(type) {
		case []any:
			var parts []string
			for _, x := range v {
				parts = append(parts, fmt.Sprint(x))
			}
			if len(parts) >= 3 && (parts[0] == "bash" || parts[0] == "sh" || parts[0] == "zsh") && parts[1] == "-lc" {
				return Clip(strings.Join(parts[2:], " "), 400)
			}
			return Clip(strings.Join(parts, " "), 400)
		case string:
			return Clip(v, 400)
		}
	}
	return toolInput(name, a)
}

func LoadCodex(p string) (*Session, error) {
	rc, err := openRollout(p, 0)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	s := &Session{Agent: AgentCodex, Path: p}
	if m := rolloutRe.FindStringSubmatch(filepath.Base(p)); m != nil {
		s.ID = m[1]
	}
	calls := map[string][2]int{}
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var l codexLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		var it codexItem
		_ = json.Unmarshal(l.Payload, &it)
		ts := toMs(l.Timestamp)
		switch l.Type {
		case "session_meta":
			if it.ID != "" {
				s.ID = it.ID
			}
			s.Dir = it.Cwd
			continue
		case "compacted":
			s.Msgs = append(s.Msgs, Msg{TS: ts, Session: s.ID, Role: "user", Compaction: true})
			if strings.TrimSpace(it.Message) != "" {
				s.Msgs = append(s.Msgs, Msg{TS: ts, Session: s.ID, Role: "assistant", Summary: true, Parts: []Part{{T: "text", Text: it.Message}}})
			}
			continue
		case "response_item":
		default:
			continue
		}
		m := Msg{TS: ts, Session: s.ID, Role: "assistant"}
		switch it.Type {
		case "message":
			var b []string
			for _, c := range it.Content {
				if strings.TrimSpace(c.Text) != "" {
					b = append(b, c.Text)
				}
			}
			t := strings.Join(b, "\n")
			if t == "" {
				continue
			}
			switch it.Role {
			case "user":
				m.Role = "user"
				m.Parts = []Part{{T: "text", Text: t, Synthetic: codexInjected(t)}}
			case "assistant":
				m.Parts = []Part{{T: "text", Text: t}}
			default:
				continue
			}
		case "reasoning":
			var b []string
			for _, x := range it.Summary {
				b = append(b, x.Text)
			}
			if len(b) == 0 {
				continue
			}
			m.Parts = []Part{{T: "reasoning", Text: strings.Join(b, "\n")}}
		case "function_call", "custom_tool_call", "local_shell_call":
			name := it.Name
			in := codexCommand(name, it.Arguments)
			switch it.Type {
			case "custom_tool_call":
				in = Clip(it.Input, 400)
			case "local_shell_call":
				name, in = "shell", Clip(strings.Join(it.Action.Command, " "), 400)
			}
			m.Parts = []Part{{T: "tool", Tool: strings.ToLower(name), Input: in}}
			if it.CallID != "" {
				calls[it.CallID] = [2]int{len(s.Msgs), 0}
			}
		case "function_call_output", "custom_tool_call_output", "local_shell_call_output":
			out, failed := codexOutput(it.Output)
			if loc, ok := calls[it.CallID]; ok {
				p := &s.Msgs[loc[0]].Parts[loc[1]]
				p.Output, p.Error = Clip(out, 4000), failed
				continue
			}
			m.Parts = []Part{{T: "tool", Tool: "tool", Output: Clip(out, 4000), Error: failed}}
		default:
			continue
		}
		s.Msgs = append(s.Msgs, m)
	}
	if err := sc.Err(); err != nil {
		return s, fmt.Errorf("%s: %w", p, err)
	}
	for _, m := range s.Msgs {
		if m.Role == "user" && len(m.Parts) > 0 && !m.Parts[0].Synthetic && m.Parts[0].T == "text" {
			s.Title = Short(m.Parts[0].Text, 80)
			break
		}
	}
	return s, nil
}

func CodexSessions() ([]Info, []string) {
	root := codexSessionsDir()
	if _, err := os.Stat(root); err != nil {
		return nil, nil
	}
	var out []Info
	var noZstd int
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !rolloutRe.MatchString(d.Name()) {
			return nil
		}
		info, _ := d.Info()
		in := Info{Agent: AgentCodex, Path: p, ID: rolloutRe.FindStringSubmatch(d.Name())[1]}
		if info != nil {
			in.Updated = float64(info.ModTime().UnixMilli())
			if !strings.HasSuffix(p, ".zst") {
				in.Bytes = info.Size()
			}
		}
		rc, err := openRollout(p, 256<<10)
		if errors.Is(err, ErrNoZstd) {
			noZstd++
			in.Title = "(compressed: install zstd to read)"
			out = append(out, in)
			return nil
		}
		if err != nil {
			return nil
		}
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
		for sc.Scan() && in.Preview == "" {
			var l codexLine
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			var it codexItem
			_ = json.Unmarshal(l.Payload, &it)
			switch {
			case l.Type == "session_meta":
				if it.ID != "" {
					in.ID = it.ID
				}
				in.Dir = it.Cwd
			case l.Type == "response_item" && it.Type == "message" && it.Role == "user":
				for _, c := range it.Content {
					if t := strings.TrimSpace(c.Text); t != "" && !codexInjected(t) {
						in.Preview = Short(t, 300)
						in.Title = Short(t, 80)
						break
					}
				}
			}
		}
		rc.Close()
		if in.Title == "" {
			in.Title = "(no message)"
		}
		out = append(out, in)
		return nil
	})
	var warns []string
	if noZstd > 0 {
		warns = append(warns, fmt.Sprintf("codex: %d compressed sessions need zstd (apt install zstd)", noZstd))
	}
	return out, warns
}
