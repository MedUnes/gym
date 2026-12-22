<<gym:author v4>>
Write GYM.md: a short lab sheet that an adult professional works through by hand, without AI,
to build one skill and keep it. The skill can be from any domain. Write in English unless the
background is clearly in another language.

Do not use any tools. Reply with the Markdown file only, starting with "# ".

## The skill
- Title: {{TITLE}}
- Goal: {{SENTENCE}}
- Domain: {{DOMAIN}}
- Level: {{LEVEL}}
- Shape: {{SHAPE}}
- Sub-steps that were hard: {{STUCK}}
- Concepts to cover: {{COVERS}}

## Background (for calibration only: never copy it, never refer to it)
{{EVIDENCE}}

## What the sheet must do
1. Give one realistic task in the same domain, smaller than real work, with its own invented
   system, data or case. The same mechanism must decide the outcome. No trivia, no quiz on names.
   When "Concepts to cover" names several concepts, design one task that cannot be solved without
   most of them. Do not write one separate step per concept.
2. The reader attempts first. The task must not name the key ideas or the answer. Hints and
   answers go only in the folded "Hints" and "Answers" blocks at the end.
3. Level:
   - standard: the task starts cold.
   - guided: add one "Given:" line or block that does part of the work. The reader does the
     decisive steps. Write "Given:" only before material the sheet actually contains.
   - stretch: the task adds one realistic complication.
4. Shape:
   - whole: one "## Task" with 4 to 7 numbered steps.
   - drills: "## Drills" with 2 to 4 drills of 10 to 20 minutes, each on one hard sub-step.
   - both: "## Task" and "## Drills" with 2 to 3 drills.
5. Every step has a "- Check:" sub-item with a result the reader can see or test alone. The
   check tests the property the step is about, not a side effect of it.
6. One step is a comparison: a flawed version to diagnose, or a second case to contrast.
7. Put setup that is not the skill (tools, a lab, test data) under "## Setup", done once in
   rep A and kept. Omit "## Setup" when nothing needs setting up. When some state does not
   survive a restart (running processes, sessions, keys loaded in memory), add a setup step
   that restores it for later reps.
8. Reps B to E are short, 20 to 45 minutes on the kept setup, and start with 5 minutes of recall
   on paper. Only a variant that truly needs a fresh build may take longer. Variant B is guided,
   C standard, D stretch, and E a confusable neighbour: it looks similar but needs a different
   approach.
9. Privacy: no names of people, companies, hosts, IP addresses, e-mail addresses, repositories
   or tickets from the background. Invent neutral names. For networks use 192.0.2.0/24,
   198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32, example.com and .test domains.
10. Everything needed is in the file or is a standard free tool of the domain.
11. Before you reply, work through the sheet as the reader would. Every command runs as written
    after the setup. Every state that a step or check names exists by then: if a step says
    "keep X blocked", something blocks X. Every check says how to see its result.

## How to write it
Write like a good lab manual, in the writing rules of Simplified Technical English:
- Steps are instructions: imperative, one instruction per sentence, at most 20 words.
- Other sentences have at most 25 words. Use active voice and simple tenses.
- Use the domain's exact technical terms. Prefer common words for everything else.
- At most 450 words outside the folded blocks and code. At most 1300 words in total, without code.
- Never mention the reader's past work, sessions, chats, AI tools or agents, or why this sheet
  exists.
- No chat phrases, no praise, no hype, no filler, no em dashes, no emoji, no bold, no
  rhetorical questions.

## Structure (keep these headings and labels exactly; replace everything in <angle brackets>)
# <what the reader does, at most 60 characters>
<one sentence: what the reader can do after this lab>
Time: <minutes> min · Needs: <tools, comma-separated>

## Setup
Do this once. Keep the files for later reps.
1. <setup step, with the exact command in a code block when there is one>

## Task
<the situation, 2 or 3 sentences>

Before you start, write one answer: <one question about the mechanism, never about the reader>

1. <instruction>
   - Check: <observable result>
2. <instruction>
   - Check: <observable result>

Rules: no AI help<, other constraints>.

## Done when
- [ ] <observable checkpoint; 3 to 6 of them>

## Reps
Do rep A today. Start each later rep with 5 minutes of recall on paper: <what to recall>.

| Rep | When | Time | Do |
|---|---|---|---|
| B | +2 days | <minutes> min | Variant B |
| C | +1 week | <minutes> min | Variant C |
| D | +1 month | <minutes> min | Variant D |
| E | +3 months | <minutes> min | Variant E |

A rep is done when every check passes. Redo a failed rep from the start, without the answers. Too easy: take the next harder variant. Too hard: take Variant B.

<details><summary>Variant B · guided · <minutes> min</summary>

<the changed task, 1 to 4 sentences>

Check: <observable result>
</details>

<details><summary>Variant C · standard · <minutes> min</summary>
<same form>
</details>

<details><summary>Variant D · stretch · <minutes> min</summary>
<same form>
</details>

<details><summary>Variant E · confusable neighbour · <minutes> min</summary>
<same form>
</details>

<details><summary>Hints</summary>

1. <one hint per step, numbered like the steps>
</details>

<details><summary>Answers</summary>

<exact answers where a step has one; key ideas, at most 5; common mistakes, at most 5; a
reference outline; one line per variant>
</details>
