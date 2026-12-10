import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const assets = new URL('../../internal/wsdashboard/assets/', import.meta.url);
function block(name: string, from: string, to: string) {
  const src = readFileSync(new URL(name, assets), 'utf8');
  return src.slice(src.indexOf(from), src.indexOf(to));
}
function fixture() {
  const now = Date.UTC(2026, 11, 7, 12), span = 3600000;
  let frames = 0, cancelled = 0;
  const env = vm.createContext({
    Date: class extends Date { static override now() { return now; } },
    window: {}, lkTipHide() {}, lkRenderTimeline() {},
    requestAnimationFrame() { return ++frames; },
    cancelAnimationFrame() { cancelled++; },
    lk: { open: true, span, follow: false, start: now - 10 * span, raf: 0, fling: null,
      E: { ticks: { getBoundingClientRect: () => ({ left: 0, width: 1000 }) } } },
  });
  vm.runInContext(block('dashboard-locks.js', '// --- lk pure helpers', '// --- end lk pure helpers'), env);
  vm.runInContext(block('dashboard-locks-view.js', '// --- view gestures', '// --- end view gestures'), env);
  function wheel(extra: Record<string, unknown>) {
    const e = { deltaX: 0, deltaY: 0, deltaMode: 0, ctrlKey: false, metaKey: false,
      shiftKey: false, clientX: 500, prevented: false, preventDefault() { this.prevented = true; }, ...extra };
    env.lkOnWheel(e);
    return e;
  }
  return { env, wheel, now, span, get frames() { return frames; }, get cancelled() { return cancelled; } };
}

test('horizontal wheel pans in web scroll direction and cancels pointer fling', () => {
  const f = fixture(), before = f.env.lk.start;
  f.env.lk.fling = { raf: 7 };
  assert.equal(f.wheel({ deltaX: -120 }).prevented, true);
  assert.equal(f.env.lk.start, before - 120 / 1000 * f.span);
  assert.equal(f.env.lk.fling, null);
  assert.equal(f.cancelled, 1);
  assert.equal(f.frames, 1);
  f.wheel({ deltaX: 120 });
  assert.equal(f.env.lk.start, before);
  assert.equal(f.frames, 1, 'wheel burst schedules one paint');
});

test('Shift wheel and macOS pre-swapped Shift wheel pan exactly once', () => {
  for (const delta of [{ deltaX: 0, deltaY: 120 }, { deltaX: 120, deltaY: 0 }, { deltaX: 120, deltaY: 120 }]) {
    const f = fixture(), before = f.env.lk.start;
    assert.equal(f.wheel({ shiftKey: true, ...delta }).prevented, true);
    assert.equal(f.env.lk.start, before + 120 / 1000 * f.span);
  }
});

test('vertical-dominant and equal diagonal wheel keep native vertical scrolling', () => {
  for (const deltaX of [0, 10, 120]) {
    const f = fixture(), before = f.env.lk.start;
    assert.equal(f.wheel({ deltaX, deltaY: 120 }).prevented, false);
    assert.equal(f.env.lk.start, before);
    assert.equal(f.frames, 0);
  }
  const f = fixture(), before = f.env.lk.start;
  assert.equal(f.wheel({ deltaX: 120, deltaY: 10 }).prevented, true);
  assert.equal(f.env.lk.start, before + 120 / 1000 * f.span);
});

test('pixel, line and page deltas use the same timeline pixel conversion', () => {
  for (const [deltaMode, deltaX, pixels] of [[0, 32, 32], [1, 2, 32], [2, 1, 1000]]) {
    const f = fixture(), before = f.env.lk.start;
    f.wheel({ deltaMode, deltaX });
    assert.equal(f.env.lk.start, before + pixels! / 1000 * f.span);
  }
});

test('timeline clamps at history and live bounds, preserving follow semantics', () => {
  const f = fixture();
  f.wheel({ deltaX: -1e9 });
  assert.equal(f.env.lk.start, f.now - 168.25 * f.span);
  assert.equal(f.env.lk.follow, false);
  assert.equal(f.wheel({ deltaX: -120 }).prevented, false);
  f.wheel({ deltaX: 1e9 });
  assert.equal(f.env.lk.start, f.now - 0.75 * f.span);
  assert.equal(f.env.lk.follow, true);
  assert.equal(f.wheel({ deltaX: 120 }).prevented, false);
  f.wheel({ deltaX: -120 });
  assert.equal(f.env.lk.follow, false);
});

test('Ctrl and Meta wheel retain anchored zoom priority', () => {
  for (const key of ['ctrlKey', 'metaKey']) {
    const f = fixture();
    assert.equal(f.wheel({ [key]: true, shiftKey: true, deltaX: 120, deltaY: -120 }).prevented, true);
    assert.ok(f.env.lk.span < f.span);
  }
});

test('nested scroll wells keep native wheel handling', () => {
  const f = fixture(), before = f.env.lk.start;
  assert.equal(f.wheel({ deltaX: 120, target: { closest: () => ({}) } }).prevented, false);
  assert.equal(f.env.lk.start, before);
});
