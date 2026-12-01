# Phase 2 remaining sites: cmd/ws-mcp

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## cmd/ws-mcp/agy_caller_binding_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyAdmissionAllowsWorkersWithoutBackendBinding | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("cross-harness agy worker did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestForwardingWorkerRoutedBindingAllowsCrossHarnessAgy | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the Claude worker did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/companion_brain_persona_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionBrainRepoScopedKoreanActivatesVoiceOverlay | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("instructions.md lacks the Korean characteristic sheet:\n%s", instr). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/companion_runtime_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitCompanionUntil | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", desc). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionRuntimeIdlePerformsZeroHostedTurns | time.Sleep(120 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("(g) idle daemon launched companion sessions: body=%d work=%d, want 0/0", b, w). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionWorkApprovalBannerAndPauseEchoEndToEnd | time.NewTimer(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## cmd/ws-mcp/composer_exec_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestComposerExecConvertsPastTheWindowAndMakesTheIDVisibleFirst | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the ordinary completion notice never came"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestComposerExecGenerationInterleavingsFromZero | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the command ran on the revived generation"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestComposerExecRefusedHandOffLeavesTheOrdinaryNotice | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the ordinary notice never came after a refused hand-off"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestComposerJobUserStopHandsAStoppedReceiptAndWakesNothing | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestComposerJobUserStopHandsAStoppedReceiptAndWakesNothing: t.Fatalf("a &#96;!&#96; job's stop woke the agent: %q", n). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## cmd/ws-mcp/credential_cli_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCredentialCLIReadsOnlyTheFirstLine | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("readCredentialLine waited past the first newline"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/credential_tty_unix_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCredentialKeyTypedAtATerminalIsNotEchoed | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("echo was never turned off"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCredentialKeyTypedAtATerminalIsNotEchoed | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the key typed at the terminal was never read"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCredentialKeyFromAPipeHasNoPrompt | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("a held-open pipe was read to EOF"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/cron_hosted_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCronHostForgetsASessionOnlyWhenTheRunnerDoes | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the schedule of a conversation the runner does not know was kept"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/daemon_start_heavy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonStartStartsUnderLegacyLauncherLock | context.WithTimeout(context.Background(), wsdashboard.DefaultStartWait) | 1 | B / bounded | External/context budget for t.Fatalf("fixture launcher lock: %v, %v", ok, err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonStartBinaryMinorFloorRefusalAndRollback | context.WithTimeout(context.Background(), wsdashboard.DefaultStartWait) | 1 | B / bounded | External/context budget for t.Fatalf("daemon-start admitted below floor:\n%s", refuseOut). Retain explicit operation budget; no SLA assertion. |

## cmd/ws-mcp/daemon_start_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonStartStarterLockOwnership | context.WithTimeout(ctx, 500*time.Millisecond) | 1 | B / bounded | External/context budget for t.Fatal("starter marker would leak to the child"). Retain explicit operation budget; no SLA assertion. |

## cmd/ws-mcp/dashboard_audit_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDashboardHostedAudit | context.WithTimeout(context.Background(), 10*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("hosted Claude lead did not finish with the fixture reply (turn status %q)", turn.Status). Retain explicit operation budget; no SLA assertion. |
| waitDashboardAudit | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/dashboard_heavy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDashboardDaemonRunsTheTrackerPoll | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the daemon never took the tracker poll lock"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestServeReplacesOlderSameVersionBuildWithoutPingPong | time.Sleep(25 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("strictly newer same-version build did not replace older daemon (old %+v)", oldEp). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestServeKeepsASameContentDaemonOfAnOlderBuild | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the same-content daemon was replaced: %+v, %v", ep, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/dashboard_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| dashboardTestEnv | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitForEndpoint | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("no healthy daemon of version %q in %s", wantVersion, deadline). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitExit | time.After(deadline) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s did not exit in %s", cmd.Path, deadline). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| startServe | time.After(30 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("serve did not answer tools/list"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/exec_hosted_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitNotice | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no notice: %s", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestHostedExecChildEndsUnderAnOldDaemon | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the child did not end under the old daemon: %+v", old.List()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitFor | time.Sleep(25 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/exec_ready_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCutoverConnectionsToolListWaitsForASettledBinding | time.NewTimer(time.Until(wstestutil.Deadline(t, 0))) | 1 | B / bounded | Positive join helper uses the CI-scaled, test-deadline-clamped wstestutil.Deadline; NewTimer is stopped by helper cleanup. Retain B: receive result and report stop caller failure; timer form is justified by select value semantics. |
| receiveExecTools | time.NewTimer(time.Until(wstestutil.Deadline(t, 0))) | 1 | B / bounded | Positive join helper uses the CI-scaled, test-deadline-clamped wstestutil.Deadline; NewTimer is stopped by helper cleanup. Retain B: receive result and report stop caller failure; timer form is justified by select value semantics. |

## cmd/ws-mcp/hosted_cli_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedCLIWaitDisconnectCancelsOwnerMarker | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("disconnect did not cancel CLI wait"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/hosted_cli_token_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedCLIWorkerTokenRouting | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("worker did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/hosted_http_mcp_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedWorkerOverHTTPSeesOnlyItsProfile | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the void token's session is still open: %d sessions", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/hosted_launcher_lifecycle_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("hosted launcher did not restart the recorded build\n%s", client.stderr.String()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/launcher_proxy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *launcherClient.call | time.After(60 * time.Second) | 1 | B / bounded | Positive completion watchdog: c.t.Fatalf("%s: no answer in 60s\nstderr:\n%s", method, c.stderr.String()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/mailbox_heavy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestMailboxWaitListeningMarkerLifecycle | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("listening marker not written within 2s"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival | time.Sleep(150 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("start mailbox wait: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## cmd/ws-mcp/mailbox_stream_launcher_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLauncherMailboxStreamEndsWhenPOSIXParentIsKilled | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no stream arrival; stderr %s", parent.stderr.String()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestLauncherMailboxStreamEndsWhenPOSIXParentIsKilled | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("launcher survived its parent's SIGKILL with ignored stdin"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestLauncherMailboxStreamEndsWhenPOSIXParentIsKilled | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("parent death left the daemon wait's marker alive"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLauncherMailboxStreamSurvivesArrivalsAndTimeoutThenSignal | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no stream arrival; stderr %s", client.stderr.String()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestLauncherMailboxStreamSurvivesArrivalsAndTimeoutThenSignal | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("launcher signal left the daemon wait and marker alive"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/mailbox_stream_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRunMailboxWaitStreamDoesNotExitOrEmitOnEmptyTimeout | context.WithTimeout(context.Background(), 30*time.Millisecond) | 1 | B / legacy-B | Legacy context budget for t.Fatalf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String()). Keep correctness in current lane; deadline is a failure/cancellation bound, not an SLA. Short deadline can expire before admission: signal operation entry before cancellation and use a helper maximum; retain explicit deadline-error cases with a clock seam. |
| TestProxyMailboxWaitStreamFramesBeforeExitAndDisconnectClearsMarker | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("disconnected stream still running"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/mailbox_sweep_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestMailboxSweepStartsWithoutDashboardSessionsAndWakes | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("sweep did not wake waits"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/meta_cutover_integration_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| startCutoverDaemon | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| runWSMCP | context.WithTimeout(context.Background(), 20*time.Second) | 1 | B / bounded | External/context budget for helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain explicit operation budget; no SLA assertion. |
| waitAgentState | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for agent %s state (status=%d body=%s parsed=%+v)", replyID, lastStatus, lastBody, last). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitForFileContains | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s to contain %q; current content:\n%s", path, substr, raw). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMetaCutoverDirectCallsStdioBarrierAndRecovery | time.Sleep(150 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("predecessor final support select failed: %d %s", code, body). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMetaCutoverDirectCallsStdioBarrierAndRecovery | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("prestarted successor failed to take over after lock release:\n%s", succOut.String()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/meta_cutover_recovery_heavy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestMetaCutoverPinnedOldBinaryAgainstFencedState | time.Sleep(600 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("old daemon ran tracker hooks while legacy tracker-hooks.json was absent: %q", hookLogAfter). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMetaCutoverPinnedOldBinaryAgainstFencedState | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for tracker-hooks-v2.json reload (loadsBefore=%d)", loadsBefore). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/parent_watch_windows_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestMailboxWaitParentHelperProcess | time.Sleep(60 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestMailboxWait_EndsWhenParentExits | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("listening marker not written within 10s (err=%v)", rerr). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMailboxWait_EndsWhenParentExits | time.Sleep(500 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("kill helper parent: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWatchProcessExit_FiresOnRealExit | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("kill helper: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWatchProcessExit_FiresOnRealExit | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("watchProcessExit did not fire onExit within timeout"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWatchProcessExit_DeadPIDNeverFires | time.After(1 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## cmd/ws-mcp/proxy_login_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestProxyWhiteboardLinkHasNoLoginCode | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("whiteboard full link = %q, err = %v, output carries a login code: %v", link, err, strings.Contains(text, "login=")). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/usercmd_prod_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone | time.After(limit) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s waited for another session's user commands", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone: t.Fatalf("the first lead listed before the user commands settled: %+v", l). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the first lead's tool list never resumed"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestHostedConnectionsNeverWaitInAccept | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("Accept for %s waited for the user commands", name). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if host := f.host.userCommandsFor(conversation)(); host != nil &#124;&#124; time.Since(start) > time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestUserCommandsLookupReportsACommandsBoundWhileTheBudgetExpires | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a store bound during the lead check was not reported once the budget was spent"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/werk_exec_replacement_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s (model calls %d, exec calls %d)", what, transport.modelCalls.Load(), transport.execCalls.Load()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no model continuation after replacement"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement | time.After(10 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the report stayed held after the job ended"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| *werkDaemonFixture.run0511 | context.WithTimeout(context.Background(), 20*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("v0.51.1 daemon fixture failed: %v\n%s", err, out). Retain explicit operation budget; no SLA assertion. |

## cmd/ws-mcp/werk_lead_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitWerkLead | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("lead did not settle as expected (status %s, failure %v)", st.Status, st.Failure != nil). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## cmd/ws-mcp/werk_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runWerkLiveFixture | time.After(2 * time.Minute) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("timed out waiting for the worker report (requests %d, last HTTP status %d, tool steps %d)",. Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/werk_local_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWerkLiveLocal | time.After(3 * time.Minute) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("worker report timed out (requests %d, HTTP %d, tool calls %d)", gate.requests.Load(), gate.status.Load(), gate.steps.Load()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/werk_turn_replacement_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| awaitWerkFixture | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("timed out waiting for %s", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## cmd/ws-mcp/worker_notes_wiring_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonWorkerNotesWiringWarmCacheAndLiveUpdates | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("timed out waiting for backend start (%q)", prompt). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
