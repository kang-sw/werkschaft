'use strict';
// Layer 3 startup leftover sweep (Windows NSIS installs only): pure injected
// module, no Electron import or sync I/O. Always resolves {removed, skipped,
// failed} (per top-level candidate, or 1 per failed/skipped whole section);
// never throws, including from the logger.
//
// Guards, checked before lock creation (then bundle-type rechecked under the
// lock): platform win32, exe basename werkschaft-desktop.exe, and
// resources\bundle-type trimming to 'nsis' (regular non-symlink files with
// sane sizes only). The install lock (.werkschaft-install.lock, 'wx', same
// path NSIS opens share=0) is held across BOTH sweeps; if it is unavailable
// nothing is deleted.
//
// Install root: only `.old-<pid>-<tick>-<counter>` dirs whose
// .werkschaft-committed marker (exact basename content, no .stage child)
// proves a committed transaction. Only children typed by the validated
// installed installer-owned.json manifest are removed (file: unlink, dir:
// fs.rm recursive on the typed non-symlink child); unknown/reparse/kind-
// mismatched children keep the marker. The backup root goes only when the
// marker is its sole remaining child.
//
// Temp updater dirs: only `Werkschaft-<semver>-updater-<6 alnum>` (Node
// mkdtemp suffix) holding exactly the strict werkschaft-updater.json
// metadata {version:1, pid, installer, directory} (installer basename
// `Werkschaft-<version>-installer<12 lower hex>.exe`, pid in 1..0x7fffffff)
// plus that regular installer file, with processKill(pid, 0) failing ESRCH
// verified immediately before the first deletion. Anything uncertain —
// unmarked legacy, malformed, live/reused/EPERM pid — is preserved.
const nodeFs = require('node:fs');
const nodeOs = require('node:os');
const path = require('node:path');
const identity = require('./identity.cjs');

const LOCK_FILE = '.werkschaft-install.lock';
const COMMIT_MARKER = '.werkschaft-committed';
const STAGE_DIR = '.stage';
const OWNED_MANIFEST = 'installer-owned.json';
const UPDATER_META_FILE = 'werkschaft-updater.json';
const UPDATER_META_VERSION = 1;
const MAX_MARKER_BYTES = 64;
const MAX_UPDATER_META_BYTES = 4096;
const MAX_MANIFEST_BYTES = 1024 * 1024;

const BACKUP_NAME = /^\.old-[0-9]+-[0-9]+-[0-9]+$/;
const SEMVER_ID = String.raw`(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)`;
const SEMVER = String.raw`(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-${SEMVER_ID}(?:\.${SEMVER_ID})*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?`;
const UPDATER_DIR = new RegExp(`^Werkschaft-(${SEMVER})-updater-[A-Za-z0-9]{6}$`);
const SAFE_NAME = /^[A-Za-z0-9_][A-Za-z0-9_ .()+@-]*$/;
const WINDOWS_DEVICE_NAME = /^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\..*)?$/i;
const LEGACY_DIRS = new Set(['daemon', 'resources', 'locales']);

const isEnoent = (error) => !!error && error.code === 'ENOENT';
const validPid = (pid) => Number.isSafeInteger(pid) && pid > 0 && pid <= 0x7fffffff;

function safeOwnedName(name) {
  return typeof name === 'string' && name.length > 0 && name.length <= 255 && SAFE_NAME.test(name)
    && !name.endsWith('.') && !name.endsWith(' ') && !WINDOWS_DEVICE_NAME.test(name);
}

// Strict shape of the installed resources\installer-owned.json: {name, kind,
// source} entries, safe names, kinds file|dir, no case-insensitive
// duplicates, and kind/name matching the producer — generated is exactly
// uninstall.exe as a file, legacy is exactly daemon|resources|locales as
// dirs, and current never claims the generated uninstaller name.
function validateManifest(text) {
  let entries;
  try { entries = JSON.parse(text); } catch { return null; }
  if (!Array.isArray(entries) || entries.length === 0 || entries.length > 4096) return null;
  const seen = new Set();
  const owned = [];
  for (const entry of entries) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) return null;
    const keys = Object.keys(entry).sort();
    if (keys.length !== 3 || keys[0] !== 'kind' || keys[1] !== 'name' || keys[2] !== 'source') return null;
    const { name, kind, source } = entry;
    if (!safeOwnedName(name) || (kind !== 'file' && kind !== 'dir')) return null;
    if (source === 'generated') {
      if (name !== 'uninstall.exe' || kind !== 'file') return null;
    } else if (source === 'legacy') {
      if (kind !== 'dir' || !LEGACY_DIRS.has(name)) return null;
    } else if (source === 'current') {
      if (name.toLowerCase() === 'uninstall.exe') return null;
    } else return null;
    const key = name.toLowerCase();
    if (seen.has(key)) return null;
    seen.add(key);
    owned.push({ name, kind, source });
  }
  return owned;
}

// Strict shape of update-install.cjs's published updater metadata, tied to
// the exact directory and installer basenames.
function validateUpdaterMeta(text, dirName, version) {
  let meta;
  try { meta = JSON.parse(text); } catch { return null; }
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return null;
  const keys = Object.keys(meta).sort();
  if (keys.length !== 4 || keys[0] !== 'directory' || keys[1] !== 'installer'
      || keys[2] !== 'pid' || keys[3] !== 'version') return null;
  if (meta.version !== UPDATER_META_VERSION || !validPid(meta.pid) || meta.directory !== dirName) return null;
  const expected = new RegExp(`^Werkschaft-${version.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}-installer[0-9a-f]{12}\\.exe$`);
  if (typeof meta.installer !== 'string' || !expected.test(meta.installer)) return null;
  return meta;
}

// Only ESRCH for a valid pid positively proves absence; success (live or
// reused), EPERM, any other error, or a non-function kill preserves.
function pidPositivelyAbsent(pid, processKill) {
  if (!validPid(pid) || typeof processKill !== 'function') return false;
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
  const processKill = options.processKill === undefined
    ? (pid, signal) => process.kill(pid, signal) : options.processKill;
  const counts = { removed: 0, skipped: 0, failed: 0 };
  const safeLog = (message) => { try { log(String(message)); } catch {} };
  const fsp = (fs && fs.promises) || fs;

  try {
    if (platform !== 'win32') return counts;
    if (typeof execPath !== 'string' || !execPath) return counts;
    // Real Windows execPaths use backslashes; path.win32 then keys every
    // join. Host-style paths (tests on POSIX hosts) keep the host module.
    const p = execPath.includes('\\') ? path.win32 : path;
    if (p.basename(execPath).toLowerCase() !== identity.WINDOWS_EXE) return counts;
    const installDir = p.dirname(execPath);
    const resourcesDir = p.join(installDir, 'resources');

    // bundle-type marker: resources itself and the file must be plain
    // (non-symlink) entries, size-sane, and trim to exactly 'nsis'.
    async function isNsisBundle() {
      try {
        const resStat = await fsp.lstat(resourcesDir);
        if (!resStat.isDirectory() || resStat.isSymbolicLink()) return false;
        const markerPath = p.join(resourcesDir, 'bundle-type');
        const markerStat = await fsp.lstat(markerPath);
        if (!markerStat.isFile() || markerStat.isSymbolicLink()
            || markerStat.size > MAX_MARKER_BYTES || markerStat.size === 0) return false;
        return (await fsp.readFile(markerPath, 'utf8')).trim() === 'nsis';
      } catch { return false; }
    }
    if (!(await isNsisBundle())) return counts;

    // Clean one candidate backup. Caller holds the lock and has a validated
    // manifest; state is rechecked here immediately before mutation.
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
      // Producer writes exactly the ASCII basename, no newline.
      if (!markerStat.isFile() || markerStat.isSymbolicLink() || markerStat.size !== name.length) return 'skipped';
      let committed;
      try { committed = await fsp.readFile(markerPath, 'utf8'); } catch { return 'failed'; }
      if (committed !== name) return 'skipped';

      let failed = false;
      for (const entry of owned) {
        const child = p.join(backupDir, entry.name);
        let stat;
        try { stat = await fsp.lstat(child); } catch (error) {
          if (isEnoent(error)) continue;
          failed = true;
          continue;
        }
        // Never follow a reparse/symlink child and never cross the typed kind.
        if (stat.isSymbolicLink()) continue;
        if (entry.kind === 'file') {
          if (!stat.isFile()) continue;
          try { await fsp.unlink(child); } catch (error) { if (!isEnoent(error)) failed = true; }
        } else {
          if (!stat.isDirectory()) continue;
          try { await fsp.rm(child, { recursive: true }); } catch (error) { if (!isEnoent(error)) failed = true; }
        }
      }
      if (failed) return 'failed';

      let remaining;
      try { remaining = await fsp.readdir(backupDir); } catch { return 'failed'; }
      if (remaining.length !== 1 || remaining[0] !== COMMIT_MARKER) return 'skipped';
      try { await fsp.unlink(markerPath); } catch { return 'failed'; }
      try { await fsp.rmdir(backupDir); return 'removed'; } catch { return 'failed'; }
    }

    async function sweepUpdaterDir(dir, dirName, version) {
      const metaPath = p.join(dir, UPDATER_META_FILE);
      let metaStat;
      try { metaStat = await fsp.lstat(metaPath); } catch { return 'skipped'; }
      if (!metaStat.isFile() || metaStat.isSymbolicLink() || metaStat.size > MAX_UPDATER_META_BYTES) return 'skipped';
      let meta;
      try { meta = validateUpdaterMeta(await fsp.readFile(metaPath, 'utf8'), dirName, version); } catch { return 'skipped'; }
      if (!meta) return 'skipped';

      // Only the exact owned executable and the metadata may be present.
      let entries;
      try { entries = await fsp.readdir(dir); } catch { return 'failed'; }
      for (const entry of entries) {
        if (entry !== UPDATER_META_FILE && entry !== meta.installer) return 'skipped';
      }
      const hasExe = entries.includes(meta.installer);
      if (hasExe) {
        let exeStat;
        try { exeStat = await fsp.lstat(p.join(dir, meta.installer)); } catch (error) { if (!isEnoent(error)) return 'failed'; }
        if (exeStat && (!exeStat.isFile() || exeStat.isSymbolicLink())) return 'skipped';
      }
      // Liveness verified immediately before the first deletion, after all
      // listing/checks: only positive absence (ESRCH) deletes.
      if (!pidPositivelyAbsent(meta.pid, processKill)) return 'skipped';
      // Exe first: a locked exe leaves the metadata evidence for a retry.
      if (hasExe) {
        try { await fsp.unlink(p.join(dir, meta.installer)); } catch (error) { if (!isEnoent(error)) return 'failed'; }
      }
      try { await fsp.unlink(metaPath); } catch (error) { if (!isEnoent(error)) return 'failed'; }
      try { await fsp.rmdir(dir); return 'removed'; } catch { return 'failed'; }
    }

    // --- install lock, held across both sweeps ----------------------------
    const lockPath = p.join(installDir, LOCK_FILE);
    let lockHandle;
    try {
      lockHandle = await fsp.open(lockPath, 'wx');
    } catch (error) {
      // EEXIST/EPERM/EACCES: a peer holds the lock; delete nothing anywhere.
      if (error && (error.code === 'EEXIST' || error.code === 'EPERM' || error.code === 'EACCES')) counts.skipped += 1;
      else counts.failed += 1;
      safeLog(`startup-sweep: install lock unavailable: ${error && error.message ? error.message : error}`);
      return counts;
    }
    try {
      // Recheck eligibility under the lock before either mutation.
      if (!(await isNsisBundle())) {
        counts.skipped += 1;
        safeLog('startup-sweep: bundle-type no longer nsis under lock; sweep skipped');
      } else {
        // Install-root sweep. The manifest is read (size-sane, validated)
        // only when .old-* candidates exist.
        let names = null;
        try { names = await fsp.readdir(installDir); } catch (error) {
          counts.failed += 1;
          safeLog(`startup-sweep: cannot list install directory: ${error && error.message ? error.message : error}`);
        }
        if (names) {
          const candidates = names.filter((name) => typeof name === 'string' && BACKUP_NAME.test(name));
          if (candidates.length > 0) {
            let owned = null;
            try {
              const manifestPath = p.join(resourcesDir, OWNED_MANIFEST);
              const manifestStat = await fsp.lstat(manifestPath);
              if (manifestStat.isFile() && !manifestStat.isSymbolicLink() && manifestStat.size <= MAX_MANIFEST_BYTES) {
                owned = validateManifest(await fsp.readFile(manifestPath, 'utf8'));
              }
            } catch { owned = null; }
            if (!owned) {
              counts.skipped += 1;
              safeLog('startup-sweep: installer-owned manifest missing or invalid; install-root sweep skipped');
            } else {
              for (const name of candidates) {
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
        }

        // Temp updater sweep, still under the lock.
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
            const dir = p.join(tmpdir, name);
            let outcome = 'skipped';
            try {
              const dirStat = await fsp.lstat(dir);
              if (dirStat.isDirectory() && !dirStat.isSymbolicLink()) outcome = await sweepUpdaterDir(dir, name, match[1]);
            } catch { outcome = 'skipped'; }
            counts[outcome] += 1;
          }
        }
      }
    } finally {
      // Unlink before closing, exactly in that order, so the name is freed
      // only while our 'wx' handle still excludes peer creators. Release
      // failures are accounted, never thrown.
      try { await fsp.unlink(lockPath); } catch (error) {
        if (!isEnoent(error)) {
          counts.failed += 1;
          safeLog(`startup-sweep: install lock release unlink failed: ${error && error.message ? error.message : error}`);
        }
      }
      try { await lockHandle.close(); } catch (error) {
        counts.failed += 1;
        safeLog(`startup-sweep: install lock release close failed: ${error && error.message ? error.message : error}`);
      }
    }
  } catch (error) {
    counts.failed += 1;
    safeLog(`startup-sweep: failed: ${error && error.message ? error.message : error}`);
  }
  return counts;
}

module.exports = { runStartupSweep };
