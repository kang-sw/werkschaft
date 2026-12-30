package wsdashboard

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// dashboardTestAsset reads logical sources as the renderer does. Individual
// fragments are intentionally not valid standalone scripts.
func dashboardTestAsset(name string) ([]byte, error) {
	return readDashboardSource(readWithCaptureSerializationFor(wsdevassets.Embedded(), embeddedDashboardAsset), strings.TrimPrefix(name, "assets/"))
}

func dashboardExpectedAssetFiles(name string, files []string) []string {
	want := append([]string(nil), files...)
	var insertAfter, asset string
	switch name {
	case "dashboard.js":
		insertAfter, asset = "dashboard-mini-frame-emitter.js", "dashboard-native-browser.js"
	case "dashboard.css":
		insertAfter, asset = "dashboard-preview-edit.css", "dashboard-webcard-native.css"
	default:
		return want
	}
	for i, file := range want {
		if file == insertAfter {
			want = append(want, "")
			copy(want[i+2:], want[i+1:])
			want[i+1] = asset
			return want
		}
	}
	return want
}

func TestDashboardAssetSourceAssembly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
	}{
		// merged asset order follows pages.go
		{"dashboard.js", []string{"dashboard-desktop-caps.js", "dashboard.js", "dashboard-layout-answers.js", "dashboard-convo-glue.js", "dashboard-session-scope.js", "wb/layout-phase.js", "wb/residency-ledger.js", "wb/activity-lease.js", "dashboard-ticks.js", "dashboard-time-format.js", "dashboard-convo-scroll-core.js", "dashboard-convo-scroll.js", "dashboard-jank-core.js", "dashboard-jank-ingest.js", "dashboard-jank.js", "dashboard-shader-pack-feed.js", "dashboard-shader-pack-overlay.js", "dashboard-scenery-shell.js", "dashboard-scenery-manager.js", "dashboard-frontend-dump-zip.js", "dashboard-frontend-dump-collect-companion.js", "dashboard-frontend-dump-collect.js", "dashboard-frontend-dump-core.js", "dashboard-frontend-dump.js", "dashboard-animation.js", "dashboard-board-swap.js", "dashboard-board.js", "dashboard-board-json.js", "dashboard-board-json-apply.js", "dashboard-board-mount.js", "dashboard-board-export.js", "dashboard-board-staging-keep.js", "dashboard-board-staging.js", "dashboard-board-sheetkeep.js", "dashboard-board-virtual-state.js", "dashboard-board-virtual.js", "dashboard-board-virtual-reconcile.js", "dashboard-board-stub.js", "dashboard-board-stub-fill.js", "dashboard-board-gesture.js", "dashboard-board-gesture-frame.js", "dashboard-board-free-canvas.js", "dashboard-board-scroll.js", "dashboard-board-anchor.js", "dashboard-board-reveal.js", "dashboard-board-dial.js", "conv-date-separator-classic.mjs", "dashboard-conversation.js", "dashboard-conversation-merge.js", "dashboard-conversation-dates.js", "dashboard-conversation-residency.js", "dashboard-conv-navigation-history.js", "dashboard-conv-navigation.js", "dashboard-conv-rich-render.js", "dashboard-conv-closed.js", "dashboard-conv-actions.js", "dashboard-icapsule-pop.js", "dashboard-wbupdate-state.js", "dashboard-wbupdate-cards.js", "conv-motion-classic.mjs", "dashboard-conv-motion.js", "dashboard-conv-motion-engine.js", "dashboard-conv-motion-spawns.js", "dashboard-bundles.js", "dashboard-hud.js", "dashboard-hud-tooltip.js", "dashboard-composer.js", "dashboard-composer-references.js", "dashboard-composer-input.js", "dashboard-composer-images.js", "dashboard-composer-textrefs.js", "dashboard-composer-textfiles.js", "dashboard-composer-binfiles.js", "dashboard-composer-pickers.js", "dashboard-composer-highlight.js", "dashboard-composer-selections-scope.js", "dashboard-composer-selections.js", "dashboard-composer-selections-frames.js", "dashboard-composer-send.js", "dashboard-composer-delivery.js", "dashboard-composer-outbox-bubble.js", "session-controls-classic.mjs", "dashboard-whiteboard-only.js", "dashboard-composer-exec.js", "dashboard-composer-exec-model.js", "dashboard-composer-ucmd-editor.js", "dashboard-composer-ucmd-card.js", "dashboard-composer-ucmd-card-drawer.js", "dashboard-composer-ucmd.js", "dashboard-composer-ucmd-render.js", "dashboard-composer-restore.js", "dashboard-composer-status.js", "dashboard-composer-status-actions.js", "dashboard-cron.js", "dashboard-exec-hud.js", "dashboard-exec-hud-render.js", "dashboard-exec-hud-peek.js", "dashboard-exec-hud-peek-output.js", "dashboard-bg-exec-monitor-state.js", "dashboard-bg-exec-monitor.js", "dashboard-composer-keyboard.js", "dashboard-actions.js", "dashboard-drawer.js", "dashboard-ticketmap.js", "dashboard-ticketmap-ui.js", "dashboard-ticketmap-lifecycle.js", "dashboard-ticketmap-viewb.js", "dashboard-ticketmap-viewb-layout.js", "dashboard-ticketmap-geom.js", "dashboard-ticketmap-date.js", "dashboard-ticketmap-graph.js", "dashboard-ticketmap-graph-render.js", "dashboard-workpanel.js", "dashboard-frame-inline.js", "dashboard-frame-cap.js", "dashboard-panel-freeze.js", "dashboard-frames.js", "dashboard-frames-nav.js", "dashboard-frames-remount.js", "dashboard-conversation-frames.js", "dashboard-git-log.js", "dashboard-git.js", "dashboard-gitpage.js", "dashboard-gitpage-wt.js", "dashboard-tracker.js", "dashboard-tracker-palette.js", "dashboard-tracker-support.js", "dashboard-stream-input.js", "dashboard-stream.js", "dashboard-stream-patches.js", "dashboard-stream-reload.js", "dashboard-stream-connect.js", "dashboard-session-swap.js", "dashboard-session-reset.js", "dashboard-daemon-confirm.js", "dashboard-daemon-confirm-grants.js", "dashboard-daemon-bridge-frame.js", "dashboard-daemon-bridge.js", "dashboard-daemon-guide.js", "dashboard-daemon-guide-layout.js", "dashboard-daemon-guide-intro.js", "dashboard-daemon-guide-steps.js", "dashboard-rail.js", "dashboard-rail-render.js", "dashboard-rail-interactions-drag.js", "dashboard-rail-interactions.js", "dashboard-workspace-admission.js", "dashboard-rail-popovers.js", "dashboard-rail-popover-actions.js", "dashboard-rail-row-menu.js", "dashboard-rail-worktree-actions.js", "dashboard-remote-chat.js", "dashboard-rail-forget.js", "dashboard-holders-state.js", "dashboard-holders.js", "lock-pool-classic.mjs", "dashboard-locks.js", "dashboard-locks-panel.js", "dashboard-locks-view.js", "dashboard-locks-telemetry.js", "dashboard-locks-timeline.js", "dashboard-ephemeral.js", "dashboard-lead-permissions.js", "dashboard-lead-permissions-ui.js", "dashboard-lead-hero.js", "dashboard-harness-popover.js", "dashboard-lead-menu.js", "dashboard-approval-fold.js", "auth-refresh-classic.mjs", "workflow-mode-banner-classic.mjs", "dashboard-leads.js", "dashboard-leads-quota.js", "dashboard-bootstrap-prompt.js", "dashboard-harness-switch.js", "dashboard-new-session.js", "dashboard-tier-picker.js", "dashboard-session-hire.js", "http-auth-modal-classic.mjs", "http-auth-requests-model-classic.mjs", "dashboard-http-auth-requests.js", "dashboard-session-view.js", "dashboard-companion-relay-state.js", "dashboard-companion-relay.js", "dashboard-audit-window.js", "dashboard-audit-window-do.js", "dashboard-audit-window-format.js", "dashboard-audit-window-interact.js", "dashboard-audit-fetch.js", "dashboard-audit-window-events.js", "dashboard-audit.js", "dashboard-audit-plan.js", "dashboard-audit-rows.js", "dashboard-audit-rows-sync.js", "dashboard-audit-rows-pop.js", "dashboard-ide-shell.js", "dashboard-notifications.js", "dashboard-cancel-journal.js", "dashboard-drafts.js", "dashboard-drafts-store.js", "dashboard-drafts-commit-prep.js", "dashboard-drafts-commit.js", "dashboard-drafts-recovery.js", "dashboard-shell-companion.js", "dashboard-shell-host.js", "dashboard-shell-controls.js", "dashboard-shell-shortcuts.js", "dashboard-shell-bridge.js", "dashboard-mini-frame-emitter.js", "dashboard-lifecycle.js", "dashboard-runtime-update.js", "dashboard-voice-ptt.js", "dashboard-voice-ptt-actions.js", "dashboard-voice.js", "dashboard-voice-controller.js", "dashboard-voice-field.js", "dashboard-voice-native-duck.js", "dashboard-voice-native.js", "dashboard-voice-meeting.js", "dashboard-numeric-input.js", "dashboard-compaction-widget.js", "workflow-mode-ui-classic.mjs", "dashboard-onboarding-tiers.js", "harness-install-classic.mjs", "dashboard-onboarding-harness.js", "dashboard-onboarding-workflow.js", "dashboard-vrm-discovery.js", "dashboard-onboarding-vrm.js", "dashboard-onboarding-vrm-ui.js", "dashboard-onboarding-tour.js", "dashboard-onboarding-routing.js", "dashboard-onboarding-advanced.js", "dashboard-onboarding-release-notes.js", "onboarding-intro-classic.mjs", "dashboard-onboarding.js", "dashboard-onboarding-render.js"}},
		{"dashboard.css", []string{"dashboard.css", "dashboard-status.css", "dashboard-user-alert.css", "dashboard-motion.css", "dashboard-conversation.css", "dashboard-conversation-projections.css", "dashboard-composer.css", "dashboard-composer-hud.css", "dashboard-hold-confirm.css", "dashboard-router.css", "dashboard-hud-card.css", "dashboard-agpanel.css", "dashboard-composer-input.css", "dashboard-conv-trace.css", "dashboard-conv-trace-grid.css", "dashboard-conv-turns.css", "dashboard-conv-motion.css", "dashboard-composer-md.css", "dashboard-board.css", "dashboard-board-controls.css", "dashboard-preview-edit.css", "dashboard-preview-track.css", "dashboard-preview-region.css", "dashboard-board-audit.css", "dashboard-layout.css", "dashboard-layout-explorer.css", "dashboard-files-write.css", "dashboard-drawer.css", "dashboard-ticketmap.css", "dashboard-ticketmap-focus.css", "dashboard-ticketmap-date.css", "dashboard-workpanel.css", "dashboard-git.css", "dashboard-gitpage.css", "dashboard-menus.css", "dashboard-rail.css", "dashboard-rail-tree.css", "dashboard-rail-virtual.css", "dashboard-rail-overlays.css", "dashboard-rail-popovers.css", "dashboard-context-bar.css", "dashboard-session-usage.css", "dashboard-rail-leads.css", "dashboard-rail-leads-compact.css", "dashboard-approval-fold.css", "dashboard-rail-menu.css", "dashboard-harness-selector.css", "dashboard-bootstrap-prompt.css", "dashboard-gallery.css", "dashboard-gallery-dock.css", "dashboard-tasks-panel.css", "dashboard-tasks-processes.css", "dashboard-tasks-performance.css", "dashboard-tasks-drawer.css", "dashboard-gallery-launch.css", "dashboard-shader-pack-overlay.css", "dashboard-gallery-global.css", "dashboard-convo-gallery.css", "dashboard-overview.css", "dashboard-overview-agents.css", "dashboard-new-session.css", "dashboard-session-controls.css", "dashboard-session-hire.css", "dashboard-http-auth-modal.css", "dashboard-http-auth-requests.css", "dashboard-claude-import.css", "dashboard-shell.css", "dashboard-account-consent.css", "dashboard-daemon-confirm.css", "dashboard-daemon-guide.css", "dashboard-daemon-guide-steps.css", "dashboard-ide-shell.css", "dashboard-ide-shell-handles.css", "dashboard-titlebar.css", "dashboard-remote-chat.css", "dashboard-topbar-git-diff.css", "dashboard-alert-history.css", "dashboard-holders.css", "dashboard-locks-timeline.css", "dashboard-locks-detail.css", "dashboard-locks.css", "dashboard-ephemeral.css", "dashboard-audit.css", "dashboard-audit-rows.css", "dashboard-exec-hud.css", "dashboard-bg-exec-monitor.css", "dashboard-composer-ucmd.css", "dashboard-composer-ucmd-editor.css", "dashboard-voice.css", "dashboard-jank.css", "dashboard-compact.css", "dashboard-compact-composer.css", "dashboard-compact-themes.css", "dashboard-compact-delivery.css", "dashboard-compaction-widget.css", "dashboard-harness-install.css", "dashboard-onboarding.css", "dashboard-onboarding-hub.css", "dashboard-onboarding-release-notes.css", "dashboard-onboarding-intro.css", "dashboard-home-rail.css", "dashboard-command-modal.css", "dashboard-model-picker.css"}},
		{"ext-chat-drawer.css", []string{"ext-chat-drawer.css", "ext-chat-drawer-room.css", "ext-chat-drawer-mail.css", "ext-chat-drawer-threads.css"}},
		{"tracker.css", []string{"tracker.css", "tracker-items.css", "tracker-window.css", "tracker-views.css", "tracker-menus.css", "tracker-org.css"}},
		{"tracker.js", []string{"tracker.js", "tracker-org-editor.js", "tracker-org-actions.js", "tracker-view-helpers.js", "tracker-view-helpers-chips.js", "tracker-item-rows.js", "tracker-item-rows-actions.js", "tracker-panel.js", "tracker-panel-views.js", "tracker-panel-lists.js", "tracker-wiki.js", "tracker-wiki-card.js", "tracker-drawer-views.js", "tracker-window-side.js", "tracker-window.js", "tracker-forms.js", "tracker-dialogs.js", "tracker-dialogs-unregister.js", "tracker-org-dialog.js", "tracker-menu.js", "tracker-menu-assign.js", "tracker-menu-range.js", "tracker-picker.js", "tracker-picker-shell.js", "tracker-picker-render.js", "tracker-writes.js", "tracker-writes-edit.js", "tracker-registration.js", "tracker-render.js", "tracker-render-collapse.js", "tracker-search.js", "tracker-mount.js", "tracker-mount-listeners.js", "tracker-mount-org.js"}},
		{"cards.js", []string{"cards.js", "cards-toolbar.js", "cards-toolbar-swap.js", "cards-gallery.js", "cards-gallery-away.js", "cards-gallery-cursor.js", "cards-scroll.js", "cards-scroll-storage.js", "cards-view-state.js", "cards-gallery-nav.js", "cards-gallery-global.js", "cards-gallery-global-panels.js", "cards-zoom.js", "cards-unit.js", "cards-sheet.js", "cards-drag.js", "cards-convo.js", "cards-convo-strip.js", "cards-mount.js"}},
		{"preview.js", []string{"preview.js", "preview-edit-ui.js", "preview-track.js", "preview-region.js", "preview-region-scale.js", "preview-edit.js"}},
		{"files.js", []string{"files-dnd.js", "files.js", "files-arranged.js", "files-views.js", "files-search.js", "files-write.js", "files-dom.js"}},
		{"dashboard-companion.js", []string{"wb/layout-phase.js", "wb/residency-ledger.js", "wb/activity-lease.js", "dashboard-companion-builtins.js", "dashboard-companion-scenes.js", "dashboard-companion-packs.js", "dashboard-companion-focus.js", "dashboard-companion-compositor.js", "dashboard-companion-scenarios.js", "dashboard-companion-state-machine-input.js", "dashboard-companion-state-machine.js", "dashboard-companion-state-machine-recovery.js", "dashboard-companion-state-machine-lifecycle.js", "dashboard-companion-state-machine-host.js", "dashboard-companion-menu.js", "dashboard-companion-reflex.js", "dashboard-companion-guide.js", "dashboard-companion-quip.js", "dashboard-companion-alert.js", "dashboard-companion-vrm-fx.js", "dashboard-companion-vrm-studio-framing.js", "dashboard-companion-vrm-studio.js", "dashboard-companion-vrm-motion.js", "dashboard-companion-vrm-props-paint.js", "dashboard-companion-vrm-props-stickers.js", "dashboard-companion-vrm-props-models.js", "dashboard-companion-vrm-props-math.js", "dashboard-companion-vrm-props.js", "dashboard-companion-vrm-badge.js", "dashboard-companion-vrm-variants.js", "dashboard-companion-vrm-pose-beats.js", "dashboard-companion-vrm-pose.js", "dashboard-companion-vrm-ik.js", "dashboard-companion-vrm-clip.js", "dashboard-companion-clip-v2.js", "dashboard-companion-vrm-clip-solvers.js", "dashboard-companion-vrm-clip-rig-replay.js", "dashboard-companion-vrm-clip-rig.js", "dashboard-companion-vrm-spawn-atlas.js", "dashboard-companion-vrm-spawn.js", "dashboard-companion-vrm-phone-tap.js", "dashboard-companion-vrm-colead.js", "dashboard-companion-vrm-speech.js", "dashboard-companion-vrm-expr.js", "dashboard-companion-vrm-viewport-bounds.js", "dashboard-companion-vrm-viewport.js", "dashboard-companion-vrm-textures.js", "dashboard-companion-vrm-actuators.js", "dashboard-companion-vrm-avatar.js", "dashboard-companion-vrm-avatar-sync.js", "dashboard-companion-vrm-spring.js", "dashboard-companion-vrm.js", "dashboard-companion-vrm-scene.js", "dashboard-companion-messenger-md.js", "dashboard-companion-messenger-resize.js", "dashboard-companion-messenger-control.js", "dashboard-companion-messenger.js", "dashboard-companion-messenger-presence.js", "dashboard-companion-messenger-host.js", "dashboard-companion-stage-signals.js", "dashboard-companion-stage-signals-state.js", "dashboard-companion-stage-geometry.js", "dashboard-companion-stage-layout-helpers.js", "dashboard-companion-stage-layout.js", "dashboard-companion-stage-bay.js", "dashboard-weather-feed.js", "dashboard-shader-pack-feed.js", "dashboard-shader-pack-overlay.js", "dashboard-companion-stage-window.js", "dashboard-companion-stage-init.js", "dashboard-companion-stage.js", "dashboard-companion-stage-lifecycle.js"}},
		{"dashboard-companion.css", []string{"dashboard-companion.css", "dashboard-companion-quip.css", "dashboard-companion-messenger.css", "dashboard-companion-messenger-cards.css", "dashboard-companion-messenger-themes.css", "dashboard-companion-messenger-host.css", "dashboard-companion-guide.css", "dashboard-companion-window-modes.css", "dashboard-shader-pack-overlay.css"}},
		{"usage.css", []string{"usage.css", "usage-groups.css", "usage-werk.css", "usage-token-views.css"}},
		{"usage.js", []string{"usage.js", "usage-icons.js", "usage-charts.js", "usage-charts-mode.js", "usage-werk.js", "usage-werk-details.js", "usage-werk-table.js", "usage-popover-slots.js", "usage-popover-slots-rows.js", "usage-token-matrix.js", "usage-token-view-a.js", "usage-token-view-c.js", "usage-token-view-d.js", "usage-token-view-d-render.js", "usage-popover-render.js", "usage-popover.js"}},
		{"overview.js", []string{"overview-cards.js", "overview-refresh.js", "overview.js"}},
		{"rail.js", []string{"rail-layout.js", "rail-attention.js", "rail.js", "rail-sources.js"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := dashboardExpectedAssetFiles(tc.name, tc.files)
			var calls []string
			raw, err := readDashboardSource(func(name string) ([]byte, error) {
				calls = append(calls, name)
				return []byte("<" + name + ">"), nil
			}, tc.name)
			want := "<" + strings.Join(files, "><") + ">"
			if err != nil || string(raw) != want || strings.Join(calls, ",") != strings.Join(files, ",") {
				t.Fatalf("assembly = %q, %v, reads %v; want %q, reads %v", raw, err, calls, want, files)
			}
			for _, missing := range files {
				failure := errors.New("missing " + missing)
				_, err := readDashboardSource(func(name string) ([]byte, error) {
					if name == missing {
						return nil, failure
					}
					return []byte(name), nil
				}, tc.name)
				if !errors.Is(err, failure) {
					t.Errorf("missing %s: got %v", missing, err)
				}
			}
		})
	}
}

func TestCompanionPreviewCSSIsSettingsOnly(t *testing.T) {
	if slices.Contains(companionStyleFiles, "dashboard-companion-messenger-preview.css") {
		t.Fatal("dashboard-companion-messenger-preview.css must not be in companionStyleFiles")
	}
	previewRaw, err := embeddedDashboardAsset("dashboard-companion-messenger-preview.css")
	if err != nil {
		t.Fatalf("read preview CSS: %v", err)
	}
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	if strings.Contains(string(a.data.CompanionCSS), "ws-cm-popup--preview") {
		t.Error("CompanionCSS must not include dashboard-companion-messenger-preview.css")
	}
	if !strings.Contains(string(a.data.SettingsCSS), string(previewRaw)) {
		t.Error("SettingsCSS must include dashboard-companion-messenger-preview.css")
	}
}

func TestDashboardAssetSourceAssemblyIncludesExtChatAndFrameCSS(t *testing.T) {
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	wantExt, err := readDashboardSource(embeddedDashboardAsset, "ext-chat-drawer.css")
	if err != nil {
		t.Fatalf("read ext-chat-drawer.css: %v", err)
	}
	wantTracker, err := readDashboardSource(embeddedDashboardAsset, "tracker.css")
	if err != nil {
		t.Fatalf("read tracker.css: %v", err)
	}
	wantTrackerCSS := string(wantTracker) + "\n" + string(wantExt)
	if string(a.data.TrackerCSS) != wantTrackerCSS {
		t.Fatalf("TrackerCSS mismatch: got %d bytes, want %d bytes", len(a.data.TrackerCSS), len(wantTrackerCSS))
	}
	wantFrame := string(a.data.CSS) + "\n" + wantTrackerCSS
	if got := a.files[a.data.FrameCSSFile].body; got != wantFrame {
		t.Fatalf("FrameCSSFile %s mismatch: got %d bytes, want %d bytes", a.data.FrameCSSFile, len(got), len(wantFrame))
	}
}
