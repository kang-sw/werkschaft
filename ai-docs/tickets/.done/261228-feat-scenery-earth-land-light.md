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
completed: 2026-12-28
---
# Earth scenery: light of the land in TypeScript

## Background

Mountains need sun shadow, open sky and bounce light before a place can be drawn. The first trial (T2) failed to meet 5 s and 30 MiB together in TypeScript. The Owner answered the resulting question in (376)=b. This ticket lands the TypeScript module with three workers and measures it against 5 s and a temporary 120 MiB working peak.

It was Phase 1 of `261227-feat-scenery-earth-light`. That ticket stays the owner of everything else about light: the kept picture, time of day, cloud shadow and the clock.

The earlier Rust version took 1.55 to 2.04 s for everything and 0.10 to 0.40 s for the sun shadow alone, in WASM, one thread, on the desktop, for three places of the invented world. The TypeScript evidence below separates the completed one-worker calculation, sampled timings and forecasts from the pending three-worker measurements.

## Decisions

- **Nothing is prepared before release, and no light is stored.** Every place is made after the user picks it.
- **The three parts are reported apart:** sun shadow, open sky, bounce light. Open sky does not change with the sun. For the joint sky and bounce walk, measure sky alone in a separate diagnostic and label the difference as an estimate of bounce cost (372). Rejected: calling the anchor and rebuild timings sky and bounce.
- **A later version on the graphics card must fit without a change of structure,** (85). The epic gives this duty to this child.
- **Owner (376)=b, remote chat, 2026-12-28 16:12 KST.** “네 무방합니다. 메모리 제약은 일시적인 스파이크는 널널하게 ㅇㅋ” Option b keeps TypeScript and 5 s, with three workers and up to 120 MiB while calculating. The Owner allowed latitude for short memory peaks. The lead told the Owner that steady memory limits in other tickets remain unchanged. Rejected options were (a) Rust/WASM with two workers and 90 MiB and (c) TypeScript with one worker and 10 s.
- **Port `t9ab` directly in TypeScript (329), amended by (376)=b.** The method stands. The old memory limit and tuning sequence are superseded in Prior Decisions. The Rust question was asked and answered. Rust and WASM stay out of the product calculation. Keep the finished-picture gate under (353), (359), (364) and (365)=a unchanged.
- **One call with typed arrays,** as in Phase 1 (332). Rejected: a special path for a later graphics card version.
- **Every candidate passes the finished-picture gate against full `finish()` (353).** Fail the numeric check above the share limit. Fail the visual check on any connected area visible in the 8× difference except the strip named in (364), or any visible ring, checkerboard or pattern. Used light-cell counts serve only as diagnostic guides.
- **A product module with its tests lands on develop,** without a caller and without any visible change. The caller comes with the next light phase (354). Rejected: a measurement alone.
- **Inputs and pinned hashes (355).** Keep one small made-up test terrain in git for the test suite. Record the three large inputs by verified manifests covering exact full inputs and outputs, including `w?.u8` and bare Mac `ywtown`, plus native `t9ab` output SHA256 hashes for `hl0.bin` to `hl3.bin`. The separate TypeScript pins come from `04f88424bc` under (379). Native and WASM differed by 0, 4, and 1 bytes (max 1). No large files enter git.
- **The reference is exact full `finish()` at `8fd106cd24` (356).** Run it in an isolated input tree with explicit effective suns and no parent `sun.txt`. Original `light_step()` failed step 3 visibly and stays as legacy evidence only, with no circular reference.
- **The expected result of the small terrain** comes once from a copy of `light_step()` in which only the four grid sizes are changed, because the reference as it is cannot run on a small terrain (357). Rejected: values worked out by hand.
  This records the historical `light_step()` fixture from `3697ab63c4`. See Phase 1 step 3 for the separate port test.
- **Grid sizes and spacings are inputs of the call.** The ground child has not fixed its grids yet, and real places used other ones (358). Rejected: constants as in the reference.
- **Compare finished matched pictures on one desktop GPU (359).** Draw both pictures in one run at one recorded drawing commit with the same switches, camera, scene, and graphics card, differing only in light files, near ground off, `1652x960`. Lead arranges drawings for the implementer on `wsl-build` with limiter using the scratch drawing tool outside `develop`. An offline numeric check compares the two picture files without GPU. Mac does not run the graphics test. CPU checks run apart from the graphics check. Keep visible-cell diagnostics and masks as guides only.
- **Missing heights are never height 0 (363).** The call and its tests carry the epic's existing missing-data invariant, including the finite `HeightGrid.noData` sentinel. Rejected: treating a missing sample as zero-height terrain. Evidence: the epic, Technical decisions, Missing data is normal; `place.ts#L20-L33` on `cc98bb88f0`.

- **Per-place pixel share and visual review (364).** Pool the whole `1652x960` picture per place and count each pixel once when its largest absolute RGB channel difference against full `finish()` exceeds 8 of 255. Maximum nominal share is 0.05 % per place. The lead inspects the 8× amplified absolute RGB difference for visible areas and patterns (370), as required by (365)=a. Counts of adjacent pixels alone do not establish visibility. Until the separate town wall repair lands, expect one exempt strip of at most about 165 pixels in Yeongwol at `1652x960` (x 948–963, y 776–791) because the wall reads one ground point, count all its pixels in the share and fail every other visible connected area. Fail any visible ring, checkerboard or pattern. The accepted examples include a separate 29-pixel group in Yeongwol and a 35-pixel group over 3/255 in Donggang. Neither group sets a size threshold.

- **Diagnostic source (369).** Preserve the pinned `t9ab` edits and generation recipe below. They identify the 8-direction fallback and the five channels supplied to the drawing. Rejected: using unmodified `light_step()` or the 16-direction `t8` fallback.
- **Height packing (371).** Select one storage offset per place in whole 1/8 m steps and check the range before conversion. Rejected: applying the trial's fixed offset to every absolute elevation, which wraps heights above 5,191.875 m.
- **Picture input checks (373).** Reject missing, unreadable or wrong-size images before calculating the fraction. Rejected: accepting comparisons with a different denominator.

- **Preparation check (374).** Compare prepared heights and visibility weights with the native files before porting the walk. Rejected: relying only on the small fixture, which supplies weights.
- **Curvature input (375).** Pass the effective curvature radius in metres alongside eye height and snow line. Rejected: hard-coding the residual radius used with the already curved trial grids.

### Lead technical decisions implementing (376)=b

- **Time and space (377).** Apply (367) from caller grids to returned bytes, including worker startup and the final fill. Measure one combined concurrent working peak across the caller's calculation, transport and all workers. Record memory before the call, at that peak and after worker termination to show that temporary memory was released.
- **Division of work (378).** The primary holds the originals and the two helpers have full copies of what they read under (382). Divide receiver rows into strips for sun first, then for gather. Start around 16 rows. The implementer measures queueing versus fixed bands, strip height and whether the first worker both assigns and calculates work, then chooses the arrangement. The two fixed halves of `ywtown` required about 39 million and 78 million gather samples.
- **Byte comparisons (379).** Against native `t9ab`, allow an absolute difference of at most 1 per byte under (368) and require zero differing sun bytes. Record the total difference count without a limit on that count. Within TypeScript every cache size, worker count and strip order must match the one-worker result byte for byte. Change the separate TypeScript hashes in (355) only with the lead's explicit approval.
- **Stop (380).** Report and stop on a 5 s acceptance miss or any 120 MiB miss on either host under (385). No fourth worker, higher limit or lower picture quality without the lead's approval.
- **Timing windows (381).** The lead names one quiet window on each host. Run three cold starts of the entire three-worker calculation per place on each host. No extra Mac starts or Mac graphics test.

### Lead clarifications, 2026-12-28 16:40 KST

- **Input ownership (382).** Keep (332) and `land-light-types.ts#L15`. The primary worker is the caller and holds the original height and water grids throughout the product call. Helpers receive copies of the data they read. Never detach a publicly retained view. A helper failure cannot lose the originals. Rejected: moving the caller's buffers out and back through a private call adds failure states without saving memory.
- **Peak measurement (383).** Gate the combined size of all concurrently live calculation buffers, including short arrays and messages in flight. Count a moved backing buffer once through transfer and both copies of a clone while both are live. Record process and heap readings alongside the buffer readings as release evidence. Rejected: gating process growth, which includes engine and code fluctuations.
- **Whole scene (384).** Report the simultaneous total including the caller grids and output to ground Phase 1. The parent epic's (84) and (89) cover the scene opening. This ticket makes no ruling on that budget. Rejected: declaring a whole-scene exception here.
- **Acceptance runs (385).** Choose the layout and scheduling before the quiet windows. Earlier diagnostics inform the choice. Apply the 5 s limit to the fixed three-worker acceptance runs on each host. Stop immediately on a 120 MiB miss in any run. Rejected: using diagnostic times to decide acceptance.

### Technical checks from design review

- **Diagnostic order (386).** Use wall time for the concurrent phases so the estimate under (372) compares like intervals. Probe memory during the timed calculation. Run the sky-only diagnostic after receiving the timed output in the same workers, then end the workers and check release. Rejected: adding worker durations together or starting an extra Mac run.
- **Worker failures (387).** Reject the call with an explicit error and terminate every helper the call started on startup, execution or message failure. Rejected: waiting indefinitely for a lost strip. The caller under (354) handles cancellation of superseded requests under the epic's (10008).
- **Preparation guard (388).** Retain the existing preparation-only guard and test for oversized grids (`land-light-prepare.test.ts#L187-L197`). Rejected: raising its per-allocation allowance to the combined budget, which must also cover the other workers and transport.
- **Browser hashes (389).** Check the one-worker pins in desktop Chromium before comparing strip results to distinguish a host difference from a scheduling difference. Rejected: attributing any mismatch to the split without checking the browser reference.
- **Worker lifetime (390).** The test page owns the primary. The product call owns only its two helpers. On return or rejection end its helpers and drop all references to scratch storage, including the arena, even if the primary stays alive. The test harness owns the diagnostic extension in (386) and terminates its primary after cleanup. Rejected: ending the caller on helper failure would lose the retained inputs.
- **Helper source (391).** The outer page build imports the helper through `worker-source:` and passes the bundled script text to the primary at startup. Keep this setup outside the typed grid call. Rejected: a nested `worker-source:` import inside the primary, because the inner esbuild invocation has no such plugin (`agents-plugin-tool/frontend/build.mjs#L149-L181`, `#L264-L278`).
- **Full arrays (392).** Use one worker for the separate full-source diagnostic. The three-worker calculation uses capped caches. Rejected: triplicating all source planes adds three more RGB levels per worker and would exceed 120 MiB.
- **Test setup (393).** Within the cold-start timer, the test page transfers its private input buffers once to the primary as startup data before the product call. The primary then owns the original grids under (382). Count the moved grids once as caller input. Rejected: cloning them would add 54.84 MiB of counted work on the trial grids.

## Constraints

- Use three TypeScript browser workers. The slowest complete acceptance run must take at most 5 s on the desktop and at most 5 s on the Mac under (367), (377), (381) and (385).
- Working memory must stay at or below 120 MiB at the combined concurrent peak while calculating and be released when the workers end. Count every copy or conversion, including packing, each scratch array, transport buffer and worker copy. Report the caller's original height and water grids and the returned bytes separately. Never use returned buffers as scratch. Measure the three real places directly. The old 18.3 MiB estimate covered only fixed `light_step()` grids.
- No Rust or WASM in the product calculation, no `SharedArrayBuffer` and no reduction in picture quality.
- Hand-made scenes and the shared sky modules do not change.
- No large file goes into git.
- In JS tests waits are condition-based. No test asserts elapsed time. Times are measured by hand and written into the Result.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`)

## Prior Art

All paths below sit under `agents-plugin-tool/frontend/scratch-terrain/` on `scratch/real-earth`, read at `8fd106cd24`. This section records legacy `light_step()` context only. Its comparison against full `finish()` visibly failed and is replaced by `t9ab` checked against full `finish()`.

### Legacy `light_step()` context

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
- Legacy steps 1 to 3 sampled `d*` onto those fixed grids to write `kept*`, `use*`, and `meta.txt`. Those historical outputs remain context only and do not replace the variable call inputs of (358) or the full `finish()` reference of (356).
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

- **Revision record (366).** Owner (365)=a, 2026-12-28 13:55 KST, supersedes the method and test in (329), (353), (356) and (359) from (361)=a (`2c0b0aed45`) and the counting rule in (364) from `7232592399`. The original step 3 showed visible rings and areas, invalidating the conditional `light_step()` reference. Port `t9ab` directly and compare finished pictures with full `finish()` at 0.05 % per place, with no visible area or pattern except the temporary Yeongwol wall strip. Count the strip in the share. At that point 5 s and 30 MiB still applied. (376)=b supersedes only the latter limit here.
- (332), (354), (357), (358) and (363) stand. The lead added manifests under (355) while retaining the small terrain, large-input checksums, generation commands and commits.
- **Superseded by (376)=b.** The former (329) sequence replaced the A, B and C ladder with one tuning round on `t9ab`. It started with one worker, enlarged the coarser RGB cache within the remaining part of about 3.7 MiB if only time failed, then split sun over two workers (`L0/L1` and `L2/L3`) with one gather if time still failed. A further miss meant stopping. The old question about bringing Rust back with (91), (93) and (95) was put to the Owner after T2. The answer keeps TypeScript.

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
| complexity.reuse_points | confirmed | `land-light.ts#L37-L53`, `shadeSunRows` in `land-light-sun.ts#L85-L106`, `gatherRows` in `land-light-gather.ts#L129-L147` at `04f88424bc`. See Evidence for the native generator and full `finish()` |
| complexity.side_effect_risk | low | nothing calls it |
| risk.correctness | high | all strip orders must preserve the pinned TypeScript bytes. The native sun must match exactly and the finished pictures must pass against full `finish()` |
| risk.fit | high | early forecast of 118 MiB and up to 3.6 s excludes startup and transfer. The calculated 111.615 MiB excludes the original grids and result. Both hosts still need three cold acceptance runs per place and measured release under (383) |
| risk.test | moderate | large inputs stay outside git. At `04f88424bc` the small terrain exercises strips. Three-worker equivalence on real places and the separate desktop picture check remain open |
| risk.security_or_contract | low | no network, no store, no setting |

## Phases

### Phase 1: Port, compare, measure

Waits for nothing.

1. Reuse the original steps 1 to 3 recorded through `937c01a0db` and the subsequent comparison evidence below. Original step 3 showed visible rings and connected areas from legacy `light_step()` against full `finish()`. Do not repeat that legacy check or build a circular reference.
2. Run and verify full `finish()` at `8fd106cd24` with `direct=1 dirs=16`, same snow line, isolated input tree without `../sun.txt`, reading `light0..3.bin` (RGB bounce and open sky) and the fourth byte of `m0..3.bin` (sun shadow). Pass effective `valley30` sun `-0.7318535671098685 0.17365223008053626 -0.6589652944553436` explicitly because `finish()` ignores `up=`. Verify exact manifests of full inputs and outputs including `w?.u8` and bare Mac `ywtown`, and record commands and commits in the input recipe. Preserve the original (357) expectation in `agents-plugin-tool/frontend/src/scenery/earth/fixtures/land-light.json` from `3697ab63c4` with the generation command in `agents-plugin-tool/frontend/land-light-trial/fixture.py` as a record of `light_step()`.
3. Supply the three places' grids as variable call inputs under (358). The worker prepares the heights and visibility weights inside the timed call (367). Four height grids measure `2304x1248` at `24/8/4/2 m`, with the trial datum already subtracted in `real/prep.mjs#L155-L161` at `8fd106cd24`. Use the caller's effective radius `curve` (375) for both `seen()` and height packing. Pass uncorrected, unrounded heights to `seen()` because it applies the supplied curvature itself (`sample.py#L66`). The trial grids already include curvature, so take the residual radius `1e12` m from `meta.txt` (`real/prep.mjs#L161` and `#L188`). Absolute elevations need the full correction using the supplied radius. Apply the water-dependent correction before rounding to 1/8 m, as in `sample.py#L66-L75`. The 3,000 m packing offset fits these trial heights. For absolute `HeightGrid` elevations, separate `noData` first and use (371) so every valid rounded code lies in `0..65535`. Decode to the original height frame for all computations, including reads across levels and comparisons with the eye and snow line. Report an explicit error if the range cannot fit. Never clamp or wrap. Each light grid is half both axes (`1152x624` at `48/16/8/4 m`) with matching origin. Keep `seen()` and `weight()` parameters from Prior Art on the real levels, with `eyeY` from each `meta.txt` (`108.6707124710083` for `f1`, `268.0945167541504` for `valley30`, `330` for `ywtown`) and spare `45`.

   **Small terrain.** For the same small terrain and four grid sizes in `land-light.json` under (355), commit a second expected result beside it in `land-light-t9ab.json`. Apply the T5a, T8 and T9 calculation edits described in Evidence to the unequal grids from `fixture.py`, preserving the fixture's `kept`, `use`, sun, yaw and snow line. Skip the equal-size real-grid substitution in `tt.diag/prepare.py#L48-L52`. Keep the independent native generator and reproducible command with the test. Never derive this expectation from the TypeScript port itself. Only this diagnostic fixture supplies prepared weights. Compare every output byte under (368) and (379) below.

4. **Port `t9ab` in TypeScript (367).** The preparation checkpoint before the walk is recorded at `e3106f3c7f` and the sun checkpoint at `f2cea0f81f`. The preparation check (374) timed the visibility prepass, weight generation, curvature correction and height packing alone in a desktop browser worker for `f1`, `valley30` and `ywtown`. Outside the timer it compared decoded heights with `kept0..3.u16` (code divided by 8 minus 3,000 m) and weights with `use2.u8` and `use3.u8` from `tt.diag/prepare.py` in `tt.run/diagnosis/t1/<place>/`. Keep the three timings and differences reported to the lead before the walk as diagnostic evidence. The complete one-worker calculation at `04f88424bc` supplies the TypeScript reference for step 5.

   **Walk.** Use `light=1 dirs=16 split=0 thinSun=1 halfDirs=1`, the options for `a` and `b` in `tt.diag/time9.py#L5-L6`. Leave `c` (`moreFit`) off. Keep direct sun for all output and support cells marked for sun. For unseen cells used only as bounce sources, compute sun on the quarter of the grid with both indices even. Fill the rest by bilinear interpolation, clamping at the last even cell. Trace sky and bounce at even/even anchors using actual heights of the hit level, 8 of 16 directions, alternating phase `0.25/0.75` of the 8-ray step on adjacent anchors, and deterministic hashed start length. Use `t8_weight` and `t8_fill` (`tt.diag/t8.rs#L79-L130`) for the other used cells. With height code `q = 0.125 m`, centre distance `d` and height spacing `dx`, multiply the three smooth fades for tangent-plane error, unit-normal difference and intervening height error. Their limits are `2q + 0.06d`, `0.16 + 2q/(3dx)` and `2q + 0.03d`. Each fade falls from 1 at half its limit to 0 at the limit. Check the quarter and three-quarter points, plus the midpoint on diagonals. If weights sum to less than `0.5`, trace once with **8** directions and `hash2(x, y, 9)` for both the phase and start-length factor (`tt.diag/t9.py#L42-L49`). Emit 5 output bytes per light cell (bounce red, green, blue, open sky, sun shadow), rounded to nearest byte.

   **Drawing.** For drawing only, upsample all five channels on the matching level by bilinear interpolation with edge clamp and nearest-byte rounding, ties up. Throughout this ticket, differing light files means RGB and sky in `light0..3.bin` plus only byte four of each `m0..3.bin` texel for the candidate's sun shadow. Check all five projected bytes. The scratch helper `tt.diag/draw9.mjs#L92-L119` only writes `light*` and checks that the copied sun already matches. For TypeScript, write its projected sun into the candidate copy if it differs. All other data must stay identical.

5. **Run the calculation on three workers (376)=b, (378).** Keep the single call in step 7. Use the primary as the caller and give both helpers full copies of what they read under (382). Start the helpers with the script text supplied under (391). Use the primary's arena for packed heights, sun, active RGB and final fill as shown in the three-worker arithmetic below. Assign strips of receiver rows to `shadeSunRows()`, finish sun for all levels, then assign strips to `gatherRows()`. Use the row boundaries accepted by `checkRows()` (even start, even end or level end). Complete the final fill after gathering all levels. Measure the distribution choices in (378), starting with about 16 rows per strip. Verify exact TypeScript bytes under (379) and measure the complete call under (377). The bounded-tile trial is closed.
6. Run the offline numeric picture check on the two drawn picture files (TypeScript output against full `finish()`) without GPU, comparing raw integer counts (`count * 2000 > pixel count`) so it exits nonzero above 0.05 %, with a boundary test on 2,000 pixels. For acceptance, reject either file with a diagnostic and nonzero exit if missing, unreadable or other than `1652x960` (373). Exercise those errors and use the 2,000-pixel case only for the counting routine. One pixel at delta 9 and a second at delta 8 give exactly 0.05 % and pass. Raising the second to 9 gives 0.10 % and fails. Check that a changed output byte fails the hash test. Keep per-level used-cell numerators and denominators as guides only. Lead arranges drawings on `wsl-build` with limiter using the scratch drawing tool outside `develop`, drawing both pictures in one run at one recorded drawing commit with the same switches, camera, scene, and graphics card, near ground off, `1652x960`, differing only in light files.
7. Put the calculation behind one call and prove the boundary with a second dummy backend in the test. Document its output for a missing-height cell and a missing sample during a horizon walk, and pin that behavior in the call-boundary tests under (363). Handle worker failures under (387) without returning partial bytes.

The module goes to `agents-plugin-tool/frontend/src/scenery/earth/land-light.ts`, beside the place reader it will be fed from.

**Verification**

- Reused evidence from the original steps 1 to 3 plus the full `finish()` input and output manifests including `w?.u8` and bare Mac `ywtown`.
- Alongside the (363) boundary checks, run the automated module test on the small terrain in `land-light.json` and use only the independent expectation in `land-light-t9ab.json` to judge the port. The original expectation in `land-light.json` is historical because the methods differ in many light cells by design. For the small terrain and all three places, compare every output byte to native `t9ab` (368), (379). Print the count of differences without gating that count. Fail and report to the lead if any absolute difference exceeds 1 or any sun byte differs. Check the sun separately in the tests that currently allow 1 across channels (`land-light.test.ts#L39-L61` and `land-light-sun.test.ts#L99-L115` at `04f88424bc`).
- Test startup, execution and message failures under (387). Check that the call rejects and ends all helpers it started. Verify that the primary retains its original views intact after a helper failure (382) and that the product call releases all scratch references on both success and failure while the primary stays alive (390). Keep the preparation guard test (388) separate from the combined peak check.
- Missing-height call-boundary checks verify that a finite `noData` sentinel is never treated as height 0, and valid zero and negative heights remain valid. Test a place above 5,200 m, an unrepresentable height span with an explicit error, and unchanged decoded trial heights (371).
- Test (375) with a finite radius that produces a measurable correction. At 7,400 m from the eye, a radius of 7,400,000 m lowers a dry 100 m sample by 3.7 m to 96.25 m after rounding to eighths. With water byte 255, the same packed height decodes to 100 m (`tt.diag/prepare.py#L115-L122`).
- **Elapsed time (367), (377).** Record the preparation-only figures sent before the walk and the per-level height and weight difference counts (374). Start the clock in the test page with the grids ready, before starting the primary. Include the cold startup of the primary and both helpers and the test page's initial transfer under (393). Stop when the caller has the returned bytes. Include startup, visibility, weights, curvature, packing, all copies, transfers and messages, sun, gather and the final fill. Report preparation separately within each total. Prove cold startup with the product ownership in (382). The slowest acceptance run must be at most 5 s on each host.
- **Cold starts (381).** In the single quiet window named by the lead for each host, run each place three times in a headless browser, starting all three workers afresh for every call. Report the middle and slowest run, the three parts under (372), and what else was running. Measure elapsed wall time for sun and the joint sky and bounce walk. Record the production peak during the timed run. After the timed result arrives, measure the same walk with sky alone in the still-running workers under (386). End the helpers, release the scratch storage, have the page terminate the primary and take the release reading (390). Report joint time minus sky-only time as the incremental bounce estimate. Exclude the diagnostic from the 5 s total. It cannot replace any of the three production runs. CPU checks stay apart from the graphics check. No test asserts elapsed time.
- Finished matched-picture gate per place under (353), (359), (364) and (365)=a at `1652x960` on one desktop GPU. Draw both pictures in one run at one recorded drawing commit with the same switches, camera, scene, and graphics card, near ground off, differing only in light files. Lead arranges drawings for the implementer on `wsl-build` with limiter using the scratch drawing tool outside `develop`. Mac does not run the graphics test. Count each pixel once when its largest absolute RGB channel delta against full `finish()` exceeds 8 of 255. The offline numeric picture check compares two picture files without GPU using raw integer counts (`count * 2000 > pixel count`) and exits nonzero above 0.05 %, with a small boundary test covering `>8` and `=8`. Test the input errors in (373). Record the lead's review of the 8× amplified absolute RGB difference under (370). Fail any visible connected area except the strip named in (364), or any visible ring, checkerboard or pattern. Keep visible-cell diagnostics, masks, and per-level used-cell numerators and denominators as guides only.
- **Exact TypeScript equivalence (379).** For all three places compare every `hl0..3` byte with the one-worker TypeScript result. Run full source arrays on one worker only, outside production measurements (392). Check the capped coarser RGB cache (default `0.5 MiB = 32,768 entries x 16 B` and every size used) on one and three workers, every other worker count used and different strip orders. Fail on any difference. The 120 MiB stop still applies. The CI small fixture may force evictions.
- **Hash regression (355), (379).** First check the one-worker output against the TypeScript pins in desktop Chromium (389), outside the timed runs. Then compare strip results. Check `hl0.bin` to `hl3.bin` for every place against each backend's own SHA256 manifest below. Fail the automated regression test on any mismatch and show that changing one byte fails it. Only the lead may authorize a change to the TypeScript pins from `04f88424bc`. No large files enter git.
- **Working memory (377), (383), (384).** For every place on each host record the method, allocations and live calculation buffer totals in MiB before startup, at the combined concurrent peak and after termination. Check the 120 MiB peak and release of the working buffers. Include short arrays, all copies, conversions, scratch, transport in flight and worker buffers under (383). Record process and heap before, peak and after as separate release evidence with no numeric gate. Report original caller height and water grids and returned bytes apart and give ground Phase 1 the measured simultaneous total including them. The preparation-only guard `maxScratchBytes` (`land-light-prepare.ts#L22`, `#L62-L63`) and the array sum in `land-light.ts#L51` at `04f88424bc` cannot establish the combined peak.
- Finished matched pictures covering full `finish()` and `t9ab` for all three places, noting gullies stay dark and shade does not turn navy blue. Record known limits of 17/540,450 full to `t5a`, 14/39 tiny dark components, and sub-4 m ground shadows. Wall sampling one ground point stays outside this ticket with no wall feet pass requirement.
- Check (391) once with a temporary page entry in an isolated checkout using the production `worker-source:` plugin and `node build.mjs --check` from the frontend directory. Verify that both worker scripts bundle without a nested import. Publish no test bundle or page entry.
- `npm run --prefix frontend verify` passes, and built bundles stay identical with no caller added.

**Result requirements.** Complete Phase 1 only after the desktop and Mac time and memory checks pass in the two lead-named windows under (381) and all three final picture checks pass on the desktop GPU. The Mac session is limited to three cold starts of the whole three-worker calculation per place, with no graphics test.

**Stop (380), (385).** Report the numbers to the lead and stop immediately if the combined working peak exceeds 120 MiB in any run on either machine. Stop and report if any fixed three-worker acceptance run exceeds 5 s in either lead-named quiet window. Earlier diagnostic timings are informational. Also report and stop if working memory is retained after worker termination, the 0.05 % share is exceeded or the visual check fails under (364). No fourth worker, higher limit or lower quality without the lead's approval. Rust and WASM remain excluded from the product calculation.

### Result (2910ec35b9) - 2026-12-28

All 18 cold starts and all three picture checks passed at `f6c5f3346b`. The slowest start took **3.849 s on Apple M3 Max** and **3.769 s on AMD Ryzen 7 9800X3D**. The calculation used **111.587 MiB** at peak on each machine and released its working buffers. These results cover these hosts and grids. The **180.142 MiB** simultaneous total with inputs and outputs is information for the ground phase. The epic still owns the whole-scene budget.

`landLight(input, landLightWorkers(helperSource))` runs the TypeScript calculation in a primary worker with two helpers. The primary keeps the original grids, assigns work and computes strips itself. Helpers get copies of the data they read. The call rejects on helper failure and cleans up on both paths. A caller can supply another backend. No page calls this yet. The single-worker calculation at `04f88424bc` supplies the TypeScript pins. The only additions since the measured code are the offline picture tool at `b5f74b7024` and saved-output checks at `2910ec35b9`.

#### Inputs and independent checks

Reused the sampling, fixture and comparison through `937c01a0db`. The old `light_step()` picture failed. The independent picture reference here is full `finish()` at `8fd106cd24`. From its `agents-plugin-tool/frontend/scratch-terrain`, use the source and preparation command in “The three large inputs” after verifying the source's `SHA256SUMS`. Use bare Mac `ywtown`. Keep the following values in place order throughout.

| Place | eyeY (m) | snowy (m) | Effective sun x, y, z |
|---|---:|---:|---|
| f1 | 108.6707124710083 | 3350 | −0.53457, 0.69466, −0.48133 |
| valley30 | 268.0945167541504 | 650 | −0.7318535671098685, 0.17365223008053626, −0.6589652944553436 |
| ywtown | 330 | 3350 | −0.68903, 0.37461, −0.62041 |

For each place, `dir` is an isolated copy containing the prepared inputs, with no parent `sun.txt`. Use the three sun arguments directly, including the 10° Sils vector. `evidence` points to the preserved `tt.logs/tt.run/evidence` by absolute path. The following reproduces the reference check.

~~~sh
cargo build --release --locked --manifest-path sim/Cargo.toml
test ! -e "$dir/../sun.txt"
(cd "$dir" && sha256sum -c "$evidence/$place.sha")
read -r sx sy sz < "$evidence/$place.sun"
snowy=$(awk '$1 == "snowy" {print $2}' "$dir/meta.txt")
THREADS=4 sim/target/release/terrain-sim "$dir" "$sx" "$sy" "$sz" direct=1 dirs=16 snowy="$snowy"
(cd "$dir" && sha256sum -c "$evidence/$place-full.sha")
~~~

All 17 pinned files per place matched before projection, including four water grids, four height grids, metadata, four `light` files and four `m` files. Full drawing trees also matched, with 66, 42 and 53 files respectively. The SHA256 of each input and output manifest is recorded here so the checks survive copying the evidence.

| Place | `<place>.sha` | `<place>-full.sha` |
|---|---|---|
| f1 | `9e219f4ea1eb844e4bb77ab7475995437c815cada9fd35b0e4e830413d7e70a0` | `2899db88abc4b4f29b4a8ee5bdbeab8cb1c8d8ed48c0e9302142db0cdcfd4f98` |
| valley30 | `8391e0d00e5d688bd2596d17657bd6277834fcbab26bc1a8fbf22000a70c6a81` | `7786e08af8376ed26b4c274b34a46fa3a2a76d5e36e1852cbff6213c58b72631` |
| ywtown | `752d5e15ebdb853e9208b78562c798858ccdba9d929c37aefd6db9a9d672fa46` | `15feba7d942de2d025819f831ec9562fd33d92c75c361fbc62e3415fd48ace32` |

M denotes measured values and C denotes calculations. On the desktop before the walk, `e3106f3c7f` used the eye heights above, spare 45 and residual radius 1e12 m. Preparation took M 270 / 302 / 331 ms. Each place had 0 / 0 / 0 / 0 different decoded heights at L0–L3. L2 / L3 weight counts differing by one were 3 / 4, 4 / 7 and 8 / 8. None crossed used versus unused. The counts crossing 255 were 1 / 1 / 2. At `f2cea0f81f` all required sun samples matched on every level.

The small native expectation from `fixture-t9ab.py` and `t9ab.patch` at `83a2eac704` reproduced twice and matched the separate scratch chain. The TypeScript call matched all 3,600 bytes, including sun. The historical fixture at `3697ab63c4` stays intact.

#### Choice and equivalence

The queue spreads uneven work. On the desktop the measured busy times for queued Yeongwol strips were M 2,923 / 2,937 / 2,976 ms per worker. Regrouping those strips by fixed 208-row bands gives C 1,879 / 3,229 / 3,727 ms. Leaving the primary idle would give the two helpers all that work. The primary computes between message turns. The queue uses 16 rows, up to three strips per helper. Eight rows increased message traffic. Reversing 24-row strips with the smaller cache showed no consistent gain. These comparisons informed the choice before either acceptance window.

In desktop Chromium, first the one-worker output matched the TypeScript pins, then all 18 place and variant combinations matched byte for byte. They covered one worker with full sources, one with 32,768 or 16,384 cache entries, three with 8 or 16 rows at 32,768, and three in reverse order with 24 rows at 16,384. Evidence in `tt.product/fetched/tt.product/pc/tt.product/out/desktop-20261228T080615Z/evidence.json` includes earlier loaded diagnostics, excluded from acceptance under (385). Against native `t9ab` the counts were 8 / 6 / 0 out of 14,376,960 bytes per place, maxima 1 / 1 / 0 and zero different sun bytes. All acceptance runs repeated these results.

#### Cold starts and memory

The lead assigned the Mac window at 17:45 KST and the desktop window after Canyon at 17:57 KST. Both ran CPU-only headless Chromium 159.0.8154.6 with `bash tt.accept/src/job.sh`, `run.mjs` SHA256 `72802e701cfa3f42964d70aa1de228febb6d8f7ab42373ae3db058d82da252f5`. Each measurement launched a fresh browser with zero workers and observed three. The page timed from before constructing the primary through receipt of all bytes, including initial grid transfer, startup, preparation, copies, messages, sun, joint sky and bounce, and fill. The page transferred its grids just once to the primary for startup. After the timed result the same workers measured sky alone. C bounce subtracts that diagnostic wall time from the joint walk using unrounded values.

- Apple M3 Max, `tt.accept/out/mac-20261228T084505Z/evidence.json`. M starting loads 2.79–3.17, other CPU use 0.87–1.91 cores, including system services and the dashboard.
- AMD Ryzen 7 9800X3D on wsl-build, four cores, `tt.accept/fetched/tt.accept/pc/tt.accept/out/desktop-20261228T085728Z/evidence.json`. M starting loads 1.86–1.97. Other processor use was within 0.01 core of zero. The browser, Node, esbuild and host services ran with no competing job. No acceptance repeats on either host.

| Host, place, start | M total ms | M prep | M sun | M joint | M sky alone | C bounce |
|---|---:|---:|---:|---:|---:|---:|
| Mac f1 1 | 2871.8 | 275.1 | 637.5 | 1892.4 | 1412.1 | 480.3 |
| Mac f1 2 | 2887.1 | 288.8 | 637.4 | 1891.2 | 1400.8 | 490.4 |
| Mac f1 3 | 2844.1 | 295.9 | 634.3 | 1846.4 | 1384.7 | 461.7 |
| Mac valley30 1 | 3524.2 | 291.1 | 1553.3 | 1613.7 | 1277.9 | 335.8 |
| Mac valley30 2 | 3580.4 | 294.2 | 1586.2 | 1634.3 | 1290.0 | 344.3 |
| Mac valley30 3 | 3506.6 | 299.2 | 1540.5 | 1602.0 | 1275.2 | 326.7 |
| Mac ywtown 1 | 3836.0 | 304.2 | 1504.1 | 1961.7 | 1529.2 | 432.5 |
| Mac ywtown 2 | 3809.9 | 293.5 | 1520.6 | 1929.8 | 1526.7 | 403.2 |
| Mac ywtown 3 | 3849.2 | 292.6 | 1527.4 | 1966.0 | 1487.4 | 478.5 |
| Desktop f1 1 | 2856.6 | 300.6 | 530.5 | 1925.2 | 1620.2 | 305.0 |
| Desktop f1 2 | 2877.9 | 294.4 | 522.5 | 1979.2 | 1582.2 | 397.1 |
| Desktop f1 3 | 2954.1 | 345.6 | 516.3 | 2006.0 | 1593.6 | 412.4 |
| Desktop valley30 1 | 3390.7 | 315.1 | 1269.1 | 1723.4 | 1500.7 | 222.7 |
| Desktop valley30 2 | 3490.3 | 293.4 | 1342.0 | 1773.1 | 1523.7 | 249.5 |
| Desktop valley30 3 | 3385.0 | 307.2 | 1268.8 | 1723.7 | 1508.1 | 215.6 |
| Desktop ywtown 1 | 3635.8 | 299.7 | 1206.5 | 2049.2 | 1748.2 | 300.9 |
| Desktop ywtown 2 | 3717.4 | 302.5 | 1224.1 | 2108.5 | 1696.3 | 412.2 |
| Desktop ywtown 3 | 3769.0 | 325.6 | 1252.2 | 2111.0 | 1747.3 | 363.7 |

On every start in all six rows below, M working buffers went from 0 to 117,007,368 bytes (111.587 MiB) at fill and back to 0 after termination. Phase accounting counted each backing buffer once across transfers and both copies while live. At peak the primary held 27,591,000 bytes, each helper 44,427,096, transport 552,960 and short rows 9,216. The caller grids were 57,507,840 bytes (54.844 MiB) and the returned arrays 14,376,960 (13.711 MiB). The later sky diagnostic reached 111.666 MiB of work.

The harness ended both helpers after the diagnostic and checked the primary while alive. Chromium listed no buffers even for eight live input grids. After collection, subtracting the hashed grids, script and module tables from backing storage left 35 bytes in every run. Terminating the primary left zero workers. The readings below are independent observations, with the maximum of three readings per column in MiB. RSS gives renderer before, peak, after helpers and after primary. Heap and backing give page before, all four contexts at the sampled peak and page after. The page ends with grids and output.

| Host and place | M middle / slowest ms | M renderer RSS | M JS heap used | M backing |
|---|---:|---|---|---|
| Mac f1 | 2871.8 / 2887.1 | 212.6 / 376.7 / 269.6 / 267.9 | 0.60 / 6.02 / 0.63 | 54.94 / 180.36 / 68.66 |
| Mac valley30 | 3524.2 / 3580.4 | 212.5 / 376.6 / 268.9 / 267.2 | 0.60 / 5.19 / 0.63 | 54.94 / 180.37 / 68.66 |
| Mac ywtown | 3836.0 / 3849.2 | 212.5 / 380.6 / 269.3 / 267.6 | 0.60 / 5.80 / 0.63 | 54.94 / 180.37 / 68.66 |
| Desktop f1 | 2877.9 / 2954.1 | 223.2 / 380.5 / 264.7 / 260.3 | 0.60 / 5.12 / 0.63 | 54.94 / 180.37 / 68.66 |
| Desktop valley30 | 3390.7 / 3490.3 | 223.1 / 380.9 / 264.5 / 260.5 | 0.60 / 5.86 / 0.63 | 54.94 / 180.36 / 68.66 |
| Desktop ywtown | 3717.4 / 3769.0 | 222.6 / 379.8 / 264.3 / 260.2 | 0.60 / 6.06 / 0.63 | 54.94 / 180.36 / 68.66 |

#### Matched pictures

`tt.draw/scripts/project.sh` verified all 57,507,840 projected bytes per place on disk using integer interpolation checks. Only `light0..3.bin` and the sun component of `m0..3.bin` could change. The lead arranged one GPU run, `RUN=lc-2 bash tt.draw/scripts/draw.sh`, with all six pictures in one browser. Both sides used the same cameras, switches, scenes and sun, `SPEC=K:near=0`, scale 2, 1652 × 960. Rendering used `3290e4b4bf` and the preserved patch SHA256 `6f1f2228f069a9004f997e1780e630172940c74e5400e3175a0c92ec07deb31d`. The desktop reported ANGLE D3D12 on NVIDIA GeForce RTX 5080. The limiter's longest piece was 41 ms, maximum utilization 75% in 4,807 samples, with no display resets.

M compares each TypeScript picture to its matching full picture. The denominator is 1,585,920. Groups use eight neighbors at maximum RGB delta above 8/255, with the wall reported separately.

| Place | Pixels over 8 | Share | Max delta | Largest group outside wall |
|---|---:|---:|---:|---|
| Donggang | 216 | 0.013620% | 67 | 14 at x565–571 y429–433 |
| Sils | 80 | 0.005044% | 26 | 21 at x1161–1175 y184–187 |
| Yeongwol | 484 | 0.030519% | 77 | 16 each at x515–518 y508–513 and x1078–1083 y865–869 |

The lead accepted all three at 17:47 KST after the 8× visual check. Side by side the gullies stay dark and shade keeps its color without a navy cast. No visible ring, checkerboard, pattern or other connected area appeared. The Yeongwol wall at x948–963 y776–791 accounts for 146 of the 484 pixels. They all count. At delta above 3 the wall group has 165 pixels. The wall carries one ground sample up the building and remains a separate drawing fault. Earlier limits still apply to the evidence below, including the 17/540,450 full-to-`t5a` changes, loss of 14/39 tiny dark components and partial loss of sub-4 m ground shadows.

M used cells with a channel over 8 from the rounded same-level 2 × 2 full mean are diagnostic only.

| Place | L0 | L1 | L2 | L3 |
|---|---:|---:|---:|---:|
| f1 | 3775/161838 | 8518/573796 | 1427/149046 | 8385/483541 |
| valley30 | 57487/161838 | 139289/550384 | 47275/220350 | 28429/506343 |
| ywtown | 20514/161838 | 33736/522828 | 12309/327944 | 16797/537552 |

Local evidence includes `tt.draw/fetched-2/tt.draw/runs/lc-2/results/` for captures and stamps, `tt.draw/analysis-2/tt.draw/runs/lc-2/analysis/` for counts, 8× differences and 20× triptychs, and `tt.draw/fetched/tt.draw/data/ts/` for the paired manifests and used-cell breakdown. The independent 8× PNGs matched the tracked offline tool byte for byte. No large data or test bundles entered git.

#### Verification

- 81 focused tests passed on the Mac, covering the native fixture, alternate backend, missing and high terrain, water, curvature, packing errors, exact sun, worker scheduling, failures, input ownership and release.
- On wsl-build, `npm run --prefix frontend verify` from `agents-plugin-tool` passed both typechecks, 8,729 tests and both Go frontend contracts. Eight optional tests skipped, zero failures and zero test warnings. All 107 bundles matched `86921c62d8` byte for byte, including the two with size flags. The separate temporary page check with `node build.mjs --check` bundled both worker sources in the outer page. Its only missing output was the intentionally unpublished trial page.
- On wsl-build in `frontend/land-light-trial/picture`, `go test -v -count=1 main.go main_test.go`, formatting and build passed. The tests cover the exact 0.05% boundary, unreadable and wrong-sized input on either side and output safety. The tool passed every real pair.
- On wsl-build in `frontend/land-light-trial`, both Node syntax checks and all eight `node --test check-output.test.mjs` cases passed, including a changed byte within tolerance rejected by its hash. `node check-output.mjs <native-t9ab> <typescript>` matched all 24 saved files to the separate pins. These offline checks cover the five trial files added after the frontend suite.
- The first drawing attempt stopped before capturing any picture when Chromium trapped during the optional system query. The lead approved removing the query for the successful run. That run logged four Chromium warnings, ten nonfatal D-Bus errors and the two known Donggang file warnings described below. Each remote call also logged one SSH transport warning.

## Not in this ticket

- The kept picture, contact light, time of day, moon, cloud shadow and the clock setting in `261227-feat-scenery-earth-light`.
- Drawing the light on the ground in `261227-feat-scenery-earth-ground`.
- Wall sampling light from one ground point, tracked as a separate drawing fault outside this ticket.
- Shadows of houses and trees.

## Evidence (TypeScript)

### Closed trial under the superseded 30 MiB limit

The bounded light-tile trial preserved the bytes. For whole `ywtown`, the split bands matched the unsplit calculation, which matched native on all 7,977,566 active bytes at `4c117bc17a`. The trace counted tile requests. At 130 slots the two TypeScript helpers together fetched each distinct gather tile an average of 1,654 times in cell order and 86 times with directions first. The unsplit direction-first count was 166. See `agents-plugin-tool/frontend/land-light-trial/tile-counts.json#L321-L352` at `7571f01a58`, helper rows 208–416 and 416–624. The two fixed halves took 38,994,321 and 78,067,607 gather samples (`#L790`, `#L813`). Without shared memory the calculated break-even times per fetch were 7.5 µs for three TypeScript workers and 16.3 µs for two WASM workers. The trial ended after the second order. No third order.

### Desktop measurements and forecasts

At `830b5b5279` the measured ratios of TypeScript time to WASM time on the desktop were 1.46–1.50 for sun and 2.20–2.33 for gather. The estimates below use those ratios and omit startup and transfer. Only the complete measurements under (377) and (381) can establish a pass.

| TypeScript forecast | `f1` | `valley30` | `ywtown` | Working memory estimate |
|---|---|---|---|---|
| One worker | 6.6 s | 9.0 s | 9.7 s | 28 MiB |
| Three workers | 2.5 s | 3.3 s | 3.6 s | 118 MiB |

### Three-worker memory arithmetic before measurement

The early 118 MiB forecast rounded 118.30 MiB (27.84 for the primary plus 45.23 for each helper). It assumed 2 MiB of source cache per worker and full validity bits on each helper, before transport. The trial below uses 0.5 MiB per cache and one full RGB level per worker. The timing forecast predates this layout and excludes startup and transfers. The sampled walk used whole-level sources for the active level (`land-light-gather.ts#L103-L125` at `830b5b5279`).

The implementer's 2026-12-28 diagnostic in `tt.three/src/worker.mjs` and `page.mjs` uses one primary and two helpers. The figures below count bytes for a 16-row strip and the three places with no missing heights. Original caller height and water grids total 57,507,840 bytes. The returned light takes 14,376,960 bytes. The diagnostic harness moves the grids into the primary at startup and sends them back with the result. Acceptance uses the initial setup transfer under (393). The product call retains the originals throughout (382).

| Stage | Primary, bytes | Each helper, bytes | Storage and transfers |
|---|---:|---:|---|
| Sun | 27,018,240 | 24,003,072 | Primary uses a 25,878,528-byte arena, 359,424 validity bytes, 56,832 table bytes, 718,848 flag bytes and a 4,608-byte row. Packed levels occupy the back of the arena. Sun fills from the front as levels finish from L3 to L0. Each helper holds 23,003,136 packed height bytes, the flags, a row and three 92,160-byte strip buffers. |
| Handover | 27,018,240 | 35,504,640 | Copy the 11,501,568 bytes of finished Float32 sun once per helper. Count each copy from allocation through transfer and use. The helper buffers include the strips in flight. |
| Gather | 27,589,928 | 44,702,504 | The primary arena holds all sun, 8,626,176 bytes of active RGB and 5,750,784 bytes of one packed level. It reads other heights from the originals. Each helper retains all packed levels and adds active RGB. Each worker adds 524,288 bytes of cache, 47,232 of anchor rows and 168 of vectors. |
| Final fill | 27,589,928 | up to 44,702,504 | Reuse the primary's packed level for two fill planes. Count helper storage until released. Short arrays are included below. |

The calculated subtotal is 116,994,936 bytes. Allowing 41,576 more for short arrays and module tables gives 117,036,512 bytes (111.615 MiB). Each level with missing samples would add 359,424 validity bytes per helper. This arithmetic assumes no extra copy of the caller grids. Three identical workers holding both four packed levels and the active RGB at gather would use about 127 MiB even before transport. With both original inputs and the output present, the calculated total would be 188,921,312 bytes (180.17 MiB) before any scene or staging. Measure the actual concurrent peak and release under (377), (383) and (384).

### Three-worker diagnostics before acceptance

On 2026-12-28 the Mac M3 Max ran the diagnostic once per place in CPU-only headless Chromium 159 at load 3.2–3.5. Elapsed time including startup, copies, fill, return and termination was 2.794 s for `f1`, 3.513 s for `valley30` and 3.852 s for `ywtown`. Registered live calculation buffers went from 0 to 111.575 MiB and back to 0 for each place. The 111.615 MiB bound includes the calculated allowance for short arrays and module tables. All 43,130,880 bytes matched the TypeScript pins from `04f88424bc`. Evidence is in the ignored diagnostic file `tt.three/out/mac-20261228T073815Z/evidence.json`.

The fixed three-start acceptance under (381)–(385) remains open on both hosts. These timings come from the diagnostic scripts.

### One-worker calculation and TypeScript output SHA256

At `04f88424bc`, `workOutLandLight()` runs the entire calculation from caller grids to final bytes. `shadeSunRows()` and `gatherRows()` also accept strips. For `f1`, `valley30` and `ywtown` respectively, 8, 6 and 0 of 14,376,960 bytes per place differed from native `t9ab`, each by 1. Zero sun bytes differed. These counts are historical under (379). One Node worker on the Mac took 12.2, 10.4 and 11.4 s at load 12–15. That run gives no timing verdict.

The lead pinned these TypeScript hashes in the commit message of `04f88424bc` (355), (379).

~~~text
dc3f659bd7e9d25c38a03c88510ac2dab5f73709582f9d0562e68cdf70e9f100  f1/hl0.bin
092cc0594308ebb838d0d44142b5cc6ce9af05df422b6a76f9e62c907eb0d1c1  f1/hl1.bin
4085d6e0a9227afb99fccffde7759e90409da03024a14a8eab993a43d83d2239  f1/hl2.bin
144ec394f2f8fe729d9e149bfa9911f0e6860d11bb67e46e5f7c5b86b5e1db9f  f1/hl3.bin
ecb301e7b94f5a6c88cd14a29845fc9ba4341e0f033ee8273f61aa501e658258  valley30/hl0.bin
de6775def78dbadc8d1d4b57b10bca56c7c9f05ee829d1f846a25b5e6314e819  valley30/hl1.bin
2354d03cec680da38236a3dc9cbda1f7d2c78bbb6ba61524c897b9622ddbc5a2  valley30/hl2.bin
94d6d054c21028e3d7a34b5c9892333de0bb21373f02a0e710ec27ba307f7adb  valley30/hl3.bin
2597e4a0d082c22f9c94b28911ca70c2b8f24873fc9670436e8b0e63891174c6  ywtown/hl0.bin
c3b90114210a2ca44be8e694fd0a450bc80cb6b4e208ee25cc30d80f96db7cf5  ywtown/hl1.bin
5c5e0c9bdd8fc8811f46aa7f4e368304b0a61864aafcbd07cb5a8650b6d33a9b  ywtown/hl2.bin
35bd26b7a83ea7565f0cab7f94770312383e8ee628b4c4cef6b968af1e66a309  ywtown/hl3.bin
~~~

## Evidence (native and scratch WASM `t9ab`)

### Diagnostic source and inputs

The implementation worktree holds the following files under `tt.diag/`, ignored by `.gitignore#L1`. Keep a verified copy with the trial evidence before recycling this checkout. Preserve the calculation edits needed to regenerate the small expectation with its generator. Keep large data out of Git.

From the worktree root, supply `tt.land/sim/` from `8fd106cd24:agents-plugin-tool/frontend/scratch-terrain/sim` and the tracked `agents-plugin-tool/frontend/land-light-trial/` helpers through `937c01a0db`. Run `python3 -B tt.diag/t9.py` to assemble the native diagnostic source in `tt.run/diagnosis/src/t9/`. The patches use the body of `light_step()` as source. The exact picture reference remains unmodified full `finish()`. The chain is `prepare.patched_main` (real grid sizes), `sources.make()['t5a']` (read the actual hit level), `t8.make` (anchors and fit) and `t9.make` (switches). Run with `THREADS=1`, the same effective sun, `snowy` from the place and the step 4 flags.

The preserved measurements are in `tt.logs/tt.run/diagnosis/quiet-t9ab.json`. The twelve `native t9` entries under `expected_sha256` match the native output table below. The local `tt.logs/tt.run/evidence/<place>.sha` and `<place>-full.sha` list the full inputs and outputs to check in step 2.

SHA256 of the local diagnostic files, relative to the worktree root

~~~text
aad65858b8dc677325e4b203f3856ff2ab2c1909b120a91992a74ae8818a6cc8  tt.diag/prepare.py
e6dd9e42fcc6a85a7088302c2b483c291aecee1df0e57dfcea4e5c7863bf14f1  tt.diag/sources.py
dbff401b20aa24ade9c739e9dda42a86f43d7f4f65b81365c3d044d92fe8fdb4  tt.diag/t8.py
41b9823b0d4abe4ee5b0a517daeed2ca9b0158de6b7b123592e09460eaef00b0  tt.diag/t8.rs
1f36c190e1edb9896ade19d7f639be39c030a762426264d45c904f8345a9fd12  tt.diag/t9.py
66a67e9f0a7a5a8df612044dd0d55c91f507ea61e753433345c2b51e12b5aa3c  tt.diag/t9.rs
d128679ea874104feebd67b5f2c5bdf4cc4f61ed8a31b09eacb43b21bf3414be  tt.diag/draw9.mjs
67c5081959aadb3d7d61d7e5e927c79cbd1ec981e47c76a8a271c321fc659e39  tt.diag/screen.mjs
3db0ddb89f1b2488876690b076340e114044f3f04d7ae1986d11bb889091ed9e  tt.diag/areas.mjs
b0204bcbb8a6ebc30bc0ad6fad7b2c91d5a9a3911119ab627f06b971a79dd855  tt.diag/quiet9.py
d078780661adc87665a49a3f653d0edfac06c90a3b2f01f76046237cad659b41  tt.diag/ratios.py
d0cd1c3bb2b28b52f86cd5f21e3bbb14b0732db03e4fdfb88f0f80418fec7410  tt.diag/time8.py
48ebf657fbca3c4582ab309a06cf624070b686bc3b4f83111543c8f5f201ffa2  tt.diag/time9.py
~~~

### Historical WASM timing before the TypeScript port

On busy desktop WSL, excluding preparation, one thread running Rust as Node 25.9.0 WASM took `3.3/4.6/4.7 s` at the median and `4.9 s` at the slowest including retries. These runs started with `kept*` and `use*` already prepared (`tt.diag/prepare.py#L5-L10`, `tt.diag/ratios.py#L40-L43`, `tt.diag/quiet9.py#L68-L69` and `#L207-L235`). They omit the visibility prepass, weight generation, curvature adjustment and height packing. The 0.1 s gap to 5 s describes only the timed portion. One 375 s window ran 18 triples plus 11 retries, all overlapping foreign load (six browser processes at start, `chrome-headless`, `shard.test`, and Node), using lower outside CPU per elapsed second to pick repeats, with no second window. A prior busy run hit `5.2 s`. Those runs give no measurement of three-worker TypeScript time or combined peak memory.

### Superseded working-array estimates for (329)

**Historical arithmetic only.** (376)=b superseded the 30 MiB limit and both layouts below. The one-worker estimate was `26.3 MiB` of arrays with about `3.7 MiB` left before overhead. Sizes use `H = 2304x1248 = 2,875,392`, `L = 1152x624 = 718,848`, `4L = H`, and `MiB = 2^20 bytes`. Four caller height grids (`21.9375 MiB` `Uint16` or `43.875 MiB` `Float32` `HeightGrid`) and optional caller water input (`10.96875 MiB` bytes) were reported apart. The estimate counted copies and conversions, including packing. Final 5-byte output (`5H = 13.71094 MiB`) was excluded from scratch space. Scratch WASM linear memory (`148 MiB`) is a separate quantity, distinct from the TS live working set. A naive sunlit RGB plus shadow layout (`16H = 43.875 MiB`) exceeded the old limit. Rays cross into coarser levels.

The estimate assumed reuse of preallocated buffers across stages without relying on garbage collection.

| Phase | Live arrays and lifetime | MiB |
|---|---|---|
| Visibility prepass (horizon) | Horizon table `2048x1600` `Float32` (L1 8 m spacing, `12.5 MiB`) plus one `Float32` visibility map `H` (`10.96875 MiB`) | `23.46875` |
| Visibility prepass (dilation/blur) | Reuse horizon space for second visibility map (2 maps total) | `21.93750` |
| Visibility prepass (end) | One `Float32` map (`10.96875`), two `H`-byte weights reusing second map space (`5.484375`), 2-bit flags for `4L` cells (`0.68555`) | `17.13867` |
| Lighting peak (retained) | All `4L` sun scalars `Float32` (`10.96875`) and 2-bit flags (`0.68555`) | `11.65430` |
| Lighting peak (active level) | RGB source `3xL` `Float32` (`8.22656`), packed height `Uint16` `H` (`5.48438`), validity bits (`0.34277`, preserves `noData`) | `14.05371` |
| Lighting peak (rows and cache) | Two adjacent 576-entry anchor rows (10 `Float32` height, 2 slopes, 3 normals, RGB, sky plus validity byte, `47,232 bytes`, `0.04505 MiB`) and 32,768-entry cross-level cache (32-bit key plus 3 `Float32`, `0.5 MiB`) | `0.54505` |
| Combined lighting array peak | Sum of retained, active, rows, and cache (`27,528,320 bytes`), leaving `3.74695 MiB` under the superseded limit for views, bookkeeping, and messages | `26.25305` |
| Level fallback | Reuse spent active height space for two `L` `Float32` planes (`5.48438 MiB`), one channel at a time, preserving fractions until output rounding (L1 constant, L0 from L1, L2/L3 from previous) | reuses active |

In this estimate coarser level hits rebuilt source RGB on demand from retained unrounded sun and caller height samples quantized on read with validity, slope and material, preserving even/even interpolation for unseen sources. The estimate kept the active level plane, allocated zero per-ray arrays and wrote final bytes straight into returned buffers. A reusable pool of distinct `ArrayBuffer`s (workers can transfer only entire backing buffers) held four `2H`-byte blocks, one `H`-byte block, validity `H/8`, flags `H/4` split by level, anchor rows and cache. Horizon rows (`896/896/256`) fit in two `2H` blocks plus `H`, with the visibility map in the other two `2H` blocks.

**Superseded two-worker contingency.** The old sun-only split assigned `L2/L3` to worker 1, reading caller grids on demand without a packed copy. Worker 2 needed only `L0/L1` because rays stayed at their level or walked coarser. The estimate assumed ownership transfer without cloning of the `L0/L1` packed `Uint16` grids plus validity bits (`11.65430 MiB`), assigned masks and sun buffers. Sun (`10.96875`), masks (`0.68555`) and helper heights/validity (`11.65430`) summed to `23.30859 MiB` in the same blocks (two `2H` sun, two `2H` helper heights, `H` validity bitsets). Transferring back before the single-worker gather would have reused the same `26.25305 MiB` of arrays plus overhead, counting both workers, copies and `postMessage` costs. Duplicating caller grids or using two full arenas would have exceeded the former limit. This was arithmetic only.

### Historical timings excluding preparation

Measured native whole-process wall seconds and Node 25.9.0 WASM adapter total seconds (0.1 s resolution), 3 triples per backend per place, `ref` (old `light_step()`) then `t8` then `t9ab`, median `[min–max]`, paired ratio to `t8`, `t9ab` split `sun/anchors/rebuild`, and `light` only.

- `f1` native (excludes preparation) `0.99 [0.96–1.00] -> 5.50 [5.43–5.55] -> 3.15 [3.14–3.19]` (`x0.575 t8`), split `0.94/1.15/0.93`, light `3.01 [3.01–3.05]`
- `f1` wasm (excludes preparation) `1.10 [1.10–1.10] -> 5.70 [5.60–5.80] -> 3.30 [3.30–3.60]` (`x0.589 t8`), split `0.84/1.24/1.05`, light `3.14 [3.11–3.38]`
- `valley30` native (excludes preparation) `1.73 [1.73–1.82] -> 7.33 [7.33–7.74] -> 4.54 [4.53–4.77]` (`x0.618 t8`), split `2.57/1.23/0.62`, light `4.41 [4.40–4.63]`
- `valley30` wasm (excludes preparation) `1.80 [1.80–1.80] -> 7.50 [7.40–7.50] -> 4.60 [4.60–4.70]` (`x0.622 t8`), split `2.29/1.39/0.75`, light `4.43 [4.40–4.53]`
- `ywtown` native (excludes preparation) `2.59 [2.57–2.66] -> 7.63 [7.42–7.71] -> 4.73 [4.62–4.84]` (`x0.622 t8`), split `2.39/1.29/0.91`, light `4.59 [4.49–4.71]`
- `ywtown` wasm (excludes preparation) `2.70 [2.70–2.70] -> 7.50 [7.40–7.70] -> 4.70 [4.60–4.90]` (`x0.635 t8`), split `2.11/1.37/1.05`, light `4.53 [4.45–4.68]`

Scratch WASM linear memory used 148 MiB. Native against WASM output diffs measured `0`, `4`, and `1` bytes out of `14,376,960` per place, max `1`.

### Native scratch `t9ab` output SHA256

~~~text
dc3f659bd7e9d25c38a03c88510ac2dab5f73709582f9d0562e68cdf70e9f100  f1/hl0.bin
d3f2cb9649f2082086fd1fd85734364e1f5dbd74b1e02a84cdfca024dab8bde1  f1/hl1.bin
8645cbb583cee92b1106fa5d1ac71f721016fa7351739e3520942bfa138da126  f1/hl2.bin
962935632d1532cb223c6806c93699cf1be2c68386235afc9fcf20f3d3ff238f  f1/hl3.bin
22d9bbf80db3aa2d80c9e485a6f9842e76e779b2304030e0643f71c7ebbed9c7  valley30/hl0.bin
432e1027a5b084597bef88a40ec36e0929b2ccc702f6c7e2697551d75f3f6bca  valley30/hl1.bin
5bd969a1fc799af1c8555f8f6134456cf7867408c58c2943f288266d188566c1  valley30/hl2.bin
df63bb8bd912a82427df0f9f5b6bfacf38f1def135f3485056da3904e8dccd67  valley30/hl3.bin
2597e4a0d082c22f9c94b28911ca70c2b8f24873fc9670436e8b0e63891174c6  ywtown/hl0.bin
c3b90114210a2ca44be8e694fd0a450bc80cb6b4e208ee25cc30d80f96db7cf5  ywtown/hl1.bin
5c5e0c9bdd8fc8811f46aa7f4e368304b0a61864aafcbd07cb5a8650b6d33a9b  ywtown/hl2.bin
35bd26b7a83ea7565f0cab7f94770312383e8ee628b4c4cef6b968af1e66a309  ywtown/hl3.bin
~~~

### Picture status and known limits

| Place | Comparison | Share over 8/255 | Max delta | Visual 8x check | Status |
|---|---|---|---|---|---|
| `valley30` (Sils) | `ref` against full `finish()` | `0.226%` | not recorded | rings and connected areas | legacy failed |
| `ywtown` | `ref` against full `finish()` | `0.168%` | not recorded | rings and connected areas | legacy failed |
| `valley30` (Sils) | `t5` against full `finish()` | `0.005%` | not recorded | reference check only | prior diagnostic |
| `ywtown` | `t5` against full `finish()` | `0.030%` | not recorded | reference check only | prior diagnostic |
| `valley30` (Sils) | `t9ab` against full `finish()` (matched old sine, byte-identical baseline redraw) | `0.005%` (`t5a` also `0.005%`) | `26` (`t5a` also `26`) | over 3 grew `0.074%` to `0.125%`, no new connected area, ring or checkerboard, fine net common to both | passed Sils |
| `f1` (Donggang) | Full `finish()` against `t9ab`, one browser and one run on `3290e4b4bf` with the preserved patch, `sine=1`, `near=0`, 44.0° sun, `1652x960`, RTX 5080 through D3D12 | `0.014%` | `67` | `0.046%` over 3, `11.26%` with any difference, mean shift about +0.01 of 255. No visible connected area, rings or pattern | passed |
| `ywtown` (Yeongwol) | Full `finish()` redrawn in the same code state as `t9ab`, two runs with old sine, 22° sun | `0.030%` | `77` | `0.094%` over 3, `12.57%` with any difference. One connected strip of 165 pixels on the wall described below | passed with every pixel counted and the one known wall exception |

Known limits carried into the ticket record include 17/540,450 L3 centers within 1 km in Yeongwol moving from full <=8 to >=247 (`full` to `t5a`, sun bytes identical in final projection), 14/39 tiny dark components of <=16 cells lost, and sub-4 m ground bump shadows partly lost (near ground draws its own small shadows).

The Yeongwol wall at x 948–963, y 776–791 shows a 165-pixel connected strip. The next largest group has 29 pixels. All pixels count in the share. The wall shader carries the light of one ground point about 4 m in front of the building up the whole wall. Repair belongs to the separate town drawing fault. At L3 (1183, 411) full correctly shades ground at 57.341 m because terrain 2.2 m away rises to 61.031 m, 2.801 m above the sun ray. At ground level 63.54% of 192 samples in this patch were blocked, falling to 8.85% at 2 m and zero at 4 m. The shader extends a ground shadow up the wall. The nine contributing 4 m light centres miss the ground shadow. The wall cannot show which light is physically correct at wall height.

### Drawing command, provenance, and historical hashes

In Donggang the 225 separate groups over 3 lay along the hill’s shadow edge, on individual trees and on pale rock. The largest group contained 35 pixels in an 11 × 7 box. The limiter was on for the whole run. `tt.logs/light-1013/` holds both pictures, the 8× difference, log and card samples, with hashes in `tt.logs/light-1013-SHA256SUMS`. The two preparation warnings come from the comparison at `shoot.cjs` line 51. The drawing script links `fv.f32` and `s3.i16` in `out` and puts only metadata and sun in `realin`.

~~~text
307b2fddb55dda03616a66c11a5b5f44026e8bacdc9afc95bb21e88e0287ef28  lc_f1_full-K.png
c5b322047f444f3369f5aa4db897ef922bf5e6e9aa7eff647608080f39ac37e3  lc_f1_t9-K.png
~~~

Drawing code sits on branch `scratch/real-earth` at commit `3290e4b4bf` (not pushed), checkout `/Users/kang-sw/.ws-worktrees/devenv/venus-naturist-morphine`, folder `agents-plugin-tool/frontend/scratch-terrain`. Committed files are `shoot.cjs`, `limiter.cjs`, `env.sh`, `views.json`, `whole-random.ts`, and `near-trees.ts`.

Uncommitted dependencies sit in `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/handclaspregroupjailerfrown/light-repro/` (original cache expires after 7 idle days). Preserved copies of all 4 dependencies and 7 earlier pictures sit at `/Users/kang-sw/.ws-worktrees/devenv/superbowl-easing-fanfare/tt.logs/{light-repro,light-0903,light-repro-SHA256SUMS}` with all 11 hashes verified. Most of the patch touches near ground (off here), untested whether the patch leaves these pictures unchanged.

~~~text
6f1f2228f069a9004f997e1780e630172940c74e5400e3175a0c92ec07deb31d  uncommitted-on-3290e4b4bf.patch (near-surface.ts, near-town.ts, real-ground.ts, ref-ground.ts, wild-near.ts)
cb82c540515efa044404d0168ccdc4420870a3cfd248c0ada69d07ee7ac6afd8  desk-light.sh
2266b550c712db6022f91c4c28ca330b72ce30407cf31d3db6c22fa878b30d05  gallery-scenery.mjs (locally built page bundle)
ac0e936dccb234a9118666ec408e7e15f186d18b23a5bba15051adcc6d527d9a  scenery_world.wasm (placed in scratch-terrain/dumps/)
~~~

Command run on `wsl-build` via `exec.locked` with `sync_dirs` `agents-plugin-tool` (preceded by the `env.remote-build-wsl-profile` toolchain line, `PLAYWRIGHT_BROWSERS_PATH`, and `WS_PLAYWRIGHT_MODULE`). `env.sh` selects the RTX 5080 via D3D12 (`GPU=1`, renderer recorded in `log.txt`). `limiter.cjs` runs automatically on a real card (25 ms target piece, over 50 ms too long, pause 0.3 of piece length, stop 500 ms, 200 ms sampling into `card.csv`).

~~~text
cd agents-plugin-tool/frontend/scratch-terrain
R=/home/sw/ws-build/earth-land-light-261228-937c01a0db.yq4KD4IO
S=-0.53457,0.69466,-0.48133
SET="ywtown_t9=$R/t9/ywtown f1_full=$R/full/f1=$S f1_t9=$R/t9/f1=$S" bash desk-light.sh
~~~

For a matched `f1` pair alone, pass `SET="f1_full=$R/full/f1=$S f1_t9=$R/t9/f1=$S"`. Entries follow `name=folder[=sun]` where `ywtown` reads its own `sun.txt` (`-0.68903 0.37461 -0.62041`, 22 degrees up). For future matched drawings, pass `SPEC="K:near=0"` to `desk-light.sh` to override the old `sine=1` default, with the same switches and both sides in one run. Historical inner command uses `sine=1` only to match older pictures drawn before `3290e4b4bf` switched the default to whole numbers, scale `2` produces `1652x960` from an `826x480` page, and `near=0` disables near ground.

~~~text
node shoot.cjs ../../internal/wsdashboard/assets/generated/gallery-scenery.mjs desk-light "K:near=0;sine=1" lc_ywtown_t9,lc_f1_full,lc_f1_t9 2
~~~

Separate from WSL rendering commands, the preserved readout-only historical diff helper sits at `tt.logs/tools/pic.cjs` (`sha256` `54938fe414667d5a8c1476d496dd31b1d9d41521c8ccdf21160e20761637eeef`). Run from the worktree root with Homebrew `ffmpeg` and `ffprobe`. Because it prints rounded shares, the new offline pass/fail check compares raw integer counts (`count * 2000 > pixel count`).

~~~text
node tt.logs/tools/pic.cjs diff A.png B.png out.png 8
~~~

Verified `meta.json` md5 values are `8efb77cad0aead561bdb97542c826005` for `t9/ywtown` and `cc1c0007d6db7c4290b3111a7394a729` for both `full/f1` and `t9/f1` (other inputs covered by `T9-SHA256SUMS`, not re-hashed by Lane 1). Outputs land at `desk-light/lc_<name>-K.png`, `log.txt`, and `card.csv`.

Historical earlier pictures in `<scratch folder>/light-0903/` were drawn from an uncopied working copy before `limiter.cjs` and whole numbers were committed, so no commit or patch reproduces them exactly. The new Yeongwol full render matched the 08:53 full byte for byte (SHA256 `d52b49f4661d925c2fb3c98317802d65da27ddf5ba38449f0f4af64599e7d3a1`). Sils therefore retains its earlier result. Yeongwol used the same drawing state for full and final in separate runs. Both sides of future acceptance pairs must be drawn together. The archived `tt.logs/light-1017/` full PNG, log and card samples have hashes in `tt.logs/light-1017-SHA256SUMS`. The final PNG is `tt.logs/light-1013/lc_ywtown_t9-K.png` (SHA256 `2e825d4ba25fc9ddaa5de106e7a06120ce76ce7b7f019158263aa222d0e96d9f`). Use the `f1` matching pair only (one browser, one run, one code state) as the reproduction example.

~~~text
18955d47a887857b9051cae06049af79e55916bb535a9c24621a8f578beedd15  lc_valley30_full-K.png
5f978ffe011366acca1115b84b4ee6c5d1d8b272a3a696a7cd08db4aabdf68bc  lc_valley30_ref-K.png
b5e15451db4f70aeb9dddf9d7c6e810bcf86ac0dde2b251d1f13b927c1377c87  lc_valley30_t5-K.png
129126839a2e3e8cfca9d8b4eda9c65ca9852877406d653e34643dd76b1597b5  lc_valley30_t9ab-K.png
d52b49f4661d925c2fb3c98317802d65da27ddf5ba38449f0f4af64599e7d3a1  lc_ywtown_full-K.png
816fc3dba38d39d96596d803630d637540db4394a6d8bceebd7afd233966823a  lc_ywtown_ref-K.png
75003aa932898cc44f582377a6eb52cd1f9904a7c019a4701313f667a5e1eab8  lc_ywtown_t5-K.png
~~~
