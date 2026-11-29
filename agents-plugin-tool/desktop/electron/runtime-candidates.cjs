'use strict';
// Which daemon package to start: the bundled one (`<resources>/daemon`, or the
// WERKSCHAFT_DAEMON_ROOT development override) or a runtime update that
// `ws-mcp runtime fetch` staged under `<userData>/runtime-updates/<version>-<sha16>/`.
// The highest SemVer 2.0 precedence wins; a tie goes to the bundled package.
const fs = require('node:fs');
const path = require('node:path');
const pkg = require('./daemon-package.cjs');
const { versionCore, versionText, comparePrecedence } = require('./daemon-version.cjs');

const MARKER = 'runtime-update.json';
const MAX_JSON = 64 * 1024;

function readSmallJson(file) {
  const stat = fs.statSync(file);
  if (!stat.isFile() || stat.size > MAX_JSON) throw new Error('not a small JSON file');
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

// quarantine.json: { schema_version: 1, entries: [{ dir, version, reason, at }] }.
// A missing or unreadable file is empty.
function readQuarantine(file) {
  try {
    const value = readSmallJson(file);
    if (value?.schema_version !== 1 || !Array.isArray(value.entries)) return [];
    return value.entries.filter(entry => entry && typeof entry.dir === 'string')
      .map(entry => ({ dir: entry.dir, version: String(entry.version ?? ''), reason: String(entry.reason ?? ''), at: String(entry.at ?? '') }));
  } catch { return []; }
}

// Adds one entry (atomic replace). Returns the new list; writes nothing when
// the directory is already quarantined.
function addQuarantine(file, entries, entry) {
  if (entries.some(known => known.dir === entry.dir)) return entries;
  const next = [...entries, { dir: entry.dir, version: entry.version, reason: entry.reason, at: entry.at }];
  fs.mkdirSync(path.dirname(file), { recursive: true });
  const partial = `${file}.tmp`;
  fs.writeFileSync(partial, JSON.stringify({ schema_version: 1, entries: next }, null, 2));
  fs.renameSync(partial, file);
  return next;
}

// The marker `ws-mcp runtime fetch` writes, validated against its directory.
function readMarker(dir) {
  const marker = readSmallJson(path.join(dir, MARKER));
  if (marker?.schema_version !== 1 || typeof marker.version !== 'string' || !versionCore(marker.version) ||
      typeof marker.archive_sha256 !== 'string' || !/^[0-9a-f]{64}$/.test(marker.archive_sha256) ||
      !Number.isSafeInteger(marker.min_shell_api) || typeof marker.mcp_protocol !== 'string') {
    throw new Error('invalid runtime-update.json');
  }
  if (path.basename(dir) !== `${marker.version}-${marker.archive_sha256.slice(0, 16)}`) throw new Error('marker does not name its directory');
  return marker;
}

// The bundled contract's mcp_protocol, read without validating the package.
function bundledProtocol(root) {
  try {
    const contract = readSmallJson(path.join(root, 'runtime.json'));
    return typeof contract?.mcp_protocol === 'string' ? contract.mcp_protocol : null;
  } catch { return null; }
}

// Every usable staged runtime under `runtimeUpdates`. `skipped` collects
// { dir, reason } for logging.
function listStaged({ runtimeUpdates, quarantine = [], apiVersion, mcpProtocol, platform = process.platform, skipped = [] }) {
  let names;
  try { names = fs.readdirSync(runtimeUpdates, { withFileTypes: true }); } catch { return []; }
  const result = [];
  for (const entry of names) {
    const name = entry.name;
    if (!entry.isDirectory() || name.endsWith('.partial') || name.startsWith('.')) continue;
    try {
      result.push(examineStaged(path.join(runtimeUpdates, name), { quarantine, apiVersion, mcpProtocol, platform }));
    } catch (error) { skipped.push({ dir: name, reason: error.message }); }
  }
  return result;
}

// One staged runtime directory as a candidate, or throws why it is unusable.
function examineStaged(dir, { quarantine = [], apiVersion, mcpProtocol, platform = process.platform }) {
  const name = path.basename(dir);
  if (name.endsWith('.partial')) throw new Error('partial');
  if (quarantine.some(entry => entry.dir === name)) throw new Error('quarantined');
  const marker = readMarker(dir);
  if (marker.min_shell_api > apiVersion) throw new Error('min_shell_api');
  if (!mcpProtocol || marker.mcp_protocol !== mcpProtocol) throw new Error('mcp_protocol');
  const candidate = pkg.select(dir, null, platform, 'staged');
  // The whole version, prerelease included: the marker (and so the directory
  // name) ranks the runtime, so it must be the package's own.
  if (comparePrecedence(candidate.metadata?.version, marker.version) !== 0) throw new Error('marker version mismatch');
  if (candidate.contract?.mcp_protocol !== mcpProtocol) throw new Error('package mcp_protocol mismatch');
  candidate.source = 'staged';
  candidate.marker = marker;
  candidate.dirName = name;
  return candidate;
}

// A candidate's full declared version (its metadata), else its core.
const fullVersion = candidate => (typeof candidate.metadata?.version === 'string' ? candidate.metadata.version : versionText(candidate.version));

// The highest SemVer precedence among the valid candidates (0.55.1 outranks
// 0.55.1-canary.3; canary.10 outranks canary.2); a tie goes to the first
// listed (callers list the bundled candidate first). Null when none.
function pickHighest(candidates) {
  let best = null;
  for (const candidate of candidates) {
    if (!best || comparePrecedence(fullVersion(candidate), fullVersion(best)) > 0) best = candidate;
  }
  return best;
}

// The candidate to stage and launch. Development override pins selection
// (staged runtimes are ignored). Throws the bundled rejection when nothing is
// usable.
function selectCandidate({ resourcesDir, development, runtimeUpdates, quarantine, apiVersion, platform, bundledOnly = false, skipped = [] }) {
  if (development) return pkg.select(null, development, platform);
  const bundledRoot = path.join(resourcesDir, 'daemon');
  let bundled = null, rejection = null;
  try { bundled = pkg.select(bundledRoot, null, platform, 'bundled'); } catch (error) { rejection = error; }
  const staged = bundledOnly ? [] : listStaged({ runtimeUpdates, quarantine, apiVersion, mcpProtocol: bundledProtocol(bundledRoot), platform, skipped });
  const best = pickHighest([...(bundled ? [bundled] : []), ...staged]);
  if (!best) throw rejection || new pkg.DaemonPackageError('Unavailable', 'No daemon package is available');
  return best;
}

// The pending update's directory as a candidate; a rejection keeps its
// variant (a package error) or becomes 'Unavailable' (marker/gates).
function stagedCandidate({ dir, quarantine = [], apiVersion, mcpProtocol, platform }) {
  try { return examineStaged(dir, { quarantine, apiVersion, mcpProtocol, platform }); } catch (error) {
    if (error instanceof pkg.DaemonPackageError) throw error;
    throw new pkg.DaemonPackageError('Unavailable', `The runtime update ${path.basename(dir)} cannot be used: ${error.message}`);
  }
}

module.exports = {
  MARKER, readQuarantine, addQuarantine, readMarker, bundledProtocol, listStaged, examineStaged, pickHighest, selectCandidate, stagedCandidate,
};
