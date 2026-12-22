package pick

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/scan"
	"github.com/medunes/gym/internal/tui"
)

var (
	areaColors = []lipgloss.AdaptiveColor{
		{Light: "#257DE0", Dark: "#338CED"},
		{Light: "#F47230", Dark: "#E76624"},
		{Light: "#00B894", Dark: "#00A888"},
		{Light: "#F2A600", Dark: "#D28E05"},
	}
	sideColor = lipgloss.AdaptiveColor{Light: "#7A7A7A", Dark: "#8C8C8C"}
	restColor = lipgloss.AdaptiveColor{Light: "#C9C9C9", Dark: "#4B4B4B"}
	gapStyle  = map[string]lipglossStyle{"high": stBad, "medium": stAsk, "low": stOK}
)

type topicRow struct {
	t     *scan.Topic
	color lipgloss.AdaptiveColor
	child bool
	head  string
}

func topicRows(m *scan.Map) []topicRow {
	var out []topicRow
	for i, a := range m.Areas {
		r := topicRow{t: a, color: areaColors[i%len(areaColors)]}
		if i == 0 {
			r.head = "MAIN AREAS"
		}
		out = append(out, r)
		for _, c := range a.Concepts {
			out = append(out, topicRow{t: c, color: r.color, child: true})
		}
	}
	for i, t := range m.Side {
		r := topicRow{t: t, color: sideColor}
		if i == 0 {
			r.head = "OTHER TOPICS"
			if !m.Grouped {
				r.head = "TOPICS"
			}
		}
		out = append(out, r)
	}
	return out
}

func clock(seconds float64) string {
	m := int(math.Round(seconds / 60))
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh %02dm", m/60, m%60)
}

func amount(m *scan.Map, t *scan.Topic) string {
	if m.Timed {
		return clock(t.Seconds)
	}
	return fmt.Sprintf("%d msg", t.Messages)
}

func percent(f float64) string {
	if f > 0 && f < 0.01 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", 100*f)
}

func hbar(share, top float64, width int, child bool) string {
	if width < 1 || top <= 0 {
		return ""
	}
	if child {
		n := int(math.Round(share / top * float64(width)))
		return fit(strings.Repeat("━", max(1, n)), width)
	}
	n := int(math.Round(share / top * float64(width*8)))
	s := strings.Repeat("█", n/8)
	if r := n % 8; r > 0 {
		s += string([]rune("▏▎▍▌▋▊▉")[r-1])
	}
	if s == "" {
		s = "▏"
	}
	return fit(s, width)
}

func composition(m *scan.Map, width int) string {
	type part struct {
		share float64
		color lipgloss.AdaptiveColor
	}
	var parts []part
	for i, a := range m.Areas {
		parts = append(parts, part{a.Share, areaColors[i%len(areaColors)]})
	}
	side := 0.0
	for _, t := range m.Side {
		side += t.Share
	}
	parts = append(parts, part{side, sideColor}, part{m.Rest, restColor})
	var kept []part
	for _, p := range parts {
		if p.share*float64(width) >= 0.5 {
			kept = append(kept, p)
		}
	}
	room := width - max(0, len(kept)-1)
	var out []string
	used, sum := 0, 0.0
	for i, p := range kept {
		sum += p.share
		end := int(math.Round(sum * float64(room)))
		if i == len(kept)-1 {
			end = room
		}
		if n := end - used; n > 0 {
			out = append(out, lipgloss.NewStyle().Foreground(p.color).Render(strings.Repeat("█", n)))
			used = end
		}
	}
	return strings.Join(out, " ")
}

func sparkline(v []float64) string {
	var b strings.Builder
	for _, x := range v {
		if x < 0.02 {
			b.WriteRune('·')
			continue
		}
		b.WriteRune([]rune("▁▂▃▄▅▆▇█")[min(7, int(x*8))])
	}
	return b.String()
}

type mapCols struct{ title, bar, note int }

func columns(w, lead int) mapCols {
	c := mapCols{bar: 16, note: 11}
	if w < 90 {
		c.bar = 10
	}
	if w < 74 {
		c.note = 0
	}
	c.title = max(12, w-lead-c.bar-c.note-29)
	return c
}

func mapHeader(m *scan.Map, w, lead int) string {
	c := columns(w, lead)
	what := "TIME"
	if !m.Timed {
		what = "SIZE"
	}
	return stDim.Render(fit(strings.Repeat(" ", lead)+fit("", c.title+2)+fit("SHARE", c.bar+7)+fmt.Sprintf("%7s   %-6s  ", what, "GAP")+fit("LAB", c.note), w))
}

type span struct {
	text  string
	style lipglossStyle
}

func paint(spans []span, w int, cur bool) string {
	var b strings.Builder
	left := w
	for _, s := range append(spans, span{}) {
		t := s.text
		if t == "" {
			t = strings.Repeat(" ", max(0, left))
		}
		if t = fit(t, min(left, ansi.StringWidth(t))); t == "" {
			continue
		}
		left -= ansi.StringWidth(t)
		if cur {
			s.style = s.style.Background(stCursor.GetBackground()).Bold(true).Faint(false)
		}
		b.WriteString(s.style.Render(t))
	}
	return b.String()
}

func mapRow(m *scan.Map, r topicRow, top float64, w, lead int, note string, noteStyle lipglossStyle) []span {
	c := columns(w, lead)
	title, dot := oneLine(r.t.Title), "● "
	if r.child {
		dot = "    "
	}
	title = fit(title, c.title-len([]rune(dot)))
	bar := hbar(r.t.Share, top, c.bar, r.child)
	nums := fmt.Sprintf("  %4s  %7s   ", percent(r.t.Share), amount(m, r.t))
	gap := fmt.Sprintf("%-6s", r.t.Gap)
	col := lipgloss.NewStyle().Foreground(r.color)
	none := lipgloss.NewStyle()
	return []span{{dot, col}, {title + "  ", none.Bold(!r.child)}, {bar, col}, {nums, none},
		{gap + "  ", gapStyle[r.t.Gap]}, {fit(note, c.note), noteStyle}}
}

func topShare(m *scan.Map) float64 {
	top := 0.0
	for _, t := range m.Topics() {
		top = max(top, t.Share)
	}
	return top
}

func mapTitle(m *scan.Map) string {
	s := fmt.Sprintf("what you worked on · %s · %s", count(m.Sessions, "session"), count(m.Messages, "message"))
	if m.Timed {
		s += " · about " + clock(m.Seconds) + " active"
	}
	return s
}

func restLine(m *scan.Map) string {
	if m.Rest < 0.005 {
		return ""
	}
	return fmt.Sprintf("not in a topic: %s (small talk, lookups, boilerplate)", percent(m.Rest))
}

func focusLine(m *scan.Map) string {
	if m.Focus == "" {
		return ""
	}
	s := "focus: " + m.Focus
	if len(m.FocusMissing) > 0 {
		s += " · nothing found on: " + strings.Join(m.FocusMissing, ", ")
	}
	return s
}

func MapChart(m *scan.Map, w int) string {
	w = min(max(w, 60), 120)
	lines := []string{stHead.Render(mapTitle(m)), "", composition(m, w), "", mapHeader(m, w, 0)}
	top := topShare(m)
	for _, r := range topicRows(m) {
		if r.head != "" {
			lines = append(lines, stDim.Render(r.head))
		}
		lines = append(lines, paint(mapRow(m, r, top, w, 0, r.t.Reason, stAsk), w, false))
	}
	for _, l := range []string{restLine(m), focusLine(m)} {
		if l != "" {
			lines = append(lines, stDim.Render(l))
		}
	}
	return strings.Join(lines, "\n")
}

func (a *App) openMap(from int) {
	m, err := scan.LoadMap(a.dir)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.mp, a.mrows, a.mapFrom, a.screen = m, topicRows(m), from, screenMap
	a.mcur, a.mtop, a.ticks = 0, 0, map[string]bool{}
	a.loadLabs()
	for _, t := range m.Suggested() {
		if it := a.labs[t.Key]; it == nil || it.Status == "pending" {
			a.ticks[t.Key] = true
		}
	}
	a.mapStatus()
}

func (a *App) loadLabs() {
	a.labs = map[string]*gymq.Item{}
	if q, err := gymq.Load(); err == nil {
		for _, t := range a.mp.Topics() {
			if it := q.In(a.mp.Scan, t.Key); it != nil {
				a.labs[t.Key] = it
			}
		}
	}
}

func (a *App) mapStatus() {
	n := len(a.ticks)
	switch {
	case len(a.mrows) == 0:
		a.status = "no topics found in this scan"
	case n == 0 && !a.mp.Grouped:
		a.status = "this scan is from an older gym: f groups the topics into areas"
	case n == 0:
		a.status = "space ticks a topic, ⏎ then writes its lab"
	default:
		e := scan.EstimateFor(nil, 0)
		a.status = fmt.Sprintf("%s ticked · %s tokens · ⏎ starts the work", count(n, "lab"), kTok(n*e.PerGymTokens))
	}
}

func (a *App) topic() *scan.Topic {
	if a.mcur < 0 || a.mcur >= len(a.mrows) {
		return nil
	}
	return a.mrows[a.mcur].t
}

func (a *App) written(t *scan.Topic) string {
	if it := a.labs[t.Key]; it != nil && it.Status == "done" {
		return it.GymPath
	}
	return ""
}

func (a *App) keyMap(k tui.Key) {
	if move(&a.mcur, len(a.mrows), k, 8) {
		return
	}
	t := a.topic()
	switch {
	case k.Name == "esc" || k.Name == "left" || isRune(k, 'h'):
		a.screen, a.status = a.mapFrom, ""
		a.index = scan.Index()
	case isRune(k, 'q'):
		a.quit = true
	case isRune(k, ' ') && t != nil:
		if a.written(t) != "" {
			a.status = "this lab is written: o opens it"
			return
		}
		if a.ticks[t.Key] {
			delete(a.ticks, t.Key)
		} else {
			a.ticks[t.Key] = true
		}
		a.mapStatus()
		move(&a.mcur, len(a.mrows), tui.Key{Name: "down"}, 1)
	case isRune(k, 'o') && t != nil:
		if p := a.written(t); p != "" {
			a.open(p)
		} else {
			a.status = "no lab on this topic yet: space ticks it, ⏎ writes it"
		}
	case isRune(k, 'f'):
		a.input = &input{label: "focus on: ", value: a.mp.Focus, done: a.refocus}
	case k.Name == "enter":
		if len(a.ticks) == 0 && t != nil && a.written(t) != "" {
			a.open(a.written(t))
			return
		}
		a.writeTicked()
	}
}

func (a *App) refocus(focus string) {
	if focus == a.mp.Focus && a.mp.Grouped {
		return
	}
	if err := scan.SetFocus(a.dir, focus); err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.useAgent()
	opt := a.runner
	a.openScan(a.dir)
	if a.runner = opt; opt != nil {
		a.runScan()
		return
	}
	a.status = "the grouping step runs again with your focus · ⏎ copies its prompt"
}

func (a *App) useAgent() {
	if a.runner != nil || a.refused || a.meta == nil || a.meta.Samples < 2 {
		return
	}
	for _, o := range a.env.Runners(a.env.Cfg) {
		if o.Name != "manual" {
			o := o
			a.runner = &o
			return
		}
	}
}

func (a *App) writeTicked() {
	var picks, drops []string
	for _, r := range a.mrows {
		it := a.labs[r.t.Key]
		switch {
		case a.ticks[r.t.Key]:
			picks = append(picks, r.t.Key)
		case it != nil && it.Status == "pending":
			drops = append(drops, r.t.Key)
		}
	}
	if len(picks) == 0 {
		a.status = "nothing is ticked: space ticks a topic, ⏎ then writes its lab"
		return
	}
	items, err := scan.Choose(a.dir, picks, drops)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.screen = screenScan
	a.useAgent()
	if a.runner != nil {
		a.refresh()
		a.next()
		a.writeLabs()
		return
	}
	for _, it := range items {
		q, qi, prof, err := a.load(it.ID)
		if err == nil {
			_, err = gymq.AcceptTo(a.env.Ctx, q, qi, a.manual(), prof, io.Discard)
		}
		if err != nil && !errors.Is(err, gymq.ErrPending) {
			a.refresh()
			a.status = "✗ " + err.Error()
			return
		}
	}
	a.refresh()
	a.next()
	a.status = "draft prompts ready · ⏎ copies one, ⏎ again with the AI's reply · a lets an agent write them"
}

func (a *App) writeLabs() {
	opt := *a.runner
	r, err := a.env.Runner(a.env.Cfg, opt.Name, opt.Model)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	var ids []string
	for _, x := range a.srows {
		if x.kind == "write" && x.item.Status == "authoring" {
			ids = append(ids, x.item.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	a.startJob(fmt.Sprintf("writing %s with %s", count(len(ids), "lab"), opt.Label()), func(ctx context.Context, w io.Writer) jobResult {
		res := jobResult{what: "author"}
		for _, id := range ids {
			q, qi, prof, err := a.load(id)
			if err == nil {
				var path string
				if path, err = gymq.AcceptTo(ctx, q, qi, r, prof, w); err == nil {
					res.path = path
					res.written++
					continue
				}
				err = fmt.Errorf("%s: %w", qi.Title, err)
			}
			res.err = err
			if setup := (*agent.SetupError)(nil); ctx.Err() != nil || agent.IsAuth(err) || agent.IsQuota(err) || errors.As(err, &setup) {
				break
			}
		}
		return res
	})
}

func (a *App) renderMap(w, h int) []string {
	const lead = 5
	m := a.mp
	lines := []string{bar(mapTitle(m), w), " " + composition(m, w-2)}
	if f := focusLine(m); f != "" {
		lines = append(lines, stAsk.Render(fit(" "+f, w)))
	}
	lines = append(lines, mapHeader(m, w, lead))

	type line struct {
		text string
		row  int
	}
	var body []line
	top := topShare(m)
	for i, r := range a.mrows {
		if r.head != "" {
			body = append(body, line{stDim.Render(fit(" "+r.head, w)), -1})
		}
		tick, note, st := "[ ] ", "", stDim
		if a.ticks[r.t.Key] {
			tick = "[x] "
		}
		if r.t.Suggested {
			note, st = r.t.Reason, stAsk
		}
		if a.written(r.t) != "" {
			tick, note, st = " ✓  ", "written", stOK
		}
		ts, mark := stDim, " "
		if i == a.mcur {
			mark = "›"
		}
		if a.ticks[r.t.Key] || a.written(r.t) != "" {
			ts = stOK
		}
		spans := append([]span{{mark, lipgloss.NewStyle()}, {tick, ts}}, mapRow(m, r, top, w, lead, note, st)...)
		body = append(body, line{paint(spans, w, i == a.mcur), i})
	}
	if l := restLine(m); l != "" {
		body = append(body, line{stDim.Render(fit(strings.Repeat(" ", lead)+l, w)), -1})
	}

	var detail []string
	if t := a.topic(); t != nil && h >= 20 {
		detail = a.topicDetail(t, w)
	}
	visible := max(1, h-3-len(lines)-len(detail))
	at := 0
	for i, l := range body {
		if l.row == a.mcur {
			at = i
		}
	}
	if a.mcur == 0 {
		a.mtop = 0
	}
	scroll(&at, &a.mtop, visible)
	for i := a.mtop; i < len(body) && i < a.mtop+visible; i++ {
		lines = append(lines, body[i].text)
	}
	for len(lines) < h-3-len(detail) {
		lines = append(lines, "")
	}
	return footer(append(lines, detail...), w, h, a.status, helpMap)
}

func (a *App) topicDetail(t *scan.Topic, w int) []string {
	label := func(name, text string) string {
		return fit("   "+stHead.Render(fmt.Sprintf("%-9s", name))+" "+text, w)
	}
	gap := t.Gap
	if t.Absorbed > 0 {
		gap += fmt.Sprintf(" · the agent fixed %s alone", count(t.Absorbed, "failure"))
	}
	if t.Why > 0 {
		gap += fmt.Sprintf(" · you asked why %s", count(t.Why, "time"))
	}
	name := oneLine(t.Title)
	if ansi.StringWidth(name) > w-8 {
		name = ansi.Truncate(name, max(1, w-8), "…")
	}
	return []string{
		fit(" "+stDim.Render("── ")+lipgloss.NewStyle().Bold(true).Render(name)+stDim.Render(" "+strings.Repeat("─", max(0, w-6-ansi.StringWidth(name)))), w),
		label("lab", oneLine(t.Sentence)),
		label("when", "start "+sparkline(t.Timeline)+" end"),
		label("gap", gap),
		label("decisions", fmt.Sprintf("you %d · agent %d · together %d", t.You, t.Agent, t.Both)),
	}
}

func (a *App) elapsed() time.Duration { return time.Since(a.started).Round(time.Second) }
