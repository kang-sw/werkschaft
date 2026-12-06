---
title: "gotto-hando 기반 Computer Use MCP 래퍼·세션 토글·자동 배포"
related:
  261203-research-gotto-hando-computer-use: research concept and updated outcome ledger
---

# gotto-hando Computer Use passthrough MCP, per-lead toggle, and hybrid distribution

## Background

Werkschaft needs an opt-in Computer Use capability backed by the owner-authored
`gotto-hando` desktop-control CLI without bloating the MCP schema, leaking GUI
control to child workers, or leaving desktop control callable after a user
toggles the session permission OFF.

`gotto-hando` already ships a single-source-of-truth `--help` manual, one-line
batch syntax, and a local GUI-session `--bridge` over Unix domain socket /
Windows Named Pipe. Wrapping it behind a single passthrough MCP tool gated by
the existing per-lead session-permission infrastructure enables instant
server-side OFF revocation and no-restart live ON, while a two-phase rollout
allows immediate local dogfooding before adding corporate-safe HTTPS+SHA256
auto-distribution.

## Decisions

- **Per-lead opt-in toggle (`ComputerUseAccess`), never propagated to child
  workers** (`(88)=a`, `(2577)=a`). Follows the existing lead-only capability
  boundary (`ConvHistoryAccess`, `ExtChatAccess`, `DashboardControlAccess`),
  defaulting to `false`.
  - *Rejected:* Automatically propagating GUI control to `workdir-write` or
    `full` child workers.
- **Single passthrough MCP tool `ws/computer_use(args: string[])` with live
  server-side ON/OFF gate** (`(2581)=a`, superseding prior `(87)=b`). Expose one
  passthrough tool that invokes the daemon-resolved standalone `gotto-hando`
  binary (kept outside system `PATH`) instead of duplicating subcommands as
  separate MCP schemas. Enforce the session's live `ComputerUseAccess` flag in
  the shared MCP dispatch gate so toggling OFF revokes both direct calls and
  `ws/do` calls immediately without restarting the agent process, and live ON
  permits by-name invocation without restart (matching `conv_tools` and
  `ext_chat_tools`).
  - *Rejected:* Wrapping ~30 `gotto-hando` subcommands as individual MCP tools
    (schema bloat and drift); keeping standalone CLI/`PATH` exposure as the
    primary interface (already-running agent processes retain `PATH`/env after
    toggle OFF and can still invoke the binary).
- **`--help` as single source of truth with an ON-only 3-line `<ws-ambient>`
  pointer** (`(2577)=a`, `(2581)=a`). Ship no standalone Computer Use skill and
  do not dump full `--help` text into every turn's system prompt. Inject a
  concise 3-line `<ws-ambient>` pointer only while the lead's toggle is ON
  (removed immediately when OFF), telling the lead that desktop control is
  enabled via `ws/computer_use(args: [...])`, to call
  `ws/computer_use(args: ["--help"])` on first use, and to batch multi-step GUI
  actions into one-line calls.
  - *Rejected:* Shipping a separate `.werkschaft/skills/` Computer Use skill;
    caching and permanently injecting the full `--help` output into prompts.
- **User-only dashboard composer slash command `/computer-use`** (`(2577)=a`,
  `(2581)=a`). Register `/computer-use` exclusively as a local dashboard
  composer command (never exposed to agent playbooks or skills, matching
  `/insights`, `/sleep`, and `/alarm`). Invoking `/computer-use <prompt>`
  auto-enables the current lead's Computer Use toggle ON and immediately submits
  `<prompt>`; invoking bare `/computer-use` enables the toggle ON without
  posting an empty user turn.
- **Daemon-owned local `--bridge` lifecycle** (`(88)=a`). While at least one
  active lead has Computer Use ON, Werkschaft automatically starts and
  health-checks `gotto-hando --bridge` in the local GUI session; when the active
  opted-in count reaches zero, Werkschaft does not start it or stops it.
  - *Rejected:* Requiring the user to manually launch and manage `--bridge`.
- **Two-phase delivery** (`(2578)=a`, superseding `(89)=b`). Phase 1 targets
  immediate local dogfooding (local binary detection / local-path override,
  toggle, `ws/computer_use`, `/computer-use`, ON-only `<ws-ambient>` pointer,
  `--bridge` supervision). Phase 2 adds hybrid binary distribution: never bundle
  `gotto-hando` in default Werkschaft installers or release archives; download a
  version-pinned binary on first enable or explicit Settings install into
  `<cache>/tools/gotto-hando/<ver>/` via HTTPS + `SHA256SUMS`, with local-path
  and custom mirror URL overrides (`(87)=a`).
  - *Rejected:* Bundling an unsigned GUI-automation binary in default installers
    or `ws-mcp-release.yml` (increases corporate Windows SmartScreen / AhnLab V3
    false-positive exposure); implementing both phases in a single monolithic
    pass; deferring ticketing until after `local-file-indexer`.
- **Compatibility tier: T0 (transparent).** Additive `computer_use_access` field
  on session `Record` (ignored by older binaries), additive gated MCP tool
  `ws/computer_use` (omitted when disabled), additive config settings for local
  path and mirror URL, and additive local composer slash command.

## Constraints

- Follow the matching manuals in `AGENTS.md` `### Implementation Conventions`:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
- **Security boundary:** `ws/computer_use` enforces Werkschaft's daemon/tool
  permission gate and keeps the daemon-managed binary outside system `PATH`,
  preventing accidental or post-OFF invocations through Werkschaft. It is not an
  OS sandbox if a `bypass`-mode session independently invokes a user-installed
  binary on global `PATH`.
- **Process-spawn cost (`performance.md` Rule 6):** Resolve the `gotto-hando`
  binary path once (invalidating only on config/install change) rather than
  probing on every action, and steer leads toward `gotto-hando` one-line batch
  calls in the `<ws-ambient>` pointer to limit corporate Windows AV spawn
  overhead.
- **i18n parity:** Add every new Settings, lead-menu, and composer slash-command
  UI string across all 11 locale tables (`wsi18n/tables/*.json`) and keep
  `wsi18n` table tests green.
- **Out of scope for Phase 1:** Automatic HTTPS binary download/mirror (Phase 2)
  and remote SSH `gotto-hando` deployment/copying workflows.

## Prior Art

- **Per-lead capability toggles & live MCP gates:** lead menu controls in
  `dashboard-lead-menu.js`, HTTP settings routes in `internal/wsagent/http.go`,
  persisted flags in `internal/wsagent/record.go` and `runner_events.go`,
  process-start discovery filtering in `internal/mcp/server_inventory.go`, and
  live dispatch enforcement in `internal/mcp/server_dispatch.go`,
  `conv_tools.go`, `ext_chat_tools.go`, and `daemon_tools.go`.
- **User-only local composer commands:** local command interception in
  `dashboard-composer-pickers.js` and `dashboard-composer-delivery.js`, kept
  separate from agent-facing `PlaybookCommands` in `wsagent/hosted_prompt.go`.
- **HTTPS + SHA-256 cached binary fetch (Phase 2):** `cmd/ws-mcp/runtime_fetch.go`,
  `internal/wsruntimeupdate/download.go`, and `internal/wsstate/paths.go`.

## Phases

### Phase 1: Local binary passthrough MCP, per-lead toggle, /computer-use, and --bridge lifecycle

Deliver end-to-end Computer Use usable immediately on machines with a local
`gotto-hando` binary:

1. **Per-lead state, API, and UI toggle:** Add persisted `ComputerUseAccess`
   (default `false`, lead-only, never inherited by child workers) to
   `wsagent.Record`, expose it through the lead settings HTTP route and session
   permission menu popover alongside the existing 3 toggles, and snapshot it at
   proxy hello / MCP session creation.
2. **Single passthrough MCP tool (`ws/computer_use`):** Register
   `ws/computer_use(args: string[])` gated by `ComputerUseAccess` in
   `tools/list` / `ws/doc` / `ws/do` and live runtime dispatch:
   - Toggle OFF revokes direct and `ws/do` calls immediately without process
     restart.
   - Live toggle ON permits by-name calls immediately without process restart.
   - Resolve the `gotto-hando` binary from the configured local override path
     (or local cache/detection path without adding it to agent `PATH`), passing
     `args` directly to `exec.CommandContext` (no shell interpolation) and
     forwarding bridge environment/socket configuration.
   - Exact timeout/output/image return details and arg safety checks are to be
     settled during `ready/` promotion fact population and Sage review.
3. **ON-only `<ws-ambient>` 3-line pointer:** Inject a concise 3-line ambient
   hint only on turns where `ComputerUseAccess` is currently ON (absent when
   OFF), pointing to `ws/computer_use(args: ["--help"])` and one-line batching.
4. **User-only `/computer-use` composer command:** Add `/computer-use` to the
   dashboard composer's local command list (hidden from agent playbooks/skills).
   Submitting `/computer-use <text>` enables `ComputerUseAccess` for the active
   lead (if OFF) and sends `<text>`; submitting bare `/computer-use` enables the
   toggle and clears the input without posting an empty user turn.
5. **Daemon-owned `--bridge` supervision:** Reference-count active leads with
   `ComputerUseAccess == true`. Start and health-check `gotto-hando --bridge`
   when the count transitions `0 -> 1`, and stop it cleanly when the count
   returns to `0` (or on daemon shutdown). Exact readiness probe, restart
   backoff, and Windows Named Pipe / macOS socket handling are finalized at
   `ready/` promotion.

**Verification boundary:**
- Go unit tests for `ws/computer_use` discovery filtering and live ON/OFF gate
  (start-ON -> live-OFF denies direct & `ws/do`; start-OFF -> live-ON permits
  by-name; child sessions always denied), modeled on `conv_tools_test.go` and
  `ext_chat_tools_test.go`.
- Unit tests for `<ws-ambient>` pointer presence only when ON, `--bridge`
  supervisor refcount start/stop transitions, and local binary resolution.
- Frontend/composer test verifying `/computer-use` is local-only (not exposed in
  agent playbook commands), auto-enables the toggle, and submits trailing text.
- `wsi18n` locale parity tests across all 11 tables and `GOOS=windows go vet`.

### Phase 2: Hybrid HTTPS + SHA256SUMS auto-download and mirror override

Build on Phase 1's landed local-override and binary-resolution seam to enable
zero-manual-install onboarding without bundling `gotto-hando` in default
releases:

1. **Version-pinned HTTPS + `SHA256SUMS` installer:** On first Computer Use
   enable (when no local override or cached binary exists) or explicit Settings
   install action, download the platform-appropriate `gotto-hando` binary into
   `<cache>/tools/gotto-hando/<ver>/` over HTTPS with redirect re-checks and
   `SHA256SUMS` verification, reusing `wsruntimeupdate` download/staging
   patterns.
2. **Configuration & Settings UI:** Expose local binary-path override, custom
   mirror URL override (for corporate/air-gapped environments), install/status
   action, and version display in Settings UI (11 locales), keeping the default
   installer and `ws-mcp-release.yml` free of `gotto-hando`.
3. **Corporate Windows guidance:** Document local-override / SmartScreen /
   AhnLab V3 handling based on Windows dogfooding findings.

**Verification boundary:**
- Unit tests covering HTTPS-only enforcement, redirect rejection, `SHA256SUMS`
  mismatch rejection, atomic cache staging under `<cache>/tools/gotto-hando/<ver>/`,
  custom mirror override, and local-path precedence over auto-download.
- Settings UI & `wsi18n` 11-locale checks and `GOOS=windows go vet`.
