package profile

import (
	"path/filepath"
	"testing"

	"github.com/medunes/gym/internal/evidence"
)

func ep(introduced, decided, failure, questions string, absorbed int, delegation string) evidence.Episode {
	return evidence.Episode{Kind: "mechanism", Durability: "high", BlastRadius: "high", Delegation: delegation,
		AbsorbedFailures: absorbed,
		Features: evidence.Features{IntroducedBy: introduced, DecidedBy: decided, FailureResponse: failure,
			Questions: questions, Corrections: "none", Engagement: "flat"}}
}

func TestMasteryDirection(t *testing.T) {
	p, _ := Load(filepath.Join(t.TempDir(), "p.json"))
	passive := Contribution([]evidence.Episode{ep("agent", "agent", "delegated", "none", 3, "passive")})
	engaged := Contribution([]evidence.Episode{ep("user", "user", "user_hypothesis", "conceptual", 0, "none")})
	p.Record("a", "A", "", "s1", passive)
	p.Record("b", "B", "", "s1", engaged)
	ma, _ := p.Mastery("a")
	mb, _ := p.Mastery("b")
	if !(ma < 0.3 && mb > 0.7) {
		t.Fatalf("mastery passive=%.2f engaged=%.2f", ma, mb)
	}

	d := Contribution([]evidence.Episode{ep("agent", "agent", "delegated", "none", 3, "deliberate")})
	if d.Alpha != 0 || d.Beta != 0 {
		t.Fatalf("deliberate counted: %+v", d)
	}
}

func TestRescanReplaces(t *testing.T) {
	p, _ := Load(filepath.Join(t.TempDir(), "p.json"))
	o := Contribution([]evidence.Episode{ep("agent", "agent", "delegated", "none", 2, "passive")})
	p.Record("a", "A", "", "s1", o)
	m1, w1 := p.Mastery("a")
	p.Record("a", "A", "", "s1", o)
	m2, w2 := p.Mastery("a")
	if m1 != m2 || w1 != w2 {
		t.Fatal("re-scan double counted")
	}
	p.Record("a", "A", "", "s2", o)
	if p.Interest("a") <= 0.5 {
		t.Fatal("recurrence across sessions should raise interest")
	}
	before := p.Interest("a")
	p.Reject("a")
	if p.Interest("a") >= before {
		t.Fatal("reject should damp interest")
	}
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	q, err := Load(p.path)
	if err != nil || q.Skills["a"].Rejected != 1 {
		t.Fatalf("reload: %v %+v", err, q.Skills["a"])
	}
}
