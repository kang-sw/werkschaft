# Plan: 30-day closed session retention and transcript-compacted fallback resume (T0)

## Scope & Settled Decisions
1. **Default closed/deleted session retention extended to 30 days (T0)**:
   - Bump `wsdashboard.RegistryRetention` default from `7 * 24 * time.Hour` to `30 * 24 * time.Hour` in `agents-plugin-tool/internal/wsdashboard/registry.go:59-61`.
   - Expose global setting `dashboard.session_retention_days` (`type: "integer"`, `minimum: 1`, `default: 30`, `default_scope: "global"`) following the exact `dashboard.audit_retention_days` pattern and `ai-docs/manuals/config-settings-ui.md`:
     - `agents-plugin-wsflow/dashboard-config-manifest.json` + regenerate embedded package assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py`).
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, all `internal/wsi18n/tables/*.json`, `internal/wsconfigservice/transfer_portability.go`, and `internal/mcp/testdata/settings-description-digests.json`.
     - Wire `LoadSessionRetention func() time.Duration` (defaulting to `RegistryRetention` = 30d) into `pruneSessionsTick`, `handleMetaPrune`, and `pageview_rail_row.go` (`DeleteAt`).
   - **Mixed-version T0 guard**: In `handleMetaPrune` (`meta_routes.go:235-239`), clamp client-supplied `req.RetentionNS` so an older `ws-mcp` sending `7d` cannot prematurely prune sessions below the daemon's configured retention (`retention = max(reqRetention, daemonRetention)` when `req.RetentionNS > 0`, or use `daemonRetention` when omitted).
   - Inspect client-side `data-f="del"` rail countdown formatting and ensure 30-day countdowns (e.g. `30d`) render cleanly without truncation.
   - Update hardcoded 7-day retention test fixtures (e.g. `wsdashboard/conv_host_test.go:115-116`, etc.) and add tests covering 30-day default, custom setting override, and mixed-version `POST /meta/prune` clamping.
2. **Fallback resume via compacted own transcript when native harness history is missing/expired (T0)**:
   - Define a unified typed error (`missingNativeSessionError` with `Unwrap()`, recognizing `*acpDeadSessionError` as matching).
   - Detect missing/expired native session history across harnesses:
     - **AgY / ACP**: already produces `*acpDeadSessionError`; upgrade `queueACPRecoveryRestore()` (`runner_acp_recovery.go:35-40`) to include the compacted ring dialog checkpoint rather than bare `RestoreRestart`.
     - **Codex**: in `codexProcess.open` (`codex.go:340-349`), when `method == "thread/resume"`, classify thread-not-found / missing rollout `*CodexRPCError` as `&missingNativeSessionError{...}` (verify exact error codes/messages against existing fixtures/tests).
     - **Claude**: track per-process `sessionConfirmed` (reset on `startLead`/`startWorker`, set when live `SessionID` or active assistant/turn progress is confirmed). When `rec.SessionID != ""` and `!c.sessionConfirmed`, classify async missing-session `Event{Fatal}` (e.g. `"No conversation found"` / missing-resume stderr exit in `stream.go:357-363`) or pre-init error `TurnEnd` as `&missingNativeSessionError{...}`. Preserve unacknowledged first-turn input (analogous to `acpDeadSessionError.acceptedInput()`) so it replays transparently onto the fresh fallback thread without failing the turn.
     - **Pi (`pirpc`)**: detect missing/unreadable `spec.SessionFile` / missing-session error in `pirpcProcess.open` / `finish` when resuming an idle/restarted session and classify as `&missingNativeSessionError{...}`.
   - Implement unified `conv.recoverMissingNativeSession()` called from both `startProcess()` (sync failures) and `conv.handle()` (async Claude/Pi failures):
     - Protect with a one-shot latch `c.resumeFallbackRetried` (reset once a turn completes or a fresh session is confirmed) so a broken binary never infinite-loops.
     - Preserve worktree-release guard (`startProcessOnce()` must still refuse released checkouts).
     - Clear `rec.SessionID, rec.SessionFile = "", ""`, read `<c.dir>/ring` via `wslive.ReadRingPage(..., wslive.RingHistoryCap)`, compact via `wscompact.BuildRingDialog` + `wscompact.BuildWorkerFallbackSummary` (or `startPooledRotation` if pooled summary is enabled and safe to hook cleanly, otherwise synchronous deterministic fallback) + `wscompact.BuildCheckpoint`, and set `c.compactNote = restartRestoreMarker + "\n\n" + checkpoint` (or `compactionFallbackRestoreNote()` when `RestoreBundle == nil`) so `WSKey`, `ReplyID`, whiteboard, `agenda`, `todos`, children, and recent mail are fully preserved on the fresh native thread.
   - Add unit tests covering sync fallback (Codex, AgY, Pi), async fallback with turn replay (Claude), one-shot latch preventing infinite retry, worktree-release refusal preservation, and ring checkpoint delivery.

## Constraints & Manuals
- Read `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing matching paths.
- Keep all fallback recovery state in memory; only touch disk when reading the ring during fallback recovery and persisting the cleared `SessionID`.
- NEVER run `go test` locally on Windows; run Go tests/builds on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Run affected Go test suites (`./internal/wsdashboard/...`, `./internal/wsagent/...`, `./internal/mcp/...`, `./internal/wsconfigservice/...`, `./internal/wsi18n/...`) and package-asset/settings-digest verification on `w5090`.
- Commit cleanly on `impl/develop/closed-session-retention-30d` using `ws/git.commit`.
