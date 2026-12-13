# crush-colab

**Run the model on a free Google Colab GPU. Run everything else on your own
machine.**

crush-colab is [crush](https://github.com/charmbracelet/crush) — Charm's
terminal AI coding agent — pointed at a model served from a **Google Colab**
notebook. The notebook runs `llama-server` (llama.cpp) on a T4 and publishes it
through a **Cloudflare quick tunnel**; crush-colab treats that tunnel as an
ordinary provider. The model thinks on the Colab GPU, every tool — files,
shell, LSP, web, MCP — runs locally, on any Linux distribution or on macOS.

```
┌────────────────────┐   HTTPS (trycloudflare)   ┌───────────────────────┐
│ crush-colab (you)  │ ────────────────────────▶ │ llama-server on Colab │
│  TUI + tools       │ ◀──────────────────────── │  T4 GPU, GGUF model   │
└─────────┬──────────┘   /v1/chat/completions    └───────────────────────┘
          │ tools run here, on your machine
          ▼
   files · shell · LSP · MCP · web · todos · subagents
```

Because the model is just an OpenAI-compatible endpoint to crush, you get a
full agentic coding CLI — long-horizon tasks, whole projects, general chat,
or "use `nmap` on this host" — without paying for API tokens, and without
sending your source code to a third party. The only outbound traffic is the
conversation itself, over your own tunnel.

> **Any model works.** Anything a Colab notebook can serve over llama.cpp:
> Qwen, Gemma, Mistral, DeepSeek, a fine-tune, a quantised monster. crush-colab
> asks the tunnel what it is serving and configures itself accordingly.

---

## Contents

- [Requirements](#requirements)
- [Install](#install)
- [Quick start](#quick-start)
- [The server list](#the-server-list)
- [Managing servers](#managing-servers)
- [What gets detected automatically](#what-gets-detected-automatically)
- [Reasoning effort](#reasoning-effort)
- [Sessions and where your work is stored](#sessions-and-where-your-work-is-stored)
- [Context, compacting and long-horizon runs](#context-compacting-and-long-horizon-runs)
- [When a Colab server dies](#when-a-colab-server-dies)
- [Permissions](#permissions)
- [Orchestration: parallel subagents](#orchestration-parallel-subagents)
- [Tools](#tools)
- [Using the TUI](#using-the-tui)
- [Command-line reference](#command-line-reference)
- [Environment variables](#environment-variables)
- [Security](#security)
- [Troubleshooting](#troubleshooting)
- [Building from source](#building-from-source)
- [Uninstall](#uninstall)
- [Known limitations](#known-limitations)
- [Credits](#credits)

---

## Requirements

**To run:**

- Linux (any distribution — Debian, Ubuntu, Fedora, Arch, Kali, Parrot, …),
  macOS, or Windows, on x86-64 or arm64.
- A Colab notebook serving an OpenAI-compatible `llama-server` behind a
  Cloudflare tunnel, with the tunnel URL.
- Nothing else. The binary is static, CGO-free, and has no runtime
  dependencies. No root, no daemon, no Python.

**To build from source:** Go 1.27.4 or newer. The repository ships a
project-local toolchain path (see [Building from source](#building-from-source)),
so a system Go is optional.

**Windows** is built by `./build.sh --all` (`crush-colab-windows-amd64.exe` and
`crush-colab-windows-arm64.exe`). The shell tool uses the same POSIX emulation
crush uses upstream, so commands written for Linux/macOS work in Windows
Terminal without a separate PowerShell dialect. Native Windows programs are
run through `PATH` (`command -v`, `.exe` suffix, case-insensitive lookup).

---

## Install

### From source

```bash
git clone <this repo> && cd crush-colab
./build.sh --install          # builds, then installs to ~/.local/bin
```

`install.sh` does the same and can target anywhere without root:

```bash
./install.sh                  # -> ~/.local/bin/crush-colab
./install.sh --prefix /opt    # -> /opt/bin/crush-colab
./install.sh --binary         # install the already-built ./bin/crush-colab
```

Make sure the target directory is on your `PATH` — both scripts print the line
to add if it is not.

### Where does the Colab notebook come from?

The notebook is yours; crush-colab only needs what it publishes. Any notebook
that runs `llama-server` and prints a `https://*.trycloudflare.com` URL works.
The tunnel is what makes the model reachable from your machine — `llama-server`
binds to `127.0.0.1` inside Colab, and `cloudflared` exposes it.

---

## Quick start

```bash
# 1. Install
./build.sh --install

# 2. Start your Colab notebook and copy the trycloudflare URL it prints

# 3. Tell crush-colab about it
crush-colab model add https://your-words-here.trycloudflare.com

# 4. Go
crush-colab
```

Step 3 asks the tunnel what it is serving, so the model name, context window,
vision support and reasoning levels are filled in for you. It also makes the
Colab model the default selection, so a fresh install with one working tunnel
opens ready to chat.

Running `crush-colab` before adding any server also works: there is no
provider sign-in to get through — the TUI opens normally, and you connect a
Colab server later with Ctrl+P → **Connect a Colab Server** (`/connect`).

Then just talk to it:

```
> summarise this repository and tell me what it does

> find every place we read an environment variable, and list the ones with no
  default

> scan 10.0.0.0/24 for open web ports and tell me what is running

> write me a systemd timer that rotates these logs weekly, then set it up
```

---

## The server list

Every tunnel lives in one plain text file: **up to ten servers, hand-editable,
created by the first `model add`**. Nothing rewrites it behind your back, and
your comments and ordering survive edits.

```bash
crush-colab model path      # print where it is
crush-colab model edit      # open it in $EDITOR
```

Default location: `~/.config/crush-colab/servers.env`
(override with `CRUSH_COLAB_SERVERS`).

```ini
# 1)
COLAB_AGENT_URL=https://shareholders-alaska-industries-farmer.trycloudflare.com
COLAB_AGENT_MODEL=

# 2)
COLAB_AGENT_URL=https://another-tunnel.trycloudflare.com
COLAB_AGENT_MODEL=Qwen3.5-9B-Uncensored
COLAB_AGENT_NAME=Gemma

# 3)
COLAB_AGENT_URL=
COLAB_AGENT_MODEL=
```

**An empty URL means "ignore this block"** — that is how the template ships ten
ready slots without ten dead servers.

### Keys

| Key | Meaning |
| --- | --- |
| `COLAB_AGENT_URL` | the tunnel URL (**required**) |
| `COLAB_AGENT_MODEL` | model id. Optional — leave it empty and the name is read from the tunnel |
| `COLAB_AGENT_NAME` | the label shown in the UI (defaults to host, then model) |
| `COLAB_AGENT_API_KEY` | bearer token, if your notebook requires one |
| `COLAB_AGENT_CONTEXT_WINDOW` | override the detected window |
| `COLAB_AGENT_MAX_OUTPUT` | override the detected max output |
| `COLAB_AGENT_EFFORT` | pin a reasoning tier |
| `COLAB_AGENT_TAGS` | free-form tags for your own bookkeeping |
| `COLAB_AGENT_DISABLED` | `1` keeps the entry but never uses it (and protects it from pruning) |

The parser is forgiving: numbered keys (`COLAB_AGENT_URL_3=…`), `export`
prefixes, quotes, backslash line-continuations, `#` comments, CRLF line endings
and mixed styles all work. The names the older Python `colab-cli` used are
accepted too, so

```bash
crush-colab model import      # pull tunnels out of ~/.config/colab-cli/models.env
```

migrates an existing setup in one step.

---

## Managing servers

```bash
crush-colab model list                  # every server, live status
crush-colab model list --no-probe       # what is configured, no network
crush-colab model list --json           # machine-readable
crush-colab model add <url> [model-id]  # add (model detected if omitted)
crush-colab model add <url> --name Gemma
crush-colab model rm <url|host|model|number>
crush-colab model rm --all              # remove everything
crush-colab model rm --noconnect        # remove only the ones not answering
crush-colab model rm --noconnect --wait 30s
```

`model list` prints reachability, latency, context window, max output, vision
support and the reasoning tiers each server accepts:

```
Colab model servers (2 configured, 1 answering)

 ● 1  Qwen4-35B-A3B-AD-IQ2_XS
      https://….trycloudflare.com
      ready · 1130ms
      context 192k · max out 8k · vision · effort low/high/xhigh/off
 ○ 2  dead-tunnel-test-abc.trycloudf…
      offline
      tunnel no longer exists (the Colab session probably restarted)
```

`rm --noconnect` re-probes for `--wait` (default 10s) before deciding, and
**never touches a disabled or hand-edited-aside entry** — only servers it
actually asked.

### In the TUI: `/connect`

`/connect` (or **Ctrl+P** → "Connect a Colab Server") does all of it
interactively:

- every server listed with its status and detected capabilities
- a box to **paste a new tunnel URL** — it is tested as you add it, and if it
  is not answering you are told why (expired tunnel, wrong path, needs a key)
- **Enter** to use a server, **Ctrl+D** to remove one (asks first), **Ctrl+R**
  to re-check everything
- a **"remove disconnected servers"** row that appears whenever something is
  offline

### Choosing a model: `/model` (Ctrl+L)

Every Colab server appears in crush's normal model picker as `Colab N · model`,
annotated with its cached state — `40ms · 96k` when it answers, `offline` when
it does not — so you can switch without opening `/connect` first.

---

## What gets detected automatically

Everything comes from the tunnel itself, so there is nothing to configure:

| What | Where it comes from |
| --- | --- |
| model name | `/props` (`model_alias`), then `/v1/models` |
| context window | `/props` `default_generation_settings.n_ctx`, `/v1/models` `meta.n_ctx` |
| max output | generation settings, else a quarter of the window |
| vision | `/props` modalities, `/v1/models` architecture, or the model name |
| tool calling | `chat_template_caps.supports_tools`, the chat template, else assumed |
| reasoning tiers | `chat_template_caps.reasoning_effort_levels`, minus `…_rejected`, else scanned from the chat template |
| thinking off | `enable_thinking` in the template, or `off` among the accepted tiers |
| server slots | `/props` `total_slots` (sizes subagent fan-out) |

Both the OpenAI `{"data":[…]}` and llama-server's own `{"models":[…]}` shapes
are read, as is a bare JSON array.

Detected state is cached for 45s and refreshed in the background, so the UI
never waits on a tunnel. A server that answers `/health` but not `/props` still
works — you simply get conservative defaults.

---

## Reasoning effort

`/effort` offers **exactly the tiers the current server accepts**. A server
advertising `low, high, xhigh` shows those three plus `off`; a server with no
effort support shows no dialog at all. Each server is independent, so switching
servers changes the choices — this is the bug the older Python CLI had, where
the picker always showed a fixed set.

Requests carry both spellings llama.cpp understands:

```json
{"reasoning_effort": "high",
 "chat_template_kwargs": {"enable_thinking": true, "reasoning_effort": "high"}}
```

`off` maps to `enable_thinking: false`, so a thinking model can be told to stop
thinking — which is often much faster for simple questions.

---

## Sessions and where your work is stored

**Everything for a project stays in the project.** Start crush-colab in a
directory and its state lives in `<project>/.crush/`:

```
<project>/.crush/
  crush.db      sessions, messages, prompts, context, todo state
  logs/         crush.log
  .gitignore    written automatically, so you never commit your session
```

Files the agent creates go in the project directory you opened. This is the
rule: **the working directory is the directory you opened the terminal in.**

To keep that state somewhere else, say so explicitly:

```bash
crush-colab -D /path/to/store        # sessions, logs and context live there
```

or set `options.data_directory` in `.crush/crush.json`. Change it before
starting, not mid-session. When you use `-D`, the project directory itself is
left clean — no `.crush/` appears in it at all.

To make the **agent** work somewhere other than the current project, simply ask
it. It will use that directory (via `bash` with an explicit working directory,
or absolute paths) and will ask before writing outside the workspace you named.
`/storage` in the command palette explains the same rules to the model.

### Coming back to a session

```bash
crush-colab -c                       # continue the most recent session
crush-colab --session <id>           # continue a specific one
crush-colab session list             # what is there
crush-colab session last             # details of the most recent
crush-colab session show <id>
crush-colab session rename <id> "Fix the flaky build"
crush-colab session delete <id>
```

`-c` restores the **full transcript and model context**, so you can shut the
terminal down mid-task and pick it up later exactly where it stopped.

> Note: `-c` means *continue* (as in Claude Code). The directory flag moved to
> `--cwd`, short form `-C`.

---

## Context, compacting and long-horizon runs

The single most important behaviour for long agentic work is that **compacting
never ends your task.**

- **Auto-compact** runs when a session has used 85% of the model's window,
  leaving 15% for the next request and its completion. Set another percentage
  with `option auto-summarize-threshold 80` in `crush.sh`, or
  `"auto_summarize_threshold": 80` in `crush.json`. A very small window keeps
  a floor so the summary request itself still fits.
- **Compaction keeps the working set.** Recent turns are retained verbatim
  (sized to the model's window) and only the older region is summarised, so the
  model resumes the actual steps it was in the middle of instead of somebody
  else's description of them. A previous checkpoint is merged rather than
  compressed again.
- **Stale tool output is pruned from the request**, not from storage. A file
  read or command output that mattered one step ago stops consuming the window;
  the tool call stays, so the model can run it again if needed.
- **The summary request is bounded** to what the remaining window can carry, so
  compaction cannot fail as "too long" on a nearly full session.
- **The replaced transcript is kept on disk** under
  `.crush/compaction/<session>/` (or your data directory), capped at a few
  files, and the checkpoint records its path. The model can look up an exact
  error string or file body instead of guessing.
- **On model switch** a meaningful conversation is re-summarised for the new
  model in the same session, even if the old window had room; a short chat is
  kept verbatim. If the old model's turn is still running, compaction waits for
  it to finish and then prepares the next turn for the new model.
- **A turn stopped to make room is re-queued inside the same turn**, with the
  same prompt, and carries on from where it was. You do not have to retype
  anything or say "continue".
- **A response cut off at the output token limit is continued automatically**,
  bounded to three continuations. A reasoning-heavy quantised model that spends
  its whole output budget thinking gets a prompt to conclude and answer rather
  than a silent `TRUNCATED` end. The transcript still shows what happened, with
  "Response continued" in the banner.
- **A request the server rejects as too large** is compacted and retried rather
  than surfaced as a failed turn.
- **After a server switch** the new model receives a continuation prompt that
  explains the move and tells it to pick up the work rather than start over.

Both `-c` and compaction use crush's own summarizer, so `/compact` and the
pre/post-compact hooks behave exactly as they always have.

**Loops are bounded**, deliberately:

- a summary that comes back empty is **rejected**, so the conversation is never
  replaced by nothing;
- a request the server keeps rejecting is retried at most twice without its
  attachments, then ends with an explanation;
- if one turn has to compact more than four times it stops with a clear note
  instead of restarting itself forever;
- a model that keeps calling the same tool with the same arguments is stopped
  as a loop — even when the tool's output changes every time (a timestamp, a
  pid, "0 files changed") — with a note saying why;
- a model that answers a **tool-less** request (a summary, a title) with a tool
  call is stopped immediately rather than looping, which is what a small
  quantised model will occasionally do.

---

## When a Colab server dies

Free Colab sessions end, tunnels expire, GPUs get reclaimed. crush-colab
handles it without losing your work:

1. A server is declared gone after **60 seconds of silence** (one cheap
   `GET /health` every 5s, which keeps working while the model generates).
2. It only switches to a server that **just answered a probe** — never to one
   it merely hopes is alive.
3. With **only one server configured nothing happens**: waiting beats switching
   to nowhere.
4. On a switch it cancels the in-flight turn, moves the session (and the
   project's default model), **compacts the conversation**, leaves a note
   explaining the move, and lets the model carry on:

```
Your previous server (…) stopped responding, so this session moved to
Qwen4-35B-A3B-AD-IQ2_XS and the conversation above was carried over to the new
model. Continue the task you were on from where it stopped. Do not redo work
that is already finished.
```

The new default is written to the **project's** config (`.crush/crush.json`),
not the global one, so a failover in one project does not change another
project's default.

For a multi-account setup (two Colab notebooks, two tunnels), just add both and
this is automatic. `CRUSH_COLAB_AUTO_CONTINUE=0` switches servers without
auto-continuing the task.

---

## Permissions

**Shift+Tab** walks the ladder, and keeps working while the agent is busy:

| Rung | Behaviour |
| --- | --- |
| **ask every time** | every tool use asks first |
| **auto** | routine work runs itself; destructive commands still ask |
| **full access** | everything runs, including destructive commands — but privilege escalation still asks, so becoming root stays your decision |

Escalation detection is not a string match. Under **full access**, a command is
still stopped if it reaches for root through `sudo`, `su`, `doas`, `pkexec`,
`run0`, an absolute path (`/usr/bin/sudo`), an assignment (`FOO=1 sudo …`), a
wrapper (`env`, `nice`, `timeout`, `xargs`, `command`), a shell (`sh -c`,
`bash -lc`), a here-string (`bash <<< "sudo id"`), `eval`, a substitution
(`$(…)`, backticks, process substitution), or `find -exec`.

`-y` / `--yolo` skips prompts and blocks dangerous commands; `-yy` allows
dangerous commands too. **Ctrl+Y** toggles YOLO from inside the TUI, and
`--normal` asks again even when the default is yolo. Plan mode lives on
**Ctrl+P → "Plan Mode"** (it is no longer a Shift+Tab stop).

---

## Orchestration: parallel subagents

Delegation is crush's and it is **automatic** — nothing to switch on. The model
decides when a task splits into independent pieces, launches several `agent`
calls in one message, and they run concurrently. `agent_dispatch` starts a
subagent in the background and its report wakes the parent turn; `agent_send`
steers a running one; `agent_status` lists them in the sidebar. Each subagent
can be given its own model.

The fork adds one thing a remote single-slot GPU needs: **fan-out is sized to
what the server can actually serve.** The slot count comes from `/props`
(`total_slots`), so a single-slot Colab notebook runs subagents one at a time
instead of queueing five requests behind each other, and a notebook started
with `--parallel 4` gets four.

`/worktree` (built-in command) teaches the model the `git worktree` pattern for
isolated parallel writers, and `/verify` encodes plan → build → adversarial
review for work that warrants it.

---

## Tools

The model can use everything crush can, all of it running on **your** machine:

| Area | What is available |
| --- | --- |
| Files | read, write, edit, multi-edit, glob, grep (`ripgrep` when installed) |
| Shell | `bash`, with background jobs, long-running commands and output streaming |
| Web | fetching and search, through crush's fetch tool |
| Code intelligence | LSP: definitions, references, diagnostics, rename, formatting |
| Extensibility | MCP servers, hooks, skills, custom commands, plugins |
| Planning | a built-in todo list the model maintains across a long task |
| Subagents | parallel and background agents, sized to your server |

Because the shell tool is a real shell in your project directory, **anything
installed on your system is a tool**: `nmap`, `ffmpeg`, `docker`, `kubectl`,
`terraform`, `psql`, `git`, your own scripts. If a tool is missing the agent
will usually say so rather than pretend.

### Built-in commands

Shipped in the binary, available from **Ctrl+P** like any other command — a
command of the same name in `~/.config/crush/commands` overrides one, and
`--clean` skips them all:

`/commit` `/review` `/debug` `/test` `/plan` `/refactor` `/explain`
`/simplify` `/docs` `/security-review` `/git-recover` `/linux` `/node`
`/python` `/docker` `/worktree` `/verify` `/storage`

---

## Using the TUI

| Key | Does |
| --- | --- |
| **Shift+Tab** | cycle the permission ladder (ask → auto → full access) |
| **Ctrl+P** | command palette: every command, mode and skill |
| **Ctrl+L** | model picker |
| **Ctrl+S** | sessions |
| **Ctrl+T** | toggle tasks (to-dos and the message queue) |
| **Ctrl+Y** | toggle YOLO |
| **Ctrl+N** | new session |
| **Ctrl+O** | open the message in your `$EDITOR` |
| **Ctrl+G** | more key hints |
| **Ctrl+Z** | suspend |
| **Tab** | move focus between the editor and the chat |
| **Space** | expand or collapse the block under the cursor |
| **Enter** | send |
| **Esc** | interrupt the model |
| **Ctrl+C** | cancel the current turn; twice quits |
| **/** | command palette |
| **@** | mention a file |
| **Ctrl+F** / **Ctrl+V** | attach an image / paste one from the clipboard |
| **!command** | run a local shell command without involving the model |

- **Thinking, tool calls and command output are collapsible**, individually —
  click one, or select it and press Space. Collapsing a tool call does not
  collapse the reasoning above it.
- **Type while the agent works.** Messages queue and are delivered at a
  sensible moment — sometimes immediately, sometimes when the current turn
  finishes. The queue is visible on Ctrl+T.
- **`/btw`** (Ctrl+P → "Ask a Side Question") answers a quick question using
  the session's context, with no tools and without writing anything to the
  conversation. The answer appears in its own dialog and disappears when you
  close it.
- **Images**: if the model reports vision support you can attach an image the
  same way crush does.

---

## Command-line reference

```bash
crush-colab                                  # interactive TUI
crush-colab run "prompt"                     # one-shot, prints the answer
cat file | crush-colab run "summarise this"  # pipe a prompt in
crush-colab run --quiet "prompt"             # no spinner
crush-colab run --verbose "prompt"           # show logs
crush-colab run --reasoning-effort high "…"
```

### Commands

| Command | Does |
| --- | --- |
| `model add\|list\|rm\|edit\|path\|import` | manage Colab servers (above) |
| `session list\|show\|last\|rename\|delete` | manage saved sessions |
| `models` | every model from every known provider |
| `run [prompt…]` | one-shot, non-interactive |
| `projects` | project directories crush-colab has seen |
| `stats`, `usage [provider]` | token usage and provider quota |
| `logs` | view crush's log |
| `dirs` | print config and data directories |
| `server` | run the client/server backend (advanced) |
| `login` / `logout` / `plugin` / `update-providers` / `completion` | as in crush |

### Flags

| Flag | Meaning |
| --- | --- |
| `-c`, `--continue` | continue the most recent session |
| `--session <id>` | continue a specific session |
| `-C`, `--cwd <dir>` | the workspace directory |
| `-D`, `--data-dir <dir>` | where sessions, logs and context are kept |
| `-y`, `--yolo` | skip prompts, block dangerous commands (`-yy` allows them) |
| `--normal` | ask again, overriding a yolo/sysadmin default |
| `-d`, `--debug` | debug logging |
| `--clean` | ignore all config, plugins, skills, commands and sessions |
| `--prompt name=path` | replace a built-in prompt for this run |

`crush-colab --help` and `crush-colab <command> --help` list everything.

---

## Environment variables

| Variable | Meaning |
| --- | --- |
| `CRUSH_COLAB_SERVERS` | path to the server list (default `~/.config/crush-colab/servers.env`) |
| `CRUSH_COLAB_OFF` | `1` disables the Colab layer entirely |
| `CRUSH_COLAB_AUTO_CONTINUE` | `0` switches servers without auto-continuing the task |
| `CRUSH_COLAB_PROBE_TIMEOUT` | per-server probe budget in seconds (default 4, minimum 0.5) |
| `CRUSH_COLAB_LIVE_URL` | used by the test suite to probe a real tunnel |

crush's own variables (`CRUSH_*`, editor, proxy settings) apply unchanged.

---

## Security

**A Cloudflare quick tunnel is public.** Anyone who has the URL can use the
model running on your Colab GPU, and the URL is not secret once it is in your
shell history or a log. Treat it like a temporary public endpoint:

- **Add a bearer token if your notebook supports one**, and put it in
  `COLAB_AGENT_API_KEY`. crush-colab sends it as `Authorization: Bearer …` and
  reports "this tunnel wants an API key" instead of silently failing.
- Stop the Colab notebook when you are done. The tunnel dies with it.
- Do not paste a tunnel URL anywhere public.

**Nothing runs without your say-so.** The default permission mode asks before
tool use; the ladder above is explicit, and privilege escalation always asks,
including under full access. The file tools are confined to the workspace;
`bash` can go wider, which is the point — and is why the prompt is your
guardrail.

**Your code stays yours.** The conversation goes to your own tunnel; crush's
telemetry and provider logins are unchanged from upstream crush and can be
turned off there as usual.

---

## Troubleshooting

**"tunnel no longer exists (the Colab session probably restarted)"**
The notebook stopped or the quick tunnel rotated. Colab prints a **new** URL
every time it starts. Re-run `crush-colab model add <new-url>`, or paste it in
`/connect` and remove the stale entry (`rm --noconnect`).

**Cloudflare returns 524 / times out**
The tunnel is up but the notebook is not answering — usually because another
request holds the single slot, the model is still loading, or the Colab runtime
is out of memory. Check the notebook's own cell output. A T4 answering with
reasoning at `xhigh` can legitimately take 30–90 seconds; give it time before
assuming a hang. `/effort` → `off` or `low` is much faster for small tasks.

**The model answers, but at a crawl**
Everything shares one T4 and one slot. Ask for less reasoning effort, or run
two Colab accounts (two tunnels, both in the server list) and use one per
project.

**"missing required parameter: description"** in a tool result
A model emitted a tool call without a required field. crush reports the
validation error back to the model so it can correct itself — this is normal
behaviour, not a crash.

**The agent seems to stop right after compacting**
It should not: a turn cut short to make room is re-queued and continues. If you
see it end instead, you are likely on an older build — see
[Context, compacting and long-horizon runs](#context-compacting-and-long-horizon-runs).

**It keeps calling the same tool**
By design that stops after a few repeats with a "Stopped a repeating loop"
note. Tell the model what to do differently, or start a fresh session.

**Ctrl+C does not quit**
The first Ctrl+C cancels the current turn; press it again to exit. Esc
interrupts without quitting.

**It cannot write where I asked**
The file tools stay inside the workspace. Name the directory in your request
and the agent will use `bash` there — and will ask before writing somewhere you
did not name.

**Where are the logs?**
`<project>/.crush/logs/crush.log`, or `<data-dir>/logs/crush.log` with `-D`.
`crush-colab logs` prints them.

---

## Building from source

```bash
./build.sh                 # this machine  -> bin/crush-colab
./build.sh --all           # linux+macOS+Windows, amd64+arm64 -> bin/
./build.sh --install       # build, then install to ~/.local/bin
./build.sh --test          # go vet + the full unit suite
```

The build looks for a project-local Go toolchain in `./.toolchain` or
`../.toolchain` first, then falls back to `go` on your `PATH`. All build caches
stay inside `./.build/`, so a clone is self-contained and leaves nothing in
`~/go` or `~/.cache`. Output is static and CGO-free, so the binaries run on any
distribution and on either macOS architecture.

Running the tests:

```bash
./build.sh --test                                  # vet + everything
go test ./internal/colab/ ./internal/llamaprops/   # the Colab layer
CRUSH_COLAB_LIVE_URL=https://….trycloudflare.com \
  go test ./internal/llamaprops -run Live -v       # against a real tunnel
```

The repository is a fork of crush with the first commit kept pristine, so
`git log --oneline` and `git diff <first-commit>..HEAD` show exactly what this
fork changed.

---

## Uninstall

```bash
rm ~/.local/bin/crush-colab          # the binary (or wherever you installed it)
rm -rf ~/.config/crush-colab         # the server list
rm -rf .crush                        # per-project session state (per project)
```

If you used `-D`, remove that directory too. Nothing else is installed.

---

## Known limitations

Honest list, so nothing surprises you:

- **Windows is built and compile-tested**, and the shell layer has Windows
  tests, but the full Colab loop has not been exercised on a physical Windows
  machine in this fork. Linux and macOS are the primary targets. Report a
  Windows-specific issue with `crush-colab --version` and the terminal name.
- **`/btw` is not streamed** — the side answer appears when the model finishes
  rather than token by token. On a single-slot server a side question also
  waits behind any running turn.
- **Worktree isolation is a command, not an enforced mode.** `/worktree` teaches
  the model the pattern; the agent tool does not force every writing subagent
  into its own checkout.
- **The health watchdog keys off `/health` alone.** On a busy single-slot
  server a non-200 `/health` during a very long generation could in principle
  trigger a switch. Not observed; documented rather than guessed at.
- **Client/server mode** (`crush-colab server`) does not support `/connect` —
  the server would need a reload to see a new provider. The normal in-process
  mode is unaffected.
- **`-c` changed meaning** to *continue*; scripts that used `-c /path` must use
  `-C /path` or `--cwd /path`.
- **A quick tunnel URL changes every time the notebook starts.** There is no
  way around this with `cloudflared` quick tunnels; use a named tunnel if you
  need a stable hostname.

---

## Credits

crush-colab is a fork of [charmbracelet/crush](https://github.com/charmbracelet/crush),
which is where the agent loop, the TUI, the tools, sessions, LSP, MCP, skills
and hooks come from — nearly all of it. The Colab provider, the server list,
tunnel detection, failover, the permission ladder, the compaction-continuation
and loop bounds, the built-in commands and the storage rules are this fork's
additions. crush is MIT licensed; this fork keeps that licence.
