---
title: "AGY MCP 별칭 고정(Boundary 4) 및 v0.56.2+ Phase 2 멀티플렉싱 기본값 활성화"
blocked-by:
  - 261222-feat-v056-codex-mux-default-on
  - 261225-feat-agy-prelaunch-version-probe-cutover-gate
related:
  261222-feat-v056-codex-mux-default-on: prerequisite
  261225-feat-agy-prelaunch-version-probe-cutover-gate: Phase 2 agy.acp_multiplexer default-ON gate per Owner (7539)=b / (7946)=b
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 2bbeb5d157507970
sage-review-design-reviewed: 17ffb2b24c13f304
---

# AGY MCP Alias Stability (Boundary 4) and v0.56.2+ Phase 2 Multiplexer Default-ON

## Background

Dogfood `#254`: an AGY conversation hosted through the shared `acpshard`
multiplexer loses its stable MCP identity. The downstream `ws` MCP server is
registered under the literal name `"ws"`, but a shared `agy acp` child serving
multiple conversations disambiguates duplicate names, so the effective alias
rotates to a `ws_<8hex>` form after an idle recycle or `session/resume`. The
downstream contract expects `"ws"`, so the alias must be made deterministic
per conversation and translated at the shard boundary instead of leaking the
child-local disambiguator to callers.

Separately, `agy.acp_multiplexer` still ships disabled by default. The live
probe evidence below shows the AGY alias behaviour is now understood and
fixable. Phase 1 fixed `#254` (Boundary 4) and has already landed on
`develop`; Phase 2 flips the AGY multiplexer default to `true` in
`v0.56.2+`, behind the existing strict 2-phase gate, per Owner `(6686)=a`.
The ticket stem is retained for stable history and Phase 1 Result references. Codex already flipped in `v0.56.0` (see Decisions); Pi SDK multiplexing
has no user toggle and is already unconditional; Claude CLI 2.1.346 stays 1:1
per session with 15-minute idle parking and is out of scope.

### Verified plumbing finding (seam check, re-verified on `7c463e60a070`)

`SpawnSpec.Session` already carries the persistent conversation identity into
`acpshard.Host.Start` — no new durable field in `LaunchSpec` or
`SpawnSpec` is needed:

- `agents-plugin-tool/internal/wsagent/holder.go:121-134` defines
  `holderSession` with `ReplyID` (`json:"reply_id"`, line 125);
  `holder.go:262,266-267` marshals `h.session` into
  `wsholder.LaunchSpec{Session: raw, ...}`. Lead/worker holder sessions are
  built with that `ReplyID` at
  `agents-plugin-tool/internal/wsagent/runner_lead_start.go:119` and
  `agents-plugin-tool/internal/wsagent/runner_process.go:539`.
- `agents-plugin-tool/internal/holderhub/core_shards.go:234-238` forwards
  `Session: spec.Session` into `core.ShardLaunchOptions`.
- `agents-plugin-tool/internal/wsholdergo/tenant_registry.go:301-312`
  (`reserveTenantChildLocked`) stores the launch `Session` on the reserved
  child (`c.session = append(json.RawMessage(nil), o.Session...)`, line 312).
- `agents-plugin-tool/internal/wsholdergo/child.go:213-220` restores it at
  spawn (`raw.Session = c.session` when `c.shardLaunch != nil`, line 217), and
  `child.go:330-331` passes the normalized `SpawnSpec` — including
  `Session` (`internal/wsholdergo/types.go:258-263`, field at line 263) — to
  `Starter.Start`, i.e. `acpshard.Host.Start` at
  `agents-plugin-tool/internal/acpshard/host.go:125`.
- Gap to close in Phase 1 only: `normalizeHostSpec`
  (`host.go:1011-1077`) builds a host-only copy (`host.go:1068-1075`) that
  drops `Session`, and `Host.Start` calls `h.router.ensureChild(spec.ChildID)`
  with the child id alone (`host.go:180` and `host.go:236`). Phase 1 therefore
  parses `reply_id` out of the incoming `spec.Session` in `Host.Start`
  BEFORE `normalizeHostSpec(spec, ...)` runs at `host.go:144`, and threads it
  into `childState` — no `LaunchSpec`/`SpawnSpec` schema change.

### Verified live-probe finding (Boundary 4, recorded 2026-12-22)

Empirical probes on `agy 1.6.1` (recorded in the superseded pre-`v0.56.0`
draft of this work):

- Probe 1 confirmed duplicate `"ws"` triggers AGY's `_<8hex>`
  disambiguator.
- Probe 2 confirmed unique deterministic `"ws_<8hex>"` names are preserved
  verbatim.
- Probe 3 confirmed `session/resume` in a fresh recycled `agy acp` process
  (new loopback port, new bearer token) preserved `"ws_11223344"` 100%
  verbatim.

### Verified locale count (seam check, re-verified on `7c463e60a070`)

All 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`
(`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`,
`pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) carry
`js.settings.key.agy.acp_multiplexer.description` at line 4593, currently
with neutral wording (no enabled-by-default / opt-out text). The Codex
precedent after `v0.56.0` is
`js.settings.key.codex.app_server_multiplexer.description` at
`en.json:8541` ("Read at launch; enabled by default. Set false to disable.
…") — the AGY wording in Phase 2 mirrors that pattern.

## Decisions

- `(6497)` (revised 2026-12-22 10:57 KST) & `(6572)=a` (2026-12-22
  18:59 KST) [provenance]: Codex default-ON shipped in `v0.56.0`
  (`261222-feat-v056-codex-mux-default-on`, `.done/`, consuming
  `(6518)`/`(6519)`/`(6528)`); AGY Boundary 4 + AGY default-ON were deferred
  to `v0.56.1` in a refreshed AGY-only ticket. This ticket is that refresh:
  the superseded prior draft's Codex half (Phase-2 Codex flip) and its reused
  decision IDs `(6518)`/`(6519)` are discarded entirely — no Codex work
  remains here, and no decision in this ticket reuses those IDs.
  - Rejected: carrying the prior combined Codex+AGY draft forward unchanged;
    `(6497)=b` (ship Codex only in `v0.56.0` inside the combined ticket
    without an AGY-only follow-up — superseded by the deferral above);
    `(6497)=c` (flip both ON in `v0.56.0` without fixing `#254`).
- `(6573)=ok` [announced, release target superseded by Owner `(6686)=a`]:
  Retain the standalone AGY-only **T0** patch ticket within the existing
  `0.56` T3 boundary. The original release target was `v0.56.1`; the active
  Phase 2 target is now `v0.56.2+`. Update
  `ai-docs/manuals/release-compatibility.md` Row 63 (`:225`) AGY entry to
  reflect default-ON in `v0.56.2+`: an explicit stored `false` is still
  honored, and only unset defaults flip to `true`.
  - T0 compatibility rationale (source-backed): the flip changes only the
    unset/builtin default — the built-in `"false"` at
    `agents-plugin-tool/internal/wsagent/agy_watchdog.go:159` and the
    `readBool(..., false)` fallback at `agy_watchdog.go:178`, plus the
    manifest `"default": false` at
    `agents-plugin-wsflow/agy-config-manifest.json:46` — while an explicit
    `false` at project/repo/global scope keeps winning under the existing
    `project > repo > global > builtin` precedence (Codex precedent:
    `ai-docs/manuals/ws-mcp.md:2927-2930`). Every guardrail below is
    preserved verbatim, so no caller-visible contract changes for sessions
    that store an explicit value: non-sharded AGY never enters `acpshard`
    (`agyShardEligible`,
    `agents-plugin-tool/internal/wsagent/agy_shard.go:25-41`); the
    `http2debug`/custom-env bypass stays (`agy_shard.go:29-40` eligibility,
    `agyEnvHasHTTP2Debug` at `agy_shard.go:43-58`, and the shared-host
    rejection at `acpshard/host.go:1054-1055`); the stall log check stays
    disabled on shared shards (`agy_watchdog.go:216`,
    `silenceTimerEnabled` requires `!c.isShardHolder()`); legacy
    `ws_<8hex>` / `mcp_ws_<8hex>_*` transcript tolerance stays intact
    (`agents-plugin-tool/internal/wsagent/agy_dialect.go:303-324`,
    `agents-plugin-tool/internal/wsdashboard/page_format.go:234-257`);
    Claude and Pi are untouched, and Codex's shipped default wiring
    (`exec_cutover.go:234` builtin `"true"`) is not modified.
  - Rejected: a separate T3 minor-boundary change for the AGY flip;
    flipping the default without updating Row 63.
- `(6574)=ok` [technical]:
  - **Boundary 4 deterministic alias & bidirectional rewrite:** Derive the
    deterministic alias inside `acpshard` as
    `ws_<8hex> = "ws_" + hex(SHA-256("ws-acp-mcp-alias-v1:" + reply_id)[:4])`.
    Parse `reply_id` from `SpawnSpec.Session` in `Host.Start` BEFORE
    `normalizeHostSpec` (`host.go:144`), seed `childState`
    (`agents-plugin-tool/internal/acpshard/router.go:53-57`), and ensure
    every router-internal `ensureChild` call (`router.go:253,291,304,327,359`)
    preserves the seeded alias without clobbering it — only the `Host.Start`
    seeding path (`host.go:180,236`) may set it. When `reply_id` is
    empty/missing/unparseable, derive a per-child unique fallback keyed on
    `ChildID` instead: the shared literal `"ws"` (or any constant alias) is
    NEVER forwarded to a shared `agy acp` host. The fallback's rotation on
    `ChildID` recycle and the accepted 32-bit suffix collision margin
    across a single slot's concurrent child count are documented in code
    and pinned by tests. Rewrite outbound `session/new` and
    `session/resume` `params.mcpServers` entries named `"ws"` to the child's
    deterministic `ws_<8hex>` in `router.fromChildRequest`
    (`router.go:187-277`; note the line is marshaled at
    `router.go:246-248`, before `ensureChild` at `:253`, so the rewrite must
    happen before marshaling), and transparently rewrite inbound permission
    requests (`params` `ServerName` in `router.fromHostRequest`,
    `router.go:403-443`) and notifications (`mcp_ws_<8hex>_*` tool names in
    `router.fromHostNotification`, `router.go:446-456`) back to `"ws"` /
    `mcp_ws_*`. As corrected by `(6581)=a`, do not globally reserve
    `^ws_[0-9a-f]{8}$` in `Profile.validate`: keep stored profiles valid and
    contain user MCP names matching that namespace exclusively at shared AGY
    launch by using a dedicated 1:1 process for affected profiles. Normal
    shared launches keep exact deterministic aliases; dedicated launches
    keep canonical `"ws"`. Existing literal `"ws"` rejection is unchanged.
    - Rejected: ephemeral `ChildID`/`SessionID`/bearer-token alias keys as
      the primary derivation (they do not survive recycle/resume/restart —
      `ChildID` is only the empty-`reply_id` fallback key, above);
      manifest-only default flip without the runtime watchdog flip (the
      manifest is not the runtime authority: `agy_watchdog.go:159,178`
      hardcoded fallbacks would keep unset resolving to `false`).
  - **11-locale settings descriptions & digest:** Add enabled-by-default
    and explicit-`false` opt-out wording (mirroring the Codex precedent at
    `en.json:8541`) to all 11 locale AGY multiplexer descriptions
    (`agents-plugin-tool/internal/wsi18n/tables/*.json:4593`), the
    `agents-plugin-wsflow/agy-config-manifest.json:47` description, and
    refresh `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`
    (AGY entry at line 2; enforced by
    `TestSettingsDescriptionsMatchTheLocaleReviewFixture` in
    `agents-plugin-tool/internal/mcp/settings_description_digest_test.go:58`).
    - Rejected: leaving the AGY descriptions neutral without
      default/opt-out wording (users could not discover the explicit-
      `false` opt-out from the settings surface).
  - **AGY-only flip sites:** Flip only AGY-owned default sites —
    `agy_watchdog.go:159` builtin `"false" -> "true"` and `:178` `readBool`
    fallback `false -> true`;
    `agents-plugin-wsflow/agy-config-manifest.json:46` `"default": true`;
    the `wsconfig/scope.go:308-312` comment (from "(default false,
    dedicated process per session)" to enabled-by-default with project >
    repo > global > builtin precedence, mirroring the Codex comment at
    `scope.go:314-317`); `config_manifest_parity_test.go` AGY pin
    (`TestShippedAgyStallCutoffConfig`, `:131-140`, `"agy.acp_multiplexer": false`
    at `:139`); `agy_shard_test.go` unset-default case
    (`:416-426`); and new explicit-`false` / unset-`true` runtime tests.
    Docs: `ai-docs/manuals/ws-mcp.md:2927-2932` and `:4104-4108` (keep the
    explicit-disable recovery guidance) plus Row 63
    (`release-compatibility.md:225`). Do NOT touch Codex's shipped
    `rolloutResolver` builtin (`exec_cutover.go:221-234`, `"true"` at
    `:234`).
  - **Expanded live verification:** Extend the live tests
    (`agents-plugin-tool/internal/acpshard/live_test.go`
    `TestMuxLiveIsolation` at `:372`;
    `agents-plugin-tool/internal/acpshard/lead_live_test.go`
    `TestMuxLiveHostedLeads` at `:399`) and the recovery coverage
    (`agents-plugin-tool/internal/wsagent/agy_shard_recovery_test.go`
    `TestAgyShardRestartMCPRestorationForHeldWorker` at `:367`) to assert
    the EXACT deterministic derived alias — not merely any `ws_<8hex>`
    (the current weak allowlist is `isAllowedLeadMCPServerName` at
    `lead_live_test.go:126-140`) — across idle recycle+resume,
    daemon-restart/holder-handoff rejoin, AND a `tools/call` round-trip
    (reproducing/guarding the stale cached tool-prefix bug observed in
    live `whiteboard-executor` sessions; cf. the existing `tools/call`
    count assertion at `lead_live_test.go:732-733`).
- `(6575)=a` [policy, release target superseded by Owner `(6686)=a`]:
  Retain a single ticket with a strict **2-phase gate**. The original
  `v0.56.1` release target is superseded for unfinished Phase 2 by
  `v0.56.2+`; Phase 1 is already landed on `develop`:
  - **Phase 1:** Implement and verify Boundary 4 (deterministic `reply_id`
    MCP alias derivation, bidirectional outbound/inbound rewriting,
    shared-AGY collision detection with dedicated fallback per `(6581)=a`,
    stored-profile compatibility and isolation unit tests + expanded
    live tests covering recycle+resume, daemon-restart/holder-handoff
    rejoin, and `tools/call` round-trip) while the AGY default remains
    `false`.
  - **Phase 2 (gated on Phase 1 passing, target `v0.56.2+`):** Flip the AGY multiplexer
    default to `true`, enforce `session`-scope exclusion (`(6576)=a`),
    update 11-locale i18n/manifest/digest/docs/Row 63/tests, and verify
    full unit + parity + live tests (followed by Office/Home canary
    verification after merge).
  - Rejected `(6575)=b`: Splitting Phase 1 and Phase 2 into two separate
    tickets.
- `(6686)=a` [policy, Owner-confirmed 2026-12-23 11:34 KST, Whiteboard
  `v056-cutover-deadend-trap-elimination`]: Supersedes only the release-target
  commitments in `(6573)` / `(6575)` and the historical AGY deferral in
  `261222-feat-v056-codex-mux-default-on`. Reserve `v0.56.1` for the minimal
  emergency hotfix branched from `v0.56.0` (`6f8590f735d2`):
  `261223-bug-v056-cutover-deadend-trap-elimination`, plus verified `wrapHold`
  if needed, preserving T0–T2 compatibility and merging back to `develop`.
  All non-P0 post-`v0.56.0` develop work, including this ticket's Phase 2
  AGY default-ON and Row 63 release target, moves to `v0.56.2+`. Historical
  provenance quotes and frozen Phase 1 remain unchanged.
- `(6576)=a` [policy]: Exclude `session` scope for
  `agy.acp_multiplexer` — align the runtime precedence to
  `project > repo > global > builtin` (matching Codex `(6528)` in
  `codex_shard.go:21-26`, where `GetBool("", ...)` at `:26` deliberately
  supplies an empty session key, and the existing dashboard settings UI
  `noSession` contract at
  `agents-plugin-tool/internal/mcp/dashboard_settings_config.go:398-409`,
  which already lists `agy.acp_multiplexer` at `:405-407` and Codex at
  `:408-409`). This fixes the current mismatch where `agy_watchdog.go:162`
  reads `bools.Get(c.rec.WSKey, ...)` (session-keyed) for the multiplexer:
  the multiplexer lookup must use the empty session key instead. Pin with
  unit tests proving a session-scoped value is ignored while
  `project`/`repo`/`global` `false` overrides builtin `true`, and update
  `scope.go:308-312` / `ws-mcp.md` (the `:4104-4108` recovery guidance
  already says project/repo/global) / Row 63 accordingly.
  - Rejected `(6576)=b`: Keeping session-level override for AGY and
    modifying the dashboard settings UI read-limits (that would diverge
    AGY from the shipped Codex `(6528)` contract and the existing
    `noSession` UI limits).

- `(6580)` [technical, auto-confirmed from completeness autonomous findings]:
  Require executed, passing live evidence for the Phase 1 gate and repeat it
  for Phase 2; skipped/unavailable probes and historical probe claims do not
  satisfy either gate. Office/Home post-merge canary acceptance requires the
  existing alias lifecycle, tools/call and explicit-false recovery checks on
  each host, under direct live Owner supervision. Record pending canaries in
  the implementation Result; keep ticket completion pending until both pass.
  - Rejected: treating env-gated skips or startup alone as passing evidence,
    because neither verifies the confirmed two-phase stability contract.

- `(6582)` [technical, auto-confirmed from design autonomous findings]:
  Extend routed-child exact-alias translation to notification
  `params.update.args.ServerName` and `params.update.rawInput.ServerName`,
  preserving unrelated values. Seed live SpawnSpecs with `Session.reply_id`
  and observe the derived alias at the host boundary, separately checking
  canonical child-side names and tools/call success across required lifecycles.
  - Rejected: tool-name-only notification rewriting and child-only alias
    assertions, because structured aliases would leak and canonical child
    observations cannot prove deterministic host registration.

- `(6581)=a` [policy, Owner-confirmed 2026-12-22]: Correct `(6574)`
  global reservation: keep existing stored profile names valid across every
  backend, preserving `(6573)` T0 compatibility and untouched Claude/Pi.
  User MCP server names matching `^ws_[0-9a-f]{8}$` trigger dedicated 1:1
  process fallback exclusively at shared AGY launch for affected profiles;
  normal shared profiles retain exact deterministic aliases and dedicated
  profiles retain canonical `"ws"`. Add stored-profile launch/list and
  collision-isolation tests.
  - Evidence: current `Profile.validate` accepts `ws_deadbeef`
    (`profile.go:279-285`); ParseProfile validates stored profiles
    (`:243,444`), and ResolveProfiles aborts enumeration on an invalid
    entry (`:390-405`). Global rejection would break existing profiles.
  - Rejected: Option B, retaining global reservation and revising the T0 /
    untouched-backend commitments or introducing a new release boundary.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-wsflow/agy-config-manifest.json)

Matching manuals from `AGENTS.md` Implementation Conventions
(`AGENTS.md:191-205`), copied per paths covering this change — read each
before editing files under its paths:

- `agents-plugin-tool/`, `agents-plugin-wsflow/` →
  `ai-docs/manuals/shipped-surface-boundary.md`
- `agents-plugin-wsflow/` → `ai-docs/manuals/wsflow-mirroring.md`
  (`agy-config-manifest.json` must stay in sync with the tool-side defaults)
- `agents-plugin-tool/internal/mcp/` → `ai-docs/manuals/ws-mcp.md`
  (settings catalog / dashboard settings config / parity & digest tests)
- `agents-plugin-tool/internal/` → `ai-docs/manuals/release-compatibility.md`
  (Row 63, `(6573)=ok` T0 framing)
- `agents-plugin-tool/` → `ai-docs/manuals/performance.md` (the shared shard
  must not add a per-conversation process)
- `agents-plugin-tool/` → `ai-docs/manuals/testing.md` (unified wait
  criteria: `wstestutil.Wait*` positive waits; no new raw sleeps/timeouts —
  see Phases verification)
- `agents-plugin-wsflow/agy-config-manifest.json` →
  `ai-docs/manuals/config-settings-ui.md` (catalog, registry, manifest, and
  descriptions move together)

Not matching (no edits under their paths in this ticket):
`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`,
`ai-docs/manuals/live-ui-workflow.md` (no dashboard/whiteboard asset or
frontend edits — `page_format.go` tolerance is preserved untouched), and
`ai-docs/manuals/skill-authoring.md` (no skills/conventions edits).

Explicit invariants:

- Preserve stored profile-name admission across all backends: no global
  `ws_<8hex>` reservation. Such user MCP names select dedicated fallback
  only for otherwise-shared AGY launches per `(6581)=a`; no user-server
  renaming or profile-list invalidation is permitted.

- Non-sharded AGY (`agyShardEligible == false`, `--process-per-session`
  dedicated launch) NEVER enters `acpshard` and keeps literal `"ws"`
  unchanged (`agy_shard.go:25-41`; dedicated argv asserted at
  `agy_shard_test.go:424`).
- Explicit `false` overrides at `project`/`repo`/`global` scope MUST keep
  disabling `agy.acp_multiplexer` after the flip; `session` scope is
  excluded per `(6576)=a` for both the enabling and disabling direction.
- The deterministic derivation is exactly
  `"ws_" + hex(SHA-256("ws-acp-mcp-alias-v1:" + reply_id)[:4])` (lowercase
  hex, 8 chars, matching `^ws_[0-9a-f]{8}$`); inbound rewriting accepts
  only that exact derived alias for the routed child.
- Codex's shipped wiring is untouched: `rolloutResolver` builtin
  (`exec_cutover.go:234`), the Codex `>= 0.177.1` version gate
  (`codex_shard_version.go:22`, `codexShardMinimum = "0.177.1"`) with
  dedicated-process fallback, and Codex locale wording.
- Legacy transcript tolerance remains intact: `agy_dialect.go:303-324`
  (`agyMCPToolNameMatches`) and `page_format.go:234-257`
  (`agyMCPToolSuffix`) are not modified.
- Claude and Pi are untouched. Phase 1 must not change any default; the
  flip lands only in gated Phase 2.
- Never hardcode remote exec profile names or machine-local paths in
  tracked files; run heavy verification through the project's standard
  remote-build lane.

## Prior Decisions

- 261222-feat-v056-codex-mux-default-on (2026-12-22, Decisions): "Defer AGY to post-v0.56.0 (v0.56.1): AGY Dogfood #254 Boundary 4 alias stability plus the agy.acp_multiplexer default ON flip." — bearing: supports
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, commit): "Failed closed on non-session/ client methods other than initialize" — bearing: constrains
- 3ca5eb1a9c3b (2026-12-15, commit): "Guard both silenceTimerEnabled and headerlessStall so short headerless cutoff does not arm" — bearing: constrains
- 375036e76043 (2026-12-19, commit): "T3 0.55 -> 0.56 compatibility boundary" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 1–2 name acpshard/router.go, host.go, wsagent/agy_shard.go, agy_watchdog.go, manifest, 11 locale tables, tests and manuals; profile.go admission stays unchanged. |
| scope.surface | cross-module | Existing agy.acp_multiplexer configuration and shared-AGY profile collision fallback span wsagent, acpshard, mcp, wsconfig and wsflow. |
| scope.new_public_symbol | no | Unfinished phases extend existing symbols and configuration key; no new exported symbol specified. |
| scope.new_type_contract | no | Existing SpawnSpec.Session carries reply_id; host-only childState gains internal alias state without LaunchSpec/SpawnSpec schema changes. |
| scope.test_surface | existing | Existing acpshard/router_test.go, mux_test.go, host_test.go, live_test.go, lead_live_test.go; wsagent/profile_test.go and agy_shard_recovery_test.go; mcp parity/digest tests. |
| complexity.reuse_points | confirmed | holder.go#L121-L134 and core_shards.go#L234-L238 carry Session; router.go#L187-L277 and #L403-L456 own both routing directions; existing readBool and settings digest harness. |
| complexity.side_effect_risk | high | Phase 2 changes unset launch defaults and session-scope resolution; Phase 1 rewrites shared-host request and notification payloads. |
| risk.correctness | high | Alias must survive recycle/resume and holder handoff while router-internal ensureChild calls preserve per-child state. |
| risk.fit | moderate | Router boundary ownership is established, but permission input envelopes and strict child-alias matching must fit existing ACP mapping. |
| risk.test | high | Existing live harness is environment gated and hosted-lead test skips Windows; expanded recycle/restart/tools-call coverage is required by Phase 1. |
| risk.security_or_contract | high | Per-child alias rewriting and shared-AGY collision fallback affect isolation and permission routing while stored profile names remain valid; explicit false overrides must survive the default flip. |

## Phases

### Phase 1: AGY Boundary 4 deterministic per-conversation MCP alias (`#254`)

Implement the alias only, while the AGY default remains `false`. Phase 2
depends on this phase's `### Result` and its live verification passing,
so the `agy.acp_multiplexer=true` default never ships against the
rotating-alias bug.

- Plumb the persistent `reply_id` (verified `SpawnSpec.Session` /
  `LaunchSpec` path in Background above) into `acpshard.Host.Start` ->
  `childState` (`router.go:53-57`). Parse `reply_id` from the incoming
  `spec.Session` JSON in `Host.Start` BEFORE `normalizeHostSpec` discards
  it (`host.go:144` calls it; `host.go:1068-1075` builds the host-only copy
  without `Session`), seed the derived alias on the child state at both
  `ensureChild` sites (`host.go:180`, `host.go:236`), and store no schema
  change in `LaunchSpec`/`SpawnSpec`.
- Router-internal `ensureChild` calls (`router.go:253,291,304,327,359`)
  MUST preserve an already-derived alias on `childState` rather than
  overwriting or clearing it; only the `Host.Start` seeding path may set
  the alias for a child.
- Derive deterministic `ws_<8hex>` as
  `"ws_" + hex(sha256("ws-acp-mcp-alias-v1:" + replyID)[:4])` per
  `(6574)=ok`. Handle missing/empty/unparseable `replyID` without
  colliding across children: never forward the shared literal `"ws"` or a
  constant alias to a shared host; use a per-child-unique derivation keyed
  on `ChildID`, document its rotation on `ChildID` recycle and the
  accepted 32-bit collision margin for one slot's concurrent children,
  and pin the non-collision behaviour in tests.
- Outbound rewrite in `router.fromChildRequest` (`router.go:187-277`):
  rewrite the `params.mcpServers` entry named `"ws"` to the child's
  deterministic `ws_<8hex>` for both `session/new` (`router.go:204-215`)
  and `session/resume` (`router.go:216-234`), before the request line is
  marshaled (`router.go:246-248`). Other MCP server entries pass through
  unchanged.
- Inbound rewrite in `router.fromHostRequest` (`router.go:403-443`):
  rewrite `ServerName` in `params.toolCall.args` and
  `params.toolCall.rawInput` equal to the routed child's derived alias
  (envelopes: `agents-plugin-tool/internal/acpshard/lead_live_test.go#L115-L123`
  and `#L156-L179`; mapper: `agents-plugin-tool/internal/wsagent/acp_mapper.go#L506-L515`)
  back to `"ws"` (`session/request_permission` arrives with the derived
  name; the child session expects `"ws"`). In
  `router.fromHostNotification` (`router.go:446-456`): rewrite
  `mcp_ws_<8hex>_*` tool names back to `mcp_ws_*`, and rewrite the routed
  child's exact derived alias in `params.update.args.ServerName` and
  `params.update.rawInput.ServerName` back to `ws`, before routing the line
  to the child (today the trimmed line is cloned verbatim at `:455`). Preserve
  unrelated payloads and other server names; test each structured field and
  a nonmatching alias explicitly.
- At shared AGY launch only, inspect user `mcp_servers` names for
  `^ws_[0-9a-f]{8}$`; affected profiles must take the existing dedicated
  1:1 launch path before registration reaches a shared host (existing
  eligibility seam: `agents-plugin-tool/internal/wsagent/agy_shard.go:25-41`), preserving
  canonical `"ws"`. Normal profiles retain shared deterministic aliases.
  Retire the proposed global-pattern rejection entirely: preserve existing
  `Profile.validate` admission (`profile.go:279-285`), including the existing
  literal `"ws"` reservation; do not rename user MCP servers or change
  Claude/Pi/Codex launch behavior. This implements `(6581)=a`.
- Unit tests (`agents-plugin-tool/internal/acpshard/router_test.go`,
  `mux_test.go`, `host_test.go`,
  `agents-plugin-tool/internal/wsagent/agy_shard_test.go`,
  `agents-plugin-tool/internal/wsagent/profile_test.go` — existing
  reserved-server case at `:110`) covering: deterministic derivation from
  the same `reply_id` across two child incarnations, distinct aliases
  for distinct `reply_id`s, missing/empty-`reply_id` non-collision
  (fallback keyed on `ChildID`, never literal `"ws"`), `ensureChild`
  preservation across router-internal calls, outbound rewrite for both
  `session/new` and `session/resume`, inbound rewrite for permission
  requests and notifications, stored-profile parsing/listing/launch with
  `ws_<8hex>` user names remaining valid across backends, and shared-AGY
  collision fallback isolation. Verify affected AGY profiles use dedicated
  launch with canonical `ws`, unaffected profiles stay shared with the exact
  derived alias, and unrelated user MCP names/payloads remain intact. New/modified tests follow
  `ai-docs/manuals/testing.md` unified wait criteria
  (`wstestutil.Wait`/`WaitSignal`/`WaitContext`; no new `time.Sleep`/
  `time.After`/per-test timeout literals).
- Extend live coverage (`acpshard/live_test.go` `TestMuxLiveIsolation`
  `:372`, `acpshard/lead_live_test.go` `TestMuxLiveHostedLeads` `:399`,
  and `wsagent/agy_shard_recovery_test.go`
  `TestAgyShardRestartMCPRestorationForHeldWorker` `:367`) to assert the
  EXACT deterministic alias for the conversation's `reply_id`. Seed each
  live SpawnSpec.Session with that reply_id (currently omitted at
  `live_test.go:425-431` and `lead_live_test.go:484-490`); capture host-bound
  registration and host-side alias observations, separately asserting
  canonical child-side `ws` / `mcp_ws_*` and tools/call success — replacing
  the any-`ws_<8hex>` allowlist (`lead_live_test.go:126-140`) for these
  paths — across idle recycle+resume, daemon-restart/holder-handoff
  rejoin, AND a `tools/call` round-trip (the stale cached tool-prefix
  guard; cf. `lead_live_test.go:732-733`).
- Verification boundary (Phase 1, default still `false`):
  `cd agents-plugin-tool && go test ./internal/acpshard/...` plus
  focused `go test ./internal/wsagent/ -run 'TestProfile|TestAgyShard' -count=1`,
  and the required env-gated live probes on a supported harness
  (`WS_ACP_SHARD_LIVE_AGY`/`WS_ACP_SHARD_LIVE_SLOT` per
  `live_test.go:23-27`; `WS_ACP_SHARD_LIVE_LEADS=1` additionally for
  `lead_live_test.go`):
  `go test ./internal/acpshard/ -run 'TestMuxLiveIsolation|TestMuxLiveHostedLeads' -count=1`.
  Record executed test names, harness/version, and alias/recycle/resume/
  restart/tools-call evidence in the Result. A skipped, unavailable, or
  unsupported live probe is pending verification, never a pass: stop before
  Phase 2 until fresh passing evidence is available. Historical probes do not
  satisfy this gate.
  Run heavy jobs through the project's standard remote-build lane;
  do not name machine-local profiles in tracked files.

### Result (6359952217c8) - 2026-12-22

- The shared AGY host now registers the conversation's deterministic MCP
  alias from `reply_id`. If that identity is unavailable, a separate hash
  domain uses `ChildID` and rotates with the child. The router translates
  the routed child's alias back to canonical names in permission inputs
  and tool updates. User servers matching `^ws_[0-9a-f]{8}$` select a
  dedicated AGY process. Stored profiles remain valid across backends.
- Owner-supervised `exec_shopper-persuader-reappoint` on Home Mac
  (darwin/arm64, `agy 1.6.1`, disposable slot, commit
  `6359952217c811173b3bb144f56435c8ec836127`) ran
  `go test -race ./internal/acpshard/ -run '^TestMuxLive(Isolation|HostedLeads|AliasRecycleHandoff)$' -count=1 -v`
  with `WS_ACP_SHARD_LIVE_AGY` and `WS_ACP_SHARD_LIVE_SLOT` set and
  `WS_ACP_SHARD_LIVE_LEADS=1`. All three passed in 57.337s, zero skips,
  exit 0.
  - `TestMuxLiveHostedLeads` (15.94s) observed `ws_4e808256` and
    `ws_63e1a743` at the expected endpoints and on inbound turns.
    Each child saw eight canonical server names and eight tool names
    with no alias leaked.
  - `TestMuxLiveAliasRecycleHandoff` (37.61s) observed `ws_44e8f784`
    on `session/new` and both `session/resume` registrations. Recycling
    closed PID 43218 and resumed on PID 44735 with a rotated endpoint.
    The test-local holder kept PID 46547 through client disconnect and
    rejoin, advancing epoch 2 to 3. The session survived. Each of the
    three turns recorded `tools/call=1 endpoint_calls=1 identify=true`,
    eight canonical server names, four canonical tool names and no
    child-side alias.
  - `TestMuxLiveIsolation` (2.29s) registered distinct `ws_f12821dd` and
    `ws_d04ff27c` aliases at the expected endpoints.
- Non-live `acpshard` passed 37 tests both normally and under `-race`.
  The focused `TestProfile|TestAgyShard` run passed 22 tests.
  `go vet ./...`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`
  and the full-lead catalog check (31,972 of 32,000 bytes) passed.
- Two full `wsagent -race` runs failed in disjoint tests
  (`exec_gills-unplug-grain` and `exec_safari-pursuant-recent`, six
  skips and two expected fixture warnings each). Neither reported a
  data race. All five failures passed together with the 22 focused tests
  under `-race -parallel=4` (27 passed, zero skips or warnings).
  The first run failed `TestRouterExploreDegenerationTransportFailure`
  and `TestClaudeMCPInitToolsRecovery`. The second failed
  `TestWerkCompactionUsesCachedModelWindow/advisory`,
  `TestExpiryIncarnationAbortsOnSettledCountOrMarkChange/cascade_settled_count`
  and `TestLeadRejoinWaitsForTheFirstScan`.
- Full independent review of `eed931270d6c..6359952217c8` returned
  clean correctness, fit, test and performance verdicts. No code
  changed after live verification.
- The AGY multiplexer default remains `false`. Office PC and Home Mac
  supervised canaries are pending after the Phase 1 merge. The ticket
  stays open for Phase 2 and its separate verification gate.

### Phase 2: Flip `agy.acp_multiplexer` default to `true` + session-scope exclusion, i18n, and docs

Depends on Phase 1's `### Result`. Manifest-only flips are runtime
no-ops, so every AGY runtime default site below must move together with
its manifest/registry entry. Codex sites are NOT touched.

- AGY runtime default: `agy_watchdog.go:159` builtin `"false" -> "true"`
  and `agy_watchdog.go:178` `readBool(wsconfig.ItemAgyACPMultiplexer, false -> true)`.
  Keep the error/invalid-value behaviour of `readBool` (`:161-173`)
  otherwise unchanged.
- Session-scope exclusion (`(6576)=a`): the multiplexer lookup uses the
  empty session key (`GetBool("", ...)` precedent,
  `codex_shard.go:26`) instead of `bools.Get(c.rec.WSKey, ...)` at
  `agy_watchdog.go:162` for this item, so precedence is
  `project > repo > global > builtin`. Other `readBool` items keep their
  current reads. Tests prove: a session-scoped `agy.acp_multiplexer`
  value is ignored (both `true` and `false` at session scope do not
  override the builtin), while `project`/`repo`/`global` explicit `false`
  disables against builtin `true`, and unset resolves to `true`.
- AGY manifest & comment: flip
  `agents-plugin-wsflow/agy-config-manifest.json:46` to
  `"default": true` and update its `:47` description with
  enabled-by-default + explicit-`false` opt-out wording;
  update `agents-plugin-tool/internal/wsconfig/scope.go:308-312` comment
  to enabled-by-default with `project > repo > global > builtin`
  precedence and session overrides intentionally unsupported (mirroring
  Codex at `scope.go:314-317`; note AGY has no `RegisterDefaultScope`
  call today — do not add one unless a test proves it required).
- i18n: add enabled-by-default / explicit-`false` opt-out wording to
  `js.settings.key.agy.acp_multiplexer.description` in all 11
  `agents-plugin-tool/internal/wsi18n/tables/*.json` files (line 4593
  each), mirroring the Codex precedent (`en.json:8541`: "Read at launch;
  enabled by default. Set false to disable."). Keep each locale's
  existing bypass/stall sentences intact apart from the default wording.
- Digest: refresh
  `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`
  (AGY multiplexer entry at line 2) so
  `TestSettingsDescriptionsMatchTheLocaleReviewFixture`
  (`settings_description_digest_test.go:58`) passes against the new
  manifest + locale descriptions.
- Docs: update `ai-docs/manuals/ws-mcp.md:2927-2932` (`agy.acp_multiplexer`
  defaults to `true` in `v0.56.2+` per `(6686)=a`, requires the Phase 1 alias fix,
  precedence/exclusion aligned with Codex; custom-env/unset-ACP bypasses
  preserved) and keep the recovery explicit-disable guidance at
  `ws-mcp.md:4104-4108` (setting `agy.acp_multiplexer=false` at
  project/repo/global); update `ai-docs/manuals/release-compatibility.md`
  Row 63 (`:225`) AGY entry per `(6573)=ok`.
- Tests: flip the false-default pins —
  `config_manifest_parity_test.go:131-140`
  (`TestShippedAgyStallCutoffConfig`, pin at `:139`),
  `agy_shard_test.go:416-426` (unset-default subtest) — and add
  explicit-`false` (project/repo/global) -> disabled AND unset -> enabled
  runtime tests, plus the `(6576)=a` session-ignored tests above. Do not
  modify Codex default tests or `exec_cutover.go:234`.
- Verification (Phase 2): `cd agents-plugin-tool && go test
  ./internal/acpshard/... ./internal/wsagent/... ./internal/mcp/...
  ./internal/wsi18n/... ./internal/wsconfig/... -count=1`, including
  `TestShippedAgyStallCutoffConfig`,
  `TestSettingsDescriptionsMatchTheLocaleReviewFixture`, and the parity
  suite; re-run the Phase 1 live probes
  (`TestMuxLiveIsolation|TestMuxLiveHostedLeads`) against the flipped
  default (the same no-skip evidence rule applies), then Office/Home canary
  verification after merge. On each host, under direct live Owner supervision
  before enabling or piloting either multiplexer, verify exact per-reply_id
  alias stability across idle recycle/resume and daemon-restart/holder-handoff,
  a successful tools/call round-trip, and explicit-false opt-out/recovery at
  project/repo/global scopes. Record per-host versions, checks, and results;
  unavailable supervision or a skipped/failed check leaves canary acceptance
  pending. The implementation Result may record post-merge canaries as pending,
  but ticket completion requires both hosts to pass. All
  new/modified tests follow `ai-docs/manuals/testing.md` unified wait
  criteria; heavy runs go through the project's standard remote-build
  lane without naming machine-local profiles in tracked files.
