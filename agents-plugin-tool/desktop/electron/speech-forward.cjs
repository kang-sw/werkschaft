'use strict';
// speech.rs request parsing: the dashboard's native dictation commands. The
// page asks `{ op, locale? }`; the shell forwards a well-formed request to the
// injected speech backend (the napi addon wrapper, out of scope here) and
// answers its result. `speech` absent => { ok: false, error: 'speech_unavailable' }.

const { jsonBytes, isPlainObject, onlyKeys, logger } = require('./bridge-util.cjs');

const MAX_MESSAGE = 512;
const LOCALE_MAX = 35;
const OPS = Object.freeze(['status', 'start', 'stop', 'cancel']);

// speech.rs `locale`: trimmed, at most LOCALE_MAX of [A-Za-z0-9_-], '_' read
// as '-'. '' (or absent) => '' meaning "the system default"; malformed => null.
function sanitizeLocale(raw) {
  if (raw === undefined || raw === null) return '';
  if (typeof raw !== 'string') return null;
  const text = raw.trim();
  if (!text) return '';
  if (text.length > LOCALE_MAX || !/^[A-Za-z0-9_-]+$/.test(text)) return null;
  return text.replace(/_/g, '-');
}

// `{ op, locale? }` (or a bare op string) => { op, locale } | null.
function parseSpeechCommand(payload) {
  if (typeof payload === 'string') payload = { op: payload };
  if (!isPlainObject(payload) || !onlyKeys(payload, ['op', 'locale']) || jsonBytes(payload) > MAX_MESSAGE) return null;
  if (!OPS.includes(payload.op)) return null;
  const locale = sanitizeLocale(payload.locale);
  if (locale === null) return null;
  return { op: payload.op, locale };
}

function createSpeechForwarder({ speech, log } = {}) {
  const say = logger(log);
  async function handle(payload) {
    const command = parseSpeechCommand(payload);
    if (!command) return { ok: false, error: 'bad_request' };
    if (!speech) return { ok: false, error: 'speech_unavailable' };
    const fn = speech[command.op];
    if (typeof fn !== 'function') return { ok: false, error: 'speech_unavailable' };
    try {
      // The speech-loader facade answers a boolean (the command was handed to
      // the addon); results arrive as events on SPEECH_EVENT.
      const accepted = command.op === 'status' || command.op === 'start'
        ? (command.locale ? await fn.call(speech, command.locale) : await fn.call(speech))
        : await fn.call(speech);
      return accepted === false ? { ok: false, error: 'speech_failed' } : { ok: true };
    } catch (error) {
      say('Speech ' + command.op + ' failed: ' + (error && error.message ? error.message : String(error)));
      return { ok: false, error: 'speech_failed' };
    }
  }
  // Main-side teardown (minimize, tray hide, navigation): the facade cancels
  // and emits hidden{reason}; a bare backend is cancelled.
  function teardown(reason) {
    if (!speech) return;
    try {
      if (typeof speech.teardown === 'function') speech.teardown(String(reason || 'teardown'));
      else if (typeof speech.cancel === 'function') speech.cancel();
    } catch {}
  }
  return { handle, teardown };
}

module.exports = { MAX_MESSAGE, LOCALE_MAX, OPS, sanitizeLocale, parseSpeechCommand, createSpeechForwarder };
