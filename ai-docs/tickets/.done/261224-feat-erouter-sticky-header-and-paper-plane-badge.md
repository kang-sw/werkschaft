---
title: "사전 라우터 카드 sticky 헤더 고정 및 사이드카 이력 뱃지 종이비행기 아이콘·라벨 제거 (Track 1)"
related:
  261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff: Track 2 pre-router behavioral and rich-card upgrades
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 286eb32fbe3d5469
sage-review-completeness-reviewed: 286eb32fbe3d5469
completed: 2026-12-24
---

# Pre-Router Card Sticky Header and Paper-Plane `#scbadge` Icon Polish (Track 1)

## Background

When a pre-router card in `#erouter-scroll` has a long answer, scrolling `#erouter-scroll` scrolls the `.ecard-bar` header (route badge, gist, status, collapse toggle, and dismiss controls) out of view because `#erouter-scroll` (template `dashboard.tmpl#L411-L414`) is the sole vertical scrollport (`.erouter-scroll { overflow-y: auto }`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-router.css#L17`) and `.ecard` sets `overflow: hidden` (`dashboard-router.css#L20`), which establishes an overflow/scroll ancestor that traps `position: sticky`. `.ecard-bar` is a direct child of the `.ecard` article and `.ecard-body` is its sibling, not an ancestor (`frontend/src/router-stack.ts#L336-L345,L359`).

Additionally, the `#scbadge` history pill on the top seam of `#composer .cbadges` (`.cbadges` at `dashboard.tmpl#L79`; `{{define "subbadge"}}` / `#scbadge` at `#L435`) currently displays the inline `{{template "router-icon"}}` SVG (defined at `dashboard.tmpl#L409`) plus a `.scbadge-label` rendering `{{t "js.router.history"}}` (Korean `"사이드카 이력"` / `Sidecar history`, `internal/wsi18n/tables/ko.json#L555`) beside the `active/total` counter (`#scbadge-cnt`). The user requested removing the visible `"사이드카 이력"` text label from the pill and switching its icon to a paper-plane icon (already available as `<symbol id="i-send">` in `internal/wsdashboard/assets/sprite.svg#L2` via the `icon` template func registered at `internal/wsdashboard/page_format.go#L28-L34`, already used as `{{icon "send"}}` at `dashboard.tmpl#L79`).

## Decisions

- **(7308)=a (Track 1 UI Polish Split):** Ship the low-risk `#erouter-scroll` sticky header and `#scbadge` pill polish independently as Track 1 so UI usability improves immediately without blocking on Track 2's backend/classifier changes (`261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`).
  - *Rejected:* `(7308)` b bundling the sticky-header UI fix into a single large ticket behind all backend pre-router upgrades.
- **Sticky header CSS strategy:** Change `.ecard` from `overflow: hidden` to `overflow: clip` (`dashboard-router.css#L20`) and add `position: sticky; top: 0; z-index: 1;` plus an opaque card background (`var(--wb-card)`, defined in `internal/wswhiteboard/assets/page.css#L20-L21`) to `.ecard:not(.is-collapsed) .ecard-bar` (`dashboard-router.css#L32-L34`, scoped per `(7394)`), keeping the expanded-state tints opaque per `(7393)`. Keep `#erouter-scroll` as the sole stack scrollport, leave `.ecard` `flex: none` and existing max-height bounds intact, and leave `.ecard.is-entering` animations untouched (`dashboard-router.css:22-26`).
  - *Rejected:* Adding nested body-internal scrolling inside `.ecard-body` (requires invasive per-card flex-column height bounds and complicates multi-card stacks).
- **(7394) [auto-confirmed technical] Expanded-only sticky scope:** Scope the sticky rule and the opaque `.ecard-bar` background to `.ecard:not(.is-collapsed) .ecard-bar`, over applying them unconditionally — a collapsed card is only its bar, and an unconditional opaque bar background would paint over the `.ecard.is-collapsed:hover` tint (`dashboard-router.css#L34`) while sticky has no effect there.
- **(7393) [auto-confirmed technical] Opaque expanded `.ecard-bar` tint:** The expanded `.ecard-bar` override (`dashboard-router.css#L33`) is `color-mix(... var(--rc) 8%, transparent)` (translucent) and the expanded `.ecard` override (`#L21`) is `color-mix(... var(--wb-card) 84%, var(--wb-muted))` (opaque). Under sticky positioning, composite the `--rc` tint over the opaque expanded card surface (e.g. mix against the `#L21` surface instead of `transparent`, or layer the tint over an opaque base) so the visual tint is unchanged at rest but scrolled answer text never bleeds through, over keeping the `transparent` mix.
- **Owner UI directive (2026-12-24 20:38 KST) — `#scbadge` pill label removal & paper-plane icon:** Remove the visible `"사이드카 이력"` / `.scbadge-label` text from `#scbadge` (`dashboard.tmpl#L435`) so the pill renders only the icon + `#scbadge-cnt` (`0/2`), and replace the inline `router-icon` SVG with the existing dashboard sprite paper-plane icon `{{icon "send"}}` (`sprite.svg#L2`). Preserve the dynamic accessible `badge.title` and `aria-label` set by `router-stack.ts#L437-L440` (`js.router.badge`, inside the badge update at `#L431-L451`).
- **Compatibility tier (T0):** Pure CSS, template icon/label markup, and browser test changes; zero wire, store, or MCP protocol changes.
- **Owner-confirmed placement `(7318)=ok`:** Keep this as the standalone T0 `todo/` ticket for Track 1 of `(7308)=a`, with promotion to `ready/` now authorized.

## Constraints

- **No nested card scrollport:** Keep `#erouter-scroll` as the single vertical scroll container so stacked cards naturally push prior sticky headers out of view at each card's boundary.
- **Accessibility preservation:** Removing visible `.scbadge-label` text must not break keyboard focus, `aria-haspopup="dialog"`, `aria-expanded`, `aria-controls="sidecar-hist-pop"` (all present on `#scbadge` at `dashboard.tmpl#L435`), or the dynamic `title` / `aria-label` populated by `router-stack.ts`. Keep `#sidecar-hist-pop .spop-title` (`dashboard.tmpl#L416-L417`, `{{template "router-icon"}}{{t "js.router.history"}}`) icon visually consistent with the pill (`{{icon "send"}}`) while keeping the popover heading title intact.
- **No unnecessary i18n key deletions:** Keep `js.router.history` / `js.router.badge` / `js.router.error` intact (e.g. `en.json#L555,L584-L585`) for the popover title, tooltip/aria-label, and error toast across all 11 locales (de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant per `internal/wsi18n/squad_i18n_test.go#L8-L11`).
- **Implementation Conventions manuals to follow at promotion/implementation time (per `AGENTS.md`):**
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261216-feat-user-message-ephemeral-pre-router (2026-12-16, Decisions): "(5434)=a, (5435)=a & UI Contract — Bottom-anchored borderless tonal popup stack + T1 slot reservation + .cbadges 사이드카 이력 popover" — bearing: constrains (popover and its js.router.history title stay; only the pill's visible label is removed per the 2026-12-24 Owner directive)
- 261216-feat-user-message-ephemeral-pre-router (2026-12-16, Decisions): "Borderless Material tonal surfaces & icon-first controls ((5435)=a, ai-docs/manuals/dashboard-style.md): No curved border-left accent stripes or outer box strokes." — bearing: supports (icon-only pill)
- a50cf7c460 (2026-12-24, commit): "Owner directives (6927)=a, (6928)=a, and (7072): T0 transparent mechanical split with zero behavioral or visual change." — bearing: supports (dashboard-composer-hud.css is the current home of .scbadge-label rules)
- aed26b4c2d (2026-12-23, commit): "Reuses js.router.open_tier_routing ('Tier routing') and js.router.error unchanged; adds js.router.runtime_failure_toast ... in all 11 locale tables" — bearing: supports (router-stack i18n keys stay intact)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-router.css; assets/dashboard.tmpl; assets/dashboard-composer-hud.css; testdata/router-stack.browser.cjs |
| scope.surface | internal | dashboard CSS and template markup only; no exported Go/TS symbol |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | testdata/router-stack.browser.cjs via TestRouterStackBrowser router_stack_browser_test.go#L15; router_stack_asset_test.go; frontend/src/router-stack.test.ts |
| complexity.reuse_points | confirmed | sprite.svg#L2 i-send via icon func page_format.go#L28-L34; existing --wb-card token page.css#L20-L21 |
| complexity.side_effect_risk | low | CSS overflow clip and sticky bar plus template icon swap; router-icon has only 3 references dashboard.tmpl#L409,L417,L435 |
| risk.correctness | low | sticky containment verified: .ecard-bar is direct child of .ecard router-stack.ts#L336-L345 |
| risk.fit | low | follows dashboard-style.md icon-first tonal surfaces |
| risk.test | low | browser fixture assertion router-stack.browser.cjs#L76 must change from literal label text to icon plus count |
| risk.security_or_contract | low | T0 no wire store or MCP change; aria attributes preserved dashboard.tmpl#L435 |

## Phases

### Phase 1: Sticky `.ecard-bar` Header and Paper-Plane `#scbadge` Icon Without Visible Label

#### Intended Behavior

1. **Sticky `.ecard-bar` header (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-router.css`):**
   - Replace `overflow: hidden` on `.ecard` (`#L20`) with `overflow: clip` so rounded corners stay clipped without creating a scroll ancestor that breaks sticky positioning.
   - Add `position: sticky; top: 0; z-index: 1;` and an opaque background (`var(--wb-card)`; expanded-state tint at `#L33` composited over the opaque expanded surface per `(7393)`) to `.ecard:not(.is-collapsed) .ecard-bar` (`#L32-L34`, scoped per `(7394)` so the collapsed hover tint at `#L34` stays visible) so scrolling a long answer inside `#erouter-scroll` keeps its header pinned cleanly without text bleed-through.
2. **Paper-plane `#scbadge` without visible text (`dashboard.tmpl`, `dashboard-composer-hud.css`):**
   - Remove `.scbadge-label` (`{{t "js.router.history"}}`) from `#scbadge` inside `{{define "subbadge"}}` (`dashboard.tmpl#L435`), rendering only the paper-plane icon (`{{icon "send"}}` from `sprite.svg#L2`) and `#scbadge-cnt`.
   - Align `.spop-title` icon (`dashboard.tmpl#L417`) to `{{icon "send"}}` and retire the `{{define "router-icon"}}` block (`dashboard.tmpl#L409`; its only other uses are `#L417` and `#L435`, no CSS/JS/TS/Go references), and trim obsolete `.scbadge-label` spacing/display rules in `dashboard-composer-hud.css#L74-L81` (`.scbadge-label` at `#L76`, `<600px` hide at `#L79`) so pill padding stays balanced at both desktop and `<600px` widths.
3. **Verification Expectations:**
   - Update `agents-plugin-tool/internal/wsdashboard/testdata/router-stack.browser.cjs#L76` (today asserts `#scbadge .scbadge-label` textContent equals literal `"사이드카 이력"`) to assert `#scbadge` has no visible `.scbadge-label` text, renders the paper-plane `#i-send` icon alongside `#scbadge-cnt`, and preserves accessible `aria-label`/`title`.
   - Add a Playwright assertion in `testdata/router-stack.browser.cjs` scrolling a long-answer card inside `#erouter-scroll` and verifying `.ecard-bar` remains pinned at the top of `#erouter-scroll` (and transitions cleanly when scrolling into a second card), and that a collapsed card still shows its hover background tint (`(7394)`).
   - Check `testdata/router-stack-capture.cjs#L15,L47-L67` (uses `#scbadge`, `#scbadge-cnt`, `#erouter-scroll`, opens the history popover) still runs against the new markup.
   - Run `go test ./internal/wsdashboard -run 'TestRouterStack|TestDashboardAssetSourceAssembly'` (`TestRouterStackModule` / `TestRouterStackMentionScript` at `router_stack_asset_test.go#L16,L47`; `TestDashboardAssetSourceAssembly*` in `asset_source_test.go`) and the browser test `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser ./internal/wsdashboard -run TestRouterStackBrowser` plus frontend unit tests (`router-stack.test.ts`).

### Result (e854c178e1) - 2026-12-24

Landed 0fe0506b7d, 917e341bc9, e854c178e1: `.ecard` `overflow: clip`; expanded-only sticky opaque `.ecard-bar`; `#scbadge` icon-only `{{icon "send"}}`; `.spop-title` icon aligned; `router-icon` define and `.scbadge-label` CSS retired; browser fixture asserts badge markup/a11y, sticky pinning + hand-off, opaque bar, collapsed hover tint.
Verification: `go test ./internal/wsdashboard -run 'TestRouterStack|TestDashboardAssetSourceAssembly'` pass; `TestRouterStackBrowser` (-tags browser, -count=1) pass.
Review: full (medium-clamped lenses; large tier unavailable) over 0a05945e5f..917e341bc9; correctness/fit/test/performance found no Critical; Important (dead router-icon define) fixed in e854c178e1.
