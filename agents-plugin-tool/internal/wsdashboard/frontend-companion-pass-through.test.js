const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { probeRailPassThrough } = require('./testdata/companion-pass-through-probe.cjs');

function probe({ body, links, current = false, rows = [{ rid: 'gamma02', links, current }], blocked = [] }, options = {}) {
  const rect = (left, top, width, height) => ({ left, top, width, height, right: left + width, bottom: top + height });
  const allAnchors = [];
  const elements = rows.map(spec => {
    const row = {
      dataset: { rid: spec.rid }, classList: { contains: () => spec.current },
      getBoundingClientRect: () => rect(0, Math.min(...spec.links.map(b => b[1])), 280, 40),
      querySelectorAll: () => anchors
    };
    const anchors = spec.links.map(bounds => ({
      tagName: 'A', getBoundingClientRect: () => rect(...bounds),
      getAttribute: () => '/s/' + spec.rid,
      closest(sel) { return sel === '.rs' ? row : sel === 'a[href]' ? this : null; }
    }));
    allAnchors.push(...anchors);
    return row;
  });
  const inside = (x, y, r) => x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
  const document = {
    getElementById: id => id === 'rlist'
      ? { querySelectorAll: () => elements, scrollHeight: 600, clientHeight: 200, scrollTop: 140 }
      : { getBoundingClientRect: () => rect(0, 100, 280, 200) },
    querySelector: () => ({ getBoundingClientRect: () => rect(60, 260, 160, 40) }),
    elementFromPoint(x, y) {
      if (blocked.some(bounds => inside(x, y, rect(...bounds)))) return { closest: () => null };
      return allAnchors.find(link => inside(x, y, link.getBoundingClientRect()));
    }
  };
  return vm.runInNewContext('(' + probeRailPassThrough.toString() + ')(options)', {
    document, options, window: { WsCompanion: { debugStage: () => ({ projectedBounds: body, hitBox: { x: 0, y: 100 } }) } }
  });
}

test('companion pass-through probe finds trailing navigation when the intrinsic name link is covered', () => {
  const p = probe({ body: { viewportX: 0, viewportY: 105, width: 200, height: 180 }, links: [[24, 110, 120, 28], [144, 110, 126, 28]] });
  assert.equal(p.hitOk, true);
  assert.ok(p.probePt.x > 204, 'the safe point lies outside the projected body');
  assert.equal(p.targetRid, 'gamma02');
});

test('companion pass-through probe checks link edges above the body when its center is covered', () => {
  const p = probe({ body: { viewportX: 0, viewportY: 124, width: 280, height: 150 }, links: [[24, 110, 240, 28]] });
  assert.equal(p.hitOk, true);
  assert.ok(p.probePt.y < 120);
});

test('companion pass-through probe refuses a covered link and the already-selected row', () => {
  const args = { body: { viewportX: 0, viewportY: 100, width: 280, height: 200 }, links: [[24, 110, 240, 28]] };
  assert.equal(probe(args).hitOk, false);
  assert.equal(probe({ ...args, body: null, current: true }).hitOk, false);
});

test('companion pass-through probe keeps the narrow clear strip just above the head eligible', () => {
  const p = probe({ body: { viewportX: 28, viewportY: 112, width: 225, height: 233 }, links: [[24, 99, 240, 28]],
    blocked: [[254, 100, 26, 100]] });
  assert.equal(p.hitOk, true);
  assert.ok(p.probePt.y >= 102 && p.probePt.y < 108, 'samples the slot top strip excluded by the old ten-pixel inset');
  assert.ok(p.probePt.x < 254, 'does not select the action button on the right');
});

test('companion pass-through probe remeasures hovered anchors and rejects the replaced link pixels', () => {
  const body = { viewportX: 0, viewportY: 100, width: 200, height: 200 };
  const parked = probe({ body, links: [[144, 110, 126, 28]] });
  assert.equal(parked.hitOk, true);
  const hovered = probe({ body, links: [[144, 110, 42, 28]], blocked: [[190, 110, 80, 28]] }, { rid: 'gamma02' });
  assert.equal(hovered.hitOk, false, 'the parked link point is now an action button');
  assert.equal(hovered.links[0].width, 42, 'diagnostics show actual hovered link geometry');
});

test('companion pass-through probe gives later rows candidates without an early global cap', () => {
  const rows = Array.from({ length: 8 }, (_, i) => ({ rid: 'gamma' + i, links: [[20, 105 + i * 14, 250, 12]] }));
  const args = { body: { viewportX: 0, viewportY: 100, width: 200, height: 200 }, rows };
  const all = probe(args);
  assert.equal(new Set(all.candidates.map(p => p.rid)).size, 8);
  const last = probe(args, { rid: 'gamma7' });
  assert.equal(last.targetRid, 'gamma7');
  assert.ok(last.candidates.every(p => p.rid === 'gamma7'));
});
