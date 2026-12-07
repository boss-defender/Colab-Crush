# Technical details

## Remote end (what a Colab notebook actually runs)

`llama-server` (llama.cpp, pinned build b12987 in the notebooks seen) on a T4,
started roughly as:

```
llama-server -m model.gguf --host 127.0.0.1 --port 8090 --alias <NAME>-<QUANT>
  -ngl 99 -c <ctx> --parallel 1 --jinja --reasoning on --reasoning-effort {low|high|xhigh|off}
  [--mmproj <vision>] [--mcp-servers-config <web tools>]
```

Cloudflare quick tunnel: `cloudflared tunnel --url http://127.0.0.1:8090`,
printing `https://<words>.trycloudflare.com`. No API key. One slot.

Endpoints used: `/health`, `/props` (authoritative), `/v1/models` (OpenAI list
with `meta`), `/v1/chat/completions` (SSE; supports `tools`, `reasoning_effort`,
`chat_template_kwargs`).

## Layers touched (and why)

**New packages**

- `internal/llamaprops` — pure parsing/probing of `/props` + `/v1/models`. No
  config import, so both the prober and the discovery enricher can use it.
- `internal/colab` — servers file, prober, provider registration, failover
  planning/watchdog, legacy import, config provider source.

**Wiring points in existing packages**

| File | Change |
| --- | --- |
| `internal/config/providersources.go` | new: `RegisterProviderSource`, `applyProviderSources` |
| `internal/config/load.go` | run sources after `configureProviders`, before `IsConfigured`/selection |
| `internal/config/store.go` | run sources on **reload** too (this was a real bug that made the first turn fail) |
| `internal/discover/colab.go` | enricher `colab`, `ColabProviderType` |
| `internal/agent/coordinator.go` | send `chat_template_kwargs` for `type: colab`; `ActiveSessions()` |
| `internal/agent/agent.go` | `autoSummarizeBuffer` (90%); context-overflow recovery; `ActiveSessions` on the session agent |
| `internal/commands/builtin.go`, `internal/commands/builtin/*.md` | embedded default slash commands merged into `LoadCustomCommands` |
| `internal/agent/subagent_gate.go` | per-provider subagent request gate |
| `internal/agent/agent_background.go` | route subagent runs through the gate |
| `internal/backend/agent.go` | `compactAfterModelSwitch` after `SetSessionModel` |
| `internal/app/colab_failover.go` | watchdog loop, switch, compact, continue |
| `internal/app/app.go` | start the loop after events are up |
| `internal/permission/permission.go` | `PermissionModeAuto`, `PermissionModeFull`, `RequiresRoot`, request ladder |
| `internal/permission/escalation.go` | `EscalatesPrivileges` |
| `internal/agent/tools/bash.go` | set `RequiresRoot` on the permission request |
| `internal/proto/*` | wire the new modes and `requires_root` |
| `internal/config/config.go` | `DefaultMode` accepts `auto`/`full` |
| `internal/cmd/model.go` | the `model` subcommand tree |
| `internal/cmd/root.go` | `-c` = continue, command name `crush-colab` |
| `internal/ui/dialog/colab.go`, `internal/ui/model/colab.go` | `/connect` |
| `internal/ui/dialog/commands.go`, `actions.go` | palette entries and actions |
| `internal/ui/model/ui.go` | permission ladder, action handlers, dialog wiring |
| `internal/ui/model/status.go`, `internal/ui/styles/*` | badges/banners for auto/full |
| `main.go` | blank import of `internal/colab` so its `init()` registers the source |

`appName` deliberately stays `"crush"`: config dirs, data dirs and config file
names are upstream's, so existing crush installs keep working and no naming
tests had to change. Only the **command** is `crush-colab`.

## Server list format

Default path `~/.config/crush-colab/servers.env`, override with
`CRUSH_COLAB_SERVERS`. Repeated blocks, up to ten:

```
COLAB_AGENT_URL=https://xxx.trycloudflare.com
COLAB_AGENT_MODEL=            # optional, detected when empty
# optional: COLAB_AGENT_NAME, COLAB_AGENT_API_KEY, COLAB_AGENT_CONTEXT_WINDOW,
#           COLAB_AGENT_MAX_OUTPUT, COLAB_AGENT_EFFORT, COLAB_AGENT_TAGS,
#           COLAB_AGENT_DISABLED
```

Also accepted: `COLAB_URL`, `COLAB_CLI_URL`, `COLAB_SERVER`, `COLAB_ENDPOINT`;
`COLAB_AGENT_*_1..10` numbered keys; `export `; quotes; `\` continuations
(including one that swallowed the next `KEY=`); inline `#` comments; CRLF.
Mixing numbered and positional blocks is safe: numbered slots are claimed first,
positional blocks take the lowest free slots.

Editing preserves comments: `Add`/`SetModel`/`SetName`/`Remove` rewrite only the
relevant lines and save atomically.

## Provider injection lifecycle

1. `config.Load` → `configureProviders` (upstream) → `applyProviderSources`.
2. `colab.Source` (registered from `init()`, skipped under `go test`, disabled by
   `CRUSH_COLAB_OFF`) loads the file, probes with the shared `Prober`
   (cache hit = 0 network), and writes `ProviderConfig`s into `cfg.Providers`.
3. Models are declared explicitly, so nothing depends on catwalk or discovery.
4. If no large model is selected yet, one reachable Colab server is selected
   automatically.
5. Reload (`store.go`) repeats 1–4, which is why the provider source is called
   in both places.

Provider shape: id `colab<N>`, type `colab`, base URL `<tunnel>/v1`,
`flat_rate`, `extra_body: {cache_prompt: true}` (llama.cpp KV reuse),
`system_prompt_prefix` naming the model and telling it its tools are local.

## Detection rules

- Context: `n_ctx`/`n_ctx_train`/`context_length`… then
  `default_generation_settings.n_ctx`, then `/v1/models` `meta.n_ctx`.
- Effort: `chat_template_caps.reasoning_effort_levels` (top level also
  accepted), minus `reasoning_effort_rejected`; if absent, scan quoted tier
  names within ±240 chars of `reasoning_effort` in the chat template; if still
  absent and the template toggles thinking, offer `low/medium/high`.
- `off` is added to the offered tiers when `enable_thinking` exists or `off` is
  named near `reasoning_effort`, unless the server rejects `off`.
- Vision: `modalities.vision`, `meta`, `architecture.input_modalities`,
  `capabilities`, then a name hint (`-vl`, `vision`, `llava`, …).
- Slots: `total_slots`/`n_slots`/`parallel`/`slots`.
- Defaults when the tunnel says nothing: 32k context, max output = window/4,
  tools assumed for a reachable server.

## Request shape

`coordinator.getProviderOptions`, custom-provider branch:

```json
{"reasoning_effort": "<tier>",
 "chat_template_kwargs": {"enable_thinking": <bool>, "reasoning_effort": "<tier>"},
 "extra_body": {"cache_prompt": true}}
```

`off` → `enable_thinking: false`. `think=false` with no effort also disables it.

## Caching and timing

- Probe budget: 2.5 s per request, 4 s per server, six workers, results cached
  45 s and persisted to `<cache>/crush-colab/endpoints.json` (last 40 entries).
- `crush-colab model list` probes fresh; the UI uses the cache and refreshes on
  demand (`Ctrl+R` in `/connect`).
- `/health` every 5 s while a Colab model is selected; 60 s of silence triggers
  failover planning.

## Failover

`PlanFor` chooses the fastest server that just answered, never the current one,
never one that did not. `switchColabServer` operates on root sessions only:
cancel → `SetSessionModel` → persist as preferred **in the workspace config**
(`ScopeWorkspace`, so another project's default is untouched) → `Summarize`
(skipped under 6 messages) → `AddNote` → `Run(continuationPrompt)` unless
`CRUSH_COLAB_AUTO_CONTINUE=0`.

## Compaction

- Auto: `autoSummarizeBuffer(cw)` = 10% of the window, floored at
  `min(4096, 25% of cw)`. Upstream re-queues the interrupted call when tool
  calls were pending, so the turn continues.
- Model switch: `backend.compactAfterModelSwitch` at >70% of the new window.
- **Context-overflow recovery:** if the provider rejects a request with a
  context-window error (fantasy's `IsContextTooLarge`, or llama.cpp's
  "exceeds the available context size" / "input is too long"), the turn is
  summarized and the same call is re-queued with the resumed note. This is the
  fallback for the cases the 90% pre-check cannot see (a huge first tool
  result, or a server that enforces a smaller window than `/props` reported).
  `isContextOverflowError` deliberately excludes Go's `context deadline
  exceeded`/`context canceled`.
- Both use crush's summariser, summary message and Pre/PostCompact hooks.

## Built-in commands

`internal/commands/builtin/*.md` is embedded (`//go:embed`) and merged into
`LoadCustomCommands`; a user/project command with the same ID wins, and
`--clean` skips them. They are custom commands, not skills: their bodies are
sent as the prompt when invoked, so they do not enter the system-prompt skill
catalog or the VCR cassettes. The set is commit, review, debug, test, plan,
refactor, explain, simplify, docs, security-review, git-recover, linux, node,
python, docker, worktree, verify, storage.

## Storage

Crush's own layout is kept: `<working-dir>/.crush/` holds `crush.db` (sessions,
messages, prompts, context), `logs/crush.log`, the optional `crush.json` and a
`.gitignore`. `--data-dir`/`-D` (or `options.data_directory`) relocates that
directory; it is read at startup, so the move takes effect on the next run.
`-c`/`--session` read the same database. The structured file tools are rooted
at the workspace (`fsext.NewRoot(workingDir)`); `bash` has a `working_dir`
parameter, which is the supported way to work in a directory the user names
outside the workspace. `/storage` explains this to the model.


## Permission ladder

`Normal → Auto → Full → Normal` on Shift+Tab. Auto approves unless
`opts.Danger != ""`; Full approves unless `opts.RequiresRoot`. RequiresRoot comes
from `permission.EscalatesPrivileges(command)` set by the bash tool. Proto and
`default_mode` carry the new values. YOLO and sysadmin are unchanged and sit
further along the ladder; plan mode is palette-only.

## Subagent concurrency

`colab.SubagentConcurrency(providerID)` returns the slot count for a Colab
provider (clamped to 1..5) and 0 otherwise. `coordinator.subagentGate` builds a
per-provider semaphore; `runSubAgentGated` holds a slot for the duration of the
request (not the dispatch), so inline, background and non-interactive subagents
are all covered.