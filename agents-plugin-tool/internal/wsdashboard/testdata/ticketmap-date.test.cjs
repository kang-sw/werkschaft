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
  };
  Object.defineProperty(e, 'textContent', { get: () => e.text, set: v => { e.text = v; if (v === '') kids.length = 0; } });
  return new Proxy(e, { get: (t, k) => (k in t || typeof k === 'symbol' ? t[k] : () => undefined), set: (t, k, v) => { t[k] = v; return true; } });
}

function setup() {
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
  const clusters = [{ id: 1, nameTerms: [], open: 2 }, { id: 2, nameTerms: [], open: 2 }];
  const G = { nodes, clusters, kw: {}, byCluster: { 1: clusters[0], 2: clusters[1] }, meta: {} };
  const S = { st: { ready: true, todo: true, idea: true, done: true, dropped: true }, cl: new Set(), kw: null, hits: null, sel: null, ego: null, cam: { x: 0, y: 0, k: 1 }, edge: { parent: true, blocked: true, related: true, sim: false }, simEdgeTh: 24 };
  const tm = { S, ST: ['ready', 'todo', 'idea', 'done', 'dropped'], el: mk, button: (c, t) => mk('button', c, t), kbd: () => mk('kbd'), data: () => G, hue: e => e, clusterLabel: c => 'c' + c.id, isHit: () => false, savePrefs() {}, setKw() {}, simOf: () => 0, mentionButton: () => null };
  const ctx = vm.createContext({
    ticketMap: tm, wsT: k => k, document: { createElementNS: (ns, tag) => mk(tag), createElement: mk }, window: {}, performance: { now: () => 0 },
    requestAnimationFrame: () => 1, cancelAnimationFrame() {}, setTimeout: () => 1, clearTimeout() {}, root: mk('html'), doc: { createElementNS: (ns, tag) => mk(tag), createElement: mk },
  });
  for (const f of ['geom', 'date', 'graph']) vm.runInContext(asset(`dashboard-ticketmap-${f}.js`), ctx, { filename: f });
  const g = tm.graph;
  g.mount(mk('div'));
  g.render();
  const byId = id => made.find(e => e.id === id);
  const radio = made.filter(e => e.cls === 'd-tm-cdb' || (e.classList && e.classList.contains('d-tm-cdb')));
  return { g, tm, made, byId, radio };
}

test('the date capsule hides stars, their edges, hulls and updates the edge count without moving a star', () => {
  const { g, tm, made, byId, radio } = setup();
  assert.equal(radio.length, 4);
  const fx = () => made.filter(e => e.tag === 'g' && e.attrs['data-i'] !== undefined).sort((a, b) => a.attrs['data-i'] - b.attrs['data-i']).map(e => e.classList.contains('d-tm-fx'));
  const edgeFx = () => made.filter(e => e.tag === 'path' && /d-tm-ce-(parent|related)/.test(e.attrs.class || '')).map(e => e.classList.contains('d-tm-fx'));
  // hulls counts the hull paths the last pick redrew (each rebuild makes fresh ones).
  let mark = made.length;
  const hulls = () => made.slice(mark).filter(e => e.tag === 'path' && /d-tm-chull/.test(e.attrs.class || '')).length;
  const pos0 = JSON.stringify(g.probe.pos());
  const nLabels = () => made.filter(e => /d-tm-lb/.test(e.cls || '') && e.attrs['data-i'] !== undefined).length;
  assert.deepEqual(fx(), [false, false, false, false, false]);
  assert.deepEqual(edgeFx(), [false, false, false, false, false]);
  const labels0 = nLabels();
  const pick = i => { mark = made.length; radio[i].fire('click'); };
  pick(0); // 1d: a, b, d (closed today)
  assert.equal(tm.date.get(), '1d');
  assert.deepEqual(fx(), [false, false, true, false, true]);
  assert.deepEqual(edgeFx(), [false, true, false, true, true]); // edges a-b, a-c, b-d, c-d, c-e: a-b and b-d survive
  assert.equal(byId('tmsimn').text, '0');
  assert.equal(JSON.stringify(g.probe.pos()), pos0, 'layout is not re-run');
  assert.equal(nLabels(), labels0, 'labels are refreshed in place, not rebuilt');
  pick(3); // all
  assert.deepEqual(fx(), [false, false, false, false, false]);
  assert.deepEqual(edgeFx(), [false, false, false, false, false]);
  assert.equal(JSON.stringify(g.probe.pos()), pos0);
  assert.equal(hulls(), 2, 'all: both clusters drawn');
  pick(0);
  assert.equal(hulls(), 2, 'both clusters keep a visible star');
  pick(1); // 7d: the same stars
  assert.deepEqual(fx(), [false, false, true, false, true]);
});
