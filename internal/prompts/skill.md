---
name: gym
description: Turn the user's past AI-agent sessions into GYM.md practice sets for the skills they delegated without learning. Use only when the user runs /gym or asks for a gym from their sessions.
---

# /gym: run the gym pipeline from inside this agent session

The `gym` binary does all deterministic work (reading sessions from disk, chunking, scoring,
writing files). In this mode YOU answer its prompts instead of a headless agent. The prompts
and validation are identical to `gym scan`, so the result is the same.

Rules:
- Never read session transcripts or gym's scan directories yourself. Only read the prompt files
  gym tells you to read, and answer exactly what each prompt asks.
- Answer each prompt in a fresh context if you can: give each prompt file to its own subagent
  (Task tool or equivalent) with the instruction "Read <file>, follow it exactly, and reply with
  the answer only". If you have no subagents, answer them one at a time.
- Do not ask the user anything except the final yes/no on each suggested lab.

## Steps
1. Start a scan in manual mode (pass through any sources or --since the user gave):
   `gym scan --agent manual [--since 14d | SRC...] [--focus "topics that the user named"]`
   It prints the scan directory and PENDING lines: `PENDING <key> <scan-dir>/outbox/<key>.md`.
2. For every PENDING line: get the answer to that prompt file and write the complete answer to
   `<scan-dir>/inbox/<key>.md` (same name, inbox instead of outbox).
3. Run `gym scan --resume <scan-dir> --agent manual`. It imports and validates the inbox. A rejected
   answer stays in the inbox with `<key>.error.txt` next to it: fix that answer and repeat. Repeat
   steps 2 and 3 until it prints proposals instead of PENDING lines.
4. It also prints a chart of what the user worked on: areas, topics, time and gaps. Show the chart
   in a code block and the suggested labs exactly as printed. Ask yes or no for each lab. If the
   user names other topics, run `gym scan --resume <scan-dir> --agent manual --focus "<topics>"`
   and go on from step 2.
5. For each "no": `gym reject <id>`.
   For each "yes": `gym accept <id> --agent manual`. It prints `PENDING draft <work-dir>/outbox/author.md`;
   answer it, write the answer to `<work-dir>/inbox/author.md`, then run `gym accept <id> --agent manual`
   again. It prints `PENDING polish <work-dir>/outbox/polish.md`: the humanizer pass over your
   draft. Answer it into `<work-dir>/inbox/polish.md` and run the same command once more. It
   validates the result, writes GYM.md and prints its path.
6. Tell the user where the GYM.md files are. Nothing else.

{{ARGS}}
