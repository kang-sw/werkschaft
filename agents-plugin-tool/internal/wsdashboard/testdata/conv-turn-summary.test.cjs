"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const assetsDir = path.join(__dirname, "..", "assets");
const dashSrc = ["dashboard.js", "dashboard-layout-answers.js"].map(f => fs.readFileSync(path.join(assetsDir, f), "utf8")).join("");
const convSrc = readAssetSource("wsdashboard", "dashboard-conversation.js");
const auditSrc = fs.readFileSync(path.join(assetsDir, "dashboard-audit-plan.js"), "utf8") + readAssetSource("wsdashboard", "dashboard-audit-rows.js");
const relaySrc = readAssetSource("wsdashboard", "dashboard-companion-relay.js");
const tmplSrc = fs.readFileSync(path.join(assetsDir, "dashboard.tmpl"), "utf8");
const convCss = ['dashboard-conversation.css', 'dashboard-composer.css', 'dashboard-composer-input.css', 'dashboard-conv-trace.css', 'dashboard-conv-turns.css'].map(f => readAssetSource("wsdashboard", f)).join("");

function sliceBetween(src, startMarker, endMarker) {
  const start = src.indexOf(startMarker);
  const end = src.indexOf(endMarker, start);
  assert.ok(start >= 0 && end > start, `markers not found: ${startMarker} .. ${endMarker}`);
  return src.slice(start, end);
}

// Minimal DOM node supporting attributes, classes, details.open, toggle events,
// children, replaceChild/insertBefore, and simple CSS selector matching needed
// by dashboard.js, dashboard-conversation.js, dashboard-audit-rows.js, and
// dashboard-companion-relay.js without browser startup.
class FakeEl {
  constructor(tag, attrs = {}, children = []) {
    this.nodeType = 1;
    this.tagName = tag.toUpperCase();
    this.attrs = Object.create(null);
    this.children = [];
    this.parentNode = null;
    this._open = false;
    this.textContent = "";
    this._listeners = new Map();
    for (const [k, v] of Object.entries(attrs)) {
      if (v === false || v === null || v === undefined) continue;
      if (k === "open") { this._open = true; this.attrs.open = ""; }
      else if (v === true) this.attrs[k] = "";
      else this.attrs[k] = String(v);
    }
    this.classList = {
      _set: () => new Set((this.attrs.class || "").split(/\s+/).filter(Boolean)),
      contains: (c) => this.classList._set().has(c),
      add: (...cs) => { const s = this.classList._set(); cs.forEach(c => s.add(c)); this.attrs.class = Array.from(s).join(" "); },
      remove: (...cs) => { const s = this.classList._set(); cs.forEach(c => s.delete(c)); this.attrs.class = Array.from(s).join(" "); },
      toggle: (c, force) => {
        const has = this.classList.contains(c);
        const on = force === undefined ? !has : !!force;
        if (on) this.classList.add(c); else this.classList.remove(c);
        return on;
      },
    };
    this.dataset = new Proxy({}, {
      get: (_, prop) => {
        const attr = "data-" + String(prop).replace(/[A-Z]/g, m => "-" + m.toLowerCase());
        return this.attrs[attr];
      },
    });
    for (const ch of children) this.appendChild(ch);
  }
  get title() { return this.attrs.title || ""; }
  get hidden() { return Object.prototype.hasOwnProperty.call(this.attrs, "hidden"); }
  set hidden(v) { if (v) this.attrs.hidden = ""; else delete this.attrs.hidden; }
  get open() { return this._open; }
  set open(v) {
    const next = !!v;
    const changed = next !== this._open;
    this._open = next;
    if (next) this.attrs.open = ""; else delete this.attrs.open;
    if (changed && this._onToggle) this._onToggle(this);
  }
  get firstElementChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
  }
  get nextElementSibling() { return this.nextSibling; }
  get previousElementSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i > 0 ? this.parentNode.children[i - 1] : null;
  }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
    if (k === "open") this._open = true;
  }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
  removeAttribute(k) { delete this.attrs[k]; if (k === "open") this._open = false; }
  appendChild(ch) {
    if (ch.parentNode) ch.parentNode.removeChild(ch);
    ch.parentNode = this;
    this.children.push(ch);
    return ch;
  }
  removeChild(ch) {
    const i = this.children.indexOf(ch);
    if (i >= 0) { this.children.splice(i, 1); ch.parentNode = null; }
    return ch;
  }
  insertBefore(ch, ref) {
    if (ch.parentNode) ch.parentNode.removeChild(ch);
    ch.parentNode = this;
    if (!ref) { this.children.push(ch); return ch; }
    const i = this.children.indexOf(ref);
    if (i < 0) this.children.push(ch); else this.children.splice(i, 0, ch);
    return ch;
  }
  replaceChild(next, old) {
    const i = this.children.indexOf(old);
    assert.ok(i >= 0, "replaceChild: old not found");
    if (next.parentNode) next.parentNode.removeChild(next);
    next.parentNode = this;
    old.parentNode = null;
    this.children[i] = next;
    return old;
  }
  matches(sel) {
    return sel.split(",").some(part => matchSimple(this, part.trim()));
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (cur.matches(sel)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (node) => {
      for (const ch of node.children) {
        if (ch.matches(sel)) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

function matchSimple(el, sel) {
  let s = sel;
  const notMatches = [];
  s = s.replace(/:not\(([^)]+)\)/g, (_, inner) => { notMatches.push(inner.trim()); return ""; });
  if (notMatches.some(inner => matchSimple(el, inner))) return false;
  const attrRe = /\[([^\]=]+)(?:="([^"]*)")?\]/g;
  let m;
  while ((m = attrRe.exec(s)) !== null) {
    const [, k, val] = m;
    if (val === undefined) {
      if (!el.hasAttribute(k)) return false;
    } else if (el.getAttribute(k) !== val) return false;
  }
  s = s.replace(attrRe, "");
  const parts = s.split(".");
  const tag = parts[0].trim();
  if (tag && tag !== "*" && el.tagName !== tag.toUpperCase()) return false;
  for (let i = 1; i < parts.length; i++) {
    if (parts[i] && !el.classList.contains(parts[i])) return false;
  }
  return true;
}

function makeTurnSummaryEl({ entry, at = "2026-11-06T12:00:02Z", turnAt = "2026-11-06T12:00:08Z", failed = 0, wrapped = false }) {
  const attrs = { class: wrapped ? "turn-with-summary" : "turnline", "data-entry": entry, "data-conv-turn": "1", "data-at": at, "data-turn-at": turnAt };
  if (failed) attrs["data-turn-failed"] = String(failed);
  return new FakeEl(wrapped ? "div" : "details", attrs, [new FakeEl("div", { class: "conv-audit-items" })]);
}

test("flat footers are excluded from live identity, graft and ARIA ownership", () => {
  const { harness } = require("./conv-live-harness.cjs");
  const h = harness({});
  h.merge('<details class="turnline" data-entry="001" data-key="turn-001" data-conv-turn="1"><summary class="conv-row"></summary><div class="conv-audit-items"></div></details>');
  const footer = h.box.firstElementChild;
  footer.open = true;
  assert.equal(h.sandbox.liveReplyKey(footer), null);
  assert.equal(h.sandbox.liveReplyKey(h.parse('<div class="au-tools" data-key="tools-live"></div>')[0]), "tools-live");
  assert.equal(h.box.querySelectorAll("[data-conv-turn]").length, 1);
  assert.doesNotMatch(convSrc, /dedupTurn|data-turn-absorbed|data-turn-key|data-turn-rev|preserveTurnOpen/);
});

test("dashboard-audit-rows recognizes [data-conv-turn=1][data-turn-at] as turn footer", () => {
  const start = auditSrc.indexOf("    function auRenderedEntries(box) {");
  const end = auditSrc.indexOf("\n    function auRenderedCallMap(", start);
  assert.ok(start >= 0 && end > start, "auRenderedEntries not found");
  const parseSection = sliceBetween(auditSrc, "  function auParseRFC3339Ns(raw) {", "\n  function auCmpAuditEvent(");
  const body = parseSection + "\n" + auditSrc.slice(start, end);

  const box = new FakeEl("div", { class: "conv centries" }, [
    new FakeEl("div", { class: "msg user", "data-entry": "001", "data-at": "2026-11-06T12:00:01Z" }),
    makeTurnSummaryEl({ entry: "002", at: "2026-11-06T12:00:02Z", turnAt: "2026-11-06T12:00:08Z" }),
    new FakeEl("span", { hidden: true, "data-entry": "003", "data-turn-absorbed": "1", "data-at": "2026-11-06T12:00:08Z" }),
  ]);
  const sandbox = { Date, Number, String, isFinite };
  vm.runInNewContext(body + ";globalThis.__run = auRenderedEntries;", sandbox);

  box.children[1].setAttribute("data-turn-start", "2026-11-06T12:00:01Z");
  const entries = sandbox.__run(box);
  assert.equal(entries.length, 2, "hidden absorbed span is skipped; user + completed turn remain");
  const turnEntry = entries[1];
  assert.equal(turnEntry.turnStart, "2026-11-06T12:00:01Z");
  assert.equal(turnEntry.turn, true, "completed turn summary must act as audit turn footer");
  assert.equal(turnEntry.footer, box.children[1]);
  assert.equal(turnEntry.at, "2026-11-06T12:00:08Z", "turn footer must use data-turn-at timestamp");
});

test("dashboard-companion-relay fires session.error and session.celebrate from flat entries at completed footers", () => {
  const start = relaySrc.indexOf("  function startCompanionRelay() {");
  const end = relaySrc.indexOf("\n    function schedule(", start);
  const celebrateAndArchived = sliceBetween(relaySrc, "    function celebrate(row) {", "\n    function publish(");
  assert.ok(start >= 0 && celebrateAndArchived.length > 0);

  const box = new FakeEl("div", { class: "conv centries" });
  const events = [];
  const tokens = new Set();
  const sandbox = {
    rid: "sess-1",
    baseline: false,
    newest: "",
    turnError: false,
    turnCommitted: false,
    agents: new Map(),
    directCommit: /^(?:mcp__[^\s]+__)?(?:git_commit|git_merge|(?:ws\/)?git\.(?:commit|merge))$/i,
    shellTool: /^(?:mcp__[^\s]+__)?(?:bash|shell(?:_command)?|exec_command|run_command|terminal)$/i,
    concreteCommand: /(?:^|[;&|\n])\s*(?:command:\s*)?(?:[A-Z_][A-Z_0-9]*=[^\s;]+\s+)*(?:git\s+(?:commit|merge)|go\s+(?:-C\s+\S+\s+)?test|npm\s+test|pytest|cargo\s+test|(?:npx\s+)?(?:vitest|jest))(?=\s|$)/i,
    entriesBox: () => box,
    q: (sel, scope) => (scope || box).querySelectorAll(sel),
    event(kind, key) {
      const tok = `${kind}:${key}`;
      if (tokens.has(tok)) return;
      tokens.add(tok);
      events.push({ kind, key });
    },
    reportIdentity: () => "",
    done() {},
    reportDone() {},
    Set, Map, Number, Date,
  };
  vm.runInNewContext(celebrateAndArchived + ";globalThis.__archived = archived;", sandbox);

  // Step 2: Turn completes -> 002 becomes completed turn summary with passing go test call.
  const auTool = new FakeEl("span", { class: "au-tool", title: "Bash" });
  auTool.textContent = "Bash";
  const auArgs = new FakeEl("span", { class: "au-args au-pv", title: "command: go test ./internal/wsdashboard/..." });
  const auRow = new FakeEl("summary", { class: "conv-row au-row au-done", "data-call": "c1" }, [auTool, auArgs]);
  box.appendChild(new FakeEl("div", { class: "au-tools", "data-entry": "002" }, [auRow]));
  sandbox.__archived();
  assert.deepEqual(events, [], "passing calls wait for their completed footer");
  box.appendChild(new FakeEl("div", { class: "au-tools", "data-entry": "003" }, [new FakeEl("summary", { class: "au-row au-done" }, [auTool, auArgs])]));
  sandbox.__archived();
  assert.deepEqual(events, [], "several 1-call entries still wait for one footer");
  // A busy turn can evict all earlier 1-call evidence before its footer.
  while (box.firstElementChild) box.removeChild(box.firstElementChild);
  box.appendChild(makeTurnSummaryEl({ entry: "004" }));
  sandbox.__archived();
  assert.deepEqual(events, [{ kind: "session.celebrate", key: "004" }]);

  // Step 3: Next turn completes with failure -> emits session.error (and not celebrate).
  box.appendChild(makeTurnSummaryEl({ entry: "005", failed: 1 }));
  sandbox.__archived();
  assert.deepEqual(events, [
    { kind: "session.celebrate", key: "004" },
    { kind: "session.error", key: "005" },
  ]);

  box.appendChild(new FakeEl("div", { class: "au-tools", "data-entry": "006" }, [new FakeEl("summary", { class: "au-row au-fail" })]));
  sandbox.__archived();
  box.appendChild(new FakeEl("div", { class: "au-tools", "data-entry": "007" }, [new FakeEl("summary", { class: "au-row au-fail" })]));
  box.appendChild(makeTurnSummaryEl({ entry: "008", failed: 2, wrapped: true }));
  sandbox.__archived();
  assert.deepEqual(events.slice(2), [{ kind: "session.error", key: "006" }], "first failing tools entry owns the turn error, including wrapped footer");
  // Step 4: Older history pagination prepends an old failed turn (000) -> ignored.
  box.insertBefore(makeTurnSummaryEl({ entry: "000", failed: 1 }), box.firstChild);
  sandbox.__archived();
  assert.equal(events.length, 3, "prepended historical turns must not trigger live relay events");
  box.appendChild(new FakeEl("div", { class: "au-tools", "data-entry": "009" }, [new FakeEl("span", { class: "au-tool", title: "git_commit" })]));
  box.appendChild(makeTurnSummaryEl({ entry: "010" }));
  sandbox.__archived();
  sandbox.__archived();
  assert.deepEqual(events.slice(3), [{ kind: "session.celebrate", key: "010" }], "next successful turn celebrates once after failed turn");

});

test("template exposes flat tools and footer anchors", () => {
  for (const attr of ['data-conv-turn="1"', 'data-turn-at=', 'data-turn-failed=', 'class="conv-audit-items"', 'class="au-tools"', 'data-key="tools-live"']) assert.ok(tmplSrc.includes(attr), attr);
  assert.doesNotMatch(tmplSrc, /data-turn-absorbed|data-turn-live-absorbed|data-conv-turn-summary|data-conv-turn-drawer|data-replies/);
});

test("hydrateRestoreBundles collapses <ws-restore> + <compaction-checkpoint> into a closed disclosure and preserves user prose", () => {
  const fnCode = sliceBetween(convSrc, "  function restoreBundleLabel(", "\n  function resetEntries(");
  class TextNode {
    constructor(v) { this.nodeType = 3; this.nodeValue = String(v); this.parentNode = null; }
    get textContent() { return this.nodeValue; }
  }
  class MiniEl {
    constructor(tag, cls = "", kids = []) {
      this.nodeType = 1;
      this.tagName = tag.toUpperCase();
      this.attrs = Object.create(null);
      if (cls) this.attrs.class = cls;
      this.childNodes = [];
      this.parentNode = null;
      this.classList = {
        _set: () => new Set((this.attrs.class || "").split(/\s+/).filter(Boolean)),
        contains: (c) => this.classList._set().has(c),
        add: (...cs) => { const s = this.classList._set(); cs.forEach(c => s.add(c)); this.attrs.class = Array.from(s).join(" "); },
        remove: (...cs) => { const s = this.classList._set(); cs.forEach(c => s.delete(c)); this.attrs.class = Array.from(s).join(" "); },
      };
      for (const k of kids) this.appendChild(k);
    }
    get className() { return this.attrs.class || ""; }
    set className(v) { this.attrs.class = String(v); }
    get children() { return this.childNodes.filter(n => n.nodeType === 1); }
    get textContent() { return this.childNodes.map(n => n.textContent).join(""); }
    set textContent(v) {
      this.childNodes.forEach(n => { n.parentNode = null; });
      this.childNodes = v === "" ? [] : [new TextNode(v)];
    }
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    appendChild(n) {
      if (n.parentNode) {
        const i = n.parentNode.childNodes.indexOf(n);
        if (i >= 0) n.parentNode.childNodes.splice(i, 1);
      }
      n.parentNode = this;
      this.childNodes.push(n);
      return n;
    }
    matches(sel) {
      return sel.split(",").map(s => s.trim()).some(part => {
        const classes = part.match(/\.[A-Za-z0-9_-]+/g) || [];
        return classes.length > 0 && classes.every(c => this.classList.contains(c.slice(1)));
      });
    }
    closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches && n.matches(sel)) return n; return null; }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => { for (const ch of n.children) { if (ch.matches(sel)) out.push(ch); walk(ch); } };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  }
  const doc = {
    documentElement: { getAttribute: () => "ko" },
    createElement: (tag) => new MiniEl(tag),
    createTextNode: (t) => new TextNode(t),
  };
  const sandbox = { doc, entriesBox: () => null, wsT: null, RegExp, String, Number, Math, Array, Object, isFinite };
  vm.runInNewContext(fnCode + ";globalThis.__hydrate = hydrateRestoreBundles;", sandbox);

  const payload = '<ws-restore cause="compaction">\nkey=abc\n</ws-restore>\n\n<compaction-checkpoint role="lead">\nsummary\n</compaction-checkpoint>\n\nContinue the pending work.';
  const bub = new MiniEl("div", "bub", [new TextNode(payload)]);
  const msg = new MiniEl("div", "msg user", [bub]);
  const root = new MiniEl("div", "conv centries", [msg]);

  sandbox.__hydrate(root);
  const fold = bub.querySelector(".ws-restore-fold");
  assert.ok(fold, "restore bundle should collapse into details.ws-restore-fold");
  assert.equal(fold.hasAttribute("open"), false, "restore fold must start collapsed");
  assert.equal(fold.getAttribute("data-restore-cause"), "compaction");
  assert.ok(fold.querySelector(".ws-restore-body").textContent.includes("<ws-restore"));
  assert.ok(fold.querySelector(".ws-restore-body").textContent.includes("<compaction-checkpoint"));
  const trailingText = bub.childNodes.filter(n => n.nodeType === 3).map(n => n.nodeValue).join("").trim();
  assert.equal(trailingText, "Continue the pending work.");
  assert.equal(bub.getAttribute("data-ws-restore-done"), "1");

  // Re-running hydrateRestoreBundles is idempotent and creates no nested folds.
  sandbox.__hydrate(root);
  assert.equal(bub.querySelectorAll(".ws-restore-fold").length, 1);
});

test("syncPairedToolRows demotes redundant whiteboard and mail wrappers across adapters while keeping failures and unpaired turns visible", () => {
  const { harness } = require("./conv-live-harness.cjs");
  const h = harness({});
  h.merge(
    '<article class="wbeffects wbupdate" data-entry="001"></article>' +
    '<div class="au-tools" data-entry="002"><ol class="au-calls">' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="wb" data-call="c1"><span class="au-tool" title="mcp__ws__whiteboard_update">whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c2"><span class="au-tool" title="mcp_ws_whiteboard_update">mcp_ws_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-fail" data-sumi="tool" data-call="c3"><span class="au-tool" title="mcp_ws_whiteboard_update">mcp_ws_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c4"><span class="au-tool" title="mcp_ws_do">mcp_ws_do</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c5"><span class="au-tool" title="mcp_ws_mailbox_send">mcp_ws_mailbox_send</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c7"><span class="au-tool" title="mcp_ws_e9b3c778_whiteboard_update">mcp_ws_e9b3c778_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c8"><span class="au-tool" title="mcp_wsflow_e9b3c778_mailbox_send">mcp_wsflow_e9b3c778_mailbox_send</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c9"><span class="au-tool" title="mcp_ws_nothex99_whiteboard_update">mcp_ws_nothex99_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c10"><span class="au-tool" title="mcp_ws_e9b3c77_whiteboard_update">mcp_ws_e9b3c77_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c11"><span class="au-tool" title="mcp_ws_e9b3c7780_whiteboard_update">mcp_ws_e9b3c7780_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c12"><span class="au-tool" title="mcp_ws_E9B3C778_whiteboard_update">mcp_ws_E9B3C778_whiteboard_update</span></summary></details></li>' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c13"><span class="au-tool" title="mcp_other_e9b3c778_whiteboard_update">mcp_other_e9b3c778_whiteboard_update</span></summary></details></li>' +
    '</ol></div>' +
    '<details class="mailline turn-trigger sent" data-entry="003"></details>' +
    '<details class="turnline" data-entry="004" data-conv-turn="1"></details>' +
    '<div class="au-tools" data-entry="005"><ol class="au-calls">' +
      '<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c6"><span class="au-tool" title="mcp_ws_whiteboard_update">mcp_ws_whiteboard_update</span></summary></details></li>' +
    '</ol></div>'
  );
  const byCall = (id) => h.box.querySelector('summary.au-row[data-call="' + id + '"]');
  assert.equal(byCall("c1").classList.contains("au-paired"), true, "standard data-sumi=wb pairs with wbupdate card");
  assert.equal(byCall("c2").classList.contains("au-paired"), true, "agy single-underscore mcp_ws_whiteboard_update pairs with wbupdate card");
  assert.equal(byCall("c3").classList.contains("au-paired"), false, "failed whiteboard call stays prominent");
  assert.equal(byCall("c4").classList.contains("au-paired"), false, "unrelated mcp_ws_do is not paired");
  assert.equal(byCall("c5").classList.contains("au-paired"), true, "agy mcp_ws_mailbox_send pairs with sent mail row");
  assert.equal(byCall("c7").classList.contains("au-paired"), true, "agy aliased mcp_ws_e9b3c778_whiteboard_update pairs with wbupdate card");
  assert.equal(byCall("c8").classList.contains("au-paired"), true, "agy aliased mcp_wsflow_e9b3c778_mailbox_send pairs with sent mail row");
  assert.equal(byCall("c9").classList.contains("au-paired"), false, "non-hex alias segment is not paired");
  assert.equal(byCall("c10").classList.contains("au-paired"), false, "7-hex alias segment is not paired");
  assert.equal(byCall("c11").classList.contains("au-paired"), false, "9-hex alias segment is not paired");
  assert.equal(byCall("c12").classList.contains("au-paired"), false, "uppercase hex alias segment is not paired");
  assert.equal(byCall("c13").classList.contains("au-paired"), false, "other-server prefix is not paired");
  assert.equal(byCall("c6").classList.contains("au-paired"), false, "next turn without wbupdate card stays prominent");
});

test("syncPairedToolRows strips only one AGY prefix before pairing sent mail", () => {
  const { harness } = require("./conv-live-harness.cjs");
  const h = harness({});
  const cases = [
    ["mcp_ws_mailbox_send", true],
    ["mcp_wsflow_mailbox_send", true],
    ["mcp__ws__mailbox_send", true],
    ["ws/mailbox.send", true],
    ["mcp_ws_ws_git_status", false],
    ["mcp_ws_mcp_git_status", false],
    ["mcp_ws_mcp_ws_mailbox_send", false],
    ["mcp_ws_ws.do", false],
    ["mcp_ws_mcp__ws__do", false],
    ["mcp_wsflow_e9b3c778_ws.mailbox.send", false],
    ["mcp_ws_mcp__ws__mailbox_send", false],
  ];
  const rows = cases.map(([name], i) =>
    `<li><details class="au-call-details"><summary class="conv-row au-row au-done" data-sumi="tool" data-call="c${i}"><span class="au-tool" title="${name}">${name}</span></summary></details></li>`
  );
  h.merge(
    '<div class="au-tools" data-entry="001"><ol class="au-calls">' + rows.join("") + '</ol></div>' +
    '<details class="mailline turn-trigger sent" data-entry="002"></details>'
  );
  cases.forEach(([name, paired], i) => {
    const row = h.box.querySelector(`summary.au-row[data-call="c${i}"]`);
    assert.equal(row.classList.contains("au-paired"), paired, name);
  });
});
