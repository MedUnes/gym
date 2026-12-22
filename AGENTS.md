# AGENTS.md

gym turns AI-agent sessions into GYM.md labs. README.md describes what it does.

## Commands

- Test: `make test`, then `GOOS=windows go vet ./...`.
- Format: `gofmt -l .` must print nothing.
- Build: `make build`. Release archives: `make dist`.
- After a change to the interface, run `make demo` and look at the frames of `docs/demo.gif`.

## Rules the code does not show

- Write all user-facing text in Simplified Technical English. This covers README.md, CLI help, status lines and prompts.
- Instructions have at most 20 words. Other sentences have at most 25 words. Use active voice.
- Use no em dashes, no bold and no stock chatbot phrases. The checks in `internal/gymq/lint.go` find them.
- Write no code comments, except a short reason that the code cannot show. Write it in Simplified Technical English.
- A GYM.md never mentions the reader's sessions or AI use. Do not weaken `gymq.Validate`.
- `testdata/gym-sample.md` is the reference GYM.md. It must pass `gymq.ValidateFinal`. Check each fact before you change it.
- When you change the output that a prompt asks for, increase the version in its first line, for example `<<gym:author v4>>`. Change the validators and the sample in the same commit.
- Tests use fake agents written as POSIX shell scripts. A fake must answer like the real program: check its source or its output first. Tests never use the network or a real agent.
- Add a dependency only when the standard library and the Charm libraries cannot do the job.
- Scans hold user data. Send scan text only to the agent that the user configured.
- Before you report a change as done, run the tests and look at the output that you changed.
