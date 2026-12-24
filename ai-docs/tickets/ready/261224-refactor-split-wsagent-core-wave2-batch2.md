---
title: "internal/wsagent 대형 Go 파일 5종(session_migration_jobs·account_slots·support·pirpc_mapper·stop_tree) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 2 (internal/wsagent Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bd3c3dc5fefb19b1
sage-review-completeness-reviewed: bd3c3dc5fefb19b1
---

# Split Oversized `internal/wsagent` Core Go Files (`session_migration_jobs.go`, `account_slots.go`, `support.go`, `pirpc_mapper.go`, `stop_tree.go`) `<= 30 KiB`

## Background

Five clean production Go files under `agents-plugin-tool/internal/wsagent/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero live `ready/` overlaps, zero `file_io_site:` pins, zero `.gitattributes` overrides, and zero required `harness_name_scan_test.go` allowlist edits on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/internal/wsagent/session_migration_jobs.go` (`47,214 B`, `1,572` lines)
- `agents-plugin-tool/internal/wsagent/account_slots.go` (`45,983 B`, `1,338` lines)
- `agents-plugin-tool/internal/wsagent/support.go` (`45,786 B`, `1,315` lines)
- `agents-plugin-tool/internal/wsagent/pirpc_mapper.go` (`41,658 B`, `1,350` lines)
- `agents-plugin-tool/internal/wsagent/stop_tree.go` (`38,929 B`, `1,113` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 2 splits these 5 files mechanically into 10 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change.

Excluded from this ticket:
- `runner_operations.go` (`46,059 B`): overlaps live `ready/` ticket `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract`.
- `record.go` (`51,092 B`): carries live `file_io_site:` (`wsagent/record.go:*:create_temp`) and `harness_name_scan_test.go` pins; reserved for a dedicated pinned ticket.
- `runner.go`, `runner_conv_input.go`, `runner_events.go`: covered by Wave 2 Batch 1A ticket `261224-refactor-split-wsagent-runner-wave2-batch1` (pending `261224-refactor-split-wsagent-runner-wave2-batch1`).

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Pure intra-package Go declaration moves (`package wsagent`) with zero changes to exported symbols, persistence shapes, tracker events, or config manifests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Pure mechanical same-package declaration moves only — zero logic, signature, concurrency, error-string, or behavioral edits.
- Every modified and newly created file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents.
- **Zero `harness_name_scan_test.go` churn invariant:**
  1. For `support.go`, cut **at or after `L780`** (`// SelectAnswer...`) so all 3 allowlisted sites (`support.go:492`, `:650`, `:777` matching `harness_name_scan_test.go:147-148`) remain in `support.go`.
  2. For `pirpc_mapper.go`, the new sibling filename **must keep the `pirpc_` prefix** (e.g. `pirpc_mapper_events.go`) so it stays matched by `adapterOwned` at `internal/wsagent/harness_name_scan_test.go:281`.
  3. All other new sibling filenames must contain no harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Do not modify `runner_operations.go`, `record.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Affected Files

- `agents-plugin-tool/internal/wsagent/session_migration_jobs.go` -> `session_migration_jobs.go` + `session_migration_jobs_state.go`
- `agents-plugin-tool/internal/wsagent/account_slots.go` -> `account_slots.go` + `account_slots_conversations.go`
- `agents-plugin-tool/internal/wsagent/support.go` -> `support.go` + `support_answers.go`
- `agents-plugin-tool/internal/wsagent/pirpc_mapper.go` -> `pirpc_mapper.go` + `pirpc_mapper_events.go`
- `agents-plugin-tool/internal/wsagent/stop_tree.go` -> `stop_tree.go` + `stop_tree_ops.go`

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a Bucket A production-first 2-wave split (Wave 2 35-60 KiB) and (6928)=a small 3-5 file parallel child tickets, target <= 30 KiB, T0 transparent." — bearing: supports
- 91b8642edf32 (2026-12-18, commit): "Preserve explicit pi->pi-rpc alias and stored legacy pi->werk redirect; filter disabled harnesses without rewriting saved selections." — bearing: constrains
- 0f69f992df28 (2026-12-18, commit): "Shared degenerationSegments helper and pirpcMessageUpdate decode shape owned independently by mapper and audit; keep latched suppression ahead of hot-path delta decode." — bearing: constrains
- 1b62b84dab0c (2026-11-30, commit): "Harness-name boundary preserved: common code routes AgY OS-keychain default slot via LifecyclePolicy and Pi RPC auth preflight via accountSlotAuthChecker." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 existing files (`session_migration_jobs.go`, `account_slots.go`, `support.go`, `pirpc_mapper.go`, `stop_tree.go`) -> 10 files under `agents-plugin-tool/internal/wsagent/` |
| scope.surface | internal | intra-package `package wsagent` declaration moves only; zero exported API or cross-module contract changes |
| scope.new_public_symbol | no | pure mechanical declaration moves; no new exported identifiers |
| scope.new_type_contract | no | zero new types, persistence formats, tracker events, or config manifests |
| scope.test_surface | existing | 677 existing `*_test.go` files in `internal/wsagent` (including `harness_name_scan_test.go`) plus `wstestutil` guards; no new test files |
| complexity.reuse_points | not-applicable | mechanical file split only; no new helpers or logic reuse paths |
| complexity.side_effect_risk | low | pure intra-package Go moves verified by compiler; zero logic, lock, I/O, or allowlist changes |
| risk.correctness | moderate | `support.go` cut must stay at or after `L780` to preserve 3 pinned sites (`:492/:650/:777`), and `pirpc_mapper` sibling must keep `pirpc_` prefix for `adapterOwned` (`:281`) |
| risk.fit | low | directly implements Owner `(6927)=a` and `(6928)=a` under `261127`; excludes `runner_operations.go`, `record.go`, and Batch 1A runner files |
| risk.test | low | zero test file edits required; `go test ./internal/wsagent` (including `TestCommonCodeHasNoHarnessNameBranch`) and `wstestutil` guards verify cleanly |
| risk.security_or_contract | low | T0 transparent mechanical split; zero wire, persistence, or harness-allowlist contract changes |

## Phases

### Phase 1: Mechanically split the 5 `internal/wsagent` Go files `<= 30 KiB`

Move cohesive declaration blocks into same-package sibling files with minimal trimmed imports and zero behavior change:

1. **`session_migration_jobs.go` (`47,214 B`, `1,572` lines, `package`+`import` header `216 B` at `L1..16`):**
   - Retain `L1..827` (`24,844 B`) in `session_migration_jobs.go` (or alt `L1..761` = `23,044 B`).
   - Move `L828..1572` (`22,370 B`, starting at `// transitionJobPhaseLocked...` attached to `L830`) into `session_migration_jobs_state.go` (`<= 22,586 B` upper bound).
2. **`account_slots.go` (`45,983 B`, `1,338` lines, `package`+`import` header `328 B` at `L1..16`, `329 B` incl. blank `L17`):**
   - Retain `L1..806` (`28,766 B`; alt `L1..735` = `26,298 B` for extra headroom) in `account_slots.go`.
   - Move `L807..1338` (`17,217 B`, starting at `// AccountSlotConversations...` attached to `L811`; alt `L736..1338` = `19,685 B`) into `account_slots_conversations.go` (`<= 17,546 B` / alt `<= 20,014 B` upper bound).
3. **`support.go` (`45,786 B`, `1,315` lines, `package`+`import` header `331 B` at `L1..20`, `332 B` incl. blank `L21`):**
   - Retain `L1..779` (`26,409 B`) in `support.go` — keeps all 3 `harness_name_scan_test.go:147-148` pinned sites (`:492`, `:650`, `:777`) intact.
   - Move `L780..1315` (`19,377 B`, starting at `// SelectAnswer...` attached to `L781`) into `support_answers.go` (`<= 19,709 B` upper bound).
4. **`pirpc_mapper.go` (`41,658 B`, `1,350` lines, `package`+`import` header `220 B` at `L1..16`, `221 B` incl. blank `L17`):**
   - Retain `L1..667` (`19,679 B`; alt `L1..732` = `21,920 B`) in `pirpc_mapper.go`.
   - Move `L668..1350` (`21,979 B`, starting at `func (m *pirpcMapper) handleMessageUpdate`; alt `L733..1350` = `19,738 B`) into `pirpc_mapper_events.go` (`<= 22,200 B` upper bound; keeps `pirpc_` prefix for `adapterOwned`).
5. **`stop_tree.go` (`38,929 B`, `1,113` lines, `package`+`import` header `122 B` at `L1..11`, `123 B` incl. blank `L12`):**
   - Retain `L1..529` (`18,821 B`; alt `L1..480` = `17,250 B`) in `stop_tree.go`.
   - Move `L530..1113` (`20,108 B`, starting at `// treeStopOp...` attached to `L534`) into `stop_tree_ops.go` (`<= 20,231 B` upper bound).

## Verification

1. Byte-size & LF check on all 10 modified/created files: every file `<= 30,720 B` (`wc -c`) and zero CRLF bytes.
2. `gofmt -l` on all 10 files returns empty output, and `go vet ./internal/wsagent` passes cleanly.
3. Run targeted Go test suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `go test ./internal/wsagent` (includes `TestCommonCodeHasNoHarnessNameBranch`)
   - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`
