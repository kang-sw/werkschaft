'use strict';
// electron/blake2b.cjs: the pure-JS BLAKE2b-512 the shell uses because
// Electron's BoringSSL has no createHash('blake2b512').
const test = require('node:test');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const { blake2b512, Blake2b512 } = require('../electron/blake2b.cjs');
const f = require('../electron/update-feed.cjs');
const { TAURI_KEY, TAURI_SIGNATURE, makeKey, MAC, manifest } = require('./update-fixtures.cjs');

const native = (bytes) => crypto.createHash('blake2b512').update(bytes).digest();

test('RFC 7693 Appendix A: BLAKE2b-512("abc")', () => {
  assert.equal(blake2b512(Buffer.from('abc')).toString('hex'),
    'ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1' +
    '7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923');
  assert.equal(blake2b512('abc').toString('hex'), blake2b512(Buffer.from('abc')).toString('hex'));
});

test('empty input', () => {
  assert.equal(blake2b512(Buffer.alloc(0)).toString('hex'),
    '786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419' +
    'd25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce');
});

test('matches node:crypto blake2b512 around block boundaries and at 1 MiB', () => {
  for (const size of [0, 1, 127, 128, 129, 255, 256, 1000, (1 << 20) + 13]) {
    const bytes = crypto.randomBytes(size);
    assert.ok(blake2b512(bytes).equals(native(bytes)), `size ${size}`);
  }
});

test('streaming update() in uneven chunks equals the one-shot digest', () => {
  const bytes = crypto.randomBytes(5000);
  for (const step of [1, 7, 127, 128, 129, 1000]) {
    const hash = new Blake2b512();
    for (let i = 0; i < bytes.length; i += step) hash.update(bytes.subarray(i, i + step));
    assert.ok(hash.digest().equals(native(bytes)), `step ${step}`);
  }
  // Exactly one block fed in two halves: the block must stay the final one.
  const block = crypto.randomBytes(128);
  assert.ok(new Blake2b512().update(block.subarray(0, 64)).update(block.subarray(64)).digest().equals(native(block)));
  assert.equal(new Blake2b512().update('abc').digest('hex'), native(Buffer.from('abc')).toString('hex'));
});

test('typed array views and ArrayBuffer inputs hash their own bytes', () => {
  const backing = crypto.randomBytes(400);
  const view = new Uint8Array(backing.buffer, backing.byteOffset + 3, 300);
  assert.ok(blake2b512(view).equals(native(Buffer.from(view))));
  const ab = backing.buffer.slice(backing.byteOffset, backing.byteOffset + 200);
  assert.ok(blake2b512(ab).equals(native(Buffer.from(ab))));
  assert.ok(blake2b512(new DataView(ab)).equals(native(Buffer.from(ab))));
  assert.throws(() => blake2b512(42), TypeError);
});

test('digest() is single-use', () => {
  const hash = new Blake2b512().update('x');
  hash.digest();
  assert.throws(() => hash.digest(), /already/);
  assert.throws(() => hash.update('y'), /already/);
});

test('Offer.verify: a real Tauri minisign signature round-trips through the pure-JS digest', () => {
  const restore = (signature, bytes, pubkey = TAURI_KEY) => new f.Feed({ platform: MAC, fetch: null, pubkey })
    .restore({ action: 'stable-return', manifest: manifest('2.0.0', bytes, signature) }, '2.0.1-canary.1');
  const genuine = Buffer.from('test');
  restore(TAURI_SIGNATURE, genuine).verify(genuine);
  const tampered = Buffer.from('tesT');
  assert.throws(() => restore(TAURI_SIGNATURE, tampered).verify(tampered), /signature could not be verified/);
  // A generated prehashed signature over a multi-block payload.
  const key = makeKey();
  const bytes = crypto.randomBytes(70_000);
  restore(key.sign(bytes, '2.0.0'), bytes, key.pubkey).verify(bytes);
  const flipped = Buffer.from(bytes);
  flipped[40_000] ^= 1;
  assert.throws(() => restore(key.sign(bytes, '2.0.0'), flipped, key.pubkey).verify(flipped), /signature could not be verified/);
});

test('update-feed no longer asks node:crypto for blake2b512', () => {
  const source = require('node:fs').readFileSync(require.resolve('../electron/update-feed.cjs'), 'utf8');
  assert.doesNotMatch(source, /createHash\(\s*['"]blake2b/);
});
