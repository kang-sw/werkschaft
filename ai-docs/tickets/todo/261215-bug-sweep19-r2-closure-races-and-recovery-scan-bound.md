---
title: "스윕 19 R2 워크트리 삭제 종료 경합·펜스 롤백 가드 및 타임아웃 트랜스크립트 스캔 동시성 제한"
blocked-by:
  - 261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening
related:
  261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening: Sweep 19 R1 repair branch (impl/develop/thud-lash-cramp @ a4a5299cd586574e754ecba603831b51f60c4bca) targeted by this R2 follow-up
  261215-fix-parked-child-maybepark-worktree-release-race: originating worktree-delete race fix (92f44ec98edf)
  261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity: owns accepted disposition S19-C1 (TestBoardJSONGoldenParity)
---

# Sweep 19 R2: Worktree-Delete Shutdown/Close Races and Bounded Timeout Native-Discard Concurrency

## Background

Targeted re-review of Immediate Review Sweep 19 (`1c9bb73a624dac202fc4fedf1183ca5a08d0f35c..92f44ec98edf36720aa5acb81852c068ed02f7a6`) R1 repair commits (`e4501e603abf423279fbe04e705293db30edd314..a4a5299cd586574e754ecba603831b51f60c4bca` on cumulative branch `impl/develop/thud-lash-cramp`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md`) passed the declared full suite at `a4a5299cd586` and confirmed `S19-I1` and `S19-I3..I5` resolved (with `S19-C1` remaining assigned to Sweep 18 under the accepted disposition), but returned `Outcome — fix` for three Important findings (`S19-I2`, `S19-I6`, `S19-I7`) plus four same-subsystem minor cleanups.

Per the Immediate Sweep repair rule, these bounded repairs enforce already-settled contracts (`(4500)=a`, retained execution fences after committed worktree removal, and `ai-docs/manuals/performance.md` bounded filesystem concurrency) on cumulative branch `impl/develop/thud-lash-cramp` before re-running targeted `review-handler` (`Stamp: return`) and closing Sweep 19.

## Decisions

Inherited settled contracts from `261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening`, `261215-fix-parked-child-maybepark-worktree-release-race`, and `343e03236d45`:

- **Compatibility Tier — `T0 transparent`:** Confirmed by `04f91b25-01-findings.md:73`. Changes use transient in-memory fields and the existing record store only; zero MCP tool, `/mcp` hello, on-disk schema, or manifest changes.
- **Persistence-before-shutdown obligation (`S19-I2`, `(4500)=a`):** Owner-confirmed `(4500)=a` permits temporary holderless residency ONLY after persistent post-removal closure write failure with bounded retries exhausted. A shutdown racing before the first write attempt (including an idle lead busy in a loop callback past the admission deadline, or shutdown intervening between committed removal and notification) never qualifies. Outstanding post-removal close obligations must be tracked from committed removal through handling and consumed before `Runner.Close` detaches, without running another attempt batch after write exhaustion.
- **Committed deletion fence retention against competing explicit close (`S19-I6`, `343e03236d45`):** Exec and web-research fences remain in effect after committed worktree removal. Rollback (`unfenceExec`) in a competing `CloseConversation` must be tied to the specific fenced incarnation and distinguish genuine revival (`handoff.go:473`), never lifting committed deletion fences when the queued worktree deletion has already removed the live owner.
- **Bounded timeout native-discard concurrency (`S19-I7`, `ai-docs/manuals/performance.md`):** The timeout-cleanup path must not launch unbounded simultaneous native transcript directory walks across many sleeping Claude/Codex siblings with distinct unshared native IDs. Bound or batch expensive native discard walks before acquiring per-conversation write locks while preserving the caller deadline and independent progress for responsive siblings.
- **Cumulative branch scope:** Base R2 on cumulative branch `impl/develop/thud-lash-cramp` (`a4a5299cd586574e754ecba603831b51f60c4bca`, where R1 is already `.done/`) plus this promoted ticket, keeping unrelated `develop` merges out of the R2 repair diff per Immediate Sweep re-review rules.
- **Out of scope:**
  - Pre-existing baseline `agents-plugin-tool/internal/wsagent/runner_events.go:1060` (non-durable explicit close marking a record closed despite a failed write).
  - Prior deferred follow-ups (`playwright_guard_test.go:77`, `lock-pool.ts:75`, `lock_wake_route_test.go:227`, `TestViewedPerformanceBrowser` baseline) and single-flake non-causal shard items (`TestMetaSessionPromoteRoute`, `TestGracefulDrainCompletesDispatchedCompaction`, `TestFlatDirectory1000Acquisitions`).
  - `S19-C1` (`TestBoardJSONGoldenParity`), owned by `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
- Respect `git_merge_size.go` file-size caps: existing files already above 40,960 B stay strictly under 81,920 B; files currently under 40,960 B stay strictly under 40,960 B.
- Every implementation commit must use `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Cumulative repair branch target:** Dispatch on `impl/develop/thud-lash-cramp` with R1 (`a4a5299cd586574e754ecba603831b51f60c4bca`) and this promoted ticket present (R1 is `.done/` there; on `develop`, R1 remains in `ready/` until Sweep 19 merges). All code references below target the R1 snapshot (`a4a5299cd586`).

## Prior Decisions

- 261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening (2026-12-15, Decisions): "(4500)=A permits temporary holderless residency only after persistent post-removal closure write failure with bounded retries exhausted, release and exec fences intact, no automatic retries after exhaustion, and later explicit close/recovery/shutdown cleanup." — bearing: constrains
- 261215-fix-parked-child-maybepark-worktree-release-race (2026-12-15, commit): "Keep OwnsLive and isAwake on the combined mirror while exposing closed-only state for deletion without blocking on publication." — bearing: constrains
- 343e03236d45 (2026-12-09, commit): "Retain release and exec fences after successful removal, including closure timeout." — bearing: constrains

## Phases

### Phase 1: Fix `S19-I2`, `S19-I6`, `S19-I7`, and Same-Subsystem Minors

Repair all three Important findings and four same-subsystem minor cleanups from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md` on cumulative branch `impl/develop/thud-lash-cramp` (`a4a5299cd586`).

1. **`S19-I2` — Consume pending post-removal close obligation before `Runner.Close` shutdown detaches:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/worktree_delete.go:192-225`, `runner_conv.go:903-904,984-986`, `runner_conversation.go:54`, `runner_events_process.go:438-457`.
   - Track the outstanding post-removal close obligation from committed worktree removal through handling (including leads and the window between committed removal and notification) and ensure shutdown (`Runner.Close` / `letGo`) consumes that obligation before detaching rather than flushing an open record and exiting on `quit`.
   - Do not start another attempt batch if bounded write retries were already exhausted under `(4500)=a`.
   - Add deterministic `-race` tests covering: (a) an idle lead blocked in a loop callback past the admission deadline where `Runner.Close` begins before the loop resumes, verifying durable closure persists on restart; and (b) shutdown intervening in the interval after committed removal and before notification.

2. **`S19-I6` — Tie competing `CloseConversation` rollback (`unfenceExec`) to the fenced incarnation:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/exec_lifecycle.go:667-678`, `worktree_delete.go:216-225`, `dead_binding.go:190-195`, `runner_operations.go:991-994,1205-1221`, `handoff.go:473`, `exec_seams.go:34-44`, `web_research_runner.go:100-104,157-180,209-224,428-441`.
   - Bind `CloseConversation` rollback (`unfenceExec`) to the specific incarnation it fenced and distinguish genuine revival (`handoff.go:473`) so when a queued worktree deletion beats a competing explicit close and deletes the live owner before returning an ended error, rollback cannot lift the committed exec or web-research fences.
   - Add a deterministic `-race` test where the queued worktree deletion wins against a competing explicit `CloseConversation`, verifying both exec and web-research fences remain active and a delayed `ExecOwner`/research admission for the retired owner is rejected.

3. **`S19-I7` — Bound concurrent native transcript discard walks on timeout cleanup:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/worktree_delete.go:222-224`, `runner_conv.go:903-904`, `dead_binding.go:91-113`, `native_discard_lifecycle.go:14-69,92-95,127-129`, `claude_discard.go:18-43`, `codex_discard.go:21-38`, `native_discard_fs.go:182-198,233-255`.
   - Bound or batch expensive native transcript discard walks triggered by the timeout-cleanup path before acquiring per-conversation write locks so an admission or completion timeout across many sleeping Claude/Codex children with distinct unshared native IDs does not launch N overlapping directory walks simultaneously.
   - Preserve the caller's bounded admission deadline and independent progress for responsive siblings.
   - Add a deterministic `-race` test using multiple distinct unshared native IDs and a blocking discard backend to verify bounded peak discard concurrency and eventual closure of all affected children.

4. **Same-subsystem minor cleanups (`04f91b25-01-findings.md:61-64`):**
   - `agents-plugin-tool/internal/wsagent/mcp_init_tools_test.go:552`: copy loop state out of `c.do` and run test assertions on the test goroutine.
   - `agents-plugin-tool/internal/wsagent/runner_recovery.go:115`: qualify `mcpReported`'s comment for missing tools.
   - `agents-plugin-tool/internal/wsagent/runner_operations.go:962`: document the committed deletion exception to `closeCascade` rollback.
   - `agents-plugin-tool/internal/wsagent/sibling_park_race_test.go:91`: use passive `resident` lookups for final child and parent assertions so assertions cannot unpark them.

5. **Verification & pre-closure reviews:**
   - Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` for heavy Go checks):
     - `gofmt -l` clean on changed Go files and `git diff --check` clean
     - `go vet ./...` and `GOOS=windows go vet ./...`
     - `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/wstestutil/...`
     - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`), record `### Result`, and close to `.done/` on `impl/develop/thud-lash-cramp`.
   - Post-repair targeted `review-handler` (`Stamp: return`, `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md`) runs the declared full suite at the repaired head before closing Sweep 19.
