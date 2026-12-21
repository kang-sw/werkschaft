'use strict';
// lkg.rs: last-known-good (LKG) daemon stages and the collection of stale ones.
//
// `<userData>/daemon-stages/lkg-index.json` (storage type 5, a small pointer
// file) names the newest health-verified stages, at most one per version and
// RETAIN in all. It is written only when a verified stage's path or version
// changes; a relaunch of a recorded stage and an attach-only start write
// nothing. Nothing is ever written inside a `daemon-<rand>` stage.
const fs = require('node:fs');
const path = require('node:path');
const { versionCore, compareCore } = require('./daemon-version.cjs');

const INDEX = 'lkg-index.json';
const RETAIN = 2;
const TRASH = '.gc';
const MAX_JSON = 64 * 1024;

const nowSeconds = (now = Date.now) => Math.floor(now() / 1000);

function validStageName(name) {
  return typeof name === 'string' && /^daemon-[A-Za-z0-9_-]+$/.test(name);
}

function validSha(value) {
  return typeof value === 'string' && /^[0-9A-Fa-f]{64}$/.test(value);
}

function cmpCore(a, b) {
  if (a && b) return compareCore(a, b);
  if (a) return 1;
  if (b) return -1;
  return 0;
}

// Highest version first; a tie goes to the most recent verification.
function newestFirst(a, b) {
  return cmpCore(versionCore(b.version), versionCore(a.version)) || (b.verified_at - a.verified_at);
}

function readSmall(file) {
  const fd = fs.openSync(file, 'r');
  try {
    const buffer = Buffer.alloc(MAX_JSON + 1);
    let length = 0, read;
    while (length < buffer.length && (read = fs.readSync(fd, buffer, length, buffer.length - length, null)) > 0) length += read;
    if (length > MAX_JSON) throw new Error('too large');
    return buffer.subarray(0, length);
  } finally { fs.closeSync(fd); }
}

const isU64 = value => Number.isSafeInteger(value) && value >= 0;

// serde parity: every entry must carry the four typed fields, or the whole
// index is unreadable (and therefore empty).
function parseIndex(bytes) {
  let value;
  try { value = JSON.parse(bytes.toString('utf8')); } catch { return null; }
  if (!value || typeof value !== 'object' || !isU64(value.schema_version) || !Array.isArray(value.entries)) return null;
  const entries = [];
  for (const entry of value.entries) {
    if (!entry || typeof entry !== 'object' || typeof entry.stage !== 'string' || typeof entry.version !== 'string' ||
        typeof entry.binary_sha256 !== 'string' || !isU64(entry.verified_at)) return null;
    entries.push({ stage: entry.stage, version: entry.version, binary_sha256: entry.binary_sha256, verified_at: entry.verified_at });
  }
  return { schema_version: value.schema_version, entries };
}

// The recorded stages, newest first. A missing or unreadable index is empty.
function load(stages) {
  let bytes;
  try { bytes = readSmall(path.join(stages, INDEX)); } catch { return []; }
  const index = parseIndex(bytes);
  if (!index || index.schema_version !== 1) return [];
  const sorted = index.entries
    .filter(entry => validStageName(entry.stage) && versionCore(entry.version) && validSha(entry.binary_sha256))
    .sort(newestFirst);
  // One entry per stage: a duplicated stage (hand-edited or raced index)
  // keeps only its newest record, so fallback never retries one stage
  // under two recorded identities.
  const seenStages = new Set();
  return sorted.filter(entry => {
    if (seenStages.has(entry.stage)) return false;
    seenStages.add(entry.stage);
    return true;
  });
}

const sameEntry = (a, b) => a.stage === b.stage && a.version === b.version &&
  a.binary_sha256 === b.binary_sha256 && a.verified_at === b.verified_at;

// The index after verifying `entry`, or null when it would not change.
function upsert(entries, entry) {
  if (entries.some(known => known.stage === entry.stage && known.version === entry.version)) return null;
  const next = entries.filter(known => known.stage !== entry.stage && known.version !== entry.version);
  next.push(entry);
  next.sort(newestFirst);
  next.length = Math.min(next.length, RETAIN);
  const current = [...entries].sort(newestFirst);
  const changed = next.length !== current.length || next.some((item, index) => !sameEntry(item, current[index]));
  return changed ? next : null;
}

// serde_json::to_vec_pretty(&Index { schema_version: 1, entries }).
function serialize(entries) {
  return JSON.stringify({
    schema_version: 1,
    entries: entries.map(e => ({ stage: e.stage, version: e.version, binary_sha256: e.binary_sha256, verified_at: e.verified_at })),
  }, null, 2);
}

function writeIndex(stages, entries) {
  const partial = path.join(stages, `${INDEX}.tmp`);
  fs.writeFileSync(partial, serialize(entries));
  fs.renameSync(partial, path.join(stages, INDEX));
}

// Records a verified stage; true when the index was rewritten.
function record(stages, entry) {
  const entries = upsert(load(stages), entry);
  if (!entries) return false;
  writeIndex(stages, entries);
  return true;
}

// `<cache>/dashboard/daemon-minor-floor`, read the way the daemon reads it:
// { kind: 'absent' } | { kind: 'at', at: [major, minor] } | { kind: 'unreadable' }.
const Floor = Object.freeze({
  ABSENT: Object.freeze({ kind: 'absent' }),
  UNREADABLE: Object.freeze({ kind: 'unreadable' }),
  at: (major, minor) => Object.freeze({ kind: 'at', at: [major, minor] }),
  parse(raw) {
    const text = String(raw).trim();
    const dot = text.indexOf('.');
    if (dot < 0) return null;
    const number = part => (/^[0-9]+$/.test(part) && Number.isSafeInteger(Number(part)) ? Number(part) : null);
    const major = number(text.slice(0, dot)), minor = number(text.slice(dot + 1));
    return major === null || minor === null ? null : [major, minor];
  },
  read(dashboard) {
    let bytes;
    try { bytes = fs.readFileSync(path.join(dashboard, 'daemon-minor-floor')); } catch (error) {
      return error && error.code === 'ENOENT' ? Floor.ABSENT : Floor.UNREADABLE;
    }
    let text;
    try { text = new TextDecoder('utf-8', { fatal: true }).decode(bytes); } catch { return Floor.UNREADABLE; }
    const parsed = Floor.parse(text);
    return parsed ? Floor.at(parsed[0], parsed[1]) : Floor.UNREADABLE;
  },
  // Only major.minor is compared, as the daemon does.
  admits(floor, version) {
    const core = versionCore(version);
    if (!core) return false;
    if (floor.kind === 'absent') return true;
    if (floor.kind === 'at') return core[0] > floor.at[0] || (core[0] === floor.at[0] && core[1] >= floor.at[1]);
    return false;
  },
  label(floor) {
    if (floor.kind === 'at') return `${floor.at[0]}.${floor.at[1]}`;
    if (floor.kind === 'unreadable') return 'unreadable';
    return null;
  },
});

// The stages the fallback may try, newest first. `excludeSha` (an iterable
// of digests, case-insensitive) removes the just-failed candidate itself
// so a stage that just failed is never offered as its own fallback.
// Duplicate stages keep only their first (newest) record.
function eligible(entries, floor, excludeSha = null) {
  const excluded = new Set();
  if (excludeSha) {
    for (const value of excludeSha) {
      if (typeof value === 'string' && value) excluded.add(value.toLowerCase());
    }
  }
  const seenStages = new Set();
  return (entries || [])
    .filter(entry => entry && Floor.admits(floor, entry.version) &&
      !excluded.has(String(entry.binary_sha256 || '').toLowerCase()))
    .sort(newestFirst)
    .filter(entry => {
      if (seenStages.has(entry.stage)) return false;
      seenStages.add(entry.stage);
      return true;
    });
}

// The singleton daemon's last-running-executable.json digest (lowercase).
function runningSha(dashboard) {
  try {
    const value = JSON.parse(readSmall(path.join(dashboard, 'last-running-executable.json')).toString('utf8'));
    return validSha(value?.binary_sha256) ? value.binary_sha256.toLowerCase() : null;
  } catch { return null; }
}

// The stages collection removes: every stage neither among the RETAIN newest
// recorded ones nor protected (running digest, running version, launched).
function doomed(stages, index, protect = {}) {
  const recorded = index.slice(0, RETAIN).map(entry => entry.stage);
  const runningCore = protect.runningVersion ? versionCore(protect.runningVersion) : null;
  const running = protect.runningSha ? protect.runningSha.toLowerCase() : null;
  return stages.filter(stage => {
    const sameBinary = !!(stage.binarySha256 && running && stage.binarySha256.toLowerCase() === running);
    const stageCore = stage.version ? versionCore(stage.version) : null;
    const sameVersion = !!runningCore && !!stageCore && compareCore(stageCore, runningCore) === 0;
    return !(recorded.includes(stage.name) || protect.launched === stage.name || sameBinary || sameVersion);
  }).map(stage => stage.name);
}

function stageMetadata(root, platform = process.platform) {
  const name = platform === 'win32' ? 'ws-mcp.exe.metadata.json' : 'ws-mcp.metadata.json';
  let value = {};
  try { value = JSON.parse(readSmall(path.join(root, name)).toString('utf8')) || {}; } catch {}
  const field = key => (typeof value[key] === 'string' ? value[key] : null);
  return { version: field('version'), binarySha256: field('binary_sha256') };
}

// Removes stale stages, best effort: rename aside to `<name>.gc` first (a
// stage a Windows process runs from cannot be renamed and is kept whole), then
// remove. `index` defaults to the on-disk index.
function collect(stages, protect = {}, { index, platform = process.platform, log = () => {} } = {}) {
  let listing;
  try { listing = fs.readdirSync(stages, { withFileTypes: true }); } catch { return []; }
  const known = index || load(stages);
  const found = [], trash = [];
  for (const entry of listing) {
    if (!entry.isDirectory()) continue;
    const name = entry.name;
    if (name.endsWith(TRASH) && validStageName(name.slice(0, -TRASH.length))) trash.push(name);
    else if (validStageName(name)) found.push({ name, ...stageMetadata(path.join(stages, name), platform) });
  }
  const removed = [];
  for (const name of doomed(found, known, protect)) {
    const aside = `${name}${TRASH}`;
    try {
      fs.renameSync(path.join(stages, name), path.join(stages, aside));
      trash.push(aside);
      removed.push(name);
    } catch (error) { log(`Kept stage ${name}: it is in use (${error.message})`); }
  }
  for (const name of trash) {
    try { fs.rmSync(path.join(stages, name), { recursive: true }); } catch (error) {
      log(`Could not remove stale stage ${name} yet (${error.message})`);
    }
  }
  return removed;
}

// Memory-first view of one stages directory: the index is read once and
// rewritten only when a verification changes it (performance.md rule 1/2).
class LkgStore {
  constructor(stages, { platform = process.platform, log = () => {}, now = Date.now } = {}) {
    this.stages = stages;
    this.platform = platform;
    this.log = log;
    this.now = now;
    this._entries = null;
  }
  entries() {
    if (!this._entries) this._entries = this.stages ? load(this.stages) : [];
    return this._entries;
  }
  record(entry) {
    if (!this.stages) return false;
    const next = upsert(this.entries(), { verified_at: nowSeconds(this.now), ...entry });
    if (!next) return false;
    fs.mkdirSync(this.stages, { recursive: true });
    writeIndex(this.stages, next);
    this._entries = next;
    return true;
  }
  collect(protect) {
    if (!this.stages) return [];
    return collect(this.stages, protect, { index: this.entries(), platform: this.platform, log: this.log });
  }
}

module.exports = {
  INDEX, RETAIN, TRASH, nowSeconds, validStageName, validSha, newestFirst, load, upsert, serialize, record,
  Floor, eligible, runningSha, doomed, stageMetadata, collect, LkgStore,
};
