'use strict';
// One-step direct stop of a live prior-minor (0.55.x) daemon for the
// consented 0.56 cutover: capture the authenticated-health owner proof
// (through the daemon's own fresh-health method, plus actual OS
// listener ownership of the recorded port), best-effort POST
// /shutdown/all, POST /shutdown (upgrade intent) fallback on
// 409/legacy/stall, bounded exit waits, and — only when graceful stop
// fails or stalls — termination of the prior daemon PID after
// re-verifying the exact OS process instance (pid + start token +
// image path + sha256 image hash bound to the proof), the recorded
// endpoint identity, and the minor floor. The owner proof is bound to
// the captured OS instance (listener pid + image hash) before any
// destructive step; when fresh health becomes unavailable during a
// stall, termination may still proceed only on positive capture plus
// a fresh same-instance OS reproof (probe + listener), the endpoint
// record still unchanged (compared inside the Daemon), and the floor
// still below the cutover — never on a bare pid. Any failed
// verification fails safe: nothing is killed. Exit after a kill is
// verified positively against the OS (same-handle wait on Windows,
// ESRCH / verified start mismatch on POSIX), never inferred from a
// stale endpoint record. Step logs carry closed-set tokens only —
// never a pid, token, cookie, endpoint, or error text. Holder
// termination after the daemon exits is the Go flagged launch's job
// (--cutover-stop-holders).
const fs = require('node:fs');
const path = require('node:path');
const { execFile } = require('node:child_process');
const { normalizeCutoverOwnerProof } = require('./remote-lock-rescue.cjs');
const { hashFile } = require('./daemon-publish.cjs');
const { isFailureCategory } = require('./full-stop-diagnostics.cjs');

// Real daemon image names. Desktop stages the Go binary as `ws-mcp`
// (`ws-mcp.exe` on Windows; `go build ./cmd/ws-mcp` produces the same
// names on POSIX/Windows), and the published Windows winner runs from
// the canonical `ws-mcp-dashboard.exe` (daemon-publish.cjs
// selectWindowsBinary). The hash equality against the authenticated
// owner proof remains the binding that makes an instance killable;
// this set only names the daemon's own images so a canonical Windows
// winner is not excluded by its basename.
const DAEMON_IMAGE_BASENAMES = new Set([
  'ws-mcp', 'ws-mcp.exe', 'ws-mcp-dashboard', 'ws-mcp-dashboard.exe',
]);
const DEFAULT_EXIT_WAIT_MS = 20 * 1000;
const PROBE_TIMEOUT_MS = 10 * 1000;
// The terminate-mode PowerShell script waits up to this long inside
// WaitForSingleObject on the verified handle. The exec budget for a
// Windows invocation must cover that wait PLUS PowerShell startup,
// Add-Type compilation and the image hash — a flat 10s exec timeout
// would kill the script mid-wait and lose its verdict on a cold host.
const WINDOWS_TERMINATE_WAIT_MS = 10 * 1000;
const WINDOWS_EXEC_TIMEOUT_MS = 20 * 1000;
const WINDOWS_TERMINATE_EXEC_TIMEOUT_MS =
  WINDOWS_EXEC_TIMEOUT_MS + WINDOWS_TERMINATE_WAIT_MS;
const CONTENT_HASH = /^[0-9a-f]{64}$/;
const FAILURE_KINDS = new Set([
  'incomplete', 'unsupported', 'unauthorized', 'already-stopping',
  'unknown', 'error', 'stopped', 'changed', 'not-connected',
]);

const isPid = value => Number.isSafeInteger(value) && value > 1 && value <= 0xffffffff;

function ownValue(object, key) {
  try {
    return object !== null && (typeof object === 'object' || typeof object === 'function') &&
      Object.prototype.hasOwnProperty.call(object, key) ? object[key] : undefined;
  } catch { return undefined; }
}

function imageBasename(imagePath) {
  if (typeof imagePath !== 'string' || !imagePath) return '';
  const parts = imagePath.split(/[\\/]+/).filter(Boolean);
  return (parts[parts.length - 1] || '').toLowerCase();
}

// One verified process-instance snapshot: { pid, startToken, imagePath,
// imageHash }. The image must be the daemon binary itself (role binding
// by image name; the hash bind to the authenticated owner proof happens
// in snapshotMatches/the caller). Anything unprovable normalizes to null.
function normalizeSnapshot(raw) {
  try {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
    const pid = ownValue(raw, 'pid');
    const startToken = ownValue(raw, 'startToken');
    const imagePath = ownValue(raw, 'imagePath');
    const imageHash = ownValue(raw, 'imageHash');
    if (!isPid(pid)) return null;
    if (typeof startToken !== 'string' || !startToken || startToken.length > 256) return null;
    if (typeof imagePath !== 'string' || !imagePath || imagePath.length > 4096) return null;
    if (!DAEMON_IMAGE_BASENAMES.has(imageBasename(imagePath))) return null;
    if (typeof imageHash !== 'string' || !CONTENT_HASH.test(imageHash)) return null;
    return Object.freeze({ pid, startToken, imagePath, imageHash });
  } catch { return null; }
}

// The exact-instance check a termination requires: same pid, same OS
// start token (a reused pid for a new process fails here), same image
// path, and the same image hash.
function snapshotMatches(captured, current) {
  const a = normalizeSnapshot(captured);
  const b = normalizeSnapshot(current);
  return !!a && !!b && a.pid === b.pid && a.startToken === b.startToken &&
    a.imagePath === b.imagePath && a.imageHash === b.imageHash;
}

// `ps -o lstart=` for one pid prints exactly one line (the opaque start
// token; its locale rendering is never parsed, only compared).
function parsePsStartToken(stdout) {
  if (typeof stdout !== 'string') return null;
  const line = stdout.split(/\r?\n/).map(text => text.trim()).find(Boolean);
  return line || null;
}

// `lsof -p <pid> -a -d txt -Fn` prints one n<path> line per mapped file;
// the daemon's executable is the mapped file named like the daemon binary.
function parseLsofTxt(stdout) {
  if (typeof stdout !== 'string') return null;
  for (const line of stdout.split(/\r?\n/)) {
    if (!line.startsWith('n')) continue;
    const candidate = line.slice(1);
    if (DAEMON_IMAGE_BASENAMES.has(imageBasename(candidate))) return candidate;
  }
  return null;
}

// The Windows probe/terminate script prints one JSON line (see
// WINDOWS_SCRIPT): shape-checked here, never executed as code.
function parseWindowsProbeJson(stdout) {
  if (typeof stdout !== 'string') return null;
  const lines = stdout.split(/\r?\n/).map(text => text.trim()).filter(Boolean);
  if (!lines.length) return null;
  let value;
  try { value = JSON.parse(lines[lines.length - 1]); } catch { return null; }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return value;
}

// Trimmed non-empty lines of numbers (a pid per line) -> distinct
// values in first-seen order; null when any line is not a safe pid
// (unprovable output is ambiguous, never first-row-wins).
function parseWindowsListenerPids(stdout) {
  if (typeof stdout !== 'string') return null;
  const pids = [];
  for (const line of stdout.split(/\r?\n/)) {
    const text = line.trim();
    if (!text) continue;
    const value = Number(text);
    if (!Number.isSafeInteger(value) || value <= 0) return null;
    if (!pids.includes(value)) pids.push(value);
  }
  return pids;
}

// Single-owner projection: exactly one distinct owning pid across ALL
// listeners on the port (the same pid on several sockets is still
// unambiguous); zero or several distinct owners prove nothing.
function soleListenerPid(pids) {
  return Array.isArray(pids) && pids.length === 1 ? pids[0] : null;
}

// Scan helper for lsof: collects every distinct pid owning a listener
// on exactly the expected port. `ambiguous` marks a matching listener
// whose owning pid could not be read (fail closed, no fallback).
function scanLsofListenerPids(stdout, expectedPort) {
  const pids = [];
  let matched = false;
  let ambiguous = false;
  let pid = null;
  for (const line of stdout.split(/\r?\n/)) {
    if (line.startsWith('p')) {
      const value = Number(line.slice(1));
      pid = Number.isSafeInteger(value) && value > 0 ? value : null;
    } else if (line.startsWith('n')) {
      const name = line.slice(1).trim();
      const match = /:(\d+)(?:\s|\(|$)/.exec(name) || /:(\d+)$/.exec(name);
      if (match && Number(match[1]) === expectedPort) {
        matched = true;
        if (pid === null) ambiguous = true;
        else if (!pids.includes(pid)) pids.push(pid);
      }
    }
  }
  return { matched, ambiguous, pids };
}

// `lsof -nP -iTCP:<port> -sTCP:LISTEN -F pn` prints p<pid> / n<addr:port>
// pairs. The listener pid for exactly the expected port is the OS
// ownership proof /health alone cannot give (health is
// unauthenticated): a health answer naming a pid that does not own
// the recorded listening socket is never a killable proof. Only a
// single distinct owning pid across all matching listeners counts —
// never the first matching row.
function parseLsofListenerPid(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanLsofListenerPids(stdout, expectedPort);
  return !scan.ambiguous ? soleListenerPid(scan.pids) : null;
}

function parseLsofListenerPids(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanLsofListenerPids(stdout, expectedPort);
  return scan.ambiguous ? null : scan.pids;
}

// Scan helper for `ss -tlnp`: collects every distinct pid= on lines
// listening on exactly the expected port. A matching line without a
// readable pid is ambiguous (unprovable), never skipped.
function scanSsListenerPids(stdout, expectedPort) {
  const pids = [];
  let matched = false;
  let ambiguous = false;
  const portPattern = new RegExp(`:${expectedPort}(?:\\s|$)`);
  for (const line of stdout.split(/\r?\n/)) {
    if (!portPattern.test(line)) continue;
    matched = true;
    const matches = [...line.matchAll(/pid=(\d+)/g)];
    if (!matches.length) { ambiguous = true; continue; }
    for (const match of matches) {
      const pid = Number(match[1]);
      if (!Number.isSafeInteger(pid) || pid <= 0) ambiguous = true;
      else if (!pids.includes(pid)) pids.push(pid);
    }
  }
  return { matched, ambiguous, pids };
}

// Linux fallback: `ss -tlnp` prints the owning pid as pid=<n> on the
// listening line for the port. Same single-owner rule as lsof:
// several distinct owners (or an unreadable one) prove nothing.
function parseSsListenerPid(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanSsListenerPids(stdout, expectedPort);
  return !scan.ambiguous ? soleListenerPid(scan.pids) : null;
}

function parseSsListenerPids(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanSsListenerPids(stdout, expectedPort);
  return scan.ambiguous ? null : scan.pids;
}

const isPort = value => Number.isInteger(value) && value >= 1 && value <= 65535;

// Windows listener ownership: the owning pid of EVERY listening
// socket on the recorded port (validated integer interpolation only).
// No first-row selection: the JS side requires exactly one distinct
// owner across all rows before anything is trusted.
function windowsListenerScript(port) {
  return `$c = Get-NetTCPConnection -LocalPort ${port} -State Listen -ErrorAction Stop; if ($c) { @($c) | ForEach-Object { $_.OwningProcess } }`;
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

  // The pid actually owning the listening socket on `port`, or null
  // when unprovable or when several distinct pids own listeners on
  // the port (no first-row-wins). This is the OS listener-ownership
  // half of the owner binding: /health is unauthenticated, so the
  // proof pid must also own the recorded port.
  async function listenerPid(port) {
    if (!isPort(port)) return null;
    if (isWindows) {
      const stdout = await run('powershell.exe', [
        '-NoProfile', '-NonInteractive', '-WindowStyle', 'Hidden', '-Command', windowsListenerScript(port),
      ], { timeout: WINDOWS_EXEC_TIMEOUT_MS });
      if (stdout === null) return null;
      return soleListenerPid(parseWindowsListenerPids(stdout));
    }
    const lsofStdout = await run('lsof', ['-nP', `-iTCP:${port}`, '-sTCP:LISTEN', '-F', 'pn']);
    if (lsofStdout !== null) {
      const scan = scanLsofListenerPids(lsofStdout, port);
      if (scan.pids.length) return !scan.ambiguous ? soleListenerPid(scan.pids) : null;
      if (scan.matched) return null;
    }
    return parseSsListenerPid(await run('ss', ['-tlnp']), port);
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

  return { probe, terminate, exitStatus, listenerPid, ownPid };
}

// The normalized dead-owner proof for a verified prior-minor daemon.
// The proof comes only from the daemon's own method (`Daemon.
// cutoverOwnerProof`, on the prototype: it re-discovers through
// authenticated health so version/hash are fresh, never the
// construction-time fields) — there is no stale-field fallback, and
// a daemon without that method proves nothing. /health is
// unauthenticated, so the captured proof additionally requires
// actual OS listener ownership: the pid owning the listening socket
// on the recorded port must be the proof pid, checked through the
// process tools at capture time. The bearer token never leaves the
// Daemon methods. A tools object without listenerPid proves nothing
// (fail closed); callers that pass no tools get the real OS tools.
async function captureCutoverOwnerProof(daemon, tools = null) {
  try {
    if (!daemon || (typeof daemon !== 'object' && typeof daemon !== 'function')) return null;
    if (typeof daemon.cutoverOwnerProof !== 'function') return null;
    const proof = normalizeCutoverOwnerProof(await daemon.cutoverOwnerProof());
    if (!proof) return null;
    const processTools = tools || createCutoverProcessTools({});
    if (typeof processTools.listenerPid !== 'function') return null;
    const endpoint = daemon.endpoint;
    const port = endpoint && typeof endpoint === 'object' ? endpoint.port : undefined;
    const listener = await processTools.listenerPid(port);
    return listener === proof.pid ? proof : null;
  } catch { return null; }
}

function safeKind(value) {
  return typeof value === 'string' && FAILURE_KINDS.has(value) ? value : 'unknown';
}

function safeCategoryOf(error) {
  try {
    const category = error && (typeof error === 'object' || typeof error === 'function')
      ? error.failureCategory : undefined;
    return isFailureCategory(category) ? category : null;
  } catch { return null; }
}

function failureOutcome(kind, base = {}) {
  const outcome = { kind: safeKind(kind), exited: false, successor: null };
  const category = safeCategoryOf(base);
  if (category) outcome.failureCategory = category;
  if (outcome.kind === 'incomplete') {
    const remaining = ownValue(base, 'remaining');
    if (Number.isSafeInteger(remaining) && remaining >= 0) outcome.remaining = remaining;
    const items = ownValue(base, 'remainingItems');
    if (Array.isArray(items)) outcome.remainingItems = items;
  }
  return outcome;
}

function stoppedOutcome(proof) {
  const outcome = { kind: 'stopped', exited: true, successor: null, message: null };
  if (proof) outcome.cutoverOwnerProof = { ...proof };
  return outcome;
}

// The direct-stop sequence. `verifyOwner()` (floor + endpoint identity
// recheck owned by the caller, through fresh health) returns the
// still-verified daemon or null and runs before every destructive
// step after the first; `daemon.fullStop()` re-verifies its own
// identity before sending, as the first step's recheck. When fresh
// health is unavailable after a graceful stall, `reproveOwner()`
// (floor still below the cutover + endpoint record unchanged,
// compared privately inside the Daemon) plus a fresh same-instance
// OS reproof (probe + listener) may still authorize the verified
// termination — and is rechecked before any escalation retry.
// Never throws: every failure is a closed-set outcome the caller
// turns into one fixed dialog message.
async function stopPriorDaemonDirect({
  daemon,
  callerVersion = null,
  verifyOwner = null,
  reproveOwner = null,
  captureProof = captureCutoverOwnerProof,
  logOutcome = null,
  tools = null,
  log = () => {},
  waitStoppedMs = DEFAULT_EXIT_WAIT_MS,
} = {}) {
  const step = (name, result) => {
    try { log(`cutover direct stop step=${name} result=${result}`); } catch {}
  };
  const processTools = tools || createCutoverProcessTools({});
  const ownPid = Number.isSafeInteger(processTools.ownPid) ? processTools.ownPid : process.pid;
  const waitExited = async target => {
    try { return !!target && typeof target.waitStopped === 'function' &&
      (await target.waitStopped(waitStoppedMs)) === true; } catch { return false; }
  };
  const reverify = async () => {
    if (typeof verifyOwner === 'function') {
      try { return (await verifyOwner()) || null; } catch { return null; }
    }
    return daemon || null;
  };

  try {
    if (!daemon || typeof daemon.fullStop !== 'function') {
      step('owner', 'unavailable');
      return failureOutcome('changed');
    }

    // 1. Authenticated proof + OS instance snapshot, before anything
    // destructive. The proof comes from the daemon's own fresh-health
    // method (with OS listener ownership checked at capture); the
    // snapshot binds the pid to its start token and image hash so a
    // later termination can never hit a reused pid. A snapshot whose
    // image hash is not the proof hash (or whose pid differs) was
    // never the health-named instance: the proof is discarded whole,
    // before any destructive step.
    let proof = null;
    try { proof = captureProof ? await captureProof(daemon, processTools) : null; }
    catch { proof = null; }
    let normalizedProof = normalizeCutoverOwnerProof(proof);
    step('proof', normalizedProof ? 'captured' : 'unavailable');
    let capturedSnapshot = null;
    if (normalizedProof) {
      try { capturedSnapshot = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { capturedSnapshot = null; }
    }
    if (normalizedProof && capturedSnapshot &&
        (capturedSnapshot.pid !== normalizedProof.pid ||
         capturedSnapshot.imageHash !== normalizedProof.content_hash)) {
      step('process-snapshot', 'mismatch');
      normalizedProof = null;
      capturedSnapshot = null;
    } else {
      step('process-snapshot', capturedSnapshot ? 'captured' : 'unavailable');
    }

    const fail = (kind, base) => failureOutcome(kind, base);
    // Exit is verified first by the daemon's own endpoint-based wait;
    // a stale endpoint record left by a killed process can keep that
    // wait reporting alive forever, so direct cutover additionally
    // accepts positive OS death of the captured instance only
    // (tools.exitStatus: same-handle wait on Windows, ESRCH / verified
    // start mismatch on POSIX). No failed probe counts as death.
    const finishIfExited = async () => {
      // An endpoint record replaced by someone else makes the
      // endpoint-based wait report "gone". While a captured OS
      // instance is being tracked, that shortcut alone is not
      // trusted — a hijacked/replaced record over a still-living
      // captured process would otherwise read as exited — so the
      // positive OS death check below must prove it. The replacement
      // check runs again AFTER the (potentially long) endpoint wait:
      // a record replaced during the wait must not retroactively
      // validate that wait while the captured instance still lives.
      // Without a captured instance (no proof/snapshot) or an
      // exitStatus seam, the daemon's own wait keeps its original
      // semantics (a successor replacing the record after a verified
      // stop is the caller's revalidation to handle).
      const replacedNow = () => {
        try {
          return typeof daemon.endpointReplaced === 'function' &&
            daemon.endpointReplaced() === true;
        } catch { return false; }
      };
      const replacedBefore = replacedNow();
      const osTracked = !!normalizedProof && !!capturedSnapshot &&
        typeof processTools.exitStatus === 'function';
      const endpointGone = await waitExited(daemon);
      if (endpointGone) {
        const replaced = replacedBefore || replacedNow();
        if (!replaced || !osTracked) {
          step('exit-wait', 'exited');
          return stoppedOutcome(normalizedProof);
        }
      }
      if (normalizedProof && capturedSnapshot &&
          typeof processTools.exitStatus === 'function') {
        let status = null;
        try { status = await processTools.exitStatus(capturedSnapshot); } catch { status = null; }
        if (status && ownValue(status, 'gone') === true) {
          step('process-exit', 'gone');
          step('exit-wait', 'exited');
          return stoppedOutcome(normalizedProof);
        }
      }
      return null;
    };

    // 2. Best-effort graceful full stop.
    let failureKind = 'unknown';
    let failureBase = {};
    let allOutcome = null;
    try { allOutcome = await daemon.fullStop(); } catch (error) {
      allOutcome = { kind: 'error', failureCategory: safeCategoryOf(error) };
    }
    if (!allOutcome || typeof allOutcome !== 'object' || Array.isArray(allOutcome)) {
      allOutcome = { kind: 'unknown' };
    }
    if (ownValue(allOutcome, 'kind') === 'stopped') {
      step('shutdown-all', 'stopped');
      const done = await finishIfExited();
      if (done) return done;
      step('exit-wait', 'stalled');
      failureKind = 'stopped';
    } else {
      failureKind = safeKind(ownValue(allOutcome, 'kind'));
      failureBase = allOutcome;
      step('shutdown-all', failureKind);
      // Preserve the sanitized 409 evidence (projected remaining
      // items only) exactly once before the fallback replaces the
      // outcome, mirroring the Full Quit log contract.
      if (failureKind === 'incomplete' && typeof logOutcome === 'function') {
        try { logOutcome(allOutcome); } catch {}
      }
    }

    // 3. Upgrade-intent shutdown fallback (409 / legacy / stall),
    // after re-verifying the owner identity. When fresh health is
    // unavailable (the stall this fallback exists for), no
    // authenticated request can be sent — skip it (never invent a
    // duplicate destructive request) and let the termination gate
    // reprove the captured instance, when the caller supplies
    // reproveOwner; without a reproof path this still fails closed.
    const stillVerified = await reverify();
    if (!stillVerified) {
      const done = await finishIfExited();
      if (done) return done;
      if (typeof reproveOwner !== 'function') {
        step('owner-recheck', 'changed');
        return fail(failureKind, failureBase);
      }
      step('owner-recheck', 'unproven');
    } else {
      let upgradeAccepted = false;
      try {
        if (typeof stillVerified.shutdown !== 'function') throw new Error('unavailable');
        await stillVerified.shutdown({ callerVersion, intent: 'upgrade' });
        upgradeAccepted = true;
        step('shutdown-upgrade', 'accepted');
      } catch {
        step('shutdown-upgrade', 'refused');
      }
      if (upgradeAccepted) {
        const done = await finishIfExited();
        if (done) return done;
        step('exit-wait', 'stalled');
      }
    }

    // 4. Verified prior-PID termination fallback. Requires the proof,
    // the snapshot captured before any destructive step, and either a
    // still-valid fresh-health owner binding for the same pid, or —
    // when fresh health is unavailable after the stall — the reproof
    // path: positive capture + caller reproof (floor + unchanged
    // endpoint record) + a fresh probe matching the captured instance
    // exactly (start token + image hash = proof) + the recorded port
    // still owned by the proof pid at the OS listener. An endpoint
    // owner change, a wrong-role or non-daemon listener, pid reuse,
    // or a floor change refuses termination outright. The same
    // reproof runs again before any escalation retry.
    if (!normalizedProof || !capturedSnapshot || normalizedProof.pid === ownPid) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    const expectedPort = daemon.endpoint && typeof daemon.endpoint === 'object'
      ? daemon.endpoint.port : undefined;
    const freshInstance = async () => {
      let current = null;
      try { current = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { current = null; }
      if (!snapshotMatches(capturedSnapshot, current) ||
          !current || current.imageHash !== normalizedProof.content_hash) return null;
      if (typeof processTools.listenerPid !== 'function') return null;
      let listener = null;
      try { listener = await processTools.listenerPid(expectedPort); } catch { listener = null; }
      return listener === normalizedProof.pid ? current : null;
    };
    // Owner authorization for a termination signal: a fresh-health
    // binding for the proof pid when health answers, and — whenever
    // the caller supplies it — the reproof (floor still below the
    // cutover + private endpoint record unchanged). This runs before
    // the OS rechecks AND again immediately before the signal: the
    // probe/listener queries inside freshInstance can be slow
    // (PowerShell startup, image hashing), and a floor commit or
    // endpoint change landing during them must refuse the kill.
    const authorizeOwner = async () => {
      const bound = await reverify();
      if (bound) {
        const boundPid = ownValue(bound, 'endpoint')
          ? ownValue(ownValue(bound, 'endpoint'), 'pid') : undefined;
        if (boundPid !== normalizedProof.pid) return false;
      } else if (typeof reproveOwner !== 'function') {
        return false;
      }
      if (typeof reproveOwner === 'function') {
        let reproved = false;
        try { reproved = (await reproveOwner()) === true; } catch { reproved = false; }
        step('owner-reproof', reproved ? 'verified' : 'refused');
        if (!reproved) return false;
      }
      return true;
    };
    if (!(await authorizeOwner())) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    let current = await freshInstance();
    if (!current) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    if (!(await authorizeOwner())) {
      step('process-verify', 'changed');
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    step('process-verify', 'verified');
    for (const force of [false, true]) {
      let result = null;
      try { result = await processTools.terminate(current, { force }); } catch { result = null; }
      const issued = result === true || (!!result && ownValue(result, 'ok') === true);
      const gone = !!result && ownValue(result, 'gone') === true;
      const exited = !!result && ownValue(result, 'exited') === true;
      step('process-terminate', issued ? 'issued' : gone ? 'gone' : 'failed');
      if (exited) {
        // The Windows same-handle wait already proved this exit.
        step('exit-wait', 'exited');
        return stoppedOutcome(normalizedProof);
      }
      const done = await finishIfExited();
      if (done) return done;
      if (!issued && !gone) break;
      if (force) break;
      // Escalation reproof: floor + endpoint (caller), fresh instance
      // and listener ownership (OS) must all still bind the captured
      // instance before the forced retry may be issued — including a
      // final authorization after the slow fresh-instance recheck,
      // immediately before the forced signal.
      if (!(await authorizeOwner())) {
        step('process-verify', 'changed');
        break;
      }
      const again = await freshInstance();
      if (!again) {
        step('process-verify', 'changed');
        break;
      }
      if (!(await authorizeOwner())) {
        step('process-verify', 'changed');
        break;
      }
      current = again;
    }
    return fail(failureKind, failureBase);
  } catch {
    return failureOutcome('unknown');
  }
}

module.exports = {
  DAEMON_IMAGE_BASENAMES, DEFAULT_EXIT_WAIT_MS, WINDOWS_SCRIPT, windowsListenerScript,
  WINDOWS_TERMINATE_WAIT_MS, WINDOWS_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
  normalizeSnapshot, snapshotMatches,
  parsePsStartToken, parseLsofTxt, parseWindowsProbeJson, parseWindowsListenerPids,
  parseLsofListenerPid, parseLsofListenerPids, parseSsListenerPid, parseSsListenerPids,
  createCutoverProcessTools, captureCutoverOwnerProof, stopPriorDaemonDirect,
};
