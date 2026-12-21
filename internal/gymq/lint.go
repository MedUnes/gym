package gymq

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// The prompts ask for the targets. The lint rejects only clear overshoots.
	visibleTarget, visibleMax   = 450, 550
	totalTarget, totalMax       = 1300, 1600
	sentenceTarget, sentenceMax = 25, 32
)

var (
	rxFence   = regexp.MustCompile("(?s)```.*?```")
	rxDetails = regexp.MustCompile(`(?s)<details>.*?</details>`)
	rxInline  = regexp.MustCompile("`[^`\n]*`")
	rxTag     = regexp.MustCompile(`</?(details|summary)>`)
	rxWord    = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}'’.+/_-]*`)
	rxListTag = regexp.MustCompile(`^(\d+\.|[-*]( \[[ x]\])?)\s+`)

	rxStock = regexp.MustCompile(`(?i)\b(let's|here's|here is what|great question|i hope (this|that)|feel free|delve|tapestry|testament to|not just|it(?:'s| is) (?:important|worth) (?:to note|noting)|key (?:insight|takeaway)s?|deep dive|seamless(?:ly)?|game[- ]changer|in conclusion|in summary)\b`)
)

func words(s string) int {
	return len(rxWord.FindAllString(rxInline.ReplaceAllString(s, " x "), -1))
}

func sentences(prose string) []string {
	var out []string
	for _, line := range strings.Split(prose, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "|") || strings.HasPrefix(l, "<") {
			continue
		}
		l = rxListTag.ReplaceAllString(l, "")
		l = rxInline.ReplaceAllString(l, "x")
		var cur []string
		for _, w := range strings.Fields(l) {
			cur = append(cur, w)
			if strings.HasSuffix(w, ".") || strings.HasSuffix(w, "?") || strings.HasSuffix(w, "!") || strings.HasSuffix(w, ":") && len(cur) > 3 {
				out = append(out, strings.Join(cur, " "))
				cur = nil
			}
		}
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
		}
	}
	return out
}

func Lint(md string) []string {
	var errs []string
	prose := rxTag.ReplaceAllString(rxFence.ReplaceAllString(md, "\n"), "\n")
	visible := rxFence.ReplaceAllString(md, "\n")
	visible = rxDetails.ReplaceAllString(visible, "\n")
	if n := words(visible); n > visibleMax {
		errs = append(errs, fmt.Sprintf("too long: %d words outside the folded blocks and code (at most %d)", n, visibleTarget))
	}
	if n := words(prose); n > totalMax {
		errs = append(errs, fmt.Sprintf("too long: %d words in total without code (at most %d)", n, totalTarget))
	}
	long := 0
	for _, s := range sentences(prose) {
		if n := words(s); n > sentenceMax {
			if long < 3 {
				f := strings.Fields(s)
				errs = append(errs, fmt.Sprintf("sentence of %d words, at most 20 in steps and %d elsewhere: %q", n, sentenceTarget, strings.Join(f[:min(8, len(f))], " ")+" …"))
			}
			long++
		}
	}
	if long > 3 {
		errs = append(errs, fmt.Sprintf("%d more long sentences", long-3))
	}
	plain := rxInline.ReplaceAllString(prose, " ")
	if strings.Contains(plain, "—") {
		errs = append(errs, "em dash outside code: use a comma, a colon or two sentences")
	}
	seen := map[string]bool{}
	for _, m := range rxStock.FindAllString(plain, -1) {
		if k := strings.ToLower(m); !seen[k] {
			seen[k] = true
			errs = append(errs, fmt.Sprintf("stock phrase %q: say it plainly", m))
		}
	}
	if strings.Contains(plain, "**") {
		errs = append(errs, "bold text: use plain text")
	}
	return errs
}
