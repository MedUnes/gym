package source

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const v2export = "../../testdata/opencode2-export.json"

func TestOpencode2(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 not installed")
	}
	t.Setenv("GYM_HOME", t.TempDir())
	db := filepath.Join(t.TempDir(), "opencode.db")
	t.Setenv("GYM_OPENCODE_DB", db)
	gymDir := filepath.Join(os.Getenv("GYM_HOME"), "opencode-agent")
	sql := `create table session_v2 (id text primary key, project_id text, parent_id text, directory text, title text, time_created integer, time_updated integer, time_archived integer);
create table session_message (id text primary key, session_id text, type text, seq integer, time_created integer, time_updated integer, data text);
insert into session_v2 values ('ses_2abc','p1',null,'/home/u/ops','Nightly backup failing with ENOSPC',1797800000000,1797800011000,null);
insert into session_v2 values ('ses_child','p1','ses_2abc','/home/u/ops','subagent',1,2,null);
insert into session_v2 values ('ses_old','p1',null,'/home/u/ops','archived one',1,2,3);
insert into session_v2 values ('ses_gym','p2',null,'` + gymDir + `','gym call',1,2,null);
insert into session_message values ('m1','ses_2abc','user',1,1,1,'{"text":"the nightly backup job keeps failing"}');
insert into session_message values ('m2','ses_2abc','assistant',2,1,1,'{}');
insert into session_message values ('m3','ses_2abc','idle',3,1,1,'{}');`
	if out, err := exec.Command("sqlite3", db, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	list, err := OpencodeSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "ses_2abc" || list[0].Msgs != 2 || !strings.HasPrefix(list[0].Preview, "the nightly backup") || list[0].Dir != "/home/u/ops" {
		t.Fatalf("list: %+v", list)
	}

	bin := t.TempDir()
	b, _ := os.ReadFile(v2export)
	os.WriteFile(filepath.Join(bin, "export.json"), b, 0o600)
	os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"session export ses_2abc\" ] && cat "+filepath.Join(bin, "export.json")+" && exit 0\nexit 1\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s, err := Load("ses_2abc", true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Nightly backup failing with ENOSPC" || s.Dir != "/home/u/ops" || s.Compactions() != 1 {
		t.Fatalf("session %+v, %d compactions", s, s.Compactions())
	}
	var got []string
	for _, m := range s.Msgs {
		for _, p := range m.Parts {
			got = append(got, m.Role+"/"+p.T+"/"+p.Tool+":"+strings.SplitN(p.Text+p.Input+p.Output, "\n", 2)[0])
		}
		if m.Summary {
			got = append(got, "SUMMARY")
		}
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"user/text/:the nightly backup job",
		"user/attachment/backup.log:",
		"assistant/reasoning/:Free blocks",
		"assistant/tool/bash:df -i /var/backups",
		"user/shell/:$ find /var/backups",
		"assistant/tool/bash:rm -rf",
		"SUMMARY",
		"user/text/:why did df show free space",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
	for _, m := range s.Msgs {
		for _, p := range m.Parts {
			if p.Tool == "bash" && strings.HasPrefix(p.Input, "rm -rf") && (!p.Error || !strings.Contains(p.Output, "permission denied")) {
				t.Fatalf("failed tool call not marked: %+v", p)
			}
		}
	}
}
