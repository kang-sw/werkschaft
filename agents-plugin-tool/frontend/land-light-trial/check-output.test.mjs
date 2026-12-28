// node --test land-light-trial/check-output.test.mjs   (from agents-plugin-tool/frontend)
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, truncateSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { checkOutput, FILE_BYTES, FILES, pinnedManifests, PLACES, sha256 } from './check-output.mjs';

const CLI = fileURLToPath(new URL('./check-output.mjs', import.meta.url));
const NAMES = PLACES.flatMap(place => FILES.map(file => `${place}/${file}`));
const BYTES = 20; // four cells; offset 4 is a sun byte
const NAME = 'valley30/hl2.bin';

function tempDir(t) {
  const dir = mkdtempSync(join(tmpdir(), 'land-light-output-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// Two small equal roots and manifests made from them.
function fixture(t) {
  const dir = tempDir(t);
  const data = Buffer.alloc(BYTES, 100);
  const manifest = version => ({ version, sha256: Object.fromEntries(NAMES.map(name => [name, sha256(data)])) });
  const manifests = { native: manifest('native'), typescript: manifest('typescript') };
  const roots = ['native', 'typescript'].map(backend => {
    for (const place of PLACES) mkdirSync(join(dir, backend, place), { recursive: true });
    for (const name of NAMES) writeFileSync(join(dir, backend, name), data);
    return join(dir, backend);
  });
  const run = () => checkOutput(roots[0], roots[1], { manifests, fileBytes: BYTES });
  const change = (offset, value) => {
    const changed = Buffer.from(data);
    changed[offset] = value;
    writeFileSync(join(roots[1], NAME), changed);
    return changed;
  };
  return { roots, manifests, run, change };
}

const valley = result => result.places.find(p => p.place === 'valley30');

test('equal pinned roots pass', t => {
  const { run } = fixture(t);
  const result = run();
  assert.deepEqual(result.failures, []);
  assert.deepEqual(result.places.map(p => [p.compared, p.differing]), [[4, 0], [4, 0], [4, 0]]);
});

test('one changed byte within the allowed difference fails its SHA256', t => {
  const { run, change } = fixture(t);
  change(0, 101);
  const result = run();
  assert.equal(result.failures.length, 1);
  assert.match(result.failures[0], /^typescript valley30\/hl2\.bin: SHA256 /);
  assert.deepEqual(valley(result), { place: 'valley30', compared: 4, differing: 1, largest: 1, sunDiffering: 0 });
});

// The changed file is pinned anew here, so that only the comparison with native can fail.
for (const [title, offset, value, expected] of [
  ['an allowed difference passes', 0, 99, null],
  ['a difference above 1 fails', 0, 102, /differ by 2/],
  ['a differing sun byte fails', 4, 101, /1 sun bytes differ/],
]) {
  test(title, t => {
    const { manifests, run, change } = fixture(t);
    manifests.typescript.sha256[NAME] = sha256(change(offset, value));
    const { failures } = run();
    if (!expected) return assert.deepEqual(failures, []);
    assert.equal(failures.length, 1);
    assert.match(failures[0], expected);
  });
}

test('a missing file and a short file fail and are not compared', t => {
  const { roots, run } = fixture(t);
  rmSync(join(roots[0], NAME));
  truncateSync(join(roots[1], 'f1/hl0.bin'), BYTES - 1);
  const result = run();
  assert.ok(result.failures.some(f => f.startsWith(`native ${NAME}: cannot read`)));
  assert.ok(result.failures.some(f => f.startsWith(`typescript f1/hl0.bin: ${BYTES - 1} bytes`)));
  assert.equal(valley(result).compared, 3);
  assert.equal(result.places[0].compared, 3);
});

test('the pinned manifests name every file and the files have the size of the light grids', () => {
  const manifests = pinnedManifests();
  for (const backend of ['native', 'typescript']) {
    assert.deepEqual(Object.keys(manifests[backend].sha256).sort(), [...NAMES].sort());
    for (const pin of Object.values(manifests[backend].sha256)) assert.match(pin, /^[0-9a-f]{64}$/);
  }
  assert.equal(FILE_BYTES * NAMES.length, 43_130_880);
});

test('the command fails on missing data and on a wrong command line', t => {
  const empty = tempDir(t);
  const missing = spawnSync(process.execPath, [CLI, empty, empty], { encoding: 'utf8' });
  assert.equal(missing.status, 1, missing.stderr);
  assert.equal(missing.stdout.split('\n').filter(line => line.startsWith('FAIL ')).length, 2 * NAMES.length);
  assert.equal(spawnSync(process.execPath, [CLI, empty]).status, 2);
});
