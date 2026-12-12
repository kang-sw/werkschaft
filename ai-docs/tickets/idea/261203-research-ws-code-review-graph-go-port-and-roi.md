---
title: "code-review-graph 포크·Go 네이티브 포팅·리뷰/탐색 ROI 리서치"
---

# Code-Review-Graph Fork, Go-Native Port, and Review/Explore ROI Research

## Background

Evaluate whether [`tirth8205/code-review-graph`](https://github.com/tirth8205/code-review-graph) should be forked and bundled into `wsflow` / `ws-mcp` / Werkschaft, ported selectively to Go, or tested as an optional external tool — and assess its true ROI for full caller/impact audits during code review (`lead-review`) and pre-edit context discovery (`explore`, `delegate-implementer`).

This ticket captures the full research context gathered across upstream code inspection, pure-Go Tree-sitter evaluation (`odvcencio/gotreesitter`), local `ws-mcp` packaging/performance constraints, Go MVP LoC budgeting, and concrete review-escape benchmark cases (`BoardScroll.keep` and `BoardScroll.pin`) so ROI analysis can continue cleanly in another session.

---

## Upstream Audit: `tirth8205/code-review-graph` (v2.4.0)

Inspected read-only via GitHub API on branch `staging` (latest semantic release `v2.4.0`, published 2026-11-11, pushed 2026-11-16; 33,021 stars; **MIT** license).

### Runtime & Packaging Footprint

- **Language & runtime:** Python `>=3.10` (9,293,853 bytes Python; 177,185 bytes TypeScript).
- **Core dependencies (`pyproject.toml`):** `mcp`, `fastmcp`, `anyio`, `tree-sitter`, `tree-sitter-language-pack`, `pyyaml`, `networkx`, `watchdog`, conditional `tomli`.
- **Optional extras:** `embeddings` (`sentence-transformers`, `numpy`), `google-embeddings` (`google-genai`), `communities` (`igraph`), `enrichment` (`jedi`), `wiki` (`ollama`), `eval` (`matplotlib`), `dev`, `browser-test` (`playwright`).
- **Package scale (~70k+ LOC total):**
  - Core/runtime (~55k+ LOC): `parser.py` alone is **25,166 LOC (1.05 MB)**; `graph.py` **6,034 LOC**; `cli.py` 3,569 LOC; `refactor.py` 2,745 LOC; `tools/query.py` 2,433 LOC; `changes.py` 1,992 LOC; `main.py` 1,761 LOC; `tools/review.py` 1,225 LOC; `search.py` 1,206 LOC; plus ~13 language/framework resolvers (`aop_resolver`, `csharp_resolver`, `hcl_resolver`, `jedi_resolver`, `npm_alias_resolver`, `python_resolver`, `rescript_resolver`, `scoped_resolver`, `spring_resolver`, `temporal_resolver`, `tsconfig_resolver`, `workspace_resolver`, `event_resolver`).
  - Optional/heavy (~15k+ LOC): `visualization.py` (2,992 LOC + `d3.v7.min.js`), `daemon.py` (1,821 LOC), `uninstall.py` (1,789 LOC), `embeddings.py` (1,706 LOC), `communities.py` (1,271 LOC), `multi_worktree.py` (752 LOC), `install_*`, `wiki.py`, `eval/`.
- **Parser LOC attribution in `parser.py` (25,166 LOC):** roughly ~3.5–4.0k Python, ~2.0–2.5k JS/TS/TSX, ~1.5–2.0k Go (~7.0–8.5k combined, ~1/3 of `parser.py`), with the rest being shared traversal/resolution plus ~40 other languages and special handlers (Vue, Svelte, HTML, XSLT, notebooks, Blade, Liquid, YAML, JSONC, Ansible, Spring, SQL, and regex-only fallbacks for VB.NET, ReScript, Robot). It uses a generic recursive Tree-sitter walker with node-type tables (no per-language `.scm` query directory).

### Storage, Algorithms & MCP Surface

- **SQLite storage:** `<repo>/.code-review-graph/graph.db`, schema v15, WAL mode + `busy_timeout=5000` + single repo write lock (`mode=ro` for readers).
  - Persistent tables: `nodes`, `edges`, `metadata`, `flows`, `flow_memberships`, `communities`, `nodes_fts` (`FTS5`, `tokenize='porter unicode61'`), `nodes_fts_state`.
  - `edges` tracks `kind`, `source_qualified`, `target_qualified`, `file_path`, `line`, `confidence`, `confidence_tier`, `target_resolution`.
- **Key algorithmic finding (low Python-library coupling in the core 20%):**
  - **Blast radius:** default engine is **pure SQLite** (temporary frontier/best-score relaxation tables); `CRG_BFS_ENGINE=networkx` is legacy fallback.
  - **Graph queries (`callers_of`, `callees_of`, `importers_of`, `tests_for`, `inheritors_of`):** pure SQL.
  - **Search:** SQLite `FTS5`/BM25 first; optional vector embeddings merged with RRF.
  - **Flows & risk scoring:** in-memory forward BFS (default max depth 15) + weighted risk score (flow participation, cross-community calls, test coverage, security keywords, caller count, optional churn).
  - **Hub nodes:** plain degree count.
  - **Heavy libraries (`networkx`/`igraph`)** are only needed for secondary analytics: betweenness-centrality bridge nodes, SCC import-cycle detection, and Leiden community clustering (which already falls back to file/directory grouping without `igraph`).
- **MCP surface:** **30** `@mcp.tool` functions in `main.py` (`build_or_update_graph`, `run_postprocess`, `get_minimal_context`, `get_impact_radius`, `query_graph`, `get_review_context`, `semantic_search_nodes`, `embed_graph`, `list_graph_stats`, `get_docs_section`, `find_large_functions`, `list_flows`, `get_flow`, `get_affected_flows`, `list_communities`, `get_community`, `get_architecture_overview`, `detect_changes`, `refactor`, `apply_refactor`, `generate_wiki`, `get_wiki_page`, `get_hub_nodes`, `get_bridge_nodes`, `get_knowledge_gaps`, `get_surprising_connections`, `get_suggested_questions`, `traverse_graph`, `list_repos`, `cross_repo_search`).
- **Incremental, hooks, watchers, worktrees:**
  - Uses stored `git_head_sha` + `git diff --relative --name-status -z` + SHA-256 file hashes; reparses changed files and dependents.
  - Runs a separate `watchdog` daemon (`crg-daemon`) + `~/.code-review-graph/watch-health`, spawns Python per git hook, and uses a process pool (or thread pool in stdio mode).
  - Multi-worktree mode (`multi_worktree.py`) launches **one child Python MCP process per worktree** with a separate `graph.db` and explicitly refuses shared databases.

---

## Local `wsflow` / `ws-mcp` Constraints & Existing Infrastructure

- **CGO-free 6-target Go build:** `agents-plugin-tool/scripts/build-release-assets.sh:52,65-70` builds `ws-mcp` with `CGO_ENABLED=0` across macOS, Linux, and Windows (`amd64` and `arm64`), Go 1.23 (`agents-plugin-tool/go.mod:3`).
- **Pure-Go SQLite + WAL + FTS5 already in production:**
  - `modernc.org/sqlite v1.30.2` is already a direct dependency (`agents-plugin-tool/go.mod:13`).
  - `wsstore` already uses a single held WAL connection (`agents-plugin-tool/internal/wsstore/store.go:146-154,213`).
  - `wsconvidx` already uses `FTS5` virtual tables and search queries with `modernc.org/sqlite` (`agents-plugin-tool/internal/wsconvidx/store.go:25,211`, `query.go:64`), covered by integration tests (`agents-plugin-tool/internal/wsdashboard/companion_memory_test.go:403,454,477`).
- **Python runtime posture:**
  - `agents-plugin-wsflow/.mcp.json:4-6` and `.claude-plugin/plugin.json:17-30` launch stdlib-only `ws-mcp-launcher.py`.
  - Werkschaft desktop packaging (`agents-plugin-tool/desktop/scripts/package.cjs:37-66`) does **not** bundle a Python distribution or wheelhouse; legacy `holder.py` is actively being retired in `261202-feat-ws-holder-pty-consumers-go-cutover`.
- **Windows AV & performance constraints (`ai-docs/manuals/performance.md`):**
  - Every file touch under Windows AV costs **10–100x** clean-machine cost (`:7-10`).
  - Mandatory patterns: memory-first reads, delta writes, held handles, I/O-free interactive paths, avoid process spawns when an in-process route exists, and measure per-action file ops on Windows (`:17-40,134-140`).
  - Upstream CRG's background `watchdog` daemon, per-commit Python hook spawns, and per-worktree Python MCP child processes directly conflict with these constraints.
- **Existing review & exploration surface:**
  - `code-reviewer.md:12-25,49`, `review-handler.md:48-65`, `code-review-test.md:22-38`, `explore.md:25-32` currently rely on `git diff`/`git log` + agent search; no AST/call-graph/test index exists (`wsreview` is a review-watermark ledger, `wsdoc` graphs ticket ancestry).
- **Licensing & Compatibility:**
  - `wsflow` manifests declare **Apache-2.0** (`agents-plugin-wsflow/.codex-plugin/plugin.json:9`, `.claude-plugin/plugin.json:9`); upstream `code-review-graph` and `gotreesitter` are **MIT**.
  - Adding additive graph-query MCP tools is **T0** (capability-gated, patch-compatible per `ai-docs/manuals/release-compatibility.md:55-79`).
  - Shipped prompts/docs must stay downstream-first (`ai-docs/manuals/shipped-surface-boundary.md:9-35`).

---

## Pure-Go Tree-Sitter Feasibility: `odvcencio/gotreesitter` (v0.59.0)

Inspected read-only via GitHub API on branch `main` (`v0.59.0` released 2026-12-01, latest commit `e0f9a08` on 2026-12-02; 594 stars; **MIT** license; Go `1.22.0`).

- **Zero CGo:** Pure-Go runtime with only 2 direct dependencies (`golang.org/x/sync`, `gopkg.in/yaml.v3`); preserves `CGO_ENABLED=0` across all 6 release targets.
- **Built-in extraction APIs (major LoC multiplier):**
  - **`FactProgram`** (`docs/api-guide.md:287-292`): extracts **definitions, calls, heritage/inheritance edges, and imports** out of the box for **Go, JavaScript, TypeScript/TSX, Python, Starlark, and Java**.
  - **`Tagger`** (`tagger.go:2-30,55-85`, `docs/languages.md:48`): query-driven `definition.*` and `reference.call` captures compiling for **84/206** grammars (fallback for Rust, C, C++, C#, Ruby, PHP, Kotlin, Swift, etc.).
  - Hard parity `CoreNine` set (`docs/outline.md`): Go, Python, JavaScript, TypeScript, TSX, Rust, Java, C, C++.
- **Grammar packaging & binary-size controls (`docs/build-tags.md:3-35`):**
  - 206 built-in grammar blobs total **16,348,053 bytes** raw (largest 15 = 7.15 MB, largest 30 = 10.73 MB; default all-grammar binary ~24 MB).
  - `gotreesitter_no_copyleft`: excludes 4 copyleft/reciprocal grammars (Caddy, disassembly, jq, Nim).
  - Mutually exclusive build modes: `grammar_set_core` (fixed 100 languages), `grammar_subset` + `grammar_subset_<lang>` (exact embedded subset), or `grammar_blobs_external` (zero embedded blobs; loads from `GOTREESITTER_GRAMMAR_BLOB_DIR`, optionally via `mmap`).
- **Caveats:** Relatively young community port (594 stars); C-parity certification focuses on core languages while some external-scanner/incremental combinations are less broadly certified; custom grammars and non-standard edge cases need empirical validation on real repos.

---

## Strategic Options & Go-Native Core MVP Budget

### Option Comparison

1. **Option A — Direct Python fork & bundle:** High packaging/runtime friction (Python 3.10+ and native C wheels across 6 targets while `holder.py` is being retired), Windows AV conflict (watchdog + per-commit hooks + per-worktree MCP processes), and 30-tool overlap with `ws`.
2. **Option B — Full 1:1 Go port (~70k LOC):** High maintenance trap; ports 44 languages, 13 framework resolvers, D3 visualization, refactor engine, wiki, and heuristic debt with low ROI.
3. **Option C (Whiteboard `(01)` choice `b`) — Selective Go-native core (~20% of CRG inside `ws-mcp`):** Uses `gotreesitter` (`FactProgram` + `Tagger`) + existing `modernc.org/sqlite` (WAL + FTS5) + **on-demand git-diff incremental refresh** (no watchdog, no commit hooks) + 3–4 T0 MCP tools (`code.impact`, `code.query`, `code.search`, `code.index`), with optional clone-shared git-blob-hash parse caching across pooled worktrees.
4. **Option D (Whiteboard `(01)` choice `a`) — Optional external dogfooding first:** Attach upstream `code-review-graph` as a local optional MCP server first to measure real token/recall gains on `lead-review` and `explore` before committing to Go implementation.

### Go-Native Core MVP Sizing (Stage 1 Sketch)

Architecture flow (preserved verbatim from whiteboard discussion):

```text
Git Diff / Blob Hash
  -> On-demand Incremental Indexer (No Watchdog / No Commit Hooks)
  -> gotreesitter (Pure Go, CGO_ENABLED=0; FactProgram 6 langs + Tagger 84 langs)
  -> modernc.org/sqlite (WAL + FTS5, single held connection)
  -> 3-4 T0 MCP Tools (code.impact / code.query / code.search / code.index)
  -> review-handler / code-reviewer / explore
```

Estimated Stage 1 LoC budget (`internal/wscodegraph` + `internal/mcp` wiring):

| Module | Prod Go LOC | Responsibility |
|---|---:|---|
| `store.go`, `schema.go` | 450–650 | Single held SQLite WAL conn + `nodes`/`edges`/`files`/`nodes_fts` (BM25) + per-file upsert/delete |
| `extractor.go` | 450–700 | `gotreesitter` `FactProgram` (6 langs) + `Tagger` (84 langs) adapter, import-scoped call filtering, `is_test`/`TESTED_BY` |
| `indexer.go` | 350–500 | On-demand `git status`/`git diff` + blob-hash incremental refresh, `.gitignore`/vendor exclusion, goroutine worker pool |
| `query.go`, `impact.go` | 500–750 | SQLite temp-table blast radius, `callers`/`callees`/`importers`/`tests_for`, FTS5 symbol search, compact review context pack |
| `internal/mcp/code_graph_*.go` | 300–450 | T0 MCP tool schemas, dispatch, capability wiring (3–4 tools) |
| Playbook hints (`rsrc/`) | 50–100 | Optional pre-read hints in `review-handler`, `code-reviewer`, `explore` |
| **Stage 1 Prod Subtotal** | **2,100–3,150** | Core MVP |
| `*_test.go` + benchmarks | 1,000–1,500 | Parsing, incremental fidelity, query accuracy, Windows AV file-touch baseline |
| **Stage 1 Total** | **3,100–4,650** | ~1 multi-phase ticket |

Optional Stage 2 precision upgrades (+1,500–2,500 LOC if dogfooding justifies): Go receiver/package disambiguation, TS `tsconfig` path alias / barrel re-exports, Python relative imports, execution flows (forward BFS + criticality), `grammar_blobs_external` lazy blob loader (+~300 LOC), and clone-shared git-blob-hash parse cache (+~250–400 LOC).

---

## Real-World Review Escape Benchmark Cases (ROI Lens)

Requested by Main Lead (`review-process-escape-analysis`) to test whether a Tree-sitter code graph would actually catch bugs that recently escaped 3 code reviews in our own codebase:

### Case A: Aliased Global Call Chain (`BoardScroll.keep`)

`BoardScroll.keep` changed to a ref-counted singleton, while untouched callers outside the diff called `window.wbHistory.keep(target)` without `.end()`.

Actual local symbol chain (vanilla browser JS IIFE + `Object.assign` + factory + `window.*`, **no ES `import`/`export`**):
- Definition & export (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js:10,416,507,549,570-574`):
  - IIFE defines `function keep(...)` -> shorthand property in `viewport = { bind, keep, pin, ... }` -> `var scroll = Object.assign({}, viewport, ...)` -> `return { viewport, scroll }` -> destructured `BoardScroll` -> `window.WsBoardScroll = BoardScroll`.
- Factory delegation (`agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js:28,303-305,429-431,705`):
  - `viewKit(win)` resolves `win.WsBoardScroll` inside `boardOwner(scroller)` -> calls `boardOwner(scroller).keep(...)` -> returns `{ keep: keep, pin: pin }`.
- Window alias (`agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js:137-142`):
  - `var kit = viewKit(window); window.wbHistory = { keep: kit.keep, pin: kit.pin, ... }`.
- Untouched callers:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js:75`: `window.wbHistory.keep(target)`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:424,439`: `var w = window.wbHistory; ... w.keep(target)`.

### Case B: Method vs State Property Collision (`BoardScroll.pin`)

`BoardScroll.pin` changed from an object/handle property to a function (`dashboard-board-gesture.js:441,507,549`), while an untouched consumer checked `!o.pin` (a **non-call property read** on a polymorphic local variable):
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js:307-312,411,424`:
  - `owner(scroller)` returns either `BoardScroll` (`pin` is a function) or a fallback owner where `o.pin = p`.
  - `idle(scroller)` checks `return o.ready() && !sessions.get(scroller) && !o.pin;`, which evaluates to `false` whenever `o` is `BoardScroll`.

**Verified blind-spot audit on Cases A & B:**
- **Upstream `code-review-graph` — Case A (`window.wbHistory.keep(target)` / `w.keep(target)`):**
  - Emits a `CALLS` edge reducing the callee to bare `keep` (`window.wbHistory.keep` is stored only in `extra.member_call`) (`parser.py:16236-16274`, `16368-16386`, `16455-16518`).
  - Without ES imports, it falls back to global bare-name matching on `keep` (`parser.py:21288-21326`, `23252-23294`); it does **not** track cross-file `Object.assign` / `kit.keep` / `window.wbHistory.keep` alias assignments.
  - Because multiple `keep` definitions exist (`dashboard-board-gesture.js:416` and `stream-view.js`), matches collide and are tagged **`confidence_tier=AMBIGUOUS` with confidence `0.4`** (`graph.py:2102-2140`). In practice this behaves like an AST-filtered `\.keep\(` search with ambiguity flags — surfacing candidates only if low-confidence `0.4` edges are included, and missing the semantic link through `wbHistory`.
- **Upstream `code-review-graph` — Case B (`!o.pin`):**
  - **Complete miss.** Emits no generic property-read edge for `!o.pin`; its `REFERENCES` edge only fires for recognized value/reference patterns tied to known definitions/imports, not arbitrary member property reads (`parser.py:17950-18041`).
- **`odvcencio/gotreesitter` (`FactProgram` + `Tagger`) — Cases A & B:**
  - `FactProgram` emits syntax-level `definitions`, `calls`, `heritage`, and `imports` only (`docs/api-guide.md:287-292`) — no property-read fact and no cross-file alias resolution.
  - `Tagger` runs query captures (`definition.*`/`reference.*`) with no semantic alias resolution (`tagger.go:2-30,55-85`). A custom Go Tree-sitter query *could* index `member_expression` property names (making a custom Go indexer able to surface `.pin` reads lexically), but still without type inference on polymorphic `o`.
- **Gap note:** `scoped_resolver.py` in upstream CRG was not retrievable during the pass; verify it at a pinned SHA if absolute confirmation of any post-pass alias rewrite is needed.

**ROI implication:** In Go and TypeScript (explicit imports, static declarations, typed interfaces/modules), a Tree-sitter graph + FTS5 index has strong structural signal. In vanilla IIFE/window-global browser JS with `Object.assign`, factory forwarding, local aliasing (`var w = window.wbHistory`), and non-call property reads (`!o.pin`), static AST call graphs have fundamental blind spots and cannot replace `rg` lexical sweeps, contract-change checklists, or TypeScript migration (`ai-docs/manuals/frontend-typescript.md`).

---

## Outcome Ledger

### Verified Findings

- `tirth8205/code-review-graph` (`v2.4.0`, MIT, 33,021 stars) is a ~70k+ LOC Python `>=3.10` codebase (`parser.py` 25,166 LOC, `graph.py` 6,034 LOC, 30 MCP tools) depending on `tree-sitter-language-pack`, `networkx`, `watchdog`, `fastmcp`, and optional `sentence-transformers`/`igraph`/`jedi`/`ollama`.
- Upstream CRG's core blast-radius engine runs in pure SQLite (temp frontier/best-score tables), graph queries are SQL, search is SQLite `FTS5`/BM25, and flows are in-memory BFS; `networkx`/`igraph` are only used for secondary analytics (betweenness bridges, SCC cycles, Leiden communities).
- Upstream CRG's runtime model (background `watchdog` daemon, per-commit Python hooks, per-worktree child Python MCP processes with separate unshared `graph.db` files) conflicts with `ai-docs/manuals/performance.md` (Windows AV 10–100x file-touch penalty, avoid unnecessary process spawns, held handles).
- `ws-mcp` builds `CGO_ENABLED=0` across 6 targets (`agents-plugin-tool/scripts/build-release-assets.sh:52,65-70`), already embeds `modernc.org/sqlite v1.30.2` (`agents-plugin-tool/go.mod:13`) with held WAL connections (`wsstore/store.go:146-154`) and working `FTS5` search (`wsconvidx/store.go:25,211`, `query.go:64`, `companion_memory_test.go:403,454,477`).
- Werkschaft does not bundle a Python interpreter or third-party wheels (`desktop/scripts/package.cjs:37-66`), `ws-mcp-launcher.py` is stdlib-only, and `holder.py` is being retired (`261202-feat-ws-holder-pty-consumers-go-cutover`).
- `odvcencio/gotreesitter` (`v0.59.0`, MIT, 594 stars) provides a pure-Go (`CGO_ENABLED=0`) Tree-sitter runtime with built-in `FactProgram` (definitions, calls, heritage, imports for Go, JS, TS/TSX, Python, Starlark, Java), `Tagger` (84/206 grammars), `gotreesitter_no_copyleft` (excludes 4 copyleft grammars), and selective `grammar_subset_<lang>` / `grammar_blobs_external` build modes (all 206 blobs = 16.3 MB raw; top 15 = 7.15 MB).
- `wsflow` is Apache-2.0 (`agents-plugin-wsflow/.codex-plugin/plugin.json:9`); additive read-only code-graph MCP tools qualify as **T0** compatibility (`ai-docs/manuals/release-compatibility.md:55-79`).
- Local review-escape cases (`BoardScroll.keep` and `BoardScroll.pin`) traverse vanilla IIFE definitions, `Object.assign`, factory wrappers, `window.*` globals, local variable aliases (`var w = window.wbHistory`), and non-call property reads (`!o.pin`) across `dashboard-board-gesture.js`, `stream-view.js`, `stream-panels.js`, `dashboard-conv-navigation.js`, and `dashboard-frames.js`.
- Upstream CRG (`parser.py:16236-16274,21288-21326,23252-23294`, `graph.py:2102-2140`) reduces `window.wbHistory.keep(target)` to bare `keep` with no cross-file alias tracking (`confidence_tier=AMBIGUOUS`, confidence `0.4` on collisions) and emits no generic property-read edge for `!o.pin` (`parser.py:17950-18041`). `gotreesitter` `FactProgram` (`docs/api-guide.md:287-292`) and `Tagger` (`tagger.go:2-30,55-85`) likewise emit no property-read fact and no cross-file alias resolution.

### Confirmed Decisions

- None yet. Discussion remains open for full ROI evaluation (owner requested capturing all current context into this research ticket and committing it).

### Proposals

- *(Non-authoritative)* Avoid direct Python fork/bundling and avoid a 1:1 Go port of upstream CRG.
- *(Non-authoritative)* If code-graph bundling proves positive ROI, implement a lean Go-native core (~2.1k–3.15k prod Go LOC; ~3.1k–4.65k LOC with tests) inside `ws-mcp` using `gotreesitter` (`FactProgram` + `Tagger`) + existing `modernc.org/sqlite` (WAL + FTS5) + on-demand git-diff incremental indexing + 3–4 T0 MCP tools (`code.impact`, `code.query`, `code.search`, `code.index`), optionally sharing parsed file entries across pooled worktrees by git blob hash.
- *(Non-authoritative)* Validate real-world review/explore ROI before committing full build-out — either via a short external dogfooding trial of upstream CRG or a bounded Phase 1 Go spike running `FactProgram` against `devenv` (Go + TS + vanilla JS) and measuring accuracy, token savings, and Windows AV file-touch cost.

### Open Questions

- **Direction / ROI gate (whiteboard `(01)`):** Should we (a) dogfood upstream CRG locally first to measure real token/recall lift over `git diff` + `rg` + review checklists, (b) jump straight into a bounded Go-native MVP spike (~3.1k–4.65k LOC), (c) keep as research backlog, or (d) defer/drop?
- **Review-escape recall vs alternatives (`rg` / `gopls` / `tsc` / checklist):** Given verified blind spots on vanilla IIFE/window-global JS aliasing (`confidence=0.4 AMBIGUOUS` bare-name fallback) and non-call property reads (`!o.pin` missed completely), what fraction of actual review escapes occur in Go/TS (high graph value) vs dynamic vanilla JS (better served by `rg` contract-audit checklists + TS migration)? Also confirm upstream `scoped_resolver.py` at a pinned SHA if needed.
- **`FactProgram` precision on real repos:** On `devenv` (Go + TypeScript), how accurate are `FactProgram`'s call/import edges before adding custom receiver/path-alias resolvers (+500–1,500 LOC swing)?
- **Binary size strategy:** Embed a core subset via `grammar_subset_<lang>` (exact 10-language blob sum pending verification at a pinned commit) vs zero-embed `grammar_blobs_external` lazy loading (+~300 LOC distribution/cache logic)?
- **Worktree storage model:** Per-worktree `graph.sqlite` vs clone-shared git-blob-hash parse cache (+~250–400 LOC) to minimize Windows AV file touches across pooled worktrees?
- **Windows AV baseline (`performance.md`):** Measured file-touch count and wall-clock latency for cold build, on-demand incremental update, and query under Windows Defender.

### Rejected Alternatives

- None formally settled yet (awaiting owner confirmation on whiteboard `(01)`).
