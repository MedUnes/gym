# gym

gym reads your AI-agent sessions and shows what you worked on: the main areas, the time in each one, and the parts that the agent did for you. For each topic that you choose, it writes GYM.md: a short lab that you do by hand, without AI.

![gym: from a long session to a map of its topics and a GYM.md lab](docs/demo.gif)

The demo uses a scripted agent, so the scan takes seconds. `make demo` records it again from the real binary.

gym reads Claude Code, opencode and Codex CLI sessions from disk, and chats from a Claude app export. It reads the full history, including the parts before each compaction. Your agent of choice does the analysis. gym suggests labs, and you choose.

## Install

Linux and macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/MedUnes/gym/HEAD/install.sh | sh
```

The script downloads the binary for your system, checks its SHA-256 sum and installs it to `~/.local/bin`. Set `GYM_INSTALL_DIR` to install somewhere else. Set `GYM_VERSION=0.2.0` to install a specific version.

Windows: download `gym_windows_amd64.zip` or `gym_windows_arm64.zip` from the [releases](https://github.com/MedUnes/gym/releases) page. Put `gym.exe` in a folder on your `PATH`.

With Go 1.24 or later:

```bash
go install github.com/medunes/gym/cmd/gym@latest
```

To check that a release archive came from this repository's release workflow:

```bash
gh attestation verify gym_linux_amd64.tar.gz -R MedUnes/gym
```

## Start

```bash
gym setup          # choose the agent, the model and the scan window
gym doctor --ping  # check the sessions, the agent and one short prompt
gym                # open the interface
```

gym needs one of these to answer its prompts: a signed-in `claude` or `opencode` CLI, an OpenAI-compatible API, or you with any AI chat. To read opencode 1.2 or later, gym needs `sqlite3`. To read Codex sessions older than 7 days, it needs `zstd`.

Claude Code deletes transcripts after 30 days. To keep them, set `"cleanupPeriodDays": 3650` in `~/.claude/settings.json`.

## The interface

Run `gym` in a terminal.

| Screen | What it shows | Keys |
|---|---|---|
| Sessions | Every session that gym can read: date, type, title, size and scan state | `/` filter, space select, Enter open or plan, `i` import, `s` settings, `q` quit |
| Plan | Who answers the prompts, your focus, and the estimated calls and tokens | ↑↓ choose, `f` focus, Enter start, Esc back |
| Steps | Each agent call or paste, and each lab | Enter copy, paste or open, `a` let the agent finish, `r` write again, Esc back |
| Map | What you worked on, before gym writes a lab | ↑↓ move, space tick, Enter write the ticked labs, `f` focus, `o` open a lab, Esc back |
| GYM.md | The lab, rendered, with variants, hints and answers folded | Tab next folded part, Enter open it, Esc back |

The mouse wheel scrolls. Ctrl+Z suspends gym. gym keeps all progress on disk, so you can quit at any time.

Open a scanned session to see its map again. A scan from an older gym version also gets a map. Press `f` there to group its topics into areas.

With an agent, the steps run by themselves. Esc stops the agent and keeps the finished steps. If the agent refuses a call, for example when you are signed out or out of quota, the remaining steps wait for copy and paste.

By hand, press Enter on a step to copy its prompt. Paste the prompt into any AI chat and copy the whole reply. Press Enter again: gym checks the reply and accepts it or tells you what to fix. The clipboard tool can be `wl-copy`, `xclip`, `xsel` or `pbcopy`.

## The map

After a scan, gym shows the map and waits for you. It writes no lab before you press Enter.

| Part | Meaning |
|---|---|
| Main areas | One to four subjects that the session was about, each with its concepts |
| Other topics | Work outside the main areas |
| Share, time | The part of the scanned work, and the estimated time |
| Gap | High: the agent did most of the thinking. Low: you did. |
| Lab | Why gym suggests a lab: `main area`, `blind spot` or `your focus` |

The lines at the bottom describe the row at the cursor: the lab, when you worked on the topic, and who made the decisions.

gym ticks its suggestions, so Enter is enough. It takes the main areas first, because one lab on an area covers several concepts. One place goes to the blind spot: a topic with a gap that the other labs do not cover. A main area that you handle well gets a harder lab. Tick any other row to add it.

The time is an estimate from the message timestamps. Each message counts for the nearest topic, and a pause counts for five minutes at most. Without timestamps, gym counts messages.

A focus tells gym which topics you want, for example `raft, tls handshake`. Set it on the Plan screen, on the map, or with `gym scan --focus "raft, tls handshake"`. Topics that match get labs first, and the map still shows the rest. When the session has nothing on a topic, the map says so. A new focus on a finished scan repeats only the merge passes.

## Where gym finds sessions

| Source | Location | Notes |
|---|---|---|
| Claude Code | `~/.claude/projects/*/*.jsonl` | `CLAUDE_CONFIG_DIR` changes the location. |
| opencode 1.x | `~/.local/share/opencode/opencode.db` | gym reads the database with `sqlite3`. |
| opencode 2.x | the same database | gym reads each session with `opencode session export`. |
| Codex CLI | `~/.codex/sessions/**/rollout-*.jsonl` | `CODEX_HOME` changes the location. Older files are `.jsonl.zst`. |
| Claude app | `~/gym/exports/` | Use the data export from Settings, Privacy. Add it with `gym import` or `i`. |

gym reads only `conversations.json` from a Claude app export. When you edit a message or regenerate a reply, the chat forks. gym keeps the branch that you ended on. A newer export of the same chats replaces the older one.

## Agents

| Agent | Use |
|---|---|
| `claude` | The Claude Code CLI, called headless with `claude -p`. |
| `opencode` | `opencode run` with gym's own agent definition. The agent has no tools, so the model only reads the text it gets. |
| `api` | Any OpenAI-compatible endpoint, for example OpenRouter, vLLM, Ollama or LiteLLM. |
| `cmd` | Any command that reads the whole prompt on stdin and writes only the reply to stdout. A wrapper that starts `claude` or `opencode` does not do this: use `launcher`. |
| `manual` | You, with any AI chat, by copy and paste. |

launcher: if a wrapper starts your `claude` or `opencode`, run `gym config launcher wrapper`, then `gym config agent claude`. gym then runs `wrapper claude -p …` and keeps its own handling of that agent. A shell alias or function also works: gym runs it through your interactive shell. gym finds out how the wrapper passes arguments, for example with `--`. If it cannot, `gym doctor` shows each attempt with its output. You can then set the full command up to the agent's arguments, for example `gym config launcher "wrapper opencode run --"`.

opencode: gym deletes each call's session after the call, so your opencode history stays clean. gym keeps opencode's own system prompt, because OpenCode Zen free models refuse a replaced one. `gym doctor` prints the full command, ready to paste into a shell.

api: gym sends each prompt to `<api_base>/chat/completions`. The key comes from the environment variable named in `api_key_env`. gym never stores the key. A 401 stops the scan with a sign-in message. gym retries rate limits and server errors.

```bash
gym setup                 # agent: api, then the endpoint URL, the key variable and the model
export GYM_API_KEY=...
gym doctor --ping
```

## Without an agent

```bash
gym config agent manual
```

In the interface, use Enter to copy and paste, as described above. Without the interface, gym writes each prompt to `~/gym/scans/<id>/outbox/<key>.md`. Save each reply with the same name in `~/gym/scans/<id>/inbox/`. Then run `gym scan --resume --agent manual`. gym rejects a bad reply and writes `<key>.error.txt` next to it.

Each lab that you choose needs two more replies. gym writes them to `~/gym/work/<id>/outbox/author.md` and `polish.md`.

The prompts contain parts of your sessions. Paste them only into a service that may see that work.

## Inside an agent: /gym

`gym install` adds a `/gym` command to opencode and Claude Code. The agent then answers the same prompts, shows the map and asks which labs you want. gym applies the same checks and the same scoring as in headless mode.

## Commands

| Command | Does |
|---|---|
| `gym` | Opens the interface. Without a terminal, it asks yes or no for each suggested lab. |
| `gym scan [SRC...]` | Scans sessions, prints the map, then asks yes or no for each suggested lab. |
| `gym import EXPORT...` | Copies a Claude app export into `~/gym/exports`. |
| `gym sessions [EXPORT...]` | Lists the sessions that gym can read. |
| `gym status` | Lists scans, suggested labs and written labs. |
| `gym setup` | Sets the agent, the model and the scan window. |
| `gym config [KEY [VALUE]]` | Shows each setting and its source, or sets one. `default` removes a setting. |
| `gym doctor [--ping]` | Checks agents, session stores and the `/gym` command. |
| `gym install`, `gym uninstall` | Adds or removes the `/gym` command. |

`gym scan` flags change the settings for one run: `--since 14d`, `--agent A`, `--model M`, `--passes N`. `--focus "TOPICS"` names the topics that you want. `--resume` continues the latest scan, and `--resume DIR` continues a given scan. `--dry-run` shows the plan and calls no agent. Add `--show` to print the text that each call would get.

`SRC` is an opencode session id, a Claude Code session id, a `.jsonl` or `.jsonl.zst` file, an opencode export file, or a Claude app export. `export.zip#<uuid>` selects one chat.

## Settings

`gym config KEY VALUE` checks a value before it saves it. A flag overrides a setting for one run.

| Key | Default | Meaning |
|---|---|---|
| `agent` | first of `claude`, `opencode` on `PATH` | `claude`, `opencode`, `api`, `cmd` or `manual` |
| `model` | the agent's default | for example `opus`, or `provider/model` for opencode |
| `since` | `14d` | scan window when you name no sessions |
| `passes` | `3` | merge passes per scan |
| `parallel` | `3` | agent calls at the same time |
| `max_proposals` | `5` | most labs that gym suggests per scan |
| `chunk_bytes` | `90000` | transcript bytes per agent call |
| `max_chunks` | `300` | most agent calls per scan |
| `timeout_sec` | `900` | seconds per agent call |
| `command` | | for `cmd`: the command and its arguments |
| `launcher` | | a wrapper that starts `claude` or `opencode`, with its arguments. If it names the agent, gym does not add the name. |
| `api_base` | | for `api`: the endpoint URL |
| `api_model` | | for `api`: the model name |
| `api_key_env` | `GYM_API_KEY` | for `api`: the variable that holds the key |
| `api_max_tokens` | | for `api`: the token limit of a reply |

The settings file is `~/gym/config.json`. `GYM_HOME` moves all of gym's files. `GYM_OPENCODE_DB`, `OPENCODE_DATA`, `CLAUDE_CONFIG_DIR` and `CODEX_HOME` change where gym looks for sessions.

## How it works

1. Read. gym reads the sessions and numbers every message. It splits each session at its compactions and cuts the parts into chunks.
2. Extract. One agent call per chunk lists episodes: a concept, and how you took part. The evidence includes who brought the concept up, who decided, how you reacted to failures, and whether you checked the result.
3. Merge. By default, three separate passes group the episodes into skills, and the skills into main areas. gym trusts a skill only when at least half of the passes find it. A less certain skill stays on the map but does not change your mastery.
4. Score. gym computes the share, the time and the mastery of each topic, without a model. Mastery covers all scans. Active work raises it. Passive delegation lowers it. Deliberate delegation does not count as a gap.
5. Choose. gym shows the map with its suggestions, and you tick the labs that you want.
6. Write. One call writes a draft lab. The lab for an area needs most of the area's concepts in one task. A second call edits the draft with the [humanizer](https://github.com/blader/humanizer) skill by Siqi Chen. gym then checks the result and writes GYM.md to `~/gym/gyms/`.

gym keeps every prompt and every accepted reply under `~/gym/scans/<id>/`. You can resume a scan and audit each step. A new scan of the same session replaces its old evidence.

## The GYM.md format

A gym is a lab sheet: one realistic task in 4 to 7 steps, each with a check. Then a Done when list, and a review plan for today, +2 days, +1 week, +1 month and +3 months. Four variants, the hints and the answers are folded.

gym rejects a GYM.md that breaks these rules:

- It has every section and folded block.
- It contains no IP addresses, e-mail addresses or names from your sessions.
- It does not mention your sessions or your use of AI.
- It has at most about 450 words outside the folded parts and code.
- It follows the writing rules of Simplified Technical English: short sentences, one instruction per sentence.
- It has no em dashes, no bold and no stock chatbot phrases.

An agent gets one retry. By hand, gym tells you what to fix. `testdata/gym-sample.md` is the reference sheet.

## Privacy

Scans contain your prompts and command output. gym creates `~/gym/scans` with mode 0700. Nothing leaves your machine unless you copy it or an agent call sends it. Share only the GYM.md files.

## Limits

- The areas, the topics and the gap come from a model's reading of your session. The share and the time depend on them.
- gym reads Codex sessions and opencode 2.x storage as described by test fixtures. Compare the counts in `gym doctor` with your own sessions.
- The `api` agent is tested only against a local test endpoint.
- The tests do not run on Windows. CI builds and vets gym on Windows.

## Build and release

```bash
make test     # go vet and go test
make build    # bin/gym
make dist     # release archives and SHA256SUMS in dist/
make demo     # docs/demo.gif, needs python3 with pyte, pillow and fonttools
```

CI runs the tests on Linux and macOS and builds on Windows. A tag `vX.Y.Z` runs the release workflow. It tests, builds archives for Linux, macOS and Windows on amd64 and arm64, adds build provenance, and publishes a GitHub release.

## Licenses

Each release archive contains `THIRD_PARTY_NOTICES.txt` with the licenses of all bundled modules. gym embeds the humanizer skill by Siqi Chen under the MIT License. See `internal/prompts/humanizer.LICENSE`.
