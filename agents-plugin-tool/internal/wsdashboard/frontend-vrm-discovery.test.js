const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { page, flush } = require("./testdata/onboarding-fake-dom.cjs");

const key = "js.settings.companion.vrm.discovery";
const helper = "dashboard-vrm-discovery.js";
const tables = path.join(__dirname, "../wsi18n/tables");
const english = JSON.parse(fs.readFileSync(path.join(tables, "en.json"), "utf8"));
// plain drops the vm realm's prototypes so deepEqual compares values only.
const plain = v => JSON.parse(JSON.stringify(v));
function makeEl(doc) {
  return (tag, cls, text) => {
    const n = doc.createElement(tag);
    n.className = cls || "";
    n.dataset = {};
    n.append = (...children) => children.forEach(c => n.appendChild(c));
    n.prepend = (...children) => children.forEach(c => n.appendChild(c));
    if (text) n.textContent = text;
    return n;
  };
}
// describe lists a discovery paragraph's children by what a reader and a
// link follower see: tag, text, and each anchor's href, target, and rel.
function describe(paragraph) {
  return paragraph.children.map(c => ({
    tag: c.tagName, text: c.textContent, href: c.href || "", target: c.target || "", rel: c.rel || ""
  }));
}
function checkLinks(root) {
  const links = root.querySelectorAll("a").filter(a => /^https:\/\/(hub.vroid.com|vroid.com)/.test(a.href));
  assert.deepEqual(links.map(a => a.href), ["https://hub.vroid.com/", "https://vroid.com/studio"]);
  for (const a of links) {
    assert.equal(a.target, "_blank");
    assert.equal(a.rel, "noopener noreferrer");
    assert.match(a.textContent, /↗$/);
  }
  assert.match(links[0].parentNode.text(), /downloadable models/);
  assert.match(links[0].parentNode.text(), /license terms/);
}

test("Home onboarding VRM picker renders safe discovery links beside BYO upload", async () => {
  const p = page({ files: [helper, "dashboard-onboarding-vrm.js"] });
  const el = makeEl(p.doc);
  p.win.WsOnboarding.vrm.mount({
    el, t: k => english[k] || k,
    button: (cls, text) => el("button", cls, text),
    api: async () => ({ ok: true, data: { packs: [] } }),
    config: async k => k === "dashboard.companion_level" ? "avatar" : ""
  }, p.doc.body);
  await flush();
  checkLinks(p.doc.querySelector("[data-cast=byo]"));
});

test("Settings Companion VRM dropzone renders safe discovery links", () => {
  const p = page();
  p.win.WsSettingsCompanionShared = { state: {}, canEditKey: () => true };
  p.load([helper, "dashboard-settings-companion-packs.js"]);
  const el = makeEl(p.doc);
  const ctx = {
    el, tr: k => english[k] || k, scope: "global", byKey: new Map(),
    append: (n, ...children) => { n.append(...children); return n; },
    button: (cls, text) => el("button", cls, text),
    svgIcon: () => el("span")
  };
  checkLinks(p.win.WsSettingsCompanionPacks.renderVrmDropzone(ctx));
});

test("shared VRoid helper owns the link targets, safe attributes, and placeholder order", () => {
  const p = page({ files: [helper] });
  const H = p.win.WsVrmDiscovery;
  assert.deepEqual(plain(H.VROID_LINKS), [
    ["VRoid Hub ↗", "https://hub.vroid.com/"],
    ["VRoid Studio ↗", "https://vroid.com/studio"]
  ]);
  assert.ok(Object.isFrozen(H.VROID_LINKS));
  const el = makeEl(p.doc);
  const into = el("p");
  H.renderDiscovery(into, "A {1} then {0}.", text => el("span", "", text), label => el("a", "x", label));
  assert.deepEqual(plain(describe(into)), [
    { tag: "SPAN", text: "A ", href: "", target: "", rel: "" },
    { tag: "A", text: "VRoid Studio ↗", href: "https://vroid.com/studio", target: "_blank", rel: "noopener noreferrer" },
    { tag: "SPAN", text: " then ", href: "", target: "", rel: "" },
    { tag: "A", text: "VRoid Hub ↗", href: "https://hub.vroid.com/", target: "_blank", rel: "noopener noreferrer" },
    { tag: "SPAN", text: ".", href: "", target: "", rel: "" }
  ]);
  assert.equal(into.querySelectorAll("a")[0].className, "x");
});

test("onboarding and settings render the same discovery links through the shared helper", async () => {
  const ob = page({ files: [helper, "dashboard-onboarding-vrm.js"] });
  const obEl = makeEl(ob.doc);
  ob.win.WsOnboarding.vrm.mount({
    el: obEl, t: k => english[k] || k,
    button: (cls, text) => obEl("button", cls, text),
    api: async () => ({ ok: true, data: { packs: [] } }),
    config: async k => k === "dashboard.companion_level" ? "avatar" : ""
  }, ob.doc.body);
  await flush();
  const obPara = ob.doc.querySelector("[data-cast=byo]").querySelector("a").parentNode;

  const st = page();
  st.win.WsSettingsCompanionShared = { state: {}, canEditKey: () => true };
  st.load([helper, "dashboard-settings-companion-packs.js"]);
  const stEl = makeEl(st.doc);
  const stPara = st.win.WsSettingsCompanionPacks.renderVrmDropzone({
    el: stEl, tr: k => english[k] || k, scope: "global", byKey: new Map(),
    append: (n, ...children) => { n.append(...children); return n; },
    button: (cls, text) => stEl("button", cls, text),
    svgIcon: () => stEl("span")
  }).querySelector("a").parentNode;

  assert.deepEqual(plain(describe(obPara)), plain(describe(stPara)));
  // Each caller keeps its own link class; only the links and their safety attributes are shared.
  assert.equal(obPara.querySelector("a").className, "wob-link");
  assert.equal(stPara.querySelector("a").className, "");
});

test("VRM discovery copy exists in all eleven locales with both link placeholders", () => {
  const files = fs.readdirSync(tables).filter(f => f.endsWith(".json"));
  assert.equal(files.length, 11);
  for (const file of files) {
    const table = JSON.parse(fs.readFileSync(path.join(tables, file), "utf8"));
    const value = table[key];
    assert.equal(table["js.onboarding.vrm.discovery"], value, file);
    assert.equal(typeof value, "string", file);
    assert.equal((value.match(/\{0\}/g) || []).length, 1, file);
    assert.equal((value.match(/\{1\}/g) || []).length, 1, file);
    assert.match(value, /\.vrm/, file);
    assert.ok(!/[<>]/.test(value), file);
  }
});
