---
title: 파일·HTML 카드 스크롤 10,000건 O(1) LRU · 경로 키 폴백 · IndexedDB 비동기 델타 영속화
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 20c40f580b49534d
sage-review-design-reviewed: 20c40f580b49534d
completed: 2026-12-10
---

# Bounded 10,000-Entry O(1) Card Scroll LRU, Path-Keyed Fallback, and IndexedDB Delta Persistence

## Background

Dashboard file and HTML preview cards currently lose scroll positions across routine workflows and cannot scale to large working sets:

1. **Ephemeral instance-only keying & slot retarget resets:** Preview-card view state is keyed by card instance ID (`c:<cardId>`, `agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js:427`, `cards-view-state.js:25-30`); the same table also stores panel `p:` and zoom `z:` keys (`cards-view-state.js:25-40`). Closing and reopening a file assigns a new `cardId`, resetting the user to top. Reusing a preview slot for another file (`A -> B -> A` at `preview.js:824`, global panel `updateGlobal` at `:634`, and explorer inline pane `pane.open` at `:726`) calls `resetPreviewScroll` (`preview.js:315-320`) and discards the outgoing file's scroll and HTML iframe sub-target state.
2. **Orphaned closed-card entries:** `Card.prototype.close` (`cards-unit.js:565-578`) never deletes `c:<cardId>` from the in-memory `ws.gallery.view` table (`cards-view-state.js:4-7`). Because per-session `Map`s have no entry cap (only the outer `WsShell.memo` caps at 64 session tables at `shell.js:488-517`), closed instance keys accumulate indefinitely until the entire session table is evicted.
3. **Synchronous whole-document `sessionStorage` bottleneck:** Persistent scroll state (`cards-scroll-storage.js:1-62`, key `ws.dashboard.card-scroll.v1`) truncates to 32 cards/session, 50 sessions, and 262,144 UTF-8 bytes using synchronous whole-document `JSON.stringify` and an O(N^2) byte-eviction loop (`cards-scroll-storage.js:47-52`). Every save re-stringifies and re-encodes the whole document synchronously on the main thread (O(N) per save, O(N^2) under byte eviction, `cards-scroll-storage.js:41-54`), so scaling this mirror to 10,000 entries grows that cost on every session swap and `pagehide`; entry size ranges from ~100 B for path-only rows to several KiB for frame rows (`docPath` ≤4096 chars, ≤8 sub-targets, `cards-scroll.js:123-129`), so frame-heavy sets also risk the per-origin `sessionStorage` quota.

## Decisions

- **(3423)=b — Generous ~10,000-entry scroll persistence capacity:** Expand scroll/view-state retention (including HTML preview iframe sub-targets, zoom, and explorer inline previews) to a bounded 10,000-entry working set that survives session swaps, F5 reloads, and Electron restarts.
- **(3424)=a — Instance keys + path-keyed LRU fallback + close orphan cleanup:**
  - Keep per-card instance keys (`c:<cardId>`) as the primary key for open cards so two simultaneously open cards displaying the same file maintain independent scroll positions.
  - Add a path-keyed LRU fallback (`f:<previewKeyNoLine>` scoped per session and for global previews, using `previewKeyNoLine` from `preview.js:311-314`) used when a card has no `c:<cardId>` entry (close→reopen) and on slot retargeting (`A -> B -> A` in `WsPreview.open`, `updateGlobal`, and explorer `pane.open`).
  - On `Card.prototype.close` (`cards-unit.js:565-578`), flush the closing preview card's final scroll/frame/zoom state into its path fallback key `f:<previewKeyNoLine>` (or clear `f:` if explicitly reset to `(0, 0)`) and delete the dead `c:<cardId>` instance key from RAM and persistent storage so orphan instance keys never leak.
  - *Rejected:* Replacing `c:<cardId>` purely with path keys (breaks independent scroll when two cards view the same file simultaneously).
- **(3425)=a — Two-tier O(1) RAM LRU + IndexedDB per-key async delta store:**
  - **Tier 1 (RAM):** Bounded O(1) `Map`-based LRU (cap `10,000` entries across session and global namespaces, hosted on the top shell window so it survives session swaps) supporting O(1) MRU touch on read/write and O(1) oldest eviction.
  - **Tier 2 (Persistent):** Per-key async delta persistence in IndexedDB (cap `10,000` entries as the retention target; the store may transiently hold up to `10,000 + slack` before a pruning pass trims it back to `10,000`), coalescing rapid scroll writes and persisting only changed/deleted keys via short `readwrite` transactions with bounded hysteresis pruning on a `ts` index — never serializing the whole map on hot swaps.
  - *Rejected:* Raising `sessionStorage` caps on the existing synchronous whole-JSON `ws.dashboard.card-scroll.v1` mirror (keeps synchronous whole-document re-serialization on every save, growing with entry count, and frame-heavy 10,000-entry sets risk the per-origin `sessionStorage` quota).
- **Dedicated IndexedDB database (`ws.dashboard.card-scroll` v1) — Compatibility Tier T0 (transparent):**
  - Use a dedicated IndexedDB database `ws.dashboard.card-scroll` (version `1`, object store `entries` with `ts` index) rather than bumping `ws.dashboard.recovery` from version `1` to `2`.
  - *Source-backed compatibility rationale:* `agents-plugin-tool/internal/wsdashboard/assets/dashboard-drafts.js:48` and `testdata/draft-recovery.browser.cjs:259` open `ws.dashboard.recovery` at version `1`. Bumping that DB to version `2` would cause older binaries/pages to hit IndexedDB `VersionError` on downgrade (breaking draft recovery, T3/T4). A separate `ws.dashboard.card-scroll` v1 DB leaves `ws.dashboard.recovery` completely untouched, avoids script load-order coupling (`CardsScript` at `dashboard.tmpl:96` loads before `dashboard.js` at `:107`), and is transparently ignored by older binaries (T0). Newer binaries perform a best-effort one-time read of legacy `ws.dashboard.card-scroll.v1` `sessionStorage` if IDB is initially empty, and degrade gracefully to RAM + bounded `sessionStorage` fallback only when IndexedDB is unavailable or blocked.
  - *Rejected:* Adding an object store inside `ws.dashboard.recovery` v2 (creates downgrade `VersionError` hazard and couples card scroll storage to composer draft lifecycle).
- **TypeScript module authoring (`ai-docs/manuals/frontend-typescript.md`):**
  - Author the new standalone bounded LRU + IndexedDB delta-store module in strict TypeScript under `agents-plugin-tool/frontend/src/` (built as a classic bundle via `agents-plugin-tool/frontend/build.mjs` and loaded via `generatedAsset(...)`), while editing existing classic-script fragments (`cards-scroll-storage.js`, `cards-view-state.js`, `cards-unit.js`, `preview.js`, `cards-mount.js`, `dashboard-session-view.js`) in place without converting them.
- **(3433) Classic global name:** The new bundle `card-scroll-store-classic.mjs` publishes the single classic global `WsCardScrollStore`, following the `Ws<Name>` convention that `generated_assets_test.go:31` asserts per classic bundle (`WsTextFile`, `WsMacWordNav`, `WsVoiceChunker`, `WsHudExecBadges`, `WsHudCard`); the Phase 1 asset-test update adds the `"WsCardScrollStore ="` symbol entry.
- **(3431) Persistent cap semantics:** `10,000` is the IndexedDB retention target, not a strict instantaneous ceiling; the store may transiently reach `10,000 + slack` (slack bounded, e.g. `256`) and a pruning pass then trims the oldest `ts` entries back to `10,000`. The RAM tier stays a strict `10,000` ceiling. Follows from (3425)=a's bounded hysteresis pruning.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Hot-path performance:** Zero synchronous whole-map `JSON.stringify` on `saveSessionView` / `pagehide` when IndexedDB is available. Maintain a single active IndexedDB connection handle per shell window; write only coalesced dirty key deltas; enforce O(1) RAM LRU ops and bounded cursor-based IDB pruning (hysteresis slack above `10,000` so routine writes do not scan the store).
- **Explicit scroll-intent & stale-hydration guards:**
  - Opening a file with an explicit line anchor (`o.line` set) MUST jump to that line instead of applying cached scroll over `#L`.
  - Explicitly scrolling an open card back to `(0, 0)` (clearing default scroll) MUST delete both `c:<cardId>` and its path fallback key `f:<previewKeyNoLine>` (in RAM and queued in IDB) so returning to top survives F5 and close→reopen. "Explicitly" means a user-scroll transition from a non-default to a default state on that card; a card that merely sits at the top (never scrolled, or restored at top) MUST NOT delete `f:`, so an untouched sibling card of the same file never erases the position another card saved on close.
  - Late-arriving async IDB hydration MUST NOT clobber scroll if the user has already scrolled, the card has retargeted/closed, or the restore generation has advanced (preserve existing `cards-scroll.js` generation/cancel/clamped-scroll invariants).
- **Zero reading-hook cost (preserves `261208-feat-ws-dashboard-file-card-scroll-preservation`):** `gallery-view-state.browser.cjs` test (g) (`:100-121`) MUST keep `__readingCost` at `{scroll:0, storage:0, timers:0}`: no `setTimeout`/`setInterval`, no `Storage.setItem`, and no `scroll` listener registration inside the scroll path, `viewState`, `restoreView`, `resumeView`, or `WsCards.snapshotView`. Store writes inside those hooks only mark RAM dirty keys; the IDB flush runs at boundary triggers outside the hooks (see Phase 1), and hydration/`getAsync` inside `restoreView` uses IDB request callbacks or promises, never timers.
- **Shell-realm hygiene (`shell.js:481-486`):** The shell-held store keeps only strings, numbers, and structures created in the shell window's own realm; values crossing from a framed page are copied in as encoded JSON/primitives, never as frame-realm objects or closures, so an evicted session frame's realm stays collectible.
- **`preview.js` size budget (Prior Decision 6c0544b386):** `preview.js` is 39,038 B against its 40 KiB guard and three other `ready/` tickets also extend it. Put the retarget save, `f:` lookup, and close-flush helpers in the TS bundle or the `cards-view-state.js` fragment; `preview.js` gains only call sites and stays under 40 KiB.
- **Isolation boundaries:** Do not modify `ws.dashboard.recovery` (`dashboard-drafts.js`) or commit build outputs under `agents-plugin-tool/internal/wsdashboard/assets/generated/` (except `PLACEHOLDER`). No daemon-side Go API or on-disk SQLite schema changes.

## Prior Art

- Shell-owned in-memory LRU: `agents-plugin-tool/internal/wsdashboard/assets/shell.js:488-517` (`WsShell.memo`) and `cards-gallery-cursor.js:20-25` (`galleryShellMemo`).
- IndexedDB open/fallback pattern: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-drafts.js:45-79` (`ws.dashboard.recovery` graceful `null` fallback on `onerror`/`onblocked`).
- Preview key & frame sub-target encoding: `preview.js:311-327` (`previewKey`, `previewKeyNoLine`, `carryPreviewScroll`), `cards-scroll.js:123-129` (`cleanFrame`, ≤8 sub-targets, `docPath` ≤4096 chars), `cards-scroll-storage.js:15-31` (`scrollEncode`/`scrollDecode`).
- Classic TypeScript bundle integration: `agents-plugin-tool/frontend/build.mjs`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`, `generated_assets_test.go`, `pages.go`, `asset_source_test.go`.

## Prior Decisions

- f1fdc794b9 (2026-12-10, commit): "Final w5090 focused gate passed: 29 JS tests, Linux and Windows vet, selected Scroll/Preview/Card/Board/Panel/Mockup/Viewer non-browser race tests, and 45 file-card Browser checks." — bearing: constrains
- 6c0544b386 (2026-12-08, commit): "Shared classic fragments keep preview.js under its 40 KiB guard." — bearing: constrains
- 0e6d96db9c (2026-11-27, commit): "Matched postMessage senders against target iframe.contentWindow so cross-card zoom wheel and Ctrl/Cmd+0 reset events apply only to the originating HTML iframe." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/card-scroll-store.ts, frontend/build.mjs, assets/cards-view-state.js, assets/preview.js, assets/dashboard.tmpl, pages.go, frame_assets.go and tests under agents-plugin-tool/ |
| scope.surface | cross-module | New classic frontend bundle bridges shell-owned state, WsCards and WsPreview; no daemon API change |
| scope.new_public_symbol | yes | Classic bundle card-scroll-store-classic.mjs exposes global WsCardScrollStore (decision 3433) to existing classic scripts |
| scope.new_type_contract | yes | Planned Entry and EncodedEntry records, getAsync(key), and IndexedDB entries keyPath contract |
| scope.test_surface | new-files | agents-plugin-tool/frontend/src/card-scroll-store.test.ts plus existing dashboard Node and browser suites |
| complexity.reuse_points | confirmed | Read WsShell.memo, galleryShellMemo, scrollEncode/scrollDecode, cleanFrame and dashboard-drafts.js open/fallback |
| complexity.side_effect_risk | high | Async persistence and hydration cross close, retarget, session teardown and shell lifetimes |
| risk.correctness | high | Late hydration and tombstones must preserve explicit top resets, independent cards and line anchors |
| risk.fit | moderate | New TypeScript classic bundle must integrate with existing classic fragments and shell-owned memo |
| risk.test | high | Requires mock IndexedDB transactions and browser lifecycle coverage across iframe and session remounts |
| risk.security_or_contract | moderate | New persistent browser record contract and legacy migration must preserve existing draft DB and iframe isolation |

## Phases

### Phase 1: Bounded 10k O(1) RAM LRU, Dedicated IndexedDB Delta Store, Path Fallback & Orphan Cleanup

#### Goals & Contract

1. **TypeScript LRU & IndexedDB delta-store module (`agents-plugin-tool/frontend/src/`):**
   - Create a strict TypeScript module (e.g., `agents-plugin-tool/frontend/src/card-scroll-store.ts`, exposed as a classic bundle `card-scroll-store-classic.mjs` via `frontend/build.mjs` and read via `generatedAsset("card-scroll-store-classic.mjs")`, publishing the single classic global `WsCardScrollStore` per decision (3433), with matching `generated_assets_test.go` and `asset_source_test.go` updates).
   - **Load placement & shell ownership:** The top-window instance lives in the `shell` template's document (`dashboard.tmpl:117-183`); framed session pages (`{{if .Frame}}` branch, `dashboard.tmpl:69-75`, whose card scripts ride `FrameScriptFile` assembled in `frame_assets.go:144-171`) and standalone non-frame pages (`dashboard.tmpl:94-98`) also load the bundle. Add it to the build's inlined classic list (`build.mjs:150`, inline guard) and place it ahead of the cards fragments so it rides both `CardsScript` and `FrameScriptFile`, and inline it unconditionally in the `shell` template (the shell loads `CardsScript` only under `.SysOpen`, `dashboard.tmpl:178-179`). At start the bundle resolves its instance as `window.top.WsCardScrollStore` when a same-origin top shell provides one, otherwise it creates a local instance (standalone page or no shell). Evaluation is idempotent: when `window.WsCardScrollStore` already exists in the same window (the `.SysOpen` shell evaluates the bundle twice, inline and via `CardsScript`), a re-run returns that instance before creating any state or opening IDB. Only the shell-realm instance opens the IDB connection and owns flush state, so one connection exists per shell window and deltas queued from an evicted frame are not lost with it. Extend `frame_assets` / `asset_source_test.go` assertions to cover each placement.
   - **Tier 1 — Bounded O(1) RAM LRU (`maxEntries = 10000`):** Single top-shell-hosted `Map<string, Entry>` covering scoped keys (`s:<rid>:c:<id>`, `s:<rid>:f:<previewKeyNoLine>`, `s:<rid>:p:<ref>`, `s:<rid>:z:<key>`, `g:c:<id>`, `g:f:<previewKeyNoLine>`). `get(key)` promotes to MRU in O(1); `set(key, val)` promotes to MRU and evicts oldest (`map.keys().next().value`) in O(1) when `size > 10000`; `delete(key)` removes in O(1). Track pending `dirtyPuts` and `dirtyDeletes` sets for async persistence.
   - **Tier 2 — Dedicated IndexedDB store (`ws.dashboard.card-scroll` v1):**
     - Object store `entries` (keyPath `"key"`, record `{ key: string, v: EncodedEntry, ts: number }`, index `"by_ts"` on `ts`).
     - Keep one open connection handle per shell window (`onerror`/`onblocked`/missing `indexedDB` → `db = null`, non-throwing).
     - Coalesced async delta flush at boundary triggers only (`saveSessionView`/session swap after `snapshotView` returns, card close, slot retarget, `pagehide`, and `visibilitychange` → `hidden`; no timer-based debounce in the reading hooks, per the zero reading-hook cost constraint): opens one short `readwrite` transaction writing only queued puts and deletes. The `pagehide` and `visibilitychange`-hidden flushes call `IDBTransaction.commit()` synchronously after queuing their requests so the final delta does not depend on auto-commit after unload.
     - Read recency: RAM reads mark keys touched; the next boundary flush rewrites touched keys' `ts` in the same transaction (bounded by the touched set), so keys used recently but only read are not pruned from IDB ahead of stale ones.
     - Bounded capacity pruning: when persistent count exceeds `10000 + slack` (e.g. `slack = 256`), prune oldest keys via `by_ts` cursor down to `10000` in a bounded batch (zero O(N^2) scans).
     - Entry shape: each `c:` entry records the `previewKeyNoLine` it was captured for, and restore ignores a `c:` entry whose recorded key differs from the card's current target.
     - Non-blocking hydration: on shell/session mount, hydrate asynchronously without blocking first paint; support single-key async lookup (`getAsync(key)`) for cards mounted before bulk hydration finishes.
     - Legacy migration & degraded fallback: if IDB opens cleanly and is empty, perform a one-time best-effort seed from legacy `sessionStorage` `ws.dashboard.card-scroll.v1` entries; if IDB is unavailable/blocked, fall back to bounded `sessionStorage` writes so tab-local persistence still functions without throwing.
2. **View-state & scroll-storage wiring (`cards-view-state.js`, `cards-scroll-storage.js`, `cards-mount.js`, `dashboard-session-view.js`):**
   - Wire `viewRead`, `viewWrite`, `viewDelete`, and path-key helpers (`viewReadPath`, `viewWritePath`, `viewDeletePath`) onto the shell-hosted 10k LRU + delta store while preserving existing `WsCards` exports (`snapshotView`, `exportViewState`, `importViewState`) and `cleanFrame` / `scrollEncode` / `scrollDecode` shapes.
   - Remove the 32-card / 50-session / 256 KiB synchronous whole-doc `sessionStorage` rewrite and O(N^2) byte-eviction loop (`cards-scroll-storage.js:32-54`) from the normal IDB-backed path.
   - Ensure late-resolving async IDB hydration applies only when the card still has no local scroll state, has not received user scroll interaction, and matches the card's active generation/target key.
3. **Path-keyed fallback, slot retargeting & close orphan cleanup (`cards-unit.js`, `preview.js`):**
   - **`Card.prototype.close` (`cards-unit.js:565-578`):** Before invoking `this.k.close(this)` and removing the DOM element, capture/flush a preview card's final scroll/frame/zoom state into its path fallback key `f:<previewKeyNoLine>` (deleting `f:` if explicitly cleared at `(0, 0)`), then delete the dead `c:<cardId>` entry from RAM and queue its IDB delete.
   - **Preview restore (`preview.js` `restoreView` / `viewRestoreCard`):** Look up `c:<cardId>` first; if absent and `o.line` is not specified, fall back to `f:<previewKeyNoLine>` (restoring scroll, HTML `frame` sub-targets, and `zoom`/`zoomRaw`). Keep `o.line` explicit jumps overriding cached scroll.
   - **Slot retargeting (`preview.js:824` `WsPreview.open` slot reuse, `:634` `updateGlobal`, `:726` explorer `pane.open`):** Before `resetPreviewScroll` wipes outgoing file `A`, save `A`'s live view state into `f:<previewKeyNoLine(A)>` and delete the reused card's `c:<cardId>` (RAM + queued IDB delete; slot reuse keeps the card id, `preview.js:816-827`, `:634`), so an unflushed `c:` entry can never apply `A`'s position to `B` after F5; after switching to target `B` (or revisiting `A` in `A -> B -> A`) without an explicit `line` anchor, look up `f:<previewKeyNoLine(target)>` and seed restore (or start at top if unseen).
   - **Explicit top-reset clearing:** When the user scrolls an open card from a non-default position back to `(0, 0)` with no non-default frame/zoom state (not when a card merely sits at the top), delete both `c:<cardId>` and `f:<previewKeyNoLine>` (RAM + queued IDB delete) so returning to top survives F5 and close→reopen.

#### Verification

- **Frontend TypeScript verify (`npm run verify` on `w5090` / Node >=24):** Add `agents-plugin-tool/frontend/src/card-scroll-store.test.ts` covering 10,000-entry O(1) LRU cap & eviction order, MRU promotion on read/write, delta-only batch flushes (puts + deletes), hysteresis pruning above `10000 + slack` via mock IDB, IDB unavailable/blocked fallback, and one-time legacy `ws.dashboard.card-scroll.v1` seeding.
- **Go & Node unit/asset tests (`w5090` `-race`):** `go vet ./internal/wsdashboard` (Linux + `GOOS=windows`) and `go test -race -count=1 ./internal/wsdashboard -run 'TestCardScrollHelpers|TestGalleryViewStateHelpers|TestDashboardAssetSourceAssembly|TestGeneratedAsset'` (generated test names: agents-plugin-tool/internal/wsdashboard/generated_assets_test.go#L24-L51) — update `testdata/card-scroll.test.cjs` and `testdata/gallery-view-state.test.cjs` for 10k LRU bounds, path fallback, close orphan deletion, and async delta behavior.
- **Playwright Chromium acceptance tests (`w5090` with `WS_PLAYWRIGHT_MODULE` + `PLAYWRIGHT_BROWSERS_PATH`):**
  - `TestFileCardScrollBrowser` (`testdata/file-card-scroll.browser.cjs`): update/extend assertions to verify (1) HTML iframe + text/md/image card scroll persists across session swap and F5 reload via IndexedDB `ws.dashboard.card-scroll` (not limited to 32 keys), (2) close→reopen restores previous position via path fallback while deleting dead `c:<id>` orphan key, (3) slot retargeting `A -> B -> A` (including explorer inline preview) preserves and restores `A`'s position, (4) two simultaneously open cards of the same file scroll independently, (5) explicit `#L` line-anchor open still jumps to the line, and (6) explicitly scrolling back to `(0, 0)` clears both `c:` and `f:` and survives F5 and close→reopen.
  - `TestFileCardScrollBrowser` also covers (7) a framed session page using the shell-held `WsCardScrollStore` (one IDB connection, including in a `.SysOpen` shell that evaluates the bundle twice; state survives the frame's eviction) and (8) an untouched second card of the same file at the top leaving the `f:` entry a closed sibling saved intact.
  - `TestGalleryViewStateBrowser` (`testdata/gallery-view-state.browser.cjs`) passes, including test (g) with `__readingCost` `{scroll:0, storage:0, timers:0}`.
  - `TestDashboardDraftRecoveryBrowser` (`testdata/draft-recovery.browser.cjs`; agents-plugin-tool/internal/wsdashboard/draft_recovery_browser_test.go#L49) passes unchanged, confirming `ws.dashboard.recovery` v1 isolation.

### Result (687bea26d) - 2026-12-10

Landed on `impl/develop/green-doozy-taste` (`a4aa285ed..687bea26d`):

- **Store (`e7cef24d4`, `42b151aab`):** `frontend/src/card-scroll-store.ts` is the strict-TS two-tier store, built as the classic `card-scroll-store-classic.mjs` bundle (`build.mjs`). It provides:
  - a 10,000-entry O(1) `Map` LRU;
  - the IndexedDB `ws.dashboard.card-scroll` v1 store (`entries` / `by_ts`, record `{key, v, ts}`), written by coalesced delta flushes;
  - a final flush that calls `tx.commit()`;
  - a one-time legacy `sessionStorage` seed, and degraded `session`/`memory` modes.
  
  Installation is idempotent and self-installing (`window.WsCardScrollStore`). Frames adopt the same-origin top instance, so only the shell opens IDB. The bundle is inlined in the shell `<head>` (`CardScrollStoreScript`) and prepended to the cards fragments, so it also rides `CardsScript` and `FrameScriptFile` (`pages.go`, `card_scroll_store_asset.go`).
- **Classic wiring (`4566b001f`):** `viewRead`/`viewWrite`/`viewDelete` and the path helpers now go through the store with `s:<rid>:` / `g:` scopes. The synchronous 256 KiB whole-doc rewrite is gone from the IDB path. `c:` entries carry `k` (`previewKeyNoLine`). Other behaviour:
  - Restore order is `c:`, then the `f:` fallback; `#L` line anchors override it.
  - `Card.close` saves `f:` and deletes `c:`.
  - Slot retargeting (`WsPreview.open`, `updateGlobal`, explorer `pane.open`) saves the outgoing target to `f:`, deletes `c:`, and seeds the new target from `f:`.
  - Only a `_viewSeen` explicit reset deletes `c:` and `f:`.
  - Late `getAsync` results are applied only when guarded.
  - `saveSessionView`, `pagehide` and `visibilitychange`→hidden trigger flushes.
- **Review repair (`687bea26d`):** the lite review found 0 Critical and 4 Important issues, all fixed once:
  1. Aborted or failed flush batches are merged back so they retry at the next boundary; newer operations win.
  2. Retention prunes from a shared IDB `count()` in batches of at most 256 by `by_ts`, so several shell windows cannot exceed the cap. Hydration reads only the newest `maxEntries`.
  3. Panel `p:` scroll and mockup `z:` zoom restore after hydration completes, behind mount, target and input guards. A default-position snapshot no longer deletes the stored entry.
  4. An input token stops late lookups from overriding iframe or zoom interaction.
- **Tests (`6c5d4c545`, `b866df5fa`, `935934a21`):** `file-card-scroll.browser.cjs` covers acceptance checks (1)–(8). IDB inspection uses diagnostic connections that bypass the owner-open counter, with probes bounded to 20 s. The `gallery-view-state.browser.cjs` harness now gives the deep topic stream a real height. Its line-68 timeout was pre-existing at `a4aa285ed`: the fixture logs fold into one system-run row, leaving zero scroll range.

Verification on w5090 at `687bea26d`:

- frontend build and package assets: passed, 0 warnings.
- `go vet ./internal/wsdashboard` on Linux and `GOOS=windows`: passed.
- `go test -race -count=1 ./internal/wsdashboard -run 'TestCardScrollHelpers|TestGalleryViewStateHelpers|TestDashboardAssetSourceAssembly|TestGeneratedAsset'`: passed.
- `go test -tags browser -race -count=1` with the same helper selector: 18 card-scroll and 16 gallery helper tests passed.
- `npm run verify`: 2,924 passed, 0 failed, 0 skipped.
- `go test -tags browser -count=1 -run 'TestFileCardScrollBrowser|TestGalleryViewStateBrowser|TestDashboardDraftRecoveryBrowser'`: all passed. FileCardScroll ran 55 checks; gallery test (g) kept `__readingCost {scroll:0,storage:0,timers:0}`; draft recovery is unchanged.

Decisions:

- `resetPreviewScroll` returns early only when the card already holds data for the same target, so a first-open explorer pane can use the `f:` fallback.
- The helper wrappers `TestCardScrollHelpers` and `TestGalleryViewStateHelpers` only build with `-tags browser`. The race command above without the tag runs only the asset tests, so the tagged helper run was added.
- No daemon Go API, SQLite, or `ws.dashboard.recovery` changes. Generated assets are not committed.
