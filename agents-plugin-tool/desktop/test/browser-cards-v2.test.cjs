'use strict';
// Cards opened with a `cardKey` (browser.v2): covers and their stills, the
// camera seam, page zoom, and what survives a retirement. Page reads stay open
// until a test settles them, and time moves only through the fake clock.
const test = require('node:test');
const assert = require('node:assert/strict');
const { TICK } = require('../electron/browser-cards.cjs');
const { COVER_TIMEOUT, MAX_JPEG } = require('../electron/browser-snapshots.cjs');
const { setup } = require('./browser-cards-harness.cjs');

const LADDER = [25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500];
const DAY = 24 * 60 * 60 * 1000;

/** Opens a keyed card and answers its view; its own events move to `t.opened`, older ones are dropped. */
function card(t, id, fields = {}) {
  t.take();
  t.run('open', { id, url: 'https://example.com/', bounds: t.bounds(), visible: true, cardKey: `key-${id}`, ...fields });
  const view = t.views.at(-1);
  t.opened = t.take();
  t.trace.length = 0;
  return view;
}

const settle = () => new Promise((resolve) => { setImmediate(resolve); });
const traced = (t) => t.trace.splice(0);
const cover = (t, id, covered = true) => t.run('setCover', { id, covered });
const ack = (t, id, gen) => t.run('snapshotReady', { id, gen });
const zoomOf = (states, id) => states.findLast((s) => s.id === id && s.event === 'state')?.zoomPercent;
const jpegUrl = (name) => `data:image/jpeg;base64,${Buffer.from(name).toString('base64')}`;

function image(name) {
  return { qualities: [], isEmpty: () => false, toJPEG(quality) { this.qualities.push(quality); return Buffer.from(name); } };
}

/** Settles one page read (the latest by default) and lets main react. */
async function read(view, name, at = -1) {
  view.webContents.captures.at(at).resolve(typeof name === 'string' ? image(name) : name);
  await settle();
}

/** Covers a card, delivers its still and acknowledges it: the view is hidden, the still kept. */
async function freeze(t, id, view, name) {
  cover(t, id);
  await read(view, name);
  const still = t.states.findLast((s) => s.id === id && s.event === 'snapshot');
  assert.equal(still?.dataUrl, jpegUrl(name));
  ack(t, id, still.gen);
  assert.equal(view.visible, false);
  return still.gen;
}

const mainNavigation = (wc, isSameDocument = false) => wc.emit('did-start-navigation', { isMainFrame: true, isSameDocument });

test('a cover hides the view only once its slot drew the still, and a reveal is announced around the show', async () => {
  const t = setup();
  const v = card(t, 'a');
  cover(t, 'a');
  assert.equal(v.webContents.captures.length, 1, 'one read per cover');
  assert.deepEqual(traced(t), [], 'nothing changes while the page is read');
  const still = image('first');
  await read(v, still);
  assert.deepEqual(still.qualities, [85]);
  const [snapshot, ...rest] = t.take();
  assert.deepEqual(rest, []);
  assert.deepEqual(snapshot, { id: 'a', event: 'snapshot', gen: snapshot.gen, dataUrl: jpegUrl('first') });
  assert.ok(Number.isSafeInteger(snapshot.gen) && snapshot.gen > 0);
  assert.equal(v.visible, true, 'the view stays until the slot drew it');
  ack(t, 'a', snapshot.gen + 1);
  assert.equal(v.visible, true, 'an answer to another still hides nothing');
  ack(t, 'a', snapshot.gen);
  assert.deepEqual(traced(t), ['a:snapshot', 'v0 hide']);
  ack(t, 'a', snapshot.gen);
  cover(t, 'a');
  t.c.advance(COVER_TIMEOUT * 4);
  assert.deepEqual(traced(t), [], 'a repeated answer or cover changes nothing');
  assert.equal(v.webContents.captures.length, 1);

  cover(t, 'a', false);
  assert.deepEqual(traced(t), ['a:reveal', 'v0 show', 'a:shown']);
  const [reveal, shown] = t.take();
  assert.ok(reveal.gen > snapshot.gen);
  assert.deepEqual([reveal, shown], [{ id: 'a', event: 'reveal', gen: reveal.gen }, { id: 'a', event: 'shown', gen: reveal.gen }]);
});

test('a slow read or a missing answer cannot hold a cover past its limit', async () => {
  const t = setup();
  const v = card(t, 'a');
  cover(t, 'a');
  t.c.advance(COVER_TIMEOUT - 1);
  assert.equal(v.visible, true);
  t.c.advance(1);
  assert.deepEqual(traced(t), ['v0 hide'], 'hidden without a still');
  await read(v, 'late');
  assert.deepEqual(traced(t), ['a:snapshot'], 'the read of the shown page still fills the empty slot');
  cover(t, 'a', false);
  t.take();
  traced(t);

  cover(t, 'a');
  await read(v, 'unanswered');
  const { gen } = t.take()[0];
  t.c.advance(COVER_TIMEOUT - 1);
  assert.equal(v.visible, true);
  t.c.advance(1);
  assert.deepEqual(traced(t), ['a:snapshot', 'v0 hide']);
  ack(t, 'a', gen);
  assert.deepEqual(traced(t), []);
});

test('overlapping reads: only the latest cover may use its own', async () => {
  for (const order of [[0, 1], [1, 0]]) {
    const t = setup();
    const v = card(t, 'a');
    cover(t, 'a');
    cover(t, 'a', false);
    cover(t, 'a');
    assert.equal(v.webContents.captures.length, 2);
    t.take();
    for (const at of order) await read(v, `read ${at}`, at);
    const snapshots = t.take();
    assert.deepEqual(snapshots.map((s) => [s.event, s.dataUrl]), [['snapshot', jpegUrl('read 1')]], `settled ${order}`);
    assert.equal(v.visible, true);
    ack(t, 'a', snapshots[0].gen);
    assert.equal(v.visible, false);
  }
});

test('a quick reveal cancels the hide at every stage of the cover', async () => {
  const t = setup();
  const v = card(t, 'a');
  cover(t, 'a');
  cover(t, 'a', false);
  await read(v, 'unused');
  t.c.advance(COVER_TIMEOUT * 2);
  assert.deepEqual(traced(t), ['a:reveal', 'a:shown'], 'cancelled while the page was read');

  cover(t, 'a');
  await read(v, 'sent');
  const { gen } = t.take().at(-1);
  cover(t, 'a', false);
  ack(t, 'a', gen);
  t.c.advance(COVER_TIMEOUT * 2);
  assert.deepEqual(traced(t), ['a:snapshot', 'a:reveal', 'a:shown'], 'cancelled while the slot drew it');
  assert.equal(v.visible, true);

  cover(t, 'a');
  ack(t, 'a', gen);
  await read(v, 'again');
  ack(t, 'a', gen);
  assert.equal(v.visible, true, 'the answer to the cancelled still does not count for the next');
  ack(t, 'a', t.take().at(-1).gen);
  assert.equal(v.visible, false);
});

const FAILED_READS = {
  'rejected read': (c) => c.reject(new Error('no surface')),
  'no image': (c) => c.resolve(null),
  'empty image': (c) => c.resolve({ isEmpty: () => true, toJPEG: () => Buffer.from('x') }),
  'failed encoding': (c) => c.resolve({ isEmpty: () => false, toJPEG() { throw new Error('encoder'); } }),
  'no bytes': (c) => c.resolve({ isEmpty: () => false, toJPEG: () => Buffer.alloc(0) }),
  'oversized still': (c) => c.resolve({ isEmpty: () => false, toJPEG: () => Buffer.alloc(MAX_JPEG + 1) }),
};

for (const [name, fail] of Object.entries(FAILED_READS)) {
  test(`a cover without usable pixels (${name}) falls back to the last still of the page, else hides at once`, async () => {
    const t = setup();
    const v = card(t, 'a');
    cover(t, 'a');
    fail(v.webContents.captures.at(-1));
    await settle();
    assert.deepEqual(traced(t), ['v0 hide'], 'nothing to wait for');
    cover(t, 'a', false);

    const first = await freeze(t, 'a', v, 'kept');
    cover(t, 'a', false);
    t.take();
    traced(t);
    cover(t, 'a');
    fail(v.webContents.captures.at(-1));
    await settle();
    const [again] = t.take();
    assert.equal(again.dataUrl, jpegUrl('kept'));
    assert.ok(again.gen > first, 'sent again under a new generation');
    assert.equal(v.visible, true);
    ack(t, 'a', first);
    assert.equal(v.visible, true);
    ack(t, 'a', again.gen);
    assert.deepEqual(traced(t), ['a:snapshot', 'v0 hide']);
  });
}

test('a read that throws at once is a failed read, for a cover and for the camera', async () => {
  const t = setup();
  const v = card(t, 'a');
  v.webContents.capturePage = () => { throw new Error('destroyed'); };
  assert.equal(await t.cards.captureForCamera()[0].image, null);
  cover(t, 'a');
  await settle();
  assert.deepEqual(traced(t), ['v0 hide']);
});

test('a read still running at the limit leaves the last still of the page in the slot', async () => {
  const t = setup();
  const v = card(t, 'a');
  await freeze(t, 'a', v, 'kept');
  cover(t, 'a', false);
  t.take();
  traced(t);
  cover(t, 'a');
  t.c.advance(COVER_TIMEOUT);
  assert.deepEqual(traced(t), ['a:snapshot', 'v0 hide']);
  assert.equal(t.take()[0].dataUrl, jpegUrl('kept'));
});

const PAGE_CHANGES = {
  'a requested navigation': (t) => t.run('navigate', { id: 'a', url: 'https://example.org/next' }),
  'the start of a navigation': (t, wc) => mainNavigation(wc),
  'the start of a navigation (positional arguments)': (t, wc) => wc.emit('did-start-navigation', {}, 'https://example.org/', false, true),
  'a committed navigation': (t, wc) => wc.emit('did-navigate', {}, 'https://example.org/'),
  'a move within the document': (t, wc) => wc.emit('did-navigate-in-page', {}, 'https://example.com/#part', true),
  'a failed load': (t, wc) => wc.emit('did-fail-load', {}, -105, 'ERR_NAME_NOT_RESOLVED', 'https://example.org/', true),
  'a lost renderer': (t, wc) => wc.emit('render-process-gone', {}, { reason: 'crashed', exitCode: 1 }),
};

for (const [name, change] of Object.entries(PAGE_CHANGES)) {
  test(`${name} drops every still and read of the old page`, async () => {
    // Under a finished cover: the slot is told, and the old pixels never return.
    const t = setup();
    const v = card(t, 'a');
    const gen = await freeze(t, 'a', v, 'old page');
    t.take();
    traced(t);
    change(t, v.webContents);
    const cleared = t.take().filter((s) => s.event === 'snapshot-cleared');
    assert.equal(cleared.length, 1);
    assert.deepEqual(cleared[0], { id: 'a', event: 'snapshot-cleared', gen: cleared[0].gen });
    assert.ok(cleared[0].gen > gen);
    assert.equal(v.visible, false);
    cover(t, 'a', false);
    if (name === 'a failed load') {
      assert.equal(v.visible, false, 'the error page of the engine is never shown');
      v.webContents.emit('did-navigate', {}, 'https://example.org/');
    }
    assert.equal(v.visible, true);
    traced(t);
    cover(t, 'a');
    // A lost renderer has no page to read, so its cover may already be over.
    v.webContents.captures.at(-1).reject(new Error('no surface'));
    await settle();
    assert.deepEqual(traced(t), ['v0 hide'], 'the old still is no fallback for the new page');

    // Under a cover still waiting: it ends at once, and its read is void.
    const u = setup();
    const w = card(u, 'a');
    cover(u, 'a');
    change(u, w.webContents);
    assert.equal(w.visible, false);
    await read(w, 'old page', 0);
    u.c.advance(COVER_TIMEOUT * 2);
    assert.deepEqual(u.take().filter((s) => s.event === 'snapshot'), []);

    // Under a still the slot has not drawn yet.
    const x = setup();
    const y = card(x, 'a');
    cover(x, 'a');
    await read(y, 'old page');
    const sent = x.take().at(-1).gen;
    change(x, y.webContents);
    assert.ok(x.take().find((s) => s.event === 'snapshot-cleared').gen > sent);
    assert.equal(y.visible, false);
  });
}

test('moves that keep the page keep its still', async () => {
  const t = setup();
  const v = card(t, 'a');
  await freeze(t, 'a', v, 'kept');
  t.take();
  const wc = v.webContents;
  mainNavigation(wc, true);
  wc.emit('did-start-navigation', { isMainFrame: false, isSameDocument: false });
  wc.emit('did-navigate-in-page', {}, 'https://example.com/#part', false);
  wc.emit('did-fail-load', {}, -3, 'ERR_ABORTED', 'https://example.com/', true);
  wc.emit('did-fail-load', {}, -105, 'ERR_NAME_NOT_RESOLVED', 'https://example.org/', false);
  assert.deepEqual(t.take().filter((s) => s.event !== 'state'), []);
  cover(t, 'a', false);
  cover(t, 'a');
  await read(v, null);
  assert.equal(t.take().at(-1).dataUrl, jpegUrl('kept'));
});

test('a page change of an uncovered card says nothing about stills', () => {
  const t = setup();
  const v = card(t, 'a');
  mainNavigation(v.webContents);
  v.webContents.emit('did-navigate', {}, 'https://example.org/');
  assert.deepEqual(t.take().map((s) => s.event), ['state']);
  assert.equal(v.visible, true);
});

test('a crashed card is covered at once, without a read, and works again after a reload', async () => {
  const t = setup();
  const v = card(t, 'a');
  v.webContents.emit('render-process-gone', {}, { reason: 'crashed' });
  traced(t);
  cover(t, 'a');
  assert.deepEqual(traced(t), ['v0 hide']);
  assert.equal(v.webContents.captures.length, 0);
  cover(t, 'a', false);
  t.run('reload', { id: 'a' });
  await freeze(t, 'a', v, 'back');
});

test('a read or a limit that outlives its card touches neither the slot nor the next card under that id', async () => {
  const ends = {
    close: (t) => t.run('close', { id: 'a' }),
    closeAll: (t) => t.cards.closeAll(),
    evicted: (t) => { for (const id of ['b', 'c', 'd']) card(t, id); },
  };
  for (const [name, end] of Object.entries(ends)) {
    const t = setup();
    const old = card(t, 'a');
    const [seen] = t.cards.captureForCamera();
    cover(t, 'a');
    end(t);
    assert.ok(old.webContents.destroyed, name);
    assert.ok(!t.cards.ids().includes('a'), name);
    const next = card(t, 'a');
    old.webContents.captures[0].resolve(image('camera'));
    await read(old, 'cover', 1);
    t.c.advance(COVER_TIMEOUT * 2);
    assert.equal(seen.current(), false, name);
    seen.publish(image('camera'));
    assert.deepEqual([t.take(), traced(t), next.visible], [[], [], true], name);
  }
});

/** Every order of `length` toggles out of `names`. */
function* toggles(names, length) {
  if (!length) { yield []; return; }
  for (const rest of toggles(names, length - 1)) for (const name of names) yield [...rest, name];
}

test('any order of hide, cover and camera ends in the view all three allow, and shown always means visible', () => {
  for (const slow of [false, true]) {
    for (const steps of toggles(['visible', 'covered', 'camera'], 5)) {
      const label = `${slow ? 'slow' : 'fast'}: ${steps.join(' ')}`;
      const t = setup();
      const v = card(t, 'a');
      const now = { visible: true, covered: false, camera: false };
      for (const step of steps) {
        now[step] = !now[step];
        if (step === 'visible') t.run('setVisible', { id: 'a', visible: now.visible });
        else if (step === 'covered') cover(t, 'a', now.covered);
        else t.cards.suppressForCamera(now.camera);
        // Only a cover may wait; every other reason hides now, and a reveal shows now.
        if (!now.visible || now.camera) assert.equal(v.visible, false, label);
        else if (!now.covered) assert.equal(v.visible, true, label);
        if (slow) t.c.advance(COVER_TIMEOUT);
      }
      t.c.advance(COVER_TIMEOUT);
      assert.equal(v.visible, now.visible && !now.covered && !now.camera, label);

      let up = true;
      let revealing = false;
      for (const entry of t.trace) {
        if (entry === 'a:reveal') revealing = true;
        else if (entry === 'v0 show') { assert.ok(revealing, `${label}: a show follows its reveal`); up = true; }
        else if (entry === 'v0 hide') { up = false; revealing = false; }
        else if (entry === 'a:shown') { assert.ok(up && revealing, `${label}: shown while up`); revealing = false; }
      }
      checkGenerations(t.states, label);
    }
  }
});

/** Every event takes a later generation than all before it; `shown` repeats its own reveal's. */
function checkGenerations(states, label) {
  let last = 0;
  const reveals = new Map();
  for (const s of states.filter((x) => x.gen !== undefined)) {
    if (s.event === 'shown') {
      assert.equal(s.gen, reveals.get(s.id), label);
      continue;
    }
    assert.ok(s.gen > last, `${label}: ${s.event} ${s.gen} after ${last}`);
    last = s.gen;
    if (s.event === 'reveal') reveals.set(s.id, s.gen);
  }
}

test('generations rise across cards, covers, the camera, page changes and a reopened id', async () => {
  const t = setup();
  const open = (id) => {
    t.run('open', { id, url: 'https://example.com/', bounds: t.bounds(), visible: true, cardKey: `key-${id}` });
    return t.views.at(-1);
  };
  const a = open('a');
  const b = open('b');
  await freeze(t, 'a', a, 'a');
  cover(t, 'b');
  for (const entry of t.cards.captureForCamera()) entry.publish(image('camera'));
  t.cards.suppressForCamera(true);
  t.cards.suppressForCamera(false);
  mainNavigation(a.webContents);
  cover(t, 'a', false);
  await read(b, 'b');
  t.run('close', { id: 'a' });
  const next = open('a');
  await freeze(t, 'a', next, 'reopened');
  checkGenerations(t.states, 'mixed');
  const kinds = new Set(t.states.filter((s) => s.gen !== undefined).map((s) => s.event));
  assert.deepEqual([...kinds].sort(), ['reveal', 'shown', 'snapshot', 'snapshot-cleared']);
});

test('shown is told only for a view that is really up', () => {
  const t = setup();
  const v = card(t, 'a', { covered: true });
  assert.equal(v.visible, false, 'opened under an overlay');
  assert.deepEqual(t.opened.map((s) => s.event), ['state']);
  assert.equal(v.webContents.captures.length, 0, 'a page never shown is not read');
  t.cards.suppressForCamera(true);
  cover(t, 'a', false);
  assert.deepEqual(traced(t), [], 'uncovered while suppressed');
  v.failVisible = true;
  t.cards.suppressForCamera(false);
  assert.deepEqual(traced(t), ['a:reveal'], 'a show that failed is not told');
  v.failVisible = false;
  t.run('setBounds', { id: 'a', bounds: t.bounds(11) });
  assert.deepEqual(traced(t), ['a:reveal', 'v0 show', 'a:shown'], 'and is tried again');
  t.run('setBounds', { id: 'a', bounds: t.bounds(12) });
  assert.deepEqual(traced(t), [], 'a shown card is not told again on every placement');
  card(t, 'b', { visible: false });
  assert.deepEqual(t.opened.map((s) => s.event), ['state']);
});

test('a cover hide that failed is tried again', () => {
  const t = setup();
  const v = card(t, 'a');
  v.failVisible = true;
  cover(t, 'a');
  t.c.advance(COVER_TIMEOUT);
  assert.equal(v.visible, true);
  v.failVisible = false;
  t.run('setBounds', { id: 'a', bounds: t.bounds(11) });
  assert.equal(v.visible, false);
});

test('a real hide ends a waiting cover', async () => {
  const t = setup();
  const v = card(t, 'a');
  for (const hide of [{ op: 'setVisible', fields: { visible: false } }, { op: 'setBounds', fields: { bounds: { x: 0, y: 0, w: 0, h: 0 } } }]) {
    cover(t, 'a');
    traced(t);
    t.run(hide.op, { id: 'a', ...hide.fields });
    assert.deepEqual(traced(t), ['v0 hide'], hide.op);
    await read(v, 'unused');
    assert.deepEqual(traced(t), [], `${hide.op}: its read is void`);
    cover(t, 'a', false);
    t.run('setBounds', { id: 'a', bounds: t.bounds() });
    t.run('setVisible', { id: 'a', visible: true });
    assert.equal(v.visible, true);
  }
});

test('covering a card returns the keyboard only when that card held it', async () => {
  const t = setup();
  const a = card(t, 'a');
  const b = card(t, 'b');
  b.webContents.focused = true;
  await freeze(t, 'a', a, 'a');
  assert.equal(t.dash.focusCalls, 0, 'another card is in use');
  await freeze(t, 'b', b, 'b');
  assert.equal(t.dash.focusCalls, 1);
  cover(t, 'b', false);
  t.win.focused = false;
  await freeze(t, 'b', b, 'b again');
  assert.equal(t.dash.focusCalls, 1, 'an unfocused window is never given focus');
});

/** How long the card stays open from now, in fake ms. */
function lifetime(t, id) {
  let ms = 0;
  while (t.cards.ids().includes(id)) {
    assert.ok(ms < DAY, `${id} is never closed`);
    t.c.advance(TICK);
    ms += TICK;
  }
  return ms;
}

test('a covered or suppressed card gathers no idle time; only a hidden one does', () => {
  const control = setup();
  card(control, 'a');
  control.run('setVisible', { id: 'a', visible: false });
  const idle = lifetime(control, 'a');
  assert.ok(idle > 3 * TICK);

  const t = setup();
  card(t, 'a');
  cover(t, 'a');
  t.c.advance(idle * 3);
  assert.deepEqual(t.cards.ids(), ['a'], 'covered');
  t.cards.suppressForCamera(true);
  cover(t, 'a', false);
  t.c.advance(idle * 3);
  assert.deepEqual(t.cards.ids(), ['a'], 'suppressed');
  t.cards.suppressForCamera(false);
  cover(t, 'a');
  t.run('setVisible', { id: 'a', visible: false });
  assert.ok(Math.abs(lifetime(t, 'a') - idle) <= TICK, 'the full time counts from the hide, though it is covered too');

  const u = setup();
  card(u, 'a');
  u.run('setVisible', { id: 'a', visible: false });
  u.c.advance(idle - 2 * TICK);
  cover(u, 'a');
  u.run('setVisible', { id: 'a', visible: true });
  u.c.advance(idle * 2);
  assert.deepEqual(u.cards.ids(), ['a'], 'wanted again under a cover');
});

test('in one batch a cover fences its own card only, and nothing moves across it', async () => {
  const t = setup();
  const a = card(t, 'a');
  const b = card(t, 'b');
  const placed = (v) => v.ops.filter(([op]) => op === 'bounds').map(([, r]) => r.x);
  const batch = (...jobs) => { for (const [op, fields] of jobs) assert.equal(t.cards.handle(op, fields), true, op); t.cards.flush(); };
  for (const v of [a, b]) v.ops.length = 0;
  batch(
    ['setBounds', { id: 'a', bounds: t.bounds(1) }], ['setBounds', { id: 'b', bounds: t.bounds(1) }],
    ['setCover', { id: 'a', covered: true }], ['discard', { cardKey: 'key-gone' }],
    ['setBounds', { id: 'a', bounds: t.bounds(2) }], ['discard', { cardKey: 'key-gone' }],
    ['setBounds', { id: 'a', bounds: t.bounds(3) }], ['setBounds', { id: 'b', bounds: t.bounds(3) }],
  );
  assert.deepEqual([placed(a), placed(b)], [[1, 3], [3]]);
  assert.equal(a.webContents.captures.length, 1);
  await read(a, 'a');
  const { gen } = t.take().at(-1);
  traced(t);

  batch(['setCover', { id: 'a', covered: false }], ['snapshotReady', { id: 'a', gen }]);
  assert.deepEqual(traced(t), ['a:reveal', 'a:shown'], 'an answer behind the reveal hides nothing');

  cover(t, 'a');
  await read(a, 'a again');
  const next = t.take().at(-1).gen;
  traced(t);
  batch(['snapshotReady', { id: 'a', gen: next }], ['setCover', { id: 'a', covered: false }]);
  assert.deepEqual(traced(t), ['v0 hide', 'a:reveal', 'v0 show', 'a:shown']);

  const reads = a.webContents.captures.length;
  batch(['setVisible', { id: 'a', visible: false }], ['setCover', { id: 'a', covered: true }], ['setVisible', { id: 'a', visible: true }]);
  assert.deepEqual(traced(t), ['v0 hide'], 'the hide is not merged into the later show');
  assert.equal(a.webContents.captures.length, reads);
});

test('opening a live card again applies its cover only under the same key', () => {
  const t = setup();
  const v = card(t, 'a');
  const again = (fields) => t.run('open', { id: 'a', url: 'https://example.org/', bounds: t.bounds(), visible: true, ...fields });
  again({ cardKey: 'key-other', covered: true });
  t.c.advance(COVER_TIMEOUT);
  assert.equal(v.visible, true, 'the cover of another card');
  again({ cardKey: 'key-a', covered: true });
  t.c.advance(COVER_TIMEOUT);
  assert.equal(v.visible, false);
  again({ cardKey: 'key-a' });
  assert.equal(v.visible, false, 'an open that says nothing about the cover keeps it');
  again({ cardKey: 'key-a', covered: false });
  assert.equal(v.visible, true);
  assert.equal(t.views.length, 1);
});

// --- page zoom ---------------------------------------------------------------

const level = (percent) => Math.log(percent / 100) / Math.log(1.2);

function assertZoom(t, view, id, percent) {
  assert.ok(Math.abs(view.webContents.zoomLevel - level(percent)) < 1e-6, `${id}: level ${view.webContents.zoomLevel} for ${percent} %`);
  assert.equal(view.webContents.zoomMode, 'isolated');
  const told = zoomOf(t.states, id);
  if (told !== undefined) assert.equal(told, percent);
}

/** Emits an engine input event and tells whether the page and the menu lost it. */
function input(wc, event, fields) {
  let prevented = false;
  wc.emit(event, { preventDefault() { prevented = true; } }, fields);
  return prevented;
}

const press = (wc, key, fields) => input(wc, 'before-input-event', { type: 'keyDown', key, ...fields });
const wheel = (wc, fields, modifiers = ['control']) => input(wc, 'before-mouse-event', { type: 'mouseWheel', modifiers, ...fields });

test('the zoom keys walk all 17 steps of a focused card and never reach the menu', () => {
  for (const platform of ['darwin', 'win32', 'linux']) {
    const mod = platform === 'darwin' ? { meta: true } : { control: true };
    const other = platform === 'darwin' ? { control: true } : { meta: true };
    const t = setup({ platform });
    const v = card(t, 'a');
    const neighbour = card(t, 'b');
    assert.equal(zoomOf(t.opened, 'b'), 100);
    const wc = v.webContents;
    assert.equal(press(wc, '=', mod), false, `${platform}: an unfocused card leaves the key alone`);
    wc.focused = true;
    const walk = (key, fields) => {
      const seen = [];
      for (let i = 0; i < LADDER.length; i += 1) {
        assert.equal(press(wc, key, { ...mod, ...fields }), true, `${platform}: ${key}`);
        assertZoom(t, v, 'a', zoomOf(t.states, 'a'));
        seen.push(zoomOf(t.states, 'a'));
      }
      return [...new Set(seen)];
    };
    assert.deepEqual(walk('='), LADDER.filter((p) => p > 100), platform);
    t.take();
    assert.equal(press(wc, '+', { ...mod, shift: true }), true, `${platform}: the last step still keeps the key`);
    assert.deepEqual(t.take(), [], 'and tells nothing new');
    assert.deepEqual(walk('-'), LADDER.filter((p) => p < 500).reverse(), platform);
    assert.deepEqual(walk('+', { shift: true }), LADDER.slice(1), platform);
    press(wc, '0', mod);
    assertZoom(t, v, 'a', 100);
    // An input method hides the character: the key's place decides.
    press(wc, 'Process', { ...mod, code: 'Equal' });
    assertZoom(t, v, 'a', 110);
    press(wc, 'Process', { ...mod, code: 'Minus' });
    assertZoom(t, v, 'a', 100);

    for (const [key, fields] of [['=', {}], ['=', other], ['=', { ...mod, ...other }], ['=', { ...mod, alt: true }],
      ['0', { ...mod, type: 'keyUp' }], ['a', { ...mod, code: 'Equal' }]]) {
      assert.equal(press(wc, key, fields), false, `${platform}: ${key} ${JSON.stringify(fields)}`);
    }
    t.run('setVisible', { id: 'a', visible: false });
    assert.equal(press(wc, '=', mod), false, `${platform}: hidden`);
    assertZoom(t, v, 'a', 100);
    assertZoom(t, neighbour, 'b', 100);
  }
});

test('each card keeps its own zoom, isolated before its page loads and put back after a navigation', () => {
  const t = setup();
  const v = card(t, 'a');
  const other = card(t, 'b');
  const order = v.ops.map(([op]) => op);
  assert.ok(order.includes('zoomMode') && order.indexOf('zoomMode') < order.indexOf('load'));
  for (const percent of LADDER) {
    t.run('setPageZoom', { id: 'a', zoomPercent: percent });
    assertZoom(t, v, 'a', percent);
  }
  assertZoom(t, other, 'b', 100);
  t.take();
  t.run('setPageZoom', { id: 'a', zoomPercent: 500 });
  assert.equal(t.cards.handle('setPageZoom', { id: 'a', zoomPercent: 120 }), false, 'off the ladder');
  assert.deepEqual(t.take(), []);

  v.webContents.zoomLevel = 0;
  v.webContents.zoomMode = 'default';
  v.webContents.emit('did-navigate', {}, 'https://example.org/');
  assertZoom(t, v, 'a', 500);
  t.run('resetPageZoom', { id: 'a' });
  assertZoom(t, v, 'a', 100);
  assert.equal(t.dash.zoom, 1);
});

test('a wheel notch told by two engine events steps once within 250 ms', () => {
  const t = setup({ platform: 'win32' });
  const v = card(t, 'a');
  const wc = v.webContents;
  const at = (percent, label) => assert.equal(zoomOf(t.states, 'a') ?? 100, percent, label);
  assert.equal(wheel(wc, { wheelTicksY: 1 }), true);
  at(110, 'the mouse event');
  wc.emit('zoom-changed', {}, 'in');
  t.c.advance(249);
  wc.emit('zoom-changed', {}, 'in');
  at(110, 'its echoes');
  t.c.advance(1);
  wc.emit('zoom-changed', {}, 'in');
  at(125, 'a notch of its own');
  assert.equal(wheel(wc, { wheelTicksY: 1 }), true, 'an echo is still kept from the page');
  at(125, 'the other way round');

  t.c.advance(250);
  for (const percent of [110, 100, 90]) { wheel(wc, { wheelTicksY: -1 }); at(percent, 'quick notches of one source'); }
  t.c.advance(250);
  for (const percent of [100, 110, 125]) { wc.emit('zoom-changed', {}, 'in'); at(percent, 'zoom-changed alone'); }

  const b = card(t, 'b');
  assert.equal(wheel(b.webContents, { wheelTicksY: 1 }), true);
  assert.equal(zoomOf(t.states, 'b'), 110, "another card's wheel is its own");
});

test('only the platform zoom wheel over a card on screen zooms it', () => {
  for (const [platform, mod, other] of [['darwin', 'meta', 'control'], ['linux', 'control', 'meta']]) {
    const t = setup({ platform });
    const v = card(t, 'a');
    const wc = v.webContents;
    for (const held of [[], [other], [mod, other], [mod, 'shift'], [mod, 'alt']]) {
      assert.equal(wheel(wc, { wheelTicksY: 1 }, held), false, `${platform}: ${held}`);
    }
    assert.equal(input(wc, 'before-mouse-event', { type: 'mouseDown', modifiers: [mod] }), false);
    assert.deepEqual(t.take(), []);
    assert.equal(wheel(wc, { deltaY: 120 }, [mod]), true);
    assert.equal(zoomOf(t.take(), 'a'), 110, 'without tick counts the direction decides');

    const precise = (deltaY) => wheel(wc, { deltaY, hasPreciseScrollingDeltas: true }, [mod]);
    for (const part of [40, 40]) assert.equal(precise(part), true);
    assert.deepEqual(t.take(), [], 'part of a notch');
    precise(40);
    assert.equal(zoomOf(t.take(), 'a'), 125);
    precise(60);
    precise(-60);
    precise(60);
    assert.deepEqual(t.take(), [], 'turning round starts over');

    t.run('setVisible', { id: 'a', visible: false });
    assert.equal(wheel(wc, { wheelTicksY: 1 }, [mod]), false, 'hidden');
    wc.emit('zoom-changed', {}, 'in');
    t.run('setVisible', { id: 'a', visible: true });
    wc.emit('render-process-gone', {}, { reason: 'crashed' });
    t.take();
    assert.equal(wheel(wc, { wheelTicksY: 1 }, [mod]), false, 'crashed');
    wc.emit('zoom-changed', {}, 'in');
    t.run('setPageZoom', { id: 'a', zoomPercent: 200 });
    assert.deepEqual(t.take(), []);
  }
});

test('the dashboard zoom moves every live card at once and leaves page zoom and covers alone', () => {
  const t = setup({ contentOffset: () => ({ x: 0, y: 32 }) });
  const keyed = card(t, 'a');
  t.open('b');
  const plain = t.views[1];
  card(t, 'c', { visible: false });
  const hidden = t.views[2];
  t.run('setPageZoom', { id: 'a', zoomPercent: 150 });
  cover(t, 'a');
  traced(t);
  t.cards.setZoom(1.5);
  for (const v of t.views) assert.deepEqual(v.bounds, { x: 15, y: 62, width: 450, height: 300 });
  assertZoom(t, keyed, 'a', 150);
  assert.deepEqual([keyed.visible, plain.visible, hidden.visible], [true, true, false]);
  assert.deepEqual(traced(t), []);
  const moves = keyed.ops.length;
  t.cards.setZoom(1.5);
  assert.equal(keyed.ops.length, moves, 'an unchanged zoom moves nothing');
  t.run('setBounds', { id: 'a', bounds: t.bounds(20) });
  t.cards.setZoom(1);
  assert.deepEqual(keyed.bounds, { x: 20, y: 52, width: 300, height: 200 }, 'from the latest slot box');
});

// --- what a retired card keeps ------------------------------------------------

/** Opens card `id` at 150 %, then retires it by filling the pool. */
function retire(t, id) {
  card(t, id);
  t.run('setPageZoom', { id, zoomPercent: 150 });
  for (const filler of ['f1', 'f2', 'f3']) {
    t.run('close', { id: filler });
    card(t, filler);
  }
  assert.ok(!t.cards.ids().includes(id));
}

/** The zoom a card opens with under `cardKey`, told and applied before its first load. */
function reopened(t, cardKey, id = 'again') {
  const view = card(t, id, { cardKey });
  const percent = zoomOf(t.opened, id);
  const loadAt = view.ops.findIndex(([op]) => op === 'load');
  const applied = view.ops.slice(0, loadAt).findLast(([op]) => op === 'zoomLevel');
  assert.ok(Math.abs((applied ? applied[1] : 0) - level(percent)) < 1e-6);
  return percent;
}

test('a card the shell retired comes back at its zoom, under any id', () => {
  const t = setup();
  retire(t, 'a');
  assert.equal(reopened(t, 'key-other', 'x'), 100);
  assert.equal(reopened(t, 'key-a'), 150);

  const u = setup();
  card(u, 'a');
  u.run('setPageZoom', { id: 'a', zoomPercent: 67 });
  u.run('setVisible', { id: 'a', visible: false });
  lifetime(u, 'a');
  assert.deepEqual(u.take().at(-1), { id: 'a', event: 'closed', reason: 'idle' });
  assert.equal(reopened(u, 'key-a'), 67);
});

test('a card the user closed, live or already retired, keeps nothing', () => {
  const live = setup();
  card(live, 'a');
  live.run('setPageZoom', { id: 'a', zoomPercent: 150 });
  live.run('close', { id: 'a' });
  assert.equal(reopened(live, 'key-a'), 100);

  for (const [name, forget] of Object.entries({
    discard: (t) => t.run('discard', { cardKey: 'key-a' }),
    'a close that crossed the retirement': (t) => t.run('close', { id: 'a' }),
    closeAll: (t) => t.cards.closeAll(),
  })) {
    const t = setup();
    retire(t, 'a');
    forget(t);
    assert.equal(reopened(t, 'key-a'), 100, name);
  }

  const other = setup();
  retire(other, 'a');
  other.run('discard', { cardKey: 'key-b' });
  other.run('close', { id: 'b' });
  assert.equal(reopened(other, 'key-a'), 150, 'forgetting another card');
});

test('a failed reopen does not cost the kept zoom', () => {
  const t = setup();
  retire(t, 'a');
  t.env.failBuild = true;
  t.run('open', { id: 'again', url: 'https://example.com/', bounds: t.bounds(), cardKey: 'key-a' });
  assert.deepEqual(t.take().at(-1), { id: 'again', event: 'error', code: 'create_failed' });
  t.env.failBuild = false;
  assert.equal(reopened(t, 'key-a'), 150);
});

test('at most 16 retired cards are remembered, the least recently retired dropped', () => {
  const t = setup();
  // Three stay live, so 17 are retired in order.
  for (let i = 0; i < 20; i += 1) {
    card(t, `c${i}`);
    t.run('setPageZoom', { id: `c${i}`, zoomPercent: 150 });
  }
  assert.equal(reopened(t, 'key-c1', 'second'), 150);
  assert.equal(reopened(t, 'key-c0', 'first'), 100);
});

// --- the window camera ----------------------------------------------------------

test('the camera reads every shown card at once, in paint order, at its place in the dashboard', async () => {
  const t = setup({ contentOffset: () => ({ x: 0, y: 32 }) });
  t.dash.zoom = 1.25;
  const a = card(t, 'a', { bounds: { x: 8, y: 16, w: 300, h: 200 } });
  t.open('b');
  const b = t.views[1];
  const c = card(t, 'c');
  // Use and visibility change the pool's order, never what is painted on top.
  t.run('setVisible', { id: 'a', visible: false });
  t.run('setVisible', { id: 'a', visible: true });
  assert.deepEqual(t.cards.ids(), ['b', 'c', 'a']);
  const entries = t.cards.captureForCamera();
  assert.deepEqual([a, b, c].map((v) => v.webContents.captures.length), [1, 1, 1], 'before it returns');
  assert.deepEqual(entries[0].rect, { x: 10, y: 20, width: 375, height: 250 });
  const pixels = [a, b, c].map((v, i) => { const x = image(`v${i}`); v.webContents.captures[0].resolve(x); return x; });
  assert.deepEqual(await Promise.all(entries.map((e) => e.image)), pixels);
  assert.deepEqual(entries.map((e) => [e.fallback, e.current()]), [[null, true], [null, true], [null, true]]);

  await freeze(t, 'c', c, 'covered');
  t.run('setVisible', { id: 'b', visible: false });
  assert.equal(t.cards.captureForCamera().length, 1, 'a hidden or covered card has no view to read');
});

test('a camera still is in the slot before the view hides and stays until the view is back', async () => {
  const t = setup();
  const v = card(t, 'a');
  const [entry] = t.cards.captureForCamera();
  await read(v, 'camera');
  entry.publish(await entry.image);
  assert.equal(t.cards.suppressForCamera(true), true);
  const [snapshot] = t.take();
  assert.equal(snapshot.dataUrl, jpegUrl('camera'));
  t.c.advance(COVER_TIMEOUT * 2);
  assert.deepEqual(traced(t), ['a:snapshot', 'v0 hide']);
  cover(t, 'a');
  t.cards.suppressForCamera(false);
  assert.deepEqual(traced(t), [], 'a cover that came meanwhile keeps the still');
  cover(t, 'a', false);
  assert.deepEqual(traced(t), ['a:reveal', 'v0 show', 'a:shown']);

  const [abandoned] = t.cards.captureForCamera();
  abandoned.publish(image('unused'));
  traced(t);
  t.cards.suppressForCamera(false);
  assert.deepEqual(traced(t), ['a:reveal', 'a:shown'], 'a review that never hid the view clears the slot');
});

test('a failed camera read falls back to the last still of the same page, and to nothing else', async () => {
  const t = setup();
  const v = card(t, 'a');
  const [bare] = t.cards.captureForCamera();
  v.webContents.captures.at(-1).reject(new Error('no surface'));
  assert.equal(await bare.image, null, 'a failed read never rejects');
  bare.publish(null);
  assert.deepEqual(traced(t), [], 'nothing to put in the slot');

  const gen = await freeze(t, 'a', v, 'kept');
  cover(t, 'a', false);
  t.take();
  const [entry] = t.cards.captureForCamera();
  assert.deepEqual(entry.fallback, Buffer.from('kept'));
  entry.publish(null);
  const [again] = t.take();
  assert.equal(again.dataUrl, jpegUrl('kept'));
  assert.ok(again.gen > gen);
  entry.publish(image('fresh'));
  assert.equal(t.take()[0].dataUrl, jpegUrl('fresh'));
  assert.deepEqual(t.cards.captureForCamera()[0].fallback, Buffer.from('fresh'));

  mainNavigation(v.webContents);
  assert.equal(entry.current(), false);
  t.take();
  entry.publish(image('old page'));
  entry.publish(null);
  assert.deepEqual(t.take(), []);
  const [between] = t.cards.captureForCamera();
  assert.deepEqual([between.fallback, between.current()], [null, true]);
  v.webContents.emit('did-navigate', {}, 'https://example.org/');
  assert.equal(between.current(), false, 'read before the new page was committed');

  const [last] = t.cards.captureForCamera();
  v.webContents.emit('render-process-gone', {}, { reason: 'crashed' });
  assert.equal(last.current(), false);
  const reads = v.webContents.captures.length;
  const [crashed] = t.cards.captureForCamera();
  assert.deepEqual([await crashed.image, crashed.fallback], [null, null]);
  assert.equal(v.webContents.captures.length, reads, 'a lost renderer is not read');
});

test('the camera and a waiting cover share one generation', async () => {
  const t = setup();
  const v = card(t, 'a');
  cover(t, 'a');
  await read(v, 'cover');
  const own = t.take()[0].gen;
  const [entry] = t.cards.captureForCamera();
  entry.publish(image('camera'));
  const { gen } = t.take()[0];
  ack(t, 'a', own);
  assert.equal(v.visible, true, 'the slot moved on from that still');
  ack(t, 'a', gen);
  assert.equal(v.visible, false);

  const u = setup();
  const w = card(u, 'a');
  cover(u, 'a');
  const [seen] = u.cards.captureForCamera();
  seen.publish(image('camera'));
  u.cards.suppressForCamera(true);
  await read(w, 'cover', 0);
  assert.deepEqual(u.take().map((s) => s.dataUrl), [jpegUrl('camera')], 'the older read does not replace it');

  const x = setup();
  const y = card(x, 'a');
  cover(x, 'a');
  x.cards.suppressForCamera(true);
  await read(y, 'cover');
  x.cards.suppressForCamera(false);
  assert.deepEqual(traced(x), ['v0 hide', 'a:snapshot'], 'without a camera still the running read fills the slot');
});

// --- the rest of the protocol -----------------------------------------------------

test('stop halts the load of a live keyed card', () => {
  const t = setup();
  const v = card(t, 'a');
  const stops = () => v.ops.filter(([op]) => op === 'stop').length;
  t.run('stop', { id: 'a' });
  assert.equal(stops(), 1);
  t.run('stop', { id: 'nobody' });
  v.webContents.emit('render-process-gone', {}, { reason: 'crashed' });
  t.run('stop', { id: 'a' });
  assert.equal(stops(), 1);
});

test('a card opened without a key behaves the same whether or not browser.v2 input reaches it', async () => {
  const story = async (v2) => {
    const t = setup({ platform: 'linux' });
    t.open('a');
    const v = t.views[0];
    const wc = v.webContents;
    wc.focused = true;
    const extra = async () => {
      if (!v2) return;
      cover(t, 'a');
      ack(t, 'a', 1);
      t.c.advance(COVER_TIMEOUT);
      t.run('setPageZoom', { id: 'a', zoomPercent: 150 });
      t.run('resetPageZoom', { id: 'a' });
      t.run('stop', { id: 'a' });
      t.run('discard', { cardKey: 'key-a' });
      assert.equal(press(wc, '=', { control: true }), false, 'the menu keeps its zoom keys');
      assert.equal(wheel(wc, { wheelTicksY: 1 }), false);
      wc.emit('zoom-changed', {}, 'in');
      for (const entry of t.cards.captureForCamera()) entry.publish(image('camera'));
      await settle();
    };
    await extra();
    t.run('navigate', { id: 'a', url: 'https://example.org/' });
    mainNavigation(wc);
    wc.emit('did-navigate', {}, 'https://example.org/');
    await extra();
    t.cards.suppressForCamera(true);
    await extra();
    t.cards.suppressForCamera(false);
    t.run('setVisible', { id: 'a', visible: false });
    t.run('setVisible', { id: 'a', visible: true });
    // The view was built without a key, so a later open cannot give it one.
    t.run('open', { id: 'a', url: 'https://example.net/', bounds: t.bounds(), visible: true, ...(v2 ? { cardKey: 'key-a', covered: true } : {}) });
    await extra();
    wc.emit('render-process-gone', {}, { reason: 'crashed' });
    t.run('close', { id: 'a' });
    return { states: t.states, ops: v.ops, trace: t.trace, focus: t.dash.focusCalls };
  };
  const plain = await story(false);
  assert.deepEqual(await story(true), plain);
  assert.deepEqual([...new Set(plain.states.map((s) => s.event))], ['state', 'error', 'closed']);
  assert.ok(plain.states.every((s) => !('zoomPercent' in s) && !('gen' in s)));
});
