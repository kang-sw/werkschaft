---
title: "컴패니언 배경 WebGL 메인스레드 동기 초기화·티어 전환 스톨 제거"
related:
  261205-feat-scenery-persistent-cache-and-json-loaf-slicing: prior work on scenery persistent cache and LoAF slicing
  261214-refactor-webgl2-scenery-offscreencanvas-worker: OffscreenCanvas worker boundary and fallback path
  261216-bug-session-switch-fresh-read-hydration-503: sibling ticket split from companion-tick-and-503 investigation
---

# Eliminate Main-Thread Synchronous WebGL Init and Tier-Change Stalls in Companion Scenery

## Background

When the companion scenery renderer falls back to the main thread (`mountMain()` in `scenery-worker-proxy.ts`) or enters the non-async initialization branch (`createSkyBase()` in `scenery-renderer.ts`), WebGL2 shader compilation, 3D noise texture generation, framebuffer target allocation, and tier-change baking run synchronously on the main thread without frame-budget yielding. On cold mount, worker fallback, or tier transitions, this causes multi-hundred-millisecond main-thread stalls that freeze dashboard/companion interaction and animation ticks.

Verified code anchors on `develop` (`dc561d43`):

- `agents-plugin-tool/frontend/src/scenery/math-utils.ts:176-221`: `compileProgram()` invokes `runInitSync()`; `compileProgramSteps()` performs `compileShader`, `linkProgram`, status checks, and uniform queries, polling `KHR_parallel_shader_compile` only when `parallel` is supplied.
- `agents-plugin-tool/frontend/src/scenery/init-tasks.ts:36-43`: `runInitSync()` drains the generator in a tight loop without yielding to the browser frame loop.
- `agents-plugin-tool/frontend/src/scenery/sky-gl.ts:42-91, 97-115`: synchronous `buildNoise()` wrapper allocates 3D textures, checks framebuffer status, renders slices, and calls `generateMipmap()`; lines 97-115 issue repeated synchronous `getParameter()` queries.
- `agents-plugin-tool/frontend/src/scenery/sky-tier.ts:29-78`: target-bank allocation and `reallocateUnitTargets()` execute synchronously.
- `agents-plugin-tool/frontend/src/scenery/sky-base.ts:519-542, 553-604`: `setTier()` reallocates targets immediately and calls `stepBake(0, NaN)`; lines 553-604 run bake/preview work synchronously.
- `agents-plugin-tool/frontend/src/scenery/scenery-renderer.ts:302-340`: async mode installs `KHR_parallel_shader_compile` and uses `createSkyBaseAsync()`, whereas the non-async branch calls synchronous `createSkyBase()`.
- `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:8-11, 50-57, 158-218`: worker failure or unsupported-environment paths switch to `mountMain()`, exposing the synchronous main-thread renderer path.

## Decisions

- Split companion scenery WebGL main-thread stalls (this ticket) and session-switch fresh-read/hydration 503 latency (`261216-bug-session-switch-fresh-read-hydration-503`) into two independent `todo/` tickets (`(5301)=a`, `(5375)=a`).

## Constraints

- Implementation conventions and manuals required before editing:
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Preserve OffscreenCanvas worker rendering behavior when the worker path succeeds, and preserve visual parity of sky noise, tier transitions, and fallback rendering.
- Keep disposal/unmount cancellation safe so an in-flight sliced init or tier reallocation aborts cleanly without touching a destroyed WebGL context or leaking GPU resources.
- Mechanism choices (for example, whether `mountMain()` unconditionally enters the async time-sliced `createSkyBaseAsync()` path, how `setTier()`/`reallocateUnitTargets()`/`stepBake()` yield per frame budget, and whether synchronous `createSkyBase()` is retained solely for deterministic unit tests) remain open to settle before `ready/` promotion.

## Phases

### Phase 1: Eliminate Synchronous Main-Thread WebGL Stalls on Scenery Init and Tier Changes

Make main-thread scenery fallback initialization, shader/noise preparation, and tier-change target reallocation/baking yield within frame budgets instead of blocking the main thread in synchronous loops, while preserving existing worker-path behavior and safe cancellation on unmount.

Verification expectations:

- Capture before/after main-thread long-task / frame-stall traces on the `mountMain()` fallback path and on tier transitions (including environments without `KHR_parallel_shader_compile`).
- Add regression tests covering async/sliced initialization, tier transitions, and mid-flight unmount/disposal cleanup without context errors or leaked allocations.
- Run frontend unit tests and build/typecheck gates per `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md`.
