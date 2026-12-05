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
    get nextSibling() { const p = this.parentNode; return p ? p.children[p.children.indexOf(this) + 1] || null : null; },
    insertBefore(k, ref) {
      if (k.parentNode) k.parentNode.removeChild(k);
      k.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(k); else this.children.splice(i, 0, k);
      return k;
    },
    querySelector(sel) { return queryAll(this, sel)[0] || null; },
    setPointerCapture(id) { this.captured = id; },
    hasPointerCapture(id) { return this.captured === id; },
    releasePointerCapture(id) { this.released = (this.released || []).concat(id); this.captured = null; }
  };
  n.classList = {
    contains: c => n.className.split(/\s+/).includes(c),
    add: (...cs) => { cs.forEach(c => { if (!n.classList.contains(c)) n.className = (n.className + " " + c).trim(); }); },
    remove: (...cs) => { n.className = n.className.split(/\s+/).filter(c => c && !cs.includes(c)).join(" "); },
    toggle: (c, on) => { const want = on === undefined ? !n.classList.contains(c) : !!on; want ? n.classList.add(c) : n.classList.remove(c); return want; }
  };
  return n;
}
// tiny selector engine: comma lists, descendant combinators, tag/#id/.class/[attr(="v")]
function compound(src) {
  const c = { tag: null, id: null, cls: [], attrs: [] };
  src.replace(/^[a-z][\w-]*|#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/gi, (m, id, cls, an, av) => {
    if (id) c.id = id; else if (cls) c.cls.push(cls); else if (an) c.attrs.push([an, av]); else c.tag = m.toUpperCase();
    return "";
  });
  return c;
}
function matchOne(n, c) {
  if (c.tag && n.tagName !== c.tag) return false;
  if (c.id && n.attrs.id !== c.id) return false;
  if (!c.cls.every(k => n.classList.contains(k))) return false;
  return c.attrs.every(([k, v]) => k in n.attrs && (v === undefined || n.attrs[k] === v));
}
function matchSel(n, parts) {
  if (!matchOne(n, parts[parts.length - 1])) return false;
  let i = parts.length - 2;
  for (let a = n.parentNode; a && i >= 0; a = a.parentNode) if (matchOne(a, parts[i])) i--;
  return i < 0;
}
function queryAll(root, sel) {
  const lists = sel.split(",").map(x => x.trim().split(/\s+/).map(compound)), out = [];
  (function walk(n) { n.children.forEach(k => { if (lists.some(l => matchSel(k, l))) out.push(k); walk(k); }); })(root);
  return out;
}
function emitter(o) {
  o.listeners = {};
  o.addEventListener = (t, f) => { (o.listeners[t] = o.listeners[t] || []).push(f); };
  o.removeEventListener = (t, f) => { o.listeners[t] = (o.listeners[t] || []).filter(x => x !== f); };
  o.fire = (t, ev) => (o.listeners[t] || []).slice().forEach(f => f(Object.assign({ preventDefault() {} }, ev)));
  return o;
}
function makeDoc(win) {
  const doc = emitter({
    defaultView: win || {},
    createElement: t => makeNode(t, doc),
    createElementNS: (ns, t) => makeNode(t, doc)
  });
  doc.body = makeNode("body", doc);
  doc.getElementById = id => queryAll(doc.body, "#" + id)[0] || null;
  doc.querySelector = sel => queryAll(doc.body, sel)[0] || null;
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

test("pure helpers: tier, progressive effort, harness code, ring", () => {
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
    setItem: (k, v) => { store[k] = v; writes.push(v); },
    removeItem: k => { delete store[k]; }
  };
  const frames = [];
  const win = emitter({ innerWidth: viewport.width, innerHeight: viewport.height, localStorage: storage });
  // a stand-in MutationObserver: mutate() reports a popup attribute change
  const observers = [];
  win.MutationObserver = function (cb) {
    const ob = { cb, live: false, observe() { ob.live = true; }, disconnect() { ob.live = false; } };
    observers.push(ob);
    return ob;
  };
  let side = "left";
  const globals = { wsT: undefined };
  const g = load(["dashboard-compact-composer.js", "dashboard-companion-messenger-resize.js"], globals);
  const doc = makeDoc(win);
  const popup = makeNode("section", doc);
  const sizes = [];
  const api = g.WsCompanionMessengerResize.attach(popup, {
    doc, storage, raf: fn => frames.push(fn), getSide: () => side, onResize: s => sizes.push(Object.assign({}, s))
  });
  const grip = e => popup.children.find(c => c.dataset.edge === e);
  const flush = () => frames.splice(0).forEach(f => f());
  const mutate = () => observers.filter(o => o.live).forEach(o => o.cb([]));
  return { api, popup, sizes, writes, store, frames, grip, flush, win, doc, observers, mutate, setSide: v => { side = v; } };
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
  eq(r.api.size(), { width: 760, height: 680 }, "clamped at the maximum (760 wide, 85% of the viewport tall)");
  g.fire("pointermove", { clientX: -5000, clientY: 5000 });
  r.flush();
  eq(r.api.size(), { width: 320, height: 340 }, "clamped at the minimum");
  assert.equal(r.writes.length, 0);
  g.fire("pointerup", { clientX: -5000, clientY: 5000 });
  assert.equal(r.writes.length, 1, "one write on drag end");
  eq(JSON.parse(r.writes[0]), { width: 320, height: 340 });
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
  eq(small.api.size(), { width: 376, height: 425 });
  const big = resizeRig({ width: 1600, height: 1000 }, { width: 500, height: 620 });
  eq(big.api.size(), { width: 500, height: 620 });
  const junk = resizeRig({ width: 1600, height: 1000 }, { width: "x", height: -1 });
  eq(junk.api.size(), { width: 360, height: 540 });
});

test("resize: keyboard steps persist per step", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  r.grip("corner").fire("keydown", { key: "ArrowRight" });
  eq(r.api.size(), { width: 376, height: 540 });
  r.grip("corner").fire("keydown", { key: "ArrowUp" });
  eq(r.api.size(), { width: 376, height: 556 });
  assert.equal(r.writes.length, 2);
});

test("resize: the right-hand caret flips the outer side (keyboard and drag)", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  r.setSide("right");
  r.grip("side").fire("keydown", { key: "ArrowRight" });
  eq(r.api.size(), { width: 344, height: 540 }, "ArrowRight narrows when the outer side is the left edge");
  r.grip("side").fire("keydown", { key: "ArrowLeft" });
  eq(r.api.size(), { width: 360, height: 540 });
  const g = r.grip("side");
  g.fire("pointerdown", { button: 0, clientX: 100, clientY: 0, pointerId: 1 });
  g.fire("pointermove", { clientX: 60, clientY: 0, pointerId: 1 });
  r.flush();
  eq(r.api.size(), { width: 400, height: 540 }, "dragging left grows");
  g.fire("pointerup", { pointerId: 1 });
  r.setSide("left");
  g.fire("pointerdown", { button: 0, clientX: 100, clientY: 0, pointerId: 2 });
  g.fire("pointermove", { clientX: 60, clientY: 0, pointerId: 2 });
  r.flush();
  eq(r.api.size(), { width: 360, height: 540 }, "dragging left shrinks on the left-side panel");
  g.fire("pointerup", { pointerId: 2 });
});

test("resize: events of another pointer are ignored", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  g.fire("pointermove", { clientX: 100, clientY: -100, pointerId: 2 });
  assert.equal(r.frames.length, 0, "a foreign move schedules nothing");
  g.fire("pointerup", { clientX: 100, clientY: -100, pointerId: 2 });
  g.fire("pointercancel", { pointerId: 2 });
  assert.ok(r.popup.classList.contains("ws-cm-resizing"), "foreign up/cancel keep the drag alive");
  g.fire("pointermove", { clientX: 100, clientY: -100, pointerId: 1 });
  r.flush();
  eq(r.api.size(), { width: 460, height: 640 });
  g.fire("pointerup", { pointerId: 1 });
  assert.ok(!r.popup.classList.contains("ws-cm-resizing"));
  assert.equal(r.writes.length, 1);
});

test("resize: pointer capture is released on up, cancel, lost capture and destroy", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 7 });
  assert.equal(g.captured, 7);
  g.fire("pointerup", { pointerId: 7 });
  eq(g.released, [7]);
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 8 });
  g.fire("pointercancel", { pointerId: 8 });
  eq(g.released, [7, 8]);
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 9 });
  r.api.destroy();
  eq(g.released, [7, 8, 9]);
  assert.ok(!r.popup.classList.contains("ws-cm-resizing"), "destroy clears the resizing class");
});

test("resize: lostpointercapture ends the drag so the class can never stick", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 3 });
  g.fire("pointermove", { clientX: 50, clientY: -50, pointerId: 3 });
  r.flush();
  assert.ok(r.popup.classList.contains("ws-cm-resizing"));
  g.fire("lostpointercapture", { pointerId: 3 });
  assert.ok(!r.popup.classList.contains("ws-cm-resizing"));
  assert.equal(r.writes.length, 0, "an aborted drag writes nothing");
  g.fire("pointermove", { clientX: 300, clientY: -300, pointerId: 3 });
  assert.equal(r.frames.length, 0, "moves after the drag ended are ignored");
});

test("resize: cancel, zero-delta and fully clamped drags write nothing", () => {
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 10, clientY: 10, pointerId: 1 });
  g.fire("pointermove", { clientX: 90, clientY: -90, pointerId: 1 });
  r.flush();
  g.fire("pointercancel", { pointerId: 1 });
  assert.equal(r.writes.length, 0, "pointercancel");
  g.fire("pointerdown", { button: 0, clientX: 10, clientY: 10, pointerId: 2 });
  g.fire("pointerup", { clientX: 10, clientY: 10, pointerId: 2 });
  assert.equal(r.writes.length, 0, "a plain click");
  const max = resizeRig({ width: 1280, height: 800 }, { width: 760, height: 680 });
  const mg = max.grip("corner");
  mg.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  mg.fire("pointermove", { clientX: 200, clientY: -200, pointerId: 1 });
  max.flush();
  mg.fire("pointerup", { clientX: 200, clientY: -200, pointerId: 1 });
  assert.equal(max.writes.length, 0, "clamped at the maximum: nothing changed");
  eq(max.sizes, []);
});

test("resize: refit re-clamps after the viewport shrinks, without persisting", () => {
  const r = resizeRig({ width: 1280, height: 800 }, { width: 560, height: 680 });
  eq(r.api.size(), { width: 560, height: 680 });
  r.win.innerWidth = 400; r.win.innerHeight = 500;
  r.api.refit();
  eq(r.api.size(), { width: 376, height: 425 });
  eq(r.sizes, [{ width: 376, height: 425 }]);
  assert.equal(r.writes.length, 0);
  r.api.refit();
  assert.equal(r.sizes.length, 1, "an unchanged refit does not notify");
  r.win.innerWidth = 1280; r.win.innerHeight = 800;
  r.api.refit();
  eq(r.api.size(), { width: 560, height: 680 }, "the preferred size returns when the viewport grows back");
  assert.equal(r.writes.length, 0, "refits never write");
});

test("resize: a user resize in a small viewport becomes the new preferred size", () => {
  const r = resizeRig({ width: 700, height: 500 }, { width: 760, height: 680 });
  eq(r.api.size(), { width: 676, height: 425 });
  r.grip("side").fire("keydown", { key: "ArrowLeft" });
  eq(r.api.size(), { width: 660, height: 425 });
  eq(JSON.parse(r.writes.at(-1)), { width: 660, height: 425 }, "the stored size is the user's choice, not the old stale one");
  r.win.innerWidth = 1280; r.win.innerHeight = 800;
  r.api.refit();
  eq(r.api.size(), { width: 660, height: 425 });
});

test("resize: a drag never leaves ws-cm-resizing behind (blur, Escape, pointer end elsewhere, closing)", () => {
  const start = () => {
    const r = resizeRig({ width: 1280, height: 800 });
    const g = r.grip("corner");
    g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
    g.fire("pointermove", { clientX: 40, clientY: -40, pointerId: 1 });
    r.flush();
    assert.ok(r.popup.classList.contains("ws-cm-resizing"));
    return r;
  };
  const clear = r => assert.ok(!r.popup.classList.contains("ws-cm-resizing") && !(r.doc.listeners.pointerup || []).length && !(r.win.listeners.blur || []).length, "class and temporary listeners are gone");
  let r = start();
  r.win.fire("blur", {});
  clear(r);
  assert.equal(r.writes.length, 0, "blur aborts without writing");
  r = start();
  r.doc.fire("keydown", { key: "Escape" });
  clear(r);
  r = start();
  r.doc.fire("pointerup", { pointerId: 1 });
  clear(r);
  assert.equal(r.writes.length, 1, "a pointerup that missed the grip still commits");
  r = start();
  r.doc.fire("pointercancel", { pointerId: 1 });
  clear(r);
  r = start();
  r.popup.classList.add("is-closed");
  r.mutate();
  clear(r);
  assert.ok(r.observers.every(o => !o.live), "the observer is disconnected");
  r = start();
  r.popup.hidden = true;
  r.mutate();
  clear(r);
  r = start();
  r.mutate();
  assert.ok(r.popup.classList.contains("ws-cm-resizing"), "an unrelated attribute change keeps the drag");
  r.api.destroy();
  clear(r);
});

test("resize: phone-width viewports (<= 640px) show a fixed sheet: no drag, steps or reset", () => {
  const r = resizeRig({ width: 640, height: 800 }, { width: 500, height: 600 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  assert.ok(!r.popup.classList.contains("ws-cm-resizing"));
  g.fire("keydown", { key: "ArrowRight" });
  g.fire("keydown", { key: "Home" });
  g.fire("dblclick", {});
  eq(r.api.size(), { width: 500, height: 600 });
  assert.equal(r.writes.length, 0);
  assert.equal(r.store["ws.companion.messenger.size"], JSON.stringify({ width: 500, height: 600 }));
  r.win.innerWidth = 641;
  g.fire("keydown", { key: "ArrowRight" });
  eq(r.api.size(), { width: 516, height: 600 }, "resizing works again just above the sheet breakpoint");
});

test("resize: the focus-visible grip tints the ink, never a background (no solid corner square)", () => {
  const css = ["dashboard-companion-messenger.css", "dashboard-companion-messenger-cards.css"].map(read).join("\n");
  assert.match(css, /\.ws-cm-grip:focus-visible\s*\{\s*--ws-cm-grip-ink:\s*var\(--wb-primary\)/);
  assert.doesNotMatch(css, /\.ws-cm-grip:focus-visible::after\s*\{[^}]*background/);
  assert.match(css, /\[data-edge="corner"\]::after\s*\{[^}]*background:\s*none;[^}]*box-shadow:\s*inset -2px 2px 0 var\(--ws-cm-grip-ink\)/);
  assert.match(css, /\[data-edge="corner"\]\s*\{[^}]*width:\s*12px;[^}]*height:\s*12px/, "the corner hit box stays clear of the header's close button");
});

test("resize: <= 640px renders a full-width sheet between the top-right entry and #shell-bottom, without caret or grips", () => {
  const css = ["dashboard-companion-messenger.css", "dashboard-companion-messenger-cards.css"].map(read).join("\n");
  const m = css.match(/@media \(max-width: 640px\)\s*\{([\s\S]*?)\n\}\n/);
  assert.ok(m, "a 640px sheet media block exists");
  assert.match(m[1], /\.ws-cm-popup\s*\{[^}]*left:\s*12px !important;[^}]*right:\s*12px !important;[^}]*top:\s*calc\(var\(--toph, 36px\)[^;]*\+ 60px[^;]*!important;[^}]*bottom:\s*calc\(38px \+ env\(safe-area-inset-bottom\)\) !important;[^}]*width:\s*auto !important;[^}]*height:\s*auto !important/);
  assert.match(m[1], /\.ws-cm-caret,\s*\.ws-cm-grip\s*\{\s*display:\s*none/);
});

test("resize: limits are 320..760 wide and 340..85% of the viewport tall", () => {
  const wide = resizeRig({ width: 1920, height: 1200 }, { width: 9999, height: 9999 });
  eq(wide.api.size(), { width: 760, height: 1020 });
  const tall = resizeRig({ width: 1280, height: 900 }, { width: 100, height: 100 });
  eq(tall.api.size(), { width: 320, height: 340 });
  const phone = resizeRig({ width: 390, height: 844 }, { width: 9999, height: 9999 });
  eq(phone.api.size(), { width: 366, height: 717 }, "vw-24 wide, 85vh tall");
});

test("resize: a double click (or Home) resets the grip's axis and forgets a default size", () => {
  const r = resizeRig({ width: 1280, height: 800 }, { width: 600, height: 620 });
  r.grip("top").fire("dblclick", {});
  eq(r.api.size(), { width: 600, height: 540 }, "the top grip resets the height only");
  assert.equal(JSON.parse(r.writes.at(-1)).height, 540);
  r.grip("side").fire("dblclick", {});
  eq(r.api.size(), { width: 360, height: 540 }, "the side grip resets the width only");
  assert.equal(r.store["ws.companion.messenger.size"], undefined, "the default size is not kept in storage");
  r.grip("corner").fire("keydown", { key: "ArrowUp" });
  r.grip("corner").fire("keydown", { key: "ArrowRight" });
  eq(r.api.size(), { width: 376, height: 556 });
  r.grip("corner").fire("dblclick", {});
  eq(r.api.size(), { width: 360, height: 540 }, "the corner resets both");
  assert.equal(r.store["ws.companion.messenger.size"], undefined);
  r.grip("corner").fire("keydown", { key: "ArrowUp" });
  r.grip("corner").fire("keydown", { key: "Home" });
  eq(r.api.size(), { width: 360, height: 540 }, "Home resets from the keyboard");
});

test("resize: the Brain frame is shielded from pointer events while dragging", () => {
  const css = ["dashboard-companion-messenger.css", "dashboard-companion-messenger-cards.css"].map(read).join("\n");
  assert.match(css, /\.ws-cm-resizing \.ws-cm-frame\s*\{[^}]*pointer-events:\s*none/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{\s*\.ws-cm-grip::after/);
  assert.match(css, /\.ws-cm-grip:hover::after,[^{]*\.ws-cm-resizing \.ws-cm-grip::after\s*\{\s*opacity:\s*1/);
  const r = resizeRig({ width: 1280, height: 800 });
  const g = r.grip("corner");
  g.fire("pointerdown", { button: 0, clientX: 0, clientY: 0, pointerId: 1 });
  assert.ok(r.popup.classList.contains("ws-cm-resizing"), "the class that carries the shield is set for the whole drag");
  g.fire("pointerup", { pointerId: 1 });
  assert.ok(!r.popup.classList.contains("ws-cm-resizing"));
});

// --- the Messenger Brain frame: ring, tracker, margins -----------------------------
test("compact frame: the ctx region is a content-sized cell, never a size container", () => {
  const css = read("dashboard-compact-composer.css");
  assert.match(css, /\[data-region="ctx"\]\s*\{[^}]*container-type:\s*normal/);
  assert.match(css, /\.composer \.sb\.sb-top\s*\{[^}]*flex-wrap:\s*nowrap/);
});

test("compact frame: the tracker drawer never mounts and the jump pills cost no height", () => {
  const life = read("dashboard-lifecycle.js");
  assert.match(life, /if \(!shell && !compact\) trackerStart\(\)/);
  assert.match(read("dashboard-tracker-palette.js"), /if \(\(typeof compact !== "undefined" && compact\) \|\| !window\.WsTracker/);
  const css = read("dashboard-compact.css");
  assert.match(read("dashboard-drawer.js"), /var drawer = compact \? null : \$\("drawer"\)/);
  assert.match(read("dashboard-tracker-palette.js"), /function tkSearch\(\) \{\s*if \(typeof compact !== "undefined" && compact\) return;/);
  assert.match(css, /:root\[data-compact="1"\] \.tk,\s*:root\[data-compact="1"\] \.tk \.tk-handles\s*\{\s*display:\s*none !important/);
  assert.match(css, /\.conv-row:not\(\.mh\),[^{]*\{\s*grid-template-columns:\s*12px 14px minmax\(0, 1fr\) auto/, "trace rows use the four-cell template");
  assert.match(css, /\.msg\.user > \.d-acts\s*\{\s*right:\s*4px/);
  assert.match(css, /#convo-bottom-btn\s*\{[^}]*margin:\s*-30px 10px 0 0/);
  assert.match(css, /\.d-convo-steer-all\s*\{[^}]*margin:\s*-28px 0 0 10px/);
});

// --- adoptReal: restyle the session page's own composer -------------------------
function adoptRig(opts) {
  opts = opts || {};
  const observers = [];
  class MO {
    constructor(cb) { this.cb = cb; this.target = null; this.opts = null; this.live = true; observers.push(this); }
    observe(t, o) { this.target = t; this.opts = o; }
    disconnect() { this.live = false; }
  }
  class RO { constructor(cb) { this.cb = cb; } observe() {} disconnect() {} }
  const win = { MutationObserver: MO, ResizeObserver: RO };
  const doc = makeDoc(win);
  const el = (tag, cls, attrs) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    Object.keys(attrs || {}).forEach(k => { n.setAttribute(k, attrs[k]); if (k.startsWith("data-")) n.dataset[k.slice(5).replace(/-(\w)/g, (m, c) => c.toUpperCase())] = attrs[k]; });
    return n;
  };
  const meter = now => el("div", "sb-ctx", now === undefined ? {} : { "aria-valuenow": now });
  const region = now => { const r = el("div", "", { "data-region": "ctx" }); r.append(meter(now)); return r; };
  // A stray rail badge must not replace the session identity metadata.
  const side = el("aside", "", {}); side.append(el("span", "hb", { "data-h": "pi" }));
  const head = el("header", "", { id: "r-head" }); head.append(el("span", "tph tph-id", { "data-h": opts.harness || "claude" }));
  const composer = opts.noComposer ? null : el("div", "composer", { id: "composer" });
  let slot = null, foot = null, reg = null;
  if (composer) {
    foot = el("div", "cfoot"); slot = el("span", "cvox-slot"); foot.append(slot, el("button", "cvox"));
    reg = region(opts.now);
    composer.append(el("div", "crow"), foot, reg);
  }
  doc.body.append(side, head);
  if (composer) doc.body.append(composer);
  const cc = sandbox();
  return { cc, doc, composer, foot, slot, reg, observers, el, region, meter, pct: () => composer.querySelector(".cc-pct"), tone: () => composer.querySelector(".sb-ctx").dataset.tone };
}

test("adoptReal: no #composer is a quiet no-op", () => {
  const r = adoptRig({ noComposer: true });
  assert.equal(r.cc.adoptReal(r.doc), null);
});

test("adoptReal: restyles once, mirrors the header emblem and the ring (idempotent)", () => {
  const r = adoptRig({ now: "42" });
  const h = r.cc.adoptReal(r.doc);
  assert.ok(h && typeof h.sync === "function" && typeof h.destroy === "function");
  assert.ok(r.composer.classList.contains("ccomp-real"));
  assert.equal(r.composer.dataset.ccAdopted, "1");
  const emb = r.composer.querySelector(".cc-real-emblem");
  assert.equal(emb.dataset.h, "claude", "session identity metadata wins over a stray .hb");
  assert.equal(emb.textContent, "Cl");
  assert.equal(r.foot.children.indexOf(emb), r.foot.children.indexOf(r.slot) + 1, "emblem sits right after the voice slot");
  assert.equal(r.pct().textContent, "42%");
  assert.equal(r.tone(), "ok");
  assert.equal(r.cc.adoptReal(r.doc), null, "second adopt is refused");
  assert.equal(r.composer.querySelector(".sb-ctx").children.filter(c => c.className === "cc-pct tnum").length, 1, "one pct mirror");
});

test("adoptReal: ring state maps '' and a missing value to unknown, numbers to pct and tone", () => {
  const cases = [["", "?", "unknown"], [undefined, "?", "unknown"], ["30", "30%", "ok"], ["65", "65%", "warn"], ["92", "92%", "fail"], ["0", "0%", "ok"]];
  cases.forEach(([now, text, tone]) => {
    const r = adoptRig({ now });
    r.cc.adoptReal(r.doc);
    assert.equal(r.pct().textContent, text, JSON.stringify(now));
    assert.equal(r.tone(), tone, JSON.stringify(now));
  });
  const r = adoptRig({ now: "10" });
  const h = r.cc.adoptReal(r.doc);
  r.composer.querySelector(".sb-ctx").setAttribute("aria-valuenow", "85");
  h.sync();
  assert.equal(r.pct().textContent, "85%");
  assert.equal(r.tone(), "fail");
  const arc = r.composer.querySelector(".cc-ring-arc");
  assert.ok(Math.abs(Number(arc.attrs["stroke-dashoffset"]) - r.cc.ringState(85).offset) < 0.01);
});

test("adoptReal: observers are scoped to the ctx region, not the editor subtree", () => {
  const r = adoptRig({ now: "10" });
  r.cc.adoptReal(r.doc);
  const live = r.observers.filter(o => o.live);
  assert.ok(live.every(o => o.target !== r.composer || !o.opts.subtree), "no subtree observer on the composer");
  const regionObs = live.filter(o => o.target === r.reg);
  assert.equal(regionObs.length, 1);
  eq(regionObs[0].opts.attributeFilter, ["aria-valuenow"]);
  assert.ok(!live.some(o => o.target === r.composer.children[0]), "the input row is never observed");
});

test("adoptReal: a replaced ctx region / meter is re-observed and re-mirrored", () => {
  const r = adoptRig({ now: "10" });
  r.cc.adoptReal(r.doc);
  const oldObs = r.observers.find(o => o.live && o.target === r.reg);
  const fresh = r.region("70");
  r.composer.removeChild(r.reg);
  r.composer.append(fresh);
  r.observers.find(o => o.live && o.target === r.composer).cb();
  assert.equal(oldObs.live, false, "the observer of the dead region is disconnected");
  assert.ok(r.observers.some(o => o.live && o.target === fresh), "the new region is observed");
  assert.equal(fresh.querySelector(".cc-pct").textContent, "70%");
  assert.equal(fresh.querySelector(".sb-ctx").dataset.tone, "warn");
  // a meter swapped inside the same region
  const m2 = r.meter("95");
  fresh.removeChild(fresh.querySelector(".sb-ctx"));
  fresh.append(m2);
  r.observers.find(o => o.live && o.target === fresh).cb();
  assert.equal(m2.querySelector(".cc-pct").textContent, "95%");
});

test("adoptReal: destroy undoes every addition and the composer can be adopted again", () => {
  const r = adoptRig({ now: "55" });
  const h = r.cc.adoptReal(r.doc);
  h.destroy();
  assert.ok(!r.composer.classList.contains("ccomp-real"));
  assert.equal(r.composer.dataset.ccAdopted, undefined);
  assert.equal(r.composer.querySelector(".cc-real-emblem"), null);
  assert.equal(r.composer.querySelector(".cc-real-ring"), null);
  assert.equal(r.composer.querySelector(".cc-pct"), null);
  assert.equal(r.composer.querySelector(".sb-ctx").dataset.tone, undefined);
  assert.ok(r.observers.every(o => !o.live), "every observer disconnected");
  const h2 = r.cc.adoptReal(r.doc);
  assert.ok(h2, "re-adopt after destroy works");
  assert.equal(r.composer.querySelector(".cc-pct").textContent, "55%");
});

test("model label: no trailing ' · effort ' when the effort is empty", () => {
  const { inst } = build();
  inst.setSelection({ harness: "claude", model: "opus", effort: "" });
  assert.equal(inst.modelBtn.attrs["aria-label"], "opus");
  inst.setSelection({ harness: "claude", model: "opus", effort: "high" });
  assert.match(inst.modelBtn.attrs["aria-label"], /opus.*high/);
});

test("destroy also detaches the [Ag][+N] overlay", () => {
  const { inst, doc } = build();
  const host = doc.createElement("div");
  host.append(inst.el, inst.agBox);
  inst.destroy();
  assert.equal(host.children.length, 0);
});

// --- WsInput: voice that binds after the mount ----------------------------------
test("WsInput onVoiceReady fires synchronously when voice exists, and from flushVoice() when it loads late", () => {
  const doc = makeDoc({});
  const mkField = () => { const f = makeNode("textarea", doc); f.value = ""; f.tagName = "TEXTAREA"; return f; };
  const opts = cb => ({ voice: true, features: { markdown: false, capsules: false, mentions: false, topics: false, slash: false, autoGrow: false, listContinuation: false }, onVoiceReady: cb });
  const win = {};
  win.window = win; win.document = doc;
  vm.createContext(win);
  vm.runInContext(read("ws-input.js"), win, { filename: "ws-input.js" });
  const calls = [];
  // late: no WsVoiceInput yet; the mic stays hidden until flushVoice
  const late = win.WsInput.attach(mkField(), opts((v, api) => calls.push(["late", v.id, api.voice === v])));
  assert.equal(late.voice, null);
  eq(calls, []);
  win.WsVoiceInput = { attachField: () => ({ id: "v1", onLive() {}, destroy() {} }) };
  win.WsInput.flushVoice();
  eq(calls, [["late", "v1", true]]);
  // early: voice already available at attach
  win.WsInput.attach(mkField(), opts(v => calls.push(["early", v.id])));
  eq(calls[1], ["early", "v1"]);
  // the composer's mic button follows it
  const { inst } = build();
  assert.equal(inst.micBtn.hidden, true);
  inst.setMicAvailable(true);
  assert.equal(inst.micBtn.hidden, false);
  // a destroyed instance is not revived by a later flush
  win.WsVoiceInput = undefined;
  const gone = win.WsInput.attach(mkField(), opts(() => calls.push(["gone"])));
  gone.destroy();
  win.WsVoiceInput = { attachField: () => ({ id: "v2", onLive() {}, destroy() {} }) };
  win.WsInput.flushVoice();
  assert.ok(!calls.some(c => c[0] === "gone"));
});

// --- integration (source level: the one component serves both hosts) -------------
test("tracker builds the shared composer and messenger retains popup resizing", () => {
  const tracker = read("dashboard-tracker-support.js");
  const messenger = ["dashboard-companion-messenger.js", "dashboard-companion-messenger-control.js"].map(read).join("\n");
  assert.match(tracker, /window\.WsCompactComposer\.create\(doc, \{/);
  assert.match(tracker, /rootClass: "supcomp"/);
  assert.match(tracker, /c\.cc\.setSelection\(/);
  assert.doesNotMatch(messenger, /WsCompactComposer\.create/);
  assert.match(messenger, /WsCompanionMessengerResize\?\.attach\(S\.popup/);
  assert.match(messenger, /resizer\?\.size\(\)/);
  assert.match(messenger, /resizer\?\.refit\?\.\(\)/, "viewport resize refits the panel");

  assert.match(tracker, /onVoiceReady/);
  assert.match(tracker, /agents: false/, "no dead [Ag][+N] pill beside the sbadge");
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
    "dashboard-companion-messenger.js", "dashboard-companion-messenger-control.js", "dashboard-companion-messenger.css",
    "dashboard-companion-messenger-cards.css", "dashboard-companion-messenger-preview.css", "dashboard-companion-messenger-themes.css", "dashboard-tracker.js",
    "dashboard-tracker-palette.js", "dashboard-tracker-support.js", "dashboard-menus.css", "dashboard-compact.css",
    "dashboard-compact-themes.css", "dashboard-compact-delivery.css", "dashboard-voice-field.js", "dashboard-selection.js", "dashboard-lifecycle.js"].forEach(f => {
    assert.ok(fs.statSync(path.join(ASSETS, f)).size < 40960, f);
  });
});


test("compact Send shares hold, exit cancellation, keyboard and fallback behavior", () => {
  let now = 0, next = 0;
  const timers = new Map();
  const win = load(["dashboard-compact-composer.js"], {
    setTimeout(fn, ms) { const id = ++next; timers.set(id, { fn, due: now + ms }); return id; },
    clearTimeout(id) { timers.delete(id); }
  });
  const doc = makeDoc({});
  let sends = 0, followUps = 0, steers = 0;
  const inst = win.WsCompactComposer.create(doc, {
    raf() {}, onSend() { sends++; }, onFollowUp() { followUps++; }, onSteer() { steers++; }
  });
  const button = inst.sendBtn;
  button.getBoundingClientRect = () => ({ left: 10, top: 10, right: 110, bottom: 50 });
  function advance(ms) {
    now += ms;
    for (const [id, timer] of [...timers]) if (timer.due <= now) { timers.delete(id); timer.fn(); }
  }
  const down = () => button.fire("pointerdown", { button: 0, isPrimary: true, pointerId: 1 });
  const up = () => doc.fire("pointerup", { pointerId: 1, clientX: 50, clientY: 30 });
  inst.setRunning(true);
  assert.match(button.title, /hold 0.75s/);
  down(); advance(749); up();
  assert.equal(followUps, 1);
  down(); advance(750); up();
  assert.equal(steers, 1);
  for (const type of ["pointermove", "pointerleave"]) {
    down();
    if (type === "pointermove") doc.fire(type, { pointerId: 1, clientX: 500, clientY: 500 });
    else button.fire(type);
    assert.equal(button.classList.contains("ws-csend-hold-active"), false);
    advance(800); up();
  }
  assert.equal(steers, 1);
  button.fire("click", { detail: 0, pointerType: "" });
  assert.equal(followUps, 2, "keyboard activation stays Follow-up");
  inst.setRunning(false);
  button.fire("click", { detail: 0, pointerType: "" });
  assert.equal(sends, 1);
  inst.setRunning(true); down(); inst.destroy();
  assert.equal((doc.listeners.pointermove || []).length, 0);
  advance(1000); up();
  assert.equal(steers, 1);

  const fallback = win.WsCompactComposer.create(doc, { raf() {}, onSend() { sends++; } });
  fallback.setRunning(true);
  fallback.sendBtn.getBoundingClientRect = () => ({ left: 10, top: 10, right: 110, bottom: 50 });
  fallback.sendBtn.fire("pointerdown", { button: 0, isPrimary: true, pointerId: 2 });
  assert.equal(fallback.sendBtn.classList.contains("ws-csend-hold-active"), true);
  advance(750);
  assert.equal(fallback.sendBtn.classList.contains("ws-csend-hold-armed"), true);
  doc.fire("pointerup", { pointerId: 2, clientX: 50, clientY: 30 });
  assert.equal(sends, 2, "host without steer keeps its ordinary send after an armed hold");
  fallback.setRunning(false);
  fallback.sendBtn.fire("pointerdown", { button: 0, isPrimary: true, pointerId: 3 });
  assert.equal(fallback.sendBtn.classList.contains("ws-csend-hold-active"), true);
  advance(750);
  assert.equal(fallback.sendBtn.classList.contains("ws-csend-hold-armed"), true);
  doc.fire("pointerup", { pointerId: 3, clientX: 50, clientY: 30 });
  assert.equal(sends, 3, "idle armed hold falls back to ordinary send");
  fallback.destroy();
});

test("compact iframe adopts presentation while retaining the real Send controller", () => {
  const win = load(["dashboard-compact-composer.js"]);
  const doc = makeDoc({});
  const composer = makeNode("div", doc);
  composer.setAttribute("id", "composer");
  const send = makeNode("button", doc);
  send.setAttribute("id", "csend");
  send.disabled = false;
  let clicks = 0;
  send.addEventListener("click", () => clicks++);
  composer.append(send); doc.body.append(composer);
  const adopted = win.WsCompactComposer.adoptReal(doc);
  assert.equal(send.disabled, false);
  send.fire("click");
  assert.equal(clicks, 1);
  assert.equal((send.listeners.pointerdown || []).length, 0, "adoption adds no competing gesture");
  assert.match(read("dashboard-composer-keyboard.js"), /WsCompactComposer.attachSendHold\(csend/);
  assert.match(read("dashboard-composer-keyboard.js"), /isBusy: function \(\) \{ return typeof leadWorking/);
  adopted.destroy();
});
