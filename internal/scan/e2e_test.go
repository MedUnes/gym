package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/prompts"
)

func TestMain(m *testing.M) {
	if a := os.Getenv("GYM_FAKE_AGENT"); a == "auth" || a == "quota" {
		f, _ := os.OpenFile(os.Getenv("GYM_FAKE_COUNT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		f.WriteString("x")
		f.Close()
		if a == "auth" {
			fmt.Fprintln(os.Stderr, "API Error: Failed to authenticate: OAuth session expired and could not be refreshed")
		} else {
			fmt.Fprintln(os.Stderr, "opencode [429 provider.free-limit]: Free usage limit reached. Connect a provider or subscribe to keep going, or switch models.")
		}
		os.Exit(1)
	}
	if os.Getenv("GYM_FAKE_AGENT") == "1" {
		in, _ := io.ReadAll(os.Stdin)
		fmt.Print(fakeAnswer(string(in)))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

var rangeRe = regexp.MustCompile(`messages #(\d+)–#(\d+)`)

func fakeAnswer(p string) string {
	switch prompts.Kind(p) {
	case "chapter":
		chunk := p[strings.Index(p, "## Transcript chunk"):]
		m := rangeRe.FindStringSubmatch(chunk)
		first := m[1]
		var eps []string
		ep := func(concept, deleg string, absorbed int, quote string) {
			eps = append(eps, fmt.Sprintf(`{"concept":%q,"summary":"agent handled it","kind":"mechanism","durability":"high","blast_radius":"high","delegation":%q,
"features":{"introduced_by":"agent","decided_by":"agent","failure_response":"delegated","questions":"none","corrections":"none","verified_output":false,"engagement":"flat"},
"absorbed_failures":%d,"stuck":false,"refs":[%s],"quotes":[{"ref":%s,"text":%q}]}`, concept, deleg, absorbed, first, first, quote))
		}
		if strings.Contains(chunk, "parquet") || strings.Contains(chunk, "timestamps") {
			ep("how naive timestamps are interpreted when data is serialised", "passive", 1, "ok continue")
		}
		if strings.Contains(chunk, "budget") || strings.Contains(chunk, "travel") {
			ep("which costs a funder allows as direct vs indirect", "passive", 2, "the funder rejected it")
		}
		if strings.Contains(chunk, "boilerplate") {
			ep("project boilerplate", "deliberate", 0, "just do it")
		}
		return "Here you go:\n```json\n{\"episodes\":[" + strings.Join(eps, ",") + "]}\n```"
	case "merge":
		groups := map[string][]string{}
		for _, line := range strings.Split(p[strings.Index(p, "## EPISODES"):], "\n") {
			f := strings.Split(line, " | ")
			if len(f) < 5 {
				continue
			}
			key := "time-zones-in-data"
			if strings.Contains(f[4], "funder") {
				key = "allowable-grant-costs"
			}
			groups[key] = append(groups[key], f[0])
		}
		var skills, areas []string
		for k, ids := range groups {
			areas = append(areas, fmt.Sprintf(`{"key":"%s-area","title":%q,"sentence":"Decide correctly without help.","domain":"misc","skills":[%q]}`, k, "Area of "+k, k))
			b, _ := json.Marshal(ids)
			skills = append(skills, fmt.Sprintf(`{"key":%q,"title":%q,"sentence":"Decide correctly without help.","domain":"misc","shape":"whole","stuck_points":[],"episodes":%s}`, k, strings.ReplaceAll(k, "-", " "), b))
		}
		return `{"skills":[` + strings.Join(skills, ",") + `],"areas":[` + strings.Join(areas, ",") + `],"dropped":[]}`
	case "author":
		return "```markdown\n" + validGym + "\n```"
	case "polish":
		return validGym
	}
	return "{}"
}

var validGym = func() string {
	b, err := os.ReadFile("../../testdata/gym-sample.md")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

func setup(t *testing.T) (agent.Config, agent.Runner) {
	t.Helper()
	t.Setenv("GYM_HOME", t.TempDir())
	exe, _ := os.Executable()
	t.Setenv("GYM_FAKE_AGENT", "1")
	cfg := agent.LoadConfig()
	cfg.Command = []string{exe}
	cfg.Passes = 3
	r, err := agent.New(cfg, "cmd", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return cfg, r
}

func srcs() []string {
	return []string{filepath.Join("..", "..", "testdata", "claude-mini.jsonl"), filepath.Join("..", "..", "testdata", "opencode-export.json")}
}

func TestHeadlessEndToEnd(t *testing.T) {
	cfg, r := setup(t)
	var out bytes.Buffer
	dir, meta, err := Create(srcs(), 24*time.Hour, cfg, &out)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Sources) != 2 || len(meta.Chunks) != 4 {
		t.Fatalf("sources=%d chunks=%d", len(meta.Sources), len(meta.Chunks))
	}
	res, pend, err := Run(context.Background(), dir, r, cfg, &out)
	if err != nil || len(pend) > 0 {
		t.Fatalf("err=%v pend=%v\n%s", err, pend, out.String())
	}
	if len(res.Proposals) != 2 {
		t.Fatalf("proposals=%d\n%s", len(res.Proposals), out.String())
	}
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("scan dir mode %v", st.Mode().Perm())
	}

	q, _ := gymq.Load()
	prof, _ := profile.Load(paths.Profile())
	path, err := gymq.Accept(context.Background(), q, q.Pending()[0], r, prof)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "# Compute JA4") {
		t.Fatalf("gym content: %s", b)
	}

	m1, w1 := prof.Mastery(q.Items[0].Key)
	if _, _, err := Run(context.Background(), dir, r, cfg, &out); err != nil {
		t.Fatal(err)
	}
	prof2, _ := profile.Load(paths.Profile())
	m2, w2 := prof2.Mastery(q.Items[0].Key)
	q2, _ := gymq.Load()
	if len(q2.Items) != 2 || m1 != m2 || w1 != w2 {
		t.Fatalf("resume changed state: items=%d mastery %.3f→%.3f weight %.2f→%.2f", len(q2.Items), m1, m2, w1, w2)
	}
}

func TestManualMode(t *testing.T) {
	cfg, fake := setup(t)
	manual, _ := agent.New(cfg, "none", "", "")
	var out bytes.Buffer
	dir, _, err := Create(srcs(), 24*time.Hour, cfg, &out)
	if err != nil {
		t.Fatal(err)
	}
	rounds := 0
	for {
		res, pend, err := Run(context.Background(), dir, manual, cfg, &out)
		if err != nil {
			t.Fatal(err)
		}
		if len(pend) == 0 {
			if len(res.Proposals) != 2 {
				t.Fatalf("manual proposals=%d", len(res.Proposals))
			}
			break
		}
		for _, p := range pend {
			prompt, _ := os.ReadFile(p.Prompt)
			ans, _ := fake.Run(context.Background(), string(prompt))
			if err := Submit(dir, p.Key, []byte(ans)); err != nil {
				t.Fatalf("submit %s: %v", p.Key, err)
			}
		}
		if rounds++; rounds > 3 {
			t.Fatal("manual mode did not converge")
		}
	}

	if err := Submit(dir, "ch-000", []byte(`{"nope":1}`)); err == nil {
		t.Fatal("invalid chapter answer accepted")
	}
}

func TestInboxMode(t *testing.T) {
	cfg, fake := setup(t)
	manual, _ := agent.New(cfg, "none", "", "")
	var out bytes.Buffer
	dir, _, err := Create(srcs(), 24*time.Hour, cfg, &out)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "inbox")
	var res *Result
	for round := 0; ; round++ {
		r, pend, err := Run(context.Background(), dir, manual, cfg, &out)
		if err != nil {
			t.Fatal(err)
		}
		if len(pend) == 0 {
			res = r
			break
		}
		if round > 4 {
			t.Fatal("inbox mode did not converge")
		}
		for i, p := range pend {
			if !strings.Contains(p.Prompt, string(filepath.Separator)+"outbox"+string(filepath.Separator)) {
				t.Fatalf("prompt not in outbox: %s", p.Prompt)
			}
			prompt, _ := os.ReadFile(p.Prompt)
			ans, _ := fake.Run(context.Background(), string(prompt))
			if round == 0 && i == 0 {
				ans = "sorry, here is nothing useful"
			}
			_ = os.WriteFile(filepath.Join(in, p.Key+".md"), []byte(ans), 0o600)
		}
		if round == 0 {
			if _, _, err := Run(context.Background(), dir, manual, cfg, &out); err != nil {
				t.Fatal(err)
			}
			errs, _ := filepath.Glob(filepath.Join(in, "*.error.txt"))
			if len(errs) != 1 {
				t.Fatalf("bad reply should leave one .error.txt, got %v\n%s", errs, out.String())
			}
			bad := strings.TrimSuffix(filepath.Base(errs[0]), ".error.txt")
			prompt, _ := os.ReadFile(filepath.Join(dir, "outbox", bad+".md"))
			ans, _ := fake.Run(context.Background(), string(prompt))
			_ = os.WriteFile(filepath.Join(in, bad+".md"), []byte(ans), 0o600)
		}
	}
	if len(res.Proposals) != 2 {
		t.Fatalf("proposals=%d\n%s", len(res.Proposals), out.String())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "outbox", "*-*.md")); len(left) != 0 {
		t.Fatalf("answered prompts still in outbox: %v", left)
	}

	q, _ := gymq.Load()
	prof, _ := profile.Load(paths.Profile())
	it := q.Pending()[0]
	if _, err := gymq.Accept(context.Background(), q, it, manual, prof); err != gymq.ErrPending {
		t.Fatalf("want ErrPending, got %v", err)
	}
	if it.Status != "authoring" {
		t.Fatalf("status=%s", it.Status)
	}
	wd := gymq.WorkDir(it.ID)
	prompt, err := os.ReadFile(filepath.Join(wd, "outbox", "author.md"))
	if err != nil {
		t.Fatal(err)
	}
	ans, _ := fake.Run(context.Background(), string(prompt))
	_ = os.WriteFile(filepath.Join(wd, "inbox", "author.md"), []byte(ans), 0o600)

	q2, _ := gymq.Load()
	if _, err := gymq.Accept(context.Background(), q2, q2.Authoring()[0], manual, prof); err != gymq.ErrPending {
		t.Fatalf("want the humanizer pass pending, got %v", err)
	}
	polish, err := os.ReadFile(filepath.Join(wd, "outbox", "polish.md"))
	if err != nil || !strings.HasPrefix(string(polish), "<<gym:polish") {
		t.Fatalf("polish prompt: %v", err)
	}
	ans, _ = fake.Run(context.Background(), string(polish))
	_ = os.WriteFile(filepath.Join(wd, "inbox", "polish.md"), []byte(ans), 0o600)
	q3, _ := gymq.Load()
	path, err := gymq.Accept(context.Background(), q3, q3.Authoring()[0], manual, prof)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.HasPrefix(string(b), "# ") {
		t.Fatalf("GYM.md: %s", b)
	}
}

func TestSkipsTrivialSessions(t *testing.T) {
	cfg, _ := setup(t)
	var out bytes.Buffer
	triv := filepath.Join("..", "..", "testdata", "claude-trivial.jsonl")
	_, meta, err := Create(append(srcs(), triv), 24*time.Hour, cfg, &out)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Sources) != 2 || !strings.Contains(out.String(), "no substantive work") {
		t.Fatalf("trivial session not skipped: %d sources\n%s", len(meta.Sources), out.String())
	}
	if _, _, err := Create([]string{triv}, 24*time.Hour, cfg, &out); err == nil || !strings.Contains(err.Error(), "nothing substantive") {
		t.Fatalf("only-trivial scan should fail clearly, got %v", err)
	}
}

func TestSkipsOwnCalls(t *testing.T) {
	cfg, _ := setup(t)
	own := filepath.Join(t.TempDir(), "11111111-1111-4111-8111-111111111111.jsonl")
	line := `{"type":"user","uuid":"x1","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"<<gym:chapter v1>>\nYou are analysing"}}` + "\n"
	if err := os.WriteFile(own, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, meta, err := Create(append(srcs(), own), 24*time.Hour, cfg, &out)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Sources) != 2 {
		t.Fatalf("gym's own call was ingested as a session: %d sources", len(meta.Sources))
	}
}

func TestValidateBlocksLeaks(t *testing.T) {
	if err := gymq.Validate(validGym, nil); err != nil {
		t.Fatal(err)
	}
	leak := validGym + "\nconnect to 10.20.30.40 as ops@acme-internal.io in repo payments-core"
	if err := gymq.Validate(validGym+"\nWe demonstrate it.", []string{"demo"}); err != nil {
		t.Fatalf("deny token matched inside a word: %v", err)
	}
	err := gymq.Validate(leak, []string{"payments-core"})
	if err == nil || !strings.Contains(err.Error(), "10.20.30.40") || !strings.Contains(err.Error(), "payments-core") || !strings.Contains(err.Error(), "ops@") {
		t.Fatalf("leaks not caught: %v", err)
	}
}

func TestClaudeAIExportScan(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	exp := filepath.Join("..", "..", "testdata", "claudeai", "conversations.json")
	var log strings.Builder
	since := time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	sessions, chunks, err := Prepare([]string{exp}, since, agent.LoadConfig(), &log)
	if err != nil {
		t.Fatal(err, log.String())
	}
	var got []string
	for _, s := range sessions {
		got = append(got, s.Title)
	}

	if strings.Join(got, "|") != "Spreadsheet growth rate|Lease termination letter" {
		t.Fatalf("sessions %v\n%s", got, log.String())
	}
	var text strings.Builder
	for _, c := range chunks {
		text.WriteString(c.Text)
	}
	for _, want := range []string{"USER ATTACHED contract.txt: Mietvertrag", "TOOL web_search", "why three months and not six", "USER ATTACHED revenue.xlsx (no text extracted)", "I'll just paste it"} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("chunk lacks %q:\n%s", want, text.String())
		}
	}
	if strings.Contains(text.String(), "write it shorter") {
		t.Fatal("abandoned branch sent to the agent")
	}
	if !strings.Contains(log.String(), "4 conversation(s) updated") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestClaudeAIExportNoWindow(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	exp := filepath.Join("..", "..", "testdata", "claudeai", "conversations.json")
	var log strings.Builder
	sessions, _, err := Prepare([]string{exp}, 0, agent.LoadConfig(), &log)
	if err != nil || len(sessions) != 3 {
		t.Fatalf("since=0 must read the whole export (incl. the 2020 chat): %d sessions, %v\n%s", len(sessions), err, log.String())
	}
}

func TestClaudeAIExportUnknownRef(t *testing.T) {
	t.Setenv("GYM_HOME", t.TempDir())
	exp := filepath.Join("..", "..", "testdata", "claudeai", "conversations.json")
	var log strings.Builder
	_, _, err := Prepare([]string{exp + "#<uuid1>", exp + "#6f1c2b0a-1111-4aaa-8bbb-000000000001"}, 0, agent.LoadConfig(), &log)
	if err != nil || !strings.Contains(log.String(), "#<uuid1>: no conversation with that id") {
		t.Fatalf("unknown id must be reported: %v\n%s", err, log.String())
	}
}

func TestStopsAtSignedOutAgent(t *testing.T) {
	for _, mode := range []string{"auth", "quota"} {
		t.Run(mode, func(t *testing.T) {
			cfg, r := setup(t)
			count := filepath.Join(t.TempDir(), "calls")
			t.Setenv("GYM_FAKE_AGENT", mode)
			t.Setenv("GYM_FAKE_COUNT", count)
			cfg.Parallel = 1
			srcs := []string{filepath.Join("..", "..", "testdata", "claudeai", "conversations.json"), filepath.Join("..", "..", "testdata", "claude-mini.jsonl")}
			dir, _, err := Create(srcs, 0, cfg, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = Run(context.Background(), dir, r, cfg, io.Discard)
			b, _ := os.ReadFile(count)
			want := map[string]string{"auth": "is not signed in", "quota": "is out of quota"}[mode]
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "--resume") || len(b) != 1 {
				t.Fatalf("want one call and %q, got %d calls: %v", want, len(b), err)
			}
		})
	}
}
