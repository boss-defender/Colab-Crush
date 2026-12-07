# How to test

Three layers: unit tests (offline), a fake llama-server (offline, realistic),
and a real Colab tunnel (online). Do all three before calling anything done.

## Second-pass tests (2026-12-07)

New or extended coverage added by the hardening pass:

```bash
go test ./internal/colab/ -run 'TestEditKeeps|TestRemoveClears|TestAddNormalises|TestInsertInto' -v
go test ./internal/shell/ -run TestDestructiveReason -v
go test ./internal/permission/ -run TestEscalatesPrivileges -v
go test ./internal/agent/ -run 'TestHasRepeatedToolCalls' -v
go test ./internal/config/ -run DefaultMode -v
```

`./build.sh --test` now filters the one pre-existing upstream vet warning and
actually runs the suite (it used to exit before the tests).

## Toolchain

Everything is project-local:

```bash
cd /mnt/shared/All-Projects/new-colab-crush-cli-project/crush-colab
./.toolchain/go/bin/go version        # or ../.toolchain/go/bin/go
export GOPATH=../.gopath GOMODCACHE=../.gomodcache GOCACHE=../.gocache
export PATH=../.toolchain/go/bin:$PATH
```

`./build.sh` sets those itself; use it when possible.

## 1. Unit tests

```bash
./build.sh --test            # go vet ./... && go test ./...
go test ./internal/colab/ ./internal/llamaprops/ ./internal/permission/ -v
go test ./internal/agent/ -run 'TestAutoSummarizeBuffer|TestIsContextOverflowError' -v
go test ./internal/commands/ -run 'TestBuiltinCommands|TestMergeBuiltinCommands' -v
go test -race ./internal/colab ./internal/llamaprops ./internal/agent \
  ./internal/ui/dialog ./internal/ui/model ./internal/app ./internal/commands
```

Expected: everything green. `go vet ./...` prints one pre-existing upstream
warning in `internal/csync` (passing a lock by value in a JSON schema alias) and
therefore exits 1; check that nothing else is printed.

## 2. Fake llama-server (offline but realistic)

`work-status/tools/mock_llama_server.py` speaks the same endpoints as the Colab
notebook: `/health`, `/props`, `/v1/models`, `/v1/chat/completions` (SSE with
`reasoning_content` and native `tool_calls`).

```bash
python3 work-status/tools/mock_llama_server.py --port 18080 \
  --model Qwen4-35B-A3B-Uncensored-AD-IQ2_XS --efforts low,medium,high,xhigh --vision
```

Useful flags: `--n-ctx`, `--efforts low,high,xhigh`, `--vision`, `--tools none`
(the *mock* stops emitting tool calls, so a plain `run` gets a plain answer),
`--delay`, `--ttfb-fail` (accepts, never answers — the dead-tunnel case),
`--fail-after N`, `--context-error-after N` (returns a llama.cpp-style 400 on
chat request N, for the compact-and-continue path), `--auth-token`. There is no
`--slots` flag: the mock always reports a single slot.

**The mock's tool call must carry `description`.** crush's `bash` tool requires
both `command` and `description`; a call without `description` is rejected by
schema validation and the model gets `missing required parameter: description`
back, so nothing executes. Both harnesses were missing it and every offline
"tool use" result before the third pass was therefore meaningless. Verify a
tool actually ran by giving the command a side effect and checking for it
(`--command "touch /tmp/cc/RAN"`).

Two other tools in the same directory:

- `scripted_mock.py --rounds N` — emits N tool-call rounds before a final text
  answer, so a full agent loop can be driven deterministically. Pair it with a
  large `--command` output and a small `--n-ctx` to fill the window mid-turn and
  exercise auto-compaction (a request without tools always gets the plain-text
  answer, which is what a summary request needs).
- `misbehaving_mock.py` — answers **every** request, tools or not, with a tool
  call, the way a small quantised model sometimes does. This is the repro for
  the tool-less loop bug fixed in the third pass; a healthy build gives a
  bounded number of requests instead of hanging.

Then point a scratch server list at it and drive the CLI:

```bash
REPO=/mnt/shared/All-Projects/new-colab-crush-cli-project/crush-colab
mkdir -p /tmp/cc/{config,data,cache,proj} && cd /tmp/cc/proj && git init -q
cat > /tmp/cc/servers.env <<'EOF'
COLAB_AGENT_URL=http://127.0.0.1:18080
COLAB_AGENT_MODEL=
EOF
export XDG_CONFIG_HOME=/tmp/cc/config XDG_DATA_HOME=/tmp/cc/data \
       XDG_CACHE_HOME=/tmp/cc/cache CRUSH_COLAB_SERVERS=/tmp/cc/servers.env
"$REPO/bin/crush-colab" model list      # detection + status
"$REPO/bin/crush-colab" run "say hi"    # chat
```

The context-overflow path is exercised with a second mock on another port:

```bash
python3 work-status/tools/mock_llama_server.py --port 18083 \
  --model Overflow-Mock --n-ctx 98304 --tools none --context-error-after 2
# point a scratch servers.env at :18083 and run a prompt:
crush-colab run --yolo "Say exactly: OVERFLOW-OK"
# expect the final reply, not "Agent processing failed"; the mock log shows
# 400 (main turn) -> 200 (summary) -> 200 (continuation)
```

Built-in commands are checked in the TUI: Ctrl+P, Tab to the User list, and
confirm `/commit`, `/worktree`, `/verify`, `/storage`, … are present; Enter
runs one.

Storage is checked by pointing `-D` at a scratch directory:

```bash
crush-colab -D /tmp/cc/store run --yolo "say storage-ok"
ls /tmp/cc/store                 # crush.db, logs/, .gitignore
ls /tmp/cc/proj/.crush 2>/dev/null  # empty/absent
# then a TUI with the same -D and -c restores the session
```

Project-scoped failover is checked with two mocks and two servers in the list:
start A with `--delay 30 --tools none`, select it, send a prompt, kill A, wait
~75 s. The session should move to B and `.crush/crush.json` should name B while
the global config still names A.

`--delay 20` plus killing the process is how you exercise failover without two
Colab accounts.

## 3. Real Colab tunnel

```bash
CRUSH_COLAB_LIVE_URL=https://xxxx.trycloudflare.com \
  go test ./internal/llamaprops -run Live -v
```

Expect a line like:

```
live: model=Qwen4-35B-A3B-AD-IQ2_XS ctx=98304 vision=true tools=true thinking_off=true efforts=[low high xhigh] build=b12987-ef708d40d
```

Then the CLI and a short TUI session (below). A T4 answer takes 30–90 s with
reasoning at `xhigh`; give it time before assuming a hang.

## 4. Driving the real TUI (tmux)

This is how the interactive features were verified. Use a unique session name;
never `tmux kill-server`.

```bash
S=cc-test-$$
tmux new-session -d -s "$S" -x 120 -y 40 \
  "XDG_CONFIG_HOME=... /path/bin/crush-colab --cwd /tmp/cc/proj"
sleep 6
tmux send-keys -t "$S" Enter          # onboarding: pick the Colab model
tmux capture-pane -t "$S" -p | tail -30
```

Key syntax matters: `C-p` is Ctrl+P, `BTab` is Shift+Tab, `Space` expands the
selected chat block, `Tab` moves focus between editor and chat. Typing `ctrl+p`
as text goes into the editor. Dialogs absorb keystrokes for ~0.4–1.5 s after
opening; pause before navigating.

Checks worth doing in the TUI:

- onboarding offers "Colab N · model" first
- `C-p` → type `connect` → Enter opens the server dialog; rows show
  `96k · low/high/xhigh/off · vision`; pasting a dead URL reports why
- `BTab` three times: AUTO MODE → FULL ACCESS → OKAY!
- send a message: thinking collapsed ("Thought for Ns"), Space expands it
- ask for two subagents: sidebar shows "Subagents", reports arrive as turns

## 5. Packaging

```bash
./build.sh --all      # four binaries in bin/
./install.sh --binary # install the local one to ~/.local/bin
```

## What the tests do not cover

- Real network failures between Cloudflare and the notebook (only TTFB hang and
  process death are simulated).
- Mac hardware (cross-compiled only).
- Client/server mode.
- A real second Colab account (failover is drilled with two mock tunnels).