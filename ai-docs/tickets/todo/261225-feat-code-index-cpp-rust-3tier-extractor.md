---
title: "C/C++ 및 Rust 커스텀 3티어 추출기·가드 예외 구현 (Slice 3)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: sibling hybrid usage/lexical kind slice (parallelizable; Slice 1 landed)
---

# Custom C/C++ and Rust 3-Tier Optimistic Extractor and File-Wrapping Guard Exemption (Slice 3)

## Background

Macro-, preprocessor-, and export-decoration-heavy C/C++ and Rust sources produce `ERROR` nodes that can silently hide symbols. Slice 1 (`261225-feat-code-index-core-and-symbol-grep`, landed) ships Go/TS/TSX/JS/Python Group A plus a generic AST extractor that already covers basic C/Rust definitions (see Slice 1 Landed Facts). This slice adds, if the Deferral Gate benchmarks justify it, a custom C/C++ and Rust extractor with the mandatory 3-tier optimistic recovery so definition search stays useful, honest, and never silently empty for these languages.

## Deferral Gate

`(48)=a` (2026-12-25): this ticket stays in `todo/` and must not be promoted to `ready/` until empirical Office PC (`C0000146`) legacy C++ recall benchmarks on landed Slice 1 pinpoint the actual pain points and guide scope and rewrite decisions.

## Slice 1 Landed Facts

- Slice 1 (`261225-feat-code-index-core-and-symbol-grep`) is in `.done/` (merged `55076afdab`, sweep closed `cb8b726736`). Code lives in `agents-plugin-tool/internal/wscodeindex/`; grammars come from the Core98 pack (`gotreesitter-core98-v0.59.0.tar.gz`) through the local MIT-only `./third_party/gotreesitter-runtime`; the compatibility row is Row 88 (`ai-docs/manuals/release-compatibility.md:252`, T0).
- The generic AST extractor (`extract_generic.go`) already extracts basic C and Rust definitions (`extract_test.go:375-413`) and recurses inside `#ifndef` (`extract_generic.go:106-111`), so the earlier 0-definitions and `#ifndef`-drop assumptions no longer hold.
- Still unverified on real large C++/Rust repos: the `.h -> c` mapping in `grammar_names_gen.go`, `reference_declarator` handling, macro-decorated declarations, and Rust proc-macros. Legacy C++ recall needs Office PC measurement.

## Decisions

Owner-confirmed:

- `(06)=a`: custom extractor with mandatory 3-tier fallback (Tier 1 Confirmed AST -> Tier 2 Possible Candidates -> Tier 3 Raw Text). Rejected: LSP-as-default; neural embeddings.
- `(07)=a`: always-on degradation notices; additive typed `fs.grep` surface (parameter and enum refined by `(28)=a`/`(29)=a`).
- `(23)=a`: grouped YAML/tabular output with language-neutral `[meta]` tags; the `guarded` flag and Tier 2 markers use this format.
- `(28)=a`: Group A definitions come from the SQLite index; this slice improves what is extracted into it.
- `(30)=c`: zero-tag direct lean import with the external Core98 pack via the local MIT-only `./third_party/gotreesitter-runtime` replace (C, C++, and Rust grammars come from the pack).
- `(31)=a`: this is Slice 3, Slice 1 is landed; parallelizable with Slice 2; it covers both C/C++ and Rust, with scope to be re-validated against Slice 1 benchmarks per `(48)=a`.
- `(32)=ok`: verified technical defaults (no build tags, central DB at `Layout.SharedDir`).
- `(48)=a` (2026-12-25): deferred in `todo/`; see Deferral Gate.

**Compatibility Tier: T0 transparent.** This is an internal extractor and index improvement. It bumps `parser_version` (`engine@ver+extractor-ver`) so existing rows are re-extracted automatically; no schema change and no MCP surface change.

Extractor contract:

- Fix the `reference_declarator` handling (re-verify on real repos first), which recovered +1,363 C++ symbols in the spike.
- File-wrapping guard exemption: when a single `#ifndef`/`#define` or `#pragma once` guard wraps more than 90% of the file, treat it as transparent and keep Tier 1 with `guarded` metadata. The spike would otherwise demote 1,942 imgui symbols.
- Tier 2 candidates:
  - C/C++: `#define` macros, template- and macro-heavy declarations, export/preproc-decorated declarations, and `ERROR`-node recoveries.
  - Rust: `macro_rules!`, proc-macro generated items, and trait-impl items.
- Tier 3 raw text fallback is always on, with explicit `has_error` and `+N possible / +M text` telemetry; no silent zero-result.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `CGO_ENABLED=0`; zero import of the aggregate `github.com/odvcencio/gotreesitter/grammars`; zero build tags; cold parse workers `min(4, NumCPU)`.
- Unified test wait criteria (`wstestutil.Wait*`, no new raw sleeps/timeouts); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Phases

### Phase 1: Custom C/C++ and Rust 3-tier extractor with guard exemption

Goals:

- Implement the C/C++ and Rust extractors in `internal/wscodeindex` (extending or replacing `extract_generic.go` as benchmarks dictate), including the `reference_declarator` fix, the file-wrapping guard exemption, Tier 2 heuristics, and Tier 3 fallback with telemetry.
- Bump `parser_version` so previously indexed C/C++/Rust blobs are re-extracted.

Verification (quantitative):

- rocksdb/imgui-style C/C++ fixtures and Rust fixtures reach `>=90%` top-5 recall with Tier 1+2, and `100%` with the Tier 3 fallback.
- A fixture where one guard wraps more than 90% of the file keeps Tier 1 results with the `guarded` flag instead of demoting them.
- Zero silent zero-results: every empty Tier 1 case surfaces Tier 2/3 counts or an explicit notice, with `has_error` reported.
- A `parser_version` invalidation test shows old rows are not served and files are re-extracted cleanly with no schema migration.
- Static and wait guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.
