<p align="center">
  <a href="https://kang-sw.github.io/werkschaft/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="ai-docs/ref/brand/werkschaft-dark.svg">
      <img src="ai-docs/ref/brand/werkschaft-light.svg" alt="Werkschaft" width="520">
    </picture>
  </a>
</p>

<p align="center">
  <strong>Working with Slices</strong> — a heavily opinionated, vendor-free agentic development environment.
</p>

<p align="center">
  <a href="https://github.com/kang-sw/werkschaft/releases/latest"><img src="https://img.shields.io/github/v/release/kang-sw/werkschaft?label=release" alt="Latest Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
  <a href="https://kang-sw.github.io/werkschaft/"><img src="https://img.shields.io/badge/website-kang--sw.github.io%2Fwerkschaft-0a7f6f" alt="Website"></a>
  <a href="SECURITY.md#privacy--local-first-policy"><img src="https://img.shields.io/badge/local--first-127.0.0.1%20%C2%B7%20No%20Telemetry-555" alt="Local-First: 127.0.0.1 · No Telemetry"></a>
</p>

<p align="center">
  <a href="https://kang-sw.github.io/werkschaft/"><strong>Official Website &amp; Download</strong></a> ·
  <a href="https://kang-sw.github.io/werkschaft/#tour"><strong>Video Tour</strong></a> ·
  <a href="https://kang-sw.github.io/werkschaft/changelog.html"><strong>Changelog</strong></a> ·
  <a href="https://github.com/kang-sw/werkschaft/releases"><strong>Releases</strong></a> ·
  <a href="SECURITY.md"><strong>Security &amp; Signing</strong></a>
</p>

<p align="center">
  <sub>Looking for Korean docs? The <a href="https://kang-sw.github.io/werkschaft/">official website</a> supports live English / 한국어 switching.</sub>
</p>

<p align="center">
  <a href="https://kang-sw.github.io/werkschaft/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-preview-dark.png">
      <img src=".github/assets/readme-preview-light.png" alt="Werkschaft local AI agent workbench preview" width="880">
    </picture>
  </a>
</p>

---

Werkschaft is a local desktop workbench for AI coding agents. It bundles
the `ws` runtime and `wsflow` workflow so you can manage projects, sessions,
and reviews in one GUI. A **lead** session talks with you, settles decisions, and
captures work as tickets; **workers** execute those tickets, **independent
reviewers** check the result, and the lead carries it to merge and release.

## Why Werkschaft?

- **Whiteboard & Decision Queue** — open questions surface as numbered `(nn)`
  decision cards next to live drafts and mockups, so you settle design on a
  board instead of scrolling an endless chat.
- **Multi-Harness Orchestration** — bring your own Claude Code, Codex CLI,
  Antigravity, and Pi, or run the built-in **Werk** harness against OpenAI,
  OpenRouter, or a local model server. Tier routing sends each task to the
  right model, and reviews run on an independent model, not the one that
  wrote the code.
- **Pre-Router Sidecar** — an optional per-session pre-router answers
  read-only questions, and whiteboard requests when the sidecar is on,
  before waking the lead, so the main conversation stays focused.
- **Ticket-Driven Workflow (`wsflow`) & Isolated Worktrees** — work lives in
  `ai-docs/tickets/` and moves `idea/ → todo/ → ready/ → .done/`; workers run
  in parallel, isolated Git worktrees. Plain non-Git folders work too, with
  built-in `git init` promotion from the rail.
- **Tracker & Wiki** — Git-backed tracker stores with labels, assignments, and
  wiki branches. A store can live on this machine only or be shared through a
  Git remote you choose.
- **In-App Onboarding** — the desktop app opens with a 7-chapter Home Tutorial
  Hub for interactive setup, plus embedded Release Notes in 11 languages.
- **Local-First & Private by Design** — the daemon listens on `127.0.0.1` by
  default (LAN binding is optional and off unless enabled), with zero
  telemetry. Opt-in extras stay under your control, including Remote Chat
  through a relay you configure (deployed to your own Cloudflare account or a
  custom relay URL), desktop control (computer use) through the optional
  `gotto-hando` helper, and an optional 3D VRM ambient companion.

## Supported Harnesses & Platforms

Every harness runs as a hosted session inside the Werkschaft desktop app and
its dashboard. Install the CLIs you want to use and sign in with your own
accounts; Werkschaft drives them locally.

| Harness | Runs as | You provide |
|---|---|---|
| **Claude Code** | Hosted lead, worker, and reviewer sessions | Claude Code CLI and your Anthropic account |
| **Codex CLI** | Hosted sessions over `codex app-server` | Codex CLI and your OpenAI account |
| **Antigravity** (`agy`) | Hosted sessions over ACP | Antigravity CLI and your account |
| **Werk** | Built-in agent harness inside the `ws` daemon | ChatGPT plan sign-in, an OpenRouter API key, or a local model server |
| **Pi** | Hosted sessions over Pi RPC | Pi CLI and your provider credentials |

The desktop app ships for Windows x64, macOS Apple Silicon, and Linux x64.
The standalone Claude Code and Codex CLI plugins are deprecated; see
[Deprecated / Legacy](#deprecated--legacy-standalone-claude-code--codex-plugins).

## Install the Desktop App

**[Choose a desktop download →](https://kang-sw.github.io/werkschaft/install.html)**

Downloads come from the
[GitHub Latest release](https://github.com/kang-sw/werkschaft/releases/latest)
(currently `v0.57.1`). The desktop app is an Electron shell that bundles the
local `ws` daemon, the dashboard, and the `wsflow` workflow package, and it
updates itself from GitHub Releases. Bring your existing AI CLI installations
and subscriptions.

| Platform | First install | Other formats |
|---|---|---|
| Windows x64 | `Werkschaft-win32-x64-setup.exe` (recommended) | `Werkschaft-win32-x64-portable.zip`, `Werkschaft-win32-x64.msi` |
| macOS Apple Silicon | `Werkschaft-darwin-arm64.dmg` | `.app.tar.gz` is reserved for in-app updates |
| Linux x64 | `Werkschaft-linux-x64.AppImage` | — |

Linux ARM64 and Intel Macs have no desktop package.

- **Windows:** run the setup installer and open Werkschaft from the Start menu.
  MSI is an alternative installer. Extract the portable ZIP before running its
  executable; its default data is shared with installed Werkschaft. Create
  `portable-data/` next to the portable executable to opt into
  self-contained data. An explicit `WS_CACHE_HOME` takes precedence for the
  runtime cache.
- **macOS:** open the DMG and drag Werkschaft into Applications. Current
  builds are unsigned and not notarized; Gatekeeper may block first launch.
  After verifying the digest, use **System Settings → Privacy & Security →
  Open Anyway**.
- **Linux:** allow the AppImage to execute in file properties and open it.

Windows builds are currently unsigned, so SmartScreen may warn on first
launch. Before opening a download, compare its SHA-256 with the digest in the
same GitHub release:

```powershell
Get-FileHash .\Werkschaft-win32-x64-setup.exe -Algorithm SHA256
```

```sh
shasum -a 256 Werkschaft-darwin-arm64.dmg    # macOS
sha256sum Werkschaft-linux-x64.AppImage      # Linux
```

`Werkschaft-SHA256SUMS` in each release covers the desktop payloads, their
`.sig` files, and the updater feed. The separate native-runtime `SHA256SUMS`
is not a desktop checksum list. See
[Verifying downloads](SECURITY.md#verifying-downloads).

## Build from source

Prerequisites:

- **Go 1.23+** ([`agents-plugin-tool/go.mod`](agents-plugin-tool/go.mod) declares `go 1.23.0` and `toolchain go1.23.12`)
- **Node 24+**
- **Python 3**
- **Electron 45.3.2** (pinned in [`agents-plugin-tool/desktop/package.json`](agents-plugin-tool/desktop/package.json), the source of truth)

Build the native `ws-mcp` binary from `agents-plugin-tool/` (where `go.mod` lives). Run the two generator steps first to populate the embedded dashboard frontend and workflow package (this is why Node 24+ and Python 3 are prerequisites), and set `version`:

```sh
cd agents-plugin-tool
node frontend/build.mjs --install
python3 scripts/generate-package-assets.py
version=0.57.1-dev
go build -trimpath -ldflags "-s -w -X main.version=$version" ./cmd/ws-mcp
```

```powershell
cd agents-plugin-tool
node frontend/build.mjs --install
python scripts/generate-package-assets.py
$version = '0.57.1-dev'
go build -trimpath -ldflags "-s -w -X main.version=$version" ./cmd/ws-mcp
```

This is the release-style build: do **not** pass `-tags wsdev`, and it is separate from the repo-internal `scripts/dev.py` workflow.

For full macOS and Windows Desktop packaging steps, see [`agents-plugin-tool/desktop/README.md`](agents-plugin-tool/desktop/README.md).

## How It Works (`wsflow`)

```text
Full ceremony:  discuss -> ticket -> run -> review
Delegate:       delegate <bounded task> -> follow-up -> review
Direct:         run <ticket>
Queue:          run (no argument) -> next ready ticket, one worker per cycle
Review:         review [branch|range] -> verdict -> fix | comment | discuss | merge
Release:        ship <project> -> release gate -> execute
```

- **The lead decides, workers execute.** `run` hands a ticket to a worker,
  which implements, verifies, gets an independent review, and commits.
- **Tickets are files.** Status is the directory a ticket sits in:
  `idea/`, `todo/`, `ready/`, `.done/`, `.dropped/`.
- **`AGENTS.md` is the project's root context.** Hosts that need their own
  file (such as Claude Code's `CLAUDE.md`) get a shim that points at it.
- **Host-neutral.** The same skills run on every harness through the `ws`
  MCP tools.
- **Hosted vs. standalone.** Agent spawning, exec, the dashboard, whiteboard,
  and sidecar run in hosted Werkschaft sessions. A standalone plugin install
  is agentless (`WS_MCP_NO_AGENT=1`): it keeps the ticket, document, and Git
  tools but has no agent spawning or exec.

Watch the 4-language video tour:
**[Video Tour →](https://kang-sw.github.io/werkschaft/#tour)**

## Security, Privacy & Code Signing

> [!NOTE]
> Werkschaft runs on your machine. The `ws` daemon binds to `127.0.0.1` by
> default (LAN binding is optional and off unless enabled). There is no
> telemetry, no analytics, no account, and no Werkschaft-operated cloud
> service or relay. Release builds of the desktop app perform scheduled
> background update checks against GitHub Releases for this repository. Beyond
> those checks, Werkschaft transfers no information to other networked systems
> unless you request or enable it — running your own AI harnesses (which talk
> to their own providers under your accounts), enabling optional Remote Chat
> through a relay you configure (deployed to your own Cloudflare account or a
> custom relay URL), enabling an optional external service, or downloading
> updates.
>
> Read [SECURITY.md](SECURITY.md) for the full privacy policy and vulnerability
> reporting instructions.

### Code Signing Policy

SignPath signing has not yet been applied, and current official Windows
downloads are unsigned.
Free code signing provided by SignPath.io, certificate by SignPath Foundation.

Werkschaft has not yet applied to the SignPath Foundation OSS program, and
signing approval has not been granted. macOS builds are unsigned and not
notarized. SignPath Foundation approval must also confirm eligibility of the
Electron-derived renamed shell (`werkschaft-desktop.exe`) alongside
third-party exclusions (relabeling does not transfer ownership of upstream
Electron code). Our [Code Signing Policy](SECURITY.md#code-signing-policy)
lists the planned roles (`@kang-sw`), first-party signing inventory,
third-party exclusions, and privacy details under the
[SignPath Foundation terms](https://signpath.org/terms). Updater Minisign
signatures verify update integrity separately from Windows Authenticode or
Apple Developer ID signing.

## Repository Layout

```
agents-plugin-wsflow/   canonical wsflow plugin package (conservative defaults)
agents-plugin-tool/    Go ws-mcp runtime and tooling, Electron desktop app (desktop/),
                       and TypeScript dashboard frontend (frontend/)
ai-docs/               tickets, manuals, references, and repo notes
scripts/               repository helper scripts
site/                  static website published to GitHub Pages
SECURITY.md            security, privacy, and code signing policy
```

`ai-docs/` is this repository's own workflow instance: `tickets/` by status
directory, `manuals/` for procedures, `ref/` for static references,
`ws-notes/` for the tracked note layer, and
[`WORKFLOW.md`](ai-docs/WORKFLOW.md) as the plugin-less maintenance guide.

## Packages

| Path | Package |
|---|---|
| [`agents-plugin-wsflow/`](agents-plugin-wsflow/) | `wsflow`: workflow skills, hooks, shared resources, and MCP wiring with conservative defaults |
| [`agents-plugin-tool/`](agents-plugin-tool/) | Go source of the native `ws-mcp` runtime and tooling, plus the Electron desktop app ([`desktop/`](agents-plugin-tool/desktop/)) and TypeScript dashboard frontend ([`frontend/`](agents-plugin-tool/frontend/)) |

## Deprecated / Legacy: Standalone Claude Code & Codex Plugins

> [!WARNING]
> The standalone `wsflow` plugins for Claude Code and Codex CLI are on a soft
> deprecation path and may be removed in a future release. Existing installs
> keep working for now; the installers and the plugin's MCP launcher print a
> deprecation notice. Use the [Werkschaft desktop app](#install-the-desktop-app)
> and its dashboard instead: every harness above runs there with agent
> orchestration, the whiteboard, and the sidecar.

<details>
<summary><strong>Legacy install notes for existing standalone users</strong></summary>

Standalone installs are agentless (`WS_MCP_NO_AGENT=1`): they provide the
workflow skills and ticket, document, and Git tools with conservative
defaults, but no agent spawning or exec. Optional Claude Code features can be
enabled through lead-tune or `~/.ws/config.json`.

**Claude Code** — via the GitHub marketplace:

```sh
claude plugin marketplace add kang-sw/werkschaft
claude plugin install wsflow@kang-sw-devenv
```

Or from a local clone:

```sh
./scripts/install-claude-plugin.sh                         # macOS / Linux
pwsh -NoProfile -File scripts\install-claude-plugin.ps1    # Windows
```

The installers migrate their previous ws registration to wsflow. For
marketplace installs, see the plugin migration steps in
[the changelog](CHANGELOG.md).

**Codex** — install from the repository marketplace entries under
[`.agents/plugins/`](.agents/plugins/marketplace.json), which expose `wsflow`.
Invoke skills as `$wsflow:<skill-name>`.

</details>

Native `ws-mcp` binaries for additional architectures are listed in
[GitHub Releases](https://github.com/kang-sw/werkschaft/releases/latest).
For building `ws-mcp` yourself, see
[Build from source](#build-from-source).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) for bug reports, feature requests,
local checks, and pull requests. Repository code is authored by AI agents;
contributions follow the ticket workflow in [AGENTS.md](AGENTS.md).

## License

Licensed under the [Apache License 2.0](LICENSE).

Open Source Notices: third-party licenses are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
