---
title: "internal/werk·wsremote·wslock·wsproctree·holderhub 대형 Go 파일 5종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2A parallel lane (werk/wsremote/wslock/wsproctree/holderhub Go)"
  261224-refactor-split-wsext-wsmeta-holderhub-wsledger-wave2: "disjoint sibling files (holderhub/operations.go vs holderhub/cutover_stop.go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 809e4cfb686990fc
sage-review-completeness-reviewed: 809e4cfb686990fc
completed: 2026-12-24
---

# Split Wave 2 Oversized Runtime/Process/Remote Go Files (`werk/agent.go`, `wsremote/bridge.go`, `wslock/domain_windows.go`, `wsproctree/cutover.go`, `holderhub/operations.go`) `<= 30 KiB`

## Background

Five clean production Go source files across `internal/werk`, `internal/wsremote`, `internal/wslock`, `internal/wsproctree`, and `internal/holderhub` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only):

- `agents-plugin-tool/internal/werk/agent.go` (`38,987 B`, `1,258` lines)
- `agents-plugin-tool/internal/wsremote/bridge.go` (`38,879 B`, `1,325` lines)
- `agents-plugin-tool/internal/wslock/domain_windows.go` (`38,562 B`, `1,331` lines, `//go:build windows`)
- `agents-plugin-tool/internal/wsproctree/cutover.go` (`38,537 B`, `1,078` lines)
- `agents-plugin-tool/internal/holderhub/operations.go` (`37,201 B`, `1,187` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 5 files mechanically into 10 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), preserving Windows build constraints and zero behavior changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, build tags, lock/job-object semantics, process-tree cutover behavior, remote bridge protocol handling, and holderhub fencing/retirement verbatim.
- **Exact 10-file cohesive split layout** (baseline line ranges, raw slice byte counts, and original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; removing unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/werk/agent.go` (`38,987 B`, `1,258 L`, orig header `L1–20` = `247 B`) -> 2 files `<= 30,720 B`:
     - `agent.go` (`L1–668`, `21,051 B` with existing header): agent lifecycle, setup, and non-turn helpers.
     - `agent_turn.go` (`L669–1258`, `17,936 B` raw + `247 B` orig header = `18,183 B` upper bound): starts at `type interactiveTurnKey` (`L669`) and turn execution/streaming methods through `L1258`.
  2. `agents-plugin-tool/internal/wsremote/bridge.go` (`38,879 B`, `1,325 L`, orig header `L1–15` = `144 B`) -> 2 files `<= 30,720 B`:
     - `bridge.go` (`L1–664`, `18,703 B` with existing header): `Bridge` setup, transport wiring, and outbound actions.
     - `bridge_events.go` (`L665–1325`, `20,176 B` raw + `144 B` orig header = `20,320 B` upper bound): starts at `func (b *Bridge) remoteEvent` (`L665`) and inbound remote event handlers through `L1325`.
  3. `agents-plugin-tool/internal/wslock/domain_windows.go` (`38,562 B`, `1,331 L`, orig header `L1–22` = `206 B` incl. `//go:build windows`) -> 2 files `<= 30,720 B`:
     - `domain_windows.go` (`L1–705`, `21,110 B` with existing header): retains `//go:build windows` and domain/process lock core.
     - `domain_job_windows.go` (`L706–1331`, `17,452 B` raw + `206 B` orig header = `17,658 B` upper bound): starts at `// jobObjectName returns...` (`L706`), `func jobObjectName` (`L707`), and Windows Job Object helpers through `L1331`. **Must carry both the `_windows.go` filename suffix and `//go:build windows` at line 1** so non-Windows builds exclude it identically to `domain_windows.go`.
  4. `agents-plugin-tool/internal/wsproctree/cutover.go` (`38,537 B`, `1,078 L`, orig header `L22–39` = `175 B`) -> 2 files `<= 30,720 B`:
     - `cutover.go` (`L1–461`, `16,980 B` with existing header): cutover orchestration and process snapshot wiring.
     - `cutover_scope.go` (`L463–1078`, `21,556 B` raw after trimming leading blank `L462` + `175 B` orig header = `21,731 B` upper bound): starts at `// computeCutoverScope is the pure scoping core:` (`L463`) through `L1078`.
  5. `agents-plugin-tool/internal/holderhub/operations.go` (`37,201 B`, `1,187 L`, orig header `L1–13` = `220 B`) -> 2 files `<= 30,720 B`:
     - `operations.go` (`L1–541`, `17,649 B` with existing header): holder registration, active-shard queries, and operational helpers.
     - `operations_retire.go` (`L542–1187`, `19,552 B` raw + `220 B` orig header = `19,772 B` upper bound): starts at `func (h *Hub) StopAllFenced` (`L542`) and fenced stop/retire/drain operations through `L1187`.
- **Pin and scanner audit (zero edits required):**
  - All five packages lie outside `harness_name_scan_test.go` `scanRoots` (`L266–271`, comment `L264–265`, entries `L267–270`), have zero `.gitattributes` overrides, and have zero live filename assertions (`holderhub/shards_test.go:1459,1526,1558` are comment-only line citations). Baseline Windows cross-compile (`GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wslock` and `go vet ./internal/wslock`) verified clean on this worktree.
- **Rejected alternatives:**
  - Naming the Windows split `domain_windows_job.go` instead of `domain_job_windows.go` was rejected because Go's implicit GOOS filename suffix only triggers on trailing `*_windows.go`; pairing `domain_job_windows.go` with `//go:build windows` matches Go conventions cleanly.

## Constraints

- `T0 transparent`: zero behavior, API, build-tag, lock/job-object, remote bridge, process-tree, or holderhub protocol changes.
- Every resulting Go file (`werk/agent.go`, `werk/agent_turn.go`, `wsremote/bridge.go`, `wsremote/bridge_events.go`, `wslock/domain_windows.go`, `wslock/domain_job_windows.go`, `wsproctree/cutover.go`, `wsproctree/cutover_scope.go`, `holderhub/operations.go`, `holderhub/operations_retire.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- `wslock/domain_job_windows.go` must retain `//go:build windows` at line 1 and compile cleanly under `GOOS=windows GOARCH=amd64`.
- Zero `.gitattributes`, `allowlist.tsv`, or `testdata/` edits.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- ac52f2336d (2026-12-23, commit): "fix(wsproctree): eliminate cutover dead-ends in Windows/Darwin process adapters in internal/wsproctree/cutover*.go" — bearing: constrains
- 261223-bug-v056-cutover-deadend-trap-elimination (2026-12-23, Decisions): "Preserve cutover dead-end elimination and stalled holder discharge semantics across wsproctree and wslock" — bearing: constrains
- 3071207c47 (2026-12-19, commit): "Docs in domain.go record the split contract: Unix domain-owned Wait, Windows caller-owned Wait (exactly once)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 source files edited and 5 new same-package Go files created across internal/werk, internal/wsremote, internal/wslock, internal/wsproctree, and internal/holderhub (10 resulting files) |
| scope.surface | internal | purely intra-package declaration relocation within each of the 5 internal packages; zero exported signature, build-tag, protocol, or wire changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, bridge event protocols, lock/job-object contracts, cutover scope types, or holderhub fencing semantics |
| scope.test_surface | existing | covered by 243 existing *_test.go files across all 5 packages (werk 36, wsremote 93, wslock 62, wsproctree 9, holderhub 43), GOOS=windows cross-compile/vet for internal/wslock, and TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-seam package-var init dependencies across all 5 files; domain_job_windows.go carries both _windows.go suffix and //go:build windows at L1 |
| risk.correctness | low | pure same-package Go relocation verified by gofmt, LF-only check, host tests across all 5 packages, and GOOS=windows GOARCH=amd64 go test -c + go vet on internal/wslock |
| risk.fit | low | follows Wave 1/2 261127 mechanical split pattern; zero filename collisions; all 10 resulting upper bounds <= 21,731 B (<= 30,720 B) |
| risk.test | low | 243 existing test files across the 5 packages plus Windows cross-compile/vet cover all moved code; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; preserves Windows Job Object build constraints, cutover scoping, remote bridge handling, and holderhub fencing verbatim |

## Phases

### Phase 1: Mechanical split of `werk/agent.go`, `wsremote/bridge.go`, `wslock/domain_windows.go`, `wsproctree/cutover.go`, and `holderhub/operations.go`

1. Split each of the 5 files along the exact cohesive seams in `## Decisions`, moving each declaration with its leading doc comment intact, preserving `//go:build windows` on both `wslock` files, removing unused imports (manually or via `goimports`), and formatting with `gofmt`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/werk/agent.go internal/werk/agent_turn.go internal/wsremote/bridge.go internal/wsremote/bridge_events.go internal/wslock/domain_windows.go internal/wslock/domain_job_windows.go internal/wsproctree/cutover.go internal/wsproctree/cutover_scope.go internal/holderhub/operations.go internal/holderhub/operations_retire.go` is empty.
   - All 10 resulting files measure `<= 30,720 B` (`wc -c internal/werk/agent.go internal/werk/agent_turn.go internal/wsremote/bridge.go internal/wsremote/bridge_events.go internal/wslock/domain_windows.go internal/wslock/domain_job_windows.go internal/wsproctree/cutover.go internal/wsproctree/cutover_scope.go internal/holderhub/operations.go internal/holderhub/operations_retire.go`) and contain zero CR (`\r`) bytes (`python3 -c "import sys; bad=[p for p in sys.argv[1:] if b'\\r' in open(p,'rb').read()]; assert not bad, bad" internal/werk/agent.go internal/werk/agent_turn.go internal/wsremote/bridge.go internal/wsremote/bridge_events.go internal/wslock/domain_windows.go internal/wslock/domain_job_windows.go internal/wsproctree/cutover.go internal/wsproctree/cutover_scope.go internal/holderhub/operations.go internal/holderhub/operations_retire.go`).
   - `go test ./internal/werk/... ./internal/wsremote/... ./internal/wslock/... ./internal/wsproctree/... ./internal/holderhub/...` passes.
   - Cross-platform Windows build check: `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wslock` and `GOOS=windows GOARCH=amd64 go vet ./internal/wslock` pass.
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.

### Result (4444ad74) - 2026-12-24

- Split all 5 oversized Go files verbatim into 10 same-package LF-only files (`0` CR bytes, `gofmt -l` empty, all `<= 21,706 B` vs `30,720 B` target, `T0 transparent` with byte-exact post-import body equality vs `aede44fc30b8882a82b856ec415156a9ea71ae6f`):
  - `agents-plugin-tool/internal/werk/agent.go` (`21,014 B`) + `agent_turn.go` (`18,105 B`)
  - `agents-plugin-tool/internal/wsremote/bridge.go` (`18,669 B`) + `bridge_events.go` (`20,297 B`)
  - `agents-plugin-tool/internal/wslock/domain_windows.go` (`21,076 B`, `//go:build windows`) + `domain_job_windows.go` (`17,633 B`, `//go:build windows`, trailing `_windows.go`)
  - `agents-plugin-tool/internal/wsproctree/cutover.go` (`16,915 B`, package doc header retained) + `cutover_scope.go` (`21,706 B`)
  - `agents-plugin-tool/internal/holderhub/operations.go` (`17,591 B`) + `operations_retire.go` (`19,764 B`)
- Verification on `4444ad74c45b36223919675d3461c10dd8cecffa`:
  - `gofmt -l` empty; 0 CR bytes; all 10 files `<= 30,720 B`; byte-exact post-import body match verified on all 5 pairs.
  - `go vet ./internal/werk/... ./internal/wsremote/... ./internal/wslock/... ./internal/wsproctree/... ./internal/holderhub/...` exited 0 (0 warnings).
  - `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wslock && GOOS=windows GOARCH=amd64 go vet ./internal/wslock` exited 0.
  - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passed (`4.078s`).
  - Full-package `go test -count=1` via non-exclusive `ws/exec.locked` passed: `internal/werk` `10.977s`, `internal/wsremote` `16.800s`, `internal/wslock` `21.073s`, `internal/wsproctree` `17.426s`, `internal/holderhub` `45.083s`.
- Independent Round 1 full review (`aede44fc30b8882a82b856ec415156a9ea71ae6f..4444ad74c45b36223919675d3461c10dd8cecffa`, clamped from `:large` to `:medium` due to worker session tier cap, zero escalation signals emitted):
  - `code-review-correctness:medium` (`sliderearmarkclergymanstout`): `clean` (`8662c890-01-findings.md`, receipt `2026-12-24T01:58:54Z`)
  - `code-review-fit:medium` (`tilingultimatelevelshowman`): `clean` (`25a3214c-01-findings.md`, receipt `2026-12-24T01:58:13Z`)
  - `code-review-test:medium` (`verdictladdervalidrailcar`): `clean` (`f2ddf42e-01-findings.md`, receipt `2026-12-24T01:58:33Z`)
  - `code-review-performance:medium` (`wildlandspottingunderlingbarricade`): `clean` (`7212654a-01-findings.md`, receipt `2026-12-24T01:58:36Z`)
- Non-blocking minor notes preserved untouched:
  - `agents-plugin-tool/internal/holderhub/shards_test.go:1459,1526,1558`: comment-only citations reference pre-split `operations.go` (`retireGeneration` is now in `operations_retire.go:283`).
  - `agents-plugin-tool/internal/werk/agent.go:18`: overview comment mentions "model loop" while `(*Agent).loop` moved to `agent_turn.go`.


## Resolution (2026-12-24)

Split 5 oversized Go files into 10 same-package LF-only files <= 30,720 B (T0 transparent, zero behavior change); all 5 packages passed tests, Windows cross-compile/vet passed, and 4-lens read-only review cleared.
