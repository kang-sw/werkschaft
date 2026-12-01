'use strict';
// daemon_package.rs Candidate: select (validate a package root), stage (copy
// it into `daemon-stages/daemon-<rand>`), reopen (revalidate a kept stage in
// place against its recorded binary digest). Validation and copying reuse the
// build scripts (`validateDaemonRoot`, `copyPackage`) so the shell and the
// packager agree on what a daemon package is.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { validateDaemonRoot } = require('../scripts/daemon-selection.cjs');
const { copyPackage, files } = require('../scripts/daemon-stage.cjs');
const { versionCore } = require('./daemon-version.cjs');

const STAGE = 'Cannot stage daemon package';
const PREFIX = '${CLAUDE_PLUGIN_ROOT}/';
const ALNUM = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';

const metadataName = platform => (platform === 'win32' ? 'ws-mcp.exe.metadata.json' : 'ws-mcp.metadata.json');

// A package rejection carrying daemon_package.rs's diagnostic shape: variant,
// tree and a package-relative path, never the user's directories.
class DaemonPackageError extends Error {
  constructor(variant, detail, { tree = null, path: rel = null } = {}) {
    super(detail);
    this.variant = variant;
    this.tree = tree;
    this.path = rel;
  }
}

function classify(error, root) {
  const raw = String(error && error.message || error);
  const prefix = /^Cannot use \S+ daemon at .*?: /;
  let detail = raw.replace(prefix, '');
  if (root) detail = detail.split(root + path.sep).join('').split(root).join('.');
  let match;
  if ((match = /^Unlisted (rsrc|skills) file: (.+)$/.exec(detail))) {
    return new DaemonPackageError('UnexpectedFile', `${match[1]}/${match[2]} is not listed in ${match[1]}/manifest.json`,
      { tree: match[1], path: `${match[1]}/${match[2]}` });
  }
  if ((match = /^(rsrc|skills) hash mismatch: (.+)$/.exec(detail))) {
    return new DaemonPackageError('HashMismatch', `${match[1]}/${match[2]} does not match its recorded SHA-256`, { path: `${match[1]}/${match[2]}` });
  }
  if ((match = /^Invalid (rsrc|skills) manifest/.exec(detail)) || (match = /(rsrc|skills)[\\/]manifest\.json/.exec(detail))) {
    return new DaemonPackageError('MissingManifest', `${match[1]}/manifest.json is missing or invalid`, { tree: match[1], path: `${match[1]}/manifest.json` });
  }
  if (/link or (special file|non-directory)/.test(detail)) return new DaemonPackageError('SymlinkRejected', detail);
  if (/must be absolute/.test(detail)) return new DaemonPackageError('InvalidRoot', 'The daemon package directory cannot be used');
  if (/ENOENT/.test(detail)) return new DaemonPackageError('MissingFile', detail.replace(/^ENOENT: /, ''));
  return new DaemonPackageError('InvalidMetadata', detail);
}

function fingerprints(root, names) {
  const map = new Map();
  for (const rel of names) map.set(rel, crypto.createHash('sha256').update(fs.readFileSync(path.join(root, rel))).digest('hex'));
  return map;
}

function configManifests(root) {
  const plugin = JSON.parse(fs.readFileSync(path.join(root, '.claude-plugin', 'plugin.json'), 'utf8'));
  const value = plugin?.mcpServers?.[plugin.name]?.env?.WS_MCP_CONFIG_MANIFESTS;
  const result = String(value || '').split(';').map(ref => {
    const rel = ref.startsWith(PREFIX) ? ref.slice(PREFIX.length) : ref.startsWith('./') ? ref.slice(2) : ref;
    return path.join(root, ...rel.split('/'));
  });
  if (result.some(file => file.includes(';'))) throw new DaemonPackageError('InvalidRoot', 'The daemon package directory cannot be used');
  return result;
}

// Validates a package root. `source` is a validateDaemonRoot source:
// 'development' relaxes the version match to major.minor (daemon.rs
// `validate(root, development)`); every other source is exact.
function validate(root, source, platform, { inventory = false } = {}) {
  let result;
  try {
    const names = files(root); // refuses links and special files anywhere
    result = validateDaemonRoot(root, source, platform);
    result.names = names;
  } catch (error) {
    throw error instanceof DaemonPackageError ? error : classify(error, root);
  }
  const version = versionCore(result.metadata.version);
  if (!version) throw new DaemonPackageError('InvalidMetadata', `${metadataName(platform)} has no valid version`);
  let manifests;
  try { manifests = configManifests(root); } catch (error) {
    throw error instanceof DaemonPackageError ? error : classify(error, root);
  }
  return {
    source,
    root,
    binary: result.binary,
    version,
    versionText: result.metadata.version,
    buildTime: Math.floor(fs.statSync(result.binary).mtimeMs),
    configManifests: manifests,
    contract: result.contract,
    metadata: result.metadata,
    binarySha256: String(result.metadata.binary_sha256).toLowerCase(),
    fingerprints: inventory ? fingerprints(root, result.names) : null,
    stageName: null,
  };
}

// The bundled package, or the WERKSCHAFT_DAEMON_ROOT development override.
function select(bundled, development, platform, source = 'bundled') {
  return development ? validate(development, 'development', platform, { inventory: true })
    : validate(bundled, source, platform, { inventory: true });
}

// A kept stage revalidated where it is, against its recorded digest.
function reopen(root, binarySha256, platform) {
  const candidate = validate(root, 'development', platform);
  if (candidate.binarySha256 !== String(binarySha256).toLowerCase()) {
    throw new DaemonPackageError('HashMismatch', `${path.basename(candidate.binary)} does not match its recorded SHA-256`,
      { path: path.basename(candidate.binary) });
  }
  candidate.source = 'lkg';
  candidate.stageName = path.basename(root);
  return candidate;
}

// The version a package declares, read without validating it.
function declaredVersion(root, platform) {
  try {
    const value = JSON.parse(fs.readFileSync(path.join(root, metadataName(platform)), 'utf8'));
    return typeof value?.version === 'string' ? value.version : null;
  } catch { return null; }
}

// macOS: a resources dir inside `<X>.app/Contents/Resources` is bounded by the app.
function packageBoundary(resourceRoot, platform) {
  if (platform === 'darwin') {
    const parts = path.resolve(resourceRoot).split(path.sep);
    const n = parts.length;
    if (n >= 3 && parts[n - 1] === 'Resources' && parts[n - 2] === 'Contents' && parts[n - 3].endsWith('.app')) {
      return parts.slice(0, n - 2).join(path.sep) || path.sep;
    }
  }
  return resourceRoot;
}

function randomName(random = crypto.randomBytes) {
  const bytes = random(6);
  let name = 'daemon-';
  for (const byte of bytes) name += ALNUM[byte % ALNUM.length];
  return name;
}

const inside = (child, parent) => child === parent || child.startsWith(parent.endsWith(path.sep) ? parent : parent + path.sep);

// A staged copy that is removed by discard() unless a launch keep()s it first:
// a stage no process ever used does not accumulate.
class Staged {
  constructor(candidate) { this.candidate = candidate; this.kept = false; this.discarded = false; }
  keep() { this.kept = true; return this.candidate; }
  discard() {
    if (this.kept || this.discarded) return;
    this.discarded = true;
    try { fs.rmSync(this.candidate.root, { recursive: true, force: true }); } catch {}
  }
}

function stage(candidate, userData, appResourceRoot, platform) {
  if (!path.isAbsolute(userData || '') || !path.isAbsolute(appResourceRoot || '')) throw new Error(STAGE);
  let dir = null;
  try {
    const container = path.join(userData, 'daemon-stages');
    fs.mkdirSync(container, { recursive: true });
    const actual = fs.realpathSync.native(container);
    for (const origin of [candidate.root, appResourceRoot]) {
      if (inside(actual, fs.realpathSync.native(origin))) throw new Error(STAGE);
    }
    for (let attempt = 0; attempt < 16 && !dir; attempt++) {
      const next = path.join(actual, randomName());
      try { fs.mkdirSync(next, { mode: 0o700 }); dir = next; } catch (error) { if (error.code !== 'EEXIST') throw error; }
    }
    if (!dir) throw new Error(STAGE);
    const source = candidate.source === 'development' ? 'development' : candidate.source === 'staged' ? 'staged' : 'bundled';
    // copyPackage validates the source, copies, compares bytes and validates the copy.
    const copied = copyPackage(candidate.root, dir, source, platform);
    // Executables are type-5 blobs: one stat and one utimes per staged copy.
    // Reopen derives build_time from this inode, just as the Go starter does.
    const stamp = fs.statSync(candidate.binary);
    fs.utimesSync(copied.binary, stamp.atime, stamp.mtime);
    const staged = {
      source, root: dir, binary: copied.binary, version: versionCore(copied.metadata.version),
      versionText: copied.metadata.version, buildTime: Math.floor(stamp.mtimeMs),
      configManifests: configManifests(dir), contract: copied.contract, metadata: copied.metadata,
      binarySha256: String(copied.metadata.binary_sha256).toLowerCase(), fingerprints: fingerprints(dir, files(dir)), stageName: null,
    };
    const same = !!staged.version && staged.version.join('.') === candidate.version.join('.') &&
      staged.fingerprints.size === candidate.fingerprints.size &&
      [...candidate.fingerprints].every(([rel, sha]) => staged.fingerprints.get(rel) === sha) &&
      path.relative(dir, copied.binary) === path.relative(candidate.root, candidate.binary) &&
      JSON.stringify(staged.configManifests.map(p => path.relative(dir, p))) ===
        JSON.stringify(candidate.configManifests.map(p => path.relative(candidate.root, p)));
    if (!same) throw new Error(STAGE);
    staged.source = candidate.source;
    staged.stageName = path.basename(dir);
    staged.origin = candidate.root;
    return new Staged(staged);
  } catch {
    if (dir) { try { fs.rmSync(dir, { recursive: true, force: true }); } catch {} }
    throw new Error(STAGE);
  }
}

module.exports = {
  STAGE, DaemonPackageError, metadataName, validate, select, reopen, declaredVersion, packageBoundary, stage, Staged, randomName,
};
