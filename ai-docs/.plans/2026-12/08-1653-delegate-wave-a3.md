# Wave A-3: P0 Performance Hotfix — `live-source` Content-Revision Asset Cache, Singleflight, Memo Keying & `wsdevassets` Confinement

- **Branch:** `impl/develop/perf-wave-a3-live-source-cache` (base `develop @ 799b4e2d3873210b04cd287ae30f655b31f26e90`)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy`
- **Compatibility Tier:** T0 (transparent; preserve `/api/dev/live-source/*`, `/dev/ems`, and live FE editing semantics)

## Mandatory Manuals to Read Before Editing
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/live-ui-workflow.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/release-compatibility.md`

## Hard File-Boundary Rules (Parallel Wave Safety)
- **DO NOT TOUCH** `wswhiteboard/projection_*.go`, `mcp/whiteboard_registry.go`, `mcp/whiteboard_nudges.go`, `mcp/whiteboard_store.go`, `mcp/dashboard_page.go:95-97,417` (only touch `:208` `dev-bypass` memo keying in `dashboard_page.go`), `wsdashboard/pageview_hud_tier.go`, `wsdashboard/topic_history_route.go`, `wsdashboard/topic_hydration_route.go`, `wsdashboard/topic_range_route.go`, `wsdashboard/bootstrap_prompt.go`, `wsauditstore/`, `wsinbox/`, `wsstate/read_cache.go`, `insights_*.go` — sibling Wave A-1 and A-2 workers own those files.
- **NO `Co-Authored-By` trailer** in commits (non-Claude worker policy).
- **NEVER run `go test` locally on Windows (AhnLab V3).** Run targeted verification on `w5090`:
  `bash D:/sys_lock.sh remote w5090 parallel-run wave-a3 12 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
  Always inspect `-v` output (`0 FAIL / 0 SKIP` on target tests) and run `-race` on changed/new tests.

## Concrete P0 Targets (Proven by PID 24900 5–10s TTFB / 194.6% CPU / 76.8k OtherOps/s + 3-Harness xlarge)

### 1. Shared Content-Revision Asset Cache + Singleflight (`pages.go:618`, `wswhiteboard/render_assets.go:144`, `dev_recovery.go:23`)
- **Root cause:** When `live-source` is mounted (`snap.Root != nil`), `loadDashboardAssetsFor(snap)` and `wswhiteboard.loadAssetsFor(snap)` perform ZERO caching and ZERO singleflight deduplication (`dev_recovery.go:23`). Every HTTP/WS/SSE/fragment/rail/topic/subresource request rebuilds ~300 files from disk, parses 11-language templates, and SHA-256 hashes megabytes of JSON.
- **Fix:**
  - Cache compiled `*dashboardAssets` and `*wswhiteboard.pageAssets` in memory with singleflight deduplication shared across ALL loaders and requests, keyed by `(snap.Gen, contentRevision)`.
  - **CRITICAL edit-detection requirement:** Do NOT cache permanently on `snap.Gen` alone without noticing in-place file edits inside a mounted live-source worktree! Implement low-overhead change detection (e.g., `fsnotify` watcher on the mounted live asset directories — check if `fsnotify` is already in `go.mod`, or debounced/background dir-mtime check / explicit invalidation) that bumps `contentRevision` when a file under the live-source asset dirs actually changes, while keeping warm HTTP/WS/SSE/fragment/subresource reads **100% RAM hits with 0 disk syscalls**!
  - Preserve **last-good compiled output** with visible error reporting if a live edit introduces a transient syntax/template error (keeping `/dev/ems` recovery rock-solid).
  - Deduplicate `buildDashboardAssets` (`pages.go:697,701`) so `wswhiteboard` assets are loaded ONCE per build instead of twice (`PageAssetsFor` + `PageScriptFragmentsFor`), and remove duplicate `get()` reads of tier CSS/JS (`pages.go:815-816` vs `856-857`) and `hold-confirm.js` (`830` vs `857`).

### 2. Eliminate Per-Request Multi-Rebuild Fan-Out (`fragment_route.go`, `page_routes.go`, `page_regions.go`, `sse.go`)
- Currently `GET /s/<id>/fragment` calls `loadDashboardAssetsFor(snap)` **4 times** (`framedPageFor`, `frameKindFor`, `renderSessionPageDataFor`, `sessionFragmentFor`), `?frame=1` calls it **3 times**, shell calls it **2 times**, and `sse.go:649` calls it on every stream connect.
- Thread the already-resolved `*dashboardAssets` through the request path so each request resolves assets once (hitting the shared RAM cache from #1).

### 3. Re-Enable Board & Topic Memos Under `live-source` (`mcp/dashboard_page.go:208`, `mcp/dashboard_topic_scoped.go:191`)
- Instead of disabling `boardMemo`, `TopicReuse`, and `src.history` whenever `snap.Root != nil` (`dev-bypass`), include the active compiled asset revision/ID in the memo key so live-source enjoys full memo hits and invalidates automatically when live assets change!

### 4. Eliminate Double `filepath.EvalSymlinks` in `wsdevassets.(*Root).ReadFile` & Wire `file_io_*` Telemetry (`wsdevassets/devassets.go:160-202`)
- Currently `ReadFile` calls `r.resolve(rel)` (`filepath.EvalSymlinks`) TWICE per file plus `os.Open` + `f.Stat` + `os.Stat` (~50 Windows AV-scanned syscalls/file!) and bypasses `wsstate` `file_io_*` counters.
- Replace with Go 1.24+'s `os.OpenRoot` (or single confinement check against cached canonical root, preserving ALL symlink-escape and path-traversal confinement tests!) and record `wsdevassets` disk operations through `wsstate` `file_io_*` telemetry so dev-asset I/O is never blind again.
- Add regression tests asserting:
  1. Repeated `loadDashboardAssetsFor` / fragment / topic renders at an unchanged live-source revision perform **0** `wsdevassets` disk reads.
  2. Modifying a live asset file invalidates the cache and serves the updated content cleanly.
  3. Transient broken template/asset keeps last-good output and preserves `/dev/ems` recovery.

## Acceptance & Commit
- Stage and commit ONLY your scoped changes on `impl/develop/perf-wave-a3-live-source-cache` with `## AI Context` and NO `Co-Authored-By`.
- Run targeted `go test -v` and `-race` on `w5090` for `internal/wsdevassets`, `internal/wswhiteboard`, `internal/wsdashboard` (asset/fragment/live-source/EMS/SSE tests), and `internal/mcp` (dashboard page/topic memo tests).
- Return commit SHA(s), changed files, exact `w5090` test results, and any caveats.
