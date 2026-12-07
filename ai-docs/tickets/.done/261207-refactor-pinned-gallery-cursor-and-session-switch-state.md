---
title: "고정 갤러리 단일 커서·레이아웃 정착 및 세션 전환 파일 스크롤·줌 무부하 보존"
related:
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: context (introduced global panels, `ws.dashboard.bgal.global`, and the 3-section rail this ticket re-anchors)
  261204-feat-unified-card-dashboard-and-gallery-scroll-conversation: context (gallery/session card mount model this ticket keeps)
  261203-feat-pinned-gallery-inline-split-file-preview: context (explorer inline split preview whose reading state this ticket preserves)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 748852d71995ae83
sage-review-completeness-reviewed: 748852d71995ae83
completed: 2026-12-07
---

# Pinned gallery single cursor, layout settling, and zero-overhead session-switch reading state

## Background

Switching sessions while the Pinned Gallery (`#bgal`) is open loses the
user's place in three independent ways.

1. **Gallery blink and re-layout cascade during a warm swap.**
   `WsCards.unmount()` nulls `lay` (`cards-mount.js:238`) and marks `#bgal`
   with `data-session-hold` (`cards-mount.js:244`), whose rule hides every
   direct child of `#bgal` with `visibility: hidden`
   (`dashboard-gallery.css:47-48`): the rail and a global or system page the
   user is reading vanish for the whole fragment read and reappear on
   `releaseSessionHold()` (`cards-mount.js:249-253,312`). Boxes keep their
   size (no `0x0` collapse): the next `mount()` calls
   `onCardsMountGlobal(first)` (`cards-gallery-global.js:719-734`, reconcile
   only, no paint) and then `weave()` → `relayout()`, which assigns `lay`
   before `paintGallery()` (`cards-toolbar.js:735-740`,
   `cards-gallery-nav.js:450-467`), so no paint sees a null `lay`. Because
   `lay` was nulled, `relayout()` always reports `changed` on a swap and
   re-runs `paintGallery()`, `opt.layout(s)`, and
   `notifyGalChange("layout")` even when the geometry is unchanged.
   Separately, `bootPanes` forces `setTab("convo")` and `setCtab("convo")`
   when `live` is true, on warm swaps and cold loads; history/worktree boots
   do not enter that branch
   (agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js#L14-L28).
2. **Three competing page authorities.** The page the gallery shows is
   derived from the session's `gal.active` (per-session card record), the
   global key `ws.dashboard.bgal.global` (`cards-gallery-global.js:6,43-53`),
   and the global key `ws.dashboard.bgal.sys` (`cards.js:75`,
   `cards-gallery.js:208-214`). `G.position` (`gallery.js:313-322`) ranks a
   session page in `gal.active` above a global page, so `onCardsMountGlobal(false)`
   forces `gal.active = null` through `G.activate` to keep a global page shown
   (`cards-gallery-global.js:727-730`), and `mount()` then persists that
   (`cards-mount.js:311`): the destination session's remembered page is
   overwritten. `mount()` drops `sysActive` in every mode
   (`cards-mount.js:295`) and `curPos()` ignores `storedSys` when narrow
   (`cards-gallery.js:218`), so a system page is lost on every swap.
   `show()` writes `bgal.sys` only when entering a system page
   (`cards-gallery.js:540-543`), so a stale system id bleeds into the wide
   default of every later session whose `gal.active` is null. A cold load
   (`shLoadIn` / `shStart`, `dashboard-shell-host.js:369-391,549-599`)
   cannot resolve a stored global id until `/api/gallery/global-panels`
   answers, so it paints `ticketmap` (`G.DEFAULT_SYS`, `gallery.js:118`) first
   and jumps when the fetch lands (`cards-gallery-global.js:448-451`, wide
   mode only).
3. **Reading state is thrown away.** Session card teardown
   (`cards-mount.js:214-220`) disposes every preview/explorer card;
   `zoomByKey.clear()` (`cards-mount.js:237`, which also clears
   `wheelRawByKey`, `cards-zoom.js:5-9`) drops mockup zoom; a re-mounted
   preview resets to the top (`preview.js:150-154`, `fill()` sets
   `card.body.scrollTop = 0`) and refetches with `cache: "no-store"`
   (`preview.js:490`). Global panels survive a warm swap, but a history
   session swaps adapters requiring a local host for an unavailable placeholder;
   adapters declaring `requiresLocalHost: false` remain available
   (agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js#L374-L377)
   (`needsUnavailablePlaceholder`, `cards-gallery-global.js:374-377`), and the
   adapter unmount/remount on the way back (`cards-gallery-global.js:410-419`)
   loses their scroll and zoom. `mountGlobal` reads `card.data.zoom`
   (`preview.js:616-620`) but `normGlobalData` strips every field except
   `root`/`path`/`line` one line earlier (`preview.js:584-588,615`), so that
   hook is dead and nothing writes the field.

Owner decisions (2767) and (2768) settle the behavior; this ticket turns
them into one cursor authority, a layout that never collapses during a swap,
and a bounded in-memory reading-state store with no idle cost.

## Decisions

- **(2767)=a, owner 2026-12-07 — page kept across a session switch.**
  - Global panels and system pages (`global` / `workpanel` / `ticketmap` /
    `git`) are sticky across session switches through one authoritative
    cursor. Switching sessions while one is shown keeps it shown and never
    mutates or overwrites the destination session's saved `gal.active`.
  - Session-scoped pages (`pN` / `+`): switching while one is shown restores
    the destination session's remembered `gal.active`, falling back to
    `G.DEFAULT_SYS` in wide mode or Home (`-1`) in narrow mode when it is
    null.
  - Rejected: per-session memory of global/system pages (each session
    remembering its own global page) — a global page is not session content.
- **(2768)=a, owner 2026-12-07 — full three-axis architecture, Track A
  `ready/` promotion.**
  1. **Layout axis, re-scoped by (2768) item 1 = a (owner 2026-12-07,
     after the original premise was disproved).** The original item assumed a
     warm swap paints with a null `lay`, hides `#bgal` (`display: none`), and
     collapses boxes to `0x0`; the code rules that out (`relayout()` assigns
     `lay` before `paintGallery()`, `cards-gallery-nav.js:450-467`; the hold
     uses `visibility: hidden`, `dashboard-gallery.css:47-48`). The axis now
     fixes the three verified defects: keep `lay` across unmount so an
     unchanged swap skips the re-layout cascade; scope `data-session-hold`
     to session-owned slides through an explicit ownership marker and keep
     the outgoing session's dots until the mount's repaint, so the rail and
     a global/system page never blank; `bootPanes` keeps the narrow `board`
     tab during a warm swap instead of forcing `convo`, unless the swap
     navigates to a conversation anchor/hash. Rejected: (b) the narrow-tab
     fix alone — the sticky global page would still blink on every switch;
     (c) a measurement probe first — the code already rules the premise out.
  2. One gallery cursor `WsGallery.cursor`:
     `{ scope: "global", id } | { scope: "sys", id } | { scope: "session" }`,
     persisted as `ws.dashboard.bgal.cursor` with an in-memory mirror, with
     migration/fallback from the legacy `bgal.global` / `bgal.sys` keys.
     Mount no longer nulls `gal.active`. The last-known `globalPanels`
     snapshot lives in the parent shell's `WsShell.memo`, so a cold load
     resolves the cursor's global index on frame 0 whenever the live shell
     holds a snapshot (see (2776) for a fresh shell). Narrow mode keeps
     system pages; the stale `bgal.sys` bleed ends.
  3. Zero-idle-overhead reading state: per-card `scrollTop`, `scrollLeft`,
     `zoom`/`zoomRaw`, explorer `inlinePreview` `{ path, root, line,
     scrollTop, zoom }`, docked `.gal-pbody` scroll, and mockup
     `zoomByKey`/`wheelRawByKey`, kept in `WsShell.memo` keyed per session,
     LRU cap 64 sessions, untouched defaults omitted, no per-card global cap
     (owner sizing constraint 2026-12-07: a session can hold hundreds of
     cards). Snapshot once synchronously in `WsCards.unmount()` before
     teardown; `zoomByKey.clear()` no longer discards zoom; zoom is restored
     before `draw()` and `scrollTop` once after `fill()` (an explicit
     `d.line` jump wins). File zoom persists as `card.data.zoom` on an
     explicit zoom action only. A separate byte-capped `/fs/preview`
     response LRU in `WsShell.memo` (max 16 files, ≤ 4 MiB, enforced per
     (2779); freshness per (2769)) removes A↔B refetch flicker. Files opened from a global `explorer` panel
     (`cards-gallery-global.js:351-353`) and global panels hidden on
     `history` sessions keep scroll and zoom across transitions.
  - Rejected: keeping hidden live DOM/iframes per session (raising
    `CACHE_LIMIT`, `shell.js:103`) — VRAM/DOM growth per session; a global
    64-card metadata cap — one session's cards would evict each other;
    persistent `scroll` listeners or periodic timers to track position —
    idle cost on every card.
- **Owner engineering constraint, 2026-12-07 — strict O(1) structures.**
  Lookup, LRU touch, and eviction are O(1) in both stores: the outer store is
  a `Map` keyed by session (`get` = `delete` + `set` bump, oldest eviction
  through `map.keys().next().value`); each session's entries are a `Map`
  keyed by entry key, so a mount/draw lookup is O(1); `unmount()` visits only
  the outgoing session's mounted cards (O(K mounted)) and never scans other
  sessions. Verified: `WsShell.memo` (`shell.js:479-517`) already is a
  `Map`-backed LRU with exactly these costs (`get` re-inserts, `set`
  evicts from `map.keys().next()` while over `maxEntries` or the running
  `total` over `maxSize`, `table(k)` returns a shell-realm `Map`), so both
  stores use it; it needs no upgrade.
- **(2769)=a, owner 2026-12-07 — preview cache freshness:
  stale-while-revalidate.** The `/fs/preview` answer carries no mtime or
  etag (`fsPreviewAnswer`, `fs_routes.go:115-132`), so the cache draws the
  cached answer at once, still issues the fetch today's path issues
  (`cache: "no-store"`, `preview.js:490`), and redraws only when the new
  JSON text differs (scroll kept); a `frame` answer is never reused past its
  `ttl`; the reload action bypasses and replaces the entry. No wire or Go
  change. Rejected: (b) an mtime/etag field plus conditional `304`
  requests — a Go route change for little gain; (c) cache-only until reload
  or an age limit — an edited file could stay stale indefinitely.
- **(2770), confirmed 2026-12-07 — cursor priority over `gal.active`.**
  While the cursor is `global`/`sys`, `gal.active` keeps the session's last
  session-scope page and `curPos()` gives the cursor priority; narrow Home
  stays `gal.active === null` with a `session` cursor. Rejected: nulling
  `gal.active` on global/system navigation (today's `G.activate` in
  `show()`, `cards-gallery.js:534`, and in `onCardsMountGlobal`) — it
  erases the page (2767) requires to survive and keeps two writers of one
  fact.
- **(2771), confirmed 2026-12-07 — legacy migration.** When
  `ws.dashboard.bgal.cursor` is absent, read `bgal.global` (→ `global`) then
  `bgal.sys` (→ `sys`) once; never write or delete the legacy keys.
  Rejected: dual-write — it keeps the stale `bgal.sys` bleed alive;
  deleting — gains nothing and costs a downgraded page its last page.
- **(2772), confirmed 2026-12-07 — global-panel reading state store.** Its
  own memo `ws.gallery.global-view` (`maxEntries` 1, one shell-made table
  keyed by panel id). Rejected: a reserved `"@global"` table inside the
  64-session memo — it would take a session slot and could still be
  evicted, since `memo.set` evicts the least-recent key whatever it is
  (`shell.js:493-509`).
- **(2773), confirmed 2026-12-07 — module placement.** New
  `cards-gallery-cursor.js` (cursor, migration, global snapshot seed) and
  `cards-view-state.js` (snapshot/restore) join the cards bundle
  (`cardsScriptFiles`, `pages.go:367-380`; `asset_source_test.go:48`). The
  preview response cache stays in `preview.js` (37522 B; `PreviewScript`
  is a direct `get("preview.js")`, `pages.go:825`), which stays under
  40960 B. Rejected: growing `cards-gallery.js` (39009 B) or
  `cards-gallery-global.js` (39683 B), both within 2 KiB of the guard.
- **(2774), confirmed 2026-12-07 — zoom persistence coalescing.** A
  zoom-button step writes at once; a wheel-zoom burst writes once at its
  end through one trailing timer armed only while the burst is in flight.
  Rejected: a write per wheel tick (dozens of `localStorage`/daemon writes
  per gesture); a flush only at unmount (lost on a hard reload). (2768)'s
  no-timer rule targets idle, scroll, and switch paths, not a bounded timer
  inside an explicit zoom gesture.
- **(2775), confirmed 2026-12-07 — global preview zoom.** Persists through
  the global-panels `update` action with `data.zoom`, and `normGlobalData`
  keeps `zoom`, which makes the `preview.js:616-620` hook (2768) names live;
  global panel data lives only in the daemon store, whose
  `validatePreviewData` already keeps extra keys (`global_panels.go:677-705`).
- **(2776), confirmed 2026-12-07 — cold load without a memo snapshot.**
  The first load of a fresh shell keeps the deferred activation on the
  initial global-panels fetch, extended to narrow mode. Rejected: holding
  the first gallery paint until the fetch — blocks cold start on a network
  round trip.
- **(2777), confirmed 2026-12-07 — session key.** `cardIdentity`, not raw
  `rid`: card ids are scoped by the card record key
  `ws.dashboard.cards.<cardIdentity>` (`dashboard-board-mount.js:240`,
  `dashboard-session-reset.js:172`).
- **(2778), confirmed 2026-12-07 — memo values.** JSON strings inside
  shell-made tables, never frame objects (`shell.js:479-485`).
- **(2779), confirmed 2026-12-07 — preview cache budget.** "≤ 4 MiB" is
  `maxSize = 2 * 1024 * 1024` memo string-length units: the memo weighs a
  string by its UTF-16 length (`shell.js:490`) and a two-byte string costs
  2 bytes per unit, so this bounds memory at 4 MiB in the worst case with
  O(1) weighing. Rejected: `4 * 1024 * 1024` units (up to 8 MiB); a
  `TextEncoder` byte weigh (memo API change, O(n) encode per set).
- **(2782)=a, owner 2026-12-07 — dock shows the target page.** Keep
  today's "dock shows it" contract (`gallery.js:185-191`): dock, place,
  append, and swap (and their tree variants) switch the cursor to `session`
  and show the target page, also while a global/system page is shown.
  Undock and pin-off keep the cursor. `galSet` switches the cursor only on
  an explicit navigation flag from its caller, never by comparing
  `gal.active`, so an incidental `active` change (the `G.undock` neighbor
  fallback, `gallery.js:182-183`) never counts as navigation. Rejected:
  staying on the global/system page — the docked card lands on a session
  page the user cannot see; switching whenever `gal.active` differs — the
  undock neighbor fallback would pull the user off a global page.
- **Compatibility tier: T0** (`ai-docs/manuals/release-compatibility.md`).
  Every new surface is additive and client-side or an additive JSON field:
  - `ws.dashboard.bgal.cursor` (new `localStorage` key through the page's
    `load`/`save`): an older page never reads it; it keeps reading the legacy
    `ws.dashboard.bgal.global` (`cards-gallery-global.js:43-48`) and
    `ws.dashboard.bgal.sys` (`cards-gallery.js:208-211`), which the new page
    reads once for migration and leaves in place.
  - `card.data.zoom` on a session preview card record
    (`ws.dashboard.cards.<cardIdentity>`, `dashboard-board-mount.js:240`):
    an older page ignores the unknown field.
  - `data.zoom` on a global `preview` panel: the daemon's
    `validatePreviewData` keeps keys other than `root`/`path`/`out`
    (`global_panels.go:677-705`; update path `global_panels.go:1119-1125`);
    release `v0.55.1` also preserves extra keys by marshaling the normalized
    original map (`git show v0.55.1:agents-plugin-tool/internal/wsdashboard/global_panels.go`,
    `validatePreviewData`);
    an older page's `normGlobalData` drops it (`preview.js:584-588`).
  - `WsShell.memo` entries are in-memory only and die with the shell.
  - No daemon route, MCP surface, SSE event type, or store schema changes.

## Constraints

- **No idle cost.** No persistent `scroll`/`resize` listener, no interval or
  idle timer, no hidden live DOM or iframe retention (`CACHE_LIMIT = 1`
  unchanged, `shell.js:103`), and no disk I/O (no `localStorage`, no daemon
  write) on a session switch or a scroll. State is read from the DOM once at
  snapshot time.
- **Memo realm contract.** `WsShell.memo` values are strings, numbers, or
  tables the shell makes (`shell.js:479-485`), so nothing keeps an evicted
  frame's realm alive. Reading-state entries are JSON strings inside a
  `memo.table(<session key>)` map; the preview response cache stores the
  answer's JSON text; the global-panels snapshot is a JSON string. No frame
  object, DOM node, or closure goes into the memo.
- **Session key** is `cardIdentity` (`"wt:" + worktree` or `rid`,
  `dashboard-session-reset.js:172`, `dashboard.js:60`), the same identity
  as the card record key; card ids are scoped by it.
- **File-size guard.** `git.merge` warns past 40 KiB per source file
  (`.gitattributes`, owner (1720)=a). Current sizes: `cards-gallery.js`
  39009 B, `cards-gallery-global.js` 39683 B, `cards-mount.js` 24663 B,
  `cards-toolbar.js` 43079 B, `preview.js` 37522 B, `files-dom.js` 41560 B.
  New logic does not grow the files already near or past the guard; see
  (2773).
- **Out of scope.** Conversation-column scroll restore (owned by
  `dashboard-session-view.js` / `dashboard-convo-scroll.js`); board card
  anchor restore (`dashboard-board-anchor.js`); daemon `/fs/preview`
  semantics; terminal and web card state; cross-shell-reload persistence of
  reading state (the memo dies with the shell by design).
- Implementation conventions: `ai-docs/manuals/performance.md`
  (memory-first state, no I/O on interactive paths),
  `ai-docs/manuals/testing.md` (event-driven waits, no sleeps),
  `ai-docs/manuals/dashboard-style.md` (the `data-session-hold` selector
  change in `dashboard-gallery.css:48`), `ai-docs/manuals/release-compatibility.md`.

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Art

- `dashboard-session-view.js:24-29` `shellMemo(name, maxEntries, maxSize)`:
  resolves `window.top.WsShell.memo` from a session frame, with the
  frame's own `WsShell` as fallback; `boardHeightCache()` (`:34-38`) is the
  per-session `memo.table(...)` pattern, and `boardOffsetSave()` (`:46-51`)
  the string-valued pattern.
- `saveSessionView()` (`dashboard-session-view.js:59-72`, exposed as
  `wsSaveSessionView`) is what the shell calls before a cold load of a
  cacheable frame (`dashboard-shell-host.js:551-553`); the cold-path
  snapshot hooks there.
- `G.position` / `G.activate` / `G.resolveSlot` (`gallery.js:313-341`) are
  the pager model the cursor feeds.

## Prior Decisions

- d9b7c2fd (2026-12-04, commit): "Kept cards-gallery-global.js as a single-IIFE closure fragment" — bearing: constrains
- cf6f2564 (2026-12-05, commit): "Unified relayout() in cards-gallery-nav.js so topology (canFitFourCol -> data-pincol/data-gal) and --bgal-w/--bgal-eff-w resolve before applyConvo()" — bearing: constrains
- 30193cd8 (2026-12-05, commit): "Parameterize the existing renderer with view contexts rather than duplicating split code." — bearing: constrains
- bc980510 (2026-12-05, commit): "Unifies conversation top gallery strip and center pinned gallery controller" — bearing: supports
- f2b94588 (2026-12-05, commit): "Exempts pinned and conversation-docked gallery cards from the main board state filter" — bearing: constrains
- 1dc00038 (2026-12-03, commit): "261203-feat-pinned-gallery-inline-split-file-preview" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | cards-mount.js, cards-gallery.js, cards-gallery-global.js, preview.js, files-dom.js, pages.go, dashboard-gallery.css |
| scope.surface | cross-module | WsGallery cursor, WsCards kind hooks, WsPreview and WsShell.memo integration |
| scope.new_public_symbol | yes | Proposed WsGallery.cursor shared browser API |
| scope.new_type_contract | yes | Cursor tagged union and kind viewState/restoreView contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/gallery_model_test.go, gallery_browser_test.go, board_swap_profile_browser_test.go |
| complexity.reuse_points | confirmed | Read shell.js memo, gallery.js position/activate, preview.js createPane, files-dom.js inlinePreview |
| complexity.side_effect_risk | high | Mount, teardown, persistence and global adapter lifecycle change together |
| risk.correctness | high | Cursor priority, async preview restore and eviction must preserve session isolation |
| risk.fit | moderate | All queue items settled 2026-12-07; layout axis re-scoped to verified defects by (2768) item 1 |
| risk.test | high | Browser checks of transient layout, warm/cold lifecycle and zero-idle-cost constraints |
| risk.security_or_contract | moderate | Cached frame capability URLs expire; additive zoom persistence must preserve legacy records |

## Phases

### Phase 1: Stable gallery layout and single cursor authority

Goal: a warm swap never blanks the rail or a global/system page the user
is reading, re-runs layout only when geometry changes, and one cursor
decides whether the shown page is global, system, or the session's own.

- **Layout** ((2768) item 1). `unmount()` keeps `lay` (page geometry, not session
  state), so the mount's `relayout()` reports `changed` only when the
  geometry really changed, and an unchanged swap skips the extra
  `paintGallery()` / `opt.layout(s)` / `notifyGalChange("layout")`.
  `data-session-hold` (`cards-mount.js:244,249-253`,
  `dashboard-gallery.css:48`) masks only session-owned slides (user pages
  and `+`); the rail, global slides, and system slides stay visible (the
  gallery stays `inert` during the hold, as today, `cards-mount.js:243`). `data-page` marks user, plus, system, and global slides alike
  (`cards-gallery.js:240-241,287-314,591`, `cards-gallery-global.js:308`),
  so the selector needs an explicit session-ownership marker. The
  outgoing session's page dots (`cards-mount.js:231-236`) stay in the rail,
  inert, until the mount's `paintGallery()` replaces them (its unseen-dot
  sweep, `cards-gallery.js:424-430`), so the rail does not shrink and
  regrow during the fragment read.
- **Narrow tab.** `bootPanes` (`dashboard-lifecycle.js:14-28`) keeps the
  current `data-tab` during a warm swap when it is `board`; a cold load, or
  a swap whose destination carries a conversation anchor/hash, still selects
  `convo`.
- **Cursor.** `WsGallery.cursor` (in-memory mirror) plus
  `ws.dashboard.bgal.cursor`. `curPos()` derives the position from the
  cursor first: `global` → `G.globalPos` of the id when present in
  `globalPanels`; `sys` → that system page in both wide and narrow mode;
  `session` (or a global id no longer present) → `G.position` over the
  session's `gal` with the (2767) fallbacks. `show()` writes the cursor on
  user navigation only. Mount reads the cursor and never writes it, never
  calls `G.activate` to clear `gal.active`, and never persists a changed
  `gal.active`. `globalActive`, `storedGlobal`, `sysActive`, `storedSys`,
  `loadSysActive`/`saveSysActive`, and `loadGlobalActive`/`saveGlobalActive`
  are replaced by the cursor; the `applyGlobalSnapshot` initial-fetch
  activation (`cards-gallery-global.js:448-451`) reads the cursor.
- **`galSet` keeps the cursor.** `galSet` (`cards-gallery.js:502-511`)
  today clears `globalActive`/`sysActive` and saves a null global whenever
  the new model's `gal.active !== null`, which was safe only while
  global/system navigation nulled `gal.active`. Under (2770) `gal.active`
  stays non-null while the cursor is `global`/`sys`, so per (2782) `galSet`
  takes an explicit navigation flag and writes the cursor `session` only
  when its caller passes it; it never compares the new `gal.active` with the
  old one. Callers pass the flag for a dock, place, append, or swap (and tree
  variants) and for an explicit `G.activate`: the pin-on branch of
  `cards-unit.js:171,528`, the dock/place/append branches of
  `cards-drag.js:18,53-54,70-74`, and the activations at
  `cards-drag.js:49,341` and `cards-unit.js:199`. Undock-only calls (the
  pin-off branch of `cards-unit.js:171,528`, the undock branches of
  `cards-drag.js:22,52`) pass no flag and keep the cursor, even when
  `G.undock` moves `active` to a neighbor page.
- **Frame-0 cold restore.** Every applied global-panels snapshot is written
  to the shell memo as JSON text; a cold mount seeds `globalPanels` from it
  before the first paint, so a `global` cursor paints its page on frame 0
  whenever the live shell holds a snapshot; the live fetch then reconciles.
  A load with no snapshot (the first load of a fresh shell) follows (2776).
- Retire: `BGAL_SYS_KEY`/`BGAL_GLOBAL_KEY` writers, the `G.activate` call
  in `onCardsMountGlobal(false)`, the `sysActive = null` reset in
  `mount()`, and the unconditional global/system reset in `galSet`.

Verification:
- Model tests (`gallery_model_test.go` or the cursor module's test) cover
  the cursor → position mapping for every scope × narrow/wide, a vanished
  global id, legacy-key migration, that resolving a cursor never changes
  `gal.active`, and (2782): a dock, place, append, or swap with the
  navigation flag switches a `global`/`sys` cursor to `session` and shows
  the target page, while an undock or pin-off without it keeps a
  `global`/`sys` cursor, including an undock that empties the remembered
  page and moves `active` to a neighbor.
- Browser tests (`gallery_browser_test.go` / `board_swap_profile_browser_test.go`
  family, run on w5090 per the worker notes): (a) warm swap A→B while a
  global page is shown keeps it shown and B's stored record keeps its prior
  `gallery.active`; (b) same with a system page in narrow mode; (c) warm
  swap while a session page is shown shows B's remembered page, else the
  wide/narrow fallback; (d) during a warm swap with unchanged geometry the
  rail and an active global page stay `visibility: visible` with a
  non-zero box throughout the hold, `#bgal.hidden` never changes, and the
  page's `opt.layout` callback does not fire; (e) a narrow user on the `board` tab stays on it;
  (f) a cold load (`shLoadIn`) with a `global` cursor, while the live shell
  holds a global-panels memo snapshot, never sets `data-sys-active` before
  `data-global-active` is set; (g) the first load of a fresh shell (no
  snapshot) paints without waiting on the fetch and activates the global
  page when the initial fetch lands, in wide and narrow mode alike (2776);
  (h) undocking or pinning off a card while a global page is shown keeps
  that page shown, also when it empties the remembered session page; docking
  a card while a global page is shown shows the card's new session page
  (2782).

### Result (60f90ed58) - 2026-12-07

- Landed (78f351c6b..60f90ed58: d27c539b8, 60f90ed58):
  - The pure cursor model `G.normCursor` / `parseCursor` / `cursorFromLegacy` / `cursorPos` lives in `gallery.js`.
  - The new `cards-gallery-cursor.js` holds:
    - the cursor mirror (`galCursor`, `loadCursor`, `setCursor`, `curPos`), persisted as `ws.dashboard.bgal.cursor`;
    - a one-time read of the legacy `bgal.global` / `bgal.sys` keys, which are never written or deleted;
    - the global-panels snapshot memo `ws.gallery.global-panels`, which seeds cold loads before paint.
  - `WsCards.cursor()` returns a copy of the cursor.
  - `galSet(g, moved, nav)` switches the cursor only on an explicit navigation flag passed by its dock, place, append and swap callers (2782).
  - Mount keeps `lay` and session `gal.active` and performs no persistence (2767).
  - `data-session-hold` is scoped to session-owned slides, and the outgoing session's dots stay until the repaint.
- Decisions:
  - `dashboard-lifecycle.js` gains a `sessionBooted` closure flag that separates cold boot from a warm swap; `swapBoot` is also true during the initial boot, so it could not serve.
  - A warm swap keeps the narrow `board` tab unless the destination carries an `#entry` / `#ws-topic` hash.
  - The saved-draft tab semantics are unchanged.
  - Existing tests that encoded write-on-mount, the full-gallery hold, or cleared legacy keys were updated to the (2767), (2768) item 1 and (2771) contracts. `TestGalleryGlobalPanelsBrowser` binds the alert-history store.
- Verification (w5090, frontend built inside the test command):
  - `TestGalleryCursorBrowser` PASS (a)-(h) at widths 2560 and 700, skipped 0.
  - PASS: `TestGalleryBrowser` 112.79s, `TestSessionSwapBrowser` 67.92s (1/280/1000 topics), `TestGalleryGlobalPanelsBrowser` 59.04s, `TestAlertHistoryBrowser` 10.04s.
  - PASS: model, contract, assembly and source-map tests.
  - `go test ./internal/wsdashboard -short` ok 100.194s; `go vet` clean.
  - The full browser suite outside `-short` is red at base too: 41 unrelated tests reproduced as failing at base 78f351c6b and were not touched, including `TestGalleryLaunchBrowser`, `TestSessionSwapCancelFallback`, `TestWhiteboardEffectsViewPreviewBrowser` and `TestLinkFolderBrowser`.

### Phase 2: Reading-state store and preview response cache

Depends on Phase 1 (the cursor decides which global slide is shown, and
the mount order the restore hooks into).

- **Store.** `shellMemo("ws.gallery.view", 64, 0)`; `.table(cardIdentity)`
  per session (a `table()` read bumps the session); entries keyed
  `c:<cardId>` (session card), `p:<ref>` (docked `.gal-pbody`), `z:<mockup
  key>` (mockup zoom/raw), each a JSON string. An entry equal to the
  defaults (`scrollTop === 0 && scrollLeft === 0 && zoom === 1 &&
  !inlinePreview`) is deleted rather than stored. Global panels use the
  same entry scheme in the separate memo `ws.gallery.global-view`
  (`maxEntries` 1, one shell-made table keyed by panel id, (2772)).
- **Memo access.** The Prior Art `shellMemo` is local to the dashboard
  page script's closure (`dashboard-session-view.js:24-29`), which neither
  the cards bundle nor `preview.js` (a separate script, `pages.go:825`) can
  call. The cards bundle and `preview.js` each carry the same lookup
  (`window.top.WsShell.memo` when same-origin, else `window.WsShell.memo`,
  else no store and no caching) as a small local helper.
- **Kind interface.** A kind may offer `viewState(card)` → plain object or
  null and `restoreView(card, state)`; the preview kind (scroll, zoom/raw)
  and the explorer kind (inline preview `{ path, root, line, scrollTop,
  zoom }`, `files-dom.js` inline preview) implement it; this is a proposed snapshot shape. Today
  `c.inlinePreview` exposes methods `preview`, `previewState`, `pinned`,
  and `destroy`; its private pane exposes `current()` as `{ path, options }`
  and `close()` returns `{ path, options, zoom? }`. Scroll/raw zoom stay
  on the private view (agents-plugin-tool/internal/wsdashboard/assets/files-dom.js#L566-L594;
  agents-plugin-tool/internal/wsdashboard/assets/preview.js#L689-L733). The framework owns
  `.gal-pbody` scroll and mockup zoom.
- **Snapshot.** Once, synchronously, at the top of `WsCards.unmount()`
  before teardown (`cards-mount.js:214`), over the mounted cards only. A
  card whose stored state is still pending (its restore waits on `fill()`)
  or whose scroller cannot report a live offset (`display: none`, or skipped
  by `content-visibility`) carries its pending/stored entry forward
  unchanged rather than reading the DOM, so a quick A→B→A→B switch never
  erases a saved position; also
  from `wsSaveSessionView` for the cold path; and for a global panel just
  before its adapter unmounts (`unmountGlobalEntry`, the history-placeholder
  transition at `cards-gallery-global.js:410-413`).
  `zoomByKey.clear()` stays as the teardown of the live map, after its
  entries are snapshotted.
- **Restore.** On mount, a card's entry restores zoom before `draw()` and
  `scrollTop`/`scrollLeft` once after `fill()` replaces the unconditional
  reset at `preview.js:153`; a `d.line` jump (`jump()`, `preview.js:168-173`)
  overrides the stored scroll. Mockup zoom re-seeds `zoomByKey` /
  `wheelRawByKey` before frames mount. A global panel remounted after the
  history placeholder restores the same way.
- **Zoom persistence.** An explicit zoom action writes `card.data.zoom`:
  a session card through its kind's `save` (card record); a global preview
  through the global-panels `update` action with `data.zoom`, and
  `normGlobalData` keeps `zoom` so `preview.js:616-620` becomes live.
  Coalescing: see (2774).
- **Preview response cache.** `shellMemo("ws.preview.answers", 16,
  <budget per (2779)>)`, key `<session key>\n<root>\n<path>` (`out` cards and
  attachments excluded), value the answer's JSON text (the memo weighs a
  string by its UTF-16 code-unit length, not encoded bytes, `shell.js:490`; an answer over that length budget is not
  stored, `shell.js:496`). The reload action (`preview.js:133`) bypasses
  and replaces the entry. Freshness per (2769): `load()` (`preview.js:497-517`)
  draws a cached answer at once, still issues `ask()`, and redraws only when
  the new JSON text differs from the cached text (keeping scroll); a cached
  `frame` answer older than its `ttl` is dropped, not drawn; a `none` or
  failed answer is never cached.

Verification:
- Browser tests: (a) A→B→A warm swap restores a scrolled preview's
  `scrollTop` and zoom, an explorer inline preview's file/scroll/zoom, a
  docked page body's scroll, and a mockup's zoom; (b) a card at its
  defaults leaves no entry (memo table size check); (c) a 65th session
  evicts the oldest session only, and a session with 300 cards keeps all
  300 entries; (d) a global preview's scroll/zoom survives a live → history
  → live swap; (e) zoom via the zoom buttons survives a cold reload through
  `card.data.zoom` for a session card and a global preview; (f) A→B→A
  draws the cached preview answer before any `/fs/preview` response
  arrives; (g) instrumentation during a swap and during scrolling records
  no `scroll` listener added, no `localStorage.setItem`, and no new timer
  outside an active zoom gesture.
- Go tests for the global-panels update keeping `data.zoom` on a preview
  panel (`global_panels` test family).

### Result (c88a4084f) - 2026-12-07

- Landed (60f90ed58..c88a4084f: 0f61073d8, 4685101d3, bb14b7158, 0cb733bf5, 2c25a0162, c88a4084f):
  - The new `cards-view-state.js` keeps reading state in two memos:
    - `ws.gallery.view` (64 sessions, one `cardIdentity` table each, entries `c:` / `p:` / `z:`);
    - `ws.gallery.global-view` (maxEntries 1).
  - Entries left at their defaults are deleted.
  - Kinds expose `viewState` / `restoreView`, and `restoreView` runs before `k.open`. They cover:
    - preview scroll, zoom and raw zoom;
    - the explorer inline preview `{path, root, line, scrollTop, zoom}`;
    - docked `.gal-pbody` scroll;
    - mockup `zoomByKey` / `wheelRawByKey`.
  - Zoom is persisted to `card.data.zoom` (session) and to the global-panels `update` with `data.zoom`; `normGlobalData` keeps `zoom`. A wheel burst writes once at its end through one timer armed only while the gesture runs (2774).
  - The `/fs/preview` cache `ws.preview.answers` (16 entries, 2 Mi units) is stale-while-revalidate (2769). It skips `none` and failed answers, honors a `frame` answer's ttl, and the reload action bypasses it.
  - No listeners, no idle timers, and no swap- or scroll-time `localStorage` writes.
- Lead decisions, each a deviation from or refinement of the phase text:
  - **Snapshot entry point:**
    - `WsCards.snapshotView()` runs first in `resetBoardCards()`, ahead of the WsTerm / WsWeb / WsPreview teardown, which would otherwise clear pane state before `unmount` ran. The existing teardown order is kept.
    - `wsSaveSessionView` also snapshots the mounted global panels for the cold path.
    - `WsCards.unmount()` keeps a guarded snapshot for its direct callers.
  - **Docked card bodies:** `.gal-pane > .bcard > .bc-in > .bc-body` and `.gal-global-page > .bcard > .bc-in > .bc-body` opt out of `content-visibility: auto` (precedent: the `.gal-pbody` rule). Chromium's skip/unskip natively reset scroll even within one session, and a temporary synchronous reveal was tried and failed. Board cards keep `auto`.
  - **Topic pending scroll:**
    - It is kept until the body has enough scroll range and is replayed from the existing decorate/wrap hooks.
    - When the history fill completes with the range still short, it is applied clamped, once.
    - An explicit wheel or scroll key drops it.
  - **Cache value and key:** the value is `<fetchedAtMs>\n<answer JSON>` in one memo, so the frame ttl survives a cold reload without a second LRU drifting out of step. The key appends the answer-affecting `text=1` variant.
  - **Interrupted wheel burst:** a burst cut off by a session swap is not persisted durably. The warm memo keeps it, and (g) forbids swap-time writes.
  - **Test change:** `TestGalleryInlinePreviewBrowser` now expects the open inline file to reopen on a same-id warm remount; its disposal assertions are kept.
- Review (code-review-lite, one pass): 1 Important, fixed in c88a4084f. A changed cache revalidation overwrote a pending hidden scroll restore; it now keeps the pending state, and a chained regression test covers it.
- Verification (w5090, frontend built inside the test command):
  - `TestGalleryViewStateBrowser` PASS (a)-(g) plus the wheel case, skipped 0.
  - `TestGalleryViewStateHelpers` 11/11, skipped 0.
  - PASS: `TestHTMLPreviewZoomContracts` 8/8 and `TestGlobalPanelsPreviewUpdateKeepsZoom`.
  - Regression browsers PASS: Gallery, Cursor, GlobalPanels, InlinePreview, SessionSwap, FileCardThreeState, FSPDF, explorer and jank/frame.
  - `-short` ok 94.364s; `go vet` clean.
  - Sizes: `preview.js` 40212 B; `files-dom.js` 41409 B, below its base of 41560; `cards-toolbar.js` and `dashboard-shell-host.js` unchanged.
