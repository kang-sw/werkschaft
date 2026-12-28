---
title: '갤러리 풍경: 쓰지 않는 지구 자료 코드 지우기'
related:
  261227-epic-scenery-any-place-on-earth: stopped project these parts belong to
  261227-feat-scenery-earth-place-data: landed part (place data reader and daemon routes)
  261227-feat-scenery-earth-climate: landed Phases 1 and 2; remaining ticket will be dropped separately, not a prerequisite
  261228-feat-scenery-earth-land-light: landed part (terrain light)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: f32a9245e7d2cbd3
promoted: 2026-12-28
completed: 2026-12-28
---

# Remove the unused Earth parts from the gallery scenery

## Background

The Earth line (`261227-epic-scenery-any-place-on-earth`) was to let a user pick any point on Earth and see a landscape built from map data. On 2026-12-28 the owner stopped that work in this repository and handed the research over to another project. Three parts had already landed on `develop`, and no screen uses any of them:

- place data reader and its daemon routes (`bcb5e5b27a`, shipped in v0.57.1),
- climate table, season and ground cover (`c54ab36912`, shipped in v0.57.1),
- terrain light (`75bc8080ea`, `develop` only).

Their three embedded source assets total 551,919 bytes: `earth-climate-v1.bin.gz` 536,800, `NOTICE-earth-climate-v1.txt` 13,980, and `scenery_place_services.json` 1,139. These are source-blob sizes, not measured binary savings. The earlier trace estimated about 216 KB of the 2.24 MB `gallery-scenery.mjs` bundle; that share has not been reproduced by a build. The existing generated bundle is 2,239,225 bytes, but its build revision is unverified. Live daemon routes can fetch from two outside map services although no screen asks for them.

## Decisions

- Owner (396)=a, 2026-12-28, exact reply chip `396,397=a`: remove the landed Earth parts that no screen uses. Rejected: keep them for a later use; the code stays readable in git history and in the export made for the other project.
- Owner (395)=a, 2026-12-28, exact reply chip `(395)=a`: this repository stops its own real-place landscape work; the sceneries already in the app stay. This supersedes the unfinished Earth integration plans in the related epic and children.
- Compatibility tier T0: no released screen calls the removed routes, no config key and no durable store changes. Record removal of the released private routes in `ai-docs/manuals/release-compatibility.md`.

## Constraints

- `agents-plugin-tool/frontend/earth-climate-v1/climate.csv` and `README.md` keep their paths on `develop`. The third-party notice inside the shipped v0.57.1 binary links to their `develop` URLs, and the licence chosen for that table promises a machine-readable copy.
- `climate.csv` stays published, so its licence and credit text must stay next to it: whatever `README.md` today takes from the embedded notice file, or links to in removed code, has to be readable in that folder or through a link pinned to commit `2131cd8e95`.
- Every scenery that a user can open today must look and behave the same. `scenery/math-utils.ts`, `src/lib/offscreen-worker.ts`, the gallery bundle and host, the worker-source plugin of `build.mjs`, the shader packs with `/api/scenery/packs`, and `TrustedWrite` are shared and stay.
- The export for the other project reads fixed commits. Do not rewrite history or delete branches.
- An existing `scenery-place` folder on a user's disk stays untouched, as already communicated to the owner. Remove the creation/use code; add no cache migration or deletion.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- e83aeb908b (2026-12-28, commit): "Owner authorization (362)=a requires the Earth climate policy note to reflect ODbL 1.0 for the derived database and DbCL 1.0 for contents while retaining original differing upstream terms." — bearing: constrains
- 261227-feat-scenery-earth-climate (2026-12-28, commit 00d1e058c5): "Records exact repo paths for climate.csv and README.md with the stability note that they must not move because shipped versions link to them" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/scenery/earth/, frontend/earth-*.ts, frontend/land-light-trial/, internal/wsdashboard/scenery_place* and scenery_climate*, notice policy/generator/outputs, compatibility row 130 |
| scope.surface | cross-module | gallery-scenery.ts#L7-L19; daemon_http.go#L121; page_routes.go#L361-L368; notice policy.json#L208-L214 |
| scope.new_public_symbol | no | Phase 1 removes the Earth exports/routes; gallery-scenery.ts#L1-L19 and scenery_place_routes.go#L100-L103 |
| scope.new_type_contract | no | Existing Earth types are retired with their consumers; gallery-scenery.ts#L7-L19; retained shared types.ts exports at L6 |
| scope.test_surface | existing | Earth tests retire; generated_assets_test.go#L25-L48, gallery_scenery_asset_test.go#L16, about_test.go#L106, frontendcontract and existing scenery browser suites remain |
| complexity.reuse_points | confirmed | scenery/math-utils.ts callers include scenery-renderer.ts#L10; worker-source plugin build.mjs#L149-L180; shared offscreen-worker.ts callers scenery-mount.ts#L21 and scenery-worker-proxy.ts#L17-L18 |
| complexity.side_effect_risk | moderate | Remove daemon startup/shutdown/cache and outbound map routes while preserving existing disk data; daemon_start.go#L658-L660 and L697, daemon_runtime.go#L504 |
| risk.correctness | moderate | Shared gallery entry, static dispatch and startup fields change; gallery-scenery.ts#L1-L19, page_routes.go#L355-L368, daemon.go#L489-L490 |
| risk.fit | moderate | Owner requires existing visible sceneries and published CSV/credits to remain; README.md#L3 and L25-L33, NOTICE-earth-climate-v1.txt#L30-L41 |
| risk.test | moderate | No test run in this trace; browser fixtures may skip; scenery_picker_browser_test.go#L16-L18 and scenery_portal_browser_test.go#L21-L23; build sizes need before/after measurements |
| risk.security_or_contract | moderate | Retire released guarded private routes and two fixed outbound hosts, retain access guard and stable data links; access.go#L228-L287, scenery_place_services.json#L4-L15, release-compatibility.md row 130 |

All table paths start at `agents-plugin-tool/`. TypeScript source references such as `gallery-scenery.ts`, `scenery/math-utils.ts` and unqualified `scenery-*.ts` files resolve under `frontend/src/`; `build.mjs` resolves under `frontend/`. Unqualified Go files and `NOTICE-earth-climate-v1.txt` resolve under `internal/wsdashboard/`; `README.md` is `frontend/earth-climate-v1/README.md`; `policy.json` is `third_party/notices/policy.json`; `release-compatibility.md` is the repository manual. Source evidence below is pinned to `2131cd8e95`.

## Phases

### Phase 1: Remove the Earth code, its routes and its embedded data

After this phase nothing from the three landed parts is built, embedded, served or tested, and the daemon has no code path that contacts the two map services.

Scope, regrounded by read-only source searches at `2131cd8e95` on 2026-12-28 (search again before editing). Paths below are relative to `agents-plugin-tool/` unless stated otherwise:

- Frontend: `frontend/src/scenery/earth/` with its fixtures and tests, the Earth exports in `frontend/src/gallery-scenery.ts#L7-L19`, root helpers `frontend/earth-place.ts`, `frontend/earth-climate.ts`, `frontend/earth-climate-elevation.ts`, `frontend/earth-climate-etopo.ts`, and `frontend/land-light-trial/` including its standalone node test and `picture/` Go package.
- Daemon: `scenery_place*` and `scenery_climate*` in `internal/wsdashboard/` with their tests, `scenery_place_services.json`, `earth-climate-v1.bin.gz`, `NOTICE-earth-climate-v1.txt`, and the route registrations for `/api/scenery/place`, `/api/scenery/place/{id}`, `/s/earth-climate-v1.bin` and `/s/earth-climate-v1.txt`.
- Outside those file families, remove the place fields from `daemon.go#L489-L490`, registration from `daemon_http.go#L121`, startup opening/timing from `daemon_start.go#L658-L660`, close calls from `daemon_start.go#L697` and `daemon_runtime.go#L504`, and the two climate switch cases in `page_routes.go#L361-L368`. The guarded shared `/s/` dispatch remains.
- Notices: the Earth vendored entry in `third_party/notices/policy.json#L208-L214`, Earth-specific preamble in `scripts/generate-third-party-notices.py#L577-L579`, and regenerated `THIRD_PARTY_NOTICES.md` at the repository root and `internal/wsdashboard/assets/third-party-notices.md.gz`. Keep the generic generator. In root `.gitattributes#L77-L78` keep the `climate.csv` attribute and remove only its obsolete bundle comment.
- Retained data guide: `frontend/earth-climate-v1/README.md#L3` links to the notice being removed; L17 and L27 also describe/defer to it. Update those references under the existing licence/credit retention constraint; preserve all upstream terms currently available in the notice.
- Docs: repository `ai-docs/manuals/release-compatibility.md#L281` is scenario 130 for place routes and cache. There is no climate-asset row in this revision; record the removal of both private route families without leaving deleted source/test pointers presented as current behavior.

Out of scope: the hand-made sceneries, `261227-chore-gallery-scenery-landed-scenes-follow-up`, and closing the other Earth tickets. The climate ticket is still `ready/` with Phases 1 and 2 landed and Phase 3 unfinished; its separate drop is not a prerequisite. Existing `scenery-place` cache folders stay untouched.

#### Outside-folder tests, contracts, lists and budgets

The inventory below covers the tracked files at `2131cd8e95` searched for Earth import paths, exported entry points, private route names, `scenery-place`, `earth-climate`, `land-light`, and the hosts `tiles.openfreemap.org` and `tiles.mapterhorn.com`. Notice policy/generator/output files were inspected separately. No builds, test runs or runtime caller trace were performed; rerun the searches on the implementation revision.

| Surface outside removed folders | Current references and treatment |
|---|---|
| Direct Earth tests and test entry lists | No additional Earth-specific test file or explicit entry found outside the removed families. `frontend/package.json#L7-L13` discovers `src/**/*.test.ts`; `frontend/tsconfig.json` includes `src/**/*.ts`. The standalone `land-light-trial/check-output.test.mjs` and `picture/main_test.go` go with that directory. |
| Frontend contracts and browser allow list | No removed-family reference found in `internal/frontendcontract/` including `allowlist.tsv` and `jstestwait-baseline.tsv`, `internal/wstestutil/testdata/`, `frontend/test-node-suites.mjs`, or `scripts/browser-allow-list.txt`. Keep generic contracts and non-Earth entries. |
| Build entries and generated assets | `frontend/build.mjs#L79-L82`, L264 and L697-L703 derive top-level entries/expected outputs; no Earth-specific entry/list. `internal/wsdashboard/generated_assets.go` retains the gallery module. `TestGeneratedAssetEmbedSmoke` (`generated_assets_test.go#L25-L48`) expects its `mount` export; `TestGallerySceneryAsset` (`gallery_scenery_asset_test.go#L16-L96`) checks its hash/name and page attributes, with no byte-size budget. Keep these checks. |
| Page and route consumers | Gallery module use remains in `pages.go#L806`, L1081, L1297, `assets/gal-launch.js#L144`, `assets/dashboard-scenery-shell.js#L152`, `page_routes.go#L355-L359` and `weather_browser_test.go#L86`. No Earth export consumer or separate removed-route allow list was found outside the named daemon wiring. |
| Shared browser suites | Keep `TestSceneryPickerBrowser`, `TestSceneryPortalBrowser`, `TestWeatherBrowser`, `TestGalleryBrowser`, `TestGalleryLaunchBrowser`, `TestGalleryInlinePreviewBrowser` and `TestGalleryGlobalPanelsBrowser`; corresponding `testdata/{gallery-launch,scenery-picker,scenery-portal,scenery-trace,weather}.browser.cjs` cover the retained module/host. |
| Notice contracts and release lists | `about_test.go#L106-L112` checks the served notice against the root file; `internal/wsrsrc/notices_packaging_contract_test.go#L12-L33` checks release copies. `scripts/build-release-assets.sh#L40-L49` and repository `.github/workflows/ws-mcp-ci.yml#L257-L258` run the generator/checks. These are generic consumers, not Earth-specific assertions; keep them and regenerate outputs. |
| Byte budgets | No Earth/gallery-bundle or Go-binary byte budget found in the targeted build, contract and asset-test searches. `scenery-host.test.ts#L902` uses 2,100,000 as a canvas pixel cap, not bundle bytes. The 216 KB claim and before/after binary delta remain unverified; numeric searches do not prove absence of every possible budget. |

Do not confuse the removed Earth line with the companion-stage `earth` preset/`shader-earth.ts`, `.gl-scenery-place` city-picker CSS/tests, or hand-made ground/sky shader variables. Keep shared `math-utils.ts`, `lib/offscreen-worker.ts`, `lib/offscreen-worker-testing.ts`, testwait helpers, `worker-source:`, `acceptsGzip`, `etagMatches`, `readMethod`, `TrustedWrite`, the gallery host/bundle and shader packs.

Verification:

- `climate.csv` and `README.md` are at their old paths. The CSV is byte-identical to `2131cd8e95`: 8,848,815 bytes, SHA-256 `4d08151eef73c71b41912ce96110af8a04b181899e0f4859038d1848d267b225` (`NOTICE-earth-climate-v1.txt#L32-L33`). Every link in the retained README resolves and full credits/terms remain accessible.
- Frontend `npm run typecheck`, `npm test`, `npm run test:node`, `npm run contract` and `npm run build` pass. The notice generator `python3 scripts/generate-third-party-notices.py --check` reports no difference after regeneration, and its unittest suite passes. Go build, vet and the `internal/wsdashboard` tests pass; retain the generated-asset, about-notice and release-notice packaging checks listed above.
- A source/import/build/registration search finds no live reference to the removed identifiers, routes or two map-service hosts. Record intentional matches in retained data/credits, the compatibility removal record, tickets/history and any absent-route assertions; distinguish unrelated names listed above.
- Bundle and binary size before and after are recorded in the Result from builds of known revisions with the same settings. Source-asset totals are not a substitute for these measurements.
- The existing scenery browser tests listed above pass with their required browser fixtures enabled, rather than silently skipping. A request authorized by the existing access guard to each removed route, including a place-id route, gets the ordinary not-found answer. Unauthenticated requests still meet the shared access guard. Source fallback evidence: `daemon_http.go#L182` and `page_routes.go#L19-L22` for place routes; `page_routes.go#L458-L461` and L606-L611 with `registry.go#L70` for climate asset names.

### Result (96aa388dbf) - 2026-12-28

Removed the unused Earth frontend modules, helper/trial programs, daemon place and climate code, private routes, embedded assets, startup/shutdown ownership, and Earth notice registration. The existing gallery sceneries, shared math/offscreen helpers, worker-source build plugin, shader packs, access guard, and CSV publication paths remain. No unnamed production consumer was found.

Implementation checkpoints: frontend `383bf0b8d3`, daemon/routes/tests `6153912ece`, retained data guide/compatibility `d3d7918c20`, notices `99389c1be5`, and review repairs `96aa388dbf`. All source changes are committed on `impl/develop/quirk-aloe-lair`; base is `d54d3c45fac2af567d94d5b556f0bb69bb9f491d`.

Verification:

- Frontend typecheck and the focused retained scenery tests passed (385 pass, no skips). Integrated frontend build produced 107 bundles; `npm test` passed 5,689 tests with 3 browser-gated skips and no failures; `npm run test:node` and `npm run contract` passed. Frontend/build/test inputs are unchanged after that verification.
- At `99389c1be5`, package-assets precheck/generate/check, Go build/vet, default `internal/wsdashboard` tests (10,755 pass, 8 opt-in skips, no failures, 1,050.7 s), release-notice packaging, and test static guards passed. The three new retired-route tests also passed a targeted race run with no races. There was no unfiltered race run.
- After the single review-repair commit's content was prepared, focused `go test -count=1 -run '^TestSceneryRetiredRoutes' ./internal/wsdashboard`, the two about-notice consistency tests, release-notice packaging, generator `--check`, 29 generator unit tests, and the production Go build passed. The full dashboard suite was not repeated after these test/notice-only changes. Total actual warnings from the verification commands: 0; broad log matches for “warning” were test names. An npm update notice was informational.
- Authorized GET/HEAD requests to all four removed routes, plus local authorized POSTs to both place routes, return the ordinary missing-route response. Unauthenticated local and remote requests remain behind the access guard. Real daemon start/close leaves a fresh cache absent and preserves a pre-existing cleanup-shaped `0123456789abcdef0123456789abcdef.v1.part` file unchanged. No runtime code opens, reads, migrates or deletes an old `scenery-place` folder.
- Source/import/registration/host searches found no live removed Earth symbol or map-service host. Intentional references are retained data/credits, the compatibility removal record, absent-route assertions, tickets/history, and unrelated companion/city-picker names.

Size measurements used known base and final source revisions, Node `v25.9.0`, Go `go1.26.2 darwin/arm64`, and equal binary flags `-p 4 -trimpath -buildvcs=false -ldflags="-s -w"` (the final rebuild used equivalent `-p=4`). These are built artifact sizes, not source-asset estimates.

| Artifact | Base d54d3c45fa | Final 96aa388dbf | Change |
| --- | ---: | ---: | ---: |
| gallery-scenery.mjs | 2,239,225 bytes | 2,022,485 bytes | -216,740 bytes |
| stripped ws-mcp | 134,104,658 bytes | 133,106,930 bytes | -997,728 bytes |

Final SHA-256: gallery `6f2b1ea5be9260273d83228b74aaa9c61b5f63b8b9d3fc59733325587e08ec49`; binary `9f61e1f06a854d86fe58ba33459f65170c00a41cc3e3eab7d8cc55bc5864e3cb`.

Browser verification ran with required fixtures enabled and 0 silent skips. Browser inputs are unchanged by the review repairs. Remote runs were headless, capacity-gated and limited to four cores and 6 GiB; the lead explicitly authorized exactly two serial Mac headless Gallery comparisons.

| Gate | Candidate / base evidence | What it checks for the user |
| --- | --- | --- |
| Picker | PASS 307.82 s; retained covered inputs unchanged | Selecting and remembering a scenery, including fallback for a removed ground. |
| Portal | Isolated candidate PASS 237.54 s; base PASS 228.87 s; first candidate run was killed at 240.69 s. Lead accepts the isolated pass; the 240 s limit was not changed. | Opening and interacting with a scenery portal, first paint, clipping, overlays and clean close. Both revisions run close to the host's limit. |
| Weather | Candidate FAIL 8.77 s / base FAIL 8.82 s at `weather.browser.cjs:152`: “mounted runtime solar direction shifts from fixed-anchor fallback at 05:30”. | Live-weather scenery lighting should move the sun away from the fallback position. Both revisions fail this check; an actual client defect beyond this harness result was not established here. |
| Gallery | Mac candidate FAIL 38.49 s at `gallery.browser.cjs:1043:28`: `TypeError: Cannot read properties of null (reading 'side')`. Mac base FAIL 38.41 s at the same `gallery.browser.cjs:1043:28` with the identical error. Both reached and passed line 597. | Docked pages, retained frames and navigation at the bottom wheel edge. The synthetic wheel check finds no page-flip indicator; the same failure on the unmodified base establishes an old fault. |
| Launch | Candidate FAIL 12.24 s / base FAIL 10.62 s at `gallery-launch.browser.cjs:525`: expected computed background to differ from `rgba(0, 0, 0, 0)`, but it was transparent. | Quick-launch appearance and interaction. Both revisions fail the background check; whether a user sees the wrong background on other hosts was not established. |
| Inline preview | PASS 8.94 s | Opening an inline scenery preview. |
| Global panels | PASS 45.06 s | Gallery panels retain their expected interaction and lifecycle. |

Remote Gallery candidate failed at line 1043 twice (39.60/39.68 s); the remote base stopped earlier at line 597 three times (11.62/11.82/11.84 s): the docked frame-retention list included the synthetic `deep` marker rather than only `alpha`/`beta`. That remote base never reached line 1043. These assertions read synthetic iframe DOM/frame-document markers and transient wheel-pill state, not mockup files or git data; the relevant fixtures/hashes and build inputs matched. The two Mac runs resolve attribution under the lead's rule. Weather, Gallery and Launch are allowlisted at `scripts/browser-allow-list.txt:76,46,47`; existing tickets `261227-research-browser-red-leftovers`, `261227-bug-gallery-page0-bottom-wheel-flip-pill-missing`, and `261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds` retain those faults. Lead directed that the old failures not be repaired in this removal ticket.

Published data: CSV remains byte-identical to `2131cd8e95`, 8,848,815 bytes, SHA-256 `4d08151eef73c71b41912ce96110af8a04b181899e0f4859038d1848d267b225`. README and CSV paths are unchanged. Full credits/terms remain accessible through the notice pinned to `2131cd8e959cd26e3ccdbc56bdb688cf732c09b2` (HTTP 200); both licence links returned 200, as did the New and NOAA DOI targets. The unchanged Harris DOI resolved (302) to Nature, whose article endpoint returned 503; this existing upstream availability limitation prevents claiming that every final endpoint returned 200.

Review: FULL four-large-lens coverage of `d54d3c45fa..99389c1be5`, followed by one fresh four-large-lens finding-closure review of `99389c1be5..96aa388dbf`. Together these cover all implementation changes through `96aa388dbf`. Both rounds had 0 Critical/Important findings and independent clean receipts; every artifact, including clean reports, was inspected and none emitted an escalation signal. All four initial minors were closed in one commit. One new Minor remains as a follow-up, per the lead's instruction to stop after one delta review: POST tests omit `Origin` (`scenery_retired_routes_test.go:31-32`), so they are authorized local requests, despite the repair commit's inaccurate “same-origin” wording. They still detect restoration of the shipped handlers through 403/405 versus ordinary 404. A future test edit can add an explicit same-origin header.

Decisions: compatibility T0 is recorded in existing scenario 130; reserved row 145 was not consumed. Historical export branches and published data were retained. No new cache cleanup/migration was introduced. No daemon rerun, live-source swap, live credential use, push or merge occurred.

Omitted: no additional browser runs after the lead's bounded comparison; the rest of each red browser gate is unverified past its first failure. No full-package race suite (no new concurrency change), broad suite repetition after test/notice-only repair, unrelated Earth ticket closure, or branch merge/push. Passing checks are reused only for unchanged inputs; focused checks cover the changed test and notice contracts. Evidence/logs are under `/tmp/earth-removal-quirk-evidence/` and ignored `tt.earth-removal/`.
