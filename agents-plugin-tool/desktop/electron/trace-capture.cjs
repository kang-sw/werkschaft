'use strict';

const fs = require('node:fs');
const path = require('node:path');

// Tracing is process-wide, even when more than one shell controller exists.
let owner = null;
const PRIVATE_ROOT = '.werkschaft-perfetto';
const PRIVATE_PREFIX = 'capture-';
const OUTPUT = 'capture.pftrace';
const MAX_BYTES = 96 * 1024 * 1024;
const CATEGORIES = ['toplevel', 'blink', 'renderer.scheduler', 'cc', 'gpu', 'viz', 'benchmark'];

function createTraceCapture({ contentTracing, app, clipboard, reservations, onStatus, log } = {}) {
  let snapshot = { phase: 'idle', revision: 0 };
  let disposed = false;
  let session = null;
  const token = {};
  const status = () => ({ ...snapshot });
  const say = (message) => {
    try { if (typeof log === 'function') log(message); } catch {}
  };

  function update(phase, extra = {}) {
    if (snapshot.phase === phase && snapshot.outcome === extra.outcome && snapshot.fileName === extra.fileName) return;
    snapshot = { phase, revision: snapshot.revision + 1, ...extra };
    try { if (typeof onStatus === 'function') onStatus(status()); } catch {
      say('Could not deliver trace capture status');
    }
  }

  // Type 5 blob: Chromium writes directly to disk; JS never loads the trace.
  // Never recurse or follow links, including when recovering a previous exit.
  function cleanupSync(dir) {
    if (!dir) return;
    try {
      const parent = fs.lstatSync(root);
      const info = fs.lstatSync(dir);
      if (!parent.isDirectory() || parent.isSymbolicLink() || !info.isDirectory() || info.isSymbolicLink()) return;
      const output = path.join(dir, OUTPUT);
      try {
        const info = fs.lstatSync(output);
        if (info.isFile() && !info.isSymbolicLink()) fs.unlinkSync(output);
      } catch (error) { if (error.code !== 'ENOENT') throw error; }
      fs.rmdirSync(dir); // Unknown contents are deliberately left alone.
    } catch (error) {
      if (error.code !== 'ENOENT') say('Could not remove private trace capture output');
    }
  }

  async function cleanupAbandoned(root) {
    let entries;
    try {
      const info = await fs.promises.lstat(root);
      if (!info.isDirectory() || info.isSymbolicLink()) return;
      entries = await fs.promises.readdir(root, { withFileTypes: true });
    } catch { return; }
    for (const entry of entries) {
      const match = /^capture-([1-9][0-9]*)-[A-Za-z0-9]{6}$/.exec(entry.name);
      if (!match || !entry.isDirectory() || entry.isSymbolicLink()) continue;
      const pid = Number(match[1]);
      if (!Number.isSafeInteger(pid) || pid === process.pid) continue;
      try { process.kill(pid, 0); continue; } catch (error) {
        if (error.code !== 'ESRCH') continue; // Permission denied does not mean dead.
      }
      const dir = path.join(root, entry.name);
      try {
        const info = await fs.promises.lstat(dir);
        if (!info.isDirectory() || info.isSymbolicLink()) continue;
        const output = path.join(dir, OUTPUT);
        try {
          const file = await fs.promises.lstat(output);
          if (file.isFile() && !file.isSymbolicLink()) await fs.promises.unlink(output);
        } catch (error) { if (error.code !== 'ENOENT') throw error; }
        await fs.promises.rmdir(dir);
      } catch { say('Could not remove abandoned private trace capture output'); }
    }
  }

  let folder;
  try { folder = app.getPath('downloads'); } catch {}
  // One metadata-only recovery scan; no capture or recurring file polling.
  const root = folder ? path.join(folder, PRIVATE_ROOT) : null;
  const recovered = root ? cleanupAbandoned(root) : Promise.resolve();

  const live = (capture) => !disposed && session === capture;
  function release(capture) {
    cleanupSync(capture.dir);
    if (session === capture) {
      if ((capture.stopped || !capture.started) && owner === token) owner = null;
      session = null;
    }
  }

  function stop(capture) {
    if (!capture.stopPromise) {
      // Install the promise before calling Electron, including synchronous throws.
      capture.stopPromise = Promise.resolve().then(() => contentTracing.stopRecording(capture.output))
        .then(() => { capture.stopped = true; });
    }
    return capture.stopPromise;
  }

  async function discard(capture) {
    if (capture.started) {
      try { await stop(capture); } catch { say('Could not stop trace capture'); }
    }
    release(capture);
  }

  async function start(capture) {
    try {
      await recovered;
      if (!live(capture)) return status();
      if (!folder) throw new Error('Downloads unavailable');
      try { await fs.promises.mkdir(root, { mode: 0o700 }); } catch (error) {
        if (error.code !== 'EEXIST') throw error;
      }
      const rootInfo = await fs.promises.lstat(root);
      if (!rootInfo.isDirectory() || rootInfo.isSymbolicLink()) throw new Error('Invalid staging directory');
      if (!live(capture)) return status();
      capture.dir = await fs.promises.mkdtemp(path.join(root, PRIVATE_PREFIX + process.pid + '-'));
      capture.output = path.join(capture.dir, OUTPUT);
      if (!live(capture)) return status();
      // Chromium TraceConfig parses record_mode, despite Electron's d.ts spelling.
      await contentTracing.startRecording({
        record_mode: 'record-continuously',
        trace_buffer_size_in_kb: 65536,
        included_categories: [...CATEGORIES],
        excluded_categories: ['*'],
      });
      capture.started = true;
      if (live(capture)) update('recording');
    } catch {
      await discard(capture);
      if (!disposed) update('idle', { outcome: 'failed' });
      say('Could not start trace capture');
    } finally {
      capture.startPending = false;
      if (!live(capture) && session === capture) await discard(capture);
    }
    return status();
  }

  function exists(candidate) {
    try { fs.lstatSync(candidate); return true; } catch (error) {
      return error.code !== 'ENOENT';
    }
  }

  function publish(capture, checked) {
    // No await, notification or status callback between the final cancellation
    // check, exclusive publication and clipboard write. Quit cannot interleave.
    if (!live(capture)) return null;
    const dir = fs.lstatSync(capture.dir);
    const file = fs.lstatSync(capture.output);
    if (!dir.isDirectory() || dir.isSymbolicLink() || !file.isFile() ||
        file.isSymbolicLink() || file.size !== checked.size || file.size <= 0 || file.size > MAX_BYTES ||
        file.ino !== checked.ino || file.dev !== checked.dev) throw new Error('Invalid trace output');
    const key = {};
    const name = 'werkschaft-trace-' + new Date().toISOString().replace(/[:.]/g, '-') + '.pftrace';
    let target;
    try {
      for (let attempt = 0; attempt <= 100; attempt++) {
        target = reservations.begin(key, folder, name, exists);
        if (!target) throw new Error('No free trace filename');
        try {
          fs.linkSync(capture.output, target); // Same volume, atomic, never overwrite.
          break;
        } catch (error) {
          reservations.finish(key);
          if (error.code !== 'EEXIST' || attempt === 100) throw error;
          target = null;
        }
      }
      const fileName = path.basename(target);
      try {
        clipboard.writeText(target);
        return { outcome: 'saved', fileName };
      } catch {
        return { outcome: 'copy-failed', fileName };
      }
    } finally { reservations.finish(key); }
  }

  async function save(capture) {
    try {
      await stop(capture);
      if (!live(capture)) return status();
      const checked = await fs.promises.lstat(capture.output);
      if (!live(capture)) return status();
      if (!checked.isFile() || checked.isSymbolicLink() || checked.size <= 0 || checked.size > MAX_BYTES) {
        throw new Error('Invalid trace output');
      }
      const result = publish(capture, checked);
      release(capture);
      if (!disposed && result) update('idle', result);
    } catch {
      if (!capture.stopped && live(capture)) {
        // A rejected stop leaves tracing ownership uncertain. Keep the native
        // recording indicator and let the next manual toggle retry the stop.
        capture.stopPromise = null;
        update('recording', { outcome: 'failed' });
      } else {
        release(capture);
        if (!disposed) update('idle', { outcome: 'failed' });
      }
      say('Could not save trace capture');
    } finally {
      if (disposed) release(capture);
    }
    return status();
  }

  return {
    status,
    toggle() {
      if (disposed || snapshot.phase === 'starting' || snapshot.phase === 'stopping') {
        return Promise.resolve(status());
      }
      if (snapshot.phase === 'recording') {
        const capture = session;
        update('stopping');
        return save(capture);
      }
      if (owner) return Promise.resolve(status());
      owner = token;
      const capture = { startPending: true, started: false, stopped: false };
      session = capture;
      update('starting');
      return start(capture);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      const capture = session;
      if (capture) {
        // Start must settle before stop; save already owns a pending stop.
        if (!capture.startPending) void discard(capture);
        // Best effort synchronous cleanup for quitNow(); next launch recovers
        // files still open in Chromium. Late promises only discard, never publish.
        cleanupSync(capture.dir);
      }
      update('idle');
    },
  };
}

module.exports = { createTraceCapture };
