'use strict';
// Werkschaft's on-disk and OS identity. Every value here must match what the
// Tauri shell (0.54.x) used, so an Electron build installed over it keeps the
// same user data, notification identity, single-instance scope and bundle.
const path = require('node:path');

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
function userDataDir({ platform = process.platform, env = process.env, homedir } = {}) {
  const home = homedir || env.HOME || env.USERPROFILE || '';
  if (platform === 'darwin') {
    if (!home) throw new Error('Cannot locate the home directory');
    return path.posix.join(home, 'Library', 'Application Support', APP_ID);
  }
  if (platform === 'win32') {
    const local = env.LOCALAPPDATA || (home ? path.win32.join(home, 'AppData', 'Local') : '');
    if (!local) throw new Error('Cannot locate %LOCALAPPDATA%');
    return path.win32.join(local, APP_ID);
  }
  // Unsupported for release, kept for development: XDG data home.
  const data = env.XDG_DATA_HOME || (home ? path.posix.join(home, '.local', 'share') : '');
  if (!data) throw new Error('Cannot locate the user data directory');
  return path.posix.join(data, APP_ID);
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
    runtimeUpdates,
    quarantine: join(runtimeUpdates, 'quarantine.json'),
    daemonStages: join(userData, 'daemon-stages'),
    updates: join(userData, 'shell-updates'),
    zoom: join(userData, 'page-zoom.json'),
  });
}

function applyAppIdentity(app, options = {}) {
  const platform = options.platform || process.platform;
  const resolved = paths(userDataDir({ ...options, platform }));
  app.setName(PRODUCT_NAME);
  app.setPath('userData', resolved.userData);
  app.setPath('sessionData', resolved.sessionData);
  if (platform === 'win32' && typeof app.setAppUserModelId === 'function') app.setAppUserModelId(AUMID);
  return resolved;
}

// python.rs parity: the holder needs a Python interpreter on macOS; Windows
// ships its own launcher path, so it always counts as available.
function pythonAvailable({ platform = process.platform, env = process.env, spawn, timeoutMs = 2000 } = {}) {
  if (platform === 'win32') return Promise.resolve(true);
  const run = spawn || require('node:child_process').spawn;
  const interpreter = env.WS_MCP_HOLDER_PYTHON || 'python3';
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
      child = run(interpreter, ['-c', 'import sys'], { stdio: 'ignore', windowsHide: true });
    } catch {
      finish(false);
      return;
    }
    child.once('error', () => finish(false));
    child.once('exit', (code) => finish(code === 0));
  });
}

module.exports = {
  PRODUCT_NAME, APP_ID, AUMID, MAC_BUNDLE, MAC_EXECUTABLE, WINDOWS_EXE, SHELL_API_VERSION,
  userDataDir, paths, applyAppIdentity, pythonAvailable,
};
