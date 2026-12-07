const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');

const root = path.join(__dirname, '..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const css = read('../wswhiteboard/assets/page.css') + read('assets/dashboard-overview-agents.css');

const closeEnough = (actual, expected, tolerance, label) => {
  assert.ok(Math.abs(actual - expected) <= tolerance, `${label}: got ${actual}, want ${expected} ±${tolerance}`);
};

const paeth = (a, b, c) => {
  const p = a + b - c, pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
  return pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
};

function decodePNG(buffer) {
  assert.equal(buffer.readUInt32BE(0), 0x89504e47);
  assert.equal(buffer.readUInt32BE(4), 0x0d0a1a0a);
  let offset = 8, width, height, bitDepth, colorType, compressed = [];
  while (offset < buffer.length) {
    const length = buffer.readUInt32BE(offset), type = buffer.toString('ascii', offset + 4, offset + 8);
    const data = buffer.subarray(offset + 8, offset + 8 + length);
    if (type === 'IHDR') {
      width = data.readUInt32BE(0); height = data.readUInt32BE(4);
      bitDepth = data[8]; colorType = data[9];
    } else if (type === 'IDAT') compressed.push(data);
    offset += 12 + length;
    if (type === 'IEND') break;
  }
  assert.equal(bitDepth, 8, 'Chromium screenshot must use 8-bit channels');
  assert.ok(colorType === 2 || colorType === 6, 'Chromium screenshot must use RGB or RGBA pixels');
  const bytesPerPixel = colorType === 6 ? 4 : 3, stride = width * bytesPerPixel;
  const inflated = zlib.inflateSync(Buffer.concat(compressed));
  const unfiltered = Buffer.alloc(width * height * bytesPerPixel);
  let source = 0;
  for (let y = 0; y < height; y++) {
    const filter = inflated[source++], row = y * stride, previous = (y - 1) * stride;
    for (let x = 0; x < stride; x++) {
      const raw = inflated[source++], left = x >= bytesPerPixel ? unfiltered[row + x - bytesPerPixel] : 0;
      const above = y ? unfiltered[previous + x] : 0;
      const upperLeft = y && x >= bytesPerPixel ? unfiltered[previous + x - bytesPerPixel] : 0;
      let value;
      switch (filter) {
        case 0: value = raw; break;
        case 1: value = raw + left; break;
        case 2: value = raw + above; break;
        case 3: value = raw + Math.floor((left + above) / 2); break;
        case 4: value = raw + paeth(left, above, upperLeft); break;
        default: throw new Error(`unsupported PNG filter ${filter}`);
      }
      unfiltered[row + x] = value & 0xff;
    }
  }
  const pixels = Buffer.alloc(width * height * 4);
  for (let i = 0, j = 0; i < unfiltered.length; i += bytesPerPixel, j += 4) {
    pixels[j] = unfiltered[i]; pixels[j + 1] = unfiltered[i + 1]; pixels[j + 2] = unfiltered[i + 2];
    pixels[j + 3] = bytesPerPixel === 4 ? unfiltered[i + 3] : 255;
  }
  return { width, height, pixels };
}

const pixel = (png, x, y) => {
  const offset = (y * png.width + x) * 4;
  return png.pixels.subarray(offset, offset + 4);
};

const centroid = points => points.reduce((sum, point) => ({ x: sum.x + point.x, y: sum.y + point.y }), { x: 0, y: 0 });

function fitCircleCenter(points) {
  // Solve x²+y² = 2cx*x + 2cy*y + c over all painted ring pixels. Unlike a
  // pixel bounding box, this retains subpixel center information at DPR 1.
  const matrix = [[0, 0, 0, 0], [0, 0, 0, 0], [0, 0, 0, 0]];
  for (const point of points) {
    const row = [2 * point.x, 2 * point.y, 1], rhs = point.x * point.x + point.y * point.y;
    for (let r = 0; r < 3; r++) {
      for (let c = 0; c < 3; c++) matrix[r][c] += row[r] * row[c];
      matrix[r][3] += row[r] * rhs;
    }
  }
  for (let pivot = 0; pivot < 3; pivot++) {
    let best = pivot;
    for (let row = pivot + 1; row < 3; row++) if (Math.abs(matrix[row][pivot]) > Math.abs(matrix[best][pivot])) best = row;
    [matrix[pivot], matrix[best]] = [matrix[best], matrix[pivot]];
    const divisor = matrix[pivot][pivot];
    assert.ok(Math.abs(divisor) > 1e-9, 'painted ring points must define a circle');
    for (let c = pivot; c < 4; c++) matrix[pivot][c] /= divisor;
    for (let row = 0; row < 3; row++) {
      if (row === pivot) continue;
      const factor = matrix[row][pivot];
      for (let c = pivot; c < 4; c++) matrix[row][c] -= factor * matrix[pivot][c];
    }
  }
  return { x: matrix[0][3], y: matrix[1][3] };
}

function analyzePaintedPixels(buffer, deviceScaleFactor) {
  const png = decodePNG(buffer), dot = [], ring = [];
  for (let y = 0; y < png.height; y++) {
    for (let x = 0; x < png.width; x++) {
      const [red, green, blue, alpha] = pixel(png, x, y);
      if (alpha === 0) continue;
      // The fixture paints the dot red and the ring green so these masks observe
      // the screenshot rather than reconstructing either shape from CSS.
      if (red > 100 && red > green * 1.5 && red > blue * 1.5) dot.push({ x: x + .5, y: y + .5 });
      if (green > 10 && green > red * 1.4 && green > blue * 1.4) ring.push({ x: x + .5, y: y + .5 });
    }
  }
  assert.ok(dot.length > 0, 'painted dot pixels were not found');
  assert.ok(ring.length > 0, 'painted ring pixels were not found');
  const bounds = points => ({
    minX: Math.min(...points.map(p => p.x)), maxX: Math.max(...points.map(p => p.x)),
    minY: Math.min(...points.map(p => p.y)), maxY: Math.max(...points.map(p => p.y)),
  });
  const dotBounds = bounds(dot), ringBounds = bounds(ring);
  const dotSum = centroid(dot), dotCenter = { x: dotSum.x / dot.length, y: dotSum.y / dot.length };
  const ringCenter = fitCircleCenter(ring);
  const centerErrorCss = Math.hypot(dotCenter.x - ringCenter.x, dotCenter.y - ringCenter.y) / deviceScaleFactor;
  const radial = (point, origin) => Math.hypot(point.x - origin.x, point.y - origin.y);
  const allDotRadius = Math.max(...dot.map(point => radial(point, dotCenter)));
  const angleDelta = (actual, expected) => Math.atan2(Math.sin(actual - expected), Math.cos(actual - expected));
  const directions = { left: Math.PI, right: 0, top: -Math.PI / 2, bottom: Math.PI / 2 };
  const directionalClearance = {};
  for (const [name, angle] of Object.entries(directions)) {
    const ringInSector = ring.filter(point => Math.abs(angleDelta(Math.atan2(point.y - dotCenter.y, point.x - dotCenter.x), angle)) <= Math.PI / 4);
    assert.ok(ringInSector.length > 0, `painted ring pixels were not found in ${name} sector`);
    directionalClearance[name] = Math.min(...ringInSector.map(point => radial(point, dotCenter))) - allDotRadius;
  }
  const clearanceValues = Object.values(directionalClearance);
  return {
    width: png.width,
    height: png.height,
    dotPixels: dot.length,
    ringPixels: ring.length,
    centerErrorCss,
    clearanceCss: Math.min(...clearanceValues) / deviceScaleFactor,
    clearanceSpreadPx: Math.max(...clearanceValues) - Math.min(...clearanceValues),
  };
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined,
  });
  try {
    for (const deviceScaleFactor of [1, 1.25]) {
      const context = await browser.newContext({
        viewport: { width: 320, height: 120 },
        deviceScaleFactor,
      });
      try {
        const page = await context.newPage();
        await page.setContent(`<!doctype html><style>
          ${css}
          html, body { margin: 0; padding: 0; background: rgb(2 2 4); }
          .stage { position: relative; width: 40px; height: 40px; background: rgb(0 0 0); }
          .fixture-row { position: absolute; left: 0; top: 11px; width: 40px; height: 17px; display: flex; align-items: center; justify-content: center; }
          .probe[data-tone="running"] { background: rgb(255 0 0) !important; }
          .probe[data-spinning="true"]::after {
            background: rgb(0 255 0) !important;
            opacity: 1 !important;
          }
        </style><div class="stage"><div class="fixture-row"><span class="probe d-ov-status-dot" data-tone="running" data-spinning="true"></span></div></div>`);

        const geometry = await page.locator('.probe').evaluate(dot => {
          const style = getComputedStyle(dot), after = getComputedStyle(dot, '::after');
          const animations = dot.getAnimations({ subtree: true });
          for (const animation of animations) {
            animation.pause();
            animation.currentTime = 0;
          }
          return {
            dpr: window.devicePixelRatio,
            width: parseFloat(style.width), height: parseFloat(style.height), margin: parseFloat(style.margin),
            transform: style.transform, afterAnimation: after.animationName, animationCount: animations.length,
          };
        });
        assert.equal(geometry.dpr, deviceScaleFactor);
        closeEnough(geometry.width, 6, .5, `dot width at ${deviceScaleFactor}x`);
        closeEnough(geometry.height, 6, .5, `dot height at ${deviceScaleFactor}x`);
        closeEnough(geometry.margin, 1, .5, `dot margin at ${deviceScaleFactor}x`);
        assert.notEqual(geometry.transform, 'none', `spinning dot must share a compositing origin at ${deviceScaleFactor}x`);
        assert.equal(geometry.afterAnimation, 'ws-step-rot');
        assert.ok(geometry.animationCount > 0, `the production ring animation must remain active at ${deviceScaleFactor}x`);

        const clip = await page.locator('.stage').boundingBox();
        const normal = analyzePaintedPixels(await page.screenshot({ clip }), deviceScaleFactor);
        closeEnough(normal.centerErrorCss, 0, .5, `painted center error at ${deviceScaleFactor}x`);
        assert.ok(normal.clearanceCss > 0, `painted radial clearance must be positive at ${deviceScaleFactor}x: ${normal.clearanceCss}`);
        assert.ok(normal.clearanceSpreadPx <= 2, `painted radial clearance must be symmetric at ${deviceScaleFactor}x: spread ${normal.clearanceSpreadPx}px`);

        await page.addStyleTag({ content: '.probe.offset-ring[data-spinning="true"]::after { transform: translate(2px, 2px) !important; }' });
        await page.locator('.probe').evaluate(dot => dot.classList.add('offset-ring'));
        const offset = analyzePaintedPixels(await page.screenshot({ clip }), deviceScaleFactor);
        assert.ok(offset.centerErrorCss > 1, `negative control must reject a 2px ring offset at ${deviceScaleFactor}x: ${offset.centerErrorCss}`);
      } finally {
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
})();
