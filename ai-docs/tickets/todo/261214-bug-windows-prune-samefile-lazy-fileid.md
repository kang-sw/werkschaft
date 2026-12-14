---
title: Windows remote-prune os.SameFile 지연 loadFileId 경로 재오픈 버그 수정
review:
  design: pending
  completeness: pending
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
- **Compatibility Tier (T0 — patch-allowed):** Internal file-identity capture inside `cmd/ws-mcp` remote pruning only. Zero MCP tool, `/mcp` hello, on-disk store, tracker, or manifest changes.

## Constraints

- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Go 1.23.0 compatibility:** Do not introduce Go 1.24+ stdlib APIs (e.g. `t.Context()`).
- **Test hygiene:** Do not add banned bare `time.Sleep` testwait debt (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Bounded scope:** Touch only `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*` files (and new platform-specific `lock_remote_prune_*_windows.go` / `lock_remote_prune_*_other.go` helper files if used). Do not widen into other `os.SameFile` sites across `wsdashboard`, `wsagent`, `wsattach`, `wscomputeruse`, `wscred`, `mcp`, `dashboard_startup.go`, or `holder_lock.go` (those belong in a separate post-`v0.55.8` hardening follow-up) and do not touch `lock.go`, `lock_remote_wave2d_*`, `mailbox_heavy_test.go`, `internal/wslock/*`, or `internal/wscred/*` (owned by sibling tickets).

## Phases

### Phase 1: Eagerly capture OS file identity across all remote-prune scan and recheck sites on Windows

#### Intended Behavior

1. **Eager no-follow file-identity capture for remote prune (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*.go`):**
   - Capture the true filesystem identity eagerly at scan/Lstat time (before returning from `remotePruneCandidates`, `remotePruneCacheEntries`, and `remotePruneGoCacheDirConfined` / `cacheRootInfo` lookup) rather than relying on Windows `os.SameFile`'s lazy path-based `loadFileId()`.
   - Preserve exact no-follow symlink/reparse-point semantics (must not follow symlinks or Windows junctions/reparse points) and avoid Windows `dwShareMode = 0` sharing violations when another process holds read/write/delete access to an inspected directory or file (for example, via a small platform helper on Windows using `CreateFile` with `FILE_READ_ATTRIBUTES`, `FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE`, `OPEN_EXISTING`, `FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT`, and `GetFileInformationByHandle` to capture `(VolumeSerialNumber, FileIndexHigh, FileIndexLow)`, paired with `os.SameFile` on non-Windows).
   - Cover all four remote-prune identity-recheck sites:
     1. `remotePruneCacheEntries` (`lock_remote_prune_cache.go`) -> recheck in `remotePruneWorkspaces` (`lock_remote_prune.go#L490-L500`).
     2. `remotePruneCandidates` (`lock_remote_prune.go#L119-L135`) -> recheck in `remotePruneWorkspaces` (`lock_remote_prune.go#L349-L355`).
     3. `cacheRootInfo` (`lock_remote_prune_gocache.go#L43,L148`) and `verifiedParents` / `parentInfo` (`lock_remote_prune_gocache.go#L168,L183`, `lock_remote_prune_paths.go#L255,L271`).
   - Preserve fail-closed behavior: if eager identity capture fails (e.g., entry vanished or inaccessible during scan or recheck), treat identity as non-matching / skip pruning rather than pruning an unverified entry.
2. **Regression tests (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune*_test.go`):**
   - Confirm existing `TestPruneCacheIdentityRecheck/replacement` (`lock_remote_prune_cache_test.go#L311-L349`) passes natively on Windows (and macOS).
   - Add a sibling identity-recheck regression test for workspace candidate replacement (`c.info` at `lock_remote_prune.go#L353`: rename workspace candidate away in `o.BeforeAdmission` and create a replacement directory at the same path, asserting the replacement is NOT quarantined or deleted) and a unit test covering the eager identity helper across rename+recreate at the same path.

#### Verification

Run `go` / `go vet` commands from `agents-plugin-tool/`.

- `go vet ./cmd/ws-mcp/...` and `GOOS=windows go vet ./cmd/ws-mcp/...` pass with 0 warnings.
- `go test -race -count=1 -run 'TestPrune|TestRemotePrune' ./cmd/ws-mcp/` passes on macOS.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md`, gitignored via `.gitignore:13`; present in the main checkout, not in pooled worktrees; host `ki608@192.168.33.6`, using an isolated `%TEMP%` directory removed before reporting done) passes:
  - `go test -race -count=1 -v -run 'TestPruneCacheIdentityRecheck|TestPrune|TestRemotePrune' ./cmd/ws-mcp/` (confirming `TestPruneCacheIdentityRecheck/replacement` and the new workspace-replacement regression test PASS natively on Windows).
