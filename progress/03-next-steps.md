# Next steps

The queue that used to live here is done. Evidence is in
`07-verification.md`.

- [x] Failover drilled with two mock tunnels: kill server A mid-answer, the
  session moves to B, the continuation reaches B, the log records the switch.
  A single dead server refuses to switch (`TestPlanForRefusesWhenAlone`).
- [x] `crush-colab -c` exercised in a TUI: send a message, quit, restart with
  `-c`, transcript restored. `--cwd` still works.
- [x] `schema.json` regenerated (`colab` provider type, `auto`/`full` modes).
- [x] READMEs merged: `README.md` is the fork's guide, upstream credited.
- [x] `/connect` keyboard journey completed: Down to the prune row, Enter,
  "Removed 1 disconnected server(s)", dialog reopens with the survivor.
- [x] Live status in `/model` (`40ms · 96k` / `offline`).
- [x] `/btw` implemented as a one-shot, no-tools, non-persisted side answer.
- [x] Built-in commands: the old colab-cli skill set plus `worktree` and
  `verify`, embedded in the binary.
- [x] Context-overflow recovery: a 400 "request exceeds the available context
  size" is compacted and re-run, not surfaced as a dead turn.

## Optional work, only if the user asks

1. **Stream `/btw` into its dialog** instead of waiting for the full answer.
2. **Status in the `/connect` dialog on first open.** It reads the cache; a
   fresh process shows the persisted result until Ctrl+R. This is deliberate
   (never block the UI) but could be prefetched in the background.
3. **A watcher-off switch** for the 5 s `/health` poll.
4. **True worktree enforcement** in the agent tool (a new dispatch parameter,
   plus re-recording the VCR cassettes against a real provider). The command
   version covers the use case without that cost.
