---
title: 유휴 컴팩션 제안을 컴팩션 윈도우당 1회로 제한하고 데몬 재시작 시에도 유지
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a41d0db275682971
sage-review-completeness-reviewed: a41d0db275682971
completed: 2026-12-20
---

# Limit Idle Compaction Nudge to Once per Compaction Window Across Restarts

## Background

Reported observation: a hosted lead received repeated idle compaction suggestion turns within a single compaction window (reported samples at 19:27 `101.5k` -> 19:53 `111.1k` -> 20:26 `123.2k` without any compaction occurring between them).

Root cause in `agents-plugin-tool/internal/wsagent/compaction_idle_nudge.go`:
1. `idleCompactionNudgeState.latched` is scoped to an idle stretch and is cleared by a completed external turn (`agents-plugin-tool/internal/wsagent/compaction_idle_nudge.go#L128-L156`) or a below-threshold usage sample (`agents-plugin-tool/internal/wsagent/compaction_idle_nudge.go#L66-L75`). Background-task completion (`runner_events.go#L552-L565`), turn-end idle handling (`runner_events.go#L1048-L1052`), and wake/activity transitions (`runner_conv.go#L1057-L1063,L1096-L1106`) attempt timer re-arming; those cited paths do not themselves clear the latch or identify hourly whiteboard prompts.
2. `idleCompactionNudgeState` is RAM-only ("It deliberately has no recovery representation across daemon restarts.", `agents-plugin-tool/internal/wsagent/compaction_idle_nudge.go#L11-L32`). The conversation owns it as an unpersisted value field (`runner_conv.go#L318-L324`); the cited lines declare state rather than restore a conversation.

The Owner settled `(6144)=a`: enforce strict once-per-compaction-window idle compaction nudging that persists across daemon restarts.

## Decisions

- **(6144)=a (Owner-confirmed): Strict once-per-compaction-window nudge persisted across daemon restarts.** Once an idle compaction nudge turn has been admitted in a compaction window, no further idle compaction nudge may fire for that conversation — regardless of intervening user turns, system/hourly nudges, temporary usage dips, or daemon restarts — until a new compaction window opens via a guarded `CompactEnd` or a live `KindReset`.
  - *Rejected:* Ignoring only system/hourly nudge turns while re-arming after user turns (still fires multiple times in one compaction window when the user continues working without compacting).
  - *Rejected:* Backlog-only / leaving current per-idle-stretch latch unchanged.
- **(6147) [technical]: Persist epoch fields as additive top-level JSON members on `wsagent.Record` (`compaction_epoch`, `idle_nudge_fired_epoch`) rather than in `wsauditstore.CompactionWindow` / `historyEvidence`.**
  - Rationale: `Record` already preserves unknown top-level JSON members across older-daemon read-modify-write (`record.go:379-473`) and `wsmeta` stores raw record JSON plus member-wise deltas (`wsmeta/store.go:347-360`, `wsmeta/records.go:72-99,638-668`), supporting retention of additive fields by the current tree. Released v0.55.12 also retains unknown top-level members (`v0.55.12:agents-plugin-tool/internal/wsagent/record.go#L379-L473`), serializes the retained Record before producing member deltas or a full snapshot (`v0.55.12:agents-plugin-tool/internal/wsagent/runner_meta.go#L91-L134`), and stores/merges raw JSON (`v0.55.12:agents-plugin-tool/internal/wsmeta/records.go#L72-L99,L638-L668`). This establishes field retention for that release, not enforcement of new suppression by it, O(1) total startup load, or zero transition-write I/O; startup reads existing records (`agents-plugin-tool/internal/wsagent/runner_startup.go#L208-L235`) and record writes perform file I/O (`agents-plugin-tool/internal/wsagent/record.go#L575-L592`). By contrast, `wsauditstore.historyEvidence` (`wsauditstore/history.go:10-22`) and ring headers (`wsauditstore/ring.go:75-90`) are fixed Go structs explicitly documented as recovery metadata ("not an event/source ledger"), lack proven T0 unknown-field preservation on downgrade rewrites, and have edge cases before the first compaction cut (`windowSeq == 0`) or when audit history is truncated/lost.
  - *Rejected:* Adding a field to `wsauditstore.CompactionWindow` / `historyEvidence` or scanning `wsaudit.Envelope` events on startup/wake.
- **(6148) [technical]: 1-based effective window encoding (`effectiveWindow = CompactionEpoch + 1`).** `CompactionEpoch` defaults to `0` for pre-existing and newly created records (effective window `1`). `IdleNudgeFiredEpoch` defaults to `0` ("never fired in any window") and is set to `CompactionEpoch + 1` when a nudge is admitted. A window is already nudged iff `IdleNudgeFiredEpoch >= CompactionEpoch + 1`. This avoids nullable pointers, keeps `omitempty` clean on untouched records, and handles pre-first-compaction windows (`CompactionEpoch == 0`) unambiguously.
- **(6149) [technical] Atomic admission over post-send persistence.** For durable backends, persist `IdleNudgeFiredEpoch` in the same Record transaction that admits the existing `DurableTurn`; a committed input consumes the window even when transport submission subsequently fails, and retries use that same durable input identity. For non-durable backends, persist the fired marker inside the release-checked admission callback before `proc.Send`, then send at most once. A failed pre-admission write or release refusal sends nothing and consumes nothing. Roll back a non-durable reservation only when the backend proves non-acceptance; an ambiguous send result, crash after reservation, or failed rollback remains consumed across restart, with no automatic resend. This follows the owner-confirmed at-most-once admission requirement (6144)=a. Rejected: sending first and persisting afterward, which leaves an unavoidable duplicate window on crash/write failure. Persisting a reservation may omit an advisory when a crash occurs before dispatch; it must never admit a duplicate.
- **(6150) [technical] Live boundary advancement over replay-derived increments.** Historical replay must not increment or persist epochs, clear fired state, or reopen eligibility. Advance only for a newly accepted live boundary, once: retain `CompactEnd`'s existing `c.compacting` guard and deduplicate repeated delivery of the same live reset boundary with the additive identity metadata required by (6152). Keep recovery metadata additive and top-level in Record, never as a scan of audit history. Persist the new epoch before publishing renewed eligibility; on write failure keep the prior suppression and block a fresh idle nudge until the boundary transition is saved. Rejected: incrementing for every observed event, which can reopen an already nudged window during restore or duplicate delivery.
- **(6152) [technical] Persist reset identity and epoch together over relying on an existing reset cursor.** The live reset producer (`agents-plugin-tool/internal/wsagent/runner_conv_input.go#L750-L767`) currently emits `KindReset` without a boundary cursor. Implement additive top-level Record identity metadata for a newly accepted live reset boundary, and commit that identity with the epoch transition atomically. Assign the identity once at the source reset operation and reuse it for duplicate delivery/retry, including restore; do not mint a fresh identity on each event observation. Repeated delivery of an already committed boundary must not reopen eligibility or increment the epoch. Rejected: assuming single-producer uniqueness supplies duplicate-delivery protection. This implements the recovery metadata already authorized by (6150).
- **(6151)=a (Lead-confirmed): Compatibility tier T0 additive storage; strict suppression applies while the new runtime runs.**
  - New binary writes additive top-level JSON fields `compaction_epoch` and `idle_nudge_fired_epoch` (`omitempty`) on `wsagent.Record` (`agents-plugin-tool/internal/wsagent/record.go`), persisted via atomic record writes (`record.go:575-592`) and `wsmeta` raw JSON / member deltas (`wsmeta/store.go:347-360`, `wsmeta/records.go:72-99,638-668`).
  - Released v0.55.12 ignores and retains these unknown top-level members on Record read-modify-write (`v0.55.12:agents-plugin-tool/internal/wsagent/record.go#L379-L473`); its SQLite writer marshals the retained Record and uses raw snapshots/member deltas (`v0.55.12:agents-plugin-tool/internal/wsagent/runner_meta.go#L91-L134`, `v0.55.12:agents-plugin-tool/internal/wsmeta/records.go#L72-L99,L638-L668`). Current startup decodes SQLite snapshot records (`agents-plugin-tool/internal/wsagent/runner_startup.go#L173-L205`) or legacy records (`runner_startup.go#L208-L235`, `record.go#L544-L563`) through Record.UnmarshalJSON, so retained members reach the restored Record. Binding the proposed fields to suppression is Phase 1 work.
  - Retention is distinct from enforcement: v0.55.12 still has RAM-only state and clears the latch on below-threshold samples or completed external turns (`v0.55.12:agents-plugin-tool/internal/wsagent/compaction_idle_nudge.go#L11-L32,L66-L75,L128-L156`). It neither interprets nor advances the proposed epochs. Reopening the proposed new binary can recover retained epoch values; it cannot reconstruct nudges or window advances performed by the old binary from those unchanged values. The lead confirmed this disclosed legacy downgrade behavior under (6151)=a; no reconstruction of old-runtime nudges/cuts is promised. Rejected: (b), a T3 minor-version lock-out for this idle-nudge bug fix. The proposal requires no SQLite schema migration, MCP wire/tool change, or audit-store format change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation conventions (required reading before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **File-size budget on `compaction.go`:** `agents-plugin-tool/internal/wsagent/compaction.go` is currently 81,368 bytes (79.46 KiB), leaving only 552 bytes before the 81,920-byte (80 KiB) default hard advisory warning threshold (`internal/mcp/git_merge_size.go:14-18,29-36`). Keep all new epoch-tracking, restore, and persistence helper logic in `compaction_idle_nudge.go` (11,285 bytes; 11.02 KiB) and `record.go` (45,341 bytes; 44.28 KiB); keep any call-site edits in `compaction.go` minimal (or extract helpers out of `compaction.go`) so `compaction.go` stays strictly below 80 KiB.
- **Performance:** Zero extra per-wake or per-turn file/SQLite scans. Hydrate epoch state once during existing conversation/record startup (`agents-plugin-tool/internal/wsagent/runner_startup.go#L208-L235`; the state field is declared at `runner_conv.go#L318-L324`) and persist only on the rare state transitions (nudge admission, guarded `CompactEnd`, live `KindReset`) via the existing `Record` persistence path.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** All new or modified tests must use `wstestutil.Wait*` / `ShortTimeout*` / causal barriers with zero new unbaselined raw sleeps, timers, or `time.After` calls; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- **Configuration compatibility:** Keep existing `compaction.idle_nudge_tokens` (default `100000`) and `compaction.idle_nudge_seconds` (default `1500`) settings and dashboard catalog entries unchanged (`wsconfig/compaction.go:12-17,33-40,158-174`).

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Preserved idleNudge.nudgeTurn, compactInternalTurn, sendStandalonePrompt(false, ...), and durable advisory retirement in onIdleCompactionTurnEnd" — bearing: constrains
- 261214-feat-worker-compaction-steer-reliability-and-wording (2026-12-14, commit): "Turn-start reset lives in onIdleCompactionTurnBegin because every turn admission (beginTurn, kickInput, submitDurableTurn) already calls it" — bearing: constrains
- 261204-chore-raise-lead-compaction-defaults-200k-300k (2026-12-04, Decisions): "`(2155)=a`: Keep existing `idle-compaction-nudge` (`100k` / `1500s`); no forced idle auto-compaction." — bearing: supports
- 261203-feat-idle-compaction-nudge (2026-12-03, Decisions): "keep timer/latch state in-memory only (not persisted across daemon restarts)." — bearing: constrains

Owner decision (6144)=a explicitly supersedes this predecessor's (2080)=a latch-reset/anti-loop rule and (2085) RAM-only latch persistence in the scope of idle compaction nudging: suppression now lasts for the compaction window across daemon restarts, and the settled contract opens a new window on guarded CompactEnd or live KindReset. The predecessor's post-compaction usage-drop requirement is therefore replaced in that scope; its gentle optional prompt, defaults, consent gates, and parking behavior remain constraints. Evidence: ai-docs/tickets/.done/261203-feat-idle-compaction-nudge.md, Decisions and Constraints. This is an acknowledged owner-directed replacement, not an unexplained reversal.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/record.go, compaction_idle_nudge.go, compaction.go, initialization/restore hooks, compaction_idle_nudge_test.go |
| scope.surface | cross-module | wsagent Record JSON is retained by wsmeta raw snapshots and member deltas; wsmeta/store.go#L347-L360 |
| scope.new_public_symbol | yes | Proposed exported Record.CompactionEpoch and Record.IdleNudgeFiredEpoch |
| scope.new_type_contract | yes | Proposed int64 compaction_epoch and idle_nudge_fired_epoch plus additive top-level reset-identity recovery metadata under (6152) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_idle_nudge_test.go#L234-L289 |
| complexity.reuse_points | confirmed | sendStandalonePrompt/admitDurableTurn at compaction_idle_nudge.go#L296-L314; Record JSON retention at record.go#L379-L473 |
| complexity.side_effect_risk | high | Admission, persistence and replay ordering can duplicate model turns or consume an unsent nudge |
| risk.correctness | high | Once-per-window state must survive restarts and avoid advancing on duplicate or replayed lifecycle events |
| risk.fit | moderate | Draft Record epochs must integrate with durable admission and existing soft-advisory suppression |
| risk.test | high | Requires deterministic restart, persistence-failure, send/admission and compaction/reset boundary coverage |
| risk.security_or_contract | moderate | v0.55.12 retains additive members but does not enforce or advance proposed epochs; T0 additive storage with disclosed legacy downgrade behavior under (6151)=a |

## Phases

### Phase 1: Persist Once-per-Compaction-Window Idle Nudge Epoch on Record

#### Contract

Add the two epoch fields and the additive top-level reset-identity recovery metadata required by (6152) to `wsagent.Record` (`agents-plugin-tool/internal/wsagent/record.go`):

```go
CompactionEpoch     int64 `json:"compaction_epoch,omitempty"`
IdleNudgeFiredEpoch int64 `json:"idle_nudge_fired_epoch,omitempty"`
```

Window semantics:
- Effective current compaction window is `currentWindow = CompactionEpoch + 1` (1-based; initial window before any compaction is `1`).
- The current window has already fired an idle compaction nudge iff `IdleNudgeFiredEpoch >= CompactionEpoch + 1`.
- Hydrate `conv`'s `idleCompactionNudgeState` from `Record.CompactionEpoch` and `Record.IdleNudgeFiredEpoch` during conversation initialization/restore so daemon restarts preserve fired status for the active window.

Lifecycle transitions:
1. **Nudge admission (`compaction_idle_nudge.go` send/admit path):** Apply (6149): commit fired state atomically with durable input admission; committed durable submission failures retry only that admitted identity. Non-durable sends first commit a reservation within the release-checked callback and never automatically resend an ambiguous reservation. Failed pre-admission writes, release refusal, and proven non-acceptance with a successful rollback leave the window available. Update the in-memory state only with the corresponding persisted transition.
2. **External turn completion & usage fluctuations (`compaction_idle_nudge.go`):** Completing an external turn (whether user turn, system/hourly whiteboard nudge, or background task completion) and observing below-threshold usage MUST NOT clear the once-per-window suppression while `IdleNudgeFiredEpoch >= CompactionEpoch + 1`. Stop/reset timers and track usage snapshots normally, but prevent re-arming/re-firing in the same `CompactionEpoch`.
3. **Zero-post-cut-delta suppression (`compaction_idle_nudge.go`):** Keep existing suppression when `ringPostCutState` reports zero post-cut delta below hard cap, WITHOUT setting or persisting `IdleNudgeFiredEpoch`. Once subsequent post-cut work grows above threshold and goes idle in the same window, the single nudge for that window remains available.
4. **Guarded `CompactEnd` (`compaction.go` -> helper in `compaction_idle_nudge.go`):** For a newly accepted live guarded compaction completion (`CompactEnd`), increment `CompactionEpoch` by 1 once under (6150), persist to `Record`, and only then clear the in-memory latch so the newly opened compaction window is eligible for one nudge.
5. **Failed or abandoned compaction (`abandonStandaloneCut`):** Do NOT increment `CompactionEpoch` and do NOT clear `IdleNudgeFiredEpoch` or latch.
6. **Live `KindReset` (`compaction.go` -> helper in `compaction_idle_nudge.go`):** Implement source boundary identity and atomic identity/epoch persistence under (6152); the existing live producer does not supply a cursor. For a newly accepted live reset boundary (6150), advance `CompactionEpoch` past `IdleNudgeFiredEpoch` (e.g., `CompactionEpoch = max(CompactionEpoch+1, IdleNudgeFiredEpoch)`), persist to `Record`, and reset in-memory `idleCompactionNudgeState` so a reset conversation opens a clean window.
7. **Replay and persistence failure:** Apply (6150) for quiet/non-quiet replay and duplicate live boundaries. A failed boundary write must not publish a new eligible window. Restore the saved epoch/fired members before any timer eligibility check.
8. **Regular soft advisory interaction:** Preserve existing suppression behavior between idle nudge and regular soft advisory (`compaction_idle_nudge.go:106-109`) without unintended regression.

#### Verification

- Update `agents-plugin-tool/internal/wsagent/compaction_idle_nudge_test.go` (replacing the legacy per-external-turn re-arm expectation around lines `234-289`) to assert strict once-per-compaction-window suppression across both user turns and system/hourly nudge turns.
- Add focused tests covering:
  1. Single nudge per window across multiple subsequent external turns (user + system/hourly) and below-threshold usage dips.
  2. Daemon restart persistence: nudge fires once -> `Record` saved -> new `conv`/runner restored from `Record` -> remains suppressed when idle above threshold in the same window.
  3. T0 JSON round-trip: `Record` serialization/deserialization preserves `compaction_epoch` and `idle_nudge_fired_epoch` alongside unknown top-level fields, and `omitempty` omits them when zero.
  4. Guarded `CompactEnd` increments `compaction_epoch`, persists it, and allows one nudge in the next window (then suppresses again).
  5. Failed/abandoned compaction (`abandonStandaloneCut`) does NOT advance `compaction_epoch` or re-arm.
  6. Zero-post-cut-delta suppression does NOT set `idle_nudge_fired_epoch`, so later real post-cut work in the same window can still trigger one nudge.
  7. Failed pre-admission persistence and release refusal send nothing and consume nothing. A committed durable input with failed submission remains consumed and retries only its original identity. For non-durable delivery, verify successful rollback on proven non-acceptance, and persistent suppression on ambiguous send/crash-before-dispatch/rollback failure.
  8. Live `KindReset` advances `compaction_epoch`, persists it, and allows one nudge in the fresh window.
  9. Quiet and non-quiet historical replay plus duplicate `CompactEnd`/reset boundary delivery never advance twice or reopen a fired window; epoch-write failure blocks eligibility until the transition is committed. For reset, verify that the source-assigned identity survives delivery retry/restore, duplicate delivery after restart stays idempotent, and identity plus epoch are committed or rejected together.
- Run from `agents-plugin-tool/` (module root: `agents-plugin-tool/go.mod`):
  - `go test -race -count=1 -timeout 40m ./internal/wsagent/...` (heavy run via `ws/exec.locked`, no `lane`)
  - `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./...`
  - Verify `compaction.go` file size stays strictly under 81,920 bytes (80 KiB).

### Result (363bfa95a576) - 2026-12-20

- The runner now restores the fired window from optional Record fields before timer eligibility checks. User turns, system notices, usage dips and daemon restarts preserve suppression. Suppression for zero post-cut growth below the hard cap, a release refusal or a failed pre-admission write leaves the window available.
- Durable admission commits the fired marker with the original input identity. Standalone delivery reserves the window inside the release check and rolls back only on typed proof of non-acceptance. A crash before dispatch, an ambiguous send or a failed rollback can suppress an advisory for that window.
- Guarded live compaction completion and a sequenced live reset open a fresh window only after persistence. The account-slot /clear source persists a pending sequence so redelivery and recovery use the same identity. Replay, unsequenced resets and abandoned cuts cannot advance the epoch. Failed boundary writes block eligibility and retry on subsequent events. An uncommitted CompactEnd target is held in memory only. The T0 downgrade limits in (6151) still apply.
- Focused wsagent and wslive tests, vet, formatting, diff checks and both module-wide static guards passed. The new tests cover persisted admission and failure paths, restart, boundary deduplication, quiet and non-quiet replay, unknown JSON members and an actual /clear. compaction.go measures 81,443 bytes against the strict 81,920-byte limit.
- The default full race run timed out in ephemeral_log_test.go:477 after a Git SIGSEGV and an early capability snapshot. The complete -parallel 4 run reported zero data races and failed only during Git setup at safe_stop_test.go:370 and compaction_test.go:394 with macOS TSan CHECK and SIGSEGV. All five affected tests passed -race -count=2 in isolation. The lead accepted the testing.md:541-553 exception. Each failed run emitted two expected capped-1 fixture warnings. The full GOMAXPROCS=2 go test -race -count=1 -timeout 40m ./internal/wsagent/... run then passed in 898.509s with zero warnings.
- Full review of 32022c7f6a..363bfa95a576 produced independent clean correctness, fit, test and performance receipts at large tier. No repairs or escalation requests.
