# What is done

Everything below is implemented, builds, and was exercised at least once —
against a fake llama-server, against the live Colab tunnel, or both. Evidence
is in `07-verification.md`.

## 1. Colab tunnels are first-class providers

- `internal/colab/servers.go` — the server list (`servers.env`), up to ten
  entries, forgiving parser (numbered keys, repeated blocks, `export`, quotes,
  backslash continuations, inline comments, CRLF, mixed styles). Edits preserve
  the user's comments; `Add`, `SetModel`, `SetName`, `Remove`, `RemoveAll`,
  `RemoveWhere`, `Find`, `Ensure`, atomic `Save`.
- `internal/colab/source.go` — a `config.ProviderSource` registered from
  `init()`; `internal/config/providersources.go` runs those on **both** `Load`
  and the reload path (`config/store.go`). This is what makes a tunnel appear
  as `colab1`, `colab2`, … in every picker.
- `internal/colab/probe.go` — parallel, cached (45 s TTL), persisted
  (`<cache>/crush-colab/endpoints.json`), never blocking the UI. Reachability,
  latency, model, context, max output, vision, tools, effort tiers, slots.
- `internal/llamaprops/` — the shared llama.cpp `/props` + `/v1/models` parser
  used by both the prober and the discovery enricher, so they cannot drift.
- `internal/discover/colab.go` — an enricher registered as `colab`, making
  `type: "colab"` a legal provider type and routing it to the OpenAI-compatible
  client. `internal/cmd/schema.go` derives the enum from the registry
  automatically.
- `internal/colab/register.go` — builds the `config.ProviderConfig` and
  `catwalk.Model` for an endpoint, including a per-model system-prompt prefix
  that makes the model name itself instead of claiming to be Claude. Auto-picks
  a default selection when the config has none, so a fresh install with one
  working tunnel opens ready to go.

## 2. Detection that matches real notebooks

Verified against `Qwen4-35B-A3B-AD-IQ2_XS` (build b12987):

| Field | Source |
| --- | --- |
| model name | `/props.model_alias`, `/v1/models[0].name`, else the file name |
| context window | `default_generation_settings.n_ctx`, `meta.n_ctx`, aliases |
| max output | generation settings, else a quarter of the window |
| vision | `modalities.vision`, `architecture.input_modalities`, capabilities, name hint |
| tools | `chat_template_caps.supports_tools`, template scan |
| effort tiers | `chat_template_caps.reasoning_effort_levels` minus `..._rejected`, else scanned from the template, else conservative defaults |
| thinking off | `enable_thinking` in the template or `off` among accepted tiers |
| server slots | `/props.total_slots` |

## 3. Request shape for llama.cpp

`internal/agent/coordinator.go` (custom-provider branch) sends both spellings:

```json
{"reasoning_effort": "high",
 "chat_template_kwargs": {"enable_thinking": true, "reasoning_effort": "high"}}
```

`off` maps to `enable_thinking: false`. This is the pair the Colab notebooks'
own smoke tests use.

## 4. CLI

`crush-colab model list|add|rm|edit|path|import` (`internal/cmd/model.go`).
`rm --all`, `rm --noconnect`, `list --json`, `list --no-probe`. Output shows
reachability, latency, context, effort tiers, vision, and the reason a tunnel
is down.

## 5. TUI

- `/connect` (also Ctrl+P → "Connect a Colab Server"), `internal/ui/dialog/colab.go`
  + `internal/ui/model/colab.go`: every server with status, paste-a-URL row,
  Enter to use/add, Ctrl+D to remove, Ctrl+R to re-check, a prune row when any
  server is offline.
- Providers appear in crush's normal `/model` picker as "Colab N · model".
- `/effort` is crush's picker, fed by the detected tiers (plus `off`).

## 6. Robustness

- **90% auto-compaction:** `autoSummarizeBuffer` (10% of the window, floored for
  small windows so the summary itself fits). Compaction continues the turn in
  place; crush re-queues the interrupted call when tool calls were pending.
- **Compact on model switch:** `backend.compactAfterModelSwitch` summarises when
  the new model's window is more than 70% full.
- **Failover:** `internal/colab/failover.go` + `internal/app/colab_failover.go`.
  60 s of silence (`/health` every 5 s while a Colab model is selected) → probe
  every other server → only switch to one that just answered → cancel, repoint
  the session, compact, note, auto-continue. Single-server setups never switch.
  `CRUSH_COLAB_AUTO_CONTINUE=0` turns the continuation off. Root sessions only.
  The new preferred model is written to the **workspace** config
  (`.crush/crush.json`), not the global config, so a failover in one project
  does not change another project's default. An idle session pinned to the
  dead server is moved too (a dead tunnel usually fails the request outright,
  so the session is no longer "active" by the time the watchdog fires); it is
  only auto-continued when its last turn actually failed or was interrupted,
  never after a normal answer. Drilled end to end with two mock tunnels (see
  `07-verification.md`).
- **Hermetic config loading:** the provider source never creates or imports
  files and is skipped under `go test`.

## 7. Permission ladder (Shift+Tab)

`permission.PermissionModeAuto` and `PermissionModeFull`, plus `RequiresRoot` on
permission requests and `EscalatesPrivileges()` (sudo/su/doas/pkexec/run0/…,
including `ls && sudo …` and `FOO=1 sudo …`).

- **Auto:** routine work runs; anything the dangerous-command check flagged asks.
- **Full:** everything runs including dangerous commands, but privilege
  escalation asks, so root stays the user's decision.

Shift+Tab cycles normal → auto → full → normal, **works while the agent is
busy**, and leaving plan mode drops one rung. Banners and status badges for both
modes. YOLO/sysadmin unchanged (now further along the same ladder); plan mode
moved to Ctrl+P.

## 8. Orchestration

crush already had the best of it: `agent` (sync fan-out, parallel tool calls),
`agent_dispatch` (background + report wake), `agent_send`, `agent_stop`,
`agent_status`, per-subagent model overrides. This fork adds what a Colab GPU
needs:

- `internal/agent/subagent_gate.go` + `colab.SubagentConcurrency`: concurrent
  subagent *requests* are capped by the server's real slot count from `/props`.
  A single-slot notebook serves one at a time instead of queueing five; a
  `--parallel 4` notebook gets four; capped at the runtime's own five.
- `/worktree` (built-in command): the git-worktree procedure for isolated
  parallel writers, kept as instructions so the agent tool schema and its VCR
  cassettes stay unchanged.
- `/verify` (built-in command): plan → build → adversarial review, including a
  read-only review subagent when the change warrants it.

## 8b. Built-in commands

`internal/commands/builtin/*.md` are embedded in the binary and merged into
the custom-command list by `LoadCustomCommands`. They are ordinary custom
commands: invoking one sends its body to the model. A command with the same
name in `~/.config/crush/commands` wins; `--clean` skips them. The set is the
old colab-cli skill set (commit, review, debug, test, plan, refactor, explain,
simplify, docs, security-review, git-recover, linux, node, python, docker)
plus `worktree`, `verify` and `storage`. They are deliberately *not* skills: a
skill enters the system-prompt catalog, which is part of every VCR-recorded
request and would break `TestCoderAgent`.

## 8c. Where state lives

Crush already keeps per-project state in `<working-dir>/.crush/` (SQLite DB,
logs, prompts, context), so `-c` and `--session` resume from the project the
user opened. `--data-dir`/`-D` relocates it; `options.data_directory` does the
same in config. `/storage` explains this to the model, including the rule that
the structured file tools stay inside the workspace while `bash` can work in a
directory the user names.

## 9. Side questions (`/btw`)

- Palette entry **Ask a Side Question (/btw)** (aliases `btw`, `side`) asks for
  a question in the Arguments dialog, then answers it in a dedicated
  `SideAnswer` dialog.
- The request is a one-shot model call (`internal/agent/agent.go`
  `SideQuestion`): the session's model and provider options, a plain-text tail
  of the last 8 user/assistant messages (6000 chars, tool calls and reasoning
  stripped), no tools, 900 output tokens.
- Nothing is written to the session: no message row, no summary, no turn. The
  answer dialog shows a spinner while the model works, then the text; Esc
  closes it. Works in-process and in client/server mode (new
  `/v1/workspaces/{id}/agent/sessions/{sid}/side-question` RPC).

## 10. Model picker status

Ctrl+L (`/model`) annotates every Colab model row with the cached state —
`40ms · 96k` when the tunnel answers, `offline` when it does not — so the user
can choose a server without opening `/connect`. `colab.EndpointFor` reads the
last injection or the prober cache and never touches the network.

## 11. Packaging

- Command renamed `crush-colab`; `-c` now continues the previous session
  (`--cwd` kept, shorthand dropped); data/config dirs deliberately unchanged
  (`appName = "crush"`) so existing crush setups keep working and no upstream
  test needed rewriting.
- `build.sh` (local, `--all` cross-build, `--install`, `--test`), `install.sh`.
- Cross-compiles: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64.
- `README.md` is the fork's user guide (upstream's README replaced; the fork is
  credited at the bottom).
- `schema.json` regenerated: `colab` in the provider-type enum, `auto`/`full` in
  `default_mode`.
- Tests: `internal/colab/*_test.go`, `internal/llamaprops/*_test.go`,
  `internal/permission/modes_test.go`, `internal/agent/auto_summarize_test.go`
  (threshold, overflow detection), `internal/agent/side_question_test.go`,
  `internal/commands/builtin_test.go`.
- `install.sh --prefix DIR` builds into `bin/` and installs only to `DIR/bin`;
  it no longer touches `~/.local/bin` as a side effect.
- Final tree: commits `14aa86b` (finish) and `5b2f13f` (workspace-scoped
  failover); `go test ./...` green, `go test -race` green on the touched
  packages, cross-builds green, `install.sh --prefix` verified.