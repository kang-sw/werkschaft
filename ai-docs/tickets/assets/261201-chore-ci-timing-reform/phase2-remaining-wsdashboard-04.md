# Phase 2 remaining sites: internal/wsdashboard

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsdashboard/pprof_route_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPprofOptInRecordsContention | time.Sleep(5 * time.Duration(pprofBlockRate)) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("mutex profile fraction with the opt-in = %d, want %d", got, pprofMutexFraction). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/proxy_http_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *rpcHandler.session | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("session %d never accepted (%d sessions)", i, n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| *rpcSession.Drain | time.After(5 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in *rpcSession.Drain: helper returns/blocks for caller assertions; inspect callers before changing its contract. Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| *rpcSession.waitLines | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("session saw %d lines, want %d: %q", len(got), n, got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| *rpcSession.waitServed | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the session's Serve did not return"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestProxyHTTPRoutesAnswersByIDAndForwardsNotifications | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestProxyHTTPRoutesAnswersByIDAndForwardsNotifications: t.Fatalf("hold answered before its release: %s", body). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestProxyHTTPRoutesAnswersByIDAndForwardsNotifications | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("hold never answered"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestProxyHTTPReissuedTokenEndsTheOldSession | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("sessions = %d, want B's alone", d.ProxySessions()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestProxyHTTPCancelsARequestWhoseClientLeft | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("next request = %d %s", status, body). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestProxyHTTPCountsToolCallsInFlightOnce | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("cancelled call counted begun %d ended %d", begun, ended). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestProxyHTTPSessionDrainsWithTheDaemon | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the held call was never answered"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestProxyHTTPSessionDrainsWithTheDaemon | context.WithTimeout(context.Background(), 2*time.Second) | 1 | B / bounded | External/context budget for t.Fatal("the held call was never answered"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/proxy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *echoSession.Serve | time.Sleep(s.slow) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| *echoSession.Drain | time.After(5 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in *echoSession.Drain: helper returns/blocks for caller assertions; inspect callers before changing its contract. Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestProxyHelloIsAnsweredThenTheStreamIsRaw | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the session outlived its stream"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestProxyDrainFinishesCallsInFlightAndCancelsLongWaits | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("in-flight call answer = %q, %v", echoed, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(started); elapsed >= DefaultLockWait-time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal(accept.Reason). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if closed >= DefaultLockWait-time.Second { / if since := time.Since(started); since < slow-200*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds | context.WithTimeout(context.Background(), 100*time.Millisecond) | 1 | B / bounded | External/context budget for t.Fatal("WaitProxy reported the session ended while its call still runs"). Retain explicit operation budget; no SLA assertion. Elapsed comparison: if closed >= DefaultLockWait-time.Second { / if since := time.Since(started); since < slow-200*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds | context.WithTimeout(context.Background(), 2*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("stream after the call ended: %v, want EOF", err). Retain explicit operation budget; no SLA assertion. Elapsed comparison: if closed >= DefaultLockWait-time.Second { / if since := time.Since(started); since < slow-200*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/question_cards_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestChatStreamQuestionCardsBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("question cards browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/quota_continuation_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestQuotaContinuationUIBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("quota continuation browser test failed: %v\n%s", err, string(out)). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_drag_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailDragLiveBrowser | time.NewTicker(120 * time.Millisecond) | 1 | B / legacy-B | Legacy polling for helper returns/blocks for caller assertions; inspect callers before changing its contract. B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |
| runRailDragScript | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_RAIL_DRAG_SHOTS must be an absolute directory"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_hover_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailHoverUpdatesBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium rail hover acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestAgyOutputRateHoverAndRowBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium agy output rate acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_kid_busy_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailKidBusyBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium rail working-children acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_lifecycle_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailFourStateBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("fixture must use an ephemeral port, never the shared daemon port"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_lifecycle_drag_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailLifecycleDragBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium lifecycle drag acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_navigation_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailNavigationBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium rail navigation: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_row_meta_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailRowMetaBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium rail row meta acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_session_row_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailSessionRowBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("fixture session must serve the rail shell: status %d", status). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailListerReadsOnlyWhilePagesShowTheRail | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the lister read or took a refresh with no viewer"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRailListerReadsOnlyWhilePagesShowTheRail | time.Sleep(50 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Errorf("a newly wanted repository re-read the others: /a read %d times", fake.count("/a")). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRailListerReadsOnlyWhilePagesShowTheRail | time.Sleep(50 * time.Millisecond) | 3 | B / legacy-B | Legacy scheduling for t.Errorf("a re-watch within the interval read /a again (%d reads)", fake.count("/a")). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRailListerRenderDuringAReadWaitsForIt | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestRailListerRenderDuringAReadWaitsForIt: t.Fatalf("a render during the read queued %s again", repo). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestRailListerSweepsOnFullReadsAndRereadsOneRepository | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("a reread read /b %d times and an unwanted repository %d times, and swept %d times; want 1, 0, 1", fake.count("/b"), fake.count("/not-wanted"), count(&sweeps)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSessionPagesShareOneRailRender | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("one session's change rendered the rail %d times, want 1", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/rail_workspace_admission_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailWorkspaceAdmissionBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("workspace admission browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_worktree_admission_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailWorktreeAdmissionBrowser | context.WithTimeout(context.Background(), 5*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("production admission browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/rail_wsbar_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRailWsbarGearLayoutBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium rail wsbar acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/railgitinit_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestGitInitBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatal("WS_GIT_INIT_SHOTS must be an absolute temporary directory"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/raw_img_relay_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRawImgTagRelayBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium raw <img> relay acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/reentry_profile_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestReentryProfileBrowser | context.WithTimeout(context.Background(), 5*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("re-entry profile Chromium run: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/registry_holder_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLockRegistrationSerializesItsHolders | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestLockRegistrationSerializesItsHolders | time.After(registrationLockTimeout + time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the second holder never took the released lock"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/reply_split_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestReplySplitBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("split reply in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/select_all_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestScopedSelectAllBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("scoped select-all: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/selection_capsule_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSelectionCapsuleBrowser | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("selection capsule: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/selection_capture_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSelectionCaptureBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium selection capture: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/selection_note_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSelectionNoteBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium selection note acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/send_latency_measure_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSendLatencyEvidenceFixture | time.Sleep(time.Until(start.Add(time.Duration(n+1) * 300 * time.Millisecond))) | 1 | C / phase3 | Paced 300ms samples report wall/CPU/render rates. Phase 3: extract this measurement with its platform constraint; retain operation-count correctness separately. |

## internal/wsdashboard/session_hire_deadline_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| hireArmed | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("hire loop did not arm"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/session_switch_header_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSessionSwitchHeaderBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium session header geometry: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/settings_combobox_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSettingsComboboxBrowser | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("settings combobox Chromium acceptance: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSettingsComboboxBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("settings combobox Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestSettingsLegacyCleanupBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("settings legacy cleanup (%s): %v", mode, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/settings_default_harness_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSettingsDefaultHarnessTabBrowser | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("production dashboard index did not admit both live leads"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSettingsDefaultHarnessTabBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("production dashboard index did not admit both live leads"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/settings_gear_scope_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runSettingsBrowserScript | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("%s Chromium acceptance: %v", name, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/settings_side_chat_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSettingsSideChatBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Settings side chat %s Chromium acceptance: %v", level, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/shell_frame_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFramesOfOneSessionShareOneRender | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("the change took %d session renders for two frames, want 1", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/shell_search_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSearchTriggerBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("search trigger Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/shell_topbar_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestShellTopbarBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium shell header strip: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/shell_vanish_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestShellVanishBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("shell chrome under a framed modal: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/spawn_launchd_darwin_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLaunchdSpawnRunsAndCleansUp | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("job output = %q", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/spawn_windows_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonChildrenShareItsHiddenConsole | time.After(60 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("daemon helper: %v", err). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/sse_sink_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSSESinkDropsAStalledClient | time.After(30 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the stalled client was not dropped"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if blocked > timeout+5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/stream_cache_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWakeRendersOnlyThePagesThatShowTheSession | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("%s: %s rendered = %v, want %v", what, page, got, rendered). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestUntargetedWakesReachEveryPage | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("the tracker wake rendered %d pages, want none", got-renders). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestUntargetedWakesReachEveryPage | time.Sleep(settle) | 2 | B / legacy-B | Legacy scheduling for t.Errorf("the tracker wake rendered %d pages, want none", got-renders). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestGitWakeReachesThePagesUnderItsRoot | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("a read of another root rendered the loner's page %d times", got-lonerReads). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestStreamsOfOnePageShareOneRender | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("the change took %d renders, want 2", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRefreshTickSkipsUntilAKeyPartChanges | time.Sleep(4 * 300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("ticks over unchanged state read the page %d times, want none", got-reads). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRefreshTickRereadsContactLiveness | time.Sleep(4 * 300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("ticks over unchanged contacts read the page %d times, want none", got-reads). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestIndexReadsNoSessionPage | time.Sleep(settle) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("the index read the changed session's page %d times, want none", got-lonerReads). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestRefreshTickFollowsAWatchedProcess | time.Sleep(4 * 300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("ticks over a live process read the page %d times, want none", got-reads). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/stream_ws_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| collect | time.After(settle) | 1 | B / legacy-B | Positive completion/error bound in collect: helper returns/blocks for caller assertions; inspect callers before changing its contract. Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestWebSocketStreamDropsASilentPeer | time.After(wsReadWindow*keepAlive + 3*time.Second) | 1 | C / phase3 | Exercises real ping/read windows and waits multiple keepalive periods. Phase 3: extract silent/answering peer window measurement; retain default subscription registration, pong handling and cleanup coverage. |
| TestWebSocketStreamDropsASilentPeer | time.Sleep(2 * wsReadWindow * keepAlive) | 1 | C / phase3 | Exercises real ping/read windows and waits multiple keepalive periods. Phase 3: extract silent/answering peer window measurement; retain default subscription registration, pong handling and cleanup coverage. |

## internal/wsdashboard/subagent_close_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSubagentChildCloseBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("child close browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/terminal_chat_tabs_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTerminalChatTabsBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium chat terminal tabs: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/terminal_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| termWait | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/ticketmap_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *ticketMapEnv.run | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium %s: %v", label, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/tier_routing_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTierRoutingUIBrowser | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("tier routing UI in Chromium: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestTierRoutingUIBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("tier routing UI in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/tracker_delta_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTrackerProjectionSlowSocketDoesNotBlockSameStore | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("first response did not reach socket write"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTrackerProjectionSlowSocketDoesNotBlockSameStore | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("same-store projection waited for slow socket"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTrackerProjectionSeenAcrossBuildAndConcurrentPublication | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("projection build did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTrackerProjectionSeenAcrossBuildAndConcurrentPublication | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("projection build deadlocked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/tracker_test_helpers_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| trackerEvents | time.After(quiet) | 1 | B / legacy-B | Positive completion/error bound in trackerEvents: helper returns/blocks for caller assertions; inspect callers before changing its contract. Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsdashboard/transient_read_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTransientReadOpenStreamRecoversThenSendsGone | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("stream never attempted transient render"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTransientReadOpenStreamRecoversThenSendsGone | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("confirmed absence never sent gone"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/tree_rows_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTreeRowsBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("tree rows browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/usage_token_matrix_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestUsageTokenMatrixBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium token usage matrix acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/visibility_stream_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestVisibilityStreamWatches | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/voice_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestVoiceTranscribeGroqOpenRouterAndLocalEndpoint | time.After(500 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/wake_reads_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWakeReadsBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatal("missing evidence fixture"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/warm_switch_reads_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runPageBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("%s Chromium acceptance: %v", script, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/webcard_proxy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWebCardInFlightWorkKeepsItsListener | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the slow request never reached the upstream"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/whiteboard_effects_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWhiteboardEffectsBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("fixture control must never use the shared daemon port"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/whiteboard_only_route_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWhiteboardOnlyRouteAndSSEPropagation | time.After(8 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/workpanel_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWorkpanelBrowser | context.WithTimeout(context.Background(), 5*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium workpanel: %v", err). Retain explicit operation budget; no SLA assertion. |
