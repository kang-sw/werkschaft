const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

// Minimal DOM for testing WsSettingsCompanion's pack/VRM/source/zip surfaces
// while recording every tag created to prove pack metadata never becomes markup.
function dom() {
  const doc = { created: [], activeElement: null };
  function element(tag) {
    doc.created.push(String(tag).toLowerCase());
    const el = {
      tagName: String(tag).toUpperCase(),
      className: "",
      textContent: "",
      value: "",
      type: "",
      href: "",
      target: "",
      rel: "",
      accept: "",
      placeholder: "",
      disabled: false,
      checked: false,
      hidden: false,
      children: [],
      dataset: {},
      attrs: {},
      listeners: {},
      classList: {
        add(...names) {
          const cur = new Set(el.className.split(/\s+/).filter(Boolean));
          names.forEach(n => n && cur.add(n));
          el.className = [...cur].join(" ");
        },
        remove(...names) {
          const cur = new Set(el.className.split(/\s+/).filter(Boolean));
          names.forEach(n => cur.delete(n));
          el.className = [...cur].join(" ");
        },
        toggle(name, force) {
          const cur = new Set(el.className.split(/\s+/).filter(Boolean));
          const on = force === undefined ? !cur.has(name) : !!force;
          if (on) cur.add(name); else cur.delete(name);
          el.className = [...cur].join(" ");
          return on;
        },
        contains(n) { return el.className.split(/\s+/).includes(n); }
      },
      isConnected: true,
      style: { setProperty(k, v) { this[k] = v; }, removeProperty(k) { delete this[k]; } },
      getBoundingClientRect() { return { left: 0, top: 0, right: 32, bottom: 32, width: 32, height: 32 }; },
      closest() { return null; },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return Object.hasOwn(this.attrs, k) ? this.attrs[k] : null; },
      removeAttribute(k) { delete this.attrs[k]; },
      addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
      removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
      appendChild(n) { this.children.push(n); return n; },
      append(...items) { this.children.push(...items.filter(Boolean)); },
      prepend(...items) { this.children.unshift(...items.filter(Boolean)); },
      replaceChildren(...items) { this.children = items.filter(Boolean); },
      add(opt) { this.children.push(opt); },
      contains(other) { return other === this || this.all().includes(other); },
      focus() { doc.activeElement = this; },
      click() { fire(this, "click"); },
      all() { return this.children.flatMap(child => typeof child === "string" ? [] : [child, ...(child.all ? child.all() : [])]); },
      text() { return this.textContent + this.children.map(c => typeof c === "string" ? c : c.text()).join(""); }
    };
    return el;
  }
  doc.createElement = element;
  doc.createElementNS = (_ns, tag) => element(tag);
  doc.querySelector = () => null;
  doc.listeners = {};
  doc.addEventListener = (type, fn) => { (doc.listeners[type] ||= []).push(fn); };
  doc.removeEventListener = (type, fn) => { doc.listeners[type] = (doc.listeners[type] || []).filter(f => f !== fn); };
  return doc;
}

const fire = (target, type, event = {}) => {
  for (const fn of target.listeners[type] || []) fn({ preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {}, ...event });
};
const tick = () => new Promise(resolve => setImmediate(resolve));
const byData = (root, prop, val) => root.all().filter(c => val === undefined ? Object.hasOwn(c.dataset, prop) : c.dataset[prop] === val);
const tagged = (root, tag) => root.all().filter(c => c.tagName === tag);

const catalogSpecs = JSON.parse(fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-catalog.json"), "utf8"));
const specMap = new Map(catalogSpecs.map(s => [s.key, s]));

function setup({
  section = "companion_avatars",
  rawSources = "",
  scope = "global",
  editable = true,
  pack = "auto",
  catalog = { resolvedAuto: { packId: "default" }, packs: [{ id: "default", name: "Default 2D", renderer: "2d", rev: "d1", builtin: true, source: "builtin" }] },
  handler,
  submitConfig
} = {}) {
  const doc = dom();
  const calls = [], configWrites = [], packsChangedCalls = [], stageActions = [];
  const state = {
    section,
    rawSources,
    pack,
    editable,
    scope,
    catalog
  };

  const fetch = async (url, init = {}) => {
    const parsedBody = typeof init.body === "string" ? (() => { try { return JSON.parse(init.body); } catch { return init.body; } })() : init.body;
    calls.push({ url: String(url), init, body: parsedBody });
    if (String(url) === "/api/companion/packs" && (!init.method || init.method === "GET")) {
      return { ok: true, status: 200, json: async () => state.catalog };
    }
    const out = await (handler?.(String(url), init, parsedBody) ?? { status: 200, body: {} });
    return { ok: out.status >= 200 && out.status < 300, status: out.status, json: async () => out.body };
  };

  const winListeners = {};
  const win = {
    innerWidth: 1200, innerHeight: 800, localStorage: { removeItem() {} },
    listeners: winListeners,
    addEventListener(type, fn) { (winListeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { winListeners[type] = (winListeners[type] || []).filter(f => f !== fn); }
  };
  let nextTimerId = 1;
  const timers = new Map();
  const fakeSetTimeout = (fn, ms) => { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; };
  const fakeClearTimeout = id => { timers.delete(id); };
  const flushTimers = () => {
    for (const [id, t] of [...timers.entries()]) {
      timers.delete(id);
      t.fn();
    }
  };
  const holdConfirm = btn => {
    fire(btn, "pointerdown", { button: 0, isPrimary: true, pointerId: 1 });
    flushTimers();
    fire(win, "pointerup", { pointerId: 1, clientX: 10, clientY: 10 });
  };
  const context = vm.createContext({
    window: win, document: doc, URL, URLSearchParams, AbortController, fetch,
    setTimeout: fakeSetTimeout, clearTimeout: fakeClearTimeout,
    Option: class { constructor(text, value, _ds, selected) { this.tagName = "OPTION"; this.textContent = text; this.value = value; this.selected = !!selected; } }
  });
  for (const file of [
    "hold-confirm.js",
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", file), "utf8"), context);
  }
  const mod = win.WsSettingsCompanion;

  const tr = (k, ...a) => a.length ? k + ":" + a.join("|") : k;
  const el = (tag, cls, text) => {
    const node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== "") node.textContent = String(text);
    return node;
  };
  const append = (parent, ...kids) => { parent.append(...kids); return parent; };
  const button = (cls, text, onClick) => {
    const btn = el("button", cls, text);
    if (onClick) btn.addEventListener("click", onClick);
    return btn;
  };

  let root = null;
  function makeEntries() {
    return catalogSpecs
      .filter(s => s.section === "companion" && (!s.surface || s.surface === "settings"))
      .map(s => {
        let value = "";
        if (s.key === "dashboard.companion_enabled") value = true;
        else if (s.key === "dashboard.companion_director") value = "rules";
        else if (s.key === "dashboard.companion_pack") value = state.pack;
        else if (s.key === "dashboard.companion_sources") value = state.rawSources;
        return { key: s.key, value, default: value, editable: state.editable };
      });
  }

  function render() {
    root = mod.render({
      section: state.section,
      entries: makeEntries(),
      scope: state.scope,
      filter: "all",
      searchTerm: "",
      tr, el, append, button,
      svgIcon: () => el("svg"),
      specFor: k => specMap.get(k),
      selected: e => e.value,
      editable: () => state.editable,
      matches: () => true,
      renderRow: e => { const r = el("article", "krow"); r.dataset.configKey = e.key; return r; },
      renderKeyProvenance: () => ({ node: el("span"), drawer: null }),
      submitConfig: async (entry, action, value) => {
        configWrites.push({ key: entry.key, action, value });
        if (submitConfig) return submitConfig(entry, action, value);
        if (entry.key === "dashboard.companion_sources") state.rawSources = action === "reset" ? "" : value;
        if (entry.key === "dashboard.companion_pack") state.pack = action === "reset" ? "auto" : value;
        return true;
      },
      rerender: render,
      notifyPacksChanged: () => packsChangedCalls.push(true),
      notifyStageAction: action => stageActions.push(action)
    });
    return root;
  }

  render();
  return {
    doc, win, mod, state, calls, configWrites, packsChangedCalls, stageActions,
    render, holdConfirm,
    get root() { return root; }
  };
}

const listing = (over = {}) => ({
  source: "https://example.invalid/packs.git", kind: "git", official: false, commit: "0123456789abcdef0123", name: "Example Packs",
  owner: { name: "Example Author", url: "https://example.invalid/" }, packs: [], errors: [], ...over
});
const pack = (id, status, over = {}) => ({ id, name: "Pack " + id, version: "1.0.0", author: "Author", license: "CC-BY-4.0", description: "About " + id, status, ...over });

test("add and remove sources validate https origins, enforce 16-source limit, and use inline confirmation", async () => {
  const a = "https://example.invalid/a.git", b = "https://example.invalid/b.zip";
  const t = setup({ rawSources: `${a} ${b}` });
  await tick();

  assert.equal(byData(t.root, "companionSourceItem").length, 3, "official plus two custom sources");

  // Live origin preview and adding a valid source.
  const input = byData(t.root, "companionSourceInput")[0];
  const form = tagged(t.root, "FORM")[0];
  input.value = "  https://example.invalid/c.git ";
  fire(input, "input");
  assert.match(t.root.text(), /js\.settings\.companion\.sources\.preview:https:\/\/example\.invalid\/c\.git/);
  fire(form, "submit");
  await tick();
  assert.deepEqual(t.configWrites.at(-1), { key: "dashboard.companion_sources", action: "set", value: `${a} ${b} https://example.invalid/c.git` });

  // Duplicate and non-https URLs are rejected without writing.
  const writesBefore = t.configWrites.length;
  byData(t.root, "companionSourceInput")[0].value = b;
  fire(tagged(t.root, "FORM")[0], "submit");
  await tick();
  assert.equal(t.configWrites.length, writesBefore);
  assert.match(t.root.text(), /js\.settings\.companion\.sources\.duplicate/);

  byData(t.root, "companionSourceInput")[0].value = "http://example.invalid/insecure.git";
  fire(tagged(t.root, "FORM")[0], "submit");
  await tick();
  assert.equal(t.configWrites.length, writesBefore);
  assert.match(t.root.text(), /js\.settings\.companion\.sources\.invalid_url/);

  // Removing a source uses WsHoldConfirm (radial): short click does not remove; full hold confirms.
  const rmBtn = byData(t.root, "companionSourceRemove", a)[0];
  assert.equal(rmBtn.getAttribute("data-hold-mode"), "radial", "source remove uses radial WsHoldConfirm");
  const writesBeforeRemove = t.configWrites.length;
  rmBtn.click();
  await tick();
  assert.equal(t.configWrites.length, writesBeforeRemove, "short click must not remove source");
  t.holdConfirm(rmBtn);
  await tick();
  assert.deepEqual(t.configWrites.at(-1), { key: "dashboard.companion_sources", action: "set", value: `${b} https://example.invalid/c.git` });

  // 16-source cap refuses a 17th entry.
  const full = Array.from({ length: 16 }, (_, i) => `https://example.invalid/s${i}.git`).join(" ");
  const tFull = setup({ rawSources: full });
  await tick();
  byData(tFull.root, "companionSourceInput")[0].value = "https://example.invalid/extra.git";
  fire(tagged(tFull.root, "FORM")[0], "submit");
  await tick();
  assert.equal(tFull.configWrites.length, 0);
  assert.match(tFull.root.text(), /js\.settings\.companion\.sources\.limit/);
});

test("marketplace and pack metadata renders as plain text, never markup", async () => {
  const hostile = "<img src=x onerror=alert(1)>";
  const t = setup({
    rawSources: "https://example.invalid/packs.git",
    handler: () => ({
      status: 200,
      body: {
        listing: listing({
          name: hostile,
          owner: { name: hostile, url: "javascript:alert(1)" },
          packs: [
            pack("evil", "available", { name: hostile, description: hostile, version: hostile }),
            pack("oops", "available", { error: { id: "oops", path: "pack.json", message: hostile } })
          ]
        })
      }
    })
  });
  await tick();

  const before = t.doc.created.length;
  byData(t.root, "companionSourceFetch", "https://example.invalid/packs.git")[0].click();
  await tick(); await tick();
  const created = t.doc.created.slice(before);
  assert.ok(!created.some(tag => ["img", "script", "iframe"].includes(tag)), "no injected tags from pack text: " + created);
  assert.ok(t.root.text().includes(hostile), "hostile string is displayed safely as text");
  assert.equal(byData(t.root, "companionSourceInstall", "oops").length, 0, "erroring pack offers no install button");
});

test("each pack status maps cleanly to its badge or action button and install/uninstall notify shell", async () => {
  const origin = { source: "https://example.invalid/packs.git", kind: "git", version: "1.0.0", official: false };
  const freshCatalog = {
    resolvedAuto: { packId: "avail" },
    packs: [
      { id: "avail", name: "Pack avail", renderer: "vrm", origin }
    ]
  };
  const t = setup({
    rawSources: "https://example.invalid/packs.git",
    handler: (url) => {
      if (url.endsWith("/sources/fetch")) {
        return {
          status: 200,
          body: {
            listing: listing({
              packs: [
                pack("avail", "available"),
                pack("inst", "installed"),
                pack("upd", "update"),
                pack("other", "other"),
                pack("manual", "manual")
              ]
            })
          }
        };
      }
      if (url.endsWith("/sources/install")) {
        t.state.catalog = freshCatalog;
        return { status: 200, body: { catalog: freshCatalog, listing: listing({ packs: [pack("avail", "installed", { installed: true })] }) } };
      }
      if (url.endsWith("/uninstall")) {
        t.state.catalog = { resolvedAuto: { packId: "" }, packs: [] };
        return { status: 200, body: t.state.catalog };
      }
      return { status: 500, body: {} };
    }
  });
  await tick();

  byData(t.root, "companionSourceFetch", "https://example.invalid/packs.git")[0].click();
  await tick(); await tick();

  const cardText = id => byData(t.root, "companionCatalogPack", id)[0].text();
  assert.equal(byData(t.root, "companionSourceInstall", "avail").length, 1);
  assert.equal(byData(t.root, "companionSourceInstall", "upd").length, 1);
  assert.equal(byData(t.root, "companionSourceInstall", "other").length, 1);
  assert.equal(byData(t.root, "companionSourceInstall", "inst").length, 0);
  assert.equal(byData(t.root, "companionSourceInstall", "manual").length, 0);
  assert.match(cardText("inst"), /js\.settings\.companion\.sources\.installed/);
  assert.match(cardText("manual"), /js\.settings\.companion\.badge\.local/);

  // Install avail -> catalog updates & shell notified.
  byData(t.root, "companionSourceInstall", "avail")[0].click();
  await tick(); await tick();
  assert.deepEqual(t.calls.at(-1).body, { source: "https://example.invalid/packs.git", ids: ["avail"] });
  assert.equal(t.packsChangedCalls.length, 1);
  assert.equal(byData(t.root, "companionPackRow", "avail").length, 1);

  // WsHoldConfirm (radial) uninstalls avail; short click does not fire.
  const delBtn = byData(t.root, "companionPackDelete", "avail")[0];
  assert.equal(delBtn.getAttribute("data-hold-mode"), "radial", "pack delete uses radial WsHoldConfirm");
  const callsBeforeDel = t.calls.length;
  delBtn.click();
  await tick();
  assert.equal(t.calls.length, callsBeforeDel, "short click must not uninstall pack");
  t.holdConfirm(delBtn);
  await tick(); await tick();
  assert.equal(t.calls.at(-1).url, "/api/companion/packs/avail/uninstall");
  assert.equal(t.packsChangedCalls.length, 2);
  assert.equal(byData(t.root, "companionPackRow", "avail").length, 0);
});

test("advanced .zip import validates, re-sends selected IDs, and reports partial 200 errors", async () => {
  const file = { name: "Fan Pack.zip", size: 3 };
  let partialMode = false;
  const t = setup({
    handler: (url) => {
      if (url.startsWith("/api/companion/packs/validate")) {
        return {
          status: 200,
          body: {
            listing: listing({
              source: "Fan Pack.zip", kind: "local", name: "Fan",
              packs: [pack("a", "available"), pack("b", "available"), pack("bad", "available", { error: { id: "bad", path: "pack.json", message: "no poses.stand" } })]
            })
          }
        };
      }
      if (partialMode) {
        return {
          status: 200,
          body: {
            listing: listing({
              kind: "local",
              packs: [
                pack("a", "installed", { installed: true }),
                pack("b", "available", { error: { id: "b", path: "", message: "cannot move staged pack" } })
              ]
            })
          }
        };
      }
      return {
        status: 200,
        body: {
          listing: listing({ kind: "local", packs: [pack("a", "installed", { installed: true })] }),
          catalog: { resolvedAuto: { packId: "default" }, packs: [{ id: "default", builtin: true, renderer: "2d" }, { id: "a", renderer: "2d" }] }
        }
      };
    }
  });
  await tick();

  // Open Advanced accordion.
  byData(t.root, "companionAdvancedToggle")[0].click();
  const zipInput = byData(t.root, "companionZipInput")[0];
  assert.equal(zipInput.accept, ".zip,application/zip");
  zipInput.files = [file];
  fire(zipInput, "change");
  await tick(); await tick();
  assert.equal(t.calls.at(-1).url, "/api/companion/packs/validate?name=Fan%20Pack.zip");

  const checkboxes = tagged(t.root, "INPUT").filter(c => c.type === "checkbox" && !c.dataset.companionAutoCheck);
  // First checkbox is vrm auto-activate; zip checkboxes are the last 3.
  const zipBoxes = checkboxes.slice(-3);
  assert.deepEqual(zipBoxes.map(b => [b.checked, b.disabled]), [[true, false], [true, false], [false, true]]);

  // Uncheck b, import only a.
  zipBoxes[1].checked = false;
  fire(zipBoxes[1], "change");
  byData(t.root, "companionZipImport")[0].click();
  await tick(); await tick();
  assert.equal(t.calls.at(-1).url, "/api/companion/packs/import?name=Fan%20Pack.zip&id=a");
  assert.equal(t.calls.at(-1).init.body, file);
  assert.match(t.root.text(), /js\.settings\.companion\.advanced\.zip_imported:1/);

  // Partial failure in 200 response reports error alert, not success.
  partialMode = true;
  const zipInput2 = byData(t.root, "companionZipInput")[0];
  zipInput2.files = [file];
  fire(zipInput2, "change");
  await tick(); await tick();
  byData(t.root, "companionZipImport")[0].click();
  await tick(); await tick();
  const alert = t.root.all().find(c => c.attrs.role === "alert");
  assert.ok(alert, "partial import failure shows an alert");
  assert.match(alert.text(), /b: cannot move staged pack/);
  assert.match(alert.text(), /1\/2/);
});

test("local .vrm file picker and drag-and-drop call import-vrm and auto-activate", async () => {
  const picked = { name: "My Avatar.vrm", size: 128 };
  const dropped = { name: "Second.vrm", size: 256 };
  const t = setup({
    handler: (url) => {
      if (url.startsWith("/api/companion/packs/import-vrm")) {
        const isSecond = url.includes("Second");
        const entry = { id: isSecond ? "second" : "my-avatar", name: isSecond ? "Second" : "My Avatar", renderer: "vrm", rev: "abc", origin: { kind: "local", source: isSecond ? "Second.vrm" : "My Avatar.vrm" } };
        t.state.catalog = { resolvedAuto: { packId: entry.id }, packs: [...t.state.catalog.packs, entry] };
        return { status: 200, body: entry };
      }
      return { status: 404, body: {} };
    }
  });
  await tick();

  // Official VRM banner is shown while no VRM pack is installed.
  assert.equal(byData(t.root, "companionOfficialVrmBanner").length, 1);

  const vrmInput = byData(t.root, "companionVrmInput")[0];
  assert.equal(vrmInput.accept, ".vrm");
  vrmInput.files = [picked];
  fire(vrmInput, "change");
  await tick(); await tick();
  const vrmCall = t.calls.find(c => c.url.startsWith("/api/companion/packs/import-vrm"));
  assert.ok(vrmCall);
  assert.equal(vrmCall.url, "/api/companion/packs/import-vrm?name=My%20Avatar&filename=My%20Avatar.vrm");
  assert.equal(vrmCall.init.headers["Content-Type"], "model/gltf-binary");
  assert.equal(vrmCall.init.body, picked);
  assert.deepEqual(t.configWrites.at(-1), { key: "dashboard.companion_pack", action: "set", value: "my-avatar" });
  assert.equal(byData(t.root, "companionOfficialVrmBanner").length, 0, "official VRM banner hides once a VRM pack is installed");

  // Non-.vrm drop is rejected locally without network calls.
  const callsBefore = t.calls.length;
  const dropzone = byData(t.root, "companionVrmDropzone")[0];
  fire(dropzone, "dragover");
  assert.equal(dropzone.dataset.drag, "over");
  fire(dropzone, "drop", { dataTransfer: { files: [{ name: "notes.txt" }] } });
  await tick();
  assert.equal(t.calls.length, callsBefore);
  assert.match(t.root.text(), /js\.settings\.companion\.vrm\.invalid_ext/);

  // Dropping a .vrm uploads and activates it.
  fire(byData(t.root, "companionVrmDropzone")[0], "drop", { dataTransfer: { files: [dropped] } });
  await tick(); await tick();
  assert.ok(t.calls.some(c => c.url === "/api/companion/packs/import-vrm?name=Second&filename=Second.vrm"));
  assert.deepEqual(t.configWrites.at(-1), { key: "dashboard.companion_pack", action: "set", value: "second" });
});

test("read-only or non-global scope disables pack/source mutation controls while keeping authoring doc links", async () => {
  const t = setup({
    scope: "repo",
    editable: false,
    rawSources: "https://example.invalid/packs.git"
  });
  await tick();
  assert.equal(byData(t.root, "companionVrmChoose")[0].disabled, true);
  assert.equal(byData(t.root, "companionSourceInput")[0].disabled, true);
  assert.equal(byData(t.root, "companionSourceAdd")[0].disabled, true);
  assert.equal(byData(t.root, "companionSourceRemove").length, 0);

  byData(t.root, "companionAdvancedToggle")[0].click();
  assert.equal(byData(t.root, "companionZipChoose")[0].disabled, true);
  const links = tagged(t.root, "A").map(a => ({ href: a.href, rel: a.rel, target: a.target }));
  assert.deepEqual(links, [
    { href: "/api/companion/authoring/guide.md", rel: "noopener noreferrer", target: "_blank" },
    { href: "/api/companion/authoring/pack.schema.json", rel: "noopener noreferrer", target: "_blank" },
    { href: "/api/companion/authoring/marketplace.schema.json", rel: "noopener noreferrer", target: "_blank" }
  ]);
});

test("companion disabled runs zero WebGL contexts and zero extra fetches", async () => {
  let webglCalls = 0;
  const fetches = [];
  let mountCalls = 0;
  let disposeCalls = 0;
  function stubEl(tag) {
    const children = [];
    const node = {
      tagName: String(tag || "div").toUpperCase(),
      className: "", textContent: "", title: "", type: "", value: "",
      style: { setProperty() {} }, dataset: {}, hidden: false, open: false,
      children,
      classList: { toggle() {}, add() {}, remove() {}, contains: () => false },
      getContext(kind) {
        if (String(kind).includes("webgl")) { webglCalls++; return null; }
        return {
          clearRect() {}, save() {}, restore() {}, scale() {}, translate() {}, rotate() {},
          setTransform() {}, drawImage() {}, fillRect() {}, beginPath() {}, closePath() {},
          arc() {}, fill() {}, stroke() {}
        };
      },
      setAttribute() {}, removeAttribute() {}, getAttribute: () => null, hasAttribute: () => false,
      addEventListener() {}, removeEventListener() {}, contains: () => false,
      append(...items) { children.push(...items); }, replaceChildren(...items) { children.length = 0; children.push(...items); },
      remove() {}, close() {}, show() { node.open = true; },
      querySelector: () => null, querySelectorAll: () => [],
      getBoundingClientRect: () => ({ left: 0, top: 0, right: 120, bottom: 160, width: 120, height: 160 })
    };
    return node;
  }
  const stageDoc = {
    documentElement: { hasAttribute: () => true, dataset: {} },
    body: stubEl("body"),
    hidden: false,
    visibilityState: "visible",
    activeElement: null,
    createElement: stubEl,
    createElementNS: (_ns, tag) => stubEl(tag),
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    removeEventListener() {}
  };
  const win = {
    innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1,
    location: { origin: "http://127.0.0.1" },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener() {}, removeEventListener() {},
    WsShell: { companionContext: () => ({ routeKind: "home", hasComposer: false }) }
  };
  const context = vm.createContext({
    window: win, document: stageDoc, URLSearchParams, AbortController,
    performance: { now: () => 0 },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    requestAnimationFrame: () => 0,
    cancelAnimationFrame() {},
    setTimeout: () => 1, clearTimeout() {},
    fetch: async url => {
      fetches.push(String(url));
      return { ok: true, json: async () => ({ defaultPack: "default", packs: [] }) };
    },
    wsT: k => k
  });
  for (const name of ["builtins", "scenes", "packs", "focus", "compositor", "scenarios", "menu", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage-bay", "stage"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }
  const origMount = context.window.WsCompanion.mount;
  context.window.WsCompanion.mount = function (...args) {
    mountCalls++;
    const handle = origMount.apply(this, args);
    const origDispose = handle.dispose;
    handle.dispose = function () { disposeCalls++; return origDispose.apply(this, arguments); };
    return handle;
  };
  // The gate block is its own fragment; reading it directly keeps the shell
  // host's initialization (doc, shell) out of this VM.
  const gateSrc = fs.readFileSync(path.join(__dirname, "assets", "dashboard-shell-companion.js"), "utf8");
  const start = gateSrc.indexOf("  var shCompanion = null");
  assert.ok(start >= 0, "dashboard-shell-companion.js companion gate block found");
  const gateBlock = gateSrc.slice(start);
  vm.runInContext(`var shWant = null, shOn = null; function shSend() {}\n${gateBlock}\nwindow.__testConfigure = shCompanionConfigure;`, context);

  // Disabled config: real shCompanionConfigure must not mount, fetch, or create WebGL contexts.
  context.window.__testConfigure({ enabled: false, pack: "default" });
  await tick();
  assert.equal(mountCalls, 0, "companion_enabled=false must not mount WsCompanion");
  assert.equal(fetches.length, 0, "companion_enabled=false must perform zero fetches");
  assert.equal(webglCalls, 0, "companion_enabled=false must create zero WebGL contexts");

  // Positive control: enabling through the same gate mounts and fetches the pack catalog, still with zero WebGL.
  context.window.__testConfigure({ enabled: true, pack: "default" });
  await tick();
  assert.equal(mountCalls, 1, "companion_enabled=true mounts WsCompanion through the same gate");
  assert.ok(fetches.some(url => url.includes("/api/companion/packs")), "enabled companion fetches pack catalog");
  assert.equal(webglCalls, 0, "2D default companion creates zero WebGL contexts");

  // Toggling back to disabled disposes the mounted stage.
  const fetchesBeforeDisable = fetches.length;
  context.window.__testConfigure({ enabled: false, pack: "default" });
  await tick();
  assert.equal(disposeCalls, 1, "toggling companion_enabled=false disposes mounted stage");
  assert.equal(fetches.length, fetchesBeforeDisable, "disabling triggers no extra fetches");
});

test("uninstallPack enforces busy guard and surfaces error feedback when uninstall or submitConfig throws", async () => {
  let resolveFirst;
  let uninstallCalls = 0;
  let throwSubmit = false;
  const vrmCatalog = {
    resolvedAuto: { packId: "fox" },
    packs: [{ id: "fox", name: "Fox VRM", renderer: "vrm", rev: "v1" }]
  };
  const t = setup({
    pack: "fox",
    catalog: vrmCatalog,
    handler: (url) => {
      if (url.endsWith("/uninstall")) {
        uninstallCalls++;
        if (uninstallCalls === 1) {
          return new Promise(resolve => { resolveFirst = resolve; });
        }
        return { status: 200, body: { resolvedAuto: { packId: "" }, packs: [] } };
      }
      return { status: 200, body: {} };
    },
    submitConfig: async () => {
      if (throwSubmit) throw new Error("config write failed");
      return true;
    }
  });
  await tick();

  // Start first uninstall; button becomes disabled and a second confirm is ignored while in flight.
  const delBtn = byData(t.root, "companionPackDelete", "fox")[0];
  t.holdConfirm(delBtn);
  await tick();
  assert.equal(uninstallCalls, 1);
  const busyBtn = byData(t.root, "companionPackDelete", "fox")[0];
  assert.equal(busyBtn.disabled, true, "delete button disabled while uninstall is in flight");
  t.holdConfirm(busyBtn);
  await tick();
  assert.equal(uninstallCalls, 1, "busy guard blocks concurrent uninstall");

  // Reject/error on submitConfig surfaces error feedback, still notifies stage of uninstall, and clears busy state cleanly.
  throwSubmit = true;
  resolveFirst({ status: 200, body: { resolvedAuto: { packId: "" }, packs: [] } });
  await tick(); await tick(); await tick();
  assert.equal(t.packsChangedCalls.length, 1, "stage notified of pack uninstall even when follow-up submitConfig fails");
  assert.match(t.root.text(), /config write failed/, "thrown error surfaced as feedback");
  assert.equal(t.win.WsSettingsCompanionShared.state.packBusyId, "", "busy flag cleared in finally");
});

test("removeSource guards concurrent calls and preserves cached sourceListings when submitConfig fails", async () => {
  const src = "https://example.invalid/packs.git";
  let rejectWrite = true;
  const t = setup({
    rawSources: src,
    handler: (url) => {
      if (url.endsWith("/sources/fetch")) {
        return { status: 200, body: { listing: listing({ packs: [pack("p1", "available")] }) } };
      }
      return { status: 200, body: {} };
    },
    submitConfig: async () => {
      if (rejectWrite) throw new Error("save blocked");
      return true;
    }
  });
  await tick();

  // Populate cached sourceListings first.
  byData(t.root, "companionSourceFetch", src)[0].click();
  await tick(); await tick();
  assert.ok(t.win.WsSettingsCompanionShared.state.sourceListings.has(src), "listing cached before remove");

  // Failed removeSource keeps sourceListings intact, shows error feedback, and clears busy state.
  const rmBtn = byData(t.root, "companionSourceRemove", src)[0];
  t.holdConfirm(rmBtn);
  await tick(); await tick();
  assert.ok(t.win.WsSettingsCompanionShared.state.sourceListings.has(src), "failed submitConfig must not wipe cached listing");
  assert.match(t.root.text(), /save blocked/, "source remove error surfaced");
  assert.equal(t.win.WsSettingsCompanionShared.state.sourceBusy, "", "sourceBusy cleared in finally");

  // Subsequent successful remove clears sourceListings.
  rejectWrite = false;
  t.holdConfirm(byData(t.root, "companionSourceRemove", src)[0]);
  await tick(); await tick();
  assert.equal(t.win.WsSettingsCompanionShared.state.sourceListings.has(src), false, "successful remove clears cached listing");
});

test("pending fetch failure preserves existing pendingItems and refreshAttention resets on failure for retry", async () => {
  let soulAttempts = 0;
  let pendingFails = false;
  const t = setup({
    section: "companion_soul",
    handler: (url) => {
      if (url === "/api/companion/soul") {
        soulAttempts++;
        if (soulAttempts === 1) return { status: 503, body: { error: "offline" } };
        return { status: 200, body: { soulId: "default", persona: "hi", profile: "", pendingCount: 2, episodeCount: 0 } };
      }
      if (url.startsWith("/api/companion/memory/pending")) {
        if (pendingFails) return { status: 500, body: { error: "boom" } };
        return { status: 200, body: { items: [{ id: 1, content: "keep me", target: "profile.md" }] } };
      }
      return { status: 200, body: {} };
    }
  });
  await tick();

  // Reset shared state and probe attention: first failure resets attentionRequested so second probe retries and succeeds.
  soulAttempts = 0;
  t.mod.resetState();
  let updates = 0;
  t.mod.refreshAttention(() => { updates++; });
  await tick(); await tick();
  assert.equal(t.win.WsSettingsCompanionShared.state.attentionRequested, false, "failed probe resets attentionRequested");
  assert.equal(updates, 0);
  t.mod.refreshAttention(() => { updates++; });
  await tick(); await tick();
  assert.equal(updates, 1, "retry succeeds after transient probe failure");
  assert.equal(t.mod.attention(), 2);

  // Load pending items once, then fail a reload: prior pendingItems must be preserved.
  const mq = t.win.WsSettingsCompanionMemoryQueue;
  mq.loadPendingItems(() => {}, true, () => {});
  await tick(); await tick();
  assert.equal(t.win.WsSettingsCompanionShared.state.pendingItems.length, 1);
  pendingFails = true;
  mq.loadPendingItems(() => {}, true, () => {});
  await tick(); await tick();
  assert.equal(t.win.WsSettingsCompanionShared.state.pendingItems.length, 1, "transient fetch failure preserves prior pendingItems");
  assert.equal(t.mod.attention(), 1, "attention count stays intact on failed refresh");
});

test("loadPendingItems first-load failure stops non-forced rerender loop and retries on force=true", async () => {
  let pendingCalls = 0;
  let shouldFail = true;
  const t = setup({
    section: "companion_soul",
    handler: (url) => {
      if (url === "/api/companion/soul") {
        return { status: 200, body: { soulId: "default", persona: "hi", profile: "", pendingCount: 1, episodeCount: 0 } };
      }
      if (url.startsWith("/api/companion/memory/pending")) {
        pendingCalls++;
        if (shouldFail) return { status: 500, body: { error: "temporary failure" } };
        return { status: 200, body: { items: [{ id: 7, content: "retry succeeded", target: "profile.md" }] } };
      }
      return { status: 200, body: {} };
    }
  });
  await tick();

  const mq = t.win.WsSettingsCompanionMemoryQueue;
  const st = t.win.WsSettingsCompanionShared.state;
  assert.equal(st.pendingItems, null);
  assert.equal(st.pendingFailed, false);

  // Simulate renderMemoryGroup's rerender calling loadPendingItems(..., false) after first-load error.
  let rerenders = 0;
  const rerender = () => {
    rerenders++;
    mq.loadPendingItems(rerender, false);
  };
  mq.loadPendingItems(rerender, false);
  await tick(); await tick();
  assert.equal(pendingCalls, 1, "first-load failure must not trigger an infinite fetch loop on rerender");
  assert.equal(rerenders, 1, "rerender runs once without re-triggering fetch");
  assert.equal(st.pendingItems, null, "pendingItems stays null after first-load failure");
  assert.equal(st.pendingFailed, true, "pendingFailed recorded on failure");

  // Another non-forced call still does not fire a second fetch.
  mq.loadPendingItems(rerender, false);
  await tick();
  assert.equal(pendingCalls, 1, "non-forced call stays suppressed while pendingFailed is true");

  // Explicit force=true (e.g. Refresh or tab switch) retries cleanly and clears pendingFailed.
  shouldFail = false;
  mq.loadPendingItems(() => {}, true);
  await tick(); await tick();
  assert.equal(pendingCalls, 2, "force=true retries after first-load failure");
  assert.equal(st.pendingFailed, false, "pendingFailed cleared after successful retry");
  assert.equal(st.pendingItems.length, 1);
  assert.equal(st.pendingItems[0].id, 7);
});
