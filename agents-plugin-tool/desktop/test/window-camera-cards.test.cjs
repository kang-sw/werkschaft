'use strict';
// Browser cards in the window camera frame, through the real bridge
// registration. Pictures are real bitmaps and the sent PNG is decoded again,
// so each test looks at the pixels the review gets.
const test = require('node:test');
const assert = require('node:assert/strict');
const zlib = require('node:zlib');
const { EventEmitter } = require('node:events');
const { installNativeBridges } = require('../electron/native-bridges.cjs');
const { composeCards } = require('../electron/window-camera-cards.cjs');
const { DASHBOARD: C } = require('../electron/ipc-channels.cjs');
const { PNG_MAGIC } = require('../electron/capture.cjs');
const { crc32 } = require('../electron/zip-reader.cjs');
const { translate } = require('../electron/i18n.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, FakeClock, senderEvent, tick } = require('./e1-fakes.cjs');
const browserCards = require('./browser-cards-harness.cjs');

const ORIGIN = 'http://127.0.0.1:39417';
/** The whole capture has to end within this time after the page is prepared, in ms. */
const CAPTURE_MS = 2500;

// --- pictures ---------------------------------------------------------------

/** A premultiplied BGRA pixel as the little-endian number a bitmap holds. */
const bgra = (b, g, r, a = 255) => ((b & 255) | (g & 255) << 8 | (r & 255) << 16 | a << 24) >>> 0;
const DASH = bgra(40, 30, 20);
const RED = bgra(0, 0, 220), GREEN = bgra(0, 200, 0), BLUE = bgra(230, 0, 0);
/** A different color at every pixel, so a shifted or scaled copy shows. */
const pattern = (seed) => (x, y) => bgra(x, y, seed);

function pngOf({ data, width, height }) {
  const chunk = (type, body) => {
    const head = Buffer.alloc(8), tail = Buffer.alloc(4);
    head.writeUInt32BE(body.length);
    head.write(type, 4, 'latin1');
    tail.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), body])));
    return Buffer.concat([head, body, tail]);
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width);
  header.writeUInt32BE(height, 4);
  header.set([8, 6], 8); // 8-bit RGBA
  const raw = Buffer.alloc((width * 4 + 1) * height);
  for (let y = 0; y < height; y++) {
    const row = data.subarray(y * width * 4, (y + 1) * width * 4);
    for (let i = 0; i < row.length; i++) raw[y * (width * 4 + 1) + 1 + i] = row[i % 4 === 3 ? i : i - i % 4 + 2 - i % 4];
  }
  return Buffer.concat([PNG_MAGIC, chunk('IHDR', header), chunk('IDAT', zlib.deflateSync(raw)), chunk('IEND', Buffer.alloc(0))]);
}

/** { width, height, at(x, y) } of a PNG that `pngOf` wrote. */
function decodePng(png) {
  const width = png.readUInt32BE(16), height = png.readUInt32BE(20);
  const raw = zlib.inflateSync(png.subarray(41, 41 + png.readUInt32BE(33)));
  return { width, height, at(x, y) {
    const p = y * (width * 4 + 1) + 1 + x * 4;
    return bgra(raw[p + 2], raw[p + 1], raw[p], raw[p + 3]);
  } };
}

// Electron 45's NativeImage: sizes are whole DIP of one representation, and a
// readback has a single one at factor 1, whatever the display scale is. An
// unknown factor throws here, where Electron would answer with another size.
class FakeImage {
  constructor(bitmap, factor = 1) { this.reps = new Map(bitmap ? [[factor, bitmap]] : []); }
  rep(factor = 1) {
    if (!this.reps.has(factor)) throw new Error(`no representation at ${factor}`);
    return this.reps.get(factor);
  }
  isEmpty() { return !this.reps.size; }
  getScaleFactors() { return [...this.reps.keys()]; }
  getSize(factor = 1) {
    const { width, height } = this.rep(factor);
    return { width: Math.trunc(width / factor), height: Math.trunc(height / factor) };
  }
  toBitmap({ scaleFactor } = {}) { return Buffer.from(this.rep(scaleFactor).data); }
  toPNG() { return pngOf(this.rep()); }
  toJPEG() { return jpegOf(this.rep()); }
  resize({ width, height }) {
    const from = this.rep();
    return picture(width, height, (x, y) => from.data.readUInt32LE(
      (Math.floor(y * from.height / height) * from.width + Math.floor(x * from.width / width)) * 4));
  }
}

/** An image of `width` x `height` pixels in one color or painted by (x, y) => color. */
function picture(width, height, paint) {
  const data = Buffer.alloc(width * height * 4);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    data.writeUInt32LE(typeof paint === 'function' ? paint(x, y) : paint, (y * width + x) * 4);
  }
  return new FakeImage({ data, width, height });
}

// Stands in for the JPEG codec: the JPEG magic, the size and the bare pixels.
const JPEG_MAGIC = Buffer.from([0xff, 0xd8, 0xff, 0xe0]);
function jpegOf({ data, width, height }) {
  const size = Buffer.alloc(8);
  size.writeUInt32BE(width);
  size.writeUInt32BE(height, 4);
  return Buffer.concat([JPEG_MAGIC, size, data]);
}
function decodeJpeg(bytes) {
  if (!bytes.subarray(0, 4).equals(JPEG_MAGIC)) return new FakeImage();
  return new FakeImage({ data: bytes.subarray(12), width: bytes.readUInt32BE(4), height: bytes.readUInt32BE(8) });
}

function fakeNativeImage() {
  return {
    decoded: 0,
    createFromBitmap(data, { width, height, scaleFactor = 1 }) {
      if (data.length !== width * height * 4) throw new Error('invalid buffer size');
      return new FakeImage({ data: Buffer.from(data), width, height }, scaleFactor);
    },
    // An unreadable file is an empty image, not an error.
    createFromBuffer(bytes) { this.decoded++; return decodeJpeg(bytes); },
  };
}

// --- the camera ---------------------------------------------------------------

function deferred() {
  const d = {};
  d.promise = new Promise((resolve, reject) => { Object.assign(d, { resolve, reject }); });
  return d;
}

/**
 * A main and a secondary window of `width` x `height` DIP behind the installed
 * bridges, on a manual clock. `trace` has what the camera did, in order.
 */
function setup(t, { width = 80, height = 50, scale = 1, zoom = 1, locale = 'en', getCards } = {}) {
  const ipc = new FakeIpcMain(), clock = new FakeClock(), nativeImage = fakeNativeImage();
  const trace = [], logs = [], cards = [];
  const px = (dip) => Math.ceil(dip * scale); // Electron rounds a readback's size up
  const dashboard = picture(px(width), px(height), DASH);
  function window(id, path) {
    const wc = new FakeWebContents(ORIGIN + path);
    const win = new FakeWindow(wc);
    Object.assign(win, { id, isVisible: () => true, focus() {}, getContentBounds: () => ({ x: 0, y: 0, width, height }) });
    Object.assign(wc, { getZoomFactor: () => zoom, isDevToolsFocused: () => false, isLoadingMainFrame: () => false,
      capturePage: () => { trace.push(`read window ${id}`); return Promise.resolve(dashboard); } });
    Object.assign(wc.mainFrame, { origin: ORIGIN, send: wc.send.bind(wc) });
    return win;
  }
  const main = window(1, '/s/abc'), aux = window(2, '/companion/studio?pack=user');
  const windows = [main, aux];
  const pool = {
    captureForCamera() {
      trace.push('read cards');
      return cards.map(({ read, ...seam }) => ({ ...seam, image: read() }));
    },
    suppressForCamera(on) { trace.push(on ? 'hide' : 'restore'); return true; },
  };
  const event = (win) => senderEvent(win.webContents);
  const bridges = installNativeBridges({
    ipcMain: ipc, getMainWindow: () => main, getWindows: () => windows, getCards: getCards || (() => pool),
    isDashboardSender: (e) => e.sender === main.webContents,
    isCaptureSender: (e) => windows.some((w) => w.webContents === e.sender),
    runtime: Object.assign(new EventEmitter(), { pinned: () => ({ origin: ORIGIN }) }),
    screen: Object.assign(new EventEmitter(), { getDisplayMatching: () => ({ scaleFactor: scale }) }),
    timers: clock, platform: 'linux', nativeImage, locale, log: (line) => logs.push(line),
  });
  t.after(() => bridges.dispose());
  for (const win of windows) ipc.deliver(C.CAMERA_READY, event(win));

  /** Shows a card, above the earlier ones. `read` starts its readback. */
  function card(rect, { read = async () => null, fallback = null, name = `card ${cards.length}` } = {}) {
    const entry = { rect, fallback, read, live: true, published: [],
      current: () => entry.live, publish: (image) => { entry.published.push(image); trace.push(`publish ${name}`); } };
    cards.push(entry);
    return entry;
  }
  /** The picture Electron reads back for a card of that size. */
  const shot = (rect, paint) => picture(px(rect.width), px(rect.height), paint);
  const viewport = { width: Math.round(width / zoom), height: Math.round(height / zoom) };
  const request = (win) => win.webContents.sentOn(C.CAMERA_COLLECT).at(-1);
  async function begin(win = main) {
    assert.equal(await ipc.invoke(C.CAMERA_CAPTURE, event(main), { id: 'a', target: win.id }), true);
    ipc.deliver(C.CAMERA_PREPARED, event(win), { ...request(win), ...viewport, density: scale * zoom });
  }
  const reply = (win = main) => ipc.deliver(C.CAMERA_RESULT, event(win), { ...request(win),
    snapshot: JSON.stringify({ viewport, nodes: [], partial: false, truncated: false }) });
  const events = () => main.webContents.sentOn(C.CAMERA_EVENT);
  function frame() {
    assert.deepEqual(events().map((e) => e.type), ['frozen']);
    return decodePng(Buffer.from(events()[0].frame.png_base64, 'base64'));
  }
  async function freeze() {
    await begin();
    reply();
    await tick();
    return frame();
  }
  const cancel = () => ipc.deliver(C.CAMERA_CANCEL, event(main), 'a');
  return { clock, nativeImage, trace, logs, dashboard, main, aux, card, shot, begin, reply, events, frame, freeze, cancel };
}

/** Whether the card owns the pixel: its center is in the card, and one on an edge is the left or upper side's. */
function covers({ x, y, width, height }, scale, px, py) {
  return px + 0.5 > x * scale && px + 0.5 <= (x + width) * scale && py + 0.5 > y * scale && py + 0.5 <= (y + height) * scale;
}

/** Compares each pixel with the color (or check) `expected` names for it. */
function assertPixels(frame, expected) {
  for (let y = 0; y < frame.height; y++) for (let x = 0; x < frame.width; x++) {
    const got = frame.at(x, y), want = expected(x, y);
    if (got !== want) assert.fail(`pixel ${x},${y} is ${got.toString(16)}, not ${want.toString(16)}`);
  }
}

/** The frame that has each [rect, paint] over the dashboard, bottom to top; `paint` sees card pixels. */
function layered(scale, ...layers) {
  return (x, y) => {
    const top = layers.findLast(([rect]) => covers(rect, scale, x, y));
    if (!top) return DASH;
    const [rect, paint] = top;
    return typeof paint === 'function' ? paint(x - Math.round(rect.x * scale), y - Math.round(rect.y * scale)) : paint;
  };
}

/** Requires the labeled box over the whole card; answers { fill, ink, box } with the label's bounds. */
function placeholder(frame, rect, scale = 1) {
  const counts = new Map(), at = new Map();
  for (let y = 0; y < frame.height; y++) for (let x = 0; x < frame.width; x++) {
    if (!covers(rect, scale, x, y)) continue;
    const color = frame.at(x, y);
    counts.set(color, (counts.get(color) || 0) + 1);
    const b = at.get(color) || { x0: x, y0: y, x1: x, y1: y };
    at.set(color, { x0: Math.min(b.x0, x), y0: Math.min(b.y0, y), x1: Math.max(b.x1, x), y1: Math.max(b.y1, y) });
  }
  const colors = [...counts].sort((a, b) => b[1] - a[1]).map(([color]) => color);
  assert.equal(colors.length, 2, 'a box in one color with a label in another');
  for (const color of colors) {
    assert.equal(color >>> 24, 255, 'opaque');
    assert.ok(![DASH, RED, GREEN, BLUE].includes(color));
  }
  return { fill: colors[0], ink: colors[1], box: at.get(colors[1]) };
}

function contrast(a, b) {
  const light = (color) => [16, 8, 0].reduce((sum, shift, i) => {
    const v = (color >>> shift & 255) / 255;
    return sum + [0.2126, 0.7152, 0.0722][i] * (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
  }, 0);
  const [dark, bright] = [light(a), light(b)].sort((x, y) => x - y);
  return (bright + 0.05) / (dark + 0.05);
}

const LEFT = { x: 4, y: 5, width: 30, height: 30 };
const RIGHT = { x: 40, y: 5, width: 30, height: 30 };

// --- compositing ----------------------------------------------------------------

for (const scale of [1, 2]) {
  test(`cards read with the dashboard are drawn over it bottom to top at ${scale}x`, async (t) => {
    const s = setup(t, { scale, zoom: 1.25 });
    const low = { x: 5, y: 6, width: 40, height: 24 }, high = { x: 30, y: 16, width: 34, height: 28 };
    const lowShot = deferred(), highShot = s.shot(high, pattern(200));
    const lowCard = s.card(low, { read: () => lowShot.promise });
    const highCard = s.card(high, { read: async () => highShot });
    await s.begin();
    assert.deepEqual([...s.trace].sort(), ['read cards', 'read window 1'], 'nothing is awaited before a read starts');
    await tick();
    const image = s.shot(low, pattern(100));
    // The upper card came first; that must not put the lower one on top.
    lowShot.resolve(image);
    await tick();
    assert.deepEqual(s.events(), [], 'the page context is still missing');
    assert.equal(s.trace.length, 2, 'no slot and no view changes while the capture runs');
    s.reply();
    await tick();
    assertPixels(s.frame(), layered(scale, [low, pattern(100)], [high, pattern(200)]));
    assert.deepEqual(s.trace.slice(2), ['publish card 0', 'publish card 1', 'hide'], 'the slots are filled before the views go');
    assert.deepEqual([lowCard.published, highCard.published], [[image], [highShot]]);
    assert.deepEqual(s.logs, []);
    s.cancel();
    assert.equal(s.trace.at(-1), 'restore');
    assert.equal(s.clock.pending, 0);
  });
}

for (const scale of [1.25, 1.5, 1.75]) {
  test(`a fractional ${scale}x display leaves no gap between or around cards`, async (t) => {
    const s = setup(t, { width: 161, height: 101, scale });
    // Both windows and cards get bitmaps rounded up to whole pixels.
    const first = { x: 3, y: 5, width: 34, height: 21 }, next = { x: 37, y: 5, width: 35, height: 21 };
    const corner = { x: 120, y: 60, width: 41, height: 41 };
    s.card(first, { read: async () => s.shot(first, RED) });
    s.card(next, { read: async () => s.shot(next, GREEN) });
    s.card(corner, { read: async () => s.shot(corner, BLUE) });
    const frame = await s.freeze();
    assert.deepEqual([frame.width, frame.height], [Math.ceil(161 * scale), Math.ceil(101 * scale)]);
    // The window's own extra pixel is outside every card.
    assertPixels(frame, layered(scale, [first, RED], [next, GREEN], [corner, BLUE]));
    assert.deepEqual(s.logs, []);
  });
}

test('a card is cut off at the window edges without shifting its picture', async (t) => {
  const s = setup(t, { width: 40, height: 30, scale: 2 });
  const rects = [
    { x: -5, y: -4, width: 12, height: 10 }, { x: 34, y: 25, width: 20, height: 20 },
    { x: -3, y: 12, width: 60, height: 4 }, { x: 45, y: 2, width: 10, height: 10 },
  ];
  const shots = rects.map((rect, i) => s.shot(rect, pattern(60 * (i + 1))));
  const cards = rects.map((rect, i) => s.card(rect, { read: async () => shots[i] }));
  const outside = s.card({ x: 0, y: 31, width: 10, height: 10 });
  assertPixels(await s.freeze(), layered(2, ...rects.map((rect, i) => [rect, pattern(60 * (i + 1))])));
  assert.deepEqual(cards.map((c) => c.published), shots.map((shot) => [shot]), 'also for a card outside the frame');
  assert.deepEqual(outside.published, [null]);
  assert.deepEqual(s.logs, [], 'no placeholder is due where nothing shows');
});

test('transparent parts of a page are white, not a hole to the dashboard', async (t) => {
  const s = setup(t);
  s.card(LEFT, { read: async () => s.shot(LEFT, (x) => (x < 10 ? 0 : x < 20 ? bgra(0x40, 0, 0, 0x80) : RED)) });
  assertPixels(await s.freeze(), layered(1,
    [LEFT, (x) => (x < 10 ? bgra(255, 255, 255) : x < 20 ? bgra(0xbf, 0x7f, 0x7f) : RED)]));
});

test('a picture of another size is fitted to the card', async (t) => {
  const s = setup(t, { scale: 2 });
  // The surface had not followed a resize yet; the still is from before one.
  s.card(LEFT, { read: async () => picture(30, 24, RED) });
  s.card(RIGHT, { fallback: picture(90, 90, GREEN).toJPEG() });
  assertPixels(await s.freeze(), layered(2, [LEFT, RED], [RIGHT, GREEN]));
  assert.deepEqual(s.logs, []);
});

// --- cards without fresh pixels ---------------------------------------------------

const broken = (fields) => async () => Object.assign(picture(30, 30, BLUE), fields);
for (const [how, read] of Object.entries({
  'gives nothing': async () => null,
  rejects: async () => { throw new Error('no surface'); },
  'gives an empty image': async () => new FakeImage(),
  'cannot be read out': broken({ toBitmap() { throw new Error('gone'); } }),
  'is cut short': broken({ toBitmap: () => Buffer.alloc(30 * 30 * 4 - 4) }),
  'has no representation': broken({ getScaleFactors: () => [], getSize: () => ({ width: 0, height: 0 }) }),
})) {
  test(`a card whose capture ${how} gets its last still, else a labeled box, alone`, async (t) => {
    const s = setup(t, { width: 120 });
    const good = { x: 2, y: 40, width: 100, height: 8 }, shot = s.shot(good, RED);
    const kept = s.card(LEFT, { read, fallback: picture(30, 30, GREEN).toJPEG() });
    const bare = s.card({ ...RIGHT, width: 70 }, { read });
    const fine = s.card(good, { read: async () => shot });
    const frame = await s.freeze();
    placeholder(frame, bare.rect);
    const others = layered(1, [LEFT, GREEN], [good, RED]);
    assertPixels(frame, (x, y) => (covers(bare.rect, 1, x, y) ? frame.at(x, y) : others(x, y)));
    assert.equal(s.logs.length, 1, 'only the box is reported');
    // Null keeps a still that is there; what could not be drawn is not sent.
    assert.deepEqual([kept.published, fine.published], [[null], [shot]]);
    assert.deepEqual(bare.published, [null]);
    assert.equal(s.trace.at(-1), 'hide');
  });
}

test('an unreadable still ends in the labeled box', async (t) => {
  const s = setup(t);
  const card = s.card({ ...LEFT, width: 70 }, { fallback: Buffer.from('not a picture') });
  placeholder(await s.freeze(), card.rect);
  assert.deepEqual(card.published, [null]);
  assert.equal(s.logs.length, 1);
});

test('neither the capture nor the still of a page that is gone is drawn or put in the slot', async (t) => {
  const s = setup(t);
  const rect = { ...LEFT, width: 70 };
  const card = s.card(rect, { read: async () => s.shot(rect, RED), fallback: s.shot(rect, GREEN).toJPEG() });
  await s.begin();
  await tick();
  // The picture is here already; the page goes while the context is awaited.
  card.live = false;
  s.reply();
  await tick();
  placeholder(s.frame(), rect);
  assert.equal(s.nativeImage.decoded, 0, 'the old still is not even opened');
  assert.deepEqual(card.published, [null]);
  assert.equal(s.logs.length, 1);
});

for (const [locale, other] of [['en', 'ko'], ['ko', 'en']]) {
  test(`the ${locale} placeholder label is legible, centered and scales with the display`, async (t) => {
    const rect = { x: 3, y: 4, width: 110, height: 40 };
    const draw = async (options) => {
      const s = setup(t, { width: 120, ...options });
      s.card(rect);
      return s.freeze();
    };
    const frame = await draw({ locale });
    const one = placeholder(frame, rect), two = placeholder(await draw({ locale, scale: 2 }), rect, 2);
    const ratio = contrast(one.fill, one.ink);
    assert.ok(ratio >= 4.5, `contrast ${ratio.toFixed(2)}:1, needs at least 4.5:1`);
    const size = ({ box }) => [box.x1 - box.x0 + 1, box.y1 - box.y0 + 1];
    assert.ok(size(one)[1] >= 9, `readable height, not ${size(one)[1]}`);
    assert.deepEqual(size(two), size(one).map((n) => 2 * n));
    const margins = [one.box.x0 - rect.x, rect.x + rect.width - 1 - one.box.x1, one.box.y0 - rect.y, rect.y + rect.height - 1 - one.box.y1];
    assert.ok(margins.every((n) => n > 0), 'inside the card');
    assert.ok(Math.abs(margins[0] - margins[1]) <= 4 && Math.abs(margins[2] - margins[3]) <= 4, `centered: ${margins}`);
    const foreign = await draw({ locale: other });
    let differs = false;
    for (let y = 0; y < frame.height; y++) for (let x = 0; x < frame.width; x++) differs ||= frame.at(x, y) !== foreign.at(x, y);
    assert.ok(differs, 'the label follows the app language');
  });
}

test('every letter of the placeholder label has a shape of its own', () => {
  const nativeImage = fakeNativeImage(), rect = { x: 0, y: 0, width: 40, height: 40 };
  for (const locale of ['en', 'ko']) {
    const letters = [...new Set(translate(locale, 'camera.cardUnavailable'))].filter((ch) => ch.trim());
    assert.ok(letters.length > 0);
    const drawn = letters.map((label) => {
      const { png } = composeCards({
        image: picture(40, 40, DASH), images: [null], scale: 1, nativeImage, withinPixels: () => true, label, log() {},
        cards: [{ rect, fallback: null, current: () => true }],
      });
      placeholder(decodePng(png), rect);
      return png.toString('base64');
    });
    assert.equal(new Set(drawn).size, letters.length);
  }
});

test('a card too small for the label is still covered', async (t) => {
  const s = setup(t);
  const tiny = { x: 10, y: 10, width: 6, height: 5 }, clipped = { x: 78, y: 0, width: 60, height: 40 };
  s.card(tiny);
  s.card(clipped);
  const frame = await s.freeze();
  const fill = frame.at(10, 10);
  assert.notEqual(fill, DASH);
  assertPixels(frame, layered(1, [tiny, fill], [clipped, fill]));
});

// --- time -------------------------------------------------------------------------

test('stuck cards give up in time for the frame, and what arrives later is ignored', async (t) => {
  const s = setup(t, { width: 120 });
  const late = [deferred(), deferred()];
  const kept = s.card(LEFT, { read: () => late[0].promise, fallback: picture(30, 30, GREEN).toJPEG() });
  const bare = s.card({ ...RIGHT, width: 70 }, { read: () => late[1].promise });
  const good = { x: 2, y: 40, width: 100, height: 8 }, shot = s.shot(good, RED);
  const fine = s.card(good, { read: async () => shot });
  await s.begin();
  s.reply();
  await tick();
  assert.deepEqual(s.events(), [], 'a running read gets some time');
  const start = s.clock.now();
  while (!s.events().length && s.clock.now() - start < CAPTURE_MS) {
    s.clock.advance(50);
    await tick();
  }
  const frame = s.frame();
  assert.ok(s.clock.now() - start < CAPTURE_MS, 'one wait for all of them, with time left to draw');
  placeholder(frame, bare.rect);
  const others = layered(1, [LEFT, GREEN], [good, RED]);
  assertPixels(frame, (x, y) => (covers(bare.rect, 1, x, y) ? frame.at(x, y) : others(x, y)));
  const before = [...s.trace];
  late[0].resolve(picture(30, 30, BLUE));
  late[1].reject(new Error('too late'));
  await tick();
  s.clock.advance(CAPTURE_MS * 2);
  await tick();
  assert.deepEqual(s.trace, before, 'no second read, still or hide');
  assert.deepEqual([kept.published, bare.published, fine.published], [[null], [null], [shot]]);
  assert.equal(s.events().length, 1);
  assert.equal(s.logs.length, 1);
  assert.equal(s.clock.pending, 0);
});

test('a card that timed out stays out while the dashboard is still being read', async (t) => {
  const s = setup(t);
  const dashboard = deferred(), late = deferred();
  s.main.webContents.capturePage = () => dashboard.promise;
  const card = s.card(LEFT, { read: () => late.promise, fallback: picture(30, 30, GREEN).toJPEG() });
  await s.begin();
  s.reply();
  s.clock.advance(CAPTURE_MS - 1);
  await tick();
  late.resolve(s.shot(LEFT, BLUE));
  await tick();
  dashboard.resolve(s.dashboard);
  await tick();
  assertPixels(s.frame(), layered(1, [LEFT, GREEN]));
  assert.deepEqual(card.published, [null]);
});

for (const [why, stop] of Object.entries({
  'is cancelled': (s) => s.cancel(),
  'loses its window': (s) => s.main.emit('hide'),
  'loses its page': (s) => s.main.webContents.emit('did-start-navigation', { isMainFrame: true }),
})) {
  test(`a capture that ${why} while a card is read leaves slots and views alone`, async (t) => {
    const s = setup(t);
    const read = deferred();
    const card = s.card(LEFT, { read: () => read.promise });
    await s.begin();
    s.reply();
    await tick();
    stop(s);
    assert.equal(s.clock.pending, 0, 'the card wait ends with it');
    read.resolve(s.shot(LEFT, RED));
    await tick();
    assert.ok(!s.events().some((e) => e.type === 'frozen'));
    assert.deepEqual(card.published, []);
    assert.deepEqual([...s.trace].sort(), ['read cards', 'read window 1']);
  });
}

for (const [why, reason, spoil] of [
  ['the dashboard never answers', 'timeout', async (s) => {
    s.main.webContents.capturePage = () => new Promise(() => {});
    return () => s.clock.advance(CAPTURE_MS);
  }],
  ['drawing runs past the deadline', 'timeout', async (s) => {
    const { createFromBitmap } = s.nativeImage;
    s.nativeImage.createFromBitmap = (...args) => { s.clock.time += CAPTURE_MS; return createFromBitmap(...args); };
  }],
  ['the dashboard bitmap cannot be read', 'pixels', async (s) => {
    s.main.webContents.capturePage = async () => new FakeImage();
  }],
  ['the frame does not have the window size', 'pixels', async (s) => {
    s.main.webContents.capturePage = async () => picture(s.dashboard.getSize().width + 2, s.dashboard.getSize().height, DASH);
  }],
]) {
  test(`when ${why} the capture fails before any slot or view changes`, async (t) => {
    const s = setup(t);
    const card = s.card(LEFT, { read: async () => s.shot(LEFT, RED) });
    const later = await spoil(s);
    await s.begin();
    s.reply();
    await tick();
    later?.();
    await tick();
    assert.deepEqual(s.events(), [{ type: 'failed', id: 'a', reason }]);
    assert.deepEqual(card.published, []);
    assert.ok(!s.trace.includes('hide'));
    assert.equal(s.clock.pending, 0);
  });
}

// --- frames without cards ------------------------------------------------------------

test('a secondary window and a main window without cards keep the encoded readback as it is', async (t) => {
  for (const pick of ['main', 'aux']) {
    const s = setup(t);
    const bytes = s.dashboard.toPNG();
    const direct = { toPNG: () => bytes }; // anything but the encoder would throw
    s[pick].webContents.capturePage = async () => direct;
    // Cards are over the main window; a secondary frame neither reads nor fills them.
    const card = pick === 'aux' ? s.card(LEFT, { read: async () => s.shot(LEFT, RED) }) : null;
    await s.begin(s[pick]);
    s.reply(s[pick]);
    await tick();
    assert.deepEqual(s.events().map((e) => e.type), ['frozen'], pick);
    assert.equal(s.events()[0].frame.png_base64, bytes.toString('base64'));
    if (card) assert.deepEqual(card.published, []);
    assert.deepEqual(s.trace, pick === 'aux' ? ['hide'] : ['read cards', 'hide']);
  }
});

// --- with the real cards ---------------------------------------------------------------

/** The camera over a real BrowserCards with a keyed and a browser.v1 card, 32 DIP below the window's top. */
function withCards(t) {
  const b = browserCards.setup({ contentOffset: () => ({ x: 0, y: 32 }) });
  b.dash.zoom = 1.25;
  const open = (id, x, fields) => b.run('open', { id, url: 'https://example.com/', visible: true,
    bounds: { x, y: 8, w: 40, h: 24 }, ...fields });
  open('new', 8, { cardKey: 'key-new' });
  open('old', 56);
  b.take();
  b.trace.length = 0;
  const s = setup(t, { width: 160, height: 60, scale: 2, zoom: 1.25, getCards: () => b.cards });
  const rects = [{ x: 10, y: 10, width: 50, height: 30 }, { x: 70, y: 10, width: 50, height: 30 }];
  const of = (name) => b.trace.filter((line) => line.startsWith(name));
  return { b, s, rects, of, views: b.views.map((v) => v.webContents) };
}

test('real cards are in the frame at their place, and their slots hold the same pictures', async (t) => {
  const { b, s, rects, of, views } = withCards(t);
  await s.begin();
  s.reply();
  views.forEach((wc, i) => wc.captures[0].resolve(s.shot(rects[i], pattern(90 * (i + 1)))));
  await tick();
  assertPixels(s.frame(), layered(2, [rects[0], pattern(90)], [rects[1], pattern(180)]));
  const stills = b.take().filter((state) => state.event === 'snapshot');
  assert.deepEqual(stills.map((state) => state.id), ['new'], 'a browser.v1 page knows no stills');
  const still = decodeJpeg(Buffer.from(stills[0].dataUrl.split(',')[1], 'base64'));
  assert.deepEqual(still.toBitmap(), s.shot(rects[0], pattern(90)).toBitmap());
  assert.equal(of('new:snapshot').length, 1);
  assert.ok(b.trace.indexOf('new:snapshot') < b.trace.indexOf('v0 hide'), 'no empty slot before the review');
  assert.deepEqual(b.views.map((v) => v.visible), [false, false]);
  s.cancel();
  assert.deepEqual(b.trace.filter((line) => /^(new|v0)/.test(line)),
    ['new:snapshot', 'v0 hide', 'new:reveal', 'v0 show', 'new:shown']);
  assert.deepEqual(b.views.map((v) => v.visible), [true, true]);
});

test('a real card that navigates or closes during the capture leaves no old pixels anywhere', async (t) => {
  for (const leave of [
    (b) => b.run('navigate', { id: 'new', url: 'https://example.org/' }),
    (b) => b.run('close', { id: 'new' }),
  ]) {
    const { b, s, rects, views } = withCards(t);
    await s.begin();
    views.forEach((wc, i) => wc.captures[0].resolve(s.shot(rects[i], i ? GREEN : RED)));
    await tick();
    leave(b);
    s.reply();
    await tick();
    const frame = s.frame();
    const { fill, ink } = placeholder(frame, rects[0], 2);
    const others = layered(2, [rects[1], GREEN]);
    assertPixels(frame, (x, y) => (covers(rects[0], 2, x, y) && [fill, ink].includes(frame.at(x, y)) ? frame.at(x, y) : others(x, y)));
    assert.ok(!b.take().some((state) => state.event === 'snapshot'));
  }
});
