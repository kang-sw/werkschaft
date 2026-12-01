'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zoom = require('../electron/zoom.cjs');

const { Step, LEVELS } = zoom;
const tempFile = () => path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'ws-zoom-')), 'nested', 'page-zoom.json');

test('menu ids map to steps', () => {
  assert.equal(zoom.stepFromMenuId('zoom_in'), Step.In);
  assert.equal(zoom.stepFromMenuId('zoom_in_shifted'), Step.In);
  assert.equal(zoom.stepFromMenuId('zoom_out'), Step.Out);
  assert.equal(zoom.stepFromMenuId('zoom_reset'), Step.Reset);
  assert.equal(zoom.stepFromMenuId('retry'), null);
});

test('the ladder walks, clamps at both ends and tolerates float noise', () => {
  assert.equal(zoom.next(1.0, Step.In), 1.1);
  assert.equal(zoom.next(1.0, Step.Out), 0.9);
  assert.equal(zoom.next(1.1 - 1e-9, Step.In), 1.25);
  assert.equal(zoom.next(3.0, Step.In), 3.0);
  assert.equal(zoom.next(0.5, Step.Out), 0.5);
  assert.equal(zoom.next(2.5, Step.Reset), 1.0);
  assert.equal(zoom.next(1.05, Step.In), 1.1, 'an off-ladder level snaps to the next step');
  assert.equal(zoom.next(1.05, Step.Out), 1.0);
  assert.equal(LEVELS[0], 0.5);
  assert.ok(Object.isFrozen(LEVELS));
});

test('a missing file starts at 1.0; a change persists; unchanged levels write nothing', () => {
  const file = tempFile();
  const store = zoom.openZoom({ file });
  assert.equal(store.current(), 1.0);
  assert.equal(store.change(Step.In, () => true), 1.1);
  assert.equal(fs.readFileSync(file, 'utf8'), '{"schema_version":1,"level":1.1}\n');
  const mtime = fs.statSync(file).mtimeMs;
  fs.writeFileSync(file, 'sentinel');
  assert.equal(store.change(Step.Reset, () => true), 1.0);
  assert.equal(store.change(Step.Reset, () => true), null, 'already at 1.0');
  assert.equal(fs.readFileSync(file, 'utf8'), '{"schema_version":1,"level":1}\n');
  assert.ok(fs.statSync(file).mtimeMs >= mtime);
  assert.equal(zoom.openZoom({ file }).current(), 1.0);
});

test('a refused apply keeps the level and writes nothing', () => {
  const file = tempFile();
  const store = zoom.openZoom({ file });
  assert.equal(store.change(Step.In, () => false), null);
  assert.equal(store.current(), 1.0);
  assert.ok(!fs.existsSync(file));
});

test('a stored level is restored; invalid content falls back to 1.0 and is logged', () => {
  const file = tempFile();
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, '{"schema_version":1,"level":1.5}\n');
  assert.equal(zoom.openZoom({ file }).current(), 1.5);
  for (const text of ['{"schema_version":2,"level":1.5}', '{"schema_version":1,"level":1.3}', '{"schema_version":1,"level":"2"}']) {
    fs.writeFileSync(file, text);
    assert.equal(zoom.openZoom({ file }).current(), 1.0, text);
  }
  const logs = [];
  fs.writeFileSync(file, 'not json');
  assert.equal(zoom.openZoom({ file, log: (m) => logs.push(m) }).current(), 1.0);
  assert.match(logs[0], /Could not restore the page zoom/);
});

test('finish stops later writes; no file means memory only', () => {
  const file = tempFile();
  const store = zoom.openZoom({ file });
  store.finish();
  assert.equal(store.change(Step.In, () => true), 1.1);
  assert.ok(!fs.existsSync(file));
  const memory = zoom.openZoom({});
  assert.equal(memory.change(Step.Out, () => true), 0.9);
  assert.equal(memory.current(), 0.9);
});

test('a failing write is logged, not thrown', () => {
  const logs = [];
  const failing = { readFileSync: () => { const e = new Error('nope'); e.code = 'ENOENT'; throw e; },
    mkdirSync: () => {}, writeFileSync: () => { throw new Error('disk full'); } };
  const store = zoom.openZoom({ file: '/x/page-zoom.json', fs: failing, log: (m) => logs.push(m) });
  assert.equal(store.change(Step.In, () => true), 1.1);
  assert.match(logs[0], /disk full/);
});
