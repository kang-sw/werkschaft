---
title: "gotto-hando 기반 Computer Use 통합 구상"
related:
  261206-feat-gotto-hando-computer-use-mcp-and-session-toggle: completed two-phase todo ticket (.done/) that implemented this concept; daemon-native ws/computer_use with no daemon-owned bridge
completed: 2026-12-12
---

# gotto-hando Computer Use integration concept

## Background

Werkschaft should offer an opt-in Computer Use capability by integrating the
owner-authored [`gotto-hando`](https://github.com/kang-sw/gotto-hando) desktop-
control CLI. The capability is intended to let an agent control the local GUI
when explicitly enabled and to copy, deploy, or set up `gotto-hando` on remote
servers over SSH.

This ticket records the confirmed direction and the evidence gathered for later
actionable ticketing. It is deliberately an `idea/` research ticket: actionable
ticketing and implementation wait until `chat-adapter`
(`261201`, local dev extension registration) and
`local-file-indexer` (`261203-epic-local-file-indexer-werk-sandbox`) have
progressed.

## Integration Shape

The integration should enable Computer Use by giving the lead the binary path
(for example through `GOTTO_HANDO_BIN` or a similarly named variable), adding
the binary's directory to `PATH`, and appending a concise usage manual. It
should not wrap `gotto-hando` as an MCP server. The manual is important because
the agent must be able to copy, deploy, and set up the standalone binary on
remote SSH targets as well as use it locally.

`gotto-hando` is a pure Go `CGO_ENABLED=0` desktop-control CLI. Its stated
platform support includes macOS `purego dlopen` on arm64/amd64 and Windows
`x/sys/windows` on amd64. It provides one-line batch syntax, local and SSH
targets, and a local GUI-session `--bridge` using `bridge.sock` over a Unix
domain socket or a Windows Named Pipe without opening a network port. Its
built-in `--help` and `assets/help.txt` are a single source of usage guidance.

## Distribution and Lifecycle Direction

Computer Use uses hybrid binary distribution. The default Werkschaft installer
and release archive do not bundle `gotto-hando`. On the first Computer Use
enable, or an explicit Settings install action, Werkschaft downloads a
version-pinned binary once into `<cache>/tools/gotto-hando/<ver>/`. The download
uses HTTPS and `SHA256SUMS` verification. The design also provides a local
binary-path override and a custom mirror URL override for corporate or
air-gapped environments.

Computer Use is a per-lead opt-in toggle. It does not automatically propagate
the binary path, `PATH` overlay, or manual to child workers. This follows the
lead-only security boundary already used by `ConvHistoryAccess` and
`DashboardControlAccess`.

When at least one lead has Computer Use active, Werkschaft automatically starts
and health-checks `gotto-hando --bridge` in the local GUI session. When the
active-lead count reaches zero, it does not start the bridge, or stops it if it
is running. A manual user-launched bridge is not the selected direction.

(Superseded by `(2590)=a` after research: the landed implementation has no
daemon-owned bridge process at all; see the superseded bridge-lifecycle
decision below.)

The current priority is to keep this ticket in `idea/`; do not create the
`todo/` or `ready/` implementation ticket yet. (Superseded by `(2578)=a`:
the two-phase `todo/` ticket was created, implemented, and is now in
`.done/`; see Completion Cross-Reference below.)

## Outcome Ledger

### Verified Findings

- Initial read-only exploration found no prior Computer Use or `gotto-hando`
  ticket or production implementation under `ai-docs/tickets/` or
  `agents-plugin-tool/`; only incidental model blurbs occur in testdata
  fixtures.
- `ConvHistoryAccess` and `DashboardControlAccess` are persisted on `Record`
  (`agents-plugin-tool/internal/wsagent/record.go:85-87,135-139`) as additive
  fields, with launch-time snapshots at `record.go:277-281` and
  `runner_lead_start.go:217-219,296-310`. Lead-only API guards are present at
  `agents-plugin-tool/internal/wsagent/http.go:352-353` and
  `runner_events.go:712-714`; lead menu toggles are present at
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js:405-409,432-436`.
- Lead environment overlays enter through `spec.Lead.Env` at
  `agents-plugin-tool/internal/wsagent/runner_lead_start.go:183-187`, then
  through `claudeLeadEnv` (`claude.go:132-143`) and `harnessEnv`
  (`backend.go:640-662`).
- `harnessEnv` currently matches environment names with exact case. On Windows,
  prepending `PATH` against inherited `Path` would create duplicate keys unless
  matching is case-folded like `agy_slots.go:53-63`.
- System-prompt/manual addenda are composed by `composeLeadInstructions`
  (`runner_instructions.go:88-126`, with a companion addendum precedent at
  `:110-113`). Claude injects them through
  `--append-system-prompt-file` (`claude.go:205,320,377`), and Codex uses
  `devInstructions` (`codex.go:292-298`). AgY and Pi instruction-injection
  paths were not verified in the initial exploration.
- Runtime download and caching precedents are `ws-mcp runtime fetch`
  (`agents-plugin-tool/cmd/ws-mcp/runtime_fetch.go:20-71`) and
  `agents-plugin-tool/internal/wsruntimeupdate/download.go:22-64,154`.
  These implement HTTPS-only downloads, redirect re-checks, SHA-256
  verification, a `--manifest-url` mirror hook, and staging under
  `<version>-<sha16>`.
- State cache roots are selected in
  `agents-plugin-tool/internal/wsstate/paths.go:19-25` using `WS_CACHE_HOME`
  and `ws@kang-sw-devenv`.
- Adding a Computer Use opt-in field to `Record` is expected to be a T0
  additive compatibility change. The complete cross-version surface must be
  confirmed when this concept becomes actionable.
- `ai-docs/manuals/performance.md` Rule 6 requires accounting for process-spawn
  cost: every spawn is AV-scanned on corporate Windows PCs, with a stated
  10-100x cost range. Binary resolution should therefore happen once at session
  start rather than once per action, and the injected manual should direct
  agents to batch multi-step GUI operations into one-line `gotto-hando` batch
  invocations.
- Because `PATH`, environment variables, and system-prompt manuals apply at
  process launch, toggling Computer Use on a running lead requires the existing
  restart-banner pattern.
- `ws-mcp-release.yml` has no Authenticode or notarization steps. Corporate
  Windows dogfooding is needed to assess unsigned `gotto-hando.exe`
  SmartScreen/V3 behavior and to document local-override or signing options.
- A local binary path cannot be copied unchanged to every remote target: for
  example, a Windows amd64 binary differs from a macOS arm64 target. The future
  manual must cover same-OS binary copying and cross-platform release fetch and
  installation instructions.

### Confirmed Decisions

- Use hybrid distribution (`(87)=a`): do not bundle `gotto-hando` in the default
  installer or release archive; download the version-pinned binary on first
  enable or explicit install into `<cache>/tools/gotto-hando/<ver>/` with
  HTTPS and `SHA256SUMS` verification, while supporting local-path and custom
  mirror overrides.
- **Superseded `(87)=b` via `(2581)=a`:** Integrate Computer Use through a
  **single passthrough MCP tool `ws/computer_use(args: string[])`** backed by
  the daemon-resolved standalone `gotto-hando` binary (kept outside system
  `PATH`), gated by the shared MCP live ON/OFF permission gate so toggling OFF
  revokes calls immediately without restarting the agent process while preserving
  `--help` as the single source of truth (no 30-subcommand MCP schema
  duplication).
- **Usage guidance (`(2577)=a`, `(2581)=a`):** Ship no standalone skill and do
  not inject full `--help` permanently; inject a concise 3-line `<ws-ambient>`
  pointer only while the session toggle is ON (removed immediately on OFF),
  directing the lead to call `ws/computer_use(args: ["--help"])` on first use
  and batch GUI actions.
- **User-only `/computer-use` composer command (`(2577)=a`, `(2581)=a`):**
  Expose `/computer-use` exclusively as a local dashboard composer command
  (hidden from agent playbooks/skills, matching `/insights`, `/sleep`, and
  `/alarm`) that auto-enables the session toggle ON and immediately submits any
  trailing prompt.
- Make Computer Use a per-lead opt-in (`(88)=a`). Do not propagate it
  automatically to child workers.
- **Superseded `(88)=a` bridge-lifecycle clause via `(2590)=a`:** the original
  plan had Werkschaft own the local GUI-session `--bridge` lifecycle (start and
  health-check it while at least one lead is opted in, stop or avoid starting
  it when the active count reaches zero). The landed implementation runs
  daemon-native instead: `ws/computer_use` spawns `gotto-hando local` directly
  per call, and Werkschaft never starts, stops, or supervises a bridge, because
  a daemon-spawned bridge would inherit the daemon's session and enable no
  local run while counting as consent to inbound SSH desktop control. Session
  or permission failures append a cached `local qinfo` readiness diagnostic.
  A user who wants inbound remote control runs their own bridge outside
  Werkschaft.
- **Superseded `(89)=b` via `(2578)=a`:** Proceed immediately with an actionable
  two-phase `todo/` ticket
  (`261206-feat-gotto-hando-computer-use-mcp-and-session-toggle`): Phase 1 for
  local detection/override + toggle + `ws/computer_use(args)` + `/computer-use`
  + ON-only `<ws-ambient>` pointer + `--bridge` supervision (the supervision
  phase was replaced by the `local qinfo` readiness diagnostic under
  `(2590)=a`); Phase 2 for HTTPS +
  `SHA256SUMS` auto-download and mirror override.

### Proposals

- Use a resolved binary path and one launch-time environment/manual overlay per
  lead, with Windows environment-name case folding, when the implementation is
  designed. This follows the existing injection points and the process-spawn
  cost finding but is not yet an implementation contract.
- Reuse the runtime updater's HTTPS, redirect, digest-verification, mirror, and
  cache-staging patterns for the `gotto-hando` installer. The exact manifest and
  version source remain open.
- Provide a concise curated manual addendum plus a pointer to
  `gotto-hando --help`, while retaining the binary's built-in help as the
  source of truth. This is a candidate documentation shape, not a settled
  contract.

### Open Questions

- Should version pinning use a hardcoded default tag plus a SHA-256 table in Go,
  or a signed manifest JSON? What is the upgrade UX?
- What exact environment variable names should be used (for example,
  `GOTTO_HANDO_BIN` and `GOTTO_HANDO_BRIDGE`)?
- Should `gotto-hando --help` be captured once at install time, or should the
  product ship a concise curated addendum plus a pointer to
  `gotto-hando --help`?
- How should Werkschaft supervise `--bridge` on Windows across desktop session,
  tray/Electron, and headless daemon-service contexts? What readiness check,
  idle shutdown grace period, and restart backoff should apply to the Named
  Pipe? (Superseded by `(2590)=a`: Werkschaft never supervises a bridge; see
  `ai-docs/manuals/gotto-hando-windows.md` for Windows desktop-session
  diagnosis.)
- Do AgY and Pi have environment-overlay and instruction-injection paths
  equivalent to the inspected Claude and Codex paths?
- What macOS Accessibility and Screen Recording permission prompts occur when
  Werkschaft spawns `--bridge`?
- How does unsigned `gotto-hando.exe` behave under SmartScreen and AhnLab V3 in
  corporate Windows environments, and what local-override or signing guidance
  is required?
- What restart-banner behavior should be shown when a lead changes the toggle
  while its process is running?

### Rejected Alternatives

- **Bundle a fixed binary in `ws-mcp-release.yml` or desktop installers.**
  This couples release cadences and ships an unsigned GUI-automation binary to
  corporate PCs that never enable Computer Use, increasing AhnLab V3 and
  SmartScreen false-positive risk.
- **Embed `gotto-hando` as a Go library subcommand (`ws-mcp hando ...`).**
  This is a poor fit for copying or deploying a standalone `gotto-hando`
  binary to remote SSH targets.
- **Require a manually user-launched `--bridge`.** This creates high friction
  for local GUI use.
- **Automatically propagate GUI control to `workdir-write` or `full` child
  workers.** Routine coding workers would then gain unintended desktop
  manipulation capability.
- **Promote immediately to a `todo/` and `ready/` execution ticket.** The
  confirmed priority is to research and defer implementation until the
  `chat-adapter` and `local-file-indexer` work has progressed.

## Completion Cross-Reference

- This concept landed as
  `261206-feat-gotto-hando-computer-use-mcp-and-session-toggle`
  (`ai-docs/tickets/.done/`, completed 2026-12-06, merge `3d720ba5e`,
  follow-up inventory-sync fix `f4a8290a1`): daemon-native
  `ws/computer_use(args: string[])` passthrough MCP tool with a live ON/OFF
  gate, the per-lead `ComputerUseAccess` toggle, the `/computer-use` composer
  command, the ON-only `<ws-ambient>` pointer, and two-phase delivery with no
  daemon-owned `--bridge` process (`(2590)=a`).
- Remaining Windows corporate acceptance: SmartScreen and AhnLab V3 validation
  of the unsigned `gotto-hando.exe` has not been performed; the pending
  validation status, troubleshooting, and allowlisting guidance live in
  `ai-docs/manuals/gotto-hando-windows.md`.


## Resolution (2026-12-12)

Implemented by 261206-feat-gotto-hando-computer-use-mcp-and-session-toggle (3d720ba5e3).
