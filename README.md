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
  <a href="https://kang-sw.github.io/werkschaft/docs.html"><strong>Conceptual Guide</strong></a> ·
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

Werkschaft (`ws`) is a local workbench for AI coding agents: a workflow, the
plugin packages that carry it into AI coding hosts, and the native runtime
behind them. A **lead** session talks with you, settles decisions, and
captures work as tickets; **workers** execute those tickets, **independent
reviewers** check the result, and the lead carries it to merge and release.

## Why Werkschaft?

- **Whiteboard & Decision Queue** — open questions surface as numbered `(nn)`
  decision cards next to live drafts and mockups, so you settle design on a
  board instead of scrolling an endless chat.
- **Multi-Harness Orchestration** — bring your own Claude Code, Codex CLI,
  Antigravity, and Pi. Tier routing sends each task to the right model, and
  reviews run on an independent model, not the one that wrote the code.
- **Ticket-Driven Workflow (`wsflow`) & Isolated Worktrees** — work lives in
  `ai-docs/tickets/` and moves `idea/ → todo/ → ready/ → .done/`; workers run
  in parallel, isolated Git worktrees. Plain non-Git folders work too, with
  built-in `git init` promotion from the rail.
- **Local-First & Private by Design** — the daemon listens on `127.0.0.1`
  only: zero telemetry, zero cloud relay. Optional 3D VRM ambient companion.

## Supported Harnesses & Platforms

| Harness | Desktop App | CLI Plugin (`ws` / `wsflow`) |
|---|:---:|:---:|
| **Claude Code** | ✅ | ✅ marketplace / install script |
| **Codex CLI** | ✅ | ✅ `.agents/plugins/` |
| **Antigravity** (`agy`) | ✅ | — (driven by the `ws` runtime) |
| **Pi** | ✅ | — (driven by the `ws` runtime) |

| Platform | Availability |
|---|---|
| macOS (Apple Silicon) | ✅ Desktop App |
| Windows x64 | ✅ Desktop App |
| Linux x64 / arm64 | Native `ws-mcp` runtime only (desktop app not yet available) |

## Install

**→ [Download from the official website](https://kang-sw.github.io/werkschaft/#download)**
— it detects your OS, gives copyable install commands, and shows live
SHA-256 digests for every asset. All builds are also on
[GitHub Releases](https://github.com/kang-sw/werkschaft/releases/latest).
The desktop app bundles the local `ws-mcp` daemon and the `wsflow` workflow
package, so on macOS and Windows there is nothing else to install — just
bring your own AI CLI subscriptions.

| Platform | Asset | Notes |
|---|---|---|
| macOS (Apple Silicon) | `Werkschaft-darwin-arm64.app.tar.gz` | Unsigned and not notarized. Homebrew Cask planned, not yet published. |
| Windows x64 | `Werkschaft-win32-x64-setup.exe` · `Werkschaft-win32-x64.msi` | Published unsigned while free OSS code signing via SignPath is in enrollment. |
| Linux x64 / arm64 | `ws-mcp-linux-amd64` · `ws-mcp-linux-arm64` | Native `ws-mcp` runtime only; no Linux desktop app yet. |

<details>
<summary><strong>macOS: unsigned install &amp; checksum verification</strong></summary>

Extract into `/Applications`, then clear the quarantine attribute (or use
**System Settings → Privacy & Security → Open Anyway**):

```sh
tar -xzf Werkschaft-darwin-arm64.app.tar.gz -C /Applications
xattr -dr com.apple.quarantine /Applications/Werkschaft.app
```

Verify the desktop archive by computing its digest and comparing it with the
SHA-256 shown on the download page, the release page, or in
`werkschaft-tauri-update.json`:

```sh
shasum -a 256 Werkschaft-darwin-arm64.app.tar.gz
```

`SHA256SUMS` covers the native `ws-mcp` binaries only:

```sh
shasum -a 256 -c --ignore-missing SHA256SUMS    # macOS
sha256sum -c --ignore-missing SHA256SUMS        # Linux
```

See [Verifying downloads](SECURITY.md#verifying-downloads).

</details>

<details>
<summary><strong>CLI Plugin (<code>wsflow</code>) for Claude Code &amp; Codex</strong></summary>

`wsflow` provides workflow skills with conservative defaults. Standalone CLI
installs are agentless; agent spawning and exec are available in hosted
Werkschaft sessions. Optional Claude Code features can be enabled through
lead-tune or `~/.ws/config.json`.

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

The installers migrate their previous ws registration to wsflow. For marketplace
installs, see the migration steps in [the changelog](CHANGELOG.md#unreleased).

**Codex** — install from the repository marketplace entries under
[`.agents/plugins/`](.agents/plugins/marketplace.json), which expose `wsflow`.

</details>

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

Full concepts and architecture diagrams:
**[Conceptual Guide →](https://kang-sw.github.io/werkschaft/docs.html)**

## Security, Privacy & Code Signing

> [!NOTE]
> Werkschaft runs entirely on your machine. The `ws` daemon binds to
> `127.0.0.1` only; there is no telemetry, no analytics, no account, and no
> cloud relay. Werkschaft transfers no information to other networked systems
> unless you request it — running your own AI harnesses (which talk to their
> own providers under your accounts), enabling an optional external service,
> or checking GitHub Releases for updates.
>
> Windows builds are being enrolled in free OSS code signing via
> [SignPath.io](https://about.signpath.io), with a certificate from the
> [SignPath Foundation](https://signpath.org); until then
> they are published unsigned. Full policy, build integrity, and
> vulnerability reporting: **[`SECURITY.md`](SECURITY.md)**.

## Repository Layout

```
agents-plugin/         ws plugin package
agents-plugin-wsflow/  wsflow plugin package (conservative defaults)
agents-plugin-tool/    Go ws-mcp runtime and tooling, Tauri desktop app (desktop/),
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
| [`agents-plugin/`](agents-plugin/) | `ws` plugin: workflow skills, hooks, and MCP wiring |
| [`agents-plugin-wsflow/`](agents-plugin-wsflow/) | `wsflow`: the same product with conservative defaults |
| [`agents-plugin-tool/`](agents-plugin-tool/) | Go source of the native `ws-mcp` runtime and tooling, plus the Tauri desktop app ([`desktop/`](agents-plugin-tool/desktop/)) and TypeScript dashboard frontend ([`frontend/`](agents-plugin-tool/frontend/)) |

## Contributing

All code in this repository is authored by AI agents. Human-authored code is
not accepted.

Contributions follow the workflow described in
[`ai-docs/WORKFLOW.md`](ai-docs/WORKFLOW.md) and the project's
[`AGENTS.md`](AGENTS.md). Every change must have a corresponding ticket under
`ai-docs/tickets/` before implementation begins. A lead session settles the
design, a worker agent implements, and an independent reviewer checks the
result.

## License

Licensed under the [Apache License 2.0](LICENSE).
