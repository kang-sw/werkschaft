---
title: "화이트보드 부분 CSR 하이브리드: Go 불변 리치 조각과 TypeScript 키드 DOM 패처"
blocked-by:
  - 261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds
related:
  261117-research-ws-dashboard-data-only-client-assembly: research origin; revives its partial-CSR direction while keeping Markdown/<ws:wref>/<ws:view> rendering in Go
  261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds: prerequisite (blocked-by); establishes the shared single-parse coalescer, canonical-input apply scheduler, and bounded DOM/frame eviction contracts this ticket extends
  261127-feat-ws-whiteboard-selected-topics-html-export: downstream consumer; future HTML export must serialize from a complete hydrated snapshot rather than virtualized DOM alone
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: c6fd9892086eb80f
completed: 2026-12-11
---

# Whiteboard Partial CSR Hybrid: Go Immutable Rich Fragments and TypeScript Keyed DOM Patcher

## Background

The current whiteboard update path operates at whole-topic granularity on both server and client:

- On the server, `RenderUnitsFor` (`agents-plugin-tool/internal/wswhiteboard/render_units.go:44`) calls `topicUnit` (`render_units.go:75`), which invokes `prepareTopic` and `renderTopicHTML` whenever `topicRevision` (`render_topics.go:18`) changes. Because `topicRevision` hashes the entire projected topic, appending a single `wb:log` line or changing one item's status invalidates the topic unit and re-renders the full topic HTML even when panel bodies are untouched.
- On the client, `boardInputPatch` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:623`) parses each changed topic's full HTML `<section>` into an incoming snapshot, `boardNodes` (`dashboard-board.js:643`) clones changed sections, and `morphBoard` (`dashboard-board.js:436`) reconciles at topic-section granularity.

While `261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds` (not yet landed) removes double parsing and bounds retained DOM/frames for the existing stream path, it does not split whole-topic `t.html` payloads below `TopicUnit`. Appending one log line to a rich active topic still re-renders the topic server-side, re-parses the full topic HTML client-side, and risks disrupting live typing, IME composition, selection state, and mounted `<ws:view>` frames.

This ticket revives the partial-CSR direction from `261117-research-ws-dashboard-data-only-client-assembly` with a clear server/client hybrid cut line: Go continues rendering rich text and security-sensitive HTML as dependency-keyed immutable fragments, while strict TypeScript owns topic shell, metadata, logs, item cards, pairing placement, and fine-grained keyed DOM patching over an opt-in T0 JSON snapshot/delta stream.

## Decisions

- **(2691) Proceed directly with partial-CSR hybrid design rather than stopping at single-parse HTML optimization:** Revive `261117`'s partial-CSR direction below `TopicUnit` so same-topic log, metadata, and item mutations stop re-rendering and replacing entire topic HTML sections.
  - *Rejected:* Waiting to measure `261208` in the field before designing sub-topic splitting; stopping at `261208`'s single-parse `rowdelta` HTML path alone.
- **(2693) Hybrid Go/TypeScript cut line and `blocked-by: 261208` sequencing:**
  - **Go server owns rich-content rendering and security boundaries:** Markdown rendering (including `wb:option`, `wb:why`, `wb:recommend`, `wb:log`, `wb:reply`, and panel bodies), `<ws:wref>` resolution, HTML sanitization, `data-relay` image allowlist derivation, `<ws:view>` sandboxed `srcdoc` frames, Mermaid/math rendering (source markup emission; browser hydration per (2694)), and panel-diff gutters stay in Go and ship as content-hashed immutable HTML fragments inside a JSON content dictionary (`content_dict`).
  - **TypeScript client (`agents-plugin-tool/frontend/src/`) owns structural assembly and keyed DOM patching:** Topic header/label/state/owner/ETA/timestamps/headline/action buttons, related chips (`agent`/`ticket`/`topic`/dependency), open/answered/held/ack counters, keyed log rows and folded system runs, item card structure/options/override/note controls, settled/history placement, and reply-panel pairing placement are assembled and patched in-place by strict TypeScript.
  - **Sequencing:** Declare `blocked-by: [261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds]` so this ticket lands cleanly on top of `261208`'s canonical-input coalescer, apply scheduler, and bounded DOM/frame eviction contracts with zero rebase conflict on `dashboard-stream.js` and `sse.go`.
  - *Rejected:* Unblocked parallel start (would force Phase 2 rebase conflicts on `dashboard-stream.js` and `sse.go`); full client-side CSR moving Markdown, sanitizer, `<ws:wref>`, and `<ws:view>` into JS (high drift and security-boundary duplication risk).
- **Compatibility Tier: T0 (transparent, opt-in additive stream protocol):**
  - Existing read/write contracts preserved unchanged:
    - Server query reader: `agents-plugin-tool/internal/wsdashboard/sse.go:598` (`topics=1` legacy board-topic state)
    - Server legacy producer: `agents-plugin-tool/internal/wsdashboard/board_topics.go:31` (`{hash, order, topics:[{key,hash,html}]}`)
    - Baseline/write commit: `agents-plugin-tool/internal/wsdashboard/sse.go:1180` (held-hash check; failed writes never advance baseline)
    - Client capability writer & readers: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js:891,912,1044,1115` and legacy topic parser `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:623`
    - WebSocket transport envelope: `agents-plugin-tool/internal/wsdashboard/stream_ws.go:21`
  - New clients opt in via a separate query capability `board_json_v1=1` with a distinct JSON revision namespace. Legacy `h=board:...` hashes are **never** reinterpreted as proof of a retained JSON baseline or retained fragment dictionary.
  - Zero changes to persisted on-disk whiteboard store formats; older binaries read and write their existing stores normally.
  - All 4 version/reconnect combinations must hold: (1) old client + new server -> unchanged legacy `topics=1` / `region` HTML events; (2) new client + old server -> unknown `board_json_v1=1` ignored, client accepts legacy HTML fallback cleanly; (3) new client + new server -> opt-in JSON snapshot/delta stream; (4) reconnect/downgrade with uncertain baseline or missing fragment -> full supported JSON snapshot recovery.
- **(2694) Mermaid/math hydration stays with the existing browser initializers:** Go keeps emitting Mermaid fence and `.ws-math` placeholder markup inside `content_dict` fragments exactly as SSR does today; final rendering remains with the existing `wswhiteboard/assets/mermaid-init.js` and `math-init.js` (KaTeX → MathML), invoked by the single controlled insertion helper on newly inserted fragment roots only (never re-run over the whole board). Fragments reused in place are not re-hydrated.
  - *Rejected:* Server-side Mermaid/KaTeX pre-rendering in Go (no Go renderer exists; would add a new rendering stack); TS-owned re-implementation of the initializers (duplicates vendored asset logic).
- **(2695) i18n subset: verify-then-extend, not blanket expansion:** `frame_assets.go:218` already exports the non-settings client table to frames, so Phase 1 inventories the `wb.*` keys that CSR templates need and adds only the missing ones to the client subset, guarded by a missing-key test.
  - *Rejected:* Unconditionally widening the exported subset (grows every frame's i18n payload without a demonstrated gap).
- **Dependency-aware fragment cache key (not entry ID alone):** An immutable rendered fragment key MUST incorporate every rendering dependency — `(identity, lang, assetRev, theme, wrefDepHash, prevVersionHash, renderContext)` — because `<ws:wref>` target changes, language, theme, asset revision, or panel-diff predecessor change rendered HTML bytes even when entry identity does not. Both server and client fragment caches must enforce explicit byte and active-reference LRU bounds rather than retaining fragments indefinitely.
- **Literal protocol & DTO contract sketch:**

```ts
// Stream query opt-in (additive alongside existing topics=1 / rowdelta=2):
//   ?board_json_v1=1&board_json_rev=<opaque-json-rev>

// Server -> Client SSE / WebSocket event payloads:
// Event "board-json-snapshot": complete authoritative projection + content dictionary
interface BoardJsonSnapshot {
  rev: string;                           // distinct JSON revision namespace (never legacy h=board:...)
  board_shell: BoardShellState;          // board-level controls, closed-topic summary/pagination meta, mode flags
  topic_order: string[];                 // ordered open topic stems
  topics: Record<string, TopicProjection>;
  content_dict: Record<string, RenderedFragment>; // keyed by dependency-aware content hash
}

// Event "board-json-delta": atomic patch validated against base_rev before canonical state mutation
interface BoardJsonDelta {
  base_rev: string;                      // client must match current canonical rev, else request/expect snapshot
  rev: string;
  board_shell?: BoardShellPatch;
  topic_order?: string[];                // omitted when unchanged
  topic_upserts?: Record<string, TopicDelta>;
  topic_removes?: string[];
  content_dict?: Record<string, RenderedFragment>; // newly referenced or invalidated fragments only
  content_evict?: string[];              // optional server hint of unreferenced hashes
}

interface TopicProjection {
  name: string;
  label: string;
  state: string;                         // discussing | researching | waiting | implementing | awaiting-confirmation | closed
  owner?: string;
  eta?: TopicEtaState;
  waiting_on?: string;
  updated_at: string;
  headline_ref?: string;                 // content_dict hash for inline-rendered headline
  counts: { open: number; answered: number; held: number; ack: number };
  relations: {
    agents: KeyedChip[];
    tickets: KeyedChip[];
    topics: KeyedChip[];
    deps: KeyedChip[];
  };
  entries_order: string[];               // ordered visible entry IDs (eN) and fold-group keys
  entries: Record<string, EntryProjection>;
  items_order: string[];                 // ordered active item IDs
  items: Record<string, ItemProjection>;
  settled_items: HistoryItemProjection[];
  pairings: Record<string, ReplyPairFact>; // reply eN <-> panel pN/eN placement & anchor ownership
  lazy_history?: LazyHistoryMeta;
}

interface RenderedFragment {
  hash: string;                          // dependency-aware hash: identity + lang + assetRev + theme + wrefDeps + prevHash + ctx
  kind: "inline" | "block" | "panel" | "panel_diff" | "reply" | "framed_doc";
  html?: string;                         // sanitized Go-rendered HTML fragment
  frame?: FramedDocSpec;                 // srcdoc, sandbox attrs, data-relay metadata, height/sheet hints
}
```

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Performance priority order:** File Access (1st) > CPU (2nd, daemon + WebView) > Memory (3rd, eliminate unbounded retention). Zero new per-event disk reads on the hot path; preserve `renderBoardTimingWithMail` snapshot memoization (`agents-plugin-tool/internal/mcp/dashboard_page.go:203`).
- **No duplicate transport or RAF queue:** Integrate onto `261208`'s canonical-input/apply scheduler (`dashboard-stream.js`) and existing SSE/WebSocket stream (`sse.go` / `stream_ws.go`). Keep `rowdelta=2` untouched for keyed rail/entries rows, and keep `resumed` handshake semantics intact (pending 261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds; prerequisite Phases 1–2; no matches for rowdelta, rowresume, or resumed in HEAD sse.go/dashboard-stream.js).
- **Strict TypeScript authoring:** All new independent frontend modules belong in `agents-plugin-tool/frontend/src/` and build via the existing generated-asset pipeline (`frontend-typescript.md`); keep classic `dashboard-*.js` files as thin integration adapters.
- **No silent DOM/selector drift:** CSR-assembled topic sections, item cards, option controls, override pens, note inputs, `eN`/`pN` anchors, `item-`/`check-` targets, and `<wb:answers>` serialization (`wswhiteboard/assets/answers.js:33`) must remain parity-compatible with delegated handlers and legacy `topics=1` SSR fixtures.
- **No hidden materialization or full-board layout thrash:** Updating counters or metadata must never force layout reads across all topics or materialize deferred/virtualized/lazy-history content; preserve `content-visibility` and closed-topic pagination reconciliation (`dashboard-board.js:523`).
- **Controlled HTML insertion boundary:** Because `content_dict` carries Go-sanitized HTML fragments, TypeScript must route all fragment insertions through a single narrow helper and never concatenate untrusted strings into `innerHTML`.

## Prior Art

- Source-owned board snapshot memoization: `agents-plugin-tool/internal/mcp/dashboard_page.go:57,100,203,292`
- Field-level rich-text renderers (`Inline`, `TextInline`, `Block`, `ItemOf`, option/rationale/recommendation): `agents-plugin-tool/internal/wswhiteboard/render.go:305,337,465,619,670`, `markdown.go:294,301,309,318,658`, `panel_diff.go:218`, `reply_facts.go:6`, `reply_view.go:19`
- Legacy topic-delta state machine and held-hash baseline commit: `agents-plugin-tool/internal/wsdashboard/board_units.go:33`, `board_topics.go:23,31,115`, `sse.go:598,1180`, `stream_ws.go:21`
- Client board reconciliation, sheet/frame continuity, staging guards, navigation, and answer serialization: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:116,223,436,486,523,565,608,623,643`, `dashboard-board-sheetkeep.js:115,147`, `dashboard-board-staging.js:431,447`, `dashboard.js:788,833`, `wswhiteboard/assets/answers.js:33`, `wswhiteboard/assets/stream-navigation.js:4,46,80,125`
- Client i18n subset export: `agents-plugin-tool/internal/wsdashboard/frame_assets.go:218`, `agents-plugin-tool/internal/wswhiteboard/render_assets.go:299,345`

## Prior Decisions

- 095ca379cd (2026-12-10, commit): "Read pending local values before IndexedDB, retaining their visibility while a flush owns the dirty batch; RAM eviction must never replace newer state with older durable data." — bearing: constrains
- 5a0c506216 (2026-12-08, commit): "Publish immutable content revisions with Gen advances so existing entry-cache partitions and stream Changed channels invalidate automatically." — bearing: constrains
- 261207-feat-runtime-live-dev-source-swap-and-ems-recovery (2026-12-07, commit): "Thread one captured snapshot through each asset build rather than reloading the process switch in nested helpers." — bearing: constrains
- 261206-feat-whiteboard-units-first-tail-projection-and-range-history (2026-12-06, commit): "Keep RenderRegions and RenderRegionsWithTopics as explicit serialization wrappers so existing aggregate consumers remain source-compatible." — bearing: constrains
- 688a3f1076 (2026-11-16, commit): "Use one shared keyed-row representation/event/state and the real sorted sendRegions path rather than aliases or test-only forwarding wrappers; retain rail reorder policy" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Unfinished Phases 1–3 name wswhiteboard/, wsdashboard/, mcp/dashboard_page.go and frontend/src/ under agents-plugin-tool/. |
| scope.surface | cross-module | Go projection and stream producers coordinate with TypeScript reducers and classic browser adapters. |
| scope.new_public_symbol | yes | Planned exported BoardJsonSnapshot, BoardJsonDelta and TopicProjection; opt-in board_json_v1 and board-json-snapshot/board-json-delta events. |
| scope.new_type_contract | yes | Decisions specify BoardJsonSnapshot, BoardJsonDelta, TopicProjection and RenderedFragment wire shapes. |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/render_test.go and agents-plugin-tool/internal/wsdashboard/frontend-stream-message.test.js; new coverage is required across all phases. |
| complexity.reuse_points | confirmed | render_units.go#L75-L103, markdown.go#L294-L323, dashboard-board.js#L623-L649, dashboard-board-sheetkeep.js#L115-L160; scheduler/caps pending prerequisite. |
| complexity.side_effect_risk | high | Structural patching and fragment eviction can destroy drafts, reload connected frames or lose deferred state. |
| risk.correctness | high | Atomic delta validation, dependency invalidation and canonical/visible state separation must agree across reconnects. |
| risk.fit | high | Three Go packages, TypeScript and classic assets share rendering and lifecycle ownership; prerequisite remains unlanded. |
| risk.test | high | IME, iframe identity, sheet geometry and memory ceilings need browser acceptance and measured churn. |
| risk.security_or_contract | high | New stream DTOs must preserve fallback, sanitizer boundaries, sandbox attributes and relay allowlists. |

## Phases

### Phase 1: Server projection below `TopicUnit`, dependency-keyed fragment cache, and T0 `board_json_v1=1` negotiation (Go)

**Goals:**
1. Introduce structured board projection DTOs (`BoardJsonSnapshot`, `BoardJsonDelta`, `TopicProjection`, `TopicDelta`, `EntryProjection`, `ItemProjection`, `HistoryItemProjection`, `ReplyPairFact`, `RenderedFragment`) in `agents-plugin-tool/internal/wswhiteboard/` below `TopicUnit` (`render_units.go:44,75`), while keeping existing `RenderUnitsFor` / `renderTopicHTML` intact for legacy `topics=1` and full-region SSR consumers.
2. Extract dependency-keyed immutable fragment rendering for all Go-owned rich fields (`wb:log`, `wb:reply`, item title/option/recommendation/rationale/reading/quote, panel body, panel diff with predecessor hash, `<ws:view>` / sandboxed `framedDoc` with `data-relay` metadata) backed by a bounded byte + active-reference LRU cache inside the source-owned memo layer (`agents-plugin-tool/internal/mcp/dashboard_page.go#L203-L260`).
3. Enforce the server hot-path invariant: appending a log line, updating topic state/owner/ETA/relations, or updating an item's status/answer on an active board MUST produce a `BoardJsonDelta` with **zero calls to `renderTopicHTML`** and **zero re-renders of untouched panel/diff fragments**.
4. Add opt-in `board_json_v1=1` capability negotiation in `internal/wsdashboard/sse.go` and `stream_ws.go` using a distinct JSON revision namespace (`board_json_rev`). Produce `board-json-snapshot` on initial connect, missing/uncertain baseline, or reconnect mismatch, and `board-json-delta` on incremental updates. Advance connection baseline state only after a successful write (matching `sse.go:1180`).
5. Per (2695), inventory every template-owned `wb.*` key required for client-assembled topic headers, controls, chips, item badges, and fold/history labels, and extend the browser `wsT` subset (`internal/wsdashboard/frame_assets.go:218`, `internal/wswhiteboard/render_assets.go:299,345`) only with keys not already exported, verified by a test checking no missing translation key for CSR templates.

**Verification:**
- Unit tests proving projection equivalence against existing SSR fixtures (`page.tmpl`, `page-pair.tmpl`, `page-board.tmpl`) across open/closed topics, folded system log runs, policy/technical/announced/check items, assumed overrides, reply-panel pairings, panel diffs, and `<ws:wref>` invalidation when a referenced target changes.
- Instrumentation test asserting `renderTopicHTML` call count == 0 and untouched panel render count == 0 across log-append, metadata-update, and item-status mutations on `board_json_v1=1` streams.
- LRU cache eviction test confirming server fragment cache stays within configured byte/entry bounds under churn without leaking stale entries.
- T0 compatibility unit/handler tests covering all 4 combinations: old client (`topics=1` only) on new server, new client (`board_json_v1=1`) receiving legacy fallback, new-to-new delta commit & failed-write non-advancement, and reconnect with legacy `h=board:...` or mismatched `board_json_rev` forcing a clean JSON snapshot.

### Result (480513a249) - 2026-12-11

- **Landed:**
  - Wire spine (`1d539b0373`): `agents-plugin-tool/internal/wswhiteboard/board_json.go` DTOs (`BoardJsonSnapshot`, `BoardJsonDelta`, `TopicProjection`, `NodeProjection`, `RenderedFragment`, frame metadata) mirrored by `agents-plugin-tool/frontend/src/board-json/types.ts`; JSON field names are the contract. `BoardJsonDelta.TopicOrder` is a pointer so an emptied board differs from "unchanged".
  - Projection (`f1ec5da5d2`): `board_projection.go`, `board_nodes.go`, `board_node_keys.go`, `board_bodies.go`, `board_semantics.go` project every topic below `TopicUnit` into keyed immutable node fragments rendered from the same templates SSR uses (`page.tmpl`, `page-history.tmpl`, `page-fold.tmpl` split into named sub-templates without changing legacy bytes). Rich log/item fields stay inside their owning leaf; docs, panels/diffs/mockups, replies and headline/recap slots are independent body fragments so metadata and log mutations reuse unchanged bodies. Hashes are content-addressed and theme-free; observe stages `render/topic-html`, `render/node`, `render/panel-body`, `render/doc-body`, `render/reply-body`, `render/inline-body` instrument the hot path. `RenderUnitsFor` / `renderTopicHTML` stay intact for `topics=1` and full-region SSR.
  - Source and transport (`8680350688`): `internal/mcp/dashboard_board_json.go` serves the optional JSON projection behind the source-owned memo with a source-wide 32 MiB / 8192-entry dependency-keyed node-fragment LRU (keys include asset revision and external watch stamps); `internal/wsdashboard/board_json.go`, `sse.go`, `stream_ws.go`, `stream_cache.go`, `page_reader.go` negotiate `board_json_v1=1` with a separate `board_json_rev` namespace (`bj1:<hash>.light|.dark` so reconnect proof covers themed frame bytes), emit `board-json-snapshot` / `board-json-delta`, and commit the JSON baseline only after the event write and flush succeed. Sources without JSON support and read failures downgrade the connection to legacy events.
  - Review repair (`281e2d0fa8`): immutable topic units cache their digest and share their fragment map through a bounded O(topics) board index, so delta work ignores untouched topics; the flat `BoardProjection.Fragments` field became explicit `Fragment`/`Fragments` lookup and flatten methods (all internal readers migrated), and `WithShellHTML` returns a projection-local copy. Legacy `data-th` hashing streams node/body pieces instead of assembling the rich section string (exact SHA-256 parity still reads the changed topic's bytes).
  - i18n (goal 5): because Go renders every header, control, chip, badge and fold/history label, the client needs only the three `wb.csr.conflict_*` keys; they are exported alongside `js.*` and translated in all 11 locales.
- **Verification:**
  - w5090 `go test ./internal/wswhiteboard/ -run BoardJSON`: `TestBoardJSONParityAndLegacyBytes` (independent original-template byte oracle across open/closed topics, folded system runs, all item kinds, assumed overrides, reply-panel pairing, panel diffs, `<ws:wref>` invalidation), `TestBoardJSONWarmMutationAndDelta` (zero `render/topic-html`, zero untouched panel/doc/reply renders for log-append, metadata and item-status mutations), `TestBoardJSONSemanticIdentitiesAndInputs`, `TestBoardJSONNonLazyGapSlotDependencies`, `TestBoardJSONTopicMembershipAndReuse`, `TestBoardJSONMutationWorkIgnoresUntouchedTopics` (5 vs 50 untouched topics: digests 1/1, fragment copies 6/6, node renders 8/8), `TestBoardJSONShellCopyDoesNotMutateSharedUnits`, `TestBoardJSONLegacyHashStreamsRichPieces`: PASS (1.960s).
  - w5090 `go test ./internal/mcp/ -run 'BoardJSON|DashboardBoard'`: `TestDashboardBoardJSONMutationReuseAndParity`, `TestDashboardBoardJSONNodeLRUBounds` (byte/entry bounds under churn), `TestDashboardBoardJSONWatchAndAssetNamespaces`: PASS (19.319s).
  - w5090 `go test ./internal/wsdashboard/`: `TestBoardJSONStreams/{sse,ws}` (old client without the capability, new-to-new delta commit, legacy `h=board:` and mismatched `board_json_rev` reconnect forcing a snapshot), `TestBoardJSONUnsupportedSourceStreams/{sse,ws}`, `TestBoardJSONWriteCommitAndThemeIsolation` (failed write does not advance the baseline), `TestBoardJSONClientTranslationSubset`: PASS within the full package run (705.433s, `TestSessionPageFollowsTheLanguageChoice` skipped as a known pre-existing failure).
  - Full `go vet` on `internal/wswhiteboard`, `internal/wsdashboard`, `internal/mcp` (and `-tags browser` on `internal/wsdashboard`) on the final HEAD: PASS. No non-test Go source has changed since `281e2d0fa8`. Later commits touch only classic assets, browser fixtures and one `-tags browser` Go test. The packages were rerun under `-race` on those Go inputs; results are recorded under Phase 3.
- **Decisions:**
  - Cut line (deviation from the literal DTO list in Goal 1, chosen at the spine): instead of structured `EntryProjection` / `ItemProjection` / `HistoryItemProjection` / `ReplyPairFact` data that TypeScript re-renders, Go renders **all** markup as keyed immutable node fragments from the SSR templates (shell nodes carry exactly one `<wb-children></wb-children>` marker; body slots are `<wb-frag data-ref="HASH"></wb-frag>`), and TypeScript owns keyed assembly, ordering and in-place patching. Byte parity with legacy SSR holds by construction (golden test), there are no duplicated template helpers or selector drift in TS, and Goal 3's zero-`renderTopicHTML` invariant still holds because only changed leaves re-render.
  - Cache keys use explicit derived `EntryView`/input/relation fields; promoted `Entry.MarshalJSON` and `json:"-"` clocks would otherwise silently under-key rendered bytes.

### Phase 2: Strict TypeScript keyed DOM patcher for metadata, logs, and items with input/IME/iframe preservation (TS + JS adapter)

**Goals:**
1. Implement strict TypeScript board-state reducer and keyed DOM patcher modules under `agents-plugin-tool/frontend/src/` (compiled to `internal/wsdashboard/assets/generated/` per `ai-docs/manuals/frontend-typescript.md`) and wire thin classic-asset adapters in `dashboard-stream.js` and `dashboard-board.js` to advertise `board_json_v1=1` alongside existing fallback handlers.
2. Integrate cleanly onto `261208`'s single-parse canonical-input/apply scheduler (pending 261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds):
   - Maintain canonical JSON board state + bounded `content_dict` separately from visible DOM so incoming `board-json-delta` events accumulate while DOM application is deferred (editing, dragging, overview, hidden page).
   - Validate every `board-json-delta` atomically against `base_rev` and fragment availability before mutating canonical state; on mismatch or missing fragment, discard the partial delta and trigger snapshot recovery without corrupting visible DOM.
3. Implement keyed structural assembly and in-place DOM patching for:
   - Topic shell, header, label, state badge, owner/ETA, timestamps, headline, action buttons, related chips (`agent`/`ticket`/`topic`/deps), and authoritative counters (preserving existing local draft/sent overlays and staging/read-state guards in `dashboard-board-staging.js:431,447`).
   - Ordered log rows, timestamps, folded system runs, and older-log membership via keyed insertion/patching (zero topic `<section>` replacement).
   - Stable item cards (`policy`/`technical`/`announced`/`check`), option selection (`data-opt`/`aria-pressed`), override pen, note controls, and checked state where client-owned interaction nodes persist in place while server state patches around them.
4. Enforce live-input and node-identity preservation:
   - Appending logs, changing topic state/ETA/relations, or updating sibling items while an item note input has active focus, selection range, IME composition, draft option, override mode, or unsent text MUST perform zero replacement or reparenting of that item card, its input, its option controls, or its ancestors.
   - If the *same* item being edited becomes settled or deleted, defer destructive reconciliation and surface the conflict cleanly rather than clobbering the user's draft.
   - Preserve `<wb:answers>` serialization (`wswhiteboard/assets/answers.js:33`) and `readAnswers`/`writeAnswers` (`dashboard.js:788,833`) selector parity.

**Verification:**
- TypeScript build + typecheck (`frontend-typescript.md`) and generated-asset cleanliness verification.
- DOM parity tests comparing legacy `topics=1` SSR topic/item/log DOM selectors and `<wb:answers>` output against `board_json_v1=1` CSR-assembled output.
- Browser/Playwright gate test: focus an open item note input (with active selection range, simulated IME `compositionstart`/`compositionupdate`, draft option, and unsent text) alongside a mounted `<ws:view>` iframe in the same topic; stream repeated same-topic log appends, header/state/ETA updates, and relation-chip updates; assert topic `<section>` identity (`===`), item card identity (`===`), input identity (`===`), iframe identity (`===`), focus/selection/composition/draft preservation, and zero `renderTopicHTML` calls on the server.
- Conflict-deferral test confirming that settling/deleting the actively edited item preserves draft text and surfaces a conflict indicator until resolved.
- Atomic-delta rejection and snapshot-recovery tests (stale `base_rev`, missing `content_dict` hash, mid-stream downgrade to legacy HTML fallback).

### Result (480513a249) - 2026-12-11

- **Landed:**
  - Strict TS core (`19bbaa86e8`): `agents-plugin-tool/frontend/src/board-json.ts` and `frontend/src/board-json/{state,assemble,insert,protect,patch}.ts`, built to a content-hashed `/s/board-json-<hash>.mjs` module advertised by `data-board-json-module`. `state.ts` keeps canonical state separate from per-topic applied projections; protected refs are canonical plus applied, and the unprotected dictionary LRU caps at 4 MiB / 512 entries. Snapshots, deltas and `content_dict` fragments validate atomically before any mutation and return typed rejections. `insert.ts` is the single HTML insertion point (a unit test scans the modules); `patch.ts` is a layout-read-free keyed three-way patcher with read-only pre-flight so fallback happens with zero mutations.
  - Classic adapter (`d346cc1801`): `internal/wsdashboard/assets/dashboard-board-json.js` plus thin hooks in `dashboard-stream.js`, `dashboard-board.js`, `dashboard-board-virtual.js`, `dashboard-composer-delivery.js`. It validates immediately but applies through 261208's `queueRegionApply` scheduler (hidden holds, dragging, overview and legacy staging), captures immutable topic fragment refs lazily for reconnect/virtual/staging consumers, recovers a rejected delta by reconnecting without the JSON rev, downgrades on legacy board events, and honors the `localStorage['ws.boardJson']==='0'` opt-out. Item settle/delete while a note is being edited defers destructive reconciliation and shows a conflict indicator (`dashboard-board.css`, `wb.csr.conflict_*`).
  - Boot hardening (`d289f80e3e`): an incomplete or throwing module (missing `createBoardJson` / `createCompositionTracker`) is treated as opt-out so the legacy stream stays usable; module boot waits at most 1500 ms.
  - Shell patching (`bc10ecbdb5`): shell-only changes (counters, chips) patch shell-owned roots in place instead of forcing a legacy board swap.
  - Review repair: `de6288e306` rejects referenced nodes with omitted HTML or malformed root/shell/body roles before commit (state, dictionary and revision unchanged; the real adapter reconnects without the rev); `529c206558` indexes direct server children once per shell so locating rows no longer runs a subtree selector per child.
  - Read-state staging repair (`1aff1f346d`, `c6a7467b08`):
    - Before patching, the keyed path runs the shared read-state blockers (`boardReadGuards` in `dashboard-board-staging.js`). An update that changes an exposed row's shown bytes therefore stages behind the pending pill exactly as legacy does, and applies through the pill (`boardFlushViewed`) as a keyed patch.
    - The adapter records pending offers (`boardRecordPending`) and restores `boardLatest` before a legacy fallback, so the fallback offers against the prior canonical input.
    - Entry-membership changes that cross loaded history pages or system-run boundaries go to the counted `slowReasons.history` legacy lifecycle. An editor, popup or note draft that owns the topic (`boardJsonEditorHeld`) exempts it, because a legacy swap would clobber the protected nodes.
  - Hydrated history-gap staging (`6622e9e8f0`): the legacy staging shortcut in `boardRenderBlockers` also compares the inert history templates. A rewrite inside a hydrated non-lazy history gap therefore still stages a reader of that row, in both modes.
  - Input retention (`480513a249`): the lazy legacy-reader getters on each canonical input moved to module-scope helpers (`boardJsonLazyTopic`, `boardJsonLazyAfter`). As closures inside `boardJsonReceive` they shared the V8 context holding the previous input, so every input chained to the one before it.
  - Debug stats: `window.__wsBoardJsonStats` (snapshots, deltas, patched, deferred, fallback, slow, rejections, downgrades, inserted, mutations, retries, adopted, `slowReasons`, `cache()`).
- **Verification:**
  - w5090 `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py` then `npm run verify` (typecheck, generated-asset cleanliness, unit tests): PASS, 2,988 tests, 0 warnings.
  - `TestBoardJSONGoldenParity` (Go projection vs TS assembly of the golden step fixture `frontend/src/board-json/testdata/golden-steps.json`, no regeneration flag): PASS within the full w5090 `go test ./internal/wsdashboard/` run (705.433s).
  - w5090 `go test -tags browser ./internal/wsdashboard/ -run '^TestBoardJSON'` (metrics excluded): `TestBoardJSONPatcherBrowser` (per-step DOM-tree parity between the patched live section and legacy SSR topic HTML, with only client-owned draft/pill state normalized, so `<wb:answers>` / `readAnswers` selectors see identical item markup; there is no separate `readAnswers` round-trip test) and `TestBoardJSONLiveBrowser/{sse,ws}` (section/item/input/iframe identity `===`, focus, selection, IME composition, draft option and unsent text preserved across log appends, header/state/ETA and relation-chip updates with zero topic renders; settle/delete conflict deferral; retry; stale-`base_rev` and missing-hash atomic rejection with snapshot recovery; resume; mid-stream downgrade; opt-out; unsupported source): PASS. The Live fixture's deliberate legacy reset is acknowledged through the pill (`82951bc604`) because it stages behind read state.
  - `TestBoardHistoryGapRewriteBrowser` (legacy and keyed; a reader scrolled to a row hydrated from a non-lazy history gap; the source rewrites that row while the canonical shown rows stay byte-identical): PASS x3 (16.617s). With the `6622e9e8f0` shortcut fix reverted on w5090 it fails at "exposed hydrated history rewrite must stage behind the pending pill (legacy)".
- **Decisions:**
  - Framed `<ws:view>` slots route through the existing `boardSheetFrame` lifecycle rather than bypassing the whole topic; the earlier topic-wide bypass suppressed protected-item deletion conflicts.
  - Goal 3 says "preserving ... staging/read-state guards". The keyed path keeps the shared read-state guard (exposed rows whose shown bytes change stage behind the pill). It replaces legacy's whole-topic editor/popup/note holds with keyed identity protection and conflict deferral, because those holds exist only to stop a legacy swap from replacing the protected nodes.
  - Residual (minor, cosmetic): when an editor holds a topic while loaded history pages exist and an entry-membership change crosses them, the keyed patch keeps its canonical rows rather than handing off to the history lifecycle's replay. Page and system-run boundaries may then differ from a fresh legacy replay; no content or draft is lost.
  - Structural cases the keyed patcher does not own (topic order/membership, removed topics, panel version swaps) fall back to the legacy lifecycle and are counted in `slowReasons` (`overview`, `coalesced`, `missing`, `virtual`, `framePending`, `shell`, `order`, `removed`, `panelVersion`, `history`, `projection`) so regressions are observable.

### Phase 3: Immutable rich-panel & reply reuse, pairing/history/sheet integration, and measured acceptance (Go + TS + Playwright)

**Goals:**
1. Wire immutable `panel`, `panel_diff`, `reply`, and `framed_doc` fragments from `content_dict` into the TypeScript topic renderer through a single controlled insertion helper (which also runs Mermaid/math hydration on newly inserted fragment roots per (2694)), keeping client fragment cache eviction aligned with `261208`'s virtual-topic LRU and doc-frame caps (pending 261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds; prerequisite Phase 3 specifies 20 topics and a protected-frame-aware soft cap of 12 frames).
2. Preserve all rich-content and navigation contracts under keyed updates:
   - **Reply/panel pairing (`page-pair.tmpl:1`):** Pairing transitions re-place existing reply/panel nodes without regenerating unchanged bodies and without duplicating `eN` or `pN` anchors.
   - **Fullscreen/sheet & double-buffer frame continuity (`dashboard-board-sheetkeep.js:115,147`):** Unchanged rich content leaves connected iframes untouched (`===`); changed rich content routes through the existing sheet/frame swap and double-buffer lifecycle at final sheet dimensions.
   - **Navigation & history (`stream-navigation.js:4,46,80,125`, `dashboard-board.js:523`):** Preserve `eN`/`pN` deep links, historical version links, `item-`/`check-` targets, disclosure open states, folded system runs, lazy history hydration, closed-topic pagination reconciliation, `data-relay` image relay, and `content-visibility` (zero full-board layout reads or hidden materialization on counter/metadata updates).
3. Run measured acceptance on a history-heavy multi-topic board with mounted `<ws:view>` frames comparing legacy `topics=1` against `board_json_v1=1` across:
   - Server `renderTopicHTML` call count and render duration per log/metadata/item mutation
   - Wire delta payload bytes per mutation
   - Client parsed DOM node count / DOM mutation count per update
   - Connected iframe identity retention, active note focus/IME retention, and scroll stability
   - Renderer memory ceiling under sustained update churn (bounded `content_dict` eviction; no unbounded growth)
   - Note: Proving the small-mutation contract does not require first-load latency improvement as a gating prerequisite, though first-load regression must stay bounded and reported.

**Verification:**
- Playwright tests covering reply-panel pairing transitions (anchor uniqueness for `eN`/`pN`), fullscreen sheet open during same-topic log append (iframe identity `===` and sheet dimensions preserved) and during panel version update (double-buffer swap preserved), deep-link navigation into deferred/folded history, closed-topic pagination persistence across stream deltas, `data-relay` image loading, and Mermaid/math fragments hydrating once on insertion while staying untouched (no re-render) when reused across deltas.
- Full 4-combination T0 end-to-end compatibility suite (SSE + WebSocket) and `go test -race` across affected Go packages (`internal/wswhiteboard`, `internal/wsdashboard`, `internal/mcp`).
- Recorded before/after acceptance metrics table in the Phase 3 `### Result` section covering server render counts, delta bytes, parsed DOM nodes, iframe/focus/scroll stability, and memory bounds.

### Result (480513a249) - 2026-12-11

- **Landed:**
  - Rich integration (`dca5915069`..`bc10ecbdb5`): `frontend/src/board-json/{insert,patch,rich,shell,unchanged}.ts` wire `panel`, `panel_diff`, `reply` and `framed_doc` body fragments through the single `insert.ts` helper, which hydrates Mermaid/math only on newly inserted roots. Retained bodies are keyed by owner + slot position + ref, so equal-content replies keep their own bodies across pair/unpair. Framed docs use the existing `boardSheetFrame` sheet/double-buffer lifecycle; panel version swaps stay on that lifecycle and are counted as `slowReasons.panelVersion`. Unchanged keyed branches skip browser-owned hydrated history.
  - Production acceptance fixes (`f82b914752`): unchanged virtual placeholders are skipped via their retained `data-th` instead of forcing fallback, and the production `<template data-history-images data-board-incarnation>` shell marker has explicit shell ownership with in-place attribute updates.
  - Fixture repair: `board_panel_fullscreen_mermaid_browser_test.go` previously stubbed every `.mjs` as `export {}`; it now serves the real module (`d289f80e3e`), and the adapter treats an incomplete module as opt-out.
  - Measured acceptance (`b337569093`): `internal/wsdashboard/board_json_metrics_browser_test.go` + `testdata/board-json-metrics.browser.cjs` drive one build/daemon in both client modes over both transports. Duration and post-GC heap rows are opt-in via the allowlisted `WS_BOARD_JSON_METRICS=1`; structural invariants (zero topic renders, zero slow fallback, marker and virtual-placeholder retention, iframe/input identity, LRU bounds) assert without it.
  - Acceptance follow-up (`480513a249`): updates that stage behind read state are released through the pill in both modes, and the staged count is reported. A structural assertion, run in every mode, keeps JSON post-GC heap growth across the sustained churn within 1.5 MiB of legacy. Its first measured run exposed a retained input chain, now fixed (Phase 2 Result).
- **Verification:**
  - w5090 `go test -tags browser ./internal/wsdashboard/ -run '^(TestBoardJSON|TestBoardHistoryGapRewriteBrowser|TestBoardPanelFullscreenMermaidBrowser)' -skip '^TestBoardJSONMetricsBrowser$'` on the final HEAD: PASS (105.240s; Live 39.12s, Rich 44.24s, gap rewrite 5.19s, fullscreen Mermaid 8.38s, 0 warning lines). `go test -tags browser ./internal/mcp/ -run '^TestDashboardHistoryWaterfallBrowser$'`: PASS (58.56s; also PASS twice with `-count=2` at 57.12s and 57.94s on `116f85f550`, whose only later change is the adapter getter fix). `TestBoardJSONRichBrowser` covers reply/panel pair and unpair reusing bodies with unique `eN`/`pN` anchors and zero slow updates; a fullscreen sheet kept (`===` shell and iframe, same width/height, zero reloads) across a same-topic append; a panel version update painting the double buffer at the final sheet dimensions; historical-version and deferred/folded-history deep links opening their disclosures; metadata deltas with zero board layout reads and hydrated history untouched; `item-`/`check-` navigation on the keyed path; closed-topic pagination retained across a delta; one `data-relay` image request with the frame reused on append; Mermaid/math hydrated once and untouched (0 mutations) on reuse; virtual churn keeping at most 20 collapsed topics and the unprotected cache within 512 entries / 4 MiB; and incomplete/throwing modules matching opt-out legacy staging.
  - w5090 `WS_BOARD_JSON_METRICS=1 go test -tags browser -count=1 -timeout 60m ./internal/wsdashboard/ -run '^TestBoardJSONMetricsBrowser$' -v` on the final HEAD (`exec_secluding-whisking-grueling`): PASS (1391.21s, 0 warning lines). With the getter fix reverted on w5090, an unmeasured run fails the new heap assertion ("ws JSON post-GC heap stays flat under sustained churn: 13418892/22959720/26991704 vs legacy 12719704/16812888/17125580").
  - w5090 `go test -race -count=1 ./internal/wswhiteboard/ ./internal/wsdashboard/ ./internal/mcp/ -skip TestSessionPageFollowsTheLanguageChoice`, with the Playwright environment exported, on the final Go inputs: PASS (wswhiteboard 1057.057s, wsdashboard 2079.551s, mcp 894.943s; 0 `DATA RACE`, 0 warning lines). An earlier race run on `bc10ecbdb5` lacked that environment and is superseded.
  - Timing parity: full `go test ./internal/wswhiteboard/` took 852.253s on HEAD vs 850.720s on base `945b33ff14`.
  - `npm run verify` on the final HEAD: PASS (2,988 tests, 0 failed, 0 skipped). Its only warning lines are npm's `install-scripts` notice for esbuild's postinstall and test names containing "warn".
  - Broad w5090 `-tags browser` regression check on the final HEAD, run solo (`exec_dispersal-plant-cheating`). With the same filter as the base reference run (`-run '(?i)(board|stream|answers|frame)'`, skipping `TestHeadRenameScript`, `TestFileCardScrollBrowser`, `TestSessionPageFollowsTheLanguageChoice`, plus `TestBoardJSONMetricsBrowser`, which is covered above), HEAD has 26 FAIL lines (tests and subtests). All 26 are among base `945b33ff14`'s 27, none is new, `TestBoardTopicUnitsBrowser` passes on HEAD, and there are 0 warning lines. An earlier full-package run under contention had failed 70 tests outside that filter (companion, conversation, files, gallery, landing, login gate, HUD and others). Rerun solo, 68 of them fail on HEAD and the same 68 fail on base, so none is caused by this branch. No complete full-package run was obtained: the contended run hit its 80-minute go timeout at `TestRailActionsBrowser`, and a later solo run was stopped once the base reference turned out to cover only the filtered set. Tests outside the filter and outside those 70 were not rerun on the final HEAD.
  - T0 four-combination matrix, SSE and WebSocket: new client + JSON server (`TestBoardJSONLiveBrowser/{sse,ws}`, `TestBoardJSONStreams/{sse,ws}`); new client + source without JSON support falls back to legacy (`TestBoardJSONLiveBrowser`, `TestBoardJSONUnsupportedSourceStreams/{sse,ws}`); opted-out client + JSON server (`TestBoardJSONLiveBrowser` opt-out scenario); old client without the capability + new server (`TestBoardJSONStreams` legacy connection). All PASS.
  - Acceptance metrics (final HEAD). Setup: 10 history-heavy topics x 180 logs x 3 panel versions, real folds/gaps, mounted `<ws:view>` frames and a composing note editor; N=12 updates per kind plus 300 sustained metadata updates per mode and transport. WS rows shown; SSE matches within a few bytes (SSE counts event data only, WS includes the JSON envelope). Updates that stage behind read state are released through the pending pill, so every sample measures a visibly applied update.

    | Metric (per update unless noted) | Legacy `topics=1` | `board_json_v1=1` |
    | --- | --- | --- |
    | `renderTopicHTML` calls, log / metadata / item | 1.0 / 1.0 / 1.0 | 0.0 / 0.0 / 0.0 |
    | Topic HTML avg ms, log / metadata / item | 2.6 / 2.9 / 2.2 | 0 |
    | `render/node` calls, log / metadata / item | 23.0 / 23.0 / 19.4 | 6.0 / 2.0 / 4.9 |
    | Panel-body renders | 0 | 0 |
    | Delta payload B, log (WS / SSE) | 34073 / 34041 | 13129 / 13093 |
    | Delta payload B, metadata (WS / SSE) | 34395 / 34363 | 9926 / 9890 |
    | Delta payload B, item (WS / SSE) | 24594 / 24562 | 13438 / 13402 |
    | Updates staged behind the pill (of 12), log / metadata / item | 12 / 12 / 12 | 12 / 0 / 11 |
    | Inserted nodes, log / metadata / item | 716.1 / 728.3 / 543.2 | 80.3 / 34.3 / 105.3 |
    | DOM mutation records, log / metadata / item | 377.6 / 379.4 / 382.6 | 202.4 / 114.0 / 205.8 |
    | Keyed patcher's own inserted / mutations, log / metadata / item | n/a | 3.1 / 14.8, 0.2 / 7.3, 2.8 / 9.9 |
    | JSON patched / slow | n/a | 1.0 / 0.0 (`slowReasons` all zero) |
    | iframe / focus / selection / IME retained (336 updates) | yes / yes / yes / yes | yes / yes / yes / yes |
    | Max scrollTop / reading-anchor drift | 0 px / 0 px | 0 px / 0 px |
    | First load: navigation to populated + initial stream, WS / SSE | 1664.8 / 1507.4 ms | 1499.3 / 1265.3 ms |
    | Initial transfer (cold cache), WS / SSE | 18490877 / 18463931 B | 18803106 / 18774799 B |
    | Post-GC JS heap start / mid / end, WS | 12.74 / 16.84 / 17.20 MB | 13.35 / 17.54 / 17.47 MB |
    | Post-GC JS heap start / mid / end, SSE | 12.62 / 16.75 / 17.14 MB | 13.35 / 17.45 / 17.40 MB |
    | Client fragment cache peak (total) | n/a | 1982878 B / 683 entries |
    | Unprotected LRU peak (caps 4 MiB / 512) | n/a | 1750688 B / 512 entries |
    | Cache at end | n/a | 171 protected + 512 unprotected, 254 evictions |

  - Staging and DOM counts:
    - Log and item updates move the visible `current` row of the read topic, so the shared read-state guard stages them in both modes.
    - Legacy also stages metadata updates, because the fixture keeps a composing note editor open and legacy holds the whole topic for it. The keyed path patches them in place.
    - Released keyed updates are still single keyed patches (patched 1.0, slow 0).
    - The rest of the observed `#bcol` records is non-patcher work around the apply. Compared with the direct log/item apply measured on `281e2d0fa8` before the read-state guard (115.1 / 120.7 records), staging plus pill release adds about 85-87 records per update. Its composition was not broken down further.
  - Memory: before `480513a249`, the same measured run on `116f85f550` ended at 26.98 MB (WS) and 26.80 MB (SSE) JSON post-GC heap. A 30-sample diagnostic showed about +0.92 MB per 30 metadata updates, from the retained input chain. After the fix the JSON heap stays flat through the churn (end below mid) and ends within 0.3 MB of legacy.
  - First-load regression is bounded and reported, not gated, and is noise-dominated on w5090:

    | Run | WS | SSE |
    | --- | --- | --- |
    | This run | -165.5 ms | -242.1 ms |
    | `116f85f550` | +582.2 ms | -33.2 ms |
    | `281e2d0fa8` | +253.5 ms | -30.7 ms |
    | `b337569093` | +587 ms | +59 ms |

    The cost was not profiled separately; the module fetch and canonical-state setup are the new first-load work. Module boot is capped at 1500 ms before legacy takes over. Initial transfer grows by about 1.7%.
  - Wire bytes come from CDP received payloads; topic duration runs from the `render/topic-html` observer until the render closure returns.
- **Decisions:**
  - Structural fallbacks (panel version swap, order, removed topics, history fallback) stay on the legacy lifecycle and are counted in `slowReasons` rather than reimplemented in TS; the measured mutation kinds never hit them.
  - The metrics fixture releases staged updates through the existing pill control instead of suppressing the read-state guard. The guard is product behavior required by Phase 2 Goal 3, and the release path is the one a reader uses.
  - Hard-bounded client memory applies to the unprotected LRU; fragments referenced by canonical or applied state are protected and released by virtual-topic eviction (`forgetApplied`), aligned with 261208's 20-topic virtual LRU and frame soft cap.
  - No native Windows measurement was taken; all numbers come from w5090 headless Chromium.
