// Offline VM contract only: no server, browser, executable probe or child process.
// A session swap (dashboard-session-reset.js resetSessionCommands and
// bindSession) ends the old session's `!` commands and user commands: its
// tracked submissions settle with their poll timers cleared, an answer in
// flight for it (a submission, a poll, the token read, a user-command read
// or mutation) lands nowhere, and the next session reads its own attempt.
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const exec = readAssetSource('wsdashboard', 'dashboard-composer-exec.js');
const ucmd = readAssetSource('wsdashboard', 'dashboard-composer-ucmd.js');
const reset = readAssetSource('wsdashboard', 'dashboard-session-reset.js');
// fn cuts one top-level function of a bundle file out of its source.
function fn(src, name) {
  const at = src.indexOf('  function ' + name + '(');
  assert.ok(at >= 0, name + ' is found');
  return src.slice(at, src.indexOf('\n  }\n', at) + 4);
}
function deferred() {
  let resolve, reject;
  const promise = new Promise((a, b) => { resolve = a; reject = b; });
  return { promise, resolve, reject };
}
// plain copies a value out of the page's realm for a deep comparison.
const plain = v => JSON.parse(JSON.stringify(v));
const settle = async () => { for (let i = 0; i < 20; i++) await new Promise(r => setImmediate(r)); };
const response = (status, body) => ({ ok: status >= 200 && status < 300, status, text: () => Promise.resolve(body), json: () => Promise.resolve(JSON.parse(body)) });

// page is the command state of one framed page and the functions under
// test, over a fetch whose answers the test hands out (fetches).
function page() {
  const store = new Map(), fetches = [], cleared = [], calls = [];
  const ctx = {
    sessionAuxiliaryReady: () => true, cexecPrime() {},
    console, setTimeout, Object, JSON, Date, Math,
    clearTimeout: id => cleared.push(id),
    window: {}, rid: 'A', framed: false, mode: 'live', worktree: '',
    root: { getAttribute: () => null, hasAttribute: () => false },
    fetch: url => { const d = deferred(); fetches.push({ url, d }); return d.promise; },
    onSessionBoot() {}, wsT: k => k, noteWarn: m => calls.push('warn:' + m), noteOk() {},
    cexecEnabled: true, cexecSubs: Object.create(null), cexecPending: null, cexecBusy: false, cexecToken: '', cexecTrack: null,
    cexecAttemptKey: 'ws.cexec.attempt.A', cexecGen: 0, CEXEC_POLL_MAX: 20, CEXEC_POLL_MS: 30000,
    ctext: { value: '' }, histSubTags: undefined,
    cexecAttached: () => false, cexecNewID: () => 'cxA',
    cexecAcknowledged: () => calls.push('ack'), cexecTrackSubmission: id => calls.push('track:' + id), cexecUnreachable: w => w,
    ucmdEnabled: true, ucmdLoadedGen: -1, ucmdGen: 0, ucmdList: [{ id: 'a-only' }], ucmdRev: 'r1', ucmdDrawer: { key: 'agent:a-only', kind: 'inst' }, ucmdInst: { key: 'agent:a-only', line: 'x', prompt: '', persist: false },
    ucmdDirty: false, ucmdDenied: false, ucmdFetching: false, ucmdAdding: true, ucmdAgentSending: true, ucmdOpen: true,
    ucmdBusy: { 'agent:a-only': 'save' }, ucmdDrafts: { 'agent:a-only': {} },
    ucmdAgentSend: { disabled: true }, ucmdFormSave: { disabled: true },
    ucmdApply: list => calls.push('apply:' + list.commands.map(c => c.id).join(',')),
    ucmdRender: () => calls.push('render'), ucmdClosePopover: () => { ctx.ucmdOpen = false; calls.push('close'); },
  };
  const fields = [{ readOnly: true }, { readOnly: true }];
  ctx.ucmdForm = { querySelectorAll: () => fields };
  ctx.window.sessionStorage = {
    getItem: k => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, v), removeItem: k => store.delete(k),
  };
  vm.createContext(ctx);
  vm.runInContext(reset + ['cexecSaveAttempt', 'cexecLoadAttempt', 'cexecHandleCard', 'cexecWatch', 'cexecPoll', 'cexecList', 'cexecSend'].map(n => fn(exec, n)).join('\n') +
    fn(ucmd, 'ucmdSend') + fn(ucmd, 'ucmdFetch'), ctx);
  // swap ends A and binds B, as the swap does.
  ctx.swap = () => { vm.runInContext('resetSessionCommands(); bindSession({ rid: "B" });', ctx); };
  return { ctx, store, fetches, cleared, calls, fields };
}

test('a swap settles every tracked submission and starts the command state over', () => {
  const { ctx, store, cleared, calls, fields } = page();
  const subs = [{ id: 'cx1', settled: false, timer: 11 }, { id: 'cx2', settled: false, timer: 12 }];
  subs.forEach(s => { ctx.cexecSubs[s.id] = s; });
  Object.assign(ctx, { cexecBusy: true, cexecTrack: { text: '!ls' }, cexecToken: 'tokA', cexecPending: { id: 'cxA', text: '!ls', tag: '' } });
  store.set('ws.cexec.attempt.B', JSON.stringify({ id: 'cxB', text: '!pwd', tag: '' }));
  ctx.swap();
  assert.deepEqual(subs.map(s => s.settled), [true, true], 'an old submission is settled');
  assert.deepEqual(cleared, [11, 12], 'its poll timer is cleared');
  assert.equal(Object.keys(ctx.cexecSubs).length, 0);
  assert.equal(ctx.cexecBusy, false);
  assert.equal(ctx.cexecTrack, null);
  assert.equal(ctx.cexecToken, '', 'the next session reads its own admission token');
  assert.equal(ctx.cexecGen, 1);
  assert.equal(ctx.cexecAttemptKey, 'ws.cexec.attempt.B');
  assert.deepEqual(plain(ctx.cexecPending), { id: 'cxB', text: '!pwd', tag: '' }, 'B\'s recorded attempt is B\'s pending one');
  assert.equal(ctx.ucmdGen, 1);
  assert.deepEqual(plain([ctx.ucmdList, ctx.ucmdRev, ctx.ucmdDrawer, ctx.ucmdInst]), [[], '', null, null]);
  assert.deepEqual([ctx.ucmdFetching, ctx.ucmdAdding, ctx.ucmdAgentSending, ctx.ucmdOpen], [false, false, false, false]);
  assert.deepEqual([Object.keys(ctx.ucmdBusy), Object.keys(ctx.ucmdDrafts)], [[], []]);
  assert.deepEqual([ctx.ucmdAgentSend.disabled, ctx.ucmdFormSave.disabled, fields.every(f => !f.readOnly)], [false, false, true], 'a form a send in flight locked is usable again');
  assert.deepEqual(calls, ['close', 'render']);
});

test('a poll in flight for a settled submission lands nowhere', async () => {
  const { ctx, fetches, calls } = page();
  const sub = { id: 'cx1', command: 'ls', polls: 1, timer: 0, startedAt: Date.now(), settled: false, admitted: false, origin: 'cexec' };
  ctx.cexecSubs.cx1 = sub;
  vm.runInContext('cexecPoll(cexecSubs.cx1)', ctx);
  ctx.swap();
  fetches[0].d.resolve(response(200, '{}'));
  await settle();
  assert.equal(sub.admitted, false);
  assert.deepEqual(Object.keys(ctx.cexecSubs), [], 'the answer re-tracks nothing');
  assert.deepEqual(calls.filter(c => c !== 'close' && c !== 'render'), []);
});

test('a submission or token read in flight settles nothing in the next session', async () => {
  const { ctx, store, fetches, calls } = page();
  ctx.ctext.value = '!ls';
  ctx.cexecToken = 'tokA';
  assert.equal(vm.runInContext('cexecSend()', ctx), true);
  assert.equal(ctx.cexecBusy, true);
  assert.ok(store.has('ws.cexec.attempt.A'), 'A\'s attempt is recorded before it goes out');
  store.set('ws.cexec.attempt.B', JSON.stringify({ id: 'cxB', text: '!pwd', tag: '' }));
  ctx.swap();
  ctx.ctext.value = '!pwd';
  fetches[0].d.resolve(response(200, JSON.stringify({ id: 'cxA', token: 'tokA2', phase: 'running' })));
  await settle();
  assert.deepEqual(calls.filter(c => c !== 'close' && c !== 'render'), [], 'A\'s answer acknowledges, tracks and warns nothing');
  assert.equal(ctx.cexecToken, '', 'nor carries A\'s token over');
  assert.ok(store.has('ws.cexec.attempt.B'), 'B\'s recorded attempt stays');
  assert.equal(ctx.cexecPending.id, 'cxB');
  assert.equal(ctx.ctext.value, '!pwd');
  // A failed submission for A after the swap is as silent.
  vm.runInContext('cexecSend()', ctx);
  assert.equal(fetches.length, 2, 'B\'s retry goes out');
  ctx.swap();
  fetches[1].d.reject(new Error('down'));
  await settle();
  assert.deepEqual(calls.filter(c => c !== 'close' && c !== 'render'), []);
  // The token read: a list for A after the swap never calls done.
  let done = 0;
  vm.runInContext('cexecList', ctx)(() => { done++; });
  ctx.swap();
  fetches[2].d.resolve(response(200, JSON.stringify({ cards: [], token: 'tokA3' })));
  await settle();
  assert.equal(done, 0);
  assert.equal(ctx.cexecToken, '');
});

test('a user-command read or mutation in flight lands nowhere after a swap', async () => {
  const { ctx, fetches, calls } = page();
  vm.runInContext('ucmdFetch()', ctx);
  assert.equal(ctx.ucmdFetching, true);
  ctx.swap();
  assert.equal(ctx.ucmdFetching, false, 'the next session may read at once');
  fetches[0].d.resolve(response(200, JSON.stringify({ commands: [{ id: 'a-only' }], rev: 'rA' })));
  await settle();
  assert.deepEqual(calls.filter(c => c.startsWith('apply')), [], 'A\'s list never applies to B');
  assert.deepEqual(plain(ctx.ucmdList), []);
  const send = vm.runInContext('ucmdSend', ctx);
  let late = 0, now = null, failed = null;
  send('/s/A/user-commands', {}).then(() => { late++; }, () => { late++; });
  send('/s/A/user-commands/x', {}).then(() => { late++; }, () => { late++; });
  ctx.swap();
  fetches[1].d.resolve(response(200, '{"commands":[]}'));
  fetches[2].d.reject(new Error('down'));
  await settle();
  assert.equal(late, 0, 'an answer or failure for A never settles');
  send('/s/B/user-commands', {}).then(x => { now = x.s; });
  send('/s/B/user-commands/y', {}).catch(e => { failed = e.message; });
  fetches[3].d.resolve(response(201, 'ok'));
  fetches[4].d.reject(new Error('down'));
  await settle();
  assert.deepEqual([now, failed], ['ok', 'down'], 'B\'s own answers land as before');
});
