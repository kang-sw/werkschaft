---
title: "wsconfig 디렉터리 워처가 해제·제거된 풀 워크트리 이후에도 잔류하는 누수 수정"
related:
  261216-bug-wsconfig-ram-snapshot-alias-invalidation: predecessor that made ram_snapshot.go entries alias-aware (8.3/symlink variants, sibling-held watches); ForgetRoot must evict alias entries consistently
  261210-epic-test-nondeterminism-elimination: planned Phase 2 owned ConfigStore refactor touches the same ram_snapshot.go snapshots/watchers state
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c7631bcfdf1a56d9
sage-review-completeness-reviewed: c7631bcfdf1a56d9
promoted: 2026-12-26
completed: 2026-12-26
---

# Fix wsconfig Directory Watchers Outliving Released and Removed Pooled Worktrees

## Background

During Home Mac Canary #86 attribution (2026-12-26, dogfood `#566`, Main decision `(8302)`), heap profiling ruled out a Go heap leak (flat ~1.0 GB live heap), but surfaced one real resource-lifecycle defect: `wsconfig` directory watchers outlive released pooled worktrees and stay resident indefinitely until evicted by unrelated config reads. Canary #86 observed 37 active watcher chains and 238 `kqueue` file descriptors, including 11 chains still attached to pooled worktrees (~7 goroutines and ~14+ FDs per worktree).

Code grounding confirms the exact mechanism:
- Repo-layer config `<worktreeRoot>/.ws-workflow/config.json` (`agents-plugin-tool/internal/wsconfig/repo.go:18,58-66,78`) is cached in process-global `snapshots` (`internal/wsconfig/ram_snapshot.go:25-31`) keyed by `filepath.Dir(path)`, so every pooled worktree creates its own directory entry. (By contrast, clone-layer project config lives under `<CacheRoot>/proj/<rootID>` via `wsstate/clone_dir.go:15-39` and is shared across worktrees.)
- `configDirectory.start` (`ram_snapshot.go:64-155`) falls back to watching the nearest existing parent when `.ws-workflow` is absent (`:75-99,111-119`), which is often `<worktreeRoot>` itself.
- `wsdirwatch.Start` -> `startWithNamespace` (`internal/wsdirwatch/watch.go:41,55-155`) arms one namespace watcher per ancestor from `/` down to the parent (`:64-76,96-109`) plus the leaf watcher (`:110-114`) and a joined-stop goroutine (`:141-154`), with no ancestor sharing across calls. On Darwin (`watch_darwin.go:49-105`), each watcher opens a dir FD + kqueue FD + goroutine (~2 FDs and 1 goroutine per level), and `syncFiles` (`watch_darwin.go:126-207`, up to `maxDarwinFileHandles = 128`) opens an `O_EVTONLY` FD per non-directory file in the watched directory.
- `wsconfig` has no per-root release or idle/dir-count eviction: its only teardown is global `CloseWatchers` (`ram_snapshot.go:260`, called only on daemon shutdown at `wsdashboard/config_changed.go:59-70`), and its only automatic eviction is the `snapshotLimit = 256` file-entry LRU (`ram_snapshot.go:22,177,225-249`), which only stops a directory watcher when no cached file references that directory.
- Neither `worktree.release` (`internal/mcp/worktree_release_notice.go:224-330`, `server_dispatch_git_worktree.go:424-480`) nor `worktree.remove` (`internal/mcp/worktree_remove.go:57-210`, `worktree_trash.go:454,468-521`, `server_dispatch_git_worktree.go:482-530`) notifies `wsconfig`. On Windows, an open watcher directory handle inside a worktree also risks failing `renameWorktreeAside` (`worktree_trash.go:480-481`) during `worktree.remove` and orphan cleanup (`:454`).

This violates `ai-docs/manuals/performance.md` Rule 1 (bound caches and evict idle data) and Rule 4 (release idle handles under a bounded policy).

## Decisions

- (8480) confirmed (announced, WB 7654=ok): Compatibility tier vs `v0.56.2`: T0 — internal runtime resource lifecycle fix with no MCP tool, wire, or persistent store change (`ai-docs/manuals/release-compatibility.md:62`).
- (8481) confirmed (technical, WB 7655=ok): Add a best-effort, idempotent `wsconfig.ForgetRoot(root)` API and invoke it (a) on `worktree.remove` / orphan retirement BEFORE `renameWorktreeAside` (`worktree_remove.go:200-203` / inside `moveIntoPoolTrash` at `worktree_trash.go:468-484` so both registered removals and orphan cleanup at `:454` drop open handles before rename on Windows) and (b) on `worktree.release` AFTER lease drop (`worktree_release_notice.go:317` or `server_dispatch_git_worktree.go:471-475`, never before release hygiene/boundary reads at `:278,:304`). Rejected: refactoring `wsdirwatch` into shared refcounted ancestor watchers in this ticket (deferred as a separate follow-up).
- (8482) confirmed (technical, WB 7656=ok): Add a bounded watched-directory LRU cap in `wsconfig` alongside `ForgetRoot` (evicting the least-recently-used watched directory and its file entries when the directory count exceeds a modest bound). Rejected: adding background idle timers or a new per-root session refcount subsystem (avoids timer churn and refcount bugs; subsequent reads transparently re-arm).
- (8483) confirmed (technical, WB 7657=ok): Defer optional `session_db_gc` (`gcDelete`/`gcSideData`, `session_db_gc.go:123,151,180`, `session_gc.go:130`) forget hooks and `wsdirwatch` shared ancestor-watcher refcounting to follow-up work unless Canary #87+ shows non-pooled root growth. Rejected: bundling both into Phase 1.
- (8484) confirmed (announced, WB 7658=ok; promotion approved WB 7659=a): Ticket placement as standalone single-phase actionable `bug` ticket `261226-bug-wsconfig-dir-watchers-outlive-released-worktrees` (normal priority), promoted to `ready/`.
- (8500) auto-confirmed (technical, Sage design autonomous): Read the `stop()` lock rule as "never hold a lock that a watcher callback or `wsconfig` itself could take", not "no outer locks at all". The required remove call site inside `moveIntoPoolTrash` always runs under `lockWorktreePool` (`worktree_trash.go:435`) or the per-worktree flock. Watcher callbacks (`ram_snapshot.go:111-120`) only touch atomics on `configDirectory`. `wsconfig` never takes `mcp` locks, and existing eviction (`:243-246`) and `CloseWatchers` (`:263-266`) already call `stop()` under the snapshots lock. Rejected: moving `ForgetRoot` outside the pool/flock locks, which would break the before-rename ordering in (8481).
- (8501) auto-confirmed (technical, Sage design autonomous): The watched-directory cap from (8482) uses directory recency = max `fileSnapshot.used` across that directory's cached files. Its bound sits clearly above the hot working set: global config, clone `proj/<rootID>` directories, and currently leased worktrees. The bound is a package constant that tests can override. Rejected: a small fixed bound below the working set. Each re-arm joins a `stop()` and reopens the full ancestor chain under the global snapshots lock, so hot reads would thrash.
- (8502) auto-confirmed (technical, Sage design autonomous): Regression tests assert deterministic state: `len(snapshots.dirs)`, start/stop counts from the stubbed `startConfigWatch`, and, for the real-watch test, watcher goroutine joins awaited with `wstestutil.Wait*`. Any absolute kqueue-FD check is optional and has a tolerance. Rejected: asserting process-wide FD or goroutine baselines, which are noisy under parallel tests.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`; Rule 1 bounded caches/idle eviction, Rule 4 bounded handle release)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`; unified waits via `wstestutil.Wait*`, `wstestutil.CanonicalTempDir(t)`, no new ratchet baselines)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- **Locking & callback safety:** `wsdirwatch` `stop()` joins watcher goroutines and MUST NEVER be called from inside a watcher callback (`wsdirwatch/watch.go:36-40`). Never hold a lock across `stop()` that a watcher callback or `wsconfig` could take (scope per (8500)). Follow `ram_snapshot.go`'s existing lock discipline for eviction and `CloseWatchers`.
- **Alias-aware entries:** `ram_snapshot.go` keeps alias-aware file/directory state (8.3 and symlink variants, sibling-held watches used by leased hints) from `261216-bug-wsconfig-ram-snapshot-alias-invalidation`, and probes alias identities outside the snapshot lock (`dcf3699b7a`); `ForgetRoot` and the dir-cap eviction must keep those invariants.
- **Path-prefix & OS parity:** Prefix matching in `ForgetRoot(root)` must honor path-separator boundaries (never matching `/pool/wt2` when forgetting `/pool/wt`), canonical/clean paths, and Windows case-folding (`configWatchNameEqual`). On Windows, `ForgetRoot` MUST execute BEFORE `renameWorktreeAside` (`worktree_trash.go:480`) so directory handles are closed before moving the worktree into pool trash.
- **Release ordering & idempotency:** On `worktree.release`, call `ForgetRoot` ONLY AFTER `releaseHygiene` (`:278`) and boundary/notice recording (`:304,:311`) complete and the lease drops (`:317`), because hygiene reads repo/project config. Treat `ForgetRoot` as a best-effort cache trim (not a lifetime ban): a concurrent or later config read transparently re-arms the watcher, and a rolled-back unregister (`worktree_trash.go:513`) remains completely safe. If the release hook is placed inside `releaseWorktreeAs` (option `:317` in (8481)), put it on the success path after `unlock()` (`worktree_release_notice.go:328`); that also covers the test-only wrapper `worktree_release.go:161`. The non-test callers of `releaseWorktreeAs`, `removeWorktreeFenced` and `moveIntoPoolTrash` are the cited dispatch sites, and both run inside the daemon process that owns the `wsconfig` cache (`cmd/ws-mcp/proxy.go:244-254`).
- **Locking scope for `stop()`:** see (8500). The remove-path `ForgetRoot` runs under pool/flock locks by design. `wsconfig` must not take any `mcp` lock, and watcher callbacks must not take the snapshots lock.
- **Darwin test caveat:** Use `wstestutil.CanonicalTempDir(t)` (canonicalizing `/var` -> `/private/var`) for real watcher tests on Darwin because `wsconfig/ram_snapshot.go` intentionally refuses native watches beneath symlinked ancestors.
- **Test hygiene:** Follow `policy.worker-race-test-scope` (targeted `go test -race -run '^...'` on touched `wsconfig` / `mcp` worktree tests; never unfiltered mega-package `-race` on `internal/mcp` without lead sign-off).

## Prior Decisions

- bf3db71f19 (2026-12-26, commit): "Home Discuss-authored todo/ bug tickets (pure ai-docs, tickets.verify 0 findings)" — bearing: supports
- dcf3699b7a (2026-12-16, commit): "The shared snapshot lock must allow unrelated warm reads while alias identity and canonical-n" — bearing: constrains
- dcf3699b7a (2026-12-16, commit): "Copy bounded directory and same-basename file state, including sibling-held watches used by leased hints." — bearing: constrains
- 261216-bug-wsconfig-ram-snapshot-alias-invalidation (2026-12-16, commit 12a081fdc3): "A leased canonical name can be stale on either side of the rename." — bearing: constrains
- f0efdb1c42 (2026-12-14, commit): "Moved t.Cleanup(wsconfig.CloseWatchers) into pooledTestRunnerWith's configure hook (after all t.TempDir() calls and newFakeHolders(t), before t.Cleanup(runner.Close))" — bearing: constrains
- 72f331f830 (2026-12-09, commit): "Complete delegated Leaves 2 and 3 using short repo/pool registration followed by continuous per-worktree flock/fence/native-lock reservation." — bearing: constrains
- 7ae5c65976 (2026-12-08, commit): "Mirror startWithNamespace's exact Windows setup stat count: one admission stat per ancestor plus the leaf." — bearing: constrains
- e73ed082b1 (2026-09-17, commit): "RepoPath is a pure filepath.Join on the caller's already-canonical worktree root (no git invocation in wsconfig)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsconfig/ram_snapshot.go, internal/wsconfig/ram_snapshot_test.go, internal/mcp/worktree_trash.go, internal/mcp/worktree_release_notice.go or server_dispatch_git_worktree.go, internal/mcp worktree tests |
| scope.surface | cross-module | wsconfig cache API consumed by internal/mcp worktree release/remove paths |
| scope.new_public_symbol | yes | wsconfig.ForgetRoot (absent today: no ForgetRoot/evict-root/dir-cap in wsconfig non-test code) |
| scope.new_type_contract | no | no new types or persisted contracts; T0 per (8480) |
| scope.test_surface | existing | internal/wsconfig/ram_snapshot_test.go (TestRAMSnapshotBoundedWatchersAndClose :353-376 stub startConfigWatch), internal/mcp worktree_release_*_test.go, worktree_remove_*_test.go, worktree_trash_test.go |
| complexity.reuse_points | confirmed | startConfigWatch var ram_snapshot.go:62, evictConfigSnapshotLocked :225-249, configWatchNameEqual :594, wstestutil.CanonicalTempDir wstestutil.go:16, wstestutil.Wait wait.go:178 |
| complexity.side_effect_risk | moderate | process-global snapshots cache; wsdirwatch stop() joins goroutines and must not run inside callbacks or under a lock a callback or wsconfig could take per (8500); remove path ordering before renameWorktreeAside on Windows |
| risk.correctness | moderate | separator-safe and case-folded prefix matching, alias-aware entries, sibling-file safety, and transparent re-arm after eviction |
| risk.fit | moderate | same ram_snapshot.go state targeted by planned ConfigStore refactor in 261210-epic-test-nondeterminism-elimination Phase 2 |
| risk.test | moderate | real kqueue FD/goroutine regression on Darwin needs CanonicalTempDir and Wait helpers; Windows handle-before-rename ordering is not exercised on Darwin |
| risk.security_or_contract | low | T0 internal runtime lifecycle fix with no MCP tool, wire, or store change per (8480) and release-compatibility.md:62 |

## Phases

### Phase 1: Add wsconfig.ForgetRoot, Wire Worktree Release/Remove Hooks, and Bound Watched Directories

Eliminate watcher/FD/goroutine accumulation from released and removed pooled worktrees and bound `wsconfig` watched-directory residency.

**Scope:**
1. **`wsconfig` per-root eviction and watched-dir cap (`internal/wsconfig/`):**
   - Implement `ForgetRoot(root string)` on `snapshots` (`ram_snapshot.go`): under lock, match cached files and directory watchers beneath `root` using separator-safe, OS-appropriate comparison (and canonicalized path variants where applicable), remove matching file entries, clear merged snapshots, and stop + delete matching `configDirectory` watchers without stranding sibling files outside `root`.
   - Enforce a bounded watched-directory LRU cap in `ram_snapshot.go` per (8501). `snapshotLimit = 256` already bounds `dirs` indirectly, because every `dirs` entry is created with a `files` entry (`:180-185`) and is dropped once no file in it remains (`:237-248`). The new cap lowers that ceiling on watcher chains, FDs and goroutines so non-pooled or abandoned roots cannot hold up to 256 full ancestor chains.
   - Ensure subsequent reads after `ForgetRoot` or dir-cap eviction cleanly re-arm watchers and reload current config state.
2. **Worktree lifecycle integration (`internal/mcp/`):**
   - Call `wsconfig.ForgetRoot(dir)` inside `moveIntoPoolTrash` (`worktree_trash.go:468-484`) BEFORE `renameWorktreeAside(dir, aside)` (`:480`) — or via `worktree_remove.go:200-203` plus orphan retirement `:454` — so both registered `worktree.remove` and orphan cleanup release directory handles before renaming on Windows.
   - Call `wsconfig.ForgetRoot(path)` on `worktree.release` success after lease drop (inside `releaseWorktreeAs` on the success path after `unlock()` at `worktree_release_notice.go:328`, or `server_dispatch_git_worktree.go:471-475` next to `childWorktreeLeases.forget`), strictly after `releaseHygiene` and boundary reads.
3. **Tests (`internal/wsconfig/`, `internal/mcp/`):**
   - Unit tests in `internal/wsconfig/ram_snapshot_test.go` using injected `startConfigWatch`:
     - Loading repo configs for roots `A` and `B`, calling `ForgetRoot(A)` stops `A`'s watcher exactly once while keeping `B` live, and a subsequent read on `A` transparently re-arms.
     - Path-boundary safety (`/x/wt` does not evict `/x/wt2`) and case-fold boundary test.
     - Sibling-file safety (forgetting one root does not stop a shared/parent dir still referenced by a file outside `root`).
     - Watched-dir LRU cap test (with the cap constant overridden): exceeding the dir cap evicts and stops the least-recently-used watched dir cleanly.
   - Darwin-local real-watch regression test (using `wstestutil.CanonicalTempDir(t)` and `wstestutil.Wait*`): watch and forget `N` temp worktree roots, then assert per (8502) that `len(snapshots.dirs)` returns to its pre-test value and every started watcher was stopped and joined. An absolute FD check, if any, is optional and has a tolerance.
   - Targeted `internal/mcp` worktree release/remove lifecycle test asserting no `wsconfig` snapshot dirs remain under the released/removed worktree path after completion (and pre-rename ordering on remove).

**Verification:**
- Done when: after `ForgetRoot`, `worktree.release` or `worktree.remove` (registered and orphan), no `wsconfig` file or directory entry remains under the released or removed root, absent concurrent reads that legitimately re-arm (best-effort per Constraints). On the remove path, `ForgetRoot` runs before `renameWorktreeAside`. Every watcher started for that root is stopped exactly once. Sibling roots and shared parents stay live. A later read on the same root re-arms and loads current config. The dir cap holds `len(snapshots.dirs)` at or below its bound.
- `go test -race ./internal/wsconfig`
- Targeted `internal/mcp` worktree release/remove/trash tests: `go test -race -run '^(TestWorktree(Release|Remove)|TestRemoveWorktree|TestRemoveOrphan|TestPoolTrash)' ./internal/mcp` plus the new lifecycle test names added in this phase (existing trash tests are `TestRemoveWorktreeRetiresIntoTrashAndDeletesInBackground`, `TestRemoveOrphanPoolDirectory`, `TestRemoveOrphanWaitsForPoolLock`, `TestPoolTrashSweep` in `worktree_trash_test.go`; no test matches `^TestWorktree(Trash|Forget)` today), and non-race worktree suite `go test -run '^(TestWorktree|TestRemoveWorktree|TestRemoveOrphan|TestPoolTrash)' ./internal/mcp`.

### Result (a35b6d47d0) - 2026-12-26

- **What landed:**
  - `wsconfig.ForgetRoot(root)` (`internal/wsconfig/ram_snapshot.go`) is a best-effort, idempotent cache trim. It computes the raw spelling (`notifyRawPath`) and the canonical spelling (`resolveCanonicalNotifyKey`) outside the snapshots lock. Under the lock, it drops every file entry and directory watcher at or beneath either spelling. It matches through `configPathProbe.withinRoot`, an ancestor walk using `watchNameEqual`, so the match respects separators and folds case per OS. It then clears merged views. `stop()` runs under the snapshots lock, as in `CloseWatchers` and eviction (8500).
  - Watched-directory LRU cap: `var watchedDirLimit = 64` (8501). A directory's recency is the newest `fileSnapshot.used` among its files. When a new directory is admitted, the least recently used directory is evicted along with its files, and a later read re-arms it.
  - Commit 66eaac2ed5 added `ForgetRoot` and the cap.
  - Commit a35b6d47d0 wired the hooks into `internal/mcp`:
    - `moveIntoPoolTrash` calls `ForgetRoot(dir)` immediately before `renameWorktreeAside`. This covers both registered removal and orphan retirement, and runs under the pool/flock locks by design.
    - `releaseWorktreeAs` calls `ForgetRoot(target)` on the success path only, after the final `unlock()`.
- **Tests:**
  - New `ram_snapshot_forget_test.go`:
    - forget/re-arm/idempotency
    - path boundary
    - `withinRoot` case-fold table
    - shared parent kept
    - symlink spelling
    - LRU cap
    - real-watcher starts==stops and dirs back to baseline
  - New `internal/mcp/worktree_config_forget_test.go`:
    - `TestWorktreeReleaseForgetsConfigWatchers`
    - `TestWorktreeRemoveForgetsConfigWatchersBeforeRename`
    - `TestRemoveOrphanPoolDirectoryForgetsConfigWatchersBeforeRename`
- **Verification:**
  - `go build ./...`: ok
  - `go vet ./internal/wsconfig ./internal/mcp`: clean, 0 warnings
  - `go test -race -count=1 ./internal/wsconfig`: ok
  - `go test -race -count=1 -run '^(TestWorktree(Release|Remove)|TestRemoveWorktree|TestRemoveOrphan|TestPoolTrash)' ./internal/mcp`: ok
  - `go test -count=1 -run '^(TestWorktree|TestRemoveWorktree|TestRemoveOrphan|TestPoolTrash)' ./internal/mcp`: ok
- **Review:** full, with four `:large` lenses (correctness, fit, test, performance) over 97f6249544..a35b6d47d0. All four are clean, with no Critical or Important findings.
- **Deferred Minors (not fixed):**
  - The forget is one-directional for alias spellings. Entries cached under a third alias spelling hold no native watch and stay bounded by the LRU.
  - Windows 8.3 short-name keys stay uncovered.
  - No counter records dir-cap evictions.
  - `evictConfigSnapshotLocked` does not reuse `stopConfigDirectoryLocked`.
  - The test helper `watchCounter.totals` is unused.
  - The mcp test helper `beneath` duplicates `pathUnder`.
  - The LRU test does not assert re-arm.
  - The release test does not assert that wsconfig entries are gone.
- **Decisions:** Compatibility tier T0 (8480). No native Windows run was made; the ordering before `renameWorktreeAside` is covered on Darwin through the `renameWorktreeAside` seam.
