---
title: 대화창 컨텍스트 바 — 압축(compaction) 세그먼트 분리 표시
---

# Context Bar Compaction Segment

## Background

The conversation context bar's `ws 지침` (`ws_prompt`) segment measures only launch-time `Record.InjectedPromptBytes`. Post-compaction carryover (`<ws-restore cause="compaction">` and `<compaction-checkpoint>`) is delivered as model-only turn input and currently falls into the unattributed `Base` slice (`wslive/ctxbreakdown.go` `ctxScaleMax` comment and `TestCtxBreakdownRestoreTurnExcessStaysInBase`). Separating compaction carryover into its own context-bar segment lets users distinguish static launch instructions, post-compaction carryover, and model/harness base overhead.

## Decisions

- **(3187)=b — Separate `compaction` (`압축`) slice in the context bar via ring entry (T0):** Expose post-compaction carryover as a dedicated `compaction` (`압축` in Korean) slice in the conversation context bar and breakdown popover, calculated from a T0 additive ring-entry field rather than folded into `ws 지침` or left in `Base`.
  - **Rejected:** `(3187)=a` (adding compaction bytes into `ws 지침` / `ws_prompt`, which conflates static launch-time prompt injection with dynamic compaction carryover); `(3187)=c` (leaving compaction carryover unattributed in `Base`).

## Open Decision Queue

Last ID: (3189)

- (3188) [open] [technical] Record ws-managed compaction carryover bytes in a T0 additive `wslive.RingEntry` / `wslive.Event` field folded in RAM by `ctxAcc` over `Record` + `/meta` plumbing or cold audit JSONL reads
  - `RingEntry.CompactionBytes` (`json:"compaction_bytes,omitempty"`) + `wslive.Event` + RAM `ctxAcc` folding over `Record` + `/meta` `AgentRecordSnapshot` plumbing or reading cold `wsaudit` `KindCompaction` JSONL on render — matches `(3187)=b` directly, keeps all breakdown accounting inside `wslive/ctxbreakdown.go` with O(1) folding and lazy-pin RAM seeding, and obeys `ai-docs/manuals/performance.md` (zero cold disk I/O on interactive render). On ws-managed compaction, capture the full delivered carryover byte count (`<ws-restore cause="compaction">` + `<compaction-checkpoint>` delivered on the post-compaction turn, with `RingCompact` recording `len(checkpoint)` as initial floor until delivery updates it, and resetting on the next landed `RingCompact`); cap/subtract against remaining `Base` alongside `ws_prompt`. Native harness compactions without a ws-built payload report `0` and remain in `Base`.
- (3189) [open] [announced] Slice ordering, `--wb-ph-compact` palette token, 11-locale `band.ctx.bd.compaction` i18n, out-of-scope surfaces, and ticket placement
  - Citation: `ai-docs/manuals/dashboard-style.md` (`--wb-ph-compact` compaction phase token), `wsi18n/keys_test.go` (strict 11-table key parity), `wsdashboard/pageview_hover.go` & `pageview_hud.go` (breakdown-less bars), and `(3187)=b`. Place `compaction` right after `ws_prompt` in `ctxSliceKeys` (`ws_prompt`, `compaction`, `base`, `ws`, `file`, `exec`, `agent`, `mailbox`, `other`), omitted when `Tokens == 0`; derive `--k-compaction` from `--wb-ph-compact` for dark and light legibility; add `band.ctx.bd.compaction` (`ko`: `"압축"`, `en`: `"Compaction"`, and all 9 remaining locale tables) plus an explicit `ctxCategoryLabel` case; leave hover cards, agent HUD cards, and native harness-side compactions out of scope; track as standalone `261209-feat-context-bar-compaction-segment` (single Phase 1, T0).

## Constraints

- **Compatibility Tier: T0** (`ai-docs/manuals/release-compatibility.md`): every added JSON field on ring entries, live events, and `ContextBreakdown` is optional (`omitempty`); older binaries ignore unknown additions and continue rendering existing slices normally.
- **Performance & File I/O (`ai-docs/manuals/performance.md`):** zero disk reads or `wsaudit` JSONL scans on the context-bar render path; track compaction bytes in RAM inside `ctxAcc` (seeded from already-pinned RAM ring entries on lazy pin, O(1) on append).
- **Applicable Implementation Conventions manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`

## Phases

### Phase 1: Add T0 compaction carryover slice to context bar breakdown and dashboard UI

Deliver the end-to-end `compaction` (`압축`) slice in the conversation context bar and breakdown popover while keeping all accounting RAM-only and T0-compatible:

1. **Ring & live breakdown (`internal/wslive`, `internal/wsagent`):**
   - Carry the ws-managed compaction carryover byte count into the session ring as a T0 additive field and fold it in `wslive/ctxbreakdown.go` (`ContextBreakdown.Compaction`, JSON key `"compaction"`), resetting cleanly on a subsequent landed `RingCompact`, preserving zero-skip behavior when no compaction carryover is present, and capping against remaining `Base` alongside `ws_prompt`.
   - Update `TestCtxBreakdownRestoreTurnExcessStaysInBase` (and the `ctxScaleMax` comment in `wslive/ctxbreakdown.go`) so ws-managed compaction carryover is attributed to `compaction` while any unattributed native/harness overhead remains in `Base`.
2. **Dashboard view, styling, and i18n (`internal/wsdashboard`, `internal/wsi18n`):**
   - Wire `compaction` into `pageview_ctxbreakdown.go` (`ctxSliceKeys`, `ctxBreakdownView`, `ctxCategoryLabel`, `withCtxBreakdown` / `ctxBreakdownHTML`) and `assets/dashboard-ctx-breakdown.css` (`.cbd-k-compaction` / `--k-compaction` anchored on `--wb-ph-compact` with dark/light contrast).
   - Add `band.ctx.bd.compaction` across all 11 locale tables under `internal/wsi18n/tables/` (`ko.json`: `"압축"`, `en.json`: `"Compaction"`, and matching translations for the other 9 locales).
   - Out of scope: hover cards (`pageview_hover.go`), agent HUD cards (`pageview_hud.go`), and native harness compactions without a ws-built payload.
3. **Verification:**
   - Unit & `-race` tests in `internal/wslive` (ring entry T0 round-trip, `ctxAcc` folding, lazy-pin seeding, compaction reset, cap-against-Base), `internal/wsagent` (compaction carryover emission on ws-managed compaction), `internal/wsdashboard` (`pageview_band_test.go`, `pageview_ctxbreakdown_test.go`, `TestDashboardAssetSourceAssembly`), and `internal/wsi18n` (`keys_test.go` 11-locale parity).
   - `GOOS=windows go vet ./internal/wslive/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wsi18n/...`.
   - Playwright browser regression via `TestCtxBreakdownBrowser` on `w5090` verifying the `compaction` segment and popover row render cleanly in dark and light themes with zero console/page errors.
