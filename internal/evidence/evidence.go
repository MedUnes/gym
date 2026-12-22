package evidence

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type Features struct {
	IntroducedBy    string `json:"introduced_by"`
	DecidedBy       string `json:"decided_by"`
	FailureResponse string `json:"failure_response"`
	Questions       string `json:"questions"`
	Corrections     string `json:"corrections"`
	VerifiedOutput  bool   `json:"verified_output"`
	Engagement      string `json:"engagement"`
}

type Quote struct {
	Ref  int    `json:"ref"`
	Text string `json:"text"`
}

type Episode struct {
	ID               string   `json:"id,omitempty"`
	Chunk            int      `json:"chunk"`
	Session          string   `json:"session,omitempty"`
	Concept          string   `json:"concept"`
	Summary          string   `json:"summary"`
	Kind             string   `json:"kind"`
	Durability       string   `json:"durability"`
	BlastRadius      string   `json:"blast_radius"`
	Delegation       string   `json:"delegation"`
	Features         Features `json:"features"`
	AbsorbedFailures int      `json:"absorbed_failures"`
	Stuck            bool     `json:"stuck"`
	Refs             []int    `json:"refs"`
	Quotes           []Quote  `json:"quotes"`
}

type ChapterAnswer struct {
	Episodes []Episode `json:"episodes"`
	Warnings []string  `json:"warnings,omitempty"`
}

type Skill struct {
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Sentence    string   `json:"sentence"`
	Domain      string   `json:"domain"`
	Shape       string   `json:"shape"`
	StuckPoints []string `json:"stuck_points"`
	Episodes    []string `json:"episodes"`
	Focus       bool     `json:"focus,omitempty"`
}

type Area struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Sentence string   `json:"sentence"`
	Domain   string   `json:"domain"`
	Skills   []string `json:"skills"`
	Focus    bool     `json:"focus,omitempty"`
}

const MaxAreas = 4

type MergeAnswer struct {
	Skills       []Skill  `json:"skills"`
	Areas        []Area   `json:"areas,omitempty"`
	Dropped      []string `json:"dropped"`
	FocusMissing []string `json:"focus_missing,omitempty"`
}

func pick(v string, allowed []string, def string, field string, warns *[]string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	if v != "" {
		*warns = append(*warns, fmt.Sprintf("%s=%q not allowed, used %q", field, v, def))
	}
	return def
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func ParseChapter(raw []byte, chunk, first, last int, session string) (ChapterAnswer, error) {
	var a ChapterAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, fmt.Errorf("reply does not match the chapter schema: %w", err)
	}
	if a.Episodes == nil {
		return a, fmt.Errorf(`reply has no "episodes" array`)
	}
	var out []Episode
	for i, e := range a.Episodes {
		e.Concept = clip(e.Concept, 120)
		if e.Concept == "" {
			a.Warnings = append(a.Warnings, fmt.Sprintf("episode %d has no concept, dropped", i))
			continue
		}
		w := &a.Warnings
		e.Summary = clip(e.Summary, 300)
		e.Kind = pick(e.Kind, []string{"mechanism", "lookup"}, "mechanism", "kind", w)
		e.Durability = pick(e.Durability, []string{"high", "med", "low"}, "med", "durability", w)
		e.BlastRadius = pick(e.BlastRadius, []string{"high", "med", "low"}, "med", "blast_radius", w)
		e.Delegation = pick(e.Delegation, []string{"none", "passive", "deliberate"}, "none", "delegation", w)
		f := &e.Features
		f.IntroducedBy = pick(f.IntroducedBy, []string{"user", "agent"}, "agent", "introduced_by", w)
		f.DecidedBy = pick(f.DecidedBy, []string{"user", "agent", "mixed"}, "mixed", "decided_by", w)
		f.FailureResponse = pick(f.FailureResponse, []string{"user_hypothesis", "delegated", "none"}, "none", "failure_response", w)
		f.Questions = pick(f.Questions, []string{"conceptual", "procedural", "none"}, "none", "questions", w)
		f.Corrections = pick(f.Corrections, []string{"right", "wrong", "none"}, "none", "corrections", w)
		f.Engagement = pick(f.Engagement, []string{"rising", "flat", "falling"}, "flat", "engagement", w)
		if e.AbsorbedFailures < 0 {
			e.AbsorbedFailures = 0
		}
		if e.AbsorbedFailures > 20 {
			e.AbsorbedFailures = 20
		}
		var refs []int
		for _, r := range e.Refs {
			if r >= first && r <= last {
				refs = append(refs, r)
			}
		}
		e.Refs = refs
		var qs []Quote
		for _, q := range e.Quotes {
			q.Text = clip(q.Text, 200)
			if q.Text != "" && q.Ref >= first && q.Ref <= last && len(qs) < 3 {
				qs = append(qs, q)
			}
		}
		e.Quotes = qs
		e.Chunk = chunk
		e.Session = session
		e.ID = fmt.Sprintf("c%03d-e%d", chunk, len(out))
		out = append(out, e)
		if len(out) == 8 {
			break
		}
	}
	a.Episodes = out
	return a, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	return s
}

func ParseMerge(raw []byte, known map[string]bool) (MergeAnswer, error) {
	var a MergeAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, fmt.Errorf("reply does not match the merge schema: %w", err)
	}
	if a.Skills == nil {
		return a, fmt.Errorf(`reply has no "skills" array`)
	}
	used, keys := map[string]bool{}, map[string]bool{}
	var out []Skill
	for _, s := range a.Skills {
		s.Key = Slug(s.Key)
		if s.Key == "" {
			s.Key = Slug(s.Title)
		}
		s.Title = clip(s.Title, 60)
		s.Sentence = clip(s.Sentence, 200)
		s.Domain = clip(s.Domain, 40)
		var ws []string
		s.Shape = pick(s.Shape, []string{"whole", "drills", "both"}, "whole", "shape", &ws)
		var eps []string
		for _, id := range s.Episodes {
			if known[id] && !used[id] {
				used[id] = true
				eps = append(eps, id)
			}
		}
		s.Episodes = eps
		var sp []string
		for _, p := range s.StuckPoints {
			if p = clip(p, 100); p != "" && len(sp) < 6 {
				sp = append(sp, p)
			}
		}
		s.StuckPoints = sp
		if s.Key == "" || s.Title == "" || s.Sentence == "" || len(s.Episodes) == 0 || keys[s.Key] {
			continue
		}
		keys[s.Key] = true
		out = append(out, s)
	}
	a.Skills = out
	a.Areas = parseAreas(a.Areas, keys)
	if len(out) > 0 && len(a.Areas) == 0 {
		return a, fmt.Errorf(`reply has no "areas" that name keys from "skills"`)
	}
	var missing []string
	for _, m := range a.FocusMissing {
		if m = clip(m, 60); m != "" && len(missing) < 6 {
			missing = append(missing, m)
		}
	}
	a.FocusMissing = missing
	return a, nil
}

func parseAreas(in []Area, skills map[string]bool) []Area {
	var out []Area
	used, keys := map[string]bool{}, map[string]bool{}
	for _, ar := range in {
		if len(out) == MaxAreas {
			break
		}
		if ar.Key = Slug(ar.Key); ar.Key == "" {
			ar.Key = Slug(ar.Title)
		}
		if skills[ar.Key] || keys[ar.Key] {
			ar.Key = strings.TrimRight(ar.Key[:min(len(ar.Key), 35)], "-") + "-area"
		}
		ar.Title, ar.Sentence, ar.Domain = clip(ar.Title, 60), clip(ar.Sentence, 200), clip(ar.Domain, 40)
		var members []string
		for _, k := range ar.Skills {
			if k = Slug(k); skills[k] && !used[k] {
				used[k] = true
				members = append(members, k)
			}
		}
		ar.Skills = members
		if ar.Key == "" || ar.Title == "" || len(members) == 0 {
			continue
		}
		keys[ar.Key] = true
		out = append(out, ar)
	}
	return out
}
