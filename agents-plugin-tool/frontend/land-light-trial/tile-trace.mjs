// Runs tile-trace.ts in Node on one real place: first a small cut with real tiles against the same code without
// a split, then the counts of the whole place. A measurement by hand, not a test. No times are taken.
//
//   node land-light-trial/tile-trace.mjs [--gate] <root> <output.json>        in agents-plugin-tool/frontend
//
// Needs   npm ci in that folder (esbuild)
// Reads   <root>/full/ywtown/{meta.txt,d0..3.f32,w0..3.u8}, <root>/evidence/ywtown.sun, <root>/diagnosis/t9ab/ywtown/hl0..3.bin
// Writes  <output.json>, with --gate only the result of the cut
// Exits   1 for any failure. At the first differing byte it ends before the counts and writes no output
//
// Recipe on a Linux host, tt.run at the root of the checkout:
//
//   nice -n 10 taskset -c 0-3 node land-light-trial/tile-trace.mjs ../../tt.run land-light-trial/tile-counts.json
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const PLACE = 'ywtown', LEVELS = [0, 1, 2, 3], NO_DATA = -32768;
const HALVES = [[0, 312], [312, 624]], THIRDS = [[0, 208], [208, 416], [416, 624]];
const args = process.argv.slice(2), gateOnly = args.includes('--gate'), [root, output] = args.filter(arg => arg !== '--gate');
if (!root || !output) throw new Error('use: node land-light-trial/tile-trace.mjs [--gate] <root> <output.json>');
const here = path.dirname(fileURLToPath(import.meta.url)), earth = path.join(here, '../src/scenery/earth');
const sha = data => createHash('sha256').update(data).digest('hex');

// Calls put into the loops, each at a text that has to be there exactly once.
const home = 'landTiles.home();';
const between = ['for (let x = 1 - odd; x < nx; x += 2 - odd) {', `for (let x = odd ? landTiles.fill.x0 : landTiles.fill.x0 | 1; x < landTiles.fill.x1; x += 2 - odd) { ${home}`];
const CHANGES = {
  'land-light-sun.ts': [
    ['for (let y = 0, k = 0; y < ny; y++) for (let x = 0; x < nx; x++, k++) {',
      `const { shade } = landTiles; for (let y = shade.y0; y < shade.y1; y++) for (let x = shade.x0, k = y * nx + x; x < shade.x1; x += shade.by, k += shade.by) { ${home}`],
    ['for (let y = 0; y < ny; y++) {', 'for (let y = landTiles.fill.y0; y < landTiles.fill.y1; y++) {'],
    between,
    ['let p: number, q: number, r: number, s: number;', 'landTiles.step(m, a, b); let p: number, q: number, r: number, s: number;'],
  ],
  'land-light-cells.ts': [
    ['const height = heightBetween(view, u, v);', 'landTiles.fallback(m, u, v); const height = heightBetween(view, u, v);'],
    ['cells.todo[k >>> 2]! >>> 2 * (k & 3) & 3;', 'landTiles.pool !== null ? landTiles.pool.flags(cells, k) : cells.todo[k >>> 2]! >>> 2 * (k & 3) & 3;'],
    ['view.gaps && (view.valid ?', 'view.gaps && (landTiles.pool !== null ? landTiles.pool.isMissing(view, k) : view.valid ?'],
  ],
  'land-light-gather.ts': [
    ['for (let x = 0; x < nx; x += 2) {', `for (let x = landTiles.shade.x0; x < landTiles.shade.x1; x += 2) { ${home}`],
    between,
    ['let ground: number, hit = m;', 'landTiles.step(m, a, b); let ground: number, hit = m;'],
    ['if (isInside(views[m]!, u, v) && !Number.isNaN(', 'if (isInside(views[m]!, u, v) && (landTiles.fallback(m, u, v), true) && !Number.isNaN('],
  ],
};
const changed = { name: 'calls-in-loops', setup(b) {
  b.onLoad({ filter: /land-light-(sun|cells|gather)\.ts$/ }, ({ path: file }) => {
    let contents = readFileSync(file, 'utf8');
    for (const [from, to] of CHANGES[path.basename(file)]) {
      if (contents.split(from).length !== 2) throw new Error(`${file}: not exactly once: ${from}`);
      contents = contents.replace(from, () => to);
    }
    return { loader: 'ts', resolveDir: path.dirname(file), contents: `import { landTiles } from ${JSON.stringify(path.join(here, 'tile-trace.ts'))};\n${contents}` };
  });
} };
const files = {};
async function load(plugins) {
  const { outputFiles, metafile, warnings } = await build({ entryPoints: [path.join(here, 'tile-trace.ts')], absWorkingDir: path.join(here, '..'), bundle: true, write: false, metafile: true, format: 'esm', target: 'es2022', logLevel: 'warning', plugins });
  if (warnings.length) throw new Error(`esbuild gave ${warnings.length} warnings`);
  for (const name of Object.keys(metafile.inputs)) files[name] = sha(readFileSync(path.join(here, '..', name)));
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].contents).toString('base64')}`);
}

// The input of worker.mjs, from files.
const hashes = {};
function read(name) {
  const data = readFileSync(path.join(root, name));
  hashes[name] = sha(data);
  return data;
}
function arrayOf(Type, name, length) {
  const data = read(name);
  if (data.length !== length * Type.BYTES_PER_ELEMENT) throw new Error(`${name} has ${data.length} bytes instead of ${length * Type.BYTES_PER_ELEMENT}`);
  return new Type(data.buffer.slice(data.byteOffset, data.byteOffset + data.length));
}
function loadInput() {
  const meta = new Map(read(`full/${PLACE}/meta.txt`).toString().trim().split('\n').map(line => line.trim().split(/\s+/)));
  const number = key => {
    const value = Number(meta.get(key));
    if (!meta.has(key) || !Number.isFinite(value)) throw new Error(`meta.txt has no number ${key}`);
    return value;
  };
  const width = number('nx'), height = number('ny'), sun = read(`evidence/${PLACE}.sun`).toString().trim().split(/\s+/).map(Number);
  if (sun.length !== 3 || !sun.every(Number.isFinite)) throw new Error('the sun is not three numbers');
  const grids = LEVELS.map(l => {
    const spacing = number(`dx${l}`);
    return { width, height, spacing, u0: -width * spacing / 2, v0: number(`v0${l}`), noData: NO_DATA,
      samples: arrayOf(Float32Array, `full/${PLACE}/d${l}.f32`, width * height), water: arrayOf(Uint8Array, `full/${PLACE}/w${l}.u8`, width * height) };
  });
  return { grids, eyeY: number('eyeY'), snowy: number('snowy'), curve: number('curve'), yaw: number('yaw'), sun };
}

const sum = row => row.reduce((a, b) => a + b, 0);
/** What one worker does with its band. `slots` is null for the one that reads the grid of the caller. */
function workerOf(band, role, slots, isRemote, payload) {
  const phase = name => {
    const counts = band[name], fetched = slots === null ? [0, 0, 0, 0] : counts.misses[slots], unique = slots === null ? [0, 0, 0, 0] : counts.unique, bytes = fetched.map(n => n * payload[name]);
    return { steps: sum(counts.steps), fetched: sum(fetched), unique: sum(unique), refetched: sum(fetched) - sum(unique), waits: isRemote ? sum(fetched) : 0, bytes: sum(bytes),
      byLevel: { steps: counts.steps, fetched, refetched: fetched.map((n, l) => n - unique[l]), waits: isRemote ? fetched : [0, 0, 0, 0], bytes } };
  };
  return { role, rows: band.rows, slots, sun: phase('sun'), gather: phase('gather') };
}

const plain = await load([]), traced = await load([changed]), input = loadInput(), { cut } = traced;
if (input.grids[0].width !== 2304 || input.grids[0].height !== 1248) throw new Error('the bands are for grids of 2304 by 1248');
const cutRows = [cut.bands[0][0], cut.bands[1][1]];
const first = plain.unsplit(input, [cut.level], cutRows), gates = [traced.gate(first, 'real place', false)];
const { input: holed, holes } = traced.withGaps(first);
gates.push({ ...traced.gate(plain.unsplit(holed, [cut.level], cutRows), 'with missing heights', true), holes });
const total = pick => sum(gates.flatMap(g => g.bands.map(pick)));
const gate = { differing: total(b => b.compared.differing), bytes: total(b => b.compared.bytes), sunValues: total(b => b.compared.sunValues), cellsWithOwnGather: total(b => b.compared.gatheredCells), nonZeroBytes: total(b => b.compared.nonZeroBytes), cuts: gates };
console.log(`GATE EQUAL: ${JSON.stringify({ ...gate, cuts: undefined })}`);

const data = {
  what: 'Tiles that workers of the TypeScript land light would fetch, on the whole of one real place. Counts only, no times.',
  command: 'cd agents-plugin-tool/frontend && nice -n 10 taskset -c 0-3 node land-light-trial/tile-trace.mjs ../../tt.run land-light-trial/tile-counts.json',
  node: process.version,
  options: {
    place: PLACE, heights: [2304, 1248], lightCells: [1152, 624], levels: 4, tileLightCells: 64, rimLightCells: 2, payloadBytes: traced.payloadBytes, slotBytes: traced.slotBytes, slots: traced.capacities,
    levelOrder: { sun: [3, 2, 1, 0], gather: [0, 1, 2, 3] }, sourceCacheEntries: 32768,
  },
  basis: [
    'Lists of four are by level in work, 0 to 3. Rows are half-open rows of light cells.',
    'steps: ground samples of the walks (sun walk, or gather walks of anchors and of cells that fit no anchor), one per loop turn that finds a level, and one per level asked again because of a missing height. Reads of a cell\'s own ground, slopes and the checks of fit are not steps.',
    'A step uses the one tile around its point on the level it reads. Each cell looked at uses the tile of its block once (cellVisits). Everything else that is read lies in the rim of that same tile: the cut fails if not, the whole place takes it over from there.',
    'Order: blocks of 64 x 64 light cells on the edges of the tiles, cut to the band, left to right, then the next row of blocks. Cells between anchors run one column and row behind and are read from the rim of the tile of the block.',
    'The row past the band is done again for its even cells (extraRowSteps, part of steps). No anchors are exchanged.',
    'misses: tiles not held by a pool with that many slots, the one used longest ago going first. The pool is shared by all levels, kept from level to level and emptied between sun and gather. unique: first use in the phase.',
    'Each fetched tile is one blocking request and one copy of its payload. No tiles are asked ahead or together. waits is 0 for a worker that fills its slots itself.',
    'Gather starts when the sun of all bands is done, because tiles hold the finished sun. All sources of bounce light come from sourceAt(), none from levelSources().',
    'A block without any cell to gather is left out without a fetch: its helper saw the work bits in the sun phase (work.emptyBlocks, all levels).',
    'Not counted: preparation, sending back the sun and the bytes of a band, the first message, the last step that fills cells without own light from the level before (not split, not committed yet), headers of messages.',
    'Whole-place counts read whole packed levels and note addresses only. Results of every band are compared with the run without a split all the same.',
  ],
  gate,
};
if (!gateOnly) {
  const job = plain.unsplit(input, LEVELS), native = LEVELS.map(l => arrayOf(Uint8Array, `diagnosis/t9ab/${PLACE}/hl${l}.bin`, 5 * 1152 * 624));
  data.referenceAgainstNative = traced.againstNative(job, native);
  data.bands = {};
  for (const band of [[0, 624], ...HALVES, ...THIRDS]) {
    data.bands[band.join('-')] = traced.countBand(job, band);
    console.log(`BAND ${band.join('-')} EQUAL`);
  }
  const of = ([from, to]) => data.bands[`${from}-${to}`], worker = (band, role, slots, isRemote) => workerOf(of(band), role, slots, isRemote, traced.payloadBytes);
  data.layouts = [
    { name: 'W2: primary fills 64 slots itself, helper 96', workers: [worker(HALVES[0], 'primary', 64, false), worker(HALVES[1], 'helper', 96, true)] },
    ...traced.capacities.map(slots => ({ name: `TS3: primary reads the grid, two helpers ${slots}`, workers: [worker(THIRDS[0], 'primary', null, false), worker(THIRDS[1], 'helper', slots, true), worker(THIRDS[2], 'helper', slots, true)] })),
    ...[64, 96, 130].map(slots => ({ name: `Primary only serves, two helpers ${slots}`, workers: HALVES.map(band => worker(band, 'helper', slots, true)) })),
  ];
}
data.sha256 = { inputs: hashes, sources: { ...files, 'land-light-trial/tile-trace.mjs': sha(readFileSync(fileURLToPath(import.meta.url))) } };
// Lists of numbers and short objects on one line.
const text = JSON.stringify(data, null, 1).replace(/\[\s+([-\d.][-\d.,\s]*?)\s+\]/g, (_, list) => `[${list.replace(/\s+/g, ' ')}]`)
  .replace(/\{\s+([^{}]{1,480}?)\s+\}/g, (_, fields) => `{ ${fields.replace(/\n\s+/g, ' ')} }`);
writeFileSync(output, `${text}\n`);
console.log(`WROTE ${output}`);
