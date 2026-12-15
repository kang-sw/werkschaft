---
title: "스윕 20 보류 슬롯 사전검증·차트 property 행 상한·상태 경로 할당·키체인 락/격리 수선"
related:
  261215-bug-remove-quota-slot-auto-failover-and-windows-preflight: origin of (4318) strict pending-slot preflight and lost-auth routing test (S20-I1, S20-I4, S20-I5)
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

## Phases

### Phase 1: Remediate Sweep 20 Findings (S20-I1..S20-I5)

1. **`S20-I1` — Recheck pinned pending Claude target before `account_slot_restart_2b` launch:**
   - In `agents-plugin-tool/internal/wsagent/compaction.go:1737-1757` and `account_slots.go:258-268,319-364` (keeping `compaction.go < 81,920 B`), freshly admit `req.targetSlotID` at `account_slot_restart_2b` completion before launching a fresh process, verify the freshly admitted result still matches the pinned identity and home directory, and refuse before assigning `fresh.AccountSlotID`, advancing cursor state, or clearing the pending slot choice when credentials disappear or an access-only token expires during pooled compaction.
   - Do **not** resolve the current active slot or a newly queued target as a replacement on refusal; preserve stored binding and queued choice intact.
   - Keep manual Switch Now (`account_slot_2b`, `account_slots.go:625-684`) admission and prior-pending restoration semantics untouched.
   - Regression test: hold a pooled `account_slot_restart_2b` summary on a deterministic barrier, remove credentials and/or advance a fake clock past access-only token expiry, release the summary, and assert launch count stays zero and stored binding + queued choice remain preserved.
2. **`S20-I2` — Source-aware `format.property` row counting in `ws-view/chart.ts` (`(4543)=a`):**
   - Update `agents-plugin-tool/frontend/src/ws-view/chart.ts` (`:267-299,319-323`) to inspect actual data sources across top-level, `layer`, `hconcat`/`vconcat`/`concat`, `facet`, and `repeat` specs, including named sources resolving root `datasets[d.name]` with the source's `format`.
   - When `format.property` is truthy (with JSON format or implicit JSON object/array inline values), parse the static path with Vega `splitAccessPath`-compatible semantics (`a.b`, `a\.b`, `a[0]`, `a["b.c"]`, ordinary repeated JS property lookup without mapping/flattening arrays), count the selected array / non-array iterable (handling strings explicitly per `vega-loader/src/formats/json.js:19-25`) / object once toward the combined 10,000-row limit, and reject malformed, dynamic, missing, or unbounded selections.
   - Preserve unselected nested metadata fields inside data rows as non-input (not double-counted).
   - Rebuild embedded frontend bundles (`node frontend/build.mjs --install`) and verify package assets (`python3 scripts/generate-package-assets.py --check`).
   - Regression tests in `frontend/src/ws-view/chart-guards.test.ts` (and/or `chart.test.ts`): cover 10,000 (allowed) and 10,001 (rejected) selected rows for both inline `data.values` + `format.property` and named `datasets[d.name]` + `format.property`, escaped/bracket path keys, selected string/iterable exceeding limit, malformed/missing selector rejection, and unselected nested metadata controls.
3. **`S20-I3` — Depth-bounded lazy diagnostic path stack in `internal/wsdo/state_json.go`:**
   - Replace eager per-step string concatenation in `agents-plugin-tool/internal/wsdo/state_json.go:207,229` with a fixed depth-bounded segment stack (`StateMaxDepth+1` = `65` entries of tagged `{property string}` / `{index int64}`, indexed by recursion depth) that records only references/integers during valid traversal and formats identifier rules, `json.Marshal(key)` escaping, and `[decimal]` indices **only** when returning an `undefined` error.
   - Preserve exact error wording: `state value must not be undefined` at root and ` at <path>` for nested paths (`state_json.go:111-149`).
   - Regression tests in `internal/wsdo/state_test.go` (or focused sibling test): retain existing root/object/array/nested/dotted diagnostics, add escaping cases, and verify allocation/byte scaling stays linear and tightly bounded (nowhere near gigabytes) on a valid `{["a".repeat(100000)]: Array(60000).fill(0)}` payload.
4. **`S20-I4` — Move Claude credential preflight outside parent admission `RLock`:**
   - Refactor `agents-plugin-tool/internal/wsagent/runner_create.go:291-375` so named Claude credential preflight (`claude_slots.go:30-60`) executes **outside** the parent admission `RLock` (`agent_admission.go:21-30`).
   - Snapshot slot selection and account-slot registry revision before probing outside the lock; then acquire parent `RLock`, recompute/revalidate **both** current parent authority/permission/closure state AND slot selection/registry revision (using the registry's state/revision mechanism, not relying on the unrelated parent lock to stabilize the registry) before publishing; if slot selection/revision changed while probing, release parent `RLock` before retrying credential I/O (bounded).
   - Preserve explicit defaults, pinned web-research slot override (`runner_create.go:350-370`), and startup freshness validation (`runner_process.go:190-193,224-231`).
   - Regression test: block a test credential probe on a channel, verify concurrent parent permission update and parent closure complete promptly without waiting for the probe, and verify child creation binds the updated parent authority (or rejects on closure) once the probe unblocks.
5. **`S20-I5` — Isolate `lost-auth` regression test from host macOS Keychain:**
   - Update `TestWebResearchDirectPlaybookPinsCheckedSlot/lost-auth` in `agents-plugin-tool/internal/wsagent/web_research_routing_test.go:544-588` to install `t.Cleanup(wscred.SetClaudeKeychainForTest(nil))` (matching `web_research_runner_test.go:189-190`, keeping the fixture serial because the override is process-wide).
   - Require the sanitized `claude_slot_unauthenticated` error (`claude_slots.go:15-19,63-70`) and zero process launches for `lost-auth`, keeping `lost-registry` assertions distinct.

## Verification

Run from `agents-plugin-tool/` via `ws/exec.locked` for heavy work (no `lane`, no `exclusive: true`):

1. `go vet ./...` natively plus `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...` (Go 1.23.0).
2. `go test -race -count=1 ./internal/wsagent/... ./internal/wsdo/...` (must cover all new/updated `S20-I1`, `S20-I3`, `S20-I4`, and `S20-I5` tests with zero skips and zero Keychain contact).
3. `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`.
4. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
5. File-size cap check confirming `compaction.go < 81,920 B`, `account_slots.go < 81,920 B`, and all touched `< 40,960 B` files stay under `40,960 B`.
6. Independent `code-review-lite` and `code-review-performance` before closing this ticket to `.done/` with `### Result`. Post-repair targeted `review-handler` with the full declared suite is reserved for Home Main.
