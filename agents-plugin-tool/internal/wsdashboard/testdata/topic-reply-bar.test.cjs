// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/topic-reply-bar.test.cjs
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const { readAssetSource } = require("./asset-source.cjs");

const BPC_SRC = readAssetSource("wswhiteboard", "board-popup-composer.js");
const TREPLY_SRC = fs.readFileSync(
  path.join(__dirname, "..", "..", "wswhiteboard", "assets", "topic-reply-bar.js"),
  "utf8"
);
const REFS_SRC = fs.readFileSync(
  path.join(__dirname, "..", "assets", "dashboard-composer-references.js"),
  "utf8"
);

function matchesSimple(el, selector) {
  if (!el || el.nodeType !== 1) return false;
  const parts = selector.split(",").map((s) => s.trim()).filter(Boolean);
  if (parts.length > 1) return parts.some((p) => matchesSimple(el, p));
  let sel = parts[0];
  let notHidden = false;
  if (sel.includes(":not([hidden])")) {
    notHidden = true;
    sel = sel.replace(/:not\(\[hidden\]\)/g, "");
  }
  if (notHidden && el.hidden) return false;
  const attrRe = /\[([^\]=]+)(?:="([^"]*)")?\]/g;
  const attrs = [];
  sel = sel.replace(attrRe, (_, k, v) => {
    attrs.push([k, v]);
    return "";
  });
  const classParts = sel.split(".");
  const tag = classParts[0] ? classParts[0].toUpperCase() : "";
  const classes = classParts.slice(1).filter(Boolean);
  if (tag && el.tagName !== tag) return false;
  for (const cls of classes) {
    if (!el.classList.contains(cls)) return false;
  }
  for (const [k, v] of attrs) {
    if (!el.hasAttribute(k)) return false;
    if (v !== undefined && el.getAttribute(k) !== v) return false;
  }
  return true;
}

function createFakeDom() {
  class EventTargetNode {
    constructor() {
      this._listeners = new Map();
    }
    addEventListener(type, fn, opts) {
      const cap = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
      if (!this._listeners.has(type)) this._listeners.set(type, []);
      this._listeners.get(type).push({ fn, cap });
    }
    removeEventListener(type, fn, opts) {
      const cap = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
      const list = this._listeners.get(type);
      if (!list) return;
      this._listeners.set(type, list.filter((it) => it.fn !== fn || it.cap !== cap));
    }
    dispatchEvent(ev) {
      const event = ev || {};
      if (!event.target) event.target = this;
      event.defaultPrevented = !!event.defaultPrevented;
      event.preventDefault = () => { event.defaultPrevented = true; };
      let stopped = false;
      event.stopPropagation = () => { stopped = true; };
      const chain = [];
      let cur = this;
      while (cur) {
        chain.push(cur);
        cur = cur.parentNode || (cur !== doc && cur !== win ? doc : null);
      }
      // capture phase
      for (let i = chain.length - 1; i >= 0 && !stopped; i--) {
        const node = chain[i];
        event.currentTarget = node;
        const list = (node._listeners.get(event.type) || []).slice();
        for (const it of list) {
          if (it.cap) it.fn.call(node, event);
          if (stopped) break;
        }
      }
      // bubble phase
      for (let i = 0; i < chain.length && !stopped; i++) {
        const node = chain[i];
        if (i > 0 && !event.bubbles) break;
        event.currentTarget = node;
        const list = (node._listeners.get(event.type) || []).slice();
        for (const it of list) {
          if (!it.cap) it.fn.call(node, event);
          if (stopped) break;
        }
      }
      return !event.defaultPrevented;
    }
  }

  class FakeElement extends EventTargetNode {
    constructor(tag) {
      super();
      this.nodeType = 1;
      this.tagName = String(tag).toUpperCase();
      this.parentNode = null;
      this.children = [];
      this.attrs = new Map();
      this.style = {};
      this.hidden = false;
      this.disabled = false;
      this.value = "";
      this._textContent = "";
      this.scrolledIntoView = 0;
      this.classList = {
        add: (...cs) => {
          const set = new Set((this.className || "").split(/\s+/).filter(Boolean));
          cs.forEach((c) => set.add(c));
          this.className = Array.from(set).join(" ");
        },
        remove: (...cs) => {
          const set = new Set((this.className || "").split(/\s+/).filter(Boolean));
          cs.forEach((c) => set.delete(c));
          this.className = Array.from(set).join(" ");
        },
        contains: (c) => (this.className || "").split(/\s+/).includes(c),
      };
    }
    get className() { return this.attrs.get("class") || ""; }
    set className(v) { this.attrs.set("class", String(v || "")); }
    get textContent() { return this._textContent; }
    set textContent(v) {
      this._textContent = String(v == null ? "" : v);
      if (this._textContent === "") {
        this.children.forEach((c) => { c.parentNode = null; });
        this.children = [];
      }
    }
    get isConnected() {
      let cur = this;
      while (cur) {
        if (cur === doc.documentElement || cur === doc.body) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    setAttribute(k, v) {
      if (k === "hidden") this.hidden = true;
      this.attrs.set(k, String(v));
    }
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
    hasAttribute(k) { return k === "hidden" ? this.hidden || this.attrs.has(k) : this.attrs.has(k); }
    removeAttribute(k) {
      if (k === "hidden") this.hidden = false;
      this.attrs.delete(k);
    }
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    removeChild(child) {
      const idx = this.children.indexOf(child);
      if (idx >= 0) {
        this.children.splice(idx, 1);
        child.parentNode = null;
      }
      return child;
    }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      const idx = this.children.indexOf(ref);
      if (idx < 0) return this.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.splice(idx, 0, child);
      return child;
    }
    contains(node) {
      let cur = node;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    matches(selector) { return matchesSimple(this, selector); }
    closest(selector) {
      let cur = this;
      while (cur && cur.nodeType === 1) {
        if (cur.matches(selector)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(selector) {
      const out = [];
      const walk = (parent) => {
        for (const ch of parent.children) {
          if (ch.nodeType === 1) {
            if (ch.matches(selector)) out.push(ch);
            walk(ch);
          }
        }
      };
      walk(this);
      return out;
    }
    querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
    focus() { doc.activeElement = this; }
    blur() { if (doc.activeElement === this) doc.activeElement = doc.body; }
    click() {
      this.dispatchEvent({ type: "click", bubbles: true, button: 0 });
    }
    setSelectionRange() {}
    getBoundingClientRect() { return { left: 10, top: 10, right: 110, bottom: 40, width: 100, height: 30 }; }
    getClientRects() { return [this.getBoundingClientRect()]; }
    scrollIntoView() { this.scrolledIntoView++; }
  }

  class FakeTextNode {
    constructor(text) {
      this.nodeType = 3;
      this.textContent = String(text);
      this.parentNode = null;
      this.children = [];
    }
  }

  const doc = new EventTargetNode();
  doc.documentElement = new FakeElement("html");
  doc.body = new FakeElement("body");
  doc.documentElement.appendChild(doc.body);
  doc.activeElement = doc.body;
  doc.createElement = (tag) => new FakeElement(tag);
  doc.createElementNS = (_ns, tag) => new FakeElement(tag);
  doc.createTextNode = (text) => new FakeTextNode(text);
  doc.querySelector = (s) => doc.documentElement.querySelector(s);
  doc.querySelectorAll = (s) => doc.documentElement.querySelectorAll(s);

  const timers = [];
  const win = new EventTargetNode();
  win.document = doc;
  win.innerWidth = 1200;
  win.innerHeight = 800;
  win.setTimeout = (fn) => {
    const id = timers.length + 1;
    timers.push({ id, fn, cleared: false });
    return id;
  };
  win.clearTimeout = (id) => {
    const t = timers.find((it) => it.id === id);
    if (t) t.cleared = true;
  };
  win.flushTimers = () => {
    while (timers.length) {
      const next = timers.shift();
      if (!next.cleared) next.fn();
    }
  };
  win.CustomEvent = class CustomEvent {
    constructor(type, init) {
      this.type = type;
      this.bubbles = !!(init && init.bubbles);
      this.detail = init && init.detail;
    }
  };
  win.Event = class Event {
    constructor(type, init) {
      this.type = type;
      this.bubbles = !!(init && init.bubbles);
    }
  };
  doc.defaultView = win;

  return { doc, win, FakeElement };
}

function makeTopicBar(doc, topic, label) {
  const sec = doc.createElement("section");
  sec.className = "topic";
  sec.setAttribute("data-topic", topic);

  const pen = doc.createElement("button");
  pen.className = "btn mini tnote-toggle";
  pen.setAttribute("data-bpc-trigger", "topic-note");
  pen.setAttribute("data-bpc-key", "topic:" + topic);
  pen.setAttribute("data-bpc-kind", "topic");
  sec.appendChild(pen);

  const slot = doc.createElement("div");
  slot.className = "bpc-pill-slot";
  slot.setAttribute("data-bpc-key", "topic:" + topic);
  slot.setAttribute("data-bpc-kind", "topic");
  sec.appendChild(slot);

  const bar = doc.createElement("div");
  bar.className = "wb-treply";
  bar.setAttribute("data-treply-topic", topic);
  bar.setAttribute("data-treply-label", label);
  bar.setAttribute("data-treply-open", "0");
  bar.setAttribute("data-treply-has-draft", "0");

  const row = doc.createElement("div");
  row.className = "wb-treply-bar";

  const trigger = doc.createElement("button");
  trigger.className = "wb-treply-trigger";
  trigger.setAttribute("aria-expanded", "false");
  const preview = doc.createElement("span");
  preview.className = "wb-treply-preview";
  preview.setAttribute("data-placeholder", "Reply to this topic…");
  preview.textContent = "Reply to this topic…";
  trigger.appendChild(preview);
  row.appendChild(trigger);

  const mention = doc.createElement("button");
  mention.className = "wb-treply-mention";
  mention.setAttribute("data-wb-mention-topic", topic);
  mention.setAttribute("data-wb-mention-label", label);
  mention.textContent = "@";
  row.appendChild(mention);

  bar.appendChild(row);
  sec.appendChild(bar);
  doc.body.appendChild(sec);
  return { sec, pen, slot, bar, trigger, preview, mention };
}

function bootEnv() {
  const { doc, win } = createFakeDom();
  const frames = [];
  let frameSeq = 0;
  win.requestAnimationFrame = (fn) => { const id = ++frameSeq; frames.push({ id, fn }); return id; };
  win.cancelAnimationFrame = (id) => { const i = frames.findIndex(f => f.id === id); if (i >= 0) frames.splice(i, 1); };
  win.flushFrames = () => { const pending = frames.splice(0); pending.forEach(f => f.fn()); };
  const ctx = vm.createContext({
    window: win,
    globalThis: win,
    document: doc,
    CustomEvent: win.CustomEvent,
    Event: win.Event,
    setTimeout: win.setTimeout,
    clearTimeout: win.clearTimeout,
  });
  win.window = win;
  vm.runInContext(BPC_SRC, ctx);
  vm.runInContext(TREPLY_SRC, ctx);
  return { doc, win, ctx };
}

test("lazy editor attachment & teardown, scrollIntoView, and bidirectional WsBoardNotes sync", () => {
  const { doc, win } = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");
  const beta = makeTopicBar(doc, "beta", "Beta Topic");

  let attachedCount = 0;
  let destroyedCount = 0;
  let setValueCalls = 0;
  const noteChanges = [];
  doc.addEventListener("wb:note-change", (e) => noteChanges.push(e.detail));

  win.WsTopicReply.setHooks({
    attachEditor(ta) {
      attachedCount++;
      return {
        el: ta,
        getValue: () => ta.value,
        setValue: (v) => { setValueCalls++; ta.value = v; },
        focus: () => ta.focus(),
        destroy: () => { destroyedCount++; },
      };
    },
  });
  win.WsTopicReply.bind(doc);

  // Idle bars hold zero editors/textareas.
  assert.equal(attachedCount, 0);
  assert.equal(doc.querySelectorAll("textarea").length, 0);

  // Clicking trigger expands lazily and calls scrollIntoView.
  alpha.trigger.click();
  assert.equal(attachedCount, 1);
  assert.equal(alpha.bar.getAttribute("data-treply-open"), "1");
  assert.equal(alpha.bar.scrolledIntoView, 1);
  assert.equal(win.WsTopicReply.isOpen(), true);
  assert.equal(win.WsTopicReply.activeTopic(), "alpha");

  // Typing syncs live to WsBoardNotes without caret-resetting setValue loop.
  const ta = win.WsTopicReply.getTextarea();
  const initialSetCalls = setValueCalls;
  ta.value = "First draft line";
  ta.dispatchEvent({ type: "input", bubbles: true });
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "First draft line");
  assert.equal(setValueCalls, initialSetCalls, "own input must not call setValue back");
  assert.ok(noteChanges.length >= 1 && noteChanges[noteChanges.length - 1].key === "topic:alpha");

  // External update (e.g. from ctext/bpc/store) updates active editor & beta preview.
  win.WsBoardNotes.set("topic:alpha", { kind: "topic", topic: "alpha", text: "Updated externally" });
  assert.equal(ta.value, "Updated externally");
  assert.equal(setValueCalls, initialSetCalls + 1);

  win.WsBoardNotes.set("topic:beta", { kind: "topic", topic: "beta", text: "Line one\nLine two" });
  assert.equal(beta.bar.getAttribute("data-treply-has-draft"), "1");
  assert.equal(beta.preview.textContent, "Line one Line two");

  // Discard clears WsBoardNotes and collapses + destroys editor cleanly.
  win.WsTopicReply.discard();
  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(destroyedCount, 1);
  assert.equal(win.WsBoardNotes.has("topic:alpha"), false);
  assert.equal(alpha.bar.getAttribute("data-treply-open"), "0");
  assert.equal(alpha.bar.getAttribute("data-treply-has-draft"), "0");
  assert.equal(alpha.preview.textContent, "Reply to this topic…");
  assert.equal(alpha.bar.querySelector("textarea"), null);
});

test("mutual exclusion between BoardPopupComposer and WsTopicReply preserves drafts in both directions", () => {
  const { doc, win } = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");
  win.WsTopicReply.bind(doc);

  // 1) Open bpc-pop on topic:alpha, write a draft, then click bottom bar trigger.
  const popup = win.BoardPopupComposer.shared({ document: doc, window: win });
  popup.open({
    key: "topic:alpha",
    kind: "topic",
    topic: "alpha",
    title: "Alpha Topic",
    value: "",
    onClose(state) {
      win.WsBoardNotes.set("topic:alpha", { kind: "topic", topic: "alpha", text: state.text });
    },
  });
  popup.getTextarea().value = "From top popup";
  assert.equal(popup.isOpen(), true);

  alpha.trigger.click();
  assert.equal(popup.isOpen(), false, "bpc-pop closed cleanly when bottom bar expanded");
  assert.equal(win.WsTopicReply.isOpen(), true);
  assert.equal(win.WsTopicReply.getValue(), "From top popup");

  // 2) Edit in bottom bar, then open bpc-pop -> bottom bar collapses first, preserving draft.
  const ta = win.WsTopicReply.getTextarea();
  ta.value = "Edited in bottom bar";
  ta.dispatchEvent({ type: "input", bubbles: true });

  popup.open({
    key: "topic:alpha",
    kind: "topic",
    topic: "alpha",
    title: "Alpha Topic",
    value: win.WsBoardNotes.getText("topic:alpha"),
  });
  assert.equal(win.WsTopicReply.isOpen(), false, "bottom bar collapsed when bpc-pop opened");
  assert.equal(alpha.bar.getAttribute("data-treply-has-draft"), "1");
  assert.equal(alpha.preview.textContent, "Edited in bottom bar");
  assert.equal(popup.isOpen(), true);
  assert.equal(popup.getValue(), "Edited in bottom bar");
});

test("blur-collapse guards (.wsm-pop, active voice, toolbar mousedown) and empty vs draft collapse", () => {
  const { doc, win } = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");
  let voiceState = "idle";
  let voiceCancelled = 0;
  let voiceCb = null;

  win.WsTopicReply.setHooks({
    attachVoice(_ta, _btn, cb) {
      voiceCb = cb;
      return {
        isEligible: () => true,
        getState: () => voiceState,
        cancel: () => { voiceCancelled++; voiceState = "idle"; },
        destroy: () => {},
      };
    },
  });
  win.WsTopicReply.bind(doc);

  // Expand empty bar -> focusout collapses to idle 1-row bar.
  alpha.trigger.click();
  const outside = doc.createElement("button");
  doc.body.appendChild(outside);
  outside.focus();
  alpha.bar.dispatchEvent({ type: "focusout", bubbles: true, relatedTarget: outside });
  win.flushTimers();
  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(alpha.bar.getAttribute("data-treply-has-draft"), "0");

  // Re-expand and open .wsm-pop -> focusout must NOT collapse, Escape yields to .wsm-pop.
  alpha.trigger.click();
  const wsmPop = doc.createElement("div");
  wsmPop.className = "wsm-pop";
  wsmPop.hidden = false;
  doc.body.appendChild(wsmPop);

  outside.focus();
  alpha.bar.dispatchEvent({ type: "focusout", bubbles: true, relatedTarget: outside });
  win.flushTimers();
  assert.equal(win.WsTopicReply.isOpen(), true, "stays expanded while .wsm-pop is open");

  const panel = alpha.bar.querySelector(".wb-treply-editor");
  panel.dispatchEvent({ type: "keydown", key: "Escape", bubbles: true });
  assert.equal(win.WsTopicReply.isOpen(), true, "Escape yields to open .wsm-pop");
  wsmPop.hidden = true;

  // Active voice recording guards focusout and intercepts Escape.
  voiceState = "recording";
  voiceCb.onStateChange("recording");
  outside.focus();
  alpha.bar.dispatchEvent({ type: "focusout", bubbles: true, relatedTarget: outside });
  win.flushTimers();
  assert.equal(win.WsTopicReply.isOpen(), true, "stays expanded during voice recording");

  panel.dispatchEvent({ type: "keydown", key: "Escape", bubbles: true });
  assert.equal(voiceCancelled, 1);
  assert.equal(win.WsTopicReply.isOpen(), true, "Escape cancels voice without collapsing");

  // Toolbar mousedown calls preventDefault so clicking toolbar does not steal focus.
  const foot = alpha.bar.querySelector(".wb-treply-foot");
  const mdEv = { type: "mousedown", bubbles: true };
  foot.dispatchEvent(mdEv);
  assert.equal(mdEv.defaultPrevented, true);

  // Non-empty draft: true focusout preserves draft and collapses to 1-row draft preview.
  const ta = win.WsTopicReply.getTextarea();
  ta.value = "Keep this draft\nacross blur";
  ta.dispatchEvent({ type: "input", bubbles: true });
  outside.focus();
  alpha.bar.dispatchEvent({ type: "focusout", bubbles: true, relatedTarget: outside });
  win.flushTimers();

  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "Keep this draft\nacross blur");
  assert.equal(alpha.bar.getAttribute("data-treply-has-draft"), "1");
  assert.equal(alpha.preview.textContent, "Keep this draft across blur");
});

test("persistent idle [data-bpc-exempt] preview camera button does not block blur-collapse", () => {
  const { doc, win } = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");

  // Mirror preview-region.js:44-68 persistent camera button present whenever an image/frame preview is mounted.
  const camBtn = doc.createElement("button");
  camBtn.className = "ibtn pv-cam-btn";
  camBtn.setAttribute("data-pv-camera", "");
  camBtn.setAttribute("data-bpc-exempt", "");
  camBtn.setAttribute("aria-pressed", "false");
  doc.body.appendChild(camBtn);

  const unrelated = doc.createElement("button");
  doc.body.appendChild(unrelated);

  let closeReasons = [];
  win.WsTopicReply.setHooks({
    onClose(reason) { closeReasons.push(reason); },
  });
  win.WsTopicReply.bind(doc);

  alpha.trigger.click();
  assert.equal(win.WsTopicReply.isOpen(), true);
  assert.equal(alpha.bar.getAttribute("data-treply-open"), "1");

  unrelated.focus();
  alpha.bar.dispatchEvent({ type: "focusout", bubbles: true, relatedTarget: unrelated });
  win.flushTimers();

  assert.equal(win.WsTopicReply.isOpen(), false, "must collapse despite persistent [data-bpc-exempt] camera button in document");
  assert.equal(alpha.bar.getAttribute("data-treply-open"), "0");
  assert.equal(alpha.bar.getAttribute("data-treply-has-draft"), "0");
  assert.equal(alpha.bar.querySelector("textarea"), null);
  assert.deepEqual(closeReasons, ["blur"]);
});

test("keyboard shortcuts: Cmd/Ctrl+Enter stages & collapses, Cmd/Ctrl+Shift+Enter sends immediately, Escape preserves draft", () => {
  const { doc, win } = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");
  let sentCalls = 0;

  win.WsTopicReply.setHooks({
    onSendAndSteer() { sentCalls++; },
  });
  win.WsTopicReply.bind(doc);

  // Cmd+Enter applies and collapses to draft preview without calling onSendAndSteer.
  alpha.trigger.click();
  let ta = win.WsTopicReply.getTextarea();
  ta.value = "Staged note";
  ta.dispatchEvent({ type: "input", bubbles: true });
  alpha.bar.querySelector(".wb-treply-editor").dispatchEvent({
    type: "keydown", key: "Enter", metaKey: true, shiftKey: false, bubbles: true,
  });
  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(sentCalls, 0);
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "Staged note");
  assert.equal(alpha.preview.textContent, "Staged note");

  // Ctrl+Shift+Enter applies and triggers immediate send pipeline.
  alpha.trigger.click();
  ta = win.WsTopicReply.getTextarea();
  ta.value = "Send immediately";
  ta.dispatchEvent({ type: "input", bubbles: true });
  alpha.bar.querySelector(".wb-treply-editor").dispatchEvent({
    type: "keydown", key: "Enter", ctrlKey: true, shiftKey: true, bubbles: true,
  });
  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(sentCalls, 1);
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "Send immediately");

  // Plain Escape collapses while preserving draft.
  alpha.trigger.click();
  ta = win.WsTopicReply.getTextarea();
  ta.value = "Keep on escape";
  ta.dispatchEvent({ type: "input", bubbles: true });
  alpha.bar.querySelector(".wb-treply-editor").dispatchEvent({
    type: "keydown", key: "Escape", bubbles: true,
  });
  assert.equal(win.WsTopicReply.isOpen(), false);
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "Keep on escape");
});

test("@ mention button invokes addTopicMention and switches narrow/tabs layout to convo pane before focusing ctext", () => {
  const { doc, win } = createFakeDom();
  const alpha = makeTopicBar(doc, "alpha", "Alpha Topic");

  let activeTab = "board";
  let activeCtab = "board";
  const inserted = [];
  const ctext = doc.createElement("textarea");
  let ctextFocused = 0;
  ctext.focus = () => { ctextFocused++; doc.activeElement = ctext; };
  doc.body.appendChild(ctext);

  const grid = doc.createElement("main");
  doc.body.appendChild(grid);

  const sandbox = {
    window: win,
    globalThis: win,
    document: doc,
    location: { hash: "", pathname: "/", search: "" },
    ctext,
    grid,
    live: true,
    cchips: null,
    bmentions: [],
    inlineEditor: () => ({
      insertCapsule(kind, payload) {
        inserted.push({ kind, payload });
        return { kind, payload };
      },
    }),
    inlineRows: () => [],
    wbTopicTarget: (t) => "t:" + t,
    tabShown: (name) => activeTab === name,
    setTab: (name) => { activeTab = name; },
    setCtab: (name) => { activeCtab = name; },
    renderChips: () => {},
    queueDraft: () => {},
    region: () => doc.body,
    boardQ: () => [],
    CustomEvent: win.CustomEvent,
  };
  win.window = win;
  vm.runInContext(REFS_SRC, vm.createContext(sandbox));

  alpha.mention.click();
  assert.equal(inserted.length, 1);
  assert.equal(inserted[0].kind, "mention");
  assert.equal(inserted[0].payload.mention.topic, "alpha");
  assert.equal(inserted[0].payload.mention.text, "Alpha Topic");
  assert.equal(activeTab, "convo", "switched narrow layout tab to convo");
  assert.equal(activeCtab, "convo", "switched convo sub-tab to convo");
  assert.equal(ctextFocused, 1, "focused main chat composer ctext");
});

test("typing persists immediately, defers the composer fan-out, and never scans or lays out synchronously", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  const beta = makeTopicBar(doc, "beta", "Beta");
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  win.flushFrames();
  let builds = 0, layouts = 0, events = 0;
  win.wbBuildReply = () => builds++;
  doc.addEventListener("wb:note-change", () => events++);
  const ta = win.WsTopicReply.getTextarea();
  Object.defineProperty(ta, "scrollHeight", {get() { layouts++; return 100; }});
  const query = doc.querySelectorAll;
  doc.querySelectorAll = () => { throw Error("whole-document input scan"); };
  beta.sec.querySelectorAll = () => { throw Error("unrelated topic scan"); };
  for (const text of ["타", "타이", "타이핑"]) {
    ta.value = text;
    ta.dispatchEvent({type: "input", bubbles: true});
    assert.equal(win.WsBoardNotes.getText("topic:alpha"), text);
  }
  assert.equal(events, 1, "only the empty -> non-empty flip notifies the composer at once");
  assert.equal(builds, 0);
  assert.equal(layouts, 0);
  win.flushFrames();
  assert.equal(layouts, 1);
  assert.equal(ta.style.height, "100px");
  assert.equal(alpha.preview.textContent, "Reply to this topic…", "the hidden active preview is not rewritten per keystroke");
  win.flushTimers();
  assert.equal(events, 2, "the idle debounce flushes the trailing edits once");
  win.flushTimers();
  assert.equal(events, 2);
  ta.value = "";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(events, 3, "the non-empty -> empty flip notifies at once");
  doc.querySelectorAll = query;
  win.WsTopicReply.collapse();
  const before = layouts;
  win.flushFrames();
  assert.equal(layouts, before, "closed editor must not measure");
});

test("typing updates matching sibling bars without unrelated scans and releases detached siblings", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  const sibling = makeTopicBar(doc, "alpha", "Alpha mirror");
  const beta = makeTopicBar(doc, "beta", "Beta");
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  win.flushFrames();
  const docQuery = doc.querySelectorAll;
  doc.querySelectorAll = () => { throw Error("document scan during input"); };
  beta.sec.querySelectorAll = () => { throw Error("unrelated topic scan"); };
  const ta = win.WsTopicReply.getTextarea();
  for (const text of ["same topic draft", "edited draft", ""]) {
    ta.value = text;
    ta.dispatchEvent({type: "input", bubbles: true});
    assert.equal(sibling.preview.textContent, text || "Reply to this topic…");
    assert.equal(sibling.bar.getAttribute("data-treply-has-draft"), text ? "1" : "0");
    assert.equal(sibling.pen.getAttribute("data-bpc-has-note"), text ? "1" : null);
  }
  doc.body.removeChild(sibling.sec);
  sibling.sec.querySelectorAll = () => { throw Error("detached sibling scan"); };
  ta.value = "surviving draft";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(alpha.preview.textContent, "Reply to this topic…", "the open bar's hidden preview waits");
  doc.querySelectorAll = docQuery;
  win.WsTopicReply.collapse();
  assert.equal(alpha.preview.textContent, "surviving draft", "collapse syncs the open bar's preview");
});

test("adapter input callback and bubble persist once; IME keeps memory current and defers previews", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  win.WsTopicReply.setHooks({
    attachEditor(ta, _target, api) {
      ta.addEventListener("input", e => api.onChange(e));
      return {el: ta, getValue: () => ta.value};
    }
  });
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  win.flushFrames();
  let writes = 0;
  const set = win.WsBoardNotes.set;
  win.WsBoardNotes.set = (...args) => { writes++; return set(...args); };
  const ta = win.WsTopicReply.getTextarea();
  ta.dispatchEvent({type: "compositionstart", bubbles: true});
  for (const text of ["타", "타이핑"]) {
    ta.value = text;
    ta.dispatchEvent({type: "input", bubbles: true});
    assert.equal(win.WsBoardNotes.getText("topic:alpha"), text);
    assert.equal(alpha.preview.textContent, "Reply to this topic…");
  }
  assert.equal(writes, 2);
  ta.dispatchEvent({type: "compositionend", bubbles: true});
  assert.equal(alpha.preview.textContent, "Reply to this topic…", "the open bar's hidden preview waits for collapse");
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(writes, 2, "unchanged final input does not persist again");
  win.WsTopicReply.apply();
  assert.equal(writes, 2);
  assert.equal(alpha.preview.textContent, "타이핑");
});

test("pending pill retains button identity and unchanged state emits nothing", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  let changes = 0;
  win.WsBoardNotes.subscribe(() => changes++);
  win.WsBoardNotes.set("topic:alpha", {text: "first"});
  win.WsBoardNotes.syncPills(doc);
  const button = alpha.slot.children[0];
  const text = button.querySelector(".bpc-pill-text");
  win.WsBoardNotes.set("topic:alpha", {text: "first"});
  assert.equal(changes, 1);
  win.WsBoardNotes.set("topic:alpha", {text: "second", voiceInput: true});
  win.WsBoardNotes.syncPills(doc);
  assert.equal(alpha.slot.children[0], button);
  assert.equal(button.querySelector(".bpc-pill-text"), text);
  assert.equal(text.textContent, "second");
  assert.ok(button.querySelector(".bpc-pill-vox"));
  win.WsBoardNotes.set("topic:alpha", {text: "third", voiceInput: false});
  win.WsBoardNotes.syncPills(doc);
  assert.equal(alpha.slot.children[0], button);
  assert.equal(button.querySelector(".bpc-pill-vox"), null);
});

test("popup adapter callback plus bubbling input notifies once and defers IME UI", () => {
  const {doc, win} = bootEnv();
  let inputs = 0;
  const popup = win.BoardPopupComposer.shared({document: doc, window: win,
    attachEditor(ta, _target, api) {
      ta.addEventListener("input", e => api.onChange(e));
      return {el: ta, getValue: () => ta.value};
    }
  });
  popup.open({key: "topic:alpha", value: "", onInput() { inputs++; }});
  win.flushFrames();
  const ta = popup.getTextarea();
  ta.dispatchEvent({type: "compositionstart", bubbles: true});
  ta.value = "입력";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(inputs, 1);
  assert.equal(popup.getValue(), "입력");
  win.flushFrames();
  assert.equal(popup.getElement().getAttribute("data-has-text"), "0");
  ta.dispatchEvent({type: "compositionend", bubbles: true});
  win.flushFrames();
  assert.equal(popup.getElement().getAttribute("data-has-text"), "1");
});

test("popup IME defers subscriber pill writes and flushes latest state; changed previews skip stable attributes", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  win.WsBoardNotes.set("topic:alpha", {text: "initial"});
  win.WsBoardNotes.syncPills(doc);
  const button = alpha.slot.children[0];
  const attrs = [];
  const setAttribute = button.setAttribute.bind(button);
  button.setAttribute = (key, value) => { attrs.push(key); setAttribute(key, value); };
  win.WsBoardNotes.set("topic:alpha", {text: "initial", voiceInput: true});
  win.WsBoardNotes.syncPills(doc);
  assert.deepEqual(attrs, ["data-bpc-sig"], "voice toggle retains title, label and kind");
  const popup = win.BoardPopupComposer.shared({document: doc, window: win});
  popup.open({key: "item:one", onInput(state) {
    win.WsBoardNotes.set("topic:alpha", {text: state.text});
  }});
  win.WsBoardNotes.subscribe(() => win.WsBoardNotes.syncPills(doc));
  const ta = popup.getTextarea();
  ta.dispatchEvent({type: "compositionstart", bubbles: true});
  ta.value = "latest";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(win.WsBoardNotes.getText("topic:alpha"), "latest");
  assert.equal(button.querySelector(".bpc-pill-text").textContent, "initial");
  ta.dispatchEvent({type: "compositionend", bubbles: true});
  assert.equal(alpha.slot.children[0], button);
  assert.equal(button.querySelector(".bpc-pill-text").textContent, "latest");
});

function editorParts(bar) {
  const q = (sel) => bar.querySelector(sel);
  return {
    panel: q(".wb-treply-editor"),
    well: q(".wb-treply-well"),
    foot: q(".wb-treply-foot"),
    mic: q(".wb-treply-mic"),
    mention: q(".wb-treply-editor .wb-treply-mention") || null,
    apply: q(".wb-treply-apply"),
    send: q(".wb-treply-send"),
    clear: q(".wb-treply-clear"),
  };
}

test("expanded ribbon is one row: well with mic, then @/check slot and paper-plane send", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  win.WsTopicReply.setHooks({ onSendAndSteer() {} });
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  const p = editorParts(alpha.bar);
  assert.deepEqual(p.panel.children.map(c => c.className.split(" ").pop()),
    ["wb-treply-well", "wb-treply-foot", "wb-treply-voice-pill", "wb-treply-imgs"]);
  assert.ok(p.well.contains(p.mic), "mic sits inside the well");
  const ta = win.WsTopicReply.getTextarea();
  assert.equal(ta.getAttribute("rows"), "1");
  const cluster = p.foot.children.map(c => c.className);
  assert.deepEqual(cluster, ["wb-treply-btn wb-treply-clear", "wb-treply-mention", "wb-treply-btn wb-treply-apply", "wb-treply-btn wb-treply-send"]);
  const icon = (btn) => btn.children[0].children[0].getAttribute("href");
  assert.equal(icon(p.send), "#i-send", "same paper-plane symbol as #csend");
  assert.equal(icon(p.apply), "#i-check");
  assert.equal(p.apply.textContent || "", "", "apply is icon-only");
  assert.equal(p.send.getAttribute("aria-label"), "Send");
  assert.equal(p.apply.getAttribute("aria-label"), "Apply");

  // Empty: @ slot, send disabled, clear hidden (no saved draft).
  assert.equal(p.panel.getAttribute("data-has-text"), "0");
  assert.equal(p.send.disabled, true);
  assert.equal(p.clear.hidden, true);

  ta.value = "x";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(p.panel.getAttribute("data-has-text"), "1", "first keystroke swaps @ for check");
  assert.equal(p.send.disabled, false);
  assert.equal(p.clear.hidden, true, "a fresh draft has nothing to discard yet");

  ta.value = "";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(p.panel.getAttribute("data-has-text"), "0");
  assert.equal(p.send.disabled, true);
});

test("@/check slot flips during IME composition and clear shows only for a saved draft", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  win.WsBoardNotes.set("topic:alpha", {kind: "topic", topic: "alpha", text: "saved"});
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  const p = editorParts(alpha.bar);
  assert.equal(p.panel.getAttribute("data-has-text"), "1");
  assert.equal(p.clear.hidden, false, "editing an existing saved draft offers clear");
  const ta = win.WsTopicReply.getTextarea();
  ta.value = "";
  ta.dispatchEvent({type: "input", bubbles: true});
  assert.equal(p.clear.hidden, true);
  win.WsTopicReply.collapse();
  win.WsBoardNotes.delete("topic:alpha");

  alpha.trigger.click();
  const q = editorParts(alpha.bar);
  const ta2 = win.WsTopicReply.getTextarea();
  ta2.dispatchEvent({type: "compositionstart", bubbles: true});
  ta2.value = "ㅎ";
  ta2.dispatchEvent({type: "input", bubbles: true});
  assert.equal(q.panel.getAttribute("data-has-text"), "1", "composition flips the slot without waiting for compositionend");
});

test("expanded labels follow the client table, else the server-rendered collapsed bar", () => {
  const ko = {
    "js.wb.treply.placeholder": "이 주제에 답글 또는 메모 작성…",
    "js.wb.treply.title": "이 주제에 답글 또는 메모 작성",
    "js.wb.treply.apply": "적용",
    "js.wb.treply.send": "전송",
  };
  {
    const {doc, win} = bootEnv();
    win.wsT = (k) => ko[k] || k;
    const alpha = makeTopicBar(doc, "alpha", "Alpha");
    win.WsTopicReply.bind(doc);
    alpha.trigger.click();
    const ta = win.WsTopicReply.getTextarea();
    assert.equal(ta.getAttribute("placeholder"), "이 주제에 답글 또는 메모 작성…");
    assert.equal(ta.getAttribute("aria-label"), "이 주제에 답글 또는 메모 작성");
    const p = editorParts(alpha.bar);
    assert.equal(p.apply.getAttribute("aria-label"), "적용");
    assert.equal(p.send.getAttribute("aria-label"), "전송");
  }
  {
    // No client table: the Korean collapsed bar outranks English defaults.
    const {doc, win} = bootEnv();
    const alpha = makeTopicBar(doc, "alpha", "Alpha");
    alpha.preview.setAttribute("data-placeholder", "이 주제에 답글 또는 메모 작성…");
    alpha.trigger.setAttribute("title", "이 주제에 답글 또는 메모 작성");
    win.WsTopicReply.bind(doc);
    alpha.trigger.click();
    const ta = win.WsTopicReply.getTextarea();
    assert.equal(ta.getAttribute("placeholder"), "이 주제에 답글 또는 메모 작성…");
    assert.equal(ta.getAttribute("aria-label"), "이 주제에 답글 또는 메모 작성");
  }
});

test("syncPills keeps the open ribbon's header pill cleared, so typing never repaints it", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  win.WsBoardNotes.set("topic:alpha", {kind: "topic", topic: "alpha", text: "saved"});
  win.WsBoardNotes.syncPills(doc);
  assert.equal(alpha.slot.children.length, 1, "closed: pending pill shows");
  win.WsTopicReply.bind(doc);
  alpha.trigger.click();
  assert.equal(win.WsTopicReply.activeKey(), "topic:alpha");
  assert.equal(alpha.slot.children.length, 0, "expanding clears the header pill");
  let slotWrites = 0;
  const append = alpha.slot.appendChild.bind(alpha.slot);
  alpha.slot.appendChild = (n) => { slotWrites++; return append(n); };
  const ta = win.WsTopicReply.getTextarea();
  for (const text of ["saved!", "saved!!", "saved!!!"]) {
    ta.value = text;
    ta.dispatchEvent({type: "input", bubbles: true});
    win.WsBoardNotes.syncPills(doc);
  }
  assert.equal(slotWrites, 0, "no header pill DOM writes while typing");
  assert.equal(alpha.pen.getAttribute("aria-expanded"), "false", "the bpc trigger is not marked expanded");
  win.WsTopicReply.apply();
  assert.equal(alpha.slot.children.length, 1, "apply restores the pill");
});

test("deferred note-change flushes on apply, blur, outside press, send and discard", () => {
  const {doc, win} = bootEnv();
  const alpha = makeTopicBar(doc, "alpha", "Alpha");
  const outside = doc.createElement("button");
  doc.body.appendChild(outside);
  const reasons = [];
  doc.addEventListener("wb:note-change", (e) => reasons.push(e.detail.reason));
  win.WsTopicReply.setHooks({ onSendAndSteer() {} });
  win.WsTopicReply.bind(doc);
  const type = (text) => {
    const ta = win.WsTopicReply.getTextarea();
    ta.value = text;
    ta.dispatchEvent({type: "input", bubbles: true});
  };
  const pending = () => { const n = reasons.length; return () => reasons.length - n; };

  alpha.trigger.click();
  type("a");
  let since = pending();
  type("ab");
  assert.equal(since(), 0, "plain edits wait for idle");
  win.WsTopicReply.apply();
  assert.equal(since(), 1, "apply flushes once");

  alpha.trigger.click();
  type("abc");
  since = pending();
  win.WsTopicReply.getTextarea().dispatchEvent({type: "focusout", bubbles: true, relatedTarget: outside});
  assert.equal(since(), 1, "leaving the editor flushes");
  win.flushTimers();

  if (!win.WsTopicReply.isOpen()) alpha.trigger.click();
  type("abcd");
  since = pending();
  doc.dispatchEvent({type: "pointerdown", bubbles: true, target: outside});
  assert.equal(since(), 1, "an outside press flushes before its click");
  win.flushTimers();

  if (!win.WsTopicReply.isOpen()) alpha.trigger.click();
  type("abcde");
  since = pending();
  win.WsTopicReply.sendAndSteer();
  assert.equal(since(), 1, "send flushes once");

  alpha.trigger.click();
  type("abcdef");
  since = pending();
  win.WsTopicReply.discard();
  assert.deepEqual(reasons.slice(-since()), ["discard"], "discard replaces the pending edit");
  win.flushTimers();
  assert.equal(reasons[reasons.length - 1], "discard", "no stale timer fires after teardown");
});
