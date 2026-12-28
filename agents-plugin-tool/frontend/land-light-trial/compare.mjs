// Compares the reference light_step() with the full calculation of one real place, and with its own WASM build.
//
//   node agents-plugin-tool/frontend/land-light-trial/compare.mjs <root> <place>
//
// Reads   <root>/ref/<place>/   meta.txt, use2/3.u8, hl0..3.bin        native light_step()
//         <root>/wasm/<place>/  hl0..3.bin                             the same as WASM
//         <root>/full/<place>/  meta.txt, light0..3.bin, m0..3.bin     direct=1, finish()
// Prints  one JSON object. The exit code is 0 for every finished comparison, whatever the shares are.
// Writes  <root>/evidence/<place>.png and <place>-L0..3.png, the light alone, v increasing upward:
//           columns  left: full calculation, right: reference
//           rows     from the top: sun shadow, open sky (both grey), bounce light (encoded red, green, blue), all three together
//           purple   cells the picture does not use, the same in both columns
//         The detail pictures have one pixel per light cell of the level, the overview one per 32 m from the
//         finest level used there. All are cut to the used cells. The bottom row is only an aid for the eye:
//         fixed white weights, without slope or colour of the ground.
//
// A light cell counts when the reference computes sky and bounce light for it (todo & 2). It differs when any
// of its five bytes is more than 8 away. Line numbers are those of sim/main.rs at 8fd106cd24; positions and
// the mask follow it in f32.
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { crc32, deflateSync } from 'node:zlib';

const f = Math.fround;
const LIMIT = 8;
const CHANNELS = ['bounceRed', 'bounceGreen', 'bounceBlue', 'openSky', 'sunShadow']; // byte order of hl*.bin
const LEVELS = [0, 1, 2, 3];
const OVERVIEW_METRES = 32;
const UNUSED = [96, 0, 96];
const GAP = 8;

const fail = why => { throw new Error(`compare: ${why}`); };

// ---- grids, main.rs#L39-L74

export const grid = (nx, ny, dx, u0, v0) => ({ nx, ny, dx: f(dx), u0: f(u0), v0: f(v0) });
export const centre = (g, i, j) => [f(g.u0 + f(f(i + 0.5) * g.dx)), f(g.v0 + f(f(j + 0.5) * g.dx))];
export const inside = (g, u, v) => u > f(g.u0 + g.dx) && v > f(g.v0 + g.dx) && u < f(g.u0 + f((g.nx - 1) * g.dx)) && v < f(g.v0 + f((g.ny - 1) * g.dx));
const edge = (g, u, v) => Math.min(f(u - g.u0), f(v - g.v0), f(f(g.u0 + f(g.nx * g.dx)) - u), f(f(g.v0 + f(g.ny * g.dx)) - v));
const near = (g, u, v) => Math.trunc(f(f(v - g.v0) / g.dx)) * g.nx + Math.trunc(f(f(u - g.u0) / g.dx));

/** Height grids and light grids of the reference, main.rs#L494-L502. */
export function referenceGrids(meta) {
  const base = grid(768, 416, meta.dx, meta.u0, meta.v0);
  const g32 = grid(768, 416, base.dx / 2, base.u0 / 2, base.v0 / 2);
  const heights = [base, g32, grid(1536, 832, base.dx / 4, g32.u0, g32.v0), grid(2304, 1248, base.dx / 8, g32.u0 * 0.75, g32.v0 * 0.75)];
  return { heights, light: heights.map(g => grid(g.nx / 2, g.ny / 2, g.dx * 2, g.u0, g.v0)) };
}

/** 1 where the reference computes sky and bounce light itself: todo & 2, main.rs#L503-L508. `use` holds use2 and use3 at 2 and 3. */
export function usedCells({ heights, light }, use) {
  // Fully covered by the next finer level, which then draws this ground alone. Only levels 2 and 3 have weights.
  const full = (l, u, v) => l < 4 && inside(heights[l], u, v) && use[l][near(heights[l], u, v)] === 255;
  return LEVELS.map(l => {
    const c = light[l], g = heights[l], out = new Uint8Array(c.nx * c.ny), d = f(1.5 * c.dx);
    const probes = [[0, 0], [d, d], [-d, d], [d, -d], [-d, -d]];
    for (let y = 0; y < c.ny; y++) for (let x = 0; x < c.nx; x++) {
      const [u, v] = centre(c, x, y);
      let on = false;
      if (l < 2) {
        const r = f(Math.sqrt(u * u + v * v));
        on = r < 900 || f(Math.atan2(Math.abs(u), f(v + 700))) <= f(1.3963);
        if (l === 0) on = on && r < 18800 && edge(light[1], u, v) < 400;
      } else {
        for (let b = 0; b < 4 && !on; b++) for (let a = 0; a < 4 && !on; a++) {
          const i = Math.min(Math.max(2 * x + a - 1, 0), g.nx - 1), j = Math.min(Math.max(2 * y + b - 1, 0), g.ny - 1);
          on = use[l][j * g.nx + i] > 0;
        }
      }
      const hidden = () => l > 0 && probes.every(([a, b]) => full(l + 1, f(u + a), f(v + b)));
      if (on && !hidden()) out[y * c.nx + x] = 1;
    }
    return out;
  });
}

// ---- the full calculation at a point

/** Adds `share` of the five unrounded values at a point to `out`. `level` has the grid, rgb and sky in `light`, the shadow in the 4th byte of `m`. */
function addLight(level, u, v, share, out) {
  const { g, light, m } = level;
  // Never the clamped rim of a grid, and never another grid instead of the one asked for.
  if (!inside(g, u, v)) fail(`the point ${u}, ${v} is outside the ${g.dx} m grid`);
  const x = f(f(f(u - g.u0) / g.dx) - 0.5), y = f(f(f(v - g.v0) / g.dx) - 0.5);
  const i = Math.trunc(x), j = Math.trunc(y), fx = x - i, fy = y - j, k = j * g.nx + i;
  for (let c = 0; c < 5; c++) {
    const a = c < 4 ? light : m, o = c < 4 ? c : 3;
    const low = a[4 * k + o] * (1 - fx) + a[4 * (k + 1) + o] * fx;
    const high = a[4 * (k + g.nx) + o] * (1 - fx) + a[4 * (k + g.nx + 1) + o] * fx;
    out[c] += share * (low * (1 - fy) + high * fy);
  }
}

/** Finest grid that holds the point inside its one-cell margin, as sample.py picks heights. */
export function finest(levels, u, v) {
  for (let l = levels.length - 1; l >= 0; l--) if (inside(levels[l].g, u, v)) return l;
  return fail(`no grid of the full calculation holds the point ${u}, ${v}`);
}

/** Level and its share against the next coarser one as the accepted pictures were drawn: pick(), real-ground.ts#L12-L29. */
export function drawn(levels, u, v) {
  for (let l = levels.length - 1; l > 0; l--) {
    const { g } = levels[l], s = (u - g.u0) / (g.nx * g.dx), t = (v - g.v0) / (g.ny * g.dx);
    const m = Math.min(s, 1 - s, t, 1 - t);
    if (m > 0.004) { const q = Math.min((m - 0.004) / (0.03 - 0.004), 1); return [l, q * q * (3 - 2 * q)]; }
  }
  return [0, 1];
}

/** Five bytes per light cell of the full calculation, at the centres of the used cells; 0 elsewhere. */
export function sampleFull(lightGrids, used, levels, blended) {
  const from = LEVELS.map(() => LEVELS.map(() => 0));
  const bytes = LEVELS.map(l => {
    const c = lightGrids[l], out = new Uint8Array(c.nx * c.ny * 5), sum = [0, 0, 0, 0, 0];
    for (let k = 0; k < used[l].length; k++) {
      if (!used[l][k]) continue;
      const [u, v] = centre(c, k % c.nx, Math.trunc(k / c.nx));
      const [level, share] = blended ? drawn(levels, u, v) : [finest(levels, u, v), 1];
      sum.fill(0);
      addLight(levels[level], u, v, share, sum);
      if (share < 1) addLight(levels[level - 1], u, v, 1 - share, sum);
      for (let i = 0; i < 5; i++) out[5 * k + i] = Math.floor(sum[i] + 0.5);
      from[l][level]++;
    }
    return out;
  });
  return { bytes, from };
}

// ---- counting

/** Rows per level and pooled. A cell counts once, however many of its bytes differ. */
export function count(reference, other, used) {
  const row = (level, cells) => ({ level, differing: 0, cells, percent: null, largest: 0, channels: Object.fromEntries(CHANNELS.map(c => [c, 0])) });
  const pooled = row('all', 0);
  const levels = LEVELS.map(l => {
    const r = row(l, 0);
    for (let k = 0; k < used[l].length; k++) {
      if (!used[l][k]) continue;
      let differs = false;
      for (let i = 0; i < 5; i++) {
        const d = Math.abs(reference[l][5 * k + i] - other[l][5 * k + i]);
        if (d > r.largest) r.largest = d;
        if (d > LIMIT) { r.channels[CHANNELS[i]]++; differs = true; }
      }
      r.cells++;
      if (differs) r.differing++;
    }
    pooled.cells += r.cells; pooled.differing += r.differing; pooled.largest = Math.max(pooled.largest, r.largest);
    for (const c of CHANNELS) pooled.channels[c] += r.channels[c];
    return r;
  });
  for (const r of [...levels, pooled]) if (r.cells) r.percent = 100 * r.differing / r.cells;
  return { levels, pooled };
}

// ---- pictures

function png(width, height, rgb) {
  const chunk = (name, data) => {
    const body = Buffer.concat([Buffer.from(name, 'latin1'), data]), out = Buffer.alloc(body.length + 8);
    out.writeUInt32BE(data.length, 0); body.copy(out, 4); out.writeUInt32BE(crc32(body), body.length + 4);
    return out;
  };
  const head = Buffer.alloc(13); head.writeUInt32BE(width, 0); head.writeUInt32BE(height, 4); head.set([8, 2, 0, 0, 0], 8);
  const lines = Buffer.alloc(height * (width * 3 + 1)); // each line starts with filter 0
  for (let y = 0; y < height; y++) lines.set(rgb.subarray(y * width * 3, (y + 1) * width * 3), y * (width * 3 + 1) + 1);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('IDAT', deflateSync(lines)), chunk('IEND', Buffer.alloc(0))]);
}

const ROWS = [
  ['sun shadow', (b, k) => [b[k + 4], b[k + 4], b[k + 4]]],
  ['open sky', (b, k) => [b[k + 3], b[k + 3], b[k + 3]]],
  ['bounce light, encoded', (b, k) => [b[k], b[k + 1], b[k + 2]]],
  ['together, white weights', (b, k) => [0, 1, 2].map(i => 255 * Math.sqrt(Math.min(0.7 * b[k + 4] / 255 + 0.25 * b[k + 3] / 255 + (b[k + i] / 255) ** 2 / 4, 1)))],
];

/** Panels of nx x ny pixels. find(x, y) gives [level, cell], y counting upward, or null where nothing is used. */
export function draw(nx, ny, find, columns) {
  const width = columns.length * nx + (columns.length - 1) * GAP, height = ROWS.length * ny + (ROWS.length - 1) * GAP;
  const rgb = new Uint8ClampedArray(width * height * 3).fill(255);
  for (let y = 0; y < ny; y++) for (let x = 0; x < nx; x++) {
    const at = find(x, y);
    ROWS.forEach(([, colour], r) => columns.forEach((bytes, c) => {
      const line = r * (ny + GAP) + ny - 1 - y;
      rgb.set(at ? colour(bytes[at[0]], 5 * at[1]) : UNUSED, 3 * (line * width + c * (nx + GAP) + x));
    }));
  }
  return { width, height, rgb };
}

/** First and last used column and row of a level, or null. */
function bounds(g, mask) {
  let box = null;
  for (let k = 0; k < mask.length; k++) if (mask[k]) {
    const x = k % g.nx, y = Math.trunc(k / g.nx);
    box ??= [x, y, x, y];
    box[0] = Math.min(box[0], x); box[1] = Math.min(box[1], y); box[2] = Math.max(box[2], x); box[3] = Math.max(box[3], y);
  }
  return box;
}

function pictures(folder, place, light, used, columns) {
  const files = [], boxes = light.map((g, l) => bounds(g, used[l]));
  const save = (name, metres, picture) => {
    const file = path.join(folder, name);
    fs.writeFileSync(file, png(picture.width, picture.height, picture.rgb));
    files.push({ file, metresPerPixel: metres, width: picture.width, height: picture.height });
  };
  fs.mkdirSync(folder, { recursive: true });
  const world = [Infinity, Infinity, -Infinity, -Infinity];
  boxes.forEach((box, l) => { if (!box) return; const g = light[l];
    world[0] = Math.min(world[0], g.u0 + box[0] * g.dx); world[1] = Math.min(world[1], g.v0 + box[1] * g.dx);
    world[2] = Math.max(world[2], g.u0 + (box[2] + 1) * g.dx); world[3] = Math.max(world[3], g.v0 + (box[3] + 1) * g.dx); });
  const cells = n => Math.ceil(n / OVERVIEW_METRES);
  save(`${place}.png`, OVERVIEW_METRES, draw(cells(world[2] - world[0]), cells(world[3] - world[1]), (x, y) => {
    const u = world[0] + (x + 0.5) * OVERVIEW_METRES, v = world[1] + (y + 0.5) * OVERVIEW_METRES;
    for (let l = 3; l >= 0; l--) {
      const g = light[l], i = Math.floor((u - g.u0) / g.dx), j = Math.floor((v - g.v0) / g.dx);
      if (i >= 0 && j >= 0 && i < g.nx && j < g.ny && used[l][j * g.nx + i]) return [l, j * g.nx + i];
    }
    return null;
  }, columns));
  boxes.forEach((box, l) => { if (!box) return; const g = light[l];
    save(`${place}-L${l}.png`, g.dx, draw(box[2] - box[0] + 1, box[3] - box[1] + 1, (x, y) => {
      const k = (box[1] + y) * g.nx + box[0] + x;
      return used[l][k] ? [l, k] : null;
    }, columns)); });
  return files;
}

// ---- files

function readMeta(folder, keys) {
  const file = path.join(folder, 'meta.txt'), meta = {};
  for (const line of fs.readFileSync(file, 'utf8').split(/\r?\n/)) { const at = line.indexOf(' '); if (at > 0) meta[line.slice(0, at)] = Number(line.slice(at + 1)); }
  for (const key of keys) if (!Number.isFinite(meta[key])) fail(`${file} has no number for ${key}`);
  return meta;
}

function readBytes(folder, name, size) {
  const file = path.join(folder, name), bytes = fs.readFileSync(file);
  if (bytes.length !== size) fail(`${file} has ${bytes.length} bytes instead of ${size}`);
  return bytes;
}

export function compare(root, place) {
  const folder = kind => path.join(root, kind, place), size = g => g.nx * g.ny;
  const grids = referenceGrids(readMeta(folder('ref'), ['dx', 'u0', 'v0'])), { heights, light } = grids;
  const use = LEVELS.map(l => l < 2 ? null : readBytes(folder('ref'), `use${l}.u8`, size(heights[l])));
  const [reference, wasm] = ['ref', 'wasm'].map(kind => light.map((g, l) => readBytes(folder(kind), `hl${l}.bin`, 5 * size(g))));
  const meta = readMeta(folder('full'), ['nx', 'ny', ...LEVELS.flatMap(l => [`dx${l}`, `v0${l}`])]);
  const levels = LEVELS.map(l => {
    const dx = f(meta[`dx${l}`]), g = grid(meta.nx, meta.ny, dx, f(-meta.nx * dx) / 2, meta[`v0${l}`]); // main.rs#L557
    return { g, light: readBytes(folder('full'), `light${l}.bin`, 4 * size(g)), m: readBytes(folder('full'), `m${l}.bin`, 4 * size(g)) };
  });
  const used = usedCells(grids, use);
  if (!used.some(mask => mask.includes(1))) fail('the picture uses no light cell');
  const full = sampleFull(light, used, levels, false), blended = sampleFull(light, used, levels, true);
  const files = pictures(path.join(root, 'evidence'), place, light, used, [full.bytes, reference]);
  return {
    place,
    rule: `a used light cell differs when any of its five bytes is more than ${LIMIT} away`,
    usedCells: used.map(mask => mask.reduce((a, b) => a + b, 0)), // the reference prints the same four numbers as "sky and bounce"
    comparisons: {
      refVsFull: { full: 'bilinear in the finest grid that holds the cell centre', cellsPerFullGrid: full.from, ...count(reference, full.bytes, used) },
      refVsBlendedFull: { full: 'levels blended near their edges as the accepted pictures were drawn', cellsPerFullGrid: blended.from, ...count(reference, blended.bytes, used) },
      refVsWasm: count(reference, wasm, used),
    },
    pictures: { columns: ['full calculation', 'reference'], rows: ROWS.map(([name]) => name), up: 'v increases', unusedCells: UNUSED, files },
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  const [root, place, ...rest] = process.argv.slice(2);
  if (!root || !place || rest.length) { console.error('usage: node compare.mjs <root> <place>'); process.exit(2); }
  console.log(JSON.stringify(compare(root, place), null, 2));
}
