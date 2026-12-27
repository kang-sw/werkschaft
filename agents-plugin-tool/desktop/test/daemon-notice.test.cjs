'use strict';
// electron/daemon-notice.cjs: the fallback/refusal toast evaluated in the
// dashboard. The vm tests run everywhere; the Chromium half (ported from
// scripts/test-daemon-notice.cjs) runs when WS_PLAYWRIGHT_MODULE is set.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pathToFileURL } = require('node:url');
const { DAEMON_NOTICE_SOURCE, daemonNoticeScript, showDaemonNotice } = require('../electron/daemon-notice.cjs');
const { FakeWebContents } = require('./e1-fakes.cjs');

const desktop = path.resolve(__dirname, '..');
const assets = path.resolve(desktop, '../internal/wsdashboard/assets');
const ORIGIN = 'http://127.0.0.1:49152';

// A page context: top frame or not, an origin, and a WsToast that records.
function page({ origin = ORIGIN, top = true, toast = true, update = null } = {}) {
  const shown = [];
  const ctx = { location: { origin }, JSON };
  ctx.window = ctx;
  ctx.top = top ? ctx : {};
  if (toast) {
    ctx.WsToast = {
      show(text, options) {
        const notice = { text, options, closed: false, close() { this.closed = true; } };
        shown.push(notice);
        return notice;
      },
    };
  }
  if (update) ctx.werkschaftDesktop = { update };
  vm.createContext(ctx);
  return { ctx, shown, run: (script) => vm.runInContext(script, ctx) };
}

test('the page function is the Tauri daemon-notice.js verbatim', () => {
  const original = path.join(desktop, 'src', 'daemon-notice.js');
  if (!fs.existsSync(original)) return;
  // Same code; the comments are not carried over.
  const squash = (text) => text.replace(/^\s*\/\/.*$/gm, '').replace(/\s+/g, ' ').replace(/;\s*$/, '').trim();
  assert.equal(squash(DAEMON_NOTICE_SOURCE), squash(fs.readFileSync(original, 'utf8')));
});

test('arguments are JSON literals, never code', () => {
  const script = daemonNoticeScript(ORIGIN, '"); alert(1); ("', 'yes');
  assert.ok(script.endsWith(`(${JSON.stringify(ORIGIN)}, ${JSON.stringify('"); alert(1); ("')}, true)`));
  const p = page();
  assert.equal(p.run(script), 1);
  assert.equal(p.shown[0].text, '"); alert(1); ("');
  assert.ok(daemonNoticeScript(null, undefined, 0).endsWith('("", "", false)'));
});

test('only the pinned dashboard top frame with WsToast shows it', () => {
  assert.equal(page({ top: false }).run(daemonNoticeScript(ORIGIN, 'x', false)), 0, 'subframe denied');
  assert.equal(page({ origin: 'http://127.0.0.1:49153' }).run(daemonNoticeScript(ORIGIN, 'x', false)), 0, 'other origin denied');
  assert.equal(page({ toast: false }).run(daemonNoticeScript(ORIGIN, 'x', false)), 0, 'no WsToast');
  const broken = page();
  broken.ctx.WsToast.show = () => null;
  assert.equal(broken.run(daemonNoticeScript(ORIGIN, 'x', false)), 0, 'a toast that did not open');
});

test('a notice replaces the earlier one; a fallback is sticky with the update action', () => {
  const checks = [];
  const p = page();
  assert.equal(p.run(daemonNoticeScript(ORIGIN, 'refused', false)), 1);
  assert.equal(JSON.stringify(p.shown[0].options), '{"kind":"warn"}');
  assert.equal(p.run(daemonNoticeScript(ORIGIN, 'Running on Safe Fallback v0.52.0', true)), 1);
  assert.equal(p.shown[0].closed, true, 'the earlier notice is closed');
  const fallback = p.shown[1].options;
  assert.deepEqual([fallback.kind, fallback.sticky, fallback.dismiss, fallback.actions.length], ['warn', true, 'Dismiss', 0]);
  p.ctx.werkschaftDesktop = { update: { check: () => checks.push(1) } };
  assert.equal(p.run(daemonNoticeScript(ORIGIN, 'Running on Safe Fallback v0.52.0', true)), 1);
  const action = p.shown[2].options.actions[0];
  assert.equal(action.label, 'Check for Updates');
  action.run();
  assert.deepEqual(checks, [1]);
});

test('showDaemonNotice evaluates the script and answers whether it showed', async () => {
  const contents = new FakeWebContents(ORIGIN + '/');
  const p = page();
  contents.evaluate = async (script) => p.run(script);
  assert.equal(await showDaemonNotice(contents, ORIGIN, 'refused', false), true);
  assert.equal(contents.scripts[0], daemonNoticeScript(ORIGIN, 'refused', false));
  contents.evaluate = async () => 0;
  assert.equal(await showDaemonNotice(contents, ORIGIN, 'x', true), false);
  contents.evaluate = async () => { throw new Error('navigated'); };
  assert.equal(await showDaemonNotice(contents, ORIGIN, 'x', true), false);
  assert.equal(await showDaemonNotice(contents, '', 'x', true), false);
  assert.equal(await showDaemonNotice(contents, ORIGIN, '', true), false);
  assert.equal(await showDaemonNotice(null, ORIGIN, 'x', true), false);
  contents.destroyed = true;
  assert.equal(await showDaemonNotice(contents, ORIGIN, 'x', true), false);
});

const modulePath = process.env.WS_PLAYWRIGHT_MODULE;
test('in Chromium: the toast reaches only the dashboard and keeps its document', {
  skip: !modulePath && 'Set WS_PLAYWRIGHT_MODULE to run Chromium',
}, async () => {
  const { chromium } = require(modulePath);
  const browser = await chromium.launch({ headless: true });
  const message = 'No healthy replacement was found. Keeping the current connection.';
  const invoke = (frame, pin, reason, fallback = false) => frame.evaluate(daemonNoticeScript(pin, reason, fallback));
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    await tab.route(ORIGIN + '/**', (route) => route.fulfill({
      contentType: 'text/html',
      body: route.request().isNavigationRequest() && route.request().url() === ORIGIN + '/'
        ? '<!doctype html><html><body><input id="draft" aria-label="Draft"><iframe name="child" src="/frame" hidden></iframe>'
        : '<!doctype html><body>',
    }));
    await tab.goto(ORIGIN);
    await tab.locator('#draft').fill('Retained draft');
    const child = tab.frame({ name: 'child' });
    assert.equal(await invoke(tab, ORIGIN, message), 0, 'no WsToast yet');
    await tab.addScriptTag({ path: path.join(assets, 'toast.js') });
    await child.addScriptTag({ path: path.join(assets, 'toast.js') });
    assert.equal(await invoke(child, ORIGIN, message), 0, 'subframe denied');
    assert.equal(await invoke(tab, 'http://127.0.0.1:49153', message), 0, 'other origin denied');
    assert.equal(await invoke(tab, ORIGIN, message), 1);
    const toast = tab.locator('#wstoasts .wstoast.warn');
    assert.equal(await toast.textContent(), message);
    assert.equal(await tab.locator('#draft').inputValue(), 'Retained draft');
    assert.equal(await invoke(tab, ORIGIN, '<b>New warning</b>'), 1);
    assert.equal(await toast.count(), 1);
    assert.equal(await toast.locator('b').count(), 0, 'text, not markup');
    const fallback = 'Running on Safe Fallback v0.52.0';
    assert.equal(await invoke(tab, ORIGIN, fallback, true), 1);
    assert.equal(await toast.locator('.wst-x').count(), 1, 'fallback is dismissible');
    assert.equal(await toast.locator('.wst-act').count(), 0, 'no bridge, no update action');
    await tab.evaluate(() => { window.werkschaftDesktop = { update: { check() { window.__checked = 1; } } }; });
    assert.equal(await invoke(tab, ORIGIN, fallback, true), 1);
    await toast.locator('.wst-act').click();
    assert.equal(await tab.evaluate(() => window.__checked), 1);
    assert.equal(await toast.count(), 0, 'the action closes the notice');
    for (const [file, heading] of [['index', 'Connecting to your dashboard…'], ['python-missing', 'Python 3 is required']]) {
      await tab.goto(pathToFileURL(path.join(desktop, 'ui', file + '.html')).href);
      assert.equal(await tab.locator('h1').innerText(), heading);
    }
    await tab.close();
  } finally {
    await browser.close();
  }
});
