package gymq

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/medunes/gym/internal/paths"
)

type Item struct {
	ID         string   `json:"id"`
	Key        string   `json:"key"`
	Title      string   `json:"title"`
	Sentence   string   `json:"sentence"`
	Domain     string   `json:"domain"`
	Shape      string   `json:"shape"`
	Level      string   `json:"level"`
	Stuck      []string `json:"stuck,omitempty"`
	Skills     []string `json:"skills,omitempty"`
	Covers     []string `json:"covers,omitempty"`
	Evidence   string   `json:"evidence"`
	Deny       []string `json:"deny,omitempty"`
	Score      float64  `json:"score"`
	Confidence float64  `json:"confidence"`
	Mastery    float64  `json:"mastery"`
	Value      float64  `json:"value"`
	Interest   float64  `json:"interest"`
	Scan       string   `json:"scan"`
	Created    string   `json:"created"`
	Status     string   `json:"status"`
	GymPath    string   `json:"gym_path,omitempty"`
}

func (it *Item) SkillKeys() []string {
	if len(it.Skills) > 0 {
		return it.Skills
	}
	return []string{it.Key}
}

type Queue struct {
	Items []*Item `json:"items"`
}

func Load() (*Queue, error) {
	q := &Queue{}
	b, err := os.ReadFile(paths.Queue())
	if os.IsNotExist(err) {
		return q, nil
	}
	if err != nil {
		return nil, err
	}
	return q, json.Unmarshal(b, q)
}

func (q *Queue) Save() error {
	if err := paths.MkPrivate(paths.Gym()); err != nil {
		return err
	}
	b, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	tmp := paths.Queue() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, paths.Queue())
}

func NewID(key, scan string) string {
	h := sha1.Sum([]byte(key + "|" + scan))
	return hex.EncodeToString(h[:])[:6]
}

func (q *Queue) Upsert(it *Item) bool {
	cut := time.Now().Add(-30 * 24 * time.Hour)
	for i, old := range q.Items {
		if old.Key != it.Key {
			continue
		}
		if old.Scan == it.Scan && old.Status != "pending" {
			return false
		}
		if old.Status == "pending" {
			q.Items[i] = it
			return true
		}
		if old.Status == "done" {
			if t, err := time.Parse(time.RFC3339, old.Created); err == nil && t.After(cut) {
				return false
			}
		}
	}
	q.Items = append(q.Items, it)
	return true
}

func (q *Queue) Recent(key, scan string) bool {
	cut := time.Now().Add(-30 * 24 * time.Hour)
	for _, it := range q.Items {
		if it.Key == key && it.Status == "done" && it.Scan != scan {
			if t, err := time.Parse(time.RFC3339, it.Created); err == nil && t.After(cut) {
				return true
			}
		}
	}
	return false
}

func (q *Queue) In(scan, key string) *Item {
	for _, it := range q.Items {
		if it.Scan == scan && it.Key == key {
			return it
		}
	}
	return nil
}

func (q *Queue) DropPending(scan string) {
	kept := q.Items[:0]
	for _, it := range q.Items {
		if it.Scan != scan || it.Status != "pending" {
			kept = append(kept, it)
		}
	}
	q.Items = kept
}

func (q *Queue) Pending() []*Item {
	var out []*Item
	for _, it := range q.Items {
		if it.Status == "pending" {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func (q *Queue) Authoring() []*Item {
	var out []*Item
	for _, it := range q.Items {
		if it.Status == "authoring" {
			out = append(out, it)
		}
	}
	return out
}

func (q *Queue) Find(id string) (*Item, error) {
	var hit *Item
	for _, it := range q.Items {
		if it.ID == id {
			return it, nil
		}
		if len(id) >= 3 && len(it.ID) >= len(id) && it.ID[:len(id)] == id {
			if hit != nil {
				return nil, errors.New("ambiguous id " + id)
			}
			hit = it
		}
	}
	if hit == nil {
		return nil, errors.New("no proposal with id " + id)
	}
	return hit, nil
}

func WorkDir(id string) string { return filepath.Join(paths.Work(), id) }
