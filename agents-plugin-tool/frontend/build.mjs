#!/usr/bin/env node
// Compiles frontend/src/*.ts (each top-level non-test file is one entry) into
// ../internal/wsdashboard/assets/generated/<name>.mjs, a git-ignored directory
// the daemon embeds (go:embed) and the dev-assets root reads from disk.
//
//   node build.mjs            build once
//   node build.mjs --check    compile in memory only; write nothing
//   node build.mjs --watch    rebuild on every source change
//   node build.mjs --install  first run `npm ci` unless node_modules matches
//                             package.json, package-lock.json, OS and CPU
//                             (never with --check)
//   node build.mjs --target=site  build only the standalone remote chat entry
//
// Type checking is `npm run typecheck` (tsc, browser and test configs);
// esbuild only strips types, so a build never reports type errors by itself.

import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.dirname(fileURLToPath(import.meta.url));
const srcDir = path.join(frontendDir, "src");
const args = new Set(process.argv.slice(2));
const siteTarget = args.has("--target=site");
const outDir = siteTarget
  ? path.resolve(frontendDir, "..", "..", "site", "remote")
  : path.resolve(frontendDir, "..", "internal", "wsdashboard", "assets", "generated");
const unknown = [...args].filter((a) => !["--check", "--watch", "--install", "--target=site"].includes(a));
if (unknown.length > 0 || (args.has("--check") && args.has("--watch"))) {
  console.error("usage: node build.mjs [--check | --watch] [--install] [--target=site]");
  process.exit(2);
}

// The stamp binds node_modules to the inputs and platform it was installed for;
// mtimes survive neither a git checkout nor a cache restore.
function installStamp() {
  const hash = createHash("sha256");
  for (const name of ["package.json", "package-lock.json"]) {
    hash.update(fs.readFileSync(path.join(frontendDir, name)));
    hash.update("\0");
  }
  hash.update(`${process.platform}/${process.arch}`);
  return hash.digest("hex");
}

function checkInstallStamp() {
  const stampFile = path.join(frontendDir, "node_modules", ".ws-install-stamp");
  if (!fs.existsSync(stampFile)) {
    return;
  }
  if (fs.readFileSync(stampFile, "utf8").trim() !== installStamp()) {
    console.error('frontend: node_modules is out of sync with package.json/package-lock.json; run "node frontend/build.mjs --install"');
    process.exit(1);
  }
}

function installIfStale() {
  const stampFile = path.join(frontendDir, "node_modules", ".ws-install-stamp");
  const stamp = installStamp();
  if (fs.existsSync(stampFile) && fs.readFileSync(stampFile, "utf8").trim() === stamp) {
    return;
  }
  console.log("frontend: npm ci");
  const flags = ["--no-audit", "--no-fund"];
  // Under `npm run`, npm_execpath is npm's own script: run it with this node.
  // Otherwise one shell string, since args plus shell:true is DEP0190.
  const proc = process.env.npm_execpath
    ? spawnSync(process.execPath, [process.env.npm_execpath, "ci", ...flags], { cwd: frontendDir, stdio: "inherit" })
    : spawnSync(`npm ci ${flags.join(" ")}`, { cwd: frontendDir, stdio: "inherit", shell: true });
  if (proc.status !== 0) {
    console.error("frontend: npm ci failed");
    process.exit(proc.status ?? 1);
  }
  fs.writeFileSync(stampFile, stamp + "\n");
}

function entryPoints() {
  return fs
    .readdirSync(srcDir, { withFileTypes: true })
    .filter((e) => e.isFile() && e.name.endsWith(".ts") && !e.name.endsWith(".test.ts") && !e.name.endsWith(".d.ts"))
    .map((e) => path.join(srcDir, e.name))
    .sort();
}

// Drops generated modules whose source is gone; PLACEHOLDER stays tracked.
function pruneStale(entries) {
  const keep = new Set(entries.map((e) => path.basename(e, ".ts") + ".mjs"));
  keep.add("lock-pool-classic.mjs");
  keep.add("textfile-classic.mjs");
  keep.add("macos-word-nav-classic.mjs");
  keep.add("ws-view-classic.mjs");
  keep.add("ws-view-vega-lite-classic.mjs");
  keep.add("voice-chunker-classic.mjs");
  keep.add("overview-agents-classic.mjs");
  keep.add("ws-overlay-broker-classic.mjs");
  keep.add("command-shortcut-classic.mjs");
  keep.add("mini-frame-bridge-classic.mjs");
  keep.add("command-modal-classic.mjs");
  keep.add("harness-binary-picker-classic.mjs");
  keep.add("harness-install-classic.mjs");
  keep.add("files-sort-group-classic.mjs");
  keep.add("card-open-classic.mjs");
  keep.add("hud-exec-badges-classic.mjs");
  keep.add("exec-hud-model-classic.mjs");
  keep.add("bundle-badge-classic.mjs");
  keep.add("tier-pins-classic.mjs");
  keep.add("model-picker-classic.mjs");
  keep.add("session-hire-model-classic.mjs");
  keep.add("http-auth-modal-classic.mjs");
  keep.add("http-auth-requests-model-classic.mjs");
  keep.add("cron-capsule-model-classic.mjs");
  keep.add("router-stack-classic.mjs");
  keep.add("hud-card-classic.mjs");
  keep.add("card-scroll-store-classic.mjs");
  keep.add("global-docking-classic.mjs");
  keep.add("companion-launcher-classic.mjs");
  keep.add("auth-refresh-classic.mjs");
  keep.add("workflow-mode-banner-classic.mjs");
  keep.add("workflow-mode-ui-classic.mjs");
  keep.add("onboarding-intro-classic.mjs");
  keep.add("conv-motion-classic.mjs");
  keep.add("conv-date-separator-classic.mjs");
  keep.add("session-controls-classic.mjs");
  keep.add("recovery-banner-classic.mjs");
  keep.add("frontend-recovery-classic.mjs");
  for (const name of fs.readdirSync(outDir)) {
    if (name.endsWith(".mjs") && !keep.has(name)) {
      fs.rmSync(path.join(outDir, name));
    }
  }
}

if (args.has("--install") && !args.has("--check")) {
  installIfStale();
} else {
  checkInstallStamp();
}
let esbuild;
try {
  esbuild = await import("esbuild");
} catch (err) {
  if (err?.code !== "ERR_MODULE_NOT_FOUND") {
    throw err;
  }
  console.error("frontend: esbuild is not installed; run `node build.mjs --install` (or `npm ci`) in " + frontendDir);
  process.exit(1);
}

// `import text from "worker-source:./path.ts"` yields that file bundled as a
// classic-script IIFE, as a string, so a blob: Worker bootstrap (which cannot
// import from the page's origin) ships inside the importing module. Classic,
// because an opaque-origin document cannot start a module Worker.
const workerSource = {
  name: "worker-source",
  setup(build) {
    // Paths stay relative to frontendDir: esbuild prints them in output comments.
    build.onResolve({ filter: /^worker-source:/ }, (args) => ({
      path: path.relative(frontendDir, path.resolve(args.resolveDir, args.path.slice("worker-source:".length))).split(path.sep).join("/"),
      namespace: "worker-source",
    }));
    build.onLoad({ filter: /.*/, namespace: "worker-source" }, async (args) => {
      const inner = await esbuild.build({
        entryPoints: [path.resolve(frontendDir, args.path)],
        absWorkingDir: frontendDir,
        bundle: true,
        format: "iife",
        platform: "browser",
        target: "es2022",
        legalComments: "none",
        write: false,
        metafile: true,
        logLevel: "silent",
      });
      return {
        contents: `export default ${JSON.stringify(inner.outputFiles[0].text)};`,
        loader: "js",
        watchFiles: Object.keys(inner.metafile.inputs).map((input) => path.resolve(frontendDir, input)),
      };
    });
  },
};

// src/remote-chat/view-frame-assets.ts is a build-time seam (empty strings in
// source and tests). Both targets replace it with the minified classic-script
// IIFE of src/remote-chat/view-frame-runtime.ts and the minified ws-view
// stylesheet plus the code-block styles views use (ws-view.css + page-code.css,
// as viewStyles in internal/wswhiteboard/render.go). buildViewSrcdoc inlines
// both into every sandboxed <ws:view> frame document, so the build fails when
// either contains "<!--", "</script" or "</style".
const viewFrameAssetsPath = path.join(srcDir, "remote-chat", "view-frame-assets.ts");
const viewFrameRuntimePath = path.join(srcDir, "remote-chat", "view-frame-runtime.ts");
const whiteboardAssetsDir = path.resolve(frontendDir, "..", "internal", "wswhiteboard", "assets");
const wsViewCssPaths = [
  "ws-view.css",
  "ws-view-canvas.css",
  "ws-view-controls.css",
  "ws-view-editorial.css",
  "ws-view-surfaces.css",
].map((name) => path.join(whiteboardAssetsDir, name));
const pageCodeCssPath = path.join(whiteboardAssetsDir, "page-code.css");
const viewFrameCssPaths = [...wsViewCssPaths, pageCodeCssPath];
const viewFrameAssets = {
  name: "view-frame-assets",
  setup(build) {
    build.onLoad({ filter: /[\\/]remote-chat[\\/]view-frame-assets\.ts$/ }, async (args) => {
      if (path.resolve(args.path) !== viewFrameAssetsPath) return undefined;
      const runtime = await esbuild.build({
        entryPoints: [viewFrameRuntimePath],
        absWorkingDir: frontendDir,
        bundle: true,
        format: "iife",
        platform: "browser",
        target: "es2022",
        minify: true,
        legalComments: "none",
        write: false,
        metafile: true,
        logLevel: "silent",
      });
      const css = await esbuild.transform(
        wsViewCssPaths.map((file) => fs.readFileSync(file, "utf8")).join("") + "\n" + fs.readFileSync(pageCodeCssPath, "utf8"),
        {
          loader: "css",
          minify: true,
          legalComments: "none",
        }
      );
      const runtimeText = runtime.outputFiles[0].text;
      const watchFiles = [...Object.keys(runtime.metafile.inputs).map((input) => path.resolve(frontendDir, input)), ...viewFrameCssPaths];
      const errors = [["runtime", runtimeText], ["stylesheet", css.code]]
        .filter(([, text]) => /<!--|<\/script|<\/style/i.test(text))
        .map(([label]) => ({ text: `view frame ${label} contains "<!--", "</script" or "</style" and cannot be inlined into HTML` }));
      if (errors.length > 0) return { errors, watchFiles };
      return {
        contents: `export const VIEW_FRAME_RUNTIME = ${JSON.stringify(runtimeText)};\nexport const VIEW_FRAME_CSS = ${JSON.stringify(css.code)};\n`,
        loader: "js",
        watchFiles,
      };
    });
  },
};

// The daemon inlines these modules into an HTML <script>; "<!--" or "</script"
// in their text would change how the HTML parser ends the element.
const inlined = ["auth-refresh-classic.mjs", "workflow-mode-banner-classic.mjs", "workflow-mode-ui-classic.mjs", "onboarding-intro-classic.mjs", "conv-motion-classic.mjs", "conv-date-separator-classic.mjs", "session-controls-classic.mjs", "recovery-banner-classic.mjs", "frontend-recovery-classic.mjs", "session-hire-model-classic.mjs", "http-auth-modal-classic.mjs", "http-auth-requests-model-classic.mjs", "cron-capsule-model-classic.mjs", "router-stack-classic.mjs", "lock-pool-classic.mjs", "card-scroll-store-classic.mjs", "global-docking-classic.mjs", "files-sort-group-classic.mjs", "card-open-classic.mjs", "command-shortcut-classic.mjs", "mini-frame-bridge-classic.mjs", "command-modal-classic.mjs", "ws-overlay-broker-classic.mjs", "companion-state-machine-bridge.mjs", "companion-launcher-classic.mjs", "voice-chunker-classic.mjs", "overview-agents-classic.mjs", "harness-binary-picker-classic.mjs", "harness-install-classic.mjs", "hud-exec-badges-classic.mjs", "exec-hud-model-classic.mjs", "hud-card-classic.mjs", "bundle-badge-classic.mjs", "tier-pins-classic.mjs", "model-picker-classic.mjs"];
let inlineFailed = false;
const inlineGuard = {
  name: "inline-guard",
  setup(build) {
    build.onEnd((result) => {
      if (result.errors.length > 0) return;
      for (const name of inlined) {
        const file = (result.outputFiles ?? []).find((f) => path.basename(f.path) === name);
        const text = file ? file.text : fs.existsSync(path.join(outDir, name)) ? fs.readFileSync(path.join(outDir, name), "utf8") : "";
        if (/<!--|<\/script/i.test(text)) {
          console.error(`frontend: ${name} contains "<!--" or "</script" and cannot be inlined into HTML`);
          inlineFailed = true;
        }
      }
    });
  },
};

const entries = siteTarget ? [path.join(srcDir, "remote-chat.ts")] : entryPoints();
const options = {
  absWorkingDir: frontendDir,
  entryPoints: siteTarget ? { app: entries[0] } : entries,
  outdir: outDir,
  outExtension: { ".js": ".mjs" },
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
  legalComments: "none",
  banner: { js: "// Generated from TypeScript sources. DO NOT EDIT." },
  logLevel: "info",
  write: !args.has("--check"),
  plugins: siteTarget ? [viewFrameAssets] : [viewFrameAssets, workerSource, inlineGuard],
};

// Installs its instance explicitly; globalName would overwrite it on re-evaluation.
const cardScrollStoreOptions = {
  ...options,
  entryPoints: { "card-scroll-store-classic": path.join(srcDir, "card-scroll-store.ts") },
  format: "iife",
};

const globalDockingOptions = {
  ...options,
  entryPoints: { "global-docking-classic": path.join(srcDir, "global-docking.ts") },
  format: "iife",
};

// The legacy dashboard consumes the same typed helpers before its classic bundle.
// Keep this separate so the dashboard's execution mode and source offsets stay intact.
const classicOptions = {
  ...options,
  entryPoints: { "textfile-classic": path.join(srcDir, "textfile.ts") },
  format: "iife",
  globalName: "window.WsTextFile",
};

// The mention bundle carries macOS word navigation as a classic script ahead of
// the capsule editor; the footer installs it on the document at load.
const wordNavOptions = {
  ...options,
  entryPoints: { "macos-word-nav-classic": path.join(srcDir, "lib", "macos-word-nav.ts") },
  format: "iife",
  globalName: "window.WsMacWordNav",
  footer: { js: "window.WsMacWordNav.install(document);" },
};

// Opaque-origin view frames require synchronous classic script registration.
const wsViewClassicOptions = {
  ...options,
  entryPoints: { "ws-view-classic": path.join(srcDir, "ws-view", "classic.ts") },
  format: "iife",
};

// <v:chart> loads Vega-Lite as its own lazy classic script (wb-vega-lite-<hash>.js),
// only in frames that contain a chart. Never inlined into HTML, so it stays out
// of `inlined`; it publishes window.__wbVegaLite itself.
const wsViewVegaLiteClassicOptions = {
  ...options,
  entryPoints: { "ws-view-vega-lite-classic": path.join(srcDir, "ws-view", "vega-lite-classic.ts") },
  format: "iife",
  minify: true,
};

// The mention bundle inlines the silence-chunked voice helpers as a classic
// script; its AudioWorklet processor rides inside as a worker-source string.
const voiceChunkerOptions = {
  ...options,
  entryPoints: { "voice-chunker-classic": path.join(srcDir, "voice-chunker", "classic.ts") },
  format: "iife",
  globalName: "window.WsVoiceChunker",
};

const overviewAgentsOptions = {
  ...options,
  entryPoints: { "overview-agents-classic": path.join(srcDir, "overview-agents.ts") },
  format: "iife",
  globalName: "window.WsOverviewAgents",
};

const overlayBrokerOptions = {
  ...options,
  entryPoints: { "ws-overlay-broker-classic": path.join(srcDir, "ws-overlay-broker.ts") },
  format: "iife",
};

// Files consumes the pure sort/group engine ahead of its classic fragments.
const filesSortGroupOptions = {
  ...options,
  entryPoints: { "files-sort-group-classic": path.join(srcDir, "files-sort-group.ts") },
  format: "iife",
  globalName: "window.WsFilesSortGroup",
};

// The session page hands agent card opens (ws/session.open_card) to this
// handler; it loads with Files, ahead of the dashboard stream fragments.
const cardOpenOptions = {
  ...options,
  entryPoints: { "card-open-classic": path.join(srcDir, "card-open.ts") },
  format: "iife",
  globalName: "window.WsCardOpen",
};

// Settings -> Account consumes the typed CLI binary picker model helpers ahead
// of its classic account binary fragment.
const harnessBinaryPickerOptions = {
  ...options,
  entryPoints: { "harness-binary-picker-classic": path.join(srcDir, "harness-binary-picker.ts") },
  format: "iife",
  globalName: "window.WsHarnessBinaryPicker",
};

// Shared by Home onboarding and the Settings account panel.
const harnessInstallOptions = {
  ...options,
  entryPoints: { "harness-install-classic": path.join(srcDir, "harness-install.ts") },
  format: "iife",
  globalName: "WsHarnessInstall",
  footer: { js: "window.WsHarnessInstall = WsHarnessInstall;" },
};

// The Agent Tree HUD reads background exec badge grouping, timing, and DOM
// helpers from this classic global; it rides the overview script bundle.
const hudExecBadgesOptions = {
  ...options,
  entryPoints: { "hud-exec-badges-classic": path.join(srcDir, "hud-exec-badges.ts") },
  format: "iife",
  globalName: "window.WsHudExecBadges",
};

// Owner and subtree adapters share this pure model, with independent instances.
const execHudModelOptions = {
  ...options,
  entryPoints: { "exec-hud-model-classic": path.join(srcDir, "exec-hud-model.ts") },
  format: "iife",
  globalName: "window.WsExecHudModel",
};

// The Agent Tree HUD hover card body for agent rows; the classic HUD keeps the
// tooltip element, hover state and placement. Rides the overview script bundle.
const hudCardOptions = {
  ...options,
  entryPoints: { "hud-card-classic": path.join(srcDir, "hud-card.ts") },
  format: "iife",
  globalName: "window.WsHudCard",
};

// Custom tier bundle badges (validation, contrast, span.hb painting) for the
// Settings tier router and the dashboard tier picker, as a classic global.
const bundleBadgeOptions = {
  ...options,
  entryPoints: { "bundle-badge-classic": path.join(srcDir, "bundle-badge.ts") },
  format: "iife",
  globalName: "window.WsBundleBadge",
};

// Concrete tier pins (recognition, filtering, names, draft writes) for the
// tier routing editor and the bundle pickers, as a classic global.
const tierPinsOptions = {
  ...options,
  entryPoints: { "tier-pins-classic": path.join(srcDir, "tier-pins.ts") },
  format: "iife",
  globalName: "window.WsTierPins",
};

// Shared model selector (window.WsModelPicker) for composer, tracker, session,
// settings, hire, onboarding and command surfaces. It rides the mention bundle
// and SettingsScript, so it names a plain global and assigns window explicitly.
const modelPickerOptions = {
  ...options,
  entryPoints: { "model-picker-classic": path.join(srcDir, "model-picker.ts") },
  format: "iife",
  globalName: "WsModelPicker",
  footer: { js: "window.WsModelPicker = WsModelPicker;" },
};

// Hire approval queue model (ordering, countdowns, prefill, request bodies)
// for the dashboard hire approval UI, as a classic global.
const sessionHireModelOptions = {
  ...options,
  entryPoints: { "session-hire-model-classic": path.join(srcDir, "session-hire-model.ts") },
  format: "iife",
  globalName: "window.WsSessionHireModel",
};

// Shared owner HTTP auth registration modal (Settings, Forge, lead request
// cards) as a classic global; it also installs window.openHTTPAuthRegistration.
const httpAuthModalOptions = {
  ...options,
  entryPoints: { "http-auth-modal-classic": path.join(srcDir, "http-auth-modal.ts") },
  format: "iife",
  globalName: "WsHTTPAuthModal",
  footer: { js: 'if (typeof window !== "undefined") window.WsHTTPAuthModal = WsHTTPAuthModal;' },
};

// HTTP auth store list and lead request queue rules (filters, ordering,
// arrivals) for the Settings store panel and dashboard request cards.
const httpAuthRequestsModelOptions = {
  ...options,
  entryPoints: { "http-auth-requests-model-classic": path.join(srcDir, "http-auth-requests-model.ts") },
  format: "iife",
  globalName: "WsHTTPAuthModel",
  footer: { js: 'if (typeof window !== "undefined") window.WsHTTPAuthModel = WsHTTPAuthModel;' },
};

// Composer cron capsule job text, ordering and fetch/delete state for
// dashboard-cron.js, as a classic global riding the mention bundle.
const cronCapsuleModelOptions = {
  ...options,
  entryPoints: { "cron-capsule-model-classic": path.join(srcDir, "cron-capsule-model.ts") },
  format: "iife",
  globalName: "window.WsCronCapsuleModel",
};

// Optional local Lead router, available before the composer binds.
const routerStackOptions = {
  ...options,
  entryPoints: { "router-stack-classic": path.join(srcDir, "router-stack.ts") },
  format: "iife",
  globalName: "window.WsRouterStack",
};

// Draggable floating Companion Messenger launcher geometry, storage and drag
// controller, consumed ahead of dashboard-companion-messenger-host.js.
const companionLauncherOptions = {
  ...options,
  entryPoints: { "companion-launcher-classic": path.join(srcDir, "companion-launcher.ts") },
  format: "iife",
  globalName: "window.WsCompanionLauncher",
};

// Inline account re-authentication card for a hosted lead session, driven by
// dashboard-leads.js. It rides the dashboard script like lock-pool, so it names
// a plain global and assigns window explicitly ("window.X" would declare a
// local `window` inside the concatenated script).
const authRefreshOptions = {
  ...options,
  entryPoints: { "auth-refresh-classic": path.join(srcDir, "auth-refresh.ts") },
  format: "iife",
  globalName: "WsAuthRefresh",
  footer: { js: "window.WsAuthRefresh = WsAuthRefresh;" },
};

// Inline workflow-mode mismatch banner for a hosted lead session, driven by
// dashboard-leads.js alongside auth-refresh. Names a plain global and assigns
// window explicitly so concatenated classic bundles do not shadow `window`.
const workflowModeBannerOptions = {
  ...options,
  entryPoints: { "workflow-mode-banner-classic": path.join(srcDir, "workflow-mode-banner.ts") },
  format: "iife",
  globalName: "WsWorkflowModeBanner",
  footer: { js: 'if (typeof window !== "undefined") window.WsWorkflowModeBanner = WsWorkflowModeBanner;' },
};

// Shared workflow.mode snapshot helpers, fallback badge, and Home Page 0
// selector (window.WsWorkflowModeUI). Loads in dashboardScriptFiles ahead of
// onboarding and in dashboardSettingsScriptFiles ahead of settings/tier consumers.
const workflowModeUIOptions = {
  ...options,
  entryPoints: { "workflow-mode-ui-classic": path.join(srcDir, "workflow-mode-ui.ts") },
  format: "iife",
  globalName: "WsWorkflowModeUI",
  footer: { js: 'if (typeof window !== "undefined") window.WsWorkflowModeUI = WsWorkflowModeUI;' },
};

// Home's player publishes window.WsOnboardingIntro itself.
const onboardingIntroOptions = {
  ...options,
  entryPoints: { "onboarding-intro-classic": path.join(srcDir, "onboarding-intro.ts") },
  format: "iife",
};

// The conversation-motion core bridge rides the dashboard script directly
// before dashboard-conv-motion.js, so it names a plain global and assigns
// window explicitly (guarded: node:vm test sandboxes have no window).
const convDateSeparatorOptions = {
  ...options,
  entryPoints: { "conv-date-separator-classic": path.join(srcDir, "conv-date-separator.ts") },
  format: "iife",
  globalName: "WsConvDateSeparator",
  footer: { js: "if (typeof window !== \"undefined\") window.WsConvDateSeparator = WsConvDateSeparator;" },
};

const convMotionCoreOptions = {
  ...options,
  entryPoints: { "conv-motion-classic": path.join(srcDir, "conv-motion", "classic.ts") },
  format: "iife",
  globalName: "WsConvMotionCore",
  footer: { js: "if (typeof window !== \"undefined\") window.WsConvMotionCore = WsConvMotionCore;" },
};

const sessionControlsOptions = {
  ...options,
  entryPoints: { "session-controls-classic": path.join(srcDir, "session-controls.ts") },
  format: "iife",
  globalName: "WsSessionControls",
  footer: { js: 'if (typeof window !== "undefined") window.WsSessionControls = WsSessionControls;' },
};

const commandShortcutOptions = { ...options, entryPoints: { "command-shortcut-classic": path.join(srcDir, "command-shortcut.ts") }, format: "iife" };
const miniFrameBridgeOptions = { ...options, entryPoints: { "mini-frame-bridge-classic": path.join(srcDir, "mini-frame-bridge.ts") }, format: "iife" };
const commandModalOptions = { ...options, entryPoints: { "command-modal-classic": path.join(srcDir, "command-modal.ts") }, format: "iife" };

const lockPoolOptions = { ...options, entryPoints: { "lock-pool-classic": path.join(srcDir, "lock-pool.ts") }, format: "iife", globalName: "WsLockPool", footer: { js: "window.WsLockPool = WsLockPool;" } };

// Early non-intrusive recovery banner appended synchronously after
// dashboard-frontend-capture.js in CaptureScript.
const recoveryBannerOptions = {
  ...options,
  entryPoints: { "recovery-banner-classic": path.join(srcDir, "frontend-recovery", "banner.ts") },
  format: "iife",
};

const frontendRecoveryOptions = {
  ...options,
  entryPoints: { "frontend-recovery-classic": path.join(srcDir, "frontend-recovery", "classic.ts") },
  format: "iife",
  minify: true,
};

function warnMissingOnDiskBundles(expectedFiles) {
  const missing = expectedFiles.filter((name) => !fs.existsSync(path.join(outDir, name)));
  if (missing.length === 0) return;
  const previewLimit = 3;
  const shown = missing.slice(0, previewLimit).join(", ");
  const extra = missing.length > previewLimit ? ` (+${missing.length - previewLimit} more)` : "";
  const hint = siteTarget
    ? 'run "node frontend/build.mjs --target=site" (or "--install" if dependencies changed)'
    : 'run "node frontend/build.mjs --install" before running Go tests';
  console.warn(
    `frontend: warning: ${missing.length} expected bundle(s) missing on disk in ${outDir} (${shown}${extra}); ${hint}`,
  );
}

const started = performance.now();
if (args.has("--watch")) {
  fs.mkdirSync(outDir, { recursive: true });
  if (!siteTarget) pruneStale(entries);
  const ctx = await esbuild.context(options);
  await ctx.watch();
  if (!siteTarget) {
    const classic = await esbuild.context(classicOptions);
    const wordNav = await esbuild.context(wordNavOptions);
    const wsViewClassic = await esbuild.context(wsViewClassicOptions);
    const voiceChunker = await esbuild.context(voiceChunkerOptions);
    const overviewAgents = await esbuild.context(overviewAgentsOptions);
    const harnessBinaryPicker = await esbuild.context(harnessBinaryPickerOptions);
    await (await esbuild.context(lockPoolOptions)).watch();
    await classic.watch();
    await wordNav.watch();
    await wsViewClassic.watch();
    await (await esbuild.context(wsViewVegaLiteClassicOptions)).watch();
    await voiceChunker.watch();
    await overviewAgents.watch();
    const overlay = await esbuild.context(overlayBrokerOptions);
    await overlay.watch();
    await (await esbuild.context(commandShortcutOptions)).watch();
    await (await esbuild.context(miniFrameBridgeOptions)).watch();
    await (await esbuild.context(commandModalOptions)).watch();
    await harnessBinaryPicker.watch();
    await (await esbuild.context(harnessInstallOptions)).watch();
    await (await esbuild.context(filesSortGroupOptions)).watch();
    await (await esbuild.context(cardOpenOptions)).watch();
    await (await esbuild.context(hudExecBadgesOptions)).watch();
    await (await esbuild.context(execHudModelOptions)).watch();
    await (await esbuild.context(hudCardOptions)).watch();
    await (await esbuild.context(cardScrollStoreOptions)).watch();
    await (await esbuild.context(globalDockingOptions)).watch();
    await (await esbuild.context(bundleBadgeOptions)).watch();
    await (await esbuild.context(tierPinsOptions)).watch();
    await (await esbuild.context(modelPickerOptions)).watch();
    await (await esbuild.context(sessionHireModelOptions)).watch();
    await (await esbuild.context(httpAuthModalOptions)).watch();
    await (await esbuild.context(httpAuthRequestsModelOptions)).watch();
    await (await esbuild.context(cronCapsuleModelOptions)).watch();
    await (await esbuild.context(routerStackOptions)).watch();
    await (await esbuild.context(companionLauncherOptions)).watch();
    await (await esbuild.context(authRefreshOptions)).watch();
    await (await esbuild.context(workflowModeBannerOptions)).watch();
    await (await esbuild.context(workflowModeUIOptions)).watch();
    await (await esbuild.context(onboardingIntroOptions)).watch();
    await (await esbuild.context(convDateSeparatorOptions)).watch();
    await (await esbuild.context(convMotionCoreOptions)).watch();
    await (await esbuild.context(sessionControlsOptions)).watch();
    await (await esbuild.context(recoveryBannerOptions)).watch();
    await (await esbuild.context(frontendRecoveryOptions)).watch();
  }
  console.log(`frontend: watching ${path.relative(process.cwd(), srcDir) || "src"} (${entries.length} entries)`);
} else {
  if (options.write) {
    fs.mkdirSync(outDir, { recursive: true });
    if (!siteTarget) pruneStale(entries);
  }
  const secondaryBuilds = siteTarget ? [] : [
    lockPoolOptions,
    classicOptions,
    wordNavOptions,
    wsViewClassicOptions,
    wsViewVegaLiteClassicOptions,
    voiceChunkerOptions,
    overviewAgentsOptions,
    overlayBrokerOptions,
    commandShortcutOptions,
    miniFrameBridgeOptions,
    commandModalOptions,
    harnessBinaryPickerOptions,
    harnessInstallOptions,
    filesSortGroupOptions,
    cardOpenOptions,
    hudExecBadgesOptions,
    execHudModelOptions,
    hudCardOptions,
    cardScrollStoreOptions,
    globalDockingOptions,
    bundleBadgeOptions,
    tierPinsOptions,
    modelPickerOptions,
    companionLauncherOptions,
    sessionHireModelOptions,
    httpAuthModalOptions,
    httpAuthRequestsModelOptions,
    cronCapsuleModelOptions,
    routerStackOptions,
    authRefreshOptions,
    workflowModeBannerOptions,
    workflowModeUIOptions,
    onboardingIntroOptions,
    convDateSeparatorOptions,
    convMotionCoreOptions,
    sessionControlsOptions,
    recoveryBannerOptions,
    frontendRecoveryOptions,
  ];
  try {
    await esbuild.build(options);
    for (const buildOptions of secondaryBuilds) {
      await esbuild.build(buildOptions);
    }
  } catch (err) {
    if (!args.has("--install")) {
      console.error('frontend: build failed; if dependencies changed, run "node frontend/build.mjs --install"');
    }
    if (Array.isArray(err?.errors)) {
      process.exit(1);
    }
    throw err;
  }
  if (inlineFailed) {
    process.exit(1);
  }
  if (!options.write) {
    const expectedOutputs = siteTarget
      ? ["app.mjs"]
      : [
          ...entries.map((e) => path.basename(e, ".ts") + ".mjs"),
          ...secondaryBuilds.flatMap((b) => Object.keys(b.entryPoints).map((name) => name + ".mjs")),
        ];
    warnMissingOnDiskBundles(expectedOutputs);
  }
  const ms = Math.round(performance.now() - started);
  console.log(`frontend: ${options.write ? "built" : "checked"} ${entries.length + secondaryBuilds.length} bundle(s) in ${ms}ms`);
}
