// The Go wrapper supplies production dispatch, patch, apply and merge functions.
q = function (sel, root) { return root ? Array.from(root.querySelectorAll(sel)) : sel === '[data-region]' ? Object.values(regions) : []; };
entriesBox = function () { return regions.entries && regions.entries.querySelector('.centries'); };
var resetCount = 0;
histReset = function () { resetCount++; };
function liveCallStore() { return {}; }
function dedupTurn(box, have, n) { return n; }
function graftLiveCalls() { return { grafted: 0 }; }
function flushCallDetailsUpdated() {}
function apScan() {}

// Complete the tiny DOM's sibling/insertion API for the real entries merger.
Object.defineProperties(mini.Element.prototype, {
  firstChild: { get() { return this.childNodes[0] || null; } },
  lastElementChild: { get() { return this.children.at(-1) || null; } },
  previousElementSibling: { get() { var a = this.parentNode.children; return a[a.indexOf(this) - 1] || null; } }
});
mini.Element.prototype.insertBefore = function (n, before) {
  n.remove(); n.parentNode = this;
  if (!before) this.childNodes.push(n);
  else this.childNodes.splice(this.childNodes.indexOf(before), 0, n);
  return n;
};

var entryRow = (key, text) => '<article data-entry="' + key + '">' + text + '</article>';
var entryFull = rows => '<header class="thead">entries</header><div class="centries">' + rows + '</div>';
var treeRow = (key, text, kids = '') => '<div class="agent"><details data-key="agent-' + key + '">' + text + '</details>' + kids + '</div>';
var panelFull = text => '<details class="panel" id="p-a">' + text + '</details>';
var wireRow = (key, html) => ({ key, hash: 'row-' + html, html });
function mountRegion(name, hash = 'page') {
  var el = regions[name] = doc.createElement('div');
  el.setAttribute('data-region', name); el.setAttribute('data-h', hash);
  return el;
}
function full(name, hash, html) { sockets.at(-1).msg('region', { name, hash, html }); frame(); }
function params() { return new URL(sockets.at(-1).url).searchParams; }
function resumeNames() { return (params().get('rowresume') || '').split(',').filter(Boolean).sort(); }
function dropAndReconnect() { sockets.at(-1).fail(); advance(3000); assert.equal(params().get('rowdelta'), '2'); }

function runResumeCase(scenario) {
  if (scenario === 'resume' || scenario === 'old-server' || scenario === 'session-reset') {
    framed = true;
    var el = mountRegion('panels');
    connect(); assert.equal(params().get('rowdelta'), '2'); assert.equal(params().has('rowresume'), false);
    full('panels', 'p1', panelFull('one'));
    var input = streamInputGet('panels'), node = el.firstElementChild;
    assert.equal(companionStreamReady, true);
    var rebuilds = 0, replace = el.replaceChildren;
    el.replaceChildren = function (...args) { rebuilds++; return replace.apply(this, args); };
    if (scenario === 'session-reset') resets.forEach(fn => fn());
    dropAndReconnect();
    assert.deepEqual(resumeNames(), scenario === 'session-reset' ? [] : ['panels']);
    assert.equal(companionStreamReady, false);
    parses = [];
    if (scenario === 'resume') {
      sockets.at(-1).msg('resumed', { regions: ['panels'] }); frame();
      assert.equal(companionStreamReady, true, 'panels acknowledgement starts companion');
      assert.equal(streamInputGet('panels'), input);
      assert.equal(el.firstElementChild, node);
      assert.deepEqual(parses, [], 'resumed parses no regions'); assert.equal(rebuilds, 0);
      sockets.at(-1).msg('panel-rows', { hash: 'p2', order: ['p-a'], rows: [wireRow('p-a', panelFull('two'))] }); frame();
      assert.equal(streamInputGet('panels').rows['p-a'].html, panelFull('two'));
      assert.equal(el.innerHTML, panelFull('two')); assert.deepEqual(parses, [panelFull('two')]);
    } else {
      // Both old servers (no resumed) and a hash mismatch send a full instead.
      full('panels', 'fresh', panelFull('fresh'));
      assert.equal(companionStreamReady, true);
      assert.notEqual(streamInputGet('panels'), input);
      assert.equal(el.innerHTML, panelFull('fresh'));
      assert.deepEqual(parses, [panelFull('fresh')]);
    }
  }
  if (scenario === 'hashes') {
    ['tree', 'entries', 'panels', 'rail'].forEach(n => mountRegion(n));
    connect(); assert.equal(params().has('rowresume'), false);
    full('tree', 't1', '<main>' + treeRow('a', 'A') + '</main>');
    full('entries', 'e1', entryFull(entryRow('a', 'A')));
    full('panels', 'p1', panelFull('P'));
    // Hidden input disagrees with the canonical entries hash; rail has no input.
    hiddenRegions.entries = { hash: 'hidden', html: 'different pending html' };
    var kept = streamBaselines.tree;
    dropAndReconnect();
    assert.deepEqual(resumeNames(), ['panels', 'tree']);
    assert.match(params().get('h'), /entries.hidden/);
    assert.equal(streamBaselines.tree, kept);
    assert.equal(streamBaselines.entries, undefined); assert.equal(streamBaselines.rail, undefined);
    sockets.at(-1).msg('resumed', { regions: ['tree'] });
    // A requested region omitted from resumed still accepts its full normally.
    full('panels', 'mismatch', panelFull('new P'));
    assert.equal(regions.panels.innerHTML, panelFull('new P'));
    // Row resume remains subordinate to the region's row opt-in.
    shell = true; connect(); assert.deepEqual(resumeNames(), []);
  }
  if (scenario === 'canonical') {
    mountRegion('panels');
    connect(); full('panels', 'p1', panelFull('canonical'));
    // Matching hashes alone do not establish which input the hidden hold owns.
    hiddenRegions.panels = { hash: 'p1', html: panelFull('different pending input') };
    dropAndReconnect();
    assert.deepEqual(resumeNames(), []);
    assert.equal(streamBaselines.panels, undefined);
  }
  if (scenario === 'entries') {
    var el = mountRegion('entries');
    connect(); full('entries', 'e1', entryFull(entryRow('b', 'B') + entryRow('c', 'C')));
    var box = entriesBox(), history = entryRowNode(entryRow('a', 'history'), 'a');
    box.insertBefore(history, box.firstChild); box.wsKeys = null;
    var b = box.querySelector('[data-entry="b"]'), c = box.querySelector('[data-entry="c"]');
    dropAndReconnect(); assert.deepEqual(resumeNames(), ['entries']);
    sockets.at(-1).msg('resumed', { regions: ['entries'] });
    parses = [];
    var event = { hash: 'e2', order: ['c', 'd'], rows: [wireRow('c', entryRow('c', 'changed C')), wireRow('d', entryRow('d', 'D'))] };
    sockets.at(-1).msg('entry-rows', event); frame();
    assert.deepEqual(parses, [entryRow('c', 'changed C'), entryRow('d', 'D')], 'membership delta parses only changed rows');
    assert.equal(history.parentNode, box); assert.equal(b.parentNode, box); assert.equal(c.parentNode, null);
    assert.equal(box.innerHTML, entryRow('a', 'history') + entryRow('b', 'B') + entryRow('c', 'changed C') + entryRow('d', 'D'));
    assert.deepEqual(streamInputGet('entries').order, ['c', 'd']); assert.equal(streamInputGet('entries').rows.b, undefined);
    parses = [];
    // New window length and title arrive as shell fragments, with no full parse.
    var entryShell = ['<header class="thead">new count</header><div class="centries">', '', '</div>'];
    sockets.at(-1).msg('entry-rows', { hash: 'e3', order: ['d', 'z'], shell: entryShell, rows: [wireRow('z', entryRow('z', 'Z'))] }); frame();
    assert.equal(el.querySelector('.thead').textContent, 'new count');
    assert.equal(history.parentNode, box); assert.equal(b.parentNode, box);
    assert.equal(resetCount, 1, 'only initial install resets history');
    assert.deepEqual(parses, [entryRow('z', 'Z'), entryShell[0] + '<!--ws-entry-row-0--><!--ws-entry-row-1-->' + entryShell[2]]);
    parses = [];
    sockets.at(-1).msg('entry-rows', { hash: 'e4', order: ['za', 'zb'], rows: [wireRow('za', entryRow('za', 'ZA')), wireRow('zb', entryRow('zb', 'ZB'))] }); frame();
    assert.equal(history.parentNode, null, 'disjoint delta resets loaded history');
    assert.equal(resetCount, 2, 'disjoint delta resets paging');
    assert.equal(box.innerHTML, entryRow('za', 'ZA') + entryRow('zb', 'ZB'));
    assert.deepEqual(parses, [entryRow('za', 'ZA'), entryRow('zb', 'ZB')], 'disjoint delta performs zero full-region parses');
    // A legacy full keeps the established disjoint-window reset behavior.
    full('entries', 'old-daemon', entryFull(entryRow('zz', 'gap')));
    assert.equal(history.parentNode, null); assert.equal(resetCount, 3);
  }
  if (scenario === 'full-delta') {
    mountRegion('entries');
    connect(); full('entries', 'e1', entryFull(entryRow('a', 'old window')));
    var history = entriesBox().firstElementChild;
    // Coalescing must not turn a mismatching/old-daemon full into a window
    // extension just because a legacy row edit arrived before the next frame.
    sockets.at(-1).msg('region', { name: 'entries', hash: 'e2', html: entryFull(entryRow('z', 'new window')) });
    sockets.at(-1).msg('entry-rows', { hash: 'e3', order: ['z'], rows: [wireRow('z', entryRow('z', 'changed'))] });
    frame();
    assert.equal(history.parentNode, null, 'full origin still resets disjoint history');
    assert.equal(entriesBox().innerHTML, entryRow('z', 'changed'));
    assert.equal(resetCount, 2);
  }
  if (scenario === 'tree') {
    var el = mountRegion('tree');
    connect(); full('tree', 't1', '<main>' + treeRow('a', 'A', treeRow('b', 'B')) + '</main>');
    dropAndReconnect(); assert.deepEqual(resumeNames(), ['tree']);
    sockets.at(-1).msg('resumed', { regions: ['tree'] });
    parses = [];
    var a = treeRow('a', 'A', '<!--ws-tree-row-1--><!--ws-tree-row-2-->');
    sockets.at(-1).msg('tree-rows', { hash: 'add', order: ['agent-a', 'agent-b', 'agent-c'], parents: [-1, 0, 0], rows: [wireRow('agent-a', a), wireRow('agent-c', treeRow('c', 'C'))] }); frame();
    assert.equal(el.innerHTML, '<main>' + treeRow('a', 'A', treeRow('b', 'B') + treeRow('c', 'C')) + '</main>');
    assert.equal(parses.some(html => html.includes('<main>') && html.includes('class="agent"')), false, 'structure fallback fills nodes without full-region parsing');
    sockets.at(-1).msg('tree-rows', { hash: 'reparent', order: ['agent-a', 'agent-c'], parents: [-1, -1], shell: ['<main><!--ws-tree-row-0--><!--ws-tree-row-1--></main>'], rows: [wireRow('agent-a', treeRow('a', 'A'))] }); frame();
    assert.equal(el.innerHTML, '<main>' + treeRow('a', 'A') + treeRow('c', 'C') + '</main>');
    var input = streamInputGet('tree'), before = el.innerHTML, socket = sockets.at(-1);
    var invalid = [
      { parents: [-1, 0] }, // Shell still lists c as a root.
      { parents: [-1, 1] }, // Self parent.
      { parents: [-1] },
      { shell: ['<main><!--ws-tree-row-0--><!--ws-tree-row-0--></main>'], parents: [-1, -1] },
      { rows: [wireRow('agent-a', treeRow('a', 'A', '<!--ws-tree-row-1-->'))] }
    ];
    invalid.forEach(extra => assert.equal(treeInputPatch(input, { hash: 'bad', order: input.order, rows: [], ...extra }), null));
    socket.msg('tree-rows', { hash: 'bad', order: input.order, rows: [], parents: [-1, 0] });
    assert.equal(socket.closed, true); assert.equal(el.innerHTML, before);
    advance(0); assert.equal(params().has('rowresume'), false, 'failed topology requires a fresh full');
    full('tree', 'empty-base', '<main>' + treeRow('a', 'A') + '</main>');
    sockets.at(-1).msg('tree-rows', { hash: 'empty', order: [], rows: [], parents: [], shell: ['<main></main>'] }); frame();
    assert.equal(el.innerHTML, '<main></main>');
  }
  if (scenario === 'rail') {
    var fs = require('node:fs'), vm = require('node:vm');
    var railWindow = {}, railSource = require(require('node:path').resolve('testdata/asset-source.cjs')).readAssetSource('wsdashboard', 'rail.js');
    vm.runInNewContext(railSource, { window: railWindow }); WsRail = railWindow.WsRail;
    shell = true; mountRegion('rail');
    var raw = '<main><div class="rs" data-rid="r1" data-asks="0">A</div></main>';
    // Observation behavior is under test here; the existing rail suites own swap.
    var applied = []; queueRegionApply = ev => { regions.rail.setAttribute('data-h', ev.hash); applied.push(ev); };
    var scans = [], observations = [], signals = [];
    apScan = (node, name, baseline) => scans.push(!!baseline);
    railAttention = { observe(rows, id, baseline) { observations.push(baseline); } };
    window.WsCompanion = { observeRail(input, id, baseline) { signals.push([input.rows[0].asks, baseline]); } };
    Date.now = () => now;
    connect(); full('rail', 'r1', raw);
    sockets.at(-1).fail(); now += 61000; connect();
    assert.deepEqual(resumeNames(), ['rail']);
    sockets.at(-1).msg('resumed', { regions: ['rail'] });
    parses = []; scans = [];
    sockets.at(-1).msg('rail-rows', { hash: 'r2', order: ['r1'], rows: [wireRow('r1', '<div class="rs" data-rid="r1" data-asks="1">B</div>')] });
    assert.equal(observations.at(-1), true); assert.deepEqual(signals.at(-1), ['1', true]);
    assert.deepEqual(scans, [true]); assert.equal(parses.filter(html => html.includes('<main>')).length, 1, 'resumed baseline approval scan parses once');
    parses = [];
    sockets.at(-1).msg('rail-rows', { hash: 'r3', order: ['r1'], rows: [wireRow('r1', '<div class="rs" data-rid="r1" data-asks="2">C</div>')] });
    assert.equal(observations.at(-1), false); assert.equal(parses.filter(html => html.includes('<main>')).length, 0);
    dropAndReconnect(); sockets.at(-1).msg('resumed', { regions: ['rail'] });
    sockets.at(-1).msg('rail-rows', { hash: 'r4', order: ['r1'], rows: [] });
    assert.equal(observations.at(-1), false, 'short resumed reconnect preserves seen asks');
  }
  assert.deepEqual(bad, []);
}
