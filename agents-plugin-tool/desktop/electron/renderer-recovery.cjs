'use strict';
// Main-window renderer freeze recovery helpers (261224): a deduped
// unresponsive watch that prompts Keep Waiting / Force Reload / Reopen Window,
// and a sliding-window failure cap for title-strip recreation. Pure: timers,
// clock and the prompt arrive by injection; nothing here requires 'electron'.
//
// The AbortController lives here on purpose: main.cjs runs inside vm contexts
// in test/main-harness.cjs that have no AbortController global.

const UNRESPONSIVE_THRESHOLD_MS = 10_000;
const MAX_PROMPTS_PER_EPISODE = 2;
const STRIP_RECREATE_LIMIT = 3;
const STRIP_RECREATE_WINDOW_MS = 60_000;
const Choice = Object.freeze({ WAIT: 'wait', FORCE_RELOAD: 'force-reload', REOPEN: 'reopen' });

/**
 * createUnresponsiveWatch({ setTimeout, clearTimeout, thresholdMs, prompt, onChoice, log })
 *   prompt({ signal, attempt }) -> Promise<Choice | unknown>
 *   onChoice(choice) receives Choice.FORCE_RELOAD or Choice.REOPEN.
 * -> { unresponsive(), responsive(), cancel(), dispose(), state, prompts }
 */
function createUnresponsiveWatch({ setTimeout, clearTimeout, thresholdMs = UNRESPONSIVE_THRESHOLD_MS,
  prompt, onChoice, log = () => {} }) {
  let state = 'idle';
  let prompts = 0;
  let timer = null;
  let open = null; // { controller } for the prompt currently shown
  let disposed = false;

  const say = (message) => {
    try { log(message); } catch {}
  };
  const clearTimer = () => {
    if (timer === null) return;
    const id = timer;
    timer = null;
    try { clearTimeout(id); } catch {}
  };
  const arm = () => {
    clearTimer();
    timer = setTimeout(fire, thresholdMs);
  };
  const abortOpen = () => {
    if (!open) return;
    const current = open;
    open = null;
    try { current.controller.abort(); } catch {}
  };

  function settle(token, result) {
    if (disposed || open !== token || state !== 'prompting' || token.controller.signal.aborted) return;
    open = null;
    if (result === Choice.FORCE_RELOAD || result === Choice.REOPEN) {
      state = 'idle';
      try {
        onChoice(result);
      } catch (error) {
        say(`Renderer recovery ${result} failed: ${error && error.message ? error.message : error}`);
      }
      return;
    }
    if (prompts < MAX_PROMPTS_PER_EPISODE) {
      state = 'armed';
      arm();
    } else {
      state = 'silent';
    }
  }

  function fire() {
    timer = null;
    if (disposed || state !== 'armed') return;
    prompts += 1;
    state = 'prompting';
    const token = { controller: new AbortController() };
    open = token;
    let pending;
    try {
      pending = Promise.resolve(prompt({ signal: token.controller.signal, attempt: prompts }));
    } catch (error) {
      pending = Promise.reject(error);
    }
    pending.then((result) => settle(token, result), (error) => {
      if (!token.controller.signal.aborted && !disposed) {
        say(`Renderer recovery prompt failed: ${error && error.message ? error.message : error}`);
      }
      settle(token, Choice.WAIT);
    });
  }

  function cancel() {
    if (disposed) return;
    clearTimer();
    abortOpen();
    state = 'idle';
  }

  return {
    unresponsive() {
      if (disposed || state !== 'idle') return;
      state = 'armed';
      prompts = 0;
      arm();
    },
    responsive: cancel,
    cancel,
    dispose() {
      if (disposed) return;
      cancel();
      disposed = true;
    },
    get state() { return state; },
    get prompts() { return prompts; },
  };
}

/**
 * createFailureCap({ limit, windowMs, now })
 * -> { record(): boolean, count, reset() }
 *   record() returns false (and stores nothing) once `limit` failures are
 *   already inside the trailing `windowMs`.
 */
function createFailureCap({ limit = STRIP_RECREATE_LIMIT, windowMs = STRIP_RECREATE_WINDOW_MS, now = Date.now } = {}) {
  let stamps = [];
  const prune = (at) => { stamps = stamps.filter((t) => at - t < windowMs); };
  return {
    record() {
      const at = now();
      prune(at);
      if (stamps.length >= limit) return false;
      stamps.push(at);
      return true;
    },
    get count() {
      prune(now());
      return stamps.length;
    },
    reset() { stamps = []; },
  };
}

module.exports = {
  UNRESPONSIVE_THRESHOLD_MS,
  MAX_PROMPTS_PER_EPISODE,
  STRIP_RECREATE_LIMIT,
  STRIP_RECREATE_WINDOW_MS,
  Choice,
  createUnresponsiveWatch,
  createFailureCap,
};
