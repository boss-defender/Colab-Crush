# crush-colab — status

Last updated: 2026-12-13

## 2026-12-13 — no provider login on a fresh run

A fresh `crush-colab` no longer opens upstream's provider sign-in
onboarding. `ui.New()` (`internal/ui/model/ui.go`) skips the
`uiOnboarding` state entirely: the TUI lands on the normal landing view
whether or not anything is configured, and a Colab server is connected
later from inside it (Ctrl+P → "Connect a Colab Server", or
`crush-colab model add <url>` from the shell). `run` still refuses to run
with no provider, but its error now points at `model add`. Nothing else
changed: `login`/`logout`, Ctrl+L models, and the project-initialize
prompt behave as before. Details and evidence:
`../progress/12-no-login-onboarding.md`. `./build.sh --test` green;
`bin/` rebuilt for linux/darwin/windows (amd64+arm64) plus `.gz` copies.
Live retest on a fresh tunnel later the same day also passed: chat
returned exactly `LIVE-OK` and a local bash-tool echo returned exactly
`TOOL-OK-123`.

**Third pass (this round) — read `../progress/10-final-pass.md` and
`../progress/11-audit.md`.** Every drill was re-run against the current binary
rather than trusted from the earlier notes. Three things came out of it:

1. **The offline tool tests were invalid.** crush's `bash` tool requires both
   `command` and `description`, and both mock harnesses sent only `command`, so
   every "tool use" test in the earlier passes was exercising a schema error.
   The harnesses are fixed and tool execution is now verified by a real side
   effect.
2. **An unbounded loop in every tool-less agent call** (`summarize`,
   `generateTitle`, `SideQuestion` — no tools, no `StopWhen`). A model that
   answers a tool-less request with a tool call put fantasy into an infinite
   step loop: one request reached **138,462 messages** and 69,230 requests in
   60 s without returning. `generateTitle` runs on every turn. Fixed, with a
   regression test that fails without the fix.
3. **Five audit findings**, each with a regression test: pruning deleted
   disabled servers (URL + API key loss), `llamaprops` could not read
   llama-server's own `/v1/models` shape (falling back to a `colab-model`
   placeholder), `servers.env` escaping was write-only so quoted values grew an
   escaping level per save, a quoted value containing ` KEY=` was split in
   half, and the escalation gate missed here-strings.

Both earlier passes' uncommitted work is committed; the tree is clean.

**Second pass.** Four adversarial audits of the fork's own changes (colab core,
agent/compaction/failover, TUI, upstream regressions + packaging) produced 24
real findings, all fixed — see `../progress/09-hardening.md`. Headlines:
joined continuation lines in `servers.env` no longer lose the URL, removing a
server no longer leaves its API key behind, the overflow -> compact -> retry
loop is bounded, a failed or empty summary no longer strands a turn, AUTO MODE
asks before destructive commands, FULL ACCESS cannot reach root through a shell
wrapper, `/connect` accepts a pasted URL, and `build.sh --test` actually runs
the tests.

## Where things are

- `crush-colab/` — the product (fork of charmbracelet/crush). Builds to
  `bin/crush-colab`.
  - `README.md` — user guide (this is the file to read first).
  - `build.sh` — build / cross-build / install / test.
  - `install.sh` — install to `~/.local/bin` without root.
- `work-status/` — this tracker, the design note, and the mock llama-server used
  for offline tests (`work-status/tools/mock_llama_server.py`).
- `.toolchain/go` — Go 1.27.4, matching `go.mod`.
- `.gomodcache`, `.gocache`, `.gopath` — build caches, all inside the project.

## Verified, not just written

Against the user's live Colab notebook
(`<live-tunnel>`,
`Qwen4-35B-A3B-AD-IQ2_XS`, build b12987):

- detection: model name, 98,304 context window, vision, tools, effort tiers
  `low/high/xhigh`, `off`, server slots = 1 — all from `/props` + `/v1/models`
- chat through crush's agent loop: `LIVE-OK`, `TUI-LIVE-OK`
- local tool use: `uname -s` and `echo` executed on the machine and reported
- TUI: onboarding offers "Colab 1 · Qwen4-…"; thinking block collapsed then
  expanded on demand (shows the model's reasoning); footer shows
  "via Colab 1 · … in 1m6s", 17.1K tokens of 96K
- /connect: opened from Ctrl+P, rows with status, pasted a URL, added it,
  got a clear "not answering" message, prune row appeared
- permission ladder in the TUI: AUTO MODE → FULL ACCESS → OKAY! with the right
  banner text
- orchestration: the model launched two subagents (`agent`/dispatch) against
  the Colab model, one report arrived and woke it, the sidebar listed the
  running subagent — with the single-slot server serving one at a time
- CLI: `model add`, `model list` (live status + context/effort/vision),
  `model rm --noconnect`
- built-in commands: `/commit`, `/review`, `/debug`, `/test`, `/plan`,
  `/refactor`, `/explain`, `/simplify`, `/docs`, `/security-review`,
  `/git-recover`, `/linux`, `/node`, `/python`, `/docker`, `/worktree`,
  `/verify` (verified in the command palette; a user command overrides one)
- context-overflow recovery: the mock tunnel returned a 400 "request exceeds
  the available context size"; the agent compacted and re-ran the turn, which
  finished with the model's answer instead of an error
- storage: `-D <dir>` put `crush.db`, logs and `.gitignore` in `<dir>` and left
  `<project>/.crush` empty; a TUI with `-D <dir> -c` restored the session
- failover scope: after moving A → B, `.crush/crush.json` named B while the
  global config still named A (another project is not moved)

Test suites: fork suite green (`go test ./...`), and equal to the pristine
upstream copy plus the new packages (`internal/colab`, `internal/llamaprops`,
plus the built-in command files). `go test -race` is green on the packages this
fork touches.

## Deliberate omissions / known limits

- **Worktree isolation is a command, not an enforced mode.** `/worktree`
  teaches the model the `git worktree` pattern and the rules; the agent tool
  does not force a worktree per writer, because changing its schema would
  invalidate the recorded VCR cassettes. On a single-slot Colab server parallel
  writes are rare anyway.
- **The deterministic pipeline is a command (`/verify`), not a workflow
  engine.** It encodes plan → build → adversarial verify as instructions, which
  matches the user's "automatic, only when suitable" clarification.
- **Client/server mode** (`CRUSH_CLIENT_SERVER`): `/connect` mutates the local
  config; in client-server mode the server would need a reload to see the new
  provider. The default in-process mode is unaffected. `/btw` does work there
  (it has an RPC).
- **`/btw` is not streamed.** The answer appears when the model finishes, in
  its own dialog.
- **`--cwd` lost its `-c` shorthand** so `-c` can mean continue, as requested.
  `--cwd` itself still works, and so does `crush-colab -c`.
- **Shift+Tab no longer stops at plan mode** (it cycles the permission ladder
  the user asked for). Plan mode is on Ctrl+P → "Plan Mode". YOLO and sysadmin
  remain, now at the permissive end of the same ladder.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `CRUSH_COLAB_SERVERS` | server list path (default `~/.config/crush-colab/servers.env`) |
| `CRUSH_COLAB_OFF` | disable the Colab layer |
| `CRUSH_COLAB_AUTO_CONTINUE` | `0` disables auto-continue after failover |
| `CRUSH_COLAB_LIVE_URL` | opt-in live probe for `go test ./internal/llamaprops -run Live` |

## Verified in this pass

- `./build.sh --test` -> 78 packages `ok`, exit 0 (the script used to never
  reach the tests).
- Offline TUI journeys: onboarding, chat, `/connect` paste + Ctrl+D
  confirmation + prune row, removing the server the session was on and
  continuing on a survivor, `/model` status rows, Shift+Tab ladder, `/btw`,
  `-c` / `--cwd`.
- Model switch in one chat compacts for the new model (4k-window mock:
  summary written, `SummaryMessageID` moved, counters reset), and the next
  message answers.
- Joined continuation line: `model add` no longer clobbers the URL.
- API keys absent from the endpoint cache.
- Live tunnel: detection verified (`Qwen4-35B-A3B-AD-IQ2_XS`, 192k, vision,
  efforts low/high/xhigh/off). A live chat turn is still outstanding: the
  shared notebook returned Cloudflare 524 on chat requests while another agent
  was using it, so the chat path is covered by the offline mocks for now.

## Final QA checklist

- [x] `go build ./...`
- [x] `go vet ./...` (one pre-existing upstream warning in `internal/csync`)
- [x] `gofmt -l` clean on the fork
- [x] full unit suite
- [x] cross-builds: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64
- [x] live chat, live tool use, live orchestration against a Colab tunnel
- [x] /connect, permission ladder, thinking collapse in the real TUI
- [x] `crush-colab -c` exercised in a TUI (history restored); `--cwd` still works
- [x] failover drill with two mock tunnels: killed A mid-answer, the session
      moved to B, compacted/noted, and the continuation reached B
- [x] `/connect` prune row: keyboard journey, offline server removed
- [x] `/model` shows `40ms · 96k` / `offline` on each Colab row
- [x] `/btw` answers without writing to the session
- [x] built-in commands appear in the palette and run (`/commit`, `/worktree`,
      `/verify`, …)
- [x] context-overflow 400 → compact → continue (mock tunnel)
- [x] `schema.json` regenerated; README merged into `README.md`
- [x] `go test -race` on colab, llamaprops, agent, ui/dialog, ui/model, app