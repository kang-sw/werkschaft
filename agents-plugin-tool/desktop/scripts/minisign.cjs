'use strict';
// Signs updater payloads the way `tauri signer sign` did, without the Tauri
// CLI: a Minisign prehashed ("ED") signature over the payload's BLAKE2b-512
// digest, with a trusted comment that binds `version:<version>`. The `.sig`
// file holds the base64 of the signature text, exactly what the updater feed
// carries and scripts/release-signature.cjs verifies.
//
// Keys are Tauri's: TAURI_SIGNING_PRIVATE_KEY is the base64 of a Minisign
// secret key file (or that file's text, or a path to either), optionally
// scrypt-encrypted with TAURI_SIGNING_PRIVATE_KEY_PASSWORD (empty when unset,
// as the Tauri CLI used it). The key file's BLAKE2b-256 checksum is not
// checked (Node has no BLAKE2b-256); instead the decrypted seed must derive
// the key's own public key, and release packaging also matches it against
// WERKSCHAFT_UPDATER_PUBLIC_KEY, so a wrong password or key fails loudly.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');

const SECRET_BYTES = 158;
const KEYNUM_BYTES = 104;
const PKCS8_ED25519 = Buffer.from('302e020100300506032b657004220420', 'hex');
const SPKI_ED25519 = Buffer.from('302a300506032b6570032100', 'hex');

// libsodium's crypto_pwhash_scryptsalsa208sha256 pickparams (rust-minisign
// raw_scrypt_params): opslimit/memlimit -> scrypt N, r, p.
function scryptParams(opslimit, memlimit) {
  const ops = Math.max(32768, Number(opslimit));
  const r = 8;
  let nLog2 = 1;
  let p;
  // Integer division throughout, as in C.
  if (ops < Math.floor(memlimit / 32)) {
    p = 1;
    const maxN = Math.floor(ops / (r * 4));
    while (nLog2 < 63 && 2 ** nLog2 <= Math.floor(maxN / 2)) nLog2++;
  } else {
    const maxN = Math.floor(memlimit / (r * 128));
    while (nLog2 < 63 && 2 ** nLog2 <= Math.floor(maxN / 2)) nLog2++;
    const maxrp = Math.min(0x3fffffff, Math.floor((ops / 4) / 2 ** nLog2));
    p = Math.floor(maxrp / r);
  }
  if (nLog2 > 20 || p < 1) throw new Error('Unsupported Minisign key derivation limits');
  return { N: 2 ** nLog2, r, p };
}

function base64Strict(value) {
  const bytes = Buffer.from(value, 'base64');
  return bytes.length && bytes.toString('base64') === value ? bytes : null;
}

// The secret key file text from an env value: a path, the base64 of the
// file (Tauri's form), or the file text itself.
function secretKeyText(value) {
  let input = String(value || '').trim();
  if (!input) throw new Error('TAURI_SIGNING_PRIVATE_KEY is empty');
  if (!input.includes('\n') && input.length < 4096 && path.isAbsolute(input) && fs.existsSync(input)) {
    input = fs.readFileSync(input, 'utf8').trim();
  }
  if (input.startsWith('untrusted comment:')) return input;
  const decoded = base64Strict(input.replace(/\s+/g, ''));
  const text = decoded && decoded.toString('utf8');
  if (!text || !text.startsWith('untrusted comment:')) throw new Error('TAURI_SIGNING_PRIVATE_KEY is not a Minisign secret key');
  return text;
}

function privateKeyFromSeed(seed) {
  return crypto.createPrivateKey({ key: Buffer.concat([PKCS8_ED25519, seed]), format: 'der', type: 'pkcs8' });
}

function rawPublicKey(keyObject) {
  return keyObject.export({ format: 'der', type: 'spki' }).subarray(SPKI_ED25519.length);
}

// -> { id: Buffer(8), publicKey: Buffer(32), privateKey: KeyObject }
function secretKey(value, password = '') {
  const lines = secretKeyText(value).split(/\r?\n/);
  const box = base64Strict((lines[1] || '').trim());
  if (!box || box.length !== SECRET_BYTES) throw new Error('Invalid Minisign secret key');
  const sigAlg = box.subarray(0, 2).toString('latin1');
  const kdfAlg = box.subarray(2, 4);
  if (sigAlg !== 'Ed') throw new Error('Unsupported Minisign signature algorithm');
  const salt = box.subarray(6, 38);
  const opslimit = Number(box.readBigUInt64LE(38));
  const memlimit = Number(box.readBigUInt64LE(46));
  const keynum = Buffer.from(box.subarray(54, 54 + KEYNUM_BYTES));
  if (kdfAlg.toString('latin1') === 'Sc') {
    const { N, r, p } = scryptParams(opslimit, memlimit);
    const stream = crypto.scryptSync(Buffer.from(password ?? '', 'utf8'), salt, KEYNUM_BYTES,
      { N, r, p, maxmem: 256 * N * r * p + 16 * 1024 * 1024 });
    for (let i = 0; i < KEYNUM_BYTES; i++) keynum[i] ^= stream[i];
  } else if (!kdfAlg.equals(Buffer.alloc(2))) {
    throw new Error('Unsupported Minisign key derivation algorithm');
  }
  const id = keynum.subarray(0, 8);
  const seed = keynum.subarray(8, 40);
  const publicKey = keynum.subarray(40, 72);
  const privateKey = privateKeyFromSeed(seed);
  if (!rawPublicKey(crypto.createPublicKey(privateKey)).equals(publicKey)) {
    throw new Error('Could not decrypt TAURI_SIGNING_PRIVATE_KEY (wrong TAURI_SIGNING_PRIVATE_KEY_PASSWORD?)');
  }
  return { id: Buffer.from(id), publicKey: Buffer.from(publicKey), privateKey };
}

// Refuses a signing key that does not match the updater public key the app
// is built with (release-signature.cjs publicKey() result).
function assertKeyPair(secret, expected) {
  if (!expected.id.equals(secret.id) || !rawPublicKey(expected.key).equals(secret.publicKey)) {
    throw new Error('TAURI_SIGNING_PRIVATE_KEY does not match WERKSCHAFT_UPDATER_PUBLIC_KEY');
  }
}

async function digestFile(file) {
  const hash = crypto.createHash('blake2b512');
  for await (const chunk of fs.createReadStream(file)) hash.update(chunk);
  return hash.digest();
}

function signatureText(secret, digest, { version, fileName, timestamp }) {
  if (/[\t\r\n]/.test(fileName) || /[\t\r\n]/.test(version)) throw new Error('Invalid trusted comment field');
  const sig = crypto.sign(null, digest, secret.privateKey);
  const comment = `timestamp:${timestamp}\tfile:${fileName}\tversion:${version}`;
  const global = crypto.sign(null, Buffer.concat([sig, Buffer.from(comment)]), secret.privateKey);
  return [
    'untrusted comment: signature from tauri secret key',
    Buffer.concat([Buffer.from('ED'), secret.id, sig]).toString('base64'),
    `trusted comment: ${comment}`,
    global.toString('base64'),
    '',
  ].join('\n');
}

// Writes `<file>.sig` (base64 of the signature text, no newline).
async function signFile(file, secret, { version, timestamp = Math.floor(Date.now() / 1000) } = {}) {
  if (!version) throw new Error('signFile needs the app version');
  const text = signatureText(secret, await digestFile(file), { version, fileName: path.basename(file), timestamp });
  const encoded = Buffer.from(text).toString('base64');
  fs.writeFileSync(`${file}.sig`, encoded, { flag: 'wx' });
  return encoded;
}

// Test and tooling helpers: Minisign key files in Tauri's base64 form.
function encodeSecretKey({ seed, id, password = '', opslimit = 1048576, memlimit = 33554432,
  salt = crypto.randomBytes(32), encrypt = true }) {
  const publicKey = rawPublicKey(crypto.createPublicKey(privateKeyFromSeed(seed)));
  const keynum = Buffer.concat([id, seed, publicKey, Buffer.alloc(32)]);
  if (encrypt) {
    const { N, r, p } = scryptParams(opslimit, memlimit);
    const stream = crypto.scryptSync(Buffer.from(password, 'utf8'), salt, KEYNUM_BYTES,
      { N, r, p, maxmem: 256 * N * r * p + 16 * 1024 * 1024 });
    for (let i = 0; i < KEYNUM_BYTES; i++) keynum[i] ^= stream[i];
  }
  const limits = Buffer.alloc(16);
  limits.writeBigUInt64LE(BigInt(opslimit), 0);
  limits.writeBigUInt64LE(BigInt(memlimit), 8);
  const box = Buffer.concat([Buffer.from('Ed'), encrypt ? Buffer.from('Sc') : Buffer.alloc(2), Buffer.from('B2'),
    salt, limits, keynum]);
  const text = `untrusted comment: rsign encrypted secret key\n${box.toString('base64')}\n`;
  return { secret: Buffer.from(text).toString('base64'), publicKey: encodePublicKey({ id, publicKey }) };
}

function encodePublicKey({ id, publicKey }) {
  const text = `untrusted comment: minisign public key: ${Buffer.from(id).reverse().toString('hex').toUpperCase()}\n` +
    `${Buffer.concat([Buffer.from('Ed'), id, publicKey]).toString('base64')}\n`;
  return Buffer.from(text).toString('base64');
}

module.exports = { scryptParams, secretKeyText, secretKey, assertKeyPair, digestFile, signatureText, signFile,
  encodeSecretKey, encodePublicKey };
