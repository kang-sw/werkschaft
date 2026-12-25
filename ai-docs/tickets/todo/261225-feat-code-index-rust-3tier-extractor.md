---
title: "코드 인덱스: Rust 3계층 추출기 및 매크로 생성 심볼 확장"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
  261225-feat-code-index-cpp-rust-3tier-extractor: Slice 3 (now C/C++-only); owns the per-language parser_version revision mechanism this ticket reuses
  261225-bug-wsruntime-loadlanguage-postdecode-repairs: urgent P0 loader fix this ticket is gated on
---

# Code Index Rust 3-Tier Extractor and Macro-Generated Symbol Expansion

## Background

Split out of Slice 3 by `(55)=a`. Slice 1's generic extractor (`extract_generic.go` `visitGeneric`) handles Rust definitions through the shared generic path. The Office PC (`C0000146`) Rust benchmark (`p31`) found failures that the confirmed P0 root cause (`p34`) attributes to the grammar loader rather than the extractor: `LoadLanguage` post-decode repairs (tracked by `261225-bug-wsruntime-loadlanguage-postdecode-repairs`, `(67)=a`). After that fix lands, generic `visitGeneric` already passes:

- R1 types,
- R2a/R2b functions and methods,
- R3 trait-impl qualified methods (16/16),
- R4a `macro_rules!` (6/6),
- R5 attributes.

The genuine remaining Rust extractor scope is R4b macro-wrapped items (0/6, opaque `token_tree`), plus any Rust-specific gaps a clean post-P0 Office Rust re-measurement surfaces.

## Deferral Gate

This ticket stays in `todo/` until `261225-bug-wsruntime-loadlanguage-postdecode-repairs` lands and a clean post-P0 Rust re-measurement on the Office PC confirms the final scope. It reuses Slice 3's per-language `parser_version` revision mechanism (`rev[lang]` in `store.go`) rather than duplicating it.

## Decisions

Owner-confirmed only.

- `(55)=a`: Slice 3 is narrowed to C/C++; Rust is split into this separate `todo/` ticket.
- `(67)=a`: the loader fix `261225-bug-wsruntime-loadlanguage-postdecode-repairs` is an urgent standalone P0 bugfix, landed before any Rust extractor work.

**Compatibility Tier: T0 transparent** (internal extractor and regenerable index only; `wscodeindex` and `fs.grep(kind)` are unreleased as of official `v0.56.2`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/; Row 88)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `CGO_ENABLED=0`; no new MCP tools, arguments, or `kind` values; no generated-file edits.

## Phases

### Phase 1: Post-P0 Rust scoping and extractor outline

Outline only; final scope is set after the Deferral Gate clears.

- Re-measure the Office Rust benchmark after the P0 loader fix and record per-bucket results (R1-R5).
- Implement the confirmed remaining gaps, starting with R4b macro-wrapped items, bumping only the `rust` entry of the per-language `parser_version` revision.
- Verify with Rust fixtures, `go test -race`, `go vet`, and the static/wait/process guards.
