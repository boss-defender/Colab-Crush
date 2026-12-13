# crush-colab — Master TODO

Project: turn `charmbracelet/crush` (Go, TUI agentic CLI) into **crush-colab**:
a CLI whose main model runs on **Google Colab** (llama.cpp `llama-server` on a
T4 GPU), exposed to the internet through a **Cloudflare quick tunnel**
(`https://*.trycloudflare.com`, OpenAI-compatible `/v1/chat/completions`),
while all *tools* (files, shell, web, LSP…) run locally on any Linux distro /
macOS.

Source of truth for requirements:
- `../next.txt` (this project)
- `/mnt/shared/All-Projects/Github_Projects/Series-C/Colab_New/todo.txt`
- `/mnt/shared/All-Projects/Github_Projects/Series-C/Colab_New/update.txt`
- Old, abandoned Python implementation (read-only reference):
  `/mnt/shared/All-Projects/Github_Projects/Series-C/Colab_New/CLI/`

Layout (everything inside project dir):
- `crush-colab/`      → the product (crush source, modified) shipping as `crush-colab`
- `work-status/`          → tracking docs, this todo, test logs, patches
- `.toolchain/go`         → Go 1.27.4 (matches go.mod)
- `.gomodcache/.gocache/.gopath` → project-local build caches (nothing leaks outside)

Status legend: [ ] todo · [~] in progress · [x] done · [!] blocked

---

## Phase 0 — Setup & recon
- [x] Go 1.27.4 toolchain downloaded into project dir
- [x] `crush-colab/` created from `crush-main/`
- [x] Baseline `go build` green (verifies toolchain + deps)
- [x] Recon: provider/model config, effort levels, context window, vision
- [x] Recon: TUI — collapse/expand, keys, queue, mouse
- [x] Recon: sessions, compaction, failover, persistence
- [x] Recon: old colab-cli + Colab notebook protocol (exact probe fields)

## Phase 1 — Connectivity core (the actual "colab" part)
- [x] Cloudflare tunnel URL → OpenAI-compatible provider: connect + stream + tools
      (verified live: chat + two shell tool calls on a real T4 notebook)
- [x] Server registry file, user-editable, up to 10 blocks
      `<config>/crush-colab/servers.env` (dotenv-style), auto-created
- [x] Auto-detect model name / context window / max output / effort tiers /
      vision support from `/props` + `/v1/models` (verified live: 96k ctx,
      vision, efforts low/high/xhigh, build b12987)
- [x] Reachability probe (parallel, cached, TTL, never blocks the UI)
- [x] CLI subcommands: `crush-colab model list|add|rm [--all|--noconnect]|edit|path|import`
- [x] Provider injection into crush's own config (works on load *and* reload)
- [x] Enricher so `type: colab` is a first-class provider type
- [x] In-chat `/connect` — servers with status, paste-URL box, add, remove,
      prune offline, re-check (verified in the TUI)
- [x] `/model` — crush's own picker lists every server ("Colab N · model")
- [x] `/effort` — crush's picker shows exactly the tiers the server reports
      (plus `off` when the template can disable thinking)

## Phase 2 — Robustness / long-horizon agentic use
- [x] Auto-compact when context ≥ 90% (with a floor for small windows)
- [x] Model/URL switch mid-session → compact when the new window cannot hold it
- [x] Auto-fallback: 60 s silence → probe others → switch to a confirmed live
      server → compact → continue (unit tested and drilled with two mock
      tunnels; project-scoped so another project's default is untouched)
- [x] `crush-colab -c` resumes the previous session with full history
- [x] Queued messages (crush's own), ESC to interrupt, Ctrl+C to quit
- [x] Storage: session DB/logs/context stay in `<working-dir>/.crush/`;
      `--data-dir`/`-D` relocates them; `/storage` explains it to the model

## Phase 3 — UX / parity with Claude Code & opencode
- [x] Shift+Tab cycles ask-every-time → auto → full access (not root), and
      works while the agent is busy (verified in the TUI)
- [x] Ctrl+P command palette (crush's own; now includes /connect and modes)
- [x] Collapsible thinking / tool calls / command output — click or Space to
      expand only that block (crush's own; verified live)
- [x] `/btw` — one-shot side answer in its own dialog, no tools, not persisted
      (verified in the TUI)
- [x] Skills / custom commands / MCP / hooks: crush's own, unchanged
- [x] Built-in commands (18) for the colab-cli skill set plus worktree/verify/storage
- [x] Model identifies itself by name (system prompt prefix per server)
- [x] Web search + web fetch (crush's tools; available through the tunnel)
- [x] Theme: crush's own (charmtone-panther default)

## Phase 4 — Orchestration (from claude-Orchestrating.txt)
crush already ships: `agent` (sync fan-out, 5 concurrent), `agent_dispatch`
(background subagent), `agent_send`, `agent_stop`, `agent_status`, per-subagent
model overrides, automatic parallel tool calls. Compared with Claude Code:
- [x] Audit: crush's orchestration is already automatic and model-driven; it
      lacks nothing essential for fan-out, follow-up and background reports
- [x] Worktree isolation for write subagents — shipped as the `/worktree`
      built-in command: it teaches the model to create `git worktree`s inside
      the workspace, brief each writer with its own checkout, review the
      branches and merge. This keeps the agent tool schema (and its VCR
      cassettes) unchanged.
- [x] Colab-aware concurrency guard: subagent requests are capped by the
      server's real slot count from /props (single-slot T4 -> one at a time)
- [x] Prompt guidance: shipped as built-in commands (`/worktree`, `/verify`)
      instead of editing the coder prompt, which would break the VCR-backed
      coder test
- [x] Result aggregation: crush's own (reports wake the parent turn)
- [x] Deterministic pipeline skill (plan -> build -> adversarial verify) —
      shipped as the `/verify` built-in command

## Phase 5 — Distribution & polish
- [x] Rename the command to `crush-colab` (crush's theme kept)
- [x] Portable: pure Go, CGO off, no distro assumptions; build.sh cross-compiles
      linux+macOS amd64/arm64
- [x] README + install script (no root; ~/.local/bin)
- [x] Final QA sweep: full suite green, live end-to-end done, cross-builds done
- [x] Failover drill with two tunnels, live `-c`, schema.json regeneration,
      README merge, `/connect` prune journey, `/model` status, `/btw`
- [x] Context-overflow recovery: a request rejected by the server for being too
      large is compacted and re-queued instead of ending the turn
- [x] Built-in commands (18): commit, review, debug, test, plan, refactor,
      explain, simplify, docs, security-review, git-recover, linux, node,
      python, docker, worktree, verify, storage

## Phase 6 — Hardening pass (2026-12-07, round 2)
Four independent adversarial audits (colab core, agent/compaction/failover, TUI,
upstream regressions + packaging), then a fix for every real finding. Details in
`../progress/09-hardening.md`.
- [x] servers.env edit is segment-aware: joined continuation lines no longer
      lose the URL; removal clears every managed key (no token reuse)
- [x] API keys are not written to the probe cache (`json:"-"`)
- [x] Loop bounds: overflow retry cap (2), attachments dropped on retry,
      per-turn compaction cap (4), empty summary rejected, summarize failure
      keeps the turn alive, repeat-tool-call detection ignores changing output
- [x] Summary prompt says finished work is a record, not a task list
- [x] AUTO MODE asks before destructive commands (rm/mv/dd/chmod/kill/git clean)
- [x] FULL ACCESS escalation check recurses into sh -c, eval, $(), `` ` ``,
      find -exec, wrappers (timeout/nice/env) and `\sudo`
- [x] RequiresRoot propagated to the request, event and client conversion
- [x] model rm --noconnect --wait 0 probes before removing
- [x] COLAB_AGENT_DISABLED is honoured by probing, registration, listing and prune
- [x] Removed servers are unregistered; selection and session pin are repaired
- [x] Refresh never mutates a published config (writes go through the store)
- [x] Probe results (reachable or not) are reused within the TTL;
      CRUSH_COLAB_PROBE_TIMEOUT is honoured
- [x] /connect accepts bracketed paste; Ctrl+D confirms; a row is selected on
      open; dismissed dialogs are not resurrected by late results
- [x] agent_dispatch goes through the slot gate; failover cancels detached
      subagents pinned to the dead server
- [x] build.sh: --test actually runs tests, --install works on macOS, caches
      stay in ./.build, OS-aware toolchain hint
- [x] Help/examples say crush-colab; -c means continue, -C is --cwd
- [x] shellconfig accepts option default-mode auto|full; crush_info reports them
- [x] Verified: build.sh --test green (78 pkgs), offline TUI journeys, live
      tunnel detection

---

## Phase 7 — Third pass (2026-12-08): re-verify, then fix what it found
Details in `../progress/10-final-pass.md` and `../progress/11-audit.md`.
- [x] Repair the mock harnesses — both omitted the required `description`, so
      no earlier offline test had ever executed a tool
- [x] Verify tool execution by side effect (`touch` really ran)
- [x] Fix the unbounded tool-less agent loop (`summarize`, `generateTitle`,
      `SideQuestion` streamed with no tools and no `StopWhen`); bound both
      compaction continuation paths; regression test fails without the fix
- [x] Fix prune deleting disabled servers (URL + API key loss)
- [x] Fix `llamaprops` reading llama-server's `{"models":[…]}` shape and a bare
      array (the placeholder `colab-model` no longer leaks)
- [x] Fix `servers.env` quoting: unescape on read, respect quotes when splitting
- [x] Fix the escalation gate missing here-strings
- [x] Commit both earlier passes' uncommitted work; format the tree
- [x] Re-run every drill against the current binary: live chat, live tool use,
      mid-turn compaction continuation, two-tunnel failover, storage rules,
      `-c`, TUI onboarding / permission ladder, `/connect`, `model add|list|rm`
- [x] `go build`, `gofmt`, `go vet`, `go test -count=1 ./...` all green;
      cross-builds for linux/darwin amd64+arm64

---

## Phase 8 — No provider login on a fresh run (2026-12-13)
Details in `../progress/12-no-login-onboarding.md`.
- [x] Remove the forced provider sign-in onboarding from `ui.New()`: a fresh
      install lands in the normal TUI instead of the models/sign-in dialog
- [x] Connect to Google Colab later from the landing view (Ctrl+P →
      "Connect a Colab Server") or with `model add`; both verified
- [x] `run` no-provider error points at `model add`, not interactive setup
- [x] `./build.sh --test` green; `bin/` rebuilt for all platforms (+ `.gz`)
- [x] Live retest on a fresh tunnel: chat `LIVE-OK`, bash tool `TOOL-OK-123`

---

## Open questions for the user
- (none blocking)

## Known, not fixed (deliberate)
- The failover watchdog keys off `/health` alone. On a busy single-slot server
  a non-200 `/health` during a long generation could cancel a healthy turn.
  Unverified — see `../progress/11-audit.md` §Suspected.
- `--cwd` lost its `-c` shorthand so `-c` can mean "continue", as asked.
- Worktree isolation stays a command (`/worktree`), not an enforced agent mode,
  to keep the agent tool schema and its VCR cassettes intact.
