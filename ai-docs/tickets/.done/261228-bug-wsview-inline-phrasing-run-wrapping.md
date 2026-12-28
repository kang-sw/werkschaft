---
title: "<ws:view> 세로 플렉스 컨테이너 인라인 문구·레퍼런스 태그 줄바꿈 버그 구조적 수정"
status: todo
type: bug
created: 2026-12-28
updated: 2026-12-28
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d98c5959cb3a2927
sage-review-completeness-reviewed: d98c5959cb3a2927
promoted: 2026-12-28
completed: 2026-12-28
---

# Fix `<ws:view>` Inline Phrasing-Run Splitting in Column-Flex Prose Containers

## Background

In whiteboard `<ws:view>` panels (for example, `<v:compare>` -> `<v:card>` outside `<v:article>`), inline prose containing `<ws:wref .../>` chips breaks onto separate rows and stretches the `.wbref` pill horizontally to its `max-width: 24ch` with empty trailing space.

Verified root cause (`develop@460a7bc3ffa2`):
- `.wbref` is already `display: inline-flex; max-width: 24ch` (`agents-plugin-tool/internal/wswhiteboard/assets/page.css:178-198`, `:283-306`), and Goldmark does not turn it into a block element.
- Outside `<v:article>`, Go leaves `<ws:view>` source byte-identical except resolving `<ws:wref>` tokens to `<a class="wbref">...</a>` without wrapping text runs in `<p>` (`agents-plugin-tool/internal/wswhiteboard/ws_view.go:268-272`, `:350-365`).
- The frontend `<ws:view>` compiler (`agents-plugin-tool/frontend/src/ws-view/compiler-helpers.ts:286-311`, `:332-353`) appends text nodes and compiled inline elements as direct sibling children of `display: flex; flex-direction: column` prose hosts:
  - `.wsv-card-body` (`compiler-tags.ts:471-489`, `ws-view.css:451-456`)
  - `.wsv-deep-body` (`compiler-tags.ts:243-252`, `ws-view-editorial.css:568-576`)
  - `.wsv-beat-prose-box` (`compiler-helpers.ts:332-353`, `ws-view-editorial.css:88-94`; created only for `<v:beat>` and `<v:step>`, `compiler-tags.ts:77`, `:148`)
  - `.wsv-when` and `.wsv-drawer-inner` (`compiler-tags.ts:525-540`, `ws-view.css:526`, `:556`)
  - `.wsv-popover-body` (`compiler.ts:134`, `ws-view.css:550`)
  - `.wsv-tab-panel` (`compiler-tags.ts:431-442`, `ws-view.css:371-376`)
  - `.wsv-figure-body` (`compiler-tags.ts:301-306`, `ws-view-surfaces.css:115-121`)
- In CSS Flexbox (`flex-direction: column`), sibling text nodes become anonymous flex items on their own rows, and each direct `.wbref` becomes its own flex item stretched horizontally by default `align-items: stretch`.
- Corroboration: `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` already carries a chat-only CSS workaround (`:not(:has(> :is(div,section,...))) { display: block }` plus direct-child `.wsv-badge` and `code` rules, added by `3cae0f3fb3`; all three rules match only `.wsv-card-body` and `.wsv-beat-prose-box`, both wrapped hosts) explicitly commenting on this exact flex-column split, which leaves whiteboard frames unfixed and still breaks mixed inline+block bodies in remote chat.

## Decisions

- `(10010)` Schedule as a shared structural `<ws:view>` fix ticket drafted and promoted locally for the `v0.57.2+` execution queue, keeping the `v0.57.1` cutline untouched (`a`).
- `(10011)` Wrap consecutive non-whitespace phrasing/inline runs into a `<p>` block element in the `<ws:view>` compiler for column-flex prose hosts (`v:card` `.wsv-card-body`, `v:deep` `.wsv-deep-body`, editorial `.wsv-beat-prose-box`, `v:when` `.wsv-when`, `v:drawer` `.wsv-drawer-inner`) while keeping block children as direct flex siblings and leaving layout hosts (`v:row`, `v:stack`, tabs, metric rows) unwrapped (`ok`). Rejected: CSS-only `:not(:has(block))` (fails whenever a card mixes inline prose with a block child such as `<ul>`, `<v:kv>`, `<v:callout>`, or `<v:stack>`); global `.wbref { align-self: flex-start }` (fails to stop row splitting and disturbs `.wsv-row` `align-items: center`).
- `(10012)` Retire the duplicate inline-only CSS workaround in `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` in the same change once the shared `<ws:view>` compiler guarantees phrasing-run wrapping across both whiteboard and remote-chat frames (`ok`). Rejected: keeping two diverging mechanisms across whiteboard and remote-chat frames. supersedes 3cae0f3fb3: compiler run wrapping replaces the chat-only CSS; its metric and `v:kv` rules stay.
- `(10013)` Track as standalone single-phase bug ticket `261228-bug-wsview-inline-phrasing-run-wrapping` (T0 transparent: internal DOM phrasing wrapper only, no wire/MCP/store/manifest contract change) promoted directly to `ready/` for `v0.57.2+` execution per `(10010)` and `AGENTS.md` workflow rules (`ok`).
- `(10045)` Extend the `(10011)` host list with the `<v:popover>` body (`.wsv-popover-body`), a prose container like `v:drawer` (`a`). Rejected: also wrapping the `.wsv-view` root (a top-level layout container, where wrapping would regroup stacked top-level `<v:trigger>` and `<v:badge>` siblings); keeping only the five hosts.
- `(10046)` `<v:em>`, `<v:term>` and `<v:trigger>` count as phrasing elements for `(10011)` runs, alongside `<v:badge>`. Basis: `a0b2fdccd2` lists them as phrasing-only tags in the `<v:article>` `<p>` rule, and `3cae0f3fb3` names `v:term` pills and badges as the inline content the chat workaround protects.
- `(10047)` Keep whitespace between two phrasing siblings as a single space inside the run, in every wrapped host. Rejected: dropping whitespace-only text nodes everywhere (adjacent chips would touch; `compileEditorialChildren` does this today at `compiler-helpers.ts:350-354`, while `compileChildren` keeps a space at `:294`).
- `(10049)` Classify compiled output nodes with an explicit phrasing allowlist; every other element is a block. Phrasing: text nodes, `a`, `abbr`, `b`, `br`, `button`, `code`, `del`, `em`, `i`, `img`, `kbd`, `mark`, `s`, `samp`, `small`, `span`, `strong`, `sub`, `sup`, `time`, `u`, `var`. Block-mode math (`data-ws-math="block"`) is a block even on a `span`. Rejected: a block denylist (an unlisted container would be nested inside a `<p>`).
- `(10050)` When a deleted unit's panel-diff anchor sits inside a generated run `<p>`, insert the removed-content snapshot as a sibling of that `<p>` in the prose host, before or after it as the change asks. Rejected: keeping `anchor.parentNode` as the insertion host (`compiler.ts:234-243`), which would nest block snapshots in the `<p>`.
- `(10048)` Extend the host list with the `<v:tab>` panel body (`.wsv-tab-panel`) and the `<v:figure>` body (`.wsv-figure-body`), both ordinary prose bodies. "Tabs" in `(10011)` means only the tab bar and the `.wsv-tabs-wrap` layout around it. The two Mermaid node bodies stay unwrapped as a known residual (see Constraints) (`b`). Rejected: adding all four now (Mermaid node body height feeds diagram layout and needs its own check); adding none (the same prose would flow inline in an attached `<v:when>` but split in a `<v:tab>`).
- `(10051)` In `.wsv-figure-body` only, a direct `<img>` counts as a block and stays a direct flex child. `ws-view-surfaces.css:123-128` already renders figure images as `display: block`, so this keeps their current stretch sizing and the 8px gap. `<svg>` is already a block under `(10049)`. Rejected: wrapping figure images in the run `<p>` (small images would stop stretching, and stacked images would lose their gap).

## Constraints

- **Compatibility tier:** T0 transparent (internal `<ws:view>` DOM wrapping only; no MCP tool, wire, store, event, or manifest surface change).
- **Convention:** `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, bounded DOM/scheduling, fast verification gates).
- **Convention:** `ai-docs/manuals/live-ui-workflow.md` (FE build + package asset sync).
- **Convention:** `ai-docs/manuals/testing.md` (condition-based JS/Playwright waits, no sleeps, fast gates first).
- **Convention:** `ai-docs/manuals/dashboard-style.md` (preserve tonal surfaces and intentional `.wsv-row` / `.wsv-stack` flex layout semantics).
- **Convention:** `ai-docs/manuals/performance.md` (zero extra network/storage work; O(n) single-pass DOM grouping).
- **Convention:** `ai-docs/manuals/shipped-surface-boundary.md` (no downstream-incompatible assumptions).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Do NOT apply global `align-self: flex-start` to `.wbref` in `page.css` (would disturb `.wsv-row` vertical centering without fixing row breaks).
- Do NOT blindly wrap children in layout hosts (`v:row`, `v:stack`, the tab bar and `.wsv-tabs-wrap`, metric rows, grid hosts) whose direct children are intentional flex/grid operands.
- Out of scope: phrasing-run wrapping for direct children of the `<ws:view>` root `.wsv-view` (`compiler.ts:214`), per `(10045)`.
- Known residual, out of scope per `(10048)`: inline prose still splits in the Mermaid node bodies `.wsv-detail-body` (`canvas-detail.ts:62-65`, `ws-view-canvas.css:538`) and `.wsv-tile-detail` (`canvas-detail.ts:444-448`, `ws-view-canvas.css:363-376`). Wrapping them needs a separate diagram-layout check. Do not edit `canvas-detail.ts` here.
- Preserve existing `<v:article>` paragraph-preserving Markdown behavior (`ws_view.go:489-500`, `:845-856`) and existing `<v:lead>` / `<v:callout>` / `<v:kv>` contracts.

## Prior Decisions

- 3cae0f3fb3 (2026-12-14, commit): "Inline-only bodies become display:block via :not(:has(> block children)), so bodies with block children keep the flex-column gap layout" — bearing: constrains
- 3cae0f3fb3 (2026-12-14, commit): "Rejected: editing ws-view.css (whiteboard regression risk, outside this slice)" — bearing: constrains
- a0b2fdccd2 (2026-12-02, commit): "Preserve single-paragraph <p> wrappers in <v:article> block containers so inline nodes inside flex-column <v:*> elements do not stack vertically" — bearing: supports
- 261224-refactor-split-frontend-ts-wave2-batch1 (2026-12-24, commit e64ae0faf3): "Kept v:popover and its global.requestAnimationFrame call inline inside createView.compileElementInner in compiler.ts so internal/frontendcontract/testdata/allowlist.tsv:28 stays exact" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/ws-view/compiler-helpers.ts, frontend/src/ws-view/compiler-tags.ts, frontend/src/ws-view/compiler.ts, frontend/src/remote-chat/view-frame.ts, tests; internal/wswhiteboard/assets/ws-view.css only if run spacing needs it |
| scope.surface | internal | compiled view DOM only; no MCP, wire, store or manifest change (decision 10013) |
| scope.new_public_symbol | no | the grouping helper is internal to frontend/src/ws-view |
| scope.new_type_contract | no | no new type is named; the existing internal CompilerRuntime interface is compiler-helpers.ts:26-60 |
| scope.test_surface | existing | frontend/src/ws-view/runtime.test.ts, frontend/src/remote-chat/view-frame.test.ts, internal/wswhiteboard/testdata/ws-view.browser.cjs |
| complexity.reuse_points | confirmed | compileChildren compiler-helpers.ts:286-312, compileEditorialChildren :332-416 |
| complexity.side_effect_risk | moderate | one compiler feeds whiteboard panels and remote-chat frames; wrapped text also picks up the .wsv-view p rules |
| risk.correctness | moderate | runs must handle whitespace, unknown-tag fragments, portaled popovers, attached v:when panels, figure images and panel-diff insertion anchors |
| risk.fit | low | matches the p wrapping a0b2fdccd2 already applies inside v:article |
| risk.test | moderate | chip geometry needs a Chromium assertion; the unit suites use a fake DOM without layout |
| risk.security_or_contract | low | grouping runs on nodes already sanitized in compiler.ts:151-205 |

## Phases

### Phase 1: Compiler phrasing-run wrapping, remote-chat workaround retirement, and regression coverage

- Add an opt-in phrasing-run grouping helper in `agents-plugin-tool/frontend/src/ws-view/compiler-helpers.ts` that wraps each consecutive non-whitespace phrasing/inline run (the `(10049)` allowlist, which covers `.wbref` and compiled `<v:badge>`, `<v:em>`, `<v:term>` and `<v:trigger>`) in a `<p>` element while appending every other element directly as a flex sibling, and ignoring whitespace-only text nodes between block siblings. Whitespace between two phrasing siblings stays in the run as one space `(10047)`.
- Compiler facts the helper must respect: unknown tags compile to a `DocumentFragment` that can hold both inline and block nodes, or nothing (`compiler.ts:160-164`), so classify its children and ignore empty fragments; `<v:popover>` output is portaled and never appended to the host, and it anchors to the previous compiled sibling (`compiler.ts:134-145`), so it must neither end a run nor anchor to the generated `<p>`; `<v:tabs>` absorbs matching following `<v:when>` siblings (`compiler-helpers.ts:303-309`, `:407-413`); `<v:card>` appends its body only when the body has child nodes (`compiler-tags.ts:488`).
- Wrapped text picks up existing paragraph rules: `.wsv-view p` and `p + p` (`ws-view.css:217-223`), `.wsv-deep-body p` (`ws-view-editorial.css:593-597`), and, inside `<v:article>`, `.wsv-beat-prose-box > p:not(.wsv-beat-lead)` (`ws-view-editorial.css:164-169`).
- Wire the opt-in prose-host helper at the column-flex prose destinations in `agents-plugin-tool/frontend/src/ws-view/compiler-tags.ts`, `compiler-helpers.ts` and `compiler.ts`: `v:card` (`.wsv-card-body`), `v:deep` (`.wsv-deep-body`), editorial prose box (`.wsv-beat-prose-box`), `v:when` (`.wsv-when`), `v:drawer` (`.wsv-drawer-inner`), `v:tab` (`.wsv-tab-panel`), `v:figure` (`.wsv-figure-body`, with the `(10051)` image rule, inside the existing `svgContextDepth` scope), and `v:popover` (`.wsv-popover-body`, edited in place in `compiler.ts`). Keep `v:row`, `v:stack`, and other layout hosts using unwrapped direct children, including the shared `<v:when>` panel `.wsv-tabs-when-panel` (`compiler-helpers.ts:240-245`), which reuses the `.wsv-tab-panel` class but holds only `<v:when>` elements.
- Apply `(10050)` where `compiler.ts:234-243` resolves deleted-unit anchors: move both `insertHost` and the `insertBefore`/`insertAfter` reference to the generated `<p>` level. `panel-diff.js:253-258` ignores a reference whose parent is not the host and appends the snapshot at the end. `<v:badge>` and `<v:trigger>` are diff units (`agents-plugin-tool/internal/wswhiteboard/ws_view_diff.go:54`).
- Sibling triggers or badges in a wrapped host change from stacked rows to one inline run, and lose the host's flex gap when the line wraps. If the visual check shows tight spacing, add a scoped rule in `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css` that matches only generated run `<p>` elements (mark them with an internal class if needed); add no inline styles. `3cae0f3fb3` ruled out `ws-view.css` only for its own chat-only change.
- Remove the now-redundant inline-only workaround in `agents-plugin-tool/frontend/src/remote-chat/view-frame.ts:150-155` (keeping the rest of `view-frame.ts` intact for chat-specific sizing/metrics).
- Rebuild frontend assets (`node frontend/build.mjs --install` / `npm run --prefix frontend verify` / package asset generation per `frontend-authoring.md`).
- Add unit/DOM tests covering:
  1. Inline-only `<v:compare>` -> `<v:card>` containing prose + `<ws:wref>` (verified wrapped in `<p>`, single inline flow, no bare `.wbref` direct child of `.wsv-card-body`).
  2. Mixed inline+block `<v:card>` (prose + `<ws:wref>` followed by `<ul>` or `<v:kv>` or `<v:callout>` or `<v:stack>`): phrasing run wrapped in `<p>`, block child stays a direct sibling, no empty whitespace `<p>` nodes emitted.
  3. `<v:deep>`, `<v:beat>` and `<v:step>` (`.wsv-beat-prose-box`), `<v:when>`, `<v:drawer>`, `<v:popover>`, `<v:tab>`, and `<v:figure>` with inline prose + `<ws:wref>`.
  4. Layout hosts (`<v:row>`, `<v:stack>`, the tab bar, the attached `<v:when>` panel `.wsv-tabs-when-panel`), the `.wsv-view` root, and the Mermaid node bodies keep direct children unwrapped.
  5. Remote chat: source passed through `applyViewFallbacks` and the real compiler wraps prose with `<v:badge>`, `<code>` and `<v:term>` (inline-only and mixed), and `VIEW_FRAME_BASE_CSS` no longer contains the three removed rules. The chat path has no `<ws:wref>` handling, so do not use chips here.
  6. `<v:trigger>` followed by `<v:popover>` in the middle of prose: the run stays one `<p>` and the popover anchors to the trigger.
  7. `(10047)` and `(10049)`: adjacent chips keep one space in `<v:step>`; `<b>` and `<i>` stay in the run; `<dl>`, `<hr>` and a `<span data-ws-math="block">` stay direct children; an unknown tag holding inline and block nodes is split correctly.
  8. `(10050)`: a card deleted just before a `<v:trigger>` in a `<v:when>` resolves to the prose host with `insertBefore` set to the generated `<p>`; the `after` case sets `insertAfter` to that `<p>`.
  9. `(10051)`: in a `<v:figure>`, direct `<img>` and `<svg>` elements stay direct children of `.wsv-figure-body` while a neighbouring prose run is wrapped.
- Add a targeted browser layout assertion (in `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.browser.cjs` or targeted `-tags browser -run` test) confirming `<ws:wref>` inside a `<v:compare><v:card>` shares the same line bounding-box vertical center as adjacent text and renders at intrinsic label width (not stretched to `24ch` / full card width), for both inline-only and mixed inline+block cards.
- Check visually a card with several triggers and one with several badges, in dark and light themes.

### Result (f66482dc61) - 2026-12-28

- The compiler groups sanitized inline runs in the eight prose hosts. It preserves single spaces between inline siblings, keeps blocks and figure images direct, anchors popovers to the preceding element and places deleted snapshots beside the generated paragraph. The three remote-chat workaround rules were removed. Layout hosts, the view root and the two Mermaid node bodies retain their prior behavior.
- Wrapped triggers and badges touched vertically in the first Chromium captures. A margin scoped to direct controls in generated paragraphs separated them in both final themes. This is a T0 change to compiled DOM and styling only.
- On `wsl-build`, the frontend build produced 107 bundles. Package generation and `--check` passed. The focused compiler and chat suites passed 47/47. `npm run --prefix frontend verify` passed with 8,819 passes, 5 skips and no warnings. The remote checkout needed `site/remote` and the midwater mockup fixtures for the full suite.
- Untagged Go checks passed for `wswhiteboard` (3,586 passes, 6 skips, including CSS and asset checks among the passes) and `frontendcontract` (213 passes). Both wait ratchets, Windows static guards and Linux and Windows `go vet ./...` passed with no baseline changes.
- Headless `TestWSViewBrowser` passed with zero skips on ANGLE D3D12 (NVIDIA GeForce RTX 5080). In both themes the inline and mixed cards each measured 53.86 px for both actual and intrinsic chip width, with a 1.45 px center offset from neighboring text. The existing Mermaid fixtures logged 15 unresolved-target warnings. Each remote job emitted one SSH transport warning.
- Four independent large read-only reviews of `fe417c187b..f66482dc61` recorded clean receipts with zero Critical or Important findings. Optional follow-ups are to consolidate the editorial append branches and add assertions for control spacing and fragment-to-popover anchoring.

## Verification

Run commands from `agents-plugin-tool/`.

- `node frontend/build.mjs --install` and `npm run --prefix frontend verify` pass.
- Frontend asset sync (`python3 scripts/generate-package-assets.py` / `internal/frontendcontract`) passes with zero drift.
- Targeted unit tests pass: `node --test frontend/src/ws-view/runtime.test.ts frontend/src/remote-chat/view-frame.test.ts`.
- Targeted untagged Go tests (`go test ./internal/wswhiteboard/... ./internal/frontendcontract/...`) pass.
- Targeted browser test (`go test -tags browser -run '^TestWSViewBrowser$' ./internal/wswhiteboard`, which runs `testdata/ws-view.browser.cjs`) verifies inline bounding-box geometry for `<v:compare><v:card>` + `<ws:wref>` (inline-only and mixed).
