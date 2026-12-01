'use strict';
// Port of desktop/src/zoom.rs: one page zoom for every shell window, walked
// along a browser-like ladder by the View menu. Tauri kept the level in
// page-zoom.sqlite; Electron keeps it in `paths.zoom`
// ({"schema_version":1,"level":1.0}), read once at open and written only
// when the level actually changes (performance.md rules 1 and 2).
const nodeFs = require('node:fs');
const nodePath = require('node:path');

// Browser-like zoom ladder (Safari/Chrome steps), 1.0 is actual size.
const LEVELS = Object.freeze([0.5, 0.67, 0.75, 0.8, 0.9, 1.0, 1.1, 1.25, 1.5, 1.75, 2.0, 2.5, 3.0]);
const SCHEMA_VERSION = 1;

const Step = Object.freeze({ In: 'In', Out: 'Out', Reset: 'Reset' });

function stepFromMenuId(id) {
  switch (id) {
    case 'zoom_in':
    case 'zoom_in_shifted':
      return Step.In;
    case 'zoom_out': return Step.Out;
    case 'zoom_reset': return Step.Reset;
    default: return null;
  }
}

// The next ladder level from `current`, clamped at both ends.
function next(current, step) {
  if (step === Step.Reset) return 1.0;
  if (step === Step.In) {
    const found = LEVELS.find((level) => level > current + 1e-6);
    return found === undefined ? LEVELS[LEVELS.length - 1] : found;
  }
  if (step === Step.Out) {
    for (let i = LEVELS.length - 1; i >= 0; i--) if (LEVELS[i] < current - 1e-6) return LEVELS[i];
    return LEVELS[0];
  }
  return current;
}

function readLevel(fs, file) {
  let text;
  try {
    text = fs.readFileSync(file, 'utf8');
  } catch (error) {
    if (error && error.code === 'ENOENT') return { level: 1.0 };
    return { level: 1.0, error };
  }
  try {
    const value = JSON.parse(text);
    const level = value && value.schema_version === SCHEMA_VERSION ? value.level : undefined;
    return { level: LEVELS.includes(level) ? level : 1.0 };
  } catch (error) {
    return { level: 1.0, error };
  }
}

/**
 * openZoom({ file, fs, log }) -> { current(), change(step, apply), finish() }
 * `apply(level)` sets the level on the window that asked and returns whether
 * it took; only then is the level kept and written.
 */
function openZoom({ file, fs = nodeFs, log = () => {} } = {}) {
  let level = 1.0;
  let writable = Boolean(file);
  if (file) {
    const read = readLevel(fs, file);
    level = read.level;
    if (read.error) log(`Could not restore the page zoom: ${read.error.message || read.error}`);
  }

  function persist(value) {
    if (!writable) return;
    try {
      fs.mkdirSync(nodePath.dirname(file), { recursive: true });
      fs.writeFileSync(file, `${JSON.stringify({ schema_version: SCHEMA_VERSION, level: value })}\n`);
    } catch (error) {
      log(`Could not save the page zoom: ${error.message || error}`);
    }
  }

  return {
    current: () => level,
    change(step, apply) {
      const target = next(level, step);
      if (target === level || !apply(target)) return null;
      level = target;
      persist(level);
      return level;
    },
    // zoom.rs joins its writer thread; writes here are synchronous, so
    // finishing only stops later writes.
    finish() {
      writable = false;
    },
  };
}

module.exports = { LEVELS, SCHEMA_VERSION, Step, stepFromMenuId, next, openZoom };
