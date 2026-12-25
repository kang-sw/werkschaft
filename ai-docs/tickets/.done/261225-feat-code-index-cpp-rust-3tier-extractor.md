---
title: "코드 인덱스: C/C++ 3계층 추출기 및 .h·매크로·프로토타입 강화 (Slice 3)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: Slice 2 (ready/, landed on develop 57229b62)
  261225-feat-code-index-warm-refresh-and-win-v3-verify: Slice 4 (ready/, promotion commit 0e10ff2a52, landed on develop by e34b2d09); promoted ahead of this slice per (54)=a
  261225-feat-code-index-rust-3tier-extractor: Rust split out of this slice per (55)=a (todo/)
  261225-bug-wsruntime-loadlanguage-postdecode-repairs: urgent standalone P0 loader fix per (67)=a
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cfd2c4bae705dc8f
sage-review-completeness-reviewed: cfd2c4bae705dc8f
completed: 2026-12-25
---

# Code Index C/C++ 3-Tier Extractor, .h Override, and Macro/Prototype Hardening (Slice 3)

## Background

Slice 1 (`261225-feat-code-index-core-and-symbol-grep`, `.done/`) ships the `wscodeindex` store, the Core98 grammar loader, and a generic AST extractor (`extract_generic.go`) that covers basic C/C++ definitions. Office PC (`C0000146`) measurements on real legacy C++ repos show the generic path loses a large share of definitions, mostly through grammar mapping and declarator blind spots rather than missing 3-tier plumbing. This slice is narrowed to C/C++ only by `(55)=a`; Rust moved to `261225-feat-code-index-rust-3tier-extractor`.

Verified source anchors in this worktree (Slice 1 code under `agents-plugin-tool/internal/wscodeindex/`):

- `grammar.go:165-195` `grammarName`: exact base name, then up to four dot suffixes via `grammarExtensions`, then the lowercased linguist extension. `grammar_names_gen.go:245-255` maps `.h` -> `c` (also `.hh`, `.hpp` -> `cpp`); `grammar_names_gen.go:460-468` repeats `.h` -> `c` and `.h.in` -> `c` in the linguist table. The generated file is never edited.
- `grammar_test.go:115-147` `TestGrammarPackNameDetection` currently pins `"include/x.h": "c"`; it must change to `cpp`. `grammar_guard_test.go` covers pack install/corruption/fallback only; it has no `grammarName` or extension-table assertion, so the override does not touch it, and it must still pass unchanged.
- `extract.go:30-115`: parse budget constants (`extractParseMemoryBytes` 256 MiB, `extractParseTimeoutMicros` 60 s), `extract()`, and the single early-stop demotion. `extract.go:150-210`: `visit` language switch (`go`, JS family, `python`, default `visitGeneric`), `visitError`, `recoverBody`, `recoverIn`. `extract.go:230-335`: `gapKeywords` and `gapCandidates`. `extract.go:385-445`: `isNameNode` and `emit`.
- `extract_generic.go`: `genericKind`, `visitGeneric`, `genericName`, `nameLeaf`, `genericBody`. `extract_test.go:375-413` `TestExtractGenericCore98` holds the C and Rust generic cases.
- `store.go:20-45`: `storeSchemaVersion = 1`, `extractorVersion`, `parserVersionPrefix`, and `parserVersion(lang) = prefix + lang`. `store_test.go:155` `TestStoreParserVersionPerLanguage`. `gc.go:155-175` and `query.go:340-375` filter on `len(parserVersionPrefix)` / `substr(parser_version,1,?)`; `indexer.go:250-300` compares `parserVersion(e.lang)` per mapping and `blobExists` per `(oid, lang)`. A per-language suffix after the language name keeps the shared prefix intact, so GC and query filters are unaffected.
- `ai-docs/manuals/release-compatibility.md` Row 88 (T0; currently `release-compatibility.md:290` after the `8d2f46158a` released-baseline rule, already marked `[Unreleased as of v0.56.2]`; cite by row number, since later rows can shift its line).
- `extract.go:430-443` `emit` already sets `meta["decl"] = true` from `def.decl`, so prototype marking reuses existing metadata. `git.go:428` (`grammarName` in the index language gate) is the only non-test `grammarName` caller, so the `.h` override reaches indexing only through that gate. Per-language visitors other than `visitGeneric` live in `extract_lang.go`.

## Deferral Gate (satisfied)

`(48)=a` required Office PC C++ evidence before promotion; `(54)=a` required Slice 4 to land in `ready/` first. Both are satisfied: the Office C++ benchmark below, and Slice 4 in `ready/` (promotion commit `0e10ff2a52`, landed on `develop` by `e34b2d09`).

Office PC `C0000146` empirical C++ evidence (`p29`):

- `.h` A/B across 983 `.h` files: `c -> cpp` flipped 413 ERROR files to clean with 0 regressions, `+9,609` Tier 1 symbols (`+6,651` methods, `+2,069` types), and `.h` wrong-kind `16 -> 4`.
- 108-site, 5-bucket C++ recall audit:
  - Reference-return functions: `0/18` (0%). `reference_declarator` is a blind spot even in error-free ASTs.
  - Macro-decorated functions: `9/18` missed (Repo B `0/6`).
  - Ordinary functions: `7/18` missed (header prototypes skipped by the generic extractor).
  - `#ifndef`-guarded headers: wrong-kind `9 -> 0` with the guard exemption.
  - Template/namespace: `8` Tier 1, `10` Tier 2, `0` missed (body errors demote enclosing containers).

## Decisions

Owner-confirmed only.

- `(06)=a`: custom extractor with mandatory 3-tier fallback (Tier 1 confirmed AST -> Tier 2 candidates -> Tier 3 raw text). Rejected: LSP-as-default; neural embeddings.
- `(25)=ok`: central immutable `blob_oid` store, cold parse workers `min(4, NumCPU)`.
- `(31)=a`: Slice 3 is parallelizable with Slice 2 (originally C/C++ and Rust; Rust since split by `(55)=a`).
- `(32)=ok`: verified technical defaults (no build tags, central DB at `Layout.SharedDir`).
- `(48)=a`: deferred until Office PC evidence; satisfied (see Deferral Gate).
- `(54)=a`: Slice 4 promoted first; satisfied by `0e10ff2a52` (landed on `develop` by `e34b2d09`).
- `(55)=a`: narrow Slice 3 to C/C++ only. Rust is split into the separate `todo/` ticket `261225-feat-code-index-rust-3tier-extractor`. This ticket keeps its stem to preserve four sibling references and `git log --grep` continuity.
- `(62)=a`: unconditional `.h`/`.H` -> `cpp` override in hand-written `grammar.go` (`grammarName`), checked on the lowercased extension before the suffix lookup; never edit generated `grammar_names_gen.go`. Rejected: `(b)` a C++-error -> C double-parse fallback (add only if a real pure-C regression is reported).
- `(63)=a`: macro-masked length-preserving retry, only when the normal C/C++ parse has ERRORs. Copy the bytes and space-mask `__declspec(...)` (balanced parens), calling conventions, and `*_API`/`*_EXPORT`/`*_DLL` at token boundaries; keep the original `x.src` for names and signatures so offsets and lines stay identical; accept the retry only if it has strictly fewer ERROR nodes. Recovered clean symbols are Tier 1 (`confirmed`) with `macro_masked` metadata. Rejected: `(b)` conservative Tier 2 (`candidate`) downgrade.
- `(64)=a`: extract C/C++ header function and method prototypes only (`declaration` and `field_declaration`), marked with the existing `decl: true` metadata and reusing the `fn`/`method` kinds. This keeps Slice 2's 1450 B `fs.grep` schema-cap margin (~90 B remaining) and the Group A 8-kind search ergonomics intact, and excludes class data members and general variables to avoid index bloat. Rejected: `(b)` also extracting file/namespace `static`/`const`/`constexpr` variables; `(c)` skipping prototypes (definitions only); `(d)` a dedicated prototype `kind` value.
- `(65)=a` / `(66)=a`: compatibility posture. `wscodeindex`, `code-index.sqlite`, and `fs.grep(kind)` are unreleased as of official `v0.56.2` (`0.57.0-dev`), and a per-language `parser_version` revision suffix `rev[lang]` (`store.go`) is also T0-transparent: `storeSchemaVersion = 1` is unchanged, and only C and C++ blobs re-extract without forcing Go/TS/Python/Rust re-extraction. Note it in `release-compatibility.md` Row 88.

Technical defaults (auto-confirmed from Sage review `autonomous` findings, not owner decisions):

- `(70)`: `STDMETHOD(name)` / `STDMETHOD_(type, name)` take the name from the last macro argument. On a clean tree (nested `function_declarator` whose inner callee is the macro identifier) `cppDeclName` recovers it as Tier 1; inside an ERROR gap the C-style `gapCandidates` heuristic recovers it as Tier 2. These macros are not added to the `(63)=a` mask list, because masking would erase the name. Rejected: masking `STDMETHOD` tokens, since the name sits inside the macro arguments.
- `(71)`: the masked-retry parse budget and the C/C++ backstop timeout are named constants strictly below `extractParseMemoryBytes` and `extractParseTimeoutMicros`. The implementer picks the values and records them in `### Result`. Tests assert per-language budget selection, not wall-clock time. Rejected: pinning numbers in the ticket before measurement.
- `(72)`: `rev[lang]` is `"+r2"` for `c` and `cpp` and `""` for every other language, so non-C/C++ `parser_version` strings stay byte-identical. The implicit generation 1 is the empty suffix. `TestStoreParserVersionPerLanguage` pins the exact `c`, `cpp`, and `go` strings. Rejected: a separator-free numeric suffix, which is ambiguous against language names.
- `(73)`: the split Rust ticket also adds a `visit` case. Whichever ticket lands second rebases its case onto the other's, and the two visitors stay separate. Rejected: a shared C-family/Rust visitor.
- `(74)`: Phase 1 verification also asserts the epic's Slice 3 Done criterion at fixture level (`>=90%` top-5 recall through a `fs.grep` `kind` query with Tier 1+2, `100%` with Tier 3 fallback). Rejected: rewording the epic criterion to match the per-bucket checks.
- `(75)`: the new meta keys `macro_masked`, `guarded`, and `template` render through the generic `fsSymbolMetaTags` path (`internal/mcp/fs_symbol_format.go:255-290`), with no formatter change. One text and one JSON golden assertion per key pin this on the unreleased Row 88 surface. Rejected: dedicated formatter cases.

**Compatibility Tier: T0 transparent.** No schema change, no MCP tool/argument/kind change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/; Row 88)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Zero edits to generated `grammar_names_gen.go`; zero new MCP tools, arguments, or `kind` values.
- `CGO_ENABLED=0` cross-builds pass for `darwin/arm64`, `linux/amd64`, and `windows/amd64`; zero aggregate `grammars` import; zero build tags; cold parse workers `min(4, NumCPU)`.
- Unified test wait criteria (`wstestutil.Wait*`, no new raw sleeps/timeouts); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass; `TestSelfSpawnGuard` and `TestThreeProcessLiveGuard` pass.

## Prior Decisions

- 0df583147e (2026-12-25, commit): "parserVersion = gotreesitter@<ver>+extractor-v1+<lang>, so identical bytes at .ts/.js paths get separate blob rows. worktree_files gained parser_version (the join key alongside blob_oid)" — bearing: supports
- 57b8712059 (2026-12-25, commit): "Governing constraints (ticket (43) plus the lead's assignment): no SQL OFFSET. LIMIT is the hard cap." — bearing: constrains
- 3cc829df42 (2026-12-25, commit): "Selection stays data driven: upstream core100LanguageNames minus excludedGrammars, no backfill; pack name derives from the selected count (core98) and is emitted into grammar_names_gen.go" — bearing: constrains
- fd86c7ac80 (2026-12-25, commit): "Lead assignment: Phase 1(a) loader edge cases. Offline only (GOPROXY=off), keep public API (Options, ValidateMirrorURL) and pinned assets byte-identical" — bearing: constrains
- 779827b483 (2026-12-25, commit): "Governing: Owner WB (7526)=a and lead (7782)=a: Phase 1(a) runtime remediation for ticket 261225-feat-code-index-core-and-symbol-grep; zero -tags on user builds" — bearing: constrains
- 19f95d2260 (2026-12-25, commit): "docs(workflow): anchor T0-T3 compatibility baseline to official release tags" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wscodeindex/grammar.go, extract.go, new extract_cpp.go, store.go, grammar_test.go, extract_test.go, store_test.go, ai-docs/manuals/release-compatibility.md Row 88 |
| scope.surface | internal | grammarName, visit, parserVersion are unexported in internal/wscodeindex; Constraints forbid MCP tool, argument, or kind changes |
| scope.new_public_symbol | no | planned visitCpp and cppDeclName are unexported; no exported identifier named in Phase 1 |
| scope.new_type_contract | no | new meta keys macro_masked, guarded, template ride the existing Symbol.Meta map[string]any (extract.go:430-443); storeSchemaVersion stays 1 (store.go:24) |
| scope.test_surface | existing | grammar_test.go:115 TestGrammarPackNameDetection, extract_test.go:375 TestExtractGenericCore98, store_test.go:155 TestStoreParserVersionPerLanguage; fixtures extend these files |
| complexity.reuse_points | confirmed | emit decl meta extract.go:430-443; gapCandidates extract.go:261; nameLeaf and genericBody extract_generic.go:180,193; parserVersion callers indexer.go:254,295,506,669,719 |
| complexity.side_effect_risk | moderate | rev suffix re-extracts every existing C and C++ blob on upgrade; .h override switches all .h files including pure C to cpp via git.go:428 gate |
| risk.correctness | moderate | declarator peeling, masked retry, guard exemption, and lenient container checks each decide Tier 1 vs Tier 2 on ERROR-bearing trees |
| risk.fit | moderate | new visit case must coexist with visitGeneric default for other Core98 languages and the split Rust ticket that also edits the visit switch |
| risk.test | moderate | recall targets are fixture-based locally; Office PC C++ re-audit is post-land and not reproducible on this host |
| risk.security_or_contract | moderate | second masked parse per ERROR file adds parse cost under per-language memory budgets; fs.grep meta tags gain new keys on an unreleased Row 88 surface |

## Phases

### Phase 1: C/C++ .h override, dedicated extract_cpp.go, macro/error hardening, and per-language parser_version

Goals:

1. `.h`/`.H` -> `cpp` override in hand-written `grammar.go` `grammarName` (lowercased extension, before the suffix lookup). Update `grammar_test.go` `TestGrammarPackNameDetection` (`include/x.h` -> `cpp`, add `.H`); confirm `grammar_guard_test.go` still passes untouched.
2. Dedicated `extract_cpp.go` wired as `case "c", "cpp": x.visitCpp` in `extract.go` `visit`:
   - `cppDeclName` (depth <= 16) peels `pointer_declarator`, `array_declarator`, `parenthesized_declarator`, `attributed_declarator`, `init_declarator`, and `reference_declarator` (last named non-type child; fixes the 0/18 reference-return blind spot). Terminals: `identifier`, `field_identifier`, `qualified_identifier`, `destructor_name`, `operator_name`, `operator_cast`, and `template_function` (its `name` field, without template arguments).
   - Function classification requires the outermost non-wrapper `function_declarator` with a plain inner name, excluding function-pointer variables such as `void (*fp)(int)`.
   - `declaration` and `field_declaration` function/method prototypes get `decl: true` and exclude data members.
   - `namespace_definition` yields nested `a::b` full names.
   - `template_declaration`: `anchor: templateDecl`, `template<...>` signature prefix, `meta.template`.
   - `type_definition` visits the inner `type` specifier and each declarator (`typedef struct _X {} X, *PX;`).
   - Root `#ifndef`/`#if`/`ERROR` header-guard exemption when the guard wraps more than 90% of the file (`scope.guarded`, `meta.guarded`); that single root ERROR does not set `s.err`. `ParseStoppedEarly` still demotes everything.
3. Macro and error hardening:
   - Length-preserving space-masked retry per `(63)=a` with a smaller parse budget; accept only with strictly fewer ERRORs; original `x.src` for names and signatures; Tier 1 with `meta.macro_masked`.
   - `gapCandidates` C-style function heuristic inside ERROR gaps: identifier chain with optional `::`, `~`, or `operator`, then `(`, at brace depth 0, followed by `{` or `;`.
   - Header-only lenient container check (`def.lenient`): judge Tier 1 only on children before `body.StartByte()` plus a non-missing closing delimiter, so body errors stop demoting enclosing containers.
   - Deterministic per-language `SetMemoryBudgetBytes` and a shorter backstop timeout for C/C++.
4. Per-language `parser_version` revision suffix (`parserVersion(lang) = prefix + lang + rev[lang]`) in `store.go`, with `rev` bumped only for `c` and `cpp` (format per `(72)`); update `store_test.go` and add the Row 88 note in `release-compatibility.md`.
5. Verification (quantitative):
   - Fixtures cover all five Office buckets: reference-return (`T&`, `const T&`), macro-decorated (`__declspec`, `*_API`, `STDMETHOD`), header prototypes vs data fields vs function-pointer variables, `#ifndef`-guarded headers, and templates/namespaces/destructors/operators/`typedef struct`.
   - Reference-return recall `18/18`, macro-decorated and ordinary-function misses `0` on the fixtures, guarded-header wrong-kind `0`, and `.h`/`.H` dispatch to `cpp`.
   - Body-error container leniency and ERROR-gap C function recovery tests.
   - Guard false-positive fixture: a non-guard `#if` / `#if 0` wrapper over more than 90% of a file whose body holds a real syntax error. Only the root-level wrapper ERROR is exempted; symbols demoted by nested ERRORs stay Tier 2.
   - `STDMETHOD` / `STDMETHOD_` fixtures for both the clean-tree path (Tier 1) and the ERROR-gap path (Tier 2), per `(70)`.
   - Epic Done criterion per `(74)`: across the five-bucket fixtures, `>=90%` top-5 recall via `fs.grep` `kind` with Tier 1+2 and `100%` with Tier 3 fallback.
   - Text and JSON golden assertions for `macro_masked`, `guarded`, and `template` meta tags per `(75)`.
   - `parser_version` isolation: non-C/C++ rows stay mapped and unextracted-again; C/C++ rows re-extract.
   - `go test -race` for `internal/wscodeindex`, `go vet`, the three cross-builds, and the static/wait/process guards.
   - Post-land: re-run the Office PC C++ recall audit and record the numbers in this ticket.

### Result (e23d5f8623) - 2026-12-25

Landed on `impl/develop/quack-nylon-gown` (`0270ebc65c` feature, `e23d5f8623` review repairs, `b2abdb54df` develop `3d5c6b4525` merge).

- `grammar.go`: `.h`/`.H` -> `cpp` after `grammarFilenames`, before the generated suffix tables; `grammar_names_gen.go` untouched.
- `extract_cpp.go` + `extract_cpp_gap.go` (new): `visitCpp` for `c`/`cpp` (prototypes `decl:true`; data members and function-pointer variables skipped; `a::b` namespaces; `template` tag; `typedef struct _X {…} X, *PX`; `STDMETHOD(name)`/`STDMETHOD_(type,name)` read the last macro argument; misparsed `class API Name {}` becomes a Tier 2 type with members). Length-preserving masked retry (`__declspec(...)`, calling conventions, uppercase `*_API`/`*_EXPORT`/`*_DLL`; `#` lines, comments and literals untouched) accepted only with strictly fewer ERROR nodes, tagged `macro_masked`, with the masked export macro kept in the signature. Root-level header-guard ERROR exemption (`#ifndef`/`#ifdef`/`#if` leaf, >90% of comment-trimmed content) tags `guarded`; nested and own-header errors still demote. Lenient containers judge tier by header only. C/C++ ERROR-gap token scanner (type-keyword heads, C-style function heads at gap depth 0, STDMETHOD names; type-less `;` calls are never emitted).
- `extract.go`: per-language budget (`extractParseBudget`), tree release in its own defer ahead of `recover`, `def.lenient`/`def.tags`, `scope.guarded`, C/C++ dispatch in `visit`/`visitError`.
- `store.go`: `parserVersion = prefix + lang + parserRevisions[lang]`, `c`/`cpp` = `+r2`, every other language unchanged; `storeSchemaVersion` stays 1. Row 88 in `release-compatibility.md` amended in place.
- Budget values ((71)): C/C++ first parse 256 MiB (shared) / `cppParseTimeoutMicros` 30 s; masked retry `cppMaskedParseMemoryBytes` 128 MiB / `cppMaskedParseTimeoutMicros` 15 s (worst case 45 s < shared 60 s). Other constants: `cppGuardPermille` 900, `cppMaxMaskParenBytes` 256, `cppGapMaxSteps` 24.

Verification:
- `go vet ./internal/wscodeindex/...` and `go test -count=1 ./internal/wscodeindex/...`: pass on `e23d5f8623` and again on the integrated head `b2abdb54df`.
- `go test ./internal/mcp -run '^TestFSSymbolFormat'`: pass, including the new `TestFSSymbolFormatCppMetaTags` (text and JSON for `macro_masked`/`guarded`/`template`).
- `CGO_ENABLED=0 go build ./internal/wscodeindex/... ./cmd/...` for darwin/arm64, linux/amd64 and windows/amd64: pass (on `0270ebc65c`).
- Guards: `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` (`internal/wstestutil`), `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard` (`cmd/ws-mcp`): pass.
- Fixtures: five Office buckets with exact symbol lists (reference-return 18/18 Tier 1; macro-decorated misses 0; guarded wrong-kind 0); `TestExtractCppHeuristics` pins each heuristic with positive and negative cases; `(74)` recall 41/43 (95%) top-5 Tier 1+2 and 43/43 with Tier 3; `TestStoreParserVersionCppRevision` pins the exact strings plus mapping refusal and sweep.
- `-race` not run: the change adds no concurrency or shared state (Owner `(7569)=a` worker policy).

Decisions:
- The store revision test lives in `extract_cpp_test.go`, not `store_test.go`, to avoid conflicts with the concurrent Slice 4 edits there.
- `PURE` is not masked (outside the `(63)` list), so `STDMETHOD(x)(...) PURE;` is Tier 2 (still found by `kind`). Suggested follow-up: add `PURE` to the mask list.
- A K&R definition in a `.h` file is lost under `cpp` (it is still a Tier 3 text hit); this is pinned as an accepted `(62)=a` cost.
- Review: full, four `:large` lenses on `3e16a0f86e..0270ebc65c` (correctness, fit and performance clean; test had 1 Important, now repaired), then a Round 2 test lens on `0270ebc65c..e23d5f8623`: clean.
- Post-land Office PC C++ recall audit: pending; it runs after landing.
