---
title: "code-review-graph 포크·Go 네이티브 포팅·리뷰/탐색 ROI 리서치"
related:
  261225-epic-optimistic-layered-treesitter-symbol-grep: derived implementation epic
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

## Prior Art Audit: `cargo-brief` and `cargo-debrief`

### `cargo-brief` (LSP-backed Rust API/symbol CLI)

Operational lessons (rejecting LSP-as-default):

- LSP `initialize` does not mean ready: it needs `workDoneProgress` completion plus a 5 s settle window (`src/lsp/daemon.rs:284-289`) with a 10 s fallback.
- Canonical-root keying spawns 1 daemon + 1 LSP + 1 recursive watcher per worktree.
- The daemon is single-threaded behind `flock` with no cancellation.
- `blast-radius` BFS is unbounded (`src/lsp/query.rs:547-634`).
- macOS sandboxes blocked Unix sockets and `$TMPDIR`, forcing FIFO + `flock` with stale-byte/EINTR races.

LLM output-formatting lessons (adopted in the `fs.grep` format below):

- Doc comments are 84% of lines on `tokio`: `1,123 -> 183` lines with `--no-docs`.
- Boilerplate collapse: `120 -> 8 + ~18` lines on `bytes`.
- Raw Tree-sitter S-expressions failed agents (`260323-feat-code-subcommand`).
- Leaf-name matching beats full-path glob anchoring (`Camera*`: 0 vs 24 hits).
- `@file` header grouping (`src/code.rs:713-748`); `-::member` continuation (`src/search.rs:684-699, 1235-1273`); compact `;` / `{ .. }` signatures (`src/render.rs:1397-1564`); complete `header_total` counts and `// TIP:` hints (`src/search.rs:288-302, 399-430, 706-713`).

### `cargo-debrief` (`master @ 5556581`)

- Vector-only semantic RAG: `tree-sitter 0.26` Rust/C++ chunker + `nomic-embed-text-v1.5` + in-memory `hnsw_rs`. No LSP, SQLite, BM25, or call graph.
- C/C++ chunker blind spots (`src/chunker/cpp.rs`): skips `#if`/`#ifdef`; sees macro-generated declarations only as `preproc_call`; misses `enum_specifier`, prototypes, `typedef`, `using`, `extern "C" {}`; `template_argument_list` is a `next_sibling`; `has_error()`/`ERROR` is unchecked and silently yields partial trees.
- `.git.is_dir()` trap breaks worktrees and submodules (`.git` is a file there).
- `git status --porcelain` without `-z -uall` misses files inside new untracked subdirectories and special filenames.
- Per-root incremental `git diff` + dirty SHA-256 cut 7+ min C++ rebuilds.
- Transitive dependency pre-indexing exploded to 354 packages / ~207K chunks / ~24 h CPU.
- Neural embedding cost: ~14-18 chunks/s (`wgpu`), ~5.3-5.5 chunks/s (`ort-cpu`), 26 GB OOM when unbatched, ~110 MB per 26K chunks, and a `burn` `seq>=512` NaN -> `DistCosine` 1.0 saturation bug.

---

## Go-Native Optimistic Layered Tree-sitter + SQLite Spike (`(01)=b`)

Source: scratchpad spike report `ts-spike/results/REPORT.md` (2026-12-24, Apple M3 Max, 16 cores, 128 GiB). Scratchpad only; devenv was read through `git --no-optional-locks` (`ls-tree`, `cat-file --batch`, `status`, `grep`) plus 70 direct reads of untracked files.

### Toolchain and binary size (`CGO_ENABLED=0`, `-trimpath`)

- go1.26.2 darwin/arm64, git 2.50.1, `gotreesitter v0.59.0`, `modernc.org/sqlite v1.30.2` (SQLite 3.46.0, FTS5). 35 transitive modules, 61 non-std packages linked.

| Binary | Size |
|---|---|
| baseline: Go + modernc sqlite only | 8.56 MB |
| + gotreesitter default (all grammars), darwin/arm64 | 40.08 MB |
| + `-tags grammar_set_core`, darwin/arm64 | 33.10 MB |
| core, `windows/amd64` (`PE32+ executable (console) x86-64`) | 33.93 MB |
| default, `windows/amd64` | 40.83 MB |

- Core grammar set adds ~24.5 MB; `cpp` alone is a 10.8 MB blob (load 40.6 ms). Core set loads go, js, ts, tsx, c, cpp, rust, python, java.
- First parse in a fresh process costs ~87 ms for a 150-byte `.cpp` (lazy grammar init): a daemon pays once, a per-query CLI every call.
- `FactProgram` returns **0 defs for C, C++ and Rust** (Tagger works via inferred tags queries but reported 1 def on a 3-declaration C++ sample). C/C++ therefore needs a custom extractor (built in the spike as `spike/extractc.go`).
- Windows was cross-compiled only, never executed.

### Cold / warm / second-worktree metrics (extract-v2, 16 workers)

| | rocksdb | imgui | devenv |
|---|---|---|---|
| supported / tracked files | 1435 / 2371 | 96 / 300 | 11032 / 16950 |
| LoC | 1,036,700 | 107,136 | 3,310,201 |
| cold total | 1862 ms | 506 ms | 7650 ms |
| peak RSS cold | 704 MB | 281 MB | 790 MB |
| symbol rows | 61,077 | 5,483 | 361,033 |
| DB size | 28.9 MB | 2.6 MB | 121.2 MB |
| warm no-op total | 292 ms (git status 206) | 115 ms | 363 ms |
| working-tree file opens | 0 | 0 | 70 (dirty untracked only) |

- devenv SQLite write is 68% of cold time (5194 ms), driven by FTS5 trigram maintenance and 361k rows, of which **156,457 are JS `property/t2` rows** from `pair-alias` / `member-assign` heuristics, many from vendored/minified assets (`katex.min.js`, `xterm.js`, generated `.mjs`); no vendor exclusion was applied.
- Clean tracked files come from `git ls-tree -r HEAD` + one `git cat-file --batch` stream (rocksdb: 0 opens vs 1435 for a naive walk).
- **Worktree #2 (rocksdb)**: `.git` is a regular file; `--git-common-dir` identical to the main worktree. Attach = **397 ms** (103 MB RSS), **1430/1430 (100%) clean blobs reused**, 0 re-parses, 0 working-tree opens for clean files, 7 dirty files re-parsed (838 dirty syms). `git status --porcelain=v1 -z -uall` listed untracked `new_a.cc`/`new_b.cc` individually. Dirty overlay isolation verified (4 probe symbols resolve in wt2 with `source=dirty`, 0 hits in main). Incremental (1 file modified): 398/329/306 ms; floor ~300 ms = `git status` ~130-150 ms + whole-file re-parse ~120 ms (no tree edit reuse, no watcher). devenv second worktree was not created.

### Parse health (`has_error` files)

| language | has_error files |
|---|---|
| devenv Go | 0.01% (1/7804) |
| devenv TS | 0.09% (1/1151) |
| devenv JS | 3.1% (64/2072; mostly build-time-concatenated IIFE fragments, not parser bugs) |
| rocksdb C++ | 17.5% (250/1430) |
| imgui C++ | 67.4% (64/95) |

- Dominant C++ error causes: `PRIu64` format macros, attribute/statement-like macros, `IMGUI_API`-style export macros swallowing declarations.
- Macro parse shapes: `struct IMGUI_API ImDrawList {}` misparses cleanly as a function; `IMGUI_API bool Begin(...)` becomes a declaration containing `ERROR(bool)`; `TEST_F(A,B){}` becomes a function named `TEST_F`; `DEFINE_bool(...)` becomes a call expression.
- `imgui.cpp` (18,918 lines, 1.0 MB) parses in 115-119 ms; Q10 recall over 532 regex-found `ImGui::X(` definitions: **532/532 name, 529/532 exact line** (3 shifted by macro lines without semicolon). All 529 are Tier 2 because the whole file sits inside `#ifndef IMGUI_DISABLE`.

### Three-tier recall and latency (17 grounded point queries)

- Ground truth in Tier-1 top-5: **8/17** (3/11 C/C++, 5/6 Go/TS/JS).
- In Tier-1 ∪ Tier-2 top-5: **15/17**. With Tier 3 (`git grep` text fallback): **17/17**.
- Raw `grep -w` returns 1-4312 hits per query, median **310**.
- **0 silent 0-result traps**: every empty Tier-1 result emitted the `0 confirmed AST matches … +N possible candidates, +M simple string matches` notice plus `has_error` counts.
- Tier 2 rescued 7 of 8 C/C++ Tier-1 misses; unrescued: Q7 header `IMGUI_API bool Begin(...)` (no symbol at all in a 630-ERROR file) and Q5b `DEFINE_int64(num,…)` (Tier 3 only). Q15 `BoardScroll.pin` is Tier-1 rank 10 (qualified name is just `pin`; needs IIFE-return/global-alias binding).
- v2 SQL latency: **0.1-14.7 ms** (Tier 1 + Tier 2). Tier 3 `git grep`: 25-80 ms on C++ repos, 410-590 ms on devenv. Whole 17-case bench: 12.25 s (v2) vs 209.28 s (v1).
- Caveat: 1-2 ground-truth lines per query, 17 queries; not a statistical recall estimate.

### Defects found and fixed

1. **FTS5 join order**: `s.rowid IN (SELECT rowid FROM sym_fts …)` drove the join from `worktree_files`; Tier 1 for `pin` took 11,979 ms (Q12 4,749 ms). Forcing FTS-first `CROSS JOIN` -> **7.9 ms** with the same 741 hits.
2. **`reference_declarator`**: tree-sitter-cpp gives it no `declarator` field, so every `T& f()` definition was dropped. Fix: rocksdb **+1,363 symbols** (59,714 -> 61,077); imgui.cpp exact-line recall 523 -> 529 of 532. Parser version bumped to `gotreesitter@v0.59.0+extract-v2` and content-addressed re-index worked.
3. **File-wrapping guard counterfactual**: imgui wraps whole files in `#ifndef IMGUI_DISABLE`, so only 338 Tier-1 symbols vs 5,145 Tier-2. 1,626 Tier-2 rows have that guard as sole reason and 316 more add only a specifier/prototype tag: **+1,942 would be Tier 1** under a "file-wrapping config guard (>~90% of file)" exemption. rocksdb: `preproc` is the largest Tier-2 reason (14,852).

### Honest limitations

- No devenv second worktree; DB tested per-repo, not as one cross-repo global file (schema keyed by `common_dir` + `worktree_id`).
- Incremental refresh re-parses the whole file and re-runs `git status` each time (no watcher, no tree edit reuse).
- No vendored/minified exclusion applied; single machine (M3 Max); Windows never executed.
- `grammar_subset` probe output was not saved (unverified); metric glitches (`slowest_files[].bytes`, `cache_hit_rate`) do not affect conclusions.

---

## Agreed Special `fs.grep` Schema & Output Format Spec (`(07)=a`, `(23)=a`)

### Additive typed `fs.grep` parameters (T0, zero URL micro-language)

- `symbol_kind?: "any" | "function" | "method" | "type" | "variable" | "macro"` (or array of those)
- optional `match_in?: "name" | "signature" | "comment" | "all"` (defaults to `"name"` when `symbol_kind` is set)
- Default `limit: 20` in `symbol_kind` mode (vs `100` in raw text grep)

### `text` output format (default even in `ws/do`)

Compact language-agnostic YAML frontmatter (`--- ... ---`, immune to 4 KiB tail truncation) + `@relative/path` grouping + 1-based `start-end` line spans (feeding 2-stage `fs.read(path, start_line, end_line)`) + `-::member` suffix continuation + body-elided signatures without doc bloat + language-neutral `[meta]` tags.

```text
---
query: "CompactRange"
symbol_kind: [function, method]
counts: {confirmed: 49, exact: 12, candidates: 33, text: 1163}
showing: "1..4 (confirmed)"
next_offset: 4
tip: "fs.read(path, start, end) for body; drop symbol_kind for raw text"
---
@db/db_impl/db_impl_compaction_flush.cc
  1211-1268  Status DBImpl::CompactRange(const CompactRangeOptions& options, ColumnFamilyHandle* cf, ...);
  1270-1312  -::CompactRange(const CompactRangeOptions& options, const Slice* begin, const Slice* end);
@include/rocksdb/db.h
  2146-2150  virtual Status DB::CompactRange(const CompactRangeOptions& options, ...) = 0;  [decl 5L doc:14L]
@db/db_impl/db_impl.h
   698-702   Status DBImpl::CompactRange(...) override;  [decl 5L]
```

```text
---
query: "ImRect"
symbol_kind: [type]
counts: {confirmed: 0, candidates: 9, text: 383}
showing: "1..2 (candidates)"
parse_errors: {files: 64, total: 1978, note: "export/preproc macros"}
tip: 'fs.read("imgui_internal.h", 630, 668); symbol_kind=["method"] pattern="ImRect"'
---
@imgui_internal.h
   630-668   struct ImRect { .. }  [macro-type 39L doc:2L +18 methods]
   670-671   -::Contains(const ImVec2& p) const;  [parent-ctx]
```

### `format: "json"` interned tabular schema

~83 B/row, -65% vs ~237 B/row object-per-symbol, vs ~81 B/row pure columnar:

```json
{
  "counts": { "confirmed": 49, "exact": 12, "candidates": 33, "text": 1163 },
  "files": ["db/db_impl/db_impl_compaction_flush.cc", "include/rocksdb/db.h"],
  "cols": ["fi", "s", "e", "k", "t", "qname", "sig"],
  "rows": [
    [0, 1211, 1268, "method", 1, "DBImpl::CompactRange", "Status DBImpl::CompactRange(...)"],
    [1, 2146, 2150, "method", 1, "DB::CompactRange", "virtual Status DB::CompactRange(...) = 0"]
  ],
  "meta": { "1": { "decl": true, "doc_lines": 14 } },
  "next_offset": 2,
  "notes": []
}
```

---

### Verified Packaging Evidence: Release-Stripped Deltas and External Grammar Blobs

Measured darwin/arm64, `CGO_ENABLED=0`, `odvcencio/gotreesitter v0.59.0`, with `-ldflags="-s -w"` matching `agents-plugin-tool/scripts/build-release-assets.sh:9,56-60`.

- `agents-plugin-tool/go.mod:19` already depends on `modernc.org/sqlite v1.30.2`, so SQLite adds 0 MiB incremental cost to `ws-mcp` (sqlite-only baseline: 5.67 MiB stripped / 8.56 MiB unstripped).
- The earlier +24.5 MiB spike delta was unstripped (`-trimpath` without `-s -w`) and embedded Core100 (100 languages, not 9).

| Build mode (over sqlite-only, `-s -w`) | Stripped size | Delta | Unstripped |
|---|---|---|---|
| `grammar_set_core` (Core100, 8.69 MiB blobs embedded) | 25.54 MiB | +19.87 MiB | 33.10 MiB |
| default (all 206, 15.59 MiB blobs embedded) | 32.50 MiB | +26.83 MiB | 40.08 MiB |
| `grammar_blobs_external` (206 registered, 0 embedded) | 16.78 MiB | +11.11 MiB | 24.35 MiB |
| `grammar_blobs_external` + `grammar_subset` (9 core, 0 embedded) | 13.16 MiB | +7.49 MiB | 19.51 MiB |
| `grammar_subset` (9 core, 0.99 MiB blobs embedded) | 14.16 MiB | +8.49 MiB | 20.50 MiB |

External `.bin` blob pack sizes (already gzip+gob compressed inside `GTSBLOB`/`GTSVER1` envelopes):

| Pack | Raw | tar.gz |
|---|---|---|
| 9 core (go, typescript, tsx, javascript, c, cpp, rust, python, java) | 0.99 MiB | 0.90 MiB |
| Core100 (100 languages) | 8.69 MiB | 7.52 MiB |
| All 206 languages | 15.59 MiB | 13.54 MiB |

Verified external-blob and managed-asset facts:

- Self-hosted immutable GitHub Release asset precedent: `kang-sw/werkschaft` tag `companion-assets-v1` (`agents-plugin-tool/internal/wsdashboard/companion_pack_official_test.go:19-50`; marketplace embedded SHA-256 at `companion_pack_source_routes.go:29`). It is never attached to every `ws-mcp` release, which preserves the `ws-canary.yml:498` 33-asset guard.
- Reference managed downloader: `agents-plugin-tool/internal/wscomputeruse/install.go` (embedded SHA-256 table `embeddedDigests:22-26`, HTTPS-only + redirect validation, streaming SHA-256 to staging + atomic `publishVerified` rename, cache-hit re-hash with zero network calls, optional HTTPS mirror URL and local-path airgap override per `ai-docs/manuals/gotto-hando-windows.md:15-37`).
- Runtime trap: `grammars.XLanguage()` panics on a missing/corrupt blob AND poisons its `sync.Once` cache (`grammars/runtime/embedded_loader.go:270-285`). Use the errors-as-values `grammarruntime.LoadLanguage(name, data)` (`:227`) or `RegisterCatalog` after verifying the local SHA-256, so `ws-mcp` starts with zero blocking and degrades to Tier 3 while downloading or offline.
- Blob format and Go external scanners are tightly coupled to the pinned `go.mod` gotreesitter version (`BlobRuntimeVersion = 2`, `language_blob_version_header.go:22`); the grammar pack tag MUST be version-pinned (e.g. `grammar-assets-gotreesitter-v0.59.0`) and never mutated in place.
- Lean-binary optimization for Slice 1: importing `grammars/runtime` directly (`blob_source.go:1-2`) without the aggregate `grammars` catalog drops `registry_builtin_gen`/linguist/highlight_queries/fact tables; Slice 1 should measure `grammars/runtime`-only + a curated scanner subset vs all-206 scanners.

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
- **`cargo-brief` prior art:** LSP readiness needs `workDoneProgress` + a 5 s settle window (`src/lsp/daemon.rs:284-289`) with a 10 s fallback; per-worktree daemon + LSP + recursive watcher; single-threaded `flock` without cancellation; unbounded `blast-radius` BFS (`src/lsp/query.rs:547-634`); macOS sandbox blocks Unix sockets/`$TMPDIR`. Formatting lessons: docs are 84% of `tokio` lines (`1,123 -> 183`), boilerplate collapse (`120 -> 8 + ~18`), raw S-expressions failed agents, leaf-name matching beats path anchoring (`Camera*` 0 vs 24), `@file` grouping, `-::member`, compact signatures, `header_total` counts and `// TIP:` hints.
- **`cargo-debrief` prior art (`master @ 5556581`):** vector-only RAG with C/C++ pre-preprocessor blind spots and unchecked `has_error()`; `.git.is_dir()` breaks worktrees/submodules; `git status --porcelain` without `-z -uall` misses untracked-subdir files; transitive dep indexing reached 354 packages / ~207K chunks / ~24 h CPU; neural embeddings cost 14-18 chunks/s (`wgpu`) / 5.3-5.5 (`ort-cpu`), 26 GB OOM unbatched, `burn` `seq>=512` NaN bug.
- **`(01)=b` spike (`gotreesitter v0.59.0` + `modernc.org/sqlite v1.30.2`):** pure-Go `CGO_ENABLED=0` build works (core grammar set: darwin 33.10 MB, `windows/amd64` PE32+ 33.93 MB; +24.5 MB over the 8.56 MB baseline; `cpp` blob alone 10.8 MB). `FactProgram` yields 0 defs for C/C++/Rust, so a custom extractor is required.
- **Spike cold/warm/WT2:** rocksdb 1.04M LoC cold 1862 ms / 704 MB RSS; devenv 3.31M LoC cold 7650 ms / 790 MB RSS; warm no-op 115-363 ms (mostly `git status`); WT2 attach 397 ms with 1430/1430 clean blob reuse, 0 re-parses and 0 working-tree opens for clean files; incremental floor ~300 ms.
- **Parse health:** `has_error` files Go 0.01%, TS 0.09%, JS 3.1%, rocksdb C++ 17.5%, imgui C++ 67.4%. Q10 `imgui.cpp`: 532/532 name recall, 529/532 exact-line.
- **Recall:** 17 grounded queries -> 8/17 Tier-1 top-5, 15/17 Tier-1 ∪ Tier-2, 17/17 with Tier 3, vs median 310 raw `grep -w` hits; 0 silent 0-result traps; v2 SQL latency 0.1-14.7 ms.
- **Defects fixed in-spike:** FTS5 join order 11,979 ms -> 7.9 ms via FTS-first `CROSS JOIN`; `reference_declarator` fix +1,363 rocksdb symbols; a file-wrapping `#ifndef IMGUI_DISABLE` guard exemption would promote +1,942 imgui symbols to Tier 1; 156,457 of devenv's 361,033 rows are JS vendor/property heuristics bloat.
- **Limitations:** no devenv second worktree, no cross-repo global DB test, no watcher/tree-edit reuse, no vendor exclusion, Windows cross-compiled only, 17-query ground truth is small.

### Confirmed Decisions

Owner-confirmed (whiteboard decision IDs):

- `(01)=b`: proceed with a bounded Go-native optimistic layered Tree-sitter + SQLite core (spike executed; results above) rather than dogfooding upstream CRG first.
- `(06)=a`: parser engine is `gotreesitter` (pure Go, `CGO_ENABLED=0`) with a custom extractor and mandatory three-tier degradation (Tier 1 confirmed AST, Tier 2 optimistic candidates, Tier 3 text fallback). Grammar delivery is superseded by `(24)=b`: external blobs with a one-time self-hosted download replace embedded `-tags grammar_set_core`.
- `(07)=a`: ship kind-filtered symbol search as additive typed `fs.grep` parameters (`symbol_kind`, `match_in`; Go/TS first, C/C++ as optimistic candidates behind it) with always-on degradation notices; central `blob_oid`-keyed multi-worktree DB adopted as validated.
- `(22)=a`: epic placement and board-level slicing as `261225-epic-optimistic-layered-treesitter-symbol-grep` linked to this research ticket.
- `(23)=a`: the `fs.grep` text/JSON output format specified above (YAML frontmatter + `@file` grouping + `start-end` spans + `-::member` continuation; interned tabular JSON).
- `(24)=b`: external gotreesitter grammar blobs (`-tags grammar_blobs_external`, 0 embedded `.bin` blobs in `ws-mcp`). Version-pinned immutable grammar packs live on our own `kang-sw/werkschaft` GitHub Release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`); the daemon downloads once over HTTPS with embedded SHA-256 verification and atomic staging rename into the machine-shared cache `<CacheBase>/grammars/gotreesitter-v<ver>/` (honoring `$WS_CACHE_HOME`), with an optional HTTPS mirror URL and local directory override for corporate/airgapped hosts. Blobs load via `grammarruntime.LoadLanguage(name, data)`; Tier 3 (`git grep`) with explicit `index_status` metadata covers downloading/offline. Supersedes embedding `grammar_set_core`.
- `(25)=ok`: central immutable `blob_oid` SQLite DB at `~/.cache/ws@<repo>/code-index.sqlite` (separate from `ext-cache.sqlite` and `indexer/index.db`; chosen over `.git/.wscache/`), cold-parse workers capped at `min(4, NumCPU)`.
- `(26)=ok`: epic stem/placement `todo/261225-epic-optimistic-layered-treesitter-symbol-grep`, this ticket promoted `idea/` -> `todo/`, T0 transparent compatibility (additive `fs.grep` args, additive regenerable index DB).

### Proposals

- *(Non-authoritative)* Later `code.outline` / `code.impact` tools layered on the same index once symbol grep proves out.
- *(Non-authoritative)* JS global-alias binding (IIFE return / `window.*` alias resolution) so `BoardScroll.pin` ranks top-5 instead of Tier-1 rank 10; deferred behind the Go/TS-first slices.
- *(Non-authoritative)* Optional opt-in LSP enrichment for users who explicitly want semantic precision, never as the default indexing path.

### Open Questions

`(24)`, `(25)`, `(26)` are resolved (see Confirmed Decisions). Remaining, to be scoped in Slice 1 child tickets:

- Compiled scanner allowlist: Core9 / curated ~15-20 languages vs Core100, and the measured size of a `grammars/runtime`-only import.
- Native Windows V3 execution timing: Defender file-op count and latency baseline per `ai-docs/manuals/performance.md` (spike was cross-compiled only).

### Rejected Alternatives

- Python `code-review-graph` fork / subprocess / MCP bundling (no Python runtime in Werkschaft, per-worktree unshared DBs, AV/process-spawn cost).
- LSP-as-default per-worktree indexing (`cargo-brief` readiness, daemon-per-worktree, `flock` and sandbox problems).
- URL query micro-language inside `kind`.
- Hard `explore` gating on `fs.read`.
- Object-per-symbol JSON (~237 B/row vs ~83 B/row interned tabular).
- Language-specific `//` / `#` text headers (YAML frontmatter is language-agnostic).
- Neural embeddings / HNSW in the core index (`cargo-debrief` cost and failure modes).
- Embedding Core100 (+8.69 MiB) or all-206 (+15.59 MiB) `.bin` blobs into every `ws-mcp` binary; third-party external download URLs; panicking `grammars.XLanguage()` in external-blob mode.
