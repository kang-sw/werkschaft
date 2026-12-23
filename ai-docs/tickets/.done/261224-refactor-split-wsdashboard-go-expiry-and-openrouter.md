---
title: "wsdashboard Go 대형 파일(자식 만료·OpenRouter 프로브) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 2 (wsdashboard Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1b0ea05968cc946e
sage-review-completeness-reviewed: 1b0ea05968cc946e
completed: 2026-12-24
---

# Split `wsdashboard` Oversized Go Files (`session_archive_child_expiry.go`, `openrouter_probe.go`) `<= 30 KiB`

## Background

Two `>= 60 KiB` Go files in `agents-plugin-tool/internal/wsdashboard/` sit well above the `40 KiB` soft limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`):
- `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go` (`72,718 B`, `2,378` lines)
- `agents-plugin-tool/internal/wsdashboard/openrouter_probe.go` (`69,967 B`, `2,290` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 1 parallel lane 2 splits both files into cohesive same-package Go files `<= 30 KiB` each (`<= 30,720 B`), completely disjoint from `pages.go`, `asset_source_test.go`, and `internal/wsdashboard/assets/`.

## Decisions

- **Pure same-package Go split (`T0 transparent`):** `sessions.db` / `session_archive_catalog` GC marks and `wsmeta.OpenRouterBalanceBucket` / `OpenRouterKeyBalances` persistence contracts (including legacy singleton `UpsertOpenRouterBalanceBucket` and keyed `UpsertOpenRouterKeyBalanceBucket` writes), signatures, and behavior remain identical.
- **`session_archive_child_expiry.go` -> 4 files** (combining proof + run would exceed `30,720 B`):
  1. `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go` (`L1–492`, `14,466 B` / `14.13 KiB`): evidence collection, record parsing, ancestry, and group discovery (`childExpiryEvidence`..`childExpiryGroup`).
  2. `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry_proof.go` (`L493–1156`, `21,660 B` / `21.15 KiB`): proof, release veto/readiness, retired lead, and quarantine release (`childGroupProof`..`releaseQuarantinedChildGroup`).
  3. `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry_run.go` (`L1157–1544`, `10,802 B` / `10.55 KiB`): `expireChildGroup`.
  4. `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry_retry.go` (`L1545–2378`, `25,790 B` / `25.19 KiB`): retry freshness, mark rotation, proof revalidation, and KV group checks (`sameReplyIDSet`..`childKVGroupBlocked`).
- **`openrouter_probe.go` -> 4 files** (combining schedule + exec is `29,528 B` before imports, leaving too little headroom under `30,720 B`):
  1. `agents-plugin-tool/internal/wsdashboard/openrouter_probe.go` (`L1–741`, `22,327 B` / `21.80 KiB`): constants, store interfaces, state structs, pruning, shared credential sync, and summaries (package-level constants, `openRouterMetaStore`..`notePiOpenRouterSlotWithExpiry`).
  2. `agents-plugin-tool/internal/wsdashboard/openrouter_probe_schedule.go` (`L742–1206`, `15,779 B` / `15.41 KiB`): scheduling, recheck, and coalescing (`recheckPiOpenRouter`..`coalescedPiProbeResult`).
  3. `agents-plugin-tool/internal/wsdashboard/openrouter_probe_exec.go` (`L1207–1663`, `13,749 B` / `13.43 KiB`): `executeOpenRouterProbeWithContext`.
  4. `agents-plugin-tool/internal/wsdashboard/openrouter_probe_discovery.go` (`L1664–2290`, `18,112 B` / `17.69 KiB`): rail projections and Pi discovery worker/listener (`openRouterRailProjection`..`runPiOpenRouterDiscoveryPass`).

- **(6932) Comment-preserving cut correction (auto-confirmed technical grounding):** Keep leading declaration comments and section banners with their declarations or sections rather than leaving them at preceding file tails. Corrected ranges and raw slice byte counts above preserve all declarations, filenames, phase goals, and size limits. Evidence: agents-plugin-tool/internal/wsdashboard/openrouter_probe.go#L742-L744, agents-plugin-tool/internal/wsdashboard/openrouter_probe.go#L1664-L1666.
  - Rejected: literal cuts detaching declaration documentation or section banners.

## Constraints

- `T0 transparent`: zero behavior, signature, JSON-tag, or persistence-contract changes.
- Zero edits to `pages.go`, `asset_source_test.go`, `internal/wsdashboard/assets/`, or `.gitattributes`.
- Each resulting file must measure `<= 30,720 B` (`30 KiB`, including its `package` and `import` header).
- Zero code/test filename pins exist; update doc references in `ai-docs/manuals/ws-mcp.md:360,546` on contact only if symbol/file descriptions drift.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261220-feat-openrouter-weekly-limit-7d-graph (2026-12-21, Result (ebbae81525d7) - 2026-12-21): "Successful, current OpenRouter probes now publish one weekly window per opaque key. Each key uses the provider’s `usage_weekly / limit` ratio, capped at 100%, and retains at most 12,500 samples over 3" — bearing: constrains
- c4c58065a27e (2026-12-20, commit): "Assigned leaf implements (6241), (6242), (6245), and (6246) on existing st.quota and quotaHistory adapters; persistence, tests, frontend, ticket updates, live operations, branch changes and integratio" — bearing: constrains
- 6bdf890e6fa4 (2026-12-18, commit): "Ticket 261217 sync (5830): preserve eligible hot and archived closed children standalone and in closed lead groups, with key-store absence, durable/support/runtime/clock vetoes, fresh inbox probes, fu" — bearing: constrains
- 98f4a606aa99 (2026-12-20, commit): "Keep the fingerprint stable for cost attribution when probe eligibility changes. Check the cached expiry at use time with the same clock as the caller." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe.go |
| scope.surface | internal | agents-plugin-tool/internal/wsdashboard/session_archive_expiry.go#L731-L789; agents-plugin-tool/internal/wsdashboard/plan_usage.go#L1286-L1286 |
| scope.new_public_symbol | no | Decisions: preserve existing exported and unexported symbols |
| scope.new_type_contract | no | Decisions: preserve existing JSON, type, wire, store, and runtime contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry_test.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe_test.go |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/session_archive_expiry.go#L731-L789; agents-plugin-tool/internal/wsdashboard/plan_usage.go#L1286-L1286 |
| complexity.side_effect_risk | moderate | Expiry release, GC marks, legacy and keyed OpenRouter balance writes declarations move; agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe.go |
| risk.correctness | moderate | Verbatim split requires complete declarations, attached comments, imports or fragment order; agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe.go |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; umbrella 261127 Decisions; this ticket Decisions and Phase 1 enumerate mappings |
| risk.test | moderate | Phase 1 lists existing regression commands; behavior suites are not run during ticket preparation; agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry_test.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe_test.go |
| risk.security_or_contract | moderate | Preserve all existing contracts for Expiry release, GC marks, legacy and keyed OpenRouter balance writes; agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go; agents-plugin-tool/internal/wsdashboard/openrouter_probe.go |

## Phases

### Phase 1: Split `session_archive_child_expiry.go` and `openrouter_probe.go` `<= 30 KiB`

Move declarations verbatim into the 8 same-package files listed under `## Decisions`, adding minimal `package wsdashboard` and `import (...)` headers to the 6 new files and trimming unused imports from the 2 base files.

Out of scope: edits to `pages.go`, `asset_source_test.go`, `internal/wsdashboard/assets/`, `.gitattributes`, or any unrelated logic/naming changes.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
2. `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run 'ChildExpiry|ArchiveExpiry|RetiredLead|SessionGC|OpenRouter')`
3. `(cd agents-plugin-tool && go test -race -count=1 ./internal/wsdashboard -run 'ChildExpiry|ArchiveExpiry|RetiredLead|SessionGC|OpenRouter')`
4. `(cd agents-plugin-tool && go test -short -count=1 ./internal/wsdashboard)` (run via `ws/exec.locked`)
5. Confirm `wc -c <= 30,720 B` on all 8 files.

### Result (e5846db7) - 2026-12-24

- **Landed commits (`532b9759..e5846db7` on `impl/develop/glare-decal-boxy`):**
  - `393021b7`: Split `agents-plugin-tool/internal/wsdashboard/session_archive_child_expiry.go` verbatim into 4 same-package files: `session_archive_child_expiry.go` (`14,420 B`), `session_archive_child_expiry_proof.go` (`21,790 B`), `session_archive_child_expiry_run.go` (`10,977 B`), and `session_archive_child_expiry_retry.go` (`25,984 B`), removing only the unused `wslive` import from the base file.
  - `73ddf20c`: Split `agents-plugin-tool/internal/wsdashboard/openrouter_probe.go` verbatim into 4 same-package files: `openrouter_probe.go` (`22,315 B`), `openrouter_probe_schedule.go` (`15,905 B`), `openrouter_probe_exec.go` (`13,901 B`), and `openrouter_probe_discovery.go` (`18,271 B`), preserving leading declaration comments at the schedule and discovery cuts per `(6932)` and removing only the unused `strings` import from the base file.
  - `e5846db7`: Updated the two drifted child-expiry file lists in `ai-docs/manuals/ws-mcp.md:360-361,548-550` to enumerate all four `session_archive_child_expiry*.go` files. (Note: `e5846db7`'s commit AI Context inadvertently listed `rotateExpiryPartial` as moved; its definition remains unchanged in `session_archive_expiry.go:381`, with only its call sites moving to `_run.go`/`_retry.go`.)
- **Verification (all passed on `e5846db7`):**
  - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`: pass (exit 0)
  - `gofmt -l` across all 8 split files: clean (0 files)
  - `wc -c` across all 8 split files: all `<= 30,720 B` (max `25,984 B`)
  - Verbatim body equivalence vs base `532b9759`: exact match on both source files
  - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run 'ChildExpiry|ArchiveExpiry|RetiredLead|SessionGC|OpenRouter')`: pass (`16.166s`, exit 0)
  - `(cd agents-plugin-tool && go test -race -count=1 ./internal/wsdashboard -run 'ChildExpiry|ArchiveExpiry|RetiredLead|SessionGC|OpenRouter')`: pass (`128.851s`, exit 0)
  - `(cd agents-plugin-tool && go test -short -count=1 ./internal/wsdashboard)` (via `ws/exec.locked`): pass (`252.606s`, exit 0)
- **Review:** Lead-selected `full` (4-lens `:large` read-only) review over `532b9759..e5846db7` cleared with zero Critical/Important findings (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`; only Minor note on `e5846db7` commit message wording above; zero `escalation:` signals).
- **Decisions:** Pure `T0 transparent` mechanical split; zero edits to `pages.go`, `asset_source_test.go`, `assets/`, `.gitattributes`, or warm-branch overlap files.
