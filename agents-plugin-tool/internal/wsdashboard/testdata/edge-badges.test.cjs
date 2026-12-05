"use strict";

// Left-edge subagent activity badges client contracts:
// - Direct-child .centries DOM invariants with wbFoldSync/wbClusterSync/wbMergeSync,
//   mergeEntries key scans, and auRenderedEntries
// - Zero nested <button> inside .wb-turn-cluster
// - 2-3 emblem cap + +N overflow + action priority (fail > spawn > recv > send)
// - Degraded pending/ended/SavedConversation fallbacks
// - .wbupdate and lead-owned #apbox exclusion vs subagent-owned #apbox (a.agent_id) inclusion
// - One event-driven #convo scroll listener

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "..", "assets");
const wbSrc = fs.readFileSync(path.join(assetsDir, "dashboard-whiteboard-only.js"), "utf8");
const popSrc = fs.readFileSync(path.join(assetsDir, "dashboard-edge-badges-pop.js"), "utf8");
const edgeSrc = fs.readFileSync(path.join(assetsDir, "dashboard-edge-badges.js"), "utf8");
const leadsSrc = fs.readFileSync(path.join(assetsDir, "dashboard-leads.js"), "utf8");

function badgeNodes(host, selector) {
  if (host.matches(".d-edge-cluster")) return host.querySelectorAll(selector);
  let root = host;
  while (root.parentNode) root = root.parentNode;
  const chips = root.querySelectorAll(".d-edge-overlay > .d-edge-cluster")
    .filter(chip => host.contains(chip.edgeAnchor));
  const sel = selector.replace(/^summary /, "");
  return chips.flatMap(chip => [chip, ...chip.walk()].filter(node => node.matches(sel)));
}
function badgeNode(host, selector) { return badgeNodes(host, selector)[0] || null; }

function makeClassList(el) {
  const list = () => (el.attrs.class || "").split(/\s+/).filter(Boolean);
  const save = (arr) => { el.attrs.class = arr.join(" "); };
  return {
    contains: (c) => list().includes(c),
    add: (...cs) => {
      const set = new Set(list());
      cs.forEach((c) => { if (c) set.add(c); });
      save([...set]);
    },
    remove: (...cs) => {
      const rem = new Set(cs);
      save(list().filter((c) => !rem.has(c)));
    },
    toggle: (c, force) => {
      const has = list().includes(c);
      const want = force === undefined ? !has : !!force;
      if (want && !has) { const a = list(); a.push(c); save(a); }
      else if (!want && has) { save(list().filter((x) => x !== c)); }
      return want;
    },
  };
}

function matchSingleSelector(el, sel) {
  sel = sel.trim();
  if (!sel || sel === "*") return true;
  // Support :not(...) suffixes simply
  let notParts = [];
  sel = sel.replace(/:not\(([^)]+)\)/g, (_, inner) => { notParts.push(inner.trim()); return ""; }).trim();
  for (const np of notParts) {
    if (matchSingleSelector(el, np)) return false;
  }
  const tagMatch = sel.match(/^([a-zA-Z][\w-]*)/);
  if (tagMatch && el.tagName !== tagMatch[1].toUpperCase()) return false;
  const idMatch = sel.match(/#([\w-]+)/);
  if (idMatch && el.attrs.id !== idMatch[1]) return false;
  const classes = new Set((el.attrs.class || "").split(/\s+/).filter(Boolean));
  for (const m of sel.matchAll(/\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/g)) {
    if (m[1] && !classes.has(m[1])) return false;
    if (m[2] && !(m[2] in el.attrs)) return false;
    if (m[3] !== undefined && el.attrs[m[2]] !== m[3]) return false;
  }
  return true;
}

class El {
  constructor(tag, attrs = {}, children = []) {
    this.nodeType = 1;
    this.tag = tag.toLowerCase();
    this.tagName = tag.toUpperCase();
    this.attrs = {};
    for (const [k, v] of Object.entries(attrs)) {
      if (k === "text") { this._text = String(v); continue; }
      this.attrs[k] = String(v);
    }
    if (this._text === undefined) this._text = "";
    this.children = [];
    this.parentNode = null;
    this.listeners = {};
    this.style = {};
    this.classList = makeClassList(this);
    this._rect = null;
    children.forEach((c) => this.appendChild(c));
  }
  get parentElement() { return this.parentNode; }
  get isConnected() { return !!this.parentNode; }
  get id() { return this.attrs.id || ""; }
  set id(v) { this.attrs.id = String(v); }
  get className() { return this.attrs.class || ""; }
  set className(v) { this.attrs.class = String(v); }
  get hidden() { return "hidden" in this.attrs; }
  set hidden(v) { if (v) this.attrs.hidden = ""; else delete this.attrs.hidden; }
  get open() { return "open" in this.attrs; }
  set open(v) { if (v) this.attrs.open = ""; else delete this.attrs.open; }
  get textContent() {
    if (this.children.length === 0) return this._text;
    return this._text + this.children.map((c) => c.textContent).join("");
  }
  set textContent(v) {
    this.children.forEach((c) => { c.parentNode = null; });
    this.children = [];
    this._text = String(v);
  }
  get firstChild() { return this.children[0] || null; }
  get firstElementChild() { return this.children[0] || null; }
  get previousElementSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i > 0 ? this.parentNode.children[i - 1] : null;
  }
  get nextElementSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
  }
  get previousSibling() { return this.previousElementSibling; }
  get nextSibling() { return this.nextElementSibling; }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  removeAttribute(k) { delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  toggleAttribute(k, on) { if (on) this.attrs[k] = ""; else delete this.attrs[k]; }
  appendChild(c) {
    if (c.parentNode) c.parentNode.children = c.parentNode.children.filter((x) => x !== c);
    c.parentNode = this;
    this.children.push(c);
    return c;
  }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.children = c.parentNode.children.filter((x) => x !== c);
    c.parentNode = this;
    const at = ref ? this.children.indexOf(ref) : -1;
    if (at < 0) this.children.push(c);
    else this.children.splice(at, 0, c);
    return c;
  }
  remove() {
    if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((x) => x !== this);
    this.parentNode = null;
  }
  contains(other) {
    let cur = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  addEventListener(t, f) { (this.listeners[t] ||= []).push(f); }
  dispatchEvent(ev) { (this.listeners[ev.type] || []).forEach((f) => f(ev)); }
  click() {
    const ev = { type: "click", preventDefault() {}, stopPropagation() {} };
    (this.listeners.click || []).forEach((f) => f(ev));
  }
  get offsetWidth() { return 38; }
  get offsetHeight() { return 20; }
  getBoundingClientRect() {
    return this._rect || { left: 10, right: 48, top: 100, bottom: 124, width: 38, height: 24 };
  }
  scrollIntoView() {}
  focus() {}
  cloneNode(deep) {
    const c = new El(this.tag, { ...this.attrs, text: this._text });
    if (deep) this.children.forEach((k) => c.appendChild(k.cloneNode(true)));
    return c;
  }
  matches(sel) {
    if (sel.includes(",")) return sel.split(",").some((s) => this.matches(s.trim()));
    // Support simple descendant/child combinators like ".apcard .apdesc" or "details.d-turn > summary"
    if (sel.includes(" ") || sel.includes(">")) {
      const tokens = sel.split(/\s*(>)\s*|\s+/).filter(Boolean);
      let idx = tokens.length - 1;
      if (!matchSingleSelector(this, tokens[idx])) return false;
      idx--;
      let cur = this.parentNode;
      while (idx >= 0) {
        if (tokens[idx] === ">") {
          idx--;
          if (!cur || !matchSingleSelector(cur, tokens[idx])) return false;
          cur = cur.parentNode;
          idx--;
        } else {
          while (cur && !matchSingleSelector(cur, tokens[idx])) cur = cur.parentNode;
          if (!cur) return false;
          cur = cur.parentNode;
          idx--;
        }
      }
      return true;
    }
    return matchSingleSelector(this, sel);
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (cur.matches(sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }
  walk(out = []) {
    this.children.forEach((c) => { out.push(c); c.walk(out); });
    return out;
  }
  querySelectorAll(sel) { return this.walk().filter((n) => n.matches(sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

function makeTurn(entryKey, calls, { open = false, failed = false, replies = "" } = {}) {
  const attrs = {
    class: "toolsline d-turn" + (failed ? " d-turn-has-fail" : ""),
    "data-conv-turn": "1",
    "data-entry": entryKey,
    "data-key": "turn-" + entryKey,
    "data-turn-calls": String(calls.length),
  };
  if (replies) attrs["data-replies"] = replies;
  if (open) attrs.open = "";
  const ol = new El("ol", { class: "au-calls" }, calls.map((c) => {
    const detAttrs = { class: "au-call-details", "data-key": "call-" + c.id };
    if (c.action) detAttrs["data-agent-action"] = c.action;
    if (c.agentId) detAttrs["data-agent-id"] = c.agentId;
    if (c.harness) detAttrs["data-agent-harness"] = c.harness;
    if (c.role) detAttrs["data-agent-role"] = c.role;
    return new El("li", {}, [
      new El("details", detAttrs, [
        new El("summary", { class: "conv-row au-row" }, [
          new El("span", { class: "au-tool", text: c.tool || "agent.spawn" }),
          new El("span", { class: "au-args", text: c.args || "" }),
        ]),
      ]),
    ]);
  }));
  const head = new El("span", { class: "d-turn-head" }, [
    new El("span", { class: "d-turn-count", "data-conv-turn-count": "", text: calls.length + " tool calls" }),
    new El("span", { class: "d-turn-meta" }, [
      new El("span", { class: "d-turn-folded", "data-conv-turn-folded": "", hidden: "" }, [
        new El("span", { "data-conv-turn-folded-count": "" }),
      ]),
    ]),
  ]);
  const sum = new El("summary", { class: "conv-row d-turn-sum", "data-conv-turn-summary": "" }, [
    new El("span", { class: "row-icon d-turn-ico" }),
    new El("span", { class: "row-content d-turn-main" }, [head]),
  ]);
  const drawer = new El("div", { class: "d-turn-drawer", "data-conv-turn-drawer": "" }, [
    new El("div", { class: "d-turn-gap" }, [ol]),
  ]);
  return new El("details", attrs, [sum, drawer]);
}

function loadHarness({ wbOnly = false, compact = false, withAgPanel = true, hudRegistry = {} } = {}) {
  const root = new El("html", { ...(wbOnly ? { "data-wb-only": "1" } : {}), ...(compact ? { "data-compact": "1" } : {}) });
  const body = new El("body");
  const centries = new El("div", { class: "conv centries" });
  const clive = new El("div", { class: "conv clive" });
  const apbox = new El("div", { id: "apbox", class: "apbox" });
  const convo = new El("div", { id: "convo", class: "convo" }, [centries, clive, apbox]);
  const agisland = withAgPanel ? new El("div", { id: "agisland" }) : null;
  const agpop = withAgPanel ? new El("div", { id: "agpop" }) : null;
  const wbonlyBtn = new El("button", { id: "wbonly", "aria-pressed": wbOnly ? "true" : "false" });
  body.appendChild(convo);
  if (agisland) body.appendChild(agisland);
  if (agpop) body.appendChild(agpop);

  const byId = { convo, apbox, agisland, agpop, wbonly: wbonlyBtn };
  const docListeners = {};
  const doc = {
    body,
    createElement: (tag) => new El(tag),
    getElementById: (id) => byId[id] || null,
    addEventListener: (t, f) => { (docListeners[t] ||= []).push(f); },
    dispatchEvent: (ev) => { (docListeners[ev.type] || []).forEach((f) => f(ev)); },
  };
  const hudFocusCalls = [];
  const agOpenCalls = [];
  const ctx = {
    rid: "r1",
    root,
    doc,
    window: { innerWidth: 1280, innerHeight: 800, addEventListener: () => {} },
    $: (id) => byId[id] || null,
    region: () => null,
    entriesBox: () => centries,
    agpop,
    hudRegistry,
    wsI18n: { lang: "en" },
    wsT: (k, a, b) => [k, a, b].filter((x) => x !== undefined).join("|"),
    wsTn: (k, n) => k + ":" + n,
    onSessionBoot: () => {},
    onSessionReset: () => {},
    getComputedStyle: () => ({ display: "block" }),
    ConvoScroll: { captureAnchor: () => ({ a: 1 }), restoreAnchor: () => {} },
    noteWarn: () => {},
    post: (r, b, done) => done(true, { whiteboard_only: !!b.whiteboard_only }),
    localStorage: {
      getItem: (k) => (wbOnly && k === "ws.dashboard.whiteboardFirst.r1" ? "on" : null),
      setItem: () => {},
      removeItem: () => {},
    },
    agOpen: (v) => { agOpenCalls.push(v); },
    hudFocusNode: (id) => { hudFocusCalls.push(id); },
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    setTimeout,
    clearTimeout,
    MutationObserver: class {
      observe() {}
      disconnect() {}
      takeRecords() { return []; }
    },
  };
  vm.createContext(ctx);
  vm.runInContext(wbSrc + "\n" + popSrc + "\n" + edgeSrc + "\nthis.testApi = { wbFoldSync, wbClusterSync, edgeBadgesSync, edgeSummarizeEvents, edgeTraceSlot };", ctx);
  return { ctx, root, body, convo, centries, clive, apbox, agisland, agpop, hudFocusCalls, agOpenCalls };
}

test("direct-child .centries invariants, zero nested <button> inside .wb-turn-cluster, and one event-driven #convo scroll listener", () => {
  const h = loadHarness({ wbOnly: true });
  const t1 = makeTurn("e1", [
    { id: "c1", action: "spawn", agentId: "ag-1", harness: "claude", role: "Auth Worker", tool: "agent.spawn" },
  ], { replies: "r1" });
  const r1 = new El("div", { class: "msg fromlead", "data-entry": "r1" }, [new El("div", { class: "bub", text: "done 1" })]);
  const t2 = makeTurn("e2", [
    { id: "c2", action: "send", agentId: "ag-2", harness: "codex", role: "Reviewer", tool: "mailbox.send" },
  ], { replies: "r2" });
  const r2 = new El("div", { class: "msg fromlead", "data-entry": "r2" }, [new El("div", { class: "bub", text: "done 2" })]);
  const wbUp = new El("article", { class: "wbeffects wbupdate", "data-entry": "e3" });

  [t1, r1, t2, r2, wbUp].forEach((n) => h.centries.appendChild(n));

  h.ctx.testApi.wbFoldSync();
  h.ctx.testApi.edgeBadgesSync();

  // 1. One event-driven placement listener attached to #convo.
  assert.equal((h.convo.listeners.scroll || []).length, 1, "edge badges must register one event-driven #convo scroll listener");

  const cluster = h.centries.querySelector(".wb-turn-cluster");
  assert.ok(cluster);
  assert.equal(cluster.tagName, "DIV");
  assert.ok(cluster.querySelector("button.wbc-toggle"));
  assert.equal(cluster.querySelectorAll("button button").length, 0);
  const btn = badgeNode(cluster, "button.d-edge-cluster");
  assert.ok(btn, "badge is associated with the cluster header");
  assert.ok(btn.parentNode.classList.contains("d-edge-overlay"));
  assert.equal(btn.edgeAnchor, cluster);

  // 4. All original direct-child [data-entry] nodes remain direct children of .centries (never wrapped).
  const directEntryKeys = h.centries.children.filter((c) => c.hasAttribute("data-entry")).map((c) => c.getAttribute("data-entry"));
  assert.deepEqual(directEntryKeys, ["e1", "r1", "e2", "r2", "e3"]);

  assert.equal(badgeNodes(wbUp, ".d-edge-cluster").length, 0);
  const originalChildren = [...h.centries.children];
  h.ctx.testApi.wbFoldSync();
  h.ctx.testApi.edgeBadgesSync();
  assert.deepEqual(h.centries.children, originalChildren);
  assert.equal(badgeNode(cluster, "button.d-edge-cluster"), btn);
  cluster.querySelector(".wbc-toggle").click();
  // The fixture dispatches locally; production native clicks bubble to the wrapper.
  cluster.click();
  h.ctx.testApi.edgeBadgesSync();
  assert.equal(cluster.getAttribute("aria-expanded"), "true");
  assert.equal(cluster.wbToggle.getAttribute("aria-expanded"), "true");
  assert.equal(badgeNode(cluster, "button.d-edge-cluster"), btn, "expanded group keeps floating badge");
  assert.ok(badgeNode(t1, "summary .d-edge-cluster"), "expanded members get header badges");

});

test("2-3 emblem cap, +N overflow, and action priority (fail > spawn > recv > send)", () => {
  const h = loadHarness();
  const makeEv = (id, harness, action) => ({ id, harness, label: id, action, state: action === "fail" ? "failed" : "idle", live: true, inPanel: true, pending: false, perm: false });

  // 3 distinct agents -> all 3 visible, overflow 0, dominant action = spawn (> recv > send).
  const s3 = h.ctx.testApi.edgeSummarizeEvents([
    makeEv("a1", "claude", "send"),
    makeEv("a2", "codex", "recv"),
    makeEv("a3", "agy", "spawn"),
  ]);
  assert.equal(s3.visible.length, 3);
  assert.equal(s3.overflow, 0);
  assert.equal(s3.dominantAction, "spawn");

  // 5 distinct agents -> 2 visible + "+3" overflow, dominant action = fail (> spawn > recv > send).
  const s5 = h.ctx.testApi.edgeSummarizeEvents([
    makeEv("a1", "claude", "send"),
    makeEv("a2", "codex", "spawn"),
    makeEv("a3", "agy", "recv"),
    makeEv("a4", "pi", "fail"),
    makeEv("a5", "werk", "send"),
  ]);
  assert.equal(s5.visible.length, 2);
  assert.equal(s5.overflow, 3);
  assert.equal(s5.dominantAction, "fail");
  assert.equal(s5.hasFail, true);
});

test("blocked trace summaries reserve trace and bubble badges, preserving both popover targets", () => {
  const h = loadHarness();
  const traces = [
    makeTurn("dense-1", [{ id: "dense-1-call", action: "spawn", agentId: "ag-1", harness: "codex" }]),
    makeTurn("dense-2", [{ id: "dense-2-call", action: "recv", agentId: "ag-2", harness: "claude" }]),
  ];
  traces.forEach((turn) => {
    turn.className = "mailline";
    turn.removeAttribute("data-conv-turn");
    const summary = turn.querySelector("summary");
    summary._rect = { left: 0, right: 300, top: 100, bottom: 124, width: 300, height: 24 };
    h.centries.appendChild(turn);
  });
  const bubble = new El("div", { class: "apcard", "data-agent-id": "ag-bubble", "data-agent-action": "recv", "data-agent-harness": "agy" }, [
    new El("div", { class: "mh", text: "Ordinary bubble" }),
  ]);
  bubble.querySelector(".mh")._rect = { left: 0, right: 300, top: 100, bottom: 124, width: 300, height: 24 };
  h.apbox.appendChild(bubble);
  h.ctx.testApi.edgeBadgesSync();

  const buttons = [...h.body.querySelectorAll(".d-edge-overlay > .d-edge-cluster")];
  assert.equal(buttons.length, 3, "two traces and one ordinary bubble receive overlay badges");
  const rects = buttons.map((button) => {
    const left = Number.parseFloat(button.style.left);
    const top = Number.parseFloat(button.style.top);
    return { left, top, right: left + button.offsetWidth, bottom: top + button.offsetHeight };
  });
  for (let i = 0; i < rects.length; i++) {
    for (let j = i + 1; j < rects.length; j++) {
      assert.equal(rects[i].left < rects[j].right && rects[i].right > rects[j].left &&
        rects[i].top < rects[j].bottom && rects[i].bottom > rects[j].top, false,
      `overlay badges ${i} and ${j} must not intersect`);
    }
  }

  const blocked = [{ left: 0, right: 300, top: 84, bottom: 104 }];
  const anchor = { left: 0, right: 300, top: 100, bottom: 124 };
  const bounds = { top: 0, bottom: 300 };
  const first = h.ctx.testApi.edgeTraceSlot(anchor, 38, blocked, bounds, 20, 96);
  const second = h.ctx.testApi.edgeTraceSlot(anchor, 38, blocked.concat({
    left: first.left, top: first.top, right: first.left + 38, bottom: first.top + 20,
  }), bounds, 20, 96);
  assert.ok(first && second, "blocked traces retain bounded fallback slots");
  assert.equal(first.left < second.left + 38 && first.left + 38 > second.left &&
    first.top < second.top + 20 && first.top + 20 > second.top, false,
  "the second blocked trace must reserve the first trace slot");

  buttons.forEach((button) => {
    button.click();
    assert.equal(button.getAttribute("aria-expanded"), "true", "each badge remains individually clickable");
    assert.equal(h.body.querySelector("#edge-badge-popover").hidden, false, "each badge opens its popover");
  });
});

test("degraded pending spawn, ended agent, and SavedConversation (no #agisland/#agpop)", () => {
  const h = loadHarness({ withAgPanel: false, hudRegistry: {} });
  const tPending = makeTurn("ep", [
    { id: "cp", action: "spawn", agentId: "", harness: "", role: "Pending Worker", tool: "agent.spawn" },
  ]);
  const mailEnded = new El("article", { class: "mail-block", "data-entry": "em" }, [
    new El("details", { class: "mailline recv" }, [
      new El("summary", { class: "conv-row" }, [
        new El("span", {
          class: "row-content",
          "data-agent-action": "recv",
          "data-agent-id": "rid-ended",
          "data-agent-role": "Historic Helper",
        }, [new El("span", { class: "mfirst", text: "finished" })]),
      ]),
    ]),
  ]);
  h.centries.appendChild(tPending);
  h.centries.appendChild(mailEnded);
  h.ctx.testApi.edgeBadgesSync();

  // Pending spawn renders neutral "…" emblem with data-pending="1".
  const pendingAnchor = tPending.querySelector("summary");
  const pendingEmblem = badgeNode(pendingAnchor, ".d-edge-badge");
  assert.equal(pendingEmblem.textContent, "…");
  assert.equal(pendingEmblem.getAttribute("data-pending"), "1");

  // Mail-only ended agent uses counts and opens a degraded SavedConversation popover.
  const mailTrack = mailEnded.querySelector("summary");
  assert.ok(badgeNode(mailTrack, ".d-edge-cluster"), "mail badge retains its header anchor");
  const mailEmblem = badgeNode(mailTrack, ".d-edge-badge");
  assert.equal(mailEmblem, null);
  assert.ok(badgeNode(mailTrack, ".d-edge-mail-pill"));
  const mailBtn = badgeNode(mailTrack, "button.d-edge-cluster");
  mailBtn.click();
  const pop = h.body.querySelector("#edge-badge-popover");
  assert.ok(pop && !pop.hidden, "clicking ended/SavedConversation badge opens summary popover gracefully");
  assert.equal(h.agOpenCalls.length, 0, "SavedConversation has no #agpop to open");
});

test("subagent-owned #apbox included via a.agent_id; lead-owned #apbox excluded", () => {
  // 1. Verify dashboard-leads.js apMetadata emits data-agent-* ONLY when a.agent_id is present.
  const apMetaMatch = leadsSrc.match(/\n  function apMetadata\([\s\S]*?\n  \}/);
  assert.ok(apMetaMatch, "apMetadata function must exist in dashboard-leads.js");
  const metaCtx = {
    doc: { createElement: (tag) => new El(tag) },
    apHarness: (h) => h || "",
    apMetaPill: (txt) => new El("span", { class: "apmeta-pill", text: txt }),
    wsT: (k) => k,
  };
  vm.createContext(metaCtx);
  vm.runInContext(apMetaMatch[0] + "\nthis.apMetadata = apMetadata;", metaCtx);

  const leadCard = new El("div", { class: "apcard" });
  metaCtx.apMetadata(leadCard, { tool: "Bash", cwd: "/repo" });
  assert.equal(leadCard.hasAttribute("data-agent-action"), false, "lead-owned #apbox card must NOT carry data-agent-action");
  assert.equal(leadCard.hasAttribute("data-agent-id"), false, "lead-owned #apbox card must NOT carry data-agent-id");

  const subCard = new El("div", { class: "apcard" });
  metaCtx.apMetadata(subCard, { tool: "Bash", agent_id: "ag-sub", agent_label: "Worker 1", agent_harness: "claude" });
  assert.equal(subCard.getAttribute("data-agent-id"), "ag-sub");
  assert.equal(subCard.getAttribute("data-agent-action"), "recv");
  assert.equal(subCard.getAttribute("data-agent-perm"), "1");
  assert.equal(subCard.getAttribute("data-agent-harness"), "claude");
  assert.equal(subCard.getAttribute("data-agent-role"), "Worker 1");

  const answeredSub = new El("details", { class: "apanswered" });
  metaCtx.apMetadata(answeredSub, { tool: "Bash", agent_id: "ag-sub", agent_label: "Worker 1", agent_harness: "claude" });
  assert.equal(answeredSub.getAttribute("data-agent-id"), "ag-sub");
  assert.equal(answeredSub.hasAttribute("data-agent-perm"), false, "answered .apanswered trace must NOT carry active data-agent-perm");

  // 2. Verify edgeBadgesSync attaches track ONLY to subagent-owned #apbox card and keeps answered traces non-permission.
  const h = loadHarness();
  h.apbox.appendChild(leadCard);
  h.apbox.appendChild(subCard);
  h.centries.appendChild(answeredSub);
  h.ctx.testApi.edgeBadgesSync();
  assert.equal(badgeNodes(leadCard, ".d-edge-cluster").length, 0, "lead-owned #apbox card must get 0 edge controls");
  assert.equal(badgeNodes(subCard, ".d-edge-cluster").length, 1, "subagent-owned #apbox card must get 1 edge track");
  assert.ok(badgeNode(subCard, "button.d-edge-cluster.d-edge-has-perm"), "subagent #apbox cluster carries permission state");
  const ansAnchor = answeredSub;
  assert.ok(ansAnchor, "answered subagent trace still gets an edge badge");
  assert.equal(badgeNode(ansAnchor, "button.d-edge-cluster.d-edge-has-perm"), null, "answered subagent trace must not keep permission highlight");
  assert.notEqual(badgeNode(ansAnchor, ".d-edge-cluster").getAttribute("data-state"), "permission");
});

test(":root[data-compact='1'] suppresses floating activity controls", () => {
  const h = loadHarness({ wbOnly: true, compact: false });
  const t1 = makeTurn("e1", [
    { id: "c1", action: "spawn", agentId: "ag-1", harness: "claude", role: "Worker 1" },
  ]);
  h.centries.appendChild(t1);
  h.ctx.testApi.edgeBadgesSync();
  assert.equal(badgeNodes(h.centries, ".d-edge-cluster").length, 1);

  h.root.setAttribute("data-compact", "1");
  h.ctx.testApi.edgeBadgesSync();
  assert.equal(badgeNodes(h.centries, ".d-edge-cluster").length, 0);

});

test("agent sender prefix resolves harness and popover label", () => {
  const h = loadHarness({withAgPanel: false, hudRegistry: {child: {data: {id: "child", replyId: "rid-child", harness: "codex", label: "Child Worker"}}}});
  const turn = makeTurn("alias", [{id: "c-alias", action: "recv", agentId: "agent:rid-child", tool: "mailbox.recv"}]);
  h.centries.appendChild(turn);
  h.ctx.testApi.edgeBadgesSync();
  const badge = badgeNode(h.convo, '.d-edge-badge');
  assert.equal(badge, null);
  assert.ok(badgeNode(h.convo, '.d-edge-mail-count'));
  const btn = badgeNode(h.convo, '.d-edge-cluster');
  btn.dispatchEvent({type: "mouseenter"});
  assert.ok(h.body.textContent.includes("Child Worker"));
  });

test("spawn lifecycle and mail-only counts remain separate across closed/open toolgroups", () => {
  const h = loadHarness({hudRegistry: {live: {data: {id: "live", harness: "codex", state: "thinking"}}}});
  const mail = makeTurn("mail-counts", [
    {id: "m1", action: "send", agentId: "a"},
    {id: "m2", action: "send", agentId: "b"},
    {id: "m3", action: "recv", agentId: "c"},
  ]);
  const live = makeTurn("live-spawn", [{id: "s1", action: "spawn", agentId: "live", harness: "codex"}]);
  const ended = makeTurn("ended-spawn", [{id: "s2", action: "spawn", agentId: "ended", harness: "claude"}]);
  [mail, live, ended].forEach(el => h.centries.appendChild(el));
  h.ctx.testApi.edgeBadgesSync();
  const header = mail.querySelector("summary");
  assert.equal(badgeNode(header, ".d-edge-badge"), null);
  assert.equal(header.edgeBadge.querySelector('[data-act="send"]').textContent, "↗2");
  assert.equal(header.edgeBadge.querySelector('[data-act="recv"]').textContent, "↙1");
  assert.equal(badgeNode(live, ".d-edge-badge").getAttribute("data-lifecycle"), "spawn");
  assert.equal(badgeNode(ended, ".d-edge-badge").getAttribute("data-lifecycle"), "idle-report");
  for (const open of [true, false]) {
    mail.open = open;
    h.ctx.testApi.edgeBadgesSync();
    assert.equal(mail.querySelector("summary"), header);
    assert.equal(badgeNode(header, ".d-edge-badge"), null);
  }
});

test("completion reports render muted harness emblems while ordinary receive stays mail-only", () => {
  const h = loadHarness({hudRegistry: {worker: {data: {id: "worker", harness: "codex", state: "thinking"}}}});
  const spawn = makeTurn("transition", [{id: "spawn-transition", action: "spawn", agentId: "worker", harness: "codex"}]);
  const reports = [
    makeTurn("child-report", [{id: "report-child", action: "recv", agentId: "ended", harness: "claude"}]),
    makeTurn("agent-note", [{id: "report-note", action: "recv", agentId: "worker", harness: "codex"}]),
  ];
  reports[0].querySelector("[data-conv-turn-drawer]").classList.add("child-report");
  const note = reports[1].querySelector("[data-conv-turn-drawer]");
  note.classList.add("agent-note");
  note.setAttribute("data-wake-cause", "subagent_done");
  const mail = makeTurn("ordinary", [{id: "ordinary-recv", action: "recv", agentId: "ended", harness: "claude"}]);
  [spawn, ...reports, mail].forEach(el => h.centries.appendChild(el));
  h.ctx.testApi.edgeBadgesSync();
  const cluster = el => badgeNode(el, "summary .d-edge-cluster");
  assert.equal(cluster(spawn).querySelector(".d-edge-badge").getAttribute("data-lifecycle"), "spawn");
  reports.forEach(el => {
    assert.equal(cluster(el).querySelector(".d-edge-badge").getAttribute("data-lifecycle"), "idle-report");
    assert.equal(cluster(el).querySelector('[data-act="recv"]').textContent, "↙1");
  });
  assert.equal(cluster(mail).querySelector(".d-edge-badge"), null);
  h.ctx.hudRegistry.worker.data.state = "idle";
  h.ctx.testApi.edgeBadgesSync();
  assert.equal(cluster(spawn).querySelector(".d-edge-badge").getAttribute("data-lifecycle"), "idle-report");
});
