// The browser worker of prepare.mjs, which bundles it with esbuild. It loads one real place over fetch,
// times one task on the land light, then compares the result with native files: `prepare` with those of
// tt.diag/prepare.py, `sun` with the sun bytes of the native t9ab.
// Another measurement of the same place belongs in `tasks` and can start from loadInput().
//
// Message in:  { task, place, base }   base ends in "/" and serves full/, diagnosis/ and sun
// Message out: { result } or { error, input }, input true for data that is missing or of the wrong size
import { makeCells, needsSun, todoOf } from '../src/scenery/earth/land-light-cells.ts';
import { metresOf, packLevel, prepareLandLight } from '../src/scenery/earth/land-light-prepare.ts';
import { shadeSun } from '../src/scenery/earth/land-light-sun.ts';

// The real places have no missing samples. No height on Earth is this low.
const NO_DATA = -32768;
const LEVELS = [0, 1, 2, 3];
const FINE_LEVELS = [2, 3];
// A native light cell is bounce red, green and blue, open sky and sun.
const NATIVE_BYTES = 5, SUN_BYTE = 4;

class InputError extends Error {}

async function fetched(url) {
  const response = await fetch(url);
  if (!response.ok) throw new InputError(`${url} answered ${response.status}`);
  return response;
}

/** A whole file as an array of the given type. The files are little endian. */
async function arrayOf(Type, url, length) {
  const buffer = await (await fetched(url)).arrayBuffer();
  const bytes = length * Type.BYTES_PER_ELEMENT;
  if (buffer.byteLength !== bytes) throw new InputError(`${url} has ${buffer.byteLength} bytes instead of ${bytes}`);
  return new Type(buffer);
}

/** The call input of one place, as the grids of tt.diag/prepare.py. */
async function loadInput(base) {
  if (new Uint8Array(new Uint16Array([1]).buffer)[0] !== 1) throw new Error('this host is not little endian');
  const text = await (await fetched(`${base}full/meta.txt`)).text();
  const meta = new Map(text.trim().split('\n').map(line => line.trim().split(/\s+/)));
  const number = key => {
    const value = Number(meta.get(key));
    if (!meta.has(key) || !Number.isFinite(value)) throw new InputError(`meta.txt has no number ${key}`);
    return value;
  };
  const width = number('nx'), height = number('ny');
  for (const size of [width, height]) {
    if (!Number.isInteger(size) || size < 2 || size % 2) throw new InputError(`meta.txt has a grid of ${width} x ${height}`);
  }
  const sun = (await (await fetched(`${base}sun`)).text()).trim().split(/\s+/).map(Number);
  if (sun.length !== 3 || !sun.every(Number.isFinite)) throw new InputError('the sun is not three numbers');
  const grids = [];
  for (const l of LEVELS) {
    const spacing = number(`dx${l}`);
    grids.push({
      width, height, spacing, u0: -width * spacing / 2, v0: number(`v0${l}`), noData: NO_DATA,
      samples: await arrayOf(Float32Array, `${base}full/d${l}.f32`, width * height),
      water: await arrayOf(Uint8Array, `${base}full/w${l}.u8`, width * height),
    });
  }
  return { grids, eyeY: number('eyeY'), snowy: number('snowy'), curve: number('curve'), yaw: number('yaw'), sun };
}

/** Native heights as (metres + 3000) * 8 and native use weights of the two fine levels. */
async function loadReference(base, cells) {
  const kept = [], use = [];
  for (const l of LEVELS) kept.push(await arrayOf(Uint16Array, `${base}diagnosis/kept${l}.u16`, cells));
  for (const l of FINE_LEVELS) use.push(await arrayOf(Uint8Array, `${base}diagnosis/use${l}.u8`, cells));
  return { kept, use };
}

function compareUse(own, native) {
  let differing = 0, maxDelta = 0, crossUsed = 0, crossFull = 0;
  for (let k = 0; k < native.length; k++) {
    const a = own[k], b = native[k];
    if (a === b) continue;
    differing++;
    maxDelta = Math.max(maxDelta, Math.abs(a - b));
    if ((a > 0) !== (b > 0)) crossUsed++;
    if ((a === 255) !== (b === 255)) crossFull++;
  }
  return { differing, maxDelta, crossUsed, crossFull, total: native.length };
}

/** A cell without a valid height counts as differing and adds nothing to the largest delta. */
function compareHeights({ codes, valid }, base, native) {
  let differing = 0, invalid = 0, maxDeltaMetres = 0;
  for (let k = 0; k < native.length; k++) {
    if (!(valid[k >>> 5] & (1 << (k & 31)))) {
      invalid++;
      differing++;
      continue;
    }
    const delta = Math.abs(metresOf(codes[k], base) - (native[k] / 8 - 3000));
    if (delta === 0) continue;
    differing++;
    maxDeltaMetres = Math.max(maxDeltaMetres, delta);
  }
  return { differing, invalid, maxDeltaMetres, total: native.length };
}

async function prepare(base) {
  const input = await loadInput(base);

  // Timed: preparation and the packing of all four levels, nothing else.
  const start = performance.now();
  const prepared = prepareLandLight(input);
  const preparedAt = performance.now();
  const packedAt = [preparedAt];
  for (const l of LEVELS) {
    packLevel(prepared, l);
    packedAt.push(performance.now());
  }

  // Not timed. The use weights lie in the arena, so they are compared before anything else touches it.
  const { width, height } = input.grids[0];
  const native = await loadReference(base, width * height);
  const use = FINE_LEVELS.map((level, i) => ({ level, ...compareUse(prepared.use[i], native.use[i]) }));
  const heights = LEVELS.map(level => ({ level, ...compareHeights(packLevel(prepared, level), prepared.heights[level].base, native.kept[level]) }));

  return {
    grid: { width, height, spacings: input.grids.map(grid => grid.spacing) },
    ms: {
      prepare: preparedAt - start,
      pack: LEVELS.map(l => packedAt[l + 1] - packedAt[l]),
      total: packedAt[LEVELS.length] - start,
    },
    offset: prepared.offset,
    top: prepared.top,
    scratchBytes: prepared.scratchBytes,
    heights,
    use,
  };
}

/** The sun bytes of the cells that need their own sun. A cell without a sun value counts as differing. */
function compareSun(sun, cells, native) {
  const f = Math.fround;
  let compared = 0, differing = 0, invalid = 0, maxDelta = 0, overOne = 0;
  for (let k = 0; k < sun.length; k++) {
    if (!(todoOf(cells, k) & needsSun)) continue;
    compared++;
    const value = sun[k];
    if (value !== value) {
      invalid++;
      differing++;
      continue;
    }
    const delta = Math.abs(Math.floor(f(f(value * 255) + 0.5)) - native[NATIVE_BYTES * k + SUN_BYTE]);
    if (delta === 0) continue;
    differing++;
    if (delta > 1) overOne++;
    maxDelta = Math.max(maxDelta, delta);
  }
  return { compared, differing, overOne, invalid, maxDelta, total: sun.length };
}

async function sun(base) {
  const input = await loadInput(base);

  // Timed: preparation, the two bits of work per light cell and one call for the sun of all levels.
  const start = performance.now();
  const prepared = prepareLandLight(input);
  const preparedAt = performance.now();
  const cells = makeCells(prepared);
  const markedAt = performance.now();
  const shaded = shadeSun(input, prepared, cells);
  const shadedAt = performance.now();

  // Not timed. The sun lies in the arena and nothing touches that until it is compared.
  const levels = [];
  for (const level of LEVELS) {
    const own = cells[level];
    const native = await arrayOf(Uint8Array, `${base}diagnosis/hl${level}.bin`, NATIVE_BYTES * own.nx * own.ny);
    levels.push({ level, ...compareSun(shaded.sun[level], own, native) });
  }

  const { width, height } = input.grids[0];
  return {
    grid: { width, height, spacings: input.grids.map(grid => grid.spacing) },
    sun: input.sun,
    yaw: input.yaw,
    direction: shaded.direction,
    ms: {
      prepare: preparedAt - start,
      todo: markedAt - preparedAt,
      pack: shaded.stats.packMs,
      sun: shaded.stats.shadeMs,
      sunCall: shadedAt - markedAt,
      total: shadedAt - start,
    },
    walked: shaded.stats.walked,
    scratchBytes: prepared.scratchBytes,
    levels,
  };
}

const tasks = { prepare, sun };

self.onmessage = async ({ data: { task, place, base } }) => {
  try {
    self.postMessage({ result: { place, ...await tasks[task](base) } });
  } catch (error) {
    self.postMessage({ error: `${place}: ${error.stack || error}`, input: error instanceof InputError });
  }
};
