package gymq

import (
	"strings"
	"testing"
)

const sheet = `# Notice periods
Work out the valid notice period for a tenancy.
Time: 30 min · Needs: pen and paper

## Task
A tenant got one month's notice under a contract that says two weeks.

Before you start, write one answer: which rule wins when contract and statute disagree?

1. Find the statutory minimum.
   Check: you can cite it.

Rules: no AI help.

## Done when
- [ ] You named the valid period.

## Reps
Do rep A today.

<details><summary>Variant B · guided · 20 min</summary>b</details>
<details><summary>Hints</summary>h</details>
<details><summary>Answers</summary>r</details>`

func TestValidateVoice(t *testing.T) {
	if err := Validate(sheet, nil); err != nil {
		t.Fatalf("a plain sheet passes: %v", err)
	}
	for _, bad := range []string{
		"Why: You let the agent work out the notice period.\n",
		"Already worked for you:\n",
		"Rules: no AI help; do not reuse the original work.\n",
		"This comes from your sessions last week.\n",
		"In your chats you delegated the parsing.\n",
	} {
		md := strings.Replace(sheet, "## Done when", bad+"\n## Done when", 1)
		if err := Validate(md, nil); err == nil || !strings.Contains(err.Error(), "reader's past work") {
			t.Fatalf("must reject %q: %v", bad, err)
		}
	}
	for _, ok := range []string{
		"The client sends its User-Agent; the agent string is a claim.\n",
		"The parent zone delegated the subzone to its own name servers.\n",
		"Why does the server pick this cipher?\n",
	} {
		md := strings.Replace(sheet, "## Done when", ok+"\n## Done when", 1)
		if err := Validate(md, nil); err != nil {
			t.Fatalf("must accept %q: %v", ok, err)
		}
	}
}
