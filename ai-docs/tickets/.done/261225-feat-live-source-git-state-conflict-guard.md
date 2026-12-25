---
title: live-source 워크트리 Git 충돌·작업 감지 가드 및 dev.py 상태 출력 보강
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5776c72e99ecea25
sage-review-completeness-reviewed: 5776c72e99ecea25
completed: 2026-12-25
---

# Live-Source Worktree Git-State and Conflict-Marker Guard with CLI Status Output

## Background

During a live-source UI swap incident (dogfood `#495`), running `git merge` inside the live-mounted worktree wrote Git conflict markers into `internal/wsdashboard/assets/gal-launch-helpers.js`. Because `wsdevassets` has no Git-operation probe or conflict-marker scan and Go's JS bundler concatenates fragments without syntax validation, the watcher published a new revision whose cached cards bundle contained raw conflict markers, replacing the clean last-good snapshot and crashing the dashboard gallery until the Owner manually deactivated live-source. Separately (dogfood `#496`), `scripts/dev.py live-source status` omits `epoch` and `retiring` even though `GET /api/dev/live-source` already returns them.

Owner settled Option (b) (`7543=b` / Home Main `7991=b`): ship both the process guardrail (already landed in `ai-docs/manuals/live-ui-workflow.md` §5 at `develop 52f3904666`) and this product guard in `wsdevassets` / `wsdashboard` / `scripts/dev.py`.

Additional source audit findings addressed by this ticket:
- Four live-source HTTP paths currently bypass `wsdevassets.Cache` and call `root.ReadFile` directly per request (`webcard_proxy.go:959-966`, `insights_page.go:72-80` via `loadInsightsPageShellFor` `:85-105`, `companion_rig_studio.go:106-114`, `companion_state_machine_routes.go:103-125`). Every other live `Root.ReadFile` (`pages.go:880`, `generated_assets.go:110`, `wswhiteboard/render_assets.go:203`, `:531-549`, `wswhiteboard/overlay_assets.go:40`, `wswhiteboard/command_assets.go:25`) already runs inside a registered `liveDashboard`/`liveGeneratedModules`/`liveAssets` `Cache.Load` build. Simply withholding `Snapshot.Revision` bumps is insufficient unless these paths are also cached and hold-gated.
- `internal/wsdashboard/gitbadge.go:185-192` checks 6 Git operation markers (`rebase-merge`, `rebase-apply`, `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`) but omits `REBASE_HEAD`; `wsdashboard` imports `wsdevassets` (`dev_indicator.go:9`), so the zero-subprocess gitdir probe must live in `wsdevassets` without importing `wsdashboard`.
- Decorative CSS comment dividers containing `=======` exist in `internal/wsdashboard/assets/dashboard-settings-sections.css:1-3`, so naive substring conflict detection would false-positive; zero `<<<<<<<` or `>>>>>>>` markers exist in either watched tree.
- `TestDevSwapRouteRefreshAndRevert` (`internal/wsdashboard/dev_swap_test.go:232`) asserts exact `len(state) == 10` on `/api/dev/live-source`, and `scripts/test_dev.py:1320-1340` (`LiveSourceTest.test_status_uses_cookie_exchange_before_get`) asserts HTTP sequencing only (`print` patched out, mocked status carries only `active`/`generation`) without testing printed `live-source status` fields.

## Decisions

- **(8020) [announced] Scope per Owner `7543=b` (= Home Main `7991=b`) and `(7992)`:**
  Implement the live-source worktree Git-state and conflict-marker guard (`#495`) plus `scripts/dev.py live-source status` output for `epoch`, `retiring`, and guard hold state (`#496`). The companion process rule in `ai-docs/manuals/live-ui-workflow.md` is already landed (`52f3904666`) and is out of scope here.

- **(8021) [technical] Zero-subprocess per-worktree Git operation probe in `wsdevassets` covering all 7 markers:**
  Resolve the mounted source root's per-worktree gitdir (located by the ancestor walk in (8032), since the mounted root is the `agents-plugin-tool/` subdirectory, not the worktree) directly inside `internal/wsdevassets` without spawning `git` and without importing `internal/wsdashboard` (avoiding an import cycle with `internal/wsdashboard/dev_indicator.go:9`):
  - Let `<wt>` be the nearest directory at or above the mounted root that contains `.git` (8032).
  - If `<wt>/.git` is a directory, use `<wt>/.git`.
  - If `<wt>/.git` is a regular file starting with `gitdir:`, parse the target path and resolve relative paths against `<wt>` (matching `internal/wsdashboard/worktree_head.go:31-63`).
  - If no ancestor up to the filesystem root has `.git` (non-Git directory or temp test fixture), treat the Git-op probe as clean.
  - Check all 7 per-worktree operation markers in that gitdir (not commondir) via `os.Stat`: `MERGE_HEAD`, `REBASE_HEAD`, `rebase-merge`, `rebase-apply`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`.
  - *Rejected:* (a) Spawning `git` subprocesses on poll ticks or HTTP requests — violates `performance.md`; (b) Importing `internal/wsdashboard` from `internal/wsdevassets` — circular dependency; (c) Checking only `gitbadge.go`'s 6 markers — misses `REBASE_HEAD`.

- **(8022) [technical] Line-aware Git conflict-marker scanner with per-file fingerprint memoization:**
  Scan non-binary watched files under `wsdevassets.AssetDirs` (`internal/wsdashboard/assets`, `internal/wswhiteboard/assets`) inside the watcher/probe path (`watch_state.go` / `watch.go`), never on HTTP requests:
  - Trigger on any line starting at column 0 (byte 0 or immediately after `\n`) with `<<<<<<<` followed by space, tab, `\r`, `\n`, or EOF, OR `>>>>>>>` followed by space, tab, `\r`, `\n`, or EOF.
  - Skip binary files (known binary asset extensions or NUL byte in initial sniff buffer).
  - Memoize per-file scan results keyed by `(path, mtime_ns, size, mode)` inside the watcher (pruning removed paths) so unchanged files incur zero disk reads on steady-state 1s poll ticks; scan only newly added or modified files.
  - *Why:* Catches 2-way, `diff3`, and `zdiff3` conflicts (including truncated leftovers after aborted/manual edits) with zero false positives on CSS comment dividers like `/* ======= */` (`dashboard-settings-sections.css:1-3`) and zero steady-state file-read overhead.
  - *Rejected:* (a) Naive `bytes.Contains(..., "=======")` — false-positives on existing CSS files; (b) Re-reading all watched files every second — wastes disk I/O and violates `performance.md`.

- **(8023) [technical] Publication-level hold state (`Held`, `HoldReason`) pinning last-good revision until clean:**
  Extend `wsdevassets.PublicationStatus` (`internal/wsdevassets/devassets.go:86-90`, today `Snapshot`/`Epoch`/`Retiring`) with additive in-memory fields `Held bool` and `HoldReason string` (plus lock-free/cheap in-memory inspection on `Source`/`Snapshot` so HTTP handlers never hit disk):
  - When an already-mounted clean root enters a Git operation or has watched-asset conflict markers:
    - Set `Held = true` and `HoldReason` to a concise deterministic string naming the cause (e.g., `git merge in progress (MERGE_HEAD)` or `conflict markers in internal/wsdashboard/assets/gal-launch-helpers.js`; when both apply, report the Git operation first).
    - **Withhold advancing `Snapshot.Revision`** so all `wsdevassets.Cache` instances keep serving their last-good memoized output. Mechanism per (8031): withhold the watcher's whole publication (no new `Snapshot`, so `Gen` and `Revision` both stay), because `Cache.Load` memoizes per `*Snapshot` identity (`cache.go:97-175`, `snap.memo[c]`) and the watcher's `Gen+1`/`Revision+1` snapshot (`watch.go:95`) would otherwise trigger a fresh build against dirty disk.
    - When both probes clear on a subsequent watch event or 1s poll tick, clear `Held = false`, `HoldReason = ""`, and publish the clean revision automatically. The existing 1s ticker (`watch.go:134`) fires regardless of watcher mode, but today it only re-walks `AssetDirs` (full-scan mode) or confined symlink targets (native mode) (`watch.go:118-125`, `watch_state.go:12-18`) and nothing in `internal/wsdevassets` stats `.git`; the guard adds the 7-marker gitdir stat to every tick so marker appearance/removal is detected even when no asset file changed.
  - Normal edits on a clean worktree keep existing 40 ms debounce + 1s poll hot-reload latency untouched.

- **(8024) [technical] Cache the 4 raw-disk live HTTP bypasses and fail closed (503, never embedded fallback) when held without last-good:**
  Wrap the four direct `root.ReadFile` live HTTP loaders in `wsdevassets.Cache` registered centrally with the dashboard live-source cache registry (`internal/wsdashboard/devassets.go:17-25`):
  1. `internal/wsdashboard/webcard_proxy.go:959-965` (`webframe.js` / `webinject.js`)
  2. `internal/wsdashboard/insights_page.go:60-104` (Insights shell template/CSS)
  3. `internal/wsdashboard/companion_rig_studio.go:103-194` (Rig Studio template/CSS/scripts)
  4. `internal/wsdashboard/companion_state_machine_routes.go:101-123` (`companion/state-machine/reference.js`)

  Enforce fail-closed hold semantics in `wsdevassets.Cache.Load` (and any live asset loader):
  - When `Held == true` and a last-good cached value exists for the active root, return that last-good value immediately without invoking the build function against dirty disk files.
  - When `Held == true` and NO last-good cached value exists for that cache/route (e.g., route never warmed before conflict began, or cold startup restore of a dirty root), refuse to read disk and return a typed hold error (`ErrHeld` / `HoldError`):
    - JS/CSS/module subresources return bare HTTP `503 Service Unavailable`, `Content-Type: text/plain; charset=utf-8`, `Cache-Control: no-store` (via `writeLiveAssetError`, `internal/wsdashboard/dev_recovery.go:126-148`, extended per (8029)) — never HTML, never silent fallback to embedded assets.
    - HTML page routes without last-good return HTTP `503 Service Unavailable` with a recovery page linking to `/dev/ems` (`writeDevLiteralPage`, `dev_recovery.go:112-122`, already sets `no-store`) — never silent fallback to embedded assets.
  - *Rejected:* (a) Leaving the 4 direct-read handlers uncached — they would continue reading conflicted disk files directly during a hold; (b) Silently falling back to embedded assets — violates live-source recovery contract (`ai-docs/manuals/live-ui-workflow.md`).

- **(8025) [technical] Refuse explicit `POST /api/dev/live-source/swap` (`Swap`) into a dirty worktree (HTTP 409):**
  Before publishing the candidate root on explicit `POST /api/dev/live-source/swap` (route `internal/wsdashboard/daemon_http.go:84`, handler `handleDevLiveSourceSwap` `dev_swap.go:115-175`, which calls `d.swapDevAssets(root)` at `:167` → `wsdevassets.SwapWithStatus`, `devassets.go:47-54`; no `409` is used by the handler today), probe the candidate worktree for Git operation markers and watched-asset conflict markers:
  - If dirty, reject the swap with HTTP `409 Conflict` and JSON payload carrying the refusal/hold reason (`error`, `held: true`, `hold_reason`), leaving the currently active source (prior clean live-source or embedded mode) completely untouched.
  - If daemon startup activates a live-source root that is already dirty, keep live-source active in `Held: true` mode with no last-good (503 until clean, auto-recovers within 1s) rather than silently falling back to embedded. Startup is env-driven only, with no saved-path restore (see (8030)).
  - *Rejected:* Switching `Source.current` to a dirty root on explicit swap — destroys a working prior live-source session unnecessarily.

- **(8026) [technical] Additive `held` / `hold_reason` fields on `GET /api/dev/live-source` and hold indicator on HTML chip:**
  - Extend `GET /api/dev/live-source` (`handleDevLiveSource` `internal/wsdashboard/dev_recovery.go:240-251`, `devLiveSourceStatus` `:253-265`) from 10 keys to 12 keys with two additive fields:
    ```json
    {
      "active": true,
      "path": "...",
      "generation": "...",
      "epoch": 5,
      "retiring": 0,
      "build": "...",
      "swap_allowed": true,
      "swap_refusal": "",
      "last_error": "",
      "ems_url": "/dev/ems",
      "held": false,
      "hold_reason": ""
    }
    ```
    When inactive/embedded, `held` is `false` and `hold_reason` is `""`. Update the exact-key-count assertion in `TestDevSwapRouteRefreshAndRevert` (`internal/wsdashboard/dev_swap_test.go:232`) from 10 to 12.
  - Update `internal/wsdashboard/dev_indicator.go` so that when `active == true && held == true` and last-good HTML is served, the injected chip carries `data-live-source-held="true"` and displays a concise visible hold badge/tooltip containing `hold_reason` (HTML-escaped, linking to `/dev/ems`) read purely from in-memory status.

- **(8027) [technical] Print `epoch`, `retiring`, `held`, and `hold_reason` in `scripts/dev.py live-source status` (folds `#496`) and add output assertions:**
  Extend `live_source("status")` (`scripts/dev.py:389-398`; today `:392` prints only `active`, `path`, `generation`, `build`, `swap_allowed`, `last_error` via `.get`) to print `epoch`, `retiring`, `held`, and `hold_reason` alongside `active`, `path`, `generation`, `build`, `swap_allowed`, and `last_error`, using `.get(...)` defaults so older daemons lacking `held`/`hold_reason` still print cleanly. Add tests in `scripts/test_dev.py` (`LiveSourceTest`) asserting the exact printed lines for active-clean, active-held, and older-daemon payloads. The swap caller needs no new branch: `live_source_request` raises `RuntimeError(f"HTTP {status}: {body}")` on any non-200 (`scripts/dev.py:357-358`), so a 409 refusal body with `hold_reason` surfaces verbatim. Add one `LiveSourceTest` case asserting a mocked 409 swap response raises with `hold_reason` in the message.

- **(8028) [announced] Compatibility Tier: strict T0 (transparent, patch-eligible):**
  - `GET /api/dev/live-source` is a local dev-only HTTP endpoint (`Cache-Control: no-store`, `dev_recovery.go:240-265`). Adding `held` (bool) and `hold_reason` (string) is strictly additive: old `scripts/dev.py` (`scripts/dev.py:389-398`) reads its 6 known keys via `.get` and ignores unknown keys; new `scripts/dev.py` uses `.get(...)` defaults when querying an older daemon.
  - Zero MCP tool, `/mcp` hello, shared store, tracker event, or config/rsrc manifest changes.

- **(8029) [technical] Map hold errors to 503 inside `writeLiveAssetError`; other live build errors keep 500:**
  `writeLiveAssetError` (`dev_recovery.go:126-148`) writes `500` on every branch today (non-local `http.Error` "render failed", local subresource `http.Error(err)`, local full page `writeDevLiteralPage(500, ...)`), and `http.Error` sets `text/plain; charset=utf-8` but not `Cache-Control`. When `errors.Is(err, wsdevassets.ErrHeld)`, all three branches use `503` and subresource branches add `Cache-Control: no-store`; non-hold live build errors keep their current `500` behavior so existing callers (`page_routes.go:41`, `:198`, `:569`, `:637`) need no new branch.
  - *Rejected:* A separate hold-only writer at every call site — duplicates the live/local/full-page branching already centralized in `writeLiveAssetError`.

- **(8030) [technical] Env-driven startup into a dirty root mounts held, not embedded:**
  No saved live-source path is persisted or auto-restored; startup activation is env-driven only (`WS_MCP_DASHBOARD_DEV_SOURCE`, `EnableDevAssets` → `wsdevassets.Open` + `Swap`, `internal/wsdashboard/devassets.go:10-41`). The (8025) startup clause therefore applies to `EnableDevAssets`: a dirty root at startup mounts active with `Held: true` and no last-good (503 until clean, auto-recovers on the next clean tick). Only the explicit runtime swap route refuses with 409.
  - *Rejected:* Falling back to embedded at startup — violates the no-embedded-fallback-while-active constraint and hides the configured source.

- **(8031) [technical] Hold withholds the watcher publication itself, not only the `Revision` counter:**
  `Cache.Load` memoizes builds per published `*Snapshot` (`cache.go:97-175`) and falls back to `good` only on a build error with the same `Root`, and the watcher publishes a new snapshot with `Gen+1`/`Revision+1` per change (`watch.go:95`). So while held the watcher must not publish a new `Snapshot`: `Current()` stays on the last clean snapshot whose memo entries keep serving. Hold state lives in the in-memory publication state read by `CurrentStatus()` and `Cache.Load`. `Cache.Load` on the held current snapshot with no memo entry returns `c.good` when `goodRoot == snap.Root`, else `ErrHeld`, never calling `build`. Explicit swaps keep their current publication path (`devassets.go:141` carries `prev.Revision`).
  - *Rejected:* Publishing the dirty-tree snapshot with an unchanged `Revision` — per-snapshot memoization would still rebuild from conflicted files.

- **(8032) [technical] Locate the gitdir by walking up from the mounted root once per mount (refines (8021)):**
  The mounted `wsdevassets` root is the `agents-plugin-tool` source root, not the worktree: `normalizeDevSource` (`internal/wsdashboard/dev_swap.go:34-62`) descends into the child holding `AssetDirs`, `scripts/dev.py:373` passes `<path>/agents-plugin-tool`, and headless scripts set `WS_MCP_DASHBOARD_DEV_SOURCE=REPO/agents-plugin-tool` (`board-headless.mjs:223`, `palette-headless.mjs:99`, `webcard-headless.mjs:262`); `agents-plugin-tool/` has no `.git`. At mount (and swap preflight) walk up from `Root.Dir()` to the nearest ancestor containing `.git` (a directory or a `gitdir:` file, relative or absolute target), stopping at the filesystem root, and cache the resolved per-worktree gitdir on the mount, so each tick only stats the 7 markers. The probe is clean only when no ancestor has `.git`.
  - *Rejected:* Probing only `<root>/.git` — never fires in the production mount layout.

- **(8033) [technical] Close the detection window, accept the metadata-preserving-write gap, and compute the initial hold before publication:**
  - *Detection window:* the watcher keeps a monotonic change sequence (atomic), bumped on every raw native event and on every poll-detected fingerprint change, before the 40 ms debounce. The watcher also publishes a *settled* sequence each time it finishes evaluating the tree (it publishes, sets a hold, or confirms the tree clean). `Cache.Load` reads both sequences before `build`. It stores the result in `snap.memo` and promotes it to `good` only when the change sequence at build start equals the settled sequence and is unchanged at completion. Otherwise the result is neither memoized nor promoted. This also covers builds that start after a raw event but before the debounced evaluation. The load then re-reads the hold state: when held it serves `good` (same root) or `ErrHeld`, otherwise it returns the result unmemoized. Residual window: in poll-only fallback mode a dirty write is invisible until the next 1 s tick (accepted; native mode is the normal path).
  - *Scan memo gap:* the per-file scan memo stays keyed on `(path, mtime_ns, size, mode)`. A write that preserves all four (`watch.go:161-163`) can leave a stale scan result. Accepted: Git checkout, merge, and conflict writes rewrite files with fresh `mtime_ns`, and native events carry no path (`events chan struct{}`), so a per-event full rescan of ~30 MB of assets would break (8022)'s zero steady-state reads.
  - *Initial hold:* for both explicit swap and env-driven startup ((8030)), compute the Git-op probe and full conflict scan before taking the `publication` lock, and pass the result into `publishLocked` (`devassets.go:134-170`), so `Held`/`HoldReason` are set before `current.Store(snap)` (`:170`). Never do scan file I/O while holding `publication`. The pre-publication scan seeds the new watcher's per-file scan memo.

- **(8034) [technical] Swap preflight is a named exemption from the request-path disk rule, and its result is handed to the mount:**
  The explicit control route `POST /api/dev/live-source/swap` (and env-driven startup) may run the one-off Git-op probe and full conflict scan of the candidate root. Page, asset, and `GET /api/dev/live-source` routes stay in-memory only. The preflight result (gitdir, per-file scan memo, hold verdict) is passed to the mount per (8033) rather than recomputed. A root that turns dirty between preflight and arming is not caught automatically: the new watcher's baseline fingerprint is taken at arming (`watch.go:115-121`), so a write in that gap raises no native event, and native-mode ticks poll only links plus the 7 gitdir stats. Therefore, once native watches are in place at arming, the watcher runs one memoized conflict scan against the seeded preflight memo, reading only files whose fingerprint changed, and sets the hold or publishes from that result. Git-op markers are also caught by the per-tick gitdir stats.

- **(8035) [technical] Hold state belongs to the current mount, and `Cache.Load` reads it lock-free:**
  `Held`, `HoldReason`, and the withheld-pending-publication flag are scoped to the current mount (`publication` epoch). Every `publishLocked` root switch or revert to nil resets them from that mount's own verdict: clean explicit swap → `Held=false`, revert → `Held=false`, `HoldReason=""`. A hold from a prior root never carries over. `Cache.Load` and HTTP handlers read hold state through an atomic tied to the current mount or snapshot, never by taking `publication.mu`. The established lock order is `publication.mu` → `Cache.mu` (`publishLocked` calls `clearEpoch`, `cache.go:59`, `:74`), and `Load` holds `c.mu`, so taking `publication.mu` there would invert it.
  - *Context:* `wswhiteboard` loaders (`loadAssetsFor`, `render_assets.go:199`) only return errors to their callers (`render.go:122-414`, `render_topics.go:167`, …). HTTP status writing for whiteboard content happens in the `wsdashboard` callers, which route live errors through `writeLiveAssetError` (8029).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — zero per-request disk I/O, zero subprocesses in watcher/probe, fingerprint-memoized conflict scan
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified wait criteria, OS/CI parity, no POSIX-only mode assertions without Windows guard
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/) — live-source behavior and /dev/ems recovery contract
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/) — if styling the held dev-indicator chip
- **Zero per-request disk probing:** HTTP handlers must read hold state strictly from in-memory `wsdevassets` status/cache; never stat `.git` or scan files on HTTP request paths. Sole exemption: the explicit `POST /api/dev/live-source/swap` preflight (8034).
- **No import cycle:** `internal/wsdevassets` must remain leaf-level relative to `internal/wsdashboard`.
- **No embedded fallback while live-source is active:** When active live-source is held and a route has no cached last-good, return HTTP 503 (`text/plain` `no-store` for subresources; recovery HTML for pages), never embedded bytes.
- **Linked worktree & Windows path parity:** `.git` pointer `gitdir:` parsing must handle both absolute and relative targets and normalize path separators cleanly across macOS, Linux, and Windows.

## Prior Art

- `internal/wsdevassets/devassets.go`, `cache.go`, `watch.go`, `watch_state.go` — live-source snapshot publication, last-good cache, 40 ms debounce + 1s poll watcher, and `sourceStateWalk` metadata fingerprinting
- `internal/wsdashboard/worktree_head.go:31-63` — zero-subprocess `.git` directory / linked-worktree `gitdir:` file resolution
- `internal/wsdashboard/gitbadge.go:185-192`, `:198-217` — Git operation marker list and `gitOpState` (its `gitDir` comes from `git` subprocess output, `:132-134`, so only the marker names are reusable; extend with `REBASE_HEAD`)
- `internal/wsdashboard/dev_recovery.go`, `dev_swap.go`, `dev_indicator.go` — `/api/dev/live-source`, `writeLiveAssetError` (500 today; 503 hold branch per (8029)), `/dev/ems`, and HTML indicator chip
- `scripts/dev.py:342-398` (`live_source_request`, swap posts `/api/dev/live-source/swap` at `:380`) and `scripts/test_dev.py:1320-1340` — `live-source` CLI and test suite

## Prior Decisions

- 261223-refactor-wsdashboard-devassets-heap-floor (2026-12-23, commit a7f570c665): "supplied spine wsdevassets.CurrentStatus()/SwapWithStatus(root) returning PublicationStatus{Snapshot, Epoch, ..." — bearing: supports
- 261223-refactor-wsdashboard-devassets-heap-floor (2026-12-23, commit a7f570c665): "one publication-lock capture per request keeps snapshot/epoch/retiring mutually coherent, POST returns the status of the actual swap with no second Current read" — bearing: constrains
- 63ab7e47b8 (2026-12-23, commit): "memoFloor approach chosen over eagerly scanning/deleting snapshot memos in Clear: the cache does not (and must not) retain a registry of snapshots" — bearing: constrains
- 5a0c506216 (2026-12-08, commit): "Keep last-good compiled output only within the same root and retain errors for EMS/status." — bearing: supports
- 5a0c506216 (2026-12-08, commit): "unchanged loader/frame/fragment/hashed-module/topic reads use zero live-file reads" — bearing: constrains
- 261207-feat-runtime-live-dev-source-swap-and-ems-recovery (2026-12-07, commit df6283eab3): "T0 additive setting uses existing manifest fields" — bearing: supports
- 261224-refactor-split-dev-and-headless-scripts (2026-12-24, commit 20455b4070): "importing stdlib modules ... directly inside dev_lib/* would bypass mock.patch.object(dev, ...) targets in test_dev.py" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdevassets/{devassets,cache,watch,watch_state}.go; wsdashboard/{webcard_proxy,insights_page,companion_rig_studio,companion_state_machine_routes,devassets,dev_recovery,dev_swap,dev_indicator}.go; scripts/dev.py; scripts/test_dev.py |
| scope.surface | cross-module | wsdevassets PublicationStatus/Cache.Load consumed by wsdashboard and wswhiteboard; dev-only HTTP GET /api/dev/live-source and POST /api/dev/live-source/swap |
| scope.new_public_symbol | yes | wsdevassets ErrHeld or HoldError, exported root cleanliness helper, PublicationStatus.Held and HoldReason |
| scope.new_type_contract | yes | PublicationStatus gains Held/HoldReason; /api/dev/live-source JSON 10 to 12 keys; 409 swap refusal JSON held/hold_reason |
| scope.test_surface | existing | wsdevassets/{cache,watch,status,devassets}_test.go; wsdashboard/dev_swap_test.go:232; scripts/test_dev.py LiveSourceTest 1320-1340 |
| complexity.reuse_points | confirmed | worktree_head.go:31-63 gitdir resolution pattern; gitbadge.go:185-192 marker names; Cache.good last-good fallback cache.go:146-155; writeLiveAssetError dev_recovery.go:126-148; writeDevLiteralPage dev_recovery.go:112-122 |
| complexity.side_effect_risk | high | watcher publication gating changes when Current advances for every live consumer (watch.go:95, cache.go:97-175); 4 previously uncached routes change from per-request reads to cached loads |
| risk.correctness | high | hold/unhold races between watcher tick, publication lock and Cache.Load; per-snapshot memo semantics (cache.go:103-113); metadata fingerprint can miss mtime-preserving writes per watch.go:161-163 comment |
| risk.fit | moderate | must stay leaf-level vs wsdashboard (dev_indicator.go:9) and keep zero request-path disk I/O per performance.md |
| risk.test | moderate | concurrency and watcher-timing tests must use unified wait criteria; Windows gitdir path parity; new Go and Python assertions |
| risk.security_or_contract | moderate | dev-only HTTP contract additive T0 per (8028) plus new 409 and 503 statuses; HTML chip must escape hold_reason |

## Phases

### Phase 1: Add Worktree Git-State & Conflict Guard to `wsdevassets`/`wsdashboard` and Expose Status in `dev.py`

Implement the watcher-level Git-op and conflict-marker guard in `internal/wsdevassets`, close the 4 uncached raw-disk live HTTP bypasses and wire hold status + 409 swap refusal + indicator badge in `internal/wsdashboard`, and update `scripts/dev.py` + `scripts/test_dev.py`.

**Intended behavior:**
1. **`internal/wsdevassets` probe and hold state:**
   - Add zero-subprocess per-worktree gitdir resolver (ancestor walk from the mounted root to the nearest `.git` per (8032), cached per mount; `.git` dir and linked `.git` file `gitdir:` pointer, relative or absolute) checking all 7 markers: `MERGE_HEAD`, `REBASE_HEAD`, `rebase-merge`, `rebase-apply`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`.
   - Add line-aware conflict-marker scanner matching column-0 `<<<<<<<` or `>>>>>>>` (followed by space/tab/`\r`/`\n`/EOF) on non-binary files under `AssetDirs`, memoized per-file by `(path, mtime_ns, size, mode)` inside the watcher so unchanged files are not re-read on 1s ticks.
   - Export a root cleanliness check helper (used by `Swap` preflight) and add `Held bool` + `HoldReason string` to `PublicationStatus` (and `Source`/cache accessors).
   - When an active root becomes dirty, set `Held = true`, `HoldReason = <reason>`, and withhold the watcher's snapshot publication (`Gen`/`Revision` unchanged, per (8031)); when clean again, clear hold state and publish the clean revision automatically.
   - Update `wsdevassets.Cache.Load` so when `Held == true`: return cached last-good for the active root if present; otherwise return a typed hold error without calling the build callback on dirty disk files. Hold state is read lock-free and scoped to the mount (8035). Builds that overlap a watcher change sequence bump are not memoized (8033).
   - Compute the initial hold before `current.Store` for swaps and env startup, outside the `publication` lock, and seed the watcher scan memo from it (8033)/(8034).
2. **`internal/wsdashboard` cache coverage, swap guard, status JSON, and chip:**
   - Wrap the 4 raw-disk live asset paths (`webcard_proxy.go`, `insights_page.go`, `companion_rig_studio.go`, `companion_state_machine_routes.go`) in `wsdevassets.Cache` registered with `internal/wsdashboard/devassets.go` so they serve last-good during holds and return HTTP 503 (never embedded fallback) if uncached while held.
   - Reject explicit `POST /api/dev/live-source/swap` swaps targeting a dirty worktree with HTTP `409 Conflict` + JSON error (`held: true`, `hold_reason`), preserving the prior active source.
   - Expose additive `held` and `hold_reason` in `GET /api/dev/live-source` (updating `TestDevSwapRouteRefreshAndRevert` key count from 10 to 12).
   - Update `dev_indicator.go` to mark/display the hold state (`data-live-source-held="true"`, concise hold label + escaped `hold_reason` tooltip linking to `/dev/ems`) when serving last-good HTML during a hold.
   - Extend `writeLiveAssetError` with the `ErrHeld` → 503 branch (8029), then confirm subresource routes (`page_routes.go`, `generated_assets.go`, whiteboard assets, and the 4 newly cached routes) emit HTTP 503 `text/plain` `Cache-Control: no-store` on hold errors without last-good, and HTML routes emit HTTP 503 recovery page pointing to `/dev/ems`, never embedded fallback.
3. **`scripts/dev.py` and `scripts/test_dev.py` (`#496`):**
   - Print `epoch`, `retiring`, `held`, and `hold_reason` in `scripts/dev.py live-source status` with `.get(...)` defaults for older daemons.
   - Add unit tests in `scripts/test_dev.py` (`LiveSourceTest`) verifying printed status fields across clean, held, and legacy-daemon payloads, plus a 409 swap refusal surfacing `hold_reason` (8027).

**Deferred scope:**
- Frontend polling banner or SSE push notifications for live-source hold state (HTML dev-indicator chip + `/api/dev/live-source` + `dev.py` CLI cover current needs).
- Extending `gitbadge.go` UI badge rendering itself unless sharing the marker list cleanly without import cycles.

**Verification:**
- Go unit/integration tests in `internal/wsdevassets` and `internal/wsdashboard` covering:
  1. Both normal `.git` directory and linked-worktree `.git` file (`gitdir:` relative and absolute), each with `.git` in the parent of the mounted root (the `agents-plugin-tool/` layout) as well as at the root, detect all 7 markers (`MERGE_HEAD`, `REBASE_HEAD`, `rebase-merge`, `rebase-apply`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`); non-Git temp directory passes clean.
  2. Line-aware conflict-marker scanner catches `<<<<<<< HEAD` / `>>>>>>> branch` (2-way and `diff3`) in watched JS/CSS/HTML files, ignores decorative CSS `/* ======= */` dividers and binary files, and memoizes unchanged files by fingerprint (verifying no redundant reads on unchanged poll ticks).
  3. Active clean live-source entering `MERGE_HEAD` or conflict markers in `gal-launch-helpers.js`: sets `held: true`, pins `Snapshot.Revision`, continues serving clean last-good dashboard/whiteboard/generated bundles and last-good HTML with `data-live-source-held="true"`, and auto-recovers within the watcher loop once the marker/conflict is cleared.
  4. All 4 previously uncached routes (`webcard_proxy`, `insights_page`, `companion_rig_studio`, `companion_state_machine_routes`): serve last-good when warmed before hold, and return HTTP 503 (`text/plain` `no-store` for JS; 503 recovery for HTML; never raw conflict bytes and never embedded fallback) when cold during a hold.
  5. Explicit `POST /api/dev/live-source/swap` into a dirty worktree returns HTTP `409 Conflict` with `hold_reason` and preserves the previous active source untouched.
  6. Normal non-conflicted file edit on a clean worktree still hot-reloads normally.
  7. `GET /api/dev/live-source` returns all 12 expected keys including `held` and `hold_reason` (`TestDevSwapRouteRefreshAndRevert` updated).
  8. A cold `Cache.Load` whose build overlaps a watcher change-sequence bump, or starts after a raw event but before the debounced evaluation settles, is not memoized. A conflict written between swap preflight and watcher arming is detected by the arming-time memoized scan. Swap/startup into a dirty root is held before the first request is served. A clean swap or revert after a hold clears `held`.
- Python unit test `python3 -m unittest scripts/test_dev.py` verifying `live-source status` prints `epoch`, `retiring`, `held`, and `hold_reason` cleanly (including older-daemon missing-key fallback).
- Run `go test -race ./internal/wsdevassets/... ./internal/wsdashboard/... ./internal/wswhiteboard/...` via `ws/exec.locked` (splitting heavy `-race` packages per worker hygiene) and confirm `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` pass.

### Result (67aaf25ed9) - 2026-12-25

Landed on `impl/develop/slang-ice-shown` (`372f1c0b6a..67aaf25ed9`, then develop merged at `11994ddbd6`).

**Commits:**
- `4ee7ef61d0`: spine.
- `7ce7dabe8a`: wsdevassets core.
- `cf74bb5722`: wsdashboard wiring.
- `1db2d3a1d5`: `dev.py` status.
- `67aaf25ed9`: review repair.

**wsdevassets** (`guard.go`, `cache.go`, `watch.go`, `watch_state.go`, `devassets.go`):
- The gitdir resolver walks up from the mounted root to the nearest `.git`: either a directory, or a `gitdir:` file with a relative or absolute target. It never spawns a subprocess, resolves once per mount, and stats all 7 markers on every poll tick.
- The column-0 conflict scanner is memoized per file by `(mtime_ns,size,mode)` and skips binaries.
- Each mount has its own `liveState`, holding the hold atomic plus `seq`/`settled`/`armed`. While held, the watcher withholds publication, and Gen and Revision stay pinned.
- `Cache.Load` serves the memo or same-root last-good, and otherwise returns `*HoldError` without building. A build that overlaps an unsettled change seq is neither memoized nor promoted.
- `Probe` runs outside `publication`. `Swap`/`SwapWithStatus`/`SwapProbed` set the initial hold before `current.Store`.
- A real watcher mount starts unsettled (`seq` 1). `SwapProbed` returns only after the arming verdict has been applied, so a write between preflight and arming can no longer pin dirty bytes.
- `Snapshot.RecordError` ignores `ErrHeld`.

**wsdashboard:**
- Five new registered caches replace the four raw-disk live routes: `webframe`/`webinject`, the insights shell, rig studio sources, and the state-machine `reference.js`.
- Lazy generated-module reads are guarded. Hold errors are never stored and never recorded as `last_error`.
- `ErrHeld` maps to 503: `text/plain` with `no-store` for subresources, a recovery page for local full pages, and a framable wrapper for webframe. This also covers held cold `/s/*.mjs` requests.
- Explicit swap into a dirty root returns 409 `{error, held:true, hold_reason}` and leaves the active source untouched.
- `/api/dev/live-source` now returns 12 keys.
- `/dev/ems` gains a Held row.
- The chip carries `data-live-source-held` and an escaped reason tooltip, styled as a `color-mix` warn wash.

**scripts:** `dev.py live-source status` now prints `epoch`, `retiring`, `held` and `hold_reason`, with `.get` defaults. Tests cover the clean, held, legacy and 409 cases.

**Verification:**
- On the integrated head `11994ddbd6`, under local exec.locked: build and vet ok; wsdevassets targeted `-race` and full run ok; wsdashboard targeted `-race` hold/swap tests ok; focused wsdashboard routes ok; `internal/mcp` `TestDashboardLiveAssetsMemoAndEdit` ok; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` ok; `scripts/test_dev.py` 88 OK.
- Earlier, on `1db2d3a1d5`: full non-race wsdashboard (1502s) and wswhiteboard ok. wsdevassets full `-race` ok on darwin (poll) and wsl-build linux (inotify).

**Review:**
- Round 1 used four `:large` lenses. All came back clean with Minor findings only.
- Round 2 was a correctness `:large` review of `1db2d3a1d5..67aaf25ed9`. It was clean with 1 Minor.

**Deferred (lead-accepted):**
- The lazy generated-module set has no seq-stability gate (M4).
- A dirty mount in the watcher-retirement backlog never clears its hold (M6).
- darwin has no native watcher, so the accepted poll-only window of 1s or less is the normal mode there.
- `ai-docs/manuals/live-ui-workflow.md` sections 5 and 6 still need the 409/503/held documentation.
- The `SwapProbed` response reflects the status before arming (cosmetic).
