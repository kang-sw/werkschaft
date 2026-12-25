'use strict';
// 261224: main-window renderer freeze recovery wired through main.cjs — the
// unresponsive dialog, user-initiated kill, preload-error escalation, tray
// recovery actions, Reopen Window, and the unhealthy CmdOrCtrl+R fallback.
// Timers run on the harness FakeClock; `tick` only drains settled microtasks.
const test = require('node:test');
const assert = require('node:assert/strict');
const { PIN, startApp, crashWindow, leaveDialogs: leaveDialogsOf } = require('./main-harness.cjs');
const { tick } = require('./e1-fakes.cjs');
const { TRAY, MENU } = require('../electron/tray-menu.cjs');
const { UNRESPONSIVE_THRESHOLD_MS: LIMIT } = require('../electron/renderer-recovery.cjs');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');
const { LOCAL_CHANNELS, isConnectUrl } = require('../electron/local-pages.cjs');
const { translate } = require('../electron/i18n.cjs');
const nav = require('../electron/navigation.cjs');

const TITLE = translate('en', 'recovery.unresponsive.title');
const prompts = (s) => s.dialogCalls.filter(([, options]) => options && options.title === TITLE);
const answer = (s, response) => s.respondDialog(async () => ({ response }));

// Counts daemon calls so tests can prove the background service is untouched.
function watchDaemon(s) {
  const calls = { recover: 0, connect: [] };
  const { recover, connect } = s.runtime;
  s.runtime.recover = async (...args) => { calls.recover++; return recover.apply(s.runtime, args); };
  s.runtime.connect = async (intent) => { calls.connect.push(intent); return connect.call(s.runtime, intent); };
  return calls;
}

async function hang(s, window = s.main) {
  window.emit('unresponsive');
  s.clock.advance(LIMIT);
  await tick();
}

// CmdOrCtrl+R on the dashboard's own contents (darwin by default); returns
// how often the main process prevented it.
function pressReload(s, { platform = 'darwin', shift = false } = {}) {
  const mod = platform === 'darwin' ? { meta: true, control: false } : { control: true, meta: false };
  let prevented = 0;
  s.contents.emit('before-input-event', { preventDefault() { prevented++; } }, { type: 'keyDown', key: 'r', ...mod, shift });
  return prevented;
}

test('responsive before the threshold cancels the episode without a dialog', async (ctx) => {
  const s = await startApp(ctx);
  s.main.emit('unresponsive');
  s.clock.advance(LIMIT - 1);
  s.main.emit('responsive');
  s.clock.advance(LIMIT * 3);
  await tick();
  assert.equal(prompts(s).length, 0);
  assert.equal(s.main.kills, 0);
  assert.deepEqual(s.main.reloads, []);
});

test('a sustained hang prompts once; Force Reload kills the renderer and reloads exactly once without a latch count', async (ctx) => {
  const s = await startApp(ctx);
  const daemon = watchDaemon(s);
  answer(s, 1);
  s.main.emit('unresponsive');
  s.clock.advance(LIMIT / 2);
  s.main.emit('unresponsive');
  s.clock.advance(LIMIT / 2);
  s.main.emit('unresponsive');
  await tick();
  const shown = prompts(s);
  assert.equal(shown.length, 1, 'repeated unresponsive events never add dialogs');
  const [parent, options] = shown[0];
  assert.equal(parent, s.main);
  assert.equal(options.type, 'warning');
  assert.equal(options.message, translate('en', 'recovery.unresponsive.message'));
  assert.equal(options.detail, translate('en', 'recovery.unresponsive.detail'));
  assert.deepEqual([...options.buttons], ['Keep Waiting', 'Force Reload', 'Reopen Window']);
  assert.equal(options.defaultId, 0);
  assert.equal(options.cancelId, 0);
  assert.equal(options.noLink, true);
  assert.equal(typeof options.signal?.aborted, 'boolean');
  assert.equal(s.main.kills, 1);
  assert.deepEqual(s.main.reloads, [], 'the reload waits for the fresh renderer');
  crashWindow(s.main, { reason: 'killed', exitCode: 9 });
  assert.deepEqual(s.main.reloads, ['force']);
  assert.equal(s.hooks.state.main.crashes.length, 0);
  // Three user kills inside a minute never latch the crash-recovery card.
  for (let i = 0; i < 2; i++) {
    s.contents.emit('did-navigate', {}, PIN + '/');
    await hang(s);
    crashWindow(s.main, { reason: 'killed', exitCode: 9 });
  }
  assert.equal(prompts(s).length, 3);
  assert.equal(s.main.kills, 3);
  assert.deepEqual(s.main.reloads, ['force', 'force', 'force']);
  assert.equal(s.pages.failure(), null);
  assert.equal(s.hooks.state.main.crashes.length, 0);
  // A real crash afterwards still auto-reloads and counts.
  crashWindow(s.main);
  assert.equal(s.main.reloads.length, 4);
  assert.equal(s.hooks.state.main.crashes.length, 1);
  assert.equal(daemon.recover, 0);
  assert.deepEqual(daemon.connect, []);
});

test('Reopen Window destroys the old window and attaches a fresh one to the live daemon', async (ctx) => {
  const s = await startApp(ctx, { platform: 'win32' });
  const daemon = watchDaemon(s);
  const old = s.main;
  old.bounds = { x: 10, y: 20, width: 900, height: 700 };
  answer(s, 2);
  await hang(s);
  assert.equal(prompts(s).length, 1);
  assert.equal(s.windows.length, 2);
  assert.deepEqual(s.draftReadyCalls, [], 'the dialog choice is consent: no draft guard');
  const fresh = s.windows[1];
  assert.equal(old.destroyed, true);
  assert.ok(old.calls.some(([name]) => name === 'destroy'));
  assert.ok(!old.calls.some(([name]) => name === 'close' || name === 'hide'), 'destroy, never close-to-tray');
  assert.equal(s.hooks.state.main.window, fresh, 'the old closed handler leaves the new host alone');
  assert.deepEqual(fresh.bounds, { x: 10, y: 20, width: 900, height: 700 });
  assert.equal(fresh.loaded.at(-1), PIN + '/');
  assert.ok(fresh.calls.some(([name]) => name === 'show'));
  assert.equal(s.views.length, 2, 'a fresh title strip per window');
  assert.ok(!s.logs.some((line) => /Could not attach the title strip/.test(line)), s.logs.join('\n'));
  assert.equal(daemon.recover, 0);
  assert.deepEqual(daemon.connect, []);
  assert.deepEqual(s.exits, []);
  assert.deepEqual(s.allowQuitCalls, []);
  assert.deepEqual(s.exitCalls, []);
  crashWindow(fresh);
  assert.deepEqual(fresh.reloads, ['force']);
  assert.deepEqual(old.reloads, []);
});

test('Keep Waiting re-arms once, then stays silent until the next unresponsive transition', async (ctx) => {
  const s = await startApp(ctx);
  answer(s, 0);
  await hang(s);
  assert.equal(prompts(s).length, 1);
  s.clock.advance(LIMIT);
  await tick();
  assert.equal(prompts(s).length, 2);
  s.clock.advance(LIMIT * 5);
  await tick();
  assert.equal(prompts(s).length, 2, 'silent after the second Keep Waiting');
  assert.equal(s.main.kills, 0);
  assert.deepEqual(s.main.reloads, []);
  assert.equal(s.windows.length, 1);
  assert.equal(s.main.destroyed, false);
  s.main.emit('responsive');
  await hang(s);
  assert.equal(prompts(s).length, 3);
});

test('responsive while the dialog is open aborts it and a late answer does nothing', async (ctx) => {
  const s = await startApp(ctx);
  let late;
  s.respondDialog(() => new Promise((resolve) => { late = resolve; }));
  await hang(s);
  const [[, options]] = prompts(s);
  assert.equal(options.signal.aborted, false);
  s.main.emit('responsive');
  assert.equal(options.signal.aborted, true);
  late({ response: 1 });
  await tick();
  assert.equal(s.main.kills, 0);
  assert.deepEqual(s.main.reloads, []);
  assert.equal(s.windows.length, 1);
});

test('the user-kill marker is cleared on contents destruction and window close', async (ctx) => {
  for (const boundary of ['destroyed', 'closed']) {
    const s = await startApp(ctx);
    const host = s.hooks.state.main;
    answer(s, 1);
    await hang(s);
    assert.equal(s.main.kills, 1, boundary);
    assert.equal(host.userKill, true);
    if (boundary === 'destroyed') s.contents.emit('destroyed');
    else s.main.emit('closed');
    assert.equal(host.userKill, false, boundary);
    let target = s.main;
    if (boundary === 'closed') {
      s.hooks.menuAction(TRAY.SHOW);
      await s.hooks.waitForConnection();
      target = s.windows[1];
    }
    crashWindow(target);
    assert.deepEqual(target.reloads, ['force'], boundary);
    assert.equal(s.hooks.state.main.crashes.length, 1, boundary);
  }
});

test('preload-error shares the bounded retry and escalates to the crash-recovery card', async (ctx) => {
  const s = await startApp(ctx);
  const fail = () => s.contents.emit('preload-error', {}, '/preload.cjs', new Error('preload boom'));
  fail();
  fail();
  assert.deepEqual(s.main.reloads, ['force', 'force']);
  assert.equal(s.pages.failure(), null);
  fail();
  assert.equal(s.pages.failure().kind, 'renderer-crash-loop');
  assert.ok(isConnectUrl(s.contents.getURL()));
  assert.equal(s.main.reloads.length, 2);

  // The ring is shared with render-process-gone.
  const mixed = await startApp(ctx);
  crashWindow(mixed.main);
  mixed.contents.emit('preload-error', {}, '/preload.cjs', new Error('preload boom'));
  assert.equal(mixed.pages.failure(), null);
  mixed.contents.emit('preload-error', {}, '/preload.cjs', new Error('preload boom'));
  assert.equal(mixed.pages.failure().kind, 'renderer-crash-loop');

  // On a local page it reloads twice, then stops.
  const local = await startApp(ctx);
  local.contents.navigate(nav.localView(nav.CONNECT_VIEW));
  for (let i = 0; i < 3; i++) local.contents.emit('preload-error', {}, '/local-preload.cjs', new Error('boom'));
  assert.deepEqual(local.main.reloads, ['normal', 'normal']);
  assert.equal(local.pages.failure(), null);
});

test('tray Force Reload and Reopen Window recover without exiting or touching the daemon', async (ctx) => {
  for (const platform of ['darwin', 'win32']) {
    const s = await startApp(ctx, { platform });
    const daemon = watchDaemon(s);
    const quiet = () => {
      assert.deepEqual(s.exits, [], platform);
      assert.deepEqual(s.allowQuitCalls, [], platform);
      assert.deepEqual(s.exitCalls, [], platform);
      assert.equal(daemon.recover, 0, platform);
    };
    // Healthy (8149): the shared guard path asks the page for its drafts
    // (ready here), then force-reloads; no kill, no dialog.
    s.hooks.menuAction(TRAY.FORCE_RELOAD);
    assert.ok(s.main.calls.some(([name]) => name === 'show'), 'the window is revealed');
    assert.deepEqual(s.draftReadyCalls.map((options) => options.requester), ['page'], platform);
    await tick();
    assert.deepEqual(s.main.reloads, ['force'], platform);
    assert.equal(s.main.kills, 0);
    assert.equal(s.dialogCalls.length, 0);
    assert.deepEqual(s.contents.scripts, []);
    quiet();
    s.draftReadyCalls.length = 0;
    // Unhealthy: kill the hung renderer, still without any renderer query.
    s.main.emit('unresponsive');
    s.hooks.menuAction(TRAY.FORCE_RELOAD);
    assert.equal(s.main.kills, 1, platform);
    assert.deepEqual(s.contents.scripts, []);
    assert.deepEqual(s.draftReadyCalls, [], platform);
    assert.deepEqual(s.contents.sent.filter(([channel]) => /draft/i.test(channel)), []);
    s.clock.advance(LIMIT * 3);
    await tick();
    assert.equal(s.dialogCalls.length, 0, 'the tray choice cancels the pending prompt');
    crashWindow(s.main);
    assert.deepEqual(s.main.reloads, ['force', 'force']);
    quiet();
    // Reopen Window (still unhealthy: the reload has not committed).
    s.hooks.menuAction(TRAY.REOPEN_WINDOW);
    assert.equal(s.windows.length, 2, platform);
    assert.deepEqual(s.draftReadyCalls, [], platform);
    assert.equal(s.main.destroyed, true);
    assert.equal(s.windows[1].loaded.at(-1), PIN + '/');
    assert.deepEqual(daemon.connect, []);
    quiet();
    // Without a live main window both actions only restore one.
    s.windows[1].destroy();
    assert.equal(s.hooks.state.main, null);
    s.hooks.menuAction(TRAY.FORCE_RELOAD);
    await s.hooks.waitForConnection();
    assert.equal(s.windows.length, 3, platform);
    assert.deepEqual(daemon.connect, ['connect']);
    quiet();
  }
});

test('CmdOrCtrl+R and CmdOrCtrl+Shift+R recover an unhealthy dashboard in the main process', async (ctx) => {
  for (const platform of ['darwin', 'win32']) {
    const mod = platform === 'darwin' ? { meta: true, control: false } : { control: true, meta: false };
    for (const shift of [false, true]) {
      const press = (s) => {
        let prevented = 0;
        s.contents.emit('before-input-event', { preventDefault() { prevented++; } }, { type: 'keyDown', key: 'r', ...mod, shift });
        return prevented;
      };
      const label = `${platform} shift=${shift}`;

      const hung = await startApp(ctx, { platform });
      hung.main.emit('unresponsive');
      assert.equal(press(hung), 1, label);
      assert.equal(hung.main.kills, 1, label);
      crashWindow(hung.main);
      assert.deepEqual(hung.main.reloads, ['force'], label);
      assert.equal(hung.hooks.state.main.crashes.length, 0, label);

      const gone = await startApp(ctx, { platform });
      crashWindow(gone.main);
      assert.deepEqual(gone.main.reloads, ['force']);
      assert.equal(press(gone), 1, label);
      assert.deepEqual(gone.main.reloads, ['force', 'force'], label);
      assert.equal(gone.main.kills, 0);

      const card = await startApp(ctx, { platform });
      for (let i = 0; i < 3; i++) crashWindow(card.main);
      assert.equal(card.pages.failure().kind, 'renderer-crash-loop');
      assert.equal(press(card), 1, label);
      assert.equal(card.pages.failure(), null, label);
      await card.hooks.waitForConnection();
      assert.equal(card.main.loaded.at(-1), PIN + '/', label);
      assert.equal(card.main.kills, 0);
    }

    // Healthy: plain CmdOrCtrl+R on a nested frame still reaches card routing.
    const healthy = await startApp(ctx, { platform });
    const wc = healthy.contents;
    const child = { url: PIN + '/s/demo?frame=1', origin: PIN, parent: wc.mainFrame };
    wc.focusedFrame = { url: PIN + '/s/demo?frame=1', origin: PIN, parent: child };
    let prevented = 0;
    wc.emit('before-input-event', { preventDefault() { prevented++; } }, { type: 'keyDown', key: 'r', ...mod });
    assert.equal(prevented, 1, platform);
    assert.equal(wc.sentOn(DASHBOARD.CARD_RELOAD).length, 1, platform);
    assert.equal(healthy.main.kills, 0);
    assert.deepEqual(healthy.main.reloads, []);
    assert.equal(wc.sentOn(LOCAL_CHANNELS.RECOVERY).length, 0);
  }
});

test('the reload menu recovers an unhealthy dashboard even when a card is focused', async (ctx) => {
  const s = await startApp(ctx);
  let cardReloads = 0;
  s.hooks.state.main.cards.focused = { isDestroyed: () => false, reload: () => cardReloads++, reloadIgnoringCache: () => cardReloads++ };
  s.main.emit('unresponsive');
  s.hooks.menuAction(MENU.RELOAD, s.main);
  assert.equal(s.main.kills, 1);
  assert.equal(cardReloads, 0);
  crashWindow(s.main);
  s.contents.emit('did-navigate', {}, PIN + '/');
  s.hooks.menuAction(MENU.FORCE_RELOAD, s.main);
  assert.equal(cardReloads, 1, 'healthy again: card routing');
});

test('secondary-window hangs and preload errors stay log-only', async (ctx) => {
  const s = await startApp(ctx);
  s.main.openHandler({ url: PIN + '/s/a' });
  const secondary = s.windows[1];
  await hang(s, secondary);
  s.clock.advance(LIMIT * 3);
  await tick();
  assert.equal(prompts(s).length, 0);
  secondary.webContents.emit('preload-error', {}, '/preload.cjs', new Error('boom'));
  assert.deepEqual(secondary.reloads, []);
  assert.equal(secondary.kills, 0);
  assert.deepEqual(s.main.reloads, []);
});

test('healthy tray Reopen Window asks the draft guard once and reopens after it answers', async (ctx) => {
  const s = await startApp(ctx, { platform: 'win32' });
  const daemon = watchDaemon(s);
  const old = s.main;
  let release;
  s.answerDrafts(() => new Promise((resolve) => { release = resolve; }));
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  // The options object comes from the vm realm: compare its field.
  assert.deepEqual(s.draftReadyCalls.map((options) => options.requester), ['page'], 'a second click while pending does nothing');
  assert.equal(s.windows.length, 1, 'nothing reopens before the guard answers');
  assert.equal(old.destroyed, false);
  release(true);
  await tick();
  assert.equal(s.windows.length, 2, 'exactly one new window');
  assert.equal(old.destroyed, true);
  assert.equal(s.hooks.state.main.window, s.windows[1]);
  assert.equal(s.windows[1].loaded.at(-1), PIN + '/');
  assert.equal(s.draftReadyCalls.length, 1);
  assert.deepEqual(daemon.connect, []);
  assert.equal(daemon.recover, 0);
  assert.deepEqual(s.exitCalls, []);
});

test('a healthy Reopen Window with unsaved drafts asks Leave/Stay; Stay keeps the live window unless it turned unhealthy', async (ctx) => {
  const s = await startApp(ctx);
  const old = s.main;
  const leaveDialogs = () => leaveDialogsOf(s);
  s.answerDrafts(async () => false);
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  await tick();
  assert.equal(leaveDialogs().length, 1, 'never a silent cancel (8151)');
  assert.equal(s.windows.length, 1);
  assert.equal(old.destroyed, false);
  assert.equal(s.hooks.state.main.window, old);
  assert.equal(s.logs.filter((line) => /reopen cancelled \(stay\)/.test(line)).length, 1, s.logs.join('\n'));
  assert.ok(old.calls.some(([name]) => name === 'show'), 'the live page is revealed');
  assert.deepEqual(s.releaseDraftsCalls.map((options) => options.requester), ['page'], 'not left inert');

  s.answerDrafts(async () => { throw new Error('guard failed'); });
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  await tick();
  assert.equal(leaveDialogs().length, 2, 'a failing guard asks as well');
  assert.equal(s.windows.length, 1);
  assert.equal(old.destroyed, false);
  assert.equal(s.draftReadyCalls.length, 2);
  assert.equal(s.releaseDraftsCalls.length, 2);

  // Hung while the guard was asked: the user's request is consent.
  let release;
  s.answerDrafts(() => new Promise((resolve) => { release = resolve; }));
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  old.emit('unresponsive');
  release(false);
  await tick();
  assert.equal(s.draftReadyCalls.length, 3);
  assert.equal(leaveDialogs().length, 2, 'the unhealthy hand-off never asks');
  assert.equal(s.windows.length, 2);
  assert.equal(old.destroyed, true);
});

test('a healthy Reopen Window from the tray reveals the hidden main window before asking Leave/Stay', async (ctx) => {
  // darwin with a tray hides on close; win32 without a tray minimizes. A
  // darwin sheet parented to a hidden window would never show.
  for (const [platform, trayPresent, closeStep] of [['darwin', true, 'hide'], ['win32', false, 'minimize']]) {
    let s;
    s = await startApp(ctx, { platform, trayPresent, dialogResponder: async () => { s.main.calls.push(['dialog']); return { response: 0 }; } });
    s.main.emit('close', { preventDefault() {} });
    assert.equal(s.main.calls.at(-1)[0], closeStep, platform);
    s.main.calls.length = 0;
    if (closeStep === 'minimize') s.main.minimized = true;
    s.answerDrafts(async () => false);
    s.hooks.menuAction(TRAY.REOPEN_WINDOW);
    await tick();
    const order = s.main.calls.map(([name]) => name);
    assert.equal(leaveDialogsOf(s).length, 1, platform);
    assert.ok(order.indexOf('show') >= 0 && order.indexOf('show') < order.indexOf('dialog'), `${platform}: ${order}`);
    if (closeStep === 'minimize') assert.ok(order.indexOf('restore') >= 0 && order.indexOf('restore') < order.indexOf('show'), `${platform}: ${order}`);
    // Stay: the window stays revealed; no second reveal after the answer.
    assert.equal(order.filter((name) => name === 'show').length, 1, `${platform}: ${order}`);
    assert.equal(s.windows.length, 1);
  }
});

test('Leave on a healthy Reopen Window with unsaved drafts reopens once', async (ctx) => {
  const s = await startApp(ctx, { dialogResponder: async () => ({ response: 1 }) });
  const old = s.main;
  s.answerDrafts(async () => false);
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  await tick();
  assert.equal(s.dialogCalls.length, 1);
  assert.equal(s.windows.length, 2);
  assert.equal(old.destroyed, true);
  assert.equal(s.hooks.state.main.window, s.windows[1]);
  assert.deepEqual(s.releaseDraftsCalls, []);
  assert.deepEqual(s.exitCalls, []);
});

test('healthy tray Force Reload with unsaved drafts asks; Leave force-reloads without a second dialog, Stay keeps the page', async (ctx) => {
  const s = await startApp(ctx, { dialogResponder: async () => ({ response: 1 }) });
  s.answerDrafts(async () => false);
  s.hooks.menuAction(TRAY.FORCE_RELOAD);
  await tick();
  assert.equal(s.dialogCalls.length, 1);
  assert.deepEqual(s.main.reloads, ['force']);
  let proceeded = 0;
  s.contents.emit('will-prevent-unload', { preventDefault() { proceeded++; } });
  assert.equal(proceeded, 1);
  assert.equal(s.syncDialogCalls.length, 0);

  answer(s, 0);
  s.hooks.menuAction(TRAY.FORCE_RELOAD);
  await tick();
  assert.equal(s.dialogCalls.length, 2);
  assert.deepEqual(s.main.reloads, ['force']);
  assert.equal(s.releaseDraftsCalls.length, 1);
  assert.equal(s.main.kills, 0);
});

test('Reopen Window on an unhealthy dashboard never asks the draft guard and keeps the normal geometry', async (ctx) => {
  const s = await startApp(ctx);
  const old = s.main;
  old.bounds = { x: 0, y: 0, width: 1920, height: 1080 };
  old.normalBounds = { x: 40, y: 50, width: 1000, height: 700 };
  old.maximized = true;
  old.fullScreen = true;
  old.emit('unresponsive');
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  assert.deepEqual(s.draftReadyCalls, []);
  assert.equal(s.windows.length, 2);
  const fresh = s.windows[1];
  assert.equal(old.destroyed, true);
  assert.deepEqual(fresh.bounds, { x: 40, y: 50, width: 1000, height: 700 });
  assert.equal(fresh.maximized, true);
  assert.equal(fresh.fullScreen, true);
});

test('a natural renderer loss cancels an armed unresponsive watch and aborts an open dialog', async (ctx) => {
  const s = await startApp(ctx);
  s.main.emit('unresponsive');
  s.clock.advance(LIMIT - 1);
  crashWindow(s.main);
  s.clock.advance(LIMIT * 3);
  await tick();
  assert.equal(prompts(s).length, 0);
  assert.equal(s.main.kills, 0);
  assert.deepEqual(s.main.reloads, ['force'], 'only the crash recovery reload');

  const open = await startApp(ctx);
  let late;
  open.respondDialog(() => new Promise((resolve) => { late = resolve; }));
  await hang(open);
  const [[, options]] = prompts(open);
  assert.equal(options.signal.aborted, false);
  crashWindow(open.main);
  assert.equal(options.signal.aborted, true);
  assert.deepEqual(open.main.reloads, ['force']);
  late({ response: 1 });
  await tick();
  open.clock.advance(LIMIT * 3);
  await tick();
  assert.equal(prompts(open).length, 1);
  assert.equal(open.main.kills, 0);
  assert.deepEqual(open.main.reloads, ['force'], 'the late Force Reload answer does nothing');
  assert.equal(open.windows.length, 1);
});

test('plain CmdOrCtrl+R is not intercepted once a stall clears; a load failure stays intercepted until a real commit', async (ctx) => {
  const s = await startApp(ctx);
  s.main.emit('unresponsive');
  s.main.emit('responsive');
  assert.equal(pressReload(s), 0, 'healthy depth-0 dashboard keeps native handling');
  assert.equal(s.main.kills, 0);
  assert.deepEqual(s.main.reloads, []);
  assert.equal(s.contents.sentOn(DASHBOARD.CARD_RELOAD).length, 0);

  s.contents.emit('did-fail-load', {}, -105, 'ERR_NAME_NOT_RESOLVED', PIN + '/', true);
  // Electron finishes the committed error page right after the failure.
  s.contents.emit('did-finish-load');
  assert.equal(s.hooks.state.main.loadFailed, true);
  assert.equal(pressReload(s), 1, 'still unhealthy: the main process recovers');
  assert.equal(s.main.kills, 0, 'a load failure is recovered, never killed');
  await s.hooks.waitForConnection();
  assert.equal(s.contents.sentOn(DASHBOARD.CARD_RELOAD).length, 0);
  s.contents.emit('did-navigate', {}, PIN + '/');
  assert.equal(s.hooks.state.main.loadFailed, false);
  assert.equal(pressReload(s), 0);
  assert.equal(s.main.kills, 0);
});

test('a failing forced kill clears the user-kill marker and recovers exactly once', async (ctx) => {
  const s = await startApp(ctx);
  s.main.killError = new Error('no renderer');
  s.main.emit('unresponsive');
  s.hooks.menuAction(TRAY.FORCE_RELOAD);
  assert.equal(s.main.kills, 1);
  assert.equal(s.hooks.state.main.userKill, false);
  assert.deepEqual(s.main.reloads, ['force']);
  assert.ok(s.logs.some((line) => /Could not stop the renderer/.test(line)), s.logs.join('\n'));
  assert.equal(s.hooks.state.main.crashes.length, 0);
  crashWindow(s.main);
  assert.deepEqual(s.main.reloads, ['force', 'force']);
  assert.equal(s.hooks.state.main.crashes.length, 1, 'a later real crash counts');
});

test('a user kill on a local page or the crash-recovery card retries the connection without a latch count', async (ctx) => {
  const local = await startApp(ctx);
  const localDaemon = watchDaemon(local);
  local.contents.navigate(nav.localView(nav.CONNECT_VIEW));
  const loads = local.main.loaded.length;
  local.main.emit('unresponsive');
  local.hooks.menuAction(TRAY.FORCE_RELOAD);
  assert.equal(local.main.kills, 1);
  crashWindow(local.main, { reason: 'killed', exitCode: 9 });
  await local.hooks.waitForConnection();
  assert.deepEqual(localDaemon.connect, ['connect']);
  assert.equal(local.main.loaded.length, loads + 1);
  assert.equal(local.main.loaded.at(-1), PIN + '/');
  assert.deepEqual(local.main.reloads, []);
  assert.equal(local.hooks.state.main.crashes.length, 0);

  const card = await startApp(ctx);
  const cardDaemon = watchDaemon(card);
  for (let i = 0; i < 3; i++) crashWindow(card.main);
  assert.equal(card.pages.failure().kind, 'renderer-crash-loop');
  card.main.emit('unresponsive');
  card.hooks.menuAction(TRAY.FORCE_RELOAD);
  assert.equal(card.main.kills, 1);
  crashWindow(card.main, { reason: 'killed', exitCode: 9 });
  await card.hooks.waitForConnection();
  assert.equal(card.hooks.state.main.crashRecovery, null);
  assert.equal(card.pages.failure(), null);
  assert.deepEqual(cardDaemon.connect, ['connect']);
  assert.equal(card.main.loaded.at(-1), PIN + '/');
  assert.equal(card.hooks.state.main.crashes.length, 0, 'the user kill adds no latch entry');
  crashWindow(card.main);
  assert.equal(card.hooks.state.main.crashes.length, 1);
  assert.equal(card.pages.failure(), null, 'one real crash does not re-latch');
  assert.equal(cardDaemon.recover, 0);
});

test('Reopen Window from the latched crash-recovery card clears it and attaches one fresh window to the pin', async (ctx) => {
  const s = await startApp(ctx, { platform: 'win32' });
  const daemon = watchDaemon(s);
  for (let i = 0; i < 3; i++) crashWindow(s.main);
  assert.equal(s.pages.failure().kind, 'renderer-crash-loop');
  assert.equal(s.cardInstances.length, 1);
  assert.equal(s.views.length, 1);
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  assert.deepEqual(s.draftReadyCalls, []);
  assert.equal(s.windows.length, 2);
  const fresh = s.windows[1];
  assert.equal(s.hooks.state.main.window, fresh);
  assert.equal(s.hooks.state.main.crashRecovery, null);
  assert.equal(s.pages.failure(), null);
  assert.equal(fresh.loaded.at(-1), PIN + '/');
  assert.equal(s.cardInstances.length, 2, 'exactly one BrowserCards for the new window');
  assert.equal(s.views.length, 2, 'exactly one title strip for the new window');
  assert.deepEqual(daemon.connect, []);
  assert.equal(daemon.recover, 0);
});
