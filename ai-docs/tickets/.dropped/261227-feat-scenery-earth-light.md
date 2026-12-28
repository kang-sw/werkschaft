---
title: "지구 풍경: 빛 계산 (시간에 따른 해, 구름 그림자)"
parent: 261227-epic-scenery-any-place-on-earth
blocked-by:
  - 261228-feat-scenery-earth-land-light
related:
  261228-feat-scenery-earth-land-light: was Phase 1 here, calculates the light of the land
  261227-feat-scenery-earth-ground: Phase 2 here needs its mesh
  261227-feat-scenery-earth-trees: draws into the kept picture that Phase 2 here defines
  261227-research-scenery-earth-elements: the measured light elements and what must not get lost
dropped: 2026-12-28
---
# Earth scenery: one light for everything, time of day and cloud shadows

## Background

The eye stands still per place (319), so the heavy scene is drawn once and kept as a picture. A frame only lights that picture again. The Owner accepted this with movement on 2026-12-27, (325)=ok.

That makes light the one part that has to stay alive for everything: ground, water, woods, houses, live plants and passing things. This ticket defines how light is kept in the picture, and renews it when the sun moves and clouds pass.

**The light of the land itself is calculated in `261228-feat-scenery-earth-land-light` (trial T2), on three TypeScript workers since (376)=b. It is accepted and on develop at `75bc8080ea`, but nothing calls it yet.** Times below for the land light come from the old WASM version unless they say TypeScript.

## Decisions

- **Two kinds of light, kept apart.** Colour on screen = key light x A + open-sky light x B. Key is the sun or the moon. The kept picture holds B, the ratio A/B (called the sun number), hue and distance. Rejected: keeping finished colours, because then every change of sun or cloud means drawing the heavy scene again (148 ms instead of 0.11 ms, measured).
- **A new sun changes only the sun number.** Open sky does not depend on where the sun stands. Bounce light does, a little: its colour follows the sunlit ground.
- **Between two sun positions, blend light, not stored bytes.** Shown in the trial. Blending the bytes gives wrong tones in half shade.
- **One light formula for all.** Baked picture, live plants, water and passing things use the same key, sky, cloud and haze functions. No child has its own.
- **Cloud shadow is read per pixel in the lighting pass,** from the point in space that the kept distance gives, with the shared sky's `sampleCloudShadow`. Rejected: keeping it in the picture, because clouds drift all the time.
- **Contact light belongs here.** It works from the kept distance and knows no material. It has to be made again for each new sun number.
- **No stored light and nothing prepared before release.** Every place is made after the user picks it.
- **The user chooses the clock of the scene, (327)=a** (Owner, 2026-12-27 22:44 KST). A setting with three choices, owned by this ticket. No other child reads it. They only get the resulting sun. Rejected as the default: the real hour at the place, because a morning in Seoul would show Paris at night.

| Choice | Time of day in the picture |
|---|---|
| User's clock plus an offset (default, offset 0) | evening here is evening there |
| Local time of the place | the real sun at that place at this moment |
| Fixed time | always the same hour, while the date goes on |

- **The date is always the real one,** with every choice. Season and snow keep following (306).
- **The weather of the user's own city does not reach a generated place, (349)=a** (Owner, 2026-12-27 22:50 KST). The place uses its own state of the day, and snow comes from the climate module. The hand-made scenes keep their present behaviour. Rejected: home-city weather in far places, because rain and snow could contradict the climate of the place.

## Constraints

- Colours of the accepted pictures hold within 3 %.
- The limits of the land light (5 s, and 120 MiB of working memory only while it calculates, (376)=b) stand in `261228-feat-scenery-earth-land-light`. The epic's 200 MiB hold for everything together.
- The kept picture's memory is an open number of the whole epic, not of this ticket alone. See the trees child. Extra bytes proposed here count there.
- Whole frame at most 1.5 ms at 1652 x 960 on the RTX 5080 (limit of the trial), with cloud and movement on.
- No step on the page thread longer than 7.9 ms. Work on the graphics card is cut into slices, so that a renewal is never seen as a stutter.
- The shared sky shader modules are read, not edited. Hand-made scenes stay pixel-identical.
- No `SharedArrayBuffer`.
- The time setting causes no network request (313) and no new drawing of the kept colours.
- Compatibility of the setting: T0 expected, because old versions keep stored keys they do not know (row 70 of `release-compatibility.md`). The epic's ceiling is T1. Check it against the last release before landing. The adapter manifest gets new keys, but no new JSON field, because an unknown field would be T3 (`config-settings-ui.md`).
- The trial patches shader sources while running. That is no production path. Port the method, not the code.

## Prior Art

Measured on the RTX 5080 at 1652 x 960 in two views, a wooded slope (`t2`) and a river bend (`13c2`), branch `scratch/real-earth`. **Nothing here was measured on the Mac.**

| What | Value | Where |
|---|---|---|
| Heavy scene, one draw | 148 ms | 5d6195a447 |
| Lighting the kept picture | 0.11 ms | 5d6195a447 |
| Making the kept colours | 2.2 to 2.9 s | 5d6195a447, 0ca4d7f9cc |
| Kept colour, sun number, hue, distance | 13 bytes per texel, 51.5 MiB at 2650 x 1567 | 5d6195a447 |
| Contact light per sun number | 0.10 to 0.15 s, 2 bytes per texel, 7.9 MiB, 192 rays of 20 steps, 12 m reach | 168c3a2888 |
| Drifting cloud | no cost that shows above the noise | 32f426e6fa |
| Land light in WASM, one thread, invented places | 1.55 to 2.04 s, sun shadow alone 0.10 to 0.40 s | `light_step()`, `sim/main.rs` on the old branch |

- The land light in TypeScript on three workers, measured on 2026-12-28 with 9 cold starts per computer at Donggang, Sils and Yeongwol: 2.8 to 3.8 s on the Apple M3 Max, 2.9 to 3.8 s on the Ryzen 7 9800X3D. The sun shadow alone takes 0.52 to 1.59 s of it. Working memory 112 MiB, about 180 MiB with the original grids and the result. No slower computer was measured.
- Later sun, cloud shadow and a turned eye were shown as still pictures. A sun that moves for an hour, dusk, night and moonlight were never drawn.
- A new sun number needs the heavy plant shapes again for their shadows. That is the only reason they stay in memory (449 MB).

Already on develop (read at `563210cd8b`):

- The shared sky takes a sun position from outside (`sunElevationDeg`, `sunAzimuthDeg` in `frontend/src/scenery/types.ts`). So all three choices work without an edit there.
- Without that, it takes the hour from the clock of the device, or sunrise, sunset and UTC offset of the user's own city when the weather feature is on (`runtime-blend.ts`). Both would be wrong for `자동`.
- `dashboard.companion_stage_scene_tod` is the time of day of two companion scenes. It stays as it is and is not reused.

## Phases

### Phase 1: The land light in TypeScript (T2) [moved]

Moved on 2026-12-28 to `261228-feat-scenery-earth-land-light`, so that it can start on its own. The number stays.

### Phase 2: One light for everything

Needs Phase 1 of the ground child.

- Fix the form of the kept picture: bytes per texel, layers and what each value means. The trees child adds its layers to it.
- The key and sky split, written into the materials themselves instead of the patched shaders.
- Light results of the land in a form the ground child can draw: sun shadow apart from open sky and bounce.
- Contact light.
- One set of functions for key, sky, cloud and haze, for baked and live parts.

Carried over from the land light child (facts and minor review findings):

- `landLightWorkers` has to be called from a worker, never from the page thread.
- Larger grids and places with missing heights were not measured. Measure again when Phase 2 feeds real place data.
- The wall strip at Yeongwol that differs between the two calculations is a fault of the wall shader, not of the land light.
- `check-output.test.mjs`, the exact check of the saved outputs, is not part of `npm run verify`. The small fixture in the normal tests allows one step of difference.
- The shared Blob helper of the workers differs from the existing one in its errors and its URL handling. A timing diagnostic and a repeated cache default remain in the gather step.

Verification: the kept picture, lit again with the same sun, differs from the full scene no more than in the accepted trial (0.22 % and 0.53 % of pixels by more than 16 of 255). Ground tones within 3 % at Donggang, Yeongwol and Gwangalli. Graphics time on both computers.

### Phase 3: Time of day

- Decide by trial how a new sun number is made without the 449 MB of plant shapes, (330). This is the hardest part of the ticket and it has not been tried.
- Prepare the next sun number in the background while the picture moves slowly from the present one to it, (331).
- After a pause (window hidden, computer asleep) go straight to the present time with a short fade. Never play back the missed hours.
- Dawn, dusk, night and moon, (333). Low sun is the hardest case, because shadows are longest and move fastest.
- Sun position from latitude, longitude, date and the chosen clock, (345) to (347). Polar night as in (328).
- The setting: three keys in the settings catalog with all locale tables, shown with the scenery settings, (344) and (351). It follows `ai-docs/manuals/config-settings-ui.md`, including the explicit list of keys that may move between machines (`transfer_portability.go`).
- A change of the setting while the scene is open uses the path of a normal renewal, (352).

Verification: one day in fast motion at each of `t2`, `13c2`, Donggang and two extreme places, one near the equator (`e07`) and one far south (`e06`), shown in full. No doubled shadow edge that can be seen at normal speed, no jump, no stutter: no frame longer than 16.7 ms during a renewal on either computer. Memory during a renewal stated. Night pictures go to the Owner, because none exists yet.

Checks of the setting, with a clock and time zone set by the test:

| Choice | Check |
|---|---|
| All | The calculated sun is within 0.5 degrees of published values for the 12 places on four dates. The sun disc in the sky, the shadows and the light agree |
| Local time | At one instant, Apia and Pago Pago have nearly the same sun (they lie about 1 degree of longitude apart), although the date line runs between them and their calendars differ by a day. The time zone of the device changes nothing |
| User's clock | The sun stands highest at 12:00 at every place. The same reading in Seoul and in Apia gives the same time of day. Offsets of +12 and -12 hours, an offset past midnight and a change to summer time: the date, season and snow do not jump |
| Fixed time | Over 24 hours in fast motion the sun and all shadows stand still, clouds, wind and water move, and the sun is renewed once, at the change of date. Over a year season and snow still change |
| Polar night, (328) | Longyearbyen on 21 December: the sun stays down with all three choices, also with a fixed time of 12:00, and the picture is never black. The Antarctic coast at 78 degrees south on the same day: the sun never sets |
| Change while open | All six changes from one choice to another, and a dragged offset: no black frame, no jump, no network request, the kept colours are not made again, and only the last value counts. The same while the scene is still being made, in a hidden window and offline. The result equals a scene opened fresh with that setting |

### Phase 4: Cloud shadow and running cost

- Cloud shadow drifts over ground, woods, houses, water, live plants and passing things as one shadow, in the direction the clouds move.
- With a covered sky the key light fades and the shade gets softer, from the state of the shared sky. For `자동` that is the place's own state of the day, never the weather feature, (349)=a.
- Measure what the light costs while nothing is touched: graphics time per second, processor time per hour, on both computers.

Verification: a shadow edge that crosses from a baked tree to a live one and over a passing thing shows no step. Flicker stays below 0.5 % of pixels between two frames 1/60 s apart. With the weather feature on and rain or snow in the user's city, a generated place looks the same as with the feature off, and the hand-made scenes still show that weather. The table of running cost goes into the epic.

## Running cost, as far as known

- **Every frame:** 0.70 to 1.17 ms with everything moving (measured). At 60 frames per second that is 42 to 70 ms of graphics time per second on the RTX 5080 (calculated). On a Mac it is unknown.
- **Every renewal of the sun:** at least 0.10 to 0.15 s for contact light (measured) and 0.52 to 1.59 s for the land shadow in TypeScript on three workers (measured; WASM took 0.10 to 0.40 s on invented places), plus the plant and house shadows, whose method is open.
- **So the average load comes from the frames, not from the sun.** Even one second of work every five minutes is 0.3 %. The risk of a renewal is a stutter, not its sum.
- How far shadows move: a 10 m tree with the sun 30 degrees high throws a shadow of 17 m. In five minutes its tip moves about 0.4 m, which is about 18 pixels at 30 m distance (calculated for a picture angle of 60 degrees). At 10 degrees of height it is about three times as much.

## Open Decision Queue

Last ID: (352)

(327) and (349) are answered and stand under Decisions. The lead agreed on 2026-12-27 to the direction of (328) to (333). They stay open until the trial or the code confirms them. (329) and (332) moved with Phase 1 to `261228-feat-scenery-earth-land-light`, which also holds (353) to (359).

- (328) [open] [announced] Far north and south the sun does not rise in winter, and the scene shows that: twilight, moon and snow light, never pure black. Follows from (306), the season by the real date. It also holds with a fixed time of 12:00.
- (330) [open] [technical] A new sun number from the kept distance and light trees over keeping the heavy plant shapes - it saves 449 MB. Distance in 2 bytes per layer and surface direction in 2 bytes (+15.8 MiB together), light trees drawn only into the shadow maps, short rays on the kept distance for stones. Expected loss: fine twig shadows. Not tried.
- (331) [open] [announced] The sun is renewed every 5 minutes, every 2 while it is below 15 degrees, and blended all the way between (guess). Nobody should notice it. If somebody does, it is a fault and not a choice. When it does not run at all: (348).
- (333) [open] [technical] A sun number of its own for the moon over turning the one of the sun - the shared sky already gives one key direction and its strength. Swap while the key light is weakest.
- (344) [open] [technical] Three machine-wide keys over one combined text - each gets a plain control and a default. `dashboard.scenery_earth_time`: `user_clock` (default), `local` or `fixed`. `dashboard.scenery_earth_time_offset_minutes`: whole number from -720 to 720, default 0. `dashboard.scenery_earth_fixed_time`: `HH:MM`, default `12:00`, a text that cannot be read counts as the default. Names are proposals.
- (345) [open] [technical] Local time from the present instant (UTC) and the coordinates over a time zone table - the real sun needs no zone, no date line and no summer time.
- (346) [open] [technical] User's clock as solar time at the place: the wall clock of the device that shows the scene, plus the offset, so that the sun is highest at 12:00 everywhere. The date is the device's own and does not move with the offset, over shifting it past midnight - season and snow would jump.
- (347) [open] [technical] Fixed time fixes only the hour. The date is the device's own and goes on, over a frozen date - (306) asks for the season by the real date.
- (348) [open] [technical] The sun is renewed only when its direction changes, over a renewal at every change of weather. With a fixed time that is a new date, a new place or a new setting. Weather and clouds change the strength of the key light and the cloud shadow, which are calculated in every frame anyway.
- (350) [open] [technical] Sun height and direction handed to the shared sky by this ticket over the hour, sunrise, sunset and UTC offset of the weather feature - otherwise the sun in the sky and the shadows on the ground disagree.
- (351) [open] [technical] Shown beside the weather settings on the scenery page and in settings search, but hidden until the switch-on child shows `자동` to users, over a control in the picture itself - one place for all scenery settings.
- (352) [open] [technical] A changed setting makes one new sun number in the background and then fades to it in about 2 s (guess), over making the scene again. While the user drags the offset, only the last value counts.

## Not in this ticket

- Calculating sun shadow, open sky and bounce light of the land: `261228-feat-scenery-earth-land-light`.
- Plants, their movement, the layers of the kept picture and passing things: trees child.
- Lit windows and street lamps: town child. Phase 2 leaves room for light that does not come from the sky.
- Mirrors in water: water child.


## Resolution (2026-12-28)

Dropped on 2026-12-28 with its epic `261227-epic-scenery-any-place-on-earth`: the Owner stopped the real-earth landscape work in Werkschaft and handed it over to another project, (395)=a. The epic's Resolution holds the decisions (394) to (397) and the state at the stop.

No phase of this ticket was landed on develop. The land light child that had landed (`261228-feat-scenery-earth-land-light`) was removed again as unused code, (396)=a, in `261228-chore-scenery-remove-unused-earth-code`.
