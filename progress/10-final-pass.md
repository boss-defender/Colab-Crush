# Final pass (2026-12-07, round 3)

Third pass. The previous two passes claimed completion; this one re-verified
the product from scratch, found three real problems, fixed them, and re-ran
the end-to-end drills. **The headline finding is a production-grade bug that
made the existing verification worthless**: the offline mock harnesses were
broken, so every "tool use" test they claimed to have run was exercising an
error path.

## 1. The mock harnesses never executed a tool (fixed)

crush's `bash` tool requires **both** `command` and `description`
(`internal/agent/tools/bash.go:28-29`, no `omitempty`). Both mock harnesses
sent only `command`, so every call was rejected by schema validation before
anything ran, and the model got back:

```
missing required parameter: description        (is_error: true)
```

Consequence: `01-done.md` §"- verified live" and the offline tool tests in
`07-verification.md` were **not** testing tool execution. The agent loop
itself was fine (the error was fed back correctly), but nothing ever ran.

Fixed in `work-status/tools/mock_llama_server.py` and
`work-status/tools/scripted_mock.py`. Re-verified with a side effect:

```
scripted mock -> bash {"command": "touch /tmp/cc/BASH-RAN && uname -s"}
$ ls -la /tmp/cc/BASH-RAN
-rw-r--r-- 1 boss boss 0 ... /tmp/cc/BASH-RAN      # the file exists: it ran
```

## 2. Unbounded loop in every tool-less agent call (fixed)

**The bug.** `summarize`, `generateTitle` and `SideQuestion` each build a
`fantasy.NewAgent` and stream with **no tools and no `StopWhen`**
(`internal/agent/agent.go`). A model that answers a tool-less request with a
`tool_call` sends fantasy into its infinite step loop
(`fantasy@v0.48.3/agent.go:915`, `stepInputMessages := append(initialPrompt,
responseMessages...)` at :916, `shouldContinue` at :1763): each step appends an
assistant message plus a "tool not found" result — **two messages, forever**.

This is reachable on the servers this fork targets: a small or heavily
quantised Colab model does sometimes hallucinate a tool call when no tools were
offered. And `generateTitle` runs on **every turn**, so it is not confined to
compaction.

Measured, against `work-status/tools/misbehaving_mock.py` (a mock that always
answers with a tool call):

| | requests | largest request |
| --- | --- | --- |
| before | 69,230 in 60 s, never returned | **138,462 messages** |
| after | 11, returns in well under a second | 19 messages |

The persisted session stayed at 4–6 rows throughout, which is why this looked
like "the DB is fine" in earlier passes: the growth is fantasy's in-memory
`responseMessages`, never persisted.

`maxCompactionsPerTurn` did not bound it for two reasons: the cap lives in the
outer `shouldSummarize` handler, which is **never reached** because
`summarize()` never returns; and on the reachable failure path the
`summarizeErr != nil` switch case shadowed the cap check, while
`queueContinuation` did not increment `compactionDepth` at all.

**The fix** (`internal/agent/agent.go`):
- `stopOnToolCalls` — a `fantasy.StopCondition` that ends a tool-less agent the
  first time the model emits a tool call. Wired into all three call sites
  (`summarize`, `generateTitle`, `SideQuestion`). A well-behaved text answer is
  unaffected: the condition is false, so those loops end exactly as before.
- The compaction budget now bounds **both** continuation paths through a
  single `budgetSpent` guard, so a summarizer that keeps failing cannot
  re-queue the turn forever.

Regression test: `internal/agent/tool_less_loop_test.go`. Its
`TestToolCallOnlyModelDoesNotLoopForever` fails with
`Run never returned ... largest request=138462 messages` when the `StopWhen`
lines are removed, and passes in 0.01 s with them — that asymmetry is the
proof the test catches the real defect.

## 3. The round-2 hardening pass was never committed (fixed)

40 files, 1,523 insertions sat staged and unreviewed. They are committed now,
after the audit in `11-audit.md`.

## What was re-verified this pass, from scratch

Every item below was run against the **current** binary, not taken from the
earlier notes.

**Live Colab tunnel** (`https://davis-breach-male-introductory.trycloudflare.com`,
up during this pass — note the notebook is now at a 192k window, not the 96k in
`07-verification.md`):

```
model_alias = Qwen4-35B-A3B-AD-IQ2_XS    n_ctx = 196608    total_slots = 1
modalities.vision = true                 supports_tools = true
reasoning_effort_levels = [low, high, xhigh]   build = b12987-ef708d40d
```

- detection through the real parser: `live: model=Qwen4-35B-A3B-AD-IQ2_XS
  ctx=196608 vision=true tools=true thinking_off=true efforts=[low high xhigh]`
  (`TestLiveTunnel`, 0.20 s)
- `crush-colab model list` -> `ready · 1130ms / context 192k · max out 8k ·
  vision · effort low/high/xhigh/off`
- **live chat**: `crush-colab run --yolo "Say exactly: LIVE-E2E-OK"` -> `LIVE-E2E-OK`
- **live local tool use**: "run `uname -s` and `whoami`" -> `` `uname -s`: Linux ``
  / `` `whoami`: boss `` — tools ran on this machine, model ran in Colab

**Auto-compaction continues the turn** (`scripted_mock.py --rounds 6
--n-ctx 16000 --command "seq 1 4000"`): 11 requests, exit 0, final answer
`FINAL-AFTER-COMPACT`; the log shows the context compacted three times
(msgs 9 -> 5, 10 -> 5, 10 -> 5) and the turn carried on each time. This is the
user's "must not stop after compacting" requirement, exercised.

**Failover** (two mock tunnels, A on :18091 `--delay 45`, B on :18092; A killed
mid-request from the TUI):

```
ERROR  Provider Error
retry error: Post "http://127.0.0.1:18091/v1/chat/completions": dial tcp
127.0.0.1:18091: connect: connection refused

Your previous server (127.0.0.1:18091) stopped responding, so this session moved
to MockB (127.0.0.1:18092) and the conversation above was carried over to the
new model. Continue the task you were on from where it stopped. ...
mock reply from MockB
◇ MockB via Colab 2 · MockB
```

`crush.log`: `"Failing over to another Colab server","from":"...18091","to":"...18092"`.
Mock B logged exactly one chat completion — the continuation, not a replay.

**Storage** (the user's explicit rule): a plain `run` in `/tmp/.../proj` created
`proj/.crush/{crush.db,logs,.gitignore}` and nothing outside it; the same run
with `-D /tmp/.../store` put all of it under `store/` and left `proj/.crush`
absent.

**`-c` continuation**: turn 1 then `crush-colab -c run ...` continued the same
session (1 session row, context carried, the second turn's request held 8
messages).

**TUI** (tmux, 120x40): onboarding offered `Colab 1 · StoreA  ✓ Configured
41ms · 32k` first; a chat turn rendered with `◇ StoreA via Colab 1 · StoreA`;
Shift+Tab cycled `AUTO MODE` -> `FULL ACCESS` -> `OKAY!` with the expected
banner text; Ctrl+P -> `connect` opened the server dialog with the paste row,
the server row and `enter connect or use · esc exit · ctrl+d remove · ctrl+r
re-check`.

**CLI**: `model path`, `add` (auto-detected `MockA`), `add --name`,
`list` (status/context/effort/vision per row), `rm 2 --noconnect` (correctly
refused: "every configured server answered within 10s"), `rm --all`.

**Suite**: `go build ./...`, `gofmt` clean, `go vet` (only the pre-existing
upstream `internal/csync` warning), `go test -count=1 ./...` green.

## 4. The README was rewritten for release (fixed)

The README is the GitHub-facing document, and the old one omitted whole areas a
new user needs. It now covers: requirements and supported platforms; install
and where the notebook fits; the full `servers.env` key reference; what is
auto-detected (including that both the OpenAI `{"data":…}` and llama-server's
`{"models":…}` shapes are read); effort tiers; storage rules and how to ask the
agent to work in another directory; compacting and long-horizon behaviour;
failover; the permission ladder and what escalation detection actually covers;
orchestration; the tool surface; the TUI key map; a CLI reference taken from the
binary's own `--help` output rather than invented; environment variables; a
security section (a quick tunnel is **public** — put a bearer token in
`COLAB_AGENT_API_KEY`); troubleshooting; building; uninstall; and an honest
limitations list.

It also corrects two wrong claims in the previous README:

- **Ctrl+O** opens the message in `$EDITOR` (`internal/ui/model/keys.go:136`),
  it does not collapse a block. Expand/collapse is **Space**
  (`internal/ui/model/keys.go:293-295`).
- **Ctrl+Y** *toggles* YOLO; `-yy` is the CLI flag that allows dangerous
  commands.

The built-in command list was checked against `internal/commands/builtin/`
(all 18) and every anchor in the table of contents was verified to resolve.

## Final state

```
fa279c6 docs: rewrite the README as a complete user guide
dbb2856 fix: stop the unbounded tool-less agent loop, and four audit findings
6625eef fix: harden compaction, loops, permissions and server handling
5b2f13f fix: keep failover model changes scoped to the project
```

Working tree clean. `go build`, `gofmt`, `go vet` and `go test -count=1 ./...`
are green, and the binary plus the four cross-builds are rebuilt at HEAD so
`crush-colab --version` reports a real commit rather than `+dirty`.

## Still open

See `02-not-done.md` and `11-audit.md` §Suspected. Nothing there blocks the
user's stated goals; the one item worth a second look is the `/health`-based
failover trigger on a busy single-slot server.
