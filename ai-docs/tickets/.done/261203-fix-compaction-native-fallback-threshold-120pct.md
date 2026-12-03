---
title: "컴팩션 자동 네이티브 /compact 폴백 120% 임계값 분리 및 활성 ws/compact 보호"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7cc852b6deaf215b
sage-review-completeness-reviewed: 7cc852b6deaf215b
completed: 2026-12-03
---

# Separate Automatic Native `/compact` Fallback to 120% of Hard Point and Protect In-Flight `ws/compact`

## Background

During hosted long-running sessions, continuous turns can cross the default soft nudge (`60% | 180k`) and reach the hard point (`80% | 230k`, the earlier applicable threshold for the reported window; `agents-plugin-tool/internal/wsconfig/compaction.go#L70-L88`) without acting on a soft nudge, because:
1. Normal soft advisory staging only runs in `compactIdle` (`agents-plugin-tool/internal/wsagent/compaction.go:963-998`), while lead mid-turn steering begins only at or above hard (`compaction.go:1859-1878`).
2. Default thresholds are `60% | 180k` (soft) and `80% | 230k` (hard) in `agents-plugin-tool/internal/wsconfig/compaction.go:25-33,70-88`.
3. At `100%` of the resolved hard point (`230k` when the token cap wins), an automatic request is queued; ordinary ws-managed leads first receive a Stage 1 summary turn. Eligible summary-less automatic requests select native-first `/compact` at idle — including `stage1_fallback` when Stage 1 finishes without `ws/compact` (`agents-plugin-tool/internal/wsagent/runner_events.go#L581-L584`), Stage 2 forced interrupts after 3 tool boundaries (`agents-plugin-tool/internal/wsagent/compaction.go#L1390-L1395`, `agents-plugin-tool/internal/wsagent/compaction.go#L1441-L1449`), or summary-less `ws/compact` during an automatic Stage 1 turn (`agents-plugin-tool/internal/wsagent/compaction.go#L358-L375`) — subject to summary-capable-process, target, rotation, account-slot, mode, and native-capability gates (`agents-plugin-tool/internal/wsagent/compaction.go#L1059-L1085`, `agents-plugin-tool/internal/wsagent/compaction.go#L1114-L1127`, `agents-plugin-tool/internal/wsagent/compaction.go#L1344-L1396`).
4. Meanwhile, the existing `120%` escalation ceiling (`276k` when hard resolves to `230k`, `agents-plugin-tool/internal/wsagent/compaction.go#L1419-L1447`) only governs hard-turn interruption — not native `/compact` fallback.
5. Native completion clears crossing pending requests (`agents-plugin-tool/internal/wsagent/compaction.go#L2251-L2269`), but automatic hard staging already preserves pending requests and returns during active compaction (`agents-plugin-tool/internal/wsagent/compaction.go#L1344-L1357`), and nonempty structured summaries bypass native-first selection (`agents-plugin-tool/internal/wsagent/compaction.go#L1114-L1127`). Accepted `agenda_updates` are applied immediately after a queued response by the MCP handler; clearing the request does not itself discard them (`agents-plugin-tool/internal/mcp/compaction.go#L393-L404`).

## Decisions

- **`(2074)` (Owner confirmed 2026-12-03):** Separate the automatic native `/compact` fallback threshold from the `ws/compact` hard nudge threshold (`100%` / `230k`) — raising automatic native fallback to **`120%`** of the hard point (configurable, aligned with the existing `120%` escalation margin) — and suppress automatic native-first `/compact` whenever another structured `ws/compact` request (`compactPending`, `compacting`, or `compactCommand`, distinct from the automatic request currently being dispatched) is already queued or in-flight.
- **`(2075)=a` (Owner confirmed 2026-12-03):** Expose **`compaction.native_fallback_percent`** (integer percent `>= 100`, default `"120"`, stored as a string override in `Config.Overrides`) across `wsconfig`, `config_registry.go`, plugin/dashboard manifests (`config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`), Settings UI, and `en.json` / `ko.json` i18n tables per `ai-docs/manuals/config-settings-ui.md`.
  - *Rejected:* Hardcoding `120%` as a daemon-internal constant (drops `(2074)` configurability); registering in `config_registry.go` without Settings UI parity.
- **`(2076)=a` (Owner confirmed 2026-12-03):** Preserve existing idle-only soft advisory behavior (`compactIdle`, `agents-plugin-tool/internal/wsagent/compaction.go#L963-L998`); do not add mid-turn soft steering for continuous lead turns — rely on the separated `100%` hard nudge -> `120%` native fallback window.
  - *Rejected:* Adding a one-shot mid-turn soft advisory steer at `compaction.lead_advisory` (adds mid-turn steer noise and widens Phase 1 scope).
- **`(2083)` (Auto-confirmed `[announced]`):** Scope the `120%` `aboveNativeFallback()` threshold separation to ws-managed **leads** only, leaving ws-managed workers' `100%` hard native-first path (`wsManagedWorkerCompaction()` in `agents-plugin-tool/internal/wsagent/compaction.go#L1116, #L1390-L1394`) and Claude worker auto-compact backstop (`agents-plugin-tool/internal/wsagent/claude_autocompact.go#L54-L69`) unchanged, because workers skip Stage 1 `ws/compact` self-summary turns (`agents-plugin-tool/internal/wsagent/compaction.go#L1390-L1394`).
- **`(2086)=a` (Owner confirmed 2026-12-03):** Define all three gated paths in the `100%..119%` window (`>= hard`, `< compaction.native_fallback_percent`):
  1. **`stage1_fallback` (`agents-plugin-tool/internal/wsagent/runner_events.go#L582`):** Suppress queuing `stage1_fallback` while `!aboveNativeFallback()`, and ensure that once usage subsequently reaches `>= compaction.native_fallback_percent`, automatic native `/compact` fallback still triggers reliably regardless of `compactHardIssued` (`compaction.go#L1347`).
  2. **Stage 2 3-tool-boundary forced interrupt (`escalateHardOverflow` at `compaction.go#L1441-L1449` + `stageHardCompaction` at `compaction.go#L1390-L1395`):** Keep the 3-tool-boundary forced interrupt safety guard, but when `compactHardForce` triggers below `compaction.native_fallback_percent`, re-induce a Stage 1 `ws/compact` summary turn (never falling through to empty-summary `rotateExternalSession` at `compaction.go#L1128` or automatic native `/compact`); bypass Stage 1 straight to automatic native-first `/compact` (with Stage 2 rotation fallback on failure) only at `>= compaction.native_fallback_percent`.
  3. **Explicit no-arg `ws/compact` during Stage 1 (`compaction.go#L358-L375`):** Treat an explicit no-arg `ws/compact` invoked by a lead during an automatic Stage 1 turn as an explicit agent request (not gated by `aboveNativeFallback()`), preserving `261124-feat-ws-managed-compaction` (runs native `/compact` immediately as requested).
  - *Rejected:* Dropping the 3-tool-boundary forced interrupt below `120%` (weakens runaway-turn interruption guard); exempting 3-tool-boundary forced interrupts from the `120%` gate (still triggers automatic native `/compact` at `100%..119%`).
- **Compatibility Tier:** **T0 (transparent)** — daemon-internal compaction threshold logic plus additive string-encoded override `compaction.native_fallback_percent` in `Config.Overrides` (`map[string]string`); older binaries unmarshal and preserve unknown string overrides without error (`agents-plugin-tool/internal/wsconfig/config.go#L40, #L120-L128`, `agents-plugin-tool/internal/wsconfig/preserve.go#L14-L46`) and ignore them on read.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

- Maintain `ai-docs/manuals/config-settings-ui.md` parity across `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `config_proposals.go`, and i18n tables (`en.json` / `ko.json`), and regenerate package assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py --check`).
- Mid-turn soft advisory steering for continuous lead turns is explicitly out of scope (per `(2076)=a`); keep soft advisories idle-only (`compactIdle`).
- The four zero-tool-call `145%` compaction runaway gaps (`usage_update` escalation, AgY watchdog mail-steer reset, etc.) are explicitly out of scope here and tracked in a separate follow-up ticket (per `(2087)=a`).
- Preserve hard-turn interruption safety (`compaction.go:1419-1447`) and Claude worker auto-compact backstop behavior (`claude_autocompact.go:37-40,67-85`) so runaway sessions retain hard-turn enforcement; the Claude worker native backstop can fire at or below hard independently of the proposed daemon `120%` fallback (`agents-plugin-tool/internal/wsagent/claude_autocompact.go#L54-L69`).
- Keep all edited non-exempt files under 40,960 bytes (`agents-plugin-tool/internal/wsagent/compaction.go` is already 90,574 bytes, so place new threshold/fallback helper logic in a focused helper file such as `compaction_fallback.go` and keep edits in `compaction.go` to minimal hook calls).

## Prior Decisions

- 9f8c210a (2026-12-03, commit): "separate automatic native /compact fallback threshold from the 100% hard nudge (230k) to 120% of hard point" — bearing: supports
- 9a1334e2 (2026-11-30, commit): "Added native-compact-first 2-stage fallback for summary-less ws-mode compaction" — bearing: constrains
- 41eacdcf (2026-11-30, commit): "Pending authenticated slots and pinned targetSlotID/slotOverrideRev requests require process replacement" — bearing: constrains
- 261124-feat-ws-managed-compaction (2026-11-25, commit): "direct no-arg ws/compact bypasses Stage 1 steer straight to native /compact" — bearing: constrains
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-19, commit): "Harness command, lifecycle and prompt-persistence facts stay on descriptors; common code does not branch on harness names." — bearing: constrains
- 261016-feat-pi-compaction-token-thresholds (2026-10-16, Decisions): "A token threshold beyond the window is not clamped; it simply never fires and Pi's native automatic compaction takes over." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction.go (plus helper), internal/wsconfig/compaction.go, internal/mcp/config_registry.go, internal/wsdashboard/, internal/wsi18n/tables/, agents-plugin-wsflow/*config-manifest.json |
| scope.surface | cross-module | wsagent policy consumes wsconfig; config key exposed across mcp config registry, plugin manifests, Settings UI, and i18n |
| scope.new_public_symbol | yes | `compaction.native_fallback_percent` config key (and wsconfig constant) |
| scope.new_type_contract | yes | Integer percent >= 100 stored as string in Config.Overrides (default "120", T0) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_v2_test.go, compaction_queued_hardcap_test.go, internal/wsconfig/compaction_test.go, internal/wsdashboard/config_routes_test.go |
| complexity.reuse_points | confirmed | read aboveCompactHard, stageHardCompaction, compactIdle, escalateHardOverflow, native-first selection and fixture tests |
| complexity.side_effect_risk | high | changes when live harnesses compact or rotate and whether pending state survives |
| risk.correctness | high | idle staging, mid-turn enforcement and native completion share request state |
| risk.fit | moderate | preserve descriptor capability gates, account-slot rotation, Claude native backstop, and Settings UI/manifest parity |
| risk.test | high | queued/in-flight collision, threshold boundaries, native lifecycle, explicit-command, and config catalog regressions need coverage |
| risk.security_or_contract | moderate | summary and agenda preservation plus additive T0 config compatibility affect session-state contracts |

## Phases

### Phase 1: Separate Native `/compact` Fallback Threshold (120%) and Guard Queued `ws/compact`

1. **Threshold separation & config exposure (`internal/wsagent/`, `internal/wsconfig/compaction.go`, `internal/mcp/config_registry.go`, manifests, Settings UI, i18n):**
   - Keep `aboveCompactHard()` (`100%` of hard point, `230k` when the token cap wins; `agents-plugin-tool/internal/wsconfig/compaction.go#L70-L88`) as the trigger for the `ws/compact` hard nudge so the agent has a clean turn window to call `ws/compact` with `summary` and `agenda_updates`.
   - Add `compaction.native_fallback_percent` (integer `>= 100`, default `120`, T0 string override per `(2075)=a`) across `wsconfig/compaction.go`, `config_registry.go`, `config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`, dashboard Settings UI metadata/routes, and `en.json` / `ko.json`, and regenerate package assets.
   - Introduce `aboveNativeFallback()` (in a focused helper file such as `internal/wsagent/compaction_fallback.go` to respect the file-size cap on `compaction.go`, defaulting to `120%` of the resolved hard point via `compaction.native_fallback_percent`) to gate automatic native-first `/compact` (`wsinbox.Command{Name: "compact"}`) selection for ws-managed **leads** per `(2083)` and `(2086)=a`:
     - In `100%..119%` (`>= hard`, `< compaction.native_fallback_percent`): suppress `stage1_fallback` (`runner_events.go#L581-L584`) without blocking a later `>= native_fallback_percent` automatic native fallback (must fire even when `compactHardIssued` is already set at `compaction.go#L1347`); keep the 3-tool-boundary forced interrupt (`escalateHardOverflow` / `compactHardForce`), overriding the `!compactHardForce` gate in `stageHardCompaction` (`compaction.go#L1390`) when `< compaction.native_fallback_percent` so it re-induces a bounded Stage 1 `ws/compact` summary turn (bounded via a one-re-induction-per-crossing latch or explicit `compactHardBoundaries` reset so an ignoring lead cannot spin indefinitely before reaching `>= 120%`, never falling through to `emptyWorkerSummary` / empty-summary `rotateExternalSession` or automatic native `/compact`); and treat an explicit no-arg `ws/compact` called by the lead during Stage 1 (`compaction.go#L358-L375`) as an explicit agent request that runs native `/compact` immediately per `261124-feat-ws-managed-compaction`.
     - At `>= compaction.native_fallback_percent` (default `120%`): allow automatic native-first `/compact` fallback (including on `stage1_fallback` and Stage 2 `compactHardForce`, with Stage 2 `rotateExternalSession` fallback on failure), while keeping ws-managed workers' existing `100%` hard native-first path (`(2083)`).
   - Preserve existing idle-only soft advisory behavior (`compactIdle`); do not add mid-turn soft steering for continuous lead turns (`(2076)=a`).
2. **Protect queued/in-flight `ws/compact`:**
   - Pin and preserve the existing guards so a structured `ws/compact` request *other than the automatic request currently being dispatched* is never preempted or cleared by automatic native-first `/compact` (`compaction.go#L348-L350` rejects overlapping requests, `runner_events.go#L572-L573` skips `stage1_fallback` when the lead queued `ws/compact`, and `compaction.go#L1114-L1115` bypasses native-first for nonempty summaries; do not check `compactCommand` self-referentially after `compaction.go#L1059, #L1105` has already popped the automatic request).
   - Ensure explicit user-typed `/compact` still works immediately as before.
3. **Tests & verification:**
   - Add unit tests in `agents-plugin-tool/internal/wsagent/` and `internal/wsconfig/` verifying:
     1. At `100%..119%` of hard point (or `< compaction.native_fallback_percent`), hard nudge / Stage 1 fires and `stage1_fallback` is suppressed without triggering automatic native `/compact` or empty-summary process rotation, allowing structured `ws/compact` + `agenda_updates` to complete cleanly; a subsequent rise to `>= compaction.native_fallback_percent` still fires automatic native `/compact` fallback even though `compactHardIssued` was already set (`(2086)=a`).
     2. A 3-tool-boundary Stage 2 forced interrupt (`compactHardForce`) at `100%..119%` re-induces a bounded Stage 1 `ws/compact` summary turn (pinning the bounded re-induction count and verifying neither native `/compact` nor empty-summary rotation runs), whereas at `>= 120%` it goes straight to automatic native-first `/compact` fallback (`(2086)=a`).
     3. Explicit no-arg `ws/compact` invoked by a lead during an automatic Stage 1 turn still runs native `/compact` immediately per `261124-feat-ws-managed-compaction` (`(2086)=a`).
     4. When a structured `ws/compact` is already queued/pending at hard point, automatic native `/compact` does not preempt or clear it.
     5. At `>= 120%` of hard point (or `>= compaction.native_fallback_percent`) without a queued `ws/compact` (e.g., a lead ignoring nudges), automatic native `/compact` fallback triggers reliably as the safety backstop; ws-managed workers retain their existing `100%` hard native-first path (`(2083)`).
     6. `compaction.native_fallback_percent` parsing/validation (`>= 100`, default `120`), Settings UI catalog parity, and package-asset sync.
   - Run from `agents-plugin-tool/`: `go test -race ./internal/wsagent ./internal/wsconfig ./internal/mcp ./internal/wsdashboard` and `GOOS=windows go vet ./...` (`agents-plugin-tool/go.mod`).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `python3 -m unittest discover agents-plugin-wsflow/tests`.

### Result (39b7de9) - 2026-12-03

- **Landed (`ab0ea6b`, `39b7de9`):**
  - Added T0 additive config key `compaction.native_fallback_percent` (`wsconfig.ItemCompactionNativeFallbackPercent`, `DefaultCompactionNativeFallbackPercent = 120`, `ParseNativeFallbackPercent >= 100`) in `agents-plugin-tool/internal/wsconfig/compaction.go`, registered as a core harness-applicable integer compaction knob in `internal/mcp/compaction.go`, `internal/mcp/config_registry.go`, and `internal/mcp/server_config.go`, classified as portable in `internal/wsconfigservice/transfer_portability.go` + `internal/mcp/config_transfer_audit_test.go`, and exposed in `internal/wsdashboard/assets/dashboard-settings-catalog.json` with translations (`label`, `description`, `js.settings.unit.percent`) across all 11 locale tables in `internal/wsi18n/tables/*.json`.
  - Added focused `agents-plugin-tool/internal/wsagent/compaction_fallback.go` (`aboveNativeFallback()`, `nativeFallbackPoint()`, deferred fallback latch, bounded single Stage 1 forced re-induction per crossing, Stage 1 send-error deferral, and lead overflow escalation) with minimal hooks in `runner_conv.go`, `compaction.go`, and `runner_events.go`. Preserved queued/in-flight structured `ws/compact` protection (`compactPending != nil` checked before `compactHardIssued && !deferredFallback`), explicit no-arg `ws/compact` during Stage 1 (`261124-feat-ws-managed-compaction`), manual dashboard `/compact` fallback, idle-only soft advisory, ws-managed worker 100% hard native-first path (`(2083)`), Claude worker autocompact backstop, companion-body, and pooled-summary behavior.
  - Added unit tests in `internal/wsconfig/compaction_test.go`, `internal/mcp/compaction_test.go`, and `internal/wsagent/compaction_fallback_test.go` (15 focused test functions covering all 6 scenarios with event-driven synchronization and zero raw timers), and updated the stale `85k` fixture in `ws_managed_compaction_test.go` (`TestTwoStageFallbackHardThresholdAndUsageLimitSuppression/lead_misses_falls_back_to_native`) to sample `96k` (`120%` of `80k` hard).
- **Decisions:**
  - Registered `compaction.native_fallback_percent` as a core compaction key rather than in the adapter manifests (`config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`), which enforce strict `claude.`/`agy.`/`dashboard.` namespaces and reject built-in collisions (`internal/mcp/config_manifest.go`).
  - Excluded `pooledSummaryEnabled()` leads from `gatesAutoNativeFallback()` alongside `companionRoleBody` because pooled summary mode intentionally skips Stage 1 self-summary turns.
- **Verification (on `w5090` remote + local Python checks, unchanged code tree `39b7de9`):**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass (exit 0, both remote and local).
  - `go test -race ./internal/wsagent ./internal/wsconfig ./internal/mcp ./internal/wsconfigservice ./internal/wspackage`: pass (`wsagent` 390.8s, `wsconfig` 22.6s, `mcp` 456.4s, `wsconfigservice` 2.1s, `wspackage` 2.1s).
  - `go test -race -run "TestConfig|TestSettings|TestCatalog" ./internal/wsdashboard`: pass (11.9s). (Full `internal/wsdashboard` hit unrelated pre-existing `.li` CSS collision in `TestCSSClassesDoNotCollideAcrossModules` and Go's 10m package timeout under `-race`.)
  - `go test -race -v -run "TestOtherTablesHoldEveryEnglishKey|TestSettingsStringsAreCompleteWithoutFallback|TestEveryEnglishKeyIsUsed" ./internal/wsi18n`: pass (41.3s). (Full `internal/wsi18n` hit unrelated pre-existing `gear.theme.auto` missing keys in `TestEveryUsedKeyIsInTheEnglishTable`.)
  - `GOOS=windows go vet ./...`: pass (exit 0).
  - `python3 -m unittest discover agents-plugin-wsflow/tests` on `w5090`: 206 tests ran, 201 passed, 3 skipped, 2 failed due to a stale remote-only `agents-plugin-wsflow/skills/lead-discuss` directory absent from this checkout and `86acfb2`; local `python3 -m unittest agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`: 26/26 OK (0.24s).
  - `code-review-lite` (`88a2db3a-01-findings.md`): clean (`Remaining: none`, including bounded `CompactionDefaults`/`isCompactionKey` caller sweep).
