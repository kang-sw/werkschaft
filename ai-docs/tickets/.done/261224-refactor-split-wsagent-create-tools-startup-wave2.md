---
title: "internal/wsagent 대형 Go 파일 3종(runner_create·agent_tools·runner_startup) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2A parallel lane (internal/wsagent Go batch 3)"
  261224-refactor-split-wsagent-runner-wave2-batch1: "disjoint sibling files in internal/wsagent"
  261224-refactor-split-wsagent-core-wave2-batch2: "disjoint sibling files in internal/wsagent"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 97a72685881a1023
sage-review-completeness-reviewed: 97a72685881a1023
completed: 2026-12-24
---

# Split Wave 2 Oversized `internal/wsagent` Go Files (`runner_create.go`, `agent_tools.go`, `runner_startup.go`) `<= 30 KiB`

## Background

Three clean production Go source files under `agents-plugin-tool/internal/wsagent/` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only):

- `agents-plugin-tool/internal/wsagent/runner_create.go` (`44,110 B`, `1,128` lines)
- `agents-plugin-tool/internal/wsagent/agent_tools.go` (`42,549 B`, `1,064` lines)
- `agents-plugin-tool/internal/wsagent/runner_startup.go` (`38,082 B`, `1,118` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 3 files mechanically into 6 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), using middle-block extraction so every `harness_name_scan_test.go` allowlist entry remains inside its original filename with zero allowlist churn.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, package initialization order, agent-spawn/startup behavior, and error messages verbatim.
- **Zero-churn `harness_name_scan_test.go` middle-block extraction:** All three files sit inside `scanRoots` (`internal/wsagent/harness_name_scan_test.go:266–271`, comment `:264–265`, entries `:267–270`) and carry allowlisted harness-name references (`runner_create.go` `BackendPi` count `2` at `:144`; `agent_tools.go` `BackendPi` count `2` at `:128` and `BackendWerk` count `1` at `:129`; `runner_startup.go` `BackendPi` count `1` at `:145`). Extracting a cohesive middle block with zero AST harness tokens keeps every allowlisted site and marker inside its original filename and requires **zero edits to `harness_name_scan_test.go`**. None of the new filenames (`runner_create_flow.go`, `agent_tools_tiers.go`, `runner_startup_run.go`) contain harness tokens (`werk|codex|claude|agy|pi`) or match `adapterOwned` regexes (`:279–290`). Repository-wide grep confirmed all other test references (`agent_tier_routing_test.go:289–299`, `internal/mcp/tier_routing_test.go:426`, `session_migration_clone_test.go:214`, `internal/mcp/session_migration_clone_test.go:26`) are historical comments only, not live filename pins.
- **Exact 6-file cohesive split layout** (baseline line ranges, raw slice byte counts, and full original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; removing unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/wsagent/runner_create.go` (`44,110 B`, `1,128 L`, orig header `L2–26` = `513 B`) -> 2 files `<= 30,720 B`:
     - `runner_create.go` (`L1–278` `11,431 B` + `L863–1128` `10,329 B` = `21,760 B`): retains both allowlisted `BackendPi` sites (`L50`, `L945`) and their markers (`L48`, `L930`).
     - `runner_create_flow.go` (`L279–862`, `22,350 B` raw + `513 B` orig header = `22,863 B` upper bound): starts at `// create opens a conversation...` (`L279`) and `func (r *Runner) create` through `L862` (zero AST harness tokens; comment-only mention at `L318`).
  2. `agents-plugin-tool/internal/wsagent/agent_tools.go` (`42,549 B`, `1,064 L`, orig header `L1–15` = `267 B`) -> 2 files `<= 30,720 B`:
     - `agent_tools.go` (`L1–321` `12,916 B` + `L867–1064` `8,022 B` = `20,938 B`): retains allowlisted `BackendPi` (`L270`, `L936`), `BackendWerk` (`L893`), markers (`L266`, `L891`, `L929`), and pre-existing trailing comment (`L1062–1064`) verbatim.
     - `agent_tools_tiers.go` (`L322–866`, `21,611 B` raw + `267 B` orig header = `21,878 B` upper bound): starts at `// Agent statuses...` (`L322`) through `routedBundle` (`L866`; zero AST harness tokens).
  3. `agents-plugin-tool/internal/wsagent/runner_startup.go` (`38,082 B`, `1,118 L`, orig header `L2–25` = `443 B`) -> 2 files `<= 30,720 B`:
     - `runner_startup.go` (`L1–154` `4,910 B` + `L547–1118` `20,017 B` = `24,927 B`): retains allowlisted `BackendPi` (`L1074`) and marker (`L1072`).
     - `runner_startup_run.go` (`L155–546`, `13,155 B` raw + `443 B` orig header = `13,598 B` upper bound): starts at `func (r *Runner) startWithServing` (`L155`) through `L546` (zero AST harness tokens; comment-only mentions at `L297,L313`).
- **Rejected alternatives:**
  - Top/bottom splits would move allowlisted `BackendPi`/`BackendWerk` references into new files and force `harness_name_scan_test.go` allowlist edits, creating unnecessary merge conflict risk with `261224-refactor-split-wsdashboard-go-wave2-batch2` and other parallel Wave 2 lanes.
  - Including `record.go`, `runner_operations.go`, or `ephemeral_pool.go` here was deferred so those files receive dedicated audits (`record.go` has `file_io_site:` + `harness_name_scan_test.go` pins; `runner_operations.go`/`ephemeral_pool.go` just unblocked after `pre-router` landed).

## Constraints

- `T0 transparent`: zero behavior, API, spawn/startup contract, or wire/store changes.
- Every resulting Go file (`runner_create.go`, `runner_create_flow.go`, `agent_tools.go`, `agent_tools_tiers.go`, `runner_startup.go`, `runner_startup_run.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- Zero edits to `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`, `.gitattributes`, or `allowlist.tsv`.
- New filenames must not introduce harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity; Wave 1 lesson requires verifying TestCommonCodeHasNoHarnessNameBranch" — bearing: constrains
- ff9e24c0f3 (2026-12-23, commit): "tag disabled-harness and provider gaps backend_unavailable in agent_tools.go/router_diagnostics.go (261223-bug-agy-lead-prerouter-ceiling-and-diagnostics)" — bearing: constrains
- 53bfd75377 (2026-12-23, commit): "scope AGY legacy ceiling to ordinary leads via adapter-owned PermissionPolicy.LegacyDefaultOrdinaryOnly" — bearing: constrains
- a5a14d693c (2026-12-17, commit): "Rejected keeping literal BackendPiRPC checks or weakening the harness-name scan/allowlist" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 source files edited and 3 new same-package Go files created under agents-plugin-tool/internal/wsagent/ (6 resulting files) |
| scope.surface | internal | purely intra-package middle-block relocation inside package wsagent; zero exported signature, spawn/startup, or tier-routing contract changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, agent tool response shapes, or wire/store contracts |
| scope.test_surface | existing | covered by 680 existing *_test.go files in internal/wsagent/ including TestCommonCodeHasNoHarnessNameBranch (harness_name_scan_test.go:614) |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-seam package-var init dependencies across all 3 files; all 6 allowlisted harness-token sites and markers stay in original filenames with zero harness_name_scan_test.go edits |
| risk.correctness | low | pure same-package Go relocation verified by gofmt, LF-only check, empty harness_name_scan_test.go diff, harness scanner test, and full internal/wsagent test suite |
| risk.fit | low | follows Wave 1/2 261127 mechanical split pattern; zero filename collisions (runner_create_flow.go, agent_tools_tiers.go, runner_startup_run.go); all 6 upper bounds <= 24,927 B (<= 30,720 B) |
| risk.test | low | 680 existing internal/wsagent test files plus TestCommonCodeHasNoHarnessNameBranch cover all moved declarations; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero harness-scanner allowlist churn, permission/authority ceiling edits, or wire/store changes |

## Phases

### Phase 1: Zero-churn mechanical split of `runner_create.go`, `agent_tools.go`, and `runner_startup.go`

1. Extract the exact cohesive middle blocks defined in `## Decisions` into `runner_create_flow.go`, `agent_tools_tiers.go`, and `runner_startup_run.go`, preserving doc comments verbatim, removing unused imports (manually or via `goimports`), and formatting with `gofmt`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/wsagent/runner_create.go internal/wsagent/runner_create_flow.go internal/wsagent/agent_tools.go internal/wsagent/agent_tools_tiers.go internal/wsagent/runner_startup.go internal/wsagent/runner_startup_run.go` is empty.
   - All 6 resulting files measure `<= 30,720 B` (`wc -c internal/wsagent/runner_create.go internal/wsagent/runner_create_flow.go internal/wsagent/agent_tools.go internal/wsagent/agent_tools_tiers.go internal/wsagent/runner_startup.go internal/wsagent/runner_startup_run.go`) and contain zero CR (`\r`) bytes (`python3 -c "import sys; bad=[p for p in sys.argv[1:] if b'\\r' in open(p,'rb').read()]; assert not bad, bad" internal/wsagent/runner_create.go internal/wsagent/runner_create_flow.go internal/wsagent/agent_tools.go internal/wsagent/agent_tools_tiers.go internal/wsagent/runner_startup.go internal/wsagent/runner_startup_run.go`).
   - `git diff -- internal/wsagent/harness_name_scan_test.go ../.gitattributes internal/wsagent/testdata/.gitattributes internal/frontendcontract/testdata/allowlist.tsv` is empty.
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.
   - `go test ./internal/wsagent/...` passes.

### Result (2ed02ad8a0) - 2026-12-24

- Split the 3 oversized `agents-plugin-tool/internal/wsagent/` Go files mechanically into 6 same-package LF-only files (`<= 30,720 B`, zero CR bytes) in commit `2ed02ad8a0ea5cb1cb92e9fd86681959896f1132` (base `e7a9f637991b48d01af65b47a23c0441d2761c30`, branch `impl/develop/ditzy-pope-dove`), `T0 transparent` with zero behavior, signature, init-order, or allowlist changes:
  - `runner_create.go`: `21,696 B` (`541` lines; 3 unused imports trimmed: `sync`, `time`, `wsmailbox`) / `runner_create_flow.go`: `22,741 B` (`604` lines; extracted base `L279–862`, 583 body lines verbatim). Both allowlisted `BackendPi` sites retained in `runner_create.go` (`L47`, `L358`).
  - `agent_tools.go`: `20,928 B` (`518` lines; 1 unused import trimmed: `errors`) / `agent_tools_tiers.go`: `21,723 B` (`555` lines; extracted base `L322–866`, 544 body lines verbatim). Allowlisted `BackendPi` (`L269`, `L390`) and `BackendWerk` (`L347`) sites retained in `agent_tools.go`.
  - `runner_startup.go`: `24,904 B` (`724` lines; 2 unused imports trimmed: `os`, `path/filepath`) / `runner_startup_run.go`: `13,412 B` (`406` lines; extracted base `L155–546`, 391 body lines verbatim). Allowlisted `BackendPi` site retained in `runner_startup.go` (`L680`).
- Protected files untouched (`git diff` empty): `harness_name_scan_test.go`, `.gitattributes`, `internal/wsagent/testdata/.gitattributes`, `internal/frontendcontract/testdata/allowlist.tsv`.
- Verification on `2ed02ad8a0ea5cb1cb92e9fd86681959896f1132`:
  - `gofmt -l` on all 6 files: clean.
  - Sizes (`wc -c`): all 6 files `<= 30,720 B` (`13,412 B`–`24,904 B`, total `125,404 B`), zero CR bytes.
  - Verbatim body-line fidelity vs `e7a9f637991b48d01af65b47a23c0441d2761c30`: 3/3 pairs exact.
  - `go vet ./internal/wsagent/...`: clean.
  - `GOOS=windows go vet ./internal/wsagent/...`: clean.
  - `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent`: PASS (`3.574s`).
  - `go test -count=1 -timeout 20m ./internal/wsagent/...` (`env -u WS_MCP_NAMESPACE`, non-exclusive `ws/exec.locked`, `exec_brittle-denial-leggings`): completed in `641.826s` with only known pre-existing flaky `TestClaudeWorkerSteerSources/echo=true` failing (tracked as `minor/review sadly-footpad-tropical` at `041eb135217f65a7a771afccc4395c3ad092a50a`; passed in isolation in `0.68s` via `exec_aged-skedaddle-ebay`). Earlier default-10m run (`exec_unstirred-careless-cardinal`) hit Go's 10m timeout at `TestUnansweredWerkReplayReceipt` with the same flake.
- Independent 4-lens full review (`e7a9f637991b48d01af65b47a23c0441d2761c30..2ed02ad8a0ea5cb1cb92e9fd86681959896f1132`, clamped from `:large` to `:medium` to match worker tier; zero `escalation:` signals; 4 independent same-daemon `read-only` review receipts recorded):
  - `code-review-correctness:medium` (`frequentdispatchspellingconcept`, `2026-12-24T02:43:16Z`): clean (`1edefc75-01-findings.md`).
  - `code-review-fit:medium` (`frayssilencedstickgalvanize`, `2026-12-24T02:44:05Z`): clean with 1 minor off-diff note (`54d1f0a3-01-findings.md`: `agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:254` comment still cites `wsagent/agent_tools.go` for `admitWorker`, now in `agent_tools_tiers.go`).
  - `code-review-test:medium` (`crushableravagesaidgambling`, `2026-12-24T02:44:03Z`): clean (`e91bec5e-01-findings.md`).
  - `code-review-performance:medium` (`wiseunawareovertimereclining`, `2026-12-24T02:43:45Z`): clean (`3def0e08-01-findings.md`).


## Resolution (2026-12-24)

Mechanically split runner_create.go, agent_tools.go, and runner_startup.go into 6 LF-only <= 30,720 B same-package Go files (2ed02ad8a0ea5cb1cb92e9fd86681959896f1132) with 4/4 clean read-only review receipts.
