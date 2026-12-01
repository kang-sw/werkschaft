# Phase 2 remaining sites: internal/wsdashboard

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsdashboard/access_secret_windows_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPersistedSecretWindowsSharingViolationAndAccessDenied | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("peer persistedSecret after exclusive handle release = (%q, %v, %v), want (%q, false, nil)", got, mintedAgain, err, minted). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/access_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLANTokenIsNotAShutdownCredential | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestLANTokenIsNotAShutdownCredential: t.Fatal("the LAN token stopped the daemon"). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsdashboard/account_pi_native_login_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPiNativeHelperProcess | time.Sleep(time.Hour) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestPiNativeHelperProcess | time.Sleep(300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPiNativeHelperProcess | time.Sleep(time.Hour) | 2 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| until | time.After(15 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestPiNativeCancelKillsChildAndCleans | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("child still running after cancel"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiNativeDaemonStopTerminatesChild | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("daemon stop left the login child running"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiNativeLogoutTimeout | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("logout slot lock still held after %v", time.Since(start)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/account_pi_native_review_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPiNativeHelper2Process | time.Sleep(time.Hour) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestPiNativeHelper2Process | time.Sleep(time.Hour) | 2 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| waitNativeIdle | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("native login still running: %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPiNativeSSEDisconnectGraceCancels | time.Sleep(1200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("attempt cancelled while a subscriber was connected"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPiNativeSSEReconnectKeepsAttempt | time.Sleep(1800 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("reconnect did not disarm the disconnect-grace timer"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPiNativeKillTreeSkipsExitedChild | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestPiNativeKillTreeSkipsExitedChild | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("killTree did not stop a running child"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiNativeFinishedAttemptReleasedAfterRetention | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("finished attempt still reachable after the retention window"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/account_pi_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPiRuntimeInstallSingleFlightProgressUninstallAndInvalidation | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for install goroutine"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiRuntimeInstallSingleFlightProgressUninstallAndInvalidation | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("expected SSE account wakeup on install"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiLoginImmediateExitAndStartingRace | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for handleAccountPiLoginStart to reach Launch"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/account_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAccountSignInTrackingAndCancellation | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("sign-in did not open a browser"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAccountSignInTrackingAndCancellation | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("cancel did not reach the sign-in flow"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAccountSignInTrackingAndCancellation | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("sign-in did not finish cancelling"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/account_settings_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAccountSettingsBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Account settings: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/account_slots_agy_review_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPlanUsageAgyStaleProbeDroppedWhenGenerationAdvances | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("probe for slot a never started"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/account_slots_agy_signin_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *agySignInEnv.waitFor | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s: %+v", what, st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgySlotSignInFailureCleansSlotDir | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("failed sign-in cleanup incomplete: stat=%v denied=%v", err, denied()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/account_slots_phase3_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPhase3ClaudeSlotDualSignInPasteCodeAndDeniedBasePaths | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("claude sign-in status = %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPhase3ClaudeSlotDualSignInPasteCodeAndDeniedBasePaths | time.Sleep(15 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("claude slot sign-in did not succeed: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPhase3AgyAuthFlowClearsHoldWithoutDaemonRestartAndPreservesBilledLatch | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("expected waiting with URL + browser_error + stdin_ready, got %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPhase3AgyAuthFlowClearsHoldWithoutDaemonRestartAndPreservesBilledLatch | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("agy auth flow / reverify did not finish: %s", sw.Body.String()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPhase3AgyProbeSerializationNeverFansOutConcurrently | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("max concurrent agy probes = %d, want 1 (strict serialization)", max). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPhase3AccountSSEEventNameAndConversationWireContract | time.After(20 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestPhase3AccountSSEEventNameAndConversationWireContract: t.Fatal("did not receive SSE event \"account-changed\" after notifyAccountChanged()"). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsdashboard/account_slots_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAccountDualSignInStaysWaitingOnBrowserFailureAndCompletesManually | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("unexpected waiting status after browser error: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountDualSignInStaysWaitingOnBrowserFailureAndCompletesManually | time.Sleep(5 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("did not complete: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("status did not become ready: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | time.Sleep(15 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("slot sign-in did not complete: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | time.Sleep(15 * time.Millisecond) | 3 | B / legacy-B | Legacy scheduling for t.Fatalf("device-auth status = %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | time.Sleep(15 * time.Millisecond) | 4 | B / legacy-B | Legacy scheduling for t.Fatalf("device-auth did not complete: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | time.Sleep(15 * time.Millisecond) | 5 | B / legacy-B | Legacy scheduling for t.Fatalf("cancel did not finish: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/agent_badges_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTopicAgentBadgeSSEBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("agent badge SSE Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/agent_popover_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgentBadgePopoverBrowser | context.WithTimeout(context.Background(), 180*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("fixture rendered %v, want the lead, seven agents and a peer", rows). Retain explicit operation budget; no SLA assertion. |
| TestHUDOrgChartBrowser | context.WithTimeout(context.Background(), 180*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("hud org chart browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/audit_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAuditCaptureKeepsUpDuringALongSearch | time.After(2 * time.Minute) | 1 | B / bounded | Positive completion watchdog: t.Fatal("capture waited on a search held mid-scan"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/audit_rows_bound_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAuditRowsBoundBrowser | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("audit rows bound Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditRowsBoundBrowser | time.Sleep(20 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("audit rows bound Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditRowsBoundBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("audit rows bound Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/audit_view_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAuditViewBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("audit view Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/audit_view_phase2_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAuditViewPhase2Browser | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | time.Sleep(15 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | time.Sleep(15 * time.Millisecond) | 3 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | time.Sleep(15 * time.Millisecond) | 4 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | time.Sleep(15 * time.Millisecond) | 5 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 2 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase2Browser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("audit view phase 2 Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/audit_view_phase3_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAuditViewPhase3Browser | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("audit view phase 3 Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditViewPhase3Browser | context.WithTimeout(context.Background(), 45*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("audit view phase 3 Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/band3_boardw_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBand3BoardWidthDoesNotLeakBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Band 3 boardw acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/bg_exec_monitor_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBgExecMonitorBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium bg-exec monitor acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestBgExecMonitorBrowser | time.NewTicker(3 * time.Second) | 1 | B / legacy-B | Legacy polling for t.Fatalf("Chromium bg-exec monitor acceptance: %v", err). B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |

## internal/wsdashboard/board_chat_small_ux_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardChatSmallUXBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board chat small ux browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_hold_header_overview_rail_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardHoldHeaderOverviewRailBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board hold header/overview/rail browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_hold_pill_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardHoldPillBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board hold pill browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_hold_route_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardHoldLiveMultiTabSSEPropagation | time.After(8 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/board_hold_scroll_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardHoldScrollBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board hold scroll browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_panel_frames_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardPanelFrameReuseBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium panel frame reuse acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_panel_fullscreen_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardPanelFullscreenBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium panel fullscreen acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_reveal_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardRevealBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board reveal browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_snap_deck_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runSnapDeckBrowserSuite | context.WithTimeout(context.Background(), timeout) | 1 | B / bounded | External/context budget for t.Fatalf("%s failed: %v", script, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_toolbar_collapse_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardToolbarCollapseBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board toolbar collapse browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_topic_maximize_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardTopicMaximizeBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board topic maximize browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/board_units_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardTopicUnitsBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium board units: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/cache_gc_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestStartDaemonRunsBackgroundCacheGC | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a disabled GC removed a file"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/capsules_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestInlineCapsulesBrowserWrapping | context.WithTimeout(context.Background(), 30*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("inline capsule wrapping: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestComposerInlineBrowser | context.WithTimeout(context.Background(), 30*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("inline composer browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/center_navigation_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCenterNavigationBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("center navigation browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/chat_actions_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestChatBlockActionsBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("chat actions: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/chat_view_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestChatViewProductionBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal(e). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/cold_init_staging_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestColdInitStagingBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("cold init staging Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/compact_composer_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompactComposerBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("compact composer browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/compact_messenger_subagent_toolrow_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompactMessengerSubagentToolRowBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("compact messenger subagent/toolrow browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/compact_thinking_spinner_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompactThinkingSpinnerBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_COMPACT_SPINNER_SHOTS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_act_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitActWaiterCount | time.NewTimer(3 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for CompanionAct timer start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for CompanionAct timer wake"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(3 * time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for user_message wake"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(3 * time.Second) | 4 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for glass_knock wake"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(3 * time.Second) | 5 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for ctx cancel wake"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionActAllWakeBranchesDeterministic | time.After(proxyDrainBudget) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("CompanionAct did not unblock on Daemon.Close within proxyDrainBudget (%v)", proxyDrainBudget). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= proxyDrainBudget {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/companion_away_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *awayFixture.await | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s: no call", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/companion_body_click_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionBodyClickMessengerKnockBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion body-click verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_brain_mail_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionBrainMailAndSubagentSSEWithoutLLM | time.Sleep(150 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("mail triggered %d puppeteer calls", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/companion_clip_v2_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionClipV2Browser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_CLIP_V2_QA_SHOTS requires an absolute directory and both real VRM fixtures"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_command_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionCommandRailDrainsSlowStream | time.NewTimer(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/companion_director_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionFocusFollowsRailStream | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. Elapsed comparison: if time.Since(start) > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionFocusFollowsRailStream | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the stream's token was not live"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if time.Since(start) > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorPublishes | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the turn end spawned no call"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if time.Since(start) > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorPublishes | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("prompt lacks the trigger or ring entries:\n%s", got.Prompt). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if time.Since(start) > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorPublishes | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. Elapsed comparison: if time.Since(start) > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirector20ConsecutiveBoundedRotationZeroPollution | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("reaction %d did not invoke CompanionPool", i). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/companion_lead_nudge_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *leadNudgeFixture.next | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s: no call", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionLeadNudgeThenTurnEndInsideCooldown | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the user message spawned no nudge"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionLeadNudgeThenTurnEndInsideCooldown | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestCompanionLeadNudgeStopCancelsWindow | time.Sleep(3 * window) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("stop left a timer or the pending nudge"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionLeadNudgeStopCancelsWindow | time.Sleep(3 * window) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("a message after the stop opened a window (%v) or re-armed a timer", ok). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionLeadNudgeDaemonCloseCancelsWindow | time.After(2 * companionLeadUserCoalesceWindow) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/companion_level_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionMessengerLevelRunsNoPuppeteer | time.After(60 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
