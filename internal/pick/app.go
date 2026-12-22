package pick

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/scan"
	"github.com/medunes/gym/internal/source"
	"github.com/medunes/gym/internal/tui"
)

type Env struct {
	Ctx     context.Context
	Cfg     agent.Config
	Clip    tui.Clipboard
	Exports []string
	MDStyle string

	Runner func(cfg agent.Config, name, model string) (agent.Runner, error)

	Runners func(cfg agent.Config) []RunnerOpt
}

type RunnerOpt struct {
	Name, Model string
}

func (o RunnerOpt) Label() string {
	switch o.Name {
	case "manual":
		return "manual · you copy and paste"
	case "cmd":
		return "cmd · your command"
	}
	m := o.Model
	if m == "" {
		m = "its default model"
	}
	return o.Name + " · " + m
}

func DefaultRunners(cfg agent.Config) []RunnerOpt {
	var out []RunnerOpt
	add := func(name, model string) {
		for _, o := range out {
			if o.Name == name {
				return
			}
		}
		out = append(out, RunnerOpt{name, model})
	}
	if cfg.Agent != "" && cfg.Agent != "manual" {
		switch {
		case cfg.Agent == "api" && cfg.APIBase != "":
			m := cfg.Model
			if m == "" {
				m = cfg.APIModel
			}
			add("api", m)
		case cfg.Agent == "cmd" || onPath(cfg.Agent) || len(cfg.Launcher) > 0:
			add(cfg.Agent, cfg.Model)
		}
	}
	for _, a := range []string{"opencode", "claude"} {
		if onPath(a) {
			add(a, "")
		}
	}
	if cfg.APIBase != "" && cfg.APIModel != "" {
		add("api", cfg.APIModel)
	}
	add("manual", "")
	if cfg.Agent == "manual" {
		out = append([]RunnerOpt{{"manual", ""}}, out[:len(out)-1]...)
	}
	return out
}

func onPath(b string) bool { _, err := exec.LookPath(b); return err == nil }

const (
	screenSessions = iota
	screenPlan
	screenScan
	screenView
	screenSettings
)

type row struct {
	kind string
	step scan.Step
	item *gymq.Item
}

type plan struct {
	sessions []source.Info
	found    int
	chunks   int
	bytes    int
	est      map[string]scan.Estimate
	opts     []RunnerOpt
	choice   int
	err      error
}

type input struct {
	label, value string
	done         func(string)
	live         func(string)
	cancel       func()
}

type jobResult struct {
	what string
	res  *scan.Result
	path string
	err  error
}

type App struct {
	env    Env
	screen int
	status string
	warns  []string
	quit   bool
	input  *input

	all      []source.Info
	rows     []int
	cur, top int
	sel      map[string]bool
	filter   string
	index    map[string]scan.SessionScan

	plan *plan

	dir        string
	meta       *scan.Meta
	srows      []row
	scur, stop int
	copied     map[string]bool
	runner     *RunnerOpt

	job     chan jobResult
	cancel  context.CancelFunc
	running string
	started time.Time
	log     *syncBuf

	doc       []mdBlock
	docName   string
	docTop    int
	docFocus  int
	docHeads  []int
	docHeight int
	mdCache   map[string][]string
	spin      string

	settings []agent.Entry
	setCur   int
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(s.b.String()), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func New(env Env) *App {
	if env.Runner == nil {
		env.Runner = func(cfg agent.Config, name, model string) (agent.Runner, error) {
			return agent.New(cfg, name, model, "")
		}
	}
	if env.Runners == nil {
		env.Runners = DefaultRunners
	}
	a := &App{env: env, sel: map[string]bool{}, copied: map[string]bool{}}
	a.loadSessions()
	return a
}

func (a *App) Quit() bool { return a.quit && a.running == "" }

func (a *App) Busy() bool { return a.running != "" }

func (a *App) loadSessions() {
	all, warns := source.AllSessions()
	seen := map[string]bool{}
	for _, s := range all {
		seen[s.ID] = true
	}
	for _, p := range a.env.Exports {
		l, err := source.ClaudeAIList(p)
		if err != nil {
			warns = append(warns, err.Error())
		}
		for _, s := range l {
			if !seen[s.ID] {
				seen[s.ID] = true
				all = append(all, s)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Updated > all[j].Updated })
	kept := all[:0]
	for _, s := range all {
		if !strings.Contains(s.Preview, "<<gym:") && !strings.Contains(s.Title, "<<gym:") {
			kept = append(kept, s)
		}
	}
	a.all, a.warns = kept, warns
	a.index = scan.Index()
	a.applyFilter()
}

func (a *App) applyFilter() {
	a.rows = a.rows[:0]
	words := strings.Fields(strings.ToLower(a.filter))
	for i, s := range a.all {
		hay := strings.ToLower(s.Title + " " + s.Preview + " " + kind(s.Agent) + " " + s.ID)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if ok {
			a.rows = append(a.rows, i)
		}
	}
	if a.cur >= len(a.rows) {
		a.cur = max(0, len(a.rows)-1)
	}
}

func kind(agentName string) string {
	if agentName == "claude" {
		return "claude-code"
	}
	return agentName
}

func (a *App) current() *source.Info {
	if a.cur < 0 || a.cur >= len(a.rows) {
		return nil
	}
	return &a.all[a.rows[a.cur]]
}

func (a *App) Key(k tui.Key) {
	if k.Name == "ctrl-c" {
		a.stopJob()
		a.quit = true
		return
	}
	if a.input != nil {
		a.keyInput(k)
		return
	}
	switch a.screen {
	case screenSessions:
		a.keySessions(k)
	case screenPlan:
		a.keyPlan(k)
	case screenScan:
		a.keyScan(k)
	case screenView:
		a.keyView(k)
	case screenSettings:
		a.keySettings(k)
	}
}

func (a *App) keyInput(k tui.Key) {
	in := a.input
	switch k.Name {
	case "esc":
		a.input = nil
		if in.cancel != nil {
			in.cancel()
		}
	case "enter":
		a.input = nil
		in.done(strings.TrimSpace(in.value))
	case "backspace":
		if r := []rune(in.value); len(r) > 0 {
			a.SetInput(string(r[:len(r)-1]))
		}
	case "rune":
		a.SetInput(in.value + string(k.R))
	default:
		if in.live != nil && a.screen == screenSessions {
			move(&a.cur, len(a.rows), k, 10)
		}
	}
}

func (a *App) Input() (label, value string, ok bool) {
	if a.input == nil {
		return "", "", false
	}
	return a.input.label, a.input.value, true
}

func (a *App) SetInput(v string) {
	if a.input == nil {
		return
	}
	a.input.value = v
	if a.input.live != nil {
		a.input.live(v)
	}
}

func (a *App) filterOpen() bool { return a.input != nil && a.input.live != nil }

func move(cur *int, n int, k tui.Key, page int) bool {
	switch {
	case k.Name == "up" || k.Name == "rune" && k.R == 'k':
		*cur--
	case k.Name == "down" || k.Name == "rune" && k.R == 'j':
		*cur++
	case k.Name == "pgup":
		*cur -= page
	case k.Name == "pgdn":
		*cur += page
	case k.Name == "home" || k.Name == "rune" && k.R == 'g':
		*cur = 0
	case k.Name == "end" || k.Name == "rune" && k.R == 'G':
		*cur = n - 1
	default:
		return false
	}
	if *cur >= n {
		*cur = n - 1
	}
	if *cur < 0 {
		*cur = 0
	}
	return true
}

func isRune(k tui.Key, r rune) bool { return k.Name == "rune" && k.R == r }

func (a *App) keySessions(k tui.Key) {
	if move(&a.cur, len(a.rows), k, 10) {
		return
	}
	s := a.current()
	switch {
	case isRune(k, '/'):
		a.input = &input{label: "filter: ", value: a.filter, done: func(string) {},
			live:   func(v string) { a.filter, a.cur = v, 0; a.applyFilter() },
			cancel: func() { a.filter = ""; a.applyFilter() }}
	case k.Name == "esc":
		if a.filter != "" {
			a.filter = ""
			a.applyFilter()
		} else if len(a.sel) > 0 {
			a.sel = map[string]bool{}
		}
	case isRune(k, 'q'):
		a.quit = true
	case isRune(k, ' ') && s != nil:
		if a.sel[s.ID] {
			delete(a.sel, s.ID)
		} else {
			a.sel[s.ID] = true
		}
		move(&a.cur, len(a.rows), tui.Key{Name: "down"}, 10)
	case isRune(k, 'r'):
		a.loadSessions()
		a.status = "reloaded"
	case isRune(k, 'i'):
		a.input = &input{label: "import a Claude app export (.zip, its folder or conversations.json): ", done: a.importExport}
	case isRune(k, 's'):
		a.openSettings()
	case isRune(k, 'n') && s != nil:
		a.openPlan([]source.Info{*s})
	case k.Name == "enter" && s != nil:
		if len(a.sel) > 0 {
			var pick []source.Info
			for _, x := range a.all {
				if a.sel[x.ID] {
					pick = append(pick, x)
				}
			}
			a.openPlan(pick)
			return
		}
		if sc, ok := a.index[s.ID]; ok {
			a.openScan(sc.Dir)
			return
		}
		a.openPlan([]source.Info{*s})
	}
}

func (a *App) importExport(path string) {
	if path == "" {
		return
	}
	dst, n, err := source.ImportExport(path)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.loadSessions()
	a.status = fmt.Sprintf("✓ imported %d chats into %s", n, dst)
}

func srcsOf(sessions []source.Info) []string {
	var out []string
	for _, s := range sessions {
		if s.Path != "" {
			out = append(out, s.Path)
		} else {
			out = append(out, s.ID)
		}
	}
	return out
}

func (a *App) openPlan(sessions []source.Info) {
	p := &plan{sessions: sessions, opts: a.env.Runners(a.env.Cfg), est: map[string]scan.Estimate{}}
	found, chunks, err := scan.Prepare(srcsOf(sessions), 0, a.env.Cfg, io.Discard)
	if err != nil {
		p.err = err
	} else {
		p.found, p.chunks = len(found), len(chunks)
		for _, c := range chunks {
			p.bytes += c.Bytes
		}
		p.est["1"] = scan.EstimateFor(chunks, 1)
		p.est["n"] = scan.EstimateFor(chunks, a.env.Cfg.Passes)
	}
	a.plan, a.screen = p, screenPlan
	a.status = ""
}

func (p *plan) estimate() scan.Estimate {
	if p.opts[p.choice].Name == "manual" {
		return p.est["1"]
	}
	return p.est["n"]
}

func (a *App) keyPlan(k tui.Key) {
	p := a.plan
	switch {
	case k.Name == "esc" || isRune(k, 'q'):
		a.screen = screenSessions
	case k.Name == "up" || k.Name == "left" || isRune(k, 'k'):
		p.choice = (p.choice + len(p.opts) - 1) % len(p.opts)
	case k.Name == "down" || k.Name == "right" || k.Name == "tab" || isRune(k, 'j'):
		p.choice = (p.choice + 1) % len(p.opts)
	case k.Name == "enter" && p.err == nil:
		a.startScan(p.opts[p.choice])
	}
}

func (a *App) startScan(opt RunnerOpt) {
	cfg := a.env.Cfg
	if opt.Name == "manual" {
		cfg.Passes = 1
	}
	var log bytes.Buffer
	dir, _, err := scan.Create(srcsOf(a.plan.sessions), 0, cfg, &log)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.sel = map[string]bool{}
	a.remember(opt)
	if opt.Name == "manual" {
		a.runner = nil
		a.openScan(dir)
		return
	}
	a.openScan(dir)
	a.runner = &opt
	a.runScan()
}

func (a *App) remember(opt RunnerOpt) {
	if opt.Name == "manual" || opt.Name == a.env.Cfg.Agent && opt.Model == a.env.Cfg.Model {
		return
	}
	if err := agent.Remember(opt.Name, opt.Model); err == nil {
		a.env.Cfg = agent.LoadConfig()
	}
}

func (a *App) manual() agent.Runner {
	r, _ := agent.New(a.env.Cfg, "manual", "", "")
	return r
}

func (a *App) openScan(dir string) {
	a.dir, a.screen, a.scur, a.stop = dir, screenScan, 0, 0
	a.copied = map[string]bool{}
	a.runner = nil
	if meta, err := scan.ReadMeta(dir); err == nil && !meta.Done {
		_, _, _ = scan.Run(a.env.Ctx, dir, a.manual(), a.env.Cfg, io.Discard)
	}
	a.refresh()
	a.next()
	a.status = "c copy prompt · v paste reply · a let an agent do the rest"
}

func (a *App) refresh() {
	steps, meta, err := scan.Steps(a.dir)
	if err != nil {
		a.status = "✗ " + err.Error()
		a.screen = screenSessions
		return
	}
	a.meta = meta
	a.srows = a.srows[:0]
	for _, s := range steps {
		a.srows = append(a.srows, row{kind: "step", step: s})
	}
	if q, err := gymq.Load(); err == nil {
		for _, it := range q.Items {
			if it.Scan != meta.ID {
				continue
			}
			a.srows = append(a.srows, row{kind: "decide", item: it})
			if it.Status == "authoring" || it.Status == "done" {
				a.srows = append(a.srows, row{kind: "write", item: it})
			}
		}
	}
	if a.scur >= len(a.srows) {
		a.scur = max(0, len(a.srows)-1)
	}
}

func (a *App) next() {
	for i, r := range a.srows {
		if r.kind == "step" && r.step.State != "answered" || r.kind == "decide" && r.item.Status == "pending" || r.kind == "write" && r.item.Status == "authoring" {
			a.scur = i
			return
		}
	}
}

func (a *App) startJob(what string, run func(ctx context.Context, w io.Writer) jobResult) {
	ctx, cancel := context.WithCancel(a.env.Ctx)
	a.cancel, a.running, a.started = cancel, what, time.Now()
	a.log = &syncBuf{}
	a.job = make(chan jobResult, 1)
	go func(ch chan jobResult, log *syncBuf) { ch <- run(ctx, log) }(a.job, a.log)
}

func (a *App) stopJob() {
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *App) runScan() {
	opt := *a.runner
	r, err := a.env.Runner(a.env.Cfg, opt.Name, opt.Model)
	if err != nil {
		a.status = "✗ " + err.Error()
		a.runner = nil
		return
	}
	dir, cfg := a.dir, a.env.Cfg
	a.startJob("running the scan with "+opt.Label(), func(ctx context.Context, w io.Writer) jobResult {
		res, _, err := scan.Run(ctx, dir, r, cfg, w)
		return jobResult{what: "scan", res: res, err: err}
	})
}

func (a *App) Tick() bool {
	if a.running == "" {
		return false
	}
	select {
	case j := <-a.job:
		a.running, a.cancel = "", nil
		a.finish(j)
	default:
		if a.screen == screenScan {
			a.refresh()
		}
	}
	return true
}

func (a *App) finish(j jobResult) {
	if a.screen == screenScan || a.screen == screenView {
		a.refresh()
	}
	name := "the agent"
	if a.runner != nil {
		name = a.runner.Name
	}
	switch {
	case errors.Is(j.err, context.Canceled):
		a.status = "stopped · the remaining prompts are ready for copy and paste (c/v), or a to resume"
		a.runner = nil
	case agent.IsAuth(j.err) || agent.IsQuota(j.err):
		what := "is not signed in"
		if agent.IsQuota(j.err) {
			what = "is out of quota"
		}
		a.status = fmt.Sprintf("✗ %s %s (%s) · finish by copy and paste (c/v), or fix it and press a", name, what, oneLine(j.err.Error()))
		a.runner = nil
	case j.err != nil:
		a.status = "✗ " + oneLine(j.err.Error()) + " · c/v to finish by hand, a to retry"
		a.runner = nil
	case j.what == "author":
		a.status = "✓ GYM.md written: " + tilde(j.path) + " · ⏎ opens it"
	case j.res != nil && len(j.res.Proposals) == 0:
		a.status = fmt.Sprintf("✓ done: %d episodes, %d skills, nothing worth a gym here", j.res.Episodes, j.res.Skills)
	case j.res != nil:
		a.status = fmt.Sprintf("✓ done: %d proposed · y or n on each", len(j.res.Proposals))
	}
	a.next()
}

func (a *App) keyScan(k tui.Key) {
	if a.running != "" {
		if k.Name == "esc" {
			a.stopJob()
			a.status = "stopping…"
		} else if move(&a.scur, len(a.srows), k, 10) {
		} else {
			a.status = a.running + " · esc stops it"
		}
		return
	}
	if move(&a.scur, len(a.srows), k, 10) {
		return
	}
	if k.Name == "esc" || k.Name == "left" || k.Name == "backspace" || isRune(k, 'h') {
		a.screen = screenSessions
		a.index = scan.Index()
		a.status = ""
		return
	}
	if isRune(k, 'q') {
		a.quit = true
		return
	}
	if isRune(k, 'a') {
		a.autopilot()
		return
	}
	if a.scur >= len(a.srows) {
		return
	}
	r := a.srows[a.scur]
	switch r.kind {
	case "step":
		switch {
		case k.Name == "enter":
			a.enterStep(r.step.Prompt, func() { a.copyPrompt(r.step.Key, r.step.Prompt, r.step.State) }, func() { a.pasteStep(r.step) })
		case isRune(k, 'c'):
			a.copyPrompt(r.step.Key, r.step.Prompt, r.step.State)
		case isRune(k, 'v'):
			a.pasteStep(r.step)
		}
	case "decide":
		switch {
		case isRune(k, 'y'):
			a.decide(r.item, true)
		case isRune(k, 'n'):
			a.decide(r.item, false)
		case k.Name == "enter" && r.item.Status == "done":
			a.open(r.item.GymPath)
		}
	case "write":
		switch {
		case r.item.Status == "done" && (k.Name == "enter" || isRune(k, 'o')):
			a.open(r.item.GymPath)
		case r.item.Status == "done" && isRune(k, 'r'):
			a.rewrite(r.item)
		case r.item.Status == "done":
			a.status = "already written: ⏎ opens it, r writes it again with the current prompt"
		case k.Name == "enter":
			name, p, _ := gymq.Stage(r.item.ID)
			a.enterStep(p, func() { a.copyPrompt(stageLabel(name), p, "ready") }, func() { a.pasteAuthor(r.item) })
		case isRune(k, 'c'):
			name, p, _ := gymq.Stage(r.item.ID)
			a.copyPrompt(stageLabel(name), p, "ready")
		case isRune(k, 'v'):
			a.pasteAuthor(r.item)
		}
	}
}

func (a *App) autopilot() {
	for _, o := range a.env.Runners(a.env.Cfg) {
		if o.Name == "manual" {
			continue
		}
		o := o
		a.runner = &o
		for _, r := range a.srows {
			if r.kind == "write" && r.item.Status == "authoring" {
				a.writeGym(r.item)
				return
			}
		}
		a.runScan()
		return
	}
	a.status = "no agent installed: answer by copy and paste (c/v), or set one up in settings (s on the list)"
}

func (a *App) copyPrompt(name, path, state string) {
	if path == "" || state == "waiting" {
		a.status = "not ready yet: answer the steps above first"
		return
	}
	if state == "answered" {
		a.status = name + " is already answered"
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	if err := a.env.Clip.Copy(string(b)); err != nil {
		a.status = fmt.Sprintf("✗ %v · the prompt is in %s", err, path)
		return
	}
	a.copied[path] = true
	a.status = fmt.Sprintf("copied %s (%d KB) · paste it into your AI, copy its whole reply, then press ⏎", name, len(b)/1024+1)
}

func (a *App) enterStep(prompt string, copyIt, paste func()) {
	if !a.copied[prompt] {
		copyIt()
		return
	}
	if text, err := a.env.Clip.Paste(); err == nil && strings.TrimSpace(text) != "" && !strings.Contains(text, "<<gym:") {
		paste()
		return
	}
	a.status = "paste the prompt into your AI chat, copy its whole reply, then press ⏎ (c copies the prompt again)"
}

func (a *App) clipReply() (string, error) {
	text, err := a.env.Clip.Paste()
	if err != nil {
		return "", err
	}
	switch {
	case strings.TrimSpace(text) == "":
		return "", errors.New("the clipboard is empty: copy the AI's reply first")
	case strings.Contains(text, "<<gym:"):
		return "", errors.New("the clipboard still holds gym's prompt: copy the AI's reply, then press ⏎")
	}
	return text, nil
}

func (a *App) pasteStep(s scan.Step) {
	if s.State == "answered" {
		a.status = s.Key + " is already answered"
		return
	}
	if s.State == "waiting" {
		a.status = "not ready yet: answer the steps above first"
		return
	}
	text, err := a.clipReply()
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	if err := os.WriteFile(scan.InboxPath(a.dir, s.Key), []byte(text), 0o600); err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	res, pend, err := scan.Run(a.env.Ctx, a.dir, a.manual(), a.env.Cfg, io.Discard)
	a.refresh()
	for _, r := range a.srows {
		if r.kind == "step" && r.step.Key == s.Key && r.step.State == "rejected" {
			a.status = "✗ " + s.Key + " rejected: " + oneLine(r.step.Error) + " · fix it in the chat, copy, v again"
			return
		}
	}
	switch {
	case err != nil:
		a.status = "✗ " + err.Error()
	case res != nil && len(res.Proposals) == 0:
		a.status = fmt.Sprintf("✓ done: %d episodes, %d skills, nothing worth a gym here", res.Episodes, res.Skills)
	case res != nil:
		a.status = fmt.Sprintf("✓ done: %d proposed · y or n on each", len(res.Proposals))
		a.next()
	case len(pend) > 0:
		a.status = fmt.Sprintf("✓ %s accepted · next: %s (c to copy)", s.Key, pend[0].Key)
		a.next()
	default:
		a.status = "✓ " + s.Key + " accepted"
	}
}

func (a *App) load(id string) (*gymq.Queue, *gymq.Item, *profile.Profile, error) {
	q, err := gymq.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	it, err := q.Find(id)
	if err != nil {
		return nil, nil, nil, err
	}
	prof, err := profile.Load(paths.Profile())
	return q, it, prof, err
}

func (a *App) decide(it *gymq.Item, yes bool) {
	if it.Status != "pending" {
		a.status = "already decided"
		return
	}
	q, qi, prof, err := a.load(it.ID)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	if !yes {
		qi.Status = "rejected"
		prof.Reject(qi.Key)
		if err := prof.Save(); err == nil {
			err = q.Save()
		}
		a.refresh()
		a.status = "noted: no gym for " + qi.Title
		a.next()
		return
	}
	if a.runner != nil {
		qi.Status = "authoring"
		_ = q.Save()
		a.refresh()
		a.writeGym(qi)
		return
	}
	_, err = gymq.AcceptTo(a.env.Ctx, q, qi, a.manual(), prof, io.Discard)
	a.refresh()
	if err != nil && !errors.Is(err, gymq.ErrPending) {
		a.status = "✗ " + err.Error()
		return
	}
	a.next()
	a.status = "GYM.md draft prompt ready · ⏎ copies it, ⏎ again with the AI's reply · a lets an agent write it"
}

func (a *App) rewrite(it *gymq.Item) {
	q, qi, prof, err := a.load(it.ID)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	gymq.Reset(qi.ID)
	for _, st := range []string{"author.md", "polish.md"} {
		delete(a.copied, filepath.Join(gymq.WorkDir(qi.ID), "outbox", st))
	}
	if s := prof.Skills[qi.Key]; s != nil && s.Accepted > 0 {
		s.Accepted--
		_ = prof.Save()
	}
	qi.Status = "authoring"
	if err := q.Save(); err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.refresh()
	if a.runner != nil {
		a.writeGym(qi)
		return
	}
	_, err = gymq.AcceptTo(a.env.Ctx, q, qi, a.manual(), prof, io.Discard)
	a.refresh()
	if err != nil && !errors.Is(err, gymq.ErrPending) {
		a.status = "✗ " + err.Error()
		return
	}
	a.status = "GYM.md draft prompt rebuilt · ⏎ copies it, ⏎ again with the AI's reply"
}

func (a *App) writeGym(it *gymq.Item) {
	opt := *a.runner
	r, err := a.env.Runner(a.env.Cfg, opt.Name, opt.Model)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	id := it.ID
	a.startJob("writing GYM.md with "+opt.Label(), func(ctx context.Context, w io.Writer) jobResult {
		q, qi, prof, err := a.load(id)
		if err != nil {
			return jobResult{what: "author", err: err}
		}
		path, err := gymq.AcceptTo(ctx, q, qi, r, prof, w)
		return jobResult{what: "author", path: path, err: err}
	})
}

func (a *App) pasteAuthor(it *gymq.Item) {
	if it.Status == "done" {
		a.status = "already written: ⏎ opens it"
		return
	}
	text, err := a.clipReply()
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	before, _, in := gymq.Stage(it.ID)
	_ = os.Remove(strings.TrimSuffix(in, ".md") + ".error.txt")
	if err := os.WriteFile(in, []byte(text), 0o600); err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	q, qi, prof, err := a.load(it.ID)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	path, err := gymq.AcceptTo(a.env.Ctx, q, qi, a.manual(), prof, io.Discard)
	a.refresh()
	after, _, _ := gymq.Stage(it.ID)
	switch {
	case errors.Is(err, gymq.ErrPending) && before == "draft" && after == "polish":
		a.status = "✓ draft accepted · ⏎ copies the humanizer pass, ⏎ again with the AI's reply"
	case errors.Is(err, gymq.ErrPending):
		a.status = "✗ rejected: " + oneLine(gymq.StageError(it.ID)) + " · ask the AI to fix it, copy the reply, ⏎"
	case err != nil:
		a.status = "✗ " + err.Error()
	default:
		a.status = "✓ GYM.md written: " + tilde(path) + " · ⏎ opens it"
	}
}

func stageLabel(stage string) string {
	if stage == "polish" {
		return "humanizer prompt"
	}
	return "GYM.md draft prompt"
}

func (a *App) open(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.doc, a.docName, a.docTop, a.docFocus, a.screen = parseMD(gymq.Normalize(string(b))), path, 0, 0, screenView
	a.mdCache = nil
}

func (a *App) folds() int {
	n := 0
	for _, b := range a.doc {
		if b.fold {
			n++
		}
	}
	return n
}

func (a *App) keyView(k tui.Key) {
	switch {
	case k.Name == "esc" || k.Name == "left" || isRune(k, 'q') || isRune(k, 'h'):
		a.screen = screenScan
	case k.Name == "tab" || isRune(k, 'n'):
		if n := a.folds(); n > 0 {
			a.docFocus = (a.docFocus + 1) % n
			a.showFocus()
		}
	case k.Name == "backtab" || isRune(k, 'p'):
		if n := a.folds(); n > 0 {
			a.docFocus = (a.docFocus + n - 1) % n
			a.showFocus()
		}
	case k.Name == "enter" || isRune(k, ' '):
		i := 0
		for j := range a.doc {
			if a.doc[j].fold {
				if i == a.docFocus {
					a.doc[j].open = !a.doc[j].open
					break
				}
				i++
			}
		}
	default:
		move(&a.docTop, 1<<30, k, max(1, a.docHeight-2))
	}
}

func (a *App) showFocus() {
	if a.docFocus < len(a.docHeads) {
		h := a.docHeads[a.docFocus]
		if h < a.docTop || h >= a.docTop+a.docHeight {
			a.docTop = max(0, h-2)
		}
	}
}

func (a *App) openSettings() {
	e, err := agent.ConfigEntries()
	if err != nil {
		a.status = "✗ " + err.Error()
		return
	}
	a.settings, a.screen = e, screenSettings
	a.status = "⏎ edits a value (\"default\" resets it) · esc back"
}

func (a *App) keySettings(k tui.Key) {
	if move(&a.setCur, len(a.settings), k, 10) {
		return
	}
	switch {
	case k.Name == "esc" || isRune(k, 'q'):
		a.screen = screenSessions
		a.status = ""
	case k.Name == "enter":
		e := a.settings[a.setCur]
		a.input = &input{label: e.Key + ": ", value: e.Value, done: func(v string) {
			if v == "" {
				v = "default"
			}
			if _, err := agent.SetConfig(e.Key, v); err != nil {
				a.status = "✗ " + err.Error()
				return
			}
			a.env.Cfg = agent.LoadConfig()
			a.openSettings()
			a.status = "✓ saved " + e.Key
		}}
	}
}
