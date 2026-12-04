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
    async function open(index, trigger = 'click') {
      const button = source.locator('.wsv-canvas-shell').nth(index).locator('[data-cam="zoom"]');
      if (trigger === 'double') {
        // Two clicks delivered before the host ack exercise the pending-request guard.
        await button.evaluate(el => { el.click(); el.click(); });
      } else if (trigger === 'programmatic') await button.evaluate(el => el.click());
      else await button.click();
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
      assert(canvas.width > 1230 && canvas.height > 780, JSON.stringify(canvas));
      assert.equal(await modal.count(), 1, 'one modal even for rapid repeated expansion');
      assert.equal(await modal.locator('iframe').count(), 1, 'one fresh modal document');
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
    assert.equal(await source.locator('.wsv-canvas-shell').first().evaluate(el => parseInt(el.style.getPropertyValue('--wsv-canvas-h'), 10)), 360, 'inline auto-height floor before fullscreen');
    // Exercise browser defaults in inline fit and overflowing 100% modes.
    const inline = source.locator('.wsv-canvas-shell').first();
    await inline.evaluate(el => { el.style.width = '180px'; });
    await inline.locator('.wsv-cam-viewport.wsv-pannable').waitFor();
    async function dragInline(expectPan) {
      const world = inline.locator('.wsv-cam-world');
      const before = await world.getAttribute('style');
      const box = await inline.locator('.wsv-cam-viewport').boundingBox();
      await source.evaluate(() => window.getSelection().removeAllRanges());
      await page.mouse.move(box.x + 80, box.y + 80);
      await page.mouse.down();
      await page.mouse.move(box.x + 30, box.y + 80, { steps: 5 });
      await page.mouse.up();
      if (expectPan) assert.notEqual(await world.getAttribute('style'), before, 'inline canvas pans');
      assert.equal(await source.evaluate(() => window.getSelection().toString()), '');
      assert.equal(await source.evaluate(() => window.getSelection().isCollapsed), true);
      assert.equal(await page.locator('[data-wbmention-pop]:visible').count(), 0);
    }
    await dragInline(true);
    await inline.press("f");
    await dragInline(false);
    await inline.evaluate(el => { el.style.width = ''; });
    // Restore selection and scene from the live card, including an article-nested diagram.
    await source.locator('.wsv-tabs > .wsv-tab').nth(1).click();
    await source.locator('.wsv-scene-btn').nth(1).click();
    let focused = await open(0, 'double');
    assert.equal(await focused.locator('.wsv-focused-diagram .wsv-scene-btn').nth(1).getAttribute('data-ws-active'), 'true');
    const root = focused.locator('.wsv-focused-diagram');
    assert.equal(await root.locator('.wsv-tile').count(), 2, 'HTML tiles preserved alongside SVG edges');
    assert.equal(await root.locator('.wsv-side-sheet').count(), 0, 'flowchart retires side-sheet');
    assert.equal(await root.locator('.wsv-glass-popover').count(), 0, 'flowchart retires glass popover');
    assert.equal(await root.locator('.wsv-tile-cue').count(), 0, 'flowchart retires chevron cue');
    const alphaTile = root.locator('.wsv-tile').filter({ hasText: 'Alpha' });
    assert.match(await alphaTile.locator('.wsv-tile-detail').textContent(), /Live Alpha detail\./, 'Tier 3 detail visible without clicking');
    const tileBoxes = await root.locator('.wsv-tile').evaluateAll(tiles => tiles.map(t => {
      const r = t.getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height, scrollHeight: t.scrollHeight, clientHeight: t.clientHeight };
    }));
    assert(tileBoxes[0].width > 100 && tileBoxes[0].height > 50, 'fullscreen flowchart measures non-zero card dimensions: ' + JSON.stringify(tileBoxes));
    for (const tb of tileBoxes) {
      assert(tb.scrollHeight <= tb.clientHeight + 2, 'fullscreen flowchart card does not clip vertically: ' + JSON.stringify(tb));
    }
    assert(tileBoxes[0].right <= tileBoxes[1].left || tileBoxes[1].right <= tileBoxes[0].left,
      'live tiles retain distinct measured geometry in fullscreen: ' + JSON.stringify(tileBoxes));
    await alphaTile.click();
    assert.equal(await root.locator('.wsv-tile[data-ws-active="true"]').textContent().then(s => s.includes('Alpha')), true);
    assert.equal(await root.locator('.wsv-slot-item.wsv-slot-dim').count(), 1, 'non-active sibling dims');
    assert.equal(await root.locator('.wsv-side-sheet,.wsv-glass-popover').count(), 0, 'clicking flowchart card opens no side-sheet or popover');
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
    async function minimapGeometry() {
      return root.evaluate(el => {
        const world = el.querySelector('.wsv-cam-world'), vp = el.querySelector('.wsv-cam-viewport');
        const mini = el.querySelector('.wsv-minimap'), svg = mini.querySelector('svg');
        const matrix = new DOMMatrixReadOnly(getComputedStyle(world).transform);
        const r = svg.querySelector('.wsv-mm-vp');
        return { hidden: mini.hidden, k: matrix.a, tx: matrix.e, ty: matrix.f,
          vw: vp.clientWidth, vh: vp.clientHeight, w: svg.viewBox.baseVal.width - 20,
          h: svg.viewBox.baseVal.height - 20,
          x: r.x.baseVal.value, y: r.y.baseVal.value,
          width: r.width.baseVal.value, height: r.height.baseVal.value };
      });
    }
    async function assertMinimap() {
      await root.locator('.wsv-minimap:not([hidden])').waitFor();
      await focused.waitForFunction(() => {
        const world = document.querySelector('.wsv-focused-diagram .wsv-cam-world');
        const actual = new DOMMatrixReadOnly(getComputedStyle(world).transform);
        const target = new DOMMatrixReadOnly(world.style.transform);
        return ['a', 'e', 'f'].every(key => Math.abs(actual[key] - target[key]) < .01);
      });
      const g = await minimapGeometry();
      const x = Math.max(0, Math.min(g.w, -g.tx / g.k));
      const y = Math.max(0, Math.min(g.h, -g.ty / g.k));
      const expected = { x, y, width: Math.max(x, Math.min(g.w, (g.vw - g.tx) / g.k)) - x,
        height: Math.max(y, Math.min(g.h, (g.vh - g.ty) / g.k)) - y };
      for (const key of Object.keys(expected)) {
        assert(Math.abs(g[key] - expected[key]) < .15, key + ': ' + JSON.stringify({ g, expected }));
      }
      return g;
    }
    const highZoom = await assertMinimap();
    assert(highZoom.k > 4, 'overflowing zoom keeps the minimap visible');
    await root.locator('[data-cam="out"]').click();
    const lowerZoom = await assertMinimap();
    assert(lowerZoom.k < highZoom.k && lowerZoom.width > highZoom.width,
      'zooming out expands the visible world bounds in the minimap');
    async function minimapPoint(rx, ry) {
      const svg = root.locator('.wsv-minimap svg'), box = await svg.boundingBox();
      const point = await svg.evaluate((el, r) => {
        const vb = el.viewBox.baseVal, p = el.createSVGPoint();
        p.x = (vb.width - 20) * r[0]; p.y = (vb.height - 20) * r[1];
        const screen = p.matrixTransform(el.getScreenCTM()), rect = el.getBoundingClientRect();
        return { x: screen.x - rect.left, y: screen.y - rect.top, wx: p.x, wy: p.y };
      }, [rx, ry]);
      return { x: box.x + point.x, y: box.y + point.y, wx: point.wx, wy: point.wy };
    }
    async function assertMinimapCentered(point) {
      const g = await assertMinimap();
      const expectedX = g.w * g.k <= g.vw - 48 ? (g.vw - g.w * g.k) / 2 :
        Math.max(g.vw - 24 - g.w * g.k, Math.min(24, g.vw / 2 - point.wx * g.k));
      const expectedY = g.h * g.k <= g.vh - 110 ? 54 + (g.vh - 110 - g.h * g.k) / 2 :
        Math.max(g.vh - 56 - g.h * g.k, Math.min(54, g.vh / 2 - point.wy * g.k));
      const dpr = await page.evaluate(() => window.devicePixelRatio || 1);
      const snap = value => Math.round(value * dpr) / dpr;
      assert(Math.abs(g.tx - snap(expectedX)) < .2 && Math.abs(g.ty - snap(expectedY)) < .2,
        'minimap centers scaled world coordinates: ' + JSON.stringify({ g, expectedX, expectedY }));
    }
    const miniClick = await minimapPoint(.7, .65);
    await page.mouse.click(miniClick.x, miniClick.y);
    await assertMinimapCentered(miniClick);
    await page.mouse.move(miniClick.x, miniClick.y);
    await page.mouse.down();
    const miniDrag = await minimapPoint(.35, .35);
    await page.mouse.move(miniDrag.x, miniDrag.y, { steps: 4 });
    await page.mouse.up();
    await assertMinimapCentered(miniDrag);
    console.log('PASS scaled minimap bounds, click and drag at multiple zoom levels');
    const panBefore = await world.getAttribute('style');
    const viewportBox = await root.locator('.wsv-cam-viewport').boundingBox();
    await page.mouse.move(viewportBox.x + viewportBox.width / 2, viewportBox.y + 90);
    await page.mouse.down();
    await page.mouse.move(viewportBox.x + viewportBox.width / 2 - 150, viewportBox.y + 90, { steps: 4 });
    await page.mouse.up();
    assert.notEqual(await world.getAttribute('style'), panBefore, 'zoomed live canvas pans by dragging');
    assert.equal(await focused.evaluate(() => window.getSelection().toString()), '', 'panning leaves selection empty');
    assert.equal(await focused.evaluate(() => window.getSelection().isCollapsed), true);
    assert.equal(await page.locator('[data-wbmention-pop]:visible').count(), 0);

    assert.equal(await root.locator('[data-cam="reset"]').isVisible(), true, 'reset button is visible in focused fullscreen');
    await root.locator('[data-cam="reset"]').click();
    await focused.waitForFunction(() => {
      const world = document.querySelector('.wsv-focused-diagram .wsv-cam-world');
      const m = new DOMMatrixReadOnly(getComputedStyle(world).transform);
      return Math.abs(m.a - 1) < 0.001 && !world.classList.contains('wsv-cam-anim');
    });
    await root.locator('[data-cam="fit"]').click();
    await focused.locator('.wsv-focused-diagram').focus();
    await page.keyboard.press('Escape');
    await focused.waitForFunction(() => {
      const a = document.querySelector('.wsv-focused-diagram .wsv-tile[data-node-id="A"]');
      const sceneBtn = document.querySelectorAll('.wsv-focused-diagram .wsv-scene-btn')[1];
      return a && a.getAttribute('data-ws-active') === 'false' && sceneBtn && sceneBtn.getAttribute('data-ws-active') === 'true';
    });
    assert.equal(await modal.count(), 1, 'first Escape consumed by active flowchart selection');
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

    await open(0);
    await page.locator('.wsv-fullscreen-close').focus();
    await page.keyboard.press('Escape');
    await closed();
    await open(0);
    await modal.click({ position: { x: 4, y: 4 } });
    await closed();
    console.log('PASS rapid expansion guard, host Escape and reachable scrim close');

    // Host-side diagram-cancel ignores mismatched requestId and cleanly closes on matching late-ack cancel.
    await open(0);
    const req = await page.evaluate(() => window.events.filter(ev => ev && ev.wbDoc === 'diagram-open').slice(-1)[0]);
    assert(req && Number.isInteger(req.requestId), 'recorded diagram-open requestId');
    await source.evaluate(id => parent.postMessage({
      wbDoc: 'diagram-cancel',
      docKey: document.querySelector('meta[name="wb-doc-key"]').content,
      requestId: id + 999,
    }, '*'), req.requestId);
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await modal.count(), 1, 'mismatched diagram-cancel leaves active modal open');
    await source.evaluate(id => parent.postMessage({
      wbDoc: 'diagram-cancel',
      docKey: document.querySelector('meta[name="wb-doc-key"]').content,
      requestId: id,
    }, '*'), req.requestId);
    await modal.waitFor({ state: 'detached' });
    assert.equal(await page.evaluate(() => document.body.style.overflow), '');
    assert.equal(await sourceLocator.evaluate(el => el.inert), false);
    await source.waitForFunction(() => document.querySelectorAll('.wsv-canvas-shell').length > 0);
    await open(0);
    await page.locator('.wsv-fullscreen-close').click();
    await closed();
    console.log('PASS host-side diagram-cancel late-ack handling and clean reopen');

    // Exercise both directions through the existing validated frame-message path.
    await open(0);
    await source.evaluate(() => parent.postMessage({ wbDoc: 'view', kind: 'svg',
      docKey: document.querySelector('meta[name="wb-doc-key"]').content,
      svg: document.querySelector('pre.mermaid svg').outerHTML }, '*'));
    await modal.waitFor({ state: 'detached' });
    await page.locator('.wbv:not([hidden])').waitFor();
    await source.waitForFunction(() => !document.querySelector('.wsv-zoom-overlay:not([hidden])'));
    await open(0, 'programmatic');
    assert.equal(await page.locator('.wbv:visible').count(), 0);
    await page.locator('.wsv-fullscreen-close').click();
    await closed();
    console.log('PASS mutually exclusive live modal and normal SVG lightbox');

    await open(0);
    await page.evaluate(() => new Promise(resolve => {
      const marker = document.createElement('div');
      document.body.appendChild(marker); marker.remove();
      requestAnimationFrame(() => requestAnimationFrame(resolve));
    }));
    assert.equal(await modal.count(), 1, 'unrelated body mutations retain connected source');
    await sourceLocator.evaluate(el => el.remove());
    await modal.waitFor({ state: 'detached' });
    assert.deepEqual(await page.evaluate(() => [document.body.style.overflow,
      document.documentElement.style.overflow, document.documentElement.classList.contains('wsv-fullscreen-open'),
      document.querySelectorAll('[inert]').length]), ['', '', false, 0]);
    console.log('PASS source disconnection cleanup and unrelated mutation isolation');

    // Old hosts ignore the additive request: the existing local preview opens.
    await page.goto(base + '/?legacy=1');
    const legacy = await (await page.locator('iframe.doc-frame').elementHandle()).contentFrame();
    await legacy.locator('.wsv-tile').first().waitFor();
    await legacy.locator('[data-cam="zoom"]').first().click();
    await legacy.locator('.wsv-zoom-overlay:not([hidden])').waitFor();
    await legacy.evaluate(() => {
      window.__legacyAckProcessed = false;
      window.addEventListener('message', function onAck(ev) {
        if (ev.source === window.parent && ev.data && ev.data.wbDoc === 'diagram-ack') {
          window.removeEventListener('message', onAck);
          requestAnimationFrame(() => { window.__legacyAckProcessed = true; });
        }
      });
    });
    await page.evaluate(() => {
      const frame = document.querySelector('iframe.doc-frame');
      const openEv = window.events.filter(ev => ev && ev.wbDoc === 'diagram-open').slice(-1)[0];
      if (!openEv) throw new Error('missing diagram-open from legacy frame');
      frame.contentWindow.postMessage({
        wbDoc: 'diagram-ack',
        docKey: openEv.docKey,
        requestId: openEv.requestId,
      }, '*');
    });
    await legacy.waitForFunction(() => window.__legacyAckProcessed, null, { timeout: 15000 });
    await legacy.locator('.wsv-zoom-overlay:not([hidden])').waitFor();
    assert.equal(await modal.count(), 0);
    console.log('PASS Markdown lightbox regression and older-host local fallback');

    // Exercise real transition event ordering and snapped no-ops at fractional DPR.
    for (const withoutAnimationsAPI of [false, true]) {
    const motionPage = await browser.newPage({
      viewport: { width: 1280, height: 900 }, deviceScaleFactor: 1.25, reducedMotion: 'no-preference'
    });
    if (withoutAnimationsAPI) await motionPage.addInitScript(() => {
      delete Element.prototype.getAnimations;
    });
    await motionPage.goto(base);
    const motionFrame = await (await motionPage.locator('iframe.doc-frame').elementHandle()).contentFrame();
    await motionFrame.waitForFunction(() => document.querySelectorAll('.wsv-mmd-svg svg').length === 3);
    await motionFrame.locator('.wsv-canvas-shell').first().evaluate(shell => { shell.style.width = '400px'; });
    await motionFrame.waitForFunction(() => {
      const world = document.querySelector('.wsv-cam-world');
      return !world.classList.contains('wsv-cam-anim');
    });
    await motionFrame.locator('.wsv-canvas-shell').first().evaluate(shell => {
      const world = shell.querySelector('.wsv-cam-world');
      window.cameraEvents = [];
      window.cameraStarted = false;
      world.addEventListener('transitionrun', ev => {
        if (ev.target === world && ev.propertyName === 'transform') {
          window.cameraStarted = true;
          window.cameraStart = performance.now();
        }
      });
      for (const name of ['transitioncancel', 'transitionend']) {
        world.addEventListener(name, ev => {
          if (ev.target === world && ev.propertyName === 'transform')
            window.cameraEvents.push({ name, armed: world.classList.contains('wsv-cam-anim') });
        });
      }
      shell.querySelector('[data-cam="fit"]').click();
    });
    await motionFrame.waitForFunction(() => window.cameraStarted && performance.now() - window.cameraStart > 100);
    await motionFrame.locator('.wsv-canvas-shell').first().evaluate(shell =>
      shell.querySelector('[data-dock="fit"]').click());
    await motionFrame.waitForFunction(() => window.cameraEvents.some(e => e.name === 'transitioncancel') &&
      !document.querySelector('.wsv-cam-world').classList.contains('wsv-cam-anim'));
    const canceled = await motionFrame.evaluate(() => window.cameraEvents.filter(e => e.name === 'transitioncancel'));
    assert(canceled.every(e => e.armed), 'obsolete cancellation preserves replacement movement: ' + JSON.stringify(canceled));
    await motionFrame.locator('.wsv-canvas-shell').first().evaluate(shell => {
      shell.querySelector('[data-cam="reset"]').click();
      shell.querySelector('[data-cam="reset"]').click();
    });
    assert.equal(await motionFrame.locator('.wsv-cam-world').first().evaluate(world =>
      world.classList.contains('wsv-cam-anim')), false, 'animated no-op at DPR 1.25 stays settled');
    await motionPage.close();
    console.log('PASS chained camera transitions and animated no-op at DPR 1.25, API absent=' + withoutAnimationsAPI);
    }
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
