---
title: "스윕 19 Claude MCP 복구·워크트리 삭제 종료 경합·컴팩션 테스트 및 로컬 검증 보강"
related:
  261215-fix-claude-http-mcp-empty-tools-and-recovery: source ticket for S19-I1 (01a2eaaa4e48)
  261215-fix-parked-child-maybepark-worktree-release-race: source ticket for S19-I2 and S19-I3 (92f44ec98edf)
  261215-refactor-browser-playwright-helper-and-fail-loud: source ticket for S19-I4 and S19-I5 (d6af11105d4a)
  261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity: owns S19-C1 (S18-01 TestBoardJSONGoldenParity stale golden)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 17a4f81d8bb444c9
sage-review-completeness-reviewed: 17a4f81d8bb444c9
completed: 2026-12-15
---

# Sweep 19: Claude MCP Recovery, Worktree-Delete Closure, Compaction Test, and Local Verification Hardening

## Background

Immediate Review Sweep 19 (`1c9bb73a624dac202fc4fedf1183ca5a08d0f35c..92f44ec98edf36720aa5acb81852c068ed02f7a6`, artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/c14a1770-01-findings.md`) returned `outcome: fix` with one Critical suite failure and five Important findings:

1. **`S19-C1` (Critical — reproducible suite failure, owned by Sweep 18 T1):** `TestBoardJSONGoldenParity` failed twice with the same stale golden drift already scoped as `S18-01` in `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (must not be duplicated here; Sweep 19 full-suite re-review runs once `S18-01` lands on `develop`).
2. **`S19-I1` (Important — Correctness):** In `agents-plugin-tool/internal/wsagent/claude_events.go:431-444,469-472` and `runner_recovery.go:118-123,147-155,273-300,328-338`, when `ws` connects with an explicitly empty `tools` array (`mcpInitToolsMissing["ws"] = true` via `runner_conv.go:538` and `runner_events.go:483`) and marks `ws` broken after reconnect, a background task can defer restart through a second turn on the same holder (`lead_recovery_test.go:121-139`). A subsequent connected `init` omitting `tools` forwards connected to `mcpReported` -> `mcpConnected`, clearing `ws` from `mcpBroken` even though `mcpInitToolsMissing["ws"]` remains `true`, losing the required idle restart when tasks drain.
3. **`S19-I2` (Important — Performance / Lifecycle):** In `agents-plugin-tool/internal/wsagent/runner_park.go:394,413` and `worktree_delete.go:192-219,240-257`, worktree removal marks every candidate released before admitting close requests. A 5-second timeout admitting the first close leaves it and all subsequent siblings without close requests, while the new unconditional release checks prevent otherwise quiet survivors from parking after recovery—stranding their loop, watch, and 30-second heartbeat (~2,880 wakes/day each) until another close or default 15-day expiry (`agent_tools.go:40`, `agent_delivery.go:188-208`, `runner_conv.go:991-1000`).
4. **`S19-I3` (Important — Test Coverage):** In `agents-plugin-tool/internal/wsagent/sibling_park_race_test.go:41-50` and `compaction.go:420-479`, the new compaction parking-retry regression test uses the same child as both caller and target, so reparking at `compactUnpark` triggers the caller retry (`lines 462-466`) and masks removal of the separate target retry (`lines 467-471`).
5. **`S19-I4` (Important — Fit / Landing Lens):** In `ai-docs/manuals/ws-mcp.md:3271,3314` and `agents-plugin-tool/scripts/ci-test-shard.sh:39-44,983-984`, the fail-loud Playwright change (`d6af11105d4a`) causes bare local `lite all` (with `CI` unset) to fail at `internal/wsdashboard/convo_width_browser_test.go:15` -> `internal/wstestutil/playwright.go:33` on Node-only hosts where Playwright is absent; local Level 1 verification docs do not yet document `WS_ALLOW_PLAYWRIGHT_SKIP=1` or `NODE_PATH` discovery.
6. **`S19-I5` (Important — Fit / Attribution):** Commit `c6f940c1202bd072fe283d37c73232de9912b106` (297-file browser guard migration in `261215-refactor-browser-playwright-helper-and-fail-loud`) lacked a `WS-Agent:` trailer because the elevated worker staged via `git add --pathspec-from-file` + `git commit` over `ws/exec.shell`; `c14a1770-01-findings.md:51` accepts supplying the verified elevated-worker provenance record without rewriting history.

This ticket resolves `S19-I1` through `S19-I4` via a single `ticket-worker-elevated` run and records the verified `S19-I5` elevated-worker provenance record so Sweep 19 can clear on targeted re-review once `S18-01` (`TestBoardJSONGoldenParity`) lands on `develop`.

## Decisions

- **Compatibility Tier — T0 transparent:** Changes are confined to internal `wsagent` MCP recovery and worktree-deletion close state machines, Go unit/race tests, and `ai-docs/manuals/ws-mcp.md` local verification instructions. Zero MCP wire, on-disk, or protocol schema changes.
- **S19-C1 ownership boundary:** `TestBoardJSONGoldenParity` is already scoped under `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (`S18-01`). Do not modify board JSON golden fixtures or `wswhiteboard`/`wsdashboard` golden producers in this ticket.
- **S19-I1 settled contract (`261215-fix-claude-http-mcp-empty-tools-and-recovery`, `c14a1770-01-findings.md:17-23`):** Guard connected `ws` reports while `mcpInitToolsMissing["ws"]` is `true` so an omitted-`tools` init cannot clear `mcpBroken` and cancel the deferred idle restart. Preserve normal server recovery when `mcpInitToolsMissing["ws"]` is `false`, genuine tool-presence recovery ordering, and the live successful-call recovery path (`runner_events.go:451-476`).
- **S19-I2 settled contract (`261215-fix-parked-child-maybepark-worktree-release-race`, `c14a1770-01-findings.md:25-32`):** Keep the checkout-release and exec fences and the bounded synchronous close request. Finish outstanding closures as loops resume, including siblings skipped after a timeout. Release each loop, watch and heartbeat on closure.
  - **(4500)=A — Owner-confirmed persistence exception.** Only a holderless session whose disk closure write still fails after bounded retries may remain temporarily resident. A timeout alone never qualifies. Keep both fences, surface the write failure and stop automatic retries. Allow cleanup through a later explicit close, recovery or shutdown/restart. This preserves persist-before-close (`dead_binding.go:84-85,107-115`) and T0 compatibility.
  - Rejected: a new in-memory terminal state requiring reconciliation with an open disk record on later access or restart.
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
  - `TestViewedPerformanceBrowser` pre-existing baseline budget exceedance (`261215-refactor-browser-playwright-helper-and-fail-loud`, line 181)
  - `S19-C1` (`TestBoardJSONGoldenParity`), owned by `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity` (`S18-01`).

## Prior Decisions

- 261215-fix-claude-http-mcp-empty-tools-and-recovery (2026-12-15, commit): "Review repairs for 261215-fix-claude-http-mcp-empty-tools-and-recovery stay in the loop's transient state (T0). Keep the stale-route gate first." — bearing: constrains
- 261215-fix-parked-child-maybepark-worktree-release-race (2026-12-15, commit): "Keep OwnsLive and isAwake on the combined mirror while exposing closed-only state for deletion without blocking on publication." — bearing: constrains
- 261215-refactor-browser-playwright-helper-and-fail-loud (2026-12-15, commit): "Resolve custom overrides before WS_PLAYWRIGHT_MODULE and platform NODE_PATH. Explicit bad paths must always fail, even for Node-only CI." — bearing: constrains
- f65275218d5a (2026-12-10, commit): "Independent re-review identified that connected transport in a replacement process cleared the ordinary recovery bound despite tools remaining evicted." — bearing: constrains
- 23faded75f87 (2026-12-10, commit): "Owner (3282)=a directive after daemon restarts evicted mcp__ws__* tools on warm hosted Claude workers while lead-only recovery left workers broken." — bearing: constrains
- 343e03236d45 (2026-12-09, commit): "Skip already closed incarnations because their loop may still be publishing registration; retain release and exec fences after successful removal, including closure timeout." — bearing: constrains
- c4ed98e006 (2026-11-11, commit): "now such a server restarts it once, and only a repeat failure in the new process, with no connection in between, stops the automatic restarts for that server until it connects again." — bearing: constrains
- 8b1a67b42655 (2026-11-11, commit): "A derived check replaces the sticky flag rather than clearing the flag in mcpConnected: one source of truth (the broken list plus the per-server seen/restarted sets) cannot drift." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{claude_events.go,runner_recovery.go,worktree_delete.go,runner_park.go,lead_recovery_test.go,worker_mcp_recovery_test.go,worktree_delete_test.go,sibling_park_race_test.go}, ai-docs/manuals/ws-mcp.md |
| scope.surface | internal | Unexported wsagent recovery, worktree-delete closure, and parking state transitions plus local verification docs; zero exported symbol, MCP wire, or on-disk schema changes |
| scope.new_public_symbol | no | None; edits stay inside existing unexported wsagent recovery and closure methods, tests, and ws-mcp.md |
| scope.new_type_contract | no | None; preserves existing Event, Options, CompactResult, and Runner method signatures |
| scope.test_surface | existing | Extends existing wsagent test files including lead_recovery_test.go, worker_mcp_recovery_test.go, worktree_delete_test.go, and sibling_park_race_test.go |
| complexity.reuse_points | confirmed | Reuses checkMCP, mcpChecked, mcpConnected, mcpRestartDue, restartIfDue, waitForWorktreeClose, retryUnpark, parkEligibleLocked, and compaction.go compactSession |
| complexity.side_effect_risk | moderate | Modifies live Claude MCP recovery clearing, timed-out worktree-delete candidate closure retries, and sibling compaction tests without editing compaction.go or board goldens |
| risk.correctness | moderate | Coordinates mcpInitToolsMissing guards with 2-strike and live-call recovery and preserves release and exec fences through timeout recovery and the narrow (4500)=A exception for exhausted closure writes |
| risk.fit | moderate | Preserves T0 compatibility, S19-C1 ownership boundary, and ws-mcp.md fail-loud Playwright defaults while documenting WS_ALLOW_PLAYWRIGHT_SKIP=1 and NODE_PATH discovery |
| risk.test | moderate | Requires deterministic -race tests using wstestutil waits for omitted-tools second init, live-call intervention, blocked worktree-delete sibling closure, bounded write retry exhaustion and later cleanup, and distinct parent-child compaction retry |
| risk.security_or_contract | moderate | Preserves fatal checkClaudeInit authority gates, checkout-release parking fences, and default fail-loud Playwright checks |

## Phases

### Phase 1: Harden Claude MCP recovery, worktree-delete closure, compaction test, and local verification docs (`S19-I1..I5`)

1. **Guard connected Claude `init` while `mcpInitToolsMissing["ws"]` is true (`S19-I1`):**
   - Sites: `agents-plugin-tool/internal/wsagent/claude_events.go:431-444,469-472`, `agents-plugin-tool/internal/wsagent/runner_recovery.go:118-123,147-155,273-300,328-338`, and Claude recovery tests (e.g. `lead_recovery_test.go` / `worker_mcp_recovery_test.go`).
   - Prevent a connected `ws` report without positive tool-presence evidence from removing `"ws"` from `mcpBroken` (`[]string` at `runner_conv.go:193`) or cancelling deferred idle restart while `mcpInitToolsMissing["ws"]` remains `true`.
   - Preserve:
     - Ordinary server recovery when `mcpInitToolsMissing["ws"]` is `false`.
     - Genuine tool-presence recovery ordering (when a subsequent `init` reports non-empty `ws` tools).
     - Live successful-call recovery at `runner_events.go:451-476`.
   - Add deterministic tests covering: (a) empty-tools `init` + background task deferring restart across a second turn + second connected `init` omitting `tools` -> still triggers one bounded restart once tasks drain; (b) same sequence interrupted by a live successful `ws` tool call -> clears missing-tools state with no restart.

2. **Ensure timed-out worktree-delete closures complete on loop resume (`S19-I2`):**
   - Sites: `agents-plugin-tool/internal/wsagent/worktree_delete.go:192-219,240-257`, `agents-plugin-tool/internal/wsagent/runner_park.go:394,413`, and worktree-delete / sibling-park tests.
   - Keep the checkout-release fence preventing released children from parking and keep the bounded admission timeout on the synchronous deletion loop so callers still return boundedly.
   - Drive every outstanding released candidate to closure when its loop becomes responsive, including siblings skipped after a timeout. Keep retries bounded and release the loop, watch and 30s heartbeat on success.
   - Apply (4500)=A only when a holderless session exhausts bounded disk write retries in the persist-before-close path (`dead_binding.go:107-115`). Keep the session open with its checkout-release and exec fences intact. Continue to refuse parking. Report the failed write, stop automatic retries and preserve later cleanup through explicit close, recovery or shutdown/restart. Continue closing unaffected siblings.
   - Add a deterministic test with a blocked first admission and a quiet sibling, unblock after timeout, and assert both loops close and release their resources without further user action (using `wstestutil` condition waits, no sleeps).
   - Add a deterministic exhaustion test. Inject persistent closure-write failures for one holderless candidate, observe the retry limit and use a causal barrier to verify automatic retries stop. Assert that the error is surfaced, the session remains open with both fences intact, and a healthy sibling closes. Restore writes and verify a later explicit close persists closure and releases the remaining loop, watch and heartbeat.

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

### Result (064fdfa1f9) - 2026-12-15

- S19-I1 (`dfd5fec5ce`, `263f64f021`) keeps a deferred restart across connected reports with omitted tools. A positive listing now precedes the status event. Only a live success clears the tool failure and retry bounds. Six same-holder cases cover leads and workers.
- S19-I2 (`e4d2ca4c2d`, `07b6ae2322`) keeps the shared five-second deadline. A buffered request reaches each unsubmitted loop on resume. An accepted callback owns its close even after timeout. Under (4500)=A only the prepared holderless write gets three attempts, so native cleanup runs once. Exhaustion logs the session and cause, stops retries and leaves both fences intact until explicit cleanup. Five cases verify timeout handling, transient recovery, exhaustion, sibling shutdown, watches, loop exit and explicit close.
- The review noted that a failed later close could undo the execution fence. All three exhaustion modes reproduced this with a failed explicit close. `1cd65a9404` preserves the committed deletion fence on rollback for the current resident incarnation. Successful explicit close and genuine revival keep their existing paths.
- S19-I3 (`ad52fad241`) covers a resident parent compacting a twice-rehydrated owned child. A temporary Go overlay disabling only the target retry caused the expected “target is not an open hosted session” failure. The unmodified implementation returned the exact unsupported-harness result.
- S19-I4 (`064fdfa1f9`) documents local Node-only opt-in, `NODE_PATH` discovery and wrapper CI defaults. The shard and helper stay unchanged.
- S19-I5 records Home Sub `id:cardiacboundlessdiametergoldmine`'s verified provenance from Decisions. Elevated worker `id:certaintyflattererenforcerdragonish` (`ticket-worker-elevated`, `codex.large`, `wt=b6ce6dee`) made the 297-file `c6f940c1202bd072fe283d37c73232de9912b106` on `impl/develop/ought-tacky-gap` via `ws/exec.shell` (`exec_shucking-vicinity-customary`, exit 0). The raw Git commit bypassed trailer injection. Confirmed ancestry through `d6af11105d4a` and the matching worktree trailers on neighboring commits. History is unchanged. All seven commits in this implementation range have `WS-Agent` trailers.
- T0 is unchanged in both directions. The mapper and guard operate on process state (`claude_events.go:428-445`, `runner_recovery.go:147-160`). Both versions write and reopen the same record via `runner_durable.go:71-98` and `runner_closed_cache.go:348-371`. The pending close signal and retry counter never reach the wire or store.

Verification and review

- `gofmt -l` on changed Go files, `git diff --check`, `go vet ./...` and `GOOS=windows go vet ./...` passed. The three new regression selectors passed with `GOTOOLCHAIN=go1.23.0`. Both guide snippets passed `bash -n`, and the embedded Python compiled.
- `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/wstestutil/...` passed on `1cd65a9404` (421.824s and 53.583s), including the wait ratchet and Windows static guards. Zero warnings on passing checks.
- One preceding run on the same commit failed only `TestCapabilityGrantNoticeSteersRunningWorkerWithoutInstruction` at `capability_grant_notice_test.go:55`. Its initial record snapshot can precede publication of the wrapped prompt after the fake send. It passed in isolation under `-race` and on the unchanged full rerun. The failed log contained 33 compaction fixture warning lines and no race detector warning. The unrelated test is unchanged.
- Independent `code-review-lite` and `code-review-performance:medium` on `e4501e603a..064fdfa1f9` returned clean (`09b867ec-01-findings.md`, `fb4ae2af-01-findings.md`). The additional rollback repair above followed the lite review's baseline note and passed integrated verification. No unresolved in-scope findings. S19-C1 remains with Sweep 18.
