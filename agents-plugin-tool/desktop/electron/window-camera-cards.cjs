'use strict';
// The browser cards in a window camera frame. The dashboard's own readback has
// no pixels of the native views above it, so main draws each card's picture
// over that image, bottom to top, before the frame is encoded.
//
// A card (browser-cards.cjs captureForCamera) is drawn from the first of these
// that works, so its rectangle is always covered:
//   1. the pixels read together with the dashboard
//   2. its last still, of the same page
//   3. a neutral box with a short label
// A card whose page changed or went away meanwhile only gets the box.

// Opaque BGRA, the byte order of NativeImage bitmaps. Grays that stand out on
// both dashboard themes.
const FILL = Buffer.from([0xd6, 0xd3, 0xd1, 0xff]);
const INK = Buffer.from([0x60, 0x5a, 0x56, 0xff]);
/** Bitmap pixels of one glyph cell, per display scale. */
const CELL = 2;

// Main has no text rasterizer, so the label ('camera.cardUnavailable' of the
// i18n tables) has its own glyphs. A new letter there needs one here; a letter
// without one is left out.
const GLYPH_ROWS = 11;
const GLYPHS = {
  ' ': Array(GLYPH_ROWS).fill('...'),
  C: ['.#####.', '##...##', '##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '##...##', '.#####.'],
  A: ['..###..', '.##.##.', '##...##', '##...##', '##...##', '#######', '##...##', '##...##', '##...##', '##...##', '##...##'],
  R: ['######.', '##...##', '##...##', '##...##', '##...##', '######.', '####...', '##.##..', '##..##.', '##...##', '##...##'],
  D: ['#####..', '##..##.', '##...##', '##...##', '##...##', '##...##', '##...##', '##...##', '##...##', '##..##.', '#####..'],
  '×': ['.......', '.......', '##...##', '.##.##.', '..###..', '..###..', '.##.##.', '##...##', '.......', '.......', '.......'],
  카: [
    '.........##.',
    '#######..##.',
    '.....##..##.',
    '.....##..##.',
    '#######..##.',
    '.....##..###',
    '.....##..##.',
    '....##...##.',
    '...##....##.',
    '..##.....##.',
    '##.......##.',
  ],
  드: [
    '..########..',
    '..##........',
    '..##........',
    '..##........',
    '..##........',
    '..########..',
    '............',
    '............',
    '############',
    '############',
    '............',
  ],
};

/**
 * Collects the cards' pictures until all have settled or `ms` have passed. A
 * failed or late one is null and never holds back the others. `stop` ends the
 * wait early, with what has arrived.
 */
function awaitCards(cards, ms, timers) {
  const images = cards.map(() => null);
  let open = cards.length, timer = null, finish;
  const done = new Promise((resolve) => { finish = resolve; });
  function stop() {
    if (!finish) return;
    timers.clearTimeout(timer);
    finish(images);
    finish = null;
  }
  timer = timers.setTimeout(stop, ms);
  cards.forEach((card, i) => {
    const settle = (image) => {
      if (!finish) return;
      images[i] = image || null;
      open -= 1;
      if (!open) stop();
    };
    card.image.then(settle, () => settle(null));
  });
  return { done, stop };
}

/** A copy of the image's densest bitmap: { data, width, height } in pixels, or null. */
function pixelsOf(image, withinPixels) {
  if (!image || image.isEmpty()) return null;
  // Sizes are in DIP of the representation; a readback has one at factor 1.
  const factor = Math.max(...image.getScaleFactors(), 0) || 1;
  const size = image.getSize(factor);
  const width = Math.round(size.width * factor), height = Math.round(size.height * factor);
  if (!(width > 0 && height > 0) || !withinPixels({ width, height })) return null;
  const data = image.toBitmap({ scaleFactor: factor });
  return data.length === width * height * 4 ? { data, width, height } : null;
}

/** A card's place in bitmap pixels. Edges are rounded, so neighbors never part or overlap. */
function boxOf(rect, scale) {
  const left = Math.round(rect.x * scale), top = Math.round(rect.y * scale);
  return { left, top, width: Math.round((rect.x + rect.width) * scale) - left,
    height: Math.round((rect.y + rect.height) * scale) - top };
}

/** The part of the box inside the bitmap, or null. */
function visiblePart(base, box) {
  const x0 = Math.max(0, box.left), x1 = Math.min(base.width, box.left + box.width);
  const y0 = Math.max(0, box.top), y1 = Math.min(base.height, box.top + box.height);
  return x0 < x1 && y0 < y1 ? { x0, x1, y0, y1 } : null;
}

/** The picture at the box's size, within the pixel a fractional scale may round off; or null. */
function fitted(image, box, { nativeImage, withinPixels }) {
  const fits = (tile) => !!tile && Math.abs(tile.width - box.width) <= 1 && Math.abs(tile.height - box.height) <= 1;
  const tile = pixelsOf(image, withinPixels);
  if (!tile || fits(tile)) return tile;
  // A still of an earlier size, or a surface the card had not resized yet.
  if (!withinPixels(box)) return null;
  const { data, width, height } = tile;
  const scaled = pixelsOf(nativeImage.createFromBitmap(data, { width, height })
    .resize({ width: box.width, height: box.height, quality: 'good' }), withinPixels);
  return fits(scaled) ? scaled : null;
}

function drawTile(base, tile, box, { x0, x1, y0, y1 }) {
  const { data } = base;
  // The columns the tile has; the box may be one wider.
  const filled = Math.min(x1, box.left + tile.width);
  for (let y = y0; y < y1; y++) {
    const row = Math.min(y - box.top, tile.height - 1) * tile.width;
    const start = (y * base.width + x0) * 4, end = (y * base.width + x1) * 4;
    if (filled > x0) tile.data.copy(data, start, (row + x0 - box.left) * 4, (row + filled - box.left) * 4);
    if (filled < x1) tile.data.copy(data, end - 4, (row + tile.width - 1) * 4, (row + tile.width) * 4);
    // A view paints its page on white; transparent pixels would be a hole.
    for (let a = start + 3; a < end; a += 4) {
      const gap = 255 - data[a];
      if (gap === 0) continue;
      for (let c = a - 3; c <= a; c++) data[c] = Math.min(255, data[c] + gap);
    }
  }
}

function drawPlaceholder(base, { x0, x1, y0, y1 }, label, scale) {
  const { data, width: stride } = base;
  for (let y = y0; y < y1; y++) data.fill(FILL, (y * stride + x0) * 4, (y * stride + x1) * 4);
  const glyphs = Array.from(label, (ch) => GLYPHS[ch]).filter(Boolean);
  // One empty cell between letters.
  const cells = glyphs.reduce((sum, glyph) => sum + glyph[0].length + 1, -1);
  const width = x1 - x0, height = y1 - y0;
  const cell = Math.min(Math.max(1, Math.round(CELL * scale)),
    Math.floor(width / (cells + 2)), Math.floor(height / (GLYPH_ROWS + 2)));
  if (cells <= 0 || cell < 1) return;
  const top = y0 + Math.floor((height - GLYPH_ROWS * cell) / 2);
  let left = x0 + Math.floor((width - cells * cell) / 2);
  for (const glyph of glyphs) {
    glyph.forEach((line, r) => {
      for (let c = 0; c < line.length; c++) {
        if (line[c] !== '#') continue;
        for (let y = top + r * cell; y < top + (r + 1) * cell; y++) {
          const at = (y * stride + left + c * cell) * 4;
          data.fill(INK, at, at + cell * 4);
        }
      }
    });
    left += (glyph[0].length + 1) * cell;
  }
}

/**
 * Draws the cards over the dashboard's image. Synchronous, so no card can
 * change between the check of its page and the result.
 * @param {object} o
 * @param {object} o.image the dashboard's NativeImage
 * @param {object[]} o.cards captureForCamera() entries, bottom to top
 * @param {Array} o.images each card's NativeImage or null, from awaitCards
 * @param {number} o.scale display scale factor of the window
 * @param {object} o.nativeImage electron.nativeImage
 * @param {Function} o.withinPixels ({ width, height }) => whether a bitmap is small enough
 * @param {string} o.label placeholder text
 * @param {Function} o.log
 * @returns {{ png: Buffer, stills: Array }|null} the encoded frame, and per card
 *   the picture that was drawn for its slot (null: its last still, if any);
 *   null when the dashboard image cannot be read
 */
function composeCards({ image, cards, images, scale, nativeImage, withinPixels, label, log }) {
  const base = pixelsOf(image, withinPixels);
  if (!base) return null;
  const stills = cards.map((card, i) => {
    const box = boxOf(card.rect, scale);
    const part = visiblePart(base, box);
    const current = card.current();
    if (!part) return current ? images[i] : null;
    const draw = (picture) => {
      try {
        const tile = fitted(picture(), box, { nativeImage, withinPixels });
        if (tile) drawTile(base, tile, box, part);
        return !!tile;
      } catch { return false; }
    };
    if (current && draw(() => images[i])) return images[i];
    if (current && card.fallback && draw(() => nativeImage.createFromBuffer(card.fallback))) return null;
    drawPlaceholder(base, part, label, scale);
    log(`Window camera: no picture of browser card ${i + 1} of ${cards.length} (${current ? 'capture failed' : 'page changed'}), drew a placeholder`);
    return null;
  });
  const { data, width, height } = base;
  return { png: nativeImage.createFromBitmap(data, { width, height }).toPNG(), stills };
}

module.exports = { awaitCards, composeCards };
