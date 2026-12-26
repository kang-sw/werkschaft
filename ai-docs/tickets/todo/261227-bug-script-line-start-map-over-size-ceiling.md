---
title: "대시보드 스크립트 줄 위치 표가 크기 한도를 넘음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: same test package; its reds are triaged separately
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
  bytes, green. The loader (`embeddedDashboardAsset` in `pages.go`) treats a
  listed but missing module as empty, so an unbuilt checkout passes without
  saying that part of the map was not measured.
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

- (8618) Compact the encoding: drop the separators in the delta strings by
  marking the last base36 digit of each number with upper case, and read it with
  one character loop instead of split plus `parseInt`. Estimated result: about
  324,900 bytes. The ceiling stays at 500,000.
  Rejected: raising the ceiling to 600,000, because it only moves the limit and
  ships the same bytes to every page that loads the map.
- (8619) Rename the JSON field with the encoding change (for example
  `lineCodes`), so that an already open page that reads a newer daemon's map
  reports positions as unmapped instead of decoding them to wrong lines.
  Rejected: keeping the field name, because the old reader would return
  plausible but wrong lines.
- (8620) The size test must not pass on an unbuilt checkout without saying so:
  when a listed module is missing it fails or skips with a message that names the
  missing module and the build command, following the existing rule for tests that
  need a frontend build.
  Rejected: leaving the silent pass, because it already produced one misleading
  green report.

## Constraints

- Mapping results stay identical: for every listed script, decoding the new
  field gives the same line starts as before the change.
- The runtime loader's tolerance for a missing module is not changed; only the
  test reports it.
- Pages and daemon of different builds may meet across a reload. The only
  acceptable degradation is "unmapped" positions in jank reports.

## Phases

### Phase 1: Compact the line-start map and make the size test honest

Change the encoder, the reader and their fixtures together:
`pages_script_map.go`, `assets/dashboard-jank-core.js`,
`jank_sourcemap_test.go` and `testdata/jank-recorder.test.cjs`.

Verification:

- `TestScriptLineStartMetadata` is green on a checkout with built bundles, with
  the measured size recorded in the Result.
- The same test on a checkout without built bundles gives the message from
  (8620) and no plain pass.
- A round trip over all shipped scripts shows equal line starts from the old and
  the new encoding (a one-time comparison is enough).
- The reader reports "unmapped" for a map that carries only the old field, and
  the old reader does so for a map that carries only the new field.
- The Go source-map tests and the jank recorder Node suite pass.
