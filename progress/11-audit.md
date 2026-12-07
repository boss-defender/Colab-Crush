# Independent audit (third pass)

An independent adversarial audit of the fork's own diff — the colab layer, the
agent/compaction changes, and the permission gate — run during the third pass,
after the second pass's own four audits. It did not reuse the earlier audits'
conclusions and it worked from `git diff 13fe28b..HEAD` plus the staged
changes. Every finding below was reproduced by the auditor with scratch tests
loaded through Go's `-overlay`, so nothing under the repo was touched during
the investigation.

Five confirmed defects and one suspected. All five are fixed, each with a
regression test that fails without the fix.

## Confirmed and fixed

### 1. Pruning deleted disabled servers (config and API-key loss)

`removeUnreachable` (`internal/cmd/model.go`) and the `/connect` dialog's prune
(`internal/ui/model/colab.go`) both probed `file.Active()` — which by design
excludes disabled blocks — and then removed **every** configured block that was
not in the `alive` set. A disabled server never answers, so it was swept up
with the dead ones, blanking its URL, name and API key: exactly the data
needed to switch it back on. `internal/cmd/model.go` even carried a comment
saying "pruning must leave them alone".

Fixed by giving `Server` an `Active()` predicate (`!Disabled && ValidURL`) and
using it in both prune predicates, so only servers that were actually probed
can be removed. `File.Active` now uses the same predicate.

Test: `internal/colab/roundtrip_test.go::TestPruneLeavesDisabledServersAlone`.

### 2. `llamaprops` could not read llama-server's own `/v1/models` shape

`fromModels` only read `models["data"]`. A server that answers with
`{"models":[{"name":…,"model":…}]}` — which is what llama-server actually
sends, and what the live tunnel in this project sends — yielded no name. With
no usable `/props` either, the probe then reported the server reachable and
substituted the placeholder id **`colab-model`**, which is what got sent as the
model and shown to the user. A bare top-level JSON array failed outright
(`getJSON` only unmarshalled objects).

Fixed: read `data` or `models`, and let `getJSON` present a bare array as
`{"data": …}`.

Tests: `TestModelsListedUnderModelsKey`, `TestGetAcceptsABareModelArray`.
Re-verified against the live tunnel: detection still reports
`model=Qwen4-35B-A3B-AD-IQ2_XS`.

### 3. Quoted values gained an escaping level on every save

`quoteValue` escapes `\` and `"` when writing, but `splitAssignment` stripped
the surrounding quotes **without unescaping**. Escaping was write-only, so
`model"x` round-tripped to `model\"x`, and again to `model\\"x` on the next
save. Reachable without hand-editing the file: `model add <url> <model-id>`
and `--name` feed user strings straight into `SetModel`/`SetName`.

Fixed with `unescapeDoubleQuoted`, applied only to double-quoted values
(single quotes stay literal).

Test: `TestQuotedValuesSurviveARoundTrip` (three save/load cycles).
Without the fix it fails on cycle 1 with `Model = "model\\\"x"`.

### 4. A quoted value containing ` SOMEKEY=` was truncated

`splitSegments` joins logic splits a joined line at any whitespace-preceded
`[A-Z_][A-Z0-9_]*=`, ignoring quotes, because it is meant for the notebook's
`URL` + `MODEL` paste shape. A quoted label such as `"prod BOX=1"` was
therefore cut in half on the next load (and, in principle, a value containing
`A100 MODEL=` or `GPU=2`).

Fixed by tracking quote state in `splitSegments`.

Test: `TestQuotedValueWithAnEmbeddedKeySurvives`. Without the fix it fails with
`Name = "\"prod"`.

### 5. The privilege-escalation gate missed here-strings

`escalatesPrivileges` descended into a shell's `-c` argument but not into a
here-string, so `bash <<< "sudo id"` returned false and ran without the root
prompt under Full access. Low realism, but a real false negative in a safety
gate.

Fixed by treating `<<< <word>` as the script, like `-c`.

Tests: three cases added to `TestEscalatesPrivileges`.

## Suspected, not fixed

**The failover watchdog keys off `/health` alone.** After 60 s of consecutive
non-200 `/health` answers it cancels the in-flight turn and switches servers.
Every Colab server in this project is single-slot. If a busy `llama-server`
answers `/health` with a non-200 while a long generation holds the slot, the
watchdog could cancel a turn that was progressing normally and move the session
to another server. The auditor could not load a real server into that state, so
this is unverified — it is recorded here rather than "fixed" on a guess. See
`02-not-done.md`.

## Areas the audit found clean

Probe cache holds no secrets (`Server.Key` is `json:"-"`); the probe worker
pool is race-free and handles empty/single input; the watchdog and `PlanFor`
have no nil deref for empty or single-entry lists and stop their tickers;
loop-detection signatures do not collide across different commands;
the overflow and compaction retries are bounded; and the escalation gate
handles absolute paths, `sh -c`/`-lc`, `eval`, substitutions, `find -exec` and
wrapper programs.

## Incidental

`gofmt` was not clean on the second pass's staged changes (field alignment in
`internal/colab/failover.go` and `internal/permission/permission.go`),
contradicting `07-verification.md`. The third pass formatted the tree; `go fmt`
now reports nothing.
