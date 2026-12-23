---
title: "대시보드 에셋·wsdevassets 상주 힙 바닥 절감 및 리버트 캐시 정리"
related:
  261207-feat-runtime-live-dev-source-swap-and-ems-recovery: original wsdevassets live-source swap and /dev/ems design
  261223-refactor-wswhiteboard-view-diff-and-revision-churn: parallel daemon heap/churn T0 track 1 of 4
  261223-refactor-daemon-mailbox-spawn-and-index-idle-churn: parallel daemon heap/churn T0 track 2 of 4
  261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn: parallel daemon heap/churn T0 track 4 of 4
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 64bdf36078e1ca13
sage-review-design-reviewed: 64bdf36078e1ca13
completed: 2026-12-23
---

# wsdashboard and wsdevassets Steady-State Heap Floor Reduction and Revert Cache Cleanup

## Background

Profiling figures below are reported incident context; the original Office capture is not attached and was not independently remeasured during ticket population. Implementation must record matched before/after evidence rather than treating these numbers or heap targets as verified acceptance results.

A forced-GC live `pprof` capture on the Office Windows daemon (`PID 22672`, commit `09b32942eb2f`) was reported to show that `buildDashboardAssets` holds **`284.19 MB` GC-surviving cumulative heap** (`437.46 MB` pre-GC peak, ~`1.5M` `text/template/parse` AST objects) split cleanly across two permanent retention paths (`agents-plugin-tool/internal/wsdashboard/pages.go:684-711`):

1. **Single build bloat (`54.33 MB` pinned in `loadDashboardAssetsFor.func3` / embedded `sync.Once` global `loadedDashboard`):**
   - `buildDashboardAssets` (`pages.go:1100-1111`) eagerly parses the 4-file dashboard HTML template set once for every locale (`11` languages under `internal/wsi18n/tables/*.json`), retaining all 11 full `html/template` AST trees in `a.tmpls` even when only 1–2 locales are ever requested.
   - `dashboardAssetIDPayload` (`pages.go:1130-1140`) marshals `pageAssetsData`, concatenates template source, and calls `wsi18n.Script(lang)` for all 11 locales (each copying a fresh `ClientTable` map and JSON-marshaling it at `wsi18n/i18n.go:312-336,447-449`), while `buildFrameFiles` separately builds filtered frame/settings/tier-routing tables using `ScriptExceptKeeping`, `SubsetScriptKeys`, and `tierRoutingI18nMergeScript` (`agents-plugin-tool/internal/wsdashboard/frame_assets.go#L90-L107`, `agents-plugin-tool/internal/wsdashboard/frame_assets.go#L192-L196`); it does not call `Script` again. The current `assetID` is 16 hex characters encoding the first 8 SHA-256 bytes (`agents-plugin-tool/internal/wsdashboard/pages.go#L1143-L1145`).
   - `readNamedScriptParts` (`pages_script_map.go:137-157`) and `buildFrameFiles` retain script parts (`a.*Parts` at `pages.go:492-500,904-972`) alongside joined `a.data` script strings and assembled `a.files` entries. These parts are consumed during frame construction; they also remain inputs to exported `ScriptBundles()` after `loadDashboardAssets()` returns (`agents-plugin-tool/internal/wsdashboard/script_bundles.go#L102-L126`).
2. **Multi-generation live-source retention & missing revert cleanup (`229.86 MB` pinned in `loadDashboardAssetsFor.func1` ≈ `4 × ~55 MB`):**
   - `wsdevassets.Cache[T]` (`agents-plugin-tool/internal/wsdevassets/cache.go:5-62`) retains up to **4 completed snapshot builds plus `lastGood`** across 5 package-level caches (`liveDashboard` `wsdashboard/pages.go:666`, `liveGeneratedModules` `generated_assets.go:72`, `previewResponders` & `captureSerializers` `preview_region_asset.go:32,59`, `liveAssets` `wswhiteboard/render_assets.go:133`).
   - `Cache[T]` has **no `Clear()` / evict-on-revert** method (`cache.go:8-62`), so once a live-source worktree is mounted and later reverted (`Revert` / `Swap(nil)`), completed live builds remain pinned alongside the embedded `sync.Once` copy until later live builds evict entries or the daemon exits; revert alone does not evict them (`agents-plugin-tool/internal/wsdevassets/cache.go#L45-L61`).
3. **Watcher lifecycle observability & Windows stop safety:**
   - `/dev/ems` (`internal/wsdashboard/dev_recovery.go:177-247`) renders live-source state/path/generation/build in HTML; JSON status at `/api/dev/live-source` is served by `handleDevLiveSource` (`agents-plugin-tool/internal/wsdashboard/daemon_http.go#L83-L84`). Neither surface exposes `publication.retiring` or `epoch`, making an actively mounted worktree hard to distinguish from a stuck retirement without goroutine `pprof`.
   - `watch_windows.go:32-38` waits indefinitely on `<-w.done` after `CancelIoEx`.
   - Note: `watch.go:158` (`if nativeEvent || next != published`) is deliberate and covered by `TestLiveAssetWatcherPreservedMetadataReplacementRefreshesWarmCache` (`watch_test.go:222-262`); eliminating the 11-locale eager parse, build-only part retention, and 4-generation cache retention targets a steady-state heap floor reduction from the reported `~284 MB` toward an unmeasured `~10–15 MB` without removing native authority or adding Windows AhnLab V3 file reads.

## Decisions

- **(6846)=a (Track 3 of 4 parallel daemon heap/churn T0 tickets):** Reduce `wsdashboard` / `wsdevassets` steady-state asset heap residency and add revert cache cleanup + `/dev/ems` diagnostics in an isolated T0 internal ticket.
- **(6856) (announced):** Compatibility tier T0 transparent & placement as 4 standalone `refactor` tickets in `todo/` (promoting to `ready/` after settlement). Citation: Owner `(6846)=a` (4 independent parallel T0 internal tickets) and `ai-docs/manuals/release-compatibility.md` (pure in-process Go caching, lazy compilation, memory cleanup, and additive `/dev/ems` HTML/JSON fields with zero breaking wire/schema changes).
- **(6867):** Compile non-default `wsdashboard` locale `html/template` sets lazily on first request, keeping the default locale (`en`) eager for startup parse validation. Retain template `source` + immutable `icons` and lazy-parse non-default locales under `tmplMu` in `templateFor` (`pages.go:513-518`) while keeping default `a.tmpl` eager. Rejected: eagerly parsing all 11 locales on every build (`pages.go:1100-1111`) - the chosen lazy parsing cuts single-build template AST residency by ~10/11, preserves startup template-error surfacing and direct `a.tmpl` test access, and leaves `assetID` byte-identical (`pages.go:1098-1099` computes `assetID` before the parse loop).
- **(6868):** Stream `dashboardAssetIDPayload` directly into `sha256.New()`, cache immutable `wsi18n.Script(lang)` per locale, and release build-only `a.*Parts` after `buildFrameFiles`. Direct streaming hash into `sha256.New()` in identical byte order + per-locale cached `wsi18n.Script` (matching existing `SubsetScript` caching at `wsi18n/i18n.go:349-385`) + nil-ing `a.*Parts` after `buildFrameFiles` (`pages.go:1098`). Rejected: building a full combined payload slice, copying `ClientTable` 11+ times per build, and retaining 3x script copies permanently - the chosen streaming preserves exact 8-byte hex `assetID`, inline shell/index paths (`frame_assets.go:109-112`), and `generatedAssetFor` reader byte ownership (`generated_assets.go:94-96`).
- **(6869):** Add epoch-safe `wsdevassets.Cache.Clear()` hooked centrally in `publishLocked` on revert-to-nil and reduce live snapshot retention from 4 generations to 1. Central revert hook in `publishLocked` (`devassets.go:103-133`) clearing all 5 `wsdevassets.Cache` instances (`liveDashboard`, `liveGeneratedModules`, `previewResponders`, `captureSerializers`, `liveAssets`) with monotonic epoch fencing (preventing concurrent in-flight builders at `cache.go:45-60` from resurrecting cleared entries or `good`) + 1-snapshot live cap (keeping same-root `lastGood` fallback during live edits per `cache_test.go:38-53`). Rejected: handler-only clearing or retaining 4 live builds (~230 MB post-GC floor).
- **(6870):** Keep `watch.go:158` `if nativeEvent || next != published` intact rather than removing it or content-hashing watched asset trees on Windows. Keep native-event authority intact; retention `4->1` + lazy templates + nil parts + `Cache.Clear()` already solves the heap floor with zero extra V3 file reads. Rejected: removing `nativeEvent` (breaks `TestLiveAssetWatcherPreservedMetadataReplacementRefreshesWarmCache` at `watch_test.go:222-262`) or content-hashing 5,000+ asset files per native event (would trigger severe Windows AhnLab V3 file-open amplification violating `performance.md`).
- **(6871):** Expose `retiring` and `epoch` additively on `/dev/ems` HTML and existing `/api/dev/live-source` JSON and bound Windows watcher stop wait defensively. Lock-safe `wsdevassets` status accessor exposing `retiring` and `epoch` as additive JSON fields in `devLiveSourceStatus` and HTML `<dl>` rows (`dev_recovery.go:177-247`) + bounded stop wait in `watch_windows.go:32-38` (aligned with `watch.go:24-25` retiring cap and `devassets.go:152-156` 2-second close budget). Rejected: leaving active-mount vs stuck-retirement opaque and `<-w.done` unbounded.

- **(6878) (technical, auto-confirmed from fact-populator decision gap):** Preserve ScriptBundles with compact byte spans into the retained frame body before releasing parts. Compact immutable inspection spans over retaining original scriptPart.content strings or rereading source - capture file, byte offsets, and generated flags into the existing retained frame body during frame_assets.go:133-143 assembly, including unnamed wrappers/separators and whiteboard origin qualification. Reconstruct temporary inspection parts in ScriptBundles without copying dashboardAssets (which will contain tmplMu), retaining virtual bundle expansion and generated/.mjs exclusion (script_bundles.go:102-153,234-245). Existing source-map UTF-16 character ranges are not Go byte offsets. Rejected: Keeping a second copy of source bodies, slicing with UTF-16 source-map offsets, or losing source-inspection coverage.
- **(6879) (announced, auto-confirmed from fact-populator decision gap):** Bound watcher callers while retaining handles and retirement slots until actual cancellation cleanup. Citation: confirmed (6871), prior b6090271f5, watch_windows.go:26-38,66-79, watch.go:30-44, and devassets.go:148-173. A timed-out caller leaves one idempotent deferred cleanup owner holding directory/event handles, OVERLAPPED, and buffer until GetOverlappedResult completion. Propagate a separate cleanup-completed signal (or equivalent terminal cleanup ownership); decrement retiring/close drained only after terminal cleanup, including setup failures. Preserve stopped/re-arm and epoch fences, the eight-retirement cap, and the existing two-second WatchOwner.Close caller budget. Rejected: Closing handles or releasing the retirement slot merely because the bounded caller returned.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Exact `assetID` parity:** `hashDashboardAssetIDPayload` MUST produce the exact same 8-byte hex `assetID` for identical inputs before and after streaming/lazy-template changes.
- **Same-root `lastGood` fallback (`cache_test.go:38-53`):** Live edits that fail to build while a root stays mounted MUST still fall back to same-root `lastGood`; clearing runs only on revert-to-nil / close.
- **Preserved-metadata refresh contract (`watch_test.go:222-262`):** `TestLiveAssetWatcherPreservedMetadataReplacementRefreshesWarmCache` MUST remain green with zero added Windows V3 file-open scans.
- **Generated-module byte ownership (`generated_assets.go:94-96`):** Keep `generatedAssetFor` byte copy semantics intact so callers own returned slices safely.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

## Prior Decisions

- 261207-feat-runtime-live-dev-source-swap-and-ems-recovery (`f75dac6f76`, 2026-12-07, commit): "Swap(nil) delegates to Revert so an active snapshot never has a nil root; Revert while inactive returns the current snapshot unchanged (no Gen bump, no wake)." — bearing: constrains
- 85d7bc380d (2026-12-13, commit): "Fix /dev/ems/revert hang and Windows CloseHandle race via async retirement cap and 2s owner-close budget." — bearing: supports
- 261207-feat-runtime-live-dev-source-swap-and-ems-recovery (2026-12-07, commit): "Swap(nil) delegates to Revert so an 'active' snapshot never has a nil root. Revert while inactive returns the current snapshot unchanged (no Gen bump, no wake)." — bearing: constrains
- b6090271f5 (2026-12-13, commit): "Keep Windows directory and event handles alive until overlapped completion is consumed. The worker already waits outside its mutex and fences re-arm against stop; no mutex deadlock was found." — bearing: constrains
- a74dc02e47 (2026-12-13, commit): "Compatibility T0: manifests add Go source-inspection accessors and preserve serving bytes; no protocol or persisted-store change." — bearing: constrains
- 5a0c506216 (2026-12-08, commit): "Lead follow-up forbids new dependencies and any Go 1.23 minimum bump." — bearing: constrains
- ed7a630b01 (2026-12-09, commit): "T0: test-only synchronization; no runtime, snapshot hashing, or revert semantics change." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/pages.go, frame_assets.go, script_bundles.go, dev_recovery.go; internal/wsdevassets/cache.go, devassets.go, watch_windows.go; internal/wsi18n/i18n.go; internal/wswhiteboard/render_assets.go |
| scope.surface | cross-module | Cache[T] shared by wsdashboard and wswhiteboard; wsi18n.Script shared across page renderers; additive recovery status fields |
| scope.new_public_symbol | yes | Phase 1 adds exported Cache[T].Clear and a cross-package status helper |
| scope.new_type_contract | yes | Phase 1 adds Clear epoch-fencing semantics and retiring/epoch status helper contract; exact helper signature unspecified |
| scope.test_surface | existing | internal/wsdevassets/cache_test.go, watch_test.go; internal/wsdashboard/dev_swap_test.go; internal/wstestutil/testwait_guard_test.go and wstestutil_test.go |
| complexity.reuse_points | confirmed | Cache.Load, publishLocked, templateFor, buildFrameFiles, SubsetScript cache inspected |
| complexity.side_effect_risk | high | Central revert cleanup races captured snapshots/builds and Windows asynchronous watcher retirement |
| risk.correctness | high | Lazy template synchronization, exact assetID bytes, same-root fallback, and completion-safe Windows teardown must compose |
| risk.fit | moderate | ScriptBundles byte spans and completion-safe watcher retirement must preserve existing consumers per (6878)-(6879) |
| risk.test | high | Requires race coverage, Windows cancellation checks, locale parity and measured post-GC retention |
| risk.security_or_contract | moderate | T0 asset identity and byte ownership must remain exact; additive status must preserve local-viewer gates |

## Phases

### Phase 1: Lazy Locale Templates, Payload Streaming, Revert Cache Clear, and `/dev/ems` Diagnostics

1. **Lazy per-locale templates, streaming `assetID`, and script-part cleanup (`agents-plugin-tool/internal/wsdashboard/`, `agents-plugin-tool/internal/wsi18n/`):**
   - Switch non-default locales in `dashboardAssets` to lazy `templateFor` compilation while keeping default (`en`) eager per `(6867)`.
   - Stream `dashboardAssetIDPayload` directly into `sha256.New()`, cache immutable `wsi18n.Script(lang)` per locale, and nil build-only `a.*Parts` after `buildFrameFiles` per `(6868)`.
   - Before releasing parts, capture compact frame inspection byte spans per (6878) and migrate ScriptBundles to them, preserving exact named bodies, wrappers/separators, virtual expansion, whiteboard origins, generated exclusion, and non-ASCII boundaries. Run TestScriptBundlesExposeServingParts and TestFrontendSourceContract plus full frame-sequence parity checks. Apply (6879) to watcher teardown: caller timeout must neither close live overlapped handles nor release a retirement slot; test completion, delayed completion, setup failure, and the cap with deterministic synchronization.
2. **Epoch-safe `wsdevassets.Cache.Clear()`, 1-generation retention cap, and central revert wiring (`agents-plugin-tool/internal/wsdevassets/`, `internal/wsdashboard/`, `internal/wswhiteboard/`):**
   - Implement epoch-fenced `Cache[T].Clear()`, reduce live snapshot retention from 4 to 1 (preserving same-root `lastGood` during active edits), and register/clear all 5 caches centrally from `publishLocked` when root transitions to `nil` per `(6869)` and `(6870)`.
3. **Additive `/dev/ems` diagnostics and bounded Windows stop (`agents-plugin-tool/internal/wsdevassets/`, `internal/wsdashboard/`):**
   - Expose `retiring` and `epoch` via a lock-safe `wsdevassets` status helper and surface them additively in `/dev/ems` HTML and existing `/api/dev/live-source` JSON, and bound `watch_windows.go:32-38` stop wait per `(6871)`.
4. **Tests, heap measurements, and verification:**
   - Add unit + `-race` tests verifying:
     - Byte-identical `assetID` before/after streaming hash across all 11 locales.
     - Concurrent `templateFor` lazy compilation under `-race`, default-locale startup parse error surfacing, and rendered page parity across multiple locales.
     - `Cache.Clear()` drops live entries on `Revert` / `Swap(nil)` / `Close`, prevents concurrent in-flight builders from resurrecting cleared entries (`-race`), preserves same-root `lastGood` during live edit errors (`cache_test.go:38-53`), and enforces the 1-generation cap.
     - `/dev/ems` HTML and `/api/dev/live-source` JSON expose `retiring` and `epoch` additively, and `TestLiveAssetWatcherPreservedMetadataReplacementRefreshesWarmCache` stays green.
   - Measure before/after post-GC live heap (`runtime.ReadMemStats` / `pprof` benchmark) for embedded build, 5-generation live-source sequence, and post-revert steady state.
   - Run `go vet ./...`, `GOOS=windows go build ./...`, `GOOS=windows go vet ./...`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `go test -race ./internal/wsdevassets ./internal/wsi18n ./internal/wsdashboard ./internal/wswhiteboard` (targeted or per-package) from `agents-plugin-tool/`.

5. **Sage review implementation safeguards:**
   - Register cache clear callbacks inside wsdevassets to avoid imports back into wsdashboard/wswhiteboard. Invoke them centrally only for prev.Root != nil && root == nil. Clear is a nonblocking leaf with publication.mu -> Cache.mu order. A fenced builder still publishes its result/error to existing waiters and closes e.done, without reinserting entries or lastGood.
   - Split stop initiation from cleanupDone across platformWatchRoot and watchRootWith, including partial setup failure and debounce-loop completion. Initiation never waits under publication.mu; retirement/drained follows actual terminal cleanup. Update Windows watcher tests for nonblocking initiation and preserve all (6879) handle-lifetime, cap, and caller-budget obligations.
   - Capture snapshot, epoch, and retiring coherently under publication.mu. Status tests expect the two added fields and compare stable fields across POST/GET while allowing retiring to drain. Retain local-viewer and write gates and zero-dependency EMS rendering.
   - Remove the dashboardAssets value copy before adding tmplMu. templateFor falls back to eager a.tmpl for fixtures with empty source and existing parse-failure fallback; stream assetID with json.Marshal plus hash.Write, never json.Encoder's added newline. Key immutable locale-script caches by normalized locale and preserve ScriptBundles virtual replacements from (6878).

### Result (7c7d3f443c) - 2026-12-23

- Kept English startup validation and lazily compiled other supported languages under a mutex. Cached the exact locale scripts and fed the original JSON, template source and scripts into SHA-256 in order. Retained frame byte ranges for source inspection and released the nine assembly slices.
- Registered all five live caches with the active-to-inactive publication hook. Each registered cache retains the last successful build globally. An immutable snapshot owns its own memo so outstanding requests keep their previously captured bytes. Revert fences stale completions and releases global references. A direct Clear also invalidates caller-held memos for subsequent loads.
- Added epoch and retiring to the local status JSON and EMS HTML from one publication lock acquisition. Watcher stop initiates cancellation promptly. Terminal cleanup covers the debounce loop and native resources, including partial setup, and releases retirement capacity only after completion. Preserved the owner close budget, native invalidation and generated-module copy boundary.
- Compatibility remains T0. No persisted data changed. Existing readers can ignore the additive diagnostics. The asset ID and served byte contracts are unchanged.

Ran `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -v -run '^$' -bench '^BenchmarkDashboardAssetsHeap$' -benchtime=1x -count=1 ./internal/wsdashboard` from `agents-plugin-tool` on darwin/arm64 with identical source assets. Whole-process HeapAlloc in bytes after double GC was as follows.

| Checkpoint | Baseline 68dfea23ce | Candidate 7c7d3f443c |
| --- | ---: | ---: |
| Start | 8,082,984 | 8,078,216 |
| Embedded | 87,553,264 | 74,236,888 |
| Five same-root live generations | 351,260,928 | 120,633,912 |
| Reverted | 350,916,384 | 74,246,200 |

Both runs recorded 2,885 live reads, zero additional warm reads and ID `68ef5baa4d1544a4` for embedded and live builds. The post-revert heap finished 9,312 bytes above embedded. The embedded increase over process start was 66,158,672 bytes. This run does not establish the speculative 10–15 MB figure or reproduce the Office Windows profile.

- Passed `go vet ./...`, Windows amd64 `go build ./...` and `go vet ./...`, and Windows wsdevassets test compilation. Native Windows execution was unavailable on this Mac.
- Passed `go test -race` for all wsdevassets and wsi18n tests and targeted wsdashboard (65) and wswhiteboard (14) tests, including locale parity, concurrent first use, full frame order, generation fences and status gates. Darwin skipped the native preserved-metadata case. All 33 wsdevassets tests passed in isolated Linux arm64 including that case.
- Passed six heavy asset probes including 259 embedded assets and 260 live fragments, TestTestwaitRatchet, TestWindowsTestStaticGuards, TestFrontendSourceContract and related fixtures. Zero warnings.
- Full independent large reviews for correctness, fit, tests and performance covered all 29 implementation files in `48bccb4f2d1ee21a699ad67e0865c12a28fc3eab..7c7d3f443cfb78d4f3a4b41d6b1e5f4dc3888e85`. All four receipts were clean. Fit noted three minor improvements for failure-path test goroutine cleanup, callback parameter naming and a duplicated template test helper.
