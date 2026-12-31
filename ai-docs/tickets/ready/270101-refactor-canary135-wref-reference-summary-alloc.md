---
title: "Canary #135 Track B #3 — wswhiteboard NewReferenceLookup·referenceSummary 중복 요약 할당 제거 (T0)"
related:
  261231-refactor-canary135-render-wref-cache-and-region-split: "sibling Track A #2; preserve wref source-plan cache and reference dependency invariants"
  270101-refactor-canary135-wsmailbox-clone-write-roots: "parallel Track B #1"
  270101-refactor-canary135-wb-snapshot-premarshal-alloc: "parallel Track B #2"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cc44e6918df92fa6
sage-review-completeness-reviewed: cc44e6918df92fa6
promoted: 2027-01-01
---

# Canary #135 Track B #3: Eliminate Redundant wswhiteboard NewReferenceLookup and referenceSummary Allocations (T0)

## Background

The profile figures below are lead-supplied offline measurement evidence from the Canary #138 caller-edge audit by explorer `id:professedsuperjetrunnyworsening`, confirmed on 2027-01-01. Promotion does not inspect a profile artifact or the live daemon.

In Home Mac Canary `#138` (`+10m` post-reload baseline on `develop @ 193996d7fb63`, PID `78763`, `05:41:45 KST`, total `131.70` decimal GB `alloc_space`), offline caller-edge `pprof` peeks identified `wswhiteboard.NewReferenceLookup` as the largest whiteboard allocation hotspot at **`12,999,849,292 B`** (`12.11 GiB` / `13.00` decimal GB, **`9.87%` of all daemon allocations**):

- **Measured incoming callers:** `wswhiteboard.queryItems` (`5.29 GB` / `40.70%`, `agents-plugin-tool/internal/wswhiteboard/query.go:219,225`), `wswhiteboard.queryDiscovery` (`3.08 GB` / `23.67%`, `query_entries.go:359,365`), `wswhiteboard.projectState` (`2.51 GB` / `19.30%`, `projection.go:261,274-275`), and `wswhiteboard.buildBoardDisplayWithFacts` (`2.12 GB` / `16.33%`, `board_db_display.go:157-158,214-215`).
- **Measured outgoing sink:** **`wswhiteboard.referenceSummary` accounts for `12,206,484,120 B` (`93.90%`)** of `NewReferenceLookup`.
- **Root cause verified in source:**
  1. `referenceSummary` (`agents-plugin-tool/internal/wswhiteboard/wref.go:42-46`) runs `PlainHTML` -> `strings.Fields` -> `strings.Join`; for tag/entity-bearing text the plain projection invokes `protectCode` and HTML fragment parsing (`sanitize.go:601-623,677-681`) over the entire input and only afterward truncates to 480 runes plus an ellipsis when needed — on every retained entry in every `NewReferenceLookup` construction (`wref.go:110-179`).
  2. `projectState` (`projection.go:274-279`) constructs a full `NewReferenceLookup` and then deletes all `e` references; `buildBoardDisplayWithFacts` (`board_db_display.go:206-218`) constructs a full-history lookup and copies only non-`e` references. Both compute entry summaries before omitting entry references.
  3. `queryItems` and `queryDiscovery` eagerly summarize every retained entry across the board on each query call even when only a small subset of targets is referenced or returned.

### Grounded Source Facts

Grounded on this ticket branch at `9c3221faa3fa`; production sources match its `develop @ 3461cbec89ba` base. Paths below are relative to `agents-plugin-tool/internal/wswhiteboard/` unless fully qualified.

- Evidence: `wref.go#L42-L47,#L110-L179`: `referenceSummary` normalizes `PlainHTML` output before rune truncation; `NewReferenceLookup` builds item, topic, entry, panel, and topic-local named-panel references across retained history.
- Evidence: `sanitize.go#L601-L623,#L677-L681`: `PlainHTML` first prepares references/actions; text containing neither `<` nor `&` bypasses fragment parsing and `protectCode`. The fragment path parses protected source; this is conditional plain-text projection rather than unconditional HTML sanitization.
- Evidence: `projection.go#L261-L279`; `board_db_display.go#L157-L158,#L206-L218`: projection builds then deletes entry references; display builds and copies only non-entry references from the full-history lookup.
- Evidence: `query.go#L219-L225`, `query_entries.go#L359-L365`, `query.go#L81-L88`, `query_cap.go#L29-L44,#L201-L223`: both query paths eagerly construct the map; the result retains a private `ReferenceLookup` for later formatted output.
- Evidence: `wref_plan.go#L1-L179`; `projection_reference_scan.go#L46-L91`: the existing plan cache owns unresolved authored tokens under byte/entry/source bounds, and dependency-key lookup omits summaries. `newTextReferenceLookup` at `wref.go#L51-L105` is an existing label-only builder.
- Evidence: `wref_test.go#L192-L233`; `query_entries_test.go#L316`; `projection_test.go#L109-L213`; `board_db_display_test.go#L119-L184,#L492-L539`: existing reference summary, query projection, differential projection and display benchmark fixtures. They are reference material; new coverage belongs in dedicated files per (10924).
- Relations: `261231-refactor-canary135-render-wref-cache-and-region-split` resolves locally to `.done/` with a Phase 1 Result. Track B #1 and #2 are absent from this older checkout's ticket inventory, but the lead confirmed both `ready/` on 2027-01-01; their ready bodies are available at `fa79b5527745931f65bd21fd4b728c640c62b7d7:ai-docs/tickets/ready/270101-refactor-canary135-wsmailbox-clone-write-roots.md` and `49c1e72188409b1ff174f09fe97d12bc88023822:ai-docs/tickets/ready/270101-refactor-canary135-wb-snapshot-premarshal-alloc.md`. They are independent siblings, with no hard prerequisite or landing-order edge.
- Relations: `270101-feat-wb-topic-nav-bottom-anchor` resolves locally to `ready/`; its Phase 1 names frontend navigation and fixtures. This ticket's production and new dedicated test files are disjoint from its named edits and from Track B #1/#2.

## Decisions

- **Track B #3 scope (settled autonomously as low-risk strict-T0 optimization under active rubber-stamp ON on WB topic `home-canary-135-alloc-rss-creep-261231`, panel `p903`):** Deliver three coordinated pure-Go `internal/wswhiteboard` optimizations in one strict-T0 refactor:
  1. **Bounded exact-source memoization of pure `referenceSummary`:** Add a strictly bounded internal cache (`wswhiteboard/wref.go:42-46` plus a dedicated internal cache file) memoizing pure `referenceSummary(src)` output keyed by exact input string. Charge retained source bytes + result bytes + metadata against explicit byte and entry caps (`ai-docs/manuals/performance.md`), bypass oversized inputs without retaining them, and preserve exact `PlainHTML`/`protectCode`/`strings.Fields`/`strings.Join`/480-rune output byte-for-byte.
  2. **Non-entry lookup builder for `projectState` and `buildBoardDisplayWithFacts`:** Replace the construct-all-then-filter-`e`-references patterns at `projection.go:274-279` and `board_db_display.go:206-218` with a non-entry builder that avoids entry-only summaries and superseded panel-version summaries, while preserving full-history panel alias resolution and latest-summary behavior identically; see (10926).
  3. **Label-only query reference lookup in `queryItems` and `queryDiscovery`:** Replace eager summary-bearing lookup construction at `query.go:225` and `query_entries.go:365` with existing `newTextReferenceLookup` per (10925). Current query formatters consume only labels, so no query-target summaries are needed. Preserve exact returned text, reference labels, anchors, output status, and missing/deleted target semantics.
- **Compatibility Tier (`release-compatibility.md`):** **T0 transparent** against `v0.57.1` (`60208b08d968`). Pure Go internal optimization in `internal/wswhiteboard/`; zero wire JSON, rendered HTML, `bj1`/board revision, ETag, MCP tool/schema, or on-disk store changes.
- **Rejected / Explicitly Deferred:**
  - *Pre-truncating raw Markdown/HTML before `PlainHTML`/`protectCode`*: rejected because raw pre-truncation corrupts fenced code, math, literal spans, and HTML tag boundaries.
  - *Unbounded cache, entry-count-only cache, board-wide revision substitution, or sharing caller-specific protected-parser plans*: rejected (`performance.md` requires bytes+entry caps; Track A #2 requires per-target live resolution).
  - *`wsmailbox.applyReply` outer `Entries` `maps.Clone` (`8.06 GB`)*: deferred until after Track B #1 lands and upstream `(*state).apply` replay-vs-live split is measured (direct `wsmailbox` file overlap + unsafe to mutate shared COW maps in place).
  - *`wsdashboard.renderSessionRegionsWithEntryPlan` (`6.13 GB`)*: deferred until Canary `#139` steady-state verification.

- **(10924) Technical file-boundary clarification (confirmed by lead 2027-01-01):** Put all new unit, parity, concurrency and allocation/benchmark coverage in dedicated new `internal/wswhiteboard/` test files, such as `wref_summary_alloc_test.go`. Keep Track B #2 files `wref_board_test.go` and `render_cache_bench_test.go` unchanged. This applies the already-confirmed zero-file-overlap boundary; existing tests may be run and their fixtures inspected.

- **(10925) Technical query clarification (auto-confirmed from design review autonomous issue):** Use the existing label-only `newTextReferenceLookup` for `queryItems` and `queryDiscovery`, keeping `ReferenceLookup` a plain map. This refines the query-only implementation alternative in Decision 3: its current formatters emit `ref.Label`, not `Summary` or non-item reference `Status` (`query_cap.go#L29-L44,#L82-L103,#L201-L223`, `query_entries.go#L523-L534`, `wref.go#L525-L526`). Preserve exact formatted query text and raw direct payloads with differential tests. Public/display lookups retain their full summaries and statuses. Rejected: introducing a lazy lookup type or computing demanded summaries for query consumers that never read them.
- **(10926) Technical non-entry clarification (auto-confirmed from design review autonomous issue):** For non-entry projection/display references, traverse full history to retain final topic recap/fallback and the final nonempty panel name, then summarize only the final entry for each topic-local PanelID needed by the surviving panel/alias records. Preserve existing traversal overwrite semantics and exact surviving reference values. In the internal `buildBoardDisplayWithFacts` call that consumes only `projectState(...).topics` (`board_db_display.go#L157-L162`), skip constructing the discarded reference map; normal `ProjectState` consumers keep their existing reference contract. Rejected: merely dropping e rows while still summarizing every old panel version, or changing public projection behavior.
- **(10927) Technical measurement clarification (auto-confirmed from design review autonomous issue):** Choose and document explicit memo caps against the summary source working set left after (10925)/(10926). Benchmark both repeated working sets and a source count exceeding the entry cap, with cache diagnostics and residual key-concatenation allocations reported. Rejected: copying the parse-plan cache entry count without measuring the remaining summary source set or claiming hit savings from a cache-thrashing fixture.
- **(10928) Technical cache observability and ownership clarification (auto-confirmed from design review autonomous issue):** Expose internal hit, miss, eviction, skipped, retained-byte and entry counters for deterministic bounds tests and benchmarks, following `referencePlanCacheStats`. Oversize/disabled-budget bypass computes the exact uncached result. Own/compact retained source and result strings so a small string cannot retain a larger caller backing allocation, and include that storage plus metadata in the byte charge. Rejected: silent unmeasured bypass/eviction or retained substrings whose backing storage exceeds the charged cost.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Binding manuals: `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`.
- Preserve all Track A #2 (`261231-refactor-canary135-render-wref-cache-and-region-split`) invariants: `wref_plan.go` live target resolution, `projection_reference_scan.go` dependency keys (which intentionally avoid summaries), exact code/math/literal boundaries, summaries/labels/anchors/status, target creation/deletion/moves, and per-target invalidation.
- Pure Go `agents-plugin-tool/internal/wswhiteboard/` scope only; **do NOT touch** `wswhiteboard/render_topics.go`, `wswhiteboard/board_projection.go`, `internal/wsdashboard/`, `internal/wsmailbox/`, `internal/mcp/`, or any frontend JS/TS/CSS assets (zero overlap with Track B #1, Track B #2, and `270101-feat-wb-topic-nav-bottom-anchor`).
- New tests and benchmarks use dedicated files per (10924); do not modify `wref_board_test.go` or `render_cache_bench_test.go`, which belong to Track B #2.
- Bounded cache must be safe under concurrent goroutines (zero data races), own retained source/result storage, charge it plus entry overhead against explicit byte and entry caps, evict deterministically without unbounded growth, and bypass oversized/disabled-budget inputs through exact uncached computation with internal diagnostics per (10927)/(10928).
- Keep query lookups label-only and map-based per (10925). Non-entry builders preserve final panel/alias values from full history; the internal display-only projection path may omit its discarded references while normal projection contracts remain unchanged per (10926).
- Follow `rule.unified-test-wait-criteria` (`testing.md`) and `policy.worker-race-test-scope` (targeted `-race -run`, not mega-package `-race`).

## Prior Decisions

- 6f99d236acfb (2027-01-01, commit): "Cache unresolved authored plans rather than live target values so board changes still invalidate only referenced destinations." — bearing: constrains
- ec84e0e22c8e (2026-12-26, commit): "The stored TopicDoc.Recap is now the authored topic recap, so every head-summary consumer reads Recap first and falls back to LatestSummary only when Recap is empty." — bearing: constrains
- 73b43fe2d1ac (2026-12-23, commit): "uncommitted work/subset states always derive facts from their actual argument." — bearing: constrains
- 522f517ad328 (2026-12-12, commit): "use label-only newTextReferenceLookup (no PlainHTML summaries)" — bearing: supports
- 51b3c19e1cab (2026-12-02, commit): "authored/stored reference bytes, existing targets and state schemas remain unchanged; topic+panel resolves through a topic-local name index to the existing PanelID." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names agents-plugin-tool/internal/wswhiteboard/wref.go, projection.go, board_db_display.go, query.go, query_entries.go and a dedicated internal cache file. |
| scope.surface | internal | Decisions restrict changes to Go internals in wswhiteboard and preserve existing public output, wire and store contracts; query.go#L81-L88 retains a private references map. |
| scope.new_public_symbol | no | Decisions specifies internal memoization and a lookup builder/option; no public API addition is required. |
| scope.new_type_contract | yes | Phase 1 adds a bounded concurrent memo and a final-panel non-entry construction contract; existing immutable ReferenceLookup remains a plain map at wref.go#L32-L34, per (10925). |
| scope.test_surface | new-files | Lead-confirmed (10924) requires dedicated new unit/parity/concurrency/benchmark files such as wref_summary_alloc_test.go; existing test files remain reference material. |
| complexity.reuse_points | confirmed | wref.go#L42-L105 referenceSummary and newTextReferenceLookup; wref_plan.go#L108-L179 bounded cache accounting/eviction; projection_reference_scan.go#L46-L91 key-only lookup. |
| complexity.side_effect_risk | moderate | Phase 1 introduces shared concurrent cache state and replaces snapshot construction in four caller paths; Decisions requires race safety and immutable caller-visible values. |
| risk.correctness | high | wref.go#L140-L179 gives stored recap precedence, full-history aliases and last-entry panel summaries; projection.go#L274-L279 and board_db_display.go#L206-L218 omit entry references only after construction. |
| risk.fit | moderate | query.go#L81-L88 stores a concrete ReferenceLookup map used later by query_cap.go#L29-L44,#L201-L223; the label-only builder supplies their keys/labels without target summaries per (10925). |
| risk.test | moderate | Phase 1 requires new bounded-cache, differential output and concurrent tests plus matched allocation benchmarks; existing projection_test.go and board_db_display_test.go supply reference fixtures. |
| risk.security_or_contract | moderate | T0 forbids HTML/wire/store changes; sanitize.go#L601-L623 and wref_plan.go#L1-L36 define existing text projection and parser/target separation that must remain exact. |

## Phases

### Phase 1: Bounded referenceSummary memoization, non-entry projection/display lookup, and label-only query references

Implement the bounded `referenceSummary` cache (`wswhiteboard/wref.go` + internal cache file), the non-entry lookup builder used by `projection.go` and `board_db_display.go`, and label-only reference lookup for `query.go` and `query_entries.go` per (10925), keeping all caller-visible outputs byte-identical. Apply final-panel-only summary computation and skip the discarded internal display projection reference map per (10926), without altering normal projection references.

**Verification boundary:**
- Run from `agents-plugin-tool/`: `go test ./internal/wswhiteboard/...`. Package tests and benchmarks use local non-exclusive `ws/exec.locked`, with isolated fixture state and preserved Go caches per `testing.md`.
- New test and benchmark cases go in dedicated files per (10924); run existing suites without editing Track B #2 fixtures.
- Add focused parity, boundary, and concurrency tests covering:
  1. Exact byte-for-byte parity between memoized `referenceSummary` and uncached reference computation across Markdown code fences, math/literal spans, HTML fragments, inline `<ws:wref>` tags, multi-byte Unicode truncation to 480 runes plus ellipsis, empty/whitespace inputs, and oversized inputs bypassing the cache without corrupting cached entries.
  2. Strict byte-budget + entry-count eviction verification using internal hit/miss/eviction/skipped/byte/entry counters per (10928), confirming retained bytes never exceed cap, oversized and disabled-budget inputs compute uncached without retention, and owned strings do not pin larger caller backing storage.
  3. Exact output parity for `projectState` and `buildBoardDisplayWithFacts` (including old/new versions of the same panel, renamed aliases, topic recap precedence, final panel summaries, and absence of `e` references). Prove (10926) skips discarded reference construction only on the internal topic-only display call and keeps selected topic data unchanged. For `queryItems` / `queryDiscovery`, compare formatted output against the former full lookup across cross-topic references, missing/deleted targets, unchanged text/labels/anchors/output status and raw direct payloads; query target-summary computation is zero per (10925).
  4. Targeted `-race` tests exercising concurrent `referenceSummary` cache reads/evictions and concurrent `NewReferenceLookup` / `queryItems` / `queryDiscovery` / `projectState` calls.
- Add matched before/after benchmarks in the dedicated files, measuring `NewReferenceLookup` / `projectState` / `buildBoardDisplayWithFacts` / `queryItems` / `queryDiscovery` with multi-topic retained entry history and reporting B/op and allocs/op deltas directly. Run `go test ./internal/wswhiteboard -run '^$' -bench '^<new-summary-benchmarks>$' -benchmem`, replacing the placeholder with the exact new benchmark names. Per (10927), cover repeated working sets and more summary sources than the entry cap, document chosen caps/source counts, and report cache diagnostics plus residual concatenated-key allocation cost. Use identical fixtures/settings for baseline and final runs.
