package ledger

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/medunes/gym/internal/source"
)

func TestChunks(t *testing.T) {
	a, err := source.LoadClaude(filepath.Join("..", "..", "testdata", "claude-mini.jsonl"), false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := source.LoadOpencodeExport(filepath.Join("..", "..", "testdata", "opencode-export.json"))
	if err != nil {
		t.Fatal(err)
	}
	ss := []*source.Session{b, a}
	for _, s := range ss {
		s.Prepare()
	}
	Number(ss)
	cs, _ := Chunks(ss, 100000)

	if len(cs) != 4 {
		t.Fatalf("chunks=%d want 4", len(cs))
	}
	all := ""
	for _, c := range cs {
		all += c.Text
	}
	for _, want := range []string{"[ERROR]", "COMPACTION SUMMARY", "ouch:", "[interrupted the agent]", "[FAILURE IN OUTPUT]"} {
		if !strings.Contains(all, want) {
			t.Fatalf("render missing %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "system-reminder") {
		t.Fatal("synthetic user text leaked into render")
	}

	small, _ := Chunks(ss, 200)
	if len(small) <= len(cs) {
		t.Fatalf("budget not respected: %d chunks", len(small))
	}
}
