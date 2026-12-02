---
title: "ws-view.js 모듈 분할 및 TypeScript 번들 전환"
related:
  261201-feat-ws-whiteboard-view-dsl: introduces the ws-view.js runtime (done)
  261201-feat-ws-chat-view-dsl: shares ws-view.js for chat reply <ws:view> frames (done)
  261202-feat-ws-view-readable-articles-and-math: expanded ws-view.js with article/typography/math primitives (done)
---

# Split ws-view.js into modular TypeScript bundles

## Background

After the fullscreen Mermaid viewport expansion (`0fef972e0`), `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` reached `144,275` bytes (~140.9 KiB) as a single classic-script monolith mixing `<ws:view>` XML/template parsing, interactive component rendering, Mermaid orchestration, and the fullscreen viewport/zoom modal.

Per owner `(59)=a` (2026-12-03), keep `0fef972e0` untouched through the v0.55 canary so no untested structural churn enters the canary window, then modularize `ws-view.js` into clean typed modules under `agents-plugin-tool/frontend/` built via `frontend/build.mjs` per `ai-docs/manuals/frontend-typescript.md`.

## Decisions

- **Post-v0.55-canary execution (owner `(59)=a`, 2026-12-03):** Defer modularization until after v0.55 canary; do not alter `0fef972e0` behavior during the canary window.
- **Compatibility tier `T0`:** Client-side runtime bundling refactor only (`ai-docs/manuals/release-compatibility.md`); no `<ws:view>` DSL syntax, server payload, MCP tool, or store format change.

## Constraints

- **TypeScript build contract:** Follow `ai-docs/manuals/frontend-typescript.md` (`strict: true`, `erasableSyntaxOnly`, relative `.ts` imports, shared sub-modules under `frontend/src/lib/` or a dedicated directory so `build.mjs` emits only the intended entry bundle(s) into `agents-plugin-tool/internal/wsdashboard/assets/generated/`, never commit generated outputs other than `PLACEHOLDER`).
- **Sandboxed iframe execution:** `<ws:view>` frames run under `frameSandbox` (`allow-scripts allow-popups allow-popups-to-escape-sandbox`, no `allow-same-origin` in `agents-plugin-tool/internal/wswhiteboard/render.go`). Ensure the generated bundle format (ESM/IIFE compatibility, asset serving via `wsdashboard`/`wswhiteboard` content-hashed routes, and clean checkout without Node per `frontend-typescript.md`) works inside `srcdoc` iframes and dev-asset reload mode.
- **Visual & behavioral parity:** Preserve all existing `ws-view` UX, CSS contracts (`ws-view.css`), Mermaid fullscreen viewport/zoom behavior, and accessibility/animation-pause semantics (`ai-docs/manuals/dashboard-style.md`).
- **Tests:** Follow `ai-docs/manuals/testing.md` (`npm run --prefix frontend verify`, `node --test`, Go `generatedAssetFrom` tests, and existing `ws-view.test.cjs` / `ws-view-fullscreen.browser.cjs` Playwright suites).
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)

## Phases

### Phase 1: Extract parser, renderer, Mermaid, and fullscreen modules under frontend/ with parity tests

Extract the functional responsibilities of `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` into typed TypeScript sub-modules under `agents-plugin-tool/frontend/src/` (covering XML/template parsing, view primitive rendering, Mermaid hydration/interactivity, and the fullscreen viewport/zoom controller) and a clean entry module compiled by `frontend/build.mjs`.

Verification:

- `npm run --prefix agents-plugin-tool/frontend verify` (`tsc` typecheck + `node --test 'src/**/*.test.ts'`) passes with new unit/parity tests covering parser, renderer, Mermaid bridge, and fullscreen viewport state.
- `node agents-plugin-tool/frontend/build.mjs --check` succeeds cleanly with zero side-effect edits to `ws-view.js` yet.

### Phase 2: Cut over asset registration and retire monolith ws-view.js

Wire `wsdashboard` / `wswhiteboard` asset registration (`agents-plugin-tool/internal/wsdashboard/generated_assets.go` and `agents-plugin-tool/internal/wswhiteboard/render.go`) to serve the built bundle cleanly in embedded, dev-assets, and clean-checkout modes, add a `generatedAssetFrom` Go test, and retire the monolith `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`.

Verification:

- Existing Node and Go `ws-view` test suites (`wswhiteboard/testdata/ws-view.test.cjs`, `wswhiteboard/testdata/ws-view-fullscreen.browser.cjs`, `TestCSSClassesDoNotCollideAcrossModules`, `generated_assets_test.go`) pass without regressions.
- `python3 scripts/generate-package-assets.py --check`, `GOOS=windows go vet ./...`, and Playwright fullscreen/chat `<ws:view>` browser tests pass.
