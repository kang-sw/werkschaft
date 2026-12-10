---
title: 대화창 컨텍스트 바 — 압축(compaction) 세그먼트 분리 표시
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 51ec7a1381545584
sage-review-completeness-reviewed: 51ec7a1381545584
completed: 2026-12-10
---

# Context Bar Compaction Segment

## Background

The conversation context bar's `ws 지침` (`ws_prompt`) segment measures resident `Record.InjectedPromptBytes`, measured at launch/resume and refreshed when the backend reports a known count (agents-plugin-tool/internal/wsagent/runner_events.go#L845-L846; agents-plugin-tool/internal/wsdashboard/pageview_ctxbreakdown.go#L263-L285). Post-compaction carryover (`<ws-restore cause="compaction">` and `<compaction-checkpoint>`) is prepended to model turn input without emitting it to the live user ring (`agents-plugin-tool/internal/wsagent/compaction.go#L2525-L2536`; `agents-plugin-tool/internal/wsagent/runner_conv_input.go#L851-L876`, `#L1078-L1100`; `agents-plugin-tool/internal/wsagent/durable_turn.go#L122-L172`) and currently falls into the unattributed `Base` slice (`wslive/ctxbreakdown.go` `ctxScaleMax` comment and `TestCtxBreakdownRestoreTurnExcessStaysInBase`). Separating compaction carryover into its own context-bar segment lets users distinguish static launch instructions, post-compaction carryover, and model/harness base overhead.

## Decisions

- **(3187)=b — Separate `compaction` (`압축`) slice in the context bar via ring entry (T0):** Expose post-compaction carryover as a dedicated `compaction` (`압축` in Korean) slice in the conversation context bar and breakdown popover, calculated from a T0 additive ring-entry field rather than folded into `ws 지침` or left in `Base`.
  - **Rejected:** `(3187)=a` (adding compaction bytes into `ws 지침` / `ws_prompt`, which conflates static launch-time prompt injection with dynamic compaction carryover); `(3187)=c` (leaving compaction carryover unattributed in `Base`).
- **(3188)=ok — Record ws-managed compaction carryover bytes in a T0 additive `wslive.RingEntry` / `wslive.Event` field folded in RAM by `ctxAcc`:** Use `RingEntry.CompactionBytes` (`json:"compaction_bytes,omitempty"`) + `wslive.Event` + RAM `ctxAcc` folding inside `wslive/ctxbreakdown.go` with O(1) folding and lazy-pin RAM seeding, obeying `ai-docs/manuals/performance.md` (zero cold disk I/O on interactive render). On ws-managed compaction, capture the full delivered carryover byte count (`<ws-restore cause="compaction">` + `<compaction-checkpoint>` delivered on the post-compaction turn, with `RingCompact` recording `len(checkpoint)` as initial floor until delivery updates it, and resetting on the next landed `RingCompact`); cap/subtract against remaining `Base` alongside `ws_prompt`. Native harness compactions without a ws-built payload report `0` and remain in `Base`.
  - **Rejected:** `Record` + `/meta` `AgentRecordSnapshot` plumbing; reading cold `wsaudit` `KindCompaction` JSONL on render.
- **(3189)=ok — Slice ordering, `--wb-ph-compact` palette token, 11-locale `band.ctx.bd.compaction` i18n, out-of-scope surfaces, and ticket placement:** Place `compaction` right after `ws_prompt` in `ctxSliceKeys` (`ws_prompt`, `compaction`, `base`, `ws`, `file`, `exec`, `agent`, `mailbox`, `other`), omitted when `Tokens == 0`; derive `--k-compaction` (`.cbd-k-compaction`) from `--wb-ph-compact` (`ai-docs/manuals/dashboard-style.md`) for dark and light legibility; add `band.ctx.bd.compaction` (`ko`: `"압축"`, `en`: `"Compaction"`, and all 9 remaining locale tables, maintaining strict 11-table key parity per `wsi18n/keys_test.go`) plus an explicit `ctxCategoryLabel` case; leave hover cards (`wsdashboard/pageview_hover.go`), agent HUD cards (`wsdashboard/pageview_hud.go`), and native harness-side compactions without a ws-built restore payload out of scope; track as standalone `261209-feat-context-bar-compaction-segment` (single Phase 1, T0).
- **(3210) — Measure only the compaction carryover bundle, excluding re-sent launch instructions (`announced`):** Count only the rendered `<ws-restore cause="compaction">` bundle and its compaction tail (`<compaction-checkpoint>` / `<dialog>` / `<held-mail>`, after `MailProjection`), excluding static launch instructions appended by `appendRestoreInstructions()` (`leadManual` / `systemPrompt`) on backends where `!CompactionProtocol().PromptPersists` (e.g., Codex at `catalog.go#L451`). Follows confirmed `(3187)=b`, preventing double-counting static instructions in both `ws_prompt` and `compaction`.
- **(3211) — Include ws-built `<ws-restore cause="compaction">` payloads from non-rotated native compactions; exclude `RestoreRestart` (`announced`):** Because non-rotated native compactions call `queueRestore(RestoreCompaction)` (`compaction.go#L2416-L2417`, `#L2470-L2471`), their `RingCompact` starts at `0` (no ws checkpoint) and delivery updates `CompactionBytes` to the ws-built restore bundle size rather than gating by backend. Only compactions without a ws-built restore payload, and `RestoreRestart` (`cause="restart"`, which has no `RingCompact` window reset), report `0` and remain in `Base`. Follows confirmed `(3188)=ok`.
- **(3212) — Carry post-delivery `CompactionBytes` updates on existing `RingTurn` (and confirmed post-send `RingUser`/`RingWake`) in accumulator-level `ctxAcc` state (`technical`):** Emit the delivered carryover byte count only after send/commit succeeds (never before commit on retryable sends) via `Event.CompactionBytes` on `KindTurnStart` (held in `State.turnCompactionBytes`, cleared on landed `CompactEnd`, `KindTurnEnd`, and `KindReset` so a mid-turn landed compaction is never overwritten by the closing `RingTurn`, and written to `RingTurn.CompactionBytes` at `KindTurnEnd`; optionally also attached to the confirmed turn's `RingUser`/`RingWake` for immediate mid-turn updates). Store `compactionBytes` directly on `ctxAcc` (not as a `ctxItem`), reset on landed `RingCompact` (`!CompactFailed`), ignore failed `RingCompact`, and **replace** (never add) when any post-floor entry (`rec.Name > a.floor`) carries `CompactionBytes > 0`.
  - **Rejected:** Adding a new `KindCompact` phase or new `RingKind` (breaks T0 compatibility with `state.go#L563-L580` or duplicates chat compaction dividers / `wsinsights` counts); storing carryover as a `ctxItem` (would join `settle()` calibration and distort other category scales).
- **(3213) — Empty-window `HasData` handling and `ws_prompt` → `compaction` → `base` cap order (`technical`):** In `ctxAcc.breakdown`, evaluate `HasData = raw > 0 || a.compactionBytes > 0` before the empty-items early return so a freshly compacted window with zero subsequent items still emits `Compaction`. In `withCtxBreakdown`, keep `Compaction` out of `used` and allocate remaining `rem = max(total-used, 0)` in slice order — `ws_prompt` first, then `compaction` capped to `rem - b.WSPrompt`, then `base = rem - b.WSPrompt - b.Compaction` — updating `HasData = b.HasData || b.WSPrompt > 0 || b.Compaction > 0`.
  - **Rejected:** Capping `compaction` before `ws_prompt` or scaling both proportionally (contradicts `(3189)` slice order and makes resident launch `ws_prompt` fluctuate after compaction).

## Constraints

- **Compatibility Tier: T0** (`ai-docs/manuals/release-compatibility.md`): every added JSON field on ring entries, live events, and `ContextBreakdown` is optional (`omitempty`); older binaries ignore unknown additions and continue rendering existing slices normally.
- **Performance & File I/O (`ai-docs/manuals/performance.md`):** zero disk reads or `wsaudit` JSONL scans on the context-bar render path; track compaction bytes in RAM inside `ctxAcc` (seeded from already-pinned RAM ring entries on lazy pin, O(1) on append).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 782dc649 (2026-12-09, commit): "Measure actual injected instruction bytes at backend launch/resume, retain the count in resident and durable agent records" — bearing: constrains
- bba7dd6b (2026-11-29, commit): "ctxScaleMax is now 3.0 and a turn above it skips upward calibration entirely (scale 1) rather than saturating at the cap" — bearing: constrains
- 9115c131 (2026-11-29, commit): "UsageContext.Breakdown is daemon-derived, attached to a render-time copy (withCtxBreakdown, copy-on-write) and never persisted or accepted from adapters" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslive/, internal/wsagent/, internal/wsdashboard/, internal/wsi18n/ |
| scope.surface | cross-module | RingEntry and Event feed ContextBreakdown and dashboard projection |
| scope.new_public_symbol | yes | RingEntry.CompactionBytes and ContextBreakdown.Compaction |
| scope.new_type_contract | yes | optional compaction_bytes ring/event field and compaction breakdown field |
| scope.test_surface | existing | agents-plugin-tool/internal/wslive/ctxbreakdown_test.go; internal/wsdashboard/pageview_ctxbreakdown_test.go; internal/wsdashboard/ctx_breakdown_browser_test.go; internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | ctxAcc, seedCtxBreakdown and landed RingCompact reset in agents-plugin-tool/internal/wslive/ctxbreakdown.go; withCtxBreakdown Base cap in internal/wsdashboard/pageview_ctxbreakdown.go |
| complexity.side_effect_risk | moderate | shared ring folding, reset and serve-time accounting must agree without additional render I/O |
| risk.correctness | high | delivery floor, retries, reset and Base subtraction can double-count or retain stale carryover |
| risk.fit | moderate | dedicated segment must preserve launch prompt accounting and native compaction exclusion |
| risk.test | moderate | existing unit and Chromium coverage needs lifecycle, zero omission and theme assertions |
| risk.security_or_contract | moderate | additive persisted ring and live event contracts require old-reader and absent-field verification |

## Phases

### Phase 1: Add T0 compaction carryover slice to context bar breakdown and dashboard UI

Deliver the end-to-end `compaction` (`압축`) slice in the conversation context bar and breakdown popover while keeping all accounting RAM-only and T0-compatible:

1. **Ring & live breakdown (`internal/wslive`, `internal/wsagent`):**
   - Add T0 optional `CompactionBytes int64` (`json:"compaction_bytes,omitempty"`) to `wslive.RingEntry` and `wslive.Event`, and `Compaction int64` (`json:"compaction,omitempty"`) to `wslive.ContextBreakdown`.
   - On landed `RingCompact` (`!CompactFailed`), record `len(checkpoint)` as the initial floor (`0` when no ws checkpoint exists, such as non-rotated native compaction). On confirmed post-compaction turn send/commit (both `kickInput` and `compactDurableContinue`, never on a failed send before retry), measure only the rendered `<ws-restore cause="compaction">` bundle and its compaction tail (after `MailProjection`), **excluding** static launch instructions appended by `appendRestoreInstructions()` (`leadManual` / `systemPrompt`) on `!PromptPersists` backends and **excluding** `RestoreRestart` (`cause="restart"`), and propagate that byte count into `RingTurn.CompactionBytes` (via `KindTurnStart` -> `State.turnCompactionBytes` -> `KindTurnEnd`, clearing `State.turnCompactionBytes` on landed `CompactEnd`, `KindTurnEnd`, and `KindReset` so a mid-turn landed compaction never inherits the pre-compaction turn's carryover; optionally also stamping the confirmed turn's `RingUser`/`RingWake` entry). Do not gate out non-rotated native compactions that deliver a ws-built `<ws-restore cause="compaction">` bundle.
   - Fold `CompactionBytes` in `wslive/ctxbreakdown.go` as accumulator-level `ctxAcc.compactionBytes` state (not a `ctxItem`, keeping `settle()` calibration untouched): reset on landed `RingCompact` (`!CompactFailed`) and seed from `e.CompactionBytes`, ignore failed `RingCompact`, and replace (never add) on any post-floor entry (`rec.Name > a.floor`) with `e.CompactionBytes > 0`. In `ctxAcc.breakdown`, check `HasData = raw > 0 || a.compactionBytes > 0` before returning early on an empty window, and cap `Compaction` against `max(total-used, 0)` when `total > 0`.
   - Update `TestCtxBreakdownRestoreTurnExcessStaysInBase` (and the `ctxScaleMax` comment in `wslive/ctxbreakdown.go`) so ws-managed compaction carryover is attributed to `compaction` while any unattributed native/harness overhead remains in `Base`.
2. **Dashboard view, styling, and i18n (`internal/wsdashboard`, `internal/wsi18n`):**
   - Wire `compaction` into `pageview_ctxbreakdown.go` (`ctxSliceKeys`, `ctxBreakdownView`, `ctxCategoryLabel`, `withCtxBreakdown` / `ctxBreakdownHTML`) and `assets/dashboard-ctx-breakdown.css` (`.cbd-k-compaction` / `--k-compaction` anchored on `--wb-ph-compact` with dark/light contrast). In `withCtxBreakdown`, keep `Compaction` out of `used`, cap remaining `Base` in slice order (`ws_prompt` first, then `compaction` against `rem - b.WSPrompt`, then `base`), and set `HasData = b.HasData || b.WSPrompt > 0 || b.Compaction > 0`.
   - Add `band.ctx.bd.compaction` across all 11 locale tables under `internal/wsi18n/tables/` (`ko.json`: `"압축"`, `en.json`: `"Compaction"`, and matching translations for the other 9 locales).
   - Out of scope: hover cards (`pageview_hover.go`), agent HUD cards (`pageview_hud.go`), and native harness compactions without a ws-built restore payload.
3. **Verification:**
   - Unit & `-race` tests in `internal/wslive` (ring entry T0 round-trip with absent/unknown fields, `ctxAcc` folding, empty-window `HasData=true` right after compaction, replace-not-add delivery update, mid-turn landed compaction clearing `State.turnCompactionBytes` so `KindTurnStart(C1)` -> landed `CompactEnd` -> `KindTurnEnd` leaves `RingTurn.CompactionBytes == 0` and keeps the new window's value, lazy-pin seeding, landed vs failed `RingCompact` reset, `settle()` calibration invariance, cap-against-Base), `internal/wsagent` (compaction carryover emission on ws-managed compaction and non-rotated native compaction with `queueRestore(RestoreCompaction)`, exclusion of `appendRestoreInstructions()` on `!PromptPersists` backends so `leadManual`/`systemPrompt` is not double-counted, exclusion of `RestoreRestart`, and no emission on failed send before retry — deriving expected byte counts dynamically from the rendered restore bundle rather than hard-coding payload composition so tests stay valid regardless of merge order with `261209-feat-compaction-checkpoint-xml-and-prompt-cache-bounds`), `internal/wsdashboard` (`pageview_band_test.go`, `pageview_ctxbreakdown_test.go` including `ws_prompt` -> `compaction` -> `base` cap order and zero omission, `TestDashboardAssetSourceAssembly`), and `internal/wsi18n` (`keys_test.go` 11-locale parity).
   - `GOOS=windows go vet ./internal/wslive/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wsi18n/...`.
   - Playwright browser regression via `TestCtxBreakdownBrowser` on `w5090` verifying the `compaction` segment and popover row render cleanly in dark and light themes with zero console/page errors.

### Result (39dcbcf) - 2026-12-10

Landed `f061f14d19..39dcbcf` (6fe7475, 235b41f, 7e64482, 189a9f3, 39dcbcf):

- **wslive** — Added T0 fields: `RingEntry.CompactionBytes` and `Event.CompactionBytes` (both `compaction_bytes,omitempty`) and `ContextBreakdown.Compaction` (`compaction,omitempty`).
  - The reducer carries the value from `KindTurnStart` through `State.turnCompactionBytes` to the closing `RingTurn`. A landed `CompactEnd` copies its value onto `RingCompact` and clears the turn value; `KindTurnEnd` and `KindReset` also clear it.
  - `ctxAcc.compactionBytes` is accumulator state, not a `ctxItem`. A landed `RingCompact` resets and seeds it; later positive entries replace it (never add). A failed compaction and ring eviction leave it unchanged.
  - `breakdown` reports `HasData` from the carryover alone, caps `Compaction` against `total-used`, and sets `Base = total-used-Compaction`. `settle()` is unchanged.
- **wsagent** — A rotated compaction's `CompactEnd` carries `len(checkpoint)` as the initial floor; native and other `CompactEnd` sites carry 0.
  - The carryover is measured when the pending note renders, only for compaction-cause notes, excluding the static `appendRestoreInstructions()` text (`compactNoteStatic`, subtracted only if present in the render).
  - The measured value is promoted only when the send is accepted or durably committed, and is attached to the next non-quiet `KindTurnStart`. Replay turn starts do not consume it.
  - Restart-cause notes emit 0. A failed send emits nothing; the retry re-measures.
  - After a daemon restart, `restorePendingCompaction` rebuilds the static span using the same builder as `appendRestoreInstructions`.
  - Fixed a pre-existing gap: `compactDurableContinue` never applied `KindTurnStart`, so durable continuation turns produced no `RingTurn`.
- **wsdashboard / wsi18n** — `compaction` follows `ws_prompt` in `ctxSliceKeys` (bar, popover legend, donut) and is omitted at 0 tokens.
  - `clampCtxBreakdown` caps in the order `ws_prompt` → `compaction` → `base`.
  - `--k-compaction` is `color-mix(in srgb, var(--wb-ph-compact) 55%, var(--wb-fg))`, so it stays legible in both dark and light themes.
  - `band.ctx.bd.compaction` is in all 11 locale tables (ko "압축", en "Compaction").

Verification (local Home Mac; `w5090` skipped because it is unreachable from Home Mac; `WS_*`/`WERKSCHAFT_*` stripped):
- `go test ./internal/wsagent/... ./internal/wslive/...` at 39dcbcf: ok (wsagent 388.8s, wslive 5.1s).
- `GOOS=windows go vet ./internal/wslive/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wsi18n/...`: exit 0, 0 warnings.
- `go test -race`:
  - wslive full: pass.
  - wsagent full at 7e64482: pass, split into four name groups because the unsplit run exceeds Go's 10-minute default.
  - Repair at 39dcbcf: targeted race pass.
  - wsdashboard: targeted ctx/band/asset-assembly race pass.
- `TestCtxBreakdownBrowser` (local Chromium): PASS, 0 console/page errors. Dark and light screenshots were checked.
- Full `go test ./internal/wsdashboard/`: everything passes except `TestCommandModalFileOpBudget`, which fails because embedded workflow assets (`generated/inventory.json`) are missing in this environment.
- `wsi18n`: the new key passes the parity tests. Three tests fail on keys and role counts this diff does not touch (`js.notif.*`, `js.onboarding.workflow.whiteboard.*`, `wsflow-guide`, roles 31 vs 30).

Review (lite):
- Performance review: clean.
- Correctness review: one Important finding (the static exclusion was lost when a pending compaction was restored after a restart) and one Minor finding (the durable turn-start test lacked a TurnID). Both were fixed in 39dcbcf.

Accepted approximation: the figure is measured on the projected restore note, so the later whole-input `MailProjection` dedup can shift it by a few bytes. It is display-only.
