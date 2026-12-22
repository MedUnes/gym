package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/medunes/gym/internal/agent"
	"github.com/medunes/gym/internal/gymq"
	"github.com/medunes/gym/internal/install"
	"github.com/medunes/gym/internal/paths"
	"github.com/medunes/gym/internal/pick"
	"github.com/medunes/gym/internal/profile"
	"github.com/medunes/gym/internal/prompts"
	"github.com/medunes/gym/internal/scan"
	"github.com/medunes/gym/internal/source"
	"github.com/medunes/gym/internal/tui"
)

var version = "dev"

const usage = `gym: turn your AI sessions into GYM.md practice sets

  gym                    open gym: pick sessions, scan them, see what you worked on, choose labs, read them
  gym import EXPORT...   add a Claude app export (.zip, folder or conversations.json) to gym's list
  gym scan [SRC...]      scan without the interface (scripts, cron, /gym inside an agent)
  gym doctor [--ping]    check agents, stores, clipboard and the /gym command
  gym help all           every command and flag
`

const usageAll = `gym: turn your AI sessions into GYM.md practice sets

  gym                          the interface (in a terminal); without one: pending yes/no
  gym scan [SRC...]            scan sessions, show what you worked on, then ask yes/no per suggested lab
      --focus "TOPICS"         topics that you want labs on; with --resume it groups the scan again
      --since 14d              window when no SRC is named (config: since)
      --agent A  --model M     who answers the prompts (config: agent, model)
      --passes N               merge passes (config: passes)
      --resume [DIR]           continue a scan (default: the latest)
      --dry-run [--show]       show the plan (and the transcript text) without calling an agent
  gym import EXPORT...         copy a Claude app export into ~/gym/exports
  gym sessions [EXPORT...]     sessions gym can read, or the chats in a Claude app export
  gym status                   scans, proposals and gyms
  gym setup                    pick agent, model and window once (writes ~/gym/config.json)
  gym config [KEY [VALUE]]     show settings, or set one (VALUE "default" removes it)
  gym doctor [--ping]          check agents, stores and the /gym command
  gym install | uninstall      the /gym command for opencode and Claude Code

  SRC: opencode session id | Claude Code session id | Claude Code or Codex .jsonl(.zst)
       | opencode export .json | Claude app export (.zip, folder or conversations.json; #<uuid> for one chat)
  Exports in ~/gym/exports/ are part of every scan without SRC.
  Agents: claude | opencode | api | cmd | manual (manual: you or /gym answer the prompts)
  State lives in ~/gym (GYM_HOME).
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	args := os.Args[1:]
	cmd := "review"
	if isTTY() {
		cmd = "tui"
	}
	switch {
	case len(args) == 0:
	case source.IsClaudeAIExport(args[0]):
		cmd = "tui"
	default:
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "scan":
		err = cmdScan(ctx, args)
	case "review":
		err = cmdReview(ctx, args)
	case "pick", "tui":
		err = cmdTUI(ctx, args)
	case "import":
		err = cmdImport(args)
	case "sessions", "list":
		err = cmdSessions(args)
	case "render":
		err = cmdScan(ctx, append([]string{"--dry-run", "--show"}, args...))
	case "status":
		err = cmdStatus()
	case "setup":
		err = cmdSetup()
	case "config":
		err = cmdConfig(args)
	case "doctor":
		err = cmdDoctor(ctx, args)
	case "install":
		err = install.Install(os.Stdout)
	case "uninstall":
		err = install.Uninstall(os.Stdout)
	case "accept":
		err = cmdAccept(ctx, args)
	case "reject":
		err = cmdReject(args)
	case "skill":
		fmt.Print(prompts.Skill(strings.Join(args, " ")))
	case "version", "--version":
		fmt.Println("gym", version)
	case "help", "-h", "--help":
		if len(args) > 0 && args[0] == "all" {
			fmt.Print(usageAll)
		} else {
			fmt.Print(usage)
		}
	default:
		fmt.Fprintf(os.Stderr, "gym: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		if errors.Is(err, errPending) {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stderr, "gym:", err)
		os.Exit(1)
	}
}

var errPending = errors.New("pending")

func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if f := fs.Lookup(name); f != nil && !strings.Contains(a, "=") {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
					if i+1 < len(args) {
						flags = append(flags, args[i+1])
						i++
					}
				}
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

func isTTY() bool {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

func sourceAgent(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "scan.json"))
	if err != nil {
		return ""
	}
	if strings.Contains(string(b), `"agent": "opencode"`) && !strings.Contains(string(b), `"agent": "claude"`) {
		return "opencode"
	}
	if strings.Contains(string(b), `"agent": "claude"`) {
		return "claude"
	}
	return ""
}

func window(fs *flag.FlagSet, since string, pos []string, cfg agent.Config) (time.Duration, error) {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "since" {
			set = true
		}
	})
	switch {
	case set:
		return agent.ParseSince(since)
	case len(pos) > 0:
		return 0, nil
	}
	d, err := agent.ParseSince(cfg.Since)
	if err != nil {
		return 0, fmt.Errorf("config since: %w (fix with: gym config since 14d)", err)
	}
	return d, nil
}

func optionalValue(args []string, flagName, def string) []string {
	out := make([]string, 0, len(args)+1)
	for i, a := range args {
		out = append(out, a)
		if a == "--"+flagName || a == "-"+flagName {
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				out = append(out, def)
			}
		}
	}
	return out
}

func width() int {
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 0 {
		return w
	}
	return 100
}

func short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func cmdScan(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	since := fs.String("since", "", "window when no SRC is named (default: config since)")
	agentF := fs.String("agent", "", "claude | opencode | cmd | manual (default: config agent)")
	model := fs.String("model", "", "model for the agent (default: config model)")
	passes := fs.Int("passes", 0, "merge passes (default: config passes)")
	fs.IntVar(passes, "merge-passes", 0, "old name of --passes")
	focus := fs.String("focus", "", "topics that you want labs on, for example \"tls, rate limits\"")
	resume := fs.String("resume", "", "continue a scan directory (alone: the latest)")
	dry := fs.Bool("dry-run", false, "show the plan, call no agent, write nothing")
	show := fs.Bool("show", false, "with --dry-run: print the transcript text each call would get")
	pos, err := parse(fs, optionalValue(args, "resume", "latest"))
	if err != nil {
		return err
	}
	cfg := agent.LoadConfig()
	if *passes > 0 {
		cfg.Passes = *passes
	}
	dir := *resume
	if dir != "" && len(pos) > 0 {
		return errors.New("--resume continues an existing scan: drop the SRC arguments")
	}
	if dir == "latest" {
		if dir, err = scan.Latest(); err != nil {
			return err
		}
	} else if dir != "" {
		dir = paths.Expand(dir)
		if _, err := os.Stat(filepath.Join(dir, "scan.json")); err != nil {
			return fmt.Errorf("--resume %s: not a scan directory (`gym scan --resume` alone continues the latest; `gym status` lists scans)", dir)
		}
	}
	if *show {
		*dry = true
	}
	if dir == "" {
		d, err := window(fs, *since, pos, cfg)
		if err != nil {
			return err
		}
		if *dry {
			return dryRun(pos, d, cfg, *show)
		}
		var meta *scan.Meta
		dir, meta, err = scan.Create(pos, d, cfg, os.Stdout)
		if err != nil {
			return err
		}
		chapters := 0
		for _, s := range meta.Sources {
			fmt.Printf("  %-9s %-38s %5d msgs  %2d compactions  %s\n", s.Agent, s.ID, s.Messages, s.Compactions, short(s.Title, 60))
			chapters += s.Compactions + 1
		}
		fmt.Printf("scan %s: %d sessions, %d chapters, %d chunks → %d agent calls (+ %d merge passes)\n",
			meta.ID, len(meta.Sources), chapters, len(meta.Chunks), len(meta.Chunks), meta.Samples)
	} else if *dry {
		return errors.New("--dry-run plans a new scan: drop --resume")
	}
	if *focus != "" {
		if err := scan.SetFocus(dir, *focus); err != nil {
			return err
		}
	}
	r, err := agent.New(cfg, *agentF, *model, sourceAgent(dir))
	if err != nil {
		return err
	}
	fmt.Printf("agent: %s   scan dir: %s\n", r.Name(), dir)
	res, pend, err := scan.Run(ctx, dir, r, cfg, os.Stdout)
	if len(pend) > 0 {
		for _, p := range pend {
			fmt.Printf("PENDING %s %s\n", p.Key, p.Prompt)
		}
		fmt.Printf("\nprompts that wait in %s: %d\n", filepath.Join(dir, "outbox"), len(pend))
		fmt.Println("paste each one into any LLM and save the reply under the same name in", filepath.Join(dir, "inbox"))
		fmt.Printf("then run: gym scan --resume %s --agent manual\n", dir)
		if err == nil {
			return errPending
		}
	}
	if err != nil {
		return err
	}
	if res.Map != nil && res.Skills > 0 {
		fmt.Printf("\n%s\n\n", pick.MapChart(res.Map, width()))
	}
	if len(res.Proposals) == 0 {
		fmt.Println("no new lab to suggest. To choose a topic yourself, run `gym` and open this session.")
		return nil
	}
	if isTTY() {
		return review(ctx, r)
	}
	for _, it := range res.Proposals {
		fmt.Printf("  [%s] %s: %s\n", it.ID, it.Title, it.Sentence)
	}
	fmt.Println("to choose, run `gym` and open the session, or run `gym accept ID` or `gym reject ID`")
	return nil
}

func cmdReview(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	agentF := fs.String("agent", "", "claude | opencode | cmd")
	model := fs.String("model", "", "model for the agent")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("review: unexpected argument %q (usage: gym review [--agent A] [--model M])", pos[0])
	}
	r, err := agent.New(agent.LoadConfig(), *agentF, *model, "")
	if err != nil {
		return err
	}
	return review(ctx, r)
}

func review(ctx context.Context, r agent.Runner) error {
	q, err := gymq.Load()
	if err != nil {
		return err
	}
	prof, err := profile.Load(paths.Profile())
	if err != nil {
		return err
	}

	for _, it := range q.Authoring() {
		path, err := gymq.Accept(ctx, q, it, r, prof)
		switch {
		case errors.Is(err, gymq.ErrPending):
		case err != nil:
			fmt.Printf("%s: %v\n", it.Title, err)
		default:
			fmt.Printf("%s\n  → %s\n", it.Title, path)
		}
	}
	pend := q.Pending()
	if len(pend) == 0 {
		if len(q.Authoring()) == 0 {
			fmt.Println("no pending gyms. run `gym scan` after some agent sessions.")
		}
		return nil
	}
	in := bufio.NewReader(os.Stdin)
	fmt.Printf("suggested labs: %d\n\n", len(pend))
	for i, it := range pend {
		fmt.Printf(" %d. %s\n    %s\n    [y/n/q] ", i+1, it.Title, it.Sentence)
		line, err := in.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			fmt.Println("    writing GYM.md …")
			path, err := gymq.Accept(ctx, q, it, r, prof)
			if errors.Is(err, gymq.ErrPending) {
				continue
			}
			if err != nil {
				fmt.Println("    failed:", err)
				continue
			}
			fmt.Println("    →", path)
		case "n", "no":
			it.Status = "rejected"
			for _, k := range it.SkillKeys() {
				prof.Reject(k)
			}
			if err := saveBoth(q, prof); err != nil {
				return err
			}
		case "q", "quit", "":
			return nil
		}
	}
	return nil
}

func saveBoth(q *gymq.Queue, p *profile.Profile) error {
	if err := p.Save(); err != nil {
		return err
	}
	return q.Save()
}

func cmdAccept(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("accept", flag.ContinueOnError)
	agentF := fs.String("agent", "", "claude | opencode | cmd | manual")
	model := fs.String("model", "", "model for the agent")
	pos, err := parse(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: gym accept ID [--agent A]")
	}
	q, err := gymq.Load()
	if err != nil {
		return err
	}
	it, err := q.Find(pos[0])
	if err != nil {
		return err
	}
	r, err := agent.New(agent.LoadConfig(), *agentF, *model, "")
	if err != nil {
		return err
	}
	prof, err := profile.Load(paths.Profile())
	if err != nil {
		return err
	}
	path, err := gymq.Accept(ctx, q, it, r, prof)
	if errors.Is(err, gymq.ErrPending) {
		return errPending
	}
	if err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

func cmdReject(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: gym reject ID")
	}
	q, err := gymq.Load()
	if err != nil {
		return err
	}
	it, err := q.Find(args[0])
	if err != nil {
		return err
	}
	prof, err := profile.Load(paths.Profile())
	if err != nil {
		return err
	}
	it.Status = "rejected"
	for _, k := range it.SkillKeys() {
		prof.Reject(k)
	}
	return saveBoth(q, prof)
}

func cmdSessions(args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	since := fs.String("since", "", "window (default: config since; with EXPORT: everything unless given)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	d, err := window(fs, *since, pos, agent.LoadConfig())
	if err != nil {
		return err
	}
	var all []source.Info
	var warns []string
	if len(pos) == 0 {
		all, warns = source.AllSessions()
	}
	for _, p := range pos {
		if !source.IsClaudeAIExport(p) {
			warns = append(warns, p+": not a Claude app export (sessions takes exports; other sources are listed without arguments)")
			continue
		}
		l, err := source.ClaudeAIList(p)
		if err != nil {
			warns = append(warns, err.Error())
		}
		all = append(all, l...)
	}
	for _, w := range warns {
		fmt.Println("warning:", w)
	}
	rows := source.Since(all, d)
	if len(rows) == 0 {
		fmt.Println("no sessions in that window")
	}
	home, _ := os.UserHomeDir()
	for _, s := range rows {
		label := s.Title
		if s.Dir != "" {
			dir := s.Dir
			if home != "" {
				dir = strings.Replace(dir, home, "~", 1)
			}
			label = "[" + short(dir, 28) + "] " + s.Title
		}
		fmt.Printf("%s  %-9s %-36s %s\n", time.UnixMilli(int64(s.Updated)).Format("2006-01-02 15:04"), s.Agent, s.ID, short(label, 110))
	}
	if len(rows) > 0 {
		fmt.Printf("sessions: %d\n", len(rows))
	}
	return nil
}

func dryRun(srcs []string, d time.Duration, cfg agent.Config, show bool) error {
	w := io.Writer(os.Stdout)
	if show {
		w = os.Stderr
	}
	sessions, chunks, err := scan.Prepare(srcs, d, cfg, w)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		fmt.Fprintf(w, "  %-9s %-38s %5d msgs  %2d compactions  %s\n", s.Agent, s.ID, len(s.Msgs), s.Compactions(), short(s.Title, 60))
	}
	total := 0
	for _, c := range chunks {
		total += c.Bytes
		if show {
			fmt.Printf("\n======== chunk %d · %s:%s · chapter %d part %d/%d · %d bytes ========\n%s\n", c.Index, c.Agent, c.Session, c.Chapter, c.Part, c.Parts, c.Bytes, c.Text)
		}
	}
	fmt.Fprintf(w, "dry run: %d sessions, %d chunks (%d KB of transcript) → %d agent calls (+ %d merge passes); nothing sent, nothing written\n",
		len(sessions), len(chunks), total/1024, len(chunks), cfg.Passes)
	if len(chunks) > cfg.MaxChunks {
		fmt.Fprintf(w, "note: over max_chunks=%d; a real scan would refuse (gym config max_chunks N)\n", cfg.MaxChunks)
	}
	return nil
}

func cmdStatus() error {
	ents, _ := os.ReadDir(paths.Scans())
	fmt.Println("scans:")
	for _, e := range ents {
		dir := filepath.Join(paths.Scans(), e.Name())
		answers, _ := filepath.Glob(filepath.Join(dir, "answers", "ch-*.json"))
		chunks, _ := filepath.Glob(filepath.Join(dir, "chunks", "ch-*.txt"))
		state := "in progress"
		if _, err := os.Stat(filepath.Join(dir, "result.json")); err == nil {
			state = "done"
		}
		fmt.Printf("  %s  chunks %d/%d  %s\n", e.Name(), len(answers), len(chunks), state)
	}
	q, err := gymq.Load()
	if err != nil {
		return err
	}
	fmt.Println("gyms:")
	for _, it := range q.Items {
		extra := ""
		if it.GymPath != "" {
			extra = " → " + it.GymPath
		}
		fmt.Printf("  [%s] %-9s score %.2f  %s%s\n", it.ID, it.Status, it.Score, it.Title, extra)
	}
	return nil
}

func cmdDoctor(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	ping := fs.Bool("ping", false, "send one tiny prompt through the configured agent")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	for _, a := range pos {
		if a == "ping" {
			*ping = true
			continue
		}
		return fmt.Errorf("doctor: unexpected argument %q (usage: gym doctor [--ping])", a)
	}
	fmt.Println("gym", version, "· home", paths.Gym())
	if _, err := os.Stat(agent.ConfigPath()); err != nil {
		fmt.Println("config: none yet (defaults in use): run `gym setup` once")
	} else {
		fmt.Println("config:", agent.ConfigPath(), "(`gym config` shows every setting)")
	}
	if c := tui.DetectClipboard(); c.Name != "" {
		fmt.Println("clipboard (gym pick):", c.Name)
	} else {
		fmt.Println("clipboard (gym pick): none found: install wl-clipboard (Wayland) or xclip (X11)")
	}
	for _, b := range []string{"claude", "opencode", "codex", "sqlite3", "zstd"} {
		p, err := exec.LookPath(b)
		if err != nil {
			p = "not found"
			if b == "opencode" {
				p += " (install: npm i -g opencode-ai, or curl -fsSL https://opencode.ai/install | bash)"
			}
		}
		fmt.Printf("  %-9s %s\n", b, p)
	}
	n, _ := filepath.Glob(filepath.Join(paths.ClaudeProjects(), "*", "*.jsonl"))
	fmt.Printf("claude transcripts: %d in %s\n", len(n), paths.ClaudeProjects())
	if b, err := os.ReadFile(filepath.Join(paths.ClaudeHome(), "settings.json")); err != nil || !strings.Contains(string(b), "cleanupPeriodDays") {
		fmt.Println("  note: cleanupPeriodDays not set: Claude Code deletes transcripts older than 30 days")
	}
	if _, err := os.Stat(paths.OpencodeDB()); err == nil {
		oc, err := source.OpencodeSessions()
		if err != nil {
			fmt.Println("opencode db:", paths.OpencodeDB(), "unreadable:", err)
		} else {
			fmt.Printf("opencode sessions: %d in %s\n", len(oc), paths.OpencodeDB())
		}
	} else {
		fmt.Println("opencode db: none at", paths.OpencodeDB())
		if dbs, _ := filepath.Glob(filepath.Join(paths.OpencodeData(), "*.db")); len(dbs) > 0 {
			fmt.Println("  other databases there:", strings.Join(dbs, " "), "(point GYM_OPENCODE_DB at the right one)")
		}
		if st, err := os.Stat(filepath.Join(paths.OpencodeData(), "storage")); err == nil && st.IsDir() {
			fmt.Println("  found the older JSON storage layout (opencode ≤ 1.1): not read yet; export sessions with `opencode export <id> > s.json`")
		}
	}
	if cx, warns := source.CodexSessions(); len(cx) > 0 || len(warns) > 0 {
		z := "zstd found"
		if _, err := exec.LookPath("zstd"); err != nil {
			z = "zstd not found: sessions older than a week are compressed and need it (apt install zstd)"
		}
		fmt.Printf("codex sessions: %d in %s · %s\n", len(cx), filepath.Join(source.CodexHome(), "sessions"), z)
	} else {
		fmt.Println("codex sessions: none in", filepath.Join(source.CodexHome(), "sessions"))
	}
	if ents, err := os.ReadDir(source.ExportsDir()); err == nil {
		n, conv := 0, 0
		for _, e := range ents {
			p := filepath.Join(source.ExportsDir(), e.Name())
			if source.IsClaudeAIExport(p) {
				n++
				l, _ := source.ClaudeAIList(p)
				conv += len(l)
			}
		}
		fmt.Printf("claude.ai exports: %d in %s (%d conversations)\n", n, source.ExportsDir(), conv)
	} else {
		fmt.Printf("claude.ai exports: none (drop a Claude app data export .zip into %s)\n", source.ExportsDir())
	}
	for _, t := range install.Targets() {
		fmt.Printf("%-14s %-8s %s\n", t.Label, t.State(), t.Path)
	}
	cfg := agent.LoadConfig()
	r, err := agent.New(cfg, "", "", "")
	if err != nil {
		fmt.Println("agent: none usable:", err)
		return nil
	}
	model := cfg.Model
	if model == "" {
		model = "(the agent's default)"
	}
	fmt.Printf("agent: %s  model: %s  chunk %d bytes  merge passes %d  parallel %d\n", r.Name(), model, cfg.ChunkBytes, cfg.Passes, cfg.Parallel)
	if len(cfg.Launcher) > 0 && (r.Name() == "claude" || r.Name() == "opencode") {
		fmt.Printf("  started through the launcher: %s %s …\n", strings.Join(cfg.Launcher, " "), r.Name())
	}
	if r.Name() == "opencode" {
		ver, line, err := agent.OpencodeCommand(ctx, cfg)
		if err != nil {
			if setup := (*agent.SetupError)(nil); errors.As(err, &setup) && setup.Detail != "" {
				fmt.Printf("\n%s\nthis text is also in %s\n\n", setup.Detail, agent.DetailPath())
			}
			return err
		}
		fmt.Printf("  %s, agent \"gym\" without tools. gym deletes the session after each call.\n  the same call by hand:\n  %s < /path/to/prompt.md\n", strings.TrimSpace("opencode "+ver), line)
	}
	if *ping {
		reply, err := r.Run(ctx, `Reply with exactly this JSON and nothing else: {"ok":true}`)
		if err != nil {
			if agent.IsAuth(err) {
				return fmt.Errorf("ping failed: %w\nfix: %s", err, agent.LoginHint(r.Name()))
			}
			if agent.IsQuota(err) {
				return fmt.Errorf("ping failed: %w\nfix: %s", err, agent.QuotaHint(r.Name()))
			}
			return fmt.Errorf("ping failed: %w", err)
		}
		if _, err := agent.ExtractJSON(reply); err != nil {
			return fmt.Errorf("ping reply had no JSON: %s", source.Clip(reply, 200))
		}
		fmt.Println("ping: ok")
	}
	return nil
}
