---
title: "fs.grep 하이브리드 용례·possible_call·어휘 영역 kind 확장 (Slice 2)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-cpp-rust-3tier-extractor: sibling extractor slice (deferred per (48)=a)
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1426a167eab35c85
sage-review-completeness-reviewed: 1426a167eab35c85
completed: 2026-12-25
---

# Hybrid On-Demand AST Usage, Possible-Call-Site, and Lexical-Zone Kinds for fs.grep (Slice 2)

## Background

Slice 1 (`261225-feat-code-index-core-and-symbol-grep`, landed: merged `55076afdab`, sweep closed `cb8b726736`) ships Group A definition search from the SQLite `blob_oid` index. Landed code lives in `agents-plugin-tool/internal/wscodeindex/` (`index.go`, `query.go`, `text.go`, `snapshot.go`, `grammar.go`, `extract.go`, `extract_generic.go`) and `agents-plugin-tool/internal/mcp/` (`fs_symbol_scope.go`, `fs_symbol_search.go`, `fs_symbol_format.go`, `fs_symbol_page.go`, `toolsot/02_execution.d.ts`, `tools_generated.go`). Grammars come from the Core98 pack (`gotreesitter-core98-v0.59.0.tar.gz`) loaded through the local MIT-only `./third_party/gotreesitter-runtime` (`go.mod` replace for `github.com/odvcencio/gotreesitter/grammars/wsruntime`; the aggregate `grammars` import stays banned). The compatibility row is Row 88 (`ai-docs/manuals/release-compatibility.md:252`, T0).

Agents also need usage and call-site search (who calls this, where is it imported or referenced) and lexical-zone filtering (only code, only comments, only strings). Pre-indexing call/ref edges in SQLite would bloat the DB and cold writes 3x-10x and go stale in dirty worktrees. This slice adds those kinds through a hybrid path: a fast text prefilter followed by bounded on-demand AST classification, with no new SQLite tables.

## Decisions

Owner-confirmed:

- `(28)=a`: Group B Usage/Call-sites (4 kinds) and Group C Lexical zones (3 kinds) use a hybrid fast `git grep`/text prefilter plus parallel on-demand `gotreesitter` AST classification (zero SQLite bloat, 100% dirty-worktree fresh, arbitrary regex supported). Rejected: defs-only minimal deferral; SQLite calls/refs edge-table pre-indexing (3x-10x DB/cold-write bloat).
- `(29)=a`: parameter `kind`; call-site value is `possible_call` (explicit non-LSP heuristic boundary). Output lines tag Tier 1 `[syntactic-call]` vs Tier 2 `[possible-call]`. `match_in` applies to Group A only. `field`/`export` are deferred out of v1. Rejected: `kind` + `call`; `symbol_kind` + `possible_call`.
- `(30)=c` (refined by Slice 1 landing, `(7522)=a`, `(7782)=a`, `(7783)=a`): zero-tag lean import with the external Core98 pack (98 grammars; GPL-3.0 `caddy`/`disassembly` removed) via the local MIT-only `./third_party/gotreesitter-runtime` replace; never the aggregate `grammars`. Rejected: 10-tag subset; curated ~15-20-language pack.
- `(31)=a`: this is Slice 2; Slice 1 is landed. Parallelizable with Slice 3 (`261225-feat-code-index-cpp-rust-3tier-extractor`), which is deferred per `(48)=a`. Rejected: bundling Group B/C into Slice 1 (monolith).
- `(32)=ok`: staged schema exposure; Slice 2 extends the `kind` union additively with Group B/C; the hybrid path caps candidate files at 200 with early exit at `limit` (default 20) and explicit truncation/hint metadata.
- `(41)=b` (Slice 1 contract, kept consistent here): conditional Tier 3 text counting. When Tier 3 is skipped because Tier 1 + Tier 2 rows already fill `limit`, output reports `text: not_counted` (text frontmatter) or `"text_counted": false` with `counts.text` omitted (tabular JSON); the always-on degradation notice stays. Group B/C results follow the same rule.
- `(42)=ok`: this slice owns the shipped prompt documentation deferred from Slice 1: full 15-kind `fs.grep` `kind` / `match_in` guidance in `agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, and `wsflow-guide-capabilities-and-flows.md`, plus the corresponding `testdata/harness-wording/*` golden updates.
- `(48)=a` (2026-12-25): Slice 2 is the next focus and is promoted to `ready/`; Slices 3 and 4 stay in `todo/` until Office PC (`C0000146`) benchmarks on Slice 1 identify real pain points.
- `(49)=ok` (`fs.grep` 1450 B `tools/list` schema budget): preserve `toolSchemaByteCap = 1450` (`tool_schema_size_test.go:16-21`; `TestAllToolSchemasFitByteCapRatchet` has `nil` exemptions; agy adds a 39 B prefix and drops tools over 1500 B). Keep the full 15-value TS union (`("def" | ... 15 values) | Array<...>`) in `02_execution.d.ts` for `ws/doc`. Add `@rawSchema` on `kind` so the wire schema keeps the 15-value `enum` on the single-string branch and `{"type":"string"}` on the array branch (-133 B). Server-side `parseFSSymbolKinds` validates every array element strictly against all 15 values pre-handler, and the `fs_symbol_scope.go:75` error message is updated to list all 15. Tighten `@wireDesc`, `path`, and `glob` wire descriptions to stay under 1450 B (`ws` ~1356 B / `wsflow` ~1360 B, ~90 B margin). Rejected: raising the 1450 B cap (breaks the agy 1500 B limit); `$defs`/`$ref` (unverified host support); dropping `Array<...>` from `ws/doc`.
- `(53)` (auto-confirmed, announced; cites Owner `(49)=ok`, 2026-12-25): `(49)=ok` supersedes the Slice 1 lead-level rejection of `@rawSchema` compaction recorded in `c0434c543c` (`feat(mcp): declare fs.grep kind and match_in schema`: "Rejected: param-level @wireDesc toolgen extension and @rawSchema compaction (lead: no toolgen rule changes, prefer normal enum types)"). `@rawSchema` is an existing toolgen tag (`toolgen/doc.go:16`, `toolgen/toolgen_test.go:167`), so its use adds no toolgen rule change; the param-level `@wireDesc` extension stays rejected.
- `(50)=ok` (`match_in` with Group B/C): on pure Group B/C queries (no Group A kind selected), reject an explicit non-default `match_in` (`"signature"` or `"all"`) with a clear argument error; an explicit default `"name"` is accepted as a no-op, matching Slice 1 `(45)`. On mixed Group A + Group B/C arrays, apply `match_in` to Group A rows only and emit a `notes[]` entry stating `match_in` applied to definition kinds only. Rejected: silently ignoring `match_in` on pure B/C; rejecting mixed A+B/C arrays.
- `(51)=ok` (Group B/C output shape, tier mapping, caps, pagination, dedup):
  - Reuse the Slice 1 `SymbolGrep` return shape (`02_execution.d.ts:385`: `cols: ["fi","s","e","k","t","qname","sig"]`, `rows`, `meta`, `counts`, `next_offset`, `text_counted`, `index_status`, `notes`) as a T0 extension of Row 88. The frontmatter `kind:` echo retains `fsSymbolMaxKinds = 8` (`+N more`).
  - `k` is the canonical kind (`possible_call`, `import`, `type_ref`, `ref`, `code`, `comment`, `string`, or `"text"` for Tier 3). `sig` is the trimmed matched line/excerpt (4096 B UTF-8 cap in direct JSON). `qname` is the syntactic callee/target identifier when applicable (empty for lexical-only Group C hits).
  - Tier mapping (`t`): `possible_call` -> `t=1` (`confirmed`) with `meta[rowIdx]["syntactic-call"] = true` (`[syntactic-call]`) for syntactic call expressions, and `t=2` (`candidates`) with `meta[rowIdx]["possible-call"] = true` (`[possible-call]`) for `ERROR`-touching, heuristic, or macro-body candidates (rendered by the existing `fs_symbol_format.go` boolean meta tag formatter). `import`/`type_ref`/`ref` and Group C (`code`/`comment`/`string`) -> `t=1` on clean AST, `t=2` on `ERROR`/`MISSING`-touching AST. `t=3` (`k="text"`) is a conditional fallback fill when the grammar is uncached/offline, the file language is unsupported, or hits < `limit` (`(41)=b` `text_counted` preserved). `ERROR`-adjacent / `ERROR`-touching means any AST node whose enclosing ancestor or immediate sibling overlaps a tree-sitter `ERROR` or `MISSING` node.
  - The hybrid prefilter reuses Slice 1 `wscodeindex/text.go` (`git grep --untracked`; `respect_gitignore=false` widens the candidate search consistently; NUL binary sniff; 8 MiB/file cap; 256 MiB scan budget), capped at 200 files (path-sorted, `min(4, NumCPU)` workers, daemon-owned Core98 `recover()`-guarded loader). When the 200-file cap truncates candidates, Go-side `offset`/`next_offset` paginate deterministically over collected rows (matching `(43)`) and `notes[]` appends a lower-bound cap notice.
  - Mixed Group A + B/C arrays union both paths, sort deterministically (`tier`, `path`, `start`, `end`, `kind`), and deduplicate on `(path, start_line, end_line, kind)`.
- `(52)=ok` (canonical `(42)=ok` prompt-doc and golden targets): update canonical `agents-plugin-wsflow/rsrc/explore/explore.md`, `agents-plugin-wsflow/rsrc/code-reviewer.md`, `agents-plugin-wsflow/rsrc/subagent-rules.md`, `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md`; regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`), `tools_generated.go` (`go generate ./internal/mcp`), `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-render-explore.golden` (`WS_REGEN_HARNESS_WORDING_GOLDEN`), `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `ai-docs/manuals/release-compatibility.md` Row 88.

- `(54)=a` (Owner, board `(53)=a`, 2026-12-25; Group B predicates): every non-definition reference hit gets exactly one canonical Group B kind by priority `possible_call` > `import` > `type_ref` > `ref` and is emitted with that concrete `k`. `kind: "ref"` is the Group B umbrella filter matching all four categories, symmetric with `kind: "def"` over Group A; `possible_call`, `import`, and `type_ref` each match only their own canonical kind. One hit therefore yields one row even when `ref` is combined with narrower Group B kinds, consistent with the `(51)` dedup key. Defaults: a declaration's defining-name site is Group A, never Group B; an import path string in an import statement is Group B `import` and also Group C `string` (the groups are independent); `new Foo()` and member calls `x.Foo()` are syntactic calls (`possible_call`, `t=1`, `qname` = final callee identifier). Rejected: strict four-way disjoint `ref` that excludes calls, imports, and type refs (callers would need a four-kind array to find all usages); emitting one Group B hit under several kinds.

Auto-confirmed technical refinements (design-review `autonomous` issues, 2026-12-25):

- `(55)` Early exit vs tier-first paging: Slice 1 pages exactly over Tier 1, then Tier 2, then Tier 3 (`fs_symbol_search.go` `textOffset := max(0, a.offset-(res.Confirmed+res.Candidates))`, shipped `@wireDesc`/doc text). Early exit fires only once Tier 1 rows alone reach `offset+limit+1`; otherwise every candidate file up to the 200-file cap is classified so Tier 2 and Tier 3 paging and `counts` stay exact. When early exit fires, `counts` are lower bounds, `notes[]` leads with a lower-bound notice, and the shipped docs list early exit among the lower-bound causes. Today `LowerBoundNote` (`wscodeindex/index.go:20`) only matches `rowCapNotePrefix = "scoped row cap "` (`index.go:15`), and `fsSymbolOrderNotes` (`fs_symbol_search.go:133`) only fronts lower-bound notes from the index `Result.Notes`. So extend `LowerBoundNote` (or add a sibling predicate) to recognize the early-exit and 200-file-cap notices, and route Group B/C lower-bound notes through the same front-ordering, so bounded direct text output never drops the notice that qualifies `counts`. These notices must not reuse the row-cap wording. Rejected: literal early exit after `limit` rows in path order (returns later-file Tier 1 rows after earlier Tier 2 rows and loses the Tier 3 offset).
- `(56)` AST worker cap: the `min(4, NumCPU)` classifier bound is a daemon-wide semaphore owned by the daemon's `*wscodeindex.Manager`, shared by concurrent `fs.grep` calls (sharing it with the cold-parse budget is allowed), so concurrent sessions cannot multiply parsers past the parent epic `(25)=ok` RSS budget. Rejected: a per-call worker pool.
- `(57)` Language coverage and match-span classification: a regex match is classified by the smallest named AST node enclosing its start byte. `code` means a match whose start byte lies outside comment and string-literal nodes. Tier 1/2 Group B/C classification covers the languages with Slice 1 extractor coverage (`wscodeindex/extract_lang.go`, `extract_generic.go`); the implemented set is recorded in the shipped docs and Row 88, and other languages fall back to Tier 3. Rejected: classifying by every node a match touches.
- `(58)` Zone assertions apply to `t=1`/`t=2` rows only; `k="text"` Tier 3 fill rows (kept by `(41)=b`, not deduplicated against Tier 1/2 lines as in Slice 1) may include out-of-zone lines.

**Compatibility Tier: T0 transparent.** Additive enum extension on the optional `fs.grep.kind` parameter introduced under `ai-docs/manuals/release-compatibility.md` Row 88; this slice extends Row 88. Old daemons reject unknown `kind` values pre-handler with zero side effects. No new store, no schema change.

Literal expanded TypeScript enum sketch (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`):

```ts
kind?:
  | "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"   // Group A (Slice 1)
  | "possible_call" | "import" | "type_ref" | "ref"                        // Group B (Slice 2)
  | "code" | "comment" | "string"                                          // Group C (Slice 2)
  | Array<
      | "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"
      | "possible_call" | "import" | "type_ref" | "ref"
      | "code" | "comment" | "string"
    >;
match_in?: "name" | "signature" | "all"; // Group A only; default "name"
```

Output tagging contract:

- Tier 1 call sites are tagged `[syntactic-call]`; Tier 2 candidates (indirect, callback, macro-expanded, or `ERROR`-adjacent) are tagged `[possible-call]`.
- The YAML frontmatter (text) and `notes` (JSON) carry an explicit honest caveat that `possible_call` is syntactic and non-sound (no type or LSP resolution), for example:

  ```text
  ---
  query: "CompactRange"
  kind: [possible_call]
  counts: {confirmed: 7, candidates: 3, text: 112}
  showing: "1..10 (confirmed)"
  notes: ["possible_call is syntactic, not LSP-resolved: indirect/callback/macro calls may be missed or over-reported"]
  ---
  ```

Hybrid execution contract:

1. Fast `git grep`/text prefilter (Slice 1 `wscodeindex/text.go`) finds candidate files for the pattern (arbitrary regex supported).
2. Bounded parallel on-demand `gotreesitter` AST classification, capped at `min(4, NumCPU)` workers through a daemon-wide semaphore (`(56)`), classifies each candidate hit into the requested Group B/C kind.
3. Early exit once Tier 1 rows alone reach `offset+limit+1` (default `limit` `20`), with lower-bound `counts` per `(55)`; otherwise classify every candidate file up to the cap.
4. Hard candidate file cap of 200 files for high-frequency symbols, with explicit truncation/hint metadata when hit (`(51)=ok` pagination and notice).
5. Zero SQLite schema bloat; results are 100% fresh in dirty worktrees because files are read as they are.
6. Mixed Group A + Group B/C arrays are unioned and deduplicated per `(51)=ok`.
7. `match_in` on non-Group-A kinds follows `(50)=ok`.
8. Tier 3 raw text fallback when the grammar is uncached or offline, with `index_status` metadata.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- `CGO_ENABLED=0`; zero import of the aggregate `github.com/odvcencio/gotreesitter/grammars` (only the local `./third_party/gotreesitter-runtime` `wsruntime` replace); zero build tags.
- `fs.grep` wire schema must stay within `toolSchemaByteCap = 1450` per `(49)=ok`.
- At most 3 resident `ws-mcp` processes; no sidecar or LSP; AST worker cap `min(4, NumCPU)`.
- Unified test wait criteria (`wstestutil.Wait*`, no new raw sleeps/timeouts); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Prior Decisions

- c0434c543c (2026-12-25, commit): "Rejected: param-level @wireDesc toolgen extension and @rawSchema compaction (lead: no toolgen rule changes, prefer normal enum types); raising the cap" — bearing: contradiction-candidate (superseded by Owner `(49)=ok`, acknowledged in `(53)`)
- c0434c543c (2026-12-25, commit): "Constraint: tool_schema_size_test.go toolSchemaByteCap=1450 (agy drops >1500 B). Bare kind+match_in took fs.grep from 1421 B to 1694 B." — bearing: constrains
- 2d33c7b39c (2026-12-25, commit): "Facts sourced from code: fs_symbol_search.go (Tier 3 runs whenever definitions < limit, skipped note otherwise; respect_gitignore=false widens only the text tier)" — bearing: constrains
- 2d33c7b39c (2026-12-25, commit): "Return shape rows tightened to the 7-column tuple [fi, s, e, k, t 1|2|3, qname, sig]; index_status confirmed by the formatter (omitempty)." — bearing: supports
- 4234bf7326 (2026-12-25, commit): "Lower-bound notes are identified by an exported LowerBoundNote prefix predicate in index.go" — bearing: constrains
- fb87a20c8d (2026-12-25, commit): "Assignment: Phase 2 fix for the confirmed protection mismatch in the new fs.grep kind only; ... cold index must not open clean files" — bearing: constrains
- 261225-feat-code-index-core-and-symbol-grep (2026-12-25, Decisions): "`(28)=a`: hybrid 15-kind enum. Group A Definitions (8 kinds) come from the SQLite index; Groups B/C are Slice 2." — bearing: supports
- 261225-epic-optimistic-layered-treesitter-symbol-grep (2026-12-25, Cross-Child Decisions): "`(49)`-`(52)=ok` (Slice 2 cross-child invariants; full text in `261225-feat-fs-grep-hybrid-usage-and-lexical-kinds`)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | toolsot/02_execution.d.ts, tools_generated.go, fs_symbol_scope.go, fs_symbol_search.go, fs_symbol_format.go, fs_symbol_page.go, wscodeindex/ new classifier beside text.go, testdata goldens, release-compatibility.md Row 88, 4 agents-plugin-wsflow/rsrc docs + manifest.json |
| scope.surface | public-interface | fs.grep kind enum on MCP tools/list and ws/doc plus shipped prompt docs |
| scope.new_public_symbol | no | extends existing fs.grep kind param (02_execution.d.ts:455); no new tool or param |
| scope.new_type_contract | yes | SymbolGrep (02_execution.d.ts:385) gains Group B/C k values and syntactic-call/possible-call meta keys as a Row 88 T0 extension |
| scope.test_surface | existing | fs_symbol_{search,format,integration,credential}_test.go, wscodeindex/text_test.go, tool_schema_size_test.go, playbook_harness_golden_test.go TestHarnessWordingGolden |
| complexity.reuse_points | confirmed | wscodeindex.SearchText text.go:79, fsSymbolMetaTags bool case fs_symbol_format.go:257-275, fsSymbolCols fs_symbol_format.go:58, LowerBoundNote index.go:20, OpenDirty credential hooks fs_symbol_search.go:92,160 |
| complexity.side_effect_risk | moderate | shared fs.grep symbol handler, 1450 B schema cap ratchet, shipped docs and harness goldens change together |
| risk.correctness | high | per-hit AST classification across Core98 grammars, ERROR/MISSING adjacency tiering, 200-file cap pagination, Group A union dedup |
| risk.fit | moderate | must slot into Slice 1 paging/formatter pipeline and stay under toolSchemaByteCap 1450 with @rawSchema |
| risk.test | moderate | Go/TypeScript fixtures, >200-file fixture, dirty-worktree freshness, unified wait criteria ratchet |
| risk.security_or_contract | moderate | Row 88 T0 extension, credential-protected file reads for AST classification, bounded min(4, NumCPU) workers |

## Phases

### Phase 1: Hybrid Group B/C kinds on fs.grep

Goals:

- Extend `internal/mcp/toolsot/02_execution.d.ts` `kind` additively (full 15-value union kept for `ws/doc`; `@rawSchema` on `kind` and tightened `@wireDesc`/`path`/`glob` per `(49)=ok`) and regenerate `tools_generated.go` via `go generate ./internal/mcp`.
- Update `parseFSSymbolKinds` and the `fs_symbol_scope.go:75` error message to cover all 15 values; implement the `match_in` rules of `(50)=ok`.
- Implement the prefilter + on-demand AST classifier path in `internal/wscodeindex` (reusing `text.go`) and wire it into `internal/mcp/fs_symbol_search.go`, `fs_symbol_format.go`, and `fs_symbol_page.go` with `[syntactic-call]` / `[possible-call]` meta tagging, tier mapping, the 200-file cap with deterministic pagination, early exit, and Group A union/dedup per `(51)=ok`.
- Update `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `ai-docs/manuals/release-compatibility.md` Row 88.
- Per `(42)=ok` and `(52)=ok`, update `agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, and `wsflow-guide-capabilities-and-flows.md` with full 15-kind `kind` / `match_in` guidance, regenerate `agents-plugin-wsflow/rsrc/manifest.json` and the `harness-wording/{claude,codex,pi}-render-explore.golden` files, mirrored per `wsflow-mirroring.md` and authored per `skill-authoring.md`.

Verification:

- Group B kinds follow `(54)=a`: each hit carries one canonical `k` by priority `possible_call` > `import` > `type_ref` > `ref`; `kind: "ref"` returns all four categories, and `kind: ["ref", "possible_call"]` emits no duplicate line; definition-name sites never appear as Group B rows.
- Direct calls are tagged `[syntactic-call]`; indirect, callback, macro, and `ERROR`-node calls are separated into `[possible-call]` (fixture-asserted for Go and TypeScript).
- With `kind: "comment"` or `kind: "string"`, every `t=1`/`t=2` row lies inside that zone; with `kind: "code"`, no `t=1`/`t=2` row does; `k="text"` fill rows are exempt per `(58)`.
- Early exit fires only when Tier 1 alone reaches `offset+limit+1`, and then reports lower-bound `counts` with a leading `LowerBoundNote` notice; otherwise `counts` and `next_offset` stay exact across Tier 1/2/3 pages (`(55)`).
- Concurrent `fs.grep` Group B/C calls never run more than `min(4, NumCPU)` classifier parsers daemon-wide (`(56)`).
- A high-frequency symbol fixture with more than 200 candidate files returns a lower-bound truncation notice and hint, paginates deterministically via `offset`/`next_offset`, and still honors `limit`.
- A dirty-worktree edit is reflected immediately without any growth of `code-index.sqlite`.
- Arbitrary regex patterns work in Group B/C mode.
- Mixed Group A + Group B/C arrays are unioned, sorted, and deduplicated on `(path, start_line, end_line, kind)`; `match_in` follows `(50)=ok` (pure B/C with `"signature"`/`"all"` is rejected, `"name"` is a no-op, mixed arrays emit the definition-kinds-only note).
- Uncached grammar or offline state falls back to Tier 3 with `index_status`, never a silent zero-result.
- Slice 1 raw `fs.grep` and Group A behavior are unchanged (golden parity).
- Group B/C output reports `text: not_counted` / `"text_counted": false` when Tier 3 is skipped, consistent with `(41)=b`.
- Schema budget: `TestListedToolSchemasFitByteCap` and `TestAllToolSchemasFitByteCapRatchet` pass with the 1450 B cap and `nil` exemptions; `ws` and `wsflow` `fs.grep` schemas measure about 1356 B / 1360 B; `ws/doc` for `fs.grep` still shows the full 15-value union with `Array<...>`; an array containing an invalid element is rejected pre-handler with the 15-value message.
- The shipped prompt docs, `manifest.json`, and `testdata/harness-wording/*` goldens are updated together; `TestHarnessWordingGolden` (`internal/mcp/playbook_harness_golden_test.go:74`) and the wsflow mirroring and skill-authoring checks pass.
- Static and wait guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.

### Result (25ff758746) - 2026-12-25

Landed on `impl/develop/steep-unify-poppy` over `cdb516b296..25ff758746`, integrated with develop 18c8a9466b:

- `df19785e39` wscodeindex usage contract spine (`usage.go`, `LowerBoundNote` extended in `index.go`).
- `2471c163ae` `SearchUsage` hybrid pipeline and classifier (`usage.go`, `usage_classify.go`), with `runTextGrep` visit hook in `text.go`. Behavior: text prefilter, on-demand gotreesitter classification under daemon-wide `min(4, NumCPU)` parse slots, 200-file candidate cap, Tier 1 early exit, Group B canonical kind priority `possible_call` > `import` > `type_ref` > `ref`, Group C zones, and Tier 3 fallback with `index_status`. No SQLite schema change.
- `683b43cdac` MCP wiring for `fs.grep` `kind` Group B/C: `toolsot/02_execution.d.ts` `@rawSchema` anyOf, plus `fs_symbol_{scope,search,format,page}.go`, golden, and return-shape baseline. Schema measures 1345 B (ws) / 1349 B (wsflow) under the 1450 B cap.
- `c4e15c75c9` shipped prose: `explore.md`, `code-reviewer.md`, `subagent-rules.md`, `wsflow-guide-capabilities-and-flows.md`. Also `manifest.json`, the harness-wording goldens, and `release-compatibility.md` Row 88 (T0; combined with the P0 extractor-v2 text at the develop merge).
- `5787f5187e` merge of develop 3e16a0f86e (P0 grammar lease API). `usage.go` now leases grammars and releases them after the pipeline workers join (`releaseLanguages`).
- `f20638c512` lease-residency tests (`TestSearchUsageReleasesGrammarLeases`, `TestSearchUsageSQLBusyDegradesToText`).
- `2a6b28c7b6` TypeScript `TgErr` expectation moves to Tier 1. Since the P0 grammar repairs, `let = ;` is confined to its own statement, so the following call parses cleanly; the Go fixture still covers the ERROR-touching Tier 2 path.
- `112673224f` merge of develop 18c8a9466b (mailbox.send byte-cap hotfix).
- `25ff758746` review repair: Python `definition()` mirrors Group A extractor reachability. Module and class-body assignments and `type_alias_statement` left identifiers are now definition sites; function-body assignments stay refs. Covered by `TestSearchUsagePythonGroupB`.

Verification on the integrated head `25ff758746`:

- `go build ./...` and `go vet` (wscodeindex, mcp): clean.
- `go test ./internal/wscodeindex/`: ok (38.3s). Targeted `-race -run '^(TestUsage.*|TestSearchUsage.*|TestSearchText.*|TestManager.*)$'`: ok.
- mcp focused `-run '^(TestFSSymbol.*|TestFSGrep.*|TestDoFSGrepSymbol.*|TestListedToolSchemasFitByteCap|TestAllToolSchemasFitByteCapRatchet|TestToolsGoldenParity|TestDocReturnShape.*|TestHarnessWordingGolden.*)$'`: ok.
- Full `go test ./internal/mcp/` on wsl-build: ok except `TestSkillAuthoringRelocatedOutOfRsrc`. That test needs `ai-docs/manuals`, which the remote tree lacks; the lead accepted it as an environment artifact, and it passes locally.
- Guards passed earlier on the branch (`TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), as did `generate-package-assets.py --check`.

Review: full four-lens review at `:large` over `cdb516b296..2a6b28c7b6`. Correctness, fit, and performance were clean with Minors only. The test lens found one Important issue (Python definition sites emitted as Group B rows), repaired in `25ff758746`; a fresh Round 2 test reviewer over `2a6b28c7b6..25ff758746` was clean. Minors are deferred per lead policy.

Deviations:

- `ws/doc` renders `kind`'s array branch as `Array<string>`, not the 15-value union (`tool_catalog.go` `catalogSchemaType` display limitation; lead accepted option (a); no toolgen change in this ticket).
- An invalid array element is refused by the handler with the full 15-value message, not in ws/do preflight.
