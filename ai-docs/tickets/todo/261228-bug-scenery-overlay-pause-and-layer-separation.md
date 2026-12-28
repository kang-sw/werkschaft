---
title: "시너리 오버레이 일시정지·숨김 분리 및 프레임 하부 레이어 구조 개선"
related:
  261218-bug-companion-sky-bake-stall-and-overlay-yield: preserves (6029)=a zero-rAF and weather-unsubscribe pause contract on large overlays for both companion stage and gallery scenery
  261224-bug-pinned-scenery-blank-on-nonoverlapping-popover: prior partial fix (fddaca4a79dd) confirmed unresolved by (7290)=no; Phase 2 retires its brittle z-index and overlap-geometry workarounds
  261227-bug-scenery-portal-browser-stays-visible-after-swap-hold: orthogonal lifecycle swap-hold visibility regression parked in todo/; must not be absorbed or loosened
---

# Decouple scenery overlay pause from portal hiding and move portal below #frames

## Background

Even after `261224-bug-pinned-scenery-blank-on-nonoverlapping-popover` (`fddaca4a79dd`) and passive rail hover exclusion (`8ca9e77eb2`), opening small dashboard popovers—such as the Plan Usage panel (`div.rpop.usage-pop`) and other shell or frame popups—still causes the scenery background to go black. On 2026-12-28 (`(7290)=no`), the Owner confirmed the issue remains unresolved and rejected continued per-popup allowlist whack-a-mole.

Static inspection of the dashboard assets shows two structural root causes:

1. **Conflated pause/hide state and over-broad shell overlay selector.** In `dashboard-scenery-manager.js`, `engaged()` excludes `yielded`, and `sync()` sets `portal.hidden = !live`, coupling rendering pause and portal visibility into one boolean. Meanwhile, `OVERLAY_SELECTOR` in `dashboard-scenery-shell.js` still matches every visible non-`.shp` `.rpop`, so opening any shell popover (including `div.rpop.usage-pop`) triggers `yielded` and hides `#ws-scenery-portal` even though `.rpop` (`z-index: 60`) already stacks above `#ws-scenery-portal` (`z-index: 0`).
2. **Inverted DOM/stacking order (`#ws-scenery-portal` above `#frames`).** `#ws-scenery-portal` is inserted immediately after `#frames` ("Same-document glass above the frame") because `.gal-plus[data-scenery]` paints an opaque `var(--wb-bg)` backdrop (`dashboard-gallery-launch.css`). Sitting above `#frames` forces fragile `data-fpopover` z-index parity (`var(--z-popovers) = 60`) and `popoverOverlap` rect-intersection hiding workarounds (`dashboard-shell-bridge.js`, `dashboard-scenery-shell.js`) whenever frame-internal popups, dropdowns, or toasts appear.

## Decisions

- **(6029)=a** (inherited from `261218-bug-companion-sky-bake-stall-and-overlay-yield`): Completely pause both companion stage and gallery scenery sky rendering and cloud baking while Overview (`.d-ov-layer` / `[data-overview]`) or any modal/drawer overlay is open; resume immediately upon close. Rejected: Option B (keep running at reduced cadence behind a translucent scrim).
- **(7290)=no** (Owner 2026-12-28): Confirmed `261224-bug-pinned-scenery-blank-on-nonoverlapping-popover` (`fddaca4a79dd`) did not resolve Plan Usage (`div.rpop.usage-pop`) and random popup blackouts; rejected further per-popup allowlist whack-a-mole.
- **(9901)=a** (Owner 2026-12-28): Execute a full two-phase structural fix—Phase 1 decouples overlay pause from portal visibility and fixes overlay classification; Phase 2 moves `#ws-scenery-portal` below `#frames` with transparent scenery host backgrounds so CSS stacking order natively places popups above scenery and retires overlap/z-index workarounds. Rejected: Phase 1 only (keeping `#ws-scenery-portal` above `#frames` with ongoing z-index/overlap workarounds).
- **(9902)=a** (Owner 2026-12-28): Small non-modal popovers (such as Plan Usage `.rpop.usage-pop`, dropdowns, tooltips, rail popovers, frame popovers, and toasts) keep scenery playing and visible (neither paused nor hidden). Large overlays (Overview, open modals, remote-chat drawer/scrim, mobile rail scrim, and frame dim) pause rendering (zero rAF/timers/cloud-baking/weather per `(6029)=a`) without hiding `#ws-scenery-portal`, keeping the last rendered frame visible underneath. Rejected: pausing scenery on small non-modal popovers too.

## Open Decision Queue

Last ID: (9937)

- (9933) [open] [announced] Ticket placement, standalone scope, T0 compatibility tier, and orthogonal `261227` swap-hold boundary.
  - Standalone two-phase `bug` ticket `261228-bug-scenery-overlay-pause-and-layer-separation` drafted in `todo/` on `impl/develop/depth-apple-afoot`.
  - Pure frontend JS/TS/CSS UI behavior (`T0`: no MCP/wire/store/config schema change, no Compatibility Ledger row; cites `261218-bug-companion-sky-bake-stall-and-overlay-yield` and `261224-bug-pinned-scenery-blank-on-nonoverlapping-popover`).
  - Keeps `261227-bug-scenery-portal-browser-stays-visible-after-swap-hold` orthogonal: do not absorb swap-hold diagnosis or loosen `scenery-portal.browser.cjs` swap-hold visibility assertions.

- (9934) [open] [technical] Narrow shell `OVERLAY_SELECTOR` to large/modal overlays only and feed that unified signal to both gallery scenery and companion stage over splitting separate overlay-yield signals per consumer.
  - Proposed selector set for `dashboard-scenery-shell.js`: `dialog[open]`, `[aria-modal="true"]:not([hidden])`, `.rc-drawer:not([hidden])`, `.rc-scrim:not([hidden])`, `.rail-open .rscrim`, `.d-ov-layer`, `[data-overview]`, plus frame-dim `data-fdim` from the shell bridge—removing `.rpop:not(.shp):not([hidden])` and excluding all small non-modal popovers/toasts (`.rpop`, `.wcam-layer`, `.lmenu`, `.lmenu-tooltip`, `.tk-drawer`, `#ec-add-popover`, `.bgpop`, `.xpeek`, `.bpc-pop`, `.icapsule-pop`).
  - Rationale: `(6029)=a` and `(9902)=a` specify one unified large-overlay pause contract across both companion stage and gallery scenery, and excluding small popovers prevents unnecessary companion freezes on rail popovers.

- (9935) [open] [technical] Decouple manager `portal.hidden` (lifecycle only) from explicit overlay-yield pause/resume and retain `preserveDrawingBuffer: false` with a single still repaint on resize/context-restore while paused over enabling `preserveDrawingBuffer: true` globally.
  - Manager keeps `portal.hidden = !active` (driven strictly by scenery OFF, detached/unmounted host, hidden route/ancestor, or explicit swap-hold) while routing large-overlay `yielded` solely to renderer pause/resume and host `WsWeatherFeed` unsubscribe/resubscribe.
  - Because `scenery-renderer.ts` creates its WebGL canvas with `alpha: false, preserveDrawingBuffer: false`, triggering a single still frame on resize or context restore while paused (plus one immediate resume frame on overlay close) prevents black flashes during pause without paying global backbuffer-copy overhead on every live frame.

- (9936) [open] [technical] Unify Phase 2 stacking by moving the single shell-owned `#ws-scenery-portal` before `#frames` (`z-index: 0`), making `.gal-plus[data-scenery]` and any opaque pinned-panel/card scenery host containers CSS-transparent over the scenery slot, and retiring `:root[data-shell][data-fpopover]` z-index parity and `popoverOverlap` rect-intersection hiding hacks over maintaining separate stacking modes for gallery vs. pinned-panel hosts.
  - Rationale: Gallery/Launcher and pinned-panel/card hosts share the single shell-owned `#ws-scenery-portal`; unifying below `#frames` preserves `.gl-scenery-bar`/`.gl-dock`/`.gl-form` hit-testing (`pointer-events: auto`) while natively placing all shell and frame popups above scenery and removing brittle overlap-geometry code and tests that pinned those workarounds.

- (9937) [open] [policy] Promote `261228-bug-scenery-overlay-pause-and-layer-separation` to `ready/` immediately after confirming `(9933)`–`(9936)`?
  - Context: Once `(9933)`–`(9936)` are settled, this ticket can go straight through `ticket-handler` (`populate-facts` + Sage design/completeness review) into `ready/` and be handed off to Home Main for implementation, or parked in `todo/` backlog.
  - (a) [Recommended] Confirm `(9933)`–`(9936)`, run `ticket-handler` to promote to `ready/`, and push/RTM to Home Main for implementation.
  - (b) Confirm `(9933)`–`(9936)` and retain the ticket in `todo/` backlog for now.

## Constraints

- **Implementation manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
- **Compatibility:** Pure frontend JS/TS/CSS UI behavior (`T0`; no MCP, wire, store, or config schema changes; no Compatibility Ledger row; governed by `(9933)`).
- **Pause contract (`(6029)=a`):** While any large overlay is open, both gallery scenery and companion stage must produce zero rAF/timers/GL/cloud-baking work and keep `WsWeatherFeed` unsubscribed; overlapping large overlays hold pause until the last one closes, and close triggers immediate resume.
- **Lifecycle visibility isolation (`261227`):** Non-overlay portal hiding (scenery OFF, detached host, hidden route/ancestor, explicit swap-hold hide) must remain intact. Do not absorb `261227-bug-scenery-portal-browser-stays-visible-after-swap-hold` or loosen `scenery-portal.browser.cjs` swap-hold assertions.
- **Verification cadence:** Run fast quantitative frontend gates first (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`, `go test ./internal/frontendcontract`, targeted unit tests, and targeted `go test -tags browser -run TestSceneryPortalBrowser ./internal/wsdashboard`) without unfiltered `-tags browser` package sweeps. Live UI confirmation runs only after daemon reload serves the merged commit.

## Phases

### Phase 1: Decouple overlay pause from portal hiding and fix overlay classification

Establish the structural invariant that overlay yield may pause rendering (`(6029)=a`) but never hides `#ws-scenery-portal`, and that small non-modal popovers (`(9902)=a`) neither pause nor hide scenery.

- **Overlay classification (details governed by `(9934)`):** Locate shell overlay detection (`OVERLAY_SELECTOR` in `dashboard-scenery-shell.js`) and frame-to-shell overlay signaling (`dashboard-shell-bridge.js`). Ensure small non-modal popovers—explicitly including the Plan Usage panel (`div.rpop.usage-pop`), dropdowns, tooltips, rail popovers, frame popovers, and toasts—never trigger overlay yield, while large overlays (Overview, open modals, remote-chat drawer/scrim, mobile rail scrim, and frame dim) trigger pause until the final overlapping large overlay closes. Keep pre-mount seeding and root `data-overview` observation intact.
- **Pause without hide (details governed by `(9935)`):** Locate `#ws-scenery-portal` lifecycle and sync logic (`dashboard-scenery-manager.js`), host weather gating (`gal-launch.js`), renderer pause handling (`scenery-renderer.ts`), and companion stage yield wiring (`dashboard-companion-stage-window.js`, `frontend/src/companion-stage-window.ts`). Separate rendering pause from `portal.hidden` so large overlays stop rAF/timers/cloud-baking and unsubscribe weather while leaving `#ws-scenery-portal` visible with its last painted frame, and immediately render a resume frame on close. Keep non-overlay lifecycle hiding (scenery OFF, detached host, hidden route, swap-hold) strictly unchanged.
- **Deferred to Phase 2:** Moving `#ws-scenery-portal` before `#frames` in DOM/stacking order, auditing opaque scenery host backgrounds, and retiring `data-fpopover` z-index parity / `popoverOverlap` geometry hiding hacks.
- **Verification boundary:**
  - Fast quantitative FE gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`, `go test ./internal/frontendcontract`).
  - Targeted unit tests in `agents-plugin-tool/internal/wsdashboard/testdata/scenery-manager.test.cjs`, `shell-post-layout.test.cjs`, and `agents-plugin-tool/internal/wsdashboard/frontend-companion-stage-window.test.js` covering:
    1. Plan Usage (`div.rpop.usage-pop`) and other small non-modal popovers keep scenery playing and `#ws-scenery-portal` visible (and keep companion stage unpaused).
    2. Large overlays (Overview, open modal, remote-chat drawer/scrim, mobile rail scrim, frame dim) pause scenery and companion rendering (zero rAF/timers/weather) while keeping `#ws-scenery-portal` visible (`hidden === false`), holding across overlapping large overlays, and resuming immediately on close.
    3. Resize or context restore while paused does not leave `#ws-scenery-portal` blank.
    4. Non-overlay lifecycle transitions (scenery OFF, detached host, hidden route, swap-hold) still hide `#ws-scenery-portal`.
  - Targeted browser test `go test -tags browser -run TestSceneryPortalBrowser ./internal/wsdashboard` (without loosening existing swap-hold assertions).

### Phase 2: Move #ws-scenery-portal below #frames and retire overlap/z-index workarounds

Builds sequentially on Phase 1's landed pause/hide decoupling and large-overlay classification. Move `#ws-scenery-portal` beneath `#frames` in DOM/stacking order so CSS stacking order natively places every shell and frame popup above scenery without z-index fighting or overlap geometry.

- **Below-`#frames` portal layering (details governed by `(9936)`):** Locate shell portal insertion (`dashboard-scenery-manager.js`) and gallery/shell stylesheets (`dashboard-gallery-launch.css`, `dashboard-shell.css`, plus pinned-panel/card host styles). Insert `#ws-scenery-portal` before `#frames` at base stacking level (`z-index: 0`), audit `.gal-plus[data-scenery]` and every pinned-panel/card/iframe scenery host container so the scenery slot is CSS-transparent without degrading non-scenery views, and ensure gallery controls (`.gl-scenery-bar`, `.gl-dock`, `.gl-form`, scenery popovers) remain clickable (`pointer-events: auto`) above scenery while canvas/backdrop stays `pointer-events: none`.
- **Workaround retirement (details governed by `(9936)`):** Remove `:root[data-shell][data-fpopover]` z-index escalation on `#ws-scenery-portal` and retire frame-popover `popoverOverlap` rect-intersection hiding logic from `dashboard-shell-bridge.js`, `dashboard-scenery-shell.js`, and `dashboard-gallery-launch.css`, keeping `data-fdim` modal dim reporting for large-overlay pause. Update unit assertions that previously pinned the retired z60 parity / overlap-hiding behavior to pin the new portal-before-`#frames` stacking invariants instead.
- **Verification boundary:**
  - All Phase 1 fast quantitative FE gates (`build.mjs`, `verify`, `generate-package-assets.py`, `internal/frontendcontract`) and updated `scenery-manager.test.cjs`, `shell-post-layout.test.cjs`, and `frontend-companion-stage-window.test.js` verifying portal-before-`#frames` DOM placement, absence of `data-fpopover` z-index escalation, transparent scenery host rules, and zero overlap-triggered hiding.
  - Targeted browser test `go test -tags browser -run TestSceneryPortalBrowser ./internal/wsdashboard` (swap-hold assertions preserved).
  - Live dashboard visual verification after daemon reload: verify Plan Usage popover, rail popovers, frame dropdowns/toasts, gallery controls hit-testing, Overview/modal/drawer pause-without-blackout, resize-while-paused retention, and pinned-panel scenery visibility with no regression on non-scenery views.
