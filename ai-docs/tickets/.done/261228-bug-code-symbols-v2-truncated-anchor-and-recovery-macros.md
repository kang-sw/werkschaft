---
title: "code.symbols v2 잔여 2건 수정 — 절단 파일 정확 이름 폴백(#3b) 및 오류복구 매크로 필터(#4)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans: "follow-up for post-rebenchmark residuals #3b and #4"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 79bdb5947e883b07
promoted: 2026-12-28
completed: 2026-12-28
---

# Fix code.symbols v2 Truncated-File Exact-Name Fallback and C++ Recovery Macro Ghosts

## Background

Post-landing live re-benchmarking of `ws/code.symbols` v2 (`261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans`) on a legacy C++ codebase confirmed that anchored usage lookup, `#ifndef/#else` span tracking, early-symbol truncation deduplication, and binary-file disclosure are fixed, while surfacing two remaining narrow defects:

1. **Truncated-file exact-name definition fallback (`#3b`):** When a large indexable file hits the per-file extraction cap (or fails parsing / exceeds the 2 MiB size ceiling), `ws/code.symbols` falls back to text scan (`SearchText`) for unserved files. Unanchored or `\bName\b` queries find symbols past the truncation point, but `kind: def` (or other definition kinds) with an anchored exact-name pattern (`^Name$` or `^(A|B)$`) returns zero rows because `SearchText` evaluates `^`/`$` against the entire source line rather than the identifier, and definition queries emit no anchored-pattern disclosure note.
2. **C++ error-recovery macro ghosts (`#4`):** Clean-class macro filtering removed macro call ghosts inside well-formed classes, but two structured-AST `possible`-tier shapes still surface on macro-heavy C++ headers:
   - **Shape A (stray closing-brace macro declaration):** When a semicolon-less macro call stands before an access specifier and a second one ends the class, Tree-sitter error recovery swallows the class's `}` into the first call's declaration (`DECLARE_X() protected: DECLARE_MESSAGE_MAP() }`). The whole class then parses as an `ERROR` node instead of a `class_specifier`, so the declaration is visited with no class scope and an empty owner. `cppIsMacroCall` returns false there (`s.class` is false), and `DECLARE_X` leaks as a `possible` `fn` row. A lone `DECLARE_MESSAGE_MAP()` before `};` is already filtered.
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
- **(10140) Owner-lost declarations fall under the Shape A rule** (technical, auto-confirmed 2026-12-28): Apply `(10137)` in C++ also when the owner is empty, so `name != leafName(owner)` holds for every name there. A valid constructor declaration ends at its own `;` and never holds the swallowed `}`, so `CWidget();` in the same `ERROR` class keeps its row. The rule stays gated on `x.lang == "cpp"`, because `c` stays at `+r4`.
  - *Rejected:* Requiring a non-empty owner (the confirmed Shape A has none, so the ghost would stay); recovering the class name from the `ERROR` node (extra logic that only helps an invalid constructor without `;`).
- **(10141) The word-match note follows the returned page** (technical, auto-confirmed 2026-12-28): Emit note 1 of `(10136)` when the returned page holds at least one `text` row that the rewritten matcher produced, that is, a row in an `Indexable` file under `ExactName && SkipIndexed` with an exact-name pattern.
  - *Rejected:* Following the total text count (`SearchText` returns one count for rewritten and whole-line matches together, so the note could appear with no such row).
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
- **Remaining `#4` boundary:** Macro calls that the parser reads with a `type` field (for example `BEGIN_MAP(X)` followed by `ENTRY(Y)`), and type-less macro calls merged into a `function_definition`, stay as `possible` rows. `(10137)` covers type-less declarations only.
- **Confidentiality:** Use minimal synthetic C++ fixtures or standard public MFC/Win32/GoogleTest macro forms only; never record proprietary repository names, paths, symbols, or stats.
- **Out of scope:**
  - `#3c` repo-wide truncation disclosure note (kept as intentional boundary per `(10126)=a`).
  - `#4` Shape B filtering or macro-argument-to-type promotion (kept as intentional `possible`-tier boundary per `(10135)=a`).
  - `#6` non-UTF-8 (CP949) `ws/fs.read` JSON serialization error (separate tool/scope).

## Prior Decisions

- cb67f6f9bc (2026-12-28, commit): "scope.cleanClass was added to extract.go because a member cannot otherwise tell whether its owner's name was parsed cleanly." — bearing: constrains
- cb67f6f9bc (2026-12-28, commit): "Rejected: macro name lists and #define resolution (brittle)" — bearing: supports
- 261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans (2026-12-28, Decisions (9982)): "leave file-scope macros (`IMPLEMENT_*`) as a documented C implicit-`int` boundary" — bearing: constrains
- 5a546c0ac2 (2026-12-28, commit): "The pager records matched lines of truncated files in both consume and probe, before the page window, so text counts and next_offset agree on every page." — bearing: constrains
- 5a546c0ac2 (2026-12-28, commit): "Rejected: leaving out matched lines of every file, which would change the healthy-file fallback." — bearing: supports
- b8546e8cdd (2026-12-28, commit): "The truncation note leads the text-tier notices, right after the lower-bound notes, because bounded direct text drops later notes" — bearing: constrains
- c1d9618a72 (2026-12-27, commit): "Result.ServedAll keeps its completeness contract; the new Result.TextQuery decides narrowing." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/fs_symbol_search.go, agents-plugin-tool/internal/wscodeindex/text.go, agents-plugin-tool/internal/wscodeindex/extract_cpp.go, agents-plugin-tool/internal/wscodeindex/store.go |
| scope.surface | cross-module | internal/mcp sets Query.ExactName and internal/wscodeindex consumes it; tool output gains two additive notes |
| scope.new_public_symbol | yes | exported field wscodeindex.Query.ExactName, internal package |
| scope.new_type_contract | no | one field on the existing Query struct; no new type |
| scope.test_surface | existing | internal/mcp/fs_symbol_truncation_dedup_test.go, internal/wscodeindex/text_scope_test.go#L145, extract_cpp_macro_test.go, store_cpp_revision_test.go |
| complexity.reuse_points | confirmed | internal/wscodeindex/usage.go#L754-L781 usageNamePattern, usage.go#L785 usageLineAnchored, git.go#L446 Indexable, extract_cpp.go#L187-L197 cppIsMacroCall |
| complexity.side_effect_risk | moderate | searchText and textScan are shared by every definition and usage text fallback; ExactName gates the change |
| risk.correctness | moderate | per-file matcher choice and a CST error-recovery rule; the Shape A CST was confirmed by a scratch probe at HEAD |
| risk.fit | low | reuses the usage-side name matcher and extends the existing macro filter |
| risk.test | moderate | shared +r4 pin in store_cpp_revision_test.go#L36 must split per language; Shape A fixture depends on parser recovery |
| risk.security_or_contract | low | T0 per (10138): no schema, argument, or store format change |

## Phases

### Phase 1: Truncated-file exact-name fallback and C++ recovery macro filter

- **Goals:**
  1. **`#3b` Truncated-file exact-name definition fallback:**
     - Add exported `Query.ExactName` in `agents-plugin-tool/internal/wscodeindex` and set it in `agents-plugin-tool/internal/mcp/fs_symbol_search.go` only for definition-kind queries with empty or `name` `match_in`. This covers every call whose parsed definition kinds are not empty: an omitted `kind` (it defaults to `def`), any definition kind, and a mixed definition and usage list. Usage-only and zone-only calls leave it unset.
     - In `searchText` / `textScan.scan`, when `ExactName && SkipIndexed`, compile `usageNamePattern(q)` and apply it only when `Indexable(rel)` is true (failed, truncated, or >2 MiB files reaching scan). Keep healthy files, non-indexable docs/markdown, and degraded full fallback (`SkipIndexed == false`) on whole-line matching.
     - `SearchText` (`text.go`) returns only rows, a count, and an error, so the word-match note is decided from the page's rows per `(10141)`. In the MCP handler `match_in` already defaults to `name` (`fs_symbol_scope.go#L159-L176`).
     - Emit the two additive disclosure notes settled in `(10136)=ok` (word-match disclosure when the rewrite yields `text` rows; dedicated definition-side anchored zero-row note only when unrewritten line-anchored + truncation/fallback applied, keeping clean `^Typo$` misses quiet). Both join the text-tier notices after the truncation note, which stays first.
  2. **`#4` C++ error-recovery macro filter (Shape A) and Shape B boundary:**
     - First add this failing synthetic fixture, which reproduces Shape A at HEAD (the code after the class is needed):

       ```cpp
       class CWidget {
         CWidget();
         DECLARE_X()
       protected:
         DECLARE_MESSAGE_MAP()
       };
       int after();
       ```

       Today it yields `type t2 1-6 CWidget`, `fn t2 2-2 CWidget` (keep), `fn t2 3-6 DECLARE_X` (the ghost), and `fn t2 7-7 after`. The ghost's CST is a `declaration` without a `type` field whose children are the `function_declarator` (`identifier` `DECLARE_X`), an `ERROR`, and `;`. The `}` is a direct child of that `ERROR`, and the `ERROR` is a direct child of the declaration.
     - Implement the general structural suppression rule in `agents-plugin-tool/internal/wscodeindex/extract_cpp.go` for `cppDeclaration` (C++ only, no `type`, plain-identifier `function_declarator`, `name != leafName(owner)`, error/stray `}` outside any body; an empty owner counts as different per `(10140)`) without relaxing `cleanClass` globally and without any macro name list.
     - Keep Shape B (`DECLARE_INTERFACE_(IFoo, IUnknown) { ... }`) as an intentional `possible`-tier boundary, pin it in `extract_cpp_macro_test.go`, and document the boundary briefly in code comment/test rationale.
  3. **Parser revision & compatibility ledger:**
     - Bump `parserRevisions["cpp"]` from `+r4` to `+r5` in `agents-plugin-tool/internal/wscodeindex/store.go` (`cpp`-only) and update the revision-pinning tests. `store_cpp_revision_test.go#L36` checks one shared `+r4` for both languages in a loop, so give each case its own expected version; `extract_cpp_test.go#L421` already lists `c` and `cpp` separately.
     - Update `ai-docs/manuals/release-compatibility.md` per `(10138)`: amend Row 142 (its shared `+r4` wording and test list) while it is unreleased, or append the next free row at land time.
- **Verification:**
  - `agents-plugin-tool/internal/mcp`: extend `fs_symbol_truncation_dedup_test.go` covering `kind: def`, an omitted `kind`, and a mixed `[def, ref]` list with `^Name$` and `^(A|B)$` on truncated files, early-AST deduplication, non-indexable markdown line-anchor preservation, degraded full-fallback line semantics + anchored zero-row note, word-match rewrite disclosure note (present after the truncation note when the page holds a rewritten row, absent when the page holds only non-indexable rows, per `(10141)`), and quiet clean `^Typo$` misses; run `fs_symbol_usage_anchor_test.go` for usage non-regression.
  - `agents-plugin-tool/internal/wscodeindex`: extend `text_scope_test.go` (next to `TestSearchTextSkipIndexed`) for per-file `ExactName && SkipIndexed` matcher gating; extend `extract_cpp_macro_test.go` (`TestExtractCppClassMacroCalls`) with the CST-confirmed Shape A fixture (the ghost is gone, and `CWidget();` in the same misparsed class keeps its row), and Shape B pinned-as-kept test; update `store_cpp_revision_test.go` and `extract_cpp_test.go` (`TestStoreParserVersionCppRevision`).
  - Run targeted Go tests (`./internal/wscodeindex/...`, `./internal/mcp/...`) and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.

### Result (6fd4c86f15) - 2026-12-28

- Landed the internal `Query.ExactName` gate and per-file exact-name matcher for narrowed text fallback in unserved indexable files. Healthy indexed files, non-indexable files, full fallback, matched-line exclusions, counts and paging retain their contracts. Two additive notes disclose rewritten text rows on the returned page and unrewritten anchored empty pages after truncation or full fallback.
- Confirmed Shape A with the failing synthetic C++ fixture before the fix. The structural C++ rule removes the ghost while preserving the constructor; its ERROR-only brace traversal is bounded to depth 8 / 256 children and keeps uncertain rows. Shape B remains a possible row, including signature lookup. C++ is `+r5`, C stays `+r4`.
- Strict T0: no MCP schema, argument or durable-store format changes. Amended only compatibility Row 142 against tagged `v0.57.1`; Row 143 remains reserved, Row 144 and next row 145 are untouched. Fixtures, comments and commit messages contain only synthetic legacy C++ or public macro forms.
- Verification: `go test -count=1 -json -timeout 10m ./internal/wscodeindex` and the same command with `-race` passed (728 test/subtest passes each). MCP `go test -count=1 -json -timeout 15m -run '^(TestFSSymbol|TestCodeSymbols|TestDoCodeSymbols)' ./internal/mcp` passed (102); the exact 17-test definition fallback, truncation, usage-anchor and healthy/degraded fallback selector passed with `-race`. All runs had 0 failures, skips and warnings. New tests were also run independently by their leaves; both changed packages passed `go vet`.
- Guards: `go test -count=1 -v -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` passed, with no new baselines. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `git diff --check` passed. The initial asset check found absent gitignored embeds in the unbuilt checkout; normal asset generation restored them before the passing check.
- Review scope: **full**, approved by the lead. Four fresh large read-only lenses (correctness, fit, test, performance) cleared `0e521a9c7f8c27337703cfe80aa647475048d9e6..f26a50dba39d8f73e3160e8305702d2bec100b26`, with no Critical or Important findings. Fresh large fit Round 2 cleared the Row 142 prose repair `f26a50dba3..6fd4c86f15`; the final covered range is `0e521a9c7f8c27337703cfe80aa647475048d9e6..6fd4c86f1533be5e36cc8571c1bdda2582332838`. Last code/test head: `cc65b0e2014df6ac31ff8e3a3729df0b675f4226`. Independent clean receipts are recorded; all findings artifacts were inspected and emitted no escalation signal.
- Minor review notes retained: anchored-note wording can imply search-wide emptiness on an empty later page; the reused name matcher can overselect unusual Unicode or dollar-delimited identifiers in tier-3 text; two recovery gates lack direct negative tests; minor predicate duplication and comment wrapping remain. These do not change the accepted contract or correct counts. Pre-existing manual baseline text still names `v0.56.2`; the lead directed reporting it without unrelated edits.
- Omitted: unfiltered MCP package/race suites and unrelated browser/frontend suites; the affected surface is covered by the focused normal and targeted race checks. No merge or push; retain the implementation branch for lead integration. Dogfood surprises: none.

