---
title: "스윕 20 보류 슬롯 사전검증·차트 property 행 상한·상태 경로 할당·키체인 락/격리 수선"
related:
  261215-feat-ws-view-chart-local-json-snapshot: write-time row parity for file snapshots under (4279) and (4280)
  261215-bug-remove-quota-slot-auto-failover-and-windows-preflight: origin of (4318) strict pending-slot preflight and lost-auth routing test (S20-I1, S20-I4, S20-I5)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c611f28f70939308
sage-review-completeness-reviewed: c611f28f70939308
completed: 2026-12-15
---

# Sweep 20: Pending Slot Preflight, Chart Selector Row Cap, Lazy State Path Formatting, and Keychain Lock/Test Isolation

## Background

Immediate Review Sweep 20 (`92f44ec98edf36720aa5acb81852c068ed02f7a6..45e356680c1adc87d42672cc5e087762f4803637`, findings artifact `0e4ab808-01-findings.md`) passed the full declared suite at `45e356680c1a` with zero reruns, returning 0 Critical and **5 Important (`S20-I1`..`S20-I5`)** findings:

- **`S20-I1` (correctness — stale pending Claude restart admission):** `applyPendingAccountSlotOnStart` (`internal/wsagent/account_slots.go:319-364`) passes both the pinned target and original admission into `account_slot_restart_2b` for pooled compaction (`pooled_compaction.go:501-506,656`). At completion (`compaction.go:1737-1757`), `!strictSlotAdmission(fresh.Backend)` skips final preflight for Claude (`claude_slots.go:28`), and `account_slots.go:258-268` checks only `{backend,id,home}` without re-validating credentials, allowing a process to launch on credentials that disappeared or expired during the async summary in violation of `(4318)`.
- **`S20-I2` (correctness — `format.property` bypassing chart 10,000-row limit):** `frontend/src/ws-view/chart.ts:267-299,319-323` counts raw `data.values` / root `datasets` entries with `!inValues`, counting `{data:{values:[10001 items]}}` as 1 wrapper row while Vega's JSON loader (`vega-loader/src/formats/json.js:10-25`, `vega-util/src/splitAccessPath.js:20-60`) extracts all 10,001 rows via `data.format = {type: "json", property: "data.values"}`.
- **`S20-I3` (performance — quadratic diagnostic path copying in valid state writes):** `internal/wsdo/state_json.go:207,229` concatenates the full diagnostic path string on every recursive step even on valid writes; a valid 220 KB object `{["a".repeat(100000)]: Array(60000).fill(0)}` within the 262,144-byte and 100,000-element limits incurs ~6 GB of cumulative path copying on every `set` / `update` attempt.
- **`S20-I4` (performance/concurrency — Claude credential preflight under parent admission lock):** `internal/wsagent/runner_create.go:292-293,371` holds the parent admission `RLock` (`agent_admission.go:21-30`) across named Claude credential preflight, which can fall back to macOS Keychain calls waiting up to 5 seconds apiece (`claude_slots.go:30-60`, `wscred/claude_slot_cred_darwin.go:19-22,51-83`), blocking concurrent parent permission updates (`permission.go:269`) and closure (`runner_events.go:1009`).
- **`S20-I5` (tests — `lost-auth` regression contacting host Keychain):** `TestWebResearchDirectPlaybookPinsCheckedSlot/lost-auth` (`internal/wsagent/web_research_routing_test.go:544-588`) deletes `.credentials.json` without isolating the macOS Keychain via `wscred.SetClaudeKeychainForTest(nil)`, violating `ai-docs/manuals/testing.md:438-442` and accepting any error instead of the sanitized `claude_slot_unauthenticated` error.

This single pure-T0 ticket closes all five Sweep 20 findings so Sweep 20 can clear via targeted repair-diff re-review and stamp `PASS`.

## Decisions

- **`(4543)=a` (Owner confirmed — `S20-I2` bounded static `format.property` selector resolution):**
  - Resolve static `format.property` paths matching Vega's `splitAccessPath` semantics (dots, backslash escapes, brackets, and quoted bracket keys; repeated ordinary JS property lookup without mapping/flattening arrays) on actual data sources throughout `layer`/`concat`/`facet`/`repeat` recursion — including named sources referencing root `datasets[d.name]` (where selection belongs to the source reference and its `format`, not arbitrary unselected nested metadata).
  - Count the selected array, non-array iterable (explicitly handling strings per `vega-loader/src/formats/json.js:19-25`), or object once toward the combined 10,000-row limit.
  - Reject malformed, dynamic, missing, or unsupported selections whose row count cannot be established.
  - *Rejected:* Option b — blanket rejection of all `format.property` selectors in `ws-view` charts (restricts valid existing charts).
- (4544) Sweep 20 owns browser enforcement under (4543). The separate snapshot feature owns write-time parity for `src` and `data-src` under 261215-feat-ws-view-chart-local-json-snapshot (4279)–(4280). Its Go counter is outside this repair.
- (4545) Apply (4543) to JSON string sources even when the format omits `type`. Vega defaults to JSON and parses the string before selecting the property (`vega-loader/src/read.js:9`, `formats/json.js:10-15`).
- (4546) Resolve the effective format of a shared source before counting it once, including a selector added by a later reference (`vega-lite/src/compile/data/parse.ts:134-145`). Keep unreferenced root datasets in the combined budget (`chart.test.ts:125`).
- **Preserved `(4318)` contract (`261215-bug-remove-quota-slot-auto-failover-and-windows-preflight`):**
  - Keep strict credential preflight for pending targets and named launches, and keep manual Switch Now (`account_slot_2b`) separate admission/restoration semantics (`account_slots.go:625-684`) unchanged.
- **Compatibility tier: `T0 transparent`.** Zero MCP tool or argument changes, zero `/mcp` hello changes, zero shared store schema or tracker event changes, and zero config/resource manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- **File-size caps (`git_merge_size.go`: `40,960 B` soft / `81,920 B` hard, measured at `761fec4ebad0`):**
  - **`internal/wsagent/compaction.go` is `81,452 B` (only 468 B below the `81,920 B` hard cap!)** — MUST remain strictly `< 81,920 B`; place new `S20-I1` pending-restart recheck helpers in `account_slots.go` (`44,084 B`, keep `< 81,920 B`) or a dedicated sibling file rather than expanding `compaction.go` near or over the hard cap.
  - Already `> 40,960 B` — keep strictly `< 81,920 B`: `internal/wsagent/account_slots.go` (`44,084 B`), `internal/wsagent/account_slot_restart_failover_test.go` (`51,299 B` — prefer a focused sibling test file if growth is substantial).
  - Under `40,960 B` — keep strictly `< 40,960 B`: `internal/wsagent/pooled_compaction_test.go` (`39,273 B`), `frontend/src/ws-view/chart.ts` (`35,338 B`), `internal/wsagent/runner_create.go` (`34,136 B`), `frontend/src/ws-view/chart.test.ts` (`34,023 B`), `internal/wsagent/pooled_compaction.go` (`31,053 B`), `internal/wsdo/state_test.go` (`30,873 B`), `internal/wsagent/web_research_routing_test.go` (`27,792 B`), `internal/wsagent/runner_process.go` (`22,890 B`), `frontend/src/ws-view/chart-guards.test.ts` (`13,196 B`), `internal/wsdo/state_json.go` (`7,606 B`), `internal/wsagent/claude_slots.go` (`4,951 B`).
- **Unified test wait criteria, host isolation & Go 1.23.0 (`testing.md`):** Use `wstestutil.Wait*` / causal barriers; zero new raw sleeps/timers/timeouts; zero Go 1.24+ APIs (such as `t.Context()`); zero host Keychain contact in tests (`testing.md:438-442`); zero `exec.Command("node")` in untagged Go tests.
- **Out of scope:** Sweep 20 deferred minor follow-ups (`S20-M1..S20-M4`: `pooled_compaction_test.go:299`, `pooled_compaction.go:154`, `vega-expr-barrier.test.ts:310`, ticket stem cleanup) and mirroring frontend aggregate row counting inside Go `ws_view_lint.go`.
- **Snapshot handoff (4544).** The snapshot feature is independent of this repair. Its (4280) zero-row object rule already differs from `chart.ts:102-106`, where an unselected object counts as one. Before the snapshot feature lands, reconcile its write-time counter and tests against the browser cases below in a separate revision of that ticket. Check the expanded spec with its effective selectors for both file forms. Preserve the snapshot input restrictions and (4281) collision refusals. Leave that ticket and Go lint unchanged here.

## Prior Decisions

- 0bac36a7a9 (2026-12-15, commit): "Decisions (4318), (4320), (4321) and (4323) require implicit defaults to preserve CLI authentication while explicit and named choices keep preflight." — bearing: constrains
- 261215-bug-remove-quota-slot-auto-failover-and-windows-preflight (2026-12-15, Decisions): "`(4313)=ok` (confirmed 2026-12-15): **OS-gated default-slot preflight bypass.** For `BackendClaude`, only allow the `DefaultAccountSlotID` Keychain bypass when `platformClaudeKeychain() != nil`..." — bearing: constrains
- 045d63c46e (2026-12-15, commit): "Checked !c.closed before r.stopping.Load() so explicit CloseConversation still clears retired handoffs while BeginShutdown preserves Stage=retired for both leads and workers." — bearing: constrains
- af952ad064 (2026-12-15, commit): "Scope a successful admission to the current transition, backend, slot and directory. A second credential probe during migration could turn an auth veto into a fresh 2b start." — bearing: constrains
- 261215-bug-sweep12-chart-inline-row-split-null-and-ms-bound (2026-12-15, commit): "Guard only the values row count so recursive URL and forbidden-key checks still reach metadata. Preserve split's explicit null limit as zero." — bearing: constrains
- 20b72c2297 (2026-12-15, commit): "Repair leaf for lead review fc8f62fe-01 (frontend slice): Important walkSpec/CHART_MAX_ROWS bypass, Minor clampViewSizes step/config.view gaps, Minor TS half of Go/TS chart scanner parity." — bearing: constrains
- 53af067271 (2026-12-15, commit): "Threaded a diagnostic path through recursive object and array encoding while preserving the exact top-level undefined error and all other validation messages." — bearing: constrains
- 1bba254ae2 (2026-12-15, commit): "Carry the final resolver slot via an unexported in-memory SpawnSpec field rather than resolving account identity again after rendering. Stamp the current creation revision as existing owner binding does." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction.go, account_slots.go, runner_create.go, web_research_routing_test.go; agents-plugin-tool/internal/wsdo/state_json.go, state_test.go; agents-plugin-tool/frontend/src/ws-view/chart.ts, chart-guards.test.ts |
| scope.surface | internal | internal unexported wsagent pending-slot/create-lock refactors, wsdo encoder internals, and frontend ws-view chart validator; zero MCP/wire/store schema changes |
| scope.new_public_symbol | no | none; all helpers in wsagent, wsdo, and ws-view are unexported or internal test fixtures |
| scope.new_type_contract | no | none; preserves existing (4318) slot preflight, (4543)=a chart row cap, and state value undefined error contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/account_slot_restart_failover_test.go, web_research_routing_test.go, internal/wsdo/state_test.go, frontend/src/ws-view/chart-guards.test.ts, chart.test.ts |
| complexity.reuse_points | confirmed | wscred.AccountSlotRegistry.Revision/ActiveSlotState, Runner.admitSlotTarget, Runner.holdParentAdmission, wscred.SetClaudeKeychainForTest(nil), wsdo.StateMaxDepth, Vega splitAccessPath semantics |
| complexity.side_effect_risk | moderate | changes pooled compaction pending-slot completion, parent admission RLock ordering in runner_create.go, ws-view format.property row counting, and wsdo JSON encoding |
| risk.correctness | moderate | must recheck pinned pending Claude slot on pooled 2b completion without mutating stored binding on refusal, match Vega splitAccessPath/lookup/datasets override semantics, and revalidate both parent authority and registry revision after unlocking |
| risk.fit | moderate | compaction.go (81,452 B) is 468 B below the 81,920 B hard cap, account_slots.go (44,084 B) is above 40,960 B, and Go 1.23.0 + unified wait/Keychain isolation guards apply |
| risk.test | moderate | requires deterministic barriers for pooled 2b expiry and blocked Keychain probe concurrency, host Keychain isolation via SetClaudeKeychainForTest(nil), and frontend + race suite verification |
| risk.security_or_contract | moderate | closes (4318) stale-auth launch bypass on pending Claude restarts, closes CHART_MAX_ROWS format.property bypass under opaque srcdoc sandbox, and preserves parent permission/closure authority enforcement |

## Phases

### Phase 1: Remediate Sweep 20 Findings (S20-I1..S20-I5)

1. **`S20-I1` — Recheck pinned pending Claude target before `account_slot_restart_2b` launch:**
   - In `agents-plugin-tool/internal/wsagent/compaction.go:1737-1757` and `account_slots.go:258-268,319-364` (keeping `compaction.go < 81,920 B`), freshly admit `req.targetSlotID` at `account_slot_restart_2b` completion before launching a fresh process, verify the freshly admitted result still matches the pinned identity and home directory, and refuse before assigning `fresh.AccountSlotID`, advancing cursor state, or clearing the pending slot choice when credentials disappear or an access-only token expires during pooled compaction.
   - Do **not** resolve the current active slot or a newly queued target as a replacement on refusal; preserve stored binding and queued choice intact.
   - Keep manual Switch Now (`account_slot_2b`, `account_slots.go:625-684`) admission and prior-pending restoration semantics untouched.
   - Regression test: hold a pooled `account_slot_restart_2b` summary on a deterministic barrier, remove credentials and/or advance a fake clock past access-only token expiry, release the summary, and assert launch count stays zero and stored binding + queued choice remain preserved.
2. **`S20-I2` — Source-aware `format.property` row counting in `ws-view/chart.ts` (`(4543)=a`):**
   - Replace the raw `inlineRows` additions for `data.values` and root datasets in `agents-plugin-tool/frontend/src/ws-view/chart.ts:267-299` with source-aware accounting. Inspect top-level, `layer`, concatenated (`hconcat`, `vconcat`, `concat`), facet and repeat specs, plus lookup sources in `transform[].from.data` (`vega-lite/src/compile/data/lookup.ts:29-37`).
   - Resolve shared named sources and merge their formats before counting (4546). Apply the root `datasets[d.name]` override even when the source supplies inline values (`vega-lite/src/compile/data/assemble.ts:264-269`). Count each shared source once. Retain raw counts for unused root datasets and sources without selectors, including one row per plain object. Preserve the existing generated-row contributions.
   - For a truthy `format.property` with explicit or implicit JSON, parse string inputs as JSON first (4545). Apply the static path to the decoded value or supplied array/object with Vega-compatible lookups (`a.b`, `a\.b`, `a[0]`, `a["b.c"]`). Count only the selected result under (4543), including iterable strings. Reject invalid JSON and malformed, dynamic, missing or unsupported selections whose size cannot be established.
   - Exclude unselected nested metadata from input counts while retaining recursive URL and forbidden-key checks (`chart.ts:319-338`).
   - In `frontend/src/ws-view/chart-guards.test.ts` or `chart.test.ts`, accept 10,000 selected rows and reject 10,001 for inline and named sources. Repeat with single-line JSON strings and omitted format type, and with a later reference adding the selector to a shared named source. Assert exact totals and retain the 6,000 inline plus 4,001 unused dataset rejection. Include escaped and bracketed paths, oversized selected strings, invalid JSON, malformed or missing selectors, and unselected metadata controls.
   - Rebuild embedded frontend bundles (`node frontend/build.mjs --install`) and verify package assets (`python3 scripts/generate-package-assets.py --check`).
3. **`S20-I3` — Depth-bounded lazy diagnostic path stack in `internal/wsdo/state_json.go`:**
   - Replace eager per-step string concatenation in `agents-plugin-tool/internal/wsdo/state_json.go:207,229` with a fixed depth-bounded segment stack (`StateMaxDepth+1` = `65` entries of tagged `{property string}` / `{index int64}`, indexed by recursion depth) that records only references/integers during valid traversal and formats identifier rules, `json.Marshal(key)` escaping, and `[decimal]` indices **only** when returning an `undefined` error.
   - Preserve exact error wording: `state value must not be undefined` at root and ` at <path>` for nested paths (`state_json.go:111-149`).
   - Regression tests in `internal/wsdo/state_test.go` (or focused sibling test): retain existing root/object/array/nested/dotted diagnostics, add escaping cases, and verify allocation/byte scaling stays linear and tightly bounded (nowhere near gigabytes) on a valid `{["a".repeat(100000)]: Array(60000).fill(0)}` payload.
4. **`S20-I4` — Move Claude credential preflight outside parent admission `RLock`:**
   - Refactor `agents-plugin-tool/internal/wsagent/runner_create.go:291-375` so named Claude credential preflight (`claude_slots.go:30-60`) executes **outside** the parent admission `RLock` (`agent_admission.go:21-30`).
   - Snapshot slot selection and registry state before probing outside the lock (`wscred.AccountSlotRegistry.Revision()` at `wscred/account_slots.go:550-551` tracks every committed registry write, distinct from `ActiveSlotState(backend)`'s per-harness `activeRev` at `wscred/account_slots.go:751-764,961` which `runner_create.go:500` stamps onto `rec.stampAccountSlot(activeRev)`); then acquire parent `RLock`, recompute/revalidate **both** current parent authority/permission/closure state AND slot selection/registry revision (using the registry's state/revision mechanism, not relying on the unrelated parent lock to stabilize the registry) before publishing; if slot selection/revision changed while probing, release parent `RLock` before retrying credential I/O (bounded).
   - Preserve explicit defaults, pinned web-research slot override (`runner_create.go:350-370`), and startup freshness validation (`runner_process.go:191-194,224-231`).
   - Regression test: block a test credential probe on a channel, verify concurrent parent permission update and parent closure complete promptly without waiting for the probe, and verify child creation binds the updated parent authority (or rejects on closure) once the probe unblocks.
5. **`S20-I5` — Isolate `lost-auth` regression test from host macOS Keychain:**
   - Update `TestWebResearchDirectPlaybookPinsCheckedSlot/lost-auth` in `agents-plugin-tool/internal/wsagent/web_research_routing_test.go:544-588` to install `t.Cleanup(wscred.SetClaudeKeychainForTest(nil))` (matching `web_research_runner_test.go:189-190`, keeping the fixture serial because the override is process-wide).
   - Require the sanitized `claude_slot_unauthenticated` error (`claude_slots.go:15-19,63-70`) and zero process launches for `lost-auth`, keeping `lost-registry` assertions distinct.

### Result (c3922ce447) - 2026-12-15

- The pending restart checks its pinned Claude identity, home and credentials again before consuming the choice. Tests remove credentials, replace the home and queue a newer choice during a pooled summary. Each refusal preserves the saved binding and pending choice with zero replacement launches. Manual Switch Now keeps its original admission.
- Creation releases parent admission for credential I/O, checks the parent generation and authority again, and retries at most three total attempts when the selection or registry revision changes. Only the harness active revision is stamped. Serial fake Keychain tests cover parent closure, permission downgrade and registry writes. Web research distinguishes missing auth from missing registry and starts no process on either refusal.
- Chart validation resolves source formats before counting selected JSON rows. Shared references, lookups, root overrides and unused datasets share the existing generated-row budget. An extra comparison against the installed compiler caught an inherited empty root shifting a generated override to `source_1`. The fixed guard passed all 55 direct Vega-Lite and Vega comparisons.
- The state encoder formats a depth-bounded stack only on undefined. The 110,006 and 220,006 byte fixtures allocated 8,508,456 and 17,187,928 bytes respectively under Go 1.23.0. The larger fixture allocated 19,146,472 bytes under race against a 29,209,344 byte ceiling. Exact escaping and depth 64/65 cases passed.
- T0 remains unchanged. Only in-memory checks and diagnostics changed. No protocol, persisted representation, snapshot counter or Go lint changes.

Verification on Go 1.23.0 and Node 25.9.0

- Native, Windows and Linux `go vet ./...` passed. Both static guards passed with zero warnings. The test wait ratchet parsed 4,001 test files.
- `go test -race -count=1 ./internal/wsagent/... ./internal/wsdo/...` passed with 6,520 passing test and subtest entries, zero changed-test skips, six unrelated skips (two CLI opt-ins, two process helpers and two Python version gates) and two expected warning lines from capped audit fixtures.
- Frontend build, `npm run --prefix frontend verify`, package generation and `--check` passed. All eight new chart tests ran. The frontend suite passed 4,186 tests with three unrelated opt-in Chromium skips. One existing size warning applied to `remote-chat.mjs`.
- `git diff --check` and size checks passed. `compaction.go` is 81,219 bytes and `account_slots.go` is 44,770. All other changed source files are below 40,960 bytes.
- Independent `code-review-lite` (2454ddda-01) and `code-review-performance:medium` (25fcbbf9-01) were clean on `1d01c87e7e..c3922ce447`. Home Main retains the targeted review-handler and full declared suite before merge.

## Verification

Run from `agents-plugin-tool/` via `ws/exec.locked` for heavy work (no `lane`, no `exclusive: true`):

1. `go vet ./...` natively plus `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...` (Go 1.23.0).
2. `go test -race -count=1 ./internal/wsagent/... ./internal/wsdo/...` (must cover all new/updated `S20-I1`, `S20-I3`, `S20-I4`, and `S20-I5` tests with zero skips and zero Keychain contact).
3. `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`.
4. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
5. File-size cap check confirming `compaction.go < 81,920 B`, `account_slots.go < 81,920 B`, and all touched `< 40,960 B` files stay under `40,960 B`.
6. Independent `code-review-lite` and `code-review-performance` before closing this ticket to `.done/` with `### Result`. Post-repair targeted `review-handler` with the full declared suite is reserved for Home Main.
