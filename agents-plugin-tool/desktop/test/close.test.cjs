'use strict';
// close.rs tests ported to electron/close.cjs, plus the exit flows the Rust
// side drove through the tray and window events.
const test = require('node:test');
const assert = require('node:assert/strict');
const {
  EXIT, TITLE, STOPPING_TITLE, CLOSE_MESSAGE, NOT_CONNECTED, STOPPED_BUT_RUNNING, DRAFT_DEADLINE_MS, DRAFT_POLL_MS,
  SUCCESSOR_DELAY_MS, FULL_STOP_BOUND_MS, every, fullQuitQuestion, successorMessage, normalizeOutcome, fullStopReport, draftReady, draftReadyStatus, releaseDocument,
  defaultIsLocalUrl, createExitController,
} = require('../electron/close.cjs');
const { FakeWebContents, FakeWindow, FakeClock, fakeDialog, drive, tick } = require('./e1-fakes.cjs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const vm = require('node:vm');

const ORIGIN = 'http://127.0.0.1:39417';
const PIN = { url: ORIGIN + '/', origin: ORIGIN, version: '0.55.0', source: 'bundled' };
const isStart = (script) => script.includes('wsNativeCloseReady');
const isRelease = (script) => script.includes('wasInert;');

// A dashboard window whose page answers the draft check with `start`
// (1 ready, -1 refused, 0 pending) and then the polls in order.
function dashboard(start = 1, polls = []) {
  const contents = new FakeWebContents(ORIGIN + '/s/abc');
  contents.evaluate = async (script) => {
    if (isStart(script)) return start;
    if (isRelease(script)) return undefined;
    return polls.length ? polls.shift() : 0;
  };
  return new FakeWindow(contents);
}
const released = (window) => window.webContents.scripts.filter(isRelease).length;

function controller({ windows = [dashboard()], responses = [], runtime = {}, pin = PIN, ...rest } = {}) {
  const clock = new FakeClock();
  const dialog = fakeDialog(responses);
  const quits = [];
  const rm = { pinned: () => pin, ...runtime };
  const exit = createExitController({
    dialog, getWindows: () => windows, getMainWindow: () => windows[0], runtime: rm,
    timers: clock, now: clock.now, quit: () => quits.push('quit'), isLocalUrl: () => false, ...rest,
  });
  return { exit, clock, dialog, quits, windows, run: (promise) => drive(promise, clock) };
}

test('full quit asks only when something would be lost', () => {
  assert.equal(fullQuitQuestion(0, true), null);
  const one = fullQuitQuestion(1, true);
  assert.ok(one.startsWith('1 running session will be stopped') && !one.includes('exec job') && !one.includes('changes'));
  assert.ok(fullQuitQuestion(3, true).startsWith('3 running sessions will be stopped'));
  assert.ok(fullQuitQuestion(null, true).includes('could not be counted'));
  assert.ok(fullQuitQuestion(-1, true).includes('could not be counted'));
  assert.equal(fullQuitQuestion(0, false), 'Some changes may not be saved.');
  const both = fullQuitQuestion(2, false);
  assert.ok(both.startsWith('2 running sessions will be stopped') && both.endsWith('Some changes may not be saved.'));
});

test('an incomplete full stop never exits and says what happened', () => {
  for (const [outcome, expected] of [
    [{ kind: 'incomplete', remaining: 2 }, '2 sessions could not be stopped'],
    [{ kind: 'incomplete', remaining: 1 }, '1 session could not be stopped'],
    [{ kind: 'unsupported' }, 'older than this app'],
    [{ kind: 'unauthorized' }, "refused this app's credential"],
    [{ kind: 'already-stopping' }, 'already stopping'],
    [{ kind: 'unknown' }, 'could not confirm'],
    [{ kind: 'stopped' }, 'did not exit'],
  ]) {
    const report = fullStopReport(outcome);
    assert.equal(report.exits, false);
    assert.ok(report.message.includes(expected), report.message);
  }
  const thrown = fullStopReport(null, 'Dashboard changed before authenticated request; retry');
  assert.ok(thrown.message.includes('could not confirm the full quit'), 'a bare throw is uncertain, never raw text');
  for (const outcome of [{ kind: 'unsupported' }, { kind: 'unauthorized' }]) assert.ok(fullStopReport(outcome).message.includes('Nothing was stopped'));
});

test('fullStopReport shows bounded safe remaining details, capped at five 160-char lines plus +N more', () => {
  const secrets = ['SECRET_TOKEN', 'SECRET_ADDRESS', 'SECRET_ENDPOINT', 'SECRET_ERROR', 'cancel_token', 'cancel_address'];
  const withSecrets = item => ({ ...item, session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' },
    endpoint: 'SECRET_ENDPOINT', token: 'SECRET_TOKEN' });
  const outcome = { kind: 'incomplete', remaining: 7, remainingItems: [
    withSecrets({ id: 'a'.repeat(64), pid: 9007199254740991, cause: 'no_answer',
      error: "the process under the holder's PID does not match its recorded start time; not killed" }),
    withSecrets({ id: 'holder-b', pid: 102, cause: 'token', error: 'Bearer SECRET_ERROR' }),
    withSecrets({ id: 'holder-c', pid: 103, cause: 'protocol', error: 'the holder still runs after the stop' }),
    withSecrets({ id: 'holder-d', pid: 104, error: 'unknown holder' }),
    withSecrets({ id: 'holder-e', pid: 105, error: 'unknown holder' }),
    withSecrets({ id: 'holder-f', pid: 106, error: 'unknown holder' }),
    withSecrets({ id: 'holder-g', pid: 107, error: 'unknown holder' }),
  ] };
  const { message } = fullStopReport(outcome);
  const lines = message.split('\n');
  assert.ok(lines[0].startsWith('The full quit is incomplete: 7 sessions could not be stopped'), lines[0]);
  const itemLines = lines.slice(1, 6);
  assert.equal(itemLines.length, 5);
  for (const line of itemLines) assert.ok(Array.from(line).length <= 160, line);
  assert.ok(itemLines[0].endsWith('…'), 'an over-long line carries the truncation marker');
  assert.ok(itemLines[1].includes('error=error_redacted'), 'unsafe error text is redacted at this sink');
  assert.equal(lines[6], '+2 more — see shell.log');
  assert.equal(lines.length, 7);
  for (const secret of secrets) assert.equal(message.includes(secret), false, secret);
});

test('fullStopReport falls back to the count alone when no remaining item is usable', () => {
  const outcome = { kind: 'incomplete', remaining: 3, remainingItems: [
    { session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' } },
    { id: 'https://user:SECRET_PW@host.internal/x' }, null,
  ] };
  const { message } = fullStopReport(outcome);
  assert.equal(message, 'The full quit is incomplete: 3 sessions could not be stopped, so the background service keeps running. Werkschaft stays open.');
  assert.equal(message.includes('SECRET'), false);
});

test('fullStopReport distinguishes request-not-sent from uncertain categories, without raw error text', () => {
  const notSent = Object.assign(new Error('SECRET verification blew up at https://SECRET_ENDPOINT/x'),
    { failureCategory: 'request-not-sent' });
  assert.equal(fullStopReport(null, notSent).message,
    'Nothing was stopped: the background service could not be verified before the stop request was sent.');
  assert.equal(fullStopReport({ kind: 'error', failureCategory: 'request-not-sent' }).message,
    'Nothing was stopped: the background service could not be verified before the stop request was sent.');
  for (const category of ['request-failed', 'response-read-failed', 'response-too-large']) {
    const report = fullStopReport({ kind: 'unknown', failureCategory: category });
    assert.ok(report.message.includes('could not confirm the full quit'), category);
    assert.equal(report.message.includes(category), false, 'the dialog stays generic; the log carries the category');
  }
  for (const thrown of [new Error('SECRET plain'), 'SECRET string', { failureCategory: 'SECRET_CATEGORY' }]) {
    const report = fullStopReport(null, thrown);
    assert.ok(report.message.includes('could not confirm the full quit'));
    assert.equal(report.message.includes('SECRET'), false);
  }
  assert.equal(fullStopReport({ kind: 'unknown', failureCategory: 'SECRET_CATEGORY' }).message.includes('SECRET'), false);
});

test('a full quit dialog carries safe remaining details from a raw runtime outcome', async () => {
  const runtime = { runningSessions: async () => 0, fullStop: async () => ({ kind: 'incomplete', remaining: 6, remainingItems: [
    { id: 'holder-a', pid: 201, cause: 'token', error: 'the holder still runs after the stop',
      session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' } },
    { id: 'holder-b', pid: 202, error: 'unknown holder' },
    { id: 'holder-c', pid: 203, error: 'unknown holder' },
    { id: 'holder-d', pid: 204, error: 'unknown holder' },
    { id: 'holder-e', pid: 205, error: 'unknown holder' },
    { id: 'holder-f', pid: 206, error: 'unknown holder' },
  ] }) };
  const c = controller({ runtime });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  const message = c.dialog.shown.at(-1).message;
  assert.ok(message.startsWith('The full quit is incomplete: 6 sessions could not be stopped'));
  assert.ok(message.includes('id=holder-a pid=201 cause=token error=the holder still runs after the stop'));
  assert.ok(message.includes('+1 more — see shell.log'));
  assert.equal(message.includes('SECRET'), false);
  assert.equal(message.includes('cancel_token'), false);
  assert.equal(message.includes('cancel_address'), false);
});

test('outcomes normalize from the shapes a runtime may answer', () => {
  assert.deepEqual(normalizeOutcome(true), { kind: 'stopped' });
  assert.deepEqual(normalizeOutcome('incomplete'), { kind: 'incomplete' });
  assert.deepEqual(normalizeOutcome({ kind: 'incomplete', remaining: 3 }), { kind: 'incomplete', remaining: 3 });
  assert.equal(normalizeOutcome({ outcome: 'stopped', exited: true }).kind, 'stopped');
  assert.deepEqual(normalizeOutcome(undefined), { kind: 'unknown' });
});

test('every window is asked even after one is not ready', async () => {
  const asked = [];
  assert.equal(await every([1, 2, 3], async (w) => { asked.push(w); return w !== 1; }), false);
  assert.deepEqual(asked, [1, 2, 3]);
  assert.equal(await every([1, 2], () => true), true);
  assert.equal(await every([], () => false), true);
  assert.equal(await every([1], () => { throw new Error('x'); }), false);
  assert.equal(await every([1], () => 'yes'), false, 'only true counts');
});

test('a successor background is reported, not hidden', () => {
  assert.ok(successorMessage('0.50.9').includes('new, empty background service (version 0.50.9)'));
  assert.ok(successorMessage('').endsWith('new, empty background service.'));
});

test('the draft check polls until the page answers, within the deadline', async () => {
  const clock = new FakeClock();
  const opts = { timers: clock, now: clock.now };
  assert.equal(await drive(draftReady(dashboard(1), ORIGIN, opts), clock), true);
  assert.equal(await drive(draftReady(dashboard(-1), ORIGIN, opts), clock), false);
  const slow = dashboard(0, [0, 0, 1]);
  const start = clock.time;
  assert.equal(await drive(draftReady(slow, ORIGIN, opts), clock), true);
  assert.equal(clock.time - start, 3 * DRAFT_POLL_MS);
  assert.ok(slow.webContents.scripts[0].includes(JSON.stringify(ORIGIN)), 'the origin is checked in the page');
  const never = dashboard(0, []);
  const begun = clock.time;
  assert.equal(await drive(draftReady(never, ORIGIN, opts), clock), false);
  assert.ok(clock.time - begun >= DRAFT_DEADLINE_MS && clock.time - begun < DRAFT_DEADLINE_MS + 2 * DRAFT_POLL_MS);
  // A renderer that never answers at all times out too.
  const hung = dashboard();
  hung.webContents.evaluate = () => new Promise(() => {});
  assert.equal(await drive(draftReady(hung, ORIGIN, opts), clock), false);
  const thrown = dashboard();
  thrown.webContents.evaluate = async () => { throw new Error('gone'); };
  assert.equal(await drive(draftReady(thrown, ORIGIN, opts), clock), false);
  assert.equal(await draftReady(null, ORIGIN, opts), false);
  assert.equal(await draftReady(dashboard(), '', opts), false);
});

test('close with saved drafts exits without asking', async () => {
  const c = controller({ windows: [dashboard(1), dashboard(1)] });
  assert.equal(await c.run(c.exit.exit(EXIT.CLOSE)), true);
  assert.deepEqual(c.quits, ['quit']);
  assert.equal(c.dialog.shown.length, 0);
  assert.equal(c.exit.isClosing(), true);
});

test('close with an unsaved draft asks; only the Close button proceeds', async () => {
  const windows = [dashboard(1), dashboard(-1)];
  const c = controller({ windows, responses: [0, new Error('no dialog'), 1] });
  assert.equal(await c.run(c.exit.exit()), false);
  const asked = c.dialog.shown[0];
  assert.deepEqual([asked.message, asked.buttons, asked.defaultId, asked.cancelId], [CLOSE_MESSAGE, ['Stay', 'Close'], 0, 0]);
  assert.equal(c.quits.length, 0);
  assert.deepEqual(windows.map(released), [1, 1], 'every document is released');
  assert.equal(c.exit.isClosing(), false);
  assert.ok(windows[0].calls.some(([name]) => name === 'show'), 'the dialog has a visible parent');
  assert.equal(await c.run(c.exit.exit()), false, 'a failed dialog stays');
  assert.equal(await c.run(c.exit.exit()), true);
  assert.deepEqual(c.quits, ['quit']);
});

test('a second exit while one runs is ignored', async () => {
  const c = controller({ windows: [dashboard(-1)], responses: [1] });
  const first = c.exit.exit();
  assert.equal(await c.exit.exit(EXIT.FULL_QUIT), false);
  assert.equal(await c.run(first), true);
});

test('a bundled local page counts as saved; another origin does not', async () => {
  const local = new FakeWindow(new FakeWebContents('file:///app/ui/index.html'));
  const c = controller({ windows: [local], isLocalUrl: (url) => url.startsWith('file:') });
  assert.equal(await c.run(c.exit.exit()), true);
  const foreign = new FakeWindow(new FakeWebContents('https://example.com/'));
  const d = controller({ windows: [foreign], responses: [0] });
  assert.equal(await d.run(d.exit.exit()), false);
  assert.equal(d.dialog.shown.length, 1);
  assert.ok(defaultIsLocalUrl(pathToFileURL(path.join(__dirname, '..', 'ui', 'index.html')).href));
  assert.ok(!defaultIsLocalUrl(pathToFileURL(path.join(__dirname, '..', 'ui-other', 'x.html')).href));
  assert.ok(!defaultIsLocalUrl('http://127.0.0.1/ui/index.html'));
});

test('a full quit without a connection stops nothing and says so', async () => {
  let stops = 0;
  const c = controller({ pin: null, runtime: { fullStop: async () => { stops++; return { kind: 'stopped' }; } } });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(stops, 0);
  assert.equal(c.dialog.shown[0].message, NOT_CONNECTED);
});

test('a full quit with nothing to lose stops, waits for the exit and quits', async () => {
  const calls = [];
  const runtime = {
    runningSessions: async () => 0,
    fullStop: async () => { calls.push('fullStop'); return { kind: 'stopped' }; },
    waitStopped: async (ms) => { calls.push(['waitStopped', ms]); return true; },
    successor: async () => { calls.push('successor'); return null; },
  };
  const c = controller({ runtime });
  const begun = c.clock.time;
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(c.dialog.shown.length, 0);
  assert.deepEqual(calls, ['fullStop', ['waitStopped', 20000], 'successor']);
  assert.ok(c.clock.time - begun >= SUCCESSOR_DELAY_MS);
  assert.deepEqual(c.windows[0].calls.filter(([n]) => n === 'setTitle'), [['setTitle', STOPPING_TITLE]]);
  assert.deepEqual(c.quits, ['quit']);
});

test('a full quit with running sessions asks first; Cancel stops nothing', async () => {
  let stops = 0;
  const runtime = { runningSessions: async () => 2, fullStop: async () => { stops++; return { kind: 'stopped', exited: true, successor: null }; } };
  const c = controller({ runtime, responses: [0, 1] });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.deepEqual(c.dialog.shown[0].buttons, ['Cancel', 'Stop and Quit']);
  assert.ok(c.dialog.shown[0].message.startsWith('2 running sessions'));
  assert.equal(stops, 0);
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(stops, 1);
  // An unreadable count asks too.
  const d = controller({ runtime: { runningSessions: async () => { throw new Error('x'); }, fullStop: async () => true }, responses: [0] });
  assert.equal(await d.run(d.exit.exit(EXIT.FULL_QUIT)), false);
  assert.ok(d.dialog.shown[0].message.includes('could not be counted'));
});

test('a full stop that does not complete keeps the app and restores the title', async () => {
  for (const [fullStop, expected] of [
    [async () => ({ kind: 'incomplete', remaining: 2 }), '2 sessions could not be stopped'],
    [async () => { throw new Error('SECRET_ENDPOINT https://user:SECRET_PW@host.internal/x'); }, 'could not confirm the full quit'],
    [async () => ({ kind: 'stopped', exited: false }), STOPPED_BUT_RUNNING],
  ]) {
    const c = controller({ runtime: { runningSessions: async () => 0, fullStop } });
    assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
    assert.ok(c.dialog.shown.at(-1).message.includes(expected), c.dialog.shown.at(-1).message);
    assert.equal(c.dialog.shown.at(-1).message.includes('SECRET'), false, 'thrown text never reaches the dialog');
    assert.deepEqual(c.windows[0].calls.filter(([n]) => n === 'setTitle').map(([, t]) => t), [STOPPING_TITLE, TITLE]);
    assert.equal(c.quits.length, 0);
    assert.equal(c.exit.isClosing(), false);
  }
  const d = controller({ runtime: { runningSessions: async () => 0, fullStop: async () => ({ kind: 'stopped' }), waitStopped: async () => false } });
  assert.equal(await d.run(d.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(d.dialog.shown[0].message, STOPPED_BUT_RUNNING);
});

test('a successor background is reported and the app still quits', async () => {
  const runtime = { runningSessions: async () => 0, fullStop: async () => ({ kind: 'stopped', exited: true }), successor: async () => ({ version: '0.50.9' }) };
  const titles = [];
  const c = controller({ runtime, setTitle: (t) => titles.push(t) });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(c.dialog.shown[0].type, 'info');
  assert.ok(c.dialog.shown[0].message.includes('(version 0.50.9)'));
  assert.deepEqual(titles, [STOPPING_TITLE], 'the setTitle hook replaces window.setTitle');
});

test('the fallback successor probe stays one short read even when a count rides along', async () => {
  // A runtime that did not probe (successor undefined) carries no
  // trustworthy external-client count: a launcher-recovered successor
  // appearing after +3 s is not waited for, and successor() is read once.
  let c = null;
  let begun = 0;
  let reads = 0;
  const runtime = {
    runningSessions: async () => 0,
    fullStop: async () => ({ kind: 'stopped', exited: true, proxySessions: 2 }),
    successor: async () => { reads++; return c.clock.time - begun >= 3000 ? { version: '0.50.9' } : null; },
  };
  c = controller({ runtime });
  begun = c.clock.time;
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(reads, 1);
  assert.ok(c.clock.time - begun >= SUCCESSOR_DELAY_MS);
  assert.ok(c.clock.time - begun < 3000);
  assert.equal(c.dialog.shown.length, 0);
  assert.deepEqual(c.quits, ['quit']);
});

test('a user quit becomes Close; the app\'s own exit proceeds', async () => {
  const c = controller({ windows: [dashboard(-1)], responses: [0] });
  const event = { prevented: 0, preventDefault() { this.prevented++; } };
  c.exit.onBeforeQuit(event);
  assert.equal(event.prevented, 1);
  assert.equal(c.exit.isClosing(), true);
  await c.run(new Promise((resolve) => { const check = () => (c.exit.isClosing() ? setImmediate(check) : resolve()); check(); }));
  assert.equal(c.dialog.shown[0].message, CLOSE_MESSAGE);
  c.exit.allowQuit();
  c.exit.onBeforeQuit(event);
  assert.equal(event.prevented, 1);
  // Without a quit hook the app exits directly.
  const exits = [];
  const d = createExitController({ app: { exit: (code) => exits.push(code) }, dialog: fakeDialog(), getWindows: () => [], runtime: { pinned: () => PIN } });
  assert.equal(await d.exit(EXIT.CLOSE), true);
  assert.deepEqual(exits, [0]);
});

test('the updater\'s draft hooks ask the page or every window and release on refusal', async () => {
  const ready = controller({ windows: [dashboard(1)] });
  assert.equal(await ready.run(ready.exit.draftReady({ requester: 'page' })), true);
  assert.equal(released(ready.windows[0]), 0);
  const refused = controller({ windows: [dashboard(-1), dashboard(1)] });
  assert.equal(await refused.run(refused.exit.draftReady({ requester: 'page' })), false);
  assert.deepEqual(refused.windows.map(released), [1, 0]);
  assert.equal(await refused.run(refused.exit.draftReady({ requester: 'menu' })), false);
  assert.deepEqual(refused.windows.map(released), [2, 1]);
  refused.exit.releaseDrafts({ requester: 'page' });
  assert.deepEqual(refused.windows.map(released), [3, 1]);
  refused.exit.releaseDrafts({ requester: 'menu' });
  assert.deepEqual(refused.windows.map(released), [4, 2]);
  const unpinned = controller({ windows: [dashboard(-1)], pin: null });
  assert.equal(await unpinned.run(unpinned.exit.draftReady({ requester: 'menu' })), true);
  assert.equal(await unpinned.run(unpinned.exit.draftReady({ requester: 'page' })), false);
});


test('Close and Full quit dialogs receive the native BrowserWindow and complete options', async () => {
  for (const scenario of [
    { kind: EXIT.CLOSE, ready: -1, pin: PIN, message: CLOSE_MESSAGE, buttons: ['Stay', 'Close'] },
    { kind: EXIT.FULL_QUIT, ready: 1, pin: null, message: NOT_CONNECTED, buttons: ['OK'] },
    { kind: EXIT.FULL_QUIT, ready: -1, pin: PIN, message: fullQuitQuestion(2, false), buttons: ['Cancel', 'Stop and Quit'] },
  ]) {
    const window = dashboard(scenario.ready);
    const calls = [];
    const c = controller({ windows: [window], pin: scenario.pin, runtime: { runningSessions: async () => 2 },
      dialog: { async showMessageBox(...args) { calls.push(args); return { response: 0 }; } },
    });
    assert.equal(await c.run(c.exit.exit(scenario.kind)), false);
    assert.equal(calls.length, 1);
    const [parent, options] = calls[0];
    assert.equal(parent, window);
    assert.ok(parent instanceof FakeWindow);
    assert.ok(options.title.length > 0);
    assert.equal(options.message, scenario.message);
    assert.deepEqual(options.buttons, scenario.buttons);
    assert.equal(options.defaultId, 0);
  }
});

test('ordinary Full Quit: a separate unverified remote-lock warning defaults to Cancel; Continue lets fullStop resume and exit', async () => {
  const safe = 'The background has 2 unverified remote lock records whose cleanup cannot be proven.\nProfiles: builder-1.\n\nUnverified remote work may still run.';
  let resumes = 0;
  const runtime = {
    runningSessions: async () => 0,
    fullStop: async (options) => {
      assert.equal(typeof options.confirmRemoteLockRescue, 'function');
      const go = await options.confirmRemoteLockRescue({ message: safe });
      if (!go) return { kind: 'incomplete', remaining: 2 };
      resumes++;
      return { kind: 'stopped', exited: true, successor: null };
    },
  };
  const c = controller({ runtime, responses: [0, 0, 1] });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  const warning = c.dialog.shown[0];
  assert.equal(warning.type, 'warning');
  assert.equal(warning.title, 'Unverified remote jobs detected');
  assert.equal(warning.message, safe);
  assert.deepEqual([...warning.buttons], ['Cancel', 'Continue']);
  assert.equal(warning.defaultId, 0);
  assert.equal(warning.cancelId, 0);
  assert.equal(warning.noLink, true);
  assert.equal(resumes, 0, 'Cancel never resumes the destructive rescue');
  assert.ok(c.dialog.shown[1].message.includes('2 sessions could not be stopped'));
  assert.equal(c.quits.length, 0);
  assert.equal(c.exit.isClosing(), false);
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(resumes, 1);
  assert.deepEqual(c.quits, ['quit']);
  assert.equal(c.dialog.shown[2].title, 'Unverified remote jobs detected');
  // A hostile prompt never leaks raw text into the warning.
  const hostile = controller({ runtime: { runningSessions: async () => 0, fullStop: async options => {
    await options.confirmRemoteLockRescue({ get message() { throw new Error('SECRET_RAW'); } });
    return { kind: 'incomplete', remaining: 1 };
  } }, responses: [0, 0] });
  assert.equal(await hostile.run(hostile.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(hostile.dialog.shown[0].message.includes('SECRET_RAW'), false);
  assert.ok(hostile.dialog.shown[0].message.includes('Unverified remote work may still run.'));
  assert.equal(hostile.dialog.shown[0].message, 'Unverified remote work may still run.');
});

test('forceQuitFailureMessage carries only sanitized reason and survivors, localized', () => {
  const { forceQuitFailureMessage } = require('../electron/close.cjs');
  const en = forceQuitFailureMessage({
    ok: false, sub_reason: 'termination_failed',
    survivors: [
      { pid: 41, image: 'C:\\stage\\ws-mcp.exe' },
      { pid: 'x', image: 'SECRET /evil.exe' },
      { pid: 42, image: 'bad image' },
    ],
  });
  assert.ok(en.includes('could not force-stop'));
  assert.ok(en.includes('Reason: termination_failed'));
  assert.ok(en.includes('• ws-mcp.exe (PID 41)'));
  assert.ok(!en.includes('SECRET') && !en.includes('C:\\stage'));
  const ko = forceQuitFailureMessage({ ok: false, sub_reason: 'bogus SECRET' }, 'ko-KR');
  assert.ok(ko.includes('강제로 종료하지 못했습니다'), ko);
  assert.ok(ko.includes('보고된 종료되지 않은 프로세스가 없습니다'), ko);
  assert.ok(!ko.includes('SECRET'));
  assert.ok(forceQuitFailureMessage(null).includes('No surviving processes were reported.'));
});

test('full quit offers force-stop after a failed graceful stop and exits on confirmation', async () => {
  let forceCalls = 0;
  const c = controller({
    responses: [1],
    runtime: {
      runningSessions: async () => 0,
      fullStop: async () => ({ kind: 'incomplete', remaining: 1 }),
      forceQuitAll: async () => { forceCalls++; return { ok: true }; },
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
  assert.equal(c.dialog.shown.length, 1);
  assert.deepEqual(c.dialog.shown[0].buttons, ['Cancel', 'Force-Stop All ws-mcp']);
  assert.ok(c.dialog.shown[0].message.includes('could not be stopped'));
  assert.ok(c.dialog.shown[0].message.includes('Force-stop every Werkschaft background process'));
});

test('declining the force-stop offer stops nothing more and releases the documents', async () => {
  let forceCalls = 0;
  const c = controller({
    responses: [0],
    runtime: {
      runningSessions: async () => 0,
      fullStop: async () => ({ kind: 'unknown' }),
      forceQuitAll: async () => { forceCalls++; return { ok: true }; },
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(forceCalls, 0, 'declined offer never invokes the helper seam');
  assert.equal(c.quits.length, 0);
  assert.equal(c.exit.isClosing(), false);
  assert.equal(released(c.windows[0]), 1, 'draft guard documents are released on cancellation');
});

test('a refused force-stop reports the sanitized survivors and keeps the app open', async () => {
  const c = controller({
    responses: [1, 0],
    runtime: {
      runningSessions: async () => 0,
      fullStop: async () => { throw new Error('SECRET_RAW_ERROR'); },
      forceQuitAll: async () => ({
        ok: false, sub_reason: 'termination_failed',
        survivors: [{ pid: 77, image: 'C:\\x\\ws-mcp-dashboard.exe' }],
      }),
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(c.quits.length, 0);
  const report = c.dialog.shown[1];
  assert.ok(report.message.includes('could not force-stop'));
  assert.ok(report.message.includes('Reason: termination_failed'));
  assert.ok(report.message.includes('• ws-mcp-dashboard.exe (PID 77)'));
  assert.ok(!JSON.stringify(c.dialog.shown).includes('SECRET_RAW_ERROR'));
  assert.ok(!report.message.includes('C:\\x'));
});

test('a hung graceful stop is bounded by the timer seam; its late settlement cannot duplicate the exit', async () => {
  let resolveStop = null;
  let forceCalls = 0;
  const c = controller({
    responses: [1],
    runtime: {
      runningSessions: async () => 0,
      fullStop: () => new Promise((resolve) => { resolveStop = resolve; }),
      forceQuitAll: async () => { forceCalls++; return { ok: true }; },
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
  // The stalled stop settling late must not stop, force, or quit again.
  resolveStop({ kind: 'stopped', exited: true, successor: null });
  await new Promise((resolve) => setImmediate(resolve));
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
});

// Spins the real event loop until `condition` holds (a mock-recorded
// causal barrier), failing if it never does within a generous turn cap.
async function until(condition, label) {
  for (let i = 0; i < 1000 && !condition(); i++) await tick();
  assert.ok(condition(), label);
}

test('a rescue prompt arriving after the bound is answered Cancel without showing the dialog or resuming', async () => {
  let releaseStall;
  const stall = new Promise((resolve) => { releaseStall = resolve; });
  let lateAnswer = null;
  let resumes = 0;
  let forceCalls = 0;
  const c = controller({
    responses: [1],
    runtime: {
      runningSessions: async () => 0,
      fullStop: async (options) => {
        await stall;
        const go = await options.confirmRemoteLockRescue({ message: 'Unverified remote work may still run.' });
        lateAnswer = go;
        if (go) resumes++;
        return go ? { kind: 'stopped', exited: true, successor: null } : { kind: 'incomplete', remaining: 2 };
      },
      forceQuitAll: async () => { forceCalls++; return { ok: true }; },
    },
  });
  // The bound fires while the stop is stalled before any prompt; the
  // force offer is the only dialog and its confirmation quits.
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
  assert.equal(c.dialog.shown.length, 1);
  assert.deepEqual([...c.dialog.shown[0].buttons], ['Cancel', 'Force-Stop All ws-mcp']);
  assert.equal(lateAnswer, null, 'the stalled stop had not reached the prompt before the bound');
  // Now the stalled stop wakes and asks late: no rescue dialog may be
  // shown and the destructive resume must not happen.
  releaseStall();
  await until(() => lateAnswer !== null, 'the late prompt was answered');
  assert.equal(lateAnswer, false);
  assert.equal(resumes, 0, 'a late prompt never resumes the flagged stop');
  assert.equal(c.dialog.shown.some((options) => options.title === 'Unverified remote jobs detected'), false);
  assert.equal(c.dialog.shown.length, 1, 'no dialog beyond the force offer');
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
});

test('time waiting for the rescue modal does not count toward the bound; the pre-dialog remainder resumes after', async () => {
  let c;
  let scheduled = false;
  let resumes = 0;
  let afterStall = false;
  let forceCalls = 0;
  let releaseDialog;
  let releaseSecondStall;
  const secondStall = new Promise((resolve) => { releaseSecondStall = resolve; });
  const shown = [];
  const dialog = {
    shown,
    async showMessageBox(parent, options) {
      const opts = options || parent;
      shown.push(opts);
      if (opts.title === 'Unverified remote jobs detected') {
        return new Promise((resolve) => { releaseDialog = () => resolve({ response: 1 }); });
      }
      return { response: 1 };
    },
  };
  const runtime = {
    runningSessions: async () => 0,
    fullStop: async (options) => {
      // Burn 100 s of the bound on the request itself (injected clock)
      // before the prompt, leaving FULL_STOP_BOUND_MS - 100000.
      await new Promise((resolve) => { scheduled = true; c.clock.setTimeout(resolve, 100000); });
      const go = await options.confirmRemoteLockRescue({ message: 'Unverified remote work may still run.' });
      if (!go) return { kind: 'incomplete', remaining: 2 };
      resumes++;
      await secondStall;
      afterStall = true;
      return { kind: 'stopped', exited: true, successor: null };
    },
    forceQuitAll: async () => { forceCalls++; return { ok: true }; },
  };
  c = controller({ runtime, dialog });
  let settled = false;
  const promise = c.exit.exit(EXIT.FULL_QUIT);
  promise.then(() => { settled = true; }, () => { settled = true; });
  await until(() => scheduled, 'the pre-prompt request delay was armed');
  c.clock.advance(100000);
  await until(() => shown.length === 1 && typeof releaseDialog === 'function', 'the rescue modal is open');
  assert.equal(shown[0].title, 'Unverified remote jobs detected');
  assert.deepEqual([...shown[0].buttons], ['Cancel', 'Continue']);
  assert.equal(c.clock.pending, 0, 'the bound is paused while the modal is open');
  // Far more than the whole bound passes while the user reads the modal.
  c.clock.advance(FULL_STOP_BOUND_MS * 3);
  assert.equal(settled, false, 'modal time alone cannot time out the stop');
  assert.equal(resumes, 0);
  releaseDialog();
  await until(() => resumes === 1, 'Continue resumed the stop');
  assert.equal(c.clock.pending, 1, 'the bound re-armed after the modal');
  // Only the pre-dialog remainder (bound - 100 s) is left, not a fresh bound.
  c.clock.advance(FULL_STOP_BOUND_MS - 100000 - 1);
  assert.equal(settled, false);
  assert.equal(shown.length, 1, 'no force offer before the remainder expires');
  c.clock.advance(1);
  await until(() => shown.length === 2, 'the force offer followed the resumed bound');
  assert.deepEqual([...shown[1].buttons], ['Cancel', 'Force-Stop All ws-mcp']);
  assert.equal(await c.run(promise), true);
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
  // The resumed stop settling late cannot duplicate the force exit.
  releaseSecondStall();
  await until(() => afterStall, 'the late stop settled');
  await tick();
  assert.equal(forceCalls, 1);
  assert.deepEqual(c.quits, ['quit']);
});

test('force-stop is offered only after the draft-guarded full-quit question', async () => {
  let forceCalls = 0;
  const c = controller({
    windows: [dashboard(-1)],
    responses: [1, 0],
    runtime: {
      runningSessions: async () => 2,
      fullStop: async () => ({ kind: 'incomplete', remaining: 2 }),
      forceQuitAll: async () => { forceCalls++; return { ok: true }; },
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(forceCalls, 0);
  assert.deepEqual(c.dialog.shown[0].buttons, ['Cancel', 'Stop and Quit']);
  assert.ok(c.dialog.shown[0].message.includes('Some changes may not be saved.'));
  assert.deepEqual(c.dialog.shown[1].buttons, ['Cancel', 'Force-Stop All ws-mcp']);
});

test('without a force seam a failed stop keeps the report-only behavior', async () => {
  const c = controller({
    runtime: {
      runningSessions: async () => 0,
      fullStop: async () => ({ kind: 'incomplete', remaining: 3 }),
    },
  });
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(c.dialog.shown.length, 1);
  assert.deepEqual(c.dialog.shown[0].buttons, ['OK']);
  assert.ok(c.dialog.shown[0].message.includes('3 sessions could not be stopped'));
});

// A page that runs the shell's scripts for real, unlike dashboard()'s canned answers.
function livePage({ hook, gate = false, origin = ORIGIN, top = true } = {}) {
  const context = { location: { origin }, document: { documentElement: { inert: false, hasAttribute: name => gate && name === 'data-login-gate' } } };
  if (hook) context.wsNativeCloseReady = hook;
  context.window = context;
  context.top = top ? context : {};
  vm.createContext(context);
  const contents = new FakeWebContents(ORIGIN + '/s/abc');
  contents.evaluate = async script => vm.runInContext(script, context);
  return { window: new FakeWindow(contents), root: context.document.documentElement };
}

test('draftReadyStatus tells an explicit veto from a page that cannot answer', async () => {
  const clock = new FakeClock();
  const status = (page, options = {}) =>
    drive(draftReadyStatus(page.window, ORIGIN, { timeoutMs: 1000, timers: clock, now: clock.now, ...options }), clock);
  for (const [label, page, expected] of [
    ['login gate', livePage({ gate: true, hook: () => assert.fail('asked behind the login gate') }), 'ready'],
    ['resolved true', livePage({ hook: async () => true }), 'ready'],
    ['resolved false', livePage({ hook: async () => false }), 'veto'],
    ['a truthy answer is not true', livePage({ hook: () => 'yes' }), 'veto'],
    ['missing hook', livePage(), 'unavailable'],
    ['wrong origin', livePage({ hook: async () => false, origin: 'http://127.0.0.1:49153' }), 'unavailable'],
    ['subframe', livePage({ hook: async () => false, top: false }), 'unavailable'],
    ['rejected', livePage({ hook: async () => { throw new Error('page bug'); } }), 'unavailable'],
    ['thrown', livePage({ hook: () => { throw new Error('page bug'); } }), 'unavailable'],
    ['dead renderer', { window: Object.assign(dashboard(), { destroyed: true }) }, 'unavailable'],
  ]) assert.equal(await status(page), expected, label);
  assert.equal(await status({ window: null }), 'unavailable');

  const silent = livePage({ hook: () => new Promise(() => {}) });
  const begun = clock.time;
  assert.equal(await status(silent), 'unavailable');
  assert.ok(clock.time - begun >= 1000 && clock.time - begun < 1000 + 2 * DRAFT_POLL_MS, 'bounded by timeoutMs');
  const hung = dashboard();
  hung.webContents.evaluate = () => new Promise(() => {});
  const from = clock.time;
  assert.equal(await status({ window: hung }), 'unavailable');
  assert.equal(clock.time - from, 1000);
});

test('the page is inert from the draft check until it is released', async () => {
  const clock = new FakeClock();
  const page = livePage({ hook: async () => false });
  assert.equal(await drive(draftReadyStatus(page.window, ORIGIN, { timers: clock, now: clock.now }), clock), 'veto');
  assert.equal(page.root.inert, true);
  releaseDocument(page.window);
  await tick();
  assert.equal(page.root.inert, false);
});

test('the controller answers draftReadyStatus for the origin it is given', async () => {
  for (const [answer, expected] of [[1, 'ready'], [-1, 'veto'], [-2, 'unavailable']]) {
    // The daemon already moved: the pin is not the page's origin any more.
    const moved = controller({ windows: [dashboard(answer)], pin: { ...PIN, url: 'http://127.0.0.1:49153/', origin: 'http://127.0.0.1:49153' } });
    assert.equal(await moved.run(moved.exit.draftReadyStatus({ origin: ORIGIN, timeoutMs: 1000 })), expected);
    assert.equal(await moved.run(moved.exit.draftReadyStatus()), 'unavailable', 'the page is not on the pinned origin');
    assert.equal(released(moved.windows[0]), 0, 'the caller releases the page');
  }
  const pinned = controller({ windows: [dashboard(-1)] });
  assert.equal(await pinned.run(pinned.exit.draftReadyStatus()), 'veto', 'the pin is the default origin');
  const slow = controller({ windows: [dashboard(0)] });
  const begun = slow.clock.time;
  assert.equal(await slow.run(slow.exit.draftReadyStatus({ origin: ORIGIN, timeoutMs: 1000 })), 'unavailable');
  assert.ok(slow.clock.time - begun < DRAFT_DEADLINE_MS);
  const local = controller({ windows: [dashboard(-1)], isLocalUrl: () => true });
  assert.equal(await local.run(local.exit.draftReadyStatus({ origin: ORIGIN })), 'ready', 'a local page has no drafts');
  assert.equal(local.windows[0].webContents.scripts.length, 0);
  const gone = controller({ windows: [dashboard(-1)], pin: null });
  assert.equal(await gone.run(gone.exit.draftReadyStatus()), 'unavailable');
});
