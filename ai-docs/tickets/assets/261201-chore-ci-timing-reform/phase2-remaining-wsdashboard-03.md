# Phase 2 remaining sites: internal/wsdashboard

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsdashboard/ensure_electron_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitForPreflightFile | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("gated child did not write %s", name). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestEnsureElectronPreflightAndFreshHealth | context.WithTimeout(context.Background(), 80*time.Millisecond) | 1 | B / legacy-B | Legacy context budget for opts := ensureOpts(dir, "0.48.0", func([]string) error { t.Fatal("unexpected spawn"); return nil }). Keep correctness in current lane; deadline is a failure/cancellation bound, not an SLA. Short deadline can expire before admission: signal operation entry before cancellation and use a helper maximum; retain explicit deadline-error cases with a clock seam. |

## internal/wsdashboard/entry_rows_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| testEntryRowsBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("entry rows browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ephemeral_audit_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEphemeralAuditBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium ephemeral audit: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ephemeral_calls_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEphemeralCallsRailEventConnectTransitionAndNonLocalSuppression | time.After(20 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestEphemeralCallsRailEventConnectTransitionAndNonLocalSuppression: t.Fatalf("did not receive %s containing %q", ephemeralCallsEvent, wantSubstr). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestEphemeralCallsRailEventConnectTransitionAndNonLocalSuppression | time.Sleep(80 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("non-local rail stream emitted %s:\n%s", ephemeralCallsEvent, body). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestEphemeralCallsRailEventConnectTransitionAndNonLocalSuppression | time.Sleep(80 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("non-local rail stream emitted %s:\n%s", ephemeralCallsEvent, body). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/exec_completion_row_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExecCompletionRowBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium exec-completion-row acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestExecCompletionRowBrowser | time.NewTicker(3 * time.Second) | 1 | B / legacy-B | Legacy polling for t.Fatalf("Chromium exec-completion-row acceptance: %v", err). B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |

## internal/wsdashboard/exec_hud_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *hudBrowserSvc.waitGate | time.After(25 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| *hudBrowserSvc.ReadOutput | time.After(25 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| *hudBrowserSvc.ReadOutput | time.Sleep(time.Duration(delay) * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| *hudBrowserSvc.StopByUser | time.Sleep(time.Duration(ms) * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| runExecHUDBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium exec HUD acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| runExecHUDBrowser | time.NewTicker(5 * time.Second) | 1 | B / legacy-B | Legacy polling for t.Fatalf("Chromium exec HUD acceptance: %v", err). B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |

## internal/wsdashboard/exec_hud_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExecJobsEventCarriesOnlyARevision | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestExecJobsEventCarriesOnlyARevision | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatalf("the burst's last revision %d never arrived: %+v", last, all). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestExecJobsEventRidesTheWebSocketFraming | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/file_cache_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFileCachePathIOIsolationAndInvalidation | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("A loader did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFileCachePathIOIsolationAndInvalidation | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatalf("%s blocked behind A's I/O", name). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFileCachePathIOIsolationAndInvalidation | time.After(5 * time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("A loader did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/file_card_state_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFileCardThreeStateBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("three-state Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/files_workspace_picker_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFilesWorkspacePickerBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatal("WS_WORKSPACE_PICKER_SHOTS must be an absolute temporary directory"). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/first_paint_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFirstPaintShellFrameBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("first-paint Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/foreign_schedule_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRefreshTickDefersForeignInputsToTheSafetyLook | time.Sleep(5 * 300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: idle ticks read board=%d live=%d contacts=%d, want none", what, b, l, contacts). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/frontend_dump_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFrontendDumpBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium frontend dump acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/frontend_dump_route_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitReleased | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("slot was not released by its timer"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFrontendDumpSlotReleasesWithoutRequests | time.Sleep(120 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("HEAD must not trigger the post-download release"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFrontendDumpSlotReleasesWithoutRequests | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("newer dump was released by the older timer"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFrontendDumpSlotReleasesWithoutRequests | time.Sleep(120 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatal("newer dump was released by the older timer"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/fs_open_unix_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFSOpenPlannedNoFollow | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("openPlanned blocked on a FIFO"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/fs_pdf_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFSPDFBrowser | context.WithTimeout(context.Background(), 45*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("full-Chromium PDF check (one attempt): %v\n%s", err, output). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/full_stop_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| assertRunning | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/gallery_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestGalleryBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium gallery: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestGalleryLaunchBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium gallery quick-launch: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/gitbadge_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| expectRead | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no read of %q", root). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| expectReads | time.After(2 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| expectNoRead | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| nextWait | time.After(2 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestGitWatcherWakesOnlyOnAChangedRead | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("an unchanged read told a change of %q", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestGitWatcherWakesOnlyOnAChangedRead | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestGitWatcherWakesOnlyOnAChangedRead: t.Fatalf("an unchanged read told a change of %q", got). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestGitWatcherFoldsRefreshRequests | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestGitWatcherFoldsRefreshRequests: t.Fatal("a third read started"). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsdashboard/gitpage_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestGitPageBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("git page browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/held_command_cancel_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHeldCommandCancelRestoresInlineCapsuleBrowser | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("held command cancel restore: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/held_command_steer_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHeldCommandSteerSendsTypedLineBrowser | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("held command steer: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/history_unified_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestUnifiedHistoryBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Error(writeErr). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/holders_popup_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHoldersPopupBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium holders popup: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/hosted_stream_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedReplyStreamsThenFinishesAsOneBubbleBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("hosted stream browser check: %v\nstdout %q\n%s", err, seen, stderr.String()). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ide_shell_phase1_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestIdeShellPhase1Browser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Phase 1 IDE shell check: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ide_shell_phase2_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestIdeShellPhase2Browser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Phase 2 IDE shell check: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/ide_shell_phase3_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestIdeShellPhase3Browser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium Phase 3 IDE shell check: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/index_cold_clock_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *slowSource.ReadSession | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestIndexBoundsConcurrentReads | time.After(30 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("bounded rereads deadlocked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/index_lanes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *blockingSource.awaitEntered | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no blocked read of %s began", id). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| returns | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s waited on another session's blocked re-read", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/index_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *rereadClock.await | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no trailing cooldown"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/index_readsem_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestIndexReadLaneReleasesReadSemBeforeOnChange | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for alpha OnChange"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestIndexReadLaneReleasesReadSemBeforeOnChange | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("bravo read was starved while alpha was inside OnChange"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/index_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitFor | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/inline_capsules_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestInlineCapsulesRealDashboardBrowser | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("inline capsules browser test failed: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/keyed_rows_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEntryAndPanelStreamWaitsPastQuietWindow | time.AfterFunc(2*settle, func() { events <- want }) | 1 | B / legacy-B | AfterFunc delivers a late region event and compares payload. B: use an explicit receive-entered barrier plus release; real 2*settle delay is not essential. |
| keyedStreamEvent | time.NewTimer(time.Until(deadline)) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsdashboard/landing_guide_capture_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| captureGuide | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("landing guide capture: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/landing_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLandingGuideBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium landing acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/login_gate_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLoginGateBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("login gate Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/memos_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestGlobalMemoSSEBroadcastAndFallbackMigration | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for initial SSE assets event"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestGlobalMemoSSEBroadcastAndFallbackMigration | time.After(3 * time.Second) | 2 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestGlobalMemoSSEBroadcastAndFallbackMigration | time.After(3 * time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for edit memos SSE event"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/meta_cutover_daemon_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestStartDaemonCutoverImportsLegacyAndClosesMetaBeforeUnlock | time.Sleep(40 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("successor StartDaemon failed across lock handoff: %v", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/meta_routes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestMetaRoutesDrainOnCloseAndReject503 | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for in-flight meta request to reach lookup"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestMetaRoutesDrainOnCloseAndReject503 | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("expected 503 while closing, last status = %d", rec.Code). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMetaRoutesDrainOnCloseAndReject503 | time.After(2 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("closeMeta did not return after in-flight request finished"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/model_history_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestModelHistoryEntriesBrowser | context.WithTimeout(context.Background(), 90*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium model history entries: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/native_roster_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestNativeSubagentRosterBrowser | context.WithTimeout(context.Background(), 180*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("native roster browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/new_session_modal_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestNewSessionModalBrowser | context.WithTimeout(context.Background(), 4*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("new session modal in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/note_typing_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardNoteTypingBrowser | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("board note typing: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/notes_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| notesDone | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("notes worker did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestNotesRouteMemoryResponseLANFilterAndRefresh | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("worker did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/onboarding_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHomeOnboardingWizardBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium onboarding wizard: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/overview_shortcut_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardOverviewShortcutBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("board Overview shortcut: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/pages_stream_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| nextRegion | time.After(timeout) | 1 | B / bounded | Positive completion watchdog: t.Fatal("stream closed"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestRegionHashIgnoresRenderTime | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("tree hash changed between identical renders"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/pages_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| get | context.WithDeadline(ctx, deadline) | 1 | B / bounded | External/context budget for helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain explicit operation budget; no SLA assertion. |
| get | context.WithTimeout(ctx, 2*time.Minute) | 1 | B / bounded | External/context budget for helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/panel_recap_head_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPanelRecapHeadBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("panel recap head browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/panel_rows_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPanelRowsBrowser | context.WithTimeout(context.Background(), 120*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("panel rows browser: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/parent_session_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestParentSessionBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("Chromium parent session jump: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/permission_ui_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPermissionUIBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("permission UI in Chromium: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/plan_usage_agy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitAgyActivityProbe | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("agy activity did not start a probe"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPlanUsageAgyActivityDoesNotWaitForStoreLock | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("AgyActivity waited for the plan-usage store lock"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPlanUsageAgyActivityDoesNotWaitForStoreLock | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("activity probe count = %d, want 1", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPlanUsageAgyActivityDoesNotWaitForStoreLock | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("agy activity refresh did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPlanUsageAgyActivityRespectsDebounceAndHolds | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("second agy activity handoff did not return"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPlanUsageAgyBlockingGoHelper | time.Sleep(time.Hour) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestPlanUsageAgyDaemonShutdownCancelsGoHelper | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("Go-built fake agy probe never started"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(closeStart); elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/plan_usage_agy_unix_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPlanUsageAgyDaemonShutdownKillsInFlightProbe | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("fake agy probe never started"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(closeStart); elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestPlanUsageAgyDaemonShutdownKillsInFlightProbe | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("fake agy process %d still alive after daemon Close", pid). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(closeStart); elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsdashboard/plan_usage_pricing_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTokenPricingProjectionDuringBlockedRefreshHasZeroIO | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("refresh not started"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTokenPricingProjectionDuringBlockedRefreshHasZeroIO | time.After(time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("pricing service joined transient probes"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestTokenPricingProjectionDuringBlockedRefreshHasZeroIO | time.After(time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("pricing service did not stop"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsdashboard/plan_usage_probe_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPlanUsageCodexMalformedAndTimeout | context.WithTimeout(context.Background(), 50*time.Millisecond) | 1 | B / legacy-B | Legacy context budget for t.Fatal("codex HTTP query was not bounded"). Keep correctness in current lane; deadline is a failure/cancellation bound, not an SLA. Short deadline can expire before admission: signal operation entry before cancellation and use a helper maximum; retain explicit deadline-error cases with a clock seam. Elapsed comparison: if _, err := s.queryCodex(ctx); err != errPlanUsage &#124;&#124; time.Since(start) > 3*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestPlanUsageStaleCacheAnswersWhileOneProbeRuns | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("viewer waited on the upstream probe"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPlanUsageNoValueBlocksOnProbe | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("first request without any value did not wait for the probe: %s (calls %d)", w.Body.String(), calls.Load()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/plan_usage_token_matrix_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestTokenMatrixTimerFlushAndTransientRetry | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("pending token batch was not retried and persisted after transient fault"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/plan_usage_werk_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPlanUsageWerkDebounceTimerFlushesAutomatically | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("debounced werk usage timer did not flush to wsmeta"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
