'use strict';
const nodeFs = require('node:fs');
const path = require('node:path');
const { randomBytes } = require('node:crypto');
const { extractZip } = require('./zip-reader.cjs');
const { WINDOWS_EXE } = require('./identity.cjs');
const { attemptPaths, PortableError } = require('./portable-contract.cjs');
const { preflightPortable, checkIncoming } = require('./portable-ownership.cjs');
const { startHandoff } = require('./portable-handoff.cjs');

const WAIT_SECONDS = 120;
function handoffEnv(env, platform, cwd = process.cwd()) {
  if (!env.WS_CACHE_HOME) return env;
  const paths = platform === 'win32' ? path.win32 : path.posix;
  const cache = paths.resolve(cwd, env.WS_CACHE_HOME);
  return cache === env.WS_CACHE_HOME ? env : { ...env, WS_CACHE_HOME: cache };
}

function validatePortableExe(bytes) {
  if (bytes.length < 64 || bytes.toString('ascii', 0, 2) !== 'MZ') throw new Error('Portable update has no x64 PE executable');
  const pe = bytes.readUInt32LE(60);
  if (pe < 64 || pe + 26 > bytes.length || bytes.readUInt32LE(pe) !== 0x4550 ||
      bytes.readUInt16LE(pe + 4) !== 0x8664 || bytes.readUInt16LE(pe + 24) !== 0x20b) {
    throw new Error('Portable update has no x64 PE executable');
  }
}

// Start-Process takes one Windows command line, not an argv array.
function windowsArguments(args) {
  return args.map(value => '"' + String(value).replace(/(\\*)"/g, '$1$1\\"').replace(/(\\+)$/, '$1$1') + '"').join(' ');
}

function spawnDetached(spawn, program, args, options = {}) {
  return new Promise((resolve, reject) => {
    let child;
    try { child = spawn(program, args, { detached: true, stdio: 'ignore', ...options }); } catch (error) { reject(error); return; }
    child.once('error', reject);
    child.once('spawn', () => { child.unref?.(); resolve(); });
  });
}

// Windows PowerShell 5.1 cannot use longer paths. Finding that out in the
// middle of a swap would be too late.
function refuseLongPaths(p, paths, target, oldFiles, newFiles) {
  const moved = [[paths.backup, oldFiles], [paths.staged, newFiles], [target, newFiles]]
    .flatMap(([root, files]) => files.map(file => p.join(root, ...file.split('/'))));
  // Records are first written beside their final name with a process id.
  for (const file of [...moved, p.join(paths.records, 'launched.json.4294967295.tmp')]) {
    if (file.length > 259 || p.dirname(file).length > 247) throw new PortableError('writable', { problem: 'path is too long', path: file });
  }
}

// Prepares a verified portable ZIP and gets the helper ready to swap it in.
// Every check that needs no helper runs before `beforeHandoff`, which stops the
// daemon and may throw PortableError('drain'). The install is unchanged until
// the caller runs the returned commit() and quits; see startHandoff. Throws
// only PortableError.
async function installPortable({ bytes, execPath, userData, selectedData = [], env = process.env, args = [], outgoing, incoming,
  beforeHandoff = async () => {}, updaterPids = () => [], pid = process.pid, waitSeconds = WAIT_SECONDS, cwd = process.cwd(),
  fs = nodeFs, spawn, processKill, clock }) {
  const fsp = fs.promises;
  let work = null;
  try {
    env = handoffEnv(env, 'win32', cwd);
    const { target, oldFiles, retain } = await preflightPortable({ execPath, userData, selectedData: [...selectedData, env.WS_CACHE_HOME], fs });
    const p = target.includes('\\') ? path.win32 : path;
    const nonce = randomBytes(16).toString('hex');
    const paths = attemptPaths(target, userData, nonce);
    const { staged } = paths;
    await fsp.mkdir(paths.work);
    work = paths.work;
    const unpacked = p.dirname(staged);
    await fsp.mkdir(unpacked);
    await extractZip(bytes, unpacked, { fs });
    validatePortableExe(await fsp.readFile(p.join(staged, WINDOWS_EXE)));
    if ((await fsp.readFile(p.join(staged, 'resources', 'bundle-type'), 'utf8')).trim() !== 'portable') {
      throw new Error('Portable update has no portable marker');
    }
    const newFiles = await checkIncoming({ target, oldFiles, retain, staged, fs });
    refuseLongPaths(p, paths, target, oldFiles, newFiles);
    await beforeHandoff();
    // Stopping the daemon can take a while; the folder may have changed.
    await checkIncoming({ target, oldFiles, retain, staged, fs });
    work = null; // from here startHandoff decides whether it may be removed
    const handoff = await startHandoff({ nonce, target, userData, outgoing, incoming, oldFiles, newFiles, args: windowsArguments(args),
      env, cwd: p.dirname(target), pid, waitSeconds, updaterPids, fs, spawn, processKill, clock });
    return { helper: paths.helper, ...handoff };
  } catch (error) {
    if (work) await fsp.rm(work, { recursive: true, force: true, maxRetries: 3 }).catch(() => {});
    if (error instanceof PortableError) throw error;
    throw new PortableError('failed', { problem: error.message });
  }
}

module.exports = { WAIT_SECONDS, handoffEnv, validatePortableExe, windowsArguments, spawnDetached, installPortable };
