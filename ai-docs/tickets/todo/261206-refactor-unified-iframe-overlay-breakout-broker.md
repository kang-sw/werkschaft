---
title: "임베디드 채팅·ws:view 통합 다단 오버레이 탈출(Breakout) 브로커 리팩터링"
---

# Unified Multi-Hop Iframe Overlay Breakout Broker (`WsOverlayBroker`)

## Background

Werkschaft hosts session conversations inside compact/embedded iframes across multiple top-level surfaces:

```text
Top Host (Rig Studio / Companion Messenger / Dashboard Shell / Standalone Dashboard)
  └─ L1: Session conversation iframe (/s/<reply-id>?frame=1&compact=1[&studio=1])
       └─ L2: Opaque-origin sandboxed document / <ws:view> iframe
              (sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox")
```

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
  - **Category C (Anchored Menus & Inline Disclosures):** Slash/mention popovers (`.wsm-pop`), harness/model pickers, attachment capsules (`.icapsule-pop`), HUD tooltips, voice meeting menu, `<v:drawer>`, inline `<v:term>`, and inline `<v:popover>` remain local with viewport-aware placement.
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
  - **Retire obsolete host boilerplate:** Remove the bespoke image-only host adapters (`studioImageViewer` in Rig Studio, image-only branch in `dashboard-companion-messenger-control.js`, image-only branch in `dashboard-shell-bridge.js`) once all hosts register through `WsOverlayBroker`, keeping any additive backward-compatible receiver shim only where needed for T0 safety.

### D3. Security Boundary for Sandboxed (`L2`) Content
- **Decision:** Opaque-origin sandboxed `<ws:view>` / `doc-frame` iframes (`L2`) must NEVER submit arbitrary trusted HTML, privileged URLs, or sandbox flags directly to a top-level host.
  - The immediate `L1` parent verifies `event.source` against its own registered `iframe.doc-frame` elements, reads the authoritative `srcdoc` and `sandbox` attribute from the DOM element itself, validates bounded payload size/kind, and forwards a typed descriptor (`kind: "diagram"` / `"sandbox-doc"`) up the authenticated same-origin `L1 -> Top` broker chain.
  - Every `L1 -> Top` hop verifies exact `event.origin === window.location.origin` and exact `event.source` membership in the host's registered child frame set.
  - The top-level renderer ALWAYS mounts `diagram` / `sandbox-doc` descriptors inside a fresh opaque-origin sandboxed iframe (`sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"`, without `allow-same-origin`) and renders images strictly as validated `<img>` elements — never injecting child-provided HTML/SVG into privileged host DOM.

### D4. Compatibility Tier (`T0`)
- **Decision:** **T0 (Transparent)** across daemon/plugin versions.
  - All `wsOverlay` messages are transient browser-runtime `postMessage` frames between loaded pages; no MCP tool schema, `/mcp` hello, on-disk store, tracker event, or config manifest field changes.
  - If a framed child sends a `wsOverlay` request to an older host that does not recognize it, the child's bounded timeout falls back cleanly to local rendering (existing behavior).

### D5. Execution Track (`(2527)=a`)
- **Decision:** Land via a formal `ready/` ticket executed through `/lead-run` (cross-module refactor spanning `wswhiteboard`, `wsdashboard`, Rig Studio TypeScript frontend, and L2->L1->Top Chromium E2E).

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
- **Cross-Platform Build:** `GOOS=windows go vet ./...` and frontend `npm test` / `npm run typecheck` / `npm run build` must pass cleanly.

## Prior Art

- Image multi-hop relay & modal dialog mounting: `agents-plugin-tool/internal/wswhiteboard/assets/viewer.js` (`requestImage`, `open`, modal dialog mount).
- Live diagram sandboxed fullscreen & live-append persistence: `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js` (`wbDocExpandDiagram`), `viewer.js` (`openDiagram`, commits `c2acc9e11`, `4f90ad8fa`, `5ddef8c95`).
- Host frame integrations to unify and retire bespoke image handlers from:
  - Rig Studio: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts`, `image-viewer.ts`, `internal/wsdashboard/assets/companion-rig-studio.tmpl`.
  - Companion Messenger: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js`.
  - Dashboard Shell: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js`, `dashboard-shell-bridge.js`.
- Framed card/panel/file/diff maximize surfaces: `agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js`, `dashboard-layout.css` (`.fpane[data-max]`), `dashboard-git.css`.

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

### Phase 2: Framed Card / Code / Diff / Panel Maximize Adapters and L2->L1->Top Chromium E2E

Complete Category A unification for remaining large-preview/maximize surfaces and add full end-to-end headless Chromium verification across all three outer hosts:
1. **Remaining Category A Breakout Adapters:**
   - Route framed board/code/diff card sheet maximize (`cards-sheet.js`), board/HTML-mockup panel fullscreen, file pane maximize (`.fpane[data-max]`), and Git diff window breakout through `WsOverlayBroker` when invoked inside a framed session (`window.parent !== window`), preserving standalone direct rendering when unframed.
   - Verify no regressions for Category C local anchored menus/popovers (`.wsm-pop`, `.icapsule-pop`, harness/model pickers, `<v:drawer>`, `<v:term>`).
2. **Headless Chromium E2E Verification (`L2 -> L1 -> Top`):**
   - Add automated Chromium E2E coverage proving overlays mount in the **topmost host viewport** (bounding box matches outer viewport, NOT clipped to the narrow L1 compact iframe) and clean up on `Escape`/close button with focus return across:
     - **Rig Studio** compact chat iframe: image lightbox + live `<ws:view>` Mermaid diagram fullscreen (including interactive pan/zoom & detail side-sheet/popover inside the expanded viewport) + legacy SVG + card/diff/panel maximize.
     - **Companion Messenger** conversation iframe: image + live `<ws:view>` Mermaid diagram fullscreen.
     - **Dashboard Shell** framed session: image + live `<ws:view>` Mermaid diagram fullscreen + live panel append persistence (`source-replaced`).
   - Verify zero console errors, zero uncaught page errors, zero failed network requests, and full Go + frontend + `GOOS=windows go vet ./...` gates.
