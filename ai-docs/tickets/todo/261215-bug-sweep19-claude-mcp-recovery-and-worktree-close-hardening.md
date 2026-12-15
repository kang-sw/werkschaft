---
title: "스윕 19 Claude MCP 복구·워크트리 삭제 종료 경합·컴팩션 테스트 및 로컬 검증 보강"
related:
  261215-fix-claude-http-mcp-empty-tools-and-recovery: source ticket for S19-I1 (01a2eaaa4e48)
  261215-fix-parked-child-maybepark-worktree-release-race: source ticket for S19-I2 and S19-I3 (92f44ec98edf)
  261215-refactor-browser-playwright-helper-and-fail-loud: source ticket for S19-I4 and S19-I5 (d6af11105d4a)
  261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity: owns S19-C1 (S18-01 TestBoardJSONGoldenParity stale golden)
---

# Sweep 19: Claude MCP Recovery, Worktree-Delete Closure, Compaction Test, and Local Verification Hardening

## Background

Immediate Review Sweep 19 (`1c9bb73a624dac202fc4fedf1183ca5a08d0f35c..92f44ec98edf36720aa5acb81852c068ed02f7a6`, artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/c14a1770-01-findings.md`) returned `outcome: fix` with one Critical suite failure and five Important findings:

1. **`S19-C1` (Critical — reproducible suite failure, owned by Sweep 18 T1):** `TestBoardJSONGoldenParity` failed twice with the same stale golden drift already scoped as `S18-01` in `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (must not be duplicated here; Sweep 19 full-suite re-review runs once `S18-01` lands on `develop`).
2. **`S19-I1` (Important — Correctness):** In `agents-plugin-tool/internal/wsagent/claude_events.go:431-444,469-472` and `runner_recovery.go:118-123,147-155,273-300,328-338`, when `ws` connects with an explicitly empty `tools` array (`mcpInitToolsMissing = true`) and marks `ws` broken after reconnect, a background task can defer restart through a second turn on the same holder (`lead_recovery_test.go:121-139`). A subsequent connected `init` omitting `tools` forwards connected to `mcpReported` -> `mcpConnected`, clearing `ws` from `mcpBroken` even though `mcpInitToolsMissing` remains `true`, losing the required idle restart when tasks drain.
3. **`S19-I2` (Important — Performance / Lifecycle):** In `agents-plugin-tool/internal/wsagent/runner_park.go:394,413` and `worktree_delete.go:192-219,240-257`, worktree removal marks every candidate released before admitting close requests. A 5-second timeout admitting the first close leaves it and all subsequent siblings without close requests, while the new unconditional release checks prevent otherwise quiet survivors from parking after recovery—stranding their loop, watch, and 30-second heartbeat (~2,880 wakes/day each) until another close or default 15-day expiry (`agent_tools.go:40`, `agent_delivery.go:188-208`, `runner_conv.go:991-1000`).
4. **`S19-I3` (Important — Test Coverage):** In `agents-plugin-tool/internal/wsagent/sibling_park_race_test.go:41-50` and `compaction.go:420-479`, the new compaction parking-retry regression test uses the same child as both caller and target, so reparking at `compactUnpark` triggers the caller retry (`lines 462-466`) and masks removal of the separate target retry (`lines 467-471`).
5. **`S19-I4` (Important — Fit / Landing Lens):** In `ai-docs/manuals/ws-mcp.md:3271,3314` and `agents-plugin-tool/scripts/ci-test-shard.sh:39-44,983-984`, the fail-loud Playwright change (`d6af11105d4a`) causes bare local `lite all` (with `CI` unset) to fail at `internal/wsdashboard/convo_width_browser_test.go:15` -> `internal/wstestutil/playwright.go:33` on Node-only hosts where Playwright is absent; local Level 1 verification docs do not yet document `WS_ALLOW_PLAYWRIGHT_SKIP=1` or `NODE_PATH` discovery.
6. **`S19-I5` (Important — Fit / Attribution):** Commit `c6f940c1202bd072fe283d37c73232de9912b106` (297-file browser guard migration in `261215-refactor-browser-playwright-helper-and-fail-loud`) lacked a `WS-Agent:` trailer because the elevated worker staged via `git add --pathspec-from-file` + `git commit` over `ws/exec.shell`; `c14a1770-01-findings.md:51` accepts supplying the verified elevated-worker provenance record without rewriting history.

This ticket resolves `S19-I1` through `S19-I4` via a single `ticket-worker-elevated` run and records the verified `S19-I5` elevated-worker provenance record so Sweep 19 can clear on targeted re-review once `S18-01` (`TestBoardJSONGoldenParity`) lands on `develop`.

## Decisions

- **Compatibility Tier — T0 transparent:** Changes are confined to internal `wsagent` MCP recovery and worktree-deletion close state machines, Go unit/race tests, and `ai-docs/manuals/ws-mcp.md` local verification instructions. Zero MCP wire, on-disk, or protocol schema changes.
- **S19-C1 ownership boundary:** `TestBoardJSONGoldenParity` is already scoped under `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (`S18-01`). Do not modify board JSON golden fixtures or `wswhiteboard`/`wsdashboard` golden producers in this ticket.
- **S19-I1 settled contract (`261215-fix-claude-http-mcp-empty-tools-and-recovery`, `c14a1770-01-findings.md:17-23`):** Guard connected `ws` reports while `mcpInitToolsMissing` is `true` so an omitted-`tools` init cannot clear `mcpBroken` and cancel the deferred idle restart. Preserve normal server recovery when `mcpInitToolsMissing` is `false`, genuine tool-presence recovery ordering, and the live successful-call recovery path (`runner_events.go:451-476`).
- **S19-I2 settled contract (`261215-fix-parked-child-maybepark-worktree-release-race`, `c14a1770-01-findings.md:25-32`):** Keep the checkout-release fence (`CheckoutReleased` / release guard against parking) and bounded close admission timeout, while arranging for outstanding closures after a close-admission timeout to finish when loops resume, with bounded retries and safe persistence-failure handling so quiet survivors never strand their loop/watch/30s heartbeat in memory.
- **S19-I3 settled contract (`c14a1770-01-findings.md:33-39`):** Test a distinct resident parent compacting a processless owned child that reparks once at `compactUnpark`, asserting the hook fires, second rehydration occurs, and the exact unsupported-harness result returns.
- **S19-I4 settled contract (`c14a1770-01-findings.md:41-45`):** Update local Level 1 verification instructions in `ai-docs/manuals/ws-mcp.md` to show `WS_ALLOW_PLAYWRIGHT_SKIP=1` when Playwright is unavailable on Node-only hosts and explain `NODE_PATH` discovery even when `WS_PLAYWRIGHT_MODULE` is unset. Keep fail-loud default behavior unchanged.
- **S19-I5 verified elevated-worker provenance record (`c14a1770-01-findings.md:47-51`, supplied by Home Sub `id:cardiacboundlessdiametergoldmine`; no history rewrite):**
  - Ticket: `261215-refactor-browser-playwright-helper-and-fail-loud` (branch `impl/develop/ought-tacky-gap`, merged onto `develop` at `d6af11105d4a`)
  - Parent lead: Home Sub (`id:cardiacboundlessdiametergoldmine`)
  - Elevated worker session: `id:certaintyflattererenforcerdragonish` (`ticket-worker-elevated`, `codex.large`, `harness=codex model=gpt-6.3-astra effort=high authority=workdir-write`, worktree `/Users/kang-sw/.ws-worktrees/devenv/iguana-stole-deduce` `wt=b6ce6dee`, created `2026-12-14T22:15:42Z`)
  - Commit: `c6f940c1202bd072fe283d37c73232de9912b106` (`2026-12-15T07:54:18+09:00`, `test(browser): migrate dashboard and whiteboard module guards`)
  - Verifiable transcript audit trail on `id:certaintyflattererenforcerdragonish`:
    - Tool call: `gc-0ba175c78f945169b2c4ed52a08ed845-2224/kcall.exec-3764ae70-25f4-4c28-9bb8-c95d20abc034#0` (`2026-12-14T22:54:17.588246Z`, `tool: ws/exec.shell`)
    - Tool result: `gc-0ba175c78f945169b2c4ed52a08ed845-2224/s1004#0` (`2026-12-14T22:54:19.172786Z`, `exec_id: exec_shucking-vicinity-customary`, `status: exited 0`)
    - Codex thread/turn: `threadId=01a276a0-3e34-7212-ba69-5b789070296c`, `turnId=01a276c3-661d-7671-896c-8acb568c7be1`
  - Explanation: the elevated worker staged 297 files with `git add --pathspec-from-file` + `git commit` via `ws/exec.shell` instead of `ws/git.commit`; all neighboring commits on `wt=b6ce6dee` (`939beb2ad7b2`, `69c9da4d3ba7`, `bf36e86a2fe4`, `a8747b3d91c4`, through `cdeea961353b`) carry `WS-Agent:` trailers.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline` (no raw `time.Sleep`, `time.After`, or positive-budget `WaitFor`/`Deadline`), preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passing with zero new baseline rows.
- Every implementation commit must be created via `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Out of scope (deferred follow-ups from `c14a1770-01-findings.md:53-60`):**
  - `agents-plugin-tool/internal/wstestutil/playwright_guard_test.go:77` (share test-source enumeration with `testwait_scan_test.go`)
  - `agents-plugin-tool/frontend/src/lock-pool.ts:75` (share queue-only predicate with `dashboard-locks-view.js`)
  - `agents-plugin-tool/internal/wsdashboard/lock_wake_route_test.go:227` (canceled wake with omitted outcome)
  - `TestViewedPerformanceBrowser` pre-existing baseline budget exceedance (`261215-refactor-browser-playwright-helper-and-fail-loud.md:181`)
  - `S19-C1` (`TestBoardJSONGoldenParity`), owned by `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (`S18-01`).

## Phases

### Phase 1: Harden Claude MCP recovery, worktree-delete closure, compaction test, and local verification docs (`S19-I1..I5`)

1. **Guard connected Claude `init` while `mcpInitToolsMissing` is true (`S19-I1`):**
   - Sites: `agents-plugin-tool/internal/wsagent/claude_events.go:431-444,469-472`, `agents-plugin-tool/internal/wsagent/runner_recovery.go:118-123,147-155,273-300,328-338`, and Claude recovery tests (e.g. `lead_recovery_test.go` / `claude_mcp_recovery_test.go`).
   - Prevent a connected `ws` report without positive tool-presence evidence from clearing `mcpBroken["ws"]` (or cancelling deferred idle restart) while `mcpInitToolsMissing` remains `true`.
   - Preserve:
     - Ordinary server recovery when `mcpInitToolsMissing` is `false`.
     - Genuine tool-presence recovery ordering (when a subsequent `init` reports non-empty `ws` tools).
     - Live successful-call recovery at `runner_events.go:451-476`.
   - Add deterministic tests covering: (a) empty-tools `init` + background task deferring restart across a second turn + second connected `init` omitting `tools` -> still triggers one bounded restart once tasks drain; (b) same sequence interrupted by a live successful `ws` tool call -> clears missing-tools state with no restart.

2. **Ensure timed-out worktree-delete closures complete on loop resume (`S19-I2`):**
   - Sites: `agents-plugin-tool/internal/wsagent/worktree_delete.go:192-219,240-257`, `agents-plugin-tool/internal/wsagent/runner_park.go:394,413`, and worktree-delete / sibling-park tests.
   - Keep the checkout-release fence preventing released children from parking and keep the bounded admission timeout on the synchronous deletion loop so callers still return boundedly.
   - Ensure any candidate marked released whose initial close admission timed out (including subsequent siblings skipped after the first timeout) is driven to closure once its loop resumes / becomes responsive, with bounded retries and safe handling of persistence failures—leaving zero quiet survivors holding loops, watches, or 30s heartbeats in memory.
   - Add a deterministic test with a blocked first admission and a quiet sibling, unblock after timeout, and assert both loops close and release their resources without further user action (using `wstestutil` condition waits, no sleeps).

3. **Cover distinct resident parent + reparked owned child in compaction test (`S19-I3`):**
   - Sites: `agents-plugin-tool/internal/wsagent/sibling_park_race_test.go:41-50` and `compaction.go:420-479` (read-only verification of target retry at lines 467-471).
   - Update or add a compaction regression test using a **distinct resident parent** calling `Compact` with the parent key and a **processless owned child** address, parking the child and reparking it once at `compactUnpark` so the target retry branch (`compaction.go:467-471`) is directly exercised. Assert the hook runs, second rehydration succeeds, and the exact unsupported-harness result is returned (verify the test fails if lines 467-471 are disabled).

4. **Document local `WS_ALLOW_PLAYWRIGHT_SKIP=1` and `NODE_PATH` discovery (`S19-I4`):**
   - Site: `ai-docs/manuals/ws-mcp.md:3271,3314` (referencing `agents-plugin-tool/scripts/ci-test-shard.sh:39-44,983-984` and `agents-plugin-tool/internal/wstestutil/playwright.go:33`).
   - Update local Level 1 verification instructions so developers on Node-only hosts know to pass `WS_ALLOW_PLAYWRIGHT_SKIP=1` when Playwright is not installed, and document that `NODE_PATH` discovery works even when `WS_PLAYWRIGHT_MODULE` is unset (noting the Python wrapper sets `CI=1`). Keep the fail-loud default behavior intact.

5. **Record `S19-I5` provenance in `### Result` and verify:**
   - Carry the verified `S19-I5` provenance summary from `## Decisions` into `### Result` (no Git history rewrite).
   - Run heavy checks via `ws/exec.locked` (from `agents-plugin-tool/`):
     - `gofmt -l` clean; `git diff --check` clean
     - `go vet ./...` and `GOOS=windows go vet ./...`
     - `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/wstestutil/...`
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing to `.done/`.
