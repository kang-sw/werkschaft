#!/usr/bin/env node
// Repository-local developer command: headless browser scenarios for the
// dashboard board's motion and scroll behaviour. Not shipped with any plugin
// package.
//
//     node scripts/board-headless.mjs serve [--topics N] [--closed N] [--keep-tmp]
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
//   observer  The shared visibility source (wbHistory.watch / seen): a topic
//             scrolled fully out of view fires onOut once, and a topic a swap
//             inserts is watched from that swap on.
//   hold      A visible rise holds within 1px through motion; scrolling it
//             out releases it to the head without shifting the new reader.
//   hold-selection  A real DOM text selection defers release until cleared.
//   hold-batch Two simultaneously visible rises hold, then leave in one scroll:
//             ONE public WsCards.settle and ONE new wbHistory.keep session
//             (re-anchoring calls are counted separately, not as starts).
//   hold-hidden An update waits while hidden, holds on show; a hidden exit
//             waits for a fresh first-zero visibility report on the next show.
//   hold-blur A board answer-note textarea defers a swap until blur; that
//             still swap retains the hold and compensation without animation.
//   hold-page  Load a real closed page after a rising hold, with no board swap;
//             release preserves its identities/cursor and batches exactly once.
//   hold-maximize  Maximize a held topic during an active keep; the sheet ends
//             that session and a late frame height starts no compensation.
//   hold-close  With serve --closed 65, expand one closed page, close a visible
//             topic folded in place, then release to the closed head; compare
//             identities and pagination with an offscreen, no-hold close.
//   hold-reopen  Reopen a visible closing hold as a fresh rising hold, retaining
//             its old placement and screen y, with expanded closed pages.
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
//     WS_CACHE_HOME and WS_CONFIG_HOME, port chosen by the OS, assets read
//     from this tree through WS_MCP_DASHBOARD_DEV_SOURCE). It seeds two
//     sessions, one with a live adapter snapshot and one without, each with a
//     board several viewports tall, prints both page URLs, and runs until
//     killed (Ctrl-C), then stops the daemon and removes the temp directory.
//     It never touches a daemon already running on this machine.
//   - `python scripts/dev.py rerun daemon` replaces this machine's shared dev
//     daemon with one built from this tree; any session page it serves
//     works. It restarts the daemon other sessions use.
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
// The scenarios need a dashboard session page (/s/<reply id>): the
// standalone whiteboard file page has no stream to inject into.
//
// Playwright is not a dependency of this repository. It is resolved from
// the npx cache (~/.npm/_npx/*/node_modules/playwright, newest version
// first), or from BOARD_HEADLESS_PLAYWRIGHT (a playwright package
// directory). To get it:
//
//     npx playwright@latest install chromium
//
// Adding a scenario: write `async function scenarioX(ctx)` using the shared
// helpers below (openBoard, waitQuiet, scrollToMiddle, growFrame,
// segments / trace, assertChanged; in the page, window.__bh: update,
// startSampler / mark / stopSampler, layout, scroller, keeping, writesOn),
// with ctx.check for an expectation the run goes on past and assert for a
// precondition, and add it to SCENARIOS.

import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const TOOL_DIR = path.join(REPO, "agents-plugin-tool");

// --- arguments ---------------------------------------------------------------

function parseArgs(argv) {
  const out = { _: [] };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (!a.startsWith("--")) { out._.push(a); continue; }
    const key = a.slice(2);
    const next = argv[i + 1];
    if (next === undefined || next.startsWith("--")) out[key] = true;
    else { out[key] = next; i++; }
  }
  return out;
}

class Failure extends Error {}
function assert(cond, msg) { if (!cond) throw new Failure(msg); }
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function log(...a) { console.log(...a); }

// --- Playwright from the npx cache --------------------------------------------

function versionKey(v) {
  const m = /^(\d+)\.(\d+)\.(\d+)(-.*)?$/.exec(v || "");
  if (!m) return [0, 0, 0, 0];
  return [+m[1], +m[2], +m[3], m[4] ? 0 : 1]; // a release sorts after its prereleases
}
function cmpVersion(a, b) {
  const x = versionKey(a), y = versionKey(b);
  for (let i = 0; i < 4; i++) if (x[i] !== y[i]) return x[i] - y[i];
  return 0;
}
function findPlaywright() {
  const dirs = [];
  if (process.env.BOARD_HEADLESS_PLAYWRIGHT) dirs.push(process.env.BOARD_HEADLESS_PLAYWRIGHT);
  const npx = path.join(os.homedir(), ".npm", "_npx");
  let found = [];
  try {
    for (const d of fs.readdirSync(npx)) {
      const p = path.join(npx, d, "node_modules", "playwright");
      try {
        const pkg = JSON.parse(fs.readFileSync(path.join(p, "package.json"), "utf8"));
        if (fs.existsSync(path.join(p, "index.mjs"))) found.push({ dir: p, version: pkg.version });
      } catch {}
    }
  } catch {}
  found.sort((a, b) => cmpVersion(b.version, a.version));
  return dirs.map((dir) => ({ dir, version: "(env)" })).concat(found)[0] || null;
}
async function loadPlaywright() {
  const pw = findPlaywright();
  if (!pw) {
    console.error("board-headless: Playwright not found in the npx cache (~/.npm/_npx/*/node_modules/playwright).");
    console.error("Get it with:  npx playwright@latest install chromium");
    console.error("or point BOARD_HEADLESS_PLAYWRIGHT at a playwright package directory.");
    process.exit(2);
  }
  const mod = await import(pathToFileURL(path.join(pw.dir, "index.mjs")).href);
  return { chromium: mod.chromium || (mod.default && mod.default.chromium), where: pw };
}

// --- serve: an isolated dev daemon with seeded sessions ----------------------

// childEnv is the environment the isolated ws-mcp processes run with: the
// caller's, minus every WS_* variable (a ws session's own keys, roots and
// cache homes must not leak in), plus the isolated homes.
function childEnv(tmp, extra) {
  const env = {};
  for (const [k, v] of Object.entries(process.env)) if (!k.startsWith("WS_")) env[k] = v;
  env.WS_CACHE_HOME = path.join(tmp, "cache");
  env.WS_CONFIG_HOME = path.join(tmp, "config");
  return Object.assign(env, extra || {});
}
function run(cmd, args, opts) {
  const r = spawnSync(cmd, args, Object.assign({ encoding: "utf8" }, opts));
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} failed (${r.status}): ${(r.stderr || "") + (r.stdout || "")}`.slice(0, 4000));
  return r.stdout;
}

function topicCommands(i) {
  const name = typeof i === "string" ? i : `T${String(i).padStart(2, "0")}`;
  const paras = [];
  for (let p = 0; p < 9; p++) {
    paras.push(`<p>${name} paragraph ${p + 1}: board motion fixture text that wraps over a couple of lines so the topic body frame stands well above a few hundred pixels tall, which is what makes the board overflow the viewport several times over.</p>`);
  }
  return `<wb:topic name="${name}"><wb:body><h3>${name}</h3>${paras.join("")}</wb:body></wb:topic>`;
}

// seedSession makes a project with one ws session and a board of n topics,
// and returns its reply id and canonical root.
function seedSession(tmp, bin, label, n, closed) {
  const proj = path.join(tmp, `proj-${label}`);
  fs.mkdirSync(path.join(proj, "ai-docs"), { recursive: true });
  fs.writeFileSync(path.join(proj, "ai-docs", "_index.md"), `# ${label}\n`);
  run("git", ["init", "-q", "."], { cwd: proj });
  const env = childEnv(tmp, {
    WS_RSRC_ROOT: path.join(REPO, "agents-plugin", "rsrc"),
    WS_SKILLS_ROOT: path.join(tmp, "no-skills"),
    WS_MCP_NO_DASHBOARD: "1",
  });
  const fer = JSON.parse(run(bin, ["call", "ferrule", JSON.stringify({ root: proj, format: "json" })], { cwd: proj, env }));
  let rid = null;
  // One update per topic, so each topic has its own last-change time.
  for (let i = 1; i <= n; i++) {
    const out = run(bin, ["call", "whiteboard.update", JSON.stringify({ session_key: fer.session_key, commands: topicCommands(i) })], { cwd: proj, env });
    const m = /ai-docs\/whiteboards\/([a-z0-9]+)\/index\.html/.exec(out);
    if (m) rid = m[1];
  }
  // Matching body-only closed topics provide renderer-derived close markup,
  // including real folded details and frame documents (not tiny mock sections).
  for (let i = 1; i <= closed; i++) {
    const name = `C${String(i).padStart(2, "0")}`;
    const commands = topicCommands(name) + `<wb:topic name="${name}"><wb:close result="done"/></wb:topic>`;
    run(bin, ["call", "whiteboard.update", JSON.stringify({ session_key: fer.session_key, commands })], { cwd: proj, env });
  }
  if (!rid) throw new Error(`no whiteboard reply id for the ${label} session`);
  return { rid, root: fer.root, key: fer.session_key };
}

async function waitFor(fn, ms, what) {
  const end = Date.now() + ms;
  for (;;) {
    try { const v = await fn(); if (v) return v; } catch {}
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(100);
  }
}

async function serve(args) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "board-headless-"));
  const n = +(args.topics || 18), closed = +(args.closed || 0);
  assert(Number.isInteger(closed) && closed >= 0, "--closed must be a nonnegative integer");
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
    const bin = path.join(tmp, "ws-mcp");
    log(`building ws-mcp from ${TOOL_DIR} ...`);
    run("go", ["build", "-o", bin, "./cmd/ws-mcp"], { cwd: TOOL_DIR });
    log(`seeding two sessions (${n} open, ${closed} closed topics each) ...`);
    const adapter = seedSession(tmp, bin, "adapter", n, closed);
    const board = seedSession(tmp, bin, "board", n, closed);
    const dashDir = path.join(tmp, "cache", "dashboard");
    const out = fs.openSync(path.join(tmp, "daemon.log"), "a");
    daemon = spawn(bin, ["dashboard", "--port", "0"], {
      cwd: tmp, stdio: ["ignore", out, out],
      env: childEnv(tmp, { WS_MCP_DASHBOARD_DEV_SOURCE: TOOL_DIR }),
    });
    daemon.on("exit", (code) => { if (!stopping) { console.error(`board-headless: daemon exited (${code}); log: ${path.join(tmp, "daemon.log")}`); stop(1); } });
    const ep = await waitFor(() => {
      const e = JSON.parse(fs.readFileSync(path.join(dashDir, "endpoint.json"), "utf8"));
      return e.pid === daemon.pid && e.port ? e : null;
    }, 20000, "the daemon's endpoint file");
    const base = `http://127.0.0.1:${ep.port}`;
    await waitFor(async () => (await fetch(base + "/health")).ok, 10000, "/health");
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
      const html = await waitFor(async () => { const r = await fetch(`${base}/s/${s.rid}?frame=1`); return r.ok ? r.text() : null; }, 10000, `/s/${s.rid}?frame=1`);
      const hasBar = /id="tabbar"/.test(html);
      if (hasBar !== wantBar) throw new Error(`/s/${s.rid}: #tabbar ${hasBar ? "present" : "absent"}, expected ${wantBar ? "present" : "absent"}`);
    }
    log(`daemon pid ${daemon.pid} on ${base} (temp ${tmp})`);
    log(`adapter page: ${base}/s/${adapter.rid}`);
    log(`board page:   ${base}/s/${board.rid}`);
    log("serving; Ctrl-C stops the daemon and removes the temp directory");
  } catch (e) {
    console.error(`board-headless serve: ${e.message}`);
    stop(1);
  }
}

// --- page helpers --------------------------------------------------------------

// INIT runs in every document before its scripts. In the page document (the
// top page, or the session page the iframe shell frames, ?frame=1) it wraps
// WebSocket so the harness reaches the page's stream socket, records the
// board region events the server sends, and spies on scrollTop writes from
// script (a keep session, restoreScroll) per element.
const INIT = () => {
  // The shell's session frame is a child of the top page. Chromium may run
  // this only in the frame's initial about:blank, whose window the
  // same-origin page then reuses, so the frame's URL is not checked here.
  // The body frames are grandchildren and are skipped.
  if (window.top !== window && window.parent !== window.top) return;
  const bh = (window.__bh = { sockets: [], board: null, writes: [] });
  const Native = window.WebSocket;
  class Captured extends Native {
    constructor(...a) {
      super(...a);
      bh.sockets.push(this);
      this.addEventListener("message", (e) => {
        try {
          const m = JSON.parse(e.data);
          if (m && m.event === "region" && m.data && m.data.name === "board") bh.board = { hash: m.data.hash, html: m.data.html };
        } catch {}
      });
    }
  }
  window.WebSocket = Captured;
  const d = Object.getOwnPropertyDescriptor(Element.prototype, "scrollTop");
  Object.defineProperty(Element.prototype, "scrollTop", {
    configurable: true,
    get() { return d.get.call(this); },
    set(v) { bh.writes.push({ el: this, t: performance.now() }); d.set.call(this, v); },
  });
};

// IN_PAGE installs the in-page half of the shared helpers on window.__bh.
const IN_PAGE = () => {
  const bh = window.__bh;
  const q = (sel, root) => Array.from((root || document).querySelectorAll(sel));
  bh.board_ = () => document.getElementById("r-board");
  bh.kind = () => (document.getElementById("tabbar") ? "adapter" : "board");
  bh.scroller = () => {
    const c = document.getElementById("bcol");
    const oy = c && getComputedStyle(c).overflowY;
    return c && (oy === "auto" || oy === "scroll") && c.scrollHeight > c.clientHeight ? c : document.scrollingElement;
  };
  bh.viewTop = (s) => (s === document.scrollingElement ? 0 : Math.max(0, s.getBoundingClientRect().top + s.clientTop));
  bh.viewBottom = (s) => (s === document.scrollingElement ? innerHeight : Math.min(innerHeight, s.getBoundingClientRect().top + s.clientTop + s.clientHeight));
  bh.topics = () => q("section.topic[data-topic]", bh.board_()).filter((n) => !n.classList.contains("closed"));
  bh.section = (name) => q("section.topic[data-topic]", bh.board_()).find((n) => n.getAttribute("data-topic") === name) || null;
  bh.closedSnapshot = () => {
    const board = bh.board_();
    return {
      identities: q("section.topic[data-topic]", board).map((n) => n.getAttribute("data-topic")).sort(),
      cursors: q("button.closed-more[data-closed-next]", board).map((n) => n.getAttribute("data-closed-next")),
      pages: q(".closed-page", board).length,
    };
  };
  // Topics by where they stand against the scroller's viewport.
  bh.layout = () => {
    const s = bh.scroller(), top = bh.viewTop(s), bottom = bh.viewBottom(s);
    return bh.topics().map((n) => {
      const r = n.getBoundingClientRect();
      return { name: n.getAttribute("data-topic"), top: r.top, bottom: r.bottom, where: r.bottom <= top ? "above" : r.top >= bottom ? "below" : "in" };
    });
  };
  bh.keeping = () => (window.wbHistory && window.wbHistory.keeping ? window.wbHistory.keeping(bh.scroller()) : null);
  bh.writesOn = (s) => bh.writes.filter((w) => w.el === s).length;
  bh.frames = () => q("iframe.doc-frame", bh.board_());
  // baseBoard is the board HTML the page last received, with its hash.
  bh.baseBoard = async () => {
    const live = bh.board_().getAttribute("data-h");
    if (bh.board && bh.board.hash === live) return bh.board;
    const r = await fetch(location.href, { cache: "no-store", credentials: "same-origin" });
    const page = new DOMParser().parseFromString(await r.text(), "text/html");
    const b = page.getElementById("r-board");
    if (!b || b.getAttribute("data-h") !== live) throw new Error(`the page's board (hash ${live}) is not the served one (${b ? b.getAttribute("data-h") : "none"}); reload the page`);
    return { hash: live, html: b.innerHTML };
  };
  // update builds the next board as the server would order it and
  // delivers it through the stream socket's own onmessage. Each topic in
  // names gets its last-change time set to now (so its section differs from
  // the HTML the page last saw) and moves to the head of the open topics,
  // the last named first. Each name in add is a new topic, made from a copy
  // of topic `from` under the new name (its section, keys and body frame
  // document renamed), put at the head. It reports which topics the morph
  // treated as changed: a topic whose section node, or whose body frame
  // element, is not the one it had, or that loads a next frame beside the
  // old one (frameGraft keeps a changed topic's section and loads its new
  // frame beside the old one).
  // allowDeferred permits the hidden/edit guards to queue the event. The
  // caller must later inspectUpdate(hash) and assert the same faithfulness
  // after it lands; existing callers still require an immediate swap.
  bh.update = async (names, add, opt) => {
    const base = await bh.baseBoard();
    const t = document.createElement("template");
    t.innerHTML = base.html;
    const box = t.content;
    const sectionIn = (name) => Array.from(box.children).find((n) => n.matches && n.matches("section.topic") && n.getAttribute("data-topic") === name);
    const head = () => Array.from(box.children).find((n) => n.matches && n.matches("section.topic[data-topic]:not(.closed)"));
    const stamp = (sec, at) => {
      const time = sec.querySelector(".tbar time.tago[data-at]");
      if (time) { time.setAttribute("data-at", String(at)); time.setAttribute("datetime", new Date(at).toISOString().replace(/\.\d+Z$/, "Z")); }
      else sec.setAttribute("data-bh-at", String(at));
    };
    let now = Date.now();
    for (const name of names || []) {
      const sec = sectionIn(name);
      if (!sec) throw new Error(`no topic ${name} in the board`);
      if (sec.classList.contains("closed")) throw new Error(`topic ${name} is closed`);
      stamp(sec, ++now);
      if (head() !== sec) box.insertBefore(sec, head());
    }
    for (const a of add || []) {
      const src = sectionIn(a.from);
      if (!src) throw new Error(`no topic ${a.from} in the board`);
      if (sectionIn(a.name)) throw new Error(`topic ${a.name} is already on the board`);
      // Rename every occurrence of the source topic's keys (data-topic,
      // data-key, data-doc, the frame document's wb-doc-key meta) and its
      // shown name.
      const esc = (x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
      const html = src.outerHTML.replace(new RegExp(`(["':])${esc(a.from)}(?=["'&])`, "g"), `$1${a.name}`).replace(new RegExp(`>${esc(a.from)}<`, "g"), `>${a.name}<`);
      const tt = document.createElement("template");
      tt.innerHTML = html;
      const sec = tt.content.firstElementChild;
      stamp(sec, ++now);
      box.insertBefore(sec, head());
    }
    if (opt && opt.transition) bh.transitionBoard(box, opt.transition, ++now);
    const html = t.innerHTML, hash = "bh" + now.toString(16);
    const ws = bh.sockets.find((s) => s.readyState === 1 && typeof s.onmessage === "function");
    if (!ws) throw new Error("no open stream socket on the page");
    const look = (n) => ({ n, frames: q("iframe.doc-frame:not(.doc-frame-next)", n) });
    const before = new Map(q("section.topic[data-topic]", bh.board_()).map((n) => [n.getAttribute("data-topic"), look(n)]));
    bh.mark("swap: " + (opt && opt.transition || (names || []).concat((add || []).map((a) => "+" + a.name)).join(", ")));
    ws.onmessage({ data: JSON.stringify({ event: "region", data: { name: "board", hash, html } }) });
    bh.board = { hash, html };
    const inspect = () => {
      const landed = bh.board_().getAttribute("data-h") === hash;
      const changed = [], added = [];
      q("section.topic[data-topic]", bh.board_()).forEach((n) => {
        const k = n.getAttribute("data-topic"), was = before.get(k), now = look(n);
        if (!was) { added.push(k); return; }
        const same = was.n === n && was.frames.length === now.frames.length && was.frames.every((f, i) => f === now.frames[i]) && !n.querySelector("iframe.doc-frame-next");
        if (!same) changed.push(k);
      });
      return { landed, hash, changed, added, order: bh.topics().map((n) => n.getAttribute("data-topic")) };
    };
    bh.inspectUpdate = (expected) => {
      if (expected !== hash) throw new Error(`no saved injection for ${expected}`);
      return inspect();
    };
    const result = inspect();
    if (!result.landed && !(opt && opt.allowDeferred)) throw new Error("the board swap did not land (held: a hidden tab, an edit, or a drag?)");
    return result;
  };
  // Public-boundary instrumentation only: no hold predicates, observers or
  // timers are replaced. A keep call reusing the active handle is a reanchor,
  // not a new session; counting calls alone would overcount boardKeepSettle.
  bh.instrument = () => {
    bh.events = [];
    const cards = window.WsCards, history = window.wbHistory;
    const settle = cards.settle, release = cards.release, keep = history.keep;
    cards.settle = function (...args) {
      bh.events.push({ type: "settle", t: performance.now() });
      return settle.apply(this, args);
    };
    cards.release = function (names) {
      bh.events.push({ type: "release", names: names.slice(), t: performance.now() });
      return release.apply(this, arguments);
    };
    history.keep = function (...args) {
      const prior = history.keeping(bh.scroller()), handle = keep.apply(this, args);
      if (handle.scroller !== bh.scroller()) throw new Error("keep used an unexpected scroller");
      bh.events.push({ type: prior === handle ? "reanchor" : "start", t: performance.now(), name: args[0].getAttribute("data-topic") });
      return handle;
    };
  };
  bh.hidden = (value) => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => value });
    document.dispatchEvent(new Event("visibilitychange"));
  };
  // The sampler records, per animation frame, each tracked topic's screen
  // top (getBoundingClientRect: what the user sees, transforms included)
  // and its own running translateY, the scroller's scrollTop, and whether a
  // keep session runs.
  bh.startSampler = (names) => {
    const s = bh.scroller(), t0 = performance.now(), samples = [];
    bh.sampling = { samples, on: true, t0 };
    const take = () => {
      const y = {}, ty = {};
      for (const name of names) {
        const n = bh.section(name);
        y[name] = n ? n.getBoundingClientRect().top : null;
        const m = n && /^matrix(3d)?\((.*)\)$/.exec(getComputedStyle(n).transform || "");
        ty[name] = m ? +m[2].split(",")[m[1] ? 13 : 5] : 0;
      }
      samples.push({ t: performance.now() - t0, st: s.scrollTop, keep: !!bh.keeping(), y, ty });
    };
    take();
    const tick = () => { if (!bh.sampling.on) return; take(); requestAnimationFrame(tick); };
    requestAnimationFrame(tick);
  };
  bh.mark = (label) => { if (bh.sampling && bh.sampling.on) bh.sampling.samples.push({ t: performance.now() - bh.sampling.t0, mark: label }); };
  bh.stopSampler = () => { bh.sampling.on = false; return bh.sampling.samples; };
};

// Phase 3 keeps a server-order closed inventory separate from rendered pages.
// Only the capped section is injected; morphBoard, not the harness, reconciles
// the pages the user fetched. Closed bodies come from the same seeded renderer
// as the open bodies, renamed like update()'s new-topic fixture.
const PHASE3_IN_PAGE = async (name) => {
  const bh = window.__bh, parse = (html) => {
    const t = document.createElement("template"); t.innerHTML = html; return t.content;
  };
  const base = parse((await bh.baseBoard()).html);
  const capped = Array.from(base.children).filter((n) => n.matches("section.topic.closed[data-topic]"));
  const more = base.querySelector("button.closed-more[data-closed-next]");
  if (capped.length !== 30 || !more) throw new Error("Phase 3 needs serve --closed 65 (a full closed cap plus fetched and remaining pages)");
  const inventory = capped.slice();
  let from = +more.getAttribute("data-closed-next");
  while (from) {
    const url = new URL(location.href); url.search = ""; url.pathname += "/closed"; url.searchParams.set("from", from);
    const response = await fetch(url, { credentials: "same-origin", cache: "no-store" });
    if (!response.ok) throw new Error(`closed fixture fetch: HTTP ${response.status}`);
    const page = parse((await response.json()).html);
    inventory.push(...page.querySelectorAll("section.topic.closed[data-topic]"));
    const next = page.querySelector("button.closed-more[data-closed-next]");
    const index = next ? +next.getAttribute("data-closed-next") : 0;
    if (index && index <= from) throw new Error("closed fixture cursor did not advance");
    from = index;
  }
  if (inventory.length <= 60) throw new Error("Phase 3 needs more than 60 closed topics so one click leaves a pagination cursor; use serve --closed 65");
  const original = base.querySelector(`section.topic[data-topic="${name}"]`);
  if (!original || original.classList.contains("closed")) throw new Error(`no open fixture ${name}`);
  const source = capped[0], sourceName = source.getAttribute("data-topic");
  // The optional fixture uses identical body text apart from topic names.
  // Remap stream ids too: a copied close must not duplicate the source's ids.
  let html = source.outerHTML.split(sourceName).join(name);
  for (const n of source.querySelectorAll("[id]")) {
    const id = n.getAttribute("id");
    html = html.split(id).join(`bh-${name}-${id}`);
  }
  const closed = parse(html).firstElementChild;
  const frame = closed.querySelector("details.tdoc:not([open]) iframe.doc-frame"), openFrame = original.querySelector("iframe.doc-frame");
  if (!frame || !openFrame) throw new Error("renderer fixtures need open and folded framed bodies");
  const bodyHTML = (f) => new DOMParser().parseFromString(f.getAttribute("srcdoc"), "text/html").querySelector(".doc-body").innerHTML;
  if (bodyHTML(frame) !== bodyHTML(openFrame)) throw new Error("renamed closed fixture body differs from the target; use matching serve fixtures");
  const names = (list) => list.map((n) => n.getAttribute("data-topic"));
  function closedOrder(list, target, closing) {
    return closing ? [target, ...list.filter((n) => n !== target)] : list.filter((n) => n !== target);
  }
  bh.phase3 = { name, original: original.outerHTML, closed: closed.outerHTML, inventory, promoted: names(capped).at(-1), closing: false };
  bh.transitionBoard = (box, operation, now) => {
    const state = bh.phase3, closing = operation === "close";
    if (!["close", "reopen"].includes(operation) || state.closing === closing) throw new Error(`invalid transition ${operation}`);
    const live = box.querySelector(`section.topic[data-topic="${name}"]`);
    if (!live || live.classList.contains("closed") !== !closing) throw new Error(`unexpected source state for ${operation}`);
    const section = parse(closing ? state.closed : state.original).firstElementChild;
    const time = section.querySelector(".tbar time[data-at]");
    if (!time) throw new Error("transition fixture has no renderer timestamp");
    time.setAttribute("data-at", String(now));
    time.setAttribute("datetime", new Date(now).toISOString().replace(/\.\d+Z$/, "Z"));
    live.remove();
    const byName = new Map(state.inventory.map((n) => [n.getAttribute("data-topic"), n]));
    byName.set(name, section);
    const order = closedOrder(names(state.inventory), name, closing);
    state.inventory = order.map((key) => byName.get(key));
    const anchor = box.querySelector("section.topic.closed, button.closed-more");
    if (!closing) box.insertBefore(section, box.querySelector("section.topic:not(.closed)"));
    // Replace only the server's cap, leaving the live fetched pages to morphBoard.
    const marker = document.createComment("closed cap"); box.insertBefore(marker, anchor);
    Array.from(box.children).filter((n) => n.matches("section.topic.closed, button.closed-more")).forEach((n) => n.remove());
    state.inventory.slice(0, 30).forEach((n) => box.insertBefore(n.cloneNode(true), marker));
    const button = more.cloneNode(true), remaining = state.inventory.length - 30;
    if (!/\d+/.test(button.textContent)) throw new Error("closed-more label has no rendered count");
    button.textContent = button.textContent.replace(/\d+/, String(remaining));
    box.insertBefore(button, marker); marker.remove();
    state.closing = closing;
  };
  return { promoted: bh.phase3.promoted, inventory: inventory.length };
};

// Browsers openBoard launched; main closes them on every exit path.
const BROWSERS = [];

// openBoard opens url in a fresh headless Chromium, waits for the board, its
// stream socket and its body frames' first heights, shows the board column
// on an adapter page, and returns { browser, page, tab, kind }. url may be the
// iframe shell (/s/<rid>): page is then the session page it frames (a
// Playwright Frame, which fills the window, so its coordinates are the
// tab's), and tab is the browser tab, which owns the mouse.
async function openBoard(ctx) {
  const { chromium } = await loadPlaywright();
  let browser;
  try {
    browser = await chromium.launch({ headless: !ctx.args.headed });
  } catch (e) {
    console.error(`board-headless: Chromium failed to launch: ${e.message.split("\n")[0]}`);
    console.error("Install it with:  npx playwright@latest install chromium");
    process.exit(2);
  }
  BROWSERS.push(browser);
  const tab = await browser.newPage({ viewport: { width: ctx.width, height: ctx.height } });
  tab.on("pageerror", (e) => ctx.errors.push(String(e)));
  await tab.addInitScript(INIT);
  await tab.goto(ctx.args.url, { waitUntil: "load" });
  let page = tab;
  if (await tab.evaluate(() => document.documentElement.hasAttribute("data-shell"))) {
    page = await waitFor(async () => tab.frames().find((f) => f.parentFrame() === tab.mainFrame() && /[?&]frame=1(&|$)/.test(f.url())) || null, 10000, "the shell's session frame");
    await page.waitForLoadState("load");
  }
  await page.evaluate(IN_PAGE);
  await page.waitForFunction(() => document.querySelectorAll("#r-board section.topic[data-topic]").length > 0, null, { timeout: 10000 });
  await page.waitForFunction(() => window.__bh.sockets.some((s) => s.readyState === 1 && typeof s.onmessage === "function"), null, { timeout: 10000 });
  const kind = await page.evaluate(() => window.__bh.kind());
  if (kind === "adapter") {
    const shown = await page.evaluate(() => { const c = document.getElementById("bcol"); return !!c && c.getClientRects().length > 0; });
    if (!shown) await page.click('#tabbar [data-tab="board"]');
  }
  // Body frames size themselves once loaded; wait until each reported.
  await page.waitForFunction(() => window.__bh.frames().every((f) => f.style.height), null, { timeout: 15000 }).catch(() => {});
  await waitQuiet(page);
  return { browser, page, tab, kind };
}

// waitQuiet waits until no keep session runs and the layout has stood still
// for a few frames.
async function waitQuiet(page, ms = 8000) {
  await page.waitForFunction(() => {
    const bh = window.__bh, sig = JSON.stringify(bh.layout().map((t) => Math.round(t.top))) + bh.scroller().scrollTop;
    if (bh.keeping()) { bh.quietSig = null; return false; }
    if (bh.quietSig === sig) { bh.quietN = (bh.quietN || 0) + 1; } else { bh.quietSig = sig; bh.quietN = 0; }
    return bh.quietN >= 5;
  }, null, { timeout: ms, polling: "raf" });
}

// scrollToMiddle puts the scroller at the middle of its range and returns
// the topic layout there.
async function scrollToMiddle(page) {
  await page.evaluate(() => { const s = window.__bh.scroller(); s.scrollTop = Math.round((s.scrollHeight - s.clientHeight) / 2); });
  await waitQuiet(page);
  return page.evaluate(() => window.__bh.layout());
}

// growFrame grows topic name's body frame by px and has the frame report
// its new height to the page the way its own reporter does (doc-frame.js:
// {wbDoc: "height", docKey, height} posted to the parent, which dashboard.js's
// message handler applies). A spacer is appended to the frame's .doc-body
// first, so the frame's own later reports agree. The report is posted
// explicitly because Chromium throttles rendering in an off-screen
// cross-origin frame (a sandboxed srcdoc body frame is one), so its
// ResizeObserver does not run until the frame scrolls into view. Resolves
// once the page sized the frame.
async function growFrame(page, name, px) {
  // A swapped-in frame loads beside the old one (.doc-frame-next) and
  // takes its place once drawn: grow the one shown.
  await page.waitForFunction((n) => !document.querySelector(`#r-board section.topic[data-topic="${n}"] iframe.doc-frame-next`), name, { timeout: 5000 })
    .catch(() => { throw new Failure(`topic ${name}'s next body frame never took its place`); });
  const handle = await page.$(`#r-board section.topic[data-topic="${name}"] iframe.doc-frame`);
  assert(handle, `topic ${name} has no body frame`);
  const before = await handle.evaluate((f) => f.getBoundingClientRect().height);
  const frame = await handle.contentFrame();
  assert(frame, `topic ${name}'s body frame has no document`);
  await frame.evaluate((px) => {
    const body = document.querySelector(".doc-body") || document.body, d = document.createElement("div");
    d.style.height = px + "px";
    d.className = "bh-spacer";
    body.appendChild(d);
    const key = document.querySelector('meta[name="wb-doc-key"]');
    window.parent.postMessage({ wbDoc: "height", height: Math.ceil(body.getBoundingClientRect().height), docKey: key && key.getAttribute("content") }, "*");
  }, px);
  await page.waitForFunction(([el, h]) => el.getBoundingClientRect().height >= h - 1, [handle, before + px], { timeout: 3000 })
    .catch(() => { throw new Failure(`topic ${name}'s body frame did not grow by ${px}px (stayed ~${before}px)`); });
}

// segments splits samples at their marks and reports, per segment and
// tracked topic, the largest |y - baseline| (baseline: the first sample,
// before any mark) and when it happened.
function segments(samples, names) {
  const base = samples.find((s) => s.y);
  const out = [];
  let cur = { label: "before", from: 0, worst: {} };
  out.push(cur);
  for (const s of samples) {
    if (s.mark) { cur = { label: s.mark, from: s.t, worst: {} }; out.push(cur); continue; }
    for (const name of names) {
      if (s.y[name] == null || base.y[name] == null) continue;
      const d = Math.abs(s.y[name] - base.y[name]);
      if (!cur.worst[name] || d > cur.worst[name].d) cur.worst[name] = { d, t: s.t };
    }
  }
  return out;
}
// assertChanged checks an injection's faithfulness: the morph changed
// exactly the topics updated and added exactly the topics added.
function assertChanged(r, changed, added = []) {
  const same = (x, y) => x.length === y.length && x.every((v) => y.includes(v));
  assert(same(r.changed, changed) && same(r.added, added),
    `the injected board changed [${r.changed}] and added [${r.added}], expected changed [${changed}] and added [${added}]: the synthetic board is not what the page last saw`);
}
// trace prints name's per-frame samples, marks included; a run of frames
// where nothing changed prints as one line.
function trace(samples, name) {
  const lines = [];
  let last = null, run = 0;
  const key = (s) => `${s.st.toFixed(1)}|${s.y[name] == null ? "-" : s.y[name].toFixed(1)}|${s.ty[name].toFixed(1)}|${s.keep}`;
  const flush = () => { if (run) lines.push(`         ... ${run} more frame(s) unchanged`); run = 0; };
  for (const s of samples) {
    if (s.mark) { flush(); lines.push(`  ${s.t.toFixed(0).padStart(5)}ms  -- ${s.mark}`); last = null; continue; }
    const k = key(s);
    if (k === last) { run++; continue; }
    flush();
    last = k;
    lines.push(`  ${s.t.toFixed(0).padStart(5)}ms  scrollTop=${s.st.toFixed(1).padStart(8)}  ${name}.y=${s.y[name] == null ? "-" : s.y[name].toFixed(1).padStart(8)}  translateY=${s.ty[name].toFixed(1).padStart(7)}  keep=${s.keep ? 1 : 0}`);
  }
  flush();
  return lines.join("\n");
}

// --- scenarios -----------------------------------------------------------------

async function scenarioKeep(ctx) {
  const { page, tab, kind } = await openBoard(ctx);
  log(`page kind: ${kind} (scroller: ${kind === "adapter" ? "#bcol" : "document"})`);
  const scrollerName = await page.evaluate(() => { const s = window.__bh.scroller(); return s === document.scrollingElement ? "document" : "#" + s.id; });
  assert(scrollerName === (kind === "adapter" ? "#bcol" : "document"), `the board scrolls in ${scrollerName} on a ${kind} page`);
  const lay = await scrollToMiddle(page);
  const above = lay.filter((t) => t.where === "above"), below = lay.filter((t) => t.where === "below"), inView = lay.filter((t) => t.where === "in");
  assert(above.length >= 3 && below.length >= 1 && inView.length >= 1, `the board must overflow both ways from the middle (above ${above.length}, in view ${inView.length}, below ${below.length}); seed more topics`);
  // The update above is the second topic (it rises past the head, off
  // screen); the update below is the bottom open topic, which rises past
  // the viewport to the head. The frame that grows late is the one the
  // first swap brought for the topic updated above: a swap's frames report
  // their heights late (load, reveal), which is what the compensation has
  // to hold through after the swap's own motion.
  const upAbove = above[1].name, lateGrow = upAbove, upBelow = below[below.length - 1].name;
  const tracked = inView.map((t) => t.name);
  log(`in view: ${tracked.join(", ")}; update above: ${upAbove}; update below: ${upBelow}; late frame: ${lateGrow}`);

  // 1. Two swaps, then a late frame height, sampled every animation frame.
  await page.evaluate((names) => window.__bh.startSampler(names), tracked);
  await sleep(50);
  assertChanged(await page.evaluate((n) => window.__bh.update([n]), upAbove), [upAbove]);
  await sleep(300);
  const b = await page.evaluate((n) => window.__bh.update([n]), upBelow);
  assertChanged(b, [upBelow]);
  assert(b.order[0] === upBelow && b.order[1] === upAbove, `the board order after both updates starts ${b.order.slice(0, 3).join(", ")}`);
  await sleep(1000);
  const keepAtLate = await page.evaluate((n) => { window.__bh.mark(`late frame height (${n} +300px)`); return !!window.__bh.keeping(); }, lateGrow);
  await growFrame(page, lateGrow, 300);
  await sleep(600);
  const samples = await page.evaluate(() => window.__bh.stopSampler());
  log(`sampled ${samples.filter((s) => s.y).length} frames over ${samples[samples.length - 1].t.toFixed(0)}ms; keep session when the late frame reported: ${keepAtLate ? "running" : "ended"}`);
  const failed = [];
  for (const seg of segments(samples, tracked)) {
    const parts = tracked.map((n) => seg.worst[n] ? `${n} ${seg.worst[n].d.toFixed(2)}px@${seg.worst[n].t.toFixed(0)}ms` : `${n} -`);
    const bad = tracked.filter((n) => seg.worst[n] && seg.worst[n].d > 1);
    log(`  [${seg.label}] from ${seg.from.toFixed(0)}ms: max |dy| ${parts.join(", ")}${bad.length ? "  <-- over 1px" : ""}`);
    if (bad.length) failed.push(`${seg.label}: ${bad.map((n) => `${n} moved ${seg.worst[n].d.toFixed(1)}px`).join(", ")}`);
  }
  if (failed.length || ctx.args.trace) console.error(`trace of ${tracked[0]} (screen y, transforms included):\n${trace(samples, tracked[0])}`);
  ctx.check(!failed.length, `topics in view moved more than 1px: ${failed.join("; ")}`);
  if (!failed.length) log("ok: topics in view held within 1px through both swaps and the late frame height");

  // 2. A user scroll during a session ends it, and the session writes no
  // more.
  await waitQuiet(page);
  const lay2 = await page.evaluate(() => window.__bh.layout());
  const above2 = lay2.filter((t) => t.where === "above");
  assert(above2.length >= 3, "too few topics above the viewport for the user-scroll part");
  const up2 = above2[1].name, grow2 = above2[above2.length - 1].name;
  assertChanged(await page.evaluate((n) => window.__bh.update([n]), up2), [up2]);
  const running = await page.evaluate(() => !!window.__bh.keeping());
  assert(running, "no keep session runs right after a board swap");
  const box = await page.evaluate(() => { const s = window.__bh.scroller(), t = window.__bh.viewTop(s), b = window.__bh.viewBottom(s); return { x: s === document.scrollingElement ? innerWidth / 2 : s.getBoundingClientRect().left + s.clientWidth / 2, y: (t + b) / 2 }; });
  await tab.mouse.move(box.x, box.y);
  await tab.mouse.wheel(0, 240);
  const ended = await page.waitForFunction(() => !window.__bh.keeping(), null, { timeout: 2000 }).then(() => true, () => false);
  ctx.check(ended, "the keep session still runs 2s after a user wheel scroll");
  // Let the wheel's own scroll finish before measuring.
  await page.waitForFunction(() => {
    const bh = window.__bh, st = bh.scroller().scrollTop;
    if (bh.lastSt === st) bh.stillN = (bh.stillN || 0) + 1; else { bh.lastSt = st; bh.stillN = 0; }
    return bh.stillN >= 10;
  }, null, { timeout: 3000, polling: "raf" });
  const probe = await page.evaluate(() => {
    const bh = window.__bh, s = bh.scroller(), t = bh.viewTop(s);
    const n = bh.topics().find((x) => x.getBoundingClientRect().bottom > t + 1);
    return { name: n.getAttribute("data-topic"), y: n.getBoundingClientRect().top, st: s.scrollTop, writes: bh.writesOn(s), anchorCss: getComputedStyle(s === document.scrollingElement ? document.documentElement : s).overflowAnchor };
  });
  await growFrame(page, grow2, 250);
  await sleep(400);
  const after = await page.evaluate((name) => { const bh = window.__bh; return { y: bh.section(name).getBoundingClientRect().top, st: bh.scroller().scrollTop, writes: bh.writesOn(bh.scroller()), keep: !!bh.keeping() }; }, probe.name);
  log(`after the user scroll: keep session ${after.keep ? "running" : "ended"}; scrollTop writes from script ${probe.writes} -> ${after.writes}; ${probe.name}.y ${probe.y.toFixed(1)} -> ${after.y.toFixed(1)} after ${grow2} grew 250px above (overflow-anchor ${probe.anchorCss})`);
  const okUser = [
    ctx.check(!after.keep, "a keep session started again without a swap"),
    ctx.check(after.writes === probe.writes, `the scroller took ${after.writes - probe.writes} scrollTop writes from script after the user scroll ended the session`),
    // With native anchoring off on the scroller the growth above must
    // show: nothing compensates it any more, so the scroll offset stays
    // (the topic's own y also follows other frames above that re-report
    // their heights meanwhile, so it is logged, not asserted). Where
    // native anchoring is back (the document between sessions) the
    // browser itself may compensate it, so only the absence of script
    // writes is checked.
    probe.anchorCss !== "none" || ctx.check(Math.abs(after.st - probe.st) <= 1 && after.y - probe.y > 100, `the scroll moved ${probe.st} -> ${after.st} (${probe.name}.y ${probe.y.toFixed(1)} -> ${after.y.toFixed(1)}) after a 250px growth above with no session running`),
  ].every(Boolean);
  if (ended && okUser) log("ok: a user scroll ended the session and the session no longer writes");
}

async function scenarioObserver(ctx) {
  const { page, kind } = await openBoard(ctx);
  log(`page kind: ${kind}`);
  const lay = await scrollToMiddle(page);
  const inView = lay.filter((t) => t.where === "in");
  assert(inView.length >= 1, "no topic in view");
  const target = inView[0].name;
  // seen() may already be visible from the dashboard's subscription. Wait
  // for OUR subscription's report before scrolling: its onOut transition
  // starts only after it has received a positive ratio of its own.
  await page.evaluate((name) => {
    const bh = window.__bh;
    bh.outs = 0;
    bh.obsVisible = false;
    bh.obsHandle = window.wbHistory.watch(bh.section(name), {
      onChange: (report) => { bh.obsVisible = report.visible; },
      onOut: () => { bh.outs++; },
    });
  }, target);
  await page.waitForFunction(() => window.__bh.obsVisible, null, { timeout: 2000 })
    .catch(() => { throw new Failure(`no in-view report for ${target} after watch()`); });
  // Scroll it fully out of view (past its bottom), then further.
  await page.evaluate((name) => {
    const bh = window.__bh, s = bh.scroller(), r = bh.section(name).getBoundingClientRect();
    s.scrollTop += r.bottom - bh.viewTop(s) + 40;
  }, target);
  await page.waitForFunction((name) => { const r = window.wbHistory.seen(window.__bh.section(name)); return r && r.ratio === 0; }, target, { timeout: 2000 })
    .catch(() => { throw new Failure(`${target} never reported ratio 0 after scrolling it out of view`); });
  await page.evaluate(() => { window.__bh.scroller().scrollTop += 300; });
  await sleep(300);
  const outs = await page.evaluate(() => { const bh = window.__bh; bh.obsHandle.unwatch(); return bh.outs; });
  log(`onOut fired ${outs} time(s) for ${target}`);
  assert(outs === 1, `onOut fired ${outs} times for one exit from view, expected 1`);
  log("ok: scrolling a topic fully out of view fired onOut once");

  // A topic a swap inserts is watched from that swap on: a new topic
  // (the server's next topic, made from a copy of one in view) lands at the
  // head of the board.
  await waitQuiet(page);
  const lay2 = await page.evaluate(() => window.__bh.layout());
  const from = (lay2.find((t) => t.where === "in") || lay2[0]).name, fresh = "BHNEW";
  const res = await page.evaluate(async ([from, name]) => {
    const bh = window.__bh;
    const r = await bh.update([], [{ name, from }]);
    const n = bh.section(name);
    return { r, present: !!n, watched: !!(n && n.wbWatch && n.wbWatch.node === n), head: bh.topics()[0] === n };
  }, [from, fresh]);
  assertChanged(res.r, [], [fresh]);
  assert(res.present && res.head, `the inserted ${fresh} section is not at the head of the board`);
  assert(res.watched, `the inserted ${fresh} section has no dashboard subscription (section.wbWatch)`);
  await page.waitForFunction((name) => window.wbHistory.seen(window.__bh.section(name)) !== null, fresh, { timeout: 2000 })
    .catch(() => { throw new Failure(`the inserted ${fresh} section has no visibility report after the swap`); });
  const first = await page.evaluate((name) => window.wbHistory.seen(window.__bh.section(name)).visible, fresh);
  await waitQuiet(page);
  // Bring it into view and expect a visible report.
  await page.evaluate(() => { window.__bh.scroller().scrollTop = 0; });
  await page.waitForFunction((name) => { const r = window.wbHistory.seen(window.__bh.section(name)); return r && r.visible; }, fresh, { timeout: 2000 })
    .catch(() => { throw new Failure(`the inserted ${fresh} section reported no visibility after being scrolled into view`); });
  log(`ok: the inserted ${fresh} section is watched (wbWatch; first report ${first ? "in view" : "out of view"}; in view once scrolled in)`);
}

// Phase 2 fixtures use real topic geometry, stream events and observer
// reports. No scenario calls release/settle itself or fabricates a report.
async function prepareHolds(ctx, count = 1) {
  const opened = await openBoard(ctx), { page, tab, kind } = opened;
  await tab.mouse.move(1, 1); // release must not depend on the runner's pointer
  const names = await page.evaluate((count) => {
    const bh = window.__bh, topics = bh.topics(), i = Math.floor(topics.length / 2);
    if (i < 3 || i + count + 2 >= topics.length) throw new Error("seed more topics for a middle-board hold fixture");
    const s = bh.scroller(), top = bh.viewTop(s), bottom = bh.viewBottom(s);
    const landmark = topics[i + count - 1];
    const y = count === 1 ? top + 70 : (top + bottom) / 2;
    s.scrollTop += landmark.getBoundingClientRect().top - y;
    return topics.slice(i, i + count).map((n) => n.getAttribute("data-topic"));
  }, count);
  await waitQuiet(page);
  const geometry = await page.evaluate((names) => {
    const bh = window.__bh, s = bh.scroller();
    return names.map((name) => {
      const r = bh.section(name).getBoundingClientRect();
      return { name, overlap: Math.min(r.bottom, bh.viewBottom(s)) - Math.max(r.top, bh.viewTop(s)), height: r.height };
    });
  }, names);
  assert(geometry.every((r) => r.overlap >= Math.min(48, r.height)), `hold fixture not sufficiently visible: ${JSON.stringify(geometry)}`);
  await page.evaluate(() => window.__bh.instrument());
  log(`page kind: ${kind}; visible rise candidate(s): ${names.join(", ")}`);
  return { ...opened, names };
}

async function checkStationary(ctx, page, names, label, noMotion = false) {
  const samples = await page.evaluate(() => window.__bh.stopSampler());
  assert(samples.filter((s) => s.y).length >= 8, `${label}: too few animation-frame samples`);
  let worst = 0, transform = 0;
  for (const seg of segments(samples, names)) {
    for (const name of names) if (seg.worst[name]) worst = Math.max(worst, seg.worst[name].d);
  }
  for (const s of samples) if (s.ty) for (const name of names) transform = Math.max(transform, Math.abs(s.ty[name]));
  log(`${label}: ${samples.filter((s) => s.y).length} frames, max |dy| ${worst.toFixed(2)}px; max |translateY| ${transform.toFixed(2)}px`);
  if (worst > 1 || (noMotion && transform > 0.01) || ctx.args.trace) console.error(trace(samples, names[0]));
  ctx.check(worst <= 1, `${label}: visible topic moved ${worst.toFixed(2)}px (limit 1px)`);
  if (noMotion) ctx.check(transform <= 0.01, `${label}: a still swap animated with translateY ${transform.toFixed(2)}px`);
}

function assertTopicOrder(actual, expected) {
  assert(JSON.stringify(actual) === JSON.stringify(expected), `hold changed logical topic order: [${actual}], expected [${expected}]`);
}

async function startHolds(ctx, page, names) {
  const originalOrder = await page.evaluate((names) => {
    const bh = window.__bh; bh.startSampler(names);
    return bh.topics().map((n) => n.getAttribute("data-topic"));
  }, names);
  assertChanged(await page.evaluate((names) => window.__bh.update(names), names), names);
  const held = await page.evaluate((names) => names.map((n) => window.WsCards.held(n)), names);
  if (!held.every(Boolean)) {
    const guards = await page.evaluate(() => ({
      hidden: document.hidden,
      maxMatches: Array.from(document.querySelectorAll("[data-max]")).map((n) => n.outerHTML.slice(0, 240)),
      order: window.__bh.topics().slice(0, 3).map((n) => n.getAttribute("data-topic")),
      keep: !!window.__bh.keeping(),
    }));
    throw new Failure(`visible rise failed to hold: ${JSON.stringify(held)}; guard evidence: ${JSON.stringify(guards)}`);
  }
  assertTopicOrder(await page.evaluate(() => window.__bh.topics().map((n) => n.getAttribute("data-topic"))), originalOrder);
  await sleep(450); // includes the entire 200ms board motion, not just its end
  await checkStationary(ctx, page, names, "visible rise");
  await waitQuiet(page);
  assert(await page.evaluate((names) => names.every((n) => !!window.WsCards.held(n)), names), "hold disappeared while its topic remained visible");
  assertTopicOrder(await page.evaluate(() => window.__bh.topics().map((n) => n.getAttribute("data-topic"))), originalOrder);
}

// Set the new reading position and capture its baseline in the SAME task,
// before IntersectionObserver can report the exit and drain the release batch.
async function scrollOut(page, names) {
  return page.evaluate((names) => {
    const bh = window.__bh, s = bh.scroller();
    if (bh.keeping()) throw new Error("release measurement must start after the swap's keep session ended");
    bh.events = [];
    const bottom = Math.max(...names.map((n) => bh.section(n).getBoundingClientRect().bottom));
    s.scrollTop += bottom - bh.viewTop(s) + 60;
    const tracked = bh.layout().filter((t) => t.where === "in" && !names.includes(t.name)).map((t) => t.name);
    if (!tracked.length || names.some((n) => bh.section(n).getBoundingClientRect().bottom > bh.viewTop(s))) throw new Error("scroll-out fixture could not put the holds above a new reader");
    bh.startSampler(tracked);
    return tracked;
  }, names);
}

async function waitReleased(page, names) {
  await page.waitForFunction((names) => names.every((n) => !window.WsCards.held(n)), names, { timeout: 3000 })
    .catch(async () => { throw new Failure(`holds did not release: ${JSON.stringify(await page.evaluate((names) => names.map((name) => {
      const n = window.__bh.section(name), r = n && n.wbHoldReport;
      return { name, held: window.WsCards.held(name), ratio: r && r.ratio, busy: n && n.matches(":focus-within, :hover"), selected: String(window.getSelection()) };
    }), names))}`); });
}

async function checkRelease(ctx, page, names, tracked, closed = false) {
  await waitReleased(page, names);
  await sleep(450);
  await checkStationary(ctx, page, tracked, "observer release anchor");
  const events = await page.evaluate(() => window.__bh.events);
  const settles = events.filter((e) => e.type === "settle"), starts = events.filter((e) => e.type === "start"), reanchors = events.filter((e) => e.type === "reanchor"), releases = events.filter((e) => e.type === "release");
  log(`release instrumentation: ${releases.length} batch(es), ${settles.length} public settle(s), ${starts.length} new keep session(s), ${reanchors.length} reanchor call(s)`);
  ctx.check(releases.length === 1 && releases[0].names.length === names.length && names.every((n) => releases[0].names.includes(n)), `expected one release batch for [${names}], got ${JSON.stringify(releases)}`);
  ctx.check(settles.length === 1, `expected ONE public WsCards.settle, got ${settles.length}`);
  ctx.check(starts.length === 1, `expected ONE new wbHistory.keep session, got ${starts.length} (plus ${reanchors.length} reanchors)`);
  await waitQuiet(page);
  const order = await page.evaluate((closed) => closed
    ? Array.from(window.__bh.board_().children).filter((n) => n.matches("section.topic.closed[data-topic]")).map((n) => n.getAttribute("data-topic"))
    : window.__bh.topics().map((n) => n.getAttribute("data-topic")), closed);
  const expected = names.slice().reverse(); // update's last named is newest
  ctx.check(expected.every((n, i) => order[i] === n), `released topics not at the server head: [${order.slice(0, names.length)}], expected [${expected}]`);
}

async function scenarioHold(ctx) {
  const { page, names } = await prepareHolds(ctx);
  await startHolds(ctx, page, names);
  const tracked = await scrollOut(page, names);
  await checkRelease(ctx, page, names, tracked);
  await page.evaluate(() => { window.__bh.scroller().scrollTop = 0; });
  await page.waitForFunction((name) => {
    const bh = window.__bh, r = bh.section(name).getBoundingClientRect(), s = bh.scroller();
    return r.bottom > bh.viewTop(s) && r.top < bh.viewBottom(s);
  }, names[0], { timeout: 2000 });
  log("ok: scrolling back shows the released topic at the head");
}

async function scenarioHoldSelection(ctx) {
  const { page, names } = await prepareHolds(ctx), name = names[0];
  await startHolds(ctx, page, names);
  const selected = await page.evaluate((name) => {
    const n = window.__bh.section(name), range = document.createRange(), sel = window.getSelection();
    range.selectNodeContents(n.querySelector(".tname"));
    sel.removeAllRanges(); sel.addRange(range);
    return !sel.isCollapsed && sel.getRangeAt(0).intersectsNode(n) && String(sel);
  }, name);
  assert(selected, "could not create a non-collapsed DOM selection in the held topic");
  const tracked = await scrollOut(page, names);
  await page.waitForFunction((name) => { const r = window.__bh.section(name).wbHoldReport; return r && r.ratio === 0; }, name, { timeout: 2000 });
  await sleep(150); // let the real zero-timeout release queue drain
  const deferred = await page.evaluate((name) => ({ held: !!window.WsCards.held(name), events: window.__bh.events, text: String(window.getSelection()) }), name);
  assert(deferred.held && deferred.text && !deferred.events.some((e) => e.type === "settle" || e.type === "release" || e.type === "start"), `selection did not defer the unseen release: ${JSON.stringify(deferred)}`);
  log(`ok: ratio 0 with DOM selection ${JSON.stringify(deferred.text)} deferred release`);
  await page.evaluate(() => { window.__bh.mark("clear DOM selection"); window.getSelection().removeAllRanges(); });
  await checkRelease(ctx, page, names, tracked);
}

async function scenarioHoldBatch(ctx) {
  const { page, names } = await prepareHolds(ctx, 2);
  await startHolds(ctx, page, names);
  const tracked = await scrollOut(page, names);
  await checkRelease(ctx, page, names, tracked);
}

async function scenarioHoldHidden(ctx) {
  const { page, names } = await prepareHolds(ctx), name = names[0];
  const before = await page.evaluate(() => window.__bh.board_().getAttribute("data-h"));
  await page.evaluate((names) => { window.__bh.startSampler(names); window.__bh.hidden(true); }, names);
  const pending = await page.evaluate((names) => window.__bh.update(names, [], { allowDeferred: true }), names);
  assert(!pending.landed, "hidden update landed before show");
  assertChanged(pending, []);
  await sleep(150);
  assert(await page.evaluate(([name, hash]) => window.__bh.board_().getAttribute("data-h") === hash && !window.WsCards.held(name) && !window.__bh.keeping() && !window.__bh.events.length, [name, before]), "hidden update changed the board, started a hold or ran compensation");
  await page.evaluate(() => { window.__bh.mark("show deferred update"); window.__bh.hidden(false); });
  const landed = await page.evaluate((hash) => window.__bh.inspectUpdate(hash), pending.hash);
  assert(landed.landed, "hidden update did not land on show");
  assertChanged(landed, names);
  assert(await page.evaluate((name) => !!window.WsCards.held(name), name), "shown update did not hold the visible topic");
  await sleep(450);
  await checkStationary(ctx, page, names, "hidden update / show");
  await waitQuiet(page);
  log("ok: hidden update waited; show evaluated geometry and held the visible rise");

  // A hidden exit invalidates the dashboard report. On show a resubscription
  // gets a FIRST ratio-0 report, not an onOut transition; onChange must release.
  await page.evaluate((name) => { window.__bh.oldWatch = window.__bh.section(name).wbWatch; window.__bh.hidden(true); }, name);
  const tracked = await scrollOut(page, names);
  await page.waitForFunction((name) => { const r = window.wbHistory.seen(window.__bh.section(name)); return r && r.ratio === 0; }, name, { timeout: 2000 });
  await sleep(150);
  assert(await page.evaluate((name) => !!window.WsCards.held(name) && window.__bh.section(name).wbHoldReport === null && !window.__bh.events.length, name), "hidden observer exit released a hold or retained a usable hidden report");
  await page.evaluate(() => { window.__bh.mark("show: fresh first-zero report"); window.__bh.hidden(false); });
  await checkRelease(ctx, page, names, tracked);
  assert(await page.evaluate((name) => {
    const n = window.__bh.section(name);
    return n.wbWatch !== window.__bh.oldWatch && n.wbHoldReport && n.wbHoldReport.ratio === 0;
  }, name), "show did not replace the watch and consume a fresh zero report");
  log("ok: hidden exit waited for the first fresh ratio-0 report on show");
}

async function scenarioHoldBlur(ctx) {
  const { page, names } = await prepareHolds(ctx), name = names[0];
  // The seeded body-only topics still have the real topic answer-note control;
  // it participates in boardRead/writeAnswers and the same editing() guard as
  // item answer inputs. Open it through its UI, not a test-created input.
  await page.evaluate((name) => {
    const n = window.__bh.section(name), toggle = n.querySelector(".tnote-toggle");
    if (!toggle) throw new Error("topic has no answer-note toggle");
    toggle.click();
    const input = n.querySelector("textarea.tnote");
    if (!input || input.hidden) throw new Error("answer-note textarea did not open");
    input.focus({ preventScroll: true });
  }, name);
  await waitQuiet(page);
  await page.evaluate((names) => { window.__bh.events = []; window.__bh.startSampler(names); }, names);
  const pending = await page.evaluate((names) => window.__bh.update(names, [], { allowDeferred: true }), names);
  assert(!pending.landed, "update landed while an answer input was focused");
  assertChanged(pending, []);
  await sleep(150);
  assert(await page.evaluate((name) => document.activeElement === window.__bh.section(name).querySelector("textarea.tnote") && !window.WsCards.held(name) && !window.__bh.keeping() && !window.__bh.events.length, name), "focused answer did not defer the entire swap");
  await page.evaluate(() => { window.__bh.mark("blur answer input"); document.activeElement.blur(); });
  await page.waitForFunction((hash) => window.__bh.board_().getAttribute("data-h") === hash, pending.hash, { timeout: 2000 });
  assertChanged(await page.evaluate((hash) => window.__bh.inspectUpdate(hash), pending.hash), names);
  assert(await page.evaluate((name) => !!window.WsCards.held(name), name), "blurred still swap did not hold the visible rise");
  await sleep(450);
  await checkStationary(ctx, page, names, "deferred focusout still swap", true);
  const events = await page.evaluate(() => window.__bh.events);
  ctx.check(events.filter((e) => e.type === "start").length === 1, `blurred still swap did not start one compensation session: ${JSON.stringify(events)}`);
  log("ok: answer-input blur landed the deferred swap with hold and compensation");
}

async function scenarioHoldPage(ctx) {
  const { page, names } = await prepareHolds(ctx);
  await startHolds(ctx, page, names);
  const before = await page.evaluate(() => {
    const bh = window.__bh, button = bh.board_().querySelector("button.closed-more[data-closed-next]");
    if (!button || button.getAttribute("data-closed-next") !== "30") throw new Error("hold-page needs an unexpanded closed cap; use serve --closed 65");
    return { snapshot: bh.closedSnapshot(), hash: bh.board_().getAttribute("data-h") };
  });
  // Playwright click would scroll this bottom-of-board control into view and
  // release the hold first. DOM click still runs the real delegated handler,
  // fetch and loadClosed replacement, without changing the reading position.
  await page.evaluate(() => window.__bh.board_().querySelector("button.closed-more[data-closed-next]").click());
  await page.waitForFunction(() => document.querySelector("#r-board .closed-page button.closed-more[data-closed-next='60']"), null, { timeout: 5000 });
  const loaded = await page.evaluate((names) => {
    const bh = window.__bh;
    bh.loadedClosedPage = bh.board_().querySelector(".closed-page");
    bh.loadedClosedTopics = Array.from(bh.loadedClosedPage.querySelectorAll("section.topic[data-topic]"));
    return { snapshot: bh.closedSnapshot(), held: names.every((n) => !!window.WsCards.held(n)), hash: bh.board_().getAttribute("data-h") };
  }, names);
  assert(loaded.held, "hold released before the real closed page finished loading");
  assert(loaded.hash === before.hash, "board swap intervened between hold and closed-page load");
  assert(loaded.snapshot.pages === 1 && loaded.snapshot.identities.length === before.snapshot.identities.length + 30 && before.snapshot.identities.every((n) => loaded.snapshot.identities.includes(n)), "closed-page load lost topics or did not add the next 30 topics");
  assertClosedIdentity(loaded.snapshot, loaded.snapshot, 60);
  log("ok: real closed-more fetch loaded 30 topics after the hold, without a board swap or premature release");
  await waitQuiet(page);
  const tracked = await scrollOut(page, names);
  await checkRelease(ctx, page, names, tracked);
  const released = await page.evaluate(() => {
    const bh = window.__bh;
    return { snapshot: bh.closedSnapshot(), samePage: bh.loadedClosedPage.isConnected && bh.loadedClosedPage === bh.board_().querySelector(".closed-page"), sameTopics: bh.loadedClosedTopics.every((n) => n.isConnected && bh.section(n.getAttribute("data-topic")) === n), hash: bh.board_().getAttribute("data-h") };
  });
  assert(released.samePage && released.sameTopics && released.hash === before.hash, "release replaced the fetched page/topic nodes or a board swap intervened");
  assertClosedIdentity(released.snapshot, loaded.snapshot, 60);
  log("ok: one release/settle/new keep retained the fetched page, topic identities and cursor 60");
}

async function scenarioHoldMaximize(ctx) {
  const { page, names } = await prepareHolds(ctx), name = names[0];
  // The swap, active-session check and real maximize click share one task.
  // No quiet wait can let the session expire before the callback is exercised.
  const opened = await page.evaluate(async (name) => {
    const bh = window.__bh, order = bh.topics().map((n) => n.getAttribute("data-topic"));
    const update = await bh.update([name]);
    if (!window.WsCards.held(name)) throw new Error("maximize fixture did not start a visible hold");
    if (!bh.keeping()) throw new Error("maximize fixture has no active board keep session");
    const n = bh.section(name), button = n.querySelector(".tbar .d-max");
    if (!button) throw new Error("topic has no real maximize button");
    button.click();
    return { update, order, actualOrder: bh.topics().map((n) => n.getAttribute("data-topic")), maximized: window.WsCards.maximized() && n.hasAttribute("data-max"), ended: !bh.keeping(), writes: bh.writesOn(bh.scroller()), keepCalls: bh.events.filter((e) => e.type === "start" || e.type === "reanchor").length };
  }, name);
  assertChanged(opened.update, names);
  assertTopicOrder(opened.actualOrder, opened.order);
  assert(opened.maximized && opened.ended, "real topic maximize callback did not end the active board keep session");
  log("ok: real topic maximize button ended the active board keep session before sheet layout");
  // Let the swapped-in frame take its place normally. Do not alter wbKeep,
  // the height callback, or any viewing guard to manufacture coverage.
  await page.waitForFunction((name) => !window.__bh.section(name).querySelector("iframe.doc-frame-next"), name, { timeout: 5000 });
  assert(await page.evaluate((name) => !!window.__bh.section(name).querySelector("iframe.doc-frame").wbKeep, name), "swapped-in frame no longer has its pending late-height keep marker");
  await growFrame(page, name, 300);
  await sleep(450);
  const after = await page.evaluate((name) => {
    const bh = window.__bh;
    return { maximized: window.WsCards.maximized() && bh.section(name).hasAttribute("data-max"), keep: !!bh.keeping(), writes: bh.writesOn(bh.scroller()), keepCalls: bh.events.filter((e) => e.type === "start" || e.type === "reanchor").length };
  }, name);
  assert(after.maximized && !after.keep, "late frame height started compensation under the maximized topic");
  assert(after.writes === opened.writes && after.keepCalls === opened.keepCalls, `late frame height wrote scrollTop or called keep under maximize: ${JSON.stringify({ opened, after })}`);
  log(`ok: late swapped-in body grew 300px under maximize; no compensation calls or scrollTop writes (${opened.writes} -> ${after.writes})`);
}

async function prepareClosing(ctx) {
  const opened = await prepareHolds(ctx), { page, tab, names } = opened, name = names[0];
  const fixture = await page.evaluate(PHASE3_IN_PAGE, name);
  await page.click("#r-board > button.closed-more[data-closed-next]");
  await page.waitForFunction(() => document.querySelector("#r-board .closed-page button.closed-more[data-closed-next='60']"), null, { timeout: 5000 });
  await tab.mouse.move(1, 1);
  await page.evaluate((name) => {
    const bh = window.__bh, s = bh.scroller();
    s.scrollTop += bh.section(name).getBoundingClientRect().top - bh.viewTop(s) - 70;
  }, name);
  await waitQuiet(page);
  const initial = await page.evaluate(() => window.__bh.closedSnapshot());
  assert(initial.pages === 1 && initial.cursors.join() === "60", `real closed-more click did not expand exactly one page: ${JSON.stringify(initial)}`);
  assert(new Set(initial.identities).size === initial.identities.length, "fixture already contains duplicate topic identities");
  log(`closed fixture: ${fixture.inventory} closed topics; real closed-more click expanded one page`);
  return { ...opened, fixture, initial };
}

function assertClosedIdentity(snapshot, initial, cursor) {
  assert(new Set(snapshot.identities).size === snapshot.identities.length, `duplicate topic identities: ${JSON.stringify(snapshot)}`);
  assert(JSON.stringify(snapshot.identities) === JSON.stringify(initial.identities), `topic identity set lost or gained a topic: ${JSON.stringify(snapshot)}`);
  assert(snapshot.pages === initial.pages && snapshot.cursors.join() === String(cursor), `closed-page reconciliation changed pages or cursor unexpectedly: ${JSON.stringify(snapshot)}`);
}

async function startClosing(ctx, opened) {
  const { page, names, initial } = opened, name = names[0];
  const before = await page.evaluate((name) => {
    const bh = window.__bh, n = bh.section(name), s = bh.scroller(), r = n.getBoundingClientRect();
    if (Math.min(r.bottom, bh.viewBottom(s)) - Math.max(r.top, bh.viewTop(s)) < Math.min(48, r.height)) throw new Error("closing fixture not sufficiently visible");
    bh.events = []; bh.startSampler([name]);
    return { at: window.WsCards.placement(n), order: bh.topics().map((n) => n.getAttribute("data-topic")) };
  }, name);
  assertChanged(await page.evaluate(() => window.__bh.update([], [], { transition: "close" })), names);
  await sleep(450);
  await checkStationary(ctx, page, names, "visible close folds in place");
  await waitQuiet(page);
  const after = await page.evaluate((name) => {
    const bh = window.__bh, n = bh.section(name), h = window.WsCards.held(name);
    return { held: h, order: Array.from(bh.board_().children).filter((n) => n.matches("section.topic") && (!n.classList.contains("closed") || n.getAttribute("data-topic") === name)).map((n) => n.getAttribute("data-topic")), closed: n.classList.contains("closed"), folded: !!n.querySelector("details.tdoc:not([open]) iframe.doc-frame"), openFolds: n.querySelectorAll("details.tdoc[open], details.topic-stream[open], details.settled[open]").length, snapshot: bh.closedSnapshot() };
  }, name);
  assert(after.held && after.held.closed && after.held.at === before.at, `visible close did not retain its old placement: ${JSON.stringify(after)}`);
  assert(after.closed && after.folded && after.openFolds === 0, "closing hold did not take the server's folded closed rendering");
  assert(JSON.stringify(after.order) === JSON.stringify(before.order), "closing hold left its old open-flow slot");
  assertClosedIdentity(after.snapshot, initial, 61);
  log("ok: visible close is folded at its old placement, with no duplicate/lost topic and cursor 61");
  return before;
}

async function scenarioHoldClose(ctx) {
  const opened = await prepareClosing(ctx), { page, names, initial } = opened;
  await startClosing(ctx, opened);
  const tracked = await scrollOut(page, names);
  await checkRelease(ctx, page, names, tracked, true);
  const released = await page.evaluate(() => window.__bh.closedSnapshot());
  assertClosedIdentity(released, initial, 61);

  // An independent page receives the identical synthetic server close while
  // the target is offscreen. Compare the actual morph's no-hold result, not
  // just an arithmetic expectation for its pagination.
  const control = await prepareClosing(ctx);
  assert(control.names[0] === names[0], "no-hold control selected a different topic");
  await control.page.evaluate(() => { window.__bh.scroller().scrollTop = 0; });
  await waitQuiet(control.page);
  assert(await control.page.evaluate((name) => {
    const bh = window.__bh; return bh.section(name).getBoundingClientRect().top >= bh.viewBottom(bh.scroller());
  }, names[0]), "no-hold control target is not offscreen");
  assertChanged(await control.page.evaluate(() => window.__bh.update([], [], { transition: "close" })), names);
  await waitQuiet(control.page);
  assert(await control.page.evaluate((name) => !window.WsCards.held(name), names[0]), "offscreen control unexpectedly started a hold");
  const unheld = await control.page.evaluate(() => window.__bh.closedSnapshot());
  assertClosedIdentity(unheld, control.initial, 61);
  assert(JSON.stringify(released) === JSON.stringify(unheld), `held release differs from no-hold identity/pagination result: ${JSON.stringify({ released, unheld })}`);
  log("ok: closing hold released to the server closed head; identities and data-closed-next match the no-hold path");
}

async function scenarioHoldReopen(ctx) {
  const opened = await prepareClosing(ctx), { page, names, initial, fixture } = opened, name = names[0];
  const before = await startClosing(ctx, opened);
  await page.evaluate((name) => {
    const bh = window.__bh; bh.oldClosingHold = window.WsCards.held(name); bh.startSampler([name]);
  }, name);
  const result = await page.evaluate(() => window.__bh.update([], [], { transition: "reopen" }));
  // Reopening pulls the former cap tail out of the fetched page into the
  // capped section. morphBoard replaces that node as well as the reopened one.
  assertChanged(result, [name, fixture.promoted]);
  await sleep(450);
  await checkStationary(ctx, page, names, "closing hold reopens as a rise");
  await waitQuiet(page);
  const reopened = await page.evaluate((name) => {
    const bh = window.__bh, h = window.WsCards.held(name);
    return { held: h, fresh: h !== bh.oldClosingHold, closed: bh.section(name).classList.contains("closed"), order: bh.topics().map((n) => n.getAttribute("data-topic")), snapshot: bh.closedSnapshot() };
  }, name);
  assert(reopened.fresh && reopened.held && !reopened.held.closed && reopened.held.at === before.at && !reopened.closed, `reopen did not replace the closing hold with a rise at the original placement: ${JSON.stringify(reopened)}`);
  assert(JSON.stringify(reopened.order) === JSON.stringify(before.order), "reopened rising hold left its old slot");
  assertClosedIdentity(reopened.snapshot, initial, 60);
  log("ok: in-view reopen lapses the closing hold and starts a fresh rising hold at the old place; closed cursor restored to 60");
}

const SCENARIOS = {
  keep: scenarioKeep,
  observer: scenarioObserver,
  hold: scenarioHold,
  "hold-selection": scenarioHoldSelection,
  "hold-batch": scenarioHoldBatch,
  "hold-hidden": scenarioHoldHidden,
  "hold-blur": scenarioHoldBlur,
  "hold-page": scenarioHoldPage,
  "hold-maximize": scenarioHoldMaximize,
  "hold-close": scenarioHoldClose,
  "hold-reopen": scenarioHoldReopen,
};

// --- main ----------------------------------------------------------------------

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const name = args._[0];
  if (name === "serve") return serve(args);
  if (!name || !SCENARIOS[name] || !args.url || args.url === true) {
    console.error("usage: node scripts/board-headless.mjs serve [--topics N] [--closed N] [--keep-tmp]");
    console.error(`       node scripts/board-headless.mjs <${Object.keys(SCENARIOS).join("|")}> --url <session page> [--width W] [--height H] [--headed]`);
    process.exit(2);
  }
  // check records a failed expectation and lets the scenario go on, so one
  // run reports every part; assert stops the scenario.
  const ctx = { args, width: +(args.width || 1440), height: +(args.height || 900), errors: [], failures: [] };
  ctx.check = (cond, msg) => { if (!cond) { ctx.failures.push(msg); console.error(`FAILED: ${msg}`); } return !!cond; };
  try {
    const t0 = Date.now();
    await SCENARIOS[name](ctx);
    if (ctx.errors.length) ctx.failures.push(`page errors: ${ctx.errors.join(" | ")}`);
    if (ctx.failures.length) throw new Failure(`${ctx.failures.length} check(s) failed:\n  - ${ctx.failures.join("\n  - ")}`);
    log(`PASS ${name} (${((Date.now() - t0) / 1000).toFixed(1)}s)`);
  } catch (e) {
    console.error(`FAIL ${name}: ${e instanceof Failure ? e.message : e.stack || e}`);
    process.exitCode = 1;
  } finally {
    for (const b of BROWSERS) await b.close().catch(() => {});
  }
}

main();
