---
title: "스윕 20 R2 — 차트 가드 경계(시그널·반복·이름·따옴표) 및 비차단 슬롯 재검증 수선"
blocked-by:
  - 261215-bug-sweep20-slot-preflight-chart-selector-and-state-path
related:
  261215-bug-sweep20-slot-preflight-chart-selector-and-state-path: Sweep 20 R1 cumulative repair branch (impl/develop/mule-skirt-plank @ d6ed5959d41d4f0a412cf361830a0235a4317395, where R1 is .done/; ready/ on develop) targeted by this R2 follow-up
  261215-feat-ws-view-chart-local-json-snapshot: separate write-time snapshot counter parity under (4279)-(4280) and (4544)
  261215-bug-remove-quota-slot-auto-failover-and-windows-preflight: origin of (4318) strict pending-slot preflight contract
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 3cbf0c872fbf138e
completed: 2026-12-15
---

# Sweep 20 R2: Chart Guard Edge Cases (Whole-Format Signals, Repeat Roots, Unsupported Names/Datasets, Literal Path Quotes) and Off-Lock Pooled Restart Recheck

## Background

Targeted repair-diff re-review of Immediate Review Sweep 20 (`92f44ec98edf36720aa5acb81852c068ed02f7a6..45e356680c1adc87d42672cc5e087762f4803637`) R1 repair commits (`1d01c87e7e70b393ad0649aafc0e4334c4eada88..d6ed5959d41d4f0a412cf361830a0235a4317395` on unmerged cumulative branch `impl/develop/mule-skirt-plank`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f565b575/review-paths/e31bec0d-01-findings.md`) passed the full declared suite and confirmed `S20-I1` (functional auth check), `S20-I3`, `S20-I4`, and `S20-I5` closed, but returned `outcome: fix` for **five Important findings** (zero Critical):

- **`S20-I2` — Whole-format signals still defeat the combined row limit:** `agents-plugin-tool/frontend/src/ws-view/chart-sources.ts:45-56,96-118` keeps only `format.property` and `format.type`, discarding a `format.signal` (e.g., `{signal: "inputFormat", property: "[0].one"}` with param `inputFormat = {type: "json"}`). Vega's dynamic loader resolves the whole signal (`vega-parser/src/parsers/data.js:35-40,108-114`, `Scope.js:329-331`) and loads 10,001 rows while `chart-sources.ts` reports 1 row.
- **`S20-R1-I1` — Repeated generators shift dataset overrides:** `agents-plugin-tool/frontend/src/ws-view/chart-sources.ts:149-151,175-182` visits `view.spec` inside `repeat` once instead of accounting for Vega-Lite's repeat expansion (`normalize/core.ts:125-139`, `compile/data/parse.ts:78-150`, `assemble.ts:229-237,264-269`). A leading `{repeat: {layer: ["a", "b"]}, spec: {mark: "point", data: {sequence: {start: 0, stop: 1}}}}` expands two anonymous roots (`source_0`, `source_1`), shifting the following point view to `source_2`; setting `datasets: {source_1: []}` tricked the guard into overriding the 10,001-row point as 1 row, and setting a large `datasets.source_2` override bypassed the cap as 3 rows while loading 10,001 rows.
- **`S20-R1-I2` — Unsupported `name` and `datasets` shapes change the counted source:** `agents-plugin-tool/frontend/src/ws-view/chart-sources.ts:94,168-180` coerces non-string `data.name` (e.g., numeric `1`) to `""` (assigning `source_0`, so `datasets: {source_0: [{x: 0}]}` falsely overrides 10,001 inline rows while Vega-Lite keeps numeric name `1`) and silently ignores non-plain-object `spec.datasets` (e.g., array `datasets: [{rows: [10001]}]`, which Vega-Lite applies to string name `"0"`).
- **`S20-R1-I3` — Valid quoted characters in ordinary path segments regress:** `agents-plugin-tool/frontend/src/ws-view/chart-sources.ts:26` rejects `"` and `'` anywhere outside bracket quotes, rejecting valid existing selector `data.O'Brien` against `{data: {"O'Brien": [{x: 1}, {x: 2}]}}` even though `vega-util/src/splitAccessPath.js:20-52` (specifically `:31-36,43-50`) opens quotes only when substring start `i === b` (path index 0 or immediately after `[`, never after `.` or a backslash escape).
- **`S20-R1-I4` — Pooled restart recheck can delay unrelated closes:** `agents-plugin-tool/internal/wsagent/compaction.go:1746` and `account_slots.go:260-265` execute `r.admitSlotTarget(rec, req.targetSlotID)` inside `finishExternalSessionRotation` -> `sendStandalonePrompt` -> `c.admitInput`, holding both the conversation actor loop (`c.do` via `pooled_compaction.go:610,656`) and `c.inputMu` (`runner_process.go:65`, `worktree_release.go:363-371`). Blocking macOS Keychain calls (5s timeout each) stall any concurrent `CloseConversation(A)` holding runner-wide `r.resumeMu` (`runner_operations.go:728-735,991,1015-1018,1210`), delaying unrelated `CloseConversation(B)`.

Per the Immediate Sweep repair rule, this pure-T0 cumulative repair restores already-settled contracts (`(4543)=a`, `(4544)-(4546)`, `(4318)`, `ai-docs/manuals/performance.md`) on `impl/develop/mule-skirt-plank` so Sweep 20 can clear via targeted re-review.

## Decisions

Inherited settled contracts from `261215-bug-sweep20-slot-preflight-chart-selector-and-state-path` and `261215-bug-remove-quota-slot-auto-failover-and-windows-preflight`:

- **`(4543)=a`, `(4545)`, `(4546)` (Static, bounded `ws-view` chart source & selector accounting):**
  - Reject any dynamic, malformed, missing, or unsupported data format, source name, dataset container, repeat expansion, or selector whose effective row count cannot be statically and unambiguously established against Vega/Vega-Lite semantics.
  - Preserve valid statically resolvable `format.property` paths matching installed `vega-util/src/splitAccessPath.js` delimiter positions (including literal `'`/`"` inside ordinary unquoted path segments such as `data.O'Brien`), while rejecting malformed bracket quoting, unclosed quotes/brackets, or trailing escapes.
  - Keep `(4544)` boundary intact: this repair owns browser enforcement in `frontend/src/ws-view/`; Go write-time snapshot parity stays with `261215-feat-ws-view-chart-local-json-snapshot`.
- **`(4318)` & `ai-docs/manuals/performance.md` (Off-lock credential preflight on `account_slot_restart_2b`):**
  - Preserve strict pending-slot credential preflight before launching `account_slot_restart_2b`, preserving stored binding and queued choice on refusal, and keeping manual Switch Now (`account_slot_2b`) separate.
  - Never perform blocking credential or Keychain I/O while holding the conversation actor loop (`c.do`), `c.inputMu`, or `r.resumeMu`. Probe off-lock after summary completion, then revalidate rotation state, cancellation/closure, pending target, exact pinned `{backend, id, home}` identity, and registry revision in memory under lock before consuming the selection or launching.
- **Compatibility tier — `T0 transparent`:** Only frontend `ws-view` validation helpers, unexported `wsagent` internal rotation helpers, and tests change; zero MCP tool, `/mcp` hello, shared store schema, tracker event, or manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- **File-size caps (`git_merge_size.go`: `40,960 B` soft / `81,920 B` hard, verified at `d6ed5959d41d`):**
  - `agents-plugin-tool/internal/wsagent/compaction.go` is `81,219 B` (only `701 B` below the `81,920 B` hard cap) — MUST remain strictly `< 81,920 B`; place new off-lock restart recheck helpers in `account_slots.go` (`44,770 B`, keep `< 81,920 B`) or a dedicated sibling file (e.g., `pending_restart_admission.go`).
  - Keep `< 81,920 B`: `account_slots.go` (`44,770 B`), `account_slot_restart_failover_test.go` (`51,299 B`).
  - Keep `< 40,960 B`: `frontend/src/ws-view/chart-sources.ts` (`7,936 B`), `frontend/src/ws-view/chart.ts` (`34,954 B`), `frontend/src/ws-view/chart-guards.test.ts` (`20,371 B`), `frontend/src/ws-view/chart.test.ts` (`34,023 B`), `internal/wsagent/pooled_compaction.go` (`31,053 B`), `internal/wsagent/pooled_compaction_test.go` (`39,273 B`), `internal/wsagent/pending_restart_admission_test.go` (`4,175 B`).
- **Unified test wait criteria, host isolation, & Go 1.23.0 (`testing.md`):** Use `wstestutil.Wait*` / causal barriers; zero new raw sleeps, timers, timeouts, or baseline rows; zero Go 1.24+ APIs (such as `t.Context()`); isolate Keychain via `wscred.SetClaudeKeychainForTest` (`testing.md:438-442`); zero `exec.Command("node")` in untagged Go tests.
- **Cumulative repair branch target:** Dispatch on `impl/develop/mule-skirt-plank` (`d6ed5959d41d4f0a412cf361830a0235a4317395`, where R1 ticket `261215-bug-sweep20-slot-preflight-chart-selector-and-state-path` is `.done/`). Leave the prior `.done/` R1 ticket's frozen Phase 1 / `### Result` (`AGENTS.md` `## Ticket System`) untouched; record full R2 repair evidence in this ticket's `### Result`. Do not merge unrelated `develop` commits onto the branch.
- **Out of scope:** Pre-existing minor follow-ups (`execjob_test.go:61`, `ephemeral_pool_close_cancel_test.go:30`, `compaction_recovery_test.go:55`), Go snapshot counter parity (`261215-feat-ws-view-chart-local-json-snapshot`), and manual Switch Now (`account_slot_2b`) semantics.

## Prior Decisions

- 905fcb17ee (2026-12-15, commit): "Track inherited roots and lookup use because Vega-Lite prunes unused parents before assigning source_N. Explicit null roots can shift a selected child onto source_1." — bearing: constrains
- 72daa84473 (2026-12-15, commit): "Compare the complete in-memory admission before consuming the choice to reject a replacement slot home as well as lost auth. Preserve the separate Switch Now admission and rollback rules." — bearing: constrains
- 0984e0d20f (2026-12-15, commit): "Sweep 20 S20-I4 requires permission changes and closure to proceed while a named slot waits on Keychain." — bearing: constrains
- 445715d6ff (2026-12-15, commit): "Use a gated in-memory Keychain to establish ordering without timing assumptions." — bearing: constrains
- 261215-bug-sweep20-slot-preflight-chart-selector-and-state-path (2026-12-15, commit): "Home Main read the full ticket and confirmed (4543)=a, (4544)-(4546), and preserved (4318) before moving to ready/." — bearing: constrains
- 261215-bug-remove-quota-slot-auto-failover-and-windows-preflight (2026-12-15, Decisions): "(4318)=a (confirmed 2026-12-15): Enforce Claude preflight on named starts, pending targets, explicit slot choices/switches and ephemeral resolution, including explicitly selected default targets." — bearing: constrains
- 261215-fix-daemon-swap-start-backend-cancel-and-defer (2026-12-15, Decisions): "Existing \"hold, do not fail\" sentinel sets: add errors.Is(err, errRunnerStopping) to the post-compaction resume guard (compaction.go:1312)." — bearing: constrains
- 20b72c2297 (2026-12-15, commit): "Repair leaf for lead review fc8f62fe-01 (frontend slice): Important walkSpec/CHART_MAX_ROWS bypass, Minor clampViewSizes step/config.view gaps, Minor TS half of Go/TS chart scanner parity." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/frontend/src/ws-view/chart-sources.ts`, `chart.ts` (generated-row accounting), `chart-guards.test.ts` and `agents-plugin-tool/internal/wsagent/pooled_compaction.go`, `compaction.go`, `account_slots.go`, `pending_restart_admission_test.go` |
| scope.surface | internal | `chartSourceRows` is consumed by `chart.ts` inside `ws-view`. The `wsagent` rotation and admission helpers remain private. No MCP, wire or store changes. |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none; preserves existing `(4543)=a` chart guard and `(4318)` slot preflight contracts |
| scope.test_surface | existing | `agents-plugin-tool/frontend/src/ws-view/chart-guards.test.ts`, `agents-plugin-tool/internal/wsagent/pending_restart_admission_test.go` |
| complexity.reuse_points | confirmed | `chartSourceRows`, `select`, `Runner.admitSlotTarget`, `wscred.AccountSlotRegistry`, `wscred.SetClaudeKeychainForTest`, `wstestutil.WaitSignal` |
| complexity.side_effect_risk | moderate | changes `ws-view` JSON format/repeat/name/path validation and `wsagent` pooled/sync `account_slot_restart_2b` actor/input-lock ordering |
| risk.correctness | moderate | must align with Vega/Vega-Lite `format.signal`, `repeat` root indices, `name`/`datasets`, and `splitAccessPath` semantics and revalidate identity, home, cancellation, and registry revision after off-lock Keychain probe |
| risk.fit | moderate | `compaction.go` is `81,219 B` (`701 B` below `81,920 B` hard cap), `account_slots.go` is `44,770 B`, and Go 1.23.0 + unified wait/Keychain isolation guards apply |
| risk.test | moderate | requires compiler/interpreter-aligned chart guard tests and deterministic Keychain-barrier concurrency tests proving `CloseConversation` non-blocking and obsolete-result refusal under `-race` |
| risk.security_or_contract | moderate | closes `CHART_MAX_ROWS` bypasses via whole-format signals, repeat root shifting, and non-string `name`/array `datasets` under `doc-frame` and preserves `(4318)` slot admission without Keychain I/O under locks |

## Phases

### Phase 1: Fix Sweep 20 R2 Chart Guard Edge Cases (`S20-I2`, `S20-R1-I1..I3`) and Off-Lock Restart Recheck (`S20-R1-I4`)

Verify `ai-docs/tickets/.done/261215-bug-sweep20-slot-preflight-chart-selector-and-state-path.md` is in `.done/` on `impl/develop/mule-skirt-plank` before starting. Repair all five Important findings from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f565b575/review-paths/e31bec0d-01-findings.md`:

#### 1. `S20-I2` — Reject dynamic whole-format signals and unsupported format containers (`frontend/src/ws-view/chart-sources.ts:45-56,96-118`)
- Inspect `data.format` across all data sources (top-level, composed views, later shared references, and `transform[].from.data` lookups) **before** charging raw or selected rows.
- Reject when `data.format` is present (`data.format !== undefined && data.format !== null`) and is not a plain object, OR when `isPlainObject(data.format)` contains a `signal` property (even alongside `property` or `type`, or when `format.type` / `format.property` is a signal/non-string object).
- **Regression tests (`frontend/src/ws-view/chart-guards.test.ts`):**
  - Reject `{params: [{name: "inputFormat", value: {type: "json"}}], data: {values: [...10,001 records...], format: {signal: "inputFormat", property: "[0].one"}}}`.
  - Reject whole-format `format: {signal: ...}` without neighboring `property`/`type`, on a later shared reference to a named source, and on a lookup `transform[].from.data` source.
  - Keep valid static `format: {type: "json", property: "..."}` controls passing.

#### 2. `S20-R1-I1` — Account for repeated generated roots so dataset overrides cannot shift (`frontend/src/ws-view/chart-sources.ts:129-163,175-182`)
- In `visit()`, account for Vega-Lite `repeat` expansion (`repeat: string[]`, `repeat: {row?: string[], column?: string[]}`, `repeat: {layer: string[]}`) matching Vega-Lite's anonymous root generation (`normalize/core.ts:125-139,144-199`, `compile/data/parse.ts:78-150`, `assemble.ts:229-237,264-269`):
  - Track distinct generated roots across static bounded repeat expansion (charging each expanded root and advancing anonymous `source_N` indices faithfully within the existing node/row bounds), and refuse malformed, non-static, or ambiguous repeat shapes / ambiguous `source_N` overrides whose target source cannot be statically established.
- **Regression tests (`frontend/src/ws-view/chart-guards.test.ts`):**
  - Compare against the actual installed Vega-Lite compiler (`compile(spec)`) or verify exact compiled source names for:
    1. `hconcat` with `{repeat: {layer: ["a", "b"]}, spec: {mark: "point", data: {sequence: {start: 0, stop: 1}}}}` followed by a 10,001-row inline point view and root `datasets: {source_1: []}` -> MUST reject (10,001 rows on `source_2`, not overridden by `source_1`).
    2. Same leading `repeat.layer` followed by a small inline wrapper selecting `property: "rows"` and root `datasets: {source_2: {rows: [...10,001...]}}` -> MUST reject (large `source_2` override applied to the real `source_2`).
    3. An in-budget `repeat.layer` control with a valid small override -> MUST accept with exact row count matching compiler output.

#### 3. `S20-R1-I2` — Reject unsupported `data.name` and `spec.datasets` shapes before resolving overrides (`frontend/src/ws-view/chart-sources.ts:94,168-180`)
- Reject any source (top-level, composed view, or `transform[].from.data` lookup) whose `data.name` is present (`data.name !== undefined`) and is not a `string` (including numbers like `1`, booleans, objects, or `null`).
- Reject root `spec.datasets` whenever it is present (`spec.datasets !== undefined`) and is not a plain object (explicitly rejecting arrays such as `datasets: [{rows: [...]}]`, primitives, or `null`).
- **Regression tests (`frontend/src/ws-view/chart-guards.test.ts`):**
  - Reject point view with numeric `data.name: 1`, 10,001 inline records, and `datasets: {source_0: [{x: 0}]}`.
  - Reject point view with string `data.name: "0"`, 1 inline row selected via `format: {property: "rows"}`, and array-shaped `datasets: [{rows: [...10,001...]}]`.
  - Reject non-string `name` on a lookup `transform[].from.data` source.

#### 4. `S20-R1-I3` — Restore Vega-compatible literal quotes in ordinary path segments (`frontend/src/ws-view/chart-sources.ts:15-36`)
- Align `select()`'s path tokenizer in `chart-sources.ts` with installed `vega-util/src/splitAccessPath.js:20-60`:
  - Open a quoted segment on `"` or `'` **only** when substring start `i === b` (`splitAccessPath.js:31-36,43-50`: path index 0 or immediately after `[`, never after `.` or a `\` escape), allowing literal `'` and `"` characters inside ordinary unquoted segments (such as `data.O'Brien`).
  - Handle `\` escapes before quote/delimiter checks in both quoted and unquoted segments, rejecting trailing `\` escape.
  - Retain rejection of unclosed quotes, unclosed or unmatched `[`/`]`, empty bracket expressions, and trailing junk between a closing quote and `]` (malformed bracket quoting).
- **Regression tests (`frontend/src/ws-view/chart-guards.test.ts`):**
  - Accept `data.O'Brien` selecting 2 rows from `{data: {"O'Brien": [{x: 1}, {x: 2}]}}` (exact count 2).
  - Reject `data.O'Brien` selecting 10,001 rows from `{data: {"O'Brien": [...10,001...]}}`.
  - Keep existing malformed bracket-quoting tests rejected (`chart-guards.test.ts#L144`: `a[`, `a["b]`, `a[]`, `a]`, `a\\`, `a[datum.x]`) and add rejection coverage for trailing junk before `]` (e.g., `a["b"c]`), unclosed `a["b`, and unmatched `a]b`.

#### 5. `S20-R1-I4` — Move `account_slot_restart_2b` credential re-admission off actor loop and `inputMu` (`pooled_compaction.go:608-656`, `compaction.go:1745-1751`, `account_slots.go:253-270`)
- In the pooled completion goroutine (`agents-plugin-tool/internal/wsagent/pooled_compaction.go:608-610`, immediately after `cancelLadder()` and **before** `c.do(...)`), when `ctx.Err() == nil` and `req.triggerPath == "account_slot_restart_2b"` (for strict slot admission with `req.targetSlotID != ""`), perform the fresh credential probe (`admitSlotTarget` + registry revision capture) **outside** `c.do` and `c.inputMu`.
- Re-enter `c.do(...)` and `c.admitInput` (`inputMu`) to run **in-memory-only revalidation** (zero Keychain or filesystem credential I/O under `c.do` or `c.inputMu`):
  - Verify the rotation is still pending and the conversation is not cancelled, closed, quitting, stopping, or superseded (`pooled_compaction.go:611-648`).
  - Verify `pendingAccountSlot()` still equals `req.targetSlotID`, the off-lock probe succeeded and matches the exact pinned `{backend, id, home}` identity (`req.admittedSlot`), and the registry revision has not moved since the probe (if the registry revision changed while off-lock, release `c.do`/`c.inputMu` and retry the off-lock probe boundedly, or refuse cleanly if invalidated/superseded — never performing Keychain I/O under lock and never falling back to active/other slots or mutating stored binding/queued choice on refusal).
- Audit the synchronous (non-pooled) `account_slot_restart_2b` entry path (`compaction.go:1608` / `account_slots.go:343-385`) to ensure it likewise never runs blocking Keychain I/O inside `c.do` + `c.inputMu` (carrying the pre-lock admission snapshot and revision into in-memory revalidation).
- Keep `compaction.go` strictly `< 81,920 B` (place helpers in `account_slots.go` or a dedicated sibling file such as `pending_restart_admission.go`), and keep manual Switch Now (`switchAccountSlotNow` / `account_slot_2b`, `account_slots.go#L582-L712`) untouched.
- **Regression tests (`agents-plugin-tool/internal/wsagent/pending_restart_admission_test.go`, serial with `wscred.SetClaudeKeychainForTest`):**
  1. **Unrelated close non-blocking test:** Trigger pooled `account_slot_restart_2b` on conversation A, complete the summary, and hold the final fake Keychain read on a deterministic channel barrier. While A's Keychain probe is blocked on the barrier, call `CloseConversation` on conversation A (and/or unrelated conversation B concurrently with `CloseConversation(A)`) — prove `CloseConversation(B)` (and `CloseConversation(A)` itself!) completes promptly **without releasing** the Keychain barrier (using `wstestutil.Wait*` / causal barriers, no sleeps).
  2. **Obsolete result refusal test:** After `CloseConversation(A)` (or rotation cancellation / slot change / registry revision drift) completes while the probe was blocked, release the Keychain barrier with an otherwise valid credential response and prove zero process launches occur and stored binding/queued choice are not mutated.
  3. Retain existing R1 refusal tests in `pending_restart_admission_test.go:13-107` (`lost-auth`, `newer-queue`, and `replaced-home` — no expiry scenario currently exists there; pre-existing expired pending-target refusal is covered in `account_slot_restart_failover_test.go:1302-1376`) proving zero launches and preserved stored binding + queued choice.

#### Verification
Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` or `exclusive: true` for heavy Go/FE runs; set Home Mac Playwright env if running browser checks):
1. `node frontend/build.mjs --install`
2. `npm run --prefix frontend verify`
3. `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
4. `go vet ./...`, `GOOS=windows go vet ./...`, and `GOOS=linux go vet ./...` (Go 1.23.0)
5. `go test -race -count=1 ./internal/wsagent/...` (covering all `pending_restart_admission_test.go`, `create_slot_admission_test.go`, `account_slot_restart_failover_test.go`, `pooled_compaction_test.go`, and `web_research_routing_test.go` with zero skips and zero host Keychain contact)
6. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
7. File-size check (`wc -c`) confirming `compaction.go < 81,920 B`, `account_slots.go < 81,920 B`, and all touched `< 40,960 B` files stay under `40,960 B`, plus `git diff --check` clean.
8. Independent `code-review-lite` and `code-review-performance` before recording `### Result` and closing this ticket to `.done/` on `impl/develop/mule-skirt-plank` (leaving the prior `.done/` R1 ticket untouched). Post-repair targeted `review-handler` with the full declared suite is reserved for Home Main.

### Result (092db58f8f) - 2026-12-15

- Browser admission validates formats and names before source merging and validates the root datasets container. The selector preserves literal quotes after dots and escapes. Repeat expansion charges distinct generated roots and shares hoisted data, using a 10,000-node allowance across expanded views and transforms. Unused parent inputs retain their conservative charge. Compiler-backed tests cover source numbering, small overrides and both overflow directions (1d32fa50d0, 15782953c6, a3b9ede133).
- Strict pending starts with a native session now probe credentials off the conversation loop. The synchronous path carries that result into input admission. The pooled path refreshes it after the summary ladder. Reentry checks the pending rotation, cancellation, session, target, pinned home and full registry revision. A registry write during a probe invalidates the result, even for a label change. The active-slot cursor remains separate. An initially expired choice retains existing current-slot behavior. A refused 2b rotation never launches a fallback (83afcfb52e, 092db58f8f).
- Serial fake Keychain tests hold the initial or final read and prove that input admission remains free and both closes finish before release. They check the saved and live binding, queue and launch count after cancellation, a newer queue or registry drift. Success controls launch once on the pinned home. The direct test helper awaits completion outside the actor (5d07581430).
- T0 internal changes only. Manual Switch Now, Go snapshot parity and the closed R1 ticket are unchanged.

#### Verification

- Go 1.23.0 on macOS arm64. `node frontend/build.mjs --install` built 80 bundles, with one existing size warning for remote-chat.mjs (1.1 MB). `npm run --prefix frontend verify` passed both TypeScript builds, 4,192 tests and the Go frontend contracts, with three unrelated skips (alert DOM, telemetry SSE and Remote Chat palette) and zero warnings. All six R2 chart tests passed. Package asset generation and `--check` passed.
- Native, Windows and Linux `go vet ./...` passed. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed with 4,001 test files scanned and no new exceptions. These checks emitted zero warnings.
- The first full race run flagged a direct `in.rec` argument in the actor callback and an intermittent capability notice assertion. The callback now takes the same captured source used for the probe. Both tests passed twice under `-race` in isolation, with no change to the notice test.
- The next run passed both checks but hit the existing 80 ms startup deadline at `ephemeral_log_test.go:573`. That case passed three times under `-race` in isolation. With `GOFLAGS=-parallel=4` to reduce contention, `go test -json -race -count=1 ./internal/wsagent/...` passed 5,948 test and subtest entries. All five requested files passed with zero skips. Six unrelated skips covered two CLI opt-ins, two subprocess helpers and two Python version gates. Two expected capped audit warnings appeared on each full run. No host credentials were required for the isolated restart probes.
- `git diff --check` passed. `wc -c` measured compaction.go at 81,399 B, account_slots.go at 45,034 B and account_slot_restart_failover_test.go at 51,314 B. All other changed code and test files are at or below 35,424 B.
- Independent lite (c46221d8-01) and performance (a2abd9ed-01) reviews both returned clean over 23a9cd16c4..092db58f8f. No open findings. No visual or interaction changes required browser testing. Home Main retains the post-repair review sweep and merge decision.
