# Verification log

**This file covers the first pass. The second pass — every finding from the
four adversarial audits, its fix and the evidence — is in `09-hardening.md`.**

What was actually run, and what it printed. Dated 2026-12-07.

## Live Colab tunnel

`<live-tunnel>`
(`Qwen4-35B-A3B-AD-IQ2_XS`, llama.cpp b12987).

Raw `/props` highlights:

```
model_alias = "Qwen4-35B-A3B-AD-IQ2_XS"
default_generation_settings.n_ctx = 98304
total_slots = 1
modalities = {"vision": true, "video": true, "audio": false}
chat_template_caps.supports_tools = true
chat_template_caps.reasoning_effort_levels = ["low","high","xhigh"]
chat_template_caps.reasoning_effort_rejected = ["minimal","medium","max"]
```

Detection through the Go parser (`CRUSH_COLAB_LIVE_URL=… go test
./internal/llamaprops -run Live -v`):

```
live: model=Qwen4-35B-A3B-AD-IQ2_XS ctx=98304 vision=true tools=true thinking_off=true efforts=[low high xhigh] build=b12987-ef708d40d
```

CLI against a fresh config dir and servers file:

```
$ crush-colab model add <live-tunnel>
added server 1 · https://… (Qwen4-35B-A3B-AD-IQ2_XS)

$ crush-colab model list
Colab model servers (1 configured, 1 answering)
 ● 1  Qwen4-35B-A3B-AD-IQ2_XS
      <live-tunnel>
      ready · 974ms
      context 96k · max out 8k · vision · effort low/high/xhigh/off
```

A dead tunnel added by hand listed as:

```
 ● 2  dead-tunnel-test-abc.trycloudf…
      offline
      tunnel no longer exists (the Colab session probably restarted)
```

`model rm --noconnect --wait 3s` removed exactly that one and kept the live
server.

## End-to-end through crush's agent loop

```
$ crush-colab run --model colab1/Qwen4-35B-A3B-Uncensored-AD-IQ2_XS "reply with the single word hello"
mock reply from … (first run, against the mock server)
```

Live model, plain chat:

```
$ crush-colab run "Say exactly: LIVE-OK"
LIVE-OK
```

Live model, local tools:

```
$ crush-colab run --yolo "Run 'uname -s' … then 'echo crush-colab-works' …"
- `uname -s` → `Linux`
- `echo crush-colab-works` → `crush-colab-works`
```

## In the real TUI (tmux-driven)

Onboarding offers the tunnel first:

```
 Colab 1 · Qwen4-35B-A3B-AD-IQ2_XS  ──────────── ✓ Configured
```

After a message, the transcript showed a collapsed thinking block and the
answer, with the footer:

```
◇ Qwen4-35B-A3B-AD-IQ2_XS via Colab 1 · Qwen4-35B-A3B-AD-IQ2_XS in 1m6s
Reasoning X-High   17% (17.1K) $0.00
```

Expanding the thinking block (Tab to chat, Up, Space) showed the model's actual
reasoning text ("The user is asking to reply with exactly …").

Permission ladder (three Shift+Tab presses):

```
AUTO MODE  Routine tools run unprompted. Dangerous commands still ask.
FULL ACCESS  Everything runs unprompted except root: sudo/su/doas still ask.
OKAY!  Back to coding. Tools that need permission ask first.
```

`/connect` dialog (Ctrl+P → connect), with a pasted dead URL:

```
Colab servers
> https://dead-tunnel-test-abc.trycloudflare.com
Connect https://dead-tunnel-test-abc.trycloudflare.com   add and detect
◆ 1  Qwen4-35B-A3B-AD-IQ2_XS          96k · low/high/xhigh/off · vision
… after Enter:
Added server 2, but it is not answering: tunnel no longer exists (the Colab session probably restarted)
◆ 1  …   ○ 2  dead-tunnel-test-abc.trycloudf…   Remove disconnected servers
```

## Orchestration

Prompt: "Use two subagents in one message: one runs 'uname -r', the other runs
'whoami'." The live model started two subagents (sidebar showed
`Subagents ● Bianca kernel-uname`), the first report arrived as its own turn:

```
✓ Subagent Report → Bianca kernel-uname (model=colab1/Qwen4-35B-A3B-AD-IQ2_XS)
7.3.6-11-omarchy
```

and the model explicitly reasoned about waiting for the second report, exactly
the behaviour the user wanted. Because the notebook has one slot, the fork's
gate serialised the requests (the turn took ~5 minutes; that is the T4, not the
fork).

## Failover drill, two mock tunnels (2026-12-07)

Two mock llama-servers: A on `127.0.0.1:18081` (`mock-A`, 30 s first-token
delay), B on `127.0.0.1:18082` (`mock-B`). A scratch `servers.env` listed both;
the TUI selected Colab 1 (mock-A), a prompt was sent, and the A process was
killed while the request was in flight.

The transcript showed the failed request and then the move:

```
ERROR  Provider Error
retry error: Post "http://127.0.0.1:18081/v1/chat/completions": dial tcp
127.0.0.1:18081: connect: connection refused

Your previous server (127.0.0.1:18081) stopped responding, so this session moved
to mock-B (127.0.0.1:18082) and the conversation above was carried over to the
new model. Continue the task you were on from where it stopped. …

mock reply from mock-B
◇ MockB via Colab 2 · MockB
```

`crush.log` recorded:

```
"msg":"Failing over to another Colab server","from":"http://127.0.0.1:18081","to":"http://127.0.0.1:18082","model":"mock-B"
```

and mock B's log showed exactly one `POST /v1/chat/completions` (the
continuation) plus the health checks. The session was moved even though the
failed request had already made it idle — the fix described in `01-done.md`
§6.

Single-server refusal is covered by `TestPlanForRefusesWhenAlone` and the
`len(servers) < 2` guard in `tryColabFailover`.

### Project-scoped failover (2026-12-07)

The same drill with the workspace-scoped preferred-model write left:

```
proj/.crush/crush.json
{"models":{"large":{"model":"MockB","provider":"colab2"},...}}

<global data>/crush/crush.json
{"models":{"large":{"model":"MockA","provider":"colab1",...}}}
```

So the project that failed over now defaults to MockB, while the global default
(and therefore another project) still points at MockA.

## `-c` and `--cwd` (2026-12-07)

Sent "my name is Zed" in a TUI, quit with Ctrl+C twice, restarted with
`crush-colab -c`: the full transcript (message and answer) was on screen and
the model context was restored. `crush-colab --cwd /tmp/cccont/proj run "say
ok"` answered `mock reply from mock-B`, so the long flag still works.

## `/connect` prune, keyboard journey (2026-12-07)

Two servers configured, A dead. Opened Ctrl+P → connect:

```
○ 1  MockA      no /props or /v1/models response:…
◆ 2  MockB      96k · low/high/xhigh
Remove disconnected servers
```

Down ×3 to the prune row, Enter, and after the fresh probes:

```
Removed 1 disconnected server(s)
◆ 2  MockB      96k · low/high/xhigh
```

`servers.env` afterwards had slot 1 blanked and slot 2 intact.

## `/model` status (2026-12-07)

Ctrl+L, filter "Mock":

```
Recently used  ─────────────────────────────
MockB                                Colab 1 · MockB

Colab 1 · MockB  ─────────────────── ✓ Configured
MockB                                          40ms · 96k
```

## `/btw` (2026-12-07)

Ctrl+P → type `btw` → Enter → type a question → Enter. The answer dialog
appeared with the spinner and then:

```
Side question · not added to the session
summarize the chat
mock reply from mock-B
```

Esc closed it; the transcript behind still held only the original "hello" turn.
Mock B logged a second `POST /v1/chat/completions` for the side question. The
Arguments dialog is closed before the answer dialog opens, so Esc does not
uncover a stale form.

## Automated suites

- `go test ./...` in the fork: **green** after the final commits (`14aa86b`,
  `5b2f13f`); no failing packages.
- `go test -count=1 ./internal/agent`: green (the VCR cassettes match because
  the built-in commands are not in the system prompt).
- `go test -race` green on `internal/colab`, `internal/llamaprops`,
  `internal/agent`, `internal/ui/dialog`, `internal/ui/model`, `internal/app`
  and `internal/commands`.
- Earlier side-by-side runs of pristine `crush-main` and the fork produced the
  same package list, plus `internal/colab` and `internal/llamaprops`.
- `go vet ./...`: only the pre-existing upstream warning in `internal/csync`
  (`JSONSchemaAlias passes lock by value`); vet exits 1 because of it, and
  nothing else is printed.
- `gofmt -l`: clean on the fork.
- New tests: server-list parser (including the two bugs they caught: joined
  continuations and mixed numbered/positional blocks), llama.cpp props parser
  (live-shape fixture + template scanning + rejected tiers), prober/injection
  against `httptest` fake tunnels, failover planning and watchdog timing,
  permission modes plus escalation detection, the compaction threshold,
  context-overflow classification, the side-question context builder (roles
  only, tool output and reasoning dropped, 6000-char tail), and the built-in
  command set plus user-command precedence.
- `install.sh --prefix <dir>` installed `<dir>/bin/crush-colab` and left
  `~/.local/bin` untouched.

## Context-overflow recovery (2026-12-07)

A mock tunnel was started on `127.0.0.1:18083` with `--tools none
--context-error-after 2`, so the title request succeeded, the main chat request
returned:

```
400 {"error":{"code":400,"message":"request (120000 tokens) exceeds the
available context size (98304 tokens), try increasing it"}}
```

`crush-colab run --yolo "Say exactly: OVERFLOW-OK"` then:

```
INFO  ModelProvider called provider=colab1 model=Overflow-Mock
mock reply from Overflow-Mock
RUN_EXIT=0
```

The mock log shows the recovery shape:

```
POST /v1/chat/completions 200   # title
POST /v1/chat/completions 400   # main turn: context overflow
GET  /props, /v1/models         # re-registration for the summary
POST /v1/chat/completions 200   # summary
POST /v1/chat/completions 200   # continuation
```

The session database ended with the original user message and the final
assistant answer, not an error message. Unit coverage:
`TestIsContextOverflowError` (llama.cpp wording, fantasy's typed flag, and
`context deadline exceeded`/`context canceled` false positives).

## Built-in commands (2026-12-07)

Ctrl+P in the TUI, Tab to the User list, showed `commit`, `debug`, `docker`,
`docs`, `explain`, `git-recover`, `linux`, `node`, `plan`, `python`,
`refactor`, `review`, `security-review`, `simplify`, `test`, `verify`,
`worktree`, `storage`. Enter ran the selected command and the transcript
received its body. `TestBuiltinCommands` checks the set, unique IDs and
non-empty content; `TestMergeBuiltinCommandsUserWins` checks that a user
command overrides the shipped one.

## Storage location (2026-12-07)

`crush-colab -D <store> run --yolo "say storage-ok"` created:

```
<store>/crush.db
<store>/.gitignore
<store>/logs/crush.log
```

and left `<project>/.crush` empty. A TUI started with `-D <store> -c
--cwd <project>`, sent a message, quit, and restarted with the same flags:
the previous transcript (mock replies and the user message) was restored.
Without `-D`, the same files appear under `<project>/.crush/`, which is the
default the user asked for.

## Builds

`./build.sh --all` produced:

- `bin/crush-colab-linux-amd64`
- `bin/crush-colab-linux-arm64`
- `bin/crush-colab-darwin-amd64`
- `bin/crush-colab-darwin-arm64`

`./install.sh --prefix <dir>` installed `<dir>/bin/crush-colab` and did not
write to `~/.local/bin`.

## Git history

```
5b2f13f fix: keep failover model changes scoped to the project
14aa86b feat: finish crush-colab — side questions, built-in commands, overflow recovery
6cce0f9 revert: drop the coder prompt edit
f467fbb test: pin the auto-compact threshold, document that compacting never stops a turn
d1ac242 fix: keep config loading hermetic
2cfc383 feat: size subagent fan-out to the Colab server's real capacity
33a0ef3 feat: /connect dialog, permission ladder, failover, docs
05cf940 feat: connect crush to Google Colab models over Cloudflare tunnels
13fe28b import upstream charmbracelet/crush (pristine baseline)
```
