import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import os from "node:os";
import path from "node:path";
import { fixtureCLI, fixtureReplyID, scratchCookie } from "../headless-scratch.mjs";
import { applyDefaultTimeouts, waitUntil } from "../../agents-plugin-tool/internal/wstestutil/js/testwait.mjs";

// ---------------------------------------------------------------- utilities --
export function die(msg) {
  console.error(`webcard-headless: ${msg}`);
  process.exit(2);
}
export function assert(ok, msg) {
  if (!ok) throw new Error(msg);
}
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export async function until(what, fn, ms = 10000) {
  const end = Date.now() + ms;
  for (;;) {
    let v;
    try { v = await fn(); } catch { v = null; }
    if (v) return v;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(80);
  }
}
export function write(file, text) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, text);
}

// ---------------------------------------------------------------- daemon --
// One isolated instance at a time; restart() stops it by its own PID and
// starts the same binary on the same port.
export const inst = { proc: null, bin: "", root: "", env: null, port: 0, ep: null, cookie: null, stopping: false };
export function killDaemon() {
  const d = inst.proc;
  if (d && d.exitCode === null && d.signalCode === null) {
    try { d.kill("SIGTERM"); } catch { /* already gone */ }
  }
}
process.on("exit", killDaemon);
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => { killDaemon(); process.exit(130); });

export function build(root, toolDir) {
  const bin = path.join(root, "bin", process.platform === "win32" ? "ws-mcp.exe" : "ws-mcp");
  console.log("building ws-mcp from this checkout ...");
  execFileSync("go", ["build", "-o", bin, "./cmd/ws-mcp"], { cwd: toolDir, stdio: "inherit" });
  return bin;
}

export async function startDaemon(port) {
  const { root, env, bin } = inst;
  inst.stopping = false;
  const log = fs.openSync(path.join(root, "daemon.log"), "a");
  const d = spawn(bin, ["dashboard", "--port", String(port)], { cwd: root, env, stdio: ["ignore", log, log] });
  inst.proc = d;
  d.on("exit", (code, sig) => { if (!inst.stopping) console.error(`webcard-headless: the daemon exited early (${code ?? sig}); see ${path.join(root, "daemon.log")}`); });
  const endpoint = path.join(env.WS_CACHE_HOME, "dashboard", "endpoint.json");
  const ep = await until("the daemon's endpoint file", () => {
    const v = JSON.parse(fs.readFileSync(endpoint, "utf8"));
    return v.pid === d.pid && v.port ? v : null;
  }, 20000);
  inst.port = ep.port;
  inst.ep = ep;
  const base = `http://127.0.0.1:${ep.port}`;
  await until("the daemon's health", async () => (await fetch(base + "/health")).ok, 20000);
  inst.cookie = await scratchCookie(ep);
  return base;
}
export async function stopDaemon() {
  inst.stopping = true;
  const d = inst.proc;
  if (!d || d.exitCode !== null || d.signalCode !== null) return;
  const gone = new Promise((r) => d.once("exit", r));
  d.kill("SIGTERM");
  if (await Promise.race([gone.then(() => true), sleep(8000).then(() => false)])) return;
  d.kill("SIGKILL");
  await gone;
}

// seedSession registers one session at proj with a whiteboard topic linking
// the fixture and the static page, and makes the daemon index it.
export async function seedSession(fx, base) {
  const env = { ...inst.env, WS_SKILLS_ROOT: path.join(inst.root, "no-skills"), WS_MCP_NO_DASHBOARD: "1" };
  const call = fixtureCLI(inst.ep, fx.proj, env);
  const fer = JSON.parse(await call("ferrule", { root: fx.proj, format: "json" }));
  const P = fx.up.port;
  const body = [
    `Dev server: [on localhost](http://localhost:${P}/), [on loopback four](http://127.0.0.1:${P}/errors), [on loopback six](http://[::1]:${P}/sandbox).`,
    "",
    `The dashboard itself: [own port](http://127.0.0.1:${inst.port}/health).`,
    "",
    "Static page: [site/app.html](site/app.html).",
  ].join("\n");
  const board = `<wb:topic name="Web card fixture"><wb:body>${body}</wb:body>` +
    '<wb:add class="check"><wb:title>Check the web card</wb:title></wb:add></wb:topic>';
  await call("whiteboard.update", { session_key: fer.session_key, commands: board });
  fx.rid = fixtureReplyID(fer.session_key);
  fx.root = fer.root;
  await beat(fx, base);
}
// beat writes the session's registration (its heartbeat an hour ahead, so
// it stays live however long the run takes) and an adapter snapshot, and
// nudges the daemon to index it.
export async function beat(fx, base) {
  const now = Date.now(), iso = (ms) => new Date(ms).toISOString().replace(/\.\d+Z$/, "Z");
  const dir = path.join(inst.env.WS_CACHE_HOME, "dashboard", "sessions", fx.rid);
  fx.at = fx.at || iso(now);
  write(path.join(dir, "registration.json"), JSON.stringify({ schema_version: 1, reply_id: fx.rid, project: fx.root, harness: "claude", registered_at: fx.at, heartbeat_at: iso(now + 3600_000) }));
  write(path.join(dir, "snapshot.json"), JSON.stringify({ schemaVersion: 1, replyId: fx.rid, adapter: "pi", updatedAt: now, heartbeatMs: 3600000, lead: { phase: "idle" } }));
  const r = await fetch(base + "/nudge", { method: "POST", body: JSON.stringify({ reply_id: fx.rid, project: fx.root }) });
  if (r.status !== 204) throw new Error(`nudge: HTTP ${r.status}`);
  const { name, value } = inst.cookie;
  await until("the session page", async () => (await fetch(`${base}/s/${fx.rid}`, { headers: { Cookie: `${name}=${value}` } })).ok, 10000);
}

// ------------------------------------------------------------ playwright --
export async function launchBrowser(headed = false) {
  const req = createRequire(import.meta.url);
  // Resolve the explicit module before looking under HOME, which acceptance
  // callers may isolate. An invalid override must fail rather than silently
  // selecting another Playwright installation.
  if (process.env.WS_PLAYWRIGHT_MODULE) {
    const pw = req(process.env.WS_PLAYWRIGHT_MODULE);
    return pw.chromium.launch({ headless: !headed });
  }
  const npx = path.join(os.homedir(), ".npm", "_npx");
  let dirs = [];
  try { dirs = fs.readdirSync(npx).map((d) => path.join(npx, d, "node_modules", "playwright")).filter((d) => fs.existsSync(path.join(d, "package.json"))); } catch { /* no npx cache */ }
  dirs.sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
  const errs = [];
  for (const d of dirs) {
    try {
      const pw = req(d);
      return await pw.chromium.launch({ headless: !headed });
    } catch (e) { errs.push(`${d}: ${String(e.message).split("\n")[0]}`); }
  }
  die(`no usable Playwright in the npx cache (${npx}); run \`npx playwright install chromium\` once.\n${errs.join("\n")}`);
}

// --------------------------------------------------------------- helpers --
export const WEB = '.bcard[data-kind="web"]';
export async function makeContext(browser, fx, o = {}) {
  const context = await browser.newContext({
    viewport: o.viewport || { width: 1700, height: 1000 },
    locale: "en-US",
    colorScheme: o.colorScheme || "light",
    reducedMotion: "reduce",
    acceptDownloads: true,
  });
  applyDefaultTimeouts(context);
  const page = await context.newPage();
  if (process.env.WEBCARD_TRACE) {
    // The session page's own view: each card frame load and each card
    // message, with the time since the page started.
    await page.addInitScript(() => {
      if (new URL(location.href).searchParams.get("frame") !== "1") return;
      const t0 = Date.now(), log = (s) => console.log(`[trace] ${(Date.now() - t0)} ${s}`);
      new MutationObserver(() => {
        for (const f of document.querySelectorAll("iframe.wc-frame:not([data-traced])")) {
          f.setAttribute("data-traced", "");
          f.addEventListener("load", () => log(`frame load ${f.getAttribute("src") || "(no src)"} connected=${f.isConnected}`));
        }
      }).observe(document, { childList: true, subtree: true });
      window.addEventListener("message", (e) => { if (e.data && e.data.wsWeb) log(`message ${e.data.wsWeb} ${e.data.path || ""}`); }, true);
    });
    page.on("console", (m) => { if (m.text().startsWith("[trace]")) console.log("    " + m.text()); });
  }
  const dialogs = [];
  page.on("dialog", (d) => { dialogs.push(d.message()); d.accept().catch(() => {}); });
  const posts = [];
  page.on("request", (r) => {
    if (r.method() === "POST") posts.push(new URL(r.url()).pathname);
    if (process.env.WEBCARD_TRACE && /\/web/.test(r.url())) console.log(`    ${Date.now() % 100000} ${r.method()} ${r.url().replace(/^http:\/\/[^/]+/, "")} [${r.frame() === page.mainFrame() ? "page" : r.frame().url().replace(/^http:\/\/[^/]+/, "")}]`);
  });
  // Keep page as the shell for browser input, top-level navigation checks,
  // and screenshots. Session DOM and its card/topic frames live one level
  // below it; reacquire that frame whenever the shell reloads.
  let session;
  // A modern load replaces the wrapper element. Resolve it from the card on
  // every poll instead of keeping a detached Frame across register/retry.
  async function wrapperFrame(card) {
    const frames = card.locator("iframe.wc-frame");
    if (!(await frames.count())) return null;
    const h = await frames.elementHandle();
    if (!h) return null;
    try {
      const f = await h.contentFrame();
      return f && !f.isDetached() && f.parentFrame() === session && /\/web\//.test(f.url()) ? f : null;
    } catch (e) {
      if (/Element is not attached|Frame was detached|Execution context was destroyed/.test(e.message)) return null;
      throw e;
    } finally {
      await h.dispose();
    }
  }
  const t = {
    page, context, fx, dialogs, posts,
    get session() { return session; },
    async sessionFrame() {
      session = await until("the shell's session frame", () => page.frames().find((f) => {
        if (f.isDetached() || f.parentFrame() !== page.mainFrame()) return false;
        const u = new URL(f.url());
        return u.pathname === `/s/${fx.rid}` && u.searchParams.get("frame") === "1";
      }), 15000);
      await until("the session page's web button", () => session.locator(".wnew").count(), 15000);
    },
    async reload() {
      await page.reload();
      await t.sessionFrame();
    },
    note: (s) => console.log(`  (${s})`),
    url: (host = "127.0.0.1") => `http://${host}:${fx.dport()}/s/${fx.rid}`,
    async open(host) {
      const url = t.url(host);
      await context.addCookies([{ ...inst.cookie, url: new URL(url).origin }]);
      await page.goto(url);
      await t.sessionFrame();
      // The one-column layout opens on Conversation and defers hidden topics.
      if (!await session.locator("#bcol").isVisible()) await session.locator('[data-cv-right="board"]:visible').click();
      await until("the board's topic", () => t.boardFrame(), 15000);
    },
    cards: () => session.locator(WEB),
    count: () => session.locator(WEB).count(),
    // Web references live in the rich editor, not the legacy #cchips tray.
    capsules: (kind) => session.locator(`#ctext + .wsc-editor [data-wsc-kind="${kind}"]`),
    async capsulePayload(kind, i = -1) {
      const capsules = t.capsules(kind);
      const capsule = i < 0 ? capsules.last() : capsules.nth(i);
      return JSON.parse(await capsule.getAttribute("data-wsc-payload"));
    },
    // Install before open(). Keep real stream handshakes and all other data,
    // but hold boot-change assets notifications after the session establishes.
    // Otherwise dashboard-stream-reload.js intentionally reloads the shell,
    // destroying the old wrappers whose recovery these scenarios exercise.
    async isolateDashboardReloads() {
      const paths = ["/rail/events", `/s/${fx.rid}/events`];
      const host = new URL(fx.base).host;
      const initialBoots = new Map(), latestBoots = new Map(), suppressed = new Map();
      let paused = false;
      await context.routeWebSocket((u) => u.protocol === "ws:" && u.host === host && paths.includes(u.pathname), (socket) => {
        const pathname = new URL(socket.url()).pathname;
        const server = socket.connectToServer();
        server.onMessage((message) => {
          // Forward binary envelopes and non-JSON data verbatim as well.
          let envelope;
          if (typeof message === "string") {
            try { envelope = JSON.parse(message); } catch { /* forward unchanged */ }
          }
          if (envelope?.event === "assets" && typeof envelope.data?.bootId === "string" && envelope.data.bootId) {
            const boot = envelope.data.bootId;
            if (!initialBoots.has(pathname)) initialBoots.set(pathname, boot);
            latestBoots.set(pathname, boot);
            if (paused && boot !== initialBoots.get(pathname)) {
              suppressed.set(pathname, (suppressed.get(pathname) || 0) + 1);
              return;
            }
          }
          socket.send(message);
        });
      });
      return {
        async hold() {
          await waitUntil("the shell and session streams' initial boot notifications", () => paths.every((p) => latestBoots.has(p)));
          paused = true;
          const before = paths.map((p) => ({ path: p, boot: latestBoots.get(p), count: suppressed.get(p) || 0 }));
          const heldSession = session;
          // Call after restart (and after advancing the fake clock, if used).
          return async () => {
            await waitUntil("new boot notifications held on both dashboard streams", () => before.every((s) =>
              latestBoots.get(s.path) !== s.boot && (suppressed.get(s.path) || 0) > s.count));
            assert(session === heldSession && !heldSession.isDetached(), "the shell reloaded during the stale-wrapper check");
          };
        },
      };
    },
    // card is the web card at index i in page order (-1: the last); a
    // scenario with one card uses it, otherwise opened() names the card.
    card: (i = -1) => (i < 0 ? session.locator(WEB).last() : session.locator(WEB).nth(i)),
    // opened runs fn and returns the web card it opened (a new card stands
    // at the head of the flow, so it is found by its id, not its place), or
    // the one card on the page when fn reopened an existing one.
    async opened(fn) {
      const ids = () => session.locator(WEB).evaluateAll((l) => l.map((e) => e.getAttribute("data-card")));
      const before = await ids();
      await fn();
      const id = await until("a new web card", async () => (await ids()).find((x) => !before.includes(x)), 6000);
      return session.locator(`${WEB}[data-card="${id}"]`);
    },
    // plusWeb opens a web card through the "+ Web" popover and returns it.
    async plusWeb(text) {
      return t.opened(async () => {
        await session.click(".wnew");
        await session.waitForSelector(".wpop:not([hidden]) .fpin");
        await session.fill(".wpop .fpin", text);
        await session.click(".wpop .btn.pr");
      });
    },
    // wrapper and inner are the card's wrapper frame and the proxied page.
    async wrapper(card) {
      let frame;
      await waitUntil("the card's wrapper frame", async () => {
        frame = await wrapperFrame(card);
        return !!frame;
      });
      return frame;
    },
    async inner(card, want) {
      let frame;
      await waitUntil("the card's proxied page", async () => {
        const w = await wrapperFrame(card), f = w && w.childFrames()[0];
        if (!f || f.isDetached()) return false;
        const u = new URL(f.url());
        if (u.protocol !== "http:" || !u.port ||
            !/^(127\.0\.0\.1|localhost|\[::1\]|[a-f0-9]{24}\.localhost)$/.test(u.hostname)) return false;
        if (want && !u.pathname.endsWith(want)) return false;
        try {
          if (!(await f.evaluate(() => document.readyState === "complete"))) return false;
        } catch (e) {
          // A load/retry can detach the frame or replace its document here.
          if (f.isDetached() || /Execution context was destroyed/.test(e.message)) return false;
          throw e;
        }
        if (f.isDetached() || w.isDetached()) return false;
        frame = f;
        return true;
      });
      return frame;
    },
    // swap runs fn, which loads the card's wrapper again (a reload, the
    // address bar), and waits for the new proxied page (another frame than
    // the one shown before) and its script: until the registration answers,
    // the old page still shows and still counts as ready.
    async swap(card, fn, want) {
      const w = await t.wrapper(card), old = w.childFrames()[0];
      await fn();
      await waitUntil("the card's wrapper to load again", async () => {
        const current = await wrapperFrame(card), f = current && current.childFrames()[0];
        return f && f !== old && !f.isDetached() && f.url() !== "about:blank";
      });
      await t.ready(card);
      return t.inner(card, want);
    },
    // ready waits for the card's injected script: pick usable.
    async ready(card) {
      await waitUntil("the card's pick to become usable", async () => {
        const b = card.locator(".bc-acts .wc-pick");
        return (await b.count()) && !(await b.isDisabled());
      });
    },
    async stored() {
      const raw = await session.evaluate((k) => localStorage.getItem(k), "ws.dashboard.cards." + fx.rid);
      const v = JSON.parse(raw || "null");
      const list = Array.isArray(v) ? v : (v && (v.cards || v.list)) || [];
      return list.filter((c) => c && c.kind === "web").map((c) => c.data);
    },
    async closeWebCards() {
      for (let n = await t.count(); n > 0; n = await t.count()) {
        await t.card(0).locator(".bc-close").click();
        const confirm = session.locator("dialog.ws-confirm[open]");
        // Static path cards ask even when registration was refused. Dev cards
        // close directly; wait for either causal result before proceeding.
        await waitUntil("card removal or static close confirmation", async () =>
          (await t.count()) < n || (await confirm.count()) > 0);
        if (await confirm.count()) await confirm.locator(".rdrow > button.danger").click();
        await waitUntil("the card to close", async () => (await t.count()) < n);
        await confirm.waitFor({ state: "detached" });
      }
    },
    // boardFrame is the topic body frame holding the fixture links.
    boardFrame: () => session.childFrames().find((f) => !f.isDetached() && !/\/web\//.test(f.url()) && f.url().indexOf("127.0.0.1:" + fx.up.port) < 0 && f.parentFrame() === session && f.childFrames().length === 0 && f.url() !== "about:blank") || null,
    async boardLink(text) {
      return until(`the board link "${text}"`, async () => {
        for (const f of session.childFrames()) {
          if (f.isDetached()) continue;
          const a = f.locator("a", { hasText: text });
          if (await a.count()) return a.first();
        }
        return null;
      });
    },
    async menu() {
      return until("the link menu", async () => {
        const m = session.locator(".lmenu");
        return (await m.count()) ? (await m.locator("button").allTextContents()) : null;
      }, 4000);
    },
    async menuPick(text) {
      await session.locator(".lmenu button", { hasText: text }).click();
    },
    // newTab runs fn and returns the tab it opened.
    async newTab(fn) {
      const p = context.waitForEvent("page", { timeout: 6000 });
      await fn();
      const tab = await p;
      await tab.waitForLoadState("domcontentloaded").catch(() => {});
      return tab;
    },
  };
  return t;
}


export async function openDev(t, pathname = "/") {
  const card = await t.plusWeb(`127.0.0.1:${t.fx.up.port}${pathname}`);
  await t.ready(card);
  return card;
}
