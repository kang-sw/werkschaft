---
title: M23 풀스위트 5건 회귀 수정 (prepare 오프모드 프로브·골든·감사 지연 FD 테스트)
related:
  261227-feat-ws-prepare-progressive-unlock-and-proactive-core: introduced the prepare confirmation claim and prepare description (landed)
  261229-refactor-daemon-darwin-watcher-mux-and-audit-read-fds: introduced the lazy resident audit readers (landed)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ad4368ca6ad7412d
sage-review-completeness-reviewed: ad4368ca6ad7412d
promoted: 2026-12-30
completed: 2026-12-30
---

# Fix M23 Full-Suite Regressions (Prepare Off-Mode Probe, Prepare Goldens, and Audit Lazy-FD Tests)

## Background

During the M23 immediate review sweep closing full-suite run on `develop` (after autonomous round 1 fixed `TestKeyedCallReadsKeyAndConfigAtMostOnce` in `792cb66587b7`), the remaining 6 shards were certified clean of additional source regressions and exactly 5 deterministic failures remained on `3171cdf31e2c`:

1. **Production regression (`TestSessionAccessIdentityMintKeepsStoreOnlyBehavior`):** `confirmPrepareClaim` (`agents-plugin-tool/internal/mcp/prepare_confirmation.go`) reads source harness, connection descriptor, and workflow mode (`playbookHarness`, `connectionDescriptor`, `workflowMode`) *before* returning early when `prepare.mode != enforce`. Those reads invoke `hostedSessionKey()`, latching `source.hostedKey` via `sync.Once`, violating the store-only identity-mint contract (`agents-plugin-tool/internal/mcp/session_context.go`). In addition, `prepareMode` calls `resolvePrepareMode` -> `getOverride`, which redirects the pending child to `pending.configParent` (`agents-plugin-tool/internal/mcp/session_auth.go`) and resolves config scopes via `wsconfig/resolver.go`. The fix is strictly stronger than relaxing the regression test: when `prepare.mode == off`, there must be zero behavior change, with `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` remaining 100% unmodified and retaining `misses == 0`, `entries == +1`, `file_io_total == 0`, and `hostedKey == ""`. Add explicit confirmation gating so `MintIdentity` performs a truly store-only insert when confirmation is false, and only `worktree.acquire` enables confirmation when its already-resolved mode is `enforce`; on other mint entry points, move source metadata reads after the `configured != enforce` check so an off-mode `confirmPrepareClaim` itself never latches `hostedKey` or freezes `workflowMode` (the bootstrap and mint modes of `resolveSession` already call `hostedSessionKey()` before minting; that pre-existing read stays).
2. **Stale `prepare` tool golden (`TestToolsGoldenParity`):** `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` lags the generated `prepare` tool description in `toolsot/01_core.d.ts` / `tools_generated.go` (no return-type or schema change).
3. **Stale `prepare` return-shape detail baseline (`TestDocReturnShapePreservesExistingSurfaces`):** `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` lags the two `prepare` detail hashes (JSON and text) while its return type (`Record<string, unknown>`) is unchanged.
4. **Stale lazy-FD audit test (`TestAuditSearchRawDefaultNeverOpensThousandsOfArchives`):** Diet #1 (`212951bd28cc`) switched resident RAW segment readers in `agents-plugin-tool/internal/wsauditstore/ring_readers.go` to lazy borrow on first decode, so the first default RAW query on the live store (fixture append + `Flush`, no reopen) opens 1 resident RAW reader while keeping all 2,000 cold archives unopened; the test's `!cold` iteration asserts 0 opens on that first query and fails. Measured `file_io_open_file` deltas: live first query +1, live second query 0, first and second query after reopen 0 (recovery reads through `read_file`, not `open_file`).
5. **Stale lazy-FD live-tail audit test (`TestAuditEventsArchiveFlagLiveTail`):** Same Diet #1 lazy resident borrow on the first live-tail query (`include_archived=0`); this test never reopens the store. Measured `file_io_open_file` deltas: `0` flag +1, then `false` flag 0.

Release `v0.57.2` is unaffected (both introducing merges landed on `develop` after the `release/0.57.2` cut).

## Decisions

- **(10557) Single consolidated T0 bug ticket for all 5 M23 closing-suite regressions.** Combine the `prepare_confirmation` production fix, the 2 `prepare` golden fixture refreshes, and the 2 Diet #1 lazy-FD dashboard test alignments into one T0 bug ticket after the 6-shard sweep scan confirmed zero other source regressions. Rejected: splitting into separate tickets or patching before finishing the 6-shard scan.
- **(10612) Confirmed, refined per Owner's zero-off-mode-change directive under active rubber-stamp ON.** Keep `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` (`agents-plugin-tool/internal/mcp/session_mint_access_test.go`) 100% unmodified (`misses == 0`, `entries == +1`, `file_io_total == 0`, `hostedKey == ""`). Add explicit confirmation gating (`confirmPrepare bool` on `sessionAccess` in `agents-plugin-tool/internal/mcp/session_context.go`, and explicit `confirm bool` on `mintSessionCwdWithPrepare` in `session_auth.go`/`session_layout.go` instead of overloading `clone`) so `MintIdentity` performs a truly store-only insert when `confirmPrepare == false`; at its sole production caller `worktree.acquire` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:402`), set `confirmPrepare: true` only when the caller's already-resolved `prepare.mode` (memoized in `s.codeCatalog.prepareModes` by `prepareGate`) is `enforce` (valid because a fresh key has no own override, `repo` scope is forbidden at `wsconfig/scope.go:508`, and `project` config is clone-shared at `wsstate/clone_dir.go:19-39`). Add unit coverage for `worktree.acquire` under `enforce` (currently absent from `TestPrepareConfirmMintEntryPoints`). On the other mint entry points (login, manual, playbook render, `AgentKeyStore`), move `prepare_confirmation.go:50-52` (`playbookHarness`, `connectionDescriptor`, `workflowMode`) AFTER the `configured != enforce` check at `:71` so off-mode mint never latches `hostedKey` or freezes `workflowMode` early, while preserving parent session override inheritance (`TestPrepareConfirmMintInheritsConfigAtNewRoot`). Note why a one-time in-memory session/config mode check remains on non-`worktree.acquire` paths: `prepare.mode` supports per-session overrides (`session`/`project`/`global`, not `repo`). Rejected: relaxing `session_mint_access_test.go` to tolerate misses/entries/file I/O, reverting only `session_context.go:61` to `mintCwd` (trap: `mintCwd` still calls `confirmPrepareClaim`), dropping `worktree.acquire` confirmation under `enforce`, or bypassing cache metrics.
- **(10613) Confirmed.** Refresh `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` and `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` using only the official regeneration commands (`WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` and `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`) so only `prepare`'s description and its two detail hashes change; do NOT edit `toolsot/01_core.d.ts` or `tools_generated.go`.
- **(10614) Confirmed.** Preserve Diet #1's lazy-FD reader (`agents-plugin-tool/internal/wsauditstore/ring_readers.go`) and update `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go` (`TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail`) to assert the two-step invariant (first cold query `delta <= 1` with zero archive reads and `ArchivedOmitted == 2000`; second warm query `delta == 0`).
- **(10615) Confirmed.** Place all 5 certified M23 failures into a single T0 bug ticket `261230-bug-m23-prepare-mint-and-suite-regressions` with no Compat Ledger row; exclude unrelated flakes (`TestInsightsWatermarkRestartEmptyModifiedAndNoop`) and already-landed RTM #37 (`read_cache_io_test.go`).
- **(10616) Confirmed.** Promote `261230-bug-m23-prepare-mint-and-suite-regressions` locally to `ready/` (fact-grounding + Sage review) and hand off via RTM to Home Mac for execution and M23 closing-suite re-verification (including browser shards).
- **(10661) [technical, auto-confirmed]** Include `agents-plugin-tool/internal/mcp/agent_keys.go` in scope: replacing the `clone bool` parameter of `mintSessionCwdWithPrepare`/`claimSessionWithPrepare` with `confirm bool` inverts its polarity, so `mintPlaybookChild` passes `true`, `mintLead` passes `!clone`, and `mintSessionCwd`/`claimSession` pass `true`. The positional clone-collision call in `TestPrepareClone` (`agents-plugin-tool/internal/mcp/prepare_grace_test.go`) flips from `true` to `false`, because it would otherwise compile and pass while no longer covering an unconfirmed clone claim. Clone leads keep their unconfirmed grace (`2c2d35d26a`). Rejected: a second bool beside `clone` - two parameters would encode one intention.
- **(10662) [technical, auto-confirmed]** Read (10612)'s off-mode non-latching goal as a property of `confirmPrepareClaim`, not of every mint: the bootstrap and mint modes of `resolveSession` already call `hostedSessionKey()` before minting, and `AgentKeyStore` passes a nil evaluator, so the reordered reads never run for it. The new off-mode test therefore asserts that a `sessionAccessMint` leaves the pending workflow mode unresolved, and covers `hostedKey == ""` only for the identity mint. Rejected: asserting `hostedKey == ""` after login or manual mint - it fails for hosted connections regardless of this fix.
- **(10663) [technical, auto-confirmed]** `worktree.acquire` reads the caller's mode the way `prepareGate` does: use the memo when its generation is current, else call `s.prepareMode(key)`. Rejected: treating a missing or stale memo as off - a cleared memo or a direct handler call would silently drop confirmation under `enforce`. When the config read fails, `resolvePrepareMode` returns off and the key is minted unconfirmed, as on every other mint entry point; state this in a code comment.
- **(10664) [technical, auto-confirmed]** Apply (10614)'s two-step invariant where the lazy borrow happens: `TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` runs both queries in its live and reopened iterations, and `TestAuditEventsArchiveFlagLiveTail` uses its existing `0` then `false` iterations as first and second query. `ArchivedOmitted == 2000` applies to the search test only. Archive reads are checked as a zero delta over `file_io_site:wsauditstore/counted_readers.go:` sites; the resident read is counted in `ring_index.go`. Rejected: adding a reopen to the live-tail test - the regression occurs without one.

## Constraints

- **Compatibility (T0):** Strictly T0 vs `v0.57.1`. No MCP tool schema, return type, wire protocol, or SQLite persistence schema change; no Compat Ledger row required.
- **AhnLab V3 / hot-path I/O discipline:** When `prepare.mode == off`, identity-only session minting must have zero behavior change: `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` remains unmodified with `misses == 0`, `entries == +1`, `file_io_total == 0`, and `hostedKey == ""`. Only `worktree.acquire` under an already-resolved `prepare.mode == enforce` may enable explicit confirmation. Audit default/live-tail queries must never open cold archive files.
- **Failure #1 production/test files to touch:**
  - `agents-plugin-tool/internal/mcp/session_context.go`
  - `agents-plugin-tool/internal/mcp/session_auth.go`
  - `agents-plugin-tool/internal/mcp/session_layout.go` (clean `confirm bool` parameter)
  - `agents-plugin-tool/internal/mcp/agent_keys.go` (two callers of the renamed parameter; clone grace preserved)
  - `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
  - `agents-plugin-tool/internal/mcp/prepare_confirmation.go`
  - `agents-plugin-tool/internal/mcp/prepare_confirmation_test.go` (add `worktree.acquire` enforce test + off-mode non-latching verification)
  - `agents-plugin-tool/internal/mcp/prepare_grace_test.go` (flip one positional argument only)
- **DO NOT MODIFY guardrails:**
  - `agents-plugin-tool/internal/mcp/session_mint_access_test.go` (must pass 100% unmodified!)
  - `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`
  - `agents-plugin-tool/internal/mcp/tools_generated.go`
  - `agents-plugin-tool/internal/wsauditstore/ring_readers.go`
  - `agents-plugin-tool/internal/mcp/read_cache_io_test.go`
- **Failures #2/#3:** Regenerate `agents-plugin-tool/internal/mcp/testdata/tools_golden.json` and `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` only through the official commands; the only permitted changes are `prepare`'s description line and its two detail hashes.
- **Failures #4/#5:** In `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go`, change only the two failing tests and preserve Diet #1: first query `delta <= 1` with zero archive reads (and `ArchivedOmitted == 2000` in the search test), then second warm query `delta == 0`.
- **Out of scope:**
  - `TestInsightsWatermarkRestartEmptyModifiedAndNoop` (known separate flake).
  - `read_cache_io_test.go` / RTM #37 (`792cb66587b7`, already landed).
  - Remote runner environment configuration (`wsagent` Node PATH, `rest` `.github` sync_dirs).
  - Reverting Diet #1 lazy resident readers (`wsauditstore/ring_readers.go`) or editing `toolsot/01_core.d.ts` / `tools_generated.go`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- edeb534a52 (2026-11-16, commit): "Keep the shared boundary but preserve that operation's exact existing work." — bearing: supports
- 1d8193158a (2026-12-30, commit): "Reuse effectivePrepareModeFor with a private pending identity/config view instead of duplicating mode policy" — bearing: constrains
- 2c2d35d26a (2026-12-30, commit): "Pass clone intention privately into the existing mint/key-lock/claim transaction, suppressing fresh confirmation only when INSERT wins." — bearing: constrains
- 212951bd28 (2026-12-30, commit): "Rejected eager recovery/rotation read opens, immediate close after every query, collection-scanning idle eviction, and moving unlink after detach." — bearing: supports
- 4a8be8af6e (2026-12-12, commit): "distinct Read methods separate retention, recovery, page inspection, and page decoding sites." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 11 files listed in Phase 1 |
| scope.surface | internal | unexported mint and claim functions in `internal/mcp`; the rest is test code and testdata |
| scope.new_public_symbol | no | `confirmPrepare` and `confirm` are unexported |
| scope.new_type_contract | no | one unexported field on `sessionAccess`; no wire or schema type |
| scope.test_surface | existing | `prepare_confirmation_test.go`, `prepare_grace_test.go`, `audit_archive_routes_test.go`, `session_mint_access_test.go` unmodified |
| complexity.reuse_points | confirmed | `prepareGate` memo read, `confirmPrepareClaim`, `worktreeFixture`, `assertPrepareConfirmed` |
| complexity.side_effect_risk | moderate | every session mint passes through `claimSessionWithPrepare` |
| risk.correctness | moderate | parameter polarity inverts across four callers and clone grace must survive |
| risk.fit | low | restores the store-only mint contract stated in `session_context.go` |
| risk.test | moderate | needs a new acquire-under-enforce test and process-wide I/O counter deltas |
| risk.security_or_contract | moderate | confirmation decides whether `enforce` locks tools for a fresh worktree key |

## Phases

### Phase 1: Fix prepare identity-mint probe, refresh prepare goldens, and align lazy-FD audit tests

Scope (11 files):
- `agents-plugin-tool/internal/mcp/session_context.go`
- `agents-plugin-tool/internal/mcp/session_auth.go`
- `agents-plugin-tool/internal/mcp/session_layout.go`
- `agents-plugin-tool/internal/mcp/agent_keys.go`
- `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
- `agents-plugin-tool/internal/mcp/prepare_confirmation.go`
- `agents-plugin-tool/internal/mcp/prepare_confirmation_test.go`
- `agents-plugin-tool/internal/mcp/prepare_grace_test.go`
- `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`
- `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json`
- `agents-plugin-tool/internal/wsdashboard/audit_archive_routes_test.go`

Run every `go test` command below from `agents-plugin-tool/`.

Work items:
1. **Prepare confirmation off-mode & explicit identity-mint gating:** In `agents-plugin-tool/internal/mcp/session_context.go`, add `confirmPrepare bool` to `sessionAccess` and make `MintIdentity` perform a truly store-only insert when it is false. In `session_auth.go`/`session_layout.go`, replace `clone bool` on `mintSessionCwdWithPrepare` and `claimSessionWithPrepare` with an explicit `confirm bool`, and update both `agent_keys.go` callers with inverted polarity so clone leads stay unconfirmed; flip the matching positional argument in `TestPrepareClone`. `TestPrepareClone` and `TestPrepareLegacyGraceCloneDispatch` must still pass. At `server_dispatch_git_worktree.go:402`, set `confirmPrepare: true` only for `worktree.acquire` calls whose already-resolved, memoized `prepare.mode` is `enforce`, resolving through `s.prepareMode(key)` when the memo is missing or stale, with a code comment stating that a failed config read mints unconfirmed; cover this path in `prepare_confirmation_test.go`. For the login, manual, and playbook-render mint entry points (`AgentKeyStore` passes a nil evaluator and skips these reads already), move `prepare_confirmation.go:50-52` source metadata reads below the `configured != enforce` check at `:71`, preserving parent session override inheritance. Keep `TestSessionAccessIdentityMintKeepsStoreOnlyBehavior` 100% unmodified and add an off-mode `sessionAccessMint` test asserting the pending workflow mode stays unresolved; do not relax cache, I/O, or hosted-key assertions.
2. **Prepare golden regeneration:** Run `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` and `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`. Inspect the exact git diff to verify only the `prepare` wire description in `tools_golden.json` and the two `prepare` detail hashes in `return-shapes/baseline.json` changed, with zero changes to any other tool or return type.
3. **Audit lazy-FD dashboard tests:** Update `TestAuditSearchRawDefaultNeverOpensThousandsOfArchives` and `TestAuditEventsArchiveFlagLiveTail` in `audit_archive_routes_test.go` so that the first default/live-tail query allows `file_io_open_file` delta `<= 1` (the single lazy resident RAW borrow) while the summed delta of `file_io_site:wsauditstore/counted_readers.go:` sites stays `0`, and the second warm query asserts `file_io_open_file` delta `== 0`. The search test runs both queries in its live and reopened (`WaitInventory`) iterations and keeps `ArchivedOmitted == 2000`; the live-tail test uses its existing `0` and `false` iterations as first and second query. Preserve all `include_archived=1`/`true` history-inclusion checks.
4. **Verification:**
   - Run targeted tests with `-count=1`: `go test -count=1 ./internal/mcp -run '^(TestSessionAccessIdentityMintKeepsStoreOnlyBehavior|TestToolsGoldenParity|TestDocReturnShapePreservesExistingSurfaces)$'` and `go test -count=1 ./internal/wsdashboard -run '^(TestAuditSearchRawDefaultNeverOpensThousandsOfArchives|TestAuditEventsArchiveFlagLiveTail)$'` plus `go test -count=1 ./internal/mcp -run '^TestPrepare(Confirm|Clone|LegacyGrace)'`, naming the new `worktree.acquire` enforce and off-mode non-latching tests with the `TestPrepareConfirm` prefix.
   - Run full untagged package suites: `go test ./internal/mcp` and `go test ./internal/wsdashboard` (and `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`).
   - Completion boundary: Phase 1 is complete when the targeted tests, both package suites, and the static guards pass. The M23 closing full suite is a separate review-sweep step after this phase lands: per (10616), Home Mac runs the ordered steps in `ai-docs/manuals/testing.md` `## Commands and lanes`, including all eight browser-lane shards, and any new failure found there is triaged by the sweep, not by reopening this phase.

### Result (d9edee4ee4) - 2026-12-30

- Identity-only mints skip prepare evaluation by default. Worktree acquisition uses the caller's generation-checked mode and resolves missing or stale entries. Only enforce requests confirmation. Clone leads retain grace. Other mints resolve inherited overrides before reading connection metadata. The unchanged store-only regression passed with zero cache hits or misses added, one new entry, zero counted file operations and no hosted key.
- On base `2c69a409dcf4`, Row 152 (`7bd939a25956`) had already refreshed `tools_golden.json` since the original failing snapshot. Golden parity and generated freshness passed on base. With lead approval, `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'` changed only four detail hashes, JSON and text for `prepare` and `session.open_card`. No return type, tool definition or schema changed. T0 internal bugfix, no compatibility ledger row.
- Focused identity, keyed-call, off-mode parity, confirmation, clone, legacy grace, documentation and audit tests passed. Six mint and clone tests passed under `-race`. Both static guards passed with no ratchet additions. Both packages' tests compiled for Linux and Windows amd64. Windows runtime counts were not measured.
- On Darwin arm64 and Linux amd64, first and second opens were 1/0 for live RAW search, 0/0 after reopen and 1/0 for live tail. Every query recorded zero archive reads and every search omitted 2,000 archives. Explicit history checks remain intact.
- Full untagged Linux `./internal/mcp` passed (3,966 passed, 13 skipped). Darwin `./internal/wsdashboard` passed 4,855 of 4,856 non-skipped tests, with 8 skips. The sole failure, `TestFSLocalOutsidePathsAndSymlinks` at `fs_local_test.go:77`, also failed with all nine changed Go files overlaid from `2c69a409dcf4`. It expects HTTP 200 for outside HTML where Row 152's `TestOutsideParityHTMLFileTabAndSVG` requires a scoped 302. The lead assigned that base failure separately. Both remote jobs emitted one SSH transport warning each, two total. No test or compiler warnings.
- Full independent large correctness, fit, test and performance reviews cleared `2c69a409dcf4..d9edee4ee463` with clean receipts. Fit noted a minor opportunity to share the generation-aware memo lookup. The post-landing M23 sweep, including the eight browser shards, remains separate.
