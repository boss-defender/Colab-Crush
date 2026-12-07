# new-colab-crush-cli-project

**Run the model on a free Google Colab GPU. Run everything else on your own machine.**

[crush-colab](crush-colab/) is [crush](https://github.com/charmbracelet/crush) —
Charm's terminal AI coding agent — pointed at a model served from a Google Colab
notebook. The notebook runs `llama-server` (llama.cpp) on a T4 and publishes it
through a Cloudflare quick tunnel; crush-colab treats that tunnel as an ordinary
provider. The model thinks on the Colab GPU, every tool — files, shell, LSP, web,
MCP — runs locally, on any Linux distribution or on macOS.

## The project is in `crush-colab/`

Start with **[crush-colab/README.md](crush-colab/README.md)** — the complete user
guide: requirements, install, quick start, managing servers, sessions,
compacting, long-horizon runs, troubleshooting.

```bash
cd crush-colab
./install.sh          # build from this checkout, install to ~/.local/bin
```

`install.sh` and `build.sh` use a project-local Go toolchain (`crush-colab/.toolchain`
or `../.toolchain`) when one is present and fall back to a system `go` otherwise.
Every build cache they write stays inside `crush-colab/.build/`, so a clone stays
self-contained. The first build fetches Go modules, so it needs network access.

## Repository layout

| Path | What it is |
|---|---|
| `crush-colab/` | the project — Go source, `build.sh`, `install.sh`, full README |
| `work-status/` | design notes, `STATUS.md` verification report, test mocks |
| `progress/` | development log — done, not done, testing, audit notes |

Build inputs (`.gomodcache/`, `.toolchain/`) and build outputs
(`crush-colab/.build/`, `crush-colab/bin/`) are intentionally not committed.
