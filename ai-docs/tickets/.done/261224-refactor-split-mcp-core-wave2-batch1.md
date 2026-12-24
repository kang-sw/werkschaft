---
title: "internal/mcp 대형 Go 파일 3종(session_state·server_fs·implement_resolver) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 1 (internal/mcp Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: df729b7cc195d7e9
sage-review-completeness-reviewed: df729b7cc195d7e9
completed: 2026-12-24
---

# Split Oversized `internal/mcp` Core Go Files (`session_state.go`, `server_fs.go`, `implement_resolver.go`) `<= 30 KiB`

## Background

Three clean production Go files under `agents-plugin-tool/internal/mcp/` exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) and combine distinct storage, handler, matcher, and planning responsibilities on `develop @ 86b6c5b7a072`:

- `agents-plugin-tool/internal/mcp/session_state.go` (`60,844 B`, `1,515` lines)
- `agents-plugin-tool/internal/mcp/server_fs.go` (`55,665 B`, `1,881` lines)
- `agents-plugin-tool/internal/mcp/implement_resolver.go` (`50,243 B`, `1,164` lines)

Under Owner decisions `(6927)=a` (Bucket A production-first 2-wave split, expanding to `35–60 KiB` in Wave 2) and `(6928)=a` (3–5 file disjoint parallel child tickets under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 1 splits these 3 files mechanically into 9 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior or contract changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, package initialization order, MCP tool schemas, wire shapes, JSON tags, error messages, and on-disk formats verbatim.
- **Exact 9-file cohesive split layout** (baseline line ranges and raw slice byte counts verified on `develop @ 061022eec661`, unchanged from `86b6c5b7a072`; boundaries adjusted to keep leading declaration comments and section banners attached to their declarations):
  1. `agents-plugin-tool/internal/mcp/session_state.go` (`60,844 B`, `1,515 L`) -> 3 files `<= 30,720 B`:
     - `session_state.go` (`L1–617`, `27,957 B` with existing header): todo types/ops/render (`L1–415`) and implement-todo verdict builders & clauses (`L416–617`).
     - `session_state_store.go` (`L619–977`, `13,092 B` raw + `~128 B` minimal header `~= 13.2 KiB`): `store-bound read-modify-write wrappers` banner (`L619`), `mutateRecord` doc comment (`L621–626`), and `sessionStore` read/mutate/agenda/todo persistence.
     - `session_state_handlers.go` (`L979–1515`, `19,793 B` raw + `~116 B` minimal header `~= 19.9 KiB`): `MCP handlers` banner (`L979–985`), `sessionStateKey` doc comment (`L987`), `sessionStateKey`, `handleAgenda*`, `handleEnter*`, `handleTodo*`.
  2. `agents-plugin-tool/internal/mcp/server_fs.go` (`55,665 B`, `1,881 L`) -> 3 files `<= 30,720 B` (siblings `server_fs_image.go`, `server_fs_read.go`, `server_fs_write.go` exist; zero collision with `_match.go`/`_walk.go`):
     - `server_fs.go` (`L1–563`, `18,590 B` with existing header): constants/vars, `callFS`, path resolution, `fsLimits`/`fsBudget`, `fsReadJSON`.
     - `server_fs_match.go` (`L565–1032`, `12,373 B` raw + `~272 B` minimal header `~= 12.6 KiB`): `fsBasenameMatcher` doc comment (`L565`), pattern matching helpers, `fsDisplayPath`, `fsGrep`.
     - `server_fs_walk.go` (`L1034–1881`, `24,700 B` raw + `~316 B` minimal header `~= 25.0 KiB`): `fsCheckOpened`, directory walk, list, glob, and grep option parsing.
  3. `agents-plugin-tool/internal/mcp/implement_resolver.go` (`50,243 B`, `1,164 L`) -> 3 files `<= 30,720 B`:
     - `implement_resolver.go` (`L1–481`, `19,164 B` with existing header): types, input/target/policy parsers, and route-facts loader.
     - `implement_resolver_branch.go` (`L483–707`, `10,604 B` raw + `~120 B` minimal header `~= 10.7 KiB`): `branchDivergenceFromMergeRoot` doc comment (`L483–486`), git branch divergence/observation, `resolveImplement`, `normalizeImplementFacts`.
     - `implement_resolver_plan.go` (`L709–1164`, `20,473 B` raw + `~60 B` minimal header `~= 20.5 KiB`): `implementReviewAllocNone` doc comment (`L709`), review allocation, branch plan, and next-instruction rendering.
- **Rejected alternatives:**
  - 2-way splits of `session_state.go` (`L627–1515` = `32,399 B`), `server_fs.go` (`L860–1881` = `29,875 B` before header), or `implement_resolver.go` (`L487–1164` = `30,783 B`) exceed or crowd the `30,720 B` ceiling once `package`/`import` headers are added.
  - Including `internal/mcp/config_registry.go` (`47,315 B`) in Batch 1 was deferred to MCP Batch 2 because `AGENTS.md` binds it to `ai-docs/manuals/config-settings-ui.md`.
- **Explicitly excluded (live `ready/` overlaps & generated code):** `internal/mcp/server_dispatch.go` (`#320`), `internal/mcp/dashboard_sessions.go` (`261214`), `internal/mcp/config_tuning_catalog.go` (`261212`), and `internal/mcp/tools_generated.go` (generated).

## Constraints

- `T0 transparent`: zero behavior, signature, MCP tool schema, JSON-tag, or wire/store changes.
- Every resulting Go file (`session_state*.go`, `server_fs.go`, `server_fs_match.go`, `server_fs_walk.go`, `implement_resolver*.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt`.
- Zero `.gitattributes`, `allowlist.tsv`, or `tools_generated.go` edits.
- Leave synthetic temp-dir filename literal `"server_fs.go"` in `agents-plugin-tool/internal/mcp/server_fs_test.go:518,531` untouched.
- Ensure no new file triggers `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- 2b3307fc4e (2026-11-29, commit): "Wave 1 Track M1-B of 261127 split internal/mcp/server_schemas.go (4 files, 16.8-30.4 KiB) and server_dispatch.go (4 files) below 40 KiB" — bearing: supports
- 6b27aa847c (2026-12-24, commit): "261223-refactor-ticket-handler-unification updated missing-route-facts guidance strings in internal/mcp to point at ticket-handler populate-facts" — bearing: constrains
- 25d2e61a6e (2026-12-23, commit): "added bounded regexcache LRU and wired dynamic compile sites in internal/mcp/server_fs.go" — bearing: constrains
- 260627-feat-enter-implement-deterministic-verdict-engine (2026-06-27, Result): "private Go resolver logic behind ws.enter.implement for normalized target + facts + policy input in implement_resolver.go and session_state.go" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 source files edited and 6 new same-package Go files created under agents-plugin-tool/internal/mcp/ (9 resulting files) |
| scope.surface | internal | intra-package declaration relocation inside package mcp only; zero exported signature, MCP schema, or wire changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, JSON schemas, MCP tool schemas, or on-disk store formats |
| scope.test_surface | existing | covered by existing internal/mcp tests (session_state_test.go, agenda_readback_test.go, server_fs_test.go, implement_resolver_test.go) plus TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or shared helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-boundary package-level var init dependencies across all 3 files; zero harness_name_scan_test.go allowlist sites move |
| risk.correctness | low | pure same-package Go relocation verified by host + Windows go vet and -race tests; compiler enforces imports and symbol resolution |
| risk.fit | low | follows Wave 1 261127 mechanical split pattern; non-colliding sibling filenames verified; all 9 comment-preserving slices estimate <= 28.0 KiB (<= 30,720 B) |
| risk.test | low | existing unit and -race suites cover Session/Agenda/Todo/FS/Implement paths; zero test edits (server_fs_test.go:518,531 untouched) |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero auth, path-guard, MCP schema, or store contract changes |

## Phases

### Phase 1: Split `session_state.go`, `server_fs.go`, and `implement_resolver.go` Into 9 Cohesive Files `<= 30 KiB`

Move declarations verbatim from the 3 target files under `agents-plugin-tool/internal/mcp/` into the 9 same-package files specified in `## Decisions`, adding minimal `package mcp` and `import (...)` headers to the 6 new files, trimming unused imports in the 3 original files, and keeping leading doc comments attached to their declarations.

Out of scope: logic changes, symbol renames, `config_registry.go`, `live_snapshot.go`, `session_migration_stores.go`, `dashboard_page.go`, `worktree_release.go`, warm-branch/live-`ready/` excluded files, and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/mcp)` and `(cd agents-plugin-tool && GOOS=windows go vet ./internal/mcp)`
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent)`
3. `(cd agents-plugin-tool && go test -race -count=1 -timeout 40m ./internal/mcp)` (run via `ws/exec.locked`; per `gotcha.mcp-race-timeout-40m`, full `-race` takes ~20.5m and needs `-timeout 40m`; if full `-race` hits a pre-existing unrelated failure/timeout, run non-race full package plus targeted `-race` on `Session|Agenda|Todo|FS|Implement`)
4. Confirm `gofmt -l` is clean and `wc -c <= 30,720` on all 9 files (`session_state.go`, `session_state_store.go`, `session_state_handlers.go`, `server_fs.go`, `server_fs_match.go`, `server_fs_walk.go`, `implement_resolver.go`, `implement_resolver_branch.go`, `implement_resolver_plan.go`).

### Result (68a2e52446) - 2026-12-24

- Split the 3 oversized `agents-plugin-tool/internal/mcp/` production files verbatim into 9 cohesive same-package Go files (all `<= 30,720 B`, LF-only `CR=0`, `gofmt -l` clean, zero `func init()` or relocated package-level `var`s, unused `io/fs` import trimmed from `server_fs.go`):
  - `session_state.go`: `27,808 B` (`609 L`)
  - `session_state_store.go`: `13,220 B` (`371 L`)
  - `session_state_handlers.go`: `19,918 B` (`549 L`)
  - `server_fs.go`: `18,456 B` (`557 L`)
  - `server_fs_match.go`: `12,636 B` (`486 L`)
  - `server_fs_walk.go`: `24,996 B` (`869 L`)
  - `implement_resolver.go`: `19,081 B` (`477 L`)
  - `implement_resolver_branch.go`: `10,714 B` (`236 L`)
  - `implement_resolver_plan.go`: `20,533 B` (`464 L`)
- Left `server_fs_test.go:518,531` synthetic `"server_fs.go"` literals, `.gitattributes`, `allowlist.tsv`, and `tools_generated.go` untouched.
- Verification:
  - `go vet ./internal/mcp` and `GOOS=windows go vet ./internal/mcp`: PASS
  - `go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent`: PASS (`2.936s`)
  - `gofmt -l`, `CR=0`, `<= 30,720 B`, and verbatim body preservation vs `HEAD`: PASS
  - `go test -race -count=1 -timeout 40m ./internal/mcp` (`exec_dicing-budget-average`): hit 40m timeout at `TestWhiteboardExecuteRecoveryClosure` under 8-lane Wave 2 load (0 `DATA RACE`, 0 failures before final 20s)
  - `go test -race -count=1 -run 'Session|Agenda|Todo|FS|Implement' -timeout 15m ./internal/mcp` (`exec_triumph-scrabble-cadillac`): 0 `DATA RACE`, 1 transient `git hash-object: signal: segmentation fault` in `TestTrackerSessionCheckRunsAtLeadSessionStartWithKnobOff`; isolated `-race` re-run PASS (`12.913s`)
  - `go test -count=1 -timeout 20m ./internal/mcp` (`exec_uneasily-justifier-hypnotist`): hit 20m timeout at `TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias` under 8-lane load (0 failures before timeout)
  - Isolated non-race cutoff tail tests (`TestWhiteboardExecuteRecovery{Quota,Transfer,PrunedKey,Closure}` and `TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias`): PASS (`48.808s`)
- Review (`full` 4-lens clamped to `:medium` matching worker tier, `d593496c5a299abf4e2ef8cb02ce155fc6025019..68a2e52446215114d1556adc5bb878742617efed`):
  - `code-review-correctness:medium` (`d19fdc9c-01-findings.md`): clean, read-only receipt recorded
  - `code-review-fit:medium` (`dfac1f80-01-findings.md`): clean, read-only receipt recorded
  - `code-review-test:medium` (`027e4d5a-01-findings.md`): clean, read-only receipt recorded
  - `code-review-performance:medium` (`4578e595-01-findings.md`): clean, read-only receipt recorded
  - No `escalation:` emitted.


## Resolution (2026-12-24)

Split session_state.go, server_fs.go, and implement_resolver.go verbatim into 9 cohesive <= 30,720 B LF-only Go files (68a2e52446); 4-lens read-only review clean.
