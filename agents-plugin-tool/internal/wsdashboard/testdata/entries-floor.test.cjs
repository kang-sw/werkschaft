// The framed page's conversation window (data-trimmed, frame_window.go): a
// stream window's rows older than the box's oldest are left to the history
// route, so the trimmed rows never land above the drawn ones (which would
// jump the scroll and break the history cursor). Production functions only.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const dashboard = readAssetSource('wsdashboard', 'dashboard.js');
function func(name) {
  const found = dashboard.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert.ok(found, 'missing production function ' + name);
  return found[0];
}

// A list-backed element: enough of the DOM for the entry box walks.
function el(attrs = {}) {
  const map = new Map(Object.entries(attrs));
  const n = {
    nodeType: 1, kids: [], parentNode: null, tagName: 'DIV',
    getAttribute: k => (map.has(k) ? map.get(k) : null),
    hasAttribute: k => map.has(k),
    setAttribute: (k, v) => map.set(k, String(v)),
    get children() { return n.kids; },
    get firstElementChild() { return n.kids[0] || null; },
    get lastElementChild() { return n.kids[n.kids.length - 1] || null; },
    get firstChild() { return n.kids[0] || null; },
    get nextSibling() { const p = n.parentNode; return p ? p.kids[p.kids.indexOf(n) + 1] || null : null; },
    get previousElementSibling() { const p = n.parentNode; return p ? p.kids[p.kids.indexOf(n) - 1] || null : null; },
    set textContent(v) { n.kids.forEach(k => { k.parentNode = null; }); n.kids = []; },
    appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = n; n.kids.push(c); return c; },
    removeChild(c) { n.kids.splice(n.kids.indexOf(c), 1); c.parentNode = null; return c; },
  };
  return n;
}
const row = key => el({ 'data-entry': key });
const keys = box => box.kids.map(k => k.getAttribute('data-entry'));
const k = i => 'r' + String(i).padStart(3, '0');
const range = (a, b) => Array.from({ length: b - a }, (_, i) => k(a + i));

function harness(box) {
  const merged = [];
  const ctx = vm.createContext({
    doc: { createElement: () => el() },
    box, merged, nbox: null,
    entriesBox: () => box,
    entryKeys: b => Object.fromEntries(b.kids.map(c => [c.getAttribute('data-entry'), c])),
    entryRowNode: (html, key) => row(key),
    keyedInputNodes(input) { return ctx.frag(input); },
    frag() { return { querySelector: s => (s === '.centries' ? ctx.nbox : null) }; },
    // mergeEntries records the rows it is asked to merge, then merges them
    // in key order as the production merge does.
    mergeEntries(b, src) {
      const got = src.kids.slice();
      merged.push(got.map(c => c.getAttribute('data-entry')));
      got.forEach(c => {
        const key = c.getAttribute('data-entry');
        if (b.kids.some(x => x.getAttribute('data-entry') === key)) return;
        const at = b.kids.findIndex(x => x.getAttribute('data-entry') > key);
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = b;
        if (at < 0) b.kids.push(c); else b.kids.splice(at, 0, c);
      });
      return got;
    },
    sweepOutImgs() {}, mermaid() {}, math() {}, evictEntries: () => false, histReset() {}, emitAuditEvent() {},
  });
  vm.runInContext(['keyedRowTake', 'keyedSame', 'firstEntryEl', 'entryFloor', 'underFloor', 'gapped', 'gappedKey', 'lastEntryEl', 'resetEntries', 'mergeEntriesRegion'].map(func).join(''), ctx);
  return ctx;
}

// The stream's canonical baseline is the shared render's full newest 50
// (r000..r049); the framed page drew only its newest 24 (r026..r049).
function input(order) {
  return { shell: 'shell', order, rows: Object.fromEntries(order.map(key => [key, { html: '<' + key + '>' }])) };
}
function trimmedBox(drawn) {
  const box = el({ class: 'centries', 'data-trimmed': '26' });
  drawn.forEach(key => box.appendChild(row(key)));
  return box;
}

test('a delta window never re-inserts the rows the frame left out', () => {
  const box = trimmedBox(range(26, 50));
  const ctx = harness(box);
  const base = input(range(0, 50));
  const next = input(range(0, 50));
  next.rows[k(10)] = { html: 'changed old row' };
  next.rows[k(40)] = { html: 'changed drawn row' };
  ctx.mergeEntriesRegion({}, next, false, base);
  assert.deepEqual(ctx.merged, [[k(40)]], 'only the drawn changed row merges');
  assert.deepEqual(keys(box), range(26, 50));
});

test('a full window (order moved) merges only rows at or after the box oldest, plus the new newest', () => {
  const box = trimmedBox(range(26, 50));
  const ctx = harness(box);
  const nbox = el({ class: 'centries' });
  range(1, 51).forEach(key => nbox.appendChild(row(key)));
  ctx.nbox = nbox;
  ctx.mergeEntriesRegion({ querySelector: () => null }, input(range(1, 51)), true, input(range(0, 50)));
  assert.deepEqual(keys(box), range(26, 51), 'r050 appended; r001..r025 left to the history route');
  assert.equal(ctx.merged[0][0], k(26));
});

test('after the history route prepends older rows, the floor follows the box oldest', () => {
  const box = trimmedBox(range(26, 50));
  // History before r026 (the cursor): r000..r025 prepended.
  range(0, 26).reverse().forEach(key => { const r = row(key); r.parentNode = box; box.kids.unshift(r); });
  const ctx = harness(box);
  const next = input(range(0, 50));
  next.rows[k(10)] = { html: 'changed old row' };
  ctx.mergeEntriesRegion({}, next, false, input(range(0, 50)));
  assert.deepEqual(ctx.merged, [[k(10)]], 'a loaded row updates in place');
  assert.deepEqual(keys(box), range(0, 50));
});

test('an untrimmed box (unframed page) merges every row as before', () => {
  const box = el({ class: 'centries' });
  range(26, 50).forEach(key => box.appendChild(row(key)));
  const ctx = harness(box);
  ctx.mergeEntriesRegion({}, input(range(0, 50)), false, input(range(0, 50)));
  assert.deepEqual(ctx.merged[0], range(0, 26));
  assert.deepEqual(keys(box), range(0, 50));
});

test('a window past a gap starts the box over in full', () => {
  const box = trimmedBox(range(26, 50));
  const ctx = harness(box);
  const nbox = el({ class: 'centries' });
  range(60, 110).forEach(key => nbox.appendChild(row(key)));
  ctx.nbox = nbox;
  ctx.mergeEntriesRegion({ querySelector: () => null }, input(range(60, 110)), true, input(range(0, 50)));
  assert.deepEqual(keys(box), range(60, 110));
});

// --- the production merge (mergeEntries, dedupTurn) under the floor ---------
// A DOM node with enough of the tree, attribute and selector surface for the
// production merge path: tag.class[attr="v"] compounds, comma lists, :not().
class Node {
  constructor(tag, attrs = {}) {
    this.nodeType = 1; this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.children = []; this.parentNode = null; this.open = false;
    this.classList = { contains: c => (this.attrs.class || '').split(/\s+/).includes(c) };
  }
  getAttribute(a) { return Object.prototype.hasOwnProperty.call(this.attrs, a) ? this.attrs[a] : null; }
  hasAttribute(a) { return Object.prototype.hasOwnProperty.call(this.attrs, a); }
  setAttribute(a, v) { this.attrs[a] = String(v); }
  removeAttribute(a) { delete this.attrs[a]; }
  get firstElementChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  get firstChild() { return this.children[0] || null; }
  sib(d) { const p = this.parentNode; return p ? p.children[p.children.indexOf(this) + d] || null : null; }
  get nextSibling() { return this.sib(1); }
  get nextElementSibling() { return this.sib(1); }
  get previousElementSibling() { return this.sib(-1); }
  set textContent(v) { this.children.forEach(c => { c.parentNode = null; }); this.children = []; }
  detach(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; return c; }
  appendChild(c) { this.detach(c); this.children.push(c); return c; }
  removeChild(c) { this.children.splice(this.children.indexOf(c), 1); c.parentNode = null; return c; }
  insertBefore(c, ref) { this.detach(c); const i = ref ? this.children.indexOf(ref) : -1; if (i < 0) this.children.push(c); else this.children.splice(i, 0, c); return c; }
  replaceChild(c, old) { const i = this.children.indexOf(old); assert.ok(i >= 0); this.detach(c); this.children[i] = c; old.parentNode = null; return old; }
  matches(sel) { return sel.split(',').some(s => one(this, s.trim())); }
  closest(sel) { for (let c = this; c; c = c.parentNode) if (c.matches && c.matches(sel)) return c; return null; }
  querySelectorAll(sel) { const out = []; const walk = n => n.children.forEach(c => { if (c.matches(sel)) out.push(c); walk(c); }); walk(this); return out; }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
function one(n, sel) {
  const nots = [];
  let s = sel.replace(/:not\(([^)]+)\)/g, (_, x) => { nots.push(x); return ''; });
  if (nots.some(x => one(n, x))) return false;
  for (const [, a, v] of s.matchAll(/\[([^\]=]+)(?:="([^"]*)")?\]/g)) if (v === undefined ? !n.hasAttribute(a) : n.getAttribute(a) !== v) return false;
  const [tag, ...cls] = s.replace(/\[[^\]]*\]/g, '').split('.');
  return (!tag || n.tagName === tag.toUpperCase()) && cls.every(c => n.classList.contains(c));
}
// parse builds a row from its markup's open tag: the stream's rows are
// single elements, and the merge reads only the row's own attributes.
function parse(html) {
  const tag = /^<(\w+)([^>]*)>/.exec(html);
  const attrs = {};
  for (const [, a, v] of tag[2].matchAll(/\s([\w-]+)(?:="([^"]*)")?/g)) attrs[a] = v === undefined ? '' : v;
  return new Node(tag[1], attrs);
}
const plain = key => '<div class="convrow" data-entry="' + key + '"></div>';
const absorbed = key => '<span hidden data-entry="' + key + '" data-turn-absorbed="1"></span>';
const summary = (key, closing) => '<details class="toolsline d-turn" data-conv-turn="1" data-entry="' + key + '" data-turn-key="' + closing + '" data-turn-rev="1"></details>';
function rowsInput(order, html) { return { shell: 'shell', order, rows: Object.fromEntries(order.map(key => [key, { html: html(key) }])) }; }

function realHarness(box) {
  const ctx = vm.createContext({
    doc: { createElement: tag => new Node(tag) },
    region: () => null, entriesBox: () => box,
    restoreOpen() {}, fmtTimes() {}, sweepOutImgs() {}, mermaid() {}, math() {}, histReset() {},
    entryRowNode: (html, key) => { const n = parse(html); return n.getAttribute('data-entry') === key ? n : null; },
    // The full path renders the input and parses it back: here the input
    // stands for its own markup, and frag parses its rows into the new box.
    keyedInputNodes(input) { return ctx.frag(input); },
    frag(input) {
      const nbox = new Node('div', { class: 'centries' });
      input.order.forEach(key => nbox.appendChild(parse(input.rows[key].html)));
      return { querySelector: s => (s === '.centries' ? nbox : null) };
    },
    evictEntries: () => false,
  });
  const merge = dashboard.slice(dashboard.indexOf('\n  function entryKeys(box) {'), dashboard.indexOf('\n  // gapped reports'));
  assert.ok(merge.includes('function mergeEntries(') && merge.includes('function underFloor('), 'production merge slice');
  vm.runInContext(merge + ['keyedRowTake', 'keyedSame', 'gapped', 'gappedKey', 'lastEntryEl', 'mergeEntriesRegion'].map(func).join(''), ctx);
  return ctx;
}
// The page opened while a turn ran from r020: the frame drew r026..r049
// (the turn's rows from r026 on, r049 its closing turnline). An older turn
// (r005..r010) completed before the floor.
function midTurnBox() {
  const box = new Node('div', { class: 'centries', 'data-trimmed': '26' });
  range(26, 49).forEach(key => box.appendChild(parse(plain(key))));
  box.appendChild(new Node('div', { class: 'turnline', 'data-entry': k(49) }));
  return box;
}
// completed is the window once the turn completed: its summary stands at its
// first row r020 (closing r049), its other rows are absorbed markers.
function completed(order) {
  return rowsInput(order, key => {
    if (key === k(5)) return summary(key, k(10));
    if (key === k(20)) return summary(key, k(49));
    if ((key > k(5) && key <= k(10)) || (key > k(20) && key <= k(49))) return absorbed(key);
    return plain(key);
  });
}
function assertTurnKept(box, tail) {
  assert.deepEqual(box.children.map(c => c.getAttribute('data-entry')), [k(20)].concat(range(26, tail)),
    'the summary under the floor comes in; the floor leaves r021..r025 and the older turn r005 out');
  const sum = box.children[0];
  assert.equal(sum.tagName, 'DETAILS');
  assert.equal(sum.getAttribute('data-turn-key'), k(49));
  assert.equal(sum.hasAttribute('hidden'), false, 'the turn shows its summary');
  assert.equal(box.querySelectorAll('[data-turn-key]').length, 1, 'one summary per turn');
  range(26, 50).forEach(key => assert.equal(box.children.find(c => c.getAttribute('data-entry') === key).hasAttribute('hidden'), true, key + ' folds into the summary'));
}

test('a turn straddling the floor keeps its summary when it completes (delta window)', () => {
  const box = midTurnBox();
  const ctx = realHarness(box);
  const base = rowsInput(range(0, 50), key => (key === k(49) ? '<div class="turnline" data-entry="' + key + '"></div>' : plain(key)));
  const next = completed(range(0, 50));
  next.rows[k(49)] = base.rows[k(49)];
  ctx.mergeEntriesRegion({}, next, false, base);
  assertTurnKept(box, 50);
});

test('a turn straddling the floor keeps its summary when it completes (full window)', () => {
  const box = midTurnBox();
  const ctx = realHarness(box);
  const next = completed(range(1, 51));
  next.rows[k(49)] = { html: '<div class="turnline" data-entry="' + k(49) + '"></div>' };
  ctx.mergeEntriesRegion({ querySelector: () => null }, next, true, rowsInput(range(0, 50), plain));
  assertTurnKept(box, 51);
});

test('underFloor: a row under the floor stays out unless its turn closes at or above it', () => {
  const ctx = realHarness(new Node('div'));
  assert.equal(ctx.underFloor(k(3), plain(k(3)), ''), false, 'no floor');
  assert.equal(ctx.underFloor(k(30), plain(k(30)), k(26)), false, 'at or above the floor');
  assert.equal(ctx.underFloor(k(3), plain(k(3)), k(26)), true);
  assert.equal(ctx.underFloor(k(20), summary(k(20), k(26)), k(26)), false, 'closing at the floor');
  assert.equal(ctx.underFloor(k(5), summary(k(5), k(10)), k(26)), true, 'closing under the floor');
  assert.equal(ctx.underFloor(k(20), parse(summary(k(20), k(40))), k(26)), false, 'a node reads its attribute');
  assert.equal(ctx.underFloor(k(3), '<div data-entry="r003"><i data-turn-key="r040"></i></div>', k(26)), true, 'only the row\'s own tag counts');
});

test('entry soft cap reclaims synchronously on user re-pin, then stays bounded', () => {
  const { createHarness } = require('./convo-scroll-harness.cjs');
  const box = new Node('div', { class: 'centries' });
  range(0, 160).forEach(key => box.appendChild(parse(plain(key))));
  const ctx = realHarness(box);
  let resets = 0;
  ctx.histReset = () => { resets++; };
  vm.runInContext('var ENTRY_CAP = 150;' + func('evictEntries'), ctx);
  // Use the actual page wiring, not a test approximation of its callback.
  const wiring = dashboard.match(/var ConvoScroll = createConvoScroll\((function \(\) \{[\s\S]*?\n  \})\);/);
  assert.ok(wiring);
  const reclaim = vm.runInContext('(' + wiring[1] + ')', ctx);
  const h = createHarness({ rows: 160, onFollow: reclaim });
  h.entries.height = () => box.children.length * 60;
  h.wheel(-600); h.frame();
  assert.equal(h.cs.following(), false);
  const top = h.top, key = h.viewportKey(), offset = h.topOf(key);
  const writes = h.L.controllerWrites;
  const base = rowsInput(range(0, 160), plain);
  ctx.mergeEntriesRegion({ querySelector: () => null }, rowsInput(range(0, 161), plain), false, base);
  h.frame();
  assert.equal(box.children.length, 161);
  assert.equal(resets, 0);
  assert.equal(h.top, top);
  assert.equal(h.topOf(key), offset);
  assert.equal(h.L.controllerWrites, writes);
  h.drag(h.max);
  h.convo.dispatch('scroll');
  assert.equal(h.cs.following(), true);
  assert.equal(box.children.length, 150, 'reclaimed before another entry or frame');
  assert.equal(box.children[0].getAttribute('data-entry'), k(11), 'oldest first');
  assert.equal(resets, 1);
  assert.equal(h.gap, 0, 'controller pins against the trimmed height');
  h.cs.follow();
  assert.equal(resets, 1, 'already-following is idempotent');
  ctx.mergeEntriesRegion({ querySelector: () => null }, rowsInput(range(1, 162), plain), true, rowsInput(range(0, 161), plain));
  assert.equal(box.children.length, 150);
  assert.equal(resets, 2);
});
