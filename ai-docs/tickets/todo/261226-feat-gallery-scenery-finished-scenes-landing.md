---
title: 완성된 갤러리 풍경 장면을 develop에 합치기
---

# Land the finished gallery scenery scenes on develop

## Background

The Owner asked (2026-12-26 19:22 KST) to review and merge the finished gallery
scenes, as they stood just before the world-engine work, into `develop`, with the
manual weather pickers usable while live weather is OFF. The cut is `5b788f3c8d`.
Later art commits contain world-engine code and are not part of this landing.
A trial merge of the cut onto `develop` `e2266964df` applied without conflicts and
is on `impl/develop/epic-crane-knelt` as `b66784ef7a`; the work continues there.

## Open Decision Queue

Last ID: (130)

- (128) [open] [policy] Default ground after the old lake is deleted: a) pasture (recommended: lightest, about 60k triangles, no recorded extra graphics memory), b) alps (closest in mood to the old lake, about 236k triangles, up to 64 MiB of shadow memory), c) gyeonghoeru (keeps water in the default, about 145k triangles, one recorded over-budget spring run under load).
- (129) [open] [technical] An unknown ground id resolves to the default ground at the renderer and at the manager's shader-pack lookup, over rewriting the stored preference - covers both a stored `meadow` and a frame from an older daemon, and leaves user storage alone.
- (130) [open] [technical] Merge current `develop` into the landing branch before the final review, over rebasing the scene history - keeps the cut commit traceable and matches the trial merge.

## Decisions

- Source is exactly `5b788f3c8d`. Rejected: `89b9feccc`, the last live mount, because it registers the world-engine `auto` ground.
- The old lake (gallery ground id `meadow`) is deleted in this landing, per Owner answer (26)=a: kept during live work, deleted at landing once the new scene is approved. Rejected: keeping it as a permanent picker entry.
- Weather, city and season pickers land as they are, per Owner answer (127)=a. They stay usable while live weather is OFF.
- New picker strings move from the script-local dictionary to every `wsi18n` language table, per Owner answer (12)=ok.

## Constraints

- Out of scope: a time-of-day picker ((127)=a, later work); world-engine code and its two tickets (`261225-epic-scenery-world-engine`, `261225-feat-scenery-world-engine-skeleton`), which stay on the art branch; the scenery remount blink and portal menu arrow keys, which Owner answer (33)=b places right after landing.
- The companion stage has its own `meadow` preset (`companion-stage/shader-meadow.ts`, its settings and `companion_stage_scene.meadow` strings). It is a different scene and must keep working; never remove the string `meadow` wholesale.
- Keep modules the remaining grounds share with the old lake, including `gallery-atmosphere.ts` and `math-utils.ts`.
- `gallery-scenery.mjs` and `companion-stage-window.mjs` are tracked generated bundles. Rebuild them from the integrated tree and commit both; never hand-merge them.
- Compatibility tier at most T1 (cosmetic scenery).

## Phases

### Phase 1: Land the scenes with the old lake removed

Intended behavior:

- The gallery picker offers pasture, gyeonghoeru, alps, thaw, granada, namsan, alhambra and gwangalli, plus the weather, city and season pickers.
- The old lake is gone from the registry, picker, scenery manager and bundle. A stored or received ground id that no longer exists shows the default ground instead of turning scenery off.
- The sky-edge streak fix from branch `impl/santa-shawl-said/sky-edge-streak` is merged in as the same commit the art branch takes.

Verification:

- `node frontend/build.mjs --check` is clean with both tracked bundles committed.
- Scenery and companion-stage node tests, the full dashboard package and `wsi18n` Go tests, and the headless portal and gallery browser tests run without skips. Any failure left over is shown to fail the same way on plain `develop`.
- `TestEveryUsedKeyIsInTheEnglishTable` passes; the trial merge failed it on the new scenery picker keys.
- A headless browser check with live weather OFF changes weather, city and season and sees each one applied.
- A check with a stored `meadow` id shows the default ground.
- Report both bundle sizes before and after.
