'use strict';
// Layer 3 startup leftover sweep (Windows NSIS installs only).
//
// Pure injected module: no Electron import, no synchronous I/O, no process
// spawning. `runStartupSweep` is async, resolves even on filesystem or
// logging errors, and returns { removed, skipped, failed } counts where each
// count is per top-level candidate (one `.old-*` backup directory, one
// updater temp directory, or one skipped/failed whole sweep section):
//   removed - candidate fully deleted under the guards below;
//   skipped - candidate positively preserved by policy (unmarked, active or
//             ambiguous liveness, invalid marker/manifest, residual unknown
//             or reparse payload, lock held by a peer, ...);
//   failed  - a filesystem operation errored during an attempted deletion
//             (e.g. a locked file) or a section listing failed. The marker
//             is preserved so a later sweep can retry.
//
// Two deletion scopes, both under the same guards (platform win32, exe
// basename werkschaft-desktop.exe, resources\bundle-type === 'nsis'):
//
// 1. Install root: `<dirname(execPath)>\.old-<pid>-<tick>-<counter>` backups
//    left by bridge.nsi. A backup is disposable only when ALL hold, rechecked
//    under the shared install lock immediately before mutation:
//      - regular `.werkschaft-committed` marker (no symlink) whose content is
//        exactly the backup basename (ASCII, no newline);
//      - no `.stage` child (staging must be absent at commit);
//      - the installed `resources\installer-owned.json` manifest validates
//        strictly ({name, kind, source} entries, safe names, kinds file|dir,
//        no case-insensitive duplicates).
//    Only typed owned children named by that manifest are removed (files by
//    unlink, dirs by per-entry removal that never follows a symlink/reparse
//    entry). Unknown children, reparse dirs and kind mismatches are preserved
//    and keep the marker. The backup root itself is never recursively
//    deleted; it is removed only when the marker is the sole remaining child.
//
//    Lock: `<installDir>\.werkschaft-install.lock`, opened with 'wx' and held
//    through the whole install sweep, then unlinked before closing. NSIS
//    opens the same path with CreateFileW OPEN_ALWAYS share=0, so an NSIS
//    transaction excludes this sweep (and vice versa) regardless of alias.
//
// 2. Temp updater dirs: `Werkschaft-<version>-updater-<random>` under
//    `tmpdir`. Deletion requires positive inactivity evidence: a strict
//    versioned metadata file published by update-install.cjs
//    (`werkschaft-updater.json`: {version, pid, installer, directory}) tied
//    to the exact directory and installer basenames, the directory holding
//    only that metadata and that one regular installer file, and
//    process.kill(pid, 0) failing with ESRCH (only ESRCH for a valid pid
//    proves absence; success, EPERM or any other error preserves). The
//    installer executable is unlinked first so a locked folder keeps its
//    metadata evidence for a later sweep. Unmarked legacy dirs are preserved.
const nodeFs = require('node:fs');
const nodeOs = require('node:os');
const path = require('node:path');
const identity = require('./identity.cjs');

const LOCK_FILE = '.werkschaft-install.lock';
const COMMIT_MARKER = '.werkschaft-committed';
const STAGE_DIR = '.stage';
const OWNED_MANIFEST = 'installer-owned.json';
// Must match update-install.cjs (UPDATER_META_FILE).
const UPDATER_META_FILE = 'werkschaft-updater.json';
const UPDATER_META_VERSION = 1;

const BACKUP_NAME = /^\.old-[0-9]+-[0-9]+-[0-9]+$/;
// mkdtemp suffix is alphanumeric; versions are semver with optional
// prerelease/build (e.g. 0.56.0-canary.2).
const UPDATER_DIR = /^Werkschaft-(\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?)-updater-[A-Za-z0-9]+$/;
const SAFE_NAME = /^[A-Za-z0-9_][A-Za-z0-9_ .()+@-]*$/;
const WINDOWS_DEVICE_NAME = /^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\..*)?$/i;

const isEnoent = (error) => !!error && error.code === 'ENOENT';

function validPid(pid) {
  return Number.isSafeInteger(pid) && pid > 0;
}

function safeOwnedName(name) {
  return typeof name === 'string' && name.length > 0 && name.length <= 255 && SAFE_NAME.test(name)
    && !name.endsWith('.') && !name.endsWith(' ') && !WINDOWS_DEVICE_NAME.test(name);
}

// Strict shape of the installed resources\installer-owned.json written by
// scripts/package-win.cjs from the same owned set bridge.nsi compiles in.
function validateManifest(text) {
  let entries;
  try { entries = JSON.parse(text); } catch { return null; }
  if (!Array.isArray(entries) || entries.length === 0) return null;
  const seen = new Set();
  const owned = [];
  for (const entry of entries) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) return null;
    const keys = Object.keys(entry).sort();
    if (keys.length !== 3 || keys[0] !== 'kind' || keys[1] !== 'name' || keys[2] !== 'source') return null;
    const { name, kind, source } = entry;
    if (!safeOwnedName(name)) return null;
    if (kind !== 'file' && kind !== 'dir') return null;
    if (source !== 'current' && source !== 'legacy' && source !== 'generated') return null;
    const key = name.toLowerCase();
    if (seen.has(key)) return null;
    seen.add(key);
    owned.push({ name, kind, source });
  }
  return owned;
}

// Strict shape of update-install.cjs's published updater metadata. `dirName`
// and `version` come from the candidate directory name itself.
function validateUpdaterMeta(text, dirName, version) {
  let meta;
  try { meta = JSON.parse(text); } catch { return null; }
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return null;
  const keys = Object.keys(meta).sort();
  if (keys.length !== 4 || keys[0] !== 'directory' || keys[1] !== 'installer'
      || keys[2] !== 'pid' || keys[3] !== 'version') return null;
  if (meta.version !== UPDATER_META_VERSION) return null;
  if (!validPid(meta.pid)) return null;
  if (meta.directory !== dirName) return null;
  const expected = new RegExp(`^Werkschaft-${version.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}-installer[0-9a-f]+\\.exe$`, 'i');
  if (typeof meta.installer !== 'string' || !expected.test(meta.installer)) return null;
  return meta;
}

// Only ESRCH for a valid pid positively proves absence. A live or reused pid
// (kill succeeds, incl. EPERM on POSIX), any other error, or a kill double
// that does not throw is ambiguous and preserves the directory. Parent
// exit and age are never evidence.
function pidPositivelyAbsent(pid, processKill) {
  if (!validPid(pid)) return false;
  try {
    processKill(pid, 0);
    return false;
  } catch (error) {
    return !!error && error.code === 'ESRCH';
  }
}

async function runStartupSweep(options = {}) {
  const {
    fs = nodeFs,
    tmpdir = nodeOs.tmpdir(),
    execPath = process.execPath,
    platform = process.platform,
    log = () => {},
  } = options;
  const processKill = options.processKill || options.kill || ((pid, signal) => process.kill(pid, signal));
  const counts = { removed: 0, skipped: 0, failed: 0 };
  const safeLog = (message) => { try { log(String(message)); } catch {} };
  const fsp = (fs && fs.promises) || fs;

  try {
    // --- shared guards -----------------------------------------------------
    if (platform !== 'win32') return counts;
    if (typeof execPath !== 'string' || !execPath) return counts;
    // Real Windows execPaths use backslashes; path.win32 then keys every
    // join. Host-style paths (tests on POSIX hosts) keep the host module.
    const p = execPath.includes('\\') ? path.win32 : path;
    if (p.basename(execPath).toLowerCase() !== identity.WINDOWS_EXE) return counts;
    const installDir = p.dirname(execPath);
    const resourcesDir = p.join(installDir, 'resources');

    // bundle-type marker: resources itself and the file must be plain
    // (non-symlink) entries, and the trimmed content exactly 'nsis'.
    let markerStat;
    try {
      const resStat = await fsp.lstat(resourcesDir);
      if (!resStat.isDirectory() || resStat.isSymbolicLink()) return counts;
      markerStat = await fsp.lstat(p.join(resourcesDir, 'bundle-type'));
    } catch { return counts; }
    if (!markerStat.isFile() || markerStat.isSymbolicLink()) return counts;
    let bundleType;
    try { bundleType = (await fsp.readFile(p.join(resourcesDir, 'bundle-type'), 'utf8')).trim(); } catch { return counts; }
    if (bundleType !== 'nsis') return counts;

    // --- helpers -----------------------------------------------------------
    // Remove one owned payload subtree per-entry without ever following a
    // symlink/reparse entry (a nested link is unlinked, never traversed).
    // Returns true when the target is fully gone.
    async function removeTree(target) {
      let stat;
      try { stat = await fsp.lstat(target); } catch (error) { return isEnoent(error); }
      if (stat.isSymbolicLink() || stat.isFile()) {
        try { await fsp.unlink(target); return true; } catch { return false; }
      }
      if (!stat.isDirectory()) return false;
      let names;
      try { names = await fsp.readdir(target); } catch { return false; }
      let ok = true;
      for (const name of names) {
        if (!(await removeTree(p.join(target, name)))) ok = false;
      }
      if (!ok) return false;
      try { await fsp.rmdir(target); return true; } catch { return false; }
    }

    // Clean one candidate backup. Caller holds the install lock and has a
    // validated manifest; state is rechecked here immediately before mutation.
    async function sweepBackup(name, owned) {
      const backupDir = p.join(installDir, name);
      let dirStat;
      try { dirStat = await fsp.lstat(backupDir); } catch { return 'skipped'; }
      if (!dirStat.isDirectory() || dirStat.isSymbolicLink()) return 'skipped';
      // Staging must be absent at commit; its presence means the transaction
      // never committed (or is uncertain) and stays untouched.
      try {
        await fsp.lstat(p.join(backupDir, STAGE_DIR));
        return 'skipped';
      } catch (error) { if (!isEnoent(error)) return 'failed'; }
      const markerPath = p.join(backupDir, COMMIT_MARKER);
      let markerStat;
      try { markerStat = await fsp.lstat(markerPath); } catch { return 'skipped'; }
      if (!markerStat.isFile() || markerStat.isSymbolicLink()) return 'skipped';
      let committed;
      try { committed = await fsp.readFile(markerPath, 'utf8'); } catch { return 'failed'; }
      if (committed !== name) return 'skipped';

      let failed = false;
      let residual = false;
      for (const entry of owned) {
        const child = p.join(backupDir, entry.name);
        let stat;
        try { stat = await fsp.lstat(child); } catch (error) {
          if (isEnoent(error)) continue;
          failed = true;
          continue;
        }
        // Never follow a reparse/symlink child and never cross the typed kind.
        if (stat.isSymbolicLink()) { residual = true; continue; }
        if (entry.kind === 'file') {
          if (!stat.isFile()) { residual = true; continue; }
          try { await fsp.unlink(child); } catch { failed = true; }
        } else {
          if (!stat.isDirectory()) { residual = true; continue; }
          if (!(await removeTree(child))) failed = true;
        }
      }
      if (failed) return 'failed';

      let remaining;
      try { remaining = await fsp.readdir(backupDir); } catch { return 'failed'; }
      if (remaining.length !== 1 || remaining[0] !== COMMIT_MARKER) return 'skipped';
      try { await fsp.unlink(markerPath); } catch { return 'failed'; }
      try { await fsp.rmdir(backupDir); return 'removed'; } catch { return 'failed'; }
    }

    // --- install-root sweep (shared lock held through the whole sweep) -----
    const lockPath = p.join(installDir, LOCK_FILE);
    let lockHandle = null;
    try {
      lockHandle = await fsp.open(lockPath, 'wx');
    } catch (error) {
      // EEXIST: a peer installer/sweep holds the lock (or abandoned one)
      // and this sweep deletes nothing under the install root.
      if (error && (error.code === 'EEXIST' || error.code === 'EPERM' || error.code === 'EACCES')) counts.skipped += 1;
      else counts.failed += 1;
      safeLog(`startup-sweep: install lock unavailable: ${error && error.message ? error.message : error}`);
    }
    if (lockHandle) {
      try {
        // Manifest is read and validated under the lock (state recheck): an
        // invalid or missing manifest disables install-root deletion only.
        let owned = null;
        try {
          const manifestPath = p.join(resourcesDir, OWNED_MANIFEST);
          const manifestStat = await fsp.lstat(manifestPath);
          if (manifestStat.isFile() && !manifestStat.isSymbolicLink()) {
            owned = validateManifest(await fsp.readFile(manifestPath, 'utf8'));
          }
        } catch { owned = null; }
        if (!owned) {
          counts.skipped += 1;
          safeLog('startup-sweep: installer-owned manifest missing or invalid; install-root sweep skipped');
        } else {
          let names = null;
          try { names = await fsp.readdir(installDir); } catch (error) {
            counts.failed += 1;
            safeLog(`startup-sweep: cannot list install directory: ${error && error.message ? error.message : error}`);
          }
          if (names) {
            for (const name of names) {
              if (typeof name !== 'string' || !BACKUP_NAME.test(name)) continue;
              let outcome;
              try { outcome = await sweepBackup(name, owned); }
              catch (error) {
                outcome = 'failed';
                safeLog(`startup-sweep: backup ${name} failed: ${error && error.message ? error.message : error}`);
              }
              counts[outcome] += 1;
            }
          }
        }
      } catch (error) {
        counts.failed += 1;
        safeLog(`startup-sweep: install-root sweep failed: ${error && error.message ? error.message : error}`);
      } finally {
        // Unlink before closing, exactly in that order, so the name is freed
        // only while our 'wx' handle still excludes peer creators.
        try { await fsp.unlink(lockPath); } catch {}
        try { await lockHandle.close(); } catch {}
      }
    }

    // --- temp updater sweep --------------------------------------------------
    let tmpNames = null;
    try { tmpNames = await fsp.readdir(tmpdir); } catch (error) {
      counts.failed += 1;
      safeLog(`startup-sweep: cannot list temp directory: ${error && error.message ? error.message : error}`);
    }
    if (tmpNames) {
      for (const name of tmpNames) {
        if (typeof name !== 'string') continue;
        const match = UPDATER_DIR.exec(name);
        if (!match) continue;
        const version = match[1];
        const dir = p.join(tmpdir, name);
        let outcome = 'skipped';
        try {
          const dirStat = await fsp.lstat(dir);
          if (dirStat.isDirectory() && !dirStat.isSymbolicLink()) outcome = await sweepUpdaterDir(dir, name, version);
        } catch { outcome = 'skipped'; }
        counts[outcome] += 1;
      }
    }

    async function sweepUpdaterDir(dir, dirName, version) {
      const metaPath = p.join(dir, UPDATER_META_FILE);
      let metaStat;
      try { metaStat = await fsp.lstat(metaPath); } catch { return 'skipped'; }
      if (!metaStat.isFile() || metaStat.isSymbolicLink()) return 'skipped';
      let meta;
      try { meta = validateUpdaterMeta(await fsp.readFile(metaPath, 'utf8'), dirName, version); } catch { return 'skipped'; }
      if (!meta) return 'skipped';
      if (!pidPositivelyAbsent(meta.pid, processKill)) return 'skipped';

      // Only the exact owned executable and the metadata may be present.
      let entries;
      try { entries = await fsp.readdir(dir); } catch { return 'failed'; }
      for (const entry of entries) {
        if (entry !== UPDATER_META_FILE && entry !== meta.installer) return 'skipped';
      }
      const exePath = p.join(dir, meta.installer);
      if (entries.includes(meta.installer)) {
        let exeStat;
        try { exeStat = await fsp.lstat(exePath); } catch (error) { if (!isEnoent(error)) return 'failed'; }
        if (exeStat && (!exeStat.isFile() || exeStat.isSymbolicLink())) return 'skipped';
        // Exe first: a locked exe leaves the metadata (ownership evidence)
        // in place for the next sweep.
        try { await fsp.unlink(exePath); } catch (error) { if (!isEnoent(error)) return 'failed'; }
      }
      try { await fsp.unlink(metaPath); } catch (error) { if (!isEnoent(error)) return 'failed'; }
      try { await fsp.rmdir(dir); return 'removed'; } catch { return 'failed'; }
    }
  } catch (error) {
    counts.failed += 1;
    safeLog(`startup-sweep: failed: ${error && error.message ? error.message : error}`);
  }
  return counts;
}

module.exports = {
  runStartupSweep,
  validateManifest,
  validateUpdaterMeta,
  LOCK_FILE,
  COMMIT_MARKER,
  STAGE_DIR,
  OWNED_MANIFEST,
  UPDATER_META_FILE,
  UPDATER_META_VERSION,
};
