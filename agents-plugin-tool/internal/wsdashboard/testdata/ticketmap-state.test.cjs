'use strict';

// Ticket Map pure state logic (assets/dashboard-ticketmap.js, the
// block between "tm:pure-begin" and "tm:pure-end"), run under vm with no DOM:
// prefs parsing, the stored view, the derived relation map and its bucket
// precedence, search matching, focus history, and the Esc layering.
// Mounted VM cases below cover activation, refresh and session disposal.
// Run: node --test internal/wsdashboard/testdata/ticketmap-*.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(path.resolve(__dirname, '..', 'assets', 'dashboard-ticketmap.js'), 'utf8');
function section(text, start, end) {
  const i = text.indexOf(start), j = text.indexOf(end, i + start.length);
  if (i < 0 || j < 0) throw new Error('missing section ' + start);
  return text.slice(i, j);
}
const ctx = vm.createContext({});
vm.runInContext(section(src, '// tm:pure-begin', '// tm:pure-end'), ctx);
// Values built in the vm realm compare by JSON: a cross-realm object never
// deep-equals strictly.
const plain = v => JSON.parse(JSON.stringify(v));
const arr = s => Array.from(s);

test('prefs parse every field and fall back per field', () => {
  const def = plain(ctx.tmDefaults());
  assert.deepEqual(def, {
    simTh: 15, simUnlinked: false, simRefs: true, simEdgeTh: 24,
    st: { ready: true, todo: true, idea: true, done: true, dropped: true },
    edge: { parent: true, blocked: true, related: false, sim: true }
  });
  for (const raw of [null, '', '{', 'not json', '[1,2]', '42', 'null', '"x"']) {
    assert.deepEqual(plain(ctx.tmPrefs(raw)), def, 'invalid ' + raw);
  }
  const ok = ctx.tmPrefs(JSON.stringify({ simTh: 30, simUnlinked: true, simRefs: false, simEdgeTh: 40,
    st: { idea: false, dropped: false }, edge: { related: true, sim: false } }));
  assert.deepEqual(plain(ok), {
    simTh: 30, simUnlinked: true, simRefs: false, simEdgeTh: 40,
    st: { ready: true, todo: true, idea: false, done: true, dropped: false },
    edge: { parent: true, blocked: true, related: true, sim: false }
  });
  const bad = ctx.tmPrefs(JSON.stringify({ simTh: 9, simEdgeTh: 61, simUnlinked: 'yes', simRefs: 0,
    st: { ready: 'no', todo: false, bogus: false }, edge: [true] }));
  assert.equal(bad.simTh, 15, 'below the slider range');
  assert.equal(bad.simEdgeTh, 24, 'above the edge range');
  assert.equal(bad.simUnlinked, false);
  assert.equal(bad.simRefs, true);
  assert.deepEqual(plain(bad.st), { ready: true, todo: false, idea: true, done: true, dropped: true });
  assert.equal(bad.st.bogus, undefined);
  assert.deepEqual(plain(bad.edge), def.edge);
  assert.equal(ctx.tmPrefs(JSON.stringify({ simTh: 60 })).simTh, 60, 'range is inclusive');
  assert.equal(ctx.tmPrefs(JSON.stringify({ simTh: 10 })).simTh, 10, 'range is inclusive');
  assert.equal(ctx.tmPrefs(JSON.stringify({ simTh: Infinity })).simTh, 15);
  assert.equal(ctx.tmPrefs(JSON.stringify({ simTh: '20' })).simTh, 15, 'a string is not a number');
});

test('the first open shows View B, later the last view', () => {
  assert.equal(ctx.tmView(null), 'B');
  assert.equal(ctx.tmView(''), 'B');
  assert.equal(ctx.tmView('x'), 'B');
  assert.equal(ctx.tmView('c'), 'B');
  assert.equal(ctx.tmView('B'), 'B');
  assert.equal(ctx.tmView('C'), 'C');
});

function payload() {
  const node = (stem, status, cluster, title, extra) => Object.assign({ stem, status, cluster, title, kw: [], preview: '', path: 'ai-docs/tickets/' + status + '/' + stem + '.md' }, extra || {});
  return {
    meta: { open: 5, refs: 1 },
    clusters: [{ id: 0, label: 'Orchard · Grove', hue: 205 }, { id: 1, label: '', hue: 260 }, { id: 2, label: '', misc: true, hue: 300 }],
    nodes: [
      node('260101-epic-orchard', 'ready', 0, 'Orchard platform', { kw: [['orchard', 0], ['grove/plan.go', 1]] }),
      node('260102-feat-pruning', 'todo', 0, 'Pruning schedule', { preview: '## Goal\nTrim the apple rows' }),
      node('260103-feat-harvest', 'todo', 1, 'Harvest crates'),
      node('260104-bug-irrigation', 'idea', 1, 'Irrigation leak'),
      node('260105-chore-sheds', 'ready', 2, ''),
      node('260100-feat-old-fence', 'done', 0, 'Old fence'),
    ],
    edges: [
      [1, 0, 'parent', '', ''],
      [1, 2, 'blocked-by', '', '#phase2'],
      [2, 0, 'related', 'shares crates', ''],
      [0, 2, 'blocked-by', '', ''],
      [3, 5, 'blocked-by', '', ''],
      [0, 0, 'parent', '', ''],
      [0, 9, 'related', '', ''],
      [0, 3, 'bogus', '', ''],
    ],
    sim: [[0, 1, 0.41, [['orchard', 0]], 0], [0, 3, 0.12, [], 1], [0, 2, 0.41, [], 0]],
    clusterKeywords: {}
  };
}
const label = c => c.misc ? 'Misc' : c.label || 'Cluster ' + (c.id + 1);

test('the derived graph carries inverse relations, deg, blockedOpen and the haystack', () => {
  const g = ctx.tmDerive(payload(), label);
  const n = g.nodes;
  assert.equal(n.length, 6);
  assert.deepEqual(plain(g.count), { ready: 2, todo: 2, idea: 1, done: 1, dropped: 0 });
  assert.equal(g.byStem['260103-feat-harvest'], 2);
  assert.deepEqual(arr(n[0].X.get(1).rels), ['child'], 'parent declared on 1 is a child on 0');
  assert.deepEqual(arr(n[1].X.get(0).rels), ['parent']);
  assert.deepEqual(arr(n[2].X.get(1).rels), ['blocks'], 'blocked-by inverse is blocks');
  assert.deepEqual(arr(n[0].X.get(2).rels).sort(), ['blocked-by', 'related'], 'related both ways plus a blocked-by');
  assert.deepEqual(arr(n[2].X.get(0).rels).sort(), ['blocks', 'related']);
  assert.deepEqual(plain(n[2].X.get(0).notes), [{ note: 'shares crates', side: 'out', rel: 'related' }]);
  assert.deepEqual(plain(n[0].X.get(2).notes), [{ note: 'shares crates', side: 'in', rel: 'related' }]);
  assert.equal(n[0].X.has(0), false, 'self edges drop');
  assert.equal(n[0].X.has(9), false, 'out-of-range edges drop');
  assert.equal(n[0].X.has(3), false, 'unknown relations drop');
  assert.equal(n[0].deg, 2, 'deg counts distinct explicit neighbours');
  assert.equal(n[4].deg, 0);
  assert.equal(n[0].blockedOpen, true, 'blocked by an open ticket');
  assert.equal(n[3].blockedOpen, false, 'blocked by a done ref only');
  assert.equal(n[0].simMap.get(3).men, true);
  assert.equal(n[3].simMap.get(0).s, 0.12, 'similarity is symmetric');
  assert.deepEqual(plain(n[0].sim.map(s => s.j)), [1, 2, 3], 'sorted by score, then stem');
  assert.equal(n[4].title, '260105-chore-sheds', 'an empty title falls back to the stem');
  assert.ok(n[0].hay.includes('grove/plan.go') && n[0].hay.includes('orchard · grove'), n[0].hay);
  assert.ok(n[1].hay.includes('trim the apple rows'), 'preview text is searchable');
  assert.ok(n[2].hay.includes('cluster 2'), 'an unnamed cluster label is searchable');
  assert.ok(n[4].hay.includes('misc'));
  assert.equal(n[5].open, false);
  assert.equal(n[0].open, true);
});

test('sim list is capped at 25', () => {
  const p = payload();
  for (let k = 0; k < 40; k++) p.nodes.push({ stem: '2601' + String(10 + k) + '-feat-extra', status: 'idea', cluster: 2, title: 'x' });
  p.sim = p.nodes.slice(1).map((_, k) => [0, k + 1, 0.5, [], 0]);
  const g = ctx.tmDerive(p, label);
  assert.equal(g.nodes[0].simMap.size, p.nodes.length - 1);
  assert.equal(g.nodes[0].sim.length, 25);
});

test('bucket precedence is parent, blocked-by, child, blocks, related', () => {
  const b = rels => ctx.tmBucket(new Set(rels));
  assert.equal(b(['related', 'parent']), 'parent');
  assert.equal(b(['blocks', 'blocked-by', 'child']), 'blocked-by');
  assert.equal(b(['related', 'blocks', 'child']), 'child');
  assert.equal(b(['related', 'blocks']), 'blocks');
  assert.equal(b(['related']), 'related');
  assert.equal(b([]), null);
});

test('search matches every term, case-insensitively', () => {
  const g = ctx.tmDerive(payload(), label);
  assert.equal(ctx.tmHits(g.nodes, ''), null);
  assert.equal(ctx.tmHits(g.nodes, '   '), null);
  assert.deepEqual(arr(ctx.tmHits(g.nodes, 'ORCHARD')).sort(), [0, 1, 5], 'title, stem and cluster label');
  assert.deepEqual(arr(ctx.tmHits(g.nodes, 'orchard  pruning')), [1], 'AND across terms');
  assert.deepEqual(arr(ctx.tmHits(g.nodes, 'orchard nothing')), []);
  assert.deepEqual(plain(ctx.tmTerms('  A  b ')), ['a', 'b']);
  const S = { st: { ready: true, todo: true, idea: true, done: true, dropped: true }, cl: new Set(), hits: ctx.tmHits(g.nodes, 'orchard'), kw: null };
  assert.equal(ctx.tmFirstHit(S, g.nodes), 0, 'ready first');
  S.st.ready = false;
  assert.equal(ctx.tmShown(S, g.nodes[0]), false, 'status filter');
  assert.equal(ctx.tmFirstHit(S, g.nodes), 1, 'then todo');
  S.cl.add(0);
  assert.equal(ctx.tmFirstHit(S, g.nodes), null, 'hidden cluster');
  S.cl.clear(); S.st.ready = true; S.hits = null;
  assert.equal(ctx.tmShown(S, g.nodes[3]), true);
  S.kw = { term: 'crate', cluster: 1, ids: new Set([2]) };
  assert.equal(ctx.tmShown(S, g.nodes[3]), false, 'keyword filter');
  assert.equal(ctx.tmShown(S, g.nodes[2]), true);
});

test('history pushes, truncates, and moves back and forward', () => {
  const S = { hist: [], hp: -1 };
  assert.equal(ctx.tmHistPush(S, 4), true);
  assert.equal(ctx.tmHistPush(S, 4), false, 'the current entry is not pushed again');
  ctx.tmHistPush(S, 7);
  ctx.tmHistPush(S, 9);
  assert.deepEqual(plain(S), { hist: [4, 7, 9], hp: 2 });
  assert.equal(ctx.tmHistMove(S, 1), null, 'no forward at the end');
  assert.equal(ctx.tmHistMove(S, -1), 7);
  assert.equal(ctx.tmHistMove(S, -1), 4);
  assert.equal(ctx.tmHistMove(S, -1), null, 'no back at the start');
  assert.equal(S.hp, 0);
  assert.equal(ctx.tmHistMove(S, 1), 7);
  ctx.tmHistPush(S, 2);
  assert.deepEqual(plain(S), { hist: [4, 7, 2], hp: 2 }, 'a push truncates the forward entries');
  ctx.tmHistPush(S, 4);
  assert.deepEqual(plain(S), { hist: [4, 7, 2, 4], hp: 3 }, 'an older ticket is pushed again');
});

test('a Refresh remaps the history by stem', () => {
  const stems = ['a', 'b', 'c', 'd'];
  const now = { b: 0, d: 1, a: 2 };
  const S = { hist: [0, 1, 2, 1, 3], hp: 3 };
  ctx.tmHistRemap(S, i => stems[i], s => now[s]);
  assert.deepEqual(plain(S), { hist: [2, 0, 1], hp: 1 }, 'a gone stem drops, a repeat collapses, hp follows the current entry');
  const T = { hist: [2, 3], hp: 1 };
  ctx.tmHistRemap(T, i => stems[i], s => now[s]);
  assert.deepEqual(plain(T), { hist: [1], hp: 0 }, 'a gone current entry falls back to the one before');
  const U = { hist: [2], hp: 0 };
  ctx.tmHistRemap(U, i => stems[i], () => undefined);
  assert.deepEqual(plain(U), { hist: [], hp: -1 });
});

test('Esc layering: the first match wins', () => {
  const base = { full: false, pop: false, inQuery: false, query: '', view: 'B', ego: false, kw: false, sel: null, focus: false };
  const step = o => ctx.tmEscStep(Object.assign({}, base, o));
  assert.equal(step({ full: true, pop: true, inQuery: true, query: 'x', focus: true }), 'full');
  assert.equal(step({ pop: true, inQuery: true, query: 'x', focus: true }), 'pop');
  assert.equal(step({ inQuery: true, query: 'x', focus: true }), 'query');
  assert.equal(step({ inQuery: true, query: '', focus: true }), 'unfocus', 'an empty query falls through');
  assert.equal(step({ inQuery: false, query: 'x', focus: true }), 'unfocus', 'a query outside the focused search falls through');
  assert.equal(step({ focus: true }), 'unfocus');
  assert.equal(step({}), 'close');
  assert.equal(step({ view: 'C', ego: true, kw: true, sel: 3 }), 'ego');
  assert.equal(step({ view: 'C', kw: true, sel: 3 }), 'kw');
  assert.equal(step({ view: 'C', sel: 0 }), 'deselect', 'node 0 is a selection');
  assert.equal(step({ view: 'C' }), 'close');
  assert.equal(step({ view: 'C', focus: true }), 'close', 'View B focus does not apply in C');
  assert.equal(step({ view: 'B', kw: true, sel: 3 }), 'close', 'View C layers do not apply in B');
});

test('Esc layering in the docked pane: the sheet closes first and the pane never closes', () => {
  const base = { full: false, pop: false, inQuery: false, query: '', view: 'B', ego: false, kw: false, sel: null, focus: false, sheet: false, docked: true };
  const step = o => ctx.tmEscStep(Object.assign({}, base, o));
  assert.equal(step({ full: true, sheet: true }), 'full');
  assert.equal(step({ pop: true, sheet: true }), 'pop');
  assert.equal(step({ inQuery: true, query: 'x', sheet: true }), 'query');
  assert.equal(step({ sheet: true, focus: true }), 'sheet', 'an open sheet closes before View B unfocuses');
  assert.equal(step({ view: 'C', sheet: true, ego: true, kw: true, sel: 2 }), 'sheet', 'an open sheet closes before View C layers');
  assert.equal(step({ focus: true }), 'unfocus');
  assert.equal(step({ view: 'C', sel: 2 }), 'deselect');
  assert.equal(step({}), 'none', 'the docked pane has nothing to close: Esc passes through');
  assert.equal(step({ view: 'C' }), 'none');
  assert.equal(step({ docked: false }), 'close', 'the expanded #tmback still closes');
});

test('the preview renderer escapes everything first', () => {
  const md = ctx.tmMd;
  assert.equal(md('## Goal <b>\n### Sub\n###### Deep'), '<h4>Goal &lt;b&gt;</h4><h5>Sub</h5><h5>Deep</h5>');
  assert.equal(md('- one `a<b>`\n* **two**\nplain'), '<ul><li>one <code>a&lt;b&gt;</code></li><li><b>two</b></li></ul><p>plain</p>');
  assert.equal(md('```\n<script>alert(1)</script>\n## not a heading\n```'), '<pre>&lt;script&gt;alert(1)&lt;/script&gt;\n## not a heading</pre>');
  assert.equal(md('<img src=x onerror="y">'), '<p>&lt;img src=x onerror=&quot;y&quot;&gt;</p>');
  assert.equal(md('`**not bold**`'), '<p><code>**not bold**</code></p>');
  assert.equal(md('# H1 stays text\n\n'), '<p># H1 stays text</p>');
  assert.equal(md('```\nopen fence'), '<pre>open fence</pre>');
  assert.equal(md(null), '');
});

// Exercise the mounted host as well as the pure state helpers above.
const { mapWorld } = require('./session-swap-voice-ticketmap-overlays.test.cjs');

test('default Ticket Map dock activates without a click only when the page and gallery are visible', async () => {
  const w = mapWorld();
  w.doc.hidden = true;
  await w.drain();
  assert.equal(w.requests.length, 0);
  w.gallery.hidden = true;
  w.visibility(false);
  await w.drain();
  assert.equal(w.requests.length, 0);
  assert.equal(w.dock.firstChild, undefined);

  w.gallery.hidden = false;
  w.galleryChanged();
  await w.drain();
  assert.equal(w.requests.length, 1);
  assert.equal(w.requests[0].url, '/s/old/tickets/graph');
  assert.ok(w.dock.firstChild.classList.contains('d-tm-root'));
  assert.equal(w.tm.S.view, 'C');
  w.visibility(true);
  assert.equal(w.requests[0].signal.aborted, true);
  w.visibility(false);
  await w.drain();
  assert.equal(w.requests.length, 2);
  w.requests[0].reply(payload());
  await w.drain();
  assert.equal(w.tm.data(), null);
  assert.deepEqual(w.counts, { derive: 0, layout: 0 });
  assert.equal(w.byId('tmrefresh').disabled, true);
  w.requests[1].reply(payload());
  await w.drain();
  assert.deepEqual(w.counts, { derive: 1, layout: 1 });
  assert.equal(w.byId('tmrefresh').disabled, false);
});

test('Ctrl+B waits for a selected offscreen dock to slide into view and then focuses it', async () => {
  const w = mapWorld();
  const visible = w.dock.getBoundingClientRect();
  w.dock.getBoundingClientRect = () => ({ ...visible, top: 1890, bottom: 1930 });
  await w.drain();
  assert.equal(w.requests.length, 0);
  w.tm.open();
  await w.drain();
  assert.equal(w.tm.isOpen(), false, 'a gallery transition must not open a modal');
  assert.equal(w.requests.length, 0);
  assert.notEqual(w.doc.activeElement, w.dock);
  w.dock.getBoundingClientRect = () => visible;
  w.intersect();
  await w.drain();
  assert.equal(w.requests.length, 1);
  assert.equal(w.tm.isOpen(), false);
  assert.equal(w.tm.isDocked(), true);
  assert.equal(w.doc.activeElement, w.dock);
  w.reset();
});

function expectedFitCam(w) {
  const probe = w.win.__tmapc, { W, H } = probe.stats();
  const bounds = w.tm.geom.bounds(probe.base().map(([x, y]) => ({ x, y })), () => true);
  return plain(w.tm.geom.fitCam(bounds, W, H, 64, 54, 1.6));
}

test('one derive and layout per current hash, replaced on content change and released on reset', async () => {
  const w = mapWorld(), { tm, requests, counts, byId } = w;
  await w.drain();
  requests[0].reply(payload());
  await w.drain();
  const graph = tm.data(), baseline = graph.settled;
  assert.equal(baseline.length, graph.nodes.length);
  assert.deepEqual(counts, { derive: 1, layout: 1 });
  tm.setView('B');
  await w.drain();
  tm.setView('C');
  await w.drain();
  w.click(byId('tmrefresh'));
  requests[1].reply(payload()); // New objects, identical content.
  await w.drain();
  assert.equal(tm.data(), graph);
  assert.equal(tm.data().settled, baseline);
  assert.equal(byId('tmrefresh').disabled, false);
  assert.deepEqual(counts, { derive: 1, layout: 1 });

  // Frame a real selection first so camFor is populated; losing camFor on
  // graph replacement would recenter onto node 2 instead of keeping setCam.
  const probe = w.win.__tmapc;
  tm.select(2);
  await w.drain();
  const framedCam = plain(tm.S.cam);
  probe.setCam({ x: 123, y: 456, k: 1.7 });
  assert.notDeepEqual(framedCam, { x: 123, y: 456, k: 1.7 });
  assert.deepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });

  const changed = payload();
  changed.nodes[0].preview = 'Only the preview changed';
  w.click(byId('tmrefresh'));
  requests[2].reply(changed);
  await w.drain();
  assert.notEqual(tm.data().hash, graph.hash);
  assert.notEqual(tm.data().settled, baseline);
  assert.equal(tm.data().nodes[0].preview, changed.nodes[0].preview);
  assert.deepEqual(counts, { derive: 2, layout: 2 });
  assert.equal(tm.S.sel, 2);
  assert.deepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
  assert.equal(byId('tmworld').getAttribute('transform'), 'matrix(1.7,0,0,1.7,123,456)');

  w.click(byId('tmrefresh'));
  requests[3].reply(payload());
  await w.drain();
  assert.notEqual(tm.data(), graph, 'returning to the original hash misses the one-entry cache');
  assert.deepEqual(counts, { derive: 3, layout: 3 });
  assert.equal(tm.S.sel, 2);
  assert.deepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });

  const world = byId('tmworld');
  w.reset();
  assert.equal(tm.data(), null);
  assert.deepEqual(plain(tm.S.cam), { x: 0, y: 0, k: 1 });
  assert.equal(world.parentNode, null);
  assert.equal(probe.pos().length, 0);
  assert.equal(probe.base().length, 0);
  assert.equal(probe.stats().W, 0);
  assert.equal(w.frames.size, 0);
  assert.equal(w.win.wsLayoutScheduler.residency().keys, 0);
  w.boot();
  await w.drain();
  requests[4].reply(payload());
  await w.drain();
  assert.deepEqual(counts, { derive: 4, layout: 4 });
  assert.notDeepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('queued explicit Fit overrides preserved camera on same-stem Refresh', async () => {
  const w = mapWorld(), { tm, requests, counts, byId } = w;
  await w.drain();
  requests[0].reply(payload());
  await w.drain();
  tm.select(2);
  await w.drain();
  w.win.__tmapc.setCam({ x: 123, y: 456, k: 1.7 });

  const changed = payload();
  changed.nodes[0].preview = 'Preview changed while Fit queued';
  w.click(byId('tmrefresh'));
  requests[1].reply(changed);
  await w.drain(() => counts.layout === 2);
  w.click(byId('tmzfit'));
  assert.deepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
  await w.drain();
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
  assert.notDeepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
});

test('new or reordered stems refit instead of preserving the old camera', async () => {
  const w = mapWorld(), { tm, requests, byId } = w;
  await w.drain();
  requests[0].reply(payload());
  await w.drain();
  const probe = w.win.__tmapc;

  probe.setCam({ x: 123, y: 456, k: 1.7 });
  const added = payload();
  added.nodes.push({
    stem: '260106-feat-new', status: 'ready', cluster: 0, title: 'New ticket',
    kw: [], preview: '', path: 'ai-docs/tickets/ready/260106-feat-new.md'
  });
  w.click(byId('tmrefresh'));
  requests[1].reply(added);
  await w.drain();
  assert.notDeepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));

  probe.setCam({ x: 123, y: 456, k: 1.7 });
  const reordered = structuredClone(added);
  const swap = idx => (idx === 0 ? 1 : idx === 1 ? 0 : idx);
  [reordered.nodes[0], reordered.nodes[1]] = [reordered.nodes[1], reordered.nodes[0]];
  reordered.edges = reordered.edges.map(([a, b, rel, note, tag]) => [swap(a), swap(b), rel, note, tag]);
  reordered.sim = reordered.sim.map(([a, b, s, terms, men]) => [swap(a), swap(b), s, terms, men]);
  w.click(byId('tmrefresh'));
  requests[2].reply(reordered);
  await w.drain();
  assert.notDeepEqual(plain(tm.S.cam), { x: 123, y: 456, k: 1.7 });
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('camera reset (1:1 and reset after hidden-C same-stem Refresh in View B) refits on re-open', async () => {
  const w = mapWorld(), { tm, requests, byId } = w;
  await w.drain();
  requests[0].reply(payload());
  await w.drain();
  const probe = w.win.__tmapc, { W, H } = probe.stats();

  probe.setCam({ x: 123, y: 456, k: 1.7 });
  w.click(byId('tmz100'));
  await w.drain();
  const resetCam = plain(tm.geom.zoomAt({ x: 123, y: 456, k: 1.7 }, W / 2, H / 2, 1));
  assert.deepEqual(plain(tm.S.cam), resetCam);

  // Refresh same stems while View C is hidden in View B, then reset before C renders.
  tm.setView('B');
  await w.drain();
  const changed = payload();
  changed.nodes[0].preview = 'Preview changed while View C hidden';
  w.click(byId('tmrefresh'));
  requests[1].reply(changed);
  await w.drain();

  w.reset();
  assert.deepEqual(plain(tm.S.cam), { x: 0, y: 0, k: 1 });
  assert.equal(w.frames.size, 0);
  assert.equal(w.win.wsLayoutScheduler.residency().keys, 0);

  w.boot();
  await w.drain();
  requests[2].reply(payload());
  await w.drain();
  tm.setView('C');
  await w.drain();
  assert.notDeepEqual(plain(tm.S.cam), resetCam);
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

const PAN_CAM = { x: 123, y: 456, k: 1.7 };

async function settledGraph(cam = PAN_CAM) {
  const w = mapWorld();
  await w.drain();
  w.requests[0].reply(payload());
  await w.drain();
  if (cam) w.win.__tmapc.setCam(cam);
  return w;
}

async function refreshPreview(w, preview, beforeReply) {
  w.click(w.byId('tmrefresh'));
  if (beforeReply) beforeReply();
  const changed = payload();
  if (preview !== null) changed.nodes[0].preview = preview;
  w.requests[1].reply(changed);
  await w.drain();
  return changed;
}

test('unfinished explicit Fit before same-stem Refresh re-fits against the new layout', async () => {
  const w = await settledGraph(), { tm } = w;
  assert.equal(tm.S.sel, null);
  assert.equal(tm.graph.key({ key: '0' }), true);
  const changed = await refreshPreview(w, 'Preview changed during unfinished Fit');
  assert.equal(tm.data().nodes[0].preview, changed.nodes[0].preview);
  assert.notDeepEqual(plain(tm.S.cam), PAN_CAM);
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('mid-animation explicit Fit interrupted by same-stem Refresh re-fits against the new layout', async () => {
  const w = await settledGraph(), { tm } = w;
  assert.equal(tm.graph.key({ key: '0' }), true);
  await w.drain(() => tm.S.cam.x !== PAN_CAM.x);
  const partialCam = plain(tm.S.cam);
  assert.notDeepEqual(partialCam, expectedFitCam(w));
  await refreshPreview(w, 'Preview changed mid-Fit');
  assert.notDeepEqual(plain(tm.S.cam), partialCam);
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('unfinished explicit Fit before identical-payload Refresh completes the fit', async () => {
  const w = await settledGraph(), { tm } = w;
  assert.equal(tm.graph.key({ key: '0' }), true);
  await refreshPreview(w, null);
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('completed Fit followed by manual pan preserves the manual camera on Refresh', async () => {
  const w = await settledGraph(), { tm } = w;
  assert.equal(tm.graph.key({ key: '0' }), true);
  await w.drain();
  assert.deepEqual(plain(tm.S.cam), expectedFitCam(w));
  w.win.__tmapc.setCam(PAN_CAM);
  await refreshPreview(w, 'Preview changed after completed Fit');
  assert.deepEqual(plain(tm.S.cam), PAN_CAM);
});

test('manual wheel or pointer pan cancels unfinished Fit before same-stem Refresh', async () => {
  {
    const w = await settledGraph(), { tm, byId } = w;
    assert.equal(tm.graph.key({ key: '0' }), true);
    byId('tmvp').dispatchEvent({ type: 'wheel', deltaY: -120, deltaMode: 0, clientX: 500, clientY: 350, ctrlKey: false, preventDefault() {} });
    const manualCam = plain(tm.S.cam);
    assert.notDeepEqual(manualCam, PAN_CAM);
    await refreshPreview(w, 'Preview changed after manual wheel');
    assert.deepEqual(plain(tm.S.cam), manualCam);
  }
  {
    const w = await settledGraph(), { tm, byId } = w;
    assert.equal(tm.graph.key({ key: '0' }), true);
    const vp = byId('tmvp');
    vp.dispatchEvent({ type: 'pointerdown', button: 0, pointerId: 1, clientX: 100, clientY: 100, target: vp, preventDefault() {} });
    vp.dispatchEvent({ type: 'pointermove', button: 0, pointerId: 1, clientX: 140, clientY: 120, target: vp });
    vp.dispatchEvent({ type: 'pointerup', button: 0, pointerId: 1, clientX: 140, clientY: 120, target: vp });
    const pannedCam = plain(tm.S.cam);
    assert.deepEqual(pannedCam, { x: 163, y: 476, k: 1.7 });
    await refreshPreview(w, 'Preview changed after manual pan');
    assert.deepEqual(plain(tm.S.cam), pannedCam);
  }
});

test('superseding live 1:1 or paused 1:1/zoom prevents unfinished Fit from re-fitting', async () => {
  {
    const w = await settledGraph(), { tm, byId } = w;
    assert.equal(tm.graph.key({ key: '0' }), true);
    w.click(byId('tmz100'));
    await refreshPreview(w, 'Preview changed after live 1:1');
    assert.deepEqual(plain(tm.S.cam), PAN_CAM);
  }
  for (const btnId of ['tmz100', 'tmzin']) {
    const w = await settledGraph(), { tm, byId } = w;
    const { W, H } = w.win.__tmapc.stats();
    assert.equal(tm.graph.key({ key: '0' }), true);
    await refreshPreview(w, 'Preview changed after paused ' + btnId, () => w.click(byId(btnId)));
    const targetK = btnId === 'tmz100' ? 1 : tm.geom.clampK(PAN_CAM.k * 1.35);
    assert.deepEqual(plain(tm.S.cam), plain(tm.geom.zoomAt(PAN_CAM, W / 2, H / 2, targetK)));
    assert.notDeepEqual(plain(tm.S.cam), expectedFitCam(w));
  }
});

test('paused selection centering supersedes unfinished Fit on same-stem Refresh', async () => {
  const w = await settledGraph(), { tm } = w;
  assert.equal(tm.graph.key({ key: '0' }), true);
  await refreshPreview(w, 'Preview changed after paused select', () => tm.select(2));
  assert.equal(tm.S.sel, 2);
  const probe = w.win.__tmapc, [x, y] = probe.pos()[2], { W, H } = probe.stats();
  assert.deepEqual(plain(tm.S.cam), { k: tm.S.cam.k, x: W / 2 - x * tm.S.cam.k, y: H / 2 - y * tm.S.cam.k });
  assert.notDeepEqual(plain(tm.S.cam), expectedFitCam(w));
});

for (const preview of ['Preview changed before deferred Enter', null]) {
  test('deferred Enter supersedes unfinished Fit on Refresh: ' + preview, async () => {
    const w = await settledGraph(), { tm, byId } = w;
    assert.equal(tm.graph.key({ key: '0' }), true);
    await refreshPreview(w, preview, () => {
      const q = byId('tmq');
      q.value = 'pruning';
      q.dispatchEvent({ type: 'input' });
      w.win.dispatchEvent({ type: 'keydown', key: 'Enter', target: q, preventDefault() {}, stopPropagation() {} });
    });
    assert.equal(tm.S.sel, 1);
    const probe = w.win.__tmapc, [x, y] = probe.pos()[1], { W, H } = probe.stats();
    assert.deepEqual(plain(tm.S.cam), { k: tm.S.cam.k, x: W / 2 - x * tm.S.cam.k, y: H / 2 - y * tm.S.cam.k });
    assert.notDeepEqual(plain(tm.S.cam), expectedFitCam(w));
  });
}

for (const action of ['tmz100', 'tmzin', 'select']) {
  test('staged ' + action + ' supersedes interrupted Fit after graph replacement', async () => {
    const w = await settledGraph(), { tm, byId } = w;
    const { W, H } = w.win.__tmapc.stats();
    assert.equal(tm.graph.key({ key: '0' }), true);
    w.click(byId('tmrefresh'));
    const changed = payload();
    changed.nodes[0].preview = 'Replacement staged before ' + action;
    w.requests[1].reply(changed);
    await w.drain(() => w.counts.layout === 2);
    if (action === 'select') tm.select(1); else w.click(byId(action));
    await w.drain();
    if (action === 'select') {
      assert.equal(tm.S.sel, 1);
      const probe = w.win.__tmapc, [x, y] = probe.pos()[1], size = probe.stats();
      assert.deepEqual(plain(tm.S.cam), { k: tm.S.cam.k, x: size.W / 2 - x * tm.S.cam.k, y: size.H / 2 - y * tm.S.cam.k });
    } else {
      const k = action === 'tmz100' ? 1 : tm.geom.clampK(PAN_CAM.k * 1.35);
      assert.deepEqual(plain(tm.S.cam), plain(tm.geom.zoomAt(PAN_CAM, W / 2, H / 2, k)));
    }
    assert.notDeepEqual(plain(tm.S.cam), expectedFitCam(w));
  });
}

test('disposal clears unfinished Fit intent before the next session boots', async () => {
  const w = await settledGraph(), { tm, requests, byId } = w;
  assert.equal(tm.graph.key({ key: '0' }), true);
  w.reset();
  assert.deepEqual(plain(tm.S.cam), { x: 0, y: 0, k: 1 });

  w.boot();
  await w.drain();
  const q = byId('tmq');
  q.value = 'pruning';
  q.dispatchEvent({ type: 'input' });
  w.win.dispatchEvent({ type: 'keydown', key: 'Enter', target: q, preventDefault() {}, stopPropagation() {} });
  requests[1].reply(payload());
  await w.drain();
  assert.equal(tm.S.sel, 1);
  const probe = w.win.__tmapc, [x, y] = probe.pos()[1], { W, H } = probe.stats();
  assert.deepEqual(plain(tm.S.cam), { k: tm.S.cam.k, x: W / 2 - x * tm.S.cam.k, y: H / 2 - y * tm.S.cam.k });
  assert.notDeepEqual(plain(tm.S.cam), expectedFitCam(w));
});

test('neither the search field nor the scope badge hints at /, which opens the command popup', async () => {
  const w = mapWorld(), { tm, win, doc, dock, byId } = w;
  require('./command-shortcut-fixture.cjs').install(w.c);
  const routed = [];
  w.c.shCommandRoute = command => routed.push(command.key);
  const slash = target => win.dispatchEvent({ type: 'keydown', key: '/', target,
    preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {} });

  w.boot();
  await w.drain();
  const texts = sel => doc.querySelector(sel).querySelectorAll('.d-tm-kbd').map(k => k.textContent);
  assert.deepEqual(plain(texts('.d-tm-hc')), []);
  assert.equal(byId('tmqc').parentNode, doc.querySelector('.d-tm-hc'));
  assert.deepEqual(plain(texts('.d-tm-scope')), ['1', '2', 'Esc']);

  slash(dock);
  assert.deepEqual(routed, ['slash'], 'docked pane');
  tm.expand();
  await w.drain();
  slash(byId('tmback'));
  assert.deepEqual(routed, ['slash', 'slash'], 'expanded map');
});
