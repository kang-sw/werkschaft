---
title: 워크(ProcessDurable) ↔ 외부 하네스 양방향 세션 전환 지원
related:
  261128-feat-ws-cross-harness-session-switch: baseline external-only cross-harness switch implementation and parity contract
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cf444d08b5eeeec0
sage-review-completeness-reviewed: cf444d08b5eeeec0
completed: 2026-12-10
---

# Bidirectional Cross-Harness Switching for Werk (`ProcessDurable`)

## Background

`conv.switchHarness` (`agents-plugin-tool/internal/wsagent/harness_switch.go`) currently rejects `ProcessDurable` sources, targets, and resolved profiles, and `wsagent/support.go` omits `harness_switch` for `werk` because its false value uses `omitempty` (`agents-plugin-tool/internal/wsagent/support.go#L359-L359`, `agents-plugin-tool/internal/wsagent/support.go#L383-L383`, `agents-plugin-tool/internal/wsagent/support.go#L687-L687`). As a result, users cannot switch a running or idle `werk` lead session to an external harness (`claude`, `codex`, `agy`, `pirpc`), nor switch an external lead session into `werk`, and the dashboard harness/model switcher modal and quota-escape controls omit `werk`.

This exclusion is not caused by `werk` running in-process inside the daemon: cross-harness switching operates via common ring checkpoint rotation (`rotateExternalSession`) rather than native transcript migration, and `werk`'s loop supports clean `Close()`. Instead, the baseline ticket (`261128-feat-ws-cross-harness-session-switch`) intentionally left cross-table persistence transition unimplemented because `durable_agent_records` takes startup precedence over common agent records after validation and filtering to enabled durable backends (`agents-plugin-tool/internal/wsagent/runner_durable.go#L53-L64`) (`agents-plugin-tool/internal/wsagent/runner_startup.go:148-179`).

Both `durable_agent_records` and the common agent-record tables live in the same SQLite database (`metadata.sqlite` owned by `wsmeta.Store`), and `0.55.5` already reads and executes `werk` durable records. This ticket implements an atomic SQLite ownership transfer, durable lifecycle/rotation handling, and capability advertisement so `werk` participates symmetrically in cross-harness switching while keeping `ProcessDurable` intact and remaining patch-compatible (`T0`).

## Decisions

- **Keep `ProcessDurable` for `werk` (`(3258)=a`, `(3269)=a`):** Retain `werk`'s in-process durable lifecycle, turn journal, recovery, and holderless execution model; implement the cross-table switch transition rather than changing `werk`'s `ProcessKind` or lifting UI/admission guards alone.
  - *Rejected:* Changing `werk` to `ProcessExternal` (breaks in-process turn recovery, credential ownership, holderless policy, and durable fencing) or merely removing admission/UI guards (causes stale `durable_agent_records` rows to override common external rows on daemon restart).
- **Compatibility tier: `T0` (transparent, patch-compatible) (`(3270)=ok`, `(3271)=ok`):** Use existing `metadata.sqlite` tables and existing record shapes so `0.55.5` continues to read, execute, and persist switched sessions normally without a schema bump or `T3` minor boundary:
  - `Werk -> external`: commit the common external snapshot (clearing obsolete deltas) and `DELETE` the `durable_agent_records` row in one SQLite transaction. On restart, `0.55.5` finds no durable row (`runner_startup.go:160-179`), loads and updates the common external row normally (`runner_durable.go:67-72`, `runner_meta.go:92-126`), and the new binary reads it back through the same path.
  - `External -> Werk`: commit a valid `durable_agent_records` row for `werk` and write the handed-off common projection in one SQLite transaction. On restart, `0.55.5` selects the durable row over the common projection (`runner_startup.go:148-179,308-311`), runs and updates `werk` normally (`runner_durable.go:77-87`), and the new binary reads it back through the same path.
  - *Rejected:* Keeping a tombstoned or `HandedOffAt`-marked `durable_agent_records` row after `Werk -> external` (`0.55.5` startup prioritizes a validated matching `durable_agent_records` row for an enabled durable backend over the common row (`agents-plugin-tool/internal/wsagent/runner_durable.go#L53-L64`) at `runner_startup.go:157-165`, restoring stale `werk` or closed state); bumping the SQLite schema version (`ErrNewerSchema` `T3` boundary is unnecessary).
- **Single-transaction SQLite authority transfer and post-commit cache sync (`(3271)=ok`):** Add an atomic transfer operation on `wsmeta.Store` (inside one `Store.write` transaction) enforcing the single-runnable-authority invariant per `reply_id`, updating the runner's `recordBase` delta cache only after the transaction commits (`runner_meta.go:100-126`).
  - *Rejected:* Sequential `PutRecord` + `DeleteDurableAgentRecord` calls (non-atomic; crash between calls violates single-authority) or reusing runner pruning helper `deleteDurableRecord`, which only logs `DeleteDurableAgentRecord` failures (`runner_durable.go:147-154`).
- **Daemon-bound (`meta != nil`) scope (`(3271)=ok`):** Require a bound `wsmeta.Store` for switches involving `ProcessDurable`. When `meta == nil` (legacy standalone JSON-only mode with no transactional cross-table store), reject durable switches explicitly with an unsupported error to prevent non-transactional split-brain.
- **Parity with existing `261128` cross-harness switch policy (`(3270)=ok`):** Preserve all existing switch semantics verbatim:
  - Lead-only (children remain excluded).
  - Busy guards retained (active turns, active compaction, firing quota cancellation, in-flight quota continuation, and non-nil `DurableTurn` block switching).
  - Companion capability checks retained.
  - Successful manual switch cancels any scheduled/exhausted quota continuation and clears failure/exhaustion/failover state (`harness_switch.go:571`).
  - Failed switch rollback leaves the retired source processless for lazy recovery rather than eagerly restarting the old process (`compaction.go:1708-1715`, `harness_switch.go:459-540`).
- **Staged durable `SessionID`, generation isolation, and MCP revocation (`(3272)=ok`):**
  - On `external -> Werk` (and round-trip `Werk -> external -> Werk`), stage a fresh native `SessionID` in memory without premature `commitDurableRecordIf` disk persistence, wire target-generation durable startup inputs (`startLoop`, compaction callbacks, exec recovery), and **retain** that newly minted `SessionID` at switch commit instead of zeroing it (`harness_switch.go:557-558`). Because Werk native journals are keyed by `SessionID` inside the conversation directory (`internal/werk/store.go:123`), a fresh `SessionID` ensures every switch into `werk` starts a clean native context without replaying an earlier `werk` journal.
  - Preserve `WSKey`, `ReplyID`, logical conversation directory, ring/checkpoint handoff, and `OpenGen` (which counts explicit closes to fence pre-close exec completions, `wsagent/record.go:275`), while resetting obsolete `DurableClosedTurnID` and context-bound durable turn/steer/claim/report fields across the transition.
  - Explicitly revoke the retired process's MCP credential via `revokeToken` (`wsagent/children.go:156`, `wsagent/mcp_session.go:447`) during retirement (not merely `clearProcessMCP`/`forgetMCP` bookkeeping) so failed replacement startup cannot leave an old credential live, while preserving `WSKey` and `ReplyID`.
- **Full Quit durable admission fence (review-raised, auto-confirmed):** A switch with `werk` as source or target holds `r.admitDurableTransition()` (`durable_close.go`) across the whole retire -> start -> transfer window, like every other durable start or transition (`startProcess`, create, reopen, turn admission, durable compaction). `errDurableStopping` becomes a clean switch refusal before the source is retired.
  - *Rejected:* Calling `c.startLead` from `finishExternalSessionRotation` unfenced, as the external-only path does today — it could start a `werk` loop and commit a `durable_agent_records` row after `FenceDurableStarts` has drained.
- **UI exposure via capability flag only (`(3272)=ok`):** Expose `werk` switching in both `wsagent/support.go` capability paths (`support.go:383,687`) once backend transfer is complete, conditioned on a bound metadata store (`r.meta != nil`) for durable harnesses so the advertised flag matches the `meta == nil` refusal. Existing dashboard UI (`dashboard-harness-switch.js`, `dashboard-harness-popover.js`, `dashboard-leads.js`) already reads `harness_switch`; add no `werk`-specific frontend branches.
- **Single phase (`(3272)=ok`):** Deliver the `wsmeta` atomic transfer, `wsagent` bidirectional switch/rotation/rollback/revocation/support changes, and Go + frontend regression tests in one cohesive `Phase 1`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Read the manuals above before editing their declared paths; `dashboard-style.md` and `live-ui-workflow.md` apply only if dashboard JS/assets are touched beyond existing test fixtures.
- **Single-authority invariant across crashes:** At every crash boundary (before commit, after commit before in-memory publication, after publication before registration, or on `startLead`/audit failure rollback), `metadata.sqlite` must never leave conflicting runnable rows for the same `reply_id`.
- **Hot-path file I/O discipline:** Stay on SQLite (`wsmeta.Store`) in daemon mode; do not introduce redundant whole-file JSON rewrites on switch or startup.
- **Processless / idle-dead leads:** Direct `conv.switchHarness` (`rotate: true`) must work cleanly when `c.proc == nil` (e.g., idle lead after daemon restart or exited process) in both directions (`Werk -> external` and `external -> Werk`), retiring any recorded holder if present and persisting the checkpoint handoff cleanly.
- **Remote verification (`w5090`):** Run Go build/vet/race tests on `w5090` via `ws/exec.locked` per repo verification policy (avoid local `go test`).

## Prior Art

- `261128-feat-ws-cross-harness-session-switch` — baseline external-only cross-harness switch implementation (`harness_switch.go`, `compaction.go:rotateExternalSession`, HTTP/companion seams, dashboard switcher UI, and `harness_switch_test.go`).
- `wsmeta/store.go` (`Store.write`), `wsmeta/records.go` (`PutRecord`), and `wsmeta/durable_records.go` (`PutDurableAgentRecord`, `DeleteDurableAgentRecord`) — existing transactional SQLite primitives in `metadata.sqlite`.
- `wsagent/runner_durable_test.go` — existing startup precedence and durable persistence recovery fixtures.

## Prior Decisions

- cd86d7c97 (2026-12-09, commit): "Settings clear provenance only when submitted model/effort actually changes; harness switch clears both provisional and committed records and restores it during rollback." — bearing: constrains
- 26a359172 (2026-12-06, commit): "Owner settled (2565)=a and (2566)=a (T0): unify built-in lead default permission modes and New Session UI defaults while keeping workers, Companion, Rig Studio, and restored records unchanged." — bearing: constrains
- cb7e45add (2026-12-06, commit): "Unsafe held companion reattachment fails closed, matching the existing Studio posture, because corrected launch flags cannot constrain an already-running holder." — bearing: constrains
- dec0bb152 (2026-12-06, commit): "T0 bug fix: existing Record fields and storage formats remain unchanged; preserve backend-specific Studio permission mode at switch commit while ordinary leads retain empty-mode reset behavior." — bearing: constrains
- ba80a7be7 (2026-11-30, commit): "Unified post-publication fan-out adoption: applyQueuedAccountSlot now uses applyAdoptedAccountSlotToRecord" — bearing: constrains
- 0cc0445dd (2026-11-29, commit): "Changed harnessSwitchCurrentSupported to require h.harness_switch === true when choices are loaded rather than checking !== false, matching harnessSwitchChoices." — bearing: constrains
- 261128-feat-ws-cross-harness-session-switch (2026-11-28, Decisions): "Moving across durable/external process kinds requires a single-transaction cross-table move" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmeta/, agents-plugin-tool/internal/wsagent/harness_switch.go, agents-plugin-tool/internal/wsagent/support.go, agents-plugin-tool/internal/wsdashboard/frontend-harness-switch.test.js |
| scope.surface | cross-module | wsmeta.Store transaction operation consumed by wsagent; existing HTTP/companion and dashboard capability surfaces |
| scope.new_public_symbol | yes | Phase 1 requires a new ownership-transfer method on wsmeta.Store callable from wsagent; name not yet specified |
| scope.new_type_contract | yes | New cross-table transfer method contract; exact signature remains an implementation choice |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/harness_switch_test.go, agents-plugin-tool/internal/wsagent/runner_durable_test.go, agents-plugin-tool/internal/wsdashboard/frontend-harness-switch.test.js; existing wsmeta tests |
| complexity.reuse_points | confirmed | Read Store.write, PutRecord, PutDurableAgentRecord, persistSQLiteRecord, durableHistoryProjection, beginHarnessSwitch, commitHarnessSwitch, rotateExternalSession and dashboard capability consumers |
| complexity.side_effect_risk | high | Retires processes and MCP credentials while transferring persistent runnable authority across SQLite tables |
| risk.correctness | high | Crash boundaries and failed target startup must preserve exactly one runnable authority and isolate native journals |
| risk.fit | moderate | Extends existing backend-neutral switch and rotation path into durable startup without changing ProcessKind |
| risk.test | high | Existing tests reject Werk; requires bidirectional restart, rollback, credential revocation and older-reader fixtures |
| risk.security_or_contract | high | MCP credential revocation, permission parity and T0 persistence behavior must survive failure and downgrade |

## Phases

### Phase 1: Atomic SQLite Authority Transfer, Bidirectional `Werk` Switch Runtime, and Capability Exposure

Implement full bidirectional cross-harness switching between `werk` (`ProcessDurable`) and external harnesses (`claude`, `codex`, `agy`, `pirpc`) with `T0` compatibility against `0.55.5`.

#### Goals & Scope

1. **Atomic cross-table transfer in `wsmeta` and `wsagent`:**
   - Add a transactional ownership-transfer method on `wsmeta.Store` executed inside one `Store.write` transaction:
     - `durable -> external`: upsert the common external record snapshot (clearing stale deltas while respecting holder-cursor lifecycle) and delete the `durable_agent_records` row for `reply_id`.
     - `external -> durable`: upsert the valid `durable_agent_records` snapshot for `reply_id` and write the handed-off common projection row (preserving older-reader fencing semantics).
   - Integrate the transfer into the switch commit path (`runner_durable.go`, `runner_meta.go`, `harness_switch.go`), refreshing `recordBase` strictly after SQLite commit succeeds and failing closed when `meta == nil`.
   - Ensure rollback on `startLead`, audit checkpoint, or transfer failure leaves storage authority consistent with the restored source backend and clears any staged durable/external fields cleanly.
2. **Bidirectional switch admission, retirement, staging, and launch (`wsagent`):**
   - Replace the blanket `ProcessDurable` refusals in `harness_switch.go` with admission for daemon-bound `werk` sources and targets while keeping all parity guards (lead-only, ownership, busy/`DurableTurn`, provider/model/effort preflight, permission compatibility, companion capability checks).
   - Hold `admitDurableTransition` for the whole retire -> start -> transfer window whenever source or target is `ProcessDurable`; map `errDurableStopping` to a switch refusal before the source is retired.
     - The admission read lock is not re-entrant (a pending `FenceDurableStarts` writer would deadlock a nested read lock), so nothing inside the window may take it again: no `startProcess`/`restartProcess`, `admitDurableTurn`, or durable compaction dispatch. Launch through `startLead` directly, as rotation already does, and deliver the `PendingCompaction` checkpoint through the durable resume path only after the switch returns and the lock is released.
   - Explicitly call `revokeToken` during retirement so the retired process's MCP credential is invalidated immediately even if target startup fails before attachment, while preserving `WSKey` and `ReplyID`.
   - In `beginHarnessSwitch` / `rotateExternalSession` / switch commit:
     - Handle external holder retirement on `external -> Werk` and holderless `werk.Close()` on `Werk -> external` without leaking holder IDs/PIDs/MCP state.
     - Stage a fresh native `SessionID` in memory for `external -> Werk` (without premature durable persistence), pass clean target-generation durable startup inputs to `startLead`, and retain that `SessionID` at commit so fresh and round-trip (`Werk -> external -> Werk`) launches open a clean native journal without replaying old Werk turns.
     - Preserve `OpenGen`, logical conversation directory, ring/checkpoint handoff, and `WSKey`/`ReplyID`; reset `DurableClosedTurnID` and context-bound durable turn/steer/claim/report fields across the transition.
     - Support idle/processless (`c.proc == nil`) leads in both directions.
   - `rotateExternalSession` has never run with `werk` on either side (durable leads compact through `leadSummaryCompactor` / `compactDurableContinue`). Therefore:
     - Deliver the `PendingCompaction` checkpoint to the new `werk` loop through the durable resume/turn-admission path, not the standalone `proc.Send`.
     - Mint the fresh `SessionID` before launch and pass it as `fresh.SessionID` to `startLead`; an empty value lets `werk.NewAgent` mint its own ID (`internal/werk/agent.go`), reported only in the init event, too late for the commit.
     - Skip the `auditCheckpointCommitter` call when the `werk` loop does not implement it.
   - On `Werk -> external`, confirm no inbox claim can remain staged at the idle switch point (the `DurableTurn` busy guard should make it unreachable); if one can, discard or release it inside the switch (as reopen does with `wsinbox.DiscardClaims`) so mail is not hidden from the external delivery path.
3. **Capability advertisement:**
   - Enable `harness_switch` for `werk` in both `wsagent/support.go` capability builders once backend transfer is wired, only when the runner has a bound metadata store (`r.meta != nil`).
   - Verify HTTP (`wsagent/http.go`) and companion (`wsagent/runner_companion.go`) switch seams and dashboard UI (`dashboard-harness-switch.js`, `dashboard-harness-popover.js`, `dashboard-leads.js`) work without `werk`-specific frontend exceptions.

#### Verification

- **Unit & persistence/T0 compatibility tests (`internal/wsmeta`, `internal/wsagent`):**
  - Atomic transfer unit tests covering both directions, rollback on injected failure, stale-delta removal, and `recordBase` post-commit update.
  - Replace `werk` refusal expectations in `harness_switch_test.go` with bidirectional success, default/override model/provider/effort, permission, busy (`DurableTurn`, in-flight continuation), and `meta == nil` rejection coverage.
  - Rollback tests covering `startLead` failure, audit checkpoint failure, and transfer-commit failure in both directions (proving source authority remains intact, no stale row survives, and retired MCP token is revoked).
  - Restart & `T0` compatibility fixtures (`runner_durable_test.go` / `harness_switch_test.go`):
    - `Werk -> external` -> daemon restart: loads external backend, no stale durable row reappears; simulated `0.55.5` external update followed by new-binary reopen preserves state.
    - `External -> Werk` -> daemon restart: loads `werk` durable record, ignores common projection; simulated `0.55.5` durable update followed by new-binary reopen preserves state.
    - Round-trip `Werk -> external -> Werk`: second `werk` launch uses a fresh native `SessionID`, does not replay the first `werk` journal, preserves `OpenGen` and `WSKey`/`ReplyID`, and delivers the ring checkpoint handoff.
    - Processless (`c.proc == nil`) leads in both directions.
  - Full Quit fence: a switch into or out of `werk` attempted after `FenceDurableStarts` is refused with the source untouched, and no `durable_agent_records` row is committed after the fence drains; a switch racing a concurrent `FenceDurableStarts` completes or refuses without deadlock.
  - Capability: `harness_switch` is advertised for `werk` with a bound metadata store and omitted when `meta == nil`.
- **Frontend unit tests (`internal/wsdashboard`):**
  - Extend `frontend-harness-switch.test.js` for a switch-enabled `werk`-like harness (picker eligibility, target list, quota escape) while retaining fail-closed tests for unsupported/unknown harnesses.
- **Build & race gate (on `w5090`):**
  - `go vet` (Linux + `GOOS=windows`) on `./internal/wsmeta/...`, `./internal/wsagent/...`, `./internal/wsdashboard/...`.
  - `go test -race` on `./internal/wsmeta/...` and targeted/full `./internal/wsagent/...` switch/durable/startup/compaction suites, plus `frontend-harness-switch.test.js`.

### Result (7f67f81201) - 2026-12-10

Commits: `bac9b03526..7f67f81201` on `impl/develop/elk-viral-thank`.

**What landed:**
- `wsmeta.Store.TransferAgentRecord` (`AgentRecordTransfer{ReplyID, Common, Durable}`). It runs as one `durable`-class `Store.write` transaction with `requireImported`.
  - It upserts the common snapshot, drops its deltas, and keeps only the holder cursors that `Common` names.
  - It then either upserts the `durable_agent_records` row (external -> Werk, where `Common` is the handed-off projection) or deletes it (Werk -> external).
- `Runner.transferAgentRecord`. It refuses with `ErrHarnessUnsupported` when `meta == nil` and refreshes `recordBase` only after commit.
- Switch runtime:
  - **Admission:** durable sources and targets are admitted when the metadata store is bound. `meta == nil` gives `ErrHarnessUnsupported`; Full Quit stopping gives `errDurableStopping`.
  - **Fence:** `admitDurableTransition` is held across retire -> `startLead` -> transfer inside the rotation callback, which also covers pooled summaries.
  - **Credentials:** `revokeToken` runs after retirement and on every failure path.
  - **Session identity:** a fresh Werk `SessionID` is staged in memory and kept at commit.
  - **Durable fields:** turn, steer, claim, held and closed-turn fields are reset on switch and restored on rollback. `OpenGen`, `WSKey` and `ReplyID` are preserved.
  - **Inbox claims:** a Werk source acknowledges its claims before retirement, and the switch triggers an orphan-claim rescan.
  - **Commit:** the shared `persistHarnessSwitch` performs the cross-kind commit.
- `SwitchMiniBackend` could also cross process kinds and had the same split-authority write. It now uses the same helper, `meta` gate and fence.
- Capability: `harness_switch` is advertised for a durable harness only when `Runner.meta != nil` (`harnessSwitchSupported`).
- Review-gap fixes:
  - A deferred `conv.update` now marks `recordDirty`.
  - Rollback flushes dirty source-side state to the source authority table.
  - Cross-kind persistence honors the `onPersistRecord` test hook.
- Tests:
  - `wsmeta` transfer: both directions, before-commit fault rollback, validation, and `ErrNotImported`.
  - `wsagent` switching: round trip, restart in both directions, and older-writer (`PatchRecord`/`PutDurableAgentRecord`) fixtures.
  - `wsagent` failure and safety: rollback for start, audit and transfer failures in both directions; both Full Quit fence orderings; token revocation and replacement-token validity.
  - `wsagent` lifecycle: processless leads, parity guards, inbox claims, pruning of both rows, post-transfer delta writes, mini cross-kind switching and capability gating.
  - Frontend: switch-enabled Werk picker, target list and quota escape.

**Verification** (local Home Mac; `w5090` is not reachable from this host and was skipped per host instruction; `WS_*`/`WERKSCHAFT_*` env stripped; `exec.locked` lanes default/lite):
- `go vet ./internal/wsmeta/... ./internal/wsagent/... ./internal/wsdashboard/...` for `GOOS=darwin`, `windows` and `linux`: exit 0, 0 warnings.
- `go test -race -count=1 ./internal/wsmeta/... ./internal/wsagent/`: exit 0. `wsmeta` 28.8s, `wsagent` 583.4s.
- New durable-switch tests, `-race -count=3`: pass.
- `node --test internal/wsdashboard/frontend-harness-switch.test.js`: 19 tests, 18 pass, 1 fail. The failure ("dashboard-harness-switch.js and the hero card contain zero hardcoded harness names") is pre-existing: it fails identically at base `bac9b03526`. Its cause is `dashboard-lead-hero.js:583` from 7beedaf7e1 ("omit default model for Werk composers"). No dashboard asset was changed here.
- Review (lite): `code-review-performance:medium` was clean. `code-review-lite` reported no Critical/Important/Minor findings but listed off-diff coverage gaps, which were closed:
  - `v0.55.5` is byte-identical to the base for `runner_startup.go`, `runner_durable.go`, `runner_meta.go`, `record.go`, `wsmeta/records.go`, `durable_records.go` and `store.go`, so `T0` holds.
  - Werk startup callbacks do not call `commitDurableRecord` inside the window; durable commits come only from turn, steer, settle, close and nudge paths running on the conv loop.
  - The HTTP (409/400) and companion seams were traced and need no change.
  - Gap tests were added in 7f67f81201.

**Decisions:**
- The mini-assistant backend switch was brought under the same atomic transfer because it already crossed process kinds.
- Werk has no native-session discard hook. A freshly staged `SessionID` per switch is what isolates its journal.
