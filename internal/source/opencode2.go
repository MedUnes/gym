package source

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/medunes/gym/internal/paths"
)

func (d *ocDB) v2() bool { return d.tables["session_v2"] && d.tables["session_message"] }

func opencode2Sessions(d *ocDB) ([]Info, error) {
	rows, err := sqlQuery(d.path, `select s.id, s.title, s.directory, s.time_updated,
  (select count(*) from session_message m where m.session_id = s.id and m.type in ('user','assistant')) as msgs,
  (select json_extract(m.data, '$.text') from session_message m where m.session_id = s.id and m.type = 'user' order by m.seq limit 1) as first
from session_v2 s
where s.parent_id is null and s.time_archived is null
order by s.time_updated desc limit 5000`)
	if err != nil {
		return nil, fmt.Errorf("opencode 2.x database %s: %w", d.path, err)
	}
	own := paths.Gym() + string(os.PathSeparator)
	var out []Info
	for _, r := range rows {
		dir := str(r["directory"])
		if strings.HasPrefix(dir+string(os.PathSeparator), own) {
			continue
		}
		id := str(r["id"])
		title := str(r["title"])
		first := strings.Join(strings.Fields(str(r["first"])), " ")
		if title == "" {
			title = Short(first, 80)
		}
		n := 0
		fmt.Sscan(str(r["msgs"]), &n)
		out = append(out, Info{Agent: "opencode", ID: id, Title: title, Dir: dir, Updated: toMs(r["time_updated"]),
			Path: id, Msgs: n, Preview: Short(first, 300)})
	}
	return out, nil
}

func isV2Export(ms []any) bool {
	for _, x := range ms {
		if m, ok := x.(obj); ok {
			_, hasInfo := m["info"]
			return !hasInfo && str(m["type"]) != ""
		}
	}
	return false
}

func oc2Msgs(ms []any, sid string) []Msg {
	var out []Msg
	last := 0.0
	for _, x := range ms {
		m, ok := x.(obj)
		if !ok {
			continue
		}
		ts := toMs(mget(m, "time")["created"])
		if ts == 0 {
			ts = last
		}
		last = ts
		msg := Msg{TS: ts, Session: sid}
		switch str(m["type"]) {
		case "user":
			msg.Role = "user"
			if t := text(m["text"]); strings.TrimSpace(t) != "" {
				msg.Parts = append(msg.Parts, Part{T: "text", Text: t, Synthetic: hasPrefixAny(t, ocSynth...)})
			}
			if fs, ok := m["files"].([]any); ok {
				for _, f := range fs {
					if fm, ok := f.(obj); ok {
						name := str(fm["name"])
						if name == "" {
							name = filepath.Base(str(fm["uri"]))
						}
						msg.Parts = append(msg.Parts, Part{T: "attachment", Tool: name})
					}
				}
			}
		case "shell":
			msg.Role = "user"
			exit := 0
			fmt.Sscan(str(m["exit"]), &exit)
			t := "$ " + str(m["command"])
			if o := strings.TrimSpace(text(mget(m, "output")["output"])); o != "" {
				t += "\n" + Clip(o, 1000)
			}
			if exit != 0 {
				t += fmt.Sprintf("\n[exit %d]", exit)
			}
			msg.Parts = append(msg.Parts, Part{T: "shell", Text: t})
		case "assistant":
			msg.Role = "assistant"
			cs, _ := m["content"].([]any)
			for _, c := range cs {
				p, ok := c.(obj)
				if !ok {
					continue
				}
				switch str(p["type"]) {
				case "text":
					msg.Parts = append(msg.Parts, Part{T: "text", Text: text(p["text"])})
				case "reasoning":
					msg.Parts = append(msg.Parts, Part{T: "reasoning", Text: text(p["text"])})
				case "tool":
					st := mget(p, "state")
					var out []string
					if items, ok := st["content"].([]any); ok {
						for _, it := range items {
							if im, ok := it.(obj); ok && str(im["type"]) == "text" {
								out = append(out, text(im["text"]))
							}
						}
					}
					failed := str(st["status"]) == "error"
					if failed {
						if e := mget(st, "error"); str(e["message"]) != "" {
							out = append([]string{str(e["message"])}, out...)
						}
					}
					name := strings.ToLower(str(p["name"]))
					msg.Parts = append(msg.Parts, Part{T: "tool", Tool: name, Input: toolInput(name, st["input"]),
						Output: Clip(strings.Join(out, "\n"), 4000), Error: failed})
				}
			}
			if e := mget(m, "error"); str(e["message"]) != "" {
				if strings.Contains(strings.ToLower(str(e["type"])+str(e["message"])), "abort") {
					msg.Aborted = true
				} else {
					msg.Parts = append(msg.Parts, Part{T: "tool", Tool: "provider", Output: str(e["message"]), Error: true})
				}
			}
		case "compaction":
			out = append(out, Msg{TS: ts, Session: sid, Role: "user", Compaction: true})
			if s := text(m["summary"]); strings.TrimSpace(s) != "" && str(m["status"]) == "completed" {
				out = append(out, Msg{TS: ts, Session: sid, Role: "assistant", Summary: true, Parts: []Part{{T: "text", Text: s}}})
			}
			continue
		default:
			continue
		}
		if len(msg.Parts) > 0 || msg.Aborted {
			out = append(out, msg)
		}
	}
	return out
}
