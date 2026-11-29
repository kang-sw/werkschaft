const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const ASSETS = path.join(__dirname, "assets");
const read = name => fs.readFileSync(path.join(ASSETS, name), "utf8");
// values built inside the vm context are cross-realm: compare by JSON shape
const eq = (a, b, m) => assert.deepEqual(JSON.parse(JSON.stringify(a)), b, m);

// --- a minimal fake DOM: enough for the composer, the resize grips, nothing more
function makeNode(tag, doc) {
  const n = {
    tagName: String(tag).toUpperCase(), className: "", title: "", type: "", rows: 1, placeholder: "",
    hidden: false, disabled: false, clientWidth: 0, scrollWidth: 0,
    children: [], attrs: {}, dataset: {}, listeners: {}, style: {}, parentNode: null, ownerDocument: doc,
    _text: "",
    get textContent() { return this._text + this.children.map(c => c.textContent).join(""); },
    set textContent(v) { this._text = String(v); this.children = []; },
    get lastChild() { return this.children[this.children.length - 1] || null; },
    get firstChild() { return this.children[0] || null; },
    classList: null,
    setAttribute(k, v) { this.attrs[k] = String(v); if (k === "class") this.className = String(v); },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    removeAttribute(k) { delete this.attrs[k]; },
    append(...kids) { kids.forEach(k => { k.parentNode = this; this.children.push(k); }); },
    appendChild(k) { this.append(k); return k; },
    removeChild(k) { this.children = this.children.filter(c => c !== k); k.parentNode = null; },
    replaceChildren(...kids) { this.children = []; this.append(...kids); },
    remove() { if (this.parentNode) this.parentNode.removeChild(this); },
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); },
    removeEventListener(t, f) { this.listeners[t] = (this.listeners[t] || []).filter(x => x !== f); },
    fire(t, ev) { (this.listeners[t] || []).slice().forEach(f => f(Object.assign({ preventDefault() {} }, ev))); },
    setPointerCapture() {}
  };
  n.classList = {
    contains: c => n.className.split(/\s+/).includes(c),
    add: (...cs) => { cs.forEach(c => { if (!n.classList.contains(c)) n.className = (n.className + " " + c).trim(); }); },
    remove: (...cs) => { n.className = n.className.split(/\s+/).filter(c => c && !cs.includes(c)).join(" "); },
    toggle: (c, on) => { const want = on === undefined ? !n.classList.contains(c) : !!on; want ? n.classList.add(c) : n.classList.remove(c); return want; }
  };
  return n;
}
function makeDoc(win) {
  const doc = {
    defaultView: win || {},
    createElement: t => makeNode(t, doc),
    createElementNS: (ns, t) => makeNode(t, doc)
  };
  return doc;
}
function load(files, globals) {
  const win = Object.assign({}, globals || {});
  win.window = win;
  vm.createContext(win);
  files.forEach(f => vm.runInContext(read(f), win, { filename: f }));
  return win;
}
function sandbox() {
  const win = load(["dashboard-compact-composer.js"]);
  return win.WsCompactComposer;
}
function find(node, cls) {
  if (node.className.split(/\s+/).includes(cls)) return node;
  for (const c of node.children) { const f = find(c, cls); if (f) return f; }
  return null;
}
function build(extra) {
  const cc = sandbox();
  const frames = [];
  const doc = makeDoc({});
  const inst = cc.create(doc, Object.assign({
    measure: (t) => String(t).length * 7, raf: fn => frames.push(fn),
    toolbar: { mic: true, harness: true, model: true, effort: true, ctx: true, stop: true, agents: true, pop: true }
  }, extra || {}));
  const flush = () => { const f = frames.splice(0); f.forEach(fn => fn()); };
  return { cc, inst, doc, frames, flush };
}

test("idle composer: the badge rail is hidden and costs 0px", () => {
  const { inst } = build();
  assert.equal(inst.badges.hidden, true);
  assert.equal(inst.subBtn.hidden, true);
  inst.setSubagents(2, 0);
  assert.equal(inst.badges.hidden, false);
  assert.equal(inst.subLabel.textContent, "2");
  inst.setSubagents(2, 3);
  assert.equal(inst.subLabel.textContent, "2(+3)");
  inst.setSubagents(0, 0);
  assert.equal(inst.badges.hidden, true, "idle collapses the rail again");
  inst.setRunning(true);
  assert.equal(inst.badges.hidden, false, "the stop badge alone shows the rail");
  inst.setRunning(false);
  assert.equal(inst.badges.hidden, true);
});

test("badge rail straddles the card top edge out of flow", () => {
  const css = read("dashboard-compact-composer.css");
  const m = /\.ccomp \.cbadges[^{]*\{([^}]*)\}/.exec(css);
  assert.ok(m, "a .ccomp .cbadges rule exists");
  assert.match(m[1], /position:\s*absolute/);
  assert.match(m[1], /translateY\(-50%\)/);
  assert.match(css, /\.cbadges\[hidden\]\s*\{[^}]*display:\s*none/);
});

test("pure helpers: tier, progressive effort, harness code, ring, clamp", () => {
  const cc = sandbox();
  assert.equal(cc.compactTier(420), "wide");
  assert.equal(cc.compactTier(360), "medium");
  assert.equal(cc.compactTier(320), "narrow");
  assert.equal(cc.effortLabel("xhigh", "wide"), "xhigh");
  assert.equal(cc.effortLabel("xhigh", "medium"), "xh");
  assert.equal(cc.effortLabel("xhigh", "narrow"), "XH");
  assert.equal(cc.effortLabel("high", "narrow"), "H");
  assert.equal(cc.effortLabel("", "narrow"), "");
  assert.equal(cc.harnessCode("claude"), "Cl");
  const r = cc.ringState(50);
  assert.equal(r.tone, "ok");
  assert.ok(Math.abs(r.offset - cc.RING_CIRCUMFERENCE / 2) < 1e-6);
  assert.equal(cc.ringState(65).tone, "warn");
  assert.equal(cc.ringState(91).tone, "fail");
  assert.equal(cc.ringState(null).tone, "unknown");
  eq(cc.clampSize(100, 100, { width: 1280, height: 800 }), { width: 320, height: 360 });
  eq(cc.clampSize(9999, 9999, { width: 1920, height: 1200 }), { width: 560, height: 680 });
  eq(cc.clampSize(9999, 9999, { width: 500, height: 500 }), { width: 476, height: 476 });
});

test("model name keeps its suffix with a leading ellipsis (LTR)", () => {
  const { inst, flush } = build();
  inst.el.clientWidth = 420;
  Object.defineProperty(inst.nameEl, "scrollWidth", { get() { return this.textContent.length * 7; } });
  Object.defineProperty(inst.nameEl, "clientWidth", { get() { return 100; } });
  const model = "claude-sonnet-4-6-experimental-long";
  inst.setSelection({ harness: "claude", model, effort: "xhigh" });
  flush();
  const shown = inst.nameEl.textContent;
  assert.equal(shown[0], "…");
  assert.ok(model.endsWith(shown.slice(1)), "the tail of the name survives");
  assert.ok(shown.length * 7 <= 100);
  assert.ok(shown.length > 3, "as much as fits is kept");
  assert.equal(inst.nameEl.getAttribute("dir"), "ltr");
  // a short name is shown whole
  inst.setSelection({ harness: "claude", model: "opus", effort: "xhigh" });
  flush();
  assert.equal(inst.nameEl.textContent, "opus");
});

test("effort word shortens as the card narrows", () => {
  const { inst, flush } = build();
  inst.setSelection({ harness: "codex", model: "gpt-5", effort: "xhigh" });
  [[420, "xhigh", "wide"], [360, "xh", "medium"], [330, "XH", "narrow"]].forEach(([w, text, tier]) => {
    inst.el.clientWidth = w;
    inst.schedule();
    flush();
    assert.equal(inst.effortEl.textContent, text, "width " + w);
    assert.equal(inst.el.dataset.tier, tier);
  });
});

test("selection patches write nothing when unchanged and schedule one frame", () => {
  const { inst, frames } = build();
  inst.el.clientWidth = 420;
  inst.setSelection({ harness: "claude", model: "opus", effort: "high" });
  inst.setSelection({ harness: "claude", model: "opus", effort: "high" });
  inst.setSelection({ harness: "claude", model: "opus", effort: "high" });
  assert.equal(frames.length, 1, "refits coalesce into one rAF");
  assert.equal(inst.harnessBtn.hidden, false);
  assert.equal(inst.harnessBtn.attrs["aria-label"], "Harness: claude");
});

test("context ring shows tone and percentage, hidden until data", () => {
  const { inst, cc } = build();
  assert.equal(inst.ctxBtn.hidden, true);
  inst.setContext(72, "144k / 200k");
  assert.equal(inst.ctxBtn.hidden, false);
  assert.equal(inst.ctxBtn.dataset.tone, "warn");
  assert.equal(inst.pctEl.textContent, "72%");
  assert.match(inst.ctxBtn.title, /Context 72%/);
  const off = Number(inst.arc.attrs["stroke-dashoffset"]);
  assert.ok(Math.abs(off - cc.ringState(72).offset) < 0.01);
  inst.setContext(null);
  assert.equal(inst.ctxBtn.dataset.tone, "unknown");
  assert.equal(inst.pctEl.textContent, "?");
});

test("controls: send/mic/picker callbacks and mic state", () => {
  const calls = [];
  const { inst } = build({
    onSend: () => calls.push("send"), onMic: () => calls.push("mic"), onPick: k => calls.push("pick:" + k)
  });
  inst.setSelection({ harness: "claude", model: "opus", effort: "high" });
  inst.sendBtn.fire("click");
  inst.micBtn.fire("click");
  inst.harnessBtn.fire("click");
  inst.modelBtn.fire("click");
  eq(calls, ["send", "mic", "pick:harness", "pick:model"]);
  assert.equal(inst.micBtn.hidden, true, "mic stays hidden until the host says voice works");
  inst.setMicAvailable(true);
  assert.equal(inst.micBtn.hidden, false);
  inst.setMicLive(true);
  assert.equal(inst.micBtn.attrs["aria-pressed"], "true");
  inst.setPickerOpen(true);
  assert.equal(inst.pop.hidden, false);
  assert.equal(inst.modelBtn.attrs["aria-expanded"], "true");
  inst.setPickerOpen(false);
  assert.equal(inst.pop.hidden, true);
  inst.setSendDisabled(true);
  assert.equal(inst.sendBtn.disabled, true);
});

test("hierarchy overlay shows [Ag] and +N only while subagents run", () => {
  const { inst } = build();
  assert.equal(inst.agBox.hidden, true);
  inst.setSelection({ harness: "agy", model: "m", effort: "" });
  inst.setAgents({ harness: "agy", count: 5, rows: [{ name: "w1", state: "tool", depth: 0 }, { name: "w2", state: "idle", depth: 1 }] });
  assert.equal(inst.agBox.hidden, false);
  assert.equal(inst.agEmblem.textContent, "Ag");
  assert.equal(inst.agCount.textContent, "+5");
  assert.equal(inst.agPop.children.length, 2);
  inst.setAgents({ harness: "agy", count: 0 });
  assert.equal(inst.agBox.hidden, true);
});

test("destroy detaches without throwing", () => {
  const { inst, doc } = build();
  const host = doc.createElement("div");
  host.append(inst.el);
  inst.destroy();
  assert.equal(host.children.length, 0);
  inst.schedule();
});

// --- resize -----------------------------------------------------------------
function resizeRig(viewport, stored) {
  const store = {};
  if (stored) store["ws.companion.messenger.size"] = JSON.stringify(stored);
  const writes = [];
  const storage = {
    getItem: k => (k in store ? store[k] : null),
    setItem: (k, v) => { store[k] = v; writes.push(v); }
  };
  const frames = [];
  const win = { innerWidth: viewport.width, innerHeight: viewport.height, localStorage: storage };
  const globals = { wsT: undefined };
  const g = load(["dashboard-compact-composer.js", "dashboard-companion-messenger-resize.js"], globals);
  const doc = makeDoc(win);
  const popup = makeNode("section", doc);
  const sizes = [];
  const api = g.WsCompanionMessengerResize.attach(popup, {
    doc, storage, raf: fn => frames.push(fn), getSide: () => "left", onResize: s => sizes.push(Object.assign({}, s))
  });
  const grip = e => popup.children.find(c => c.dataset.edge === e);
  const flush = () => frames.splice(0).forEach(f => f());
  return { api, popup, sizes, writes, frames, grip, flush };
}

test("resize: grips on top edge, outer side and corner", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  eq(r.popup.children.map(c => c.dataset.edge).sort(), ["corner", "side", "top"]);
  eq(r.api.size(), { width: 360, height: 540 });
});

test("resize: a drag is rAF-coalesced, clamped, and persists once on pointerup", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  for (let i = 1; i <= 50; i++) g.fire("pointermove", { clientX: i * 10, clientY: -i * 10 });
  assert.equal(r.frames.length, 1, "fifty pointer moves queue one frame");
  assert.equal(r.writes.length, 0, "no disk write while dragging");
  r.flush();
  eq(r.api.size(), { width: 560, height: 680 }, "clamped at the maximum");
  g.fire("pointermove", { clientX: -5000, clientY: 5000 });
  r.flush();
  eq(r.api.size(), { width: 320, height: 360 }, "clamped at the minimum");
  assert.equal(r.writes.length, 0);
  g.fire("pointerup", { clientX: -5000, clientY: 5000 });
  assert.equal(r.writes.length, 1, "one write on drag end");
  eq(JSON.parse(r.writes[0]), { width: 320, height: 360 });
});

test("resize: the top edge changes height only, the side width only", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const top = r.grip("top"), side = r.grip("side");
  top.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  top.fire("pointermove", { clientX: 200, clientY: -60 });
  r.flush();
  eq(r.api.size(), { width: 360, height: 600 });
  top.fire("pointerup", {});
  side.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 2 });
  side.fire("pointermove", { clientX: 40, clientY: 300 });
  r.flush();
  eq(r.api.size(), { width: 400, height: 600 });
  side.fire("pointerup", {});
});

test("resize: stays inside a small viewport and restores the stored size", () => {
  const small = resizeRig({ width: 400, height: 500 }, { width: 560, height: 680 });
  eq(small.api.size(), { width: 376, height: 476 });
  const big = resizeRig({ width: 1600, height: 1000 }, { width: 500, height: 620 });
  eq(big.api.size(), { width: 500, height: 620 });
  const junk = resizeRig({ width: 1600, height: 1000 }, { width: "x", height: -1 });
  eq(junk.api.size(), { width: 360, height: 540 });
});

test("resize: keyboard steps persist per step and the right-hand caret flips the side", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  r.grip("corner").fire("keydown", { key: "ArrowRight" });
  eq(r.api.size(), { width: 376, height: 540 });
  r.grip("corner").fire("keydown", { key: "ArrowUp" });
  eq(r.api.size(), { width: 376, height: 556 });
  assert.equal(r.writes.length, 2);
});

// --- integration (source level: the one component serves both hosts) -------------
test("tracker support chat and messenger both build the shared composer", () => {
  const tracker = read("dashboard-tracker-support.js");
  const messenger = read("dashboard-companion-messenger.js");
  assert.match(tracker, /window\.WsCompactComposer\.create\(doc, \{/);
  assert.match(tracker, /rootClass: "supcomp"/);
  assert.match(tracker, /c\.cc\.setSelection\(/);
  assert.match(messenger, /global\.WsCompactComposer\.create\(doc, \{/);
  assert.match(messenger, /WsCompanionMessengerResize\?\.attach\(popup/);
  assert.match(messenger, /resizer\?\.size\(\)/);
  // no second copy of the markup: the tracker no longer builds the composer by hand
  assert.ok(!/class="composer supcomp"/.test(tracker));
  assert.ok(!/supchip/.test(tracker));
});

test("the assembled pages carry the shared module for the dashboard and the companion", () => {
  const pages = fs.readFileSync(path.join(__dirname, "pages.go"), "utf8");
  assert.match(pages, /"dashboard-compact-composer\.js"/);
  assert.match(pages, /"dashboard-compact-composer\.css"/);
  assert.match(pages, /"dashboard-companion-messenger-resize\.js"/);
});

// --- locales -----------------------------------------------------------------
const LOCALES = ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"];
const KEYS = ["js.cc.harness", "js.cc.model", "js.cc.ctx", "js.cc.ctx.unknown", "js.cc.resize.w", "js.cc.resize.h", "js.cc.resize.corner"];
const holes = s => (s.match(/\{\d+\}/g) || []).sort().join(",");

test("every new string exists in all 11 locales with matching placeholders", () => {
  const tables = {};
  LOCALES.forEach(l => { tables[l] = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "wsi18n", "tables", l + ".json"), "utf8")); });
  KEYS.forEach(k => {
    assert.ok(tables.en[k], "en has " + k);
    LOCALES.forEach(l => {
      const v = tables[l][k];
      assert.equal(typeof v, "string", l + " has " + k);
      assert.ok(v.trim() && v !== k, l + " " + k + " is real text");
      assert.equal(holes(v), holes(tables.en[k]), l + " " + k + " placeholders");
    });
  });
  const lit = [read("dashboard-compact-composer.js"), read("dashboard-companion-messenger-resize.js")].join("\n");
  KEYS.forEach(k => assert.ok(lit.includes('"' + k + '"'), k + " is used as a literal key"));
});

// --- the 40 KiB cap ------------------------------------------------------------
test("every source file this feature touches stays under 40960 bytes", () => {
  ["dashboard-compact-composer.js", "dashboard-compact-composer.css", "dashboard-companion-messenger-resize.js",
    "dashboard-companion-messenger.js", "dashboard-companion-messenger.css", "dashboard-tracker.js",
    "dashboard-tracker-palette.js", "dashboard-tracker-support.js", "dashboard-menus.css", "dashboard-compact.css",
    "dashboard-voice-field.js", "dashboard-selection.js", "dashboard-lifecycle.js"].forEach(f => {
    assert.ok(fs.statSync(path.join(ASSETS, f)).size < 40960, f);
  });
});
