---
title: "지구 풍경: 나무와 숲, 가까운 풀, 바람에 움직이는 그림"
parent: 261227-epic-scenery-any-place-on-earth
related:
  261227-feat-scenery-earth-light: its Phase 2 defines the kept picture and its light. Phase 2 here waits for it
  261227-feat-scenery-earth-climate: its Phase 2 gives kinds, shares, heights and season. Phase 1 here waits for it
  261227-feat-scenery-earth-ground: the ground the plants stand on
  261227-research-scenery-earth-elements: measured elements, test places
dropped: 2026-12-28
---
# Earth scenery: trees, far woods, near plants, and how still and moving parts fit

## Background

Trees were the most expensive part of the accepted pictures: 148 ms per draw for the wooded slope (measured). Because the eye stands still per place (319), they are now drawn once and kept as a picture. Only what is near or moves is drawn in every frame. The Owner accepted this with moving plants, water, a ball and a lorry on 2026-12-27, (325)=ok.

Time per frame is therefore solved on the desktop. **Memory is not.** This ticket carries that question for the whole epic.

Owner, 2026-12-27: "Baking must preserve motion in wind-blown vegetation and water, and allow moving cars, trains, smoke and birds to pass correctly in front of and behind baked scenery under the same lighting."

## Decisions

- **Far is kept, near is live.** Plants under 30 m from the eye are drawn in every frame. Everything else comes from the kept picture. Rejected: light trees everywhere in every frame. The kept picture holds the full look for 0.11 ms.
- **Three layers:** land with houses and water, far plants, live plants. Whatever stands behind a live plant is complete, so nothing tears open when it moves.
- **A far wood stays baked and is slightly softer** (322)=a.
- **One wind for everything.** Gusts of 10 to 40 m run over the place at 7 m/s. A plant moves by one shift, zero at the foot and largest at the tip. Far woods show a tone wave (50 m and more). Rejected: each leaf by itself, because it flickers.
- **Water moves by bending its kept picture,** by at most 1 % of its height, and by changing its share of mirror. Rejected: searching the mirror for each pixel, because it gave specks and white slabs far off. The water child ports it. This ticket gives it the layer.
- **Passing things are tested by distance.** A thing is compared with the kept distance of land, far plants and live plants at each pixel. It uses the same light, cloud and haze.
- **Plant kinds are numbers, not code.** Broadleaf that drops its leaves, evergreen broadleaf, conifer, palm, shrub. At most three per place. Height, crown, branches, gaps, leaf and bark colour, foot radius and sway are values in one table.
- **Trees compete for room.** Plant about three times too many. The smaller of two that crowd each other goes, and a crown stays narrow on the side of a taller neighbour. That one step gives groups, gaps, uneven heights, leaning and dead trees. A planted block stays even. That is the one case where rows are right.
- **Something grows between the trees.** Shrubs and young growth to about 280 m, beyond that a rougher and darker ground tone with gaps.
- **Plant shadows on the ground may stand still in the first release, (334)=a** (Owner, 2026-12-27 22:44 KST). Rejected for now: moving shadows for the live plants under 30 m.
- **Cars, trains, smoke and birds only have to be possible in the first release, (337)=a** (Owner, 2026-12-27 22:44 KST): the interface and tested test things. Rejected for now: traffic as content. It comes later, as a child of its own.
- **Sketch first** (320). Plants never delay the sketch. They fade in, and no picture is black in between.

## Constraints

- Whole frame at most 1.5 ms at 1652 x 960 on the RTX 5080 with everything moving. Limits for the Mac are set after the first measurement there, (10010).
- 200 MiB for everything, 150 MiB is the aim, (84) and (89), also while one place replaces another.
- Between two frames 1/60 s apart in a gust, at most 0.5 % of pixels jump by more than 16 of 255.
- At rest the picture is not worse than the accepted one: 0.22 % and 0.53 % of pixels differ from the full scene by more than 16 of 255.
- Colours within 3 % of the accepted pictures.
- No tree in water, on a road, on paving or on a field.
- With reduced motion switched on in the system, wind stands still. A hidden window does no work. Both are already rules of the hand-made scenes.
- Season, kinds and snow come from the climate module. This ticket reads no temperature and no month.
- The viewer may stand 15 to 40 m from walls, (323)=a. So the kept distance must be fine enough there (one byte is 0.6 to 1.6 m per step).
- The trial patches shaders while running. Port the method, not the code.

## Memory: the open number

At 1652 x 960 the trial keeps a picture of 2650 x 1567 texels (1.25 per screen pixel, plus 7 degrees sideways and 6 degrees up and down for turning).

| Part | Trial, MiB | Without loss that is expected to show, MiB |
|---|---|---|
| Colour, sun number, hue, distance (13 bytes) | 51.5 | 51.5 |
| Contact light | 7.9 | 7.9 |
| Movement picture | 15.8 | 4, at half size |
| Live layer (21 bytes, 4 of them a second copy) | 83 | 40, without the copy and without the border for turning, because it is drawn anew every frame |
| Frame picture | 6 | 6 |
| Water mask | 15.8 | 4, at half size |
| For a new sun (light child, (330)) | none | 15.8 |
| **Pictures together** | **180** | **129** |
| Shapes of the live plants | 26.6 and 127.4 | open |
| Kept heavy plant shapes | 449 MB | 0, if (330) works |
| Mesh of the near ground surface | 120 to 149 | 0 after the picture is made, if (330) works |

- Left column measured or added up from measured parts. **Right column calculated, nothing of it built.**
- **There is no limit for this ticket yet.** The heavy shapes still take 449 MB, and the trial on `scratch/real-earth` works on lowering them since 2026-12-27. The limit is fixed from that result, before promotion.
- Even the right column leaves only about 70 MiB for live shapes, terrain data, the sky, workers and the change of place.
- **The largest pane does not fit.** At 2623 x 1524 the same pictures need about 2.5 times as much, 325 MiB in the right column (calculated). The kept picture needs a fixed upper size, so large panes get a softer picture.
- The peak while the picture is made was not recorded. It is drawn at twice the width and height first, so it has to be made in strips.

## Known faults of the accepted trial

These are open. The trial did not solve them.

1. Shadows of plants on the ground stand still while the plants move. Accepted for the first release, (334)=a.
2. Tufts beyond about 30 m move as one piece, root and tip together.
3. Rapids have one flow direction per view, not one per bend.
4. Ball and lorry throw no shadow and do not appear in the water.
5. A far plant that has moved away still hides a thing at the place where it stood at rest.
6. Live twigs at rest are a little thinner and duller than in the kept picture (1.47 % and 0.47 % of pixels).
7. Grass edges differ slightly at rest. Cause not found.
8. Leaves near the eye are far too big, up to the size of a head. Crowns are made for distance.
9. A tree can stand right on the camera, (342).
10. Tufts are Korean winter grass everywhere, because they do not ask the season.
11. A rain forest has one layer of equal trunks, no undergrowth, and grass on its floor.
12. Trees and reeds stand on paved river walks in cities.
13. Bark stops at thinner limbs. The leaf heap at a trunk reads as a brown patch.
14. Wind, sway and plants were judged in two views of Korea in winter. Leaves in wind were never seen.
15. Smoke, birds and trains were never tried.

Faults 8 to 12 must be gone before the pictures of this ticket are accepted. Repairs run in the trial since 2026-12-27, without a result so far. For fault 8, leaf plates near the eye are cut into leaves of 5 to 12 cm when the pixel is drawn, without more triangles or memory. Faults 2 to 7 are improved where it is cheap, and otherwise listed again with a picture.

## Phases

### Phase 1: Kinds, shapes and placing

Waits for Phase 2 of the climate child. Needs no kept picture yet.

- One builder for all five kinds. Shapes are made in a worker when the place opens. Two sorts: for the kept picture, and lighter ones for live plants and shadows.
- Crowns for the near range with leaves of real size (fault 8).
- Placing with competition, undergrowth, dead and leaning trees. Mapped woods first, then groves and single trees by climate, then river trees outside paved ground.
- Tufts and forest floor by climate group (faults 10 and 11).
- Free space in front of the eye, (342).

Verification: one sheet with all kinds, near and in a far wood, each recognized without a caption. Placing drawn from above and from the eye for the 12 places. Placing under 1 s. Time and memory per shape. Nothing on water, roads, paving or fields (counted, not looked at).

### Phase 2: Into the kept picture, and the memory check

Waits for Phase 2 of the light child.

- Layers for land and far plants. Far woods up to 18 km, with ragged crowns against the sky and dark gaps.
- Made in slices, on the page and on the graphics card, so that the sketch stays usable.
- Turning: the border hides small turns. Past it, the sketch fills in until the new part is ready (320). A new pane size keeps the old picture scaled until the new one stands, (343).
- Release everything that is not needed after making the picture.
- **Memory check:** highest value while a place opens, while one place replaces another and while the sun is renewed, at 1652 x 960 and at the largest pane, on the Mac.

Verification: the 12 places, three capitals and the three Korean places, all shown. No hole and no soft rim after a turn, no black frame. The memory check holds.

**Stop:** if it does not hold with all cuts of the table, report with pictures of each way out in (336). Children 7 to 10 fix no budget before this is settled.

### Phase 3: Movement

- Live plants under 30 m, swaying picture beyond, tone wave on far woods, meadow grass, reeds.
- Leaves in summer and palms, not only bare twigs and straw.
- The change from live to kept at 30 m differs from plant to plant, so that no ring shows.
- Wind strength and direction from the shared sky, (338).

Verification: flicker and rest limits in both trial views, in a summer wood, a palm coast and a savanna. Films of 20 s for the 12 places, all shown to the Owner. Graphics time on both computers, also in the thickest wood. Reduced motion stands still. With a fixed time of day the wind and water still move.

### Phase 4: Things that pass

- The scope is (337)=a: interface and test things, no traffic.
- One interface: a thing gives its shape, position, light answer and distance. It does not know what is baked.
- Test things: car, train, a flock of birds, smoke. Smoke needs a soft edge where it meets the picture, birds must pass before the sky and behind ridges.
- Shadow of a thing on the ground, (341).

Verification: each test thing passes in front of and behind a house, a far wood and a live tree, in sun, in cloud shadow and at dusk, as film. No flash at an outline, no step in light between thing and surroundings. Cost per thing stated.

## Verification for the whole ticket

- The 12 random places, the three capitals, Donggang, Yeongwol and Gwangalli, and the eight extreme places `e01` to `e08`. All are shown, none is tuned by itself.
- At rest the two trial views are compared with the rest pictures of `ec5b0b5508`, the reference the lead has set.
- Everything is measured on the Mac as well. **No number of the trial comes from there.**

## Prior Art

Branch `scratch/real-earth`, RTX 5080, 1652 x 960, views `t2` / `13c2`, measured.

| What | `t2` | `13c2` |
|---|---|---|
| Frame, picture at rest | 0.207 ms | 0.204 ms |
| with live plants under 30 m | 0.745 ms | 0.478 ms |
| with live water | 0.808 ms | 0.585 ms |
| with ball and lorry | 0.889 ms | 0.629 ms |
| with meadow grass, everything on | 1.17 ms | 0.70 ms |
| Live plants | 116, 1,156,956 triangles | 37, 388,326 triangles |
| Live grass bunches | 220 | 484 |
| Flicker in a gust | 0.294 % | 0.177 % |
| Different at rest | 0.218 % | 0.532 % |

- Kept picture `5d6195a447`, movement `32f426e6fa`, grass `ec5b0b5508`, near ground `168c3a2888`, bark and root flare `0ca4d7f9cc`.
- Light trees with four levels and pictures from 24 sides: `9484cf6cb0`, `1f4b3e4879`. No longer needed for the far view, but a candidate for live plants and for shadows.
- `t2` draws about four times the 300,000 triangles that the epic allows near trees. The frame time allows it on the desktop. Memory does not.

## Open Decision Queue

Last ID: (352)

(334) and (337) are answered and stand under Decisions. (344) to (352) stand in the light child. The lead agreed on 2026-12-27 to the direction of (338) to (343).

- (335) [open] [policy] How often is the moving picture drawn while nobody touches it? It weighs smoothness against power use and fan noise on a laptop. **Waits for the measured figure of the Mac.**
  - a) Always at full rate. Recommended if a frame stays under 2 ms there (guess).
  - b) At half rate after some time without input. Recommended otherwise.
- (336) [open] [policy] If 200 MiB cannot hold after all cuts that do not show, what gives way first? Each choice is seen, and they cannot be compared by number. **Waits for the memory result of the trial, and is asked with pictures.**
  - a) **(Recommended, then b)** Sharpness on large panes.
  - b) Live plants only to 15 m instead of 30 m.
  - c) Less border for turning, so that the sketch shows sooner at the edge. Not recommended, because it shows at every turn.
- (338) [open] [announced] Wind strength and direction come from the shared sky (`windSpeed`, `windAngleDeg`), so that plants, water and clouds agree. No weather is fetched for it (313). Mostly light wind. The sky state is the place's own, not the weather of the user's city, (349)=a in the light child.
- (339) [open] [technical] Heavy plant shapes for the kept picture, drawn in strips and released afterwards, over light ones - picture difference against time and memory while opening. Light ones if the opening time does not hold.
- (340) [open] [technical] Live plants chosen by size on the screen, at most 30 m away and up to a fixed number of triangles, over 30 m for every plant.
- (341) [open] [technical] One small shadow map for passing things only over drawing them into the shadows of the scene. Their mirror image together with the water child.
- (342) [open] [technical] A free space in front of the eye by a general rule over moving the camera away from single trees. No trunk within 3 to 4 m and no crown across the middle of the picture within 8 to 12 m (guess). The trial uses 3 m and 8 m. Take the values that survive the pictures. Shared with the camera child.
- (343) [open] [announced] While the pane changes its size, the old picture is shown scaled until the new one stands. Follows from (320).

## Not in this ticket

- Light calculation, sun, moon, cloud shadow and the setting for the time of day: light child. This ticket only reads the resulting sun.
- Traffic, smoke and birds as content, (337)=a: a later child.
- Shape of ripples, shore and river bed, and more than one flow direction (fault 3): water child.
- Hedges, orchards and crops on plots: fields child. They use the kinds and the wind from here.
- Garden and street trees: the town child places them with the kinds from here.
- Stones, rock and grain of the near ground: ground child.


## Resolution (2026-12-28)

Dropped on 2026-12-28 with its epic `261227-epic-scenery-any-place-on-earth`: the Owner stopped the real-earth landscape work in Werkschaft and handed it over to another project, (395)=a. The epic's Resolution holds the decisions (394) to (397) and the state at the stop.

No phase was landed on develop. The trial code for trees and near plants is part of the hand-over (local branch `scratch/real-earth`, 5b6d02dc52).
