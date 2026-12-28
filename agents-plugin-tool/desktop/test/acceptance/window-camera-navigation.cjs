'use strict';
// The held-navigation leave-guard scenario of window-camera.electron.cjs needs
// a session draft write that is still in flight when the navigation asks to
// unload. The session frame takes the page's own per-row draft lock, so the
// page's real save waits behind it, and its real beforeunload guard vetoes.
// Nothing of the page, its locks or its guard is replaced.

// What the two beforeunload listeners saw, kept over a same-origin navigation.
const RECORD = 'ws.acceptance.held-navigation';

// Runs in the renderer's shell document, serialized, so it must stay
// self-contained. Resolves once the lock is held, the text changed and the
// save started, or with the reason why not. Reports flags and one length:
// never text, draft content or addresses.
async function holdDraft(record, text) {
  if (window.wsHeldDraft) return { refused: 'a draft is already held' };
  const frame = document.querySelector('iframe.sframe.on'), doc = frame?.contentDocument, view = doc?.defaultView;
  const field = doc?.querySelector('#ctext'), row = doc?.documentElement.dataset.rid;
  if (!field || !row || typeof view.wsSaveSessionDraft !== 'function') return { refused: 'the session is not ready' };
  const active = w => ({ sticky: w.navigator.userActivation.hasBeenActive, transient: w.navigator.userActivation.isActive });
  const activation = () => ({ shell: active(window), frame: active(view) });
  if (!activation().shell.sticky || !activation().frame.sticky) return { refused: 'no sticky activation', activation: activation() };
  const before = field.value, name = 'ws.dashboard.capture.' + row;
  if (before === text) return { refused: 'the text would not change' };

  const hold = window.wsHeldDraft = { held: false, saving: false, saved: null, queued: false, released: false };
  const flags = () => ({ held: hold.held, queued: hold.queued, saving: hold.saving, saved: hold.saved,
    changed: field.value !== before, matches: field.value === text, length: field.value.length, activation: activation(),
    visibility: document.visibilityState, focus: { shell: document.hasFocus(), frame: doc.hasFocus() } });
  hold.read = async () => {
    const { held, pending } = await view.navigator.locks.query();
    const own = hold.held && held.find(lock => lock.name === name && lock.mode === 'exclusive');
    hold.queued = !!own && pending.some(lock => lock.name === name && lock.clientId === own.clientId);
    return { ...flags(), held: !!own };
  };
  // Passive: registered after the page's own listeners, it only reads whether
  // one of them vetoed. The shell is asked before its session frame.
  const seen = {};
  const observer = where => event => {
    seen[where] = { vetoed: event.defaultPrevented, ...flags() };
    sessionStorage.setItem(record, JSON.stringify(seen));
  };
  const listeners = [[window, 'beforeunload', observer('shell')], [view, 'beforeunload', observer('frame')]];
  let open, entered;
  const gate = new Promise(resolve => { open = resolve; }), acquired = new Promise(resolve => { entered = resolve; });
  hold.release = () => {
    hold.released = true;
    for (const [target, type, listener] of listeners) target.removeEventListener(type, listener);
    open();
  };
  listeners.push([view, 'pagehide', hold.release]);
  sessionStorage.removeItem(record);

  const request = view.navigator.locks.request(name, async () => {
    hold.held = true;
    entered();
    await gate;
    hold.held = false;
  });
  await Promise.race([acquired, request]);
  if (hold.released) return { refused: 'released before the lock was held' };
  for (const [target, type, listener] of listeners) target.addEventListener(type, listener, { once: true });
  field.value = text;
  field.setSelectionRange(text.length, text.length);
  hold.saving = true;
  const settled = saved => { hold.saving = false; hold.saved = saved === true; };
  view.wsSaveSessionDraft().then(settled, () => settled(false));
  return { refused: null };
}
const hold = text => `(${holdDraft})(${JSON.stringify(RECORD)}, ${JSON.stringify(text)})`;
const READ = 'window.wsHeldDraft ? window.wsHeldDraft.read() : null';
const UNLOAD = `JSON.parse(sessionStorage.getItem('${RECORD}'))`;
// Safe to repeat, and in a document that never held a draft. True once the
// lock is free and the page's save settled.
const RELEASE = `(() => {
  const hold = window.wsHeldDraft;
  sessionStorage.removeItem('${RECORD}');
  if (!hold) return true;
  hold.release();
  if (hold.held || hold.saving) return false;
  delete window.wsHeldDraft;
  return true;
})()`;
// After a failure, in one call so that a stuck renderer costs one wait: what
// is known by now, then the lock is given back.
const EXPLAIN = `(async () => {
  try { return { unload: ${UNLOAD}, now: await (${READ}) }; }
  finally { ${RELEASE}; delete window.wsHeldDraft; }
})()`;

// Why this state is no in-flight changed draft of an activated page, or null.
function flaw(state) {
  if (!state) return 'the hold is gone';
  if (!state.held) return 'the draft lock is not held';
  if (!state.saving) return 'the save settled early';
  if (!state.changed || !state.matches) return 'the text is not the changed one';
  if (!state.activation.shell.sticky || !state.activation.frame.sticky) return 'no sticky activation';
  return state.queued ? null : 'the save does not wait for the held lock';
}

function classify(now, before, destination) {
  if (now === before) return 'unchanged';
  try {
    const at = new URL(now), to = new URL(destination);
    if (at.origin === to.origin && [...to.searchParams].every(([key, value]) => at.searchParams.get(key) === value)) return 'leave';
  } catch { /* not an address */ }
  return 'other';
}

// js(target, source) and until(name, predicate) are the harness's own.
// load(target, destination) starts the real navigation, url(target) reads the
// address, dialogs() counts the dialogs so far and answers() those still queued.
function heldNavigation({ js, until, load, url, dialogs, answers }) {
  return {
    // One navigation away from a changed draft whose save cannot settle, with
    // the caller's answer already queued. leaves: whether that answer leaves.
    // Returns the bounded evidence; on every path the lock is given back.
    async attempt(target, { label, text, destination, leaves }) {
      const from = url(target), asked = dialogs();
      const report = { leaves, before: null, outcome: null };
      const need = (ok, reason) => { if (!ok) throw new Error(reason); };
      try {
        const held = await js(target, hold(text));
        need(!held.refused, held.refused + (held.activation ? ' ' + JSON.stringify(held.activation) : ''));
        // Only the queued request may lag; anything else wrong is final.
        await until(label + ' save waits for the held lock', async () => {
          report.before = await js(target, READ);
          return report.before?.queued || !report.before?.held || !report.before.saving;
        });
        need(!flaw(report.before), flaw(report.before));

        // The error's message holds the address, so only its code is kept.
        const code = await load(target, destination).then(() => null,
          error => /\bERR_[A-Z_]+/.exec(`${error.code} ${error.message}`)?.[0] || 'unknown');
        const outcome = report.outcome = { code, dialogs: dialogs() - asked, answers: answers(), url: classify(url(target), from, destination) };
        need(outcome.dialogs === 1, 'the navigation asked ' + outcome.dialogs + ' times');
        need(outcome.answers === 0, 'a queued answer was not consumed');
        need(outcome.code === (leaves ? null : 'ERR_ABORTED'), leaves ? 'Leave did not complete the navigation' : 'Stay did not abort the navigation');
        need(outcome.url === (leaves ? 'leave' : 'unchanged'), 'the page is at the wrong address');
        await until(label + ' beforeunload recorded', async () => {
          report.unload = await js(target, UNLOAD);
          return report.unload?.shell && report.unload.frame;
        });
        need(!flaw(report.unload.frame), 'at beforeunload ' + flaw(report.unload.frame));
        need(report.unload.frame.vetoed, 'the session frame did not veto');
      } catch (error) {
        const read = await js(target, EXPLAIN).catch(() => ({ unreadable: true }));
        const reason = error.message.replace(/\b[a-z]+:\/\/[^\s'"]+/gi, '[address]');
        throw new Error(label + ': ' + reason + '; navigation=' + JSON.stringify({ ...report, ...read }));
      }
      await until(label + ' held save settled', () => js(target, RELEASE));
      return report;
    },
  };
}

module.exports = { heldNavigation };
