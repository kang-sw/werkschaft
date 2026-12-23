#!/usr/bin/env node
// Repository-local developer command: headless browser scenarios for the
// dashboard board's motion and scroll behaviour. Not shipped with any plugin
// package.
//
//     node scripts/board-headless.mjs serve [--topics N] [--pending N] [--history-entries N] [--mermaid] [--keep-tmp] [--dev-assets]
//     node scripts/board-headless.mjs <scenario> --url <session page> [--width W] [--height H] [--headed] [--trace]
//
// Scenarios run in headless Chromium, 1440x900 by default. Each checks every
// part it covers, prints what failed (with a per-frame trace for motion;
// --trace prints it on success too), and exits non-zero on any failure:
//
//   keep      Scroll compensation (261113-feat-ws-dashboard-board-reorder-hold
//             Phase 1). Scrolls to the middle, updates an off-screen topic
//             above and then one below; every topic in view that the swaps do
//             not move must hold its screen y within 1 px through the motion
//             and through the body frame of the topic updated above (a frame
//             the swap brought) growing 1 s later. Then a user
//             scroll during a session must end it (wbHistory.keeping goes
//             null, the session writes no more scrollTop).
//   shared-controls  Focused topic-body/header polish, fold/maximum and
//             arrow-to-line raise controls; no pointer-drag verification.
//             Use serve --shared-actions with an existing exited terminal.
//   shared-actions  Whole-card actions and one-time topic-relative previews.
//             Use serve --shared-actions, wide (1800) and narrow (420).
//             --case persistence skips independent card maximum geometry.
//   toolbar   Compact floating toolbar geometry, full keyboard/hit ownership,
//             real Files explorer, overview, frames, swaps and popovers.
//             Terminal POST is browser-local; no shell process is started.
//             --face-width 266 constrains the production face to the approved
//             direct-fragment narrow equivalent (not reference typography).
//   recap-jitter  Content-sized, max-four-line recap/header geometry during pinned-column scroll
//             and browser-local region updates (serve --history-entries 60).
//   overview  Folded picker, anchors/restores, interactions, held swaps,
//             palette picks, storage/reload and reduced motion.
//   overview-motion  Per-rAF height/slot/ghost traces, concurrent clock,
//             reverse exit, exact live-rect landing and reduced motion.
//             Use 1900px as well as 1400/420: PIN_WIDE is 1600px.
//
// --case NAME selects an independent overview checkpoint (recap, anchors, picker,
// rail, actions, palette, controls, reload), or a motion checkpoint (enter-top, enter-middle,
// enter-bottom, pins). Without it every check runs; failures stop the run.
// Focused cases help diagnose a blocker without repeatedly hitting it.
// --baseline-ref REF classifies only an exactly measured equivalent Web
// containment failure (same viewport/face, horizontal bounds and menu layout)
// as known-baseline-failure. Requires --capture-dir; predicates remain false
// and a separate regression verdict is printed. No other failure is waived.
// web-containment runs just that identical production/baseline probe.
// keep --framed-middle selects a real T topic in history-heavy fixtures.
// --capture-dir DIR saves screenshots and JSON motion traces. These are
// evidence, not an automated visual comparison. Tests only inject into the
// browser; none of these three scenarios mutates server board data.
//
//   observer  The shared visibility source (wbHistory.watch / seen): a topic
//             scrolled fully out of view fires onOut once, and a topic a swap
//             inserts is watched from that swap on.
//   bands     Viewport mount/unmount (needs `serve --mermaid --topics 30`:
//             the oldest topic, MERMAID, holds a mermaid fence and a panel,
//             and the topics above it were never laid out at load). At load
//             the bottom topic's frame is a placeholder; a jump (location hash) to
//             its panel lands and holds within 1 px while the frames around it
//             mount, and draws its mermaid; scrolling up and back down a
//             step at a time keeps the topic in view within 1 px of where the
//             step put it (no jump), mounts frames before they enter the view,
//             turns frames far from the view into placeholders that keep
//             their height, and remounts the mermaid topic with its diagram
//             drawn again in a new frame. Also defers one body's reporting
//             script above the jump target until keep ends, then requires
//             exactly one scroll compensation and <=1px post-paint drift.
//
//   pill      Static pending counts and frame fixed point (use `serve --topics
//             30 --pending 11 --mermaid`). At two scroll stops, all N pending
//             controls must be above the view. After a bounded settling window,
//             checks every rAF for 4 seconds: count N, no scroll drift, and zero
//             iframe mounts/unmounts. Runs on both dashboard page kinds.
//
// The page kind is detected, not named: a page with #tabbar is an adapter
// page (the board column #bcol scrolls); one without is a board-only page
// (.dgrid.board, the document scrolls). Run a scenario against one URL of
// each kind:
//
//     node scripts/board-headless.mjs keep --url <adapter page>
//     node scripts/board-headless.mjs keep --url <board page>
//
// Pages. A scenario needs only --url: any dashboard session page served with
// this tree's assets. /s/<rid> is the iframe shell; the scenario then runs in
// the session page it frames (/s/<rid>?frame=1), as a user sees it. Two ways
// to get one:
//
//   - `serve` (this file): builds ws-mcp from agents-plugin-tool into a temp
//     directory and runs an isolated dashboard daemon there (its own
//     WS_CACHE_HOME and WS_CONFIG_HOME, port chosen by the OS, current assets
//     embedded in the freshly built binary). Pass --dev-assets to read assets
//     live from this tree through WS_MCP_DASHBOARD_DEV_SOURCE. It seeds two
//     sessions, one with a live adapter snapshot and one without, each with a
//     board several viewports tall, prints both page URLs, and runs until
//     killed (Ctrl-C), then stops the daemon and removes the temp directory.
//     It never touches a daemon already running on this machine.
//   - Any existing daemon serving this tree's assets also works. Never restart
//     or replace a shared daemon merely to run this harness; prefer `serve`.
//
// Board updates are injected client-side, so a scenario never writes to the
// server: an init script wraps window.WebSocket to capture the page's stream
// socket, and an update is a board region event built from the board the
// page last received (the last board event seen on the socket, else the
// board region of a fresh GET of the page, checked against the page's region
// hash), with each updated topic's last-change time bumped and the topic
// moved to the head of the open topics, as the server orders them. It is
// delivered through the socket's own onmessage, so dashboard.js's region
// path (onRegion -> swap -> morphBoard) runs unchanged. A new topic can be
// added too (a renamed copy of one on the board). Every injection checks its
// own faithfulness: the morph must treat exactly the updated topics as
// changed (a new section node, a new body frame, or a next frame loading
// beside the old one) and exactly the added ones as new; a board that
// differs from what the page last saw would show up as extra changes.
//
//   history   Panel-count history chunks, bounded paging, late-height anchoring,
//             deep links and out-of-view collapse on dashboard AND standalone
//             full file pages. Dashboard-only: expanded swaps, overlapping keep
//             sessions and the pinned column (use --width 1800).
//   panel-header  Compact panel grid at 1440/800/360/320 and 420/421px actual
//             content in a wide host. Uses `serve --history-entries 180`;
//             runs on both dashboard kinds and standalone. Browser-local long
//             titles/body probes never change server data. Checks natural
//             wrap/cache stability and native observer errors at each width;
//             --capture-dir retains measurements and responsive screenshots.
//   history-cards  Card/paging probes without navigation/control/live checks.
//   history-paint  Targeted deep-link post-paint/keep-lifetime reproduction.
//   history-regressions  Thirty-entry chunks through renderer-produced closed
//             system chips (short rows bind the line cap before 1000px),
//             collapse cancellation, and real Tab past sticky pills.
//             Use serve --topics 8 --history-entries 180 --shared-actions for
//             the original e320 / p156 / e519 regression identities.
//   history-unified  Real EN/KO renderer fixtures, whole-entry/header/rich
//             contracts, 754 pN folds/unread updates and both-reference captures.
//             Generate with WS_HISTORY_FIXTURE_DIR + TestHistoryCaptureFixtures;
//             serve without --history-entries (an empty panel inventory), then
//             pass --fixtures DIR. Standalone uses a disposable live HTML copy.
//             --before captures baseline evidence without a TASK3 verdict.
//   history-fit  Controlled whole-row-budget geometry (all/two-panel/one-panel/
//             oversized), cached/first heights, wrapping without recutting.
//
// History samples retain rAF geometry as diagnostic evidence and assert <=1px
// on rAF -> zero-delay-task (post-paint) geometry, after ResizeObserver runs.
// Navigation height reports arrive <=300ms apart while the existing keep is
// OPEN. A separate post-end report may move content but must not re-arm it.
//
// `serve --history-entries 180` seeds long panel histories.
// `history --artifacts <dir>` saves measurements,
// per-frame samples and before/after PNGs. Standalone full pages have unframed
// entry bodies, so their late-height probe grows that real body, not an invented
// dashboard iframe. Swaps/keep/observer still require a dashboard stream.
//
// Playwright is not a dependency of this repository. It is resolved from
// the npx cache (~/.npm/_npx/*/node_modules/playwright, newest version
// first), or from BOARD_HEADLESS_PLAYWRIGHT (a playwright package
// directory). To get it:
//
//     npx playwright@latest install chromium
//
// --menu-hit-targets adds a post-scenario assertion for a bounded two-menu
// prefix: both native clicks must hit the button itself, with no shell cover.
// It adds no awaited inspection between the original scenario's actions.
//
// Adding a scenario: write `async function scenarioX(ctx)` using the shared
// helpers below (openBoard, waitQuiet, scrollToMiddle, growFrame,
// segments / trace, assertChanged; in the page, window.__bh: update,
// startSampler / mark / stopSampler, layout, scroller, keeping, writesOn),
// with ctx.check for an expectation the run goes on past and assert for a
// precondition, and add it to SCENARIOS.

import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import { createHash } from 'node:crypto';
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { scratchCookie, scratchEnv } from "./headless-scratch.mjs";
import { scenarioHistoryUnified } from "./board-history-unified.mjs";
import { createToolbarOverview } from './board-headless/toolbar-overview.mjs';
import assetSource from '../agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs';
import { INIT, IN_PAGE } from './board-headless/in-page.mjs';
import { scenarioKeep, scenarioObserver, scenarioBands, scenarioPill } from './board-headless/motion.mjs';
import { scenarioHistoryRegressions, scenarioPanelHeader, scenarioHistoryFit } from './board-headless/history.mjs';
import { Failure, assert, assertChanged, growFrame, loadPlaywright, log, parseArgs, run, scrollToMiddle, seedSession, segments, sleep, trace, waitFor, waitQuiet } from "./board-headless/helpers.mjs";
import { HISTORY_PAGE } from "./board-headless/history-cards.mjs";
import { runHistoryNavigation } from "./board-headless/history-navigation.mjs";

// Scenario modules under board-headless/ import these back; this entry runs main() on load.
export { Failure, assert, assertChanged, growFrame, log, openBoard, qa, scrollToMiddle, segments, sleep, trace, waitQuiet, HISTORY_PAGE, LOGIC_ONLY };

const { readAssetSource } = assetSource;

const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const TOOL_DIR = path.join(REPO, "agents-plugin-tool");
const LOGIC_ONLY = process.env.WS_BOARD_ACCEPTANCE_LOGIC_ONLY === '1';

async function serve(args) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "board-headless-"));
  const n = +(args.topics || 18);
  let daemon = null, beat = null, stopping = false;
  const stop = (code) => {
    if (stopping) return;
    stopping = true;
    if (beat) clearInterval(beat);
    if (daemon && daemon.exitCode === null) {
      daemon.kill("SIGTERM");
      const t = setTimeout(() => { try { daemon.kill("SIGKILL"); } catch {} }, 5000);
      daemon.once("exit", () => clearTimeout(t));
    }
    const done = () => {
      if (!args["keep-tmp"]) fs.rmSync(tmp, { recursive: true, force: true });
      else log(`kept ${tmp}`);
      process.exit(code);
    };
    if (daemon && daemon.exitCode === null) daemon.once("exit", done); else done();
  };
  process.on("SIGINT", () => stop(0));
  process.on("SIGTERM", () => stop(0));
  try {
    const bin = path.join(tmp, process.platform === "win32" ? "ws-mcp.exe" : "ws-mcp");
    const env = scratchEnv(tmp);
    if (args["dev-assets"]) env.WS_MCP_DASHBOARD_DEV_SOURCE = TOOL_DIR;
    log(`building ws-mcp from ${TOOL_DIR} ...`);
    run("go", ["build", "-o", bin, "./cmd/ws-mcp"], { cwd: TOOL_DIR });
    const dashDir = path.join(tmp, "cache", "dashboard");
    const endpointFile = path.join(dashDir, "endpoint.json");
    const out = fs.openSync(path.join(tmp, "daemon.log"), "a");
    daemon = spawn(bin, ["dashboard", "--port", "0"], {
      cwd: tmp, stdio: ["ignore", out, out], windowsHide: true,
      env,
    });
    daemon.on("exit", (code) => { if (!stopping) { console.error(`board-headless: daemon exited (${code}); log: ${path.join(tmp, "daemon.log")}`); stop(1); } });
    const ep = await waitFor(() => {
      const e = JSON.parse(fs.readFileSync(endpointFile, "utf8"));
      return e.pid === daemon.pid && e.port ? e : null;
    }, 20000, "the daemon's endpoint file");
    const base = `http://127.0.0.1:${ep.port}`;
    await waitFor(async () => (await fetch(base + "/health")).ok, 10000, "/health");
    // Native readiness requests need the same localhost cookie as a browser.
    // /health and /nudge are machine exemptions; session pages are not.
    const credential = await scratchCookie(ep);
    const cookie = `${credential.name}=${credential.value}`;
    log(`seeding two sessions (${n} topics each) ...`);
    const adapter = await seedSession(tmp, ep, env, "adapter", n, +(args["history-entries"] || 0), !!args.mermaid, +(args.pending || 0), !!args['shared-actions']);
    const board = await seedSession(tmp, ep, env, "board", n, +(args["history-entries"] || 0), !!args.mermaid, +(args.pending || 0), !!args['shared-actions']);
    // The registry row (and, for the adapter session, a live snapshot) is
    // what a serving ws-mcp would write; refreshed on a timer so the
    // session stays inside the registry's liveness window.
    const write = () => {
      const now = new Date(), iso = now.toISOString().replace(/\.\d+Z$/, "Z");
      for (const s of [adapter, board]) {
        const dir = path.join(dashDir, "sessions", s.rid);
        fs.mkdirSync(dir, { recursive: true });
        const reg = { schema_version: 1, reply_id: s.rid, project: s.root, harness: "claude", registered_at: s.registeredAt || iso, heartbeat_at: iso };
        s.registeredAt = reg.registered_at;
        fs.writeFileSync(path.join(dir, "registration.json"), JSON.stringify(reg));
      }
      const snap = { schemaVersion: 1, replyId: adapter.rid, adapter: "pi", updatedAt: now.getTime(), heartbeatMs: 3600000, lead: { phase: "idle" } };
      fs.writeFileSync(path.join(dashDir, "sessions", adapter.rid, "snapshot.json"), JSON.stringify(snap));
    };
    write();
    for (const s of [adapter, board]) {
      const r = await fetch(base + "/nudge", { method: "POST", body: JSON.stringify({ reply_id: s.rid, project: s.root }) });
      if (r.status !== 204) throw new Error(`nudge ${s.rid}: HTTP ${r.status}`);
    }
    beat = setInterval(write, 60000);
    // Each page must be the kind it is seeded as.
    for (const [s, wantBar] of [[adapter, true], [board, false]]) {
      // /s/<rid> is the iframe shell; the session page is its frame.
      const html = await waitFor(async () => { const r = await fetch(`${base}/s/${s.rid}?frame=1`, { headers: { Cookie: cookie } }); return r.ok ? r.text() : null; }, 10000, `/s/${s.rid}?frame=1`);
      const hasBar = /id="tabbar"/.test(html);
      if (hasBar !== wantBar) throw new Error(`/s/${s.rid}: #tabbar ${hasBar ? "present" : "absent"}, expected ${wantBar ? "present" : "absent"}`);
    }
    log(`daemon pid ${daemon.pid} on ${base} (temp ${tmp})`);
    log(`endpoint file: ${endpointFile}`);
    log(`adapter page: ${base}/s/${adapter.rid}`);
    log(`board page:   ${base}/s/${board.rid}`);
    log("serving; Ctrl-C stops the daemon and removes the temp directory");
  } catch (e) {
    console.error(`board-headless serve: ${e.message}`);
    try { console.error(fs.readFileSync(path.join(tmp, "daemon.log"), "utf8").trim().split(/\r?\n/).slice(-20).join("\n")); } catch {}
    stop(1);
  }
}

// --- page helpers --------------------------------------------------------------

// Browsers openBoard launched; main closes them on every exit path.
const BROWSERS = [];

// openBoard opens url in a fresh headless Chromium, waits for the board, its
// stream socket (dashboard only) and its body frames' first heights, shows the board column
// on an adapter page, and returns { browser, page, tab, kind }. url may be the
// iframe shell (/s/<rid>): page is then the session page it frames (a
// Playwright Frame, which fills the window, so its coordinates are the
// tab's), and tab is the browser tab, which owns the mouse.
async function openBoard(ctx) {
  let browser = ctx.browser;
  if (!browser) {
    const { chromium } = await loadPlaywright();
    try {
      browser = await chromium.launch({ headless: !ctx.args.headed });
    } catch (e) {
      console.error(`board-headless: Chromium failed to launch: ${e.message.split("\n")[0]}`);
      console.error("Install it with:  npx playwright@latest install chromium");
      process.exit(2);
    }
    BROWSERS.push(browser);
  }
  const tab = await browser.newPage({ viewport: { width: ctx.width, height: ctx.height }, locale: ctx.language === 'ko' ? 'ko-KR' : undefined });
  if (ctx.args.endpoint && /^https?:/.test(ctx.args.url)) {
    const origin = new URL(ctx.args.url).origin;
    const ep = JSON.parse(fs.readFileSync(ctx.args.endpoint, "utf8"));
    assert(origin === `http://127.0.0.1:${ep.port}`, "--endpoint must match the scratch server in --url");
    await tab.context().addCookies([{ ...await scratchCookie(ep), url: origin }]);
  }
  if (ctx.language && /^https?:/.test(ctx.args.url)) await tab.context().addCookies([{ name: 'ws_dashboard_lang', value: ctx.language, url: new URL(ctx.args.url).origin }]);
  tab.on("pageerror", (e) => ctx.errors.push(String(e)));
  if (ctx.args['menu-hit-targets']) {
    ctx.menuHits = [];
    tab.on('console', (message) => {
      const text = message.text(), marker = '__bh-menu-hit-target__';
      if (message.type() === 'debug' && text.startsWith(marker)) ctx.menuHits.push(JSON.parse(text.slice(marker.length)));
    });
  }
  const consoleErrors = [];
  tab.on('console', (m) => { if (m.type() === 'error') consoleErrors.push(m.text()); });
  await tab.addInitScript(INIT, { menuHitTargets: !!ctx.args['menu-hit-targets'] });
  if (ctx.legacyPanelFold) await tab.addInitScript((legacyKey) => {
    // Seed only the fresh top document, before production reads browser state.
    // Subsequent reloads keep the migrated record rather than reseeding it.
    if (window !== window.top || localStorage.getItem('ws.dashboard.panelshut') !== null) return;
    if (localStorage.length || sessionStorage.length) throw new Error('legacy-only fixture requires empty browser storage');
    localStorage.setItem('ws.dashboard.panelshut', JSON.stringify([legacyKey]));
  }, ctx.legacyPanelFold);
  if (ctx.assetRef) {
    const files = ['wsdashboard/assets/cards.js', 'wsdashboard/assets/dashboard.css', 'wsdashboard/assets/overview.js', 'wsdashboard/assets/terminal.js', 'wswhiteboard/assets/rail.js'];
    ctx.assetReplacements = []; ctx.assetHashes = {};
    await tab.route('**/*', async (route) => {
      if (!route.request().isNavigationRequest()) return route.continue();
      const response = await route.fetch(); let body = await response.text();
      for (const file of files) {
        const relative = 'agents-plugin-tool/internal/' + file;
        const current = readAssetSource(file.split('/')[0], path.basename(file));
        const baseline = run('git', ['show', ctx.assetRef + ':' + relative], { cwd: REPO });
        if (body.includes(current)) {
          body = body.replace(current, () => baseline); ctx.assetReplacements.push(relative);
          ctx.assetHashes[relative] = { candidate: createHash('sha256').update(current).digest('hex'), baseline: createHash('sha256').update(baseline).digest('hex') };
        }
      }
      await route.fulfill({ response, body });
    });
  }
  await tab.goto(ctx.args.url, { waitUntil: "load" });
  let page = tab;
  if (await tab.evaluate(() => document.documentElement.hasAttribute("data-shell"))) {
    page = await waitFor(async () => tab.frames().find((f) => f.parentFrame() === tab.mainFrame() && /[?&]frame=1(&|$)/.test(f.url())) || null, 10000, "the shell's session frame");
    await page.waitForLoadState("load");
  }
  await page.evaluate(IN_PAGE);
  await page.waitForFunction(() => window.__bh.board_()?.querySelector("section.topic[data-topic]"), null, { timeout: 10000 });
  const kind = await page.evaluate(() => window.__bh.kind());
  if (kind !== "standalone" && ctx.requireStream !== false) await page.waitForFunction(() => window.__bh.sockets.some((s) => s.readyState === 1 && typeof s.onmessage === "function"), null, { timeout: 10000 }).catch(async (e) => {
    throw new Failure('stream setup: ' + JSON.stringify({ error: e.message, pageErrors: ctx.errors, consoleErrors,
      sockets: await page.evaluate(() => __bh.sockets.map((s) => ({ url: s.url, state: s.readyState, handler: typeof s.onmessage }))) }));
  });
  if (kind === "adapter") {
    const shown = await page.evaluate(() => { const c = document.getElementById("bcol"); return !!c && c.getClientRects().length > 0; });
    if (!shown) await page.click('#tabbar [data-tab="board"]');
  }
  // Body frames size themselves once loaded; wait until each reported.
  if (ctx.requireFrameHeights !== false) await page.waitForFunction(() => window.__bh.frames().every((f) => f.style.height), null, { timeout: 15000 }).catch(() => {});
  await waitQuiet(page);
  return { browser, page, tab, kind };
}

// --- scenarios -----------------------------------------------------------------

// Factories retain the existing shared helpers and browser registry; they
// define scenarios only. Command registration and browser lifetime stay here.
const { qa, scenarioSharedControls, scenarioSharedActions, scenarioToolbar,
  scenarioWebContainment, scenarioRecapJitter, scenarioOverviewFocus,
  scenarioOverviewFinal, scenarioOverview, scenarioOverviewMotion } = createToolbarOverview({
  assert, log, sleep, openBoard, waitQuiet, waitFor, assertChanged, IN_PAGE, loadPlaywright, BROWSERS, run, REPO
});

async function scenarioHistory(ctx) {
  const dir = path.resolve(ctx.args.artifacts || path.join(os.tmpdir(), `board-history-${Date.now()}`));
  let arrivalBaseline = null;
  if (ctx.navigationOnly && ctx.args['baseline-url']) {
    const artifacts = path.join(dir, 'exact-baseline'); fs.mkdirSync(artifacts, { recursive: true });
    const argv = [fileURLToPath(import.meta.url), 'history-paint', '--url', ctx.args['baseline-url'], '--width', String(ctx.width), '--height', String(ctx.height),
      '--case', 'arrival', '--verify-ref', ctx.args['baseline-ref'], '--artifacts', artifacts];
    assert(ctx.args['baseline-ref'], 'history --baseline-url requires an explicit --baseline-ref');
    if (ctx.args['face-width']) argv.push('--face-width', String(ctx.args['face-width']));
    const result = spawnSync(process.execPath, argv, { encoding: 'utf8', timeout: 60000, windowsHide: true });
    fs.writeFileSync(path.join(artifacts, 'command-output.log'), (result.stdout || '') + (result.stderr || ''));
    assert(result.status === 0 || result.status === 1, 'baseline history probe failed to execute');
    arrivalBaseline = JSON.parse(fs.readFileSync(path.join(artifacts, 'measurements.json'), 'utf8'));
    arrivalBaseline.command = [process.execPath, ...argv]; arrivalBaseline.exitCode = result.status;
  }
  return runHistoryNavigation(ctx, { openBoard, REPO, LOGIC_ONLY, arrivalBaseline, dir });
}

const SCENARIOS = {
  'shared-controls': scenarioSharedControls,
  'shared-actions': scenarioSharedActions,
  toolbar: scenarioToolbar,
  'panel-header': scenarioPanelHeader,
  'web-containment': scenarioWebContainment,
  overview: scenarioOverview,
  'recap-jitter': scenarioRecapJitter,
  'overview-focus': scenarioOverviewFocus,
  'overview-final': scenarioOverviewFinal,
  'overview-motion': scenarioOverviewMotion,
  keep: scenarioKeep,
  observer: scenarioObserver,
  bands: scenarioBands,
  pill: scenarioPill,
  history: scenarioHistory,
  'history-fit': scenarioHistoryFit,
  'history-cards': (ctx) => scenarioHistory({ ...ctx, cardsOnly: true }),
  'history-paint': (ctx) => scenarioHistory({ ...ctx, navigationOnly: true }),
  'history-pinned-arrival': (ctx) => scenarioHistory({ ...ctx, pinnedArrivalOnly: true }),
  'history-regressions': scenarioHistoryRegressions,
  'history-unified': (ctx) => scenarioHistoryUnified(ctx, { openBoard, waitQuiet, waitFor, bindPage: IN_PAGE, log, assert }),
};

// --- main ----------------------------------------------------------------------

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (LOGIC_ONLY) delete args['capture-dir'];
  const name = args._[0];
  if (name === "serve") return serve(args);
  if (!name || !SCENARIOS[name] || !args.url || args.url === true) {
    console.error("usage: node scripts/board-headless.mjs serve [--topics N] [--pending N] [--history-entries N] [--mermaid] [--keep-tmp] [--dev-assets]");
    console.error(`       node scripts/board-headless.mjs <${Object.keys(SCENARIOS).join("|")}> --url <session or full file page> [--endpoint FILE] [--width W] [--height H] [--headed] [--artifacts DIR]`);
    process.exit(2);
  }
  // check records a failed expectation and lets the scenario go on, so one
  // run reports every part; assert stops the scenario.
  const ctx = { args, language: args.lang, width: +(args.width || 1440), height: +(args.height || 900), errors: [], failures: [], knownBaselineFailures: [] };
  ctx.check = (cond, msg) => { if (!cond) { ctx.failures.push(msg); console.error(`FAILED: ${msg}`); } return !!cond; };
  try {
    const t0 = Date.now();
    await SCENARIOS[name](ctx);
    if (args['menu-hit-targets']) {
      const hits = ctx.menuHits;
      log('menu-hit-targets: ' + JSON.stringify(hits));
      assert(hits.length === 2 && hits.every((h) => h.trusted && h.first && h.localHitIsButton && (!h.framed || h.parentHitIsFrame === true)),
        'both native Preview controls must themselves own the hit point without shell interception');
    }
    if (ctx.errors.length) ctx.failures.push(`page errors: ${ctx.errors.join(" | ")}`);
    if (ctx.failures.length) throw new Failure(`${ctx.failures.length} check(s) failed:\n  - ${ctx.failures.join("\n  - ")}`);
    const verdict = ctx.skips?.length ? 'COMPLETED WITH ' + ctx.skips.length + ' SETUP SKIP(S)' :
      ctx.knownBaselineFailures?.length ? 'REGRESSION-PASS with ' + ctx.knownBaselineFailures.length + ' known-baseline-failure(s)' : 'PASS';
    log(`${verdict} ${name} (${((Date.now() - t0) / 1000).toFixed(1)}s)`);
  } catch (e) {
    console.error(`FAIL ${name}: ${e instanceof Failure ? e.message : e.stack || e}`);
    process.exitCode = 1;
  } finally {
    for (const b of BROWSERS) await b.close().catch(() => {});
  }
}

main();
