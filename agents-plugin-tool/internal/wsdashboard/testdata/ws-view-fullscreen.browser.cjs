// TestWSViewMermaidFullscreenBrowser: production shell, board/chat hosts and renderer.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, artifacts] = process.argv.slice(2);
assert.equal(new URL(base).hostname, '127.0.0.1');
assert.notEqual(new URL(base).port, '29417');

async function contentFrame(locator) {
  await locator.waitFor({ state: 'visible' });
  const frame = await (await locator.elementHandle()).contentFrame();
  assert(frame, 'production sandbox frame mounted');
  return frame;
}

async function viewportOverlay(page, modal, modalFrame) {
  const geometry = await modal.evaluate(el => {
    const r = el.getBoundingClientRect();
    const f = el.querySelector('iframe').getBoundingClientRect();
    return { bodyChild: el.parentElement === document.body, position: getComputedStyle(el).position,
      x: r.x, y: r.y, width: r.width, height: r.height, frameHeight: f.height,
      viewportWidth: innerWidth, viewportHeight: innerHeight,
      cornerVisible: el.contains(document.elementFromPoint(innerWidth - 8, innerHeight - 8)) };
  });
  assert(geometry.bodyChild, 'fullscreen escapes the card/bubble and is owned by the host body');
  assert.equal(geometry.position, 'fixed');
  assert(Math.abs(geometry.x) <= 1 && Math.abs(geometry.y) <= 1, JSON.stringify(geometry));
  assert(Math.abs(geometry.width - geometry.viewportWidth) <= 2, JSON.stringify(geometry));
  assert(Math.abs(geometry.height - geometry.viewportHeight) <= 2, JSON.stringify(geometry));
  const headerHeight = geometry.height - geometry.frameHeight;
  assert(headerHeight >= 36 && headerHeight <= 48,
    'modal iframe fills the available height beneath its header: ' + JSON.stringify(geometry));
  assert(geometry.cornerVisible, 'overlay remains visible outside the source scrollport');
  assert.equal(await modalFrame.evaluate(el => el.matches('.doc-frame')), false,
    'fullscreen iframe is excluded from ordinary document sizing/virtualization');
  assert.equal(await page.locator('.wsv-fullscreen:visible').count(), 1);
  return geometry;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const hostKind of ['board', 'chat']) {
      const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
      const errors = [];
      tab.on('pageerror', error => { errors.push(error.message); console.error('PAGE ERROR', error.message); });
      tab.setDefaultTimeout(15000);
      try {
        await tab.goto(base + '/s/mermaidfullscreen');
        const page = await contentFrame(tab.locator('iframe.sframe.on'));
        await page.waitForFunction(() => !!window.WsBoardAnchor);
        if (hostKind === 'board') {
          await page.locator('section.topic[data-topic="Fullscreen"]').evaluate(el => {
            window.WsBoardAnchor.select(el, { smooth: false });
          });
          const panel = page.locator('#p1');
          if (!(await panel.evaluate(el => el.open))) await panel.locator('summary').click();
        } else if (!(await page.locator('#convo').isVisible())) {
          await page.locator('[data-tab="chat"]').first().click();
        }
        const sourceSelector = hostKind === 'board'
          ? '#p1 .entry-body iframe.doc-frame' : '#r-entries iframe.doc-frame';
        const sourceLocator = page.locator(sourceSelector).first();
        const source = await contentFrame(sourceLocator);
        const target = source.locator('.wsv-canvas-shell').nth(1);
        await target.locator('.wsv-tile').filter({ hasText: 'Target Alpha' }).waitFor();
        await page.waitForFunction(selector => parseFloat(document.querySelector(selector)?.style.height) > 500, sourceSelector);
        assert(!(await sourceLocator.getAttribute('sandbox')).includes('allow-same-origin'));
        await source.evaluate(() => {
          window.__fullscreenSentinel = { count: 7 };
          window.__fullscreenSavedSentinel = window.__fullscreenSentinel;
          window.__fullscreenSavedShell = document.querySelectorAll('.wsv-canvas-shell')[1];
        });

        async function sourceSurvives() {
          assert(await source.evaluate(() => window.__fullscreenSentinel === window.__fullscreenSavedSentinel
            && window.__fullscreenSentinel.count === 7
            && window.__fullscreenSavedShell === document.querySelectorAll('.wsv-canvas-shell')[1]),
          hostKind + ' original document JS and live shell survive fullscreen');
          assert.equal(await sourceLocator.count(), 1, 'original inline frame remains mounted');
        }

        // Each exit path starts from the actual diagram toolbar in its clipped host.
        for (const exit of ['Escape', 'host-close', 'toolbar']) {
          await target.locator('[data-cam="zoom"]').click();
          const modal = page.locator('.wsv-fullscreen:visible');
          const modalFrame = modal.locator('iframe.wsv-fullscreen-frame');
          const focused = await contentFrame(modalFrame);
          await focused.waitForFunction(() => document.documentElement.classList.contains('wsv-focused'));
          const shell = focused.locator('.wsv-canvas-shell:visible');
          assert.equal(await shell.count(), 1, 'only the requested diagram is focused');
          const alpha = shell.locator('.wsv-tile').filter({ hasText: 'Target Alpha' });
          await alpha.waitFor();
          assert.equal(await focused.locator('.wsv-tile:visible').filter({ hasText: 'Other node' }).count(), 0,
            'fullscreen selects the second diagram rather than the whole document');
          assert.equal(await shell.locator('[data-cam="zoom"]').getAttribute('aria-label'), 'Exit fullscreen');
          const geometry = await viewportOverlay(page, modal, modalFrame);
          const sourceSize = await sourceLocator.evaluate(el => ({ height: el.getBoundingClientRect().height, style: el.style.height }));
          const sourceWidth = await sourceLocator.evaluate(el => el.getBoundingClientRect().width);
          assert(geometry.width > sourceWidth + 50, hostKind + ' overlay escapes the narrow card/bubble');

          for (const theme of ['light', 'dark']) {
            await tab.locator('iframe.sframe.on').evaluate((el, theme) => {
              el.contentWindow.postMessage({ wsShell: 'theme', theme }, location.origin);
            }, theme);
            await focused.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
            await source.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
          }

          // Observe delivery after the production listener, then drain its queued
          // animation frames before asserting that modal height cannot resize either frame.
          await page.evaluate(() => {
            window.__fullscreenHeightSeen = false;
            const frame = document.querySelector('iframe.wsv-fullscreen-frame');
            function observe(event) {
              if (event.source !== frame.contentWindow || event.data?.wbDoc !== 'height' || event.data.height !== 9876) return;
              window.removeEventListener('message', observe);
              requestAnimationFrame(() => requestAnimationFrame(() => { window.__fullscreenHeightSeen = true; }));
            }
            window.addEventListener('message', observe);
          });
          await focused.evaluate(() => parent.postMessage({ wbDoc: 'height', height: 9876,
            docKey: document.querySelector('meta[name="wb-doc-key"]').content }, '*'));
          await page.waitForFunction(() => window.__fullscreenHeightSeen);
          await viewportOverlay(page, modal, modalFrame);
          assert.deepEqual(await sourceLocator.evaluate(el => ({ height: el.getBoundingClientRect().height, style: el.style.height })),
            sourceSize, 'modal height reports leave the original frame height unchanged');

          await alpha.click();
          const detail = shell.locator('.wsv-detail-body:visible').filter({ hasText: 'Interactive Alpha detail.' });
          await detail.waitFor();
          const beta = shell.locator('.wsv-tile').filter({ hasText: 'Target Beta' });
          await beta.click();
          await shell.locator('.wsv-detail-body:visible').filter({ hasText: 'Interactive Beta detail.' }).waitFor();
          await tab.screenshot({ path: path.join(artifacts, hostKind + '-' + exit + '.png') });
          await sourceSurvives();
          if (exit === 'Escape') {
            await beta.focus();
            await beta.press('Escape');
            await shell.locator('.wsv-detail-body:visible').waitFor({ state: 'hidden' });
            assert(await modal.isVisible(), 'first Escape consumes the active detail before fullscreen');
            await beta.press('Escape');
          } else if (exit === 'host-close') {
            await modal.locator('.wsv-fullscreen-close').click();
          } else {
            await shell.locator('[data-cam="zoom"]').click();
          }
          await modal.waitFor({ state: 'hidden' });
          await sourceSurvives();
          assert.equal(await page.locator('iframe.wsv-fullscreen-frame').count(), 0, 'closing releases the modal document');
          console.log('PASS', hostKind, exit, JSON.stringify(geometry));
        }
        assert.deepEqual(errors, [], hostKind + ' production page errors');
      } catch (error) {
        console.error('FAIL', hostKind, 'frames', tab.frames().map(frame => frame.url()), 'page errors', errors);
        await tab.screenshot({ path: path.join(artifacts, hostKind + '-failure.png') }).catch(() => {});
        throw error;
      } finally {
        await tab.close();
      }
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
