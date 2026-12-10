# Fix Windows `TestPermissionStoreRoundTrip` Replace Race + `wsagent` GHA Shard Timeout & 4-Way Split

Read `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` before editing Go code/tests.

## Scope (2 surgical fixes, cleanly cherry-pickable onto `release/0.55.6`)

### 1. Windows `permission_store.go` / `TestPermissionStoreRoundTrip` Concurrent Replace `ENOENT`
- Observed on native Windows (`wsagent 0 2`):
  `agents-plugin-tool/internal/wsagent/permission_store_test.go:88`:
  `open ...\TestPermissionStoreRoundTrip...\001\permission.json: The system cannot find the file specified.`
- Inspect `agents-plugin-tool/internal/wsagent/permission_store.go` and `permission_store_test.go:1-130`, plus existing repo-wide Windows atomic file-replace helpers (e.g. `wsatomic` or `replaceFile` in `internal/`).
- Root cause: On Windows, `os.Remove` + `os.Rename` leaves a brief window where concurrent readers hit `ENOENT` (or `os.Rename` / `MoveFileExW` sharing violation).
- Fix cleanly following the repo's canonical atomic replace / Windows transient retry pattern (e.g., use `wsatomic.WriteFile` / `MoveFileExW(MOVEFILE_REPLACE_EXISTING)` without deleting destination first, or bounded Windows transient retry on read/replace — check what `internal/wsagent` or `internal/wsfs` already uses!). Keep zero cross-version format change (T0).

### 2. GHA `windows-latest` `wsagent` Shard Resilience (`ws-mcp-ci.yml` + `ci-test-shard.sh`)
- Observed on GHA run `48660456101`: `windows-latest, wsagent-1` passed in 6m18s, while `windows-latest, wsagent-0` hit `timeout-minutes: 25` (+5m cancel grace = 30m00s) and GitHub Actions dropped its log (HTTP 404). Because `ci-test-shard.sh` runs 13 batches of `wsagent` with `-timeout 20m` per batch, any single slow/hung batch exceeds the 25m job cap before Go's own `-timeout` can dump goroutine stack traces!
- Inspect `.github/workflows/ws-mcp-ci.yml` and `agents-plugin-tool/scripts/ci-test-shard.sh` (and any CI workflow tests in the repo that assert matrix shard names/counts!).
  - **CRITICAL:** Check with `rg` for any test asserting `wsagent-0` / `wsagent-1` / `ws-mcp-ci.yml` shard counts before changing matrix shard counts!
  - Lower the sharded per-batch `-timeout` in `ci-test-shard.sh` (e.g. from `20m` to `10m` for sharded multi-batch runs, keeping unsharded runs at `20m` if appropriate) so Go ALWAYS dumps a goroutine stack trace and exits cleanly well before GitHub Actions' `timeout-minutes: 25` kills the job and loses logs.
  - If all CI workflow tests allow (or are updated cleanly alongside), split Windows `wsagent` from 2 shards (`wsagent 0 2`, `wsagent 1 2`) into 4 shards (`wsagent 0 4` .. `wsagent 3 4`, matching `mcp` and `wsdashboard`) — check `ws-mcp-ci.yml` verdict/matrix tests carefully!

## Verification
Run inside `/Users/kang-sw/.ws-worktrees/devenv/astonish-spray-bonehead/agents-plugin-tool`:
1. `GOOS=windows go vet ./internal/wsagent`
2. `go test -race -count=10 -run TestPermissionStore ./internal/wsagent`
3. Any repo test checking `.github/workflows/ws-mcp-ci.yml` or `ci-test-shard.sh` (search with `rg 'ci-test-shard|ws-mcp-ci|wsagent-0'` and run all matching tests!).
4. `bash -n scripts/ci-test-shard.sh`
5. Commit cleanly on `impl/develop/fix-0556-win-permission-store-and-shard-timeout` via `ws/git.commit` with `## AI Context`, delete this plan file before reporting, and verify clean `git status`. Do NOT merge or push.
