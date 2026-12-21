package scan

import (
	"strings"
	"testing"

	"github.com/medunes/gym/internal/evidence"
)

func TestEpisodeLines(t *testing.T) {
	meta := &Meta{Sources: []SourceMeta{{Agent: "claude.ai", ID: "76cdf113-1357", Title: "Deploying a WAF on k3s"}}}
	long := strings.Repeat("certificate validation details ", 20)
	got := episodeLines([]evidence.Episode{
		{ID: "c000-e0", Session: "claude.ai:76cdf113-1357", Kind: "mechanism", Delegation: "passive", Concept: "ACME challenges", Summary: long},
		{ID: "c001-e0", Session: "claude:abc", Kind: "decision", Delegation: "none", Concept: "x", Summary: "short"},
	}, meta)
	for _, want := range []string{"Sessions:\ns1 = Deploying a WAF on k3s\ns2 = claude:abc\n", "c000-e0 | s1 | mechanism | passive | ACME challenges | certificate", "c001-e0 | s2 |"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "[+") || strings.Contains(got, "76cdf113-1357 |") {
		t.Fatalf("byte markers or raw session ids left:\n%s", got)
	}
	c := clipWords(long, 300)
	last := strings.Fields(strings.TrimSuffix(c, "…"))
	if len([]rune(c)) > 301 || !strings.HasSuffix(c, "…") || !strings.Contains(" certificate validation details ", " "+last[len(last)-1]+" ") {
		t.Fatalf("clipWords: %q", c)
	}
}
