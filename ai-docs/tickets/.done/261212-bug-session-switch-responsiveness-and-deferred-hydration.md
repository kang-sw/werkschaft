---
title: "세션 전환 응답성 개선: 카드 조립·수화 분할, 파일 Git 조회 분리, 숨겨진 패널 지연 로드 및 조각 캐시 재사용"
related:
  261212-bug-whiteboard-scroll-and-switch-layout-batching: prior Track 2 scroll and geometry batching; this ticket resolves the remaining session-switch boot, hydration, and backend bottlenecks
  261212-bug-audit-readpage-archive-storm-and-raw-cap-trap: sibling Daemon Perf 1; owns audit backend paging (disjoint)
  261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll: sibling Daemon Perf 2; owns page_reader/snapshot_cache/file_cache internals (coordinate freshness hook without conflicting edits)
  261212-bug-daemon-resident-memory-watchers-and-lead-parking: sibling Daemon Perf 3; owns folder watchers, lead parking, and lazy rings (respect memory-budget discipline)
  261212-feat-chat-panel-chronological-stream-and-sumi-rework: parallel peer ticket; owns conversation stream, dashboard.tmpl:409-515, dashboard-audit*.js, and dashboard-board.js:180,257 wbFoldSync removals (disjoint)
  261210-feat-electron-ctrl-r-card-routing: ready; shares files-dom.js explorer refresh and cards-mount.js / dashboard-shell-host.js reloadFocusedCard; coordinate by rebase per (3696)
  261212-feat-desktop-status-camera: ready; routes some draft writes to a separate protected IndexedDB store via dashboard-drafts.js; Contract 3 flush must await them per (3696)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7e22d6d959aec52d
sage-review-completeness-reviewed: 7e22d6d959aec52d
completed: 2026-12-13
---

# Session-Switch Responsiveness: Chunked Card Mount & Hydration, Async File Git Marks, Deferred Panel Loading, and Validated Fragment Reuse

## Background

After landing Track 2 (`261212-bug-whiteboard-scroll-and-switch-layout-batching`, commit `87412cab5fbe`), whiteboard scroll responsiveness improved markedly, but switching between sessions in the dashboard remained sluggish (~2–3 s of main-thread saturation).

Chrome DevTools performance profiling of two back-to-back session switches (`Trace-20261212T155936.json.gz`, running live daemon `87412cab5fbe`, PID `35316`) combined with source inspection revealed four concrete bottleneck groups:

1. **Full iframe reload fallback on Switch 1:** Switch 1 fell back to a full iframe leave/reload (`shLeave` → `shDrop`), loading 646 KB HTML with 940 ms `ParseHTML`, 318 ms JS compile, a 757.5 ms `bootSession()` Long Task, and 9 Long Tasks totaling 1,660 ms; trailing `stubSettle`/`overflowYOf` (237 ms) delayed the next switch's `pointerdown` by 108 ms. `holdsDraft()` (`dashboard-session-swap.js:25`) rejects CSR whenever any draft exists, even though `dashboard-drafts.js` already persists text, answers, attachments, and queued deliveries.
2. **Synchronous card mount & unbounded hydration settlement on Switch 2 (CSR):** Even when CSR succeeded (249 ms fragment fetch, 181 KB gzipped / 932 KB raw JSON), the browser main thread remained 95–100% saturated for 2,920 ms across 18 Long Tasks totaling 2,078.6 ms:
   - Fragment writes and all of `bootSession()` (`cards-mount.js`, `cards-toolbar.js:822`, `cards-unit.js`, `cards-drag.js:544`, `dashboard-board-mount.js`, `cards-view-state.js:109`, `cards-scroll.js:59`) run synchronously before the first yield, causing a 527.6 ms Long Task (`UpdateLayoutTree` 320.5 ms).
   - `stubSettle()` (`dashboard-board-stub.js:235`) and `virtualHydrate()` (`dashboard-board-virtual.js:279`) lack a complete per-topic work/time budget; `wswhiteboard/assets/stream-view.js:664,675` (`snapshot().scroller()`) evaluates `p.scrollHeight > p.clientHeight || ownsBody(p)` before checking `ownsBody(p)` and bypasses the persistent `scrollerOf()` cache, triggering 237–251 ms and ~15× 50–125 ms Long Tasks (`overflowYOf` 153.6 ms, `clientHeight` 122.1 ms).
   - Immediate WebSocket `onmessage` → `applyRegions` added another 137.7 ms synchronous Long Task despite existing `?h=` region-hash deduplication (`dashboard-stream.js:886,895`), requiring baseline hash/windowing attribution before changing wire protocols.
3. **Synchronous Git subprocesses in `/fs/list` and heavy eager switch requests:**
   - `handleFSList` (`agents-plugin-tool/internal/wsdashboard/fs_routes.go#L359-L371,L387-L435,L559-L583`) synchronously runs `git rev-parse --show-prefix`, `git status --porcelain=v1 -z`, and `git check-ignore -z --stdin` (`fs_routes.go:272-279,365-369,387,433`), taking 1.36–1.50 s per request on Windows under corporate AV (AhnLab V3).
   - `framedPageFor` (`fragment_route.go:150,162,171`) unconditionally calls `renderFresh` (`stream_render.go:176-210`), renders the full framed HTML document (`fragment_route.go:239`), and tokenizes it to extract 4 slots (`:243,:285`).
   - `/closed?from=30` (`dashboard_page.go:497-507`, `projection.go:220`) passes the full display projection to `BuildProjectedView` with `ClosedWindow` (the history branch builds selected topics and scans cross-topic metadata: `agents-plugin-tool/internal/wswhiteboard/history_view.go#L9-L41,L44-L143`) (377 KB, 426–678 ms), and `/board/topics` (`board_topics_route.go:41,46,90`) selects and marshals JSON for up to 512 requested names before ETag revalidation (server cap: `agents-plugin-tool/internal/wsdashboard/topic_history_route.go#L17-L18`; client batch is 64: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L5`) (434 KB, 619 ms).
   - Switch boot also triggers ~20+ immediate requests across explorer/preview, closed topics, board stubs, tracker summary, global panels, terminals, bootstrap-prompt, bg-exec monitor, composer-exec, user-commands, and companion packs.

## Decisions

- **(3669)=a (Owner confirmed 2026-12-12):** Start full session-switch responsiveness scope in parallel with Daemon Perf 1–3, covering (1) frontend card mount/restoration chunking and hydration pacing, (2) deferred hidden-panel loading and decoupling synchronous Git status from file listing, and (3) fragment reuse and relaxing unnecessary full iframe reload fallback.
  - *Rejected:* Deferring fragment/CSR fallback to a second ticket (`b`) or waiting until Perf 1–3 finish before starting (`c`).
- **(3670)=a (Owner confirmed 2026-12-12):** Replace the blanket `holdsDraft()` CSR rejection (`dashboard-session-swap.js:25`) with an async safe-to-swap preparation gate: flush draft persistence first (`dashboard-drafts.js`), allow CSR only when persistence completes cleanly and no unsaved file preview / in-flight delivery error remains, and fall back to full leave/prompt on persistence failure, timeout, or unsaved editor state.
  - *Rejected:* Keeping the blanket draft rejection that always forces full iframe reload whenever any draft exists (`b`), or naively dropping `holdsDraft()` without awaiting persistence success (risk of silent draft loss after the 1500 ms swap save bound).
- **(3671)=a (Owner confirmed 2026-12-12):** On session switch, load only visible critical surfaces immediately (conversation, visible whiteboard cards, and open Files pane filenames without waiting for Git); populate Git status/ignore/deleted overlays asynchronously via `/fs/git-marks`, trickle nearby offscreen whiteboard topics in small visibility-prioritized idle batches, and defer non-visible auxiliary panels (closed Files, unopened Tracker, Terminals, User Commands, Background Exec HUD, Companion Packs where safe) until opened or post-settle idle. Exclude `dashboard-audit.js` / `dashboard-audit-rows.js` from this ticket to stay disjoint from `chat-panel-rework`.
  - *Rejected:* Keeping all eager switch-time background fetches (`b`).
- **(3672)=a (Owner confirmed 2026-12-12):** Restore saved card geometry, docking/fold state, and reserved body heights immediately before exposing the switched session, deferring offscreen card body controls/content until visible or idle; make searching or jumping to an unhydrated topic hydrate incrementally asynchronously (with brief loading feedback if needed) instead of synchronous all-queue `stubFlush()`.
  - *Rejected:* Retaining synchronous full-queue `stubFlush()` on search/jump (`b`).
- **(3673)=ok (Owner acknowledged 2026-12-12):** Deliver as one combined ticket (`261212-bug-session-switch-responsiveness-and-deferred-hydration`) with four phases (Contract & Baseline Instrumentation → Go Backend → Frontend Scheduling & Deferred Hydration → Integrated Verification).
  - *Rejected:* Splitting Go and FE into separate tickets, which would fragment coupled additive HTTP contracts without reducing merge risk.
- **(3674)=ok (Owner acknowledged 2026-12-12):** Add `/fs/list?marks=0` (bypassing **both** `gitStatus` [the status helper is named `gitMarks` in `fs_routes.go`] and `gitIgnored`) plus `/fs/git-marks` backed by a bounded short-TTL RAM cache with singleflight, daemon-write invalidation, full root/local/LAN/`listingGitAllowed` authorization enforced before cache hits, and client-side session/root/dir/navigation-generation guards plus distinct pending vs clean/not-ignored representation. Warm `/fs/list?marks=0` target is `<5 ms` measured warm-path (not an unconditional cold-filesystem guarantee).
  - *Rejected:* Suppressing only `gitMarks` (leaving `gitIgnored` spawning `git check-ignore`/`rev-parse`) or relying solely on parent directory mtime (which misses edits to existing file contents and Git index changes).
- **(3675)=ok (Owner acknowledged 2026-12-12):** Introduce a validated switch-read path for session fragments (preserving `renderFresh` for correctness-sensitive paths per commit `6dcc892c7a`) and a direct fragment-envelope builder avoiding full-doc HTML render/tokenization; instrument baseline per-region byte composition, first-WS `?h=` mismatch attribution, and Server-Timing for auxiliary endpoints; optimize `/closed` requested-window rendering and add bounded early-ETag caching for `/board/topics`.
  - *Rejected:* Weakening `renderFresh` globally (breaks `6dcc892c7a` fresh-snapshot invariant and risks conflicting with Perf 2's `page_reader.go`/`snapshot_cache.go`) or inventing a brand-new WS cursor protocol before root-causing the 137.7 ms patch against existing `?h=`/`rowresume` logic.
- **(3676)=ok (Owner acknowledged 2026-12-12):** Chunk `bootSession()`/`mountBoardCards()`/`place()`/`decorateTopic()` and `stubSettle()`/`virtualHydrate()` into frame-budgeted read-then-write slices with mount/session generation cancellation, and reorder `ownsBody(p)` ahead of `p.scrollHeight > p.clientHeight` in `wswhiteboard/assets/stream-view.js` `snapshot().scroller()`.
  - *Rejected:* Keeping monolithic synchronous boot/settlement loops or relying solely on Track 2's history-only 64-row cap.
- **(3677)=ok (Owner acknowledged 2026-12-12):** Maintain **T0** release compatibility (`ai-docs/manuals/release-compatibility.md`), keep shell iframe pool limit `≤1` (`dashboard-shell-host.js:312`), and enforce strict disjoint file ownership from Daemon Perf 1–3 and `chat-panel-rework`.
- **(3689) [announced] (auto-confirmed; lead acknowledged 2026-12-12):** Exclude `internal/wsdashboard/frame_window.go` from this ticket's Phase 2 optional edit set. `chat-panel-rework` Phase 1 owns it (simplifies `entryWindowStart` after retiring absorbed turn spans, per that ticket on `impl/develop/ticket-chat-panel-rework`), and (3677) requires strict disjoint file ownership. Any `/fragment` windowing fix proven by Phase 1 must land outside `frame_window.go`; if none is possible, record a follow-up instead.
- **(3690) [technical] (auto-confirmed; lead acknowledged 2026-12-12):** `/fs/git-marks` takes the same `dir` (+ optional `root`) query parameters as `/fs/list`, not `path`. The overlay addresses the same directory with identical root admission, so reusing the listing's parameter names lets `files.js` reuse its listing query builder. `path` stays reserved for file-addressed routes (`fsURL` builds `?path=`).
  - *Rejected:* `?path=<dir>` — this diverges from the directory-listing contract with no benefit.
- **(3691) [announced] (auto-confirmed; lead acknowledged 2026-12-12):** The validated switch-read still performs the `fresh=true` snapshot read that `renderFresh` performs. It compares the fresh inputs with the existing publication's inputs (broker dependency watermark, `generation`/`fullGeneration`, page stamp, asset digest, language/theme, session identity), as `refreshPage` already does for SSE (`stream_render.go` `refreshPage`), and reuses only the **render** on a full match; otherwise it falls back to `renderFresh`. Citation: (3675) rejects weakening the `6dcc892c7a` fresh-snapshot invariant. No per-snapshot revision exists (`wslive.Snapshot` and `SnapshotCache` expose none), and adding one means editing Perf 2-owned `snapshot_cache.go`. The switch-read entry is separate from `framedPageFor`, because the `?frame=1` page route (`page_routes.go` `framedPageFor` caller) shares it and `page_routes.go` is not owned here. The comparison set is refined by (3698).
  - *Rejected:* Reuse keyed on the page stamp or `Session.Rev` alone. That would silently accept staleness up to the `SnapshotCache` window or the index re-read cadence. Also rejected: adding a snapshot revision counter in `snapshot_cache.go` (Perf 2-owned).
- **(3692) [announced] (auto-confirmed; lead acknowledged 2026-12-12):** The safe-to-swap gate replaces only the swap predicate `window.wsCanSwapSession` (`dashboard-session-swap.js`, `swapCapable()` block), which the shell reads synchronously in `shSwappable` (`dashboard-shell-host.js`). `shSwappable` and its `shOpen` caller become async. `holdsDraft()` stays unchanged for assets reloads, mode reloads, and the shell's `wsHoldsDraft` check. The gate reuses `wsPrepareSessionLeave` (`dashboard-drafts.js`) and adds the bounded timeout Contract 3 requires. Beyond `draftUnsaved`, outbox, and dirty-preview state, the gate also treats as non-durable blockers: (a) any `WsBoardNotes` entry with text that the committed draft does not represent (`panel:` note keys and notes on stubbed/deferred topics, which `readAnswers` never scans), and (b) an open `BoardPopupComposer`. Citation: (3670) allows CSR only when no unsaved state remains; `resetSession` clears `WsBoardNotes` on swap; `stream_page_browser_test.go` locks "stored board notes hold a session" and "an open unsaved popup holds a session".
- **(3693) [technical] (auto-confirmed; lead acknowledged 2026-12-12):** `/fs/list?marks=0` sets `marksPending: true` on every listing that honors `marks=0` without calling `listingGitAllowed(full)`. `/fs/git-marks` then runs `listingGitAllowed` authoritatively before its cache lookup and answers `gitAllowed: false` when Git is not allowed. This is chosen over memoizing `listingGitAllowed` per root because it keeps the critical-path listing free of `EvalSymlinks` and the `d.index.Sessions()` clone (a Perf 2 hotspot in Perf 2-owned `index.go`) and keeps the authorization result uncached. The cost is one cheap off-critical-path overlay request for directories where Git is not allowed. Phase 1 measures the cost of `listingGitAllowed`.
- **(3694) [technical] (auto-confirmed; lead acknowledged 2026-12-12):** At the 2,000-entry cap, the client merges the overlay's `deleted` entries into the `marks=0` entries, re-sorts with the listing order, and re-cuts at the overlay's additive `limit` (`fsListMax`). It sets `more = listing.more || mergedCount > limit`. The result exactly matches an omitted-`marks` listing, because any on-disk entry kept in the top N of (on-disk ∪ deleted) is also in the top N of on-disk alone. The overlay's `deleted` list is not cut by the `marks=0` listing's cap (its own bound and the overlay `more` flag are set by (3700)), and its `marks` cover the post-merge kept set. This is chosen over trusting the `marks=0` cut, which can differ from the full listing in entry set and `more`.
- **(3695) [technical] (auto-confirmed; lead acknowledged 2026-12-12):** The `stream-view.js` `snapshot().scroller()` fix must reuse cached scroller info (the persistent `scrollerOf` cache / `isFastScrollOwner` path) so known body owners skip the `overflowYOf(p)` `getComputedStyle` read. Reordering `ownsBody(p)` ahead of `p.scrollHeight > p.clientHeight` is still required but not sufficient on its own. This is chosen over the reorder alone, which leaves the traced 153.6 ms `overflowYOf` cost in place because `overflowYOf(p)` runs before the `&&` chain.
- **(3696) [technical] (auto-confirmed; lead acknowledged 2026-12-12):** Coordinate shared files with ready tickets `261210-feat-electron-ctrl-r-card-routing` (`files-dom.js` / `files-views.js` explorer refresh, `cards-mount.js` / `dashboard-shell-host.js` `reloadFocusedCard`) and `261212-feat-desktop-status-camera` (protected IndexedDB draft store reached through `dashboard-drafts.js`) by rebase: whichever ticket lands second rebases onto the other's handles. An explorer refresh routes through `marks=0` + `/fs/git-marks` with the navigation-generation guard, and the Contract 3 flush awaits protected-store draft writes. This is chosen over adding these files to the disjoint-ownership list, which would remove files central to this ticket's scope.
- **(3697)=d (Owner confirmed 2026-12-12):** Phase 4 switch-responsiveness timing and Long Task metrics are **report-only**. Report before/after values against the Phase 1 baseline (fragment bytes, first-WS patch resolution, `/fs/list?marks=0` warm latency, switch Long Task count/max/total duration, forced-layout cost) with no numeric pass/fail latency or Long Task threshold. Functional regression assertions still gate completion: CSR swap without iframe reload for durably saved drafts, zero Git launches on `/fs/list?marks=0`, the `deleted` merge at the 2,000-entry cap (3694), the (3692) blocker fallbacks, switch-read fallback to `renderFresh` (3691), and the `holdsDraft()` reload checks.
  - *Rationale (owner):* Land the structural fixes first, then iterate on the real interactive feel on the owner's PC, rather than gating on artificial Linux (`w5090`) timing thresholds.
  - *Rejected:* (a) a fixture-gated absolute + relative budget (no post-fragment task > 200 ms, ≥ 50% total Long Task reduction on a deterministic `w5090` fixture); (b) a relative-only ≥ 50% reduction of total/max Long Task time versus the fixture baseline; (c) an absolute live-trace target on the owner's Windows host (for example, switch settled < 1 s with no Long Task > 200 ms).
- **(3698) [announced] (auto-confirmed 2026-12-12):** This refines the comparison set of (3691). The switch-read does the full fresh read (`pages.readSessionWith` with `fresh=true` and no live reuse). It reuses the published regions only when the freshly read `SessionView`/reads equal the publication's, using the `compareReads` pattern (`stream_cache.go` `compareReads`; `stream_render.go` reuse branch; used by `rail.go`), **in addition to** the (3691) metadata matches. Otherwise it renders. It is built as a new same-package `pageSource` constructor in a new file (`fragment_switch_read*.go`), and touches neither `sse.go`'s session source nor Perf 2-owned `page_reader.go`/`snapshot_cache.go`. Citation: (3691) rejects reuse keyed on metadata alone. A snapshot write that raises no broker wake leaves the watermark, generation, stamp, and asset/lang/session values unchanged, so a metadata-only comparison would discard the fresh read and serve the stale render.
- **(3699) [announced] (auto-confirmed 2026-12-12):** The in-frame swap closes its post-gate save race. Session input is frozen (`inert`, as `shLeave` does) from the start of the (3692) gate until the swap commits or falls back. `swapSession` (`dashboard-session-swap.js`) no longer races its own `saveDraft()` against the 1,500 ms timer and then proceeds to `resetSession` regardless. When that save fails or times out, it aborts to `leave()`/`location.replace` **before** `resetSession` mutates frame state. Citation: (3670) rejects silent draft loss after the 1,500 ms swap save bound, and Contract 3 step 3 requires aborting CSR before mutating frame state.
- **(3700) [technical] (auto-confirmed 2026-12-12):** This bounds the overlay `deleted` list for (3694). `/fs/git-marks` sends only the deleted entries that fall within the top `limit` of the full sorted (on-disk ∪ deleted) listing, so at most `limit` entries. It also returns an additive `more` flag that is true when that full union exceeds `limit`. The client sets `more = listing.more || overlay.more || mergedCount > limit`. The merge stays exact: every entry of the full listing's top `limit` is either an on-disk entry inside the `marks=0` top `limit` or one of the sent deleted entries. This is chosen over an unbounded `deleted` list, which lets a mass deletion produce an unbounded response and cache entry, held back only by the cache byte budget.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Compatibility Tier (T0 — Transparent):**
  - Omitted `?marks=0` on `/fs/list` preserves exact existing response shape and Git status/ignore/deleted-entry behavior.
  - A new client talking to an older daemon tolerates an ignored `?marks=0` parameter (rendering the already-returned marks cleanly without duplicate requests or errors) and degrades gracefully if `/fs/git-marks` returns `404` / `405` (marking Git overlays unavailable rather than failing directory display).
  - Existing `/fragment`, `/closed`, `/board/topics`, and `/stream` `?h=` / `rowresume` canonical hashes and wire formats remain backward-compatible; any optional telemetry or response fields use additive `omitempty` keys. No on-disk durable schema changes.
- **Performance & Corporate Windows V3 Discipline (`ai-docs/manuals/performance.md`):**
  - Target hosts run heavy AV (AhnLab V3 ASDSvc; every file syscall and process launch is 10–100× slower). Zero Git subprocesses on `/fs/list?marks=0`.
  - Every new RAM cache (Git marks, topic response/ETag, immutable envelope pieces) must be strictly bounded by entry count and byte budget with idle eviction; cold closed-topic bodies remain lazy (never eagerly pre-cached).
  - Measure per-action file ops and visible latency; do not claim O(1) memory-only behavior for auxiliary endpoints without Server-Timing and handler verification.
- **Implementation Conventions (binding manuals):**
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md` (event-driven sync, CI-aware bounded waits, no sleeps/polls; routine Go & Playwright runs on `w5090` via `ws/exec.locked`)
  - `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/shipped-surface-boundary.md` (rebuild assets via `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py`)
- **Strict Disjoint File Ownership Boundaries (In-Flight Parallel Work):**
  - **Daemon Perf 1 (`261212-bug-audit-readpage-archive-storm-and-raw-cap-trap`):** Do NOT edit `internal/wsdashboard/audit.go`, `internal/wsdashboard/audit_read_routes.go`, or audit backend paging.
  - **Daemon Perf 2 (`261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll`):** Do NOT edit `internal/wsdashboard/page_reader.go`, `snapshot_cache.go`, or `file_cache.go` internals directly; consume existing revision/watermark seams or coordinate a narrow read-only hook without conflicting edits.
  - **Daemon Perf 3 (`261212-bug-daemon-resident-memory-watchers-and-lead-parking`):** Do NOT edit `folders_cache.go`, `wsdirwatch` infrastructure, `live_hosted.go`, or lead parking / `PinRing` lifecycle.
  - **Chat Panel Rework (`261212-feat-chat-panel-chronological-stream-and-sumi-rework`):** Do NOT edit `dashboard.tmpl` conversation templates (`:409-515`, `:471`), `dashboard-audit.js`, `dashboard-audit-rows.{css,js}`, `dashboard-conversation*`, or `dashboard-board.js:180,257` `wbFoldSync()` calls. Per (3689), also do NOT edit the Go and asset files that ticket's phases name: `frame_window.go` and `frame_window*_test.go`, `conversation_turn_summary.go`, `pageview_conversation.go`, `entry_cache.go`, `page_format.go`, `dashboard-whiteboard-only.js`, `dashboard-frames.js`, `dashboard-conversation-frames.js`, `dashboard-convo-scroll.js`, `dashboard-mini-frame-emitter.js`, `dashboard-compact.css`, `dashboard-composer.css`, `dashboard-conv-*.css`, and `dashboard-reply.tmpl`.

## Contracts

Path shorthand below is relative to `agents-plugin-tool/`; bare dashboard Go files are under `internal/wsdashboard/`, and bare dashboard JS/CSS files are under `internal/wsdashboard/assets/`. Existing `/fs/list` reads `dir` and optional `root`, not `path` (`agents-plugin-tool/internal/wsdashboard/fs_routes.go#L559-L582`; `agents-plugin-tool/internal/wsdashboard/assets/files.js#L452-L461`). `/fs/git-marks` is a new route using the same parameters (3690).

### 1. Additive File Listing & Async Git Marks Contract (T0)

```http
GET /s/<id>/fs/list?dir=<dir>&marks=0
```

- When `marks=0`:
  - Enforce identical root admission, local/LAN containment, and path validation as standard `/fs/list`.
  - Bypass **both** `gitMarks` (`rev-parse`, `status --porcelain=v1 -z`; `agents-plugin-tool/internal/wsdashboard/fs_routes.go#L359-L371`) and `gitIgnored` (`check-ignore -z --stdin` / fallback `rev-parse`). Zero Git subprocesses launched.
  - `.git` keeps `ign: true` (a local name rule, `fs_routes.go` `listDirEntries`; no Git call), and `repo` is `false` because `gitIgnored` did not run.
  - Return directory entries sorted/truncated with standard metadata plus additive `marksPending: true` on every listing that honors `marks=0`, without calling `listingGitAllowed(full)` (3693). Legacy callers never send `marks=0`, so they see unchanged JSON.
- When `marks` is omitted or non-`0`: preserve exact current behavior.

```http
GET /s/<id>/fs/git-marks?dir=<dir>[&root=<root>]
```

- Enforces identical root admission, local/LAN containment, and `listingGitAllowed(full)` **before** any cache lookup.
- Returns additive JSON overlay for `<dir>`:
  - `marks`: map of relative entry name → overlay record using the existing `fsEntry` JSON keys: `st` (status values M, A, D, U, and *) and `ign` (boolean). `ign` and `gone` are separate boolean entry fields, not status values (`agents-plugin-tool/internal/wsdashboard/fs_routes.go#L65-L79,L297-L356`). The record covers the same entries and precedence (`ign` suppresses `st`, directory-wide `marks[""]` inheritance) that the omitted-`marks` listing computes in `listDirEntries`,
  - `repo`: boolean with the same meaning as `fsListAnswer.repo` (whether Git reported ignore rules), so the client ends in the same state as an omitted-`marks` listing,
  - `deleted`: synthesized deleted entries matching `fs_routes.go:399` shape so the client merges them without losing deleted-file visibility,
  - `gitAllowed`: boolean (`false` returns empty overlays without launching Git),
  - `limit`: the listing cap (`fsListMax`) the client re-cuts at after merging `deleted` (3694),
  - `more`: true when the full (on-disk ∪ deleted) listing exceeds `limit`; `deleted` then holds only the entries inside that top `limit` (3700).
- Backed by a bounded RAM cache keyed by canonical worktree + canonical directory:
  - Strict max entries & max bytes + short TTL + singleflight coalescing + short negative-result expiry + invalidation on daemon-owned writes.
  - Does NOT rely solely on directory mtime for validity.
- Client overlay semantics (`files.js`, `files-dom.js`):
  - Only requests `/fs/git-marks` when the Files pane is visible and `marksPending` is indicated (if talking to an old daemon that ignored `marks=0` and already populated marks, skip the extra request).
  - Applies overlay **only** when `(sessionID, root, dir, navGeneration)` still match; stale responses are discarded.
  - Represents `marks pending / unavailable` distinctly from `clean / not ignored`; merges `deleted` entries, re-sorts and re-cuts at `limit` per (3694), sets `more = listing.more || overlay.more || mergedCount > limit` (3700), and reapplies filters without resetting user selection or scroll position.

### 2. Validated Switch-Read & Direct Fragment Envelope Contract (T0)

- Keep `renderFresh` semantics intact for correctness-sensitive / explicit fresh reads (preserving commit `6dcc892c7a` invariant).
- Add a validated switch-read path in `stream_render.go` / `fragment_route.go`:
  - Sample broker dependency watermark **before** validation/read; retain wakes arriving during the operation for trailing refresh.
  - Perform the same full `fresh=true` snapshot read `renderFresh` performs (`pages.readSessionWith`, no live reuse) (3691). Reuse an existing full immutable publication's **regions** only when (a) the freshly read `SessionView`/reads equal the publication's (`compareReads` pattern, (3698)) **and** (b) the metadata matches: broker dependency watermark, `generation`/`fullGeneration`, page stamp, asset digest, language/theme, and session identity. Otherwise render from the fresh read. Never allow a live-only completion to masquerade as a newly validated full snapshot.
  - Expose the switch-read as its own entry used by `/fragment` only: a new same-package `pageSource` constructor in a new `fragment_switch_read*.go` file (3698). The `?frame=1` page route keeps calling `framedPageFor` unchanged, and `sse.go`'s session source is untouched.
  - Leave prior publication untouched on error or absence.
- Build the `/fragment` JSON envelope directly from region data + cached immutable skeleton metadata (keyed by asset/capability/language) rather than rendering the full framed HTML document and tokenizing it back into four slots (`fragment_route.go:239-285`), preserving byte-equivalent parity for root/body attributes, title, assets, capability-dependent layout, and slots.

### 3. Safe-to-Swap Draft Preparation Contract

- Replace the synchronous swap predicate `window.wsCanSwapSession = () => !holdsDraft()` (`dashboard-session-swap.js`; `holdsDraft` is defined at `:25`) with an asynchronous preparation step coordinated with `dashboard-drafts.js` (3692). `shSwappable`/`shOpen` in `dashboard-shell-host.js` await it. `holdsDraft()` itself stays for assets/mode reloads and `wsHoldsDraft`.
  1. Flush pending draft persistence through `wsPrepareSessionLeave` (text, capsules, selections, answers including rendered topic notes, close requests, image/text attachments, and any protected-store draft writes per (3696)) within a new bounded timeout, and capture explicit success/error status.
  2. Permit CSR swap **only** when persistence succeeded cleanly AND no non-durable blockers remain: `draftUnsaved === false`, no failing/in-flight unrecoverable outbox, no dirty file preview editor, no `WsBoardNotes` entry with text that the committed draft does not represent (`panel:` keys; notes on stubbed/deferred topics), and no open `BoardPopupComposer`.
  3. On persistence failure, timeout, or remaining unsaved state, abort CSR before mutating frame state and fall back to the existing full leave/prompt flow (`shLeave()`).
  4. Freeze session input (`inert`) from the start of the gate until the swap commits or falls back. Inside the frame, `swapSession` aborts to `leave()`/`location.replace` before `resetSession` when its own `saveDraft()` fails or exceeds its bound, instead of proceeding after the 1,500 ms race (3699).

### 4. Frontend Mount/Hydration Invariants

- Restore saved card widths, docking/fold state, visible header controls, and reserved body heights **before** exposing the new session (no layout flash or card jump).
- Preserve live topic/frame DOM node identity during gallery movement (`place()`).
- Cancel all queued mount/decoration/hydration/overlay work immediately on session switch or mount-generation increment.
- Ensure any card that enters the viewport or receives pointer/drag/toolbar focus becomes interactive before executing the action.
- Never allow deferred scroll restoration to override intervening user scroll input.

## Prior Decisions

- 6dcc892c7a (2026-12-06, commit): "retain fresh=true readSnapshot invalidation and canonical tree/lazy-stub hashes; sample broker at before classification, stamp and rendering so concurrent wakes remain pending." — bearing: constrains
- 5a0c506216 (2026-12-08, commit): "Thread resolved assets through frame, fragment, regions and shell assembly; combine whiteboard asset/fragment resolution and deduplicate repeated tier/confirmation source reads per build." — bearing: constrains
- 44bca99269 (2026-12-06, commit): "Use request-local explicit source collector plus context for handler helpers, never shared global timing state." — bearing: supports
- c2c4e0ef77 (2026-11-30, commit): "Abort superseded /fragment fetches via sessionAbort() and invoke agClearLoading() on failure/cancel/stale paths in dashboard-session-swap.js so #agisland never remains stuck in loading." — bearing: constrains
- 03466dd2e8 (2026-11-23, commit): "boardKeep scopes captures to docked panes plus the current card's inner scroller; nodes of other board cards are never read." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 2–3 name Go handlers and dashboard/whiteboard assets under agents-plugin-tool/ |
| scope.surface | cross-module | DashboardSessionSource.ReadClosedTopics crosses mcp and wsdashboard; HTTP overlays cross Go and browser |
| scope.new_public_symbol | yes | Contract 1 adds GET /s/<id>/fs/git-marks |
| scope.new_type_contract | yes | Contract 1 adds pending-state and Git overlay JSON contracts |
| scope.test_surface | new-files | Phase 2 explicitly adds fs_git_marks*.go route/cache and tests; existing browser fixtures also change |
| complexity.reuse_points | confirmed | saveDraft and wsPrepareSessionLeave in dashboard-drafts.js#L215-L285,L725-L735; beginServerTiming in fragment_route.go#L53 |
| complexity.side_effect_risk | high | Async swap gates and generation cancellation can race draft writes and DOM installation |
| risk.correctness | high | Validated publication reuse must preserve freshness and trailing wakes; failed persistence must prevent swap |
| risk.fit | high | Four phases cross backend caches, rendering, frontend scheduling and overlapping peer ownership |
| risk.test | high | Browser Long Task and Windows AV latency claims need representative traces beyond Linux race suites |
| risk.security_or_contract | high | Git cache hits must retain root/LAN admission and additive HTTP compatibility |

## Phases

### Phase 1: Contract Lock & Baseline Instrumentation

- Extend existing `Server-Timing` (`fragment_route.go:53`, `board_topics_route.go:19`, `stream_render.go:21`) and add lightweight opt-in/debug switch telemetry to measure on a multi-topic session switch:
  1. Per-region UTF-8 and JSON byte sizes plus counts of full topics, stubs, open asks, and fallback windows in `/fragment` (explaining the 932 KB payload).
  2. Exact hash/windowing/board-JSON cause of the first post-switch WS `onmessage` → `applyRegions` 137.7 ms patch relative to existing `?h=` and `rowresume` handshakes (`dashboard-stream.js:886-895`, `dashboard-stream-input.js:73`).
  3. Server execution vs browser queue/stalled breakdown for switch-time auxiliary endpoints (`gallery/global-panels`, `terminals`, `bootstrap-prompt`, `tracker/.../summary`, `composer-exec`, `exec/bg/jobs`, `user-commands`, `companion/packs`, `fs/preview`) so Phase 2/3 changes target measured costs rather than assumptions.
  4. Handler cost of `listingGitAllowed(full)` (`EvalSymlinks` + `d.index.Sessions()` clone), which `/fs/git-marks` pays before its cache lookup (3693).
- Phase 1's Result names the finite set of auxiliary endpoints whose measured **server execution** (not browser queueing) dominates their switch-time cost. That set is Phase 2's complete auxiliary scope. The Result also records every other measured finding as either Phase 3 deferral or a follow-up.
- Record the switch baseline (Long Task count/max/total, forced-layout cost, and the metrics listed in Phase 4's report) that Phase 4's report-only before/after comparison uses (3697).
- Lock test fixtures and unit contracts for `?marks=0`, `/fs/git-marks`, validated switch-read, and direct fragment-envelope parity.

### Result (2df2264598) - 2026-12-13

Commit `2df2264598`. The contract fixtures were locked together with their implementations: `86e19f338d` covers `?marks=0` and `/fs/git-marks`, and `955f409eb6` covers switch-read and envelope parity.

**Landed:**
- `Server-Timing` stages for switch response composition and file-listing stages: `fragment_composition.go`, `server_timing.go`, `fragment_route.go`, `fs_routes.go` and `page_history_routes.go`.
  - Composition reports per-region bytes and counts of full topics, stubs, open asks and fallback windows.
  - `switch_timing_test.go` pins the stages: `TestSwitchCompositionTiming`, `TestSwitchAuxTiming` and `TestSwitchCompositionCountsAsks`.

**Baseline** (live daemon plus the owner trace; report-only per (3697)):

| Measure | Baseline |
|---|---|
| `/fragment` | cold 378 ms (board 336 ms), warm 37 ms, envelope 7–10 ms, about 141 KB gzipped |
| `/closed?from=30&n=30` | 274–358 ms, 373 KB |
| `/fs/list` | root 0.8–1.5 s; `internal/wsdashboard` directory 3.6–5.7 s (133 KB) |
| `exec/bg/jobs` | 13–16 ms server, but 346 KB |
| Other auxiliary endpoints | at most 15 ms server |
| Owner trace, switch 1 | 9 Long Tasks, 1660 ms total, max 757.5 ms |
| Owner trace, switch 2 | 18 Long Tasks, 2078.6 ms total, max 527.6 ms |
| First WS `applyRegions` | 137.7 ms |
| `TestSwapForcedLayoutsBrowser` | 3/6/6 forced layouts (limit 5, failing) |

**Phase 2 auxiliary scope (server-dominated):** `/fs/list` (Git marks) and `/closed`.

The remaining switch-time endpoints were dominated by browser queueing, so they go to Phase 3 deferral: `gallery/global-panels`, `terminals`, `bootstrap-prompt`, the tracker summary, `composer-exec`, `exec/bg/jobs`, `user-commands`, `companion/packs` and `fs/preview`.

**First-WS attribution:**
- After CSR, the frame-assets resume is 113 B. The other regions are mode 81 B, tree 2323 B, entries 291 B and panels 79 B.
- Once complete fragment inputs are seeded, entries and panels resume through a 59 B ack (landed in Phase 3, `d43948afc7`).
- The lazy tree region still arrives full. That is a follow-up: it needs the `frame_window` contract, which sits inside the `chat-panel-rework` boundary.

**Not isolated live:** the handler cost of `listingGitAllowed(full)`. `/fs/git-marks` authorizes before its cache lookup, as Contract 1 requires; tests assert this.

### Phase 2: Go Backend (Async File Git Marks, Validated Fragment Reuse, Bounded Topic & Closed Rendering)

- **Owned Go files:** `internal/wsdashboard/fs_routes.go`, new `fs_git_marks*.go` route/cache & tests, new `fragment_switch_read*.go` switch-read `pageSource` & tests (3698), `internal/wsdashboard/fragment_route.go`, `internal/wsdashboard/stream_render.go`, `internal/wsdashboard/board_topics_route.go`, `internal/mcp/dashboard_page.go`, plus (if justified by Phase 1 measurements and keeping Perf 1–3 / `chat-panel-rework` boundaries intact) `internal/wsdashboard/page_history_routes.go`, `internal/wswhiteboard/projection.go` / `history_view.go`, and corresponding unit/race tests.
- Implement `/fs/list?marks=0` and `/fs/git-marks` per Contract 1, verifying zero Git subprocesses on `marks=0`, bounded cache memory/entries, authorization before cache hits, and `<5 ms` warm-path target.
- Implement validated switch-read reuse and direct fragment-envelope construction per Contract 2 without touching Perf 2's `page_reader.go`/`snapshot_cache.go`/`file_cache.go` internals; address any measured `/fragment` byte inflation or first-WS `?h=` mismatch revealed in Phase 1.
- Bound `/closed` rendering (`ReadClosedTopics` / `BuildProjectedView`) to the requested closed window (avoiding full-board view construction and avoiding eager caching of all closed bodies) and add bounded response/ETag caching on `/board/topics` keyed by publication identity + normalized topic names so `304 Not Modified` short-circuits before copying HTML and marshaling JSON.
- Fix exactly the auxiliary endpoint set named in Phase 1's Result, within the disjoint boundaries. Record any finding left unfixed (for example because a fix would cross a Perf 1–3 or `chat-panel-rework` boundary) as a follow-up in Phase 2's Result.

### Result (f3c86df328) - 2026-12-13

Commits `86e19f338d`, `955f409eb6`, `ae3961369a` and `f3c86df328`.

**Landed:**
- **Async file Git marks (`86e19f338d`):**
  - `/fs/list?marks=0` launches no Git.
  - The new `/fs/git-marks` route (`fs_git_marks.go`) is backed by `fs_git_marks_cache.go`. The cache bounds entries and bytes, has a TTL and singleflight, and authorizes before any cache hit.
  - The fs write, mkdir, upload and preview-edit routes invalidate the cache.
  - Tests in `fs_git_marks_test.go` and `fs_git_marks_invalidation_test.go` cover:
    - zero Git launches on `marks=0`;
    - parity with an omitted-`marks` listing, including the `deleted` merge at the cap (3694);
    - authorization before the cache;
    - cap, expiry and singleflight;
    - invalidation during an in-flight read.
- **Validated switch-read and direct fragment envelope (`955f409eb6`):**
  - `fragment_switch_read.go` reuses published regions only when the inputs validate. It falls back to rendering on an input mismatch (3691) and on a snapshot change that raised no wake (3698).
  - `fragment_route.go` and `stream_render.go` build the envelope directly.
  - `fragment_switch_read_test.go` covers fresh validation, eligibility, a wake during the read, serialization with stream refresh, and envelope parity.
- **Bounded `/closed` and early `/board/topics` 304 (`ae3961369a`, `f3c86df328`):**
  - `/closed` projects only the requested window. The change spans `wswhiteboard/history_view.go`, `wswhiteboard/history_topics.go`, `page_history_routes.go`, `topic_history_route.go` and `mcp/dashboard_page.go`.
  - `/board/topics` has a bounded response cache keyed by publication identity plus the normalized topic names. It answers `304` before copying HTML or marshaling JSON.
  - Cache misses assemble outside the shared lock (a review fix).
  - Tests: `closed_window_projection_test.go` and `board_topics_response_cache_test.go`.

**Reviews:** the Go lite review was clean. The Go performance review raised 2 Important findings, fixed in `f3c86df328` and `696d03a824`.

**Follow-ups (left unfixed at a boundary):**
- Switch-read reuse covers board-less sessions only. Board-backed reuse needs `page_reader` identity, which is in the Perf 2 boundary, so that file was not edited.
- A partial `git status` failure is cached with the normal positive TTL.
- `/fs/list?marks=0` warm latency was not re-measured on a live daemon. Its zero-Git behavior is asserted by tests and gates pass/fail.

### Phase 3: Frontend Scheduling, Deferred Hydration, and Safe CSR Gate

- **Owned frontend files:** `internal/wsdashboard/assets/` (`dashboard-session-swap.js`, `dashboard-shell-host.js`, `dashboard-drafts.js`, `dashboard-lifecycle.js`, `cards-mount.js`, `cards-toolbar.js`, `cards-unit.js`, `cards-drag.js`, `cards-view-state.js`, `cards-scroll.js`, `dashboard-board-mount.js`, `dashboard-board-stub.js`, `dashboard-board-virtual.js`, `dashboard-stream.js`, `files.js`, `files-dom.js`, `files-views.js` (pending/unavailable mark rendering), `dashboard-tracker-palette.js`, `dashboard-bootstrap-prompt.js`, `dashboard-bg-exec-monitor.js`, `dashboard-composer-exec.js`, `dashboard-composer-ucmd.js`, `dashboard-companion-packs.js`, and `dashboard-board.js` strictly away from `:180,257` `wbFoldSync()` lines) plus `internal/wswhiteboard/assets/stream-view.js` (and `frontend/src/command-modal.ts` if command-list deferral touches its consumer).
- **Safe CSR gate (Contract 3, (3692)):** Replace the `wsCanSwapSession` blanket draft rejection with async draft-persistence confirmation awaited by `shSwappable`/`shOpen`. Durably saved drafts then use CSR, while unsaved editors, unrepresented board notes, an open popup composer, write failures, and timeouts still fall back safely to full leave/prompt. `holdsDraft()` keeps guarding assets/mode reloads.
- **Chunked card mount & layout batching (Contract 4):**
  - Yield cleanly between fragment DOM installation and non-critical `bootSession()` work; restore visible/pinned card geometry, docking/fold state, and reserved heights immediately while queueing offscreen card body construction/decoration in frame-budgeted slices with generation cancellation.
  - Batch reads before writes across `place()`, `decorateTopic()`, split-track sizing (`cards-drag.js:544`), file-surface sizing (`dashboard-board-mount.js:35,84`), visibility checks (`cards-view-state.js:109`), scroll restoration (`cards-scroll.js:59`, `cards-view-state.js:173`), and toolbar fit probes (`cards-toolbar.js:374`).
- **Bounded hydration settlement & scroller short-circuit:**
  - Prioritize viewport and explicit-target stubs in smaller batches (avoiding 40–64-topic monolithic fetches), budget complete per-topic `stubSettle()` + `virtualHydrate()` work (not only HTML insertion) in read→write slices, coalesce full reconciliation across slices, and convert search/jump hydration (`stubFlush()`) to async incremental hydration with cancellation.
  - In `wswhiteboard/assets/stream-view.js` `snapshot().scroller()`, reorder `ownsBody(p)` ahead of `p.scrollHeight > p.clientHeight` **and** reuse cached scroller info (the `scrollerOf` cache / `isFastScrollOwner` path), so known body owners skip both the `overflowYOf` `getComputedStyle` read and the forced layout reads (3695).
- **Deferred auxiliary loading & async file marks:**
  - Switch `files-dom.js` / `files.js` to `/fs/list?marks=0` on visible Files pane load + deferred `/fs/git-marks` overlay with generation/root/dir guards, pending-vs-clean distinction, cap-exact `deleted` merge (3694), and fallback compatibility with older daemons. The explorer refresh handle (shared with `261210-feat-electron-ctrl-r-card-routing`, (3696)) goes through the same pipeline.
  - Defer closed/hidden auxiliary fetches (`closed?from=30` only for actually visible docked pins or explicit expand/search, unopened Tracker summary, hidden Terminals/Commands/HUD/Companion Packs deduplication) until opened or post-settle idle, while leaving `dashboard-audit*.js` untouched.
  - Apply any first-WS `?h=` / `applyRegions` fix identified in Phase 1 and chunk region patch application if multiple regions arrive together.

### Result (cd1192579e) - 2026-12-13

The frontend lane `2ef65fbf98..bd49cb9a6f` was merged in `cd1192579e`. File-pane commits `e305cf7772` and `696d03a824` landed directly on the branch.

**Landed:**
- **Safe CSR gate (`2ef65fbf98`, `9a3f061370`):**
  - `wsPrepareSessionLeave` re-captures the draft around each durable save.
  - `shSwappable` awaits `wsPrepareSessionSwap() === true`. The legacy `wsCanSwapSession` predicate is used only for older pages.
  - Each of these still falls back to `shLeave()` (3692, 3699): an unsaved editor, an unrepresented `WsBoardNotes` entry, an open `BoardPopupComposer`, a write failure, a timeout.
  - `holdsDraft()` is unchanged.
- **Scroller short-circuit (`8cef472d08`, `4adfe1e2f6`):** `stream-view.js` `snapshot().scroller()` tests `ownsBody(p)` first and reuses cached fast owners (3695). Snapshot-local ancestry stays out of the persistent cache.
- **Chunked CSR boot and layout batching (`1dda32a645`, `4e81918054`):**
  - The CSR boot is sliced.
  - Offscreen card construction is deferred behind IntersectionObserver, with an observer-triggered budget.
  - Layout reads are batched ahead of writes.
- **Bounded hydration (`a6fe46af6d`, `2faf6aeafd`, `bd49cb9a6f`):**
  - Stubs hydrate in bounded, viewport-first batches.
  - Search and jump flushes are incremental and cancellable.
  - Reconciliation resumes within the slice budget and only for deferred settlement; `bd49cb9a6f` fixed a forced-layout regression here.
- **Deferred auxiliaries (`76a114739f`, `e1c323bec4`, `ba58b1e3e9`, `d2fa4a7ee8`):**
  - `sessionAuxiliaryReady` admits switch-time auxiliary reads after settled idle or on an explicit open. This covers the tracker, bootstrap prompt, composer exec, background exec, user commands, companion packs and terminals.
  - Duplicate opens are deduplicated.
  - Terminal cards restore from a completed deferred list.
  - The gallery global-panels catalog reads after paint. Phase 4 refined its cold-load revalidation (`1cd6df4f92`, `f09e9af976`, `7c590454c2`).
- **Region pacing (`d43948afc7`):**
  - Stream bursts install one region per task, and explicit flushes stay synchronous barriers.
  - Complete swap inputs resume through `rowresume`.
  - `window.wsStreamAttribution` adds opt-in opening attribution.
- **Async file marks (`e305cf7772`, `696d03a824`):**
  - The Files pane lists with `marks=0`, then overlays `/fs/git-marks`.
  - The overlay is guarded by generation, root and directory. It separates pending marks from clean ones, merges `deleted` exactly at the cap (3694), and falls back for older daemons.
  - Overlays patch marks and batch structural reconciliation.

**Reviews:** the frontend review raised 3 Important findings, fixed in `4e81918054`, `2faf6aeafd` and `4adfe1e2f6`. The frontend lite review raised 1 Important finding, fixed in `d2fa4a7ee8`. `bd49cb9a6f` fixed the forced-layout regression.

**Report-only metrics (3697):**
- LoAF (count / max / total ms): fixture F2 11/407/1355; final frontend run 16/486/2111 on a noisy host.
- `TestSwapForcedLayoutsBrowser`: baseline 3/6/6 → 3/4/5 → 5/5/5 and 2/5/4 (limit 5, so it sits at the limit). Develop `c2e266ef0d` measures 4/7 on the same host.
- Stream warm burst: 7 document offsets across 7 tasks, with 0 pane offset reads.

### Phase 4: Integrated Verification & Regression Proof

- Rebuild frontend and embedded package assets (`ulimit -n 65536 2>/dev/null || true; cd agents-plugin-tool && node frontend/build.mjs --install && python3 scripts/generate-package-assets.py`).
- Run Go build, vet, and race suites on `w5090` (`ws/exec.locked(profile: "w5090", ...)`) covering `internal/wsdashboard`, `internal/wswhiteboard`, and `internal/mcp` (including new tests for zero-Git `marks=0`, `/fs/git-marks` auth/cache/invalidation/TTL, validated switch-read concurrency & error preservation, direct fragment-envelope parity, `/closed` window bounds, and `/board/topics` early-ETag 304).
- Update and run browser/contract test suites (`-tags browser` on `w5090`):
  - `warm_switch_reads_browser_test.go`
  - `testdata/session-swap.browser.cjs` (updated for async safe-to-swap persisted-draft CSR + failure/timeout fallback, plus the (3692) blockers: unrepresented `WsBoardNotes` entries and an open `BoardPopupComposer` still fall back to `shLeave()`)
  - `stream_page_browser_test.go` holds-draft assertions stay green for assets/mode reloads (`holdsDraft()` unchanged)
  - `testdata/shell-lifecycle.test.cjs`
  - `testdata/board-stub.test.cjs` (updated for viewport-prioritized batches, bounded settlement, and async search/jump hydration)
  - `frontend-loaf-phase2-contracts-2.cjs` and `frontend-loaf-phase2-contracts-3.cjs`
  - Whiteboard scroll/rail/overflow-generation regression suites from Track 2
  - New regression proofs: stale-navigation `/fs/git-marks` rejection, legacy daemon fallback (`marks=0` ignored / `/fs/git-marks` 404), the `deleted` merge at the 2,000-entry cap matching an omitted-`marks` listing (3694), switch-read fallback to rendering on input mismatch (3691), a snapshot change that raises no broker wake between publication and switch producing a fresh render rather than the published regions (3698), typing during the gate/save window never lost, with a failed or slow in-frame save falling back to leave (3699), and a bounded overlay `deleted` list with the correct `more` under mass deletion (3700). Session-switch Long Task / forced-layout measurements are captured for the report but are not pass/fail assertions (3697).
- Report concrete before/after metrics against the Phase 1 baseline (fragment bytes, first-WS patch resolution, `/fs/list?marks=0` warm latency, switch Long Task count/max/total duration). Per (3697), these timing metrics are report-only, with no numeric pass/fail threshold. The Git launch count of 0 on `marks=0` remains a gating functional assertion.

### Result (7c590454c2) - 2026-12-13

Commit `7b0d52c0dc` merged develop `c2e266ef0d` before integrated verification. Repairs followed in `9982bacf7e`, `2249130b70`, `760f28cbda`, `fcb74777e2`, `1cd6df4f92`, `2f825a3a2d`, `f09e9af976` and `7c590454c2`.

**Landed after the develop merge:**
- **Shell host size cap (`760f28cbda`):** the companion-stage shell unit moved, byte-identical, into the new same-page fragment `dashboard-shell-companion.js`, so `dashboard-shell-host.js` stays under the 40,960-byte asset cap. The `shSwappable` C3 semantics are unchanged.
- **Card fallback (`fcb74777e2`):** card construction is deferred only when `IntersectionObserver` exists. Pages without it build cards immediately, where before they could leave them unopened.
- **Global catalog after a cold paint (`1cd6df4f92`, `f09e9af976`, `7c590454c2`):**
  - A cold mount seeded from the shell memo now still revalidates `/api/gallery/global-panels` after paint, as develop did.
  - The page-lifetime `globalRevalidate` mark survives session resets. Only an applied server snapshot clears it, so a cold load followed by a fast swap still revalidates once.
  - An explicit read that applies before idle drops the queued read.
- **Harness alignment, no production change:**
  - `9982bacf7e`: terminal ownership-guard regexes.
  - `2249130b70`: `frontend-bootstrap-prompt.test.js` gets the `sessionAuxiliaryReady` stub.
  - `fcb74777e2`: deferred hydration source contracts.
  - `1cd6df4f92`: the gallery-cursor (f) cold-load seam now vetoes through `wsPrepareSessionSwap`.
  - `2f825a3a2d`:
    - `selection_composer_test.go` reads `dashboard-drafts.js` directly.
    - The `asset_source_test.go` order includes the new fragment.
    - The tracker-registration harness gets the admission stub.
    - The daemon-reload frame fixture gets the `readDraft`/`outboxUnsent` that the durable prepare API reads.
  - `7c590454c2`: `frontend-companion-sources.test.js` reads the companion gate fragment directly.

**Reviews (`7b0d52c0dc..2f825a3a2d`):**
- The lite review raised 2 Important findings, fixed in `7c590454c2`: the reset cancelled the memo revalidation, and the companion-sources slice spanned shell-host initialization.
- The performance review raised 1 Important finding, fixed in `f09e9af976` and superseded by the `7c590454c2` mark: a duplicate cold GET after an explicit read.

**Verification (w5090, `ws/exec.locked`):**

FINAL run (`2f825a3a2d`):
- Assets rebuilt; `go build ./...` 0; `go vet` 0 for `wsdashboard` and `wswhiteboard`, plus `-tags browser` 0.
- `frontend npm run verify`: 3188/3188.
- 46/46 focused `-race -tags browser` tests pass:
  - `TestSessionSwapSafeGate*`, `TestWarmSwitchReadsBrowser`, `TestSwitch*` (composition, aux, counts, asks), `TestFSGitMarks*` ×9 and `TestStreamOpeningAttribution`.
  - `TestDaemonReloadToastBrowser`, `TestTrackerRegistrationBrowser`, `TestSelectionComposer*` and `TestBootstrapPrompt*` ×7.
  - `TestGalleryCursorBrowser`, `TestAuxiliaryDeferralContracts`, `TestPhase1ProgressiveLook` and `TestSwapForcedLayoutsBrowser`, among others.
- The full non-browser `-race` run covered `internal/wsdashboard` (2057 s) and `internal/wswhiteboard` (1111 s). The only failures were develop-identical, plus one test-closure data race (see below).

Follow-up run (`7c590454c2`):
- `go build` 0 and `go vet` 0.
- `node --test` for auxiliary-deferral, companion-sources, companion-messenger-host and gallery-unheld passes. The 2 scenery-lifecycle failures are identical on develop.
- 16/20 gallery, global-panels, companion and swap browser tests pass, including `TestCompanionSourcesBrowser`, `TestGalleryCursorBrowser`, `TestGalleryViewStateBrowser`, `TestGalleryInlinePreviewBrowser`, `TestSessionSwapSafeGateBrowser`, `TestWarmSwitchReadsBrowser` and `TestGlobalPanels*` ×5.
- The 4 failures are attributed below.
- `internal/mcp -race` ran; only `TestToolCatalogTiersAndBudget` (develop catalog 30011 > 30000) and one `TestDashboardHistoryWaterfallBrowser` flake failed.

Attribution run (`7c590454c2` vs develop `c2e266ef0d`, count=3):

| Test | HEAD | develop |
|---|---|---|
| `TestDashboardHistoryWaterfallBrowser` | 3/3 | 3/3 |
| `TestGalleryBrowser` | 0/3 | 0/3, same message |
| `TestSwapForcedLayoutsBrowser` | 2/3 | 0/3 |

Leftover shard check (`7c590454c2` vs develop, count=2): `TestUnifiedTitlebarBrowser`, `TestWakeReadsBrowser`, `TestWrefHoverBrowser`, `TestTopicHeaderHoverBrowser` and `TestWSViewBrowser` pass 2/2 on both.

**Attributed to develop or the environment (failing identically on develop `c2e266ef0d` on the same host):**
- `TestAuditCaptureKeepsUpDuringALongSearch` and `TestAuditSessionSeenDoesNotPreloadRings`.
- `TestTopicStateCompactBrowser`.
- `TestGalleryBrowser` ("deep's pane scrolled to its end").
- Browser runs that hit 503 on `/api/locks?history=0` or `/api/alerts/history`: `TestGalleryLaunchBrowser`, `TestGalleryGlobalPanelsBrowser`, `TestWhiteboardEffectsViewPreview`, `TestHarnessBinaryPicker`, `TestOnboardingReleaseNotes` and `TestSettingsLegacyCleanup`.
- `TestSettingsInteraction`.
- `TestSessionSwapBrowser`: the chat-panel frame-cap observer reads 83 → 84.
- `TestToolCatalogTiersAndBudget`.
- `frontend-companion-scenery-lifecycle` "scenery at off/messenger settles".

`TestCompanionBrainActivityRailSSEInitialHydrationLiveAndHandoffClear` raced once in the full run. The test writes `f.d.config` after daemon start (`companion_brain_activity_test.go:254`; the file is unchanged on this branch). It passes 3/3 in isolation on both HEAD and develop. A shard run showed the same kind of test-closure race in `TestBoardJSONMetricsBrowser`, whose test file is also unchanged on this branch.

**Report-only metrics (3697), against the Phase 1 baseline:**

| Measure | Phase 1 baseline | After |
|---|---|---|
| `TestSwapForcedLayoutsBrowser` forced layouts (limit 5) | 3/6/6 | 2/3 runs pass; the failing run reads 3/4/7 (livepeer). Develop on the same host: 4/7/7 to 4/8/7. |
| LoAF (count / max / total ms) | owner trace: switch 1 9/757.5/1660; switch 2 18/527.6/2078.6 | fixture F2 11/407/1355; final frontend run 16/486/2111 on a noisy host |

- **`/fs/list?marks=0`:** zero Git launches, asserted by `TestFSGitMarks*` (gating). Warm latency was not re-measured on a live daemon.
- **First WS:** once complete inputs are seeded, entries and panels resume through a 59 B ack. The lazy tree region still arrives full (follow-up; it needs the `frame_window` contract).

**Follow-ups:**
- The `livepeer` swap still forces up to 7 layouts on a loaded host. The extra stacks come from `hostMention` via `syncHostMention` and from `measure` via `wsLayoutFlush`.
- Board-backed switch-read reuse (needs `page_reader` identity, which is in the Perf 2 boundary).
- The lazy tree region needs the `frame_window` contract (`chat-panel-rework`).
- A Windows LoAF re-trace by the owner was not captured.


## Resolution (2026-12-13)

All four phases landed on impl/develop/image-boil-ivy (74486220f0..7c590454c2): switch telemetry, async file Git marks, validated switch-read and bounded /closed + /board/topics 304, deferred frontend hydration with the safe CSR gate; Phase 4 verified on w5090 with every remaining failure attributed to develop c2e266ef0d or the environment.
