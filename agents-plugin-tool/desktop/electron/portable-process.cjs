'use strict';
// Short Windows PowerShell runs for portable updates, and the exact identity
// check for an update helper. Commands are constants: values travel in the
// environment, so nothing has to be quoted.
const childProcess = require('node:child_process');
const path = require('node:path');

const PID_ENV = 'WERKSCHAFT_PORTABLE_PID';
const POLL_MS = 100;
const PROBE_MS = 15_000;
const KILL_MS = 5_000;
// Output normally ends with the process; do not wait for a pipe held open.
const DRAIN_MS = 1_000;
const MAX_OUTPUT = 4096;

const realClock = { now: Date.now, sleep: ms => new Promise(resolve => setTimeout(resolve, ms)) };

// The first truthy result of `check`, or null once `ms` have passed.
async function until(clock, ms, check) {
  for (const end = clock.now() + ms; ;) {
    const value = await check();
    if (value) return value;
    if (clock.now() >= end) return null;
    await clock.sleep(POLL_MS);
  }
}

const validIdentity = value => !!value && Number.isSafeInteger(value.pid) && value.pid > 0 && value.pid <= 0x7fffffff &&
  typeof value.created === 'string' && /^\d{1,19}$/.test(value.created);

// Runs one attached, piped, hidden PowerShell. `started` is false only when no
// process was created; `code` is null when it had to be stopped.
async function runPowerShell(command, { env, cwd, limitMs, spawn = childProcess.spawn, clock = realClock }) {
  const result = { started: false, code: null, stdout: '', stderr: '' };
  const program = path.win32.join(env.SystemRoot || env.SYSTEMROOT || 'C:\\Windows', 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
  const keep = name => chunk => { result[name] = (result[name] + chunk).slice(0, MAX_OUTPUT); };
  let child, closed = false, exitedAt = null;
  try {
    child = spawn(program, ['-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-Command', command],
      { cwd, env, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
  } catch (error) { return { ...result, stderr: error.message }; }
  result.started = child.pid !== undefined;
  child.on('error', error => { result.stderr ||= error.message; if (child.pid === undefined) closed = true; });
  child.once('exit', code => { result.code = code; exitedAt = clock.now(); });
  child.once('close', () => { closed = true; });
  child.stdout?.on('data', keep('stdout'));
  child.stderr?.on('data', keep('stderr'));
  await until(clock, limitMs, () => closed || (exitedAt !== null && clock.now() - exitedAt >= DRAIN_MS));
  if (!closed && exitedAt === null) {
    child.kill();
    await until(clock, KILL_MS, () => exitedAt !== null);
    result.code = null;
    result.stderr ||= 'Timed out';
  }
  return result;
}

// True only when Windows positively has no such process id.
function pidGone(pid, processKill = (id, signal) => process.kill(id, signal)) {
  try { processKill(pid, 0); return false; } catch (error) { return error?.code === 'ESRCH'; }
}

// 'gone' | 'alive' | 'unknown' for exactly the process { pid, created }. A
// reused process id counts as gone. Callers must treat 'unknown' as alive.
async function probeProcess(identity, { env = process.env, spawn, processKill, clock } = {}) {
  if (!validIdentity(identity)) return 'unknown';
  if (pidGone(identity.pid, processKill)) return 'gone';
  const { code, stdout } = await runPowerShell(
    `try { [Diagnostics.Process]::GetProcessById([int]$env:${PID_ENV}).StartTime.ToFileTimeUtc() } catch [ArgumentException] { 'gone' }`,
    { env: { ...env, [PID_ENV]: String(identity.pid) }, limitMs: PROBE_MS, spawn, clock });
  const answer = stdout.trim();
  if (code !== 0) return 'unknown';
  if (answer === 'gone') return 'gone';
  if (!/^\d+$/.test(answer)) return 'unknown';
  return answer === identity.created ? 'alive' : 'gone';
}

module.exports = { realClock, until, validIdentity, runPowerShell, pidGone, probeProcess };
