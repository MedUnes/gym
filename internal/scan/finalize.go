package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/evidence"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/source"
)

type Scored struct {
	evidence.Skill
	Confidence float64 `json:"confidence"`
	Mastery    float64 `json:"mastery"`
	Weight     float64 `json:"evidence_weight"`
	Value      float64 `json:"value"`
	Interest   float64 `json:"interest"`
	Score      float64 `json:"score"`
	Proposed   bool    `json:"proposed"`
	Reason     string  `json:"reason,omitempty"`
}

const (
	minScore      = 0.10
	minConfidence = 0.5
	maxMastery    = 0.7
)

func jaccard(a, b []string) float64 {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	inter := 0
	for _, x := range b {
		if set[x] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func loadMerges(dir string, n int) ([]evidence.MergeAnswer, error) {
	var out []evidence.MergeAnswer
	for i := 0; i < n; i++ {
		b, err := os.ReadFile(filepath.Join(dir, "answers", mergeKey(i)+".json"))
		if err != nil {
			return nil, err
		}
		var m evidence.MergeAnswer
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

var genericDirs = map[string]bool{"home": true, "tmp": true, "src": true, "code": true, "work": true, "projects": true,
	"repos": true, "git": true, "dev": true, "workspace": true, "desktop": true, "documents": true, "root": true,
	"demo": true, "test": true, "tests": true, "example": true, "sample": true, "notes": true, "downloads": true}

func denyTokens(meta *Meta) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range meta.Sources {
		if s.Dir == "" {
			continue
		}
		b := strings.ToLower(filepath.Base(s.Dir))
		if len(b) >= 4 && !genericDirs[b] && !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

type state struct {
	meta *Meta
	eps  []evidence.Episode
	byID map[string]evidence.Episode
	ms   []evidence.MergeAnswer
	base evidence.MergeAnswer
	act  activity
	prof *profile.Profile
	q    *gymq.Queue
}

func loadState(dir string, meta *Meta) (*state, error) {
	st := &state{meta: meta, byID: map[string]evidence.Episode{}}
	var err error
	if st.eps, err = loadEpisodes(dir, meta); err != nil {
		return nil, err
	}
	for _, e := range st.eps {
		st.byID[e.ID] = e
	}
	if st.prof, err = profile.Load(paths.Profile()); err != nil {
		return nil, err
	}
	if st.q, err = gymq.Load(); err != nil {
		return nil, err
	}
	if len(st.eps) > 0 {
		if st.ms, err = loadMerges(dir, meta.Samples); err != nil {
			return nil, err
		}
		st.base = st.ms[basePass(st.ms)]
	}
	msgs, err := loadMessages(dir)
	if err != nil {
		return nil, err
	}
	st.act = measure(msgs, meta.Chunks, st.eps)
	return st, nil
}

func (st *state) members(s evidence.Skill) []evidence.Episode {
	var out []evidence.Episode
	for _, id := range s.Episodes {
		out = append(out, st.byID[id])
	}
	return out
}

func (st *state) confidence(s evidence.Skill) float64 {
	match := 0
	for _, m := range st.ms {
		for _, t := range m.Skills {
			if jaccard(s.Episodes, t.Episodes) >= 0.5 {
				match++
				break
			}
		}
	}
	return float64(match) / float64(len(st.ms))
}

func (st *state) record() error {
	for _, s := range st.meta.Sources {
		st.prof.Forget(s.Agent + ":" + s.ID)
	}
	for _, s := range st.base.Skills {
		if st.confidence(s) < minConfidence {
			continue
		}
		bySession := map[string][]evidence.Episode{}
		for _, e := range st.members(s) {
			bySession[e.Session] = append(bySession[e.Session], e)
		}
		for sess, es := range bySession {
			st.prof.Record(s.Key, s.Title, s.Domain, sess, profile.Contribution(es))
		}
	}
	return st.prof.Save()
}

func (st *state) score() []Scored {
	var out []Scored
	for _, s := range st.base.Skills {
		sc := Scored{Skill: s, Confidence: st.confidence(s)}
		if sc.Confidence < minConfidence {
			sc.Reason = "unstable across merge passes"
			out = append(out, sc)
			continue
		}
		sc.Mastery, sc.Weight = st.prof.Mastery(s.Key)
		sc.Interest = st.prof.Interest(s.Key)
		sc.Value = profile.Value(st.members(s))
		sc.Score = sc.Value * (1 - sc.Mastery) * sc.Interest * sc.Confidence
		switch {
		case sc.Mastery >= maxMastery:
			sc.Reason = "you already handle this"
		case sc.Score < minScore:
			sc.Reason = "low score"
		}
		out = append(out, sc)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func (st *state) build(limit int) *Map {
	return buildMap(st.meta, st.eps, st.base, st.score(), st.act, st.prof, st.q, limit)
}

func finalize(dir string, meta *Meta, cfg agent.Config) (*Result, error) {
	st, err := loadState(dir, meta)
	if err != nil {
		return nil, err
	}
	if err := st.record(); err != nil {
		return nil, err
	}
	m := st.build(cfg.MaxProposals)
	res := &Result{Episodes: len(st.eps), Skills: len(st.base.Skills), Map: m}
	deny := denyTokens(meta)
	st.q.DropPending(meta.ID)
	owner := map[string]*Topic{}
	for _, t := range m.Suggested() {
		it := newItem(m, t, st.byID, 1, deny)
		if !st.q.Upsert(it) {
			continue
		}
		res.Proposals = append(res.Proposals, it)
		for _, k := range t.Skills {
			owner[k] = t
		}
	}
	if err := st.q.Save(); err != nil {
		return nil, err
	}
	scored := st.score()
	for i := range scored {
		sc := &scored[i]
		if t := owner[sc.Key]; t != nil {
			sc.Proposed = true
			sc.Reason = ""
			if t.Key != sc.Key {
				sc.Reason = "part of the lab on: " + t.Title
			}
		}
	}
	if err := writeJSON(filepath.Join(dir, "map.json"), m); err != nil {
		return nil, err
	}
	return res, writeJSON(filepath.Join(dir, "result.json"), scored)
}

func writeEpisode(b *strings.Builder, e evidence.Episode) {
	f := e.Features
	fmt.Fprintf(b, "- %s: %s (introduced by %s; decided by %s; on failure: %s; questions: %s; absorbed failures: %d%s)\n",
		e.Concept, e.Summary, f.IntroducedBy, f.DecidedBy, f.FailureResponse, f.Questions, e.AbsorbedFailures,
		map[bool]string{true: "; got stuck", false: ""}[e.Stuck])
	for _, q := range e.Quotes {
		fmt.Fprintf(b, "  user said: %q\n", source.Clip(q.Text, 200))
	}
}

func LoadResult(dir string) ([]Scored, error) {
	b, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		return nil, err
	}
	var s []Scored
	return s, json.Unmarshal(b, &s)
}
