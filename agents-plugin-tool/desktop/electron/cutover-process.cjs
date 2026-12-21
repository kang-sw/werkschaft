'use strict';
// One-step direct stop of a live prior-minor (0.55.x) daemon for the
// consented 0.56 cutover: capture the authenticated-health owner proof,
// best-effort POST /shutdown/all, POST /shutdown (upgrade intent)
// fallback on 409/legacy/stall, bounded exit waits, and — only when
// graceful stop fails or stalls — termination of the prior daemon PID
// after re-verifying the exact OS process instance (pid + start token +
// image path + sha256 image hash bound to the proof) and the recorded
// endpoint identity. Any failed verification fails safe: nothing is
// killed. Step logs carry closed-set tokens only — never a pid, token,
// cookie, endpoint, or error text. Holder termination after the daemon
// exits is the Go flagged launch's job (--cutover-stop-holders).
const fs = require('node:fs');
const path = require('node:path');
const { execFile } = require('node:child_process');
const { ownerProofFromHealth, normalizeCutoverOwnerProof } = require('./remote-lock-rescue.cjs');
const { hashFile } = require('./daemon-publish.cjs');
const { isFailureCategory } = require('./full-stop-diagnostics.cjs');

const DAEMON_IMAGE_BASENAMES = new Set(['ws-mcp', 'ws-mcp.exe']);
const DEFAULT_EXIT_WAIT_MS = 20 * 1000;
const PROBE_TIMEOUT_MS = 10 * 1000;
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
  '  [DllImport("kernel32.dll")] public static extern bool TerminateProcess(IntPtr handle, UInt32 exitCode);',
  '  [DllImport("kernel32.dll")] public static extern UInt32 WaitForSingleObject(IntPtr handle, UInt32 milliseconds);',
  '  [DllImport("kernel32.dll")] public static extern bool CloseHandle(IntPtr handle);',
  '}',
  "'@",
  "$mode = $env:WS_CUTOVER_MODE",
  "$targetPid = [uint32]$env:WS_CUTOVER_PID",
  '$access = [uint32]0x1000',
  "if ($mode -eq 'terminate') { $access = [uint32](0x0001 -bor 0x1000 -bor 0x00100000) }",
  '$handle = [WsCutoverProcessNative]::OpenProcess($access, $false, $targetPid)',
  "if ($handle -eq [IntPtr]::Zero) { Write-Output '{\"found\":false}'; exit 0 }",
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
  '    if ($creation.ToString() -ne $expectedStart -or $image.ToLowerInvariant() -ne $expectedImage.ToLowerInvariant() -or $hash -ne $expectedHash) {',
  "      Write-Output '{\"found\":true,\"terminated\":false,\"mismatch\":true}'; exit 0 }",
  '    $null = [WsCutoverProcessNative]::TerminateProcess($handle, 1)',
  '    $wait = [WsCutoverProcessNative]::WaitForSingleObject($handle, 10000)',
  '    $exited = ($wait -eq 0)',
  '    Write-Output (@{ found = $true; terminated = $true; exited = $exited } | ConvertTo-Json -Compress); exit 0 }',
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
    if (!startToken) return { ok: false, gone: true };
    if (startToken !== snapshot.startToken) return { ok: false, mismatch: true };
    try {
      killImpl(snapshot.pid, force ? 'SIGKILL' : 'SIGTERM');
    } catch { return { ok: false }; }
    return { ok: true };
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
      if (value.found === false) return { ok: false, gone: true };
      if (value.mismatch === true) return { ok: false, mismatch: true };
      return { ok: value.terminated === true };
    }
    try { return await terminatePosix(snapshot, force); } catch { return { ok: false }; }
  }

  return { probe, terminate, ownPid };
}

// The normalized dead-owner proof for a verified prior-minor daemon:
// from its authenticated fresh health answer when the daemon offers
// cutoverOwnerProof(), else from the verified daemon's own recorded
// identity fields through the same ownerProofFromHealth normalization.
async function captureCutoverOwnerProof(daemon) {
  try {
    if (!daemon || typeof daemon !== 'object') return null;
    if (typeof ownValue(daemon, 'cutoverOwnerProof') === 'function') {
      return normalizeCutoverOwnerProof(await daemon.cutoverOwnerProof());
    }
    const endpoint = ownValue(daemon, 'endpoint');
    return ownerProofFromHealth({
      pid: endpoint && ownValue(endpoint, 'pid'),
      version: ownValue(daemon, 'version'),
      contentHash: ownValue(daemon, 'contentHash'),
    });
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
// recheck owned by the caller) returns the still-verified daemon or
// null and runs before every destructive step after the first;
// `daemon.fullStop()` re-verifies its own identity before sending, as
// the first step's recheck. Never throws: every failure is a closed-set
// outcome the caller turns into one fixed dialog message.
async function stopPriorDaemonDirect({
  daemon,
  callerVersion = null,
  verifyOwner = null,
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
    // destructive. The snapshot binds the pid to its start token and
    // image hash so a later termination can never hit a reused pid.
    const proof = captureProof ? await captureProof(daemon).catch(() => null) : null;
    const normalizedProof = normalizeCutoverOwnerProof(proof);
    step('proof', normalizedProof ? 'captured' : 'unavailable');
    let capturedSnapshot = null;
    if (normalizedProof) {
      try { capturedSnapshot = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { capturedSnapshot = null; }
    }
    step('process-snapshot', capturedSnapshot ? 'captured' : 'unavailable');

    const fail = (kind, base) => failureOutcome(kind, base);
    const finishIfExited = async () => {
      if (await waitExited(daemon)) {
        step('exit-wait', 'exited');
        return stoppedOutcome(normalizedProof);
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
    // after re-verifying the owner identity.
    const stillVerified = await reverify();
    if (!stillVerified) {
      const done = await finishIfExited();
      if (done) return done;
      step('owner-recheck', 'changed');
      return fail(failureKind, failureBase);
    }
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

    // 4. Verified prior-PID termination fallback. Requires the proof,
    // the snapshot captured before any destructive step, a still-valid
    // owner binding for the same pid, and a fresh probe matching the
    // captured instance exactly (start token + image hash = proof).
    if (!normalizedProof || !capturedSnapshot || normalizedProof.pid === ownPid) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    const bound = await reverify();
    const boundPid = bound && ownValue(bound, 'endpoint')
      ? ownValue(ownValue(bound, 'endpoint'), 'pid') : undefined;
    if (!bound || boundPid !== normalizedProof.pid) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    let current = null;
    try { current = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
    catch { current = null; }
    if (!snapshotMatches(capturedSnapshot, current) ||
        !current || current.imageHash !== normalizedProof.content_hash) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    step('process-verify', 'verified');
    for (const force of [false, true]) {
      let result = null;
      try { result = await processTools.terminate(current, { force }); } catch { result = null; }
      const issued = result === true || (!!result && ownValue(result, 'ok') === true);
      const gone = !!result && ownValue(result, 'gone') === true;
      step('process-terminate', issued ? 'issued' : gone ? 'gone' : 'failed');
      const done = await finishIfExited();
      if (done) return done;
      if (!issued && !gone) break;
      if (force) break;
      let again = null;
      try { again = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { again = null; }
      if (!snapshotMatches(capturedSnapshot, again) ||
          !again || again.imageHash !== normalizedProof.content_hash) {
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
  DAEMON_IMAGE_BASENAMES, DEFAULT_EXIT_WAIT_MS, WINDOWS_SCRIPT,
  normalizeSnapshot, snapshotMatches,
  parsePsStartToken, parseLsofTxt, parseWindowsProbeJson,
  createCutoverProcessTools, captureCutoverOwnerProof, stopPriorDaemonDirect,
};
