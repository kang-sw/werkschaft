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
    entryInputHTML: () => 'full',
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
    sweepOutImgs() {}, mermaid() {}, evictEntries: () => false, histReset() {}, emitAuditEvent() {},
  });
  vm.runInContext(['keyedSame', 'firstEntryEl', 'entryFloor', 'gapped', 'resetEntries', 'mergeEntriesRegion'].map(func).join(''), ctx);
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

test('an untrimmed box (full page, explicit limit) merges every row as before', () => {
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
