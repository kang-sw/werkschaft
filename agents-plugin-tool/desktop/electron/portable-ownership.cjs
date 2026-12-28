'use strict';
// Which files a portable update may move (storage type 5: a small file inside
// the signed ZIP, read only when an update is installed). Every shipped file
// is listed by its exact relative path; anything unlisted belongs to the user.
// These checks run before the daemon stops and touch one directory listing per
// owned directory, not every file. The helper must repeat what can change.
const nodeFs = require('node:fs');
const path = require('node:path');
const { randomBytes } = require('node:crypto');
const { safeParts } = require('./zip-reader.cjs');
const { WINDOWS_EXE } = require('./identity.cjs');
const { OWNED, PortableError } = require('./portable-contract.cjs');

const MARKER = 'resources/bundle-type';
const UNINSTALLER = 'uninstall.exe';
const DATA_DIR = 'portable-data';
const MAX_FILES = 65534;
const MAX_BYTES = 16 * 1024 * 1024;
// NTFS also resolves generated 8.3 names (WERKSC~1.EXE) to other files.
const SHORT_ALIAS = /^[^.]{0,7}~\d{1,6}(?:\.[^.]{0,3})?$/;

const fold = name => name.toLowerCase();
const parentOf = rel => rel.slice(0, Math.max(0, rel.lastIndexOf('/')));
const flavour = file => (file.includes('\\') ? path.win32 : path);

function ancestors(files) {
  const dirs = new Set();
  for (const file of files) for (let dir = parentOf(file); dir && !dirs.has(dir); dir = parentOf(dir)) dirs.add(dir);
  return dirs;
}

// Keeps a specific refusal; turns any other failure into `reason`.
async function guarded(reason, run) {
  try { return await run(); } catch (error) {
    if (error instanceof PortableError) throw error;
    throw new PortableError(reason, { code: error.code, problem: error.message });
  }
}

function parseOwnership(text) {
  const refuse = (problem, file) => { throw new PortableError('ownership', { problem, path: file }); };
  let value;
  try { value = JSON.parse(text); } catch { refuse('not JSON'); }
  if (!value || typeof value !== 'object' || Array.isArray(value) ||
      Object.keys(value).sort().join() !== 'files,version' || value.version !== 1 || !Array.isArray(value.files)) {
    refuse('unknown schema');
  }
  const files = value.files;
  if (!files.length || files.length > MAX_FILES) refuse('file count');
  const seen = new Set(), spellings = new Map();
  for (const file of files) {
    if (typeof file !== 'string' || !file || file.endsWith('/')) refuse('not a file name', file);
    let parts;
    // The updater's own ZIP rules: separators, streams, devices, dot names
    // and portable-data.
    try { parts = safeParts(`Werkschaft/${file}`, 'Werkschaft').slice(1); } catch { refuse('unsafe name', file); }
    if (parts.some(part => part.length > 255 || SHORT_ALIAS.test(part))) refuse('unsafe name', file);
    if (fold(file) === UNINSTALLER) refuse('installer file', file);
    if (seen.has(fold(file))) refuse('duplicate name', file);
    seen.add(fold(file));
    for (let dir = parentOf(file); dir; dir = parentOf(dir)) {
      if ((spellings.get(fold(dir)) ?? dir) !== dir) refuse('directory names differ only by case', file);
      spellings.set(fold(dir), dir);
    }
  }
  for (const dir of spellings.keys()) if (seen.has(dir)) refuse('file is also a directory', dir);
  for (const file of [WINDOWS_EXE, MARKER, OWNED]) if (!files.includes(file)) refuse('required file not listed', file);
  return files;
}

async function readOwnership(root, p, fsp) {
  const file = p.join(root, ...OWNED.split('/'));
  const stat = await fsp.lstat(file);
  if (!stat.isFile() || stat.size > MAX_BYTES) throw new PortableError('ownership', { problem: 'not a manifest file', path: OWNED });
  return parseOwnership(await fsp.readFile(file, 'utf8'));
}

// Windows directory listings report every reparse point as a link. Cloud
// placeholders are ordinary files; junctions and mounted volumes are not.
async function kindOf(entry, file, root, fsp) {
  if (entry.isFile()) return 'file';
  if (entry.isDirectory()) return 'dir';
  if (!entry.isSymbolicLink()) return 'special';
  const stat = await fsp.lstat(file);
  if (stat.isFile()) return 'file';
  if (stat.isDirectory() && (await fsp.stat(file)).dev === (await fsp.stat(root)).dev) return 'dir';
  return 'link';
}

// Looks up paths below root as Windows does (ignoring case), never through a
// link, listing each directory at most once.
function lookup(root, p, fsp) {
  const entries = new Map(), listings = new Map();
  function children(dir) { // dir: a found directory entry
    if (!listings.has(dir.file)) {
      listings.set(dir.file, fsp.readdir(dir.file, { withFileTypes: true }).then(list => {
        const names = new Map();
        for (const entry of list) names.set(fold(entry.name), [...(names.get(fold(entry.name)) || []), entry]);
        return names;
      }));
    }
    return listings.get(dir.file);
  }
  // null when absent, else { kind, rel, file }. A path below something that is
  // not a directory yields that thing as { kind: 'blocked', by }.
  async function find(rel) {
    if (!rel) return { kind: 'dir', rel, file: root };
    const parent = await entry(parentOf(rel));
    if (!parent) return null;
    if (parent.kind !== 'dir') return parent.kind === 'blocked' ? parent : { kind: 'blocked', by: parent };
    const found = (await children(parent)).get(rel.slice(rel.lastIndexOf('/') + 1));
    if (!found) return null;
    if (found.length > 1) return { kind: 'ambiguous', rel };
    const file = p.join(parent.file, found[0].name);
    return { kind: await kindOf(found[0], file, root, fsp), rel, file };
  }
  function entry(rel) {
    const key = fold(rel);
    if (!entries.has(key)) entries.set(key, find(key));
    return entries.get(key);
  }
  return { entry, children };
}

// A data directory may not exist yet; resolve links in the part that does.
async function canonical(location, p, fsp) {
  const rest = [];
  for (let at = p.resolve(location); ; at = p.dirname(at)) {
    try { return p.join(await fsp.realpath(at), ...rest); } catch (error) {
      if (error.code !== 'ENOENT' || p.dirname(at) === at) throw error;
      rest.unshift(p.basename(at));
    }
  }
}

async function dataRoots(target, locations, p, fsp) {
  const roots = new Map([[DATA_DIR, DATA_DIR]]);
  for (const location of locations.filter(Boolean)) {
    const relative = p.relative(target, await canonical(location, p, fsp));
    if (!relative) throw new PortableError('data', { problem: 'data is the install directory', path: location });
    if (p.isAbsolute(relative) || relative === '..' || relative.startsWith(`..${p.sep}`)) continue;
    const rel = relative.split(p.sep).join('/');
    roots.set(fold(rel), rel);
  }
  return [...roots.values()];
}

function refuseDataOverlap(files, retain) {
  for (const root of retain.map(fold)) {
    const file = files.find(name => `${fold(name)}/`.startsWith(`${root}/`) || root.startsWith(`${fold(name)}/`));
    if (file) throw new PortableError('data', { problem: 'data overlaps an application file', path: file });
  }
}

// Does what the helper will do: moves a file from the install into a new
// sibling directory. (A drive root often allows new folders but not files.)
async function probeMove(target, p, fsp) {
  const name = `.Werkschaft.probe-${randomBytes(16).toString('hex')}`;
  const dir = p.join(p.dirname(target), name), file = p.join(target, name);
  let made = false, wrote = false;
  try {
    await fsp.mkdir(dir);
    made = true;
    await fsp.writeFile(file, '', { flag: 'wx' });
    wrote = true;
    await fsp.rename(file, p.join(dir, name));
  } finally {
    if (wrote) await fsp.rm(file, { force: true }).catch(() => {});
    if (made) await fsp.rm(dir, { recursive: true, force: true, maxRetries: 3 }).catch(() => {});
  }
}

// Decides whether this install can be updated at all. Paths in oldFiles and
// retain are relative to target with forward slashes.
async function preflightPortable({ execPath, userData, selectedData = [], fs = nodeFs }) {
  const p = flavour(execPath), fsp = fs.promises;
  const target = await guarded('ownership', () => fsp.realpath(p.dirname(execPath)));
  if (p.dirname(target) === target) throw new PortableError('root', { path: target });
  await guarded('mixed', async () => {
    try { await fsp.lstat(p.join(target, UNINSTALLER)); } catch (error) {
      if (error.code === 'ENOENT') return;
      throw error;
    }
    throw new PortableError('mixed', { path: UNINSTALLER });
  });
  const oldFiles = await guarded('ownership', async () => {
    const files = await readOwnership(target, p, fsp);
    if (fold(p.basename(execPath)) !== WINDOWS_EXE) throw new PortableError('ownership', { problem: 'unknown executable' });
    const { entry } = lookup(target, p, fsp);
    for (const file of files) {
      const found = await entry(file);
      if (found?.kind !== 'file') {
        throw new PortableError('ownership', { problem: `owned file is ${found?.by?.kind || found?.kind || 'missing'}`, path: file });
      }
    }
    if ((await fsp.readFile(p.join(target, ...MARKER.split('/')), 'utf8')).trim() !== 'portable') {
      throw new PortableError('ownership', { problem: 'no portable marker', path: MARKER });
    }
    return files;
  });
  const retain = await guarded('data', () => dataRoots(target, [userData, ...selectedData], p, fsp));
  refuseDataOverlap(oldFiles, retain);
  await guarded('writable', () => probeMove(target, p, fsp));
  return { target, oldFiles, retain };
}

// The extracted tree must hold exactly the files its own manifest lists, so
// nothing is installed that a later update would not own.
async function checkStaged({ staged, fs = nodeFs }) {
  const p = flavour(staged), fsp = fs.promises;
  return guarded('ownership', async () => {
    const refuse = (problem, file) => { throw new PortableError('ownership', { problem, path: file }); };
    if (!(await fsp.lstat(staged)).isDirectory()) refuse('staged update is not a directory');
    const files = await readOwnership(staged, p, fsp);
    const missing = new Set(files), dirs = ancestors(files);
    const walk = async (dir, prefix) => {
      for (const entry of await fsp.readdir(dir, { withFileTypes: true })) {
        const rel = prefix + entry.name, file = p.join(dir, entry.name);
        const kind = await kindOf(entry, file, staged, fsp);
        if (kind === 'dir' && dirs.has(rel)) await walk(file, `${rel}/`);
        else if (kind !== 'file' || !missing.delete(rel)) refuse(`unexpected staged ${kind}`, rel);
      }
    };
    await walk(staged, '');
    if (missing.size) refuse('staged file is missing', [...missing][0]);
    return files;
  });
}

// Refuses an extracted update that would land on anything the installed
// manifest does not own. Returns the files to move in.
async function checkIncoming({ target, oldFiles, retain, staged, fs = nodeFs }) {
  const p = flavour(target), fsp = fs.promises;
  const newFiles = await checkStaged({ staged, fs });
  refuseDataOverlap(newFiles, retain);
  return guarded('collision', async () => {
    const old = new Set(oldFiles.map(fold)), oldDirs = ancestors(old);
    const { entry, children } = lookup(target, p, fsp);
    // A directory can become a file only if moving owned files out empties it.
    const emptied = async dir => {
      if (!oldDirs.has(dir.rel)) return false;
      for (const name of (await children(dir)).keys()) {
        if (!(await vacated(await entry(`${dir.rel}/${name}`)))) return false;
      }
      return true;
    };
    const vacated = found => (found.kind === 'file' ? old.has(found.rel) : found.kind === 'dir' && emptied(found));
    for (const file of newFiles) {
      const found = await entry(file);
      if (found && !(await vacated(found.by || found))) {
        throw new PortableError('collision', { path: file, problem: `existing ${(found.by || found).kind} is not owned` });
      }
    }
    return newFiles;
  });
}

module.exports = { parseOwnership, preflightPortable, checkStaged, checkIncoming };
