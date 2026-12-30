// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs
// The web card's isolated browser: the top page's relay (translation of a
// card's box into top-window coordinates, occlusion, frame visibility,
// release), the card frame's side (bounds, covers, lazy open, eviction),
// the card's routing in webcard.js, and the shell's cleanup hooks.
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { read, plain, el, relay, frame, connected, jpeg, decoded, BOX } = require('./webcard-native-harness.cjs');

test('a box moves up through the frame element into the top window and is cut to it', () => {
  const { host } = relay();
  const chain = [{ left: 200, top: 100, width: 800, height: 600, clientLeft: 1, clientTop: 1, offsetWidth: 800, offsetHeight: 600 }];
  const view = { w: 1400, h: 900 };
  assert.deepEqual(plain(host.translate(chain, BOX, view)), { x: 211, y: 121, w: 300, h: 200 });
  assert.deepEqual(plain(host.translate([], BOX, view)), BOX, 'the top page itself needs no offset');
  const half = [{ ...chain[0], width: 400, height: 300 }];
  assert.deepEqual(plain(host.translate(half, BOX, view)), { x: 206, y: 111, w: 150, h: 100 }, 'a scaled frame scales the box');
  assert.deepEqual(plain(host.translate(chain, { x: 0, y: 0, w: 5000, h: 5000 }, view)), { x: 201, y: 101, w: 1199, h: 799 }, 'cut to the window');
  assert.equal(host.translate(chain, { x: 2000, y: 0, w: 10, h: 10 }, view), null, 'outside the window');
  assert.equal(host.translate([{ ...chain[0], left: -900 }], { x: 0, y: 0, w: 100, h: 100 }, view), null, 'frame scrolled out');
});

test('open makes the child at the translated place and ids are per frame', () => {
  const r = relay(), a = r.shell(), b = r.shell(300, 100);
  assert.equal(r.host.open(a, 'c1', 'https://example.com/', BOX, () => {}), true);
  r.frames();
  assert.equal(r.host.open(b, 'c1', 'https://example.org/', BOX, () => {}), true);
  r.frames();
  const [first, second] = r.calls.filter(c => c[0] === 'open');
  assert.deepEqual(first.slice(2), ['https://example.com/', { x: 210, y: 120, w: 300, h: 200 }, true]);
  assert.deepEqual(second.slice(2), ['https://example.org/', { x: 310, y: 120, w: 300, h: 200 }, true]);
  assert.notEqual(first[1], second[1], 'two frames never share a child');
  assert.equal(r.host.count(), 2);
});

test('a null box opens the child hidden and a failed send leaves no entry', () => {
  const r = relay();
  r.host.open(r.shell(), 'c1', 'https://example.com/', null, () => {});
  r.frames();
  assert.deepEqual(r.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false]);
  const f = relay({ send: false });
  const failures = [];
  f.host.open(f.shell(), 'c1', 'https://example.com/', BOX, ev => failures.push(ev.code));
  f.frames();
  assert.deepEqual(failures, ['create_failed']);
  assert.equal(f.host.count(), 0);
});

test('a popover, a dim, the rail, a modal and a dialog each hide the child and its return shows it', () => {
  const r = relay(), win = r.shell();
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.frames();
  const gid = r.calls[0][1];
  const cases = [
    ['data-fpopover', () => r.attrs.add('data-fpopover'), () => r.attrs.delete('data-fpopover')],
    ['data-fdim', () => r.attrs.add('data-fdim'), () => r.attrs.delete('data-fdim')],
    ['rail-open', () => r.classes.add('rail-open'), () => r.classes.delete('rail-open')],
    ['modal', () => r.overlays.push(el()), () => r.overlays.pop()],
  ];
  for (const [name, on, off] of cases) {
    r.calls.length = 0;
    on();
    r.host.place(win, 'c1', BOX);
    r.frames();
    assert.deepEqual(r.calls, [['visible', gid, false]], name + ' hides');
    r.host.place(win, 'c1', BOX);
    r.frames();
    assert.equal(r.calls.length, 1, name + ' hides once');
    off();
    r.calls.length = 0;
    r.host.place(win, 'c1', BOX);
    r.frames();
    assert.deepEqual(r.calls, [['bounds', gid, { x: 210, y: 120, w: 300, h: 200 }], ['visible', gid, true]], name + ' shows at the place, then shows');
  }
  r.calls.length = 0;
  r.overlays.push(el({ hidden: true }), el({ rects: [] }));
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, [], 'an overlay that does not render covers nothing');
});

// The shell stages a new session's frame behind the shown one (class "sframe",
// visibility:hidden, no ".on") until shShow reveals it. A card restored in it
// must not put a native window over the session the user is looking at.
test('a staged frame (visibility:hidden, not yet revealed) holds no visible child until the shell shows it', () => {
  const r = relay(), win = r.shell();
  win.frameElement.style.visibility = 'hidden';
  assert.equal(r.host.open(win, 'c1', 'https://example.com/', BOX, () => {}), true);
  r.frames();
  const gid = r.calls[0][1];
  assert.deepEqual(r.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false], 'made hidden, never at a place over the page');
  r.calls.length = 0;
  r.host.place(win, 'c1', BOX);
  r.frames();
  r.host.place(win, 'c1', { ...BOX, w: 250 });
  r.frames();
  assert.deepEqual(r.calls, [], 'a staged frame stays out of sight, however often it is placed');
  // The shell's staging hook says so explicitly; that changes nothing.
  r.host.frameShown(win, false);
  r.frames();
  assert.deepEqual(r.calls, []);
  // shShow reveals the frame: the class changes, then the shell says so.
  win.frameElement.style.visibility = 'visible';
  r.host.frameShown(win, true);
  r.frames();
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[1]), ['bounds:' + gid, 'visible:' + gid]);
  // Without that word a new placement still finds it shown.
  const q = relay(), staged = q.shell();
  staged.frameElement.style.visibility = 'hidden';
  q.host.open(staged, 'c1', 'https://example.com/', BOX, () => {});
  q.frames();
  q.calls.length = 0;
  staged.frameElement.style.visibility = 'visible';
  q.host.place(staged, 'c1', BOX);
  q.frames();
  assert.deepEqual(q.calls.map(c => c[0]), ['bounds', 'visible']);
  // A frame that is not laid out at all (display:none) is as hidden.
  const g = relay(), gone = g.shell();
  gone.frameElement.rects = [];
  g.host.open(gone, 'c1', 'https://example.com/', BOX, () => {});
  g.frames();
  assert.deepEqual(g.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false]);
});

test('a toast, a menu or a tooltip over the child hides it, one elsewhere does not, and its clearing shows it again', () => {
  const r = relay(), win = r.shell();
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.frames();
  const gid = r.calls[0][1];
  // The child stands at x 210..510, y 120..320 in the top window.
  const toast = el({ box: { left: 400, top: 280, right: 700, bottom: 340 } });
  r.calls.length = 0;
  r.floats.push(toast);
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, [['visible', gid, false]], 'an active toast over it hides it');
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.equal(r.calls.length, 1, 'hidden once');
  r.floats.length = 0;
  r.calls.length = 0;
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, [['bounds', gid, { x: 210, y: 120, w: 300, h: 200 }], ['visible', gid, true]], 'cleared: back at its place');
  // Away from the box, or not rendered, a float covers nothing.
  r.calls.length = 0;
  r.floats.push(el({ box: { left: 900, top: 800, right: 1300, bottom: 880 } }));
  r.floats.push(el({ box: { left: 400, top: 280, right: 700, bottom: 340 }, hidden: true }));
  r.floats.push(el({ box: { left: 400, top: 280, right: 700, bottom: 340 }, style: { opacity: '0' } }));
  r.floats.push(el({ box: { left: 400, top: 280, right: 700, bottom: 340 }, style: { visibility: 'hidden' } }));
  r.floats.push(el({ box: { left: 400, top: 280, right: 400, bottom: 340 } }));
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, []);
  // Touching the edge is not overlapping.
  r.floats.length = 0;
  r.floats.push(el({ box: { left: 510, top: 120, right: 600, bottom: 320 } }));
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, []);
  // A float that holds the frame itself (a panel the session lives in) is not over it.
  r.floats.length = 0;
  r.floats.push(el({ box: { left: 0, top: 0, right: 1400, bottom: 900 }, contains: x => x === win.frameElement }));
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, []);
  // A modal needs no overlap: it hides the child wherever it is.
  r.floats.length = 0;
  r.overlays.push(el({ box: { left: 1300, top: 800, right: 1390, bottom: 890 } }));
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.deepEqual(r.calls, [['visible', gid, false]]);
});

test('the relay watches the page only while a child exists and hides on a scheduled change', () => {
  const r = relay(), win = r.shell();
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.frames();
  assert.equal(r.observers.length, 2);
  assert.ok(r.observers.every(o => o.live));
  r.calls.length = 0;
  r.attrs.add('data-fpopover');
  r.mutate(undefined, 'data-fpopover');
  r.frames();
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[2]), ['visible:false']);
  r.host.close(win, 'c1');
  assert.ok(r.observers.every(o => !o.live), 'nothing is watched once the last child is gone');
});

test('a frame the shell hides takes its children out of sight until it is shown', () => {
  const r = relay(), win = r.shell(), other = r.shell(10, 10);
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.host.open(other, 'c1', 'https://example.org/', BOX, () => {});
  r.frames();
  const [g1, g2] = r.calls.filter(c => c[0] === 'open').map(c => c[1]);
  r.calls.length = 0;
  r.host.frameShown(win, false);
  r.frames();
  assert.deepEqual(r.calls, [['visible', g1, false]], 'only that frame\'s child');
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.equal(r.calls.length, 1, 'a hidden frame\'s place keeps it hidden');
  r.calls.length = 0;
  r.host.frameShown(win, true);
  r.frames();
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[1]), ['bounds:' + g1, 'visible:' + g1]);
  assert.ok(!r.calls.some(c => c[1] === g2));
});

test('release closes every child of a frame and only that frame\'s', () => {
  const r = relay(), win = r.shell(), other = r.shell(10, 10);
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.host.open(win, 'c2', 'https://example.com/2', BOX, () => {});
  r.host.open(other, 'c1', 'https://example.org/', BOX, () => {});
  r.frames();
  const opens = r.calls.filter(c => c[0] === 'open').map(c => c[1]);
  r.calls.length = 0;
  r.host.release(win);
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[1]).sort(), ['close:' + opens[0], 'close:' + opens[1]].sort());
  assert.equal(r.host.count(), 1);
  r.host.place(win, 'c1', BOX);
  r.frames();
  assert.equal(r.calls.length, 2, 'a released child is not placed again');
});

test('the native side\'s words reach the card under its own id and a closed child leaves', () => {
  const r = relay(), win = r.shell(), got = [];
  r.host.open(win, 'c1', 'https://example.com/', BOX, ev => got.push(plain(ev)));
  r.frames();
  const gid = r.calls[0][1];
  r.emit({ id: gid, event: 'state', url: 'https://example.com/x', canGoBack: true });
  r.emit({ id: 'f9-zzz', event: 'state' });
  r.emit({ id: gid, event: 'closed', reason: 'evicted' });
  assert.deepEqual(got.map(g => [g.id, g.event]), [['c1', 'state'], ['c1', 'closed']]);
  assert.equal(got[0].url, 'https://example.com/x');
  assert.equal(r.host.count(), 0);
  r.calls.length = 0;
  r.host.place(win, 'c1', BOX);
  r.frames();
  r.host.reload(win, 'c1');
  assert.deepEqual(r.calls, []);
});

// ---- the card frame's side ---------------------------------------------------------------

test('external is an http(s) page off this machine', () => {
  const { WN } = frame();
  for (const u of ['https://example.com/', 'http://example.org:8080/x', 'https://192.168.1.5/']) assert.equal(WN.external(u), true, u);
  for (const u of ['http://localhost:5173/', 'https://127.0.0.1/', 'http://[::1]:3000/', 'ftp://example.com/', 'file:///etc/passwd', 'javascript:1', 'docs/index.html', '']) {
    assert.equal(WN.external(u), false, u);
  }
});

test('a child is made once the card shows, never for a card out of view', () => {
  const f = frame(), slot = el({ rects: [] }), events = [];
  const c = f.WN.attach(slot, ev => events.push(ev));
  c.start('https://example.com/');
  f.frames();
  assert.deepEqual(f.calls, [], 'a folded or off-page card holds no child');
  slot.rects = [1];
  f.resize(slot);
  f.frames();
  assert.equal(f.calls.length, 1);
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }]);
  slot.box = { left: 5, top: 6, right: 105, bottom: 56 };
  f.mutate(slot, "style");
  f.frames();
  assert.deepEqual(f.calls[1].slice(2), [{ x: 5, y: 6, w: 100, h: 50 }]);
  assert.equal(c.opened(), true);
});

test('what stands over the card hides the child: gallery, popover, modal, drag', () => {
  let dragging = false;
  const f = frame({ wsCards: { dragging: () => dragging } }), slot = el(), page = el();
  slot.parentElement = page;
  const shows = () => f.WN.measure(slot) !== null;
  assert.equal(shows(), true);
  page.inert = true;
  assert.equal(shows(), false, 'an inactive gallery page is inert');
  page.inert = false;
  f.attrs.add('data-lifted');
  assert.equal(shows(), false, 'data-lifted');
  f.attrs.delete('data-lifted');
  // A docked page over the Main Board sets data-gal-away and makes the board
  // inert: the inert board covers its cards, the attribute alone covers none.
  f.attrs.add('data-gal-away');
  assert.equal(shows(), true, 'data-gal-away alone hides no docked card');
  f.attrs.delete('data-gal-away');
  dragging = true;
  assert.equal(shows(), false, 'a card drag');
  dragging = false;
  const dialog = el();
  f.overlays.push(dialog);
  assert.equal(shows(), false, 'an open dialog, an aria-modal element, or the drop overlay');
  dialog.hidden = true;
  assert.equal(shows(), true, 'a hidden overlay covers nothing');
  dialog.hidden = false; dialog.rects = [];
  assert.equal(shows(), true);
  slot.rects = [];
  assert.equal(shows(), false, 'a folded card');
});

test('a toast, a menu, a tooltip or a floating dialog over the card hides the child only while it overlaps', () => {
  const f = frame(), slot = el(); // the card's box is x 0..100, y 0..50
  const toast = el({ box: { left: 80, top: 30, right: 300, bottom: 90 } });
  assert.deepEqual(plain(f.WN.measure(slot)), { x: 0, y: 0, w: 100, h: 50 });
  f.floats.push(toast);
  assert.equal(f.WN.measure(slot), null, 'an active toast over the corner');
  toast.box = { left: 400, top: 400, right: 600, bottom: 460 };
  assert.notEqual(f.WN.measure(slot), null, 'a toast elsewhere');
  toast.box = { left: 100, top: 0, right: 200, bottom: 50 };
  assert.notEqual(f.WN.measure(slot), null, 'touching is not overlapping');
  f.floats.length = 0;
  assert.notEqual(f.WN.measure(slot), null, 'the toast cleared');
  // Menus, listboxes, tooltips and dialogs answer to the same selector, unrendered ones to nothing.
  const over = { left: 10, top: 10, right: 50, bottom: 40 };
  for (const dead of [{ hidden: true }, { rects: [] }, { style: { opacity: '0' } }, { style: { visibility: 'hidden' } }, { style: { display: 'none' } }]) {
    f.floats.push(el({ box: over, ...dead }));
    assert.notEqual(f.WN.measure(slot), null, JSON.stringify(dead));
    f.floats.pop();
  }
  // A float that holds the card itself is not over it.
  f.floats.push(el({ box: over, contains: x => x === slot }));
  assert.notEqual(f.WN.measure(slot), null);
  f.floats.length = 0;
  f.floats.push(el({ box: over }));
  assert.equal(f.WN.measure(slot), null);
  // A hidden window shows nothing.
  f.floats.length = 0;
  f.ctx.document.hidden = true;
  assert.equal(f.WN.measure(slot), null);
  f.ctx.document.hidden = false;
  assert.notEqual(f.WN.measure(slot), null);
  // The covered view of a modal ignores position.
  f.overlays.push(el({ box: { left: 900, top: 700, right: 990, bottom: 790 } }));
  assert.equal(f.WN.measure(slot), null);
});

test('a toast hides the child on insertion and its clearing opens the place again', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  const toast = el({ attrs: { role: 'tooltip' }, box: { left: 10, top: 10, right: 90, bottom: 40 } });
  f.floats.push(toast);
  f.change(toast, true);
  f.frames();
  assert.deepEqual(f.calls, [['place', id, null]]);
  f.floats.length = 0;
  f.change(toast, false);
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, [['place', id, { x: 0, y: 0, w: 100, h: 50 }]]);
});

test('clipping parents cut the box and a card scrolled out hides the child', () => {
  const f = frame(), slot = el({ box: { left: 10, top: 100, right: 410, bottom: 400 } });
  const pane = el({ style: { overflowX: 'hidden', overflowY: 'auto' }, box: { left: 0, top: 0, right: 300, bottom: 250 } });
  const inner = el({ style: { overflowX: 'visible', overflowY: 'visible' }, box: { left: -999, top: -999, right: -1, bottom: -1 } });
  slot.parentElement = inner;
  inner.parentElement = pane;
  assert.deepEqual(plain(f.WN.measure(slot)), { x: 10, y: 100, w: 290, h: 150 }, 'cut to the clipping pane, a plain parent clips nothing');
  pane.box = { left: 0, top: 500, right: 300, bottom: 700 };
  assert.equal(f.WN.measure(slot), null, 'scrolled out of the pane');
  pane.box = { left: 0, top: 0, right: 300, bottom: 250 };
  slot.box = { left: 0, top: 900, right: 100, bottom: 1000 };
  assert.equal(f.WN.measure(slot), null, 'below the viewport');
});

test('a hidden session frame hides its children and a shown one places them again', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  f.calls.length = 0;
  f.WN.frameHidden(true);
  assert.deepEqual(f.calls.map(x => [x[0], x[2]]), [['place', null]]);
  f.frames();
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, [], 'a hidden frame runs no loop');
  f.WN.frameHidden(false);
  f.frames();
  assert.deepEqual(f.calls.map(x => [x[0], x[2]]), [['place', { x: 0, y: 0, w: 100, h: 50 }]]);
});

test('an evicted child is not made again until the card asks, and then under a new id', () => {
  const f = frame(), slot = el(), events = [], c = f.WN.attach(slot, ev => events.push(ev.event));
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.host.cb({ id, event: 'state', url: 'https://example.com/' });
  f.host.cb({ id, event: 'closed', reason: 'evicted' });
  assert.equal(c.opened(), false);
  f.calls.length = 0;
  f.frames(); f.frames();
  assert.deepEqual(f.calls, [], 'no thrash between cards over the three children');
  c.start('https://example.com/');
  f.frames();
  assert.equal(f.calls[0][0], 'open');
  assert.notEqual(f.calls[0][1], id);
  assert.deepEqual(events, ['state', 'closed']);
});

test('a child closed for idleness opens again, at the page it had reached, when the card shows', () => {
  const f = frame(), slot = el(), events = [], c = f.WN.attach(slot, ev => events.push(ev.event));
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.host.cb({ id, event: 'state', url: 'https://example.com/deep/page' });
  f.host.cb({ id, event: 'closed', reason: 'idle' });
  assert.equal(c.opened(), false);
  f.calls.length = 0;
  slot.rects = [];
  f.frames();
  assert.deepEqual(f.calls, [], 'not while the card is out of view');
  slot.rects = [1];
  f.resize(slot);
  f.frames();
  assert.equal(f.calls[0][0], 'open');
  assert.notEqual(f.calls[0][1], id, 'a new child, a new id');
  assert.equal(f.calls[0][2], 'https://example.com/deep/page', 'where the page had got to');
  assert.equal(c.opened(), true);
  // A state that is not an external page never replaces the address.
  f.host.cb({ event: 'state', url: 'about:blank' });
  f.host.cb({ event: 'closed', reason: 'idle' });
  f.calls.length = 0;
  f.frames();
  assert.equal(f.calls[0][2], 'https://example.com/deep/page');
  assert.deepEqual(events.filter(e => e === 'closed').length, 2);
});

test('the frame listens to scroll, resize and unload only while a card holds a native view', () => {
  const f = frame(), listeners = () => [f.ctx.wsDashboardScroll.size, ...['resize', 'pagehide'].map(t => (f.windowListeners[t] || []).length)];
  const a = f.WN.attach(el(), () => {}), b = f.WN.attach(el(), () => {});
  assert.deepEqual(listeners(), [0, 0, 0], 'attached, not started');
  a.start('https://example.com/');
  assert.deepEqual(listeners(), [1, 1, 1]);
  b.start('https://example.org/');
  assert.deepEqual(listeners(), [1, 1, 1], 'wired once');
  a.close();
  assert.deepEqual(listeners(), [1, 1, 1], 'one card still holds a view');
  b.close();
  assert.deepEqual(listeners(), [0, 0, 0], 'none left, none listened to');
  f.frames();
  const n = f.calls.length;
  f.frames();
  assert.equal(f.calls.length, n, 'and no loop');
  // Starting again wires again; unloading unwires.
  a.start('https://example.com/');
  assert.deepEqual(listeners(), [1, 1, 1]);
  f.windowListeners.pagehide.forEach(fn => fn());
  assert.deepEqual(listeners(), [0, 0, 0]);
});

test('a child that never came up is not retried, one that did keeps its place', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  f.host.cb({ event: 'error', code: 'needs_macos_14' });
  f.calls.length = 0;
  f.frames(); f.frames();
  assert.deepEqual(f.calls, []);
  c.start('https://example.com/');
  f.frames();
  assert.equal(f.calls[0][0], 'open');
  f.host.cb({ event: 'state', url: 'https://example.com/' });
  f.host.cb({ event: 'error', code: 'private_address' });
  assert.equal(c.opened(), true, 'a refused navigation leaves the child where it was');
});

test('navigation, history and reload go to the open child and a closed card is gone', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  c.start('https://example.com/next');
  c.back(); c.forward(); c.reload();
  assert.deepEqual(f.calls, [['navigate', id, 'https://example.com/next'], ['back', id], ['forward', id], ['reload', id]]);
  c.close();
  assert.deepEqual(f.calls.at(-1), ['close', id]);
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, []);
});

test('a frame that unloads releases its children', () => {
  const f = frame(), c = f.WN.attach(el(), () => {});
  c.start('https://example.com/');
  f.frames();
  f.calls.length = 0;
  f.windowListeners.pagehide.forEach(fn => fn());
  assert.deepEqual(f.calls, [['release']]);
  f.frames();
  assert.deepEqual(f.calls, [['release']], 'and runs no loop for them');
});

test('without the bridge the view says to use the system browser, with it the chrome shows', () => {
  const f = frame({ bridge: false }), notes = [], row = el(), bar = el(), body = el();
  const v = f.WN.view({ row, bar, body, note: t => notes.push(t), saved() {}, paint() {} });
  v.show('https://example.com/');
  assert.deepEqual(notes, ['js.web.native.plain']);
  assert.equal(row.children[0].hidden, true, 'no chrome without a native browser');
  f.frames();
  assert.deepEqual(f.calls, []);
  v.show('https://example.com/');
  assert.equal(f.host.readyFns.length, 1, 'one wait for the bridge, however often it is asked');
  f.host.on = true;
  f.host.readyFns[0]();
  assert.equal(row.children[0].hidden, false);
  f.frames();
  assert.equal(f.calls[0][0], 'open');
});

test('the view follows the child: history buttons, record, blocked notice, errors', () => {
  const f = frame(), notes = [], saved = [], row = el(), bar = el(), body = el();
  const v = f.WN.view({ row, bar, body, note: t => notes.push(t), saved: u => saved.push(u), paint() {} });
  v.show('https://example.com/');
  f.frames();
  const chrome = row.children[0], [badge, back, fwd] = chrome.children;
  assert.equal(badge.textContent, 'js.web.native.badge');
  assert.equal(back.disabled && fwd.disabled, true);
  f.host.cb({ event: 'state', url: 'https://example.com/b', title: 'B', canGoBack: true, canGoForward: false });
  assert.deepEqual(saved, ['https://example.com/b']);
  assert.equal(back.disabled, false);
  assert.equal(fwd.disabled, true);
  back.fire('click');
  assert.equal(f.calls.at(-1)[0], 'back');
  f.host.cb({ event: 'blocked', url: 'http://10.0.0.1/', code: 'private_address' });
  assert.equal(notes.at(-1), 'js.web.native.blocked');
  for (const code of ['local_name', 'dashboard_port']) {
    f.host.cb({ event: 'blocked', url: 'http://localhost/', code });
    assert.equal(notes.at(-1), 'js.web.native.blocked', code + ' is a local or private place');
  }
  // A link of another kind (mail, a phone number, an app scheme, no URL at all) is not said to be local.
  for (const code of ['scheme', 'invalid', 'credentials', 'no_host', 'too_long']) {
    f.host.cb({ event: 'blocked', url: 'mailto:a@example.com', code });
    assert.equal(notes.at(-1), 'js.web.native.blocked_link', code);
  }
  f.host.cb({ event: 'error', code: 'needs_macos_14' });
  assert.equal(notes.at(-1), 'js.web.native.old');
  f.host.cb({ event: 'error', code: 'create_failed' });
  assert.equal(notes.at(-1), 'js.web.native.fail');
  f.host.cb({ event: 'error', code: 'loopback' });
  assert.equal(notes.at(-1), 'js.web.native.refused');
  f.host.cb({ event: 'closed', reason: 'evicted' });
  assert.equal(notes.at(-1), 'js.web.native.evicted');
  const said = notes.length;
  f.host.cb({ event: 'closed', reason: 'idle' });
  assert.equal(notes.length, said, 'an idle close is housekeeping, not news');
  v.stop();
  assert.equal(v.on, false);
  assert.equal(chrome.hidden, true);
});

// ---- the card in webcard.js ---------------------------------------------------------------
// v2 joins the card to the real relay of a browser.v2 shell; t.page has its bridge calls.
// shell joins it to another one (connected's options). A joined card has a board card's header.
function card({ bridge = true, v2 = false, shell, composer = false } = {}) {
  const joined = !!(v2 || shell), f = joined ? connected(shell) : frame({ bridge }), posts = [], opened = [], kinds = {}, list = [];
  const WsCards = {
    icon: n => '<svg>' + n + '</svg>', register: (n, k) => { kinds[n] = k; }, list: kind => list.filter(c => !kind || c.kind === kind),
    open: (kind, data) => { const c = make(kind, data); kinds[kind].open(c); return c; },
  };
  function make(kind, data) {
    const c = {
      kind, data, body: el(), saved: 0, shown: 0, title(p) { this.head = p; }, save() { this.saved++; }, show() { this.shown++; }, fold() {},
      actions(acts) { this.acts = acts; return acts.map(a => { const b = el(); b.className = a.cls || ''; b.addEventListener('click', () => a.run(c)); return b; }); },
    };
    if (joined) framed(c);
    list.push(c);
    return c;
  }
  function framed(c) {
    const doc = f.ctx.document, add = (parent, cls, tag = 'div') => {
      const e = parent.appendChild(doc.createElement(tag));
      e.className = cls;
      return e;
    };
    const inner = add(doc.body, 'bc-in');
    c.hd = add(inner, 'bc-hd');
    for (const cls of ['bc-ic', 'bc-nm', 'bc-sub', 'bc-kind']) add(c.hd, cls, 'span');
    c.buttons = add(c.hd, 'bc-acts', 'span');
    c.body = add(inner, 'bc-body');
    c.actions = acts => acts.map(a => {
      const b = add(c.buttons, a.cls || '', 'button');
      b.addEventListener('click', () => a.run(c));
      return b;
    });
  }
  if (!joined) f.ctx.setTimeout = () => 0;
  Object.assign(f.ctx, {
    WsCards: { ...f.ctx.WsCards, ...WsCards }, open: (...a) => opened.push(a),
    location: { origin: 'http://localhost:4242', hostname: 'localhost', port: '4242', protocol: 'http:' },
  });
  f.ctx.document.documentElement.hasAttribute = n => n === 'data-sysopen' || f.attrs.has(n);
  f.ctx.document.documentElement.getAttribute = n => (n === 'data-rid' ? 'rid1' : null);
  vm.runInContext(read('webcard.js'), f.ctx);
  f.ctx.WsWeb.setup({ rid: 'rid1', toast() {}, ...(composer ? { addPick() {}, addConsole() {} } : {}), post: (route, body, done) => posts.push({ route, body: plain(body), done }) });
  return { ...f, api: f.ctx.WsWeb, kinds, posts, opened };
}
const frameOf = c => c.w.frame;

test('an external page opens in the isolated browser, with the same {url} record and no proxy registration', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  assert.deepEqual(t.posts, [], 'the proxy is not asked');
  assert.equal(frameOf(c).hidden, true);
  assert.deepEqual(plain(c.data), { url: 'https://example.com/a' });
  t.frames();
  assert.equal(t.calls[0][0], 'open');
  assert.equal(t.calls[0][2], 'https://example.com/a');
  assert.equal(c.w.tab.title, 'js.web.native.system');
  assert.equal(c.w.tab.disabled, false, 'open in the system browser');
  t.host.cb({ id: t.calls[0][1], event: 'state', url: 'https://example.com/b', canGoBack: true });
  assert.deepEqual(plain(c.data), { url: 'https://example.com/b' }, 'the record follows the page');
  assert.ok(c.saved >= 1);
  assert.equal(c.w.bar.value, 'https://example.com/b');
});

test('a loopback page still goes through the proxy and leaves the isolated browser', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  t.frames();
  const id = t.calls[0][1];
  c.w.bar.value = 'http://localhost:5173/x';
  c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  const instance = t.posts[0].body.card_instance_id;
  assert.match(instance, /^[a-zA-Z0-9_-]{1,128}$/);
  assert.deepEqual(t.posts.map(p => [p.route, p.body]), [['web', { url: 'http://localhost:5173/x', card_instance_id: instance }]]);
  assert.deepEqual(t.calls.at(-1), ['close', id]);
  assert.equal(c.w.tab.title, 'js.web.tab');
  const p = t.card2 = card();
  const dev = p.api.open({ url: 'http://localhost:5173/' });
  assert.equal(p.posts.length, 1, 'a localhost card is the proxy\'s alone');
  assert.equal(dev.w.ext.on, false);
});

test('without the desktop bridge an external page says to open it in the system browser', () => {
  const t = card({ bridge: false }), c = t.api.open({ url: 'https://example.com/a' });
  assert.deepEqual(t.posts, []);
  assert.equal(c.w.note.hidden, false);
  assert.equal(c.w.note.textContent, 'js.web.native.plain');
  assert.equal(c.w.tab.title, 'js.web.native.system');
  c.w.tab.fire('click');
  assert.deepEqual(t.opened, [['https://example.com/a', '_blank', 'noopener']]);
});

test('closing the card, and reloading a card whose child was evicted', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  t.frames();
  const id = t.calls[0][1];
  c.w.pick?.fire?.('click');
  t.kinds.web.close(c);
  assert.deepEqual(t.calls.at(-1), ['close', id]);
  const u = card(), d = u.api.open({ url: 'https://example.com/a' });
  u.frames();
  const first = u.calls[0][1];
  u.host.cb({ id: first, event: 'state', url: 'https://example.com/a' });
  d.acts.find(a => a.icon === 'refresh-cw').run(d);
  assert.deepEqual(u.calls.at(-1), ['reload', first], 'an open child reloads in place');
  u.host.cb({ id: first, event: 'closed', reason: 'evicted' });
  assert.equal(d.w.note.textContent, 'js.web.native.evicted');
  d.acts.find(a => a.icon === 'refresh-cw').run(d);
  u.frames();
  assert.equal(u.calls.at(-1)[0], 'open');
  assert.notEqual(u.calls.at(-1)[1], first);
  assert.equal(d.w.note.textContent, '');
});

// ---- browser.v2: the still in the slot ----------------------------------------------------
const acks = h => h.page.calls.filter(([op]) => op === 'snapshotReady');
const part = (c, name) => c.v.c.zoom.ui.querySelector('.' + name);
function click(button) {
  assert.equal(button.disabled || button.hidden, false, button.className + ' can be clicked');
  button.fire('click');
}
// withStill opens a view whose slot holds the still of generation 1.
async function withStill() {
  const h = connected(), c = h.view();
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  h.settle();
  assert.deepEqual(c.stills(), [jpeg(1)]);
  h.page.calls.length = 0;
  return { h, c };
}

test('only a declared browser.v2 shell gets v2 words, an older one keeps the exact v1 messages', () => {
  const at = { x: 300, y: 150, w: 400, h: 200 };
  const old = connected({ v2: false }), c = old.view();
  assert.deepEqual(old.page.calls, [['open', c.gid, 'https://example.com/', at, true]]);
  old.page.calls.length = 0;
  c.say({ event: 'state', url: 'https://example.com/', zoomPercent: 125 });
  for (const [gen, event] of ['snapshot', 'reveal', 'shown', 'snapshot-cleared'].entries()) c.say({ event, gen: gen + 1, dataUrl: jpeg(1) });
  assert.equal(old.images.length, 0, 'no still is drawn');
  assert.equal(c.row.querySelector('.wc-zoom'), undefined, 'no zoom controls');
  c.v.c.setPageZoom(125);
  c.v.c.resetPageZoom();
  old.attrs.add('data-lifted');
  old.mutate(undefined, 'data-lifted');
  old.settle();
  c.say({ event: 'closed', reason: 'idle' });
  c.v.stop(true);
  assert.deepEqual(old.page.calls, [['visible', c.gid, false]], 'a popover hides, and nothing else is said');

  const h = connected(), k = h.view();
  assert.match(k.key, /^[A-Za-z0-9_-]{1,64}$/);
  assert.deepEqual(h.page.calls, [['open', k.gid, 'https://example.com/', at, true, k.key, false]]);
});

test('a still enters the slot only once decoded, in a write phase, and only then is acknowledged', async () => {
  const h = connected(), c = h.view();
  h.page.calls.length = 0;
  c.say({ event: 'snapshot', gen: 3, dataUrl: jpeg(3) });
  h.settle();
  assert.deepEqual([c.stills(), acks(h)], [[], []], 'not while it decodes');
  await decoded(h.images[0]);
  assert.deepEqual([c.stills(), acks(h)], [[], []], 'not outside a write phase');
  h.settle();
  assert.deepEqual(c.stills(), [jpeg(3)]);
  assert.equal(c.slot.children[0].className, 'wc-snapshot');
  assert.deepEqual(h.page.calls, [['snapshotReady', c.gid, 3]]);
});

test('the newest still wins whichever decode ends first', async () => {
  for (const order of [[0, 1], [1, 0]]) {
    const h = connected(), c = h.view();
    c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
    c.say({ event: 'snapshot', gen: 2, dataUrl: jpeg(2) });
    for (const i of order) {
      await decoded(h.images[i]);
      h.settle();
    }
    assert.deepEqual(c.stills(), [jpeg(2)], 'order ' + order);
    assert.deepEqual(acks(h), [['snapshotReady', c.gid, 2]]);
  }
  // A newer one can also arrive between the decode and the write phase.
  const h = connected(), c = h.view();
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  c.say({ event: 'snapshot', gen: 2, dataUrl: jpeg(2) });
  h.settle();
  assert.deepEqual([c.stills(), acks(h)], [[], []]);
  await decoded(h.images[1]);
  h.settle();
  assert.deepEqual([c.stills(), acks(h)], [[jpeg(2)], [['snapshotReady', c.gid, 2]]]);
});

test('a corrupt, stale or foreign still leaves the last good one in the slot', async () => {
  const { h, c } = await withStill();
  c.say({ event: 'snapshot', gen: 2, dataUrl: jpeg(2) });
  await decoded(h.images[1], false);
  h.settle();
  assert.deepEqual(c.stills(), [jpeg(1)]);
  for (const event of [
    { gen: 2, dataUrl: jpeg(2) }, { gen: 1, dataUrl: jpeg(9) }, { gen: 0, dataUrl: jpeg(9) }, { gen: '9', dataUrl: jpeg(9) },
    { gen: 3, dataUrl: 'https://example.com/still.jpg' }, { gen: 4, dataUrl: 'data:image/svg+xml,<svg/>' }, { gen: 5 },
  ]) c.say({ event: 'snapshot', ...event });
  h.settle();
  assert.equal(h.images.length, 2, 'none of them is even decoded');
  assert.deepEqual([c.stills(), acks(h)], [[jpeg(1)], []]);
});

test('a navigation clears the still and the one on its way, and no older one comes back', async () => {
  const { h, c } = await withStill();
  c.say({ event: 'snapshot', gen: 2, dataUrl: jpeg(2) });
  c.say({ event: 'snapshot-cleared', gen: 3 });
  assert.deepEqual(c.stills(), []);
  await decoded(h.images[1]);
  c.say({ event: 'snapshot', gen: 2, dataUrl: jpeg(2) });
  h.settle();
  assert.deepEqual([c.stills(), acks(h), h.images.length], [[], [], 2]);
  c.say({ event: 'snapshot', gen: 4, dataUrl: jpeg(4) });
  await decoded(h.images[2]);
  h.settle();
  assert.deepEqual([c.stills(), acks(h)], [[jpeg(4)], [['snapshotReady', c.gid, 4]]]);
  c.say({ event: 'state', url: 'https://example.com/' });
  assert.deepEqual(c.stills(), [jpeg(4)], 'a state of the same page keeps it');
  c.say({ event: 'state', url: 'https://example.com/next' });
  assert.deepEqual(c.stills(), [], 'a new address does not');
});

test('a reveal keeps the still until its own shown', async () => {
  const { h, c } = await withStill();
  c.say({ event: 'shown', gen: 1 });
  assert.deepEqual(c.stills(), [jpeg(1)], 'shown without a reveal');
  c.say({ event: 'reveal', gen: 2 });
  c.say({ event: 'shown', gen: 1 });
  c.say({ event: 'shown', gen: 3 });
  assert.deepEqual(c.stills(), [jpeg(1)], 'shown for another reveal');
  c.say({ event: 'shown', gen: 2 });
  assert.deepEqual([c.stills(), h.timers()], [[], 0]);
  assert.deepEqual(h.page.calls, []);
});

test('a reveal whose shown never comes clears the still after a second, unless a new cover came first', async () => {
  const { h, c } = await withStill();
  c.say({ event: 'reveal', gen: 2 });
  h.advance(999);
  assert.deepEqual(c.stills(), [jpeg(1)]);
  h.advance(1);
  assert.deepEqual([c.stills(), h.timers()], [[], 0]);

  const again = await withStill();
  again.c.say({ event: 'reveal', gen: 2 });
  again.h.advance(500);
  again.c.say({ event: 'snapshot', gen: 3, dataUrl: jpeg(3) });
  again.c.say({ event: 'shown', gen: 2 });
  again.h.advance(1000);
  assert.deepEqual(again.c.stills(), [jpeg(1)], 'the cover is back, and so is the need for a still');
  await decoded(again.h.images[1]);
  again.h.settle();
  assert.deepEqual([again.c.stills(), acks(again.h)], [[jpeg(3)], [['snapshotReady', again.c.gid, 3]]]);

  // A reveal that overtakes the first still leaves nothing to draw.
  const quick = connected(), q = quick.view();
  q.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  q.say({ event: 'reveal', gen: 2 });
  await decoded(quick.images[0]);
  quick.settle();
  assert.deepEqual([q.stills(), acks(quick), quick.timers()], [[], [], 0]);
});

const TEARDOWN = [
  ['card close', (h, c) => c.v.stop(true)],
  ['idle retirement', (h, c) => c.say({ event: 'closed', reason: 'idle' })],
  ['eviction', (h, c) => c.say({ event: 'closed', reason: 'evicted' })],
  ['renderer crash', (h, c) => c.say({ event: 'error', code: 'renderer-crashed' })],
  ['page unload', h => h.fireWindow('pagehide')],
  ['hidden session frame', h => h.WN.frameHidden(true)],
  ['hidden document', h => { h.ctx.document.hidden = true; h.fireDoc('visibilitychange'); }],
  ['detached slot', (h, c) => c.slot.remove()],
];
for (const [name, end] of TEARDOWN) {
  test(name + ' while a still decodes, or waits for its write phase, drops it unacknowledged', async () => {
    for (const late of [false, true]) {
      const h = connected(), c = h.view();
      c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
      if (late) await decoded(h.images[0]);
      end(h, c);
      if (!late) await decoded(h.images[0]);
      h.settle();
      assert.deepEqual([c.stills(), acks(h), h.timers()], [[], [], 0], late ? 'decoded' : 'decoding');
      assert.equal(h.images[0].src, '', 'the image data is let go');
    }
  });
}

// ---- browser.v2: page zoom ----------------------------------------------------------------
test('the zoom chip, badge and stepper follow the zoom the shell reports', () => {
  const h = connected(), c = h.view();
  const [chip, more, badge, value] = ['wc-zoom-chip', 'wc-more', 'wc-zoom-badge', 'wc-zoom-value'].map(n => part(c, n));
  const zoomed = zoomPercent => c.say({ event: 'state', url: 'https://example.com/', zoomPercent });
  assert.equal(more.disabled, true, 'nothing to zoom before the first state');
  h.page.calls.length = 0;
  zoomed(100);
  assert.deepEqual([more.disabled, chip.hidden, badge.hidden], [false, true, true], 'the default is not news');
  zoomed(125);
  assert.deepEqual([chip.hidden, chip.textContent, badge.hidden, badge.textContent, value.textContent], [false, '125%', false, '125%', '125%']);
  h.advance(700);
  zoomed(150);
  h.advance(1199);
  assert.deepEqual([badge.hidden, badge.textContent], [false, '150%'], 'each change starts the badge\'s time again');
  h.advance(1);
  assert.deepEqual([badge.hidden, chip.hidden, h.timers()], [true, false, 0]);
  zoomed(150);
  zoomed(151);
  zoomed(undefined);
  assert.deepEqual([badge.hidden, chip.textContent], [true, '150%'], 'the same zoom, or one off the ladder, changes nothing');
  click(chip);
  assert.deepEqual(h.page.calls, [['resetPageZoom', c.gid]]);
  assert.equal(chip.textContent, '150%', 'the shell has the last word');
  zoomed(100);
  assert.deepEqual([chip.hidden, badge.hidden, badge.textContent], [true, false, '100%']);
  c.say({ event: 'error', code: 'renderer-crashed' });
  assert.deepEqual([more.disabled, badge.hidden, h.timers()], [true, true, 0], 'a crashed page has no zoom');
  c.v.stop(true);
  assert.equal(c.row.querySelector('.wc-zoom'), undefined);
});

test('the stepper walks the shell\'s own ladder and stops at its ends', () => {
  const { PAGE_ZOOM } = require('../../../desktop/electron/browser-msg.cjs');
  const h = connected(), c = h.view(), last = PAGE_ZOOM.length - 1;
  const out = part(c, 'wc-zoom-out'), plus = part(c, 'wc-zoom-in');
  c.say({ event: 'state', zoomPercent: 100 });
  click(part(c, 'wc-more'));
  PAGE_ZOOM.forEach((zoomPercent, i) => {
    c.say({ event: 'state', zoomPercent });
    assert.deepEqual([out.disabled, plus.disabled], [i === 0, i === last], zoomPercent + '%');
    h.page.calls.length = 0;
    if (i > 0) click(out);
    if (i < last) click(plus);
    assert.deepEqual(h.page.calls, [PAGE_ZOOM[i - 1], PAGE_ZOOM[i + 1]].filter(Boolean).map(next => ['setPageZoom', c.gid, next]));
  });
  h.page.calls.length = 0;
  click(part(c, 'wc-zoom-reset'));
  assert.deepEqual(h.page.calls, [['resetPageZoom', c.gid]]);
});

// focusOn compares by identity: a printed difference of two elements would walk both documents.
const focusOn = (doc, target, message) => assert.ok(doc.activeElement === target, message || 'the focus is on ' + target.className);
// tab moves the focus as the Tab key does: through the native buttons and inputs that show.
function tab(h, back) {
  const stops = [];
  (function walk(n) {
    if (n.hidden) return;
    if (/^(BUTTON|INPUT)$/.test(n.tagName) && !n.disabled && n.tabIndex !== -1 && n.getAttribute('tabindex') !== '-1') stops.push(n);
    n.children.forEach(walk);
  })(h.ctx.document.body);
  stops[stops.indexOf(h.ctx.document.activeElement) + (back ? -1 : 1)].focus();
}
const menuListeners = h => ['pointerdown', 'focusin', 'keydown'].map(t => (h.docListeners[t] || []).length).concat((h.windowListeners.blur || []).length);

test('Tab reaches every stepper button, and leaving the controls closes them', () => {
  const h = connected(), c = h.view(), doc = h.ctx.document;
  const after = doc.body.appendChild(doc.createElement('button'));
  const [more, menu, out, plus, reset] = ['wc-more', 'wc-overflow', 'wc-zoom-out', 'wc-zoom-in', 'wc-zoom-reset'].map(n => part(c, n));
  c.say({ event: 'state', zoomPercent: 100 });
  more.focus();
  click(more);
  assert.deepEqual([menu.hidden, more.getAttribute('aria-expanded')], [false, 'true']);
  const seen = [doc.activeElement];
  for (let i = 0; i < 2; i++) { tab(h); seen.push(doc.activeElement); }
  assert.ok([out, plus, reset].every((b, i) => b === seen[i] && b.type === 'button'), 'out, in, reset');
  for (let i = 0; i < 3; i++) tab(h, true);
  focusOn(doc, more);
  assert.equal(menu.hidden, false, 'the menu\'s own button is part of the controls');
  for (let i = 0; i < 4; i++) tab(h);
  focusOn(doc, after, 'the focus goes where Tab took it');
  assert.deepEqual([menu.hidden, more.getAttribute('aria-expanded')], [true, 'false']);
  assert.deepEqual(menuListeners(h), [0, 0, 0, 0]);
});

test('Escape closes the stepper and gives the focus back, a click or focus elsewhere only closes it', () => {
  const h = connected(), c = h.view(), doc = h.ctx.document;
  const [more, menu, plus] = ['wc-more', 'wc-overflow', 'wc-zoom-in'].map(n => part(c, n));
  c.say({ event: 'state', zoomPercent: 100 });
  const taken = [], key = (key, isComposing = false) => h.fireDoc('keydown', plus, {
    key, isComposing, preventDefault: () => taken.push('default'), stopPropagation: () => taken.push('propagation'),
  });
  click(more);
  plus.focus();
  key('a');
  key('Escape', true);
  h.fireDoc('pointerdown', plus);
  assert.deepEqual([menu.hidden, taken], [false, []], 'other keys, an IME\'s Escape and a press inside pass by');
  key('Escape');
  assert.deepEqual([menu.hidden, taken], [true, ['default', 'propagation']]);
  focusOn(doc, more);
  key('Escape');
  assert.equal(taken.length, 2, 'a closed menu takes no key');
  for (const leave of [() => h.fireDoc('pointerdown', c.slot), () => h.fireWindow('blur'), () => click(more)]) {
    click(more);
    plus.focus();
    leave();
    assert.equal(menu.hidden, true);
    focusOn(doc, plus, 'the focus is not pulled back');
    assert.deepEqual(menuListeners(h), [0, 0, 0, 0]);
  }
});

test('a zoom that takes a focused control away hands its focus to one that stays', () => {
  const h = connected(), c = h.view(), doc = h.ctx.document;
  const [chip, more, out, plus, reset] = ['wc-zoom-chip', 'wc-more', 'wc-zoom-out', 'wc-zoom-in', 'wc-zoom-reset'].map(n => part(c, n));
  const zoomed = zoomPercent => c.say({ event: 'state', zoomPercent });
  zoomed(125);
  chip.focus();
  zoomed(100);
  focusOn(doc, more, 'the chip hides at 100%');
  click(more);
  plus.focus();
  zoomed(500);
  focusOn(doc, reset, 'no further in');
  out.focus();
  zoomed(25);
  focusOn(doc, reset, 'no further out');
  click(more);
  click(more);
  focusOn(doc, plus, 'the menu opens on a step that works');
});

test('an unfinished address and its selection survive the zoom controls, and nothing else', () => {
  const t = card({ v2: true }), c = t.api.open({ url: 'https://example.com/a' });
  t.settle();
  const id = t.lastOpen()[1], bar = c.w.bar, ui = c.w.ext.c.zoom.ui, more = ui.querySelector('.wc-more');
  const say = event => t.page.emit({ id, event: 'state', url: 'https://example.com/a', zoomPercent: 100, ...event });
  say();
  // Writing the value, even the same one, would drop the selection.
  let value = bar.value, writes = 0;
  Object.defineProperty(bar, 'value', { get: () => value, set(v) { value = v; writes++; } });
  const edit = () => { bar.focus(); value = 'example.org/unfin'; writes = 0; };
  edit();
  more.focus();
  click(more);
  click(ui.querySelector('.wc-zoom-in'));
  say({ zoomPercent: 110 });
  say({ zoomPercent: 110, title: 'Loaded' });
  t.fireDoc('keydown', more, { key: 'Escape', preventDefault() {}, stopPropagation() {} });
  bar.focus();
  assert.deepEqual([value, writes], ['example.org/unfin', 0]);
  assert.deepEqual(t.page.calls.at(-1), ['setPageZoom', id, 110]);
  bar.blur();
  assert.equal(value, 'https://example.com/a', 'leaving for anywhere else drops the edit');
  edit();
  more.focus();
  say({ url: 'https://example.com/b' });
  assert.equal(value, 'https://example.com/b', 'the page moved on');
});

// ---- browser.v2: what a close forgets -----------------------------------------------------
test('an explicit close discards a retired card by key, a live one by its close, disposal neither', () => {
  const retire = reason => (h, c) => { c.say({ event: 'closed', reason }); };
  const reopen = (h, c) => { retire('idle')(h, c); h.settle(); c.gid = h.lastOpen()[1]; };
  const cases = [
    ['live', () => {}, ['close']],
    ['idle, out of view', (h, c) => { c.slot.rects = []; h.resize(c.slot); h.settle(); retire('idle')(h, c); h.settle(); }, ['discard']],
    ['evicted', retire('evicted'), ['discard']],
    ['idle, its reopen not yet sent', (h, c) => { retire('idle')(h, c); h.frames(); assert.equal(c.v.live(), true); }, ['discard']],
    ['reopened, not yet confirmed', reopen, ['close', 'discard']],
    ['reopened and confirmed', (h, c) => { reopen(h, c); c.say({ event: 'state', url: 'https://example.com/' }); }, ['close']],
  ];
  for (const [name, arrange, want] of cases) for (const terminal of [true, false]) {
    const h = connected(), c = h.view(), inner = c.v.c;
    c.say({ event: 'state', url: 'https://example.com/' });
    arrange(h, c);
    h.page.calls.length = 0;
    c.v.stop(terminal);
    inner.close(terminal);
    h.settle();
    const said = { close: ['close', c.gid], discard: ['discard', c.key] };
    assert.deepEqual(h.page.calls, want.filter(op => terminal || op !== 'discard').map(op => said[op]), name + ', terminal ' + terminal);
    assert.equal(h.page.host.count(), 0, name);
  }
});

test('only the user\'s own closing of a web card forgets its retired page', () => {
  const evicted = open => {
    const t = card({ v2: true }), c = open(t);
    t.settle();
    const [, id, , , , key] = t.lastOpen();
    t.page.emit({ id, event: 'closed', reason: 'evicted' });
    t.page.calls.length = 0;
    return { t, c, key };
  };
  const board = t => t.api.open({ url: 'https://example.com/a' });
  const panel = t => t.api.mountGlobal({ id: 'g1', body: el(), data: { url: 'https://example.com/a' } }).card;
  for (const [name, open, end, forgets] of [
    ['board card closed', board, (t, c) => t.kinds.web.close(c), true],
    ['board card disposed', board, (t, c) => t.kinds.web.dispose(c), false],
    ['session switched', board, t => t.api.unmount(), false],
    ['panel removed', panel, (t, c) => { c.disposed = true; t.api.unmountGlobal(c); }, true],
    ['panel mounted again', panel, (t, c) => t.api.unmountGlobal(c), false],
    ['page unloading', panel, (t, c) => { t.fireWindow('pagehide', { persisted: false }); c.disposed = true; t.api.unmountGlobal(c); }, false],
    ['page kept for a return', panel, (t, c) => { t.fireWindow('pagehide', { persisted: true }); c.disposed = true; t.api.unmountGlobal(c); }, true],
  ]) {
    const { t, c, key } = evicted(open);
    end(t, c);
    assert.deepEqual(t.page.calls, forgets ? [['discard', key]] : [], name);
  }
});

// ---- the shell's hooks --------------------------------------------------------------------
function funcs(src, ...names) {
  return names.map(n => {
    const m = new RegExp('\\n  function ' + n + '\\(.*?\\n  \\}\\n', 's').exec(src);
    assert.ok(m, n + ' is in the shell host');
    return m[0];
  }).join('');
}

test('a frame the shell drops from its session cache closes its native children first', () => {
  const src = funcs(read('dashboard-shell-host.js'), 'shNative', 'shDrop');
  const order = [], win = { id: 'w' };
  const ctx = {
    shHandoff: null, shFrames: [], shOn: null, shWant: null, window: { WsNativeBrowser: { release: w => order.push(['release', w.id]), frameShown: (w, s) => order.push(['shown', w.id, s]) } },
    shCamBump(ent) { ent.camGen = (ent.camGen || 0) + 1; },
    clearTimeout() {},
  };
  const ent = { el: { contentWindow: win, remove: () => order.push(['remove']) }, headTimer: null };
  ctx.shFrames.push(ent);
  vm.createContext(ctx);
  vm.runInContext(src + '\nthis.drop = shDrop; this.show = shNative;', ctx);
  ctx.drop(ent);
  assert.deepEqual(order, [['release', 'w'], ['remove']]);
  ctx.show(ent, false);
  assert.deepEqual(order.at(-1), ['shown', 'w', false]);
  // A frame already unloading must not stop the drop.
  const broken = { el: { get contentWindow() { throw new Error('unloading'); }, remove: () => order.push(['removed broken']) } };
  ctx.shFrames.push(broken);
  ctx.drop(broken);
  assert.deepEqual(order.at(-1), ['removed broken']);
});

test('a frame the shell stages behind the shown one is hidden to the relay until shShow reveals it', () => {
  const host = read('dashboard-shell-host.js');
  const start = funcs(host, 'shStart');
  const stage = start.indexOf('el.className = shOn ? "sframe" : "sframe on";');
  const attach = start.indexOf('$("frames").appendChild(el);');
  const hide = start.indexOf('if (shOn) { shNative(shWant, false); return; }');
  assert.ok(stage > 0 && attach > stage && hide > attach, 'staged frames are marked hidden right after they are added');
  // The first frame of the shell is shown at once and is never marked hidden.
  assert.ok(!/shNative\(shWant, false\)/.test(start.slice(hide + 60)));
  const show = /function shShow\(.*?\n  \}\n/s.exec(host)[0];
  assert.ok(show.includes('ent.el.classList.add("on");') && show.indexOf('ent.el.classList.add("on");') < show.indexOf('shNative(ent, true)'));
});

test('the shell shows and hides frames to the relay, and a frame\'s own hide reaches its cards', () => {
  const host = read('dashboard-shell-host.js');
  const show = /function shShow\(.*?\n  \}\n/s.exec(host)[0];
  assert.ok(show.indexOf('shNative(ent, true)') > 0 && show.indexOf('shNative(was, false)') > show.indexOf('shNative(ent, true)'));
  const bridge = read('dashboard-shell-bridge.js');
  assert.match(bridge, /function hideFrameNow\(\) \{\n\s+shHidden = true;\n\s+if \(window\.WsWebNative\) window\.WsWebNative\.frameHidden\(true\);/);
  assert.match(bridge, /shHidden = false;\n\s+if \(window\.WsWebNative\) window\.WsWebNative\.frameHidden\(false\);/);
});

test('each locale has a dedicated crash message distinct from generic errors and eviction', () => {
  const fs = require('node:fs'), path = require('node:path');
  for (const locale of ['de', 'en', 'es', 'fr', 'it', 'ja', 'ko', 'pt-BR', 'ru', 'zh-Hans', 'zh-Hant']) {
    const table = JSON.parse(fs.readFileSync(path.join(__dirname, '../../wsi18n/tables', locale + '.json'), 'utf8'));
    const message = table['js.web.native.crashed'];
    assert.ok(message?.trim(), locale);
    for (const other of ['fail', 'refused', 'evicted']) assert.notEqual(message, table['js.web.native.' + other], locale);
  }
});

test('the card keeps its crash notice across retirement and reopens once on the real Reload action', () => {
  for (const reason of ['idle', 'evicted']) {
    const t = card(), c = t.api.open({ url: 'https://example.com/' });
    t.frames();
    const id = t.calls[0][1], previous = t.host.cb;
    const last = 'https://example.com/last';
    previous({ id, event: 'state', url: last, canGoBack: true });
    previous({ id, event: 'error', code: 'renderer-crashed' });
    assert.equal(c.w.note.textContent, 'js.web.native.crashed');
    t.calls.length = 0;
    previous({ id, event: 'state', url: 'https://example.com/stale' });
    previous({ id, event: 'blocked', code: 'local_name' });
    t.ctx.document.hidden = true;
    t.fireDoc('visibilitychange');
    previous({ id, event: 'closed', reason });
    t.ctx.document.hidden = false;
    t.fireDoc('visibilitychange');
    t.frames();
    t.WN.revive();
    assert.equal(c.w.ext.live(), false);
    assert.equal(c.w.note.textContent, 'js.web.native.crashed');
    assert.equal(c.w.note.hidden, false);
    assert.equal(c.data.url, last);
    assert.deepEqual(t.calls.filter(([op]) => op !== 'place'), []);
    t.calls.length = 0;
    c.acts.find(a => a.icon === 'refresh-cw').run(c);
    t.frames();
    const next = t.calls[0][1];
    assert.notEqual(next, id);
    assert.deepEqual(t.calls.filter(([op]) => op !== 'place').map(call => call.slice(0, 3)), [['open', next, last]]);
    assert.equal(c.w.note.hidden, true);
    previous({ id, event: 'error', code: 'renderer-crashed' });
    previous({ id, event: 'closed', reason: 'idle' });
    previous({ id, event: 'state', url: 'https://example.com/stale' });
    assert.equal(c.w.ext.live(), true);
    assert.equal(c.w.note.hidden, true);
    assert.equal(c.data.url, last);
    t.host.cb({ id: next, event: 'state', url: 'https://example.com/new' });
    assert.equal(c.data.url, 'https://example.com/new');
    assert.deepEqual(t.posts, []);
  }
});

test('a live crashed card waits for Reload or address bar navigation even before the first state', () => {
  for (const op of ['reload', 'navigate']) {
    const t = card(), c = t.api.open({ url: 'https://example.com/' });
    t.frames();
    const id = t.calls[0][1];
    t.calls.length = 0;
    t.host.cb({ id, event: 'error', code: 'renderer-crashed' });
    t.frames();
    assert.equal(c.w.note.textContent, 'js.web.native.crashed');
    const target = 'https://example.org/new';
    if (op === 'reload') c.acts.find(a => a.icon === 'refresh-cw').run(c);
    else {
      c.w.bar.value = target;
      c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
    }
    t.frames();
    assert.deepEqual(t.calls.filter(([name]) => name !== 'place'), [op === 'reload' ? [op, id] : [op, id, target]]);
    assert.equal(c.w.note.hidden, true);
  }
});

test('the top relay routes crash codes only to the owning frame and forgets retired ids', () => {
  const r = relay(), first = r.shell(), second = r.shell();
  const received = [];
  for (const win of [first, second]) {
    r.host.open(win, 'same', 'https://example.com/', BOX, event => received.push([win === first, plain(event)]));
    r.frames();
  }
  const id = r.calls[0][1];
  const crash = { event: 'error', code: 'renderer-crashed' };
  r.emit({ id, ...crash });
  r.emit({ id, event: 'closed', reason: 'idle' });
  r.emit({ id, ...crash });
  assert.deepEqual(received, [
    [true, { id: 'same', ...crash }],
    [true, { id: 'same', event: 'closed', reason: 'idle' }],
  ]);
  assert.equal(r.host.count(), 1);
});

function meter(f) {
  const obs = [], rafs = [], n = { frames: 0, cancels: 0, geom: 0, obs };
  const { document: d, getComputedStyle: cs, requestAnimationFrame: rq, cancelAnimationFrame: cx } = f.ctx, mk = d.createElement;
  const track = e => (['getClientRects', 'getBoundingClientRect'].forEach(k => { const fn = e[k]; e[k] = function () { n.geom++; return fn.apply(this, arguments); }; }), e);
  d.createElement = t => track(mk(t));
  f.ctx.getComputedStyle = e => (n.geom++, cs(e));
  f.ctx.requestAnimationFrame = fn => (n.frames++, rafs.push(fn), rq(fn));
  f.ctx.cancelAnimationFrame = id => (n.cancels++, cx(id));
  f.ctx.ResizeObserver = class extends f.ctx.ResizeObserver {
    constructor(fn) { super(fn); obs.push(this); }
  };
  return { n, rafs, track, zero() { n.frames = n.cancels = n.geom = 0; f.calls.length = 0; } };
}

test('retired crashed card stops observer, frame, measure until Reload', () => {
  const t = card(), m = meter(t), c = t.api.open({ url: 'https://a.test/' }), O = m.n.obs, CR = 'renderer-crashed', eq = assert.deepEqual;
  t.frames();
  const id = t.calls[0][1], slot = c.body.children.at(-1);
  eq([O.length, O[0].targets.has(slot)], [1, true]);
  t.host.cb({ id, event: 'state', url: 'https://a.test/last' }); t.host.cb({ id, event: 'error', code: CR });
  m.zero(); slot.box = { left: 10, top: 12, right: 110, bottom: 62 }; t.resize(slot); t.frames();
  assert.ok(m.n.geom > 0);
  eq([t.calls, O[0].live], [[['place', id, { x: 10, y: 12, w: 100, h: 50 }]], true]);
  t.resize(slot);
  const staleRaf = m.rafs.at(-1);
  m.zero(); t.host.cb({ id, event: 'closed', reason: 'idle' });
  eq([O[0].live, t.pending(), m.n.cancels, c.w.ext.live()], [false, 0, 1, false]);
  eq(t.ctx.wsDashboardScroll.size, 0);
  assert.ok(['resize', 'pagehide'].every(k => !(t.docListeners[k]?.length || t.windowListeners[k]?.length)));
  assert.equal(c.w.note.textContent, 'js.web.native.crashed');
  m.zero(); t.frames(); t.WN.revive(); t.WN.frameHidden(true); t.WN.frameHidden(false);
  t.fireDoc('visibilitychange'); t.fireDoc('ws-page-visibility'); O[0].fn(); staleRaf();
  eq([m.n.frames, m.n.geom, t.pending(), t.calls.length], [0, 0, 0, 0]);
  c.acts.find(a => a.icon === 'refresh-cw').run(c);
  t.frames(); eq([O.length, O[1].targets.has(slot)], [2, true]);
  const opens = t.calls.filter(([op]) => op === 'open');
  eq([opens.length, opens[0][1] !== id, opens[0][2], c.w.note.hidden], [1, true, 'https://a.test/last', true]);
  t.resize(slot); t.frames();
  assert.ok(t.calls.some(([op, cid]) => op === 'place' && cid === opens[0][1]));
  c.w.ext.reload(); assert.equal(O.length, 2);
});

test('retired controller keeps peer frames and filters stale ids while hidden', () => {
  const f = frame(), m = meter(f), ev1 = [], O = m.n.obs, CR = 'renderer-crashed', eq = assert.deepEqual;
  const a = f.WN.attach(m.track(el()), e => ev1.push(e)), b = f.WN.attach(m.track(el()), () => {});
  a.start('https://a.test/a'); f.frames(); const cbA = f.host.cb;
  b.start('https://a.test/b'); f.frames(); const cbB = f.host.cb;
  const [idA, idB] = f.calls.filter(([op]) => op === 'open').map(x => x[1]);
  cbA({ id: idA, event: 'error', code: CR }); cbA({ id: idA, event: 'closed', reason: 'idle' });
  eq([O[0].live, f.pending()], [true, 1]);
  m.zero(); f.frames(); eq(f.calls.map(x => x[1]), [idB]);
  eq([O[0].targets.has(a.slot), O[0].targets.has(b.slot)], [false, true]);
  f.resize(b.slot); m.zero();
  cbB({ id: idB, event: 'error', code: CR }); cbB({ id: idB, event: 'closed', reason: 'evicted' });
  eq([O[0].live, f.pending(), m.n.cancels], [false, 0, 1]);
  f.ctx.document.hidden = true; m.zero(); ev1.length = 0; a.reload(); a.reload();
  eq([O.length, f.pending(), f.calls.length], [1, 0, 0]);
  for (const ev of [{ event: 'state', url: 'https://a.test/s' }, { event: 'error', code: CR }, { event: 'closed', reason: 'evicted' }]) cbA({ id: idA, ...ev });
  eq(ev1, []);
  f.ctx.document.hidden = false; f.fireDoc('visibilitychange'); f.frames();
  eq([O.length, O[1].targets.has(a.slot)], [2, true]);
  const opens = f.calls.filter(([op]) => op === 'open');
  eq([opens.length, opens[0][1] !== idA, opens[0][2], a.opened()], [1, true, 'https://a.test/a', true]);
});

// ---- browser.v2: the card's controls --------------------------------------------------------
const PAGE = 'https://example.com/a', LINK = 'https://example.org/link';
// native opens a web card on PAGE over the real relay. Its slot stands at box in the
// session frame; arrange lays the card out before the first measurement, by
// default wide enough for every button.
function native({ box = { left: 100, top: 50, right: 500, bottom: 250 }, arrange = toolbar, ...options } = {}) {
  const t = card({ v2: true, ...options }), c = t.api.open({ url: PAGE }), doc = t.ctx.document;
  const find = name => c.body.querySelector('.' + name), slot = find('wc-native-slot');
  slot.box = box;
  arrange?.(c, find);
  t.settle();
  const opened = t.lastOpen(), [, id, , , , key] = opened, say = event => t.page.emit({ id, ...event });
  t.page.calls.length = 0;
  return {
    t, c, doc, id, key, slot, find, say, opened,
    state: event => say({ event: 'state', url: PAGE, loading: false, zoomPercent: 100, ...event }),
    failed: event => say({ event: 'load-failed', url: PAGE, code: -105, description: 'ERR_NAME_NOT_RESOLVED', ...event }),
    sent: () => { t.settle(); return t.page.calls.splice(0); },
  };
}
const pageMenu = h => h.ctx.document.body.querySelector('.wc-context');
const item = (h, name) => pageMenu(h).querySelector('.wc-' + name);
const rightClick = event => ({
  event: 'context-menu', x: 30, y: 40, linkUrl: '', pageUrl: PAGE, selectionText: '', isEditable: false,
  canGoBack: false, canGoForward: false, ...event,
});
// Every listener a menu may leave behind, in the session frame and in the top page.
const watching = h => menuListeners(h).concat((h.page.docListeners.pointerdown || []).length, h.ctx.wsDashboardScroll.size);

test('one button reloads, stops and retries, and the globe turns into a spinner only for a page in view', () => {
  const n = native(), { reload } = n.c.w, status = n.find('wc-status');
  const shows = () => [reload.title, reload.getAttribute('aria-label'), status.getAttribute('data-loading')];
  const spinning = () => !!status.querySelector('.spin');
  assert.match(status.innerHTML, /globe/);
  assert.equal(spinning(), false);
  for (const [say, title, loading, op] of [
    [() => n.state({ loading: true }), 'js.web.native.stop', 'true', 'stop'],
    [() => n.state(), 'js.web.reload', 'false', 'reload'],
    [() => n.failed(), 'js.web.native.retry', 'false', 'reload'],
    [() => n.state({ loading: true }), 'js.web.native.stop', 'true', 'stop'],
  ]) {
    say();
    assert.deepEqual(shows(), [title, title, loading]);
    assert.equal(spinning(), loading === 'true');
    click(reload);
    assert.deepEqual(n.sent(), [[op, n.id]]);
  }
  assert.deepEqual([n.t.pending(), n.t.page.pending(), n.t.timers()], [0, 0, 0], 'a spinner asks for no script work');
  n.slot.rects = [];
  n.t.resize(n.slot);
  n.t.settle();
  assert.equal(status.getAttribute('data-loading'), 'false');
  assert.equal(spinning(), false, 'nothing spins out of view');
  n.slot.rects = [1];
  n.t.resize(n.slot);
  n.t.settle();
  assert.equal(spinning(), true, 'still loading when it comes back into view');
  n.state();
  assert.equal(spinning(), false);
  assert.match(status.innerHTML, /globe/);
  assert.equal(n.t.images.length, 0, 'no icon is fetched for the page');
});

test('a right click on Reload reloads past the cache, but not over Stop or Retry', () => {
  const n = native(), { reload } = n.c.w;
  const hard = () => {
    let taken = 0;
    reload.fire('contextmenu', { preventDefault() { taken++; }, stopPropagation() {} });
    return [taken, n.sent()];
  };
  n.state();
  assert.deepEqual(hard(), [1, [['hardReload', n.id]]]);
  n.state({ loading: true });
  assert.deepEqual(hard(), [0, []]);
  n.failed();
  assert.deepEqual(hard(), [0, []]);
});

test('a failed load is explained in the slot as plain text, with a guarded way out', () => {
  const n = native(), markup = '<img src=x onerror=alert(1)>';
  n.state();
  n.failed({ description: markup });
  const panel = n.find('wc-failure');
  assert.ok(panel.parentElement === n.slot);
  assert.equal(panel.getAttribute('role'), 'alert');
  assert.deepEqual(panel.children.map(e => e.textContent), [
    'js.web.native.load_failed', 'js.web.native.load_help', markup + ' (-105)', 'js.web.native.retry', 'js.web.native.system',
  ]);
  assert.ok(panel.children.every(e => e.innerHTML === ''));
  assert.deepEqual([n.c.w.note.hidden, n.c.w.ext.live()], [true, true], 'not a refusal: the card holds its view');
  click(panel.querySelector('.wc-system'));
  click(n.c.w.tab);
  assert.deepEqual(n.sent(), [['openExternal', n.id, PAGE], ['openExternal', n.id, PAGE]]);
  assert.deepEqual(n.t.opened, [], 'the dashboard opens nothing itself');
  for (const url of ['', 'file:///etc/hosts', 'javascript:alert(1)', 'http://localhost:5173/']) {
    n.failed({ url });
    assert.equal(n.slot.children.length, 1, 'one panel at a time');
    assert.deepEqual([n.find('wc-failure').querySelector('.wc-system').disabled, n.c.w.tab.disabled], [true, true], url || 'no address');
  }
});

test('a retry keeps the panel until the page is about to show, and a stopped one can be tried again', () => {
  const n = native(), panel = () => n.find('wc-failure'), retry = () => panel().querySelector('.wc-retry');
  n.state();
  n.say({ event: 'reveal', gen: 4 });
  n.say({ event: 'shown', gen: 4 });
  n.failed();
  for (const event of [{ event: 'shown', gen: 4 }, { event: 'reveal', gen: 4 }, { event: 'reveal', gen: 3 }]) n.say(event);
  assert.ok(panel(), 'words from before the failure dismiss nothing');
  click(retry());
  assert.deepEqual(n.sent(), [['reload', n.id]]);
  n.state({ loading: true });
  assert.equal(retry().disabled, true, 'under way');
  click(n.c.w.reload);
  assert.deepEqual(n.sent(), [['stop', n.id]]);
  // The shell ends a stopped retry with the last failure again.
  n.state();
  n.failed();
  assert.equal(retry().disabled, false);
  click(retry());
  n.state({ loading: true });
  n.say({ event: 'reveal', gen: 5 });
  assert.ok(!panel());
  assert.equal(n.c.w.reload.title, 'js.web.native.stop', 'the page shows and still loads');
  n.say({ event: 'shown', gen: 5 });
  n.state();
  assert.deepEqual([!!panel(), n.c.w.reload.title], [false, 'js.web.reload']);
});

test('a refusal and a crash speak in the note, never in the failure panel', () => {
  const n = native();
  n.state();
  n.say({ event: 'error', code: 'private_address' });
  assert.deepEqual([!!n.find('wc-failure'), n.c.w.note.textContent], [false, 'js.web.native.refused']);
  n.failed();
  n.say({ event: 'error', code: 'renderer-crashed' });
  assert.deepEqual([!!n.find('wc-failure'), n.c.w.note.textContent], [false, 'js.web.native.crashed']);
  n.failed();
  n.say(rightClick());
  assert.deepEqual([!!n.find('wc-failure'), !!pageMenu(n.t)], [false, false], 'a crashed page has no more to say');
});

// ---- folding ---------------------------------------------------------------------------------
// wide gives e a width, none while hidden, as a laid-out page would.
const wide = (e, width) => {
  e.width = width;
  e.getBoundingClientRect = () => ({ left: 0, top: 0, right: e.hidden ? 0 : e.width, bottom: 20, width: e.hidden ? 0 : e.width, height: 20 });
  return e;
};
const MORE = 28;
function toolbar(c, find) {
  const row = wide(find('wc-bar'), 600), chrome = find('wc-native');
  row.style = { columnGap: '6px', paddingLeft: '4px', paddingRight: '4px' };
  chrome.style = { columnGap: '2px' };
  c.w.bar.style = { fontSize: '12px' };
  const [badge, back, fwd] = [62, 28, 28].map((w, i) => wide(chrome.children.filter(e => !e.matches('.wc-status'))[i], w));
  wide(find('wc-status'), 20);
  wide(find('wc-more'), MORE);
  wide(find('wc-zoom-chip'), 46);
  for (const b of [c.w.reload, c.w.tab, c.w.pick, c.w.att]) if (b) wide(b, 28);
  if (c.hd) {
    wide(c.hd, 600).style = { columnGap: '8px', fontSize: '13px' };
    c.buttons.style = { columnGap: '4px' };
    for (const e of c.hd.children) if (e !== c.buttons) wide(e, { 'bc-ic': 16, 'bc-kind': 40 }[e.className] || 300);
  }
  return Object.assign(c, { row, badge, back, fwd });
}
const at = (n, box, width) => { box.width = width; n.t.resize(box); n.t.settle(); };

for (const [name, box, items, room, least] of [
  // The address keeps 10em, the title 8em, whatever is left standing beside them.
  ['address row', c => c.row, c => [c.badge, c.fwd, c.back], (w, shown) => w - 8 - 20 - MORE - 2 * 6 - shown.reduce((sum, e) => sum + e.width + 2, 0), 120],
  ['card header', c => c.hd, c => [c.w.att, c.w.pick, c.w.tab, c.w.reload],
    (w, shown) => w - 16 - 40 - 4 * 8 - shown.reduce((sum, e) => sum + e.width + 4, -4), 104],
]) {
  test('the ' + name + ' folds the least needed button first, keeps its text usable, and never flickers', () => {
    const n = native({ composer: true }), all = items(n.c), folded = new Map(), unfolded = new Map();
    n.state();
    n.t.settle();
    assert.ok(all.every(e => !e.hidden), 'a wide card shows them all');
    for (let w = 600; w >= 60; w--) {
      at(n, box(n.c), w);
      const shown = all.filter(e => !e.hidden);
      if (shown.length) assert.ok(room(w, shown) >= least, w + 'px leaves ' + room(w, shown));
      all.forEach((e, i) => { if (e.hidden && !folded.has(i)) folded.set(i, w); });
    }
    assert.deepEqual([...folded.keys()], all.map((_, i) => i), 'folded in the order of need');
    for (let w = 60; w <= 600; w++) {
      at(n, box(n.c), w);
      all.forEach((e, i) => { if (!e.hidden && !unfolded.has(i)) unfolded.set(i, w); });
    }
    assert.deepEqual([...unfolded.keys()], all.map((_, i) => i).reverse(), 'and back in reverse');
    all.forEach((_, i) => assert.ok(unfolded.get(i) - folded.get(i) >= MORE / 2, 'button ' + i + ' needs clear room to return'));
    assert.deepEqual([n.t.pending(), n.t.page.pending()], [0, 0]);
  });
}

test('a card without a header of its own folds every button of its one row', () => {
  const t = card({ v2: true }), body = t.ctx.document.body.appendChild(t.ctx.document.createElement('div'));
  const c = t.api.mountGlobal({ id: 'g1', body, data: { url: PAGE } }).card, find = name => body.querySelector('.' + name);
  toolbar(c, find);
  t.settle();
  const n = { t }, all = [c.w.tab, c.badge, c.fwd, c.back, c.w.reload], order = [];
  for (let w = 600; w >= 60; w--) {
    at(n, c.row, w);
    for (const e of all) if (e.hidden && !order.includes(e)) order.push(e);
  }
  assert.deepEqual(order.map(e => all.indexOf(e)), [0, 1, 2, 3, 4]);
  assert.equal(find('wc-more').hidden, false, 'the way to the folded ones stays');
});

test('a folded button works from the overflow menu, under its name and state of the moment', () => {
  const n = native(), more = n.find('wc-more'), menu = n.find('wc-overflow');
  const entry = name => menu.querySelector('.wc-' + name), run = name => {
    click(more);
    click(entry(name));
    assert.equal(menu.hidden, true, name + ' closes the menu');
    return n.sent();
  };
  n.state({ canGoBack: true });
  n.t.settle();
  assert.deepEqual(['back', 'forward', 'reload'].map(name => entry(name).hidden), [true, true, true], 'nothing is offered twice');
  assert.deepEqual(run('hard-reload'), [['hardReload', n.id]]);
  assert.deepEqual(run('system'), [['openExternal', n.id, PAGE]]);
  at(n, n.c.row, 100);
  at(n, n.c.hd, 100);
  assert.deepEqual(['back', 'forward', 'reload'].map(name => [entry(name).hidden, entry(name).disabled]), [[false, false], [false, true], [false, false]]);
  assert.deepEqual(run('back'), [['back', n.id]]);
  assert.deepEqual([entry('reload').textContent, run('reload')], ['js.web.reload', [['reload', n.id]]]);
  n.state({ loading: true });
  assert.deepEqual([entry('reload').textContent, run('reload')], ['js.web.native.stop', [['stop', n.id]]]);
  n.failed();
  assert.deepEqual([entry('reload').textContent, run('reload')], ['js.web.native.retry', [['reload', n.id]]]);
});

test('folding hands the focus of a button that goes away to the overflow button, in both directions', () => {
  const n = native(), more = n.find('wc-more');
  n.state({ canGoBack: true });
  n.t.settle();
  n.c.back.focus();
  focusOn(n.doc, n.c.back);
  at(n, n.c.row, 100);
  focusOn(n.doc, more);
  click(more);
  n.find('wc-overflow').querySelector('.wc-back').focus();
  at(n, n.c.row, 600);
  focusOn(n.doc, more);
});

test('a view without card actions keeps to its zoom steps', () => {
  const h = connected(), c = h.view();
  c.say({ event: 'state', url: 'https://example.com/', loading: true, zoomPercent: 100 });
  assert.deepEqual(part(c, 'wc-overflow').children.map(e => e.className), ['wc-zoom-stepper']);
});

// ---- the address, the mode ---------------------------------------------------------------------
test('focus-address selects the address of a card in view and closes its menus', () => {
  const n = native(), bar = n.c.w.bar;
  n.state();
  click(n.find('wc-more'));
  n.say({ event: 'focus-address' });
  focusOn(n.doc, bar);
  assert.deepEqual([bar.selected, n.find('wc-overflow').hidden], [1, true]);
  bar.blur();
  n.slot.rects = [];
  n.t.resize(n.slot);
  n.t.settle();
  n.say({ event: 'focus-address' });
  assert.ok(n.doc.activeElement !== bar, 'a card out of view takes no focus');
});

test('a move to a loopback page gives the plain card back whole and leaves no key behind', () => {
  for (const [name, arrange, want] of [
    ['live', () => {}, n => ['close', n.id]],
    ['evicted', n => n.say({ event: 'closed', reason: 'evicted' }), n => ['discard', n.key]],
  ]) {
    const n = native(), go = url => {
      n.c.w.bar.value = url;
      n.c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
    };
    n.state({ loading: true });
    at(n, n.c.row, 100);
    at(n, n.c.hd, 100);
    n.failed();
    arrange(n);
    n.sent();
    go('http://localhost:5173/x');
    assert.deepEqual(n.sent(), [want(n)], name);
    assert.deepEqual(['wc-status', 'wc-zoom', 'wc-failure'].map(cls => !!n.find(cls)), [false, false, false], name);
    const { reload, tab } = n.c.w;
    assert.deepEqual([reload.hidden, tab.hidden, reload.title, tab.title], [false, false, 'js.web.reload', 'js.web.tab'], name);
    assert.equal(n.t.page.host.count(), 0);
    let taken = 0;
    reload.fire('contextmenu', { preventDefault() { taken++; }, stopPropagation() {} });
    assert.deepEqual([taken, reload.listeners.contextmenu.length], [0, 0], 'the proxied page has no hard reload');
    const initial = n.t.posts.shift(), instance = initial.body.card_instance_id;
    assert.match(instance, /^[a-zA-Z0-9_-]{1,128}$/);
    initial.done(true, { id: 'abc', kind: 'dev', base: 'http://localhost:5173', path: '/x' });
    click(reload);
    click(tab);
    assert.deepEqual(n.t.posts.map(p => [p.route, p.body]), [['web', { url: 'http://localhost:5173/x', card_instance_id: instance }]]);
    assert.deepEqual(n.t.opened, [['http://localhost:5173/x', '_blank', 'noopener']]);
    assert.deepEqual(n.sent(), []);
    // Back off this machine: one set of controls, and a key that never met the old page.
    go(PAGE);
    n.t.settle();
    const [, , url, , , key] = n.t.lastOpen();
    assert.equal(url, PAGE);
    assert.notEqual(key, n.key);
    assert.deepEqual(['.wc-status', '.wc-zoom'].map(sel => [n.find('wc-native'), n.c.row].flatMap(e => e.children).filter(e => e.matches(sel)).length), [1, 1]);
  }
});

test('a shell or a preload that knows only v1 gets v1 words and draws nothing new', () => {
  for (const [name, shell] of [['new host, old preload', { v2: true, oldPreload: true }], ['no declaration, new preload', { v2: false }]]) {
    const n = native({ shell, arrange: null });
    assert.deepEqual([n.opened.length, n.key], [5, undefined], name + ': no key, no cover');
    n.state({ loading: true });
    n.failed();
    n.say(rightClick({ linkUrl: LINK }));
    for (const event of ['focus', 'focus-address']) n.say({ event });
    for (const [gen, event] of ['snapshot', 'reveal', 'shown', 'snapshot-cleared'].entries()) n.say({ event, gen: gen + 1, dataUrl: jpeg(1) });
    assert.deepEqual([...['wc-status', 'wc-zoom', 'wc-failure', 'wc-snapshot'].map(n.find), pageMenu(n.t)].map(Boolean), Array(5).fill(false), name);
    assert.ok(n.doc.activeElement !== n.c.w.bar);
    click(n.c.w.reload);
    assert.deepEqual(n.sent(), [['reload', n.id]], name + ': Reload stays Reload');
    n.slot.box = { left: 110, top: 50, right: 500, bottom: 250 };
    n.t.resize(n.slot);
    assert.deepEqual(n.sent(), [['bounds', n.id, { x: 310, y: 150, w: 390, h: 200 }]]);
    n.t.attrs.add('data-lifted');
    n.t.mutate(undefined, 'data-lifted');
    assert.deepEqual(n.sent(), [['visible', n.id, false]], name + ': a popover hides it');
    click(n.c.w.tab);
    assert.deepEqual(n.t.opened, [[PAGE, '_blank', 'noopener']]);
  }
});

// ---- the page's own menu --------------------------------------------------------------------------
test('the page menu covers its card once, however long it stays, and uncovers it when it goes', async () => {
  const n = native(), h = n.t;
  n.state();
  const before = watching(h);
  n.say(rightClick());
  assert.ok(pageMenu(h).parentElement === n.doc.body, 'a portal, outside every clip of the card');
  assert.equal(pageMenu(h).getAttribute('role'), 'menu');
  assert.deepEqual(n.sent(), [['cover', n.id, true]]);
  n.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  assert.deepEqual(n.sent(), [['snapshotReady', n.id, 1]]);
  h.resize(n.slot);
  h.fireWindow('resize');
  assert.deepEqual([n.sent(), h.images.length, h.pending(), h.page.pending(), h.timers()], [[], 1, 0, 0, 0], 'one still, then rest');
  click(item(h, 'reload'));
  assert.deepEqual([!!pageMenu(h), n.sent()], [false, [['reload', n.id], ['cover', n.id, false]]]);
  assert.deepEqual(watching(h), before);
});

test('the page menu offers only what the shell allows and never repeats the page\'s text', () => {
  const n = native(), h = n.t, text = '<img src=x onerror=alert(1)>';
  const offered = event => {
    n.say(rightClick(event));
    return pageMenu(h).children.filter(b => !b.disabled).map(b => b.className.replace('wc-', '')).join(' ');
  };
  n.state();
  assert.equal(offered({}), 'reload copy-page');
  assert.equal(offered({ canGoBack: true, canGoForward: true }), 'back forward reload copy-page');
  assert.equal(offered({ selectionText: text }), 'reload copy copy-page');
  assert.equal(offered({ isEditable: true }), 'reload paste copy-page');
  assert.equal(offered({ isEditable: true, selectionText: text, linkUrl: LINK + '?' + text }),
    'reload copy cut paste copy-link open-link open-link-system copy-page');
  assert.ok(pageMenu(h).children.every(b => b.innerHTML === '' && b.textContent.startsWith('js.web.') && b.getAttribute('role') === 'menuitem'));
  for (const linkUrl of ['javascript:alert(1)', 'file:///etc/hosts', 'http://localhost:5173/', undefined]) {
    assert.equal(offered({ linkUrl, pageUrl: linkUrl }), 'reload', String(linkUrl));
  }
  assert.equal(n.doc.body.children.filter(e => e.matches('.wc-context')).length, 1, 'a new menu takes the place of the last');
});

test('each command of the page menu closes it, then reaches the card it was opened on', () => {
  for (const [name, want] of [
    ['back', ['back']], ['forward', ['forward']], ['copy', ['edit', 'copy']], ['cut', ['edit', 'cut']], ['paste', ['edit', 'paste']],
    ['open-link', ['navigate', LINK]], ['open-link-system', ['openExternal', LINK]],
  ]) {
    const n = native();
    n.state();
    n.say(rightClick({ linkUrl: LINK, selectionText: 'word', isEditable: true, canGoBack: true, canGoForward: true }));
    n.sent();
    const button = item(n.t, name);
    click(button);
    button.fire('click');
    const [op, ...rest] = want;
    assert.deepEqual([!!pageMenu(n.t), n.sent()], [false, [[op, n.id, ...rest], ['cover', n.id, false]]], name);
    assert.deepEqual([n.t.opened, n.t.copied], [[], []], name);
  }
});

test('copying an address goes through the dashboard\'s clipboard and says when it failed', async () => {
  const n = native(), h = n.t, note = n.c.w.note, copy = name => {
    n.say(rightClick({ linkUrl: LINK }));
    click(item(h, name));
  };
  n.state();
  copy('copy-link');
  copy('copy-page');
  assert.deepEqual([h.copied, note.hidden], [[LINK, PAGE], true]);
  let refused;
  h.ctx.navigator.clipboard.writeText = () => (refused = Promise.reject(new Error('denied')));
  copy('copy-link');
  await refused.catch(() => {});
  assert.equal(note.textContent, 'js.web.native.copy_failed');
  h.advance(6000);
  assert.equal(note.hidden, true);
  h.ctx.navigator.clipboard = undefined;
  copy('copy-page');
  assert.equal(note.textContent, 'js.web.native.copy_failed');
});

test('the keyboard walks the usable entries of the page menu and Escape gives the page its focus back', () => {
  const n = native(), h = n.t, taken = [];
  const key = (key, isComposing = false) => h.fireDoc('keydown', n.doc.activeElement, {
    key, isComposing, preventDefault: () => taken.push('default'), stopPropagation: () => taken.push('propagation'),
  });
  n.state();
  n.say(rightClick({ canGoForward: true, isEditable: true }));
  n.sent();
  const [forward, reload, paste, last] = ['forward', 'reload', 'paste', 'copy-page'].map(name => item(h, name));
  focusOn(n.doc, forward, 'the first one that works');
  for (const [name, want] of [
    ['ArrowDown', reload], ['ArrowDown', paste], ['ArrowDown', last], ['ArrowDown', forward], ['ArrowUp', last], ['Home', forward], ['End', last],
  ]) {
    key(name);
    focusOn(n.doc, want, name);
  }
  taken.length = 0;
  key('a');
  key('Escape', true);
  assert.deepEqual([!!pageMenu(h), taken], [true, []], 'other keys and an IME\'s Escape pass by');
  key('Escape');
  assert.deepEqual([!!pageMenu(h), taken], [false, ['default', 'propagation']]);
  assert.deepEqual(n.sent(), [['edit', n.id, 'focus'], ['cover', n.id, false]]);
});

for (const [name, leave] of [
  ['a press elsewhere in the session frame', n => n.t.fireDoc('pointerdown', n.slot)],
  ['a press in the top page', n => n.t.page.fireDoc('pointerdown')],
  ['focus elsewhere', n => n.t.fireDoc('focusin', n.c.w.bar)],
  ['the window losing focus', n => n.t.fireWindow('blur')],
  ['focus in a native page', n => n.say({ event: 'focus' })],
  ['a scroll that moves the card', n => n.t.fireDoc('scroll', n.c.body)],
  ['another address', n => n.state({ url: 'https://example.com/b' })],
  ['a load that starts', n => n.state({ loading: true })],
  ['a page that went away', n => n.say({ event: 'snapshot-cleared', gen: 9 })],
  ['a failed load', n => n.failed()],
  ['a crash', n => n.say({ event: 'error', code: 'renderer-crashed' })],
  ['eviction', n => n.say({ event: 'closed', reason: 'evicted' })],
  ['the card leaving the view', n => { n.slot.rects = []; n.t.resize(n.slot); n.t.settle(); }],
  ['a hidden session frame', n => n.t.WN.frameHidden(true)],
  ['the card closing', n => n.t.kinds.web.close(n.c)],
  ['the page unloading', n => n.t.fireWindow('pagehide')],
]) {
  test(name + ' takes the page menu down with all it listened to, and no focus goes to the card', () => {
    const n = native(), h = n.t;
    n.state();
    n.say(rightClick());
    n.sent();
    h.fireDoc('pointerdown', item(h, 'reload'));
    h.fireDoc('scroll', pageMenu(h));
    h.fireDoc('scroll', el());
    assert.ok(pageMenu(h), 'a press or scroll in the menu, or a scroll elsewhere, leaves it');
    leave(n);
    assert.ok(!pageMenu(h));
    assert.deepEqual(watching(h).slice(0, 5), [0, 0, 0, 0, 0]);
    assert.ok(h.ctx.wsDashboardScroll.size <= 1, 'at most the geometry listens to scroll');
    const calls = n.sent();
    assert.ok(!calls.some(([op]) => op === 'edit'), JSON.stringify(calls));
    assert.ok(!calls.some(([op, , value]) => op === 'cover' && value), 'not covered again');
    assert.deepEqual([h.pending(), h.page.pending()], [0, 0]);
  });
}

test('a card whose menu went while it was out of view comes back uncovered', () => {
  const n = native();
  n.state();
  n.say(rightClick());
  assert.deepEqual(n.sent(), [['cover', n.id, true]]);
  n.slot.rects = [];
  n.t.resize(n.slot);
  assert.deepEqual(n.sent(), [['visible', n.id, false]]);
  n.slot.rects = [1];
  n.t.resize(n.slot);
  assert.deepEqual(n.sent(), [['bounds', n.id, { x: 300, y: 150, w: 400, h: 200 }], ['cover', n.id, false], ['visible', n.id, true]]);
});

test('going into a card of another session frame closes the menu here, without telling what was clicked there', () => {
  for (const event of [{ event: 'focus' }, { event: 'focus-address' }, rightClick({ selectionText: 'private' })]) {
    const h = connected(), here = h.view(), other = connected({ page: h.page }), there = other.view();
    here.say(rightClick());
    h.settle();
    there.say(event);
    assert.ok(!pageMenu(h), event.event);
    assert.equal(!!pageMenu(other), event.event === 'context-menu');
  }
  const r = relay({ v2: true }), heard = [[], []];
  heard.forEach((list, i) => r.host.open(r.shell(), 'c1', PAGE, BOX, ev => list.push(plain(ev)), 'key' + i, false));
  r.frames();
  r.emit({ id: r.calls[1][1], ...rightClick({ selectionText: 'private' }) });
  assert.deepEqual(heard[0], [{ id: 'c1', event: 'focus' }]);
  assert.equal(heard[1][0].selectionText, 'private');
});

test('the page menu opens at the pointer and stays inside the part of the frame that shows', () => {
  const place = (box, pointer, frameBox) => {
    const h = connected();
    Object.assign(h.ctx, { innerWidth: 800, innerHeight: 600 });
    if (frameBox) h.frameElement.box = frameBox;
    const c = h.view({ box });
    c.say(rightClick(pointer));
    const menu = pageMenu(h);
    menu.box = { left: 0, top: 0, right: 160, bottom: 220 };
    const read = () => {
      h.settle();
      return Object.fromEntries(menu.style.cssText.split(';').map(rule => rule.split(':')).map(([k, v]) => [k, parseFloat(v)]));
    };
    return { h, c, read };
  };
  const card = { left: 100, top: 50, right: 500, bottom: 250 };
  assert.deepEqual(place(card, {}).read(), { 'max-width': 792, 'max-height': 592, left: 130, top: 90 });
  const corner = place({ left: 500, top: 400, right: 790, bottom: 590 }, { x: 280, y: 180 }).read();
  assert.deepEqual([corner.left, corner.top], [636, 376], '4px off the lower right corner');
  // A half-size frame the window cuts on the left: the native view, and so its
  // pointer, starts at the cut, 200px into the frame.
  const half = { left: -100, top: 100, width: 400, height: 300 };
  const scaled = place(card, { x: 10, y: 20 }, half);
  assert.deepEqual(scaled.read(), { 'max-width': 592, 'max-height': 592, left: 220, top: 90 });
  scaled.h.frameElement.box = { ...half, left: -150 };
  scaled.h.page.resize(scaled.h.frameElement);
  assert.equal(scaled.read().left, 320, 'it follows the frame');
  assert.equal(place(card, { x: 0, y: 20 }, half).read().left, 204, 'not under the cut');
});

// ---- both schedulers ----------------------------------------------------------------------------------
test('a still cut by the top page keeps its place until the top page has measured again', async () => {
  const h = connected();
  h.frameElement.box = { left: -150, top: 100, width: 800, height: 600 };
  const c = h.view();
  c.say({ event: 'snapshot', gen: 1, dataUrl: jpeg(1) });
  await decoded(h.images[0]);
  h.settle();
  const still = c.slot.children[0], was = still.style.cssText;
  assert.match(was, /^left:12\.5%;.*width:87\.5%/);
  c.slot.box = { left: 50, top: 50, right: 450, bottom: 250 };
  h.resize(c.slot);
  h.frames();
  assert.equal(still.style.cssText, was, 'the session frame alone does not know the cut');
  h.settle();
  assert.match(still.style.cssText, /^left:25%;.*width:75%/);
});

test('closed cards leave nothing in either scheduler, observer or listener', async () => {
  const h = connected(), residents = () => [h, h.page].map(side => plain(side.ctx.wsLayoutScheduler.residency()));
  const cards = [0, 1, 2].map(i => h.view({ box: { left: 100, top: 50 + 200 * i, right: 500, bottom: 200 + 200 * i } }));
  for (const [i, c] of cards.entries()) {
    c.say({ event: 'state', url: 'https://example.com/', zoomPercent: 125 });
    c.say(rightClick());
    c.say({ event: 'snapshot', gen: i + 1, dataUrl: jpeg(i) });
    await decoded(h.images[i]);
    h.settle();
    assert.deepEqual(c.stills(), [jpeg(i)]);
  }
  const none = { owners: 0, keys: 0 };
  assert.deepEqual(residents(), [none, none], 'at rest');
  for (const c of cards) c.v.stop(true);
  h.settle();
  assert.deepEqual(residents(), [none, none]);
  assert.deepEqual([h, h.page].map(side => [side.observers.some(o => o.live), side.ctx.wsDashboardScroll.size, side.timers(), side.pending()]),
    [[false, 0, 0, 0], [false, 0, 0, 0]]);
  assert.deepEqual([!!pageMenu(h), h.page.host.count(), ...cards.map(c => c.stills().length)], [false, 0, 0, 0, 0]);
  assert.ok(!h.page.calls.some(([op]) => op === 'discard'), 'a live close needs no discard');
});
