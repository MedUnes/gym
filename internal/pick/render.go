package pick

import (
	"fmt"
	"os"
	"strings"
	"time"

	kbind "github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/x/ansi"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/source"
)

func configPath() string { return tilde(agent.ConfigPath()) }

func tilde(p string) string {
	h, err := os.UserHomeDir()
	if err == nil && h != "" && strings.HasPrefix(p, h+string(os.PathSeparator)) {
		return "~" + p[len(h):]
	}
	return p
}

func sizeOf(s source.Info) string {
	switch {
	case s.Msgs > 0:
		return fmt.Sprintf("%d msg", s.Msgs)
	case s.Bytes > 0:
		return human(s.Bytes)
	}
	return ""
}

func human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	}
	return fmt.Sprintf("%d bytes", n)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func scroll(cur, top *int, visible int) {
	if visible < 1 {
		visible = 1
	}
	if *cur < *top {
		*top = *cur
	}
	if *cur >= *top+visible {
		*top = *cur - visible + 1
	}
	if *top < 0 {
		*top = 0
	}
}

func kTok(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("~%dk", (n+500)/1000)
	}
	return fmt.Sprintf("~%d", n)
}

func (a *App) SetSpinner(s string) { a.spin = s }

func (a *App) spinner() string {
	if a.spin != "" {
		return a.spin
	}
	return string(`|/-\`[int(time.Since(a.started)/(250*time.Millisecond))%4])
}

func (a *App) Render(w, h int) string {
	var lines []string
	switch a.screen {
	case screenSessions:
		lines = a.renderSessions(w, h)
	case screenPlan:
		lines = a.renderPlan(w, h)
	case screenScan:
		lines = a.renderScan(w, h)
	case screenView:
		lines = a.renderView(w, h)
	case screenSettings:
		lines = a.renderSettings(w, h)
	case screenMap:
		lines = a.renderMap(w, h)
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	lines = lines[:h]
	if a.input != nil && h >= 2 {
		lines[h-2] = " " + stHead.Render(fit(a.input.label+a.input.value+"▏", w-1))
		lines[h-1] = helpLine(helpInput, w)
	}
	return strings.Join(lines, "\n")
}

func bar(s string, w int) string { return stBar.Render(fit(" "+s, w)) }

func footer(lines []string, w, h int, status string, keys []kbind.Binding) []string {
	st := []string{status}
	if room := h - 2 - len(lines); strings.HasPrefix(status, "✗") && room > 1 {
		st = strings.Split(ansi.Wrap(status, max(1, w-2), ""), "\n")
		if n := min(3, room); len(st) > n {
			st = append(st[:n-1], strings.Join(st[n-1:], " "))
		}
	}
	for len(lines) < h-2-len(st) {
		lines = append(lines, "")
	}
	lines = append(lines, stDim.Render(fit(" "+strings.Repeat("─", max(0, w-2)), w)))
	for _, l := range st {
		l = fit(" "+l, w)
		switch {
		case strings.HasPrefix(status, "✗"):
			l = stBad.Render(l)
		case strings.HasPrefix(status, "✓"):
			l = stOK.Render(l)
		}
		lines = append(lines, l)
	}
	return append(lines, helpLine(keys, w))
}

func (a *App) renderSessions(w, h int) []string {
	head := fmt.Sprintf("gym · %d sessions", len(a.all))
	if a.filter != "" || a.filterOpen() {
		head += fmt.Sprintf(" · filter: %s (%d)", a.filter, len(a.rows))
	}
	if n := len(a.sel); n > 0 {
		head += fmt.Sprintf(" · %d selected", n)
	}
	lines := []string{bar(head, w)}

	colTitle := max(10, w-54)
	lines = append(lines, stDim.Render(fit(fmt.Sprintf("   %-10s  %-11s  %s  %8s  %-14s", "DATE", "TYPE", fit("TITLE", colTitle), "SIZE", "STATUS"), w)))
	visible := h - 7
	scroll(&a.cur, &a.top, visible)
	for i := a.top; i < len(a.rows) && i < a.top+visible; i++ {
		s := a.all[a.rows[i]]
		mark := "  "
		if a.sel[s.ID] {
			mark = "✓ "
		}
		size := sizeOf(s)
		status, stStatus := "", stDim
		if sc, ok := a.index[s.ID]; ok {
			if sc.Done {
				status, stStatus = "scanned", stOK
			} else {
				status, stStatus = fmt.Sprintf("%d/%d answered", sc.Answered, sc.Total), stAsk
			}
		}
		date := time.UnixMilli(int64(s.Updated)).Format("2006-01-02")
		k, title := kind(s.Agent), fit(oneLine(s.Title), colTitle)
		plain := fmt.Sprintf("%s%s  %s  %s  %8s  %-14s", mark, date, fit(k, 11), title, size, status)
		styled := fmt.Sprintf("%s%s  %s  %s  %s  %s", stOK.Render(mark), stDim.Render(date), kindBadge(k, 11), title, stDim.Render(fmt.Sprintf("%8s", size)), stStatus.Render(status))
		lines = append(lines, listRow(i == a.cur, plain, styled, w))
	}
	if len(a.rows) == 0 {
		lines = append(lines, stDim.Render(fit("   nothing here: press i to import a Claude app export", w)))
	}
	for len(lines) < h-4 {
		lines = append(lines, "")
	}
	preview := ""
	if s := a.current(); s != nil {
		preview = s.Preview
		if preview == "" {
			preview = s.Title
		}
		preview = "“" + oneLine(preview) + "”"
	}
	lines = append(lines, stDim.Render(fit(" "+preview, w)))
	msg := a.status
	if msg == "" && len(a.warns) > 0 {
		msg = "note: " + a.warns[0]
	}
	return footer(lines, w, h, msg, helpSessions)
}

func (a *App) renderPlan(w, h int) []string {
	p := a.plan
	lines := []string{bar("plan a scan of "+count(len(p.sessions), "session"), w), ""}
	for i, s := range p.sessions {
		if i == 6 {
			lines = append(lines, stDim.Render(fit(fmt.Sprintf("   … and %d more", len(p.sessions)-6), w)))
			break
		}
		lines = append(lines, fit("   "+kindBadge(kind(s.Agent), 11)+"  "+oneLine(s.Title), w))
	}
	lines = append(lines, "")
	if p.err != nil {
		lines = append(lines, stBad.Render(fit(" ✗ "+oneLine(p.err.Error()), w)))
		return footer(lines, w, h, a.status, helpPlanErr)
	}
	lines = append(lines, stHead.Render(fit(" who answers the prompts", w)))
	for i, o := range p.opts {
		mark := " ( ) "
		if i == p.choice {
			mark = " (•) "
		}
		lines = append(lines, listRow(i == p.choice, mark+o.Label(), mark+o.Label(), w))
	}
	focus := "none · f adds topics that you want labs on"
	if p.focus != "" {
		focus = p.focus
	}
	lines = append(lines, "", stHead.Render(fit(" focus (optional)", w)), fit("   "+focus, w))
	e := p.estimate()
	lines = append(lines, "", stHead.Render(fit(" estimate", w)))
	lines = append(lines, fit("   "+count(p.found, "session")+" to read · "+human(int64(p.bytes))+" of transcript", w))
	if p.opts[p.choice].Name == "manual" {
		lines = append(lines, fit(fmt.Sprintf("   %d pastes (%d extract + 1 merge), then 2 more per lab that you choose", e.Calls, e.Calls-e.Passes), w))
	} else {
		lines = append(lines, fit(fmt.Sprintf("   %d agent calls (%d extract + %d merge passes)", e.Calls, e.Calls-e.Passes, e.Passes), w))
	}
	lines = append(lines, fit(fmt.Sprintf("   %s tokens in · %s out · %s more per lab that you choose (± 25%%)", kTok(e.InTokens), kTok(e.OutTokens), kTok(e.PerGymTokens)), w))
	return footer(lines, w, h, a.status, helpPlan)
}

func (a *App) renderScan(w, h int) []string {
	var titles []string
	for _, s := range a.meta.Sources {
		titles = append(titles, s.Title)
	}
	lines := []string{bar(oneLine(strings.Join(titles, " · ")), w)}
	sub := fmt.Sprintf(" scan %s", a.meta.ID)
	if a.runner != nil {
		sub += " · " + a.runner.Label()
	} else {
		sub += " · by copy and paste"
	}
	lines = append(lines, stDim.Render(fit(sub, w)))
	visible := h - 6
	scroll(&a.scur, &a.stop, visible)
	spin, busy := a.spinner(), false
	for i := a.stop; i < len(a.srows) && i < a.stop+visible; i++ {
		r := a.srows[i]
		var name, what, state string
		st := stDim
		switch r.kind {
		case "step":
			name, what = r.step.Kind, r.step.Key+"  "+r.step.Label
			state = map[string]string{"answered": "✓ answered", "rejected": "✗ rejected", "ready": "· ready", "waiting": "  waiting"}[r.step.State]
			switch {
			case r.step.State == "answered":
				st = stOK
			case r.step.State == "rejected":
				st = stBad
			case a.running != "" && r.step.State == "ready":
				state, st = spin+" agent working", stBusy
			case a.copied[r.step.Prompt]:
				state, st = "⧗ copy the AI's reply, then ⏎", stAsk
			}
		case "map":
			name, what, state = "map", "what you worked on, and the labs to write", "⏎ opens it"
		case "write":
			stage, prompt, _ := gymq.Stage(r.item.ID)
			name, what = "write", "GYM.md draft for "+r.item.Title
			if stage == "polish" {
				name, what = "polish", "humanizer pass on "+r.item.Title
			}
			state = "· ready"
			switch {
			case r.item.Status == "done":
				name, state, what, st = "write", "✓ written", tilde(r.item.GymPath), stOK
			case a.running != "" && !busy:
				state, st, busy = spin+" agent writing", stBusy, true
			case a.running != "":
				state = "  next"
			case a.copied[prompt]:
				state, st = "⧗ copy the AI's reply, then ⏎", stAsk
			}
		}
		colWhat := max(10, w-44)
		body := fit(oneLine(what), colWhat)
		plain := fmt.Sprintf("%-8s  %s  %s", name, body, state)
		styled := fmt.Sprintf("%s  %s  %s", stHead.Render(fmt.Sprintf("%-8s", name)), body, st.Render(state))
		lines = append(lines, listRow(i == a.scur, plain, styled, w))
	}
	status, keys := a.status, helpScan
	if a.running != "" {
		status = fmt.Sprintf("%s %s · %s", spin, a.running, a.elapsed())
		if l := a.log.last(); l != "" {
			status += " · " + l
		}
		keys = helpRunning
	}
	return footer(lines, w, h, status, keys)
}

func (a *App) renderView(w, h int) []string {
	a.docHeight = h - 2
	body, heads := a.mdLines(w-1, a.docFocus)
	a.docHeads = heads
	if a.docTop > max(0, len(body)-a.docHeight) {
		a.docTop = max(0, len(body)-a.docHeight)
	}
	pos := ""
	if len(body) > a.docHeight {
		pos = fmt.Sprintf("  %d%%", 100*min(len(body), a.docTop+a.docHeight)/len(body))
	}
	lines := []string{bar(tilde(a.docName)+pos, w)}
	for i := a.docTop; i < len(body) && i < a.docTop+a.docHeight; i++ {
		lines = append(lines, fit(" "+body[i], w))
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	return append(lines, helpLine(helpView, w))
}

func (a *App) renderSettings(w, h int) []string {
	lines := []string{bar("settings · "+configPath(), w), ""}
	for i, e := range a.settings {
		val := e.Value
		if val == "" {
			val = map[string]string{"agent": "(detected)", "model": "(the agent's default)"}[e.Key]
		}
		plain := fmt.Sprintf("%-14s %-36s %-8s %s", e.Key, fit(val, 36), e.Source, e.Help)
		styled := fmt.Sprintf("%s %s %s %s", stHead.Render(fmt.Sprintf("%-14s", e.Key)), fit(val, 36), stDim.Render(fmt.Sprintf("%-8s", e.Source)), stDim.Render(e.Help))
		lines = append(lines, listRow(i == a.setCur, plain, styled, w))
	}
	return footer(lines, w, h, a.status, helpSettings)
}
