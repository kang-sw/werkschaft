'use strict';
// The page history a browser card keeps while its view is retired
// (browser-cards.cjs), so a reopened card returns to its page, scroll position
// and form input. Main-process memory only: `pageState` can hold what the user
// typed, so it is never written, logged or sent to the dashboard.
//
// Restoring makes the engine load entries that no `loadURL` guard saw, so every
// entry passes browser-guard.cjs again before it is handed back.

const guard = require('./browser-guard.cjs');

/** The most entries kept per card, around the active one. */
const MAX_ENTRIES = 50;
/** The page state kept per card, in characters (the engine encodes it as base64). */
const MAX_PAGE_STATE = 1024 * 1024;
const MAX_TITLE = 200;

function originOf(pin) {
  try {
    return new URL(pin).origin;
  } catch (e) {
    return null;
  }
}

/** The entries the guard allows, under the URL it judged; null when the active one is refused. */
function admit(entries, index, pin) {
  const kept = [];
  let active = -1;
  entries.forEach((entry, i) => {
    const { url } = guard.parse(entry.url, pin);
    if (!url) return;
    if (i === index) active = kept.length;
    kept.push({ ...entry, url: url.href });
  });
  return active < 0 ? null : { entries: kept, index: active };
}

/**
 * Copies the history of `wc`, or null when there is none to keep. Page state is
 * kept for the entries nearest the active one, as far as `MAX_PAGE_STATE` goes.
 */
function readHistory(wc, pin) {
  let all;
  let at;
  try {
    all = wc.navigationHistory.getAllEntries();
    at = wc.navigationHistory.getActiveIndex();
  } catch (e) {
    return null;
  }
  if (!Array.isArray(all) || !Number.isInteger(at) || !all[at]) return null;
  const start = Math.max(0, Math.min(at - MAX_ENTRIES / 2, all.length - MAX_ENTRIES));
  const near = all.slice(start, start + MAX_ENTRIES).map((entry) => ({
    url: entry?.url,
    title: guard.clip(entry?.title, MAX_TITLE),
    pageState: entry?.pageState,
  }));
  const kept = admit(near, at - start, pin);
  if (!kept) return null;
  let room = MAX_PAGE_STATE;
  const nearest = kept.entries
    .map((entry, i) => ({ entry, distance: Math.abs(i - kept.index) }))
    .sort((a, b) => a.distance - b.distance);
  for (const { entry } of nearest) {
    const size = typeof entry.pageState === 'string' ? entry.pageState.length : Infinity;
    if (size <= room) room -= size;
    else delete entry.pageState;
  }
  return { ...kept, origin: originOf(pin) };
}

/**
 * What `navigationHistory.restore` may be given for a card reopened at `href`,
 * or null to load `href` instead: another page was asked for, or the active
 * entry is no longer allowed. The frames inside a `pageState` cannot be judged
 * here; they passed the guard under the dashboard address they were read with,
 * so a history from another address is not used.
 */
function restorable(history, href, pin) {
  if (!history || history.origin !== originOf(pin)) return null;
  const kept = admit(history.entries, history.index, pin);
  return kept && kept.entries[kept.index].url === href ? kept : null;
}

module.exports = { MAX_ENTRIES, MAX_PAGE_STATE, readHistory, restorable };
