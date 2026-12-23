---
title: "frontendcontract jstestwait.go 및 wsext supervisor.go 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 3 (frontendcontract & wsext Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bb8f40f67b91d7a3
sage-review-completeness-reviewed: bb8f40f67b91d7a3
completed: 2026-12-24
---

# Split `frontendcontract/jstestwait.go` and `wsext/supervisor.go` `<= 30 KiB`

## Background

Two remaining splittable `>= 60 KiB` Go files across `agents-plugin-tool/internal/` exceed the `40 KiB` soft limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`):
- `agents-plugin-tool/internal/frontendcontract/jstestwait.go` (`74,456 B`, `2,872` lines)
- `agents-plugin-tool/internal/wsext/supervisor.go` (`66,458 B`, `2,262` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 1 parallel lane 3 splits both files into cohesive same-package Go files `<= 30 KiB` each (`<= 30,720 B`). (`agents-plugin-tool/internal/wsholder/holder.py` is explicitly excluded: single-file `//go:embed` pinned, `.gitattributes:72` `120K`, legacy production launch disabled via `ErrLegacyLaunchDisabled`.)

## Decisions

- **Pure same-package Go splits (`T0 transparent`):** `JSTestwaitSite` JSON tags and `wsext` Row 64 wire contracts (`ai-docs/manuals/release-compatibility.md:226`) remain verbatim and unchanged.
- **`internal/frontendcontract/jstestwait.go` -> 4 files:**
  1. `agents-plugin-tool/internal/frontendcontract/jstestwait.go` (`L1–909`, `23,584 B` / `23.03 KiB`): constants, public types (`JSTestwaitInput`/`Site`/`Scan`), source discovery, Go inline JS extraction, worker pool, and raw marker lexer.
  2. `agents-plugin-tool/internal/frontendcontract/jstestwait_scope.go` (`L910–1747`, `21,610 B` / `21.10 KiB`): scope/binding analyzer and expression/timeout helpers (`jsBinding`..`findTimeoutProperty`).
  3. `agents-plugin-tool/internal/frontendcontract/jstestwait_calls.go` (`L1748–2329`, `17,312 B` / `16.91 KiB`): call classifiers, location/marker matching, and formatting (classifier maps beginning with `playwrightTimeoutMethods`, then `isVMCall`..`sanitizeKeyToken`).
  4. `agents-plugin-tool/internal/frontendcontract/jstestwait_fallback.go` (`L2330–2872`, `11,950 B` / `11.67 KiB`): fallback JS parser helpers (`parseJSTestwaitFallback`..`findClassLiteralEnd`).
- **`internal/wsext/supervisor.go` -> 3 files:**
  1. `agents-plugin-tool/internal/wsext/supervisor.go` (`L1–792`, `25,617 B` / `25.02 KiB`): types, options, `Supervisor` struct, constructor, and public API (`Register`..`runner`).
  2. `agents-plugin-tool/internal/wsext/supervisor_runner.go` (`L793–1742`, `26,479 B` / `25.86 KiB`): `pluginRunner` struct, startup/initialize, stderr reading, inbound request/notification handlers, and auth helpers (`pluginRunner`..`cancelChallengeOnTimeout`).
  3. `agents-plugin-tool/internal/wsext/supervisor_lifecycle.go` (`L1743–2262`, `14,362 B` / `14.03 KiB`): ping/idle/exit loops, shutdown, and config-update locking/feedback (`pingLoop`..`restartConfigGeneration`).

- **(6933) Comment-preserving cut correction (auto-confirmed technical grounding):** Keep leading declaration comments and section banners with their declarations or sections rather than leaving them at preceding file tails. Corrected ranges and raw slice byte counts above preserve all declarations, filenames, phase goals, and size limits. Evidence: agents-plugin-tool/internal/frontendcontract/jstestwait.go#L910-L912, agents-plugin-tool/internal/frontendcontract/jstestwait.go#L1748-L1750, agents-plugin-tool/internal/frontendcontract/jstestwait.go#L2330-L2335.
  - Rejected: literal cuts detaching declaration documentation or section banners.

## Constraints

- `T0 transparent`: zero behavior, signature, JSON-tag, or wire-contract changes.
- Each resulting file must measure `<= 30,720 B` (`30 KiB`, including its `package` and `import` header).
- Zero code/test filename pins apply (`agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go:997` pins `internal/wslock/supervisor.go`, not `internal/wsext/supervisor.go`).
- Update drifted file/line citations in `ai-docs/manuals/release-compatibility.md:226` Row 64 on contact after moving `wsext/supervisor.go` sections.
- No `.gitattributes` edits.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 00f9a58524d8 (2026-12-21, commit): "Governing constraints: ticket 261221 decisions 8/13 and lead assignment fixing two confirmed gaps in d08a43749 cursor fence — (1) dispatchRequest spawned handler goroutines before the runner registere" — bearing: constrains
- 261221-feat-ext-mail-local-archive (2026-12-21, commit): "Governing constraints (ticket 261221-feat-ext-mail-local-archive, decisions 5488/5494/5484/5486): additive T0/T1 capability handshake; metadata-only RPC frames under the existing 4 MiB cap; no arbitra" — bearing: constrains
- 665721f1935e (2026-12-14, commit): "Bounded streaming worker pool (4 workers with atomic.Int64 index and perUnit slice) keeps peak AST/sourcemap residency O(workers) instead of retaining all 1,287 parsed units via ParseAll and eliminate" — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, commit): "Owner (6927)=a: Bucket A production-first 2-wave split (Wave 1 >= 60 KiB, Wave 2 35-60 KiB; Bucket B tests deferred due to testwait/jstestwait baseline pins)." — bearing: constrains
- c28a0afa9d47 (2026-12-03, commit): "Use an atomic closed flag to remove runner-to-supervisor lock acquisition while preserving duplicate-registration serialization; deterministic lock ordering and concurrent Register/RPC tests cover it." — bearing: constrains
- 503f995894b1 (2026-12-03, commit): "w5090 passed TestTestwaitRatchet, wsext and wsi18n short suites, plus targeted MCP dashboard catalog/description checks after regenerating package assets." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/frontendcontract/jstestwait.go; agents-plugin-tool/internal/wsext/supervisor.go |
| scope.surface | cross-module | agents-plugin-tool/internal/wsdashboard/extension_host.go#L229-L240; agents-plugin-tool/internal/wsdashboard/extension_routes.go#L799-L867 |
| scope.new_public_symbol | no | Decisions: preserve existing exported and unexported symbols |
| scope.new_type_contract | no | Decisions: preserve existing JSON, type, wire, store, and runtime contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/frontendcontract/jstestwait_test.go#L60-L105; agents-plugin-tool/internal/wsext/supervisor_test.go#L487-L759 |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/extension_host.go#L229-L240; agents-plugin-tool/internal/wsdashboard/extension_routes.go#L799-L867 |
| complexity.side_effect_risk | moderate | Scanner binding analysis, supervisor lifecycle, authentication, and cursor handling declarations move; agents-plugin-tool/internal/frontendcontract/jstestwait.go; agents-plugin-tool/internal/wsext/supervisor.go |
| risk.correctness | moderate | Verbatim split requires complete declarations, attached comments, imports or fragment order; agents-plugin-tool/internal/frontendcontract/jstestwait.go; agents-plugin-tool/internal/wsext/supervisor.go |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; umbrella 261127 Decisions; this ticket Decisions and Phase 1 enumerate mappings |
| risk.test | moderate | Phase 1 lists existing regression commands; behavior suites are not run during ticket preparation; agents-plugin-tool/internal/frontendcontract/jstestwait_test.go#L60-L105; agents-plugin-tool/internal/wsext/supervisor_test.go#L487-L759 |
| risk.security_or_contract | moderate | Preserve all existing contracts for Scanner binding analysis, supervisor lifecycle, authentication, and cursor handling; agents-plugin-tool/internal/frontendcontract/jstestwait.go; agents-plugin-tool/internal/wsext/supervisor.go |

## Phases

### Phase 1: Split `jstestwait.go` (4 Files) and `wsext/supervisor.go` (3 Files) `<= 30 KiB`

Move declarations verbatim into the 7 same-package files listed under `## Decisions`, adding minimal `package` and `import (...)` headers to the 5 new files and trimming unused imports from the 2 base files. Update drifted `wsext/supervisor.go` line/file citations in `ai-docs/manuals/release-compatibility.md:226` Row 64 on contact.

Out of scope: `internal/wsholder/holder.py`, `internal/wslock/supervisor.go`, `.gitattributes`, and any behavior or refactoring changes beyond the mechanical split.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/frontendcontract ./internal/wsext)`
2. `(cd agents-plugin-tool && go test -race -count=1 ./internal/frontendcontract ./internal/wsext)` (run via `ws/exec.locked`)
3. Confirm `wc -c <= 30,720 B` on all 7 files.

### Result (eb87afdcc9) - 2026-12-24

- Landed verbatim behavior-preserving same-package Go splits (`T0 transparent`, comment/banner-preserving cuts per `(6933)`) and Row 64 citation refresh across `532b975912..eb87afdcc9`:
  - `c0f1ff44a7` (`internal/frontendcontract`): split `jstestwait.go` (`74,456 B`, `2,872` lines) into `jstestwait.go` (`23,391 B`, `901` lines), `jstestwait_scope.go` (`21,728 B`, `847` lines), `jstestwait_calls.go` (`17,460 B`, `593` lines), and `jstestwait_fallback.go` (`12,187 B`, `557` lines).
  - `eb87afdcc9` (`internal/wsext` + `ai-docs/manuals/release-compatibility.md`): split `supervisor.go` (`66,458 B`, `2,262` lines) into `supervisor.go` (`25,586 B`, `787` lines), `supervisor_runner.go` (`26,663 B`, `968` lines), and `supervisor_lifecycle.go` (`14,468 B`, `534` lines); updated Row 64 (`ai-docs/manuals/release-compatibility.md:226`) citations to `wsext/supervisor.go:568-617` and `wsext/supervisor_runner.go:529-542,690-697` / `792-849` (covering `MethodMailArchiveBlobPrepare`/`Commit`/`Abort` and `default` `-32601` fallback).
- Verification:
  - `wc -c` across all 7 split Go files: `12,187 B` – `26,663 B` (all `<= 30,720 B`); `gofmt -l`: empty; byte-for-byte declaration/comment parity verified against base `532b975912`.
  - `(cd agents-plugin-tool && go vet ./internal/frontendcontract ./internal/wsext)`: pass (exit 0, 0 warnings).
  - `(cd agents-plugin-tool && go test -race -count=1 ./internal/frontendcontract ./internal/wsext)` via non-exclusive `ws/exec.locked`: pass (`frontendcontract` 33.918s, `wsext` 42.275s, exit 0).
- Review: `full` (4 uncapped `:large` read-only lenses — `correctness`, `fit`, `test`, `performance`) over `532b975912..eb87afdcc9` — all 4 clean with authenticated read-only `review.receipt` entries recorded (1 minor noted by `fit`: `eb87afdcc9` commit message `## AI Context` listed `supervisor_lifecycle.go` as `535 lines` vs actual `534 lines`).
- Scope & exclusions preserved: zero edits to warm-branch overlap files (`children.go`, `proxy.go`, `server_dispatch.go`, `dashboard-composer-delivery.js`, `backend.go`, `ephemeral_pool.go`), `.gitattributes`, `holder.py`, or `internal/wslock/supervisor.go`.
