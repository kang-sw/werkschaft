'use strict';

// The constellation's date filter driven through the production View C
// (assets/dashboard-ticketmap-graph.js with the real geom and date modules)
// under vm and a minimal fake DOM: changing the capsule radio hides stars and
// their edges, updates the rendered edge count, rebuilds hulls and keeps every
// star where the layout put it.
// Run: node --test internal/wsdashboard/testdata/ticketmap-date.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { installScheduler } = require('./session-swap-voice-ticketmap-overlays.test.cjs');

const asset = n => fs.readFileSync(path.resolve(__dirname, '..', 'assets', n), 'utf8');

function fakeEl(tag, cls, text) {
  const h = {}, attrs = {}, kids = [], cl = new Set(String(cls || '').split(' ').filter(Boolean));
  const e = {
    tag, kids, attrs, tabIndex: 0, hidden: false, id: '', value: '', style: { setProperty() {} }, text: text || '',
    classList: {
      add: c => cl.add(c), remove: c => cl.delete(c), contains: c => cl.has(c),
      toggle: (c, on) => { if (on === undefined ? !cl.has(c) : on) cl.add(c); else cl.delete(c); return cl.has(c); },
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute: k => (k in attrs ? attrs[k] : null),
    hasAttribute: k => k in attrs,
    appendChild(c) { kids.push(c); return c; },
    remove() {},
    addEventListener(t, f) { h[t] = f; },
    fire(t, ev) { h[t](ev); },
    focus() {},
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 1000, height: 700, right: 1000, bottom: 700 }),
    clientWidth: 1000, clientHeight: 700, offsetWidth: 80, offsetHeight: 20,
    has: c => cl.has(c),
    offsetParent: null, // no overlay control blocks a label in this harness
    getContext: () => ({ font: '', measureText: t => ({ width: String(t).length * 6 }) }),
  };
  Object.defineProperty(e, 'firstChild', { get: () => kids[0] });
  Object.defineProperty(e, 'textContent', { get: () => e.text, set: v => { e.text = v; if (v === '') kids.length = 0; } });
  return new Proxy(e, { get: (t, k) => (k in t || typeof k === 'symbol' ? t[k] : () => undefined), set: (t, k, v) => { t[k] = v; return true; } });
}

// The clock is frozen at local noon of the fixtures' "today" so the test never rots.
const FIXED = new Date(2026, 11, 3, 12, 0, 0).getTime();
class FrozenDate extends Date {
  constructor(...a) { if (a.length) super(...a); else super(FIXED); }
  static now() { return FIXED; }
}

async function setup() {
  const made = [];
  const mk = (tag, cls, text) => { const e = fakeEl(tag, cls, text); made.push(e); return e; };
  const nodes = [
    { stem: '261203-feat-a', status: 'todo', cluster: 1 },
    { stem: '261202-feat-b', status: 'todo', cluster: 1 },
    { stem: '260101-feat-c', status: 'idea', cluster: 2 },
    { stem: '260102-feat-d', status: 'done', cluster: 2, closed: '2026-12-03' },
    { stem: '260103-feat-e', status: 'idea', cluster: 2 },
  ].map((n, i) => Object.assign({ i, title: n.stem, cat: 'feat', deg: 1, kw: [], X: new Map(), sim: [] }, n));
  const link = (a, b, rel) => { nodes[a].X.set(b, { j: b, rels: new Set([rel]), notes: [] }); nodes[b].X.set(a, { j: a, rels: new Set([rel === 'parent' ? 'child' : rel]), notes: [] }); };
  link(0, 1, 'parent'); link(0, 2, 'related'); link(2, 3, 'related'); link(1, 3, 'related'); link(2, 4, 'related');
  // similarity: a-b and d-e-ish pairs, so the sim edge count is non-zero and shrinks with the range.
  const sim = (a, b) => { nodes[a].sim.push({ j: b, s: 0.5, terms: [] }); nodes[b].sim.push({ j: a, s: 0.5, terms: [] }); };
  sim(0, 1); sim(0, 3); sim(2, 4);
  const clusters = [{ id: 1, nameTerms: [], open: 2 }, { id: 2, nameTerms: [], open: 2 }];
  const kw = { 1: [{ term: 'alpha', weight: 1, ticketIds: [0, 1], tw: [1, 1] }], 2: [{ term: 'beta', weight: 1, ticketIds: [2, 3, 4], tw: [1, 1, 1] }] };
  const G = { nodes, clusters, kw, byCluster: { 1: clusters[0], 2: clusters[1] }, meta: {} };
  const S = { st: { ready: true, todo: true, idea: true, done: true, dropped: true }, cl: new Set(), view: 'C', kw: null, hits: null, sel: null, ego: null, cam: { x: 0, y: 0, k: 1 }, edge: { parent: true, blocked: true, related: true, sim: true }, simEdgeTh: 24 };
  const tm = { S, ST: ['ready', 'todo', 'idea', 'done', 'dropped'], el: mk, button: (c, t) => mk('button', c, t), kbd: () => mk('kbd'), data: () => G, hue: e => e, clusterLabel: c => 'c' + c.id, isHit: () => false, isDocked: () => false, savePrefs() {}, inspShow() {}, graphDone() {}, setKw() {}, simOf: () => 0, mentionButton: () => null };
  const doc = { createTextNode: t => mk('#text', '', t), createElementNS: (ns, tag) => mk(tag), createElement: mk };
  const ctx = vm.createContext({
    Date: FrozenDate, getComputedStyle: () => ({ fontFamily: 'sans-serif', getPropertyValue: () => '' }),
    ticketMap: tm, wsT: k => k, document: doc, doc, window: {}, setTimeout, clearTimeout, root: mk('html'),
  });
  const { drain } = installScheduler(ctx);
  for (const f of ['geom', 'date', 'graph']) vm.runInContext(asset(`dashboard-ticketmap-${f}.js`), ctx, { filename: f });
  const g = tm.graph;
  g.mount(mk('div'));
  g.render();
  await drain();
  assert.ok(g.probe.stats().W > 0);
  const byId = id => made.find(e => e.id === id);
  const radio = made.filter(e => e.cls === 'd-tm-cdb' || (e.classList && e.classList.contains('d-tm-cdb')));
  return { g, tm, made, byId, radio, drain };
}

test('the date capsule hides stars, their edges, hulls and updates the edge count without moving a star', async () => {
  const { g, tm, made, byId, radio, drain } = await setup();
  assert.equal(radio.length, 4);
  const fx = () => made.filter(e => e.tag === 'g' && e.attrs['data-i'] !== undefined).sort((a, b) => a.attrs['data-i'] - b.attrs['data-i']).map(e => e.classList.contains('d-tm-fx'));
  const edgeFx = () => made.filter(e => e.tag === 'path' && /d-tm-ce-(parent|related)/.test(e.attrs.class || '')).map(e => e.classList.contains('d-tm-fx'));
  // hulls counts the hull paths the last pick redrew (each rebuild makes fresh ones).
  let mark = made.length;
  const hulls = () => made.slice(mark).filter(e => e.tag === 'path' && /d-tm-chull/.test(e.attrs.class || '')).length;
  const pos0 = JSON.stringify(g.probe.pos());
  g.layout();
  await drain();
  const P0 = g.probe.pos(), cx = P0.reduce((a, p) => a + p[0], 0) / P0.length, cy = P0.reduce((a, p) => a + p[1], 0) / P0.length;
  // sig draws two zoom stages: close (k 1.6) shows star titles, mid (k 1.0) the soup.
  const cam = k => g.probe.setCam({ x: 500 - k * cx, y: 350 - k * cy, k });
  const sig = () => {
    cam(1.6);
    const labels = g.probe.stats().labels;
    cam(1.0);
    const soup = g.probe.soup();
    return { labels, soupOn: soup.filter(s => s.on).length, beta: soup.find(s => s.term === 'beta'), sims: byId('tmsimn').text };
  };
  const pick = async i => { mark = made.length; radio[i].fire('click'); await drain(); };
  const all0 = sig();
  assert.deepEqual(fx(), [false, false, false, false, false]);
  assert.deepEqual(edgeFx(), [false, false, false, false, false]);
  assert.equal(all0.sims, '3', 'three similarity edges on all');
  assert.equal(all0.labels, 5, 'every star is titled when close');
  assert.equal(all0.soupOn, 2, 'both soup words show at mid zoom');
  await pick(0); // 1d: a, b, d (closed today)
  assert.equal(tm.date.get(), '1d');
  assert.deepEqual(fx(), [false, false, true, false, true]);
  assert.deepEqual(edgeFx(), [false, true, false, true, true]); // edges a-b, a-c, b-d, c-d, c-e: a-b and b-d survive
  assert.equal(hulls(), 2, 'both clusters keep a visible star');
  const one = sig();
  assert.equal(one.sims, '2', 'the c-e similarity edge is hidden, the rest remain');
  assert.equal(one.labels, 3, 'only the three matching stars are titled');
  assert.notDeepEqual([one.beta.wx, one.beta.wy], [all0.beta.wx, all0.beta.wy], 'the soup re-anchors on the visible stars');
  assert.equal(JSON.stringify(g.probe.pos()), pos0, 'layout is not re-run');
  await pick(1); // 7d: the same stars
  assert.deepEqual(fx(), [false, false, true, false, true]);
  assert.equal(sig().sims, '2');
  await pick(3); // all
  assert.deepEqual(fx(), [false, false, false, false, false]);
  assert.deepEqual(edgeFx(), [false, false, false, false, false]);
  assert.deepEqual(sig(), all0, 'back on all, everything is as it was');
  assert.equal(JSON.stringify(g.probe.pos()), pos0);
  assert.equal(hulls(), 2, 'all: both clusters drawn');
});
