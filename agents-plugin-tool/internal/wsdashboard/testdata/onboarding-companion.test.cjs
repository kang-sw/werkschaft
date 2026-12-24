"use strict";
// Companion (Ch. 3) behavior tests split from onboarding.test.cjs to keep each
// test file under 40,960 bytes.
const test = require("node:test");
const assert = require("node:assert/strict");
const { h, page, flush, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";
const PACK = "dashboard.companion_pack";
const ENABLED = "dashboard.companion_enabled";
const LEVEL = "dashboard.companion_level";
const LANG = "workflow.lang";

function routes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }, { harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] },
    "/api/account/status": { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "idle" } }], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "POST /api/config/reset": { ok: true },
    "/api/companion/packs": { packs: [] }
  }, over || {});
}
function open(opts) {
  opts = opts || {};
  return page({
    mode: opts.mode || "index", local: opts.local, frame: opts.frame, pathname: opts.pathname, search: opts.search,
    routes: routes(opts.routes), parent: opts.parent,
    build: (doc, win) => {
      if (opts.home !== false) doc.body.appendChild(h(doc, "main#grid.dgrid", [h(doc, "div.dlanding", [h(doc, "div.dlogo")])]));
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
const snap = (extra) => ({
  entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }]
    .filter((e) => !(extra || []).some((x) => x.key === e.key))
    .concat(extra || [])
});

test("Companion explains itself and offers off/messenger/avatar; below avatar the cast stays one dimmed, inert note", async () => {
  const p = open();
  await flush();
  assert.equal(chapter(p), "vrm");
  assert.deepEqual(qa(p, ".wob-feat").map((f) => f.getAttribute("data-feature")), ["chat", "avatar", "guide"]);
  const seg = (v) => q(p, `[data-onboarding-level=${v}]`);
  assert.deepEqual(qa(p, "[data-onboarding-level]").map((b) => b.getAttribute("data-onboarding-level")), ["off", "messenger", "avatar"]);
  assert.equal(seg("messenger").getAttribute("role"), "radio");
  assert.equal(seg("off").getAttribute("aria-checked"), "true");
  assert.equal(seg("messenger").getAttribute("aria-checked"), "false");
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "off");
  assert.match(q(p, ".wob-tier[data-tier=enable]").text(), /vrm\.off_note/);
  const optIn = q(p, ".wob-tier[data-tier=avatar]");
  assert.equal(optIn.getAttribute("data-dim"), "1");
  assert.equal(optIn.hasAttribute("inert"), true);
  assert.equal(optIn.getAttribute("aria-disabled"), "true");
  assert.match(optIn.text(), /vrm\.off_cast_note/);
  assert.equal(!!q(p, ".wob-tier[data-tier=official]"), false, "the cast stays collapsed");
  assert.equal(!!q(p, ".wob-tier[data-tier=byo]"), false, "the upload stays collapsed");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "off leaves the step unfinished");

  seg("messenger").click();
  await flush();
  assert.deepEqual(sets(p), [{ scope: "global", key: LEVEL, value: "messenger" }]);
  assert.equal(seg("messenger").getAttribute("aria-checked"), "true");
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "messenger");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done", "messenger finishes the step at once");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|3,3");
  const ready = q(p, "[data-onboarding-ready=messenger]");
  assert.ok(ready, "messenger confirms with quick links");
  assert.equal(!!q(p, "[data-onboarding-open-messenger]"), false, "an unframed Home has no shell to open the Messenger in");
  assert.ok(q(p, "[data-onboarding-persona]"));
  assert.match(q(p, ".wob-tier[data-tier=avatar]").text(), /vrm\.messenger_cast_note/);
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").hasAttribute("inert"), true, "the cast stays muted at the messenger level");
  assert.deepEqual(plain(p.channels.filter((c) => c.name === "ws-companion-packs").map((c) => c.sent[0])), [{ type: "companion-packs-changed", pack: "" }]);

  seg("avatar").click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: LEVEL, value: "avatar" });
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "avatar");
  assert.equal(!!q(p, ".wob-tier[data-tier=avatar]"), false);
  assert.equal(q(p, ".wob-tier[data-tier=official]").hasAttribute("inert"), false, "avatar expands the official cast");
  assert.ok(q(p, ".wob-tier[data-tier=official]").querySelector(".wob-castcard[data-cast=byo]"), "and the upload beside it");
  assert.match(q(p, ".wob-tier[data-tier=enable]").text(), /vrm\.avatar_note/);
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "avatar without a pack is not done yet");

  seg("off").click();
  await flush();
  assert.deepEqual(sets(p).slice(-1)[0], { scope: "global", key: LEVEL, value: "off" });
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  assert.equal(sets(p).some((b) => b.key === ENABLED), false, "the step never writes the legacy enabled flag");
  assert.equal(p.log.some((c) => /brain|warm/.test(c.url)), false, "the chapter never wakes the companion brain");
});

test("an older daemon's enabled flag opens the chapter at the avatar level", async () => {
  const p = open({ routes: { "GET /api/config/snapshot": snap([{ key: ENABLED, value: true }]) } });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "avatar");
  assert.equal(q(p, "[data-onboarding-level=avatar]").getAttribute("aria-checked"), "true");
  assert.equal(NS(p).vrm.readLevel("messenger", true), "messenger", "a stored level wins");
  assert.equal(NS(p).vrm.readLevel(undefined, "true"), "avatar");
  assert.equal(NS(p).vrm.readLevel(undefined, false), "off");
});

test("a framed Home's messenger confirmation asks the shell to open the Messenger", async () => {
  const parent = { posted: [], WsShell: {}, location: { search: "" }, postMessage(m) { this.posted.push(plain(m)); } };
  let opened = "";
  const p = open({ frame: true, parent, routes: { "GET /api/config/snapshot": snap([{ key: LEVEL, value: "messenger" }]) }, build: (doc, win) => { win.wsOpenSettings = (href) => { opened = href; }; } });
  await flush();
  NS(p).open("vrm");
  await flush();
  q(p, "[data-onboarding-open-messenger]").click();
  assert.deepEqual(parent.posted.filter((m) => m.op === "open-messenger").map((m) => [m.wsShell, m.op]), [["onboarding", "open-messenger"]]);
  q(p, "[data-onboarding-persona]").click();
  assert.equal(opened, "/settings?section=companion_soul");
});

const ON = { "GET /api/config/snapshot": snap([{ key: LEVEL, value: "avatar" }]) };
const fetches = (p, url) => p.log.filter((c) => c.method === "POST" && c.url === url).map((c) => c.body);

test("Official cast: an empty catalog gets an honest note beside the bring-your-own card", async () => {
  const p = open({ routes: Object.assign({ "POST /api/companion/sources/fetch": { listing: { source: "official", kind: "remote", official: true, packs: [], errors: [] } } }, ON) });
  await flush();
  const get = q(p, "[data-onboarding-official]");
  assert.equal(get.disabled, false);
  assert.equal(fetches(p, "/api/companion/sources/fetch").length, 0, "the source is checked only on a click");
  get.click();
  assert.equal(q(p, "[data-onboarding-official-note]").getAttribute("data-onboarding-official-note"), "checking");
  await flush();
  assert.deepEqual(fetches(p, "/api/companion/sources/fetch"), [{ source: "official" }]);
  assert.equal(fetches(p, "/api/companion/sources/install").length, 0);
  const note = q(p, "[data-onboarding-official-note]");
  assert.equal(note.getAttribute("data-onboarding-official-note"), "empty");
  assert.equal(note.className, "wob-note", "not an error");
  assert.equal(note.textContent, "js.onboarding.vrm.official_empty");
  assert.equal(q(p, "[data-onboarding-official]").disabled, true);
  assert.deepEqual(qa(p, ".wob-castcard").map((c) => c.getAttribute("data-cast")), ["official", "byo"], "two cards, no placeholder");
  assert.equal(q(p, "[data-onboarding-byo]").disabled, false, "your own .vrm still works");
});

test("Official cast installs the first official pack and turns the companion on with it", async () => {
  let packs = [];
  const p = open({ routes: Object.assign({
    "/api/companion/packs": () => ({ packs }),
    "POST /api/companion/sources/fetch": { listing: { packs: [{ id: "x", status: "manual" }, { id: "wren", name: "Wren", status: "available" }] } },
    "POST /api/companion/sources/install": () => { packs = [{ id: "wren", name: "Wren", renderer: "vrm" }]; return { listing: { packs: [{ id: "wren", status: "installed", installed: true }] } }; }
  }, ON) });
  await flush();
  q(p, "[data-onboarding-official]").click();
  await flush();
  assert.deepEqual(fetches(p, "/api/companion/sources/install"), [{ source: "official", ids: ["wren"] }], "a hand-made directory is passed over");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "wren" }, { scope: "global", key: LEVEL, value: "avatar" }]);
  assert.equal(q(p, ".wob-castcard[data-cast=official]").getAttribute("data-state"), "done");
  assert.equal(q(p, "[data-onboarding-official]").textContent, "js.onboarding.vrm.in_use");
  assert.equal(q(p, "[data-onboarding-official]").disabled, true);
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.byo_apply");
  assert.match(q(p, "[data-onboarding-ready=avatar]").text(), /ready\|Wren/);
  assert.equal(q(p, ".wob-pack[data-pack=wren]").getAttribute("data-active"), "1");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(badge(p).textContent, "js.onboarding.badge.progress|3,3");
  assert.deepEqual(plain(p.channels.filter((c) => c.name === "ws-companion-packs").map((c) => [c.name, c.sent[0], c.closed])), [["ws-companion-packs", { type: "companion-packs-changed", pack: "wren" }, true]]);
  q(p, "[data-onboarding-level=messenger]").click();
  await flush();
  assert.equal(!!q(p, "[data-onboarding-ready=avatar]"), false, "leaving the avatar level retracts \"Wren is your companion now\"");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done", "messenger is still done");
  q(p, "[data-onboarding-level=avatar]").click();
  await flush();
  assert.match(q(p, "[data-onboarding-ready=avatar]").text(), /ready\|Wren/, "back at the avatar level the picked pack still answers");
});

test("an official source failure shows its reason and leaves the button usable", async () => {
  const p = open({ routes: Object.assign({ "POST /api/companion/sources/fetch": { status: 502, body: { error: "offline" } } }, ON) });
  await flush();
  q(p, "[data-onboarding-official]").click();
  await flush();
  const note = q(p, "[data-onboarding-official-note]");
  assert.equal(note.getAttribute("data-onboarding-official-note"), "error");
  assert.equal(note.getAttribute("role"), "alert");
  assert.equal(note.textContent, "offline");
  assert.equal(q(p, "[data-onboarding-official]").disabled, false);
  const NSv = NS(p).vrm;
  assert.equal(NSv.officialPick({ packs: [{ id: "a", status: "manual" }] }), null);
  assert.equal(NSv.installedPack({ listing: { packs: [{ id: "a", installed: true, error: "disk" }] } }, "a"), false);
});

test("Bring your own .vrm validates, imports a file dropped on its card, keeps the highlight over children, and links Settings", async () => {
  let packs = [], opened = "";
  const p = open({
    routes: Object.assign({
      "/api/companion/packs": () => ({ packs }),
      "POST /api/companion/packs/import-vrm": () => { packs = [{ id: "alice", name: "Alice", renderer: "vrm" }, { id: "dot", renderer: "sprite" }]; return { id: "alice", name: "Alice" }; }
    }, ON),
    build: (doc, win) => { win.wsOpenSettings = (href) => { opened = href; }; }
  });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-state"), "empty");
  assert.equal(q(p, "[data-onboarding-file]").accept, ".vrm");
  const api = NS(p).controller().stepApi;
  api.handleFile({ name: "notes.txt", size: 10 });
  assert.match(q(p, ".wob-feedback").text(), /invalid_ext/);
  api.handleFile({ name: "big.vrm", size: (32 << 20) + 1 });
  assert.match(q(p, ".wob-feedback").text(), /too_large/);
  const zone = q(p, "[data-onboarding-drop]");
  assert.equal(zone.getAttribute("data-cast"), "byo", "the bring-your-own card takes the drop");
  zone.dispatchEvent({ type: "dragover", dataTransfer: {} });
  assert.equal(zone.getAttribute("data-over"), "1");
  zone.dispatchEvent({ type: "dragleave", relatedTarget: zone.querySelector(".wob-cast-title") });
  assert.equal(zone.getAttribute("data-over"), "1", "moving onto a child keeps the highlight");
  zone.dispatchEvent({ type: "dragleave", relatedTarget: null });
  assert.equal(zone.getAttribute("data-over"), null, "leaving the zone clears it");
  const file = { name: "Alice.vrm", size: 2048 };
  zone.dispatchEvent({ type: "drop", dataTransfer: { files: [file] } });
  assert.match(q(p, ".wob-feedback").text(), /importing\|Alice\.vrm/);
  await flush();
  const imp = p.log.find((c) => c.method === "POST" && c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.equal(imp.url, "/api/companion/packs/import-vrm?name=Alice&filename=Alice.vrm");
  assert.equal(imp.opts.headers["Content-Type"], "model/gltf-binary");
  assert.equal(imp.opts.body, file, "the raw file is the body");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "alice" }, { scope: "global", key: LEVEL, value: "avatar" }]);
  assert.match(q(p, "[data-onboarding-ready]").text(), /ready\|Alice/);
  assert.equal(q(p, ".wob-vrm").getAttribute("data-state"), "populated");
  assert.equal(qa(p, ".wob-pack").length, 1, "only VRM packs are listed");
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.in_use", "the card that put the pack in place says so");
  q(p, "[data-onboarding-settings=companion]").click();
  assert.equal(opened, "/settings?section=companion_avatars");
});

test("the bring-your-own card shows only at the avatar level and its picker finishes Companion", async () => {
  let packs = [];
  const p = open({ routes: {
    "/api/companion/packs": () => ({ packs }),
    "POST /api/companion/packs/import-vrm": () => { packs = [{ id: "mine", name: "Mine", renderer: "vrm" }]; return { id: "mine", name: "Mine" }; }
  } });
  await flush();
  assert.equal(q(p, ".wob-vrm").getAttribute("data-level"), "off");
  assert.equal(!!q(p, "[data-onboarding-byo]"), false, "off: no upload card");
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").getAttribute("data-dim"), "1", "off: the avatar tier is one muted note");
  q(p, "[data-onboarding-level=messenger]").click();
  await flush();
  assert.equal(!!q(p, "[data-onboarding-byo]"), false, "messenger: no upload card");
  assert.equal(q(p, ".wob-tier[data-tier=avatar]").getAttribute("inert"), "");
  q(p, "[data-onboarding-level=avatar]").click();
  await flush();
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo", "the avatar level waits for a pack");
  assert.equal(!!q(p, ".wob-installed"), false, "no installed packs, no quick-pick list");
  const input = q(p, "[data-onboarding-file]");
  assert.equal(input.accept, ".vrm");
  let picks = 0;
  input.addEventListener("click", () => { picks++; });
  const apply = q(p, "[data-onboarding-byo]");
  assert.equal(apply.textContent, "js.onboarding.vrm.byo_apply");
  apply.click();
  assert.equal(picks, 1, "the pill opens the file picker");
  const file = { name: "Mine.vrm", size: 4096 };
  input.files = [file];
  input.dispatchEvent({ type: "change", target: input });
  await flush();
  const imp = p.log.find((c) => c.method === "POST" && c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.equal(imp.url, "/api/companion/packs/import-vrm?name=Mine&filename=Mine.vrm");
  assert.equal(imp.opts.body, file);
  assert.deepEqual(sets(p).slice(-2), [{ scope: "global", key: PACK, value: "mine" }, { scope: "global", key: LEVEL, value: "avatar" }], "the imported pack is activated");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(q(p, "[data-onboarding-byo]").textContent, "js.onboarding.vrm.in_use");
  assert.equal(q(p, "[data-onboarding-official]").textContent, "js.onboarding.vrm.official_get", "the official card is not the one in use");
});

test("installed packs offer a quick pick", async () => {
  const p = open({ routes: {
    "/api/companion/packs": { packs: [{ id: "a", name: "Aria", renderer: "vrm" }, { id: "b", name: "Bea", renderer: "vrm" }] },
    "GET /api/config/snapshot": snap([{ key: PACK, value: "a" }, { key: LEVEL, value: "avatar" }])
  } });
  await flush();
  assert.equal(chapter(p), "vrm", "all basic items set stays on Companion & Tour until finished");
  assert.equal(q(p, ".wob-pack[data-pack=a]").getAttribute("data-active"), "1");
  assert.equal(q(p, "[data-onboarding-use=a]").disabled, true);
  q(p, "[data-onboarding-use=b]").click();
  await flush();
  assert.equal(q(p, ".wob-pack[data-pack=b]").getAttribute("data-active"), "1");
  assert.deepEqual(sets(p), [{ scope: "global", key: PACK, value: "b" }, { scope: "global", key: LEVEL, value: "avatar" }]);
});

const WORK = "dashboard.companion_work_tier", BODY = "dashboard.companion_body_tier";
const AGENTS = "/api/companion/agents";
const agentSelect = (p, id = "work") => q(p, `[data-onboarding-agent=${id}]`);
const readback = (p, id = "work") => q(p, `[data-companion-agent-readback=${id}]`);
const resolution = (extra) => Object.assign({ configured: "auto", harness: "claude", model: "sonnet", effort: "high", available: true }, extra);
const agentData = (extra) => ({ resolved_agents: Object.assign({
  work: resolution(), body: resolution({ model: "haiku", effort: "" }),
  options: [{ value: "auto", kind: "auto" }, { value: "codex.large", kind: "harness", harness: "codex", model: "gpt-5", effort: "high" },
    { value: "agy.small", kind: "harness", harness: "agy", model: "gemini" }]
}, extra) });
function agentPage({ level = "messenger", work = "auto", body = "auto", pack = "", data = agentData(), overrides = {}, parent } = {}) {
  let opened = "";
  const p = open({ parent, routes: Object.assign({
    "GET /api/config/snapshot": snap([{ key: LEVEL, value: level }, { key: WORK, value: work }, { key: BODY, value: body }, { key: PACK, value: pack }]),
    [AGENTS]: data
  }, overrides), build: (_doc, win) => { win.wsOpenSettings = (href) => { opened = href; }; } });
  p.opened = () => opened;
  return p;
}
async function changeAgent(p, value, id = "work") {
  const select = agentSelect(p, id);
  select.value = value;
  select.dispatchEvent({ type: "change" });
  await flush();
}
function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}
function noBrainOrSoul(p) {
  assert.equal(p.log.some(c => /brain|warm|\/api\/companion\/soul/.test(c.url)), false);
}

test("Step 3 reads the live Brain choice back only and opens the Messenger picker only on a click", async () => {
  let picks = 0;
  const parent = { WsCompanionPicker: { available: () => true, open: () => { picks++; } } };
  const p = agentPage({ parent, work: "companion-work-binding:abc123", data: agentData({
    work: resolution({ configured: "codex.large", harness: "codex", model: "gpt-5" })
  }) });
  await flush();
  assert.equal(agentSelect(p), null, "the Brain row has no selector");
  assert.equal(agentSelect(p, "body"), null);
  const row = q(p, "[data-companion-agent-role=work]");
  assert.equal(row.getAttribute("data-companion-agent-readonly"), "1");
  assert.match(readback(p).text(), /codex · gpt-5 · high/);
  assert.equal(readback(p).classList.contains("ok"), true);
  assert.equal(q(p, "[data-companion-agent-source=work]").text(), "codex.large");
  assert.doesNotMatch(row.text(), /companion-work-binding|abc123/, "never the raw selector or marker");
  assert.equal(picks, 0, "Step 3 never opens the Messenger by itself");
  q(p, "[data-companion-agent-open=work]").click();
  assert.equal(picks, 1);
  assert.deepEqual(sets(p), [], "Step 3 writes no Brain config");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  q(p, "[data-onboarding-persona]").click();
  assert.equal(p.opened(), "/settings?section=companion_soul");
  noBrainOrSoul(p);
  const standalone = agentPage();
  await flush();
  assert.equal(q(standalone, "[data-companion-agent-open]"), null, "no picker link without a shell Messenger");
  assert.equal(q(standalone, "[data-companion-agent-source=work]").text(), "js.settings.companion.agents.auto");
  const unavailable = agentPage({ parent: { WsCompanionPicker: { available: () => false, open() { picks++; } } } });
  await flush();
  assert.equal(q(unavailable, "[data-companion-agent-open]"), null);
});

test("a choice saved in the Messenger refreshes Step 3; stale readbacks cannot publish over it", async () => {
  const old = deferred(), later = deferred();
  let gets = 0;
  const p = agentPage({ overrides: {
    [AGENTS]: () => {
      gets++;
      if (gets === 1) return old.promise;
      if (gets === 2) return agentData({ work: resolution({ direct: true, configured: "", harness: "codex", model: "", effort: "high" }) });
      return later.promise;
    }
  } });
  await flush();
  assert.equal(readback(p).text(), "js.settings.companion.agents.loading");
  const channel = p.channels.find(c => c.name === "ws-companion-choice");
  assert.ok(channel, "Step 3 listens for saved choices");
  channel.onmessage({ data: { saved: true } }); await flush();
  assert.equal(gets, 2);
  assert.equal(readback(p).text(), "codex · js.settings.companion.agents.default_model · high");
  assert.equal(q(p, "[data-companion-agent-source=work]").text(), "js.settings.companion.agents.direct");
  old.resolve(agentData()); await flush();
  assert.match(readback(p).text(), /^codex/, "the superseded initial GET is ignored");
  channel.onmessage({ data: { saved: true } }); await flush();
  assert.match(readback(p).text(), /^codex/, "the previous readback stays while re-reading");
  assert.equal(readback(p).classList.contains("is-pending"), true);
  assert.equal(readback(p).getAttribute("aria-busy"), "true");
  later.resolve(agentData()); await flush();
  assert.match(readback(p).text(), /^claude · sonnet/);
  assert.equal(readback(p).classList.contains("is-pending"), false);
  NS(p).open("workflow"); await flush();
  assert.equal(channel.closed, true, "leaving Step 3 closes its channel");
  noBrainOrSoul(p);
});

test("a direct Brain readback names its raw provider; a preset and Body read as before", async () => {
  const direct = agentPage({ level: "avatar", data: agentData({
    work: resolution({ direct: true, configured: "", harness: "werk", model: "llama-3", provider: "lmstudio" }),
    body: resolution({ model: "haiku", effort: "", provider: "anthropic" })
  }) });
  await flush();
  assert.equal(readback(direct).text(), "werk · llama-3 · lmstudio · high");
  assert.equal(readback(direct, "body").text(), "claude · haiku", "Body shows no provider");
  const preset = agentPage({ data: agentData({ work: resolution({ configured: "codex.large", harness: "codex", model: "gpt-5", provider: "openai" }) }) });
  await flush();
  assert.equal(readback(preset).text(), "codex · gpt-5 · high", "a preset reads as before");
  noBrainOrSoul(direct);
});

test("a failed global binding save rolls back and keeps the existing readback usable", async () => {
  const p = agentPage({ level: "avatar", body: "codex.large", overrides: { "POST /api/config/set": { status: 500, body: { error: "disk" } } } });
  await flush();
  await changeAgent(p, "agy.small", "body");
  assert.equal(agentSelect(p, "body").value, "codex.large");
  assert.equal(agentSelect(p, "body").disabled, false);
  assert.match(q(p, ".wob-feedback").text(), /save_failed/);
  assert.equal(p.log.filter(c => c.url === AGENTS).length, 1, "a failed write does not pretend to refresh");
  noBrainOrSoul(p);
});

test("missing bindings remain selectable with unavailable and fallback readbacks; completion stays non-blocking", async () => {
  const p = agentPage({ level: "avatar", pack: "alice", work: "missing.large", body: "missing.small", data: agentData({
    work: resolution({ configured: "missing.large", available: false, fallback_reason: "missing slot" })
  }) });
  await flush();
  assert.equal(agentSelect(p), null);
  assert.equal(q(p, "[data-companion-agent-source=work]").text(), "js.settings.companion.agents.auto", "a fallback launches on auto");
  assert.equal(agentSelect(p, "body").value, "missing.small");
  assert.match(agentSelect(p, "body").options.find(o => o.value === "missing.small").text(), /custom/);
  assert.equal(readback(p).classList.contains("fail"), true);
  assert.match(readback(p).text(), /unavailable/);
  assert.match(q(p, "[data-companion-agent-fallback=work]").text(), /missing slot/);
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.equal(q(p, "[data-onboarding-agent-default]"), null);
  noBrainOrSoul(p);
});

test("auto-only default-model guidance follows role availability and links Tiers settings", async () => {
  for (const available of [true, false]) {
    const p = agentPage({ data: agentData({ work: resolution({ available, model: "", fallback_reason: available ? "" : "not authenticated" }), options: [{ value: "auto", kind: "auto" }] }) });
    await flush();
    const hint = q(p, "[data-onboarding-agent-default=work]");
    assert.equal(!!hint, available);
    if (available) {
      assert.match(readback(p).text(), /claude · js.settings.companion.agents.default_model/);
      q(p, "[data-onboarding-agent-settings]").click();
      assert.equal(p.opened(), "/settings?section=tiers");
    } else {
      assert.equal(readback(p).classList.contains("fail"), true);
      assert.match(q(p, "[data-companion-agent-fallback]").text(), /not authenticated/);
    }
    noBrainOrSoul(p);
  }
  const mixed = agentPage({ level: "avatar", data: agentData({
    work: resolution({ available: false }), body: resolution({ model: "" }), options: [{ value: "auto", kind: "auto" }]
  }) });
  await flush();
  assert.equal(q(mixed, "[data-onboarding-agent-default=work]"), null);
  assert.ok(q(mixed, "[data-onboarding-agent-default=body]"));
});

test("agy terms show once for visible explicit harness, alias or bundle bindings, never auto", async () => {
  for (const opts of [
    { work: "agy.small", body: "agy.small", level: "avatar" },
    { data: agentData({ work: resolution({ configured: "custom-alias", harness: "agy" }), options: [{ value: "custom-alias", kind: "alias", target: "agy.small", harness: "agy" }] }) },
    { data: agentData({ work: resolution({ configured: "smart-bundle", harness: "agy" }), options: [{ value: "smart-bundle", kind: "bundle", harness: "agy" }] }) },
    { data: agentData({ work: resolution({ direct: true, configured: "", harness: "agy" }), options: [{ value: "auto", kind: "auto" }] }) }
  ]) {
    const p = agentPage(opts); await flush();
    assert.equal(qa(p, "[data-companion-agent-terms]").length, 1);
    assert.equal(q(p, "[data-companion-agent-terms]").text(), "js.lead.agy.terms");
  }
  for (const opts of [
    { body: "agy.small" }, // hidden body is irrelevant in messenger mode
    { data: agentData({ work: resolution({ harness: "agy" }) }) }, // auto is not explicit consent
    { data: agentData({ work: resolution({ configured: "agy.small", harness: "agy", fallback_reason: "pairing inactive" }) }) }, // a fallback is auto
    { level: "off", work: "agy.small" }
  ]) {
    const p = agentPage(opts); await flush();
    assert.equal(q(p, "[data-companion-agent-terms]"), null);
  }
});

test("avatar has both roles between choice and cards, independent persona guidance with or without a pack", async () => {
  for (const pack of ["", "alice"]) {
    const p = agentPage({ level: "avatar", pack, work: "auto", body: "agy.small", data: agentData({
      work: resolution({ available: false, fallback_reason: "offline" })
    }) });
    await flush();
    assert.ok(q(p, "[data-companion-agent-role=work][data-companion-agent-readonly]")); assert.ok(agentSelect(p, "body"));
    const tiers = q(p, ".wob-vrm").children.filter(n => n.classList.contains("wob-tier")).map(n => n.dataset.tier);
    assert.deepEqual(tiers.slice(0, 4), ["about", "enable", "agents", "official"]);
    assert.equal(agentSelect(p, "body").value, "agy.small");
    assert.ok(readback(p, "body"));
    assert.equal(qa(p, "[data-onboarding-persona]").length, 1);
    assert.match(q(p, "[data-onboarding-persona-note]").text(), /vrm.persona_note/);
    q(p, "[data-onboarding-persona]").click();
    assert.equal(p.opened(), "/settings?section=companion_soul");
    assert.equal(item(p, "vrm").getAttribute("data-status"), pack ? "done" : "todo");
    await changeAgent(p, "codex.large", "body");
    assert.deepEqual(sets(p).at(-1), { scope: "global", key: BODY, value: "codex.large" });
    noBrainOrSoul(p);
  }
});

test("older-daemon 404 degrades to load_failed and preserves custom selections, persona and VRM import", async () => {
  const p = agentPage({ level: "avatar", work: "custom.large", body: "custom.small", data: { status: 404, body: { error: "upgrade_required" } }, overrides: {
    "POST /api/companion/packs/import-vrm": { id: "alice", name: "Alice" }
  } });
  await flush();
  assert.equal(agentSelect(p, "body").value, "custom.small");
  assert.equal(q(p, "[data-companion-agent-source=work]"), null, "no saved-choice name without a readback");
  assert.equal(readback(p).classList.contains("warn"), true);
  assert.equal(readback(p).text(), "js.settings.companion.agents.load_failed");
  assert.ok(q(p, "[data-onboarding-persona]"));
  await NS(p).controller().stepApi.handleFile({ name: "alice.vrm", size: 2048 }); await flush();
  assert.equal(item(p, "vrm").getAttribute("data-status"), "done");
  assert.ok(q(p, "[data-onboarding-persona-note]"));
  noBrainOrSoul(p);
});

test("disposing Step 3 ignores a pending companion readback", async () => {
  const pending = deferred();
  const p = agentPage({ overrides: { [AGENTS]: () => pending.promise } });
  await flush();
  NS(p).open("workflow"); await flush();
  pending.resolve(agentData()); await flush();
  assert.equal(chapter(p), "workflow");
  assert.equal(agentSelect(p), null);
});

test("off does not load launch bindings or persona, and Companion sources stay below the byte cap", async () => {
  const p = agentPage({ level: "off" }); await flush();
  assert.equal(agentSelect(p), null);
  assert.equal(q(p, "[data-onboarding-persona]"), null);
  assert.equal(p.log.some(c => c.url === AGENTS), false);
  noBrainOrSoul(p);
  const fs = require("node:fs"), path = require("node:path");
  for (const file of [
    __filename,
    path.join(__dirname, "../assets/dashboard-onboarding-vrm.js"),
    path.join(__dirname, "../assets/dashboard-onboarding-vrm-ui.js"),
  ])
    assert.ok(fs.statSync(file).size < 40960, file);
});
