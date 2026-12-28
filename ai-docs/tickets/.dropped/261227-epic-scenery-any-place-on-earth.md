---
title: "갤러리 풍경: 지구 어느 곳이든 골라 바로 만들기"
related:
  261227-chore-frontend-builder-rust-toolchain: owned by Main, on develop. Main decides after T2
sage-review-design: completed
sage-review-design-reviewed: 45dac4ddc6b69a80
dropped: 2026-12-28
---
# Epic: Gallery scenery, pick any place on Earth and generate it

## Scope

The user picks a point on land. The app fetches map shapes and heights for it, adds the climate and the date, and draws the place with its own renderer.

- Any land point, from ice sheet to city. The terrain of a region needs no preparation before release.
- Real ground, water, woods, roads, railways and buildings from open map data. What the map does not hold is filled by rules: single trees, field plots, houses, stones, bridge parts.
- Season, snow, plants and ground colours follow climate and date. Building style and road markings follow cultural regions.
- The user picks on a small world map, types coordinates, or chooses a capital from a list. `새 위치` goes to a random place.
- Every day another place is shown, from those already on disk and a small set shipped with the app.
- The entry is `자동` in the scene picker. The hand-made scenes stay.

Labels in this epic and its children: **measured**, **scaled** (calculated from a measured number), **guess** (nothing behind it). T1 is the light tree trial, which became the trial of the kept and moving picture (accepted, (325)=ok). T2 is the trial of the light calculation in TypeScript, now the land light child (5a). Its first result: one TypeScript worker misses 5 s, so the Owner chose three workers with (376)=b. T2 passed on 2026-12-28. W1 is the test on 12 random places.

This epic replaces the epic of the invented world, (236)=a. The old tickets are not on develop. Read them on branch `impl/santa-shawl-said/gusto-spill-wife` at commit `62cde278ea`: the old epic `261225-epic-scenery-world-engine` and 17 more in `ai-docs/tickets/.dropped/`, and `261227-refactor-scenery-world-direct-rustc-build` in `ai-docs/tickets/todo/`. The last one stays open until T2. If T2 passes, no Rust is left and it is dropped.

## Prior Decisions

- bf1f94adde (2026-12-26, commit): "Ground id meadow (the old lake) is gone; DEFAULT_GROUND_ID, the first picker entry and the manager default are pasture. The companion stage keeps its own meadow preset." — bearing: constrains
- 261226-feat-gallery-scenery-finished-scenes-landing (2026-12-26, commit): "Ticket-only move to .done. The close accepted the clean receipt for reviewed head 7d26871c08." — bearing: supports
- 3d0a83dddc (2026-12-27, commit): "The sketch is a separate discriminated stage. Consumers get geometry, classifications and credits without transport keys or raw source tags." — bearing: constrains
- 226e75ff57 (2026-12-28, commit): "Merged via linear_docs after 2-minute develop-commit hold for 구현 A/B worker spawns; pre_review omitted per pure-docs hand-over." — bearing: supports
- b0e56309c0 (2026-12-05, commit): "Keep visibility and WebGL ownership in the host so the sky remains independent of ground selection and Phase 2 can mount lazily." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/frontend/src/scenery/` and `agents-plugin-tool/internal/wsdashboard/` |
| scope.surface | cross-module | gallery, worker, daemon fetch and cache, offline files |
| scope.new_public_symbol | yes | place-data HTTP endpoint and command line tool |
| scope.new_type_contract | yes | neutral place file consumed by climate and ground; `agents-plugin-tool/frontend/src/scenery/earth/place.ts#L24-L32` defines `HeightGrid` on `cc98bb88f0` |
| scope.test_surface | new-files | new reader and fetch fixtures plus existing `scenery_picker_browser_test.go` |
| complexity.reuse_points | confirmed | `ground-registry.ts#L53-L71`, `scenery_pack_routes.go#L14-L21`, scratch `7d74e01fb4` |
| complexity.side_effect_risk | high | user-triggered network, disk eviction and concurrent scene preparation |
| risk.correctness | high | seams, polar coverage, missing samples and mapped land precedence |
| risk.fit | high | light port not tried, memory of the kept picture above the limit, scene opening peak unmeasured |
| risk.test | high | fresh and fixed draws, mixed devices, browser and memory checks from art integration |
| risk.security_or_contract | high | authenticated outbound requests, stored data and source credits |

## Non-Scope

- Continuous flight or walking. One settled place at a time. Moving between sketches is part of search.
- Likeness to the real place. No satellite pictures, no commercial 3D tiles.
- Readable signs.
- Work by hand on a single place.
- Enlarged bridges or tunnel mouths.

## Child Tickets

Written:

1. `261227-feat-scenery-earth-place-data` - checked sketch first, then one complete place file and its tool. Waits for nothing.
2. `261227-feat-scenery-earth-climate` - climate table, season by the real date, and what covers land the map says nothing about. Starts after 1 Phase 1 and supplies its Phase 2 rules before trees, fields and town. Its numbers stay provisional until round 2 of W1 has corrected them.
3. `261227-feat-scenery-earth-ground` - draw the terrain, water and road sketch first, then far and near ground. After 1. Phase 1 pictures need 5a, Phase 2 is drawn into the kept picture of 5 Phase 2, and Phase 3 needs 2 Phase 2.
4. `261227-research-scenery-earth-elements` - the measured elements of the accepted pictures, the results of W1, and notes for the children below.
5. `261227-feat-scenery-earth-light` - one light for kept and live parts, time of day, cloud shadow and their running cost. Phase 1 moved to 5a. Phase 2 waits for 5a and 3 Phase 1.
   - 5a. `261228-feat-scenery-earth-land-light` - the light of the land in TypeScript (T2): port on three workers, comparison with the native reference and the finished picture, measurement. Done, on develop at `75bc8080ea`. Nothing calls it yet.
6. `261227-feat-scenery-earth-trees` - trees, far woods and near plants, the layers of the kept picture, wind, and things that pass. Phase 1 waits for 2 Phase 2, Phase 2 for 5 Phase 2. It holds the memory check of the whole epic.

Not written yet, title only:

7. Planned: Water, shore, river bed, moving ripples and a flow direction for each bend. After 3 Phase 1, movement after 6 Phase 2.
8. Planned: Fields and open land. After climate Phase 2 and ground Phase 2.
9. Planned: Town. Fast preparation first, then regional buildings and roads, the shipped region polygons and the shared style table (318). After place data, climate Phase 2 and ground Phase 2.
10. Planned: Bridges and tunnel mouths. After 7 and 9.
11. Planned: Picking a place, search by position and direction, settling, cancellation, soft replacement, camera and missing data. Map, coordinates and capital list after 1. Show and verify sketch search after ground Phase 1. Final camera after 3 and 6 to 10.
12. Planned: Switch on the real screen, measurement on real machines. After all others.

**Land-light start record (2026-12-28).** Owner (361)=a confirmed the nine technical items in `261228-feat-scenery-earth-land-light` and approved its promotion and start. That child has no implementation prerequisite; ground Phase 1 pictures and light Phase 2 consume its result. The climate branch `impl/develop/gills-area-mop` records Phase 1 at `00d4fce343` and Phase 2 at `91b7f08c44`, with Phase 3 still waiting for W1 round 2; those branch results are not landed on this review base (`cc98bb88f0`). They are not inputs to land light. The land-light Result still needs both CPU host measurements; Mac work waits for the lead's word. Evidence: the land-light Decisions and Phase 1; this epic's children 3, 5 and 5a; climate branch ticket Results. Later the same day: climate Phases 1 and 2 landed on `develop` at `c54ab36912`, and land light was revised for (376)=b at `848a5a2971` on `impl/develop/bok-croak-bust`.

T1 decided the method. The heavy scene is drawn once from the fixed eye, kept as a picture in layers and only lit again in every frame. Near plants, water and passing things stay live. Its memory does not fit yet. Phase 2 of the trees child settles that before children 7 to 10 fix their budgets.

| Step | Can run side by side |
|---|---|
| 1 | place data, land light 5a (T2), climate after place data Phase 1 |
| 2 | ground Phase 1, map and lists of 11 |
| 3 | ground Phases 2 and 3, light Phases 2 to 4, trees, then water, sketch search of 11 |
| 4 | fields, town starting with road heights |
| 5 | bridges, camera part of 11 |
| 6 | switch on |

(10009) The integration lead runs W1 round 2 with the provisional climate rules and integrated ground, plants, fields and town after step 4. Show every place to the Owner and record findings in the research ticket before climate Phase 3. Children can develop and land on provisional numbers. Final acceptance of dependent pictures waits for the corrected rules and a repeat check.

## Evidence: 12 random places, round 1 (2026-12-27)

The places were drawn by a fixed seed before the first picture and never redrawn. All rules were the ones made for Korea. The full place list is in `261227-research-scenery-earth-elements`.

- All 12 places drew without an error from the public map tiles and height tiles alone. 26 to 60 requests, 0.3 to 2.5 MB, 59 to 110 s of preparation per place on the Mac with three running at a time (measured).
- Season and plants of a Korean winter: wrong in 12 of 12.
- Fields where the map has none: 11 of 12. In seven places they cover 77 to 91 % of all land. Bales, puddles and short white tracks come with them.
- Houses wrong in 6 of 12: none where people live (w01, w11), Korean ones in w02, w04, w05 and w06.
- Forest by the steepness rule on bare dry mountains: w07, w09. The picture misses mapped ice at w10. The scratch adapter maps ice to glacier (`7d74e01fb4`, `real/tiles.mjs#L60-L65`).
- Terrain, roads, rivers and town size follow the data.
- Both known Korean places hold up when drawn from the tiles alone. At Donggang 303 houses are in view, 3 of them mapped, 300 invented by the present street rule.
- Longest preparation steps: laying out fields 8 to 23 s, land cover 8 to 22 s (w10 51 s), shaping fields 6 to 22 s, roads of Herat 24 s (measured).

What follows: climate decides what every other land child draws, and it is the largest gap. So it is a child of its own and comes early.

## Cross-Child Decisions

### Owner decisions

- Goal (Owner, 2026-12-27): any point on land, fetched and generated then and there. Continuous flight was only an image, not a request.
- Look (Owner): building styles need not match the country, but nothing that is generated may feel out of place. No 1:1 match. Rules that run on any place, no polishing by hand.
- Pictures (Owner): at every stage the Owner sees places drawn at random, all of them, never a selection.
- (236)=a, (244)=a: real data with our own renderer. Shapes from OpenStreetMap, ground from the 30 m heights.
- (310)=a: a third source, one small built-in world climate table with temperature and rain.
- (318)=a (Owner, 2026-12-27 19:15 KST): town resolves a cultural region once per place during preparation from a small shipped polygon file, independent of map tiles and the place-data contract. Use about ten regions across national borders. Preparation and drawing share one table of building colours, roof form shares, storey counts, yard and roof objects, road paint and side of traffic. Mapped facts take precedence. Try three contrasting places first in W1 round 2 and show all results. Start with values for every region, then small new shapes. Add larger shapes only where a region still looks wrong (pitched roofs on arbitrary footprints, mansards, terraces, courtyard houses, shutters). Rejected: climate alone or postponement until after release.
- (319) (Owner, 2026-12-27 19:15 KST): the eye is fixed per place. The user can pan and tilt. The renderer may bake visible detail and relight it, and must respond to time of day and cloud shadows. T1 has shown the method: draw once, keep, light again. "Baking must preserve motion in wind-blown vegetation and water, and allow moving cars, trains, smoke and birds to pass correctly in front of and behind baked scenery under the same lighting."
- (302)=c, (304)=b: anywhere on Earth, picked by the user, inside this epic. (303) and (309) are withdrawn. At most a small fallback set ships for use without internet.
- (305): a small credit line in the corner, the full text on the licence page.
- (306): season by the real date, the latitude and the climate of the place.
- (307)=b: time and memory are the limits. About one million triangles is a working figure. Replaces (28).
- (308)=a: `새 세계` goes away, `새 위치` stays.
- (238), (239), (240), (242), (243), (311): accepted looks of shore, fields, near trees, river bed, town with railway curve, bridges and tunnel mouths.
- (315)=ok, (316)=ok: closing checks of the town and of the bridges and banks. The remaining faults are listed in the research ticket and are fixed by general rules, never for one place.
- (232)=a, (233)=a: the look is first made without limits. A lightened version goes to the real screen.
- (312)=a: a small world map, typed latitude and longitude, and a list of all capitals. No outside search service.
- (313)=b: only a user action can trigger a load. Moving within the sketch counts. No speculative or background fetch. Daily changes use completed places on disk and the shipped set.
- (320) (Owner, 2026-12-27 19:16 KST): search by position and direction on a near-real-time sketch of terrain, water and the road network. Keep the screen visible and responsive. When movement stops, complete the same view asynchronously without another click and blend in the results. Moving again cancels unfinished work. Only a settled, complete place can be saved. (319) applies to the settled eye.
- (322)=a: a far wood stays baked and may be slightly softer.
- (323)=a: a viewer may stand 15 to 40 m from a wall. Nearer than 15 m and narrow alleys are not promised.
- (325)=ok (Owner, 2026-12-27 22:33 KST): the moving trial is accepted, a baked far view with live near plants, moving grass and water, and things that pass in front of and behind it, as (319) asks. Smoke, birds and trains have not been tried. The known faults are listed in the trees child.
- (327)=a (Owner, 2026-12-27 22:44 KST): the user sets the clock of the scene. Three choices: the user's own clock plus an offset (default, offset 0), the local time of the place, or a fixed time. The date stays the real one. The light child owns the setting.
- (334)=a (Owner, 2026-12-27 22:44 KST): shadows of plants on the ground stand still in the first release.
- (337)=a (Owner, 2026-12-27 22:44 KST): the first release makes passing cars, trains, smoke and birds possible and tested. Traffic comes later.
- (349)=a (Owner, 2026-12-27 22:50 KST): the weather of the user's own city does not reach a generated place. It uses its own state of the day, and snow comes from the climate module. The hand-made scenes keep their present behaviour. Rejected: home-city weather in far places, because rain and snow could contradict the climate.
- Own wrapper (Owner, 2026-12-27 18:18 KST): the map data stands behind an interface of our own. If a service changes, only the format is adapted. No inquiry to the makers of the services and no own copy of the world. Rejected: asking OpenFreeMap and Mapterhorn for permission, hosting our own tiles.

Older decisions that still hold:

- (79): the hand-made scenes stay as they are. (80): another place every day. (157)=b: about every other day an inhabited one, now chosen under (313).
- (84), (89): 200 MiB hard limit, including the work while a scene opens; 150 MiB is the aim. Owner, 2026-12-28 16:12 KST, with (376)=b: "메모리 제약은 일시적인 스파이크는 널널하게 ㅇㅋ". Lead's reading, not a new number: short peaks while a place is made may be generous, the steady limit stays. The land light alone is expected to hold about 180 MiB for its few seconds, original grids and result included (calculated). The memory check in Phase 2 of the trees child measures the opening peak, and a peak above 200 MiB goes to the Owner with the measured number. (85): first screen in about 10 s. Preserve the ability to attach GPU acceleration to generation later without structural change (old epic at `62cde278ea`, line 115). Test that boundary in the land light child (5a). The old whole-world generation time has no counterpart here.
- (86): the altitude-aware sky applies only to `자동`.
- (155): tunnels show only dark mouths, bridges come from a few real patterns.
- (180), (181), (214): real sizes, nothing enlarged. Camera distance: town up to 200 m, bridge about 200 m, interchange about 500 m, valley about 1.5 km. 60 m only once grass, stones and trees exist. (323)=a adds standing points 15 to 40 m from a wall.

Open with the Owner (does not block place data, scheduled under (317)=a on 2026-12-27):

- (314) How long may the wait be? The choices: about 10 s for open land and 20 s for a town, or at most 10 s everywhere with simpler towns. It is asked with measured seconds. Until then 10 s and 20 s are working targets, not a decision.
- (335) How often is the moving picture drawn while nobody touches it? Waits for the figure of the Mac. In the trees child.
- (336) What gives way first if the memory does not fit? Waits for the memory result of the trial and is asked with pictures. In the trees child.

Settled by the T2 result:

- (91), (93), (95), the Rust rules of the old epic, have no subject any more. The Owner was asked after T2 and chose TypeScript on three workers, (376)=b, 2026-12-28 16:12 KST. Rejected: Rust as WASM on two workers with 90 MiB, and one TypeScript worker with a limit of 10 s.

### Technical decisions (lead)

Numbers 10001 through 10018 identify technical decisions here and in place data. They are separate from Owner decisions.

- **New branch from develop.** Develop has no `자동` entry today. The old world engine is not merged; useful parts are ported from the art integration `694cefbebe` or from the scratch branches named in the research ticket. No Rust if T2 passes.
- **Sources.** Shapes: OpenFreeMap vector tiles. Heights: Mapterhorn tiles. Climate: a table made from CRU TS 4.09. The town region polygons and style values ship separately and require no extra service. Mapterhorn uses finer national heights in some countries. At zoom 11 its grid is about as coarse as the 30 m data, so (244) is met in substance.
- **One provider interface.** (10001) A point and a reach go in. Read surrounding heights first, then pass the eye, bearing, half-angle and distances for a directed sector. Use the supplied view or the trial's eight-heading rule until child 11. For provisional data replay without a view, start above the point facing north. The user's direction takes precedence. Store that footprint with the file. Change the camera rule, fetch plan and file version together and respect saved coverage offline. Our neutral form comes out: roads and railways with crossings, building outlines and optional heights, water lines and areas, land kinds, named place points where available, height grids with explicit gaps, data dates and credits. Consumers use neutral fields. Attribution text may name a source. No rule depends on a service, tile scheme or foreign tag. One adapter per service.
- **What the tiles do not carry, no rule may need:** lanes, road width, bridge structure, electrification, sport, number of storeys, leaf type, roof form.
- **One module for climate.** No other child reads temperature or rain by itself.
- **Map first.** Mapped sand, rock, ice, wetland, farmland, wood, building height and dry water beat every rule. A rule only covers land the map says nothing about.
- **Rules, not places.** A rule reads the map data, climate values, regional style values, position, date and a fixed seed. No place name and no number for one place.
- **The city is the normal case.** The list of capitals is the first thing people click. Waiting time, memory and triangles are judged on a city: Ashgabat, Bissau, Tashkent and Gwangalli.
- **Nothing pops up.** (10008) Keep the last picture until the checked sketch arrives, then show detail as it becomes ready. Ignore superseded work. Retain its last frame and recoverable input, release or reuse its scene buffers, and restore it on cancellation or failure without network access. Rejected: two full scenes at once, about 243 MiB scaled.
- **Missing data is normal.** No heights, no map, no internet and open water each have a defined result. A missing value is never read as height 0. Beyond the tile grid (about ±85.05 degrees), report missing coverage and keep the old place. Never move the requested point silently. If a service is down, new places cannot be loaded and places on disk still open. Logged-in LAN viewers can list and read completed places and use the shipped set. Only local trusted requests can fetch and write. Child 11 explains the LAN limit or exhausted budget, keeps the last usable picture and requires an explicit new local search to continue fetching.
- **All work in workers.** The page stays usable while a place is made.
- **Order in the picture.** At ground level water wins, roads take precedence over fields, and fields over woods. Elevated bridge decks may cross water. No tree in water, on a road or on a field.
- **Check after every child.** Before the first renderer, check the data and report the results for the same places. From ground onward draw the same 12 places, the three capitals, Donggang, Yeongwol and Gwangalli and show all of them. The Korean places must stay as accepted. Nobody tunes on the 12.

### Order of arrival

- (10018) Each fully checked, settled eye position has one saved entry. A later confirmed turn at the same eye replaces it atomically. A pause interrupted before confirmation adds nothing. The daily rotation uses the completed catalog.
- A move replaces the current look in the same search. Reuse shared tiles and enforce 3,000 requests and 50 MB over the whole search, four requests at once. Measure cold and warm time to a usable sketch separately from completion. (314) stays open.
- Compute visible bounds from the eye, lens and pane. A turn beyond baked detail shows a sketch at the same eye before new detail. Reuse saved data first. Child 11 sets the pan range after measurement. Offline, limit the view to available coverage. Budget preparation and memory over the supported range and triangles for the worst drawn frame.
- (318)–(320) supersede earlier research proposals about climate-driven house styles, a camera chosen once before search and waiting for a complete picture.

### Waiting time from the last move to the finished picture

Measure from the last user action, including settling delay. Report the time to sketch and the interval from settling to completion separately for (314).

| Step | Today | Share | Note |
|---|---|---|---|
| Settling delay | unmeasured | 0.3 s (guess) | child 11 measures it before (314), overlapping sketch work |
| Fetch | about 10 s with three places at a time (measured in W1) | 4 s | 2 to 4 s for one place at 50 Mbit/s (estimate) |
| Read and join | not listed apart in W1 | 1 s | |
| Mountains, near ground | 1.4 to 1.7 s (measured) | 1.5 s | |
| Light | 1.6 to 2.0 s in WASM (measured); 2.8 to 3.8 s in TypeScript on three workers (measured, 18 cold starts on two fast computers, Apple M3 Max and Ryzen 7 9800X3D) | 5 s | T2, land light child (5a). At most 120 MiB of working memory while it runs, (376)=b |
| Making the kept picture | 2.2 to 2.9 s on the RTX 5080 (measured), Mac unknown | none yet | needs all shapes first, so little of it can overlap |
| Water, river bed | 5 s for the bed (measured) | 1 s | |
| Tree map, placing | about 9 s and 0.6 to 1.6 s (measured) | 1 s | only the visible part |
| Fields | 8 to 23 s and 6 to 22 s (measured in W1) | 2 s | |
| Town: road heights, houses, slopes | 43 to 155 s, 3 to 19 s, 1 s (measured) | 8 s | |

- The work shares add up to 23.5 s, or 23.8 s if the entire settling delay is separate. The kept picture is not in that sum. In the trial the near ground mesh also took 7 to 13 s (measured) against the 1.5 s planned above. Light and elements must run side by side in two or more workers. Fetch, read, ground and light alone take 11.5 s in series. The targets assume overlap or faster steps and need measurement.
- Much of today's time goes into the whole box instead of what the camera sees.

### Budget per scene

Working limits, at 1032 x 600 on the RTX 5080 unless a row says otherwise. Whoever misses a row reports the look with and without the element and does not borrow from another row. **The rows from mountains to town were set before the kept picture.** What is baked is no longer drawn in every frame, so their triangles and times now count only while the place is made. Their memory counts until the shapes are released. They are set again after the memory check of the trees child.

| Element | Triangles | Graphics time | Memory, MiB |
|---|---|---|---|
| Mountains, near ground, sky | 200,000 | 0.60 ms (0.42 to 0.58 measured) | 10 |
| Water and shore | none | 0.35 ms (scaled) | 5.5 |
| Woods and trees in the kept picture | open | only while the place is made | 449 MB of shapes in the trial, limit open |
| Live plants under 30 m, at 1652 x 960 | open, 0.39 and 1.16 million in the trial | 0.28 and 0.55 ms (measured) | 27 and 127 in the trial, limit open |
| Fields | 100,000 | 0.15 ms (scaled) | 3 |
| Town with bridges | 250,000 | 0.25 ms (guess) | 12 |
| Shadow map, 2048 x 2048 | drawn when the sun moves | in the rows above | 8 |
| Kept picture with contact light, movement, live layer and water mask, at 1652 x 960 | none | 0.11 ms to light it again (measured) | 180 in the trial, 129 with cuts that are not expected to show (calculated) |
| **Whole frame at 1652 x 960** | **open** | **1.5 ms, reached 0.70 and 1.17 (measured)** | **open** |
| Change of place, including search tiles, sketch, workers, retained frame, recovery input and staging | one live scene | measure separately | 200 total hard cap |

- The canvas fills the whole launch pane, at most 1.25 pixels per CSS pixel and at most 2.1 or 4.0 million pixels. Sizes to report: 438 x 697, 1032 x 600, **1652 x 960 (decides)**, 2623 x 1524. That 1652 x 960 is the normal pane is an assumption.
- (10010) Ground Phase 1 supplies Mac and Windows measurements at the deciding size. Set and record per-machine frame limits from them before children 6 to 10 fix their budgets.
- **Memory is the open number of this epic.** In the trial the kept picture (180 MiB) and the plant shapes (449 MB) are far above 200 MiB. The shapes stay only because a new sun needs their shadows. The trial works on lowering this since 2026-12-27, and the limits are set from its result. At the largest pane the same picture needs about 2.5 times as much, so it needs a fixed upper size. If it still does not fit, the Owner chooses what gives way, (336).
- Before the kept picture, the peak was about 189 of 200 MiB (scaled). Reading tiles and preparing inside the app needs more, amount not known. There is almost no reserve. Ground Phase 1 measures the empty scene and a change with a full-size stand-in, including cancellation and failure. Correct this table from the measured peak. Repeat on the complete scene at switch-on.
- 1.5 ms per frame on the RTX 5080 is the limit of the trial. Nothing of the kept picture was measured on a Mac or a phone.

### Sources, credits and licences

| Source | Terms as read | Credit |
|---|---|---|
| OpenFreeMap | Free, no key, no promise of service. Terms updated 2026-12-19: at most 3,000 tiles and 50 MB per download, at most 4 parallel requests, a User-Agent that names the app, no other automatic collection | `OpenFreeMap © OpenMapTiles Data from OpenStreetMap` |
| OpenStreetMap | ODbL. The licence text was not read. Whether a scene made on the user's machine needs more than the credit is open | © OpenStreetMap contributors |
| Mapterhorn | Commercial use allowed, offline storing allowed "to the best of our knowledge", no promise of service | Mapterhorn, plus the national sources it lists |
| Copernicus GLO-30, inside Mapterhorn | Free for the public. Full licence text not read | produced using Copernicus WorldDEM-30 © DLR e.V. 2010-2014 and © Airbus Defence and Space GmbH 2014-2018 provided under COPERNICUS by the European Union and ESA |
| CRU TS 4.09 | The page of the version says Open Government Licence. The overview page says Open Database License with share-alike. Settled in the climate child before the table ships | Climatic Research Unit, University of East Anglia |
| Town region polygons and traffic side | Town records the chosen source, terms and redistribution rights before shipping | record required credits with the table |
| Natural Earth, capitals and outline of the small map | Public domain. Names from Wikidata, CC0 | none needed |

(10011) The switch-on child checks the full OpenStreetMap, tile and height terms, including Copernicus and national credits, and records redistribution conditions and notices before any fallback set ships. The climate child owns its separate check.

User-Agent: product name and version, no contact address. The services receive the requested tile coordinates. Send no user identity, dashboard credentials or other user metadata.

## Constraints

- Under (319), count only triangles drawn per frame. Verify pan and tilt from the fixed eye, changing time of day and moving cloud shadows. Test position changes during sketch search only. Every child that draws names what is baked, what stays live, and what must be drawn again when the sun moves.

- Hand-made scenes stay pixel-identical, and the shared sky shader modules are not edited.
- Cosmetic feature: compatibility tier at most T1. It must not be able to crash the daemon or damage core stores (Owner (2518)).
- No `SharedArrayBuffer` and no change of page security headers.
- `scenery-authoring.md` and the browser and memory checks for `자동` are only on the art integration. The ground child brings over what still applies.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`)

## Main risks

1. Memory of the kept picture and of the shapes behind it, see the budget. Making a new sun position without the heavy shapes is a proposal that nobody has tried. The time per frame is solved on the desktop and unknown on the Mac.
2. A town prepared in seconds. Road heights are 9 to 30 times too slow today.
3. The look outside Korea. Round 1 shows the gap; whether the climate rules close it is open until round 2.
4. Memory while a place is made inside the app. Not measured. The kept picture is drawn at twice its width and height first.
5. Town memory: 55 to 172 MB today against 12.
6. Two free services without a promise to stay. Accepted by the Owner: the adapter is changed, or new places wait until the service is back.
7. The camera rule. Accepted pictures had cameras chosen by hand.
8. The land light in TypeScript. One worker is too slow. Three workers stayed under 5 s in one diagnostic run per place on the Mac; the acceptance on both computers is open. If it fails there, the child stops and reports, and Rust does not come back by itself.
9. Night, dusk and leaves in wind. No picture of them exists.

## Completion Criteria

- Done: a user can pick a land point anywhere. Check the defined missing-data outcomes outside coverage. Where covered, check a responsive sketch, soft replacement and cancellation. The finished place appears within the waiting limit of (314) on the Mac and on Windows; regional style and fixed-eye lighting checks pass, plants and water move, test things pass correctly in front of and behind the kept picture, the 12 random places and a second fresh draw were shown to the Owner and accepted; memory and frame time hold; credits are shown.
- Dropped: W1 or the memory check of the trees child shows that the accepted look cannot be reached within a limit the Owner accepts.
- Deferred: airports, harbours, mines and dams. Traffic, smoke and birds as content, (337)=a.


## Resolution (2026-12-28)

Dropped by Owner decision on 2026-12-28. Werkschaft stops its own real-earth landscape work. The research, code, test places, accepted pictures and open faults were handed over to another project of the Owner; its lead confirmed a checksum-equal copy of the whole package (1,324 files) at 22:38 KST.

Owner decisions (whiteboard topic `scenery-handover-game`):

- (394)=a, 21:17 KST: let waiting time give way instead of cities or free choice of place (any place on Earth, sketch first, final picture after a few minutes). Withdrawn five minutes later by (395).
- (395)=a, 21:22 KST: stop here and hand everything over. Only the pictures in hand and the code merge were finished. The app gets no function to pick a place. Scenery already in the app stays as it is.
- (396)=a, 21:31 KST: remove the landed Earth code that no screen uses. Done in `261228-chore-scenery-remove-unused-earth-code` (merge 5625fa109e). `agents-plugin-tool/frontend/earth-climate-v1/climate.csv` and `README.md` stay, because the notice shipped with v0.57.1 links to them.
- (397)=a, 21:31 KST: the older invented world stops as well and was handed over with the rest. It never entered the app. Its branches are kept, nothing is merged.

State at the stop:

- Final code: 5b6d02dc52 on local branch `scratch/real-earth`, never merged or pushed. Older engine line: 694cefbebe on `impl/santa-shawl-said/art-integration`.
- Proven: one city view was prepared and drawn from the handed-over package alone, in one start, in 9 min 54 s on a Linux PC with an RTX 5080 (map data fetched on a Mac).
- Not proven: all steps in one start on one machine, drawing from the package on a Mac, moving pictures, the memory limit on a Mac.
- Not settled: licence terms of some regional height sources and of the CRU climate table (its pages name different licences). Whoever ships a landscape from this work has to settle them first.
- Open faults are listed in the package, not here.
