package gymq

import (
	"os"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	in := "Given: a hello.\n```\nraw\n```\n\n1. Run this.\n```go\nst := r.TLS\n```\n   - Check: same value.\n2. Judge.\n```\n#  fp\n1  x\n```\n   - Check: done.\n\nRules: no AI help.\n```\nkept\n```\n"
	want := "Given: a hello.\n```\nraw\n```\n\n1. Run this.\n   ```go\n   st := r.TLS\n   ```\n   - Check: same value.\n2. Judge.\n   ```\n   #  fp\n   1  x\n   ```\n   - Check: done.\n\nRules: no AI help.\n```\nkept\n```\n"
	if got := Normalize(in); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	setup := "1. Save the config.\n```\ncat > a.conf <<'EOF'\nevents {}\nEOF\n```\n2. Start it.\n```\ndocker run x\n```\n\n## Task\n1. Write it.\n```\ncat > b <<EOF\nx\nEOF\n```\n   - Check: done.\n"
	if got := Normalize(setup); got != setup {
		t.Fatalf("must not change:\n%s", got)
	}

	s := sample(t)
	if Normalize(s) != s {
		t.Fatal("the sample must not change")
	}
	b, err := os.ReadFile("../../testdata/gym-sample.md")
	if err != nil || ValidateFinal(Normalize(string(b)), nil) != nil || !strings.Contains(Normalize(in), "   ```go") {
		t.Fatal("normalized text must stay valid")
	}
}
