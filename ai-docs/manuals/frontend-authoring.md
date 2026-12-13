---
summary: Required frontend authoring and runtime contract for TypeScript, scheduling, bounded residency, lifecycle, and regression gates.
---

# Frontend Authoring & Runtime Contract

## 1. Scope & Ownership

This is the authoritative frontend authoring and runtime contract for:

- `agents-plugin-tool/frontend/`
- `agents-plugin-tool/internal/wsdashboard/assets/`
- `agents-plugin-tool/internal/wswhiteboard/assets/`
- `agents-plugin-tool/internal/wsdashboard/generated_assets.go`

Standalone `site/remote/` and Go-literal static viewers are outside this binding
unless explicitly added. Standalone build commands below describe delivery,
not an extension of this scope.

Read [dashboard-style.md](dashboard-style.md) for CSS tokens and visual design,
[live-ui-workflow.md](live-ui-workflow.md) for live-source swap and EMS,
[performance.md](performance.md) for native Go/daemon storage and I/O, and
[testing.md](testing.md) for test conventions.

## 2. Authoring, TypeScript & Module Boundaries

### TypeScript

New independent frontend modules and new pure frontend logic are authored in
TypeScript: ESM, `strict: true`, under `agents-plugin-tool/frontend/src/`. They
compile into the git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`
and the daemon embeds that directory.

The existing `.js` assets (the classic-script fragments the dashboard and
whiteboard concatenate, and their `vm` tests) are not migrated by this rule. Do
not convert one as a side effect of another change; a conversion is its own
change.

### Module layout

| Path | Role |
| --- | --- |
| `frontend/src/<name>.ts` | One entry per top-level non-test file; becomes `generated/<name>.mjs`. |
| `frontend/src/**/*.test.ts` | `node:test` unit tests, run on the `.ts` directly (Node type stripping). |
| `frontend/build.mjs` | esbuild bundle (ESM, es2022) of every entry. |
| `frontend/tsconfig.json`, `tsconfig.test.json` | `tsc` only; browser modules get no Node globals, tests do. esbuild strips types and reports none. |
| `internal/wsdashboard/assets/generated/` | Build output, git-ignored. Only `PLACEHOLDER` is tracked. |
| `internal/wsdashboard/generated_assets.go` | `generatedAsset(name)`: the dev root when dev assets are on, else the embedded copy. |

Shared bridge types live in `frontend/src/lib/`. Keep shared code in
subdirectories of `src/` so it is not mistaken for an entry. Spell relative imports with the `.ts` extension; the
tsconfig enables `erasableSyntaxOnly`, so no enums or parameter properties.

### Commands

Run from `agents-plugin-tool/frontend/`:

| Command | Does |
| --- | --- |
| `npm ci` | Install the pinned toolchain (esbuild, typescript, @types/node). |
| `npm run typecheck` | Typecheck browser modules and tests with their separate tsconfigs. |
| `npm test` | Run `node --test "src/**/*.test.ts"`. |
| `npm run verify` | `tsc` on `tsconfig.json` (browser modules, no Node types) and `tsconfig.test.json` (tests, Node types), the unit tests, and the Go static source contract (`internal/frontendcontract`). CI and release run it. |
| `node build.mjs [--install]` | Build once; `--install` runs `npm ci` first unless a content stamp (package files, OS, CPU) matches. |
| `node build.mjs --watch` | Rebuild on save; with dev assets on, the next request serves it. |
| `node build.mjs --check` | Compile in memory, write nothing, never installs. |
| `node build.mjs --target=site` | Build the standalone remote-chat PWA into git-ignored `site/remote/app.mjs`. |
| `node build.mjs --target=site --check` | Check the standalone PWA compilation in memory without writing output. |

A full build takes tens of milliseconds.

### Build and no-Node delivery

Node is a build-time dependency only; the daemon and the shipped binary need
none. `go build` and `go test` never invoke Node, so the build must already
have run when a binary embeds modules:

- `scripts/dev.py` (`rerun daemon`) builds the frontend before either go build.
  With no `node` on PATH it warns, saying whether any generated module is present.
- `build-release-assets.sh` and the Windows smoke jobs build it before go build
  and assert the seed and companion stage modules exist and are non-empty.
- `ws-mcp-CI` builds it, runs `verify`, and sets `WS_REQUIRE_FRONTEND_BUILD=1`
  so the Go smoke test fails, instead of skipping, if a module is missing.
- A clean checkout that skips the build still compiles and passes `go test`:
  `PLACEHOLDER` keeps the embed valid and the build-dependent smoke test skips.
  The launcher builds the frontend before source-build repair when Node is
  available. The companion stage uses its Canvas2D tints when the module is absent.

### Consuming a module

Read it with `generatedAsset("<name>.mjs")`. With dev assets on it reads only
the dev root, so a module missing there is an error, not a fallback to the
embedded copy. Each call returns a fresh copy of the bytes; cache them. Serve
it like the other lazy-loaded ES modules (content-hashed name, behind the
access guard; see `companion_vrm_asset.go`). Add a tracked Go test that reads the module through
`generatedAssetFrom` with a temp dev root, as `generated_assets_test.go` does,
so the test does not depend on a build having run.

### Delivery prohibitions

Do not:

- Commit anything under `assets/generated/` except `PLACEHOLDER`.
- Add a runtime Node dependency, or load TypeScript in the browser.
- Name a ticket, commit, or this repository's layout in text a module emits to
  an agent; [shipped-surface-boundary.md](shipped-surface-boundary.md) governs that.

## 3. Enforced Single Read/Write Frame Scheduler Contract

The canonical order is **Read -> Compute -> Write**. This supersedes the old
reversed statement in `performance.md`.

Use one scheduler instance per document: `wsReadPhase` / `wsWritePhase`, with a
typed TS `LayoutScheduler` bridge. Standalone whiteboard installs the same
scheduler with no immediate-execution fallback.

Read callbacks MUST be read-only: no DOM, style, or attribute writes, including
inserting measurement probes. Split probes into creation in a write phase,
measurement in the next frame's read phase, and cleanup in a write phase.
Write callbacks and raw scroll, pointer, and mutation listeners MUST NOT query
layout geometry, including `getBoundingClientRect`, `getComputedStyle`,
`scrollTop`, `clientHeight`, and `offsetHeight`. Listeners record intent and
queue scheduler work; compute uses the shared read snapshot.

Work queued by writes runs on the next frame. Jobs carry owner, key,
generation, and cancellation; coalesce by owner/key, reject stale generations,
and cancel on owner teardown. Bound draining by job count and frame budget so
recursive queuing cannot monopolize a frame. Raw capturing `scroll` listeners
and standalone `requestAnimationFrame` loops are prohibited outside designated
scheduler/rendering adapters.

## 4. DOM & Retention Ceilings (Preventing Long-Lived Accumulation)

Account per document for connected DOM, detached retained nodes, cached data
bytes, and active protection leases. Board, conversation, whiteboard history,
probes, and embedded frames share the residency ceiling; separate component
caps must not hide aggregate growth. Define finite measured ceilings in the
budget fixture and count embedded-document residency in the composite total.

Collapsed topics retain scalar rehydration state (`key`, `revision`, `height`,
`cursor`, `disclosureState`, `draftState`), never detached DOM trees in JS caches.
Moving nodes into `<template>` or `DocumentFragment` still counts as retention.

**Bidirectional rolling eviction (owner `(3743)=a`):** Whiteboard history
streams and conversation timelines, including unpinned and scrolled-up views,
evict off-screen items farthest from the reading anchor in either direction.
Preserve the reading anchor, scroll stability, and gap/cursor recovery.
Full-history search uses application search rather than mounting all historical
DOM.

**Bounded reasoned protection leases (owner `(3744)=a`):** Protect active
focus/IME, text selection, unsaved drafts, live asks, active terminals, and
docked views through explicit leases with lifecycle release events. Record the
owner and reason; release on completion, save, selection/focus end, undock, or
owner disposal as applicable. Never silently destroy active edits, IME,
selection, or asks. When protected residency fills the ceiling, pause automatic
expansion of new optional content and expose a manual load affordance.

## 5. Visibility, Activity Lifecycle & Opt-In Cosmetic Policy

**Hidden/closed/off-screen zero-work invariant:** Hidden documents, closed
drawers/overlays (including the tracker drawer and scenery overlay), and
off-screen/disposed components MUST cancel frames/timers, short-circuit scroll
work immediately, and suspend expensive observers and geometry synchronization.
Preserve semantic state and urgent notifications; resume visual work only when
active and visible.

**Opt-in cosmetic 3D companion policy (owners `(3741)=b`, `(3742)=b`):** The VRM
companion is opt-in cosmetic content. Visible low-FPS idle breathing and
scroll-time animation stay alive while opted-in and visible. Stop completely
when opted-out, hidden, or rail-invisible. Route scroll-velocity reads through
`wsReadPhase`; skip redundant character layout DOM reads when layout is clean.
Separate prompt semantic relay events from dirty-only geometry snapshots so
pure scroll does not re-serialize full context. This visible animation budget
is the explicit exception to otherwise frame-free settled screens.

## 6. Minimal Rendering & Interaction Preservation

Patch DOM by key; do not recreate unaffected subtrees. Share measurement
snapshots per frame/read pass and probe key, reusing `ResizeObserver`
`borderBoxSize` / `contentRect` instead of measuring again. Use CSS containment
where clipping is safe and `content-visibility` where useful: it skips painting,
NOT DOM node retention, and does not satisfy the residency ceiling.

Use compositor-only `transform` / `opacity` animation for DOM motion; keep
gradients, filters, and shadows static. Preserve drafts, IME, selection, asks,
focus, and reading anchors through updates, eviction, switches, and teardown.
Count DOM operations and forced layouts on frequent message/frame paths.

## 7. Mandatory Regression Gates

These are required acceptance gates, not claims that current runtime code or
test coverage already satisfies them. Missing coverage is an explicit gap;
it must not be reported as a passing gate.

**Static source contract:** A fail-closed Go test scans all three frontend
trees in Section 1 without Node or Playwright. Reject raw scroll-time geometry
reads, read-phase DOM writes, and unsanctioned rAF loops outside a shrinking
symbol-level allowlist of designated adapters. No file-wide exemptions; entries
name their symbol, reason, and removal condition. Unclassifiable changed code
fails closed. The gate lives in `internal/frontendcontract` and runs from
`npm run verify`.

**Composite long-lived accumulation browser budget:** Exercise heavy history
traversal, bidirectional scrolling, companion opted-in and opted-out, scenery,
a docked panel, and an A -> B -> A switch together. Gate connected DOM plateau,
detached body DOM = 0 after settle, pure-scroll forced layouts = 0 across
same-origin documents, a layout duration cap, and idle quiescence. Require
0 cosmetic callbacks when hidden/opted-out and a bounded visible opted-in
budget. Record fixture sizes, settle interval, numeric caps, and observed
values so repeated traversal cannot conceal accumulation behind a short trace.

## 8. Definition of Done for Frontend Changes

- Read this contract and the applicable linked manuals.
- Run build/typecheck and the static source contract gate.
- Run relevant unit and interaction tests; verify lifecycle teardown.
- For layout, residency, or runtime changes, pass the composite browser gate.
- Record commands, observed evidence, and any missing or deferred gates in the
  commit or handoff; never label an unrun gate as passed.
