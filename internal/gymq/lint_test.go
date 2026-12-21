package gymq

import (
	"os"
	"strings"
	"testing"
)

func sample(t *testing.T) string {
	b, err := os.ReadFile("../../testdata/gym-sample.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSamplePasses(t *testing.T) {
	md := sample(t)
	if err := ValidateFinal(md, nil); err != nil {
		t.Fatalf("the sample must pass: %v", err)
	}
	visible := rxDetails.ReplaceAllString(rxFence.ReplaceAllString(md, "\n"), "\n")
	if n := words(visible); n > visibleTarget {
		t.Fatalf("the sample is over its own target: %d visible words", n)
	}
	for _, s := range sentences(rxTag.ReplaceAllString(rxFence.ReplaceAllString(md, "\n"), "\n")) {
		if n := words(s); n > sentenceTarget {
			t.Fatalf("the sample has a %d-word sentence: %q", n, s)
		}
	}
}

func TestLintCatches(t *testing.T) {
	md := sample(t)
	for bad, want := range map[string]string{
		"It's not just a parser — it's a workflow.": "em dash",
		"Here's the thing about GREASE.":            "stock phrase",
		"Let's delve into the handshake.":           "stock phrase",
		"This **matters**.":                         "bold",
		"When the server reads the first record it can see the cipher suites and the extensions and the supported groups and the versions and the key shares and the signature algorithms that the client offers in its first flight today.": "sentence of",
	} {
		got := strings.Join(Lint(strings.Replace(md, "## Done when", bad+"\n\n## Done when", 1)), "; ")
		if !strings.Contains(got, want) {
			t.Fatalf("%q: want %q in %q", bad, want, got)
		}
	}
	long := strings.Replace(md, "## Done when", strings.Repeat("Read the record header before the body. ", 40)+"\n\n## Done when", 1)
	if got := strings.Join(Lint(long), "; "); !strings.Contains(got, "too long") {
		t.Fatalf("length: %q", got)
	}

	ok := strings.Replace(md, "## Done when", "Run `grep -- 'not just' notes.txt` and unlock the mutex.\n\n## Done when", 1)
	if errs := Lint(ok); len(errs) > 0 {
		t.Fatalf("false positive: %v", errs)
	}
}
