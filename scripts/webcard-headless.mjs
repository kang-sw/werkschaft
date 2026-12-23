#!/usr/bin/env node
// webcard-headless.mjs: headless browser checks for the dashboard's web card
// (webcard.js, its wrapper frame and injected script, and the daemon's
// proxy). A repo-local developer command beside dev.py; it is not shipped.
//
// Run from anywhere in this checkout:
//
//   node scripts/webcard-headless.mjs                  every scenario
//   node scripts/webcard-headless.mjs pick look        the named scenarios, in order
//   node scripts/webcard-headless.mjs --list           the scenario names
//
// Options: --shots DIR (where the look and narrow scenarios save their
// captures; default a fresh webcard-headless-shots-* folder under the OS temp
// dir for look, printed), --keep (keep the fixture's temp dir), --headed (show
// the browser). WEBCARD_TRACE=1 prints every web card route request and, from
// the session page, each card frame load and card message with its time.
//
// It never touches the shared dashboard daemon or its cache. It builds ws-mcp
// from this checkout into a temp dir and starts its own daemon there
// (`ws-mcp dashboard --port 0`) with WS_CACHE_HOME, WS_CONFIG_HOME, and HOME
// pointed into that temp dir, none of the caller's WS_* or XDG_* variables,
// and the assets served live from this checkout
// (WS_MCP_DASHBOARD_DEV_SOURCE). It reads the port from that instance's
// endpoint file; the restart scenarios stop that instance by its own PID and
// start it again on the same port (so the session page keeps its origin and
// its stored cards). At exit it kills only the process it started.
//
// The web card's upstream is a fixture server this script runs on
// 127.0.0.1 (and [::1] on the same port when the machine has it), never a
// real dev server: a page with an HMR-like WebSocket channel the script can
// push an update through, a page that raises errors (a timer throw, an
// unhandled rejection, console.error), and a page exercising localStorage, a
// cookie, a form POST, window.open, alert, a download, and an attempt to
// navigate the top level. The session root holds an HTML file in a
// subdirectory, which the board links, and the board links the fixture
// under localhost, 127.0.0.1, and [::1], and the daemon's own port.
//
// Playwright is resolved from the npx cache (~/.npm/_npx/*/node_modules/
// playwright); there is no package.json and no Playwright dependency. With
// none cached, run `npx playwright install chromium` once.
//
// Each scenario asserts and throws on failure; the run exits non-zero when
// any scenario failed. To add one, append { name, about, run } to SCENARIOS:
// run(t) gets the scenario context (makeContext below: a fresh browser

import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { scratchEnv } from "./headless-scratch.mjs";
import {
  assert,
  beat,
  build,
  die,
  inst,
  killDaemon,
  launchBrowser,
  makeContext,
  openDev,
  seedSession,
  sleep,
  startDaemon,
  stopDaemon,
  until,
  write,
} from "./webcard-headless/lifecycle.mjs";
import { createCoreScenarios } from "./webcard-headless/scenarios-core.mjs";
import { createAdvancedScenarios } from "./webcard-headless/scenarios-advanced.mjs";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, "..");
const TOOL = path.join(REPO, "agents-plugin-tool");

// ---------------------------------------------------------------- options --
const argv = process.argv.slice(2);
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

// ---------------------------------------------------------------- fixture --
// The upstream dev server. hits counts requests by "METHOD /path"; push
// sends an HMR update to every open channel.
const STYLE = `<style>body{font:15px/1.45 system-ui,sans-serif;margin:0;background:#f6f8fa;color:#1f2328}
header{background:#24292f;color:#fff;padding:12px 18px;display:flex;gap:12px;align-items:center}
.pill{padding:2px 9px;border-radius:10px;font-size:12px;background:#6e7781;color:#fff}.pill.on{background:#1a7f37}
main{padding:16px 18px}.card{background:#fff;border:1px solid #d0d7de;border-radius:8px;padding:12px 14px;margin-bottom:12px}
h2{margin:0 0 6px;font-size:18px}ul{margin:6px 0;padding-left:20px}button{font:inherit;padding:4px 10px;margin:2px}
pre{white-space:pre-wrap;margin:0}</style>`;
const PAGES = {
  "/": `<!doctype html><html><head><meta charset="utf-8"><title>Fixture app</title>${STYLE}</head><body>
<header><b>Fixture dev app</b><span id="hmr" class="pill">HMR connecting</span></header>
<main><div class="card"><h2 id="headline">Release dashboard</h2><p id="hmr-text">Initial build</p></div>
<div class="card"><ul><li>Alpha</li><li data-testid="beta-row">Beta</li><li>Gamma</li></ul><button class="cta">Save changes</button></div></main>
<script>
(function () {
  var p = document.getElementById("hmr");
  var s = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/__hmr");
  s.onopen = function () { p.textContent = "HMR connected"; p.className = "pill on"; };
  s.onmessage = function (e) {
    var m = JSON.parse(e.data);
    if (m.type === "update") { document.getElementById("hmr-text").textContent = m.text; window.__hmrUpdates = (window.__hmrUpdates || 0) + 1; }
  };
  s.onclose = function () { p.textContent = "HMR disconnected"; p.className = "pill"; };
})();
</script></body></html>`,
  "/errors": `<!doctype html><html><head><meta charset="utf-8"><title>Errors</title>${STYLE}</head><body>
<header><b>Fixture dev app</b><span class="pill">errors</span></header>
<main><div class="card"><h2 id="err-title">A page that logs errors</h2><p>It throws in a timer, leaves a rejection unhandled, and calls console.error.</p>
<button id="more">Log one more</button></div></main>
<script>
console.error("fixture: console.error call", { code: 42 });
setTimeout(function () { throw new Error("fixture: thrown in a timer"); }, 0);
Promise.reject(new Error("fixture: unhandled rejection"));
document.getElementById("more").addEventListener("click", function () { console.error("fixture: one more"); });
</script></body></html>`,
  "/sandbox": `<!doctype html><html><head><meta charset="utf-8"><title>Sandbox</title>${STYLE}</head><body>
<main><div class="card"><h2>Sandbox probes</h2>
<p id="state"></p>
<button id="store">store</button><button id="cookie">cookie</button><button id="popup">popup</button><button id="alert">alert</button><button id="top">top</button>
<a id="dl" href="/download" download>download</a>
<form id="f" method="post" action="/echo"><input name="msg" value="hello form"><button id="submit">submit</button></form>
<pre id="out"></pre></div></main>
<script>
var out = document.getElementById("out");
function say(s) { out.textContent += s + "\\n"; }
document.getElementById("state").textContent = "stored=" + localStorage.getItem("fixture-key") + " cookie=" + document.cookie;
document.getElementById("store").onclick = function () { localStorage.setItem("fixture-key", "kept"); say("store=" + localStorage.getItem("fixture-key")); };
document.getElementById("cookie").onclick = function () { document.cookie = "fixture_js=yum; path=/; SameSite=Lax"; say("cookie=" + document.cookie); };
document.getElementById("popup").onclick = function () { var w = window.open("/popup", "_blank"); say("popup=" + (w ? "window" : "null")); };
document.getElementById("alert").onclick = function () { alert("fixture alert"); say("alert=returned"); };
document.getElementById("top").onclick = function () {
  try { window.top.location.href = location.origin + "/escaped"; say("top=assigned"); } catch (e) { say("top=" + e.name); }
};
</script></body></html>`,
  "/spa": `<!doctype html><html><head><meta charset="utf-8"><title>SPA</title>${STYLE}</head><body>
<main><div class="card"><h2 id="spa-title">A client-routed page</h2>
<a id="hash" href="#details">details</a> <button id="push">push route</button> <button id="err">log an error</button>
<p id="details">Details section</p></div></main>
<script>
document.getElementById("push").onclick = function () { history.pushState({}, "", "/spa/route?tab=2"); document.getElementById("spa-title").textContent = "Routed view"; };
document.getElementById("err").onclick = function () { console.error("spa: an error"); };
</script></body></html>`,
  "/spa/route": null,
  "/popup": `<!doctype html><html><head><meta charset="utf-8"><title>Popup</title></head><body><p id="p">popup opened</p>
<script>document.getElementById("p").textContent = "popup opened, storage=" + localStorage.getItem("fixture-key");</script></body></html>`,
  "/escaped": `<!doctype html><html><body>escaped the card</body></html>`,
};

function startFixture() {
  const hits = new Map(), sockets = new Set(), seen = { wsOrigin: [] };
  const count = (k) => hits.set(k, (hits.get(k) || 0) + 1);
  const handler = (req, res) => {
    const u = new URL(req.url, "http://fixture");
    count(`${req.method} ${u.pathname}`);
    if (req.method === "POST" && u.pathname === "/echo") {
      let body = "";
      req.on("data", (c) => { body += c; });
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
        const esc = (s) => String(s || "").replace(/[<&>]/g, (c) => ({ "<": "&lt;", "&": "&amp;", ">": "&gt;" })[c]);
        res.end(`<!doctype html><html><head><meta charset="utf-8"></head><body><pre id="echo">body=${esc(decodeURIComponent(body.replace(/\+/g, " ")))}\ncookie=${esc(req.headers.cookie)}\norigin=${esc(req.headers.origin)}</pre></body></html>`);
      });
      return;
    }
    if (u.pathname === "/download") {
      res.writeHead(200, { "Content-Type": "text/plain", "Content-Disposition": 'attachment; filename="fixture.txt"' });
      res.end("fixture download\n");
      return;
    }
    const page = u.pathname === "/spa/route" ? PAGES["/spa"] : PAGES[u.pathname];
    if (!page) { res.writeHead(404, { "Content-Type": "text/plain" }); res.end("not found"); return; }
    const head = { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store" };
    // A dev server that refuses framing: the proxy must strip it.
    if (u.pathname === "/") { head["X-Frame-Options"] = "DENY"; head["Content-Security-Policy"] = "frame-ancestors 'none'"; }
    if (u.pathname === "/sandbox") head["Set-Cookie"] = "fixture_srv=1; Path=/; SameSite=Lax";
    res.writeHead(200, head);
    res.end(page);
  };
  // A minimal WebSocket server (RFC 6455): the handshake, server text
  // frames, and a close on the client's close frame. Enough for an HMR
  // channel.
  const upgrade = (req, sock) => {
    count(`UPGRADE ${new URL(req.url, "http://fixture").pathname}`);
    seen.wsOrigin.push(req.headers.origin || "");
    const key = req.headers["sec-websocket-key"];
    if (!key || !req.url.startsWith("/__hmr")) { sock.destroy(); return; }
    const accept = createHash("sha1").update(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest("base64");
    sock.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    sockets.add(sock);
    sock.on("data", (b) => { if ((b[0] & 0x0f) === 8) sock.end(); });
    sock.on("close", () => sockets.delete(sock));
    sock.on("error", () => sockets.delete(sock));
  };
  const frame = (text) => {
    const p = Buffer.from(text);
    const h = p.length < 126 ? Buffer.from([0x81, p.length]) : Buffer.from([0x81, 126, p.length >> 8, p.length & 0xff]);
    return Buffer.concat([h, p]);
  };
  const servers = [];
  const listen = (host, port) => new Promise((resolve, reject) => {
    const s = http.createServer(handler);
    s.on("upgrade", upgrade);
    s.once("error", reject);
    s.listen(port, host, () => { servers.push(s); resolve(s.address().port); });
  });
  return (async () => {
    const port = await listen("127.0.0.1", 0);
    let v6 = true;
    try { await listen("::1", port); } catch { v6 = false; }
    return {
      port, v6, hits, seen,
      hit: (k) => hits.get(k) || 0,
      open: () => sockets.size,
      push: (m) => { for (const s of sockets) s.write(frame(JSON.stringify(m))); },
      close: () => { for (const s of sockets) s.destroy(); for (const s of servers) s.close(); },
    };
  })();
}

// The session root: an HTML file in a subdirectory (site/app.html) with a
// stylesheet beside it, and a notes file.
function seedProject(proj) {
  write(path.join(proj, "ai-docs", "_index.md"), "# webcard fixture\n");
  write(path.join(proj, "site", "style.css"), "body{font:15px/1.45 system-ui,sans-serif;margin:0;background:#fffbea;color:#3b2f00}main{padding:16px 18px}h1{font-size:20px;margin:0 0 8px}\n");
  write(path.join(proj, "site", "app.html"), `<!doctype html><html><head><meta charset="utf-8"><title>Static app</title><link rel="stylesheet" href="style.css"></head>
<body><main><h1 id="static-title">Static site page</h1><p data-testid="static-note">Served from the session root's site/ folder.</p>
<p><a id="next" href="next.html">next page</a></p></main>
<script>console.error("static: a logged error");</script></body></html>
`);
  write(path.join(proj, "site", "next.html"), `<!doctype html><html><head><meta charset="utf-8"><title>Next</title></head><body><h1 id="next-title">Next static page</h1></body></html>\n`);
  write(path.join(proj, "site", ".env"), "SECRET=1\n");
}

// ------------------------------------------------------------------- main --
async function main() {
  const SCENARIOS = [
    ...createCoreScenarios({ opt, assert, sleep, until, openDev }),
    ...createAdvancedScenarios({ opt, inst, assert, sleep, until, makeContext, openDev }),
  ];
  if (opt.list) {
    for (const s of SCENARIOS) console.log(`${s.name.padEnd(16)} ${s.about}`);
    return 0;
  }
  const picked = opt.names.length ? opt.names.map((n) => SCENARIOS.find((s) => s.name === n) || die(`no scenario ${n} (see --list)`)) : SCENARIOS;
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "webcard-headless-")));
  let failed = 0, browser = null, up = null;
  try {
    inst.root = root;
    inst.env = {
      ...scratchEnv(root),
      WS_MCP_DASHBOARD_DEV_SOURCE: TOOL,
      GIT_AUTHOR_NAME: "webcard", GIT_AUTHOR_EMAIL: "webcard@example.invalid",
      GIT_COMMITTER_NAME: "webcard", GIT_COMMITTER_EMAIL: "webcard@example.invalid",
    };
    inst.bin = build(root, TOOL);
    up = await startFixture();
    const proj = path.join(root, "proj");
    seedProject(proj);
    execFileSync("git", ["init", "-q", "."], { cwd: proj, env: inst.env });
    execFileSync("git", ["-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "fixture"], { cwd: proj, env: inst.env });
    let base = await startDaemon(0);
    const fx = { up, proj, base, rid: "", root: "", dport: () => inst.port };
    fx.restart = async () => {
      const port = inst.port, old = inst.proc.pid;
      await stopDaemon();
      base = fx.base = await startDaemon(port);
      assert(inst.port === port, `the restarted daemon took port ${inst.port}, not ${port}`);
      await beat(fx, base);
      console.log(`  (restarted the isolated daemon: pid ${old} -> ${inst.proc.pid}, port ${port})`);
    };
    await seedSession(fx, base);
    console.log(`isolated daemon ${base} (pid ${inst.proc.pid}), fixture upstream 127.0.0.1:${up.port}${up.v6 ? " and [::1]" : ""}, temp ${root}`);
    browser = await launchBrowser(opt.headed);
    for (const s of picked) {
      const t = await makeContext(browser, fx, (s.contexts && s.contexts[0]) || {});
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
    const pid = inst.proc && inst.proc.pid;
    await stopDaemon();
    if (up) up.close();
    if (pid) console.log(`stopped the isolated daemon (pid ${pid})`);
    if (opt.keep || failed) console.log(`fixture kept at ${root}`);
    else fs.rmSync(root, { recursive: true, force: true });
  }
  console.log(failed ? `${failed} of ${picked.length} scenarios failed` : `all ${picked.length} scenarios passed`);
  return failed ? 1 : 0;
}

main().then((code) => process.exit(code), (e) => {
  console.error(`webcard-headless: ${e.stack || e}`);
  killDaemon();
  process.exit(1);
});
