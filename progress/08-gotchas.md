# Gotchas

Traps that cost time in this project. Read before changing anything.

## 1. Changing a prompt breaks VCR-backed tests, slowly

`internal/agent/agent_test.go` replays recorded HTTP interactions (VCR). The
system prompt and tool descriptions are part of the recorded request. Any edit to
`internal/agent/templates/*.md.tpl` or a tool's `.md*` description makes
`TestCoderAgent` wait forever for a matching cassette (it looks like a hang, not
a mismatch). This happened here: the coder prompt edit was reverted for exactly
this reason. If guidance must change, re-record the cassettes against a real
provider (needs credentials) or find another surface.

## 2. `appName` is not renamed on purpose

`appName = "crush"`, `defaultDataDirectory = ".crush"`. Renaming them pulls in
dozens of upstream tests and changes where config, sessions and the SQLite DB
live. Only the command is `crush-colab`. The Colab server list has its own dir
(`~/.config/crush-colab/servers.env`), which is independent of `appName`.

## 3. Config loading must stay hermetic

`colab.Source` runs on every `config.Load` **and** every reload. It must:
- never create or import files (the template is created by `model add` / `/connect`);
- skip entirely under `go test` (`testing.Testing()`).

Before this was fixed, config load imported the user's real
`~/.config/colab-agent/models.env` into test temp dirs, and several agent tests
saw phantom `colab1`/`colab2` providers. If you add work to the source, keep
both rules.

## 4. Reload drops undisclosed providers

`store.go` has its own provider-configure path, separate from `Load`. The source
call was added to both. If you add another out-of-band provider mechanism, wire
it into `reload` as well — otherwise the first turn after startup can fail with
"main agent not found: coder" (seen live).

## 5. Provider must be declared before model selection runs

`applyProviderSources` is called after `configureProviders` and before
`IsConfigured` / `resolveSelectedModels`. Move it later and the auto-selected
Colab model is silently replaced by the default selection resolution.

## 6. `IsConfigured` / `HasUsableSelection` drive agent setup

A provider with no API key is fine (Colab tunnels have none). Do not "fix"
`NeedsSignIn` or add key requirements to the Colab provider: no `SetupAgents()`
means every run fails with "main agent not found".

## 7. The cache lives under `crush`, not `crush-colab`

`config.GlobalCacheDir()` is `~/.cache/crush` (appName). Endpoints are cached at
`<cache>/crush-colab/endpoints.json`. This is intentional (single cache root) and
is why the file name appears twice in the path.

## 8. Probe timing is a product decision

2.5 s per request, 4 s per server, six workers, 45 s TTL. Raising these makes
startup slower on dead tunnels; lowering them marks live-but-slow Colab boxes
offline. A Colab answer takes 30–90 s, but `/props` answers in ~1 s.

## 9. One slot changes everything

`total_slots = 1` on these notebooks. Parallel subagents do not speed anything
up; the gate serialises them. Do not "optimise" by removing the gate: five
concurrent requests to a single-slot server queue on the GPU and each pays prompt
processing.

## 10. Quick tunnels are ephemeral

The hostname changes every time the notebook restarts, and a dead hostname fails
DNS with `no such host`. The UI message says "tunnel no longer exists (the Colab
session probably restarted)". Do not cache a tunnel URL as permanent state
anywhere except the server list.

## 11. `off` is a tier here, not an OpenAI value

llama.cpp templates accept `reasoning_effort: "off"` and
`chat_template_kwargs.enable_thinking: false`. Do not translate `off` to an
empty effort: the template would fall back to its default and think anyway.

## 12. TUI testing needs correct tmux key names

`C-p`, `BTab`, `Space`, `Tab` — not the literal strings `ctrl+p`/`shift+tab`
(those get typed into the editor). Dialogs absorb keystrokes for ~0.4–1.5 s after
opening. Never run `tmux kill-server`; use a unique session name and kill only
that.

## 13. Shift+Tab no longer reaches plan mode

It is the permission ladder now (user request). Plan mode is Ctrl+P → "Plan
Mode". If a test assumes the old code→plan→YOLO cycle, it is testing an old
contract: `internal/ui/model/ui_test.go` was updated.

## 14. `-c` changed meaning

`-c` is `--continue`; `--cwd` lost its shorthand. Any script or doc that used
`-c /path` must change.

## 15. Client/server mode

`/connect` mutates the config of the process that owns it. With
`CRUSH_CLIENT_SERVER=1` the UI is a client and the server would need a reload to
see a new provider. Default in-process mode is fine. Do not try to fix this by
having the client write to the server's config.

## 16. `crush-colab model` vs crush's `models`

Crush already has `crush models` (catalog listing). The new command is
`crush-colab model` (server management) with aliases `servers` and
`models-colab`. They are different commands; do not merge them.

## 17. The mock server replies with a tool call when tools are offered

`mock_llama_server.py` returns the first offered tool, so a plain `run` against
it loops through tool calls until the loop detector stops it. That is the mock,
not the agent. Use `--tools none` for plain chat tests.

## 18. Failover must move the idle current session, not only active ones

A dead tunnel usually fails the request outright (connection refused), so by
the time the 60 s watchdog fires the session is idle and `ActiveSessions()`
does not list it. `switchColabServer` therefore also takes
`app.currentSessionID` when it is pinned to the failed provider. Auto-continue
is limited to sessions that were active at switch time or whose last assistant
message is error-like (`lastTurnFailed`); an idle session that finished
normally is only moved, never restarted.

## 19. `/btw` is a real RPC, not a UI trick

`Coordinator.SideQuestion` → `Workspace.AgentSideQuestion` → backend →
`POST /v1/workspaces/{id}/agent/sessions/{sid}/side-question`. Adding a method
to the `agent.Coordinator` and `agent.SessionAgent` interfaces breaks every
test stub that implements them; the stubs in `internal/server/*_test.go`,
`internal/backend/*_test.go`, `internal/app/*_test.go` and
`internal/agent/coordinator_test.go` carry no-op `SideQuestion` methods. Keep
them in sync if the signature changes.

## 20. The model picker reads cached Colab state only

`colab.EndpointFor` uses the last injection or the prober cache; it never
probes. That is deliberate (drawing must not block), but a brand-new process
shows whatever is on disk until the next probe. `/connect` Ctrl+R is the
refresh.

## 21. Auto-compaction continuation depends on pending tool calls

Upstream continues the turn after compaction only when the interrupted step had
tool calls. That covers agentic loops (the case that matters). A prose-only turn
that hits 90% summarises and ends normally — the answer was already delivered.
If you change this, re-read `agent.go` around `shouldSummarize` and the
continuation re-queue before touching it. A provider **context-overflow error**
(400) is different: the request never produced an answer, so the recovery path
always re-queues the same call, whether or not tool calls were pending.

## 22. Built-in skills change the VCR prompt; built-in commands do not

Adding a skill under `internal/skills/builtin/` puts it in the
`<available_skills>` catalog of the system prompt. That prompt is part of every
recorded request in `internal/agent/testdata/TestCoderAgent`, so the cassettes
no longer match and `TestCoderAgent` hangs (it looks like a slow test, not a
failure). The 15 colab-cli skills were moved to
`internal/commands/builtin/*.md` instead: custom commands are sent as the
prompt only when invoked, so they never touch the system prompt. Use a command
unless the skill genuinely must be model-discoverable, and if it must, expect
to re-record the cassettes.

## 23. `go vet` exits 1 because of the upstream csync warning

`go vet ./...` prints the `JSONSchemaAlias passes lock by value` warning in
`internal/csync` and exits 1. That warning predates the fork. Check that the
output contains nothing else rather than expecting exit 0.

## 24. The mock's first offered tool is `agent_dispatch`

`mock_llama_server.py` calls the first tool the client offers. Crush's tool
order puts `agent_dispatch` first, so a plain `run` against the mock without
`--tools none` gets `access must be "read" or "write"` (the mock's generated
arguments) and loops until the repeat detector stops it. That is the mock, not
the agent. Start the mock with `--tools none` for plain chat, or add a
`--call-tool` selection if a specific tool is needed.

## 25. Context-overflow detection must exclude Go's context errors

`context.DeadlineExceeded` and `context.Canceled` contain the word "context",
so a naive substring check classifies them as a full context window and
compacts a turn that was merely cancelled. `isContextOverflowError` checks
`ProviderError.IsContextTooLarge()` first and rejects the two Go errors before
the message scan. Keep that guard when adding provider spellings.

## 26. `--data-dir` is startup-only

The session database is opened during startup. Setting
`options.data_directory` or passing `-D` after a session has begun does not move
the open database; the change takes effect on the next start. `/storage` tells
the model this so it does not promise a live move.
