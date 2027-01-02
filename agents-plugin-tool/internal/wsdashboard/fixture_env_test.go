package wsdashboard

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

// Strip host runtime settings once, before any test can set its own overrides.
// Test-only browser controls and child-process protocol markers remain available;
// clearing markers such as WS_STDERR_CHILD would recursively spawn test children.
func TestMain(m *testing.M) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if (strings.HasPrefix(key, "WS_") || strings.HasPrefix(key, "WERKSCHAFT_")) && !dashboardTestControlEnv(key) {
			if err := os.Unsetenv(key); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	// Install an empty synthetic process census for the whole test binary:
	// every StartDaemon/Ensure cutover path in these tests is temp-dir
	// in-process work, and the production wsproctree helpers refuse real
	// host process enumeration under go test (ErrGoTestGuard) when no
	// backend is installed, surfacing as census_incomplete instead of the
	// real assertions. The empty table (init + synthetic self only, no
	// ws-mcp survivor row) reports zero survivors; tests with specific
	// process scenarios still install their own backend/hooks, whose
	// restore returns to this TestMain install. Production installs
	// nothing and is unaffected.
	empty := newLadderSyntheticBackend()
	empty.mu.Lock()
	delete(empty.procs, 424242)
	empty.mu.Unlock()
	_ = wsproctree.InstallCutoverBackend(empty)
	os.Exit(m.Run())
}

// This exact allowlist contains test inputs and subprocess sentinels audited in
// *_test.go. Runtime host/port/session/cache/config/relay/dev-source settings must
// never be added: tests set those explicitly after TestMain instead.
func dashboardTestControlEnv(key string) bool {
	switch key {
	case "WS_CANONICAL_IMAGE_HELPER", "WS_PUBLISHER_LOCK_HELPER":
		return true
	case "WS_DASHBOARD_EXPECTED_HASH":
		// Only the native canonical-image fixture opts in; runtime host state
		// remains scrubbed for every other test process.
		return os.Getenv("WS_CANONICAL_IMAGE_HELPER") == "1" || slices.Contains(os.Args, "desktop-preflight-child") || slices.Contains(os.Args, "successor-done-helper")
	case "WS_PI_LOGIN_ACTION", "WS_PI_LOGIN_METHOD", "WS_PI_LOGIN_PROVIDER":
		// The production bridge supplies these request fields to its child. Only
		// the native test helper consumes them inside this Go test executable.
		return os.Getenv("WS_PI_NATIVE_HELPER") != "" || os.Getenv("WS_PI_NATIVE_HELPER2") != ""

	case
		"WS_ACCOUNT_SHOTS", "WS_AGPOP_SHOTS", "WS_AGY_BLOCKING_HELPER",
		"WS_AGY_HELPER_STARTED", "WS_ALERT_HISTORY_SHOTS", "WS_ALLOW_PLAYWRIGHT_SKIP", "WS_ARTICLE_HOST_ARTIFACTS",
		"WS_AUDIT_BOUND_EXPECT", "WS_AUDIT_BOUND_SHOTS", "WS_AUDIT_P2_SHOTS",
		"WS_AUDIT_P3_SHOTS", "WS_AUDIT_SHOTS", "WS_AUTO_PERMISSION_SHOTS",
		"WS_BAND3_BOARDW_SHOTS", "WS_BG_EXEC_SHOTS", "WS_BINARY_PICKER_SHOTS",
		"WS_BOARD_ACCEPTANCE_CASE", "WS_BOARD_ACCEPTANCE_GATE", "WS_BOARD_ACCEPTANCE_HARNESS",
		"WS_BOARD_ACCEPTANCE_OUTPUT", "WS_BOARD_CLOSE_ARTIFACTS", "WS_BOARD_HOLD_ARTIFACTS",
		"WS_BOARD_HOLD_SHOTS", "WS_BOARD_JSON_METRICS", "WS_BOARD_STATE_FILTER_ARTIFACTS",
		"WS_BUNDLE_BADGE_SHOTS", "WS_CAMERA_SHOT_DIR", "WS_CAMERA_LEGACY_BUNDLE", "WS_CAPTURE_PATH",
		"WS_CARD_OPEN_SHOTS",
		"WS_CENTER_NAV_SHOTS", "WS_CHAT_ACTIONS_SHOTS", "WS_CHAT_MOCK_E2E",
		"WS_CHAT_VIEW_ARTIFACTS", "WS_CLAUDE_IMPORT_MOCKUP", "WS_CLAUDE_IMPORT_SHOTS",
		"WS_CLIP_V2_QA_SHOTS", "WS_COMBOBOX_SHOTS",
		"WS_COMMAND_MODAL_VISUAL_DIR", "WS_COMPACT_COMPOSER_SHOTS", "WS_COMPACT_SPINNER_SHOTS",
		"WS_COMPANION_BADGE_QA_SHOTS", "WS_COMPANION_BODY_CLICK_QA_SHOTS", "WS_COMPANION_CHOICE_SHOTS", "WS_COMPANION_EMPTY_QA_SHOTS",
		"WS_COMPANION_PHASE2_QA_PNGS", "WS_COMPANION_PHASE2_QA_SHOTS", "WS_COMPANION_PHASE3_QA_SHOTS",
		"WS_COMPANION_QA_SHOTS", "WS_COMPANION_RAIL_QA_SHOTS", "WS_COMPANION_RECOVERY_CAPTURE", "WS_COMPANION_SEAMLESS_QA_SHOTS",
		"WS_COMPANION_SHOTS", "WS_COMPANION_SPEECH_QA_SHOTS", "WS_COMPANION_VARIANTS_QA_SHOTS",
		"WS_COMPOSER_CHIP_FIXTURE", "WS_COMPOSER_EXEC_SCRIPT", "WS_COMPOSER_EXEC_SHOTS",
		"WS_COMPOSITE_CALIBRATE", "WS_COMPOSITE_INJECT", "WS_COMPOSITE_INVALIDATIONS",
		"WS_COMPOSITE_PROFILES", "WS_COMPOSITE_REPORT_FILE", "WS_REQUIRE_BROWSER_GATE",
		"WS_COMPOSER_METER_SHOTS", "WS_CONFIG_SETTINGS_CAPTURES", "WS_CONVO_OVERFLOW_SHOTS",
		"WS_CONVO_SHOTS", "WS_CONV_HISTORY_SHOTS", "WS_CTX_BAR_MOCKUP", "WS_CTX_BAR_SHOTS",
		"WS_DASHBOARD_TEST_COOKIES", "WS_DOCKING_CAPTURES", "WS_DRAFT_CAPTURE_BEFORE", "WS_EFOLLOW_SHOTS",
		"WS_EPHEMERAL_AUDIT_SHOTS", "WS_EXEC_HUD_SCRIPT", "WS_EXEC_HUD_REVIEW_SCRIPT", "WS_EXEC_HUD_SHOTS", "WS_EXEC_ROW_SHOTS", "WS_EXT_CHAT_CAPTURES",
		"WS_FILES_GIT_MARKS_SHOTS", "WS_FILES_SORT_GROUP_SHOTS", "WS_FIRST_PAINT_SHOTS", "WS_FOUR_STATE_SHOTS",
		"WS_GITPAGE_SHOTS", "WS_GIT_INIT_SHOTS", "WS_HARNESS_POPOVER_SHOTS",
		"WS_HELDCMD_SHOT", "WS_HELDSTEER_SHOTS", "WS_HIRE_CAPTURE_SHOTS", "WS_HOLDERS_POPUP_SHOTS", "WS_HOLD_SHOTS", "WS_HTTP_AUTH_CAPTURE_SHOTS",
		"WS_HUD_CARD_SHOTS", "WS_HUD_SHOTS", "WS_HUD_XK_SHOTS",
		"WS_IDE_SHELL_SHOTS", "WS_INLINE_CAPSULE_SHOTS", "WS_INLINE_CONFIRM_SHOTS",
		"WS_INSIGHTS_SAMPLE_DIR", "WS_INSIGHTS_SHOTS", "WS_L5_SHOTS",
		"WS_LANDING_SHOTS", "WS_LOCKS_TIMELINE_SHOTS", "WS_LOGIN_GATE_SHOTS",
		"WS_LOOK_SHOTS", "WS_MESSENGER_DOGFOOD_SHOTS", "WS_MESSENGER_POLISH_SHOTS",
		"WS_MOTION_SHOT_DIR", "WS_MOTION_SHOTS_DIR", "WS_NATIVE_SHOTS", "WS_NEW_SESSION_SHOTS",
		"WS_ONBOARDING_SHOTS", "WS_OPENROUTER_CAPTURE_DIR", "WS_OVERVIEW_SHOTS", "WS_PANEL_RECAP_SHOTS",
		"WS_PARENT_SESSION_SHOTS", "WS_PERMISSION_UI_REFS", "WS_PERMISSION_UI_SHOTS",
		"WS_PHONE_PARITY_QA_SHOTS", "WS_PI_NATIVE_HELPER", "WS_PI_NATIVE_HELPER2",
		"WS_PLAYWRIGHT_MODULE", "WS_PLAYWRIGHT_REAL_MODULE", "WS_PREVIEW_EDIT_SHOT_DIR", "WS_PREVIEW_REGION_SHOT_DIR", "WS_PREVIEW_TRACK_SHOT_DIR", "WS_PROSE_WRITER_SHOTS",
		"WS_PTY_CHILD", "WS_PTY_COUNT", "WS_PTY_CWD",
		"WS_PTY_OUTPUT", "WS_PTY_PYTHON", "WS_PTY_REVISION",
		"WS_PTY_SERVICE", "WS_PTY_STATE", "WS_PTY_VFS_SCRIPT",
		"WS_QUOTA_CONTINUATION_SHOT_DIR", "WS_RAIL_CAPTURE_DIR", "WS_RAIL_DRAG_SHOTS", "WS_RAIL_DROP_SHOTS_DIR",
		"WS_RAIL_FOLD_CAPTURES", "WS_RAIL_KID_BUSY_SHOTS", "WS_RAIL_NAVIGATION_SHOTS",
		"WS_RAIL_ROW_META_SHOTS", "WS_RAIL_VIRTUAL_SHOTS", "WS_RAIL_WSBAR_SHOTS", "WS_RAWIMG_SHOT",
		"WS_REGEN_TRACKER_MOCKUP_I18N", "WS_REMOTE_VISUAL_DIR", "WS_REQUIRE_FRONTEND_BUILD", "WS_RIG_STUDIO_QA_SHOTS", "WS_ROUTER_CAPTURE_DIR",
		"WS_SCENERY_PICKER_SHOTS", "WS_SCENE_CAPTURE_DIR", "WS_SCROLL_ONLY", "WS_SCROLL_SHOTS",
		"WS_SELECTION_SHOTS", "WS_SELECT_ALL_SHOTS", "WS_SEND_FOLLOW_SHOTS",
		"WS_SEND_LATENCY_CAPTURE", "WS_SEND_LATENCY_EVIDENCE", "WS_SESSION_CONTROLS_SHOTS", "WS_SESSION_ROW_SHOTS",
		"WS_SESSION_SWITCH_SHOTS", "WS_SESSION_USAGE_SHOTS", "WS_SETTINGS_ABOUT_SHOTS", "WS_SETTINGS_TRANSFER_SHOTS", "WS_SHADER_VISUAL_DIR",
		"WS_SHELL_TOPBAR_SHOTS", "WS_SHELL_VANISH_SHOTS", "WS_SM_STUDIO_SHOTS",
		"WS_STAMP_ARTIFACTS", "WS_STAMP_REFERENCE",
		"WS_STDERR_CHILD", "WS_STDERR_NO_PANIC", "WS_STREAM_SHOT_DIR",
		"WS_STUDIO_CAPTURE_DIR", "WS_STUDIO_LAYOUT_SHOTS", "WS_SUMMARY_RENDER_OUTPUT",
		"WS_TERMINAL_MEASURE", "WS_TEST_AGY_POOL_PROBE", "WS_TEST_WAIT_TIMEOUT", "WS_TICKETMAP_SHOTS",
		"WS_TIER_ROUTING_SHOTS", "WS_TOOLBAR_CAPTURES", "WS_UPDATE_BOARD_JSON_GOLDEN", "WS_USAGE_CAPTURE_DIR", "WS_USERCMD_SHOTS",
		"WS_UX_CAPTURES", "WS_VIEWED_PERF_PLAYWRIGHT", "WS_VIEW_FULLSCREEN_ARTIFACTS",
		"WS_VRM0_SAMPLE", "WS_VRM1_SAMPLE", "WS_VRM_TEST_PHASE",
		"WS_WBUPDATE_VISUAL_OUT", "WS_WHITEBOARD_EFFECTS_ARTIFACTS", "WS_WORKFLOW_MODE_SHOTS", "WS_WORKPANEL_SHOTS", "WS_WORKSPACE_PICKER_SHOTS",
		"WS_WREF_ARTIFACTS", "WS_WREF_COMPAT_SOURCE":
		return true
	}
	return false
}

func TestControlEnvPreservesMotionShotDirs(t *testing.T) {
	// Extra Motion and Digital Motion use distinct screenshot directories.
	for _, key := range []string{"WS_MOTION_SHOT_DIR", "WS_MOTION_SHOTS_DIR"} {
		if !dashboardTestControlEnv(key) {
			t.Errorf("dashboardTestControlEnv(%q) = false, want true", key)
		}
	}
	if dashboardTestControlEnv("WS_MOTION_SHOT_DIR_EXTRA") {
		t.Fatal("motion screenshot controls must match exact names")
	}
}

// The composite browser gate's fail-closed switch and its diagnostic controls
// must survive TestMain; a scrubbed WS_REQUIRE_BROWSER_GATE would silently
// turn the designated gate back into a skippable sweep.
func TestControlEnvPreservesCompositeGate(t *testing.T) {
	for _, key := range []string{"WS_REQUIRE_BROWSER_GATE", "WS_COMPOSITE_CALIBRATE", "WS_COMPOSITE_INJECT", "WS_COMPOSITE_INVALIDATIONS", "WS_COMPOSITE_PROFILES", "WS_COMPOSITE_REPORT_FILE"} {
		if !dashboardTestControlEnv(key) {
			t.Errorf("dashboardTestControlEnv(%q) = false, want true", key)
		}
	}
}

func TestControlEnvPreservesTestWaitTimeout(t *testing.T) {
	for _, key := range []string{"WS_TEST_WAIT_TIMEOUT", "WS_ALLOW_PLAYWRIGHT_SKIP"} {
		if !dashboardTestControlEnv(key) {
			t.Fatalf("dashboardTestControlEnv(%q) = false, want true", key)
		}
	}
	if dashboardTestControlEnv("WS_UNRELATED_SCRUB_CHECK") {
		t.Fatal(`dashboardTestControlEnv("WS_UNRELATED_SCRUB_CHECK") = true, want false`)
	}
}

func TestControlEnvPreservesOpenRouterCaptureDir(t *testing.T) {
	if !dashboardTestControlEnv("WS_OPENROUTER_CAPTURE_DIR") {
		t.Fatal(`dashboardTestControlEnv("WS_OPENROUTER_CAPTURE_DIR") = false, want true`)
	}
}

func TestControlEnvPreservesCompanionRecoveryCapture(t *testing.T) {
	if !dashboardTestControlEnv("WS_COMPANION_RECOVERY_CAPTURE") {
		t.Fatal(`dashboardTestControlEnv("WS_COMPANION_RECOVERY_CAPTURE") = false, want true`)
	}
}

func TestControlEnvPreservesWorkflowModeShots(t *testing.T) {
	if !dashboardTestControlEnv("WS_WORKFLOW_MODE_SHOTS") {
		t.Fatal(`dashboardTestControlEnv("WS_WORKFLOW_MODE_SHOTS") = false, want true`)
	}
}
