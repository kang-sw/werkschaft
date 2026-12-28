---
title: "지구 풍경: 기후 표, 실제 날짜의 계절, 지도에 없는 땅의 모습"
parent: 261227-epic-scenery-any-place-on-earth
blocked-by:
  - 261227-feat-scenery-earth-place-data#phase1
related:
  261227-feat-scenery-earth-ground: its Phase 3 is the first user of the ground kinds and colours
  261227-research-scenery-earth-elements: holds the test places, their climate values and the results of round 1
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 0dbb3666a2cf1555
sage-review-design-reviewed: 0dbb3666a2cf1555
promoted: 2026-12-27
dropped: 2026-12-28
---
# Earth scenery: climate table, season by the real date, and cover of unmapped land

## Background

Climate decides what every other land child draws. In round 1 of the test on 12 random places it was by far the largest gap:

- Korean winter season and plants: wrong in 12 of 12.
- Fields where the map has none: 11 of 12, in seven places 77 to 91 % of all land.
- Forest by the steepness rule on bare dry mountains (w07, w09). A mapped glacier that is never read (w10).

This ticket gives one module of pure functions. Climate, date, height, slope and map go in; season, plants, ground kind and colours come out. It draws nothing itself.

**Owner (326)=a, 2026-12-27.** Run Phases 1 and 2 now. Leave Phase 3 open until the Owner has seen W1 round 2. Other tickets may use the provisional results under epic decision (10009).

## Decisions

- **Own table, two values** (310)=a. 12 monthly mean temperatures and 12 monthly rain sums per land cell, from CRU TS 4.09. Rejected: a ready map of climate classes, because a class does not say whether there is snow or leaves today, and (306) asks for the season by the real date. The class is calculated from the values.
- **Grid of 0.5 degrees.** Measured on the ten years 2011 to 2020:

| Grid | Land cells | In memory | Shipped, brotli |
|---|---|---|---|
| 0.5 degrees | 67,420 | 1.65 MB | 0.45 MB with differences between neighbours, 0.73 MB without |
| 1 degree | 18,316 | 0.45 MB | 0.15 MB |

  These estimates cover the 24 climate values and land mask only. Measure the final file again with cell heights. The extra 0.3 MB buys half the distance to the nearest cell, which counts at coasts and in mountains.
- **Values, not classes, drive the picture,** so that no border between climates shows. The ten groups below are only names and centres of the table. Rules must not switch hard at one value.
- **Map first.** Mapped sand, rock, ice, wetland, farmland, orchard, wood and dry water beat the rules here. Town honours mapped building colours before its regional defaults.
- **One owner per value (318)=a.** Climate supplies snow and ice conditions for buildings. Town resolves the region and owns the shared style table for preparation and drawing. It alone chooses building colours, roof forms, storeys, yard and roof objects, road paint and traffic side.
- **Unmapped land is not farmland by default.** It gets the ground of its climate. Rejected: the present rule "flat and low is field, steep is wood".
- Fields and paddies receive eligibility only. Plot sizing, layout, seeded selection and appearance belong to the fields child.
- (10019) Blend neighbouring group shares and colours across transition bands in the value table. Keep exact class and map flags for explanations. Use the trial ramp widths where present. For other transitions the implementer chooses provisional widths around the given cutoffs and records them in the value table for W1 round 2. Rejected: changing the whole palette when a class label changes, which would expose the boundary.
- (10020) Return all shares, including the four entries in groups 5 and 9. The drawing consumer limits the picture to three kinds per place and normalizes the retained weights to sum to one. Rejected: discarding the fourth share before blending, which would lose its contribution.
- (10021) Start with monthly means across valid cells in each latitude row, interpolated between rows and clamped to the nearest populated row outside the range. Apply the same height adjustment from the row mean height. Rejected: hard latitude bands, which create steps at their edges.
- (10022) Test w01–w15 on 27 January, April, July and December 2026 UTC in both phases. Use independently computed monthly and seasonal expectations from the local inputs, allowing for the recorded byte quantization. These dates cover opposite seasons and the Korean trial date (`point.mjs#L33-L33`). Rejected: four dates in one season, which miss the hemisphere check.

- (10023) Prefer a separate embedded binary under `agents-plugin-tool/internal/wsdashboard/` served as a named static asset through the existing guarded `/s/` handler (`page_routes.go#L355-L360`). Load it on demand from scenery. Rejected: inlining in the gallery bundle or using `generatedAsset` for binary bytes (`generated_assets.go#L48-L51` accepts only modules). T0 for an additive private asset, with no change to the place file or protocol. Older clients ignore it.
- (10024) Report the source of the climate values separately from the map or rule reason. Reject a missing, damaged or unsupported table with an explicit unavailable result. Rejected: substituting a latitude estimate for broken data, which would hide a failed load.
- (10025) Season, snow line and base land and water colours need only point, height and date, so the sketch and complete place agree at equal inputs. Apply local cover and mapped overrides with the complete place. Rejected: delaying the base palette until detail arrives, which would change the sketch colours on completion.
- (10026) In December preserve the accepted Korean winter values even if a trial class changes. Use a general climate rule without a place exception. If the CRU class differs, derive winter conditions from the continuous temperature, moisture and snow values. Record the resulting rule and test it on matching synthetic climates at unrelated coordinates. The reference has snow line 3500 m, green line 1800 m, the original winter palette retained by group 3, bare deciduous trees and dry grass (`a7b6ea8d9a:agents-plugin-tool/frontend/scratch-terrain/real/views.json#L21-L43`, `3923e3dbfe:real/point.mjs#L49-L50` relative to scratch-terrain). The trial applies 3500 m to group 3 below 25 mm snow water. For continuity, weight that adjustment by climate values across classes and blend smoothly from the winter reference at 14 mm or less to the raw line at 25 mm. The Donggang trial at 14 mm returned 649 m before adjustment (`real-earth/world/point*.log`, f1t). Rejected: assigning the baseline solely by class, since the accepted views do not specify a climate class.
- (10027) Use small synthetic shapes in committed tests. For the hand check replay actual places offline with the `node earth-place.ts` command in the Phase 2 Result of `261227-feat-scenery-earth-place-data`. From the shared scratchpad root use `real-earth/world/tiles`, `earth-p2/verified-empty.txt` and `earth-p2/<id>.json` for w01–w15, f1t, ywtownt and gwsea. Compare Korean climate values against the reference coordinates in `views.json` separately from replaying those views. Rejected: checking in full place exports, which add megabytes per view.

- (10028) For the southern ice fallback use a separate provisional curve. Start with a sea-level warmest month of −2 °C at 60° S declining linearly to −20 °C at the pole, then apply the height correction. Derive the other months by retaining the monthly departures from the warmest month in the southernmost populated row. Keep these estimates in the value table. Rejected: extending a mild row temperature onto permanent ice.

## Constraints

- The saved CRU TS 4.09 version page (`cru_ts_4.09.html#L50-L64`, Open Government Licence, credit to the Climatic Research Unit, University of East Anglia, and Met Office) and overview (`hrg.html#L826-L842`, Open Database License with share-alike) disagree. Record both sources and check the terms before shipping. While the conflict remains, treat the table as share-alike and ship it as its own file with notice and link. Before shipping, check redistribution of the Mapterhorn and Copernicus height column together with the share-alike table, including any applicable source-specific terms. Record the evidence and flag any unresolved conflict to the lead before distribution. Include the height credit from `services.height.credit` in `tiles.ts`.
- The shipped table including height and indexing is at most 0.6 MB. Load it only with scenery. Keep the dashboard start page free of its bytes and loading work. No runtime request to a data provider.
- No drawing, GPU work or Rust. The integration lead supplies the pictures for W1 round 2. This ticket checks data. Preserve the epic's cosmetic compatibility ceiling of T1 and the existing place format.
- No place name and no number for one place. The one rule by position, the box for paddies, is named as such.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`)

## Local build inputs

- Pass the input directory as an argument. The local handoff for this run is `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/handclaspregroupjailerfrown/real-earth/cru/`. Check `MANIFEST.md` there for staged files. Keep machine paths out of the script. The worker makes no downloads. Report missing inputs to the lead.
- CRU TS 4.09 monthly mean temperature (`tmp`) and monthly precipitation totals (`pre`), 1991–2020. The 2011–2020 pair is already local in the same scratchpad under `drafter/cru-dl/{tmp,pre}.dat.gz`. The handoff directory contains both saved licence pages. Staging of the earlier two decades is pending. Of the data and build inputs, commit only the packed table, build script and notice. Keep the roughly 90 MB of raw data outside Git.
- Local cell heights come from `height-z3/` under that directory (staging pending). Expect 48 Mapterhorn tiles at zoom 3, x 0–7, y 0–5, 512 pixels per side. A half-degree cell is about 5–6 pixels across in longitude. See `terrain.ts#L5-L30` for `decodeHeights` and its missing samples, and `agents-plugin-tool/frontend/earth-place.ts#L140-L143` for the offline `dwebpPixels` decoder.

## Place inputs

Put the pure TypeScript climate module and its `*.test.ts` beside the reader under `agents-plugin-tool/frontend/src/scenery/earth/`. Use relative `.ts` imports. Top-level source files are entries (frontend-authoring, section 2).

- Phase 2 reads the complete `Place` from `place.ts#L48-L87`. Its `Shapes` combine `Network` and `Detail`. A `Sketch` lacks `Detail`. `Point` holds latitude and longitude in degrees. `HeightGrid` samples and map coordinates use metres, with horizontal offsets east and north from the eye. `heightSampler(place.grids)` can return `undefined`. Zero and negative heights are valid (`heights.ts#L23-L33`).
- `shapes.ts#L82-L118` converts source classes. Read `Land.kind` from `landKinds` (sand, rock, ice, wetland, wood, grass, farmland, orchard, residential, commercial, industrial, other), `WaterLine` and `WaterArea` with their `kind` and `intermittent` flag, `Road` and `PlacePoint`. Keep raw tags inside the adapter. Mapped `Building.colour` belongs to town.
- `settlementOf` in `settlement.ts#L12-L16` reads `view`, `places` and `land`. Its `Settlement` result (`frame.ts#L25-L26`) is `present` or `unknown` for the near view. It gives no distance to a village.

## Prior Art

- Trial on `scratch/real-town` at `3923e3dbfe` under `agents-plugin-tool/frontend/scratch-terrain/real/`. Inspect with `git show` at that commit. `point.mjs#L33-L50` passes the monthly series, height, date and coordinates into `land.mjs` (`koppen`, `landOf`, `snowOf`). Follow the results into `fields.mjs`, `cover-town.mjs` and `prep.mjs`. The accepted Korean reference is `a7b6ea8d9a` on the same branch (see `real/views.json#L21-L43` for the Korean views). The two commits have identical `land.mjs`. Group 3 retains the accepted palette (`land.mjs#L30-L31`, `prep.mjs#L189-L190`).
- The fixed coordinates are w01–w15 in `261227-research-scenery-earth-elements`, including Ashgabat, Bissau and Tashkent. The trial's `world-12.json` and `world-capitals-3.json` use NASA POWER for comparison only. Use CRU for the product.
- Compared with NASA POWER at the 12 places, before any height correction: yearly mean temperature within 2.8 degrees. Rain in dry places differs more (w08: 108 mm against 28 mm a year, both desert).
- Coverage (measured): land cells from 55.75 south to 83.75 north. Hawaii, Azores, Reunion, Jeju, Easter Island, Tristan da Cunha, Maldives and Svalbard have a cell within 31 km, the 12 places within 32 km.

## Provisional rules

**The trial code gives the starting values.** Use continuous ramps where the old sketches used steps. Keep provisional ticket values where the trial has no counterpart. The start column below governs the historical numbers in this section until W1 round 2. The Decisions and Constraints take precedence, including the accepted Korean winter values, continuous transitions, map precedence and town ownership. Trial cutoffs locate the centres of transition bands for continuous outputs. Only exact classifications and eligibility flags may be discrete.

### Starting values at `3923e3dbfe`

Line numbers refer to `land.mjs` unless a different file is named. The matching gates are tree eligibility (10 °C, 1, 150 mm), grove cover in groups 2/4/5/9/10 (40/8/10/12/60 %), field climate and group exclusions, the warm wet paddy window and geographic box, and the 6.5 °C/km lapse rate.

| Value | Ticket | Code | Start value |
|---|---|---|---|
| Dryness | Limit ≤0 means not dry | Denominator floor 1 mm, dry only below 1 for positive limits (9, 25) | Definition wins. Test nonpositive limits and equality at 1 |
| Calendar | 30/60 days, dry months before date | Monthly steps, dry run includes current month up to 12 (26–27) | Trial, interpolate daily snow inputs (17) |
| Groups | Listed classes, dry fallback 7 | Dsd→2, Cwc→5, Csc→6, failed tree gate→7 except 1 and 8 (13, 27) | Trial |
| River and slope woods | 60 m, steep | Water distance <34 m in nominal 8 m steps, slope 0.24 ±0.05 (`fields.mjs` 288–291) | Trial |
| Grove cover | Group 6 spacing ≥15 m, 7 shrubs 3% | 6 groves 4%, 7 groves 0%, 3 noise cutoff 0.74 (28, `fields.mjs` 289) | Trial groves, provisional shrub share is separate |
| Plant mixes and heights | Fixed shares and metre ranges | Needle factor from Tmin 10–17 °C, height up to 1.8× from Rw 900–2300 mm and evergreens (33–34) | Trial factors, provisional mixes where absent |
| Leaves | 5–10 °C, bare after 4 dry months | 6–12 °C, thinning with 10–130 mm moisture and 45-day decay (29, 33–34) | Trial |
| Savanna and grass | Straw after 2 dry months | Bare fraction 0.16 after one or more, greenness from 3–12 °C and 8–45 mm with 25-day decay (29–30) | Trial |
| Snow | T30 <−1 °C and R60 >15 mm | 365 days of accumulation and melt, snowfall ramp +2.5 to −1.5 °C, melt 3.5 mm per degree-day above −0.5 °C (17–21) | Trial, closed cover at 25 mm water equivalent |
| Snow line | T30 =−1 °C | 50 m steps from −6000 to +7000 m relative to site, fallback 9000 m, group 3 below cover 3500 m (35, `point.mjs` 50) | Trial endpoints with the continuous blend in (10026) |
| Patch and tree snow | 200 m, 45°, trees below −4 °C | Aspect and modified slope 0.8–1.2, snow flag from 25 mm (`../ref-ground.ts` 223–228, `prep.mjs` 189, `../woods.ts` 203–204) | Trial conditions, drawing elsewhere |
| Permanent ice | Tmax <0 °C or mapped | Local Tmax fades 0 to −1.5 °C, trial masks on rock and gates by palette (`prep.mjs` 145, 158) | Trial ramp, mapped ice always wins |
| Frozen water | T30 <−6 °C | Also ≥25 mm snow water and no coast (`prep.mjs` 189) | Trial |
| Intermittent water | Wet above R60 150 mm | Flag only (`tiles.mjs` 55, 64) | Ticket, provisional |
| Palette | sRGB rows | Linearized and tinted, second earth tone, group 3 bypasses replacement (15–16, 30–31) | Trial, preserve accepted group 3 |
| Desert colours | No grass, D0AE7C sand, A88E6E gravel | Grass slots 8A8650/B6A070, earth C4A274, same gravel and mapped sand (15, 31) | Trial colours, slots alone imply no grass cover |
| Desert slope and dunes | Rock >20°, dunes >1 km | Rock ramp on modified slope 0.42–0.82, mapped sand noise without width test (`../ref-ground.ts` 151, 201–202) | Trial ground values, drawing elsewhere |
| Water colours and palms | Water rows, turquoise Tmin >18 °C with 3 km exclusion, desert palm Tmin >5 °C at water | No equivalent (15, 31–36) | Ticket, provisional |
| Field eligibility | Flat, low, near villages | Within 1500 m of settlement evidence including buildings, residential or farm roads in tree climates, slope <10%, <2 m above wider ground (`cover-town.mjs` 64–75) | Trial on neutral inputs |
| Paddy eligibility | Slope <2% | <5.5% plus seeded selection (`fields.mjs` 110) | <5.5%, selection outside scope |
| Plot layout | 400×800 m at 800 m net | 80,000 m² there, range 4,000–120,000 m² (39–42) | Outside scope |
| Field appearance | 5/12 °C and R60 60 mm | Non-paddy green probability 0.75 times greenness (30, `fields.mjs` 115) | Outside scope |
| Buildings | Snow and ice | Town also reads A, Rw, snow water, Tmax, Tmin and earth (`looks.mjs` 88) | Decision (318) |
| Date and data | Real date and CRU | 27 December 2026, test series or NASA POWER (`point.mjs` 33–37) | Real date and CRU, trial inputs for comparison only |

### What the rules read

| Value | How | Used for |
|---|---|---|
| `T30` | mean temperature of the last 30 days, from the monthly values, at the height of the spot | leaves, ice |
| `R60` | rain of the last 60 days | intermittent water |
| `Tmax`, `Tmin` | warmest and coldest month | tree line, plant kinds |
| `A` | yearly rain / dryness limit of Koeppen. Limit at or below 0: not dry | desert, steppe, forest |
| `Rw` | rain in the months warmer than 5 degrees | whether trees can stand |
| `dry` | consecutive months below 40 mm including the current month, up to 12 | dry grass, leaves in the savanna |

`A` below 0.5 is desert, 0.5 up to but excluding 1 steppe, from 1 there can be forest. That is the definition of the classes, not a guess.

### For all climates

- **Trees can stand** where `Tmax` at that height is at least 10 degrees (usual definition of the tree line), `A` is at least 1 and `Rw` is at least 150 mm (guess, needed for w09). Mapped woods are always drawn; only their kind and height follow the climate.
- Steep ground is wood only where trees can stand. Elsewhere it is rock and scree.
- Too dry for trees: ground and plants of group 7. Trees by rule only within the trial distance of mapped water, in gardens and in mapped woods.
- **Leaves and snow.** Use the trial moisture and temperature ramps and 365-day accumulation and melt above. Use daily interpolation for the snow calculation.
- **Ice for good.** Use mapped ice first and the trial ramp for unmapped land.
- **Sunny side** is the slope that faces the equator.
- For lakes and slow rivers use the frozen water conditions above. `intermittent` water is dry ground unless `R60` is above 150 mm.

### Ten groups

Plant kinds: broadleaf that drops its leaves (B), evergreen broadleaf (E), conifer (C), palm (P), shrub (S). The table gives provisional centres before blending. For the three-kind picture limit see (10020).

| Group | Classes | Kinds in % | Height m | Open ground by rule | Ground plants |
|---|---|---|---|---|---|
| 1 Ice and tundra | EF, ET | S 100, low | 0.3 to 1 | no trees | moss, short grass, stones; ice: nothing |
| 2 Northern forest | Dfc, Dfd, Dwc, Dwd, Dsc | C 80, B 20 | 10 to 18 | 40 % cover, small bogs on flat ground | moss, low shrubs |
| 3 Cold winter | Dfa, Dfb, Dwa, Dwb, Dsa, Dsb | B 65, C 35 | 14 to 22 | as Korea in the accepted pictures | litter, dry grass in winter |
| 4 Mild and wet | Cfb, Cfc | B 65, C 25, E 10 | 15 to 25 | hedges and groves, 8 % | green grass all year |
| 5 Warm and wet | Cfa, Cwa, Cwb | E 50, B 25, C 20, P 5 | 12 to 22 | groves, 10 % | green, yellowish in winter |
| 6 Dry summer | Csa, Csb | E 45, C 30, S 25 | 5 to 12 | single trees 15 m apart and more | green in winter, straw in summer |
| 7 Steppe | BSk, BSh | S 90, B 10 | 0.5 to 5 | shrubs, 3 % cover | bunch grass with bare ground between |
| 8 Desert | BWh, BWk | S 100; P only at water if `Tmin` is above 5 | 0.3 to 1.5 | below 1 % | none; sand, gravel or rock |
| 9 Savanna | Aw, As | B 60, E 25, S 10, P 5 | 6 to 14 | single trees, 12 % cover | tall grass, straw after 2 dry months |
| 10 Rain forest | Af, Am | E 85, P 15 | 20 to 40 | 60 % cover where nothing is mapped | dark green, no grass in the wood |

Colours as sRGB, before light:

| Group | Grass, green / dry | Bare earth | Rock | Lakes and sea, shallow / deep | Rivers |
|---|---|---|---|---|---|
| 1 | 6B7048 / 8A8060 | 6A6258 | 77767A | 5E7F86 / 1E3A48 | milky 8FA6A6 below ice, else clear |
| 2 | 5C6A3A / 8C8258 | 5A4C3C | 7A7672 | 4A5A50 / 1B2A2E | brown clear 3E3A2C |
| 3 | 5F7338 / A08F62 | 6E5A44 | 80796F | 5C7568 / 20383E | as the accepted river |
| 4 | 5E7F38 / 8E9258 | 5E4A38 | 77746C | 5A746A / 1F3840 | grey-green 4C5A4C |
| 5 | 5F7C34 / 9A9058 | 8A5E40 | 857868 | 5E8878 / 1E4650 | green-brown 66684A |
| 6 | 74803F / B8A269 | 9A7452 | A79A84 | 6FB0AE / 1A4C66 | clear green, wide dry gravel |
| 7 | 8A8650 / B6A070 | A08460 | 94826C | 7E9E90 / 2C5058 | brown 7C6C50 |
| 8 | none | sand D0AE7C, gravel A88E6E | 9A7A5C | 7CB8B0 / 1C5468 | dry bed |
| 9 | 6F8036 / BFA25E | A4623C | 8C7058 | 6E8E70 / 2A4C48 | brown 84683E |
| 10 | 3F6428 / 6E7A3A | 9A5434 | 6E665A | 6CC0B0 / 14506A | brown 7E6440 |

- Turquoise shallow sea only where `Tmin` is above 18, no river mouth is within 3 km and sand is mapped at the shore.
- Desert floor: mapped sand is sand, and flat unmapped desert is gravel. Use the trial ramp for rock.

### Fields

- Return whether fields or paddies are possible. Respect mapped farmland first. For unmapped ground use the trial low-ground and settlement tests above, `A` above 0.7 and `Tmax` above 12. Never infer fields in groups 1, 2, 8 and 10.
- Paddies also require a three-month window with more than 400 mm total and every month above 20 °C, slope below 5.5%, longitude strictly between 65 and 150 degrees east and latitude south of 46 north.

### Climate effects on buildings

Use the same snow and ice conditions as the surrounding ground. The regional appearance trial in W1 round 2 belongs to town. Keep all architectural and street details out of the climate groups.

## Prior Decisions

- febd76fc1b (2026-12-27, commit): "Missing heights are never filled with 0" — bearing: constrains
- 3d0a83dddc (2026-12-27, commit): "The sketch is a separate discriminated stage. Consumers get geometry, classifications and credits without transport keys or raw source tags." — bearing: constrains
- 261227-epic-scenery-any-place-on-earth (2026-12-27, Cross-Child Decisions): "**One module for climate.** No other child reads temperature or rain by itself." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Offline builder, packed table, notice, `frontend/src/scenery/earth/`, `internal/wsdashboard/page_routes.go` and tests |
| scope.surface | cross-module | Climate supplies ground Phase 3, plants, fields and town |
| scope.new_public_symbol | yes | New exported scenery functions for season and land cover in Phases 1 and 2 |
| scope.new_type_contract | yes | Monthly cell values and shared climate answers with map or rule provenance |
| scope.test_surface | new-files | New climate unit tests alongside `place.test.ts` and `adapters.test.ts`, plus guarded asset tests |
| complexity.reuse_points | confirmed | `place.ts#L48-L87`, `heightSampler`, `decodeHeights`, `settlementOf`, trial `3923e3dbfe` |
| complexity.side_effect_risk | moderate | Packed asset generation, scenery-only loading and bounded decoding |
| risk.correctness | high | Height correction, gaps, date line, hemispheres, snow and mapped land precedence |
| risk.fit | high | Multiple downstream consumers, provisional values and the accepted Korean baseline |
| risk.test | high | Fixed places across dates, polar and island gaps, independent W1 repeat after integration |
| risk.security_or_contract | moderate | Guarded static asset, shared output contract, source attribution and separate share-alike distribution if terms conflict |

## Phases

### Phase 1: Table and season

Make the table with a script that is kept in the repository. Deliver the separate file under (10023) and implement the pure readers. Report direct, nearest, polar or latitude provenance per (10024).

- Average each calendar month across 1991–2020 using the local inputs above. One byte per value. One more byte per cell for its mean height, taken from coarse height tiles, because the CRU files hold no heights.
- The temperature is moved from the height of the cell to the height of the spot by 6.5 degrees per 1,000 m.
- Gaps: the nearest cell up to 200 km (guess). Beyond that, on land south of 60 degrees south use ice and the polar curve (10028), any other point uses the latitude fallback in (10021).
- Functions for the values in the first table above, for any date and height.
- Write the notice and record the licence check and any share-alike fallback under Constraints.

Verification: a table test for w01–w15 on the four dates in (10022), including the nonpositive dryness limit and height correction, points at sea, on the date line, at both poles and on a small island; no jump between two neighbouring days or cells larger than their values explain; measure the shipped file including all columns and mask against 0.6 MB. Check the built entry dependencies and asset sizes for absence from dashboard startup and availability to scenery offline. Test access control, missing or malformed data and fallback provenance. At the South Pole and a low Antarctic coastal point beyond the search radius, check that temperature, snow and ice agree. Compare sketch and complete answers at equal inputs (10025).

### Result (00d4fce343) - 2026-12-27

`earth-climate.ts` builds the separate WECT v1 table offline. The guarded `/s/earth-climate-v1.bin` negotiates gzip or plain bytes and links to `/s/earth-climate-v1.txt`. Scenery calls `loadClimate` on demand, reads `table.at(point, height)`, then calls `seasonOf` for the UTC day. Damage and unavailable data give an explicit failure. The place format stays unchanged (T0).

- The six archives in the manifest supplied 67,420 land cells. An independent pass over the raw numbers checked the mask and all 809,040 monthly means of each variable. Maximum absolute errors were 0.25 °C and 6.717 mm, within quantization. The table with heights and mask takes 536,153 bytes in gzip and 1,717,932 expanded. SHA-256 `3c552c88dee3d73a2153320cdac181e07c5909f5ccdbdfc273f6bda443dca4e5`.
- A rebuild matched byte for byte. Gzip supports identity responses via Go's standard library and expands to the same bytes as the 456,825-byte Brotli trial.
- The z3 tiles missing at 0/0, 7/0 and 1/5 overlap no CRU land cells. The area-weighted height excludes exact zero samples in mixed cells, keeps negative heights and preserves zero where all valid samples are zero. Real zero-height land in a mixed cell can be lost, and some nonzero pixels mix land and sea. The correction warmed Milford Sound, w03 Sulawesi and Busan by 0.53, 0.53 and 0.42 °C respectively. Residuals against z8 land means were −0.50, −0.67 and −0.18 °C before quantization. The z8 values were a comparison, not ground truth.
- Lead decision 2026-12-27 narrows “any other point” for the latitude fallback to 60° S and northward. Beyond 200 km south of that latitude, even open sea receives the polar curve. Picks are on land, the two stages must agree before map details arrive, and mapped sea takes precedence in local cover. Southern row precipitation of about 723 mm/year overstates inland snow. Permanent ice remains 1 in both Antarctic probes.
- The [version page](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/) lists OGL v3 while the [overview](https://crudata.uea.ac.uk/cru/data/hrg/) lists ODbL 1.0 and DbCL 1.0. Retain both credits and treat the separate database as share-alike. The notice includes the height service credit and [Copernicus Articles 4 and 6](https://dataspace.copernicus.eu/sites/default/files/media/files/2025-06/copernicus_contributing_mission_data_access_v2_cop_dem_licenses.pdf#page=22) attribution, liability and pass-through conditions. **Public distribution remains uncleared.** [Mapterhorn's attribution list](https://mapterhorn.com/attribution/) includes regional terms such as GSI Japan R 8JHs 131. Verify compatibility with ODbL before distribution or rebuild the height column from a separately checked public-domain source. NOAA ETOPO 2022 and USGS GMTED2010 are unverified alternatives.
- `npm run verify` passed with 8,609 passing tests, six unrelated skips (alert DOM, telemetry, remote chat palette and three Chromium controls), no failures and zero warnings. Package generation and `--check` passed. Seven `TestGallerySceneryAsset` and `TestSceneryClimate*` tests passed. `node frontend/build.mjs` built 106 entries. Only `gallery-scenery.mjs` changed (2,167,538 to 2,192,903 bytes), and only it references the table URL. All 18 offline place exports and the additional Yeongwol target agreed with the independent cell selection. The survey tests cover all four dates, neighbouring cells, daily transitions and the southern ocean.
- The lead selected one full review over both phases after Phase 2.

#### Edition (ab1334676b) - 2026-12-28

**Reference height for temperature.** This decision supersedes the z3 input and credit requirements in Constraints and Local build inputs for the climate table only. No Mapterhorn height remains in that table. Runtime terrain, spot heights, TS monthly data, land mask and WECT v1 format stay unchanged (T0).

The [TS 4.06 release notes](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.06/Release_Notes_CRU_TS_4.06.txt) describe the new baseline used to convert anomalies to absolute temperatures. [4.07](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.07/Release_Notes_CRU_TS_4.07.txt) identifies it as CL 1.1 and reverts only cloud. [4.08](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.08/Release_Notes_CRU_TS_4.08.txt) and [4.09](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/Release_Notes_CRU_TS_4.09.txt) record no further temperature baseline change. [CRU's technical note, p. 2](https://crudata.uea.ac.uk/cru/data/hrg/cru_cl_1.1/Technical_note_CRU_CL_v1.1.pdf#page=2) describes averaging nine CL 2.0 ten-minute cells for each half degree. [New et al. (2002), pp. 7, 10 and 22](https://crudata.uea.ac.uk/cru/data/hrg/tmc/new_et_al_10minute_climate_CR.pdf#page=7) used elevation in the interpolation, with lapse rates varying across the grid. The ten-minute elevation averages 100–400 GLOBE land points. Boxes below 25% land count as ocean.

CRU documents no corresponding half-degree elevation field or treatment of empty groups in that note. Our proxy takes the plain mean of the one to nine available [CL 2.0 elevations](https://crudata.uea.ac.uk/cru/data/hrg/tmc/) for 66,462 cells, including zero and negative heights. For the other 958 cells it averages all 900 [NOAA ETOPO 2022](https://doi.org/10.25921/fd45-gt74) 60″ ice-surface samples, counting each negative as zero. Only the final value rounds to 25 m. The offline builder verifies both files and the gap set by SHA-256.

The full-cell average limits the effect of isolated false peaks. A coastline check found 948 gaps under 25% land and only six over 50%, all on Hawaiʻi or Kerguelen. Of the 61 gaps with old heights above 100 m, the highest contains [Mauna Loa](https://www.usgs.gov/volcanoes/mauna-loa) (157008, 1,375 → 1,175 m). The southern edge of Ulleungdo (183501, outside the fixed Korean sites) goes from 125 to 0 m. Only 49 gaps differ by over 100 m. Across all 67,420 cells, 58,265 stay within 25 m, 63,013 within 50 m and 65,793 within 100 m. The two largest changes, Venezuela 136308 and 137026, both increase by 1,175 m. Each uses all nine CL 2.0 heights. At the old ground heights the estimates rise from 21.0 and 19.5 °C to 28.6 and 27.1 °C. This measures disagreement between the temperature reference and terrain, with no independent validation at those two points.

**Station check.** Signed error in °C uses the equal-month mean of the 12 decoded temperatures plus 0.0065 × (reference metres − station metres), less the published annual normal. These are checks of the fixed correction on selected islands. Periods vary, including 1981–2010 in the Canaries and 1999–2020 for Pierrefonds. Fernando uses an [airport elevation proxy](https://pesquisa.icea.decea.mil.br/media/posts_study_climatological/pas_22_2016.pdf).

| Station | Cell | Old error | New error |
|---|---:|---:|---:|
| [El Hierro](https://www.aemet.es/es/serviciosclimaticos/datosclimatologicos/valoresclimatologicos?l=C929I) | 169524 | −2.379 | +0.871 |
| [Tenerife Sur](https://www.aemet.es/es/serviciosclimaticos/datosclimatologicos/valoresclimatologicos?l=C429I) | 170246 | −0.891 | +0.897 |
| [La Palma](https://www.aemet.es/es/serviciosclimaticos/datosclimatologicos/valoresclimatologicos?l=C139E) | 170964 | −0.544 | +1.406 |
| [Santa Cruz](https://www.aemet.es/es/serviciosclimaticos/datosclimatologicos/valoresclimatologicos?l=C449C) | 170247 | −1.184 | −0.047 |
| [Gran Canaria](https://www.aemet.es/es/serviciosclimaticos/datosclimatologicos/valoresclimatologicos?l=C649I) | 169529 | +0.619 | +0.619 |
| [Funchal](https://www.ipma.pt/bin/file.data/climate-normal/cn_91-20_FUNCHAL.pdf) | 176726 | −0.848 | +0.940 |
| [Angra](https://www.ipma.pt/bin/file.data/climate-normal/cn_91-20_ANGRA_DO_HEROISMO_OBSERVATORIO.pdf#page=1) | 185345 | −0.423 | +0.065 |
| [Gillot](https://donneespubliques.meteofrance.fr/FichesClim/FICHECLIM_97418110.pdf) | 99831 | −0.381 | +0.594 |
| [Pierrefonds](https://donneespubliques.meteofrance.fr/FichesClim/FICHECLIM_97416463.pdf) | 99110 | −0.637 | +0.664 |
| [Fernando de Noronha](https://www.apac.pe.gov.br/images/meteorologia/atlas/AtlasClimatologicodePernambuco.pdf) (gap, 9.47 → 0 m) | 124135 | −0.794 | −0.794 |
| [Rikitea](https://donneespubliques.meteofrance.fr/FichesClim/FICHECLIM_98719005.pdf) (gap, 12.97 → 25 m) | 95850 | −1.217 | −1.054 |
| **Mean absolute error, 11 stations** | | **0.9013** | **0.7227** |

The nine covered stations alone improve from 0.8783 to 0.6779 °C. As a separate lowland check, [Puerto Ayacucho, WMO 80457](https://www.ncei.noaa.gov/data/oceans/archive/arc0216/0253808/6.6/data/0-data/Region-3-WMO-Normals-9120/Venezuela/CSV/Pto_Ayacucho_80457.csv) reports 27.0 °C for 1991–2020 at 68 m, 05°37′12″ N 067°36′32″ W. Its own cell 137744 stays at 75 m. The decoded 28.75 °C gives an error of +1.796 °C with either table. This check cannot resolve the neighbouring cells’ large changes.

- ETOPO on mapped land with sea-connected negatives counted as zero increased the 11-station error to 0.9396 °C.
- Dropping those samples increased it to 1.1021 °C and raised Gwangalli’s reference by 25 m. Neither experiment contributes a mask or lake rule to the builder.

**Expected values.** CL 2.0 means of 2.78, 301.44 and 887.11 m lower the references of w01, w04 and w07 by one 25 m step. Means of 254.67 and 2,460.67 m raise w03 and w10 by one step. Each step moves monthly temperature and T30 by 0.1625 °C at fixed ground height. The dryness ratio follows its temperature-dependent denominator. At w07 March crosses the 5 °C cutoff, lowering Rw from 197.1 to 153.6 mm. Cooler temperatures also change the snow balance and April vegetation. At w10 the nonpositive dryness limit still gives A = 100. The independent trial equations supplied the renewed seasonal values. No test threshold changed.

**Rights.** The [CRU overview](https://crudata.uea.ac.uk/cru/data/hrg/) lists CL 2.0 under ODbL and DbCL. The [TS page](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/) and [CEDA record](https://catalogue.ceda.ac.uk/uuid/9cf07e92afaa405da4f40b6733f362d3/) specify OGL v3 for TS. [NOAA's ETOPO record](https://www.ncei.noaa.gov/metadata/geoportal/rest/metadata/item/gov.noaa.ngdc.mgg.dem%3Aetopo_2022/html) specifies CC0. Retain credits and rights notices with the separate share-alike database, link to its notice and offer every recipient a free machine-readable copy with format information independently of the program. At this point public distribution was on hold. The following Edition records the Owner’s decision on the differing CRU terms.

**Verification at `ab1334676b`.** Two offline builds and an independent calculation matched the shipped gzip byte for byte (536,800 bytes, 1,717,932 expanded, SHA-256 `d48bdd146a617950fcef1d29a96d0fdc0ebd53d80627a24a05db43db2acf0327`).

- The 84 offline pairs and 76 survey runs retained their classes, tree eligibility and fit, field and paddy decisions. Snow lines on 27 January, April, July and December moved down 25 m at w01, w04 and w07 and up 25 m at w03 and w10 (24 m for w10 in December after rounding). Both sweeps across all 67,420 cells found zero errors. Whitehorse remains the only miss among eleven vegetation controls.
- All 24 Korean results matched exactly. In December Donggang and Gwangalli retain 3,500 m lines. Gwangalli stays snow-free on every date. The Yeongwol target retains 3,304 m, still above the maximum sampled height of 1,540 m.
- `npm run verify` passed (8,689 passes including the final TAP test, six existing skips for alert DOM, telemetry, chat palette and three Chromium controls). All 106 JavaScript bundles matched the previous build, with the same two size warnings for gallery scenery and remote chat. The remaining checks emitted zero warnings.
- Package and notice generator checks, 29 notice tests, 14 dashboard tests and the release staging test passed. A local CGO-free build embedded the exact table, 13,748-byte source notice and 77,638-byte compressed notices. The table was absent from the JavaScript bundles.
- One independent large correctness review of `89b4c2c4e9..ab1334676b` found no issues and recorded a clean receipt. Phase 3 remains open.

#### Edition (aeada6e507) - 2026-12-28

**Owner decision (362)=a.** The [TS 4.09 page](https://crudata.uea.ac.uk/cru/data/hrg/cru_ts_4.09/) and [CEDA record](https://catalogue.ceda.ac.uk/uuid/9cf07e92afaa405da4f40b6733f362d3/) specify OGL v3. The [CRU overview](https://crudata.uea.ac.uk/cru/data/hrg/) specifies ODbL and DbCL and also lists CL 2.0. Because these sources disagree, the Owner chose the stricter reading. Treat the database under [ODbL 1.0](https://opendatacommons.org/licenses/odbl/1-0/) and its contents under [DbCL 1.0](https://opendatacommons.org/licenses/dbcl/1-0/). Keep the original credits and rights notices, including NOAA’s CC0 notice. This records the project’s interpretation and gives no legal assurance. The decision supersedes the earlier hold and authorizes including the decoded table in Git. Raw inputs stay outside Git.

The [CSV](https://raw.githubusercontent.com/kang-sw/werkschaft/develop/agents-plugin-tool/frontend/earth-climate-v1/climate.csv) and [format guide](https://github.com/kang-sw/werkschaft/blob/develop/agents-plugin-tool/frontend/earth-climate-v1/README.md) give recipients a free copy independent of the program once the branch lands on public `develop`. Both paths must stay stable because the product notice and `THIRD_PARTY_NOTICES.md` link to them. The CSV holds 67,420 land rows plus a header (8,848,815 bytes). The CSV blob occupies 1,788,718 bytes in Git, and all new objects for `15b3ba4f1b` occupy 1,792,702 bytes at commit time. The embedded gzip remains 536,800 bytes.

**Verification on `wsl-build`.** The isolated equality test, TypeScript checks, all 111 climate tests, 29 notice tests, eight dashboard tests and both generator checks passed without skips. The equality test rejected separate copies with a changed January temperature and a changed source flag. The equality test compares each decoded land cell with its CSV row, including all 24 monthly values, coordinates and elevation. It checks the 958 ETOPO flags against the known gap set because the binary carries no source flag. Esbuild input lists and 107 outputs (106 dashboard bundles and the standalone site) exclude the CSV. So do the 120 embedded workflow files, 148 desktop workflow files and 1,549 Go embed inputs. The builds reported three size warnings for gallery scenery, remote chat and its standalone site bundle. SSH reported a key exchange warning on each remote job. The tests and typecheck emitted no warnings.

### Phase 2: What covers the land

After Phase 1, extend its shared answers with the complete place inputs for local cover. Return ground kind, plant shares, tree eligibility, snow, ice, field and paddy eligibility, land and water colours, and snow and ice conditions for buildings.

- Each answer comes with its reason (map or rule), so that a picture fault can be traced.
- All numbers stand in one table, so that round 2 can change them without touching code. Leave room for the unfinished trials of haze by climate, salt pans on flat dry-country wetlands without a river, and green or straw grass bunches by climate and season. Their values remain open.

Verification: expected results for w01–w15 on the dates in (10022), among them no fields and no forest at w07, w08, w09 and w10, ice at w10, evergreen wood at w01 and w03. Compare December results for Donggang, Yeongwol and Gwangalli with the accepted Korean baseline above. Record the four dates and expected values in the tests. Check the snow line, palette, plant shares and cover on both sides of a class border and across A = 1 for continuity. Check the snow line through 14 and 25 mm across days and neighbouring cells. Check all shares for groups 5 and 9 and separate field and paddy eligibility. Check the combined map and climate result for fields at w07 and w09, since the trial climate alone allows them. Record any CRU versus trial discrepancy with inputs and causes for W1 round 2. Never tune thresholds to individual test places. Run the climate tests with Node and `npm run typecheck` from `agents-plugin-tool/frontend/`. The same place in January and July differs where it should, also south of the equator. Check that the climate output contains no regional style fields and needs no region lookup.

### Result (91b7f08c44) - 2026-12-28

The provisional cover answers combine a single season at the picked ground height with the complete map. `climateOfPlace` works at either stage. `coverAt` measures a spot on a complete map and returns the source and reason for each local answer. It scans the map per call, so consumers should prepare cover outside the frame loop. `climate-values.ts` holds the provisional curves and group rows. Plant heights are the whole ranges in the table. Multiplying them by the trial height gain again would double-count the rain forest gain. All plant shares survive blending. A reference weight of 1 retains the original colours. The slope arm is 30 m and the wider ground uses 25 samples across 480 m. The turquoise gain rises between 18 and 20 °C to preserve continuity. Intermittent water counts as nearby mapped water. Distance to a mapped river in a coastal place is a conservative proxy for a mouth and can suppress turquoise too often. Mapped ice corners approximate glacier proximity. Haze, salt pans and grass bunches await the trials.

**Lead decisions 2026-12-27**

- Keep the exact 14–25 mm blend (10026). Use the picked target once, never camera height. On 27 December Donggang and Gwangalli have the 3,500 m snow line. At Yeongwol's 223.7 m target, 15.718 mm of snow water gives **3,304 m**. The accepted 3,500 m and this value both exceed every terrain sample (maximum 1,540 m, or 1,442 m within 29.6 km), so the line difference does not change visible cover. The camera ground at 407.5 m would give 1,233 m. All three targets retain the winter palette, 1,800 m green line, bare deciduous trees and dry grass. A thaw can move the line quickly. At Donggang on 25 February, 22.7 to 15.5 mm moves it from 564 to 3,339 m.
- The exact class stays independent. Standard dryness jumps when winter receives 70% of the rain. At w07 POWER's 361 mm gave A 0.99, while CRU's 418 mm gives 2.26. For smooth visuals, the dryness fits meet at the seasonal switch. At w05 the smoothed humidity of 1.231 previously gave full tree fit despite A 0.982. Now the minimum of the four fits decides cover and `trees = treeFit >= 0.5` is the only eligibility rule. The exact A and Rw remain visible. The growing-season fit eases months over 4–6 °C. Keeping a second exact tree gate had produced 204 disagreements.
- The additional annual precipitation floor uses mean monthly temperatures individually clipped to 0–30 °C. It rises linearly from 150 mm at 6 °C to 500 mm at 8.5 °C, clamped outside, with a ±15% fit ramp. Those four values are provisional, inspired by Holdridge life zones and unverified against a published source. The earlier cold end excluded too much taiga. The final version leaves 36,932 of 67,420 land cells eligible at their own mean height (38,432 originally, net −1,500, and 36,048 on the first version). Of 1,723 losses and 223 gains, the largest loss is northern Eurasia between 40° and 90° E (about 823). Twelve cells left group 2 for 7, eight newly passing the field climate gate. Local evidence still applies.
- Ten of eleven independent expectations matched at nearest z3 heights. Ulan-Ude, the open case, passes. Whitehorse is a known miss. At the 683 m pixel, annual rain is 241.8 mm, biotemperature 5.09 °C, floor 150 mm, A 1.55 and Rw 144.8 mm. Fit 0.422 gives no inferred forest. At the 1,025 m cell mean the same Rw and fit apply. The threshold stays unchanged and mapped woods still win.
- The ±0.7 °C check can change class at w02, w05, w06 and w07. It can also change December snow cover or the blend at w09, Yeongwol and Gwangalli and leaf state at Gwangalli and w05 in their respective seasons. The lead accepted these sensitivities and Bissau's December greenness of 0.54 after two dry months.

**Survey and verification**

Replayed all 18 place exports offline and checked 21 target and camera samples on 27 January, April, July and December 2026 UTC. All 84 sketch and complete pairs agreed at equal inputs. w01 and w03 have evergreen broadleaf majorities and 60% grove cover. w07 and w09 pass the field climate gate, but their 39.5% and 40.0% slopes bar fields. Both return stones with no forest, w08 gravel and w10 mapped ice. Of w01–w15 only w02, w06 and w14 pass local field eligibility. None pass paddy eligibility. A 27 December sweep at the 67,420 cell centres with synthetic slopes found no invalid plant, palette or ground totals or inconsistent tree decisions at equal elevation.

Against the POWER trial at `3923e3dbfe`, annual precipitation changes explain four class changes. w02 goes from 177 to 271 mm (BWk to BSk, climate fields now possible, actual settlement at the point). w05 goes from 407 to 330 mm (Dfb to BSk, July leaf fraction 0.296). w07 goes from BSk to Dsa but falls below the 500 mm forest floor. w13 goes from 196 to 297 mm (BWh to BSh, A 0.55 still too dry for fields). w08 stays BWh but 28 to 127 mm moves its December snow line from 6,071 to 3,152 m. Donggang and Yeongwol retain Dwa. Gwangalli has no POWER series in the handoff. Its Cfa values still give the accepted winter. The independent trial comparison and ±0.7 °C sensitivity were sent to the lead before review.

At `4a5844aa2b`, the standalone survey file passed all 16 tests and typecheck passed. Their small maps reproduce measured conditions at a single spot. They check the four dates, a synthetic location, the opposite hemisphere, the snow blend through 14 and 25 mm across days and neighbouring cells, and six class boundaries including A = 1. The blend check uses the raw line from the same climate 3 km higher as a consistency check. The offline replay above used the full maps separately.

**Review and repairs**

Four independent large reviewers covered `388cb0ae20..4a5844aa2b` for correctness, fit, performance and tests. One Important finding was reproduced in both directions. A 3,400 m summit pick removed a 1,300 m valley wood. A 1,600 m plateau pick allowed woods at 100 m despite only 372 mm/year. `df5b211a07` now computes all three rain requirements at the spot’s monthly temperatures while keeping one season at the target. The new regressions passed.

`b0f2b42d9f` freed the 1,717,932-byte expanded input buffer. A Node 25.9.0 WeakRef probe confirmed the buffer was retained with a live table before and reclaimed after.

`6375738177` adds `cover.leaf` for trees actually standing, including mapped woods and riverside trees in a climate that could not support them by itself. The value uses the spot’s 30-day temperature with the picked season’s evergreen, moisture and winter values. `season.leaf` still includes the fit factor. `6b22e53364` completes that change. The survey’s previous daily bound of 0.06 did not cover the new leaf value at w05. The test bounds its change using the maximum slope of the 6 °C ramp plus changes in moisture and winter. Other day and cell limits are unchanged.

The Cwb blend has checks in both hemispheres. The new field test records the one-way rule that a summit pick can bar inferred fields even on a warm valley floor. Mapped farmland still wins.

The repair removed the duplicate rain and colour calculations, unused import and two ineffective checks. Known minor duplication remains in the winter ramps, seasonal halves, stream handling and some test fixtures and continuity helpers.

**Open before release.** CRU terms are recorded in two versions (OGL and ODbL). Mapterhorn regional terms for the heights are unconfirmed. Meet the stricter version by retaining attribution, a database notice with a link and a readable copy of the table on request. Confirm the terms before any release containing the table. The source notice is in the generated `THIRD_PARTY_NOTICES.md` and the dashboard’s compressed copy. The table is embedded in the six platform-specific `ws-mcp` executables and travels with those executables in runtime archives and Desktop packages. The frontend loads it on request.

Following the repair, typecheck and all 140 climate and season tests passed. The 84 offline comparisons passed again and the board stayed unchanged. Two sweeps over all 67,420 land cells found zero errors. One checked ratings and shares at equal height. The other compared each spot’s tree fit with a direct pick, alternating 100 m and 3,400 m by land-cell index (tolerance 10⁻⁹).

At `91b7f08c44`, `npm run verify` passed with 8,688 passing, six unrelated skips (alert DOM, telemetry, remote chat palette and three Chromium controls) and zero warnings. Package assets and the notice generator passed their checks. All 29 notice generator tests, 14 selected dashboard tests and the release staging test passed. A local `CGO_ENABLED=0 go build ./cmd/ws-mcp` contained all 536,153 table bytes and all 10,687 notice bytes verbatim. None of the 106 JavaScript bundles contained the table. Only `gallery-scenery.mjs` differed from the base (2,236,529 bytes).

A fresh correctness review of `4a5844aa2b..91b7f08c44` closed the elevation finding and the standing-tree leaf issue. No Critical or Important findings remain. Phase 3 awaits the Owner’s W1 round 2 review.

### Phase 3: Values corrected by round 2

Leave this phase open after Phase 2. Start only after the integration lead has shown the Owner every W1 round 2 place and recorded the findings in `261227-research-scenery-earth-elements` (epic decision 10009). Take over the corrected values, with a list of every changed number and its reason. Then remove the word provisional.

Verification: the expected results of Phase 2 are renewed; the Korean places stay as accepted; check the integration lead’s second fresh sample with at least one place each in groups 4 and 6 for rules fitted to the first twelve. Compare the supplied Korean captures side by side with the accepted baseline, without drawing in this ticket.

Not in this ticket: any drawing, plot sizes, field layout, seeded paddy selection and field appearance, the shapes of trees and houses.


## Resolution (2026-12-28)

Dropped on 2026-12-28 with its epic `261227-epic-scenery-any-place-on-earth`: the Owner stopped the real-earth landscape work in Werkschaft and handed it over to another project, (395)=a. The epic's Resolution holds the decisions (394) to (397) and the state at the stop.

Phases 1 and 2 had landed (c54ab36912) and shipped in v0.57.1, but no screen used them. Their code was removed in `261228-chore-scenery-remove-unused-earth-code` (merge 5625fa109e), (396)=a. `climate.csv` and `README.md` in `agents-plugin-tool/frontend/earth-climate-v1/` stay, because the shipped notice links to them. Phase 3 was never started.
