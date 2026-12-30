const { test, assert, createHarness, defaultStreamBundle, topicHtml, makeRowsRange, rowHtml } =
  require('../../wsdashboard/frontend-loaf-phase2-harness.cjs');

function world() {
  const h = createHarness(defaultStreamBundle().replace('window.wbHistory = {',
    'window.evictRow = makeSpacer; window.loadRange = rangeLoad; window.unfolded = unfolded; window.wbHistory = {'));
  const history = h.window.wbHistory, reads = [];
  h.document.documentElement.setAttribute('data-board-incarnation', 'one');
  h.window.wbHistoryRange = query => new Promise(resolve => reads.push({ query, resolve }));
  function mount(anchor, rows = '', lazy = true, th) {
    const html = topicHtml('t', { th, noGap: !lazy, lazy, gapCount: anchor - 1, anchor, anchorH: 1200 })
      .replace('data-lazy="1"', 'data-lazy="1" data-after="0" data-before="' + anchor + '"')
      .replace(rowHtml(anchor, 1200), rows + rowHtml(anchor, 1200));
    const board = h.mount(html), section = board.querySelector('.topic'), host = section.querySelector('.wb-history');
    history.init(board);
    return { board, section, host };
  }
  async function settle() {
    await h.drainMicrotasks();
    for (let frame = 0; h.rafQueue.size; frame++) {
      assert.ok(frame < 30, 'history must stop scheduling frames on an idle board');
      h.stepFrame();
      await h.drainMicrotasks();
    }
  }
  async function answer(index, from, to, fields = {}) {
    const rows = makeRowsRange(from, to).replace(/data-entry="e(\d+)">/g, '$&<span class="entry-text">reply $1</span>');
    reads[index].resolve({topic: 't', incarnation: 'one', rows_html: rows,
      first_seq: from, last_seq: to, remaining: from - 1, ...fields});
    await settle();
  }
  return { h, history, mount, reads, answer, settle };
}

test('only rows kept after a window measurement are restored on remount', async () => {
  const { h, history, settle, reads } = world();
  const html = topicHtml('t', { anchor: 5, anchorH: 1200, gapRows: makeRowsRange(1, 4, 600), gapCount: 4 });
  const old = h.mount(html);
  history.init(old);
  await settle();
  h.ctx.fire(old.querySelector('.wb-history'), 'click', { target: old.querySelector('[data-load="up"]') });
  await settle();
  const ids = root => Array.from(root.querySelectorAll('.wb-entry'), n => n.id);
  assert.deepEqual(ids(old), ['e3', 'e4', 'e5']);
  h.mount('');
  history.releasePending(old);
  const fresh = h.mount(html);
  history.init(fresh);
  await settle();
  assert.deepEqual(ids(fresh), ['e3', 'e4', 'e5']);
  assert.equal(fresh.querySelector('.history-gap').getAttribute('data-count'), '2');
  assert.equal(reads.length, 0);
});

test('offscreen eviction and cache disposal preserve unfolded IDs across multiple pages', async () => {
  const { h, history, mount, reads, answer, settle } = world();
  const old = mount(251, makeRowsRange(1, 250), false);
  const first = old.host.querySelector('.timeline-row');
  first.outerHTML = rowHtml(1);
  h.window.evictRow(old.host, first, 20);
  assert.ok(history.evictedEntries(old.host).includes('e1'));
  const saved = JSON.parse(JSON.stringify(history.capture(old.board)));
  assert.equal(saved[0].shown, false);
  assert.deepEqual(saved[0].evicted[0].entries, ['e1']);
  h.mount('');
  history.releasePending(old.board);
  history.forgetTopic('t', { force: true });
  assert.equal(history.evictedEntries(old.host).length, 0);
  const fresh = mount(252);
  history.restore(fresh.board, saved);
  await settle();
  assert.deepEqual(reads.map(r => r.query), ['name=t&before=252&limit=200&stubs=1']);
  await answer(0, 52, 251);
  assert.equal(reads[1].query, 'name=t&before=52&limit=51&stubs=1');
  await answer(1, 1, 51);
  assert.equal(reads.length, 2);
  assert.equal(fresh.host.querySelector('.history-gap'), null);
  assert.deepEqual(Array.from(fresh.host.querySelectorAll('.wb-entry'), n => n.id),
    Array.from({ length: 252 }, (_, i) => 'e' + (i + 1)));
});

function gaps(host) {
  return Array.from(host.querySelectorAll('.history-gap[data-lazy]'), gap =>
    ['data-after', 'data-before', 'data-count'].map(key => +gap.getAttribute(key)));
}

test('an adjacent topic page keeps its leading fold across a board-wide ID jump', async () => {
  const { history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(10, rowHtml(9), false).board);
  const { board, host } = mount(49);
  host.querySelector('.history-gap').setAttribute('data-count', '10');
  history.restore(board, saved);
  await settle();
  assert.equal(reads[0].query, 'name=t&before=49&limit=50&stubs=1');
  await answer(0, 6, 10, {rows_html:
    '<div class="timeline-row" data-row="e6" data-count="3"><details class="system-run" data-stub="1" ' +
    'data-key="system:e6" data-first="e6" data-last="e8" data-entries="e6 e7 e8">' +
    '<summary><span class="lbl"></span></summary></details></div>' + rowHtml(9) + rowHtml(10)});
  assert.equal(reads.length, 1);
  assert.deepEqual(gaps(host), [[0, 6, 5]]);
  const seam = host.querySelector('.history-gap').nextElementSibling;
  assert.equal(seam.getAttribute('data-row'), 'e6');
  assert.equal(seam.firstElementChild.getAttribute('data-entries'), 'e6 e7 e8');
  assert.deepEqual([...history.capture(board)[0].order], ['e6', 'e9', 'e10', 'e49']);
});

test('cold and saved restores seek one distant reply without admitting either side', async () => {
  for (const anchor of [1000, 1000000]) for (const snapshot of [false, true]) {
    const { h, history, mount, reads, answer, settle } = world();
    const old = mount(10, '', false);
    await settle();
    const saved = snapshot && history.capture(old.board);
    h.mount('');
    history.sweep();
    const fresh = mount(anchor);
    if (snapshot) history.restore(fresh.board, saved);
    await settle();
    assert.deepEqual(reads.map(r => r.query), ['name=t&before=11&limit=50&stubs=1']);
    await answer(0, 1, 10);
    assert.equal(reads.length, 1);
    assert.deepEqual(gaps(fresh.host), [[0, 10, 9], [10, anchor, anchor - 11]]);
    assert.deepEqual(Array.from(fresh.host.querySelectorAll('.wb-entry'), n => n.id), ['e10', 'e' + anchor]);
    assert.equal(fresh.host.querySelector('.entry-text').textContent, 'reply 10');
    assert.deepEqual([...h.window.unfolded.get('t').ids], ['e10', 'e' + anchor]);
    assert.deepEqual([...history.capture(fresh.board)[0].order], ['e10', 'e' + anchor]);
  }
});

test('sparse runs leave intervening replies loadable in order even within one page', async () => {
  const { h, history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(40, rowHtml(9) + rowHtml(10) + rowHtml(39), false).board);
  const fresh = mount(1000);
  history.restore(fresh.board, saved);
  await settle();
  assert.equal(reads[0].query, 'name=t&before=41&limit=50&stubs=1');
  await answer(0, 1, 40);
  assert.equal(reads[1].query, 'name=t&before=39&limit=50&stubs=1');
  await answer(1, 1, 38);
  assert.equal(reads.length, 2);
  assert.deepEqual(gaps(fresh.host), [[0, 9, 8], [10, 39, 28], [40, 1000, 959]]);
  const ids = () => Array.from(fresh.host.querySelectorAll('.wb-entry'), n => n.id);
  assert.deepEqual(ids(), ['e9', 'e10', 'e39', 'e40', 'e1000']);
  assert.deepEqual([...h.window.unfolded.get('t').ids].sort(), ids().sort());
  const middle = fresh.host.querySelectorAll('.history-gap')[1];
  assert.equal(middle.getAttribute('data-gap-dir'), 'both');
  assert.ok(h.window.loadRange(fresh.host, middle, 'down'));
  assert.equal(reads[2].query, 'name=t&after=10&limit=50&stubs=1');
  await answer(2, 11, 60, {remaining: 940});
  assert.deepEqual(gaps(fresh.host), [[0, 9, 8], [40, 1000, 959]]);
  assert.deepEqual(ids(), Array.from({length: 32}, (_, i) => 'e' + (9 + i)).concat('e1000'));
});

test('a distant run spans multiple pages without extending past either end', async () => {
  const { history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(260, makeRowsRange(10, 259), false).board);
  const { board, host } = mount(10000);
  history.restore(board, saved);
  await settle();
  assert.equal(reads[0].query, 'name=t&before=261&limit=200&stubs=1');
  await answer(0, 61, 260);
  assert.equal(reads[1].query, 'name=t&before=61&limit=51&stubs=1');
  await answer(1, 10, 60);
  assert.equal(reads.length, 2);
  assert.deepEqual(gaps(host), [[0, 10, 9], [260, 10000, 9739]]);
  assert.deepEqual(Array.from(host.querySelectorAll('.entry-text'), n => n.textContent),
    Array.from({length: 251}, (_, i) => 'reply ' + (i + 10)));
});

test('a sparse stub keeps the remembered members and clips the expansion segment', async () => {
  const { history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(90, rowHtml(10), false).board);
  const { board, host } = mount(1000);
  host.querySelector('.history-gap').setAttribute('data-count', '5');
  history.restore(board, saved);
  await settle();
  assert.equal(reads[0].query, 'name=t&before=91&limit=50&stubs=1');
  await answer(0, 3, 90, {remaining: 0, rows_html:
    '<div class="timeline-row" data-row="e3" data-count="3"><details class="system-run" data-stub="1" ' +
    'data-key="system:e3" data-first="e3" data-last="e90" data-entries="e3 e10 e90">' +
    '<summary><span class="lbl"></span></summary></details></div>'});
  const stub = host.querySelector('details.system-run');
  assert.equal(stub.getAttribute('data-entries'), 'e10 e90');
  assert.equal(stub.getAttribute('data-segments'), 'e10:e90');
  assert.deepEqual(gaps(host), [[0, 10, 1], [90, 1000, 2]]);
  assert.equal(reads.length, 1);
});

test('an upward click queued during a sparse restore pages from the original tail', async () => {
  const { h, history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(10, '', false).board);
  const { board, host } = mount(1000);
  history.restore(board, saved);
  await settle();
  assert.ok(h.window.loadRange(host, host.querySelector('.history-gap'), 'up'));
  await answer(0, 1, 10);
  assert.equal(reads[1].query, 'name=t&before=1000&limit=50&stubs=1');
  await answer(1, 950, 999);
  assert.equal(reads.length, 2);
  assert.deepEqual(gaps(host), [[0, 10, 9], [10, 950, 939]]);
});

test('a hidden raw target cannot strand earlier membership or survive a session reset', async () => {
  const { h, history, mount, reads, answer, settle } = world();
  const old = mount(400, rowHtml(10), false);
  await settle();
  const saved = history.capture(old.board);
  h.mount('');
  history.sweep();
  const fresh = mount(1000);
  await settle();
  assert.equal(reads[0].query, 'name=t&before=401&limit=50&stubs=1');
  await answer(0, 351, 400, {rows_html: ''});
  assert.equal(reads[1].query, 'name=t&before=11&limit=50&stubs=1');
  await answer(1, 1, 10);
  assert.equal(reads.length, 2);
  assert.deepEqual([...history.capture(fresh.board)[0].order], ['e10', 'e1000']);
  history.reset();
  const other = mount(1500);
  history.restore(other.board, saved);
  await settle();
  assert.equal(reads.length, 2);
});

test('a stale or stalled range cannot continue restoring or change the new board', async () => {
  for (const stale of ['cursor', 'incarnation', 'projection', 'detach', 'reset']) {
    const { h, history, mount, reads, answer, settle } = world();
    const saved = history.capture(mount(1, '', false).board);
    const fresh = mount(501);
    history.restore(fresh.board, saved);
    await settle();
    if (stale === 'incarnation') h.document.documentElement.setAttribute('data-board-incarnation', 'two');
    if (stale === 'projection') fresh.section.setAttribute('data-th', 'updated');
    if (stale === 'detach') h.mount('');
    if (stale === 'reset') history.reset();
    assert.equal(reads[0].query, 'name=t&before=2&limit=50&stubs=1');
    await answer(0, 1, 1, stale === 'cursor' ? {first_seq: 2, last_seq: 2, remaining: 1} : {});
    assert.equal(reads.length, 1, stale);
    assert.equal(fresh.host.querySelectorAll('.wb-entry').length, 1, stale);
  }
});

test('fresh history reads cover only the revision that requested them', async () => {
  for (const overtaken of [false, true]) {
    const { h, history, mount, reads, answer, settle } = world();
    const { section, host } = mount(10, rowHtml(9), true, 'mounted');
    await settle();
    const original = host.querySelector('.timeline-row');
    h.seenMap.set(original, {visible: true});
    const patched = [];
    function refresh(th) {
      history.refreshEntries(section, {name: 't', th, entries: {e10: {}}}, node => {
        patched.push(node);
        return {deferred: false, mutations: 0};
      });
    }
    refresh('mounted');
    await settle();
    assert.equal(reads.length, 0, 'fresh mount');
    h.seenMap.set(original, {visible: false});
    refresh('a');
    await settle();
    assert.ok(h.window.loadRange(host, host.querySelector('.history-gap'), 'up'));
    assert.equal(reads[0].query, 'name=t&before=10&limit=50&stubs=1');
    // A selected tail can hold data-th at "mounted" across both revisions.
    if (overtaken) refresh('b');
    await answer(0, 1, 9);
    const row = host.querySelector('.timeline-row'), live = row.querySelector('.wb-entry');
    assert.equal(live.id, 'e1');
    h.seenMap.set(row, {visible: true});
    h.watches.find(w => w.node === row && !w.unwatched).opt.onChange({visible: true});
    await settle();
    if (!overtaken) {
      assert.equal(reads.length, 1, 'no second read on page reveal');
      refresh('b');
      await settle();
    }
    assert.equal(reads[1].query, 'name=t&before=2&limit=50');
    await answer(1, 1, 1);
    assert.deepEqual(patched, [live]);
    section.setAttribute('data-th', 'b');
    refresh('b');
    await settle();
    assert.equal(reads.length, 2, 'releasing a held tail keeps current entries');
  }
});

test('refresh only visible off-tail entries, retry protected parts, and reject superseded answers', async () => {
  const { h, history, mount, reads, answer, settle } = world();
  const { section, host } = mount(100, rowHtml(7) + rowHtml(8), false);
  await settle();
  const [older, hidden, tail] = host.querySelectorAll('.timeline-row');
  const live = older.querySelector('.wb-entry'), patched = [];
  h.seenMap.set(older, {visible: true});
  h.seenMap.set(hidden, {visible: false});
  h.seenMap.set(tail, {visible: true});
  const patch = (node, incoming) => {
    assert.equal(node.id, incoming.id);
    assert.equal(h.window.wsLayoutScheduler.phase(), 'write');
    patched.push(node);
    incoming.remove();
    return {deferred: patched.length === 1, mutations: 1, inserted: []};
  };
  function refresh(th, entries_order = ['e100']) {
    const entries = Object.fromEntries(entries_order.map(id => [id, {}]));
    history.refreshEntries(section, {name:'t', th, entries, entries_order}, patch);
  }
  refresh('a', ['e7', 'e100']);
  await settle();
  assert.equal(reads.length, 0);
  refresh('b');
  await settle();
  assert.equal(reads[0].query, 'name=t&before=8&limit=50');
  refresh('c');
  await settle();
  await answer(0, 1, 7);
  assert.equal(patched.length, 0);
  const keeps = h.stat.keepApplies;
  await answer(1, 1, 7);
  assert.deepEqual(patched, [live]);
  assert.ok(h.stat.keepApplies > keeps);
  assert.deepEqual([...history.deferredEntries()], ['t']);
  history.retryEntries();
  await settle();
  await answer(2, 1, 7);
  assert.deepEqual(patched, [live, live]);
  assert.equal(history.deferredEntries().length, 0);
  refresh('c');
  await settle();
  assert.equal(reads.length, 3);
  h.seenMap.set(hidden, {visible: true});
  h.watches.find(w => w.node === hidden && !w.unwatched).opt.onChange({visible:true});
  await settle();
  assert.equal(reads[3].query, 'name=t&before=9&limit=50');
  history.reset();
  await answer(3, 1, 8);
  assert.equal(patched.length, 2);
});

test('a live row between an older cached row and the new tail restores in event order', async () => {
  const { h, history, mount, answer, settle } = world();
  const old = mount(2, rowHtml(1), false), row = old.host.querySelector('.timeline-row');
  row.outerHTML = rowHtml(1);
  h.window.evictRow(old.host, row, 20);
  const saved = history.capture(old.board);
  const fresh = mount(3);
  history.restore(fresh.board, saved);
  await settle();
  await answer(0, 1, 2);
  assert.deepEqual([...history.capture(fresh.board)[0].order], ['e1','e2','e3']);
});

test('a canonical patch overtaking restoration reissues the missing range on its own binding', async () => {
  const { history, mount, reads, answer, settle } = world();
  const saved = history.capture(mount(10, '', false).board);
  const { board, host, section } = mount(20);
  history.restore(board, saved);
  await settle();
  section.setAttribute('data-th', 'next');
  history.refreshEntries(section, {name: 't', th: 'next', entries: { e20: {} }}, () => assert.fail('no visible extras'));
  await answer(0, 10, 19);
  assert.equal(host.querySelectorAll('.wb-entry').length, 1);
  assert.equal(reads[1].query, reads[0].query);
  await answer(1, 10, 19);
  assert.deepEqual(Array.from(host.querySelectorAll('.wb-entry'), n => n.id), ['e10', 'e20']);
  assert.deepEqual(gaps(host), [[0, 10, 9], [10, 20, 9]]);
  assert.equal(reads.length, 2);
});

test('a cached segment covers its admitted membership without an additional page', async () => {
  const { h, history, mount, reads, settle } = world();
  const old = mount(3, rowHtml(2), false), row = old.host.querySelector('.timeline-row');
  row.outerHTML = rowHtml(2);
  h.window.evictRow(old.host, row, 20);
  const saved = history.capture(old.board);
  const fresh = mount(3);
  history.restore(fresh.board, saved);
  await settle();
  assert.equal(reads.length, 0);
  assert.deepEqual([...history.capture(fresh.board)[0].order], ['e2','e3']);
});
