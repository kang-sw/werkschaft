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

// The per-user key the Tauri MSI (v0.54.0) wrote; the NSIS layout is told
// apart by its uninstaller instead.
const LEGACY_MSI_KEY = 'HKCU\\Software\\werkschaft\\Werkschaft';

// Whether a registry key exists (`reg query` exits 0). Only on a Windows
// host; anything else, or any failure, is false.
function registryKeyExists(key, { execFileSync = childProcess.execFileSync, env = process.env, hostPlatform = process.platform } = {}) {
  if (hostPlatform !== 'win32') return false;
  const reg = path.win32.join(env.SystemRoot || env.SYSTEMROOT || 'C:\\Windows', 'System32', 'reg.exe');
  try {
    execFileSync(reg, ['query', key], { stdio: 'ignore', windowsHide: true, timeout: 5000 });
    return true;
  } catch { return false; }
}

// Tauri baked the bundle type into the binary at bundling time. The Electron
// package states it in `<resources>/bundle-type`. Portable and AppImage
// updates require explicit markers; APPIMAGE names the installed Linux file,
// while execPath belongs to its temporary mount. For legacy installs,
// a macOS `.app` layout counts as `app`, a Windows
// install with the NSIS uninstaller beside the exe counts as `nsis`, and one
// without it counts as `msi` when the Tauri MSI's HKCU key exists
// (`registryKey`, injectable). Anything else (development runs, unknown
// layouts) has no updater.
function detectBundleType({ platform, execPath, resourcesDir = process.resourcesPath, env = process.env, fs = nodeFs, registryKey = registryKeyExists }) {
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
    return registryKey(LEGACY_MSI_KEY) ? 'msi' : null;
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
function nsisParameters(args = []) {
  return ['/P', '/UPDATE', '/R', '/ARGS', ...args.map(escapeNsisArg)].join(' ');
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

// Atomically publish {version, pid, installer, directory} as the last step
// of the NSIS handoff: write a fresh sibling temp file with 'wx', flush it
// to disk, then rename onto the final name. The temp file never carries a
// valid final name, so a crash mid-publish leaves the directory unmarked
// (ineligible) rather than half-marked. Best-effort temp cleanup on failure.
async function publishUpdaterMeta(fsp, dir, pid, installerName) {
  const meta = { version: UPDATER_META_VERSION, pid, installer: installerName, directory: path.basename(dir) };
  const tmp = path.join(dir, `.${UPDATER_META_FILE}.tmp`);
  const final = path.join(dir, UPDATER_META_FILE);
  try {
    const handle = await fsp.open(tmp, 'wx');
    try {
      await handle.writeFile(`${JSON.stringify(meta)}\n`, 'utf8');
      await handle.sync();
    } finally { await handle.close(); }
    await fsp.rename(tmp, final);
  } catch (error) {
    try { await fsp.unlink(tmp); } catch {}
    throw error;
  }
  return final;
}

// Writes the installer and starts it detached; resolves once it has spawned.
async function installWindows({ bytes, bundleType, version, args = [], env = {}, fs = nodeFs, spawn,
  tmpdir = nodeOs.tmpdir(), random = crypto.randomBytes }) {
  const fsp = fs.promises;
  const nsis = bundleType === 'nsis';
  if (nsis ? !bytes.subarray(0, 2).equals(MZ) : !bytes.subarray(0, 8).equals(OLE)) {
    throw new Error('The update file is not a Windows installer');
  }
  const dir = await fsp.mkdtemp(path.join(tmpdir, `${identity.PRODUCT_NAME}-${version}-updater-`));
  const file = path.join(dir, `${identity.PRODUCT_NAME}-${version}-installer${random(6).toString('hex')}${nsis ? '.exe' : '.msi'}`);
  await fsp.writeFile(file, bytes, { flag: 'wx' });
  const program = nsis ? file : (env.SYSTEMROOT ? `${env.SYSTEMROOT}\\System32\\msiexec.exe` : 'msiexec.exe');
  const parameters = nsis ? nsisParameters(args) : msiParameters(file, args);
  if (!nsis) {
    // MSI/WiX is excluded from the metadata handoff: detached spawn only,
    // exactly as before (no pid requirement, no metadata file).
    await new Promise((resolve, reject) => {
      let child;
      try {
        child = spawn(program, [parameters], { detached: true, stdio: 'ignore', windowsVerbatimArguments: true,
          argv0: installerArgv0(program) });
      } catch (error) { reject(error); return; }
      child.once('error', reject);
      child.once('spawn', () => { child.unref?.(); resolve(); });
    });
    return { program, parameters, file };
  }
  // NSIS handoff: the detached installer's own pid (never this process's)
  // must be reported on spawn and the strict metadata tied to the exact
  // random installer basename and this exact folder must be published
  // (awaited, as the last step) before resolving, so a later startup sweep
  // can prove the installer is gone before deleting this directory. The
  // child is unref'd even when metadata publication fails (the installer is
  // already detached and running; failure rejects but must not hold the
  // parent), and spawn errors never produce metadata: unmarked stays
  // ineligible forever.
  return await new Promise((resolve, reject) => {
    let child;
    try {
      // One verbatim parameter string, as ShellExecuteW received it, after
      // the program quoted as ShellExecuteW quoted lpFile (installerArgv0).
      child = spawn(program, [parameters], { detached: true, stdio: 'ignore', windowsVerbatimArguments: true,
        argv0: installerArgv0(program) });
    } catch (error) { reject(error); return; }
    let settled = false;
    const fail = (error) => {
      if (settled) return;
      settled = true;
      try { child.unref?.(); } catch {}
      reject(error);
    };
    child.once('error', fail);
    child.once('spawn', async () => {
      if (settled) return;
      const pid = child.pid;
      try { child.unref?.(); } catch {}
      if (!Number.isSafeInteger(pid) || pid <= 0) {
        settled = true;
        reject(new Error('The installer did not report a process id'));
        return;
      }
      let metadata;
      try {
        metadata = await publishUpdaterMeta(fsp, dir, pid, path.basename(file));
      } catch (error) { fail(error); return; }
      settled = true;
      resolve({ program, parameters, file, pid, metadata });
    });
  });
}

module.exports = {
  macBundlePath, detectBundleType, plistExecutable, validateMacApp, privilegedSwapScript, installMac, relaunchMac,
  escapeNsisArg, escapeMsiArg, nsisParameters, msiParameters, installerArgv0, installWindows,
  UPDATER_META_FILE, UPDATER_META_VERSION, publishUpdaterMeta,
  LEGACY_MSI_KEY, registryKeyExists,
  installPortable, installAppImage,
};
