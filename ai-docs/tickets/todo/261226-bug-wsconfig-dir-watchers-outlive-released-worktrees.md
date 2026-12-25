---
title: "wsconfig 디렉터리 워처가 해제·제거된 풀 워크트리 이후에도 잔류하는 누수 수정"
---

# Fix wsconfig Directory Watchers Outliving Released and Removed Pooled Worktrees

## Background

During Home Mac Canary #86 attribution (2026-12-26, dogfood `#566`, Main decision `(8302)`), heap profiling ruled out a Go heap leak (flat ~1.0 GB live heap), but surfaced one real resource-lifecycle defect: `wsconfig` directory watchers outlive released pooled worktrees and stay resident indefinitely until evicted by unrelated config reads. Canary #86 observed 37 active watcher chains and 238 `kqueue` file descriptors, including 11 chains still attached to pooled worktrees (~7 goroutines and ~14+ FDs per worktree).

Code grounding confirms the exact mechanism:
- Repo-layer config `<worktreeRoot>/.ws-workflow/config.json` (`agents-plugin-tool/internal/wsconfig/repo.go:18,58-66,78`) is cached in process-global `snapshots` (`internal/wsconfig/ram_snapshot.go:25-31`) keyed by `filepath.Dir(path)`, so every pooled worktree creates its own directory entry. (By contrast, clone-layer project config lives under `<CacheRoot>/proj/<rootID>` via `wsstate/clone_dir.go:15-39` and is shared across worktrees.)
- `configDirectory.start` (`ram_snapshot.go:64-155`) falls back to watching the nearest existing parent when `.ws-workflow` is absent (`:95-99,111-119`), which is often `<worktreeRoot>` itself.
- `wsdirwatch.Start` -> `startWithNamespace` (`internal/wsdirwatch/watch.go:39,53-153`) arms one namespace watcher per ancestor from `/` down to the parent (`:62-74,94-107`) plus the leaf watcher (`:108`) and a joined-stop goroutine (`:139-152`), with no ancestor sharing across calls. On Darwin (`watch_darwin.go:49-105`), each watcher opens a dir FD + kqueue FD + goroutine (~2 FDs and 1 goroutine per level), and `syncFiles` (`watch_darwin.go:130-205`, up to `maxDarwinFileHandles = 128`) opens an `O_EVTONLY` FD per non-directory file in the watched directory.
- `wsconfig` has no per-root release or idle/dir-count eviction: its only teardown is global `CloseWatchers` (`ram_snapshot.go:260`, called only on daemon shutdown at `wsdashboard/config_changed.go:59-70`), and its only automatic eviction is the `snapshotLimit = 256` file-entry LRU (`ram_snapshot.go:22,177,225-249`), which only stops a directory watcher when no cached file references that directory.
- Neither `worktree.release` (`internal/mcp/worktree_release_notice.go:224-330`, `server_dispatch_git_worktree.go:424-480`) nor `worktree.remove` (`internal/mcp/worktree_remove.go:57-210`, `worktree_trash.go:454,468-521`, `server_dispatch_git_worktree.go:482-530`) notifies `wsconfig`. On Windows, an open watcher directory handle inside a worktree also risks failing `renameWorktreeAside` (`worktree_trash.go:480-481`) during `worktree.remove` and orphan cleanup (`:454`).

This violates `ai-docs/manuals/performance.md` Rule 1 (bound caches and evict idle data) and Rule 4 (release idle handles under a bounded policy).

## Open Decision Queue

Last ID: (8484)

- (8480) [open] [announced] Compatibility tier vs `v0.56.2`: T0 — internal runtime resource lifecycle fix with no MCP tool, wire, or persistent store change (`ai-docs/manuals/release-compatibility.md:62`).
- (8481) [open] [technical] Add a best-effort, idempotent `wsconfig.ForgetRoot(root)` API and invoke it (a) on `worktree.remove` / orphan retirement BEFORE `renameWorktreeAside` (`worktree_remove.go:200-203` / inside `moveIntoPoolTrash` at `worktree_trash.go:468-484` so both registered removals and orphan cleanup at `:454` drop open handles before rename on Windows) and (b) on `worktree.release` AFTER lease drop (`worktree_release_notice.go:317` or `server_dispatch_git_worktree.go:471-475`, never before release hygiene/boundary reads at `:278,:304`), over refactoring `wsdirwatch` into shared refcounted ancestor watchers in this ticket — directly fixes pooled-worktree watcher retention and prevents Windows rename handle-locking with contained blast radius, while leaving ancestor-watcher sharing as a separate follow-up.
- (8482) [open] [technical] Add a bounded watched-directory LRU cap in `wsconfig` alongside `ForgetRoot` (evicting the least-recently-used watched directory and its file entries when the directory count exceeds a modest bound) over adding background idle timers or a new per-root session refcount subsystem — directly bounds FD and goroutine residency for non-pooled or externally abandoned roots (`performance.md` Rules 1 & 4) without timer churn or refcount bugs (any subsequent read transparently re-arms).
- (8483) [open] [technical] Defer optional `session_db_gc` (`gcDelete`/`gcSideData`, `session_db_gc.go:123,151,180`, `session_gc.go:130`) forget hooks and `wsdirwatch` shared ancestor-watcher refcounting to follow-up work unless Canary #87+ shows non-pooled root growth, over bundling both into Phase 1 — keeps the fix focused, reviewable, and fast to verify.
- (8484) [open] [announced] Ticket placement: draft as standalone single-phase actionable `bug` ticket `ai-docs/tickets/todo/261226-bug-wsconfig-dir-watchers-outlive-released-worktrees.md` (normal priority) and promote to `ready/` upon Owner approval.

## Constraints

- **Implementation Conventions manuals (read before editing matching paths):**
  - `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/`: `ai-docs/manuals/performance.md` (Rule 1 bounded caches/idle eviction, Rule 4 bounded handle release), `ai-docs/manuals/testing.md` (unified waits via `wstestutil.Wait*`, `wstestutil.CanonicalTempDir(t)`, no new ratchet baselines), `ai-docs/manuals/shipped-surface-boundary.md`
- **Locking & callback safety:** `wsdirwatch` `stop()` joins watcher goroutines and MUST NEVER be called from inside a watcher callback (`wsdirwatch/watch.go:34-38`). Do not hold unrelated locks across `stop()`. Follow `ram_snapshot.go`'s existing lock discipline for eviction and `CloseWatchers`.
- **Path-prefix & OS parity:** Prefix matching in `ForgetRoot(root)` must honor path-separator boundaries (never matching `/pool/wt2` when forgetting `/pool/wt`), canonical/clean paths, and Windows case-folding (`configWatchNameEqual`). On Windows, `ForgetRoot` MUST execute BEFORE `renameWorktreeAside` (`worktree_trash.go:480`) so directory handles are closed before moving the worktree into pool trash.
- **Release ordering & idempotency:** On `worktree.release`, call `ForgetRoot` ONLY AFTER `releaseHygiene` (`:278`) and boundary/notice recording (`:304,:311`) complete and the lease drops (`:317`), because hygiene reads repo/project config. Treat `ForgetRoot` as a best-effort cache trim (not a lifetime ban): a concurrent or later config read transparently re-arms the watcher, and a rolled-back unregister (`worktree_trash.go:513`) remains completely safe.
- **Darwin test caveat:** Use `wstestutil.CanonicalTempDir(t)` (canonicalizing `/var` -> `/private/var`) for real watcher tests on Darwin because `wsconfig/ram_snapshot.go` intentionally refuses native watches beneath symlinked ancestors.
- **Test hygiene:** Follow `policy.worker-race-test-scope` (targeted `go test -race -run '^...'` on touched `wsconfig` / `mcp` worktree tests; never unfiltered mega-package `-race` on `internal/mcp` without lead sign-off).

## Phases

### Phase 1: Add wsconfig.ForgetRoot, Wire Worktree Release/Remove Hooks, and Bound Watched Directories

Eliminate watcher/FD/goroutine accumulation from released and removed pooled worktrees and bound `wsconfig` watched-directory residency.

**Scope:**
1. **`wsconfig` per-root eviction and watched-dir cap (`internal/wsconfig/`):**
   - Implement `ForgetRoot(root string)` on `snapshots` (`ram_snapshot.go`): under lock, match cached files and directory watchers beneath `root` using separator-safe, OS-appropriate comparison (and canonicalized path variants where applicable), remove matching file entries, clear merged snapshots, and stop + delete matching `configDirectory` watchers without stranding sibling files outside `root`.
   - Enforce a bounded watched-directory LRU cap in `ram_snapshot.go` (in addition to `snapshotLimit = 256` file entries) so non-pooled or abandoned roots cannot accumulate unbounded watcher chains and FDs.
   - Ensure subsequent reads after `ForgetRoot` or dir-cap eviction cleanly re-arm watchers and reload current config state.
2. **Worktree lifecycle integration (`internal/mcp/`):**
   - Call `wsconfig.ForgetRoot(dir)` inside `moveIntoPoolTrash` (`worktree_trash.go:468-484`) BEFORE `renameWorktreeAside(dir, aside)` (`:480`) — or via `worktree_remove.go:200-203` plus orphan retirement `:454` — so both registered `worktree.remove` and orphan cleanup release directory handles before renaming on Windows.
   - Call `wsconfig.ForgetRoot(path)` on `worktree.release` success after lease drop (`worktree_release_notice.go:317` or `server_dispatch_git_worktree.go:471-475` next to `childWorktreeLeases.forget`), strictly after `releaseHygiene` and boundary reads.
3. **Tests (`internal/wsconfig/`, `internal/mcp/`):**
   - Unit tests in `internal/wsconfig/ram_snapshot_test.go` using injected `startConfigWatch`:
     - Loading repo configs for roots `A` and `B`, calling `ForgetRoot(A)` stops `A`'s watcher exactly once while keeping `B` live, and a subsequent read on `A` transparently re-arms.
     - Path-boundary safety (`/x/wt` does not evict `/x/wt2`) and case-fold boundary test.
     - Sibling-file safety (forgetting one root does not stop a shared/parent dir still referenced by a file outside `root`).
     - Watched-dir LRU cap test: exceeding the dir cap evicts and stops the oldest watched dir cleanly.
   - Darwin-local real-FD/goroutine regression test (using `wstestutil.CanonicalTempDir(t)` and `wstestutil.Wait*`): watch and forget `N` temp worktree roots and verify watcher count/FDs return to baseline without leaking.
   - Targeted `internal/mcp` worktree release/remove lifecycle test asserting no `wsconfig` snapshot dirs remain under the released/removed worktree path after completion (and pre-rename ordering on remove).

**Verification:**
- `go test -race ./internal/wsconfig`
- Targeted `internal/mcp` worktree release/remove tests: `go test -race -run '^TestWorktree(Release|Remove|Trash|Forget)' ./internal/mcp` (and non-race worktree suite `go test -run '^TestWorktree' ./internal/mcp`).
