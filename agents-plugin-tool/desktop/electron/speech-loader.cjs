'use strict';
// Loads the optional native speech-to-text addon (Stage E2, napi-rs) and
// wraps it in the facade main.cjs and native-bridges.cjs use. Without the
// addon, or when it fails to load or initialize, `loadSpeech` returns null:
// `__wsDesktopCaps.features` then omits 'speech.v1' and the preload installs
// no `werkschaftSpeech`, so the dashboard keeps its browser speech path.
//
// ## Addon interface Stage E2 must implement
//
// A Node addon (`<resources>/native/werkschaft-speech.node`, or the npm
// package `@werkschaft/speech`; WERKSCHAFT_SPEECH_ADDON overrides the path)
// exporting either these functions or `create()` returning an object with
// them. It ports desktop/src/speech.rs's Controller, SessionState and
// SpeechAccumulator plus the macOS / Windows backends, so every event below
// is already final for the page:
//
//   available(): boolean                 // optional; false => facade is null
//   start(locale?: string): void         // second start while active emits error{code:'busy'}
//   stop(): void                         // idle emits error{code:'not_recording'}
//   cancel(): void
//   status(locale?: string): void        // answers with one `ready` event
//   onEvent(cb: (detail) => void): void  // every event, from any thread (napi ThreadsafeFunction)
//   teardown(reason: string): void       // cancel + emit hidden{reason}; optional (facade emulates)
//   shutdown(): void                     // cancel without an event; release audio handles
//
// `locale` arrives sanitized (trimmed, <= 35 ASCII [A-Za-z0-9-_], '_' -> '-').
// Event `detail` objects are speech.rs SpeechEvent, serde tag "type",
// snake_case, optional fields omitted when absent:
//   { type:'ready', available:boolean, on_device:boolean, locale?:string, code?:string, reason?:string }
//   { type:'partial', text:string }        // accumulated text so far
//   { type:'final', text:string }
//   { type:'error', code:string, reason?:string }   // busy | not_recording | cancelled | …
//   { type:'hidden', reason?:string }               // navigation | tray | minimized | …
// The page receives each one as `window` CustomEvent 'ws-native-speech'
// with that object as `detail` (speech-bridge.js parity).
const nodePath = require('node:path');

const PACKAGE_NAME = '@werkschaft/speech';
const ADDON_FILE = 'werkschaft-speech.node';
const LOCALE_MAX = 35;
const EVENT_TYPES = new Set(['ready', 'partial', 'final', 'error', 'hidden']);

// speech.rs sanitize_locale: undefined when omitted or empty, the tag when
// valid, null when malformed (the command is then dropped).
function sanitizeLocale(raw) {
  if (raw == null) return undefined;
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  if (trimmed.length > LOCALE_MAX || !/^[A-Za-z0-9_-]+$/.test(trimmed)) return null;
  return trimmed.replace(/_/g, '-');
}

function candidates({ resourcesDir, env = process.env, modulePath }) {
  const list = [];
  if (modulePath) list.push(modulePath);
  if (env.WERKSCHAFT_SPEECH_ADDON) list.push(env.WERKSCHAFT_SPEECH_ADDON);
  if (resourcesDir) list.push(nodePath.join(resourcesDir, 'native', ADDON_FILE));
  list.push(PACKAGE_NAME);
  return list;
}

// Normalizes one event: unknown types and malformed fields never reach the page.
function normalizeEvent(detail) {
  if (!detail || typeof detail !== 'object' || !EVENT_TYPES.has(detail.type)) return null;
  const text = (value) => (typeof value === 'string' ? value : undefined);
  const out = { type: detail.type };
  switch (detail.type) {
    case 'ready':
      out.available = detail.available === true;
      out.on_device = detail.on_device === true;
      for (const key of ['locale', 'code', 'reason']) if (text(detail[key]) !== undefined) out[key] = detail[key];
      break;
    case 'partial':
    case 'final':
      out.text = text(detail.text) ?? '';
      break;
    case 'error':
      out.code = text(detail.code) ?? 'unavailable';
      if (text(detail.reason) !== undefined) out.reason = detail.reason;
      break;
    default:
      if (text(detail.reason) !== undefined) out.reason = detail.reason;
  }
  return out;
}

function wrap(addon, log) {
  const listeners = new Set();
  const emit = (detail) => {
    const event = normalizeEvent(detail);
    if (!event) return;
    for (const listener of [...listeners]) {
      try { listener(event); } catch (error) { log(`Speech listener failed: ${error.message || error}`); }
    }
  };
  addon.onEvent((detail) => emit(detail));
  const call = (name, ...args) => {
    try {
      addon[name](...args);
      return true;
    } catch (error) {
      log(`Speech ${name} failed: ${error.message || error}`);
      return false;
    }
  };
  const withLocale = (name, raw) => {
    const locale = sanitizeLocale(raw);
    if (locale === null) return false;
    return locale === undefined ? call(name) : call(name, locale);
  };
  return Object.freeze({
    start: (locale) => withLocale('start', locale),
    status: (locale) => withLocale('status', locale),
    stop: () => call('stop'),
    cancel: () => call('cancel'),
    onEvent(callback) {
      if (typeof callback !== 'function') return () => {};
      listeners.add(callback);
      return () => listeners.delete(callback);
    },
    teardown(reason) {
      const why = String(reason || 'teardown');
      if (typeof addon.teardown === 'function') return call('teardown', why);
      call('cancel');
      emit({ type: 'hidden', reason: why });
      return true;
    },
    shutdown() {
      if (typeof addon.shutdown === 'function') call('shutdown');
      else call('cancel');
      listeners.clear();
    },
  });
}

const REQUIRED = ['start', 'stop', 'cancel', 'status', 'onEvent'];

/**
 * loadSpeech({ resourcesDir, env, platform, modulePath, require, log }) -> facade | null
 */
function loadSpeech({ resourcesDir, env = process.env, platform = process.platform, modulePath, require: load = require, log = () => {} } = {}) {
  if (platform !== 'darwin' && platform !== 'win32') return null;
  if (env.WERKSCHAFT_DISABLE_NATIVE_SPEECH === '1') return null;
  for (const candidate of candidates({ resourcesDir, env, modulePath })) {
    let loaded;
    try {
      loaded = load(candidate);
    } catch (error) {
      if (error && error.code !== 'MODULE_NOT_FOUND') log(`Native speech addon ${candidate} failed to load: ${error.message || error}`);
      continue;
    }
    try {
      const addon = loaded && typeof loaded.create === 'function' ? loaded.create() : loaded;
      if (!addon || REQUIRED.some((name) => typeof addon[name] !== 'function')) {
        log(`Native speech addon ${candidate} lacks the expected interface`);
        continue;
      }
      if (typeof addon.available === 'function' && addon.available() !== true) {
        log('Native speech addon reports no backend on this system');
        return null;
      }
      return wrap(addon, log);
    } catch (error) {
      log(`Native speech addon ${candidate} failed to initialize: ${error.message || error}`);
    }
  }
  return null;
}

// Output ducking needs neither speech recognition support nor microphone
// permission. Inspect the addon exports directly without starting its speech
// controller (including a speech-only create()/available() probe).
function loadAudioDuck({ resourcesDir, env = process.env, platform = process.platform, modulePath, require: load = require, log = () => {} } = {}) {
  if (platform !== 'darwin' && platform !== 'win32') return null;
  for (const candidate of candidates({ resourcesDir, env, modulePath })) {
    let addon;
    try { addon = load(candidate); }
    catch (error) {
      if (error && error.code !== 'MODULE_NOT_FOUND') log(`Native audio duck addon ${candidate} failed to load: ${error.message || error}`);
      continue;
    }
    const duck = typeof addon?.audioDuck === 'function' ? addon.audioDuck : addon?.audio_duck;
    const restore = typeof addon?.audioRestore === 'function' ? addon.audioRestore : addon?.audio_restore;
    if (typeof duck !== 'function' || typeof restore !== 'function') continue;
    return Object.freeze({
      duck(percent) {
        try {
          const token = duck.call(addon, percent);
          return Number.isInteger(token) && token > 0 ? token : null;
        } catch { return null; }
      },
      restore(token) {
        try { return Boolean(restore.call(addon, token == null ? null : token)); }
        catch { return false; }
      },
      shutdown() {
        try { restore.call(addon, null); } catch {}
      },
    });
  }
  return null;
}

module.exports = { loadSpeech, loadAudioDuck, sanitizeLocale, normalizeEvent, PACKAGE_NAME, ADDON_FILE };
