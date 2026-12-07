// TestGalleryInlinePreviewBrowser: real explorer preflights/rendering, nested
// split geometry, keyboard priority, detach, and warm session disposal.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

const probe = () => {
  const Real = window.ResizeObserver;
  window.__inlineObserved = new Set();
  window.ResizeObserver = class extends Real {
    observe(el, options) {
      if (el.classList.contains('d-exp-split')) {
        this.inline = el; window.__inlineObserved.add(el);
      }
      return super.observe(el, options);
    }
    disconnect() {
      window.__inlineObserved.delete(this.inline);
      return super.disconnect();
    }
  };
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1400, 2560]) {
      const context = await browser.newContext({ viewport: { width, height: 1000 }, locale: 'en-US', reducedMotion: 'reduce' });
      await context.addInitScript(probe);
      const tab = await context.newPage(), errors = [];
      tab.on('pageerror', e => errors.push(e.message));
      await tab.route('**/__inline-host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><body></body>' }));
      await tab.goto(base + '/__inline-host');
      await tab.evaluate(() => {
        localStorage.clear();
        window.messages = [];
        window.addEventListener('message', e => { if (e.data?.wsShell) window.messages.push(e.data); });
        const f = document.createElement('iframe'); f.id = 'frame';
        f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
        f.src = '/s/livesession?frame=1'; document.body.append(f);
      });
      const frame = await (await tab.locator('#frame').elementHandle()).contentFrame();
      await frame.waitForFunction(() => window.WsFiles?.ready() && window.WsCards?.gallery());
      await tab.evaluate(() => document.getElementById('frame').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
      assert.equal(await frame.evaluate(() => document.documentElement.getAttribute('data-gal')), width === 1400 ? 'narrow' : 'col');
      await frame.evaluate(() => {
        window.c = window.WsFiles.open({}); c.pin(true);
      });
      const card = frame.locator('.bcard[data-kind="explorer"]');
      assert.equal(await frame.locator('#bgal .bcard[data-kind="explorer"]').count(), 1);
      const file = card.locator('.fentry[data-entry="file000.txt"]');
      const preview = card.locator('.d-exp-preview');
      const split = card.locator('.d-exp-split'), divider = card.locator('.d-exp-div');
      await file.waitFor({ state: 'visible' });
      const pos = await frame.locator('#bgal').getAttribute('data-pos');
      const clickFile = async () => {
        await file.click(); await preview.locator('.pv-txt').waitFor({ state: 'visible' });
        assert.equal(await preview.locator('.pv-txt').textContent(), 'x');
      };
      await clickFile();
      assert.equal(await frame.locator('#bgal').getAttribute('data-pos'), pos, 'inline preview keeps the docked page');
      assert.equal(await frame.locator('#bcol .bcard[data-kind="preview"]').count(), 0);
      assert.equal(await file.locator('.fstate').getAttribute('data-state'), 'preview');
      assert.equal(await preview.locator('.d-exp-acts button').count(), 2, 'native open and reload actions');
      await preview.getByTitle('Reload').click();
      await preview.locator('.pv-txt').waitFor({ state: 'visible' });

      // Resize the real split host, triggering its observer. This is independent
      // of gallery width preferences and exercises the exact row/col boundary.
      await frame.evaluate(() => { window.WsCards.float(c); c.body.querySelector('.d-exp-split').style.cssText = 'width:900px;height:400px'; });
      await frame.waitForFunction(() => c.body.querySelector('.d-exp-split').dataset.orient === 'row');
      let box = await divider.boundingBox();
      const before = +(await divider.getAttribute('aria-valuenow'));
      await tab.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await tab.mouse.down();
      await tab.mouse.move(box.x + 100, box.y + box.height / 2, { steps: 5 });
      assert.equal(await split.evaluate(el => el.classList.contains('d-exp-dragging')), true);
      await tab.mouse.up();
      assert(+(await divider.getAttribute('aria-valuenow')) > before, 'divider drag changes ratio');
      await divider.dblclick();
      assert.equal(await divider.getAttribute('aria-valuenow'), '40');
      await divider.focus(); await divider.press('ArrowRight');
      assert.equal(await divider.getAttribute('aria-valuenow'), '45');
      await divider.press('ArrowLeft');
      assert.equal(await divider.getAttribute('aria-valuenow'), '40');
      // Clamp both panes to >=180px in the row geometry.
      box = await divider.boundingBox();
      await tab.mouse.move(box.x + 4, box.y + box.height / 2); await tab.mouse.down();
      await tab.mouse.move(box.x - 500, box.y + box.height / 2, { steps: 4 }); await tab.mouse.up();
      assert(+(await divider.getAttribute('aria-valuenow')) >= 20);
      const paneWidth = await card.locator('.fpane').evaluate(el => el.getBoundingClientRect().width);
      assert(paneWidth >= 179 && paneWidth <= 182, 'explorer clamps to 180px');
      await divider.dblclick();

      await split.evaluate(el => { el.style.width = '500px'; el.style.height = '700px'; });
      await frame.waitForFunction(() => c.body.querySelector('.d-exp-split').dataset.orient === 'col');
      assert.equal(await divider.getAttribute('aria-orientation'), 'horizontal');
      // Test search Escape with the full 500px explorer width, before forcing
      // side-by-side mode down to its deliberately compact minimum width.
      const search = card.locator('.fq');
      await search.fill('file'); await search.press('Escape');
      assert.equal(await preview.isVisible(), true);
      await preview.getByTitle('Split side by side', { exact: true }).click();
      assert.equal(await split.getAttribute('data-orient'), 'row');
      await split.evaluate(el => { el.style.height = '650px'; });
      await frame.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
      assert.equal(await split.getAttribute('data-orient'), 'row', 'manual override survives resize');
      await file.focus(); await file.press('Escape');
      assert.equal(await preview.isHidden(), true);
      assert.equal(await card.getAttribute('data-float'), '', 'scoped Escape keeps floated sheet open');
      await clickFile();
      assert.equal(await split.getAttribute('data-orient'), 'col', 'close resets manual override');
      await divider.focus(); await divider.press('Escape');
      assert.equal(await file.evaluate(el => document.activeElement === el), true, 'separator restores selected file focus');
      await clickFile();
      await preview.getByTitle('Close', { exact: true }).focus();
      await preview.getByTitle('Close', { exact: true }).press('Escape');
      assert.equal(await preview.isHidden(), true);
      assert.equal(await file.evaluate(el => document.activeElement === el), true, 'preview Escape restores explorer focus');
      await clickFile(); await preview.getByTitle('Close', { exact: true }).click();
      assert.equal(await preview.isHidden(), true);
      await clickFile(); await preview.getByRole('button', { name: 'Keep as card', exact: true }).click();
      await frame.locator('#bcol .bcard[data-kind="preview"]').waitFor({ state: 'attached' });
      assert.equal(await preview.isHidden(), true);
      assert.equal(await frame.evaluate(() => window.WsCards.list('preview')[0].preview), false);
      await frame.evaluate(() => window.WsCards.list('preview').forEach(c => c.close()));
      // Explicit detach may activate Home; show the docked owner again.
      await frame.evaluate(() => c.show());
      await file.dblclick();
      await frame.waitForFunction(() => window.WsCards.list('preview').some(c => !c.preview));
      assert.equal(await preview.isHidden(), true);
      await frame.evaluate(() => { window.WsCards.list('preview').forEach(c => c.close()); c.show(); });

      await clickFile();
      await frame.evaluate(() => c.pin(false));
      assert.equal(await preview.isHidden(), true, 'undock tears down inline');
      await frame.evaluate(() => c.show());
      await file.click();
      await frame.waitForFunction(() => window.WsCards.list('preview').some(c => c.preview));
      assert.equal(await preview.isHidden(), true, 'undocked explorer routes standalone');
      await frame.evaluate(() => { window.WsCards.list('preview').forEach(c => c.close()); c.pin(true); c.show(); });
      await clickFile();

      // Same document warms to a peer session and back, retiring old observers
      // while preserving the explorer record and its open inline file on return.
      const saved = await frame.evaluate(() => localStorage.getItem(c.explorerKey));
      await frame.evaluate(() => { window.oldCard = c; window.documentMarker = {}; });
      await tab.evaluate(() => document.getElementById('frame').contentWindow.postMessage({ wsShell: 'swap', rid: 'livepeer', path: '/s/livepeer', hash: '', anchor: '' }, location.origin));
      await frame.waitForFunction(() => window.WsSessionState().rid === 'livepeer');
      await frame.waitForFunction(() => window.__inlineObserved.size === 0);
      assert.equal(await frame.evaluate(() => document.querySelectorAll('.d-exp-preview').length), 0);
      assert.equal(await frame.evaluate(() => localStorage.getItem(oldCard.explorerKey)), saved);
      assert.equal(await frame.evaluate(() => oldCard.body.querySelector('.d-exp-preview').hidden), true);
      await tab.evaluate(() => document.getElementById('frame').contentWindow.postMessage({ wsShell: 'swap', rid: 'livesession', path: '/s/livesession', hash: '', anchor: '' }, location.origin));
      await frame.waitForFunction(() => window.WsSessionState().rid === 'livesession' && window.WsCards.list('explorer').length === 1);
      assert.equal(await frame.evaluate(() => !!window.documentMarker), true);
      assert.equal(await frame.evaluate(() => window.__inlineObserved.size), 1);
      assert.equal(await frame.evaluate(() => window.WsCards.list('explorer')[0].id === oldCard.id), true, 'warm return remounts the same card');
      await frame.locator('.d-exp-preview:visible .pv-txt').waitFor({ state: 'visible' });
      assert.equal(await frame.locator('.d-exp-preview:visible').count(), 1);
      assert.equal(await frame.locator('.d-exp-preview:visible .pv-txt').textContent(), 'x');
      await frame.evaluate(() => window.WsCards.list('explorer').forEach(c => c.close()));
      // The Files access beside the conversation (the retired sidebar's
      // successor) is an explorer on its own conversation-gallery page; a file
      // it opens previews inline there, on that page.
      const tabId = await frame.evaluate(() => window.WsCards.convo.focusKind('explorer', true));
      assert.ok(tabId && tabId !== 'main', 'Files opens a conversation-gallery tab');
      assert.equal(await frame.locator('#conv-gal').getAttribute('data-cv-active'), tabId);
      const cvCard = frame.locator('#conv-pages .bcard[data-kind="explorer"]');
      await cvCard.locator('.fentry[data-entry="file000.txt"]').click();
      await cvCard.locator('.d-exp-preview .pv-txt').waitFor({ state: 'visible' });
      assert.equal(await cvCard.locator('.d-exp-preview .pv-txt').textContent(), 'x');
      assert.equal(await frame.locator('#conv-gal').getAttribute('data-cv-active'), tabId, 'the preview keeps the gallery page');
      assert.deepEqual(errors, []);
      console.log(`${width}px: inline content/page retention, responsive/manual split, drag/clamps/reset, Escape/focus, detach/undock, warm swap and sidebar PASS`);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
