# 12 — No provider login on a fresh run (2026-12-13)

## Request

On a fresh run, `crush-colab` first forced a login to some provider
(upstream crush's onboarding model picker). Remove only that system, so a
Colab server can be connected later instead. Nothing else changes.

## Root cause

`internal/ui/model/ui.go`, `New()`: when `ShouldOnboard()` was true (fresh
install) or the selection was not usable (nothing configured, or the
selected provider waiting on a sign-in), the initial state became
`uiOnboarding`, and `Init()` auto-opened the models dialog — the
"To start, let's choose a provider and model." picker whose picks lead
into API-key / OAuth sign-in. Everything below that gate already
tolerated having no provider: config load returns the store, the app
warns and skips the coder agent, and sending a message reports the
error. The gate was the only thing forcing a provider login first.

## Change (two files, nothing else)

1. `crush-colab/internal/ui/model/ui.go` — `New()` no longer enters
   `uiOnboarding`. The project-initialize prompt keeps its exact
   previous reachability (`!ShouldOnboard() && HasUsableSelection()`),
   so configured installs see no difference. A fresh install now lands
   on the normal landing view, where Ctrl+P → "Connect a Colab Server"
   (`/connect`) pastes a tunnel URL, or `crush-colab model add <url>`
   does the same from the shell.
2. `crush-colab/internal/cmd/run.go` — the no-provider error (both
   paths) now reads "add a Google Colab server first with
   'crush-colab model add <url>'" instead of telling the user to run
   crush interactively to set up a provider (that flow no longer
   exists). `run` still refuses to run with no provider.

Deliberately untouched: the `login`/`logout` commands, the models
dialog on Ctrl+L, `ShouldOnboard()` and the proto field, the
`uiOnboarding` state and its dialog handling, and all Colab code.

## Verification

- Before: fresh isolated HOME, pty TUI shows "To start, let's choose a
  provider and model." with the provider list; fresh `run` errors with
  the interactive-setup message.
- After: fresh pty TUI lands on the normal editor ("Ready for
  instructions", no provider picker); Ctrl+P → "Connect a Colab Server"
  opens the Colab dialog with its paste box even with zero servers
  configured. No panic.
- Live tunnel (isolated servers file, shared tunnel in use by another
  agent, so probe-only — no chat turn sent): `model add` +
  `model list` → `Qwen4-35B-A3B-Uncensored-AD-IQ2_XS`, ready 687ms,
  context 160k, max out 32k, effort low/high/xhigh/off.
- Live retest on a fresh tunnel (2026-12-13, after the server came back):
  `model add`/`model list` → `Qwen4-35B-A3B-Ora-2.6bpw`, ready 1437ms,
  context 192k, max out 32k, effort low/high/xhigh/off. One-shot
  `run --reasoning-effort low` chat returned exactly `LIVE-OK`, and a
  bash-tool prompt (`echo TOOL-OK-123`) returned exactly `TOOL-OK-123`
  from the local shell. Isolated servers file; no errors.
- `./build.sh --test`: green, 79 packages ok. (First full run had one
  unrelated timing flake, `TestSetupSubscriber_NormalFlow` in
  `internal/app`; passed 3x isolated and on the full re-run.)
- `crush-colab/bin/` rebuilt for linux/darwin/windows on amd64+arm64,
  plus the local `bin/crush-colab` and every `.gz` companion.
- Rebuilt once more at the clean version stamp `v1.0.0-3-g529e6e6`
  (the first upload was stamped `v1.0.0-2-gbdf744f-dirty` from an
  intermediate amended commit, so it looked like an old build) and
  re-uploaded; `--version`, the fresh `run` error text, and a fresh
  pty run (landing header shows the new version, no provider picker)
  all verified on the rebuilt binaries.
