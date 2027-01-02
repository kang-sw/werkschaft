---
title: "v0.57.3 CI Run 2 Windows 8.3 링크드 워크트리 제외 규칙 및 wsmailbox 잠금파일 테스트 수정"
related:
  261230-feat-fs-read-confinement-for-subagents: parent confinement contract requiring linked-worktree info/exclude parity without user grants
  270102-bug-ci-windows-shortpath-mtime-card-open-prepare-and-8dot3-confinement: prior P1 8.3 confinement fix that left literal worktrees parent check unchanged
  270102-bug-ci-rest-test-portability-shard-split-and-checksum-script: prior C2 rest-1 fix that switched reapRingListing to full byte reads without skipping ringLockName
---

# v0.57.3 CI Run 2 Windows 8.3 Linked-Worktree Exclude and wsmailbox Lockfile Test Fixes

## Background

Exact-SHA `ws-mcp-ci.yml` Run 2 (`53270760679` on `release/0.57.3` @ `4c0459b1fae46cdf639b5c6fb7a4c560948fd3f3`) passed 49/52 active jobs (all Ubuntu, macOS, desktop, `wsdashboard`, `wsagent`, `cmd/ws-mcp`, `execjob`, `wslive`, `wsharnessupdate`, `rest-2`, and `mcp-2/3` shards green) and failed deterministically on two Windows shards. Two parallel mandatory `explore:xlarge` disproof investigations established both root causes:

1. **`windows-latest, mcp-1` (job `164972612530`) — `BRANCH_B_PRODUCTION_BUG` (T0):**
   `TestFSReadShortPathWindowsLinkedWorktreeMetadata` failed all 8 short-`gitdir` subtests (`short-gitdir-relative-commondir` and `short-gitdir-short-commondir` across `{short,long}-root/{warn,enforce}`) while all 4 matched long-`gitdir` + short-`commondir` controls passed. In `agents-plugin-tool/internal/mcp/fs_read_git_metadata.go` (`linkedIgnore`), the parent directory check tests exact lowercase equality against `"worktrees"`. Because `"worktrees"` is 9 characters, any NTFS 8.3 short alias (e.g. `WORKTR~1`) fails that literal comparison and returns `nil` before reading `gitdir`, `commondir`, or `info/exclude`, silently dropping linked-worktree private exclude rules on Windows for both `glob` and `grep`.

2. **`windows-latest, rest-1` (job `164972612706`) — `BRANCH_A_TEST_ONLY` (T0):**
   42 subtests across 6 tests in `agents-plugin-tool/internal/wsmailbox` failed with Windows mandatory lock violation (`The process cannot access the file because another process has locked a portion of the file`) reading `mailbox-ring\lock`. All 30 production `internal/wsmailbox/*.go` files were audited sound, and Windows lock-contention, close, rollback, and reopen controls passed on Run 2. Commit `07b0b71531` (C2) changed `reapRingListing` in `agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go` from `DirEntry.Info().Size()` to `os.ReadFile` on every non-directory entry without skipping the actively locked `ringLockName` coordination sentinel (exact repo precedent `0cdbf3429a` in `agents-plugin-tool/internal/mcp/agent_mail_routing_test.go` skips `mailbox-ring/lock` before hashing).

## Decisions

- **Linked-worktree exclude parity on Windows 8.3 paths (`261230-feat-fs-read-confinement-for-subagents`, `ai-docs/manuals/release-compatibility.md`):** `linkedIgnore` must preserve private `info/exclude` parity under Windows 8.3 short `gitdir` paths without requiring user grants or widening read authority, and must fail closed on reparse points, mismatched siblings, or unsupported paths.
- **Cherry-pickable dual-commit remediation for v0.57.3 CI Run 3 (Owner `(11084)=a` + Home Discuss rubber-stamp confirmation on `release-ship-scope-audit-270102`):** Land both fixes as **T0 transparent** on `develop` in **two cleanly separated code commits** (`fix(mcp): ...` for `mcp-1` and `test(wsmailbox): ...` for `rest-1`) plus a separate ticket closure commit, so both commits cherry-pick cleanly onto `release/0.57.3` for 100% green exact-SHA CI Run 3 with zero `force_skip_ci_gate`.
- **Rejected alternatives:**
  - *Prefix guessing, `EqualFold`-only alias matching, generic `filepath.EvalSymlinks`, or global reach relaxation* in `linkedIgnore` — rejected because they bypass reparse/junction fail-closed checks and confinement invariants (`fs_read_shortpath.go`, `fs_read_shortpath_windows.go`).
  - *Unlocking `MemStore` early, ignoring `os.ReadFile` errors, or reverting `reapRingListing` to size-only metadata* in `reply_expiry_test.go` — rejected because `reapRingListing` must retain content-hash verification on all non-lock files while keeping persistent lock ownership intact.
  - *Widening scope to unrelated lexical `worktrees` checks* (`internal/wsdashboard/peerfolder.go`, `internal/mcp/server_fs_write_lease.go`, `internal/mcp/worktree_tools.go`) — deferred out of scope for this patch-release remediation ticket and tracked separately post-v0.57.3.

## Constraints

- **Compatibility tier:** **T0 transparent** (`ai-docs/manuals/release-compatibility.md`, baseline `v0.57.1`) — zero changes to MCP tool arguments, response shape, grants, config, wire format, or durable stores; `ai-docs/manuals/release-compatibility.md` and `agents-plugin-wsflow/` remain untouched.
- **Binding manuals:**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Confinement invariants:** Preserve exact non-Windows behavior, existing Windows case-folding, raw `admin` protected opens, no-reparse handling of raw links/`..`/drive prefixes/dynamic long-name buffers, fail-closed error handling, backlink verification, clean `commondir`, cache, credential, handle, and budget checks (`fs_gitignore.go`, `fs_read_shortpath.go`, `fs_read_shortpath_windows.go`).
- **Commit separation:**
  1. Commit 1 strictly touches `agents-plugin-tool/internal/mcp/` (`fs_read_git_metadata.go`, `fs_read_shortpath_test.go`, `fs_read_shortpath_windows_test.go`).
  2. Commit 2 strictly touches `agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go`.
  3. Commit 3 strictly records `### Result` and closes this ticket under `ai-docs/tickets/.done/`.
- **Test hygiene:** Obey `rule.unified-test-wait-criteria` (0 new ratchet baselines), `gofmt -l` empty, cross-OS `GOOS={darwin,linux,windows} go vet` and `GOOS=windows go test -c` clean.
- **Out of scope (deferred):** Sibling lexical `worktrees` checks in `internal/wsdashboard/peerfolder.go`, `internal/mcp/server_fs_write_lease.go`, and `internal/mcp/worktree_tools.go`.

## Phases

### Phase 1: Fix Windows 8.3 Linked-Worktree Parent Recognition in `linkedIgnore` and Skip `ringLockName` in `reapRingListing`

#### Slice A (`internal/mcp` — Commit 1, `BRANCH_B_PRODUCTION_BUG`)

1. **Production fix (`agents-plugin-tool/internal/mcp/fs_read_git_metadata.go`, function `linkedIgnore`):**
   - Keep the existing absolute-path check and literal `worktrees` parent-basename fast path intact.
   - When the parent directory basename (`filepath.Base(parent)` where `parent = filepath.Dir(admin)`, `common = filepath.Dir(parent)`) does not match literal `"worktrees"`, permit it **only** on Windows (or through the existing injectable short-path test seam) when all three conditions hold:
     1. `fsReadIsShortSegment(filepath.Base(parent))` is true;
     2. raw `fsReadMetadataPath(admin)` succeeds before trusting any cleaned path (keeping raw `admin` for protected opens so reparse/junction defenses run unchanged);
     3. `fsReadShortPathEqual(parent, filepath.Join(common, "worktrees"))` confirms the parent alias resolves to `<common>/worktrees` (same volume, depth, file ID, kind, and stored name).
   - Fail closed (`return nil`) on non-Windows, any non-short mismatched parent, any reparse/metadata error, or any short-path probe mismatch.

2. **Cross-platform injected-probe unit tests (`agents-plugin-tool/internal/mcp/fs_read_shortpath_test.go`):**
   - Following the existing injected-probe test pattern in `fs_read_shortpath_test.go`, add unit tests runnable on macOS, Linux, and non-8.3 Windows proving:
     - an aliased `worktrees` parent resolves `info/exclude` when the probe confirms `<common>/worktrees`;
     - a different aliased sibling directory (e.g. `WORKTR~2` / non-`worktrees` sibling) fails closed (`nil`);
     - a non-short mismatched parent fails closed without invoking the short-path probe;
     - a reparse/metadata rejection on raw `admin` fails closed.

3. **Native Windows 8.3 regression tests (`agents-plugin-tool/internal/mcp/fs_read_shortpath_windows_test.go`):**
   - In `TestFSReadShortPathWindowsLinkedWorktreeMetadata`, log `adminLong`, `adminShort`, and both parent basenames (`%q`), and assert `os.SameFile` between the two parent directories when shortened.
   - Add a parent-only alias case (long ancestors and long worktree ID with shortened `worktrees` parent) and a different aliased sibling rejection case.
   - Split `glob` and `grep` assertions into independent subtests so a failure in `glob` does not mask `grep`, while keeping the existing 12-case matrix, no-diagnostics check, explicit metadata denial check, and junction negative test.

#### Slice B (`internal/wsmailbox` — Commit 2, `BRANCH_A_TEST_ONLY`)

1. **Test helper fix (`agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go`, function `reapRingListing`):**
   - After skipping directories and before `os.ReadFile`, skip the coordination sentinel on all platforms:
     ```go
     if e.Name() == ringLockName {
         continue
     }
     ```
     with a concise comment explaining that Windows mandatory `LockFileEx` byte-range locks forbid reading the held `lock` file via another handle (matching `agent_mail_routing_test.go` precedent `0cdbf3429a`).
   - Preserve all non-lock file content-hash checks, error handling, revision checks, and replay assertions unchanged.

#### Verification

- `gofmt -l` empty across all modified `.go` files.
- Cross-OS `GOOS={darwin,linux,windows} go vet ./internal/mcp ./internal/wsmailbox` and `GOOS=windows GOARCH=amd64 go test -c ./internal/mcp ./internal/wsmailbox`.
- Static guards: `TestWindowsTestStaticGuards` (`./internal/wstestutil`), `TestTestwaitRatchet` (`./internal/wstestutil`), `TestCommonCodeHasNoHarnessNameBranch`.
- Targeted + `-race` Go tests (local & `wsl-build` with `umask 0022`):
  - `go test -race -count=1 -v -run '^(TestFSReadGit.*|TestFSReadIsShortSegment|TestFSReadShortPath.*|TestFSReadConfinementCase.*|TestFSIgnoreWorktreeCommonExclude|TestFSIgnoreCacheWorktreeExcludeReadsUncached)$' ./internal/mcp`
  - `go test -race -count=1 -v -run '^Test(MigrationQueueTxAppendRollbackKeepsGuardsHoldsAndCapacity|ReplyEntryTxGenericParityAndNoops|ReplyEntryTxRollbackEntriesQueuesHoldsAndExpiry|ReplyEntryTxExpiryBoundRefreshWithoutDeletions|ReplyEntryTxTemporaryQueueProtectionRestoresBound|ReplyReapNoExpiryNoRevisionWriteOrAlloc|MemStoreTransientReadsWhileAnotherProcessHoldsTheRing|MemStoreSecondPersistentOpenWaitsForThePredecessor|RingBufferClose|RingBufferStoreRollback|RingBufferConcurrentStoreClose)$' ./internal/wsmailbox`
  - Full `go test -count=1 ./internal/wsmailbox` (Unix parity).
- Native Windows verification (executed on Office PC `C0000146` post-push if available, and authoritatively on GHA `windows-latest` CI Run 3): `TestFSReadShortPathWindowsLinkedWorktreeMetadata` (all 12 original + new parent-only/sibling/glob+grep subtests) and `go test -tags=heavy,browser -count=1 ./internal/wsmailbox` (all 42 affected cases + controls, 0 skips).
