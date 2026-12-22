package gymq

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/inbox"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/prompts"
)

var (
	rxV4      = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	allowV4   = regexp.MustCompile(`^(127\.|0\.0\.0\.0$|192\.0\.2\.|198\.51\.100\.|203\.0\.113\.|255\.)`)
	rxMail    = regexp.MustCompile(`[\w.+-]+@(?:[\w-]+\.)+[A-Za-z]{2,}`)
	allowMail = regexp.MustCompile(`(?i)@(?:[\w-]+\.)*(?:example\.(?:com|org|net)|test|example|invalid|localhost)$`)
)

var rxNarration = regexp.MustCompile(`(?im)^why:|\byou (let|had|asked|allowed) (the|an|your) (ai|agent|assistant|model)\b|\byou delegated\b|\byour (sessions?|chats?|agent|history)\b|\balready worked for you\b|\bthe original work\b`)

func Validate(md string, deny []string) error {
	var errs []string
	if !strings.HasPrefix(md, "# ") {
		errs = append(errs, `must start with "# <title>"`)
	}
	if !strings.Contains(md, "## Task") && !strings.Contains(md, "## Drills") {
		errs = append(errs, `needs a "## Task" or "## Drills" section`)
	}
	for _, h := range []string{"## Done when", "## Reps", "Check:", "Before you start", "<summary>Answers</summary>"} {
		if !strings.Contains(md, h) {
			errs = append(errs, fmt.Sprintf("missing %q", h))
		}
	}
	if n := strings.Count(md, "<details"); n < 3 {
		errs = append(errs, fmt.Sprintf("needs folded <details> blocks for the variants, hints and answers (found %d)", n))
	}
	if m := rxNarration.FindString(md); m != "" {
		errs = append(errs, fmt.Sprintf("talks about the reader's past work or AI use (%q): write it as a plain lab sheet with no reference to the reader's history", strings.TrimSpace(m)))
	}
	for _, ip := range rxV4.FindAllString(md, -1) {
		if !allowV4.MatchString(ip) {
			errs = append(errs, "real-looking IP address "+ip+" (use 192.0.2.0/24, 198.51.100.0/24 or 203.0.113.0/24)")
		}
	}
	for _, m := range rxMail.FindAllString(md, -1) {
		if !allowMail.MatchString(m) {
			errs = append(errs, "e-mail address "+m+" (use example.com)")
		}
	}
	for _, d := range deny {
		if len(d) < 4 {
			continue
		}
		if regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(d) + `\b`).MatchString(md) {
			errs = append(errs, "contains a name from the original work: "+d)
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func ValidateFinal(md string, deny []string) error {
	var errs []string
	if err := Validate(md, deny); err != nil {
		errs = append(errs, err.Error())
	}
	errs = append(errs, Lint(md)...)
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func AuthorPrompt(it *Item) string {
	stuck := "none"
	if len(it.Stuck) > 0 {
		stuck = strings.Join(it.Stuck, "; ")
	}
	covers := it.Title
	if len(it.Covers) > 0 {
		covers = strings.Join(it.Covers, "; ")
	}
	return prompts.Author(prompts.AuthorFields{Title: it.Title, Sentence: it.Sentence, Domain: it.Domain,
		Level: it.Level, Shape: it.Shape, Stuck: stuck, Covers: covers, Evidence: it.Evidence})
}

var ErrPending = errors.New("author prompt pending")

func Accept(ctx context.Context, q *Queue, it *Item, r agent.Runner, prof *profile.Profile) (string, error) {
	return AcceptTo(ctx, q, it, r, prof, os.Stdout)
}

func Stage(id string) (name, prompt, reply string) {
	dir := WorkDir(id)
	if _, err := os.Stat(filepath.Join(dir, "author.md")); err != nil {
		return "draft", filepath.Join(dir, "outbox", "author.md"), filepath.Join(dir, "inbox", "author.md")
	}
	return "polish", filepath.Join(dir, "outbox", "polish.md"), filepath.Join(dir, "inbox", "polish.md")
}

func StageError(id string) string {
	_, _, reply := Stage(id)
	b, _ := os.ReadFile(strings.TrimSuffix(reply, ".md") + ".error.txt")
	return strings.TrimSpace(string(b))
}

func Reset(id string) {
	dir := WorkDir(id)
	for _, f := range []string{"author.md", "final.md", "inbox/author.md", "inbox/author.error.txt", "inbox/polish.md", "inbox/polish.error.txt"} {
		_ = os.Remove(filepath.Join(dir, f))
	}
}

func AcceptTo(ctx context.Context, q *Queue, it *Item, r agent.Runner, prof *profile.Profile, w io.Writer) (string, error) {
	dir := WorkDir(it.ID)
	if err := paths.MkPrivate(dir); err != nil {
		return "", err
	}
	out, in, err := inbox.Dirs(dir)
	if err != nil {
		return "", err
	}
	_ = inbox.WriteReadme(out, in, "gym")
	checkDraft := func(md string) error { return Validate(md, it.Deny) }
	checkFinal := func(md string) error { return ValidateFinal(md, it.Deny) }
	inbox.Import(in, w, func(key string, raw []byte) error {
		md := Normalize(agent.ExtractMarkdown(string(raw)))
		switch key {
		case "author":
			if err := checkDraft(md); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "author.md"), []byte(md), 0o600)
		case "polish":
			if err := checkFinal(md); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "final.md"), []byte(md), 0o600)
		}
		return fmt.Errorf("expected the file to be named author.md or polish.md")
	})
	pending := func(name, prompt string) error {
		it.Status = "authoring"
		if err := q.Save(); err != nil {
			return err
		}
		fmt.Fprintf(w, "PENDING %s %s\n", name, prompt)
		fmt.Fprintf(w, "paste it into any LLM, save the reply as %s, then run `gym`\n", filepath.Join(in, filepath.Base(prompt)))
		return ErrPending
	}
	step := func(name, promptFile, answerFile, prompt string, check func(string) error) (string, error) {
		_ = os.WriteFile(promptFile, []byte(prompt), 0o600)
		if b, err := os.ReadFile(answerFile); err == nil {
			return string(b), nil
		}
		reply, err := r.Run(ctx, prompt)
		if errors.Is(err, agent.ErrManual) {
			return "", pending(name, promptFile)
		}
		if err != nil {
			return "", err
		}
		md := Normalize(agent.ExtractMarkdown(reply))
		if verr := check(md); verr != nil {
			reply, err = r.Run(ctx, prompt+"\n\n## Your previous reply was rejected\n"+verr.Error()+"\nWrite the complete file again, fixing these problems.")
			if err != nil {
				return "", err
			}
			md = Normalize(agent.ExtractMarkdown(reply))
			if verr := check(md); verr != nil {
				return "", fmt.Errorf("GYM.md %s failed validation: %w", name, verr)
			}
		}
		return md, os.WriteFile(answerFile, []byte(md), 0o600)
	}
	draft, err := step("draft", filepath.Join(out, "author.md"), filepath.Join(dir, "author.md"), AuthorPrompt(it), checkDraft)
	if err != nil {
		return "", err
	}
	md, err := step("polish", filepath.Join(out, "polish.md"), filepath.Join(dir, "final.md"), prompts.Polish(draft), checkFinal)
	if err != nil {
		return "", err
	}
	gymDir := filepath.Join(paths.Gyms(), fmt.Sprintf("%s-%s", it.Key, time.Now().Format("2006-01-02")))
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(gymDir, "GYM.md")
	if err := os.WriteFile(path, []byte(strings.TrimSpace(md)+"\n"), 0o644); err != nil {
		return "", err
	}
	it.Status, it.GymPath = "done", path
	for _, k := range it.SkillKeys() {
		prof.Accept(k)
	}
	if err := prof.Save(); err != nil {
		return "", err
	}
	return path, q.Save()
}
