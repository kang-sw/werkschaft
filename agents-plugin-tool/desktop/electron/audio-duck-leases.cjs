'use strict';
const { createAudioDuckBridge } = require('./audio-duck-bridge.cjs');

// The native controller has one rotating token and one saved baseline. Keep
// renderer tokens separate and apply the strongest remaining sender lease.
function createAudioDuckLeases({ audioDuck, timers, log }) {
  const owners = new Map();
  const levels = new Map();
  let nextToken = 0;
  let nativeToken = null;
  let pending = false;
  let retryTimer = null;
  let retries = 0;
  const schedule = timers?.setTimeout || setTimeout;
  const cancel = timers?.clearTimeout || clearTimeout;
  function cancelRetry() {
    if (retryTimer !== null) cancel(retryTimer);
    retryTimer = null;
  }
  // Empty-owner recovery is bounded; retain pending state after exhaustion so
  // a later call or teardown can retry without losing the native token.
  function retryRestore() {
    if (levels.size || !pending || retryTimer !== null || retries >= 3) return;
    retryTimer = schedule(() => {
      retryTimer = null;
      retries++;
      reconcile();
    }, 1000);
    retryTimer?.unref?.();
  }
  function reconcile() {
    try {
      if (apply()) {
        pending = false;
        retries = 0;
        cancelRetry();
        return true;
      }
    } catch {}
    pending = true;
    retryRestore();
    return false;
  }
  function apply() {
    if (!levels.size) {
      if (nativeToken !== null) {
        const restored = audioDuck.restore(nativeToken);
        if (restored === false || restored === null) return false;
      }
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
          cancelRetry();
          if (reconcile()) return ++nextToken;
          if (previous === undefined) levels.delete(sender);
          else levels.set(sender, previous);
          // A failed update can partially change native state. Reconcile the
          // rolled-back desired level on the next touch, even if it is empty.
          pending = true;
          retryRestore();
          return null;
        },
        restore() {
          const removed = levels.delete(sender);
          if (removed || pending) reconcile();
        },
      };
      owners.set(sender, createAudioDuckBridge({ audioDuck: facade, timers, log }));
    }
    return owners.get(sender);
  }
  return {
    handle(sender, payload) {
      if (pending) reconcile();
      return owner(sender).handle(payload);
    },
    restoreAll(reason) { for (const bridge of owners.values()) bridge.forceRestore(reason); if (pending) reconcile(); },
    restore(sender, reason) { owners.get(sender)?.forceRestore(reason); if (pending) reconcile(); },
    forget(sender) { owners.get(sender)?.dispose(); owners.delete(sender); },
    dispose() { for (const bridge of owners.values()) bridge.dispose(); owners.clear(); if (pending) reconcile(); },
  };
}
module.exports = { createAudioDuckLeases };
