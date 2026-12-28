---
title: "code.symbols v2 잔여 2건 수정 — 절단 파일 정확 이름 폴백(#3b) 및 오류복구 매크로 필터(#4)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans: "follow-up for post-rebenchmark residuals #3b and #4"
---

# Fix code.symbols v2 Truncated-File Exact-Name Fallback and C++ Recovery Macro Ghosts

## Background

Post-landing live re-benchmarking of ws/code.symbols v2 (`261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans`) on a legacy C++ codebase confirmed that anchored usage lookup, `#ifndef/#else` span tracking, early-symbol truncation deduplication, and binary-file disclosure are fixed, while surfacing two remaining narrow defects:

1. **Truncated-file exact-name definition fallback (`#3b`):** When a large indexable file hits the per-file extraction cap (or fails parsing / exceeds the 2 MiB size ceiling), `ws/code.symbols` falls back to text scan (`SearchText`) for unserved files. Unanchored or `\bName\b` queries find symbols past the truncation point, but `kind: def` (or other definition kinds) with an anchored exact-name pattern (`^Name$` or `^(A|B)$`) returns zero rows because `SearchText` evaluates `^`/`$` against the entire source line rather than the identifier, and definition queries emit no anchored-pattern disclosure note.
2. **C++ error-recovery macro ghosts (`#4`):** Clean-class macro filtering removed macro call ghosts inside well-formed classes, but two structured-AST `possible`-tier shapes still surface on macro-heavy C++ headers:
   - **Shape A (stray closing-brace macro declaration):** A type-less macro call such as `DECLARE_MESSAGE_MAP()` right before a class's closing `};` can cause Tree-sitter error recovery to swallow `}` into the declaration node (`DECLARE_MESSAGE_MAP() }`). Because the class body no longer ends with `}`, `cleanClass` becomes false and disables `cppIsMacroCall`, leaking a `possible` declaration row.
   - **Shape B (body-bearing interface/block macro):** A macro followed by a brace body such as `DECLARE_INTERFACE_(IFoo, IUnknown) { ... }` parses as a type-less `function_definition` (`cppFunctionDef`). Static analysis indicates that filtering this shape generally risks losing the only indexed row carrying the interface name in `signature` and falsely dropping test/block macros (`TEST(...)`, `TEST_F(...)`) or owner-lost constructors.

The gap scanner (`extract_cpp_gap.go`) cannot emit either `#4` shape; both originate in the structured AST extractor (`extract_cpp.go`).

## Decisions

- **(9966)=b** (Owner, 2026-12-28): Treat `ws/code.symbols` as a dedicated focus-managed tool. Weigh its core purpose (fast AST-assisted symbol/usage/outline lookup, low AV syscall cost, clean agent ergonomics, T0 compatibility) and concrete trade-offs before choosing to fix, annotate, or document an issue as an intentional boundary; avoid brittle language-specific hacks or latency/bloat regressions.
- **(10126)=a** (Owner, 2026-12-28): Address post-v2 residuals `#3b` and `#4` in a narrow `v0.57.2` follow-up ticket using general structural rules only (no hardcoded macro blacklist); keep `#3c` (repo-wide truncation disclosure note) as an intentional boundary.

## Open Decision Queue

Last ID: (10139)

- **(10135) [open] [policy] `#4` Shape B (`DECLARE_INTERFACE_(IFoo, IUnknown) { ... }` body-bearing macro blocks): keep as intentional `possible`-tier boundary or filter?**
  - Context: Static code analysis separated `#4` into Shape A (error-recovered declaration swallowing a stray `}`) and Shape B (type-less `function_definition` with a `{ ... }` body). For Shape B, the `possible` row's signature is often the only indexed entry carrying the declared interface identifier (discoverable via `match_in: signature`), while filtering type-less body-bearing definitions generally would also drop `TEST(...)`/`TEST_F(...)` macro blocks and error-recovered constructors whose owner was lost. Promoting macro arguments to type names would require brittle per-macro rules.
  - Options:
    - `(a)` **(Recommended)** Fix Shape A with a general structural rule; keep Shape B as an intentional `possible`-tier boundary, pin it in regression tests, and document the boundary.
    - `(b)` Also suppress type-less body-bearing `function_definition` nodes (accepting recall loss on macro-defined interfaces and risk to `TEST(...)` / owner-lost constructors).

- **(10136) [open] [technical] `#3b` Exact-name fallback flag, indexable-only gating, and disclosure notes**
  - Add an internal `Query.ExactName` flag (`fs_symbol_search.go` sets it only when definition kinds are requested and `match_in` is empty or `name`) and, when `ExactName && SkipIndexed`, rewrite simple `^Ident$` / `^(A|B)$` via `usageNamePattern` only for `Indexable(rel)` files reaching `textScan.scan` (failed, truncated, or >2 MiB) over (i) language-specific "definition-bearing line" heuristics or (ii) rewriting non-indexable/degraded full-fallback text scans — keeps zero extra git/file I/O, avoids brittle heuristics, and preserves line-anchored semantics for docs and degraded fallback. Emit two additive notes: (1) disclose word-bounded text matches when the rewrite produces `text` rows from unserved files; (2) emit a dedicated definition-side anchored zero-row note (distinct from `UsageNoteAnchored`) only when a line-anchored pattern was not rewritten and truncation or full text fallback applied (so clean `^Typo$` misses stay quiet).

- **(10137) [open] [technical] `#4` Shape A CST-verified structural filter and `cpp` parser revision bump (`+r4` -> `+r5`)**
  - Verify the exact Tree-sitter CST shape with a failing synthetic fixture first, then in `extract_cpp.go` drop a `cppDeclaration` declarator when `type == nil`, the declarator is a plain-identifier `function_declarator`, `name != leafName(owner)`, and the declaration holds an error/stray closing brace `}` outside any body (without requiring `s.class && s.cleanClass`) over relaxing `cleanClass` globally — valid C++ prototypes never contain a stray `}`, whereas relaxing `cleanClass` would wrongly drop real constructors on misparsed class names. Bump `parserRevisions["cpp"]` from `+r4` to `+r5` in `wscodeindex/store.go` (cpp-only, avoiding unnecessary `.c` re-extraction unless tests pin them identically) over keeping `+r4` — immutable `(oid, parser_version)` blobs require a revision bump so `develop`-built caches re-extract cleanly.

- **(10138) [open] [announced] Compatibility tier (`T0`), ticket placement, and target release (`v0.57.2`)**
  - Cited: `AGENTS.md` Compatibility Tiers, `ai-docs/manuals/release-compatibility.md` (Row 142), Owner `(10126)=a`. Strictly **T0** (no MCP schema, parameter, wire, or durable-store format change; notes are additive; regenerable code-index blobs rebuild automatically on parser revision bump). Standalone single-phase bug ticket targeting `v0.57.2` on `develop` (leaving `v0.57.1` untouched); update `release-compatibility.md` Row 142 (unreleased vs `v0.57.0`) or append the next free row at land time if `+r4` has already shipped.

- **(10139) [open] [policy] Promote to `ready/` immediately after settling the queue and hand off to Home Main `v0.57.2` queue?**
  - Context: Per `/lead-ticket`, once the queue above is settled, this ticket can proceed directly to local `ready/` promotion (Sage review) on Office PC and handoff to Home Main's `v0.57.2` execution queue.
  - Options:
    - `(a)` **(Recommended)** Promote immediately to `ready/` via `ticket-handler` after settling `(10135)`–`(10138)` and hand off to Home Main `v0.57.2` queue.
    - `(b)` Keep settled ticket parked in `todo/` backlog for later.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **No hardcoded macro blacklists:** Per `(10126)=a`, `#4` must use general structural rules only — never hardcode `DECLARE_MESSAGE_MAP`, `DECLARE_INTERFACE_`, or similar SDK macro names in extractor logic.
- **No extra file I/O or latency regression:** Per `(9966)=b` and `performance.md`, `#3b` must not add extra git invocations, file reads, or full-repo rescans on healthy indexed repositories.
- **Confidentiality:** Use minimal synthetic C++ fixtures or standard public MFC/Win32 SDK macro forms only; never record proprietary repository names, paths, symbols, or stats.
- **Out of scope:**
  - `#3c` repo-wide truncation disclosure note (kept as intentional boundary per `(10126)=a`).
  - `#6` non-UTF-8 (CP949) `ws/fs.read` JSON serialization error (separate tool/scope).
  - Hardcoded macro-argument-to-type promotion rules.

## Phases

### Phase 1: Truncated-file exact-name fallback and C++ recovery macro filter

Subject to settling Open Decision Queue `(10135)`–`(10138)`:

- **Goals:**
  1. Ensure definition searches with anchored exact-name patterns (`^Name$`, `^(A|B)$`) recover matches in truncated, parse-failed, or oversized indexable files via the existing text-fallback pass with clear additive disclosure notes and no regression to usage queries or healthy-file behavior (`#3b`).
  2. Confirm the Tree-sitter CST shape of `#4` Shape A (`DECLARE_MESSAGE_MAP() }` / stray `}` inside a type-less macro declaration) with a failing synthetic fixture, suppress it using a general structural rule without breaking constructors, and codify the settled Shape B boundary (`#4`).
  3. Update parser revision and compatibility ledger documentation as settled in `(10137)`–`(10138)`.
- **Verification:**
  - Unit and integration tests under `agents-plugin-tool/internal/mcp` (`fs_symbol_truncation_dedup_test.go` / `fs_symbol_truncation_test.go`, `fs_symbol_usage_anchor_test.go`) covering `^Name$` and `^(A|B)$` on truncated files, deduplication against early AST rows, non-indexable file preservation, and both additive notes (including quiet clean misses).
  - Unit tests under `agents-plugin-tool/internal/wscodeindex` (`extract_cpp_macro_test.go`, `text_test.go`, `store_cpp_revision_test.go`, `extract_cpp_test.go`) covering the Shape A failing-then-passing synthetic fixture, constructor non-regression on misparsed classes, Shape B settled behavior, and parser revision pinning.
  - Run `TestWindowsTestStaticGuards` and targeted Go test suites per `ai-docs/manuals/testing.md`.

