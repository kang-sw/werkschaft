---
title: "지구 풍경: 그림 요소별 측정값, 열두 곳 시험, 남은 작업 메모"
parent: 261227-epic-scenery-any-place-on-earth
related:
  261227-feat-scenery-earth-ground: ports the ground elements
  261227-feat-scenery-earth-climate: replaces the Korean season and cover rules
  261227-feat-scenery-earth-place-data: replaces the file reading of the scratch chain
  261227-feat-scenery-earth-light: calculates and renews the light, defines the kept picture
  261227-feat-scenery-earth-trees: ports woods, near trees and movement
dropped: 2026-12-28
---
# Earth scenery: elements, the 12-place test, and notes for later children

## Background

The accepted pictures were made with scratch code and without limits, (232)=a. This ticket holds in short form what each element does, what it costs and what must survive in the light version. The long tables and the pictures are not in git: `ai-docs/assets/captures/261226/terrain-reference/` (`ELEMENTS.md`, `NEAR-ELEMENTS.md`, `REAL-ELEMENTS.md`) and `ai-docs/assets/captures/261227/` (`real-town/TOWN-ELEMENTS-2.md`, `real-earth/`, `world-test/`) on the Home Mac.

Code, all scratch, port the method and not the file:

| Part | Branch, commit |
|---|---|
| Mountains, light | `scratch/terrain-reference` |
| Near ground | `scratch/near-reference` |
| Rivers, woods, fields, near trees, bridges, banks | `scratch/real-earth`, 8e91a878fe |
| Town | `scratch/real-town`, b9ee999d59 |
| Any point from tiles, 12 places and 3 capitals | `scratch/real-town`, 063d024d23 and 7d74e01fb4 |

Times: "desktop" is an RTX 5080 with Chromium through ANGLE D3D12, "Mac" is the Home Mac, Node, one thread. Nothing here was measured in a Mac browser, a native Windows browser or on a phone.

## Mountains and light

| Element | Cost | Must hold |
|---|---|---|
| Far mesh by screen error | 100,000 triangles 0.84 to 1.01 ms, 200,000 1.0 to 1.1 ms at 1652 x 960; making it 0.9 s | Ridge error at 50,000 triangles 0.33 to 0.44 pixels. One mesh per eye and direction |
| Sun shadow | 0.10 to 0.14 s in WASM, 0.24 to 0.40 s with the sun at 8 degrees | Half resolution changes 0.6 to 0.7 % of the pixels by more than 8 of 255 |
| Open sky | 1.33 to 1.72 s, 16 directions | Does not depend on the sun |
| Bounce light | 1.45 to 1.90 s, open sky comes with it | Without it the shade turns navy blue |
| Snow | in the ground shader | One rule for near and far. The old facing sign was probably wrong |
| Relief below 8 m | in the ground shader | The 27-cell block search is the dearest part; a small repeating picture replaces it |

Erosion, rock layers, crest hold and debris belonged to the invented world and are not needed: the ground is the measured one.

## Near ground

| Element | Cost | Must hold |
|---|---|---|
| Whole near ground | 0.11 to 0.18 ms at 826 x 480, about 149,000 triangles, 3.56 MiB, worker 0.52 to 0.83 s | Mesh is 256 to 331 ms of the worker, the dearest step |
| Hummocks and rain erosion | 41 to 47 ms and 118 to 141 ms | They carry snow strips, damp lines and bare edges |
| 300 stones with shadows | 34,200 triangles, 0.04 to 0.07 ms | Without shadows they float. They do not know the shadow of the hill yet |
| Rock close to the eye | about 0.03 ms more at 1652 x 960 | No small bumps on the blocks: they showed as squares |
| Hidden first drawing | 114 to 140 ms once | Not built; must be in the product |
| Turning | | The mesh reaches 1.8 to 3.0 degrees beyond the picture |

## Rivers, shore, woods, fields, near trees

| Element | Cost | Lighter form | Must hold |
|---|---|---|---|
| Shore edge | 3.3 ms in the low view, 7.6 ms wide; 92 to 123 MB (calculated) | Bytes instead of 16-bit numbers, only cells near water | Water wins: a 3 m stream must not close |
| Mirrored slopes in the water | 56 steps per water pixel | Fewer steps or half resolution | The ripples were laid out for one standing eye |
| River bed | about 5 s offline, 23 MB per level | Coarser grid, 8 bit | Bars belong to the bank. Deep on the outer side of a bend |
| White water | in the shader | Prepared picture | Short streaks in the crossings only, never an area |
| Woods to 18 km | 14 ms, 1.55 to 5.88 million trees, 31 to 118 MB | Near single trees, then clump pictures, only visible slopes | No ring where the form changes, ragged crowns against the sky |
| Tree shadows | 453 MB (calculated) | One smaller map near the eye, a darker tone beyond | Shaded gaps, or the canopy becomes a pale veil |
| Near trees | 56 to 178 ms, 7.7 to 32.4 million triangles, 319 to 465 MB | Grown form by a triangle budget, twigs as pictures, 12 to 16 shapes. T1 | No dots, no ring |
| Fields as shape | 1 to 2 ms, 0.64 to 3.47 million triangles, 20 to 108 MB; layout 16 s, shape 3.3 s | Far plots as flat surface, layout only for the visible part | Real roads win over plots. Level plots with banks. Contrast fades from 180 to 900 m |
| One sky light in shade | none | | The same value for ground, fields, trees and town |

- Tiles instead of prepared files: heights differ by 0.0 m on average, 80 % within 2.4 m. Woods lose small groves and river trees (74 % of the ground instead of 85 %). Mapped fields are almost missing.
- First woods and shore pictures used ESA WorldCover, which a browser cannot read. It is no source of the product.

## Town, bridges, slopes

| Element | Cost | Must hold |
|---|---|---|
| Calm ground under houses | 0.7 to 1.0 s | Hills inside the town stay |
| Road heights over the whole net | 43.4 s Yeongwol, 154.6 s Busan; first version 4.1 and 24.7 s | By far the slowest step. Solve only the visible part |
| Houses, plots, small things | 3.4 s Busan, 18.6 s Yeongwol | |
| Built slopes with stone walls | 1.0 to 1.1 s, 17,370 faces | Top follows the plot, foot follows the road, ends turn into the slope |
| Second light pass for houses | 10 to 12 s | Must become a cheap term from the shadow map |
| Railway heights | under 1 s | At most 2.2 %. A long viaduct is laid like a tight string. Needs the whole line |
| Bridges by rule | in the town | Slab, beams, box girder or deep girder from road class, length, height and end slopes. No pier on a road or stream |
| Whole town | 0.66 to 2.22 million triangles, 55 to 172 MB | |

- Concrete at about 0.16 reflectance; lighter values bleach the town in winter sun.
- Placed houses need no stored file: the rule gives the same houses from the same input in 1.4 to 1.8 s.

## Light version: sizes and gaps

- Grown trees above 60 pixels at the wooded slope: about 275 at 1032 x 600, 705 at 1652 x 960, 1,777 at 2623 x 1524, against 28,436 today (scaled). So the number of triangles is fixed by a budget, not by a distance.
- Memory: the last one-place figure of the invented world was 117.9 MiB, about 13 MiB of it its own ground. With 54 MiB of new scene and 30 MiB for workers the peak is about 189 MiB (scaled). Outdated since 2026-12-28: the land light may use 120 MiB while it calculates, (376)=b, so the opening peak has to be measured anew. The 201.3 MiB came after 42 changes of place.
- The present 1.3 ms limit of the old epic covers only processor time for handing over the drawing.

### After the trial of the kept picture (2026-12-27)

The tables above describe a scene that is drawn completely in every frame. Since (319) and (325)=ok the heavy scene is drawn once from the fixed eye, kept as a picture and only lit again. So the costs above now count while a place is made. The entry "T1" and the lighter forms of woods and near trees are no longer the plan for the far view.

Branch `scratch/real-earth`, desktop, 1652 x 960, views `t2` (wooded slope) and `13c2` (river bend). None of it was measured on the Mac.

| What | Measured | Commit |
|---|---|---|
| Lighting the kept picture, against one draw of the heavy scene | 0.11 ms against 148 ms | 5d6195a447 |
| Whole frame with everything moving, `t2` and `13c2` | 1.17 and 0.70 ms, limit of the trial 1.5 | ec5b0b5508 |
| Pixels that jump in a gust, two frames 1/60 s apart | 0.294 and 0.177 %, limit 0.5 | ec5b0b5508 |
| Pixels that differ from the full scene at rest | 0.218 and 0.532 % | ec5b0b5508 |
| Making the kept colours | 2.2 to 2.9 s | 5d6195a447, 0ca4d7f9cc |

- Memory does not fit yet: about 180 MiB of pictures (measured parts added up) and 449 MB of plant shapes, against 200 MiB for everything. The parts stand in the trees child. The peak of about 189 MiB above was calculated without the kept picture.
- The faults of the trial are listed in the trees child.

## The 12 random places and three capitals

Drawn once with the seed text `ws-world-12/v1`, the capitals with `ws-world-capitals/v1`. 29 draws were skipped: no height tile, open water, or no settlement in reach. They are never redrawn. Climate values: NASA POWER, test input only.

| Id | Kind | Point | Where | Class, group | December C | Rain mm a year |
|---|---|---|---|---|---|---|
| w01 | village | -6.09441, 138.51142 | Papua lowland | Af, 10 | 26.5 | 3828 |
| w02 | village Alti Bulaq | 36.84087, 65.07200 | northern Afghanistan | BWk, 8 | 4.3 | 177 |
| w03 | village Lombonga | -0.15985, 119.83659 | Sulawesi | Af, 10 | 26.1 | 1501 |
| w04 | town Batayporã | -22.29765, -53.26856 | southern Brazil | Aw, 9 | 26.9 | 1270 |
| w05 | town Станционный | 53.35546, 69.49202 | northern Kazakhstan | Dfb, 3 | -14.6 | 407 |
| w06 | city Herat | 34.34914, 62.21633 | western Afghanistan | BSk, 7 | 6.4 | 254 |
| w07 | open | 44.11169, -116.78835 | Idaho, dry hills | BSk, 7 | -1.4 | 361 |
| w08 | open | 28.97762, 46.95344 | Saudi Arabia, desert | BWh, 8 | 12.8 | 28 |
| w09 | open | 33.36305, 64.68335 | central Afghanistan, 2,769 m | Dsb, 3 | -2.7 | 198 |
| w10 | open | 78.27743, -47.19233 | Greenland ice sheet, 2,422 m | EF, 1 | -37.1 | 153 |
| w11 | open | 24.63878, 114.72713 | southern China, hills | Cfa, 5 | 8.3 | 1662 |
| w12 | open | 59.61872, 86.53626 | western Siberia | Dfc, 2 | -20.8 | 751 |
| w13 | capital Ashgabat | 37.95000, 58.38330 | Turkmenistan | BWh, 8 | 7.5 | 196 |
| w14 | capital Bissau | 11.86502, -15.59836 | Guinea-Bissau | Aw, 9 | 23.7 | 1555 |
| w15 | capital Tashkent | 41.31365, 69.29299 | Uzbekistan | Csa, 6 | 2.5 | 413 |

- w10 has polar night on 27 December. The sun was raised to 2 degrees for the picture.
- Not covered: a well mapped dense city outside Korea, Europe, and group 4.
- Camera of the test. Open land: 60 m above the ground, pitch -5 degrees. Settlements: from 700 m away and 120 m up. Of 8 directions the one with the most visible ground between 300 m and 5 km. Lens 46 degrees. Sun at 10:00 true solar time.
- Results of round 1 stand in the epic. Sheet: `world-test/20-sheet-round1.jpg`.

Rules that assume Korea, found in the code or in round 1, beyond season, fields and forest:

- Every rail line gets overhead wire. The tiles do not say whether a line is electrified.
- A building of 15 m and more is a block of flats unless it stands on trade or industrial land. Wrong for silos, minarets and hospitals.
- Houses without a height get one from their footprint as in a Korean city: up to 18 m in Herat, own houses up to 44 m.
- Yellow centre lines, 4 lanes on primary and secondary roads, yards with jars, poles along nearly every street, promenade on every beach.
- Pine on slopes that face south, also south of the equator.

## Notes for the children that are not written yet

These are proposals of the draft with the lead's corrections. The tickets decide. Light and trees have their tickets by now.

The limits in triangles and milliseconds below were set for drawing in every frame. What is baked no longer counts per frame. The epic sets the limits again after the memory check in Phase 2 of the trees child.

### Light calculation in TypeScript

Written: `261228-feat-scenery-earth-land-light` for the calculation, `261227-feat-scenery-earth-light` for the kept picture and the time of day. Those tickets decide, the notes stay as their source. The two fallbacks and the 1 % rule below were replaced on 2026-12-28: the port follows the `t9ab` method, at most 0.05 % of the pixels of the finished picture may differ visibly from the full calculation, (365)=a, and three TypeScript workers may use 120 MiB while they calculate, (376)=b.

- Sun shadow, open sky and bounce light without Rust. Limit 5 s in the slowest run.
- Fallback 1: 8 directions instead of 16. Fallback 2: open sky on a grid half as fine, bounce light by formula. A stored open sky is no way out, because nothing is prepared before release.
- At most 1 % of the pixels may differ from the Rust result by more than 8 of 255.
- If both fallbacks fail, the child stops and asks. Rust does not come back by itself.

### Trees

Written: `261227-feat-scenery-earth-trees`. That ticket decides. The order of forms in the second note is replaced by the kept picture for everything beyond 30 m.

- Five kinds that differ only in numbers: bare and green broadleaf, evergreen broadleaf, conifer, palm, shrub. At most three per place.
- Grown form by a budget of triangles, then tree pictures, then clumps, then ground colour.
- Left in the accepted pictures: persimmon fruit hard to see, leaves too large and too orange, speckled seam at field edges.

### Water, shore, river bed

- Lakes, rivers and sea from the map; bars, shallows, banks and stones by rule. Coast: beach, cliff, muddy shore, ice. Only the beach was drawn so far.
- The river never lies above its own ground. Water and land use one planet curve.
- Limit 5.5 MiB, 0.35 ms, river bed in 1 s.
- Known faults: meadow ground between tufts is smooth sand (`13c`); the brown bank beside fields is smooth with wave-like shading, white dots at the far left in the reflection (`14a`); a thin bright line at the water edge (`13d`, bottom right).

### Fields and open land

- Plots from mapped outlines or the net of tracks. The present Korean plots are the pattern for one case, not the default.
- Steppe, savanna and desert get their single shrubs, stones and dry beds here.
- Limit 100,000 triangles, 3 MiB, 2 s.

### Town

- First phase is speed: road heights in 5 s, only for the visible part. If it fails, the child shows what a simpler street surface looks like.
- Then calm ground, streets, houses, yards; then built slopes, railway, dike, riverside.
- Town heart is the densest crossing of larger streets and mapped shops. An estate is residential land with several buildings of 15 m and more. Lanes by road class, building heights by kind of land and climate.
- Invented houses only in three cases (lead, numbers are guesses): (a) inside mapped residential areas and (b) within 60 m of a mapped house, both only where the mapping is clearly incomplete; (c) at a place named as village or hamlet with no mapped house and no residential area within about 300 m of its point: 5 to 25 houses by place kind, along mapped tracks or loosely around open ground, never in water, on steep ground or in mapped wood.
- Limit 250,000 triangles and 12 MiB with the bridges, judged on the capitals.
- Known faults: overhead wires do not show, masts do (`10c2`); one bank between plots plain yellow (`9e4`); a kink in the deck behind the far tower of the Gwangan bridge (`8i`); one railway bend of 243 m radius about 6.8 km out, below the 300 m rule.

### Bridges and tunnel mouths

- One rule for every road and railway. It works without the structure tag, which the tiles do not carry. A bridge without a usable height difference is a flat slab, never a gap.
- To find: suspension bridges from the length of the main water crossing and the road class. Today only a structure tag or a name shows them. Check: the Gwangan bridge comes out as one, and no river bridge in the test places does.
- Not covered: arches, trusses, cable-stayed bridges.
- Known faults: the slope under an abutment is blurred with a dark deck shadow (`13b`); a pier on a steep slope or cliff needs a footing block or a cut bench (`13c2`); small spikes at the road edge (`13c`). `13a` was drawn with the first version of the rule only and is drawn again as a check.

### Picking a place

- A small world map in the gallery controls, from an outline shipped with the app. A click picks the point.
- Latitude and longitude with 4 decimals, about 11 m. A pasted pair such as `37.5665, 126.9780` works. More digits are rounded. Negative numbers and N, S, E, W are accepted. Out of range: a plain message.
- All capitals, Korean and English name with the point, filtered by typing in our own list. Natural Earth 1:10m populated places, class "Admin-0 capital": 202 entries, all with a Korean name (counted). Disputed capitals and countries with two are checked by hand.
- `새 위치`: even by area on land; every other one moves to the nearest village or town that the far tiles name.
- Every day another place from the disk and the shipped set, with the date as the seed.
- Camera rule still without proof: clear view, visible water preferred, own camera for tall panes.

| Case | Result |
|---|---|
| Point on open sea | a message that names the nearest land and offers it with one click |
| Heights missing | next coarser tile; if there is none, a message and the old place |
| Map almost empty | ground, water and plants by climate; houses only by case (c) of the town |
| No internet | places on disk and the shipped set |
| Service down, slow or refusing | after 20 s a message, the old place stays |
| Polar night | drawn as night with the sky of the hour |

### Switch on

- Waiting time, frame time and memory after 42 changes of place on the Mac, on Windows and on a phone. `새 세계` goes away. A second fresh draw of 12 places is shown to the Owner.

## Dropped on the way, do not bring back

- Pale pink-grey crowns, bright pines in round islands, straw-coloured larch.
- Hard-cornered river outline. Patterns stretched to look right from one eye.
- Distance bands with their own mesh, maps for the rules of the near ground, tiling normal maps, bed stripes in the rock, small bumps on rock.
- The river line trial `scratch/shore-edge` 5945868d89: the accepted shore replaces it.
- Memory saving A of the old engine cleans up after the generator and goes with it. Saving B, reusing the ground buffers, is part of the ground child.

## Outcome Ledger

### Verified Findings

- All costs above marked with a time, a count or a size and not marked as calculated, scaled or estimate were measured on the machine named.
- 12 of 12 random places draw from public tiles and height tiles alone.
- Climate is the largest gap: season and plants wrong in 12 of 12, fields without a mapped field in 11 of 12.
- The tiles carry no lanes, road width, bridge structure, electrification, sport, storeys, leaf type or roof form.
- T1 is answered (2026-12-27): with a fixed eye the accepted look holds as a kept picture with live near plants, 0.70 and 1.17 ms per frame on the desktop (measured in two views, `ec5b0b5508`). Its memory does not fit yet.

### Confirmed Decisions

- The Owner decisions stand in the epic. The accepted looks are (238), (239), (240), (242), (243), (311), (315) and (316).
- Since the trial of the kept picture: (319), (320), (322), (323), (325), (327), (334), (337) and (349), also in the epic.

### Proposals

- The notes for the unwritten children and the limits per element.

### Open Questions

- Does the light calculation hold in TypeScript (T2)? Not on one worker. On three workers yes, see the Result of `261228-feat-scenery-earth-land-light` (at most 3.85 s, limit 5 s).
- Does the kept picture fit into the memory limit? Phase 2 of the trees child measures it.
- What do the towns lose without lanes, storeys and bridge structure outside Korea?
- How do the times on the RTX 5080 translate to a Mac, a small computer or a phone?
- Night, dawn, rain, green summer, tropics, snow cover, desert and ice with the new ground: not drawn.
- (314), the waiting time, with measured seconds.

### Rejected Alternatives

- ESA WorldCover and the Swiss 2 m heights as product sources: not readable by a page, or only one country.
- A prepared file for every place: any point must work.
- Raw map data from public Overpass servers: not meant as the back end of an app.


## Resolution (2026-12-28)

Dropped on 2026-12-28 with its epic `261227-epic-scenery-any-place-on-earth`: the Owner stopped the real-earth landscape work in Werkschaft and handed it over to another project, (395)=a. The epic's Resolution holds the decisions (394) to (397) and the state at the stop.

The measured values, the test places and the results went into the hand-over package. The findings above stay readable here as a record.
