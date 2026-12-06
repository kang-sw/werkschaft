---
title: "임베디드 채팅·ws:view 통합 다단 오버레이 탈출(Breakout) 브로커 리팩터링"
sage-review-design: completed
sage-review-completeness: completed
related:
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: "shares the Rig Studio top-document Escape chain; the second to land registers broker overlays as a step-1 modal in it"
  261115-feat-ws-whiteboard-agent-card: "adds a nested session iframe inside a board card; the second to land registers card iframes as broker child frames"
sage-review-design-reviewed: 8211105c9b5c44ef
sage-review-completeness-reviewed: 8211105c9b5c44ef
completed: 2026-12-07
---

# Unified Multi-Hop Iframe Overlay Breakout Broker (`WsOverlayBroker`)

## Background

Werkschaft hosts session conversations inside compact/embedded iframes across multiple top-level surfaces:

```text
Top Host (Rig Studio / Companion Messenger / Dashboard Shell / Standalone Dashboard)
  └─ L1: Session conversation iframe (/s/<reply-id>?frame=1[&compact=1][&studio=1])
       └─ L2: Opaque-origin sandboxed document / <ws:view> iframe
              (sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox")
```

Dashboard Shell uses framed sessions without requiring compact mode; Companion Messenger adds compact mode (agents-plugin-tool/internal/wsdashboard/page_routes.go#L393-L418; agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js#L388-L388).

Currently, overlay breakout is fragmented by feature:
- **Images** already traverse `L2 -> L1 -> Top`: `doc-frame.js` posts `wbDoc: "view", kind: "img"`, `viewer.js` (`requestImage`) posts `wsImageViewer: "open"` up to `window.parent` with a 150ms local fallback, and each host (`studioImageViewer` in Rig Studio, `dashboard-companion-messenger-control.js` in Companion Messenger, `dashboard-shell-bridge.js` in Dashboard Shell) wires its own image-only listener.
- **Live `<ws:view>` Mermaid diagrams** stop at L1: `doc-frame.js` (`wbDocExpandDiagram`) posts `diagram-open` to L1, and `viewer.js` (`openDiagram`) immediately acknowledges L2 and mounts a fresh sandboxed fullscreen overlay inside L1's own `document.body` (`position: fixed; inset: 0`). Because there is no outward relay, live diagrams escape L2 only to remain trapped inside the narrow compact chat iframe (Rig Studio / Companion Messenger).
- **Legacy SVG lightbox** (`viewer.js` `kind: "svg"` and direct SVG clicks) and **framed card/code/diff/board-panel/file-pane maximize overlays** (`cards-sheet.js`, `.fpane[data-max]`, Git diff window) likewise mount locally in L1 without breaking out.

Adding one-off per-feature `postMessage` relays (`wsDiagramViewer`, `wsSvgViewer`, `wsDiffViewer`, etc.) to every host causes ongoing whack-a-mole regressions whenever a new host or overlay surface is added. This ticket replaces bespoke per-feature parent relays with a single shared multi-hop overlay broker (`WsOverlayBroker`) so every fullscreen/preview surface breaks out consistently across arbitrary registered iframe nesting depths.

## Decisions

### D1. Unified Category A Breakout Scope (`(2526)=a`)
- **Decision:** Unify all **Category A (Fullscreen / Lightbox / Large Preview)** surfaces onto a single shared multi-hop `WsOverlayBroker`:
  1. Markdown/attachment/thumbnail images (migrated onto the broker; legacy `wsImageViewer` host boilerplate retired once all registered hosts use the broker).
  2. Live `<ws:view>` Mermaid diagram fullscreen (escaping `L2 -> L1 -> ... -> Top` and rendering in a fresh opaque-origin sandboxed iframe at the topmost eligible host, giving Mermaid detail popovers and side-sheets the full outer viewport).
  3. Legacy SVG lightbox (`kind: "svg"` and direct SVG clicks).
  4. Framed card/code/diff/board-panel/HTML-mockup-panel maximize overlays (`cards-sheet.js` `data-max` / panel fullscreen, `.fpane[data-max]`, Git diff window) when triggered inside an embedded session iframe.
- **Explicitly Out of Scope (Stay Local):**
  - **Category B (Modal Dialogs):** Native `<dialog>.showModal()` surfaces (`confirm.js`, slash-command argument dialog, lead permission dialog) stay local in this ticket to avoid coupling live form state across cross-frame messaging.
  - **Category C (Anchored Menus & Inline Disclosures):** Slash/mention popovers (`.wsm-pop`), harness/model pickers, attachment capsules (`.icapsule-pop`), HUD tooltips, voice meeting menu, `<v:drawer>`, inline `<v:term>`, and inline `<v:popover>` remain local, keeping their existing in-document placement unchanged.
- **Rejected Alternatives:**
  - *Category A + B together:* Broadens risk into interactive form-bound `<dialog>` flows; deferred unless compact dialog clipping requires its own ticket.
  - *Broker + only Image/Diagram/SVG in Phase 1 while deferring card/diff/panel to a separate future ticket:* Leaves framed card/diff/panel surfaces trapped and continues whack-a-mole across tickets.
  - *Feature-specific parent `postMessage` handlers:* Forces every host (`Rig Studio`, `Companion Messenger`, `Dashboard Shell`) to duplicate handlers per overlay type.
  - *DOM iframe reparenting:* Explicitly rejected in commit `c2acc9e11` because moving a live iframe across documents/nodes reloads its browsing context and destroys runtime state.
  - *Native Browser Fullscreen API (`requestFullscreen()` / `allowfullscreen`):* Switches to OS-level fullscreen, conflicts with app UX, requires activation/permission delegation across every iframe hop, and does not fit in-window modal overlays.

### D2. Shared Multi-Hop `WsOverlayBroker` Protocol & Lifecycle
- **Decision:** Introduce one shared broker module with a single host registration primitive and a versioned hop-by-hop `postMessage` protocol (`wsOverlay`, `v: 1`):
  - **One-time host registration:** Each outer host (`Rig Studio`, `Companion Messenger`, `Dashboard Shell`, standalone `Dashboard`) registers its trusted child `iframe` window(s) once with the broker rather than wiring per-feature listeners.
  - **Hop-by-hop bubbling (`L2 -> L1 -> ... -> Top`):** Each intermediate framed document forwards eligible overlay requests to its own `window.parent` when framed, separating routing **acceptance** (`accepted`) from final presentation **outcome** (`opened` / `rejected`). A short local fallback timer fires only if no parent accepts within the routing window OR if the parent chain explicitly rejects, eliminating premature 150ms fallback races on multi-hop hops.
  - **Bi-directional lifecycle routing:** `close`, `cancel`, `source-replaced` (live panel append / rebind), `Escape` key priority, inert/scroll-lock coordination, and focus restoration route back cleanly through the ownership chain to the originating trigger.
  - **Preserve existing lifecycle invariants:**
    - Live `<ws:view>` diagram overlays continue to render inside a fresh opaque-origin sandboxed iframe (`c2acc9e11`; modal view state remains a snapshot session without reverse state sync).
    - Fullscreen persistence across appended panel versions and cleanup on rebind (`4f90ad8fa`, `5ddef8c95`) remain intact.
    - Active `<dialog>` top-layer mounting (`viewer.js` modal dialog host check) remains intact when an overlay opens above an active native dialog.
  - **Module placement:** The broker is a new independent module, so it is TypeScript ESM under `agents-plugin-tool/frontend/src/` compiled into `generated/` (`frontend-typescript.md`). Classic-script consumers (`viewer.js`, the concatenated `cards-sheet.js` IIFE fragment kept intact per `261127-refactor-split-oversized-multi-responsibility-files`, `dashboard-shell-bridge.js`, the Messenger control) reach it through a `window.WsOverlayBroker` global the module publishes, looked up when the triggering event fires rather than at script load. When the global is absent (deferred module not yet loaded, or a page that does not load it), the caller renders locally exactly as today.
  - **Retire obsolete host boilerplate:** Remove the bespoke image-only host adapters (`studioImageViewer` in Rig Studio, image-only branch in `dashboard-companion-messenger-control.js`, image-only branch in `dashboard-shell-bridge.js`) once all hosts register through `WsOverlayBroker`, keeping any additive backward-compatible receiver shim only where needed for T0 safety.

### D3. Security Boundary for Sandboxed (`L2`) Content
- **Decision:** Opaque-origin sandboxed `<ws:view>` / `doc-frame` iframes (`L2`) must NEVER submit arbitrary trusted HTML, privileged URLs, or sandbox flags directly to a top-level host.
  - The immediate `L1` parent verifies `event.source` against its own registered `iframe.doc-frame` elements, reads the authoritative `srcdoc` and `sandbox` attribute from the DOM element itself, validates bounded payload size/kind, and forwards a typed descriptor (`kind: "diagram"` / `"sandbox-doc"`) up the authenticated same-origin `L1 -> Top` broker chain.
  - Every `L1 -> Top` hop verifies exact `event.origin === window.location.origin` and exact `event.source` membership in the host's registered child frame set.
  - The top-level renderer ALWAYS mounts `diagram` / `sandbox-doc` descriptors inside a fresh opaque-origin sandboxed iframe (`sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"`, without `allow-same-origin`) and renders images strictly as validated `<img>` elements — never injecting child-provided HTML/SVG into privileged host DOM.
  - The exact-origin rule governs broker hops only. The fresh opaque modal frame the host itself mounts posts `diagram-ready` / `diagram-close` (and its Escape-to-close) with origin `"null"`; the mounting host keeps the existing dedicated channel check (`event.source === modal.frame.contentWindow` plus `docKey`, as `viewer.js` does today) for it, and forwards the L2-supplied `snapshot` (diagram index, title, view) into `diagram-init`, which is safe because it only enters the sandbox.
  - `frame-expand` (D6) carries no content or geometry from the child: a hop acts only on the iframe element it verified as `event.source`, and only same-origin registered L1 frames may send it (an L2 opaque-origin frame cannot).

### D4. Compatibility Tier (`T0`)
- **Decision:** **T0 (Transparent)** across daemon/plugin versions.
  - All `wsOverlay` messages are transient browser-runtime `postMessage` frames between loaded pages; no MCP tool schema, `/mcp` hello, on-disk store, tracker event, or config manifest field changes.
  - If a framed child sends a `wsOverlay` request to an older host that does not recognize it, the child's bounded timeout falls back cleanly to local rendering (existing behavior).
  - Images break out on older hosts today, so the image path keeps that: when a framed image request gets no `accepted` within the routing window, the child sends the legacy `wsImageViewer: "open"` request with its existing bounded fallback before rendering locally. Diagram, SVG, and maximize surfaces render locally in L1 today, so local fallback on an older host is unchanged behavior.

### D5. Execution Track (`(2527)=a`)
- **Decision:** Land via a formal `ready/` ticket executed through `/lead-run` (cross-module refactor spanning `wswhiteboard`, `wsdashboard`, Rig Studio TypeScript frontend, and L2->L1->Top Chromium E2E).

### D6. Live Card / Panel / File / Diff Maximize Breaks Out by Host-Side Frame Expansion
- **Decision:** The live L1-owned maximize surfaces (card sheet, board/HTML-mockup panel, `.fpane[data-max]`, Git diff window) break out with a content-free `wsOverlay` descriptor `kind: "frame-expand"`. The L1 document keeps its existing in-place `[data-max]` rendering (`cards-sheet.js`: "Nothing is moved, so a frame or a video keeps running"); each receiving hop, after the D3 origin/source checks, expands the verified source `iframe` element itself to its own full viewport without moving it in the DOM, then forwards `frame-expand` to its own parent when framed, so the whole chain up to the topmost eligible host is expanded. Close/`Escape`/unmaximize in L1 sends the matching collapse back up the chain, and each hop restores the frame's prior geometry and focus. Live controllers, frames, and video keep their single owner in L1.
  - **Geometry:** L1 sizes the sheet immediately as today, then re-runs its sheet sizing (`sizeSheet` / `sheetWidth`, retaking the terminal sheet's one-time width snapshot) after the `opened` outcome or the resulting resize, so the final sheet matches the expanded frame. On `rejected` or timeout (older host, no expansion) the immediate sizing is final.
  - **Scope inside the sheet:** The floating toolbar explorer (`data-float`) is column-anchored chrome, not a large preview, and stays local without `frame-expand`; an explicit explorer/file-pane maximize does expand.
  - **Continuity:** Switching directly from one maximized surface to another keeps the chain expanded; collapse is sent only when nothing in L1 is maximized.
  - **Stale expansion:** A host collapses an expanded registered frame on that frame's `load` (navigation or reload), on unregister, and when the host hides it, so a reloading L1 never leaves the host stuck expanded.
- **Rejected:** *Cross-document re-rendering of card/file/diff content at the top host* - duplicates every live controller as a snapshot, loses running frame/video and editor state, and needs a per-surface serializer (the whack-a-mole D1 removes). *Moving the live node or iframe to the top document* - reloads the browsing context (`c2acc9e11`).

## Constraints

- **Implementation Manuals:** Before editing matching paths, follow:
  - `ai-docs/manuals/dashboard-style.md` (overlay styling, borderless tonal tokens, z-index/backdrop conventions)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring for `agents-plugin-tool/frontend/`, compiled output under `internal/wsdashboard/assets/generated/`)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, no wall-clock sleeps in Go/Chromium tests)
  - `ai-docs/manuals/performance.md` (0 extra file I/O on interactive paths)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral shipped text/assets)
- **File Discipline:** Keep every hand-written source file LF-only and under `40,960` bytes; never edit `.gitattributes`.
- **Zero Regression on Standalone & Existing Hosts:** Standalone `/s/<id>` conversations, standalone whiteboard pages, Dashboard Shell, Companion Messenger, and Rig Studio compact chat must all continue working without console errors or duplicate overlays.
- **Neighbouring Tickets (whichever lands second owns the integration):**
  - `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1` §4 defines the Rig Studio top-document Escape priority chain (popover / context chip / modal / markup session first, then viewport deselect). A broker overlay mounted in that document is a step-1 modal in that chain, so one `Escape` closes the overlay and never also deselects; no independently ordered broker `keydown` listener may run alongside it.
  - `261115-feat-ws-whiteboard-agent-card` embeds `/s/<child>?frame=1` inside a board card (Top -> session L1 -> card L1 -> L2). The session L1 registers those card iframes as trusted broker child frames so bubbling and D6 `frame-expand` traverse the extra hop.
- **Cross-Platform Build:** `GOOS=windows go vet ./...` and frontend `npm test` / `npm run typecheck` / `npm run build` must pass cleanly.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Art

- Image multi-hop relay & modal dialog mounting: `agents-plugin-tool/internal/wswhiteboard/assets/viewer.js` (`requestImage`, `open`, modal dialog mount).
- Live diagram sandboxed fullscreen & live-append persistence: `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js` (`wbDocExpandDiagram`), `viewer.js` (`openDiagram`, commits `c2acc9e11`, `4f90ad8fa`, `5ddef8c95`).
- Host frame integrations to unify and retire bespoke image handlers from:
  - Rig Studio: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts`, `image-viewer.ts`, `internal/wsdashboard/assets/companion-rig-studio.tmpl`.
  - Companion Messenger: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js`.
  - Dashboard Shell: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js`, `dashboard-shell-bridge.js`.
- Framed card/panel/file/diff maximize surfaces: `agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js`, `dashboard-layout.css` (`.fpane[data-max]`), `dashboard-git.css`.

## Prior Decisions

- 5ddef8c95 (2026-12-06, commit): "A later diff-bearing current frame is replaced when its historical document changes" — bearing: constrains
- 4f90ad8fa (2026-12-06, commit): "Current panels follow new versions; explicit historical panels remain bound to their entry key." — bearing: constrains
- 261201-feat-ws-board-single-scroll-controller (2026-12-02, commit): "Keep admitted content live during gestures; defer correction and project retained anchors through one cached layout write." — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Preserved single-IIFE closure semantics by joining filesScriptFiles and cardsScriptFiles" — bearing: constrains
- c2acc9e11 (2026-12-03, commit): "Copying the source srcdoc and exact sandbox retains the opaque-origin boundary; reparenting the source iframe was rejected because it reloads live state" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/viewer.js, doc-frame.js; agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js and host bridges; agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts |
| scope.surface | cross-module | WsOverlayBroker joins wswhiteboard, wsdashboard and Rig Studio frontend across iframe boundaries. |
| scope.new_public_symbol | yes | WsOverlayBroker and registerFrame / unregisterFrame are proposed shared browser integration symbols in Phase 1. |
| scope.new_type_contract | yes | D2 introduces wsOverlay v1 descriptors and accepted / opened / rejected lifecycle messages. |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/image-viewer.test.ts; agents-plugin-tool/internal/wsdashboard/testdata/ and internal/wswhiteboard/testdata/ browser suites; new test filenames are unspecified. |
| complexity.reuse_points | confirmed | Read viewer.js requestImage/openDiagram, doc-frame.js wbDocExpandDiagram, cards-sheet.js maximize and both host image handlers. |
| complexity.side_effect_risk | high | Cross-frame close, focus, inert state and scroll ownership can affect multiple hosts (viewer.js#L40-L55, cards-sheet.js#L88-L177). |
| risk.correctness | high | Multi-hop acceptance and terminal outcome must avoid duplicate overlays while preserving retained-frame rebind (viewer.js#L100-L127, #L312-L334). |
| risk.fit | high | D1 includes live card/file/diff surfaces whose existing maximize retains nodes in place (cards-sheet.js#L1-L6); adapter state ownership needs resolution. |
| risk.test | high | Phase 2 requires three-host Chromium geometry, cleanup and focus checks across sandbox boundaries; existing viewer tests cover local rendering. |
| risk.security_or_contract | high | D3 crosses opaque-origin and trusted same-origin boundaries carrying srcdoc; existing viewer verifies iframe source and copies DOM sandbox (viewer.js#L57-L90, #L467-L482). |

## Phases

### Phase 1: Core `WsOverlayBroker`, Multi-Hop Routing, and Image / Live-Diagram / Legacy-SVG Breakout

Implement the shared `WsOverlayBroker` module and migrate the first three Category A surfaces plus all three outer hosts onto it:
1. **Shared Broker & Protocol (`wsOverlay` v1):**
   - Implement trusted child-iframe registration (`registerFrame` / `unregisterFrame`), strict same-origin + `event.source` verification, and multi-hop forwarding (`L2 -> L1 -> ... -> Top`).
   - Separate `accepted` (hop accepted for routing) from `opened` / `rejected` (terminal outcome), ensuring local fallback triggers cleanly on timeout or explicit rejection without duplicate overlays.
   - Centralize modal stacking, `Escape` priority, backdrop/scroll-lock, `close`/`cancel`/`source-replaced` propagation, and focus return.
2. **Typed Renderers & Security Enforcements:**
   - `image`: validated URL `<img>` lightbox (preserving active `<dialog>` top-layer mounting).
   - `diagram` / `sandbox-doc`: L1 extracts authoritative `srcdoc` + `sandbox` from its verified `iframe.doc-frame` element; topmost eligible host mounts a fresh opaque-origin sandboxed iframe (`allow-scripts allow-popups allow-popups-to-escape-sandbox`), preserving `c2acc9e11`, `4f90ad8fa`, and `5ddef8c95` behaviors (snapshot restore, live panel append persistence, rebind cleanup).
   - `svg`: legacy SVG lightbox routed through the broker using a safe non-privileged rendering path (no raw untrusted SVG injection into privileged host DOM).
3. **Host Unification & Retirement of Legacy Image-Only Relays:**
   - Wire `Rig Studio`, `Companion Messenger`, `Dashboard Shell`, and standalone `Dashboard` / `Whiteboard` pages to register their child iframes once with `WsOverlayBroker`.
   - Retire the bespoke image-only host adapters (`studioImageViewer` in Rig Studio and the bespoke `wsImageViewer` branches in Messenger and Dashboard Shell) so image, live diagram, and SVG all flow through the single broker.
4. **Verification:**
   - Unit tests for multi-hop routing (`L2 -> L1 -> Top`), `accepted` vs `opened` vs `rejected`, stale/unknown `event.source` rejection, timeout local fallback, `cancel`, `source-replaced`, and focus return.
   - Frontend `npm test`, `npm run typecheck`, `npm run build`, Go tests for `wswhiteboard`/`wsdashboard`, and `GOOS=windows go vet ./...`.

### Result (5d62fa8e4) - 2026-12-07

- Implemented the TypeScript broker, typed descriptors, accepted/outcome routing, authenticated child registration, modal ownership, source replacement and local/legacy fallback. Studio, Messenger, Shell and standalone viewers share the generated classic broker; bespoke image-only host adapters are retired.
- Chromium diagnostics identified two checkpoint blockers: Studio's nonce/base-uri CSP prevented a copied srcdoc from executing, and image close attempted focus restoration while the child was inert. A stateless network bootstrap gives the fresh opaque frame its own policy container; parent/source/origin checks and fixed sandbox tokens retain isolation. Image unlock now precedes focus return. Source-relative assets use the authoritative document base.
- Additional console evidence identified forbidden automatic canvas focus before activation in a fresh opaque modal, including after live append. The canvas defers that automatic focus until interaction; the host close button remains accessible. Style restoration uses CSSOM to preserve Studio CSP.
- T0 confirmed: no persisted shape or MCP contract changes. New browser packets are transient; the unaccepted-parent timer cancels and falls back (frontend/src/lib/overlay-protocol.ts:112-116), with legacy image request/ack fallback preserved (internal/wswhiteboard/assets/viewer.js:334-353,488-489). The additive /overlay-sandbox GET returns constant bytes, stores no child content and adds no filesystem/store calls (internal/wsdashboard/overlay_sandbox.go:8-24); older pages never call it. Old children retain the authenticated wsImageViewer compatibility receiver.
- Frontend typecheck/build PASS; npm test: 2,020 passed, 3 skipped, zero failures. Protocol tests cover routing, acceptance versus presentation, rejection, timeout, cancellation, stale sources, replacement and linked-original validation. The initial Lite review found a dropped image href; validated HTTP(S) original URLs and distinct-target regression assertions now preserve that behavior.
- Exact-base independent code-review-lite:medium re-review CLEAN, no remaining findings: 98f732ff3f155a19a4f6721de0bc4330493d00e3..5d62fa8e42c0e19799e09472b3073b29496a3081; report 258e5b22-01-findings.md.

#### Edition (6a0472096) - 2026-12-07

- Replaced the automatic canvas-focus guard described above with host-side Permissions Policy delegation: the fresh modal iframe carries allow="focus-without-user-activation", explicitly asserted by Chromium. Snapshot initialization and live rebind can focus the canvas while the opaque sandbox tokens stay unchanged.
- The final size audit caught that the earlier guard touched an existing 62 KB canvas.ts. That file is restored byte-for-byte to the exact base; it has no final diff. This boundary-local fix passes the authored-source cap: 29 changed code files, all LF-only and below 40,960 bytes, with zero added time.Sleep/time.After and a clean diff check.
- Final independent code-review-lite:medium CLEAN with no remaining findings over 98f732ff3f155a19a4f6721de0bc4330493d00e3..6a04720965c3bfad18bc5394de15fee01bfc126b: report 6543cb8c-01-findings.md (supersedes 258e5b22-01-findings.md).
- Frontend typecheck/build and npm test PASS again: 2,020 passed, 3 skipped. Two consecutive three-host Chromium acceptance runs also passed before the final complete gate.

### Phase 2: Framed Card / Code / Diff / Panel Maximize Adapters and L2->L1->Top Chromium E2E

Complete Category A unification for remaining large-preview/maximize surfaces and add full end-to-end headless Chromium verification across all three outer hosts:
1. **Remaining Category A Breakout Adapters:**
   - Route framed board/code/diff card sheet maximize (`cards-sheet.js`), board/HTML-mockup panel fullscreen, file pane maximize (`.fpane[data-max]`), and Git diff window breakout through `WsOverlayBroker` as D6 `frame-expand` requests when invoked inside a framed session (`window.parent !== window`), keeping the in-place L1 `[data-max]` rendering and preserving standalone direct rendering when unframed.
   - Verify no regressions for Category C local anchored menus/popovers (`.wsm-pop`, `.icapsule-pop`, harness/model pickers, `<v:drawer>`, `<v:term>`).
2. **Headless Chromium E2E Verification (`L2 -> L1 -> Top`):**
   - Add automated Chromium E2E coverage proving overlays mount in the **topmost host viewport** (bounding box matches outer viewport, NOT clipped to the narrow L1 compact iframe) and clean up on `Escape`/close button with focus return across:
     - **Rig Studio** compact chat iframe: image lightbox + live `<ws:view>` Mermaid diagram fullscreen (including interactive pan/zoom & detail side-sheet/popover inside the expanded viewport) + legacy SVG + card/diff/panel maximize.
     - **Companion Messenger** conversation iframe: image + live `<ws:view>` Mermaid diagram fullscreen.
     - **Dashboard Shell** framed session: image + live `<ws:view>` Mermaid diagram fullscreen + live panel append persistence (`source-replaced`) + at least one card or file-pane `frame-expand` (D6) geometry, collapse, and focus-return check.
   - Verify zero console errors, zero uncaught page errors, zero failed network requests, and full Go + frontend + `GOOS=windows go vet ./...` gates.


### Result (5d62fa8e4) - 2026-12-07

- Added content-free frame-expand adapters for card/code/diff sheets, panel/mockup fullscreen, file panes and Git windows. Every hop expands its verified iframe in place; loaded contexts and controllers remain alive. Direct owner switches retain expansion, sizing reruns on opened, and load/hide/unregister restores geometry. Live maximize controllers retain focus ownership.
- Production-host Chromium acceptance PASS for Studio compact chat, Companion Messenger and Dashboard Shell. Assertions cover top viewport geometry, image/linked-original and live Mermaid detail/zoom/wheel interactions, fresh opaque sandbox flags, source context identity, Escape/close focus return, and zero console/page/network failures.
- Studio and Shell additionally cover safe legacy SVG (embedded script cannot execute), panel-to-card continuity, code/diff cards, real file-pane and Git controllers, and collapse geometry/focus. Shell live append uses the normal stream/morph path and verifies that source-replaced updates the still-open top fullscreen.
- All three hosts cover Category C mention/capsule locality and real v:drawer/v:term controls. An additional production session hop covers frame-expand navigation, hide and unregister cleanup, style restoration and lifecycle completion. Existing frontend/short suites preserve the remaining picker contracts.
- Final exact requested race command PASS: env -u WS_MCP_NAMESPACE go test -race -p=1 ./internal/wswhiteboard ./internal/wsdashboard -run '^(TestOverlayBroker.*|TestWSViewFullscreenBrowser|TestWSViewMermaidFullscreenBrowser|TestCompactImageViewerBrowser|TestImageViewerScriptHooks|TestWSViewClassicBundleOptional)$' -count=1 -v. Saved output: /private/tmp/overlay-race-final.log; standalone and production board/chat fullscreen regressions passed.
- Final full short suites PASS: env -u WS_MCP_NAMESPACE go test -short -count=1 ./internal/wswhiteboard ./internal/wsdashboard ./internal/wstestutil (246.800s / 126.608s / 3.517s). GOOS=windows go vet ./... PASS. Package asset generation, frontend typecheck/build and all frontend tests PASS.
- File hygiene PASS: changed authored code is LF-only and below 40,960 bytes; no added time.Sleep/time.After calls; git diff --check clean. Independent re-review CLEAN as recorded above. No push, merge or worktree release performed.


## Resolution (2026-12-07)

Both phases implemented and independently reviewed CLEAN against exact base 98f732ff3f155a19a4f6721de0bc4330493d00e3. Required frontend, targeted race/Chromium, full short packages, Windows vet and hygiene gates passed.


#### Edition (6a0472096) - 2026-12-07

- Re-ran all final gates after the modal Permissions Policy repair and explicit iframe-policy assertion. Exact required race/Chromium command PASS, with all three hosts, live append, file/Git, Category C and extra-hop checks producing zero console/page/network failures (/private/tmp/overlay-race-final.log).
- Full short suites PASS again: wswhiteboard 266.496s, wsdashboard 152.763s, wstestutil 5.968s (/private/tmp/overlay-short-final.log). GOOS=windows go vet ./... PASS (/private/tmp/overlay-windows-vet-final.log). The final combined gate job exited 0.
- Final independent review 6543cb8c-01-findings.md is CLEAN over the exact base through 6a04720965c3bfad18bc5394de15fee01bfc126b. Ticket remains closed to .done; final ticket verification and clean-worktree check complete the authorized work.
