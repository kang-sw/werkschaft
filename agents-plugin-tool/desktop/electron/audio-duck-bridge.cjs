'use strict';
// Main-process ownership of the output-duck lease. The native facade owns
// saved device state; only a matching renderer token may renew or restore it.
const { isPlainObject, onlyKeys, jsonBytes, logger } = require('./bridge-util.cjs');

const AUDIO_DUCK_MAX = 256;
const AUDIO_DUCK_TTL = 15_000;
const AUDIO_DUCK_CEILING = 300_000;
const validToken = (token) => Number.isInteger(token) && token > 0;

function parseAudioDuck(payload) {
  if (!isPlainObject(payload) || !onlyKeys(payload, ['op', 'percent', 'token']) || jsonBytes(payload) > AUDIO_DUCK_MAX) return null;
  if (payload.percent !== undefined && !Number.isFinite(payload.percent)) return null;
  if (payload.token !== undefined && !validToken(payload.token)) return null;
  switch (payload.op) {
    case 'duck':
      return Number.isFinite(payload.percent) ? { op: 'duck', percent: Math.max(0, Math.min(100, Math.round(payload.percent))) } : null;
    case 'heartbeat':
    case 'restore':
      return validToken(payload.token) ? { op: payload.op, token: payload.token } : null;
    default:
      return null;
  }
}

function createAudioDuckBridge({ audioDuck, timers, log } = {}) {
  const schedule = timers?.setTimeout || setTimeout;
  const cancel = timers?.clearTimeout || clearTimeout;
  const say = logger(log);
  let activeToken = null;
  let ttl = null;
  let ceiling = null;
  let disposed = false;

  function clearTimers() {
    if (ttl !== null) cancel(ttl);
    if (ceiling !== null) cancel(ceiling);
    ttl = ceiling = null;
  }

  function forceRestore(reason) {
    clearTimers();
    activeToken = null;
    try { if (audioDuck) audioDuck.restore(); }
    catch (error) { say(`Audio restore (${reason}) failed: ${error.message || error}`); }
  }

  function resetTTL() {
    if (ttl !== null) cancel(ttl);
    ttl = schedule(() => forceRestore('watchdog-ttl'), AUDIO_DUCK_TTL);
    ttl?.unref?.();
  }

  function handle(payload) {
    const command = parseAudioDuck(payload);
    if (!command) return { ok: false, error: 'bad_request' };
    if (!audioDuck || disposed) return { ok: false, error: 'audio_duck_unavailable' };
    if (command.op === 'duck') {
      let token;
      try { token = audioDuck.duck(command.percent); }
      catch { return { ok: false, error: 'audio_duck_failed' }; }
      if (!validToken(token)) return { ok: true, token: null };
      activeToken = token;
      resetTTL();
      // Nested ducks transfer ownership but retain this session's deadline.
      if (ceiling === null) {
        ceiling = schedule(() => forceRestore('watchdog-ceiling'), AUDIO_DUCK_CEILING);
        ceiling?.unref?.();
      }
      return { ok: true, token };
    }
    if (activeToken === null || command.token !== activeToken) return { ok: false, error: 'stale_token' };
    if (command.op === 'heartbeat') {
      resetTTL();
      return { ok: true, token: activeToken };
    }
    clearTimers();
    activeToken = null;
    try { audioDuck.restore(command.token); } catch {}
    return { ok: true, restored: true };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    forceRestore('dispose');
  }

  return { handle, forceRestore, dispose };
}

module.exports = { AUDIO_DUCK_MAX, AUDIO_DUCK_TTL, AUDIO_DUCK_CEILING, parseAudioDuck, createAudioDuckBridge };
