const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function makeEl(tag, cls = "", text = "") {
  const classes = new Set(String(cls || "").split(/\s+/).filter(Boolean));
  const el = {
    tagName: String(tag).toUpperCase(),
    className: String(cls || ""),
    textContent: text === undefined || text === null ? "" : String(text),
    hidden: false,
    disabled: false,
    value: "",
    children: [],
    dataset: {},
    attrs: {},
    listeners: {},
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      contains(c) { return classes.has(c); },
      toggle(c, force) {
        const next = force === undefined ? !classes.has(c) : !!force;
        if (next) classes.add(c);
        else classes.delete(c);
        return next;
      }
    },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] ?? null; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    dispatch(type) { for (const fn of [...(this.listeners[type] || [])]) fn({ target: this }); },
    append(...items) {
      for (const item of items) if (item) this.children.push(item);
    },
    all() {
      return this.children.flatMap(c => [c, ...(typeof c.all === "function" ? c.all() : [])]);
    }
  };
  return el;
}

function load(stateOverride = {}) {
  const shared = {
    state: { memoryTab: "soul", pendingItems: null, personaDraft: "", profileDraft: "", ...stateOverride },
    fetchJson: async () => ({ ok: true, data: null }),
    extractErrorMessage: (_r, d) => d,
    effectiveValue: () => "",
    canEditKey: () => true,
    groupMatchesFilter: () => true,
    makeGroup: (_ctx, id) => makeEl("section", "cs-group-" + id),
    attachHoldConfirm() {}
  };
  const win = { WsSettingsCompanionShared: shared };
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-settings-companion-soul.js", "utf8"), {
    window: win,
    document: { documentElement: { lang: "en" } },
    TextEncoder
  });
  return { soul: win.WsSettingsCompanionSoul, shared };
}

function makeCtx() {
  return {
    scope: "global",
    tr: (k, ...args) => args.length ? `${k}:${args.join("/")}` : k,
    el: (tag, cls, text) => makeEl(tag, cls, text),
    button: (cls, text, onClick) => {
      const b = makeEl("button", cls, text);
      if (onClick) b.addEventListener("click", onClick);
      return b;
    },
    append: (parent, ...items) => { parent.append(...items); return parent; },
    byKey: new Map(),
    specFor: () => null,
    matches: () => false,
    rerender() {}
  };
}

test("persona meter anchors on the server's formatted launch-sheet size and tracks edit deltas", () => {
  const { soul } = load();
  const persona = "# Mina\n\nVoice: warm\n";
  const data = { persona, launchSheetBytes: 120 };
  assert.equal(soul.personaSheetBytes(data, persona), 120, "unedited value shows the stored formatted size, not raw bytes");
  assert.equal(soul.personaSheetBytes(data, persona + "가나"), 126, "an edit shifts by its raw UTF-8 delta");
  assert.equal(soul.personaSheetBytes(data, ""), 100, "deleting text shrinks the estimate");
  assert.equal(soul.personaSheetBytes({ persona: "x".repeat(500), launchSheetBytes: 10 }, ""), 0, "never negative");
});

test("persona meter falls back to raw bytes without a server measurement", () => {
  const { soul } = load();
  assert.equal(soul.personaSheetBytes(null, "가a"), 4);
  assert.equal(soul.personaSheetBytes({ persona: "abc" }, "가a"), 4);
  assert.equal(soul.personaSheetBytes({ persona: "abc", launchSheetBytes: "n/a" }, "가a"), 4);
});

test("renderPersonaByteMeter updates meter DOM, dataset.bytes, .over class, and warning visibility across state.soulData budgets", () => {
  const { soul, shared } = load({
    soulData: { persona: "seed", launchSheetBytes: 100, launchSheetBudgetBytes: 110 }
  });
  const ctx = makeCtx();
  const view = soul.renderPersonaByteMeter(ctx);
  assert.equal(view.meter.dataset.companionPersonaBytes, "1");
  assert.equal(view.meter.getAttribute("aria-live"), "polite");
  assert.equal(view.warn.dataset.companionPersonaBytesWarn, "1");

  view.update("seed");
  assert.equal(view.meter.dataset.bytes, "100");
  assert.equal(view.meter.textContent, "js.settings.companion.memory.persona_bytes:100/110");
  assert.equal(view.meter.classList.contains("over"), false);
  assert.equal(view.warn.hidden, true);
  assert.equal(view.warn.textContent, "");

  // Exceed the custom 110B budget by adding 11 UTF-8 bytes.
  view.update("seed" + "a".repeat(11));
  assert.equal(view.meter.dataset.bytes, "111");
  assert.equal(view.meter.textContent, "js.settings.companion.memory.persona_bytes:111/110");
  assert.equal(view.meter.classList.contains("over"), true);
  assert.equal(view.warn.hidden, false);
  assert.equal(view.warn.textContent, "js.settings.companion.memory.persona_bytes_over:110");

  // Raising the server budget clears the warning on subsequent updates.
  shared.state.soulData = { persona: "seed", launchSheetBytes: 100, launchSheetBudgetBytes: 200 };
  view.update("seed" + "a".repeat(11));
  assert.equal(view.meter.classList.contains("over"), false);
  assert.equal(view.warn.hidden, true);
});

test("renderMemoryGroup wires persona textarea input events to renderPersonaByteMeter DOM nodes", () => {
  const persona = "hello";
  const { soul, shared } = load({
    memoryKey: "\n",
    personaDraft: persona,
    profileDraft: "",
    soulData: { persona, launchSheetBytes: 8188, launchSheetBudgetBytes: 8192 }
  });
  const group = soul.renderMemoryGroup(makeCtx());
  const all = group.all();
  const textarea = all.find(n => n.dataset.companionSoulEditor === "persona.md");
  const meter = all.find(n => n.dataset.companionPersonaBytes === "1");
  const warn = all.find(n => n.dataset.companionPersonaBytesWarn === "1");
  assert.ok(textarea && meter && warn);
  assert.equal(meter.dataset.bytes, "8188");
  assert.equal(meter.classList.contains("over"), false);
  assert.equal(warn.hidden, true);

  textarea.value = persona + "12345";
  textarea.dispatch("input");
  assert.equal(shared.state.personaDraft, persona + "12345");
  assert.equal(shared.state.personaDirty, true);
  assert.equal(meter.dataset.bytes, "8193");
  assert.equal(meter.classList.contains("over"), true);
  assert.equal(warn.hidden, false);
  assert.equal(warn.textContent, "js.settings.companion.memory.persona_bytes_over:8,192");
});
