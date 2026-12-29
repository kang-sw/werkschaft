'use strict';
// Main-process only: exact verified origins, never renderer-supplied URLs or
// credentials. These admissions are volatile and fail closed across pin changes.
const http = require('node:http');
const navigation = require('./navigation.cjs');
const { DASHBOARD } = require('./ipc-channels.cjs');

const TTL_MS = 180_000;
const MAX_ENTRIES = 256;
const MAX_IN_FLIGHT = 32;
const MAX_RESPONSE = 64 * 1024;

function pairOf(value) {
  if (!value || typeof value.id !== 'string' || !/^[0-9a-f]{24}$/.test(value.id) ||
      typeof value.origin !== 'string' || value.origin.length > 256 ||
      navigation.webcardOrigin(value.origin) !== value.origin) return null;
  const host = new URL(value.origin).hostname;
  if (host.endsWith('.localhost') && host !== `${value.id}.localhost`) return null;
  return { id: value.id, origin: value.origin };
}

// Node http connects directly to the fixed numeric loopback endpoint. It uses
// neither Electron's session proxy nor fetch's optional environment proxy. The
// existing Daemon.authJson still verifies endpoint/health identity and token.
function lookupRegistration(daemon, pair) {
  const endpoint = daemon.endpoint;
  const origin = `http://127.0.0.1:${endpoint.port}`;
  const directFetch = (url, options = {}) => new Promise((resolve, reject) => {
    const target = new URL(url);
    if (target.origin !== origin || target.username || target.password ||
        !['/health', '/internal/webcard/lookup'].includes(target.pathname) || target.search || target.hash) {
      reject(new Error('Webcard lookup refused'));
      return;
    }
    let timer;
    const req = http.request(target, {
      method: options.method, headers: options.headers, signal: options.signal, agent: false,
    }, response => {
      const chunks = [];
      let bytes = 0;
      response.on('data', chunk => {
        bytes += chunk.length;
        if (bytes > MAX_RESPONSE) {
          const error = new Error('Webcard response too large');
          reject(error);
          req.destroy(error);
        }
        else chunks.push(chunk);
      });
      response.on('error', reject);
      response.on('end', () => {
        clearTimeout(timer);
        const body = Buffer.concat(chunks);
        resolve({ status: response.statusCode, arrayBuffer: async () => body });
      });
    });
    req.on('error', error => { clearTimeout(timer); reject(error); });
    timer = setTimeout(() => req.destroy(new Error('Webcard lookup timed out')), 3000);
    req.end(options.body);
  });
  const connection = Object.create(daemon);
  Object.defineProperty(connection, 'io', { value: { ...daemon.io, fetch: directFetch } });
  return daemon.authJson.call(connection, '/internal/webcard/lookup', pair);
}

function installWebcardSubframes({ ipcMain, runtime, dialog, getMainWindow, getPin, isDashboardSender, isBlocked, now = Date.now }) {
  const entries = new Map(); // origin -> verified TTL and, temporarily, pending operation
  let context = null;
  let inFlight = 0;
  const clear = () => { entries.clear(); context = null; };
  runtime.on('webcard-reset', clear);

  const current = () => {
    try {
      const window = getMainWindow();
      const contents = window?.webContents;
      const frame = contents?.mainFrame;
      const pin = getPin();
      const proof = !isBlocked() && window && !window.isDestroyed() && contents && !contents.isDestroyed() &&
        frame && !frame.detached && !frame.parent && frame.origin === pin &&
        navigation.destination(frame.url, pin) === navigation.Destination.Dashboard &&
        navigation.destination(contents.getURL(), pin) === navigation.Destination.Dashboard
        ? runtime.webcardPin(pin) : null;
      if (!proof || context !== proof) { entries.clear(); context = proof; }
      return proof;
    } catch { clear(); return null; } // Electron may detach/destroy a frame mid-read.
  };
  const trusted = event => {
    try {
      const contents = getMainWindow()?.webContents;
      return isDashboardSender(event) && event.sender === contents && event.senderFrame === contents.mainFrame && !!current();
    } catch { return false; }
  };
  const sameRequest = (event, proof, frame, url) => trusted(event) && context === proof &&
    event.senderFrame === frame && frame.url === url;

  const update = async (event, value, revoke) => {
    if (!trusted(event)) return false;
    const pair = pairOf(value);
    if (!pair) return false;
    const previous = entries.get(pair.origin);
    const frame = event.senderFrame;
    const url = frame.url;
    // Cards sharing a target may admit/refresh together under the same proof.
    // Revocation always supersedes pending admissions, even for the same pair.
    if (!revoke && previous?.id === pair.id && !previous.revoke && previous.pending &&
        previous.frame === frame && previous.url === url) return previous.pending;
    const verifiedUntil = previous?.id === pair.id ? previous.verifiedUntil : 0;
    const retained = verifiedUntil > now();
    const record = { ...pair, expiresAt: 0, verifiedUntil, frame, url, revoke };
    entries.delete(pair.origin);
    if (inFlight >= MAX_IN_FLIGHT) return false;
    if (entries.size >= MAX_ENTRIES) entries.delete(entries.keys().next().value);
    entries.set(pair.origin, record);
    const proof = context;
    inFlight++;
    record.pending = (async () => {
      try {
        const active = await runtime.lookupWebcard(pair, proof);
        if (!sameRequest(event, proof, frame, url) || entries.get(pair.origin) !== record) {
          if (entries.get(pair.origin) === record) entries.delete(pair.origin);
          return false;
        }
        if (active !== true || (revoke && !retained)) {
          entries.delete(pair.origin);
          return revoke && active === false;
        }
        record.expiresAt = now() + TTL_MS;
        record.verifiedUntil = record.expiresAt;
        return !revoke;
      } catch {
        if (entries.get(pair.origin) === record) entries.delete(pair.origin);
        return false;
      } finally {
        delete record.pending;
        delete record.frame;
        delete record.url;
        delete record.revoke;
        inFlight--;
      }
    })();
    return record.pending;
  };

  ipcMain.handle(DASHBOARD.WEBCARD_ADMIT, (event, value) => update(event, value, false));
  ipcMain.handle(DASHBOARD.WEBCARD_REVOKE, (event, value) => update(event, value, true));
  ipcMain.handle(DASHBOARD.FOLDER_PICK, async (event, value) => {
    if (value !== undefined || !trusted(event)) return { canceled: true };
    const proof = context;
    const frame = event.senderFrame;
    const url = frame.url;
    try {
      const result = await dialog.showOpenDialog(getMainWindow(), { properties: ['openDirectory'] });
      if (!sameRequest(event, proof, frame, url) || result?.canceled !== false ||
          typeof result.filePaths?.[0] !== 'string' || !result.filePaths[0]) return { canceled: true };
      return { canceled: false, path: result.filePaths[0] };
    } catch { return { canceled: true }; }
  });

  return {
    clear,
    allows(url) {
      if (!current()) return false;
      const origin = navigation.webcardOrigin(url);
      const record = entries.get(origin);
      if (!record) return false;
      if (record.expiresAt <= now()) {
        // Pending is unverified, not expired: fail closed without canceling it.
        if (!record.pending) entries.delete(origin);
        return false;
      }
      return true;
    },
  };
}

module.exports = { TTL_MS, MAX_ENTRIES, MAX_IN_FLIGHT, pairOf, lookupRegistration, installWebcardSubframes };
