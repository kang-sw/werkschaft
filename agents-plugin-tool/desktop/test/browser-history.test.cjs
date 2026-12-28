'use strict';
// The page history a card opened with a `cardKey` keeps while its view is retired:
// what is copied from the engine (browser-history.cjs), and when a reopened card
// gets it back (browser-cards.cjs). A restore stays open until a test settles it,
// and time moves only through the fake clock.
const test = require('node:test');
const assert = require('node:assert/strict');
const { TICK, IDLE_TTL } = require('../electron/browser-cards.cjs');
const { MAX_ENTRIES, MAX_PAGE_STATE, readHistory, restorable } = require('../electron/browser-history.cjs');
const { MAX_URL } = require('../electron/browser-guard.cjs');
const { setup, card, settle, mainNavigation, subframeMoves } = require('./browser-cards-harness.cjs');

const PIN = 'http://127.0.0.1:49015/s/abc';
const QUARTER_HOUR = 15 * 60 * 1000;
const at = (name) => `https://example.com/${name}`;
const entry = (name, fields) => ({ url: at(name), title: name, pageState: `typed on ${name}`, ...fields });
const engine = (entries, index) => ({ navigationHistory: { getAllEntries: () => entries, getActiveIndex: () => index } });
const names = (history) => history.entries.map((e) => e.title);

const REFUSED = ['http://127.0.0.1:3000/', 'http://192.168.0.1/', 'http://localhost/', 'https://example.com:49015/', 'https://user:pw@example.com/',
  'file:///etc/passwd', 'javascript:alert(1)', 'about:blank', at('a'.repeat(MAX_URL)), '', undefined, 42];

// --- what is copied ----------------------------------------------------------

test('every entry passes the guard when it is read and again when it is restored', () => {
  const mixed = REFUSED.flatMap((url, i) => [entry(`refused ${i}`, { url }), entry(`${i}`)]);
  const index = mixed.findIndex((e) => e.title === '5');
  const allowed = REFUSED.map((_, i) => `${i}`);
  const history = readHistory(engine(mixed, index), PIN);
  assert.deepEqual([names(history), history.index], [allowed, 5], 'the active entry keeps its place');
  assert.deepEqual(history.entries[5], entry('5'));

  const kept = restorable({ ...history, entries: mixed, index }, at('5'), PIN);
  assert.deepEqual([names(kept), kept.index], [allowed, 5]);
  assert.deepEqual(Object.keys(kept).sort(), ['entries', 'index'], 'only what the engine takes');

  for (const url of REFUSED) {
    const active = [entry('before'), entry('active', { url }), entry('after')];
    assert.equal(readHistory(engine(active, 1), PIN), null, String(url).slice(0, 40));
    assert.equal(restorable({ ...history, entries: active, index: 1 }, url, PIN), null, String(url).slice(0, 40));
  }
  assert.equal(restorable(null, at('5'), PIN), null);
});

test('an engine without a readable history leaves nothing to keep', () => {
  const broken = { navigationHistory: { getAllEntries() { throw new Error('destroyed'); }, getActiveIndex: () => 0 } };
  for (const wc of [broken, {}, engine(null, 0), engine([], -1), engine([entry('a')], -1), engine([entry('a')], 1), engine([entry('a')], 0.5), engine([null], 0)]) {
    assert.equal(readHistory(wc, PIN), null);
  }
  assert.deepEqual(names(readHistory(engine([null, entry('a')], 1), PIN)), ['a'], 'a broken entry beside the active one');
});

test('a long history keeps a bounded run of entries around the active one', () => {
  const long = Array.from({ length: MAX_ENTRIES * 3 }, (_, i) => entry(`${i}`));
  for (const index of [0, 1, MAX_ENTRIES, long.length - 2, long.length - 1]) {
    const history = readHistory(engine(long, index), PIN);
    const first = Number(history.entries[0].title);
    assert.equal(history.entries.length, MAX_ENTRIES);
    assert.deepEqual(names(history), long.slice(first, first + MAX_ENTRIES).map((e) => e.title), 'without a gap');
    assert.equal(history.entries[history.index].title, `${index}`);
  }
  const middle = readHistory(engine(long, MAX_ENTRIES), PIN);
  assert.ok(middle.index > 0 && middle.index < MAX_ENTRIES - 1, 'both directions stay');
  const [titled] = readHistory(engine([entry('a', { title: 'x'.repeat(5000) })], 0), PIN).entries;
  assert.ok(titled.title.length <= 200);
});

test('page state is bounded in total, nearest the active entry first, and an entry without it stays', () => {
  const stated = (sizes, index) => {
    const entries = sizes.map((size, i) => entry(`${i}`, { pageState: typeof size === 'number' ? 's'.repeat(size) : size?.raw }));
    const history = readHistory(engine(entries, index), PIN);
    assert.deepEqual([names(history), history.index], [entries.map((e) => e.title), index], 'every entry stays');
    return history.entries.map((e) => ('pageState' in e ? e.pageState.length : null));
  };
  const third = Math.floor(MAX_PAGE_STATE / 3);
  assert.deepEqual(stated([1, MAX_PAGE_STATE, 1], 1), [null, MAX_PAGE_STATE, null], 'the active entry comes first');
  assert.deepEqual(stated([1, MAX_PAGE_STATE + 1, 1], 1), [1, null, 1], 'one too large costs only itself');
  assert.deepEqual(stated([third, third, third, third, third], 2), [null, third, third, third, null]);
  for (const raw of [undefined, null, 42, {}, ['x']]) assert.deepEqual(stated([1, { raw }, 1], 1), [1, null, 1], String(raw));

  const bare = readHistory(engine([entry('a', { pageState: undefined })], 0), PIN);
  assert.deepEqual(restorable(bare, at('a'), PIN), { entries: [{ url: at('a'), title: 'a' }], index: 0 });
});

// --- when a card gets it back --------------------------------------------------

const VISITED = ['one', 'two', 'three'].map((name) => entry(name));
const asked = (view, op) => view.ops.filter(([name]) => name === op).map(([, value]) => value);
const loads = (view) => asked(view, 'load');
const restored = (view) => asked(view, 'restore');

/** Opens a card that went back from `three` to `two`. */
function visited(t, id, fields) {
  const view = card(t, id, { url: at('two'), ...fields });
  view.webContents.entries = VISITED.slice();
  view.webContents.activeIndex = 1;
  return view;
}

function evict(t, id) {
  for (const filler of ['f1', 'f2', 'f3']) {
    t.run('close', { id: filler });
    card(t, filler);
  }
  assert.ok(!t.cards.ids().includes(id));
}

/** Opens `cardKey` again on the page it was at. */
const again = (t, cardKey = 'key-a', fields = {}) => card(t, 'again', { url: at('two'), cardKey, ...fields });

function assertRestored(view, label) {
  assert.deepEqual([restored(view), loads(view)], [[{ entries: VISITED, index: 1 }], []], label);
}

function assertLoaded(view, label, url = at('two')) {
  assert.deepEqual([restored(view), loads(view)], [[], [url]], label);
}

test('a card evicted by the fourth live one returns to its page, history and page state', async () => {
  const t = setup();
  const old = visited(t, 'a');
  for (const id of ['b', 'c']) card(t, id);
  assert.deepEqual(t.cards.ids(), ['a', 'b', 'c']);
  card(t, 'd');
  assert.deepEqual(t.cards.ids(), ['b', 'c', 'd']);
  assert.ok(t.opened.some((s) => s.id === 'a' && s.event === 'closed' && s.reason === 'evicted'));
  assert.ok(old.webContents.destroyed);

  const view = again(t);
  assertRestored(view);
  const wc = view.webContents;
  wc.restores[0].resolve();
  await settle();
  Object.assign(wc, { url: at('two'), back: true, forward: true });
  wc.emit('did-navigate', {}, wc.url);
  const state = t.take().at(-1);
  assert.deepEqual([state.url, state.canGoBack, state.canGoForward], [at('two'), true, true]);
  assert.deepEqual(loads(view), []);
});

test('a hidden keyed card lives for 15 minutes, a card without a key for the older time', () => {
  const t = setup();
  visited(t, 'a');
  t.open('plain');
  for (const id of ['a', 'plain']) t.run('setVisible', { id, visible: false });
  t.c.advance(IDLE_TTL + TICK);
  assert.deepEqual(t.cards.ids(), ['a']);
  t.c.advance(QUARTER_HOUR - IDLE_TTL - 2 * TICK);
  assert.deepEqual(t.cards.ids(), ['a']);
  t.take();
  t.c.advance(2 * TICK);
  assert.deepEqual(t.cards.ids(), []);
  assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'idle' }]);
  assertRestored(again(t));
});

test('only the page the history stands at brings it back; any other address loads and drops it', () => {
  const same = setup();
  visited(same, 'a');
  evict(same, 'a');
  assertRestored(again(same, 'key-a', { url: 'HTTPS://Example.COM:443/two' }), 'the same address, written otherwise');

  for (const url of [at('one'), at('two#part'), 'https://example.org/new']) {
    const t = setup();
    visited(t, 'a');
    evict(t, 'a');
    assertLoaded(again(t, 'key-a', { url }), url, url);
    evict(t, 'again');
    assertLoaded(again(t), 'the old history is gone');
  }

  const t = setup();
  visited(t, 'a');
  evict(t, 'a');
  t.take();
  t.run('open', { id: 'again', url: 'http://localhost/', bounds: t.bounds(), cardKey: 'key-a' });
  assert.deepEqual(t.take(), [{ id: 'again', event: 'error', code: 'local_name' }]);
  assertRestored(again(t), 'a refused address opened nothing and cost nothing');
});

test('a history is used only under the dashboard origin it was read with', () => {
  for (const [url, kept] of [['http://127.0.0.1:49015/s/other', true], ['http://127.0.0.1:49016/s/abc', false], ['http://localhost:49015/s/abc', false], ['', false]]) {
    const t = setup();
    visited(t, 'a');
    evict(t, 'a');
    t.dash.getURL = () => url;
    (kept ? assertRestored : assertLoaded)(again(t), url);
  }
});

test('a history with refused or stateless entries is restored without them', () => {
  const t = setup();
  const { webContents: wc } = visited(t, 'a');
  wc.entries = [entry('gone', { url: 'http://127.0.0.1:3000/' }), entry('one', { pageState: undefined }), entry('two', { pageState: 's'.repeat(MAX_PAGE_STATE + 1) }), entry('three')];
  wc.activeIndex = 2;
  evict(t, 'a');
  assert.deepEqual(restored(again(t)), [{ entries: [{ url: at('one'), title: 'one' }, { url: at('two'), title: 'two' }, entry('three')], index: 1 }]);

  const u = setup();
  const refused = visited(u, 'a').webContents;
  refused.entries = [entry('one'), entry('two', { url: 'file:///etc/passwd' })];
  evict(u, 'a');
  assertLoaded(again(u), 'the active entry was refused');
});

// --- a restore that fails --------------------------------------------------------

function reopening(extra) {
  const t = setup(extra);
  visited(t, 'a');
  evict(t, 'a');
  const view = again(t);
  assertRestored(view);
  return { t, view, wc: view.webContents };
}

test('a restore the engine refuses loads the page once, and tells nobody what was typed', async () => {
  const secret = new Error('bad entry: typed on two');
  const { t, view, wc } = reopening();
  subframeMoves(wc);
  wc.restores[0].reject(secret);
  await settle();
  assert.deepEqual(loads(view), [at('two')], 'a frame inside the page is no newer navigation');

  const u = setup();
  visited(u, 'a');
  evict(u, 'a');
  u.env.failRestore = secret;
  const thrown = again(u);
  await settle();
  assert.deepEqual(loads(thrown), [at('two')], 'thrown at once');

  for (const x of [t, u]) {
    assert.equal(x.logs.length, 1);
    assert.doesNotMatch(JSON.stringify([x.logs, x.states, x.opened]), /typed on/);
  }
});

test('the page loaded in place of a refused restore passes the guard of that moment', async () => {
  const { t, view, wc } = reopening();
  t.dash.getURL = () => 'http://127.0.0.1:443/';
  wc.restores[0].reject(new Error('refused'));
  await settle();
  assert.deepEqual(loads(view), []);
  assert.deepEqual(t.take(), [{ id: 'again', event: 'blocked', url: at('two'), code: 'dashboard_port' }]);
});

const SUPERSEDED = {
  'the start of its own load': (t, wc) => mainNavigation(wc),
  'a page that committed': (t, wc) => wc.emit('did-navigate', {}, at('two')),
  'a move within the document': (t, wc) => wc.emit('did-navigate-in-page', {}, at('two#part'), true),
  'a lost renderer': (t, wc) => wc.emit('render-process-gone', {}, { reason: 'crashed' }),
  'a close': (t) => t.run('close', { id: 'again' }),
  closeAll: (t) => t.cards.closeAll(),
  eviction: (t) => evict(t, 'again'),
  'another card under its id': (t) => { t.run('close', { id: 'again' }); card(t, 'again', { url: at('new') }); },
};

for (const [name, supersede] of Object.entries(SUPERSEDED)) {
  test(`a restore that fails after ${name} loads nothing over it`, async () => {
    const { t, view, wc } = reopening();
    supersede(t, wc);
    const before = t.views.map(loads);
    wc.restores[0].reject(new Error('late'));
    await settle();
    assert.deepEqual(t.views.map(loads), before);
    assert.deepEqual(loads(view), []);
  });
}

test('a restore that fails after a newer request leaves that request alone', async () => {
  const { t, view, wc } = reopening();
  t.run('navigate', { id: 'again', url: at('newer') });
  wc.restores[0].reject(new Error('ERR_ABORTED'));
  await settle();
  assert.deepEqual(loads(view), [at('newer')]);
});

test('a restored page that cannot load tells its failure and is not loaded a second time', async () => {
  const { t, view, wc } = reopening();
  mainNavigation(wc);
  wc.emit('did-fail-load', {}, -106, 'ERR_INTERNET_DISCONNECTED', at('two'), true);
  wc.restores[0].reject(new Error('ERR_INTERNET_DISCONNECTED'));
  await settle();
  assert.deepEqual(t.take().filter((s) => s.event === 'load-failed').map((s) => [s.url, s.code]), [[at('two'), -106]]);
  assert.deepEqual([loads(view), view.visible], [[], false]);
});

// --- what is forgotten -------------------------------------------------------------

test('a history the user closed, live or retired, never comes back', () => {
  const ends = {
    'a live close': (t) => t.run('close', { id: 'a' }),
    'a live discard': (t) => {
      t.take();
      t.run('discard', { cardKey: 'key-a' });
      assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'closed' }]);
    },
    'a live closeAll': (t) => t.cards.closeAll(),
    'a retired discard': (t) => { evict(t, 'a'); t.run('discard', { cardKey: 'key-a' }); },
    'a close that crossed the retirement': (t) => { evict(t, 'a'); t.run('close', { id: 'a' }); },
    'a retired closeAll': (t) => { evict(t, 'a'); t.cards.closeAll(); },
    'a restore already used': (t) => { evict(t, 'a'); assertRestored(again(t)); t.run('close', { id: 'again' }); },
  };
  for (const [name, end] of Object.entries(ends)) {
    const t = setup();
    const old = visited(t, 'a');
    end(t);
    assert.ok(old.webContents.destroyed, name);
    assertLoaded(again(t), name);
  }
});

test('a late close of a retired view does not touch the card opened again under its key', () => {
  const t = setup();
  visited(t, 'a');
  evict(t, 'a');
  visited(t, 'second', { cardKey: 'key-a' });
  t.run('close', { id: 'a' });
  assert.ok(t.cards.ids().includes('second'));
  evict(t, 'second');
  t.run('close', { id: 'a' });
  const third = again(t);
  assertRestored(third, 'the second view kept its own');
  t.run('discard', { cardKey: 'key-a' });
  assert.ok(third.webContents.destroyed, 'a discard names the card, whichever view shows it');
  assertLoaded(again(t));
});

test('an id used again by another card leaves the first card its history', () => {
  const t = setup();
  visited(t, 'a');
  evict(t, 'a');
  assertLoaded(visited(t, 'a', { cardKey: 'key-b' }), 'another key starts empty');
  t.run('close', { id: 'a' });
  t.run('discard', { cardKey: 'key-b' });
  assertRestored(again(t));
});

test('at most 16 retired histories are kept, the oldest dropped', () => {
  const t = setup();
  // Three stay live, so 17 are retired in order.
  for (let i = 0; i < 20; i += 1) visited(t, `c${i}`);
  assertRestored(again(t, 'key-c1'));
  t.run('close', { id: 'again' });
  assertRestored(again(t, 'key-c2'), 'a card that is open again takes no place');
  t.run('close', { id: 'again' });
  assertLoaded(again(t, 'key-c0'));
});

test('a card opened without a key keeps no history', () => {
  const t = setup();
  t.open('a', at('two'));
  t.views[0].webContents.entries = VISITED.slice();
  t.views[0].webContents.activeIndex = 1;
  evict(t, 'a');
  t.open('a', at('two'));
  assertLoaded(t.views.at(-1));
});

test('what was typed on a page reaches no event and no log over a whole card life', async () => {
  const t = setup();
  const seen = [];
  const note = () => seen.push(...t.opened, ...t.states);
  visited(t, 'a');
  note();
  evict(t, 'a');
  note();
  const { webContents: wc } = again(t);
  note();
  mainNavigation(wc);
  wc.emit('did-fail-load', {}, -105, 'ERR_NAME_NOT_RESOLVED', at('two'), true);
  wc.restores[0].reject(new Error('typed on two'));
  await settle();
  t.cards.closeAll();
  note();
  assert.ok(seen.length > 0);
  assert.doesNotMatch(JSON.stringify([seen, t.logs]), /typed on/);
});
