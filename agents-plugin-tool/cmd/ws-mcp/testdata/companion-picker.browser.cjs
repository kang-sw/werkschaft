// Real shell, Settings, Guide and compact-frame picker backed by the isolated
// daemon/runner. No route fulfills or replaces a behavior under test.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { brainReadsBackOnly, opensPickerOnClick, closeMessenger } =
  require('../../../internal/wsdashboard/testdata/companion-choice-views.browser.cjs');
const cfg = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const base = cfg.Base;
const { homeFrame, toc } = require('../../../internal/wsdashboard/testdata/onboarding-browser-helpers.cjs')(base);

function esc(s) { return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'); }
async function readonly(root, c) {
  const r = await brainReadsBackOnly(root, { source: /direct/i, readback: new RegExp(esc(c.harness) + '.*' + esc(c.model || 'default') + (c.effort ? '.*' + esc(c.effort) : ''), 'i') });
  assert.doesNotMatch(await r.textContent(), /companion\.d-|pair_id/);
  if (!c.effort) assert.doesNotMatch(await r.textContent(), /\b(low|high)\b/i, 'omitted effort must not display the old effort');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1000, height: 860 }, locale: 'en-US', serviceWorkers: 'block' });
    await context.addCookies([{ name: cfg.CookieName, value: cfg.CookieValue, url: base }]);
    await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort());
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    const errors = [], brainReads = [], saves = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('request', req => {
      const url = new URL(req.url());
      if (url.pathname === '/api/companion/brain') brainReads.push(req.method());
      if (req.method() === 'POST' && /\/agents\/[^/]+\/(companion-choice|harness)$/.test(url.pathname)) saves.push({path:url.pathname, body:req.postDataJSON()});
    });
    const settings = async () => {
      await page.evaluate(() => window.wsOpenSettings('/settings?section=companion'));
      await page.locator('#workflow-settings[open]').waitFor();
      const panel = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe').locator('[data-companion-settings-panel]');
      await panel.waitFor();
      return panel;
    };
    const saved = async (frame, c) => frame.waitForFunction(async ({id, c}) => {
      const st = await (await fetch('/agents/' + encodeURIComponent(id), {credentials:'same-origin', cache:'no-store'})).json();
      return st.backend === c.harness && (st.model || '') === c.model &&
        (st.provider || '') === (c.provider || '') && (st.effort || '') === (c.effort || '');
    }, {id:cfg.ID, c});
    // A saved GET can precede the POST callback. Wait for that callback to
    // clear the staged target and pending gate before inspecting its display
    // or issuing the next edit.
    const settled = frame => frame.waitForFunction(() => {
      const hero = document.querySelector('#harness-popover .lmenu-hero');
      return hero && !hero.classList.contains('has-target') &&
        hero.querySelector('[data-hs-status="1"]:not(.is-pending)') &&
        hero.querySelector('[data-hs-target][aria-checked="true"]:not(:disabled)');
    });
    const picker = async expected => {
      const host = page.locator('iframe[src*="compact=1"]');
      await host.waitFor();
      const frame = await (await host.elementHandle()).contentFrame();
      await frame.locator('#harness-popover:not([hidden])').waitFor();
      assert.ok(frame.url().includes('/s/' + cfg.ID), 'navigation mounted the actual test Brain');
      await saved(frame, expected);
      const model = frame.locator('.lmenu-model-trig');
      await model.waitFor();
      assert.match(await model.textContent(), expected.model ? new RegExp(esc(expected.model)) : /default/i);
      if (expected.effort) await frame.locator('[data-hs-effort="1"] [data-effort-stop="' + expected.effort + '"][aria-pressed="true"]').waitFor();
      else await frame.locator('[data-hs-effort="1"] [data-effort-stop=""][aria-pressed="true"]').waitFor();
      assert.equal(await frame.locator('[data-hs-effort="1"] [aria-pressed="true"]').count(), 1);
      return frame;
    };

    await page.goto(base + '/s/' + cfg.ID);
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.waitForFunction(() => window.WsCompanionPicker && window.WsCompanionPicker.available());
    let panel = await settings();
    await readonly(panel, cfg.Before);
    assert.equal(brainReads.length, 0, 'narrow Settings reads no Brain before the click');
    await opensPickerOnClick(page, panel, brainReads);
    assert.equal(await page.locator('#workflow-settings[open]').count(), 0, 'narrow Settings closes on navigation');
    let frame = await picker(cfg.Before);

    if (cfg.Mode === 'pick') {
      await frame.locator('.lmenu-model-trig').click();
      await frame.locator('[data-model-id="selected"]').click();
      await saved(frame, {harness:'claude', model:'selected', effort:'low'});
      await settled(frame);
      await frame.locator('[data-hs-effort="1"] [data-effort-stop="high"]').click();
      await saved(frame, cfg.Want);
      await settled(frame);
      assert.equal(saves.length, 2, 'one concrete mismatch and one same-model effort save');
      assert.deepEqual(saves[0].body, {harness:'claude', model:'selected', effort:'low'});
      assert.deepEqual(saves[1].body, {harness:'claude', model:'selected', effort:'high'});
    } else if (cfg.Mode === 'staged') {
      await frame.locator('[data-hs-target="codex"]').click();
      assert.equal(saves.length, 0, 'cross-harness card stages before confirmation');
      await frame.locator('[data-hs-submit]').click();
      await saved(frame, cfg.Want);
      await settled(frame);
      assert.equal(saves.length, 1);
      assert.ok(saves[0].path.endsWith('/harness'));
      assert.deepEqual(saves[0].body, {harness:'codex'}, 'legacy commit omits model/effort so real target profile decides');
    }
    await picker(cfg.Want);
    await closeMessenger(page);
    panel = await settings();
    await readonly(panel, cfg.Want);
    await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', {cancelable:true})));
    await page.waitForFunction(() => !document.getElementById('workflow-settings').open);

    // Guide Step 3 renders the actual saved result, can complete without a
    // Brain read, and its explicit link opens the same compact-frame picker.
    await page.goto(base + '/');
    const home = await homeFrame(page);
    const reads = brainReads.length;
    await toc(home, 'vrm').click();
    await readonly(home, cfg.Want);
    await home.locator('.wob-vrm[data-level="messenger"] [data-onboarding-ready="messenger"]').waitFor();
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    assert.equal(brainReads.length, reads, 'Step 3 completes without waking a Brain');
    assert.equal(await home.locator('[data-onboarding-agent="work"]').count(), 0);
    await opensPickerOnClick(page, home, brainReads);
    await picker(cfg.Want);
    await closeMessenger(page);
    // Reopen through the real Messenger trigger; no conversation reset.
    await home.locator('[data-onboarding-open-messenger="1"]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger.isOpen());
    const live = await (await page.locator('iframe[src*="compact=1"]').elementHandle()).contentFrame();
    await live.locator('#composer-harness').click();
    await picker(cfg.Want);
    assert.deepEqual(errors, []);
    console.log('companion picker mounted: ok');
  } finally { await browser.close(); }
})().catch(err => { console.error(err.stack || err); process.exitCode = 1; });
