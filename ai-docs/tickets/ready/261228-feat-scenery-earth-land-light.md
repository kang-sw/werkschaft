---
title: "지구 풍경: 땅의 빛 계산을 TypeScript로"
parent: 261227-epic-scenery-any-place-on-earth
related:
  261227-feat-scenery-earth-light: this was its Phase 1, and its other phases build on it
  261227-feat-scenery-earth-ground: the pictures of its Phase 1 need this
  261227-research-scenery-earth-elements: the measured light elements
  261227-chore-frontend-builder-rust-toolchain: owned by Main, decided after this
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 722bff26b3639d5b
promoted: 2026-12-28
---
# Earth scenery: light of the land in TypeScript

## Background

Mountains need sun shadow, open sky and bounce light before a place can be drawn. In the trials a Rust program did this. Develop has no Rust in the frontend, and the epic wants none if TypeScript is fast enough. This ticket answers that question (trial T2) and lands the calculation as a module.

It was Phase 1 of `261227-feat-scenery-earth-light`. That ticket stays the owner of everything else about light: the kept picture, time of day, cloud shadow and the clock.

**Nothing is measured in TypeScript yet.** The Rust version took 1.55 to 2.04 s for everything and 0.10 to 0.40 s for the sun shadow alone, in WASM, one thread, on the desktop, for three places of the invented world.

## Decisions

- **Nothing is prepared before release, and no light is stored.** Every place is made after the user picks it.
- **The three parts are reported apart:** sun shadow, open sky, bounce light. Open sky does not change with the sun.
- **A later version on the graphics card must fit without a change of structure,** (85). The epic gives this duty to this child.
- **Rust does not come back by itself.** If this fails, it is a question for the Owner together with (91), (93) and (95).
- **Version A first.** Version A of the land light is used if it keeps 5 s, 30 MiB and 1 %. B and C are then not written. Phase 1 measures it (329). Rejected: writing B or C beside a version A that already keeps the limits.
- **One call with typed arrays,** as in Phase 1 (332). Rejected: a special path for a later graphics card version.
- **Every version meets the 1 % rule against the reference,** also B and C. A version that is fast enough but misses it is out (353). Rejected: a looser rule for the simpler versions.
- **A product module with its tests lands on develop,** without a caller and without any visible change. The caller comes with the next light phase (354). Rejected: a measurement alone.
- **Inputs:** one small made-up test terrain in git, small enough for the test suite, plus the three large inputs by checksum with the command and commit that make them (355). Rejected: large files in git.
- **The reference is `light_step()` at `8fd106cd24`,** the version made for speed, with smaller inputs. It holds only if the comparison in step 3 of Phase 1 shows no visible difference to the full calculation that lit the accepted pictures (356). Rejected: the full calculation as the reference from the start.
- **The expected result of the small terrain** comes once from a copy of `light_step()` in which only the four grid sizes are changed, because the reference as it is cannot run on a small terrain (357). Rejected: values worked out by hand.
- **Grid sizes and spacings are inputs of the call.** The ground child has not fixed its grids yet, and real places used other ones (358). Rejected: constants as in the reference.
- **The 1 % counts light cells that the picture uses.** That needs no graphics card, so the Mac half can decide it (359). Rejected: pixels of a drawn picture.
- **Missing heights are never height 0 (363).** The call and its tests carry the epic's existing missing-data invariant, including the finite `HeightGrid.noData` sentinel. Rejected: treating a missing sample as zero-height terrain. Evidence: the epic, Technical decisions, Missing data is normal; `place.ts#L20-L33` on `cc98bb88f0`.

- **The 1 % is a per-place share of used light cells (364).** Pool all four levels and count each used cell once when any output byte differs by more than 8. Rejected: pooling different places, counting bytes instead of cells, or counting unused support cells. This makes (359) checkable without a drawn picture.

## Constraints

- At most 5 s in the slowest run, one worker, on the Mac and on the desktop.
- Working memory at most 30 MiB, results not counted. Heights as 32-bit numbers take 18.3 MiB. The reference holds four more numbers per light cell for the sunlit ground, another 18.3 MiB (both calculated). A port with the same layout breaks the limit.
- No `SharedArrayBuffer`.
- Hand-made scenes and the shared sky modules do not change.
- No large file goes into git.
- In JS tests waits are condition-based. No test asserts elapsed time. Times are measured by hand and written into the Result.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`)

## Prior Art

All paths are under `agents-plugin-tool/frontend/scratch-terrain/` on `scratch/real-earth`, read at `8fd106cd24`.

### The reference

`light_step()` in `sim/main.rs#L490-L544`. For the browser, `simwasm/make.py` turns the same source into WASM, and `simwasm/run.mjs` runs it.

```sh
terrain-sim <dir> <sun x> <sun y> <sun z> light=1 dirs=16 snowy=<snowy of meta.txt>
```

`up=` adds degrees to the height of the sun.

**Grids.** The sizes are fixed in the code. Only the first spacing comes from `meta.txt`. With 64 m:

| Level | Heights | Light, half of it | Origin, from `u0`, `v0` of `meta.txt` |
|---|---|---|---|
| 0 | 768 x 416 at 64 m | 384 x 208 at 128 m | `u0`, `v0` |
| 1 | 768 x 416 at 32 m | 384 x 208 at 64 m | half of both |
| 2 | 1536 x 832 at 16 m | 768 x 416 at 32 m | half of both |
| 3 | 2304 x 1248 at 8 m | 1152 x 624 at 16 m | 0.375 of both |

**Inputs.**

| File | Content |
|---|---|
| `kept0.u16` to `kept3.u16` | heights: (metres + 3000) x 8, rounded, curvature of the Earth already taken off |
| `use2.u8`, `use3.u8` | weight of levels 2 and 3 per cell, 0 to 255. 0 = the picture does not use the cell |
| `meta.txt` | `dx`, `u0`, `v0`, `yaw`, `snowy` |
| command line | direction to the sun, number of directions, snow line |

**Result.** `hl0.bin` to `hl3.bin`, 5 bytes per light cell, 5.7 MiB together: bounce light red, green and blue (255 x square root of 4 x value), open sky, sun shadow. The comment in the code also names `hs*.bin`. No such file is written.

Cells without their own value have level-specific fallbacks: levels 2 and 3 interpolate the previous coarser light level; level 1 uses `[0, 0, 0, 230, 255]`. Level 0 takes level 1 inside its grid and the same constant outside. Evidence: `sim/main.rs#L536-L541` at `8fd106cd24`.

**The method.** The sun shadow walks towards the sun with growing steps and gives a soft edge. Open sky and bounce light walk in 16 directions, steps growing by 1.33, up to 5 km, and add up what the horizon opens and hides.

### Real places do not write these inputs

- `kept*` and `use*` come only from the path of the invented world (`keep=1`, `sim/main.rs#L789-L790`).
- Real places have finished heights in `d0.f32` to `d3.f32`: four grids of 2304 x 1248 cells at 24, 8, 4 and 2 m.
- The accepted real pictures were lit by the full calculation (`direct=1`, `finish()`), not by `light_step()`. It took 11 to 13 s with all threads.
- So a small script has to take samples from `d*` onto the four grids above and write `kept*`, `use*` and a new `meta.txt`. It does not exist yet. The reproducible input recipe records which source grid supplies each target grid, its sampling method and the resulting `u0` and `v0`; these fixture values do not replace the variable call inputs of (358).
- The reference use weights come from `seen()` and `weight()` (`sim/main.rs#L474-L483`, `#L702-L712`, `#L789-L790`), with `a8=0.84`, `r16=11000` and `r8=8500` (`desk10.sh#L6`). The angular test uses `atan2(abs(u), v + 700)`, has no angular cutoff within 900 m, and gives level 2 another 0.03 radians. Visibility dilation and blur use grid-cell counts, not a fixed 220 m distance.

### The three large inputs

| Name | Place | Sun |
|---|---|---|
| `f1` | Donggang, valley | `-0.53457 0.69466 -0.48133`, 44 degrees high |
| `valley30` | Sils, high mountains, 30 m heights | the same with `up=-34`, so 10 degrees high |
| `ywtown` | Yeongwol, flat ground and hills | `-0.68903 0.37461 -0.62041`, 22 degrees high |

Made again on 2026-12-28 at `8fd106cd24` with Node 25.9.0 on the Mac, one run per place, 5 to 74 s:

```sh
node real/prep.mjs <source folder> realin real/views.json <name>
```

Checksum of a place, run in `realin/<name>`: `shasum -a 256 d?.f32 meta.txt | shasum -a 256`

| Name | Checksum |
|---|---|
| `f1` | `02f73d4e5c66c88c333b758c0ca5966f23e48766103025acd92100fa0f86ae36` |
| `valley30` | `ccfd0ae6bebcd2a9bfa134749556440fd292b94d4d6dde09466a6e80bb11ff66` |
| `ywtown` | `603281bc814fac1ec4c8c7d514a920e1139ac1da1b42483753f45f2c50faa817` |

- A second run of `valley30` gave the same heights at 24 m and 2 m.
- Older copies of `f1` and `valley30` from 2026-12-27 differ slightly: at most 0.08 % of the cells by more than 5 cm. Do not use them.
- **The source folder is `ai-docs/assets/captures/261227/earth-land-light-source/` in the main checkout on the Home Mac.** It is on this Mac only, untracked, and must never be committed. It holds the 8 files that the script reads for these places, 146 MB, with `SHA256SUMS` and a `README.md` that names source, licence and box of each file. Keep it until this ticket is done.
- If the folder is gone:
  - Download the Copernicus GLO-30 height tiles N37 E128, N46 E009 and N46 E010 again from `https://copernicus-dem-30m.s3.amazonaws.com/`, into folders whose names start with `dl-cop`.
  - Request the five OpenStreetMap extracts again from `https://overpass-api.de/api/interpreter`:

    | File | Content | Box, degrees N, degrees E | Data state, 2026-12-27 UTC |
    |---|---|---|---|
    | `dl-osm/water.json` | lakes, rivers | 46.30-46.62, 9.55-10.05 | 02:58:35 |
    | `dl-osm-yeongwol/water.json` | lakes, rivers | 37.02-37.42, 128.10-128.75 | 03:23:05 |
    | `dl-osm-yeongwol-land/land.json` | wood, fields, homes | 37.05-37.39, 128.31-128.75 | 03:56:35 |
    | `dl-osm-town-yeongwol/town.json` | town shapes, all tags | 37.145-37.225, 128.40-128.53, water and large roads wider | 04:45:31 |
    | `dl-osm-donggang-fields/all.json` | roads, buildings, land use, waterways, all tags | 37.16-37.31, 128.42-128.60 | 05:32:21 |

  - The exact request texts were not kept, so new extracts differ from these files. Then set the checksums above again and make the reference again from the new inputs.

### On develop

- The place reader is in `agents-plugin-tool/frontend/src/scenery/earth/`. Its heights are `HeightGrid` in `place.ts`.
- A module there reaches a bundle only if an entry imports it. The build makes one bundle per top-level file of `src/`.
- `worker-main.ts` and `worker-source.ts` in that folder show how a worker is bundled.

## Prior Decisions

- 261227-epic-scenery-any-place-on-earth (2026-12-27, Cross-Child Decisions): "Preserve the ability to attach GPU acceleration to generation later without structural change" - bearing: constrains
- 261227-epic-scenery-any-place-on-earth (2026-12-27, Cross-Child Decisions): "No Rust if T2 passes." - bearing: constrains

- 3d0a83dddc (2026-12-27, commit): "The sketch is a separate discriminated stage. Consumers get geometry, classifications and credits without transport keys or raw source tags." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new module and tests in `agents-plugin-tool/frontend/src/scenery/earth/` |
| scope.surface | internal | no caller, no daemon, no page |
| scope.new_public_symbol | no | one exported call inside the frontend, in no bundle |
| scope.new_type_contract | yes | inputs and result of the call, used later by the light and ground children; `place.ts#L20-L33` defines the existing height/noData boundary |
| scope.test_surface | new-files | new TypeScript test beside the module |
| complexity.reuse_points | confirmed | method of `sim/main.rs#L490-L544` at `8fd106cd24`; source read from Git in this sparse checkout |
| complexity.side_effect_risk | low | nothing calls it |
| risk.correctness | high | port between languages, compared by number with the reference |
| risk.fit | high | speed and memory in TypeScript unknown |
| risk.test | moderate | the reference runs only on its fixed grids, large inputs are outside git |
| risk.security_or_contract | low | no network, no store, no setting |

## Phases

### Phase 1: Port, compare, measure

Waits for nothing.

1. Write the script that samples a real place onto the grids of the reference. Reproduce the reference use weights from `seen()` and `weight()` with the parameters cited in Prior Art; the former 220 m and 48 degree description was approximate. Record the source-to-target sampling and grid origins in the input recipe.
2. Run the reference on the three inputs, native and as WASM. Commit the small made-up terrain of (355) and its expected result from a copy of `light_step()` with only the four grid sizes changed, as (357) requires. Keep the copy and generation command reproducible.
3. **Check the reference before anything is ported.** Run the full calculation (`direct=1 dirs=16`) on the same three places with the same sun and snow line. It writes `light0.bin` to `light3.bin` (bounce light and open sky, coded as in the reference) and the sun shadow as the fourth byte of `m0.bin` to `m3.bin`, on the grids of the real place. The full `finish()` reads `<dir>/../sun.txt` before the command-line sun and does not apply `up=` (`sim/main.rs#L898-L908`). Run it in an isolated input tree without that parent file and pass the effective sun vector explicitly, including the 10-degree sun for `valley30`, so both calculations use the same sun. Read the results at the centres of the light cells. Report the share of light cells that differ by more than 8 of 255, and show the light of both side by side. **Stop here and report** if one can see a difference, because then the reference itself is the question.
4. **Version A,** plain port: 16 directions. One round of tuning. If it keeps all three limits (5 s, 30 MiB, 1 %), the answer is found, and B and C are not written.
5. **Only if A misses a limit, version B:** 8 directions. No tuning.
6. **Only if A misses a limit, version C:** open sky on a grid half as fine, bounce light by formula from the sunlit ground within 500 m. No tuning. Record C's direction count and formula. If both B and C pass, the implementer selects the shipped version from the recorded measurements and states the choice and reason in the Result.
7. Put the calculation behind one call and prove the boundary with a second dummy backend in the test. Document its output for a missing-height cell and a missing sample during a horizon walk, and pin that behavior in the call-boundary tests under (363).

The module goes to `agents-plugin-tool/frontend/src/scenery/earth/land-light.ts`, beside the place reader it will be fed from.

**Verification**

- The comparison of step 3, with its numbers and pictures.
- The committed small terrain and expected result from step 2 pass as an automated module test using the same 1 % share and more-than-8-of-255 cell rule of (353) and (364).
- Missing-height call-boundary checks: a finite `noData` sentinel is never treated as height 0, and valid zero and negative heights remain valid.
- Three fresh starts per place, for every version that was made, in a worker of a headless browser. Report the middle and the slowest run, the three parts apart, and what else was running.
- Share of cells that differ from the reference by more than 8 of 255, per place and version made. The limit is 1 %. Under (364), pool the picture-used cells of all four levels per place. Count a cell once if any of its five output bytes differs by more than 8. Derive and record the draw-use mask for levels 0 and 1 as well as 2 and 3 from the reference coverage and weight rules; exclude unused cells and cells computed only as horizon-walk support. Report each level's numerator and denominator as well as the pooled share.
- Working memory per version made, with the measurement method and included allocations recorded; results remain excluded under Constraints.
- Pictures of the light alone for the reference and every version made, all shown. Gullies and wall feet stay dark, and shade does not turn navy blue.
- `npm run --prefix frontend verify` passes, and the built bundles are the same as before.

**Condition of the Result, not of the start.** Both halves are jobs for the processor only. The desktop half can run at any time. The Mac half runs only after the lead's word, because the Owner works on that machine. The Result is complete only with the numbers of both.

**Stop:** if no version keeps all three limits (5 s, 30 MiB and 1 %) on one computer, report and stop.

## Not in this ticket

- The kept picture, contact light, time of day, moon, cloud shadow and the clock setting: `261227-feat-scenery-earth-light`.
- Drawing the light on the ground: `261227-feat-scenery-earth-ground`.
- Shadows of houses and trees.
