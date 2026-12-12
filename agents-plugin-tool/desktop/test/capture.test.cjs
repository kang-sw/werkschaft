'use strict';
// capture.rs tests ported to electron/capture.cjs.
const test = require('node:test');
const assert = require('node:assert/strict');
const { parseCaptureRequest, encodePngResult, createCapturer, MAX_PNG_BYTES, PNG_MAGIC } = require('../electron/capture.cjs');

const png = (size = 16) => Buffer.concat([PNG_MAGIC, Buffer.alloc(Math.max(0, size - PNG_MAGIC.length), 1)]);
const image = (buffer, empty = false) => ({ isEmpty: () => empty, toPNG: () => buffer });

test('requests: nothing, an id, a bounded rect; anything else is refused', () => {
  assert.deepEqual(parseCaptureRequest(undefined), {});
  assert.deepEqual(parseCaptureRequest(null), {});
  assert.deepEqual(parseCaptureRequest({}), {});
  assert.deepEqual(parseCaptureRequest({ id: 7 }), { id: 7 });
  assert.deepEqual(parseCaptureRequest({ rect: { x: 0.4, y: 10, width: 100.6, height: 50 } }), { rect: { x: 0, y: 10, width: 101, height: 50 } });
  for (const bad of [
    { id: 0 }, { id: -1 }, { id: 1.5 }, { id: '1' }, { extra: 1 }, 'capture', [1],
    { rect: { x: 0, y: 0, width: 0, height: 1 } },
    { rect: { x: -1, y: 0, width: 1, height: 1 } },
    { rect: { x: 0, y: 0, width: 1, height: 1, z: 1 } },
    { rect: { x: 0, y: 0, width: 16385, height: 1 } },
    { rect: { x: 0, y: 0, width: Infinity, height: 1 } },
    { id: 1, rect: { x: 0, y: 0, width: 1, height: 1 }, pad: 'x'.repeat(300) },
  ]) {
    assert.equal(parseCaptureRequest(bad), null, JSON.stringify(bad));
  }
});

test('a PNG within the cap is encoded; oversized or non-PNG bytes are refused', () => {
  const ok = encodePngResult(png());
  assert.equal(ok.ok, true);
  assert.deepEqual(Buffer.from(ok.png_base64, 'base64'), png());
  assert.deepEqual(encodePngResult(Buffer.alloc(MAX_PNG_BYTES + 1)), { ok: false, error: 'payload_too_large' });
  assert.deepEqual(encodePngResult(Buffer.from('GIF89a')), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(encodePngResult(Buffer.alloc(0)), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(encodePngResult('not a buffer'), { ok: false, error: 'screenshot_unavailable' });
});

test('one capture at a time; a failed or empty capture is unavailable', async () => {
  const capturer = createCapturer();
  let release;
  const contents = {
    getZoomFactor: () => 1,
    capturePage: (rect) => new Promise((resolve) => { contents.rect = rect; release = () => resolve(image(png())); }),
  };
  const first = capturer.capture(contents, { rect: { x: 1, y: 2, width: 3, height: 4 } });
  assert.equal(capturer.busy(), true);
  assert.deepEqual(await capturer.capture({ capturePage: () => { throw new Error('second sender must not capture'); } }, {}), { ok: false, error: 'busy' });
  release();
  assert.equal((await first).ok, true);
  assert.deepEqual(contents.rect, { x: 1, y: 2, width: 3, height: 4 });
  assert.equal(capturer.busy(), false);
  assert.deepEqual(await capturer.capture({ capturePage: async () => image(png(), true) }), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(await capturer.capture({ capturePage: async () => { throw new Error('gone'); } }), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(await capturer.capture(null), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(await capturer.capture({ capturePage: async () => image(png()) }, { id: -3 }), { ok: false, error: 'bad_request' });
  assert.equal(capturer.busy(), false);
});

test('full-page capture omits the capturePage argument', async () => {
  let argumentsSeen;
  const result = await createCapturer().capture({
    capturePage: async function () {
      argumentsSeen = [...arguments];
      return image(png());
    },
  }, {});
  assert.equal(result.ok, true);
  assert.deepEqual(argumentsSeen, []);
});

test('rect capture scales page CSS px outward to view DIP at shell zoom', async () => {
  for (const [zoom, input, expected] of [
    [1, { x: 1, y: 2, width: 3, height: 4 }, { x: 1, y: 2, width: 3, height: 4 }],
    [1.25, { x: 1, y: 2, width: 3, height: 4 }, { x: 1, y: 2, width: 4, height: 6 }],
    [0.9, { x: 1, y: 2, width: 3, height: 4 }, { x: 0, y: 1, width: 4, height: 5 }],
  ]) {
    let actual;
    const result = await createCapturer().capture({
      getZoomFactor: () => zoom,
      capturePage: async (rect) => { actual = rect; return image(png()); },
    }, { rect: input });
    assert.equal(result.ok, true);
    assert.deepEqual(actual, expected, `zoom ${zoom}`);
  }
});
