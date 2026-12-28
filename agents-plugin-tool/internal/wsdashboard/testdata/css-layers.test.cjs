// WKWebView compositor-layer budget: no backdrop-filter on the companion FAB, will-change only
// on state-scoped rules, no stacked drop-shadow filter, no high-cost :has(), and file-size ceilings.
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');
const { findForbiddenHas } = require('./css-forbidden-has.cjs');

const dir = path.resolve(__dirname, '../assets');
const read = name => fs.readFileSync(path.join(dir, name), 'utf8');
const rules = css => [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
  .map(m => ({ sel: m[1].trim().replace(/\s+/g, ' '), body: m[2] }));
const willChange = name => rules(read(name)).filter(r => /will-change\s*:/.test(r.body)).map(r => r.sel);

const BIG_MAX = { // files already >= 40960 at HEAD: must not grow
  'dashboard-ticketmap.css': 54530,
  'dashboard-board.css': 57259,
};
const SMALL = [
  'dashboard-companion.css', 'dashboard-gallery.css', 'dashboard-gallery-dock.css', 'dashboard-gallery-global.css', 'dashboard-convo-gallery.css', 'dashboard-overview.css', 'dashboard-voice.css',
  'dashboard-companion-quip.css', 'dashboard-daemon-guide.css', 'dashboard-daemon-guide-steps.css',
  'dashboard-ticketmap.css', 'dashboard-ticketmap-focus.css', 'dashboard-board.css', 'dashboard-board-controls.css',
];

test('companion FAB has no backdrop-filter', () => {
  const fab = rules(read('dashboard-companion.css') + read('dashboard-companion-messenger-host.css'))
    .filter(r => /\.ws-companion-narrow-entry\b/.test(r.sel));
  assert.ok(fab.some(r => r.sel === '.ws-companion-narrow-entry'), 'missing companion FAB rule');
  for (const r of fab) assert.doesNotMatch(r.body, /backdrop-filter\s*:/, r.sel);
});

test('ticketmap labels/soup carry will-change only while panning', () => {
  const css = readAssetSource('wsdashboard', 'dashboard-ticketmap.css');
  const rs = rules(css);
  for (const r of rs) {
    if (/^\.d-tm-(lb|sk)$/.test(r.sel)) assert.doesNotMatch(r.body, /will-change/, r.sel);
  }
  assert.deepEqual(rs.filter(r => /will-change\s*:/.test(r.body)).map(r => r.sel), ['.d-tm-grab .d-tm-lb, .d-tm-grab .d-tm-sk']);
});

test('will-change in listed files sits on state-scoped selectors only', () => {
  assert.deepEqual(willChange('dashboard-gallery.css'), []);
  assert.deepEqual(willChange('dashboard-gallery-dock.css'), []);
  assert.deepEqual(willChange('dashboard-gallery-global.css'), []);
  assert.deepEqual(willChange('dashboard-convo-gallery.css'), []);
  assert.deepEqual(willChange('dashboard-companion-quip.css'), []);
  assert.deepEqual(willChange('dashboard-daemon-guide.css'), []);
  assert.deepEqual(willChange('dashboard-daemon-guide-steps.css'), []);
  assert.deepEqual(willChange('dashboard-voice.css'), []);
});

test('board state seg uses a single drop-shadow', () => {
  const r = rules(readAssetSource('wsdashboard', 'dashboard-board.css')).find(x => x.sel === '.board-state-seg[aria-checked="true"]');
  assert.ok(r, 'rule present');
  assert.match(r.body, /filter\s*:/);
  assert.equal((r.body.match(/drop-shadow\(/g) || []).length, 1);
});

test('dashboard styles avoid high-cost :has() selectors', () => {
  const files = fs.readdirSync(dir).filter(f => f.endsWith('.css')).sort();
  assert.deepEqual(files.flatMap(f => findForbiddenHas(read(f), f)), []);
});

test('file size ceilings', () => {
  for (const f of SMALL) assert.ok(Buffer.byteLength(read(f)) < 40960, f);
  for (const [f, max] of Object.entries(BIG_MAX)) assert.ok(Buffer.byteLength(readAssetSource('wsdashboard', f)) <= max, f);
});
