---
title: "지구 풍경: 땅 그리기 (먼 산부터 발밑까지)"
parent: 261227-epic-scenery-any-place-on-earth
blocked-by:
  - 261227-feat-scenery-earth-place-data
related:
  261227-feat-scenery-earth-climate: Phase 3 here needs its Phase 2
  261228-feat-scenery-earth-land-light: the pictures of Phase 1 need it
  261227-feat-scenery-earth-light: Phase 2 here needs its Phase 2, the kept picture
  261227-feat-scenery-earth-trees: its Phase 2 holds the memory check that sets the ground's memory limit
  261227-research-scenery-earth-elements: the measured elements this ticket ports, with their costs and what was dropped on the way
dropped: 2026-12-28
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

- (319) The eye is fixed per place. Pan and tilt, time of day and cloud shadows must work.
- **The ground is drawn once, kept as a picture and only lit again in every frame.** This is the method of the accepted trial, (325)=ok (`5d6195a447` on `scratch/real-earth`). The light child defines the kept picture.
- **Limit per frame: 1.5 ms for the whole picture** at 1652 x 960 on the RTX 5080, the limit of the trial. It reached 0.70 and 1.17 ms with everything moving (measured, `ec5b0b5508`). The old limits of 200,000 triangles and 0.60 ms per frame at 1032 x 600 were set for a ground that is drawn in every frame. They fall away.
- **Open, no new number yet:**
  - Triangles and graphics time while the picture is made. Phase 2 of this ticket measures them.
  - Memory of the ground shapes, and whether they can be released afterwards. Phase 2 of the trees child decides that with its memory check. Until then 10 MiB stays the working value of the epic.
  - Everything on the Mac. Phase 1 of this ticket measures it.
- Preparation 1.5 s stays the working share in the epic's waiting time.
- `261228-feat-scenery-earth-land-light` must land before the pictures of Phase 1 can be accepted. The mesh, the memory measurement and the hidden drawing do not need it.
- The near ground is still being changed in the trial (2026-12-27). Phase 2 takes its values from the final state there. The near plants themselves belong to the trees child.
- No step on the page thread longer than 7.9 ms.
- **At most 16 textures in one fragment shader, on every path.** Metal allows no more, so a shader that passes on the desktop can fail on the Mac. Aim for 14. The limit holds for every shader of the scene, not only for the ground. The drawing tool counts the textures of each linked shader, array sizes included, and stops above 16, also on a computer that allows 32. Town with shore had 17 and now has 16 (`a0992e192b` on `scratch/real-earth`). 14 is not reached yet.
- **One near ground for every real place.** A town, a shore or a mountain differs only in the data it hands to that ground. Missing data becomes a neutral value: no shore data means dry land with water 1 km away, no trees means empty wood layers. No real place may reach the older near ground with invented hummocks (`attachNear`). The trial stops with an error instead (`c3895b1610`, `8fd106cd24` on `scratch/real-earth`).
- **On a surface of the town the town's own ground is drawn, at the town's own height.** Such a surface is paving, road, sand, lawn, yard, square, wall or house. Bridges and tunnels do not count. Near ground, far ground and town read one height and one share of town surface per cell. Lumps, stones and tufts appear only outside these surfaces (`75cc5cb285`, `47aa2093a1` on `scratch/real-town`). The trial has this in code for lumps, stones and rock blocks. Two Korean street views drawn on 2026-12-28 at 00:31 KST (Yeongwol, Gwangalli standing) show the join without a hole or a lump. In places with shaped mountains it has only been compiled, for one place.
- Heights include tree tops and roofs. Under thick woods and in towns the ground is smoothed; hills inside a town must stay.
- A missing height is never 0. Land below the sea keeps its height.
- Hand-made scenes and the shared sky shader modules do not change.

## Phases

### Phase 1: Entry, far ground, sky and the empty scene

- Register `자동` for development builds and tests only. Users do not see it before the switch-on child.
- (320) Draw a usable sketch from the checked first stage before waiting for full data or light. Show coarse terrain, water and connected roads first, keeping the last picture until ready. A move or turn past baked detail replaces the look. Blend in later results only for the current look.
- Far ground mesh, sky, haze and mountain light from a place file. Until Phase 2 of the light child lands, it is drawn in every frame, and so is the sketch. The far mesh alone took 0.84 to 1.01 ms with 100,000 triangles at 1652 x 960 (measured, research ticket).
- Reuse the ground buffers when the place changes. The old engine kept waste from its workers, up to about 30 MiB (estimate).
- Measure the empty scene, its opening peak and memory after 42 changes. Exercise a full-size stand-in through a change, cancellation and failure (epic technical decision 10008). The stand-in includes the kept picture, which took about 180 MiB at 1652 x 960 in the trial (measured parts added up, trees child). Include the sketch, retained frame, recovery input, staging and workers under 200 MiB. Keep the previous picture visible and restore it offline if the change fails. Update the epic budget with the measurements.
- Bring over from the art integration what still applies of `scenery-authoring.md` and of the browser and memory checks.

Verification: the 12 places, the three capitals and Donggang, Yeongwol and Gwangalli drawn with ground alone, all shown. Delay completion and check that the sketch remains usable, with no black frame or late replacement after another move. Measure cold and warm time to sketch without a time gate. No crack, no missing tile, no wrong height at a tile edge. Measure frame time on Windows (RTX 5080) and the Mac at the deciding 1652 x 960 as well as the epic's other sizes. Record limits per machine before children 6 to 10 fix their budgets (epic technical decision 10010). Measure memory on the Mac. The hand-made scenes stay pixel-identical.

### Phase 2: Near ground

Waits for Phase 2 of `261227-feat-scenery-earth-light`. From the eye to about 900 m: hummocks, rills, damp hollows, stones with shadows, rock close to the eye, grain, and the seam to the far ground between 780 and 1,000 m.

- Work only for the ground the picture shows, plus 48 m.
- Place the 300 stones and make the grain in the worker, not on the page.
- Keep the current sketch visible while near detail arrives. It is drawn into the kept picture, so no mesh is needed per frame. Whether its shape must stay for a new sun depends on (330) in the light child.

Verification: pan and tilt from the fixed eye, time changes and moving cloud shadows, without translating the eye. The whole frame stays within 1.5 ms at 1652 x 960 on the RTX 5080. Measure triangles, graphics time and memory while the picture is made, on both computers, and record them in the epic as the new limits. Worker at most 0.8 s (set for the earlier near mesh, checked again with the final values of the trial), the page inside 7.9 ms per step; the accepted pictures at Sils and Celerina beside the new ones; the seam not visible at 1652 x 960.

### Phase 3: Ground kinds by map and climate

Waits for Phase 2 of `261227-feat-scenery-earth-climate`.

- Grass, sand, gravel plain, rock and scree, tundra, ice and wetland. Mapped kinds first, then the climate module.
- Snow line, season and colours come from the climate module. This ticket holds no temperature and no month.
- Kinds blend with ragged edges, never along a tile or a grid cell.

Verification: the 12 places again, beside round 1, all shown to the Owner. No brown grass on the ice sheet (w10), no green or straw plain in the desert (w08), rock and scree on the dry mountains (w07, w09). Korea stays as accepted.

Outside this ticket are detailed water and roads beyond the sketch and flat water surface, trees, near plants, fields and houses.


## Resolution (2026-12-28)

Dropped on 2026-12-28 with its epic `261227-epic-scenery-any-place-on-earth`: the Owner stopped the real-earth landscape work in Werkschaft and handed it over to another project, (395)=a. The epic's Resolution holds the decisions (394) to (397) and the state at the stop.

No phase was landed on develop. The trial code for the ground is part of the hand-over (local branch `scratch/real-earth`, 5b6d02dc52).
