'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { heldNavigation } = require('./acceptance/window-camera-navigation.cjs');

const BASE = 'http://127.0.0.1:1', HOME = BASE + '/s/live', TO = HOME + '?leave=1';
const TEXT = 'do-not-report-new', SAVED = 'do-not-report-saved';
const LOCK = 'ws.dashboard.capture.live';

// Exclusive Web Locks of one origin: first come, first served, per client.
function lockManager() {
  const held = [], pending = [];
  const list = entries => entries.map(({ name, mode, clientId }) => ({ name, mode, clientId }));
  const m = { held, pending, onQueued: () => {} };
  function grant() {
    for (const entry of [...pending]) {
      if (held.some(other => other.name === entry.name)) continue;
      pending.splice(pending.indexOf(entry), 1);
      held.push(entry);
      const settle = done => value => {
        if (held.includes(entry)) held.splice(held.indexOf(entry), 1);
        grant();
        done(value);
      };
      Promise.resolve().then(entry.action).then(settle(entry.resolve), settle(entry.reject));
    }
  }
  m.client = clientId => ({
    request: (name, action) => new Promise((resolve, reject) => {
      const entry = { name, mode: 'exclusive', clientId, action, resolve, reject };
      pending.push(entry);
      grant();
      if (pending.includes(entry)) m.onQueued(entry);
    }),
    query: async () => ({ held: list(held), pending: list(pending) }),
  });
  m.drop = clientId => {
    for (const entries of [held, pending]) entries.splice(0, entries.length, ...entries.filter(e => e.clientId !== clientId));
    grant();
  };
  return m;
}

// The shell and its session frame, with the rules the scenario depends on: a
// save waits for the row's lock, the guard vetoes while a changed save is in
// flight, and Chromium asks only for a vetoing frame that was activated.
function page() {
  const locks = lockManager(), storage = new Map();
  const p = { locks, storage, saved: SAVED, answers: [], asked: 0, address: HOME, documents: 0, polls: 0, loads: 0,
    shellActive: true, frameActive: true, lockedSaves: true, saveClient: null, beforeDispatch: () => {}, onJs: () => {} };
  const events = () => {
    const listeners = [];
    return { listeners,
      addEventListener(type, listener, options) { listeners.push({ type, listener, once: !!options?.once }); },
      removeEventListener(type, listener) {
        const at = listeners.findIndex(l => l.type === type && l.listener === listener);
        if (at >= 0) listeners.splice(at, 1);
      },
      dispatch(type) {
        const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
        for (const entry of listeners.filter(l => l.type === type)) {
          if (entry.once) listeners.splice(listeners.indexOf(entry), 1);
          entry.listener(event);
        }
        return event.defaultPrevented;
      } };
  };
  function open() {
    const client = 'frame-' + ++p.documents, shell = events(), view = events();
    const activation = key => ({ get hasBeenActive() { return p[key]; }, get isActive() { return p[key]; } });
    const field = { value: p.saved, setSelectionRange() {} };
    let write = null;
    Object.assign(view, {
      navigator: { locks: locks.client(client), userActivation: activation('frameActive') },
      wsSaveSessionDraft() {
        if (write) return write;
        const text = field.value;
        const commit = () => { p.saved = text; };
        const target = p.saveClient ? locks.client(p.saveClient) : view.navigator.locks;
        const mine = write = (p.lockedSaves ? target.request(LOCK, commit) : Promise.resolve().then(commit))
          .then(() => { if (write === mine) write = null; return true; });
        return mine;
      },
    });
    view.addEventListener('beforeunload', event => { view.wsSaveSessionDraft(); if (field.value !== p.saved) event.preventDefault(); });
    const doc = { defaultView: view, documentElement: { dataset: { rid: 'live' } }, hasFocus: () => true,
      querySelector: selector => (selector === '#ctext' ? field : null) };
    const context = vm.createContext({ navigator: { userActivation: activation('shellActive') },
      document: { visibilityState: 'visible', hasFocus: () => true,
        querySelector: selector => (selector === 'iframe.sframe.on' ? { contentDocument: doc } : null) },
      sessionStorage: { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value), removeItem: key => storage.delete(key) },
      addEventListener: shell.addEventListener, removeEventListener: shell.removeEventListener });
    context.window = context;
    Object.assign(p, { client, shell, view, field, context });
  }
  open();
  p.load = async (_target, destination) => {
    p.loads++;
    p.beforeDispatch();
    p.shell.dispatch('beforeunload');
    const vetoed = p.view.dispatch('beforeunload');
    if (vetoed && p.frameActive) {
      p.asked++;
      if (p.answers.shift() !== 'leave') throw Object.assign(new Error(`ERR_ABORTED (-3) loading '${destination}'`), { code: 'ERR_ABORTED' });
    }
    p.view.dispatch('pagehide');
    locks.drop(p.client);
    p.address = destination;
    open();
  };
  const LIMIT = 6; // polls, in place of a clock
  p.js = async (_target, source) => {
    p.onJs(source);
    const value = await vm.runInContext(source, p.context);
    return value === undefined ? undefined : JSON.parse(JSON.stringify(value));
  };
  p.navigation = heldNavigation({
    js: (target, source) => p.js(target, source),
    until: async (name, predicate) => {
      for (let i = 0; i < LIMIT; i++) { p.polls++; if (await predicate()) return; }
      throw new Error('waiting for ' + name);
    },
    load: (target, destination) => p.load(target, destination),
    url: () => p.address, dialogs: () => p.asked, answers: () => p.answers.length,
  });
  p.attempt = (answer, options = {}) => {
    p.answers.push(answer);
    return p.navigation.attempt({}, { label: answer, text: TEXT, destination: TO, leaves: answer === 'leave', ...options });
  };
  return p;
}
const ACTIVE = { shell: { sticky: true, transient: true }, frame: { sticky: true, transient: true } };
const IN_FLIGHT = { held: true, queued: true, saving: true, saved: null, changed: true, matches: true, length: TEXT.length,
  activation: ACTIVE, visibility: 'visible', focus: { shell: true, frame: true } };
function clean(p, name = '') {
  assert.equal(p.context.wsHeldDraft, undefined, name + ': no hold left');
  assert.equal(p.storage.size, 0, name + ': no record left');
  assert.deepEqual([p.locks.held, p.locks.pending], [[], []], name + ': no lock left');
  assert.deepEqual(p.shell.listeners, [], name + ': no shell listener left');
  assert.equal(p.view.listeners.length, 1, name + ': only the page\'s own guard is left');
}
async function failure(p, work) {
  const error = await work.then(() => assert.fail('expected a failure'), caught => caught);
  assert(!/do-not-report|https?:|leave=1/.test(error.message), error.message);
  const at = error.message.indexOf('; navigation=');
  assert(at > 0, error.message);
  return { reason: error.message.slice(0, at), report: JSON.parse(error.message.slice(at + '; navigation='.length)) };
}

test('Stay aborts with the changed save in flight, then the save settles and everything is released', async () => {
  const p = page();
  const report = await p.attempt('stay');
  assert.deepEqual(report, { leaves: false, before: IN_FLIGHT,
    outcome: { code: 'ERR_ABORTED', dialogs: 1, answers: 0, url: 'unchanged' },
    unload: { shell: { vetoed: false, ...IN_FLIGHT }, frame: { vetoed: true, ...IN_FLIGHT } } });
  assert.equal(p.field.value, TEXT);
  assert.equal(p.saved, TEXT, 'the page\'s own save completed after the release');
  assert.equal(p.documents, 1);
  clean(p);
});

test('Leave after Stay asks once more, keeps the record over the navigation and strands no lock', async () => {
  const p = page();
  await p.attempt('stay');
  let old;
  p.beforeDispatch = () => { old = p.context.wsHeldDraft; assert.equal(old.released, false); };
  const report = await p.attempt('leave', { text: TEXT + '-2' });
  assert.equal(old.released, true, 'pagehide gave the lock back');
  assert.deepEqual(report.outcome, { code: null, dialogs: 1, answers: 0, url: 'leave' });
  assert.equal(report.unload.frame.vetoed, true);
  assert.equal(p.asked, 2);
  assert.equal(p.documents, 2);
  clean(p);
});

test('the text changes only once the lock is held, also behind another window', async () => {
  const p = page();
  let release;
  p.locks.client('main window').request(LOCK, () => new Promise(resolve => { release = resolve; }));
  p.locks.onQueued = entry => {
    p.locks.onQueued = () => {};
    assert.equal(entry.clientId, p.client);
    assert.equal(p.field.value, SAVED);
    Promise.resolve().then(() => release());
  };
  await p.attempt('stay');
  clean(p);
});

test('a page that cannot prove an in-flight changed draft never navigates', async () => {
  const cases = {
    'no sticky activation': [p => { p.frameActive = false; }, report => assert.equal(report.now, null)],
    'no sticky activation ': [p => { p.shellActive = false; }, report => assert.equal(report.now, null)],
    'the text would not change': [p => { p.field.value = TEXT; }, report => assert.equal(report.now, null)],
    'the save settled early': [p => { p.lockedSaves = false; }, report => assert.equal(report.before.saved, true)],
    'waiting for stay save waits': [p => { p.saveClient = 'another window'; }, report => assert.equal(report.before.queued, false)],
  };
  for (const [reason, [arrange, check]] of Object.entries(cases)) {
    const p = page();
    arrange(p);
    const { reason: got, report } = await failure(p, p.attempt('stay'));
    assert(got.startsWith('stay: ' + reason.trim()), got);
    assert.equal(p.loads, 0, reason);
    assert.equal(report.outcome, null, reason);
    check(report);
    await p.view.wsSaveSessionDraft(); // whatever was waiting can finish
    clean(p, reason);
  }
});

test('a refused activation says which document lacks it', async () => {
  const p = page();
  p.shellActive = false;
  const { reason } = await failure(p, p.attempt('stay'));
  assert.match(reason, /"shell":\{"sticky":false,"transient":false\},"frame":\{"sticky":true,"transient":true\}/);
});

test('a navigation that completes without a dialog is explained by what beforeunload saw', async () => {
  for (const answer of ['stay', 'leave']) {
    const p = page();
    p.beforeDispatch = () => { p.frameActive = false; };
    const { reason, report } = await failure(p, p.attempt(answer));
    assert.equal(reason, answer + ': the navigation asked 0 times');
    assert.deepEqual(report.outcome, { code: null, dialogs: 0, answers: 1, url: 'leave' });
    assert.equal(report.before.activation.frame.sticky, true);
    for (const where of ['shell', 'frame']) {
      assert.deepEqual(report.unload[where].activation, { shell: ACTIVE.shell, frame: { sticky: false, transient: false } });
      assert.equal(report.unload[where].saving, true);
    }
    assert.equal(report.unload.frame.vetoed, true);
    assert.equal(report.now, null, 'the hold went with its document');
    clean(p, answer);
  }
});

test('a navigation that never asked the page reports the missing beforeunload', async () => {
  const p = page();
  p.load = async (_target, destination) => { p.address = destination; };
  const { report } = await failure(p, p.attempt('stay'));
  assert.equal(report.unload, null);
  assert.deepEqual(report.now, IN_FLIGHT);
  await p.view.wsSaveSessionDraft();
  assert.equal(p.locks.held.length, 0, 'the surviving document gave the lock back');
});

test('a wrong end of an answered navigation fails', async () => {
  const cases = [
    ['stay', p => { p.answers.push('leave'); }, /a queued answer was not consumed/],
    ['stay', p => { const { load } = p; p.load = (...args) => load(...args).catch(() => {}); }, /Stay did not abort/],
    ['stay', p => { const { load } = p; p.load = (...args) => load(...args).catch(error => { p.address = BASE + '/other?do-not-report'; throw error; }); }, /wrong address/],
    ['leave', p => { const { load } = p; p.load = (...args) => load(...args).then(() => { throw new Error('gone ' + TO); }); }, /Leave did not complete/],
  ];
  for (const [answer, arrange, reason] of cases) {
    const p = page();
    arrange(p);
    assert.match((await failure(p, p.attempt(answer))).reason, reason);
  }
});

test('a beforeunload that did not see the save in flight fails', async () => {
  const p = page();
  p.beforeDispatch = () => { p.field.value = TEXT + ' edited'; };
  const { reason, report } = await failure(p, p.attempt('stay'));
  assert.equal(reason, 'stay: at beforeunload the text is not the changed one');
  assert.equal(report.unload.frame.matches, false);
});

test('a hold given up before its lock was granted changes nothing later', async () => {
  const p = page();
  let release, call = 0, started;
  p.locks.client('main window').request(LOCK, () => new Promise(resolve => { release = resolve; }));
  const { js } = p;
  p.js = (target, source) => {
    const work = js(target, source);
    if (call++) return work;
    started = work;
    return Promise.reject(new Error('stalled at ' + HOME));
  };
  const { reason } = await failure(p, p.attempt('stay'));
  assert.equal(reason, 'stay: stalled at [address]');
  release();
  assert.deepEqual(await started, { refused: 'released before the lock was held' });
  assert.equal(p.field.value, SAVED);
  await p.view.navigator.locks.request(LOCK, () => {});
  clean(p);
});

test('an unreadable renderer keeps the first failure and is asked only once', async () => {
  const p = page();
  let calls = 0;
  p.js = async () => { calls++; throw new Error('renderer stuck'); };
  const { reason, report } = await failure(p, p.attempt('stay'));
  assert.equal(reason, 'stay: renderer stuck');
  assert.deepEqual(report, { leaves: false, before: null, outcome: null, unreadable: true });
  assert.equal(calls, 2);
});
