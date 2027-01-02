package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The daemon's pages: / lists the sessions, /s/<reply-id> shows one. Both are
// built of regions, each rendered by its own template so the page can swap
// one region at a time when an SSE update names it (sse.go). The board and
// panels regions are the static whiteboard page's own fragments
// (wswhiteboard.RenderRegions); the rest render from the view model
// (pageview.go).

//go:embed assets/dashboard.tmpl assets/dashboard-reply.tmpl assets/dashboard-wbupdate.tmpl assets/dashboard-permission.tmpl assets/dashboard-settings-catalog.json assets/dashboard.css assets/dashboard-*.css assets/dashboard.js assets/dashboard-*.js assets/sprite.svg assets/ext-chat-drawer.css assets/ext-chat-drawer-room.css assets/ext-chat-drawer-mail.css assets/ext-chat-drawer-threads.css assets/tracker.css assets/tracker-*.css assets/tracker.js assets/tracker-*.js assets/mention.js assets/capsules.js assets/capsules-*.js assets/md-parser.js assets/md-editor.js assets/ws-input.js assets/ws-input-*.js assets/toast.js assets/confirm.js assets/hold-confirm.js assets/rail-layout.js assets/rail-attention.js assets/rail.js assets/rail-sources.js assets/memo.js assets/memo-*.js assets/memo.css assets/usage.js assets/usage-*.js assets/usage.css assets/usage-*.css assets/gallery.js assets/gal-rail-preview.js assets/gal-launch.js assets/gal-launch-*.js assets/cards.js assets/cards-*.js assets/preview.js assets/preview-*.js assets/panelcard.js assets/files.js assets/files-*.js assets/terminal.js assets/terminal-*.js assets/shell.js assets/webcard.js assets/webcard-native.js assets/webframe.js assets/webinject.js assets/overview-cards.js assets/overview-refresh.js assets/overview.js assets/brand/werkschaft-dark.svg assets/brand/werkschaft-light.svg

var dashboardFS embed.FS

// These are ordered source fragments, not independently loaded scripts or
// stylesheets. Joining without separators preserves the original single IIFE,
// declaration hoisting, initialization order, CSS cascade and asset identity.
var railScriptFiles = []string{
	"rail-layout.js",
	"rail-attention.js",
	"rail.js",
	"rail-sources.js",
}

var dashboardScriptFiles = []string{
	"dashboard-desktop-caps.js",
	"dashboard.js",
	"dashboard-layout-answers.js",
	"dashboard-convo-glue.js",
	"dashboard-session-scope.js",
	"wb/layout-phase.js",
	"wb/residency-ledger.js",
	"wb/activity-lease.js",
	"dashboard-ticks.js",
	"dashboard-time-format.js",
	"dashboard-convo-scroll-core.js",
	"dashboard-convo-scroll.js",
	"dashboard-jank-core.js",
	"dashboard-jank-ingest.js",
	"dashboard-jank.js",
	"dashboard-shader-pack-feed.js",
	"dashboard-shader-pack-overlay.js",
	"dashboard-scenery-shell.js",
	"dashboard-scenery-manager.js",
	"dashboard-frontend-dump-zip.js",
	"dashboard-frontend-dump-collect-companion.js",
	"dashboard-frontend-dump-collect.js",
	"dashboard-frontend-dump-core.js",
	"dashboard-frontend-dump.js",
	"dashboard-animation.js",
	"dashboard-board-swap.js",
	"dashboard-board.js",
	"dashboard-board-json.js",
	"dashboard-board-json-apply.js",
	"dashboard-board-mount.js",
	"dashboard-board-export.js",
	"dashboard-board-staging-keep.js",
	"dashboard-board-staging.js",
	"dashboard-board-sheetkeep.js",
	"dashboard-board-virtual-state.js",
	"dashboard-board-virtual.js",
	"dashboard-board-virtual-reconcile.js",
	"dashboard-board-stub.js",
	"dashboard-board-stub-fill.js",
	"dashboard-board-gesture.js",
	"dashboard-board-gesture-frame.js",
	"dashboard-board-free-canvas.js",
	"dashboard-board-scroll.js",
	"dashboard-board-anchor.js",
	"dashboard-board-reveal.js",
	"dashboard-board-dial.js",
	"conv-date-separator-classic.mjs",
	"dashboard-conversation.js",
	"dashboard-conversation-merge.js",
	"dashboard-conversation-dates.js",
	"dashboard-conversation-residency.js",
	"dashboard-conv-navigation-history.js",
	"dashboard-conv-navigation.js",
	"dashboard-conv-rich-render.js",
	"dashboard-conv-closed.js",
	"dashboard-conv-actions.js",
	"dashboard-icapsule-pop.js",
	"dashboard-wbupdate-state.js",
	"dashboard-wbupdate-cards.js",
	"conv-motion-classic.mjs",
	"dashboard-conv-motion.js",
	"dashboard-conv-motion-engine.js",
	"dashboard-conv-motion-spawns.js",
	"dashboard-bundles.js",
	"dashboard-hud.js",
	"dashboard-hud-tooltip.js",
	"dashboard-composer.js",
	"dashboard-composer-references.js",
	"dashboard-composer-input.js",
	"dashboard-composer-images.js",
	"dashboard-composer-textrefs.js",
	"dashboard-composer-textfiles.js",
	"dashboard-composer-binfiles.js",
	"dashboard-composer-pickers.js",
	"dashboard-composer-highlight.js",
	"dashboard-composer-selections-scope.js",
	"dashboard-composer-selections.js",
	"dashboard-composer-selections-frames.js",
	"dashboard-composer-send.js",
	"dashboard-composer-delivery.js", "dashboard-composer-outbox-bubble.js",
	"session-controls-classic.mjs",
	"dashboard-whiteboard-only.js",
	"dashboard-composer-exec.js",
	"dashboard-composer-exec-model.js",
	"dashboard-composer-ucmd-editor.js",
	"dashboard-composer-ucmd-card.js",
	"dashboard-composer-ucmd-card-drawer.js",
	"dashboard-composer-ucmd.js",
	"dashboard-composer-ucmd-render.js",
	"dashboard-composer-restore.js",
	"dashboard-composer-status.js",
	"dashboard-composer-status-actions.js",
	"dashboard-cron.js",
	"dashboard-exec-hud.js",
	"dashboard-exec-hud-render.js",
	"dashboard-exec-hud-peek.js",
	"dashboard-exec-hud-peek-output.js",
	"dashboard-bg-exec-monitor-state.js",
	"dashboard-bg-exec-monitor.js",
	"dashboard-composer-keyboard.js",
	"dashboard-actions.js",
	"dashboard-drawer.js",
	"dashboard-ticketmap.js",
	"dashboard-ticketmap-ui.js",
	"dashboard-ticketmap-lifecycle.js",
	"dashboard-ticketmap-viewb.js",
	"dashboard-ticketmap-viewb-layout.js",
	"dashboard-ticketmap-geom.js",
	"dashboard-ticketmap-date.js",
	"dashboard-ticketmap-graph.js",
	"dashboard-ticketmap-graph-render.js",
	"dashboard-workpanel.js",
	"dashboard-frame-inline.js",
	"dashboard-frame-cap.js",
	"dashboard-panel-freeze.js",
	"dashboard-frames.js",
	"dashboard-frames-nav.js",
	"dashboard-frames-remount.js",
	"dashboard-conversation-frames.js",
	"dashboard-git-log.js",
	"dashboard-git.js",
	"dashboard-gitpage.js",
	"dashboard-gitpage-wt.js",
	"dashboard-tracker.js",
	"dashboard-tracker-palette.js",
	"dashboard-tracker-support.js",
	"dashboard-stream-input.js",
	"dashboard-stream.js",
	"dashboard-stream-patches.js",
	"dashboard-stream-reload.js",
	"dashboard-stream-connect.js",
	"dashboard-session-swap.js",
	"dashboard-session-reset.js",
	"dashboard-daemon-confirm.js",
	"dashboard-daemon-confirm-grants.js",
	"dashboard-daemon-bridge-frame.js",
	"dashboard-daemon-bridge.js",
	"dashboard-daemon-guide.js",
	"dashboard-daemon-guide-layout.js",
	"dashboard-daemon-guide-intro.js",
	"dashboard-daemon-guide-steps.js",
	"dashboard-rail.js",
	"dashboard-rail-render.js",
	"dashboard-rail-interactions-drag.js",
	"dashboard-rail-interactions.js",
	"dashboard-workspace-admission.js",
	"dashboard-rail-popovers.js",
	"dashboard-rail-popover-actions.js",
	"dashboard-rail-row-menu.js",
	"dashboard-rail-worktree-actions.js",
	"dashboard-remote-chat.js",
	"dashboard-rail-forget.js",
	"dashboard-holders-state.js",
	"dashboard-holders.js",
	"lock-pool-classic.mjs",
	"dashboard-locks.js",
	"dashboard-locks-panel.js",
	"dashboard-locks-view.js",
	"dashboard-locks-telemetry.js",
	"dashboard-locks-timeline.js",
	"dashboard-ephemeral.js",
	"dashboard-lead-permissions.js",
	"dashboard-lead-permissions-ui.js",
	"dashboard-lead-hero.js",
	"dashboard-harness-popover.js",
	"dashboard-lead-menu.js",
	"dashboard-approval-fold.js",
	"auth-refresh-classic.mjs",
	"workflow-mode-banner-classic.mjs",
	"dashboard-leads.js",
	"dashboard-leads-quota.js",
	"dashboard-bootstrap-prompt.js",
	"dashboard-harness-switch.js",
	"dashboard-new-session.js",
	"dashboard-tier-picker.js",
	"dashboard-session-hire.js",
	"http-auth-modal-classic.mjs",
	"http-auth-requests-model-classic.mjs",
	"dashboard-http-auth-requests.js",
	"dashboard-session-view.js",
	"dashboard-companion-relay-state.js",
	"dashboard-companion-relay.js",
	"dashboard-audit-window.js",
	"dashboard-audit-window-do.js",
	"dashboard-audit-window-format.js",
	"dashboard-audit-window-interact.js",
	"dashboard-audit-fetch.js",
	"dashboard-audit-window-events.js",
	"dashboard-audit.js",
	"dashboard-audit-plan.js",
	"dashboard-audit-rows.js",
	"dashboard-audit-rows-sync.js",
	"dashboard-audit-rows-pop.js",
	"dashboard-ide-shell.js",
	"dashboard-notifications.js",
	"dashboard-cancel-journal.js",
	"dashboard-drafts.js",
	"dashboard-drafts-store.js",
	"dashboard-drafts-commit-prep.js",
	"dashboard-drafts-commit.js",
	"dashboard-drafts-recovery.js",
	"dashboard-shell-companion.js",
	"dashboard-shell-host.js",
	"dashboard-shell-controls.js",
	"dashboard-shell-shortcuts.js",
	"dashboard-shell-bridge.js",
	"dashboard-mini-frame-emitter.js",
	"dashboard-native-browser.js",
	"dashboard-lifecycle.js",
	"dashboard-runtime-update.js",
	"dashboard-voice-ptt.js",
	"dashboard-voice-ptt-actions.js",
	"dashboard-voice.js",
	"dashboard-voice-controller.js",
	"dashboard-voice-field.js",
	"dashboard-voice-native-duck.js",
	"dashboard-voice-native.js",
	"dashboard-voice-meeting.js",
	"dashboard-numeric-input.js",
	"dashboard-compaction-widget.js",
	"workflow-mode-ui-classic.mjs",
	"dashboard-onboarding-tiers.js",
	"harness-install-classic.mjs",
	"dashboard-onboarding-harness.js",
	"dashboard-onboarding-workflow.js",
	"dashboard-vrm-discovery.js",
	"dashboard-onboarding-vrm.js",
	"dashboard-onboarding-vrm-ui.js",
	"dashboard-onboarding-tour.js",
	"dashboard-onboarding-routing.js",
	"dashboard-onboarding-advanced.js",
	"dashboard-onboarding-release-notes.js",
	"onboarding-intro-classic.mjs",
	"dashboard-onboarding.js",
	"dashboard-onboarding-render.js",
}

var companionScriptFiles = []string{
	"wb/layout-phase.js",
	"wb/residency-ledger.js",
	"wb/activity-lease.js",
	"dashboard-companion-builtins.js",
	"dashboard-companion-scenes.js",
	"dashboard-companion-packs.js",
	"dashboard-companion-focus.js",
	"dashboard-companion-compositor.js",
	"dashboard-companion-scenarios.js",
	"dashboard-companion-state-machine-input.js",
	"dashboard-companion-state-machine.js",
	"dashboard-companion-state-machine-recovery.js",
	"dashboard-companion-state-machine-lifecycle.js",
	"dashboard-companion-state-machine-host.js",
	"dashboard-companion-menu.js",
	"dashboard-companion-reflex.js",
	"dashboard-companion-guide.js",
	"dashboard-companion-quip.js",
	"dashboard-companion-alert.js",
	"dashboard-companion-vrm-fx.js",
	"dashboard-companion-vrm-studio-framing.js",
	"dashboard-companion-vrm-studio.js",
	"dashboard-companion-vrm-motion.js",
	"dashboard-companion-vrm-props-paint.js",
	"dashboard-companion-vrm-props-stickers.js",
	"dashboard-companion-vrm-props-models.js",
	"dashboard-companion-vrm-props-math.js",
	"dashboard-companion-vrm-props.js",
	"dashboard-companion-vrm-badge.js",
	"dashboard-companion-vrm-variants.js",
	"dashboard-companion-vrm-pose-beats.js",
	"dashboard-companion-vrm-pose.js",
	"dashboard-companion-vrm-ik.js",
	"dashboard-companion-vrm-clip.js",
	"dashboard-companion-clip-v2.js",
	"dashboard-companion-vrm-clip-solvers.js",
	"dashboard-companion-vrm-clip-rig-replay.js",
	"dashboard-companion-vrm-clip-rig.js",
	"dashboard-companion-vrm-spawn-atlas.js",
	"dashboard-companion-vrm-spawn.js",
	"dashboard-companion-vrm-phone-tap.js",
	"dashboard-companion-vrm-colead.js",
	"dashboard-companion-vrm-speech.js",
	"dashboard-companion-vrm-expr.js",
	"dashboard-companion-vrm-viewport-bounds.js",
	"dashboard-companion-vrm-viewport.js",
	"dashboard-companion-vrm-textures.js",
	"dashboard-companion-vrm-actuators.js",
	"dashboard-companion-vrm-avatar.js",
	"dashboard-companion-vrm-avatar-sync.js",
	"dashboard-companion-vrm-spring.js", "dashboard-companion-vrm.js", "dashboard-companion-vrm-scene.js",
	"dashboard-companion-messenger-md.js",
	"dashboard-companion-messenger-resize.js",
	"dashboard-companion-messenger-control.js",
	"dashboard-companion-messenger.js",
	"dashboard-companion-messenger-presence.js",
	"dashboard-companion-messenger-host.js",
	"dashboard-companion-stage-signals.js",
	"dashboard-companion-stage-signals-state.js",
	"dashboard-companion-stage-geometry.js",
	"dashboard-companion-stage-layout-helpers.js",
	"dashboard-companion-stage-layout.js",
	"dashboard-companion-stage-bay.js",
	"dashboard-weather-feed.js",
	"dashboard-shader-pack-feed.js",
	"dashboard-shader-pack-overlay.js",
	"dashboard-companion-stage-window.js",
	"dashboard-companion-stage-init.js",
	"dashboard-companion-stage.js",
	"dashboard-companion-stage-lifecycle.js",
}

var companionStyleFiles = []string{
	"dashboard-companion.css",
	"dashboard-companion-quip.css",
	"dashboard-companion-messenger.css",
	"dashboard-companion-messenger-cards.css",
	"dashboard-companion-messenger-themes.css",
	"dashboard-companion-messenger-host.css",
	"dashboard-companion-guide.css",
	"dashboard-companion-window-modes.css",
	"dashboard-shader-pack-overlay.css",
}

var dashboardStyleFiles = []string{
	"dashboard.css",
	"dashboard-status.css",
	"dashboard-user-alert.css",
	"dashboard-motion.css",
	"dashboard-conversation.css",
	"dashboard-conversation-projections.css",
	"dashboard-composer.css",
	"dashboard-composer-hud.css",
	"dashboard-hold-confirm.css",
	"dashboard-router.css",
	"dashboard-hud-card.css",
	"dashboard-agpanel.css",
	"dashboard-composer-input.css",
	"dashboard-conv-trace.css",
	"dashboard-conv-trace-grid.css",
	"dashboard-conv-turns.css",
	"dashboard-conv-motion.css",
	"dashboard-composer-md.css",
	"dashboard-board.css",
	"dashboard-board-controls.css",
	"dashboard-preview-edit.css",
	"dashboard-webcard-native.css",
	"dashboard-preview-track.css",
	"dashboard-preview-region.css",
	"dashboard-board-audit.css",
	"dashboard-layout.css",
	"dashboard-layout-explorer.css",
	"dashboard-files-write.css",
	"dashboard-drawer.css",
	"dashboard-ticketmap.css",
	"dashboard-ticketmap-focus.css",
	"dashboard-ticketmap-date.css",
	"dashboard-workpanel.css",
	"dashboard-git.css",
	"dashboard-gitpage.css",
	"dashboard-menus.css",
	"dashboard-rail.css",
	"dashboard-rail-tree.css",
	"dashboard-rail-virtual.css",
	"dashboard-rail-overlays.css",
	"dashboard-rail-popovers.css",
	"dashboard-context-bar.css",
	"dashboard-session-usage.css",
	"dashboard-rail-leads.css",
	"dashboard-rail-leads-compact.css",
	"dashboard-approval-fold.css",
	"dashboard-rail-menu.css",
	"dashboard-harness-selector.css",
	"dashboard-bootstrap-prompt.css",
	"dashboard-gallery.css",
	"dashboard-gallery-dock.css",
	"dashboard-tasks-panel.css",
	"dashboard-tasks-processes.css",
	"dashboard-tasks-performance.css",
	"dashboard-tasks-drawer.css",
	"dashboard-gallery-launch.css",
	"dashboard-shader-pack-overlay.css",
	"dashboard-gallery-global.css",
	"dashboard-convo-gallery.css",
	"dashboard-overview.css",
	"dashboard-overview-agents.css",
	"dashboard-new-session.css",
	"dashboard-session-controls.css",
	"dashboard-session-hire.css",
	"dashboard-http-auth-modal.css",
	"dashboard-http-auth-requests.css",
	"dashboard-claude-import.css",
	"dashboard-shell.css",
	"dashboard-account-consent.css",
	"dashboard-daemon-confirm.css",
	"dashboard-daemon-guide.css",
	"dashboard-daemon-guide-steps.css",
	"dashboard-ide-shell.css",
	"dashboard-ide-shell-handles.css",
	"dashboard-titlebar.css",
	"dashboard-remote-chat.css",
	"dashboard-topbar-git-diff.css",
	"dashboard-alert-history.css",
	"dashboard-holders.css",
	"dashboard-locks-timeline.css",
	"dashboard-locks-detail.css",
	"dashboard-locks.css",
	"dashboard-ephemeral.css",
	"dashboard-audit.css",
	"dashboard-audit-rows.css",
	"dashboard-exec-hud.css",
	"dashboard-bg-exec-monitor.css",
	"dashboard-composer-ucmd.css",
	"dashboard-composer-ucmd-editor.css",
	"dashboard-voice.css",
	"dashboard-jank.css",
	"dashboard-compact.css",
	"dashboard-compact-composer.css",
	"dashboard-compact-themes.css",
	"dashboard-compact-delivery.css",
	"dashboard-compaction-widget.css",
	"dashboard-harness-install.css",
	"dashboard-onboarding.css",
	"dashboard-onboarding-hub.css",
	"dashboard-onboarding-release-notes.css",
	"dashboard-onboarding-intro.css",
	"dashboard-home-rail.css",
	"dashboard-command-modal.css",
	"dashboard-model-picker.css",
}

var extChatDrawerStyleFiles = []string{
	"ext-chat-drawer.css",
	"ext-chat-drawer-room.css",
	"ext-chat-drawer-mail.css",
	"ext-chat-drawer-threads.css",
}

var trackerStyleFiles = []string{
	"tracker.css",
	"tracker-items.css",
	"tracker-window.css",
	"tracker-views.css",
	"tracker-menus.css",
	"tracker-org.css",
}

var trackerScriptFiles = []string{
	"tracker.js",
	"tracker-org-editor.js",
	"tracker-org-actions.js",
	"tracker-view-helpers.js",
	"tracker-view-helpers-chips.js",
	"tracker-item-rows.js",
	"tracker-item-rows-actions.js",
	"tracker-panel.js",
	"tracker-panel-views.js",
	"tracker-panel-lists.js",
	"tracker-wiki.js",
	"tracker-wiki-card.js",
	"tracker-drawer-views.js",
	"tracker-window-side.js",
	"tracker-window.js",
	"tracker-forms.js",
	"tracker-dialogs.js",
	"tracker-dialogs-unregister.js",
	"tracker-org-dialog.js",
	"tracker-menu.js",
	"tracker-menu-assign.js",
	"tracker-menu-range.js",
	"tracker-picker.js",
	"tracker-picker-shell.js",
	"tracker-picker-render.js",
	"tracker-writes.js",
	"tracker-writes-edit.js",
	"tracker-registration.js",
	"tracker-render.js",
	"tracker-render-collapse.js",
	"tracker-search.js",
	"tracker-mount.js",
	"tracker-mount-listeners.js",
	"tracker-mount-org.js",
}

var usageStyleFiles = []string{
	"usage.css",
	"usage-groups.css",
	"usage-werk.css",
	"usage-token-views.css",
}

var usageScriptFiles = []string{
	"usage.js",
	"usage-icons.js",
	"usage-charts.js",
	"usage-charts-mode.js",
	"usage-werk.js",
	"usage-werk-details.js",
	"usage-werk-table.js",
	"usage-popover-slots.js",
	"usage-popover-slots-rows.js",
	"usage-token-matrix.js",
	"usage-token-view-a.js",
	"usage-token-view-c.js",
	"usage-token-view-d.js",
	"usage-token-view-d-render.js",
	"usage-popover-render.js",
	"usage-popover.js",
}

var overviewScriptFiles = []string{
	"overview-cards.js",
	"overview-refresh.js",
	"overview.js",
}

var cardsScriptFiles = []string{
	"cards.js",
	"cards-toolbar.js",
	"cards-toolbar-swap.js",
	"cards-gallery.js", "cards-gallery-away.js", "cards-gallery-cursor.js", "cards-scroll.js", "cards-scroll-storage.js", "cards-view-state.js",
	"cards-gallery-nav.js",
	"cards-gallery-global.js",
	"cards-gallery-global-panels.js",
	"cards-zoom.js",
	"cards-unit.js",
	"cards-sheet.js",
	"cards-drag.js",
	"cards-convo.js", "cards-convo-strip.js", "cards-mount.js",
}

var previewScriptFiles = []string{
	"preview.js",
	"preview-edit-ui.js",
	"preview-track.js",
	"preview-region.js",
	"preview-region-scale.js",
	"preview-edit.js",
}

var filesScriptFiles = []string{
	"files-dnd.js",
	"files.js",
	"files-arranged.js",
	"files-views.js",
	"files-search.js",
	"files-write.js",
	"files-dom.js",
}

// Region names. The session page's regions in order; the index page has one.
//
// The conversation is two regions inside one scroll wrapper: entries (the
// finished messages of the live view, which the page merges by entry name
// and never re-renders) and convlive (the streaming reply, the approval or
// activity line, the held messages), which a streaming tick changes alone.
// The status band is two regions inside the composer: ctx (the context bar
// above the message box) and sline (the line below it). The composer also
// holds cmds, the slash commands the session's adapter runs, as hidden data
// the page's command picker reads; empty when the adapter reports none.
const (
	regionHead     = "head"
	regionTree     = "tree"
	regionEntries  = "entries"
	regionConvLive = "convlive"
	regionCtx      = "ctx"
	regionCmds     = "cmds"
	regionGit      = "git"
	regionSLine    = "sline"
	regionBoard    = "board"
	regionPanels   = "panels"
	regionSessions = "sessions"
	// regionMode is a pseudo-region with no element: its value is the page
	// mode, and a change tells the page that its layout no longer fits.
	regionMode = "mode"
)

// sessionRegions lists the regions a session page in mode holds.
func sessionRegions(mode string) []string {
	if mode == modeLive {
		return []string{regionHead, regionGit, regionTree, regionEntries, regionConvLive, regionCtx, regionCmds, regionSLine, regionBoard, regionPanels}
	}
	if mode == modeHistory {
		return []string{regionHead, regionGit, regionEntries, regionBoard, regionPanels}
	}
	return []string{regionHead, regionGit, regionBoard, regionPanels}
}

type dashboardAssets struct {
	generation uint64
	// tmpl is the default language's template set, parsed eagerly at build
	// so a broken dashboard template fails startup. tmpls is a lazy memo of
	// non-default locales, parsed on first request under tmplMu from the
	// retained source and icons; it stays empty until a locale is asked
	// for, so an idle daemon retains one template AST instead of eleven.
	// Test fixtures may pre-seed tmpls (with no source) and keep using it.
	tmpl          *template.Template
	tmplMu        sync.Mutex
	tmpls         map[string]*template.Template
	tmplSource    string
	tmplIcons     map[string]bool
	data          pageAssetsData
	files         map[string]dashboardFile
	wbFormParts   []scriptPart
	wbViewerParts []scriptPart
	trackerParts  []scriptPart
	mentionParts  []scriptPart
	memoParts     []scriptPart
	usageParts    []scriptPart
	overviewParts []scriptPart
	cardsParts    []scriptPart
	filesParts    []scriptPart
	terminalParts []scriptPart
	webParts      []scriptPart
	// frameSpans are compact Go-byte spans over the retained frame script
	// body (see framePartSpan). The parts slices above are build-only
	// staging: buildFrameFiles captures these spans, then drops them.
	frameSpans         []framePartSpan
	tierRoutingCSS     string
	recoveryDumpScript string
	tierRoutingScript  string
}

type dashboardFile struct {
	body  string
	ctype string
}

// templateFor is the template set that renders in lang. Only an exact
// table code gets its own set; the default code and every unsupported
// string (mixed-case codes included) render the default set, lock-free.
// A non-default locale parses lazily under tmplMu and is memoized by its
// exact code. A locale whose source fails to parse falls back to the
// default set, as does a fixture with no retained source and no
// pre-seeded set for the locale.
func (a *dashboardAssets) templateFor(lang string) *template.Template {
	if lang == wsi18n.Default || !wsi18n.Supported(lang) {
		return a.tmpl
	}
	a.tmplMu.Lock()
	defer a.tmplMu.Unlock()
	if t, ok := a.tmpls[lang]; ok && t != nil {
		return t
	}
	if a.tmplSource == "" {
		return a.tmpl
	}
	// Clone only on this cold parse: the memo key and the funcs captured
	// by the parsed set must not pin a caller's backing buffer.
	code := strings.Clone(lang)
	t, err := parseDashboardTemplate(code, a.tmplSource, a.tmplIcons)
	if err != nil {
		return a.tmpl
	}
	if a.tmpls == nil {
		a.tmpls = make(map[string]*template.Template)
	}
	a.tmpls[code] = t
	return t
}

// parseDashboardTemplate parses source as "dashboard.tmpl" under the
// root "dashboard", with lang's page funcs bound.
func parseDashboardTemplate(lang, source string, icons map[string]bool) (*template.Template, error) {
	t := template.New("dashboard").Funcs(pageFuncs(lang, icons))
	if _, err := t.New("dashboard.tmpl").Parse(source); err != nil {
		return nil, err
	}
	return t, nil
}

// pageAssetsData is what a page template inlines.
type pageAssetsData struct {
	CSS                 template.CSS
	Script              template.JS
	InlineScript        template.JS
	InlineSourceURL     template.JS
	InlineScriptFile    string
	ScriptSourceMap     template.JS
	ScriptFile          string // Content-addressed page script for fresh session frames.
	FrameSourceMapFile  string
	FrameWhiteboardFile string
	FrameCSSFile        string
	FrameScriptFile     string
	FrameXtermFile      string
	FrameTermFile       string
	FrameWebFile        string
	FrameSelectFile     string
	// CaptureScript installs the console/error ring before recovery controls and reporting, inlined
	// first in shell and index heads; FrameCaptureFile is its immutable copy for session frames.
	CaptureScript           template.JS
	RecoveryDumpFile        string
	FrameCaptureFile        string
	FrameI18nFiles          map[string]string
	SettingsCSS             template.CSS
	SettingsScript          template.JS
	SettingsCatalog         template.JS
	TransferFile            string
	AppearanceFontsFile     string
	LegacyNoticeFile        string
	HarnessInstructionsFile string
	ExtChatFile             string
	SettingsCSSFile         string
	SettingsScriptFile      string
	SettingsI18nFiles       map[string]string
	TierRoutingCSSFile      string
	TierRoutingScriptFile   string
	TierRoutingI18nFiles    map[string]string
	Sprite                  template.HTML
	WhiteboardCSS           template.CSS
	WhiteboardSprite        template.HTML
	FormScript              template.JS
	AnswersScript           template.JS
	MermaidInit             template.JS
	MermaidFile             string
	MathInit                template.JS
	KaTeXFile               string
	ViewerScript            template.JS
	// SelectAllScript is shared with standalone whiteboards, separate from
	// the assembled dashboard script and loaded once in every page kind.
	SelectAllScript template.JS
	// TrackerCSS and TrackerScript are the tracker renderer (tracker.js),
	// which dashboard.js mounts when the daemon serves the tracker routes.
	TrackerCSS    template.CSS
	TrackerScript template.JS
	// MentionScript is the @ file-mention popup module (mention.js), which
	// the session page's composer attaches.
	MentionScript template.JS
	// ToastScript is the shared toast stack (toast.js, window.WsToast),
	// inlined ahead of the tracker and page scripts that both use it.
	ToastScript template.JS
	// ConfirmScript handles modal confirmation and installs its Escape handler
	// before the page shortcuts in every dashboard document.
	ConfirmScript template.JS
	// HoldConfirmScript provides the reusable 1.5s press-and-hold confirmation
	// controller (hold-confirm.js, window.WsHoldConfirm).
	HoldConfirmScript template.JS
	// RailScript is the session rail's browser-side state (rail.js,
	// window.WsRail): per-session drafts, stars, and the rail's own
	// toggles, which the session page's script uses.
	RailScript  template.JS
	MemoScript  template.JS
	UsageScript template.JS
	// ShellScript is the iframe shell's pure helpers (shell.js,
	// window.WsShell): the frame LRU, the paths a shell frames, and the
	// shell-frame message shapes, which the shell and its frames both load.
	ShellScript     template.JS
	CompanionScript template.JS
	CompanionCSS    template.CSS
	// CompanionVrmFile is the content-hashed filename of the lazy-loaded pure-VRM
	// runtime ES module (/s/<CompanionVrmFile>); never inlined into dashboard.tmpl.
	CompanionVrmFile       string
	StageWindowFile        string
	SceneFiles             map[string]string
	TextFileScript         template.JS
	TextFileFile           string
	WrefHoverFile          string
	TopbarGitDiffFile      string
	WbUpdateOverflowFile   string
	ContextBarFile         string
	SessionUsageFile       string
	RailFolderDropFile     string
	RailSessionMigrateFile string
	RailHistoryFile        string
	RailVirtualGroupsFile  string
	ClaudeImportPickerFile string
	BoardAuditFile         string
	LockTraceFile          string
	BoardJSONFile          string
	GallerySceneryFile     string
	RemoteChatFile         string
	UserAlertFile          string
	UpdatesPopoverFile     string
	AlarmCommandFile       string
	PreviewRegionFile      string
	AlertHistoryFile       string
	TasksPanelFile         string
	EphemeralAuditFile     string
	// CardsScript is the board card framework (cards.js, window.WsCards),
	// led by its paged docking gallery's pure model (gallery.js,
	// window.WsGallery),
	// PreviewScript its file preview kind (preview.js, window.WsPreview),
	// and FilesScript the conversation column's file explorer (files.js,
	// window.WsFiles); LucideSprite holds the vendored icons they draw
	// (lucide.go). A session page loads them before its own script, which
	// mounts them.
	OverviewScript template.JS
	CardsScript    template.JS
	PreviewScript  template.JS
	PanelScript    template.JS
	FilesScript    template.JS

	// CardScrollStoreScript installs the owner in the shell head before frames.
	CardScrollStoreScript template.JS

	// TerminalScript is the terminal card kind (terminal.js,
	// window.WsTerm), which only a page that offers terminals carries
	// (sessionPageData.Terminal).
	TerminalScript template.JS
	// WebScript is the web card kind (webcard-native.js, window.WsWebNative,
	// then webcard.js, window.WsWeb), which
	// only a page asked for by a browser on this machine carries
	// (sessionPageData.SysOpen).
	WebScript template.JS
	// XtermCSS is the vendored terminal emulator's stylesheet, which a
	// page that offers terminals inlines (sessionPageData.Terminal).
	XtermCSS     template.CSS
	LucideSprite template.HTML
	// Logo is the Werkschaft lockup the index page centres (the landing):
	// both theme variants inline, the stylesheet showing the one that reads
	// on the page's theme (dlogo-d on dark, dlogo-l on light).
	Logo         template.HTML
	TitlebarLogo template.HTML
	// ID is the assets' identity (assetID), which the page roots carry
	// (data-assets) and every stream sends first (sse.go), so an open page
	// can tell that the daemon now serves different assets than it runs.
	ID string `json:"-"`
}

var (
	liveDashboard       wsdevassets.Cache[*dashboardAssets]
	dashboardAssetsOnce sync.Once
	loadedDashboard     *dashboardAssets
	dashboardAssetsErr  error

	symbolPattern = regexp.MustCompile(`<symbol id="i-([a-z0-9-]+)"`)
)

// loadDashboardAssets returns the dashboard assets. The embedded copy is
// built once; live builds are shared per content revision, including failures.
// A failed edit retains the same root's last-good compiled output.
func loadDashboardAssets() (*dashboardAssets, error) {
	return loadDashboardAssetsFor(wsdevassets.Current())
}

// dashboardBuildHook is a test seam after capture, before any live build reads.
var dashboardBuildHook func(*wsdevassets.Snapshot)

func loadDashboardAssetsFor(snap *wsdevassets.Snapshot) (*dashboardAssets, error) {
	if root := snap.Root; root != nil {
		return liveDashboard.Load(snap, func() (*dashboardAssets, error) {
			if dashboardBuildHook != nil {
				dashboardBuildHook(snap)
			}
			return buildDashboardAssets(snap, func(name string) ([]byte, error) {
				if name == "wb/layout-phase.js" {
					return wswhiteboard.LayoutPhaseScriptFor(snap)
				}
				if name == "wb/residency-ledger.js" {
					return wswhiteboard.ResidencyLedgerScriptFor(snap)
				}
				if name == "wb/activity-lease.js" {
					return wswhiteboard.ActivityLeaseScriptFor(snap)
				}
				return root.ReadFile(devAssetDir + "/" + name)
			})
		}, liveBuildReporter(snap))
	}
	dashboardAssetsOnce.Do(func() {
		loadedDashboard, dashboardAssetsErr = buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	})
	return loadedDashboard, dashboardAssetsErr
}

func embeddedDashboardAsset(name string) ([]byte, error) {
	if name == "wb/layout-phase.js" {
		return wswhiteboard.LayoutPhaseScriptFor(wsdevassets.Embedded())
	}
	if name == "wb/residency-ledger.js" {
		return wswhiteboard.ResidencyLedgerScriptFor(wsdevassets.Embedded())
	}
	if name == "wb/activity-lease.js" {
		return wswhiteboard.ActivityLeaseScriptFor(wsdevassets.Embedded())
	}
	// Logical dashboard sources include this generated fragment as well as
	// static files. Direct source readers must use the same embedded bytes.
	if name == "lock-pool-classic.mjs" || name == authRefreshModule || name == workflowModeBannerModule || name == workflowModeUIModule || name == harnessInstallModule || name == onboardingIntroModule || name == convMotionCoreModule || name == convDateSeparatorModule || name == sessionControlsModule || name == httpAuthModalModule || name == httpAuthRequestsModelModule {
		raw, err := generatedAssetFrom(nil, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return raw, err
	}
	return dashboardFS.ReadFile("assets/" + name)
}

// devAssetDir is where the dashboard assets live under a dev source root.
const devAssetDir = "internal/wsdashboard/assets"

// sessionControlsModule registers the shared panel before its classic consumers.
const sessionControlsModule = "session-controls-classic.mjs"

// httpAuthModalModule is the classic build of frontend/src/http-auth-modal.ts:
// the shared owner HTTP auth registration modal behind
// window.openHTTPAuthRegistration, loaded by the dashboard frame (lead
// request cards, Forge) and the Settings page.
const httpAuthModalModule = "http-auth-modal-classic.mjs"

// httpAuthRequestsModelModule is the classic build of
// frontend/src/http-auth-requests-model.ts (window.WsHTTPAuthModel): the pure
// rules behind the Settings HTTP Auth Store panel and the dashboard lead
// secret request cards.
const httpAuthRequestsModelModule = "http-auth-requests-model-classic.mjs"

// macWordNavModule is the compiled classic-script build of the macOS word
// navigation module the mention bundle carries ahead of the capsule editor.
const macWordNavModule = "macos-word-nav-classic.mjs"

// voiceChunkerModule is the compiled classic-script build of the silence-chunked
// voice capture helpers (window.WsVoiceChunker) the mention bundle carries for
// the classic voice fragments.
const voiceChunkerModule = "voice-chunker-classic.mjs"

// overviewAgentsModule exposes the related-agent controller to classic pages.
const overviewAgentsModule = "overview-agents-classic.mjs"

// harnessBinaryPickerModule exposes the typed CLI binary picker helpers
// (window.WsHarnessBinaryPicker) ahead of the classic Account picker fragment.
const harnessBinaryPickerModule = "harness-binary-picker-classic.mjs"
const harnessInstallModule = "harness-install-classic.mjs"

// filesSortGroupModule exposes pure sorting and date grouping to classic Files scripts.
const filesSortGroupModule = "files-sort-group-classic.mjs"

// cardOpenModule opens the cards agents ask for (window.WsCardOpen). Without it
// the page does not opt in to card opens.
const cardOpenModule = "card-open-classic.mjs"

// companionLauncherModule exposes the draggable floating launcher geometry,
// storage and drag controller (window.WsCompanionLauncher) ahead of the
// classic messenger host fragment.
const companionLauncherModule = "companion-launcher-classic.mjs"

// recoveryBannerModule exposes the early non-intrusive recovery banner
// (window.WsFrontendRecoveryBanner) synchronously after dashboard-frontend-capture.js.
const recoveryBannerModule = "recovery-banner-classic.mjs"
const frontendRecoveryModule = "frontend-recovery-classic.mjs"

// workflowModeUIModule exposes the shared workflow.mode snapshot helpers,
// non-git fallback badge, and Home Page 0 selector (window.WsWorkflowModeUI)
// ahead of onboarding in dashboardScriptFiles and ahead of settings/tier
// consumers in dashboardSettingsScriptFiles.
const workflowModeUIModule = "workflow-mode-ui-classic.mjs"

// onboardingIntroModule registers the player before Home builds its TOC.
const onboardingIntroModule = "onboarding-intro-classic.mjs"

func safeInlineScriptFragment(raw string) string {
	script := strings.TrimSpace(normalizeInlineScript(raw))
	if script == "" || strings.Contains(script, "]]>") ||
		strings.Contains(script, "<!--") || strings.Contains(strings.ToLower(script), "</script") {
		return ""
	}
	return script
}

// readWithWordNav serves the optional classic frontend bundles from the
// generated modules and treats a missing build as an empty script, as a
// checkout without the frontend build ships no other generated module either.
func readWithWordNav(read func(string) ([]byte, error)) func(string) ([]byte, error) {
	return readWithWordNavFor(wsdevassets.Current(), read)
}
func readWithWordNavFor(snap *wsdevassets.Snapshot, read func(string) ([]byte, error)) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if name != "lock-pool-classic.mjs" && name != "command-shortcut-classic.mjs" && name != "mini-frame-bridge-classic.mjs" && name != "command-modal-classic.mjs" && name != macWordNavModule && name != voiceChunkerModule && name != overviewAgentsModule && name != harnessInstallModule && name != harnessBinaryPickerModule && name != filesSortGroupModule && name != cardOpenModule && name != companionLauncherModule && name != hudExecBadgesModule && name != execHudModelModule && name != hudCardModule && name != cardScrollStoreModule && name != globalDockingModule && name != bundleBadgeModule && name != tierPinsModule && name != modelPickerModule && name != sessionHireModelModule && name != cronCapsuleModelModule && name != routerStackModule && name != authRefreshModule && name != workflowModeBannerModule && name != workflowModeUIModule && name != onboardingIntroModule && name != convMotionCoreModule && name != convDateSeparatorModule && name != sessionControlsModule && name != httpAuthModalModule && name != httpAuthRequestsModelModule && name != recoveryBannerModule && name != frontendRecoveryModule && name != "companion-remote-toggle.mjs" {
			return read(name)
		}
		raw, err := generatedAssetFor(snap, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return raw, err
	}
}

// buildDashboardAssets reads every dashboard asset by file name through read
// and parses the template for each language.
func buildDashboardAssets(snap *wsdevassets.Snapshot, read func(name string) ([]byte, error)) (*dashboardAssets, error) {
	// Resolve generated fragments from the captured build snapshot before both
	// logical source assembly and source-map assembly; never read assets/*.mjs.
	sourceRead := readWithWordNavFor(snap, read)
	type sourceResult struct {
		raw []byte
		err error
	}
	sources := map[string]sourceResult{}
	read = func(name string) ([]byte, error) {
		if result, ok := sources[name]; ok {
			return result.raw, result.err
		}
		raw, err := sourceRead(name)
		sources[name] = sourceResult{raw, err}
		return raw, err
	}
	var err error
	get := func(name string) string {
		if err != nil {
			return ""
		}
		var raw []byte
		raw, err = readDashboardSource(read, name)
		return string(raw)
	}
	optional := func(name string) string {
		if err != nil {
			return ""
		}
		raw, readErr := read(name)
		if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
			err = readErr
		}
		return string(raw)
	}
	wb, wbFormFrags, wbViewerFrags, werr := wswhiteboard.PageAssetsAndFragmentsFor(snap)
	if werr != nil {
		return nil, werr
	}
	mermaidName, _ := wswhiteboard.MermaidAsset()
	katexName, _ := wswhiteboard.KaTeXAsset()
	asset := func(name string, data []byte, assetErr error) (string, []byte) {
		if err == nil && assetErr != nil {
			err = assetErr
		}
		return name, data
	}
	companionVrmName, _ := CompanionVrmAsset()
	companionStageWindowName, _ := asset(companionStageWindowAssetFor(snap))
	textFileName, textFileScript := asset(textFileAssetFor(snap))
	ephemeralAuditName, _ := asset(ephemeralAuditAssetFor(snap))
	remoteChatName, _ := asset(remoteChatAssetFor(snap))
	userAlertName, _ := asset(userAlertAssetFor(snap))
	updatesPopoverName, _ := asset(updatesPopoverAssetFor(snap))
	alarmCommandName, _ := asset(alarmCommandAssetFor(snap))
	previewRegionName, _ := asset(previewRegionAssetFor(snap))
	alertHistoryName, _ := asset(alertHistoryAssetFor(snap))
	tasksPanelName, _ := asset(tasksPanelAssetFor(snap))
	wrefHoverName, _ := asset(wrefHoverAssetFor(snap))
	topbarGitDiffName, _ := asset(topbarGitDiffAssetFor(snap))
	wbupdateOverflowName, _ := asset(wbupdateOverflowAssetFor(snap))
	contextBarName, _ := asset(contextBarAssetFor(snap))
	sessionUsageName, _ := asset(sessionUsageModalAssetFor(snap))
	railFolderDropName, _ := asset(railFolderDropAssetFor(snap))
	railSessionMigrateName, _ := asset(railSessionMigrateAssetFor(snap))
	railHistoryName, _ := asset(railHistoryAssetFor(snap))
	railVirtualGroupsName, _ := asset(railVirtualGroupsAssetFor(snap))
	claudeImportPickerName, _ := asset(claudeImportPickerAssetFor(snap))
	boardAuditName, _ := asset(boardAuditAssetFor(snap))
	lockTraceName, _ := asset(lockTraceAssetFor(snap))
	boardJSONName, _ := asset(boardJSONAssetFor(snap))
	gallerySceneryName, _ := asset(gallerySceneryAssetFor(snap))
	settingsTransferName, _ := asset(settingsTransferAssetFor(snap))
	appearanceFontsName, _ := asset(appearanceFontsAssetFor(snap))
	settingsLegacyNoticeName, _ := asset(settingsProjectNoticeAssetFor(snap))
	settingsHarnessInstructionsName, _ := asset(settingsHarnessInstructionsAssetFor(snap))
	extChatName, _ := asset(extChatDrawerAssetFor(snap))
	sceneFiles, sceneErr := companionSceneFilesFor(snap)
	if err != nil {
		return nil, err
	}
	if sceneErr != nil {
		return nil, sceneErr
	}
	lucide, lerr := lucideSprite()
	if lerr != nil {
		return nil, lerr
	}
	commandScripts, commandErr := optionalGeneratedCommandScripts(snap, read)
	if commandErr != nil {
		return nil, commandErr
	}
	scriptBytes, sourceMap, smErr := assembleDashboardScripts(readWithCaptureSerializationFor(snap, read))
	if smErr != nil {
		return nil, smErr
	}
	sourceMapJSON, smMarshalErr := json.Marshal(sourceMap)
	if smMarshalErr != nil {
		return nil, smMarshalErr
	}
	trackerParts, trackerJoined, tErr := readNamedScriptParts(readWithWordNavFor(snap, read), append([]string{commandShortcutModule}, trackerScriptFiles...), "")
	if tErr != nil {
		return nil, tErr
	}
	mentionParts, mentionJoined, mErr := readNamedScriptParts(readWithWordNavFor(snap, read), dashboardMentionScriptFiles, "\n")
	if mErr != nil {
		return nil, mErr
	}
	overviewLeadParts, overviewLeadJoined, ovLeadErr := readNamedScriptParts(readWithWordNavFor(snap, read), dashboardOverviewLeadScriptFiles, "\n;\n")
	if ovLeadErr != nil {
		return nil, ovLeadErr
	}
	overviewFragParts, overviewFragJoined, ovFragErr := readNamedScriptParts(read, overviewScriptFiles, "")
	if ovFragErr != nil {
		return nil, ovFragErr
	}
	overviewParts := make([]scriptPart, 0, len(overviewLeadParts)+1+len(overviewFragParts))
	overviewParts = append(overviewParts, overviewLeadParts...)
	overviewJoined := overviewFragJoined
	if len(overviewLeadParts) > 0 && len(overviewFragParts) > 0 {
		overviewParts = append(overviewParts, scriptPart{content: "\n;\n"})
		overviewJoined = overviewLeadJoined + "\n;\n" + overviewFragJoined
	} else if len(overviewLeadParts) > 0 {
		overviewJoined = overviewLeadJoined
	}
	overviewParts = append(overviewParts, overviewFragParts...)
	harnessBinaryPickerRaw, hbErr := readWithWordNavFor(snap, read)(harnessBinaryPickerModule)
	if hbErr != nil {
		return nil, hbErr
	}
	harnessBinaryPickerScript := string(harnessBinaryPickerRaw)
	badgeJS, tbErr := readWithWordNavFor(snap, read)(bundleBadgeModule)
	if tbErr != nil {
		return nil, tbErr
	}
	tierPinsJS, tpErr := readWithWordNavFor(snap, read)(tierPinsModule)
	if tpErr != nil {
		return nil, tpErr
	}
	modelPickerJS, mpErr := readWithWordNavFor(snap, read)(modelPickerModule)
	if mpErr != nil {
		return nil, mpErr
	}
	httpAuthModalJS, haErr := readWithWordNavFor(snap, read)(httpAuthModalModule)
	if haErr != nil {
		return nil, haErr
	}
	httpAuthModelJS, hamErr := readWithWordNavFor(snap, read)(httpAuthRequestsModelModule)
	if hamErr != nil {
		return nil, hamErr
	}
	workflowModeUIJS, wmUIErr := readWithWordNavFor(snap, read)(workflowModeUIModule)
	if wmUIErr != nil {
		return nil, wmUIErr
	}
	companionLauncherJS, clErr := readWithWordNavFor(snap, read)(companionLauncherModule)
	if clErr != nil {
		return nil, clErr
	}
	usageParts, usageJoined, uErr := readNamedScriptParts(read, usageScriptFiles, "")
	if uErr != nil {
		return nil, uErr
	}
	cardsLeadParts, cardsLeadJoined, cErr := readNamedScriptParts(readWithWordNavFor(snap, read), dashboardCardsLeadScriptFiles, "\n;\n")
	if cErr != nil {
		return nil, cErr
	}
	var cardScrollStoreScript string
	for _, part := range cardsLeadParts {
		if part.file == cardScrollStoreModule {
			cardScrollStoreScript = part.content
			break
		}
	}
	cardsFragParts, cardsFragJoined, cfErr := readNamedScriptParts(read, cardsScriptFiles, "")
	if cfErr != nil {
		return nil, cfErr
	}
	cardsParts := make([]scriptPart, 0, len(cardsLeadParts)+1+len(cardsFragParts))
	cardsParts = append(cardsParts, cardsLeadParts...)
	cardsParts = append(cardsParts, scriptPart{content: "\n;\n"})
	cardsParts = append(cardsParts, cardsFragParts...)
	cardsJoined := cardsLeadJoined + "\n;\n" + cardsFragJoined
	filesParts, filesJoined, fErr := readNamedScriptParts(readWithWordNavFor(snap, read), append([]string{filesSortGroupModule, cardOpenModule}, filesScriptFiles...), "")
	if fErr != nil {
		return nil, fErr
	}
	memoParts, memoJoined, memoErr := readNamedScriptParts(read, []string{"memo-markdown.js", "memo.js"}, "\n;\n")
	if memoErr != nil {
		return nil, memoErr
	}
	terminalParts, terminalJoined, termErr := readNamedScriptParts(read, []string{"terminal-helpers.js", "terminal.js"}, "\n;\n")
	if termErr != nil {
		return nil, termErr
	}
	webParts, webJoined, webErr := readNamedScriptParts(read, dashboardWebScriptFiles, "\n;\n")
	if webErr != nil {
		return nil, webErr
	}
	wbFormParts := make([]scriptPart, len(wbFormFrags))
	for i, frag := range wbFormFrags {
		wbFormParts[i] = scriptPart{file: frag.File, content: frag.Body, generated: frag.Generated, wb: true}
	}
	wbViewerParts := make([]scriptPart, len(wbViewerFrags))
	for i, frag := range wbViewerFrags {
		wbViewerParts[i] = scriptPart{file: frag.File, content: frag.Body, generated: frag.Generated, wb: true}
	}
	captureScript := get("dashboard-frontend-capture.js")
	for _, name := range []string{recoveryBannerModule, frontendRecoveryModule} {
		if part := safeInlineScriptFragment(optional(name)); part != "" {
			captureScript += "\n;\n" + part
		}
	}
	script := string(scriptBytes)
	a := &dashboardAssets{
		generation:     snap.Gen,
		wbFormParts:    wbFormParts,
		wbViewerParts:  wbViewerParts,
		trackerParts:   trackerParts,
		mentionParts:   mentionParts,
		memoParts:      memoParts,
		usageParts:     usageParts,
		overviewParts:  overviewParts,
		cardsParts:     cardsParts,
		filesParts:     filesParts,
		terminalParts:  terminalParts,
		webParts:       webParts,
		tierRoutingCSS: get("dashboard-settings-tiers-tokens.css") + "\n" + get("dashboard-settings-tiers.css") + "\n" + get("dashboard-settings-tiers-graph.css") + "\n" + get("dashboard-settings-tiers-bundle.css"),
		recoveryDumpScript: "(function () {\n" + dashboardJoinedScript(get, nil, []string{"dashboard-frontend-dump-zip.js", "dashboard-frontend-dump-collect-companion.js", "dashboard-frontend-dump-collect.js", "dashboard-frontend-dump-core.js"}, "\n;\n") + `
window.WsRecoveryDump = { run: function () {
  return Promise.resolve().then(function () {
    var root = window.document.documentElement;
    if (window !== window.top || !root || !root.hasAttribute("data-sysopen")) {
      throw new Error("Frontend dump is not permitted");
    }
    return WsFrontendDump.run(window);
  });
} };
})();`,
		tierRoutingScript: dashboardJoinedScript(get, map[string]string{bundleBadgeModule: string(badgeJS), tierPinsModule: string(tierPinsJS)}, dashboardTierRoutingScriptFiles, "\n;\n"),
		data: pageAssetsData{
			CardScrollStoreScript: template.JS(cardScrollStoreScript),

			CSS:                     template.CSS(get("dashboard.css") + "\n" + get("memo.css") + "\n" + get("usage.css")),
			Script:                  template.JS(script),
			InlineScript:            template.JS(normalizeInlineScript(script)),
			InlineScriptFile:        sourceMap.InlineScriptFile,
			ScriptSourceMap:         template.JS(sourceMapJSON),
			Sprite:                  template.HTML(strings.TrimSpace(get("sprite.svg"))),
			TrackerCSS:              template.CSS(get("tracker.css") + "\n" + get("ext-chat-drawer.css")),
			TrackerScript:           template.JS(trackerJoined),
			MentionScript:           template.JS(mentionJoined),
			CaptureScript:           template.JS(captureScript),
			ToastScript:             template.JS(get("toast.js")),
			ConfirmScript:           template.JS(get("confirm.js")),
			HoldConfirmScript:       template.JS(get("hold-confirm.js")),
			RailScript:              template.JS(get("rail.js")),
			MemoScript:              template.JS(memoJoined),
			UsageScript:             template.JS(usageJoined),
			ShellScript:             template.JS(dashboardJoinedScript(get, map[string]string{"command-shortcut-classic.mjs": commandScripts}, dashboardShellScriptFiles, "\n;\n")),
			CompanionScript:         template.JS(dashboardCompanionPageScript(get, string(companionLauncherJS))),
			CompanionCSS:            template.CSS(get("dashboard-companion.css")),
			CompanionVrmFile:        companionVrmName,
			StageWindowFile:         companionStageWindowName,
			SceneFiles:              sceneFiles,
			TextFileScript:          template.JS(textFileScript),
			TextFileFile:            textFileName,
			EphemeralAuditFile:      ephemeralAuditName,
			RemoteChatFile:          remoteChatName,
			UserAlertFile:           userAlertName,
			UpdatesPopoverFile:      updatesPopoverName,
			AlarmCommandFile:        alarmCommandName,
			PreviewRegionFile:       previewRegionName,
			AlertHistoryFile:        alertHistoryName,
			TasksPanelFile:          tasksPanelName,
			WrefHoverFile:           wrefHoverName,
			TopbarGitDiffFile:       topbarGitDiffName,
			WbUpdateOverflowFile:    wbupdateOverflowName,
			ContextBarFile:          contextBarName,
			SessionUsageFile:        sessionUsageName,
			RailFolderDropFile:      railFolderDropName,
			RailSessionMigrateFile:  railSessionMigrateName,
			RailHistoryFile:         railHistoryName,
			RailVirtualGroupsFile:   railVirtualGroupsName,
			ClaudeImportPickerFile:  claudeImportPickerName,
			BoardAuditFile:          boardAuditName,
			LockTraceFile:           lockTraceName,
			BoardJSONFile:           boardJSONName,
			GallerySceneryFile:      gallerySceneryName,
			TransferFile:            settingsTransferName,
			AppearanceFontsFile:     appearanceFontsName,
			LegacyNoticeFile:        settingsLegacyNoticeName,
			HarnessInstructionsFile: settingsHarnessInstructionsName,
			ExtChatFile:             extChatName,
			SettingsCSS:             template.CSS(get("dashboard-settings-transfer.css") + "\n" + get("dashboard-settings.css") + "\n" + get("dashboard-settings-sections.css") + "\n" + get("dashboard-settings-legacy-notice.css") + "\n" + get("dashboard-settings-harness-instructions.css") + "\n" + get("dashboard-settings-search.css") + "\n" + optional("dashboard-settings-extras.css") + "\n" + get("dashboard-settings-tiers-tokens.css") + "\n" + get("dashboard-settings-tiers.css") + "\n" + get("dashboard-settings-tiers-graph.css") + "\n" + get("dashboard-settings-tiers-bundle.css") + "\n" + get("dashboard-settings-preferences.css") + "\n" + get("dashboard-harness-install.css") + "\n" + get("dashboard-settings-account.css") + "\n" + get("dashboard-settings-account-native.css") + "\n" + get("dashboard-settings-adapters.css") + "\n" + get("dashboard-settings-voice.css") + "\n" + get("dashboard-settings-companion.css") + "\n" + get("dashboard-settings-extensions.css") + "\n" + get("dashboard-settings-about.css") + "\n" + get("dashboard-companion-messenger.css") + "\n" + get("dashboard-companion-messenger-preview.css") + "\n" + get("dashboard-companion-messenger-themes.css") + "\n" + get("dashboard-settings-weather.css") + "\n" + get("dashboard-settings-appearance-shader-dev.css") + "\n" + get("dashboard-settings-appearance.css") + "\n" + get("dashboard-compaction-widget.css") + "\n" + get("dashboard-http-auth-modal.css") + "\n" + get("dashboard-settings-http-auth.css")),
			SettingsScript:          template.JS(dashboardJoinedScript(get, map[string]string{workflowModeUIModule: string(workflowModeUIJS), bundleBadgeModule: string(badgeJS), tierPinsModule: string(tierPinsJS), modelPickerModule: string(modelPickerJS), httpAuthModalModule: string(httpAuthModalJS), httpAuthRequestsModelModule: string(httpAuthModelJS), harnessBinaryPickerModule: harnessBinaryPickerScript, "dashboard-settings-extras.js": optional("dashboard-settings-extras.js")}, dashboardSettingsScriptFiles, "\n;\n")),
			SettingsCatalog:         template.JS(get("dashboard-settings-catalog.json")),
			OverviewScript:          template.JS(overviewJoined),
			CardsScript:             template.JS(cardsJoined),
			PreviewScript:           template.JS(get("preview.js")),
			PanelScript:             template.JS(get("panelcard.js")),
			FilesScript:             template.JS(filesJoined),
			TerminalScript:          template.JS(terminalJoined),
			WebScript:               template.JS(webJoined),
			XtermCSS:                xtermStyle(),
			LucideSprite:            lucide,
			TitlebarLogo:            desktopTitlebarLogo(get("brand/werkschaft-light.svg")),
			Logo:                    template.HTML(`<span class="dlogo-d">` + strings.TrimSpace(get("brand/werkschaft-dark.svg")) + `</span><span class="dlogo-l">` + strings.TrimSpace(get("brand/werkschaft-light.svg")) + `</span>`),
			WhiteboardCSS:           wb.CSS,
			WhiteboardSprite:        wb.Sprite,
			FormScript:              wb.FormScript,
			AnswersScript:           wb.AnswersScript,
			MermaidInit:             wb.MermaidInit,
			MermaidFile:             mermaidName,
			MathInit:                wb.MathInit,
			KaTeXFile:               katexName,
			ViewerScript:            wb.ViewerScript,
			SelectAllScript:         wb.SelectAllScript,
		}}
	source := dashboardTemplateSource(get)
	if err != nil {
		return nil, err
	}
	icons := map[string]bool{}
	for _, sprite := range []string{string(a.data.Sprite), string(wb.Sprite)} {
		for _, m := range symbolPattern.FindAllStringSubmatch(sprite, -1) {
			icons[m[1]] = true
		}
	}
	a.buildFrameFiles()
	a.data.ID = assetID(a.data, source)
	// Only the default locale parses eagerly, so a broken dashboard
	// template still fails the build; other locales parse lazily in
	// templateFor from the retained source and icons.
	tmpl, err := parseDashboardTemplate(wsi18n.Default, source, icons)
	if err != nil {
		return nil, err
	}
	a.tmpl = tmpl
	a.tmplSource = source
	a.tmplIcons = icons
	return a, nil
}

func dashboardTemplateSource(get func(string) string) string {
	return get("dashboard.tmpl") + get("dashboard-reply.tmpl") + get("dashboard-wbupdate.tmpl") + get("dashboard-permission.tmpl")
}

// assetID is the content hash of everything a dashboard page inlines: the
// asset data (every inlined script, stylesheet, and sprite), the template
// source, and every language's client string table. It is a content hash, not
// the build time, so a daemon replacement that leaves the assets unchanged
// keeps it; and it covers every language alike, so a page and its stream
// agree whatever language each was rendered in. With dev assets on it follows
// the files read for the build, so a page and the stream it opens disagree
// only while a file changed in between, and the reload converges.
//
// The bytes stream straight into the hash in the order the old materializing
// payload built them (JSON, source, then each language's script), so the
// identity is unchanged while no combined copy is retained. Marshal, not an
// Encoder: Encode would append a newline the payload never had.
func assetID(data pageAssetsData, source string) string {
	// InlineScript is derived from Script, and ScriptSourceMap carries the
	// hash of its exact normalized bytes. Avoid encoding that large copy twice.
	data.InlineScript = ""
	raw, _ := json.Marshal(data)
	h := sha256.New()
	_, _ = h.Write(raw)
	_, _ = io.WriteString(h, source)
	for _, l := range wsi18n.Languages() {
		_, _ = io.WriteString(h, string(wsi18n.Script(l.Code)))
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

type settingsGear struct{ Scope, Target, Worktree string }

type settingsPageData struct {
	Assets     pageAssetsData
	Theme      string
	HasAccount bool
	XtermFile  string
}

func renderSettingsPage(lang, theme string, hasAccount bool, xtermFile string) (string, error) {
	return renderSettingsPageFor(wsdevassets.Current(), lang, theme, hasAccount, xtermFile)
}

func renderSettingsPageFor(snap *wsdevassets.Snapshot, lang, theme string, hasAccount bool, xtermFile string) (string, error) {
	assets, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = assets.templateFor(lang).ExecuteTemplate(&buf, "config-settings", settingsPageData{Assets: assets.data, Theme: theme, HasAccount: hasAccount, XtermFile: xtermFile})
	return buf.String(), err
}
