package inbox

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/medunes/gym/internal/paths"
)

const readme = `# gym outbox

Each .md file here is one prompt. For each one:

1. Paste the whole file into any capable LLM chat or tool (no tools or web access needed).
2. Save the complete reply as a file with the SAME name in the inbox folder:
     %s
   (.md, .txt or .json all work; extra text around the answer is fine.)
3. Run:  %s

gym validates every reply. A rejected reply stays in the inbox with a <name>.error.txt
next to it explaining what to fix.

Privacy: these prompts contain excerpts of your work sessions. Only paste them into a
service you are allowed to share that work with.
`

func Dirs(dir string) (string, string, error) {
	out, in := filepath.Join(dir, "outbox"), filepath.Join(dir, "inbox")
	for _, d := range []string{out, in} {
		if err := paths.MkPrivate(d); err != nil {
			return "", "", err
		}
	}
	return out, in, nil
}

func WriteReadme(out, in, resume string) error {
	return os.WriteFile(filepath.Join(out, "README.md"), []byte(fmt.Sprintf(readme, in, resume)), 0o600)
}

func keyOf(name string) string {
	for _, ext := range []string{".md", ".txt", ".json"} {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}

func Import(in string, w io.Writer, submit func(key string, raw []byte) error) int {
	ents, err := os.ReadDir(in)
	if err != nil {
		return 0
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	n := 0
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || strings.HasSuffix(name, ".error.txt") || strings.HasPrefix(name, ".") {
			continue
		}
		key := keyOf(name)
		raw, err := os.ReadFile(filepath.Join(in, name))
		if err != nil {
			continue
		}
		errFile := filepath.Join(in, key+".error.txt")
		if err := submit(key, raw); err != nil {
			_ = os.WriteFile(errFile, []byte(err.Error()+"\n"), 0o600)
			fmt.Fprintf(w, "inbox %s rejected: %v\n", name, err)
			continue
		}
		_ = os.Remove(filepath.Join(in, name))
		_ = os.Remove(errFile)
		n++
	}
	if n > 0 {
		fmt.Fprintf(w, "imported %d repl%s from %s\n", n, map[bool]string{true: "y", false: "ies"}[n == 1], in)
	}
	return n
}
