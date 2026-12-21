package source

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func td(name string) string { return filepath.Join("..", "..", "testdata", name) }

func TestClaude(t *testing.T) {
	s, err := LoadClaude(td("claude-mini.jsonl"), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Prepare()
	if got := s.Compactions(); got != 1 {
		t.Fatalf("compactions=%d want 1", got)
	}
	var users, errs, aborts, summaries int
	for _, m := range s.Msgs {
		for _, p := range m.Parts {
			if p.T == "text" && m.Role == "user" && !p.Synthetic {
				users++
			}
			if p.T == "tool" && p.Error {
				errs++
				if !strings.Contains(p.Output, "ArrowInvalid") {
					t.Fatalf("tool output not paired: %q", p.Output)
				}
			}
		}
		if m.Aborted {
			aborts++
		}
		if m.Summary {
			summaries++
		}
	}

	if users != 3 || errs != 1 || aborts != 1 || summaries != 1 {
		t.Fatalf("users=%d errs=%d aborts=%d summaries=%d", users, errs, aborts, summaries)
	}
	if s.Dir != "/tmp/demo" || s.Title == "" {
		t.Fatalf("meta: %+v", s)
	}
}

func TestOpencodeExport(t *testing.T) {
	s, err := LoadOpencodeExport(td("opencode-export.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "ses_fixture01" || s.Compactions() != 1 || len(s.Msgs) != 6 {
		t.Fatalf("got id=%s comp=%d msgs=%d", s.ID, s.Compactions(), len(s.Msgs))
	}
	if !s.Msgs[3].Summary {
		t.Fatal("summary not detected")
	}
}

func TestOpencodeSQLite(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 CLI not installed")
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "opencode.db")
	ddl := `
create table session(id text primary key, parent_id text, title text, directory text, time_created int, time_updated int);
create table message(id text primary key, session_id text, time_created int, data text);
create table part(id text primary key, message_id text, session_id text, time_created int, data text);
insert into session values('ses_A', null, 'main', '/w', 1796119200000, 1796119300000);
insert into session values('ses_B', 'ses_A', 'sub', '/w', 1796119201000, 1796119201000);
insert into message values('m1','ses_A',1796119200000,'{"role":"user","time":{"created":1796119200000}}');
insert into part values('p1','m1','ses_A',1,'{"type":"text","text":"why does the join drop rows?"}');
insert into message values('m2','ses_A',1796119210000,'{"role":"assistant","time":{"created":1796119210000}}');
insert into part values('p2','m2','ses_A',2,'{"type":"tool","tool":"bash","state":{"status":"error","input":{"command":"psql -f q.sql"},"error":"ERROR: column x does not exist"}}');
insert into message values('m3','ses_A',1796119220000,'{"role":"user","time":{"created":1796119220000}}');
insert into part values('p3','m3','ses_A',3,'{"type":"compaction"}');
insert into message values('m4','ses_B',1796119205000,'{"role":"assistant","time":{"created":1796119205000}}');
insert into part values('p4','m4','ses_B',4,'{"type":"text","text":"subagent looked at the schema"}');
`
	cmd := exec.Command("sqlite3", db)
	cmd.Stdin = strings.NewReader(ddl)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Setenv("GYM_OPENCODE_DB", db)
	s, err := LoadOpencode("ses_A", true)
	if err != nil {
		t.Fatal(err)
	}
	s.Prepare()
	if s.Title != "main" || s.Compactions() != 1 || len(s.Msgs) != 4 {
		t.Fatalf("title=%s comp=%d msgs=%d", s.Title, s.Compactions(), len(s.Msgs))
	}
	if !s.Msgs[1].Sub {
		t.Fatalf("subagent message should interleave by time: %+v", s.Msgs[1])
	}
	infos, err := OpencodeSessions()
	if err != nil || len(infos) != 1 {
		t.Fatalf("sessions=%v err=%v", infos, err)
	}
	_ = os.Remove(db)
}
