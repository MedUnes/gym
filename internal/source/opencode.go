package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/medunes/gym/internal/paths"
)

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var ErrNoSQLite = errors.New("sqlite3 CLI not found (Debian/Ubuntu: sudo apt install sqlite3)")

func sqlQuery(db, q string) ([]obj, error) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		return nil, ErrNoSQLite
	}
	cmd := exec.Command(bin, "-readonly", "-json", "-cmd", ".timeout 5000", db, q)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("sqlite3: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var rows []obj
	if err := dec.Decode(&rows); err != nil {
		return nil, fmt.Errorf("sqlite3 json: %w", err)
	}
	return rows, nil
}

type ocDB struct {
	path   string
	tables map[string]bool
	cols   map[string]map[string]bool
}

func openOC(path string) (*ocDB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	rows, err := sqlQuery(path, "select name from sqlite_master where type='table'")
	if err != nil {
		return nil, err
	}
	d := &ocDB{path: path, tables: map[string]bool{}, cols: map[string]map[string]bool{}}
	for _, r := range rows {
		d.tables[str(r["name"])] = true
	}
	return d, nil
}

func (d *ocDB) colset(t string) map[string]bool {
	if c, ok := d.cols[t]; ok {
		return c
	}
	c := map[string]bool{}
	if d.tables[t] {
		rows, _ := sqlQuery(d.path, `select name from pragma_table_info('`+t+`')`)
		for _, r := range rows {
			c[str(r["name"])] = true
		}
	}
	d.cols[t] = c
	return c
}

func (d *ocDB) v1() bool { return d.tables["session"] && d.tables["message"] && d.tables["part"] }

func jsonCol(v any) obj {
	switch x := v.(type) {
	case obj:
		return x
	case string:
		dec := json.NewDecoder(strings.NewReader(x))
		dec.UseNumber()
		var m obj
		if dec.Decode(&m) == nil {
			return m
		}
	}
	return obj{}
}

func (d *ocDB) messages(sid string, sub bool) ([]Msg, error) {
	mc, pc := d.colset("message"), d.colset("part")
	mt := "rowid"
	if mc["time_created"] {
		mt = "time_created"
	}
	rows, err := sqlQuery(d.path, fmt.Sprintf("select id, data, %s as t from message where session_id='%s' order by %s, id", mt, sid, mt))
	if err != nil {
		return nil, err
	}
	po := "p.id"
	if pc["time_created"] {
		po = "p.time_created, p.id"
	}
	prows, err := sqlQuery(d.path, fmt.Sprintf("select p.message_id as mid, p.data as data from part p join message m on m.id = p.message_id where m.session_id='%s' order by %s", sid, po))
	if err != nil {
		return nil, err
	}
	parts := map[string][]obj{}
	for _, r := range prows {
		parts[str(r["mid"])] = append(parts[str(r["mid"])], jsonCol(r["data"]))
	}
	out := make([]Msg, 0, len(rows))
	for _, r := range rows {
		fb := 0.0
		if mt == "time_created" {
			fb = toMs(r["t"])
		}
		out = append(out, ocMsg(jsonCol(r["data"]), parts[str(r["id"])], sid, sub, fb))
	}
	return out, nil
}

func (d *ocDB) children(sid string, seen map[string]bool) []string {
	if !d.colset("session")["parent_id"] {
		return nil
	}
	rows, err := sqlQuery(d.path, fmt.Sprintf("select id from session where parent_id='%s'", sid))
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range rows {
		k := str(r["id"])
		if seen[k] || !safeID.MatchString(k) {
			continue
		}
		seen[k] = true
		out = append(out, k)
		out = append(out, d.children(k, seen)...)
	}
	return out
}

var ocSynth = []string{"Continue if you have next steps", "The previous request exceeded the provider"}

func ocMsg(info obj, parts []obj, sid string, sub bool, fallbackTS float64) Msg {
	role := str(info["role"])
	if role == "" {
		role = "?"
	}
	ts := toMs(mget(info, "time")["created"])
	if ts == 0 {
		ts = fallbackTS
	}
	m := Msg{TS: ts, Session: sid, Sub: sub, Role: role}
	if e, ok := info["error"].(obj); ok && strings.Contains(strings.ToLower(str(e["name"])), "abort") {
		m.Aborted = true
	}
	for _, p := range parts {
		switch p["type"] {
		case "compaction":
			m.Compaction = true
		case "text":
			t := text(p["text"])
			m.Parts = append(m.Parts, Part{T: "text", Text: t, Synthetic: p["synthetic"] == true || hasPrefixAny(t, ocSynth...)})
		case "reasoning":
			m.Parts = append(m.Parts, Part{T: "reasoning", Text: text(p["text"])})
		case "tool":
			st := mget(p, "state")
			out := text(st["output"])
			if e := text(st["error"]); e != "" && out == "" {
				out = e
			}
			name := strings.ToLower(str(p["tool"]))
			m.Parts = append(m.Parts, Part{T: "tool", Tool: name, Input: toolInput(name, st["input"]),
				Output: out, Error: str(st["status"]) == "error"})
		}
	}
	m.Summary = role == "assistant" && info["summary"] == true
	return m
}

func LoadOpencode(sid string, withSubs bool) (*Session, error) {
	if !safeID.MatchString(sid) {
		return nil, fmt.Errorf("bad opencode session id %q", sid)
	}
	db, err := openOC(opencodeDB())
	if err == nil && db.v1() && !db.v2() {
		msgs, err := db.messages(sid, false)
		if err != nil {
			return nil, err
		}
		if len(msgs) > 0 {
			s := &Session{Agent: "opencode", ID: sid}
			if rows, err := sqlQuery(db.path, fmt.Sprintf("select * from session where id='%s'", sid)); err == nil && len(rows) > 0 {
				s.Title, s.Dir = str(rows[0]["title"]), str(rows[0]["directory"])
			}
			if withSubs {
				kids := db.children(sid, map[string]bool{})
				for _, k := range kids {
					km, err := db.messages(k, true)
					if err == nil {
						msgs = append(msgs, km...)
					}
				}
				if len(kids) > 0 {
					s.Notes = append(s.Notes, fmt.Sprintf("included %d subagent sessions", len(kids)))
				}
			}
			s.Msgs = msgs
			return s, nil
		}
	}
	if errors.Is(err, ErrNoSQLite) {
		return nil, err
	}
	if p, xerr := exportViaCLI(sid); xerr == nil {
		s, lerr := LoadOpencodeExport(p)
		if lerr == nil {
			s.Notes = append(s.Notes, "read via `opencode export`; subagent sessions not included")
		}
		return s, lerr
	}
	return nil, fmt.Errorf("opencode session %s not found in %s or via `opencode export`", sid, opencodeDB())
}

func exportViaCLI(sid string) (string, error) {
	bin, err := exec.LookPath("opencode")
	if err != nil {
		return "", err
	}
	for _, args := range [][]string{{"session", "export", sid}, {"export", sid}} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stdin = strings.NewReader("")
		out, err := cmd.Output()
		cancel()
		if err == nil && bytes.Contains(out, []byte(`"messages"`)) {
			f, err := os.CreateTemp("", "gym-oc-*.json")
			if err != nil {
				return "", err
			}
			if i := bytes.IndexByte(out, '{'); i > 0 {
				out = out[i:]
			}
			_, _ = f.Write(out)
			f.Close()
			return f.Name(), nil
		}
	}
	return "", errors.New("opencode export failed")
}

func LoadOpencodeExport(path string) (*Session, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if i := bytes.IndexByte(raw, '{'); i > 0 {
		raw = raw[i:]
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var d obj
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("%s: not JSON: %w", path, err)
	}
	ms, ok := d["messages"].([]any)
	if !ok {
		return nil, fmt.Errorf("%s: not an opencode export (no .messages)", path)
	}
	info := mget(d, "info")
	sid := str(info["id"])
	if sid == "" {
		sid = strings.TrimSuffix(strings.TrimSuffix(baseName(path), ".json"), ".export")
	}
	s := &Session{Agent: "opencode", ID: sid, Title: str(info["title"]), Dir: str(info["directory"]), Path: path}
	if s.Dir == "" {
		s.Dir = str(mget(info, "location")["directory"])
	}
	if isV2Export(ms) {
		s.Msgs = oc2Msgs(ms, sid)
		return s, nil
	}
	for _, x := range ms {
		m, ok := x.(obj)
		if !ok {
			continue
		}
		var parts []obj
		if ps, ok := m["parts"].([]any); ok {
			for _, p := range ps {
				if pm, ok := p.(obj); ok {
					parts = append(parts, pm)
				}
			}
		}
		s.Msgs = append(s.Msgs, ocMsg(mget(m, "info"), parts, sid, false, 0))
	}
	return s, nil
}

func OpencodeSessions() ([]Info, error) {
	db, err := openOC(opencodeDB())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no database at %s (%w); set GYM_OPENCODE_DB or OPENCODE_DATA if opencode stores it elsewhere", opencodeDB(), os.ErrNotExist)
		}
		return nil, err
	}
	if db.v2() {
		return opencode2Sessions(db)
	}
	if !db.v1() {
		var names []string
		for t := range db.tables {
			names = append(names, t)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("%s has no opencode 1.x session/message/part tables (found: %s); export sessions with `opencode export <id> > s.json` and scan the files",
			opencodeDB(), strings.Join(names, ", "))
	}
	c := db.colset("session")
	q := "select * from session"
	if c["parent_id"] {
		q += " where parent_id is null"
	}
	rows, err := sqlQuery(db.path, q)
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, r := range rows {
		up := toMs(r["time_updated"])
		if up == 0 {
			up = toMs(r["time_created"])
		}
		out = append(out, Info{Agent: "opencode", ID: str(r["id"]), Title: str(r["title"]), Dir: str(r["directory"]), Updated: up})
	}
	return out, nil
}

type Info struct {
	Agent   string
	ID      string
	Title   string
	Dir     string
	Updated float64
	Path    string
	Msgs    int
	Bytes   int64
	Preview string
}

func AllSessions() ([]Info, []string) {
	var warns []string
	all := ClaudeSessions()
	oc, err := OpencodeSessions()
	if err != nil {

		_, lookErr := exec.LookPath("opencode")
		if !errors.Is(err, os.ErrNotExist) || lookErr == nil {
			warns = append(warns, "opencode: "+err.Error())
		}
	}
	for _, s := range oc {

		// Skip the sessions of gym's own opencode agent.
		if s.Dir != "" && strings.HasPrefix(s.Dir, paths.Gym()+string(os.PathSeparator)) {
			continue
		}
		all = append(all, s)
	}
	cx, cxWarns := CodexSessions()
	all = append(all, cx...)
	warns = append(warns, cxWarns...)
	ex, exWarns := exportSessions()
	all = append(all, ex...)
	warns = append(warns, exWarns...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Updated > all[j].Updated })
	return all, warns
}

func Since(all []Info, d time.Duration) []Info {
	if d <= 0 {
		return all
	}
	cut := float64(time.Now().Add(-d).UnixMilli())
	var out []Info
	for _, s := range all {
		if s.Updated >= cut {
			out = append(out, s)
		}
	}
	return out
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
