'use strict';
// Real-OS process probe, listener status, exit-check, and verified termination
// tools for cutover-process.cjs (acyclic middle layer: depends only on
// cutover-process-parsers.cjs and daemon-publish.cjs).
const fs = require('node:fs');
const path = require('node:path');
const { execFile } = require('node:child_process');
const { hashFile } = require('./daemon-publish.cjs');
const {
  PROBE_TIMEOUT_MS,
  WINDOWS_EXEC_TIMEOUT_MS,
  WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
  WINDOWS_LISTENER_SCAN_OK,
  LISTENER_SCAN_MAX_BUFFER_BYTES,
  LISTENER_UNKNOWN,
  isPid,
  isPort,
  normalizeSnapshot,
  parsePsStartToken,
  parseLsofTxt,
  parseWindowsProbeJson,
  scanLsofListenerPids,
  lsofListenerStatusFromScan,
  parseSsListenerStatus,
  parseWindowsListenerStatus,
} = require('./cutover-process-parsers.cjs');

// Windows listener ownership: enumerate EVERY listening socket
// (port + owning pid per row) and let the JS side filter by port.
// Filtering inside PowerShell (-LocalPort) would make "no rows" the
// answer for both a vacant port and a failed query, so the script
// reports WS_LISTEN_SCAN_OK only after its own enumeration succeeded
// (ErrorAction Stop turns a cmdlet failure into a failed command,
// never a vacant verdict). No first-row selection: the JS side
// requires exactly one distinct owner across all rows for the port
// before anything is trusted.
function windowsListenerScript() {
  return `$c = Get-NetTCPConnection -State Listen -ErrorAction Stop; Write-Output '${WINDOWS_LISTENER_SCAN_OK}'; if ($c) { @($c) | ForEach-Object { "$($_.LocalPort) $($_.OwningProcess)" } }`;
}

const WINDOWS_SCRIPT = [
  "$ErrorActionPreference = 'Stop'",
  "Add-Type -TypeDefinition @'",
  'using System;',
  'using System.Runtime.InteropServices;',
  'using System.Text;',
  'public static class WsCutoverProcessNative {',
  '  [DllImport("kernel32.dll", SetLastError=true)] public static extern IntPtr OpenProcess(UInt32 access, bool inheritHandle, UInt32 processId);',
  '  [DllImport("kernel32.dll", SetLastError=true)] public static extern bool GetProcessTimes(IntPtr handle, out long creation, out long exitTime, out long kernelTime, out long userTime);',
  '  [DllImport("kernel32.dll", SetLastError=true, CharSet=CharSet.Unicode)] public static extern bool QueryFullProcessImageName(IntPtr handle, UInt32 flags, StringBuilder text, ref UInt32 size);',
  '  [DllImport("kernel32.dll", SetLastError=true)] public static extern bool TerminateProcess(IntPtr handle, UInt32 exitCode);',
  '  [DllImport("kernel32.dll", SetLastError=true)] public static extern UInt32 WaitForSingleObject(IntPtr handle, UInt32 milliseconds);',
  '  [DllImport("kernel32.dll", SetLastError=true)] public static extern bool CloseHandle(IntPtr handle);',
  '  public static IntPtr OpenProcessChecked(UInt32 access, bool inheritHandle, UInt32 processId, out int win32Error) {',
  '    IntPtr handle = OpenProcess(access, inheritHandle, processId);',
  '    win32Error = handle == IntPtr.Zero ? Marshal.GetLastWin32Error() : 0;',
  '    return handle;',
  '  }',
  '}',
  "'@",
  "$mode = $env:WS_CUTOVER_MODE",
  "$targetPid = [uint32]$env:WS_CUTOVER_PID",
  '$access = [uint32]0x1000',
  "if ($mode -eq 'terminate') { $access = [uint32](0x0001 -bor 0x1000 -bor 0x00100000) }",
  "if ($mode -eq 'exit-check') { $access = [uint32](0x1000 -bor 0x00100000) }",
  '$openError = 0',
  '$handle = [WsCutoverProcessNative]::OpenProcessChecked($access, $false, $targetPid, [ref]$openError)',
  'if ($handle -eq [IntPtr]::Zero) {',
  '  $err = $openError',
  "  if ($err -eq 5) { Write-Output '{\"found\":false,\"error\":\"access_denied\"}'; exit 0 }",
  "  if ($err -eq 87) { Write-Output '{\"found\":false,\"error\":\"invalid_parameter\"}'; exit 0 }",
  "  Write-Output '{\"found\":false,\"error\":\"open_failed\"}'; exit 0 }",
  'try {',
  '  $creation = [long]0; $exitT = [long]0; $kern = [long]0; $user = [long]0',
  '  if (-not [WsCutoverProcessNative]::GetProcessTimes($handle, [ref]$creation, [ref]$exitT, [ref]$kern, [ref]$user)) {',
  "    Write-Output '{\"found\":false}'; exit 0 }",
  '  $builder = New-Object System.Text.StringBuilder 1024',
  '  $size = [uint32]$builder.Capacity',
  '  if (-not [WsCutoverProcessNative]::QueryFullProcessImageName($handle, 0, $builder, [ref]$size)) {',
  "    Write-Output '{\"found\":false}'; exit 0 }",
  '  $image = $builder.ToString()',
  '  $hash = (Get-FileHash -LiteralPath $image -Algorithm SHA256).Hash.ToLowerInvariant()',
  "  if ($mode -eq 'terminate') {",
  '    $expectedStart = [string]$env:WS_CUTOVER_EXPECTED_START_TOKEN',
  '    $expectedImage = [string]$env:WS_CUTOVER_EXPECTED_IMAGE_PATH',
  '    $expectedHash = [string]$env:WS_CUTOVER_EXPECTED_IMAGE_HASH',
  '    $startMismatch = ($creation.ToString() -ne $expectedStart)',
  '    if ($startMismatch -or $image.ToLowerInvariant() -ne $expectedImage.ToLowerInvariant() -or $hash -ne $expectedHash) {',
  "      Write-Output (@{ found = $true; terminated = $false; mismatch = $true; start_mismatch = $startMismatch } | ConvertTo-Json -Compress); exit 0 }",
  '    $terminated = [WsCutoverProcessNative]::TerminateProcess($handle, 1)',
  '    if (-not $terminated) {',
  "      Write-Output (@{ found = $true; terminated = $false; exited = $false } | ConvertTo-Json -Compress); exit 0 }",
  '    $wait = [WsCutoverProcessNative]::WaitForSingleObject($handle, 10000)',
  '    $exited = ($wait -eq 0)',
  '    Write-Output (@{ found = $true; terminated = $true; exited = $exited } | ConvertTo-Json -Compress); exit 0 }',
  "  if ($mode -eq 'exit-check') {",
  '    $expectedStart = [string]$env:WS_CUTOVER_EXPECTED_START_TOKEN',
  '    $expectedImage = [string]$env:WS_CUTOVER_EXPECTED_IMAGE_PATH',
  '    $expectedHash = [string]$env:WS_CUTOVER_EXPECTED_IMAGE_HASH',
  '    $startMismatch = ($creation.ToString() -ne $expectedStart)',
  '    if ($startMismatch -or $image.ToLowerInvariant() -ne $expectedImage.ToLowerInvariant() -or $hash -ne $expectedHash) {',
  "      Write-Output (@{ found = $true; mismatch = $true; start_mismatch = $startMismatch; exited = $false } | ConvertTo-Json -Compress); exit 0 }",
  '    $wait = [WsCutoverProcessNative]::WaitForSingleObject($handle, 0)',
  '    $exited = ($wait -eq 0)',
  '    Write-Output (@{ found = $true; exited = $exited } | ConvertTo-Json -Compress); exit 0 }',
  '  Write-Output (@{ found = $true; pid = [int]$targetPid; start_token = $creation.ToString(); image_path = $image; image_hash = $hash } | ConvertTo-Json -Compress)',
  '} finally {',
  '  $null = [WsCutoverProcessNative]::CloseHandle($handle)',
  '}',
].join('\n');

function defaultExecFile(file, args, options = {}) {
  return new Promise((resolve, reject) => {
    execFile(file, args, {
      timeout: PROBE_TIMEOUT_MS, maxBuffer: 64 * 1024, windowsHide: true, ...options,
    }, (error, stdout, stderr) => {
      if (error) reject(error);
      else resolve({ stdout: String(stdout || ''), stderr: String(stderr || '') });
    });
  });
}

function canonicalImagePath(imagePath, fsImpl) {
  try { return fsImpl.realpathSync.native(imagePath); } catch { return imagePath; }
}

// Real-OS process tools. `probe` captures one instance snapshot (pid +
// start token + image path + image sha256); `terminate` acts only on
// the verified instance — on Windows the verify (creation time, image,
// hash) and TerminateProcess run against the same OpenProcess handle in
// one script invocation, on POSIX the start token is re-probed
// immediately before the signal. Every failure path returns null/false:
// unverifiable means untouchable.
function createCutoverProcessTools({
  platform = process.platform,
  execFileImpl = defaultExecFile,
  hashOfFile = hashFile,
  fsImpl = fs,
  pathImpl = path,
  killImpl = (pid, signal) => process.kill(pid, signal),
  ownPid = process.pid,
} = {}) {
  const isWindows = platform === 'win32';

  const run = async (file, args, options) => {
    try { return (await execFileImpl(file, args, options)).stdout; } catch { return null; }
  };

  async function windowsRun(mode, pidValue, extraEnv = {}) {
    const stdout = await run('powershell.exe', [
      '-NoProfile', '-NonInteractive', '-WindowStyle', 'Hidden', '-Command', WINDOWS_SCRIPT,
    ], {
      // Terminate mode waits up to WINDOWS_TERMINATE_WAIT_MS inside the
      // script; the exec budget must cover that wait plus startup and
      // hashing, so a cold host cannot lose the verdict to a timeout.
      timeout: mode === 'terminate'
        ? WINDOWS_TERMINATE_EXEC_TIMEOUT_MS : WINDOWS_EXEC_TIMEOUT_MS,
      env: {
        ...process.env, WS_CUTOVER_MODE: mode, WS_CUTOVER_PID: String(pidValue), ...extraEnv,
      },
    });
    return stdout === null ? null : parseWindowsProbeJson(stdout);
  }

  async function probePosix(pidValue) {
    const startToken = parsePsStartToken(await run('ps', ['-p', String(pidValue), '-o', 'lstart=']));
    if (!startToken) return null;
    let imagePath = null;
    if (platform === 'linux') {
      try {
        const target = fsImpl.readlinkSync(pathImpl.join('/proc', String(pidValue), 'exe'));
        if (typeof target === 'string' && !target.endsWith(' (deleted)')) imagePath = target;
      } catch { imagePath = null; }
    }
    if (!imagePath) {
      imagePath = parseLsofTxt(await run('lsof', ['-p', String(pidValue), '-a', '-d', 'txt', '-Fn']));
    }
    if (!imagePath) return null;
    const canonical = canonicalImagePath(imagePath, fsImpl);
    let imageHash;
    try { imageHash = String(hashOfFile(canonical)).toLowerCase(); } catch { return null; }
    return normalizeSnapshot({ pid: pidValue, startToken, imagePath: canonical, imageHash });
  }

  async function probe(pidValue) {
    if (!isPid(pidValue)) return null;
    if (isWindows) {
      const value = await windowsRun('probe', pidValue);
      if (!value || value.found !== true) return null;
      return normalizeSnapshot({
        pid: pidValue, startToken: String(value.start_token || ''),
        imagePath: value.image_path, imageHash: String(value.image_hash || '').toLowerCase(),
      });
    }
    try { return await probePosix(pidValue); } catch { return null; }
  }

  async function terminatePosix(snapshot, force) {
    const startToken = parsePsStartToken(await run('ps', ['-p', String(snapshot.pid), '-o', 'lstart=']));
    if (!startToken) {
      // A missing ps line conflates gone with a transient ps failure;
      // only a positive ESRCH from signal 0 proves the pid is gone.
      try { killImpl(snapshot.pid, 0); return { ok: false }; }
      catch (error) {
        return error && error.code === 'ESRCH' ? { ok: false, gone: true } : { ok: false };
      }
    }
    if (startToken !== snapshot.startToken) return { ok: false, mismatch: true };
    try {
      killImpl(snapshot.pid, force ? 'SIGKILL' : 'SIGTERM');
    } catch { return { ok: false }; }
    return { ok: true };
  }

  // Positive OS death of the captured instance (direct cutover only;
  // Full Quit keeps its endpoint-based wait). Windows: the same
  // OpenProcess handle that verified creation/image/hash must report
  // signalled via WaitForSingleObject(handle, 0) on a SYNCHRONIZE
  // handle; access-denied is unknown, never gone, and an
  // invalid-parameter open (no such pid) or a creation-time mismatch
  // (pid reused by a new instance) proves the captured instance is
  // gone. An image-path or file-hash mismatch alone never proves
  // death: the image may have been replaced under a living process.
  // POSIX: ESRCH from signal 0, or a verified start-token mismatch
  // against the captured token. Every other outcome is not-gone:
  // failure is never success here.
  async function exitStatus(snapshotValue) {
    const snapshot = normalizeSnapshot(snapshotValue);
    if (!snapshot || snapshot.pid === ownPid) return { gone: false };
    if (isWindows) {
      const value = await windowsRun('exit-check', snapshot.pid, {
        WS_CUTOVER_EXPECTED_START_TOKEN: snapshot.startToken,
        WS_CUTOVER_EXPECTED_IMAGE_PATH: snapshot.imagePath,
        WS_CUTOVER_EXPECTED_IMAGE_HASH: snapshot.imageHash,
      });
      if (!value) return { gone: false };
      if (value.found === false) {
        return value.error === 'invalid_parameter' ? { gone: true } : { gone: false };
      }
      if (value.found !== true) return { gone: false };
      if (value.mismatch === true) {
        const startMismatch = value.start_mismatch === true ||
          value.creation_mismatch === true || value.creationMismatch === true;
        return startMismatch ? { gone: true, mismatch: true } : { gone: false };
      }
      return { gone: value.exited === true };
    }
    let exists = true;
    try { killImpl(snapshot.pid, 0); } catch (error) {
      if (error && error.code === 'ESRCH') return { gone: true };
      exists = error && error.code === 'EPERM';
      if (!exists) return { gone: false };
    }
    const startToken = parsePsStartToken(await run('ps', ['-p', String(snapshot.pid), '-o', 'lstart=']));
    if (startToken && startToken !== snapshot.startToken) return { gone: true, mismatch: true };
    return { gone: false };
  }

  // The closed-set listener verdict for `port`: sole owner,
  // positively vacant, or unknown (see the status parsers). Every
  // enumerator runs UNFILTERED and the port filter happens in JS,
  // so a command failure (run -> null) can never masquerade as a
  // vacant port: vacancy requires a successful, well-formed full
  // scan that simply contains no listener on this port. POSIX tries
  // the full lsof LISTEN scan first (the only enumerator macOS
  // ships) and falls back to ss only when lsof produced no
  // definitive port verdict (failed, empty, or malformed scan); a
  // matched-but-ambiguous or multi-owner lsof result is definitive
  // and never second-guessed by ss. The full scans get a larger
  // buffer than the default probe cap so a busy host's listener
  // table cannot truncate the enumeration into an unknown verdict.
  async function listenerStatus(port) {
    if (!isPort(port)) return LISTENER_UNKNOWN;
    if (isWindows) {
      const stdout = await run('powershell.exe', [
        '-NoProfile', '-NonInteractive', '-WindowStyle', 'Hidden', '-Command', windowsListenerScript(),
      ], { timeout: WINDOWS_EXEC_TIMEOUT_MS, maxBuffer: LISTENER_SCAN_MAX_BUFFER_BYTES });
      return stdout === null ? LISTENER_UNKNOWN : parseWindowsListenerStatus(stdout, port);
    }
    const lsofStdout = await run('lsof', ['-nP', '-iTCP', '-sTCP:LISTEN', '-F', 'pn'],
      { maxBuffer: LISTENER_SCAN_MAX_BUFFER_BYTES });
    if (lsofStdout !== null) {
      const scan = scanLsofListenerPids(lsofStdout, port);
      const status = lsofListenerStatusFromScan(scan);
      if (status.state !== 'unknown') return status;
      // A matched port with an unreadable/several owners is a
      // definitive unknown: never let ss contradict it. Only an
      // empty/malformed lsof scan falls through to ss.
      if (scan.matched) return LISTENER_UNKNOWN;
    }
    const ssStdout = await run('ss', ['-tlnp'], { maxBuffer: LISTENER_SCAN_MAX_BUFFER_BYTES });
    return ssStdout === null ? LISTENER_UNKNOWN : parseSsListenerStatus(ssStdout, port);
  }

  // The pid actually owning the listening socket on `port`, or null
  // when unprovable, vacant, or when several distinct pids own
  // listeners on the port (no first-row-wins). This is the OS
  // listener-ownership half of the owner binding: /health is
  // unauthenticated, so the proof pid must also own the recorded
  // port. (Direct cutover additionally consults listenerStatus so a
  // positively vacant port is never conflated with this null.)
  async function listenerPid(port) {
    const status = await listenerStatus(port);
    return status.state === 'owner' ? status.pid : null;
  }

  async function terminate(snapshotValue, { force = false } = {}) {
    const snapshot = normalizeSnapshot(snapshotValue);
    if (!snapshot || snapshot.pid === ownPid) return { ok: false };
    if (isWindows) {
      const value = await windowsRun('terminate', snapshot.pid, {
        WS_CUTOVER_EXPECTED_START_TOKEN: snapshot.startToken,
        WS_CUTOVER_EXPECTED_IMAGE_PATH: snapshot.imagePath,
        WS_CUTOVER_EXPECTED_IMAGE_HASH: snapshot.imageHash,
      });
      if (!value) return { ok: false };
      if (value.found === false) {
        return value.error === 'invalid_parameter'
          ? { ok: false, gone: true } : { ok: false };
      }
      if (value.mismatch === true) return { ok: false, mismatch: true };
      return {
        ok: value.terminated === true,
        exited: value.terminated === true && value.exited === true,
      };
    }
    try { return await terminatePosix(snapshot, force); } catch { return { ok: false }; }
  }

  return { probe, terminate, exitStatus, listenerPid, listenerStatus, ownPid };
}

module.exports = {
  WINDOWS_SCRIPT,
  windowsListenerScript,
  createCutoverProcessTools,
};
