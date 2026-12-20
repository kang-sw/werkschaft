---
title: "채팅 타임라인 날짜 구분선(date separator) 추가"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 69ebb6c1229555b8
completed: 2026-12-20
---

# Add Quiet Horizontal Date Separators to the Chat Timeline

## Background

In the Werkschaft dashboard chat view (`#r-entries .centries`), ordinary clock timestamps display `HH:MM` via `fmtTime` (user-envelope timestamps instead use relative minutes or sender-offset date/time at lines 260-272) (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js:255-294`) on `<time data-ms>`, even though every timestamped ring entry already carries its full UTC timestamp in `data-at` (`AtRFC`, `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go:59-86`, `assets/dashboard.tmpl:534-536`). When a session spans multiple calendar days, consecutive messages from different dates sit next to each other with no visual day boundary.

Read-only codebase audit on 2026-12-20 established the critical DOM invariant for `#r-entries .centries`:
- Direct children of `.centries` must all be keyed `[data-entry]` rows. The server delta parser (`agents-plugin-tool/internal/wsdashboard/entry_rows.go:10-52`) and client `entryInputFull` (`assets/dashboard-conversation.js:1080-1094`) reject unkeyed direct children. `entryKeys` / `mergeEntries` skip unkeyed children (`assets/dashboard-conversation.js:1-24,558-605`); residency skips them too (`assets/dashboard-conversation.js:879-886`).
- Inserting an unkeyed `<div class="date-separator">` directly inside `.centries` would break delta reconciliation and virtualization spacers.
- Copy is bubble-local: `entryText` fetches stored entry blocks and selects the bubble index (`assets/dashboard-conv-navigation.js:354-384`); this site does not establish an export contract. Localized formatting uses cached `wsDtf` (`assets/dashboard-time-format.js:1-25`), whose current kinds provide weekday-only or date/time output, not a date-only year/month/day/weekday label.
- Range spacers retain per-row timestamps in `wsRange.items`; spacer DOM `data-at` is only the first item timestamp (`assets/dashboard-conversation.js:718-745`). Residency records row height plus margins before eviction and restores cached HTML or requests cold history (`assets/dashboard-conversation.js:914-980`).

## Decisions

- **Show quiet horizontal date separators above the first visible date group and on every local calendar date change (`(6230)=a` with Owner styling directive):**
  - Display a single-line date separator both above the first visible date-bearing message in the timeline and whenever the local calendar date changes between consecutive date-bearing messages.
  - **Visual style (Owner 2026-12-20 explicit directive):** Quiet horizontal hairline + centered muted date text only (**no pill/capsule background or border**), with **generous top and bottom vertical margins** so day transitions breathe cleanly and remain visually distinct from compaction capsules (`.sysline.boundary-badge.compaction` in `assets/dashboard-conv-trace.css:243-290`).
  - *Rejected:* `(b)` date-change-only (omitting the first visible date header); `(c)` literal vertical timeline bar or deferring; pill/capsule badge styling (explicitly rejected by Owner in `(6230)`).
- **Row-owned separator preserving `.centries` keyed-row & virtualization invariants:**
  - Never insert unkeyed direct children into `#r-entries .centries`. Attach the date separator to the keyed `[data-entry]` row starting each local calendar day (as a row-owned header/decoration excluded from bubble-local copy/export text and compaction/system-line selectors).
  - Recompute adjacent date boundaries deterministically across all timeline mutation paths: initial render, SSE `mergeEntriesRegion`, older-history pagination prepend (`/history` via `dashboard-conv-navigation.js:428-497`), live midnight rollover on newly appended entries, and virtualization eviction/restoration around spacers.
  - Rows lacking a usable timestamp (missing/empty `data-at` and zero/missing `<time data-ms>`) do not break the running date state and do not trigger duplicate separators.
- **Frontend-only feature scope & localized client date formatting:**
  - Format the date label client-side in the viewer's local timezone using existing `wsDtf` (`assets/dashboard-time-format.js:1-24`, e.g., localized year/month/day/weekday such as `2026년 12월 20일 (일)` in `ko` and equivalent in `en`/other locales).
  - Keep behavior in dashboard frontend code and tests. New pure logic follows TypeScript authoring; minimal Go generated-asset loading integration is permitted when required, without backend data/schema, template-data, or `wsi18n` changes. Such loading integration requires rebuilding Go before live verification.
- **Compatibility tier: T0 transparent:** Frontend behavior and optional generated-asset loading integration; no existing API, storage, MCP tool, `/mcp` hello, or manifest contract changes. Existing clients and binaries keep reading the same entry payloads.
- **(6231) TypeScript authoring and minimal generated-asset loading integration [announced, auto-confirmed]:** New pure date-boundary logic belongs under `agents-plugin-tool/frontend/src/`; retain lifecycle/DOM adapters in the existing classic scripts. This refines the draft's assets-only file restriction to obey `frontend-authoring.md`, Section 2 (new pure logic must use TypeScript). Existing precedent: `frontend/build.mjs:453-461`, `internal/wsdashboard/pages.go:82`, `conv_motion_core_asset.go:3-10`, and `assets/dashboard-conv-motion.js:19` load `WsConvMotionCore` before its classic adapter. Keep the helper available before initial hydration; no asynchronous first-render race. Extend cached `wsDtf` with a date-only kind using numeric year/day, long month, and short weekday, without an explicit timezone override. Rejected: new pure logic in legacy JavaScript contrary to the convention; migrating unrelated classic scripts; backend timestamp/schema changes.
- **(6232) Eligible resident rows own visible date headers [announced, auto-confirmed]:** Per Owner `(6230)`, the first rendered, non-hidden, timestamp-bearing message row receives a header even if an earlier same-day row is evicted. Spacers and hidden rows receive no visible header. Subsequent eligible resident rows receive a header when their local date differs from the previous eligible resident row. Plain viewport scrolling does not relocate a header. Preserve logical timestamps and measured separator space in scalar residency metadata; a spacer's first-item `data-at` must neither stand in for its whole range nor suppress the first resident header. Rejected: counting a spacer or hidden row as the visible first message, which would omit the confirmed first visible date label.
- **(6233) Expose date text to assistive technology [technical, auto-confirmed]:** Ordinary readable date text with non-selectable decorative hairlines over hiding the entire separator with `aria-hidden` — the day boundary conveys useful chronology and should be available to screenreader users. Keep hairlines presentational, the text outside bubble content, and the header outside compaction/system-line selectors. Rejected: hiding the meaningful date label from assistive technology.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **No `.centries` keyed-row regression:** Preserve `entry_rows.go`, `entryInputFull`, `entryKeys`, `#entry=` anchor scrolling (`ConvoScroll`), bubble-local copy/export, and virtualization spacer height accounting.
- **Tonal visual consistency (`dashboard-style.md`):** Use existing semantic CSS color/border/typography tokens; no pill/capsule chrome on date separators; ensure generous top/bottom vertical spacing.

## Prior Decisions

- a6b01d8433 (2026-12-16, commit): "convoResidencyRead now snapshots whether a selection is open in the read pass" — bearing: constrains
- 651974ae23 (2026-12-13, commit): "keep ONLY conversation messages and inline whiteboard update cards flush left" — bearing: constrains
- 316721a11b (2026-11-29, commit): "wsDtf now returns a wrapper whose format() answers \"\" for non-finite or out-of-range ms and catches the RangeError" — bearing: constrains
- 961c8e3bf1a243b602e9c541b101747a6df8ea26 (2026-11-15, commit): "Concatenate contiguous JavaScript source fragments without separators into the original single IIFE" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | TypeScript helper, classic conversation/formatting adapters, CSS, tests, and minimal generated-asset loading integration if needed |
| scope.surface | internal | Dashboard timeline DOM and classic-script helpers; no new API planned |
| scope.new_public_symbol | no | No exported API symbol planned |
| scope.new_type_contract | no | No shared type or signature change planned |
| scope.test_surface | existing | TypeScript unit tests and existing conversation VM tests; conversation_flat_test.go; frontend/package.json verify script |
| complexity.reuse_points | confirmed | wsDtf cache, mergeEntries, fetchHistoryPage, wsRange.items and residency lifecycle |
| complexity.side_effect_risk | moderate | Added row chrome changes measured heights and residency node accounting |
| risk.correctness | high | Date boundaries must survive prepend, replacement, eviction, restore and invalid timestamps |
| risk.fit | moderate | Resident-row semantics are settled in (6232); row shapes must support quiet full-width styling |
| risk.test | moderate | Lifecycle cases require DOM and virtualization coverage beyond formatter tests |
| risk.security_or_contract | moderate | Keyed-row parser and bubble-copy contracts must remain valid; no API or storage change planned |

## Phases

### Phase 1: Implement row-owned quiet horizontal date separators across chat timeline lifecycle

1. **Date-boundary reconciliation helper (new pure logic under `agents-plugin-tool/frontend/src/`, with adapters in `assets/dashboard-conversation.js` and `dashboard-time-format.js`):**
   - Extract each keyed `[data-entry]` row's local calendar day (`YYYY-MM-DD` in local timezone) from `data-at` (falling back to `<time data-ms>` if needed; skipping rows without a valid timestamp without resetting the previous day).
   - Attach/update/remove a row-owned quiet date separator using eligible resident-row adjacency from (6232). Preserve the first resident header and visible day changes across virtualized ranges; use `wsRange.items` for logical timestamps and height accounting without inserting header DOM into spacers. Reconcile after eviction as well as restoration, retaining separator height in row/spacer accounting and preserving the reading anchor.
   - Format the label via cached `wsDtf` (`Intl.DateTimeFormat(wsI18n.lang, ...)`; current options include time or weekday only, so date-only options need extending, `assets/dashboard-time-format.js#L14-L25`) and invoke the boundary sync after initial hydration, SSE `mergeEntriesRegion`, older-history prepend (`dashboard-conv-navigation.js:463-497`), and virtualization restore.
   - Keep date text accessible and hairlines presentational per (6233); make separator chrome non-selectable and exclude it from bubble-local copy/export content and `.sysline.boundary-badge.compaction` selectors. Export exclusion is an acceptance invariant, not a claim that the cited copy implementation establishes existing export behavior.
   - Apply header DOM changes in the scheduler write phase; share existing read-phase geometry snapshots and avoid new layout reads in write callbacks. Patch only affected rows/adjacencies on updates, retain bounded scalar metadata rather than detached header DOM, and introduce no periodic midnight timer (new appended entries trigger rollover).
2. **Quiet hairline + text CSS styling (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css`):**
   - Style the date separator as a full-width subtle horizontal hairline split around quiet muted centered date text — no capsule background or pill border — with generous top and bottom vertical margin using existing dashboard CSS tokens (`dashboard-style.md`).
   - Verify layout alignment on both narrow and wide chat panes and confirm no clipping behind rails or bubbles.
3. **Tests & verification:**
   - Add frontend unit tests covering:
     - First visible date-bearing row receives a date separator; same-day consecutive rows do not.
     - Multi-day rows (e.g., Dec 12, Dec 13, Dec 20) render one separator per day transition.
     - Older-history prepend: prepending same-day older messages shifts the separator cleanly from the old first row to the new earliest row of that day (no duplicate header); prepending an earlier day keeps both day headers cleanly.
     - Live midnight rollover: appending a next-day entry adds the new date separator.
     - Timestamp-less rows (no `data-at` / zero `data-ms`) neither emit separators nor reset day continuity.
     - Hidden rows and spacers never emit visible separators; eviction of the first same-day row transfers the first resident header without loss/duplication, including multi-day and timestamp-less spacer contents. Restoration and same-key replacement preserve accurate boundaries, separator height accounting, and the reading anchor; `.centries` direct children remain exclusively `[data-entry]` rows.
     - Invalid timestamps fail safely; local dates around UTC midnight and DST, at least Korean and English date-only formatting, accessible date text, and copy exclusion remain correct.
   - Run the frontend build and `npm run --prefix frontend verify`, generated package asset parity (`python3 scripts/generate-package-assets.py`), and targeted `wsdashboard` conversation/flat-row tests (`conversation_flat_test.go`, including `TestFlatChronologicalStream` and `TestFlatFooterTokensAnchorsAndCache`) from `agents-plugin-tool/` via `ws/exec.locked` or narrow unlocked execution as appropriate. `verify` includes TypeScript, unit/Node suites, and source/testwait contracts; run remaining `TestPostWriteRead|TestParse` frontendcontract checks when touched, without duplicating the same gates.
   - In the implementation worktree, perform the required live-source visual peek/look gate per `live-ui-workflow.md`, rebuilding Go first if loading integration changes. Record narrow/wide and light/dark captures checking hairline-only chrome, generous vertical spacing, and separation from compaction capsules. No visual reference artifact was approved for this ticket; use Owner (6230)'s explicit styling criteria. Record unrun optional broad browser suites under `omitted:`; do not claim them as passed.

### Result (f21b3df22ad4) - 2026-12-20

Landed row-owned quiet date separators for `#r-entries .centries` in `a4f8cf6afe` with Round 1 review repairs in `f21b3df22ad4`. Added the pure TypeScript planner `agents-plugin-tool/frontend/src/conv-date-separator.ts` compiled to `conv-date-separator-classic.mjs` (loaded before `dashboard-conversation.js` via `pages.go`, `build.mjs`, and `conv_date_separator_asset.go`), classic adapter logic in `assets/dashboard-conversation.js`, localized date-only `wsDtf("d")` in `assets/dashboard-time-format.js`, and quiet hairline CSS in `assets/dashboard-conversation.css` (full-width centered muted label, aria-hidden rules, generous 22px/14px margins, no pill chrome; closed `<details>` rows keep the header visible; cardref/d-pdeny card cells wrap beneath the header in `.conv-date-body`). Invalid/timestamp-less, hidden, and spacer rows neither emit nor reset continuity; no midnight timer; scalar spacer metadata carries timestamps and separator height; separator chrome stays outside bubble copy and compaction selectors.

Verification: `npm run --prefix frontend verify` passed (TypeScript, Node suites including the 9-case conversation-date-separator VM suite, frontendcontract source and testwait guards); `python3 scripts/generate-package-assets.py` parity passed; `go test -count=1 -run 'TestFlatChronologicalStream|TestFlatFooterTokensAnchorsAndCache' ./internal/wsdashboard` passed; isolated Playwright headless Chromium harness (production CSS order; live daemon/live-source untouched per operational constraint) passed style/accessibility assertions and captured narrow/wide light/dark images `date-sep-{narrow,wide}-{light,dark}.png`. No approved visual reference artifact exists; broad optional browser suites were not run.

Review: full partitioned two-round review over `d32bfd68755d..f21b3df22ad4`. Round 1 Important findings (cold/missing cache restore, O(N) spacer scan, d-pdeny header chrome) fixed in `f21b3df22ad4`. Round 2 fit/test/performance clean (fit and test also re-reviewed at large tier). Round 2 correctness left one Important unresolved: under byte-cache pressure a planned restore key trimmed during write eviction (`dashboard-conversation.js:1204`) can still suppress the first resident header (`cd209288-01-findings.md`), a partial remnant of the Round 1 correctness finding. No Critical findings or escalation signals.
