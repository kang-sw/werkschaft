import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { fixtureReplyID as replyID, scratchCookie } from "../headless-scratch.mjs";

const HERE = path.dirname(fileURLToPath(import.meta.url));
export const REPO = path.resolve(HERE, "../..");
export const TOOL = path.join(REPO, "agents-plugin-tool");
export const MOCKUP = path.join(REPO, "ai-docs/tickets/assets/261113-feat-ws-dashboard-session-rail-tree/session-rail-branch-indent-mockup.html");

export function die(msg) {
  console.error(`rail-headless: ${msg}`);
  process.exit(2);
}
export function assert(ok, msg) {
  if (!ok) throw new Error(msg);
}
export function near(got, want, what, tol = 0.6) {
  assert(Math.abs(got - want) <= tol, `${what} = ${got.toFixed(2)}px, want ${want}px`);
}
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export async function until(what, fn, ms = 8000) {
  const end = Date.now() + ms;
  for (;;) {
    const v = await fn();
    if (v) return v;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(60);
  }
}

// --------------------------------------------------------------- fixture --
// The seeded sessions. ws: the folder (alpha, beta, and gamma are
// repositories, alpha-feat alpha's linked worktree on feat/x, notes a plain
// folder); sub roots the session in a folder of it; ended folds the row;
// approval makes the row a hosted session whose present adapter reports
// its lead waiting on that tool approval (the tree scenario's roll-up), and
// hosted a hosted session with no wait (the row menu's viewed one).
export const LONG = "A very long session label that keeps going well past the edge";
export const SESSIONS = [
  ...Array.from({ length: 18 }, (_, i) => ({ key: `rail-a-${String(i + 1).padStart(2, "0")}`, ws: "alpha" })),
  { key: "rail-a-sub", ws: "alpha", sub: "sub" },
  { key: "rail-a-e1", ws: "alpha", ended: true },
  { key: "rail-a-e2", ws: "alpha", ended: true },
  { key: "rail-f-1", ws: "alpha-feat", harness: "codex" },
  { key: "rail-f-2", ws: "alpha-feat", harness: "pi" },
  { key: "rail-f-e1", ws: "alpha-feat", ended: true },
  { key: "rail-b-1", ws: "beta" },
  { key: "rail-b-2", ws: "beta" },
  { key: "rail-b-host", ws: "beta", hosted: true },
  { key: "rail-n-1", ws: "notes" },
  { key: "rail-g-main", ws: "gamma" },
  { key: "rail-g-exec", ws: "gamma", harness: "codex" },
  { key: "rail-g-ui", ws: "gamma", approval: { toolName: "Bash", argsPreview: "git push origin develop" } },
  { key: "rail-g-other", ws: "gamma" },
];
export const LABELS = { "rail-a-02": "Build bot", "rail-a-05": LONG };

export function writeJSON(file, value) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, JSON.stringify(value, null, 2) + "\n");
}
export function stamp(ms) { return new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z"); }

export function seed(root, env) {
  const git = (cwd, ...args) => {
    execFileSync("git", ["-c", "user.name=rail", "-c", "user.email=rail@example.invalid", "-c", "commit.gpgsign=false", ...args], { cwd, env, stdio: "pipe" });
  };
  const work = path.join(root, "work"), cache = env.WS_CACHE_HOME;
  const dirs = { alpha: path.join(work, "alpha"), "alpha-feat": path.join(work, "alpha-feat"), beta: path.join(work, "beta"), gamma: path.join(work, "gamma"), notes: path.join(work, "notes") };
  for (const name of ["alpha", "beta", "gamma"]) {
    fs.mkdirSync(dirs[name], { recursive: true });
    git(dirs[name], "init", "-q", "-b", "main");
    git(dirs[name], "commit", "--allow-empty", "-qm", "initial");
  }
  git(dirs.alpha, "worktree", "add", "-q", "-b", "feat/x", dirs["alpha-feat"]);
  dirs["alpha-empty"] = path.join(work, "alpha-empty");
  git(dirs.alpha, "worktree", "add", "-q", "-b", "empty", dirs["alpha-empty"]);
  fs.mkdirSync(path.join(dirs.alpha, "sub"), { recursive: true });
  fs.mkdirSync(dirs.notes, { recursive: true });
  writeJSON(path.join(env.WS_CONFIG_HOME, "dashboard", "workspaces.json"), {
    version: 1, workspaces: ["alpha", "beta", "gamma", "notes"].map((name) => ({ path: dirs[name] })),
  });
  const common = { alpha: path.join(dirs.alpha, ".git"), "alpha-feat": path.join(dirs.alpha, ".git"), beta: path.join(dirs.beta, ".git"), gamma: path.join(dirs.gamma, ".git"), notes: "" };
  const now = Date.now(), fx = { root, work, cache, dirs, rid: {}, project: {}, label: {}, live: [], ended: [] };
  fx.initialLayout = {
    schema_version: 1,
    worktree_admission: [["alpha-feat", "feat/x"], ["alpha-empty", "empty"]].map(([name, branch]) => ({
      repository: dirs.alpha, path: dirs[name], origin: "user", state: "admitted", branch,
    })),
  };
  writeJSON(path.join(cache, "dashboard", "rail-layout.json"), fx.initialLayout);
  SESSIONS.forEach((s, i) => {
    const rid = replyID(s.key), project = s.sub ? path.join(dirs[s.ws], s.sub) : dirs[s.ws];
    fx.rid[s.key] = rid;
    fx.project[s.key] = project;
    (s.ended ? fx.ended : fx.live).push(s.key);
    // The session record the dashboard's page source matches the
    // registration against: a top-level lead at the same root.
    writeJSON(path.join(cache, "sessions", s.key, "key.json"), { schema_version: 2, root: project, scope: "lead" });
    const dir = path.join(cache, "dashboard", "sessions", rid);
    const registered = now - (SESSIONS.length - i) * 60_000;
    const reg = { schema_version: 1, reply_id: rid, project, harness: s.harness || "claude", registered_at: stamp(registered) };
    if (common[s.ws]) reg.git_common_dir = common[s.ws];
    // A live row's heartbeat sits ahead of the clock, so the row stays live
    // however long the run takes, with no write (and no rail swap) to keep
    // it so.
    if (s.ended) reg.heartbeat_at = reg.ended_at = stamp(now - (40 + i) * 60_000);
    else reg.heartbeat_at = stamp(now + 60 * 60_000);
    if (s.approval || s.hosted) reg.hosted = true;
    writeJSON(path.join(dir, "registration.json"), reg);
    // A finished tool batch gives the row its last-tool time.
    const t = now - (i + 1) * 97_000;
    const snap = { schemaVersion: 1, replyId: rid, updatedAt: now, lead: { batches: [{ seq: 1, toolNames: ["Bash"], callCount: 1, failed: 0, startedAt: t - 2000, endedAt: t }] } };
    // A hosted row's approval wait is its lead's permission phase as a
    // present adapter reports it: a snapshot that names its adapter and,
    // stamped ahead of the clock like the heartbeat, never goes stale.
    if (s.approval) Object.assign(snap, { adapter: "claude", updatedAt: now + 60 * 60_000 }, { lead: { ...snap.lead, phase: "permission", permission: s.approval } });
    writeJSON(path.join(dir, "snapshot.json"), snap);
    if (LABELS[s.key]) {
      fx.label[s.key] = LABELS[s.key];
      writeJSON(path.join(dir, "label.json"), { label: LABELS[s.key] });
    }
  });
  return fx;
}

// A fixture registration is admitted through the isolated source's directory scan.
export function admit(t, key, ws, sequence) {
  const rid = replyID(key), project = t.fx.dirs[ws], now = Date.now();
  t.fx.rid[key] = rid;
  t.fx.project[key] = project;
  t.fx.live.push(key);
  writeJSON(path.join(t.fx.cache, "sessions", key, "key.json"), { schema_version: 2, root: project, scope: "lead" });
  const reg = { schema_version: 1, reply_id: rid, project, harness: "claude", registered_at: stamp(now + sequence * 2000), heartbeat_at: stamp(now + 3600000) };
  if (ws === "alpha") reg.git_common_dir = path.join(project, ".git");
  const dir = path.join(t.fx.cache, "dashboard", "sessions", rid);
  writeJSON(path.join(dir, "registration.json"), reg);
  writeJSON(path.join(dir, "snapshot.json"), { schemaVersion: 1, replyId: rid, updatedAt: now, lead: { batches: [] } });
}

// ---------------------------------------------------------------- daemon --
let daemon = null;
let stopping = false;
export function killDaemon() {
  if (daemon && daemon.exitCode === null && daemon.signalCode === null) {
    try { daemon.kill("SIGTERM"); } catch { /* already gone */ }
  }
}
process.on("exit", killDaemon);
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => { killDaemon(); process.exit(130); });

export function buildDaemonBin(root) {
  const bin = path.join(root, "bin", process.platform === "win32" ? "ws-mcp.exe" : "ws-mcp");
  console.log("building ws-mcp from this checkout ...");
  execFileSync("go", ["build", "-o", bin, "./cmd/ws-mcp"], { cwd: TOOL, stdio: "inherit" });
  return bin;
}
export async function launchDaemon(bin, root, env) {
  stopping = false;
  const log = fs.openSync(path.join(root, "daemon.log"), "a");
  daemon = spawn(bin, ["dashboard", "--port", "0"], { cwd: root, env, stdio: ["ignore", log, log] });
  daemon.on("exit", (code, sig) => { if (!stopping) console.error(`rail-headless: the daemon exited early (${code ?? sig}); see ${path.join(root, "daemon.log")}`); });
  const endpoint = path.join(env.WS_CACHE_HOME, "dashboard", "endpoint.json");
  const ep = await until("the daemon's endpoint file", () => {
    try {
      const v = JSON.parse(fs.readFileSync(endpoint, "utf8"));
      return v.pid === daemon.pid && v.port ? v : null;
    } catch { return null; }
  }, 20000);
  const base = `http://127.0.0.1:${ep.port}`;
  await until("the daemon's health", async () => { try { return (await fetch(base + "/health")).ok; } catch { return false; } }, 20000);
  return { base, cookie: await scratchCookie(ep), pid: daemon.pid };
}
// layoutOp posts one rail layout op as a dashboard page would (with the
// daemon's own Origin) and answers the HTTP status and the reply.
export async function layoutOp(base, cookie, body) {
  const headers = { "Content-Type": "application/json", Origin: base, Cookie: `${cookie.name}=${cookie.value}` };
  const r = await fetch(base + "/rail/layout", { method: "POST", headers, body: JSON.stringify(body) });
  return { status: r.status, reply: await r.json().catch(() => ({})) };
}
// Restore the fixture's initial layout by restarting the isolated daemon on a
// fresh SQLite database seeded from fx.initialLayout (the live daemon never
// re-reads rail-layout.json after cutover).
export async function resetLayout(state, fx) {
  await stopDaemon();
  const dash = path.join(fx.cache, "dashboard");
  for (const name of ["metadata.sqlite", "metadata.sqlite-wal", "metadata.sqlite-shm", "metadata.sqlite-journal", "tracker-hooks-v2.json"]) {
    fs.rmSync(path.join(dash, name), { force: true });
  }
  writeJSON(path.join(dash, "rail-layout.json"), fx.initialLayout);
  const next = await launchDaemon(state.bin, state.root, state.env);
  state.base = next.base;
  fx.cookie = next.cookie;
}
// Stop the daemon so WAL checkpoints and EXCLUSIVE lock releases, verify
// rail-layout.json was not rewritten post-cutover, read the persisted rail
// layout directly from metadata.sqlite, and restart the daemon.
export async function readStoredLayout(state, fx) {
  const dash = path.join(fx.cache, "dashboard");
  const legacyRaw = fs.readFileSync(path.join(dash, "rail-layout.json"), "utf8");
  const initialRaw = JSON.stringify(fx.initialLayout, null, 2) + "\n";
  assert(legacyRaw === initialRaw, "rail-layout.json was modified after SQLite cutover");
  await stopDaemon();
  const db = path.join(dash, "metadata.sqlite");
  const py = `
import json, sqlite3, sys
conn = sqlite3.connect(sys.argv[1])
order = []
row = conn.execute("SELECT workspace_order_json FROM rail_layout WHERE id = 1").fetchone()
if row and row[0]:
    order = json.loads(row[0])
workspaces = {}
for ws, body in conn.execute("SELECT workspace, body_json FROM rail_layout_workspaces"):
    workspaces[ws] = json.loads(body)
print(json.dumps({"workspace_order": order, "workspaces": workspaces}))
`;
  const out = execFileSync("python3", ["-c", py, db], { encoding: "utf8" });
  const next = await launchDaemon(state.bin, state.root, state.env);
  state.base = next.base;
  fx.cookie = next.cookie;
  return JSON.parse(out);
}
export async function stopDaemon() {
  stopping = true;
  if (!daemon || daemon.exitCode !== null || daemon.signalCode !== null) return;
  const gone = new Promise((r) => daemon.once("exit", r));
  daemon.kill("SIGTERM");
  if (await Promise.race([gone.then(() => true), sleep(8000).then(() => false)])) return;
  daemon.kill("SIGKILL");
  await gone;
}

// ------------------------------------------------------------ playwright --
export async function launchBrowser({ headed = false } = {}) {
  const npx = path.join(os.homedir(), ".npm", "_npx");
  let dirs = [];
  try { dirs = fs.readdirSync(npx).map((d) => path.join(npx, d, "node_modules", "playwright")).filter((d) => fs.existsSync(path.join(d, "package.json"))); } catch { /* no npx cache */ }
  dirs.sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
  const req = createRequire(import.meta.url), errs = [];
  for (const d of dirs) {
    try {
      const pw = req(d);
      return await pw.chromium.launch({ headless: !headed });
    } catch (e) { errs.push(`${d}: ${String(e.message).split("\n")[0]}`); }
  }
  die(`no usable Playwright in the npx cache (${npx}); run \`npx playwright install chromium\` once.\n${errs.join("\n")}`);
}

// --------------------------------------------------------------- helpers --
// LEGACY are the localStorage keys a browser kept the rail's order and stars
// under before the daemon kept them; a page imports them once.
export const LEGACY = { order: "ws.dashboard.railorder", stars: "ws.dashboard.stars", wsorder: "ws.dashboard.wsorder" };

// makeContext opens a fresh browser context (its own storage, so no draft or
// collapsed workspace leaks between scenarios) and gives the scenario its
// helpers; o.hasTouch emulates a touch screen.
export async function makeContext(browser, base, fx, o = {}) {
  const context = await browser.newContext({
    viewport: o.viewport || { width: 1700, height: 820 },
    locale: "en-US",
    colorScheme: o.colorScheme || "light",
    reducedMotion: "reduce",
    permissions: ["clipboard-read", "clipboard-write"],
    hasTouch: !!o.hasTouch,
  });
  await context.addCookies([{ ...fx.cookie, url: base }]);
  const page = await context.newPage();
  const t = {
    page, context, base, fx,
    rid: (key) => fx.rid[key],
    sel: (key) => `#rlist .rs[data-rid="${fx.rid[key]}"]`,
    // open shows the session key's page with its rail settled: every seeded
    // row present, the worktree list read (the linked worktree's branch
    // shown), and the viewed row marked.
    async open(key) {
      await page.goto(`${base}/s/${fx.rid[key]}`);
      await until("the rail to settle", () => page.evaluate(([n, live]) => {
        const rows = document.querySelectorAll("#rlist .rs");
        const br = [...document.querySelectorAll("#rlist .wthd .br")].map((b) => b.textContent);
        return rows.length === n && document.querySelectorAll("#rlist .rs:not(.ended)").length === live && br.includes("feat/x") && !!document.querySelector("#rlist .rs.cur");
      // Registry discovery has a 30s polling backstop (Index.DefaultPollInterval).
      }, [fx.live.length + fx.ended.length, fx.live.length]), 45000);
      await page.mouse.move(o.viewport ? o.viewport.width - 5 : 1695, 5);
    },
    railHash: () => page.evaluate(() => document.querySelector('[data-region="rail"]').getAttribute("data-h")),
    railNames: () => page.evaluate(() => [...document.querySelectorAll("#rlist .rs .rid")].map((e) => e.textContent)),
    // relabel posts a label for the session key through the label route,
    // which re-renders the rail: a real rail swap on every open page.
    async relabel(key, label) {
      const status = await page.evaluate(async ([rid, label]) => (await fetch(`/s/${rid}/label`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ label }) })).status, [fx.rid[key], label]);
      assert(status === 200, `relabel ${key}: HTTP ${status}`);
    },
    // group is the live reply-ids of the list the session key's row is in,
    // as shown.
    group: (key) => page.evaluate((rid) => {
      const r = document.querySelector(`#rlist .rs[data-rid="${rid}"]`);
      return [...r.parentNode.children].filter((c) => c.classList.contains("rs") && !c.classList.contains("ended")).map((c) => c.getAttribute("data-rid"));
    }, fx.rid[key]),
    keyOf: (rid) => Object.keys(fx.rid).find((k) => fx.rid[k] === rid),
    // wsOrder is the workspace sections' paths, as shown.
    wsOrder: () => page.evaluate(() => [...document.querySelectorAll("#rlist .rws")].map((w) => w.getAttribute("data-ws"))),
    // starred reports the session key's star shown pressed.
    starred: (key) => page.evaluate((rid) => {
      const b = document.querySelector(`#rlist .rs[data-rid="${rid}"] .star`);
      return !!b && b.getAttribute("aria-pressed") === "true";
    }, fx.rid[key]),
    // legacy is the retired local layout keys' values (null: not set).
    legacy: () => page.evaluate((keys) => keys.map((k) => localStorage.getItem(k)), Object.values(LEGACY)),
    // seedLegacy has the context's first page load find the retired local
    // layout (v: { order, stars, wsorder }, id lists) in localStorage, as a
    // browser that used the rail before the daemon kept its layout would.
    async seedLegacy(v) {
      const items = Object.entries(LEGACY).map(([name, k]) => [k, JSON.stringify(v[name] || [])]);
      await context.addInitScript((items) => {
        try {
          if (location.protocol !== "http:" || sessionStorage.getItem("rail-headless-seeded")) return;
          sessionStorage.setItem("rail-headless-seeded", "1");
          for (const [k, v] of items) localStorage.setItem(k, v);
        } catch { /* no storage here */ }
      }, items);
    },
    // barAt scrolls the rail list so the workspace's bar stands 100px below
    // the list's top (clear of the drag's edge scroll) and answers the bar's
    // box.
    async barAt(ws) {
      await page.evaluate((ws) => {
        const l = document.getElementById("rlist"), w = [...l.querySelectorAll(".rws")].find((s) => s.getAttribute("data-ws") === ws);
        l.scrollTop += w.querySelector(".wsbar").getBoundingClientRect().top - l.getBoundingClientRect().top - 100;
      }, ws);
      return t.box(`#rlist .rws[data-ws="${ws}"] > .wsbar`);
    },
    // pressBar puts the mouse down on the workspace's bar, on its name.
    async pressBar(ws) {
      const b = await t.box(`#rlist .rws[data-ws="${ws}"] > .wsbar .nm`);
      const at = { x: b.x + Math.min(10, b.width / 2), y: b.y + b.height / 2 };
      await page.mouse.move(at.x, at.y);
      await page.mouse.down();
      return at;
    },
    box: async (selector) => {
      const b = await page.locator(selector).first().boundingBox();
      assert(b, `${selector} has no box`);
      return b;
    },
    // press puts the mouse down on the grip of the session key's row.
    async press(key) {
      await page.locator(t.sel(key)).scrollIntoViewIfNeeded();
      const b = await t.box(`${t.sel(key)} .drgrip`);
      const at = { x: b.x + b.width / 2, y: b.y + 11 };
      await page.mouse.move(at.x, at.y);
      await page.mouse.down();
      return at;
    },
    dragging: () => page.evaluate(() => document.documentElement.classList.contains("rdragging")),
    line: () => page.evaluate(() => {
      const l = document.querySelector(".rdrop");
      if (!l || l.hidden) return null;
      const r = l.getBoundingClientRect();
      return { top: r.top, left: r.left, width: r.width };
    }),
    hint: () => page.evaluate(() => {
      const h = document.querySelector(".drhint");
      return h && !h.hidden ? h.textContent : "";
    }),
    listBox: () => page.evaluate(() => {
      const l = document.getElementById("rlist"), r = l.getBoundingClientRect();
      return { top: r.top, bottom: r.bottom, left: r.left, scrollTop: l.scrollTop, scroll: l.scrollHeight - l.clientHeight };
    }),
    setScroll: (top) => page.evaluate((top) => { document.getElementById("rlist").scrollTop = top; }, top),
    style: (selector, prop) => page.evaluate(([s, p]) => getComputedStyle(document.querySelector(s))[p], [selector, prop]),
    clip: () => page.evaluate(() => navigator.clipboard.readText()),
    // menu is the open row menu (null: none): its items' and its "move
    // under" list's texts, the list shown, the focused item's text, its box.
    menu: () => page.evaluate(() => {
      const m = document.querySelector(".rpop.rmenu");
      if (!m || m.hidden) return null;
      const r = m.getBoundingClientRect(), a = document.activeElement, sub = m.querySelector(".rmsub");
      const texts = (box) => (box ? [...box.children].filter((b) => b.getAttribute("role") === "menuitem").map((b) => b.textContent) : []);
      return { items: texts(m.querySelector(".rmlist")), sub: texts(sub), subShown: !!sub && !sub.hidden, focus: a && m.contains(a) ? a.textContent : null, left: r.left, top: r.top, bottom: r.bottom };
    }),
    // item clicks the open row menu's item named text (force: a disabled
    // one, which says why it does nothing).
    item: (text, force) => page.locator(".rpop.rmenu [role=menuitem]", { hasText: text }).first().click({ force: !!force }),
    // said is the rail's live line; toasts the toasts shown.
    said: () => page.evaluate(() => { const l = document.querySelector(".rlive"); return l ? l.textContent : null; }),
    toasts: () => page.evaluate(() => [...document.querySelectorAll(".wstoast")].map((e) => e.textContent)),
    // focused is the reply-id of the row whose link holds the focus ("" none).
    focused: () => page.evaluate(() => {
      const a = document.activeElement;
      return a && a.classList.contains("rl") && a.closest("#rlist .rs") ? a.closest(".rs").getAttribute("data-rid") : "";
    }),
    // rightClick right-clicks the session key's name, answering the point.
    async rightClick(key) {
      await page.locator(t.sel(key)).scrollIntoViewIfNeeded();
      const b = await t.box(`${t.sel(key)} .rid`);
      const at = { x: Math.round(b.x + Math.min(12, b.width / 2)), y: Math.round(b.y + b.height / 2) };
      await page.mouse.click(at.x, at.y, { button: "right" });
      return at;
    },
  };
  // swapWait is how long a scenario waits to be sure a swap the daemon sent
  // would have landed by now: a few times the measured round trip.
  t.swapWait = async () => {
    if (!fx.swapMs) {
      const h0 = await t.railHash(), start = Date.now();
      await t.relabel("rail-b-2", `probe ${start}`);
      await until("a probe swap", async () => (await t.railHash()) !== h0, 10000);
      fx.swapMs = Math.max(Date.now() - start, 50);
      console.log(`  (a label's rail swap lands in ${fx.swapMs}ms)`);
    }
    return Math.max(1500, fx.swapMs * 4);
  };
  return t;
}

// gammaLabels labels gamma's rows as the tree scenario does (메인, EXEC, UI;
// rail-g-other keeps its reply-id), so a scenario that reads them runs on
// its own too.
export async function gammaLabels(t) {
  for (const [k, l] of [["rail-g-main", "메인"], ["rail-g-exec", "EXEC"], ["rail-g-ui", "UI"]]) await t.relabel(k, l);
  await until("the labels in the rail", async () => { const n = await t.railNames(); return ["메인", "EXEC", "UI"].every((l) => n.includes(l)); });
}
// kidsOf is the reply-ids shown under the session key's row.
export function kidsOf(t, key) {
  return t.page.evaluate((p) => [...document.querySelectorAll(`#rlist .rkids[data-parent="${p}"] > .rs`)].map((r) => r.getAttribute("data-rid")), t.rid(key));
}
export const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
// toasted waits for a toast holding text.
export function toasted(t, text) {
  return until(`a toast saying "${text}"`, async () => (await t.toasts()).some((s) => s.includes(text)));
}
export const RENAME = "Rename (shown on this dashboard only)";
export const COPY = "Copy mailbox address";

// All setup operations use the isolated daemon, never a caller registration.
export async function applied(t, body) {
  const a = await layoutOp(t.base, t.fx.cookie, body);
  assert(a.status === 200 && a.reply.applied === true, `setup ${JSON.stringify(body)}: HTTP ${a.status} ${JSON.stringify(a.reply)}`);
}
export async function swapped(t, label) {
  const h = await t.railHash();
  await t.relabel("rail-b-1", label);
  await until(label, async () => (await t.railHash()) !== h && (await t.railNames()).includes(label));
}
