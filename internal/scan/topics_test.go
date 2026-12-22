package scan

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/evidence"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/ledger"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/source"
)

var driven = evidence.Features{IntroducedBy: "user", DecidedBy: "user", FailureResponse: "user_hypothesis", Questions: "procedural", Corrections: "none", VerifiedOutput: true, Engagement: "rising"}
var handed = evidence.Features{IntroducedBy: "agent", DecidedBy: "agent", FailureResponse: "delegated", Questions: "none", Corrections: "none", Engagement: "flat"}

func longSession(t *testing.T, merges ...evidence.MergeAnswer) string {
	t.Helper()
	t.Setenv("GYM_HOME", t.TempDir())
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "answers"), 0o700)
	meta := &Meta{ID: "20261222-090000", Samples: len(merges), Sources: []SourceMeta{{Agent: "claude", ID: "s1", Title: "long"}}}
	var lines []string
	for c := 0; c < 10; c++ {
		first := c*20 + 1
		meta.Chunks = append(meta.Chunks, ledger.Chunk{Index: c, Agent: "claude", Session: "s1", First: first, Last: first + 19})
		for i := 0; i < 20; i++ {
			b, _ := json.Marshal(source.Msg{N: first + i, TS: 1.7e12 + float64((first+i)*60000), Session: "s1", Role: "user"})
			lines = append(lines, string(b))
		}
		mk := func(i int, concept string, f evidence.Features, absorbed, ref int) evidence.Episode {
			d := "none"
			if f.DecidedBy == "agent" {
				d = "passive"
			}
			return evidence.Episode{ID: fmt.Sprintf("c%03d-e%d", c, i), Chunk: c, Session: "claude:s1", Concept: concept, Summary: "s", Kind: "mechanism",
				Durability: "high", BlastRadius: "high", Delegation: d, Features: f, AbsorbedFailures: absorbed, Refs: []int{ref}}
		}
		a := evidence.ChapterAnswer{Episodes: []evidence.Episode{mk(0, "core one", driven, 0, first+4), mk(1, "core two", driven, 0, first+15)}}
		if c == 7 {
			a.Episodes = []evidence.Episode{mk(0, "side", handed, 3, first+4), mk(1, "core two", driven, 0, first+15)}
		}
		writeJSON(filepath.Join(dir, "answers", chKey(c)+".json"), a)
	}
	for i, m := range merges {
		writeJSON(filepath.Join(dir, "answers", mergeKey(i)+".json"), m)
	}
	os.WriteFile(filepath.Join(dir, "transcript.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	writeJSON(filepath.Join(dir, "scan.json"), meta)
	return dir
}

func ids(e int, chunks ...int) (out []string) {
	for _, c := range chunks {
		out = append(out, fmt.Sprintf("c%03d-e%d", c, e))
	}
	return out
}

func grouping(focus string) evidence.MergeAnswer {
	return evidence.MergeAnswer{
		Skills: []evidence.Skill{
			{Key: "core-one", Title: "Core one", Sentence: "Do one.", Shape: "whole", Episodes: ids(0, 0, 1, 2, 3, 4, 5, 6, 8, 9)},
			{Key: "core-two", Title: "Core two", Sentence: "Do two.", Shape: "whole", Episodes: ids(1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9), Focus: focus == "core-two"},
			{Key: "side", Title: "Side", Sentence: "Do side.", Shape: "whole", Episodes: ids(0, 7), Focus: focus == "side"},
		},
		Areas: []evidence.Area{{Key: "the-core", Title: "The core", Sentence: "Do the core.", Skills: []string{"core-one", "core-two"}}},
	}
}

func finish(t *testing.T, dir string, limit int) *Result {
	t.Helper()
	meta, _ := readMeta(dir)
	cfg := agent.LoadConfig()
	cfg.MaxProposals = limit
	res, err := finalize(dir, meta, cfg)
	if err != nil {
		t.Fatal(err)
	}
	meta.Done = true
	writeJSON(filepath.Join(dir, "scan.json"), meta)
	return res
}

func TestCoreComesFirst(t *testing.T) {
	g := grouping("")
	dir := longSession(t, g, g, g)
	res := finish(t, dir, 5)
	if len(res.Proposals) != 2 || res.Proposals[0].Key != "the-core" || res.Proposals[1].Key != "side" {
		t.Fatalf("want the core, then the blind spot: %+v", res.Proposals)
	}
	core := res.Proposals[0]
	if core.Level != "stretch" || len(core.Skills) != 2 || strings.Join(core.Covers, ",") != "Core one,Core two" && strings.Join(core.Covers, ",") != "Core two,Core one" {
		t.Fatalf("a core topic that the user handles gets a stretch lab on all its concepts: %+v", core)
	}
	if !strings.Contains(core.Evidence, "Concept: Core one") || !strings.Contains(core.Evidence, "Concept: Core two") {
		t.Fatalf("evidence:\n%s", core.Evidence)
	}
	if p := gymq.AuthorPrompt(core); !strings.Contains(p, "Concepts to cover: Core") || !strings.Contains(p, "; Core") {
		t.Fatal("the author prompt names the concepts")
	}
	if res = finish(t, dir, 1); len(res.Proposals) != 1 || res.Proposals[0].Key != "the-core" {
		t.Fatalf("with one slot, the core wins: %+v", res.Proposals)
	}
}

func TestTimeAndShare(t *testing.T) {
	dir := longSession(t, grouping(""))
	m := finish(t, dir, 5).Map
	core, side := m.Find("the-core"), m.Find("side")
	if !m.Timed || math.Abs(m.Seconds-199*60) > 1 || m.Messages != 200 {
		t.Fatalf("total: %v s, %d messages", m.Seconds, m.Messages)
	}
	if math.Abs(core.Share+side.Share-1) > 0.001 || math.Abs(side.Share-0.05) > 0.01 || math.Abs(side.Seconds-600) > 61 {
		t.Fatalf("side: %.3f of the time, %.0f s", side.Share, side.Seconds)
	}
	if side.Gap != "high" || core.Gap != "low" || side.Absorbed != 3 || core.You != 19 {
		t.Fatalf("side %+v core %+v", side, core)
	}
	peak := 0
	for i, v := range side.Timeline {
		if v > side.Timeline[peak] {
			peak = i
		}
	}
	if peak < 16 || peak > 18 {
		t.Fatalf("the side topic is in chunk 7 of 10: bucket %d of 24, %v", peak, side.Timeline)
	}
}

func TestLongPauseIsNotWork(t *testing.T) {
	eps := []evidence.Episode{{ID: "a", Refs: []int{1}}}
	ch := []ledger.Chunk{{First: 1, Last: 3}}
	a := measure([]message{{N: 1, TS: 1e12, Session: "s"}, {N: 2, TS: 1e12 + 8*3600e3, Session: "s"}, {N: 3, TS: 1e12 + 8*3600e3 + 60e3, Session: "s"}}, ch, eps)
	if a.seconds != 360 {
		t.Fatalf("eight hours of sleep count as five minutes: %v s", a.seconds)
	}
	a = measure([]message{{N: 1, Session: "s"}, {N: 2, Session: "s"}}, ch, eps)
	if a.timed || a.weight[0] != 1 {
		t.Fatal("without timestamps, messages are the measure")
	}
}

func TestFocusGoesFirst(t *testing.T) {
	dir := longSession(t, grouping("side"))
	if err := SetFocus(dir, "  the  side\ntopic "); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, "answers", "merge-0.json")) || !exists(filepath.Join(dir, "answers", "ch-000.json")) {
		t.Fatal("a new focus repeats the grouping only")
	}
	g := grouping("side")
	g.FocusMissing = []string{"kubernetes"}
	writeJSON(filepath.Join(dir, "answers", "merge-0.json"), g)
	res := finish(t, dir, 5)
	if res.Proposals[0].Key != "side" || res.Map.Find("side").Reason != reasonFocus || res.Proposals[1].Key != "the-core" {
		t.Fatalf("focus first, core second: %+v", res.Proposals)
	}
	if res.Map.Focus != "the side topic" || len(res.Map.FocusMissing) != 1 || !strings.Contains(res.Proposals[0].Evidence, "asked for practice on: the side topic") {
		t.Fatalf("focus: %+v", res.Map)
	}
}

func TestUnstableSplitKeepsTheArea(t *testing.T) {
	split := func(cut int) evidence.MergeAnswer {
		g := grouping("")
		all := append(ids(0, 0, 1, 2, 3, 4, 5, 6, 8, 9), ids(1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)...)
		g.Skills = []evidence.Skill{g.Skills[2]}
		g.Areas[0].Skills = nil
		for i := 0; i < len(all); i += cut {
			k := fmt.Sprintf("part-%d-%d", cut, i)
			g.Skills = append(g.Skills, evidence.Skill{Key: k, Title: k, Sentence: "x", Shape: "whole", Episodes: all[i:min(i+cut, len(all))]})
			g.Areas[0].Skills = append(g.Areas[0].Skills, k)
		}
		return g
	}
	res := finish(t, longSession(t, split(3), split(7), split(10)), 5)
	if len(res.Proposals) == 0 || res.Proposals[0].Key != "the-core" {
		t.Fatalf("the core must survive when the passes split it in different ways: %+v", res.Proposals)
	}
}

func TestOldScanHasAMap(t *testing.T) {
	g := grouping("")
	g.Areas = nil
	dir := longSession(t, g)
	finish(t, dir, 5)
	os.Remove(filepath.Join(dir, "map.json"))
	m, err := LoadMap(dir)
	if err != nil || m.Grouped || len(m.Side) != 3 || len(m.Suggested()) == 0 {
		t.Fatalf("%v %+v", err, m)
	}
}

func TestChoose(t *testing.T) {
	dir := longSession(t, grouping(""))
	finish(t, dir, 5)
	got, err := Choose(dir, []string{"core-one"}, []string{"side", "the-core"})
	if err != nil || len(got) != 1 || got[0].Status != "authoring" || got[0].Key != "core-one" {
		t.Fatalf("%v %+v", err, got)
	}
	q, _ := gymq.Load()
	if q.In("20261222-090000", "side").Status != "rejected" || len(q.Pending()) != 0 {
		t.Fatalf("%+v", q.Items)
	}
	if _, err := Choose(dir, []string{"nope"}, nil); err == nil {
		t.Fatal("unknown topic")
	}
}

func TestForgetReplacesOldEvidence(t *testing.T) {
	p, _ := profile.Load(filepath.Join(t.TempDir(), "p.json"))
	p.Record("a", "A", "d", "s1", profile.Obs{Alpha: 1})
	p.Record("b", "B", "d", "s1", profile.Obs{Alpha: 1})
	p.Record("b", "B", "d", "s2", profile.Obs{Alpha: 2})
	p.Forget("s1")
	if a, _ := p.Totals("b"); p.Skills["a"] != nil || a != 2 {
		t.Fatalf("%+v", p.Skills)
	}
}

func TestParseAreas(t *testing.T) {
	known := map[string]bool{"e1": true, "e2": true}
	raw := `{"skills":[{"key":"A b","title":"A","sentence":"x","episodes":["e1"]},{"key":"c","title":"C","sentence":"x","episodes":["e2"]}],
"areas":[{"key":"c","title":"Core","skills":["a-b","c","ghost"]},{"key":"z","title":"Empty","skills":["c"]}]}`
	m, err := evidence.ParseMerge([]byte(raw), known)
	if err != nil || len(m.Areas) != 1 || m.Areas[0].Key != "c-area" || len(m.Areas[0].Skills) != 2 {
		t.Fatalf("%v %+v", err, m.Areas)
	}
	if _, err := evidence.ParseMerge([]byte(`{"skills":[{"key":"a","title":"A","sentence":"x","episodes":["e1"]}]}`), known); err == nil {
		t.Fatal("areas are required")
	}
}

func TestSharedMessageIsSplit(t *testing.T) {
	msgs := make([]message, 11)
	for i := range msgs {
		msgs[i] = message{N: i + 1, TS: float64(i+1) * 60000, Session: "s"}
	}
	eps := []evidence.Episode{{ID: "a", Refs: []int{1, 5}}, {ID: "b", Refs: []int{5, 9}}}
	act := measure(msgs, []ledger.Chunk{{First: 1, Last: 11}}, eps)
	var a, b Topic
	act.fill(&a, func(ep int) bool { return ep == 0 })
	act.fill(&b, func(ep int) bool { return ep == 1 })
	if a.Seconds != 270 || b.Seconds != 330 || math.Abs(a.Share+b.Share-1) > 1e-9 {
		t.Fatalf("a %v s, b %v s, shares %v + %v", a.Seconds, b.Seconds, a.Share, b.Share)
	}
}
