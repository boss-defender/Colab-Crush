# new-colab-crush-cli-project

## Quick Install

Linux or macOS. One line — downloads the prebuilt binary for your architecture plus
`install.sh`, then installs it. No Go, Node or other dependencies.

```bash
# create the folder, grab install.sh and the binary for this machine, install
mkdir -p crush-colab/bin && cd crush-colab &&
  curl -fsSL -o install.sh "https://github.com/boss-defender/Colab-Crush/raw/main/crush-colab/install.sh" &&
  curl -fsSL -o bin/crush-colab "https://github.com/boss-defender/Colab-Crush/raw/main/crush-colab/bin/crush-colab-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')" &&
  chmod +x install.sh bin/crush-colab &&
  bash install.sh --binary
```

Paste it into **bash, zsh or fish** — it uses only syntax all three accept, and
every line ends with `&&`, so a truncated paste stops instead of running half of
it.

That installs `crush-colab` into `~/.local/bin/crush-colab`. Use
`bash install.sh --binary --prefix /some/dir` to install somewhere else.

Prebuilt binaries ship for `linux/amd64`, `linux/arm64`, `darwin/amd64` and
`darwin/arm64`; the one-line command picks the right one from `uname`.

Then start your Colab notebook, copy the `trycloudflare` URL, and:

```bash
crush-colab model add https://your-tunnel.trycloudflare.com
crush-colab
```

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
./install.sh --binary   # install the prebuilt binary in bin/
./install.sh            # or build from source (needs a Go toolchain)
```

The prebuilt binaries in `crush-colab/bin/` are stored with Git LFS, and a gzipped
copy of each sits next to them as an ordinary file, so a plain clone without
git-lfs still has usable bytes (`gunzip crush-colab/bin/crush-colab-linux-amd64.gz`).

`install.sh` and `build.sh` use a project-local Go toolchain (`crush-colab/.toolchain`
or `../.toolchain`) when one is present and fall back to a system `go` otherwise.
Every build cache they write stays inside `crush-colab/.build/`, so a clone stays
self-contained. Building fetches Go modules, so it needs network access.

## Repository layout

| Path | What it is |
|---|---|
| `crush-colab/` | the project — Go source, `build.sh`, `install.sh`, full README |
| `crush-colab/bin/` | prebuilt binaries for Linux and macOS, amd64 and arm64 |
| `work-status/` | design notes, `STATUS.md` verification report, test mocks |
| `progress/` | development log — done, not done, testing, audit notes |

Build inputs (`.gomodcache/`, `.toolchain/`) and build caches
(`crush-colab/.build/`) are intentionally not committed; the prebuilt binaries are.