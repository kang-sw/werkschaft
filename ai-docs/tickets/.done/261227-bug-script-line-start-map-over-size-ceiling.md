---
title: "대시보드 스크립트 줄 위치 표가 크기 한도를 넘음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: same test package; its reds are triaged separately
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 16c93dcad0f58c6f
sage-review-completeness-reviewed: 16c93dcad0f58c6f
promoted: 2026-12-27
completed: 2026-12-27
---

# Dashboard script line-start map exceeds its size ceiling

## Background

`TestScriptLineStartMetadata` (`agents-plugin-tool/internal/wsdashboard/`) fails
on `develop`: the script line-start map that the jank recorder uses to map
positions back to source files is 501,665 bytes at `86a1832f3d`, over the test's
500,000 byte ceiling.

Measured by a read-only diagnosis on `86a1832f3d` (2026-12-27):

- Checkout with built bundles: 501,665 bytes, red.
- Same checkout with `assets/generated/` emptied to its placeholder: 448,801
  bytes, green. The loaders (`embeddedDashboardAsset` at `pages.go:896-916` and
  `readWithWordNavFor` at `pages.go:986-997`, with `readNamedScriptParts`
  skipping empty reads at `pages_script_map.go:183-185`) treat a listed but
  missing generated `.mjs` module as empty, so an unbuilt checkout passes
  without saying that part of the map was not measured.
- `898c7c9830`, an older ancestor, already recorded 502,413 bytes. A later green
  report on `c091fb0982` was therefore most likely an unbuilt checkout. This is
  an inference; that run was not inspected.
- No stray or duplicated input: the file lists are explicit, the `.mjs` modules
  are shipped, and only 4,638 of 447,750 delta bytes repeat between the file and
  frame groups. The size is real growth, and about 448k of it is the
  `lineDeltas` strings.

Effect: every branch that runs this test on a built checkout sees a red it did
not cause, and range sweeps cannot clear on a red suite.

## Decisions

Technical items settled by the lead under the Owner's standing low-risk
autonomy for internal test stabilization.

- (8618) Compact the encoding with mixed-radix `[0-9a-z]*[A-Z]` and no
  separators: for each delta, emit `floor(delta / 26)` in lowercase base-36
  (`0`–`9`, `a`–`z`; empty when `0`) followed by `delta % 26` as the
  terminating uppercase letter `A`–`Z`, and decode in one character loop instead
  of `split` plus `parseInt`. Result size is not yet measured (to be recorded
  in Phase 1 Result from a `WS_REQUIRE_FRONTEND_BUILD=1` run); the ceiling
  stays at 500,000 bytes (if the measured size still exceeds 500,000 bytes,
  stop and report rather than raising the ceiling). (Supersedes the earlier
  uppercase-last-base36-digit sketch, which was ambiguous for caseless digits
  `0`–`9`.)
  Rejected: Base64-VLQ (needs a 64-char lookup table for a small gain); pure
  base-26 (already needs 3 chars from 676); raising the ceiling to 600,000
  (only moves the limit and ships the same bytes to every page that loads the
  map).
- (8619) Rename the JSON field to `lineCodes` (`LineCodes string` /
  `json:"lineCodes"`). `lineIndex` drops `lineDeltas` and keeps `lineStarts`
  for legacy fixtures. Accepted degradation in both mixed-version directions is
  the existing `approx-fallback` (`localLine: null`, `~` approximate line
  `<file>:~<approxLine>+<charOffset>`), never an exact-looking wrong line.
  Rejected: keeping `lineDeltas` (old reader would decode to plausible but
  wrong exact lines); changing `resolveRangeList` to report `"unmapped"`
  instead of `approx-fallback` (the immutable `v0.56.2` reader already degrades
  to `approx-fallback`, and `testdata/jank-recorder.test.cjs:476-504` pins the
  approximate-line fallback).
- (8620) The size test must not pass on an unbuilt checkout without saying so:
  when a listed module is missing it fails or skips with a message that names the
  missing module and the build command, following the existing rule for tests that
  need a frontend build.
  Rejected: leaving the silent pass, because it already produced one misleading
  green report.
- (8621) Compatibility tier: **T1 display-degraded** (patch-allowed).
  `lineDeltas` shipped in `v0.56.2` (`v0.56.2:agents-plugin-tool/internal/wsdashboard/pages_script_map.go`)
  and is read across shell/iframe reloads (`dashboard-jank-core.js:168-177,190-198,267-274`);
  renaming it to `lineCodes` degrades mixed-version attribution to
  `approx-fallback` with zero writes or corruption. Record Scenario Sheet
  **Row 120** in `ai-docs/manuals/release-compatibility.md` marked
  `[Unreleased as of v0.56.2]`; do **not** advance the `"Next new row number"`
  allocator line (leave `develop`'s line unchanged for the lead to update after
  the wave).

## Constraints

- Mapping results stay identical: for every listed script, decoding `lineCodes`
  gives the same line starts as before the change.
- The runtime loader's tolerance for a missing module (`embeddedDashboardAsset`,
  `readWithWordNavFor`, `readNamedScriptParts`) is not changed; only the test
  reports it.
- Pages and daemon of different builds may meet across a reload (for example,
  an already-open shell reading a newly loaded descendant iframe's
  `window.__wsJankMap` via `scriptContext` in `dashboard-jank-core.js:168-177`).
  The only acceptable degradation is the existing `approx-fallback`
  (`localLine: null`, `~` approximate line) in jank reports, never an
  exact-looking wrong line.
- `dashboard-jank-core.js` must preserve the zero-IO, zero-timer, zero-layout-read
  invariants pinned by `testdata/jank-recorder.test.cjs:185-194` and the `''`
  concatenation contract across `dashboard-jank-core.js`,
  `dashboard-jank-ingest.js`, and `dashboard-jank.js`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- `3a3c59ff53` (2026-12-04, commit): "Extracted the cohesive script assembly and UTF-16 source-map helpers (readDashboardSource, scriptFileRange, scriptSourceMapData, scriptPart, assembleScriptParts, readNamedScriptParts, assembleDashboardScripts, ...)" — bearing: supports
- `2faede8138` (2026-12-24, commit): "Leaf 1 of 261224-refactor-split-dashboard-audit-and-jank-assets: verbatim line-slice split with zero runtime/byte change on '' concatenation, preserving LF endings and attached docblocks." — bearing: constrains
- `4811751c7d` (2026-12-24, commit): "Owner-authorized Wave 1 Batch 2B mechanical refactor ((6927)=a, (6928)=a) with T0 transparent served-byte parity verified against base 71d846e8999f6eb66927f81ce6f61c031ef17558." — bearing: supports
- `5914b1a3a5` (2026-12-25, commit): "Verbatim cuts (part1+part2 cmp-identical to HEAD files): locks L464/465, git-log before glWalkTo L531/532, hud L387/388, cards-gallery-global L538/539; all <=30720 B, 0 CR." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/pages_script_map.go`, `assets/dashboard-jank-core.js`, `jank_sourcemap_test.go`, `testdata/jank-recorder.test.cjs`, and `ai-docs/manuals/release-compatibility.md` (Row 120) |
| scope.surface | internal | Unexported Go types `scriptFileRange`/`scriptSourceMapData` and `lineStartDeltas` (`pages_script_map.go:60-86,228-238`) and internal JS helper `lineIndex` (`dashboard-jank-core.js:190-198`) serialized into daemon-to-browser `window.wsSourceMap` JSON |
| scope.new_public_symbol | no | No exported Go symbols or new `window.WsJank` API methods (`dashboard-jank.js:603-633`); only internal encoder/decoder and JSON field rename |
| scope.new_type_contract | no | Renames one JSON field tag on existing unexported `scriptFileRange` (`pages_script_map.go:60-68`) without introducing a new Go type or public schema |
| scope.test_surface | existing | Updates `TestAssembleDashboardScriptsNonASCIIBoundary`, `TestScriptLineStartMetadata`, `testLineStarts` (`jank_sourcemap_test.go`) and fixtures/tests in `testdata/jank-recorder.test.cjs` |
| complexity.reuse_points | confirmed | Reuses `generatedModuleName`/`generatedAssetFrom` (`generated_assets.go:53,108-112`), `WS_REQUIRE_FRONTEND_BUILD` skip/fail pattern (`auth_refresh_ui_test.go:102-108`, `files_sort_group_assets_test.go:72-78`), and `resolveRangeList` fallback (`dashboard-jank-core.js:267-274`) |
| complexity.side_effect_risk | low | Pure in-memory encoding/decoding and test checks; zero disk/store writes, zero timers, zero extra network/DOM I/O (`jank-recorder.test.cjs:185-194`) |
| risk.correctness | moderate | Encoding/decoding bug in UTF-16 line-start deltas corrupts LoAF line attribution across all dashboard, frame, and resource scripts; covered by full round-trip checks in `TestScriptLineStartMetadata` |
| risk.fit | low | Localized to the source-map encoder, JS reader, and their unit/Node test files under `agents-plugin-tool/internal/wsdashboard/` |
| risk.test | moderate | `TestScriptLineStartMetadata` currently passes silently on unbuilt checkouts; must honor `WS_REQUIRE_FRONTEND_BUILD=1` fail vs local skip and keep both Go and Node (`jank-recorder.test.cjs`) suites green |
| risk.security_or_contract | moderate | Cross-version daemon-to-browser JSON field (`lineDeltas` shipped in `v0.56.2`) exchanged across shell/iframe builds (`dashboard-jank-core.js:168-177,190-198,267-274`); T1 display-degraded contract requires Row 120 in `ai-docs/manuals/release-compatibility.md` |

## Phases

### Phase 1: Compact the line-start map and make the size test honest

Change the encoder, the reader, their fixtures, and the compatibility sheet
together:

- `agents-plugin-tool/internal/wsdashboard/pages_script_map.go`: rename
  `scriptFileRange.LineDeltas` (`json:"lineDeltas"`) to `LineCodes`
  (`json:"lineCodes"`) (`:60-68`), update `assembleScriptParts` (`:128-172`),
  and update `lineStartDeltas` (or rename to `lineStartCodes`, `:228-238`) to
  emit the mixed-radix `[0-9a-z]*[A-Z]` encoding from `(8618)`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank-core.js`:
  update `lineIndex` (`:190-198`) to read `entry.lineCodes` in one character
  loop (dropping `lineDeltas`, keeping cached `_lineStarts` and legacy
  `lineStarts` array support for `exactMap` fixtures in
  `jank-recorder.test.cjs:581-590`) and preserve the existing `approx-fallback`
  branch in `resolveRangeList` (`:267-274`) / `mapLocation` (`:281-320`) per
  `(8619)`.
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go`:
  - Update `TestAssembleDashboardScriptsNonASCIIBoundary` (`:84-119`) and
    `testLineStarts` (`:430-442`) for `LineCodes` and the `[0-9a-z]*[A-Z]`
    encoding.
  - Update `TestScriptLineStartMetadata` (`:306-374`) by placing the
    missing-module guard and 500,000-byte ceiling check at the **end** of the
    test (after `:361-373` so an unbuilt skip does not drop the inline/bundle
    identity and `sourceURL` checks, or in a dedicated size test matched by the
    Verification `-run` pattern). Derive the checked generated `.mjs` set from
    the existing source-map manifests rather than a hand-copied list — covering
    `dashboardScriptFiles` (`pages.go:43-277`), `dashboardMentionScriptFiles` /
    `dashboardOverviewLeadScriptFiles` / `dashboardCardsLeadScriptFiles` /
    `dashboardShellScriptFiles` (`script_bundles.go:21-27`), the command scripts
    list (`command_assets.go:14`), `filesSortGroupModule` and the tracker
    prefix (`pages.go:1100,1183`), and `captureSerializationModule`
    (`preview_region_asset.go:63-80`) — and check each via `generatedAssetFrom`
    (`generated_assets.go:108-112`): when any listed module is missing,
    `t.Skip` with the missing module name(s) and `node frontend/build.mjs`
    unless `WS_REQUIRE_FRONTEND_BUILD=1`, in which case `t.Fatalf` (matching
    `auth_refresh_ui_test.go:102-108` and `files_sort_group_assets_test.go:72-78`).
- `agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs`
  (also run via `TestJankRecorderContracts` in `jank_sourcemap_browser_test.go`):
  update the `lineDeltas` fixtures (`:740-755`, `:805-818`) to `lineCodes` and
  add mixed-version `approx-fallback` tests for both directions per `(8619)`
  (asserting `attribution === 'approx-fallback'`, `localLine === null`, and
  `~` approximate `loc`), using a small frozen copy of the `v0.56.2`
  `lineIndex` helper inside the test file to cover the old-reader direction
  without invoking `git`.
- `ai-docs/manuals/release-compatibility.md`: add Scenario Sheet Row 120
  (`[Unreleased as of v0.56.2]`, T1 display-degraded) per `(8621)`, leaving the
  `"Next new row number"` allocator line unchanged.

Verification:

- `TestScriptLineStartMetadata` is green on a checkout with built bundles under
  `WS_REQUIRE_FRONTEND_BUILD=1` (with `-v`), with the measured byte size
  recorded in the Result.
- The same test on a checkout without built bundles gives the skip/fail message
  from `(8620)` (naming the missing module(s) and `node frontend/build.mjs`,
  failing when `WS_REQUIRE_FRONTEND_BUILD=1` and skipping under `-v` otherwise)
  and no plain pass, while still running the non-size metadata assertions.
- A round trip over all shipped scripts (`Files`, `FrameFiles`, `InlineFiles`,
  `ResourceFiles`) shows equal line starts from the old and the new encoding
  (a one-time comparison is enough).
- Mixed-version degradation explicitly asserts `attribution === 'approx-fallback'`
  (`localLine === null`, `~` approximate `loc`, never an exact-looking wrong
  line) in both directions: the new reader reading an old `lineDeltas`-only
  map, and a frozen `v0.56.2` `lineIndex` test fixture reading a
  `lineCodes`-only map.
- Go tests (`go test -run '^Test(AssembleDashboardScripts|SourceMap|FrameScriptSourceMap|ScriptLineStartMetadata|InlineScriptHTML|InlineIdentity|ScriptResourceLine|AssembleInlineCRLF|ReadNamedScriptParts)' ./internal/wsdashboard`)
  and the jank recorder Node suite (`node --test agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs`)
  pass.

### Result (10591bd7e4) - 2026-12-27

Landed in `47e3b81f62`, `82ef7cdbe3`, and `10591bd7e4`:

- **Go encoder & tests (`47e3b81f62`):** Renamed `scriptFileRange.LineDeltas` (`json:"lineDeltas"`) to `LineCodes` (`json:"lineCodes"`) and replaced `lineStartDeltas` with mixed-radix `[0-9a-z]*[A-Z]` `lineStartCodes` in `agents-plugin-tool/internal/wsdashboard/pages_script_map.go`. Extracted `commandShortcutModule` and `generatedCommandScriptFiles` in `command_assets.go` / `pages.go` so `TestScriptLineStartMetadata` derives its required generated `.mjs` list from existing manifests. Placed the missing-module guard and unchanged 500,000-byte ceiling at the end of `TestScriptLineStartMetadata` (after non-size metadata assertions): skips by default or fails when `WS_REQUIRE_FRONTEND_BUILD=1`, naming missing modules and `node frontend/build.mjs`. Added `TestLineStartCodesRoundTrip`, `TestLineStartCodesRejectsMalformed`, `TestScriptLineStartMetadataMissingModuleGuard`, and legacy-encoding parity checks in `jank_sourcemap_test.go`.
- **JS decoder & Node tests (`82ef7cdbe3`):** Replaced `lineDeltas` `split`/`parseInt` parsing with a single-loop `lineCodes` decoder in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank-core.js` (keeping legacy `lineStarts` array support and returning `null` on absent or malformed `lineCodes` so `resolveRangeList` falls back to `approx-fallback`). Updated fixtures and added mixed-radix boundary, malformed-input, and bidirectional `v0.56.2` mixed-version `approx-fallback` tests in `testdata/jank-recorder.test.cjs`.
- **Compatibility sheet (`10591bd7e4`):** Recorded Scenario Sheet Row 120 (`[Unreleased as of v0.56.2]`, T1 `display-degraded`) in `ai-docs/manuals/release-compatibility.md`, leaving the `Next new row number: 120` allocator line unchanged.

**Verification:**

- Built checkout (`node frontend/build.mjs --install`, 104 bundles): measured compact source map **502,634 -> 352,447 bytes** (ceiling unchanged at 500,000 bytes).
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -v -count=1 -run '^Test(AssembleDashboardScripts|SourceMap|FrameScriptSourceMap|ScriptLineStartMetadata|InlineScriptHTML|InlineIdentity|ScriptResourceLine|AssembleInlineCRLF|ReadNamedScriptParts|LineStartCodes)' ./internal/wsdashboard`: PASS (`compact source map: 352447 bytes`).
- Unbuilt checkout (`assets/generated/` emptied to placeholder, then restored to 104 bundles): default run SKIPs `TestScriptLineStartMetadata` after non-size checks naming all 29 missing modules and `node frontend/build.mjs`; `WS_REQUIRE_FRONTEND_BUILD=1` FAILs with the same message.
- `node --test internal/wsdashboard/testdata/jank-recorder.test.cjs`: 44 pass, 0 fail, 0 skipped.
- `go test -tags browser -v -count=1 -run '^TestJankRecorderContracts$' ./internal/wsdashboard`: PASS.
- `go test -count=1 -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil` and `go test -count=1 -run '^Test(FrontendSourceContract|JSTestwaitRatchet)' ./internal/frontendcontract`: PASS.
- Full `:large` Round 1 review (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance` over `c225153155..10591bd7e4`): all 4 clean (0 Critical, 0 Important; no escalation signal).

