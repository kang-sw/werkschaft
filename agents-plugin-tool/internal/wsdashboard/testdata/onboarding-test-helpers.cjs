"use strict";
const { h, page, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";
const PACK = "dashboard.companion_pack";
const ENABLED = "dashboard.companion_enabled";
const LEVEL = "dashboard.companion_level";
const LANG = "workflow.lang";
const SEEDED = "dashboard.lang_seeded";
const CHAPTER_IDS = ["harness", "workflow", "vrm", "tier-routing", "compaction", "worktree", "review-gates"];

function routes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }, { harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] },
    "/api/account/status": { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "idle" } }], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "POST /api/config/reset": { ok: true },
    "/api/companion/packs": { packs: [] },
    "/api/release-notes": { lang: "en", binary_version: "0.55.0", default_version: "v0.55.0", versions: [{ version: "v0.55.0", date: "2026-12-03", subtitle: "Highlights", items: [{ category: "new", title: "Hub", body: "Guide" }] }] }
  }, over || {});
}
function landing(doc) { return h(doc, "div.dlanding", [h(doc, "div.dlogo")]); }
function railWorkspace(doc, target, worktree, name) {
  const title = h(doc, "span.nm");
  title.textContent = name || "Alpha";
  const bar = h(doc, "div.wsbar", [
    title,
    h(doc, `a[data-scope-entry="project"][data-settings-target="${target || "ws-1"}"]`)
  ]);
  const wt = h(doc, "div.rwt", [
    h(doc, `a[data-scope-entry="repo"][data-settings-target="${worktree || "wt-1"}"]`)
  ]);
  return h(doc, "aside.rail", [h(doc, "section.rws", [bar, wt])]);
}
// A parent window apart from the page (the vm hands the page its own global
// proxy for the sandbox, so the sandbox itself never equals window.parent);
// without WsShell the page still counts as unframed.
const parentWin = () => ({ location: { search: "" }, postMessage() {} });
function open(opts) {
  opts = opts || {};
  return page({
    mode: opts.mode || "index", local: opts.local, frame: opts.frame, pathname: opts.pathname, search: opts.search,
    navigator: opts.navigator, languages: opts.languages, tierRoutingAssets: opts.tierRoutingAssets,
    routes: routes(opts.routes), parent: opts.parent,
    build: (doc, win) => {
      if (opts.home !== false) doc.body.appendChild(h(doc, "main#grid.dgrid", [landing(doc)]));
      if (opts.build) opts.build(doc, win);
    },
    files: ONBOARDING_FILES
  });
}
const NS = (p) => p.win.WsOnboarding;
const q = (p, sel) => p.doc.querySelector(sel);
const qa = (p, sel) => p.doc.querySelectorAll(sel);
const plain = (v) => JSON.parse(JSON.stringify(v));
const sets = (p) => p.log.filter((c) => c.method === "POST" && c.url === "/api/config/set").map((c) => c.body);
const chapter = (p) => q(p, ".wob").getAttribute("data-chapter");
const item = (p, id) => q(p, `.wob-toc-item[data-chapter=${id}]`);
const badge = (p) => q(p, "[data-onboarding-badge]");
const reads = (p, url) => p.log.filter((c) => c.url.split("?")[0] === url).length;
const snap = (extra) => ({
  entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }]
    .filter((e) => !(extra || []).some((x) => x.key === e.key))
    .concat(extra || [])
});

module.exports = { DONE, PACK, ENABLED, LEVEL, LANG, SEEDED, CHAPTER_IDS, routes, landing, railWorkspace, parentWin, open, NS, q, qa, plain, sets, chapter, item, badge, reads, snap };
