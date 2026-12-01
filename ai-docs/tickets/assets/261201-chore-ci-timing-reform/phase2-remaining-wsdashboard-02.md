# Phase 2 remaining sites: internal/wsdashboard

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsdashboard/companion_live_context_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| startLiveDaemon | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("index did not fill: %+v", d.index.Sessions()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionLiveHookFiresOnIndexChange | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("an index change never reached the live hook"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/companion_messenger_level_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionMessengerLevelBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion %s level: %v", tc.name, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_messenger_polish_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionMessengerPolishBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion messenger polish: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_narrow_entry_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionNarrowEntryBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion narrow entry: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_pack_fetch_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionPackFetchTimeout | time.AfterFunc(100*time.Millisecond, cancel) | 1 | B / legacy-B | Legacy timer stimulus for t.Fatalf("canceled caller err = %v, want a cancellation", err). B: replace timer ordering with entered/release signals; stop/drain callback and join on failure. Phase 3 only for a separately identified real latency assertion. Elapsed comparison: if elapsed := time.Since(start); elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/companion_pack_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionPackConcurrentReload | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("reload did not begin"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionPackConcurrentReload | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Error("warm reader blocked behind reload"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/companion_phone_sync_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionMessengerCloseNotifiesOnceAfterDebounce | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("notifications after close+reopen = %d, want 0", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionMessengerCloseNotifiesOnceAfterDebounce | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no close notification"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionMessengerCloseNotifiesOnceAfterDebounce | time.Sleep(40 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("no close notification"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitRingDrained | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("ring writer never drained"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/companion_phone_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionForceReleaseTriggersUnreadRewakeAndDirectorSummaryBackfeed | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for release-unread wake callback"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/companion_puppeteer_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionPuppeteerCompactMessengerBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion puppeteer verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_puppeteer_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionDirectorBrainPuppeteerBusAndTriggers | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for brain_work_start call"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionDirectorBrainPuppeteerBusAndTriggers | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("high-priority brain_reply was blocked by cooldown"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompanionDirectorBrainCoalescingPreemptionAndCap | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for preempted high-priority call"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= 250*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorBrainCoalescingPreemptionAndCap | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for second high-priority call"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= 250*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorBrainCoalescingPreemptionAndCap | time.After(60 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. Elapsed comparison: if elapsed := time.Since(start); elapsed >= 250*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCompanionDirectorBrainCoalescerClearsWhenDirectorInactive | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestCompanionDirectorBrainCoalescerClearsWhenDirectorInactive | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("brain trigger deadlocked / dropped after director re-enabled"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/companion_rail_seamless_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionRailSeamlessOverlayBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium seamless rail companion verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_rig_studio_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionRigStudioBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Control-Rig Studio verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_settings_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionSettingsVrmAndThemeBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion settings VRM/theme QA: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestCompanionEmptyStateBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion empty-state QA: %v", err). Retain explicit operation budget; no SLA assertion. |
| runCompanionBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion settings: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_stage_window_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionStageWindowBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium companion stage window: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_badge_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmBadgeBrowser | context.WithTimeout(context.Background(), 6*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_COMPANION_BADGE_QA_SHOTS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium VRM companion verification: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestCompanionVrmRailDockBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium VRM rail dock verification: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestCompanionVrmCoLeadBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium VRM Co-Lead verification: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestCompanionVrmSwapDizzyBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium VRM Step 3 swap+dizzy verification: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestCompanionVrmStep4Phase1Browser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium VRM Step 4 Phase 1 verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_phase3_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmPhase3MotionBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_COMPANION_PHASE3_QA_SHOTS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_speech_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmSpeechBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_COMPANION_SPEECH_QA_SHOTS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_studio_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmPhase2StudioBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_COMPANION_PHASE2_QA_PNGS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/companion_vrm_variants_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionVrmLaptopVariantsBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium laptop direction variants verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/composer_controls_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestComposerControlsAndMeterBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("composer controls and meter browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/composer_exec_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestComposerExecJobsRetryBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium exec jobs retry: %v\n%s", err, out). Retain explicit operation budget; no SLA assertion. |
| TestComposerExecBrowser | time.Sleep(1500 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("WS_COMPOSER_EXEC_SHOTS must be absolute"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestComposerExecBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium composer exec acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/composer_exec_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestComposerLaunchSurvivesTheClosedTab | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the route waited for the launch"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestComposerConvertedRunHandsNothingFromTheDashboard | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("hands = %+v; only the in-window run is the dashboard's", hands). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestComposerAdmittedRequestRacesShutdown | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestComposerAdmittedRequestRacesShutdown | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("Close did not return after the admitted submission finished"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestComposerSettleTickIsNotPostponedByWakes | time.NewTicker(5 * time.Millisecond) | 1 | B / legacy-B | Legacy polling for t.Fatal(res.Body). B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |

## internal/wsdashboard/composer_shutdown_race_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestComposerCloseRacesBinding | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the composer loop outlived Close"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/composer_usercmd_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestUserCommandBrowser | time.After(30 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestUserCommandBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium user command acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/composer_usercmd_perf_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestUserCommandPerfProbe | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no usercmd event"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestUserCommandPerfProbe | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("no usercmd event"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/composer_usercmd_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestUserCommandRevisionEventOnTheStream | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("another worktree's change reached this stream: %v", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestUserCommandWithdrawalRacesTheClaim | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("round %d: a refused click launched", round). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestUserCommandRootScopedSSEFanOut | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("foreign-root session received usercmd: %v", g). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/config_settings_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| RunSettingsVisualBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("settings Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/config_settings_production_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSettingsProductionBrowser | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("production dashboard index did not admit both live leads"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSettingsProductionBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("production dashboard index did not admit both live leads"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conv_history_ui_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConvHistoryUIBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("conv-history UI in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conv_host_mailbox_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConvSessionsMailboxHostedAndCompanionFilter | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("active hosted row = %+v, want hosted + mailbox", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/conv_host_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonConvHostIncrementalBackfillRevealAndPrune | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("AppendRing live: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDaemonConvHostIncrementalBackfillRevealAndPrune | time.Sleep(20 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("non-hosted backfilled search = %+v (err=%v)", extSearch, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDaemonConvHostIncrementalBackfillRevealAndPrune | time.Sleep(20 * time.Millisecond) | 3 | B / legacy-B | Legacy scheduling for t.Fatalf("reconcileNonHostedOnRead did not index second write: %+v (err=%v)", afterReadRes, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDaemonConvHostIncrementalBackfillRevealAndPrune | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for conv-reveal event"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/conv_live_call_graft_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationLiveCallGraft | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("live call graft cases: %v\n%s", err, out). Retain explicit operation budget; no SLA assertion. |
| TestConversationLiveCallGraftBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium live call graft: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conv_older_scroll_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runConvOlderScroll | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("older-history scroll in Chromium (%+v): %v", run, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conv_ux_restyle_live_polish_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConvUXRestyleLivePolishBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("live polish browser verification: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conversation_entries_follow_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationEntriesFollowBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("conversation entries follow Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conversation_follow_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationSendFollowBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("conversation follow Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conversation_row_grammar_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationRowGrammarBrowser | context.WithTimeout(context.Background(), 180*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("row grammar: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conversation_row_overflow_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationRowOverflowBrowser | context.WithTimeout(context.Background(), time.Minute) | 1 | B / bounded | External/context budget for helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/conversation_scroll_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConversationScrollBrowser | context.WithTimeout(context.Background(), 150*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("conversation scroll Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ctx_breakdown_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCtxBreakdownBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal("WS_CTX_BREAKDOWN_SHOTS must be absolute"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/daemon_bridge_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitForDaemonTabs | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for daemon tabs condition; last=%+v", tabs). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitForWSEvent | time.NewTimer(3 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestDaemonBridgeMultiTabTargetingAndHeartbeats | time.After(60 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestDaemonBridgeNoActiveTabTimeoutAndDisconnect | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for tab_gone after tab disconnect"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if time.Since(start) > time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestDaemonBridgeExcludesLANStreamsAndEnforcesWSFrameCap | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("oversized WS frame registered tab %+v", info). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/daemon_confirm_inline_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonConfirmInlineBrowser | context.WithTimeout(r.Context(), 30*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium daemon confirm inline docking: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonConfirmInlineBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium daemon confirm inline docking: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/daemon_control_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonControlBrowser | context.WithTimeout(r.Context(), 15*time.Second) | 1 | B / bounded | External/context budget for t.Fatal("livesession missing from fixture"). Retain explicit operation budget; no SLA assertion. |
| TestDaemonControlBrowser | context.WithTimeout(r.Context(), 15*time.Second) | 2 | B / bounded | External/context budget for t.Fatalf("daemon control browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonControlBrowser | context.WithTimeout(r.Context(), 15*time.Second) | 3 | B / bounded | External/context budget for t.Fatalf("daemon control browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonControlBrowser | context.WithTimeout(r.Context(), 30*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("daemon control browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonControlBrowser | context.WithTimeout(r.Context(), 15*time.Second) | 4 | B / bounded | External/context budget for t.Fatalf("daemon control browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestDaemonControlBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("daemon control browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/daemon_dom_ui_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonUIRefLifecycleConfirmationAndAllowlist | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for tab_gone"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/daemon_guide_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runGuideBrowserScript | context.WithTimeout(r.Context(), 15*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("%s failed: %v", script, err). Retain explicit operation budget; no SLA assertion. |
| runGuideBrowserScript | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("%s failed: %v", script, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/daemon_notice_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonNoticeBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium daemon notice acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/daemon_replace_startup_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *slowCredStore.Close | time.Sleep(s.delay) | 1 | B / legacy-B | Injected slow Close serves the parallel-teardown assertion. Prefer entered/released gates; Phase 3 handoff only for retained elapsed teardown comparison. |
| TestDaemonCloseRunsIndependentTeardownInParallelBeforeUnlock | time.Sleep(stepDelay) | 1 | B / legacy-B | Parallel teardown and before-unlock completion are B. Phase 3: isolate elapsed<2*stepDelay-30ms only if real latency remains necessary; prefer two entered gates proving overlap. Elapsed comparison: if elapsed >= 2*stepDelay-30*time.Millisecond {. Default correctness stays; Phase 3 reviews this comparison. |
| TestWaitForSuccessorHonorsExplicitShortTimeout | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("waitForSuccessor with 150ms StartWait took %s", elapsed). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(start); elapsed > 2*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/daemon_screenshot_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDaemonScreenshotTierANativeCaptureAndPayloadCap | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for screenshot.capture bridge request"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestDaemonScreenshotTierANativeCaptureAndPayloadCap | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for second screenshot.capture"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/daemon_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitDone | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("daemon did not stop"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestDaemonStartupRereadsAgentGlobalConfig | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("startup reread before the endpoint was published: %v", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDaemonStartupRereadsAgentGlobalConfig | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("startup rereads = %v, want two after the endpoint was published", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/dashboard_answer_revision_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDashboardAnswerJournalRecoveredOnIndexChange | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("pending answer not recovered"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAnswerReplayDoesNotBlockSend | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("replay did not enter board write"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAnswerReplayDoesNotBlockSend | time.After(time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("board write blocked inbox send"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAnswerReplayDropsPermanentIdentityError | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("permanent error left journal pending"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDashboardAnswerSendRecordsRevision | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("answer revision was not recorded"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/desktop_update_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDesktopUpdateBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium desktop update acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/devassets_heavy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDevAssetsShowEditsWithoutARestart | context.WithDeadline(ctx, deadline) | 1 | B / bounded | External/context budget for t.Fatalf("GET %s = %d: %s", path, resp.StatusCode, body). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/devassets_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDevAssetsReportABrokenTemplateAndRecover | context.WithDeadline(ctx, deadline) | 1 | B / bounded | External/context budget for t.Errorf("an untrusted host served %d: %s, want 403 with forbidden host", resp.StatusCode, body). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/dialog_layout_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDialogLayoutBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("dialog layout browser test: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/draft_recovery_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestDashboardDraftRecoveryBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("dashboard draft recovery in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |
