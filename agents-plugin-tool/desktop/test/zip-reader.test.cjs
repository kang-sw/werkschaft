'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const zip = require('../electron/zip-reader.cjs');
const { zipArchive } = require('./e1-fakes.cjs');
const { tmp } = require('./runtime-harness.cjs');

test('ordinary stored and deflated ZIPs extract a single safe tree', async t => {
  const root = tmp(t, 'desktop-update-');
  const entries = [
    { name: 'Werkschaft/' }, { name: 'Werkschaft/resources/a', body: 'stored' },
    { name: 'Werkschaft/deflated', body: 'hello '.repeat(100), method: 8 },
  ];
  assert.deepEqual(await zip.extractZip(zipArchive(entries), root), { entries: 3 });
  assert.equal(fs.readFileSync(path.join(root, 'Werkschaft/resources/a'), 'utf8'), 'stored');
  assert.equal(fs.readFileSync(path.join(root, 'Werkschaft/deflated'), 'utf8'), 'hello '.repeat(100));
});

test('unsafe Windows names, traversal, state injection and links are refused before extraction', async t => {
  for (const name of ['/Werkschaft/a', '../Werkschaft/a', 'Other/a', 'Werkschaft/../a', 'Werkschaft/./a',
    'Werkschaft//a', 'Werkschaft/a\\b', 'Werkschaft/C:/a', 'Werkschaft/a:stream', 'Werkschaft/NUL.txt',
    'Werkschaft/COM1', 'Werkschaft/CONOUT$', 'Werkschaft/NUL .txt', 'Werkschaft/a.', 'Werkschaft/a ', 'Werkschaft/a\0b', 'Werkschaft/portable-data/file']) {
    const root = tmp(t, 'desktop-update-');
    await assert.rejects(zip.extractZip(zipArchive([{ name, body: 'bad' }]), root), /Unsafe|portable-data/);
    assert.deepEqual(fs.readdirSync(root), []);
  }
  for (const mode of [0o120777, 0o020600, 0o060600]) {
    await assert.rejects(zip.extractZip(zipArchive([{ name: 'Werkschaft/link', body: 'target', mode }]), tmp(t, 'desktop-update-')), /links and special/);
  }
});

test('duplicate/case-colliding paths and paths through files are refused', () => {
  for (const entries of [
    [{ name: 'Werkschaft/a' }, { name: 'Werkschaft/a' }],
    [{ name: 'Werkschaft/A' }, { name: 'Werkschaft/a' }],
    [{ name: 'Werkschaft/a' }, { name: 'Werkschaft/a/b' }],
    [{ name: 'Werkschaft/Resources/a' }, { name: 'Werkschaft/resources/b' }],
  ]) assert.throws(() => zip.zipEntries(zipArchive(entries)), /Duplicate|Case-colliding|through a file/);
});

test('corruption, header mismatch, ZIP64, truncated data and expansion overflow are refused', async t => {
  const bytes = zipArchive([{ name: 'Werkschaft/a', body: 'hello'.repeat(100), method: 8 }]);
  const end = bytes.length - 22, central = bytes.readUInt32LE(end + 16);
  for (const mutate of [
    b => b.writeUInt32LE(0xffffffff, central + 24),
    b => b.writeUInt16LE(1, central + 8),
    b => b.writeUInt32LE(0, 0),
    b => b.writeUInt32LE(0x7fffffff, central + 20),
    b => b.writeUInt32LE(0, central + 16),
    b => { b.writeUInt32LE(0x80000001, central + 24); b.writeUInt32LE(0x80000001, 22); },
    b => b.writeUInt32LE(0, end + 16),
  ]) {
    const corrupt = Buffer.from(bytes); mutate(corrupt);
    await assert.rejects(zip.extractZip(corrupt, tmp(t, 'desktop-update-')), /ZIP/);
  }
  for (const truncated of [bytes.subarray(0, 15), bytes.subarray(0, bytes.length - 1)]) {
    await assert.rejects(zip.extractZip(truncated, tmp(t, 'desktop-update-')), /ZIP/);
  }
  const corrupt = Buffer.from(bytes); corrupt[30 + Buffer.byteLength('Werkschaft/a')] ^= 1;
  await assert.rejects(zip.extractZip(corrupt, tmp(t, 'desktop-update-')), /ZIP/);
});

test('extraction never writes through pre-existing paths or staging symlinks', async t => {
  const root = tmp(t, 'desktop-update-'), outside = tmp(t, 'desktop-update-');
  fs.symlinkSync(outside, path.join(root, 'Werkschaft'), process.platform === 'win32' ? 'junction' : 'dir');
  await assert.rejects(zip.extractZip(zipArchive([{ name: 'Werkschaft/a', body: 'bad' }]), root), /must be empty/);
  assert.deepEqual(fs.readdirSync(outside), []);
  await assert.rejects(zip.extractZip(zipArchive([{ name: 'Werkschaft/a' }]), path.join(root, 'Werkschaft')), /must be empty/);
});
