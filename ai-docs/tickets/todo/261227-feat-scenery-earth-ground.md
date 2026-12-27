---
title: "지구 풍경: 땅 그리기 (먼 산부터 발밑까지)"
parent: 261227-epic-scenery-any-place-on-earth
blocked-by:
  - 261227-feat-scenery-earth-place-data
related:
  261227-feat-scenery-earth-climate: Phase 3 here needs its Phase 2
  261227-research-scenery-earth-elements: the measured elements this ticket ports, with their costs and what was dropped on the way
---
# Earth scenery: ground, far then near

## Background

The accepted mountains and near ground, drawn for any heights on Earth and inside the budget. This is the first child that shows something. It also measures how much memory an empty scene takes, because the budget of all later children rests on a scaled figure.

Develop has no `자동` entry today. The product code of the old engine is only on the art integration `694cefbebe`. The accepted look is scratch code on `scratch/terrain-reference`, `scratch/near-reference` and `scratch/real-earth`. Port the methods, not the files.

## Decisions

- **The measured ground is not reshaped.** No erosion and no invented crests. Those elements belonged to the invented world. Bumps and rills below the 30 m grid stay a rule of the near ground.
- **One mesh for the far ground,** with triangles where the height error is largest in screen pixels. 50,000 triangles have an error of 0.33 to 0.44 pixels at 1652 x 960 (measured, not drawn). Rejected: distance rings, because the change of ring showed.
- **The datum is the lowest ground in view.** Rejected: the fixed relief of 3,525 m, because high mountains pass it.
- **One snow rule, one palette and one sky light** for far ground, near ground and everything that stands on it.
- **No single cones on flat low ground.** They read as hay cones on meadows and fields. They stay on rocky slopes and ridges.
- **Hidden first drawing.** The first use of a drawing program stops the graphics process for 114 to 140 ms (measured). Each program draws one hidden triangle while the scene loads.

## Constraints

- Limits together: 200,000 triangles drawn per frame, 10 MiB, 0.60 ms at 1032 x 600 on the RTX 5080. Preparation 1.5 s. The trial near mesh had about 149,000 triangles (measured).
- (319) Fix the eye per place. Support pan and tilt and respond to time of day and cloud shadows. Visible detail may be baked and relit. T1 runs until 21:45 KST on 2026-12-27 and the method remains open.
- The light calculation in TypeScript, a planned child without a ticket yet, must land before the pictures of Phase 1 can be accepted. The mesh, the memory measurement and the hidden drawing do not need it.
- **T1 is open.** The light tree trial can change how the budget is shared. Phase 2 starts only after its result, and its limits are checked against it first. The near plants themselves belong to the trees child.
- No step on the page thread longer than 7.9 ms.
- Heights include tree tops and roofs. Under thick woods and in towns the ground is smoothed; hills inside a town must stay.
- A missing height is never 0. Land below the sea keeps its height.
- Hand-made scenes and the shared sky shader modules do not change.

## Phases

### Phase 1: Entry, far ground, sky and the empty scene

- Register `자동` for development builds and tests only. Users do not see it before the switch-on child.
- (320) Draw a usable sketch from the checked first stage before waiting for full data or light. Show coarse terrain, water and connected roads first, keeping the last picture until ready. A move or turn past baked detail replaces the look. Blend in later results only for the current look.
- Far ground mesh, sky, haze and mountain light from a place file.
- Reuse the ground buffers when the place changes. The old engine kept waste from its workers, up to about 30 MiB (estimate).
- Measure the empty scene, its opening peak and memory after 42 changes. Exercise a full-size stand-in through a change, cancellation and failure (epic technical decision 10008). Include the sketch, retained frame, recovery input, staging and workers under 200 MiB. Keep the previous picture visible and restore it offline if the change fails. Update the epic budget with the measurements.
- Bring over from the art integration what still applies of `scenery-authoring.md` and of the browser and memory checks.

Verification: the 12 places, the three capitals and Donggang, Yeongwol and Gwangalli drawn with ground alone, all shown. Delay completion and check that the sketch remains usable, with no black frame or late replacement after another move. Measure cold and warm time to sketch without a time gate. No crack, no missing tile, no wrong height at a tile edge. Measure frame time on Windows (RTX 5080) and the Mac at the deciding 1652 x 960 as well as the epic's other sizes. Record limits per machine before children 6 to 10 fix their budgets (epic technical decision 10010). Measure memory on the Mac. The hand-made scenes stay pixel-identical.

### Phase 2: Near ground

Waits for T1. From the eye to about 900 m: hummocks, rills, damp hollows, stones with shadows, rock close to the eye, grain, and the seam to the far ground between 780 and 1,000 m.

- Work only for the ground the picture shows, plus 48 m.
- Place the 300 stones and make the grain in the worker, not on the page.
- Keep the current sketch visible while near detail arrives. Choose the near-ground representation after T1. No per-frame mesh is required.

Verification: pan and tilt from the fixed eye, time changes and moving cloud shadows, without translating the eye. Check triangles drawn per frame, memory and time against the limits. Worker at most 0.8 s, the page inside 7.9 ms per step; the accepted pictures at Sils and Celerina beside the new ones; the seam not visible at 1652 x 960.

### Phase 3: Ground kinds by map and climate

Waits for Phase 2 of `261227-feat-scenery-earth-climate`.

- Grass, sand, gravel plain, rock and scree, tundra, ice and wetland. Mapped kinds first, then the climate module.
- Snow line, season and colours come from the climate module. This ticket holds no temperature and no month.
- Kinds blend with ragged edges, never along a tile or a grid cell.

Verification: the 12 places again, beside round 1, all shown to the Owner. No brown grass on the ice sheet (w10), no green or straw plain in the desert (w08), rock and scree on the dry mountains (w07, w09). Korea stays as accepted.

Outside this ticket are detailed water and roads beyond the sketch and flat water surface, trees, near plants, fields and houses.
