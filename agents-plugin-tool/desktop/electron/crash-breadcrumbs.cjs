'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { isDashboardUrl } = require('./bridge-util.cjs');
const { latestDump, loss, scrubText } = require('./crash-diagnostics.cjs');

const CAP = 500;
const FATAL_INTERVAL = 10_000;
const utf8Bytes = Buffer.byteLength;

function isBreadcrumbSender(event, main, pin) {
  const frame = event.senderFrame;
  if (!main || event.sender !== main || !frame || frame.detached || frame.parent ||
      frame !== main.mainFrame || main.getURL() !== frame.url || !isDashboardUrl(frame.url, pin)) return false;
  const url = new URL(frame.url);
  return frame.origin === url.origin && !url.searchParams.has('login') && url.searchParams.get('frame') !== '1' &&
    /^(?:\/|\/s\/[a-z0-9]{1,64}|\/w\/.+|\/insights|\/settings)$/.test(url.pathname);
}

const breadcrumbKinds = new Set([
  'console.error', 'console.warn', 'resource-error', 'error', 'unhandledrejection',
  'csp', 'webgl', 'canvas', 'lifecycle', 'boot', 'intervention', 'unclean-exit',
]);
const breadcrumbLimits = { message: 2048, source: 512, session: 128, tab: 128 };
const breadcrumbFields = ['seq', 't', 'kind', ...Object.keys(breadcrumbLimits)];

// Check the flat schema before serialization. Never walk arbitrary nested
// data or let an accessor/toJSON change the batch after the byte check.
function breadcrumbRecord(value, keys) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  if (proto !== null && proto !== Object.prototype) return false;
  return Reflect.ownKeys(value).every(key => {
    const field = Object.getOwnPropertyDescriptor(value, key);
    return keys.includes(key) && field.enumerable && Object.hasOwn(field, 'value');
  });
}

function validBreadcrumbs(batch, previous) {
  if (!breadcrumbRecord(batch, ['entries', 'fatal']) || !Object.hasOwn(batch, 'entries') ||
      (Object.hasOwn(batch, 'fatal') && typeof batch.fatal !== 'boolean')) return false;
  const { entries } = batch;
  if (!Array.isArray(entries) || Object.getPrototypeOf(entries) !== Array.prototype ||
      !entries.length || entries.length > 32 ||
      Reflect.ownKeys(entries).length !== entries.length + 1) return false;
  for (let i = 0; i < entries.length; i++) {
    const entry = Object.getOwnPropertyDescriptor(entries, i)?.value;
    if (!breadcrumbRecord(entry, breadcrumbFields) ||
        !['seq', 't', 'kind', 'message'].every(key => Object.hasOwn(entry, key)) ||
        !Number.isSafeInteger(entry.seq) || entry.seq <= previous ||
        !Number.isSafeInteger(entry.t) || entry.t <= 0 || entry.t > 8_640_000_000_000_000 ||
        !breadcrumbKinds.has(entry.kind)) return false;
    for (const [key, max] of Object.entries(breadcrumbLimits)) {
      if (!Object.hasOwn(entry, key)) continue;
      const value = entry[key];
      if (typeof value !== 'string' || value.length > max || utf8Bytes(value) > max) return false;
    }
    previous = entry.seq;
  }
  return utf8Bytes(JSON.stringify(batch)) <= 65_536;
}

function cleanEntry(entry) {
  const result = { seq: entry.seq, t: entry.t, kind: entry.kind };
  for (const [key, max] of Object.entries(breadcrumbLimits)) {
    if (!Object.hasOwn(entry, key)) continue;
    const text = scrubText(entry[key]);
    result[key] = utf8Bytes(text) <= max ? text : '[redacted]';
  }
  return result;
}

function locationOf(value) {
  try {
    const url = new URL(value);
    if (url.protocol !== 'https:' && url.protocol !== 'http:') return '[local]';
    return url.origin + scrubText(url.pathname);
  } catch { return ''; }
}

// Type 5, one standalone diagnostic per incident. An exclusive create
// preserves same-millisecond crashes, including across restarts. Retention
// only needs filenames, never a read or rewrite of an older diagnostic.
async function listDiagnostics(directory) {
  await fs.promises.mkdir(directory, { recursive: true });
  const files = [];
  for (const item of await fs.promises.readdir(directory, { withFileTypes: true })) {
    const match = /^crash-breadcrumbs-(\d+)\.json$/.exec(item.name);
    if (!match || !item.isFile()) continue;
    const time = Number(match[1]);
    if (Number.isSafeInteger(time + 1)) files.push({ name: item.name, time });
  }
  return files.sort((a, b) => a.time - b.time);
}

async function save(directory, files, record) {
  const time = Math.max(record.timestamp, files.length ? files.at(-1).time + 1 : 0);
  const name = 'crash-breadcrumbs-' + time + '.json';
  await fs.promises.writeFile(path.join(directory, name), JSON.stringify(record), { flag: 'wx', mode: 0o600 });
  files.push({ name, time });
  for (const old of files.splice(0, Math.max(0, files.length - 10))) {
    try { await fs.promises.unlink(path.join(directory, old.name)); }
    catch (error) { if (error.code !== 'ENOENT') throw error; }
  }
}

// A replacement window can capture another incident while the old host is
// draining. Share the writer and filename index only until that burst ends.
const writers = new Map();
function persist(directory, record, dump, log) {
  let writer = writers.get(directory);
  if (!writer) {
    writer = { tail: Promise.resolve(), files: null };
    writers.set(directory, writer);
  }
  const completion = writer.tail.then(async () => {
    try {
      record.latestDump = await dump;
      writer.files ??= await listDiagnostics(directory);
      await save(directory, writer.files, record);
    } catch {
      writer.files = null;
      try { log('Could not save crash breadcrumbs'); } catch {}
    } finally {
      if (writer.tail === completion) writers.delete(directory);
    }
  });
  writer.tail = completion;
  return completion;
}

function createCrashBreadcrumbs({ paths, log, now = Date.now }) {
  let ring = [], head = 0, previous = 0, lastFatal = -Infinity;

  function reset() {
    ring = [];
    head = previous = 0;
  }

  function accept(batch) {
    if (!validBreadcrumbs(batch, previous)) return false;
    for (const entry of batch.entries) {
      ring[head] = cleanEntry(entry);
      head = (head + 1) % CAP;
      previous = entry.seq;
    }
    return true;
  }

  function snapshot() {
    return ring.slice(head).concat(ring.slice(0, head)).map(entry => ({ ...entry }));
  }

  function flush(details) {
    if (!['render-process-gone', 'unresponsive', 'preload-error', 'fatal'].includes(details.event)) return;
    const timestamp = now();
    if (details.event === 'fatal') {
      if (timestamp - lastFatal < FATAL_INTERVAL) return;
      lastFatal = timestamp;
    }
    try {
      const record = {
        timestamp, event: details.event, view: scrubText(details.view || 'main'), processType: 'renderer',
        id: Number.isSafeInteger(details.id) ? details.id : null,
        ...loss(details), url: locationOf(details.url), entries: snapshot(),
      };
      // Start discovery after the recovery handler returns. Only persistence
      // is ordered, so a slow older scan cannot stall a newer recovery card.
      const dump = Promise.resolve().then(() => latestDump(paths.crashDumps)).catch(() => null);
      return { dump, completion: persist(paths.logs, record, dump, log) };
    } catch {
      try { log('Could not save crash breadcrumbs'); } catch {}
    }
  }

  function whenIdle() {
    return writers.get(paths.logs)?.tail ?? Promise.resolve();
  }

  return { accept, reset, snapshot, flush, whenIdle };
}

module.exports = { createCrashBreadcrumbs, isBreadcrumbSender };
