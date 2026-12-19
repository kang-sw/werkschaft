---
title: "화이트보드 사이드카 agy 90% 사전 차단 수정 및 수동 슬롯 교체·ResetAt=0·agyBilledLatch 복구"
sage-review-design: completed
sage-review-completeness: completed
related:
  261124-feat-ws-harness-quota-continuation: Preserve landed post-429 reset enrichment and same-slot continuation.
  261215-bug-remove-quota-slot-auto-failover-and-windows-preflight: Preserve ce5294c5b2 zero automatic account-slot failover.
  261216-feat-whiteboard-sidecar-agent: Preserve persistent executor ownership and replacement lifecycle.
sage-review-design-reviewed: 63449dd3facb0f83
sage-review-completeness-reviewed: 63449dd3facb0f83
completed: 2026-12-19
---

# Fix Whiteboard Sidecar agy >=90% Pre-emptive Admission Block and Recovery Locks

## Background

During owner-reported live dogfooding on a hosted `agy` lead session (slot `agy-c934f1e0`), the first `ws/whiteboard.execute` call failed in 7 ms with:

```text
whiteboard executor usage limit reached
```

even though the active `agy` `gemini` bucket was at **94% used (6% remaining)** and both the parent lead and an `explore:medium` child ran normally.

The incident timing and live usage figures above are owner-reported; no incident capture is attached. Source inspection confirms the causal gate below.

Root-cause investigation traced two interacting issues plus two companion state-machine edge cases on the same path:

1. **Post-429 reset-time backfill heuristic reused as a pre-emptive admission gate.**
   - `agyQuotaResetAtForSlotLocked` (`agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:985-1009`) was introduced in `261124-feat-ws-harness-quota-continuation` to look up a reset timestamp *after* an observed 429 failure; because cached `plan-usage-agy.json` can lag ~10 minutes, lines 1004–1006 fall back from `maxPlanReset(g.Windows, now, 100)` to `maxPlanReset(g.Windows, now, 90)`.
   - `checkBoardSidecarReplacement` (`agents-plugin-tool/internal/wsagent/board_sidecar_route.go:100-115`) later reused `r.quotaResetAt(backend, slot, model) > now` as an *admission-time* gate before even the first sidecar spawns (`runner_create.go#L354-L365`). That turned a post-429 debounce heuristic into a hard pre-emptive cutoff at 90–99% usage for whiteboard sidecars (the same lookup also affects ancestor-exhaustion checks in `agents-plugin-tool/internal/wsagent/quota_hop.go#L81-L98`), emitting a misleading `"whiteboard executor usage limit reached"` error with no threshold, observed usage percentage, or reset time.
   - `Runner.quotaResetAt` currently has five runtime call sites across four files (`rg -n 'quotaResetAt\(' agents-plugin-tool/internal/wsagent --glob '*.go' --glob '!*_test.go'`; excluding the definition):
     - Admission / exhaustion checks: `board_sidecar_route.go:100-112` and `quota_hop.go:81-98`.
     - Post-429 reset-time lookups: `quota_continuation.go:340-345` and `runner_recovery.go:62-67`.
2. **Manual same-backend slot switch blocked after exhaustion.**
   - Automatic 429 account-slot failover was intentionally removed in `ce5294c5b2` (`fix(wsagent): remove automatic quota account slot failover`).
   - However, `checkBoardSidecarReplacement` (`board_sidecar_route.go:106-114`, pinned in `board_sidecar_recovery_test.go:218-244`) rejects *any* replacement on the same backend whose slot differs from an exhausted old sidecar — even after the user **manually switches** the active account slot to another healthy logged-in `agy` slot.
3. **Indefinite `ResetAt == 0` quarantine lock.**
   - `sidecarExhausted` (`board_sidecar_route.go:100-104`) treats `BoardSidecarQuota && BoardSidecarResetAt <= 0` as permanently exhausted.
   - `agyUsageLimitAlert` (`agents-plugin-tool/internal/wsagent/agy_dialect.go#L232-L257`) leaves `ResetsAt == 0` when ACP error data lacks a recognized future reset timestamp or when the `modelFailure` quota-text branch fires, permanently stranding the sidecar until an unrelated routing change occurs.
4. **`agyBilledLatch` persists across explicit auth reverify.**
   - Once a billed outcome sets `agyBilledLatch` (`agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:391-407`, `:447-451`, `:509-514`), explicit auth reverify (`plan_usage_agy.go:542-564`) preserves the latch and only resets debounce, preventing `/usage` probes from re-running even when the user explicitly reverifies auth.

## Decisions

- **(6126) Separate pre-emptive admission exhaustion from post-429 reset-time backfill (`a`).**
  - Admission-time exhaustion checks must block only on **confirmed exhaustion** (`>=100%` cached usage or an active runtime 429 quarantine), never on the `>=90%` near-saturation heuristic.
  - Retain the `>=90%` fallback exclusively for post-429 reset-time lookup (continuation scheduling and alert reset-time enrichment after an observed usage-limit error).
  - Surface concrete cause, observed usage percentage (when known), and reset timestamp (when known) in the whiteboard executor usage-limit error instead of a bare opaque string.
  - **Rejected:** Removing pre-emptive admission checks altogether (would still waste spawns at confirmed 100% exhaustion); keeping the 90% pre-emptive cutoff with only a message change (still falsely blocks healthy 90–99% buckets).
- **(6127) Keep global active-slot selection for normal children and new whiteboard sidecars (`b`).**
  - Preserve `AccountSlots.ActiveSlotState(backend)` in `agents-plugin-tool/internal/wsagent/create_slot_admission.go:14-34` (leaving `web_research` parent-slot inheritance untouched).
  - **Rejected:** Changing normal children and new whiteboard sidecars to inherit the parent lead's `AccountSlotID`.
- **(6128) Include manual same-backend slot rotation, `ResetAt == 0` lock recovery, and `agyBilledLatch` reverify recovery in this ticket — with zero automatic slot failover (`a`).**
  - When an exhausted whiteboard sidecar is replaced after the user **manually switches** the active account slot to a different healthy logged-in slot on the same backend, allow replacement to that newly active healthy slot (still rejecting unchanged exhausted slot+model and still rejecting a target slot whose own confirmed quota is exhausted).
  - **Explicit non-goal / invariant:** Do **not** reintroduce automatic 429 account-slot failover (removed in `ce5294c5b2`); sidecar routing must never mutate `AccountSlots` active-slot state.
  - Eliminate indefinite `ResetAt == 0` quarantine lock and `agyBilledLatch` persistence across explicit auth reverify in the same change so the quota state machine cannot wedge permanently.
  - **Rejected:** Splitting manual same-backend slot rotation, `ResetAt == 0`, and `agyBilledLatch` into separate follow-up tickets.
- **(6130) Implementation boundaries and compatibility tier (`T0`, confirmed `ok`).**
  - **Admission vs post-429 split:** Share the strict confirmed-exhaustion helper (`>=100%` cached usage only) across `board_sidecar_route.go` and `quota_hop.go`; retain the `>=90%` near-saturation backfill exclusively for `quota_continuation.go` and `runner_recovery.go`.
  - **Finite `ResetAt == 0` cooldown:** When a runtime quota failure records `ResetsAt == 0`, apply a 5-minute bounded cooldown (cleared immediately on healthy probe or successful dispatch) instead of an indefinite lock.
  - **`agyBilledLatch` reverify reset:** Clear the active slot's `agyBilledLatch` on explicit auth reverify (`plan_usage_agy.go:542-564`) so user-initiated reverify triggers a fresh `/usage` probe.
  - **Compatibility tier `T0` (transparent):** Pure internal daemon/runtime quota evaluation, sidecar replacement guard, and error message detail; zero MCP tool schema, `/mcp` hello, wire protocol, tracker event, or on-disk store format changes. Old and new binaries read/write identical on-disk state.
  - **Rejected:** Adding a configurable cutoff threshold knob; keeping `BoardSidecarResetAt <= 0` permanently locked; preserving `agyBilledLatch` across explicit auth reverify.

- **(6132) [technical], auto-confirmed from fact-populator decision gap: Correlate healthy-probe evidence before clearing unknown-reset cooldown.**
  - A qualifying usage probe is a successful, generation-valid result for the same normalized account slot and model quota group, completed after the runtime quota failure, with valid non-disabled below-100% readings for the relevant quota windows. Missing, malformed, incomplete, unrelated, or older evidence does not establish health; neither `agyProbed`, attempt timestamps, generic change notifications, nor a zero reset-time lookup qualifies.
  - Carry enough in-memory evidence through the internal dashboard/runner wiring to distinguish those outcomes; retain zero disk/network I/O in admission and no harness-name branches in common code. Source: `plan_usage_agy.go:483-505,667-775,985-1017`; `plan_usage_entries.go:90-102`; `daemon_runtime.go:264-284`.
  - **Rejected:** Treating an absent reset timestamp or successful parse alone as recovery; both can represent missing coverage or a still-exhausted bucket. The exact internal callback/type shape remains an implementation detail.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **No automatic account-slot failover:** Preserve `ce5294c5b2` — never automatically switch active account slots on 429 or quota exhaustion. Slot changes remain strictly user-initiated; sidecar routing only reads the currently active slot.
- **Global active slot preserved:** Do not change `create_slot_admission.go:14-34` to inherit parent `AccountSlotID` (`(6127)=b`).
- **Preserve post-429 continuation behavior:** `quota_continuation.go:340-345` and `runner_recovery.go:62-67` must keep the `>=90%` stale-cache reset-time backfill for post-failure reset enrichment.
- **No harness-name branches in common code:** Preserve `TestCommonCodeHasNoHarnessNameBranch` (keep `agy`-specific plan-usage logic inside `plan_usage_agy.go` / `agy_dialect.go`).
- **Applicable manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (error messages emitted to agents must stay downstream-neutral and free of repo-local details)
  - `ai-docs/manuals/release-compatibility.md` (confirm `T0` verdict with source-line citations)
  - `ai-docs/manuals/performance.md` (no extra disk/file I/O on hot admission path)
  - `ai-docs/manuals/testing.md` (unified wait criteria — no raw `time.Sleep`/`time.After`/unbaselined timers; use fake clocks or `wstestutil` helpers)

## Prior Decisions

- c8b84e3768 (2026-12-17, commit): "Reserve fresh identities for unrecoverable children or a distinct usable quota target." — bearing: constrains
- 261216-feat-whiteboard-sidecar-agent (2026-12-17, commit): "Compatibility tier: Conditional T0 preserved (whiteboard_sidecar default off; reuses existing status/message fields and child turn stamp)." — bearing: constrains
- 261215-bug-remove-quota-slot-auto-failover-and-windows-preflight (2026-12-15, commit): "T0: no persisted schema or protocol changes. Do not replace removed failover with another automatic switch." — bearing: constrains
- dcb83b4950 (2026-11-28, commit): "clear agyAuthHold/agyStatus without a daemon restart while preserving agyBilledLatch" — bearing: superseded in part by confirmed (6128)/(6130): explicit reverify now clears the active slot billed latch; other auth/probe serialization behavior remains constrained.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent routing/recovery, wsdashboard plan usage, and cmd/ws-mcp/dashboard_runner.go. |
| scope.surface | cross-module | wsagent.Options.QuotaResetAtForSlot wired by cmd/ws-mcp/dashboard_runner.go#L218-L219 to dashboard quota lookup. |
| scope.new_public_symbol | unknown | Phase 1 permits daemon/options wiring changes without specifying an exported helper name. |
| scope.new_type_contract | unknown | Diagnostic usage/cause/reset data is required; its internal callback signature is unspecified. |
| scope.test_surface | existing | internal/wsagent/board_sidecar_recovery_test.go, quota_hop_test.go; internal/wsdashboard/plan_usage_quota_reset_test.go and plan_usage_agy_test.go, all beneath agents-plugin-tool/. |
| complexity.reuse_points | confirmed | plan_usage_agy.go#L985-L1009 maxPlanReset; quota_continuation.go#L221-L230 optional slot-aware callback; existing Options.Now clock. |
| complexity.side_effect_risk | moderate | Admission, ancestor quota propagation, persisted sidecar quarantine, and explicit reverify share state. |
| risk.correctness | high | Strict admission and post-failure backfill must diverge while cooldown and manual rotation retain exhaustion guards. |
| risk.fit | moderate | Cross-module wiring must preserve common harness boundaries and owner-confirmed zero automatic slot failover. |
| risk.test | moderate | Existing tests need deterministic cooldown, manual-slot, and stale-cache integration coverage. |
| risk.security_or_contract | moderate | Account selection and auth reverify change runtime behavior under confirmed T0 with no schema/store-format changes. |

## Phases

### Phase 1: Separate confirmed exhaustion from post-429 backfill and fix sidecar quota recovery locks

#### Goals
1. **Separate confirmed exhaustion (`>=100%`) from post-429 reset-time backfill (`>=90%`):**
   - In `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go` (and `agents-plugin-tool/internal/wsdashboard/plan_usage_entries.go`, `agents-plugin-tool/internal/wsdashboard/daemon_runtime.go`, `agents-plugin-tool/cmd/ws-mcp/dashboard_runner.go`, `agents-plugin-tool/internal/wsagent/quota_continuation.go` wiring as needed), distinguish strict confirmed-exhaustion lookup (`maxPlanReset(g.Windows, now, 100)` only) from post-429 reset-time backfill (`100` then `90` fallback).
   - Route admission/exhaustion gates (`agents-plugin-tool/internal/wsagent/board_sidecar_route.go:100-115` and `agents-plugin-tool/internal/wsagent/quota_hop.go:81-98`) to confirmed exhaustion only so 90–99% `agy` usage never triggers a false admission block or false ancestor-exhaustion signal.
   - Keep post-429 reset-time callers (`quota_continuation.go:340-345`, `runner_recovery.go:62-67`) on the `>=90%` backfill path.
   - Enrich the whiteboard executor usage-limit rejection error with clear diagnostic context (whether from runtime 429 quarantine vs cached 100% usage, observed usage % when available, and reset timestamp when known).
2. **Allow manual same-backend slot rotation after sidecar exhaustion:**
   - Update `checkBoardSidecarReplacement` (`agents-plugin-tool/internal/wsagent/board_sidecar_route.go:106-114`) so that when `old` is exhausted and the candidate uses a *different* logged-in slot on the same backend (chosen because the user manually switched the active slot), replacement is allowed provided the candidate slot itself is not confirmed-exhausted.
   - Keep rejecting unchanged `(backend, slot, provider, model)` while exhausted, and keep rejecting any candidate whose own slot+model is confirmed-exhausted.
   - Update `agents-plugin-tool/internal/wsagent/board_sidecar_recovery_test.go:218-244` to reflect the revised contract (manual different-slot replacement allowed when healthy, rejected when the new slot is also exhausted, unchanged exhausted slot+model still rejected).
3. **Eliminate indefinite `ResetAt == 0` quarantine lock:**
   - Ensure `sidecarExhausted` / `board_sidecar_recovery.go` does not permanently lock a sidecar when an in-band quota failure (`agy_dialect.go#L232-L257`) provides `ResetsAt == 0`.
   - Apply a bounded 5-minute cooldown (cleared immediately on healthy probe under (6132) or successful dispatch), and backfill reset time from the post-429 helper when available. Implement the missing internal probe-to-runner evidence path; existing reset-only callbacks cannot establish health.
4. **Clear `agyBilledLatch` on explicit auth reverify:**
   - Update `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:542-564` so explicit auth reverify clears the active slot's `agyBilledLatch` in addition to resetting debounce, allowing a fresh `/usage` probe to observe updated plan state.

#### Deferred Scope
- None (single atomic Phase 1).

#### Verification
- Unit tests in `agents-plugin-tool/internal/wsdashboard/` (`plan_usage_quota_reset_test.go` and agy plan-usage tests):
  - `agy` bucket at 94% (90–99%) returns **no** confirmed-exhaustion reset for admission checks, while post-429 reset lookup still returns the bucket's reset timestamp.
  - `agy` bucket at 100% blocks confirmed-exhaustion admission and surfaces usage/reset details.
  - Explicit auth reverify clears `agyBilledLatch` so subsequent `refreshAgy` / `probeAgy` runs.
- Unit tests in `agents-plugin-tool/internal/wsagent/` (`board_sidecar_recovery_test.go`, `quota_hop` tests, `agy_dialect` tests):
  - First whiteboard sidecar spawn succeeds when `agy` usage is 94%, and fails with descriptive cause/usage/reset error when 100% exhausted or quarantined.
  - Exhausted sidecar allows replacement when the user manually activates a different healthy slot on the same backend, rejects replacement when that target slot is also exhausted, and never mutates `AccountSlots`.
  - Runtime quota failure with `ResetsAt == 0` applies finite cooldown rather than permanent lock (tested with fake clock, zero `time.Sleep`); verify immediate clear on a qualifying fresh same-slot/model healthy probe or successful dispatch. Older, other-slot/group, partial/malformed, failed, and exhausted probe results, or a zero reset lookup alone, must not clear it.
  - `quota_hop` does not treat 94% cached usage as exhausted.
- Existing guards pass: `TestCommonCodeHasNoHarnessNameBranch`, `TestTestwaitRatchet`, and focused `go test -race` across `./internal/wsagent/...` and `./internal/wsdashboard/...`.

### Result (fe14666395) - 2026-12-19

- Landed the strict in-memory `QuotaAdmissionForSlot` snapshot and producer-owned, generation-valid same-slot/model-group probe evidence. Cached 94% usage permits admission while the independent post-429 lookup retains its >=90% reset backfill; confirmed 100%/disabled windows reject with cause, observed percentage, and known reset details.
- Exhausted sidecars can be replaced after manual global active-slot rotation to a healthy account on the same backend. Candidate quota and existing authenticated creation checks remain; routing never switches accounts. Normal children retain global `ActiveSlotState` selection.
- Unknown-reset sidecar quarantine expires five minutes after the committed settlement anchor, or clears on a qualifying newer healthy probe or successful dispatch/settlement. The existing `LastActiveAt` string carries the precise anchor; known reset enforcement and quota-hop runtime unknown-reset semantics remain unchanged.
- Explicit reverify synchronizes the active slot and clears only its billed latch, allowing a fresh serialized usage probe. Other slots' latches remain intact.
- Pre-review repairs reject empty/malformed-window duplicate groups as health evidence while preserving permissive display parsing, and migrate the renamed auth-flow test to shared waits while deleting its four obsolete baseline exceptions.

Verification (all listed final checks passed; 0 warnings):

- `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 15m ./internal/wsagent/... ./internal/wsdashboard/... -run 'TestBoardSidecar|TestQuota|TestCommonCodeHasNoHarnessNameBranch|TestPlanUsage.*(Quota|Admission)|Test.*Agy.*(Reverify|Auth|Probe|Billed)|TestPhase3AgyAuthFlow'`: PASS (wsagent 20.931s, wsdashboard 15.540s).
- `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 15m ./internal/mcp -run '^(TestWhiteboardExecuteQuotaStrictAdmission94Versus100|TestWhiteboardExecuteQuotaUnknownResetFreshProbeClears|TestWhiteboardExecuteQuotaUnknownResetFiniteCooldownExpires|TestWhiteboardExecuteQuotaManualSlotRotation|TestWhiteboardExecuteRecoveryQuota)$'`: PASS (7.676s). Each integration test also passed independently without race instrumentation.
- `go test ./cmd/ws-mcp -run '^TestDaemonSessionRecords' -count=1`: PASS; changed package tests compile.
- The renamed `TestPhase3AgyAuthFlowClearsHoldWithoutDaemonRestartAndClearsActiveBilledLatch` passed independently and under `-race` after its wait migration (2.400s / 3.872s).
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`: PASS after migrating the renamed test's four legacy wait sites and removing only their stale baseline rows. The original integrated ratchet failure was diagnosed and repaired in `fe14666395`.
- Changed-package `go vet`, formatting, and `git diff --check`: PASS. Verification evidence is reused only for unchanged covered production/test inputs; the wait migration received its own focused race/guard checks.

Review and compatibility:

- Completed lead-selected **full** review with four independent `:large` read-only correctness, fit, test, and performance reviewers over `a4d61cbd37009b21d72877e09d6d2a865e853e67..fe146663950b1ecbd561616cdaeb58368773973c`, including all implementation, integration, parser-repair, and wait-migration commits. All four recorded clean same-daemon receipts; no Critical or Important findings and no escalation signals.
- T0 remains transparent: `internal/wslive/quota_admission.go:3` is explicitly memory-only; `internal/wsagent/record.go:110` and `:287` retain existing quota/reset/activity fields; `internal/wsdashboard/plan_usage_agy.go:205` and `:371` retain schema-1 cache load/save. No MCP schema, hello, tracker, wire, or on-disk format changes. Old and new binaries read/write the same records; fractional RFC3339 timestamps remain accepted by existing readers.
- Admission still performs only in-memory reads (`plan_usage_entries.go:139`); evidence is bounded to known groups in the current slot generation. Source review confirmed the production late-bound callback chain.

Remaining nonblocking limitations:

- Minor correctness: `plan_usage_agy.go:786` skips a recognized duplicate group if its `buckets` field has the wrong JSON type before counting it; a clean companion group can retain health evidence and permit an avoidable early retry. No demonstrated data loss or permanent recovery failure; recorded without expanding the review cycle for malformed duplicate input.
- Minor test: `plan_usage_admission_test.go:296` checks malformed-result invalidation after an exhausted probe has already cleared health; it does not independently detect stale-evidence retention on the non-OK branch. Production invalidation was inspected.
- The MCP fake backend cannot implement the runner's private strict-auth interface, so its wired auth preflight hook is not exercised; existing in-package strict create/auth tests and the unchanged shared creation admission were inspected. Nonempty production callback wiring is source-verified rather than executed by a composition test.

Omitted: unfiltered full-package/backend/browser/repository suites beyond the affected contracts; no deployment, live multiplexer activation, or merge performed.

Dogfood surprise: a fit reviewer could not cache the entire operational manual with `ws.local.set` (`state JSON exceeds byte limit`); paged reads/topic searches worked. Reported immediately to the lead; no repository workaround or scope change.
