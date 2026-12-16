---
title: "스윕 27 수선: Ticket Map 동일 스템 카메라 보존(S27-I1) 및 콜드 Keychain 단일 소유자(S27-I2)"
related:
  261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks: original feature ticket introducing regressions
  261216-bug-ci-soak-run2-stream-split-and-node-verify-gate: sibling ticket resolving S27-I3 and S27-I4
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: ee5972d68ec37ac3
sage-review-design-reviewed: ee5972d68ec37ac3
completed: 2026-12-16
---

# Sweep 27 Repair: Preserve Ticket Map Camera on Same-Stem Refresh (`S27-I1`) and Single-Owner Cold Keychain Detection (`S27-I2`)

## Background

Immediate Sweep 27 (`edffbb4764426b4c0d396ccc359c6460a03a31a1..2e3fdd9786e188453fd0b1f30807111e02daecbf`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/4b71e565-01-findings.md`) returned `outcome: fix` with zero Critical findings and four Important findings (`S27-I1`..`S27-I4`), all tracing to `7f1ed19157acb312285a6cd4d690340674154e36` (`261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks`). `S27-I3` and `S27-I4` are assigned to sibling ticket `261216-bug-ci-soak-run2-stream-split-and-node-verify-gate`. This ticket covers `S27-I1` and `S27-I2` for the pre-`v0.55.10` sweep.

1. **`S27-I1` (Refresh loses Ticket Map pan/zoom camera, violating Phase 2 & decision `(4692)`):**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js:881-906` (`prepare()`) hashes every payload field including `nodes[].preview`, so changing only a ticket preview while ordered stems stay identical replaces graph `G` (`dashboard-ticketmap.js:962-985`).
   - Same-stem handling at `dashboard-ticketmap.js:996-1009` remaps selection and history but leaves the camera unprotected. The replacement graph starts with `fitted == false` (`dashboard-ticketmap-graph.js:228-246`), so `publish()` calls `fit(false)` (`dashboard-ticketmap-graph.js:1162-1179`) and overwrites the user's pan/zoom (`(123, 456, 1.7)` -> `(473.927, 386.656, 1.6)` in the mounted VM fixture at `testdata/ticketmap-state.test.cjs:307-335`).
2. **`S27-I2` (Cold `GET /rail/usage` duplicates macOS Keychain lookups and blocks the HTTP response, violating decisions `(4693)` and `(4717)`):**
   - On an ordinary cold `GET /rail/usage` with an empty memo and no Claude credentials file, `plan_usage_probe.go:38-52` starts the background worker while leaving `detectionRefreshPending == false` (only forced refresh sets it at `plan_usage_probe.go:44-50`).
   - Three call sites can miss the unpublished memo and enter `wscred.ClaudeSlotPlan(...)` (`plan_usage.go:816-849,875-882`, with a 5 s timeout per macOS `security` command, including any fallback at `wscred/claude_slot_cred.go:406-423` / `claude_slot_cred_darwin.go:19-21,51-82`):
     1. The background worker's `query()` (`plan_usage_probe.go:103-120`),
     2. The HTTP handler's `entries()` -> `entryCredentials()` -> `detectWithCodexMatch()` (`plan_usage.go:1024-1032`, `plan_usage_entries.go:21-35`), and
     3. `refreshWerkOpenAI()` when an OpenAI store exists (`plan_usage_probe.go:56-61`, `plan_usage_openai.go:88-102`).
   - Within one HTTP request, `refreshWerkOpenAI()` runs before payload projection, so it and `entries()` are sequential. The background worker can overlap either (`agents-plugin-tool/internal/wsdashboard/plan_usage.go#L1030-L1032`). History projection uses `telemetrySnapshot()` -> `entryCredentials()` (`agents-plugin-tool/internal/wsdashboard/plan_usage.go#L1137-L1142`, `plan_usage_telemetry_slots.go:199`).
   - This duplicates Keychain subprocesses and leaves the HTTP response waiting synchronously on Keychain detection.

## Decisions

- `(5200)` **Enforce settled contracts `(4692)`, `(4693)`, `(4717)`, `(4588)`, `(4654)`, Compatibility Tier T0, and Sweep 27 Minor followup handling.** (Confirmed `ok`, Owner `5154,5155,5200..5202=ok`.) Enforce `261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks` (`(4692)` unchanged visible Ticket Map behavior; `(4693)`/`(4717)` immediate non-blocking cached/pending response on ordinary and forced cold `GET /rail/usage`), `(4588)`/`(4654)` (RAM-only `tokenMatrix` and cached history retention), Sweep 27 findings `4b71e565-01-findings.md`, and pure Compatibility Tier T0 (client-side camera state preservation + internal daemon cold-detection synchronization, zero wire/protocol/store changes). Sweep 27 Minor items `S27-M1`..`S27-M4` remain standard ledger `followups` rather than expanding this pre-`v0.55.10` repair ticket.
- `(5201)` **Preserve fitted camera and selection framing on same-ordered-stems Refresh independently of payload-cache replacement, keeping surgical edits inside existing JS files (`S27-I1`).** (Confirmed `ok`, Owner `5154,5155,5200..5202=ok`.) Carry over fitted camera `(x,y,k)` and selection framing when ordered stems match across graph replacement while preserving explicit Fit (`pendingFit`/`applyCameraRequests()` at `dashboard-ticketmap-graph.js:588-599` and keyboard Fit at `:1202-1204`), automatic fit on new-stem payloads, and disposal camera reset (`S.cam` zeroing at `dashboard-ticketmap.js:299-312`). Keep the surgical repair inside `dashboard-ticketmap.js` (60,827 B) and `dashboard-ticketmap-graph.js` (56,693 B) (both already between 40 KiB soft and 80 KiB hard limits and outside `loaf-phase4-assets.test.cjs`).
  - Rejected: removing `preview` from the payload hash (which would serve stale previews on preview-only Refresh).
  - Rejected: splitting `dashboard-ticketmap.js` or `dashboard-ticketmap-graph.js` pre-`v0.55.10` (both files are within the 80 KiB hard cap and outside the `loaf-phase4-assets.test.cjs` gate).
- `(5202)` **Single background cold-detection owner across worker, HTTP `entries()`, and `refreshWerkOpenAI()` with deterministic `SetClaudeKeychainForTest` regression test (`S27-I2`).** (Confirmed `ok`, Owner `5154,5155,5200..5202=ok`.) Give ordinary cold credential detection a single background owner (serving cached/pending projection immediately without synchronous Keychain lookup from HTTP `entries()` or `refreshWerkOpenAI()` until the background owner publishes the memo, then evaluating Werk matching against the published memo). Preserve `telemetrySnapshot()` generation/slot guards (`plan_usage_telemetry_slots.go:189-215`), RAM-only `tokenMatrix` (`plan_usage_token_matrix.go:597-599`), and memoized history (`plan_usage_history.go:201-208,615-626`; `plan_usage_history_test.go:486-531`), and verify deterministically via `wscred.SetClaudeKeychainForTest` (`wscred/claude_slot_cred.go:87-113`) plus a channel barrier (zero `time.Sleep`, per `ai-docs/manuals/testing.md`).
  - Rejected: serializing the HTTP handler behind a mutex wait (which would block `GET /rail/usage` up to 5 s per `security` subprocess, violating `(4693)`/`(4717)`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Compatibility Tier:** T0 — zero wire, protocol, schema, or store changes.
- **Ticket Map camera invariants (`S27-I1`):**
  - Same-ordered-stems preview-only Refresh replaces payload cache (fresh preview content is rendered) while preserving fitted camera `(x,y,k)` and selection framing.
  - Explicit Fit (`pendingFit`/`applyCameraRequests()` at `dashboard-ticketmap-graph.js:588-599`, keyboard Fit at `:1202-1204`) MUST still override and refit.
  - New or reordered stems MUST retain automatic initial fit behavior.
  - Session disposal MUST continue zeroing `S.cam` (`dashboard-ticketmap.js:299-312`) and cleaning up graph/world/frames (`dashboard-ticketmap-graph.js:228-246`).
- **Usage probe & telemetry invariants (`S27-I2`):**
  - Ordinary and forced cold `GET /rail/usage` MUST return immediately with cached/pending usage without waiting on Keychain subprocesses (`(4693)`, `(4717)`).
  - At most one background Keychain lookup runs during cold detection, including when an OpenAI store is configured (`refreshWerkOpenAI()`).
  - Preserve `(4588)` / `(4654)` RAM-only `tokenMatrix` (`plan_usage_token_matrix.go:597-599`), `telemetrySnapshot()` generation/slot revision guards (`plan_usage_telemetry_slots.go:189-215`), and memoized history retention (`plan_usage_history_test.go:486-531`).
- **Go 1.23.0 & unified test-wait criteria (`ai-docs/manuals/testing.md`):** No Go 1.24+ APIs (`t.Context()`), no `time.Sleep`, no new `TestTestwaitRatchet` / `jstestwait` baseline rows; use channel barriers / `wstestutil.Wait*` with `wscred.SetClaudeKeychainForTest`.
- **Out of scope:** Sweep 27 Minor follow-ups `S27-M1`..`S27-M4` (recorded as ledger followups), splitting `dashboard-ticketmap.js` / `dashboard-ticketmap-graph.js`, and `S27-I3`/`S27-I4` (owned by sibling ticket `261216-bug-ci-soak-run2-stream-split-and-node-verify-gate`).

## Prior Decisions

- 68c0cc6905 (2026-12-16, commit): "Resolve the requested stem in the existing viewport write after the inspector resize." — bearing: constrains
- 18efaadac3 (2026-12-05, commit): "Run the post-detection Codex query unconditionally; queryMu and cadence checks prevent duplicate probes" — bearing: constrains
- 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (2026-11-28, commit): "There is one .d-tm-root, re-parented between #tmdock (mode 'docked') and #tmback (mode 'modal'), so view, selection, query, filters and camera are shared without a sync layer." — bearing: constrains
- 52b68f9e15 (2026-11-28, commit): "loaded() in dashboard-ticketmap.js still renders a fresh graph, but calls v.show() only while the map is visible (isOpen() || dockVis)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names two dashboard JS assets, four usage Go files and two existing regression suites. |
| scope.surface | internal | Existing dashboard camera and planUsageStore internals; no exported production interface planned. |
| scope.new_public_symbol | no | No new exported production symbol in Phase 1. |
| scope.new_type_contract | no | Decisions 5200–5202 preserve wire, protocol and store contracts. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-state.test.cjs and plan_usage_probe_test.go. |
| complexity.reuse_points | confirmed | Existing S.cam, fitted, applyCameraRequests, detectionRefreshPending, detected memo and wscred.SetClaudeKeychainForTest. |
| complexity.side_effect_risk | high | Detection ownership interacts with forced polls, generation fencing and Werk account matching. |
| risk.correctness | high | Camera publication can recenter selection; cold detection races can block HTTP or publish stale slots. |
| risk.fit | moderate | Preserve scheduler publication, mounted cache disposal and established account matching. |
| risk.test | moderate | Deterministic blocked-Keychain fixture must prove immediate response and single ownership across configured stores. |
| risk.security_or_contract | moderate | Preserve credential generation and slot guards and T0 response/store behavior. |

## Phases

### Phase 1: Preserve Ticket Map camera on same-stem Refresh and enforce single-owner cold Keychain detection

Implement settled `(5200)`, `(5201)`, and `(5202)`:

- **`S27-I1` (Ticket Map camera preservation):**
  - Preserve fitted camera `(x,y,k)` and selection framing across same-ordered-stems Refresh in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js` and `dashboard-ticketmap-graph.js` while still refreshing payload/preview content, keeping explicit Fit, new-stem auto-fit, and disposal `S.cam` reset intact.
  - Extend `agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-state.test.cjs` (`:307-335` preview-change case) with an in-memory `setCam` / camera preservation assertion proving `(x,y,k)` is preserved after frame drain on preview-only Refresh while explicit Fit, new stems, and disposal still behave as specified.
- **`S27-I2` (Single-owner cold Keychain detection):**
  - Give cold credential detection a single background owner across `plan_usage_probe.go`, `plan_usage.go`, `plan_usage_entries.go`, and `plan_usage_openai.go` so ordinary cold `GET /rail/usage` (with or without an OpenAI store) returns pending usage immediately without blocking on Keychain detection and triggers at most one Keychain lookup before memo publication, evaluating Werk matching from the published memo.
  - Add a deterministic regression test in `agents-plugin-tool/internal/wsdashboard/plan_usage_probe_test.go` using `wscred.SetClaudeKeychainForTest` and a channel barrier proving: (a) the ordinary cold HTTP handler returns before the Keychain read releases, (b) only one Keychain read executes (including with an OpenAI store configured), and (c) after release, the next poll publishes completion while `plan_usage_history_test.go` passes unchanged.
- **Verification boundary:**
  - Apply `frontend-authoring.md` §§7–8 from `agents-plugin-tool/`, including `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py` and package parity `--check`. Check the View C interaction under `live-ui-workflow.md` and record any unrun gates under `omitted:`.
  - From `agents-plugin-tool/`, `go test -tags browser -run '^TestTicketMapModel$' ./internal/wsdashboard` (`agents-plugin-tool/internal/wsdashboard/ticketmap_model_test.go#L17-L30`) and `node --test internal/wsdashboard/testdata/ticketmap-state.test.cjs` must both pass.
  - From `agents-plugin-tool/`, `go test -race -run 'TestPlanUsage' ./internal/wsdashboard` and full `go test -race -timeout 25m ./internal/wsdashboard` must pass. The predecessor's Phase 1 Result records exceeding the default 10-minute package timeout.
  - From `agents-plugin-tool/`, `go test ./internal/wstestutil -run 'Test(TestwaitRatchet|WindowsTestStaticGuards)' -count=1` passes with zero new baseline rows (`agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`, `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`).

### Result (968c7e9713) - 2026-12-16

- **S27-I1** — The existing preparation batches compare ordered stems independently of the preview-sensitive hash. Replacement still renders fresh content and releases the old graph, while preserving the fitted camera and framed selection for matching stems. Explicit Fit uses the replacement bounds if interrupted. A later search, pan, zoom or reset can supersede that animation. New or reordered stems refit and disposal clears framing.
- **S27-I2** — One background worker owns cold Keychain detection and supplies the result for Werk matching and Codex probing. Ordinary and forced HTTP projections return while the fake Keychain is blocked, including with Werk configured. Each case observed one Keychain read. A forced projection reuses a valid unchanged memo without advancing its generation, avoiding two redundant file reads. The worker still checks fresh credentials.
- **Compatibility** — T0 under (5200). Only page and daemon memory changed. Both revisions use the same usage response and persistence formats (`plan_usage.go:606–631,1160–1189` at implementation head). No wire, protocol, schema, store or recovery changes. Telemetry generation and slot checks, the RAM-only token matrix and history cache remain intact.
- **Review** — Full correctness, fit, test and performance review covered `b0f5c7bfd9..fa15098411` and repairs `fa15098411..7e2a3a8e6c`. Round 1 identified interrupted Fit and redundant forced projection reads. Round 2 identified deferred Enter superseding Fit. The final correction and test barrier in `7e2a3a8e6c..968c7e9713` passed the reproduced case and affected checks. No Critical or Important findings remain.
- **Frontend verification** — The build produced 82 bundles with one existing size warning for `remote-chat.mjs`. Frontend verify passed type checks, 4,270 tests without skips, source contracts and the JS wait ratchet. Package generation and parity passed. The mounted state suite passed 30/30 and all Ticket Map suites passed 58/58. `TestTicketMapModel` and isolated live-source Chromium passed. View C retained selection 0 and identical coordinates at 1.7× zoom while Full View showed the new preview. Keyboard Fit worked. Additional probes verified changed layout bounds and a changed credential file while the worker was blocked.
- **Go verification** — The focused Go 1.23.0 regressions, PlanUsage and asset race tests, wait ratchet and Windows guards passed with no new sleeps or baselines. The first unfiltered run exceeded 25 minutes. The lead approved the documented 40-minute heavy-run timeout. A run overlapping the final JS edit caught an embedded source mismatch. The isolated bundle test passed after rebuilding. On unchanged `968c7e9713`, `go test -race -count=1 -timeout 40m ./internal/wsdashboard` passed in 1710.373s with zero warnings.
