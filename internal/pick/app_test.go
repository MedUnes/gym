package pick

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/prompts"
	"github.com/medunes/gym/internal/tui"
)

const export = "../../testdata/claudeai/conversations.json"

var sampleMD = func() string {
	b, err := os.ReadFile("../../testdata/gym-sample.md")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

const gymMD = `# Notice periods in tenancy law
Domain: law  ·  Rep A: 30 min  ·  Needs: pen and paper

## Whole task · v1 of 3 · time box: 30 min
Situation: s
Task: t
Constraints: no AI
Done when: x
Question: y
Later versions: v2 · v3

## Compare
c

## Reps
A today · B +2d · C +1w · D +1m · E +3m

<details><summary>Variant B · guided</summary>
the guided variant body
</details>
<details><summary>Variant C · standard</summary>c</details>
<details>
<summary>Answers</summary>
the secret answer
</details>`

var (
	rangeRe = regexp.MustCompile(`messages #(\d+)–#(\d+)`)
	epRe    = regexp.MustCompile(`(?m)^(c\d{3}-e\d+) \|`)
)

func fakeAI(prompt string) string {
	switch prompts.Kind(prompt) {
	case "chapter":
		first := rangeRe.FindStringSubmatch(prompt)[1]
		return fmt.Sprintf("Sure:\n```json\n{\"episodes\":[{\"concept\":\"how statutory notice periods override contract terms\",\"summary\":\"the agent explained it\",\"kind\":\"mechanism\",\"durability\":\"high\",\"blast_radius\":\"high\",\"delegation\":\"passive\",\"features\":{\"introduced_by\":\"agent\",\"decided_by\":\"agent\",\"failure_response\":\"delegated\",\"questions\":\"none\",\"corrections\":\"none\",\"verified_output\":false,\"engagement\":\"flat\"},\"absorbed_failures\":2,\"stuck\":false,\"refs\":[%s],\"quotes\":[]}]}\n```", first)
	case "merge":
		var ids []string
		for _, m := range epRe.FindAllStringSubmatch(prompt, -1) {
			ids = append(ids, m[1])
		}
		b, _ := json.Marshal(ids)
		return `{"skills":[{"key":"tenancy-notice-periods","title":"Notice periods in tenancy law","sentence":"Work out the valid notice period from the law, not the contract.","domain":"law","shape":"whole","stuck_points":[],"episodes":` + string(b) + `}],"areas":[{"key":"tenancy","title":"Tenancy law","sentence":"Handle a notice.","domain":"law","skills":["tenancy-notice-periods"]}],"dropped":[]}`
	case "author":
		return "```markdown\n" + sampleMD + "\n```"
	case "polish":
		return sampleMD
	}
	return "{}"
}

type fakeRunner struct {
	err   error
	calls *atomic.Int32
}

func (fakeRunner) Name() string { return "fake" }
func (f fakeRunner) Run(ctx context.Context, p string) (string, error) {
	if f.calls != nil {
		f.calls.Add(1)
	}
	if f.err != nil {
		return "", f.err
	}
	return fakeAI(p), nil
}

func newApp(t *testing.T, opts []RunnerOpt, runErr error) (*App, string, *atomic.Int32) {
	t.Helper()
	t.Setenv("GYM_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("GYM_OPENCODE_DB", filepath.Join(t.TempDir(), "none.db"))
	clip := filepath.Join(t.TempDir(), "clipboard")
	t.Setenv("GYM_CLIPBOARD_FILE", clip)
	var calls atomic.Int32
	a := New(Env{
		Ctx: context.Background(), Cfg: agent.LoadConfig(), Clip: tui.DetectClipboard(), Exports: []string{export},
		Runners: func(agent.Config) []RunnerOpt { return opts },
		Runner: func(_ agent.Config, name, _ string) (agent.Runner, error) {
			return fakeRunner{err: runErr, calls: &calls}, nil
		},
	})
	return a, clip, &calls
}

func keys(a *App, s string) {
	for _, r := range s {
		a.Key(tui.Key{Name: "rune", R: r})
	}
}

func key(a *App, name string) { a.Key(tui.Key{Name: name}) }

func wait(t *testing.T, a *App) {
	t.Helper()
	for i := 0; a.Busy(); i++ {
		if i > 400 {
			t.Fatal("background job never finished")
		}
		time.Sleep(10 * time.Millisecond)
		a.Tick()
	}
}

func openLease(t *testing.T, a *App) {
	t.Helper()
	keys(a, "/lease")
	key(a, "enter")
	key(a, "enter")
	if a.screen != screenPlan || a.plan.err != nil {
		t.Fatalf("plan: screen %d %v", a.screen, a.plan)
	}
}

func clipboard(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManualWalkthrough(t *testing.T) {
	a, clip, _ := newApp(t, []RunnerOpt{{Name: "manual"}}, nil)
	if len(a.all) != 4 {
		t.Fatalf("sessions %d", len(a.all))
	}
	if s := a.Render(110, 30); !strings.Contains(s, "claude.ai") || !strings.Contains(s, "6 msg") {
		t.Fatalf("list:\n%s", s)
	}
	openLease(t, a)
	if s := a.Render(110, 30); !strings.Contains(s, "pastes (1 extract + 1 merge)") || !strings.Contains(s, "tokens in") {
		t.Fatalf("plan estimate:\n%s", s)
	}
	key(a, "enter")
	if a.screen != screenScan || a.meta.Samples != 1 || a.runner != nil {
		t.Fatalf("scan not opened by hand: %q", a.status)
	}
	keys(a, "c")
	prompt := clipboard(t, clip)
	keys(a, "v")
	if !strings.Contains(a.status, "still holds gym's prompt") {
		t.Fatalf("pasting the prompt back must be caught: %q", a.status)
	}
	os.WriteFile(clip, []byte("not json"), 0o600)
	keys(a, "v")
	if !strings.HasPrefix(a.status, "✗ ch-000 rejected") {
		t.Fatalf("bad reply: %q", a.status)
	}
	os.WriteFile(clip, []byte(fakeAI(prompt)), 0o600)
	keys(a, "v")
	if !strings.Contains(a.status, "ch-000 accepted") {
		t.Fatalf("good reply: %q", a.status)
	}
	keys(a, "c")
	os.WriteFile(clip, []byte(fakeAI(clipboard(t, clip))), 0o600)
	keys(a, "v")
	if a.screen != screenMap || !strings.Contains(a.status, "1 lab ticked") {
		t.Fatalf("after merge: screen %d %q", a.screen, a.status)
	}
	if s := a.Render(110, 30); !strings.Contains(s, "[x] ● Notice periods in tenancy law") || !strings.Contains(s, "main area") || !strings.Contains(s, "high") {
		t.Fatalf("map:\n%s", s)
	}
	keys(a, " ")
	key(a, "enter")
	if a.screen != screenMap || !strings.Contains(a.status, "nothing is ticked") {
		t.Fatalf("no choice, no lab: %q", a.status)
	}
	keys(a, " ")
	key(a, "enter")
	if a.screen != screenScan || !strings.Contains(a.status, "draft prompts ready") {
		t.Fatalf("chosen: screen %d %q", a.screen, a.status)
	}
	key(a, "enter")
	key(a, "enter")
	if !strings.Contains(a.status, "copy its whole reply, then press ⏎") {
		t.Fatalf("enter before the reply: %q", a.status)
	}
	os.WriteFile(clip, []byte("# just a title"), 0o600)
	key(a, "enter")
	if !strings.HasPrefix(a.status, "✗ rejected") {
		t.Fatalf("bad GYM.md: %q", a.status)
	}
	os.WriteFile(clip, []byte(fakeAI("<<gym:author")), 0o600)
	keys(a, "v")
	if !strings.Contains(a.status, "draft accepted") || !strings.Contains(a.Render(110, 30), "humanizer pass on") {
		t.Fatalf("good draft: %q", a.status)
	}
	key(a, "enter")
	if p := clipboard(t, clip); !strings.HasPrefix(p, "<<gym:polish") || !strings.Contains(p, "# Humanizer") || !strings.Contains(p, "Compute JA4") {
		t.Fatal("⏎ copies the humanizer pass with the skill and the draft")
	}
	os.WriteFile(clip, []byte("# Title\nIt's not just a lab — it's a journey."), 0o600)
	key(a, "enter")
	if !strings.HasPrefix(a.status, "✗ rejected") || !strings.Contains(a.status, "em dash") {
		t.Fatalf("the final text is linted: %q", a.status)
	}
	os.WriteFile(clip, []byte(fakeAI("<<gym:polish")), 0o600)
	key(a, "enter")
	if !strings.Contains(a.status, "GYM.md written") {
		t.Fatalf("good final: %q", a.status)
	}

	keys(a, "r")
	if !strings.Contains(a.status, "prompt rebuilt") {
		t.Fatalf("rewrite: %q", a.status)
	}
	key(a, "enter")
	if !strings.Contains(clipboard(t, clip), "<<gym:author v4>>") {
		t.Fatal("⏎ copies the rebuilt draft prompt")
	}
	os.WriteFile(clip, []byte(fakeAI("<<gym:author")), 0o600)
	key(a, "enter")
	key(a, "enter")
	os.WriteFile(clip, []byte(fakeAI("<<gym:polish")), 0o600)
	key(a, "enter")
	if !strings.Contains(a.status, "GYM.md written") {
		t.Fatalf("rewritten GYM.md: %q", a.status)
	}
	key(a, "enter")
	view := a.Render(100, 40)
	if a.screen != screenView || !strings.Contains(view, "Compute JA4") || strings.Contains(view, "f91f431d341e") {
		t.Fatalf("viewer must render with answers folded:\n%s", view)
	}
	for range 5 {
		key(a, "tab")
	}
	key(a, "enter")
	if !strings.Contains(a.Render(100, 200), "f91f431d341e") {
		t.Fatal("⏎ opens the focused part")
	}
	key(a, "esc")
	key(a, "esc")
	if a.screen != screenSessions || !strings.Contains(a.Render(110, 30), "scanned") {
		t.Fatal("back on the list, the chat shows as scanned")
	}
}

func TestHeadlessRun(t *testing.T) {
	a, _, calls := newApp(t, []RunnerOpt{{Name: "opencode", Model: "opencode/x"}, {Name: "manual"}}, nil)
	openLease(t, a)
	if s := a.Render(110, 30); !strings.Contains(s, "agent calls (1 extract + 3 merge passes)") {
		t.Fatalf("plan for an agent:\n%s", s)
	}
	key(a, "enter")
	if !a.Busy() || a.runner == nil {
		t.Fatalf("headless run not started: %q", a.status)
	}
	if s := a.Render(110, 30); !strings.Contains(s, "esc stops the agent") {
		t.Fatalf("running screen:\n%s", s)
	}
	wait(t, a)
	if a.screen != screenMap || len(a.ticks) != 1 || calls.Load() != 4 {
		t.Fatalf("after run: %q, %d calls", a.status, calls.Load())
	}
	keys(a, "f")
	keys(a, "deposits")
	key(a, "enter")
	if !a.Busy() {
		t.Fatalf("a new focus runs the grouping again: %q", a.status)
	}
	wait(t, a)
	if a.screen != screenMap || a.mp.Focus != "deposits" || calls.Load() != 7 {
		t.Fatalf("focus costs the three merge passes only: %d calls, %+v", calls.Load(), a.mp)
	}
	key(a, "enter")
	wait(t, a)
	if !strings.Contains(a.status, "GYM.md written") {
		t.Fatalf("headless GYM.md: %q", a.status)
	}
	if c := agent.LoadConfig(); c.Agent != "opencode" || c.Model != "opencode/x" {
		t.Fatalf("the choice is remembered: %+v", c)
	}
}

func TestHeadlessFallsBackToManual(t *testing.T) {
	a, clip, _ := newApp(t, []RunnerOpt{{Name: "opencode"}}, errors.New("opencode [429 provider.free-limit]: Free usage limit reached"))
	openLease(t, a)
	key(a, "enter")
	wait(t, a)
	if !strings.Contains(a.status, "out of quota") || a.runner != nil {
		t.Fatalf("quota: %q", a.status)
	}
	keys(a, "c")
	if !strings.Contains(clipboard(t, clip), "<<gym:chapter") {
		t.Fatal("the refused step's prompt is ready to copy")
	}
}

func TestErrorLines(t *testing.T) {
	a, _, _ := newApp(t, []RunnerOpt{{Name: "opencode"}}, &agent.SetupError{Msg: "wrapper does not pass `run` to opencode"})
	openLease(t, a)
	key(a, "enter")
	wait(t, a)
	want := "✗ wrapper does not pass `run` to opencode · see `gym doctor` · a to retry"
	if a.status != want || !strings.Contains(a.Render(80, 24), want) {
		t.Fatalf("%q\n%s", a.status, a.Render(80, 24))
	}
	a.status = "✗ " + strings.Repeat("one word after the other ", 8) + "END"
	for _, h := range []int{8, 10, 24} {
		lines := strings.Split(a.Render(80, h), "\n")
		if len(lines) > h || h == 24 && !strings.Contains(strings.Join(lines, "\n"), "END") {
			t.Fatalf("%d rows: %d lines\n%s", h, len(lines), strings.Join(lines, "\n"))
		}
	}
}

func TestImportSettingsAndKeys(t *testing.T) {
	a, _, _ := newApp(t, []RunnerOpt{{Name: "manual"}}, nil)
	a.env.Exports = nil
	a.loadSessions()
	if len(a.all) != 0 || !strings.Contains(a.Render(100, 20), "press i to import") {
		t.Fatal("empty list hint")
	}
	keys(a, "i")
	keys(a, export)
	key(a, "enter")
	if len(a.all) != 4 || !strings.Contains(a.status, "imported 5 chats") {
		t.Fatalf("import: %d %q", len(a.all), a.status)
	}
	keys(a, "s")
	for a.settings[a.setCur].Key != "since" {
		key(a, "down")
	}
	key(a, "enter")
	for range "14d" {
		key(a, "backspace")
	}
	keys(a, "soon")
	key(a, "enter")
	if !strings.Contains(a.status, "not a window") {
		t.Fatalf("validation: %q", a.status)
	}
	key(a, "enter")
	for range "14d" {
		key(a, "backspace")
	}
	keys(a, "30d")
	key(a, "enter")
	if agent.LoadConfig().Since != "30d" {
		t.Fatalf("setting not saved: %q", a.status)
	}
	key(a, "esc")
	keys(a, "  ")
	if len(a.sel) != 2 {
		t.Fatal("space selects")
	}
	for _, w := range []int{40, 80, 200} {
		for _, s := range []int{screenSessions, screenSettings} {
			a.screen = s
			for _, line := range strings.Split(a.Render(w, 14), "\n") {
				plain := regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]").ReplaceAllString(line, "")
				if n := ansi.StringWidth(plain); n > w {
					t.Fatalf("screen %d width %d: line of %d: %q", s, w, n, plain)
				}
			}
		}
	}
	a.screen = screenSessions
	keys(a, "q")
	if !a.Quit() {
		t.Fatal("q quits")
	}
}

func TestParseMD(t *testing.T) {
	b := parseMD(gymMD)
	var folds []string
	for _, x := range b {
		if x.fold {
			folds = append(folds, x.summary+"="+strings.Join(x.body, "|"))
		}
	}
	want := []string{"Variant B · guided=the guided variant body", "Variant C · standard=c", "Answers=the secret answer"}
	if strings.Join(folds, " / ") != strings.Join(want, " / ") {
		t.Fatalf("folds: %q", folds)
	}
	lines, heads := mdLines(b, 30, 0, nil)
	if len(heads) != 3 || !strings.Contains(lines[heads[0]], "▸ Variant B") {
		t.Fatalf("heads %v", heads)
	}
	if l := renderMarkdown("Domain: x\nNeeds: y\n\n```\na\nb\n```", 40, "notty"); strings.Contains(strings.Join(l, "/"), "Domain: x Needs") {
		t.Fatalf("one field per line: %q", l)
	}
	for _, l := range wrap("a "+strings.Repeat("word ", 30), 20) {
		if len([]rune(l)) > 20 {
			t.Fatalf("wrap: %q", l)
		}
	}
}
