# What is not done

Everything the user asked for is implemented and was exercised. What follows
is either deliberately out of scope or a limitation worth knowing. The second
pass (`09-hardening.md`) closed the correctness gaps this file used to list
around compaction, loops, permissions and server removal.

**Third pass (`10-final-pass.md`) note.** The two items below that used to
describe unverified work are now verified: a live chat turn and a live tool
turn were both re-run against a real Colab tunnel, and the offline mocks were
repaired so that their tool tests actually execute a command. The third pass
also fixed an unbounded loop that the earlier passes had not found; see
`10-final-pass.md` §2.

## Deliberately implemented as commands, not engine features

1. **Worktree isolation** is the `/worktree` built-in command. It teaches the
   model the `git worktree` procedure and the merge/cleanup rules, but the
   agent tool does not force every write subagent into its own worktree.
   Enforcing it would change `agent_dispatch`'s schema and every VCR cassette;
   with a single-slot Colab server parallel writes are rare anyway.
2. **Deterministic orchestration pipeline** is the `/verify` built-in command
   (plan → build → adversarial verify). The user asked for orchestration that
   is automatic and only happens when suitable, so it is guidance the model can
   choose, not a mandatory workflow script.
3. **No custom Colab theme.** The user said they like crush's own theme, so the
   default (`charmtone-panther`) is intentional.

## Known limitations, by design

4. **Client/server mode** (`CRUSH_CLIENT_SERVER`): `/connect` mutates the local
   config, and the server process would need a reload to see a new provider.
   `/btw` works there (it has an RPC); `/connect` does not. The default
   in-process mode (what the user runs) is unaffected.
5. **`-c` changed meaning** from `--cwd` to `--continue`. `--cwd` still works.
   Scripts that used `-c /path` must switch to `--cwd /path`.
6. **Shift+Tab no longer stops at plan mode.** Plan mode is on Ctrl+P. This was
   the user's explicit request for a three-rung permission ladder.
7. **The failover loop pings `/health` every 5 s** while a Colab model is
   selected. Cheap (it does not touch the model and keeps the tunnel warm), but
   it is a continuous request; `CRUSH_COLAB_AUTO_CONTINUE=0` only disables the
   continuation, not the probing.
8. **Windows is not covered.** The brief asked for Linux distros and macOS;
   crush supports Windows, and nothing in the Colab layer is
   platform-specific, but it was not built or tested there.
9. **`/btw` is not streamed.** The answer appears when the model finishes, in
   its own dialog, rather than token by token. On a single-slot server a side
   question also waits behind any running main turn, like every other request.
10. **Failover was drilled with two mock tunnels, not two real Colab accounts.**
    The request/SSE protocol is identical, but a real T4's latency and queueing
    were not part of that drill. The live single-tunnel tests cover the real
    model path.
11. **macOS is cross-compiled, not run on Mac hardware here.** The build is pure
    Go with CGO off and no platform-specific code in the Colab layer; the
    binaries are produced for both architectures.
12. **A live chat turn was not re-run this pass.** *(Superseded by the third
    pass: a live chat turn, a live tool turn, `model list` against the live
    tunnel and detection through the real parser were all re-run successfully —
    see `10-final-pass.md`.)*
13. **The removed-server recovery path is verified in the real TUI, but the
    failover drill still uses two mock tunnels**, not two real Colab accounts,
    and the new "cancel detached subagents on failover" path has unit coverage
    only.
14. **Deferred polish** (unchanged): `/btw` is not streamed; the `/connect`
    dialog has no mouse support; `docs/` still holds upstream crush's docs
    (README.md is this fork's guide); there is no switch to stop the 5s health
    poll.
