# crush-colab — architecture

Last updated: 2026-12-07 (commit 5b2f13f)

## What the remote end actually is

Google Colab (T4) runs `llama-server` (llama.cpp) on a GGUF model. The notebook
opens a **Cloudflare quick tunnel**, printing a URL like
`https://<random-words>.trycloudflare.com`. That URL proxies to llama-server's
OpenAI-compatible API. The remote end is:

- `GET  /health`               → cheap liveness check
- `GET  /v1/models`            → model id (e.g. `Qwen4-35B-A3B-Uncensored-AD-IQ2_XS`)
- `GET  /props`                → llama.cpp runtime props, incl. `n_ctx`, chat template,
  `default_generation_settings`, `total_slots`, `chat_template_caps`
- `POST /v1/chat/completions`  → streaming SSE, supports native `tools:`, `reasoning_effort` /
  `chat_template_kwargs.enable_thinking`, and image content parts (mmproj) on vision builds

Quick tunnels are **ephemeral**: the URL dies when the Colab session ends, and an
idle tunnel can take many seconds to wake. Therefore: fast probing with cached
results, never block the UI on a probe, and fail over rather than hang.

## Design decisions

1. **Reuse crush wholesale.** No rewrite of the agent loop, tools, LSP, MCP,
   permissions, sessions, or DB. Everything colab-specific is additive.
2. **Colab servers become ordinary crush providers.** One provider per server
   entry (`colab1`…`colab10`), declared through crush's existing provider/model
   registry with `type: colab`, `base_url: <tunnel>/v1`. That makes `/model`,
   model slots, pricing and the workflow picker work for free.
3. **One user-editable file** for servers, dotenv-style, up to 10 blocks —
   the format the user already asked for (came from colab-cli):
   `<config>/crush-colab/servers.env`, override with `CRUSH_COLAB_SERVERS`.
4. **Probe once, cache hard.** A single shared prober fills a cache (model name,
   context window, max output, effort tiers, vision, tool support, slot count,
   reachability + latency). The UI reads the cache; nothing blocks.
5. **Compaction never strands a turn.** 90% auto-compact re-queues the
   interrupted call; a model switch compacts when the new window cannot hold
   the transcript; a provider context-overflow 400 compacts and re-runs the
   same call; a failover compacts and sends a continuation prompt.
6. **Failover needs confirmation.** A server must be unresponsive for ~60 s
   *and* a candidate must answer a health probe before switching. The new
   preferred model is written to the **workspace** config, so another project
   keeps its own server.
7. **Built-in commands are commands, not skills.** Skills enter the
   system-prompt catalog, which is recorded in the VCR cassettes; custom
   commands only reach the model when invoked.
8. **State stays with the project.** Crush keeps the session DB, logs and
   context in `<working-dir>/.crush/`, so `-c`/`--session` resume locally.
   `--data-dir`/`-D` relocates it; `/storage` explains the rules to the model.

## Components (Go)

- `internal/colab/servers.go`   — servers.env parse/write (atomic), CRUD, up to 10 slots
- `internal/colab/probe.go`     — /v1/models + /props probing, cache, reachability, latency
- `internal/colab/register.go`  — turn probed endpoints into crush providers/models
- `internal/colab/source.go`    — config.ProviderSource, legacy import, file watcher
- `internal/colab/failover.go`  — watchdog: 60 s unresponsive → probe candidates → plan
- `internal/llamaprops/`        — shared llama.cpp /props + /v1/models parser
- `internal/discover/colab.go`  — provider-type enricher (`colab`)
- `internal/cmd/model.go`       — `crush-colab model list|add|rm|edit|path|import`
- `internal/agent/agent.go`     — 90% auto-compact, context-overflow recovery, /btw
- `internal/agent/subagent_gate.go` — subagent concurrency sized by server slots
- `internal/app/colab_failover.go`  — switch, compact, continue (workspace-scoped)
- `internal/commands/builtin/`  — 18 embedded slash commands
- TUI: `internal/ui/dialog/colab.go`, `internal/ui/model/colab.go` — `/connect`,
  server-aware `/model` status; `side_question.go` — `/btw`
- `internal/config` wiring so colab providers survive a config reload

## Second-pass decisions (2026-12-07)

9. **`servers.env` edits are segment-aware.** A block is edited by rewriting
   the one `KEY=VALUE` segment that changed and re-parsing the file, so the
   joined continuation shape the notebooks print survives an edit, and a
   removed block has every key this tool owns cleared.
10. **A published config is immutable.** `Inject` may write model selections
    during config load (the config is not published yet) but never during a
    refresh; there the chosen selection travels back through the config
    store's copy-on-write mutators. A session pinned to a server that has been
    removed falls back to the configured default instead of failing.
11. **Loops are bounded, not detected after the fact.** Two overflow
    recoveries per call, four chained compactions per turn, an empty summary
    is rejected, and repeat calls are detected on call+arguments so changing
    output cannot hide them.

## Deliverable

`crush-colab/` (source, builds to `crush-colab`), `build.sh`, `install.sh`,
README, `schema.json`. Verified by `go vet`, the full unit suite, `go test
-race` on the touched packages, cross-builds for Linux/macOS amd64/arm64, and
an offline mock llama-server that speaks the same protocol as the notebook.
