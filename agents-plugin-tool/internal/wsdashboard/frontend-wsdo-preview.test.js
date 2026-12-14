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
  assert.equal(chips.querySelector('.d-wsdp-robots').getAttribute('data-wsdp-count'), '3');
  assert.equal(chips.querySelectorAll('.d-wsdp-robot').length, 3);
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
  const eng = { spawnFX: (li, preset, info) => { fx.push([li, info.count]); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 2);
  assert.equal(liCoded.getAttribute('data-wsdp-spawn'), '2');
  assert.equal(liCoded.getAttribute('data-wsdp-flat'), '1');
  const chips = coded.row.querySelector('.d-wsdp-chips');
  assert.equal(chips.querySelectorAll('.d-wsdp-robot').length, 2);
  assert.match(chips.querySelector('.d-wsdp-robots').getAttribute('title'), /^2 subagent spawns: delegate-implementer/);
  assert.equal(chips.querySelector('.d-wsdp-chip').textContent, 'delegate-implementer');
  assert.equal(liCoded.querySelectorAll('.d-wsdp-card').length, 1);
  assert.equal(liSummed.getAttribute('data-wsdp-spawn'), '1');
  const inferredBots = summed.row.querySelector('.d-wsdp-robots');
  assert.equal(inferredBots.querySelectorAll('.d-wsdp-robot').length, 1, 'summary-only row gets one robot');
  assert.match(inferredBots.getAttribute('aria-label'), /count from the call summary/);
  assert.ok(!/spawn/.test(inferredBots.textContent), 'no text word in the badge');
  assert.equal(liSummed.querySelectorAll('.d-wsdp-card').length, 0, 'no card for an inferred spawn');
  assert.equal(liPlain.getAttribute('data-wsdp-spawn'), null);
  assert.equal(liNotDo.getAttribute('data-wsdp-spawn'), null);
  assert.deepEqual(fx, [[liCoded, 2], [liSummed, 1]]);

  M.scanSpawns([convo], true, eng);
  assert.equal(coded.row.querySelectorAll('.d-wsdp-chips').length, 1);
  assert.equal(fx.length, 2, 're-scan fires no new effect');
});

test('robot badges: one #i-agents pill per agent, capped at 5 with +N, data-spawn-count wins', () => {
  const { M, root, byId } = loadMotion();
  assert.equal(M.MAX_INDIVIDUAL_BADGES, 5);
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
  const eng = { spawnFX: (li, preset, info) => { fx.push(info.count); return true; } };
  assert.equal(M.scanSpawns([convo], true, eng), 3);

  const bots = (x) => x.row.querySelector('.d-wsdp-robots');
  assert.equal(bots(one).querySelectorAll('.d-wsdp-robot').length, 1);
  assert.equal(bots(three).querySelectorAll('.d-wsdp-robot').length, 3);
  assert.equal(three.li.getAttribute('data-wsdp-spawn'), '3');
  assert.match(bots(three).getAttribute('title'), /^3 subagent spawns/, 'hydrated count is exact, not inferred');
  const sevenPills = bots(seven).querySelectorAll('.d-wsdp-robot');
  assert.equal(sevenPills.length, 6, '5 robots + 1 overflow pill');
  const more = sevenPills.filter((p) => p.classList.contains('d-wsdp-robot-more'));
  assert.equal(more.length, 1);
  assert.equal(more[0].textContent, '+2');
  assert.equal(bots(seven).getAttribute('aria-label'), '7 subagent spawns');
  sevenPills.filter((p) => !p.classList.contains('d-wsdp-robot-more')).forEach((p) => {
    assert.match(p.innerHTML, /<svg class="i" aria-hidden="true"><use href="#i-agents"><\/use><\/svg>/);
  });
  assert.equal(zero.li.getAttribute('data-wsdp-spawn'), null, 'data-spawn-count=0 suppresses an inferred spawn');
  assert.deepEqual(fx, [3, 7], 'exact counts drive the effect (latest two per sync)');

  // Hydration arriving later upgrades a decorated row in place.
  one.li.setAttribute('data-spawn-count', '2');
  M.scanSpawns([convo], false, null);
  assert.equal(one.row.querySelectorAll('.d-wsdp-robots').length, 1);
  assert.equal(bots(one).querySelectorAll('.d-wsdp-robot').length, 2);
});

test('butterfly swoop: 1.5s, monotone non-linear timing, loop crest above both ends', () => {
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
  const path = M.butterflyPath(g);
  const ys = Array.from(path.ys), xs = Array.from(path.xs);
  assert.ok(Math.min(...ys) < Math.min(g.y, g.ty) - 60, 'crest rises well above both ends');
  xs.concat(ys).forEach((v) => assert.ok(Number.isFinite(v)));
  assert.ok(Math.min(...xs) >= 10 && Math.max(...xs) <= g.bw - 10, 'x stays inside the canvas');
  assert.ok(Math.min(...ys) >= 10 && Math.max(...ys) <= g.bh - 10, 'y stays inside the canvas');
  const crest = ys.indexOf(Math.min(...ys));
  assert.ok(xs.slice(crest).some((x, i, a) => i > 0 && x < a[i - 1] - .5), 'the path curls back left over the crest');
  const end = M.butterflyPoint(path, 1), start = M.butterflyPoint(path, 0);
  assert.ok(Math.abs(end.x - g.tx) < .5 && Math.abs(end.y - g.ty) < .5, 'lands on the badge');
  assert.ok(Math.abs(start.x - g.x) < .5 && Math.abs(start.y - g.y) < .5, 'launches from the row');
  const mid = M.butterflyPoint(path, .5);
  assert.ok(Math.abs(Math.hypot(mid.ax, mid.ay) - 1) < 1e-9, 'unit tangent');
  // A cramped canvas still clamps every point inside.
  const tight = M.butterflyPath({ x: 5, y: 30, tx: 300, ty: 2, bw: 320, bh: 90 }, { dx: 40, dy: -30, dr: 3 });
  Array.from(tight.ys).forEach((y) => assert.ok(y >= 10 && y <= 80));
  Array.from(tight.xs).forEach((x) => assert.ok(x >= 10 && x <= 310));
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

test('butterfly flights are organic: randomized per flight, deterministic per seed', () => {
  const { M } = loadMotion();
  const g = { x: 140, y: 520, tx: 450, ty: 700, bw: 537, bh: 721 };
  assert.deepEqual(JSON.parse(JSON.stringify(M.butterflyFlight(seeded(7), 0))), JSON.parse(JSON.stringify(M.butterflyFlight(seeded(7), 0))), 'same seed, same flight');
  const rng = seeded(42);
  const flights = [], crests = new Set(), ends = [];
  for (let i = 0; i < 40; i++) {
    const f = M.butterflyFlight(rng, i % 4);
    flights.push(f);
    assert.ok(f.dur >= 1.35 && f.dur <= 1.65, 'duration ' + f.dur);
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
    assert.ok(Math.min(...ys) < Math.min(g.y, g.ty) - 40, 'every flight still rises above both ends');
    assert.ok(Math.min(...xs) >= 10 && Math.max(...xs) <= g.bw - 10 && Math.min(...ys) >= 10 && Math.max(...ys) <= g.bh - 10);
    crests.add(Math.round(Math.min(...ys)));
    // Flutter leaves launch and landing exact, drifts mid-flight, stays inside.
    const a = M.flutterPoint(path, 0, f.flutter), b = M.flutterPoint(path, 1, f.flutter);
    assert.ok(Math.hypot(a.x - g.x, a.y - g.y) < .5 && Math.hypot(b.x - g.tx, b.y - g.ty) < .5, 'clean launch and landing');
    let drift = 0;
    for (let k = 1; k < 20; k++) {
      const s = k / 20, p = M.flutterPoint(path, s, f.flutter), q = M.butterflyPoint(path, s);
      drift = Math.max(drift, Math.hypot(p.x - q.x, p.y - q.y));
      assert.ok(p.x >= 0 && p.x <= g.bw && p.y >= 0 && p.y <= g.bh);
    }
    assert.ok(drift > .5 && drift <= 7.5, 'gentle air drift ' + drift);
    ends.push(f.dur);
    const gap = M.butterflyGap(rng);
    assert.ok(gap >= .09 && gap <= .22, 'stagger gap ' + gap);
  }
  assert.ok(crests.size > 20, 'crest heights vary across flights');
  assert.ok(new Set(ends.map((d) => d.toFixed(3))).size > 30, 'durations vary');
  assert.ok(flights.some((f) => f.v.curl < .6) && flights.some((f) => f.v.curl > .8), 'both high-crest swoops and full loops occur');
});

test('spawn FX never paints a rectangular sweep or an arbitrary fallback point', () => {
  assert.ok(!/drawSpawnSweep|fillRect\(/.test(motionSrc.slice(motionSrc.indexOf('function spawnFX('), motionSrc.indexOf('function findLiveRegion('))), 'no sweep band');
  assert.ok(!/bw \* \.32|bh \* \.7/.test(motionSrc), 'no arbitrary anchor');
});
