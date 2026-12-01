// Run by TestCompanionEmptyStateBrowser.
// Verifies the VRM-only empty-state & T1 legacy-2D degradation contract in real
// Chromium: when companion_enabled=true and no VRM pack is installed (including
// when companion_pack points at a legacy ws-companion/v1 folder left on disk),
// the rail slot holds only the Variant A messenger entry (no canvas, no 2D
// image) with zero console/page/HTTP errors, Settings ->
// Companion presents VRM upload & Pack Sources without any 2D wardrobe UI, and
// legacy 2D files on disk are never deleted.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, qaShots] = process.argv.slice(2);

async function captureSettingsFull(page, frame, outPath) {
  if (!qaShots) return;
  fs.mkdirSync(qaShots, { recursive: true });
  const modal = page.locator('#workflow-settings[open]');
  const iframeEl = page.locator('#workflow-settings[open] #workflow-settings-card > iframe');
  const prevHeight = await modal.evaluate(el => el.style.height);
  const prevViewport = page.viewportSize() || { width: 1680, height: 920 };
  const contentHeight = await frame.locator('.scontent').evaluate(el => {
    el.scrollTop = 0;
    const stage = document.querySelector('[data-settings-view]');
    const header = stage ? Math.max(64, stage.getBoundingClientRect().height - el.clientHeight) : 64;
    return Math.ceil(el.scrollHeight + header + 24);
  });
  const targetH = Math.max(920, Math.min(2400, contentHeight));
  await page.setViewportSize({ width: 1440, height: targetH + 64 });
  await modal.evaluate((el, h) => { el.style.height = h + 'px'; el.style.maxHeight = 'none'; }, targetH);
  await page.waitForTimeout(160);
  await iframeEl.screenshot({ path: outPath });
  await modal.evaluate((el, h) => { el.style.height = h; el.style.maxHeight = ''; }, prevHeight);
  await page.setViewportSize(prevViewport);
  await page.waitForTimeout(100);
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  try {
    const context = await browser.newContext({
      viewport: { width: 1680, height: 920 },
      deviceScaleFactor: qaShots ? 2 : 1,
      colorScheme: 'dark'
    });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const blocked = [];
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== base) { blocked.push(url.href); return route.abort(); }
      return route.continue();
    });
    const page = await context.newPage();
    const errors = [];
    const consoleErrors = [];
    const failedUrls = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
    page.on('response', r => { if (r.status() >= 400) failedUrls.push(r.status() + ' ' + r.url()); });

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
    await page.waitForTimeout(450);

    const stageState = await page.evaluate(() => {
      const slot = document.querySelector('#rail-companion-slot');
      const hit = document.querySelector('.ws-companion-hit');
      const stage = document.querySelector('.ws-companion');
      return {
        hasSlot: !!slot,
        slotHidden: slot ? slot.hidden : true,
        slotEntry: slot ? (slot.querySelector('.ws-companion-entry')?.dataset.place || '') : '',
        slotMedia: slot ? slot.querySelectorAll('canvas, img').length : 0,
        hitHidden: hit ? hit.hidden : true,
        canvases: stage ? stage.querySelectorAll('canvas').length : 0,
        imgs: stage ? stage.querySelectorAll('img').length : 0,
        debug: window.WsCompanion?.debugStage?.() || null
      };
    });
    assert.equal(stageState.hasSlot, true, 'empty-state page mounts #rail-companion-slot');
    // With no VRM to dock, the wide rail slot holds only the Variant A messenger entry.
    assert.equal(stageState.slotHidden, false, 'empty-state rail slot shows the messenger entry');
    assert.equal(stageState.slotEntry, 'rail', 'the Variant A entry rides the empty-state rail slot');
    assert.equal(stageState.slotMedia, 0, 'the empty-state rail slot holds no canvas or image');
    assert.equal(stageState.hitHidden, true, 'empty-state companion hit area stays hidden');
    assert.equal(stageState.canvases, 0, 'empty-state mounts no VRM canvas');
    assert.equal(stageState.imgs, 0, 'empty-state mounts no legacy 2D img');
    assert.ok(stageState.debug, 'empty-state companion stage initialized and exposed debugStage()');
    assert.equal(stageState.debug.renderer, 'none', 'empty-state stage renderer is none');
    assert.equal(stageState.debug.pack, '', 'empty-state active pack id is empty');
    if (qaShots) {
      fs.mkdirSync(qaShots, { recursive: true });
      await page.screenshot({ path: path.join(qaShots, 'empty-state-shell-dark.png') });
    }

    // Open Dashboard Settings -> Companion -> Avatars & Packs and verify clean VRM-only empty state in Dark & Light themes.
    await page.evaluate(() => {
      document.querySelector('[data-scope-entry="global"]')?.click();
    });
    await page.locator('#workflow-settings[open]').waitFor();
    const sframe = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await sframe.locator('[data-settings-section="companion_avatars"]').click();
    const panel = sframe.locator('[data-companion-settings-panel]');
    await panel.waitFor();
    await panel.locator('[data-companion-avatar-hero]').waitFor();
    await page.waitForTimeout(200);

    const settingsState = await panel.evaluate(el => {
      const sc = document.querySelector('.scontent') || document.documentElement;
      return {
        heroRenderer: el.querySelector('[data-companion-avatar-hero]')?.getAttribute('data-active-renderer') || '',
        wardrobeCount: el.querySelectorAll('[data-companion-wardrobe-grid]').length,
        hasVrmChoose: !!el.querySelector('[data-companion-vrm-choose]'),
        vrmChooseDisabled: !!el.querySelector('[data-companion-vrm-choose]')?.disabled,
        packRowCount: el.querySelectorAll('[data-companion-pack-row]').length,
        overflow: sc.scrollWidth > sc.clientWidth + 1
      };
    });
    assert.equal(settingsState.heroRenderer, 'none', 'settings avatar hero reports renderer=none in empty-state');
    assert.equal(settingsState.wardrobeCount, 0, 'legacy 2D wardrobe grid must not render');
    assert.equal(settingsState.hasVrmChoose, true, 'VRM upload button present in empty-state');
    assert.equal(settingsState.vrmChooseDisabled, false, 'VRM upload button enabled in empty-state');
    assert.equal(settingsState.packRowCount, 0, 'legacy 2D pack excluded from installed VRM pack list');
    assert.equal(settingsState.overflow, false, 'zero horizontal overflow in dark empty-state');

    if (qaShots) {
      await captureSettingsFull(page, sframe, path.join(qaShots, 'empty-state-settings-dark.png'));
    }

    await page.evaluate(() => {
      document.documentElement.setAttribute('data-theme', 'light');
      const frame = document.querySelector('#workflow-settings[open] #workflow-settings-card > iframe');
      frame?.contentWindow?.postMessage({ wsShell: 'theme', theme: 'light' }, location.origin);
    });
    await sframe.locator('html[data-theme="light"]').waitFor();
    await page.waitForTimeout(200);
    if (qaShots) {
      await captureSettingsFull(page, sframe, path.join(qaShots, 'empty-state-settings-light.png'));
    }

    const appFailedUrls = failedUrls.filter(u => !u.includes('/tracker/stores'));
    const tracker404Count = failedUrls.length - appFailedUrls.length;
    const appConsoleErrors = consoleErrors.filter(msg =>
      !(tracker404Count > 0 && msg.includes('Failed to load resource') && msg.includes('404'))
    );
    assert.deepEqual(blocked, [], 'no external requests left the daemon');
    assert.deepEqual(errors, [], 'zero page errors in empty-state');
    assert.deepEqual(appFailedUrls, [], 'zero failed companion/settings/asset requests in empty-state');
    assert.deepEqual(appConsoleErrors, [], 'zero app console errors in empty-state');
    console.log('companion empty-state browser: ok', JSON.stringify({ stageState, settingsState, qaShots: qaShots || null }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
