'use strict';
// Werkschaft's on-disk and OS identity. Every value here must match what the
// Tauri shell (0.54.x) used, so an Electron build installed over it keeps the
// same user data, notification identity, single-instance scope and bundle.
const path = require('node:path');
const nodeFs = require('node:fs');

const PRODUCT_NAME = 'Werkschaft';
const APP_ID = 'dev.werkschaft.desktop';
const AUMID = APP_ID;
const MAC_BUNDLE = 'Werkschaft.app';
const MAC_EXECUTABLE = 'Werkschaft';
const WINDOWS_EXE = 'werkschaft-desktop.exe';
// The shell API a runtime manifest's `min_shell_api` is compared against.
const SHELL_API_VERSION = 1;

// Tauri's app_local_data_dir: macOS Application Support (no Local/Roaming
// split), Windows %LOCALAPPDATA% — never Roaming %APPDATA%, which Electron
// would pick by default.
function userDataDir({ platform = process.platform, env = process.env, homedir, portableData } = {}) {
  const home = homedir || (platform === 'win32' ? env.USERPROFILE || env.HOME : env.HOME || env.USERPROFILE) || '';
  if (platform === 'darwin') {
    if (!home) throw new Error('Cannot locate the home directory');
    return path.posix.join(home, 'Library', 'Application Support', APP_ID);
  }
  if (platform === 'win32') {
    if (portableData) return path.win32.join(portableData, 'userData');
    const local = env.LOCALAPPDATA || (home ? path.win32.join(home, 'AppData', 'Local') : '');
    if (!local) throw new Error('Cannot locate %LOCALAPPDATA%');
    return path.win32.join(local, APP_ID);
  }
  // Linux releases share the same XDG identity as development runs.
  const data = env.XDG_DATA_HOME || (home ? path.posix.join(home, '.local', 'share') : '');
  if (!data) throw new Error('Cannot locate the user data directory');
  return path.posix.join(data, APP_ID);
}

// Startup-only opt-in: installers must never inherit an adjacent portable-data.
function portableDataDir({ platform = process.platform, execPath = process.execPath, fs = nodeFs } = {}) {
  if (platform !== 'win32' || path.win32.basename(execPath).toLowerCase() !== WINDOWS_EXE) return null;
  const dir = path.win32.dirname(execPath);
  try {
    if (fs.readFileSync(path.win32.join(dir, 'resources', 'bundle-type'), 'utf8').trim() !== 'portable') return null;
    const data = path.win32.join(dir, 'portable-data');
    return fs.lstatSync(data).isDirectory() ? data : null;
  } catch { return null; }
}

function paths(userData) {
  const join = userData.includes('\\') && !userData.startsWith('/') ? path.win32.join : path.join;
  const runtimeUpdates = join(userData, 'runtime-updates');
  return Object.freeze({
    userData,
    // Chromium's own profile (cookies, cache, localStorage) stays out of the
    // directories the Tauri shell owned.
    sessionData: join(userData, 'electron'),
    logs: join(userData, 'logs'),
    crashDumps: join(userData, 'Crashpad'),
    runtimeUpdates,
    quarantine: join(runtimeUpdates, 'quarantine.json'),
    daemonStages: join(userData, 'daemon-stages'),
    updates: join(userData, 'shell-updates'),
    zoom: join(userData, 'page-zoom.json'),
  });
}

function applyAppIdentity(app, options = {}) {
  const platform = options.platform || process.platform;
  const env = options.env || process.env;
  const portableData = portableDataDir({ ...options, platform });
  // All daemon discovery and launches already honor this environment. Resolve
  // once before creating RuntimeManager, retaining an explicit cache override.
  if (portableData && !env.WS_CACHE_HOME) env.WS_CACHE_HOME = path.win32.join(portableData, 'cache', 'ws@kang-sw-devenv');
  const resolved = paths(userDataDir({ ...options, platform, portableData }));
  app.setName(PRODUCT_NAME);
  app.setPath('userData', resolved.userData);
  app.setPath('sessionData', resolved.sessionData);
  if (platform === 'win32' && typeof app.setAppUserModelId === 'function') app.setAppUserModelId(AUMID);
  return resolved;
}

const PYTHON_PROBE_CODE = 'import sys; raise SystemExit(0 if sys.version_info[0] >= 3 else 1)';

function pythonCandidates(env, platform) {
  const override = env && env.WS_MCP_HOLDER_PYTHON;
  if (override) return [[override, []]];
  if (platform === 'win32') {
    return [
      ['python3', []],
      ['python', []],
      ['py', ['-3']],
    ];
  }
  return [['python3', []]];
}

function probePythonCandidate(run, program, prefixArgs, timeoutMs) {
  return new Promise((resolve) => {
    let child;
    let done = false;
    const finish = (value) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      resolve(value);
    };
    const timer = setTimeout(() => {
      try { child?.kill(); } catch {}
      finish(false);
    }, timeoutMs);
    try {
      child = run(program, [...prefixArgs, '-c', PYTHON_PROBE_CODE], { stdio: 'ignore', windowsHide: true });
    } catch {
      finish(false);
      return;
    }
    child.once('error', () => finish(false));
    child.once('exit', (code) => finish(code === 0));
  });
}

// Bounded Python 3 availability probe honoring WS_MCP_HOLDER_PYTHON, python3,
// and (on Windows) python and py -3, rejecting Python 2 and Store stubs.
async function pythonAvailable({ platform = process.platform, env = process.env, spawn, timeoutMs = 2000 } = {}) {
  const run = spawn || require('node:child_process').spawn;
  for (const [program, prefixArgs] of pythonCandidates(env, platform)) {
    if (await probePythonCandidate(run, program, prefixArgs, timeoutMs)) return true;
  }
  return false;
}

module.exports = {
  PRODUCT_NAME, APP_ID, AUMID, MAC_BUNDLE, MAC_EXECUTABLE, WINDOWS_EXE, SHELL_API_VERSION,
  userDataDir, portableDataDir, paths, applyAppIdentity, pythonAvailable,
};
