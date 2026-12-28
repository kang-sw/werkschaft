---
title: "<ws:view> 세로 플렉스 컨테이너 인라인 문구·레퍼런스 태그 줄바꿈 버그 구조적 수정"
status: todo
type: bug
created: 2026-12-28
updated: 2026-12-28
---

# Fix `<ws:view>` Inline Phrasing-Run Splitting in Column-Flex Prose Containers

## Context

In whiteboard `<ws:view>` panels (for example, `<v:compare>` -> `<v:card>` outside `<v:article>`), inline prose containing `<ws:wref .../>` chips breaks onto separate rows and stretches the `.wbref` pill horizontally to its `max-width: 24ch` with empty trailing space.

Verified root cause (`develop@460a7bc3ffa2`):
- `.wbref` is already `display: inline-flex; max-width: 24ch` (`agents-plugin-tool/internal/wswhiteboard/assets/page.css:178-198`, `:283-306`), and Goldmark does not turn it into a block element.
- Outside `<v:article>`, Go leaves `<ws:view>` source byte-identical except resolving `<ws:wref>` tokens to `<a class="wbref">...</a>` without wrapping text runs in `<p>` (`agents-plugin-tool/internal/wswhiteboard/ws_view.go:268-272`, `:350-365`).
- The frontend `<ws:view>` compiler (`agents-plugin-tool/frontend/src/ws-view/compiler-helpers.ts:286-311`, `:332-353`) appends text nodes and compiled inline elements as direct sibling children of `display: flex; flex-direction: column` prose hosts:
  - `.wsv-card-body` (`compiler-tags.ts:471-489`, `ws-view.css:451-456`)
  - `.wsv-deep-body` (`compiler-tags.ts:243-252`, `ws-view-editorial.css:568-576`)
  - `.wsv-beat-prose-box` (`compiler-helpers.ts:332-353`, `ws-view-editorial.css:45-99`)
  - `.wsv-when` and `.wsv-drawer-inner` (`compiler-tags.ts:525-540`, `ws-view.css:526`, `:556`)
- In CSS Flexbox (`flex-direction: column`), sibling text nodes become anonymous flex items on their own rows, and each direct `.wbref` becomes its own flex item stretched horizontally by default `align-items: stretch`.
- Corroboration: `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` already carries a chat-only CSS workaround (`:not(:has(> :is(div,section,...))) { display: block }`) explicitly commenting on this exact flex-column split, which leaves whiteboard frames unfixed and still breaks mixed inline+block bodies in remote chat.

## Decisions

- `(10010)` Schedule as a shared structural `<ws:view>` fix ticket drafted and promoted locally for the `v0.57.2+` execution queue, keeping the `v0.57.1` cutline untouched (`a`).

## Open Decision Queue

Last ID: (10013)

- (10011) [open] [technical] Wrap consecutive non-whitespace phrasing/inline runs into a `<p>` block element in the `<ws:view>` compiler for column-flex prose hosts (`v:card` `.wsv-card-body`, `v:deep` `.wsv-deep-body`, editorial `.wsv-beat-prose-box`, `v:when` `.wsv-when`, `v:drawer` `.wsv-drawer-inner`) while keeping block children as direct flex siblings and leaving layout hosts (`v:row`, `v:stack`, tabs, metric rows) unwrapped over CSS-only `:not(:has(block))` (which fails whenever a card mixes inline prose with a block child such as `<ul>`, `<v:kv>`, `<v:callout>`, or `<v:stack>`) or global `.wbref { align-self: flex-start }` (which fails to stop row splitting and disturbs `.wsv-row` `align-items: center`).
- (10012) [open] [technical] Retire the duplicate inline-only CSS workaround in `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` in the same change once the shared `<ws:view>` compiler guarantees phrasing-run wrapping across both whiteboard and remote-chat frames over keeping two diverging mechanisms.
- (10013) [open] [announced] Track as standalone single-phase bug ticket `261228-bug-wsview-inline-phrasing-run-wrapping` (T0 transparent: internal DOM phrasing wrapper only, no wire/MCP/store/manifest contract change) promoted directly to `ready/` for `v0.57.2+` execution per `(10010)` and `AGENTS.md` workflow rules.

## Constraints

- **Compatibility tier:** T0 transparent (internal `<ws:view>` DOM wrapping only; no MCP tool, wire, store, event, or manifest surface change).
- **Convention:** `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, bounded DOM/scheduling, fast verification gates).
- **Convention:** `ai-docs/manuals/live-ui-workflow.md` (FE build + package asset sync).
- **Convention:** `ai-docs/manuals/testing.md` (condition-based JS/Playwright waits, no sleeps, fast gates first).
- **Convention:** `ai-docs/manuals/dashboard-style.md` (preserve tonal surfaces and intentional `.wsv-row` / `.wsv-stack` flex layout semantics).
- **Convention:** `ai-docs/manuals/performance.md` (zero extra network/storage work; O(n) single-pass DOM grouping).
- **Convention:** `ai-docs/manuals/shipped-surface-boundary.md` (no downstream-incompatible assumptions).
- Do NOT apply global `align-self: flex-start` to `.wbref` in `page.css` (would disturb `.wsv-row` vertical centering without fixing row breaks).
- Do NOT blindly wrap children in layout hosts (`v:row`, `v:stack`, tabs, metric rows, grid hosts) whose direct children are intentional flex/grid operands.
- Preserve existing `<v:article>` paragraph-preserving Markdown behavior (`ws_view.go:489-500`, `:845-856`) and existing `<v:lead>` / `<v:callout>` / `<v:kv>` contracts.

## Phases

### Phase 1: Compiler phrasing-run wrapping, remote-chat workaround retirement, and regression coverage

- Add an opt-in phrasing-run grouping helper in `agents-plugin-tool/frontend/src/ws-view/compiler-helpers.ts` that wraps each consecutive non-whitespace phrasing/inline run (text nodes plus phrasing elements such as `.wbref`, `<a>`, `<span>`, `<code>`, `<strong>`, `<em>`, `<v:badge>`, `<small>`, `<sub>`, `<sup>`, `<mark>`, `<kbd>`, `<br>`) in a `<p>` element while appending block elements (`<p>`, `<div>`, `<section>`, `<ul>`, `<ol>`, `<pre>`, `<table>`, `<details>`, `<figure>`, `<blockquote>`, headings, compiled block `<v:*>` containers) directly as flex siblings, and ignoring whitespace-only text nodes between block siblings.
- Wire the opt-in prose-host helper at the column-flex prose destinations in `agents-plugin-tool/frontend/src/ws-view/compiler-tags.ts` and `compiler-helpers.ts`: `v:card` (`.wsv-card-body`), `v:deep` (`.wsv-deep-body`), editorial prose box (`.wsv-beat-prose-box`), `v:when` (`.wsv-when`), and `v:drawer` (`.wsv-drawer-inner`). Keep `v:row`, `v:stack`, and other layout hosts using unwrapped direct children.
- Remove the now-redundant inline-only workaround in `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` (keeping the rest of `view-frame.ts` intact for chat-specific sizing/metrics).
- Rebuild frontend assets (`node frontend/build.mjs --install` / `npm run --prefix frontend verify` / package asset generation per `frontend-authoring.md`).
- Add unit/DOM tests covering:
  1. Inline-only `<v:compare>` -> `<v:card>` containing prose + `<ws:wref>` (verified wrapped in `<p>`, single inline flow, no bare `.wbref` direct child of `.wsv-card-body`).
  2. Mixed inline+block `<v:card>` (prose + `<ws:wref>` followed by `<ul>` or `<v:kv>` or `<v:callout>` or `<v:stack>`): phrasing run wrapped in `<p>`, block child stays a direct sibling, no empty whitespace `<p>` nodes emitted.
  3. `<v:deep>`, `<v:step>` / `.wsv-beat-prose-box`, `<v:when>`, and `<v:drawer>` with inline prose + `<ws:wref>`.
  4. Layout hosts (`<v:row>`, `<v:stack>`) keep direct children unwrapped.
  5. Remote-chat view frame still renders inline prose + `<ws:wref>` (both inline-only and mixed) without the removed CSS workaround.
- Add a targeted browser layout assertion (in `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.browser.cjs` or targeted `-tags browser -run` test) confirming `<ws:wref>` inside a `<v:compare><v:card>` shares the same line bounding-box vertical center as adjacent text and renders at intrinsic label width (not stretched to `24ch` / full card width).

## Verification

- `node frontend/build.mjs --install` and `npm run --prefix frontend verify` pass.
- Frontend asset sync (`generate-package-assets.py` / `internal/frontendcontract`) passes with zero drift.
- Targeted unit tests for `frontend/src/ws-view` and `frontend/src/remote-chat` pass.
- Targeted untagged Go tests (`go test ./internal/wswhiteboard/... ./internal/frontendcontract/...`) pass.
- Targeted browser test (`go test -tags browser -run ... ./internal/wswhiteboard`) verifies inline bounding-box geometry for `<v:compare><v:card>` + `<ws:wref>` (inline-only and mixed).
