---
title: "인터랙티브 뷰어 경량 UI 키트(CSS·미디어 뷰어·핸드오프 바) 및 작성 가이드"
blocked-by:
  - 261221-feat-ws-interact-local-mount-delta-handoff
related:
  261221-feat-ws-interact-local-mount-delta-handoff: "prerequisite core runtime & bridge"
---

# Thin UI kit (CSS, media viewer, handoff bar) and authoring guide for the interactive viewer

Follow-up to `261221-feat-ws-interact-local-mount-delta-handoff`
(blocked-by: prerequisite core runtime & bridge). This ticket adds only the
optional presentation layer and its authoring guidance; the mount registry,
capability route, delta store, `ws/interact.mount` tool, sandbox bridge, and
wsinbox handoff are owned by the prerequisite ticket and are consumed here
unchanged (T0 alignment: no new MCP/wsinbox/board fields are introduced by
this ticket — see Open Decision Queue item (19) in the prerequisite ticket).

## Background

Owner decision (17)=a cuts an overbuilt interactive-viewer platform to a slim
Local-First pair. The prerequisite ticket lands the UI-agnostic core
(decisions (01), (05), (13), (14)); this ticket is the optional thin UI kit +
authoring guide half of decision (17).

Empirical downstream audit (Autolabel_TGV): 5 distinct visual review galleries
in 3 weeks, plus 2 more galleries observed in `D:/Temp/`:

- 4/5 were 100% offline local-disk data; 5/5 worked on local snapshots
  (AutoLAB 400-hole Pilot #1 fetched locally in ~10s, 1.88 MB total:
  400 JPEGs 1.11 MB, `data.js` 724 KB, `index.html` 82.8 KB / 2,299 lines).
- 0/5 needed a daemon-side Goja backend (even the 68,312-hole SEC-261215 case
  used agent Python pre-aggregation + browser JS).
- Real pain on throwaway `file:///` HTML bundles: (1) broken read-only feedback
  loop (no click -> agent delta), (2) detached orphaned browser tab outside the
  Whiteboard trail, (3) ~87% repeated boilerplate per gallery (measured on
  2,299 lines: 51.3% CSS 1,179L, 23.1% lightbox/zoom-pan/
  brightness-contrast/keyboard/helpers ~530L, 12.6% shell ~290L, only 13%
  ~300L domain logic), (4) large-folder `data.js` inlining friction.

That ~87% boilerplate is exactly what this kit absorbs once, so a gallery or
mockup bundle keeps only its ~300L of domain logic. Local-First also serves
general UI mockups (A/B option picking with click-to-handoff), generated
report/figure QA, and offline benchmark/diff reviews, while keeping the
prerequisite ticket's clean `source.kind` provider seam so a future remote
on-demand pagination source (50k+ remote datasets) stays T0-additive without
rewriting the card surface, sandbox bridge, delta store, handoff, or this kit.

All `internal/...` paths below are relative to `agents-plugin-tool/` unless
they start with `agents-plugin-wsflow/`, `scripts/` or `ai-docs/`.

## Decisions

Confirmed by Owner decision (17)=a. Only confirmed items are recorded here;
everything unconfirmed lives in `## Open Decision Queue` below. The core items
(01) and (14) are owned by the prerequisite ticket and consumed here; they are
restated so this ticket is readable on its own.

- **(01) Dedicated dashboard interactive view from a Whiteboard topic card.**
  A topic card carries an inline launcher; opening it shows the mounted bundle
  in a full-viewport view. Remote Chat shows only a compact read-only
  summary/status for the same mount. This kit renders inside that view only.
- **(05) Both bundle shapes.** Support ad-hoc agent-authored HTML bundles and
  reusable repo-tracked HTML templates through the same mount; the kit is
  opt-in for any HTML bundle, never mandatory.
- **(13) Decoupled 2-layer architecture.** The UI-agnostic daemon runtime and
  host bridge (prerequisite ticket) stay separate from this optional UI kit,
  with a clean provider extension seam for future remote on-demand pagination
  behind `source.kind`.
- **(14) Sandboxed local folder read + keyed delta persistence.** The kit
  mutates state only via `window.wsInteract.state.*` (keyed delta helper) —
  no full-file dump or full-list reload on every check (AhnLab V3-safe).
- **(17) Slim Local-First scope.** Cut ~85-90% of the overbuilt platform scope
  and ship as 2 slim tickets: prerequisite core mount + fullscreen + delta +
  handoff, then this optional thin UI kit + authoring guide.

Rejected:

- External HTTP connectors & repo connector blueprints — the agent already
  holds credentials and pulls snapshots locally in seconds; deferred cleanly
  behind a future `source.kind` provider seam if >50k remote pagination demand
  emerges.
- Local wscred PAT vault & connector consent UX.
- Daemon-embedded Goja backend JS runtime — 0/5 real cases needed it; agent
  Python + browser V8 suffice.
- Closed declarative XML UI DSL (`<ws:interact>`/`<i:*>` compiler & expression
  engine) — replaced by standard HTML/CSS/JS inside an opaque-origin sandboxed
  iframe + optional thin UI kit (this ticket).
- External-write 1.5s hold-to-confirm modal — the card never mutates external
  servers or workspace source directly; the agent executes downstream writes
  under existing approval flows. The handoff bar's Send action reaches only
  `window.wsInteract.handoff`.
- Mandatory virtual grid framework in v1 — native CSS grid +
  `loading="lazy"` measured instant at 400 crops; a virtualizer is deferred
  unless >1,000+ visible DOM cards prove needed.

## Constraints

Manuals (read before implementing; `ai-docs/manuals/<name>.md`):

- `shipped-surface-boundary.md` — the playbook text and every emitted string
  ship downstream; keep the kit surface minimal and versioned.
- `skill-authoring.md` — authoring standard for the new playbook(s).
- `wsflow-mirroring.md` — canonical wsflow skills/resources packaging and
  mirroring rules for the authoring playbook placement.
- `release-compatibility.md` (T0) — additive-only; this ticket introduces no
  new wire fields and must stay patch-compatible with the prerequisite core.
- `performance.md` — bounded hot RAM cache, lazy native `<img loading="lazy">`
  grids, no whole-file rewrite per check; the kit must not regress the
  core's AhnLab V3-safe I/O discipline.
- `testing.md` — unified wait criteria, `TestTestwaitRatchet`, and
  `TestWindowsTestStaticGuards` OS/CI parity for any new tests.
- `dashboard-style.md` — borderless Material tonal tokens are the kit's CSS
  foundation (no one-off palette).
- `frontend-authoring.md` — zero-framework strict vanilla TS, single
  Read-Compute-Write scheduler, bounded residency, `hidden`=zero-work, no
  `generated/` committed.
- `live-ui-workflow.md` — FE-first live-source loop for kit work and dogfood.

Verified seams this ticket builds on (prerequisite ticket owns the runtime;
cited here literally because the kit's static-asset serving and build shape
depend on them):

- Frontend build & wsflow playbooks: `agents-plugin-tool/frontend/build.mjs:2-4,27-29,79-127,250-620`
  (ESM entries vs secondaryBuilds classic IIFE + pruneStale);
  `internal/wsdashboard/generated_assets.go:17-20,44-47,76-84` (*.mjs only);
  `internal/wswhiteboard/render.go:405-420` (FrameAsset static embed
  precedent); `scripts/generate-package-assets.py:20-27,86-105`;
  `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md:1-6` &
  `rsrc/mockup-writer/mockup-writer.md:1-11`.
- Sandbox/CSP seam the kit must fit (owned by prerequisite ticket, ODQ (20)):
  `internal/wsdashboard/fs_capability.go:118,201-229,260-329` (shape-only
  previewCapability + HMAC validation + 404 + capRefused + capCORS + CSP);
  `mockup_route.go:138-205` (mintMockCapability, fsMockCSP);
  `internal/wswhiteboard/render.go:465-505` (inert placeholder, frameSandbox
  without allow-same-origin);
  `internal/wsdashboard/assets/dashboard-frames.js:92-149`;
  `internal/wswhiteboard/assets/doc-frame.js:2-14,45`.
- T0 seam the kit consumes unchanged (ODQ (19), prerequisite ticket):
  `internal/wswhiteboard/entry_json.go:9-42` (Entry unknown-field round-trip
  preservation T0 proof); `internal/wsinbox/inbox.go:162-243,364-390` (Entry
  JSON unknown-field T0); `internal/wsinbox/cron.go:26-49` (escape + render
  precedent); `cron_test.go:415-435` (T0 proof).

## Prior Art

Reuse, do not reinvent: the `lead-mockup` / `mockup-writer` playbook pair is
the structural template for the authoring guide below
(`agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md:1-6`,
`rsrc/mockup-writer/mockup-writer.md:1-11`); the FrameAsset static-embed
precedent (`internal/wswhiteboard/render.go:405-420`) is how dashboard assets
reach frames; `frontend/build.mjs:79-127,250-620` already supports classic
IIFE secondary builds alongside ESM entries, which is the build path for
`ws-kit.js` (see ODQ (21)).

## Contract Sketches (literal)

### 1. Static kit assets (opt-in, classic scripts)

```text
ws-kit.css   — static CSS asset, served with CORS for opaque-origin frames
ws-kit.js    — classic IIFE bundle (NOT ESM), following secondaryBuilds
```

`ws-kit.css` contains exactly the shared gallery/mockup chrome, on
`dashboard-style.md` tonal tokens:

```css
/* tokens: --ws-tonal-* surface/on-surface/outline, spacing, radius, type scale */
/* layouts: .ws-grid (native CSS grid), .ws-split, .ws-page, .ws-stack */
/* components: .ws-kpi-card, table.ws-compact, .ws-chip (filter chips),
   .ws-badge, input[type=range].ws-slider, .ws-toast */
```

`ws-kit.js` is a classic IIFE (no `import`/`export`, no modulepreload) that
registers two custom elements and nothing else global:

```js
(function () {
  // <ws-media-viewer> and <ws-handoff-bar> registration;
  // reads window.wsInteract (prerequisite-ticket bridge) lazily;
  // no-ops cleanly when the bridge is absent (plain file:// bundle).
  customElements.define("ws-media-viewer", WsMediaViewer);
  customElements.define("ws-handoff-bar", WsHandoffBar);
})();
```

### 2. Literal HTML usage

```html
<link rel="stylesheet" href="<mount-prefix>/ws-kit.css">
<!-- opt-in static kit assets are served with CORS for opaque-origin frames;
     <mount-prefix> = /s/<reply-id>/interact/mount/<cap> (see prerequisite
     ticket Contract Sketch 2); the exact static kit path is allocated by
     the prerequisite-ticket core -->

<ws-media-viewer
  src="crops/hole-{id}.jpg"
  items="items.json"
  id-field="id"
  wheel-zoom="true"
  drag-pan="true"
  brightness-contrast="true"
  keyboard="arrows+esc">
</ws-media-viewer>
<!-- wheel/drag zoom+pan, brightness/contrast sliders, <-/->/Esc nav,
     item list binding via items attribute; selections/tags flow to
     window.wsInteract.state.patch / patchBatch -->

<ws-handoff-bar
  summary-field="handoff-summary"
  tagged-filter-event="ws-interact:tagged-filter"
  undo="true"
  reset="true">
</ws-handoff-bar>
<!-- live saved-delta count (dirtySinceHandoff), tagged-only filter event,
     undo/reset, Send to Agent wired to
     window.wsInteract.handoff({ scope: "since_last_handoff" })
     with an handoffSeq badge updated from the handoff result -->
```

Both elements must work with zero kit CSS/JS present (vanilla bundle) and
with the kit present; the kit never requires the closed XML DSL — bundles
stay standard HTML/CSS/JS inside the opaque-origin sandboxed iframe.

### 3. Authoring playbook placement

```text
agents-plugin-wsflow/rsrc/lead-interact/lead-interact.md      (lead-facing)
agents-plugin-wsflow/rsrc/interact-writer/interact-writer.md  (writer-facing)
```

Structure follows `lead-mockup` / `mockup-writer` exactly: a lead-facing
entry playbook plus a writer-facing companion, each with `modes: [vanilla,
wsflow]` (vanilla = hand-written HTML using the kit or not; wsflow = using
the ws-kit CSS/JS + `window.wsInteract` bridge), a `manifest.json` SHA-256
pin for the shipped assets, and discovery tests asserting the pair is
findable — with zero ambient lead-prompt bloat (no new standing instructions
in the static lead prompt; the kit is discovered through the playbook pair,
not prompt tax).

## Open Decision Queue

Last ID: (21)

- (18) [open] [announced] Ticket placement and clean branch replacement:
  replace the 5 unmerged heavy draft tickets (kept only on obsolete local
  branch `docs/ws-interact-tickets`) with 2 sequential `todo/` tickets on
  clean branch `docs/ws-interact-local-first` off `origin/develop` (no epic
  wrapper needed for a 2-ticket linear pair).
  Citation: (17)=a, ticket-conventions, rule.hub-role-boundary.
- (21) [open] [technical] Opt-in static `ws-kit.css` + classic IIFE
  `ws-kit.js` + dedicated authoring playbook over closed XML DSL, mandatory
  ESM-only kit, or ambient lead prompt additions — works natively inside
  opaque-origin sandboxed frames with zero ambient prompt tax.
  Details: classic IIFE bundle via `frontend/build.mjs` secondaryBuilds +
  static CSS asset served with CORS for opaque-origin frames, optional for
  any HTML bundle, documented in
  `agents-plugin-wsflow/rsrc/<name>/<name>.md` (modes: vanilla + wsflow) over
  ESM-only `generatedAsset` (*.mjs only at `generated_assets.go:44-84`) or
  bloating the static lead prompt.

## Phases

### Phase 1: Thin UI kit, authoring playbook, and dual dogfood validation

Goal: once the prerequisite core (mount + fullscreen + delta + handoff +
`window.wsInteract` bridge) has landed, absorb the measured ~87% gallery
boilerplate into one opt-in kit and prove it on both real shapes.

Scope:

- `ws-kit.css`: tonal tokens, grid/split/page/stack layouts, KPI cards,
  compact tables, filter chips, badges, sliders, toast (Contract Sketch 1),
  built on `dashboard-style.md` tokens; native CSS grid +
  `loading="lazy"` images (no virtual grid in v1; rejected above).
- `ws-kit.js`: classic IIFE via `frontend/build.mjs` secondaryBuilds
  (`build.mjs:79-127,250-620`), registering `<ws-media-viewer>` and
  `<ws-handoff-bar>` per Contract Sketch 2; served as a static asset with
  CORS for opaque-origin frames (FrameAsset precedent,
  `render.go:405-420`), explicitly not via the ESM-only `generatedAsset`
  path (`generated_assets.go:44-47,76-84`).
- Authoring playbook pair (`lead-interact` + `interact-writer`, Contract
  Sketch 3): `modes: [vanilla, wsflow]`, `manifest.json` SHA-256 pin,
  discovery tests, zero ambient lead prompt bloat — mirroring
  `lead-mockup`/`mockup-writer` (`lead-mockup.md:1-6`,
  `mockup-writer.md:1-11`) and `generate-package-assets.py:20-27,86-105`
  plumbing (`scripts/generate-package-assets.py`).
- No core changes: T0 alignment with the prerequisite ticket's ODQ (19) —
  the kit consumes `ws/interact.mount`, the capability mount, and the
  `<ws:interact-handoff>` envelope exactly as landed there.

Verification (dual dogfood, both required):

- (a) 400-crop local visual review gallery rebuilt on the kit: domain HTML
  under 300 lines; brightness/contrast sliders, wheel/drag zoom+pan,
  `<-`/`->`/`Esc` navigation, and `patchBatch` tagging all work inside the
  opaque-origin frame; handoff bar sends a compacted feedback file and the
  agent receives the single `<ws:interact-handoff>` envelope; `handoffSeq`
  badge increments.
- (b) General UI mockup A/B variant picker: two variants, click-to-select
  writes keyed deltas via `patch`, Send to Agent hands the picked variant
  off with the same envelope; tagged-only filter and undo/reset behave.
- Fast quantitative gates first (frontend build/verify, asset generation,
  targeted untagged Go tests, discovery tests for the playbook pair); no
  unfiltered browser suites. Measure and record the boilerplate delta
  (kit vs the 2,299-line baseline) in the Phase Result.
