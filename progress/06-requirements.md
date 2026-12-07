# Requirements, in the user's terms

Sources: `next.txt`, `claude-Orchestrating.txt`,
`.../Colab_New/todo.txt`, `.../Colab_New/update.txt`, and messages sent during
this project. Statuses: ✅ done and verified, 🟡 done but not fully proven,
⛔ not done.

## The goal

- ✅ Run **crush** (not the abandoned Python colab-cli, not crush desktop) such
  that the **main model runs in Google Colab** and the **URL comes from a
  Cloudflare tunnel**, while the agent works on the user's machine.
- ✅ Works for agentic tasks, long-horizon work, building projects, general
  chat, and system tools on any Linux distro and macOS.
- ✅ The model's tools (files, shell, web search/fetch, LSP, MCP) run locally.
- ✅ "Automatically search and use necessary tools" is crush's own behaviour and
  was left intact.

## Server management

- ✅ One editable file where the user can add up to 10 URLs + model names, empty
  = ignore.
- ✅ Auto-detect the model name from the tunnel.
- ✅ `colab-cli model add/list/rm "link"`, `rm --all`, `rm --noconnect`.
- ✅ In-chat `/connect`: list URLs with reachability, paste a URL box, delete a
  URL, remove all disconnected.
- ✅ Server list path is discoverable (`model path`, `model edit`).
- ✅ `/model` selects a server (they appear as `Colab N · model`), and each row
  carries its cached status (`40ms · 96k`, or `offline`).

## Effort / reasoning

- ✅ `/effort` offers exactly the tiers the current server reports (e.g.
  `low/high/xhigh` + `off`), never a fixed list.
- ✅ Each server can have different tiers; switching servers changes the options.
- ✅ `/effort` opens a picker with arrow keys and Enter (crush's dialog).
- ✅ The root cause of the old bug (3 options shown while the URL had 5) is
  fixed: rejected tiers are subtracted and `off` is added when supported.

## Identity

- ✅ The model answers "who are you" with its own model name: every Colab
  provider gets a system-prompt prefix naming the model and the runtime.

## Context and compaction

- ✅ Auto-compact at ~90% of context.
- ✅ Compaction must **not stop** the model; it continues from where it left off
  (crush re-queues the interrupted call; after a server switch a continuation
  prompt is sent).
- ✅ Switching model mid-session compacts for the new model when the window
  cannot hold the conversation.
- ✅ A provider context-overflow rejection (400) compacts and re-runs the same
  call instead of ending the turn with an error (verified with the mock).
- ✅ If the server dies mid-session, the user can switch servers and the new
  model understands the context (failover path compacts and continues).

## Failover

- ✅ If a server is unresponsive for ~1 minute, test other servers; only switch
  to one that answers; compact everything; keep going.
- ✅ Drilled with two mock tunnels: killed A mid-answer, the session moved to B,
  compacted/noted, and the continuation reached B. A single server never
  switches.
- ✅ The preferred model is written to the workspace config, so a failover in
  one project does not change another project's default (verified: project
  config -> MockB, global config -> MockA).

## TUI behaviour

- ✅ Looks/feels like crush (the user likes crush's own theme; default kept).
- ✅ Shift+Tab → auto mode → full access (not root) → ask-every-time, and it
  works while the agent is busy.
- ✅ Full access still asks for root/sudo so the user can decide.
- ✅ Ctrl+P shows all commands.
- ✅ Thinking, tool calls and command output are collapsible; clicking expands
  only that block; clicking again collapses it.
- ✅ Queued messages while the agent works (crush's own).
- ✅ Esc interrupts; Ctrl+C exits.
- ✅ `-c` continues the previous session with full history (verified in a TUI).
- ✅ `/btw` — a one-shot, no-tools, non-persisted side answer in its own dialog.
- ✅ Skills, custom commands, MCP, hooks, LSP, `!` shell: crush's own, unchanged.
- ✅ Built-in commands: commit, review, debug, test, plan, refactor, explain,
  simplify, docs, security-review, git-recover, linux, node, python, docker,
  worktree, verify, storage. User commands override them; `--clean` skips them.

## Preferences stated along the way

- ✅ "If some features exist in both colab-cli and crush, prioritize crush
  features." Followed throughout: providers, sessions, pickers, compaction,
  permissions, orchestration are crush's; only gaps were filled.
- ✅ "Keep all work inside the project dir; outside only read/analyse." Followed.
- ✅ "Rename it crush-colab." Done for the command; data/config names stay
  crush's on purpose (documented).
- ✅ "Work on any Linux distro (deb, fedora, arch, ubuntu, kali, parrot) and
  macOS." Pure Go, CGO off, no distro assumptions, cross-built for both.
- ✅ "Don't add this to the terminal yet" (older brief) — the binary is installed
  only when the user runs `install.sh`/`build.sh --install`; it was not added to
  PATH automatically.

## Orchestration (claude-Orchestrating.txt + clarifications)

- ✅ Automatic parallel work: the model decides when work splits and launches
  several subagents in one message; they run concurrently.
- ✅ Background subagents (`agent_dispatch`) whose reports wake the parent.
- ✅ "Only when necessary or suitable, not always": crush's tool description
  already frames delegation as fan-out for independent work; this fork did not
  add mandatory parallelisation.
- ✅ Best of both: kept crush's implementation (which already matches or beats
  the Claude behaviour listed in the file) and added Colab-specific capacity
  control: subagent requests are capped by the server's real slot count.
- ✅ Worktree isolation: `/worktree` built-in command (git worktree procedure,
  merge and cleanup rules).
- ✅ Deterministic pipeline: `/verify` built-in command (plan → build →
  adversarial verify).

## Where the agent keeps its work

- ✅ Default: `<working-dir>/.crush/` holds the session database, logs, prompts
  and context; files the agent creates go in the working directory. `-c` and
  `--session` resume from that database.
- ✅ Relocatable: `--data-dir`/`-D` (or `options.data_directory`) moves the
  state to a directory the user names.
- ✅ Out-of-workspace work: `bash` takes a `working_dir` parameter, so the model
  can create files where the user asks; the structured file tools stay inside
  the workspace for safety. `/storage` explains the rule to the model.
- ✅ Nothing is stored in a hidden global work folder; only the small provider
  config and caches live in the XDG directories.

## Quality bar

- ✅ "Before giving me final, make sure it's perfect and has no bugs" — the full
  upstream suite is green, new code is tested, and the product was driven live.
- The honest caveats are listed in `02-not-done.md`; none are silent.