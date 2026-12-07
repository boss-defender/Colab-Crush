# Hardening round (2026-12-07, second pass)

The first pass shipped a working fork. This pass was four independent
adversarial audits of the fork's own changes (colab core, agent/compaction/
failover, TUI, upstream-regression + packaging), followed by a fix for every
real finding. Everything below was either reproduced before the fix or
verified after it.

## Data loss and corruption

1. **Joined continuation lines destroyed the URL.** The Colab notebooks print
   `COLAB_AGENT_URL=… \` newline `COLAB_AGENT_MODEL=…`, and both keys mapped to
   the same physical line. Any edit (`model add`, `/connect`) that set the
   model overwrote the URL line, leaving a block with no URL — the server
   silently disappeared. Reproduced, then fixed by making file edits
   segment-aware: `File.rewriteBlock` edits the exact `KEY=VALUE` segment,
   splitting a continued line into one key per line, and re-parses afterwards
   so line bookkeeping cannot drift.
2. **Removing a server left its secret behind.** `Remove` only blanked the URL
   and model, so a reused block kept the old `COLAB_AGENT_API_KEY`, name,
   effort and context overrides — and `Add` would happily send that token to
   the *new* host. Removal now clears every key the tool owns, and the
   regression test asserts the token is gone from the file.
3. **Bearer tokens were written to the probe cache.** `Endpoint` embeds
   `Server`; `endpoints.json` (0644) contained each API key in plaintext. The
   key is now `json:"-"`, verified by grepping the cache for a test token.

## Loops (the failure mode the user asked about)

4. **Overflow → compact → retry could run forever.** The context-overflow
   recovery re-queued the same call with no attempt counter, so a request that
   cannot fit (an oversized attachment, a window smaller than the system
   prompt) looped: summary, retry, 400, summary… Each attempt also nested
   another `Run` frame. Now: at most two overflow recoveries, attachments
   dropped on the retry, and the user sees a banner saying why.
5. **A failed or empty summary ended or erased the turn.** A summarize error
   returned from `Run` (turn dead) and an empty/refused summary advanced
   `SummaryMessageID` to nothing, so the session continued with no history.
   Now: a summarize failure keeps the turn alive (continuation is still
   queued when work was in flight), and an empty summary is rejected, leaving
   the previous summary in place with the transcript intact.
6. **One turn could chain compactions indefinitely.** A small model that
   redoes the same work every time it is handed a summary would restart
   itself forever ("the previous session was interrupted because it got too
   long"). A turn now stops after four auto-compactions, with an explanation
   instead of another cycle.
7. **Repeat-tool-call detection missed the common case.** The loop signature
   included the tool *result*, so a model re-running the same command whose
   output changes every time (a timestamp, a pid, "0 files changed") was never
   caught. A second, stricter signature now watches tool call + arguments
   alone, and a detected loop ends the turn with a visible note.
8. **The compaction prompt itself invited re-execution.** The summary
   instructions now say plainly that finished work is a record, not a task
   list, and that only pending todos are work to continue — the documented
   trigger for re-execution loops on smaller models.

## Correctness and safety

9. **AUTO MODE ran destructive commands unprompted.** The auto rung only asked
   when the blocked-command list matched, and that list has no `rm`, `mv`,
   `dd`, `chmod`, `kill`… so `rm -rf ~/projects` ran silently. A destructive
   command check (`shell.DestructiveReason`, including `git clean -f` and
   `git reset --hard`) now feeds the same danger channel, so auto asks.
10. **FULL ACCESS could reach root through a wrapper.** `sh -c 'sudo …'`,
    `timeout 5 sudo`, `nice -n 10 sudo`, `env FOO=1 sudo`, `find -exec sudo`,
    `\sudo`, `eval 'sudo …'`, backticks and `$( … )` all slipped past the
    escalation check, which only looked at the first word of a segment. The
    check is now quote-aware, recurses into shells, `eval`, substitution and
    `find -exec`, and skips wrapper flags and their operands. Covered by the
    extended escalation table.
11. **`RequiresRoot` was computed and then dropped** before the request, the
    event and the client conversion, so no UI could ever show that a prompt
    was asking to become root. Now propagated end to end.
12. **`model rm --noconnect --wait 0` removed every server** without probing
    (the deadline was checked before the first probe). The deadline is now
    consulted only after a probe has run.
13. **`COLAB_AGENT_DISABLED` barely did anything.** A disabled server was
    still probed, registered, shown in `/model`, and — worst — deleted by
    "remove disconnected servers" because it never answered. Disabled servers
    are now skipped by probing/registration, shown as `disabled` in
    `model list` and `/connect`, and left alone by pruning.
14. **A removed server stayed a registered provider**, so `/model` still
    listed it and a session pinned to it failed every turn with "provider not
    configured". Providers for missing slots are now deleted, the selection
    is repaired, and the session pin moves with it.
15. **`Refresh` mutated a published config**, which the store treats as
    immutable (readers hold the pointer). Selection changes now travel back
    through the store's copy-on-write mutators.
16. **Config load stalled on dead tunnels.** Unreachable probe results were
    never reused, so every load re-probed each dead server up to its timeout;
    `CRUSH_COLAB_PROBE_TIMEOUT` was declared but unread. Fresh results are now
    reused whether or not the tunnel answered, and the timeout is honoured.
17. **`/connect` could not accept a pasted URL** — bracketed paste arrives as
    `tea.PasteMsg`, which the dialog did not handle, so Ctrl+V did nothing.
    Verified fixed in a real terminal (tmux) with a raw paste sequence.
18. **Ctrl+D removed a server with no confirmation**, the dialog opened with
    no row selected (Enter did nothing), and a late probe result resurrected a
    dialog the user had dismissed. All three fixed and verified.
19. **Misc.** `mv`-style stale selection repair on load, UTF-8-safe label
    truncation, `/v1` URL normalisation for duplicates, legacy import no
    longer stops at the first (possibly empty) file, `$EDITOR` with arguments,
    `option default-mode auto|full` accepted in `crushrc`, `crush_info`
    reports auto/full, model-switch compaction now also applies in the
    in-process TUI (asynchronously, so the UI never blocks).
20. **The subagent gate was bypassed by `agent_dispatch`** (background
    subagents went straight to the server), and a failover cancelled the
    parent turn but not its detached subagents, which kept the slot busy.
    Both paths now go through the gate/cancel.

## Packaging

21. **`build.sh --test` never ran the tests** (`go vet` exits 1 on a
    pre-existing upstream warning and `&&` short-circuited). vet now filters
    that one known line and fails on anything else, then runs the suite.
22. **`build.sh --install` was broken on macOS** (`install -D` is GNU-only).
    Plain `mkdir -p` + `install -m` now.
23. **The build wrote caches outside the clone** (`../.gomodcache`). They live
    in `./.build/` now, gitignored, and the no-Go hint is OS-aware.
24. **Help text and examples said `crush`** where the command is
    `crush-colab`; `-c` (continue) no longer advertises a non-existent `-C`
    alias, and `-C` is the shorthand for `--cwd`.

## Verified after the fixes

- `./build.sh --test`: 78 packages, `ok`, exit 0.
- Offline end-to-end in the real TUI: onboarding, chat, `/connect` (paste,
  confirmation, prune row), removal of the *current* server followed by an
  automatic move to a surviving server and a completion of the next turn,
  `/model` status rows, Shift+Tab ladder, `/btw`, `-c`/`--cwd`.
- `model add` on a joined continuation line no longer clobbers the URL.
- Bearer tokens absent from the probe cache.
- Model switch in the same chat compacts for the new model: a session on a
  128k mock was switched to a 4k-window mock; the session gained a summary
  message, `SummaryMessageID` moved to it, and the token counters reset
  (`prompt_tokens = 0`). The next message answered on the new model without
  stopping.
- Live tunnel (user-provided): detection works (`Qwen4-35B-A3B-AD-IQ2_XS`,
  192k context, vision, efforts `low/high/xhigh/off`). A live *chat* turn
  could not be completed during this pass: the shared notebook answered
  `/health` and `/props` but returned Cloudflare 524s for chat requests while
  another agent was using it. The offline mock covers the same code path.
