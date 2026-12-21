package source

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureCA = "../../testdata/claudeai/conversations.json"

func sinceFixture() time.Duration { return time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) }

func zipFixture(t *testing.T) string {
	t.Helper()
	zp := filepath.Join(t.TempDir(), "data-2026-12-21.zip")
	f, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, src := range map[string]string{"users.json": "", "conversations.json": fixtureCA} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if src == "" {
			io.WriteString(w, `[{"email_address":"someone@example.com"}]`)
			continue
		}
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(b)
	}
	zw.Close()
	f.Close()
	return zp
}

func ids(ss []*Session) string {
	var out []string
	for _, s := range ss {
		out = append(out, s.ID[len(s.ID)-1:])
	}
	return strings.Join(out, ",")
}

func TestClaudeAIExportForms(t *testing.T) {
	dir := t.TempDir()
	b, _ := os.ReadFile(fixtureCA)
	os.WriteFile(filepath.Join(dir, "conversations.json"), b, 0o600)
	for _, p := range []string{fixtureCA, dir, zipFixture(t)} {
		if !IsClaudeAIExport(p) {
			t.Fatalf("%s not detected as an export", p)
		}
		ss, err := LoadClaudeAI(p, sinceFixture())
		if err != nil {
			t.Fatal(p, err)
		}
		if got := ids(ss); got != "1,3,4,5" {
			t.Fatalf("%s: conversations %q, want 1,3,4,5 (2020 chat filtered by --since)", p, got)
		}
	}
	if IsClaudeAIExport("../../testdata/opencode-export.json") {
		t.Fatal("opencode export mistaken for a Claude app export")
	}
}

func TestClaudeAIBranchAndParts(t *testing.T) {
	ss, err := LoadClaudeAI(fixtureCA+"#6f1c2b0a-1111-4aaa-8bbb-000000000001", 0)
	if err != nil || len(ss) != 1 {
		t.Fatal(err, len(ss))
	}
	s := ss[0]
	var all []string
	for _, m := range s.Msgs {
		for _, p := range m.Parts {
			all = append(all, m.Role+"/"+p.T+"/"+p.Tool+"/"+p.Text+p.Output)
		}
	}
	joined := strings.Join(all, "\n")
	if strings.Contains(joined, "write it shorter") || strings.Contains(joined, "Shorter version") {
		t.Fatal("abandoned branch kept")
	}
	for _, want := range []string{"why three months and not six", "user/attachment/contract.txt/Mietvertrag", "assistant/tool/web_search/", "zum Nachteil des Mieters", "assistant/reasoning//"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
	if len(s.Msgs) != 4 || len(s.Notes) != 1 || !strings.Contains(s.Notes[0], "2 message(s)") {
		t.Fatalf("msgs %d notes %v", len(s.Msgs), s.Notes)
	}

	c := caConv{Messages: []caMsg{
		{UUID: "1", Parent: caRoot, CreatedAt: "2026-01-01T00:00:00Z"},
		{UUID: "2", Parent: "1", CreatedAt: "2026-01-01T00:01:00Z", Text: "old"},
		{UUID: "3", Parent: "1", CreatedAt: "2026-01-01T00:02:00Z", Text: "new"},
	}}
	path, dropped := caPath(c)
	if len(path) != 2 || path[1].Text != "new" || dropped != 1 {
		t.Fatalf("path %+v dropped %d", path, dropped)
	}
}

func TestClaudeAIOldFormatAndList(t *testing.T) {
	ss, err := LoadClaudeAI(fixtureCA+"#6f1c2b0a-5555-4aaa-8bbb-000000000005", 0)
	if err != nil {
		t.Fatal(err)
	}
	m := ss[0].Msgs
	if len(m) != 3 || m[0].Parts[0].T != "text" || m[0].Parts[1].T != "attachment" || m[0].Parts[1].Tool != "revenue.xlsx" {
		t.Fatalf("old-format messages: %+v", m)
	}
	l, err := ClaudeAIList(fixtureCA)
	if err != nil || len(l) != 5 || l[0].Title != "gym chunk" || l[1].Title != "(untitled) hi" {
		t.Fatalf("list %v %+v", err, l)
	}
}

func TestExportsDirDedupes(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	os.MkdirAll(ExportsDir(), 0o700)
	b, _ := os.ReadFile(fixtureCA)
	os.WriteFile(filepath.Join(ExportsDir(), "older.json"), b, 0o600)
	zp := zipFixture(t)
	zb, _ := os.ReadFile(zp)
	os.WriteFile(filepath.Join(ExportsDir(), "newer.zip"), zb, 0o600)
	os.WriteFile(filepath.Join(ExportsDir(), "notes.txt"), []byte("not an export"), 0o600)
	got, warns := exportSessions()
	if len(got) != 5 || len(warns) != 0 {
		t.Fatalf("got %d conversations, warns %v", len(got), warns)
	}
}

func TestCAOpening(t *testing.T) {
	raw := func(ss ...string) []json.RawMessage {
		var out []json.RawMessage
		for _, s := range ss {
			out = append(out, json.RawMessage(s))
		}
		return out
	}
	cases := map[string][]json.RawMessage{
		"[diagram.png]": raw(`{"sender":"human","text":"","content":[],"files":[{"file_name":"diagram.png"}]}`, `{"sender":"assistant","text":"","content":[]}`),
		"second try":    raw(`{"sender":"human","text":"","content":[{"type":"text","text":"  "}]}`, `{"sender":"human","content":[{"type":"text","text":"second  try"}]}`),
		"(no text in 2 message(s); blocks: empty text×1 image×1; other fields: input_mode)": raw(
			`{"sender":"human","text":"","input_mode":"voice","content":[{"type":"image","source":{}}]}`,
			`{"sender":"assistant","text":"","stop_reason":"end_turn","content":[{"type":"text","text":""}]}`),
	}
	for want, in := range cases {
		if got := caOpening(in); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
}

func TestUnknownBlockTypes(t *testing.T) {
	UnknownBlocks()
	c := caConv{UUID: "u", Messages: []caMsg{
		{Sender: "human", Content: mustBlocks(t, `[{"type":"future_note","title":"Voice","transcript":"why does the handshake need three packets"},{"type":"picture","source":{"media_type":"image/png"}}]`)},
		{Sender: "assistant", Content: mustBlocks(t, `[{"type":"text","text":"Because both sides must confirm the other's sequence number."}]`)},
	}}
	s := caSession(c, "x")
	if len(s.Msgs) != 2 || s.Msgs[0].Parts[0].Text != "[future_note] Voice\nwhy does the handshake need three packets" {
		t.Fatalf("generic text lost: %+v", s.Msgs)
	}
	if got := UnknownBlocks(); got != "future_note×1 (1 with text), picture×1 (0 with text)" {
		t.Fatalf("report %q", got)
	}
}

func mustBlocks(t *testing.T, js string) []caBlock {
	t.Helper()
	var b []caBlock
	if err := json.Unmarshal([]byte(js), &b); err != nil {
		t.Fatal(err)
	}
	return b
}
