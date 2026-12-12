# Plan: Fix Sweep #136 Re-review Findings S136-C1, S136-C2, and S136-T3

## Source Findings
- Findings artifact: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/b844aebc-01-findings.md`
- Finding IDs: `S136-C1`, `S136-C2`, `S136-T3` (all introduced by `49090a63e9` / `aecd595582`)
- Followup IDs (for lead resolution): `presoak-eldest-landowner`, `cushy-roaming-alto`, `wielder-coherent-thinning`

## Exact Issues & Required Fixes

### 1. S136-C1 — `agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go:173-182`
- **Bug:** The single-link fast return (`nlink == 1`) skips fresh `os.Stat` checks of native credential bases. If a native credential base is created or replaced as a symlink to an external ordinary file X after `CheckPath` warmed up `denySet.identities`, opening X by its own name has `nlink == 1`, passes `EvalSymlinks`/`DeniesName`/`SameFile`, and slips past the guard.
- **Required Fix:**
  - Perform a fresh native-base `os.Stat` refresh **once per operation** (lazily on first `CheckOpened` in the operation — O(bases) total, e.g. ~20 stats ONCE for the entire `fs.grep`/`fs.glob` operation, NOT per file!), caching the fresh base `os.FileInfo` list on `ProviderCredentialProtection` for that operation.
  - Check EVERY opened file/directory handle (including `nlink == 1`) against that fresh once-per-operation base identity list via `os.SameFile` (zero extra `os.Stat` syscalls per file after the single initial refresh!).
  - Keep existing `fs.read` freshness (each `fs.read` constructs a fresh guard/operation, so it performs 1 fresh post-open base stat pass).
  - Add a regression test (`TestProviderCredentialNativeSymlinkCreatedAfterWarmup` or similar) that warms up the guard with `CheckPath`, then creates a native credential base as a symlink pointing to an ordinary external file X, and proves `CheckOpened` on X denies access even though X has `nlink == 1`.

### 2. S136-C2 — `agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go:184-207`
- **Bug:** Every directory handle checked in `fs.grep`/`fs.glob` bypassed the regular-file fast path and consumed one budget unit per native base (~20 units per walked directory), exhausting the 4096-unit budget after only ~200 ordinary directories with zero hardlinks! Worse, budget exhaustion returned the same protected-path error as a real credential, causing `fsWalk` (`server_fs.go:838-844`) to silently skip all remaining subtrees and `fs.glob` (`server_fs.go:1104-1107`) to silently drop matches while reporting `truncated: false` with no `scan_stopped`.
- **Required Fix:**
  - Because native base `os.Stat` is now refreshed ONCE per operation (fix #1 above), checking an ordinary directory (or file) against the cached base identities is a pure in-memory `os.SameFile` check consuming **ZERO** directory-walk budget and **ZERO** extra syscalls!
  - Even for hardlinked/uncountable-link candidates that require scanning inside native credential directories (`scanNativeCredentialDirectory`), perform that credential-directory identity scan **ONCE per operation** (caching the scanned credential file identities on the guard, bounded by the 4096-entry cap on the credential directories themselves — NOT re-walking credential dirs per candidate file or per workspace directory!).
  - If the credential-directory scan actually hits its 4096-entry cap (meaning a huge native credential directory couldn't be completely enumerated), distinguish budget exhaustion from a real protected-path denial with a dedicated sentinel error (or explicit scan-stop/error propagation in `server_fs.go` `fsWalk` / `fs.glob` / `CheckOpened` callers — check how `server_fs.go:830-853` and `1100-1115` handle errors vs protected-path skips!) so ordinary workspace subtrees are NEVER silently skipped with `truncated: false`!
  - Add a regression test:
    1. Walking/searching a tree with **250+ subdirectories** (exceeding `floor(4096 / ~20)`) with a shared guard succeeds completely, finds files in the 250th+ directory, and does NOT trigger budget exhaustion or silently skip subtrees.
    2. Actual credential-directory budget exhaustion (when a native credential dir has >cap entries and a hardlinked candidate triggers scanning) is distinguishable from a normal protected-path denial and does NOT silently return `truncated: false` / dropped matches in `fs.grep`/`fs.glob`.

### 3. S136-T3 — `agents-plugin-tool/internal/wsdashboard/fs_native_identity_test.go:205-215`
- **Bug:** `TestProviderCredentialNativeSingleLinkRename` renames a file while holding an `os.Open` handle open. On native Windows, Go's `os.Open` omits `FILE_SHARE_DELETE`, so `os.Rename` fails with a sharing violation before any assertion runs, breaking Windows `wsdashboard` CI shards.
- **Required Fix:**
  - Make `TestProviderCredentialNativeSingleLinkRename` Windows-safe: either open with `FILE_SHARE_DELETE` on Windows via a tiny `_windows_test.go` helper, OR cleanly skip the open-handle-rename subtest on `runtime.GOOS == "windows"` with a clear reason (`t.Skip("Windows os.Open omits FILE_SHARE_DELETE; open handle cannot be renamed")`) while keeping all other tests running on Windows.

## Performance Constraint
- Preserve `S136-P1` win: searching 64+ ordinary files (and 250+ directories) must do **at most O(bases)** native-base stats TOTAL for the entire operation (i.e. 1 pass of ~20 stats, NOT O(N × bases) = 1,536 stats, and 0 per-file/per-dir growth as N increases!). Update the multi-file stat-count regression test to assert O(bases) constant stat count independent of N (e.g. compare N=10 vs N=64 and assert identical stat count!).

## Verification
- Read `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` before editing.
- Run `go vet ./internal/wsdashboard/... ./internal/mcp/...` and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/mcp/...`.
- Run targeted `-race` tests on `./internal/wsdashboard` and `./internal/mcp` covering all native credential, symlink-after-warmup, 250+ directory walk, 64-file O(1)-per-file stat count, hardlink, budget exhaustion, `fs.read`, `fs.grep`, and `fs.glob` cases.
- Commit on `impl/develop/fix-s136-c1-c2-t3-cred-guard` with `## AI Context` and return report.
