'use strict';
// Background `ws-mcp runtime fetch --json`: 10 min after start, then every
// 6 h +-10%. Timers and randomness are injected. A fetch only stages a runtime
// update on disk; it never restarts the daemon.
const { tailCollector, SCRUBBED_ENV } = require('./daemon-launch.cjs');

const INITIAL_DELAY_MS = 10 * 60 * 1000;
const INTERVAL_MS = 6 * 60 * 60 * 1000;
const JITTER = 0.1;
const FETCH_TIMEOUT_MS = 15 * 60 * 1000;
const STATUSES = new Set(['installed', 'present', 'up-to-date', 'incompatible', 'quarantined', 'error']);

// 6 h scaled by a uniform factor in [0.9, 1.1).
function nextDelay(random = Math.random) {
  const factor = 1 - JITTER + 2 * JITTER * Math.min(Math.max(random(), 0), 1);
  return Math.round(INTERVAL_MS * factor);
}

function channelFrom(setting, env = process.env) {
  const value = String((typeof setting === 'function' ? setting() : setting) || env.WERKSCHAFT_RUNTIME_CHANNEL || 'stable').toLowerCase();
  return value === 'canary' ? 'canary' : 'stable';
}

function fetchArgs({ channel, into, shellApi, currentVersion, mcpProtocol }) {
  const args = ['runtime', 'fetch', '--json', '--channel', channel, '--into', into, '--shell-api', String(shellApi)];
  if (currentVersion) args.push('--current-version', currentVersion);
  if (mcpProtocol) args.push('--mcp-protocol', mcpProtocol);
  return args;
}

// The single JSON object line `--json` prints (the last parseable line wins
// if a stray log line precedes it).
function parseResult(stdout) {
  const lines = String(stdout).split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  for (let index = lines.length - 1; index >= 0; index--) {
    let value;
    try { value = JSON.parse(lines[index]); } catch { continue; }
    if (value && typeof value === 'object' && STATUSES.has(value.status)) return value;
  }
  return null;
}

// Runs one fetch. Resolves { result, exitCode, stderr } (result null on an
// unreadable answer); never rejects.
function runFetch({ spawn, binary, args, cwd, env = process.env, platform = process.platform, timers, timeoutMs = FETCH_TIMEOUT_MS }) {
  return new Promise((resolve) => {
    const childEnv = { ...env };
    for (const key of Object.keys(childEnv)) {
      if (SCRUBBED_ENV.includes(platform === 'win32' ? key.toUpperCase() : key)) delete childEnv[key];
    }
    let child;
    try { child = spawn(binary, args, { cwd, env: childEnv, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true }); } catch (error) {
      resolve({ result: null, exitCode: null, stderr: String(error.message) });
      return;
    }
    if (!child || child.pid === undefined || child.pid === null) {
      if (child && typeof child.once === 'function') child.once('error', () => {});
      resolve({ result: null, exitCode: null, stderr: 'spawn failed' });
      return;
    }
    const out = [], err = tailCollector(4096);
    let size = 0;
    child.stdout?.on('data', chunk => { if (size < 1 << 20) { out.push(Buffer.from(chunk)); size += chunk.length; } });
    child.stderr?.on('data', chunk => err.push(chunk));
    child.on('error', () => {});
    const timer = timers.setTimeout(() => { try { child.kill(); } catch {} }, timeoutMs);
    child.once('close', (code) => {
      timers.clearTimeout(timer);
      resolve({ result: parseResult(Buffer.concat(out).toString('utf8')), exitCode: typeof code === 'number' ? code : null, stderr: err.value().toString('utf8') });
    });
  });
}

// The scheduler: `task()` is awaited; overlapping runs are skipped.
class FetchScheduler {
  constructor({ timers, random = Math.random, task, log = () => {} }) {
    this.timers = timers;
    this.random = random;
    this.task = task;
    this.log = log;
    this.timer = null;
    this.running = false;
    this.active = false;
    this.delays = []; // the delays scheduled, for diagnostics and tests
  }
  start() {
    if (this.active) return;
    this.active = true;
    this._schedule(INITIAL_DELAY_MS);
  }
  stop() {
    this.active = false;
    if (this.timer !== null) { this.timers.clearTimeout(this.timer); this.timer = null; }
  }
  _schedule(ms) {
    if (!this.active) return;
    this.delays.push(ms);
    this.timer = this.timers.setTimeout(() => { this.timer = null; this._tick(); }, ms);
  }
  async _tick() {
    if (!this.active || this.running) return;
    this.running = true;
    try { await this.task(); } catch (error) { this.log(`Runtime update check failed: ${error && error.message}`); }
    this.running = false;
    this._schedule(nextDelay(this.random));
  }
}

module.exports = { INITIAL_DELAY_MS, INTERVAL_MS, JITTER, FETCH_TIMEOUT_MS, nextDelay, channelFrom, fetchArgs, parseResult, runFetch, FetchScheduler };
