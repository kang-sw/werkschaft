// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/webcard-native-visibility.test.cjs
// The web card's isolated browser against the page's layout and visibility:
// a docked (pinned) card in the narrow gallery, the window's corrected
// visibility after a macOS Space switch (wsTopVisible) and its recovery
// events, a maximized card's sheet, another card's sheet, and the file preview.
const test = require('node:test');
const assert = require('node:assert/strict');
const { plain, el, relay, frame, connected, jpeg, decoded, BOX } = require('./webcard-native-harness.cjs');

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
  function cover(value, pending = 0) {
    h.frames();
    assert.deepEqual(h.calls, top ? [['cover', id, value]] :
      [['place', id, { x: 0, y: 0, w: 100, h: 50 }, value]]);
    h.calls.length = 0;
    assert.equal(h.pending(), pending);
  }
  return { ...h, parent, anchor, win, id, move, moved, cover };
}

function keyframes(animationName, endTime) {
  return { animationName, playState: 'running', effect: { getComputedTiming: () => ({ endTime }) } };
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

  test(side + ' a transparent xpeek rises over the card before animationend', () => {
    const h = active(side), rise = keyframes('ibadge-rise', 140);
    const edge = side === 'top' ? BOX.y + BOX.h : 50;
    const pop = el({ className: 'xpeek', style: { opacity: '0' }, getAnimations: () => [rise],
      box: { left: 20, right: 120, top: edge + 5, bottom: edge + 55 } });
    h.change(pop, true);
    h.frames();
    assert.equal(h.calls.some(call => call.at(-1) === true), false);
    h.calls.length = 0;
    assert.equal(h.pending(), 1, 'already running when the overlay was attached');
    pop.style.opacity = '0.5';
    pop.box.top -= 10;
    pop.box.bottom -= 10;
    h.cover(true, 1);
    rise.playState = 'finished';
    pop.style.opacity = '1';
    h.fireDoc('animationend', pop);
    h.frames();
    assert.equal(h.pending(), 0);
    assert.equal(h.calls.some(call => call.at(-1) === false), false, 'still covered at rest');
  });

  test(side + ' ancestor keyframes track position through pause and cancellation', () => {
    const h = active(side), slide = keyframes('slide', 200);
    h.parent.getAnimations = () => [slide];
    h.move(16); h.fireDoc('animationstart', h.parent);
    h.moved(16);
    h.move(32); h.moved(32);
    slide.playState = 'paused';
    h.move(48); h.moved(48);
    assert.equal(h.pending(), 0, 'paused without an end event');
    slide.playState = 'idle';
    h.move(0); h.fireDoc('animationcancel', h.parent);
    h.moved(0);
    assert.equal(h.pending(), 0);
  });

  test(side + ' an infinite spinner cannot keep geometry running', () => {
    const h = active(side), spin = keyframes('ws-step-rot', Infinity);
    h.anchor.getAnimations = () => [spin];
    h.fireDoc('animationstart', h.anchor);
    h.frames();
    assert.equal(h.pending(), 0);
    assert.equal((h.docListeners.animationiteration || []).length, 0);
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

  test(side + ' a popover toggled in place changes cover without a DOM change', () => {
    const h = active(side), pop = el({ attrs: { popover: '' }, rects: [] });
    h.change(pop, true); h.frames();
    // The relay drops a place that changes nothing, the owner leaves that to it.
    assert.equal(h.calls.some(call => call.at(-1) === true), false, 'a closed popover covers nothing');
    h.calls.length = 0;
    pop.rects = [1]; h.fireDoc('toggle', pop); h.cover(true);
    pop.rects = []; h.fireDoc('toggle', pop); h.cover(false);
  });

  test(side + ' unrelated churn and static cards do no placement work', () => {
    const h = active(side), other = el();
    h.mutate(other, 'style'); h.mutate(other); h.fireDoc('scroll', other);
    h.fireDoc('transitionstart', other);
    for (const event of ['animationstart', 'animationend', 'animationcancel']) h.fireDoc(event, other);
    assert.equal(h.pending(), 0);
    h.frames();
    assert.deepEqual(h.calls, []);
    assert.equal(h.ctx.wsLayoutScheduler.residency().keys, 0);
  });

  test(side + ' hide cancels motion and observers, reveal remeasures, unload tears down', () => {
    const h = active(side);
    const events = ['animationstart', 'animationend', 'animationcancel'];
    assert.deepEqual(events.map(event => h.docListeners[event].length), [1, 1, 1]);
    h.move(10); h.fireDoc('animationstart', h.parent);
    h.ctx.document.hidden = true;
    h.fireDoc('visibilitychange');
    assert.equal(h.pending(), 0);
    assert.equal(h.observers.some(o => o.live), false);
    assert.equal(h.ctx.wsDashboardScroll.size, 0);
    assert.deepEqual(h.calls, side === 'top' ? [['visible', h.id, false]] : [['place', h.id, null, false]]);
    h.calls.length = 0;
    assert.deepEqual(events.map(event => h.docListeners[event].length), [0, 0, 0]);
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

// The card stands at 100..500 x 50..250 in its frame, and at 300..700 x 150..350 in the top page.
const OVER = { left: 480, top: 230, right: 600, bottom: 400 }, FAR = { left: 900, top: 700, right: 950, bottom: 750 };
for (const [name, side, over, covered] of [
  ['a menu of the frame over a corner', 'owner', { attrs: { role: 'menu' }, box: OVER }, true],
  ['a menu of the frame that only touches', 'owner', { attrs: { role: 'menu' }, box: { ...OVER, left: 500 } }, false],
  ['a popover of the frame elsewhere', 'owner', { className: 'rpop', box: FAR }, false],
  ['a transparent popover', 'owner', { className: 'rpop', box: OVER, style: { opacity: '0' } }, false],
  ['a dim of the frame, wherever its box is', 'owner', { className: 'gwin-back', box: FAR }, true],
  ['a modal of the frame beside the card', 'owner', { attrs: { 'aria-modal': 'true' }, box: FAR }, true],
  ['a popover of the top page over a corner', 'top', { className: 'rpop', box: { left: 690, top: 340, right: 800, bottom: 400 } }, true],
  ['a popover over the card\'s numbers in the wrong viewport', 'top', { className: 'rpop', box: { left: 110, top: 60, right: 290, bottom: 140 } }, false],
  ['a toast of the top page over the card', 'top', { parentElement: el({ className: 'wstoasts' }), box: { left: 310, top: 160, right: 400, bottom: 200 } }, true],
  ['a toast of the top page elsewhere', 'top', { parentElement: el({ className: 'wstoasts' }), box: FAR }, false],
  ['a dim of the top page', 'top', { className: 'tk-iwin-back', box: FAR }, true],
  ['an alert of the top page', 'top', { attrs: { role: 'alertdialog' }, box: FAR }, true],
]) {
  test(name + (covered ? ' covers it' : ' leaves it live') + ', and never hides it', () => {
    const h = connected(), c = h.view(), tools = side === 'top' ? h.page : h, layer = el(over);
    h.page.calls.length = 0;
    tools.change(layer, true);
    h.settle();
    assert.deepEqual(h.page.calls, covered ? [['cover', c.gid, true]] : []);
    h.page.calls.length = 0;
    tools.change(layer, false);
    h.settle();
    assert.deepEqual(h.page.calls, covered ? [['cover', c.gid, false]] : []);
  });
}

test('a popover covers only the card under it, a modal every card', () => {
  const h = connected(), a = h.view(), b = h.view({ box: { left: 100, top: 300, right: 500, bottom: 500 } });
  const covers = () => h.page.calls.splice(0).map(([op, id, value]) => [op, id === a.gid ? 'a' : id === b.gid && 'b', value]);
  covers();
  h.change(el({ className: 'xpeek', box: { left: 200, top: 260, right: 300, bottom: 320 } }), true);
  h.settle();
  assert.deepEqual(covers(), [['cover', 'b', true]]);
  h.page.change(el({ tagName: 'DIALOG', modal: true, attrs: { open: '' }, box: FAR }), true);
  h.settle();
  assert.deepEqual(covers(), [['cover', 'a', true]], 'the other one is covered already');
});

test('a maximized card is covered by what stands above its sheet, not by what lies below', () => {
  const h = connected(), panel = el({ className: 'bc-in', style: { zIndex: '70' } });
  h.ctx.document.body.appendChild(el({ attrs: { 'data-max': '' } })).appendChild(panel);
  h.attrs.add('data-board-max');
  const c = h.view({ parent: panel });
  assert.equal(h.lastOpen()[6], false);
  h.page.calls.length = 0;
  for (const [name, layer, covered] of [
    ['its own scrim', { className: 'bc-scrim' }, false],
    ['a popover of the page below', { className: 'rpop', box: OVER, style: { zIndex: '60' } }, false],
    ['the same one in the top layer', { className: 'rpop', box: OVER, style: { zIndex: '60' }, popoverOpen: true }, true],
    ['a float above the sheet', { className: 'rpop', box: OVER, style: { zIndex: '80' } }, true],
    ['its own menu', { attrs: { role: 'menu' }, box: OVER, style: { zIndex: '1' }, parentElement: panel }, true],
    ['another scrim', { className: 'gwin-back', box: FAR }, true],
  ]) {
    const over = el(layer);
    for (const on of [true, false]) {
      h.change(over, on);
      h.settle();
      assert.deepEqual(h.page.calls.splice(0), covered ? [['cover', c.gid, on]] : [], name);
    }
  }
});

// Where a still lies in its slot, in percent of the slot.
const inset = img => Object.fromEntries(img.style.cssText.split(';').map(rule => {
  const [name, value] = rule.split(':');
  assert.match(value, /%$/);
  return [name, Math.round(parseFloat(value) * 100) / 100];
}));

test('a still fills just the part of the slot the native view had, through both clips and a scaled frame', async () => {
  const h = connected(), pane = el({ style: { overflowX: 'hidden', overflowY: 'hidden' }, box: { left: 0, top: 0, right: 400, bottom: 600 } });
  h.ctx.document.body.appendChild(pane);
  h.frameElement.box = { left: -150, top: 100, width: 800, height: 600 };
  const c = h.view({ parent: pane });
  assert.deepEqual(h.lastOpen()[3], { x: 0, y: 150, w: 250, h: 200 }, 'cut by its pane on the right, by the window on the left');
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  h.settle();
  const still = c.slot.children[0];
  assert.deepEqual(inset(still), { left: 12.5, top: 0, width: 62.5, height: 100 });
  // The same still follows every later clip.
  pane.box = { left: 0, top: 100, right: 600, bottom: 600 };
  h.resize(pane);
  h.settle();
  assert.deepEqual(inset(still), { left: 12.5, top: 25, width: 87.5, height: 75 });
  pane.box = { left: 0, top: 0, right: 400, bottom: 600 };
  h.resize(pane);
  h.frameElement.box = { left: -100, top: 100, width: 400, height: 300 };
  h.page.resize(h.frameElement);
  h.settle();
  assert.deepEqual(h.page.calls.filter(([op]) => op === 'bounds').at(-1)[2], { x: 0, y: 125, w: 100, h: 100 });
  assert.deepEqual(inset(still), { left: 25, top: 0, width: 50, height: 100 }, 'a half-size frame');
  assert.deepEqual([c.slot.children.length, h.images.length], [1, 1]);
});

test('a still going in or out of its slot asks for no new measurement', async () => {
  const h = connected(), c = h.view();
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  h.settle();
  h.children(c.slot, [h.images[0]]);
  h.children(c.slot, [], [h.images[0]]);
  assert.equal(h.pending(), 0);
  h.children(c.body, [el()]);
  assert.equal(h.pending(), 1, 'any other child of the card can move the slot');
});

test('a hidden page leaves no timer, frame or menu listener behind the still and the zoom controls', async () => {
  const h = connected(), c = h.view(), ui = c.v.c.zoom.ui, badge = ui.querySelector('.wc-zoom-badge');
  const listeners = () => ['pointerdown', 'focusin', 'keydown'].reduce((n, t) => n + (h.docListeners[t] || []).length, 0);
  const zoomed = zoomPercent => c.say({ event: 'state', zoomPercent });
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  h.settle();
  zoomed(125);
  ui.querySelector('.wc-more').fire('click');
  c.say({ event: 'reveal', gen: 2 });
  assert.deepEqual([h.timers(), listeners(), c.stills().length], [2, 3, 1]);
  h.page.calls.length = 0;
  const visibility = hidden => {
    for (const side of [h, h.page]) { side.ctx.document.hidden = hidden; side.fireDoc('visibilitychange'); }
  };
  visibility(true);
  const quiet = () => [h.timers(), listeners(), h.pending(), h.page.pending(), c.stills().length, badge.hidden];
  assert.deepEqual(quiet(), [0, 0, 0, 0, 0, true]);
  assert.deepEqual(h.page.calls, [['visible', c.gid, false]]);
  // Late words of the shell are kept as state and draw nothing.
  zoomed(150);
  c.say({ event: 'snapshot', gen: 3, dataUrl: jpeg(3) });
  assert.deepEqual(quiet(), [0, 0, 0, 0, 0, true]);
  assert.equal(h.images.length, 1);
  assert.equal(ui.querySelector('.wc-zoom-chip').textContent, '150%');
  visibility(false);
  h.settle();
  assert.deepEqual(h.page.calls.at(-1), ['visible', c.gid, true]);
  zoomed(175);
  assert.equal(badge.hidden, false, 'the badge works again');
});
