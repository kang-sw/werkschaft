---
title: "지구 풍경: 기후 표, 실제 날짜의 계절, 지도에 없는 땅의 모습"
parent: 261227-epic-scenery-any-place-on-earth
blocked-by:
  - 261227-feat-scenery-earth-place-data#phase1
related:
  261227-feat-scenery-earth-ground: its Phase 3 is the first user of the ground kinds and colours
  261227-research-scenery-earth-elements: holds the test places, their climate values and the results of round 1
---
# Earth scenery: climate table, season by the real date, and cover of unmapped land

## Background

Climate decides what every other land child draws. In round 1 of the test on 12 random places it was by far the largest gap:

- Korean winter season and plants: wrong in 12 of 12.
- Fields where the map has none: 11 of 12, in seven places 77 to 91 % of all land.
- Forest by the steepness rule on bare dry mountains (w07, w09). A mapped glacier that is never read (w10).

This ticket gives one module of pure functions. Climate, date, height, slope and map go in; season, plants, ground kind and colours come out. It draws nothing itself.

**All numbers under "Provisional rules" are guesses, except where noted. Round 2 of the test corrects them. Until then no other ticket may treat them as settled.**

## Decisions

- **Own table, two values** (310)=a. 12 monthly mean temperatures and 12 monthly rain sums per land cell, from CRU TS 4.09. Rejected: a ready map of climate classes, because a class does not say whether there is snow or leaves today, and (306) asks for the season by the real date. The class is calculated from the values.
- **Grid of 0.5 degrees.** Measured on the ten years 2011 to 2020:

| Grid | Land cells | In memory | Shipped, brotli |
|---|---|---|---|
| 0.5 degrees | 67,420 | 1.65 MB | 0.45 MB with differences between neighbours, 0.73 MB without |
| 1 degree | 18,316 | 0.45 MB | 0.15 MB |

  0.3 MB buy half the distance to the nearest cell, which counts at coasts and in mountains.
- **Values, not classes, drive the picture,** so that no border between climates shows. The ten groups below are only names and centres of the table. Rules must not switch hard at one value.
- **Map first.** Mapped sand, rock, ice, wetland, farmland, orchard, wood and dry water beat the rules here. Town honours mapped building colours before its regional defaults.
- **One owner per value (318)=a.** Climate supplies snow and ice conditions for buildings. Town resolves the region and owns the shared style table for preparation and drawing. It alone chooses building colours, roof forms, storeys, yard and roof objects, road paint and traffic side.
- **Unmapped land is not farmland by default.** It gets the ground of its climate. Rejected: the present rule "flat and low is field, steep is wood".

## Constraints

- The licence is settled before the table ships. The page of version 4.09 says Open Government Licence, the overview page says Open Database License with share-alike. If it is share-alike, the table ships as its own file with notice and link, like the map data.
- No request at run time. The table is part of the app.
- No place name and no number for one place. The one rule by position, the box for paddies, is named as such.
- Korea in December must give the accepted values.

## Prior Art

- `real/draw-world-places.mjs` on `scratch/real-town` calculates the class from 24 values.
- Compared with NASA POWER at the 12 places, before any height correction: yearly mean temperature within 2.8 degrees. Rain in dry places differs more (w08: 108 mm against 28 mm a year, both desert).
- Coverage (measured): land cells from 55.75 south to 83.75 north. Hawaii, Azores, Reunion, Jeju, Easter Island, Tristan da Cunha, Maldives and Svalbard have a cell within 31 km, the 12 places within 32 km.

## Provisional rules

### What the rules read

| Value | How | Used for |
|---|---|---|
| `T30` | mean temperature of the last 30 days, from the monthly values, at the height of the spot | snow, leaves, ice |
| `R60` | rain of the last 60 days | snow, green or dry grass, river level |
| `Tmax`, `Tmin` | warmest and coldest month | tree line, plant kinds |
| `A` | yearly rain / dryness limit of Koeppen. Limit at or below 0: not dry | desert, steppe, forest |
| `Rw` | rain in the months warmer than 5 degrees | whether trees can stand |
| `dry` | months in a row with less than 40 mm before the date | dry grass, leaves in the savanna |

`A` below 0.5 is desert, 0.5 to 1 steppe, above 1 there can be forest. That is the definition of the classes, not a guess.

### For all climates

- **Trees can stand** where `Tmax` at that height is at least 10 degrees (usual definition of the tree line), `A` is at least 1 and `Rw` is at least 150 mm (guess, needed for w09). Mapped woods are always drawn; only their kind and height follow the climate.
- Steep ground is wood only where trees can stand. Elsewhere it is rock and scree.
- Too dry for trees: ground and plants of group 7. Trees by rule only within 60 m of a mapped river, in gardens and in mapped woods.
- **Leaves:** trees that drop them for the cold are green above `T30` 10, bare below 5, thin and yellow between. Trees that drop them for drought are bare after 4 dry months.
- **Snow** where `T30` is below -1 and `R60` above 15 mm. The snow line is the height where `T30` is -1. Patches over 200 m of height, fewer on sunny slopes and above 45 degrees. Snow on trees below -4.
- **Ice for good** where `Tmax` is below 0, or where ice is mapped.
- **Sunny side** is the slope that faces the equator.
- Lakes and slow rivers freeze below `T30` -6. `intermittent` water is dry ground unless `R60` is above 150 mm.

### Ten groups

Plant kinds: broadleaf that drops its leaves (B), evergreen broadleaf (E), conifer (C), palm (P), shrub (S). At most three per place in the picture.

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
- Desert floor: mapped sand is sand, with dunes where it is wider than 1 km. Flat without a mapped surface is gravel. Steeper than 20 degrees is rock.

### Fields

- Only where the map says farmland, or on flat low ground beside mapped villages where `A` is above 0.7 and `Tmax` above 12. Never by rule in groups 1, 2, 8 and 10.
- Plot size comes from mapped outlines or the net of tracks, not from the climate. A net of 800 m and more gives fields of 400 x 800 m without banks.
- Paddies only where the wettest three months bring more than 400 mm at more than 20 degrees, the ground is flatter than 2 %, and the place lies between 65 and 150 degrees east and south of 46 north. Film rows, bales, greenhouses and narrow ridges only together with paddies.
- State: `T30` below 5 earth, stubble or pale rows; 5 to 12 low green; above 12 with `R60` above 60 mm tall green, then yellow in the driest following month; dry: earth and straw.

### Climate effects on buildings

Use the same snow and ice conditions as the surrounding ground. The regional appearance trial in W1 round 2 belongs to town. Keep all architectural and street details out of the climate groups.

## Phases

### Phase 1: Table and season

Make the table with a script that is kept in the repository, and the functions that read it.

- Averages over 30 years. One byte per value. One more byte per cell for its mean height, taken from coarse height tiles, because the CRU files hold no heights.
- The temperature is moved from the height of the cell to the height of the spot by 6.5 degrees per 1,000 m.
- Gaps: the nearest cell up to 200 km (guess). Beyond that, south of 60 degrees south is ice with a temperature from latitude and height; any other point uses a rule by latitude.
- Functions for the values in the first table above, for any date and height.
- The licence question is settled and the notice written.

Verification: a table test for the 12 places and three capitals on four dates; points at sea, on the date line, at both poles and on a small island; no jump between two neighbouring days or cells larger than their values explain; shipped size at most 0.6 MB.

### Phase 2: What covers the land

Build the rules above as one module that every child asks: ground kind, share of plant kinds, whether trees can stand, snow, ice, state of the fields, land and water colours, and climate effects on buildings.

- Each answer comes with its reason (map or rule), so that a picture fault can be traced.
- All numbers stand in one table, so that round 2 can change them without touching code.

Verification: expected results for the 12 places and three capitals on four dates, among them no fields and no forest at w07, w08, w09 and w10, ice at w10, evergreen wood at w01 and w03. Korea in December gives the accepted values. The same place in January and July differs where it should, also south of the equator. Check that the climate output contains no regional style fields and needs no region lookup.

### Phase 3: Values corrected by round 2

Starts when round 2 of the test has been shown to the Owner. Take over the corrected values, with a list of every changed number and its reason. Then remove the word provisional.

Verification: the expected results of Phase 2 are renewed; the Korean places stay as accepted; the second fresh draw with at least one place each in groups 4 and 6 shows whether the rules were bent to the first twelve.

Not in this ticket: any drawing, the layout of field plots, the shapes of trees and houses.
