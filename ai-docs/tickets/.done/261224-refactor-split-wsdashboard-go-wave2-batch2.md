---
title: "internal/wsdashboard 대형 Go 파일 5종(plan_usage·global_panels·companion_pack_clip_routes·plan_usage_agy·companion_pack_install) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 4 (internal/wsdashboard Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8051400e2c1a3a99
sage-review-completeness-reviewed: 8051400e2c1a3a99
completed: 2026-12-24
---

# Split Oversized `internal/wsdashboard` Go Files (`plan_usage.go`, `global_panels.go`, `companion_pack_clip_routes.go`, `plan_usage_agy.go`, `companion_pack_install.go`) `<= 30 KiB`

## Background

Five clean production Go files under `agents-plugin-tool/internal/wsdashboard/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero `pages.go` coupling and zero `.gitattributes` overrides on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/internal/wsdashboard/plan_usage.go` (`44,435 B`, `1,303` lines)
- `agents-plugin-tool/internal/wsdashboard/global_panels.go` (`40,240 B`, `1,334` lines)
- `agents-plugin-tool/internal/wsdashboard/companion_pack_clip_routes.go` (`38,528 B`, `1,151` lines)
- `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go` (`38,445 B`, `1,234` lines)
- `agents-plugin-tool/internal/wsdashboard/companion_pack_install.go` (`37,866 B`, `1,104` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 4 splits these 5 files mechanically into 10 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), while keeping `internal/wsagent/harness_name_scan_test.go` synchronized for the two files (`plan_usage.go` and `plan_usage_agy.go`) that carry allowlist pins.

This is the sole ticket touching `internal/wsagent/harness_name_scan_test.go` across Wave 2 Batch 1A and Batch 1B, and is 100% disjoint from Batch 1A `261224-refactor-split-wsdashboard-go-wave2-batch1` (pending on parallel Batch 1A branch) (`composer_exec.go`, `sse.go`, `pageview_inbox.go`).

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Pure intra-package Go declaration moves (`package wsdashboard`) plus mechanical test allowlist updates in `harness_name_scan_test.go`; zero changes to HTTP endpoints, JSON payloads, persistence formats, or runtime behavior.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Pure mechanical same-package declaration moves only — zero logic, HTTP route, JSON schema, or behavioral edits.
- Every modified and newly created Go source file under `internal/wsdashboard/` must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment (including per-declaration `Retained name check` / `(1881)` markers per `harness_name_scan_test.go` `marked()` semantics) attached to the declaration it documents.
- **Required `harness_name_scan_test.go` synchronization (Wave 2 forward rule):**
  1. `plan_usage.go` currently has 13 allowlist entries at `internal/wsagent/harness_name_scan_test.go:204-215,227`. Update those rows to match the exact per-file literal counts across `plan_usage.go` and `plan_usage_runtime.go` after the split (splitting at `L802` keeps `json:"claude"` (2), `json:"werk,omitempty"` (1), `Claude push` (2), `claude` (4), and `codex` (1) in `plan_usage.go`, and moves `agy` (1), `claude` (1), `codex` (1), `CLAUDE_CONFIG_DIR` (1), `.claude` (1), `CODEX_HOME` (1), `.codex` (1), `json:"claudeAiOauth"` (1), `codexFiveHourHistory` (1), and `codex_reset_credits` (1) into `plan_usage_runtime.go`).
  2. `plan_usage_agy.go` is matched by an exact-filename regex at `internal/wsagent/harness_name_scan_test.go:288` (`^internal/wsdashboard/plan_usage_agy\.go$`). Update that regex to `^internal/wsdashboard/plan_usage_agy(_[a-z0-9_]+)?\.go$` (and keep the `plan_usage_agy_` prefix on the new sibling) so `TestCommonCodeHasNoHarnessNameBranch` passes cleanly.
  3. Avoid harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) in the new sibling filenames for `plan_usage.go`, `global_panels.go`, `companion_pack_clip_routes.go`, and `companion_pack_install.go`.
- Do **not** edit the frozen historical snapshot fixture `agents-plugin-tool/internal/wslive/testdata/historical-summary/wsagent.json:190` or `.gitattributes`.
- Do not touch `pages.go` or `assets/`.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/plan_usage.go` -> `plan_usage.go` + `plan_usage_runtime.go`
- `agents-plugin-tool/internal/wsdashboard/global_panels.go` -> `global_panels.go` + `global_panels_http.go`
- `agents-plugin-tool/internal/wsdashboard/companion_pack_clip_routes.go` -> `companion_pack_clip_routes.go` + `companion_pack_clip_store.go`
- `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go` -> `plan_usage_agy.go` + `plan_usage_agy_parse.go`
- `agents-plugin-tool/internal/wsdashboard/companion_pack_install.go` -> `companion_pack_install.go` + `companion_pack_install_stage.go`
- `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` (allowlist lines `204–215`, `227`, and regex line `288`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a Bucket A production-first 2-wave split (Wave 2 35-60 KiB) and (6928)=a small 3-5 file parallel child tickets, target <= 30 KiB, T0 transparent." — bearing: supports
- 4525f64202b1 (2026-12-24, commit): "Sync the harness-name allowlist whenever split files add or redistribute scanned harness-name tokens or asset filenames." — bearing: constrains
- 634d113b8c6b (2026-12-22, commit): "Do not weaken harness_name_scan_test.go allowlist; per-declaration Retained name check (1881) markers must sit on literal-owning declarations per marked() semantics." — bearing: constrains
- 7240d075c585 (2026-12-06, commit): "Validate explicit non-empty slot_id before slot lookup and require loaded bound credit snapshot before consume so auth switches fail closed." — bearing: constrains
- 1639522a9f11 (2026-11-29, commit): "Harness-name scan: the agy literal/const and resolveAgySlotLoginCmd live in adapter-owned plan_usage_agy.go; common code calls isAgySlotHarness." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 existing `internal/wsdashboard/*.go` files -> 10 files plus 1 test file `internal/wsagent/harness_name_scan_test.go` |
| scope.surface | internal | intra-package `package wsdashboard` declaration moves plus synchronized test allowlist in `internal/wsagent/harness_name_scan_test.go`; zero public API or wire changes |
| scope.new_public_symbol | no | pure mechanical declaration moves; no new exported identifiers |
| scope.new_type_contract | no | zero new types, HTTP endpoints, JSON payloads, or persistence formats |
| scope.test_surface | existing | 1,432 existing `*_test.go` files in `internal/wsdashboard` plus updates to `internal/wsagent/harness_name_scan_test.go`; no new test files |
| complexity.reuse_points | not-applicable | mechanical file split only; no new helpers or logic reuse paths |
| complexity.side_effect_risk | moderate | requires synchronized 13-row allowlist count splits and `:288` regex widening in `harness_name_scan_test.go` while keeping per-declaration `Retained name check` markers attached |
| risk.correctness | moderate | allowlist count mismatch, detached `Retained name check` comment, or unexpanded `plan_usage_agy` regex breaks `TestCommonCodeHasNoHarnessNameBranch` |
| risk.fit | low | directly implements Owner `(6927)=a` and `(6928)=a` under `261127`; sole Wave 2 ticket touching `harness_name_scan_test.go`; disjoint from `pages.go` and `assets/` |
| risk.test | moderate | modifies `internal/wsagent/harness_name_scan_test.go:204-215,227,288`; verified by `TestCommonCodeHasNoHarnessNameBranch`, `go test ./internal/wsdashboard`, and `wstestutil` guards |
| risk.security_or_contract | low | T0 transparent mechanical split; preserves exact harness-name allowlist totals, boundaries, and fixtures without weakening scan enforcement |

## Phases

### Phase 1: Mechanically split the 5 `internal/wsdashboard` Go files `<= 30 KiB` and sync `harness_name_scan_test.go`

Move cohesive declaration blocks into same-package sibling files with minimal trimmed imports and zero behavior change:

1. **`plan_usage.go` (`44,435 B`, `1,303` lines, `package`+`import` header `367 B` at `L1..23`):**
   - Recommended seam `L1..801` (`28,032 B`, keeps `saveLocked`, `pushClaude`, `json:"claude"`, and `"Claude push"` intact in `plan_usage.go`) / `L802..1303` (`16,403 B`, starting at `func usageReset`, into `plan_usage_runtime.go`, `<= 16,770 B` upper bound). Alternative seam `L1..681` (`23,654 B`) / `L682..1303` (`20,781 B`, starting at `func (s *planUsageStore) saveLocked`, `<= 21,148 B` upper bound) is also valid if extra headroom is preferred.
   - Update the 13 allowlist entries at `internal/wsagent/harness_name_scan_test.go:204-215,227` to match exact moved/split counts:
     - Under the recommended `L802` seam: `plan_usage.go` retains `json:"claude"` (2), `json:"werk,omitempty"` (1), `claude` (4), `codex` (1), `Claude push` (2); `plan_usage_runtime.go` gets `agy` (1), `claude` (1), `codex` (1), `CLAUDE_CONFIG_DIR` (1), `.claude` (1), `CODEX_HOME` (1), `.codex` (1), `json:"claudeAiOauth"` (1), `codexFiveHourHistory` (1), `codex_reset_credits` (1).
     - Under the optional `L682` seam: `plan_usage.go` retains `json:"claude"` (1), `json:"werk,omitempty"` (1), `claude` (1), `codex` (1); `plan_usage_runtime.go` gets `agy` (1), `json:"claude"` (1), `claude` (4), `codex` (1), `Claude push` (2), `CLAUDE_CONFIG_DIR` (1), `.claude` (1), `CODEX_HOME` (1), `.codex` (1), `json:"claudeAiOauth"` (1), `codexFiveHourHistory` (1), `codex_reset_credits` (1).
2. **`global_panels.go` (`40,240 B`, `1,334` lines, `package`+`import` header `228 B` at `L1..21`):**
   - Retain `L1..832` (`25,045 B`, types, hub, caching, load/save, validators) in `global_panels.go`.
   - Move `L833..1334` (`15,195 B`, starting at `func cloneFieldMap`, HTTP handlers & mutations) into `global_panels_http.go` (`<= 15,423 B` upper bound).
3. **`companion_pack_clip_routes.go` (`38,528 B`, `1,151` lines, `package`+`import` header `213 B` at `L1..17`):**
   - Cut at the existing section banner `L673` (`// --- store write path ---`): retain `L1..672` (`22,084 B`) in `companion_pack_clip_routes.go`, move `L673..1151` (`16,444 B`) into `companion_pack_clip_store.go` (`<= 16,657 B` upper bound).
4. **`plan_usage_agy.go` (`38,445 B`, `1,234` lines, `package`+`import` header `347 B` at `L1..21`):**
   - Retain `L1..713` (`22,000 B`, slot helpers, persistence, sync, probe/auth state) in `plan_usage_agy.go`.
   - Move `L714..1234` (`16,445 B`, starting at `type agyProbeOutcome int`, probe outcome/parsing/env/command/history/quota previews) into `plan_usage_agy_parse.go` (`<= 16,792 B` upper bound).
   - Update `internal/wsagent/harness_name_scan_test.go:288` regex from `^internal/wsdashboard/plan_usage_agy\.go$` to `^internal/wsdashboard/plan_usage_agy(_[a-z0-9_]+)?\.go$`.
5. **`companion_pack_install.go` (`37,866 B`, `1,104` lines, `package`+`import` header `258 B` at `L1..21`):**
   - Retain `L1..586` (`21,224 B`, sidecar, types, staging recovery, `install`) in `companion_pack_install.go`.
   - Move `L587..1104` (`16,642 B`, `preparePlanEntry` comment attached through `importVRM`) into `companion_pack_install_stage.go` (`<= 16,900 B` upper bound; alt `L1..807` `28,924 B` / `L808..1104` `8,942 B`, `<= 9,200 B` upper bound, VRM-only split).

### Result (dac8995de4) - 2026-12-24

Mechanically split all 5 target `internal/wsdashboard` Go files into 10 same-package files (`<= 30,720 B`, LF-only, trimmed imports, zero declaration or behavioral changes) and synchronized `internal/wsagent/harness_name_scan_test.go`.

- **Split files & sizes (all `CR=0`, `<= 30,720 B`):**
  - `plan_usage.go` (`28,020 B`, `L1..801`) + `plan_usage_runtime.go` (`16,627 B`, `L802..1303`)
  - `global_panels.go` (`25,007 B`, `L1..832`) + `global_panels_http.go` (`15,325 B`, `L833..1334`)
  - `companion_pack_clip_routes.go` (`21,972 B`, `L1..672`) + `companion_pack_clip_store.go` (`16,637 B`, `L673..1151`)
  - `plan_usage_agy.go` (`21,873 B`, `L1..713`) + `plan_usage_agy_parse.go` (`16,688 B`, `L714..1234`)
  - `companion_pack_install.go` (`21,151 B`, `L1..586`) + `companion_pack_install_stage.go` (`16,891 B`, `L587..1104`)
- **`harness_name_scan_test.go` sync:** Split the 13 `plan_usage.go` allowlist rows across `plan_usage.go` (5 rows) and `plan_usage_runtime.go` (10 rows) preserving exact per-token totals and per-declaration `Retained name check` / `(1881)` markers; widened `adapterOwned` regex at `:290` from `^internal/wsdashboard/plan_usage_agy\.go$` to `^internal/wsdashboard/plan_usage_agy(_[a-z0-9_]+)?\.go$`. Left pre-existing indentation drift on unrelated lines `199-200` (`usage-werk-*.js`) untouched.
- **Verification:**
  - `gofmt -l` clean on all 10 split files (`harness_name_scan_test.go` reports only pre-existing tab drift on lines `199-200`)
  - Exact non-empty line conservation verified across all 5 file pairs (`blank_delta=-1` per seam only)
  - `go vet ./internal/wsdashboard ./internal/wsagent`: pass
  - `go test -v -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: pass (`0.97s`)
  - `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`: pass (`5.263s`)
  - `go test -timeout 25m ./internal/wsdashboard` (`exec.locked`): pass (`1500.352s`)
- **Review (`full`, clamped to `medium` worker tier across `309a772b41..dac8995de4`):**
  - `code-review-correctness:medium`: clean (`57124599-01-findings.md`, receipt recorded)
  - `code-review-fit:medium`: clean (`facc63b5-01-findings.md`, receipt recorded)
  - `code-review-test:medium`: clean (`c5fd3453-01-findings.md`, receipt recorded)
  - `code-review-performance:medium`: clean (`02132450-01-findings.md`, receipt recorded)
  - Zero `escalation:` signals emitted.
- **Decisions:** Compatibility tier remains T0 (transparent); kept `plan_usage_runtime.go` seam at `L802` per ticket recommendation; left unrelated pre-existing `gofmt` drift in `harness_name_scan_test.go:199-200` untouched; initial default-10m `go test ./internal/wsdashboard` timed out during `TestLocksWithoutHistoryPersistsColdCompletions` and passed on retry with `-timeout 25m`.

## Verification

1. Byte-size & LF check on all 10 `internal/wsdashboard/*.go` files: every file `<= 30,720 B` (`wc -c`) and zero CRLF bytes (`grep -n $'\r'` returns empty).
2. From `agents-plugin-tool/`, `gofmt -l` on all modified/created files returns empty output, and `go vet ./internal/wsdashboard ./internal/wsagent` passes cleanly.
3. From `agents-plugin-tool/`, run targeted Go test suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`
   - `go test ./internal/wsdashboard`
   - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`


## Resolution (2026-12-24)

Split 5 oversized internal/wsdashboard Go files into 10 files <= 30,720 B (LF-only) and synced harness_name_scan_test.go; verified full go test ./internal/wsdashboard and 4-lens clean review.
