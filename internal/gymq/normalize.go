package gymq

import (
	"regexp"
	"strings"
)

var (
	rxNumbered = regexp.MustCompile(`^(\d+)\. `)
	rxHeredoc  = regexp.MustCompile(`<<-?\s*['"]?[A-Za-z_]+`)
)

func Normalize(md string) string {
	lines := strings.Split(md, "\n")
	indent := ""
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case rxNumbered.MatchString(l):
			indent = strings.Repeat(" ", len(rxNumbered.FindString(l)))
		case strings.HasPrefix(l, "```"):
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != "```" {
				end++
			}
			if end >= len(lines) {
				return strings.Join(lines, "\n")
			}
			next := end + 1
			for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
				next++
			}
			continues := next < len(lines) && strings.HasPrefix(lines[next], indent) && strings.TrimSpace(lines[next]) != ""
			// Keep a block with a heredoc at column 0. An indented terminator does not end a heredoc.
			if indent != "" && continues && !rxHeredoc.MatchString(strings.Join(lines[i:end], "\n")) {
				for j := i; j <= end; j++ {
					if lines[j] != "" {
						lines[j] = indent + lines[j]
					}
				}
			}
			i = end
		case l == "" || strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t"):

		default:
			indent = ""
		}
	}
	return strings.Join(lines, "\n")
}
