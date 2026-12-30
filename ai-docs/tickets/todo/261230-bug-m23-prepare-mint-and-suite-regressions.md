---
title: M23 풀스위트 5건 회귀 수정 (prepare 오프모드 프로브·골든·감사 지연 FD 테스트)
---

# Fix M23 Full-Suite Regressions (Prepare Off-Mode Probe, Prepare Goldens, and Audit Lazy-FD Tests)

## Background

During the M23 immediate review sweep closing full-suite run on `develop` (after autonomous round 1 fixed `TestKeyedCallReadsKeyAndConfigAtMostOnce` in `792cb66587b7`), the remaining 6 shards were certified clean of additional source regressions and exactly 5 deterministic failures remained on `3171cdf31e2c`:

1. **Production regression (`TestSessionAccessIdentityMintKeepsStoreOnlyBehavior`):** `confirmPrepareClaim` (`agents-plugin-tool/internal/mcp/prepare_confirmation.go`) reads source harness, connection descriptor, and workflow mode (`playbookHarness`, `connectionDescriptorWithError`, `workflowMode`) *before* returning early when `prepare.mode != enforce`. Those reads invoke `hostedSessionKey()`, latching `source.hostedKey` via `sync.Once` (`hosted="autograph-tavern-uneasy"`), violating the store-only identity-mint contract (`agents-plugin-tool/internal/mcp/session_context.go`). In addition, `prepareMode` calls `resolvePrepareMode` -> `getOverride`, which redirects the pending child to `pending.configParent` (`agents-plugin-tool/internal/mcp/session_auth.go`) and resolves config scopes via `wsconfig/resolver.go`.
2. **Stale `prepare` tool golden (`TestToolsGoldenParity`):** `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` lags the generated `prepare` tool description in `toolsot/01_core.d.ts` / `tools_generated.go` (no return-type or schema change).
3. **Stale `prepare` return-shape detail baseline (`TestDocReturnShapePreservesExistingSurfaces`):** `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` lags the two `prepare` detail hashes (JSON and text) while its return type (`Record<string, unknown>`) is unchanged.
4. **Stale lazy-FD audit test (`TestAuditSearchRawDefaultNeverOpensThousandsOfArchives`):** Diet #1 (`212951bd28cc`) switched resident RAW segment readers in `agents-plugin-tool/internal/wsauditstore/ring_readers.go` to lazy borrow on first decode, so the first default RAW query after reopen borrows up to 1 selected resident RAW reader while keeping all 2,000 cold archives unopened; the existing dashboard test asserts 0 total opens on the first query.
5. **Stale lazy-FD live-tail audit test (`TestAuditEventsArchiveFlagLiveTail`):** Same Diet #1 lazy resident borrow behavior on the first live-tail query (`archive=0`/`false`) after reopen.

Release `v0.57.2` is unaffected (both introducing merges landed on `develop` after the `release/0.57.2` cut).

## Decisions

- **(10557) Single consolidated T0 bug ticket for all 5 M23 closing-suite regressions.** Combine the `prepare_confirmation` production fix, the 2 `prepare` golden fixture refreshes, and the 2 Diet #1 lazy-FD dashboard test alignments into one T0 bug ticket after the 6-shard sweep scan confirmed zero other source regressions. Rejected: splitting into separate tickets or patching before finishing the 6-shard scan.

## Open Decision Queue

Last ID: (10616)

- (10612) [open] [technical] Move source metadata reads (`playbookHarness`, `connectionDescriptor`, `workflowMode`) below the `configured != enforce` gate in `confirmPrepareClaim` and make them non-latching/side-effect-free on `source` even in `enforce` mode, while preserving real parent-override inheritance (`getOverride` via `pending.configParent`), keeping `file_io_total == 0` strict (fixing config snapshot caching if `resolver.Get` triggers disk I/O in `mode=off`), and updating `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` to permit the single cold parent-override lookup (`misses <= 1`, `entries <= 2`) while strictly asserting `hosted == ""` and zero uncached disk I/O — over suppressing identity-cache accounting or adding a cross-process DB override-index schema column (T2+ complexity) solely for a cold unit-test parent lookup.
- (10613) [open] [technical] Regenerate `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` and `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` using the official `WS_REGEN_TOOLS_GOLDEN=1` and `WS_REGEN_RETURN_SHAPE_BASELINE=1` test generators, verifying the diff changes only the `prepare` wire description and the two `prepare` detail hashes with `toolsot/01_core.d.ts` and `tools_generated.go` untouched — over gating `tools()` catalog output by `prepare.mode`, which contradicts `server_schemas.go` unconditional cloning and `prepareListed` listing projection.
- (10614) [open] [technical] Keep Diet #1's lazy resident RAW segment reader borrow (`wsauditstore/ring_readers.go`) intact and update `TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail` (`agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go`) to assert the two-step invariant after reopen + `WaitInventory`: first cold default/live-tail query `file_io_open_file` delta `<= 1` with archive reader/read-site counters (`wsauditstore/counted_readers.go`) strictly `0` (and `ArchivedOmitted == 2000`), followed by an identical warm second query with `file_io_open_file` delta `== 0` — over reverting Diet #1's lazy resident borrow or weakening the zero cold-archive open check.
- (10615) [open] [announced] Place this work in a single T0 bug ticket `261230-bug-m23-prepare-mint-and-suite-regressions` with no Compat Ledger row (T0 internal fix and test/fixture alignment, zero wire/store/schema change), explicitly excluding the unrelated `TestInsightsWatermarkRestartEmptyModifiedAndNoop` flake, already-landed `read_cache_io_test.go` (`792cb66587b7`), and remote-runner environment setup (`wsagent` Node PATH / `rest` `.github` sync_dirs) — per confirmed `(10557)=a` and `ai-docs/manuals/release-compatibility.md`.
- (10616) [open] [policy] Promote `261230-bug-m23-prepare-mint-and-suite-regressions` locally to `ready/` (fact-grounding + Sage review) and hand off via RTM to unblock the M23 closing full-suite run?
  - Context: All 5 deterministic failures are isolated to 5 files with zero wire/schema compatibility impact; M23 closing suite cannot stamp green until these 5 failures land on `develop`.
  - (a) (Recommended) Promote locally to `ready/` and hand off via RTM for immediate execution.
  - (b) Park in `todo/` backlog for now.

## Constraints

- **Compatibility (T0):** Strictly T0 vs `v0.57.1`. No MCP tool schema, return type, wire protocol, or SQLite persistence schema change; no Compat Ledger row required.
- **AhnLab V3 / hot-path I/O discipline:** Identity-only session minting in `mode=off` must not introduce uncached disk file I/O (`file_io_total` delta remains 0) or latch `source.hostedKey`, and audit default/live-tail queries must never open cold archive files.
- **Out of scope:**
  - `TestInsightsWatermarkRestartEmptyModifiedAndNoop` (known separate flake).
  - `TestKeyedCallReadsKeyAndConfigAtMostOnce` in `read_cache_io_test.go` (already fixed and landed in `792cb66587b7`).
  - Remote runner environment configuration (`wsagent` Node PATH, `rest` `.github` sync_dirs).
  - Reverting Diet #1 lazy resident readers (`wsauditstore/ring_readers.go`) or editing `toolsot/01_core.d.ts` / `tools_generated.go`.
- **Convention:** `ai-docs/manuals/testing.md`
- **Convention:** `ai-docs/manuals/release-compatibility.md`
- **Convention:** `ai-docs/manuals/performance.md`

## Phases

### Phase 1: Fix prepare identity-mint probe, refresh prepare goldens, and align lazy-FD audit tests

Scope (5 files):
- `agents-plugin-tool/internal/mcp/prepare_confirmation.go`
- `agents-plugin-tool/internal/mcp/session_mint_access_test.go`
- `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
- `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json`
- `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go`

Work items:
1. **Prepare confirmation off-mode & side-effect-free source probe:** In `confirmPrepareClaim` (`prepare_confirmation.go`), move source harness, connection descriptor, and workflow mode reads below the `configured != enforce` early return, and ensure even the `enforce` path reads `source` metadata without latching `source.hostedKey` or `source.workflowMode` (preserving the store-only identity-mint contract in `session_context.go`). Verify empirically whether `resolver.Get` incurs any `file_io_total` delta during `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior`; keep `file_io_total == 0` strict (fixing config snapshot caching if needed). Update `session_mint_access_test.go` per settled `(10612)` and add regression coverage confirming both `mode=off` (no hosted latch, no extra file I/O) and `mode=enforce` (no source hosted/workflow latch, parent override inheritance preserved).
2. **Prepare golden regeneration:** Run `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` and `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`. Inspect the exact git diff to verify only the `prepare` wire description in `tools_golden.json` and the two `prepare` detail hashes in `return-shapes/baseline.json` changed, with zero changes to any other tool or return type.
3. **Audit lazy-FD dashboard tests:** Update `TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail` in `audit_archive_routes_test.go` so that after reopen + `WaitInventory`, the first cold default/live-tail query allows `file_io_open_file` delta `<= 1` (the single lazy resident RAW borrow) while asserting archive reader/read-site counters (`wsauditstore/counted_readers.go`) stay `0` and `ArchivedOmitted == 2000`, and an immediate second identical warm query asserts `file_io_open_file` delta `== 0`. Preserve all `archive=1`/`true` history-inclusion checks.
4. **Verification:**
   - Run targeted tests with `-count=1`: `go test -count=1 ./internal/mcp -run '^(TestSessionAccessIdentityMintKeepsStoreOnlyBehavior|TestToolsGoldenParity|TestDocReturnShapePreservesExistingSurfaces)$'` and `go test -count=1 ./internal/wsdashboard -run '^(TestAuditSearchRawDefaultNeverOpensThousandsOfArchives|TestAuditEventsArchiveFlagLiveTail)$'` plus any new `enforce`-mode non-latching test.
   - Run full untagged package suites: `go test ./internal/mcp` and `go test ./internal/wsdashboard` (and `TestWindowsTestStaticGuards`).
   - After merge to `develop`, re-run the M23 closing full-suite (including browser shards) to certify zero remaining deterministic failures.
