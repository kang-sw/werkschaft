// Times the preparation of the TypeScript land light on real places in a headless browser worker and
// compares its heights and use weights with the native files. With --sun it times the sun of all levels
// after that preparation instead and compares its bytes with the native ones. A measurement by hand, not a test.
//
//   node land-light-trial/prepare.mjs [--sun] <root> [place...]        in agents-plugin-tool/frontend
//
// Needs   npm ci in that folder (esbuild), and Playwright with its chrome-headless-shell, from
//         WS_PLAYWRIGHT_MODULE (its folder) or resolvable as `playwright`, with PLAYWRIGHT_BROWSERS_PATH
//         set if the browser is not in the default place
// Reads   <root>/full/<place>/          meta.txt, d0..3.f32, w0..3.u8
//         <root>/diagnosis/t1/<place>/  kept0..3.u16, use2/3.u8        native, from tt.diag/prepare.py
//         <root>/diagnosis/t9ab/<place>/  hl0..3.bin                   native t9ab, with --sun instead of t1
//         <root>/evidence/<place>.sun   three numbers
// Writes  nothing. Prints one JSON object.
// Exits   0 for a finished measurement, whatever differs; 2 for a wrong call or an input that is missing
//         or of the wrong size; 1 for a failure of the browser or the worker
//
// Recipe on a Linux host, the places f1, valley30 and ywtown below tt.run at the root of the checkout:
//
//   cd agents-plugin-tool/frontend && npm ci
//   export PLAYWRIGHT_BROWSERS_PATH=<browsers> WS_PLAYWRIGHT_MODULE=<node_modules>/playwright
//   nice -n 10 taskset -c 0-3 node land-light-trial/prepare.mjs ../../tt.run
//
// Each place gets a fresh worker, so its code is as cold as on a first call. The worker loads all inputs
// before the clock starts and the native files after it stops. One run per place, no software or hardware
// graphics.
import { statSync } from 'node:fs';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

// Never resolved: the route below answers every request.
const ORIGIN = 'http://land-light.invalid';
const PLACES = ['f1', 'valley30', 'ywtown'];
const ARGS = ['--disable-gpu', '--disable-software-rasterizer', '--disable-webgl'];
const LEVELS = [0, 1, 2, 3];

class InputError extends Error {}

// The native files each task compares with, below <root>/diagnosis/<folder>/<place>/.
const NATIVE = {
  prepare: { folder: 't1', names: [...LEVELS.map(l => `kept${l}.u16`), 'use2.u8', 'use3.u8'] },
  sun: { folder: 't9ab', names: LEVELS.map(l => `hl${l}.bin`) },
};

/** URL path to file for everything the worker may load of one place. */
function filesOf(root, task, place) {
  const full = ['meta.txt', ...LEVELS.flatMap(l => [`d${l}.f32`, `w${l}.u8`])];
  const { folder, names } = NATIVE[task];
  return [
    ...full.map(name => [`/${place}/full/${name}`, path.join(root, 'full', place, name)]),
    ...names.map(name => [`/${place}/diagnosis/${name}`, path.join(root, 'diagnosis', folder, place, name)]),
    [`/${place}/sun`, path.join(root, 'evidence', `${place}.sun`)],
  ];
}

/** Runs one task in a fresh worker of the page and ends the worker however it went. */
function inWorker(page, source, message) {
  return page.evaluate(async ({ source, message }) => {
    const url = URL.createObjectURL(new Blob([source], { type: 'text/javascript' }));
    const worker = new Worker(url);
    try {
      return await new Promise((resolve, reject) => {
        worker.onmessage = event => resolve(event.data);
        worker.onerror = event => reject(new Error(`worker error: ${event.message || 'no message'}`));
        worker.onmessageerror = () => reject(new Error('the answer of the worker cannot be read'));
        worker.postMessage(message);
      });
    } finally {
      worker.terminate();
      URL.revokeObjectURL(url);
    }
  }, { source, message });
}

async function measure(root, task, places) {
  const files = new Map(places.flatMap(place => filesOf(root, task, place)));
  const missing = [...files.values()].filter(file => !statSync(file, { throwIfNoEntry: false })?.isFile());
  if (missing.length) throw new InputError(`missing files:\n${missing.join('\n')}`);

  const bundle = await build({
    entryPoints: [fileURLToPath(new URL('worker.mjs', import.meta.url))],
    bundle: true, write: false, format: 'iife', target: 'es2022', logLevel: 'silent',
  });
  const { chromium } = createRequire(import.meta.url)(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');
  const browser = await chromium.launch({ headless: true, args: ARGS });
  try {
    const context = await browser.newContext();
    await context.route(`${ORIGIN}/**`, route => {
      const at = new URL(route.request().url()).pathname;
      if (at === '/') return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>land light</title>' });
      const file = files.get(at);
      return file ? route.fulfill({ path: file, contentType: 'application/octet-stream' }) : route.fulfill({ status: 404 });
    });
    const page = await context.newPage();
    await page.goto(`${ORIGIN}/`);
    const results = [];
    for (const place of places) {
      const answer = await inWorker(page, bundle.outputFiles[0].text, { task, place, base: `${ORIGIN}/${place}/` });
      if (answer.error) throw new (answer.input ? InputError : Error)(answer.error);
      results.push(answer.result);
    }
    return { browser: browser.version(), args: ARGS, node: process.version, cpu: os.cpus()[0]?.model, parallelism: os.availableParallelism(), places: results };
  } finally {
    await browser.close();
  }
}

const args = process.argv.slice(2);
const task = args.includes('--sun') ? 'sun' : 'prepare';
const [root, ...named] = args.filter(arg => arg !== '--sun');
const places = named.length ? named : PLACES;
try {
  if (!root || !places.every(place => /^[A-Za-z0-9_-]+$/.test(place))) throw new InputError('use: node land-light-trial/prepare.mjs [--sun] <root> [place...]');
  console.log(JSON.stringify(await measure(path.resolve(root), task, places), null, 1));
} catch (error) {
  console.log(JSON.stringify({ error: error.message }, null, 1));
  process.exitCode = error instanceof InputError ? 2 : 1;
}
