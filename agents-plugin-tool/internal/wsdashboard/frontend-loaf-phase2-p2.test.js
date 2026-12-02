const test = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const REPO_ROOT = path.resolve(__dirname, "../../..");

function loadWhiteboardStreamSource() {
  const rev = process.env.WS_LOAF_BASE;
  if (!rev) return readAssetSource("wswhiteboard", "stream.js");
  const files = [
    "stream.js",
    "stream-navigation.js",
    "stream-view.js",
    "stream-panels.js",
    "stream-events.js",
  ];
  return files
    .map((f) =>
      execFileSync(
        "git",
        ["show", `${rev}:agents-plugin-tool/internal/wswhiteboard/assets/${f}`],
        { cwd: REPO_ROOT, encoding: "utf8" }
      )
    )
    .join("");
}

// Deterministic fake DOM + layout engine + task/slice scheduler for stream.js.
function createStreamWorld(options = {}) {
  let now = 0;
  let tid = 0;
  let rafId = 0;
  let timers = [];
  let rafs = [];
  let ios = [];
  let ros = [];
  let docListeners = {};
  let winListeners = {};
  let fetchRequests = [];
  let rowInsertions = new Map();
  let templateParses = [];
  let currentTaskId = 0;
  let taskParseCount = 0;
  let layoutDirty = false;
  let layoutsForced = 0;
  let scrollWrites = 0;

  function beginTask() {
    currentTaskId++;
    taskParseCount = 0;
  }

  function recordParse(topicName) {
    taskParseCount++;
    templateParses.push({ task: currentTaskId, topic: topicName, countInTask: taskParseCount });
  }

  class El {
    constructor(tag, attrs = {}) {
      this.tag = tag.toLowerCase();
      this.attrs = Object.assign({}, attrs);
      this.children = [];
      this.parentElement = null;
      this.parentNode = null;
      this.style = {
        _values: {},
        get minHeight() { return this._values.minHeight || ""; },
        set minHeight(v) {
          if (this._values.minHeight !== v) {
            this._values.minHeight = v;
            layoutDirty = true;
          }
        },
        get height() { return this._values.height || ""; },
        set height(v) {
          if (this._values.height !== v) {
            this._values.height = v;
            layoutDirty = true;
          }
        },
        get overflowAnchor() { return this._values.overflowAnchor || ""; },
        set overflowAnchor(v) { this._values.overflowAnchor = v; },
      };
      this.textContent = "";
      this.on = {};
      this.hidden = false;
      this._oy = "visible";
      this._scrollTop = 0;
      this._clientHeight = 0;
      this._baseHeight = undefined;
      this.content = this.tag === "template" ? new Fragment() : null;
      if ("hidden" in this.attrs) this.hidden = true;
      if (this.attrs.style) {
        const mh = this.attrs.style.match(/min-height:\s*(\d+)/);
        if (mh) this.style._values.minHeight = mh[1] + "px";
        const hh = this.attrs.style.match(/(?:^|;)\s*height:\s*(\d+)/);
        if (hh) this.style._values.height = hh[1] + "px";
      }
    }
    get id() { return this.attrs.id || ""; }
    set id(v) { this.attrs.id = v; }
    get className() { return this.attrs.class || ""; }
    set className(v) { this.attrs.class = v; }
    get tagName() { return this.tag.toUpperCase(); }
    get nodeType() { return 1; }
    get firstChild() { return this.children[0] || null; }
    get nextElementSibling() {
      if (!this.parentElement) return null;
      const kids = this.parentElement.children;
      return kids[kids.indexOf(this) + 1] || null;
    }
    get previousElementSibling() {
      if (!this.parentElement) return null;
      const kids = this.parentElement.children;
      return kids[kids.indexOf(this) - 1] || null;
    }
    get isConnected() {
      for (let p = this; p; p = p.parentElement) {
        if (p === html) return true;
      }
      return false;
    }
    get open() { return "open" in this.attrs; }
    set open(v) {
      if (v) this.attrs.open = "";
      else delete this.attrs.open;
      layoutDirty = true;
    }
    get scrollTop() { return this._scrollTop; }
    set scrollTop(v) {
      scrollWrites++;
      this._scrollTop = Math.max(0, v);
    }
    get clientHeight() {
      if (this._clientHeight) return this._clientHeight;
      return intrinsicHeight(this);
    }
    set clientHeight(v) { this._clientHeight = v; }
    get scrollHeight() { return intrinsicHeight(this); }
    get clientTop() { return 0; }
    get offsetHeight() { return this.getBoundingClientRect().height; }
    get classList() {
      const self = this;
      return {
        contains(c) { return (self.attrs.class || "").split(/\s+/).includes(c); },
        add(c) {
          const set = new Set((self.attrs.class || "").split(/\s+/).filter(Boolean));
          set.add(c);
          self.attrs.class = Array.from(set).join(" ");
        },
        remove(c) {
          const set = new Set((self.attrs.class || "").split(/\s+/).filter(Boolean));
          set.delete(c);
          self.attrs.class = Array.from(set).join(" ");
        },
        toggle(c, force) {
          const has = this.contains(c);
          const next = force !== undefined ? !!force : !has;
          if (next) this.add(c);
          else this.remove(c);
          return next;
        },
      };
    }
    hasAttribute(name) { return name in this.attrs; }
    getAttribute(name) { return name in this.attrs ? this.attrs[name] : null; }
    setAttribute(name, val) {
      this.attrs[name] = String(val);
      if (name === "hidden") this.hidden = true;
      if (name === "data-animation-paused" || name === "data-size") layoutDirty = true;
    }
    removeAttribute(name) {
      delete this.attrs[name];
      if (name === "hidden") this.hidden = false;
      if (name === "data-animation-paused" || name === "data-size") layoutDirty = true;
    }
    contains(n) {
      for (let p = n; p; p = p.parentElement) if (p === this) return true;
      return false;
    }
    remove() {
      if (this.parentNode) {
        const idx = this.parentNode.children.indexOf(this);
        if (idx >= 0) this.parentNode.children.splice(idx, 1);
        if (this.isConnected !== false || this.parentNode.nodeType === 1) layoutDirty = true;
        this.parentNode = null;
        this.parentElement = null;
      }
    }
    insertBefore(node, before) {
      const nodes = node instanceof Fragment ? node.children.slice() : [node];
      const wasLiveHistory = this.matches && this.matches(".history-live");
      const topicEl = wasLiveHistory ? this.closest(".topic") : null;
      const topicName = topicEl && topicEl.getAttribute("data-topic");
      for (const c of nodes) {
        c.remove();
        if (wasLiveHistory && c.matches && c.matches(".timeline-row") && topicName) {
          rowInsertions.set(topicName, (rowInsertions.get(topicName) || 0) + 1);
        }
      }
      const idx = before ? this.children.indexOf(before) : this.children.length;
      this.children.splice(idx < 0 ? this.children.length : idx, 0, ...nodes);
      for (const c of nodes) {
        c.parentNode = this;
        c.parentElement = this.nodeType === 1 ? this : null;
      }
      if (this.nodeType === 1 && (this.isConnected || this.closest(".topic"))) layoutDirty = true;
      return node;
    }
    appendChild(node) { return this.insertBefore(node, null); }
    cloneNode(deep) {
      const n = new El(this.tag, Object.assign({}, this.attrs));
      n.textContent = this.textContent;
      n.hidden = this.hidden;
      n._baseHeight = this._baseHeight;
      n.style._values = Object.assign({}, this.style._values);
      if (deep) {
        for (const c of this.children) n.appendChild(c.cloneNode(true));
        if (this.content) {
          n.content = new Fragment();
          for (const c of this.content.children) n.content.appendChild(c.cloneNode(true));
        }
      }
      return n;
    }
    matches(sel) {
      return sel.split(",").some((part) => matchOne(this, part.trim()));
    }
    closest(sel) {
      for (let p = this; p && p.nodeType === 1; p = p.parentElement) {
        if (p.matches(sel)) return p;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children) {
          if (c.nodeType === 1 && c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    addEventListener(type, fn) { (this.on[type] = this.on[type] || []).push(fn); }
    removeEventListener(type, fn) {
      const l = this.on[type] || [];
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    }
    dispatchEvent(e) {
      e.target = this;
      for (let p = this; p; p = e.bubbles ? p.parentElement : null) {
        for (const fn of (p.on[e.type] || []).slice()) fn(e);
      }
    }
    checkVisibility() {
      if (this.tag === "template" || this.hidden) return false;
      const t = this.closest(".topic");
      if (t && t.getAttribute("data-size") === "fold") return false;
      return this.isConnected;
    }
    getClientRects() {
      const r = this.getBoundingClientRect();
      return r.height > 0 && r.width > 0 ? [r] : [];
    }
    getBoundingClientRect() {
      if (!this.isConnected) return { top: 0, bottom: 0, height: 0, left: 0, right: 0, width: 0 };
      if (layoutDirty) {
        layoutsForced++;
        layoutDirty = false;
      }
      return measureRect(this);
    }
  }

  class Fragment {
    constructor() { this.children = []; }
    get nodeType() { return 11; }
    get tagName() { return "#DOCUMENT-FRAGMENT"; }
    get firstChild() { return this.children[0] || null; }
    insertBefore(node, before) {
      const nodes = node instanceof Fragment ? node.children.slice() : [node];
      for (const c of nodes) c.remove();
      const idx = before ? this.children.indexOf(before) : this.children.length;
      this.children.splice(idx < 0 ? this.children.length : idx, 0, ...nodes);
      for (const c of nodes) {
        c.parentNode = this;
        c.parentElement = null;
      }
      return node;
    }
    appendChild(node) { return this.insertBefore(node, null); }
    cloneNode(deep) {
      const f = new Fragment();
      if (deep) for (const c of this.children) f.appendChild(c.cloneNode(true));
      return f;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children) {
          if (c.nodeType === 1 && c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  }

  function matchOne(el, sel) {
    if (!sel || sel === "*") return true;
    // Strip leading ":scope > " if simple child check isn't needed for this test harness
    sel = sel.replace(/^:scope\s*>\s*/, "");
    // Support descendant combinator "a b" and direct child "a > b"
    if (sel.includes(" > ")) {
      const parts = sel.split(/\s*>\s*/);
      return matchSimple(el, parts[parts.length - 1]) &&
        el.parentElement &&
        matchSimple(el.parentElement, parts.slice(0, -1).join(" > "));
    }
    if (/\s+/.test(sel)) {
      const parts = sel.trim().split(/\s+/);
      if (!matchSimple(el, parts[parts.length - 1])) return false;
      let p = el.parentElement;
      for (let i = parts.length - 2; i >= 0; i--) {
        while (p && !matchSimple(p, parts[i])) p = p.parentElement;
        if (!p) return false;
        p = p.parentElement;
      }
      return true;
    }
    return matchSimple(el, sel);
  }

  function matchSimple(el, sel) {
    let s = sel;
    const tagM = s.match(/^[a-zA-Z0-9_-]+/);
    if (tagM) {
      if (el.tag !== tagM[0].toLowerCase()) return false;
      s = s.slice(tagM[0].length);
    }
    while (s.length) {
      if (s[0] === ".") {
        const m = s.slice(1).match(/^[a-zA-Z0-9_-]+/);
        if (!m || !el.classList.contains(m[0])) return false;
        s = s.slice(1 + m[0].length);
      } else if (s[0] === "#") {
        const m = s.slice(1).match(/^[a-zA-Z0-9_-]+/);
        if (!m || el.id !== m[0]) return false;
        s = s.slice(1 + m[0].length);
      } else if (s[0] === "[") {
        const end = s.indexOf("]");
        if (end < 0) return false;
        const expr = s.slice(1, end);
        const eq = expr.indexOf("=");
        if (eq < 0) {
          if (!el.hasAttribute(expr)) return false;
        } else {
          const k = expr.slice(0, eq);
          const v = expr.slice(eq + 1).replace(/^["']|["']$/g, "");
          if (el.getAttribute(k) !== v) return false;
        }
        s = s.slice(end + 1);
      } else if (s.startsWith(":not(")) {
        const end = s.indexOf(")");
        if (end < 0) return false;
        if (matchSimple(el, s.slice(5, end))) return false;
        s = s.slice(end + 1);
      } else {
        return false;
      }
    }
    return true;
  }

  function intrinsicHeight(el) {
    if (!el || el.nodeType !== 1 || el.tag === "template" || el.hidden) return 0;
    const minH = parseFloat(el.style.minHeight) || 0;
    if (el._baseHeight !== undefined) return Math.max(minH, el._baseHeight);
    if (el.matches(".timeline-row")) return Math.max(minH, +(el.getAttribute("data-height") || 40));
    if (el.matches(".wb-entry") && !el.children.length) return Math.max(minH, +(el.getAttribute("data-height") || (el.parentElement && el.parentElement.getAttribute("data-height")) || 40));
    if (el.matches(".wb-topic-placeholder")) return Math.max(minH, +(el.getAttribute("data-height") || 44));
    if (el.matches(".history-gap")) return Math.max(minH, 28);
    if (el.matches(".tophead")) return Math.max(minH, 40);
    let sum = 0;
    for (const c of el.children) sum += intrinsicHeight(c);
    return Math.max(minH, sum);
  }

  function measureRect(el) {
    if (el.tag === "template" || el.hidden) {
      return { top: 0, bottom: 0, height: 0, left: 0, right: 0, width: 0 };
    }
    if (el === bcol) {
      return { top: 0, bottom: bcol._clientHeight, height: bcol._clientHeight, left: 0, right: 600, width: 600 };
    }
    let y = 0;
    let found = false;
    function walk(node, offsetY) {
      if (node === el) {
        y = offsetY;
        found = true;
        return;
      }
      if (node.tag === "template" || node.hidden) return;
      let cur = offsetY;
      for (const c of node.children) {
        if (c === el) {
          y = cur;
          found = true;
          return;
        }
        walk(c, cur);
        if (found) return;
        cur += intrinsicHeight(c);
      }
    }
    walk(bcol, 0);
    const top = y - bcol._scrollTop;
    const h = el.clientHeight || intrinsicHeight(el);
    return { top, bottom: top + h, height: h, left: 0, right: 600, width: 600 };
  }

  // Minimal HTML fragment parser for test fixtures and template.innerHTML
  function parseHTML(html) {
    const root = new Fragment();
    const stack = [root];
    const re = /<\/?([a-zA-Z0-9-]+)([^>]*)>|([^<]+)/g;
    let m;
    while ((m = re.exec(html))) {
      if (m[3]) {
        const parent = stack[stack.length - 1];
        if (parent) parent.textContent = (parent.textContent || "") + m[3];
        continue;
      }
      const tag = m[1].toLowerCase();
      if (m[0][1] === "/") {
        const closed = stack.pop();
        if (closed && closed.tag === "template") {
          closed.content = new Fragment();
          for (const c of closed.children.slice()) closed.content.appendChild(c);
        }
        continue;
      }
      const attrs = {};
      for (const am of m[2].matchAll(/([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g)) {
        attrs[am[1]] = am[2] !== undefined ? am[2] : am[3] !== undefined ? am[3] : am[4] !== undefined ? am[4] : "";
      }
      const el = new El(tag, attrs);
      stack[stack.length - 1].appendChild(el);
      stack.push(el);
    }
    return root;
  }

  const html = new El("html");
  const body = html.appendChild(new El("body"));
  const bcol = body.appendChild(new El("div", { id: "bcol" }));
  bcol._oy = "auto";
  bcol._clientHeight = options.viewportHeight || 600;
  const board = bcol.appendChild(new El("div", { id: "r-board" }));

  const doc = {
    documentElement: html,
    body,
    scrollingElement: bcol,
    hidden: false,
    activeElement: null,
    createElement(tag) {
      const el = new El(tag);
      if (el.tag === "template") {
        Object.defineProperty(el, "innerHTML", {
          set(markup) {
            const parsed = parseHTML(markup);
            el.content = parsed;
            const sec = parsed.querySelector("section.topic");
            if (sec) recordParse(sec.getAttribute("data-topic") || "");
          },
        });
      }
      return el;
    },
    importNode(node, deep) {
      return node.cloneNode(!!deep);
    },
    querySelectorAll(sel) { return html.querySelectorAll(sel); },
    querySelector(sel) { return html.querySelector(sel); },
    getElementById(id) { return html.querySelector('[id="' + id + '"]'); },
    addEventListener(type, fn) { (docListeners[type] = docListeners[type] || []).push(fn); },
    removeEventListener(type, fn) {
      const l = docListeners[type] || [];
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    },
  };

  class IO {
    constructor(cb, opt = {}) {
      this.cb = cb;
      this.opt = opt;
      this.obs = new Set();
      ios.push(this);
    }
    observe(node) { this.obs.add(node); }
    unobserve(node) { this.obs.delete(node); }
    disconnect() { this.obs.clear(); }
  }

  class RO {
    constructor(cb) { this.cb = cb; this.obs = []; ros.push(this); }
    observe(node) { this.obs.push(node); }
    disconnect() { this.obs = []; }
  }

  const sandbox = {
    BOARD: "",
    BODY_CLASS: "",
    document: doc,
    IntersectionObserver: IO,
    ResizeObserver: RO,
    CustomEvent: function CustomEvent(type, opt) {
      this.type = type;
      Object.assign(this, opt || {});
    },
    performance: { now: () => now },
    matchMedia: () => ({ matches: false }),
    getComputedStyle: (el) => ({
      overflowY: el === bcol ? bcol._oy : "visible",
      position: "static",
      top: "0px",
      height: "0px",
      scrollPaddingTop: "0px",
      transform: "none",
    }),
    setTimeout(fn, ms) {
      const id = ++tid;
      timers.push({ id, at: now + (ms || 0), fn });
      return id;
    },
    clearTimeout(id) {
      timers = timers.filter((t) => t.id !== id);
    },
    requestAnimationFrame(fn) {
      const id = ++rafId;
      rafs.push({ id, fn });
      return id;
    },
    cancelAnimationFrame(id) {
      rafs = rafs.filter((r) => r.id !== id);
    },
    addEventListener(type, fn) { (winListeners[type] = winListeners[type] || []).push(fn); },
    removeEventListener(type, fn) {
      const l = winListeners[type] || [];
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    },
    wbHistoryFetch(query) {
      return new Promise((resolve, reject) => fetchRequests.push({ query, resolve, reject }));
    },
    console,
    Map,
    Set,
    WeakSet,
    WeakMap,
    Array,
    Math,
    Object,
    Promise,
    JSON,
    parseFloat,
    encodeURIComponent,
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(loadWhiteboardStreamSource(), sandbox, { filename: "stream.js" });

  function flushMicrotasks() {
    let p = Promise.resolve();
    for (let i = 0; i < 20; i++) p = p.then(() => {});
    return p;
  }

  function parseMarginPx(opt) {
    const raw = (opt && opt.rootMargin) || "0px";
    const m = String(raw).match(/-?\d+/);
    return m ? parseInt(m[0], 10) : 0;
  }

  // Simulate realistic browser IntersectionObserver delivery (templates never intersect).
  function deliverObservers() {
    beginTask();
    for (const io of ios.slice()) {
      const margin = parseMarginPx(io.opt);
      const entries = [];
      for (const node of Array.from(io.obs)) {
        if (!node.isConnected) continue;
        // Real browser IO never intersects display:none <template> boxes
        if (node.tag === "template") continue;
        const r = measureRect(node);
        const visible = r.height > 0 && r.bottom >= -margin && r.top <= bcol._clientHeight + margin;
        const top = Math.max(0, r.top);
        const bottom = Math.min(bcol._clientHeight, r.bottom);
        const ratio = r.height > 0 && bottom > top ? (bottom - top) / r.height : 0;
        entries.push({ target: node, isIntersecting: visible, intersectionRatio: visible ? Math.max(ratio, 0.01) : 0, boundingClientRect: r });
      }
      if (entries.length) io.cb(entries);
    }
  }

  async function stepOneSlice() {
    if (rafs.length) {
      beginTask();
      const batch = rafs.splice(0, 1);
      for (const r of batch) r.fn(now);
      await flushMicrotasks();
      return true;
    }
    if (timers.length) {
      timers.sort((a, b) => a.at - b.at || a.id - b.id);
      const t = timers.shift();
      now = Math.max(now, t.at);
      beginTask();
      t.fn();
      await flushMicrotasks();
      return true;
    }
    return false;
  }

  async function runAllSlices(limit = 50) {
    let count = 0;
    while (count < limit && (rafs.length || timers.length)) {
      await stepOneSlice();
      count++;
    }
    return count;
  }

  return {
    sandbox,
    doc,
    html,
    bcol,
    board,
    ios,
    fetchRequests,
    rowInsertions,
    templateParses,
    parseHTML,
    beginTask,
    deliverObservers,
    flushMicrotasks,
    stepOneSlice,
    runAllSlices,
    scrollTo(top) {
      bcol._scrollTop = Math.max(0, top);
      deliverObservers();
    },
    fireVisibilityChange(hidden) {
      doc.hidden = hidden;
      beginTask();
      for (const fn of (docListeners.visibilitychange || []).slice()) fn({ type: "visibilitychange" });
    },
    setPaused(paused) {
      if (paused) html.setAttribute("data-animation-paused", "");
      else html.removeAttribute("data-animation-paused");
    },
    stats() {
      const byTask = new Map();
      for (const p of templateParses) {
        byTask.set(p.task, (byTask.get(p.task) || 0) + 1);
      }
      return {
        layoutsForced,
        scrollWrites,
        rowInsertions: Object.fromEntries(rowInsertions),
        totalParses: templateParses.length,
        maxParsesInOneTask: Math.max(0, ...byTask.values()),
        byTask: Object.fromEntries(byTask),
        watchedTags: ios.flatMap((io) => Array.from(io.obs).map((n) => n.tagName)),
      };
    },
    resetCounters() {
      layoutsForced = 0;
      scrollWrites = 0;
      rowInsertions.clear();
      templateParses.length = 0;
    },
  };
}

function makeRows(prefix, count, rowHeight = 40) {
  let out = "";
  for (let i = 1; i <= count; i++) {
    out += `<div class="timeline-row" data-row="${prefix}-r${i}" data-count="1" data-from="10:00" data-to="10:01" data-height="${rowHeight}"><article class="wb-entry agent" id="${prefix}-e${i}" data-entry="${prefix}-e${i}">line</article></div>`;
  }
  return out;
}

function makeTopic(name, { lazy = false, gapRows = 8, rowHeight = 350, anchorHeight = 50, bodyHeight = 200 } = {}) {
  const rows = lazy ? "" : makeRows(name, gapRows, rowHeight);
  return `<section class="topic" id="t-${name}" data-topic="${name}" data-th="h-${name}">` +
    `<div class="tophead"><span>${name}</span></div>` +
    `<div class="tdoc" data-height="${bodyHeight}" style="min-height:${bodyHeight}px"></div>` +
    `<div class="topic-stream"><div class="wb-history" data-history="${name}"><div class="history-live">` +
    `<div class="history-gap"${lazy ? " data-lazy" : ""} data-count="${gapRows}" data-from="10:00" data-to="10:01">` +
    `<span class="gap-gutter"></span><span class="gap-main"><span class="gap-info"><span class="gap-label"></span><span class="gap-range"></span></span>` +
    `<span class="gap-actions"><button data-load="up">up</button><button data-load="down" hidden>down</button></span></span>` +
    `<template data-history-gap>${rows}</template></div>` +
    `<div class="timeline-row" data-row="${name}-anchor" data-height="${anchorHeight}"><article class="wb-entry agent" id="${name}-anchor" data-entry="${name}-anchor">latest</article></div>` +
    `</div></div></div></section>`;
}

test("1. progressBatch with offscreen topics inserts no rows for them and forces at most 1 layout per round", async () => {
  const w = createStreamWorld({ viewportHeight: 600 });
  // 1 visible topic filling viewport (height > 600) + 12 non-lazy offscreen topics below viewport & 800px band
  let html = makeTopic("vis0", { lazy: false, gapRows: 4, rowHeight: 350, bodyHeight: 700 });
  for (let i = 1; i <= 12; i++) {
    html += makeTopic(`off${i}`, { lazy: false, gapRows: 8, rowHeight: 350, bodyHeight: 800 });
  }
  w.board.appendChild(w.parseHTML(html));
  w.resetCounters();
  w.beginTask();
  w.sandbox.wbHistory.init(w.board);

  const st = w.stats();
  assert.ok((st.rowInsertions.vis0 || 0) >= 1, "visible topic should fill initial rows");
  for (let i = 1; i <= 12; i++) {
    assert.equal(st.rowInsertions[`off${i}`] || 0, 0, `offscreen topic off${i} must not receive speculative row insertions`);
  }
  assert.ok(st.layoutsForced <= 2, `init + 1 progressBatch round must not force multiple per-topic/per-round layouts (got ${st.layoutsForced})`);
});

test("2. several topics revealed in one frame parse their hydrateWith templates in separate slices, not in one task", async () => {
  const w = createStreamWorld({ viewportHeight: 2000 });
  const names = ["t1", "t2", "t3", "t4"];
  const html = names.map((n) => makeTopic(n, { lazy: true, gapRows: 4, rowHeight: 300, bodyHeight: 100 })).join("");
  w.board.appendChild(w.parseHTML(html));
  w.sandbox.wbHistory.init(w.board);
  w.resetCounters();

  // Reveal all 4 topics in one IntersectionObserver delivery frame
  w.deliverObservers();
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 1, "batched into one fetch");

  // Resolve all 4 topics in one microtask response
  const fullTopics = names.map((n) => ({
    name: n,
    html: makeTopic(n, { lazy: false, gapRows: 4, rowHeight: 300, bodyHeight: 100 }),
  }));
  w.beginTask();
  w.fetchRequests[0].resolve(fullTopics);
  await w.flushMicrotasks();

  const afterFirstTask = w.stats();
  assert.ok(afterFirstTask.maxParsesInOneTask <= 1, `expected at most 1 template parse per task, got ${afterFirstTask.maxParsesInOneTask}`);
  assert.ok(afterFirstTask.totalParses < 4, `expected remaining topics to defer to later slices, parsed ${afterFirstTask.totalParses}/4 in first task`);

  await w.runAllSlices();
  const finalStats = w.stats();
  assert.equal(finalStats.maxParsesInOneTask, 1, `expected every slice to parse at most 1 topic (byTask=${JSON.stringify(finalStats.byTask)})`);
  assert.equal(finalStats.totalParses, 4, "all 4 revealed topics should eventually hydrate");
});

test("3. trailing lazy topic placeholder hydrates only when its rendered host enters the band as reader scrolls down, and once", async () => {
  const w = createStreamWorld({ viewportHeight: 600 });
  // Tall open topics above (> 2400px total) + trailing deferred lazy template at bottom
  const html =
    makeTopic("top1", { lazy: false, gapRows: 2, rowHeight: 300, bodyHeight: 1000 }) +
    makeTopic("top2", { lazy: false, gapRows: 2, rowHeight: 300, bodyHeight: 1000 }) +
    makeTopic("top3", { lazy: false, gapRows: 2, rowHeight: 300, bodyHeight: 1000 }) +
    `<template data-history-topic="trailing_closed" data-lazy></template>`;
  w.board.appendChild(w.parseHTML(html));
  w.sandbox.wbHistory.init(w.board);
  await w.runAllSlices();

  // Never watch the <template> element itself
  const st0 = w.stats();
  assert.ok(!st0.watchedTags.includes("TEMPLATE"), "band watcher must watch rendered host, never <template>");

  const tpl = w.board.querySelector('template[data-history-topic="trailing_closed"]');
  assert.ok(tpl, "deferred template exists");
  const placeholder = w.board.querySelector('.wb-topic-placeholder[data-history-placeholder="trailing_closed"]');
  assert.ok(placeholder, "rendered placeholder host inserted for deferred template");
  assert.ok(placeholder.querySelector(".spin"), "placeholder contains .spin element");

  // Initial delivery at scrollTop=0: trailing host is > 3000px down, well outside 800px band
  w.deliverObservers();
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 0, "trailing placeholder must not hydrate before entering band");

  // Scroll partway (still > 800px away from trailing bottom)
  w.scrollTo(400);
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 0, "must stay unhydrated while still outside 800px band");

  // Scroll down so trailing placeholder enters the 800px band
  const targetTop = Math.max(0, placeholder.getBoundingClientRect().top + w.bcol.scrollTop - 600 - 400);
  w.scrollTo(targetTop);
  await w.flushMicrotasks();

  assert.equal(w.fetchRequests.length, 1, "trailing placeholder must hydrate once its rendered host enters the band");
  assert.match(w.fetchRequests[0].query, /name=trailing_closed/);
  assert.equal(placeholder.getAttribute("data-loading"), "1", "placeholder sets data-loading while hydrating");

  w.fetchRequests[0].resolve([{
    name: "trailing_closed",
    html: makeTopic("trailing_closed", { lazy: false, gapRows: 3, rowHeight: 200, bodyHeight: 100 }),
  }]);
  await w.flushMicrotasks();
  await w.runAllSlices();

  assert.equal(tpl.hasAttribute("data-lazy"), false, "deferred template populated and unmarked lazy");
  assert.ok(tpl.content.querySelector('section.topic[data-topic="trailing_closed"]'), "hydrated section stored inside slot");

  // Scrolling further / re-delivering observers must NOT re-hydrate the same topic
  w.scrollTo(targetTop + 200);
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 1, "trailing lazy topic must hydrate only once");
});

test("4. a topic WINDOW_PX fill spreads its rounds over slices without loading rows beyond WINDOW_PX", async () => {
  const w = createStreamWorld({ viewportHeight: 800 });
  // Anchor is 50px + 60 small 25px gap rows (1550px total > WINDOW_PX=1000).
  // One round takes max 32 rows (50 + 32*25 = 850px < 1000), requiring a second round (6 more rows = 1000px).
  const html = makeTopic("many", { lazy: false, gapRows: 60, rowHeight: 25, anchorHeight: 50, bodyHeight: 40 });
  w.board.appendChild(w.parseHTML(html));
  w.resetCounters();
  w.beginTask();
  w.sandbox.wbHistory.init(w.board);

  const hist = w.board.querySelector('.wb-history[data-history="many"]');
  const liveRowsAfterInit = hist.querySelectorAll(".timeline-row").length;
  const stInit = w.stats();
  assert.ok(liveRowsAfterInit > 1 && liveRowsAfterInit <= 33, `Slice 1 must take one <=32-row round (got ${liveRowsAfterInit - 1} gap rows)`);
  assert.ok(stInit.layoutsForced <= 2, `Slice 1 must force at most 1 progress layout (got ${stInit.layoutsForced})`);
  assert.equal(hist._wbHistoryFilling, true, "history should remain filling until remaining WINDOW_PX slices complete");

  await w.runAllSlices();
  const finalRows = hist.querySelectorAll(".timeline-row").length;
  const remainingGapRows = hist.querySelector("template[data-history-gap]").content.children.length;
  // Anchor is 50px + 38 rows * 25px = 1000px === WINDOW_PX
  assert.equal(finalRows, 39, "must load exactly enough whole rows to reach WINDOW_PX=1000 without loading rows beyond it");
  assert.equal(remainingGapRows, 22, "remaining 22 rows beyond WINDOW_PX stay inert in gap");
  assert.equal(hist._wbHistoryFilling, false, "filling marks done once WINDOW_PX reached");
});

test("5. session reset and teardown cancel queued slices cleanly with no stale writes", async () => {
  // 5a: hydrate slices cancelled by reset
  const w1 = createStreamWorld({ viewportHeight: 2000 });
  const names = ["a", "b", "c"];
  w1.board.appendChild(w1.parseHTML(names.map((n) => makeTopic(n, { lazy: true, gapRows: 4, rowHeight: 300 })).join("")));
  w1.sandbox.wbHistory.init(w1.board);
  w1.deliverObservers();
  await w1.flushMicrotasks();
  w1.beginTask();
  w1.fetchRequests[0].resolve(names.map((n) => ({ name: n, html: makeTopic(n, { lazy: false, gapRows: 4, rowHeight: 300 }) })));
  await w1.flushMicrotasks();

  const beforeResetParses = w1.stats().totalParses;
  assert.equal(beforeResetParses, 1, "only first topic parsed before reset");
  if (typeof w1.sandbox.wbHistory.reset === "function") w1.sandbox.wbHistory.reset();
  w1.board.children.slice().forEach((c) => c.remove());

  await w1.runAllSlices();
  assert.equal(w1.stats().totalParses, beforeResetParses, "queued hydrate slices must not run after reset/teardown");

  // 5b: progressBatch WINDOW_PX slices cancelled by reset & paused/hidden states
  const w2 = createStreamWorld({ viewportHeight: 800 });
  w2.board.appendChild(w2.parseHTML(makeTopic("slow", { lazy: false, gapRows: 60, rowHeight: 25, anchorHeight: 50, bodyHeight: 40 })));
  w2.beginTask();
  w2.sandbox.wbHistory.init(w2.board);
  w2.resetCounters();

  // Pause via data-animation-paused before advancing slices: must not insert rows while paused
  w2.setPaused(true);
  await w2.stepOneSlice();
  await w2.stepOneSlice();
  assert.equal(w2.stats().rowInsertions.slow || 0, 0, "queued slices must not mutate DOM while animation-paused");

  // Reset while paused, then unpause & drain everything: still zero stale writes
  if (typeof w2.sandbox.wbHistory.reset === "function") w2.sandbox.wbHistory.reset();
  w2.board.children.slice().forEach((c) => c.remove());
  w2.setPaused(false);
  await w2.runAllSlices();
  assert.equal(w2.stats().rowInsertions.slow || 0, 0, "reset cancels paused slices cleanly with zero stale writes");
});

test("6. in-place session swap (resetSessionDoc wiring + retained #r-board same-named topic) blocks stale queued writes", async () => {
  // 6a: Real dashboard-session-reset.js resetSession()/resetSessionDoc() wiring calls wbHistory.reset()
  const w1 = createStreamWorld({ viewportHeight: 2000 });
  const resetSrc = readAssetSource("wsdashboard", "dashboard-session-reset.js");
  const resetFnStart = resetSrc.indexOf("  function resetSession()");
  const resetFnEnd = resetSrc.indexOf("  function resetSessionCommands()");
  const docFnStart = resetSrc.indexOf("  function resetSessionDoc()");
  const docFnEnd = resetSrc.indexOf("  function resetSessionComposer()");
  assert.ok(resetFnStart >= 0 && resetFnEnd > resetFnStart && docFnStart >= 0 && docFnEnd > docFnStart, "dashboard-session-reset functions must exist");

  const sessionResetSandbox = {
    window: w1.sandbox,
    sessionEpoch: 0,
    sessionResetHooks: [],
    topicNear: {},
    q: () => [],
    $: () => null,
    sessionDispose: () => {},
    sessionRun: () => {},
    resetSessionComposer: () => {},
    resetSessionCommands: () => {},
    resetSessionState: () => {},
    cancelAnimationFrame: () => {},
  };
  vm.createContext(sessionResetSandbox);
  vm.runInContext(
    resetSrc.slice(resetFnStart, resetFnEnd) + "\n" + resetSrc.slice(docFnStart, docFnEnd),
    sessionResetSandbox,
    { filename: "dashboard-session-reset.js" }
  );

  w1.board.appendChild(w1.parseHTML(makeTopic("t1", { lazy: true, gapRows: 4, rowHeight: 300 }) + makeTopic("t2", { lazy: true, gapRows: 4, rowHeight: 300 })));
  w1.sandbox.wbHistory.init(w1.board);
  w1.deliverObservers();
  await w1.flushMicrotasks();
  w1.fetchRequests[0].resolve([
    { name: "t1", html: makeTopic("t1", { lazy: false, gapRows: 4, rowHeight: 300 }) },
    { name: "t2", html: makeTopic("t2", { lazy: false, gapRows: 4, rowHeight: 300 }) },
  ]);
  await w1.flushMicrotasks();

  // Trigger real resetSession() from dashboard-session-reset.js, then swap Session B same-named t2 onto retained #r-board.
  sessionResetSandbox.resetSession();
  assert.equal(sessionResetSandbox.sessionEpoch, 1, "resetSession ran cleanly");
  w1.board.children.slice().forEach((c) => c.remove());
  w1.board.appendChild(w1.parseHTML(makeTopic("t2", { lazy: true, gapRows: 2, rowHeight: 200 })));
  const bHistAfterReset = w1.board.querySelector('.wb-history[data-history="t2"]');
  bHistAfterReset.setAttribute("data-sentinel", "sessionB");
  w1.resetCounters();

  await w1.runAllSlices();
  assert.equal(bHistAfterReset.getAttribute("data-sentinel"), "sessionB", "Session B node untouched");
  assert.ok(bHistAfterReset.querySelector(".history-gap[data-lazy]"), "Session B t2 stays lazy; Session A hydration must not land");
  assert.equal(w1.stats().rowInsertions.t2 || 0, 0, "zero Session A rows inserted into Session B t2");

  // 6b: Defense-in-depth without explicit reset — retained #r-board swapped with same-named topic t2
  const w2 = createStreamWorld({ viewportHeight: 2000 });
  w2.board.appendChild(w2.parseHTML(["t1", "t2", "t3"].map((n) => makeTopic(n, { lazy: true, gapRows: 4, rowHeight: 300 })).join("")));
  w2.sandbox.wbHistory.init(w2.board);
  w2.deliverObservers();
  await w2.flushMicrotasks();
  w2.fetchRequests[0].resolve(["t1", "t2", "t3"].map((n) => ({ name: n, html: makeTopic(n, { lazy: false, gapRows: 4, rowHeight: 300 }) })));
  await w2.flushMicrotasks();

  const parsesAfterSlice1 = w2.stats().totalParses;
  assert.equal(parsesAfterSlice1, 1, "only t1 parsed in initial hydrate slice");

  // Swap Session B onto retained w2.board WITHOUT calling wbHistory.reset()
  w2.board.children.slice().forEach((c) => c.remove());
  w2.board.appendChild(w2.parseHTML(makeTopic("t2", { lazy: true, gapRows: 3, rowHeight: 200 })));
  const bNode = w2.board.querySelector('.wb-history[data-history="t2"]');
  bNode.setAttribute("data-sentinel", "sessionB-unreset");
  w2.resetCounters();

  await w2.runAllSlices();
  assert.equal(w2.stats().totalParses, 0, "disconnected Session A targets are skipped before template parsing");
  assert.equal(bNode.getAttribute("data-sentinel"), "sessionB-unreset", "Session B node must not be replaced by Session A queued hydration");
  assert.ok(bNode.querySelector(".history-gap[data-lazy]"), "Session B lazy gap must remain untouched");
  assert.equal(w2.stats().rowInsertions.t2 || 0, 0, "zero stale Session A row insertions into Session B t2");
});

test("7. multiple minHeight-reserved histories clear reservations in one batched layout boundary", async () => {
  function runReservedBatch(topicCount) {
    const w = createStreamWorld({ viewportHeight: 5000 });
    const parts = [];
    for (let i = 1; i <= topicCount; i++) {
      // Reserved minHeight=400 on .history-live, actual content=1 gap row (60px) + anchor (50px) = 110px
      const raw = makeTopic(`m${i}`, { lazy: false, gapRows: 1, rowHeight: 60, anchorHeight: 50, bodyHeight: 80 });
      parts.push(raw.replace('<div class="history-live">', '<div class="history-live" style="min-height:400px">'));
    }
    w.board.appendChild(w.parseHTML(parts.join("")));
    for (const h of w.board.querySelectorAll(".wb-history")) h._wbHistoryReserved = true;
    w.resetCounters();
    w.beginTask();
    w.sandbox.wbHistory.init(w.board);
    return { w, stats: w.stats() };
  }

  const single = runReservedBatch(1);
  const six = runReservedBatch(6);

  for (let i = 1; i <= 6; i++) {
    const live = six.w.board.querySelector(`.topic[data-topic="m${i}"] .history-live`);
    assert.equal(live.style.minHeight, "", `m${i} minHeight reservation must be cleared`);
    assert.equal(six.stats.rowInsertions[`m${i}`], 1, `m${i} should insert its gap row`);
  }
  assert.equal(
    six.stats.layoutsForced,
    single.stats.layoutsForced,
    `clearing ${6} reserved histories must not add per-topic layout read/write cycles (single=${single.stats.layoutsForced}, six=${six.stats.layoutsForced})`
  );
  assert.ok(six.stats.layoutsForced <= 3, `batched reservation cleanup must stay O(1) <=3 layouts total (got ${six.stats.layoutsForced})`);

  // Also check hydrateSections.clearLoading with multiple reserved lazy sections in one batch
  const wHyd = createStreamWorld({ viewportHeight: 5000 });
  const names = ["h1", "h2", "h3", "h4", "h5"];
  const hydHtml = names.map((n) => makeTopic(n, { lazy: true, gapRows: 2, rowHeight: 50, bodyHeight: 60 })
    .replace('<div class="history-live">', '<div class="history-live" style="min-height:500px">')).join("");
  wHyd.board.appendChild(wHyd.parseHTML(hydHtml));
  for (const h of wHyd.board.querySelectorAll(".wb-history")) h._wbHistoryReserved = true;
  wHyd.sandbox.wbHistory.init(wHyd.board);
  wHyd.deliverObservers();
  await wHyd.flushMicrotasks();
  assert.equal(wHyd.fetchRequests.length, 1);
  wHyd.resetCounters();
  wHyd.beginTask();
  wHyd.fetchRequests[0].resolve(names.map((n) => ({
    name: n,
    html: makeTopic(n, { lazy: false, gapRows: 1, rowHeight: 50, bodyHeight: 60 }),
  })));
  await wHyd.flushMicrotasks();
  const clearBefore = wHyd.stats().layoutsForced;
  await wHyd.runAllSlices();
  const clearAfter = wHyd.stats().layoutsForced;
  for (const n of names) {
    assert.equal(wHyd.board.querySelector(`.topic[data-topic="${n}"] .history-live`).style.minHeight, "", `${n} minHeight cleared after hydration`);
  }
  // 4 deferred topics across 4 slices + clearLoading (~2 layouts per slice: readyHeight + apply)
  assert.ok(clearAfter - clearBefore <= 9, `batched hydrate slices + clearLoading across 5 sections must stay <=9 layouts (delta=${clearAfter - clearBefore})`);
});

test("8. scrollTop compensates for growth and minHeight shrink above the reading anchor", async () => {
  // 8a: Topics above reading anchor shrink when oversized minHeight reservation clears
  const wShrink = createStreamWorld({ viewportHeight: 600 });
  const above1 = makeTopic("above1", { lazy: false, gapRows: 1, rowHeight: 40, anchorHeight: 50, bodyHeight: 50 })
    .replace('<div class="history-live">', '<div class="history-live" style="min-height:350px">');
  const above2 = makeTopic("above2", { lazy: false, gapRows: 1, rowHeight: 40, anchorHeight: 50, bodyHeight: 50 })
    .replace('<div class="history-live">', '<div class="history-live" style="min-height:350px">');
  const reader = makeTopic("reader", { lazy: false, gapRows: 0, rowHeight: 40, anchorHeight: 80, bodyHeight: 200 });
  wShrink.board.appendChild(wShrink.parseHTML(above1 + above2 + reader));
  for (const name of ["above1", "above2"]) {
    wShrink.board.querySelector(`.wb-history[data-history="${name}"]`)._wbHistoryReserved = true;
  }

  const anchorRow = wShrink.board.querySelector("#reader-anchor");
  const initialAnchorDocTop = anchorRow.getBoundingClientRect().top;
  const startScroll = initialAnchorDocTop - 160;
  wShrink.bcol._scrollTop = startScroll;
  const rectBefore = anchorRow.getBoundingClientRect().top;

  wShrink.resetCounters();
  wShrink.sandbox.wbHistory.init(wShrink.board);
  wShrink.deliverObservers();
  await wShrink.runAllSlices();

  const rectAfter = anchorRow.getBoundingClientRect().top;
  assert.equal(wShrink.board.querySelector('.topic[data-topic="above1"] .history-live').style.minHeight, "", "above1 reservation cleared");
  assert.equal(wShrink.board.querySelector('.topic[data-topic="above2"] .history-live').style.minHeight, "", "above2 reservation cleared");
  assert.ok(wShrink.bcol.scrollTop < startScroll, `scrollTop must decrease when above reservations shrink (before=${startScroll}, after=${wShrink.bcol.scrollTop})`);
  assert.ok(wShrink.stats().scrollWrites >= 1, "kit.keep must adjust scrollTop");
  assert.ok(Math.abs(rectAfter - rectBefore) < 1, `reading anchor viewport position preserved after shrink (before=${rectBefore}, after=${rectAfter})`);

  // 8b: Topics above reading anchor grow when historical rows are revealed
  const wGrow = createStreamWorld({ viewportHeight: 600 });
  const growAbove = makeTopic("grow1", { lazy: false, gapRows: 4, rowHeight: 120, anchorHeight: 50, bodyHeight: 100 });
  const growReader = makeTopic("reader2", { lazy: false, gapRows: 0, rowHeight: 40, anchorHeight: 80, bodyHeight: 500 });
  wGrow.board.appendChild(wGrow.parseHTML(growAbove + growReader));

  const growAnchor = wGrow.board.querySelector("#reader2-anchor");
  const growStartScroll = growAnchor.getBoundingClientRect().top - 160;
  wGrow.bcol._scrollTop = growStartScroll;
  const growRectBefore = growAnchor.getBoundingClientRect().top;

  wGrow.resetCounters();
  wGrow.sandbox.wbHistory.init(wGrow.board);
  wGrow.deliverObservers();
  await wGrow.runAllSlices();

  const growRectAfter = growAnchor.getBoundingClientRect().top;
  assert.ok(wGrow.bcol.scrollTop > growStartScroll, `scrollTop must increase when above rows grow (before=${growStartScroll}, after=${wGrow.bcol.scrollTop})`);
  assert.ok(Math.abs(growRectAfter - growRectBefore) < 1, `reading anchor viewport position preserved after growth (before=${growRectBefore}, after=${growRectAfter})`);
});

test("9. deferred prefetch empty response or network error recovers cleanly after bounded cooldown", async () => {
  const w = createStreamWorld({ viewportHeight: 600 });
  const vis = makeTopic("vis", { lazy: false, gapRows: 0, anchorHeight: 50, bodyHeight: 1800 });
  const deferred = `<template data-history-topic="trailing_retry" data-lazy data-height="220"></template>`;
  w.board.appendChild(w.parseHTML(vis + deferred));
  w.sandbox.wbHistory.init(w.board);
  await w.runAllSlices();

  const tpl = w.board.querySelector('template[data-history-topic="trailing_retry"]');
  const placeholder = w.board.querySelector('.wb-topic-placeholder[data-history-placeholder="trailing_retry"]');
  assert.ok(tpl && placeholder, "deferred slot and placeholder rendered");

  const targetTop = Math.max(0, placeholder.getBoundingClientRect().top + w.bcol.scrollTop - 600 - 400);
  w.scrollTo(targetTop);
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 1, "first fetch starts when placeholder enters band");
  assert.equal(placeholder.getAttribute("data-loading"), "1");

  // 9a: Empty response keeps slot lazy, clears loading indicator, and does NOT tight-loop
  w.fetchRequests[0].resolve([]);
  await w.flushMicrotasks();
  assert.equal(placeholder.getAttribute("data-loading"), null, "data-loading cleared after empty fetch");
  assert.equal(tpl.hasAttribute("data-lazy"), true, "slot remains lazy after empty fetch");
  assert.equal(w.fetchRequests.length, 1, "no immediate tight-loop retry");

  // Delivering observers before cooldown does NOT re-fetch immediately
  w.deliverObservers();
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 1, "cooldown prevents re-fetch before 2000ms retry timer");

  // Drain bounded 2000ms retry timer -> re-arms watch; IO delivery triggers retry #2
  await w.runAllSlices();
  assert.ok(w.stats().watchedTags.includes("DIV"), "placeholder host re-registered with IntersectionObserver after cooldown");
  w.deliverObservers();
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 2, "deferred slot retries after cooldown following empty response");
  assert.equal(placeholder.getAttribute("data-loading"), "1");

  // 9b: Fetch rejection recovers similarly after cooldown and then hydrates on retry #3
  w.fetchRequests[1].reject(new Error("transient failure"));
  await w.flushMicrotasks();
  assert.equal(placeholder.getAttribute("data-loading"), null, "data-loading cleared after rejected fetch");
  assert.equal(tpl.hasAttribute("data-lazy"), true, "slot remains lazy after rejected fetch");
  assert.equal(w.fetchRequests.length, 2, "no immediate tight-loop after rejection");

  await w.runAllSlices();
  w.deliverObservers();
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 3, "deferred slot retries after cooldown following fetch rejection");

  w.fetchRequests[2].resolve([{
    name: "trailing_retry",
    html: makeTopic("trailing_retry", { lazy: false, gapRows: 3, rowHeight: 200, bodyHeight: 100 }),
  }]);
  await w.flushMicrotasks();
  await w.runAllSlices();

  assert.equal(tpl.hasAttribute("data-lazy"), false, "deferred slot unmarked lazy once hydrated");
  assert.ok(tpl.content.querySelector('section.topic[data-topic="trailing_retry"]'), "hydrated section populated on retry");
  w.scrollTo(targetTop + 150);
  await w.flushMicrotasks();
  assert.equal(w.fetchRequests.length, 3, "no further fetches after successful retry hydration");
});
