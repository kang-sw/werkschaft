// Regression check of the land light output of the three large places, on saved files.
//
//   cd agents-plugin-tool/frontend
//   node land-light-trial/check-output.mjs <native-t9ab> <typescript>
//   node --test land-light-trial/check-output.test.mjs
//
// Reads   <root>/<place>/hl0.bin..hl3.bin in both roots, for f1, valley30 and ywtown.
//         output-sha256.json beside this file: one SHA256 manifest for native t9ab and one for
//         TypeScript 04f88424bc. Never repin from the output under test; the TypeScript pins change
//         only with the lead's approval.
// Checks  every file has 1152 x 624 cells of 5 bytes and the SHA256 of its own backend;
//         native and TypeScript differ by at most 1 per byte, and not at all in the sun byte.
//         The number of differing bytes is reported and never gated.
// Exit    0 passed, 1 a violation or missing data, 2 wrong command line.
import { createHash } from 'node:crypto';
import { readFileSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

export const PLACES = ['f1', 'valley30', 'ywtown'];
export const FILES = [0, 1, 2, 3].map(level => `hl${level}.bin`);
const CELL_BYTES = 5;
const SUN = 4; // index of the sun shadow within a cell
export const FILE_BYTES = 1152 * 624 * CELL_BYTES;

export const sha256 = bytes => createHash('sha256').update(bytes).digest('hex');

export const pinnedManifests = () => JSON.parse(readFileSync(new URL('./output-sha256.json', import.meta.url), 'utf8'));

/**
 * Reads and checks both roots. `manifests` and `fileBytes` are replaced only by the tests.
 * A place is summed over the files that could be compared (`compared` of 4).
 */
export function checkOutput(nativeRoot, typescriptRoot, { manifests = pinnedManifests(), fileBytes = FILE_BYTES } = {}) {
  const failures = [];
  const load = (root, backend, name) => {
    let bytes;
    try {
      bytes = readFileSync(join(root, name));
    } catch (error) {
      failures.push(`${backend} ${name}: cannot read (${error.code ?? error.message})`);
      return null;
    }
    const sized = bytes.length === fileBytes;
    if (!sized) failures.push(`${backend} ${name}: ${bytes.length} bytes, expected ${fileBytes}`);
    const pin = manifests[backend].sha256[name];
    const actual = sha256(bytes);
    if (actual !== pin) failures.push(`${backend} ${name}: SHA256 ${actual}, ${manifests[backend].version} pins ${pin ?? 'nothing'}`);
    return sized ? bytes : null;
  };

  const places = PLACES.map(place => {
    const sum = { place, compared: 0, differing: 0, largest: 0, sunDiffering: 0 };
    for (const file of FILES) {
      const name = `${place}/${file}`;
      const native = load(nativeRoot, 'native', name);
      const typescript = load(typescriptRoot, 'typescript', name);
      if (!native || !typescript) continue;
      sum.compared++;
      for (let i = 0; i < fileBytes; i++) {
        const delta = Math.abs(native[i] - typescript[i]);
        if (delta === 0) continue;
        sum.differing++;
        if (delta > sum.largest) sum.largest = delta;
        if (i % CELL_BYTES === SUN) sum.sunDiffering++;
      }
    }
    if (sum.largest > 1) failures.push(`${place}: native and TypeScript differ by ${sum.largest}, allowed 1`);
    if (sum.sunDiffering > 0) failures.push(`${place}: ${sum.sunDiffering} sun bytes differ, allowed 0`);
    return sum;
  });
  return { places, failures };
}

function main(args) {
  if (args.length !== 2) {
    console.error('usage: node land-light-trial/check-output.mjs <native-t9ab> <typescript>');
    return 2;
  }
  const manifests = pinnedManifests();
  const { places, failures } = checkOutput(args[0], args[1], { manifests });
  console.log(`pins: ${manifests.native.version}; ${manifests.typescript.version}`);
  for (const p of places) {
    console.log(`${p.place}: ${p.differing} differing bytes, largest ${p.largest}, sun ${p.sunDiffering} (${p.compared}/${FILES.length} files compared)`);
  }
  for (const failure of failures) console.log(`FAIL ${failure}`);
  console.log(failures.length ? `failed: ${failures.length} violations` : 'passed');
  return failures.length ? 1 : 0;
}

if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) process.exitCode = main(process.argv.slice(2));
