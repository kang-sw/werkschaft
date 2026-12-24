---
title: "internal/wswhiteboard 대형 Go 파일 4종(markdown·view·store·folders) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2A parallel lane (internal/wswhiteboard Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ea1b664f40696e2a
sage-review-completeness-reviewed: ea1b664f40696e2a
---

# Split Wave 2 Oversized `internal/wswhiteboard` Go Files (`markdown.go`, `view.go`, `store.go`, `folders.go`) `<= 30 KiB`

## Background

Four clean production Go source files under `agents-plugin-tool/internal/wswhiteboard/` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only):

- `agents-plugin-tool/internal/wswhiteboard/markdown.go` (`44,822 B`, `1,236` lines)
- `agents-plugin-tool/internal/wswhiteboard/view.go` (`41,385 B`, `1,138` lines)
- `agents-plugin-tool/internal/wswhiteboard/store.go` (`40,432 B`, `1,165` lines)
- `agents-plugin-tool/internal/wswhiteboard/folders.go` (`37,899 B`, `1,184` lines)

Under Owner decisions `(6927)=a` (Bucket A production-first 2-wave split, expanding to `35–60 KiB` in Wave 2) and `(6928)=a` (3–5 file disjoint parallel child tickets under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 4 files mechanically into 8 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior, wire, or on-disk format changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, package initialization order, Markdown/HTML rendering, BoardDB/folder storage formats, and error messages verbatim.
- **Exact 8-file cohesive split layout** (baseline line ranges, raw slice byte counts, and full original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; removing unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/wswhiteboard/markdown.go` (`44,822 B`, `1,236 L`, orig header `L1–29` = `533 B`) -> 2 files `<= 30,720 B`:
     - `markdown.go` (`L1–520`, `20,108 B` with existing header): Markdown AST/parsing helpers and link preparation.
     - `markdown_render.go` (`L521–1236`, `24,714 B` raw + `533 B` orig header = `25,247 B` upper bound): starts at `// target is a resolved link...` (`L521`), `type target` (`L523`), and rendering functions through `L1236`.
  2. `agents-plugin-tool/internal/wswhiteboard/view.go` (`41,385 B`, `1,138 L`, orig header `L1–9` = `71 B`) -> 2 files `<= 30,720 B`:
     - `view.go` (`L1–578`, `21,911 B` with existing header): view types, helpers, and state projections.
     - `view_build.go` (`L579–1138`, `19,474 B` raw + `71 B` orig header = `19,545 B` upper bound): starts at `// ViewInput is what BuildView needs...` (`L579`), `type ViewInput` (`L580`), and `BuildView` assembly through `L1138`.
  3. `agents-plugin-tool/internal/wswhiteboard/store.go` (`40,432 B`, `1,165 L`, orig header `L6–26` = `355 B`) -> 2 files `<= 30,720 B`:
     - `store.go` (`L1–681`, `23,935 B` with existing header): BoardDB schema, open/load, and state queries.
     - `store_apply.go` (`L682–1165`, `16,497 B` raw + `355 B` orig header = `16,852 B` upper bound): starts at `// Apply commits delimited commands...` (`L682`), `func Apply` (`L683`), and mutation/apply handlers through `L1165`.
  4. `agents-plugin-tool/internal/wswhiteboard/folders.go` (`37,899 B`, `1,184 L`, orig header `L1–26` = `414 B` incl. `L3–4` file comment) -> 2 files `<= 30,720 B`:
     - `folders.go` (`L1–576`, `18,863 B` with existing header): `FolderStore` types, topic indexing, and high-level operations.
     - `folders_io.go` (`L577–1184`, `19,036 B` raw + `414 B` orig header = `19,450 B` upper bound): starts at `func (f FolderStore) readState` (`L577`) and state/file persistence helpers through `L1184`.
- **Pin and scanner audit (zero edits required):**
  - `internal/wswhiteboard/` is outside `harness_name_scan_test.go` `scanRoots` (`L266–271`, comment `L264–265`, entries `L267–270`), and none of the new filenames contain harness tokens.
  - `internal/mcp/whiteboard_query_io_test.go:25,28` asserts the prefix `file_io_site:wswhiteboard/` (unaffected by same-package split filenames).
  - Historical testdata manifests (`internal/wswhiteboard/testdata/panel-v050/manifest.json`, `internal/wswhiteboard/testdata/historical-schema2/manifest.json`, `internal/wslive/testdata/historical-summary/wsagent.json`) and comment-only references (`folders_load_floor_test.go:14-16`, `acceptance_test.go:75`, `internal/mcp/session_migration_stores.go:30`) are not live filename assertions and stay untouched. The local verification script `internal/wswhiteboard/testdata/bodytime-verify.py:19-24` lists `store.go` and `view.go` in `GO_FILES`; both original filenames remain present after the split and `testdata/` stays untouched.
- **Rejected alternatives:**
  - Bundling `internal/wswhiteboard/assets/*` JS/CSS splits into this Go ticket was rejected to keep Go package splits disjoint from asset-loader (`render_assets.go`) and JS test-fixture splits (`261224-refactor-split-wswhiteboard-assets-slot1`, `261224-refactor-split-wswhiteboard-css-slot2`).

## Constraints

- `T0 transparent`: zero behavior, API, schema, rendering, or on-disk storage format changes.
- Every resulting Go file (`markdown.go`, `markdown_render.go`, `view.go`, `view_build.go`, `store.go`, `store_apply.go`, `folders.go`, `folders_io.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- Zero `.gitattributes`, `allowlist.tsv`, or `testdata/` edits.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- 261224-refactor-split-wswhiteboard-view-css-and-popup-composer (2026-12-24, Decisions): "Compatibility tier: T0 transparent. Pure mechanical zero-behavior-change split." — bearing: supports
- 261223-refactor-wswhiteboard-view-diff-and-revision-churn (2026-12-23, Decisions): "(6846)=a optimizes wswhiteboard view state-event reuse, streamViewFacts / diffPanel memoization and allocation reduction, and boardRevision churn" — bearing: constrains
- a0b2fdccd2 (2026-12-02, commit): "Moved indentedParagraphParser and indentedRawTextHTMLBlock from markdown.go to ws_view.go so pre-existing oversized markdown.go has negative net byte growth (-365 B)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 source files edited and 4 new same-package Go files created under agents-plugin-tool/internal/wswhiteboard/ (8 resulting files) |
| scope.surface | internal | purely intra-package declaration moves inside package wswhiteboard; zero exported signature, rendering, or BoardDB/folder format changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified structs, JSON/storage formats, or Markdown/HTML rendering contracts |
| scope.test_surface | existing | covered by 245 existing *_test.go files in internal/wswhiteboard/, TestWhiteboardQueryHeldStoreUsesNoFolderIO in internal/mcp, and TestCommonCodeHasNoHarnessNameBranch in internal/wsagent |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-seam package-var initializer dependencies across all 4 files; file_io_site:wswhiteboard/ prefix unaffected; store.go and view.go remain present for bodytime-verify.py |
| risk.correctness | low | pure same-package Go relocation preserving all leading doc comments and declaration boundaries; verified by gofmt, LF-only check, and full internal/wswhiteboard test suite |
| risk.fit | low | follows Wave 1/2 261127 mechanical split pattern; zero filename collisions; all 8 resulting upper bounds <= 25,247 B (<= 30,720 B) |
| risk.test | low | 245 existing internal/wswhiteboard test files plus TestWhiteboard and harness-scan checks cover all moved code; zero test edits required |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero Markdown/HTML sanitization, BoardDB schema, folder persistence, or scanner allowlist changes |

## Phases

### Phase 1: Mechanical split of `markdown.go`, `view.go`, `store.go`, and `folders.go`

1. Split each of the 4 files in `agents-plugin-tool/internal/wswhiteboard/` along the exact cohesive seams in `## Decisions`, moving each declaration with its leading doc comment intact, removing unused imports (manually or via `goimports`), and formatting with `gofmt`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/wswhiteboard/markdown.go internal/wswhiteboard/markdown_render.go internal/wswhiteboard/view.go internal/wswhiteboard/view_build.go internal/wswhiteboard/store.go internal/wswhiteboard/store_apply.go internal/wswhiteboard/folders.go internal/wswhiteboard/folders_io.go` is empty.
   - All 8 resulting files measure `<= 30,720 B` (`wc -c internal/wswhiteboard/markdown.go internal/wswhiteboard/markdown_render.go internal/wswhiteboard/view.go internal/wswhiteboard/view_build.go internal/wswhiteboard/store.go internal/wswhiteboard/store_apply.go internal/wswhiteboard/folders.go internal/wswhiteboard/folders_io.go`) and contain zero CR (`\r`) bytes (`python3 -c "import sys; bad=[p for p in sys.argv[1:] if b'\\r' in open(p,'rb').read()]; assert not bad, bad" internal/wswhiteboard/markdown.go internal/wswhiteboard/markdown_render.go internal/wswhiteboard/view.go internal/wswhiteboard/view_build.go internal/wswhiteboard/store.go internal/wswhiteboard/store_apply.go internal/wswhiteboard/folders.go internal/wswhiteboard/folders_io.go`).
   - `go test ./internal/wswhiteboard/...` passes.
   - `go test -run TestWhiteboard ./internal/mcp` passes (confirming `file_io_site:wswhiteboard/` attribution remains intact).
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.
