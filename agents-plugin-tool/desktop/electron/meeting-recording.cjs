'use strict';
const { isPlainObject, onlyKeys, jsonBytes } = require('./bridge-util.cjs');

const MEETING_RECORDING_TTL = 120_000;

// One lease per capture; tokens are also bound to their webContents owner.
// Only transitions repaint native chrome; heartbeats perform no file I/O.
function createMeetingRecording({ setRecording = () => {}, timers } = {}) {
  const schedule = timers?.setTimeout || setTimeout;
  const cancel = timers?.clearTimeout || clearTimeout;
  const leases = new Map();
  const owners = new Map();
  let nextToken = 0;
  let disposed = false;
  function remove(token) {
    const lease = leases.get(token);
    if (!lease) return;
    cancel(lease.timer);
    leases.delete(token);
    if (!leases.size) setRecording(false);
    if (![...leases.values()].some(item => item.sender === lease.sender)) {
      const cleanup = owners.get(lease.sender);
      owners.delete(lease.sender);
      cleanup?.();
    }
  }
  function forget(sender) {
    for (const [token, lease] of leases) if (lease.sender === sender) remove(token);
  }
  function renew(token, lease) {
    if (lease.timer !== undefined) cancel(lease.timer);
    lease.timer = schedule(() => remove(token), MEETING_RECORDING_TTL);
    lease.timer?.unref?.();
  }
  function handle(sender, payload) {
    if (disposed || !isPlainObject(payload) || !onlyKeys(payload, ['op', 'token']) || jsonBytes(payload) > 256)
      return { ok: false, error: 'bad_request' };
    if (payload.op === 'start') {
      const token = ++nextToken;
      const lease = { sender };
      leases.set(token, lease);
      if (!owners.has(sender)) {
        const gone = () => forget(sender);
        const navigate = (_event, _url, inPlace, mainFrame) => {
          if (mainFrame && !inPlace) gone();
        };
        sender.on('destroyed', gone);
        sender.on('render-process-gone', gone);
        sender.on('did-start-navigation', navigate);
        owners.set(sender, () => {
          sender.removeListener('destroyed', gone);
          sender.removeListener('render-process-gone', gone);
          sender.removeListener('did-start-navigation', navigate);
        });
      }
      renew(token, lease);
      if (leases.size === 1) setRecording(true);
      return { ok: true, token };
    }
    if (!['heartbeat', 'stop'].includes(payload.op) || !Number.isSafeInteger(payload.token) || payload.token <= 0)
      return { ok: false, error: 'bad_request' };
    const lease = leases.get(payload.token);
    if (!lease || lease.sender !== sender) return { ok: false, error: 'stale_token' };
    if (payload.op === 'stop') remove(payload.token);
    else renew(payload.token, lease);
    return { ok: true, token: payload.token };
  }
  return {
    handle,
    dispose() {
      disposed = true;
      for (const token of leases.keys()) remove(token);
    },
  };
}

// An in-memory red dot works at tray and Windows overlay sizes.
function recordingImage(nativeImage) {
  if (!nativeImage?.createFromBitmap) return null;
  const pixels = Buffer.alloc(16 * 16 * 4);
  for (let y = 0; y < 16; y++) for (let x = 0; x < 16; x++) {
    if ((x - 7.5) ** 2 + (y - 7.5) ** 2 > 49) continue;
    const offset = (y * 16 + x) * 4;
    pixels[offset] = 80; pixels[offset + 1] = 80; pixels[offset + 2] = 230; pixels[offset + 3] = 255;
  }
  return nativeImage.createFromBitmap(pixels, { width: 16, height: 16 });
}

module.exports = { createMeetingRecording, recordingImage, MEETING_RECORDING_TTL };
