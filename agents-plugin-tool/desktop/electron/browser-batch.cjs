'use strict';
// Coalescing of queued browser-card requests and the pool of live cards, ports
// of the Tauri shell's desktop/src/browser/batch.rs and pool.rs.
//
// The dashboard re-places a card on every animation frame while it moves or
// the window resizes, so placement requests (setBounds, setVisible) can pile
// up. Drained in one batch, only the latest bounds and the latest visibility
// of each card are applied.
//
// A structural request of a card (navigate, history, reload, close) is a fence
// for that card, and opening one (which may evict another) or closing them all
// is one for every card: no placement moves across a fence, so a placement
// meant for one card is never applied to the next one under the same id, nor
// before the card exists. Other jobs keep their place and fence nothing.
//
// A card's surviving placement stands at the place of its latest request, as
// one adjacent pair: the bounds before a show, so the card never flashes at
// its old place, and the hide before the bounds, so a shown card is never
// moved only to be hidden.

/** The most live browser cards at once: each is a whole renderer process. */
const MAX_LIVE = 3;

const Slot = Object.freeze({
  bounds: (id) => ({ kind: 'bounds', id }),
  visible: (id, on) => ({ kind: 'visible', id, on }),
  fence: (id) => ({ kind: 'fence', id }),
  all: () => ({ kind: 'all' }),
  free: () => ({ kind: 'free' }),
});

const HOLE = Symbol('superseded');

/**
 * Drops every placement a later one of the same card supersedes, keeping the
 * order of everything else. `slot(job)` classifies a job (see `Slot`).
 */
function coalesce(jobs, slot) {
  if (jobs.length < 2) return jobs.slice();
  const out = [];
  const open = new Map();
  const take = (at) => {
    if (at < 0) return HOLE;
    const job = out[at];
    out[at] = HOLE;
    return job;
  };
  for (const job of jobs) {
    const s = slot(job);
    if (s.kind === 'fence') {
      open.delete(s.id);
      out.push(job);
      continue;
    }
    if (s.kind === 'all') {
      open.clear();
      out.push(job);
      continue;
    }
    if (s.kind !== 'bounds' && s.kind !== 'visible') {
      out.push(job);
      continue;
    }
    let pending = open.get(s.id);
    if (!pending) {
      pending = { bounds: -1, visible: -1 };
      open.set(s.id, pending);
    }
    let bounds = take(pending.bounds);
    let visible = take(pending.visible);
    if (s.kind === 'bounds') bounds = job;
    else visible = job;
    pending.bounds = -1;
    pending.visible = -1;
    const hiding = visible !== HOLE && slot(visible).on === false;
    const order = hiding ? [['visible', visible], ['bounds', bounds]] : [['bounds', bounds], ['visible', visible]];
    for (const [kind, held] of order) {
      if (held === HOLE) continue;
      pending[kind] = out.length;
      out.push(held);
    }
  }
  return out.filter((job) => job !== HOLE);
}

/**
 * The visibility to apply to a card the dashboard wants `want`, given the one
 * last applied (null before the first): null when nothing changes, so a card
 * already shown is not shown again on every new rectangle.
 */
function visibilityChange(last, want) {
  return last === want ? null : want;
}

/**
 * The live cards, least recently used first. Inserting into a full pool gives
 * up the least recently used card, which the caller closes; a build that
 * fails inserts nothing, so it costs no live page.
 */
class Pool {
  constructor(limit = MAX_LIVE) {
    this.limit = limit;
    this._entries = [];
  }

  get size() {
    return this._entries.length;
  }

  _at(id) {
    return this._entries.findIndex((entry) => entry[0] === id);
  }

  contains(id) {
    return this._at(id) >= 0;
  }

  /** The card `id` names, made the most recently used. */
  touch(id) {
    const at = this._at(id);
    if (at < 0) return undefined;
    const [entry] = this._entries.splice(at, 1);
    this._entries.push(entry);
    return entry[1];
  }

  /** The card `id` names, without changing its place. */
  peek(id) {
    const at = this._at(id);
    return at < 0 ? undefined : this._entries[at][1];
  }

  /**
   * Adds `value` as the most recently used card; returns the evicted
   * `[id, value]` pair (a replaced id, or the least recently used of a full
   * pool), or undefined.
   */
  insert(id, value) {
    const at = this._at(id);
    let evicted;
    if (at >= 0) [evicted] = this._entries.splice(at, 1);
    else if (this._entries.length >= this.limit) evicted = this._entries.shift();
    this._entries.push([id, value]);
    return evicted;
  }

  remove(id) {
    const at = this._at(id);
    if (at < 0) return undefined;
    return this._entries.splice(at, 1)[0][1];
  }

  drain() {
    const all = this._entries;
    this._entries = [];
    return all;
  }

  /** `[id, value]` pairs, in order (a copy). */
  entries() {
    return this._entries.slice();
  }

  ids() {
    return this._entries.map((entry) => entry[0]);
  }
}

module.exports = { MAX_LIVE, Slot, coalesce, visibilityChange, Pool };
