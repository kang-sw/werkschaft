---
title: "internal/wsext·wsmeta·holderhub·wsledger 대형 Go 파일 4종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 3 (internal/wsext, wsmeta, holderhub, wsledger Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 267a1f7bbb9e5be6
sage-review-completeness-reviewed: 267a1f7bbb9e5be6
completed: 2026-12-24
---

# Split Oversized `internal/wsext`, `internal/wsmeta`, `internal/holderhub`, and `internal/wsledger` Go Files `<= 30 KiB`

## Background

Four clean production Go files across four completely disjoint internal packages exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero live filename test pins, zero `harness_name_scan_test.go` exposure (none are in `scanRoots`), zero `file_io_site:` pins, and zero `.gitattributes` overrides on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/internal/wsext/cache.go` (`50,231 B`, `1,593` lines)
- `agents-plugin-tool/internal/wsmeta/holder_quarantine.go` (`49,870 B`, `1,440` lines)
- `agents-plugin-tool/internal/holderhub/cutover_stop.go` (`46,036 B`, `1,150` lines)
- `agents-plugin-tool/internal/wsledger/store.go` (`40,890 B`, `1,298` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 3 splits these 4 files mechanically into 8–9 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change.

`internal/wsconfig/{tier_routing.go, config.go}` (`43,957 B`, `42,165 B`) are kept paired together for a separate follow-up `wsconfig` ticket rather than splitting the package across batches.

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Pure intra-package Go declaration moves across four independent packages with zero changes to exported APIs, persistence schemas, wire protocols, or behavior.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Pure mechanical same-package declaration moves only — zero logic, signature, concurrency, error-string, or behavioral edits.
- Every modified and newly created file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents (including the `holder_quarantine.go:23-51` feature doc comment, followed by blank `L52`, in Part 1).
- Do not modify `.gitattributes` or unrelated files.
- Disjoint from Wave 2 Batch 1A ticket `261224-refactor-split-wsdoc-wstracker-wschat-wave2-batch1` (pending on parallel Batch 1A branch).

## Affected Files

- `agents-plugin-tool/internal/wsext/cache.go` -> `cache.go` + `cache_helpers.go` (or 3-way with `cache_upsert.go`)
- `agents-plugin-tool/internal/wsmeta/holder_quarantine.go` -> `holder_quarantine.go` + `holder_quarantine_registry.go`
- `agents-plugin-tool/internal/holderhub/cutover_stop.go` -> `cutover_stop.go` + `cutover_stop_drain.go`
- `agents-plugin-tool/internal/wsledger/store.go` -> `store.go` + `store_ops.go`

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a Bucket A production-first 2-wave split (Wave 2 35-60 KiB) and (6928)=a small 3-5 file parallel child tickets, target <= 30 KiB, T0 transparent." — bearing: supports
- fb2073fa0eaf (2026-12-23, commit): "Single-pass per-source holder quarantine with stale-row guard; T0 evidence: no MCP tool, /mcp hello, store schema, or floor/intent format changes." — bearing: constrains
- acdc35591498 (2026-12-23, commit): "Accept prerelease/build candidate suffixes in dead-owner proof check in holderhub cutover_stop.go without altering floor/ladder/diagnostics contracts." — bearing: constrains
- b48dec143098 (2026-12-21, commit): "Existing StopPriorMinorHolders strict API and read-only Python no-attach preflight preserved; verified termination fallback fires only on consented cutover." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 existing files across 4 disjoint internal packages (`wsext`, `wsmeta`, `holderhub`, `wsledger`) -> 8-9 files |
| scope.surface | internal | strictly intra-package Go declaration moves per package; zero exported API or cross-package contract changes |
| scope.new_public_symbol | no | pure mechanical declaration moves; no new exported identifiers |
| scope.new_type_contract | no | zero new types, wire protocols, or persistence schemas |
| scope.test_surface | existing | 140 existing `*_test.go` files across the 4 packages (`wsext`: 16, `wsmeta`: 54, `holderhub`: 43, `wsledger`: 27) plus `wstestutil` guards; no new test files |
| complexity.reuse_points | not-applicable | mechanical file split only; no new helpers or logic reuse paths |
| complexity.side_effect_risk | low | pure intra-package Go moves verified by compiler; zero logic, lock, I/O, or `harness_name_scan_test.go` exposure (none in `scanRoots`) |
| risk.correctness | low | exact byte/line seams verified against `HEAD`; Go compiler + `go vet` + package `go test` catch any missing import or symbol |
| risk.fit | low | directly implements Owner `(6927)=a` and `(6928)=a` under `261127`; keeps `wsconfig` paired for follow-up |
| risk.test | low | zero test file edits required; existing package suites and `wstestutil` guards verify cleanly |
| risk.security_or_contract | low | T0 transparent mechanical split; zero wire, store, or quarantine/cutover contract changes |

## Phases

### Phase 1: Mechanically split the 4 disjoint-package Go files `<= 30 KiB`

Move cohesive declaration blocks into same-package sibling files with minimal trimmed imports and zero behavior change:

1. **`internal/wsext/cache.go` (`50,231 B`, `1,593` lines, `package`+`import` header `297 B` at `L1..23`):**
   - Default 2-way seam: retain `L1..899` (`29,108 B`, keeps `UpsertIf` `:515-898` whole) in `cache.go`; move `L900..1593` (`21,123 B`, starting at `func cloneStringMap`) into `cache_helpers.go` (`<= 21,420 B` upper bound).
   - Fallback 3-way seam (only if extra byte headroom is needed): `L1..502` (`15,113 B`), `L503..899` (`13,995 B`, starting at `// Upsert...` attached to `L506`, into `cache_upsert.go`, `<= 14,292 B`), and `L900..1593` (`21,123 B`, into `cache_helpers.go`, `<= 21,420 B`).
2. **`internal/wsmeta/holder_quarantine.go` (`49,870 B`, `1,440` lines, `package`+`import` header `326 B` at `L1..21`):**
   - Retain `L1..685` (`23,671 B`, keeping feature doc comment `:23-51` and blank `L52` in Part 1) in `holder_quarantine.go`.
   - Move `L686..1440` (`26,199 B`, starting at `// holderQuarantineRegShape...` attached to `L689`) into `holder_quarantine_registry.go` (`<= 26,525 B` upper bound).
3. **`internal/holderhub/cutover_stop.go` (`46,036 B`, `1,150` lines, `package`+`import` header `204 B` at `L1..14`):**
   - Retain `L1..549` (`21,245 B`) in `cutover_stop.go`.
   - Move `L550..1150` (`24,791 B`, starting at `// cutoverChildAcked...` attached to `L554`) into `cutover_stop_drain.go` (`<= 24,995 B` upper bound).
4. **`internal/wsledger/store.go` (`40,890 B`, `1,298` lines, `package`+`import` header `327 B` at `L1..22`):**
   - Retain `L1..637` (`21,055 B`) in `store.go`.
   - Move `L638..1298` (`19,835 B`, starting at `func randomID`) into `store_ops.go` (`<= 20,162 B` upper bound).

## Verification

1. Byte-size & LF check on all 8–9 modified/created files: every file `<= 30,720 B` (`wc -c`) and zero CRLF bytes (`grep -n $'\r'` returns empty).
2. From `agents-plugin-tool/`, `gofmt -l` on all modified/created files returns empty output, and `go vet ./internal/wsext ./internal/wsmeta ./internal/holderhub ./internal/wsledger` passes cleanly.
3. From `agents-plugin-tool/`, run targeted Go test suites (using `ws/exec.locked` per `policy.exec-locked-discipline`):
   - `go test ./internal/wsext ./internal/wsmeta ./internal/holderhub ./internal/wsledger`
   - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`

### Result (719a3b57a8) - 2026-12-24

Mechanically split all 4 oversized Go files into 8 cohesive same-package files (`<= 30,720 B` each, LF-only, zero behavior/API/init changes, T0 transparent) in commit `719a3b57a867c370bcf2da385b96e008a3d0dd75` on `impl/develop/smith-slang-knelt` (base `79c96673f692262d64d479cb7303fa22059685f6`):

- `agents-plugin-tool/internal/wsext/cache.go` (`29,015 B`) + `cache_helpers.go` (`21,380 B`) — kept 2-way split (`UpsertIf` whole, `1,705 B` headroom); trimmed unused `modernc.org/sqlite` and other imports; `49,925` body bytes match `HEAD` byte-for-byte.
- `agents-plugin-tool/internal/wsmeta/holder_quarantine.go` (`23,612 B`) + `holder_quarantine_registry.go` (`26,479 B`) — preserved feature doc comment (`L23-51` + blank line before `const (`) in Part 1 and `fb2073fa0e` invariants verbatim; `49,529` body bytes match `HEAD` byte-for-byte.
- `agents-plugin-tool/internal/holderhub/cutover_stop.go` (`21,236 B`) + `cutover_stop_drain.go` (`24,911 B`) — preserved `acdc355914`/`b48dec1430` invariants verbatim; `45,829` body bytes match `HEAD` byte-for-byte.
- `agents-plugin-tool/internal/wsledger/store.go` (`21,012 B`) + `store_ops.go` (`19,983 B`) — `40,562` body bytes match `HEAD` byte-for-byte.

Verification:
- `wc -c`: all 8 files `<= 30,720 B` (max `29,015 B`); `grep -n $'\r'`: zero CRLF; `gofmt -l`: empty; zero `func init()` across all 4 packages.
- `exec_voicing-viper-sixteen` (`ws/exec.locked`, exit 0):
  - `go vet ./internal/wsext ./internal/wsmeta ./internal/holderhub ./internal/wsledger` (0 warnings)
  - `go test ./internal/wsext` (`4.337s`), `./internal/wsmeta` (`13.705s`), `./internal/holderhub` (`43.737s`), `./internal/wsledger` (`336.747s`)
  - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (`5.314s`)

Independent read-only review (`full` scope, clamped `:large` -> `:medium` due to parent tier cap; zero `escalation:` signals; all 4 clean with receipts covering `79c96673f692262d64d479cb7303fa22059685f6..719a3b57a867c370bcf2da385b96e008a3d0dd75`):
- correctness: `id:panningfrolicwomanhoodrentable` (`7ee311cf-01-findings.md`)
- fit: `id:knapsackhandrailsprigunworldly` (`6f18721e-01-findings.md`)
- test: `id:vealexplicitdimmedunexposed` (`1e2455eb-01-findings.md`)
- performance: `id:sanctitycarriedheadrestreprogram` (`c6f8c295-01-findings.md`)


## Resolution (2026-12-24)

Split wsext/cache.go, wsmeta/holder_quarantine.go, holderhub/cutover_stop.go, and wsledger/store.go into 8 verbatim same-package files <= 30,720 B each with LF-only endings, passing go vet/test/wstestutil guards and 4 clean independent read-only review receipts.
