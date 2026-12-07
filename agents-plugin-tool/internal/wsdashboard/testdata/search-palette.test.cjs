// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/search-palette.test.cjs
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const tracker = readAssetSource('wsdashboard', 'tracker.js');
const dashboard = readAssetSource('wsdashboard', 'dashboard.js');

function block(source, from, to) {
  const start = source.indexOf(from), end = source.indexOf(to, start);
  assert(start >= 0 && end > start, `missing block: ${from}`);
  return source.slice(start, end);
}

// 1. Rendered whiteboard DOM & inert template indexing fixture (Go-driven).
if (process.argv[2]) {
  require('./search-palette-dom.cjs')(dashboard, JSON.parse(fs.readFileSync(process.argv[2], 'utf8')));
}

// 2. Tracker search adapter (for unified modal `!` prefix) & shortcut delegation.
const searches = [];
const ctx = vm.createContext({
  console,
  Promise,
  document: {},
  order: ['store', 'cold'],
  vss: {
    store: {
      store: { label: 'Palette tracker' },
      itemOrder: ['a', 'b', 'c'],
      items: {
        a: { title: 'Palette tracker task', alias: '1', status: 'open' },
        b: { title: 'Palette hidden', hidden: true, status: 'open' },
        c: { title: 'Running work', alias: '3', status: 'doing' }
      }
    }
  },
  AD: {
    search: (id, q, done, opts) => {
      searches.push({ id, q, excerpts: !!opts.excerpts, signal: opts.signal });
      if (id === 'store') {
        done({
          ok: true,
          hits: [
            { id: 'a', title: 'Palette tracker task', alias: '1', status: 'open', text: 'excerpt a', comment: 'c1' },
            { id: 'b', title: 'Palette hidden', status: 'open', text: 'hidden' },
            { id: 'h', title: 'Hidden remote', hidden: true, status: 'open', text: 'hidden' }
          ]
        });
      } else {
        done({ ok: true, hits: [{ id: 'x', title: 'Cold store hit', alias: '9', status: 'open', text: 'cold excerpt' }] });
      }
    }
  },
  window: {}
});
require('./command-shortcut-fixture.cjs').install(ctx);
vm.runInContext(block(tracker, '  function trackerSearchAll(', '  // The immediate custom tooltip:'), ctx);

(async () => {
  const emptyHits = await ctx.trackerSearchAll('');
  assert.deepEqual(Array.from(emptyHits, h => h.item), ['a', 'c'], 'empty query returns open/doing visible items only');

  const ac = new AbortController();
  const hits = await ctx.trackerSearchAll('palette', ac.signal);
  assert(hits.some(h => h.item === 'a' && h.store === 'store'), 'local visible item matched');
  assert(hits.some(h => h.item === 'x' && h.store === 'cold' && h.excerpt === 'cold excerpt'), 'remote excerpt hit included');
  assert(!hits.some(h => h.item === 'b' || h.item === 'h'), 'hidden items excluded from both local and remote results');
  assert.equal(searches.length, 2, 'searched every store');
  assert(searches.every(s => s.excerpts && s.signal === ac.signal), 'passed excerpts=true and AbortSignal');

  // Shortcut matcher delegates cleanly to WsCommandShortcut.
  function key(k, extra = {}) { return { key: k, target: { closest: () => null }, ...extra }; }
  assert.equal(ctx.qShortcut(key('k', { ctrlKey: true })), true);
  assert.equal(ctx.qShortcut(key(' ', { ctrlKey: true, code: 'Space' })), true);
  assert.equal(ctx.qShortcut(key('k', { ctrlKey: true, target: { closest: s => s.includes('.xterm') ? {} : null } })), false);

  // Legacy 5-cell palette & top-pulled search drawer symbols are retired.
  assert(!tracker.includes("id: 'tkqpop'"), 'legacy #tkqpop retired');
  assert(!dashboard.includes('DR_SEARCH'), 'legacy DR_SEARCH retired');
  assert(dashboard.includes('window.WsBoardPaletteBridge'), 'board hydration bridge exported');

  console.log('PASS search-palette.test.cjs');
})().catch(err => {
  console.error(err);
  process.exit(1);
});
