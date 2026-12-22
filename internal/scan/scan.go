package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/evidence"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/inbox"
	"github.com/medunes/gym/internal/ledger"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/prompts"
	"github.com/medunes/gym/internal/source"
)

type SourceMeta struct {
	Agent       string   `json:"agent"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Dir         string   `json:"dir"`
	Messages    int      `json:"messages"`
	Compactions int      `json:"compactions"`
	Notes       []string `json:"notes,omitempty"`
}

type Meta struct {
	ID      string         `json:"id"`
	Created string         `json:"created"`
	Sources []SourceMeta   `json:"sources"`
	Chunks  []ledger.Chunk `json:"chunks"`
	Samples int            `json:"samples"`
	Focus   string         `json:"focus,omitempty"`
	Done    bool           `json:"done"`
}

type Pending struct {
	Key, Prompt string
}

type Result struct {
	Episodes  int
	Skills    int
	Proposals []*gymq.Item
	Map       *Map
}

func readMeta(dir string) (*Meta, error) {
	b, err := os.ReadFile(filepath.Join(dir, "scan.json"))
	if err != nil {
		return nil, fmt.Errorf("%s is not a scan directory: %w", dir, err)
	}
	var m Meta
	return &m, json.Unmarshal(b, &m)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Prepare(srcs []string, since time.Duration, cfg agent.Config, w io.Writer) ([]*source.Session, []ledger.Chunk, error) {
	if len(srcs) == 0 {
		all, warns := source.AllSessions()
		for _, wv := range warns {
			fmt.Fprintln(w, "warning:", wv)
		}
		for _, s := range source.Since(all, since) {
			if s.Path != "" {
				srcs = append(srcs, s.Path)
			} else {
				srcs = append(srcs, s.ID)
			}
		}
		if len(srcs) == 0 {
			return nil, nil, fmt.Errorf("no sessions updated in the last %s (gym sessions shows what exists)", days(since))
		}
	}
	var loaded []*source.Session

	refs := map[string]map[string]bool{}
	var order []string
	for _, s := range srcs {
		p, id := source.SplitExportRef(s)
		if id != "" && source.IsClaudeAIExport(p) {
			if refs[p] == nil {
				refs[p] = map[string]bool{}
				order = append(order, p)
			}
			refs[p][id] = true
			continue
		}
		ss, err := source.LoadAll(s, true, since)
		if err != nil {
			fmt.Fprintf(w, "skip %s: %v\n", s, err)
			continue
		}
		if source.IsClaudeAIExport(s) {
			if since > 0 {
				fmt.Fprintf(w, "%s: %d conversation(s) updated in the last %s\n", s, len(ss), days(since))
			} else {
				fmt.Fprintf(w, "%s: %d conversation(s)\n", s, len(ss))
			}
		}
		loaded = append(loaded, ss...)
	}
	for _, p := range order {
		ss, err := source.LoadClaudeAIIDs(p, refs[p])
		if err != nil {
			fmt.Fprintf(w, "skip %s: %v\n", p, err)
		}
		found := map[string]bool{}
		for _, s := range ss {
			found[s.ID] = true
		}
		for id := range refs[p] {
			if !found[id] {
				fmt.Fprintf(w, "skip %s#%s: no conversation with that id in the export, or it has no messages (gym sessions %s)\n", p, id, p)
			}
		}
		loaded = append(loaded, ss...)
	}
	if u := source.UnknownBlocks(); u != "" {
		fmt.Fprintf(w, "claude.ai export: content types gym doesn't know, read as plain text: %s\n", u)
	}
	var sessions []*source.Session
	for _, ss := range loaded {
		ss.Prepare()
		if len(ss.Msgs) == 0 {
			fmt.Fprintf(w, "skip %s:%s: no messages\n", ss.Agent, ss.ID)
			continue
		}
		if ownCall(ss) {
			continue
		}
		sessions = append(sessions, ss)
	}
	if len(sessions) == 0 {
		return nil, nil, errors.New("no readable sessions")
	}
	ledger.Number(sessions)
	chunks, skipped := ledger.Chunks(sessions, cfg.ChunkBytes)

	inChunks := map[string]bool{}
	for _, c := range chunks {
		inChunks[c.Session] = true
	}
	kept := sessions[:0]
	for _, s := range sessions {
		if inChunks[s.ID] {
			kept = append(kept, s)
		} else {
			fmt.Fprintf(w, "skip %s:%s: no substantive work (%d msgs: only commands or a few words)\n", s.Agent, s.ID, len(s.Msgs))
		}
	}
	sessions = kept
	if n := 0; len(skipped) > 0 {
		for id, k := range skipped {
			if inChunks[id] {
				n += k
			}
		}
		if n > 0 {
			fmt.Fprintf(w, "skipped %d near-empty chapter(s) inside the remaining sessions\n", n)
		}
	}
	if len(chunks) == 0 {
		return nil, nil, errors.New("nothing substantive to scan in these sessions (gym sessions shows what exists; your main agent's sessions may not be found: run gym doctor)")
	}
	return sessions, chunks, nil
}

func days(d time.Duration) string {
	if d >= 24*time.Hour {
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return d.Round(time.Minute).String()
}

func Create(srcs []string, since time.Duration, cfg agent.Config, w io.Writer) (string, *Meta, error) {
	sessions, chunks, err := Prepare(srcs, since, cfg, w)
	if err != nil {
		return "", nil, err
	}
	if len(chunks) > cfg.MaxChunks {
		return "", nil, fmt.Errorf("%d chunks exceed max_chunks=%d; scan fewer sessions or raise max_chunks in config", len(chunks), cfg.MaxChunks)
	}
	id := time.Now().Format("20060102-150405")
	dir := filepath.Join(paths.Scans(), id)
	for _, d := range []string{paths.Gym(), paths.Scans(), dir, filepath.Join(dir, "chunks"), filepath.Join(dir, "outbox"), filepath.Join(dir, "inbox"), filepath.Join(dir, "answers")} {
		if err := paths.MkPrivate(d); err != nil {
			return "", nil, err
		}
	}
	tf, err := os.OpenFile(filepath.Join(dir, "transcript.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, err
	}
	bw := bufio.NewWriter(tf)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	meta := &Meta{ID: id, Created: time.Now().UTC().Format(time.RFC3339), Samples: cfg.Passes, Chunks: chunks}
	for _, s := range sessions {
		for _, m := range s.Msgs {
			_ = enc.Encode(m)
		}
		meta.Sources = append(meta.Sources, SourceMeta{Agent: s.Agent, ID: s.ID, Title: s.Title, Dir: s.Dir,
			Messages: len(s.Msgs), Compactions: s.Compactions(), Notes: s.Notes})
	}
	_ = bw.Flush()
	tf.Close()
	for _, c := range chunks {
		if err := os.WriteFile(filepath.Join(dir, "chunks", fmt.Sprintf("ch-%03d.txt", c.Index)), []byte(c.Text), 0o600); err != nil {
			return "", nil, err
		}
	}
	return dir, meta, writeJSON(filepath.Join(dir, "scan.json"), meta)
}

func ownCall(s *source.Session) bool {
	for _, m := range s.Msgs {
		if m.Role != "user" {
			continue
		}
		for _, p := range m.Parts {
			if p.T == "text" {
				return strings.Contains(p.Text, "<<gym:")
			}
		}
	}
	return false
}

func chKey(i int) string    { return fmt.Sprintf("ch-%03d", i) }
func mergeKey(i int) string { return fmt.Sprintf("merge-%d", i) }

func step(ctx context.Context, r agent.Runner, dir, key, prompt string, validate func([]byte) (any, error)) error {
	// Write the prompt before the call, so that the user can finish a refused step by hand.
	pf := filepath.Join(dir, "outbox", key+".md")
	if _, err := os.Stat(pf); err != nil {
		if err := os.WriteFile(pf, []byte(prompt), 0o600); err != nil {
			return err
		}
	}
	reply, err := r.Run(ctx, prompt)
	if err != nil {
		return err
	}
	v, verr := parse(reply, validate)
	if verr != nil {
		reply, err = r.Run(ctx, prompt+"\n\n## Your previous reply was rejected\n"+verr.Error()+"\nReply again with the JSON only.")
		if err != nil {
			return err
		}
		if v, verr = parse(reply, validate); verr != nil {
			return fmt.Errorf("%s: %w", key, verr)
		}
	}
	return saveAnswer(dir, key, v)
}

func parse(reply string, validate func([]byte) (any, error)) (any, error) {
	raw, err := agent.ExtractJSON(reply)
	if err != nil {
		return nil, err
	}
	return validate(raw)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (m *Meta) chunkValidator(i int) func([]byte) (any, error) {
	c := m.Chunks[i]
	return func(raw []byte) (any, error) {
		a, err := evidence.ParseChapter(raw, c.Index, c.First, c.Last, c.Agent+":"+c.Session)
		return a, err
	}
}

func Run(ctx context.Context, dir string, r agent.Runner, cfg agent.Config, w io.Writer) (*Result, []Pending, error) {
	meta, err := readMeta(dir)
	if err != nil {
		return nil, nil, err
	}

	out, in, err := inbox.Dirs(dir)
	if err != nil {
		return nil, nil, err
	}
	_ = inbox.WriteReadme(out, in, "gym scan --resume "+dir)
	inbox.Import(in, w, func(key string, raw []byte) error { return Submit(dir, key, raw) })

	var todo []int
	for _, c := range meta.Chunks {
		if !exists(filepath.Join(dir, "answers", chKey(c.Index)+".json")) {
			todo = append(todo, c.Index)
		}
	}
	if len(todo) > 0 {
		pend, err := runChapters(ctx, dir, meta, todo, r, cfg, w)
		if err != nil || len(pend) > 0 {
			return nil, pend, err
		}
	}
	eps, err := loadEpisodes(dir, meta)
	if err != nil {
		return nil, nil, err
	}
	prof, err := profile.Load(paths.Profile())
	if err != nil {
		return nil, nil, err
	}
	if len(eps) == 0 {
		meta.Done = true
		_ = writeJSON(filepath.Join(dir, "scan.json"), meta)
		return &Result{}, nil, nil
	}

	known := map[string]bool{}
	for _, e := range eps {
		known[e.ID] = true
	}
	mprompt := prompts.Merge(strings.Join(orNone(prof.Known()), "\n"), episodeLines(eps, meta), meta.Focus)
	var pend []Pending
	var merr error
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < meta.Samples; i++ {
		key := mergeKey(i)
		if exists(filepath.Join(dir, "answers", key+".json")) {
			continue
		}
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			err := step(ctx, r, dir, key, mprompt, func(raw []byte) (any, error) { return evidence.ParseMerge(raw, known) })
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, agent.ErrManual) {
				pend = append(pend, Pending{key, filepath.Join(dir, "outbox", key+".md")})
			} else if err != nil && merr == nil {
				merr = err
			} else if err == nil {
				fmt.Fprintf(w, "merge pass %s done\n", key)
			}
		}(key)
	}
	wg.Wait()
	if merr != nil || len(pend) > 0 {
		sort.Slice(pend, func(i, j int) bool { return pend[i].Key < pend[j].Key })
		return nil, pend, merr
	}

	res, err := finalize(dir, meta, cfg)
	if err != nil {
		return nil, nil, err
	}
	meta.Done = true
	return res, nil, writeJSON(filepath.Join(dir, "scan.json"), meta)
}

func orNone(xs []string) []string {
	if len(xs) == 0 {
		return []string{"(none yet)"}
	}
	return xs
}

func runChapters(ctx context.Context, dir string, meta *Meta, todo []int, r agent.Runner, cfg agent.Config, w io.Writer) ([]Pending, error) {
	sem := make(chan struct{}, cfg.Parallel)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var pend []Pending
	var failed []string
	var authErr error
	var setupErr *agent.SetupError

	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := len(meta.Chunks) - len(todo)
	for _, i := range todo {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if cctx.Err() != nil {
				return
			}
			text, err := os.ReadFile(filepath.Join(dir, "chunks", fmt.Sprintf("ch-%03d.txt", i)))
			if err == nil {
				err = step(cctx, r, dir, chKey(i), prompts.Chapter(string(text)), meta.chunkValidator(i))
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case agent.IsAuth(err) || agent.IsQuota(err):
				if authErr == nil {
					authErr = err
				}
				cancel()
			case setupErr == nil && errors.As(err, &setupErr):
				cancel()
			case err != nil && (authErr != nil || setupErr != nil) && cctx.Err() != nil:

			case errors.Is(err, agent.ErrManual):
				pend = append(pend, Pending{chKey(i), filepath.Join(dir, "outbox", chKey(i)+".md")})
			case err != nil:
				failed = append(failed, fmt.Sprintf("%s: %v", chKey(i), err))
			default:
				done++
				fmt.Fprintf(w, "chunk %d/%d done\n", done, len(meta.Chunks))
			}
		}(i)
	}
	wg.Wait()
	sort.Slice(pend, func(a, b int) bool { return pend[a].Key < pend[b].Key })
	if authErr != nil {
		what, hint := "is not signed in", agent.LoginHint(r.Name())
		if agent.IsQuota(authErr) {
			what, hint = "is out of quota", agent.QuotaHint(r.Name())
		}
		return pend, fmt.Errorf("%s %s, stopped at the first refusal (%v)\nfix: %s\nthen: gym scan --resume %s   (%d of %d chunks answered so far; they are kept)",
			r.Name(), what, authErr, hint, dir, done, len(meta.Chunks))
	}
	if setupErr != nil {
		return pend, fmt.Errorf("%w. `gym doctor` shows each attempt\nretry: gym scan --resume %s", setupErr, dir)
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return pend, fmt.Errorf("%d chunk(s) failed:\n  %s\nretry: gym scan --resume %s\nno working agent CLI? answer the prompts in any LLM chat instead: gym scan --resume %s --agent manual",
			len(failed), strings.Join(failed, "\n  "), dir, dir)
	}
	return pend, nil
}

func loadEpisodes(dir string, meta *Meta) ([]evidence.Episode, error) {
	var eps []evidence.Episode
	for _, c := range meta.Chunks {
		b, err := os.ReadFile(filepath.Join(dir, "answers", chKey(c.Index)+".json"))
		if err != nil {
			return nil, err
		}
		var a evidence.ChapterAnswer
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, err
		}
		eps = append(eps, a.Episodes...)
	}
	return eps, nil
}

func episodeLines(eps []evidence.Episode, meta *Meta) string {
	titles := map[string]string{}
	for _, s := range meta.Sources {
		titles[s.Agent+":"+s.ID] = s.Title
	}
	label := map[string]string{}
	var b, key strings.Builder
	for _, e := range eps {
		if _, ok := label[e.Session]; !ok {
			label[e.Session] = fmt.Sprintf("s%d", len(label)+1)
			t := titles[e.Session]
			if t == "" {
				t = e.Session
			}
			fmt.Fprintf(&key, "%s = %s\n", label[e.Session], clipWords(t, 80))
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s | %s | %s\n", e.ID, label[e.Session], e.Kind, e.Delegation, e.Concept, clipWords(e.Summary, 300))
	}
	return "Sessions:\n" + key.String() + "\n" + b.String()
}

func clipWords(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "…"
}

func Submit(dir, key string, raw []byte) error {
	meta, err := readMeta(dir)
	if err != nil {
		return err
	}
	js, err := agent.ExtractJSON(string(raw))
	if err != nil {
		return err
	}
	var v any
	switch {
	case strings.HasPrefix(key, "ch-"):
		var i int
		if _, err := fmt.Sscanf(key, "ch-%d", &i); err != nil || i < 0 || i >= len(meta.Chunks) {
			return fmt.Errorf("unknown chunk key %s", key)
		}
		if v, err = meta.chunkValidator(i)(js); err != nil {
			return err
		}
	case strings.HasPrefix(key, "merge-"):
		eps, err := loadEpisodes(dir, meta)
		if err != nil {
			return fmt.Errorf("answer all chunk prompts before merge prompts: %w", err)
		}
		known := map[string]bool{}
		for _, e := range eps {
			known[e.ID] = true
		}
		if v, err = evidence.ParseMerge(js, known); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown key %s", key)
	}
	return saveAnswer(dir, key, v)
}

func Latest() (string, error) {
	ents, err := os.ReadDir(paths.Scans())
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", errors.New("no scans yet")
	}
	sort.Strings(names)
	return filepath.Join(paths.Scans(), names[len(names)-1]), nil
}

func saveAnswer(dir, key string, v any) error {
	if err := writeJSON(filepath.Join(dir, "answers", key+".json"), v); err != nil {
		return err
	}
	done := filepath.Join(dir, "outbox", "answered")
	if err := paths.MkPrivate(done); err == nil {
		_ = os.Rename(filepath.Join(dir, "outbox", key+".md"), filepath.Join(done, key+".md"))
	}
	return nil
}
