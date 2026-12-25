'use strict';
// Help > About: Settings -> About on a healthy dashboard, the packaged notices
// file otherwise, and the macOS About panel options.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { PIN, startApp } = require('./main-harness.cjs');
const { tick } = require('./e1-fakes.cjs');
const { MENU } = require('../electron/tray-menu.cjs');
const { LEGAL_COPYRIGHT } = require('../electron/about.cjs');

test('About on a healthy dashboard reveals the window and opens Settings -> About', async (ctx) => {
  const s = await startApp(ctx);
  s.contents.navigate(PIN + '/');
  s.main.calls.length = 0;
  s.main.loaded.length = 0;
  s.hooks.menuAction(MENU.ABOUT);
  await tick();
  assert.deepEqual(s.main.loaded, [PIN + '/settings?section=about']);
  assert.ok(s.main.calls.some(([name]) => name === 'show'));
  assert.ok(s.main.calls.some(([name]) => name === 'focus'));
  assert.deepEqual(s.openPathCalls, []);
});

test('About without a healthy dashboard opens the packaged notices file', async (ctx) => {
  const s = await startApp(ctx);
  const notices = path.join(s.mainProcess.resourcesPath, 'THIRD_PARTY_NOTICES.md');
  fs.mkdirSync(s.mainProcess.resourcesPath, { recursive: true });
  fs.writeFileSync(notices, '# notices\n');
  s.hooks.state.main.loadFailed = true;
  s.main.loaded.length = 0;
  s.hooks.menuAction(MENU.ABOUT);
  await tick();
  assert.deepEqual(s.openPathCalls, [notices]);
  assert.deepEqual(s.main.loaded, []);
});

test('About before any dashboard connected (no pin) opens the packaged notices file', async (ctx) => {
  const s = await startApp(ctx);
  const notices = path.join(s.mainProcess.resourcesPath, 'THIRD_PARTY_NOTICES.md');
  fs.mkdirSync(s.mainProcess.resourcesPath, { recursive: true });
  fs.writeFileSync(notices, '# notices\n');
  s.hooks.state.pin = null;
  s.main.loaded.length = 0;
  s.hooks.menuAction(MENU.ABOUT);
  await tick();
  assert.deepEqual(s.openPathCalls, [notices]);
  assert.deepEqual(s.main.loaded, []);
});

test('About logs the failure string when shell.openPath cannot open the file', async (ctx) => {
  const s = await startApp(ctx);
  const notices = path.join(s.mainProcess.resourcesPath, 'THIRD_PARTY_NOTICES.md');
  fs.mkdirSync(s.mainProcess.resourcesPath, { recursive: true });
  fs.writeFileSync(notices, '# notices\n');
  s.hooks.state.pin = null;
  s.setOpenPathResult('no handler');
  s.hooks.menuAction(MENU.ABOUT);
  await tick();
  assert.deepEqual(s.openPathCalls, [notices]);
  assert.ok(s.logs.some((line) => line.includes('could not open') && line.includes('no handler')));
});

test('About with no notices file anywhere logs instead of opening', async (ctx) => {
  const s = await startApp(ctx);
  s.hooks.state.main.loadFailed = true;
  s.hooks.menuAction(MENU.ABOUT);
  await tick();
  assert.deepEqual(s.openPathCalls, []);
  assert.ok(s.logs.some((line) => line.includes('THIRD_PARTY_NOTICES.md not found')));
});

test('macOS registers About panel options with copyright and credits; other platforms do not', async (ctx) => {
  const mac = await startApp(ctx, { platform: 'darwin' });
  assert.equal(mac.aboutPanelCalls.length, 1);
  const [options] = mac.aboutPanelCalls;
  assert.equal(options.applicationName, 'Werkschaft');
  assert.equal(options.applicationVersion, '1.0.0');
  assert.equal(options.copyright, LEGAL_COPYRIGHT);
  assert.match(options.credits, /Open Source Licenses/);
  assert.match(options.credits, /THIRD_PARTY_NOTICES\.md/);
  for (const platform of ['win32', 'linux']) {
    const other = await startApp(ctx, { platform });
    assert.deepEqual(other.aboutPanelCalls, [], platform);
  }
});
