# Wave A-1: P0 Performance Hotfix — `projectedReferences`, `WhiteboardStores` Mutex, `WhiteboardNudges`, `hudTierCache`, Topic 304 & `bootstrap-prompt`

- **Branch:** `impl/develop/perf-wave-a1-whiteboard-ref-lock` (base `develop @ 799b4e2d3873210b04cd287ae30f655b31f26e90`)
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment`
- **Compatibility Tier:** T0 (transparent; preserve all wire/API/ETag/storage formats)

## Mandatory Manuals to Read Before Editing
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/release-compatibility.md`

## Hard File-Boundary Rules (Parallel Wave Safety)
- **DO NOT TOUCH** `wsdevassets/`, `wsdashboard/pages.go`, `wsdashboard/fragment_route.go`, `wsdashboard/dev_recovery.go`, `wswhiteboard/render_assets.go`, `mcp/dashboard_page.go:208` (live-source `dev-bypass` memo block), `mcp/dashboard_topic_scoped.go:191`, `wsauditstore/`, `wsinbox/`, `wsstate/`, `insights_*.go`, `mcp/server_fs.go`, `werk/` — sibling Wave A-2 and A-3 workers own those files.
- **NO `Co-Authored-By` trailer** in commits (non-Claude worker policy).
- **NEVER run `go test` locally on Windows (AhnLab V3).** Run targeted verification on `w5090`:
  `bash D:/sys_lock.sh remote w5090 parallel-run wave-a1 12 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
  Always inspect `-v` output (`0 FAIL / 0 SKIP` on target tests) and run `-race` on changed/new tests.

## Concrete P0 Targets (Proven by Live PID 46824 Clean pprof + 3-Harness xlarge + Axis 2 Audit)

### 1. CPU #1 (21.0%) & Alloc #1 (6.95 GB): `BoardDisplayProjection.ReferencesFor` / `projectedReferences` (`13c3e4260` regression)
- **Seams:**
  - `agents-plugin-tool/internal/wswhiteboard/projection_access.go:27-29`
  - `agents-plugin-tool/internal/wswhiteboard/projection_facts.go:41-129`
  - `agents-plugin-tool/internal/wsdashboard/conversation_board_navigation.go:110,135-152`
  - `agents-plugin-tool/internal/wsdashboard/entry_cache.go:54`
  - `agents-plugin-tool/internal/wsdashboard/board_resolvers.go:76-92`
  - `agents-plugin-tool/internal/wsdashboard/conversation_presentation.go:228,257,259`
  - `agents-plugin-tool/internal/mcp/dashboard_page.go:95-97,417`
- **Root cause:** `conversation_board_navigation.go:140,146` evaluates `e.referenceLookup` even for entries containing zero `<ws:wref`, and `ReferencesFor(source)` delegates to `projectedReferences` which clones the entire `p.references` map, grabs `b.mu.Lock()`, and rescans every topic/entry/item/close result — even on `entry_cache` hits (because `boardNavigationKey` runs before cache lookup!) and 3× redundantly in `dashboard_page.go:95-97,417`.
- **Fix:**
  - Short-circuit callers (`conversation_board_navigation.go` etc.) when text contains no `<ws:wref` (avoid calling `referenceLookup`/`ReferencesFor` altogether).
  - In `BoardDisplayProjection.ReferencesFor(source string)`, scan **only `source`** for `<ws:wref>` tokens; if zero `eN` tokens are missing from `p.references`, return `p.references` read-only with **zero map copy, zero board rescan, and zero lock**. Only allocate/resolve missing `eN` IDs when actually referenced.
  - Eliminate the 3× redundant scans in `mcp/dashboard_page.go:95-97,417` (do not touch `:208` `dev-bypass` owned by Wave A-3).
  - Add a focused unit/alloc regression test proving zero-copy O(len(source)) fast path when no missing `eN` references exist, while preserving exact resolution when `eN` references are present.

### 2. Mutex #1 (60.1%, 27.09s / 45.07s) + `json.Marshal` (5.66 GB) + `WhiteboardNudges` (17,525 stats + 6.61s Mutex)
- **Seams:**
  - `agents-plugin-tool/internal/mcp/whiteboard_registry.go:174-248` (`useDirectory`, `useDirectoryNotify`, `useLegacy`, `:244-246` `indexRelatedAgents`)
  - `agents-plugin-tool/internal/mcp/whiteboard_agent_lifecycle.go:111,156` (`whiteboardAgentQueue.run` / `applyWhiteboardAgent`, 16.61s Mutex)
  - `agents-plugin-tool/internal/mcp/whiteboard_nudges.go:142,507` (`discover()`, `processBoard()`, `TicketStatus`)
  - `agents-plugin-tool/internal/mcp/whiteboard_store.go` (`readWhiteboardMode` 1.36 GB, `boardRevision` 884 MB)
- **Fixes:**
  - **Stop `indexRelatedAgents` on every read:** Only update the related-agent index on initial board load or actual board mutations, not inside every read-only `useDirectory`/`useDirectoryNotify` call (`whiteboard_registry.go:244-246`), and minimize `WhiteboardStores` lock hold scope where safe.
  - **Eliminate full-board `json.Marshal` in `readWhiteboardMode` & `boardRevision`:** Compute mode/revision from lightweight in-memory board state/version counters instead of marshaling the entire board snapshot to JSON on every check (preserve exact behavior & T0 compatibility).
  - **Fix `WhiteboardNudges`:**
    1. Stop the 5-minute `discover()` sweep from resetting existing board deadlines to `time.Time{}`.
    2. Check cheap eligibility BEFORE acquiring heavy locks / calling `ensureFullLocked()`.
    3. Move `TicketStatus` `os.Stat` (`whiteboard_nudges.go:142`) OUT of `slot.mu`/`b.mu` (and cache/reuse ticket status cleanly where safe).
    4. Stop dead/expired boards from spinning on double-lock every 30 seconds.
  - Add targeted concurrency/regression tests covering `WhiteboardStores` reads, `WhiteboardNudges` deadline preservation & dead-board non-spin, and `readWhiteboardMode`/`boardRevision`.

### 3. Mutex #2 (10.8%, 4.89s): `hudTierCache.get` Holding Lock Across Config Resolution
- **Seam:** `agents-plugin-tool/internal/wsdashboard/pageview_hud_tier.go:190-193`
- **Fix:** Do NOT hold `hudTierCache` mutex while executing `wsconfig.Path`, `loadProjectConfig`, `LoadAgentTierConfig`, or `ResolveAgentTierForHarness`. Perform resolution outside the mutex (with singleflight / double-check + bounded TTL/invalidation) so concurrent page/stream renders never serialize on config loading. Add a concurrency/race test.

### 4. Pre-Render 304 ETag for Topic Routes & `bootstrap-prompt` `EvalSymlinks` Elimination
- **Seams:**
  - `agents-plugin-tool/internal/wsdashboard/topic_history_route.go:78`
  - `agents-plugin-tool/internal/wsdashboard/topic_hydration_route.go:68`
  - `agents-plugin-tool/internal/wsdashboard/topic_range_route.go:101`
  - `agents-plugin-tool/internal/wsdashboard/bootstrap_prompt.go:325`
- **Fixes:**
  - Validate `If-None-Match` against a cheap revision + query validator BEFORE rendering/marshaling the full topic JSON payload when possible (ensure the 304 ETag matches the exact ETag emitted on 200 and preserves all cache/vary semantics).
  - Remove unconditional per-request `filepath.EvalSymlinks` in `bootstrap_prompt.go:325` (cache/normalize per root or avoid redundant symlink walks on unchanged paths).
  - Add targeted HTTP 304 and `bootstrap-prompt` tests.

## Acceptance & Commit
- Stage and commit ONLY your scoped changes + plan file (`ai-docs/.plans/2026-12/08-1653-delegate.md` if tracked per delegate-implementer rules, or follow the playbook) on `impl/develop/perf-wave-a1-whiteboard-ref-lock` with `## AI Context` and NO `Co-Authored-By`.
- Run targeted `go test -v` and `-race` on `w5090` for `internal/wswhiteboard`, `internal/mcp` (whiteboard/dashboard/nudge tests), and `internal/wsdashboard` (hud tier, topic routes, bootstrap-prompt, conversation board navigation, entry cache).
- Return commit SHA(s), changed files, exact `w5090` test results, and any caveats.
