// Guards the /settings script bundle assembled by pages.go (SettingsScript).
// A module that is shipped as an asset but missing from the bundle leaves its
// window.Ws* global undefined, and the consumer throws at load
// ("Cannot read properties of undefined (reading 'el')"), blanking /settings.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assets = path.join(__dirname, "assets");
const pages = require("./testdata/pages-source.cjs").pagesSource();
const { readAssetSource } = require("./testdata/asset-source.cjs");

function bundleSource(name) {
  if (name.startsWith("wb/")) return readAssetSource("wsdashboard", name);
  return fs.readFileSync(path.join(assets, name), "utf8");
}

function bundleFiles(field, ext) {
  const line = pages.split("\n").find((l) => l.includes(field + ":"));
  assert.ok(line, `pages.go has no ${field} line`);
  return [...line.matchAll(/(?:get|optional)\("([^"]+)"\)/g)].map((m) => m[1]).filter((n) => n.endsWith(ext));
}

test("every dashboard-settings-*.js asset ships in the settings bundle", () => {
  const bundled = new Set(bundleFiles("SettingsScript", ".js"));
  const shipped = fs.readdirSync(assets).filter((n) => /^dashboard-settings-.*\.js$/.test(n));
  assert.ok(shipped.length > 10);
  for (const name of shipped) {
    // extras is optional and the shell/other pages own their own scripts.
    assert.ok(bundled.has(name), `${name} is not in pages.go SettingsScript`);
  }
});

test("every dashboard-settings-*.css asset ships in the settings stylesheet", () => {
  const files = bundleFiles("SettingsCSS", ".css");
  const bundled = new Set(files);
  for (const name of fs.readdirSync(assets).filter((n) => /^dashboard-settings-.*\.css$/.test(n))) {
    assert.ok(bundled.has(name), `${name} is not in pages.go SettingsCSS`);
  }
  const baseIdx = files.indexOf("dashboard-companion-messenger.css");
  const previewIdx = files.indexOf("dashboard-companion-messenger-preview.css");
  const themesIdx = files.indexOf("dashboard-companion-messenger-themes.css");
  const appearIdx = files.indexOf("dashboard-settings-appearance.css");
  assert.ok(baseIdx >= 0, "dashboard-companion-messenger.css is in pages.go SettingsCSS");
  assert.ok(previewIdx > baseIdx, "dashboard-companion-messenger-preview.css follows dashboard-companion-messenger.css in SettingsCSS");
  assert.ok(themesIdx > previewIdx, "dashboard-companion-messenger-themes.css follows dashboard-companion-messenger-preview.css in SettingsCSS");
  assert.ok(appearIdx > themesIdx, "dashboard-settings-appearance.css follows messenger preset CSS in SettingsCSS");
});

test("every window.Ws* global a bundled module reads at load is defined by an earlier module", () => {
  const files = bundleFiles("SettingsScript", ".js");
  const defined = new Set(["WsSettingsCatalog"]); // frame_assets.go inlines the catalog before the bundle
  for (const name of files) {
    const src = bundleSource(name);
    // Top-level (two-space indent inside the IIFE, or column 0) aliasing reads.
    for (const m of src.matchAll(/^(?: {0,2})(?:const|var|let)\s+[^=\n]*=\s*window\.(Ws[A-Za-z]+)/gm)) {
      assert.ok(defined.has(m[1]), `${name} reads window.${m[1]} at load before any bundled module defines it`);
    }
    for (const m of src.matchAll(/window\.(Ws[A-Za-z]+)\s*=[^=]/g)) defined.add(m[1]);
  }
});

test("the settings bundle modules evaluate in page order without throwing", () => {
  const files = bundleFiles("SettingsScript", ".js").filter((n) => n !== "dashboard-settings.js");
  const noop = () => {};
  const node = () => ({
    style: {}, dataset: {}, classList: { add: noop, remove: noop, toggle: noop, contains: () => false },
    append: noop, appendChild: noop, setAttribute: noop, addEventListener: noop, querySelector: () => null,
    querySelectorAll: () => [], remove: noop, children: [], textContent: "",
  });
  const win = {
    wsT: (k) => k, addEventListener: noop, removeEventListener: noop, matchMedia: () => ({ matches: false, addEventListener: noop }),
    location: { search: "", href: "http://x/", pathname: "/settings" }, localStorage: { getItem: () => null, setItem: noop },
    requestAnimationFrame: noop, setTimeout: noop, clearTimeout: noop,
  };
  win.window = win;
  win.parent = win;
  win.URLSearchParams = URLSearchParams;
  win.location = win.location;
  win.history = { replaceState: noop, pushState: noop };
  win.navigator = { language: "en" };
  win.fetch = () => new Promise(noop);
  win.console = console;
  win.document = Object.assign(node(), { createElement: node, createElementNS: node, createTextNode: node, body: node(), documentElement: node(), getElementById: () => null, addEventListener: noop });
  win.globalThis = win;
  const ctx = vm.createContext(win);
  for (const name of files) {
    const src = bundleSource(name);
    assert.doesNotThrow(() => vm.runInContext(src + "\n;\n", ctx, { filename: name }), `${name} threw at load`);
  }
  for (const g of ["WsTierModel", "WsTierGraph", "WsTierDrag", "WsTierInspector", "WsNumericInput", "WsCompactionWidget"]) {
    assert.ok(ctx.window[g], `window.${g} defined after the bundle loads`);
  }
});
