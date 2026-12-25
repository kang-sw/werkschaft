---
title: "C/C++ 및 Rust 커스텀 3티어 추출기·가드 예외 구현 (Slice 3)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
blocked-by:
  - 261225-feat-code-index-core-and-symbol-grep
related:
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: sibling hybrid usage/lexical kind slice (parallelizable after Slice 1)
---

# Custom C/C++ and Rust 3-Tier Optimistic Extractor and File-Wrapping Guard Exemption (Slice 3)

## Background

The stock `FactProgram` extraction returns 0 definitions for C/C++ and Rust, and macro-, preprocessor-, and export-decoration-heavy sources produce `ERROR` nodes that silently hide symbols. Slice 1 (`261225-feat-code-index-core-and-symbol-grep`) ships Go/TS/TSX/JS/Python. This slice adds a custom C/C++ and Rust extractor with the mandatory 3-tier optimistic recovery so definition search stays useful, honest, and never silently empty for these languages.

## Decisions

Owner-confirmed:

- `(06)=a`: custom extractor with mandatory 3-tier fallback (Tier 1 Confirmed AST -> Tier 2 Possible Candidates -> Tier 3 Raw Text). Rejected: LSP-as-default; neural embeddings.
- `(07)=a`: always-on degradation notices; additive typed `fs.grep` surface (parameter and enum refined by `(28)=a`/`(29)=a`).
- `(23)=a`: grouped YAML/tabular output with language-neutral `[meta]` tags; the `guarded` flag and Tier 2 markers use this format.
- `(28)=a`: Group A definitions come from the SQLite index; this slice improves what is extracted into it.
- `(30)=c`: zero-tag direct lean import with the external Core100 pack (C, C++, and Rust grammars come from the pack).
- `(31)=a`: this is Slice 3, blocked by Slice 1, parallelizable with Slice 2; it covers both C/C++ and Rust to close the `FactProgram` 0-defs gap.
- `(32)=ok`: verified technical defaults (no build tags, central DB at `Layout.SharedDir`).

**Compatibility Tier: T0 transparent.** This is an internal extractor and index improvement. It bumps `parser_version` (`engine@ver+extractor-ver`) so existing rows are re-extracted automatically; no schema change and no MCP surface change.

Extractor contract:

- Fix the `reference_declarator` handling, which recovered +1,363 C++ symbols in the spike.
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

- Implement the C/C++ and Rust extractors in `internal/wscodeindex`, including the `reference_declarator` fix, the file-wrapping guard exemption, Tier 2 heuristics, and Tier 3 fallback with telemetry.
- Bump `parser_version` so previously indexed C/C++/Rust blobs are re-extracted.

Verification (quantitative):

- rocksdb/imgui-style C/C++ fixtures and Rust fixtures reach `>=90%` top-5 recall with Tier 1+2, and `100%` with the Tier 3 fallback.
- A fixture where one guard wraps more than 90% of the file keeps Tier 1 results with the `guarded` flag instead of demoting them.
- Zero silent zero-results: every empty Tier 1 case surfaces Tier 2/3 counts or an explicit notice, with `has_error` reported.
- A `parser_version` invalidation test shows old rows are not served and files are re-extracted cleanly with no schema migration.
- Static and wait guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.
