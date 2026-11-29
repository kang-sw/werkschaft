// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/webcard-native-visibility.test.cjs
// The web card's isolated browser against the page's layout and visibility:
// a docked (pinned) card in the narrow gallery, the window's corrected
// visibility after a macOS Space switch (wsTopVisible) and its recovery
// events, a maximized card's sheet, another card's sheet, and the file preview.
const test = require('node:test');
const assert = require('node:assert/strict');
const { plain, el, relay, frame, BOX } = require('./webcard-native-harness.cjs');

// The narrow layout's tree: the Main Board (board, inert while a docked page
// shows over it) and the gallery (.bgal) beside it, each page of which is
// inert while another one shows.
function layout(f) {
  const board = el({ className: 'r-board' }), gallery = el({ className: 'bgal' }), page = el({ className: 'gal-page' });
  const boardSlot = el(), pinnedSlot = el();
  page.parentElement = gallery;
  boardSlot.parentElement = board;
  pinnedSlot.parentElement = page;
  const shows = slot => f.WN.measure(slot) !== null;
  return { board, gallery, page, boardSlot, pinnedSlot, shows };
}

test('a pinned card in the narrow layout shows while its docked page is open over the Main Board', () => {
  const f = frame(), t = layout(f);
  // cards-gallery.js away(true): data-gal-away on the root, the board inert.
  f.attrs.add('data-gal-away');
  t.board.inert = true;
  assert.equal(t.shows(t.pinnedSlot), true, 'the docked page is what the user sees');
  assert.equal(t.shows(t.boardSlot), false, 'the inert Main Board covers its own cards');
  // Back on the Main Board: the root attribute goes and the pinned page turns inert.
  f.attrs.delete('data-gal-away');
  t.board.inert = false;
  t.page.inert = true;
  assert.equal(t.shows(t.pinnedSlot), false, 'an inert pinned page hides its card');
  assert.equal(t.shows(t.boardSlot), true, 'the Main Board card shows again');
});

test('a pinned card\'s child is placed through the loop while the docked page shows', () => {
  const f = frame(), t = layout(f), c = f.WN.attach(t.pinnedSlot, () => {});
  f.attrs.add('data-gal-away');
  t.board.inert = true;
  c.start('https://example.com/');
  f.frames();
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }], 'opened at its box');
  f.calls.length = 0;
  t.page.inert = true;
  f.frames();
  assert.deepEqual(f.calls.map(x => [x[0], x[2]]), [['place', null]], 'its page turned inert: hidden');
});

test('the card frame reads the top page\'s corrected visibility, not a stale document.hidden', () => {
  let visible = true;
  const f = frame({ topVisible: () => visible }), slot = el();
  f.ctx.document.hidden = true; // WKWebView left it behind after a Space switch
  assert.deepEqual(plain(f.WN.measure(slot)), { x: 0, y: 0, w: 100, h: 50 }, 'stuck hidden, the top says visible: shown');
  visible = false;
  assert.equal(f.WN.measure(slot), null, 'a truly hidden window hides it');
  f.ctx.document.hidden = false;
  assert.equal(f.WN.measure(slot), null, 'the top\'s word wins either way');
  // Without the helper (an older top page, a unit test) the document's own state holds.
  const g = frame();
  g.ctx.document.hidden = true;
  assert.equal(g.WN.measure(slot), null);
  g.ctx.document.hidden = false;
  assert.notEqual(g.WN.measure(slot), null);
  // A top that throws (cross-origin) falls back too.
  const h = frame({ topVisible: () => { throw new Error('cross-origin'); } });
  assert.notEqual(h.WN.measure(slot), null);
});

test('ws-page-visibility and visibilitychange place the children again and restart the loop', () => {
  let visible = false;
  const f = frame({ topVisible: () => visible }), slot = el(), c = f.WN.attach(slot, () => {});
  f.ctx.document.hidden = true;
  c.start('https://example.com/');
  assert.deepEqual(f.calls, [], 'a hidden window opens no child');
  visible = true;
  f.fireDoc('ws-page-visibility');
  assert.equal(f.calls.length, 1, 'recovered without waiting for a frame');
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }]);
  const id = f.calls[0][1];
  f.calls.length = 0;
  visible = false;
  f.fireDoc('visibilitychange');
  assert.deepEqual(f.calls, [['place', id, null]], 'a real hide takes it away at once');
  // The loop's frame WKWebView held back is replaced, never doubled.
  assert.equal(f.pending(), 1, 'one loop frame pending');
  f.WN.revive();
  assert.equal(f.pending(), 1, 'revive restarts the loop instead of adding a second');
  f.calls.length = 0;
  visible = true;
  f.WN.revive();
  assert.deepEqual(f.calls, [['place', id, { x: 0, y: 0, w: 100, h: 50 }]], 'the native nudge path shows it again');
  // The listeners go with the last child.
  c.close();
  assert.deepEqual(['visibilitychange', 'ws-page-visibility'].map(t => (f.docListeners[t] || []).length), [0, 0]);
});

test('the relay reads wsTopVisible and re-applies on visibility events, the native nudge included', () => {
  let visible = true;
  const r = relay({ topVisible: () => visible }), win = r.shell();
  r.ctx.document.hidden = true; // stale after a Space switch
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  const gid = r.calls[0][1];
  assert.deepEqual(r.calls[0].slice(3), [{ x: 210, y: 120, w: 300, h: 200 }, true], 'stuck hidden, wsTopVisible true: made shown');
  r.calls.length = 0;
  visible = false;
  r.fireDoc('visibilitychange');
  assert.deepEqual(r.calls, [['visible', gid, false]], 'a hide reaches every child at once');
  r.calls.length = 0;
  visible = true;
  r.fireDoc('ws-page-visibility');
  assert.deepEqual(r.calls, [['bounds', gid, { x: 210, y: 120, w: 300, h: 200 }], ['visible', gid, true]], 'and the recovery');
  r.calls.length = 0;
  visible = false;
  r.host.revive();
  assert.deepEqual(r.calls, [['visible', gid, false]], 'revive (the nudge hook) applies the same rule');
  r.host.close(win, 'c1');
  assert.deepEqual(['visibilitychange', 'ws-page-visibility'].map(t => (r.docListeners[t] || []).length), [0, 0], 'unwatched with the last child');
  // Without wsTopVisible the document's own state holds.
  const q = relay(), w2 = q.shell();
  q.ctx.document.hidden = true;
  q.host.open(w2, 'c1', 'https://example.com/', BOX, () => {});
  assert.deepEqual(q.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false]);
});

// A web card's sheet (cards-sheet.js maximize): .bcard[data-max], fixed over
// the page above body > .bc-scrim, with data-board-max on the root.
function sheet(f) {
  const viewport = el({ style: { overflowX: 'hidden', overflowY: 'hidden' }, box: { left: 600, top: 0, right: 1000, bottom: 800 } });
  const card = el({ style: { overflowX: 'hidden', overflowY: 'hidden' }, box: { left: 16, top: 52, right: 984, bottom: 788 } });
  const slot = el({ box: { left: 20, top: 90, right: 980, bottom: 780 } });
  card.parentElement = viewport;
  slot.parentElement = card;
  return { viewport, card, slot };
}

test('a maximized card is not cut to the gallery or board column that holds it', () => {
  const f = frame(), s = sheet(f);
  assert.deepEqual(plain(f.WN.measure(s.slot)), { x: 600, y: 90, w: 380, h: 690 }, 'in place: cut to the gallery viewport');
  s.card.setAttribute('data-max', '');
  f.attrs.add('data-board-max');
  f.setScrim(el());
  assert.deepEqual(plain(f.WN.measure(s.slot)), { x: 20, y: 90, w: 960, h: 690 }, 'maximized: its own box, the whole sheet');
  s.slot.box = { left: 0, top: 40, right: 1200, bottom: 900 };
  assert.deepEqual(plain(f.WN.measure(s.slot)), { x: 16, y: 52, w: 968, h: 736 }, 'still cut to the sheet itself and the viewport');
});

test('another card\'s sheet hides the child, and its closing shows it again', () => {
  const f = frame(), slot = el(), other = el();
  assert.notEqual(f.WN.measure(slot), null);
  other.setAttribute('data-max', '');
  f.attrs.add('data-board-max');
  f.setScrim(el());
  assert.equal(f.WN.measure(slot), null, 'a sheet over the page');
  f.attrs.delete('data-board-max');
  assert.equal(f.WN.measure(slot), null, 'the scrim alone says a sheet is up');
  f.setScrim(null);
  f.attrs.add('data-board-max');
  assert.equal(f.WN.measure(slot), null, 'the root attribute alone too');
  f.attrs.delete('data-board-max');
  assert.notEqual(f.WN.measure(slot), null, 'closed: shown');
  // Through the loop: the sheet hides an open child, its closing places it again.
  const c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  f.attrs.add('data-board-max');
  f.frames();
  assert.deepEqual(f.calls, [['place', id, null]]);
  f.attrs.delete('data-board-max');
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, [['place', id, { x: 0, y: 0, w: 100, h: 50 }]]);
});

test('the file preview (visibility: hidden on the board and the gallery) hides the child', () => {
  const f = frame(), slot = el();
  for (const visibility of ['hidden', 'collapse']) {
    slot.style = { visibility };
    assert.equal(f.WN.measure(slot), null, visibility);
  }
  slot.style = { visibility: 'visible' };
  assert.notEqual(f.WN.measure(slot), null, 'the preview closed');
  const c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  slot.style = { visibility: 'hidden' };
  f.frames();
  assert.deepEqual(f.calls, [['place', id, null]]);
});
