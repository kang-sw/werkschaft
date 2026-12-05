'use strict';
const { createAudioDuckBridge } = require('./audio-duck-bridge.cjs');

// The native controller has one rotating token and one saved baseline. Keep
// renderer tokens separate and apply the strongest remaining sender lease.
function createAudioDuckLeases({ audioDuck, timers, log }) {
  const owners = new Map();
  const levels = new Map();
  let nextToken = 0;
  let nativeToken = null;
  function apply() {
    if (!levels.size) {
      if (nativeToken !== null) audioDuck.restore(nativeToken);
      nativeToken = null;
      return true;
    }
    const token = audioDuck.duck(Math.min(...levels.values()));
    if (!Number.isInteger(token) || token <= 0) return false;
    nativeToken = token;
    return true;
  }
  function owner(sender) {
    if (!owners.has(sender)) {
      const facade = audioDuck && {
        duck(percent) {
          if (percent === 100) return null;
          const previous = levels.get(sender);
          levels.set(sender, percent);
          try {
            if (apply()) return ++nextToken;
          } catch {}
          if (previous === undefined) levels.delete(sender);
          else levels.set(sender, previous);
          return null;
        },
        restore() {
          if (!levels.delete(sender)) return;
          apply();
        },
      };
      owners.set(sender, createAudioDuckBridge({ audioDuck: facade, timers, log }));
    }
    return owners.get(sender);
  }
  return {
    handle: (sender, payload) => owner(sender).handle(payload),
    restoreAll(reason) { for (const bridge of owners.values()) bridge.forceRestore(reason); },
    restore(sender, reason) { owners.get(sender)?.forceRestore(reason); },
    forget(sender) { owners.get(sender)?.dispose(); owners.delete(sender); },
    dispose() { for (const bridge of owners.values()) bridge.dispose(); owners.clear(); },
  };
}
module.exports = { createAudioDuckLeases };
