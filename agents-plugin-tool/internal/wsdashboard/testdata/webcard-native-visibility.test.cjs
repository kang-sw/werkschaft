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

test('a pinned card\'s child is placed on gallery activation while the docked page shows', () => {
  const f = frame(), t = layout(f), c = f.WN.attach(t.pinnedSlot, () => {});
  f.attrs.add('data-gal-away');
  t.board.inert = true;
  c.start('https://example.com/');
  f.frames();
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }], 'opened at its box');
  f.calls.length = 0;
  t.page.inert = true;
  f.mutate(t.page, 'inert');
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

test('ws-page-visibility and visibilitychange place the children again without leaving work queued', () => {
  let visible = false;
  const f = frame({ topVisible: () => visible }), slot = el(), c = f.WN.attach(slot, () => {});
  f.ctx.document.hidden = true;
  c.start('https://example.com/');
  assert.deepEqual(f.calls, [], 'a hidden window opens no child');
  visible = true;
  f.fireDoc('ws-page-visibility');
  assert.equal(f.pending(), 1);
  f.frames();
  assert.equal(f.calls.length, 1, 'recovered in one frame');
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }]);
  const id = f.calls[0][1];
  f.calls.length = 0;
  visible = false;
  f.fireDoc('visibilitychange');
  assert.deepEqual(f.calls, [['place', id, null]], 'a real hide takes it away at once');
  assert.equal(f.pending(), 0, 'no work pending after hiding');
  f.WN.revive();
  assert.equal(f.pending(), 0, 'a hidden revive leaves no work');
  f.calls.length = 0;
  visible = true;
  f.WN.revive();
  f.frames();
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
  r.frames();
  const gid = r.calls[0][1];
  assert.deepEqual(r.calls[0].slice(3), [{ x: 210, y: 120, w: 300, h: 200 }, true], 'stuck hidden, wsTopVisible true: made shown');
  r.calls.length = 0;
  visible = false;
  r.fireDoc('visibilitychange');
  assert.deepEqual(r.calls, [['visible', gid, false]], 'a hide reaches every child at once');
  r.calls.length = 0;
  visible = true;
  r.fireDoc('ws-page-visibility');
  r.frames();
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
  // Through the observer: the sheet hides an open child, its closing places it again.
  const c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  f.attrs.add('data-board-max');
  f.mutate(undefined, 'data-board-max');
  f.frames();
  assert.deepEqual(f.calls, [['place', id, null]]);
  f.attrs.delete('data-board-max');
  f.mutate(undefined, 'data-board-max');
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
  f.mutate(slot, 'style');
  f.frames();
  assert.deepEqual(f.calls, [['place', id, null]]);
});

// Both documents run the same geometry adapter with independent schedulers.
function active(side) {
  const top = side === 'top';
  const h = top ? relay({ v2: true }) : frame({ v2: true });
  const parent = el(), win = top && h.shell(0, 0), anchor = top ? win.frameElement : el();
  parent.appendChild(anchor);
  if (top) h.host.open(win, 'c1', 'https://example.com/', BOX, () => {}, 'key', false);
  else h.WN.attach(anchor, () => {}).start('https://example.com/');
  h.frames();
  const id = h.calls[0][1];
  h.calls.length = 0;
  function move(x) {
    anchor.box.left = x;
    if (!top) anchor.box.right = x + 100;
  }
  function moved(x) {
    assert.equal(h.pending(), 1, 'one coalesced job');
    assert.equal(h.calls.length, 0, 'no synchronous geometry');
    h.frames();
    assert.equal(h.calls.length, 1);
    assert.equal(h.calls[0][0], top ? 'bounds' : 'place');
    assert.equal(h.calls[0][2].x, x + (top ? BOX.x : 0));
    h.calls.length = 0;
  }
  function cover(value) {
    h.frames();
    assert.deepEqual(h.calls, top ? [['cover', id, value]] :
      [['place', id, { x: 0, y: 0, w: 100, h: 50 }, value]]);
    h.calls.length = 0;
    assert.equal(h.pending(), 0);
  }
  return { ...h, parent, anchor, win, id, move, moved, cover };
}

for (const side of ['top', 'owner']) {
  for (const [trigger, fire] of [
    ['window resize', h => h.fireWindow('resize')],
    ['document scroll', h => h.fireDoc('scroll')],
    ['container scroll', h => h.fireDoc('scroll', h.parent)],
    ['container reflow', h => h.resize(h.parent)],
    [side === 'top' ? 'iframe resize' : 'slot resize', h => h.resize(h.anchor)],
    ['ancestor transform', h => h.mutate(h.parent, 'style')],
    ['rail collapse', h => h.mutate(undefined, 'data-rail-collapsed')],
  ]) {
    test(side + ' ' + trigger + ' places once and settles', () => {
      const h = active(side);
      h.move(29);
      fire(h); fire(h);
      h.moved(29);
      assert.equal(h.pending(), 0);
    });
  }

  test(side + ' position-only transition tracks motion and stops on cancellation or completion', () => {
    const h = active(side);
    let running = false;
    h.parent.getAnimations = () => running ? [{ transitionProperty: 'translate', playState: 'running' }] : [];
    for (const end of ['transitioncancel', 'transitionend']) {
      running = true;
      h.move(16); h.fireDoc('transitionstart', h.parent);
      h.moved(16);
      h.move(32); h.moved(32);
      running = false;
      h.move(48); h.fireDoc(end, h.parent);
      h.moved(48);
      assert.equal(h.pending(), 0);
    }
  });

  test(side + ' overlay insertion and removal change cover even without a resize', () => {
    const h = active(side), pop = el({ className: 'rpop' });
    h.change(pop, true); h.cover(true);
    h.change(pop, false); h.cover(false);
  });

  test(side + ' overlay class addition and removal invalidate membership', () => {
    const h = active(side), pop = el();
    h.layers.push(pop);
    pop.className = 'lmenu'; h.mutate(pop); h.cover(true);
    pop.className = ''; h.mutate(pop); h.cover(false);
  });

  test(side + ' overlay style changes move a popover on and off the slot', () => {
    const h = active(side), pop = el({ className: 'xpeek' });
    h.change(pop, true); h.cover(true);
    pop.style.opacity = '0'; h.mutate(pop, 'style'); h.cover(false);
    pop.style.opacity = '1'; h.mutate(pop, 'style'); h.cover(true);
  });

  test(side + ' a modal backdrop covers even when the dialog panel misses the card', () => {
    const h = active(side);
    const dialog = el({ tagName: 'DIALOG', modal: true, attrs: { open: '' },
      box: { left: 600, top: 500, right: 710, bottom: 550 } });
    h.change(dialog, true); h.cover(true);
    dialog.modal = false; h.mutate(dialog, 'open'); h.cover(false);
  });

  test(side + ' unrelated churn and static cards do no placement work', () => {
    const h = active(side), other = el();
    h.mutate(other, 'style'); h.mutate(other); h.fireDoc('scroll', other);
    h.fireDoc('transitionstart', other);
    assert.equal(h.pending(), 0);
    h.frames();
    assert.deepEqual(h.calls, []);
    assert.equal(h.ctx.wsLayoutScheduler.residency().keys, 0);
  });

  test(side + ' hide cancels motion and observers, reveal remeasures, unload tears down', () => {
    const h = active(side);
    h.move(10); h.fireWindow('resize');
    h.ctx.document.hidden = true;
    h.fireDoc('visibilitychange');
    assert.equal(h.pending(), 0);
    assert.equal(h.observers.some(o => o.live), false);
    assert.equal(h.ctx.wsDashboardScroll.size, 0);
    assert.deepEqual(h.calls, side === 'top' ? [['visible', h.id, false]] : [['place', h.id, null, false]]);
    h.calls.length = 0;
    h.fireWindow('resize'); h.fireDoc('scroll'); h.mutate(h.parent);
    assert.equal(h.pending(), 0);
    h.ctx.document.hidden = false;
    h.fireDoc('ws-page-visibility'); h.frames();
    assert.equal(h.calls[0][2].x, side === 'top' ? 20 : 10);
    h.fireWindow('resize');
    h.fireWindow('pagehide');
    assert.equal(h.pending(), 0);
    assert.equal(h.observers.some(o => o.live), false);
    assert.equal(h.ctx.wsDashboardScroll.size, 0);
    assert.equal(h.calls.at(-1)[0], side === 'top' ? 'close' : 'release');
  });
}

test('rail open and close cover only while its transitioning scrim is visible', () => {
  const h = active('top'), scrim = el({ className: 'rscrim', style: { opacity: '0' } });
  h.classes.add('rail-open');
  h.change(scrim, true);
  h.mutate(); h.frames();
  assert.deepEqual(h.calls, []);
  scrim.style.opacity = '1';
  h.fireDoc('transitionend', scrim); h.cover(true);
  h.classes.delete('rail-open');
  h.mutate(); h.frames();
  assert.deepEqual(h.calls, []);
  scrim.style.opacity = '0';
  h.fireDoc('transitionend', scrim); h.cover(false);
});

test('a reused window cannot receive late state for a previous document', () => {
  const h = active('top'), events = [];
  h.host.release(h.win);
  h.host.open(h.win, 'c1', 'https://example.com/', BOX, ev => events.push(ev), 'new-key', false);
  h.frames();
  assert.notEqual(h.calls.at(-1)[1], h.id);
  h.emit({ id: h.id, event: 'closed', reason: 'idle' });
  assert.deepEqual(events, []);
  assert.equal(h.host.count(), 1);
});

test('only a declared v2 bridge with a key receives cover, separately from true hiding', () => {
  for (const [v2, key] of [[false, 'key'], [true, undefined], [true, 'key']]) {
    const r = relay({ v2 }), win = r.shell();
    r.attrs.add('data-fdim'); r.attrs.add('data-fpopover');
    r.host.open(win, 'c1', 'https://example.org/', BOX, () => {}, key, true);
    r.frames();
    if (!v2 || !key) {
      assert.deepEqual(r.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false]);
      continue;
    }
    const id = r.calls[0][1];
    assert.deepEqual(r.calls[0].slice(3), [{ x: 210, y: 120, w: 300, h: 200 }, true, key, true]);
    r.calls.length = 0;
    r.host.place(win, 'c1', BOX, false); r.frames();
    r.host.place(win, 'c1', BOX, false); r.frames();
    r.host.frameShown(win, false);
    assert.deepEqual(r.calls, [['cover', id, false], ['visible', id, false]]);
  }
});

test('an opaque key survives idle reopen but belongs to only one slot controller', () => {
  const f = frame({ v2: true }), slot = el(), c = f.WN.attach(slot, () => {});
  f.attrs.add('data-lifted');
  c.start('https://example.com/'); f.frames();
  const [, id, , , key, covered] = f.calls[0];
  assert.match(key, /^[a-zA-Z0-9_-]{1,64}$/);
  assert.equal(covered, false);
  f.host.cb({ id, event: 'closed', reason: 'idle' }); f.frames();
  assert.notEqual(f.calls[1][1], id);
  assert.equal(f.calls[1][4], key);
  c.close();
  f.WN.attach(slot, () => {}).start('https://example.com/'); f.frames();
  assert.notEqual(f.calls.at(-1)[4], key);
});

test('the sheet remains live above its scrim while the underlying card is covered', () => {
  const f = frame({ v2: true }), card = el({ attrs: { 'data-max': '' } });
  f.attrs.add('data-board-max');
  f.layers.push(el({ className: 'bc-scrim' }));
  for (const slot of [card.appendChild(el()), el()]) f.WN.attach(slot, () => {}).start('https://example.com/');
  f.frames();
  assert.deepEqual(f.calls.map(call => call[5]), [false, true]);
  f.change(el({ className: 'gwin-back' }), true);
  f.frames();
  assert.deepEqual(f.calls.slice(2).map(call => call[3]), [true, true]);
});
