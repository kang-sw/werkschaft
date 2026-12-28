---
title: "code.symbols v2 잔여 2건 수정 — 절단 파일 정확 이름 폴백(#3b) 및 오류복구 매크로 필터(#4)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans: "follow-up for post-rebenchmark residuals #3b and #4"
---

# Fix code.symbols v2 Truncated-File Exact-Name Fallback and C++ Recovery Macro Ghosts

## Background

Post-landing live re-benchmarking of `ws/code.symbols` v2 (`261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans`) on a legacy C++ codebase confirmed that anchored usage lookup, `#ifndef/#else` span tracking, early-symbol truncation deduplication, and binary-file disclosure are fixed, while surfacing two remaining narrow defects:

1. **Truncated-file exact-name definition fallback (`#3b`):** When a large indexable file hits the per-file extraction cap (or fails parsing / exceeds the 2 MiB size ceiling), `ws/code.symbols` falls back to text scan (`SearchText`) for unserved files. Unanchored or `\bName\b` queries find symbols past the truncation point, but `kind: def` (or other definition kinds) with an anchored exact-name pattern (`^Name$` or `^(A|B)$`) returns zero rows because `SearchText` evaluates `^`/`$` against the entire source line rather than the identifier, and definition queries emit no anchored-pattern disclosure note.
2. **C++ error-recovery macro ghosts (`#4`):** Clean-class macro filtering removed macro call ghosts inside well-formed classes, but two structured-AST `possible`-tier shapes still surface on macro-heavy C++ headers:
   - **Shape A (stray closing-brace macro declaration):** A type-less macro call such as `DECLARE_MESSAGE_MAP()` right before a class's closing `};` can cause Tree-sitter error recovery to swallow `}` into the declaration node (`DECLARE_MESSAGE_MAP() }`). Because the class body no longer ends with `}`, `cleanClass` becomes false and disables `cppIsMacroCall`, leaking a `possible` declaration row.
   - **Shape B (body-bearing interface/block macro):** A macro followed by a brace body such as `DECLARE_INTERFACE_(IFoo, IUnknown) { ... }` parses as a type-less `function_definition` (`cppFunctionDef`). Static analysis confirmed that the `possible` row's signature is often the only indexed entry carrying the declared interface name (`match_in: signature`), and filtering type-less body-bearing definitions generally would also drop `TEST(...)`/`TEST_F(...)` test macro blocks and error-recovered constructors whose owner was lost.

The gap scanner (`extract_cpp_gap.go`) cannot emit either `#4` shape; both originate in the structured AST extractor (`extract_cpp.go`).

## Decisions

- **(9966)=b** (Owner, 2026-12-28): Treat `ws/code.symbols` as a dedicated focus-managed tool. Weigh its core purpose (fast AST-assisted symbol/usage/outline lookup, low AV syscall cost, clean agent ergonomics, T0 compatibility) and concrete trade-offs before choosing to fix, annotate, or document an issue as an intentional boundary; avoid brittle language-specific hacks or latency/bloat regressions.
- **(10126)=a** (Owner, 2026-12-28): Address post-v2 residuals `#3b` and `#4` in a narrow `v0.57.2` follow-up ticket using general structural rules only (no hardcoded macro blacklist); keep `#3c` (repo-wide truncation disclosure note) as an intentional boundary.
- **(10135)=a** (Owner, 2026-12-28): Fix `#4` Shape A with a general structural rule; keep `#4` Shape B (`DECLARE_INTERFACE_(IFoo, IUnknown) { ... }` body-bearing macro blocks) as an intentional `possible`-tier boundary, pin it in regression tests, and document the boundary.
  - *Rejected:* Suppressing type-less body-bearing `function_definition` nodes generally (loses signature recall on macro-defined interfaces and risks falsely dropping `TEST(...)`/`TEST_F(...)` or owner-lost constructors); promoting macro arguments to type names via per-macro rules (brittle SDK-specific hack).
- **(10136)=ok** (Owner, 2026-12-28): For `#3b`, add an internal `Query.ExactName` flag set in `agents-plugin-tool/internal/mcp/fs_symbol_search.go` only when definition kinds are requested and `match_in` is empty or `name`. In `searchText`, when `ExactName && SkipIndexed`, compile `usageNamePattern(q)` (`^Ident$` / `^(A|B)$` -> word-bounded name regex) and apply it in `textScan.scan` **only for `Indexable(rel)` files** (under `SkipIndexed`, only unserved indexable files — failed, truncated, or >2 MiB — reach scan). Preserve whole-line semantics for healthy indexed files, non-indexable docs/markdown, and degraded full fallback (`SkipIndexed == false`). Emit two additive notes:
  1. When the rewrite produces `text` rows, disclose that they are word-bounded text matches in files the index did not fully serve.
  2. When zero rows are returned for a line-anchored pattern that was not rewritten and truncation or full text fallback applied, emit a dedicated definition-side anchored note (distinct from `UsageNoteAnchored`) so clean `^Typo$` misses stay quiet.
  - *Rejected:* Language-specific "definition-bearing line" heuristics (brittle); rewriting non-indexable files or degraded full-fallback scans; reusing usage-specific `UsageNoteAnchored`.
- **(10137)=ok** (Owner, 2026-12-28): For `#4` Shape A, verify the exact Tree-sitter CST shape with a failing synthetic fixture first, then in `agents-plugin-tool/internal/wscodeindex/extract_cpp.go` drop a `cppDeclaration` declarator when `type == nil`, the declarator is a plain-identifier `function_declarator`, `name != leafName(owner)`, and the declaration holds an error/stray closing brace `}` outside any body (without requiring `s.class && s.cleanClass`). Bump `parserRevisions["cpp"]` from `+r4` to `+r5` in `agents-plugin-tool/internal/wscodeindex/store.go` (`cpp`-only, keeping `c` at `+r4` unless existing tests require parity; update revision tests accordingly) so immutable `(oid, parser_version)` caches built on `develop` re-extract cleanly.
  - *Rejected:* Relaxing `cleanClass` globally (would drop real constructors when a class name is misparsed); keeping `+r4` (would leave stale ghosts in `develop`-built caches).
- **(10138)=ok** (Owner, 2026-12-28): Compatibility tier is strictly **T0** (no MCP schema, parameter, wire, or durable-store format change; notes are additive; regenerable code-index blobs rebuild automatically on parser revision bump). Standalone single-phase bug ticket targeting `v0.57.2` on `develop` (leaving `v0.57.1` untouched). Update `ai-docs/manuals/release-compatibility.md` Row 142 while `+r4` is unreleased vs `v0.57.0`, or append the next free row at land time if Row 142 has shipped.
- **(10139)=a** (Owner, 2026-12-28): Promote immediately to `ready/` via local Office PC `ticket-handler` and hand off to Home Main `v0.57.2` execution queue.
  - *Rejected:* Parking in `todo/` backlog.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **No hardcoded macro blacklists:** Per `(10126)=a`, `#4` must use general structural rules only — never hardcode `DECLARE_MESSAGE_MAP`, `DECLARE_INTERFACE_`, or similar SDK macro names in extractor logic.
- **No extra file I/O or latency regression:** Per `(9966)=b` and `performance.md`, `#3b` must not add extra git invocations, file reads, or full-repo rescans on healthy indexed repositories (the prefilter literal remains `Name`; only the per-file regex changes).
- **Deduplication preservation:** Matched AST rows' start lines remain excluded via `textExcluded` on truncated files; do not regress early-symbol deduplication.
- **Confidentiality:** Use minimal synthetic C++ fixtures or standard public MFC/Win32/GoogleTest macro forms only; never record proprietary repository names, paths, symbols, or stats.
- **Out of scope:**
  - `#3c` repo-wide truncation disclosure note (kept as intentional boundary per `(10126)=a`).
  - `#4` Shape B filtering or macro-argument-to-type promotion (kept as intentional `possible`-tier boundary per `(10135)=a`).
  - `#6` non-UTF-8 (CP949) `ws/fs.read` JSON serialization error (separate tool/scope).

## Phases

### Phase 1: Truncated-file exact-name fallback and C++ recovery macro filter

- **Goals:**
  1. **`#3b` Truncated-file exact-name definition fallback:**
     - Add exported `Query.ExactName` in `agents-plugin-tool/internal/wscodeindex` and set it in `agents-plugin-tool/internal/mcp/fs_symbol_search.go` only for definition-kind queries with empty or `name` `match_in`.
     - In `searchText` / `textScan.scan`, when `ExactName && SkipIndexed`, compile `usageNamePattern(q)` and apply it only when `Indexable(rel)` is true (failed, truncated, or >2 MiB files reaching scan). Keep healthy files, non-indexable docs/markdown, and degraded full fallback (`SkipIndexed == false`) on whole-line matching.
     - Emit the two additive disclosure notes settled in `(10136)=ok` (word-match disclosure when the rewrite yields `text` rows; dedicated definition-side anchored zero-row note only when unrewritten line-anchored + truncation/fallback applied, keeping clean `^Typo$` misses quiet).
  2. **`#4` C++ error-recovery macro filter (Shape A) and Shape B boundary:**
     - First add a failing synthetic C++ fixture reproducing Shape A (`class CWidget { ... DECLARE_MESSAGE_MAP() };` or equivalent CST where `}` is swallowed into a type-less macro declaration) and confirm the exact Tree-sitter CST node structure (whether `ERROR` is a direct child or nested inside the declarator, or `}` is another node shape).
     - Implement the general structural suppression rule in `agents-plugin-tool/internal/wscodeindex/extract_cpp.go` for `cppDeclaration` (no `type`, plain-identifier `function_declarator`, `name != leafName(owner)`, error/stray `}` outside any body) without relaxing `cleanClass` globally and without any macro name list.
     - Keep Shape B (`DECLARE_INTERFACE_(IFoo, IUnknown) { ... }`) as an intentional `possible`-tier boundary, pin it in `extract_cpp_macro_test.go`, and document the boundary briefly in code comment/test rationale.
  3. **Parser revision & compatibility ledger:**
     - Bump `parserRevisions["cpp"]` from `+r4` to `+r5` in `agents-plugin-tool/internal/wscodeindex/store.go` (`cpp`-only unless tests pin `c` and `cpp` identically) and update revision-pinning tests.
- **Verification:**
  - `agents-plugin-tool/internal/mcp`: extend `fs_symbol_truncation_dedup_test.go` (or `fs_symbol_truncation_test.go`) covering `kind: def` with `^Name$` and `^(A|B)$` on truncated files, early-AST deduplication, non-indexable markdown line-anchor preservation, degraded full-fallback line semantics + anchored zero-row note, word-match rewrite disclosure note, and quiet clean `^Typo$` misses; run `fs_symbol_usage_anchor_test.go` for usage non-regression.
  - `agents-plugin-tool/internal/wscodeindex`: extend `text_test.go` (or `truncation_dedup_test.go`) for per-file `ExactName && SkipIndexed` matcher gating; extend `extract_cpp_macro_test.go` (`TestExtractCppClassMacroCalls`) with the CST-confirmed Shape A fixture, constructor non-regression on misparsed classes, and Shape B pinned-as-kept test; update `store_cpp_revision_test.go` and `extract_cpp_test.go` (`TestStoreParserVersionCppRevision`).
  - Run targeted Go tests (`./internal/wscodeindex/...`, `./internal/mcp/...`) and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.

