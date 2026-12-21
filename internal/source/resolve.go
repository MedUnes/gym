package source

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/medunes/gym/internal/paths"
)

func claudeProjects() string { return paths.ClaudeProjects() }
func opencodeDB() string     { return paths.OpencodeDB() }

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func LoadAll(src string, withSubs bool, since time.Duration) ([]*Session, error) {
	if IsClaudeAIExport(src) {
		return LoadClaudeAI(src, since)
	}
	s, err := Load(src, withSubs)
	if err != nil {
		return nil, err
	}
	return []*Session{s}, nil
}

func Load(src string, withSubs bool) (*Session, error) {
	p := paths.Expand(src)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		if IsCodexRollout(p) {
			return LoadCodex(p)
		}
		if strings.HasSuffix(p, ".jsonl") {
			return LoadClaude(p, withSubs)
		}
		return LoadOpencodeExport(p)
	}
	if uuidRe.MatchString(src) {
		files, _ := filepath.Glob(filepath.Join(claudeProjects(), "*", src+".jsonl"))
		if len(files) == 0 {
			return nil, fmt.Errorf("Claude Code session %s not found under %s (deleted by cleanupPeriodDays?)", src, claudeProjects())
		}
		return LoadClaude(files[0], withSubs)
	}
	if strings.HasPrefix(src, "ses") {
		return LoadOpencode(src, withSubs)
	}
	return nil, fmt.Errorf("cannot resolve %q: expected ses_…, a Claude Code session uuid, a .jsonl file (Claude Code or Codex), an opencode export .json, or a Claude app export (.zip, folder or conversations.json)", src)
}

func (s *Session) Prepare() {
	all := len(s.Msgs) > 0
	for _, m := range s.Msgs {
		if m.TS == 0 {
			all = false
			break
		}
	}
	if all {
		sort.SliceStable(s.Msgs, func(i, j int) bool { return s.Msgs[i].TS < s.Msgs[j].TS })
	} else if len(s.Msgs) > 0 {
		s.Notes = append(s.Notes, "some messages lack timestamps: storage order kept, subagent messages appended")
		sort.SliceStable(s.Msgs, func(i, j int) bool { return !s.Msgs[i].Sub && s.Msgs[j].Sub })
	}
}
