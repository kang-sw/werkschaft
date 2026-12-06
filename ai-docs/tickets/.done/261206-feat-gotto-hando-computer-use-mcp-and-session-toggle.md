---
title: "gotto-hando 기반 Computer Use MCP 래퍼·세션 토글·자동 배포"
related:
  261203-research-gotto-hando-computer-use: research concept and updated outcome ledger
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 93dbaeed8b835184
sage-review-design-reviewed: 93dbaeed8b835184
completed: 2026-12-06
---

# gotto-hando Computer Use passthrough MCP, per-lead toggle, and hybrid distribution

## Background

Werkschaft needs an opt-in Computer Use capability backed by the owner-authored
`gotto-hando` desktop-control CLI without bloating the MCP schema, leaking GUI
control to child workers, or leaving desktop control callable after a user
toggles the session permission OFF.

`gotto-hando` already ships a single-source-of-truth `--help` manual, one-line
batch syntax, and in-process `local` runs from the GUI session (its
`--bridge` only relays SSH-started runs). Wrapping it behind a single passthrough MCP tool gated by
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
- **No Werkschaft-managed `--bridge`; cached `local qinfo` readiness
  diagnostic instead** (`(2590)=a`, superseding the `--bridge` supervision
  clause of `(88)=a`). In gotto-hando 0.2.x (Route Facts
  `external.gotto_hando`), a `local` run uses the bridge only for SSH-started
  processes. A bridge spawned by the daemon would inherit the daemon's session
  and TCC responsible process, so it enables no local run. A running bridge
  also counts as consent to inbound SSH desktop control. Werkschaft therefore
  never starts, stops, or probes `--bridge`. When a `ws/computer_use` run exits
  4 with `E_SESSION` or `E_PERMISSION` in its output, the handler appends a
  readiness diagnostic to the result. The diagnostic contains the output of
  `<binary> local qinfo` and a pointer to `--help-macos` / `--help-windows`
  (macOS also gets `ws/computer_use(args: ["local", "--request-perms"])`). The
  `qinfo` result is cached for 30s per resolved-binary cache key, so retry
  loops do not respawn it. Successful runs never spawn `qinfo`. Stuck keys
  after a hard kill: the daemon remembers that its last run was hard-killed
  after `WaitDelay`. When the next run exits 4 with `E_INPUT`, the result gets
  a note that keys may still be held from that killed run, with a pointer to
  `--help` (held-key release). The flag clears after any run that exits
  without `E_INPUT`. A user who wants inbound remote control runs their own
  bridge, outside Werkschaft.
  - *Rejected:* refcounted daemon-owned bridge supervision (`(2590)=b`), because
    it adds a long-lived process and inbound-SSH exposure without enabling any
    Phase 1 path. Deferring every readiness diagnostic to a remote-SSH ticket
    (`(2590)=c`).
- **Two-phase delivery** (`(2578)=a`, superseding `(89)=b`). Phase 1 targets
  immediate local dogfooding (local binary detection / local-path override,
  toggle, `ws/computer_use`, `/computer-use`, ON-only `<ws-ambient>` pointer,
  `qinfo` readiness diagnostic). Phase 2 adds hybrid binary distribution: never bundle
  `gotto-hando` in default Werkschaft installers or release archives; download a
  version-pinned binary on first enable or explicit Settings install into
  `<cache>/tools/gotto-hando/<ver>/` via HTTPS + `SHA256SUMS`, with local-path
  and custom mirror URL overrides (`(87)=a`).
  - *Rejected:* Bundling an unsigned GUI-automation binary in default installers
    or `ws-mcp-release.yml` (increases corporate Windows SmartScreen / AhnLab V3
    false-positive exposure); implementing both phases in a single monolithic
    pass; deferring ticketing until after `local-file-indexer`.
- **`ws/computer_use` invocation contract** (settled at `ready/` promotion).
  The handler runs inside the daemon process (the per-session MCP server is
  built daemon-side with the daemon as its live host:
  `agents-plugin-tool/cmd/ws-mcp/proxy.go#L285-L300`,
  `agents-plugin-tool/internal/mcp/process_env.go#L325-L328`), so the binary is
  spawned by the daemon and never appears on any agent `PATH`.
  - *Argument validation (nothing is spawned on failure, tool error):* `args`
    holds 1-64 strings, each at most 64 KiB (gotto-hando's own line limit),
    256 KiB total. The standalone forms `--help`, `--help-macos`,
    `--help-windows`, `--help-remote`, and `--version` pass alone. Every other
    call must name destination `local` as its first positional argument; any
    other `<dest>` is rejected because remote SSH workflows are out of scope.
    The destination is located by mirroring gotto-hando's option arity
    (`cmd/gotto-hando/options.go` `parseArgs`). `-f`/`--file`, `--delay`,
    `--out`, `--timeout`, `--remote-bin`, and `--expect-version` consume the
    next token, so `["--delay", "local", "winbox", ...]` is an SSH run to
    `winbox` and is rejected. gotto-hando has no `--opt=value` form, so
    exact-token matching suffices once the arity is mirrored.
    Reject `--bridge` (Werkschaft never runs a bridge, `(2590)=a`),
    `--remote-bin`, `--expect-version`, `--inline-captures`, `--out`
    (Werkschaft owns the capture directory), `--cancel-on-stdin-eof`
    (Werkschaft injects it), and `-f -`. Also reject a `local` call that
    carries neither a line nor `-f <path>` (and neither `--ping` nor
    `--request-perms`): gotto-hando would read its sequence from stdin, which
    it rejects together with `--cancel-on-stdin-eof` as `E_VALIDATE` exit 2.
    `-f <path>` and `[f]` file modifiers resolve against the lead's worktree
    root, which is the process working directory. Line commands are not
    filtered (including `exec[]`/`open[]`): desktop control the user opted
    into can already open a terminal and type, so a line filter adds no
    boundary.
  - *Spawn* (`gotto-hando >=0.2.1` contract, `(2593)=a`):
    `exec.CommandContext(resolvedBinary, args...)` with no shell. Werkschaft
    injects `--out <call dir>`, `--cancel-on-stdin-eof`, and an explicit
    `--timeout <effective deadline>`, replacing any caller `--timeout`. The
    daemon environment is passed minus `GOTTO_HANDO_OUT`. The child's stdin is
    an open pipe for the whole run, never `/dev/null` and never closed early.
    gotto-hando has no bridge environment or socket setting (its bridge
    endpoint is fixed per OS user), so nothing else is forwarded.
  - *Deadline* (`(2593)=a`): a caller `--timeout` is parsed with gotto-hando's
    DURATIONS grammar. Unparsable input or a value above the 540s cap is a
    Werkschaft validation error. gotto-hando itself rejects `<=0` as
    `E_VALIDATE` exit 2. The effective deadline is the caller value or the
    300s default, clamped as described below, and gotto-hando >=0.2.1 enforces
    it in direct `local` runs. On expiry the active op reports `err E_TIMEOUT`
    and the remaining ops `skip`. `releaseAll` then runs under a fresh bounded
    cleanup context and prints `warn` lines, followed by the `done` line and
    exit 1.
  - *Cancellation* (`(2593)=a`): on host deadline (effective deadline + 10s),
    MCP request cancellation, or toggle OFF, Werkschaft closes the child's
    stdin pipe. This is the sole graceful cancel signal on macOS, Linux, and
    headless `CREATE_NO_WINDOW` Windows daemons, and a daemon crash triggers
    the same `releaseAll` path. Werkschaft sends no `SIGINT`: the locked
    contract names stdin EOF as the cancel mechanism, and a `SIGINT` reaching
    a process without a local handler ends it through Go's default handler,
    skipping `releaseAll`. A process still alive 5s after stdin closes
    (`WaitDelay`) is hard-killed. gotto-hando's cancel outcome is
    `err E_CANCELED`, remaining ops `skip`, `releaseAll` `warn` lines, `done`,
    and exit 1. A cancel during preflight gives `abort: ... (E_CANCELED)` with
    exit 4, and exit 0 means every op finished before the cancel.
  - *Deadline cap and `ws/do` budget:* the maximum requested run deadline is
    540s, so the host deadline plus grace stays under the Codex client's
    `tool_timeout_sec` 600 (`ai-docs/manuals/codex-integration.md`). Inside
    `ws/do`, the effective deadline is clamped to the script's remaining
    budget minus the 10s grace and 5s `WaitDelay` (`internal/wsdo/types.go`:
    SoftDeadline 110s, HardDeadline 120s). The `ws/do` budget contract itself
    is unchanged. The result states the clamp, and the `ws/do` form of the
    ambient pointer mentions the shorter budget. A clamped deadline below 5s
    is refused before spawning, with a Werkschaft validation error naming the
    remaining `ws/do` budget. It is never passed to gotto-hando as a
    non-positive `--timeout`.
  - *Serialization:* one run at a time per daemon, since the desktop is a
    single shared resource and gotto-hando's own bridge is also one run at a
    time. A waiting call stays cancellable and counts against its own
    deadline.
  - *Result:* text content is stdout in gotto-hando's plain format, unchanged
    so it matches `--help`. Under >=0.2.1, direct `local` plain mode streams
    each op and flushes every completed op, `E_TIMEOUT`/`E_CANCELED`, `skip`,
    `releaseAll` `warn`, and `done` before exiting, so partial results survive
    a deadline or cancel. A `[stderr]` section follows when stderr is not
    empty, and `[exit N]` comes last. Each stream keeps its last 64 KiB behind a
    `[truncated N bytes]` marker (the hosted-exec preview maximum,
    `agents-plugin-tool/internal/mcp/server_exec_hosted.go#L183-L191`). A
    non-zero gotto-hando exit, including `E_TIMEOUT` exit 1, is a normal
    result. Only Werkschaft-side failures set `isError`: gate or permission
    refusal, validation, unresolved or too-old binary, spawn failure, a hard
    kill after `WaitDelay`, or cancellation by toggle OFF. The text names the
    cause and keeps whatever stdout was flushed.
  - *Images:* after exit, PNG files in the call's `--out` directory are
    attached as MCP image content after the text, at most the last 4 by
    gotto-hando's sequence-prefixed file name, each at most 10 MiB with MIME
    validation. This reuses the image-content path and bound in
    `agents-plugin-tool/internal/mcp/server_util.go#L330-L353` and
    `studio_attachment.go#L20-L41`. Capture paths always stay in the text, so
    `ws/do` callers and omitted images remain readable by path.
  - *Capture retention:* call directories live under the daemon state root at
    `computer-use/<conversation>/<call-id>/`. Each new call prunes the
    directory to the latest 20 call directories, and the conversation's
    directory is removed when its lead record closes.
  - *Rejected:* converting long runs into async exec jobs (GUI loops need the
    result in the call); returning a JSONL or inline-base64 transcript
    instead of the documented plain format, including a Werkschaft-side
    `--jsonl` cancel workaround on 0.2.0 (`(2593)=b`); keeping 0.2.0 with
    plain-mode kill and accepting stuck keys and lost output (`(2593)=c`);
    filtering `exec[]` lines.
- **Upstream prerequisite: `gotto-hando >=0.2.1`** (`(2593)=a`, contract locked
  with the gotto-hando lead under its owner decisions `(07..09)=a`). Version
  0.2.0's direct `local` path ignores `--timeout`, buffers plain output to the
  end, and has no cancel path that releases held keys (Route Facts
  `external.gotto_hando`). The deadline, cancellation, and streaming terms above
  depend on 0.2.1. Phase 1 and Phase 2 implementation starts once gotto-hando
  `v0.2.1` is tagged and published.
- **Read-only permission refuses `ws/computer_use`** (`(2594)=a`). A lead at the
  `read-only` permission level is refused on both the direct MCP path and the
  `ws/do` path, and the refusal text names the permission level. The check is
  specific to `ws/computer_use` and reads the lead's live permission level
  through the existing resolver (`cachedPermissionSelection` +
  `resolveLeadPermission`, as the lead branch of `bindDurableMCP` does in
  `agents-plugin-tool/internal/wsagent/mcp_session.go`). The generic gates
  (`permissionRefusal`, `readOnlyChildSafeRefusal`) cannot be relied on here:
  they key on `readOnlyAuthority()`
  (`agents-plugin-tool/internal/mcp/permission_gate.go:37-43`), which reads
  `CurrentAuthority` (set only for daemon-hosted processes, `mcp_session.go`
  `bindDurableMCP`) or `EnvPermissionLevel` (spawned workers only). Hosted
  external leads (Claude, Codex, Pi, agy) carry neither, and their per-call
  authority from `261206-feat-code-mode-shared-fs-and-raw-blobs` is never set
  as `CurrentAuthority`. `readOnlyAuthority()` itself is left unchanged, since
  widening it would restrict every other `ws/do` and exec path for those leads,
  outside this ticket's scope. The toggle stays independently settable to ON,
  preserving `261115-feat-ws-permission-profile` D1/D5 independence, and the
  lead menu popover shows an explicit "unavailable under read-only" state for
  a read-only session.
  - *Rejected:* the opt-in overriding read-only (`(2594)=b`); requiring
    `workdir-write` or higher to turn ON (`(2594)=c`).
- **Toggle OFF cancels in-flight work.** Turning `ComputerUseAccess` OFF
  cancels that lead's running or queued `ws/computer_use` call through an
  in-memory per-conversation cancel registry in the daemon. A running call is
  cancelled through the stdin-close path, so held keys are released. The call
  result reads `cancelled: Computer Use access was turned off`, followed by
  the flushed output. This is the same kill-switch semantics gotto-hando gives
  its own bridge.
  - *Rejected:* letting an in-flight run finish after OFF, bounded only by
    `--timeout`.
- **Binary resolution.** The resolution order is (1) core config key
  `computer_use.gotto_hando_path` (absolute path, global scope only, so a
  committed repo or project file cannot pick the executable), (2) the
  Phase 2 cache `<cache>/tools/gotto-hando/<ver>/` (added by Phase 2), (3)
  `exec.LookPath("gotto-hando")` on the daemon's own `PATH`. The candidate is
  validated once with `--version`, requiring at least `0.2.1` (the version
  that implements this contract's deadline, cancel, and streaming terms). The result is cached and keyed by
  (configured value, resolved path, size, mtime): each call re-stats the file
  and never spawns, so a config or install change invalidates the cache. An
  unresolved binary leaves the toggle usable, and the tool returns an error
  naming the config key.
  - *Rejected:* probing with `--version` on every call (process-spawn cost under
    `performance.md` Rule 6); allowing repo or project scope for the path key.
- **Ambient pointer placement.** The pointer is computed live per turn in
  `appendAmbient` (`agents-plugin-tool/internal/wsagent/ambient.go#L84-L156`)
  from the record's current flag. The steering path (`steerWithDirective`) is
  unchanged. When the session's discovery snapshot predates ON, so the tool
  is unlisted, the pointer names the by-name `ws/do` form
  (`ws.computer_use({args: [...]})`) instead of a direct call.
- **`/computer-use` ordering.** The composer awaits a successful lead settings
  request that sets `computer_use_access: true` before submitting any
  trailing text. On failure it shows the error, keeps the input, and submits
  nothing.
- **Phase 2 version pin and trust.** Pin the version as a Go constant
  (initially `0.2.1`, `(2593)=a`) plus an embedded per-platform SHA-256 table
  copied from the `v0.2.1` GitHub Release `SHA256SUMS`. The default base URL is
  `https://github.com/kang-sw/gotto-hando/releases/download/v<ver>/`, with
  asset names `gotto-hando-<goos>-<goarch>[.exe]` as published by the
  gotto-hando release workflow. The global-only key
  `computer_use.gotto_hando_mirror_url` replaces the base with the same file
  names. A download must match the embedded digest, and the fetched
  `SHA256SUMS` must list the same digest; a mismatch is rejected. Every hop,
  redirects included (GitHub redirects to its object host), must be HTTPS, and
  no loopback-HTTP exception applies. This is stricter than
  `wsruntimeupdate`'s `checkURL`
  (`agents-plugin-tool/internal/wsruntimeupdate/download.go#L27-L62`). Upgrades
  ship as a pin bump in a Werkschaft release; a successful install of a new
  `<ver>` prunes older version directories.
  - *Rejected:* trusting a mirror-served `SHA256SUMS` alone (gives integrity
    but no authenticity against a hostile mirror); a separately signed manifest
    JSON (new signing infrastructure the pin does not need).
- **Compatibility tier: T0 (transparent).** Scenarios:
  - Record: the additive `computer_use_access` field is retained across
    older-reader/writer round trips, because unknown top-level members are
    preserved (`agents-plugin-tool/internal/wsagent/record.go#L310-L370`).
  - Dashboard: a new frontend against an older daemon gets no field back and
    renders the toggle OFF. An older frontend against a new daemon shows no
    toggle, and the flag stays at its default `false`.
  - Config: older readers tolerate the unknown `computer_use.*` global keys,
    since `wsconfig` strictly decodes only the `tier_routing` and
    `werk_endpoints` values (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L135`,
    `werk_endpoints.go#L39`).
  - MCP: `ws/computer_use` is an additive gated tool, omitted from discovery
    when the snapshot is OFF. The additive hello snapshot field carries the
    flag, and the live gate is evaluated daemon-side.
  - Composer: `/computer-use` is an additive local command.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Security boundary:** `ws/computer_use` enforces Werkschaft's daemon/tool
  permission gate and keeps the daemon-managed binary outside system `PATH`,
  preventing accidental or post-OFF invocations through Werkschaft. It is not an
  OS sandbox if a `bypass`-mode session independently invokes a user-installed
  binary on global `PATH`. The gate keys on the bound conversation (as the
  conv and ext_chat precedents do, and per `5768a0211`). Native harness
  subagents that share the lead's own MCP connection, such as Claude Task
  subagents, therefore inherit an ON lead's access. Only ws child sessions are
  refused.
- **Parented sessions:** the lead settings route rejects
  `computer_use_access` for a session with a parent. The composer hides and
  refuses `/computer-use` there, which covers the agent-card composer of
  `261115-feat-ws-whiteboard-agent-card` Phase 2, so the flag cannot be turned
  ON where the gate always refuses.
- **Process-spawn cost (`performance.md` Rule 6):** Resolve the `gotto-hando`
  binary path once (invalidating only on config/install change) rather than
  probing on every action, and steer leads toward `gotto-hando` one-line batch
  calls in the `<ws-ambient>` pointer to limit corporate Windows AV spawn
  overhead.
- **i18n parity:** Add every new Settings, lead-menu, and composer slash-command
  UI string across all 11 locale tables (`wsi18n/tables/*.json`) and keep
  `wsi18n` table tests green.
- **External prerequisite:** gotto-hando `v0.2.1` must be tagged and published
  before Phase 1 or Phase 2 implementation starts (`(2593)=a`). It is not a
  Werkschaft ticket, so it carries no `blocked-by:` edge. Before starting, the
  implementer checks that the release and its `SHA256SUMS` exist. They also
  check that the published binary's `--help` documents the locked terms:
  `--cancel-on-stdin-eof`, `E_CANCELED` with its exit mapping, local
  `--timeout` enforcement, and plain-mode streaming. On a missing release or
  any mismatch, they stop and report.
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

## Prior Decisions

- 261203-research-gotto-hando-computer-use (2026-12-03, Confirmed Decisions): "Make Computer Use a per-lead opt-in (`(88)=a`). Do not propagate it automatically to child workers." — bearing: constrains
- a2d2e3b898 (2026-12-06, commit): "261203-research-gotto-hando-computer-use" — bearing: supports
- 2fd510d74 (2026-12-03, commit): "Keep Computer Use lead-only with Werkschaft-managed bridge lifecycle, matching existing lead security boundaries; reject child-worker propagation and manual bridge startup." — bearing: constrains (bridge-lifecycle clause superseded by `(2590)=a`)
- 5768a0211 (2026-11-29, commit): "companion-work gating uses the trusted bound conversation's record (recordReader.RecordByReplyID + isCompanionWorkRecord), not the call's session key" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/record.go#L91-L95 and #L286-L290 store desired grants and launch snapshots; ExtChatAccess is []string, the other two are bool. Creation is in agents-plugin-tool/internal/wsagent/runner_create.go#L366-L373; State projections in agents-plugin-tool/internal/wsagent/runner_state.go#L96-L102 and #L122-L123. HTTP settings decode/lead-only checks/update hooks are agents-plugin-tool/internal/wsagent/http.go#L324-L386 and #L421-L456; live persistence hooks are agents-plugin-tool/internal/wsagent/runner_events.go#L738-L791 and #L999-L1016. These are the state/API seams for ComputerUseAccess. |
| scope.surface | public-interface | New ws/computer_use tool, lead HTTP permission field, local /computer-use command and config keys. Menu sends settings for history/chat and settings/dashboard-control separately: agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js#L405-L409, #L535-L539, #L590-L594. Existing composer interception is agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js#L122-L159; /sleep posts /agents/:id/stop, /insights navigates, /alarm delegates to a dynamically loaded module, rather than these three all calling settings: agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-pickers.js#L189-L242. A settings request followed by trailing-text submission is new orchestration. |
| scope.new_public_symbol | yes | ws/computer_use(args: string[]) is new; canonical tool schemas/catalog are generated in agents-plugin-tool/internal/mcp/tools_generated.go from agents-plugin-tool/internal/mcp/toolsot/. Direct listing also has an explicit seam in agents-plugin-tool/internal/mcp/server_exec_cutover.go#L38-L44; adding only a handler does not establish discovery. |
| scope.new_type_contract | yes | ComputerUseAccess desired/effective state, args and output contract, config path/mirror settings. Trusted snapshot flow: agents-plugin-tool/internal/wsagent/runner_lead_start.go#L310-L327 and #L435-L436 → agents-plugin-tool/internal/wsagent/mcp_session.go#L698-L725 → agents-plugin-tool/internal/wsdashboard/proxy.go#L92-L102 (json- fields) → agents-plugin-tool/cmd/ws-mcp/proxy.go#L296-L298 → agents-plugin-tool/internal/mcp/process_env.go#L111-L126 and #L345-L357. Computer Use must extend the trusted binding, rejoin and teardown seams; current teardown clears snapshots in agents-plugin-tool/internal/wsagent/mcp_session.go#L876-L877. |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/conv_tools_test.go, agents-plugin-tool/internal/mcp/ext_chat_tools_test.go, agents-plugin-tool/internal/wsagent/ext_chat_access_test.go, agents-plugin-tool/internal/wsagent/dashboard_control_test.go and agents-plugin-tool/internal/wsdashboard/testdata/permission-controls.test.cjs exist; planned supervisor/resolver tests have no named new file yet. Locale directory agents-plugin-tool/internal/wsi18n/tables/ contains 11 JSON tables. GOOS=windows go vet is a planned verification command, not a result. |
| complexity.reuse_points | confirmed | Per-turn composition is turnInput → appendAmbient → ambientWithDirective in agents-plugin-tool/internal/wsagent/ambient.go#L84-L156. appendAmbient folds dynamic companion state beside cached base ambient; a live permission-conditioned directive has a seam here. Steering has a separate steerWithDirective path at #L159-L189. Process precedents: agents-plugin-tool/internal/mcp/worktree_hooks.go#L98-L125 uses timeout + exec.CommandContext, captures stdout/stderr together and sets WaitDelay; hosted exec uses argv, approval binding and jobs.Launch in agents-plugin-tool/internal/mcp/server_exec_hosted.go#L110-L191. Image content already exists: agents-plugin-tool/internal/mcp/server_util.go#L330-L353 and agents-plugin-tool/internal/mcp/studio_attachment.go#L20-L41 and #L117-L123 return base64 images after a text result, with a 10 MiB attachment bound and MIME validation. The attachment reader is session-inbox-confined, not a general screenshot-file reader. |
| complexity.side_effect_risk | high | GUI actions (held keys, focus changes) take effect on the shared desktop beyond a single call's text result. No daemon-owned long-lived process remains after `(2590)=a`. Under the locked `>=0.2.1` contract (`(2593)=a`), stdin EOF with `--cancel-on-stdin-eof` (Werkschaft cancel or daemon crash) and `--timeout` expiry both end the run through `releaseAll` under a fresh bounded cleanup context. A hard kill after the 5s `WaitDelay` remains the only path that can leave keys held by `kd`/`md` down; a held key then fails later preflights with `E_INPUT` (exit 4). For history: in v0.2.0 (tag = `d7169745`), a direct `local` run installs no interrupt handler (`signal.Notify(os.Interrupt)` exists only in bridge mode, `cmd/gotto-hando/dispatch_darwin.go:120`, `dispatch_windows.go:67`), so SIGINT or kill skips the end-of-run `releaseAll` (`internal/engine/run.go:193`). That gap is why 0.2.1 is required, and why Werkschaft sends no SIGINT. |
| risk.correctness | high | Start-time discovery and live authorization differ. agents-plugin-tool/internal/mcp/server_inventory.go#L364-L377 filters listing; server_dispatch.go#L280-L289 checks live chat/history access before execution. agents-plugin-tool/internal/mcp/conv_tools.go#L79-L106 permits live ON by name despite stale listing, with Companion exceptions; ext_chat_tools.go#L32-L65 requires an open top-level lead and live nonempty allowlist. daemon_tools.go#L60-L99 instead requires launch-effective AND persisted grants for ordinary leads and has role exceptions. Computer Use cannot copy the dashboard gate unchanged and satisfy live ON. |
| risk.fit | moderate | Config declaration seam: agents-plugin-tool/internal/mcp/config_registry.go (core) or canonical agents-plugin-wsflow/config-manifest.json, agy-config-manifest.json, dashboard-config-manifest.json (adapter), plus agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json, matching selectors/control and 11-locale labels/descriptions per ai-docs/manuals/config-settings-ui.md. Key names and global-only scope are settled in Decisions (Binary resolution, Phase 2 version pin). agents-plugin-tool/internal/wsstate/paths.go#L19-L24 establishes WS_CACHE_HOME; existing download checkURL permits loopback HTTP as well as HTTPS (agents-plugin-tool/internal/wsruntimeupdate/download.go#L27-L62), so reuse alone does not enforce this ticket's HTTPS-only contract. |
| risk.test | high | Needs live OFF/direct/do, live ON, child denial, UI request ordering, per-turn/steering ambient, process cancellation, readiness-diagnostic caching and platform GUI acceptance. Existing exec's 30-second HostedWindow converts to async rather than killing the process (agents-plugin-tool/internal/execjob/hosted_types.go#L257-L269); completion preview defaults to 4 KiB and caps at 64 KiB (agents-plugin-tool/internal/mcp/server_exec_hosted.go#L183-L191), with 1 MiB/job and 32 MiB total memory rings. Those are precedents, not selected Computer Use limits. |
| risk.security_or_contract | high | Desktop control and arbitrary passthrough argv require trusted top-level lead binding and live revocation. OFF cancellation, destination and flag restrictions, and screenshot limits are settled in Decisions. Record unknown-member preservation supports the additive field scenario (agents-plugin-tool/internal/wsagent/record.go#L310-L370); the entire T0 verdict still needs version-specific hello/config/tool scenarios, not just the Record field. |

### Upstream Contract Evidence (gotto-hando >=0.2.1)

| external.gotto_hando | required `>=0.2.1` (contract locked with the gotto-hando lead, its owner decisions `(07..09)=a`; unreleased at promotion); verified baseline v0.2.0 (local binary and tag v0.2.0 = `d7169745`) | Locked 0.2.1 contract, enforced in direct `local` runs: `--timeout` (`<=0` or invalid gives `E_VALIDATE` exit 2; expiry gives the active op `err E_TIMEOUT`, remaining ops `skip`, `releaseAll` `warn` lines, `done`, exit 1). `--cancel-on-stdin-eof`: stdin EOF cancels with `err E_CANCELED` and the same `skip`/`releaseAll`/`done`/exit 1 sequence, or `abort ... (E_CANCELED)` exit 4 during preflight; combining it with a stdin sequence (`-f -` or no lines) is `E_VALIDATE` exit 2. Plain mode streams each op and flushes everything before exit. v0.2.0 baseline, help text versus code: `--timeout` is documented as the whole-run deadline, but for a direct `local` run it is inert. `cmd/gotto-hando/dispatch.go:53-59` states this, and the plain path calls `engine.Run(context.Background(), ...)` at `:215-228`; only the SSH wrapper enforces it. Plain mode prints every result only after the run ends (`:215-228`), so a killed plain run leaves stdout empty. `--jsonl` mode streams each result and cancels the run when a stdout write fails (`:180-208`). The engine then skips the remaining ops as `skip`, ctx-aware sleeps return (`internal/engine/timing.go:46`), and `releaseAll` still runs. Cancellation takes effect only at the next result write, after the current op finishes. Help: `gotto-hando --help` SYNOPSIS/OPTIONS: `--out`, `--timeout` (default 300s), `-f`, `--jsonl`, `--inline-captures`, `--bridge` (exit 2 if another bridge of the user runs), `--version`; plain output with `cap <path>` lines and a final `done` line. `--help-remote` SESSION BRIDGE: `local` hands a run to the bridge only when `SSH_CONNECTION`/`SSH_TTY` is set (Windows also outside the active console session); started from the GUI session it never uses the bridge; "a running bridge IS the user's consent to remote desktop control"; endpoint fixed per user (macOS `~/Library/Application Support/gotto-hando/bridge.sock`, Windows `\\.\pipe\gotto-hando-<username>`); one run at a time; no readiness/health endpoint besides running a `qinfo` through it. `--help-windows`: never wrap the bridge in a service / Session 0. Release workflow `.github/workflows/release.yml` publishes `gotto-hando-<goos>-<goarch>[.exe]` plus `SHA256SUMS`; `scripts/install.sh` fetches from `https://github.com/kang-sw/gotto-hando/releases/download/v<VER>/`. |

## Phases

### Phase 1: Local binary passthrough MCP, per-lead toggle, /computer-use, and readiness diagnostic

Deliver end-to-end Computer Use usable immediately on machines with a local
`gotto-hando >=0.2.1` binary (starts once `v0.2.1` is published; see
**Upstream prerequisite**):

1. **Per-lead state, API, and UI toggle:** Add persisted `ComputerUseAccess`
   (default `false`, lead-only, never inherited by child workers) to
   `wsagent.Record`, expose it through the lead settings HTTP route and session
   permission menu popover alongside the existing 3 toggles, and snapshot it at
   proxy hello / MCP session creation. The settings route rejects the field
   for a parented session. The popover shows the "unavailable under
   read-only" state for a read-only session while keeping the toggle settable
   (**Read-only permission refuses `ws/computer_use`**).
2. **Single passthrough MCP tool (`ws/computer_use`):** Register
   `ws/computer_use(args: string[])` gated by `ComputerUseAccess` in
   `tools/list` / `ws/doc` / `ws/do` and live runtime dispatch:
   - Toggle OFF revokes direct and `ws/do` calls immediately without process
     restart.
   - Live toggle ON permits by-name calls immediately without process restart.
   - Resolve the binary per **Binary resolution** (Phase 1 declares the
     global-only core key `computer_use.gotto_hando_path` in
     `config_registry.go` with its Settings catalog row and 11-locale strings),
     and execute per the **`ws/computer_use` invocation contract** (argument
     validation, spawn, deadline/cancellation, serialization, result, images,
     capture retention).
   - Refuse callers other than a dashboard-hosted top-level lead whose live
     flag is ON; child sessions are refused even when their parent is ON.
     Refuse a read-only-permission lead on both the direct and `ws/do`
     dispatch paths, using the `ws/computer_use`-specific live-level check
     (**Read-only permission refuses `ws/computer_use`**), not
     `readOnlyAuthority()`.
   - Turning the toggle OFF cancels the lead's running or queued call
     (**Toggle OFF cancels in-flight work**).
   - Register discovery through the generated tool catalog
     (`internal/mcp/toolsot/` → `tools_generated.go`) and the direct-listing
     seam in `server_exec_cutover.go`, not only a handler.
3. **ON-only `<ws-ambient>` 3-line pointer:** Inject a concise 3-line ambient
   hint only on turns where `ComputerUseAccess` is currently ON (absent when
   OFF), pointing to `ws/computer_use(args: ["--help"])` and one-line batching,
   placed per **Ambient pointer placement** (by-name `ws/do` form when the
   tool is unlisted in the session's snapshot).
4. **User-only `/computer-use` composer command:** Add `/computer-use` to the
   dashboard composer's local command list (hidden from agent playbooks/skills).
   Submitting `/computer-use <text>` enables `ComputerUseAccess` for the active
   lead (if OFF) and sends `<text>`; submitting bare `/computer-use` enables the
   toggle and clears the input without posting an empty user turn. Ordering
   and failure handling follow **`/computer-use` ordering**.
5. **`local qinfo` readiness diagnostic (no bridge):** Per **No
   Werkschaft-managed `--bridge`** (`(2590)=a`), Werkschaft starts no bridge
   process and keeps no lead refcount. When a run exits 4 with `E_SESSION` or
   `E_PERMISSION`, `ws/computer_use` appends the cached `<binary> local qinfo`
   output and the platform help pointer (macOS: also the `--request-perms`
   form). The cache entry lasts 30s per resolved-binary key, and successful
   runs never spawn `qinfo`.

**Verification boundary:**
- Go unit tests for `ws/computer_use` discovery filtering and live ON/OFF gate
  (start-ON -> live-OFF denies direct & `ws/do`; start-OFF -> live-ON permits
  by-name; child sessions always denied; a hosted Claude lead at the read-only
  level, whose `readOnlyAuthority()` is false, refused on both the direct and
  the `ws/do` path while its toggle stays ON), modeled
  on `conv_tools_test.go` and `ext_chat_tools_test.go`.
- Go unit tests, using a fake gotto-hando test binary, for argument
  validation (rejected destinations and flags including caller
  `--cancel-on-stdin-eof`, `-f -`, and a `local` call with no line or
  `-f <path>`, arity-aware destination detection such as
  `["--delay", "local", "winbox"]`, size bounds, standalone help forms), the
  540s cap and `ws/do` budget clamp, parented-session refusal in the settings
  route, and the injected `--out`, `--cancel-on-stdin-eof`, and explicit
  `--timeout` with the worktree working directory. Also: stdin held open
  during the run; on host deadline, MCP cancel, and toggle OFF, stdin is
  closed with no SIGINT sent, followed by a hard kill only after `WaitDelay`;
  flushed partial plain output kept on cancel and timeout; `E_TIMEOUT` exit 1
  as a non-error result; toggle-OFF cancellation of a running and a queued
  call; one-run serialization, stream tail truncation and
  `[exit N]` framing, image attachment bounds (last 4, 10 MiB, MIME), capture
  retention pruning, and resolution-cache invalidation by config value and
  file stat with no per-call spawn. Tests follow `testing.md` event-driven
  synchronization.
- Unit tests for `<ws-ambient>` pointer presence only when ON, including the
  by-name `ws/do` form when the tool is unlisted. Readiness diagnostic tests
  with the fake binary: an exit-4 `E_SESSION`/`E_PERMISSION` run appends the
  `qinfo` output and help pointer, a retry within 30s reuses the cached
  `qinfo` without a new spawn, and a successful run spawns no `qinfo`. An
  `E_INPUT` exit 4 following a hard-killed run carries the held-key note,
  and one not following a hard kill does not. A `ws/do` clamp below 5s is
  refused before spawning.
- Frontend/composer test verifying `/computer-use` is local-only (not exposed in
  agent playbook commands), auto-enables the toggle, submits trailing text only
  after the settings request succeeds, and is hidden or refused for parented
  sessions. Also: the popover renders the "unavailable under read-only"
  state.
- Manual acceptance on macOS against a published `gotto-hando v0.2.1`: a
  `cap` run returns the image, and toggling OFF mid-`sleep` returns
  `E_CANCELED` with `releaseAll` lines.
- `wsi18n` locale parity tests across all 11 tables and `GOOS=windows go vet`.


### Result (f4a8290a1) - 2026-12-06

Implemented both authorized phases on `impl/develop/suds-hash-hardy`, based on
`17b53ffde17c8bf4ff9bc9ab77630e9947f7130b`.

- Added the persisted lead-only opt-in, trusted launch/rejoin snapshot, live
  direct and Code Mode gates, external-host read-only refusal, OFF cancellation,
  close cleanup, and live three-line ambient pointer. Child creation, malformed
  child grants, and Codex worker preapproval never expose Computer Use.
- Added the generated passthrough tool and direct discovery seam, local-only
  argv validation, serialized process manager, stdin EOF cancellation with
  bounded hard-kill fallback, deadline/budget handling, partial stream tails,
  bounded PNG attachments, capture pruning, and cached readiness diagnostics.
- Added the local composer command, read-only menu note, global path setting,
  and translations across all 11 locales. Real Chromium acceptance caught and
  verified the fix for lazy Settings module strings missing from its i18n
  payload (`0c6a8a454`).
- Kept the T0 design: existing unknown-member Record codec at
  `internal/wsagent/record.go:319-370` retains desired/snapshot fields through
  an older writer; `TestComputerUseT0OldWriterRetainsDesiredAndSnapshot`
  proves recovery. The hello capability is trusted-only (`json:"-"`), and
  generic `readOnlyAuthority()` is unchanged.
- Moved existing registry/catalog/Record helpers unchanged into adjacent files
  to keep touched authored code below 40,960 bytes. All authored code is LF-only;
  existing large locale tables, generated tool code, and the existing wire
  snapshot retain their established formats.

Verification (all commands from `agents-plugin-tool/` unless noted):

- PASS: complete affected MCP selectors
  `Test(ToolCatalog|ToolsGolden|ToolsGenerated|ComputerUse|DashboardSettingsUICatalog|ConvHistory|ExtChat|CodeMode|CodeSurface|ExecDirect)`.
- PASS: complete related session selectors
  `Test(ComputerUse|ConvHistoryAccess|RecordConvHistoryAccess|ExtChat|DashboardControl|TurnInputAmbient|WorkflowLanguage|HostedLeadAmbient)`;
  `TestCodexWorkerLaunchAuthorityAndApproval` also passes after correcting a
  proven stale baseline assertion for the already-present `fs.edit/fs.write`
  worker grants (`274924f6e`).
- PASS: `go test -count=1 -race ./internal/mcp ./internal/wsagent -run '^TestComputerUse'`;
  full `wscomputeruse` package and its full race suite.
- PASS: targeted dashboard/config/Settings locale payload tests, and
  `WS_PLAYWRIGHT_MODULE=/private/tmp/alarm-popup-browser/node_modules/playwright go test -count=1 -v ./internal/wsdashboard -run '^TestComputerUseBrowserAcceptance$'`
  (six real UI/HTTP/module acceptance groups, no browser script errors).
- PASS: frontend `npm run build && npm run verify && node build.mjs --check`
  (33 bundles, 1,775 passed, 3 skipped); full
  `go test -count=1 ./internal/wsi18n`; final
  `GOOS=windows GOARCH=amd64 go vet ./...`.
- Broad diagnostic sweeps were not claimed clean: the full MCP run reached its
  existing 10-minute package timeout during unrelated tracker/merge work.
  Its concrete stale tool/transfer inventories were corrected and their full
  affected families passed. The broad wsagent run's sole stale worker assertion
  was fixed and passed its focused rerun. No repeated broad sweep was needed.

Published prerequisite evidence was checked against v0.2.1, commit
`5565881ef7c2e232f9b0b942b36d4fe59a510990`: downloaded arm64 bytes matched
`5728b3ca10d8952c79903d51b7c943b8e755c0cdd8e5fd688bd6262a85218b05`;
release SHA256SUMS and the help's cancellation/deadline/streaming contract
matched the supplied evidence. Native `local qinfo` reported
`session=locked desktop=0,0 0x0 displays=0` with permissions present;
`local cap` returned exit 4 `E_SESSION`. Unlocked macOS capture and
mid-sleep GUI releaseAll acceptance are environment-unavailable, explicitly
accepted for closure by the lead on 2026-12-06 at 12:13:48Z. Deterministic
running/queued OFF, EOF cleanup, partial output, and image tests passed.

Independent exact-base `code-review-lite` report:
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/6491dcad-01-findings.md`.
It found no Critical or Minor findings and one Important cached-install issue,
resolved in Phase 2 below. The review included the Windows guide and the
Settings translation repair. The reviewer could not execute tests under its
read-only tool policy; implementation verification above supplies execution
evidence. No second review pass was run, per the lite one-pass protocol.

Omitted: the unrelated full Chromium sweep; unlocked native desktop acceptance
and corporate Windows AV dogfood (environment unavailable). No linked visual
reference required comparison.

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
2. **Configuration & Settings UI:** Expose local binary-path override (the
   Phase 1 key), custom mirror URL override (`computer_use.gotto_hando_mirror_url`,
   global-only core key) (for corporate/air-gapped environments), install/status
   action, and version display in Settings UI (11 locales), keeping the default
   installer and `ws-mcp-release.yml` free of `gotto-hando`.
3. **Corporate Windows guidance:** Document local-override / SmartScreen /
   AhnLab V3 handling based on Windows dogfooding findings.

**Verification boundary:**
- Unit tests covering HTTPS-only enforcement (loopback HTTP included),
  rejection of any non-HTTPS redirect hop while HTTPS cross-host redirects
  succeed, embedded-digest and `SHA256SUMS` mismatch rejection, atomic cache staging under `<cache>/tools/gotto-hando/<ver>/`,
  custom mirror override, and local-path precedence over auto-download.
- Settings UI & `wsi18n` 11-locale checks and `GOOS=windows go vet`.

### Result (f4a8290a1) - 2026-12-06

- Added the pinned 0.2.1 managed installer with all three supplied platform
  digests, HTTPS checks on every redirect hop, fetched SHA256SUMS plus embedded
  digest verification, same-filesystem staging, version pruning, bounded
  first-enable preparation, and explicit install/status/version HTTP and UI.
  Local override/cache/PATH precedence remains authoritative, including invalid
  overrides. Default installers and release archives do not bundle gotto-hando.
- Added the global-only mirror setting and all 11 locale strings. Both new
  executable-selection settings are explicitly excluded from config transfer;
  a separate read-only caller audit established that neither is exported or
  importable (`f4a8290a1`).
- Fixed the lite review's sole Important finding in `bcf0e61f0`: existing
  cached bytes must match the embedded digest before Install reports success.
  Verified bytes with lost execute permission are repaired without download.
  Damaged caches use fully verified staging plus a Windows-safe directory swap
  and rollback; lock failures retain the original and report a recovery path.
- Added Windows operations guidance in
  `ai-docs/manuals/gotto-hando-windows.md`, explicitly distinguishing suggested
  corporate review steps from unperformed SmartScreen/AhnLab V3 validation.

Verification:

- PASS: `go test -count=1 ./internal/wsconfigservice ./internal/wscomputeruse ./internal/wsconfig ./internal/wsi18n ./internal/wstestutil`.
- PASS: complete `Test(Transfer|ConfigTransfer|ComputerUse|ToolCatalog|ToolsGolden|ToolsGenerated|DashboardSettingsUICatalog)`
  families across `wsconfigservice` and `mcp`.
- PASS: full installer/package tests; affected installer/publication race tests,
  including corrupt/truncated/empty cache repair, no-download permission repair,
  failed-download preservation, publish failure rollback, and locked rollback.
- PASS: `TestRuntimeCapabilitiesCommandReportsWsflowContractSurface` after
  synchronizing the additive runtime inventory; the initial full command suite
  had only that manifest mismatch. Full `wspackage` tests passed.
- PASS (repository root): `python3 -m unittest discover -s agents-plugin-wsflow/tests -p test_wsflow_runtime_contract.py`
  (3 tests); package asset generation and `--check`.
- PASS: the frontend, all-locale, real Chromium Settings install/override
  acceptance, and final full Windows vet checks listed in Phase 1.
- PASS: final diff whitespace/LF/file-size audit and zero newly added
  `time.Sleep`/`time.After` calls in Go tests.

Review resolution: the sole Important finding in the Phase 1 linked report is
fixed and regression-tested; no Critical/Important findings remain unresolved.
No re-review was performed under the routed lite protocol.

The Route Facts housekeeping retained the upstream evidence verbatim.
`ws/tickets.verify` reports `OK=true` with no Findings and a nonblocking
`sage-review-freshness` advisory. The lead accepted that advisory without a
restamp on 2026-12-06 at 12:18:54Z because the pre-Result ticket diff was only
the authorized mechanical evidence-row relocation.

Omitted: corporate Windows native execution/SmartScreen/AhnLab validation and
unlocked macOS GUI acceptance, as documented above. No implementation
deliverable is omitted.
