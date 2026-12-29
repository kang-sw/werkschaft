'use strict';
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { createScenarioFixture } = require('./usage-popover-fixture.cjs');
const url = process.argv[2] + '/s/livesession';
const key = 'ws_dashboard_hb_style';
const option = id => '[data-appearance-badge-style="' + id + '"]';
const frame = async (page, selector) => (await page.locator(selector).elementHandle()).contentFrame();
const expectStyle = (scope, id) => scope.locator('html[data-hb-style="' + id + '"]').waitFor({state: 'attached'});

async function open(page) {
  await page.goto(url);
  console.log('Opening session, Messenger and Settings');
  const session = await frame(page, 'iframe.sframe.on');
  await session.locator('#ctext').waitFor({state: 'attached'});
  assert.equal(await session.locator('#composer-harness .hud-emblem').count(), 1, 'hosted composer');
  console.log('Hosted session mounted');
  await page.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
  await page.evaluate(() => window.WsCompanionMessenger.open());
  const brain = await frame(page, 'iframe.ws-cm-frame');
  await brain.locator('#ctext').waitFor({state: 'attached'});
  await page.locator('a.settings-page-link').first().evaluate(a => a.click());
  const settings = await frame(page, '#workflow-settings-card > iframe');
  await settings.locator('[data-settings-section="appearance"]').click();
  await settings.locator(option('s7')).waitFor();
  return { session, settings, brain };
}

async function appearance(scope, selector) {
  const handle = await scope.waitForFunction(sel => {
    const node = document.querySelector(sel);
    if (!(node instanceof Element) || !node.isConnected) return false;
    const s = getComputedStyle(node);
    return { bg: s.backgroundColor, ink: s.color, image: s.backgroundImage, shadow: s.boxShadow,
      opacity: s.opacity, label: getComputedStyle(node, '::before').content };
  }, selector);
  return handle.jsonValue();
}

async function verifyBridge(page, denied) {
  const { session, settings, brain } = await open(page);
  const documents = [page, session, settings, brain];
  const expectAll = async id => {
    await Promise.all(documents.map(doc => expectStyle(doc, id)));
    assert.equal(await settings.locator('[data-appearance-badge-style][aria-pressed=true]').getAttribute('data-appearance-badge-style'), id);
  };
  console.log('Checking all four documents', {denied});
  await expectAll('s7');
  assert.equal(await settings.locator('[data-appearance-badge-style]').count(), 8);
  const rail = '.rail .hb[data-h]';
  const hud = '#composer-harness .hud-emblem';
  assert.match((await appearance(page, rail)).image, /linear-gradient/);
  const previews = () => settings.locator('.ap-badge-option .hb[data-h="agy"]').evaluateAll(
    nodes => nodes.map(n => getComputedStyle(n).backgroundImage));
  const initial = await previews();
  assert.equal(initial[0], 'none');
  assert.equal(new Set(initial).size, 8);

  // Dispatch synchronously to test the origin, source and payload gates without
  // relying on a quiet interval. Only the modal may change the host preference.
  for (const doc of documents) {
    assert.equal(await doc.evaluate(() => {
      const host = document.documentElement.hasAttribute('data-shell');
      const source = host ? document.querySelector('#workflow-settings-card > iframe').contentWindow : parent;
      const wrong = host ? document.querySelector('iframe.sframe.on').contentWindow : window;
      for (const [sender, origin, badgeStyle] of [[source, 'https://invalid.example', 's2'],
          [wrong, location.origin, 's3'], [source, location.origin, 's9']]) {
        window.dispatchEvent(new MessageEvent('message', {source: sender, origin, data: {wsShell: 'badge-style', badgeStyle}}));
      }
      return document.documentElement.dataset.hbStyle;
    }), 's7');
  }

  // Use real carriers in the served dashboard for the independent text and fill modes.
  await session.evaluate(() => {
    const samples = document.createElement('div');
    samples.id = 'badge-probes';
    samples.innerHTML = '<span class="hb" data-h="pi-rpc" data-hb-text="RV"></span>' +
      '<span class="hb" data-h="codex_openai"></span><span class="hb" data-h="pi"></span>' +
      '<span class="hb" data-h="pi" data-hb-bg="1" style="--hb-bg:#4d6bfe;--hb-fg:#fff"></span>';
    document.body.append(samples);
  });
  const probe = selector => appearance(session, '#badge-probes ' + selector);
  for (const i of denied ? [0, 6] : [0, 1, 2, 3, 4, 5, 7, 6]) {
    const id = 's' + i;
    await settings.locator(option(id)).click();
    await expectAll(id);
    if (!denied) assert.equal(await page.evaluate(k => localStorage.getItem(k), key), id);
    const custom = await probe('[data-hb-bg]');
    for (const s of [custom, await appearance(page, rail), await appearance(session, hud)]) {
      assert.equal(s.image === 'none', i === 0, id);
    }
    assert.equal(custom.bg, 'rgb(77, 107, 254)');
    assert.equal(custom.ink, 'rgb(255, 255, 255)');
    assert.equal(custom.opacity, '1');
    assert.equal(custom.label, '"π"');
    if (i === 0) {
      assert.equal(custom.shadow, 'none');
      const text = await probe('[data-hb-text]');
      assert.equal(text.bg, 'rgb(11, 11, 12)');
      assert.equal(text.label, '"RV"');
      assert.match(text.shadow, /rgb\(90, 90, 90\).*inset/);
      assert.match((await probe('[data-h=codex_openai]')).shadow, /rgb\(47, 111, 94\).*inset/);
      const archived = await probe('[data-h=pi]:not([data-hb-bg])');
      assert.equal(archived.opacity, '0.7');
      assert.match(archived.shadow, /inset/);
    }
  }
  assert.deepEqual(await previews(), initial);
  console.log('Preset switching and previews verified');
  if (denied) return;
  await page.goto(url);
  await expectStyle(page, 's6');
  await expectStyle(await frame(page, 'iframe.sframe.on'), 's6');
  console.log('Checking usage popover after reload');
  await page.locator('.usage-toggle .usage-harness').first().waitFor({state: 'attached'});
  await page.locator('.usage-toggle:visible').first().click();
  const usage = await appearance(page, '.usage-pop .up-hb[data-k=codex]');
  assert.match(usage.image, /linear-gradient/);
  assert.match(usage.shadow, /inset/);
  await page.evaluate(k => localStorage.setItem(k, 'invalid'), key);
  await page.reload();
  await expectStyle(page, 's7');
}

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    for (const denied of [false, true]) {
      const page = await browser.newPage({viewport: {width: 1680, height: 1000}, locale: 'en-US', reducedMotion: 'reduce'});
      applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', err => errors.push(err.message));
      const usage = createScenarioFixture('mixed', {cache: 'full'});
      await page.route('**/rail/usage*', route => route.fulfill({json: usage.usagePayload()}));
      if (denied) await page.addInitScript(k => {
        const { getItem, setItem } = Storage.prototype;
        Storage.prototype.getItem = function (name) {
          if (name === k) throw new DOMException('Blocked', 'SecurityError');
          return getItem.call(this, name);
        };
        Storage.prototype.setItem = function (name, value) {
          if (name === k) throw new DOMException('Blocked', 'SecurityError');
          return setItem.call(this, name, value);
        };
      }, key);
      await verifyBridge(page, denied);
      assert.deepEqual(errors, []);
      await page.close();
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
