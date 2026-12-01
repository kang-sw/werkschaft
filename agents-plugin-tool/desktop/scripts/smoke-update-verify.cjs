'use strict';
/*
 * Shell-update signature check that must run INSIDE real Electron: Electron
 * links BoringSSL (no node:crypto 'blake2b512'), so a verifier that passes
 * under plain Node can still throw in the shipped app.
 *
 *   ELECTRON_RUN_AS_NODE=1 <electron or packaged app binary> scripts/smoke-update-verify.cjs [--app-root DIR]
 *   node scripts/smoke-update-verify.cjs --exe <binary> [--app-root DIR]   # spawns the binary as above
 *
 * --app-root names the app sources whose electron/update-feed.cjs is
 * exercised (default: this desktop directory; a packaged macOS app keeps them
 * in Werkschaft.app/Contents/Resources/app). Prints one JSON report; exit 0
 * only when the genuine payloads verify and every tampered one is rejected.
 * smoke-electron.cjs runs this before each launch.
 */
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { spawnSync } = require('node:child_process');
const { parseArgs } = require('node:util');

const desktop = path.resolve(__dirname, '..');

// The app sources a launch binary ships with, or the dev tree.
function appRootFor(exe, packaged) {
  if (!packaged) return desktop;
  const dir = path.dirname(exe);
  return process.platform === 'darwin' ? path.join(dir, '..', 'Resources', 'app') : path.join(dir, 'resources', 'app');
}

function attempt(fn) {
  try { fn(); return { ok: true }; } catch (error) { return { ok: false, error: error.message }; }
}

function check(appRoot) {
  const feed = require(path.join(appRoot, 'electron', 'update-feed.cjs'));
  const { blake2b512 } = require(path.join(desktop, 'electron', 'blake2b.cjs'));
  const { TAURI_KEY, TAURI_SIGNATURE, base64, manifest, MAC } = require(path.join(desktop, 'test', 'update-fixtures.cjs'));
  const restore = (signature, bytes, pubkey) => new feed.Feed({ platform: MAC, fetch: null, pubkey })
    .restore({ action: 'stable-return', manifest: manifest('2.0.0', bytes, signature) }, '2.0.1-canary.1');

  // A generated minisign key and a prehashed ("ED") signature over a
  // multi-block payload, signed in this runtime with the pure-JS digest.
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ed25519');
  const raw = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url');
  const id = crypto.randomBytes(8);
  const pubkey = base64(['untrusted comment: minisign public key: smoke',
    Buffer.concat([Buffer.from('Ed'), id, raw]).toString('base64')].join('\n'));
  const payload = crypto.randomBytes(300_000);
  const sig = crypto.sign(null, blake2b512(payload), privateKey);
  const comment = 'timestamp:1\tfile:payload\tversion:2.0.0';
  const signature = base64(['untrusted comment: signature from smoke key',
    Buffer.concat([Buffer.from('ED'), id, sig]).toString('base64'), `trusted comment: ${comment}`,
    crypto.sign(null, Buffer.concat([sig, Buffer.from(comment)]), privateKey).toString('base64')].join('\n'));
  const flipped = Buffer.from(payload);
  flipped[200_000] ^= 1;

  const tauri = Buffer.from('test'), tauriTampered = Buffer.from('tesT');
  const results = {
    tauriGenuine: attempt(() => restore(TAURI_SIGNATURE, tauri, TAURI_KEY).verify(tauri)),
    tauriTampered: attempt(() => restore(TAURI_SIGNATURE, tauriTampered, TAURI_KEY).verify(tauriTampered)),
    generatedGenuine: attempt(() => restore(signature, payload, pubkey).verify(payload)),
    generatedTampered: attempt(() => restore(signature, flipped, pubkey).verify(flipped)),
  };
  const rejected = (r) => !r.ok && /signature could not be verified/.test(r.error);
  let nativeBlake2b = true;
  try { crypto.createHash('blake2b512'); } catch { nativeBlake2b = false; }
  const checks = {
    tauriGenuineVerified: results.tauriGenuine.ok,
    tauriTamperedRejected: rejected(results.tauriTampered),
    generatedGenuineVerified: results.generatedGenuine.ok,
    generatedTamperedRejected: rejected(results.generatedTampered),
  };
  return {
    ok: Object.values(checks).every(Boolean), electron: process.versions.electron || null,
    node: process.versions.node, nativeBlake2b, appRoot: fs.realpathSync(appRoot), checks, results,
    bundleType: fs.existsSync(path.join(appRoot, '..', 'bundle-type')) ? fs.readFileSync(path.join(appRoot, '..', 'bundle-type'), 'utf8') : null,
    appImage: process.env.APPIMAGE || null,
    executable: process.execPath,
  };
}

// Runs this script inside `exe` as Node (ELECTRON_RUN_AS_NODE) and parses its report.
function runInElectron(exe, appRoot, env = process.env, spawn = spawnSync) {
  const result = spawn(exe, [__filename, ...(appRoot ? ['--app-root', appRoot] : ['--packaged'])], {
    env: { ...env, ELECTRON_RUN_AS_NODE: '1' }, encoding: 'utf8', timeout: 60_000,
  });
  try {
    return { ...JSON.parse(result.stdout), exe };
  } catch {
    return { ok: false, exe, status: result.status, signal: result.signal, error: result.error && result.error.message,
      stdout: String(result.stdout || '').slice(-2000), stderr: String(result.stderr || '').slice(-2000) };
  }
}

if (require.main === module) {
  const { values } = parseArgs({ options: { 'app-root': { type: 'string' }, exe: { type: 'string' }, packaged: { type: 'boolean' } } });
  const appRoot = values.packaged ? appRootFor(process.execPath, true) : path.resolve(values['app-root'] || desktop);
  let report;
  try {
    report = values.exe ? runInElectron(path.resolve(values.exe), appRoot) : check(appRoot);
  } catch (error) {
    report = { ok: false, error: error && error.stack ? error.stack : String(error) };
  }
  console.log(JSON.stringify(report, null, 2));
  process.exitCode = report.ok ? 0 : 1;
}

module.exports = { appRootFor, check, runInElectron };
