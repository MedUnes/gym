package scan

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/medunes/gym/internal/evidence"
	"github.com/medunes/gym/internal/ledger"
)

const (
	maxPause    = 5 * 60.0
	timelineLen = 24
)

type message struct {
	N          int     `json:"n"`
	TS         float64 `json:"ts"`
	Session    string  `json:"session"`
	Sub        bool    `json:"sub"`
	Compaction bool    `json:"compaction"`
	Summary    bool    `json:"summary"`
}

type activity struct {
	timed   bool
	seconds float64
	weight  []float64
	secs    []float64
	owners  [][]int
}

func loadMessages(dir string) ([]message, error) {
	f, err := os.Open(filepath.Join(dir, "transcript.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	var out []message
	for {
		var m message
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		if !m.Sub && !m.Compaction && !m.Summary {
			out = append(out, m)
		}
	}
}

func chunkOf(chunks []ledger.Chunk, n int) int {
	for i, c := range chunks {
		if n >= c.First && n <= c.Last {
			return i
		}
	}
	return -1
}

func measure(msgs []message, chunks []ledger.Chunk, eps []evidence.Episode) activity {
	var a activity
	byChunk := map[int][]int{}
	for i, e := range eps {
		byChunk[e.Chunk] = append(byChunk[e.Chunk], i)
	}
	stamped := 0
	for i, m := range msgs {
		c := chunkOf(chunks, m.N)
		if c < 0 {
			continue
		}
		s := 0.0
		if m.TS > 0 {
			stamped++
			if i+1 < len(msgs) && msgs[i+1].Session == m.Session && msgs[i+1].TS > m.TS {
				// A long pause is not work. Count at most five minutes of it.
				s = min((msgs[i+1].TS-m.TS)/1000, maxPause)
			}
		}
		a.secs = append(a.secs, s)
		a.seconds += s
		a.owners = append(a.owners, nearest(eps, byChunk[chunks[c].Index], m.N))
	}
	a.timed = a.seconds >= 60 && stamped*10 >= len(a.secs)*8
	a.weight = make([]float64, len(a.secs))
	for i, s := range a.secs {
		a.weight[i] = 1
		if a.timed {
			a.weight[i] = s
		}
	}
	return a
}

func nearest(eps []evidence.Episode, in []int, n int) []int {
	var best []int
	dist := 1 << 30
	for _, i := range in {
		own := 1 << 30
		for _, r := range eps[i].Refs {
			own = min(own, max(r-n, n-r))
		}
		if own < dist {
			best, dist = nil, own
		}
		if own == dist {
			best = append(best, i)
		}
	}
	return best
}

func (a activity) fill(t *Topic, member func(ep int) bool) {
	total, messages := 0.0, 0.0
	in, all := make([]float64, timelineLen), make([]float64, timelineLen)
	for i, w := range a.weight {
		b := i * timelineLen / len(a.weight)
		total += w
		all[b] += w
		mine := 0.0
		for _, o := range a.owners[i] {
			if member(o) {
				mine++
			}
		}
		if mine > 0 {
			mine /= float64(len(a.owners[i]))
			in[b] += w * mine
			t.Seconds += a.secs[i] * mine
			t.Share += w * mine
			messages += mine
		}
	}
	t.Messages = int(math.Round(messages))
	if total > 0 {
		t.Share /= total
	}
	t.Timeline = make([]float64, timelineLen)
	for b := range in {
		if all[b] > 0 {
			t.Timeline[b] = in[b] / all[b]
		}
	}
}
