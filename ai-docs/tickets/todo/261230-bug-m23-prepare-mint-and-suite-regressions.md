---
title: M23 풀스위트 5건 회귀 수정 (prepare 오프모드 프로브·골든·감사 지연 FD 테스트)
---

# Fix M23 Full-Suite Regressions (Prepare Off-Mode Probe, Prepare Goldens, and Audit Lazy-FD Tests)

## Background

During the M23 immediate review sweep closing full-suite run on `develop` (after autonomous round 1 fixed `TestKeyedCallReadsKeyAndConfigAtMostOnce` in `792cb66587b7`), the remaining 6 shards were certified clean of additional source regressions and exactly 5 deterministic failures remained on `3171cdf31e2c`:

1. **Production regression (`TestSessionAccessIdentityMintKeepsStoreOnlyBehavior`):** `confirmPrepareClaim` (`agents-plugin-tool/internal/mcp/prepare_confirmation.go`) reads source harness, connection descriptor, and workflow mode (`playbookHarness`, `connectionDescriptorWithError`, `workflowMode`) *before* returning early when `prepare.mode != enforce`. Those reads invoke `hostedSessionKey()`, latching `source.hostedKey` via `sync.Once` (`hosted="autograph-tavern-uneasy"`), violating the store-only identity-mint contract (`agents-plugin-tool/internal/mcp/session_context.go`). In addition, `prepareMode` calls `resolvePrepareMode` -> `getOverride`, which redirects the pending child to `pending.configParent` (`agents-plugin-tool/internal/mcp/session_auth.go`) and resolves config scopes via `wsconfig/resolver.go`. The fix is strictly stronger than relaxing the regression test: when `prepare.mode == off`, there must be zero behavior change, with `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` remaining 100% unmodified and retaining `misses == 0`, `entries == +1`, `file_io_total == 0`, and `hostedKey == ""`. Add explicit confirmation gating so `MintIdentity` performs a truly store-only insert when confirmation is false, and only `worktree.acquire` enables confirmation when its already-resolved mode is `enforce`; on other mint entry points, move source metadata reads after the `configured != enforce` check so off-mode mint never latches `hostedKey` or freezes `workflowMode`.
2. **Stale `prepare` tool golden (`TestToolsGoldenParity`):** `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` lags the generated `prepare` tool description in `toolsot/01_core.d.ts` / `tools_generated.go` (no return-type or schema change).
3. **Stale `prepare` return-shape detail baseline (`TestDocReturnShapePreservesExistingSurfaces`):** `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` lags the two `prepare` detail hashes (JSON and text) while its return type (`Record<string, unknown>`) is unchanged.
4. **Stale lazy-FD audit test (`TestAuditSearchRawDefaultNeverOpensThousandsOfArchives`):** Diet #1 (`212951bd28cc`) switched resident RAW segment readers in `agents-plugin-tool/internal/wsauditstore/ring_readers.go` to lazy borrow on first decode, so the first default RAW query after reopen borrows up to 1 selected resident RAW reader while keeping all 2,000 cold archives unopened; the existing dashboard test asserts 0 total opens on the first query.
5. **Stale lazy-FD live-tail audit test (`TestAuditEventsArchiveFlagLiveTail`):** Same Diet #1 lazy resident borrow behavior on the first live-tail query (`archive=0`/`false`) after reopen.

Release `v0.57.2` is unaffected (both introducing merges landed on `develop` after the `release/0.57.2` cut).

## Decisions

- **(10557) Single consolidated T0 bug ticket for all 5 M23 closing-suite regressions.** Combine the `prepare_confirmation` production fix, the 2 `prepare` golden fixture refreshes, and the 2 Diet #1 lazy-FD dashboard test alignments into one T0 bug ticket after the 6-shard sweep scan confirmed zero other source regressions. Rejected: splitting into separate tickets or patching before finishing the 6-shard scan.
- **(10612) Confirmed, refined per Owner's zero-off-mode-change directive under active rubber-stamp ON.** Keep `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` (`agents-plugin-tool/internal/mcp/session_mint_access_test.go`) 100% unmodified (`misses == 0`, `entries == +1`, `file_io_total == 0`, `hostedKey == ""`). Add explicit confirmation gating (`confirmPrepare bool` on `sessionAccess` in `agents-plugin-tool/internal/mcp/session_context.go`, and explicit `confirm bool` on `mintSessionCwdWithPrepare` in `session_auth.go`/`session_layout.go` instead of overloading `clone`) so `MintIdentity` performs a truly store-only insert when `confirmPrepare == false`; at its sole production caller `worktree.acquire` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:402`), set `confirmPrepare: true` only when the caller's already-resolved `prepare.mode` (memoized in `s.codeCatalog.prepareModes` by `prepareGate`) is `enforce` (valid because a fresh key has no own override, `repo` scope is forbidden at `wsconfig/scope.go:508`, and `project` config is clone-shared at `wsstate/clone_dir.go:19-39`). Add unit coverage for `worktree.acquire` under `enforce` (currently absent from `TestPrepareConfirmMintEntryPoints`). On the other mint entry points (login, manual, playbook render, `AgentKeyStore`), move `prepare_confirmation.go:50-52` (`playbookHarness`, `connectionDescriptor`, `workflowMode`) AFTER the `configured != enforce` check at `:71) so off-mode mint never latches `hostedKey` or freezes `workflowMode` early, while preserving parent session override inheritance (`TestPrepareConfirmMintInheritsConfigAtNewRoot`). Note why a one-time in-memory session/config mode check remains on non-`worktree.acquire` paths: `prepare.mode` supports per-session overrides (`session`/`project`/`global`, not `repo`). Rejected: relaxing `session_mint_access_test.go` to tolerate misses/entries/file I/O, reverting only `session_context.go:61` to `mintCwd` (trap: `mintCwd` still calls `confirmPrepareClaim`), dropping `worktree.acquire` confirmation under `enforce`, or bypassing cache metrics.
- **(10613) Confirmed.** Refresh `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` and `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` using only the official regeneration commands (`WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` and `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`) so only `prepare`'s description and its two detail hashes change; do NOT edit `toolsot/01_core.d.ts` or `tools_generated.go`.
- **(10614) Confirmed.** Preserve Diet #1's lazy-FD reader (`agents-plugin-tool/internal/wsauditstore/ring_readers.go`) and update `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go` (`TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail`) to assert the two-step invariant (first cold query `delta <= 1` with zero archive reads and `ArchivedOmitted == 2000`; second warm query `delta == 0`).
- **(10615) Confirmed.** Place all 5 certified M23 failures into a single T0 bug ticket `261230-bug-m23-prepare-mint-and-suite-regressions` with no Compat Ledger row; exclude unrelated flakes (`TestInsightsWatermarkRestartEmptyModifiedAndNoop`) and already-landed RTM #37 (`read_cache_io_test.go`).
- **(10616) Confirmed.** Promote `261230-bug-m23-prepare-mint-and-suite-regressions` locally to `ready/` (fact-grounding + Sage review) and hand off via RTM to Home Mac for execution and M23 closing-suite re-verification (including browser shards).

## Constraints

- **Compatibility (T0):** Strictly T0 vs `v0.57.1`. No MCP tool schema, return type, wire protocol, or SQLite persistence schema change; no Compat Ledger row required.
- **AhnLab V3 / hot-path I/O discipline:** When `prepare.mode == off`, identity-only session minting must have zero behavior change: `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` remains unmodified with `misses == 0`, `entries == +1`, `file_io_total == 0`, and `hostedKey == ""`. Only `worktree.acquire` under an already-resolved `prepare.mode == enforce` may enable explicit confirmation. Audit default/live-tail queries must never open cold archive files.
- **Failure #1 production/test files to touch:**
  - `agents-plugin-tool/internal/mcp/session_context.go`
  - `agents-plugin-tool/internal/mcp/session_auth.go`
  - `agents-plugin-tool/internal/mcp/session_layout.go` (clean `confirm bool` parameter)
  - `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
  - `agents-plugin-tool/internal/mcp/prepare_confirmation.go`
  - `agents-plugin-tool/internal/mcp/prepare_confirmation_test.go` (add `worktree.acquire` enforce test + off-mode non-latching verification)
- **DO NOT MODIFY guardrails:**
  - `agents-plugin-tool/internal/mcp/session_mint_access_test.go` (must pass 100% unmodified!)
  - `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`
  - `agents-plugin-tool/internal/mcp/tools_generated.go`
  - `agents-plugin-tool/internal/wsauditstore/ring_readers.go`
  - `agents-plugin-tool/internal/mcp/read_cache_io_test.go`
- **Failures #2/#3:** Keep `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` and `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` exact as before; regenerate only through the official commands and change only `prepare`'s description and two detail hashes.
- **Failures #4/#5:** Keep `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go` exact as before; preserve Diet #1 and update the two tests to assert first cold `delta <= 1` with zero archive reads and `ArchivedOmitted == 2000`, then second warm `delta == 0`.
- **Out of scope:**
  - `TestInsightsWatermarkRestartEmptyModifiedAndNoop` (known separate flake).
  - `read_cache_io_test.go` / RTM #37 (`792cb66587b7`, already landed).
  - Remote runner environment configuration (`wsagent` Node PATH, `rest` `.github` sync_dirs).
  - Reverting Diet #1 lazy resident readers (`wsauditstore/ring_readers.go`) or editing `toolsot/01_core.d.ts` / `tools_generated.go`.
- **Convention:** `ai-docs/manuals/testing.md`
- **Convention:** `ai-docs/manuals/release-compatibility.md`
- **Convention:** `ai-docs/manuals/performance.md`

## Phases

### Phase 1: Fix prepare identity-mint probe, refresh prepare goldens, and align lazy-FD audit tests

Scope (9 files):
- `agents-plugin-tool/internal/mcp/session_context.go`
- `agents-plugin-tool/internal/mcp/session_auth.go`
- `agents-plugin-tool/internal/mcp/session_layout.go`
- `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
- `agents-plugin-tool/internal/mcp/prepare_confirmation.go`
- `agents-plugin-tool/internal/mcp/prepare_confirmation_test.go`
- `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
- `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json`
- `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go`

Work items:
1. **Prepare confirmation off-mode & explicit identity-mint gating:** In `agents-plugin-tool/internal/mcp/session_context.go`, add `confirmPrepare bool` to `sessionAccess` and make `MintIdentity` perform a truly store-only insert when it is false. In `session_auth.go`/`session_layout.go`, pass an explicit `confirm bool` to `mintSessionCwdWithPrepare` rather than overloading `clone`. At `server_dispatch_git_worktree.go:402`, set `confirmPrepare: true` only for `worktree.acquire` calls whose already-resolved, memoized `prepare.mode` is `enforce`; cover this path in `prepare_confirmation_test.go`. On login, manual, playbook-render, and `AgentKeyStore` mint entry points, move `prepare_confirmation.go:50-52` source metadata reads below the `configured != enforce` check at `:71`, preserving parent session override inheritance. Keep `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` 100% unmodified and add off-mode non-latching verification; do not relax cache, I/O, or hosted-key assertions.
2. **Prepare golden regeneration:** Run `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` and `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`. Inspect the exact git diff to verify only the `prepare` wire description in `tools_golden.json` and the two `prepare` detail hashes in `return-shapes/baseline.json` changed, with zero changes to any other tool or return type.
3. **Audit lazy-FD dashboard tests:** Update `TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail` in `audit_archive_routes_test.go` so that after reopen + `WaitInventory`, the first cold default/live-tail query allows `file_io_open_file` delta `<= 1` (the single lazy resident RAW borrow) while asserting archive reader/read-site counters (`wsauditstore/counted_readers.go`) stay `0` and `ArchivedOmitted == 2000`, and an immediate second identical warm query asserts `file_io_open_file` delta `== 0`. Preserve all `archive=1`/`true` history-inclusion checks.
4. **Verification:**
   - Run targeted tests with `-count=1`: `go test -count=1 ./internal/mcp -run '^(TestSessionAccessIdentityMintKeepsStoreOnlyBehavior|TestToolsGoldenParity|TestDocReturnShapePreservesExistingSurfaces)$'` and `go test -count=1 ./internal/wsdashboard -run '^(TestAuditSearchRawDefaultNeverOpensThousandsOfArchives|TestAuditEventsArchiveFlagLiveTail)$'` plus the new `worktree.acquire` enforce and off-mode non-latching tests.
   - Run full untagged package suites: `go test ./internal/mcp` and `go test ./internal/wsdashboard` (and `TestWindowsTestStaticGuards`).
   - After promotion to `ready/`, hand off via RTM to Home Mac and re-run the M23 closing full-suite (including browser shards) to certify zero remaining deterministic failures.
