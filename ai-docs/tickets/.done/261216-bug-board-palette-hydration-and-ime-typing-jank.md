---
title: "한글 IME 입력 끊김 및 보드 갱신 병목 수정"
related:
  261216-feat-daemon-whiteboard-json-search-api: Track 2 structural replacement removing automatic full-board HTML hydration on palette open
  261213-epic-frontend-structural-perf-and-authoring-contract: parent frontend performance modernization context
  261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag: sibling whiteboard live-update bug
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a0ea1891d1f3011a
sage-review-completeness-reviewed: a0ea1891d1f3011a
completed: 2026-12-16
---

# Fix Korean IME Typing Jank and Board Update Bottlenecks

## Background

The owner reported the following findings from two Electron/Chromium traces on 2026-12-16 (`Trace-20261216T093121.json.gz` and `Trace-20261216T093407.json.gz`) on an active ~400-500-topic whiteboard (traces unavailable in this checkout). Timings, counts, payload size, exclusion of daemon, transport and GPU bottlenecks, and attribution outside `c50f1a8c..c5970c72` are reported evidence only. Source inspection confirms the following client-side work.

1. **7 s of 85-100% CPU saturation in `wbUpdateSyncSteps` (3.57 s `querySelectorAll` / 4.09 s inclusive):** `wbUpdateSyncSteps` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate-cards.js`) calls `api.beginPass(region("board"))` / `api.endPass()` *inside* the per-chip `for` loop, causing `indexSubtree` (`dashboard-wbupdate-state.js`) to run `board.querySelectorAll(CARD_SEL)` across the entire 500-topic board once per `.wbupdate-item-id` chip and discard the map immediately. `STUB_BATCH` is 12, but `stubSettleTail` creates a resumable `stubTailSteps` iterator only when `!st.tail && st.reconcile`, rather than unconditionally after every batch (`dashboard-board-stub.js:136-141`). The reported 34 sweeps require trace verification.
2. **Korean IME typing jank (`InputLatency::Char` max 566.48 ms, p50 310.34 ms) & eager lazy-getter materialization:** `boardJsonRetry` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`) binds globally to `focusout`, `compositionend`, and `wb:note-change`, unconditionally re-queuing board reconciliation on every unrelated Korean syllable `compositionend` whenever `boardPending` or `boardJsonReconcileDirty` is truthy. Meanwhile, staging copies in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js` copy topic properties in a way that evaluates lazy DOM getters instead of preserving property descriptors (`dashboard-board-json.js` pattern).
3. **4.25 s `applySent(true)` O(N) DOM scan during forced board swaps:** On forced swaps (`dashboard-board.js` -> `dashboard-composer-status.js`), `applySent(true)` skips `sentSig` caching and calls `boardItem(id)` (`dashboard-composer.js`, full `boardQ(...)` lookup) once per sent ID instead of building one single-pass lookup `Map` as the scoped branch already does.

Track 2 (`261216-feat-daemon-whiteboard-json-search-api`) owns the structural replacement of automatic full-board HTML hydration with daemon JSON search. Its active promotion is awaiting Owner answers (5001)/(5004); it is a related companion, not a landing prerequisite. This ticket independently retains chip-sweep coalescing, scoped IME retries and lazy staging, and single-pass forced-swap sent marks.

## Scope

Retain original Phase 1 items 4, 5 and 6 in full. Implementation is limited to classic dashboard board/update/composer assets and focused regression tests. No palette hydration, dismissal cancellation, residency-ledger change, command-modal TypeScript bridge, frontend bundle rebuild, or daemon search API implementation is included.

## Decisions

- (4988) Share one chip index per bounded synchronous slice. Commit `2faf6aeafd` requires resumable chip and detached-history work within the existing settlement budget. A whole-loop pass would span yields or remove that bound.

- **(5025)=a (Owner confirmed):** Narrow Track 1 by removing original Phase 1 items 1, 2 and 3: interim palette-hydration protection, yield-budgeting and dismissal cancellation are superseded by Track 2 (`261216-feat-daemon-whiteboard-json-search-api`). This supersedes (4950)'s palette-fix-first sequencing and retires (4990)'s cancellation ownership contract from this ticket.
  - **Rejected: (5025)=b** Drop all of Track 1; independent board-update and typing bottlenecks remain.
  - **Rejected: (5025)=c** Implement interim palette hydration anyway; Owner assigned its structural replacement to Track 2.
- **(5066)=a (Owner confirmed):** Keep original Phase 1 items 4, 5 and 6 in full: bounded chip-index slices and coalescing; scoped retry listeners plus lazy staging descriptors and independent override properties; single-pass forced board swaps. Preserve direct conflict-dismissal and composer-delivery retries and pending-pill release.
  - **Rejected: (5066)=b** Drop items 4 and 6 and retain IME only; Owner retained all three independent fixes.

- (4989) Preserve untouched lazy getters and use independent data properties for staged overrides. Rejected: assigning through copied setters, which share the canonical node closure in `boardJsonLazyTopic` (`dashboard-board-json.js:86-91`).
- (4991) Exercise scoped listeners with explicit event targets and retain direct conflict-dismissal retry. Rejected: relying on targetless event fixtures, which cannot distinguish composer and board events.

- (5080) Carry per-topic hashes through staging, using each owner/held/docked override's displayed hash, and reuse unchanged live nodes in `boardNodes` before reading a lazy topic getter. Rejected: descriptor copying alone, because `morphBoard` immediately calls `boardNodes` and otherwise materializes every topic anyway. Auto-confirmed technical design-review correction.
- (5081) Treat every `wb:note-change` as a board-note retry, including document-target events. Filter `focusout` and `compositionend` by semantic editor ownership: board boxes including docked topics, shared board popup and topic-reply editors. Rejected: board-containment-only filtering, which drops disconnected-note and body-mounted popup retries. Direct no-event calls remain independent. Auto-confirmed technical design-review correction.
- (5082) Make Overview preview writes to `boardRendered.topics` independent data properties. Retain the intentional same-hash canonical stub replacement in both inputs. Rejected: allowing preview writes through shared lazy setters, which changes older inputs sharing the closure. Auto-confirmed technical design-review correction.
- (5083) Track deferred chip work separately from `st.tail`/`st.reconcile`, guarantee one final sweep on search completion/failure/cancellation within the same generation, and discard it on generation change. Share the caller's slice deadline. Rejected: leaving settlement flags set or starting a second slice budget, which spins the flush/search handshake or exceeds its bound. Auto-confirmed technical design-review correction.

- (5084) Defer chip sweeps only while a search owns the flush, count concurrent active searches, and retain immediate jump-only/ordinary settlement. Rejected: a single search boolean or deferring every flush, which loses chip updates for direct `boardStubWait` callers without an enclosing search. Auto-confirmed technical design-review correction.
- (5085) Derive override hashes from `topicSeen(displayedNode)`, fall back to node hashing when input hashes are absent, and update the staged hash with an Overview preview replacement. Rejected: inherited `boardRendered.hashes` for held content, which can describe incoming content rather than the displayed node. Auto-confirmed technical design-review correction.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Compatibility tier: T0 (transparent).** Purely client-side classic JavaScript bug fixes; no wire protocol, HTTP endpoint, MCP tool, schema, or persisted format changes.
- **Asset parity:** Run the tracked package-asset generator and its check mode after classic asset edits. No TypeScript/frontend bundle files are in scope, so no frontend bundle build is required.
- **Unified wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`: add no fixed sleeps (`page.waitForTimeout`, fixed `setTimeout` waits, per-test timeout literals, or `node:test { timeout }` values); use condition-based waits and inherited harness defaults.
- **Host-neutral verification (`(3909)`):** Never hardcode a machine-specific remote offload profile name; check local `exec.lock_profiles` via `ws/config.get` and run local `ws/exec.locked` omitting `profile` when no remote offload profile is configured.
- **Preserved runtime invariants:**
  - Scoping `boardJsonRetry` must preserve explicit pending-pill release and deferred board reconciliation when a board-owned editor finishes composition, loses focus, or emits `wb:note-change`.
  - `wbUpdateSyncSteps` shared pass must always release `api.endPass()` inside a `try / finally` block before any async yield so stale DOM indexes never leak across frames or mutations.
  - `applySent(true)` single-pass indexing must cover the exact four item classes (`.card`, `.arow`, `.ckrow`, `.srow`), preserve first-match ordering across all board containers, and still force reapplication after DOM replacement.
- **Explicitly out of scope (deferred):**
  - Removing automatic full-board HTML hydration via a daemon JSON REST search API (Track 2: `261216-feat-daemon-whiteboard-json-search-api`).
  - Re-architecting canonical detached-DOM retention (`boardRendered`, `boardLatest.html`, `boardPaged`) beyond preserving lazy descriptors in staging copies.
  - Secondary non-P0 swap hotspots (`syncPills`, `boardDialSync` read-after-write, `capsules.js` `modalOpen` keydown) unless trivially safe and directly adjacent.

## Prior Decisions

- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, commit): "droppable caches are budgeted against cacheBytes minus never-dropped whiteboard row bytes, with a 25% cacheBytes reserve" — bearing: constrains
- 261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze (2026-12-15, commit): "Governing constraints: decision 3995 (freeze covers DOM projection only), 3992 (residency untouched), and the L4a WsPanelFreeze contract (unchanged)." — bearing: constrains
- 2faf6aeafd (2026-12-12, commit): "Include chip synchronization and detached history in the same budget rather than appending a whole-board tail; coalesce reconciliation until outstanding fills drain." — bearing: constrains
- b18bf6b6b6 (2026-12-12, commit): "Preserve matching native editor nodes and selection" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 items 4-6 name classic dashboard assets and existing regression fixtures. |
| scope.surface | cross-module | Chip settlement, board JSON staging and composer sent marks interact within dashboard classic scripts. |
| scope.new_public_symbol | no | Reuse internal query-pass, retry and staging entrypoints; no new exported bridge/API required. |
| scope.new_type_contract | no | Existing classic-script interfaces remain; no TS hydration-token contract. |
| scope.test_surface | existing | board-json-live.browser.cjs and wbupdate-virtualstore-perf.test.cjs provide existing targeted fixtures. |
| complexity.reuse_points | confirmed | Scoped applySent Map; boardJson descriptor preservation; resumable stub settlement. |
| complexity.side_effect_risk | high | Live editor holds, staged revisions and forced swap marks must remain correct. |
| risk.correctness | high | Preserve IME edits, pending-pill release, stale-generation cancellation and first-match ordering. |
| risk.fit | moderate | Share indexes only within bounded synchronous slices, never across yields. |
| risk.test | high | Reported traces unavailable; causal listener, getter and index-count regressions required. |
| risk.security_or_contract | low | Browser-local changes only; no new wire, store or bridge signature. |

## Phases

### Phase 1: Coalesce board chip sweeps, scope IME retries, preserve lazy staging, and index forced sent marks

Implement original items 4-6 below (numbers retained for the Owner decision references). Replace per-chip index rebuilds, global event-driven retries, eager staging copies and repeated forced-swap item lookups at their existing sites; do not add parallel replacement paths.

4. **Share one board index per synchronous slice in `wbUpdateSyncSteps` and coalesce rapid stub-batch settlement (`dashboard-wbupdate-cards.js`, `dashboard-wbupdate-state.js`, `dashboard-board-stub.js`):**
   - Replace per-chip yields and indexing in `wbUpdateSyncSteps` with bounded synchronous batches within the existing stub settlement budget. Open `api.beginPass(region("board"))` once per nonempty slice requiring lookup, share `querySelectorAll(CARD_SEL)` across chips, and release in `finally` before each yield, return or exception. Resume with a fresh index and preserve group state, held groups, detached history traversal and stale-generation cancellation.
   - Coalesce redundant full-chip `wbUpdateSyncSteps` reruns across back-to-back search stub batches in `stubSettleTail` / `stubTailSteps` so 34 rapid batches do not trigger 34 full-board chip sweeps. Track deferred chip work separately from `st.tail` and `st.reconcile`: `stubFlushAsync` must still drain so `boardStubSearch` can advance. Guarantee one final chip sweep when search completes, fails or is cancelled within the same generation; discard deferred work on generation change. Share the caller's slice deadline so a late-started chip slice does not receive a second 6 ms budget. Defer only while a search owns the flush; keep jump-only `boardStubWait` and ordinary settlement sweeping as today. Count active searches rather than using a boolean, since palette consumers may run concurrently; deferred work must drain when the active search owners finish.
5. **Scope `boardJsonRetry` listeners and preserve lazy topic descriptors in staging (`dashboard-board-json.js`, `dashboard-board-staging.js`, `dashboard-board.js`, `dashboard-board-mount.js`; audit the shared stub canonical writer):**
   - Scope `boardJsonRetry` (`focusout`, `compositionend`, `wb:note-change`) so unrelated inputs (e.g., main chat composer Korean IME `compositionend`) do not re-queue full board reconciliation when no board editor or dirty/conflicted board key requires retry, while preserving explicit pending-pill release and board-editor deferred updates.
   - Keep direct `onConflictDismissed` retries (`dashboard-board-json.js:32-37`) and the direct `dashboard-composer-delivery.js:446` call independent of DOM event filtering. For `focusout` and `compositionend`, use explicit event target checks accepting all board boxes (including docked topics), the shared body-mounted popup editor and topic-reply editor; reject unrelated main-composer input. Always accept `wb:note-change`, including document-target events from disconnected board-note editors (`wswhiteboard/assets/form.js:185-188` and `topic-reply-bar.js` `_emitNoteChange`). Direct no-event calls must still work.
   - Replace the eager `Object.assign` topic copy in `boardStageSnap` with descriptor copying for untouched topics. Define independent data properties for owner, held and docked overrides (`dashboard-board-staging.js:491,512,524`) without invoking copied setters or changing the canonical revision in `boardLatest`. Carry per-topic hashes through the staged result; overrides must carry `topicSeen(displayedNode)`, not `boardRendered.hashes[k]` (the keyed partially held input inherits incoming hashes via `Object.create(input)` at `dashboard-board-json.js:242-244`). In `boardNodes` (`dashboard-board.js:673-679`, called by `morphBoard`), reuse matching live nodes from these hashes before accessing `input.topics[key]`; descriptor preservation must survive the full swap, not merely move eager materialization to the next function. Fall back to `topicSeen(n)` for inputs from `boardInputFull`/`boardInputPatch` without hashes.
   - Replace the Overview preview assignment at `dashboard-board-mount.js:563` with an independent data property and update its staged displayed hash. Audit `boardStubCanon` (`dashboard-board-stub.js:298-304`) and retain its intentional same-hash canonical replacement of both inputs; do not let unrelated preview writes mutate shared accessor closures.
6. **Build one single-pass item-ID `Map` in `applySent(true)` (`dashboard-composer-status.js`, `dashboard-composer.js`):**
   - Replace per-ID `boardItem(id)` full-DOM `boardQ` lookups in `applySent(true)` (both `index.forEach` and `prevSent` loops) with a single-pass `Map` built once over `.card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]` across board containers, preserving first-match ordering and forced reapplication after DOM replacement.

#### Verification

- From `agents-plugin-tool/`, run `python3 scripts/generate-package-assets.py` and `python3 scripts/generate-package-assets.py --check`, plus the fast `internal/frontendcontract` static gate and applicable focused Go unit tests. No TS/frontend bundle files remain in scope; omit the frontend bundle build and TS command-modal tests.
- Add/update fast unit tests (Node test runner / JS tests per `frontend-authoring.md`) verifying:
  - `wbUpdateSyncSteps` calls `beginPass`/`endPass` once per lookup slice with multiple chips (including cleanup on exception), releases before yielding, refreshes after a between-slice mutation, preserves bounded/unbounded equivalence, and stub settlement coalesces rapid batches without blocking the flush/search handshake. Verify final sweep on completion, failure and same-generation cancellation, discard on generation change, reuse of the caller's deadline, concurrent search ownership, and unchanged jump-only/ordinary settlement with no enclosing search.
  - `boardJsonRetry` ignores unrelated `compositionend` events outside board editors while still reconciling board-owned pending edits; direct conflict dismissal and composer-delivery calls still retry. Update the exact listener instrumentation in `board-json-live.browser.cjs:75-76` and pass realistic composer and board event targets in `wbupdate-virtualstore-perf.test.cjs:992-1008`. Preserve document-target `wb:note-change` cases (`board-json-live.browser.cjs:171,173,223`) and add popup, docked and topic-reply editor focus/composition regressions.
  - Staging and the subsequent full `morphBoard`/forced-swap path do not invoke untouched topic getters. Confirm hashes reuse unchanged live nodes, owner/held/docked overrides use their displayed hash, independent staging and Overview preview overrides do not alter an older canonical input, same-hash stub replacement intentionally updates both inputs, keyed held overrides derive hashes from the displayed node, legacy inputs without hashes fall back correctly, and Overview replacements update their staged hash. Holding a changed topic preserves its incoming canonical value and pending-pill release applies that revision.
  - `applySent(true)` resolves all four item classes in a single DOM pass with first-match ordering and updates both current and cleared (`prevSent`) marks.
- Run targeted browser verification only for items 4-6: chip-sweep slice/coalescing counters, composer versus board-editor IME events with pending edits, lazy staging and pending-pill release, and forced-swap sent marks. Select the corresponding existing Go browser wrappers (or add a focused wrapper where coverage is missing) and record exact `go test -tags browser -run <specific-test>` commands in Result; never run unfiltered package browser sweeps. Use condition-based waits and inherited harness defaults, not fixed sleeps or per-test timeout literals.
- Run a live visual check of Korean IME typing, deferred board edits/pending-pill release and sent marks after a forced board swap per `live-ui-workflow.md`; record functional results and quantitative query/sweep counts separately from unverified trace timing claims.
- Heavy verification is host-neutral: inspect local `exec.lock_profiles` through `ws/config.get`; use local `ws/exec.locked` with `profile` omitted if no remote offload profile is configured. Run applicable focused Go tests and `go vet`.

### Result (5c7f51a34c) - 2026-12-16

- Implemented items 4–6. Chip lookups share one index per synchronous slice and release it before yielding. Concurrent searches leave one sweep for the last owner to schedule after the search resolves. The ordinary jump path continues to settle immediately. Cancellation hands remaining work to ordinary settlement within the same generation.
- Board, popup and reply editors can retry pending work. Unrelated composition and blur no longer queue a board apply. Direct retries, document note events and explicit pending release remain available. Displayed hashes and independently defined overrides keep unchanged topics lazy through morphing and preserve the incoming revision. Overview detaches canonical inputs before writing. Same-hash stub fills still update both inputs.
- Forced sent-mark updates share one first-match index across all four row classes and both marking and clearing. The existing board-stub suite now imports its shared setup from an adjacent helper to keep the entry point below 80 KiB. No palette or daemon changes.
- Remote verification from `agents-plugin-tool/` passed with zero warnings. Ran `python3 scripts/generate-package-assets.py` and its `--check` mode, `node --test internal/wsdashboard/testdata/{board-stub,panel-freeze,wbupdate-virtualstore-perf,topic-close-admission,board-scroll-stability,board-anchor,board-virtualize-r3,loaf-hotfix,board-navigation}.test.cjs` (204 passed, zero skips), `go test -count=1 ./internal/frontendcontract/...`, `go test -count=1 -v -run '^Test(DashboardAssetSourceAssembly|BoardJSONGeneratedDevModule|BoardJSONAssetRoute|BoardJSONClientTranslationSubset|BoardJSONStreams|FrameWindowBoardStubs|FrameWindowTopicStubRefusals)$' ./internal/wsdashboard` and `go vet ./internal/wsdashboard ./internal/frontendcontract/...`.
- `BOARD_JSON_CAPTURE=1 go test -tags browser -count=1 -v -run '^Test(CheckRowClientPaths|BoardJSONLiveBrowser)$' ./internal/wsdashboard` passed. Both WebSocket and SSE measured 24 chips with one index unbounded or four indexes over four lookup slices and zero leaked passes. Three batches of 36 stubs total produced one final sweep. Three untouched topics had zero getter reads during hold and release. Four forced runs for five sent IDs made four item indexes and zero per-ID lookups.
- Inspected five live Chromium captures from the WebSocket fixture. Korean composition via the browser protocol produced zero board applies from chat and one retry on board commit. The note event precedes composition end and they share that retry. The pending indicator showed one update, release showed the current mutation and preserved the popup draft, and the replacement policy card showed its sent mark. The fixture session lacks a chat adapter, so it mounts the composer markup with the shipped input. Extra rows, topics and stub replies use fixture data. Composition captures adjust text contrast for readability. These counts do not verify the original trace timings.
- With lead approval, prepared missing ignored modules remotely with `node frontend/build.mjs --install` as a browser prerequisite and used live fixture captures in place of a local daemon swap. No tracked bundle changes, TypeScript command-modal tests or unfiltered browser sweeps.
- Full independent correctness, fit, test and performance review of `345a467990..5c7f51a34c` found no Critical or Important defects. Two optional fit notes remain on similar scoped and global sent indexes and repeated own-hash checks. Keeping those checks local preserves the existing function-extraction fixtures.
