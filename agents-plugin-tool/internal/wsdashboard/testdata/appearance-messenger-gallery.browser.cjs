const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, cfgPath] = process.argv.slice(2);
const captureDir = process.env.WS_GALLERY_CAPTURE_DIR || '';
const PRESETS = ['default', 'butter', 'skyline', 'channel', 'mint', 'forest'];
const CYCLE_ORDER = ['butter', 'skyline', 'channel', 'mint', 'forest', 'default'];

function readStoredTheme() {
  const raw = JSON.parse(fs.readFileSync(cfgPath, 'utf8'));
  return raw && raw.overrides ? raw.overrides['dashboard.companion_messenger_theme'] : undefined;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1680, height: 1000 },
      locale: 'en-US',
      reducedMotion: 'reduce',
    });

    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    const errors = [];
    page.on('pageerror', e => errors.push('shell: ' + e.message));

    await page.goto(base + '/s/livesession');
    const session = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await session.locator('#ctext').waitFor({ state: 'attached' });
    await page.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
    await page.evaluate(() => window.WsCompanionMessenger.open());
    await page.locator('iframe.ws-cm-frame').waitFor();
    const brain = await (await page.locator('iframe.ws-cm-frame').elementHandle()).contentFrame();
    await brain.locator('.bub').first().waitFor();

    // Open Settings modal and navigate to Appearance.
    await page.locator('a.settings-page-link').first().evaluate(a => a.click());
    await page.locator('#workflow-settings-card > iframe').waitFor();
    const settings = await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await settings.locator('[data-settings-section="appearance"]').waitFor();
    await settings.locator('[data-settings-section="appearance"]').click();
    await settings.locator('[data-appearance-messenger-gallery="1"]').waitFor();

    // 1. Gallery structure: 6 cards in canonical order, no generic [data-config-key] row.
    assert.equal(await settings.locator('[data-config-key]').count(), 0, 'no generic catalog row on Appearance');
    assert.deepEqual(
      await settings.locator('[data-preset-card]').evaluateAll(ns => ns.map(n => n.dataset.presetCard)),
      PRESETS
    );
    for (const id of PRESETS) {
      const thumb = settings.locator(`[data-preset-card="${id}"] .ws-cm-popup.ws-cm-popup--thumb[data-cm-theme="${id}"]`);
      assert.equal(await thumb.count(), 1, `real .ws-cm-popup--thumb for ${id}`);
    }
    const preview = settings.locator('[data-appearance-messenger-preview="1"]');
    assert.equal(await preview.getAttribute('data-cm-theme'), 'default');

    // 2. Select every preset: updates preview, writes global config store, and live-updates shell popup + Brain frame.
    for (const id of CYCLE_ORDER) {
      const writeDone = page.waitForResponse(resp =>
        resp.url().includes('/api/config/set') && resp.request().method() === 'POST' && resp.ok()
      );
      await settings.locator(`[data-preset-card="${id}"]`).click();
      const resp = await writeDone;
      const body = resp.request().postDataJSON();
      assert.equal(body.key, 'dashboard.companion_messenger_theme');
      assert.equal(body.scope, 'global');
      assert.equal(body.value, id);

      await settings.waitForFunction(t =>
        document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === t &&
        document.querySelector(`[data-preset-card="${t}"]`)?.getAttribute('aria-checked') === 'true',
        id
      );
      assert.equal(readStoredTheme(), id, `config.json stores ${id}`);

      // Verify snapshot endpoint agrees.
      const snapVal = await settings.evaluate(async () => {
        const res = await fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin', cache: 'no-store' });
        const snap = await res.json();
        return snap.entries.find(e => e.key === 'dashboard.companion_messenger_theme')?.value;
      });
      assert.equal(snapVal, id, `global snapshot reports ${id}`);

      // Confirm live update on real host popup and Brain compact frame.
      await page.waitForFunction(t =>
        document.querySelector('#companion-messenger')?.getAttribute('data-cm-theme') === t,
        id
      );
      await brain.waitForFunction(t =>
        document.documentElement.getAttribute('data-cm-theme') === t,
        id
      );
    }

    // 3. Keyboard arrow navigation inside the radiogroup writes and moves focus.
    const defaultBtn = settings.locator('[data-preset-card="default"]');
    await defaultBtn.focus();
    const arrowWrite = page.waitForResponse(resp =>
      resp.url().includes('/api/config/set') && resp.request().method() === 'POST' && resp.ok()
    );
    await defaultBtn.press('ArrowRight');
    await arrowWrite;
    await settings.waitForFunction(() =>
      document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === 'butter' &&
      document.activeElement?.getAttribute('data-preset-card') === 'butter'
    );
    assert.equal(readStoredTheme(), 'butter');
    // Appearance nav override badge reflects the global override.
    assert.equal(
      await settings.locator('[data-settings-section="appearance"] .cnt').textContent(),
      '1',
      'Appearance nav badge shows 1 override'
    );

    // Return to default.
    const resetWrite = page.waitForResponse(resp =>
      resp.url().includes('/api/config/set') && resp.request().method() === 'POST' && resp.ok()
    );
    await settings.locator('[data-preset-card="butter"]').press('ArrowLeft');
    await resetWrite;
    await settings.waitForFunction(() =>
      document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === 'default'
    );

    // 4. Interactive local-only preview composer (never posts, never parses HTML, single sent check).
    let unexpectedPost = false;
    const onReq = req => {
      if (req.method() === 'POST') unexpectedPost = true;
    };
    page.on('request', onReq);
    const previewInput = settings.locator('[data-messenger-preview-input="1"]');
    const sampleText = '<img src=x onerror=alert(1)> hello preview';
    await previewInput.fill(sampleText);
    await previewInput.press('Enter');
    const localMsg = settings.locator('[data-messenger-preview-local="1"]').last();
    await localMsg.waitFor();
    assert.equal(await localMsg.locator('.ws-cm-md-p').textContent(), sampleText);
    assert.equal(await localMsg.locator('img').count(), 0);
    assert.equal(await localMsg.locator('.ws-cm-sent-check').count(), 1);
    assert.equal(await localMsg.locator('.ws-cm-read').count(), 0);
    assert.equal(await localMsg.locator('.ws-cm-dblcheck').count(), 0);
    assert.equal(unexpectedPost, false, 'local preview composer must not send any POST request');
    page.off('request', onReq);

    // 5. Settings search for "messenger theme" finds gallery static entry and jumps.
    await settings.locator('[data-settings-section="workflow"]').click();
    await settings.locator('[data-settings-section="workflow"][aria-current="true"]').waitFor();
    const searchInput = settings.locator('[data-settings-search]');
    await searchInput.fill('messenger theme');
    await settings.locator('[data-search-results]').waitFor();
    assert.equal(await settings.locator('[data-search-hit-key="dashboard.companion_messenger_theme"]').count(), 0);
    const hit = settings.locator('[data-search-hit-target="appearance-messenger-theme"]');
    assert.equal(await hit.count(), 1);
    await hit.click();
    assert.equal(await searchInput.inputValue(), '');
    await settings.locator('[data-settings-section="appearance"][aria-current="true"]').waitFor();
    await settings.locator('[data-settings-search-target="appearance-messenger-theme"].krow-jump').waitFor();
    assert.equal(
      await settings.evaluate(() => document.activeElement?.getAttribute('data-settings-search-target')),
      'appearance-messenger-theme'
    );

    // 6. Verify messenger CSS causes zero computed-style changes on settings chrome outside .ws-cm-popup.
    const isoPage = await context.newPage();
    isoPage.setDefaultTimeout(15000);
    await isoPage.goto(base + '/settings?section=appearance');
    await isoPage.locator('#workflow-settings-card > iframe').waitFor();
    const isoSettings = await (await isoPage.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    await isoSettings.locator('[data-appearance-messenger-gallery="1"]').waitFor();

    const isolation = await isoSettings.evaluate(() => {
      const selectors = [
        'body',
        '.shd',
        '.snav',
        '.snav-btn[aria-current="true"]',
        '.filter-bar',
        '.search-input',
        '.sec-head h2',
        '.ap-theme-row',
        '.klabel',
        '.skey',
        '.theme-seg',
        '.font-card',
      ];
      const props = [
        'backgroundColor', 'color', 'fontFamily', 'fontSize',
        'lineHeight', 'borderRadius', 'padding', 'margin', 'boxShadow',
      ];
      const sample = () => {
        const out = {};
        for (const sel of selectors) {
          const el = document.querySelector(sel);
          if (!el) continue;
          const cs = getComputedStyle(el);
          out[sel] = {};
          for (const p of props) out[sel][p] = cs[p];
        }
        return out;
      };
      const before = sample();
      let removed = 0;
      for (const sheet of Array.from(document.styleSheets)) {
        let rules;
        try { rules = sheet.cssRules; } catch { continue; }
        for (let i = rules.length - 1; i >= 0; i--) {
          const text = rules[i].cssText || '';
          const sel = rules[i].selectorText || '';
          if (sel.includes('.ws-cm-') || sel.includes('#companion-messenger') ||
              (sel.startsWith(':root') && text.includes('--ws-cm-'))) {
            sheet.deleteRule(i);
            removed++;
          }
        }
      }
      void document.body.offsetHeight;
      const after = sample();
      return { removed, before, after };
    });
    assert.ok(isolation.removed > 20, `expected >20 messenger CSS rules removed, got ${isolation.removed}`);
    assert.deepEqual(isolation.before, isolation.after, 'messenger CSS must not alter any settings chrome computed style');
    await isoPage.close();

    assert.deepEqual(errors, []);
    await context.close();

    // 7. Optional side-by-side visual captures of live gallery vs mockup (Dark & Light).
    if (captureDir) {
      fs.mkdirSync(captureDir, { recursive: true });
      const capCtx = await browser.newContext({
        viewport: { width: 1540, height: 1000 },
        locale: 'en-US',
        reducedMotion: 'reduce',
      });
      const capPage = await capCtx.newPage();
      capPage.setDefaultTimeout(15000);
      await capPage.goto(base + '/settings?section=appearance');
      await capPage.locator('#workflow-settings-card > iframe').waitFor();
      const capSettings = await (await capPage.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
      await capSettings.locator('[data-appearance-messenger-gallery="1"]').waitFor();

      const galleryEl = capSettings.locator('[data-appearance-messenger-gallery="1"]');
      await capSettings.evaluate(() => {
        const sc = document.querySelector('.scontent');
        const target = document.querySelector('[data-appearance-messenger-gallery="1"]');
        if (sc && target) {
          sc.scrollTop = Math.max(0, target.offsetTop - 8);
        }
      });

      // Dark default
      await capSettings.locator('[data-appearance-theme="dark"]').click();
      await capSettings.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await galleryEl.screenshot({ path: path.join(captureDir, 'gallery-live-dark.png') });

      // Dark forest (verify pattern + deep-green header + single check)
      const forestWrite = capPage.waitForResponse(r => r.url().includes('/api/config/set') && r.ok());
      await capSettings.locator('[data-preset-card="forest"]').click();
      await forestWrite;
      await capSettings.waitForFunction(() =>
        document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === 'forest'
      );
      await galleryEl.screenshot({ path: path.join(captureDir, 'gallery-live-forest-dark.png') });

      // Light default
      const defWrite = capPage.waitForResponse(r => r.url().includes('/api/config/set') && r.ok());
      await capSettings.locator('[data-preset-card="default"]').click();
      await defWrite;
      await capSettings.locator('[data-appearance-theme="light"]').click();
      await capSettings.waitForFunction(() =>
        document.documentElement.dataset.theme === 'light' &&
        document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === 'default'
      );
      await galleryEl.screenshot({ path: path.join(captureDir, 'gallery-live-light.png') });

      // Light channel (verify # header + flat feed + boxed composer)
      const chanWrite = capPage.waitForResponse(r => r.url().includes('/api/config/set') && r.ok());
      await capSettings.locator('[data-preset-card="channel"]').click();
      await chanWrite;
      await capSettings.waitForFunction(() =>
        document.querySelector('[data-appearance-messenger-preview="1"]')?.getAttribute('data-cm-theme') === 'channel'
      );
      await galleryEl.screenshot({ path: path.join(captureDir, 'gallery-live-channel-light.png') });

      // Mockup captures at identical viewport
      const mockupPath = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html');
      const mockPage = await capCtx.newPage();
      await mockPage.setViewportSize({ width: 1360, height: 1000 });
      await mockPage.goto(pathToFileURL(mockupPath).href);
      const mockGallery = mockPage.locator('section.ap-section[aria-labelledby="sec-messenger-title"]');
      await mockGallery.waitFor();
      await mockGallery.scrollIntoViewIfNeeded();

      await mockPage.locator('[data-quick-theme="dark"]').click();
      await mockPage.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await mockPage.locator('[data-preset-card="default"]').click();
      await mockGallery.screenshot({ path: path.join(captureDir, 'gallery-mockup-dark.png') });

      await mockPage.locator('[data-preset-card="forest"]').click();
      await mockGallery.screenshot({ path: path.join(captureDir, 'gallery-mockup-forest-dark.png') });

      await mockPage.locator('[data-quick-theme="light"]').click();
      await mockPage.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await mockPage.locator('[data-preset-card="default"]').click();
      await mockGallery.screenshot({ path: path.join(captureDir, 'gallery-mockup-light.png') });

      await mockPage.locator('[data-preset-card="channel"]').click();
      await mockGallery.screenshot({ path: path.join(captureDir, 'gallery-mockup-channel-light.png') });

      await capCtx.close();
    }

    console.log('appearance messenger gallery: 6 presets + global write + live popup/Brain sync + keyboard + local preview + search jump + CSS isolation: PASS');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
