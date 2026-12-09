---
title: "파일 탐색기 자세히 보기 4컬럼·3클릭 정렬·표준 Windows 8단계 기간 묶어보기 및 기타 뷰 이름 정렬"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 786ed8e92e1a0675
sage-review-design-reviewed: 786ed8e92e1a0675
completed: 2026-12-09
---

# File Explorer Details 4-Column View, 3-Click Column Sorting, Standard Windows 8-Bucket Date Grouping, and Non-Details Name Sort

## Background

The Werkschaft dashboard File Explorer (`agents-plugin-tool/internal/wsdashboard/assets/files*.js`, `dashboard-layout.css`, `fs_routes.go`) currently renders Details view with only two static columns (`Name` and `Type`, `files-views.js:100-103`) and provides no sorting or date grouping controls. Its backend listing endpoint (`GET /s/<reply-id>/fs/list`, `fs_routes.go:65,525`) returns `fsEntry` with no file size or modification timestamp, and `ui.viewPop` (`files-dom.js:140-157`) holds only two filter checkboxes (gitignored and dot entries).

Users browsing active project directories need a Windows Explorer-familiar Details view with `Name`, `Date modified`, `Type`, and `Size` columns, instant interactive column sorting (including a 3rd-click reset back to default server order), collapsible Windows-style 8-bucket date grouping in Details view, and simple ascending/descending name sorting for the other four views (`list`, `icon`, `gallery`, `column`) — all with zero extra network requests or V3-amplified file I/O when toggling sort/group controls.

An interactive mockup covering the exact layout, column sizing, 3-click sort reset, 8-bucket date grouping, `ui.viewPop` controls, 2,000-entry indicator, and narrow/wide responsive behavior has been approved by the owner and landed at `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/index.html` (`develop @ fa20439975`, commit `3b32f1e19`).

## Decisions

- **(3090)=a — Details-only date grouping + non-Details Name sort inside `ui.viewPop`:** Add a `Group by` (`None` default / `Date modified` Windows buckets) control for Details view and a `Sort by Name` (`Ascending` / `Descending`) control for non-Details views (`list`, `icon`, `gallery`, `column`) inside the existing `ui.viewPop` popover (`files-dom.js:140-157`). Keep Details sort/group state and non-Details name sort direction independent and preserved across view switches.
  - *Rejected:* (b) Expanding Details grouping to 4 criteria (`None`, `Date modified`, `Type`, `Size`) in v1; (c) Applying date grouping to `list`, `icon`, and `gallery` views.
- **(3091)=a — Folders-first always + instant client-side sorting (with 2,000-entry subset banner):** Keep folders grouped ahead of files in every flat sort and inside every date group (Windows Explorer standard), and perform sorting/grouping strictly client-side with zero network refetches and zero extra file I/O on header clicks or grouping toggles. When `fsListAnswer.more == true` (>2,000 entries truncated after server default sort at `fs_routes.go:394`), show a subtle top banner clarifying that sorting/grouping applies within the returned 2,000 entries.
  - *Rejected:* (b) Server-side `?sort=...&dir=...` query parameters (triggers `/fs/list` refetch and Windows V3 directory scan on every toggle); (c) Mixing folders and files when sorting by date or size.
- **(3092)=a & (3094)=a + owner feedback on `p269` — Approved 4-column Details mockup & 3-click column header sort cycle:** Implement the approved interactive visual reference at `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/index.html` (`3b32f1e19`): 4 Details columns (`Name`, `Date modified`, `Type`, `Size`) with interactive column headers following a **3-click cycle** (`default direction -> reversed direction -> cleared / raw server order -> default direction`). Column default directions on first click follow the approved mockup (`explorer.js:17-18`: `Name` asc, `Modified` desc, `Type` asc, `Size` desc). When sort is cleared, flat rows revert to raw server order while any active Details date grouping remains active (with entries ordered by raw server order inside each group).
  - *Rejected:* 2-click toggle with no way to clear sort back to default order; skipping mockup validation before ticketing.
- **(3095)=a + owner Windows 11 screenshot — Authentic standard Windows Explorer 8-bucket date-grouping priority ladder:** Assign each entry in Details date-grouped view to the **first matching bucket** in strict Windows Explorer priority order (omitting empty buckets; reversing group display order when sorting `Date modified` ascending):
  1. `Today` (`오늘`)
  2. `Yesterday` (`어제`)
  3. `Earlier this week` (`이번 주 초` — Sunday of current week through day before yesterday)
  4. `Last week` (`지난 주` — previous Sunday..Saturday; strictly outranks `Earlier this month`, so early-month dates like Dec 1–5 on Dec 9, 2026 omit empty `Earlier this month` (the approved Sunday-start ladder in `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/sort-group.js`))
  5. `Earlier this month` (`이번 달 초` — 1st of current month through day before last week)
  6. `Last month` (`지난 달` — full previous calendar month)
  7. `Earlier this year` (`올해 초` — Jan 1 of current year through day before last month)
  8. `A long time ago` (`오래 전` — before current calendar year)
  Korean labels MUST match authentic Windows 11 spacing (`오늘`, `어제`, `이번 주 초`, `지난 주`, `이번 달 초`, `지난 달`, `올해 초`, `오래 전`), with corresponding localized labels across all 11 locale tables (`internal/wsi18n/tables/*.json`). Entries lacking `mtime` (e.g., synthetic `gone` entries or unreadable metadata) fall cleanly into an ungrouped/unknown fallback without `NaN` or crashes.
  - *Rejected:* (b) Mockup v1 early-month override prioritizing `Earlier this month` ahead of `Last week`.
- **(3104)=ok (announced) — Pure sort/group engine in TypeScript (`frontend/src/files-sort-group.ts`):** Per `ai-docs/manuals/frontend-typescript.md:9-16`, author all new pure sorting, 3-click state transition, formatting, and 8-bucket date-grouping logic in a new TypeScript module `agents-plugin-tool/frontend/src/files-sort-group.ts` with unit tests (`frontend/src/files-sort-group.test.ts`), built via `agents-plugin-tool/frontend/build.mjs` into `internal/wsdashboard/assets/generated/` and bridged cleanly into the classic Explorer scripts (`pages.go:386-392,800,876`). Do not copy mockup `sort-group.js` as raw JS under `assets/`.
  - *Rejected:* Duplicating pure sort/group logic in legacy classic JS under `internal/wsdashboard/assets/`.
- **(3105)=ok (technical) — Additive T0 `size` & `mtime` on `fsEntry` + browser local timezone & Sunday week start:** Extend `fsEntry` (`agents-plugin-tool/internal/wsdashboard/fs_routes.go:65`) with optional additive fields `Size *int64` (`json:"size,omitempty"`) and `Mtime int64` (`json:"mtime,omitempty"`, Unix milliseconds) populated via `DirEntry.Info()` for regular files and directories (see `(3115)` for cross-platform post-truncation `DirEntry.Info()` rules; `Size` omitted for directories, opaque links, and synthetic `gone` entries). Compute date buckets in the browser's local timezone with Sunday week start (matching Windows Explorer), replacing the mockup's fixed KST mock clock.
  - *Rejected:* Hardcoding KST/server timezone; introducing a separate `/fs/stat` batch endpoint (extra round-trip + V3 file touches).
- **(3113) (technical, auto-confirmed) — Missing-metadata sort-last policy & `unknown` date bucket position/label:** When sorting by `size` or `mtime`, entries missing that field (`size == null` or `!mtime`) always sort at the end of their half (folders or files) regardless of `asc`/`desc` direction, breaking ties by ascending name. In Details date grouping, entries with missing/0 `mtime` fall into an `unknown` bucket placed always last (never reversed to the top on `Date modified` ascending) with localized label `"Unspecified"` (Korean `"지정되지 않음"`).
  - *Rejected:* Treating missing `size`/`mtime` as `0` (falsely ranks deleted/opaque/unreadable entries ahead of 0-byte or oldest real files on ascending sort); merging missing `mtime` into `long_ago` (`오래 전`).
- **(3114) (technical, auto-confirmed) — Session-ephemeral date-group collapse state:** Keep collapsed date-group state in live memory only (cleared on directory navigation and page reload; not persisted to `localStorage`).
  - *Rejected:* Persisting collapsed date-group keys in `localStorage` across directories or reloads (risks silently hiding newly modified `"Today"`/`"Yesterday"` files and diverges from Windows Explorer and the approved mockup `explorer.js:67,288`).
- **(3115) (technical, auto-confirmed) — Post-truncation `os.DirEntry.Info()` metadata population across all platforms (files & directories):** Call `e.Info()` inside `listDirEntries` for every kept non-`gone` entry (regular files, directories, and opaque links for `Mtime`; `Size` set only for non-link regular files) **after** `sortEntries` and `fsListMax` (2,000) truncation — zero extra syscalls on Windows (reusing cached `GetFileInformationByHandleEx` directory data) and bounded to at most `fsListMax` `lstat` calls without following symlinks on Unix/macOS so folders are dated consistently across all platforms — and reuse the already-fetched `os.Stat(real)` `FileInfo` for resolved non-Windows trusted-root symlinks (`fs_routes.go:563`).
  - *Rejected:* Skipping directory `Mtime` on Unix/macOS (leaves all folders undated in `Unspecified` on macOS/Linux); calling `e.Info()` before `fsListMax` truncation (unbounded Unix `lstat` on huge directories); calling `os.Stat(path)` per entry in `listDirEntries` (amplifies Windows V3 syscalls and breaks opaque-link guards).
- **(3116) (announced, auto-confirmed) — Graceful no-build fallback and call-site assembly for optional `files-sort-group-classic.mjs` bundle:** Per `ai-docs/manuals/frontend-typescript.md` and the `command-shortcut-classic.mjs` / `harnessBinaryPickerModule` precedents (`pages.go:657,667,766`, `harness_binary_picker_assets_test.go`), add `files-sort-group-classic.mjs` (`window.WsFilesSortGroup`) to the `readWithWordNavFor` allowlist and prepend it at the `FilesScript` assembly call site (`pages.go:800`: `readNamedScriptParts(readWithWordNavFor(snap, read), append([]string{"files-sort-group-classic.mjs"}, filesScriptFiles...), "")`), leaving `filesScriptFiles` (`pages.go:386-393`) and `readDashboardSource` (`pages_script_map.go:32-47`) unchanged so existing classic `vm` fixtures continue to work and exercise the absent-bundle fallback. Guard all classic-script calls so an unbuilt checkout (where `readWithWordNavFor` serves an empty script) never throws and cleanly falls back to server order with no grouping.
  - *Rejected:* Adding a generated module to `filesScriptFiles` (breaks `readDashboardSource`, `mustAsset(t, "files.js")`, `asset_source_test.go`, and `jank_sourcemap_test.go`); calling `window.WsFilesSortGroup` unguarded (throws in clean checkouts without frontend build and breaks `go test`).
- **(3117) (technical, auto-confirmed) — Per-tab record persistence for sort/group state:** Persist the 4 optional sort/group fields (`sortCol`, `sortDir`, `groupBy`, `nonDetailsDir`) exclusively in the per-tab state record (`files.js:170-195` `snapshot` / `newTab` / `switchTab`, stored inside the per-card/per-pane record at `files-dom.js:607-618,652-660`), validating them in `newTab` with safe defaults (`sortCol: null`, `sortDir: null`, `groupBy: "none"`, `nonDetailsDir: "asc"`). Leave the per-root `VIEW_KEY` map (`files.js:407-417`) dedicated to `ign`/`dot` filter toggles.
  - *Rejected:* Splitting or duplicating sort/group state into the per-root `VIEW_KEY` filter map (ambiguous precedence across tabs/cards).
- **(3118) (technical, auto-confirmed) — Non-Details Name sort scope across column chains, side tree, and search hits:** Apply non-Details Name sort (`asc`/`desc`) consistently to every column rendered in a `column`-view ancestor chain (`renderColumns`, `files-views.js:387,423`). Leave the folders-only side tree (`render`, `files-views.js:64`, matching Windows navigation pane) in default server order and leave search results (`files-search.js`) unaffected so `visiblePaths` and tree `navRows` stay consistent.
  - *Rejected:* Sorting only the leaf column in `column` view or re-sorting the side tree / search hits.
- **Compatibility Tier: T0 (Transparent Additive).**
  - *Source-backed verdict:*
    - `agents-plugin-tool/internal/wsdashboard/fs_routes.go:65-87` (`fsEntry`) and `agents-plugin-tool/internal/wsdashboard/assets/files.js:394-402` (`fsGet` consumers): old frontends ignore unknown `size`/`mtime` JSON fields on `GET /s/<reply-id>/fs/list` and render `Name`/`Type` unchanged; new frontends tolerate omitted `size`/`mtime` gracefully (rendering `—` and sorting missing metadata consistently at the end).
    - LocalStorage per-tab/per-card persistence (`files.js:170-195,219-243`; `files-dom.js:607-618,652-660`): additive optional keys (`sortCol`, `sortDir`, `groupBy`, `nonDetailsDir`) validated in `newTab` with safe fallback defaults (`sortCol: null`, `sortDir: null`, `groupBy: "none"`, `nonDetailsDir: "asc"`) when absent or unrecognized (`VIEW_KEY` at `files.js:407-417` remains unchanged for `ign`/`dot`). No on-disk store or schema migration is required.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Implementation Conventions (required manuals):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — Downstream-first copy and labels; zero repo-local references.
  - `ai-docs/manuals/release-compatibility.md` — Strict T0 additive JSON and localStorage compatibility.
  - `ai-docs/manuals/performance.md` — Minimize file touches on hot paths (AhnLab V3 amplifies per-file syscalls 10–100x). On Windows, `os.DirEntry.Info()` reuses cached directory enumeration data (Go stdlib `os/dir_windows.go` uses `GetFileInformationByHandleEx`) with zero extra syscalls per entry; on Unix/macOS, `os.DirEntry.Info()` uses `lstat` (no symlink follow) and MUST be called only after `fsListMax` (2,000) truncation so per-directory metadata I/O stays strictly bounded. Never call `os.Stat(path)` per entry during `listDirEntries` (`fs_routes.go:378`). Keep existing opaque-link behavior on Windows (`fs_routes.go:552`) and reuse the existing bounded `os.Stat(real)` `FileInfo` on trusted non-Windows roots (`:563`). Client sort/group toggles perform zero network fetches and zero DOM thrashing.
  - `ai-docs/manuals/testing.md` — Event-driven synchronization and CI-aware bounded waits; inject `now` clock into `files-sort-group.ts` unit tests so bucket boundary tests are 100% deterministic.
  - `ai-docs/manuals/dashboard-style.md` — Borderless Material tonal surfaces, canonical CSS tokens, `tabular-nums` for Modified/Size columns, no hard box borders.
  - `ai-docs/manuals/frontend-typescript.md` — New pure logic in `agents-plugin-tool/frontend/src/files-sort-group.ts` with `node --test` unit coverage, compiled via `node frontend/build.mjs --install` + `python3 scripts/generate-package-assets.py`.
  - `ai-docs/manuals/live-ui-workflow.md` — Match approved visual reference `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/index.html` and verify side-by-side against result captures.
- **Interaction & DOM invariants:**
  - `files.js:271` `visiblePaths` MUST reflect the actual displayed sort/group order (excluding rows inside collapsed date groups) so Shift-range selection and batch actions match what the user sees.
  - Keyboard arrow navigation (`files-views.js:149-158`) and marquee selection (`files-views.js:430+`, excluding `.fgroup-hd` alongside `.fentry, .fdetail-head`) MUST skip group header rows and collapsed items cleanly.
  - Non-Details Name sort (`asc`/`desc`) applies to every column in `column` view (`renderColumns`, `files-views.js:387,423`), while the folders-only side tree (`render`, `files-views.js:64`) stays in server order and search results (`files-search.js`) remain unsorted.
  - Replace the legacy narrow-layout Type-hiding rule (`dashboard-layout.css:377-378`) deliberately with the approved mockup's responsive 4-column `@container` layout so narrow Explorer cards and full-width Explorer both render cleanly with zero horizontal overflow.
  - All 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`) MUST define every new `js.files.*` key with exact key and placeholder parity (`internal/wsi18n/keys_test.go`).

## Exact Contracts

### Backend `fsEntry` Additive Contract (`agents-plugin-tool/internal/wsdashboard/fs_routes.go:65`; existing field names: `agents-plugin-tool/internal/wsdashboard/fs_routes.go#L65-L79`)

```go
type fsEntry struct {
    Name    string `json:"name"`
    Dir     bool   `json:"dir,omitempty"`
    Link    bool   `json:"link,omitempty"`
    Ignored bool   `json:"ign,omitempty"`
    Status  string `json:"st,omitempty"`
    Gone    bool   `json:"gone,omitempty"`
    Size    *int64 `json:"size,omitempty"`  // regular files only (nil for dirs, opaque links, gone, or stat error); *int64 preserves 0-byte files ("size": 0)
    Mtime   int64  `json:"mtime,omitempty"` // Unix milliseconds (0/omitted for gone or unavailable metadata)
}
```

- Populate via `entry.Info()` inside `listDirEntries` (`fs_routes.go:378-396`) for every kept non-`gone` entry (regular files, directories, and opaque links for `Mtime`; `Size` only for non-link regular files) **after** `sortEntries` and `fsListMax` (2,000) truncation (zero extra syscalls on Windows via cached `GetFileInformationByHandleEx` data; at most `fsListMax` `lstat` calls without following symlinks on Unix/macOS). For non-Windows trusted-root symlinks resolved at `fs_routes.go:563`, reuse the already-fetched `os.Stat(real)` `FileInfo` to populate `Mtime` and (for regular files) `Size`. If `Info()` returns an error (race/unreadable entry), omit `Size`/`Mtime` and never fail the directory listing.
- Use `*int64` for `Size` so 0-byte regular files serialize `"size": 0` (distinguishable from directories/links/gone where `Size` is `nil` and omitted).
- Preserve `sortEntries` (`fs_routes.go:427`) and the 2,000-entry truncation cap (`fs_routes.go:394`) unchanged.

### Frontend Pure Module Contract (`agents-plugin-tool/frontend/src/files-sort-group.ts`)

- Export pure, deterministic functions (injectable `nowMs` parameter for tests, defaulting to `Date.now()` in runtime):
  - 3-click column sort state transition: `nextDetailsSort(current, col)` cycling `default -> reversed -> null (cleared) -> default` (`name: asc`, `mtime: desc`, `type: asc`, `size: desc`).
  - `sortEntries(entries, sortSpec, locale)` implementing folders-first always, case-insensitive / natural-aware comparison matching the approved mockup (`ai-docs/assets/mockups/261209/file-explorer-details-sort-group/sort-group.js`), raw server order preservation when `sortSpec == null`, and missing-metadata sort-last safety (`size == null` on size sort and `!mtime` on date sort always sort at the end of their half regardless of `asc`/`desc`, breaking ties by ascending name).
  - `dateBucketKey(mtimeMs, nowMs)` implementing the exact 8-bucket Windows Explorer priority ladder in local timezone with Sunday week start (`today`, `yesterday`, `earlier_this_week`, `last_week`, `earlier_this_month`, `last_month`, `earlier_this_year`, `long_ago`, plus `unknown` fallback for missing/0 `mtime`).
  - `groupByDate(entries, sortSpec, nowMs, locale)` omitting empty buckets, reversing the 8 dated buckets when sorting `mtime` ascending while keeping `unknown` (`Unspecified` / `지정되지 않음`) always last, and applying folders-first + active sort (or raw server order when cleared) inside each group.
  - Size formatting helper (auto-unit matching approved mockup, `0 B` for 0-byte regular files, `—` for omitted size) and localized date formatting helper.
- Expose as `window.WsFilesSortGroup` via generated `files-sort-group-classic.mjs` wired into `frontend/build.mjs`, the `readWithWordNavFor` allowlist (`pages.go:667`), and prepended at the `FilesScript` assembly call site (`pages.go:800`: `readNamedScriptParts(readWithWordNavFor(snap, read), append([]string{"files-sort-group-classic.mjs"}, filesScriptFiles...), "")`) while leaving `filesScriptFiles` (`pages.go:386-393`) and `readDashboardSource` (`pages_script_map.go:32-47`) unchanged. Classic `files*.js` MUST check `window.WsFilesSortGroup` before calling it and fall back cleanly to raw server order with no grouping when the optional generated bundle is absent (clean checkout without frontend build or classic `vm` fixtures).

### Approved Visual & Interaction Reference

- Tracked interactive mockup: `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/index.html` (`develop @ fa20439975`, commit `3b32f1e19`; companion `explorer.js`, `sort-group.js`, `mock-api.js`, `app.js`).

## Prior Decisions

- fa20439975 (2026-12-09, commit): "Owner confirmed (3094)=a and (3095)=a via Discussion lead; w5090 Playwright 126/126 + 13/13 PASS (0 console/page errors), standard Windows 8-tier period bucket labels and 3-click sort reset verified." — bearing: supports
- c075bf8d9 (2026-11-27, commit): "Merge file-explorer-dblclick-open (30a2a6760) into develop; verified with local Node 33/33 and w5090 Go/assets tests." — bearing: constrains
- 63a99affd (2026-11-17, commit): "Choose no Git execution outside registered roots rather than attempting to enumerate/disable arbitrary repository filter drivers." — bearing: constrains
- aa625d106 (2026-11-17, commit): "Keep the existing pathname/identity-check model and strengthen stale-path checks; fully adversarial multi-swap filesystem race hardening requires separate platform-specific handle-relative traversal" — bearing: constrains
- cc231e215 (2026-11-15, commit): "Owner decision: the side tree next to details/list/icon/gallery lists folders only; files live in the right pane (column view, in progress, will show files)." — bearing: constrains
- 261110-feat-ws-dashboard-file-preview (2026-11-10, commit): "Status marks are read per listed directory (status -- . plus rev-parse --show-prefix), matching how ignore marks are asked, so a nested repository answers by its own state" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | fs_routes.go, frontend/src/files-sort-group.ts, assets/files*.js, dashboard-layout.css, and 11 locale tables |
| scope.surface | public-interface | GET /s/<reply-id>/fs/list JSON and browser persistence gain optional fields |
| scope.new_public_symbol | yes | Planned TypeScript exports nextDetailsSort, sortEntries, dateBucketKey, groupByDate |
| scope.new_type_contract | yes | fsEntry gains Size *int64 and Mtime int64; planned sortSpec and grouping signatures |
| scope.test_surface | new-files | New frontend/src/files-sort-group.test.ts and files_sort_group_assets_test.go plus existing fs_routes_test.go and Explorer fixtures |
| complexity.reuse_points | confirmed | Read listDirEntries/sortEntries, files.js visiblePaths/persistence, files-views.js rendering, and approved mockup sort-group.js |
| complexity.side_effect_risk | high | Listing metadata collection changes file touches; shared Explorer selection and persistence change |
| risk.correctness | high | Calendar boundaries, missing metadata, sort reset and collapsed-row selection must agree |
| risk.fit | moderate | Approved mockup supplies layout but classic-script bridge and card/picker reuse require integration |
| risk.test | high | New pure engine plus Go, browser, timezone, responsive visual and persistence acceptance |
| risk.security_or_contract | moderate | Additive listing JSON must preserve opaque-link guards and tolerate older browser records |

## Phases

### Phase 1: Backend `fsEntry` Metadata, TypeScript Sort/Group Engine, Classic Explorer UI, 11-Locale i18n & Verification

1. **Backend additive `fsEntry` metadata (`agents-plugin-tool/internal/wsdashboard/fs_routes.go`, `fs_routes_test.go`):**
   - Add `Size *int64` (`json:"size,omitempty"`) and `Mtime int64` (`json:"mtime,omitempty"`) to `fsEntry`.
   - Populate from `DirEntry.Info()` inside `listDirEntries` for every kept non-`gone` entry (files, directories, and opaque links for `Mtime`; `Size` only for non-link regular files) after `sortEntries` and `fsListMax` truncation (zero extra syscalls on Windows; bounded `lstat` on Unix/macOS) without per-entry `os.Stat` path lookups; reuse the existing `os.Stat(real)` `FileInfo` for resolved non-Windows trusted-root symlinks (`fs_routes.go:563`); keep `Size == nil` for directories, opaque links, and synthetic `gone` entries while preserving `"size": 0` for 0-byte regular files; gracefully degrade if `Info()` fails.
   - Add unit tests in `fs_routes_test.go` covering regular files (including 0-byte), directories (verifying `Mtime > 0` and `Size == nil` on all platforms), opaque links, synthetic `gone` entries, non-Windows symlink resolution, and T0 JSON shape.
2. **TypeScript pure sort/group module & build bridge (`agents-plugin-tool/frontend/src/files-sort-group.ts`, `files-sort-group.test.ts`, `frontend/build.mjs`, `internal/wsdashboard/pages.go`, `files_sort_group_assets_test.go`):**
   - Implement the pure sorting, 3-click header transition, 8-bucket Windows date grouping + `unknown` fallback (local timezone, Sunday week start), and size/date formatting engine in TypeScript.
   - Build `files-sort-group-classic.mjs` (`window.WsFilesSortGroup`) into `internal/wsdashboard/assets/generated/`, add it to the `readWithWordNavFor` allowlist (`pages.go:667`), and prepend it at the `FilesScript` assembly call site (`pages.go:800`: `readNamedScriptParts(readWithWordNavFor(snap, read), append([]string{"files-sort-group-classic.mjs"}, filesScriptFiles...), "")`) without mutating `filesScriptFiles` or `readDashboardSource`. Add `files_sort_group_assets_test.go` mirroring `harness_binary_picker_assets_test.go` (verifying unbuilt-checkout `nil, nil` read and built-checkout assembled `FilesScript` concatenation order).
   - Add comprehensive `node --test` unit tests covering 3-click cycles on all 4 columns, folders-first invariant, missing-metadata/`gone` sort-last behavior in both `asc` and `desc`, `unknown` bucket staying last on ascending date sort, early-month boundary (`2026-12-09`: `last_week` outranks empty `earlier_this_month`), mid-month all-8-bucket distribution (`2026-12-18`), year rollover (`earlier_this_year` vs `long_ago`), ascending date group reversal, and 0-byte vs omitted size formatting.
3. **Classic Explorer UI, `ui.viewPop`, CSS, and 11-locale i18n (`assets/files.js`, `files-views.js`, `files-dom.js`, `files-search.js`, `dashboard-layout.css`, `internal/wsi18n/tables/*.json`):**
   - Guard all `window.WsFilesSortGroup` calls in `files*.js` so a missing generated bundle falls back cleanly to raw server order with no grouping (zero throw in unbuilt checkouts).
   - Render 4 interactive Details columns (`Name`, `Date modified`, `Type`, `Size`) with sort direction indicators, `aria-sort`, 3-click cycle, collapsible 8-bucket date group headers with item counts (collapse state ephemeral per directory/session, not persisted in `localStorage`), and the `more: true` 2,000-entry subset indicator matching the approved mockup (`.ffooter` `.fcap` pill + `ui.viewPop` hint alongside existing `js.files.more`).
   - Add Details `Group by` (`None` / `Date modified`) and non-Details `Sort by Name` (`Asc` / `Desc`) controls inside `ui.viewPop` (`files-dom.js`, `files-search.js`), persisting `sortCol`, `sortDir`, `groupBy`, and `nonDetailsDir` in the per-tab state record (`files.js:170-195,219-243` `snapshot` / `newTab` / `switchTab`, leaving `VIEW_KEY` for `ign`/`dot` only) with strict validation and safe defaults.
   - Apply non-Details Name sort to every column in `column` view (`renderColumns`, `files-views.js:387,423`), while leaving the folders-only side tree (`files-views.js:64`) in server order and search results (`files-search.js`) untouched.
   - Update `visiblePaths` (`files.js:271`), Shift-range selection, keyboard arrow navigation, and marquee hit-testing (`files-views.js:433`, excluding `.fgroup-hd`) to follow displayed sort/group order and skip group headers and collapsed rows.
   - Update `dashboard-layout.css` (replacing legacy narrow Type-hiding at `:377-378` with responsive `@container` 4-column layout and tonal Material styling per `dashboard-style.md`).
   - Add all new `js.files.*` i18n keys across all 11 locale JSON tables (including exact Korean Windows 11 bucket labels: `오늘`, `어제`, `이번 주 초`, `지난 주`, `이번 달 초`, `지난 달`, `올해 초`, `오래 전`, and `지정되지 않음` / `"Unspecified"`) and verify `internal/wsi18n/keys_test.go`.
4. **Verification (on `w5090` via `ws/exec.locked` syncing both `agents-plugin-tool` and `agents-plugin-wsflow`):**
   - Build & asset sync: `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py`, `npm test` / TypeScript typecheck & `files-sort-group.test.ts`.
   - Go unit & race tests: `go test -race -count=1 ./internal/wsi18n/... ./internal/wsdashboard/...` (targeted Explorer/FS/i18n packages + existing Explorer fixtures `files_test.go`, `explorer_cards_test.go`, `files_dnd_client_test.go`, `fs_routes_test.go`, `fs_local_test.go`, `fs_git_boundary_test.go`, and new `files_sort_group_assets_test.go`) and `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard/... ./internal/wsi18n/...`.
   - Chromium Playwright browser test (skipping when `files-sort-group-classic.mjs` is absent unless `WS_REQUIRE_FRONTEND_BUILD=1`) covering: 4-column Details view (dark + light, wide + narrow with zero overflow), 3-click column header sort cycle (default -> reversed -> cleared), 8-bucket Windows date grouping + group collapse/expand + Shift-range / keyboard navigation over grouped & collapsed rows, `ui.viewPop` Details grouping & non-Details Name sort (including multi-column chain order vs untouched side tree) with view-switch state preservation, `more: true` 2,000-entry indicator, and reload persistence.
   - **Visual acceptance check:** Capture dark & light (wide + narrow) screenshots of the implemented Explorer and compare side-by-side against `ai-docs/assets/mockups/261209/file-explorer-details-sort-group/index.html` to verify column proportions, header alignment, group header density, and `ui.viewPop` layout fidelity.

### Result (f32cb93ed) - 2026-12-09

Landed on `impl/develop/mauve-giver-axis` (`31cf61890..f32cb93ed`):

- `3bfaac11f` backend: `fsEntry` gains T0-additive `Size *int64` (`size`, regular non-link files only; `"size": 0` preserved) and `Mtime int64` (`mtime`, Unix ms). `listDirEntries` calls `DirEntry.Info()` only for kept non-`gone` entries after `sortEntries` + `fsListMax` truncation (kept-name map, no `os.Stat`/`os.Lstat` per entry); resolved non-Windows trusted-root symlinks reuse the existing `os.Stat(real)` `FileInfo`. Opaque-link guards, sort, and cap unchanged.
- `a93e86931` engine + bridge: `frontend/src/files-sort-group.ts` (`DEFAULT_SORT_DIR`, `BUCKETS`, `normalizeSortSpec`, `nextDetailsSort`, `typeLabel`, `sortEntries`, `dateBucketKey`, `groupByDate`, `formatSize`, `formatDate`) with `files-sort-group.test.ts`; local-time calendar boundaries via `new Date(y, m, d)` (DST-safe), Sunday week start, missing size/mtime last in both directions, `unknown` always last. `build.mjs` emits `files-sort-group-classic.mjs` (`window.WsFilesSortGroup`, HTML-inline guarded); `pages.go` allowlists it in `readWithWordNavFor` and prepends it only at the `FilesScript` call site (`filesScriptFiles` / `readDashboardSource` unchanged); `files_sort_group_assets_test.go` covers the unbuilt `nil, nil` read and the built bundle order.
- `d84b6cd43` classic UI: 4 Details header buttons (`aria-sort`, 3-click cycle), Date-modified grouping with collapsible `.fgroup-hd` headers (collapse state in memory only), non-Details name sort across every `column`-view column (side tree and search hits untouched), `visiblePaths` = displayed order minus collapsed groups, Arrow navigation / marquee skip headers, `ui.viewPop` Sort / Sort-by-name / Group-by sections plus a 2,000-cap hint and `.fcap` footer pill (zero refetch), per-tab `sortCol`/`sortDir`/`groupBy`/`nonDetailsDir` validated with safe defaults (`VIEW_KEY` still `ign`/`dot` only), guarded fallback (server order, no grouping, disabled controls, em dash cells) when the bundle is absent; responsive `@container` grid (600 / 480 hides Type as in the mockup / 360 also hides Date for zero overflow) replacing the legacy Type-hiding rule; 30 new `js.files.*` keys in all 11 locale tables (Windows 11 bucket labels, `지정되지 않음` / `Unspecified`).
- `b2a476c53` visual fixes from side-by-side comparison: popover segment flex basis (no truncated `수정한 날짜`), semibold Details folder names (`fdir`), reset of the whiteboard `.opt` chip style leaking into `.fpop .opt`.
- `f32cb93ed` `TestFilesSortGroupBrowser` (Chromium, real `/fs/list`, fixed clock/timezone): 4 columns + cells, 3-click cycle on all columns, 9 date groups incl. `Unspecified` and Date-asc reversal, collapse/expand, Shift-range and Arrow keys over grouped/collapsed rows, viewPop grouping and non-Details name sort incl. a 3-column chain vs side tree, view-switch preservation, zero `/fs/list` fetches on toggles, `more: true` pill/hint with a 2,001-entry folder, reload persistence and bad-record defaults, dark/light × 1100/560/420/340 zero horizontal overflow, no console errors.

Verification (w5090, `ws/exec.locked` parallel lane, frontend built in the same job):
- `npm run verify` (both typechecks + node tests): 2840 PASS / 0 FAIL / 3 SKIP.
- L1 `go test -race -run '^TestFS(List|PathBar)'`: 11 PASS / 0 FAIL / 0 SKIP; broader FS/Files sweep 148 PASS / 0 FAIL / 5 SKIP (browser/env-only skips).
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -run 'TestFilesExplorer|TestExplorer|TestFilesSortGroup|TestReadWithWordNavServesFilesSortGroup|TestFiles'` with Playwright: `TestFilesSortGroupBrowser` and all other Files/Explorer browser tests PASS; `TestFilesMkdirBrowser` FAILS deterministically from pre-base code (`files-mkdir.browser.cjs` and the `files.js` mkdir error path are untouched in this range).
- Integrated `go test -p 2 -count=1 -short ./internal/wsdashboard/ ./internal/wsi18n/...`: `wsi18n` ok; `wsdashboard` 3 failures, none in this diff: `TestCompanionAuthoringSchemaMatchesManual` (remote sync omits `ai-docs/manuals/`), `TestCSSInfiniteAnimationBudget` (`dashboard-locks.css` `.lk-m-pulse`, pre-base `bd4b9c7df`), `TestCSSClassesDoNotCollideAcrossModules` (`.wsv-view`, pre-base `f71116b22`).
- `go vet` (linux) and `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard/`: clean.
- Visual: 14 implementation-vs-mockup capture pairs (dark/light × 1100/420 × flat/grouped/popover/cap) match after `b2a476c53`; captures kept as review artifacts outside git.
- Lite review (`code-review-lite` + `code-review-performance:medium`): both clean, no findings.

Decisions: popover controls are segmented buttons (existing fixtures index `.fpop input` by position); the extra 360px step hides Date to guarantee zero overflow in very narrow cards; cap copy reads "sorted within the first {0}" rather than the mockup's terser wording.


## Resolution (2026-12-09)

Details 4-column view, 3-click sort, Windows 8-bucket date grouping, and non-Details name sort landed on impl/develop/mauve-giver-axis (31cf61890..f32cb93ed).
