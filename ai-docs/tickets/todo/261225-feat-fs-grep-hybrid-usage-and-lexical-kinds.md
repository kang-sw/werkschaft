---
title: "fs.grep 하이브리드 용례·possible_call·어휘 영역 kind 확장 (Slice 2)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
blocked-by:
  - 261225-feat-code-index-core-and-symbol-grep
related:
  261225-feat-code-index-cpp-rust-3tier-extractor: sibling extractor slice (parallelizable after Slice 1)
---

# Hybrid On-Demand AST Usage, Possible-Call-Site, and Lexical-Zone Kinds for fs.grep (Slice 2)

## Background

Slice 1 (`261225-feat-code-index-core-and-symbol-grep`) ships Group A definition search from the SQLite `blob_oid` index. Agents also need usage and call-site search (who calls this, where is it imported or referenced) and lexical-zone filtering (only code, only comments, only strings). Pre-indexing call/ref edges in SQLite would bloat the DB and cold writes 3x-10x and go stale in dirty worktrees. This slice adds those kinds through a hybrid path: a fast text prefilter followed by bounded on-demand AST classification, with no new SQLite tables.

## Decisions

Owner-confirmed:

- `(28)=a`: Group B Usage/Call-sites (4 kinds) and Group C Lexical zones (3 kinds) use a hybrid fast `git grep`/text prefilter plus parallel on-demand `gotreesitter` AST classification (zero SQLite bloat, 100% dirty-worktree fresh, arbitrary regex supported). Rejected: defs-only minimal deferral; SQLite calls/refs edge-table pre-indexing (3x-10x DB/cold-write bloat).
- `(29)=a`: parameter `kind`; call-site value is `possible_call` (explicit non-LSP heuristic boundary). Output lines tag Tier 1 `[syntactic-call]` vs Tier 2 `[possible-call]`. `match_in` applies to Group A only. `field`/`export` are deferred out of v1. Rejected: `kind` + `call`; `symbol_kind` + `possible_call`.
- `(30)=c`: zero-tag direct lean import (`gotreesitter` + `grammars/runtime`, never aggregate `grammars`) with the external Core100 pack. Rejected: 10-tag subset; curated ~15-20-language pack.
- `(31)=a`: this is Slice 2, blocked by Slice 1, parallelizable with Slice 3 (`261225-feat-code-index-cpp-rust-3tier-extractor`). Rejected: bundling Group B/C into Slice 1 (monolith).
- `(32)=ok`: staged schema exposure; Slice 2 extends the `kind` union additively with Group B/C; the hybrid path caps candidate files at 200 with early exit at `limit` (default 20) and explicit truncation/hint metadata.
- `(41)=b` (Slice 1 contract, kept consistent here): conditional Tier 3 text counting. When Tier 3 is skipped because Tier 1 + Tier 2 rows already fill `limit`, output reports `text: not_counted` (text frontmatter) or `"text_counted": false` with `counts.text` omitted (tabular JSON); the always-on degradation notice stays. Group B/C results follow the same rule.
- `(42)=ok`: this slice owns the shipped prompt documentation deferred from Slice 1: full 15-kind `fs.grep` `kind` / `match_in` guidance in `agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, and `wsflow-guide-capabilities-and-flows.md`, plus the corresponding `testdata/harness-wording/*` golden updates.

**Compatibility Tier: T0 transparent.** Additive enum extension on the optional `fs.grep.kind` parameter introduced under `ai-docs/manuals/release-compatibility.md` Row 83; no new store, no schema change.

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

1. Fast `git grep`/text prefilter finds candidate files for the pattern (arbitrary regex supported).
2. Bounded parallel on-demand `gotreesitter` AST classification, capped at `min(4, NumCPU)` workers, classifies each candidate hit into the requested Group B/C kind.
3. Early exit once `limit` results are collected (default `20`).
4. Hard candidate file cap of 200 files for high-frequency symbols, with explicit truncation/hint metadata when hit.
5. Zero SQLite schema bloat; results are 100% fresh in dirty worktrees because files are read as they are.
6. Mixed Group A + Group B/C arrays are unioned and deduplicated.
7. `match_in` on non-Group-A kinds is rejected or cleanly ignored with a diagnostic note.
8. Tier 3 raw text fallback when the grammar is uncached or offline, with `index_status` metadata.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/skill-authoring.md (applies when editing agents-plugin-wsflow/rsrc/)
- `CGO_ENABLED=0`; zero import of the aggregate `github.com/odvcencio/gotreesitter/grammars`; zero build tags.
- At most 3 resident `ws-mcp` processes; no sidecar or LSP; AST worker cap `min(4, NumCPU)`.
- Unified test wait criteria (`wstestutil.Wait*`, no new raw sleeps/timeouts); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Phases

### Phase 1: Hybrid Group B/C kinds on fs.grep

Goals:

- Extend `internal/mcp/toolsot/02_execution.d.ts` `kind` additively and regenerate via `ws-toolgen`.
- Implement the prefilter + on-demand AST classifier path in `internal/wscodeindex` and wire it into the `fs.grep` handler in `internal/mcp/server_fs.go` / `server_fs_walk.go`, including `[syntactic-call]` / `[possible-call]` tagging, the 200-file cap, early exit, and Group A union/dedup.
- Update `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and affected `harness-wording/*` goldens.
- Per `(42)=ok`, update `agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, and `wsflow-guide-capabilities-and-flows.md` with full 15-kind `kind` / `match_in` guidance, mirrored per `wsflow-mirroring.md` and authored per `skill-authoring.md`.

Verification:

- Direct calls are tagged `[syntactic-call]`; indirect, callback, macro, and `ERROR`-node calls are separated into `[possible-call]` (fixture-asserted for Go and TypeScript).
- `kind: "comment"` and `kind: "string"` return only hits inside those zones; `kind: "code"` excludes them.
- A high-frequency symbol fixture with more than 200 candidate files returns a truncation notice and hint, and still honors `limit`.
- A dirty-worktree edit is reflected immediately without any growth of `code-index.sqlite`.
- Arbitrary regex patterns work in Group B/C mode.
- Mixed Group A + Group B/C arrays are unioned and deduplicated; `match_in` on a non-Group-A kind yields the diagnostic note.
- Uncached grammar or offline state falls back to Tier 3 with `index_status`, never a silent zero-result.
- Slice 1 raw `fs.grep` and Group A behavior are unchanged (golden parity).
- Group B/C output reports `text: not_counted` / `"text_counted": false` when Tier 3 is skipped, consistent with `(41)=b`.
- The shipped prompt docs and `testdata/harness-wording/*` goldens are updated together and the wsflow mirroring and skill-authoring checks pass.
- Static and wait guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.
