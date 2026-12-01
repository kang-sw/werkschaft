'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { Cache, loadHeader, loadBytes, stage, MAX_METADATA } = require('../electron/update-cache.cjs');

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'update-cache-test-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test('skip and a complete stage survive reopen; an incomplete stage does not (cache.rs parity)', async (t) => {
  const dir = path.join(tmp(t), 'shell-updates');
  const cache = await Cache.open(dir);
  assert.equal(cache.skipped(), null);
  await cache.skip('1.0.1');
  const metadata = { action: 'stable', manifest: {} };
  await stage(cache.stage, metadata, Buffer.from('package'));
  assert.equal(fs.existsSync(`${cache.stage}.partial`), false);
  const reopened = await Cache.open(dir);
  assert.equal(reopened.skipped(), '1.0.1');
  assert.equal(reopened.stage, path.join(dir, 'staged-package'));
  const header = await loadHeader(reopened.stage);
  assert.deepEqual(header.metadata, metadata);
  // The Tauri layout: u32 LE metadata length, then metadata JSON, then bytes.
  const raw = fs.readFileSync(reopened.stage);
  assert.equal(raw.readUInt32LE(0), header.offset - 4);
  assert.equal(raw.subarray(header.offset).toString(), 'package');
  assert.equal((await loadBytes(reopened.stage, header.offset, 7)).toString(), 'package');
  await assert.rejects(loadBytes(reopened.stage, header.offset, 8));
  await assert.rejects(loadBytes(reopened.stage, header.offset, 6));
  await assert.rejects(loadBytes(reopened.stage, header.offset, 0));
  const max = Buffer.alloc(4);
  max.writeUInt32LE(0xffffffff, 0);
  fs.writeFileSync(reopened.stage, max);
  await assert.rejects(loadHeader(reopened.stage));
  fs.writeFileSync(reopened.stage, Buffer.alloc(4));
  await assert.rejects(loadHeader(reopened.stage));
  await reopened.discardStage();
  await reopened.discardStage();
  assert.equal(await loadHeader(reopened.stage), null);
  await assert.rejects(stage(reopened.stage, { action: 'stable', manifest: 'x'.repeat(MAX_METADATA) }, Buffer.from('p')));
});

test('preferences are written only on change and a corrupt file only loses the skip', async (t) => {
  const dir = tmp(t);
  const cache = await Cache.open(dir);
  await cache.skip('2.0.0');
  const file = path.join(dir, 'preferences.json');
  const before = fs.statSync(file).mtimeMs;
  fs.utimesSync(file, new Date(0), new Date(0));
  await cache.skip('2.0.0');
  assert.equal(fs.statSync(file).mtimeMs, 0);
  assert.ok(before > 0);
  fs.writeFileSync(file, '{not json');
  assert.equal((await Cache.open(dir)).skipped(), null);
  fs.writeFileSync(file, JSON.stringify({ schema_version: 2, skipped: '9.9.9' }));
  assert.equal((await Cache.open(dir)).skipped(), null);
});
