package pick

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/scan"
)

func bigMap(areas, concepts, side int) *scan.Map {
	line := make([]float64, 24)
	for i := range line {
		line[i] = float64(i) / 23
	}
	topic := func(key, title string, share float64) *scan.Topic {
		return &scan.Topic{Key: key, Title: title, Sentence: strings.Repeat("Build one part and test it. ", 9), Share: share, Seconds: share * 90000,
			Messages: 40, Gap: []string{"high", "medium", "low"}[len(key)%3], Timeline: line, You: 12, Agent: 31, Both: 4, Absorbed: 9, Why: 3}
	}
	m := &scan.Map{Scan: "s", Sessions: 3, Messages: 4200, Timed: true, Seconds: 90000, Grouped: true, Rest: 0.04, Focus: "raft, نظام التوزيع, 分布式系统", FocusMissing: []string{"raft"}}
	for i := 0; i < areas; i++ {
		a := topic(fmt.Sprintf("area-%d", i), "分布式系统 leader election and log replication under partitions", 0.8/float64(areas))
		a.Suggested, a.Reason = true, "main area"
		for c := 0; c < concepts; c++ {
			a.Concepts = append(a.Concepts, topic(fmt.Sprintf("a%d-c%d", i, c), "Order writes across nodes that disagree", a.Share/float64(concepts)))
		}
		m.Areas = append(m.Areas, a)
	}
	for i := 0; i < side; i++ {
		m.Side = append(m.Side, topic(fmt.Sprintf("side-%d", i), "انتخاب القائد", 0.16/float64(side)))
	}
	return m
}

func TestMapFitsEveryTerminal(t *testing.T) {
	for _, m := range []*scan.Map{bigMap(4, 5, 12), bigMap(1, 1, 0), bigMap(0, 0, 3), {Scan: "empty"}} {
		a := &App{mp: m, mrows: topicRows(m), screen: screenMap, ticks: map[string]bool{"area-0": true}, labs: map[string]*gymq.Item{}}
		for _, w := range []int{30, 40, 60, 80, 100, 200} {
			for _, h := range []int{8, 14, 24, 50} {
				for a.mcur = 0; a.mcur < max(1, len(a.mrows)); a.mcur++ {
					out := a.Render(w, h)
					lines := strings.Split(out, "\n")
					if len(lines) > h {
						t.Fatalf("%dx%d: %d lines", w, h, len(lines))
					}
					for _, l := range lines {
						if n := ansi.StringWidth(l); n > w {
							t.Fatalf("%dx%d: %d columns: %q", w, h, n, ansi.Strip(l))
						}
					}
					if len(a.mrows) > 0 && !strings.Contains(ansi.Strip(out), "›") {
						t.Fatalf("%dx%d: row %d is not visible", w, h, a.mcur)
					}
				}
			}
		}
		for _, l := range strings.Split(MapChart(m, 80), "\n") {
			if n := ansi.StringWidth(l); n > 80 {
				t.Fatalf("chart: %d columns: %q", n, ansi.Strip(l))
			}
		}
	}
}
