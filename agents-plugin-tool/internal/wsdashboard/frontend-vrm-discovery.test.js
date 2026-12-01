const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { page, flush } = require("./testdata/onboarding-fake-dom.cjs");

const key = "js.settings.companion.vrm.discovery";
const tables = path.join(__dirname, "../wsi18n/tables");
const english = JSON.parse(fs.readFileSync(path.join(tables, "en.json"), "utf8"));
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
  const p = page({ files: ["dashboard-onboarding-vrm.js"] });
  const el = (tag, cls, text) => {
    const n = p.doc.createElement(tag);
    n.className = cls || "";
    n.dataset = {};
    n.append = (...children) => children.forEach(c => n.appendChild(c));
    n.prepend = (...children) => children.forEach(c => n.appendChild(c));
    if (text) n.textContent = text;
    return n;
  };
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
  p.load(["dashboard-settings-companion-packs.js"]);
  const el = (tag, cls, text) => {
    const n = p.doc.createElement(tag);
    n.className = cls || "";
    n.dataset = {};
    n.append = (...children) => children.forEach(c => n.appendChild(c));
    n.prepend = (...children) => children.forEach(c => n.appendChild(c));
    if (text) n.textContent = text;
    return n;
  };
  const ctx = {
    el, tr: k => english[k] || k, scope: "global", byKey: new Map(),
    append: (n, ...children) => { n.append(...children); return n; },
    button: (cls, text) => el("button", cls, text),
    svgIcon: () => el("span")
  };
  checkLinks(p.win.WsSettingsCompanionPacks.renderVrmDropzone(ctx));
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
