const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "assets");
const tablesDir = path.join(__dirname, "..", "wsi18n", "tables");
const PRESETS = ["default", "butter", "skyline", "channel", "mint", "forest"];

function readAsset(name) {
  return fs.readFileSync(path.join(assetsDir, name), "utf8");
}

function readLocale(code) {
  return JSON.parse(fs.readFileSync(path.join(tablesDir, code + ".json"), "utf8"));
}

function makeFakeDOM(docRef) {
  function attrToDataKey(attr) {
    return attr.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  }
  function dataKeyToAttr(key) {
    return "data-" + key.replace(/[A-Z]/g, c => "-" + c.toLowerCase());
  }
  function matchesSimple(node, sel) {
    if (!sel) return false;
    for (const part of sel.split(",")) {
      const s = part.trim();
      if (!s) continue;
      const clsMatches = [...s.matchAll(/\.([a-zA-Z0-9_-]+)/g)].map(m => m[1]);
      const attrMatches = [...s.matchAll(/\[([^=\]]+)(?:=["']?([^"'\]]*)["']?)?\]/g)];
      const tagMatch = s.match(/^([a-zA-Z0-9]+)/);
      let ok = true;
      if (tagMatch && node.tagName.toLowerCase() !== tagMatch[1].toLowerCase()) ok = false;
      for (const c of clsMatches) if (!node.classList.contains(c)) ok = false;
      for (const [, k, v] of attrMatches) {
        const cur = node.getAttribute(k);
        if (cur === null || (v !== undefined && cur !== v)) ok = false;
      }
      if (ok) return true;
    }
    return false;
  }

  function createElement(tag) {
    const attrs = new Map();
    const listeners = new Map();
    const classes = new Set();
    let text = "";
    const node = {
      tagName: String(tag).toUpperCase(),
      children: [],
      parentNode: null,
      style: {},
      hidden: false,
      disabled: false,
      tabIndex: 0,
      value: "",
      type: "",
      placeholder: "",
      title: "",
      scrollTop: 0,
      scrollHeight: 120,
      focused: 0,
      get className() { return [...classes].join(" "); },
      set className(v) {
        classes.clear();
        String(v || "").split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
      },
      classList: {
        add(...cs) { cs.forEach(c => classes.add(c)); },
        remove(...cs) { cs.forEach(c => classes.delete(c)); },
        toggle(c, force) {
          const on = force === undefined ? !classes.has(c) : !!force;
          if (on) classes.add(c); else classes.delete(c);
          return on;
        },
        contains(c) { return classes.has(c); }
      },
      dataset: new Proxy({}, {
        get(_, prop) { return attrs.get(dataKeyToAttr(String(prop))); },
        set(_, prop, val) { attrs.set(dataKeyToAttr(String(prop)), String(val)); return true; }
      }),
      get textContent() {
        return text + node.children.map(c => c.textContent).join("");
      },
      set textContent(v) {
        text = String(v == null ? "" : v);
        node.children.length = 0;
      },
      setAttribute(k, v) {
        const key = String(k);
        const val = String(v);
        if (key === "class") node.className = val;
        attrs.set(key, val);
      },
      getAttribute(k) {
        const key = String(k);
        if (key === "class") return node.className;
        return attrs.has(key) ? attrs.get(key) : null;
      },
      removeAttribute(k) { attrs.delete(String(k)); },
      append(...items) {
        for (const item of items) {
          if (typeof item === "string") {
            text += item;
          } else if (item && typeof item === "object") {
            item.parentNode = node;
            node.children.push(item);
          }
        }
      },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        ev.target = ev.target || node;
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      click() {
        if (node.disabled) return;
        node.dispatchEvent({ type: "click", preventDefault() {} });
      },
      focus() {
        node.focused++;
        docRef.activeElement = node;
      },
      contains(other) {
        let cur = other;
        while (cur) {
          if (cur === node) return true;
          cur = cur.parentNode;
        }
        return false;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = cur => {
          for (const ch of cur.children) {
            if (matchesSimple(ch, sel)) out.push(ch);
            walk(ch);
          }
        };
        walk(node);
        return out;
      },
      querySelector(sel) { return node.querySelectorAll(sel)[0] || null; }
    };
    return node;
  }

  return { createElement };
}

function mountGallery(opts = {}) {
  const locale = opts.locale || readLocale("en");
  const doc = { activeElement: null };
  const dom = makeFakeDOM(doc);
  doc.documentElement = dom.createElement("html");
  doc.documentElement.dataset.theme = opts.theme || "dark";
  doc.createElement = tag => dom.createElement(tag);
  doc.createElementNS = (_, tag) => dom.createElement(tag);

  const toasts = [];
  const win = {
    document: doc,
    WsToast: opts.noToast ? undefined : { show(msg, cfg) { toasts.push({ msg, cfg }); } },
    getComputedStyle: () => ({ backgroundColor: "rgb(24, 26, 31)", color: "rgb(231, 231, 228)" })
  };
  win.window = win;
  const ctx = vm.createContext(win);
  vm.runInContext(readAsset("dashboard-settings-appearance-messenger.js"), ctx, {
    filename: "dashboard-settings-appearance-messenger.js"
  });

  const tr = (key, ...args) => {
    let s = locale[key] || key;
    args.forEach((a, i) => { s = s.replace("{" + i + "}", String(a)); });
    return s;
  };
  const el = (tag, cls, text) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const button = (cls, text, handler) => {
    const n = el("button", cls, text);
    n.type = "button";
    if (handler) n.addEventListener("click", handler);
    return n;
  };

  let scope = opts.scope || "global";
  let snapshot = opts.snapshot !== undefined ? opts.snapshot : {
    scope,
    target: "",
    context: { worktree: "wt1", session: "s1" },
    entries: [{
      key: "dashboard.companion_messenger_theme",
      selectors: {},
      value: opts.initialValue !== undefined ? opts.initialValue : "default",
      default: "default",
      editable: opts.editable !== undefined ? opts.editable : scope === "global",
      disabled_reason: opts.disabledReason || (scope === "global" ? "" : "global_only"),
      layers: [{
        scope: "global",
        present: opts.initialValue !== undefined && opts.initialValue !== "default",
        selected: opts.initialValue !== undefined && opts.initialValue !== "default" ? opts.initialValue : undefined,
        value: opts.initialValue !== undefined ? opts.initialValue : "default"
      }]
    }]
  };

  const spec = {
    key: "dashboard.companion_messenger_theme",
    section: "appearance",
    control: "choice",
    label: "js.settings.key.dashboard.companion_messenger_theme.label",
    description: "js.settings.key.dashboard.companion_messenger_theme.description",
    selectors: []
  };

  const writes = [];
  const rows = {
    selected(entry) {
      const layer = (entry.layers || []).find(l => l.scope === scope);
      return scope !== "builtin" && layer ? layer.selected : undefined;
    },
    reasonLabel(entry) {
      if (scope === "builtin") return tr("js.settings.disabled.builtin_read_only");
      if (entry.disabled_reason === "global_only") return tr("js.settings.disabled.global_only");
      return tr("js.settings.disabled.scope_unsupported");
    },
    statusText(code) {
      return tr(code === "forbidden" ? "js.settings.error.forbidden" : "js.settings.error.config_error");
    },
    async submitConfig(entry, action, value, submitCtx) {
      writes.push({ key: entry.key, action, value, submitCtx });
      if (opts.submitError) {
        const err = new Error("failed");
        err.code = opts.submitError;
        throw err;
      }
      entry.value = value;
      entry.layers = [{ scope: "global", present: true, selected: value, value }];
      gallery.sync();
      return { entry };
    }
  };

  const gallery = win.WsSettingsAppearanceMessenger.create({
    el, button, tr,
    getSnapshot: () => snapshot,
    getScope: () => scope,
    getSelection: () => ({ scope, target: "", context: { worktree: "wt1", session: "s1" } }),
    getFailure: () => opts.failure || "",
    getRows: () => rows,
    specFor: key => key === spec.key ? spec : null,
    editable: entry => scope !== "builtin" && !!entry.editable
  });

  return {
    gallery, win, doc, tr, writes, toasts,
    setScope(next) { scope = next; snapshot.scope = next; },
    setSnapshot(next) { snapshot = next; }
  };
}

test("renders 6 preset cards in canonical order with real .ws-cm-popup thumbnails and localized names", () => {
  const h = mountGallery();
  const cards = h.gallery.element.querySelectorAll("[data-preset-card]");
  assert.deepEqual(cards.map(c => c.dataset.presetCard), PRESETS);
  for (const card of cards) {
    const id = card.dataset.presetCard;
    assert.equal(card.getAttribute("role"), "radio");
    assert.equal(card.getAttribute("aria-checked"), id === "default" ? "true" : "false");
    assert.equal(card.tabIndex, id === "default" ? 0 : -1);
    const thumb = card.querySelector(".ws-cm-popup--thumb");
    assert.ok(thumb, `${id} renders real .ws-cm-popup--thumb`);
    assert.equal(thumb.classList.contains("ws-cm-popup"), true);
    assert.equal(thumb.dataset.cmTheme, id);
    assert.equal(card.querySelector(".preset-name").textContent, h.tr("js.settings.key.dashboard.companion_messenger_theme." + id));
  }
  const preview = h.gallery.element.querySelector("[data-appearance-messenger-preview='1']");
  assert.equal(preview.dataset.cmTheme, "default");
  assert.equal(preview.classList.contains("ws-cm-popup"), true);
  assert.equal(preview.classList.contains("ws-cm-popup--preview"), true);
});

test("selecting a preset card writes global config and updates preview and radio state", async () => {
  const h = mountGallery();
  const forestBtn = h.gallery.element.querySelector("[data-preset-card='forest']");
  forestBtn.click();
  await new Promise(r => setImmediate(r));

  assert.equal(h.writes.length, 1);
  assert.equal(h.writes[0].key, "dashboard.companion_messenger_theme");
  assert.equal(h.writes[0].action, "set");
  assert.equal(h.writes[0].value, "forest");
  assert.equal(h.writes[0].submitCtx.selection.scope, "global");
  assert.equal(forestBtn.getAttribute("aria-checked"), "true");
  assert.equal(forestBtn.tabIndex, 0);
  assert.equal(h.gallery.element.querySelector("[data-preset-card='default']").getAttribute("aria-checked"), "false");
  assert.equal(h.gallery.element.querySelector("[data-appearance-messenger-preview='1']").dataset.cmTheme, "forest");
  assert.equal(h.gallery.element.querySelector("[data-messenger-status='1']").textContent, "");
});

test("write error shows inline status, invokes toast, and reverts selection to snapshot value", async () => {
  const h = mountGallery({ initialValue: "mint", submitError: "forbidden" });
  const skylineBtn = h.gallery.element.querySelector("[data-preset-card='skyline']");
  skylineBtn.click();
  await new Promise(r => setImmediate(r));

  assert.equal(h.writes.length, 1);
  assert.equal(h.gallery.element.querySelector("[data-appearance-messenger-preview='1']").dataset.cmTheme, "mint");
  assert.equal(h.gallery.element.querySelector("[data-preset-card='mint']").getAttribute("aria-checked"), "true");
  assert.equal(skylineBtn.getAttribute("aria-checked"), "false");
  const status = h.gallery.element.querySelector("[data-messenger-status='1']");
  assert.ok(status.classList.contains("err"));
  assert.equal(status.textContent, h.tr("js.settings.error.forbidden"));
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0].cfg.kind, "error");
});

test("unknown or empty stored values display as default without rewriting stored value", () => {
  for (const raw of ["", "neon-unknown", null]) {
    const h = mountGallery({ initialValue: raw });
    assert.equal(h.writes.length, 0, "must not rewrite unknown/empty value on render");
    assert.equal(h.gallery.element.querySelector("[data-preset-card='default']").getAttribute("aria-checked"), "true");
    assert.equal(h.gallery.element.querySelector("[data-appearance-messenger-preview='1']").dataset.cmTheme, "default");
  }
});

test("disabled scope disables all preset cards, shows reason tag, and blocks writes", async () => {
  const h = mountGallery({ scope: "project", initialValue: "butter", editable: false, disabledReason: "global_only" });
  const cards = h.gallery.element.querySelectorAll("[data-preset-card]");
  assert.equal(h.gallery.element.classList.contains("is-disabled"), true);
  assert.equal(h.gallery.element.querySelector("[data-preset-card='butter']").getAttribute("aria-checked"), "true");
  for (const card of cards) {
    assert.equal(card.disabled, true);
    assert.equal(card.getAttribute("aria-disabled"), "true");
  }
  const lock = h.gallery.element.querySelector("[data-messenger-lock-reason='1']");
  assert.equal(lock.hidden, false);
  assert.equal(lock.textContent, h.tr("js.settings.disabled.global_only"));

  cards[2].click();
  cards[1].dispatchEvent({ type: "keydown", key: "ArrowRight", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.length, 0, "disabled cards must not trigger writes");
});

test("radio group supports ArrowRight, ArrowLeft, Home, and End keyboard navigation", async () => {
  const h = mountGallery({ initialValue: "default" });
  const btn = id => h.gallery.element.querySelector(`[data-preset-card='${id}']`);

  btn("default").dispatchEvent({ type: "keydown", key: "ArrowRight", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.at(-1).value, "butter");
  assert.equal(h.doc.activeElement, btn("butter"));

  btn("butter").dispatchEvent({ type: "keydown", key: "End", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.at(-1).value, "forest");
  assert.equal(h.doc.activeElement, btn("forest"));

  btn("forest").dispatchEvent({ type: "keydown", key: "ArrowDown", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.at(-1).value, "default");
  assert.equal(h.doc.activeElement, btn("default"));

  btn("default").dispatchEvent({ type: "keydown", key: "ArrowLeft", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.at(-1).value, "forest");

  btn("forest").dispatchEvent({ type: "keydown", key: "Home", preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(h.writes.at(-1).value, "default");
});

test("interactive preview composer appends safe local-only user row with single sent check and no network writes", () => {
  const h = mountGallery();
  const thread = h.gallery.element.querySelector("[data-messenger-preview-thread='1']");
  const input = h.gallery.element.querySelector("[data-messenger-preview-input='1']");
  const sendBtn = h.gallery.element.querySelector("[data-messenger-preview-send='1']");

  const before = thread.children.length;
  const payload = '<img src=x onerror="alert(1)"> hello';
  input.value = payload;
  sendBtn.click();

  assert.equal(thread.children.length, before + 1);
  assert.equal(input.value, "");
  assert.equal(h.writes.length, 0, "local preview send never writes config");
  const added = thread.children[thread.children.length - 1];
  assert.equal(added.dataset.messengerPreviewLocal, "1");
  assert.equal(added.querySelector(".ws-cm-md-p").textContent, payload);
  assert.equal(added.querySelectorAll("img").length, 0, "never parses user input as HTML");
  assert.equal(added.querySelectorAll(".ws-cm-sent-check").length, 1, "single sent check present");
  assert.equal(added.querySelectorAll(".ws-cm-read").length, 0, "no read label");
  assert.equal(added.querySelectorAll(".ws-cm-dblcheck").length, 0, "no double check");

  input.value = "Enter send test";
  input.dispatchEvent({ type: "keydown", key: "Enter", isComposing: false, preventDefault() {} });
  assert.equal(thread.children.length, before + 2);
});

test("search entry uses literal keys, avoids font/글꼴 collisions, and assets stay under 40,960 bytes", () => {
  const h = mountGallery();
  const entry = h.win.WsSettingsAppearanceMessenger.searchEntry(h.tr);
  assert.equal(entry.section, "appearance");
  assert.equal(entry.target, "appearance-messenger-theme");
  assert.equal(entry.key, "");
  assert.doesNotMatch(entry.keywords.toLowerCase(), /\bfont\b/);
  assert.match(entry.keywords.toLowerCase(), /messenger theme/);
  assert.match(entry.keywords.toLowerCase(), /preset/);
  assert.match(entry.keywords.toLowerCase(), /skin/);

  const ko = readLocale("ko");
  assert.doesNotMatch(ko["js.settings.appearance.search.messenger_theme"], /글꼴/);
  assert.match(ko["js.settings.appearance.search.messenger_theme"], /테마/);
  assert.match(ko["js.settings.appearance.search.messenger_theme"], /메신저/);

  for (const name of ["dashboard-settings-appearance-messenger.js", "dashboard-settings-appearance.css"]) {
    const size = fs.statSync(path.join(assetsDir, name)).size;
    assert.ok(size < 40960, `${name} is ${size} bytes (cap 40960)`);
  }
});
