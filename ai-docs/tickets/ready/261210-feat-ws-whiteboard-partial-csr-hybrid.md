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
