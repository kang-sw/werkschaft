const fs = require('node:fs');
const path = require('node:path');

// Read the same ordered fragments as Go, without introducing separators.
function readAssetSource(pkg, name) {
  const root = path.resolve(__dirname, '../..', pkg);
  const read = name => {
    if (pkg === "wsdashboard" && (name === "wb/layout-phase.js" || name === "wb/residency-ledger.js" || name === "wb/activity-lease.js")) return fs.readFileSync(path.join(root, "../wswhiteboard/assets", name.slice(3)), "utf8").replace(/\r\n/g, "\n");
    // Match embeddedDashboardAsset's generated fragment and no-build fallback.
    if (pkg === 'wsdashboard' && (name === 'lock-pool-classic.mjs' || name === 'auth-refresh-classic.mjs' || name === 'workflow-mode-banner-classic.mjs' || name === 'workflow-mode-ui-classic.mjs' || name === 'harness-install-classic.mjs' || name === 'onboarding-intro-classic.mjs' || name === 'conv-motion-classic.mjs' || name === 'conv-date-separator-classic.mjs' || name === 'session-controls-classic.mjs' || name === 'http-auth-modal-classic.mjs' || name === 'http-auth-requests-model-classic.mjs')) {
      try {
        return fs.readFileSync(path.join(root, 'assets/generated', name), 'utf8').replace(/\r\n/g, '\n');
      } catch (err) {
        if (err.code === 'ENOENT') return '';
        throw err;
      }
    }
    return fs.readFileSync(path.join(root, 'assets', name), 'utf8').replace(/\r\n/g, '\n');
  };
  const declarations = {
    'wsdashboard/rail.js': ['pages.go', 'railScriptFiles'],
    'wsdashboard/dashboard.js': ['pages.go', 'dashboardScriptFiles'],
    'wsdashboard/dashboard.css': ['pages.go', 'dashboardStyleFiles'],
    'wsdashboard/ext-chat-drawer.css': ['pages.go', 'extChatDrawerStyleFiles'],
    'wsdashboard/tracker.css': ['pages.go', 'trackerStyleFiles'],
    'wsdashboard/tracker.js': ['pages.go', 'trackerScriptFiles'],
    'wsdashboard/usage.css': ['pages.go', 'usageStyleFiles'],
    'wsdashboard/usage.js': ['pages.go', 'usageScriptFiles'],
    'wsdashboard/overview.js': ['pages.go', 'overviewScriptFiles'],
    'wsdashboard/cards.js': ['pages.go', 'cardsScriptFiles'],
    'wsdashboard/preview.js': ['pages.go', 'previewScriptFiles'],
    'wsdashboard/files.js': ['pages.go', 'filesScriptFiles'],
    'wswhiteboard/page.css': ['render_assets.go', 'pageStyleFiles'],
    'wswhiteboard/stream.js': ['render_assets.go', 'pageStreamFiles'],
    'wswhiteboard/ws-view.css': ['render_assets.go', 'wsViewStyleFiles'],
    'wswhiteboard/board-popup-composer.js': ['render_assets.go', 'boardPopupComposerFiles'],
    'wswhiteboard/topic-reply-bar.js': ['render_assets.go', 'topicReplyBarFiles'],
    'wswhiteboard/pill.js': ['render_assets.go', 'pillFiles'],
  };
  const fragments = {"usage-charts.js": ["usage-charts.js", "usage-charts-mode.js"], "usage-popover-slots.js": ["usage-popover-slots.js", "usage-popover-slots-rows.js"], "usage-popover.js": ["usage-popover-render.js", "usage-popover.js"], "dashboard-settings.css": ["dashboard-settings.css", "dashboard-settings-sections.css"], "dashboard-locks.css": ["dashboard-locks-timeline.css", "dashboard-locks-detail.css", "dashboard-locks.css"], "dashboard-companion-rig-studio-stage-gizmos.js": ["dashboard-companion-rig-studio-stage-gizmos-input.js", "dashboard-companion-rig-studio-stage-gizmos.js"], "dashboard-companion-rig-studio-stage.js": ["dashboard-companion-rig-studio-stage-playback.js", "dashboard-companion-rig-studio-stage.js"], "dashboard-companion-rig-studio.js": ["dashboard-companion-rig-studio-pack.js", "dashboard-companion-rig-studio.js"], "dashboard-ticketmap.css": ["dashboard-ticketmap.css", "dashboard-ticketmap-focus.css"], "dashboard-board.css": ["dashboard-board.css", "dashboard-board-controls.css"], "dashboard-rail.css": ["dashboard-rail.css", "dashboard-rail-tree.css"], "dashboard-conv-trace.css": ["dashboard-conv-trace.css", "dashboard-conv-trace-grid.css"], "dashboard-conversation.css": ["dashboard-conversation.css", "dashboard-conversation-projections.css"], "dashboard-composer.css": ["dashboard-composer.css", "dashboard-composer-hud.css"], "dashboard-layout.css": ["dashboard-layout.css", "dashboard-layout-explorer.css"], "dashboard-gallery.css": ["dashboard-gallery.css", "dashboard-gallery-dock.css"], "dashboard-rail-leads.css": ["dashboard-rail-leads.css", "dashboard-rail-leads-compact.css"], "dashboard-ide-shell.css": ["dashboard-ide-shell.css", "dashboard-ide-shell-handles.css"], "dashboard-board-virtual.js": ["dashboard-board-virtual-state.js", "dashboard-board-virtual.js", "dashboard-board-virtual-reconcile.js"], "dashboard-companion-state-machine.js": ["dashboard-companion-state-machine.js", "dashboard-companion-state-machine-recovery.js", "dashboard-companion-state-machine-lifecycle.js", "dashboard-companion-state-machine-host.js"], "dashboard-drafts.js": ["dashboard-drafts.js","dashboard-drafts-store.js","dashboard-drafts-commit-prep.js","dashboard-drafts-commit.js","dashboard-drafts-recovery.js"], "dashboard-conversation.js": ["dashboard-conversation.js", "dashboard-conversation-merge.js", "dashboard-conversation-dates.js", "dashboard-conversation-residency.js"], "dashboard-stream.js": ["dashboard-stream.js", "dashboard-stream-patches.js", "dashboard-stream-reload.js", "dashboard-stream-connect.js"], "dashboard-conv-motion.js": ["dashboard-conv-motion.js", "dashboard-conv-motion-engine.js", "dashboard-conv-motion-spawns.js"], "dashboard-ticketmap.js": ["dashboard-ticketmap.js", "dashboard-ticketmap-ui.js", "dashboard-ticketmap-lifecycle.js"], "dashboard-ticketmap-graph.js": ["dashboard-ticketmap-graph.js", "dashboard-ticketmap-graph-render.js"], "dashboard-leads.js": ["dashboard-leads.js", "dashboard-leads-quota.js"], "tracker-panel.js": ["tracker-panel.js", "tracker-panel-views.js", "tracker-panel-lists.js"], "tracker-wiki.js": ["tracker-wiki.js", "tracker-wiki-card.js"], "tracker-render.js": ["tracker-render.js", "tracker-render-collapse.js", "tracker-search.js"], "tracker-forms.js": ["tracker-forms.js", "tracker-dialogs.js", "tracker-dialogs-unregister.js", "tracker-org-dialog.js"], "tracker-writes.js": ["tracker-writes.js", "tracker-writes-edit.js"], "tracker-mount.js": ["tracker-mount.js", "tracker-mount-listeners.js", "tracker-mount-org.js"], "tracker-picker.js": ["tracker-picker.js", "tracker-picker-shell.js", "tracker-picker-render.js"], "tracker-menu.js": ["tracker-menu.js", "tracker-menu-assign.js", "tracker-menu-range.js"], "dashboard-rail-popovers.js": ["dashboard-rail-popovers.js", "dashboard-rail-popover-actions.js", "dashboard-rail-row-menu.js", "dashboard-rail-worktree-actions.js"], "dashboard-audit-window.js": ["dashboard-audit-window.js", "dashboard-audit-window-do.js", "dashboard-audit-window-format.js", "dashboard-audit-window-interact.js"], "dashboard-audit.js": ["dashboard-audit-fetch.js", "dashboard-audit-window-events.js", "dashboard-audit.js"], "dashboard-audit-rows.js": ["dashboard-audit-rows.js", "dashboard-audit-rows-sync.js", "dashboard-audit-rows-pop.js"], "dashboard-jank.js": ["dashboard-jank-core.js", "dashboard-jank-ingest.js", "dashboard-jank.js"], "dashboard-board.js": ["dashboard-board-swap.js", "dashboard-board.js"], "dashboard-board-json.js": ["dashboard-board-json.js", "dashboard-board-json-apply.js"], "dashboard-board-staging.js": ["dashboard-board-staging-keep.js", "dashboard-board-staging.js"], "dashboard-board-stub.js": ["dashboard-board-stub.js", "dashboard-board-stub-fill.js"], "dashboard-board-gesture.js": ["dashboard-board-gesture.js", "dashboard-board-gesture-frame.js"]};
  Object.assign(fragments, {
    "capsules.js": ["capsules-helpers.js", "capsules-render.js", "capsules.js"],
    "ws-input.js": ["ws-input-helpers.js", "ws-input.js"],
    "gal-launch.js": ["gal-launch-helpers.js", "gal-launch.js"],
  });
  Object.assign(fragments, {
    "dashboard-daemon-confirm.js": ["dashboard-daemon-confirm.js", "dashboard-daemon-confirm-grants.js"],
    "dashboard-daemon-bridge.js": ["dashboard-daemon-bridge-frame.js", "dashboard-daemon-bridge.js"],
    "dashboard-holders.js": ["dashboard-holders-state.js", "dashboard-holders.js"],
  });
  Object.assign(fragments, {
    "dashboard-locks.js": ["dashboard-locks.js", "dashboard-locks-panel.js"],
    "dashboard-git.js": ["dashboard-git-log.js", "dashboard-git.js"],
    "dashboard-hud.js": ["dashboard-hud.js", "dashboard-hud-tooltip.js"],
    "cards-gallery-global.js": ["cards-gallery-global.js", "cards-gallery-global-panels.js"],
  });
  Object.assign(fragments, {
    "preview-region.js": ["preview-region.js", "preview-region-scale.js"],
  });
  Object.assign(fragments, {
    "cards-toolbar.js": ["cards-toolbar.js", "cards-toolbar-swap.js"],
    "cards-gallery.js": ["cards-gallery.js", "cards-gallery-away.js"],
    "tracker-view-helpers.js": ["tracker-view-helpers.js", "tracker-view-helpers-chips.js"],
  });
  Object.assign(fragments, {
    "dashboard-companion-stage.js": ["dashboard-companion-stage-init.js", "dashboard-companion-stage.js", "dashboard-companion-stage-lifecycle.js"],
    "dashboard-companion-stage-layout.js": ["dashboard-companion-stage-layout-helpers.js", "dashboard-companion-stage-layout.js"],
    "dashboard-companion-stage-signals.js": ["dashboard-companion-stage-signals.js", "dashboard-companion-stage-signals-state.js"],
    "dashboard-companion-relay.js": ["dashboard-companion-relay-state.js", "dashboard-companion-relay.js"],
    "dashboard-companion-vrm.js": ["dashboard-companion-vrm.js", "dashboard-companion-vrm-scene.js"],
    "dashboard-companion-vrm-avatar.js": ["dashboard-companion-vrm-avatar.js", "dashboard-companion-vrm-avatar-sync.js"],
    "dashboard-companion-vrm-clip-rig.js": ["dashboard-companion-vrm-clip-rig-replay.js", "dashboard-companion-vrm-clip-rig.js"],
    "dashboard-companion-vrm-studio.js": ["dashboard-companion-vrm-studio-framing.js", "dashboard-companion-vrm-studio.js"],
    "terminal.js": ["terminal-helpers.js", "terminal.js"],
    "memo.js": ["memo-markdown.js", "memo.js"],
    "dashboard-frontend-dump-collect.js": ["dashboard-frontend-dump-collect-companion.js", "dashboard-frontend-dump-collect.js"],
    "dashboard-voice-native.js": ["dashboard-voice-native-duck.js", "dashboard-voice-native.js"],
    "dashboard-voice-ptt.js": ["dashboard-voice-ptt.js", "dashboard-voice-ptt-actions.js"],
    "dashboard-voice.js": ["dashboard-voice.js", "dashboard-voice-controller.js"],
    "dashboard-onboarding-vrm.js": ["dashboard-onboarding-vrm.js", "dashboard-onboarding-vrm-ui.js"],
    "dashboard-onboarding.js": ["dashboard-onboarding.js", "dashboard-onboarding-render.js"],
  });
  Object.assign(fragments, {
    "dashboard-scenery-manager.js": ["dashboard-scenery-shell.js", "dashboard-scenery-manager.js"],
    "dashboard-shell-bridge.js": ["dashboard-shell-shortcuts.js", "dashboard-shell-bridge.js"],
  });
  Object.assign(fragments, {
    "dashboard-composer-delivery.js": ["dashboard-composer-send.js", "dashboard-composer-delivery.js"],
    "dashboard-composer-exec.js": ["dashboard-composer-exec.js", "dashboard-composer-exec-model.js"],
    "dashboard-composer-selections.js": ["dashboard-composer-selections-scope.js", "dashboard-composer-selections.js", "dashboard-composer-selections-frames.js"],
    "dashboard-composer-status.js": ["dashboard-composer-status.js", "dashboard-composer-status-actions.js"],
    "dashboard-composer-ucmd.js": ["dashboard-composer-ucmd.js", "dashboard-composer-ucmd-render.js"],
    "dashboard-composer-ucmd-card.js": ["dashboard-composer-ucmd-card.js", "dashboard-composer-ucmd-card-drawer.js"],
    "dashboard-bg-exec-monitor.js": ["dashboard-bg-exec-monitor-state.js", "dashboard-bg-exec-monitor.js"],
    "dashboard-exec-hud.js": ["dashboard-exec-hud.js", "dashboard-exec-hud-render.js"],
    "dashboard-exec-hud-peek.js": ["dashboard-exec-hud-peek.js", "dashboard-exec-hud-peek-output.js"],
    "dashboard-rail.js": ["dashboard-rail.js", "dashboard-rail-render.js"],
    "dashboard-rail-interactions.js": ["dashboard-rail-interactions-drag.js", "dashboard-rail-interactions.js"],
    "dashboard-lead-permissions.js": ["dashboard-lead-permissions.js", "dashboard-lead-permissions-ui.js"],
  });
  Object.assign(fragments, {
    "dashboard-convo-scroll.js": ["dashboard-convo-scroll-core.js", "dashboard-convo-scroll.js"],
    "dashboard-conv-navigation.js": ["dashboard-conv-navigation-history.js", "dashboard-conv-navigation.js"],
    "dashboard-ticketmap-viewb.js": ["dashboard-ticketmap-viewb.js", "dashboard-ticketmap-viewb-layout.js"],
    "dashboard-frames.js": ["dashboard-frames.js", "dashboard-frames-nav.js", "dashboard-frames-remount.js"],
  });
  if (pkg === 'wsdashboard' && fragments[name]) return fragments[name].map(n => fs.readFileSync(path.join(root, 'assets', n), 'utf8').replace(/\r\n/g, '\n')).join('');
  const wswhiteboardFragments = {
    'page-stream.css': ['page-stream.css', 'page-stream-paired.css'],
    'page-items.css': ['page-items.css', 'page-items-status.css'],
    'stream-navigation.js': ['stream-navigation.js', 'stream-navigation-init.js'],
    'stream-view.js': ['stream-view.js', 'stream-view-owner.js'],
  };
  if (pkg === 'wswhiteboard' && wswhiteboardFragments[name]) return wswhiteboardFragments[name].map(n => read(n)).join('');
  const declaration = declarations[pkg + '/' + name];
  if (!declaration) return read(name);
  const [file, variable] = declaration;
  const go = fs.readFileSync(path.join(root, file), 'utf8').replace(/\r\n/g, '\n');
  const match = go.match(new RegExp('var ' + variable + ' = \\[\\]string\\{([^}]*)\\}'));
  if (!match) throw new Error(file + ' has no explicit ' + variable + ' string list');
  const entries = [...match[1].matchAll(/"([^"\\]+)"\s*,/g)];
  if (!entries.length || match[1].replace(/"([^"\\]+)"\s*,/g, '').trim()) {
    throw new Error(file + ' has an unsupported ' + variable + ' string list');
  }
  return entries.map(entry => read(entry[1])).join('');
}

module.exports = { readAssetSource };
