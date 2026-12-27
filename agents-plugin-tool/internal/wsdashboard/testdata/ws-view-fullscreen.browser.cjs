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

async function viewportOverlay(tab, modal, modalFrame) {
  const geometry = await modal.evaluate(el => {
    const r = el.getBoundingClientRect();
    const s = el.querySelector('.wsv-fullscreen-sheet').getBoundingClientRect();
    const f = el.querySelector('iframe').getBoundingClientRect();
    return { bodyChild: el.parentElement === document.body, position: getComputedStyle(el).position,
      x: r.x, y: r.y, width: r.width, height: r.height, frameHeight: f.height, frameWidth: f.width,
      sheetX: s.x, sheetY: s.y, sheetWidth: s.width, sheetHeight: s.height,
      viewportWidth: innerWidth, viewportHeight: innerHeight,
      cornerVisible: el.contains(document.elementFromPoint(innerWidth - 8, innerHeight - 8)) };
  });
  assert(geometry.bodyChild, 'fullscreen escapes the card/bubble and is owned by the host body');
  assert.equal(geometry.position, 'fixed');
  assert(Math.abs(geometry.x) <= 1 && Math.abs(geometry.y) <= 1, JSON.stringify(geometry));
  assert(Math.abs(geometry.width - geometry.viewportWidth) <= 2, JSON.stringify(geometry));
  assert(Math.abs(geometry.height - geometry.viewportHeight) <= 2, JSON.stringify(geometry));
  const mobile = geometry.viewportWidth <= 640;
  const sheetWidth = Math.min(1280, geometry.width - (mobile ? 16 : 32));
  assert(Math.abs(geometry.sheetX - (geometry.width - sheetWidth) / 2) <= 1, JSON.stringify(geometry));
  assert.equal(geometry.sheetY, mobile ? 46 : 52);
  assert(Math.abs(geometry.sheetWidth - sheetWidth) <= 2, JSON.stringify(geometry));
  assert(Math.abs(geometry.sheetHeight - (geometry.height - (mobile ? 54 : 64))) <= 2, JSON.stringify(geometry));
  assert(Math.abs(geometry.frameWidth - geometry.sheetWidth) <= 2, JSON.stringify(geometry));
  const headerHeight = geometry.sheetHeight - geometry.frameHeight;
  assert(headerHeight >= 36 && headerHeight <= 48,
    'modal iframe fills the available height beneath its header: ' + JSON.stringify(geometry));
  assert(geometry.cornerVisible, 'overlay remains visible outside the source scrollport');
  assert.equal(await modalFrame.evaluate(el => el.matches('.doc-frame')), false,
    'fullscreen iframe is excluded from ordinary document sizing/virtualization');
  assert.equal(await tab.locator('.wsv-fullscreen:visible').count(), 1);
  return geometry;
}

// Observe native lifecycle operations without replacing delivery or rendering.
async function instrumentModalObservers(page) {
  await page.evaluate(() => {
    const Native = window.MutationObserver;
    window.__fullscreenObservers = [];
    window.MutationObserver = class extends Native {
      constructor(callback) {
        const record = { active: false, callbacks: 0 };
        super((records, observer) => { record.callbacks++; callback(records, observer); });
        this.record = record;
        window.__fullscreenObservers.push(record);
      }
      observe(target, options) {
        this.record.active = true;
        this.record.source = target === document.body && options.childList && options.subtree;
        this.record.theme = target === document.documentElement && options.attributeFilter?.includes('data-theme');
        return super.observe(target, options);
      }
      disconnect() { this.record.active = false; return super.disconnect(); }
    };
  });
}

async function observerStart(page, tab) {
  return { source: await page.evaluate(() => window.__fullscreenObservers.length),
    theme: await tab.evaluate(() => window.__fullscreenObservers.length) };
}

async function modalObservers(page, tab, first) {
  const read = (context, start, kind) => context.evaluate(({ start, kind }) =>
    window.__fullscreenObservers.map((record, index) => ({ ...record, index }))
      .filter(record => record.index >= start && record[kind]), { start, kind });
  const source = await read(page, first.source, 'source');
  const theme = await read(tab, first.theme, 'theme');
  assert(source.some(record => record.active), 'session source-removal observer is active');
  assert(theme.some(record => record.active), 'top theme observer is active');
  assert.equal(await page.locator('.wsv-fullscreen').count(), 0, 'no duplicate modal in session L1');
  assert.equal(await tab.locator('.wsv-fullscreen:visible').count(), 1, 'one modal in Top');
  assert.deepEqual(await overflow(tab), { root: 'hidden', body: 'hidden' }, 'Top owns scroll lock');
  return { source: source.map(record => record.index), theme: theme.map(record => record.index) };
}

async function observersClosed(page, tab, indices) {
  for (const [context, owned, label] of [[page, indices.source, 'session source'], [tab, indices.theme, 'top theme']]) {
    await context.waitForFunction(indices => indices.every(index => !window.__fullscreenObservers[index].active), owned);
    assert(await context.evaluate(indices => indices.every(index => !window.__fullscreenObservers[index].active), owned),
      'closing disconnects ' + label + ' observers');
  }
}

async function overflow(page) {
  return page.evaluate(() => ({ root: document.documentElement.style.overflow, body: document.body.style.overflow }));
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
          if (!(await panel.evaluate(el => el.hasAttribute('data-open')))) await panel.locator('.entry-panel-head').click();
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
        await instrumentModalObservers(page);
        await instrumentModalObservers(tab);

        async function sourceSurvives() {
          assert(await source.evaluate(() => window.__fullscreenSentinel === window.__fullscreenSavedSentinel
            && window.__fullscreenSentinel.count === 7
            && window.__fullscreenSavedShell === document.querySelectorAll('.wsv-canvas-shell')[1]),
          hostKind + ' original document JS and live shell survive fullscreen');
          assert.equal(await sourceLocator.count(), 1, 'original inline frame remains mounted');
        }

        // Each exit path starts from the actual diagram toolbar in its clipped host.
        for (const exit of ['Escape', 'host-close', 'toolbar']) {
          const beforeOverflow = await overflow(page);
          const beforeTopOverflow = await overflow(tab);
          const firstObserver = await observerStart(page, tab);
          await target.locator('[data-cam="zoom"]').click();
          const modal = tab.locator('.wsv-fullscreen:visible');
          const modalFrame = modal.locator('iframe.wsv-fullscreen-frame');
          const focused = await contentFrame(modalFrame);
          await focused.waitForFunction(() => document.documentElement.classList.contains('wsv-focused'));
          const observers = await modalObservers(page, tab, firstObserver);
          const shell = focused.locator('.wsv-canvas-shell:visible');
          assert.equal(await shell.count(), 1, 'only the requested diagram is focused');
          const alpha = shell.locator('.wsv-tile').filter({ hasText: 'Target Alpha' });
          await alpha.waitFor();
          assert.equal(await focused.locator('.wsv-tile:visible').filter({ hasText: 'Other node' }).count(), 0,
            'fullscreen selects the second diagram rather than the whole document');
          assert.equal(await shell.locator('[data-cam="zoom"]').getAttribute('aria-label'), 'Exit fullscreen');
          const geometry = await viewportOverlay(tab, modal, modalFrame);
          const widthButton = modal.locator('.wsv-fullscreen-width');
          assert.equal(await widthButton.getAttribute('aria-pressed'), 'false', 'every reopen resets width');
          assert.equal(await widthButton.isVisible(), true);
          // Deliberately zoom away from fit, then observe the real camera refit.
          const world = shell.locator('.wsv-cam-world');
          await shell.locator('[data-cam="in"]').click();
          const zoomed = await world.getAttribute('style');
          await widthButton.click();
          assert.equal(await widthButton.getAttribute('aria-pressed'), 'true');
          await modal.locator('.wsv-fullscreen-sheet.wsv-fullscreen-extended').waitFor();
          assert.equal((await modal.locator('.wsv-fullscreen-sheet').boundingBox()).width, geometry.width - 32);
          await focused.waitForFunction(before => document.querySelector('.wsv-focused-diagram .wsv-cam-world').getAttribute('style') !== before, zoomed);
          assert.equal(await shell.locator('[data-dock="fit"]').getAttribute('aria-pressed'), 'true');
          await widthButton.click();
          assert.equal(await widthButton.getAttribute('aria-pressed'), 'false');
          await viewportOverlay(tab, modal, modalFrame);

          assert.deepEqual(await overflow(page), beforeOverflow, 'session L1 stays unlocked');
          assert.equal(await page.locator('.wsv-fullscreen').count(), 0, 'no duplicate L1 modal');
          assert(await tab.evaluate(() => !document.documentElement.hasAttribute('data-fdim')),
            'Top modal does not double dim through the shell');

          const sourceSize = await sourceLocator.evaluate(el => ({ height: el.getBoundingClientRect().height, style: el.style.height }));
          const sourceWidth = await sourceLocator.evaluate(el => el.getBoundingClientRect().width);
          assert(geometry.width > sourceWidth + 50, hostKind + ' overlay escapes the narrow card/bubble');

          for (const theme of ['light', 'dark']) {
            await tab.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
            await tab.locator('iframe.sframe.on').evaluate((el, theme) => {
              el.contentWindow.postMessage({ wsShell: 'theme', theme }, location.origin);
            }, theme);
            await focused.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
            await source.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme);
          }

          // Observe delivery after the production listener, then drain its queued
          // animation frames before asserting that modal height cannot resize either frame.
          await tab.evaluate(() => {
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
          await tab.waitForFunction(() => window.__fullscreenHeightSeen);
          await viewportOverlay(tab, modal, modalFrame);
          assert.deepEqual(await sourceLocator.evaluate(el => ({ height: el.getBoundingClientRect().height, style: el.style.height })),
            sourceSize, 'modal height reports leave the original frame height unchanged');

          assert.equal(await shell.locator('.wsv-side-sheet,.wsv-glass-popover').count(), 0,
            'flowchart retires side-sheet and glass popover in favor of 3-tier cards');
          await alpha.locator('.wsv-tile-detail:visible').filter({ hasText: 'Interactive Alpha detail.' }).waitFor();
          await alpha.click();
          await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-tile[data-node-id="A"]')?.getAttribute('data-ws-active') === 'true');
          const beta = shell.locator('.wsv-tile').filter({ hasText: 'Target Beta' });
          await beta.locator('.wsv-tile-detail:visible').filter({ hasText: 'Interactive Beta detail.' }).waitFor();
          await beta.click();
          await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-tile[data-node-id="B"]')?.getAttribute('data-ws-active') === 'true');
          await tab.screenshot({ path: path.join(artifacts, hostKind + '-' + exit + '.png') });
          await sourceSurvives();
          if (exit === 'Escape') {
            await beta.focus();
            await beta.press('Escape');
            await focused.waitForFunction(() => document.querySelector('.wsv-focused-diagram .wsv-tile[data-node-id="B"]')?.getAttribute('data-ws-active') === 'false');
            assert(await modal.isVisible(), 'first Escape consumes the active flowchart selection before fullscreen');
            await beta.press('Escape');
          } else if (exit === 'host-close') {
            await widthButton.click(); // the next reopen must reset this extended state
            await modal.locator('.wsv-fullscreen-close').click();
          } else {
            await shell.locator('[data-cam="zoom"]').click();
          }
          await modal.waitFor({ state: 'hidden' });
          await observersClosed(page, tab, observers);
          assert.deepEqual(await overflow(page), beforeOverflow, 'closing preserves session overflow');
          assert.deepEqual(await overflow(tab), beforeTopOverflow, 'closing restores Top overflow');
          await sourceSurvives();
          assert.equal(await tab.locator('iframe.wsv-fullscreen-frame').count(), 0, 'closing releases the modal document');
          await tab.waitForFunction(() => !document.documentElement.hasAttribute('data-fdim'));
          console.log('PASS', hostKind, exit, JSON.stringify(geometry));
        }

        // Child-list changes unrelated to the original source must reach the
        // source observer without dismissing the modal. Removing that source
        // then closes it and releases every observer before it can affect a reopen.
        const beforeOverflow = await overflow(page);
        const beforeTopOverflow = await overflow(tab);
        let firstObserver = await observerStart(page, tab);
        await target.locator('[data-cam="zoom"]').click();
        const removalModal = tab.locator('.wsv-fullscreen:visible');
        await contentFrame(removalModal.locator('iframe.wsv-fullscreen-frame'));
        let observers = await modalObservers(page, tab, firstObserver);
        assert.deepEqual(await overflow(page), beforeOverflow, 'source-removal modal leaves session unlocked');
        const sourceObserver = await page.evaluate(indices => indices.find(index => window.__fullscreenObservers[index].source), observers.source);
        const callbacks = await page.evaluate(index => window.__fullscreenObservers[index].callbacks, sourceObserver);
        await page.evaluate(() => {
          const unrelated = document.createElement('div');
          document.body.appendChild(unrelated);
          unrelated.appendChild(document.createTextNode('Unrelated host update'));
          unrelated.remove();
        });
        await page.waitForFunction(({ index, callbacks }) => window.__fullscreenObservers[index].callbacks > callbacks,
          { index: sourceObserver, callbacks });
        assert(await removalModal.isVisible(), 'unrelated child-list mutations keep fullscreen open');
        await sourceSurvives();
        await sourceLocator.evaluate(el => {
          window.__fullscreenRemovedSource = el;
          window.__fullscreenSourceParent = el.parentNode;
          window.__fullscreenSourceNext = el.nextSibling;
          el.remove();
        });
        await page.waitForFunction(() => !window.__fullscreenRemovedSource.isConnected);
        await removalModal.waitFor({ state: 'hidden' });
        assert.deepEqual(await overflow(page), beforeOverflow, 'source removal preserves session overflow');
        assert.deepEqual(await overflow(tab), beforeTopOverflow, 'source removal restores Top overflow');
        await observersClosed(page, tab, observers);
        console.log('PASS', hostKind, 'source removal closes modal and disconnects observers');

        // Reinsert the same DOM node as a fresh browsing context, then navigate
        // through the production warm-swap path while its modal is open.
        await page.evaluate(() => window.__fullscreenSourceParent.insertBefore(
          window.__fullscreenRemovedSource, window.__fullscreenSourceNext));
        const reopenedSource = await contentFrame(sourceLocator);
        const reopenedTarget = reopenedSource.locator('.wsv-canvas-shell').nth(1);
        await reopenedTarget.locator('.wsv-tile').filter({ hasText: 'Target Alpha' }).waitFor();
        firstObserver = await observerStart(page, tab);
        await reopenedTarget.locator('[data-cam="zoom"]').click();
        const swapModal = tab.locator('.wsv-fullscreen:visible');
        await contentFrame(swapModal.locator('iframe.wsv-fullscreen-frame'));
        observers = await modalObservers(page, tab, firstObserver);
        assert.deepEqual(await overflow(page), beforeOverflow, 'warm-swap modal leaves session unlocked');
        await page.evaluate(() => {
          window.__fullscreenSessionIdentity = {};
          window.__fullscreenSavedSessionIdentity = window.__fullscreenSessionIdentity;
          document.body.appendChild(document.createElement('div')).remove();
        });
        // The microtask checkpoint delivers the mutation before this assertion.
        assert(await swapModal.isVisible(), 'a reopened modal survives mutations after the old source observer disconnected');
        await page.waitForFunction(() => typeof window.wsCanSwapSession === 'function' && window.wsCanSwapSession());
        await tab.locator('iframe.sframe.on').evaluate(el => el.contentWindow.postMessage({
          wsShell: 'swap', rid: 'fullscreenempty', path: '/s/fullscreenempty', hash: '', anchor: '',
        }, location.origin));
        await page.waitForFunction(() => location.pathname === '/s/fullscreenempty'
          && !document.querySelector('.wsv-fullscreen') && !window.__fullscreenRemovedSource.isConnected);
        assert(await page.evaluate(() => window.__fullscreenSessionIdentity === window.__fullscreenSavedSessionIdentity),
          'production navigation preserves the session document while replacing its source frames');
        await swapModal.waitFor({ state: 'hidden' });
        assert.equal(await tab.locator('iframe.wsv-fullscreen-frame').count(), 0);
        assert.deepEqual(await overflow(page), beforeOverflow, 'session swap preserves session overflow');
        assert.deepEqual(await overflow(tab), beforeTopOverflow, 'session swap restores Top overflow');
        await observersClosed(page, tab, observers);
        console.log('PASS', hostKind, 'production warm swap disconnects source and closes modal');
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
