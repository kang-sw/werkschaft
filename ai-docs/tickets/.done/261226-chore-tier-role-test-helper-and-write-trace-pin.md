---
title: TierRole 테스트 변환 헬퍼 통합 및 숨김 implementer 쓰기 트레이스 회귀 테스트 추가
related:
  261210-chore-hide-deprecated-implementer-playbook-from-discovery: follow-up
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 519e65d2820f1129
sage-review-completeness-reviewed: 519e65d2820f1129
promoted: 2026-12-26
completed: 2026-12-26
---

# Unify TierRole test conversion helper and pin hidden implementer write-trace behavior

## Background

`261210-chore-hide-deprecated-implementer-playbook-from-discovery` (merged at `f4736fc204`) added `Hidden` to `TierRole` and established decision `(8645)`: writing tier routing omits hidden `implementer:medium` from ordinary writes while continuing to preserve and echo any pre-existing stored `implementer` overlay in `tierWriteTraceLines` (`agents-plugin-tool/internal/mcp/config_tier_routing.go:169-212`; stored node keys enumerated at `:184-189`, listed route tokens via `tierListedTokens` at `:190`, which omits hidden roles).

Post-merge audit identified two small test-hygiene gaps left over from `261210`:

1. **Missing write-path trace pin for `(8645)`:** `tier_routing_hidden_role_test.go` (`TestPackagedTierRolesHideOnlyImplementer` `:14`, `TestHiddenImplementerOmittedFromDashboardAndConfigListings` `:44`) verifies packaged roles, dashboard view and `config.list` behavior (and stored overlay preservation), but no test directly exercises `tierWriteTraceLines` / config write trace output to verify both sides of `(8645)` (group/default write omits `implementer:medium` when unstored, while a stored `implementer` overlay is still echoed in the write trace). `db3c1cd9d7` recorded this as a deferred Minor.
2. **Four hand-copied `PlaybookTierRole` → `TierRole` conversions in tests:** Canonical production conversion lives in `mcp.tierRolesFromDeclarations` (`agents-plugin-tool/internal/mcp/tier_routing.go:25-55`: per-role copy at `:38` of `Name`, `Parent`, normalized `Size`, cloned `Modes`, `Hidden`; synthetic decision role appended at `:40-53` unless declared), while four test sites copy fields by hand and already drop fields:
   - `agents-plugin-tool/internal/wsagent/supervisor_test.go:133-136` (`shippedTierRoleNodes`, `:127-138`; drops `Modes`, `Hidden`)
   - `agents-plugin-tool/internal/wsagent/agent_tier_routing_test.go:371-374` (`shippedRoutingHarness`, `:365-376`; drops `Modes`)
   - `agents-plugin-tool/internal/wsagent/agent_workflow_mode_shipped_test.go:26-49` (`shippedWorkflowModeRoles`, `:17-51`; duplicates all fields at `:29-35` plus the decision role separately at `:39-49`)
   - `agents-plugin-tool/internal/mcp/compaction_summary_test.go:83-88` (inside `TestCompactionSummaryStageLoadsSchemaAndRouting`; drops `Modes`, `Hidden`, and skips `NormalizedTier` on `Size`)
   Any future field added to `TierRole` will silently drop in these hand-copied test harnesses.

## Decisions

- (9100) Compatibility tier T0 (transparent): internal Go helper and unit tests only; no MCP schema, config, wire, or on-disk store changes. Source: `ai-docs/manuals/release-compatibility.md` (AGENTS.md `### Implementation Conventions` row for `agents-plugin-tool/internal/`).
- (9101) Place the shared conversion in `internal/wsagent` (new file `agents-plugin-tool/internal/wsagent/tier_roles.go`). Import graph (`go list`, 2026-12-26): `wsrsrc` → {`wsflowmode`, `wspackage`}; `wsconfig` → {`wsdirwatch`, `wsflowmode`, `wslockremote`, `wsracegroup`, `wsstate`} (no `wsrsrc`); `wsagent` → already imports `wsconfig`, `wsrsrc`, `wsflowmode`; `mcp` → already imports `wsagent`, `wsconfig`, `wsrsrc`, `wsflowmode`. `wsagent` therefore adds zero new import edges and is importable from both `internal/wsagent` tests (in-package) and `internal/mcp`. Rejected: hosting it in `wsconfig` (adds new edge `wsconfig` → `wsrsrc`) or `wsrsrc` (adds new edge `wsrsrc` → `wsconfig` and its store/lock deps); a new dedicated package adds a package for two functions while `wsagent` already owns tier-role constants (`CompactionSummaryRole`, `SupervisorTriageRole`/`SupervisorAlertRole`, `WebResearchTierRole`) and consumes `TierRoles`. Rejected: leaving per-test struct literals that drift whenever `TierRole` gains a field.
- (9102) Add write-path trace regression test coverage for `261210` decision `(8645)` in `internal/mcp` verifying that group/default tier writes omit hidden `implementer:medium` when absent from stored overrides, while a pre-existing stored `implementer` overlay is echoed in the write trace. Source: `261210` `(8645)` and its deferred Minor in `db3c1cd9d7`.
- (9103) Verification scope per Owner policy `(7569)=a`: run `go vet ./internal/mcp ./internal/wsagent` (the helper lives in `wsagent`, so no further shared package is touched) and targeted `go test -run '^(...)$'` over touched tests; no concurrency/lock changes, so skip `-race`.
- (9104) Helper API is two functions: `wsagent.TierRoleFromPlaybook(d wsrsrc.PlaybookTierRole) wsconfig.TierRole` (single role: `Name`, `Parent`, `NormalizedTier(Size)`, cloned `Modes`, `Hidden`) and `wsagent.TierRolesFromPlaybooks(declared []wsrsrc.PlaybookTierRole) []wsconfig.TierRole` (per-role conversion plus the synthetic decision role exactly as `tier_routing.go:40-53` does today). `supervisor_test.go`, `agent_tier_routing_test.go`, and `compaction_summary_test.go` use the single-role function so their role sets stay unchanged (no decision role added); `agent_workflow_mode_shipped_test.go` uses the full-slice function and derives `byName` from its result. Over: one full-slice function everywhere - reason: it would inject the decision role into fixtures that never had it.
- (9105) Retire `mcp.tierRolesFromDeclarations` (`tier_routing.go:25-55`): its callers `packagedTierRoles` (`tier_routing.go:22`) and `dashboardTierRoutingScopedView` path (`dashboard_tier_routing.go:243`) call `wsagent.TierRolesFromPlaybooks` directly, and `TestTierRolesFromDeclarationsCarriesModes` (`tier_routing_modes_test.go:19-68`, calls at `:26` and `:60`) moves to a new `agents-plugin-tool/internal/wsagent/tier_roles_test.go` (renamed to match `TierRolesFromPlaybooks`), with `Hidden` added to its declarations and want-literal so the Hidden carrier leg is pinned too. Over: keeping an `mcp` wrapper - reason: a pass-through wrapper is a second name for the same conversion; over leaving the test in `mcp` - reason: it would test a `wsagent` function from another package.
- (9106) Fixture drift in the three single-role sites is expected: `supervisor_test.go`, `agent_tier_routing_test.go`, and `compaction_summary_test.go` gain shipped `Modes` (e.g. `[vanilla, wsflow]` instead of the empty-defaults-to-`[wsflow]`), `Hidden`, and (compaction) normalized `Size`. If an assertion in those files shifts, update the expectation and name the shift in the commit `## AI Context`; never strip `Modes`/`Hidden` to keep the old result, since that defeats `(9104)`. "No runtime behavior change" applies to production code only.
- (9107) The `(9102)` test drives `config.tune` for `agent.tier_routing` through the non-reset path (`config_tier_routing.go:155-160`: `note(reset=false)` appends `tierWriteTraceLines`; `reset=true` emits only collision lines) and asserts on the `trace: implementer:` line prefix (present/absent), not on the resolved route text, because trace resolution depends on the session harness and bundle-first `TierContext` (`0bf7cae80a`).

## Constraints

- Compatibility: T0 transparent (no runtime behavior change; purely relocation of the production conversion with an identical body, test-hygiene consolidation, and regression test coverage).
- Package boundaries: do not introduce import cycles (`internal/wsagent` must not import `internal/mcp`); the helper adds no new import edge (see `(9101)`).
- Implementation manuals:
  - `ai-docs/manuals/testing.md` — deterministic tests, unified waits if any, Windows static guards.
  - `ai-docs/manuals/release-compatibility.md` — no runtime contract drift.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261210-chore-hide-deprecated-implementer-playbook-from-discovery (2026-12-10, Decisions): "(8645) The post-write trace (`tierWriteTraceLines` ...) keeps echoing stored node keys, including a stored `implementer` overlay: an echo of the user's own write is not discovery." — bearing: supports
- db3c1cd9d7 (2026-12-26, commit): "Deferred Minor: no write-trace test for decision (8645) (stored implementer overlay echoed post-write; group writes no longer trace implementer:medium)." — bearing: supports
- 08cf841411 (2026-12-26, commit): "Hidden is in-memory discovery metadata like Modes: wsrsrc.PlaybookMeta.TierHidden -> PlaybookTierRole.Hidden -> wsconfig.TierRole.Hidden -> tierNode.hidden -> TierNodeInfo.Hidden" — bearing: supports
- 08cf841411 (2026-12-26, commit): "Post-write trace (tierWriteTraceLines) deliberately still echoes stored implementer overlays (8645). roleRecommendedTier unchanged" — bearing: constrains
- 8b23eb161c (2026-12-26, commit): "the shipped-role harnesses hand-copy PlaybookTierRole into wsconfig.TierRole like mcp.tierRolesFromDeclarations; they now copy Hidden as they already copy Modes" — bearing: supports
- 0bf7cae80a (2026-12-24, commit): "config.resolve_agent and playbook.render must agree with the already-bundle-first agent..." (bundle-first TierContext for config traces) — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new wsagent/tier_roles.go and wsagent/tier_roles_test.go; mcp/tier_routing.go; mcp/dashboard_tier_routing.go; 4 test sites; mcp/tier_routing_modes_test.go; new or extended mcp write-trace test |
| scope.surface | cross-module | helper exported from internal/wsagent and consumed by internal/mcp; no MCP schema or wire change |
| scope.new_public_symbol | yes | wsagent.TierRoleFromPlaybook and wsagent.TierRolesFromPlaybooks (internal package exports) |
| scope.new_type_contract | no | reuses wsconfig.TierRole and wsrsrc.PlaybookTierRole unchanged |
| scope.test_surface | new-files | new wsagent/tier_roles_test.go receiving the moved conversion test; edits supervisor_test.go, agent_tier_routing_test.go, agent_workflow_mode_shipped_test.go, compaction_summary_test.go, tier_routing_modes_test.go; new write-trace test beside tier_routing_hidden_role_test.go or config_tier_routing_test.go |
| complexity.reuse_points | confirmed | tier_routing.go:25-55 body moves verbatim; tuneRouting/storedRouting helpers config_tier_routing_test.go:36-100; dashboardTierFixture dashboard_tier_routing_test.go:18-30; trace assertions pattern config_tier_routing_test.go:137-150 |
| complexity.side_effect_risk | low | production body relocated unchanged; test fixtures gain Modes/Hidden/normalized Size but every shipped modes block includes wsflow and Hidden affects only listings; drift handling fixed by 9106 |
| risk.correctness | low | conversion logic identical; fixture field additions verified by targeted runs of all touched tests |
| risk.fit | low | wsagent already imports wsconfig, wsrsrc, wsflowmode and mcp already imports wsagent per go list |
| risk.test | moderate | new write-trace test needs a fixture with a tier-hidden implementer under implement:*; roleRenderFixture tier_routing_test.go:48-56 builds a custom rsrc tree without one |
| risk.security_or_contract | low | T0 internal only; no config, store, schema or wire surface touched |

## Phases

### Phase 1: Unify PlaybookTierRole-to-TierRole helper across tests and pin hidden implementer write-trace behavior

1. **Shared `TierRole` conversion helper (`(9101)`, `(9104)`, `(9105)`):**
   - Add `agents-plugin-tool/internal/wsagent/tier_roles.go` with `TierRoleFromPlaybook` and `TierRolesFromPlaybooks`; move the body of `mcp.tierRolesFromDeclarations` (`internal/mcp/tier_routing.go:25-55`, including its Modes/Hidden carrier comment and the decision-role synthesis) unchanged into them.
   - Delete `mcp.tierRolesFromDeclarations`; switch `packagedTierRoles` (`tier_routing.go:22`) and `dashboard_tier_routing.go:243` to `wsagent.TierRolesFromPlaybooks`; move `TestTierRolesFromDeclarationsCarriesModes` (`tier_routing_modes_test.go:19-68`) into new `internal/wsagent/tier_roles_test.go`, renamed for `TierRolesFromPlaybooks`, adding `Hidden` to its declarations and expected roles (`(9105)`).
   - Apply `(9106)` to any fixture-expectation shift in the three single-role sites.
   - Replace the four hand-copied test conversions:
     - `agents-plugin-tool/internal/wsagent/supervisor_test.go:133-136` → `TierRoleFromPlaybook` per declaration.
     - `agents-plugin-tool/internal/wsagent/agent_tier_routing_test.go:371-374` → `TierRoleFromPlaybook` per declaration.
     - `agents-plugin-tool/internal/wsagent/agent_workflow_mode_shipped_test.go:26-49` → `TierRolesFromPlaybooks(declared)`, building `byName` from the result (keep the 35-declaration pin at `:23-25`).
     - `agents-plugin-tool/internal/mcp/compaction_summary_test.go:86` → `wsagent.TierRoleFromPlaybook(r)`.
   - Confirm afterwards that no `wsconfig.TierRole{Name: d.Role` / `Name: r.Role` hand-copy remains under `agents-plugin-tool/internal/` (empty search).
2. **Write-trace regression test for `(8645)` (`(9102)`):**
   - Add a focused test in `internal/mcp` (beside `tier_routing_hidden_role_test.go` or `config_tier_routing_test.go`) exercising the `config.tune` tier-routing write echo on the non-reset path (`(9107)`; `tierWriteTraceLines`, `config_tier_routing.go:155-160`, `:169-212`), asserting only the `trace: implementer:` line prefix. The fixture's rsrc tree must contain a `tier-hidden: true` `implementer` role under `implement:*` at `medium` (the shipped package rsrc as `dashboardTierFixture` uses, or a test tree extending `roleRenderFixture`'s `buildTestRsrcTree`, which currently has no implementer).
     - Group/default write with no stored `implementer` overlay (e.g. a node write on `implement`) yields no `trace: implementer:` line.
     - Write when a stored `implementer` overlay exists keeps the overlay in the stored value and echoes `trace: implementer:<size> ...` lines in the write trace.
3. **Verification (`(9103)`):**
   - From `agents-plugin-tool/`: `go vet ./internal/mcp ./internal/wsagent`.
   - Targeted `go test -run '^(...)$'` (no `-race`) covering: every test using `shippedTierRoleNodes` / `shippedRoutingHarness` (`supervisor_test.go`, `agent_tier_routing_test.go`), `TestAgentTiersShippedRolesWorkflowModeToggles`, `TestCompactionSummaryStageLoadsSchemaAndRouting`, the moved `wsagent` conversion test, `TestPackagedTierRolesHideOnlyImplementer`, `TestHiddenImplementerOmittedFromDashboardAndConfigListings`, and the new write-trace test.

### Result (f5064c3d71) - 2026-12-26

Landed `wsagent.TierRoleFromPlaybook`/`TierRolesFromPlaybooks` (`internal/wsagent/tier_roles.go`), retired `mcp.tierRolesFromDeclarations`, moved its test to `wsagent/tier_roles_test.go` (now with `Hidden`), switched the four hand-copied test conversions to the helper, and added `TestConfigTuneWriteTraceHiddenImplementer` pinning (8645). No assertion shifted under (9106).

Verification: `go vet ./internal/mcp ./internal/wsagent` clean; targeted `-run` for Tier/Supervisor/WorkflowMode/Shipped (wsagent) and Tier/Compaction (mcp) pass; hand-copy grep empty. Lite review clean (range 158811aa7c..f5064c3d71).
