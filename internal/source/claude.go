package source

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var ccWrap = []string{"<task-notification", "<local-command-", "<teammate-message", "<system-reminder",
	"<command-message", "<command-name", "<command-args", "<user-memory-input", "Caveat:"}

func eachLine(path string, fn func([]byte) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && !fn(bytes.TrimRight(line, "\r\n")) {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func ccRecords(path string, skipSidechain bool) ([]obj, string, error) {
	recs := map[string]obj{}
	var order []string
	title := ""
	err := eachLine(path, func(line []byte) bool {
		t := bytes.TrimSpace(line)
		if len(t) == 0 || t[0] != '{' {
			return true
		}
		var d obj
		if json.Unmarshal(t, &d) != nil {
			return true
		}
		if d["type"] == "ai-title" && title == "" {
			title = str(d["title"])
			if title == "" {
				title = str(d["aiTitle"])
			}
		}
		u, _ := d["uuid"].(string)
		if u == "" || (skipSidechain && d["isSidechain"] == true) {
			return true
		}
		if first, ok := recs[u]; ok {
			for k, v := range d {
				if v != nil && v != "" {
					first[k] = v
				}
			}
			return true
		}
		recs[u] = d
		order = append(order, u)
		return true
	})
	out := make([]obj, 0, len(order))
	for _, u := range order {
		out = append(out, recs[u])
	}
	return out, title, err
}

func toolInput(name string, in any) string {
	if m, ok := in.(obj); ok {
		for _, k := range []string{"command", "cmd"} {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
		for _, k := range []string{"file_path", "filePath", "path", "notebook_path"} {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
	}
	if in == nil {
		return ""
	}
	return jsonStr(in)
}

func LoadClaude(path string, withSubs bool) (*Session, error) {
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	msgs, title, dir, err := ccLoad(path, id, false, true)
	if err != nil {
		return nil, err
	}
	s := &Session{Agent: "claude", ID: id, Title: title, Dir: dir, Path: path}
	if withSubs {
		subDir := strings.TrimSuffix(path, ".jsonl")
		var subs []string
		_ = filepath.WalkDir(subDir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
				subs = append(subs, p)
			}
			return nil
		})
		sort.Strings(subs)
		for _, sp := range subs {
			sm, _, _, err := ccLoad(sp, id, true, false)
			if err == nil {
				msgs = append(msgs, sm...)
			}
		}
		if len(subs) > 0 {
			s.Notes = append(s.Notes, "included subagent transcripts")
		}
	}
	if s.Title == "" {
		for _, m := range msgs {
			if m.Role == "user" && !m.Sub && len(m.Parts) > 0 && !m.Parts[0].Synthetic && m.Parts[0].T == "text" {
				s.Title = Clip(strings.Join(strings.Fields(m.Parts[0].Text), " "), 70)
				break
			}
		}
	}
	s.Msgs = msgs
	return s, nil
}

func ccLoad(path, sid string, sub, skipSidechain bool) ([]Msg, string, string, error) {
	recs, title, err := ccRecords(path, skipSidechain)
	if err != nil {
		return nil, "", "", err
	}
	var msgs []Msg
	toolLoc := map[string][2]int{}
	cwd := ""
	for _, d := range recs {
		if cwd == "" {
			cwd = str(d["cwd"])
		}
		ts := toMs(d["timestamp"])
		ty := str(d["type"])
		if ty == "system" && d["subtype"] == "compact_boundary" {
			msgs = append(msgs, Msg{TS: ts, Session: sid, Sub: sub, Role: "system", Compaction: true})
			continue
		}
		content := mget(d, "message")["content"]
		blocks, ok := content.([]any)
		if !ok {
			blocks = []any{obj{"type": "text", "text": text(content)}}
		}
		switch {
		case ty == "user" && d["isCompactSummary"] == true:
			msgs = append(msgs, Msg{TS: ts, Session: sid, Sub: sub, Role: "assistant", Summary: true,
				Parts: []Part{{T: "text", Text: text(content)}}})
		case ty == "user":
			var parts []Part
			aborted := false
			meta := d["isMeta"] == true
			for _, b := range blocks {
				bm, ok := b.(obj)
				if !ok {
					continue
				}
				switch bm["type"] {
				case "tool_result":
					id, _ := bm["tool_use_id"].(string)
					if loc, ok := toolLoc[id]; ok {
						p := &msgs[loc[0]].Parts[loc[1]]
						p.Output = text(bm["content"])
						p.Error = bm["is_error"] == true
					}
				case "text":
					t := strings.TrimSpace(text(bm["text"]))
					if t == "" {
						continue
					}
					switch {
					case strings.HasPrefix(t, "[Request interrupted by user"):
						aborted = true
					case hasPrefixAny(t, "<bash-input", "<bash-stdout", "<bash-stderr"):
						parts = append(parts, Part{T: "shell", Text: t})
					default:
						parts = append(parts, Part{T: "text", Text: t, Synthetic: meta || hasPrefixAny(t, ccWrap...)})
					}
				}
			}
			if len(parts) > 0 || aborted {
				msgs = append(msgs, Msg{TS: ts, Session: sid, Sub: sub, Role: "user", Parts: parts, Aborted: aborted})
			}
		case ty == "assistant" && d["isApiErrorMessage"] != true:
			var parts []Part
			var ids []string
			for _, b := range blocks {
				bm, ok := b.(obj)
				if !ok {
					continue
				}
				switch bm["type"] {
				case "text":
					if t := text(bm["text"]); strings.TrimSpace(t) != "" {
						parts = append(parts, Part{T: "text", Text: t})
					}
				case "thinking":
					parts = append(parts, Part{T: "reasoning", Text: text(bm["thinking"])})
				case "tool_use":
					name := str(bm["name"])
					parts = append(parts, Part{T: "tool", Tool: strings.ToLower(name), Input: toolInput(name, bm["input"])})
					id, _ := bm["id"].(string)
					ids = append(ids, id)
				}
			}
			if len(parts) > 0 {
				msgs = append(msgs, Msg{TS: ts, Session: sid, Sub: sub, Role: "assistant", Parts: parts})
				idx, k := len(msgs)-1, 0
				for j := range msgs[idx].Parts {
					if msgs[idx].Parts[j].T == "tool" {
						if k < len(ids) && ids[k] != "" {
							toolLoc[ids[k]] = [2]int{idx, j}
						}
						k++
					}
				}
			}
		}
	}
	return msgs, title, cwd, nil
}

func ClaudeSessions() []Info {
	files, _ := filepath.Glob(filepath.Join(claudeProjects(), "*", "*.jsonl"))
	var out []Info
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		cwd, first := "", ""
		i := 0
		_ = eachLine(f, func(line []byte) bool {
			i++
			if i > 200 || (cwd != "" && first != "") {
				return false
			}
			var d obj
			if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &d) != nil {
				return true
			}
			if cwd == "" {
				cwd = str(d["cwd"])
			}
			if first == "" && d["type"] == "user" && d["isMeta"] != true {
				if c, ok := mget(d, "message")["content"].(string); ok && !strings.HasPrefix(c, "<") {
					first = Clip(strings.Join(strings.Fields(c), " "), 60)
				}
			}
			return true
		})
		out = append(out, Info{Agent: "claude", ID: strings.TrimSuffix(filepath.Base(f), ".jsonl"), Title: first,
			Dir: cwd, Updated: float64(st.ModTime().UnixMilli()), Path: f, Bytes: st.Size()})
	}
	return out
}
