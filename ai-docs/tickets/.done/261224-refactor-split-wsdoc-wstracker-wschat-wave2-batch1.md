---
title: "internal/wsdoc·wstracker·wschat 대형 Go 파일 4종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 3 (internal/wsdoc, wstracker, wschat Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c97da357f22239ec
sage-review-completeness-reviewed: c97da357f22239ec
completed: 2026-12-24
---

# Split Oversized `internal/wsdoc`, `internal/wstracker`, and `internal/wschat` Go Files `<= 30 KiB`

## Background

Four clean production Go files across three fast, self-contained internal packages exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero live filename test pins, zero manifest pins, and zero `wsstate.*` I/O site assertions on `develop @ 86b6c5b7a072`:

- `agents-plugin-tool/internal/wsdoc/tickets_mutate.go` (`47,607 B`, `1,093` lines)
- `agents-plugin-tool/internal/wstracker/check.go` (`46,713 B`, `1,637` lines)
- `agents-plugin-tool/internal/wstracker/view.go` (`46,360 B`, `1,442` lines)
- `agents-plugin-tool/internal/wschat/mail_archive.go` (`46,343 B`, `1,109` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 3 splits these 4 files mechanically into 9 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior or contract changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, package initialization order, JSON marshalers, ticket/tracker/archive semantics, and on-disk formats verbatim.
- **Exact 9-file cohesive split layout** (baseline line ranges and raw slice byte counts verified on `develop @ 061022eec661`, unchanged from `86b6c5b7a072`; boundaries adjusted to keep leading declaration comments attached to their declarations):
  1. `agents-plugin-tool/internal/wsdoc/tickets_mutate.go` (`47,607 B`, `1,093 L`) -> 2 files `<= 30,720 B`:
     - `tickets_mutate.go` (`L1–493`, `22,461 B` with existing header): options, `TicketsClose`, `TicketsMove`, and route-fact checks.
     - `tickets_mutate_sage_io.go` (`L495–1093`, `25,145 B` raw + `<= 98 B` header `<= 25.3 KiB`): `SageReviewConfig` doc comment (`L495–498`), sage review postures (`L499–827`), and path/frontmatter/move/rollback IO (`L828–1093`).
  2. `agents-plugin-tool/internal/wstracker/check.go` (`46,713 B`, `1,637 L`) -> 2 files `<= 30,720 B`:
     - `check.go` (`L1–787`, `23,760 B` with existing header): helper predicates and per-field checks.
     - `check_dispatch.go` (`L789–1637`, `22,952 B` raw + `<= 109 B` header `<= 23.1 KiB`): `check` doc comment (`L789–792`), `func (s *state) check`, and `isIdentity`.
  3. `agents-plugin-tool/internal/wstracker/view.go` (`46,360 B`, `1,442 L`) -> 3 files `<= 30,720 B` (avoids a tight `~29.4 KiB` 2-way split):
     - `view.go` (`L1–465`, `17,122 B` with existing header): all exported `*View` types and `Notice.MarshalJSON`.
     - `view_derive.go` (`L467–1035`, `16,956 B` raw + `<= 120 B` header `<= 17.1 KiB`): `Derive` doc comment (`L467–469`), `Derive`, and `replayed.view`.
     - `view_lists.go` (`L1037–1442`, `12,280 B` raw + `<= 120 B` header `<= 12.4 KiB`): `teamLoad` doc comment (`L1037–1039`), `teamLoad`/`rank`, `viewerLists`, and related-item grouping helpers.
  4. `agents-plugin-tool/internal/wschat/mail_archive.go` (`46,343 B`, `1,109 L`) -> 2 files `<= 30,720 B`:
     - `mail_archive.go` (`L1–642`, `25,754 B` with existing header): sink core, metadata helpers, `AfterUpsertBatch`, snapshot reconciliation, and message/tombstone handlers.
     - `mail_archive_attachments.go` (`L644–1109`, `20,588 B` raw + `<= 123 B` header `<= 20.7 KiB`): `retroPageSize` doc comment (`L644–645`), `retroactiveFolder`, URL helpers, and attachment/legacy file import.
- **Rejected alternatives:**
  - Including `internal/wslive/ring_store.go` (`46,681 B`) in Batch 1 was deferred because `internal/wsdashboard/insights_watermark_test.go:85` pins `"wslive/ring_store.go"` for `open`/`read_file` ioDelta assertions.
  - Including `internal/execjob/hosted.go` (`57,671 B`) is excluded due to live `ready/` ticket `261122-feat-werkschaft-tray-notifications-full-quit`.

## Constraints

- `T0 transparent`: zero behavior, signature, tracker event/view, ticket-mutation, or archive format changes.
- Every resulting file across `internal/wsdoc/`, `internal/wstracker/`, and `internal/wschat/` must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt`.
- Zero `.gitattributes` or `allowlist.tsv` edits.
- Verify `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go`) stays green (note: current `scanRoots` at `harness_name_scan_test.go:264-271` covers `internal/wsagent`, `internal/mcp`, `internal/wsdashboard`, and `cmd/ws-mcp`; direct token scan also confirmed zero harness tokens in all moved ranges).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- b76267a5d6 (2026-12-23, commit): "restored attachment validation boundaries and single CID settle with shared URL resolution in internal/wschat/mail_archive.go" — bearing: constrains
- 261223-feat-ext-mail-remote-image-proxy-cid-and-external-link (2026-12-23, Decisions): "host-side message-bound remote image proxy on explicit user opt-in and external link handling in mail archive" — bearing: constrains
- 3ad00518fc (2026-12-21, commit): "capability-gated wschat mail archive RPCs preserving legacy host compatibility" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 source files edited and 5 new same-package Go files created across internal/wsdoc, internal/wstracker, and internal/wschat (9 resulting files) |
| scope.surface | internal | purely intra-package declaration moves within each of the 3 internal packages; zero exported signature or cross-package contract changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, JSON marshalers, tracker event/view contracts, or archive schemas |
| scope.test_surface | existing | covered by existing test suites (28 files in internal/wsdoc, 31 in internal/wstracker, 31 in internal/wschat) plus TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or shared helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-boundary package-level var init dependencies across all 4 files; zero filename/ioDelta pins |
| risk.correctness | low | pure same-package Go relocation verified by host + Windows go vet and full-package -race tests across all 3 packages |
| risk.fit | low | follows Wave 1 261127 mechanical split pattern; zero filename collisions across agents-plugin-tool/; all 9 comment-preserving slices <= 25.8 KiB (<= 30,720 B) |
| risk.test | low | 90 existing test files cover tickets_mutate, wstracker check/view, and mail_archive; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero mail attachment validation, tracker rule, ticket-gate, or archive format changes |

## Phases

### Phase 1: Split `tickets_mutate.go`, `check.go`, `view.go`, and `mail_archive.go` Into 9 Cohesive Files `<= 30 KiB`

Move declarations verbatim from the 4 target files into the 9 same-package files specified in `## Decisions`, adding minimal `package` and `import (...)` headers to the 5 new files, trimming unused imports in the 4 original files, and keeping leading doc comments attached to their declarations.

Out of scope: logic changes, `internal/wsext/cache.go`, `internal/wsmeta/holder_quarantine.go`, `internal/wslive/ring_store.go`, `internal/execjob/hosted.go`, and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/wsdoc ./internal/wstracker ./internal/wschat)` and `(cd agents-plugin-tool && GOOS=windows go vet ./internal/wsdoc ./internal/wstracker ./internal/wschat)`
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent)`
3. `(cd agents-plugin-tool && go test -race -count=1 ./internal/wsdoc ./internal/wstracker ./internal/wschat)` (run via `ws/exec.locked`)
4. Confirm `gofmt -l` is clean and `wc -c <= 30,720` on all 9 files (`wsdoc/tickets_mutate.go`, `wsdoc/tickets_mutate_sage_io.go`, `wstracker/check.go`, `wstracker/check_dispatch.go`, `wstracker/view.go`, `wstracker/view_derive.go`, `wstracker/view_lists.go`, `wschat/mail_archive.go`, `wschat/mail_archive_attachments.go`).

### Result (b02f0642fa) - 2026-12-24

Split the 4 oversized Go files verbatim into 9 cohesive same-package files (`<= 25,737 B` each, LF-only, EOF newline intact) on `impl/develop/gecko-tulip-mulch` (`d593496c5a299abf4e2ef8cb02ce155fc6025019..b02f0642fae176c17d2d0f79567aad8c62a1145b`), preserving `mail_archive.go` attachment/CID logic from `b76267a5d6` verbatim and trimming unused imports (including removing unused `"bytes"` from `internal/wsdoc/tickets_mutate.go`):

- `agents-plugin-tool/internal/wsdoc/tickets_mutate.go` (`22,452 B`, `492 L`) + `tickets_mutate_sage_io.go` (`25,233 B`, `610 L`)
- `agents-plugin-tool/internal/wstracker/check.go` (`23,760 B`, `787 L`) + `check_dispatch.go` (`23,042 B`, `857 L`)
- `agents-plugin-tool/internal/wstracker/view.go` (`17,057 B`, `461 L`) + `view_derive.go` (`17,077 B`, `580 L`) + `view_lists.go` (`12,327 B`, `413 L`)
- `agents-plugin-tool/internal/wschat/mail_archive.go` (`25,737 B`, `640 L`) + `mail_archive_attachments.go` (`20,792 B`, `481 L`)

Verification on `b02f0642fae176c17d2d0f79567aad8c62a1145b`:
- `gofmt -l` on all 9 files: clean
- `go vet ./internal/wsdoc ./internal/wstracker ./internal/wschat`: pass
- `GOOS=windows go vet ./internal/wsdoc ./internal/wstracker ./internal/wschat`: pass
- `go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent`: pass (`3.499s`)
- `go test -race -count=1 ./internal/wsdoc ./internal/wstracker ./internal/wschat` (`ws/exec.locked`): pass (`33.713s` / `79.201s` / `63.932s`)
- Byte-size (`<= 30,720 B`), LF-only (`CR=False`), `EOF_NL=True`, and exact post-header body equivalence against `HEAD`: pass on all 4 groups.

Review (`pre_review: full`, independent read-only receipts covering `d593496c5a299abf4e2ef8cb02ce155fc6025019..b02f0642fae176c17d2d0f79567aad8c62a1145b`):
- `code-review-correctness:medium` (clamped from `large` to match `ticket-worker:medium`): `clean`, receipt `id:turkeygaloreattractormangy` (`19dfa689-01-findings.md`, no escalation)
- `code-review-fit:medium`: `clean`, receipt `id:stowingupchuckhenchmanstoneware` (`bf30e545-01-findings.md`)
- `code-review-test:medium`: `clean` (1 minor comment-only off-diff ref note), receipt `id:etchingcahootsbroadsideplant` (`1bce9c09-01-findings.md`)
- `code-review-performance:medium` (clamped from `large` to match `ticket-worker:medium`): `clean`, receipt `id:gumballappeaseunrestimprovise` (`229e24a4-01-findings.md`, no escalation)

Decisions:
- Pure T0 mechanical split; zero test, `.gitattributes`, or `allowlist.tsv` edits.
- Off-diff stale comment refs noted by reviewers (`wsdoc/tickets_sage.go:16-17,55`, `wsdashboard/tracker_org_entity.test.js:321`, `wsdashboard/assets/tracker-picker.js:381`) left untouched as out of scope.
