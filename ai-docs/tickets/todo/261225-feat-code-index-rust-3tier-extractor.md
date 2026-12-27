---
title: "코드 인덱스: Rust 3계층 추출기 및 매크로 생성 심볼 확장"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/); owns the generic extractor (visitGeneric) this ticket specializes for Rust
  261225-feat-code-index-cpp-rust-3tier-extractor: landed Slice 3 (.done/, now C/C++-only); owns the per-language parser_version revision mechanism and the separate-visitor rule (73) this ticket reuses
  261225-bug-wsruntime-loadlanguage-postdecode-repairs: landed P0 loader fix (.done/) this ticket was gated on
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: landed Slice 2 (.done/); owns the usage classifier whose definition-site invariant this ticket extends to the new Rust definitions
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 37be54817a2ca798
sage-review-completeness-reviewed: 37be54817a2ca798
promoted: 2026-12-26
---

# Code Index Rust 3-Tier Extractor and Macro-Generated Symbol Expansion

## Background

**Paused 2026-12-26:** parked from `ready/` back to `todo/` per Owner `(7706)=a` (with `(7708)=a` naming the new tool). It stays parked until `261226-feat-code-symbols-tool-split-and-fixes` lands and a re-benchmark confirms positive ROI for further extractor expansion.

Split out of Slice 3 by `(55)=a`. Slice 1's generic extractor (`extract_generic.go` `visitGeneric`) handles Rust definitions through the shared generic path (`extract.go` `visit` default case). The Office PC (`C0000146`) Rust benchmark (`p31`) failures were attributed by the P0 root cause (`p34`) to the grammar loader (`261225-bug-wsruntime-loadlanguage-postdecode-repairs`, `(67)=a`, now `.done/`).

### Post-P0 Office Re-measurement (2026-12-26, `(7684)=a`)

Office Windows V3/DLP host, `origin/develop@de671c3eef`, `parser_version=gotreesitter@v0.59.0+extractor-v2+rust`, two anonymized real Rust repos (3,346 `.rs` files total; "Rust Repo 1" 3,322 files, "Rust Repo 2" 24 files).

- P0 fix verified: `has_error` 92.69% (3079/3322) -> 0.00% (0/3322) in Repo 1 and 87.50% (21/24) -> 0.00% (0/24) in Repo 2 (0 ERROR, 0 MISSING). Parse latency 75.5x faster in Repo 1 (104.85 s -> 1.39 s, p95 1.25 ms) and 78.6x in Repo 2 (1.37 s -> 17.44 ms); cold refresh 12.1x faster (83.12 s -> 6.88 s); 1-file edit delta 13.4x smaller (+89.1 ms -> +6.63 ms p50); 0 Tier 2 downgrades; 6/6 LF/CRLF comment regression cases pass.
- Confirmed Rust extractor gaps (the scope of this ticket, `(7698)=a`):
  1. **R4b macro-wrapped items (primary gap):** 0/6 sampled recall. Corpus-wide in Repo 1: 41 files, 48 invocations, ~62 items (`thread_local!` 37 calls / 50 items; custom macros 11 calls / 12 items). Synthetic `cfg_if!`, `bitflags!`, `lazy_static!` 0/3.
  2. **`genericIsTest` false-positive `kind=test`:** 112/6,378 functions (1.76%) in Repo 1 (`#[cfg(test)]` 101, `#[cfg(feature="...test...")]` 4, other 4, `#[cfg(not(test))]` 3 — production functions misclassified) and 1/81 (1.23%) in Repo 2.
  3. **`associated_type` inside `trait_item` missed:** 0/2 in Repo 1, plus synthetic `trait MyTrait { type Assoc; }`.
  4. **`impl_item` owner QName malformation for non-identifier target types:** `&Foo::m`, `[T]::m`, `(A, B)::m`, `dyn Trait::m` (1/5,026 `array_type` in Repo 1, plus synthetic).
- Additional owner-confirmed classification changes: bodyless external `mod foo;` is no longer a `kind=type` symbol (`(7697)=a`, 3,251 / 49% of `type` rows in Repo 1 were this noise), and `static_item` becomes `kind=var` (`(7698)=a`).
- Confirmed non-gaps (already working or out of scope by design):
  - Trait required method signatures (`function_signature_item`) are already 100% extracted (31/31 Repo 1, 23/23 Repo 2) as qualified methods.
  - `SearchUsage` on Rust has 0 self-definition leaks (synthetic 7 symbols; Repo 1 20 symbols / 686 rows; Repo 2 16 symbols / 95 rows).
  - Items nested inside `function_item` bodies (nested `fn`, local `impl`, local `macro_rules!`, macro invocations in bodies) stay skipped by design, matching Go/TS/Python/C++.

### Current-tree behavior (local probe, develop `f0e479765f`)

A throwaway `extractFixture(t, "rust", ...)` probe on the pinned Core98 v0.59.0 grammar (file deleted after the run) produced, with `hasError=false`:

- `mod ext;` -> `type t1 1-1 ext | mod ext` (bodyless `mod_item`: `mod`, `identifier`, `;`, no `declaration_list`).
- `static S: u32 = 1;` -> `const t1 ... S` (`static_item`; `genericConstWords` holds `static`).
- `trait MyTrait { type Assoc; fn req(&self); }` -> only `type MyTrait` and `method MyTrait::req | map[decl:true]`; the `associated_type` child (`type`, `type_identifier`, `;`) matches no `genericSuffixes` entry and emits nothing.
- `impl` owners: `&Bar::m1` (`reference_type`), `[T]::m2` (`array_type`), `(A, B)::m3` (`tuple_type`), `dyn Trait::m4` (`dynamic_type`), `*const P::m5` (`pointer_type`), `&'a mut Q<'a>::m6` (`reference_type` > `generic_type`), `crate::x::Path::m7` (`generic_type` > `scoped_type_identifier`, already clean).
- Tests: `#[cfg(test)] fn prod_cfg_test` and `#[cfg(not(test))] fn prod_not_test` -> `test`; `#[tokio::test] async fn tok` -> `test`; `#[rstest] fn rs` -> `fn` (missed; `rstest` is not in `genericTestAttrs`).
- Macro invocations produce no symbols. Tree shapes: brace-delimited item-level invocations are a direct `macro_invocation` child of `source_file` (`identifier` macro name, `!`, root `token_tree`); the paren form `my_macro!(fn gen() {});` is `expression_statement` > `macro_invocation`. Inside a `token_tree`, Rust keywords are anonymous tokens (`static`, `struct`, `fn`, `const`, `if`, `pub`), names are `identifier`, nested groups are child `token_tree` nodes, and contextual words (`ref` in `static ref LZ`, `else` in `cfg_if!`) are `identifier`. `bitflags! { pub struct Flags: u32 { const A = 1; } }` holds the member block as a nested brace `token_tree`; `cfg_if! { if #[cfg(unix)] { fn cu() {} } else { fn cw() {} } }` holds each branch as a nested brace `token_tree` whose `fn` bodies are further nested `token_tree`s. A `thread_local!` inside `fn outer() { ... }` is a `block` child and is not reached (function bodies are not walked).

## Decisions

Owner-confirmed, or auto-confirmed `announced`/`technical` grounding items.

- `(55)=a`: Slice 3 is narrowed to C/C++; Rust is split into this separate `todo/` ticket.
- `(67)=a`: the loader fix `261225-bug-wsruntime-loadlanguage-postdecode-repairs` is an urgent standalone P0 bugfix, landed before any Rust extractor work.
- `(7684)=a` (Owner, 2026-12-26): the Office PC post-P0 Rust re-measurement completed cleanly on `origin/develop@de671c3eef`; it clears the Deferral Gate and sets the final scope (Background).
- `(7697)=a` (Owner, 2026-12-26): bodyless external `mod foo;` declarations (`mod_item` without a body) are excluded from `kind=type` symbols. Inline `mod foo { ... }` keeps its `type` symbol and its member scoping.
- `(7698)=a` (Owner, 2026-12-26): Rust `static_item` (including `static mut`) is `kind=var`; `const_item` stays `kind=const`. Promote to `ready/` with the four confirmed post-P0 gaps (Background). The test-attribute fix matches actual test attribute paths — `#[test]`, any path ending in `::test` (`#[tokio::test]`), `#[rstest]`, `#[test_case]`, `#[bench]` — and never `#[cfg(...)]`.
- `(7569)=a` (Owner policy): run targeted `go test -race -run '^<touched-tests>'` only when touching concurrent or shared mutable state; pure parser/extractor/classifier unit tests skip `-race`.
- `(8940)` [announced, auto-confirmed]: Rust gets a dedicated `visitRust` in a new `extract_rust.go`, wired by a `case "rust"` in `extract.go` `visit`; Rust-specific node types are handled there and every other node delegates to `visitGeneric`. Citation: Slice 3 `(73)` ("the split Rust ticket also adds a visit case ... the two visitors stay separate. Rejected: a shared C-family/Rust visitor").
- `(8941)` [announced, auto-confirmed]: cache invalidation is the per-language revision only — `parserRevisions["rust"] = "+r2"` in `store.go`, so only Rust blobs re-extract. `extractorVersion` (`extractor-v2`) and `storeSchemaVersion` (1) stay unchanged, and `release-compatibility.md` Row 88's per-language suffix note is amended in place to name Rust. Citation: `store.go` `parserRevisions` comment ("Bump a language here instead of extractorVersion when no other language changed"), Slice 3 `(72)` and `(65)=a`.
- `(8942)` [technical, auto-confirmed]: R4b uses a structured keyword scan over the macro invocation's `token_tree` leaves, not a re-parse of the token-tree text as Rust source. Reason: the measured macros are not valid item syntax (`static ref LZ` in `lazy_static!`, `struct Flags: u32 { ... }` in `bitflags!`, `if #[cfg(..)] { } else { }` in `cfg_if!`), so a re-parse would produce ERROR trees for most of them, and it would also cost an extra parse plus byte/line remapping per invocation. Rejected: re-parsing inner token trees as Rust source.
- `(8943)` [announced, auto-confirmed]: macro-wrapped items are emitted as Tier 2 (`candidate`) symbols with no new `meta` key, so Row 88's `meta` key list (`macro_masked`/`guarded`/`template`) is unchanged. Citation: epic Scope ("Tier 2 macro/preproc/`ERROR`/proc-macro candidates") and Constraints (no new `kind` values). `(63)=a` Tier 1 applies only to a clean masked re-parse of C/C++, which this scan is not.
- `(8944)` [technical, auto-confirmed]: macro token-tree scan grammar.
  - **Where:** every `macro_invocation` that `visit` reaches at item level (direct children of `source_file`, inline `mod` and `trait`/`impl` `declaration_list`s, and `expression_statement`-wrapped invocations at those positions). Function bodies stay unwalked. `macro_rules!` definitions (`macro_definition`) are unaffected.
  - **Item heads:** an anonymous keyword token immediately followed by an `identifier` name. `fn` -> `fn` (`method` qualified by the owner inside an `impl`/`trait` scope or a member block); `struct`/`enum`/`union`/`trait`/`type` -> `type`; `const` -> `const`; `static` -> `var`, skipping one optional `ref` and/or `mut` word before the name; `mod` -> `type` only when a brace `token_tree` follows the name. `macro_rules ! name` -> `macro`. A keyword not directly followed by a name (`const fn`, `const _`, `fn` followed by a reserved anonymous token such as `gen`) emits nothing for that keyword.
  - **Nesting:** the root `token_tree` is scanned whatever its delimiter. A brace `token_tree` that ends a `fn` head is its body and is skipped. A brace `token_tree` that ends a `struct`/`enum`/`union`/`trait`/`mod` head (after any `: ...`, generics or `where` tokens) is a member block scanned with that type's QName as owner (`bitflags!` `Flags::A`). A brace `token_tree` that ends an `impl` head is a member block whose owner is the first identifier after `for` if present, else the first identifier after `impl` (skipping a leading `<...>` generic group). Any other brace `token_tree` (`cfg_if!` branches, grouping) is scanned in the enclosing scope. Paren and bracket `token_tree`s other than the root (attributes such as `#[cfg(unix)]`, argument lists) are never scanned.
  - **Shape:** sig starts at the keyword and stops at the first newline or `{` (`lineStopByte`); span runs from the keyword line to the line of the item's terminating `;` or its trailing brace `token_tree`. Leaves count against the existing `maxExtractNodes` budget (`x.visited`), as `gapCandidates` does.
  - **False positives:** the scan is fail-open by design. A custom DSL macro whose `fn`/`struct`/... tokens are not real definitions yields extra `candidate` rows; Tier 2 labeling is the accepted mitigation, and no allow/deny list of macro names is added. A code comment at the scan states this.
  - Rejected: same-line/three-token `gapCandidates` reuse, because its line-bound keyword window and ERROR-only trigger do not fit multi-line token trees.
- `(8945)` [technical, auto-confirmed]: the `(7698)=a` test-attribute fix applies to Rust only; `genericIsTest`/`hasTestAttr` keep their word scan for every other `visitGeneric` language. A Rust function is `test` when a preceding `attribute_item` (or inner attribute in the same position `genericIsTest` checks today) has an `attribute` whose path is `test`, `bench`, `rstest`, or `test_case`, or a `scoped_identifier` path whose last segment is `test`, `rstest`, or `test_case` (`tokio::test`, `rstest::rstest`). `cfg`/`cfg_attr` attributes never qualify. Reason: other languages were not re-measured and must not re-extract (only `rust` gets a revision bump). Rejected: changing the shared word scan for all languages.
- `(8946)` [technical, auto-confirmed]: `impl_item` owner normalization (Rust). Unwrap `reference_type` (`&`, `&mut`, lifetimes), `pointer_type` (`*const`/`*mut`), `dynamic_type` (`dyn`, first bound), `generic_type` (drop type arguments) and parenthesized wrappers repeatedly to the nominal type; a function-trait bound in `Fn(..) -> R` sugar unwraps to its trait name (`dyn Fn(i32) -> i32` -> `Fn`). The owner is that type's existing spelling (a plain identifier, or the scoped path as emitted today, e.g. `crate::x::Path`). Targets with no nominal type (`array_type`/slices, `tuple_type`, bare function pointers, unit) keep the type text with all whitespace removed (`[T]::m2`, `(A,B)::m3`, `fn(i32)->i32::m9`, `()::m10`), matching Rust's `<[T]>::m` notation; any `::` inside that spelling (e.g. `[a::B;4]`) is kept, and `leafName` still yields the method because it splits on the last `::`. Reason: QNames must not hold spaces, sigils or lifetimes so owner-prefix search works, while distinct non-nominal impls must not collapse into one unqualified namespace. Rejected: dropping qualification for non-nominal targets (collides with free functions and across impls); using the element type as owner (`[T]` -> `T` names a generic parameter).
- `(8947)` [technical, auto-confirmed]: `associated_type` inside a `trait_item` body emits `kind=type` qualified by the trait (`MyTrait::Assoc`), sig `type Assoc` (bounds kept up to the line stop, trailing `;` excluded as for other generic sigs), no `decl` meta. Impl-side `type X = ...;` (`type_item`) is unchanged.
- `(8948)` [announced, auto-confirmed]: the usage classifier mirrors the new Rust definitions so definition-name sites never appear as Group B rows: the `associated_type` name and every token-tree name `(8944)` emits are definition sites in `usageClassifier.definition` (Rust family), sharing one scan helper with `extract_rust.go` rather than a copy. Because `definition` runs per identifier, the helper returns the set of name start-byte offsets for one item-level `macro_invocation`; the classifier computes it at most once per invocation (cached for the file being classified), checks an identifier inside a `token_tree` by looking up its offset in its item-level ancestor invocation's set, and the scan stays bounded by the same `maxExtractNodes` leaf budget. Citation: Slice 2 ("definition-name sites never appear as Group B rows"; Python precedent `25ff758746`). Usage results are computed on demand and are not cached by `parser_version`, so no extra invalidation is needed.
- `(8949)` [technical, auto-confirmed]: the name in a bodyless `mod foo;` keeps its current usage classification (a definition-name site, so no Group B row) even though `(7697)=a` removes it from Group A. Reason: it is a declaration site, not a reference, and keeping it out of usage rows preserves the 0-leak baseline. Rejected: turning it into a `ref` row.

**Compatibility Tier: T0 transparent** (internal extractor and regenerable index only; `wscodeindex` and `fs.grep(kind)` are unreleased as of official `v0.56.2`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/; Row 88)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `CGO_ENABLED=0`; no new MCP tools, arguments, `kind` values, or `meta` keys; no generated-file edits (`grammar_names_gen.go`, `grammar_scanners_gen.go`).
- Only the `rust` parser revision changes; Go/TS/TSX/JS/Python/C/C++ and other generic-language extraction output stays byte-identical (existing `TestExtractGenericCore98` non-Rust cases and `TestExtractCpp*` unchanged).
- Out of scope: items nested inside function bodies (including macro invocations there), proc-macro expansion, and `macro_rules!` body expansion (the scan reads invocation token trees only).

## Prior Decisions

- 261225-epic-optimistic-layered-treesitter-symbol-grep (2026-12-25, Cross-Child Decisions): "`(55)=a`: Slice 3 is narrowed to C/C++ only (stem `261225-feat-code-index-cpp-rust-3tier-extractor` kept); Rust is split into the separate `todo/` ticket" — bearing: supports
- 261225-epic-optimistic-layered-treesitter-symbol-grep (2026-12-25, Cross-Child Decisions): "`(63)=a`: length-preserving macro-masked retry (accepted only with strictly fewer ERRORs) emits recovered symbols as Tier 1 with `macro_masked` metadata. Rejected: Tier 2 downgrade." — bearing: constrains
- 261225-feat-code-index-cpp-rust-3tier-extractor (2026-12-25, Decisions): "`(73)`: the split Rust ticket also adds a `visit` case. Whichever ticket lands second rebases its case onto the other's, and the two visitors stay separate." — bearing: constrains
- 0270ebc65c (2026-12-25, commit): "parserVersion(lang) = prefix + lang + parserRevisions[lang]; only c/cpp carry \"+r2\" ((72)); other languages keep their exact old string, so only C/C++ blobs re-extract." — bearing: supports
- 1df9624665 (2026-12-25, commit): "Bounds: 2 MiB source cap (errExtractTooLarge, so the caller falls back to raw text), fixed 256 MiB parser memory budget instead of the library default" — bearing: constrains
- 261225-feat-fs-grep-hybrid-usage-and-lexical-kinds (2026-12-25, Decisions): "definition-name sites never appear as Group B rows." — bearing: constrains
- 261225-feat-fs-grep-hybrid-usage-and-lexical-kinds (2026-12-25, Result): "`25ff758746` review repair: Python `definition()` mirrors Group A extractor reachability." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wscodeindex/extract.go visit switch; new extract_rust.go and extract_rust_test.go; store.go parserRevisions; usage_classify.go definition; usage_test.go; extract_cpp_test.go TestStoreParserVersionCppRevision; ai-docs/manuals/release-compatibility.md Row 88 |
| scope.surface | internal | package-private extractor and classifier only; fs.grep kind values and MCP schema unchanged; Rust rows change kind for static_item and lose bodyless mod rows under T0 |
| scope.new_public_symbol | no | new identifiers are unexported (visitRust and helpers in package wscodeindex) |
| scope.new_type_contract | no | Symbol struct, kind constants extract.go:16-22 and tier constants extract.go:27-28 reused unchanged |
| scope.test_surface | new-files | new extract_rust_test.go; existing extract_test.go TestExtractGenericCore98 and TestExtractPostDecodeRepairsCore98 Rust cases, extract_cpp_test.go:419 TestStoreParserVersionCppRevision, usage_test.go |
| complexity.reuse_points | confirmed | visitGeneric/genericName/genericBody extract_generic.go:105-208; genericImplOwner extract_generic.go:210-222; emit extract.go:463, x.sig extract.go:579, lineStopByte extract.go:426, qualify/leafName extract.go:529-545, maxExtractNodes budget in gapCandidates extract.go:312-335; parserRevisions store.go:45-48; usageClassifier.definition usage_classify.go:619-660 |
| complexity.side_effect_risk | moderate | rust +r2 forces one-time re-extraction of every Rust blob; usage_classify.go definition change alters Rust Group B rows; must not change other languages' output |
| risk.correctness | moderate | token-tree keyword scan is heuristic (false positives in custom DSL macros, nesting rules for fn bodies vs member blocks); impl owner unwrapping and Rust test-attribute paths decide QName and kind |
| risk.fit | moderate | new visit case beside visitCpp per Slice 3 (73) must delegate cleanly to visitGeneric; shared scan helper must stay consistent between extractor and usage classifier |
| risk.test | low | deterministic in-process fixtures via extractFixture extract_test.go:29-36 on the pinned grammar; probe run 2026-12-26 confirmed every current-tree shape listed in Background |
| risk.security_or_contract | low | T0 per Row 88 release-compatibility.md:239 (unreleased as of v0.56.2); storeSchemaVersion and extractorVersion unchanged; no new kind or meta keys |

## Phases

### Phase 1: Rust extractor and macro-wrapped items

Implement the four confirmed gaps and two classification changes in one Rust revision.

- `extract_rust.go` (new): `visitRust` per `(8940)`, handling `mod_item` (`(7697)=a`), `static_item` (`(7698)=a`), `associated_type` (`(8947)`), `impl_item` owner normalization (`(8946)`), Rust test attributes (`(7698)=a`, `(8945)`), and item-level `macro_invocation` token-tree scanning (`(8942)`-`(8944)`); all other nodes delegate to `visitGeneric`. `extract.go` `visit` gains `case "rust"`.
- `store.go`: `parserRevisions["rust"] = "+r2"` (`(8941)`).
- `usage_classify.go`: Rust definition sites mirror the new extractor output through the shared scan helper (`(8948)`, `(8949)`).
- `ai-docs/manuals/release-compatibility.md` Row 88: amend the per-language suffix note to include Rust (`+r2`); no new row.

Verification:

- New `extract_rust_test.go` fixtures, asserted with `assertSymbols`:
  - Items: `mod ext;` emits nothing while `mod inl { fn a() {} }` keeps `type inl` and `fn inl::a`; `static S`/`static mut M` are `var`, `const C` is `const`; `trait MyTrait { type Assoc; fn req(&self); }` yields `type MyTrait::Assoc | type Assoc` and `method MyTrait::req | map[decl:true]`.
  - Impl owners: `&Bar` -> `Bar::m1`, `[T]` -> `[T]::m2`, `(A, B)` -> `(A,B)::m3`, `dyn Trait` -> `Trait::m4`, `*const P` -> `P::m5`, `&'a mut Q<'a>` -> `Q::m6`, `crate::x::Path<T>` -> `crate::x::Path::m7` (unchanged), `dyn Fn(i32) -> i32` -> `Fn::m8`, `fn(i32) -> i32` -> `fn(i32)->i32::m9`, `()` -> `()::m10`.
  - Tests: `#[test]`, `#[tokio::test]`, `#[rstest]`, `#[test_case(1)]`, `#[bench]` -> `test`; `#[cfg(test)]`, `#[cfg(not(test))]`, `#[cfg(feature = "test-utils")]`, `#[cfg_attr(test, derive(Debug))]` -> `fn`.
  - Macro-wrapped (all Tier 2): `thread_local!` with two statics -> two `var`; `lazy_static! { static ref LZ ... }` -> `var LZ`; `bitflags! { pub struct Flags: u32 { const A = 1; } }` -> `type Flags` and `const Flags::A`; `cfg_if!` with both branches -> `fn cu` and `fn cw` and nothing from their bodies; a custom brace macro with `pub fn a() {}` and `struct B;`; the paren form `m!(fn g() {});`; a macro inside an `impl Foo { ... }` body -> `method Foo::x`; a macro inside a function body -> nothing; a non-item macro (`impl_foo!(Bar);`) -> nothing.
- Unchanged: `TestExtractGenericCore98` (all cases, including Rust) and `TestExtractPostDecodeRepairsCore98` pass without expectation edits; `TestExtractCpp*` unchanged.
- `TestStoreParserVersionCppRevision` (or a sibling) pins `parserVersion("rust") == parserVersionPrefix + "rust+r2"` alongside the existing `c`/`cpp`/`go` pins.
- `usage_test.go`: a Rust `SearchUsage` case over the associated-type and macro-wrapped fixture returns 0 Group B rows on definition-name sites and still returns genuine references.
- Done when every item above passes and these commands are green: `go test ./internal/wscodeindex/` (package, non-race, `exec.locked`), `go vet ./internal/wscodeindex/`, and `go test ./internal/wstestutil/` (static/wait guards, including `TestWindowsTestStaticGuards`). `-race` is skipped per `(7569)=a` unless the change touches concurrent or shared mutable state.
