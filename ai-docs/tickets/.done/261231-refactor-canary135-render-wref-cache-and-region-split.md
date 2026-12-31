---
title: "Canary #135 렌더 캐시 키 wref 재파싱·리전 재토큰화 제거 (T0)"
related:
  261231-refactor-canary135-backend-alloc-and-directory-churn: sibling Track A backend/index ticket from Canary #135 hotspot audit
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 288140074639ddf5
sage-review-completeness-reviewed: 288140074639ddf5
promoted: 2026-12-31
completed: 2027-01-01
---

# Eliminate Canary #135 Pre-Lookup wref Reparsing and Region Re-Tokenization Churn (T0)

## Background

Home Mac Canary #135 (2026-12-31, live `ws-mcp 0.57.3-dev @ 586462cd0c2f`) recorded `127+ GB` of `goldmark` (`60+ GB`) and `html.NewTokenizerFragment` (`50.58 GB`) allocations over 2h10m alongside `pageCache.refreshPage 590 ms` and `serveWebSocketWithFrame 580 ms` CPU per 10s sample. Read-only source inspection confirmed zero diff in the audited rendering Go sources between `586462cd0c2f` and this promotion branch across `wsdashboard` and `wswhiteboard` (the intervening quota-bar change touches `assets/usage.css` and `usage.test.js`) and isolated two concrete, non-breaking rendering churn defects:

1. **Full Markdown and HTML tokenization on cache HITs (`entry_cache` & `wswhiteboard` dependency keys):** Even when an entry's rendered HTML is already cached, `entryCacheKey` executes before cache lookup and calls `boardNavigationKey` -> `PrepareReferenceText` over `e.Text`, every log/panel effect, and recursive `UserBlocks`. `wswhiteboard/wref.go` fast-exits only when `<ws:wref` is absent; for any entry containing `<ws:wref`, it runs full Goldmark `docParser.Parse` across the entire source for code/math boundaries and constructs a fresh `xhtml.NewTokenizer` at each plausible raw-tag boundary encountered by that scan on **every elected session render**. The exact same pre-lookup `PrepareReferenceText` path runs in `wswhiteboard/board_node_keys.go` (before `reuseNode`) and legacy `wswhiteboard/render_topics.go`.
2. **Full-region assembly followed by HTML re-tokenization and unchanged streaming-reply reparsing:** Live-only SSE wakes reuse prior reads but not renders: `renderSessionRegionsWithAssets` executes complete region templates for applicable non-structured regions, hashes full strings, and then `entry_rows.go` tokenizes the entire assembled entries HTML (`html.NewTokenizer` + per-tag attribute maps) solely to split rows back out before subscriber region filtering. Separately, `pageview_conversation.go` calls `render.streaming` / `RenderText` for every current streaming reply segment on each view construction without skipping unchanged live text.

This ticket targets the reported rendering allocation and CPU churn while requiring byte-identical rendered HTML, `<ws:wref>` invalidation, and unchanged HTML trust rules. The Canary profile figures above are supplied audit evidence; this promotion does not reread the live daemon or its cache.

### Grounded Source Facts

- Evidence: `agents-plugin-tool/internal/wsdashboard/entry_cache.go#L50-L55,#L110-L121`; `conversation_board_navigation.go#L135-L146`: reference keys are evaluated before the cached HTML lookup.
- Evidence: `agents-plugin-tool/internal/wswhiteboard/wref.go#L357-L378,#L470-L508`: no-reference fast exit, Markdown parse, and raw-tag `xhtml.NewTokenizer` scanning; `board_node_keys.go#L25-L35`: reference-key dependency input.
- Evidence: `agents-plugin-tool/internal/wsdashboard/page_regions.go#L194-L241,#L244-L297`; `sse.go#L438-L458,#L489-L510`; `entry_rows.go#L10-L78`: elected renders assemble regions and split keyed rows; completed page renders already share those artifacts across subscribers.
- Evidence: `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go#L41-L74`; `agents-plugin-tool/internal/wswhiteboard/markdown_text.go#L66-L91`, `sanitize.go#L151-L155`: streaming escapes HTML; finished HTML rendering invokes `sanitizeReply`.
- Evidence: `agents-plugin-tool/internal/wswhiteboard/wref_test.go#L12-L235`, `wref_board_test.go#L204-L276`; `agents-plugin-tool/internal/wsdashboard/wref_dashboard_test.go#L30-L217`, `entry_rows_test.go#L10-L78`, `entry_rows_stream_test.go#L38-L72`: existing reference, invalidation, row and shared-render fixtures.
- Evidence: `git diff --name-only 586462cd0c2f HEAD -- agents-plugin-tool/internal/wsdashboard agents-plugin-tool/internal/wswhiteboard` returned only `agents-plugin-tool/internal/wsdashboard/assets/usage.css` and `agents-plugin-tool/internal/wsdashboard/usage.test.js` on the promotion branch before grounding; audited Go sources are unchanged.
- Evidence: `agents-plugin-tool/internal/wswhiteboard/markdown.go#L468-L493`, `projection_reference_scan.go#L39-L65`, `wref.go#L571-L581`; `agents-plugin-tool/internal/wsdashboard/fragment_route.go#L98`, `board_topics_route.go#L92-L100`, `keyed_rows.go#L21-L24,#L53-L73`: alternate parser/protected-segment inputs, summary-bearing lookup, non-stream split consumers and current rowdelta=2 delivery.
- Evidence: `agents-plugin-tool/internal/wsdashboard/fragment_switch_read.go#L102-L138`, `page_routes.go#L580-L585`: second split producer with cancellation checks and framed-page window consumer.
- Relations: `261231-refactor-canary135-backend-alloc-and-directory-churn` is an independent related sibling being promoted on a parallel branch under `(10882)=a`; its file is not yet present on this branch. No hard prerequisite or landing-order edge is declared.

## Decisions

- **(10882)=a (Owner confirmed):** Split Track A into two parallel, independent T0 performance tickets — this render/cache ticket and sibling `261231-refactor-canary135-backend-alloc-and-directory-churn` — and promote directly to `ready/`.
  - *Rejected:* Deferring Track A until Canary #136 to bundle with Track B; addressing only backend sites while leaving `127+ GB` Goldmark/HTML tokenizer churn untouched.
- **(10883)=a (Owner confirmed — deferred boundary):** Keep Track B retained-heap/residency bounds (`segmentInventory`, `execjob.NewHosted`, 24h warm closed `Record`s, pinned-ring byte caps) out of scope pending Canary #136 offline pprof caller stacks and FD owner breakdown.
- **Compatibility tier: T0 (transparent).** Purely internal Go rendering/caching refactor; baseline `v0.57.1` (`60208b08d968`). Zero changes to rendered HTML/CSS/DOM semantics, SSE wire framing, `<ws:wref>` syntax/resolution rules, sanitizer allowlist, or on-disk stores.
- **Target contract — Bounded immutable `<ws:wref>` parse-plan cache:**
  - Memoize the immutable parsed reference and code/math-boundary plan for public `PrepareReferenceText`'s fixed parser/no-extra-protected-segments variant per source content identity/hash inside a byte-and-entry-bounded cache (per `ai-docs/manuals/performance.md`), so `PrepareReferenceText` and cache-key builders avoid Goldmark `docParser.Parse` and `html.NewTokenizerFragment` on unchanged sources and resolve **only** the plan's referenced targets against live board metadata, without target-summary rendering during dependency-key evaluation (10890, 10893).
  - Apply to both conversation entry cache keys (`wsdashboard/entry_cache.go`, `conversation_board_navigation.go`) and whiteboard node/topic dependency keys (`wswhiteboard/board_node_keys.go`, `board_bodies.go`, `render_topics.go`).
  - Strictly preserve all `<ws:wref>` semantics: literal/code/math span exclusions, malformed and paired `<ws:wref>` handling, provenance substitution, missing-target creation/deletion invalidation, resolved label/canonical/anchor/topic changes (`ReferenceText.Key`), target moves, and language/asset/mailbox/theme partitions.
  - *Rejected:* Replacing per-target `ReferenceText.Key` with a coarse global board revision that would flush every unrelated cached entry on any board change.
- **Target contract — Region split reuse & unchanged streaming-reply skip:**
  - Avoid re-tokenizing unchanged region HTML and avoid assembling + tokenizing entries HTML solely to split rows: reuse cached split artifacts whenever region hash/dependencies are unchanged, compute them lazily once on any stream/fragment/board-topics consumer demand, and where safe construct keyed conversation rows directly from `renderEntries`'s cached entry fragments + separately rendered shell. Unsafe direct construction falls back to tokenizing the assembled HTML; existing legacy and `rowdelta=2` event selection stays unchanged (10891, 10892).
  - Cache/skip streaming-reply Markdown rendering (`pageview_conversation.go`) when the exact live text, salt, and link-reference/presentation context are unchanged (bounded per active streaming session).
  - *Rejected:* Incremental Markdown suffix parsing for streaming replies (high risk because newly appended delimiters can retroactively reinterpret earlier lines); substring heuristics that bypass `sanitizeReply`.
  - **Security guardrail:** Strictly preserve `sanitizeReply` (`agents-plugin-tool/internal/wswhiteboard/markdown_text.go`, `sanitize.go`) allowlisted HTML sanitization for finished HTML replies, and preserve the escaped-HTML streaming path. Reuse previously sanitized HTML only under all of its content, policy, and context keys.

- **(10890) Technical clarification — fixed parse variant:** Keep the source-identity/hash plan cache at the public `PrepareReferenceText` variant using `docParser` and no caller-supplied protected segments. Private `prepareReferenceText` rendering calls with view-protected segments or alternate article parsers retain their existing behavior and do not consume that cache. This preserves the chosen source-only key without mixing parser contracts.
  - Rejected: Sharing a source-only plan across private parser/protected-segment variants; expanding this ticket's cache key and coverage to every rendering parser variant.
- **(10891) Technical clarification — shared lazy split demand:** Reuse immutable split artifacts by region hash and compute a missing artifact once, lazily and concurrency-safely, on the first consumer demand for a shared publication. Demand includes SSE/WebSocket streams, fragment first-paint/windowing, and board/topics routes. A computed nil still means unparseable; pending computation must have separate state. Do not use the active subscriber set alone to decide whether a publication can ever supply a split.
  - Rejected: Subscriber-only omission of splits from the shared page render, which can deprive fragment and later subscribers of their existing keyed/windowed input.
- **(10892) Technical clarification — construction fallback versus wire selection:** When direct keyed-row construction is unsafe (including unfamiliar templates or window/order transitions), fall back to tokenizing the assembled HTML to obtain `keyedRows`. Preserve `keyedRowState.event` selection, first-full/resume rules, legacy full-region delivery, and existing `rowdelta=2` shell/membership/order deltas exactly. This retains the existing T0 wire contract from `2d8998d6b3`, which supersedes the older window/order fallback rule from `f954067bb2`.
  - Rejected: Forcing full-region transport on all window/order changes, including clients that already advertise `rowdelta=2`.
- **(10893) Technical clarification — key-only target resolution:** Dependency-key evaluation must resolve the fields actually used by `ReferenceText.Key` without rendering target summaries. Include projection-backed historical e-references in the hit-path proof; display consumers retain the existing summary and sanitizer paths. This removes residual parsing before the plan-cache lookup while preserving labels, canonical titles, anchors, topics and missing-target invalidation.
  - Rejected: Proving cache-hit call counts only with static reference maps while live projection-backed target lookup still renders summaries.

- **(10894) Technical clarification — switch/framed consumers and cancellation:** Apply the shared split contract to the second producer in `fragment_switch_read.go` and the framed-page consumer in `page_routes.go`. Preserve their existing context cancellation behavior; one request's cancellation must never be published as a computed-unparseable nil artifact for other consumers.
  - Rejected: Leaving the switch producer eager or caching a request cancellation as a shared split result.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Every new cache must enforce explicit entry and byte ceilings with eviction; no unbounded global maps. Tests use `wstestutil.Wait*`, no raw sleeps or ratchet baselines, and the Windows static guards.
- **Out of scope (explicitly untouched):**
  - Sibling backend/index churn (`wsauditstore/read_selection.go`, `insights_host.go`, `bridge_directory.go`, `index.go`, `runner_meta.go`) — owned by `261231-refactor-canary135-backend-alloc-and-directory-churn`.
  - Track B residency/RSS/FD architecture (`segmentInventory`, `execjob.NewHosted`, 24h warm closed `Record`s, pinned-ring byte caps, durable `wswhiteboard` `State.appendEntry` history) — deferred per `(10883)=a`.
  - Already-bounded components (`Store.cacheSegment`, `wsi18n`, structured `BoardUnits` theme memoization).
  - HTML tokenizer/parser `sync.Pool` reuse is secondary and optional; do not introduce pool reuse without proving reset safety across sanitizer/security boundaries.
  - Zero frontend TypeScript/CSS/bundle changes and zero wire/store format changes.

## Prior Decisions

- d9be74b83a (2026-12-22, commit): "Both leading and trailing seam flags enter entry cache identity; each history window starts independently." — bearing: constrains
- 9bd911c31d (2026-12-13, commit): "A fragment is a maximal contiguous same-sequence run with compatible ParentID or the matching outer call; usage-only Calls==0 entries are transparent and every other separator ends the fragment." — bearing: constrains
- 2d8998d6b3 (2026-12-10, commit): "Only rowdelta=2 tree/entries connections gain shell and topology deltas." — bearing: constrains; supersedes f954067bb2 window/order transport fallback for rowdelta=2
- 34df86fd10 (2026-12-02, commit): "Scoped inner Markdown and math preprocessing strictly to <v:article> descendants per ticket decision (172)=a" — bearing: constrains
- 1513ccaac4 (2026-12-02, commit): "Added math parsers to docParser and protected math segments in prepareReferenceText/restoreHTML and protectCode so <ws:wref> tokens inside math stay literal TeX" — bearing: constrains
- bd82da1e67 (2026-12-01, commit): "Exercise public RenderText and conversation region rendering so tests observe sanitizer and cache behavior together instead of mirroring frame-builder implementation." — bearing: supports
- 688a3f1076 (2026-11-16, commit): "A missing rendered entry baseline cannot prove same-key equality" — bearing: constrains
- f954067bb2 (2026-11-16, commit): "Follow Phase 2/3 full-rendered-HTML hashing rather than revision keys." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names agents-plugin-tool/internal/wswhiteboard/wref.go and agents-plugin-tool/internal/wsdashboard/entry_cache.go, page_regions.go, entry_rows.go, pageview_conversation.go. |
| scope.surface | cross-module | Existing PrepareReferenceText and RenderText calls cross wswhiteboard and wsdashboard; conversation_board_navigation.go#L135-L146 and pageview_conversation.go#L41-L54. |
| scope.new_public_symbol | unknown | Key-only lookup helper symbols are not specified yet; Decisions requires unchanged external T0 contracts and retains existing PrepareReferenceText and RenderText behavior. |
| scope.new_type_contract | yes | Phase 1 requires an immutable parsed reference/code-boundary plan and cached split artifacts; existing ReferenceText is wref.go#L351-L355. |
| scope.test_surface | existing | wref_test.go, wref_board_test.go, wref_dashboard_test.go, entry_rows_test.go and entry_rows_stream_test.go contain current reference/cache/keyed-row coverage to extend. |
| complexity.reuse_points | confirmed | entryCache.renderFor, renderEntries, splitEntryRows, keyedRows and ReferenceText.Key already exist; entry_cache.go#L110-L148, page_regions.go#L244-L297, entry_rows.go#L10-L78. |
| complexity.side_effect_risk | moderate | Shared cache state, eviction and lazy once-only splits must preserve generation/session/publication isolation; entry_cache.go#L108-L148, keyed_rows.go#L5-L13 and (10891). |
| risk.correctness | high | Reference resolution, code/math exclusions, keyed shell/order fallbacks and streaming salt/context are observable inputs named in Decisions and Phase 1 verification. |
| risk.fit | moderate | Two package paths share reference resolution; structured BoardUnits/BoardProjection bypasses already exist at page_regions.go#L219-L229 and remain out of scope. |
| risk.test | moderate | Existing fixtures cover rendered output and stream deltas; Phase 1 adds deterministic hit call-count, eviction and invalidation checks that do not yet exist. |
| risk.security_or_contract | high | Finished HTML passes sanitizeReply while streaming escapes HTML; markdown_text.go#L66-L91 and pageview_conversation.go#L41-L54. Decisions requires unchanged trust rules and T0 wire/HTML behavior. |

## Phases

### Phase 1: Cache immutable wref parse plans and eliminate redundant region re-tokenization and unchanged streaming reparsing

Implement both T0 internal rendering optimizations across `wswhiteboard` and `wsdashboard`:

1. **Immutable `<ws:wref>` parse-plan cache (`internal/wswhiteboard` + `internal/wsdashboard`):**
   - Find public `PrepareReferenceText`, private `prepareReferenceText`, `docParser.Parse`, raw-tag HTML tokenization, and `ReferenceText.Key` in `internal/wswhiteboard/wref.go`; callers in `board_node_keys.go`, `board_bodies.go`, `render_topics.go`, and `internal/wsdashboard/entry_cache.go`, `conversation_board_navigation.go`; variant rendering calls in `internal/wswhiteboard/markdown.go` and historical target lookup in `projection_reference_scan.go`.
   - Add a byte-and-entry-bounded immutable plan cache keyed by source identity/hash only for public `PrepareReferenceText`'s fixed docParser/no-extra-protected-segments variant, per (10890). Leave private rendering variants isolated. Repeated dependency-key evaluation of unchanged source performs zero Goldmark parsing and zero raw-tag HTML tokenization while resolving referenced target metadata dynamically.
   - Use key-only target resolution for dependency-key builders, omitting target-summary rendering while preserving every `ReferenceText.Key` field, per (10893). Retain full summary behavior for display consumers.
2. **Region split reuse / direct keyed entries & unchanged streaming-reply skip (`internal/wsdashboard`):**
   - Find `stream_render.go`, `stream_cache.go`, `sse.go`, `page_regions.go`, `entry_rows.go`, `keyed_rows.go`, `sse_stream.go`, `fragment_route.go`, `fragment_switch_read.go`, `page_routes.go`, `board_topics_route.go`, and `pageview_conversation.go`.
   - Reuse split artifacts for unchanged region hashes and compute any needed split lazily, once and concurrency-safely for every consumer of the shared publication, including fragment windowing and board/topics, per (10891). Distinguish not-yet-computed from computed-unparseable nil. Include both `sse.go` and `fragment_switch_read.go` producers and the `page_routes.go` framed consumer; preserve context cancellation without publishing one request's cancellation as a shared computed nil, per (10894).
   - Build keyed conversation rows directly from cached entry fragments where safe. Otherwise tokenize the full assembled HTML to obtain the keyed input; preserve existing legacy and `rowdelta=2` event selection, first-full/resume and connection baselines, per (10892).
   - Skip reparsing unchanged streaming reply text under exact text/salt/link-reference/policy keys while preserving streaming escaped HTML and the finished-reply `sanitizeReply` boundary.

**Verification boundary:**
- From `agents-plugin-tool/`, run ordinary package tests for `./internal/wswhiteboard` and `./internal/wsdashboard`; for the new shared cache/concurrency state run targeted `go test -race -run '^(<touched-tests>)$'` separately per package, plus `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'` (per `testing.md`). Unfiltered full-package `-race` on the dashboard requires explicit lead justification and approval.
- Use isolated test state and local non-exclusive `ws/exec.locked` for builds, package tests and benchmarks; do not inspect the live daemon or credential/cache stores. Defer host-only acceptance while the required approved host is unavailable.
- Add deterministic unit tests and allocation/call-count benchmarks (`go test -run '^$' -bench '^<target-benchmarks>$' -benchmem`, no flaky wall-clock assertions) proving:
  - Parse-plan cache enforces explicit entry and byte bounds under eviction without leaks or races.
  - Run public default-parser and private protected-segment/article-parser variants on the same source in both orders; outputs remain byte-identical to their respective uncached paths and no plan leaks across variants.
  - Repeated `entryCacheKey` and board `dependencyKey` evaluation over long `<ws:wref>`-bearing Markdown performs zero Goldmark parsing and zero HTML parsing/tokenization on cache hits, including a projection-backed historical e-reference whose target contains markup/entities. Display summaries retain their previous output.
  - Referenced target creation, deletion, rename, label change, and topic move invalidate cached entries/nodes identically to uncached parsing, while unrelated board edits preserve entry cache hits, and literal/code/math spans plus malformed/paired `<ws:wref>` tags remain exact.
  - Lazy split artifacts are immutable and shared, compute once under concurrent consumers, and work with no active stream subscriber, fragment first-paint/windowing, a later subscriber, and board/topics; computed-unparseable nil still triggers the existing fallback. Exercise both split producers and the framed-page path, including a canceled request followed by a successful consumer; cancellation must not poison a shared artifact.
  - Direct keyed construction and tokenizer fallback reconstruct byte-identical HTML/hash input. Append, window shift, reorder and shell changes preserve existing SSE/WebSocket payloads for both legacy and `rowdelta=2` clients, including first-full/resume and failed-send baseline rules.
  - Unchanged regions perform zero `entry_rows` re-tokenization; streaming-reply rendering skips reparsing identical text while updating immediately on text/salt/context changes, preserving escaped HTML for streaming and `sanitizeReply` for finished HTML replies.

### Result (df677fb67e) - 2027-01-01

Implemented the T0 render optimizations in Go. Public default-parser reference plans cache unresolved tokens for up to 512 sources and 8 MiB, bypassing sources over 256 KiB. Protected segments and alternate parsers remain isolated. Dependency keys resolve current target metadata without rendering summaries. Display callers still resolve full summaries.

Each publication shares immutable splits on demand across streams, fragments, framed pages and board topics. Matching region hashes and HTML reuse the previous split. A canceled request cannot publish a failed split. Validated entry fragments and an exact shell build keyed rows directly, with assembled HTML tokenization as the fallback. The entry cache has a 16 MiB per-session ceiling and the row plan has an 8 MiB ceiling. The legacy and `rowdelta=2` event selection and send baselines are unchanged.

Unchanged streaming replies reuse escaped HTML under the exact render inputs. Finished HTML replies still pass through `sanitizeReply`. Full review found that leaving a session mid-reply could keep its memo alive after offscreen completion. Commits `5ffb974dae` and `df677fb67e` bound the owner to eight recent sessions, 8 KiB of combined session IDs and per-session limits of 32 entries and 2 MiB. Eviction retires captured memos before replacement, including during an in-flight build.

Full correctness, fit, test and performance review covered `0856725637..791ce95a8b`. Four fresh reviewers checked the repair through `df677fb67e` and closed PERF-001. The two advisory follow-ups concern sharing marker formatting in `wref.go` and adding historical key cases where lexical and Markdown boundaries differ.

#### Verification

- Deterministic counters confirmed zero repeated Markdown and raw-tag parsing on warm dependency-key hits, no additional streaming renders for identical inputs, and a single shared split for unchanged entries. Tests also checked invalidation, rendered bytes, cancellation recovery and legacy and `rowdelta=2` delivery.
- The ordinary suites passed 1,235 whiteboard tests with six skips and 4,920 dashboard tests with seven skips. Dashboard historical conversation compatibility passed against `aabd332e8`. The first dashboard run exposed stale eager fixture reads and reached its 15-minute timeout. After correcting the fixtures, startup and wake passed both in isolation and in the full suite with a 45-minute budget.
- Targeted race runs with `GOMAXPROCS=2` and `-count=5` passed all 30 whiteboard and 160 dashboard cases. The dashboard-only review repair left whiteboard inputs unchanged. `TestCommonCodeHasNoHarnessNameBranch`, `TestConvRecStaticGuard`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` and `go vet ./...` for Darwin, Linux and Windows passed. No warnings.
- The separate opt-in whiteboard historical writes still fail with the archived binary. Its command parser expects `recap`. Commit `4b9a6e11d5` changed the fixtures to `title` in `wref_compat_test.go:89` and `ws_view_storage_test.go:29`. Both files match the branch base and remain for separate triage.

Median benchmark results compare the baseline harness at `0be23d3471` via a Go overlay with `df677fb67e` on the same Darwin arm64 machine. Both ran at normal priority under a non-exclusive lock with `-benchmem -benchtime=300ms -count=3`.

| BenchmarkRenderCache suffix | ns/op before → after | B/op before → after | allocs/op before → after |
|---|---:|---:|---:|
| DependencyKey | 471,662 → 61,770 | 961,909 → 63,038 | 3,056 → 978 |
| EntryCacheKey | 546,195 → 52,272 | 995,057 → 65,687 | 3,734 → 988 |
| StreamingReply | 1,557,771 → 48,589 | 2,270,412 → 51,793 | 12,868 → 990 |
| WarmEntryRegionsAndSplit | 910,883 → 230,811 | 1,072,465 → 659,230 | 7,444 → 1,517 |
