const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assets = path.join(__dirname, "assets");
const enTable = JSON.parse(
  fs.readFileSync(path.join(__dirname, "..", "wsi18n", "tables", "en.json"), "utf8")
);

function createFakeDOM() {
  class FakeClassList {
    constructor(el) {
      this._el = el;
      this._set = new Set();
    }
    _syncFromString(str) {
      this._set = new Set(String(str || "").trim().split(/\s+/).filter(Boolean));
    }
    add(...names) {
      for (const n of names) {
        if (n) this._set.add(n);
      }
      this._el._className = [...this._set].join(" ");
    }
    remove(...names) {
      for (const n of names) this._set.delete(n);
      this._el._className = [...this._set].join(" ");
    }
    toggle(name, force) {
      const want = force === undefined ? !this._set.has(name) : !!force;
      if (want) this._set.add(name);
      else this._set.delete(name);
      this._el._className = [...this._set].join(" ");
      return want;
    }
    contains(name) {
      return this._set.has(name);
    }
  }

  class FakeElement {
    constructor(tag) {
      this.nodeType = 1;
      this.tagName = String(tag).toUpperCase();
      this._className = "";
      this.classList = new FakeClassList(this);
      this.attributes = new Map();
      this.dataset = new Proxy({}, {
        get: (t, prop) => t[prop],
        set: (t, prop, val) => {
          t[prop] = String(val);
          const attr = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          this.attributes.set(attr, String(val));
          return true;
        },
        deleteProperty: (t, prop) => {
          delete t[prop];
          const attr = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          this.attributes.delete(attr);
          return true;
        }
      });
      this.style = {};
      this.children = [];
      this.parentNode = null;
      this.listeners = new Map();
      this.value = "";
      this.textContent = "";
      this.hidden = false;
      this.disabled = false;
      this.type = "";
      this.inputMode = "";
      this.autocomplete = "";
      this.spellcheck = true;
      this.selectedCount = 0;
      this.blurredCount = 0;
      this.focusedCount = 0;
    }
    get className() {
      return this._className;
    }
    set className(val) {
      this._className = String(val || "");
      this.classList._syncFromString(this._className);
    }
    setAttribute(name, val) {
      this.attributes.set(name, String(val));
      if (name === "class") this.className = String(val);
      if (name === "type") this.type = String(val);
      if (name === "inputmode") this.inputMode = String(val);
      if (name === "autocomplete") this.autocomplete = String(val);
      if (name === "spellcheck") this.spellcheck = String(val) !== "false";
      if (name.startsWith("data-")) {
        const camel = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        this.dataset[camel] = String(val);
      }
    }
    getAttribute(name) {
      return this.attributes.has(name) ? this.attributes.get(name) : null;
    }
    hasAttribute(name) {
      return this.attributes.has(name);
    }
    append(...nodes) {
      for (const n of nodes) {
        if (n == null) continue;
        if (typeof n === "string") {
          this.textContent += n;
        } else {
          n.parentNode = this;
          this.children.push(n);
        }
      }
    }
    appendChild(n) {
      this.append(n);
      return n;
    }
    replaceChildren(...nodes) {
      for (const c of this.children) c.parentNode = null;
      this.children = [];
      this.append(...nodes);
    }
    addEventListener(type, fn) {
      if (!this.listeners.has(type)) this.listeners.set(type, []);
      this.listeners.get(type).push(fn);
    }
    dispatchEvent(evt) {
      const event = typeof evt === "string" ? { type: evt } : Object.assign({}, evt);
      event.target = this;
      event.defaultPrevented = false;
      event.preventDefault = function () { event.defaultPrevented = true; };
      const list = this.listeners.get(event.type) || [];
      for (const fn of [...list]) fn.call(this, event);
      return event;
    }
    select() {
      this.selectedCount++;
    }
    blur() {
      this.blurredCount++;
    }
    focus() {
      this.focusedCount++;
    }
    matches(sel) {
      if (sel.startsWith(".")) return this.classList.contains(sel.slice(1));
      const attrMatch = /^\[([a-z0-9-]+)(?:="([^"]*)")?\]$/i.exec(sel);
      if (attrMatch) {
        const [, attr, expected] = attrMatch;
        if (!this.attributes.has(attr)) return false;
        return expected === undefined ? true : this.attributes.get(attr) === expected;
      }
      return this.tagName.toLowerCase() === sel.toLowerCase();
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const child of node.children) {
          if (child.matches && child.matches(sel)) out.push(child);
          walk(child);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    closest(sel) {
      let cur = this;
      while (cur) {
        if (cur.matches && cur.matches(sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
  }

  const document = {
    createElement: (tag) => new FakeElement(tag)
  };
  return { document, FakeElement };
}

function loadWidgets() {
  const { document, FakeElement } = createFakeDOM();
  const wsT = (key, ...args) => {
    const tmpl = enTable[key] || key;
    return args.reduce((acc, v, i) => acc.replace(new RegExp("\\{" + i + "\\}", "g"), String(v)), tmpl);
  };
  const win = {
    document,
    wsT,
    setTimeout: () => 1,
    clearTimeout: () => {},
    console
  };
  win.window = win;
  win.globalThis = win;
  const ctx = vm.createContext(win);
  for (const name of ["dashboard-numeric-input.js", "dashboard-compaction-widget.js"]) {
    const src = fs.readFileSync(path.join(assets, name), "utf8");
    vm.runInContext(src + "\n;\n", ctx, { filename: name });
  }
  return {
    window: ctx.window,
    document,
    FakeElement,
    WsNumericInput: ctx.window.WsNumericInput,
    WsCompactionWidget: ctx.window.WsCompactionWidget
  };
}

test("WsNumericInput enforces attributes, focus full-select + one-shot mouseup, free typing, blur/Enter clamp, and Escape revert", () => {
  const { WsNumericInput } = loadWidgets();

  assert.equal(WsNumericInput.parseIntStrict("180"), 180);
  assert.equal(WsNumericInput.parseIntStrict(" -42 "), -42);
  assert.equal(WsNumericInput.parseIntStrict("18.5"), null);
  assert.equal(WsNumericInput.parseIntStrict("18abc"), null);
  assert.equal(WsNumericInput.parseIntStrict(""), null);
  assert.equal(WsNumericInput.clampInt("10", 40, 850, 180), 40);
  assert.equal(WsNumericInput.clampInt("999", 40, 850, 180), 850);
  assert.equal(WsNumericInput.clampInt("bad", 40, 850, 180), 180);

  const previews = [];
  const commits = [];
  const reverts = [];
  let dynamicMax = 240;

  const handle = WsNumericInput.create({
    value: 180,
    className: "custom-num",
    getBounds: () => ({ min: 40, max: dynamicMax }),
    onPreview: (n) => previews.push(n),
    onCommit: (n) => commits.push(n),
    onRevert: (n) => reverts.push(n)
  });

  const input = handle.input;
  assert.equal(input.type, "text");
  assert.equal(input.inputMode, "numeric");
  assert.equal(input.getAttribute("inputmode"), "numeric");
  assert.equal(input.autocomplete, "off");
  assert.equal(input.spellcheck, false);
  assert.equal(input.classList.contains("ws-num-input"), true);
  assert.equal(input.classList.contains("custom-num"), true);
  assert.equal(input.value, "180");

  // Focus selects all; first mouseup is prevented; second mouseup is not.
  input.dispatchEvent("focus");
  assert.equal(input.selectedCount, 1);
  const up1 = input.dispatchEvent("mouseup");
  assert.equal(up1.defaultPrevented, true);
  const up2 = input.dispatchEvent("mouseup");
  assert.equal(up2.defaultPrevented, false);

  // Free typing: "1" -> "18" -> "180" (zero mid-keystroke clamping!) and clearing to ""
  input.value = "";
  input.dispatchEvent("input");
  assert.equal(input.value, "");
  input.value = "1";
  input.dispatchEvent("input");
  assert.equal(input.value, "1");
  input.value = "18";
  input.dispatchEvent("input");
  assert.equal(input.value, "18");
  input.value = "180";
  input.dispatchEvent("input");
  assert.equal(input.value, "180");
  assert.deepEqual(previews, [1, 18, 180]);
  assert.deepEqual(commits, []);

  // Enter clamps against dynamic bounds (max 240) and commits
  input.value = "300";
  const enterEvt = input.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(enterEvt.defaultPrevented, true);
  assert.equal(input.value, "240");
  assert.equal(handle.getCommitted(), 240);
  assert.deepEqual(commits, [240]);

  // Subsequent blur without edits does NOT duplicate commit
  input.dispatchEvent("blur");
  assert.deepEqual(commits, [240]);

  // Min clamp on blur
  input.value = "5";
  input.dispatchEvent("blur");
  assert.equal(input.value, "40");
  assert.deepEqual(commits, [240, 40]);

  // Empty string on blur reverts to lastCommitted without committing
  input.value = "";
  input.dispatchEvent("blur");
  assert.equal(input.value, "40");
  assert.deepEqual(commits, [240, 40]);

  // Escape reverts to lastCommitted and blurs cleanly
  input.value = "199";
  const escEvt = input.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escEvt.defaultPrevented, true);
  assert.equal(input.value, "40");
  assert.equal(input.blurredCount, 1);
  assert.equal(reverts[reverts.length - 1], 40);
  assert.deepEqual(commits, [240, 40]);

  // submitFormOnEnter allows default form submit while clamping input.value
  const formHandle = WsNumericInput.create({
    value: 30,
    min: 5,
    max: 120,
    submitFormOnEnter: true
  });
  formHandle.input.value = "999";
  const formEnter = formHandle.input.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(formEnter.defaultPrevented, false);
  assert.equal(formHandle.input.value, "120");
});

test("WsCompactionWidget pure helpers parse, compute effectiveTokens, format, and clampRoleK accurately", () => {
  const { WsCompactionWidget } = loadWidgets();

  // parseThreshold
  const parse = (raw) => Object.assign({}, WsCompactionWidget.parseThreshold(raw));
  assert.deepEqual(parse("70%|180k"), { pct: 70, tokensK: 180, raw: "70%|180k" });
  assert.deepEqual(parse("80%|250k"), { pct: 80, tokensK: 250, raw: "80%|250k" });
  assert.deepEqual(parse("60%"), { pct: 60, tokensK: null, raw: "60%" });
  assert.deepEqual(parse("180k"), { pct: null, tokensK: 180, raw: "180k" });
  assert.deepEqual(parse("1.5m"), { pct: null, tokensK: 1500, raw: "1.5m" });
  assert.deepEqual(parse("200k|50%"), { pct: 50, tokensK: 200, raw: "200k|50%" });
  assert.deepEqual(parse("70"), { pct: 70, tokensK: null, raw: "70" });
  assert.deepEqual(parse(""), { pct: null, tokensK: null, raw: "" });
  assert.deepEqual(parse(null), { pct: null, tokensK: null, raw: "" });
  assert.deepEqual(parse("bogus"), { pct: null, tokensK: null, raw: "bogus" });
  assert.deepEqual(parse("0%"), { pct: null, tokensK: null, raw: "0%" });
  assert.deepEqual(parse("150%"), { pct: null, tokensK: null, raw: "150%" });
  assert.deepEqual(parse("100k|200k"), { pct: null, tokensK: null, raw: "100k|200k" });

  // effectiveTokens mirrors Go wsconfig.Threshold.Point
  const leadSoft = WsCompactionWidget.parseThreshold("70%|180k");
  const leadHard = WsCompactionWidget.parseThreshold("80%|250k");
  assert.equal(WsCompactionWidget.effectiveTokens(leadSoft, 200000), 140000);
  assert.equal(WsCompactionWidget.effectiveTokens(leadHard, 200000), 160000);
  assert.equal(WsCompactionWidget.effectiveTokens(leadSoft, 1000000), 180000);
  assert.equal(WsCompactionWidget.effectiveTokens(leadHard, 1000000), 250000);
  // Large K capped by percentage on 1M window
  assert.equal(WsCompactionWidget.effectiveTokens(WsCompactionWidget.parseThreshold("70%|750k"), 1000000), 700000);
  // Token-only past window never fires -> null
  assert.equal(WsCompactionWidget.effectiveTokens(WsCompactionWidget.parseThreshold("250k"), 200000), null);
  assert.equal(WsCompactionWidget.effectiveTokens(WsCompactionWidget.parseThreshold("60%"), 200000), 120000);
  assert.equal(WsCompactionWidget.effectiveTokens(leadSoft, 0), null);

  // formatThreshold
  assert.equal(WsCompactionWidget.formatThreshold("soft", 180), "70%|180k");
  assert.equal(WsCompactionWidget.formatThreshold("hard", 250), "80%|250k");

  // clampRoleK enforces [40, 850] / [80, 950] and soft < hard with gap 10 on edited key ONLY
  assert.equal(WsCompactionWidget.clampRoleK("soft", 10, 250), 40);
  assert.equal(WsCompactionWidget.clampRoleK("soft", 260, 250), 240);
  assert.equal(WsCompactionWidget.clampRoleK("soft", 900, null), 850);
  assert.equal(WsCompactionWidget.clampRoleK("soft", 50, 30), 29);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 50, 180), 190);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 60, null), 80);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 1200, 180), 950);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 900, 950), 951);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 900, 960), 961);
  assert.equal(WsCompactionWidget.clampRoleK("hard", 1200, 960), 961);
});

test("WsCompactionWidget DOM saves only the edited key, preserves untouched legacy custom-% sibling, and updates live 200K/1M preview", async () => {
  const { WsCompactionWidget } = loadWidgets();
  const saved = [];
  const roles = [];

  const widget = WsCompactionWidget.render({
    mode: "hub",
    initialRole: "lead",
    onRoleChange: (r) => roles.push(r),
    values: {
      lead_advisory: { raw: "70%|180k", defaultRaw: "70%|200k", editable: true },
      lead_hard: { raw: "60%|250k", defaultRaw: "80%|300k", editable: true },
      worker_advisory: { raw: "60%", defaultRaw: "70%|200k", editable: true },
      worker_hard: { raw: "80%|500k", defaultRaw: "80%|500k", editable: true }
    },
    onSaveKey: async (key, formatted) => {
      saved.push({ key, formatted });
    }
  });

  // Initial Lead view: legacy badge shown ONLY on lead_hard ("60%|250k"), NOT on lead_advisory
  const softField = widget.querySelector('[data-config-key="compaction.lead_advisory"]');
  const hardField = widget.querySelector('[data-config-key="compaction.lead_hard"]');
  assert.ok(softField && hardField);
  assert.equal(softField.querySelector("[data-cmp-legacy]").hidden, true);
  assert.equal(hardField.querySelector("[data-cmp-legacy]").hidden, false);
  assert.match(hardField.querySelector("[data-cmp-legacy]").textContent, /60%\|250k/);

  // Initial preview respects untouched legacy 60% hard cap on 200K window (120K!) and 250K on 1M
  const chip = widget.querySelector("[data-cmp-stored-chip]");
  const r200 = widget.querySelector('[data-cmp-window-readout="200000"]');
  const r1m = widget.querySelector('[data-cmp-window-readout="1000000"]');
  assert.equal(chip.textContent, "70%|180k · 60%|250k");
  assert.equal(r200.textContent, "Soft 140K · Hard 120K");
  assert.equal(r1m.textContent, "Soft 180K · Hard 250K");

  // Live typing in Soft input updates preview without clamping mid-typing or saving
  const softInput = softField.querySelector('[data-cmp-input="soft"]');
  softInput.value = "120";
  softInput.dispatchEvent("input");
  assert.equal(r200.textContent, "Soft 120K · Hard 120K");
  assert.equal(r1m.textContent, "Soft 120K · Hard 250K");
  assert.equal(saved.length, 0);

  // Committing Soft above sibling hardK (250) clamps ONLY soft to 240 and saves ONLY lead_advisory
  softInput.value = "280";
  softInput.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(softInput.value, "240");
  assert.deepEqual(saved, [{ key: "compaction.lead_advisory", formatted: "70%|240k" }]);
  // Untouched legacy hard sibling remains 60%|250k!
  assert.equal(chip.textContent, "70%|240k · 60%|250k");
  assert.equal(hardField.querySelector("[data-cmp-legacy]").hidden, false);

  // Switch to Worker tab (legacy percent-only worker_advisory "60%" never crashes)
  const workerTab = widget.querySelector('[data-cmp-role="worker"]');
  workerTab.dispatchEvent("click");
  assert.deepEqual(roles, ["worker"]);
  assert.equal(workerTab.getAttribute("aria-selected"), "true");
  const wSoftField = widget.querySelector('[data-config-key="compaction.worker_advisory"]');
  const wHardField = widget.querySelector('[data-config-key="compaction.worker_hard"]');
  assert.ok(wSoftField && wHardField);
  assert.equal(wSoftField.querySelector("[data-cmp-legacy]").hidden, false);
  assert.match(wSoftField.querySelector("[data-cmp-legacy]").textContent, /60%/);
  assert.equal(r200.textContent, "Soft 120K · Hard 160K");
  assert.equal(r1m.textContent, "Soft 600K · Hard 500K");

  // Editing worker_hard via slider change saves ONLY worker_hard while worker_advisory stays "60%"
  const wHardSlider = wHardField.querySelector('[data-cmp-slider="hard"]');
  wHardSlider.value = "620";
  wHardSlider.dispatchEvent("change");
  assert.deepEqual(saved, [
    { key: "compaction.lead_advisory", formatted: "70%|240k" },
    { key: "compaction.worker_hard", formatted: "80%|620k" }
  ]);
  assert.equal(chip.textContent, "60% · 80%|620k");
});

test("WsCompactionWidget settings mode renders provenance, lock/draft states, warnings, and reverts on save failure", async () => {
  const { WsCompactionWidget, document } = loadWidgets();
  const mountedKeys = [];

  const widget = WsCompactionWidget.render({
    mode: "settings",
    initialRole: "lead",
    values: {
      lead_advisory: {
        raw: "70%|180k",
        defaultRaw: "70%|200k",
        keyLabel: "compaction.lead_advisory.claude",
        description: "Lead advisory description",
        editable: true,
        overridden: true,
        hasDraft: true,
        warnings: ["Custom warning text"],
        renderProvenance: () => {
          const prov = document.createElement("div");
          prov.className = "kprov";
          const drawer = document.createElement("div");
          drawer.className = "layer-drawer";
          return { node: prov, drawer };
        },
        onMountField: (fieldEl) => mountedKeys.push(fieldEl.dataset.configKey)
      },
      lead_hard: {
        raw: "80%|250k",
        defaultRaw: "80%|300k",
        keyLabel: "compaction.lead_hard.claude",
        editable: false,
        lockReason: "Read-only"
      },
      worker_advisory: { raw: "70%|200k", defaultRaw: "70%|200k", editable: true },
      worker_hard: { raw: "80%|500k", defaultRaw: "80%|500k", editable: true }
    },
    onSaveKey: () => Promise.reject(new Error("boom"))
  });

  const softField = widget.querySelector('[data-config-key="compaction.lead_advisory"]');
  const hardField = widget.querySelector('[data-config-key="compaction.lead_hard"]');
  assert.equal(softField.classList.contains("is-overridden"), true);
  assert.equal(softField.classList.contains("is-draft"), true);
  assert.ok(softField.querySelector(".kprov"));
  assert.ok(softField.querySelector(".layer-drawer"));
  assert.equal(softField.querySelector(".cmp-key-code").textContent, "compaction.lead_advisory.claude");
  assert.equal(softField.querySelector(".cmp-warn").textContent, "Custom warning text");
  assert.deepEqual(mountedKeys, ["compaction.lead_advisory"]);

  assert.equal(hardField.classList.contains("is-disabled"), true);
  assert.equal(hardField.querySelector(".cmp-tag-lock").textContent, "Read-only");
  assert.equal(hardField.querySelector('[data-cmp-slider="hard"]').disabled, true);
  assert.equal(hardField.querySelector('[data-cmp-input="hard"]').disabled, true);

  // Save failure reverts numeric input and displays error status
  const softInput = softField.querySelector('[data-cmp-input="soft"]');
  softInput.value = "210";
  softInput.dispatchEvent("blur");
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(softInput.value, "180");
  const statusPill = widget.querySelector(".cmp-status-pill");
  assert.equal(statusPill.hidden, false);
  assert.equal(statusPill.classList.contains("is-err"), true);
});

test("WsCompactionWidget preserves strict soft < hard and untouched legacy sibling when legacy soft >= 950k", async () => {
  const { WsCompactionWidget } = loadWidgets();
  const saved = [];

  const widget = WsCompactionWidget.render({
    mode: "hub",
    initialRole: "lead",
    values: {
      lead_advisory: { raw: "960k", defaultRaw: "70%|200k", editable: true },
      lead_hard: { raw: "80%|980k", defaultRaw: "80%|300k", editable: true },
      worker_advisory: { raw: "65%|950k", defaultRaw: "70%|200k", editable: true },
      worker_hard: { raw: "80%|970k", defaultRaw: "80%|500k", editable: true }
    },
    onSaveKey: async (key, formatted) => {
      saved.push({ key, formatted });
    }
  });

  // Lead: legacy token-only soft 960k stays untouched while editing hard to 900 clamps strictly above 960 -> 961k
  const leadSoftField = widget.querySelector('[data-config-key="compaction.lead_advisory"]');
  const leadHardField = widget.querySelector('[data-config-key="compaction.lead_hard"]');
  const leadHardInput = leadHardField.querySelector('[data-cmp-input="hard"]');
  leadHardInput.value = "900";
  leadHardInput.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(leadHardInput.value, "961");
  assert.deepEqual(saved, [{ key: "compaction.lead_hard", formatted: "80%|961k" }]);
  assert.equal(leadSoftField.querySelector("[data-cmp-legacy]").hidden, false);
  assert.equal(widget.querySelector("[data-cmp-stored-chip]").textContent, "960k · 80%|961k");

  // Worker: legacy custom-% soft 65%|950k stays untouched while editing hard to 900 clamps strictly above 950 -> 951k
  widget.setRole("worker");
  const workerHardField = widget.querySelector('[data-config-key="compaction.worker_hard"]');
  const workerHardInput = workerHardField.querySelector('[data-cmp-input="hard"]');
  workerHardInput.value = "900";
  workerHardInput.dispatchEvent("blur");
  assert.equal(workerHardInput.value, "951");
  assert.deepEqual(saved, [
    { key: "compaction.lead_hard", formatted: "80%|961k" },
    { key: "compaction.worker_hard", formatted: "80%|951k" }
  ]);
  assert.equal(widget.querySelector("[data-cmp-stored-chip]").textContent, "65%|950k · 80%|951k");
});

test("WsCompactionWidget serializes per-role saves and never clamps dependent sibling against unconfirmed optimistic state", async () => {
  const { WsCompactionWidget } = loadWidgets();
  const calls = [];
  const deferreds = [];

  const widget = WsCompactionWidget.render({
    mode: "hub",
    initialRole: "lead",
    values: {
      lead_advisory: { raw: "70%|180k", defaultRaw: "70%|200k", editable: true },
      lead_hard: { raw: "80%|250k", defaultRaw: "80%|300k", editable: true },
      worker_advisory: { raw: "70%|200k", defaultRaw: "70%|200k", editable: true },
      worker_hard: { raw: "80%|500k", defaultRaw: "80%|500k", editable: true }
    },
    onSaveKey: (key, formatted) => {
      calls.push({ key, formatted });
      let resolve, reject;
      const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
      deferreds.push({ key, formatted, resolve, reject });
      return promise;
    }
  });

  const softInput = widget.querySelector('[data-cmp-input="soft"]');
  const hardInput = widget.querySelector('[data-cmp-input="hard"]');
  const hardSlider = widget.querySelector('[data-cmp-slider="hard"]');

  // 1) Commit soft=100 (pending). While pending, commit hard=110 via slider.
  // Hard must NOT dispatch concurrently, and must NOT clamp against unconfirmed soft=100.
  softInput.value = "100";
  softInput.dispatchEvent("blur");
  assert.equal(calls.length, 1);
  assert.deepEqual(calls[0], { key: "compaction.lead_advisory", formatted: "70%|100k" });

  hardSlider.value = "110";
  hardSlider.dispatchEvent("change");
  assert.equal(calls.length, 1, "dependent hard save is serialized behind pending soft save");

  // Reject soft=100 -> soft rolls back to 180k, then queued hard re-clamps against confirmed 180k -> 190k.
  deferreds[0].reject(new Error("soft failed"));
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(softInput.value, "180");
  assert.equal(calls.length, 2);
  assert.deepEqual(calls[1], { key: "compaction.lead_hard", formatted: "80%|190k" });
  deferreds[1].resolve({ ok: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(hardInput.value, "190");
  assert.equal(widget.querySelector("[data-cmp-stored-chip]").textContent, "70%|180k · 80%|190k");

  // 2) Commit soft=100 (pending), then commit hard=210 (queued behind pending soft).
  // Both succeed sequentially with soft < hard.
  softInput.value = "100";
  softInput.dispatchEvent("blur");
  assert.equal(calls.length, 3);
  hardInput.value = "210";
  hardInput.dispatchEvent("blur");
  assert.equal(calls.length, 3, "second save waits until first settles");
  deferreds[2].resolve({ ok: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(calls.length, 4);
  assert.deepEqual(calls[3], { key: "compaction.lead_hard", formatted: "80%|210k" });
  deferreds[3].resolve({ ok: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(widget.querySelector("[data-cmp-stored-chip]").textContent, "70%|100k · 80%|210k");

  // 3) Commit soft=200 (pending), then commit hard=150 (allowed by confirmed soft=100, queued).
  // When soft=200 succeeds, queued hard=150 re-clamps against confirmed soft=200 -> 210 (no-op) and reverts input.
  softInput.value = "200";
  softInput.dispatchEvent("blur");
  assert.equal(calls.length, 5);
  hardInput.value = "150";
  hardInput.dispatchEvent("blur");
  assert.equal(calls.length, 5);
  deferreds[4].resolve({ ok: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(calls.length, 5, "queued hard re-clamped to existing 210k and skipped inverted write");
  assert.equal(hardInput.value, "210");
  assert.equal(widget.querySelector("[data-cmp-stored-chip]").textContent, "70%|200k · 80%|210k");
});

test("WsCompactionWidget guards legacy hard thresholds <= 1k so soft never clamps to 70%|1k", async () => {
  const { WsCompactionWidget } = loadWidgets();
  assert.equal(WsCompactionWidget.clampRoleK("soft", 50, 1), null);
  assert.equal(WsCompactionWidget.clampRoleK("soft", 50, 0.5), null);
  assert.equal(WsCompactionWidget.clampRoleK("soft", 50, 1.5), 1);

  const saved = [];
  const widget = WsCompactionWidget.render({
    mode: "hub",
    initialRole: "lead",
    values: {
      lead_advisory: { raw: "70%|180k", defaultRaw: "70%|200k", editable: true },
      lead_hard: { raw: "1k", defaultRaw: "80%|300k", editable: true },
      worker_advisory: { raw: "70%|200k", defaultRaw: "70%|200k", editable: true },
      worker_hard: { raw: "0.5k", defaultRaw: "80%|500k", editable: true }
    },
    onSaveKey: async (key, formatted) => {
      saved.push({ key, formatted });
    }
  });

  const softInput = widget.querySelector('[data-cmp-input="soft"]');
  softInput.value = "50";
  softInput.dispatchEvent({ type: "keydown", key: "Enter" });
  assert.equal(saved.length, 0, "soft edit against 1k hard never persists 70%|1k");
  assert.equal(softInput.value, "180");
  assert.equal(widget.querySelector(".cmp-status-pill").hidden, false);
  assert.equal(widget.querySelector(".cmp-status-pill").classList.contains("is-err"), true);

  widget.setRole("worker");
  const wSoftSlider = widget.querySelector('[data-cmp-slider="soft"]');
  wSoftSlider.value = "40";
  wSoftSlider.dispatchEvent("change");
  assert.equal(saved.length, 0, "soft slider against 0.5k hard never persists 70%|1k");
});

test("WsCompactionWidget serializes saves across Settings rerenders that replace the widget instance", async () => {
  const { WsCompactionWidget } = loadWidgets();
  const state = {
    lead_advisory: "70%|200k",
    lead_hard: "80%|300k",
    worker_advisory: "70%|200k",
    worker_hard: "80%|500k"
  };
  const calls = [];
  const deferreds = [];
  let currentWidget = null;

  function mountWidget() {
    currentWidget = WsCompactionWidget.render({
      mode: "settings",
      queueKey: "global::*",
      initialRole: "lead",
      values: {
        lead_advisory: { raw: state.lead_advisory, defaultRaw: "70%|200k", editable: true, entry: { key: "compaction.lead_advisory", selectors: { harness: "*" } } },
        lead_hard: { raw: state.lead_hard, defaultRaw: "80%|300k", editable: true, entry: { key: "compaction.lead_hard", selectors: { harness: "*" } } },
        worker_advisory: { raw: state.worker_advisory, defaultRaw: "70%|200k", editable: true, entry: { key: "compaction.worker_advisory", selectors: { harness: "*" } } },
        worker_hard: { raw: state.worker_hard, defaultRaw: "80%|500k", editable: true, entry: { key: "compaction.worker_hard", selectors: { harness: "*" } } }
      },
      onSaveKey: (key, formatted) => {
        const slot = key.replace("compaction.", "");
        let resolve, reject;
        const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
        calls.push({ key, formatted, slot });
        deferreds.push({
          key,
          formatted,
          slot,
          succeed: () => {
            state[slot] = formatted;
            mountWidget(); // Simulate Settings rows.submitConfig -> renderContent() before promise resolves.
            resolve({ entry: { key, value: formatted } });
          },
          fail: () => reject(new Error("save failed"))
        });
        return promise;
      }
    });
    return currentWidget;
  }

  mountWidget();
  const w1Soft = currentWidget.querySelector('[data-cmp-input="soft"]');
  const w1Hard = currentWidget.querySelector('[data-cmp-input="hard"]');

  // 1) Commit soft=100 on W1; while pending, queue hard=210 on W1.
  w1Soft.value = "100";
  w1Soft.dispatchEvent("blur");
  assert.equal(calls.length, 1);
  assert.deepEqual(calls[0], { key: "compaction.lead_advisory", formatted: "70%|100k", slot: "lead_advisory" });

  w1Hard.value = "190";
  w1Hard.dispatchEvent("blur");
  assert.equal(calls.length, 1, "hard=210 queues behind soft=100");

  // 2) soft=100 succeeds -> Settings rerenders replacement W2 (100/250); W2 drains queued hard=210.
  deferreds[0].succeed();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(calls.length, 2, "queued hard=210 starts after soft=100 settles");
  assert.deepEqual(calls[1], { key: "compaction.lead_hard", formatted: "80%|210k", slot: "lead_hard" });

  // 3) While hard=210 is pending, edit soft=220 on replacement W2 -> must NOT dispatch concurrently!
  const w2Soft = currentWidget.querySelector('[data-cmp-input="soft"]');
  w2Soft.value = "220";
  w2Soft.dispatchEvent("blur");
  assert.equal(calls.length, 2, "W2 soft=220 serializes behind pending hard=210 from prior widget");

  // 4) hard=210 succeeds -> Settings rerenders W3 (100/210); W3 clamps queued soft=220 against confirmed 210 -> 200.
  deferreds[1].succeed();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(calls.length, 3);
  assert.deepEqual(calls[2], { key: "compaction.lead_advisory", formatted: "70%|200k", slot: "lead_advisory" });

  deferreds[2].succeed();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(state.lead_advisory, "70%|200k");
  assert.equal(state.lead_hard, "80%|210k");
  assert.equal(currentWidget.querySelector('[data-cmp-input="soft"]').value, "200");
  assert.equal(currentWidget.querySelector('[data-cmp-input="hard"]').value, "210");
});

test("WsSettingsRows.boundSubmit preserves originating scope/target and repo-proposal path when queued compaction saves drain after switching to Companion", async () => {
  const { document } = createFakeDOM();
  const wsT = (key) => enTable[key] || key;
  const win = {
    document,
    wsT,
    location: { search: "" },
    setTimeout: () => 1,
    clearTimeout: () => {},
    console
  };
  win.window = win;
  win.globalThis = win;
  const ctx = vm.createContext(win);
  for (const name of ["dashboard-numeric-input.js", "dashboard-compaction-widget.js", "dashboard-settings-rows-controls.js", "dashboard-settings-rows.js"]) {
    const src = fs.readFileSync(path.join(assets, name), "utf8");
    vm.runInContext(src + "\n;\n", ctx, { filename: name });
  }
  const { WsCompactionWidget, WsSettingsRows } = ctx.window;

  function makeScenario(initialSelection, useRepoProposal) {
    let activeSection = "compaction";
    let selection = initialSelection;
    const requests = [];
    const proposalCalls = [];
    const deferred = [];
    const snapshot = {
      scope: initialSelection.scope,
      target: initialSelection.target,
      entries: [
        { key: "compaction.lead_advisory", value: "70%|200k", default: "70%|200k", editable: true, selectors: { harness: "*" }, layers: [{ scope: initialSelection.scope, present: false }] },
        { key: "compaction.lead_hard", value: "80%|300k", default: "80%|300k", editable: true, selectors: { harness: "*" }, layers: [{ scope: initialSelection.scope, present: false }] },
        { key: "compaction.worker_advisory", value: "70%|200k", default: "70%|200k", editable: true, selectors: { harness: "*" }, layers: [{ scope: initialSelection.scope, present: false }] },
        { key: "compaction.worker_hard", value: "80%|500k", default: "80%|500k", editable: true, selectors: { harness: "*" }, layers: [{ scope: initialSelection.scope, present: false }] }
      ]
    };
    const content = document.createElement("div");
    const rows = WsSettingsRows.create({
      el: (tag, cls, text) => {
        const n = document.createElement(tag);
        if (cls) n.className = cls;
        if (text !== undefined) n.textContent = text;
        return n;
      },
      button: (cls, text) => document.createElement("button"),
      append: (p, ...c) => { p.append(...c); return p; },
      svgIcon: () => document.createElement("span"),
      catalog: [],
      content,
      buckets: new Map(),
      warnings: new Map(),
      openLayers: new Set(),
      extension: useRepoProposal ? {
        submit: (op, sel) => {
          proposalCalls.push({ op, sel });
          let resolve;
          const p = new Promise((r) => { resolve = r; });
          deferred.push(() => resolve({}));
          return p;
        }
      } : {},
      scopes: ["builtin", "synced", "global", "repo", "project", "session"],
      isCompanionSection: (s) => s === "companion" || s === "companion_avatars" || s === "companion_soul",
      getScope: () => selection.scope,
      getSelection: () => selection,
      getSnapshot: () => snapshot,
      getActiveSection: () => activeSection,
      renderCounts: () => {},
      renderContent: () => {},
      sectionEntries: () => snapshot.entries,
      editable: () => true,
      scopeName: (s) => s,
      scopeHref: () => "#",
      navigate: () => {},
      request: (url, body) => {
        requests.push({ url, body });
        let resolve;
        const p = new Promise((r) => { resolve = r; });
        deferred.push(() => resolve({ entry: { key: body.key, value: body.value, default: body.value, editable: true, selectors: body.selectors, layers: [{ scope: body.scope, present: true, selected: body.value }] } }));
        return p;
      }
    });

    const widget = WsCompactionWidget.render({
      mode: "settings",
      queueKey: initialSelection.scope + ":" + initialSelection.target + ":*",
      initialRole: "lead",
      values: {
        lead_advisory: { raw: "70%|200k", defaultRaw: "70%|200k", editable: true, entry: snapshot.entries[0] },
        lead_hard: { raw: "80%|300k", defaultRaw: "80%|300k", editable: true, entry: snapshot.entries[1] },
        worker_advisory: { raw: "70%|200k", defaultRaw: "70%|200k", editable: true, entry: snapshot.entries[2] },
        worker_hard: { raw: "80%|500k", defaultRaw: "80%|500k", editable: true, entry: snapshot.entries[3] }
      },
      onSaveKey: rows.boundSubmit(),
      t: wsT
    });
    return {
      widget,
      requests,
      proposalCalls,
      deferred,
      switchToCompanionAndGlobal: () => {
        activeSection = "companion";
        selection = { scope: "global", target: "", context: {} };
      }
    };
  }

  // 1. Project scope: switching to Companion mid-flight keeps queued sibling in project scope.
  const proj = makeScenario({ scope: "project", target: "ws-proj-1", context: { worktree: "wt-1", session: "s-1" } }, false);
  const pSoft = proj.widget.querySelector('[data-cmp-input="soft"]');
  const pHard = proj.widget.querySelector('[data-cmp-input="hard"]');
  pSoft.value = "100";
  pSoft.dispatchEvent("blur");
  pHard.value = "190";
  pHard.dispatchEvent("blur");
  assert.equal(proj.requests.length, 1);

  proj.switchToCompanionAndGlobal();
  proj.deferred[0]();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(proj.requests.length, 2);
  assert.deepEqual(
    { scope: proj.requests[1].body.scope, target: proj.requests[1].body.target, key: proj.requests[1].body.key, value: proj.requests[1].body.value },
    { scope: "project", target: "ws-proj-1", key: "compaction.lead_hard", value: "80%|210k" }
  );

  // 2. Repo scope: switching to Companion mid-flight keeps queued sibling in extension.submit (zero HTTP writes).
  const repo = makeScenario({ scope: "repo", target: "wt-repo-1", context: { worktree: "wt-repo-1", session: "s-1" } }, true);
  const rSoft = repo.widget.querySelector('[data-cmp-input="soft"]');
  const rHard = repo.widget.querySelector('[data-cmp-input="hard"]');
  rSoft.value = "155";
  rSoft.dispatchEvent("blur");
  rHard.value = "220";
  rHard.dispatchEvent("blur");
  assert.equal(repo.proposalCalls.length, 1);

  repo.switchToCompanionAndGlobal();
  repo.deferred[0]();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(repo.requests.length, 0, "repo scope never posts directly to /api/config/set");
  assert.equal(repo.proposalCalls.length, 2);
  assert.deepEqual(
    { scope: repo.proposalCalls[1].sel.scope, target: repo.proposalCalls[1].sel.target, key: repo.proposalCalls[1].op.key, value: repo.proposalCalls[1].op.value },
    { scope: "repo", target: "wt-repo-1", key: "compaction.lead_hard", value: "80%|220k" }
  );
});
