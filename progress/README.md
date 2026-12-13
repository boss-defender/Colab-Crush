# crush-colab — project handoff

**Read this folder in order.** It is written so another AI agent (or a person)
can pick the project up without the conversation that produced it.

| File | What it covers |
| --- | --- |
| `01-done.md` | everything implemented, and how it is wired |
| `02-not-done.md` | what is missing, deliberately or not |
| `03-next-steps.md` | ordered work queue with acceptance criteria |
| `04-testing.md` | how to verify, offline and against a real Colab tunnel |
| `05-technical.md` | architecture, file map, data formats, request shapes |
| `06-requirements.md` | what the user asked for, in their words, with priorities |
| `07-verification.md` | evidence gathered: live runs, outputs, test results |
| `08-gotchas.md` | traps that will bite the next person |
| `09-hardening.md` | second pass: four adversarial audits and every fix |
| `10-final-pass.md` | **third pass: re-verification, the tool-less loop bug, the broken mocks** |
| `11-audit.md` | independent audit of the fork's own diff and what came of it |
| `12-no-login-onboarding.md` | fresh runs no longer force a provider sign-in; Colab is connected later via `/connect` |

## State in one paragraph

`crush-colab/` is a fork of charmbracelet/crush whose selected model can be
a **Google Colab llama-server behind a Cloudflare quick tunnel**. It works: it
was verified end to end against a live Colab notebook (chat, local shell tools,
subagents, thinking blocks, `/connect`, the permission ladder) and against two
mock tunnels (failover, prune, `/btw`, `-c`, `/model` status, context-overflow
recovery, built-in commands). The server list, probing, provider injection,
failover, 90% auto-compaction, context-overflow recovery, the Shift+Tab
permission ladder, side questions, the built-in command set and the storage
documentation are additions; everything else is upstream crush and must stay
that way.

**Read `10-final-pass.md` first if you are picking this up.** The third pass
re-verified everything from scratch and found that the earlier offline tool
tests were invalid (the mocks never sent a required parameter, so no tool ever
executed) and that every tool-less agent call — including the per-turn title
request — could loop forever against a model that answers with a tool call.
Both are fixed, with a regression test that fails without the fix.

## Where things are

```
/mnt/shared/All-Projects/new-colab-crush-cli-project/
├── next.txt                      # the user's original brief (read it)
├── claude-Orchestrating.txt      # the orchestration request
├── crush-main/                   # pristine upstream copy, read-only reference
├── crush-colab/              # THE PRODUCT (git repo, 7 commits)
│   ├── README.md                 # user-facing guide (read this first for usage)
│   ├── build.sh                  # build / cross-build / install / test
│   ├── install.sh                # install to ~/.local/bin, no root
│   ├── bin/                      # built binaries (gitignored)
│   └── internal/colab/           # the colab layer
├── work-status/                  # todo.md, design.md, STATUS.md, mock server
├── progress/                     # this handoff
├── .toolchain/go                 # Go 1.27.4 (matches go.mod)
└── .gomodcache .gocache .gopath  # build caches, all inside the project
```

`crush-colab` has a git history where the first commit is pristine upstream.
`git diff 13fe28b..HEAD` is exactly this project's changes; `git log --oneline`
tells the story.

## Golden rules (from the user)

1. **crush wins.** If a feature exists in crush, use crush's version. Never
   replace a crush behaviour with the old Python colab-cli's approach.
2. Work stays inside `/mnt/shared/All-Projects/new-colab-crush-cli-project/`.
   Outside it: read and analyse only.
3. Keep the upstream test suite green. A change that breaks it is not done.
4. The product is `crush-colab`, CLI only (no desktop), on any Linux distro and
   macOS.
5. "Before giving me final, make sure it's perfect and has no bugs."

## How to pick this up

```bash
cd /mnt/shared/All-Projects/new-colab-crush-cli-project/crush-colab
./build.sh                 # -> bin/crush-colab
./build.sh --test          # vet + unit tests
git log --oneline          # what has landed
```

Then read `03-next-steps.md`; everything in the original queue is done. The
only open items are the optional improvements at the bottom of that file, and
the honest limits in `02-not-done.md`.