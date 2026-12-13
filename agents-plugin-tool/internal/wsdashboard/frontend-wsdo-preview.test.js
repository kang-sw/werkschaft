const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const winSrc = fs.readFileSync(__dirname + '/assets/dashboard-audit-window.js', 'utf8');
const motionSrc = fs.readFileSync(__dirname + '/assets/dashboard-conv-motion.js', 'utf8');

function loadInspector() {
  const ctx = { Math, Number, String, Array, Object, JSON, Map, Set, RegExp, isFinite, wsT: (k) => k };
  vm.createContext(ctx);
  vm.runInContext(winSrc.slice(0, winSrc.indexOf('  function auBuildWindowDOM(')), ctx);
  const start = winSrc.indexOf('  var WsDoInspect = (function () {');
  const end = winSrc.indexOf('\n  })();', start) + '\n  })();'.length;
  assert.ok(start > 0 && end > start, 'WsDoInspect module present');
  vm.runInContext(winSrc.slice(start, end) + '\nthis.WsDoInspect = WsDoInspect;', ctx);
  return ctx.WsDoInspect;
}

// Minimal DOM: tag/class/[attr]/[attr="v"] compounds joined by descendant combinators.
class El {
  constructor(tag, cls, attrs) {
    this.tagName = tag.toUpperCase();
    this.attrs = Object.assign({}, attrs || {});
    if (cls) this.attrs.class = cls;
    this.children = [];
    this.parentNode = null;
    this._text = '';
    const self = this;
    this.classList = {
      contains: (c) => (self.attrs.class || '').split(/\s+/).includes(c),
    };
  }
  get className() { return this.attrs.class || ''; }
  set className(v) { this.attrs.class = v; }
  get ownerDocument() { return doc; }
  get nextSibling() {
    const p = this.parentNode;
    if (!p) return null;
    return p.children[p.children.indexOf(this) + 1] || null;
  }
  get textContent() { return this._text + this.children.map((c) => c.textContent).join(''); }
  set textContent(v) { this.children.forEach((c) => { c.parentNode = null; }); this.children = []; this._text = String(v); }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
  appendChild(c) { return this.insertBefore(c, null); }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.children.splice(c.parentNode.children.indexOf(c), 1);
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i < 0) this.children.push(c); else this.children.splice(i, 0, c);
    c.parentNode = this;
    return c;
  }
  add(...kids) { kids.forEach((k) => this.appendChild(k)); return this; }
  descendants() { const out = []; const walk = (n) => n.children.forEach((c) => { out.push(c); walk(c); }); walk(this); return out; }
  querySelectorAll(sel) { const parts = parseSel(sel); return this.descendants().filter((n) => matchChain(n, parts, this)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  matches(sel) { return matchChain(this, parseSel(sel), null); }
  closest(sel) { let n = this; while (n && n !== doc) { if (n.matches(sel)) return n; n = n.parentNode; } return null; }
}
function parseSel(sel) {
  return sel.trim().split(/\s+(?=(?:[^"]*"[^"]*")*[^"]*$)/).map((part) => {
    const m = { tag: '', cls: [], attrs: [] };
    const re = /^([a-z]+)|\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/g;
    let x;
    while ((x = re.exec(part))) {
      if (x[1]) m.tag = x[1].toUpperCase();
      else if (x[2]) m.cls.push(x[2]);
      else m.attrs.push([x[3], x[4]]);
    }
    return m;
  });
}
function matchOne(n, m) {
  if (!n || !n.attrs) return false;
  if (m.tag && n.tagName !== m.tag) return false;
  if (!m.cls.every((c) => n.classList.contains(c))) return false;
  return m.attrs.every(([k, v]) => (v === undefined ? n.hasAttribute(k) : n.getAttribute(k) === v));
}
function matchChain(n, parts, scope) {
  if (!matchOne(n, parts[parts.length - 1])) return false;
  let i = parts.length - 2, cur = n.parentNode;
  while (i >= 0 && cur && cur !== scope) {
    if (matchOne(cur, parts[i])) i--;
    cur = cur.parentNode;
  }
  return i < 0;
}
let doc = null;
function buildDoc() {
  const root = new El('html');
  const ids = Object.create(null);
  doc = {
    documentElement: root,
    getElementById: (id) => ids[id] || null,
    createElement: (tag) => new El(tag),
    querySelector: (sel) => root.querySelector(sel),
  };
  const byId = (el, id) => { ids[id] = el; el.setAttribute('id', id); return el; };
  return { root, byId };
}
function callRow(tool, args, sumi, call) {
  const row = new El('summary', 'conv-row au-row', { 'data-sumi': sumi, 'data-call': call });
  const tl = new El('span', 'au-tool'); tl.textContent = tool;
  row.add(new El('span', 'row-content').add(tl));
  const det = new El('details', 'au-call-details').add(row);
  const pre = new El('pre', 'au-call-input'); pre.textContent = args;
  det.add(pre);
  return { row, det };
}
function loadMotion() {
  const { root, byId } = buildDoc();
  const ctx = { Math, Number, String, Array, Object, JSON, Map, Set, RegExp, Date, isFinite, parseInt, document: doc };
  vm.createContext(ctx);
  vm.runInContext(motionSrc + '\nthis.WsConvMotion = WsConvMotion;', ctx);
  return { M: ctx.WsConvMotion, root, byId };
}

test('ws/do tokenizer highlights code and turns ws.blob() refs into chips', () => {
  const I = loadInspector();
  const h = I.highlight('const a = ws.blob("K1"); // note\nreturn ws.blob(\'K2\').length + 3;');
  assert.deepEqual(Array.from(h.refs), ['K1', 'K2']);
  assert.equal(h.lines.length, 2);
  assert.match(h.lines[0], /<span class="au-wd-k">const<\/span>/);
  assert.match(h.lines[0], /class="au-wd-ref"[^>]*data-au-wd-blob="K1"/);
  assert.match(h.lines[0], /<span class="au-wd-c">\/\/ note<\/span>/);
  assert.match(h.lines[1], /data-au-wd-blob="K2"/);
  assert.match(h.lines[1], /<span class="au-wd-mi">3<\/span>/);
});

test('ws/do tokenizer escapes HTML in code and blob keys', () => {
  const I = loadInspector();
  const h = I.highlight('ws.blob("<x>") + "<b>"');
  assert.deepEqual(Array.from(h.refs), ['<x>']);
  const html = h.lines.join('\n');
  assert.ok(!html.includes('<b>'), 'string literal is escaped');
  assert.match(html, /data-au-wd-blob="&lt;x&gt;"/);
});

test('ws/do detection matches do tool names only', () => {
  const I = loadInspector();
  ['do', 'ws/do', 'mcp__ws__do', 'ws.do'].forEach((n) => assert.equal(I.isDoName(n), true, n));
  ['done', 'ws/doc', 'mcp__ws__exec_run', ''].forEach((n) => assert.equal(I.isDoName(n), false, n));
});

test('ws/do Out splits the return value from the call trace', () => {
  const I = loadInspector();
  const out = '{"ok":true}\n\n--- trace (2 calls, 40ms) ---\nL3 agent.spawn ok (30ms) review\nL9 agenda.set [cleanup] error (10ms) boom';
  const p = I.splitTrace(out);
  assert.equal(p.value, '{"ok":true}');
  assert.equal(p.calls, 2);
  assert.equal(p.ms, 40);
  assert.equal(p.rows.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(p.rows[1])), { line: 9, tool: 'agenda.set', cleanup: true, ok: false, ms: 10, summary: 'boom' });
  assert.equal(I.splitTrace('{"ok":true}'), null);
});

test('ws/do inspector renders In/Out and declines search, truncation, and bad JSON', () => {
  const I = loadInspector();
  const ev = {
    kind: 'tool_call', subkind: 'do',
    in: JSON.stringify({ code: 'return ws.blob("A")', blobs: { A: 'x\ny', B: 'unused' } }),
    out: '{"a":1}\n\n--- trace (1 calls, 5ms) ---\nL1 agenda.set ok (5ms) k',
  };
  const inRes = I.render(ev, 'in', { wrap: true });
  assert.ok(inRes && inRes.wsdo, 'In renders');
  assert.match(inRes.html, /data-au-wd-tab="in"/);
  assert.match(inRes.html, /data-au-wd-card="A"/);
  assert.match(inRes.html, /data-au-wd-card="B" data-au-wd-unused="1"/);
  const outRes = I.render(ev, 'out', { wrap: true });
  assert.ok(outRes && /class="au-wd-ttab"/.test(outRes.html), 'Out renders a trace table');
  assert.equal(I.render(ev, 'in', { search: 'x' }), null);
  assert.equal(I.render(Object.assign({}, ev, { stored_trunc: { in: true } }), 'in', {}), null);
  assert.equal(I.render(Object.assign({}, ev, { in: '{"code":' }), 'in', {}), null);
  assert.equal(I.render(Object.assign({}, ev, { subkind: 'exec_run' }), 'in', {}), null);
  assert.equal(I.render(ev, 'meta', {}), null);
});

test('spawn args parse playbook, label, tier and batch count', () => {
  const { M } = loadMotion();
  const one = M.parseSpawnArgs('agent.spawn_playbook', '{"playbook":"delegate-implementer","label":"fe","tier":"large"}');
  assert.equal(one.playbook, 'delegate-implementer');
  assert.equal(one.label, 'fe');
  assert.equal(one.tier, 'large');
  assert.equal(one.batch, false);
  const batch = M.parseSpawnArgs('agent.spawn_batch', '{"agents":[{"prompt":"a","playbook":"x"},{"prompt":"b"}]}');
  assert.equal(batch.batch, true);
  assert.equal(batch.count, 2);
  assert.equal(batch.playbook, 'x');
  const cut = M.parseSpawnArgs('agent.spawn', '{"prompt":"long…","label":"cut-off","tier":"sm');
  assert.equal(cut.label, 'cut-off');
  assert.equal(M.spawnPresetOf('C'), 'c');
  assert.equal(M.spawnPresetOf('zzz'), 'b');
});

test('spawn scan decorates the owning ws/do group once and counts subagents', () => {
  const { M, root, byId } = loadMotion();
  const list = new El('ul', 'au-calls');
  const head = new El('div', 'conv-row au-row au-do-head', { 'data-sumi': 'wsdo', 'data-do-group': 'g1' });
  const headTool = new El('span', 'au-tool'); headTool.textContent = 'ws/do';
  head.add(new El('span', 'row-content').add(headTool));
  const group = new El('li', 'au-do-group', { 'data-do-id': 'g1' }).add(head);
  const a = callRow('agent.spawn_playbook', '{"playbook":"code-review-fit","label":"fit","tier":"large"}', 'spawn', 'c1');
  const b = callRow('agent.spawn_batch', '{"agents":[{"prompt":"p"},{"prompt":"q"}]}', 'spawn', 'c2');
  const other = callRow('agenda.set', '{"key":"x"}', 'ws', 'c3');
  list.add(group,
    new El('li', 'au-do-child', { 'data-do-id': 'g1' }).add(a.det),
    new El('li', 'au-do-child', { 'data-do-id': 'g1' }).add(b.det),
    new El('li', 'au-do-child', { 'data-do-id': 'g1' }).add(other.det));
  const convo = byId(new El('div'), 'convo').add(list);
  root.add(convo);

  const fx = [];
  const eng = { spawnFX: (li, preset, info) => { fx.push([li, info.count]); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 1);
  assert.equal(group.getAttribute('data-wsdp-spawn'), '3');
  const chips = head.querySelector('.d-wsdp-chips');
  assert.ok(chips, 'head chips inserted');
  assert.equal(chips.querySelector('.d-wsdp-sub').textContent, '+3 sub');
  assert.equal(group.querySelectorAll('.d-wsdp-card').length, 2);
  assert.equal(a.row.getAttribute('data-wsdp-spawn-row'), '1');
  assert.equal(b.row.getAttribute('data-wsdp-spawn-row'), 'batch');
  assert.equal(other.row.getAttribute('data-wsdp-spawn-row'), null);
  assert.deepEqual(fx, [[group, 3]]);

  // A re-scan (region swap) keeps the decoration and fires no new effect.
  M.scanSpawns([convo], true, eng);
  assert.equal(head.querySelectorAll('.d-wsdp-chips').length, 1);
  assert.equal(a.row.querySelectorAll('.d-wsdp-rowchip').length, 1);
  assert.equal(fx.length, 1);
});
