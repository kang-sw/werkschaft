---
title: "컴패니언 배경 WebGL 메인스레드 동기 초기화·티어 전환 스톨 제거"
related:
  261205-feat-scenery-persistent-cache-and-json-loaf-slicing: prior work on scenery persistent cache and LoAF slicing
  261214-refactor-webgl2-scenery-offscreencanvas-worker: OffscreenCanvas worker boundary and fallback path
  261216-bug-session-switch-fresh-read-hydration-503: sibling ticket split from companion-tick-and-503 investigation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5eaabfac6d9d9d6a
sage-review-completeness-reviewed: 5eaabfac6d9d9d6a
---

# Eliminate Main-Thread Synchronous WebGL Init and Tier-Change Stalls in Companion Scenery

## Background

Main-thread scenery mounts can use either sliced async initialization or synchronous initialization. Production manager mounts already pass `asyncInit: true` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js#L290), and worker fallback preserves that option through `mountInner()` and the host wrapper (agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts#L212-L218; agents-plugin-tool/frontend/src/scenery/scenery-host.ts#L157). Fallback therefore does not inherently select the synchronous branch. When `asyncInit` is absent or false, shader and noise generator stages are drained synchronously. Independently of that option, tier changes synchronously reallocate targets and invoke bake/preview work. Individual WebGL calls and preview work also remain synchronous within async initialization (scenery-renderer.ts#L302-L325). These are potential main-thread stall sites; current multi-hundred-millisecond durations and their contribution to dashboard/companion freezes require fresh traces.

Verified code anchors on local `develop` (`2e93d1fa90`, 2026-12-17; named scenery sources match HEAD):

- `agents-plugin-tool/frontend/src/scenery/math-utils.ts:176-221`: `compileProgram()` invokes `runInitSync()`; `compileProgramSteps()` performs `compileShader`, `linkProgram`, status checks, and uniform queries, polling `KHR_parallel_shader_compile` only when `parallel` is supplied.
- `agents-plugin-tool/frontend/src/scenery/init-tasks.ts:36-43`: `runInitSync()` drains the generator in a tight loop without yielding to the browser frame loop.
- `agents-plugin-tool/frontend/src/scenery/sky-gl.ts:42-91, 97-115`: synchronous `buildNoise()` wrapper allocates 3D textures, checks framebuffer status, renders slices, and calls `generateMipmap()`; lines 97-115 issue repeated synchronous `getParameter()` queries.
- `agents-plugin-tool/frontend/src/scenery/sky-tier.ts:29-78`: target-bank allocation and `reallocateUnitTargets()` execute synchronously.
- `agents-plugin-tool/frontend/src/scenery/sky-base.ts:519-542, 553-604`: `setTier()` reallocates targets immediately and calls `stepBake(0, NaN)`; lines 553-604 run bake/preview work synchronously.
- `agents-plugin-tool/frontend/src/scenery/scenery-renderer.ts:302-345`: async mode installs `KHR_parallel_shader_compile` and uses `createSkyBaseAsync()`, whereas the non-async branch calls synchronous `createSkyBase()`.
- `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:160-190, 212-218`: worker unsupported/failure fallback replaces the canvas and calls the injected `deps.mountMain(main)` with the original options, including `asyncInit`; selector-ineligible mounts call `deps.mountMain(options)` directly (agents-plugin-tool/frontend/src/scenery/scenery-mount.ts#L71-L78).

## Decisions

- Split companion scenery WebGL main-thread stalls (this ticket) and session-switch fresh-read/hydration 503 latency (`261216-bug-session-switch-fresh-read-hydration-503`) into two independent `todo/` tickets (`(5301)=a`, `(5375)=a`).

- **Scheduling and publication (technical).** Reuse `runInitAsync` task boundaries and pause/cancel hooks in the production main-thread path for cold mount, restore and tier changes. Split the remaining all-unit preview and target loops into bounded work, at most one unit per task, subdividing expensive batches further where traces show a stall. Keep the last complete tier drawable until every enabled replacement preview is ready, then commit resources and profile together. A cold mount keeps its existing static fallback until the complete first preview. Rejected: an async wrapper around the same tight loop, microtask-only yields, or publishing partially initialized banks. These still block paint or show incomplete frames.
- **Mount compatibility (announced, `4ce5a713d5`, `7339d8eca2`).** Preserve synchronous default mounts, legacy registry factories and direct `createSkyBase` callers. The manager already opts into sliced init. Keep its option across both fallback routes and leave successful worker behavior and the synchronous host handle intact. Restricting synchronous creation to tests would break those callers.
- **T0 transparent.** Only scheduling inside the bundled renderer changes. Both versions consume the same mount options (`types.ts:254-270`, `scenery-host.ts:157`) and worker messages (`scenery-worker-proxy.ts:494`, `scenery-worker-runtime.ts:116`). The launcher preference (`gal-launch.js:21`) and stored data stay unchanged in both directions. No recovery is needed.

- **Host selection (technical).** Select staged previews and transitions privately in the async main-thread host. Rejected: selecting on `asyncInit` or external presentation alone, since the worker receives both (`scenery-host.ts:133-159`, `scenery-worker-runtime.ts:87-124`).
- **Replacement preview state (technical).** Bind preview snapshots, bake setup and fades to the pending bank and profile together. Rejected: preparing the new tier through the live profile, since layer geometry and fade rates depend on that profile (`sky-bake-setup.ts:41-68`, `sky-fade.ts:47-57`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Preserve OffscreenCanvas worker rendering behavior when the worker path succeeds, and preserve visual parity of sky noise, tier transitions, and fallback rendering.
- Keep disposal/unmount cancellation safe so an in-flight sliced init or tier reallocation aborts cleanly without touching a destroyed WebGL context or leaking GPU resources.

## Prior Decisions

- 3b46b775da (2026-12-15, commit): "Use the existing local subscription so worker messages and renderer interfaces stay unchanged." — bearing: constrains
- 7339d8eca2 (2026-12-15, commit): "The first hidden presentation blocks init." — bearing: constrains
- 35f9e5195b (2026-12-15, commit): "core never references document/window/HTMLElement/matchMedia/observers/global devicePixelRatio" — bearing: constrains
- 1880989a8b (2026-12-12, commit): "The owner allows up to ten seconds for a refresh to keep foreground work responsive." — bearing: supports
- 4ce5a713d5 (2026-12-05, commit): "preserve synchronous default mounts and legacy registry" — bearing: constrains
- 3f2464c08d (2026-12-05, commit): "Populate every active unit on the cold preview so a compact sky never starts blank" — bearing: constrains
- 261216-bug-session-switch-fresh-read-hydration-503 (2026-12-16, Decisions): "Split session-switch fresh-read/hydration 503 latency (this ticket) and companion scenery WebGL main-thread stalls" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Named scenery renderer, init-tasks, sky-base, sky-tier, sky-gl, math-utils and worker-proxy sources |
| scope.surface | cross-module | Shared renderer initialization and sky tier lifecycle used by host and worker |
| scope.new_public_symbol | no | Reuse existing renderer and task interfaces with private helpers |
| scope.new_type_contract | no | Host, worker protocol and synchronous mount contracts preserved |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/scenery/init-tasks.test.ts; agents-plugin-tool/frontend/src/scenery/scenery-host-tier.test.ts; agents-plugin-tool/frontend/src/scenery/scenery-renderer.test.ts |
| complexity.reuse_points | confirmed | runInitAsync and generator stages already exist in init-tasks.ts, math-utils.ts and sky-gl.ts |
| complexity.side_effect_risk | high | Yields introduce disposal and context-loss boundaries around GPU allocation and tier publication |
| risk.correctness | high | Preserve target rollback, GL state restoration and visual parity while yielding |
| risk.fit | moderate | Existing async generator machinery fits init but tier reallocation is synchronous |
| risk.test | high | Real driver stalls and extension availability require browser traces beyond GL doubles |
| risk.security_or_contract | moderate | Shared sync mount and tier behavior must remain compatible with current callers |

## Phases

### Phase 1: Eliminate Synchronous Main-Thread WebGL Stalls on Scenery Init and Tier Changes

1. Trace manager mount through direct ineligibility and worker failure. Compare the cold and restored `asyncInit` paths with the successful worker control. Retain per-program KHR polling when available and per-program task boundaries without it. Inspect noise batches, target creation and `nextSky.stepBake(0, 0)` independently. Replace the async main-thread path's synchronous cold `previewAll` drain with staged previews before readiness.
2. Route both initial-size correction and hysteresis-driven tier changes in `scheduleTierCheck` through one main-thread async transition. Replace the eager `reallocateUnitTargets` plus `stepBake(0, NaN)` sequence there. Reuse the existing threshold, hold interval, formats, warm-up and fade semantics. Keep one pending bank at most. Give its preview helpers the replacement profile and resources before publication. Keep tier cancellation and timing separate from initialization statistics. Coalesce resize reversals to the latest valid tier and revalidate dimensions, context epoch and current weather/seed before committing. Resume from coherent inputs or discard stale work.
3. Restore shared GL state at each slice boundary and avoid restoring deleted bindings. Preserve the old bank on failure, release partial resources on cancellation and retire replaced targets once. Suspend on hidden/OFF without recurring frames or GPU draws, resume through the existing lifecycle, and invalidate continuations on disposal or loss. Recover on a fresh context without changing the saved preference.

Verification expectations:

- Capture comparable before/after Chromium traces for cold mount, restoration and both tier directions using the forced fallback in `TestSceneryPortalBrowser`. Include a successful worker control, the no-KHR case and KHR polling coverage with a GL double if necessary. Record long tasks, maximum task duration and intervening input/paint opportunities. Use the 50 ms init target from 261205-feat-scenery-persistent-cache-and-json-loaf-slicing Decision 10. Report indivisible driver costs and no-KHR maxima separately. Require bounded steps and an actual task yield between batches, even if the original stall duration does not reproduce.
- Extend the host tier, fallback and sky tests with controlled yields. Assert no partial first frame, one atomic promotion, rollback on allocation failure, latest-size wins, no stale GL calls or leaked targets after mid-slice disposal/loss, and zero suspended draws. Preserve the synchronous immediate and hidden-tier assertions in `scenery-host-tier.test.ts:57-106`. Test async suspension separately and verify replacement preview parameters and unchanged init counters. Check visual parity at matched seed, weather and viewport, tier thresholds, synchronous callers and zero main-thread scenery rAF on worker success.
- Run frontend unit tests and build/typecheck gates per `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md`.
