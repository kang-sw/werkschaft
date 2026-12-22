'use strict';
// Package-local translations: callers inject a locale tag or a lazy app.getLocale
// reader so pre-connection dialogs need no background service or filesystem I/O.
const messages = { en: {}, ko: {} };

function resolveLocale(input = 'en') {
  let tag = input;
  try { if (typeof tag === 'function') tag = tag(); } catch { tag = 'en'; }
  return typeof tag === 'string' && /^ko(?:$|[-_])/i.test(tag.trim()) ? 'ko' : 'en';
}

function translate(locale, key, values = {}) {
  const text = messages[resolveLocale(locale)][key] ?? messages.en[key];
  if (typeof text !== 'string') throw new Error(`Unknown Desktop translation: ${key}`);
  return text.replace(/\{([A-Za-z0-9_]+)\}/g, (placeholder, name) =>
    Object.prototype.hasOwnProperty.call(values, name) ? String(values[name]) : placeholder);
}

module.exports = { resolveLocale, translate, messages };
