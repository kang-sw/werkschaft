'use strict';
// Page zoom of the isolated browser cards (browser-cards.cjs): the ladder, the
// keys and wheel input that walk it, and what a card keeps in memory while its
// view is retired. Separate from the shell's own zoom (zoom.cjs), which scales
// the dashboard and never a card's page.

const { PAGE_ZOOM } = require('./browser-msg.cjs');

const DEFAULT_ZOOM = 100;
/** One notch may arrive both as mouse input and as `zoom-changed`, in ms. */
const WHEEL_DEDUPE = 250;
/** Precise wheel deltas (a touchpad) that make one notch. */
const PRECISE_NOTCH = 100;
/** The most retired cards remembered at once. */
const MAX_RETIRED = 16;

/** Chromium's zoom level for a percentage: each level is 20 % larger. */
function zoomLevel(percent) {
  return Math.log(percent / 100) / Math.log(1.2);
}

/** The ladder step after `percent` ('in', 'out' or 'reset'), clamped at both ends. */
function stepZoom(percent, step) {
  if (step === 'reset') return DEFAULT_ZOOM;
  if (step === 'in') return PAGE_ZOOM.find((p) => p > percent) || PAGE_ZOOM[PAGE_ZOOM.length - 1];
  if (step === 'out') return PAGE_ZOOM.findLast((p) => p < percent) || PAGE_ZOOM[0];
  return percent;
}

/** The platform's command modifier alone (Cmd on macOS, else Ctrl). */
function commandOnly(platform, control, meta) {
  return platform === 'darwin' ? !!meta && !control : !!control && !meta;
}

/** Whether a key types `char`; its position only counts when an input method hides the character. */
function typed(input, char, code) {
  const key = typeof input.key === 'string' ? input.key.toLowerCase() : '';
  return /^[\x20-\x7e]$/.test(key) ? key === char : input.code === code;
}

/**
 * The zoom step a `before-input-event` key asks for, or null. The typed
 * character decides; the key's position only counts when an input method hides
 * the character. A held key repeats.
 */
function keyStep(input, platform) {
  if (!input || input.type !== 'keyDown' || input.alt) return null;
  if (!commandOnly(platform, input.control, input.meta)) return null;
  const key = typeof input.key === 'string' ? input.key : '';
  if (key === '=' || key === '+') return 'in';
  if (key === '-') return 'out';
  if (key === '0') return 'reset';
  if (/^[\x20-\x7e]$/.test(key)) return null;
  if (input.code === 'Equal') return 'in';
  if (input.shift) return null;
  if (input.code === 'Minus') return 'out';
  if (input.code === 'Digit0') return 'reset';
  return null;
}

/**
 * One card's Ctrl/Cmd+wheel input. An engine may report a notch through
 * `before-mouse-event`, through `zoom-changed`, or through both: whichever
 * stepped last keeps stepping, and the other is ignored for `WHEEL_DEDUPE`.
 */
class WheelZoom {
  constructor(platform, now) {
    this._platform = platform;
    this._now = now;
    this._source = null;
    this._at = 0;
    this._rest = 0;
  }

  /**
   * Judges one `before-mouse-event`: null when it is not a zoom wheel (or has
   * no direction to read), else `{ step }`, where step is null for part of a
   * notch or a duplicate. The caller cancels every non-null answer.
   */
  mouse(input) {
    if (!input || input.type !== 'mouseWheel') return null;
    const held = new Set(Array.isArray(input.modifiers) ? input.modifiers.map((m) => String(m).toLowerCase()) : []);
    const control = held.has('control') || held.has('ctrl');
    const meta = held.has('meta') || held.has('command') || held.has('cmd');
    if (held.has('alt') || held.has('shift') || !commandOnly(this._platform, control, meta)) return null;
    const notches = this._notches(input);
    if (!notches) return null;
    if (Math.sign(notches) !== Math.sign(this._rest)) this._rest = 0;
    this._rest += notches;
    // A hair under a whole notch is one: fractions do not add up exactly.
    if (Math.abs(this._rest) < 0.999) return { step: null };
    const step = this._rest > 0 ? 'in' : 'out';
    this._rest = 0;
    return { step: this._take('mouse') ? step : null };
  }

  /** The step of one `zoom-changed`, or null for a duplicate. */
  changed(direction) {
    if (direction !== 'in' && direction !== 'out') return null;
    return this._take('changed') ? direction : null;
  }

  // Positive is away from the user, which zooms in.
  _notches({ wheelTicksY, deltaY, hasPreciseScrollingDeltas }) {
    if (Number.isFinite(wheelTicksY) && wheelTicksY !== 0) return wheelTicksY;
    if (!Number.isFinite(deltaY) || deltaY === 0) return 0;
    return hasPreciseScrollingDeltas ? deltaY / PRECISE_NOTCH : Math.sign(deltaY);
  }

  _take(source) {
    const now = this._now();
    if (this._source !== null && this._source !== source && now - this._at < WHEEL_DEDUPE) return false;
    this._source = source;
    this._at = now;
    return true;
  }
}

/**
 * What cards closed for idleness or eviction keep (zoom and page history), by
 * their stable card key, least recently used first. Memory only; the user
 * closing a card or the dashboard page going drops it.
 */
class RetiredCards {
  constructor(limit = MAX_RETIRED) {
    this._limit = limit;
    this._cards = new Map();
  }

  get size() { return this._cards.size; }

  /** Reading a card counts as using it. */
  get(key) {
    const state = this._cards.get(key);
    if (state) this.put(key, state);
    return state;
  }

  /** `state.id` is the retired view's id, for a close that crossed the retirement. */
  put(key, state) {
    this._cards.delete(key);
    this._cards.set(key, state);
    if (this._cards.size > this._limit) this._cards.delete(this._cards.keys().next().value);
  }

  drop(key) { this._cards.delete(key); }

  dropId(id) {
    for (const [key, state] of this._cards) if (state.id === id) this._cards.delete(key);
  }

  clear() { this._cards.clear(); }
}

module.exports = {
  DEFAULT_ZOOM, WHEEL_DEDUPE, PRECISE_NOTCH, MAX_RETIRED, zoomLevel, stepZoom, commandOnly, typed, keyStep, WheelZoom,
  RetiredCards,
};
