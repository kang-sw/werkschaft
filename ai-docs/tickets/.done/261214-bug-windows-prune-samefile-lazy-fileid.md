---
title: Windows remote-prune os.SameFile 지연 loadFileId 경로 재오픈 버그 수정
related:
  261214-bug-ci-test-harness-races-and-shard-diagnostics: coordination (its native Windows verification runs TestPruneCacheIdentityRecheck unmodified and passes only after this fix lands; scopes are disjoint)
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dc92871d89c49a9d
sage-review-completeness-reviewed: dc92871d89c49a9d
completed: 2026-12-14
---

# Fix Windows Remote-Prune Identity Recheck Bug Caused by Lazy `os.SameFile` Path Resolution

## Background

During native Windows ThinkPad verification of `v0.55.8` pre-cut CI tests (following `v0.55.7` Pre-Final-Gate CI Run `#49178675884`), `TestPruneCacheIdentityRecheck/replacement` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_cache_test.go#L311-L349`) failed deterministically at line 344 (`replacement cache .../build/cache/data exists=false want=true`).

Root cause confirmed in Go's Windows `os` stdlib (`go 1.23.0` per `agents-plugin-tool/go.mod#L3`, `os/stat_windows.go#L36-L49,L131-L142`, `os/types_windows.go#L83-L92,L287-L363`):

1. `os.Lstat(path)` on Windows takes the `GetFileAttributesEx` fast path for regular files and non-reparse directories, leaving `vol`, `idxhi`, and `idxlo` at `0` and saving only the path string in `fs.path`.
2. When `os.SameFile(e.info, info)` runs later, `loadFileId()` lazily opens `fs.path` **at comparison time** (`CreateFile(..., OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT, 0)` with `dwShareMode = 0`) to fetch `ByHandleFileInformation`.
3. In `remotePruneWorkspaces` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go`), `remotePruneCacheEntries` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_cache.go#L32,L52`) and `remotePruneCandidates` (`lock_remote_prune.go#L119,L123`) save `os.Lstat` `FileInfo` values before `o.BeforeAdmission()` (`lock_remote_prune.go#L325-L327`) and admission locking. If the directory is renamed away and a new replacement directory is created at the same path before recheck, both `os.SameFile(c.info, info)` (`lock_remote_prune.go#L353`) and `os.SameFile(e.info, info)` (`lock_remote_prune.go#L500`) lazily open the **replacement** directory for both arguments, observe identical `(VolumeSerialNumber, FileIndexHigh, FileIndexLow)`, return `true`, and quarantine + delete the live replacement directory.
4. The same path-backed `os.Lstat`-then-later-`os.SameFile` pattern also occurs in remote go-cache pruning (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_gocache.go#L43,L148,L168,L183` and `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune_paths.go#L255,L271`, where `cacheRootInfo` and cached `verifiedParents` entries from `os.Lstat` are rechecked later with `os.SameFile`).

## Decisions

- **2026-12-14 10:23 KST owner v0.55.8 pre-cut approval — Fix this deterministic Windows data-loss & CI failure ahead of `v0.55.8`:** Fix all four remote-prune identity-recheck sites in `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*.go` so renamed-away-and-replaced directories or files are never misidentified as the pre-admission original on Windows and `TestPruneCacheIdentityRecheck/replacement` passes natively on Windows.
  - *Rejected:* Deferring this fix past `v0.55.8` (leaves a deterministic Windows CI failure in `cmd/ws-mcp` and a real Windows data-loss hazard that prunes live replacement cache/workspace directories).
  - *Rejected:* Weakening or skipping `TestPruneCacheIdentityRecheck/replacement` on Windows (masks a real production TOCTOU bug).
- **(3829) Eager identity via an explicit platform helper, not `os.SameFile(info, info)` priming:** Add an unexported comparable identity value captured at scan time and stored alongside the existing `os.FileInfo` fields (`ModTime`/`Mode` reads stay on `FileInfo`). On Windows, capture it with `CreateFile(path, FILE_READ_ATTRIBUTES, FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE, nil, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT, 0)` + `GetFileInformationByHandle` -> `(VolumeSerialNumber, FileIndexHigh, FileIndexLow)`. On non-Windows, take `(Dev, Ino)` from the `Lstat` result's `*syscall.Stat_t`, widened to `uint64` because the field types differ by GOOS (Darwin `Dev` is `int32`). If the `*syscall.Stat_t` assertion fails, count it as a capture failure, never as a zero identity. The Windows helper returns the raw errno wrapped in `*os.PathError`, so `ERROR_FILE_NOT_FOUND` and `ERROR_PATH_NOT_FOUND` still satisfy `os.IsNotExist`. On Windows, capture the identity at each scan site **before** the `os.Lstat` whose metadata (type, reparse, `ModTime`) is stored. A replacement that lands between the two calls then leaves a stored identity that no longer matches, and the recheck fails closed. On non-Windows, identity and metadata come from the same `Lstat`, so there is no ordering to choose. Each recheck compares the stored identity with a fresh capture of the same path and does not call `os.SameFile`. If capture fails at scan time, handle it exactly like an `os.Lstat` failure at that site. The existing per-site handling governs: the cache-entry walk, the gocache root, and the `remotePruneGoCacheDirConfined` callers skip a vanished entry, while `remotePruneCandidates`' `add()` aborts the candidate scan on any `Lstat` error (`lock_remote_prune.go#L119-L122`). Both outcomes are fail-closed, consistent with 0c7caa2365. If capture fails at recheck, treat it as a mismatch, which is fail-closed. Reason: priming relies on undocumented stdlib side effects (`fileStat.loadFileId` caching ids and clearing `fs.path`). Those are owned by the build toolchain, which is free to change them: `go.mod` sets a `go 1.23.0` floor and the host toolchain is 1.26.2. Priming also leaves no platform-neutral contract that a macOS unit test can exercise across rename+recreate. I/O cost rises by a bounded amount. Eager capture opens one handle per scanned candidate, cache entry, and gocache parent, where the lazy path opened handles only for entries that reached a recheck. The sweep runs at most hourly (`.ws-prune-last` gate), and the extra cost is dwarfed by the `remotePruneSize` walks, so it is acceptable under `performance.md`. This is not the dashboard idle hot path that 261116 constrains. Uncertainty: the stdlib behavior was read from the Go 1.26.2 source only.
  - *Rejected:* Eager `os.SameFile(info, info)` priming at scan time (depends on stdlib internals, as above).
- **Compatibility Tier (T0 — patch-allowed):** Internal file-identity capture inside `cmd/ws-mcp` remote pruning only. Zero MCP tool, `/mcp` hello, on-disk store, tracker, or manifest changes.

## Constraints

- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Go 1.23.0 compatibility:** Do not introduce Go 1.24+ stdlib APIs (e.g. `t.Context()`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- **Test hygiene:** Do not add banned bare `time.Sleep` testwait debt (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Bounded scope:** Touch only `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*` files (and new platform-specific `lock_remote_prune_*_windows.go` / `lock_remote_prune_*_other.go` helper files if used). Do not widen into other `os.SameFile` sites across `wsdashboard`, `wsagent`, `wsattach`, `wscomputeruse`, `wscred`, `mcp`, `dashboard_startup.go`, or `holder_lock.go` (those belong in a separate post-`v0.55.8` hardening follow-up) and do not touch `lock.go`, `lock_remote_wave2d_*`, `mailbox_heavy_test.go`, `internal/wslock/*`, or `internal/wscred/*` (owned by sibling tickets).

## Prior Decisions

- 261116-bug-ws-dashboard-daemon-idle-file-touches (2026-11-16, commit fcf912cd6b): "Windows cache identity uses existing stat metadata including Win32 creation time instead of SameFile handle opens; creation time is a hint, not a unique file ID. Non-Windows keeps SameFile." — bearing: constrains
- 261115-refactor-ws-dashboard-wake-reads (2026-11-15, commit 882368a83e): "os.SameFile on Windows stat results falls back to false (full sweep) when the file id cannot load." — bearing: supports
- 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (2026-12-09, commit 6eb961a942): "fde610c96 prune settle+recheck; legacy Wave 2a prune window recorded as residual" — bearing: supports
- 261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard (2026-12-13, commit 1ea59aab58): "Precompute candidate and pre-existing trash sizes before admission. Renames only quarantine; one in-admission statfs snapshot ... recursive deletion and verification remain outside admission." — bearing: constrains
- 0c7caa2365 (2026-12-13, commit): "Best-effort sizing never aborts the sweep: vanished entries are ignored ... confinement and metadata failures retain existing hard-failure behavior." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | lock_remote_prune.go, lock_remote_prune_cache.go, lock_remote_prune_gocache.go, lock_remote_prune_paths.go, plus new platform helper and tests |
| scope.surface | internal | cmd/ws-mcp package-main internals only; T0 per Decisions |
| scope.new_public_symbol | no | none; helper is unexported in package main |
| scope.new_type_contract | yes | unexported eager file-identity value stored alongside os.FileInfo in remotePruneCandidate, remotePruneCacheEntry and verifiedParents / cacheRoot (Decision (3829)) |
| scope.test_surface | existing | lock_remote_prune_cache_test.go#L311-L349 TestPruneCacheIdentityRecheck; new sibling tests planned |
| complexity.reuse_points | unconfirmed | existing lock_remote_prune_windows.go and lock_remote_prune_unix.go for platform split; wslockremote.IsReparsePoint exists; no existing eager-id helper found |
| complexity.side_effect_risk | high | wrong identity check can quarantine and delete live replacement directories on Windows |
| risk.correctness | high | Windows-only handle semantics (share mode, reparse points) cannot be exercised on macOS |
| risk.fit | moderate | must keep fail-closed semantics and a Go 1.23.0 compatible API |
| risk.test | high | the failing test is Windows-only; native ThinkPad run is required and local-machine-context.local.md is absent from pooled worktrees |
| risk.security_or_contract | moderate | no-follow reparse-point semantics must be preserved; no external contract changes |

## Phases

### Phase 1: Eagerly capture OS file identity across all remote-prune scan and recheck sites on Windows

#### Intended Behavior

1. **Eager no-follow file-identity capture for remote prune (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*.go`):**
   - Capture the true filesystem identity eagerly at scan/Lstat time (before returning from `remotePruneCandidates`, `remotePruneCacheEntries`, and `remotePruneGoCacheDirConfined` / `cacheRootInfo` lookup) rather than relying on Windows `os.SameFile`'s lazy path-based `loadFileId()`.
   - Preserve exact no-follow symlink/reparse-point semantics (must not follow symlinks or Windows junctions/reparse points) and avoid Windows `dwShareMode = 0` sharing violations when another process holds read/write/delete access to an inspected directory or file through the platform identity helper chosen in Decision (3829). Put it in `lock_remote_prune_windows.go` / `lock_remote_prune_unix.go` or in new `lock_remote_prune_*_windows.go` / `_other.go` files.
   - Cover all four remote-prune `os.SameFile` recheck call sites (`lock_remote_prune.go#L353`, `lock_remote_prune.go#L500`, `lock_remote_prune_gocache.go#L168`, `lock_remote_prune_gocache.go#L183`), grouped into the three items below (verified against the tree 2026-12-14):
     1. `remotePruneCacheEntries` (`lock_remote_prune_cache.go`) -> recheck in `remotePruneWorkspaces` (`lock_remote_prune.go#L490-L500`).
     2. `remotePruneCandidates` (`lock_remote_prune.go#L119-L135`) -> recheck in `remotePruneWorkspaces` (`lock_remote_prune.go#L349-L355`).
     3. `cacheRootInfo` (`lock_remote_prune_gocache.go#L43,L148`) and `verifiedParents` / `parentInfo` (`lock_remote_prune_gocache.go#L168,L183`, `lock_remote_prune_paths.go#L255,L271`).
   - Preserve fail-closed behavior. If identity capture fails during scan, handle it like an `os.Lstat` failure at that site. If it fails during recheck, treat it as non-matching and skip pruning. Never prune an unverified entry.
2. **Regression tests (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*_test.go`):**
   - Confirm existing `TestPruneCacheIdentityRecheck/replacement` (`lock_remote_prune_cache_test.go#L311-L349`) passes natively on Windows (and macOS).
   - Add a sibling identity-recheck regression test for workspace candidate replacement (`c.info` at `lock_remote_prune.go#L353`: rename workspace candidate away in `o.BeforeAdmission` and create a replacement directory at the same path, asserting the replacement is NOT quarantined or deleted. The workspace recheck also gates on `used.Equal(c.used)` (`lock_remote_prune.go#L357-L366`), so the test must make identity the only distinguishing signal. Do that by writing the last-use marker `Projects/<p>/.ws-prune/<name>` (`lock_remote_prune_paths.go#L142-L159`) or by `os.Chtimes`-ing the replacement to the original mtime. Otherwise the test passes vacuously on unfixed Windows.) and a unit test covering the eager identity helper across rename+recreate at the same path.

#### Verification

Run `go` / `go vet` commands from `agents-plugin-tool/`.

- `go vet ./cmd/ws-mcp/...` and `GOOS=windows go vet ./cmd/ws-mcp/...` pass with 0 warnings.
- `go test -race -count=1 -run 'TestPrune|TestRemotePrune' ./cmd/ws-mcp/` passes on macOS.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md`, gitignored via `.gitignore:13`; present in the main checkout, not in pooled worktrees; host `ki608@192.168.33.6`, using an isolated `%TEMP%` directory removed before reporting done) passes:
  - `go test -race -count=1 -v -run 'TestPruneCacheIdentityRecheck|TestPrune|TestRemotePrune' ./cmd/ws-mcp/` (confirming `TestPruneCacheIdentityRecheck/replacement` and the new workspace-replacement regression test PASS natively on Windows).

### Result (b65a27c908) - 2026-12-14

**Landed** (`801cdfbd63..b65a27c908`):
- `c0e2715b4e`: unexported `remotePruneFileID{dev, ino}` spine in `lock_remote_prune_identity.go`, plus `remotePruneSameIdentity`. Platform helpers in `lock_remote_prune_identity_windows.go`: `CreateFile(FILE_READ_ATTRIBUTES, share READ|WRITE|DELETE, OPEN_EXISTING, BACKUP_SEMANTICS|OPEN_REPARSE_POINT)` + `GetFileInformationByHandle`, errors wrapped in `*os.PathError`, identity captured before the stored `os.Lstat`, and `remotePruneLongPath` mirroring the os package's `\\?\` long-path handling. In `lock_remote_prune_identity_other.go`: `(Dev, Ino)` from the same `Lstat`'s `*syscall.Stat_t`; a missing `Stat_t` is a capture failure.
- `409ed6b8ba`: wired all four former `os.SameFile` sites (workspace candidates `c.id`, cache-subpath entries `e.id`, go-cache root `cacheRootID`, go-cache parents via `verifiedParents map[string]remotePruneFileID`). Scan sites call `remotePruneLstatIdentity` with the old per-site `Lstat` error handling. Recheck sites keep the fresh `Lstat` and then compare identity, so a capture failure counts as a mismatch. `remotePruneGoCacheDirConfined` now returns `(remotePruneFileID, error)`. No `os.SameFile` remains in `lock_remote_prune*.go` production code.
- `b65a27c908`: new tests `TestPruneFileIdentityRenameRecreate`, `TestPruneFileIdentityMissing`, `TestPruneFileIdentitySymlinkNoFollow`, `TestPruneWorkspaceIdentityRecheck` (`control` / `marker` / `mtime`), `TestGoCacheIdentityRecheck` (`parent` / `root`), non-Windows `TestPruneFileIdentityRequiresStatT`, and Windows-only `TestPruneFileIdentityWindows{ExclusiveHolder,JunctionNoFollow,LongPath}` + `TestPruneLongPathMapping`.

**Verification:**
- macOS: `go vet ./cmd/ws-mcp/` and `GOOS=windows go vet ./cmd/ws-mcp/` passed with 0 warnings. `go test -race -count=1 -run 'TestPrune|TestRemotePrune|TestGoCache' ./cmd/ws-mcp/` returned ok. `go test -run TestTestwaitRatchet ./internal/wstestutil/` returned ok.
- Native Windows, ThinkPad Go 1.26.2, portable w64devkit GCC 16.2, `CGO_ENABLED=1`, isolated `%TEMP%\ws-verify-prune-261214`:
  - `go test -race -count=1 -v -run 'TestPruneCacheIdentityRecheck|TestPrune|TestRemotePrune' ./cmd/ws-mcp/` returned ok. This includes `TestPruneCacheIdentityRecheck/replacement`, `TestPruneWorkspaceIdentityRecheck/{control,marker,mtime}`, and all Windows identity tests. The only skips were the existing Unix-permission skips (`TestPruneSizePartialAndVanished`, `TestPruneSizingNoticeContinuesSweep/*`).
  - `go test -race -run TestGoCache` returned ok, and `go vet` returned 0.
  - Non-vacuity check: the same tests run against the pre-fix call-site files (`801cdfbd63`) failed `TestPruneCacheIdentityRecheck/replacement` and `TestPruneWorkspaceIdentityRecheck/{marker,mtime}` because the replacement was deleted, while `control` passed.
  - The verify directory was deleted afterwards; `Test-Path` returned `False`.
- Review (lite): `code-review-lite` came back clean, with 3 optional Minors. `TestGoCacheIdentityRecheck` guards only the new path, because the old `os.SameFile` cached the first id there. The `CloseHandle` result is ignored on a read-attributes handle. Unix recheck freshness equals the caller's `Lstat`, as before. `code-review-performance:medium` came back clean: rechecks now open 1 handle instead of 2, and scan adds one attribute-only open per candidate, cache entry, and go-cache parent, inside the hourly sweep.

**Decisions:**
- `info` is kept on `remotePruneCandidate`, `remotePruneCacheEntry`, and `cacheRootInfo` for `ModTime`/`Mode` reads.
- Intermediate path components still use plain `os.Lstat`; only stored leaves capture identity.
- A zero Windows file index is not treated as a failure, matching the `os.SameFile` parity for exotic filesystems.


## Resolution (2026-12-14)

Eager no-follow remotePruneFileID replaces lazy os.SameFile at all four remote-prune recheck sites; native Windows -race verified.
