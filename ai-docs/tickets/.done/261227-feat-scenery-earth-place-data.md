---
title: "지구 풍경: 고른 지점의 지도·높이를 받아 장소 파일로 만들기"
parent: 261227-epic-scenery-any-place-on-earth
related:
  261227-feat-scenery-earth-climate: starts after Phase 1 and adds the climate of the point
  261227-feat-scenery-earth-ground: first user of the height grid
  261227-research-scenery-earth-elements: holds the 12 test places and the facts about the tiles
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 156ed0747e6ac378
promoted: 2026-12-27
completed: 2026-12-27
---
# Earth scenery: place file of any point, and its tool

## Background

A user moves through sketches of terrain, water and roads. When the user stays, one checked place file with the map shapes and heights follows. Every later child reads the neutral form.

Round 1 of the test on 12 random places showed that public tiles alone are enough: all 12 drew without an error, with 26 to 60 counted requests (including cache hits) and 0.3 to 2.5 MB each (`point.mjs#L44-L45`). Terrain, roads, rivers and town size followed the data. The scratch code behind it is on `scratch/real-town` (`7d74e01fb4`), folder `agents-plugin-tool/frontend/scratch-terrain/real/`: `tiles.mjs`, `point.mjs`, `adapt.mjs`, `stream.mjs`. Port the method, not the files.

## Decisions

Numbers 10001 through 10018 refer to technical decisions shared with the epic.

- **Interface first.** The neutral form is written down and tested before the adapters. It holds: roads and railways with class, bridge or tunnel mark and layer; buildings with outline and height, or "height unknown"; water with a mark for `intermittent`; kinds of land; places with kind and name; heights as grids with their own "no data" value; the point, the reach, the date of the data and the credits.
- **Own names.** Only attribution text may name a source in the file. Consumers depend on no service, layer, tile identifier or foreign tag. Rejected: passing OpenStreetMap tags through, because every rule would then depend on one service.
- **Two adapters:** OpenFreeMap for shapes, Mapterhorn for heights. A made-up third adapter in the tests proves that nothing behind the interface knows a service.
- **The daemon fetches, the page reads.** The daemon can set the User-Agent and write the disk cache. The daemon part stays small: it takes a service id and tile numbers, never an address from the page, and returns the bytes. Addresses, zooms and limits stand in one table that both sides read. Decoding runs in a worker of the page. Rejected: fetching in the page, because the terms ask for a User-Agent that names the app; decoding in the daemon, because the page needs a worker for the scene anyway. This is a technical choice, made while the ticket was drafted.
- **(313) and (320), Owner.** A user move or turn can request its own sketch. Once the user stays, finish that look automatically. A new move cancels unfinished work. No fetching ahead, on daily changes or in the background.
- **No inquiry to the services and no own copy of the world** (Owner).
- **(10001) Place contract.** Under `agents-plugin-tool/frontend/src/scenery/earth/`, keep the checked, versioned place file independent of the delivery format. A point plus reach (eye position, near and far distances, bearing and half-angle) identifies the footprint. Support an initial all-round height read followed by a directed read within one look budget. Accept a supplied view for replay. Otherwise use the provisional eight headings in `point.mjs#L33-L36` outside the adapters. For provisional data tests without metadata, start 60 m above the point at 0° clockwise from north and try eight headings 45° apart. A user-supplied view always wins. Store the actual footprint. The epic's picker and camera child (11) owns the final camera and any matching plan and version change. Rejected: fetching the whole far circle at full detail, which changes the trial's request budget.
- **(10002) Endpoint.** Register `/api/scenery/place` beside `registerSceneryPackRoutes` in `agents-plugin-tool/internal/wsdashboard/daemon_http.go`. Keep the normal dashboard login guard. All network and write operations require POST and `TrustedWrite` (local peer and Host, matching Origin). Reject LAN writes even with a token and reject absent or foreign Origin before work. Rejected: GET with side effects.
- **(10003) Service table.** Keep one checked-in JSON table under `agents-plugin-tool/internal/wsdashboard/`, embedded by Go and read at build time by the frontend and by the tool. Go enforces its own copy. For shapes, resolve the fixed HTTPS `tiles.openfreemap.org/planet` metadata only on a pick that needs it. Accept only the expected versioned path and z/x/y placeholders on that exact host. For heights use the fixed HTTPS `tiles.mapterhorn.com` WebP path. Rejected: following arbitrary metadata URLs or redirects.
- **(10004) Search operations.** A daemon-issued handle keeps one search budget across looks and batches. POST `open` starts a search, `look` replaces the current generation, `batch` serves its bytes, `settle` starts completion, `confirm` publishes, `abort` cancels outstanding work and ends the search, `close` ends a finished search. Both release resources. Reject stale operations. Refuse a third independent `open` with 429 without displacing an existing search. Rejected: limits enforced by the page alone.
- **(10005) Offline cache.** Type 5 opaque plain file per completed pick under a private `scenery-place` directory in `d.dir` (performance.md, Storage Types). Store the bounded source bytes with version, footprint, retrieval time, credits and integrity check. The worker rebuilds the neutral file offline. Publish atomically only after the worker confirms a checked read. Rejected: independently evictable tiles that leave half a place, and accepting arbitrary files or paths from the page.
- **(10006) Compatibility.** T0 against `v0.56.2` for the additive route and isolated cache. Older clients never call the route. Older daemons ignore the files. A newer client treats an absent route as unavailable and leaves the previous scene intact. Reopen reuses intact entries. No change to durable stores, MCP or hello. Rejected: a shared schema migration for disposable data.
- **(10007) Tool.** Use a Node entry below `agents-plugin-tool/frontend/` outside browser entries. Inject a local tile reader for offline production of test and fallback files. Share the typed adapters and checks with the browser worker. Use lossless pixel decoding without colour conversion in the worker and an equivalent decoder in the tool (trial uses `dwebp`). Rejected: an independent downloader or a daemon dependency on an image executable.
- **(10012) Staged delivery.** A separately checked sketch contains coarse heights, water areas and lines and the connected road network. It can be used while detail is still pending. Keep coarse road lines that the trial drops (`tiles.mjs#L88`). Reject a partial sketch as a complete place file.
- **(10013) Replacement.** Allow two concurrent searches per daemon. A move increments the generation in the same slot, supersedes obsolete work and discards late results. No absolute search timeout. Expire an idle search after five minutes without work or input (working value). Signal expiry without silently resetting budgets. Rejected: a new pick slot or a 30 s search cutoff per move.
- **(10014) Search reuse.** Coalesce requests by service revision and canonical tile coordinates, including in-flight work shared across moves. Keep valid bytes and known misses throughout the search. Use at most 16 MB of hot tile bytes across all searches combined, with a bounded entry count. Spill the rest to private per-search staging as Type 5 opaque blobs. Delete staging on close, abort, idle expiry and daemon startup. Rejected: fetching a tile twice within a search, or retaining the entire download in RAM.
- **(10015) Publication.** Only the settled current generation can confirm, after complete validation. Save only its footprint and inputs. A sketch, stale completion or failed check never becomes a disk place. Temporary staging is invisible to readers.
- **(10016) Read access.** Authenticated GET and HEAD on `/api/scenery/place/{id}` read completed entries only, including for logged-in LAN viewers, like `scenery_pack_routes.go#L71-L90`. An opaque ID never selects a filesystem path. A miss or damaged entry triggers no fetch, write, repair or eviction.
- **(10018) Saved places.** Key by eye latitude and longitude rounded to six decimal degrees, wrapping longitude into [-180, 180) after rounding and normalizing signed zero. Exclude orientation and derived height. Each settled and confirmed position qualifies. A confirmed turn at that eye replaces its entry atomically. Rejected: adding a daily choice for each heading. Authenticated GET and HEAD on `/api/scenery/place` follow the same read rules for a bounded catalog. List opaque ID, point, view, completion time and mapped settlement evidence (`present` for a mapped village, hamlet, town, city or residential area in the near footprint, `unknown` otherwise) for the daily picker. Rebuild from bounded headers after restart without loading tile bodies.
- **(10017) Measurement.** Report seconds from movement to a usable sketch with cold and warm tiles separately from completion. Rejected: a sketch time gate before (314).

## Constraints

- Terms of OpenFreeMap (updated 2026-12-19): at most 3,000 tiles and 50 MB per download, at most 4 requests at a time, a User-Agent that names the app. Ours is product name and version, without a contact address. The same limits apply to Mapterhorn.
- Per search, enforce 3,000 upstream requests and 50 MB of wire data across both services and all looks. Count metadata, misses, parent attempts and aborted traffic. Limit a look to 60 requests including completion. Start with 12 of those for the sketch and tune that share from Phase 2 measurements within the hard caps.
- No rule may need what the tiles lack: lanes, road width, bridge structure, electrification, sport, storeys, leaf type, roof form.
- The cache on disk is disposable: unknown or damaged entries are ignored and fetched again on the next pick. It has an upper limit and touches no other store of the daemon.
- A failed or slow service never blocks other requests of the daemon. Keep unrelated requests responsive and record the peak during a pick against the epic's 200 MiB opening budget. (314) remains open and does not gate this ticket.
- In Go tests use causal barriers or `wstestutil.Wait*` for positive waits. Use fake time or `ShortTimeout*` up to 2 s for timeout paths, barriers or a justified `// testwait:allow-negative` for negative checks and `//go:build timing` for elapsed-time assertions. No new sleeps, ad hoc deadline loops or ratchet baselines. JS waits are condition-based.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`)

## Prior Art

- `tiles.mjs#L121-L130`, `point.mjs#L33-L36`: heights first, 6 km all round and three levels coarser to 45 km. Then a sector of ±44 degrees. Near shapes extend 4 km ahead and 1.3 km all round. Far shapes and heights extend 30 km ahead and 6 km all round. Near zoom starts at 14 and steps down to 13 for widths under 1.2 km. Far starts at 11 and steps down for widths under 9 km. These are trial values, without proof for every latitude.
- Sizes (measured tiles times their number): 28 requests, 1.7 MB in the countryside, 6.8 MB in Seoul.
- `stream.mjs` rejects flat tiles. `tiles.mjs#L123` substitutes a zero grid for absent coarse data. Neither shortcut distinguishes valid flat land, water and missing samples. Do not port them.
- `transportation` has one class for home streets and country lanes. The test told them apart by the houses beside them, by home land, or by more than 1,000 m of streets in 300 x 300 m. That number was tuned on Yeongwol alone.
- The trial treats 5 m as the provider filler and only logs the frequency distribution (`tiles.mjs#L63-L64` and `tiles.mjs#L116-L117`). Keep the filler check in the adapter. Frequency alone does not establish missing height.
- A river outline without a flow line of its own is still water: level surface, no current. The run stopped on this in Ashgabat and Tashkent before the rule existed.

## First-run handover

Temporary, machine-local, read-only inputs supplied by the lead under `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/handclaspregroupjailerfrown/real-earth/` (cleaned after idle days). Never hard-code this path in product code or tests. Do not download anything again.

- `world/tiles/` contains `map/`, `height/`, `planet.json` and `sizes.json` (596 files). The existing set covers the twelve, three capitals, Yeongwol, Donggang and Gwangalli.
- `dl-osm-town-yeongwol/town.json`, `dl-osm-yeongwol/water.json` and `dl-osm-yeongwol-land/land.json` are the raw comparison data.
- `world-test/out/world-12.json` and `world-test/out/world-capitals-3.json` give the points, cameras, sun and seeds. Both point lists are also in the scratch commit. Use `SOURCES.md` for source and credit details.
- Commit only a small cut-out and selected tiles (a few hundred KB total) beside their ODbL notice and map credits, with separate height credits. Generate synthetic edge and failure inputs. Tests must work after the directory disappears. Keep bulk replay and its output outside Git. If absent, report missing inputs for manual checks and request the existing copy from the lead.

## Prior Decisions

- cd2eca9fbd (2026-12-05, commit): "Keep the weather service injected through DaemonOptions so endpoint tests use fake providers and clocks. City-search enabled metadata stays in memory and never triggers an incidental weather fetch." — bearing: supports
- 261227-epic-scenery-any-place-on-earth (2026-12-27, Cross-Child Decisions): "(236)=a, (244)=a: real data with our own renderer. Shapes from OpenStreetMap, ground from the 30 m heights." — bearing: constrains
- 09c662b29b (2026-12-27, commit): "Replaces the epic of the invented world after Owner decision (236)=a: the user picks any land point, and the place is drawn from open map data and heights." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/frontend/src/scenery/earth/`, CLI, `agents-plugin-tool/internal/wsdashboard/`, fixtures |
| scope.surface | cross-module | worker, CLI, daemon HTTP and cache |
| scope.new_public_symbol | yes | GET, HEAD and POST `/api/scenery/place` and place export command |
| scope.new_type_contract | yes | sketch, checked place file, search operations, completed catalog and cache format |
| scope.test_surface | new-files | new TS and Go tests, offline tiles and fake service |
| complexity.reuse_points | confirmed | `scenery_pack_routes.go#L52-L68`, `access.go#L319-L334`, `companion_pack_fetch.go#L425-L483`, `scenery-worker-source.ts#L1-L6` |
| complexity.side_effect_risk | high | concurrent network and bounded disk writes with cancellation and eviction |
| risk.correctness | high | two formats, geometry joins, fallback and missing samples |
| risk.fit | high | first shared boundary for climate and ground, no neutral file in the trial |
| risk.test | high | offline real and synthetic data, worker and CLI parity, cancellation under load |
| risk.security_or_contract | high | authenticated outbound fetch, untrusted bytes, cache isolation and compatibility |

## Phases

### Phase 1: Neutral form and reader

Define and test the typed module and checks first. Then build both adapters and the reader against injected bytes. Defer the daemon, cache and tool to Phase 2.

- Deliver the sketch before waiting for full inputs. Tag both stages with the look generation and footprint. Keep the same grid and geometry conventions. Distinguish genuine sparse coverage from absent or invalid data. A turn beyond baked detail can request another sketch at the same eye. The picker owns settling and actual pan range.
- Specify coordinate order and units, grid origin, spacing, dimensions, valid samples and sampling across edges, polygon holes, line connectivity, point locations and optional fields. Preserve road and rail classes and grade separation, near buildings with optional mapped colour and height, river lines and water outlines including sea and intermittent water, place kind and available name. Distinguish mapped sand, rock, ice, wetland, wood, grass, farmland, orchard, residential, commercial and industrial areas from unmapped land. Record source dates where known and retrieval time separately. Do not infer climate, street use, house type or rail electrification.
- Bound input lengths, geometry counts, coordinates, decoded pixels and output allocations before use. Reject malformed encodings and unsupported versions. Support worker decoding off the UI thread (`frontend/build.mjs#L149-L161`).
- Join roads, rivers and outlines that are cut at tile edges. Remove the double strip where tiles overlap.
- Heights work for any point: south, west, across the date line, below sea level, over tile edges.
- An almost empty map is a valid answer. A missing height tile uses the next coarser one; if none is left, the read fails with a message. Missing heights are never 0.
- The length of a degree follows the latitude. Wrap longitude only at the request boundary. Check coverage before enumeration. Outside the Mercator grid, return missing coverage without shifting the point, inventing terrain or issuing invalid requests.
- Sea is known from the map outline, not from height 0.

Verification, with tiles stored as fixtures and no network:

- Hold detail behind a barrier. Check that the sketch alone provides valid heights, water and connected roads, that corrupt or missing required data cannot pass as empty, and that full results match a direct read. Supersede a look during decoding and discard its late result.
- Compare a Yeongwol cut-out with raw roads across at least one tile edge. Assert no artificial breaks, double strips, lost holes or false junctions between levels. Run the town-wide overlay by hand and record the outcome in the Result. Separate upstream omissions from join errors.
- Exercise the 12 test coordinates, the date line, negative and zero land heights, valid flat land, polar coverage and its limit, sea, sparse land and missing heights with and without parent coverage. Use synthetic fixtures beyond the cut-out. Check each feature family, including mapped ice at the Greenland test point (w10), unnamed points, unknown building height, railway bridges and intermittent water.
- One tile missing, one answer cut short, one answer that is no tile.
- The made-up third adapter gives the same neutral form. Check determinism of the provisional bearing and replay of a stored eye and sector.
- Search rule and consumer code for provider, layer and foreign tag dependencies, excluding attribution and the adapters. Run the new colocated `.test.ts` files and `npm run verify` and `npm run build` in `agents-plugin-tool/frontend/`.

### Result (b3e266661a) - 2026-12-27

The checked version 1 file stores the point, actual eye and reach, metres east and north, connected graded roads, rail and water lines, outlines with holes, land, buildings, named or unnamed places, height grids, dates and credits. A sketch owns its sample planes and can transfer them while completion waits. The reader accepts injected tile sources and adapters. No rule or consumer references a provider tag or layer in the production source search outside the adapters. The worker pixel path matched dwebp on 786,432 samples of three images in a headless decoding check.

The planner checks the Mercator extent before any request and wraps longitude only for requests. For a new point it tries eight headings at 60 m above the ground. A supplied camera wins. The repair saves one request per distinct parent of the 45 km height apron, or one when the full reserve would cost near detail. At 59° N, 4.7° E looking west the original 60 requests now cost 58. With two missing apron tiles the reader uses each of their different z7 parents once.

- Keep the inner 1,300 m at z14 until a z14 tile is narrower than 650 m (about 74.6° in either hemisphere). Coalesce outer siblings to z13 first, then make the far rings coarser. At higher latitudes the near map starts at z13. Near detail never falls below z13. Grise Fiord now gets z13 near and z9 far. At extreme latitudes a new pick may shorten its near sector toward the inner circle after up to three far zoom steps, and records the actual distance. Supplied views retain their distances or fail before fetching. They may use a coarser far map as a last resort.
- The initial 0–70° sweep in 0.25° steps over eight longitudes and eight headings found 1/2/3/4 distinct parents in 5,168/9,136/320/3,360 looks. The repaired planner fit all 17,984 looks with full reserve and inner z14, at most 59 requests planned. The southern mirror gave the same counts. Of those looks 1,007 mixed near zooms and 317 lowered the far zoom. The wider sweep through 84.6° first shortened the default near distance at about 80.4°, down to 1,700 m in the shortest case. The 45 km apron can reach the map edge before the eye does.
- w12 at ±44° would take 61 requests with all near tiles at z14. The final 57 comprise metadata, 14 z14 and 2 z13 near map tiles, 17 z11 far map tiles and 17 z11 plus 6 z8 heights. The stored narrower view remains 57 with 20 near z14. All 20 z14 and 8 z13 near inputs were verified empty. An empty tile at one zoom gives no evidence about finer features.
- Comparing the 1,300 m discs around the tile centres informed the inner ring rule. Neither disc contained track-class roads.

| Disc | Buildings z14 → z13 | Under 200 m² | Paths | Small water |
|---|---:|---:|---:|---|
| Yeongwol 13/7019/3183 | 62 → 15 | 4 → 0 | 3.94 → 0.25 km | 344 → 343 m of streams |
| Tashkent 13/5672/3062 | 2,723 → 457 | 1,456 → 0 | 439 → 0 m | 5 → 1 areas under a hectare |

**Yeongwol overlay.** From the checkout root with `S` the first-run scratch directory and `E=agents-plugin-tool/frontend/src/scenery/earth`, ran `node "$S/earth-tests/overlay.mjs" "$S/real-earth" "$PWD/$E" --list` against the 20 December map and 27 December survey. The join lost 0 km. Upstream lacked 0 of 232.74 km at z14 and 108.13 of 351.75 km at z11. All 145 seam crossings with both sides mapped connected, as did 1,980 of 1,983 junctions (three missing arms). All 75 grade crossings stayed separate, 23 islands stayed dry, 76,000 water probes agreed and 107 buildings survived once each. The tightened rail alignment check uses 1 m. Exactly doubled stretches fell to zero for roads and z14 rail in this survey. The lead accepted 337 m of ambiguous z11 rail among about 165 km at Yeongwol, and 444 m of rail and 1,023 m of roads across zooms at Gwangalli. Keep both connections pending a follow-up survey on detailed terrain.

**Offline hand replay.** `node "$S/earth-wide.mjs" all` ran a fresh Node process per view, with dwebp and no network. Times include local reads, decoding, both joins and checks. Bytes count the local files including planet metadata. The extra 25 responses supplied by the lead had no wire-size log. The original Gwangalli apron lacked three z8 tiles and their parents. Its sketch survived and completion reported missing heights. All 18 completed after the archive additions. w01, w10–w15, Donggang (f1t) and Gwangalli (gwsea) used ±44°, 4/30 km directed reach and 1.3/6 km all round. Others used the stored test coverage of ±41°, 3.98/29.6 km and 1.29/6 km. The three capitals w13–w15 finished within 1 s. Peak process memory still exceeds the 200 MiB opening target on w15. (314) stays open.

| View | Sketch requests | Sketch s | Total requests | Local bytes | Unmeasured wire replies | Total s | Sketch + final joins s | Peak MiB (+ over idle) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| w01 | 9 | 0.073 | 28 | 668350 | 2 | 0.137 | 0.002 + 0.006 | 115 (+28) |
| w02 | 9 | 0.059 | 37 | 1135666 | 0 | 0.198 | 0.011 + 0.012 | 136 (+49) |
| w03 | 9 | 0.068 | 29 | 790717 | 0 | 0.147 | 0.012 + 0.009 | 127 (+41) |
| w04 | 9 | 0.066 | 29 | 1015697 | 0 | 0.171 | 0.015 + 0.016 | 143 (+56) |
| w05 | 9 | 0.071 | 46 | 1001449 | 0 | 0.224 | 0.017 + 0.024 | 152 (+66) |
| w06 | 9 | 0.072 | 33 | 2649291 | 0 | 0.320 | 0.022 + 0.118 | 287 (+199) |
| w07 | 7 | 0.065 | 37 | 1787021 | 0 | 0.246 | 0.012 + 0.017 | 142 (+56) |
| w08 | 5 | 0.027 | 25 | 298631 | 0 | 0.096 | 0.001 + 0.004 | 109 (+22) |
| w09 | 5 | 0.041 | 27 | 1656065 | 0 | 0.143 | 0.011 + 0.015 | 121 (+34) |
| w10 | 5 | 0.027 | 52 | 277904 | 3 | 0.116 | 0.003 + 0.003 | 116 (+31) |
| w11 | 7 | 0.090 | 30 | 1872200 | 1 | 0.233 | 0.032 + 0.059 | 145 (+60) |
| w12 | 9 | 0.047 | 57 | 1204070 | 6 | 0.328 | 0.003 + 0.001 | 134 (+47) |
| w13 | 7 | 0.133 | 34 | 2342281 | 1 | 0.840 | 0.076 + 0.334 | 273 (+186) |
| w14 | 9 | 0.115 | 29 | 1190313 | 1 | 0.344 | 0.038 + 0.103 | 216 (+130) |
| w15 | 5 | 0.176 | 37 | 3676816 | 1 | 0.895 | 0.099 + 0.507 | 292 (+204) |
| f1t | 5 | 0.140 | 27 | 1550558 | 1 | 0.368 | 0.055 + 0.083 | 154 (+67) |
| ywtownt | 9 | 0.164 | 28 | 1874092 | 0 | 0.517 | 0.057 + 0.241 | 171 (+81) |
| gwsea | 7 | 0.236 | 36 | 2242440 | 3 | 0.910 | 0.112 + 0.391 | 232 (+144) |

A second comparison alternated `node "$S/earth-wide.mjs" <id>` and `node "$S/earth-narrow.mjs" <id>` three times. Paired medians in ms, three fresh processes per view and sector, total (final join) ±44° vs ±41°. w13 374 (150) vs 327 (143), w14 226 (88) vs 215 (78), w15 461 (206) vs 444 (215), gwsea 370 (172) vs 393 (178). w13 gained 6,931 buildings. Most of the original increase tracks host load. Load rose from 8.11 to 21.45 on 16 cores and the second w15 took 2,143/2,495 ms at wide/narrow, second gwsea 1,378/458 ms. All 36 sketch and final joins matched on repeat across the 18 views.

On a separate w15 run, RSS peaked at 315 MiB, 227 MiB above idle. With forced collections for diagnosis the increase fell to 189 MiB. The live grids added about 13 MiB, reader and map data 18.6 MiB and joined shapes 15.3 MiB. Building joins alone left about 43.6 MiB reclaimable. Reusing temporary storage is a follow-up. The largest unprocessed batch held 741,394 bytes.

**Verification and review.** The neutral types and checks landed in 3d0a83dddc and 114e18e7f3. The service table, decoders, geometry, reader and replay checks followed in 8819db3b72, 090f1bb46c, f048b7fa00, bef0e328c0 and a15302d0f6. The parallel-track and latitude repairs landed in 7846f3d638 and b3e266661a. In `agents-plugin-tool/frontend`, `node --test src/scenery/earth/*.test.ts` passed 102/102. `npm run verify` passed typechecks, 5,708/5,711 TypeScript, 2,717/2,720 dashboard, 57/57 whiteboard, 1/1 filtered and the Go frontend contract. Five opt-in Chromium checks and one delayed SSE check skipped. `npm run build` produced 106 bundles. No warnings.

Full review of b2f2a7c580..7846f3d638 and the planner repair cdd68c0ae7..b3e266661a closed the near zoom finding. One Important finding carries into Phase 2 with the lead's agreement. At 59.1943° N, 79.2917° E facing east, a synthetic gap starting at 8/183/75 with three more missing ancestors consumed the last three of 60 requests and blocked completion. The follow-up will distinguish missing apron coverage from a gap inside the required view. No height will be invented.

### Phase 2: Fetch, keep, and the tool

After Phase 1, connect the worker and tool to the same reader. Build the guarded daemon and cache.

- Strict bounded requests (16 KiB). Validate the full batch before work, including the allowlisted service, integer zoom within its table range and integer x and y in [0, 2^z). Reject extra fields including addresses, headers and file paths. Use fixed HTTPS destinations, guarded connections (`wsnetguard.RefuseLocal`), no redirects or forwarded credentials. Return bytes or bounded errors with private, no-store and nosniff headers.
- At most four upstream requests across all searches. Reserve requests and bytes before parallel dispatch and account for actual use without resetting on movement. At most 10 s per request. Share 20 s of fetch time across sketch and completion, starting at `look` admission and including queues, metadata and fallbacks. Pause only while the sketch is complete and idle awaiting `settle`. Resume the remaining budget at `settle`. Cancel obsolete work on movement, disconnect, abort or deadline. No retry loop. Report exhaustion explicitly and keep the last usable result.
- Bound reads without trusting Content-Length. Reject overflow before decoding or storing. Start with 64 KiB for metadata, 2 MiB per tile on the wire and 8 MiB expanded. Bound in-flight bytes, decoded allocations and queues. Observed maxima on disk were 248,714 bytes for maps and 266,224 for heights. Plan zoom within the remaining budget before dispatch. Report missing coverage if no supported plan fits.
- Keep per-search staging bounded by the search limits. Count all disk bytes including staging and partial writes in the disk cap below. Track counters and eviction order incrementally (performance.md Rule 9). Reuse hot bytes without disk reads. Recheck generation at atomic publication.
- Keep valid picks offline until eviction. Bound disk use to 200 MB and 128 entries (working limits), oldest completed first. Account for partial writes, contain paths and reject symlinks. Load on demand, avoid unchanged writes, bound RAM separately and reclaim incomplete files. No network for cache hits or offline reads. Only a new explicit pick can replace a bad entry.
- A small command line tool runs the same adapters: point in, place file out. It can generate the shipped set (three places, about 2 to 5 MB together, guess) and the files of the test places from existing local inputs. Exercise export on the three capitals as sample input. The number and identity of places to distribute remain outside this tool's acceptance criteria. Keep credits in each export. Switch-on owns the redistribution check before any set ships (epic (10011)).
- It reports requests, bytes and seconds of fetch and of reading.

Verification:

- A fake server checks parallel requests, User-Agent, request limit, cancel, slow answer, refusal and a broken answer. No test contacts a real service.
- A second open of a place makes no request. With the network off, known places open and a new one gives a clear message.
- A damaged cache entry is ignored; the size limit removes the oldest place.
- Through the real mux with isolated test credentials (`TestSceneryPackHTTP`), cover success and refusals for login, LAN, Origin, method, unknown service, extra fields, invalid numbers, redirects and foreign templates. Assert no outbound work on rejected input. Exercise chunked and inflated overflow, truncated data, cancellation, idle expiry, the two-search limit, per-look deadlines, parent budgets, unrelated daemon traffic, failed writes, restart, path isolation and both eviction limits.
- With two occupied searches, move repeatedly in one past 30 s of simulated time. Verify in-flight sharing, no duplicate tile requests after RAM spill, cumulative limits across moves, cancellation before publish, automatic completion after settling and staging cleanup including restart. Check the catalog across restart, same-eye replacement and interrupted turns. Verify authenticated LAN list, reads and HEAD, unauthenticated refusal, LAN write refusal and zero side effects on hits or misses.
- Check T0 in both directions and on reopen against `release-compatibility.md`. Record source and test anchors in the Result and the scenario sheet. Run targeted Go tests in `./internal/wsdashboard` with anchored `-run` and `-race` for shared state, plus `TestWindowsTestStaticGuards` in `./internal/wstestutil`. Check worker and CLI outputs for the same inputs and rerun the frontend gates.
- Replay the 12 places, three capitals, Donggang, Yeongwol and Gwangalli by hand from existing data. Put commands, requests, bytes, local read and join times and peak memory in the Result. Measure cold and warm move-to-sketch seconds and request counts, peak retained tile bytes, spill and cleanup. Record the sketch request allowance used. Label offline replay separately from live fetch time. Target for reading and joining is 1 s, judged on the capitals.

Not in this ticket: the climate table, the pick on the map, the messages on the screen, any drawing.

### Result (34ab2997dc) - 2026-12-27

**Delivered.** The dashboard reads one look in a worker, publishes a checked sketch and waits for `settle`. Movement supersedes earlier generations in the same search. A completed, checked look can replace an entry at the same eye. Reopening uses the recorded view, credits and local tiles. Errors leave the last usable result with the caller. The worker code ships inside the gallery bundle. Importing it starts no search. The map picker, rendering and messages belong to later tickets.

- `be1ad69575`, `cdd68c0ae7`, `068fb35fa8`, `a0bc4a2b9f` and `e1c13f7d0c` added the private Go contracts, fixed-destination fetcher, bounded staging and cache, search coordinator and authenticated routes. `be464b459b` checks the 50 MB limit again over the actual saved bodies, including shared tiles. An over-limit save returns 413 before eviction or replacement.
- `0024d535ec`, `febd76fc1b` and `de9f0bd99d` close the deep height gap from Phase 1 review. At 59.1943° N, 79.2917° E facing east the 57-request plan plus three missing ancestors now completes within 60. A missing tile can borrow from at most three levels up. Gaps outside the view need no invented height. Completion checks every part of the near and far view across available levels. A gap inside the view still fails when no grid covers it. At the outside edge only, when the apron is missing, at most one sample may take the nearest valid edge height. The Yeongwol test covers a 3 m gap without asking for another tile. Planner padding would have added a request. On the 18 footprints the coverage check alone with synthetic full grids took at most 0.6 ms median, and without the apron at most 4.6 ms. Artificial stripes of missing samples took 14–26 ms.
- `1b727c0b73`, `73d7cfbfd6` and `828f83f58e` added the bounded transport, worker, settlement evidence, client and offline Node export. The CLI uses local `dwebp`, refuses to replace a file and never downloads inputs. The worker uses the browser lossless decoder. Both use the same adapters, reader and checks.

**Compatibility.** T0 versus `v0.56.2`, recorded in scenario 130 (`56419c9ccf`). The old frontend and daemon have no references to the additive route or cache. The old daemon's terminal mux at `daemon_http.go:175` calls `handleIndex` in `page_routes.go:19–22`, returning 404. See `search.test.ts` and `transport.test.ts` for unavailable status without clearing the prior result. `TestSceneryPlaceHTTPPublishes`, `TestSceneryPlaceHTTPAccess`, `TestSceneryPlaceHTTPStorage`, `TestSceneryPlaceHTTPLifecycle`, `TestSceneryPlaceCacheInterrupted` and `TestSceneryPlaceCacheDamage` cover the new mux, read permissions, restart, staging cleanup and on-demand checks. No durable schema, MCP or hello change.

**Offline replay.** `S` is the temporary first-run directory and `D=$S/earth-p2`. The 18 views use the same reach and ids as the Phase 1 table. All inputs stayed local. No live latency was measured. No bulk output is part of this commit.

- From `agents-plugin-tool/frontend`, for each id run `node earth-place.ts --tiles "$S/real-earth/world/tiles" --look "$D/$id.json" --out "$OUT/$id.place" --retrieved 2026-12-27T04:00:00.000Z --date 2026-12-20 --empty "$D/verified-empty.txt"`. The last file identifies the eight additional confirmed empty maps. `node "$D/run-cli.mjs" earth-place.ts` used a fresh process per view and a temporary module hook to time both joins. A stalled Gwangalli run left Node and dwebp waiting on pipes for over 335 s. `34ab2997dc` switched to asynchronous input and output with a hard 10 s limit per tile. The exact cause is unproven. All 18 then exported successfully in one run.
- From `agents-plugin-tool` with `EARTH_MEASURE=$D`, `NODE_PATH` pointing to Playwright and its browser cache set, ran `go test -count=1 -v -overlay="$D/compare.json" -run '^TestEarthOfflineMeasurement$' ./internal/wsdashboard` and the equivalent with `fresh.json`. Temporary overlays used the production mux, an isolated auth fixture, a file-backed transport, recompressed maps, the built gallery worker and GPU-disabled headless Chromium. Fresh runs opened a browser and search per look, with no encoding. The shared run moved twice per view for cold and warm sketches, then settled another look. `node "$D/compare.mjs"` checked the exports. All heights, counts, ordering, shapes and joins matched. Fifteen files matched byte for byte, including all three capitals. Only grid origins and spacing differed on w05, w12 and Yeongwol by at most 1.34 × 10⁻⁹ m.
- Requests below count sketch/total including metadata for each cold look. Warm moves needed zero new tile or metadata requests. Local bytes include expanded maps. CLI times in ms cover local I/O, joins for sketch+place, and the whole read through validation before export. CLI peak is whole-process RSS through export in MiB. Worker times in ms are cold move to sketch, warm move to sketch and cold move to complete. Renderer Δ is RSS growth in MiB from ready worker to holding sketch and complete place before close, sampled at completion.

| View | Requests | Local B | I/O | Joins | Read | CLI peak | Worker ms | Renderer Δ | Export B |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| w01 | 9/28 | 668350 | 1 | 2+6 | 110 | 127 | 37/26/84 | 55.4 | 9471844 |
| w02 | 9/37 | 1135666 | 2 | 11+13 | 159 | 142 | 40/27/110 | 88.5 | 14776724 |
| w03 | 9/29 | 790717 | 2 | 10+12 | 134 | 136 | 40/24/89 | 78.5 | 12787712 |
| w04 | 9/29 | 1015697 | 2 | 16+20 | 170 | 143 | 44/25/143 | 79.2 | 12784404 |
| w05 | 9/46 | 1001449 | 2 | 17+24 | 209 | 171 | 45/25/133 | 104.0 | 18268044 |
| w06 | 9/33 | 2649291 | 2 | 23+113 | 319 | 392 | 49/27/263 | 239.3 | 23451060 |
| w07 | 7/37 | 1787021 | 2 | 6+16 | 179 | 155 | 33/20/118 | 95.8 | 14895600 |
| w08 | 5/25 | 298631 | 1 | 1+4 | 82 | 125 | 19/11/63 | 48.9 | 9444840 |
| w09 | 5/27 | 1656065 | 1 | 10+16 | 136 | 134 | 31/15/106 | 74.3 | 10629460 |
| w10 | 5/52 | 277904 | 2 | 2+2 | 105 | 129 | 20/11/77 | 58.9 | 12585416 |
| w11 | 7/30 | 1872200 | 2 | 20+63 | 198 | 156 | 48/27/157 | 102.0 | 11331104 |
| w12 | 9/57 | 1204070 | 2 | 2+1 | 207 | 163 | 30/22/131 | 62.3 | 24128912 |
| w13 | 7/34 | 2342281 | 2 | 59+166 | 376 | 321 | 60/32/272 | 193.0 | 19017632 |
| w14 | 9/29 | 1190313 | 2 | 30+94 | 243 | 249 | 55/32/187 | 131.3 | 14552144 |
| w15 | 5/37 | 3676816 | 3 | 74+239 | 500 | 385 | 70/33/340 | 201.4 | 21253856 |
| f1t | 5/27 | 1550558 | 2 | 28+66 | 196 | 162 | 46/21/146 | 105.3 | 9663780 |
| ywtownt | 9/28 | 1874092 | 2 | 42+83 | 237 | 182 | 68/37/169 | 115.7 | 11190876 |
| gwsea | 7/36 | 2242440 | 2 | 67+205 | 439 | 302 | 76/39/293 | 180.7 | 19394356 |

The three capital reads with joins took 0.376, 0.243 and 0.500 s, all under 1 s. First sketches used 5–9 of 12 requests. At least three slots remained for missing heights. Fresh runs counted 621 requests and 27,233,561 local bytes, equivalent to 23,892,573 bytes with the fixture compression. Cold sketches took 0.019–0.076 s and warm sketches 0.011–0.039 s. The service limits stayed unchanged.

One shared search across 18 views used 594 fixture requests and 22,941,741 wire bytes. Peak retained hot bytes were 15,999,921 of 16,000,000. Staging reached 7,039,443 bytes in 210 files. Closing left zero hot and staged bytes, zero staging files and 18 saved entries totalling 24,007,087 bytes. Test daemon RSS high water rose from 59,539,456 to 105,889,792 bytes including the fixture. The three capital reopens took 0.242, 0.132 and 0.267 s using six local GETs and zero POSTs or upstream calls. Reopen checks matched after restoring the input generation and JSON key order of the view.

**Open measurements.** (314) remains open. The largest observed fresh renderer increase was 239.3 MiB at w06 and Tashkent reached 201.4 MiB against the 200 MiB target. The consecutive export and hash comparison additionally held encoding buffers. At Tashkent, `node "$D/parts.mjs" w15` from the checkout root measured reader RSS of 91.5 → 322.4 MiB. With `node --expose-gc` and collections at join boundaries solely for the diagnosis, RSS was 89.8 → 268.6 MiB. Before the final join, the 36.6 MiB of live heap and buffers above idle comprised 13 MiB of heights, 19.8 MiB of heap and 3.8 MiB of other buffers. The join added 15.9 MiB of live heap while inputs remained. The building pass left 46.4 MiB reclaimable. After collection at completion 33.0 MiB of heap and buffers remained above idle. Largest batch 659,242 bytes.

The three capital files total 54,823,632 bytes including 36,700,160 of heights, 18,123,424 of JSON and 48 of headers. Default Node gzip per file gave 3,596,890, 2,364,015 and 4,316,640 bytes, 10,277,545 combined. Compressing parts separately put heights at 5,124,093 and JSON at 5,151,653 bytes. The 2–5 MB guess for three shipped files remains unmet. Choosing a fallback set and checking redistribution belong to switch-on.

**Verification.** In `agents-plugin-tool/frontend`, `node --test src/scenery/earth/*.test.ts` passed 167/167. `npm run verify` passed typechecks, 5,773/5,776 TypeScript, 2,717/2,720 dashboard, 57/57 whiteboard, 1/1 filtered and the Go frontend contract. Five opt-in Chromium checks and one delayed SSE check skipped. `npm run build` produced 106 bundles. In `agents-plugin-tool`, `go test -count=1 -race -v -run '^(TestSceneryPlace.*|TestSceneryPackHTTP|TestHolderStartupRollbackClosesResources|TestDaemonClose.*)$' ./internal/wsdashboard` passed 67 top-level tests (183 including subtests). `go test -count=1 -v -run '^(TestWindowsTestStaticGuards|TestTestwaitRatchet)$' ./internal/wstestutil` passed both guards. `go vet ./internal/wsdashboard` and `git diff --check` passed. Zero diagnostic warnings. The 33 frontend log hits for warning were all names of passing tests.

**Review.** Full review with independent large correctness, fit, test and performance reviewers covered `7846f3d638..34ab2997dc`, including the seam with Phase 1. All four recorded clean receipts. Correctness confirmed closure of the deep height gap. No Critical or Important findings remain. The next scenario number now follows row 130. Minor follow-ups include handling a damaged shared spill from its second copy, eliminating duplicate helpers and repeated fallback work, measuring catalog and Windows rename costs, and moving the worker code out of the gallery bundle if needed. The mux-to-worker and CLI comparison ran manually. The automated tests do not prove a stalled decoder is killed at the deadline.
