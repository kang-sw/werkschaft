---
title: code.symbols 사용처 앵커·절단 중복·바이너리 안내 및 C/C++ 전처리기 스팬·클래스 매크로 정확도 개선
related:
  261228-bug-code-symbols-binary-skip-truncation-and-usage-cap: landed predecessor (.done/); owns blobs.truncated, TruncationNote scoping, the binary-extension listing exclusion and Ledger Row 138
  261225-feat-code-index-cpp-rust-3tier-extractor: landed (.done/); owns visitCpp, the C/C++ gap scanner, macro masking and per-language parserRevisions
  261225-epic-optimistic-layered-treesitter-symbol-grep: epic tracking code.symbols follow-ups
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 6ee1ce413905c4ba
sage-review-design-reviewed: 6ee1ce413905c4ba
promoted: 2026-12-28
completed: 2026-12-28
---

# code.symbols Usage Anchors, Truncation Dedup, Binary Disclosure, and C/C++ Span/Macro Accuracy

## Background

Following a Windows benchmark of `ws/code.symbols` on a legacy C++ codebase after landing `261228-bug-code-symbols-binary-skip-truncation-and-usage-cap` (`460a7bc3ffa2`), five concrete tool-quality defects were surfaced and root-caused against `agents-plugin-tool/internal/wscodeindex/` and `agents-plugin-tool/internal/mcp/`:

1. **Anchored / leading-whitespace usage patterns silently return 0 rows** while still emitting `complete: all in-scope candidate files classified`. Because `def` matches `name`/`qname` (`wscodeindex/query.go:828`) whereas usage/zone kinds (`possible_call`, `ref`, `type_ref`, `import`, `code`, `comment`, `string`) match the raw source line (`usage.go:391`, `usage_classify.go:104`) and classify the AST node at the match's **start byte** (`usage_classify.go:108,220`), `^Symbol$` only matches when the entire line is `Symbol`, and `^\s+Symbol` lands its start byte on whitespace (classifying as the enclosing block -> 0 rows). Plain word boundaries (`\bSymbol\b`) already work.
2. **Truncation disclosure lacks file/bound detail and duplicates AST + text rows.** The per-file extraction limit is 20,000 symbols (`extract.go:43,532`) or nesting depth 192 / 2^20 nodes (`extract.go:196`), not line count, yet `index.go:75-85` emits a generic note naming neither the truncated file(s) nor the bound. Meanwhile `failed_paths.go:118` routes truncated files whole into the text tier and `mcp/fs_symbol_search.go:240` appends text rows without deduplicating against already-returned AST rows, emitting duplicate `confirmed` + `text` rows for symbols before the cap and inflating `counts.text`.
3. **Explicit single-file binary paths return silent 0 rows with a misleading `complete` note.** Naming a single file disables the binary-extension exclusion (`text.go:223`), so the binary callback never fires (`text.go:183`) and `git grep -I` silently drops NUL files (`text.go:251`). On a real binary (e.g., `.png`/`.dll`), `possible_call` returns 0 rows and reports `complete: all in-scope candidate files classified`. Additionally, the existing binary-exclusion note tells agents `Use fs.grep for raw text in those files`, even though explicit `fs.grep` rejects real NUL binaries (`mcp/server_fs_match.go:446`).
4. **C/C++ gap-scanner span overrun across `#ifndef`/`#else` brace splits.** In legacy C++ functions whose conditional branches each hold an unbalanced brace (`#ifndef M` / `else if (b) {` / `#else` / `else if (c) {` / `#endif`, sharing one closing `}`), tree-sitter falls back to error recovery and the C/C++ gap scanner (`extract_cpp_gap.go:153,175-183`) resets statements on preprocessor directives without tracking conditional branches (inside a gap the split `#if*` arrives as a `#` token through `feed` and its `#else`/`#endif` as `preproc_call` nodes that `extract_cpp_gap.go:110-113` skips after `boundary()`, while a well-formed conditional nested in the gap sends all of its directives through `feed`)—counting `{`/`}` across **both** `#if` and `#else` branches. Unbalanced brace depth stretches a function's `end` line past its actual closing `}` (up to a distant `}` or the gap end at `extract_cpp_gap.go:490`), wasting agent read budgets. The brace-neutral shape, with no brace in either branch and one shared `{` after `#endif`, already ends correctly today. Existing fixture `extract_cpp_test.go:233-248` pins a broken split span, as do four more listed in Phase 2. A second cause sits outside the gap scanner: an error-recovered `function_definition` (`HasError()`, Tier 2) can inherit a parser end far past its true closing `}` even when every conditional branch has balanced braces, because `extract.go:525` takes `End` from the node and the gap scanner only runs on `ERROR` nodes.
5. **C++ class-body macro invocations extracted as phantom `def` methods.** `cppDeclaration` (`extract_cpp.go:162-174`) emits every `declarator` with a function name without verifying the presence of a return type. Class-body macro declarations with no return type (such as `DECLARE_MESSAGE_MAP()` or `DECLARE_DYNAMIC(MyClass)`) parse as type-less member declarations (`meta.decl = true`) and appear as phantom `method` definitions, even inside cleanly parsed class headers.

A sixth benchmark item—`ws/fs.read(format: "json")` rejecting non-UTF-8 (CP949) windows—belongs to `ws/fs.read`, not `ws/code.symbols`, and is tracked separately so the JSON lossless contract is preserved.

Under the Owner's dedicated focus-management directive for `ws/code.symbols` (`(9966)=b`, 2026-12-28), every fix below is designed around the tool's core purpose (fast AST-assisted search, low AhnLab V3 syscall cost, clean agent ergonomics, T0 compatibility) and explicitly weighs engineering trade-offs rather than introducing language-specific hacks or latency regressions.

## Decisions

- **Implementation dispatch (2026-12-28):** Deliver both phases together for `v0.57.2+` on `develop`, based on `33a77ed322d6d9f57997ede1f23e551421855c6c`. Compatibility Ledger Row **142** is reserved for this ticket and advances the next row to **143**. This supersedes the original Row 141 reservation; Rows 139–141 belong to parallel work. Keep SQLite schema version 1 and combine all C/C++ extraction changes under one `+r4` invalidation.

- **(9966) Immediate `ready/` focus-managed follow-up with tool-purpose & trade-off discipline (2026-12-28):** Treat `ws/code.symbols` as a dedicated focus-managed tool and move immediately to a `ready/` follow-up ticket for the legacy C++ codebase benchmark findings, explicitly evaluating tool purpose and engineering trade-offs for each change rather than applying blind workarounds.
  - Rejected: Parking these findings in `todo/` backlog (`a`) or closing without follow-up (`c`).
- **(9979)=ok Ticket placement, scope, and T0 compatibility (2026-12-28):** Standalone two-phase bug ticket (`todo/` -> `ready/`), stem `261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans`, Compatibility Tier **T0 Transparent** vs `v0.57.0` (`c`/`cpp` `+r2` -> `+r4` in Phase 2, zero SQLite schema version bump, additive `span_open` meta; records Compatibility Ledger Row `142`, reserved by the implementation dispatch), splitting the unrelated `ws/fs.read` CP949 JSON error-hint item out of `code.symbols` into `dogfood-followups`.
- **(9980)=ok Phase 1 query, truncation-dedup, and explicit-binary disclosure (zero parser reparse) (2026-12-28):**
  1. *Anchored / leading-whitespace usage patterns:* skip leading spaces/tabs inside each line match before picking the AST classify byte (`usage_classify.go:108,220`); for a fully anchored simple literal or literal alternation (`^X$` / `^(A|B)$`) on Group B usage kinds (`possible_call`, `ref`, `type_ref`, `import`), line-scan using the existing literal/git prefilter and retain rows whose classified callee/identifier matches `X` (zero extra V3 syscalls); for any other anchored usage pattern returning 0 rows, emit a diagnostic note explaining that usage kinds match source lines rather than symbol names (and document this in the `pattern` parameter schema).
  2. *Truncation dedup & disclosure:* collect matched AST `(path, start_line)` pairs for truncated files in the pager (bounded by `RowCap`, memory-only) and pass them as an exclude set to `SearchText` (`mcp/fs_symbol_search.go:240`) so truncated files do not emit duplicate `confirmed` + `text` rows or inflate `counts.text`; enrich the truncation note (`index.go:75-85`) to list up to 3 visible relative truncated file paths and state the actual bound (`20,000 symbols or nesting/node bound`).
  3. *Explicit binary path disclosure:* for a single-file, non-indexable explicit `path` target, NUL-sniff the head (1 guarded open + 8,000 bytes) and when binary emit `file is binary; not searched` while suppressing `complete: all in-scope candidate files classified`; tighten the existing binary-skip note so it does not claim `fs.grep` searches real NUL binaries.
  - Rejected: Switching all usage matching to identifier-only (breaks `Foo\(`, `obj\.Close`, and qualified line patterns); suppressing the truncation note by query pattern (unsafe because dropped definitions past the cap could still match, and anchored `def` misses text fallback); refusing explicit files by extension (breaks pinned text-with-binary-extension behavior such as `blob.BIN`).
- **(9981)=ok Phase 2 C/C++ gap-scanner preprocessor conditional stack + `span_open` metadata (2026-12-28):** Add an in-memory `#if`/`#ifdef`/`#ifndef`/`#else`/`#elif`/`#endif` brace-depth stack to `extract_cpp_gap.go` (saving depth on `#if*`, restoring at `#else`/`#elif`, and counting only the first branch, matching ctags) and attach additive `span_open: true` metadata whenever a gap-scanner span ends only because the gap ended. Expanded by (10014), which also covers structured error-recovered functions.
  - Rejected: Clamping long spans by max line count or next column-0 declaration (risks silently truncating legitimate long functions).
- **(9982)=ok Phase 2 general C++ class-body type-less macro filter + single shared `c`/`cpp` `+r4` revision bump (2026-12-28):** In `extract_cpp.go` (`cppDeclaration`), skip a declaration only when ALL hold: C++ language, inside class scope, enclosing class header parsed cleanly (no unmasked export macro garbling the class name), no `type` field (`decl`), plain unqualified identifier, name differs from the class leaf name (not `~` destructor, `operator`, or conversion operator), and exempting the nested `STDMETHOD(name)` shape; leave file-scope macros (`IMPLEMENT_*`) as a documented C implicit-`int` boundary; bundle both Phase 2 extractor fixes under a single `c`/`cpp` `+r4` bump (`store.go:58-59`).
  - Rejected: Hardcoding framework/MFC macro name lists (brittle); performing two separate parser-revision bumps (double C/C++ V3 reparsing).
- **(9993) Later conditional branches track braces locally (technical, auto-confirmed 2026-12-28):** Refines (9981). `#else`/`#elif` bodies count braces from the restored entry depth, close only spans opened inside that branch, and at `#endif` the scanner resumes at the first branch's exit depth.
  - Rejected: Ignoring braces in later branches entirely (a function wholly inside `#else` would have its body read at depth 0, turning locals such as `Foo bar(1, 2);` into candidate functions).
- **(9994) Binary disclosure suppresses every `complete:` variant (technical, auto-confirmed 2026-12-28):** Extends (9980) item 3 from the usage-only note to the definition and mixed notes for the same explicit binary `path`.
  - Rejected: Suppressing only the usage variant (a `def` or mixed call would still claim completeness beside `not searched`).
- **(9995) Anchored identifier matching leaves zone kinds alone (technical, auto-confirmed 2026-12-28):** In a call mixing Group B and Group C kinds, `^X$` matches identifiers for Group B rows and whole lines for `code`/`comment`/`string` rows.
  - Rejected: One relaxed pattern for both groups (zone rows would match lines the caller's pattern excludes).
- **(9996) Dedup covers usage rows in mixed calls (technical, auto-confirmed 2026-12-28):** The text exclude set also takes `(path, line)` of usage rows in truncated files. These rows are already in memory, because the text tier runs only when classified rows did not fill the page.
  - Rejected: Excluding definition rows only (a `def` plus `ref` call would still repeat usage lines as text).
- **(9997) Pending spans follow their branch (technical, auto-confirmed 2026-12-28):** Refines (9993). Pending spans are saved and restored with brace depth. At `#endif` the first branch's pending spans resume, joined by later-branch spans still open below the first branch's exit depth, so both headers of a split function close at the shared `}`. Spans pending at `#if*` stay suspended in later branches: only the first branch may close them. A later-branch span at or above the first branch's exit depth is not rejoined and keeps the gap-end line with `span_open: true` (known limit).
  - Rejected: Dropping every span opened in a later branch at `#endif` (those spans would keep the gap-end line).
- **(9998) A failed sniff makes no binary claim (technical, auto-confirmed 2026-12-28):** Refines (9980) item 3. When the guarded open or read fails, never report the file as binary. A denied file stays undisclosed, as in `openText` (`fs_symbol_scope.go:464-473`), and a visible read error withholds `complete:`.
  - Rejected: Treating an unreadable file as binary (a false claim, and it could reveal a protected path).
- **(10014)=a Expand Defect 4 to structured error-recovered functions (2026-12-28):** Reopens and expands (9981). Phase 2 delivers both parts:
  1. *Fail-open brace clamp:* for C/C++ `function_definition` rows whose node reports `HasError()`, scan the body lexically from its opening `{` (skipping comments, string/char literals and raw strings) until depth returns to 0, and set `End` to that line only when it is strictly shorter than the parser's `End`. Keep the parser's `End` whenever uncertain: constructor member-initializer lists, function-try-blocks, asymmetric `#if*`/`#elif`/`#else` brace deltas, or macro-hidden braces. Clean parses pay nothing and do not change.
  2. *Gap scanner:* keep the (9981) conditional-branch stack and `span_open` tracking for `ERROR` gaps.
  - Rejected: Clamp only, without gap-scanner branch tracking (b); gap scanner only, leaving structured `HasError()` overruns unfixed (c).
- **(10069) Leftover-brace check detects macro-hidden braces (technical, auto-confirmed 2026-12-28):** Refines (10014). After depth first returns to 0, keep scanning to the parser's end, counting the first branch of each conditional. If depth goes below 0, a macro may have hidden a `{` and the first close may be too early, so bail out. A hidden `}` keeps depth above 0 at the true close, so the scan either never closes and bails out, or closes later at an enclosing `}`, which leaves the span too long but never too short. The check also bails out when the parser's end swallows an enclosing namespace or class `}`; that overrun stays (known limit), so namespaced code and inline methods benefit little. Two narrow wrong clamps remain (known limits): a surplus visible `{` between the first and the true close offsets the hidden one (`{ BEGIN(x) a; } if (c) { b; END }`), and a parser end that already falls before the true close.
  - Rejected: Macro name lists or resolving `#define` bodies (brittle, and the definitions usually live in headers the extractor does not read).
- **(10070) The clamp has a per-file scan budget (technical, auto-confirmed 2026-12-28):** Refines (10014). Nested error-recovered functions can rescan the same bytes, so cap the total bytes scanned per file at 4 times the source length and keep the parser's `End` past it.
  - Rejected: An unbounded scan (cost grows with nesting depth times file size).
- **(9983)=a Promote immediately to `ready/` (2026-12-28):** Promote `261228-bug-code-symbols-usage-anchors-truncation-dedup-and-cpp-spans` to `ready/` immediately after settling `(9979)`–`(9982)`, aligned with `(9966)=b`.
  - Rejected: Keeping in `todo/` backlog (`b`).

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` — Compatibility Tier **T0 Transparent** vs tagged `v0.57.0`:
  - Baseline is tagged `v0.57.0` (`c`/`cpp` at `+r2` in `store.go:46-47`; `+r3` exists only on unreleased `develop` per Row `138`).
  - Phase 2 bumps `c` and `cpp` parser revisions to `+r4` once (covering both #2 and #4) adds additive `span_open` metadata on gap-scanner open spans, and only ever shortens `End` on error-recovered function rows (10014).
  - Zero SQLite `storeSchemaVersion` bump (`store.go:278-279` refuses newer schema versions). `blobs` is keyed by `(blob_oid, parser_version)` (`store.go:93-103`) with `ON CONFLICT DO NOTHING` (`:335-336`); older daemons treat mismatched revisions cleanly as a remap/cache miss in the regenerable `code-index.sqlite` cache without data corruption.
  - Record a Compatibility Ledger row in `ai-docs/manuals/release-compatibility.md` (reserved Row `142`; Rows `139`–`141` are reserved by parallel work).
- Convention: `ai-docs/manuals/performance.md` — Preserve AhnLab V3 syscall budgets:
  - Phase 1 adds zero extra disk I/O for anchored usage matching and truncation dedup, and performs at most one 8,000-byte guarded open strictly on explicit single-file non-indexable targets.
  - Phase 2 bundles both C/C++ extractor fixes under a **single** `c`/`cpp` `+r4` revision bump so existing C/C++ caches incur at most one reparse.
- Convention: `ai-docs/manuals/testing.md` — Follow `rule.unified-test-wait-criteria`; add deterministic unit/migration tests covering every fix and mixed-revision store compatibility (seeding `+r2` rows like `TestStoreTruncatedColumnMigration`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` — Keep `pattern` tool documentation, notes, and fixtures downstream-clean (never reference internal/external proprietary repo paths or names).
- **Generated tool surfaces:** The `pattern` description is authored in `agents-plugin-tool/internal/mcp/toolsot/24_code.d.ts:15`. Regenerate `internal/mcp/tools_generated.go` with `go generate ./internal/mcp` (`server_schemas.go:8`), refresh `internal/mcp/testdata/tools_golden.json`, and keep `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` green.
- **Confidentiality:** Never include proprietary or external benchmark repository names, local paths, file names, class/method names, source snippets, or repo-fingerprinting stats in tickets, code, tests, comments, or commit messages; abstract all real-world context strictly as `legacy C++ codebase` and use minimal synthetic C++ or standard public SDK examples only.
- **Out of scope:**
  - `ws/fs.read` CP949 JSON invalid-UTF-8 error message refinement (separate `fs.read` tool; tracked in `dogfood-followups`).
  - Arbitrary line-count or column-0 clamping of C/C++ function spans (rejected: risks silently truncating valid long functions).
  - Hardcoded MFC/framework macro name lists (rejected: brittle; use general C++ language rule only).
  - File-scope macro invocations such as `IMPLEMENT_*` (documented limit: implicit `int` ambiguity in C).
  - Tree-sitter structured error-recovery spans other than C/C++ `function_definition` rows, and functions where the (10014) clamp bails out (documented tier-2 limitation).

## Prior Decisions

- 261228-bug-code-symbols-binary-skip-truncation-and-usage-cap (2026-12-28, commit 82e9f89c73): "annotate filters the set by Scope (file or directory boundary) and then Include, because TruncationNote must not reveal files the caller may not see." — bearing: constrains
- 2d0550f050 (2026-12-28, commit): "Keep bounded, scoped extraction truncation separate from parse failures. Both affect completeness, but the parse failure guard must not count truncated paths." — bearing: constrains
- b8546e8cdd (2026-12-28, commit): "The binary note comes from Query.OnBinaryExclusion, which both listings call synchronously, so it appears once per call and only when git grep ran with the exclusions ((9921))." — bearing: constrains
- 261228-bug-code-symbols-binary-skip-truncation-and-usage-cap (2026-12-28, commit c22a7b4733): "git grep -I opens a file to find its NUL byte, so a filter on the Go side runs too late to avoid the open and the virus scan it triggers." — bearing: supports
- 261225-feat-code-index-cpp-rust-3tier-extractor (2026-12-25, commit 0270ebc65c): "Bump a language's suffix to invalidate only that language." — bearing: supports
- 261225-feat-code-index-cpp-rust-3tier-extractor (2026-12-25, commit 0270ebc65c): "STDMETHOD is NOT masked (cppMacroWrappedName reads its last argument)." — bearing: constrains
- 0bf1b6c320 (2026-12-26, commit): "Rejected 'last separator anywhere in span' because spans like foo(a.b) would move off the call." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wscodeindex usage.go, usage_classify.go, index.go, query.go, snapshot.go, text.go, extract_cpp.go, extract_cpp_gap.go, store.go; mcp fs_symbol_search.go, toolsot/24_code.d.ts; release-compatibility.md |
| scope.surface | public-interface | ws/code.symbols notes, pattern description, row filtering, and span_open meta |
| scope.new_public_symbol | no | no new tool or argument; Go plumbing between wscodeindex and mcp only |
| scope.new_type_contract | no | span_open is a new key in the existing free-form meta map (toolsot/24_code.d.ts SymbolGrep); no schema change |
| scope.test_surface | existing | extract_cpp_test.go, usage_test.go, text_binary_test.go, truncation_test.go, store_test.go, mcp fs_symbol_truncation_test.go, fs_symbol_usage_test.go |
| complexity.reuse_points | confirmed | failedPaths.inScope failed_paths.go:85; textBinarySniff text.go:39; sc.openText and sc.display fs_symbol_scope.go; fsSymbolMetaTags renders true flags fs_symbol_format.go:373; cppMacroWrappedName extract_cpp.go:350; skipDirective and skipQuoted extract_cpp.go:778,794 (neither handles raw strings) |
| complexity.side_effect_risk | moderate | text-tier counts and next_offset change for truncated files; c/cpp blobs re-extract once |
| risk.correctness | high | paging across excluded text rows, conditional-branch depth and pending spans, constructor versus macro discrimination, a wrong clamp would cut a real function short |
| risk.fit | low | extends existing scanner, pager and note paths under confirmed decisions 9979-9983 and 10014 |
| risk.test | moderate | revision pins and split-span fixture change; mixed-revision store and pagination cases are new |
| risk.security_or_contract | moderate | truncation note starts naming paths and must stay behind Scope and Include; T0 cache compatibility with v0.57.0 |

## Phases

### Phase 1: Anchored/leading-whitespace usage matching, truncation dedup/disclosure, and explicit binary notes

**Goal:** Fix the three zero-reparse query, dedup, and diagnostic defects in `wscodeindex` and `mcp` while preserving existing line-regex power, text-in-`.bin` support, and minimal V3 syscall overhead.

**Scope & Contract:**
1. **Anchored & leading-whitespace usage matching (`agents-plugin-tool/internal/wscodeindex/usage.go`, `usage_classify.go`, `internal/mcp/fs_symbol_usage*.go`, tool schema/docs):**
   - Advance the AST classification byte past any leading ASCII spaces/tabs inside the regex match before classifying the node (`usage_classify.go:108,220`), so patterns like `^\s+Foo\(` classify `Foo` instead of the enclosing block.
   - Detect fully anchored simple literal or literal-alternation patterns (`^Foo$` or `^(Foo|Bar)$`, no arbitrary line anchors/metacharacters outside the anchored identifier/alternation) on Group B usage kinds (`possible_call`, `ref`, `type_ref`, `import`): keep the existing unanchored literal prefilter for candidate line scanning, then retain rows whose classified callee/identifier matches the anchored literal set. The name check precedes the per-line kind dedup (`usage_classify.go:112`), so a non-matching first hit does not hide a matching later one. Zone kinds in the same call keep line matching (9995). `case_insensitive` also folds the name comparison, and `literal=true` never triggers this detection because `^Foo$` is then plain text.
   - For other anchored usage patterns (e.g., complex anchored line regexes) that return 0 rows, append a clear diagnostic note stating that usage/zone kinds match source lines rather than bare symbol names. Base it on the total classified row count, not on an empty page, so an `offset` past the end does not trigger it.
   - Clarify line-vs-name matching in the `pattern` parameter description (`toolsot/24_code.d.ts:15`), then regenerate as listed under `## Constraints`.
2. **Truncation row deduplication & informative note (`agents-plugin-tool/internal/wscodeindex/index.go`, `snapshot.go`, `failed_paths.go`, `text.go`, `internal/mcp/fs_symbol_search.go`):**
   - Collect matched AST `(path, start_line)` pairs for truncated files across the query's matched AST stream (bounded by `RowCap`; both pager paths, `consume` at `query.go:498` and `probe` at `query.go:660`) and pass them as an exclude set to `SearchText` so truncated files do not duplicate AST-returned symbols as `text` rows or inflate `counts.text` / skew `next_offset`. In mixed-kind calls the set also holds the usage rows of truncated files (9996). If the set reaches its bound, stop adding and keep the text rows: a duplicate is acceptable, a lost row is not.
   - Enrich the truncation note (`index.go:75-85`) to name up to 3 visible relative truncated file paths, filtered by both Scope and Include, (with `+N more` if > 3) and state the actual cap (`20,000 symbols or nesting/node bound`). Paths use the same display form as result rows (`fs_symbol_scope.go:477`), and an overflowed path set names none. Keep the `definition extraction was truncated` prefix (`fs_symbol_truncation_test.go:34`), then the bound, then the paths last, because direct text cuts each note at 256 bytes (`fsSymbolNoteBytes`, `fs_symbol_format.go:56,546`). Keep the existing scope-based trigger (`snapshot.go:206`, pinned at `mcp/fs_symbol_truncation_test.go:102`).
3. **Explicit single-file binary disclosure (`agents-plugin-tool/internal/wscodeindex/text.go`, `internal/mcp/fs_symbol_*.go`):**
   - When `path` targets a single non-indexable file, NUL-sniff the head via the guarded file opener, reusing `textBinarySniff` (8,000 bytes, `text.go:39`) (single-file calls only; zero impact on directory scans).
   - If binary (NUL detected), emit `file is binary; not searched` and suppress every `complete:` variant of `fsSymbolCompleteNote` (`fs_symbol_search.go:95-112`) for that call (9994). A failed open or read follows (9998).
   - Preserve explicit text files with binary-looking extensions (e.g., `blob.BIN` pinned at `fs_symbol_truncation_test.go:256-257`, `text_binary_test.go:75-76`).
   - Tighten the directory-level binary-exclusion note so it does not falsely state that `fs.grep` searches real NUL binaries (clarify it applies to raw text files with excluded extensions).

**Verification:**
- `go test ./internal/wscodeindex/... ./internal/mcp/...`
- New unit/integration tests covering:
  - `^\s+Foo\(`, `^Foo$`, `^(Foo|Bar)$`, `\bFoo\b`, and complex anchored 0-hit usage note across `possible_call`/`ref`/`type_ref`/`import` while verifying `obj\.Close` and `Foo\(` still match.
  - Truncated file returning AST symbols before cap + text symbols after cap with zero duplicate rows on page 1 and paginated `offset` pages, accurate `counts.text`, and note listing relative truncated file(s) + exact `20,000 symbols or nesting/node bound`.
  - Explicit single real-binary file (`.png`/NUL bytes) emitting binary note + suppressing `complete`, alongside unchanged `blob.BIN` text search test.
  - Mixed kinds: `^Foo$` with a usage kind plus a zone kind, and a truncated file queried with `def` plus `ref` without duplicate text rows.
  - `^Foo$` with `case_insensitive` and with `literal=true`, and no 0-hit note when `offset` is past the end of a non-empty result.
  - Direct-text truncation note with three long paths still showing the bound.
  - Denied and unreadable explicit files: no binary note, no disclosure of the denied path, no `complete:` on a visible read error.
- `TestToolsGeneratedFreshness`, `TestToolsGoldenParity`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` after the `pattern` description changes.

### Result (adf84afa67) - 2026-12-28

- Landed anchored/indented usage matching, Group B exact-name filtering before kind dedup, unchanged Group C line matching, total-count zero-hit diagnostics, and regenerated schema/golden/return-document surfaces.
- Landed bounded, request-owned truncated-file line exclusions across both pager paths and mixed usage rows, applied before text counts/paging. Truncation notes show the bound before up to three visible display paths; overflow names none.
- Landed guarded explicit-file binary disclosure (one extra open, at most 8,000 bytes), suppression of all completeness variants for binary/read errors, and accurate extension-exclusion guidance. Directory scans gain no file I/O.
- Integrated verification: `go test -count=1 ./internal/wscodeindex/...` passed (291 top-level passes, one Git reftable capability skip); `go test -count=1 ./internal/mcp/...` passed (3,848 top-level passes, 11 existing platform/opt-in skips). Required focused usage, dedup, binary, paging and scope tests pass.
- `go generate ./internal/mcp`, package-asset generation and `--check`, tool freshness/golden/return-shape/schema-cap checks and both catalog TypeScript syntax checks passed (31 surface tests, zero skips). The intended pattern-description change required refreshing only two code.symbols return-document hashes. Initial missing generated embedded assets were repaired before recompiling; the full MCP rerun passed. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed.
- Shared final review: four fresh read-only large lenses covered `33a77ed322d6d9f57997ede1f23e551421855c6c..86707d5ebe822835281e6d9091e62dd0c8e88cb4`, with zero Critical/Important findings. A stale shipped-guide minor was corrected with its manifest; fresh targeted fit review cleared `86707d5ebe..adf84afa67` and recorded a clean cumulative receipt through `adf84afa6731d84bc268353607b88d6bfacef679`. All findings artifacts were inspected; no escalation signal.
- Compatibility reservation is **Row 142**, **Next 143**, for both phases together on `v0.57.2+` develop. Rows 139–141 remain reserved for parallel work. No schema-version or argument/reply-shape change.

### Phase 2: C/C++ gap-scanner preprocessor stack, `span_open`, error-recovered function clamp, class-body macro filter, and single `+r4` bump

**Goal:** Eliminate preprocessor `#if/#else` brace-split span overruns, clamp overrunning error-recovered function spans when that is certain, and remove class-body type-less macro phantom definitions in C/C++ using general language rules under a single T0 `c`/`cpp` `+r4` parser-revision bump.

**Scope & Contract:**
1. **Preprocessor conditional brace-depth stack & `span_open` (`agents-plugin-tool/internal/wscodeindex/extract_cpp_gap.go`, `extract_cpp_test.go`):**
   - Maintain a conditional directive stack in the C/C++ gap scanner handling `#if`, `#ifdef`, `#ifndef`, `#else`, `#elif`, and `#endif`: push current brace depth on `#if*`, restore saved entry depth on `#else`/`#elif`, and carry only the first branch's net brace delta past `#endif` (matching ctags preprocessor handling, pure in-memory). Later branches track depth locally from the saved entry depth (9993).
   - Save and restore pending spans together with brace depth, as (9997) specifies. Each saved set must be a copy, because `braces` filters `st.pending` in place (`extract_cpp_gap.go:188,200`).
   - Send every conditional directive through one push/restore/pop handler, whichever shape it arrives in: `#`-prefixed tokens that reach `feed` (`extract_cpp_gap.go:153`; `#if*` of a split conditional, and `#if*`/`#else`/`#elif`/`#endif` of a well-formed conditional nested in the gap), or `preproc_call` nodes (`preproc_directive` text `#else`/`#elif`/`#endif`) that `:110-113` skips. An `#else`/`#elif`/`#endif` with no saved entry in the gap changes no depth.
   - When any gap-scanner span, function or type (`:241`), never finds its closing `}` and terminates only at the gap boundary (`extract_cpp_gap.go:490`), attach additive metadata `span_open: true`. Set it at emit and clear it when `}` closes the span, so spans dropped at `;` (`:199-206`) keep it (and surface it cleanly in text/JSON meta output without breaking existing wire shapes).
   - Update the five pinned spans that end at the gap end today. These are expected corrections, not regressions: `extract_cpp_test.go:117` (type A, 4-11 to 4-9), `:185` (type A, 3-11 to 3-8), `:210` (type A, 8-15 to 8-13), `:247` (split, 2-13 to 2-9), and `:261` (STDMETHOD A, 2-8 to 2-7).
   - Add synthetic regression fixtures, each followed by two more functions, so `end` lands on the true closing `}`. Confirm (a)-(c) fail before the fix:
     - (a) `#ifndef M` / `if (b) {` / `#else` / `if (c) {` / `#endif` with one shared `}`.
     - (b) Shape (a) with a balanced `#ifdef`/`#else`/`#endif` nested in the first branch.
     - (c) The `else if (b) {` / `#else` / `else if (c) {` form. The scanner also emits a phantom `if` function row for it today; that row is out of scope.
     - (d) The brace-neutral shape (one shared `{` after `#endif`), which passes today and must stay correct.
     - (e) One closing `}` in each branch: the first branch's `}` sets the outer span's `end`, and the later one does not overwrite it.
   - Clamp error-recovered function spans (10014) in `cppFunctionDef` (`extract_cpp.go:129-150`), the only place C/C++ `function_definition` rows are emitted:
     - Apply it to function rows (`:145,148`) only when `n.HasError()`. The misparsed-class row (`:141`) is not a function and keeps its span.
     - Start at the `{` of a `compound_statement` body. Bail out when the body has another shape (function-try-block) or the node has a `field_initializer_list` child. Also bail out when an ERROR or MISSING child, or a `:` that is not part of `::`, lies between the declarator and the body `{`, because recovery may take a brace initializer as the body.
     - Reuse `skipDirective` and `skipQuoted`, and add raw-string and digit-separator handling. Bail out on an unterminated literal or comment; `skipQuoted` returns the line end without reporting one, so check for it. `skipDirective` stops at the newline even when a `/*` comment opened on that line continues, so handle that comment or bail out.
     - Up to the closing `}`, require every branch of a conditional to have the same net brace delta, counting a missing `#else` as an empty branch. Bail out when they differ, when the closing `}` falls inside an open conditional, or when an `#else`/`#elif`/`#endif` has no opener inside the scan. After the closing `}`, only the first branch counts (10069), and such directives without an opener are ignored.
     - Apply the leftover-brace check (10069) and the scan budget (10070). A budget that runs out during the leftover check also keeps the parser's `End`. Clamp only when strictly shorter than the parser's `End`, and keep the row's tier. The clamp replaces the whole `max(...)` at `extract.go:525`, including the template anchor's end. Rows recovered from inside the old span (`recoverBody`) are still emitted.
   - Add synthetic clamp fixtures:
     - Overrun that fails before the fix: `void A(int a) { a = b c; for (int i = 0; i < n; i++ { x(); } }` over several lines, followed by a function holding a balanced block plus `#ifdef M` / `if (a)` / `#endif` / `{ x(); }`. `A` runs to the second function's end today and must end at its own `}`.
     - Test each bail-out on the scan helper directly with an overlong end, because the parser already ends the simple forms correctly and an extractor-level fixture would pass without the bail-out: member initializers, function-try-block, asymmetric branches, hidden `{`, hidden `}`, exhausted budget, unterminated literal and comment, a directive-line comment that continues below, the closing `}` inside an open conditional, a header ERROR or stray `:` before the body, and a parser end that swallows a namespace `}`. Pin the surplus-`{` shape from (10069) as a known limit.
     - Braces inside comments, string/char literals and raw strings do not count, digit separators do not open a char literal, an overrunning templated function is clamped, and clean Tier 1 functions keep their spans.
   - Document the remaining structured error-recovery spans (types, and functions where the clamp bails out) as a tier-2 limitation.
2. **General C++ class-body type-less macro declaration filter (`agents-plugin-tool/internal/wscodeindex/extract_cpp.go`, `extract_cpp_test.go`):**
   - In `cppDeclaration` (`extract_cpp.go:162-174`), skip emitting a `def` when ALL conditions hold:
     1. Language is `cpp`,
     2. Enclosing scope is a class/struct body whose class header parsed cleanly (no error/unmasked export macro garbling the owner name),
     3. The declaration node has no `type` field (`decl`),
     4. The declarator name is a plain unqualified identifier (not `~` destructor, `operator...`, or conversion operator),
     5. The identifier differs from the enclosing class leaf name (preserving constructors), and
     6. It does not match the nested `STDMETHOD(name)` return-type-macro shape.
   - Add synthetic C++ fixtures verifying: (a) class-body `DECLARE_MESSAGE_MAP()` and `DECLARE_DYNAMIC(MyClass)` are skipped, both with a semicolon (Tier 1 today) and without one before a member or the closing `}` (Tier 2 today), (b) constructors, destructors, operators, `STDMETHOD(Foo)()`, and constructors inside a class with a maskable export macro (`class MY_API Foo`) are preserved, with a non-maskable one (`class MY_EXPORTED Foo`, a Tier 2 class whose constructors are not extracted today) unchanged in its own fixture, because in one file both classes fall back to Tier 2, (c) `RET_MACRO(int) run();` is preserved, because it parses with a `type` field, (d) a semicolon-less macro before an access specifier emits no phantom, as today, and (e) file-scope `IMPLEMENT_DYNAMIC(...)` behavior remains documented.
3. **Single `c`/`cpp` `+r4` revision bump & T0 compatibility verification (`agents-plugin-tool/internal/wscodeindex/store.go`, `ai-docs/manuals/release-compatibility.md`):**
   - Bump `cpp` and `c` `parserRevisions` to `+r4` once (`store.go:58-59`), keeping `storeSchemaVersion = 1` unchanged, and update the `c+r3`/`cpp+r3` pins in `TestStoreParserVersionCppRevision` (`extract_cpp_test.go:419-425`).
   - Add a migration/mixed-revision store test (modeled on `TestStoreTruncatedColumnMigration`) seeding a `v0.57.0`-era `+r2` store row and verifying clean re-extraction to `+r4` with zero errors and no data corruption.
   - Record the T0 Compatibility Ledger row in `ai-docs/manuals/release-compatibility.md` (reserved Row `142`). State that a shorter function span can also surface same-name candidates the gap scanner used to drop inside it (`extract_cpp_gap.go:484`).

**Verification:**
- `go test ./internal/wscodeindex/... ./internal/mcp/...`
- Verify `extract_cpp_test.go` (updated split-span test + new `#ifndef/#else` brace-split, `span_open`, function clamp and its bail-outs, class-body macro filter, constructor-with-export-macro, `STDMETHOD`, `RET_MACRO`, and `+r2 -> +r4` store migration tests) all pass.
- Add an `internal/mcp` assertion that `span_open` renders in text and JSON output through `fsSymbolMetaTags` (`fs_symbol_format.go:373`).
- Confirm `ai-docs/manuals/release-compatibility.md` records the T0 row accurately against tagged `v0.57.0` (`+r2`).

### Result (adf84afa67) - 2026-12-28

- Landed one conditional-directive state machine with first-branch depth semantics and suspended pending spans, plus additive `span_open` metadata. Corrected all five approved pinned spans. Overlay runs against the prior scanner demonstrated failures for shared-close, nested-conditional and else-if fixtures before the fix; brace-neutral and separately closed branches remain correct.
- Landed the error-recovered function clamp using the trusted whole-span override and a four-source-length per-file scan budget. Clean functions perform no lexical scan; uncertain header/body/literal/conditional/brace cases retain the parser span. Type spans and the two approved narrow wrong-clamp cases remain documented limits. Template overruns and direct helper bail-outs are covered; the broken-function and macro fixtures fail against the old implementation.
- Landed the general clean-class type-less macro filter preserving constructors, destructors, operators, STDMETHOD and typed return macros. Existing recovery behavior in classes with garbled headers remains unchanged.
- Bumped `c` and `cpp` once from unreleased `+r3` to **`+r4`**, with **schema version 1** unchanged. Migration tests cover both languages from tagged v0.57.0-era `+r2`, cold/warm extraction, an intervening old writer, retained immutable old rows, integrity and FTS checks.
- Verification shared with Phase 1: complete index and MCP suites passed. `go test -race -count=1 ./internal/wscodeindex/...` passed (291 passes, one Git reftable capability skip); affected MCP race selector `^(TestFSSymbol.*|TestCodeSymbols.*|TestFSGrepSchema.*)$` passed (90 passes, zero skips), including a final rerun after preparing embedded assets. Linux `go vet ./...` and `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` passed. No Go/test warnings; remote transport emitted its existing SSH key-exchange advisory. Heavy jobs used the configured remote non-exclusive profile; no local builds/suites or live-daemon access.
- Verification receipts: full correctness `barneuphemismmolluskwhooping`, fit `buddypasscodenurserycause`, test `navigatordeodorizebaritonegong`, performance `stratushunchbackendangerstriving` at `86707d5ebe`; targeted documentation closure `outletworseningsilencereleven` at final candidate `adf84afa67`. All are independent same-daemon read-only large reviewers and clean, with zero Critical/Important. No production code changed after full review.
- Minor follow-up from test review: filtered class macros retain pre-existing definition-site suppression in usage classification (`usage_classify.go`, `cppDefinition`); deciding whether to emit possible-call rows is outside this ticket. Zone/raw-text searches remain available. No additional edge-case round was needed.
- Compatibility Ledger **Row 142 / Next 143** records the T0 direction analysis, shared `+r4` invalidation and remaining limitations. Both phases are delivered together. Package assets and manifest checks pass after the guide synchronization. No dogfood surprises remain.
