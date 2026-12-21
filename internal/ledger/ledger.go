package ledger

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/medunes/gym/internal/source"
)

type Chunk struct {
	Index   int    `json:"index"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Chapter int    `json:"chapter"`
	Part    int    `json:"part"`
	Parts   int    `json:"parts"`
	First   int    `json:"first"`
	Last    int    `json:"last"`
	Bytes   int    `json:"bytes"`
	Text    string `json:"-"`
}

var rxFail = regexp.MustCompile(`(?i)(\berror\b|\bfail(ed|ure)?\b|denied|refused|timed? ?out|forbidden|unauthori[sz]ed|not found|no such file|panic|traceback|segfault|exit (code|status):? ?[1-9])`)

func Number(sessions []*source.Session) {
	sort.SliceStable(sessions, func(i, j int) bool { return start(sessions[i]) < start(sessions[j]) })
	n := 0
	for _, s := range sessions {
		for i := range s.Msgs {
			n++
			s.Msgs[i].N = n
		}
	}
}

func start(s *source.Session) float64 {
	for _, m := range s.Msgs {
		if m.TS > 0 {
			return m.TS
		}
	}
	return 0
}

const MinChapterBytes = 250

func Chunks(sessions []*source.Session, budget int) (out []Chunk, skipped map[string]int) {
	skipped = map[string]int{}
	for _, s := range sessions {
		for ci, ch := range chapters(s.Msgs) {
			blocks := make([]string, 0, len(ch))
			nums := make([]int, 0, len(ch))
			size, agentBlocks := 0, 0
			for _, m := range ch {
				if b := render(m); b != "" {
					blocks = append(blocks, b)
					nums = append(nums, m.N)
					size += len(b)
					if m.Role == "assistant" && !m.Summary {
						agentBlocks++
					}
				}
			}
			if agentBlocks == 0 || size < MinChapterBytes {
				skipped[s.ID]++
				continue
			}
			parts := pack(blocks, nums, budget)
			for pi, p := range parts {
				head := fmt.Sprintf("SESSION %s:%s · %q · chapter %d · part %d/%d · messages #%d–#%d\n\n",
					s.Agent, s.ID, s.Title, ci, pi+1, len(parts), p.first, p.last)
				txt := head + p.text
				out = append(out, Chunk{Index: len(out), Agent: s.Agent, Session: s.ID, Chapter: ci, Part: pi + 1,
					Parts: len(parts), First: p.first, Last: p.last, Bytes: len(txt), Text: txt})
			}
		}
	}
	return out, skipped
}

func chapters(msgs []source.Msg) [][]source.Msg {
	var out [][]source.Msg
	var cur []source.Msg
	for _, m := range msgs {
		if m.Compaction && !m.Sub && len(cur) > 0 {
			out = append(out, cur)
			cur = nil
		}
		cur = append(cur, m)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

type packed struct {
	text        string
	first, last int
}

func pack(blocks []string, nums []int, budget int) []packed {
	var out []packed
	var b strings.Builder
	first := -1
	last := 0
	flush := func() {
		if b.Len() > 0 {
			out = append(out, packed{text: b.String(), first: first, last: last})
			b.Reset()
			first = -1
		}
	}
	for i, blk := range blocks {
		if b.Len() > 0 && b.Len()+len(blk)+1 > budget {
			flush()
		}
		if first < 0 {
			first = nums[i]
		}
		last = nums[i]
		b.WriteString(blk)
		b.WriteByte('\n')
	}
	flush()
	return out
}

func failSnip(s string, n int) string {
	loc := rxFail.FindStringIndex(s)
	if loc == nil || loc[0] <= n/3 {
		return source.Clip(s, n)
	}
	a := loc[0] - n/3
	for a > 0 && (s[a]&0xC0) == 0x80 {
		a--
	}
	return "…" + source.Clip(s[a:], n)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func render(m source.Msg) string {
	var b strings.Builder
	tag := ""
	if m.Sub {
		tag = " (subagent)"
	}
	if m.Compaction {
		return fmt.Sprintf("---- #%d COMPACTION (the agent's context was summarized here) ----", m.N)
	}
	if m.Summary {
		var t []string
		for _, p := range m.Parts {
			t = append(t, p.Text)
		}
		return fmt.Sprintf("#%d COMPACTION SUMMARY%s (written by the agent, recaps earlier work):\n%s", m.N, tag, source.Clip(strings.Join(t, "\n"), 2500))
	}
	if m.Aborted && m.Role == "user" {
		fmt.Fprintf(&b, "#%d USER%s [interrupted the agent]\n", m.N, tag)
	}
	for _, p := range m.Parts {
		switch {
		case p.T == "text" && m.Role == "user":
			if p.Synthetic || m.Sub || strings.TrimSpace(p.Text) == "" {
				continue
			}
			fmt.Fprintf(&b, "#%d USER: %s\n", m.N, source.Clip(strings.TrimSpace(p.Text), 4000))
		case p.T == "attachment":
			if m.Sub {
				continue
			}
			if strings.TrimSpace(p.Text) == "" {
				fmt.Fprintf(&b, "#%d USER ATTACHED %s (no text extracted)\n", m.N, p.Tool)
			} else {
				fmt.Fprintf(&b, "#%d USER ATTACHED %s: %s\n", m.N, p.Tool, source.Clip(strings.TrimSpace(p.Text), 1500))
			}
		case p.T == "shell":
			fmt.Fprintf(&b, "#%d USER-SHELL (user ran this command): %s\n", m.N, source.Clip(p.Text, 1200))
		case p.T == "text" && m.Role == "assistant":
			lim := 2500
			if m.Sub {
				lim = 700
			}
			fmt.Fprintf(&b, "#%d ASSISTANT%s: %s\n", m.N, tag, source.Clip(strings.TrimSpace(p.Text), lim))
		case p.T == "tool":
			shell := p.Tool == "bash" || p.Tool == "shell"
			failedOut := shell && rxFail.MatchString(p.Output)
			if m.Sub && !p.Error && !failedOut {
				continue
			}
			fmt.Fprintf(&b, "#%d TOOL%s %s: %s", m.N, tag, p.Tool, source.Clip(oneLine(p.Input), 300))
			switch {
			case p.Error:
				fmt.Fprintf(&b, "\n   [ERROR] %s", failSnip(p.Output, 1200))
			case failedOut:
				fmt.Fprintf(&b, "\n   [FAILURE IN OUTPUT] %s", failSnip(p.Output, 1000))
			case shell && strings.TrimSpace(p.Output) != "":
				fmt.Fprintf(&b, "\n   → %s", source.Clip(p.Output, 300))
			}
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
