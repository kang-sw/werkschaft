const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const { readAssetSource } = require('./testdata/asset-source.cjs');

const winSrc = readAssetSource('wsdashboard', 'dashboard-audit-window.js');
const auditSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');
const motionSrc = fs.readFileSync(__dirname + '/assets/dashboard-conv-motion.js', 'utf8');
// The DOM-free engine bridge (WsConvMotionCore) the adapter drives; the
// dashboard script loads it before dashboard-conv-motion.js.
const motionCoreBridge = fs.readFileSync(__dirname + '/assets/generated/conv-motion-classic.mjs', 'utf8');
const motionCoreSrc = ['core.ts', 'core-paint.ts', 'core-butterfly.ts']
  .map((f) => fs.readFileSync(__dirname + '/../../frontend/src/conv-motion/' + f, 'utf8'))
  .join('\n');
const mdSrc = fs.readFileSync(__dirname + '/assets/md-parser.js', 'utf8');

// opts.noMd skips md-parser.js so window.WsMdParser stays absent.
function loadInspector(extra, opts) {
  const ctx = Object.assign({ Math, Number, String, Array, Object, JSON, Map, Set, WeakMap, RegExp, isFinite, wsT: (k) => k }, extra || {});
  if (!ctx.window) ctx.window = {};
  vm.createContext(ctx);
  if (!(opts && opts.noMd)) vm.runInContext(mdSrc, ctx);
  vm.runInContext(winSrc.slice(0, winSrc.indexOf('  function auBuildWindowDOM(')), ctx);
  const start = winSrc.indexOf('  var WsDoInspect = (function () {');
  const end = winSrc.indexOf('\n  })();', start) + '\n  })();'.length;
  assert.ok(start > 0 && end > start, 'WsDoInspect module present');
  vm.runInContext(winSrc.slice(start, end) + '\nthis.WsDoInspect = WsDoInspect;', ctx);
  return ctx.WsDoInspect;
}

// Minimal DOM: tag/class/[attr]/[attr="v"]/:not([attr]) compounds joined by
// descendant combinators (a child combinator matches as a descendant).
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
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(c) { return this.insertBefore(c, null); }
  removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); c.parentNode = null; return c; }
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
  return sel.trim().split(/\s+(?=(?:[^"]*"[^"]*")*[^"]*$)/).filter((part) => part !== '>').map((part) => {
    const m = { tag: '', cls: [], attrs: [], nots: [] };
    const re = /^([a-z]+)|\.([\w-]+)|:not\(\[([\w-]+)(?:="([^"]*)")?\]\)|\[([\w-]+)(?:="([^"]*)")?\]/g;
    let x;
    while ((x = re.exec(part))) {
      if (x[1]) m.tag = x[1].toUpperCase();
      else if (x[2]) m.cls.push(x[2]);
      else if (x[3]) m.nots.push([x[3], x[4]]);
      else m.attrs.push([x[5], x[6]]);
    }
    return m;
  });
}
function matchOne(n, m) {
  if (!n || !n.attrs) return false;
  if (m.tag && n.tagName !== m.tag) return false;
  if (!m.cls.every((c) => n.classList.contains(c))) return false;
  const has = ([k, v]) => {
    // The hidden property doubles as the [hidden] attribute.
    if (k === 'hidden' && v === undefined && n.hidden) return true;
    return v === undefined ? n.hasAttribute(k) : n.getAttribute(k) === v;
  };
  return m.attrs.every(has) && !m.nots.some(has);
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
function loadMotion(extra) {
  const { root, byId } = buildDoc();
  const ctx = Object.assign({ Math, Number, String, Array, Object, JSON, Map, Set, RegExp, Date, isFinite, parseInt, document: doc }, extra || {});
  vm.createContext(ctx);
  vm.runInContext(motionCoreBridge + '\n' + motionSrc + '\nthis.WsConvMotion = WsConvMotion;', ctx);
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
  ['do', 'ws/do', 'mcp__ws__do', 'ws.do', 'ws_do', 'mcp_ws_do', 'mcp_my-srv_do', 'MCP_WS_DO'].forEach((n) => assert.equal(I.isDoName(n), true, n));
  ['done', 'ws/doc', 'mcp__ws__exec_run', 'mcp_ws_todo', 'mcp_ws_whiteboard_update', 'mcp_do', ''].forEach((n) => assert.equal(I.isDoName(n), false, n));
  const { M } = loadMotion();
  ['ws/do', 'mcp__ws__do', 'mcp_ws_do'].forEach((n) => assert.equal(M.isDoToolName(n), true, n));
  ['mcp_ws_todo', 'mcp_ws_compact', 'agent.spawn'].forEach((n) => assert.equal(M.isDoToolName(n), false, n));
});

test('ws/do inspector engages for Gemini mcp_ws_do and pluralizes counts', () => {
  const I = loadInspector();
  const ev = {
    kind: 'tool_call', subkind: 'mcp_ws_do',
    in: JSON.stringify({ code: 'return ws.blob("A")', blobs: { A: 'one line' } }),
    out: '{"a":1}\n\n--- trace (1 calls, 5ms) ---\nL1 agenda.set ok (5ms) k',
  };
  const inRes = I.render(ev, 'in', { wrap: true });
  assert.ok(inRes && inRes.wsdo, 'mcp_ws_do In renders the inspector');
  assert.match(inRes.html, />1 line</);
  assert.match(inRes.html, />1 blob[ <]/);
  assert.ok(!/\b1 lines\b|\b1 blobs\b/.test(inRes.html), 'singular counts');
  const outRes = I.render(ev, 'out', { wrap: true });
  assert.match(outRes.html, />1 call</);
  const noTrace = I.render(Object.assign({}, ev, { out: '{"rel":{"detached":true}}' }), 'out', { wrap: true });
  assert.ok(noTrace && noTrace.wsdo, 'trace-less Out still renders the return value');
  assert.match(noTrace.html, /trace: off/);
  assert.match(noTrace.html, /class="au-wd-ret"/);
  assert.ok(!/au-wd-ttab/.test(noTrace.html));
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
  const eng = { spawnFX: (li, info) => { fx.push([li, info.count]); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 1);
  assert.equal(group.getAttribute('data-wsdp-spawn'), '3');
  const chips = head.querySelector('.d-wsdp-chips');
  assert.ok(chips, 'head chips inserted');
  // One bare gutter robot hung on the head (not in the chips) with a count
  // subscript.
  assert.equal(chips.querySelector('.d-wsdp-robots'), null, 'robot left the chip strip');
  const headBots = head.querySelector('.d-wsdp-robots');
  assert.equal(headBots.parentNode, head, 'robot is a direct gutter child of the head');
  assert.equal(headBots.getAttribute('data-wsdp-count'), '3');
  assert.equal(headBots.querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(headBots.querySelector('.d-wsdp-robot-sub').textContent, '3');
  // Quiet Ink names spawns by playbook only: no label chips, no card strip.
  assert.deepEqual(chips.querySelectorAll('.d-wsdp-chip').map((c) => [c.textContent, c.getAttribute('data-wsdp-kind')]), [['code-review-fit', 'playbook']]);
  assert.equal(group.querySelector('.d-wsdp-cards'), null, 'no subagent card strip');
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

test('spawn scan decorates flat mcp_ws_do rows from code or summary', () => {
  const { M, root, byId } = loadMotion();
  const list = new El('ol', 'au-calls');
  const code = 'const k = ws.agent.spawn_playbook({ playbook: "delegate-implementer", label: "fe-fix", tier: "large" });\nws.agent.spawn({ prompt: "x" });';
  const coded = callRow('mcp_ws_do', JSON.stringify({ code }), 'tool', 'f1');
  const summed = callRow('mcp_ws_do', 'Acquire worktree and spawn scenery lease deadlock fixer', 'tool', 'f2');
  const plain = callRow('mcp_ws_do', 'Release worktree and check race status', 'tool', 'f3');
  const notDo = callRow('mcp_ws_whiteboard_update', 'spawn a note', 'tool', 'f4');
  const liCoded = new El('li').add(coded.det), liSummed = new El('li').add(summed.det);
  const liPlain = new El('li').add(plain.det), liNotDo = new El('li').add(notDo.det);
  list.add(liCoded, liSummed, liPlain, liNotDo);
  const convo = byId(new El('div'), 'convo').add(list);
  root.add(convo);

  const fx = [];
  const eng = { spawnFX: (li, info) => { fx.push([li, info.count]); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 2);
  assert.equal(liCoded.getAttribute('data-wsdp-spawn'), '2');
  assert.equal(liCoded.getAttribute('data-wsdp-flat'), '1');
  const chips = coded.row.querySelector('.d-wsdp-chips');
  const codedBots = coded.row.querySelector('.d-wsdp-robots');
  assert.equal(codedBots.querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(codedBots.querySelector('.d-wsdp-robot-sub').textContent, '2');
  assert.match(codedBots.getAttribute('title'), /^2 subagent spawns: delegate-implementer/);
  assert.equal(chips.querySelector('.d-wsdp-chip').textContent, 'delegate-implementer');
  assert.equal(chips.querySelectorAll('.d-wsdp-chip').length, 1, 'playbook chip only');
  assert.equal(liCoded.querySelector('.d-wsdp-cards'), null);
  assert.equal(liSummed.getAttribute('data-wsdp-spawn'), '1');
  const inferredBots = summed.row.querySelector('.d-wsdp-robots');
  assert.equal(inferredBots.querySelectorAll('.d-wsdp-robot').length, 1, 'summary-only row gets one robot');
  assert.match(inferredBots.getAttribute('aria-label'), /count from the call summary/);
  assert.ok(!/spawn/.test(inferredBots.textContent), 'no text word in the badge');
  assert.equal(liSummed.querySelector('.d-wsdp-cards'), null);
  assert.equal(liPlain.getAttribute('data-wsdp-spawn'), null);
  assert.equal(liNotDo.getAttribute('data-wsdp-spawn'), null);
  assert.deepEqual(fx, [[liCoded, 2], [liSummed, 1]]);

  M.scanSpawns([convo], true, eng);
  assert.equal(coded.row.querySelectorAll('.d-wsdp-chips').length, 1);
  assert.equal(fx.length, 2, 're-scan fires no new effect');
});

test('robot badges: one bare #i-agents icon, count subscript from 2, data-spawn-count wins', () => {
  const { M, root, byId } = loadMotion();
  const list = new El('ol', 'au-calls');
  const mk = (call, summary, attrs) => {
    const r = callRow('mcp_ws_do', summary, 'tool', call);
    const li = new El('li', '', attrs).add(r.det);
    list.add(li);
    return { li, row: r.row };
  };
  const one = mk('r1', 'Spawn a reviewer', null);
  const three = mk('r3', 'Spawn reviewers', { 'data-spawn-count': '3' });
  const seven = mk('r7', 'Fan out the sweep', { 'data-spawn-count': '7' });
  const zero = mk('r0', 'Spawn nothing after all', { 'data-spawn-count': '0' });
  const convo = byId(new El('div'), 'convo').add(list);
  root.add(convo);
  const fx = [];
  const eng = { spawnFX: (li, info) => { fx.push(info.count); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 3);

  const bots = (x) => x.row.querySelector('.d-wsdp-robots');
  assert.equal(bots(one).querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(bots(one).querySelector('.d-wsdp-robot-sub'), null, 'single spawn: bare icon, no subscript');
  assert.equal(bots(three).querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(bots(three).querySelector('.d-wsdp-robot-sub').textContent, '3');
  assert.equal(three.li.getAttribute('data-wsdp-spawn'), '3');
  assert.match(bots(three).getAttribute('title'), /^3 subagent spawns/, 'hydrated count is exact, not inferred');
  const sevenPills = bots(seven).querySelectorAll('.d-wsdp-robot');
  assert.equal(sevenPills.length, 1, 'one icon regardless of count');
  assert.equal(bots(seven).querySelector('.d-wsdp-robot-sub').textContent, '7');
  assert.equal(bots(seven).getAttribute('aria-label'), '7 subagent spawns');
  sevenPills.forEach((p) => {
    assert.match(p.innerHTML, /<svg class="i" aria-hidden="true"><use href="#i-agents"><\/use><\/svg>/);
  });
  assert.equal(zero.li.getAttribute('data-wsdp-spawn'), null, 'data-spawn-count=0 suppresses an inferred spawn');
  assert.deepEqual(fx, [3, 7], 'exact counts drive the effect (latest two per sync)');

  // Hydration arriving later upgrades a decorated row in place.
  one.li.setAttribute('data-spawn-count', '2');
  M.scanSpawns([convo], false, null);
  assert.equal(one.row.querySelectorAll('.d-wsdp-robots').length, 1);
  assert.equal(bots(one).querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(bots(one).querySelector('.d-wsdp-robot-sub').textContent, '2');
});

test('butterfly swoop: 1.5s, monotone non-linear timing, motion paths land exactly and stay inside', () => {
  const { M } = loadMotion();
  assert.equal(M.BUTTERFLY_DUR, 1.5);
  assert.equal(M.butterflyTime(0), 0);
  assert.equal(M.butterflyTime(1), 1);
  let prev = 0;
  for (let i = 1; i <= 200; i++) {
    const s = M.butterflyTime(i / 200);
    assert.ok(s >= prev - 1e-12, 'monotone at ' + i);
    prev = s;
  }
  const rate = (a, b) => (M.butterflyTime(b) - M.butterflyTime(a)) / (b - a);
  const lift = rate(0, .3), hover = rate(.3, .62), dive = rate(.62, 1);
  assert.ok(lift > hover && dive > hover, 'quick lift-off, slow crest, faster dive');
  assert.ok(rate(.9, 1) > rate(.62, .72), 'the dive accelerates');

  const g = { x: 140, y: 520, tx: 450, ty: 700, bw: 537, bh: 721 };
  M.SPAWN_MOTIONS.forEach((motion) => {
    const path = M.butterflyPath(g, { motion, fan: 0 });
    const ys = Array.from(path.ys), xs = Array.from(path.xs);
    xs.concat(ys).forEach((v) => assert.ok(Number.isFinite(v)));
    assert.ok(Math.min(...xs) >= 10 && Math.max(...xs) <= g.bw - 10, motion + ' x stays inside the canvas');
    assert.ok(Math.min(...ys) >= 10 && Math.max(...ys) <= g.bh - 10, motion + ' y stays inside the canvas');
    const end = M.butterflyPoint(path, 1), start = M.butterflyPoint(path, 0);
    assert.ok(Math.abs(end.x - g.tx) < .5 && Math.abs(end.y - g.ty) < .5, motion + ' lands on the badge');
    assert.ok(Math.abs(start.x - g.x) < .5 && Math.abs(start.y - g.y) < .5, motion + ' launches from the row');
    const mid = M.butterflyPoint(path, .5);
    assert.ok(Math.abs(Math.hypot(mid.ax, mid.ay) - 1) < 1e-9, motion + ' unit tangent');
    // A cramped canvas still clamps every point inside.
    const tight = M.butterflyPath({ x: 5, y: 30, tx: 300, ty: 2, bw: 320, bh: 90 }, { motion, fan: 18 });
    Array.from(tight.ys).forEach((y) => assert.ok(y >= 10 && y <= 80));
    Array.from(tight.xs).forEach((x) => assert.ok(x >= 10 && x <= 310));
  });
  // No motion (or a degenerate chord) flies the straight two-point path;
  // the old organic loop is gone.
  const straight = M.butterflyPath(g);
  const sx = Array.from(straight.xs), sy = Array.from(straight.ys);
  sx.forEach((x, i) => {
    const t = (x - g.x) / (g.tx - g.x);
    assert.ok(Math.abs(sy[i] - (g.y + t * (g.ty - g.y))) < 1e-6, 'straight fallback stays on the chord');
  });
  assert.ok(Math.abs(straight.len - Math.hypot(g.tx - g.x, g.ty - g.y)) < 1e-6);
});

function seeded(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

test('butterfly flights: randomized per flight, deterministic per seed, unknown motion flies M1', () => {
  const { M } = loadMotion();
  const g = { x: 140, y: 520, tx: 450, ty: 700, bw: 537, bh: 721 };
  assert.deepEqual(JSON.parse(JSON.stringify(M.butterflyFlight(seeded(7), 0, 'm2'))), JSON.parse(JSON.stringify(M.butterflyFlight(seeded(7), 0, 'm2'))), 'same seed, same flight');
  assert.equal(M.butterflyFlight(seeded(7), 0).v.motion, 'm1', 'no motion flies M1');
  assert.equal(M.butterflyFlight(seeded(7), 0, 'zzz').v.motion, 'm1', 'unknown motion flies M1');
  const DUR = { m1: [1.15, 1.3], m2: [1, 1.15], m3: [1.2, 1.35], m4: [.48, .55] };
  const rng = seeded(42);
  const ends = [];
  for (let i = 0; i < 40; i++) {
    const motion = M.SPAWN_MOTIONS[i % 4];
    const f = M.butterflyFlight(rng, i % 4, motion);
    assert.equal(f.v.motion, motion);
    assert.ok(f.dur >= DUR[motion][0] && f.dur <= DUR[motion][1], motion + ' duration ' + f.dur);
    assert.ok(f.wing.hz >= 8.5 && f.wing.hz <= 11.5);
    let prev = 0;
    for (let k = 0; k <= 100; k++) {
      const s = M.butterflyTime(k / 100, f.knots);
      assert.ok(s >= prev - 1e-12 && Number.isFinite(s), 'monotone pacing');
      prev = s;
    }
    assert.equal(M.butterflyTime(0, f.knots), 0);
    assert.equal(M.butterflyTime(1, f.knots), 1);
    const path = M.butterflyPath(g, f.v);
    const ys = Array.from(path.ys), xs = Array.from(path.xs);
    assert.ok(Math.min(...xs) >= 10 && Math.max(...xs) <= g.bw - 10 && Math.min(...ys) >= 10 && Math.max(...ys) <= g.bh - 10);
    // Flutter leaves launch and landing exact, drifts mid-flight, stays inside.
    const a = M.flutterPoint(path, 0, f.flutter), b = M.flutterPoint(path, 1, f.flutter);
    assert.ok(Math.hypot(a.x - g.x, a.y - g.y) < .5 && Math.hypot(b.x - g.tx, b.y - g.ty) < .5, 'clean launch and landing');
    let drift = 0;
    for (let k = 1; k < 20; k++) {
      const s = k / 20, p = M.flutterPoint(path, s, f.flutter), q = M.butterflyPoint(path, s);
      drift = Math.max(drift, Math.hypot(p.x - q.x, p.y - q.y));
      assert.ok(p.x >= 0 && p.x <= g.bw && p.y >= 0 && p.y <= g.bh);
    }
    assert.ok(drift > .05 && drift <= 8.5, 'gentle air drift ' + drift);
    ends.push(f.dur);
    const gap = M.butterflyGap(rng);
    assert.ok(gap >= .075 && gap <= .09, 'stagger gap ' + gap);
  }
  assert.ok(new Set(ends.map((d) => d.toFixed(3))).size > 30, 'durations vary');
});

test('spawn FX never paints a rectangular sweep or an arbitrary fallback point', () => {
  assert.ok(!/drawSpawnSweep|fillRect\(/.test(motionSrc.slice(motionSrc.indexOf('function spawnFX('), motionSrc.indexOf('function findLiveRegion('))), 'no sweep band');
  // Spawn FX drawing lives in the engine core: no sweep band anywhere there.
  assert.ok(!/drawSpawnSweep|fillRect\(/.test(motionCoreSrc), 'no sweep band in the engine');
  assert.ok(!/bw \* \.32|bh \* \.7/.test(motionSrc), 'no arbitrary anchor');
  assert.ok(!/bw \* \.32|bh \* \.7/.test(motionCoreSrc), 'no arbitrary anchor in the engine');
});

// --- Spawn butterfly rendering and spawn FX lifecycle (engine under a fake
// 2D context, WAAPI and timers; no browser) ---

// Records every path op of a fake 2D context, grouped per frame.
function canvasRecorder() {
  const rec = { frames: [], cur: { strokes: [], fills: [], points: [] }, path: [] };
  const pt = (x, y) => rec.cur.points.push([x, y]);
  rec.ctx = {
    strokeStyle: '', fillStyle: '', lineWidth: 1, lineCap: '', lineJoin: '', globalAlpha: 1, font: '', textAlign: '', textBaseline: '',
    clearRect() {}, save() {}, restore() {}, setTransform() {}, translate() {}, rotate() {}, scale() {}, fillText() {}, rect() {},
    measureText: () => ({ width: 10 }),
    createRadialGradient: () => ({ addColorStop() {} }),
    beginPath() { rec.path = []; },
    closePath() {},
    moveTo(x, y) { rec.path.push(['M', x, y]); pt(x, y); },
    lineTo(x, y) { rec.path.push(['L', x, y]); pt(x, y); },
    bezierCurveTo(a, b, c, d, e, f) { rec.path.push(['C', a, b, c, d, e, f]); pt(a, b); pt(c, d); pt(e, f); },
    quadraticCurveTo(a, b, e, f) { rec.path.push(['Q', a, b, e, f]); pt(a, b); pt(e, f); },
    arc(x, y, r) { rec.path.push(['A', x, y, r]); pt(x, y); },
    stroke() { rec.cur.strokes.push({ style: this.strokeStyle, width: this.lineWidth, path: rec.path.slice() }); },
    fill() { rec.cur.fills.push({ style: this.fillStyle, path: rec.path.slice() }); },
  };
  rec.frame = () => { rec.cur = { strokes: [], fills: [], points: [] }; rec.frames.push(rec.cur); };
  return rec;
}
const segs = (s, op) => s.path.filter((p) => p[0] === op).length;
const rgbOf = (style) => String(style).replace(/,[^,]*\)$/, '');
// Projections of a path's points onto the butterfly body axis, measured from
// the thorax toward the tail (body stroke: head end, then tail end; the
// thorax sits .78 of 1.68 body lengths behind the head end).
function axial(path, body) {
  const [m, l] = body.path;
  const len = Math.hypot(l[1] - m[1], l[2] - m[2]), ux = (l[1] - m[1]) / len, uy = (l[2] - m[2]) / len;
  const cx = m[1] + ux * len * (.78 / 1.68), cy = m[2] + uy * len * (.78 / 1.68);
  const ps = [];
  path.forEach((p) => { for (let i = 1; i + 1 < p.length; i += 2) ps.push((p[i] - cx) * ux + (p[i + 1] - cy) * uy); });
  return { min: Math.min(...ps), max: Math.max(...ps), mean: ps.reduce((a, b) => a + b, 0) / ps.length };
}

// A mounted engine over one spawning ws/do group (2-agent batch) and #sbadge.
function spawnFixture(opts) {
  opts = opts || {};
  const timers = new Map();
  let tid = 0;
  const extra = {
    setTimeout: (fn, ms) => { timers.set(++tid, { fn, ms }); return tid; },
    clearTimeout: (id) => { timers.delete(id); },
  };
  if (opts.window) extra.window = opts.window;
  const { M, root, byId } = loadMotion(extra);
  if (opts.theme) root.setAttribute('data-theme', opts.theme);
  const listeners = {};
  doc.addEventListener = (t, fn) => { (listeners[t] = listeners[t] || []).push(fn); };
  doc.removeEventListener = (t, fn) => { listeners[t] = (listeners[t] || []).filter((f) => f !== fn); };
  const W = opts.W || 400, H = opts.H || 300;
  const rect = (l, t, w, h) => ({ left: l, top: t, width: w, height: h, right: l + w, bottom: t + h });
  const rectCalls = [];
  const list = new El('ol', 'au-calls');
  const head = new El('div', 'conv-row au-row au-do-head', { 'data-sumi': 'wsdo', 'data-do-group': 'g1' });
  const headTool = new El('span', 'au-tool'); headTool.textContent = 'ws/do';
  head.add(new El('span', 'row-content').add(headTool));
  head.getBoundingClientRect = () => { rectCalls.push('head'); return opts.headRect || rect(20, 200, 300, 22); };
  const group = new El('li', 'au-do-group', { 'data-do-id': 'g1' }).add(head);
  const spawn = callRow('agent.spawn_batch', '{"agents":[{"prompt":"p"},{"prompt":"q"}]}', 'spawn', 'c1');
  list.add(group, new El('li', 'au-do-child', { 'data-do-id': 'g1' }).add(spawn.det));
  const convo = byId(new El('div'), 'convo').add(list);
  convo.getBoundingClientRect = () => rect(0, 0, W, H);
  const badge = byId(new El('button', 'sbadge'), 'sbadge');
  badge.getBoundingClientRect = () => opts.badgeRect || rect(W - 60, H - 30, 40, 20);
  root.add(convo, badge);
  let convlive = null;
  if (opts.anchorRect) {
    const spin = new El('span', 'spin');
    spin.getBoundingClientRect = () => opts.anchorRect;
    convlive = byId(new El('div'), 'r-convlive').add(new El('div', 'clive').add(new El('div', 'activity').add(spin)));
    root.add(convlive);
  }
  M.scanSpawns([convo], false, null);
  const bots = head.querySelector('.d-wsdp-robots');
  const anims = [];
  const animate = (name) => (frames, timing) => {
    const an = { name, frames, timing, cancelled: false, onfinish: null, oncancel: null,
      cancel() { this.cancelled = true; if (this.oncancel) this.oncancel(); } };
    anims.push(an);
    return an;
  };
  badge.animate = animate('badge');
  head.animate = animate('head');
  if (bots) bots.animate = animate('bots');
  const rec = canvasRecorder();
  const canvas = { getContext: () => rec.ctx, getBoundingClientRect: () => rect(0, 0, W, H), hidden: true, width: 0, height: 0 };
  const eng = M.mount({
    doc, win: { devicePixelRatio: 1 }, root, convo, canvas, convlive,
    enabled: true, hidden: false, convoVisible: true,
    requestAnimationFrame: () => 0, cancelAnimationFrame() {}, rng: seeded(opts.seed || 3), now: () => 1000,
  });
  const fly = (seconds) => {
    for (let t = 0; t < seconds; t += 1 / 60) { rec.frame(); eng.stepFrame(1 / 60); }
  };
  const emit = (t) => (listeners[t] || []).forEach((fn) => fn({}));
  return { M, root, eng, group, head, bots, badge, anims, timers, rec, rectCalls, fly, emit, W, H };
}

// A fixture whose first spawn draws motion first (the bag is the first rng
// consumer of a fresh engine).
function spawnFixtureFlying(motion, opts) {
  const { M } = loadMotion();
  for (let seed = 1; seed < 200; seed++) {
    if (M.shuffleMotionBag(seeded(seed))[0] === motion) return spawnFixture(Object.assign({}, opts, { seed }));
  }
  throw new Error('no seed opens with ' + motion);
}
// Motions an engine flew per spawn, in draw order.
function flown(f) { return f.eng.getState().spawnFx.map((m) => Array.from(m)); }

// Butterfly passes per frame: halo (all four wings, 8 curves), forewings and
// hindwings (4 curves each, filled and edge-stroked).
function butterflyPasses(frame) {
  const out = [];
  frame.strokes.forEach((s, i) => {
    if (segs(s, 'C') !== 8) return;
    const fore = frame.strokes[i + 1], hind = frame.strokes[i + 2];
    if (fore && hind && segs(fore, 'C') === 4 && segs(hind, 'C') === 4) out.push({ halo: s, fore, hind, body: frame.strokes[i + 3], antennae: frame.strokes[i + 4] });
  });
  return out;
}

test('spawn butterfly: distinct forewing/hindwing silhouette, body and antennae, inside the canvas', () => {
  const f = spawnFixture({ W: 400, H: 300 });
  assert.equal(f.eng.spawnFX(f.group, { count: 3 }), true);
  f.fly(2.6);
  let seen = 0;
  f.rec.frames.forEach((frame) => {
    frame.points.forEach(([x, y]) => {
      assert.ok(Number.isFinite(x) && Number.isFinite(y), 'finite draw point');
      assert.ok(x >= 0 && x <= f.W && y >= 0 && y <= f.H, 'draw point inside canvas: ' + x + ',' + y);
    });
    butterflyPasses(frame).forEach((b) => {
      seen++;
      assert.notEqual(rgbOf(b.fore.style), rgbOf(b.hind.style), 'forewing and hindwing edges differ');
      // Along the body axis (independent of the flap, which only scales the
      // wing normal): forewings reach ahead of the thorax, hindwings trail
      // behind it, and the forewings are the longer pair.
      assert.equal(segs(b.body, 'L'), 1, 'body stroke');
      const fore = axial(b.fore.path, b.body), hind = axial(b.hind.path, b.body);
      assert.ok(fore.mean < 0 && hind.mean > 0, 'forewings ahead, hindwings behind');
      assert.ok(fore.max - fore.min > (hind.max - hind.min) * 1.1, 'forewings are the longer pair');
      assert.equal(segs(b.antennae, 'Q'), 2, 'two antennae');
    });
    // Wings are filled bezier outlines, never ellipse/circle blobs.
    frame.fills.filter((s) => segs(s, 'C') === 4).forEach((s) => assert.equal(segs(s, 'A'), 0));
  });
  assert.ok(seen > 60, 'butterflies drawn over the flight: ' + seen);
  assert.equal(f.eng.getState().spawnFx.length, 0, 'flight retires after landing');
});

test('spawn butterfly: a cramped canvas with an edge badge still keeps every draw inside', () => {
  const f = spawnFixture({ W: 220, H: 120, badgeRect: { left: 205, top: 0, width: 30, height: 18, right: 235, bottom: 18 }, headRect: { left: 0, top: 96, width: 200, height: 22, right: 200, bottom: 118 } });
  assert.equal(f.eng.spawnFX(f.group, { count: 4 }), true);
  f.fly(3);
  let n = 0;
  f.rec.frames.forEach((frame) => frame.points.forEach(([x, y]) => {
    n++;
    assert.ok(x >= 0 && x <= f.W && y >= 0 && y <= f.H, 'inside: ' + x + ',' + y);
  }));
  assert.ok(n > 0);
});

test('spawn butterfly: dark and light themes use distinct neon edge tones', () => {
  const edges = (theme) => {
    const f = spawnFixture({ theme });
    f.eng.spawnFX(f.group, { count: 1 });
    f.fly(1.2);
    const set = new Set();
    f.rec.frames.forEach((frame) => butterflyPasses(frame).forEach((b) => { set.add(rgbOf(b.fore.style)); set.add(rgbOf(b.hind.style)); }));
    return set;
  };
  const dark = edges('dark'), light = edges('light');
  assert.equal(dark.size, 2);
  assert.equal(light.size, 2);
  dark.forEach((c) => assert.ok(!light.has(c), 'light theme does not reuse dark edge ' + c));
  // Light edges stay dark and saturated so the neon reads on a pale surface.
  light.forEach((c) => {
    const [r, g, b] = c.replace(/^rgba\(/, '').split(',').map(Number);
    assert.ok((r * 299 + g * 587 + b * 114) / 1000 < 110, 'light-theme edge is dark: ' + c);
  });
});

test('spawn butterfly: body follows the flight direction', () => {
  const f = spawnFixtureFlying('m1');
  f.eng.spawnFX(f.group, { count: 1 });
  assert.equal(flown(f)[0][0], 'm1');
  f.fly(1.3);
  const bodies = [];
  f.rec.frames.forEach((frame) => {
    const b = butterflyPasses(frame)[0];
    if (!b) return;
    const [m, l] = b.body.path; // head end, then tail end
    const ax = m[1] - l[1], ay = m[2] - l[2], len = Math.hypot(ax, ay);
    bodies.push({ cx: m[1] - (ax / len) * len * (.78 / 1.68), cy: m[2] - (ay / len) * len * (.78 / 1.68), ax: ax / len, ay: ay / len });
  });
  const cos = [];
  for (let i = 1; i < bodies.length; i++) {
    const dx = bodies[i].cx - bodies[i - 1].cx, dy = bodies[i].cy - bodies[i - 1].cy, d = Math.hypot(dx, dy);
    if (d > .5) cos.push((dx * bodies[i].ax + dy * bodies[i].ay) / d);
  }
  cos.sort((a, b) => a - b);
  assert.ok(cos.length > 20);
  assert.ok(cos[Math.floor(cos.length / 2)] > .8, 'median heading alignment ' + cos[Math.floor(cos.length / 2)]);
});

test('spawn butterfly: wing flap is eased, asymmetric, jittered per flight and visible over time', () => {
  const { M } = loadMotion();
  const vals = [];
  for (let i = 0; i <= 200; i++) vals.push(M.butterflyWingFlap(i / 200));
  vals.forEach((v) => assert.ok(v >= .18 - 1e-9 && v <= 1 + 1e-9));
  assert.ok(Math.abs(M.butterflyWingFlap(0) - 1) < 1e-9, 'open at the top of the stroke');
  assert.ok(Math.abs(M.butterflyWingFlap(.34) - .18) < 1e-9, 'folded at the end of the downstroke');
  assert.ok(Math.abs(M.butterflyWingFlap(.25) - M.butterflyWingFlap(.75)) > .1, 'not a symmetric sine');
  const a = M.butterflyFlight(seeded(5), 0), b = M.butterflyFlight(seeded(6), 0);
  assert.ok(a.wing.flap >= 5.4 && a.wing.flap <= 7.4 && a.wing.jitter > 0);
  assert.notEqual(a.wing.flap, b.wing.flap, 'each flight beats at its own rate');
  assert.notEqual(M.butterflyBeat(.5, a.wing).toFixed(4), M.butterflyBeat(.5, b.wing).toFixed(4));

  // Drawn: the forewing tip span (2 * 1.02 * flap * size) swings over the flight.
  const f = spawnFixtureFlying('m1');
  f.eng.spawnFX(f.group, { count: 1 });
  assert.equal(flown(f)[0][0], 'm1');
  const flaps = [];
  for (let i = 0; i < 80; i++) {
    f.rec.frame();
    f.eng.stepFrame(1 / 60);
    const t = (i + 1) / 60;
    const pass = butterflyPasses(f.rec.cur)[0];
    if (!pass || t < .3 || t > 1.15) continue;
    const C = pass.fore.path.filter((p) => p[0] === 'C');
    flaps.push(Math.hypot(C[0][5] - C[2][5], C[0][6] - C[2][6]) / (2 * 1.02 * 7.5));
  }
  assert.ok(flaps.length > 30);
  assert.ok(Math.min(...flaps) < .45 && Math.max(...flaps) > .9, 'flap range ' + Math.min(...flaps) + '..' + Math.max(...flaps));
});

test('spawn FX: the live anchor is measured before spawn geometry on the first frame', () => {
  const anchorRect = { left: 120, top: 140, width: 10, height: 10, right: 130, bottom: 150 };
  const f = spawnFixture({ anchorRect });
  f.eng.spawnFX(null, { count: 1 });
  f.rec.frame();
  f.eng.stepFrame(1 / 60);
  const arcs = f.rec.cur.strokes.flatMap((s) => s.path.filter((p) => p[0] === 'A'));
  assert.ok(arcs.some((p) => Math.abs(p[1] - 125) < .5 && Math.abs(p[2] - 145) < .5), 'launch ring at the anchor on frame one');
  assert.equal(f.eng.getState().anchorX, 125);
});

test('spawn pulses animate transform/opacity only', () => {
  const f = spawnFixture({});
  for (let i = 0; i < 3; i++) assert.equal(f.eng.spawnFX(f.group, { count: 1 }), true);
  assert.equal(f.anims.length, 6, 'one #sbadge and one row pulse per spawn');
  assert.ok(f.anims.every((a) => a.name === 'badge' || a.name === 'head'), 'the row breathes; the gutter robot never moves');
  f.anims.forEach((a) => a.frames.forEach((k) => Object.keys(k).forEach((prop) => {
    assert.ok(['transform', 'opacity', 'offset', 'easing'].includes(prop), a.name + ' animates ' + prop);
  })));
  assert.ok(!/boxShadow|backgroundColor/.test(motionSrc), 'no paint-property keyframes');
});

test('spawn pulses are retained and cancelled on resetSpawns, hide and pause', () => {
  const f = spawnFixture({});
  f.eng.spawnFX(f.group, { count: 2 });
  assert.equal(f.eng.getState().spawnAnims, 2);
  f.anims[0].onfinish();
  assert.equal(f.eng.getState().spawnAnims, 1, 'a finished pulse is released');
  f.M.resetSpawns();
  assert.ok(f.anims[1].cancelled, 'reset cancels the live pulse');
  assert.equal(f.eng.getState().spawnAnims, 0);
  assert.equal(f.eng.getState().spawnFx.length, 0, 'reset drops in-flight butterflies');

  f.eng.spawnFX(f.group, { count: 1 });
  f.eng.setHidden(true);
  assert.ok(f.anims.slice(2).every((a) => a.cancelled), 'hide cancels');
  assert.equal(f.eng.getState().spawnAnims, 0);
  f.eng.setHidden(false);

  f.eng.spawnFX(f.group, { count: 1 });
  const live = f.anims.slice(4);
  assert.equal(live.length, 2);
  f.root.setAttribute('data-animation-paused', '');
  f.emit('ws-page-visibility');
  assert.ok(live.every((a) => a.cancelled), 'activity pause cancels');
  assert.equal(f.eng.getState().hidden, true, 'pause suspends the engine');
  assert.equal(f.eng.spawnFX(f.group, { count: 1 }), false);
  assert.equal(f.eng.spawnBlockReason(), 'paused');

  f.root.removeAttribute('data-animation-paused');
  f.emit('ws-page-visibility');
  f.eng.spawnFX(f.group, { count: 1 });
  const last = f.anims.slice(-2);
  f.M.unmount();
  assert.ok(last.every((a) => a.cancelled), 'destroy cancels');
});

function layoutQueue() {
  const q = { reads: [], writes: [], cancelled: [] };
  q.window = {
    innerHeight: 800,
    wsReadPhase(fn, job) { q.reads.push({ fn, job }); return { queued: true, cancel() {} }; },
    wsWritePhase(fn, job) { q.writes.push({ fn, job }); return { queued: true, cancel() {} }; },
    wsLayoutScheduler: { cancelOwner(o) { q.cancelled.push(o); } },
  };
  q.flush = () => {
    const r = q.reads.splice(0);
    r.forEach((j) => j.fn());
    const w = q.writes.splice(0);
    w.forEach((j) => j.fn());
  };
  return q;
}

// --- WsDoInspect lifecycle, reduced-motion, scheduler scoping, and disposal ---

function makeInspectEl(tag, cls, attrs) {
  const el = new El(tag, cls, attrs);
  const listeners = Object.create(null);
  el.style = {};
  el.hidden = false;
  el.isConnected = true;
  el.toggleAttribute = (k, f) => {
    const want = f === undefined ? !el.hasAttribute(k) : !!f;
    if (want) el.setAttribute(k, '');
    else el.removeAttribute(k);
    return want;
  };
  el.classList = {
    contains: (c) => (el.attrs.class || '').split(/\s+/).includes(c),
    add: (...names) => names.forEach((c) => el.classList.toggle(c, true)),
    remove: (...names) => names.forEach((c) => el.classList.toggle(c, false)),
    toggle: (c, force) => {
      const cur = (el.attrs.class || '').split(/\s+/).filter(Boolean);
      const has = cur.includes(c);
      const want = force === undefined ? !has : !!force;
      if (want && !has) cur.push(c);
      else if (!want && has) cur.splice(cur.indexOf(c), 1);
      el.attrs.class = cur.join(' ');
      return want;
    },
  };
  el.addEventListener = (type, fn) => { (listeners[type] = listeners[type] || []).push(fn); };
  el.dispatchEvent = (ev) => {
    let stopped = false;
    const event = Object.assign({
      target: el,
      preventDefault() {},
      stopPropagation() { stopped = true; },
      stopImmediatePropagation() { stopped = true; },
    }, ev);
    let cur = el;
    while (cur && !stopped) {
      const list = cur._listeners && cur._listeners[event.type];
      if (list) list.slice().forEach((fn) => fn(event));
      cur = cur.parentNode;
    }
  };
  el._listeners = listeners;
  el.focus = () => {};
  el.getBoundingClientRect = () => ({ left: 20, top: 40, right: 200, bottom: 60, width: 180, height: 20 });
  return el;
}

function inspectorFixture(opts) {
  opts = opts || {};
  const { root } = buildDoc();
  const timers = new Map();
  let nextTid = 0;
  const cleared = [];
  const q = opts.withScheduler === false ? null : layoutQueue();
  const winObj = Object.assign({}, q ? q.window : {}, {
    isSecureContext: !!opts.secureContext,
    matchMedia: opts.matchMedia,
  });
  const docObj = {
    documentElement: root,
    createElement: (tag) => makeInspectEl(tag),
    createTextNode: (s) => ({ nodeType: 3, textContent: String(s), children: [], parentNode: null }),
  };
  const clipResolvers = [];
  const nav = opts.clipboard ? {
    clipboard: {
      writeText: () => new Promise((resolve) => clipResolvers.push(resolve)),
    },
  } : undefined;
  const ctx = {
    window: winObj,
    document: docObj,
    doc: docObj,
    navigator: nav,
    copyText: opts.copyText || (() => {}),
    setTimeout: (fn, ms) => {
      const id = ++nextTid;
      timers.set(id, { id, fn, ms });
      return id;
    },
    clearTimeout: (id) => {
      if (timers.delete(id)) cleared.push(id);
    },
  };
  const I = loadInspector(ctx, opts.noMd ? { noMd: true } : null);

  function mountWindow(winId, blobs) {
    const panel = makeInspectEl('div', 'au-panel');
    const wd = makeInspectEl('div', 'au-wd');
    wd.getBoundingClientRect = () => ({ left: 0, top: 0, right: 500, bottom: 400, width: 500, height: 400 });
    const copyBtn = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-copy': 'code' });
    copyBtn.textContent = 'Copy code';
    const ref = makeInspectEl('span', 'au-wd-ref', { 'data-au-wd-blob': 'A' });
    const pop = makeInspectEl('div', 'au-wd-pop');
    pop.hidden = true;
    const focusBtn = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-focus': 'A' });
    const card = makeInspectEl('div', 'au-wd-blob', { 'data-au-wd-card': 'A' });
    const toggle = makeInspectEl('button', 'au-wd-blobkey', { 'data-au-wd-toggle': 'A' });
    card.add(toggle);
    const scrolls = [];
    const anims = [];
    const focused = [];
    card.scrollIntoView = (arg) => scrolls.push(arg);
    card.animate = (frames, timing) => {
      const an = {
        frames, timing, cancelled: false, cancelCount: 0, onfinish: null, oncancel: null,
        cancel() { this.cancelled = true; this.cancelCount++; if (this.oncancel) this.oncancel(); },
      };
      anims.push(an);
      return an;
    };
    toggle.focus = (arg) => focused.push(arg);
    wd.add(copyBtn, ref, pop, focusBtn, card);
    panel.add(wd);
    const win = { id: winId };
    const disposer = I.bind(panel, win, { wsdo: { tab: 'in', code: 'ws.blob("A")', blobs: blobs || { A: 'hello' } } });
    return { win, panel, wd, copyBtn, ref, pop, focusBtn, card, toggle, scrolls, anims, focused, disposer };
  }

  return { I, root, timers, cleared, q, clipResolvers, mountWindow, winObj };
}

test('focusCard animates compositor-only transform/opacity and drops outlineColor', () => {
  const f = inspectorFixture();
  const m = f.mountWindow(1);
  m.focusBtn.dispatchEvent({ type: 'click' });
  assert.equal(m.anims.length, 1);
  assert.equal(m.scrolls.length, 1);
  assert.equal(m.scrolls[0].behavior, 'smooth');
  m.anims[0].frames.forEach((frame) => {
    Object.keys(frame).forEach((prop) => {
      assert.ok(['transform', 'opacity', 'offset', 'easing'].includes(prop), 'compositor-only keyframe prop: ' + prop);
    });
  });
  const focusFnSrc = winSrc.slice(winSrc.indexOf('function focusCard('), winSrc.indexOf('function popHtml('));
  assert.ok(!/outlineColor/.test(focusFnSrc), 'no outlineColor WAAPI animation in focusCard');
});

test('focusCard respects prefers-reduced-motion and data-animation-paused', () => {
  const reduced = inspectorFixture({
    matchMedia: (q) => ({ matches: q === '(prefers-reduced-motion: reduce)' }),
  });
  const m1 = reduced.mountWindow(1);
  m1.focusBtn.dispatchEvent({ type: 'click' });
  assert.equal(m1.anims.length, 0, 'prefers-reduced-motion skips WAAPI animation');
  assert.deepEqual(JSON.parse(JSON.stringify(m1.scrolls)), [{ block: 'nearest', behavior: 'auto' }], 'prefers-reduced-motion uses auto scroll');

  const paused = inspectorFixture();
  paused.root.setAttribute('data-animation-paused', '');
  const m2 = paused.mountWindow(2);
  m2.focusBtn.dispatchEvent({ type: 'click' });
  assert.equal(m2.anims.length, 0, 'data-animation-paused skips WAAPI animation');
  assert.deepEqual(JSON.parse(JSON.stringify(m2.scrolls)), [{ block: 'nearest', behavior: 'auto' }], 'data-animation-paused uses auto scroll');
});

test('popover scheduler owner is scoped per window as au-wd-pop-<id>', () => {
  const f = inspectorFixture();
  const w1 = f.mountWindow(11);
  const w2 = f.mountWindow(22);

  w1.ref.dispatchEvent({ type: 'click' });
  w2.ref.dispatchEvent({ type: 'click' });
  assert.equal(f.q.reads.length, 2);
  assert.equal(f.q.reads[0].job.owner, 'au-wd-pop-11');
  assert.equal(f.q.reads[1].job.owner, 'au-wd-pop-22');

  f.q.flush();
  assert.equal(w1.pop.hidden, false);
  assert.equal(w2.pop.hidden, false);
});

test('WsDoInspect.dispose clears timers, cancels focusCard animations, runs extra cleanups, cancels scheduler owner, and is idempotent', () => {
  const f = inspectorFixture();
  const m = f.mountWindow(7);
  let extraCalls = 0;
  f.I.onDispose(m.win, () => { extraCalls++; });

  // Arm copy timer, focus animation, hover show timer, then soft-hide timer.
  m.copyBtn.dispatchEvent({ type: 'click' });
  assert.equal(m.copyBtn.textContent, 'Copied');
  m.focusBtn.dispatchEvent({ type: 'click' });
  assert.equal(m.anims.length, 1);
  assert.equal(m.anims[0].cancelled, false);
  m.ref.dispatchEvent({ type: 'pointerover' });
  assert.equal(f.timers.size, 2, 'copy timer + hover showTimer armed');
  // Flush showTimer so popover opens, then pointerout to arm hideTimer.
  const showEntry = Array.from(f.timers.values()).find((t) => t.ms === 90);
  f.timers.delete(showEntry.id);
  showEntry.fn();
  m.ref.dispatchEvent({ type: 'pointerout', relatedTarget: m.wd });
  assert.equal(f.timers.size, 2, 'copy timer + hover hideTimer armed');

  f.I.dispose(m.win);
  assert.equal(f.timers.size, 0, 'all copy/hide timers cleared');
  assert.equal(m.anims[0].cancelled, true, 'focusCard animation cancelled');
  assert.equal(extraCalls, 1, 'extra cleanup ran');
  assert.deepEqual(f.q.cancelled, ['au-wd-pop-7'], 'per-window scheduler owner cancelled');
  assert.equal(m.pop.hidden, true, 'popover hidden');

  // Idempotent: second call via returned disposer or WsDoInspect.dispose is a no-op.
  m.disposer();
  f.I.dispose(m.win);
  assert.equal(m.anims[0].cancelCount, 1);
  assert.equal(extraCalls, 1);
  assert.deepEqual(f.q.cancelled, ['au-wd-pop-7']);

  // Also works safely when wsLayoutScheduler is absent.
  const noSched = inspectorFixture({ withScheduler: false });
  const m2 = noSched.mountWindow(8);
  m2.copyBtn.dispatchEvent({ type: 'click' });
  m2.ref.dispatchEvent({ type: 'pointerover' });
  assert.equal(noSched.timers.size, 2);
  noSched.I.dispose(m2.win);
  assert.equal(noSched.timers.size, 0);

  // Stale async clipboard callback from before dispose does not mutate or re-arm timer.
  const clipFix = inspectorFixture({ clipboard: true, secureContext: true });
  const mc = clipFix.mountWindow(9);
  mc.copyBtn.dispatchEvent({ type: 'click' });
  clipFix.I.dispose(mc.win);
  clipFix.clipResolvers[0]();
  return Promise.resolve().then(() => {
    assert.equal(mc.copyBtn.textContent, 'Copy code');
    assert.equal(clipFix.timers.size, 0);
  });
});

test('dashboard-audit.js invokes WsDoInspect disposer on re-render/early-return, auCloseWindow, and visibility pause', () => {
  const root = makeInspectEl('html');
  root.setAttribute('data-rid', 's1');
  const body = makeInspectEl('body');
  const convo = makeInspectEl('div', '', { id: 'convo' });
  body.add(convo);
  root.add(body);
  const docListeners = Object.create(null);
  const doc = {
    documentElement: root,
    body,
    activeElement: body,
    hidden: false,
    createElement: (tag) => makeInspectEl(tag),
    querySelector: (sel) => sel === '#convo' ? convo : null,
    addEventListener: (type, fn) => { (docListeners[type] = docListeners[type] || []).push(fn); },
    dispatchEvent: (ev) => { (docListeners[ev.type] || []).slice().forEach((fn) => fn(ev)); },
  };
  const bindCalls = [];
  const disposeCalls = [];
  const ctx = {
    Math, Number, String, Array, Object, JSON, Map, Set, Promise, Error, isFinite, URL,
    encodeURIComponent, setTimeout, clearTimeout,
    innerWidth: 1440, innerHeight: 900,
    CustomEvent: function (name) { this.type = name; },
    wsT: (k) => k,
    toast: () => {},
    fetch: () => new Promise(() => {}),
    addEventListener() {},
    removeEventListener() {},
    $: (id) => id === 'convo' ? convo : null,
    q: (sel, base) => (base || doc.body).querySelectorAll(sel),
    root, doc, rid: 's1',
    WsDoInspect: {
      render(ev, tab) {
        if (tab !== 'in') return null;
        return { html: '<div class="au-wd"></div>', matchCount: 0, plainText: 'return 1', wsdo: { tab: 'in', code: 'return 1', blobs: {} } };
      },
      bind(panel, win) {
        bindCalls.push(win.id);
        return () => disposeCalls.push(win.id);
      },
      dispose(win) { disposeCalls.push('fallback:' + win.id); },
    },
  };
  ctx.window = ctx;
  ctx.document = doc;
  vm.createContext(ctx);
  vm.runInContext(winSrc.slice(0, winSrc.indexOf('  var WsDoInspect =')) + '\n' + auditSrc, ctx);

  // Open two windows via WsAudit (one pinned, one unpinned).
  ctx.WsAudit.openEvent('e1');
  const w1 = ctx.WsAudit.windows()[0];
  w1.el.add(makeInspectEl('div', 'au-panel'));
  Object.assign(w1, {
    loading: false,
    activeEnvelope: { id: 'e1', kind: 'tool_call', subkind: 'do', in: '{"code":"return 1"}' },
  });
  ctx.WsAudit.renderWindow(w1);
  assert.deepEqual(bindCalls, [w1.id]);

  // Re-render hitting early return (loading = true) disposes before overwriting panel.innerHTML.
  const countBeforeEarly = disposeCalls.length;
  w1.loading = true;
  ctx.WsAudit.renderWindow(w1);
  assert.equal(disposeCalls.length, countBeforeEarly + 1);
  assert.equal(disposeCalls[disposeCalls.length - 1], w1.id);

  // Re-render back to ws/do binds again; visibility pause disposes all open windows when hidden.
  w1.loading = false;
  ctx.WsAudit.renderWindow(w1);
  w1.pinned = true;
  ctx.WsAudit.openEvent('e2');
  const w2 = ctx.WsAudit.windows()[1];
  w2.el.add(makeInspectEl('div', 'au-panel'));
  Object.assign(w2, {
    loading: false,
    activeEnvelope: { id: 'e2', kind: 'tool_call', subkind: 'do', in: '{"code":"return 1"}' },
  });
  ctx.WsAudit.renderWindow(w2);

  // Visible event does NOT dispose.
  const beforeVis = disposeCalls.length;
  doc.dispatchEvent({ type: 'ws-page-visibility' });
  assert.equal(disposeCalls.length, beforeVis, 'visible ws-page-visibility does not dispose');

  // Hidden visibilitychange / ws-page-visibility disposes both open windows.
  doc.hidden = true;
  doc.dispatchEvent({ type: 'visibilitychange' });
  assert.deepEqual(disposeCalls.slice(beforeVis), [w1.id, w2.id]);
  root.setAttribute('data-animation-paused', '');
  doc.hidden = false;
  doc.dispatchEvent({ type: 'ws-page-visibility' });
  assert.deepEqual(disposeCalls.slice(beforeVis + 2), [w1.id, w2.id]);
  root.removeAttribute('data-animation-paused');

  // Closing window invokes disposer (via auCloseWindow / closeUnpinned).
  const beforeClose = disposeCalls.length;
  ctx.WsAudit.closeUnpinned();
  assert.ok(disposeCalls.slice(beforeClose).includes(w2.id), 'auCloseWindow disposes closed window');
});

// --- BLOB classification, safe Markdown, Raw/Rendered toggle, display formatter ---

const MINI = 'const r=await ws.agenda.list({key:"x"});for(let i=0;i<3;i++){if(i%2===0){console.log(`a${i}b${ {k:1}.k }`)}else{x=/a;b{/g.test("s;{")}}' +
  '/* blk; */try{ws.blob("K1")}catch(e){throw e}finally{done()}const o={alpha:1,beta:"two",gamma:[1,2,3],delta:{epsilon:true,zeta:null},eta:"a much longer string value"};return r.map(x=>x*2/3);// tail';

function doEvent(code, blobs) {
  return { kind: 'tool_call', subkind: 'do', in: JSON.stringify({ code, blobs: blobs || {} }), out: '' };
}
function codePane(html) {
  const m = /<section class="au-wd-codepane">([\s\S]*?)<\/section>/.exec(html);
  assert.ok(m, 'code pane present');
  return m[1];
}
function sigTokens(I, code) {
  const toks = I.lexCode(code);
  assert.ok(toks, 'lexes');
  return Array.from(toks).filter((t) => t.t !== 'ws').map((t) => t.t + ':' + t.v);
}
// Builds the DOM render() emits for one prose blob card (the test DOM has no
// HTML parser) and binds it with res from the real render().
function mdCardWindow(f, key, text) {
  const res = f.I.render(doEvent('return ws.blob(' + JSON.stringify(key) + ')', { [key]: text }), 'in', { wrap: true });
  assert.ok(res && res.wsdo, 'In renders');
  const panel = makeInspectEl('div', 'au-panel');
  const wd = makeInspectEl('div', 'au-wd');
  const card = makeInspectEl('div', 'au-wd-blob', { 'data-au-wd-card': key, 'data-au-wd-mode': 'md' });
  const hd = makeInspectEl('div', 'au-wd-blobhd');
  const view = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-view': key, 'aria-pressed': 'false' });
  view.textContent = 'Raw';
  const copyBtn = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-copy': 'blob', 'data-au-wd-key': key });
  copyBtn.textContent = 'Copy';
  hd.add(view, copyBtn);
  const body = makeInspectEl('div', 'au-wd-blobbody');
  const md = makeInspectEl('div', 'au-wd-md', { 'data-au-wd-md': key });
  const raw = makeInspectEl('div', 'au-code au-wd-blobsrc au-wd-rawsrc');
  body.add(md, raw);
  card.add(hd, body);
  wd.add(card);
  panel.add(wd);
  const win = { id: 'md-' + key };
  f.I.bind(panel, win, res);
  return { res, panel, card, view, copyBtn, md, win };
}

test('blob classification: json, markup, code, prose, and size guard', () => {
  const I = loadInspector();
  assert.equal(I.classifyBlob('{"a":[1,2]}'), 'json');
  assert.equal(I.classifyBlob('[1, 2, 3]'), 'json');
  assert.equal(I.classifyBlob('<?xml version="1.0"?>\n<root><a/></root>'), 'markup');
  assert.equal(I.classifyBlob('<div class="x">hi</div>'), 'markup');
  assert.equal(I.classifyBlob('<!DOCTYPE html>\n<html></html>'), 'markup');
  assert.equal(I.classifyBlob('function f(a) {\n  return a + 1;\n}\nconst x = f(2);'), 'code');
  assert.equal(I.classifyBlob('diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@'), 'code');
  assert.equal(I.classifyBlob('# Plan\n\nShip the feature.\n- step one\n- step two'), 'prose');
  assert.equal(I.classifyBlob('Plain sentence with (one) aside.'), 'prose');
  assert.equal(I.classifyBlob('{not json at all'), 'prose');
  assert.equal(I.classifyBlob('word '.repeat(14000)), 'plain', '> 64 KiB is plain');
  assert.equal(I.classifyBlob('x\n'.repeat(4001)), 'plain', 'too many lines is plain');
});

test('prose blob renders a Markdown placeholder, Raw toggle and escaped raw lines', () => {
  const I = loadInspector();
  const text = '# Title <b>x</b>\n- a';
  const res = I.render(doEvent('return ws.blob("P")', { P: text, J: '{"a":1}' }), 'in', { wrap: true });
  assert.match(res.html, /data-au-wd-card="P"[^>]*data-au-wd-mode="md"/);
  assert.match(res.html, /<div class="au-wd-md" data-au-wd-md="P"><\/div>/);
  assert.match(res.html, /data-au-wd-view="P" aria-pressed="false"/);
  assert.match(res.html, /au-wd-blobsrc au-wd-rawsrc/);
  assert.ok(!res.html.includes('<b>x</b>'), 'raw blob text is escaped in HTML');
  assert.match(res.html, /&lt;b&gt;x&lt;\/b&gt;/);
  assert.ok(!/data-au-wd-card="J"[^>]*data-au-wd-mode/.test(res.html), 'json blob has no Markdown mode');
  assert.ok(!/data-au-wd-view="J"/.test(res.html), 'json blob has no Raw toggle');
  assert.match(res.html, /· json/);
  assert.match(res.html, /· markdown/);
});

test('bind mounts prose blobs as .au-wd-md-* DOM', () => {
  const f = inspectorFixture();
  const text = '# Head\n\nSome **bold** and `code` text.\n- item one\n1. first\n> quoted\n```js\nlet a = 1;\n```\n| a | b |\n|---|---|\n| 1 | 2 |\n---\n[site](https://example.com/x)';
  const m = mdCardWindow(f, 'P', text);
  assert.equal(m.md.getAttribute('data-au-wd-mounted'), '1');
  const h = m.md.querySelector('.au-wd-md-h1');
  assert.ok(h, 'heading mounted');
  assert.equal(h.getAttribute('aria-level'), '1');
  assert.equal(h.textContent, 'Head');
  assert.ok(m.md.querySelector('strong'), 'strong');
  assert.equal(m.md.querySelector('.au-wd-md-code').textContent, 'code');
  assert.equal(m.md.querySelectorAll('.au-wd-md-li').length, 2);
  assert.equal(m.md.querySelector('.au-wd-md-li .au-wd-md-bullet').textContent, '•');
  assert.ok(m.md.querySelector('.au-wd-md-quote'), 'blockquote');
  assert.equal(m.md.querySelector('.au-wd-md-pre').textContent, 'let a = 1;');
  const cells = m.md.querySelectorAll('.au-wd-md-table td').map((c) => c.textContent.trim());
  assert.deepEqual(cells, ['1', '2']);
  assert.deepEqual(m.md.querySelectorAll('.au-wd-md-table th').map((c) => c.textContent.trim()), ['a', 'b']);
  assert.ok(m.md.querySelector('.au-wd-md-hr'), 'hr');
  const a = m.md.querySelector('a');
  assert.equal(a.getAttribute('href'), 'https://example.com/x');
  assert.equal(a.getAttribute('rel'), 'noopener noreferrer');
  assert.equal(a.getAttribute('target'), '_blank');
  assert.ok(m.md.descendants().every((n) => !n.attrs || /^(?:au-wd-md-|$)/.test(n.className) || n.className === ''), 'only au-wd-md-* classes');
});

test('Markdown never turns raw HTML into elements and refuses unsafe links', () => {
  const f = inspectorFixture();
  const text = 'Hi <script>alert(1)</script>\n<img src=x onerror=alert(2)>\n[bad](javascript:alert(3)) [mail](mailto:a@b.co) [ok](http://ok.test)\n<iframe src="https://evil.test"></iframe>';
  const m = mdCardWindow(f, 'X', text);
  const all = m.md.descendants().filter((n) => n.tagName);
  const tags = new Set(all.map((n) => n.tagName));
  ['SCRIPT', 'IMG', 'IFRAME', 'B'].forEach((t) => assert.ok(!tags.has(t), 'no ' + t + ' element'));
  all.forEach((n) => Object.keys(n.attrs).forEach((k) => assert.ok(!/^on/i.test(k), 'no handler attribute ' + k)));
  assert.ok(m.md.textContent.includes('<script>alert(1)</script>'), 'script kept as text');
  assert.ok(m.md.textContent.includes('<img src=x onerror=alert(2)>'), 'img kept as text');
  const hrefs = m.md.querySelectorAll('a').map((x) => x.getAttribute('href'));
  assert.deepEqual(hrefs, ['mailto:a@b.co', 'http://ok.test']);
  assert.ok(m.md.textContent.includes('bad'), 'unsafe link label stays as text');
});

test('Raw/Rendered toggle round-trips and Copy copies the raw blob', () => {
  const copied = [];
  const f = inspectorFixture({ copyText: (t) => copied.push(t) });
  const text = '## Notes\n- **one**\n- two <tag>';
  const m = mdCardWindow(f, 'N', text);
  m.view.dispatchEvent({ type: 'click' });
  assert.equal(m.card.getAttribute('data-au-wd-mode'), 'raw');
  assert.equal(m.view.getAttribute('aria-pressed'), 'true');
  assert.equal(m.view.textContent, 'Rendered');
  m.copyBtn.dispatchEvent({ type: 'click' });
  assert.deepEqual(copied, [text], 'raw view copies the original blob');
  m.view.dispatchEvent({ type: 'click' });
  assert.equal(m.card.getAttribute('data-au-wd-mode'), 'md');
  assert.equal(m.view.getAttribute('aria-pressed'), 'false');
  assert.equal(m.view.textContent, 'Raw');
  m.copyBtn.dispatchEvent({ type: 'click' });
  assert.deepEqual(copied, [text, text], 'rendered view copies the original blob');
  f.I.dispose(m.win);
});

test('prose degrades to plain numbered lines without WsMdParser', () => {
  const I = loadInspector(null, { noMd: true });
  const res = I.render(doEvent('return ws.blob("P")', { P: '# Title\n- a' }), 'in', { wrap: true });
  assert.ok(!/data-au-wd-md=/.test(res.html), 'no Markdown placeholder');
  assert.ok(!/data-au-wd-view=/.test(res.html), 'no Raw toggle');
  assert.ok(!/data-au-wd-mode=/.test(res.html));
  assert.match(res.html, /# Title/);

  // Parser present at render time but gone at bind time: fall back to raw.
  const f = inspectorFixture();
  delete f.winObj.WsMdParser;
  const m = mdCardWindow(f, 'P', '# Title');
  assert.equal(m.card.getAttribute('data-au-wd-mode'), 'raw');
  assert.equal(m.view.hidden, true);
  assert.equal(m.md.getAttribute('data-au-wd-mounted'), null);
});

test('oversized blob stays plain escaped lines with no Markdown or toggle', () => {
  const I = loadInspector();
  const big = '# heading <x>\n' + 'lorem ipsum '.repeat(6000);
  const res = I.render(doEvent('return ws.blob("B")', { B: big }), 'in', { wrap: true });
  assert.ok(!/data-au-wd-md=/.test(res.html));
  assert.ok(!/data-au-wd-view=/.test(res.html));
  assert.match(res.html, /&lt;x&gt;/);
  assert.match(res.html, /truncated preview/);
});

test('blob popover emits a Markdown placeholder for prose', () => {
  const f = inspectorFixture();
  const m = f.mountWindow(3, { A: '# Pop\n- item' });
  m.ref.dispatchEvent({ type: 'click' });
  assert.match(m.pop.innerHTML, /data-au-wd-mode="md"/);
  assert.match(m.pop.innerHTML, /data-au-wd-md-pop="A"/);
  const j = inspectorFixture().mountWindow(4, { A: '{"k":1}' });
  j.ref.dispatchEvent({ type: 'click' });
  assert.ok(!/data-au-wd-md-pop/.test(j.pop.innerHTML), 'json popover keeps code lines');
});

test('formatter: minified one-liner becomes indented multi-line', () => {
  const I = loadInspector();
  assert.equal(I.shouldFormat(MINI), true);
  const out = I.formatCode(MINI);
  const lines = out.split('\n');
  assert.ok(lines.length > 10, 'broken into statements');
  assert.ok(lines.some((l) => /^ {2}\S/.test(l)) && lines.some((l) => /^ {4}\S/.test(l)), 'nested indentation');
  assert.ok(lines.includes('for(let i=0; i<3; i++) {'), 'for header keeps its ; inline');
  assert.ok(lines.some((l) => /^ {2}delta:\{epsilon:true, zeta:null\},$/.test(l)), 'short object literal stays inline');
  assert.ok(lines.some((l) => /^\} catch\(e\) \{$/.test(l)), 'catch joins the closing brace');
});

test('formatter preserves strings, templates, comments and regex verbatim', () => {
  const I = loadInspector();
  const out = I.formatCode(MINI);
  assert.deepEqual(sigTokens(I, out), sigTokens(I, MINI), 'same token sequence apart from whitespace');
  ['`a${i}b${ {k:1}.k }`', '/a;b{/g', '"s;{"', '/* blk; */', '// tail', '"two"'].forEach((s) => assert.ok(out.includes(s), 'verbatim ' + s));
  assert.ok(out.includes('x*2/3'), 'division stays division');
});

test('formatter leaves multi-line scripts 1:1', () => {
  const I = loadInspector();
  const code = 'const a = 1;\nconst b = ws.blob("K");\n' + '// ' + 'x'.repeat(200) + '\nreturn a;';
  assert.equal(I.shouldFormat(code), false);
  const res = I.render(doEvent(code, { K: 'v' }), 'in', { wrap: true });
  const pane = codePane(res.html);
  assert.equal((pane.match(/class="au-line"/g) || []).length, code.split('\n').length, 'line count unchanged');
  assert.ok(!/>formatted</.test(res.html));
  assert.equal(I.shouldFormat('let a=1;'), false, 'short one-liner not formatted');
});

test('formatted code keeps ws.blob() chips and Copy uses the raw code', () => {
  const copied = [];
  const f = inspectorFixture({ copyText: (t) => copied.push(t) });
  const res = f.I.render(doEvent(MINI, { K1: 'v' }), 'in', { wrap: true });
  assert.match(res.html, />formatted</);
  const pane = codePane(res.html);
  assert.ok((pane.match(/class="au-line"/g) || []).length > 10);
  assert.match(pane, /class="au-wd-ref"[^>]*data-au-wd-blob="K1"/);
  assert.equal(res.wsdo.code, MINI);
  assert.equal(res.plainText, MINI);
  const panel = makeInspectEl('div', 'au-panel');
  const wd = makeInspectEl('div', 'au-wd');
  const copyBtn = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-copy': 'code' });
  wd.add(copyBtn);
  panel.add(wd);
  f.I.bind(panel, { id: 'fmt' }, res);
  copyBtn.dispatchEvent({ type: 'click' });
  assert.deepEqual(copied, [MINI]);
});

test('formatter falls back on oversized, unbalanced or unterminated input', () => {
  const I = loadInspector();
  const huge = 'a=1;'.repeat(17000);
  assert.ok(huge.length > 65536);
  assert.equal(I.shouldFormat(huge), false);
  const res = I.render(doEvent(huge), 'in', { wrap: true });
  assert.ok(res && !/>formatted</.test(res.html), 'oversized renders unformatted');
  assert.equal(I.formatCode('foo(a;{b}' + ';x'.repeat(100)), null, 'unbalanced');
  assert.equal(I.formatCode('let s="abc;' + 'y;'.repeat(100)), null, 'unterminated string');
  assert.equal(I.formatCode('let t=`a${b;' + 'z;'.repeat(100)), null, 'unterminated template');
  const bad = 'if(x){y();' + 'z();'.repeat(60);
  const badRes = I.render(doEvent(bad), 'in', { wrap: true });
  assert.ok(badRes && !/>formatted</.test(badRes.html), 'unbalanced renders raw');
  assert.equal((codePane(badRes.html).match(/class="au-line"/g) || []).length, 1);
});

test('formatter caps indentation depth and output size on deeply nested minified objects', () => {
  const I = loadInspector();
  // 50 levels stays within the 4 KiB output budget and caps indentation at 16 levels (32 spaces).
  const mid = '{a:'.repeat(50) + '1' + '}'.repeat(50);
  assert.equal(I.shouldFormat(mid), true);
  const midOut = I.formatCode(mid);
  assert.equal(typeof midOut, 'string');
  const maxIndent = midOut.split('\n').reduce((m, l) => Math.max(m, /^ */.exec(l)[0].length), 0);
  assert.equal(maxIndent, 32, 'indentation capped at 16 two-space levels');

  // 3000 levels and max-under-FMT_MAX objects stay bounded and fall back cleanly without throwing.
  for (const depth of [3000, 16380]) {
    const deep = '{a:'.repeat(depth) + '1' + '}'.repeat(depth);
    assert.ok(deep.length <= 65536, 'stays under FMT_MAX at depth ' + depth);
    assert.equal(I.shouldFormat(deep), true);
    const out = I.formatCode(deep);
    assert.ok(out === null || (out.length <= 262144 && out.length <= deep.length * 4), 'bounded output or fallback at depth ' + depth);
    const res = I.render(doEvent(deep), 'in', { wrap: true });
    assert.ok(res && res.wsdo, 'render succeeds at depth ' + depth);
    if (out === null) {
      assert.ok(!/>formatted</.test(res.html), 'exceeded output cap falls back to raw');
      assert.equal((codePane(res.html).match(/class="au-line"/g) || []).length, 1);
    }
  }
});

test('scanSpawns groups children in one pass so querySelectorAll count is O(1) across groups', () => {
  function runCase(groupCount) {
    const { M, root, byId } = loadMotion();
    const list = new El('ul', 'au-calls');
    const groups = [];
    for (let g = 0; g < groupCount; g++) {
      const id = 'g' + g;
      const head = new El('div', 'conv-row au-row au-do-head', { 'data-sumi': 'wsdo', 'data-do-group': id });
      const headTool = new El('span', 'au-tool'); headTool.textContent = 'ws/do';
      head.add(new El('span', 'row-content').add(headTool));
      const groupLi = new El('li', 'au-do-group', { 'data-do-id': id }).add(head);
      list.add(groupLi);
      const rows = [];
      for (let s = 0; s < 3; s++) {
        const c = callRow('agent.spawn_playbook', JSON.stringify({ playbook: 'pb-' + g, label: 'lbl-' + g + '-' + s, tier: 'small' }), 'spawn', id + '-c' + s);
        list.add(new El('li', 'au-do-child', { 'data-do-id': id }).add(c.det));
        rows.push(c.row);
      }
      groups.push({ groupLi, head, rows });
    }
    const convo = byId(new El('div'), 'convo').add(list);
    root.add(convo);

    let convoQsa = 0, convoQs = 0, listQsa = 0, listQs = 0;
    const origConvoQsa = convo.querySelectorAll.bind(convo);
    const origConvoQs = convo.querySelector.bind(convo);
    const origListQsa = list.querySelectorAll.bind(list);
    const origListQs = list.querySelector.bind(list);
    convo.querySelectorAll = (sel) => { convoQsa++; return origConvoQsa(sel); };
    convo.querySelector = (sel) => { convoQs++; return origConvoQs(sel); };
    list.querySelectorAll = (sel) => { listQsa++; return origListQsa(sel); };
    list.querySelector = (sel) => { listQs++; return origListQs(sel); };

    const fx = [];
    const eng = { spawnFX: (li, info) => { fx.push([li, info.count]); return true; } };
    const decorated = M.scanSpawns([convo], true, eng);
    return { decorated, groups, fx, convoQsa, convoQs, listQsa, listQs };
  }

  const one = runCase(1);
  const many = runCase(25);
  assert.equal(one.decorated, 1);
  assert.equal(many.decorated, 25);
  assert.equal(many.fx.length, 2, 'burst remains capped at last 2 groups');
  many.groups.forEach(({ groupLi, head, rows }) => {
    assert.equal(groupLi.getAttribute('data-wsdp-spawn'), '3');
    assert.equal(head.querySelector('.d-wsdp-robots').getAttribute('data-wsdp-count'), '3');
    assert.equal(groupLi.querySelector('.d-wsdp-cards'), null);
    rows.forEach((r) => assert.equal(r.getAttribute('data-wsdp-spawn-row'), '1'));
  });
  assert.equal(many.convoQsa, one.convoQsa, 'convo querySelectorAll count is constant across group counts');
  assert.equal(many.convoQs, 0, 'no fallback convo.querySelector calls');
  assert.equal(many.listQsa, 0, 'no per-group list.querySelectorAll calls');
  assert.equal(many.listQs, 0, 'no per-row list.querySelector calls');
});

test('scanSpawns skips JSON.parse on unchanged finished flat rows and refreshes when hydrated', () => {
  let parseCalls = 0;
  const wrappedJSON = {
    parse: (s) => { parseCalls++; return JSON.parse(s); },
    stringify: JSON.stringify,
  };
  const { M, root, byId } = loadMotion({ JSON: wrappedJSON });
  const list = new El('ol', 'au-calls');
  const coded = callRow('mcp_ws_do', JSON.stringify({ code: 'ws.agent.spawn({ prompt: "x" });' }), 'tool', 'flat1');
  const li = new El('li').add(coded.det);
  list.add(li);
  const convo = byId(new El('div'), 'convo').add(list);
  root.add(convo);

  assert.equal(M.scanSpawns([convo], false, null), 1);
  assert.equal(parseCalls, 1);
  assert.equal(li.getAttribute('data-wsdp-spawn'), '1');

  // Re-scan while finished and unchanged skips JSON.parse.
  assert.equal(M.scanSpawns([convo], false, null), 1);
  assert.equal(parseCalls, 1, 'unchanged finished flat row does not re-parse');

  // Changing data-spawn-count invalidates the cached signature and updates badges.
  li.setAttribute('data-spawn-count', '4');
  assert.equal(M.scanSpawns([convo], false, null), 1);
  assert.equal(parseCalls, 2, 'hydrated data-spawn-count triggers re-parse');
  assert.equal(li.getAttribute('data-wsdp-spawn'), '4');
});

test('WsDoInspect.dispose restores Copy button label from data-au-wd-label when clearing pending copy timer', () => {
  const f = inspectorFixture();
  const m = f.mountWindow(31);
  m.copyBtn.dispatchEvent({ type: 'click' });
  assert.equal(m.copyBtn.textContent, 'Copied');
  assert.equal(m.copyBtn.getAttribute('data-au-wd-label'), 'Copy code');
  assert.equal(f.timers.size, 1);
  f.I.dispose(m.win);
  assert.equal(f.timers.size, 0);
  assert.equal(m.copyBtn.textContent, 'Copy code', 'Copied label restored on dispose');

  // Also restores "Copy failed" when clipboard/copyText is unavailable.
  const fFail = inspectorFixture({ copyText: null });
  const ctx = {
    window: Object.assign({}, fFail.winObj, { isSecureContext: false }),
    document: { documentElement: fFail.root, createElement: (t) => makeInspectEl(t), createTextNode: (s) => ({ nodeType: 3, textContent: String(s), children: [], parentNode: null }) },
    setTimeout: (fn, ms) => { const id = fFail.timers.size + 1; fFail.timers.set(id, { id, fn, ms }); return id; },
    clearTimeout: (id) => { fFail.timers.delete(id); },
  };
  const IFail = loadInspector(ctx);
  const panel = makeInspectEl('div', 'au-panel');
  const wd = makeInspectEl('div', 'au-wd');
  const btn = makeInspectEl('button', 'au-wd-btn', { 'data-au-wd-copy': 'code' });
  btn.textContent = 'Copy code';
  wd.add(btn);
  panel.add(wd);
  const win = { id: 32 };
  IFail.bind(panel, win, { wsdo: { tab: 'in', code: 'return 1', blobs: {} } });
  btn.dispatchEvent({ type: 'click' });
  assert.equal(btn.textContent, 'Copy failed');
  assert.equal(fFail.timers.size, 1);
  IFail.dispose(win);
  assert.equal(fFail.timers.size, 0);
  assert.equal(btn.textContent, 'Copy code', 'Copy failed label restored on dispose');
});

test('motions M1-M4: monotone timing, in-canvas paths, M4 hop is short with two beats, flocks fan out', () => {
  const { M } = loadMotion();
  const g = { x: 14, y: 220, tx: 380, ty: 24, bw: 420, bh: 260 };
  ['m1', 'm2', 'm3', 'm4'].forEach((m) => {
    let seed = 7;
    const rng = () => { seed = (seed * 16807) % 2147483647; return seed / 2147483647; };
    const fl = M.butterflyFlight(rng, 0, m);
    assert.equal(fl.v.motion, m);
    let prev = -1;
    for (let u = 0; u <= 1.0001; u += 0.02) {
      const p = M.butterflyTime(u, fl.knots);
      assert.ok(p >= prev - 1e-9, m + ' progress is monotone');
      prev = p;
    }
    const path = M.butterflyPath(g, fl.v);
    path.xs.forEach((x, i) => {
      assert.ok(x >= 0 && x <= g.bw && path.ys[i] >= 0 && path.ys[i] <= g.bh, m + ' path stays inside the canvas');
    });
    assert.ok(Math.abs(path.xs[0] - 14) < 1 && Math.abs(path.ys[0] - 220) < 1, m + ' launches from the robot icon');
    if (m === 'm4') {
      assert.ok(fl.dur >= 0.48 && fl.dur <= 0.55, 'Breeze Hop is ~480-550ms');
      assert.ok(Math.abs(fl.wing.flap * fl.dur - 2) < 1e-9, 'exactly two wingbeats');
    }
    const gap = M.butterflyGap(rng);
    assert.ok(gap >= 0.075 && gap <= 0.09, m + ' flock stagger 75-90ms');
    const b1 = M.butterflyFlight(rng, 1, m), b2 = M.butterflyFlight(rng, 2, m);
    assert.ok(b1.v.fan > 0 && b2.v.fan < 0, m + ' later butterflies fan to opposite sides');
  });
});

// --- Quiet Ink lock-in and the M1-M4 trajectory bag ---

test('no dev preview switcher or preset hooks remain in the shipped assets', () => {
  const read = (n) => readAssetSource('wsdashboard', n);
  const files = ['dashboard-conv-motion.js', 'dashboard-conv-motion.css', 'dashboard-audit-rows.js', 'dashboard-audit.css', 'dashboard-audit-window.js', 'dashboard-audit.js'];
  files.forEach((n) => {
    const src = read(n);
    assert.ok(!/WsDoPreviewDev|wsdoPreview|d-wsdp-dev|d-wsdp-card|data-wsdp-preset|data-wsdp-motion|data-wsdp-preview|PHASE 2/.test(src), n + ' carries no preview scaffolding');
  });
  // Runtime: loading the motion and inspector scripts mounts no switcher.
  const { M, root } = loadMotion();
  const I = loadInspector();
  assert.ok(I && M);
  ['SPAWN_PRESETS', 'spawnPresetOf', 'spawnMotionOf', 'previewSpawnFX'].forEach((k) => assert.equal(M[k], undefined, k + ' is gone'));
  assert.equal(root.querySelector('.d-wsdp-dev'), null);
  assert.equal(root.getAttribute('data-wsdp-preset'), null);
  assert.equal(root.getAttribute('data-wsdp-motion'), null);
});

test('shuffleMotionBag: a permutation of all four that never opens with an avoided motion', () => {
  const { M } = loadMotion();
  assert.deepEqual(Array.from(M.SPAWN_MOTIONS), ['m1', 'm2', 'm3', 'm4']);
  assert.ok(Object.isFrozen(M.SPAWN_MOTIONS));
  const sorted = (b) => Array.from(b).sort().join(',');
  const fronts = new Set();
  for (let seed = 1; seed <= 200; seed++) {
    const bag = M.shuffleMotionBag(seeded(seed));
    assert.equal(sorted(bag), 'm1,m2,m3,m4', 'permutation');
    fronts.add(bag[0]);
    M.SPAWN_MOTIONS.forEach((x) => {
      const b = M.shuffleMotionBag(seeded(seed), [x]);
      assert.equal(sorted(b), 'm1,m2,m3,m4');
      assert.notEqual(b[0], x, 'avoid=[' + x + '] never leads, seed ' + seed);
    });
    const three = M.shuffleMotionBag(seeded(seed), ['m1', 'm3', 'm4']);
    assert.equal(three[0], 'm2', 'with three avoided the remaining one leads');
    assert.equal(sorted(three), 'm1,m2,m3,m4');
  }
  assert.equal(fronts.size, 4, 'every motion can open a bag');
  assert.notEqual(M.shuffleMotionBag(seeded(1)), M.SPAWN_MOTIONS, 'returns a new array');
  // A degenerate rng (always 1 or 0) still yields a permutation.
  assert.equal(sorted(M.shuffleMotionBag(() => 1)), 'm1,m2,m3,m4');
  assert.equal(sorted(M.shuffleMotionBag(() => 0)), 'm1,m2,m3,m4');
});

test('spawn bag: consecutive butterflies never repeat and every aligned window of four plays all four', () => {
  for (const seed of [3, 11, 29, 47]) {
    const f = spawnFixture({ seed });
    const draws = [];
    for (let i = 0; i < 16; i++) {
      assert.equal(f.eng.spawnFX(f.group, { count: 1 }), true);
      const all = flown(f);
      draws.push(all[all.length - 1][0]);
      f.eng.cancelSpawnFx();
    }
    for (let i = 1; i < draws.length; i++) assert.notEqual(draws[i], draws[i - 1], 'seed ' + seed + ' repeats at ' + i + ': ' + draws.join(' '));
    for (let i = 0; i < draws.length; i += 4) assert.equal(draws.slice(i, i + 4).sort().join(','), 'm1,m2,m3,m4', 'window ' + i + ' of seed ' + seed);
  }
});

test('spawn bag: a flock straddling a bag boundary still flies distinct motions', () => {
  for (const seed of [3, 11, 29, 47, 83]) {
    const f = spawnFixture({ seed });
    // Two singles leave two motions in the bag; the 3-butterfly flock takes
    // them and draws its third from a fresh bag.
    f.eng.spawnFX(f.group, { count: 1 });
    f.eng.spawnFX(f.group, { count: 1 });
    f.eng.spawnFX(f.group, { count: 3 });
    const all = flown(f);
    const flock = all[2];
    assert.equal(flock.length, 3);
    assert.equal(new Set(flock).size, 3, 'seed ' + seed + ' flock ' + flock.join(' '));
    assert.notEqual(flock[0], all[1][0], 'no repeat across spawns');
    // A single after three leftovers: bag of one, then a 4-flock straddles.
    const g = spawnFixture({ seed });
    for (let i = 0; i < 3; i++) g.eng.spawnFX(g.group, { count: 1 });
    g.eng.spawnFX(g.group, { count: 4 });
    const four = flown(g)[3];
    assert.equal(four.slice().sort().join(','), 'm1,m2,m3,m4', 'seed ' + seed + ' 4-flock ' + four.join(' '));
  }
});

test('spawn bag: a 4-butterfly spawn flies all four motions and never more than BUTTERFLY_MAX', () => {
  const f = spawnFixture({ seed: 5 });
  assert.equal(f.eng.spawnFX(f.group, { count: 4 }), true);
  assert.equal(flown(f)[0].slice().sort().join(','), 'm1,m2,m3,m4');
  assert.equal(f.eng.spawnFX(f.group, { count: 9 }), true);
  const nine = flown(f)[1];
  assert.equal(nine.length, 4, 'capped at four butterflies');
  assert.equal(new Set(nine).size, 4);
});

test('spawn FX is blocked by reduced motion and draws no motion while blocked', () => {
  const f = spawnFixture({ seed: 7 });
  f.eng.setReducedMotion(true);
  assert.equal(f.eng.spawnFX(f.group, { count: 2 }), false);
  assert.equal(f.eng.spawnBlockReason(), 'reduced-motion');
  assert.equal(f.eng.getState().spawnFx.length, 0);
  assert.equal(f.anims.length, 0, 'no WAAPI pulse under reduced motion');
  f.eng.setReducedMotion(false);
  // The bag did not advance while blocked: the first allowed spawn opens the
  // same bag a fresh engine with this seed opens.
  const fresh = spawnFixture({ seed: 7 });
  fresh.eng.spawnFX(fresh.group, { count: 4 });
  const g = spawnFixture({ seed: 7 });
  g.eng.setReducedMotion(true);
  g.eng.spawnFX(g.group, { count: 4 });
  g.eng.setReducedMotion(false);
  g.eng.spawnFX(g.group, { count: 4 });
  assert.deepEqual(flown(g)[0], flown(fresh)[0]);
});
