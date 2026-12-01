'use strict';
// Pruning `<userData>/runtime-updates/`: superseded `<version>-<sha16>`
// runtimes and stale `ws-mcp runtime fetch` leftovers.
//
// No daemon executes from here: every launch copies its package into
// `<userData>/daemon-stages/` first (daemon-package.cjs stage) and LKG records
// those copies. A runtime-updates dir is only a source, read while a connect or
// an apply stages it, and the pending update names one. The caller therefore
// prunes only while no fetch, connect or apply is in flight, and keeps:
//   - the dirs it names (the launched candidate's origin, the pending update),
//   - dirs whose binary matches a digest it names (the running daemon, every
//     LKG entry), in case one was launched by an earlier session,
//   - the KEEP_NEWEST newest usable versions (valid marker, not quarantined),
//   - the newest dir of all, usable or not, so the version the feed offers is
//     not downloaded again on every check.
// Everything else that is `<version>-<sha16>` goes; `*.partial` dirs and
// `.download-*.tmp` files go once older than STALE_MS. The fetch lock,
// quarantine.json and names this shell does not know are never touched.
const fs = require('node:fs');
const path = require('node:path');
const { readMarker } = require('./runtime-candidates.cjs');
const { parseVersion, comparePrecedence } = require('./daemon-version.cjs');

const KEEP_NEWEST = 2;
const STALE_MS = 60 * 60 * 1000;
const MAX_JSON = 64 * 1024;
const RUNTIME_DIR = /^([0-9A-Za-z.-]+)-[0-9a-f]{16}$/;
const PARTIAL_DIR = /^[0-9A-Za-z.-]+-[0-9a-f]{16}\.partial$/;
const DOWNLOAD_FILE = /^\.download-[^/\\]*\.tmp$/;
const PROTECTED = new Set(['.runtime-fetch.lock', 'quarantine.json', 'quarantine.json.tmp']);

function binarySha(dir, platform) {
  try {
    const file = path.join(dir, platform === 'win32' ? 'ws-mcp.exe.metadata.json' : 'ws-mcp.metadata.json');
    if (fs.statSync(file).size > MAX_JSON) return null;
    const sha = JSON.parse(fs.readFileSync(file, 'utf8'))?.binary_sha256;
    return typeof sha === 'string' && /^[0-9a-fA-F]{64}$/.test(sha) ? sha.toLowerCase() : null;
  } catch { return null; }
}

// SemVer 2.0 precedence (0.55.1 above 0.55.1-canary.3), then mtime, then name.
const newestFirst = (a, b) => comparePrecedence(b.version, a.version) || b.mtime - a.mtime || (a.name < b.name ? 1 : -1);

// -> { remove: [name], keep: [name] } for the entries of `runtimeUpdates`.
// keepDirs: dir paths or names to keep; keepSha: binary digests to keep;
// quarantine: quarantine.json entries ({ dir }).
function plan({ runtimeUpdates, keepDirs = [], keepSha = [], quarantine = [], platform = process.platform, now = Date.now() }) {
  let entries;
  try { entries = fs.readdirSync(runtimeUpdates, { withFileTypes: true }); } catch { return { remove: [], keep: [] }; }
  const real = dir => { try { return fs.realpathSync.native(dir); } catch { return path.resolve(dir); } };
  const home = real(runtimeUpdates), named = new Set();
  for (const dir of keepDirs) {
    if (typeof dir !== 'string' || !dir) continue;
    if (!path.isAbsolute(dir)) named.add(dir);
    else if (real(path.dirname(dir)) === home) named.add(path.basename(dir));
  }
  const shas = new Set([...keepSha].filter(Boolean).map(sha => String(sha).toLowerCase()));
  const barred = new Set(quarantine.map(entry => entry && entry.dir));
  const remove = [], runtimes = [];
  for (const entry of entries) {
    const name = entry.name;
    if (PROTECTED.has(name)) continue;
    const full = path.join(runtimeUpdates, name);
    const stale = () => { try { return now - fs.lstatSync(full).mtimeMs >= STALE_MS; } catch { return false; } };
    if (entry.isDirectory() && PARTIAL_DIR.test(name)) { if (stale()) remove.push(name); continue; }
    if (entry.isFile() && DOWNLOAD_FILE.test(name)) { if (stale()) remove.push(name); continue; }
    const match = entry.isDirectory() && RUNTIME_DIR.exec(name);
    if (!match) continue;
    let marker = null;
    try { marker = readMarker(full); } catch {}
    // An unreadable marker (perhaps a newer schema) still ranks by its name.
    const version = parseVersion(marker ? marker.version : match[1]);
    if (!version) continue;
    let mtime = 0;
    try { mtime = fs.statSync(full).mtimeMs; } catch {}
    runtimes.push({ name, version, mtime, usable: !!marker && !barred.has(name), sha: binarySha(full, platform) });
  }
  runtimes.sort(newestFirst);
  const keep = new Set();
  if (runtimes.length) keep.add(runtimes[0].name);
  for (const runtime of runtimes.filter(r => r.usable).slice(0, KEEP_NEWEST)) keep.add(runtime.name);
  for (const runtime of runtimes) {
    if (named.has(runtime.name) || (runtime.sha && shas.has(runtime.sha))) keep.add(runtime.name);
    else if (!keep.has(runtime.name)) remove.push(runtime.name);
  }
  return { remove, keep: runtimes.filter(r => keep.has(r.name)).map(r => r.name) };
}

// Removes what plan() selects, asynchronously (a package tree is thousands of
// files), stopping as soon as busy() reports a fetch, connect or apply.
// -> { removed: [name], failed: [{ name, error }], stopped }
async function prune(options, { busy = () => false, rm = fs.promises.rm } = {}) {
  const { remove } = plan(options);
  const removed = [], failed = [];
  for (const name of remove) {
    if (busy()) return { removed, failed, stopped: true };
    try {
      await rm(path.join(options.runtimeUpdates, name), { recursive: true, force: true, maxRetries: 2 });
      removed.push(name);
    } catch (error) { failed.push({ name, error: error.message }); }
  }
  return { removed, failed, stopped: false };
}

module.exports = { KEEP_NEWEST, STALE_MS, PROTECTED, plan, prune };
