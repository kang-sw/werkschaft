'use strict';
// What tauri-plugin-updater 2.14.1's `Update::install` did, for the bundles
// feed.rs selects. macOS: unpack the `.app.tar.gz` next to the installed
// bundle, check its layout, and swap it in by rename (admin AppleScript when
// the folder needs privileges); the plugin removes no quarantine attribute,
// so neither does this. Windows: write the installer to a temp file and start
// it with the plugin's passive-update arguments; the caller then quits.
const childProcess = require('node:child_process');
const nodeFs = require('node:fs');
const nodeOs = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const identity = require('./identity.cjs');
const { extractTarGz } = require('./tar-reader.cjs');
const { installPortable } = require('./update-portable.cjs');
const { appImagePath, installAppImage } = require('./update-appimage.cjs');
const { resolveLocale } = require('./i18n.cjs');

// --- bundle detection (Platform::installed) ---

// `<X>.app/Contents/MacOS/<exe>` -> `<X>.app` (extract_path_from_executable).
function macBundlePath(execPath) {
  if (typeof execPath !== 'string' || !path.posix.isAbsolute(execPath)) return null;
  const macos = path.posix.dirname(execPath);
  const contents = path.posix.dirname(macos);
  const bundle = path.posix.dirname(contents);
  if (path.posix.basename(macos) !== 'MacOS' || path.posix.basename(contents) !== 'Contents' ||
      !bundle.endsWith('.app') || path.posix.basename(execPath) !== identity.MAC_EXECUTABLE) return null;
  return bundle;
}

// The per-user key the Tauri MSI (v0.54.0) wrote, with the directory it
// installed to in `InstallDir`; the NSIS layout is told apart by its
// uninstaller instead.
const LEGACY_MSI_KEY = 'HKCU\\Software\\werkschaft\\Werkschaft';

// The key's `InstallDir` value, or null. Only on a Windows host; a missing
// value or any failure is null. `reg query` prints in the console code page,
// which garbles non-ASCII paths, so PowerShell returns the value as base64
// UTF-8. `key` is a fixed HKCU constant, never user input.
function registryInstallDir(key, { execFileSync = childProcess.execFileSync, env = process.env, hostPlatform = process.platform } = {}) {
  if (hostPlatform !== 'win32') return null;
  const powershell = path.win32.join(env.SystemRoot || env.SYSTEMROOT || 'C:\\Windows',
    'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
  const script = `$v = (Get-ItemProperty -LiteralPath '${key.replace(/^HKCU/, 'HKCU:')}' -Name InstallDir -ErrorAction Stop).InstallDir; ` +
    '[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($v))';
  try {
    const out = execFileSync(powershell, ['-NoProfile', '-NonInteractive', '-Command', script],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], windowsHide: true, timeout: 5000 });
    return Buffer.from(String(out).trim(), 'base64').toString('utf8') || null;
  } catch { return null; }
}

// Whether a recorded install directory is `dir`, as Windows compares paths:
// either separator, any case, with or without a trailing one. A value without
// a drive or UNC root names no particular directory and never matches.
function sameWindowsDir(recorded, dir) {
  if (typeof recorded !== 'string' || !/^([a-z]:[\\/]|[\\/]{2})/i.test(recorded)) return false;
  const canonical = (value) => path.win32.normalize(value).replace(/\\+$/, '').toLowerCase();
  return canonical(recorded) === canonical(dir);
}

// Tauri baked the bundle type into the binary at bundling time. The Electron
// package states it in `<resources>/bundle-type`. Portable and AppImage
// updates require explicit markers; APPIMAGE names the installed Linux file,
// while execPath belongs to its temporary mount. For legacy installs,
// a macOS `.app` layout counts as `app`, a Windows
// install with the NSIS uninstaller beside the exe counts as `nsis`, and one
// without it counts as `msi` when the Tauri MSI's HKCU key records this exe's
// directory (`installDir`, injectable). Anything else (development runs, unknown
// layouts) has no updater.
function detectBundleType({ platform, execPath, resourcesDir = process.resourcesPath, env = process.env, fs = nodeFs, installDir = registryInstallDir }) {
  const read = (file) => {
    try { return fs.readFileSync(file, 'utf8').trim(); } catch { return null; }
  };
  if (platform === 'darwin') {
    const bundle = macBundlePath(execPath);
    if (!bundle) return null;
    const marker = read(path.posix.join(bundle, 'Contents', 'Resources', 'bundle-type'));
    return marker === null || marker === 'app' ? 'app' : null;
  }
  if (platform === 'win32') {
    if (typeof execPath !== 'string' || path.win32.basename(execPath).toLowerCase() !== identity.WINDOWS_EXE) return null;
    const dir = path.win32.dirname(execPath);
    const marker = read(path.win32.join(dir, 'resources', 'bundle-type'));
    if (marker === 'nsis' || marker === 'msi' || marker === 'portable') return marker;
    if (marker !== null) return null;
    const exists = (name) => { try { return fs.existsSync(path.win32.join(dir, name)); } catch { return false; } };
    if (exists('uninstall.exe') || exists(`Uninstall ${identity.PRODUCT_NAME}.exe`)) return 'nsis';
    return sameWindowsDir(installDir(LEGACY_MSI_KEY), dir) ? 'msi' : null;
  }
  if (platform === 'linux' && resourcesDir && appImagePath({ env, fs })) {
    return read(path.posix.join(resourcesDir, 'bundle-type')) === 'appimage' ? 'appimage' : null;
  }
  return null;
}

// --- macOS ---

function plistExecutable(xml) {
  const match = /<key>\s*CFBundleExecutable\s*<\/key>\s*<string>([^<]*)<\/string>/.exec(xml);
  if (!match) return null;
  return match[1].replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'").replace(/&amp;/g, '&').trim();
}

// The unpacked `<staging>/Werkschaft.app` must name and hold its executable.
async function validateMacApp(app, { fs = nodeFs } = {}) {
  const fsp = fs.promises;
  const top = await fsp.readdir(path.dirname(app));
  if (top.length !== 1 || top[0] !== identity.MAC_BUNDLE) throw new Error('The update archive must hold only Werkschaft.app');
  let plist;
  try { plist = await fsp.readFile(path.join(app, 'Contents', 'Info.plist'), 'utf8'); } catch {
    throw new Error('The update bundle has no Info.plist');
  }
  if (plistExecutable(plist) !== identity.MAC_EXECUTABLE) throw new Error('The update bundle names another executable');
  const exe = await fsp.lstat(path.join(app, 'Contents', 'MacOS', identity.MAC_EXECUTABLE)).catch(() => null);
  if (!exe || !exe.isFile() || !(exe.mode & 0o111)) throw new Error('The update bundle has no executable');
}

const sh = (text) => `'${String(text).replace(/'/g, `'\\''`)}'`;
const appleString = (text) => `"${String(text).replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;

// The same moves as the unprivileged swap, deleting the previous app only once
// the new one is in place (plugin privileged_install_command, move branch).
function privilegedSwapScript(target, staged, backup, cleanup) {
  const command = `mv -f ${sh(target)} ${sh(backup)} && { mv -f ${sh(staged)} ${sh(target)} || ` +
    `{ mv -f ${sh(backup)} ${sh(target)}; exit 1; }; } && rm -rf ${sh(backup)} ${sh(cleanup)}`;
  return `do shell script ${appleString(command)} with administrator privileges`;
}

function run(spawn, file, args, options = {}) {
  return new Promise((resolve, reject) => {
    let child;
    try { child = spawn(file, args, { stdio: 'ignore', ...options }); } catch (error) { reject(error); return; }
    child.once('error', reject);
    child.once('exit', (code, signal) => (code === 0 ? resolve() : reject(new Error(`${file} exited with ${signal || code}`))));
  });
}

const denied = (error) => error && (error.code === 'EPERM' || error.code === 'EACCES');

async function exists(fsp, file) {
  try { await fsp.lstat(file); return true; } catch { return false; }
}

// Installs `bytes` (a verified `.app.tar.gz`) over `bundle`. Throws on failure
// with the installed bundle left (or put back) in place where possible.
async function installMac({ bytes, bundle, fs = nodeFs, spawn, tmpdir = nodeOs.tmpdir(), random = crypto.randomBytes, log = () => {} }) {
  const fsp = fs.promises;
  if (!(await fsp.lstat(bundle)).isDirectory()) throw new Error('The installed bundle is not a directory');
  const parent = path.dirname(bundle);
  const tag = () => random(6).toString('hex');
  let staging;
  let privileged = false;
  try {
    staging = await fsp.mkdtemp(path.join(parent, `.${path.basename(bundle)}.update-`));
  } catch (error) {
    if (!denied(error)) throw error;
    // The install folder needs admin rights: stage in temp, move with `mv`.
    staging = await fsp.mkdtemp(path.join(tmpdir, 'werkschaft-update-'));
    privileged = true;
  }
  const app = path.join(staging, identity.MAC_BUNDLE);
  const backup = `${bundle}.old-${tag()}`;
  try {
    await extractTarGz(bytes, staging, { topLevel: identity.MAC_BUNDLE, fs });
    await validateMacApp(app, { fs });
    if (!privileged) {
      try {
        await fsp.rename(bundle, backup);
      } catch (error) {
        if (!denied(error)) throw error;
        privileged = true;
      }
    }
    if (privileged) {
      log('Shell update needs administrator privileges to replace the app');
      try {
        await run(spawn, '/usr/bin/osascript', ['-e', privilegedSwapScript(bundle, app, backup, staging)]);
      } catch (error) {
        if (!(await exists(fsp, bundle)) && (await exists(fsp, backup))) {
          await fsp.rename(backup, bundle).catch(() => {});
        }
        throw error;
      }
    } else {
      try {
        await fsp.rename(app, bundle);
      } catch (error) {
        await fsp.rename(backup, bundle).catch((restore) => log(`Could not restore the previous app: ${restore.message}`));
        throw error;
      }
      await fsp.rm(backup, { recursive: true, force: true }).catch((error) => log(`Could not remove the previous app: ${error.message}`));
    }
  } finally {
    await fsp.rm(staging, { recursive: true, force: true }).catch(() => {});
  }
  // The plugin `touch`es the bundle so Finder and LaunchServices see the change.
  const now = new Date();
  await fsp.utimes(bundle, now, now).catch(() => {});
  return { bundle };
}

// `open -n` the swapped bundle (used when no relaunch hook is injected).
function relaunchMac({ bundle, spawn }) {
  const child = spawn('/usr/bin/open', ['-n', bundle], { detached: true, stdio: 'ignore' });
  child.on?.('error', () => {});
  child.unref?.();
}

// --- Windows ---

// escape_nsis_current_exe_arg: Windows argv quoting, also quoting `/`.
function escapeNsisArg(arg) {
  const quote = arg === '' || /[ \t/]/.test(arg);
  let out = quote ? '"' : '';
  let backslashes = 0;
  for (const ch of arg) {
    if (ch === '\\') backslashes++;
    else {
      if (ch === '"') out += '\\'.repeat(backslashes + 1);
      backslashes = 0;
    }
    out += ch;
  }
  if (quote) out += '\\'.repeat(backslashes) + '"';
  return out;
}

// escape_msi_property_arg.
function escapeMsiArg(arg) {
  if (arg === '') return '""""';
  if (!arg.includes(' ') && !arg.includes('"')) return arg;
  const doubled = arg.replace(/"/g, '""""');
  if (doubled.startsWith('-')) {
    const eq = doubled.indexOf('=');
    if (eq >= 0) return `${doubled.slice(0, eq)}=""${doubled.slice(eq + 1)}""`;
  }
  return `""${doubled}""`;
}

// Passive install mode with restart-after-install (the plugin defaults).
// /LANGUAGE=<lcid> sits before /ARGS so the restarted app's arguments can
// never read as an installer flag (bridge.nsi re-reads it from the head):
// Korean locales get 1042, everything else 1033. `locale` accepts the
// same string-or-lazy-reader values as i18n resolveLocale, so the shell
// updater's lazy app.getLocale() reader passes through unchanged.
function nsisParameters(args = [], locale = 'en') {
  const language = resolveLocale(locale) === 'ko' ? '/LANGUAGE=1042' : '/LANGUAGE=1033';
  return ['/P', '/UPDATE', '/R', language, '/ARGS', ...args.map(escapeNsisArg)].join(' ');
}

function msiParameters(file, args = []) {
  return ['/i', `"${file}"`, '/passive', '/promptrestart', 'AUTOLAUNCHAPP=True',
    `LAUNCHAPPARGS="${args.map(escapeMsiArg).join(' ')}"`].join(' ');
}

// argv[0] of the installer's command line. Node puts `options.argv0` (else
// the file) in front of the arguments, and libuv (uv_spawn ->
// make_program_args) joins them with spaces, copying each element unquoted
// when windowsVerbatimArguments is set; argv[0] is no exception. The image
// itself is found from `file` (search_path -> lpApplicationName), so an
// unquoted `C:\Users\John Doe\...\installer.exe` still starts, but its
// command line then splits at the space: NSIS skips its own name only up to
// the first space unless it is quoted, and would read `Doe\...` as its
// parameters. Windows paths cannot hold `"`, so plain quotes suffice.
function installerArgv0(program) {
  return `"${program}"`;
}

const MZ = Buffer.from('MZ');
const OLE = Buffer.from('d0cf11e0a1b11ae1', 'hex');

// NSIS updater handoff metadata, published inside the fresh updater temp
// directory after the detached installer spawns. startup-sweep.cjs reads
// exactly this name/schema (keep UPDATER_META_FILE in sync there); a
// directory without valid metadata is never deleted by the sweep. The
// recorded pid is ALWAYS the detached installer's own pid, never the
// parent app's: the parent quits right after installWindows resolves,
// so parent lifetime proves nothing about the installer.
const UPDATER_META_FILE = 'werkschaft-updater.json';
const UPDATER_META_VERSION = 1;

// Publish {version,pid,installer,directory} atomically (fresh sibling temp
// with 'wx', flush, rename). A crash mid-publish leaves the directory
// unmarked (ineligible), never half-marked. The temp file is unlinked only
// when this call created it: if the exclusive open failed, the existing
// file is not ours to remove.
async function publishUpdaterMeta(fsp, dir, pid, installerName) {
  const meta = { version: UPDATER_META_VERSION, pid, installer: installerName, directory: path.basename(dir) };
  const tmp = path.join(dir, `.${UPDATER_META_FILE}.tmp`);
  const final = path.join(dir, UPDATER_META_FILE);
  let created = false;
  try {
    const handle = await fsp.open(tmp, 'wx');
    created = true;
    try {
      await handle.writeFile(`${JSON.stringify(meta)}\n`, 'utf8');
      await handle.sync();
    } finally { await handle.close(); }
    await fsp.rename(tmp, final);
  } catch (error) {
    if (created) { try { await fsp.unlink(tmp); } catch {} }
    throw error;
  }
  return final;
}

// Shared detached spawn for both Windows installers; resolves the child on
// its 'spawn' event, rejects on a synchronous throw or 'error'.
async function spawnDetached(spawn, program, parameters) {
  return await new Promise((resolve, reject) => {
    let child;
    try {
      child = spawn(program, [parameters], { detached: true, stdio: 'ignore', windowsVerbatimArguments: true,
        argv0: installerArgv0(program) });
    } catch (error) { reject(error); return; }
    child.once('error', reject);
    child.once('spawn', () => resolve(child));
  });
}

// Writes the installer and starts it detached; resolves once it has spawned.
async function installWindows({ bytes, bundleType, version, args = [], env = {}, fs = nodeFs, spawn,
  tmpdir = nodeOs.tmpdir(), random = crypto.randomBytes, locale = 'en' }) {
  const fsp = fs.promises;
  const nsis = bundleType === 'nsis';
  if (nsis ? !bytes.subarray(0, 2).equals(MZ) : !bytes.subarray(0, 8).equals(OLE)) {
    throw new Error('The update file is not a Windows installer');
  }
  const dir = await fsp.mkdtemp(path.join(tmpdir, `${identity.PRODUCT_NAME}-${version}-updater-`));
  const file = path.join(dir, `${identity.PRODUCT_NAME}-${version}-installer${random(6).toString('hex')}${nsis ? '.exe' : '.msi'}`);
  await fsp.writeFile(file, bytes, { flag: 'wx' });
  const program = nsis ? file : (env.SYSTEMROOT ? `${env.SYSTEMROOT}\\System32\\msiexec.exe` : 'msiexec.exe');
  const parameters = nsis ? nsisParameters(args, locale) : msiParameters(file, args);
  const child = await spawnDetached(spawn, program, parameters);
  // Unref before any further await/failure: the child is detached and must
  // never hold the parent, even when the NSIS handoff below rejects.
  try { child.unref?.(); } catch {}
  if (nsis) {
    // NSIS-only handoff: persist the detached installer's own pid (never
    // this process's) before resolving; never resolve without persisted
    // identity. Spawn errors above never reach here, so no metadata is
    // published for a child that did not start. MSI keeps its prior
    // behavior: detached spawn only, no pid requirement, no metadata.
    const pid = child.pid;
    if (!Number.isSafeInteger(pid) || pid <= 0 || pid > 0x7fffffff) {
      throw new Error('The installer did not report a process id');
    }
    await publishUpdaterMeta(fsp, dir, pid, path.basename(file));
  }
  return { program, parameters, file };
}

module.exports = {
  macBundlePath, detectBundleType, plistExecutable, validateMacApp, privilegedSwapScript, installMac, relaunchMac,
  escapeNsisArg, escapeMsiArg, nsisParameters, msiParameters, installerArgv0, installWindows,
  LEGACY_MSI_KEY, registryInstallDir,
  installPortable, installAppImage,
};
