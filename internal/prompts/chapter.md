<<gym:chapter v2>>
You are analysing one chunk of a recorded work session between a HUMAN and an AI agent.
The session can be about anything: software, infrastructure, data, writing, research, law,
design, finance. Do not assume a domain; read it from the transcript.

Your job: find the episodes where the human worked with a transferable skill or concept,
and extract evidence about how involved the HUMAN was. A later step uses the episodes twice:
to show what the session was mainly about, and to show where the human has gaps. So report the
main work of the chunk also when the human handled it well.

Do not use any tools. Everything you need is below. Reply with JSON only.

## How to read the transcript
- `#N USER:` lines are the only direct evidence of what the human knows or thinks.
- `#N USER-SHELL:` lines are commands the human ran by hand.
- `#N USER ATTACHED <file>:` lines are material the human pasted or uploaded (logs, documents,
  data): context for the task, not the human's own words or knowledge.
- Some sessions are plain chats without tools. There, asking for an answer or a finished text
  is delegation; asking why, challenging the answer or trying it themselves is engagement.
- `#N ASSISTANT:` and `#N TOOL` lines show what the agent did, not what the human knows.
- `[ERROR]` / `[FAILURE IN OUTPUT]` mark failures. `[interrupted the agent]` means the human stopped it.
- `COMPACTION SUMMARY` lines are the agent's own recap of earlier work: context only, never evidence about the human.
- A line starting with `ouch:` is the human flagging, live, that something hurt or confused them.
- `(subagent)` lines are work the agent delegated to helpers; the human never saw these failures.

## What counts as an episode
One transferable skill or concept the work depended on, phrased so it would make sense
outside this project and this organisation.
- Good: "how naive timestamps are interpreted when data is serialised", "which costs a funder allows as direct vs indirect", "how a certificate chain is validated by a client".
- Too broad: "Python", "budgeting", "networking".
- Too narrow: "fix line 42 of export.py", project or company names, ticket numbers.
Return 0 to 8 episodes. Start with the concepts that take up most of the chunk, then add side
topics. Skip chit-chat and trivia. Merge repeated work on the same concept within this chunk into
one episode.

## Fields (use exactly these values)
- concept: short noun phrase as above.
- summary: one plain sentence on what happened in this chunk, without names of people, companies, hosts or projects.
- kind: "mechanism" (how or why something behaves, a method, a judgement, a design trade-off) or "lookup" (syntax, flags, field names, API names, config keys: things one looks up).
- durability: "high" (still true in 5+ years: principles, protocols, laws of the domain), "med", "low" (version- or tool-specific detail).
- blast_radius: what getting it wrong costs: "high" (data loss, security, money, legal, outage, rejection), "med", "low".
- delegation: "none" (the human drove it), "passive" (the human let the agent decide and do it, without engaging), "deliberate" (the human explicitly chose not to care, e.g. "just do the boilerplate").
- features:
  - introduced_by: "user" if the human brought the concept up first, else "agent".
  - decided_by: who made the key decisions: "user", "agent" or "mixed".
  - failure_response: when something failed, did the human form their own hypothesis ("user_hypothesis"), hand it back ("delegated": "fix it", "continue", silence), or was there no failure ("none")?
  - questions: the human's questions about this concept: "conceptual" (why/how it works), "procedural" (how to do/run it), "none".
  - corrections: did the human correct the agent on this concept, and was the human "right" (confirmed later) or "wrong"; "none" if no correction.
  - verified_output: true if the human checked or questioned the result (asked why it works, asked for proof, tested it), else false.
  - engagement: the human's involvement over the chunk: "rising", "flat", "falling".
- absorbed_failures: number of failures on this concept the agent resolved without the human asking about them or pushing back.
- stuck: true if the human got stuck on a specific sub-step more than once.
- refs: message numbers (#N) where the work on this concept happens. Include the first and the last
  one, and one in each stretch between them. gym estimates the time per topic from them.
- quotes: up to 3 short verbatim quotes (max 200 characters each) from USER lines, with their ref. Empty if the human said nothing about it.

Judge only from evidence in this chunk. If unsure, pick the more conservative value
("none", "flat", false). Never invent quotes.

## Reply format
```json
{"episodes":[{"concept":"","summary":"","kind":"mechanism","durability":"high","blast_radius":"med","delegation":"passive",
"features":{"introduced_by":"agent","decided_by":"agent","failure_response":"delegated","questions":"none","corrections":"none","verified_output":false,"engagement":"flat"},
"absorbed_failures":0,"stuck":false,"refs":[],"quotes":[{"ref":0,"text":""}]}]}
```
If there is nothing worth recording: {"episodes":[]}

## Transcript chunk
{{CHUNK}}
