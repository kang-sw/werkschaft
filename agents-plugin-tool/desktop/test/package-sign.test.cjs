'use strict';
// Updater signing without the Tauri CLI: Minisign secret keys in Tauri's
// base64 form (scrypt-encrypted or not), prehashed signatures that
// scripts/release-signature.cjs and the release manifest accept, and the
// key checks package.cjs runs before building.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const minisign = require('../scripts/minisign.cjs');
const { publicKey, verifySignature } = require('../scripts/release-signature.cjs');
const { PLATFORMS, payloadNames, writePlatformManifest } = require('../scripts/release.cjs');
const { releaseKeys, signRelease } = require('../scripts/package.cjs');

// Small scrypt limits keep the tests fast; production keys use Tauri's.
const FAST = { opslimit: 32768, memlimit: 1 << 20 };
const tmp = (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-package-sign-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
};
const keyPair = (options = {}) => minisign.encodeSecretKey({ seed: crypto.randomBytes(32), id: crypto.randomBytes(8), ...FAST, ...options });

test('scrypt parameters follow libsodium pickparams', () => {
  // minisign / rsign2 "sensitive" limits (opslimit 2^25, memlimit 2^30).
  assert.deepEqual(minisign.scryptParams(33554432, 1073741824), { N: 2 ** 20, r: 8, p: 1 });
  assert.deepEqual(minisign.scryptParams(1048576, 33554432), { N: 2 ** 15, r: 8, p: 1 });
  assert.deepEqual(minisign.scryptParams(32768, 1 << 20), { N: 2 ** 10, r: 8, p: 1 });
  assert.throws(() => minisign.scryptParams(2 ** 40, 2 ** 40), /Unsupported/);
});

test('decrypts a password-protected key, signs, and release-signature verifies it', async (t) => {
  const { secret, publicKey: pub } = keyPair({ password: 'hunter2' });
  const key = minisign.secretKey(secret, 'hunter2');
  minisign.assertKeyPair(key, publicKey(pub));
  const dir = tmp(t);
  const file = path.join(dir, 'Werkschaft-darwin-arm64.app.tar.gz');
  fs.writeFileSync(file, crypto.randomBytes(4096));
  const signature = await minisign.signFile(file, key, { version: '0.55.0-canary.2', timestamp: 1700000000 });
  assert.equal(fs.readFileSync(`${file}.sig`, 'utf8'), signature);
  assert.doesNotMatch(signature, /\s/);
  const text = Buffer.from(signature, 'base64').toString('utf8');
  assert.match(text, /^untrusted comment: signature from tauri secret key\n/);
  assert.equal(Buffer.from(text.split('\n')[1], 'base64').subarray(0, 10).toString('hex'),
    Buffer.concat([Buffer.from('ED'), key.id]).toString('hex'));
  assert.match(text, /\ntrusted comment: timestamp:1700000000\tfile:Werkschaft-darwin-arm64\.app\.tar\.gz\tversion:0\.55\.0-canary\.2\n/);
  const digest = await minisign.digestFile(file);
  verifySignature(publicKey(pub), signature, digest, '0.55.0-canary.2');
  assert.throws(() => verifySignature(publicKey(pub), signature, digest, '0.55.0'), /does not bind version/);
  assert.throws(() => verifySignature(publicKey(keyPair().publicKey), signature, digest, '0.55.0-canary.2'));
  // A second signing never overwrites an existing .sig.
  await assert.rejects(minisign.signFile(file, key, { version: '0.55.0' }), /EEXIST/);
});

test('accepts unencrypted keys, raw key text and key files', (t) => {
  const { secret, publicKey: pub } = keyPair({ encrypt: false });
  const expected = publicKey(pub);
  minisign.assertKeyPair(minisign.secretKey(secret), expected);
  const text = Buffer.from(secret, 'base64').toString('utf8');
  minisign.assertKeyPair(minisign.secretKey(text), expected);
  const file = path.join(tmp(t), 'key');
  fs.writeFileSync(file, secret);
  minisign.assertKeyPair(minisign.secretKey(file), expected);
  assert.throws(() => minisign.secretKey(''), /empty/);
  assert.throws(() => minisign.secretKey('not a key'), /not a Minisign secret key/);
});

test('a wrong password or a mismatched public key fails before anything is signed', () => {
  const { secret } = keyPair({ password: 'right' });
  assert.throws(() => minisign.secretKey(secret, 'wrong'), /wrong TAURI_SIGNING_PRIVATE_KEY_PASSWORD/);
  const other = keyPair();
  assert.throws(() => minisign.assertKeyPair(minisign.secretKey(secret, 'right'), publicKey(other.publicKey)),
    /does not match WERKSCHAFT_UPDATER_PUBLIC_KEY/);
  assert.throws(() => releaseKeys({ TAURI_SIGNING_PRIVATE_KEY: secret }), /WERKSCHAFT_UPDATER_PUBLIC_KEY is required/);
  assert.throws(() => releaseKeys({ WERKSCHAFT_UPDATER_PUBLIC_KEY: other.publicKey }), /TAURI_SIGNING_PRIVATE_KEY is required/);
  assert.throws(() => releaseKeys({ WERKSCHAFT_UPDATER_PUBLIC_KEY: other.publicKey, TAURI_SIGNING_PRIVATE_KEY: secret,
    TAURI_SIGNING_PRIVATE_KEY_PASSWORD: 'right' }), /does not match/);
  const keys = releaseKeys({ WERKSCHAFT_UPDATER_PUBLIC_KEY: ` ${other.publicKey}\n`, TAURI_SIGNING_PRIVATE_KEY: other.secret });
  assert.equal(keys.pubkey, other.publicKey);
});

test('signRelease writes the exact tauri-<platform>-<arch> asset set release.cjs combines', async (t) => {
  const pair = keyPair({ password: 'p' });
  const keys = releaseKeys({ WERKSCHAFT_UPDATER_PUBLIC_KEY: pair.publicKey, TAURI_SIGNING_PRIVATE_KEY: pair.secret,
    TAURI_SIGNING_PRIVATE_KEY_PASSWORD: 'p' });
  for (const platform of ['darwin', 'win32', 'linux']) {
    const dir = path.join(tmp(t), `tauri-${platform}-${PLATFORMS[platform].arch}`);
    fs.mkdirSync(dir);
    for (const name of payloadNames(platform)) fs.writeFileSync(path.join(dir, name), crypto.randomBytes(512));
    await signRelease(dir, platform, '0.55.0', keys);
    const names = payloadNames(platform);
    assert.deepEqual(fs.readdirSync(dir).sort(), [...names, ...names.map(name => `${name}.sig`), 'platform.json'].sort());
    const manifest = JSON.parse(fs.readFileSync(path.join(dir, 'platform.json'), 'utf8'));
    assert.equal(manifest.version, '0.55.0');
    // writePlatformManifest refuses a directory that already holds platform.json.
    await assert.rejects(writePlatformManifest(dir, platform, '0.55.0', keys.key));
  }
  assert.deepEqual(PLATFORMS.darwin.assets, { 'darwin-aarch64': 'Werkschaft-darwin-arm64.app.tar.gz' });
  assert.deepEqual(PLATFORMS.darwin.downloads, ['Werkschaft-darwin-arm64.dmg']);
  assert.equal(Object.values(PLATFORMS.darwin.assets).includes('Werkschaft-darwin-arm64.dmg'), false);
  assert.deepEqual(PLATFORMS.linux.assets, { 'linux-x86_64-appimage': 'Werkschaft-linux-x64.AppImage' });
  assert.deepEqual(PLATFORMS.win32.assets, {
    'windows-x86_64-nsis': 'Werkschaft-win32-x64-setup.exe', 'windows-x86_64-msi': 'Werkschaft-win32-x64.msi',
    'windows-x86_64-portable': 'Werkschaft-win32-x64-portable.zip',
  });
});
