'use strict';
// Shared fakes for the daemon/runtime tests: an auto-advancing fake clock, a
// fake dashboard "world" (endpoint files + fetch + daemon-start/runtime-fetch
// children), and staged runtime-update packages built from the bundled fixture.
// Not a test file itself (no tests are declared here).
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const { EventEmitter } = require('node:events');
const { PassThrough } = require('node:stream');
const { sha } = require('../scripts/daemon-fixture.cjs');

const PLATFORM = process.platform === 'win32' ? 'win32' : 'darwin';
const BINARY = PLATFORM === 'win32' ? 'ws-mcp.exe' : 'ws-mcp';
const HOPS = 24;

function tmp(t, prefix) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// In-flight fakeChild behave calls. Every autoClock in this process holds
// timer firing while any is pending: behave may do real libuv I/O
// (fs.promises, archive reads) that outlasts any fixed number of immediates,
// and a fake deadline armed at spawn must not fire before the child it guards
// could answer. Once behave settles, the clock's fresh full countdown covers
// the in-memory output phase up to close; a killed child's behave stops
// holding the clock at close. node --test runs each file in its own process,
// so this registry is per test file. A behave callback must never await a
// fake-clock timer (that would deadlock); it may await real I/O or gates the
// test resolves itself.
const inflight = new Set();
let idle = null, settledEpoch = 0;

// Registers one unit of child work; the returned release is idempotent.
function trackWork() {
  const token = {};
  inflight.add(token);
  return () => {
    if (!inflight.delete(token)) return;
    settledEpoch++;
    if (inflight.size || !idle) return;
    const waiter = idle;
    idle = null;
    waiter.resolve();
  };
}

// Null when no child work is pending, otherwise a promise for when none is.
function workSettled() {
  if (!inflight.size) return null;
  if (!idle) {
    let resolve;
    const promise = new Promise(r => { resolve = r; });
    idle = { promise, resolve };
  }
  return idle.promise;
}

// Timers fire in due order once the event loop has gone quiet for a while
// (HOPS immediates) and no fakeChild work is pending, advancing `now` to their
// due time. Nothing really waits. Arming a timer restarts the full countdown:
// each chain carries the generation it was started under and a stale chain
// stops, so a partially elapsed chain never fires a newly armed timer. A chain
// during which child work settled also counts again from HOPS.
function autoClock(start = Date.UTC(2026, 10, 29)) {
  let now = start, seq = 0, generation = 0;
  const queue = new Map();
  const schedule = () => hop(++generation, HOPS, settledEpoch);
  const cancel = () => { generation++; };
  const hop = (gen, left, epoch) => setImmediate(() => {
    if (gen !== generation) return;
    if (left > 0) return hop(gen, left - 1, epoch);
    const pending = workSettled();
    // Wait for child work, then let the loop go quiet for a full countdown.
    if (pending) return void pending.then(() => { if (gen === generation) schedule(); });
    if (epoch !== settledEpoch) return schedule();
    let next = null;
    for (const item of queue.values()) if (!next || item.at < next.at || (item.at === next.at && item.id < next.id)) next = item;
    if (!next) return;
    queue.delete(next.id);
    now = Math.max(now, next.at);
    next.fn();
    if (gen === generation && queue.size) schedule();
  });
  return {
    now: () => now,
    advance: ms => { now += ms; },
    timers: {
      setTimeout(fn, ms) { const id = ++seq; queue.set(id, { id, at: now + Math.max(0, ms || 0), fn, ms }); schedule(); return id; },
      clearTimeout(id) { if (queue.delete(id) && !queue.size) cancel(); },
    },
  };
}

// Timers that only fire when the test says so.
function manualClock(start = Date.UTC(2026, 10, 29)) {
  let now = start, seq = 0;
  const queue = new Map();
  return {
    now: () => now,
    queue,
    pending: () => [...queue.values()].sort((a, b) => a.at - b.at),
    timers: {
      setTimeout(fn, ms) { const id = ++seq; queue.set(id, { id, at: now + ms, fn, ms }); return id; },
      clearTimeout(id) { queue.delete(id); },
    },
    // Fires the earliest timer, advancing the clock to it.
    async fireNext() {
      const next = [...queue.values()].sort((a, b) => a.at - b.at || a.id - b.id)[0];
      if (!next) return null;
      queue.delete(next.id);
      now = next.at;
      await next.fn();
      return next;
    },
  };
}

// A child process stand-in. `behave(ctx)` runs on the next turn (after stdin
// was written) and returns { code, stdout, stderr }. A pending behave holds
// every autoClock until it settles or the child closes. A rejection from
// behave (or the output phase) is dropped once the child was killed or
// closed; while the child is alive it still surfaces as an unhandled
// rejection.
function fakeChild(binary, args, options, behave, pid) {
  const release = trackWork();
  const child = new EventEmitter();
  child.pid = pid;
  const stdio = options.stdio || [];
  child.stdout = stdio[1] === 'ignore' ? null : new PassThrough();
  child.stderr = stdio[2] === 'ignore' ? null : new PassThrough();
  let input = null, closed = false;
  child.stdin = stdio[0] === 'pipe' ? { on() {}, end(data) { input = data === undefined ? '' : String(data); } } : null;
  const close = (code, signal = null) => {
    if (closed) return;
    closed = true;
    release();
    child.emit('exit', code, signal);
    child.emit('close', code, signal);
  };
  child.killed = false;
  child.kill = () => { child.killed = true; setImmediate(() => close(null, 'SIGTERM')); return true; };
  setImmediate(async () => {
    try {
      let out;
      try {
        out = (await behave({ binary, args, env: options.env, cwd: options.cwd, input, child })) || {};
      } finally {
        release();
      }
      if (out.hang) return;
      const streams = [];
      for (const [stream, text] of [[child.stdout, out.stdout], [child.stderr, out.stderr]]) {
        if (!stream) continue;
        streams.push(new Promise(resolve => stream.once('end', resolve)));
        if (text) stream.write(text);
        stream.end();
      }
      await Promise.all(streams);
      setImmediate(() => close(out.code === undefined ? 0 : out.code));
    } catch (error) {
      // An orphaned behave of a killed child may fail after test teardown
      // removed its files; nobody is listening for that child any more.
      if (child.killed || closed) return;
      throw error;
    }
  });
  return child;
}

const json = (status, body) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

// The dashboard singleton under one cache root, as the shell sees it.
class World {
  constructor(t) {
    this.base = tmp(t, 'werkschaft-world-');
    this.home = path.join(this.base, 'home');
    this.cache = path.join(this.base, 'cache');
    this.dashboard = path.join(this.cache, 'dashboard');
    fs.mkdirSync(this.home, { recursive: true });
    fs.mkdirSync(this.dashboard, { recursive: true });
    this.daemon = null;
    this.nextPid = 4100;
    this.starts = [];
    this.fetches = [];
    this.requests = [];
    this.onStart = ctx => this.startPackage(ctx);
    this.onFetch = () => ({ code: 1, stderr: 'no fetch configured' });
    this.shutdown = null;
    this.fetch = this.fetch.bind(this);
    this.spawn = this.spawn.bind(this);
  }

  // Makes a daemon the recorded and answering singleton.
  run({ version, binarySha256 = null, healthVersion, service = 'ws-dashboard' }) {
    const pid = ++this.nextPid;
    const daemon = { pid, port: 41000 + (pid % 1000), version, binarySha256, healthVersion, service,
      token: crypto.randomBytes(32).toString('hex'), started_at: `2026-11-29T00:00:${String(pid % 60).padStart(2, '0')}Z` };
    fs.writeFileSync(path.join(this.dashboard, 'endpoint.json'), JSON.stringify({ port: daemon.port, pid, token: daemon.token }));
    if (binarySha256) fs.writeFileSync(path.join(this.dashboard, 'last-running-executable.json'), JSON.stringify({ binary_sha256: binarySha256 }));
    this.daemon = daemon;
    return daemon;
  }

  stop() {
    fs.rmSync(path.join(this.dashboard, 'endpoint.json'), { force: true });
    this.daemon = null;
  }

  // The default starter: the package's own daemon takes over the singleton.
  startPackage(ctx, overrides = {}) {
    const metadata = JSON.parse(fs.readFileSync(path.join(ctx.env.WS_MCP_RUNTIME_DIR, `${BINARY}.metadata.json`), 'utf8'));
    this.run({ version: metadata.version, binarySha256: metadata.binary_sha256, ...overrides });
    return { code: 0 };
  }

  async fetch(url, options = {}) {
    const target = new URL(url);
    const daemon = this.daemon;
    this.requests.push({ path: target.pathname, method: options.method || 'GET' });
    if (!daemon || Number(target.port) !== daemon.port) throw new TypeError('fetch failed');
    const auth = (options.headers || {}).Authorization;
    const body = options.body ? JSON.parse(options.body) : null;
    switch (target.pathname) {
      case '/health':
        return json(200, { service: daemon.service, pid: daemon.pid, port: daemon.port,
          version: daemon.healthVersion === undefined ? daemon.version : daemon.healthVersion, started_at: daemon.started_at });
      case '/auth/cookie':
        if (auth !== `Bearer ${daemon.token}`) return json(401, { error: 'unauthorized' });
        return json(200, { name: 'ws_session', value: `cookie-${daemon.pid}`, maxAge: 3600 });
      case '/auth/link':
        if (auth !== `Bearer ${daemon.token}`) return json(401, { error: 'unauthorized' });
      {
        const link = new URL(body.path, `http://127.0.0.1:${daemon.port}`);
        link.searchParams.set('login', 'once');
        return json(200, { url: link.href });
      }
      case '/holders': return json(200, { holders: [{ id: 'a' }, { id: 'b' }] });
      case '/s/host0/fs/drag-redeem':
        if (auth !== `Bearer ${daemon.token}` || body.ticket !== 'good') return json(403, { error: 'refused' });
        return json(200, { paths: ['/tmp/dragged.txt'] });
      case '/shutdown/all': {
        const answer = this.shutdown ? this.shutdown(daemon) : { status: 202, body: { shutting_down: true, remaining: [] }, stop: true };
        if (answer.stop) this.stop();
        return json(answer.status, answer.body);
      }
      default: return json(404, { error: 'not found' });
    }
  }

  spawn(binary, args, options) {
    const pid = ++this.nextPid;
    return fakeChild(binary, args, options, async (ctx) => {
      if (args[0] === 'daemon-start') {
        this.starts.push({ binary, args, env: ctx.env, input: ctx.input });
        return this.onStart(ctx);
      }
      if (args[0] === 'runtime') {
        this.fetches.push({ binary, args, env: ctx.env });
        return this.onFetch(ctx);
      }
      return { code: 127, stderr: 'unknown command' };
    }, pid);
  }
}

// A runtime update staged as `ws-mcp runtime fetch` leaves it: the bundled
// fixture package re-versioned (distinct binary bytes) plus its marker.
function stageRuntime(runtimeUpdates, bundledRoot, version, { minShellApi = 1, protocol = '2025-03-26', markerProtocol, dirName, marker = true, binaryText } = {}) {
  const archive = sha(`archive ${version} ${binaryText || ''}`);
  const name = dirName || `${version}-${archive.slice(0, 16)}`;
  const dir = path.join(runtimeUpdates, name);
  fs.mkdirSync(runtimeUpdates, { recursive: true });
  fs.cpSync(bundledRoot, dir, { recursive: true });
  const core = version.replace(/[-+].*$/, '');
  const binary = path.join(dir, BINARY);
  fs.writeFileSync(binary, binaryText || `fixture bytes for ${version}`);
  const metadataFile = `${binary}.metadata.json`;
  const metadata = JSON.parse(fs.readFileSync(metadataFile, 'utf8'));
  Object.assign(metadata, { version, binary_sha256: sha(fs.readFileSync(binary)), mcp_protocol: protocol });
  fs.writeFileSync(metadataFile, JSON.stringify(metadata));
  const contractFile = path.join(dir, 'runtime.json');
  const contract = JSON.parse(fs.readFileSync(contractFile, 'utf8'));
  Object.assign(contract, { plugin_version: core, mcp_protocol: protocol });
  fs.writeFileSync(contractFile, JSON.stringify(contract));
  if (marker) {
    fs.writeFileSync(path.join(dir, 'runtime-update.json'), JSON.stringify({
      schema_version: 1, version, channel: 'stable', archive_sha256: archive, min_shell_api: minShellApi,
      mcp_protocol: markerProtocol || protocol, platform: `${PLATFORM}-arm64`, fetched_at: '2026-11-29T00:00:00Z',
    }));
  }
  return { dir, name, version, binarySha256: metadata.binary_sha256, archive };
}

module.exports = { PLATFORM, BINARY, HOPS, tmp, autoClock, manualClock, fakeChild, World, stageRuntime, json };
