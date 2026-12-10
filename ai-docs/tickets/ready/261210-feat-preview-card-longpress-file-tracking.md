---
title: 프리뷰 카드 새로고침 꾹 눌러 실시간 파일 트래킹 모드 · 편집 모드 상호배타
related:
  261210-feat-file-preview-card-editing-and-save: mutual exclusion contract (clean auto-switch, dirty-guard banner, shared local-viewer boundary (3231), header toolbar coexistence)
  261210-feat-preview-card-region-capture-and-dom-lineage: sibling preview-card UX feature sharing preview.js header actions() toolbar
  261110-feat-ws-dashboard-file-preview: origin of file preview cards (preview.js)
  261203-feat-pinned-gallery-inline-split-file-preview: pinned gallery file explorer inline split preview hosting
  261209-refactor-go-test-throughput-browser-and-git-split: coordination (opt-in build tag for *_browser_test.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bd0fccf57cc26cb8
sage-review-completeness-reviewed: bd0fccf57cc26cb8
---

# Preview Card Long-Press Live File Tracking Mode and Edit-Mode Mutual Exclusion

## Background

Users inspecting live-updating text, code, Markdown, HTML/SVG, or image files inside Werkschaft file preview cards (`agents-plugin-tool/internal/wsdashboard/assets/preview.js`, shared across session cards, session explorer cards, and global gallery `host0`) currently have to click the Refresh button (`refresh-cw`, `preview.js:99`) repeatedly to see external edits made by agents or tools.

The repository already has a zero-steady-stat native directory watcher (`agents-plugin-tool/internal/wsdirwatch`, using `golang.org/x/sys` `ReadDirectoryChangesW` / `inotify` / `kqueue` without third-party watcher deps), but it currently supports directory-wide watches only and returns `ErrUnsupported` on macOS when a directory exceeds 128 non-directory entries (`defaultMaxDarwinFileHandles = 128`, assigned to `maxDarwinFileHandles`; `watch_darwin.go:20-23,130-147`).

Approved visual/interaction reference: `ai-docs/assets/mockups/261210/preview-file-tracking/index.html` (committed `a3179f5222`, approved under `(3311)=ok`).

## Decisions

### `(3303)` & `(3311)` Independent Deliverable and Approved Compact Inline-Expanding Mockup

- Deliver long-press file tracking as an independent feature ticket separate from region capture.
- Visual and interaction reference: `ai-docs/assets/mockups/261210/preview-file-tracking/index.html` (commit `a3179f5222`):
  - **Short click** on the preview card Refresh button (`preview.js:99`) keeps immediate one-shot reload (`load(c, true)`).
  - **0.75s long-press** (`HOLD_DURATION_MS = 750`, supporting pointer + keyboard hold, Escape/blur/visibility cancel, and post-hold click suppression) draws a dynamically sized SVG rounded-rect hold progress ring around the Refresh button and toggles Live File Tracking mode on/off.
  - **Compact inline-expanding button (no separate wide pill)**: while tracking is active, the Refresh button itself smoothly expands inline to display the compact elapsed time since last sync using **exact seconds `0초`–`59초`**, then `N분`, then `N시간+` (never `"방금"`). The 1s relative-time ticker runs ONLY while tracking is active and pauses when `document.hidden` is true (snapping cleanly on visibility restore, per `ai-docs/manuals/performance.md:57-77`).
  - Tracking state is in-memory per card (closing a card or unloading the tab immediately stops tracking and tears down its subscription).

### `(3306)` Local-Viewer-Only Scope and Supported Card Types

- Enforce the **local-viewer-only** boundary matching `261210-feat-file-preview-card-editing-and-save` (`(3231)`): loopback peer + loopback `Host` + same-`Origin` / non-cross-site (`access.go:312-332`, `fs_routes.go:198-228` `browseRootWith` / `host0`). Remote LAN viewers see manual-refresh-only (long-press tracking disabled/unavailable).
- Support session workspace root files and Global Gallery (`host0` with validated explicit root) cards for text/code/Markdown, HTML/SVG (`kind: "frame"`), and image (`kind: "image"`) previews.
- Exclude `video`, `audio`, and outside-root (`/fs/outside`, `d.out`) paths in v1 (plus symlink escapes outside validated roots).

### `(3307)` Zero-Polling OS Watching with macOS >128-File `EVTONLY` Single-File Fallback

- Add a dedicated single-file watch entry point in `internal/wsdirwatch` (e.g., `StartFile(path, changed, failed)`) without altering existing `Start(dir, ...)` callers (`wsconfig/ram_snapshot.go`).
- **Zero steady-state polling on all supported OSes** (Windows `ReadDirectoryChangesW` filtered to target basename + parent re-arm; Linux `inotify` parent dir filtered to target basename + ancestor/rename re-arm; macOS `kqueue` `EVFILT_VNODE`).
- **macOS >128-file directories (`(3307)=a`)**: `StartFile` opens ONLY the target file's `O_EVTONLY` vnode fd + its parent directory `O_EVTONLY|O_DIRECTORY` fd (2 fds regardless of how many sibling files exist in the directory), re-arming cleanly on atomic temp+rename or unlink+recreate so directories with >128 files work with zero polling and never hit `maxDarwinFileHandles`.
- Coalesce burst/atomic-save events (e.g., ~240ms debounce window) so atomic temp+rename saves trigger a single clean preview reload.
- On unrecoverable watch failure (file deleted permanently, permissions revoked, unsupported OS, or `404` from an older daemon), gracefully exit tracking mode and show a clear inline watch-error notice while preserving manual one-shot refresh.

### Mutual Exclusion with `text-card-editing` (`261210-feat-file-preview-card-editing-and-save`)

- Live File Tracking and Edit Mode are strictly mutually exclusive on text/code/Markdown preview cards:
  - Long-pressing Refresh while Edit Mode is active and **clean** automatically exits Edit Mode (`viewOnly = true`) and starts tracking.
  - Long-pressing Refresh while Edit Mode is **dirty** invokes the shared inline dirty-guard confirmation (`저장 후 계속` / `변경 버리고 계속` / `취소`) before leaving Edit Mode and starting tracking. (pending 261210-feat-file-preview-card-editing-and-save)
  - Entering Edit Mode (Eye toggle) while tracking is active automatically stops tracking and closes its watch stream first.
- Implement cleanly via a narrow card-state hook so mutual exclusion works whether `261210-feat-file-preview-card-editing-and-save` lands before or after this ticket.

### Transport and Resource-Bound Architecture

- Refcounted `fileWatchHub` in `internal/wsdashboard` deduplicating concurrent watches on the same canonical file path with a bounded active-watch cap and immediate teardown on subscriber disconnect.
- Local-viewer-gated watch stream endpoint served over WebSocket (`(3348)`), writing through the existing `streamSink` (`sse.go:1223-1272`, `stream_ws.go` `serveWebSocket`) with automatic cleanup on card close / tab disconnect / dead-peer write deadline, emitting lightweight `change`/`end` events (`(3346)`) so the card invokes its existing `load(c, true)` reload path (frames reload as a fresh navigation; images need the `(3349)` version token).

### `(3346)` Watch Route, Event, and Card Hook Contract

- Route: `GET /s/<reply-id>/fs/watch?path=<p>[&root=<abs>]`, a live stream (WebSocket upgrade, `(3348)`) addressed exactly like `/fs/preview` (`host0` requires a validated `root`). Validation runs before the upgrade; a refusal is a plain HTTP error with no stream: `403` for a non-local viewer, `404` for a missing, outside-root, or symlink-escaping target or a kind outside the admitted set, `429` when the hub's active-watch cap (32 distinct canonical paths per daemon; subscribers to an already-watched path share its watch) is reached.
- Admitted kinds (one allowlist, applied identically to the route and to `watchable`, matching `(3306)`): preview answers of kind `text` (text, code, and `host0` HTML/SVG, which `host0` serves as `text` with `source: true`), `markdown` (`.md`/`.markdown`), `frame` (session HTML/SVG), and `image`. Every other kind (`video`, `audio`, `pdf`, `diff`, `none`) is refused.
- Events carry no file content; the card re-fetches through `load(c, true)`:
  - `change` with data `{}` once per coalesced burst.
  - `end` with data `{"reason": "deleted" | "failed"}`, after which the server closes the stream.
- The `/fs/preview` response gains an optional `watchable: true` when the same policy would admit a watch (local viewer, in-root, admitted kind), following the additive `editable` field precedent of `(3244)`. Absent or false (remote LAN viewer, unsupported card, older daemon), or `openStream` not defined on the page (`typeof openStream !== "function"`, e.g. `preview.js` delivered through `frame_assets.go` without the `dashboard.js` bundle) → the Refresh button stays click-only: no hold ring, a press of any length reloads once.
- Client: one `openStream` connection (`dashboard-stream.js`) per tracking card. On `end` or `on.drop` the card closes the stream (no reconnect) and exits tracking with the inline watch-error notice. Tracking start runs one `load(c, true)` to reconcile drift made while untracked (mockup `startTracking`); every successful load restarts the elapsed counter at `0초`.
- Card hook, module-private in `preview.js`:
  - `stopTracking(card, reason)`: idempotent; closes the stream and stops the ticker. The Eye unlock path calls it before entering Edit Mode.
  - `releaseEdit(card) -> Promise<boolean>`: `true` when the card is not editing, after a clean exit, or after the dirty guard's `저장 후 계속` / `변경 버리고 계속`; `false` on `취소`. Long-press start awaits it before subscribing.
  - Until `261210-feat-file-preview-card-editing-and-save` lands, `releaseEdit` resolves `true` immediately and nothing calls `stopTracking` from an Eye path; whichever ticket lands second wires its side.
  - The editing ticket routes Reload (↻) through its dirty guard; this ticket replaces the Refresh button's plain `run` with gesture handlers, so whichever ticket lands second keeps that dirty guard on the short-click `load(c, true)` path.
- Dedicated per-card stream route over multiplexing watch events onto the session stream - closing a per-card connection gives card-close teardown for free, while the session stream also serves LAN viewers and outlives individual cards.

### `(3348)` Watch Stream over WebSocket via `openStream`

- The watch route upgrades to WebSocket through `serveWebSocket` (`stream_ws.go`) and the card connects with `openStream`, over a per-card `EventSource` on plain SSE - `dashboard-stream.js` `openStream` documents that every live dashboard stream uses WebSocket because browsers count WebSockets apart from the six HTTP/1.1 connections per host; long-lived `EventSource`s across cards and tabs would starve `/fs/preview` fetches, including the reload each `change` triggers.

### `(3349)` Image Reload Version Token

- On every reload of an `image` card, the client appends a page-wide reload counter (`&v=<n>`, one counter shared by all cards in the document) to the raw `src`, over relying on `Cache-Control: no-cache` - the browser reuses an already-loaded image for the same URL within one document, so an unchanged `src` (`fsURL(..., "raw", ...)`) keeps showing the stale picture; a per-card counter would collide across cards sharing one watched path. A client counter needs no change to the preview answer.

### `(3350)` Persistent Refresh Element

- The Refresh/tracking control is one persistent DOM element per card, passed to `card.actions` as a node (accepted by `Card.prototype.actions` in `cards-unit.js`), over a fresh `{icon, run}` descriptor - `head()` runs on every `load()`/`draw()` and rebuilds descriptor buttons, which would drop the expanded counter, the hold ring, the hold listeners, and a hold in progress on each `change` reload.

### `(3347)` Delete/Recreate Grace and Terminal Policy

- When the target disappears (unlink or rename-away), the watch keeps its parent watch armed and starts a 2 s grace timer (injectable clock in tests, per `ai-docs/manuals/testing.md`). A create or rename-into of the target basename within the grace cancels it and emits one `change`; expiry emits `end` `deleted`.
- `wsdirwatch` reports removal or rename of the watched directory or an ancestor through `failed` (`watch.go` `Start` contract), so on `failed` the hub `Lstat`s the parent directory once: gone → `end` `deleted`; present → `end` `failed`.
- Existence is decided by one `Lstat` per coalesced burst (event-driven, never a steady-state stat).
- Grace window over ending tracking on the first unlink - unlink+recreate saves must survive under `(3307)`, and a 2 s window covers editor delete-then-write sequences while still ending tracking promptly for a real deletion.

### Compatibility Tier (T0 Transparent)

- New local-viewer watch stream endpoint and additive client-side tracking UI follow `ai-docs/manuals/release-compatibility.md:62,76-79` and precedent `(3244)`: older clients ignore new routes and the optional `watchable` field; newer JS against an older daemon sees no `watchable` and stays click-only, and degrades cleanly to manual-refresh-only if the watch endpoint returns `404`. No shared-store or `/mcp` protocol changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- Binding manuals from `AGENTS.md`:
  - `ai-docs/manuals/performance.md`: AhnLab V3 corporate Windows file-touch minimization, zero steady-state stat/polling, pause 1s UI ticker on `document.hidden`, frame-free idle.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent compatibility.
  - `ai-docs/manuals/dashboard-style.md`: borderless tonal surfaces, compact single-row header, no bulky text buttons.
  - `ai-docs/manuals/frontend-typescript.md`: existing `preview.js` / `cards-unit.js` stay classic JS.
  - `ai-docs/manuals/live-ui-workflow.md`: live UI verification workflow.
  - `ai-docs/manuals/testing.md`: event-driven sync, no sleeps, AST timer discipline.
  - `ai-docs/manuals/shipped-surface-boundary.md`: shipped-surface boundary rules.
- Zero new third-party Go watcher dependencies (`go.mod` stays on `golang.org/x/sys`).
- All new UI strings (tracking active/stopped, watch-error notice, relative-time units `초`/`분`/`시간`, edit-mode exclusion tooltips) use `wsT("js....")` and stay synchronized across all **11** locale tables in `internal/wsi18n/tables/` (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`), passing `wsi18n/keys_test.go`.
- Respect the 360px zero-wrap preview card header budget alongside `text-card-editing` and `preview-region-capture`.

## Prior Decisions

- 9d77ec581 (2026-12-10, commit): "Reused dark Material tonal tokens and card/header/guard conventions from dashboard-style.md, preview.js, and 261210/text-card-editing." — bearing: supports
- 261210-feat-file-preview-card-editing-and-save (2026-12-10, commit): "261210-feat-file-preview-card-editing-and-save" — bearing: constrains
- 2c25a0162 (2026-12-07, commit): "Use the existing shell LRU with 16 answers and 2*1024*1024 string-length units, not a second cache implementation." — bearing: constrains
- 261110-feat-ws-dashboard-file-preview (2026-11-11, Result): "Unpinning a preview card makes it the slot and closes the other unpinned preview card." — bearing: constrains
- 701cf55a9 (2026-11-12, commit): "The card reuses the preview kind rather than a new card kind: the answer has the preview route's shape, so drawing is shared and only the request differs." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdirwatch/, internal/wsdashboard/assets/preview.js, backend watch hub and WebSocket stream route, internal/wsi18n/tables/ |
| scope.surface | public-interface | New local-viewer WebSocket watch stream endpoint, optional `watchable` preview field, and exported wsdirwatch.StartFile |
| scope.new_public_symbol | yes | Proposed StartFile(path, changed, failed) |
| scope.new_type_contract | yes | New `change`/`end` stream events, `watchable` field, and `stopTracking`/`releaseEdit` card hook, specified in (3346) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdirwatch/watch_*_test.go, internal/wsdashboard/fs_routes_test.go, gallery_browser_test.go, internal/wsi18n/keys_test.go; new test filenames unspecified |
| complexity.reuse_points | confirmed | Read wsdirwatch.Start, wsconfig/ram_snapshot.go, preview.js actions/load, access.go localViewer/TrustedWrite, fs_routes.go browseRootWith, sse.go streamSink, stream_ws.go serveWebSocket, dashboard-stream.js openStream, cards-unit.js Card.prototype.actions node support |
| complexity.side_effect_risk | high | Native handles, refcounted streams, card lifecycle and concurrent file replacement span OS and browser resources |
| risk.correctness | high | Atomic rename/recreate and ancestor changes must preserve containment and timely re-arming on three OSes |
| risk.fit | moderate | Shared actions toolbar must coexist with pending editing and region-capture siblings inside 360px |
| risk.test | high | Requires three-OS watcher coverage, race checks and gesture/visibility/lifecycle browser coverage |
| risk.security_or_contract | high | New filesystem subscription route must enforce local-viewer and canonical-root boundaries throughout watch lifetime |

## Phases

### Phase 1: Single-File Zero-Polling Watcher (macOS EVTONLY >128 Fallback), Local-Viewer Watch Stream Hub, and Compact Long-Press Tracking UI

1. **`internal/wsdirwatch` single-file watcher (`StartFile`)**:
   - Cross-platform single-file watch: Windows `ReadDirectoryChangesW` filtered to target basename + parent re-arm; Linux `inotify` parent dir filtered to target basename + ancestor/rename re-arm; macOS single-file `O_EVTONLY` vnode fd + parent-dir `O_EVTONLY|O_DIRECTORY` fd with rename/recreate re-arm supporting >128-file directories with zero polling.
   - Preserve existing `Start(dir, ...)` callers (`wsconfig/ram_snapshot.go`).
   - Unit tests covering atomic temp+rename saves, delete/recreate, >128 sibling files on darwin, and clean close.
2. **`internal/wsdashboard` `fileWatchHub` & local-viewer WebSocket watch route**:
   - `GET /s/<reply-id>/fs/watch` per `(3346)`: local-viewer + path-containment validation (session root + `host0`, rejecting outside-root, symlink escapes, kinds outside the `(3346)` allowlist, remote LAN) with the `403`/`404`/`429` refusals, and the optional `watchable` field on `/fs/preview`.
   - Refcounted deduplication on canonical file path, 32-path active-watch cap, ~240ms debounce coalescing, `change`/`end` events, the `(3347)` delete/recreate grace and parent-`Lstat` reason choice, and instant cleanup on connection close via `serveWebSocket` / `streamSink` (`(3348)`).
   - Unit and `-race` tests.
3. **`internal/wsdashboard/assets/preview.js` + CSS + 11-locale i18n**:
   - 0.75s long-press hold gesture (`HOLD_DURATION_MS = 750`, pointer + keyboard hold, Escape/blur/visibility cancel, post-hold click suppression) with dynamic SVG rounded-rect hold ring, while preserving short-click one-shot reload (`load(c, true)`).
   - Compact inline-expanding refresh button with exact seconds (`0초`–`59초`, `N분`, `N시간+`, never `"방금"`), `document.hidden` 1s ticker pause/restore, watch-error fallback notice, click-only Refresh when `watchable` is absent, the watch stream opened with `openStream` (no reconnect on `on.drop`), the persistent Refresh element of `(3350)`, the `(3349)` image reload version token, and `text-card-editing` mutual exclusion through the `(3346)` `stopTracking` / `releaseEdit` hook (clean auto-switch, dirty-guard hook, Eye-toggle auto-stop).

## Verification

- Capture screenshots of the implemented card states (idle Refresh, mid-hold ring, tracking with expanded counter, watch-error notice, edit-mode switch, 360px width) and compare them side by side, together with the interactions (compact inline-expanding refresh button, dynamic rounded-rect hold ring, exact-second counter, edit-mode mutual exclusion), against the approved mockup `ai-docs/assets/mockups/261210/preview-file-tracking/index.html`.
- `w5090` Go tests & `-race`:
  - `internal/wsdirwatch`: single-file atomic save, rename re-arm, clean close; compile-check `darwin`/`windows`/`linux` via `GOOS=... go vet` / `GOOS=... go test -c` (compile only; foreign test binaries cannot run on the w5090 Linux host).
  - `internal/wsdashboard`: local-viewer auth rejection for remote/outside/audio/video (`403`/`404`), `429` at the active-watch cap, `watchable` present only for admitted targets (`text`, `markdown`, `frame`, `image`), refcounted hub cleanup on disconnect, debounce coalescing, recreate within grace → one `change` and grace expiry → `end deleted` (injected clock), parent removal → `end deleted` vs other `failed` → `end failed`, browser tests for a click-only Refresh without `watchable`, an image card showing the new picture after a `change`, the hold ring and counter surviving a `change` reload, for short-click vs 0.75s long-press, exact-second formatting, `document.hidden` pause, and edit-mode mutual exclusion.
  - `internal/wsi18n`: `keys_test.go` across all 11 locale tables.
- Browser-test build tag: `261209-refactor-go-test-throughput-browser-and-git-split` (ready) puts `*_browser_test.go` behind an opt-in build tag. Whichever ticket lands second tags this ticket's new Playwright tests accordingly and runs them on `w5090` with that tag.
