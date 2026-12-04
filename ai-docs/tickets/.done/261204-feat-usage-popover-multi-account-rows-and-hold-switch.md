---
title: "플랜 사용량 팝오버 하네스별 다중 계정 행 구조 및 0.75초 홀드 전환"
related:
  261204-feat-usage-popover-compact-layout-and-spacing-polish: prerequisite (done) - compact 1000×620 popover frame, Group ①/② bottom split, .up-sess Column 2 promotion, and 40,960 B file-size guard
  261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview: prerequisite (done) - unified 5H/7D SVG charts, per-slot snapshot cache, and /rail/usage?history=1 slotPreviews contract
  261129-feat-ws-pi-rpc-account-ui-and-pty-login: related (done) - Pi (pi-rpc) non-quota Group ① row without data-k so hover/click never dims quota charts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0907d844bd6c3f06
sage-review-completeness-reviewed: 0907d844bd6c3f06
completed: 2026-12-05
---

# Plan Usage Popover: Unified Harness-to-Account Multi-Row Hierarchy and 0.75s Hold-to-Switch

## Background

In the current Plan Usage popover (`agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js`, `usage.css`), multi-account harnesses render a single row per harness (`.up-hr`) with inline click-to-switch account pills (`.up-slots` / `.up-sp`) next to the harness name, showing only the active account's `5H` / `7D` metrics at rest. Comparing inactive accounts' usage requires hovering one pill at a time, Antigravity's inactive slots carry no `slotPreviews` payload in `/rail/usage?history=1` (`usage-popover-slots.js:26`, `plan_usage.go:949-1015`), and inline click pills share horizontal header space with the harness name and risk accidental one-click account switches.

The owner approved an interactive mockup (`ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/index.html`) replacing inline slot pills with a unified `Harness -> Account -> Usage` row tree and a deliberate `0.75s` (`750ms`) press-and-hold switch gesture, along with a mandatory live-implementation layout fix caught from a mockup screenshot where inline hold hints squished `work@company.com` down to `wo...`.

## Decisions

### 1. Unified Harness → Account → Usage Row Hierarchy (`(2274)=ok`)

Replace inline `.up-slots` account-switcher pills in Group ① (`buildSlotPills` in `usage-popover-slots.js`) with a tree layout that collapses cleanly for single-account harnesses and expands per account when 2+ slots exist (while retaining `.up-sp` pills inside the separate `.up-sess` Active Sessions drawer):

- **Single-account collapse (1 slot, single usage line — Claude, Codex, Pi):** Collapses into **1 compact row** (`.up-hr`: harness badge + harness name + `5H`/`7D` cells, or Pi non-quota note + `Manage accounts` link), preserving existing single-account density.
- **Multi-account harness (2+ slots — Claude, Codex, Pi):**
  - **Row 1 (fixed harness header, `.up-hg-h`):** Harness badge + harness name + optional compact slot count pill (NO inline account-switcher pills beside the harness name).
  - **Rows 2..N+1 (1 `.up-acct-row` per account under `.up-hg-kids`):** Indented beneath the harness vertical accent rail/tree line (`.up-hg::before` + `.up-hg-kids`). Each account row displays an active status dot (`.up-acct-dot`) + account/slot label (`.up-acct-name`) + active badge (on the active slot only) + that account's own `5H` & `7D` metric bars/deltas/reset timestamps (or Pi's non-quota text without `data-k`). Thus 2 accounts = 3 rows total (1 header + 2 account rows).
- **Antigravity (`agy` — multiple usage buckets per account: `Gemini Models` + `Claude / GPT`):**
  - **1 account:** Antigravity header (`.up-hg-h` with `Single account` pill or auth CTA) + its bucket rows (`.up-hr` for `gemini` / `claude_gpt`, or bare fallback row), no switching gesture.
  - **2+ accounts:** Antigravity header + one grouped **multi-row account block** (`.up-ag-acct-block`) per account, visually binding the account header (`.up-ag-acct-hd`: dot + account label + active badge) and its bucket sub-rows (`.up-ag-acct-subrows` containing `.up-ag-subrow` per bucket) into one cohesive container. For an unprobed inactive Antigravity account with no cached groups, collapse its body to a single compact unprobed status line inside the block rather than duplicating two identical unprobed rows.

```text
Single-account harness (1 slot):
  [Cl] Claude                              5H  44% +12% ↻ 3h 35m   7D  61% +8% ↻ Sun 14:00

Multi-account harness (2+ slots, e.g. Claude 2 slots = 3 rows):
  ┃ [Cl] Claude   [2 accounts]
  ┃ ├─ ● default        [Active]           5H  44% +12% ↻ 3h 35m   7D  61% +8% ↻ Sun 14:00
  ┃ └─ ○ work@company.com                  5H  18% -10% ↻ 4h 02m   7D  35% -5% ↻ Tue 09:00

Multi-account Antigravity (2+ slots):
  ┃ [Ag] Antigravity   [2 accounts · 2 buckets]
  ┃ ├─ ┌ ● default [Active] ──────────────────────────────────────────────────────────────┐
  ┃ │  │ [Ag·G] Gemini                     5H  26%  -2% ↻ 3h 16m   7D  48% -1% ↻ Mon 11:00│
  ┃ │  │ [Ag·C] Claude / GPT               5H  64% +18% ↻ 2h 54m   7D  73% +9% ↻ Mon 05:00│
  ┃ │  └──────────────────────────────────────────────────────────────────────────────────┘
  ┃ └─ ┌ ○ work@company.com  (hold anywhere on block 0.75s to switch) ────────────────────┐
  ┃    │ (if cached)   [Ag·G] ... / [Ag·C] ...                                            │
  ┃    │ (if unprobed) Unprobed · refreshes on switch                                     │
  ┃    └──────────────────────────────────────────────────────────────────────────────────┘
```

- *Rejected:* Keeping inline `.up-slots` pills beside harness names (cannot display inactive quotas side-by-side at rest and crowds the label column); always expanding single-account harnesses into 2 rows (wastes vertical space inside the `1000×620` compact popover).

### 2. 0.75-Second Press-and-Hold Account Switching (`750ms`, `(2274)=ok`)

- Replace click-to-switch pills on Group ① harnesses with **750ms press-and-hold directly on the inactive account row/block** (`data-hold-target="true"`, `role="button"`, `tabindex="0"`):
  - **Triggers:** Primary pointer (`pointerdown` with `button === 0`, ignoring clicks on nested `<a>`/`<button>`) or keyboard (`keydown` `Space`/`Enter` with `!e.repeat` and no modifier keys).
  - **Visual progress:** Driven via `requestAnimationFrame` updating `--hold-p` (`0..1`) on a compositor-only background progress wash (`.up-hold-wash`) and bottom edge progress bar (`.up-hold-bar`) using `transform: scaleX(var(--hold-p, 0))` (plus `@media (prefers-reduced-motion: reduce)` fallback).
  - **Completion (`>= 750ms`):** Auto-confirms at `750ms` and triggers `switchHarnessSlot(harness, slot.id)` -> `POST /api/account/slots/switch` with `{ harness, slot_id }` (unchanged backend contract).
  - **Clean cancellation:** Cancels immediately and resets `--hold-p` on early `pointerup`, `pointermove` leaving the target's bounding rect, `pointercancel`, `keyup`, `Escape` (hooking into `usage-popover.js`'s `back()` callback because `dashboard-rail-popovers.js:1756-1762` intercepts `Escape` in capture phase and closes the popover unless `back()` returns truthy), or `window` `blur`. Delegated click locking (`usage-popover.js:642-654`) must ignore clicks inside `[data-hold-target="true"]` so short taps never toggle or unlock chart focus.
  - **Antigravity unified multi-row hitbox:** Pressing and holding **anywhere** on an inactive Antigravity account's `.up-ag-acct-block` (header or any bucket sub-row) fills the 750ms progress wash across the entire multi-row block and switches to that account.
  - **Short click/tap (`< 750ms`):** Does NOT trigger a slot switch; displays a gentle non-layout-shifting micro-hint (e.g., `"Hold 0.75s to switch account"`, auto-cleared after ~2.2s).
- *Rejected:* Immediate single-click switching on full account rows (too easy to mis-click while hovering rows to inspect charts); adding a separate small "Switch" button inside each row (adds horizontal clutter and defeats whole-row/block ergonomics).

### 3. Mandatory Live-Implementation Fix — Zero Account-Name Clipping (`(2274)=ok` screenshot constraint)

In the mockup (`ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/app.js#L746-L770`, `L1030-L1034`, `styles.css#L1189-L1255`), `.up-acct-status-inline` appended `.up-hold-idle` (`0.75초 길게 눌러 전환`), `.up-hold-ind`, and `.up-hold-hint` as inline flex children inside `.up-acct-id` / `.up-ag-acct-hd`. Even at `opacity: 0`, those hidden inline elements consumed horizontal flex width and squished `work@company.com` down to `wo...` in the owner's mockup screenshot.

- **Hard constraint:** NEVER render hold-hint, idle-affordance, or hold-progress text inline inside the account-label flex column (`.up-acct-id` or `.up-ag-acct-hd`)!
  - `.up-acct-id` / `.up-ag-acct-hd` contains **only**: status dot (`.up-acct-dot`), account label (`.up-acct-name`), and (for the active slot only) the compact active pill (`.up-acct-badge.active`).
  - **Split-aware layout with zero clipping for BOTH account names and `5H`/`7D` metrics:** Live `syncWerkSlimLayout` (`usage-popover.js:144-174`) sets `data-split="2"` (`1.08fr / 0.92fr`, `usage.css:308`) whenever `.up-sess` or Group ② is visible (always true in multi-account setups), giving `.up-col1` ~518px at `1000px` popover width (~464px inner row width after tightened `.up-hg-kids` indentation).
    - In `data-split="1"` (single-column full-width popover), `.up-acct-row` uses a 3-column grid (`minmax(190px, 1.46fr) minmax(0, 0.96fr) minmax(0, 1.08fr)`) so email labels and `5H`/`7D` fit side-by-side untruncated.
    - In `data-split="2"` AND at `@container usage-pop (max-width: 559px)` (matching `.up-hr` stacking in `usage-werk.css:134-137`), `.up-acct-row` stacks cleanly into two compact internal lines (`grid-template-columns: minmax(0, 1fr) minmax(0, 1fr)` with `.up-acct-id` spanning `grid-column: 1 / -1` above side-by-side `5H`/`7D` cells), giving long email labels (`work@company.com`, `alt-dev@gmail.com`) + `[Active]` badge the full column width while giving each `5H`/`7D` cell ~228px so `.up-nc-r` reset timestamps never clip.
    - For `.up-ag-subrow`, the account email already spans full width in `.up-ag-acct-hd` above the sub-rows, so `.up-ag-subrow` only needs a compact bucket label column (`minmax(96px, 0.85fr) minmax(0, 1fr) minmax(0, 1.05fr)` in `data-split="2"`, `minmax(120px, 1.1fr) minmax(0, 1fr) minmax(0, 1.08fr)` in `data-split="1"`, stacking at `@container usage-pop (max-width: 559px)` matching `.up-hr`).
    - *Rejected:* Hardcoding a `minmax(200px, 1.46fr)` 3-column floor across `data-split="2"` and `.up-ag-subrow` (leaves only ~101–117px per `5H`/`7D` cell inside ~518px `.up-col1` and clips `.up-nc-r` reset timestamps).
  - Place any hold-progress readout and short-tap micro-hint in a **non-layout-shifting surface** — specifically a `position: absolute` floating overlay badge on the row/block (taking `0px` of flex/grid flow) and/or the Group ① header right-side hint slot (`.up-grp-tip`) / toast/banner — so account labels never shrink or jump when hovering, tapping, or holding.

### 4. Backend Inactive-Slot Usage Data Policy (`(2275)=a` — Cache-First + Unprobed Fallback)

- **Chosen:** Cache-first + unprobed fallback. Preserve the existing invariant (`plan_usage_slots_test.go`, `TestPlanUsageSlotPreviewsAPIExpiredAndZeroProbe`) that inactive slots are **never** background-probed and `slotPreviews` performs zero disk reads or network calls.
- Extend `planUsageStore.slotPreviews(now)` (`plan_usage.go:949-1015`) so Antigravity's existing in-memory per-slot cached groups (`s.agySlotGroups`, `plan_usage.go:119` & `plan_usage_agy.go:169-179,266-276,478`) are also projected for every non-active Antigravity slot that has at least one live (`!expired`) window across `"gemini"` or `"claude_gpt"`, using history samples from `s.agyHist` (for `"default"` keeping `SlotID == ""` via `unstampedSampleFitsSlot("agy", slotID)` at `plan_usage_agy.go:47-52`; for named slots keeping `SlotID == slotID`).
- When an inactive slot (Claude, Codex, or Antigravity) has no cached snapshot yet or all cached windows have expired, omit it from `slotPreviews` (or report no live groups); the frontend renders the clean unprobed fallback (`"Unprobed · refreshes on switch"` / localized `js.usage.preview_no_cache` across all 11 locales).
- *Rejected:* Background periodic probing of inactive slots (external API churn, token refresh contention, rate-limit exposure, and violates `plan_usage_slots_test.go`).

### 5. Compatibility Tier: `T0 transparent` (Additive Only, Patch-Safe)

Wire shape for `/rail/usage?history=1` `slotPreviews` (additive `Groups` field on `planUsageSlotPreview`):

```json
{
  "slotPreviews": {
    "claude": {
      "work": { "asOf": 1764800000000, "windows": [...], "samples": [...] }
    },
    "agy": {
      "work": {
        "asOf": 1764800000000,
        "groups": {
          "gemini": { "asOf": 1764800000000, "windows": [...], "samples": [...] },
          "claude_gpt": { "asOf": 1764800000000, "windows": [...], "samples": [...] }
        }
      }
    }
  }
}
```

- **Source-backed T0 proof (`ai-docs/manuals/release-compatibility.md`):**
  - **Backend writer -> older browser client:** `planUsageSlotPreview` (`plan_usage.go:62-66`) adds `Groups map[string]planUsageSlotPreview `json:"groups,omitempty"``, and `Windows`/`Samples` become `omitempty` so `agy` container entries omit empty top-level arrays (note: for Claude/Codex cached slots with zero projected samples, `omitempty` omits empty `"samples":[]`, which is strictly T0-safe because `usage-charts.js:106` handles absent `rec.samples` via `Array.isArray(rec.samples) ? rec.samples : []`). `slotPreviews` is emitted only when `history=1` (`plan_usage.go:1046,1054-1056`). An older browser JS bundle (`usage-charts.js:96-112`) reads `rec = data.slotPreviews[def.harness][slotId]` and immediately returns `null` when `!rec || !Array.isArray(rec.windows)` (`usage-charts.js:101-102`), while `inactiveSlotsList()` (`usage-charts.js:115-119`) skips `if (def.group) return;` and older `usage-popover-slots.js:26` guards `harness !== "agy"`. Thus an older client ignores `slotPreviews.agy` cleanly with zero errors.
  - **Persisted storage unchanged:** `s.agySlotGroups` (`plan_usage.go:119`, `plan_usage_agy.go:169-179,266-276,478`) is strictly in-memory; `saveAgyLocked()` (`plan_usage_agy.go:319-346`) persists only the default account's groups to `plan-usage-agy.json` / `wsmeta.UsageSourceAgy`, gated by `DefaultAccountSlotID`, with zero schema changes (agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go#L319-L346); `plan-usage.json` / `wsmeta.UsageSourcePlan` (`plan_usage.go:469-504,581-606`) and `plan-usage-agy-history.json` (`plan_usage_history.go:32-41`, `planUsageSample.SlotID` `json:"slotId,omitempty"`) keep their exact persisted shapes.
  - **No MCP / `/mcp` hello / tracker / config schema changes:** Patch-safe `T0`.

### 6. Chart Hover Cross-Highlighting & Non-Quota Pi Invariant

- **Active & cached inactive rows:** Hovering an active account row (or AgY active bucket sub-row) highlights that harness/group's active curve on the `5H` and `7D` charts (`setFocus`); hovering an inactive cached account row (or AgY inactive bucket sub-row / block) previews its dashed curve, aged preview pin, and callout on the `5H` and `7D` charts (`setPreview`) with zero HTTP requests and zero SVG DOM re-renders (`applyVisualState` toggling CSS classes/`hidden` only). Hovering an entire inactive Antigravity block previews both `gemini` and `claude_gpt` cached curves (showing a single callout or non-overlapping callouts).
- **Non-quota Pi (`pi-rpc`) invariant:** Multi-account `pi-rpc` header/account rows MUST omit `data-k` and MUST NOT trigger `setFocus` or `setPreview` dimming on Claude/Codex/Antigravity quota charts (`NON_QUOTA_DEFS` guard in `usage-charts.js:638-646`, per `261129-feat-ws-pi-rpc-account-ui-and-pty-login`).

### 7. Localization Across All 11 Locale Tables (`wsi18n`)

- Add new `js.usage.*` keys for multi-account tree counts, active badge, hold-to-switch affordance/hint/progress, and update `js.usage.preview_no_cache` (`"Unprobed · refreshes on switch"` / `"미조회 · 전환 시 갱신"`) across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- Reuse or remove any retired keys (`js.usage.slot_active_tip`, `js.usage.slot_switch_tip` if no longer referenced after `buildSlotPills` retirement) across all 11 tables so `TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`, and `TestOtherTablesHoldOnlyEnglishKeysAndNames` remain passing.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Approved visual reference & deliberate live deltas:**
  - Reference: `ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/index.html` (siblings: `styles.css`, `app.js`, `mock-api.js`).
  - **Mandatory delta 1 (owner screenshot fix + live `data-split="2"` balance):** Unlike mockup `app.js#L746-L770`, never place hold hints or progress indicators inside `.up-acct-id` / `.up-ag-acct-hd` flex flow; use split-aware tracks (`data-split="1"` 3-column vs `data-split="2"` & `max-width: 559px` 2-line `.up-acct-row` stacking, plus compact bucket column on `.up-ag-subrow`) and non-layout-shifting overlay hint/progress surfaces so BOTH long email labels (`work@company.com`) AND `5H`/`7D` `.up-nc-r` reset timestamps never clip.
  - **Mandatory delta 2 (render-perf guard):** Unlike mockup `styles.css#L1021,L1154,L1296` (which uses `.12s` and `.15s` transitions), `usage.css` MUST NOT declare `.12s` OR `.15s` transitions (`/\.(12|15)s\b/`, asserted by `usage-render-perf.test.js:578`), MUST NOT declare `transition:` on `.up-hr`, `.up-as-opt`, `.up-ibtn`, `.up-sp`, `.up-cbtn` (`usage-render-perf.test.js#L439-L447`), and MUST NOT use `:has(` (`usage-slots.test.js#L545`). Hold animation uses compositor `transform: scaleX(var(--hold-p, 0))` and `opacity` only, with `requestAnimationFrame` cleanly cancelled when idle, cancelled, or closed.
  - **Mandatory delta 3 (AgY unprobed collapse):** For an unprobed inactive Antigravity slot with no cached groups, render one compact unprobed row/notice inside `.up-ag-acct-block` rather than repeating two identical unprobed bucket lines (`app.js#L1131-L1143`).
- **40,960 B file-size guard & frozen files:**
  - `usage-werk.js` (61,754 B) MUST NOT be edited. `.gitattributes` MUST NOT be edited. All edited files must use LF-only line endings.
  - `usage-charts.js` is currently **39,533 B** (`1,427 B` headroom under `40,960 B`!). Keep changes to `usage-charts.js` minimal (strictly `< 40,960 B`), placing row/block/hold helpers in `usage-popover-slots.js` (currently `17,978 B`, `22,982 B` headroom) and `usage-popover.js` (`33,187 B`), and verifying `pages.go` script order (`usage-werk.js` -> `usage-popover-slots.js` -> `usage-popover.js`, asserted by `usage-slots.test.js:368-379`).
  - Current baseline byte sizes of remaining target files: `usage.js` (`33,699 B`), `usage.css` (`28,494 B`), `plan_usage.go` (`34,741 B`), `plan_usage_agy.go` (`28,443 B`) — every modified file must stay strictly `< 40,960 B`.
- **CSS class isolation & shell compatibility:**
  - Prefix all new CSS classes with `.up-` (e.g., `.up-acct-row`, `.up-ag-acct-block`, `.up-ag-subrow`, `.up-hold-wash`, `.up-hold-bar`) so `TestCSSClassesDoNotCollideAcrossModules` (`css_collision_test.go`) stays clean.
  - Preserve `.shell-bottom .usage-toggle`, `.shell-bottom.bu .usage-toggle`, `.dwrap > .top.tu .tcen > .usage-toggle`, and `.up-sess` drawer `.up-sp` pill styles.
- **Zero background probing & zero hover I/O (`performance.md`, `testing.md`):**
  - `slotPreviews` must perform zero file reads and zero external probes (`plan_usage_slots_test.go`); hovering account rows/blocks performs zero `fetch()` calls and zero SVG DOM rebuilds (`usage-render-perf.test.js`); Go tests use event-driven synchronization or fake clocks, never raw `time.Sleep` (`testing.md`).

## Prior Art

- `ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/` (`index.html`, `styles.css`, `app.js`, `mock-api.js`) — approved multi-account tree and `750ms` hold-to-switch interaction model.
- `agents-plugin-tool/internal/wsdashboard/plan_usage.go` (`planUsageSlotPreview`, `slotPreviews`, `invalidateSlots`) and `plan_usage_agy.go` (`agySlotGroups`, `syncAgySlotLocked`, `unstampedSampleFitsSlot`, `agyQuotaResetAtForSlotLocked`) — existing in-memory per-slot cache and AgY slot isolation.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js`, `usage-charts.js`, `usage-popover.js` — existing pre-built preview SVG layers (`.up-pser`, `.up-ppin`, `.up-pgl`, `.up-pcallout`, `.up-nocache-callout`) and compositor-only `applyVisualState()`.

## Prior Decisions

- 261204-feat-usage-popover-compact-layout-and-spacing-polish (2026-12-04, commit cffad0fdb): "261204-feat-usage-popover-compact-layout-and-spacing-polish" — bearing: constrains
- 01f408eee (2026-12-04, commit): "Further browser harness diagnosis and verification remain unfinished." — bearing: constrains
- 261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview (2026-11-28, commit 52dda28e9): "slotPreviews is additive on ?history=1 only" — bearing: constrains
- d35da3755 (2026-11-28, commit): "clear previewState in drawPopover before rebuilding pill DOM nodes" — bearing: supports
- a7d3b91d8 (2026-11-28, commit): "Updated all 11 wsi18n locale tables with 100% key and placeholder parity" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/plan_usage.go, assets/usage-popover-slots.js, assets/usage-charts.js, assets/usage.css, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | /rail/usage?history=1 JSON response connects wsdashboard Go and browser code; wsi18n translations also change |
| scope.new_public_symbol | yes | Groups exported field proposed on unexported planUsageSlotPreview; plan_usage.go#L62-L66 currently has AsOf, Windows, Samples |
| scope.new_type_contract | yes | Proposed groups map in slotPreviews.agy entries on /rail/usage?history=1 |
| scope.test_surface | existing | plan_usage_slots_test.go, plan_usage_agy_slots_test.go, plan_usage_compat_test.go, usage-slots.test.js, usage-render-perf.test.js, testdata/usage-popover.browser.cjs |
| complexity.reuse_points | confirmed | Read slotPreviews (plan_usage.go#L949-L1015), agySlotGroups (plan_usage.go#L119), unstampedSampleFitsSlot (plan_usage_agy.go#L47-L52), previewSeries (assets/usage-charts.js#L100-L112), buildSlotPills (assets/usage-popover-slots.js#L2-L34) |
| complexity.side_effect_risk | moderate | Account switching sends a state-changing request; hold timers and listeners need cancellation on redraw and close |
| risk.correctness | moderate | Default and named AgY histories must remain isolated; early release and cancellation must prevent unintended switches |
| risk.fit | moderate | Chart asset is 39,533 bytes with 1,427 bytes to the limit; additional rows must fit the compact frame |
| risk.test | high | Existing Group 1 pill selectors must change across unit and browser fixtures; earlier browser verification reported incomplete |
| risk.security_or_contract | moderate | Additive nested JSON contract needs older-client handling and slot-isolation verification; previewSeries currently rejects records without windows |

## Phases

Two sequential phases: Phase 1 extends the Go `/rail/usage?history=1` `slotPreviews` contract for Antigravity (`agySlotGroups`), and Phase 2 implements the unified multi-account row hierarchy, `750ms` press-and-hold switch, zero-clipping layout, chart preview integration, 11-locale i18n updates, and side-by-side Chromium visual verification on top of Phase 1's payload.

### Phase 1: Antigravity `slotPreviews` Extension and T0 Compatibility Tests

1. **Extend `planUsageSlotPreview` and `slotPreviews(now)` (`plan_usage.go`, `plan_usage_agy.go`):**
   - Add `Groups map[string]planUsageSlotPreview `json:"groups,omitempty"`` to `planUsageSlotPreview` (`plan_usage.go:62-66`) and mark `Windows`/`Samples` `omitempty` so `agy` slot preview containers omit empty top-level arrays (omitting empty `"samples":[]` on Claude/Codex when zero samples project is T0-safe per Decisions §5).
   - Widen the early return at `plan_usage.go:955` from `len(s.slotSnapshots) == 0` to `len(s.slotSnapshots) == 0 && len(s.agySlotGroups) == 0` so Antigravity-only multi-account setups emit `slotPreviews["agy"]`.
   - In `slotPreviews(now)` (`plan_usage.go:949-1015`), iterate `s.agySlotGroups` (with helper in `plan_usage_agy.go`) for every non-active Antigravity slot ID (`slotID != s.agySlotKeyLocked()`, normalizing `""` to `"default"` rather than calling `activeSlotForHarnessLocked("agy")`). Do **not** call `s.accountSlots` while holding `s.mu` (`plan_usage_agy.go:218-220` lock-order rule and zero-disk-read invariant: `AccountSlotRegistry.Slots()` can call `loadLocked(false)`); rely on `invalidateSlots()` -> `pruneAgySlotsLocked()` (matching `s.slotSnapshots`). Filter each group's windows via `currentUsage(g, now)`; drop groups with zero live windows, and omit the `agy` slot completely if neither `"gemini"` nor `"claude_gpt"` has any live window.
   - Project each live group's drawable samples from `s.agyHist` (pruned once in memory via `prunePlanUsageHistory`) using `projectPlanUsageHistoryForSlots(agyPruned, []planUsageEntry{cur}, map[string]string{"agy": slotID}, false)` so `"default"` receives unstamped default samples via `unstampedSampleFitsSlot("agy", "default")` (`plan_usage_agy.go:47-52`) and named slots receive only their own stamped samples (`SlotID == slotID`), with zero cross-slot leakage and zero disk/network I/O.
   - Set `AsOf` on the `agy` `planUsageSlotPreview` container to the latest `AsOf` across its live groups.
2. **Tests (`plan_usage_slots_test.go`, `plan_usage_agy_slots_test.go`, `plan_usage_compat_test.go`):**
   - Verify `slotPreviews["agy"]` works even when `s.slotSnapshots` is empty (AgY-only multi-account), omits the active AgY slot (including normalized `""` / `"default"`), omits inactive AgY slots with no cached groups or all expired windows, includes live cached `"gemini"`/`"claude_gpt"` groups with properly partitioned `agyHist` samples (`default` gets unstamped default samples only; named slots get only their own stamped samples), is absent when `?history=1` is omitted, triggers zero external probes (`agy` CLI calls = 0), and performs zero disk reads (`s.readFile` count = 0).
   - Add/extend a T0 compatibility test in `plan_usage_compat_test.go` confirming default-slot `plan-usage-agy.json` / `wsmeta.UsageSourceAgy` bytes are untouched and simulating an older client decoding `slotPreviews` without reading `groups`.
   - Confirm `plan_usage.go` and `plan_usage_agy.go` stay strictly `< 40,960 B`.

**Phase 1 Verification:** `go test -race -count=1 ./internal/wsdashboard -run 'Test.*(PlanUsage|Agy|Slot|Usage)'`, `GOOS=windows go vet ./...`.

### Result (b43b40807) - 2026-12-05

- Landed: `planUsageSlotPreview` gains `Groups map[string]planUsageSlotPreview` (`groups,omitempty`) and `Windows`/`Samples` become `omitempty`. The `slotPreviews` early return is widened to `len(s.slotSnapshots) == 0 && len(s.agySlotGroups) == 0`. New helper `agySlotPreviewsLocked(now)` in `plan_usage_agy.go`:
  - skips the active slot (`agySlotKeyLocked()`, with `""` normalized to `"default"`);
  - keeps only groups that still have live `currentUsage` windows, and omits a slot that has none;
  - prunes `s.agyHist` once in memory and projects it per slot with `projectPlanUsageHistoryForSlots`, so `default` gets only unstamped samples and a named slot gets only its own;
  - sets the container `AsOf` to the latest group `AsOf`.
  It never touches the slot registry while holding `s.mu`.
- Tests:
  - `plan_usage_slots_test.go` / `plan_usage_agy_slots_test.go`: AgY-only emission; the active slot is omitted for both the `""` and `default` keys; empty and expired slots are omitted; default and named history stay separate; `slotPreviews` is absent without `?history=1`; zero agy CLI probes and zero preview `readFile` calls.
  - `plan_usage_compat_test.go`: default-slot `plan-usage-agy.json` and `wsmeta.UsageSourceAgy` bytes are unchanged, and an older-client decode that ignores `groups` succeeds.
- Verification:
  - `go test -race -count=1 ./internal/wsdashboard -run 'Test.*(PlanUsage|Agy|Slot|Usage)'`: ok (34.7s).
  - `GOOS=windows go vet ./...`: exit 0.
  - Sizes: `plan_usage.go` 35,053 B; `plan_usage_agy.go` 29,831 B.
- Decision: T0 additive wire change; nothing persisted changes.

### Phase 2: Unified Multi-Account Row Tree, 0.75s Hold-to-Switch, Zero-Clipping Layout, i18n & Visual Verification

1. **Multi-account tree DOM & 0.75s press-and-hold controller (`usage-popover-slots.js`, `usage-popover.js`):**
   - Retire `buildSlotPills` from Group ① (`usage-popover-slots.js`), keeping `.up-sp` click pills strictly inside the `.up-sess` active-sessions drawer (`drawSessions`).
   - Implement unified Group ① rendering in `drawGroup1(now)` (`usage-popover-slots.js`):
     - **Single-account collapse:** Claude, Codex, and Pi with `< 2` slots render as 1 compact `.up-hr` row (preserving existing density and auth CTA / Pi `Manage accounts` behavior).
     - **Multi-account Claude/Codex/Pi (`2+` slots):** Render `.up-hg` with `.up-hg-h` (badge + harness name + slot count pill) and `.up-hg-kids` containing one `.up-acct-row` per slot. Active slot displays active dot + `.up-acct-name` + `.up-acct-badge.active` + live `5H`/`7D` cells (or status/pending); inactive slots display inactive dot + `.up-acct-name` + cached `5H`/`7D` cells from `slotPreviews` (or `.up-acct-nocache` `"Unprobed · refreshes on switch"` when absent). Pi rows omit `data-k` and render the non-quota note without affecting quota chart focus/dimming.
     - **Antigravity (`agy`):** Keep single-account Antigravity collapsed (header + bucket `.up-hr` rows, `data-readonly-slot="1"`). For `2+` accounts, render `.up-hg` + `.up-ag-acct-list` with one `.up-ag-acct-block` per account containing `.up-ag-acct-hd` (dot + `.up-acct-name` + active badge if active) and `.up-ag-acct-subrows`: active slot renders live bucket `.up-ag-subrow`s; cached inactive slot renders bucket `.up-ag-subrow`s from `slotPreviews.agy[slot.id].groups`; unprobed inactive slot renders a single compact unprobed status row inside the block.
   - Implement the `750ms` press-and-hold controller (`HOLD_DURATION_MS = 750`) on inactive `.up-acct-row[data-hold-target="true"]` and `.up-ag-acct-block[data-hold-target="true"]`:
     - Handle `pointerdown` (`button === 0`, ignoring `a`/`button` targets) and keyboard `keydown` (`Space`/`Enter`, `!e.repeat`), animating `--hold-p` (`0..1`) via `requestAnimationFrame` on `.up-hold-wash` + `.up-hold-bar`.
     - Auto-confirm at `750ms` calling `switchHarnessSlot(harness, slot.id)` -> `POST /api/account/slots/switch`; cancel cleanly on early `pointerup`, `pointermove` outside rect, `pointercancel`, `keyup`, `Escape` (hook `back()` in `usage-popover.js:750-753` to cancel an active hold and return `true` before `focusLocked`, since `dashboard-rail-popovers.js:1756-1762` intercepts `Escape` in capture phase), `window` `blur`, `drawPopover()` rebuild, and `close()`.
     - Ignore `[data-hold-target="true"]` descendants inside `box`'s delegated `click` handler (`usage-popover.js:642-654`) so short taps never toggle or unlock chart focus.
     - On short click/tap (`< 750ms`), do NOT switch; surface a non-layout-shifting micro-hint (`~2200ms` timeout).
   - **Zero account-name clipping (`(2274)=ok`):** Keep `.up-acct-id` and `.up-ag-acct-hd` restricted to dot + `.up-acct-name` + active badge only; NEVER inject inline hold hints/progress text into the label flex column. Place hold progress badge / short-tap hint in a `position: absolute` overlay badge and/or Group ① header right slot (`.up-grp-tip`).
2. **Chart hover preview & focus integration (`usage-charts.js`, `usage-popover.js`):**
   - Keep `usage-charts.js` edits minimal (`< 40,960 B`! Currently `39,533 B`) — delegate any larger multi-group lookup helpers to `usage-popover-slots.js` / `usage.js` if needed.
   - Support Antigravity `slotPreviews["agy"][slotId].groups["gemini" | "claude_gpt"]` in `previewSeries` / `inactiveSlotsList` / `drawCharts`, and update `applyVisualState` so hovering/focusing an inactive AgY account block previews both `gemini` and `claude_gpt` curves cleanly (and hovering an individual sub-row scopes preview/focus to that bucket) with zero `fetch()` and zero SVG DOM re-renders. Ensure `drawPopover()` cleans up any active hold timer/RAF cleanly.
3. **Styling & render-perf compliance (`usage.css`):**
   - Style `.up-hg`, `.up-hg-h`, `.up-hg-kids`, `.up-acct-row`, `.up-ag-acct-block`, `.up-ag-subrow`, `.up-hold-wash`, `.up-hold-bar`, and non-layout-shifting overlay hint/progress badges using Material tonal tokens (`--wb-*`, `--up-tone-a`, `--up-stem`) for both Dark and Light themes.
   - Apply split-aware row sizing: in `data-split="1"`, `.up-acct-row` uses 3 columns (`minmax(190px, 1.46fr) minmax(0, 0.96fr) minmax(0, 1.08fr)`) and `.up-ag-subrow` uses `minmax(120px, 1.1fr) minmax(0, 1fr) minmax(0, 1.08fr)`. In `data-split="2"` (~518px `.up-col1`) and `@container usage-pop (max-width: 559px)`, tighten `.up-hg-kids` indentation (`padding-left: 10px`), stack `.up-acct-row` (`grid-template-columns: minmax(0, 1fr) minmax(0, 1fr)` with `.up-acct-id { grid-column: 1 / -1 }`, matching `.up-hr` in `usage-werk.css:134-137`), keep `.up-ag-subrow` compact (`minmax(96px, 0.85fr) minmax(0, 1fr) minmax(0, 1.05fr)` in `data-split="2"`, stacking at `max-width: 559px`) so BOTH email labels and `5H`/`7D` `.up-nc-r` reset timestamps remain untruncated.
   - Strictly preserve zero `.12s` AND zero `.15s` transitions (`/\.(12|15)s\b/`, `usage-render-perf.test.js:578`), zero `transition:` on `.up-hr` / `.up-as-opt` / `.up-ibtn` / `.up-sp` / `.up-cbtn`, and zero `:has(` selectors.
4. **11-locale i18n (`usage.js`, `agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Wire new `js.usage.*` keys and update `js.usage.preview_no_cache` across all 11 locale JSON tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), cleaning up any unreferenced pill keys.
5. **Unit tests, Playwright browser tests, and side-by-side Chromium visual verification:**
   - Update `usage-slots.test.js`, `usage.test.js`, `usage-render-perf.test.js`, `testdata/usage-popover-fixture.cjs`, `testdata/usage-popover.browser.cjs`, and `testdata/usage-agy.browser.cjs` for the unified row tree, `750ms` hold-to-switch (`pointerdown` hold >=750ms switches; <750ms cancels & shows hint; pointerleave/Escape via `back()` cancels without closing popover; short tap does not unlock focus; keyboard Space/Enter >=750ms switches; AgY multi-row block whole-hitbox hold), unprobed fallback, zero clipping of BOTH `.up-acct-name` (`work@company.com` / `alt-dev@gmail.com`) AND `5H`/`7D` `.up-nc-r` reset timestamps (`scrollWidth <= clientWidth`) in both `data-split="1"` and `data-split="2"`, AgY inactive cached curve preview, Pi `noQuota` non-dimming, and `40,960 B` asset size guard.
   - Run side-by-side Chromium screenshot verification comparing the live popover against `ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/index.html` in Dark & Light themes across single-account, mixed multi-account, expanded multi-account, and partial/unprobed cache states (in both `data-split="1"` and live `data-split="2"`), verifying zero clipping of long email labels and `5H`/`7D` reset timestamps within `1000×620`.

**Phase 2 Verification:** `node --test agents-plugin-tool/internal/wsdashboard/usage*.test.js`, Playwright Chromium suites (`usage-popover.browser.cjs`, `usage-agy.browser.cjs`, `usage-footer.browser.cjs`, `TestUsageTokenMatrixBrowser`), `go test -race -count=1 ./internal/wsdashboard ./internal/wsi18n`, `TestCSSClassesDoNotCollideAcrossModules`, `GOOS=windows go vet ./...`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, file-size check (`< 40,960 B`), and side-by-side Chromium screenshot diff vs mockup. (Note: commit `01f408eee` left pre-existing baseline failures in `usage-agy.browser.cjs`, `TestUsageTokenMatrixBrowser`, and `usage-render-perf.test.js` `dashboard.css` Bundle A-2; verify zero new regressions in this ticket's touched surfaces and record any unchanged pre-existing baseline failure against base HEAD.)

### Result (b53985887) - 2026-12-05

- Landed (commits cfc6ca35b, 76b91bcfe, 4e8295b23, b53985887):
  - **Charts** (`usage-charts.js`, 39,933 B):
    - `setPreview(harness, slotId, group)`.
    - `previewRecord`/`previewSeries` read `slotPreviews.agy[slot].groups[group]`.
    - `inactiveSlotsList` covers both AgY bucket defs and adds one no-cache entry for each uncached AgY slot.
    - Preview layers and callouts are keyed by def `k`. A whole-account AgY preview shows both curves but at most one callout per panel.
    - Row records now carry `{el,k,h,slot,g}`. The old hidden preview cells (`prevCells`/`nocacheEls`) are gone, and every live row dims while a preview is on.
  - **Group ①** (`usage-popover-slots.js`, 25,836 B):
    - `buildSlotPills` is removed; `.up-sp` pills remain only in the `.up-sess` drawer.
    - A single account keeps one compact `.up-hr` row.
    - With 2+ accounts, Claude, Codex and Pi get `.up-hg` with an `.up-hg-h` header and one `.up-acct-row` per account. Inactive rows carry `data-hold-target` and no `data-k`; Pi rows never carry `data-k` and never drive preview or focus.
    - AgY with 2+ accounts gets one `.up-ag-acct-block` per account: live bucket sub-rows, cached `.up-ag-subrow`s, or a single unprobed line.
    - `.up-acct-id` and `.up-ag-acct-hd` hold only the dot, the name and the active badge.
  - **750ms hold controller:**
    - Completion is time-based; rAF only paints `--hold-p`.
    - A hold cancels on: pointermove outside the row, pointercancel, pointerleave, window blur, target blur, `back()` (which returns true so the popover stays open), a redraw, and `close()`.
    - A short press shows an absolutely positioned `.up-hold-tip` overlay that clears after 2200ms.
    - The delegated click ignores hold targets.
  - **`usage-popover.js`** (33,765 B): hook changes only.
  - **i18n:** `usage.js` (33,794 B) maps 5 new `js.usage.*` keys, added to all 11 locale tables. `preview_no_cache` is reworded to "Unprobed · refreshes on switch" / "미조회 · 전환 시 갱신". `slot_active_tip`/`slot_switch_tip` are removed.
  - **`usage.css`** (36,534 B):
    - Account-tree styles with the split-aware tracks from Decision §3. Split 2 and `@container (max-width: 559px)` stack rows into 2 lines; the AgY sub-row track is compact.
    - The hold bar uses `transform: scaleX(var(--hold-p))` and the wash uses opacity only, with a `prefers-reduced-motion` fallback.
    - The dead `.up-slots` rules are removed.
  - **Tests:** new `usage-acct-tree.test.js` uses fake rAF, timers and clock. `usage-slots.test.js` and `usage-render-perf.test.js` are rewritten. The fixture and `usage-popover.browser.cjs` are rewritten for the account tree, with hold, clipping, AgY preview and Pi non-dimming assertions.
- Verification:
  - `node --test usage*.test.js`: 84 tests, 80 pass. The 4 failures also fail at base 73a3222a2: render-perf Bundle A Items 1, 2 and 4b, and the railPopPlace 1000px clamp.
  - Chromium (Playwright) suites: `usage-popover.browser.cjs`, `usage-agy.browser.cjs` and `usage-footer.browser.cjs` exit 0 at b53985887. They include real-mouse 750ms row and AgY block holds, the short-tap hint, Escape-cancel, and `scrollWidth <= clientWidth` for `work@company.com`, `alt-dev@gmail.com` and every 5H/7D `.up-nc-r` in split 1 and split 2 at 1000×620.
  - `go test ./internal/wsi18n`: ok.
  - `go test -race ./internal/wsdashboard`: its failures are a strict subset of base's (14 vs 16). All are outside the usage files, e.g. `TestSearchPaletteAssets`.
  - `TestCSSClassesDoNotCollideAcrossModules`: the same 4 dashboard↔whiteboard collisions as base, none new.
  - `TestUsageTokenMatrixBrowser` and `generate-package-assets.py --check`: identical at base.
  - `GOOS=windows go vet ./...`: exit 0.
  - Every modified non-locale file is under 40,960 B. `usage-werk.js` and `.gitattributes` are untouched. LF only; zero `.12s`/`.15s`/`:has(`.
  - Side-by-side Chromium comparison vs `ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/index.html` (`cmp-{dark,light}-{single,mixed,expanded,expanded-partial}-split{1,2}.png`, `hold-hint`, `hold-progress`, `preview-agy-cached`): match. The only differences are the mandated ones: no truncated names, no inline hold text, one unprobed line per AgY block.
- Decisions:
  - Split-2 AgY nesting is tighter (kids indent, block padding, sub-row gaps). With the original nesting the cached 7D reset labels clipped by 11px, because about 427px was left, not the roughly 464px the ticket assumed.
  - No `hold_progress` key, because no UI reads it.
  - The AgY header bucket count is a constant 2.
  - `pointerleave` also cancels a hold, as a safety net.
  - Lite review Important finding (a keyboard hold survived focus loss) is fixed in b53985887 with a regression test, which fails when the fix is removed.
