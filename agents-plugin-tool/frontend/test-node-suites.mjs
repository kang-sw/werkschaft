// Run from frontend with npm run test:node. Append -- --list to audit the selection.
import { spawnSync } from "node:child_process";
import { statSync } from "node:fs";

// Go-wrapped standalone suites only. Keep stems sorted, including the expansion
// of ticketmap_model_test.go's ticketmap-* glob. Skip fixture-only
// files-workspace-picker and browser-only composer-bang and dogfood-browser.
const dashboard = `
  activity-lease agents-island auto-permission-controls auxiliary-deferral
  badge-navigation bg-exec-times bgal-width binfiles board-anchor board-cv-asks
  board-dial-and-preview board-export-handoff board-exposure board-free-canvas
  board-reading-store board-scalar-residency board-scroll-controller
  board-scroll-ownership board-scroll-stability board-scroll-update-boundary
  board-snap-deck-0512 board-stub board-typing-hotpath board-viewport-model
  board-virtualize board-virtualize-r3 bundle-badge-surfaces capsules card-scroll
  chat-wb-card-staged-empty clock-chip-containment close-request
  companion-alert-away companion-directional-gaze companion-dogfood-fixes
  companion-head-anchor companion-motion-pose-feedback companion-phone-typing-ik
  companion-shortcut companion-visibility-lifecycle companion-vrm-badge
  companion-vrm-elbow-framing companion-vrm-polish-1778 companion-vrm-variants
  composer-alarm composer-attach-ref composer-autosize composer-inline
  composer-md-ime-undo composer-note-chips composer-outbox-resilience composer-pending-nav
  composer-scroll-follow composer-send-hold composer-sleep composer-ucmd-card composer-usercmd-compact
  composer-usercmd-v2 confirmation conv-closed-batch conv-extra-motion
  conv-live-call-graft conv-reveal conv-sumi-behavior conv-turn-auto-collapse
  conv-turn-summary conversation-date-separator conversation-residency convo-scroll-lock convo-scroll-range
  convo-scroll-rest daemon-guide daemon-guide-intro daemon-guide-steps dashboard-cron
  desktop-caps diagram-sheet dogfood-bridges dogfood-handoff draft-merge draft-unload entries-floor
  files-dblclick-open frame-cap frame-inline frontend-dump gallery-convo
  gallery-convo-glue gallery-cursor gallery-frame-wheel gallery-launch gallery-nav
  gallery-state gallery-tree gallery-view-state gallery-wheel git-graph-worktree-row
  global-shortcuts hold-confirm holders-popup html-preview-zoom http-auth-modal http-auth-requests
  http-auth-settings http-redaction jank-recorder
  layout-phase lead-popover link-folder-preview loaf-hotfix loaf-phase4-assets
  loaf-phase4-attribution locks-helpers login-gate notifications onboarding
  onboarding-companion onboarding-release-notes onboarding-tour panel-freeze
  permission-controls rail-forget-hold rail-header-menu rail-hold-dot
  remote-chat-shortcut reply-split runtime-update scenery-manager scenery-manager-pack
  search-palette session-load session-reentry-burst session-swap-audit-bootstrap-composer
  session-swap-cancel-fallback session-swap-gate session-swap-layout session-swap-slicing
  session-swap-voice-ticketmap-overlays session-switch-stale-hud session-view-anchors
  settings-shader-dev settings-side-chat settings-transfer-hooks settings-workflow-mode shader-pack-feed
  shader-pack-overlay shell-camera shell-camera-shortcut shell-lifecycle shell-post-layout
  steer-outbox stream-reconnect-backoff stream-region-tasks subagent-close switch-hotfix
  terminal-lifecycle textfiles textrefs ticketmap-date ticketmap-graph ticketmap-hier
  ticketmap-state tier-routing-badges-ui tier-routing-bundle-ops tier-routing-model
  tier-routing-scope-ui tier-routing-ui title-click-scroll-top titlebar tkdrawer-overlay
  topic-close-admission topic-reply-bar topic-user-close tracker-scroll
  update-failed-detail wbupdate-virtualstore-perf webcard webcard-native webframe webinject whiteboard-only
  wide-explorer ws-input
`;

// loaf-hotfix and stream-hydrate are wrapped by wsdashboard/frontend_node_suites_test.go.
const batches = [
  { pkg: "wsdashboard", names: dashboard },
  { pkg: "wswhiteboard", names: "loaf-hotfix mermaid-init pill-layout stream-hydrate ws-view" },
  { pkg: "wswhiteboard", names: "status-badges", pattern: "topic status" },
];

const list = process.argv[2] === "--list";
if (process.argv.length !== (list ? 3 : 2)) {
  throw new Error("usage: node test-node-suites.mjs [--list]");
}

// Keep composer-usercmd-compact's VM cases active without opting into Chromium.
// Windows treats environment variable names case-insensitively.
const env = { ...process.env };
for (const key of Object.keys(env)) {
  if (key.toUpperCase() === "WS_PLAYWRIGHT_MODULE") delete env[key];
}

const selected = [];
for (const { pkg, names, pattern } of batches) {
  const cwd = new URL(`../internal/${pkg}/`, import.meta.url);
  if (!names.trim()) throw new Error(`No Node suites selected for ${pkg}`);
  const files = names.trim().split(/\s+/).map(name => `testdata/${name}.test.cjs`);
  for (const file of files) {
    if (!statSync(new URL(file, cwd)).isFile()) throw new Error(`Expected suite file ${pkg}/${file}`);
    selected.push(`internal/${pkg}/${file}`);
  }
  if (list) continue;

  // Each file gets its own process, including scripts that assert at top level.
  // badge-navigation and search-palette run without their optional Go fixtures.
  const args = ["--test"];
  if (pattern) args.push("--test-reporter=tap", `--test-name-pattern=${pattern}`);
  console.log(`Running ${files.length} ${pkg} Node suites${pattern ? " matching " + pattern : ""}`);
  const result = spawnSync(process.execPath, [...args, ...files], {
    cwd, env, encoding: "utf8", stdio: ["inherit", pattern ? "pipe" : "inherit", "inherit"],
  });
  if (result.error) throw result.error;
  if (result.stdout) process.stdout.write(result.stdout);
  if (result.signal) throw new Error(`${pkg} Node suites terminated by ${result.signal}`);
  if (result.status !== 0) process.exit(result.status ?? 1);
  // A filter matching no tests can still report success for the file itself.
  if (pattern && !result.stdout.split("\n").some(line =>
    line.startsWith("ok ") && line.includes(pattern) && !/ # (SKIP|TODO)/i.test(line)
  )) {
    throw new Error(`No passing ${pkg} test matched "${pattern}"`);
  }
}
if (list) console.log(selected.sort().join("\n"));
