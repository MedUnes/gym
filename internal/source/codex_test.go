package source

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const codexFixture = "../../testdata/rollout-2026-11-30T09-00-00-7f9a1c2e-1111-4bbb-8ccc-0123456789ab.jsonl"

func TestCodexRollout(t *testing.T) {
	if !IsCodexRollout(codexFixture) || IsCodexRollout("../../testdata/claude-mini.jsonl") {
		t.Fatal("detection")
	}
	s, err := Load(codexFixture, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Agent != "codex" || s.ID != "7f9a1c2e-1111-4bbb-8ccc-0123456789ab" || s.Dir != "/home/u/api" || s.Compactions() != 1 {
		t.Fatalf("session %+v", s)
	}
	if !strings.HasPrefix(s.Title, "requests to /orders time out") {
		t.Fatalf("title %q (injected context must not be the title)", s.Title)
	}
	var got []string
	for _, m := range s.Msgs {
		for _, p := range m.Parts {
			got = append(got, fmt.Sprintf("%s/%s/%s/%v:%s", m.Role, p.T, p.Tool, p.Error, strings.SplitN(p.Text+p.Input, "\n", 2)[0]))
		}
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"user/text//false:<environment_context>",
		"user/text//false:requests to /orders time out",
		"assistant/reasoning//false:Idle CPU",
		"assistant/tool/shell/true:grep -rn 'MaxOpenConns' internal/",
		"assistant/tool/apply_patch/false:*** Begin Patch",
		"user/text//false:why 18 and not 20?",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Count(joined, "requests to /orders") != 1 {
		t.Fatal("event_msg copies of user messages must be ignored")
	}
	for _, m := range s.Msgs {
		if len(m.Parts) > 0 && strings.HasPrefix(m.Parts[0].Text, "<environment_context>") && !m.Parts[0].Synthetic {
			t.Fatal("injected context must be marked synthetic")
		}
	}

	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", "2026", "11", "30")
	os.MkdirAll(day, 0o700)
	b, _ := os.ReadFile(codexFixture)
	os.WriteFile(filepath.Join(day, filepath.Base(codexFixture)), b, 0o600)
	zstd, zerr := exec.LookPath("zstd")
	if zerr == nil {
		old := filepath.Join(day, "rollout-2026-11-01T08-00-00-0b0b0b0b-2222-4bbb-8ccc-0123456789ab.jsonl")
		os.WriteFile(old, b, 0o600)
		if out, err := exec.Command(zstd, "-q", "--rm", old).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	list, warns := CodexSessions()
	want := 1
	if zerr == nil {
		want = 2
	}
	if len(list) != want || len(warns) != 0 {
		t.Fatalf("list %+v warns %v", list, warns)
	}
	for _, in := range list {
		if !strings.HasPrefix(in.Preview, "requests to /orders") || in.Dir != "/home/u/api" {
			t.Fatalf("info %+v", in)
		}
		if _, err := Load(in.Path, true); err != nil {
			t.Fatalf("load %s: %v", in.Path, err)
		}
	}
}
