package source

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/medunes/gym/internal/paths"
)

const AgentClaudeAI = "claude.ai"

const caRoot = "00000000-0000-4000-8000-000000000000"

type caConv struct {
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	Leaf      string  `json:"current_leaf_message_uuid"`
	Messages  []caMsg `json:"chat_messages"`
}

type caMsg struct {
	UUID        string    `json:"uuid"`
	Parent      string    `json:"parent_message_uuid"`
	Sender      string    `json:"sender"`
	Text        string    `json:"text"`
	CreatedAt   string    `json:"created_at"`
	Content     []caBlock `json:"content"`
	Attachments []struct {
		Name    string `json:"file_name"`
		Content string `json:"extracted_content"`
	} `json:"attachments"`
	Files []struct {
		Name string `json:"file_name"`
	} `json:"files"`
	FilesV2 []struct {
		Name string `json:"file_name"`
	} `json:"files_v2"`
}

var caStdFields = map[string]bool{"uuid": true, "parent_message_uuid": true, "sender": true, "text": true,
	"content": true, "created_at": true, "updated_at": true, "attachments": true, "files": true, "files_v2": true,
	"index": true, "truncated": true, "stop_reason": true}

type caBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
	IsError  bool            `json:"is_error"`
	Raw      json.RawMessage `json:"-"`
}

var caKnown = map[string]bool{"text": true, "thinking": true, "tool_use": true, "tool_result": true}

func (b *caBlock) UnmarshalJSON(d []byte) error {
	type plain caBlock
	var p plain
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	*b = caBlock(p)
	if !caKnown[b.Type] {
		b.Raw = append(json.RawMessage(nil), d...)
	}
	return nil
}

var (
	unknownMu sync.Mutex
	unknown   = map[string][2]int{}
)

func genericText(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var out []string
	var walk func(any, int)
	walk = func(v any, depth int) {
		if depth > 6 {
			return
		}
		switch x := v.(type) {
		case string:
			if t := strings.TrimSpace(x); t != "" {
				out = append(out, t)
			}
		case []any:
			for _, e := range x {
				walk(e, depth+1)
			}
		case map[string]any:
			for _, k := range []string{"title", "text", "transcript", "summary", "content", "value", "body"} {
				if e, ok := x[k]; ok {
					walk(e, depth+1)
				}
			}
		}
	}
	walk(v, 0)
	return strings.Join(out, "\n")
}

func noteUnknown(typ string, hasText bool) {
	unknownMu.Lock()
	defer unknownMu.Unlock()
	c := unknown[typ]
	c[0]++
	if hasText {
		c[1]++
	}
	unknown[typ] = c
}

func UnknownBlocks() string {
	unknownMu.Lock()
	defer unknownMu.Unlock()
	var parts []string
	for t, c := range unknown {
		if t == "" {
			t = "(no type)"
		}
		parts = append(parts, fmt.Sprintf("%s×%d (%d with text)", t, c[0], c[1]))
	}
	unknown = map[string][2]int{}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

type caHead struct {
	UUID      string            `json:"uuid"`
	Name      string            `json:"name"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
	Messages  []json.RawMessage `json:"chat_messages"`
}

func SplitExportRef(src string) (string, string) {
	if i := strings.LastIndex(src, "#"); i > 0 {
		return src[:i], src[i+1:]
	}
	return src, ""
}

func IsClaudeAIExport(p string) bool {
	p, _ = SplitExportRef(paths.Expand(p))
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	if st.IsDir() {
		_, err := os.Stat(filepath.Join(p, "conversations.json"))
		return err == nil
	}
	if strings.HasSuffix(strings.ToLower(p), ".zip") {
		return true
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	br := bufio.NewReader(f)
	for {
		c, err := br.ReadByte()
		if err != nil {
			return false
		}
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == 0xEF || c == 0xBB || c == 0xBF {
			continue
		}
		return c == '['
	}
}

func openConversations(p string) (io.ReadCloser, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return os.Open(filepath.Join(p, "conversations.json"))
	}
	if !strings.HasSuffix(strings.ToLower(p), ".zip") {
		return os.Open(p)
	}
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == "conversations.json" {
			rc, err := f.Open()
			if err != nil {
				zr.Close()
				return nil, err
			}
			return struct {
				io.Reader
				io.Closer
			}{rc, closers{rc, zr}}, nil
		}
	}
	zr.Close()
	return nil, fmt.Errorf("%s: no conversations.json inside (is this a Claude app data export?)", p)
}

type closers []io.Closer

func (c closers) Close() error {
	var first error
	for _, x := range c {
		if err := x.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func eachConv(p string, fn func(*json.Decoder) error) error {
	rc, err := openConversations(p)
	if err != nil {
		return err
	}
	defer rc.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(rc, 1<<20))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: conversations.json: %w", p, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return fmt.Errorf("%s: conversations.json is not a JSON array", p)
	}
	for dec.More() {
		if err := fn(dec); err != nil {
			return fmt.Errorf("%s: conversations.json: %w", p, err)
		}
	}
	return nil
}

func caUpdated(updated, created string) float64 {
	if t := toMs(updated); t > 0 {
		return t
	}
	return toMs(created)
}

func ClaudeAIList(p string) ([]Info, error) {
	p = paths.Expand(p)
	var out []Info
	err := eachConv(p, func(dec *json.Decoder) error {
		var h caHead
		if err := dec.Decode(&h); err != nil {
			return err
		}
		if h.UUID == "" || len(h.Messages) == 0 {
			return nil
		}
		title := strings.TrimSpace(h.Name)
		if title == "" {
			title = "(untitled) " + caOpening(h.Messages)
		}
		out = append(out, Info{Agent: AgentClaudeAI, ID: h.UUID, Title: title,
			Updated: caUpdated(h.UpdatedAt, h.CreatedAt), Path: p + "#" + h.UUID,
			Msgs: len(h.Messages), Preview: caFirstHuman(h.Messages)})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out, err
}

func caOpening(raw []json.RawMessage) string {
	var files []string
	for i, r := range raw {
		if i == 6 {
			break
		}
		var m caMsg
		if json.Unmarshal(r, &m) != nil {
			continue
		}
		t := m.Text
		for _, b := range m.Content {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				t = b.Text
				break
			}
			if b.Raw != nil {
				if g := genericText(b.Raw); g != "" {
					t = g
					break
				}
			}
		}
		if t = strings.Join(strings.Fields(t), " "); t != "" {
			if m.Sender == "assistant" {
				t = "assistant: " + t
			}
			return Short(t, 60)
		}
		for _, a := range m.Attachments {
			files = append(files, a.Name)
		}
		for _, f := range m.Files {
			files = append(files, f.Name)
		}
		for _, f := range m.FilesV2 {
			files = append(files, f.Name)
		}
	}
	if len(files) > 0 {
		return "[" + strings.Join(files, ", ") + "]"
	}
	return fmt.Sprintf("(no text in %d message(s); %s)", len(raw), caShape(raw))
}

func caFirstHuman(raw []json.RawMessage) string {
	for i, r := range raw {
		if i == 8 {
			break
		}
		var m caMsg
		if json.Unmarshal(r, &m) != nil || m.Sender == "assistant" {
			continue
		}
		t := m.Text
		for _, b := range m.Content {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				t = b.Text
				break
			}
		}
		if t = strings.Join(strings.Fields(t), " "); t != "" {
			return Short(t, 300)
		}
	}
	return ""
}

func caShape(raw []json.RawMessage) string {
	blocks := map[string]int{}
	fields := map[string]bool{}
	for _, r := range raw {
		var m map[string]json.RawMessage
		if json.Unmarshal(r, &m) != nil {
			continue
		}
		for k, v := range m {
			if !caStdFields[k] && !caEmpty(v) {
				fields[k] = true
			}
		}
		var bs []map[string]json.RawMessage
		_ = json.Unmarshal(m["content"], &bs)
		for _, b := range bs {
			var typ string
			_ = json.Unmarshal(b["type"], &typ)
			if typ == "text" && caEmpty(b["text"]) {
				typ = "empty text"
			}
			blocks[typ]++
		}
	}
	var bl, fl []string
	for t, n := range blocks {
		bl = append(bl, fmt.Sprintf("%s×%d", t, n))
	}
	for k := range fields {
		fl = append(fl, k)
	}
	sort.Strings(bl)
	sort.Strings(fl)
	out := "blocks: none"
	if len(bl) > 0 {
		out = "blocks: " + strings.Join(bl, " ")
	}
	if len(fl) > 0 {
		out += "; other fields: " + strings.Join(fl, " ")
	}
	return out
}

func caEmpty(v json.RawMessage) bool {
	switch strings.TrimSpace(string(v)) {
	case "", "null", `""`, "[]", "{}", "false", "0":
		return true
	}
	return false
}

func LoadClaudeAI(src string, since time.Duration) ([]*Session, error) {
	p, want := SplitExportRef(paths.Expand(src))
	if want != "" {
		out, err := LoadClaudeAIIDs(p, map[string]bool{want: true})
		if err == nil && len(out) == 0 {
			err = fmt.Errorf("conversation %s not in %s (or it has no messages)", want, p)
		}
		return out, err
	}
	cut := 0.0
	if since > 0 {
		cut = float64(time.Now().Add(-since).UnixMilli())
	}
	return loadCA(p, nil, cut)
}

func LoadClaudeAIIDs(p string, ids map[string]bool) ([]*Session, error) {
	return loadCA(paths.Expand(p), ids, 0)
}

func loadCA(p string, ids map[string]bool, cut float64) ([]*Session, error) {
	var out []*Session
	err := eachConv(p, func(dec *json.Decoder) error {
		var c caConv
		if err := dec.Decode(&c); err != nil {
			return err
		}
		if c.UUID == "" || (ids != nil && !ids[c.UUID]) {
			return nil
		}
		if cut > 0 && caUpdated(c.UpdatedAt, c.CreatedAt) < cut {
			return nil
		}
		if s := caSession(c, p); len(s.Msgs) > 0 {
			out = append(out, s)
		}
		return nil
	})
	return out, err
}

func caPath(c caConv) (path []caMsg, dropped int) {
	byID := make(map[string]int, len(c.Messages))
	linked := 0
	for i, m := range c.Messages {
		if m.UUID != "" {
			byID[m.UUID] = i
		}
		if m.Parent != "" {
			linked++
		}
	}
	if linked == 0 {
		return c.Messages, 0
	}
	// Edits and regenerations fork a chat. Keep the branch that the user ended on.
	leaf := -1
	if i, ok := byID[c.Leaf]; ok {
		leaf = i
	} else {
		best := -1.0
		for i, m := range c.Messages {
			if t := toMs(m.CreatedAt); t >= best {
				best, leaf = t, i
			}
		}
	}
	seen := map[int]bool{}
	for i := leaf; i >= 0 && !seen[i]; {
		seen[i] = true
		path = append(path, c.Messages[i])
		p := c.Messages[i].Parent
		if p == "" || p == caRoot {
			break
		}
		j, ok := byID[p]
		if !ok {
			return c.Messages, 0
		}
		i = j
	}
	for l, r := 0, len(path)-1; l < r; l, r = l+1, r-1 {
		path[l], path[r] = path[r], path[l]
	}
	return path, len(c.Messages) - len(path)
}

func caSession(c caConv, p string) *Session {
	s := &Session{Agent: AgentClaudeAI, ID: c.UUID, Title: strings.TrimSpace(c.Name), Path: p + "#" + c.UUID}
	msgs, dropped := caPath(c)
	if dropped > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d message(s) on abandoned branches (edits/regenerations) left out", dropped))
	}
	fallback := toMs(c.CreatedAt)
	for _, m := range msgs {
		role := "user"
		if m.Sender == "assistant" {
			role = "assistant"
		}
		ts := toMs(m.CreatedAt)
		if ts == 0 {
			ts = fallback
		}
		fallback = ts
		msg := Msg{TS: ts, Session: c.UUID, Role: role}
		for _, b := range m.Content {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					msg.Parts = append(msg.Parts, Part{T: "text", Text: b.Text})
				}
			case "thinking":
				if b.Thinking != "" {
					msg.Parts = append(msg.Parts, Part{T: "reasoning", Text: b.Thinking})
				}
			case "tool_use":
				var in any
				_ = json.Unmarshal(b.Input, &in)
				msg.Parts = append(msg.Parts, Part{T: "tool", Tool: b.Name, Input: toolInput(b.Name, in)})
			case "tool_result":
				var v any
				_ = json.Unmarshal(b.Content, &v)
				out := Clip(text(v), 4000)

				paired := false
				for i := len(msg.Parts) - 1; i >= 0; i-- {
					q := &msg.Parts[i]
					if q.T == "tool" && q.Output == "" && !q.Error && (q.Tool == b.Name || b.Name == "") {
						q.Output, q.Error, paired = out, b.IsError, true
						break
					}
				}
				if !paired {
					msg.Parts = append(msg.Parts, Part{T: "tool", Tool: b.Name, Output: out, Error: b.IsError})
				}
			default:
				g := genericText(b.Raw)
				noteUnknown(b.Type, g != "")
				if g != "" {
					msg.Parts = append(msg.Parts, Part{T: "text", Text: "[" + b.Type + "] " + g})
				}
			}
		}
		if len(msg.Parts) == 0 && strings.TrimSpace(m.Text) != "" {
			msg.Parts = append(msg.Parts, Part{T: "text", Text: m.Text})
		}
		if role == "user" {
			named := map[string]bool{}
			for _, a := range m.Attachments {
				named[a.Name] = true
				msg.Parts = append(msg.Parts, Part{T: "attachment", Tool: a.Name, Text: a.Content})
			}
			for _, f := range append(m.Files, m.FilesV2...) {
				if !named[f.Name] {
					named[f.Name] = true
					msg.Parts = append(msg.Parts, Part{T: "attachment", Tool: f.Name})
				}
			}
		}
		if len(msg.Parts) > 0 {
			s.Msgs = append(s.Msgs, msg)
		}
	}
	return s
}

func ExportsDir() string { return filepath.Join(paths.Gym(), "exports") }

func exportSessions() ([]Info, []string) {
	ents, err := os.ReadDir(ExportsDir())
	if err != nil {
		return nil, nil
	}
	var warns []string
	best := map[string]Info{}
	for _, e := range ents {
		p := filepath.Join(ExportsDir(), e.Name())
		if !IsClaudeAIExport(p) {
			continue
		}
		list, err := ClaudeAIList(p)
		if err != nil {
			warns = append(warns, "claude.ai export: "+err.Error())
		}
		for _, in := range list {
			if old, ok := best[in.ID]; !ok || in.Updated > old.Updated {
				best[in.ID] = in
			}
		}
	}
	out := make([]Info, 0, len(best))
	for _, in := range best {
		out = append(out, in)
	}
	return out, warns
}

func ImportExport(src string) (string, int, error) {
	src, _ = SplitExportRef(paths.Expand(src))
	if !IsClaudeAIExport(src) {
		return "", 0, fmt.Errorf("%s is not a Claude app export (a .zip, its folder, or conversations.json)", src)
	}
	list, err := ClaudeAIList(src)
	if err != nil {
		return "", 0, err
	}
	if err := paths.MkPrivate(paths.Gym()); err != nil {
		return "", 0, err
	}
	if err := paths.MkPrivate(ExportsDir()); err != nil {
		return "", 0, err
	}
	name := filepath.Base(src)
	st, err := os.Stat(src)
	if err != nil {
		return "", 0, err
	}
	if st.IsDir() {
		src, name = filepath.Join(src, "conversations.json"), name+".json"
	}
	dst := filepath.Join(ExportsDir(), name)
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return "", 0, err
	}
	if err := out.Close(); err != nil {
		return "", 0, err
	}
	return dst, len(list), os.Rename(tmp, dst)
}
