---
title: "internal/wsagent 대형 Go 파일 3종(runner_operations·ephemeral_pool·record) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2B parallel lane (internal/wsagent dedicated trio post-pre-router)"
  261224-refactor-split-wsagent-runner-wave2-batch1: "disjoint sibling files in internal/wsagent"
  261224-refactor-split-wsagent-core-wave2-batch2: "disjoint sibling files in internal/wsagent"
  261224-refactor-split-wsagent-create-tools-startup-wave2: "disjoint sibling files in internal/wsagent"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bf16b662e556a393
sage-review-completeness-reviewed: bf16b662e556a393
completed: 2026-12-24
---

# Split Wave 2 Oversized `internal/wsagent` Go Files (`runner_operations.go`, `ephemeral_pool.go`, `record.go`) `<= 30 KiB`

## Background

Following the merge and `.done/` closure of `pre-router` (`f28decc21eae`), three remaining clean production Go source files under `agents-plugin-tool/internal/wsagent/` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only, zero `.gitattributes` overrides):

- `agents-plugin-tool/internal/wsagent/record.go` (`51,092 B`, `1,112` lines)
- `agents-plugin-tool/internal/wsagent/runner_operations.go` (`46,059 B`, `1,504` lines)
- `agents-plugin-tool/internal/wsagent/ephemeral_pool.go` (`41,461 B`, `1,441` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 3 files mechanically into 7 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with **zero allowlist churn** and **zero `file_io_site:` test-pin churn**.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, JSON tags, on-disk record persistence, approval/control flows, ephemeral-pool execution semantics, and package initialization order verbatim.
- **Zero churn on ALL 5 test pins in `record.go`:**
  - `internal/wsagent/harness_name_scan_test.go:177` (`AgentKindPi` count `1`, `record.go:1103`) and `:182` (`json:"agy_bypass,omitempty"` count `1`, `record.go:207`).
  - `file_io_site:wsagent/record.go:create_temp` pinned by `transcript_hot_path_test.go:26` (`wsagent/record.go:` + `:create_temp`), `pooled_compaction_test.go:255` (`file_io_site:wsagent/record.go:create_temp`), and `cron_seams_test.go:591` (`{"wsagent/record.go:", ":create_temp"}`), all from `writeFileAtomic` / `wsstate.CreateTemp` at `record.go:692–724`.
  - Keeping `L1–451` (incl. `AgyBypass` `L207`), `L692–724` (`writeFileAtomic`), and `L1095–1112` (full `endAgents` doc comment `L1095–1100` + `endAgents`/`AgentKindPi` `L1101–1106` + `topLevelInteractiveLead` `L1108–1112`) inside `record.go`, while extracting the two pure zero-harness-token blocks `L452–691` and `L725–1094`, leaves all 5 pins untouched with every leading doc comment attached to its declaration.
- **Exact 7-file cohesive split layout** (baseline line ranges, raw slice byte counts, and full original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; pruning unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/wsagent/runner_operations.go` (`46,059 B`, `1,504 L`, orig header `L2–19` = `295 B`) -> 2 files `<= 30,720 B`:
     - `runner_operations.go` (`L1–755`, `23,158 B` with existing header): runner operational methods through `L755`.
     - `runner_operations_control.go` (`L756–1504`, `22,901 B` raw + `295 B` orig header = `23,196 B` upper bound): starts at `// AnswerApproval` (`L756`) through `L1504`.
  2. `agents-plugin-tool/internal/wsagent/ephemeral_pool.go` (`41,461 B`, `1,441 L`, orig header `L1–20` = `271 B`) -> 2 files `<= 30,720 B`:
     - `ephemeral_pool.go` (`L1–552`, `18,515 B` with existing header): pool types, slot management, and lifecycle helpers.
     - `ephemeral_pool_exec.go` (`L553–1441`, `22,946 B` raw + `271 B` orig header = `23,217 B` upper bound): starts at `// Execute runs req...` (`L553`) through `L1441`.
  3. `agents-plugin-tool/internal/wsagent/record.go` (`51,092 B`, `1,112 L`, orig header `L3–20` = `309 B`) -> 3 files `<= 30,720 B`:
     - `record.go` (`L1–451` `27,547 B` + `L692–724` `781 B` + `L1095–1112` `846 B` = `29,174 B`, `1,546 B` margin): retains `Record` structs, `AgyBypass` (`L207`), `writeFileAtomic`/`wsstate.CreateTemp` (`L692–724`), and full `endAgents` doc comment + `endAgents`/`AgentKindPi` + `topLevelInteractiveLead` (`L1095–1112`).
     - `record_codec.go` (`L452–691`, `7,864 B` raw + `309 B` orig header = `8,173 B` upper bound): `clearHolderIdle`, `resetHolder`, `UnmarshalJSON`, `MarshalJSON`, `ReadRecord`/`writeRecord`, `recordWritten` (verified zero `harness_name_scan_test.go` hits).
     - `record_live.go` (`L725–1094`, `14,054 B` raw + `309 B` orig header = `14,363 B` upper bound): starts at `// liveWriter keeps...` (`L725`) through `diskHostCopy` (`L1093`, blank `L1094`; verified zero `harness_name_scan_test.go` hits).
- **Non-blocking references:** `261223-bug-agy-mux-worker-recycle-mcp-token-stability` mentions `record.go` only in a T0 documentation note (`L58`, not in `scope.span`); `permissionLegacyDeclarations` (`record_playbook_meta_test.go:102`, `tier_bundle_test.go:647`, `permission_store_test.go:495`) are test fixtures, not live filename checks; historical manifests (`tenant_history/manifest.json`, `historical-summary/wsagent.json`) are frozen snapshots.
- **Rejected alternatives:**
  - A 2-way split of `record.go` moving `writeFileAtomic` or `AgentKindPi` out of `record.go` was rejected because it would churn both `harness_name_scan_test.go` and three `file_io_site:` tests (`transcript_hot_path_test.go`, `pooled_compaction_test.go`, `cron_seams_test.go`).

## Constraints

- `T0 transparent`: zero behavior, JSON tag, on-disk record format, approval/control, or ephemeral-pool semantics changes.
- Every resulting Go file (`runner_operations.go`, `runner_operations_control.go`, `ephemeral_pool.go`, `ephemeral_pool_exec.go`, `record.go`, `record_codec.go`, `record_live.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- Zero edits to `internal/wsagent/harness_name_scan_test.go`, `transcript_hot_path_test.go`, `pooled_compaction_test.go`, `cron_seams_test.go`, `.gitattributes`, or `internal/frontendcontract/testdata/allowlist.tsv`.
- New filenames must not introduce harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract` (2026-12-24, Result): "The pre-router now shares one 300-second caller budget across queueing, startup and classification; a pool-owned launch has its own 300-second limit." — bearing: constrains
- `61c05b10` (2026-12-23, commit): "Relevant-only spawn ordering and projected seed cache across spawn_live.go, spawn_seed.go, spawn_projection.go, and record.go." — bearing: constrains
- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Result): "Wave 1 range sweep established the Wave 2 harness-token verification rule in internal/wsagent/harness_name_scan_test.go." — bearing: constrains
- `a5a14d69` (2026-12-17, commit): "Rejected weakening the harness-name scan or allowlist; keep guards and testwait baselines unchanged." — bearing: constrains
- `e72035b2` (2026-11-29, commit): "Pure intra-package split of runner_conv.go preserving harness_name_scan_test.go ownership and zero behavioral changes." — bearing: supports
- `261118-feat-ws-display-transcript-memory-first` (2026-11-19, commit `c47ac38d`): "Keep kick writes and replay-sensitive record mutations immediate; track ring dirtiness in liveWriter." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 Go files edited and 4 new same-package Go files created under `agents-plugin-tool/internal/wsagent/` (7 resulting files) |
| scope.surface | internal | Intra-package declaration relocation inside `package wsagent` only; zero exported signature, struct-field, or wire changes |
| scope.new_public_symbol | no | Verbatim relocation of existing declarations only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | `Record` JSON tags, `AgyBypass`, approval/control payloads, and ephemeral-pool contracts stay verbatim |
| scope.test_surface | existing | Covered by existing `internal/wsagent` test suite (including `harness_name_scan_test.go`, `transcript_hot_path_test.go`, `pooled_compaction_test.go`, `cron_seams_test.go`) with zero test edits |
| complexity.reuse_points | not-applicable | Pure verbatim intra-package Go relocation with no new abstractions or helpers |
| complexity.side_effect_risk | low | Zero `init()` or cross-file package-var init dependencies; all 5 `record.go` pins remain in `record.go` |
| risk.correctness | low | Verbatim same-package Go split verified by host + Windows `go vet` and `internal/wsagent` tests |
| risk.fit | low | Follows Wave 2 Batch 1A `wsagent` split convention; all 7 files measure `<= 29,174 B` (`<= 30,720 B`) with zero filename collisions |
| risk.test | low | Existing unit and pin tests cover all 3 files directly with zero test file edits required |
| risk.security_or_contract | low | T0 transparent move-only refactor; retains `AgyBypass`, `writeFileAtomic`, `endAgents`/`AgentKindPi`, and `topLevelInteractiveLead` verbatim in `record.go` |

## Phases

### Phase 1: Mechanical split of `runner_operations.go`, `ephemeral_pool.go`, and `record.go`

Out of scope: logic or concurrency changes, `runner_conv.go`, `children.go`, `backend.go`, `codex_mapper.go`, `spawn.go`, `harness_name_scan_test.go`, `transcript_hot_path_test.go`, `pooled_compaction_test.go`, `cron_seams_test.go`, `.gitattributes`, and `allowlist.tsv`.

1. Split all 3 files along the exact comment-attached seams in `## Decisions`, keeping `AgyBypass`, `writeFileAtomic`, and full `endAgents` doc comment + `endAgents`/`AgentKindPi` + `topLevelInteractiveLead` inside `record.go`, preserving doc comments, pruning unused imports manually or via `goimports`, and formatting with `gofmt`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/wsagent/runner_operations*.go internal/wsagent/ephemeral_pool*.go internal/wsagent/record.go internal/wsagent/record_codec.go internal/wsagent/record_live.go` is empty.
   - All 7 resulting files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes (`! grep -l $'\r' internal/wsagent/runner_operations*.go internal/wsagent/ephemeral_pool*.go internal/wsagent/record.go internal/wsagent/record_codec.go internal/wsagent/record_live.go`).
   - `git diff -- internal/wsagent/harness_name_scan_test.go internal/wsagent/transcript_hot_path_test.go internal/wsagent/pooled_compaction_test.go internal/wsagent/cron_seams_test.go internal/frontendcontract/testdata/allowlist.tsv ':(top).gitattributes'` is empty.
   - `go vet ./internal/wsagent` and `GOOS=windows go vet ./internal/wsagent` pass.
   - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.
   - `go test -count=1 ./internal/wsagent/...` (run via `ws/exec.locked`) passes (including `transcript_hot_path_test.go`, `pooled_compaction_test.go`, and `cron_seams_test.go`).

### Result (81dab29718d0) - 2026-12-24

Pure T0 mechanical split landed in `81dab29718d0ffb65f1c0105157d11a9cc9936db` on `impl/develop/yelp-same-mumps` (`4b5ad88b21976e144e5acbb04848e35af212407a..81dab29718d0ffb65f1c0105157d11a9cc9936db`), splitting 3 oversized Go files into 7 cohesive same-package files under `agents-plugin-tool/internal/wsagent/` with unused imports pruned and zero edits to tests, allowlist, or `.gitattributes`:

- `runner_operations.go`: 23,027 B (748 L, CR=0)
- `runner_operations_control.go`: 23,142 B (765 L, CR=0)
- `ephemeral_pool.go`: 18,491 B (548 L, CR=0)
- `ephemeral_pool_exec.go`: 23,062 B (903 L, CR=0)
- `record.go`: 29,108 B (495 L, CR=0) — retains `AgyBypass`, `writeFileAtomic` / `wsstate.CreateTemp`, full `endAgents` doc comment + `AgentKindPi`, and `topLevelInteractiveLead`
- `record_codec.go`: 8,070 B (253 L, CR=0)
- `record_live.go`: 14,250 B (385 L, CR=0)

Verification:
- `gofmt -l` clean; all 7 files `<= 30,720 B` and `CR=0`; guarded files diff empty.
- Exact body equivalence verified against `HEAD` (SHA-256 confirmed by `test` lens; diff is solely the 4 single inter-declaration blank lines trimmed by `gofmt` at split boundaries).
- `go vet ./internal/wsagent` and `GOOS=windows go vet ./internal/wsagent`: clean (exit 0).
- `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: ok (3.661s).
- Pin-file tests (`transcript_hot_path_test.go`, `pooled_compaction_test.go`, `cron_seams_test.go`, `harness_name_scan_test.go`): ok (20.735s).
- Full `go test -count=1 -timeout 20m ./internal/wsagent/...` (`ws/exec.locked`, 615.721s): 3,768/3,769 passed; sole failure `TestPermissionSelectionLoweringRecovery` (`holder census is incomplete`) passed in isolation (0.15s). Earlier default-10m run hit deadline at 601.971s; its 3 early holder-census/debounce failures (`TestRouterExploreDegenerationUnsafeRetrySuppressed`, `TestRouterExploreDegenerationTransportFailure`, `TestCapAbortFenceLiftedByFlushedChildMail`) passed in isolation (3.056s).
- Review (`full` 4-lens, clamped `:large` -> `:medium` to match worker tier `medium`, zero escalation signals) over `4b5ad88b21976e144e5acbb04848e35af212407a..81dab29718d0ffb65f1c0105157d11a9cc9936db`: `correctness` clean (`d077c4c8-01-findings.md`), `fit` clean (`7cc78bb2-01-findings.md`), `test` clean (`87f4e72f-01-findings.md`), `performance` clean (`ef44bdd8-01-findings.md`).

Note: `runner_operations.go:1` header comment and `runner_operations_control.go:765` trailing EOF comment (`// Conversation statuses a State reports.`) were retained verbatim for move-only equivalence.


## Resolution (2026-12-24)

Split runner_operations.go, ephemeral_pool.go, and record.go into 7 same-package Go files (<=30,720 B, LF-only) with zero test/allowlist/.gitattributes edits and clean 4-lens full review.
