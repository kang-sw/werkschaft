'use strict';
const nodeFs = require('node:fs');
const path = require('node:path');
const { extractZip } = require('./zip-reader.cjs');
const { WINDOWS_EXE } = require('./identity.cjs');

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

function retainedRoots(target, selected = []) {
  const roots = new Set(['portable-data']);
  for (const location of selected.filter(Boolean)) {
    const relative = path.win32.relative(target, location);
    if (!relative) throw new Error('Selected data location is the portable install directory');
    if (path.win32.isAbsolute(relative) || relative === '..' || relative.startsWith('..\\')) continue;
    roots.add(relative.split('\\')[0]);
  }
  return [...roots];
}

function portableScript(plan) {
  // Data is encoded rather than interpolated into PowerShell code. The helper
  // and staging tree live outside the locked install and are type-5 blobs.
  const encoded = Buffer.from(JSON.stringify(plan), 'utf8').toString('base64');
  return `$ErrorActionPreference = 'Stop'
$p = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('${encoded}')) | ConvertFrom-Json
$movedOld = $false
$installed = $false
$retained = [Collections.Generic.List[string]]::new()
function Launch-App {
  $options = @{ FilePath = (Join-Path $p.target '${WINDOWS_EXE}'); WorkingDirectory = $p.target; PassThru = $true }
  if ($p.arguments) { $options.ArgumentList = $p.arguments }
  $child = Start-Process @options
  if ($child.WaitForExit(2000) -and $child.ExitCode -ne 0) { throw 'Updated app failed to launch' }
}
try {
  # Wait on the process object, then the executable lock (other Electron children
  # can briefly outlive the main process). All retries are detached and bounded.
  $parent = Get-Process -Id $p.pid -ErrorAction SilentlyContinue
  if ($parent -and -not $parent.WaitForExit($p.waitSeconds * 1000)) { throw 'Timed out waiting for Werkschaft to exit' }
  $deadline = [DateTime]::UtcNow.AddSeconds($p.waitSeconds)
  while ($true) {
    try {
      $handle = [IO.File]::Open((Join-Path $p.target '${WINDOWS_EXE}'), 'Open', 'ReadWrite', 'None')
      $handle.Dispose()
      [IO.Directory]::Move($p.target, $p.backup)
      $movedOld = $true
      break
    } catch {
      if ([DateTime]::UtcNow -ge $deadline) { throw }
      Start-Sleep -Milliseconds 250
    }
  }
  [IO.Directory]::Move($p.staged, $p.target)
  $installed = $true
  foreach ($name in $p.retain) {
    $source = Join-Path $p.backup $name
    if (Test-Path -LiteralPath $source) {
      [IO.Directory]::Move($source, (Join-Path $p.target $name))
      $retained.Add($name)
    }
  }
  Launch-App
} catch {
  $failure = $_ | Out-String
  try {
    if ($installed) {
      # Keep retained data in the live target until its lock has cleared.
      $deadline = [DateTime]::UtcNow.AddSeconds($p.waitSeconds)
      while ($true) {
        try {
          [IO.Directory]::Move($p.target, $p.staged)
          break
        } catch {
          if ([DateTime]::UtcNow -ge $deadline) { throw }
          Start-Sleep -Milliseconds 250
        }
      }
      foreach ($name in $retained) { [IO.Directory]::Move((Join-Path $p.staged $name), (Join-Path $p.backup $name)) }
    }
    if ($movedOld) { [IO.Directory]::Move($p.backup, $p.target) }
    # A parent still running after timeout needs no second instance.
    if (-not (Get-Process -Id $p.pid -ErrorAction SilentlyContinue)) { Launch-App }
  } catch { $failure += ($_ | Out-String) }
  [IO.File]::WriteAllText((Join-Path $p.work 'failure.txt'), $failure)
  # Never remove staging/backup when recovery could not finish.
  exit 1
}
Remove-Item -LiteralPath $p.work -Recurse -Force -ErrorAction SilentlyContinue
`;
}

function spawnDetached(spawn, program, args, options = {}) {
  return new Promise((resolve, reject) => {
    let child;
    try { child = spawn(program, args, { detached: true, stdio: 'ignore', ...options }); } catch (error) { reject(error); return; }
    child.once('error', reject);
    child.once('spawn', () => { child.unref?.(); resolve(); });
  });
}

async function installPortable({ bytes, execPath, selectedData = [], args = [], env = process.env, pid = process.pid,
  fs = nodeFs, spawn, waitSeconds = WAIT_SECONDS, cwd = process.cwd() }) {
  if (path.win32.basename(execPath).toLowerCase() !== WINDOWS_EXE) throw new Error('Unknown portable executable');
  env = handoffEnv(env, 'win32', cwd);
  const fsp = fs.promises;
  const target = await fsp.realpath(path.win32.dirname(execPath));
  const locations = await Promise.all([...selectedData, env.WS_CACHE_HOME].filter(Boolean).map(async location => {
    try { return await fsp.realpath(location); } catch (error) {
      if (error.code === 'ENOENT') return location;
      throw error;
    }
  }));
  const retain = retainedRoots(target, locations);
  if (!(await fsp.lstat(target)).isDirectory()) throw new Error('Portable install is not a directory');
  const work = await fsp.mkdtemp(path.win32.join(path.win32.dirname(target), '.Werkschaft.update-'));
  try {
    const unpacked = path.join(work, 'unpacked');
    await fsp.mkdir(unpacked);
    await extractZip(bytes, unpacked, { fs });
    const staged = path.join(unpacked, 'Werkschaft');
    const exe = path.join(staged, WINDOWS_EXE);
    validatePortableExe(await fsp.readFile(exe));
    if ((await fsp.readFile(path.join(staged, 'resources', 'bundle-type'), 'utf8')).trim() !== 'portable') {
      throw new Error('Portable update has no portable marker');
    }
    for (const name of retain) {
      try { await fsp.lstat(path.join(staged, name)); } catch (error) { if (error.code === 'ENOENT') continue; throw error; }
      throw new Error(`Portable update conflicts with selected data: ${name}`);
    }
    const plan = { target, staged, backup: path.join(work, 'previous'), work, retain, pid, waitSeconds, arguments: windowsArguments(args) };
    const helper = path.join(work, 'swap.ps1');
    // Windows PowerShell 5 reads UTF-8 reliably with a BOM.
    await fsp.writeFile(helper, '\ufeff' + portableScript(plan), { flag: 'wx' });
    const program = path.win32.join(env.SystemRoot || env.SYSTEMROOT || 'C:\\Windows', 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
    await spawnDetached(spawn, program, ['-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', helper],
      { windowsHide: true, cwd: path.dirname(work), env });
    return { helper, plan };
  } catch (error) {
    await fsp.rm(work, { recursive: true, force: true }).catch(() => {});
    throw error;
  }
}

module.exports = { WAIT_SECONDS, handoffEnv, validatePortableExe, windowsArguments, retainedRoots, portableScript, spawnDetached, installPortable };
