package pick

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/x/ansi"
)

type mdBlock struct {
	fold    bool
	summary string
	body    []string
	open    bool
}

var (
	detailsOpen  = regexp.MustCompile(`(?i)^\s*<details>\s*(?:<summary>(.*?)</summary>)?\s*(.*)$`)
	summaryOnly  = regexp.MustCompile(`(?i)^\s*<summary>(.*?)</summary>\s*(.*)$`)
	detailsClose = regexp.MustCompile(`(?i)</details>\s*$`)
)

func parseMD(src string) []mdBlock {
	var out []mdBlock
	plain := mdBlock{}
	flush := func() {
		if len(plain.body) > 0 {
			out = append(out, plain)
			plain = mdBlock{}
		}
	}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		m := detailsOpen.FindStringSubmatch(lines[i])
		if m == nil {
			plain.body = append(plain.body, lines[i])
			continue
		}
		flush()
		b := mdBlock{fold: true, summary: strings.TrimSpace(m[1])}
		rest := m[2]
		if b.summary == "" && i+1 < len(lines) {
			if s := summaryOnly.FindStringSubmatch(lines[i+1]); s != nil {
				b.summary, rest = strings.TrimSpace(s[1]), s[2]
				i++
			}
		}
		if b.summary == "" {
			b.summary = "Details"
		}
		closed := false
		if rest != "" {
			if detailsClose.MatchString(rest) {
				rest, closed = detailsClose.ReplaceAllString(rest, ""), true
			}
			if strings.TrimSpace(rest) != "" {
				b.body = append(b.body, rest)
			}
		}
		for !closed && i+1 < len(lines) {
			i++
			l := lines[i]
			if detailsClose.MatchString(l) {
				if t := detailsClose.ReplaceAllString(l, ""); strings.TrimSpace(t) != "" {
					b.body = append(b.body, t)
				}
				closed = true
				break
			}
			b.body = append(b.body, l)
		}
		for len(b.body) > 0 && strings.TrimSpace(b.body[0]) == "" {
			b.body = b.body[1:]
		}
		out = append(out, b)
	}
	flush()
	return out
}

func wrap(line string, w int) []string {
	if w < 10 {
		w = 10
	}
	r := []rune(line)
	if len(r) <= w {
		return []string{line}
	}
	indent := len(r) - len([]rune(strings.TrimLeft(line, " ")))
	if indent > w/2 {
		indent = 0
	}
	var out []string
	for len(r) > w {
		cut := w
		for i := w; i > w/2; i-- {
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, string(r[:cut]))
		r = append([]rune(strings.Repeat(" ", indent)), []rune(strings.TrimLeft(string(r[cut:]), " "))...)
	}
	return append(out, string(r))
}

func renderMarkdown(src string, w int, style string) []string {
	if style == "" {
		style = "notty"
	}

	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(max(20, w)), glamour.WithPreservedNewLines())
	out := ""
	if err == nil {
		out, err = r.Render(src)
	}
	var lines []string
	if err != nil {
		for _, l := range strings.Split(src, "\n") {
			lines = append(lines, wrap(strings.ReplaceAll(l, "\t", "    "), w)...)
		}
		return lines
	}
	for _, l := range strings.Split(out, "\n") {
		lines = append(lines, ansi.Truncate(l, w, ""))
	}
	blank := func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (a *App) mdLines(w, focus int) ([]string, []int) {
	if a.mdCache == nil {
		a.mdCache = map[string][]string{}
	}
	return mdLines(a.doc, w, focus, func(i int, body []string, w int) []string {
		k := fmt.Sprintf("%d/%d", i, w)
		if l, ok := a.mdCache[k]; ok {
			return l
		}
		l := renderMarkdown(strings.Join(body, "\n"), w, a.env.MDStyle)
		a.mdCache[k] = l
		return l
	})
}

func mdLines(blocks []mdBlock, w, focus int, render func(i int, body []string, w int) []string) ([]string, []int) {
	if render == nil {
		render = func(_ int, body []string, w int) []string {
			return renderMarkdown(strings.Join(body, "\n"), w, "notty")
		}
	}
	var out []string
	var heads []int
	fold := 0
	for i, b := range blocks {
		if !b.fold {
			if l := render(i, b.body, w); len(l) > 0 {
				out = append(append(out, l...), "")
			}
			continue
		}
		heads = append(heads, len(out))
		mark := "▸ "
		if b.open {
			mark = "▾ "
		}
		hint := ""
		if !b.open {
			hint = "  (⏎ opens)"
		}
		if fold == focus {
			out = append(out, stCursor.Render(fit(mark+b.summary+hint, min(w, ansi.StringWidth(mark+b.summary+hint)+1))))
		} else {
			out = append(out, stHead.Render(mark+b.summary)+stDim.Render(hint))
		}
		if b.open {
			for _, l := range render(i, b.body, w-2) {
				out = append(out, stDim.Render("│ ")+l)
			}
			out = append(out, "")
		}
		fold++
	}
	return out, heads
}
