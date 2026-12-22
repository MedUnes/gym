package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/evidence"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
)

type Topic struct {
	Key       string    `json:"key"`
	Title     string    `json:"title"`
	Sentence  string    `json:"sentence"`
	Domain    string    `json:"domain"`
	Shape     string    `json:"shape"`
	Stuck     []string  `json:"stuck,omitempty"`
	Skills    []string  `json:"skills"`
	Episodes  []string  `json:"episodes"`
	Seconds   float64   `json:"seconds"`
	Messages  int       `json:"messages"`
	Share     float64   `json:"share"`
	Timeline  []float64 `json:"timeline"`
	Mastery   float64   `json:"mastery"`
	Gap       string    `json:"gap"`
	Value     float64   `json:"value"`
	Score     float64   `json:"score"`
	You       int       `json:"decided_by_you"`
	Agent     int       `json:"decided_by_agent"`
	Both      int       `json:"decided_by_both"`
	Absorbed  int       `json:"failures_fixed_by_agent"`
	Why       int       `json:"why_questions"`
	Focus     bool      `json:"focus,omitempty"`
	Suggested bool      `json:"suggested,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Concepts  []*Topic  `json:"concepts,omitempty"`
}

type Map struct {
	Scan         string   `json:"scan"`
	Sessions     int      `json:"sessions"`
	Messages     int      `json:"messages"`
	Episodes     int      `json:"episodes"`
	Timed        bool     `json:"timed"`
	Seconds      float64  `json:"seconds"`
	Grouped      bool     `json:"grouped"`
	Areas        []*Topic `json:"areas"`
	Side         []*Topic `json:"side"`
	Rest         float64  `json:"rest"`
	Focus        string   `json:"focus,omitempty"`
	FocusMissing []string `json:"focus_missing,omitempty"`
}

const (
	reasonFocus = "your focus"
	reasonArea  = "main area"
	reasonGap   = "blind spot"
	minShare    = 0.10
	minValue    = 0.2
)

func (m *Map) Topics() []*Topic {
	var out []*Topic
	for _, a := range m.Areas {
		out = append(out, a)
		out = append(out, a.Concepts...)
	}
	return append(out, m.Side...)
}

func (m *Map) Find(key string) *Topic {
	for _, t := range m.Topics() {
		if t.Key == key {
			return t
		}
	}
	return nil
}

func (m *Map) Suggested() []*Topic {
	var out []*Topic
	for _, r := range []string{reasonFocus, reasonArea, reasonGap} {
		for _, t := range m.Topics() {
			if t.Suggested && t.Reason == r {
				out = append(out, t)
			}
		}
	}
	return out
}

func overlap(a, b [][]string) float64 {
	sum, n := 0.0, 0
	for _, x := range a {
		best := 0.0
		for _, y := range b {
			best = max(best, jaccard(x, y))
		}
		sum += best * float64(len(x))
		n += len(x)
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func areaSets(m evidence.MergeAnswer) [][]string {
	eps := map[string][]string{}
	var out [][]string
	for _, s := range m.Skills {
		eps[s.Key] = s.Episodes
		if len(m.Areas) == 0 {
			out = append(out, s.Episodes)
		}
	}
	for _, a := range m.Areas {
		var set []string
		for _, k := range a.Skills {
			set = append(set, eps[k]...)
		}
		out = append(out, set)
	}
	return out
}

// The passes can split a large topic in different ways. Use the pass that agrees most with the others.
func basePass(ms []evidence.MergeAnswer) int {
	best, top := 0, -1.0
	for i := range ms {
		sum := 0.0
		for j := range ms {
			if i != j {
				sum += overlap(areaSets(ms[i]), areaSets(ms[j]))
			}
		}
		if len(ms[i].Areas) > 0 {
			sum += 0.5
		}
		if sum > top+1e-9 {
			best, top = i, sum
		}
	}
	return best
}

func buildMap(meta *Meta, eps []evidence.Episode, base evidence.MergeAnswer, scored []Scored, act activity, prof *profile.Profile, q *gymq.Queue, limit int) *Map {
	m := &Map{Scan: meta.ID, Sessions: len(meta.Sources), Messages: len(act.weight), Episodes: len(eps), Timed: act.timed,
		Seconds: act.seconds, Grouped: len(base.Areas) > 0, Focus: meta.Focus, FocusMissing: base.FocusMissing}
	index := map[string]int{}
	for i, e := range eps {
		index[e.ID] = i
	}
	byKey := map[string]*Scored{}
	for i := range scored {
		byKey[scored[i].Key] = &scored[i]
	}
	make1 := func(t *Topic, skills []*Scored) *Topic {
		in := map[int]bool{}
		var members []evidence.Episode
		alpha, beta := 0.0, 0.0
		for _, s := range skills {
			var own []evidence.Episode
			for _, id := range s.Episodes {
				in[index[id]] = true
				own = append(own, eps[index[id]])
			}
			members = append(members, own...)
			t.Skills = append(t.Skills, s.Key)
			t.Episodes = append(t.Episodes, s.Episodes...)
			t.Stuck = append(t.Stuck, s.StuckPoints...)
			a, b := prof.Totals(s.Key)
			if a+b == 0 {
				o := profile.Contribution(own)
				a, b = o.Alpha, o.Beta
			}
			alpha, beta = alpha+a, beta+b
		}
		for _, e := range members {
			switch e.Features.DecidedBy {
			case "user":
				t.You++
			case "agent":
				t.Agent++
			default:
				t.Both++
			}
			t.Absorbed += e.AbsorbedFailures
			if e.Features.Questions == "conceptual" {
				t.Why++
			}
		}
		t.Mastery = profile.MasteryFrom(alpha, beta)
		t.Gap, t.Value = profile.Gap(t.Mastery), profile.Value(members)
		act.fill(t, func(ep int) bool { return in[ep] })
		return t
	}
	concept := func(s *Scored) *Topic {
		t := make1(&Topic{Key: s.Key, Title: s.Title, Sentence: s.Sentence, Domain: s.Domain, Shape: s.Shape, Focus: s.Focus}, []*Scored{s})
		t.Score = s.Score
		return t
	}
	used := map[string]bool{}
	for _, ar := range base.Areas {
		var skills []*Scored
		for _, k := range ar.Skills {
			if s := byKey[k]; s != nil && !used[k] {
				used[k] = true
				skills = append(skills, s)
			}
		}
		if len(skills) == 0 {
			continue
		}
		if len(skills) == 1 {
			t := concept(skills[0])
			t.Focus = t.Focus || ar.Focus
			m.Areas = append(m.Areas, t)
			continue
		}
		t := make1(&Topic{Key: ar.Key, Title: ar.Title, Sentence: ar.Sentence, Domain: ar.Domain, Shape: "whole", Focus: ar.Focus}, skills)
		if t.Sentence == "" {
			t.Sentence = skills[0].Sentence
		}
		if t.Domain == "" {
			t.Domain = skills[0].Domain
		}
		for _, s := range skills {
			t.Concepts = append(t.Concepts, concept(s))
			t.Score = max(t.Score, s.Score)
		}
		byShare(t.Concepts)
		m.Areas = append(m.Areas, t)
	}
	for i := range scored {
		if !used[scored[i].Key] {
			m.Side = append(m.Side, concept(&scored[i]))
		}
	}
	byShare(m.Areas)
	byShare(m.Side)
	m.Rest = 1
	for _, t := range append(append([]*Topic{}, m.Areas...), m.Side...) {
		m.Rest -= t.Share
	}
	m.Rest = max(0, m.Rest)
	suggest(m, byKey, q, limit)
	return m
}

func byShare(ts []*Topic) {
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].Share > ts[j].Share })
}

// The core of a session gets labs first. A gap raises an area but does not decide alone.
func areaRank(t *Topic) float64 { return t.Share * t.Value * (0.6 + 0.4*(1-t.Mastery)) }

func suggest(m *Map, byKey map[string]*Scored, q *gymq.Queue, limit int) {
	if limit < 1 {
		return
	}
	left := limit
	covered := map[string]bool{}
	free := func(t *Topic) bool { return !t.Suggested && t.Value >= minValue && !q.Recent(t.Key, m.Scan) }
	take := func(t *Topic, reason string) {
		t.Suggested, t.Reason = true, reason
		left--
		for _, k := range t.Skills {
			covered[k] = true
		}
	}
	mostly := func(t *Topic) bool {
		n := 0
		for _, k := range t.Skills {
			if covered[k] {
				n++
			}
		}
		return n*2 >= len(t.Skills)
	}
	areas := append([]*Topic{}, m.Areas...)
	if !m.Grouped {
		areas = append([]*Topic{}, m.Side...)
	}
	sort.SliceStable(areas, func(i, j int) bool { return areaRank(areas[i]) > areaRank(areas[j]) })

	for _, t := range areas {
		if left > 0 && t.Focus && free(t) {
			take(t, reasonFocus)
		}
	}
	for _, t := range m.Topics() {
		if left > 0 && t.Focus && len(t.Concepts) == 0 && !covered[t.Key] && free(t) {
			take(t, reasonFocus)
		}
	}
	var spot *Topic
	pick := func() {
		spot = nil
		for _, t := range m.Topics() {
			s := byKey[t.Key]
			if len(t.Concepts) > 0 || s == nil || s.Reason != "" || covered[t.Key] || !free(t) {
				continue
			}
			if spot == nil || s.Score > byKey[spot.Key].Score {
				spot = t
			}
		}
	}
	core := false
	for i, t := range areas {
		main := t.Share >= minShare || i == 0
		if (left > 1 || left == 1 && !core) && main && free(t) && !mostly(t) {
			take(t, reasonArea)
			core = true
		}
	}
	if pick(); left > 0 && spot != nil {
		take(spot, reasonGap)
	}
	for i, t := range areas {
		if left > 0 && (t.Share >= minShare || i == 0) && free(t) && !mostly(t) {
			take(t, reasonArea)
		}
	}
}

func spread(ids []string, n int) []string {
	if len(ids) <= n {
		return ids
	}
	if n == 1 {
		return ids[:1]
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, ids[i*(len(ids)-1)/(n-1)])
	}
	return out
}

func topicEvidence(m *Map, t *Topic, byID map[string]evidence.Episode) string {
	const budget = 14
	var b strings.Builder
	fmt.Fprintf(&b, "Estimated mastery %.2f from %d episodes. The topic takes about %.0f%% of the scanned work.\n", t.Mastery, len(t.Episodes), 100*t.Share)
	if m.Focus != "" && t.Focus {
		fmt.Fprintf(&b, "The reader asked for practice on: %s\n", m.Focus)
	}
	parts := t.Concepts
	if len(parts) == 0 {
		parts = []*Topic{t}
	}
	for _, c := range parts {
		n := max(1, budget*len(c.Episodes)/len(t.Episodes))
		if len(parts) > 1 {
			fmt.Fprintf(&b, "Concept: %s (mastery %.2f, %d episodes)\n", c.Title, c.Mastery, len(c.Episodes))
		}
		ids := append([]string{}, c.Episodes...)
		sort.Strings(ids)
		for _, id := range spread(ids, n) {
			writeEpisode(&b, byID[id])
		}
	}
	return b.String()
}

func newItem(m *Map, t *Topic, byID map[string]evidence.Episode, conf float64, deny []string) *gymq.Item {
	it := &gymq.Item{ID: gymq.NewID(t.Key, m.Scan), Key: t.Key, Title: t.Title, Sentence: t.Sentence, Domain: t.Domain,
		Shape: t.Shape, Level: profile.Level(t.Mastery), Skills: t.Skills, Evidence: topicEvidence(m, t, byID), Deny: deny,
		Score: t.Score, Confidence: conf, Mastery: t.Mastery, Value: t.Value, Scan: m.Scan,
		Created: time.Now().UTC().Format(time.RFC3339), Status: "pending"}
	it.Stuck = t.Stuck[:min(len(t.Stuck), 6)]
	for _, c := range t.Concepts {
		it.Covers = append(it.Covers, c.Title)
	}
	return it
}

func LoadMap(dir string) (*Map, error) {
	b, err := os.ReadFile(filepath.Join(dir, "map.json"))
	if err == nil {
		var m Map
		return &m, json.Unmarshal(b, &m)
	}
	meta, err := readMeta(dir)
	if err != nil {
		return nil, err
	}
	if !meta.Done {
		return nil, fmt.Errorf("scan %s is not finished", meta.ID)
	}
	st, err := loadState(dir, meta)
	if err != nil {
		return nil, err
	}
	m := st.build(agent.LoadConfig().MaxProposals)
	return m, writeJSON(filepath.Join(dir, "map.json"), m)
}

func Choose(dir string, picks, drops []string) ([]*gymq.Item, error) {
	m, err := LoadMap(dir)
	if err != nil {
		return nil, err
	}
	meta, err := readMeta(dir)
	if err != nil {
		return nil, err
	}
	eps, err := loadEpisodes(dir, meta)
	if err != nil {
		return nil, err
	}
	byID := map[string]evidence.Episode{}
	for _, e := range eps {
		byID[e.ID] = e
	}
	q, err := gymq.Load()
	if err != nil {
		return nil, err
	}
	prof, err := profile.Load(paths.Profile())
	if err != nil {
		return nil, err
	}
	var out []*gymq.Item
	for _, k := range picks {
		it := q.In(m.Scan, k)
		if it == nil {
			t := m.Find(k)
			if t == nil {
				return nil, fmt.Errorf("no topic %q in scan %s", k, m.Scan)
			}
			it = newItem(m, t, byID, 1, denyTokens(meta))
			q.Items = append(q.Items, it)
		}
		if it.Status != "done" {
			it.Status = "authoring"
			out = append(out, it)
		}
	}
	for _, k := range drops {
		if it := q.In(m.Scan, k); it != nil && it.Status == "pending" {
			it.Status = "rejected"
			for _, s := range it.SkillKeys() {
				prof.Reject(s)
			}
		}
	}
	if err := prof.Save(); err != nil {
		return nil, err
	}
	return out, q.Save()
}

func cleanFocus(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}

func SetFocus(dir, focus string) error {
	meta, err := readMeta(dir)
	if err != nil {
		return err
	}
	meta.Focus, meta.Done = cleanFocus(focus), false
	for i := 0; i < meta.Samples; i++ {
		k := mergeKey(i)
		for _, f := range []string{"answers/" + k + ".json", "outbox/" + k + ".md", "outbox/answered/" + k + ".md", "inbox/" + k + ".md", "inbox/" + k + ".error.txt"} {
			_ = os.Remove(filepath.Join(dir, f))
		}
	}
	_ = os.Remove(filepath.Join(dir, "map.json"))
	_ = os.Remove(filepath.Join(dir, "result.json"))
	q, err := gymq.Load()
	if err != nil {
		return err
	}
	q.DropPending(meta.ID)
	if err := q.Save(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, "scan.json"), meta)
}
