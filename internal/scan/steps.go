package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/medunes/gym/internal/paths"
)

type Step struct {
	Key    string
	Kind   string
	Label  string
	State  string
	Prompt string
	Error  string
}

func ReadMeta(dir string) (*Meta, error) { return readMeta(dir) }

func Steps(dir string) ([]Step, *Meta, error) {
	meta, err := readMeta(dir)
	if err != nil {
		return nil, nil, err
	}
	titles := map[string]string{}
	for _, s := range meta.Sources {
		titles[s.ID] = s.Title
	}
	var out []Step
	add := func(key, kind, label string) {
		st := Step{Key: key, Kind: kind, Label: label, State: "waiting"}
		switch {
		case exists(filepath.Join(dir, "answers", key+".json")):
			st.State = "answered"
		case exists(filepath.Join(dir, "inbox", key+".error.txt")):
			st.State = "rejected"
			b, _ := os.ReadFile(filepath.Join(dir, "inbox", key+".error.txt"))
			st.Error = strings.TrimSpace(string(b))
			st.Prompt = filepath.Join(dir, "outbox", key+".md")
		case exists(filepath.Join(dir, "outbox", key+".md")):
			st.State = "ready"
			st.Prompt = filepath.Join(dir, "outbox", key+".md")
		}
		out = append(out, st)
	}
	for _, c := range meta.Chunks {
		label := titles[c.Session]
		if label == "" {
			label = c.Session
		}
		if c.Parts > 1 || c.Chapter > 0 {
			label += fmt.Sprintf(" · chapter %d part %d/%d", c.Chapter+1, c.Part, c.Parts)
		}
		add(chKey(c.Index), "extract", label)
	}
	for i := 0; i < meta.Samples; i++ {
		label := "group the episodes into skills"
		if meta.Samples > 1 {
			label += fmt.Sprintf(" (pass %d of %d)", i+1, meta.Samples)
		}
		add(mergeKey(i), "merge", label)
	}
	return out, meta, nil
}

func InboxPath(dir, key string) string {
	_ = os.Remove(filepath.Join(dir, "inbox", key+".error.txt"))
	return filepath.Join(dir, "inbox", key+".md")
}

type SessionScan struct {
	Dir             string
	Done            bool
	Answered, Total int
}

func Index() map[string]SessionScan {
	out := map[string]SessionScan{}
	ents, _ := os.ReadDir(paths.Scans())
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		dir := filepath.Join(paths.Scans(), n)
		steps, meta, err := Steps(dir)
		if err != nil {
			continue
		}
		s := SessionScan{Dir: dir, Done: meta.Done, Total: len(steps)}
		for _, st := range steps {
			if st.State == "answered" {
				s.Answered++
			}
		}
		for _, src := range meta.Sources {
			out[src.ID] = s
		}
	}
	return out
}
