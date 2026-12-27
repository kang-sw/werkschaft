'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { TARGET, deriveSecondaryCrop, compareSecondaryCrop } = require('./acceptance/window-camera-geometry.cjs');

const MAIN_REQ = { width: 1100, height: 720 };
const SEC_REQ = { width: 720, height: 720 };
const win = (width, height, scaleFactor, requested) => ({ contentBounds: { width, height }, scaleFactor, requested });
const measuredOf = d => ({
  secondaryViewport: { ...d.secondaryViewport }, mainViewport: [...d.mainViewport],
  rect: { ...d.rect }, size: [...d.size],
});

test('macOS scale 2 at zoom 1.25 is exact and pins the Owner-decided values', () => {
  const d = deriveSecondaryCrop({ main: win(1100, 720, 2, MAIN_REQ), secondary: win(720, 720, 2, SEC_REQ), zoom: 1.25 });
  assert.equal(d.exact, true);
  assert.equal(d.tolerance, 0);
  assert.deepEqual(d.secondaryViewport, { width: 576, height: 576 });
  assert.deepEqual(d.mainViewport, [880, 576]);
  assert.deepEqual(d.drag, [192, 96, 320, 160]);
  assert.deepEqual(d.rect, { x: 40, y: 96, width: 128, height: 64 });
  assert.equal(d.density, 2.5);
  assert.deepEqual(d.size, [128 * 2.5, 64 * 2.5]);
  assert.deepEqual(compareSecondaryCrop(d, {
    secondaryViewport: { width: 576, height: 576 }, mainViewport: [880, 576],
    rect: { x: 40, y: 96, width: 128, height: 64 }, size: [320, 160],
  }), []);
});

test('exact mode has zero tolerance', () => {
  const d = deriveSecondaryCrop({ main: win(1100, 720, 2, MAIN_REQ), secondary: win(720, 720, 2, SEC_REQ), zoom: 1.25 });
  const good = measuredOf(d);
  assert.deepEqual(compareSecondaryCrop(d, good), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, rect: { ...good.rect, x: good.rect.x + 1 } }), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, secondaryViewport: { width: 577, height: 576 } }), []);
});

for (const dip of [{ w: 902 / 1.25, h: 903 / 1.25, name: 'fractional DIP' }, { w: 722, h: 722, name: 'integer-rounded DIP' }]) {
  test(`Windows 125% (${dip.name}) is inexact with tolerance 1`, () => {
    const d = deriveSecondaryCrop({
      main: win(1377 / 1.25, 903 / 1.25, 1.25, MAIN_REQ), secondary: win(dip.w, dip.h, 1.25, SEC_REQ), zoom: 1.25,
    });
    assert.equal(d.exact, false);
    assert.equal(d.tolerance, 1);
    const problems = compareSecondaryCrop(d, { ...measuredOf(d), secondaryViewport: { width: 577, height: 578 } });
    assert.deepEqual(problems.filter(p => p.startsWith('secondary viewport')), []);
  });
}

test('Windows 125% accepts the derived values and rejects 2 px drift', () => {
  const d = deriveSecondaryCrop({
    main: win(1377 / 1.25, 903 / 1.25, 1.25, MAIN_REQ), secondary: win(902 / 1.25, 903 / 1.25, 1.25, SEC_REQ), zoom: 1.25,
  });
  const good = measuredOf(d);
  assert.deepEqual(compareSecondaryCrop(d, good), []);
  assert.deepEqual(compareSecondaryCrop(d, { ...good, rect: { ...good.rect, x: good.rect.x + 1 } }), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, rect: { ...good.rect, x: good.rect.x + 2 } }), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, rect: { ...good.rect, y: good.rect.y - 2 } }), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, size: [good.size[0] + 2 * d.density, good.size[1]] }), []);
  assert.notDeepEqual(compareSecondaryCrop(d, { ...good, size: [good.size[0], good.size[1] - 2 * d.density] }), []);
});

for (const sf of [1, 1.5]) {
  test(`Windows scale ${sf} unclamped is exact`, () => {
    const d = deriveSecondaryCrop({ main: win(1100, 720, sf, MAIN_REQ), secondary: win(720, 720, sf, SEC_REQ), zoom: 1.25 });
    assert.equal(d.exact, true);
    assert.equal(d.main.clamped, false);
    assert.equal(d.secondary.clamped, false);
    assert.deepEqual(d.drag, [192, 96, 320, 160]);
    assert.deepEqual(d.rect, { x: 40, y: 96, width: 128, height: 64 });
    assert.equal(d.density, sf * 1.25);
    assert.deepEqual(d.size, [128 * d.density, 64 * d.density]);
  });
}

test('work-area clamp follows the clamped bounds and still covers the target', () => {
  const d = deriveSecondaryCrop({ main: win(1100, 640, 1.5, MAIN_REQ), secondary: win(720, 640, 1.5, SEC_REQ), zoom: 1.25 });
  assert.equal(d.main.clamped, true);
  assert.equal(d.secondary.clamped, true);
  assert.equal(d.secondaryViewport.height, 512);
  const [x1, y1, x2, y2] = d.drag;
  assert(x2 > x1 && y2 > y1);
  assert(x1 >= d.content.x && y1 >= d.content.y);
  assert(x2 <= d.content.x + d.content.width && y2 <= d.content.y + d.content.height);
  assert(d.rect.x <= TARGET.x && d.rect.y <= TARGET.y);
  assert(d.rect.x + d.rect.width >= TARGET.x + TARGET.width && d.rect.y + d.rect.height >= TARGET.y + TARGET.height);
});

test('invalid inputs throw TypeError', () => {
  const ok = { main: win(1100, 720, 2, MAIN_REQ), secondary: win(720, 720, 2, SEC_REQ), zoom: 1.25 };
  assert.throws(() => deriveSecondaryCrop({ ...ok, zoom: 0 }), TypeError);
  assert.throws(() => deriveSecondaryCrop({ ...ok, secondary: { contentBounds: { width: 720, height: 720 } } }), TypeError);
  assert.throws(() => deriveSecondaryCrop({ ...ok, main: { contentBounds: { width: 1100, height: 720 } } }), TypeError);
});
