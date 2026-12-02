const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce' });
    page.setDefaultTimeout(15000);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(base);
    const sourceLocator = page.locator('iframe.doc-frame');
    const source = await (await sourceLocator.elementHandle()).contentFrame();
    await source.waitForFunction(() => document.querySelectorAll('.wsv-mmd-svg svg').length === 3);
    await source.evaluate(() => { window.sentinel = { alive: true }; window.savedSentinel = window.sentinel; });
    const srcdoc = await sourceLocator.getAttribute('srcdoc'), sandbox = await sourceLocator.getAttribute('sandbox');
    const modal = page.locator('.wsv-fullscreen');
    async function open(index) {
      await source.locator('.wsv-canvas-shell').nth(index).locator('[data-cam="zoom"]').click();
      await modal.waitFor();
      const frameLocator = modal.locator('iframe');
      assert.equal(await frameLocator.getAttribute('srcdoc'), srcdoc, 'exact source document');
      assert.equal(await frameLocator.getAttribute('sandbox'), sandbox, 'exact sandbox');
      assert(!sandbox.includes('allow-same-origin'));
      const frame = await (await frameLocator.elementHandle()).contentFrame();
      await frame.waitForFunction(() => document.documentElement.classList.contains('wsv-focused'));
      await frame.locator('.wsv-focused-diagram [aria-label="Exit fullscreen"]').waitFor();
      await frame.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-mmd-svg svg')?.viewBox.baseVal.width > 40);
      const box = await modal.boundingBox();
      assert.deepEqual(box, { x: 0, y: 0, width: 1280, height: 900 });
      const canvas = await frame.locator('.wsv-focused-diagram').boundingBox();
      assert(canvas.width > 1270 && canvas.height > 850, JSON.stringify(canvas));
      assert.equal(await frame.locator('.wsv-canvas-shell:visible').count(), 1, 'only requested diagram visible');
      assert.equal(await frame.locator('.wsv-art-root:visible').count(), 0, 'surrounding article hidden');
      assert.equal(await source.evaluate(() => sentinel === savedSentinel && sentinel.alive), true, 'source document never reloads');
      assert.equal(await page.locator('.wbv:visible').count(), 0);
      return frame;
    }
    async function closed() {
      await modal.waitFor({ state: 'detached' });
      assert.equal(await source.evaluate(() => sentinel === savedSentinel), true);
      await source.waitForFunction(() => document.activeElement.matches('[data-cam="zoom"]'));
      assert.equal(await page.evaluate(() => document.body.style.overflow), '');
      assert.equal(await sourceLocator.evaluate(el => el.inert), false);
    }
    // Restore selection and scene from the live card, including an article-nested diagram.
    await source.locator('.wsv-tabs > .wsv-tab').nth(1).click();
    await source.locator('.wsv-scene-btn').nth(1).click();
    let focused = await open(0);
    assert.equal(await focused.locator('.wsv-focused-diagram .wsv-scene-btn').nth(1).getAttribute('data-ws-active'), 'true');
    const root = focused.locator('.wsv-focused-diagram');
    assert.equal(await root.locator('.wsv-tile').count(), 2, 'HTML tiles preserved alongside SVG edges');
    const tileBoxes = await root.locator('.wsv-tile').evaluateAll(tiles => tiles.map(t => t.getBoundingClientRect().toJSON()));
    assert(tileBoxes[0].right <= tileBoxes[1].left || tileBoxes[1].right <= tileBoxes[0].left,
      'live tiles retain distinct measured geometry in fullscreen: ' + JSON.stringify(tileBoxes));
    await root.locator('.wsv-tile').filter({ hasText: 'Alpha' }).click();
    await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-side-sheet').textContent.includes('Live Alpha detail.'));
    assert.equal(await root.locator('.wsv-tile[data-ws-active="true"]').textContent().then(s => s.includes('Alpha')), true);
    const world = root.locator('.wsv-cam-world');
    const beforeZoom = await world.getAttribute('style');
    await root.locator('[data-cam="in"]').click();
    assert.notEqual(await world.getAttribute('style'), beforeZoom, 'live button zoom changes camera');
    await root.locator('.wsv-cam-viewport').hover();
    const beforeWheel = await world.getAttribute('style');
    await page.mouse.wheel(0, -300);
    await focused.waitForFunction(before => document.querySelector('.wsv-focused-diagram .wsv-cam-world').getAttribute('style') !== before,
      beforeWheel);
    for (let i = 0; i < 8; i++) await root.locator('[data-cam="in"]').click();
    const panBefore = await world.getAttribute('style');
    const viewportBox = await root.locator('.wsv-cam-viewport').boundingBox();
    await page.mouse.move(viewportBox.x + viewportBox.width / 2, viewportBox.y + 90);
    await page.mouse.down();
    await page.mouse.move(viewportBox.x + viewportBox.width / 2 - 150, viewportBox.y + 90, { steps: 4 });
    await page.mouse.up();
    assert.notEqual(await world.getAttribute('style'), panBefore, 'zoomed live canvas pans by dragging');
    await root.locator('[data-cam="fit"]').click();
    await focused.locator('.wsv-focused-diagram').focus();
    await page.keyboard.press('Escape');
    await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram').dataset.detailOpen === 'false');
    assert.equal(await modal.count(), 1, 'first Escape consumed by detail');
    await page.keyboard.press('Escape');
    await closed();
    console.log('PASS standalone flowchart: full viewport, live tiles, zoom, scene snapshot, layered Escape');

    await source.locator('.wsv-canvas-shell').nth(1).locator('[data-wsv-target="Alice"]').dispatchEvent('click');
    focused = await open(1);
    await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-side-sheet').textContent.includes('Native Alice detail.'));
    assert.equal(await focused.locator('.wsv-focused-diagram .wsv-side-sheet .wsv-tab[aria-selected="true"]').textContent(), 'Restored state');
    await focused.locator('.wsv-focused-diagram [data-wsv-target="Bob"]').dispatchEvent('click');
    await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-side-sheet').textContent.includes('Native Bob detail.'));
    for (const theme of ['light', 'dark']) {
      await page.evaluate(t => document.documentElement.dataset.theme = t, theme);
      await focused.waitForFunction(t => document.documentElement.dataset.theme === t, theme);
    }
    await page.locator('.wsv-fullscreen-close').click();
    await closed();
    console.log('PASS standalone native sequence: selection snapshot, native interaction, theme forwarding, close button');

    await source.locator('.wsv-canvas-shell').nth(2).press('ArrowDown');
    focused = await open(2);
    assert.match(await focused.locator('.wsv-focused-diagram .wsv-beat[data-ws-active="true"]').textContent(), /Second narrative/);
    await focused.locator('.wsv-focused-diagram').press('ArrowUp');
    assert.match(await focused.locator('.wsv-focused-diagram .wsv-beat[data-ws-active="true"]').textContent(), /First narrative/);
    await focused.locator('[data-cam="zoom"][aria-label="Exit fullscreen"]').click();
    await closed();
    console.log('PASS beat snapshot/navigation and fullscreen toggle exit');

    // Normal Markdown Mermaid keeps the established flattened SVG viewer.
    await source.locator('pre.mermaid svg').click();
    await page.locator('.wbv:not([hidden])').waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('.wbv:visible').count(), 0);
    assert.equal(await modal.count(), 0);

    // Old hosts ignore the additive request: the existing local preview opens.
    await page.goto(base + '/?legacy=1');
    const legacy = await (await page.locator('iframe.doc-frame').elementHandle()).contentFrame();
    await legacy.locator('.wsv-tile').first().waitFor();
    await legacy.locator('[data-cam="zoom"]').first().click();
    await legacy.locator('.wsv-zoom-overlay:not([hidden])').waitFor();
    assert.equal(await modal.count(), 0);
    console.log('PASS Markdown lightbox regression and older-host local fallback');
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
