package profile

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/medunes/gym/internal/evidence"
)

type Obs struct {
	Alpha      float64 `json:"alpha"`
	Beta       float64 `json:"beta"`
	Conceptual int     `json:"conceptual"`
	Episodes   int     `json:"episodes"`
	At         string  `json:"at"`
}

type Skill struct {
	Title    string         `json:"title"`
	Domain   string         `json:"domain,omitempty"`
	Sessions map[string]Obs `json:"sessions"`
	Rejected int            `json:"rejected,omitempty"`
	Accepted int            `json:"accepted,omitempty"`
}

type Profile struct {
	path   string
	Skills map[string]*Skill `json:"skills"`
}

func Load(path string) (*Profile, error) {
	p := &Profile{path: path, Skills: map[string]*Skill{}}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, p); err != nil {
		return nil, err
	}
	if p.Skills == nil {
		p.Skills = map[string]*Skill{}
	}
	return p, nil
}

func (p *Profile) Save() error {
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

func Contribution(eps []evidence.Episode) Obs {
	var o Obs
	for _, e := range eps {
		if e.Delegation == "deliberate" {
			continue
		}
		a, b := 0.0, 0.0
		f := e.Features
		switch f.IntroducedBy {
		case "user":
			a += 1
		case "agent":
			b += 0.5
		}
		switch f.DecidedBy {
		case "user":
			a += 1
		case "agent":
			b += 1
		case "mixed":
			a += 0.5
			b += 0.5
		}
		switch f.FailureResponse {
		case "user_hypothesis":
			a += 1
		case "delegated":
			b += 1
		}
		switch f.Questions {
		case "conceptual":
			a += 0.5
			o.Conceptual++
		default:
			b += 0.25
		}
		switch f.Corrections {
		case "right":
			a += 1.5
		case "wrong":
			b += 1
		}
		if f.VerifiedOutput {
			a += 0.5
		} else {
			b += 0.5
		}
		switch f.Engagement {
		case "rising":
			a += 0.25
		case "falling":
			b += 0.25
		}
		switch e.Delegation {
		case "passive":
			b += 0.5
		case "none":
			a += 0.5
		}
		b += 0.5 * math.Min(float64(e.AbsorbedFailures), 4)
		if e.Stuck {
			b += 0.5
		}
		o.Alpha += a
		o.Beta += b
		o.Episodes++
	}
	return o
}

func Value(eps []evidence.Episode) float64 {
	if len(eps) == 0 {
		return 0
	}
	kind := map[string]float64{"mechanism": 1, "lookup": 0.1}
	dur := map[string]float64{"high": 1, "med": 0.7, "low": 0.35}
	blast := map[string]float64{"high": 1, "med": 0.75, "low": 0.5}
	sum := 0.0
	for _, e := range eps {
		sum += kind[e.Kind] * dur[e.Durability] * blast[e.BlastRadius]
	}
	return sum / float64(len(eps))
}

func (p *Profile) Record(key, title, domain, session string, o Obs) {
	s := p.Skills[key]
	if s == nil {
		s = &Skill{Sessions: map[string]Obs{}}
		p.Skills[key] = s
	}
	s.Title, s.Domain = title, domain
	o.At = time.Now().UTC().Format(time.RFC3339)
	s.Sessions[session] = o
}

func (p *Profile) Forget(session string) {
	for k, s := range p.Skills {
		delete(s.Sessions, session)
		if len(s.Sessions) == 0 && s.Rejected == 0 && s.Accepted == 0 {
			delete(p.Skills, k)
		}
	}
}

func (p *Profile) Totals(key string) (alpha, beta float64) {
	if s := p.Skills[key]; s != nil {
		for _, o := range s.Sessions {
			alpha += o.Alpha
			beta += o.Beta
		}
	}
	return alpha, beta
}

func (p *Profile) Mastery(key string) (float64, float64) {
	a, b := p.Totals(key)
	return MasteryFrom(a, b), a + b
}

func MasteryFrom(alpha, beta float64) float64 { return (1 + alpha) / (2 + alpha + beta) }

func (p *Profile) Interest(key string) float64 {
	s := p.Skills[key]
	if s == nil {
		return 0.5
	}
	n, concept := 0, 0
	for _, o := range s.Sessions {
		if o.Episodes > 0 {
			n++
		}
		concept += o.Conceptual
	}
	v := 0.5 + 0.5*math.Min(1, float64(n-1)/3)
	v += 0.1 * math.Min(float64(concept), 3)
	if v > 1 {
		v = 1
	}
	return v * math.Pow(0.5, float64(s.Rejected))
}

func (p *Profile) Reject(key string) {
	if s := p.Skills[key]; s != nil {
		s.Rejected++
	}
}

func (p *Profile) Accept(key string) {
	if s := p.Skills[key]; s != nil {
		s.Accepted++
	}
}

func (p *Profile) Known() []string {
	var out []string
	for k, s := range p.Skills {
		out = append(out, k+": "+s.Title)
	}
	sort.Strings(out)
	return out
}

func Level(mastery float64) string {
	switch {
	case mastery < 0.35:
		return "guided"
	case mastery < 0.6:
		return "standard"
	}
	return "stretch"
}

func Gap(mastery float64) string {
	return map[string]string{"guided": "high", "standard": "medium", "stretch": "low"}[Level(mastery)]
}
