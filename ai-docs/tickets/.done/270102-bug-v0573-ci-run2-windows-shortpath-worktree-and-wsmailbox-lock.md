---
title: "v0.57.3 CI Run 2 Windows 8.3 링크드 워크트리 제외 규칙 및 wsmailbox 잠금파일 테스트 수정"
related:
  261230-feat-fs-read-confinement-for-subagents: parent confinement contract requiring linked-worktree info/exclude parity without user grants
  270102-bug-v0573-windows-runtime-card-open-prepare-and-8dot3-confinement: prior P1 8.3 confinement fix that left literal worktrees parent check unchanged
  270102-bug-ci-rest-test-portability-shard-split-and-checksum-script: prior C2 rest-1 fix that switched reapRingListing to full byte reads without skipping ringLockName
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 9c432225ff7891c3
promoted: 2027-01-02
completed: 2027-01-02
---

# v0.57.3 CI Run 2 Windows 8.3 Linked-Worktree Exclude and wsmailbox Lockfile Test Fixes

## Background

Exact-SHA `ws-mcp-ci.yml` Run 2 (`53270760679` on `release/0.57.3` @ `4c0459b1fae46cdf639b5c6fb7a4c560948fd3f3`) passed 49/52 active jobs (all Ubuntu, macOS, desktop, `wsdashboard`, `wsagent`, `cmd/ws-mcp`, `execjob`, `wslive`, `wsharnessupdate`, `rest-2`, and `mcp-2/3` shards green) and failed deterministically on two Windows shards. Two parallel mandatory `explore:xlarge` disproof investigations established both root causes:

1. **`windows-latest, mcp-1` (job `164972612530`) — `BRANCH_B_PRODUCTION_BUG` (T0):**
   `TestFSReadShortPathWindowsLinkedWorktreeMetadata` failed all 8 short-`gitdir` subtests (`short-gitdir-relative-commondir` and `short-gitdir-short-commondir` across `{short,long}-root/{warn,enforce}`) while all 4 matched long-`gitdir` + short-`commondir` controls passed. In `agents-plugin-tool/internal/mcp/fs_read_git_metadata.go` (`linkedIgnore`), the parent directory check tests exact lowercase equality against `"worktrees"`. Because `"worktrees"` is 9 characters, any NTFS 8.3 short alias (e.g. `WORKTR~1`) fails that literal comparison and returns `nil` before reading `gitdir`, `commondir`, or `info/exclude`, silently dropping linked-worktree private exclude rules on Windows for both `glob` and `grep`.

2. **`windows-latest, rest-1` (job `164972612706`) — `BRANCH_A_TEST_ONLY` (T0):**
   42 subtests across 6 tests in `agents-plugin-tool/internal/wsmailbox` failed with Windows mandatory lock violation (`The process cannot access the file because another process has locked a portion of the file`) reading `mailbox-ring\lock`. All 30 production `internal/wsmailbox/*.go` files were audited sound, and Windows lock-contention, close, rollback, and reopen controls passed on Run 2. Commit `07b0b71531` (`release/0.57.3` cherry-pick of `develop` `b7850bd380`, C2) changed `reapRingListing` in `agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go` (`#L137-L155`) from `DirEntry.Info().Size()` to `os.ReadFile` on every non-directory entry without skipping the actively locked `ringLockName` coordination sentinel (`agents-plugin-tool/internal/wsmailbox/ring.go#L42`, `"lock"`; exact repo precedent `0cdbf3429a` in `agents-plugin-tool/internal/mcp/agent_mail_routing_test.go#L32-L36` skips `mailbox-ring/lock` before hashing).

## Decisions

- **Linked-worktree exclude parity on Windows 8.3 paths (`261230-feat-fs-read-confinement-for-subagents`, `ai-docs/manuals/release-compatibility.md`):** `linkedIgnore` must preserve private `info/exclude` parity under Windows 8.3 short `gitdir` paths without requiring user grants or widening read authority, and must fail closed on reparse points, mismatched siblings, or unsupported paths.
- **Cherry-pickable dual-commit remediation for v0.57.3 CI Run 3 (Owner `(11084)=a` + Home Discuss rubber-stamp confirmation on `release-ship-scope-audit-270102`):** Land both fixes as **T0 transparent** on `develop` in **two cleanly separated code commits** (`fix(mcp): ...` for `mcp-1` and `test(wsmailbox): ...` for `rest-1`) plus a separate ticket closure commit, so both commits cherry-pick cleanly onto `release/0.57.3` for 100% green exact-SHA CI Run 3 with zero `force_skip_ci_gate`.
- **Rejected alternatives:**
  - *Prefix guessing, `EqualFold`-only alias matching, generic `filepath.EvalSymlinks`, or global reach relaxation* in `linkedIgnore` — rejected because they bypass reparse/junction fail-closed checks and confinement invariants (`fs_read_shortpath.go`, `fs_read_shortpath_windows.go`).
  - *Unlocking `MemStore` early, ignoring `os.ReadFile` errors, or reverting `reapRingListing` to size-only metadata* in `reply_expiry_test.go` — rejected because `reapRingListing` must retain content-hash verification on all non-lock files while keeping persistent lock ownership intact.
  - *Widening scope to unrelated `worktrees` path handling* (`agents-plugin-tool/internal/wsdashboard/peerfolder.go#L53` lexical `"worktrees"` check, `agents-plugin-tool/internal/mcp/server_fs_write_lease.go#L41,#L120` `worktrees` path construction; note `agents-plugin-tool/internal/mcp/worktree_tools.go` has no lexical `"worktrees"` check, only `.ws-worktrees` pool templates) — deferred out of scope for this patch-release remediation ticket and tracked separately post-v0.57.3.

## Constraints

- **Compatibility tier:** **T0 transparent** (`ai-docs/manuals/release-compatibility.md`, baseline `v0.57.1`) — zero changes to MCP tool arguments, response shape, grants, config, wire format, or durable stores; `ai-docs/manuals/release-compatibility.md` and `agents-plugin-wsflow/` remain untouched.
- **Binding manuals:**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Confinement invariants:** Preserve exact non-Windows behavior, existing Windows case-folding, raw `admin` protected opens, no-reparse handling of raw links/`..`/drive prefixes/dynamic long-name buffers, fail-closed error handling, backlink verification, clean `commondir`, cache, credential, handle, and budget checks (`fs_gitignore.go`, `fs_read_shortpath.go`, `fs_read_shortpath_windows.go`).
- **Commit separation:**
  1. Commit 1 strictly touches `agents-plugin-tool/internal/mcp/` (`fs_read_git_metadata.go`, `fs_read_shortpath_test.go`, `fs_read_shortpath_windows_test.go`).
  2. Commit 2 strictly touches `agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go`.
  3. Commit 3 strictly records `### Result` and closes this ticket under `ai-docs/tickets/.done/`.
- **Test hygiene:** Obey `rule.unified-test-wait-criteria` (0 new ratchet baselines), `gofmt -l` empty, cross-OS `GOOS={darwin,linux,windows} go vet` and `GOOS=windows go test -c` clean.
- **Out of scope (deferred):** Sibling `worktrees` path handling in `agents-plugin-tool/internal/wsdashboard/peerfolder.go#L53` and `agents-plugin-tool/internal/mcp/server_fs_write_lease.go#L41,#L120`.

## Prior Decisions

- 270102-bug-v0573-windows-runtime-card-open-prepare-and-8dot3-confinement (2027-01-02, Decisions): "(11100) Reuse the same bounded Windows-only no-reparse 8.3-to-long identity proof inside 5e linkedIgnore / readIgnoreInputProtected metadata validation" — bearing: supports
- 79a1c8f225 (2027-01-02, commit): "Failed proofs fail closed to outside_reach (confinement) or silent drop (linkedIgnore), and fsReadWindowsNoReparseRaw inspects raw components before collapsing '..'" — bearing: constrains
- 321776cd35 (2027-01-02, commit): "Rejected caching unverified/warn-mode dirs or cleaning dir keys in verifiedDirs (could hide warn diagnostics or alias raw paths)" — bearing: constrains
- b7850bd380 (2027-01-02, commit): "Cluster 8b stores Size and hex-encoded SHA-256 from os.ReadFile in ringFileSnapshot to avoid stale NTFS DirEntry.Info sizes while keeping %v failure diagnostics concise." — bearing: constrains
- a0c8ec4a70 (2026-12-30, commit): "Phase 1 preserves only the bound worktree own internal Git ignore metadata without widening user read reach (10787). Retain metadata symlink, credential, cache and opened-handle protections." — bearing: constrains
- 68f8c294dd (2026-12-23, commit): "tests-only leaf for ticket 261223 ... unified wait criteria observed (no sleeps/timers)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 files across 2 packages: agents-plugin-tool/internal/mcp/{fs_read_git_metadata.go,fs_read_shortpath_test.go,fs_read_shortpath_windows_test.go} and agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go |
| scope.surface | internal | Package-private method linkedIgnore in agents-plugin-tool/internal/mcp/fs_read_git_metadata.go#L61-L89 and test helper reapRingListing in agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go#L137-L155; zero exported symbols or wire/API changes |
| scope.new_public_symbol | no | None; only package-private linkedIgnore/helpers and test functions are modified or added |
| scope.new_type_contract | no | None; existing fsShortPathIdentity, fsWalkOptions, and ringFileSnapshot types are reused unchanged |
| scope.test_surface | existing | Adds test cases to existing agents-plugin-tool/internal/mcp/fs_read_shortpath_test.go, fs_read_shortpath_windows_test.go, and updates reapRingListing in internal/wsmailbox/reply_expiry_test.go |
| complexity.reuse_points | confirmed | Reuses fsReadIsShortSegment (fs_read_shortpath.go#L36), fsReadShortPathSame/fsReadShortPathEqual (fs_read_shortpath.go#L229, fs_read_shortpath_windows.go#L22), fsReadMetadataPath (fs_read_git_metadata.go#L43), reach.shortProbe (fs_read_confinement.go#L27), and ringLockName (wsmailbox/ring.go#L42) |
| complexity.side_effect_risk | moderate | Modifies confinement-adjacent linked-worktree metadata resolution in linkedIgnore on Windows 8.3 paths; must preserve fail-closed reparse/junction/sibling checks and exact non-Windows behavior |
| risk.correctness | high | 8.3 short-path parent alias validation in linkedIgnore must validate raw admin before filepath.Dir cleaning, reject aliased non-worktrees siblings and reparse points, and preserve Windows mandatory lock parity in reapRingListing |
| risk.fit | moderate | Must integrate with existing fsReadShortPathSame/reach.shortProbe seam and fs_gitignore.go#L505 caller without altering non-Windows behavior or unrelated worktrees checks |
| risk.test | high | Native Windows 8.3 alias and mandatory LockFileEx behavior cannot execute natively on macOS/Linux; requires cross-platform injected-probe unit tests plus native Windows/GHA Run 3 verification |
| risk.security_or_contract | high | linkedIgnore exempts bound worktree info/exclude from read confinement; any looseness (reparse bypass, sibling alias match, or widened authority) violates 261230-feat-fs-read-confinement-for-subagents security boundary |

## Phases

### Phase 1: Fix Windows 8.3 Linked-Worktree Parent Recognition in `linkedIgnore` and Skip `ringLockName` in `reapRingListing`

#### Slice A (`internal/mcp` — Commit 1, `BRANCH_B_PRODUCTION_BUG`)

1. **Production fix (`agents-plugin-tool/internal/mcp/fs_read_git_metadata.go#L61-L89`, method `(*fsWalkOptions).linkedIgnore`):**
   - Keep the existing absolute-path check and literal `worktrees` parent-basename fast path intact.
   - When the parent directory basename (`filepath.Base(parent)` where `parent = filepath.Dir(admin)`, `common = filepath.Dir(parent)`) does not match literal `"worktrees"`, permit it **only** on Windows (or through the existing injectable short-path test seam — `fsReadShortPathSame` in `fs_read_shortpath.go#L229` / `reach.shortProbe` in `fs_read_confinement.go#L27`) when all three conditions hold:
     1. `fsReadIsShortSegment(filepath.Base(parent))` is true;
     2. raw `fsReadMetadataPath(admin)` succeeds before trusting any cleaned path (keeping raw `admin` for protected opens so reparse/junction defenses run unchanged);
     3. `fsReadShortPathEqual(parent, filepath.Join(common, "worktrees"))` (or `fsReadShortPathSame` with the injected probe on the test seam) confirms the parent alias resolves to `<common>/worktrees` (same volume, depth, file ID, kind, and stored name).
   - Fail closed (`return nil`) on non-Windows (when no short-path test probe is injected), any non-short mismatched parent, any reparse/metadata error, or any short-path probe mismatch.

2. **Cross-platform injected-probe unit tests (`agents-plugin-tool/internal/mcp/fs_read_shortpath_test.go`):**
   - Following the existing injected-probe test pattern in `fs_read_shortpath_test.go`, add unit tests runnable on macOS, Linux, and non-8.3 Windows proving:
     - an aliased `worktrees` parent resolves `info/exclude` when the probe confirms `<common>/worktrees`;
     - a different aliased sibling directory (e.g. `WORKTR~2` / non-`worktrees` sibling) fails closed (`nil`);
     - a non-short mismatched parent fails closed without invoking the short-path probe;
     - a reparse/metadata rejection on raw `admin` fails closed.

3. **Native Windows 8.3 regression tests (`agents-plugin-tool/internal/mcp/fs_read_shortpath_windows_test.go`):**
   - In `TestFSReadShortPathWindowsLinkedWorktreeMetadata`, log `adminLong`, `adminShort`, and both parent basenames (`%q`), and assert `os.SameFile` between the two parent directories when shortened.
   - Add a parent-only alias case (long ancestors and long worktree ID with shortened `worktrees` parent, verifying end-to-end `glob` and `grep` still exclude `excluded.txt`) and a different aliased sibling rejection case (point `.git` at an aliased non-`worktrees` sibling such as `<common>/worktrees_other/<id>` obtained via `windowsEnsureShortSpelling`, skipping that subtest cleanly if the volume did not generate a distinct 8.3 short segment for the sibling parent, and asserting end-to-end `glob` and `grep` fail closed on `linkedIgnore` — `excluded.txt` remains visible while `.gitignore`'s `ignored.txt` stays excluded and `!d.active`).
   - Split `glob` and `grep` assertions into independent subtests so a failure in `glob` does not mask `grep`, while keeping the existing 12-case matrix, no-diagnostics check, explicit metadata denial check, and preserving the sibling junction negative test in `TestFSReadShortPathWindowsReparseFailClosed` (`fs_read_shortpath_windows_test.go#L298-L388`, linked-admin check `#L343-L387`).

#### Slice B (`internal/wsmailbox` — Commit 2, `BRANCH_A_TEST_ONLY`)

1. **Test helper fix (`agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go#L137-L155`, function `reapRingListing`):**
   - After the `e.IsDir()` rejection check (`reply_expiry_test.go#L145-L147`) and before `os.ReadFile`, skip the coordination sentinel (`ringLockName = "lock"`, `agents-plugin-tool/internal/wsmailbox/ring.go#L42`) on all platforms:
     ```go
     if e.Name() == ringLockName {
         continue
     }
     ```
     with a concise comment explaining that Windows mandatory `LockFileEx` byte-range locks forbid reading the held `lock` file via another handle (matching `agent_mail_routing_test.go#L32-L36` precedent `0cdbf3429a`).
   - Preserve all non-lock file content-hash checks, error handling, revision checks, and replay assertions unchanged.

#### Verification

- `gofmt -l` empty across all modified `.go` files.
- Cross-OS `GOOS={darwin,linux,windows} go vet ./internal/mcp ./internal/wsmailbox` and `GOOS=windows GOARCH=amd64 go test -c ./internal/mcp ./internal/wsmailbox`.
- Static guards: `TestWindowsTestStaticGuards` (`./internal/wstestutil`), `TestTestwaitRatchet` (`./internal/wstestutil`), `TestCommonCodeHasNoHarnessNameBranch` (`./internal/wsagent`).
- Targeted + `-race` Go tests (local & `wsl-build` with `umask 0022`):
  - `go test -race -count=1 -v -run '^(TestFSReadGit.*|TestFSReadIsShortSegment|TestFSReadShortPath.*|TestFSReadConfinementCase.*|TestFSIgnoreWorktreeCommonExclude|TestFSIgnoreCacheWorktreeExcludeReadsUncached)$' ./internal/mcp`
  - `go test -race -count=1 -v -run '^Test(MigrationQueueTxAppendRollbackKeepsGuardsHoldsAndCapacity|ReplyEntryTxGenericParityAndNoops|ReplyEntryTxRollbackEntriesQueuesHoldsAndExpiry|ReplyEntryTxExpiryBoundRefreshWithoutDeletions|ReplyEntryTxTemporaryQueueProtectionRestoresBound|ReplyReapNoExpiryNoRevisionWriteOrAlloc|MemStoreTransientReadsWhileAnotherProcessHoldsTheRing|MemStoreSecondPersistentOpenWaitsForThePredecessor|RingBufferClose|RingBufferStoreRollback|RingBufferConcurrentStoreClose)$' ./internal/wsmailbox`
  - Full `go test -count=1 ./internal/wsmailbox` (Unix parity).
- **Ticket closure vs release-gate verification boundary:** Commit 3 closes this ticket into `ai-docs/tickets/.done/` on `develop` once all local/`wsl-build` and cross-OS checks above pass; native Windows verification on Office PC `C0000146` (post-push if available) and authoritatively on GHA `windows-latest` CI Run 3 (`release/0.57.3` after cherry-picking Commits 1 and 2) serves as the release-gate check: `TestFSReadShortPathWindowsLinkedWorktreeMetadata` (all 12 original + new parent-only/sibling/glob+grep subtests) and `go test -tags=heavy,browser -count=1 ./internal/wsmailbox` (all 42 affected cases + controls, 0 skips; note `internal/wsmailbox` has no `heavy`/`browser` build tags, so `-tags=heavy,browser` matches the CI `rest-1` shard command and compiles the same test set).

### Result (bb7eb7221d) - 2027-01-02

Implemented Phase 1 on `impl/develop/java-apron-erupt` in two strictly separated, T0-transparent, cherry-pickable code/test commits (`a91f6304b48b4ce974d3cc85d8b47662971d05cc..bb7eb7221dd74c5bb384abb0ac9f988b960ad465`), separated from this ticket closure commit for clean cherry-picking onto `release/0.57.3`:

- **Slice A (`internal/mcp` — Commit 1 `89d51ef43f`, `BRANCH_B_PRODUCTION_BUG`):**
  - Updated `(*fsWalkOptions).linkedIgnore` in `agents-plugin-tool/internal/mcp/fs_read_git_metadata.go` to delegate to `linkedIgnoreWith` while keeping the absolute-path check, literal `"worktrees"` parent-basename fast path, and raw `admin` protected opens intact.
  - When a non-literal parent basename satisfies `fsReadIsShortSegment(base)`, rejected trailing separator / `.` / `..` spellings (`filepath.Dir(filepath.Clean(admin)) != parent`), validated raw `admin` via `fsReadMetadataPath(admin)` (with `fsReadRawNoSymlink` on non-Windows so symlinks preceding `..` fail closed before probing while preserving legitimate relative `gitdir` pointers), and proved `<parent>` == `<common>\worktrees` directory identity (`isDir: true`) via pure `fsReadShortWorktreesParent` -> `fsReadShortPathSame` (failing closed on non-Windows without an injected probe, reparse/metadata errors, or aliased non-`worktrees` siblings). Kept `fsReadSamePathOrShort` unchanged for existing `fs_gitignore.go` callers and added `fsReadSamePathOrShortWith`.
  - Added cross-platform injected-probe unit tests (`TestFSReadShortWorktreesParent`, `TestFSReadLinkedIgnoreShortWorktreesParent`) in `agents-plugin-tool/internal/mcp/fs_read_shortpath_test.go`.
  - Expanded native Windows 8.3 tests in `agents-plugin-tool/internal/mcp/fs_read_shortpath_windows_test.go` (`TestFSReadShortPathWindowsLinkedWorktreeMetadata`): split `glob` and `grep` into independent subtests, logged `adminLong`/`adminShort`/parent basenames and asserted `os.SameFile` when parent basenames differ, and added `parent-only-short-gitdir` and `aliased-non-worktrees-sibling` subtests while preserving the existing 12-case matrix and `TestFSReadShortPathWindowsReparseFailClosed`.
- **Slice B (`internal/wsmailbox` — Commit 2 `bb7eb7221d`, `BRANCH_A_TEST_ONLY`):**
  - Updated `reapRingListing` in `agents-plugin-tool/internal/wsmailbox/reply_expiry_test.go` to skip `ringLockName` (`"lock"`) after `e.IsDir()` and before `os.ReadFile` (matching `agent_mail_routing_test.go` precedent `0cdbf3429a`), preserving full SHA-256 content-hash verification, directory rejection, revision checks, and replay assertions across all non-lock ring files.

#### Verification Evidence (`bb7eb7221dd74c5bb384abb0ac9f988b960ad465`)

- `gofmt -l` across all 4 modified `.go` files -> empty (0 files)
- Home Mac (`GOOS={darwin,linux,windows} GOARCH=amd64 go vet ./internal/mcp ./internal/wsmailbox`) -> PASS (0 issues)
- Home Mac (`GOOS=windows GOARCH=amd64 go test -c ./internal/mcp` and `./internal/wsmailbox` into isolated temp dir, cleaned) -> PASS
- Home Mac (`go test -count=1 ./internal/wstestutil -run '^Test(WindowsTestStaticGuards|TestwaitRatchet)$'`) -> PASS (`5.706s`, 0 new ratchet rows); `./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` -> PASS (`3.761s`)
- Home Mac (`go test -race -count=1` targeted `./internal/mcp` `9.935s`, targeted `./internal/wsmailbox` `4.176s`, full `go test -count=1 ./internal/wsmailbox` `35.666s`) -> PASS (0 fail, 0 skip, 0 warnings)
- Remote `wsl-build` (Linux, `umask 0022`): `go vet` (`linux` + `windows`), static guards (`6.466s`, `0.904s`), targeted `-race` `./internal/mcp` (`1.615s`), targeted `-race` `./internal/wsmailbox` (`3.759s`), full `go test -count=1 ./internal/wsmailbox` (`35.213s`) -> PASS (0 fail, 0 skip, 0 warnings)
- PII scan across `a91f6304b48b..bb7eb7221dd7` -> PASS (0 hits outside Go module path)
- Full 4-lens `:large` independent pre-review over `a91f6304b48b4ce974d3cc85d8b47662971d05cc..bb7eb7221dd74c5bb384abb0ac9f988b960ad465`: Round 1 all 4 lenses CLEAN (`correctness`: clean, `fit`: clean, `performance`: clean, `test`: clean with 2 minor observations only; 0 Critical, 0 Important, zero escalation signals).
- Native Windows runtime confirmation (`TestFSReadShortPathWindowsLinkedWorktreeMetadata` and `go test -tags=heavy,browser -count=1 ./internal/wsmailbox`) deferred to post-push Office PC `C0000146` / GHA `windows-latest` CI Run 3 per ticket release-gate verification boundary.

#### Decisions

- Kept `fsReadSamePathOrShort` untouched and factored pure OS-independent `fsReadShortWorktreesParent` + `linkedIgnoreWith` so non-Windows hosts exercise the real `fsReadShortPathSame` proof via the injected `shortProbe` test seam without weakening production non-Windows fail-closed behavior (`89d51ef43f`).
- Retained the two optional `r1-review-test` minor suggestions (`isDir: false` on both sides in `TestFSReadShortWorktreesParent` and a positive relative `gitdir` pointer case in `TestFSReadLinkedIgnoreShortWorktreesParent`) unpatched to avoid unnecessary churn before `release/0.57.3` cherry-pick.
