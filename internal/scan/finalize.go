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

func finalize(dir string, meta *Meta, eps []evidence.Episode, prof *profile.Profile, cfg agent.Config) (*Result, error) {
	merges, err := loadMerges(dir, meta.Samples)
	if err != nil {
		return nil, err
	}
	byID := map[string]evidence.Episode{}
	for _, e := range eps {
		byID[e.ID] = e
	}
	var scored []Scored
	for _, s := range merges[0].Skills {
		match := 1
		for _, other := range merges[1:] {
			for _, t := range other.Skills {
				if jaccard(s.Episodes, t.Episodes) >= 0.5 {
					match++
					break
				}
			}
		}
		sc := Scored{Skill: s, Confidence: float64(match) / float64(len(merges))}
		var members []evidence.Episode
		bySession := map[string][]evidence.Episode{}
		for _, id := range s.Episodes {
			e := byID[id]
			members = append(members, e)
			bySession[e.Session] = append(bySession[e.Session], e)
		}
		if sc.Confidence < minConfidence {
			sc.Reason = "unstable across merge passes"
			scored = append(scored, sc)
			continue
		}
		for sess, es := range bySession {
			prof.Record(s.Key, s.Title, s.Domain, sess, profile.Contribution(es))
		}
		sc.Mastery, sc.Weight = prof.Mastery(s.Key)
		sc.Interest = prof.Interest(s.Key)
		sc.Value = profile.Value(members)
		sc.Score = sc.Value * (1 - sc.Mastery) * sc.Interest * sc.Confidence
		switch {
		case sc.Mastery >= maxMastery:
			sc.Reason = "you already handle this"
		case sc.Score < minScore:
			sc.Reason = "low score"
		}
		scored = append(scored, sc)
	}
	if err := prof.Save(); err != nil {
		return nil, err
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	q, err := gymq.Load()
	if err != nil {
		return nil, err
	}
	res := &Result{Episodes: len(eps), Skills: len(scored)}
	deny := denyTokens(meta)
	for i := range scored {
		sc := &scored[i]
		if sc.Reason != "" || len(res.Proposals) >= cfg.MaxProposals {
			continue
		}
		it := &gymq.Item{ID: gymq.NewID(sc.Key, meta.ID), Key: sc.Key, Title: sc.Title, Sentence: sc.Sentence,
			Domain: sc.Domain, Shape: sc.Shape, Level: profile.Level(sc.Mastery), Stuck: sc.StuckPoints,
			Evidence: evidenceText(sc, byID), Deny: deny, Score: sc.Score, Confidence: sc.Confidence,
			Mastery: sc.Mastery, Value: sc.Value, Interest: sc.Interest, Scan: meta.ID,
			Created: time.Now().UTC().Format(time.RFC3339), Status: "pending"}
		if q.Upsert(it) {
			sc.Proposed = true
			res.Proposals = append(res.Proposals, it)
		} else {
			sc.Reason = "already turned into a gym recently"
		}
	}
	if err := q.Save(); err != nil {
		return nil, err
	}
	return res, writeJSON(filepath.Join(dir, "result.json"), scored)
}

func evidenceText(sc *Scored, byID map[string]evidence.Episode) string {
	var b strings.Builder
	sessions := map[string]bool{}
	for _, id := range sc.Episodes {
		sessions[byID[id].Session] = true
	}
	fmt.Fprintf(&b, "Estimated mastery %.2f from %d episodes across %d session(s).\n", sc.Mastery, len(sc.Episodes), len(sessions))
	for i, id := range sc.Episodes {
		if i == 10 {
			fmt.Fprintf(&b, "- … %d more episodes\n", len(sc.Episodes)-10)
			break
		}
		e := byID[id]
		f := e.Features
		fmt.Fprintf(&b, "- %s: %s (introduced by %s; decided by %s; on failure: %s; questions: %s; absorbed failures: %d%s)\n",
			e.Concept, e.Summary, f.IntroducedBy, f.DecidedBy, f.FailureResponse, f.Questions, e.AbsorbedFailures,
			map[bool]string{true: "; got stuck", false: ""}[e.Stuck])
		for _, q := range e.Quotes {
			fmt.Fprintf(&b, "  user said: %q\n", source.Clip(q.Text, 200))
		}
	}
	return b.String()
}

func LoadResult(dir string) ([]Scored, error) {
	b, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		return nil, err
	}
	var s []Scored
	return s, json.Unmarshal(b, &s)
}
