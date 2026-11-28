#!/usr/bin/env node
// rail-headless.mjs: headless browser checks for the dashboard's session rail.
// A repo-local developer command beside dev.py; it is not shipped.
//
// Run from anywhere in this checkout:
//
//   node scripts/rail-headless.mjs                    every scenario
//   node scripts/rail-headless.mjs grip-reorder look  the named scenarios, in order
//   node scripts/rail-headless.mjs --list             the scenario names
//
// Options: --shots DIR (where the look and tree scenarios save their captures;
// default a fresh rail-headless-shots-* folder under the OS temp dir, printed),
// --keep (keep the fixture's temp dir), --headed (show the browser).
//
// It never touches the shared dashboard daemon or its cache. It builds ws-mcp
// from this checkout into a temp dir, seeds a fixture there (git repositories
// with a linked worktree, a plain folder, and fake session registrations:
// several workspaces and worktrees, live and ended rows, labeled ones, a
// hosted one waiting on a tool approval), and
// starts its own daemon (`ws-mcp dashboard --port 0`) with WS_CACHE_HOME,
// WS_CONFIG_HOME, and HOME pointed into that temp dir and the assets served
// live from this checkout (WS_MCP_DASHBOARD_DEV_SOURCE). It reads the port
// from that instance's endpoint file and, at exit, kills only the process it
// started.
//
// Playwright is resolved from the npx cache (~/.npm/_npx/*/node_modules/
// playwright); there is no package.json and no Playwright dependency. With
// none cached, run `npx playwright install chromium` once.
//
// Each scenario asserts and throws on failure; the run exits non-zero when
// any scenario failed. To add one, append { name, about, run } to SCENARIOS:
// run(t) gets the scenario context (makeContext below: a fresh browser
// context and page, the fixture, and the page helpers). The rail's order and
// stars live in metadata.sqlite (imported once from rail-layout.json at daemon
// start), so each scenario starts from the initial layout (resetLayout).

import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { scratchEnv } from "./headless-scratch.mjs";
import {
  TOOL,
  buildDaemonBin,
  die,
  killDaemon,
  launchBrowser,
  launchDaemon,
  makeContext,
  resetLayout,
  seed,
  stopDaemon,
} from "./rail-headless/harness.mjs";
import { DRAG_UNIT_SCENARIOS } from "./rail-headless/drag-units.mjs";
import { DRAG_LAYOUT_SCENARIOS } from "./rail-headless/drag-layout.mjs";
import { TREE_MENU_SCENARIOS } from "./rail-headless/tree-menu.mjs";

const SCENARIOS = [...DRAG_UNIT_SCENARIOS, ...DRAG_LAYOUT_SCENARIOS, ...TREE_MENU_SCENARIOS];

function parseArgs(argv) {
  const opt = { list: false, keep: false, headed: false, shots: "", names: [] };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--list") opt.list = true;
    else if (a === "--keep") opt.keep = true;
    else if (a === "--headed") opt.headed = true;
    else if (a === "--shots") opt.shots = path.resolve(argv[++i] || "");
    else if (a.startsWith("-")) die(`unknown option ${a}`);
    else opt.names.push(a);
  }
  return opt;
}

async function main() {
  const opt = parseArgs(process.argv.slice(2));
  if (opt.list) {
    for (const s of SCENARIOS) console.log(`${s.name.padEnd(19)} ${s.about}`);
    return 0;
  }
  const picked = opt.names.length ? opt.names.map((n) => SCENARIOS.find((s) => s.name === n) || die(`no scenario ${n} (see --list)`)) : SCENARIOS;
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "rail-headless-")));
  let failed = 0, browser = null;
  try {
    const env = { ...scratchEnv(root), WS_MCP_DASHBOARD_DEV_SOURCE: TOOL };
    const fx = seed(root, env);
    fx.shots = opt.shots;
    const bin = buildDaemonBin(root);
    const first = await launchDaemon(bin, root, env);
    const daemonState = { bin, root, env, base: first.base };
    fx.daemonState = daemonState;
    fx.cookie = first.cookie;
    console.log(`isolated daemon ${daemonState.base} (pid ${first.pid}), fixture ${root}`);
    browser = await launchBrowser({ headed: opt.headed });
    for (const [i, s] of picked.entries()) {
      if (i > 0) await resetLayout(daemonState, fx);
      const t = await makeContext(browser, daemonState.base, fx, (s.contexts && s.contexts[0]) || {});
      const start = Date.now();
      try {
        await s.run(t, browser);
        console.log(`ok    ${s.name} (${Date.now() - start}ms)`);
      } catch (e) {
        failed++;
        console.log(`FAIL  ${s.name}: ${e.message}`);
      } finally {
        await t.context.close();
      }
    }
  } finally {
    if (browser) await browser.close();
    await stopDaemon();
    if (opt.keep || failed) console.log(`fixture kept at ${root}`);
    else fs.rmSync(root, { recursive: true, force: true });
  }
  console.log(failed ? `${failed} of ${picked.length} scenarios failed` : `all ${picked.length} scenarios passed`);
  return failed ? 1 : 0;
}

main().then((code) => process.exit(code), (e) => {
  console.error(`rail-headless: ${e.stack || e}`);
  killDaemon();
  process.exit(1);
});
