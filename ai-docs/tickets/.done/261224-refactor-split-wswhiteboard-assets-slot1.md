---
title: "internal/wswhiteboard/assets Wave 2 Slot 1 JS 파일 2종(stream-range·topic-reply-bar) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 6 (wswhiteboard/assets Slot 1)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e7d91e23e3e26ede
sage-review-completeness-reviewed: e7d91e23e3e26ede
completed: 2026-12-24
---

# Split Oversized `internal/wswhiteboard/assets` Slot 1 JS Files (`stream-range.js`, `topic-reply-bar.js`) `<= 30 KiB`

## Background

Two clean production classic-script JS files under `agents-plugin-tool/internal/wswhiteboard/assets/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero `pages.go` coupling, zero `.gitattributes` overrides, low test fan-out, and zero required `allowlist.tsv` edits on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js` (`57,643 B`, `1,034` lines)
- `agents-plugin-tool/internal/wswhiteboard/assets/topic-reply-bar.js` (`50,152 B`, `1,312` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 6 splits these 2 whiteboard JS assets mechanically into 4 fragments (recommended 2-way `stream-range.js` + 2-way `topic-reply-bar.js`, or 5 fragments if using the optional 3-way `stream-range.js` seam) each `<= 30 KiB` (`<= 30,720 B`), following the existing `pageStreamFiles` and `boardPopupComposerFiles` multi-file assembly patterns in `internal/wswhiteboard/render_assets.go`.

`page-stream.css` (`48,620 B`) and `page-items.css` (`42,798 B`) are intentionally deferred to a separate serialized `wswhiteboard/assets` Slot 2 ticket because 20+ direct CSS test/browser-fixture readers reference them directly. This Slot 1 ticket is 100% disjoint from all Wave 2 Batch 1A and Batch 1B tickets.

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Served whiteboard JS bundle bytes remain semantically identical; internal source fragment assembly only.

## Constraints

- **Implementation Conventions (required reading before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Pure mechanical classic-script fragment splits only — zero runtime, DOM, styling, or behavioral changes.
- Every modified and newly created JS asset file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents (specifically `rangeRows` comment at `stream-range.js:518-527`).
- **Zero `allowlist.tsv` churn invariant:**
  1. For `stream-range.js`, keep `rangeApply.promise` (`L648-736`, `allowlist.tsv:149`) and `pageSettle` (`L778-818`, `composite-classify.test.cjs:163-168`) inside `stream-range.js` so neither `allowlist.tsv:149` nor `composite-classify.test.cjs` requires changes.
  2. For `topic-reply-bar.js`, keep `_syncTextAndGrow` (`L518-543`, `allowlist.tsv:135`) inside `topic-reply-bar.js` so `allowlist.tsv:135` stays unchanged.
- Mirror the existing `boardPopupComposerFiles` pattern (`internal/wswhiteboard/render_assets.go:68-73,315-324`) for `topic-reply-bar.js` so the classic IIFE opens in `topic-reply-bar.js` and closes in `topic-reply-bar-expand.js` with exact concatenation order and empty interior separator (keeping `topicReplyBarFiles` as an explicit `[]string` list with trailing commas and no interior comments so `asset-source.cjs:42-50` regex parsing succeeds).
- Do not touch `page-stream.css`, `page-items.css`, `internal/wsdashboard/pages.go`, `allowlist.tsv`, or `.gitattributes`.

## Affected Files

- `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js` -> `stream-range-read.js` + `stream-range.js` (or 3-way `stream-range-read.js` + `stream-range-rows.js` + `stream-range.js`)
- `agents-plugin-tool/internal/wswhiteboard/assets/topic-reply-bar.js` -> `topic-reply-bar.js` + `topic-reply-bar-expand.js`
- `agents-plugin-tool/internal/wswhiteboard/render_assets.go`
- `agents-plugin-tool/internal/wswhiteboard/render.go`
- `agents-plugin-tool/internal/wswhiteboard/script_bundles.go`
- `agents-plugin-tool/internal/wswhiteboard/asset_source_test.go`
- `agents-plugin-tool/internal/wswhiteboard/script_bundles_test.go`
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/topic-reply-bar.test.cjs`

## Prior Decisions

- 170104ff (2026-12-24, commit): "Classic IIFE fragment concatenation with empty separators preserves exact evaluation order and per-file source attribution in ScriptBundles()/answerScriptParts(), avoiding module/scoping changes." — bearing: supports
- 170104ff (2026-12-24, commit): "Kept wsViewStyleFiles and boardPopupComposerFiles as explicit []string lists with trailing commas and no interior comments so asset-source.cjs regex parsing stays compatible." — bearing: constrains
- 261224-refactor-split-wswhiteboard-view-css-and-popup-composer (2026-12-24, Decisions): "test and bundle assembled sources across fragment boundaries, rather than treating each fragment as a complete stylesheet/script. Empty separators between the contiguous fragments" — bearing: constrains
- 7bfac528 (2026-12-12, commit): "Placed the new runtime in standalone wswhiteboard/assets/topic-reply-bar.js (bundled into AnswersScript right after board-popup-composer.js) to stay cleanly under the 40KB classic asset budget" — bearing: constrains
- c9c12fbd (2026-12-08, commit): "Classic shared-IIFE extraction follows ticket placement and avoids forced TypeScript migration." — bearing: supports
- 0c324a1f (2026-12-07, commit): "Plain classic fragment stream-range.js, registered in pageStreamFiles after stream-navigation.js, rather than a TypeScript module: it must share the stream IIFE closure" — bearing: constrains
- cf88a00e (2026-11-21, commit): "The shared testdata reader now maps wswhiteboard/stream.js to render.go pageStreamFiles, repairing dashboard fixtures that previously read only the first split fragment." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Two wswhiteboard classic JS assets split into 4-5 fragments plus Go assembly (render_assets.go, render.go, script_bundles.go) and 4 test/harness files. |
| scope.surface | cross-module | Shared across internal/wswhiteboard, internal/wsdashboard/testdata (asset-source.cjs, topic-reply-bar.test.cjs), and internal/frontendcontract allowlist anchors. |
| scope.new_public_symbol | no | SharedAssets.AnswersScript, stream.js bundle, and readPageSource outputs remain byte-identical; no new exported Go or JS symbols. |
| scope.new_type_contract | no | Reuses existing ScriptFragment slice assembly pattern (boardPopupComposerParts); no wire, DOM, or schema changes. |
| scope.test_surface | existing | Existing wswhiteboard asset_source_test.go and script_bundles_test.go, frontendcontract, wsdashboard TestTopicReplyBarContract, and Node test suites. |
| complexity.reuse_points | confirmed | render_assets.go#L45-L98 pageStreamFiles/boardPopupComposerFiles/readPageSource, script_bundles.go#L39-L51 answerScriptParts, asset-source.cjs#L33-L50 readAssetSource. |
| complexity.side_effect_risk | moderate | Classic shared-IIFE fragments split across files require exact ordered concatenation with empty separators and matching embed globs to avoid syntax or runtime breaks. |
| risk.correctness | moderate | answerScriptParts must concatenate topicReplyBarParts without interior separators while preserving the outer "\n;\n" separator and script_bundles_test.go part attribution counts. |
| risk.fit | low | Mirrors the already-landed pageStreamFiles and boardPopupComposerFiles assembly patterns and asset-source.cjs explicit []string list parser. |
| risk.test | moderate | Direct raw reader topic-reply-bar.test.cjs#L13-L16 and hard-coded streamFiles/wantCount assertions in wswhiteboard tests must stay synchronized with the split fragments. |
| risk.security_or_contract | moderate | Exact byte-for-byte concatenated bundle output, per-file source attribution, and untouched allowlist.tsv#L135,#L149 rows must remain invariant. |

## Phases

### Phase 1: Mechanically split `stream-range.js` and `topic-reply-bar.js` `<= 30 KiB` and wire asset assembly

1. **`stream-range.js` (`57,643 B`, `1,034` lines — concatenated inside `stream.js` IIFE):**
   - Recommended 2-way seam: extract `L1..517` (`28,512 B`, flight tracking, `rangeCursor`..`rangeMerge`) into `assets/stream-range-read.js`, retaining `L518..1034` (`29,131 B`, `rangeRows` with leading comment `L518-527` attached, `rangeApply` / `allowlist.tsv:149`, `pageSettle`, `seek*`, `rangeHold`) in `assets/stream-range.js`. (Optional 3-way seam `L1..436` = `23,169 B` / `L437..642` = `12,681 B` / `L643..1034` = `21,793 B` if extra headroom preferred, keeping `rangeApply` and `pageSettle` in `stream-range.js`.)
   - `render_assets.go:26` already globs `assets/stream-*.js` (no embed directive edit needed).
   - Insert `"stream-range-read.js"` immediately before `"stream-range.js"` in `internal/wswhiteboard/render_assets.go:45-55` (`pageStreamFiles`) and `internal/wswhiteboard/asset_source_test.go:89` (`streamFiles`; `TestPageSourceIncludesAllEmbeddedStreamScripts` at `:47-64` verifies all embedded `assets/stream-*.js` fragments are listed).
   - Verify `internal/wsdashboard/testdata/asset-source.cjs:34,42-50` dynamically tracks `pageStreamFiles` (no change needed for `stream-range.js`).
2. **`topic-reply-bar.js` (`50,152 B`, `1,312` lines — standalone classic IIFE):**
   - Retain `L1..664` (`26,228 B`, opens IIFE through `_persistState`, keeping `_syncTextAndGrow` at `L518-543` / `allowlist.tsv:135`; alt `L1..707` = `27,915 B`) in `assets/topic-reply-bar.js`.
   - Extract `L665..1312` (`23,924 B`, note/blur timers, `_teardownActive`, `expand`..closing `})(...)`; alt `L708..1312` = `22,237 B`) into `assets/topic-reply-bar-expand.js`.
   - Wire following `boardPopupComposerFiles`:
     - `internal/wswhiteboard/render_assets.go`: add `assets/topic-reply-bar-*.js` to embed directive (`:26`), define `topicReplyBarFiles` as a multi-line `[]string` slice mirroring `boardPopupComposerFiles` (`:68-73`) with trailing commas on every element (`"topic-reply-bar.js",` and `"topic-reply-bar-expand.js",`) and no interior comments so `asset-source.cjs:42-50` regex parsing succeeds, replace `topicReplyBar string` (`:111`) with `topicReplyBarParts []ScriptFragment` (loaded in a loop mirroring `boardPopupComposerParts` at `:315-324` and assigned at `:332`), and add `case "topic-reply-bar.js": files = topicReplyBarFiles` to `readPageSource` (`:75-98`).
     - `internal/wswhiteboard/render.go:178`: pass `a.topicReplyBarParts` to `answerScriptParts(...)`.
     - `internal/wswhiteboard/script_bundles.go:39-51,151-169`: update `answerScriptParts` to accept `replyParts []ScriptFragment`, append `replyParts...` with no interior separator after the `"\n;\n"` separator (updating capacity allocation), and iterate `topicReplyBarFiles` in `embeddedAnswerParts()`.
     - `internal/wswhiteboard/script_bundles_test.go:56,85-89`: update `wantCount` (`:56`) to use `len(topicReplyBarFiles)` and iterate `topicReplyBarFiles` (`:85-89`) while preserving the `PageAssets().AnswersScript` byte-parity assertion (`:91-101`).
     - `internal/wsdashboard/testdata/asset-source.cjs:33-36`: map `'wswhiteboard/topic-reply-bar.js': ['render_assets.go', 'topicReplyBarFiles']`.
     - `internal/wsdashboard/testdata/topic-reply-bar.test.cjs:13-16`: switch raw `fs.readFileSync(..., "topic-reply-bar.js")` to `readAssetSource("wswhiteboard", "topic-reply-bar.js")`.

### Result (19544549f2) - 2026-12-24

- Split `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js` (`57,643 B`, `1,034` lines) into `stream-range-read.js` (`L1..517`, `28,512 B`, LF-only) and `stream-range.js` (`L518..1034`, `29,131 B`, LF-only). Preserved `rangeRows` doc comment, `rangeApply.promise` (`allowlist.tsv:149`), and `pageSettle` in `stream-range.js`. Concatenated SHA-256 matches base `465f55b30595f2d7bd5adda3b32e0b62ea8434bf`: `6332b909279ff4debc3c4535c5c5ad38d2a86a831e3e6d1666a373d82e588092`.
- Split `agents-plugin-tool/internal/wswhiteboard/assets/topic-reply-bar.js` (`50,152 B`, `1,312` lines) into `topic-reply-bar.js` (`L1..664`, `26,228 B`, LF-only) and `topic-reply-bar-expand.js` (`L665..1312`, `23,924 B`, LF-only). Preserved `_syncTextAndGrow` (`allowlist.tsv:135`) in `topic-reply-bar.js`. Concatenated SHA-256 matches base: `38bf5ee3e8df6d8315c7691e7d469554aec8201252e4a16f4a3c92be2260973f`.
- Wired `pageStreamFiles`, `topicReplyBarFiles` (trailing commas, no interior comments for `asset-source.cjs:42-50`), `readPageSource`, `//go:embed` (`assets/topic-reply-bar-*.js`), `topicReplyBarParts`, `answerScriptParts`, `embeddedAnswerParts`, `asset_source_test.go`, `script_bundles_test.go` (plus `TestTopicReplyBarIncludesAllEmbeddedFragmentsAndAssemblesByteIdentically`), `asset-source.cjs`, and `topic-reply-bar.test.cjs` mirroring `170104ff5e`.
- Zero edits to `allowlist.tsv`, `pages.go`, `.gitattributes`, `page-stream.css`, or `page-items.css`. Pre-existing `gofmt` struct-alignment drift in untouched lines of `render_assets.go` and `render.go` left alone (matching `170104ff5e`).
- Verification:
  - Byte-parity, LF-only, `<= 30,720 B` checks: pass (all 4 files).
  - `go vet ./internal/wswhiteboard`: pass.
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
  - `node --test topic-reply-bar.test.cjs composite-classify.test.cjs frontend-history-bounded.test.js`: 61 pass, 0 fail.
  - `go test -count=1 ./internal/wswhiteboard`: ok (`508.025s`).
  - `go test -count=1 ./internal/frontendcontract`: ok (`7.136s`).
  - `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: ok (`6.228s`).
  - `go test -tags=browser -count=1 ./internal/wsdashboard -run '^TestTopicReplyBarContract$'`: ok (`2.386s`).
- Independent `pre_review: full` (4 read-only reviewers clamped `:large` -> `:medium` to match worker tier) over `465f55b30595f2d7bd5adda3b32e0b62ea8434bf..19544549f2109754a19a337df37285b859fd6535`: all 4 clean (0 Critical, 0 Important, 0 Minor, no escalation signals), receipts recorded.

## Verification

1. Byte-size, LF, and byte-identity check on all 4–5 modified/created JS asset files: every file `<= 30,720 B` (`wc -c`), zero CRLF bytes, and ordered concatenation of `stream-range*.js` and `topic-reply-bar*.js` matches pre-split base bytes exactly.
2. `gofmt -l` on modified Go files returns empty output, and `(cd agents-plugin-tool && go vet ./internal/wswhiteboard)` passes cleanly.
3. Run Go & Node verification suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -tags=browser -count=1 ./internal/wsdashboard -run '^TestTopicReplyBarContract$')` (`topic_reply_bar_test.go:1` carries `//go:build browser` and wraps `testdata/topic-reply-bar.test.cjs`)
   - `node --test agents-plugin-tool/internal/wsdashboard/testdata/topic-reply-bar.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/composite-classify.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-history-bounded.test.js`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`


## Resolution (2026-12-24)

Mechanically split stream-range.js and topic-reply-bar.js into 4 LF-only fragments <= 30,720 B with exact SHA-256 byte-parity, wired ordered assembly mirroring 170104ff5e, verified all Go/Node/browser/guard suites, and cleared 4-lens independent read-only review.
