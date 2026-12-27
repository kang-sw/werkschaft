// TestArticleEscapeRestoreBrowser: Escape inside a sandboxed article restores its maximized panel.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, artifacts] = process.argv.slice(2);
assert.equal(new URL(base).hostname, '127.0.0.1');
assert.notEqual(new URL(base).port, '29417');

const isMaximized = () => document.querySelector('#p1')?.hasAttribute('data-max') === true
  && document.documentElement.hasAttribute('data-board-max');
const isRestored = () => document.querySelector('#p1')?.hasAttribute('data-max') === false
  && !document.documentElement.hasAttribute('data-board-max');

async function showBoard(session) {
  await session.locator('#bcol').waitFor({ state: 'attached' });
  if (!(await session.locator('#bcol').isVisible())) {
    await session.locator('#conv-right-group [data-cv-right="board"], [data-tab="board"]').locator('visible=true').first().click();
  }
  await session.locator('#bcol').waitFor();
  await session.locator('section.topic[data-topic="orbital"]').evaluate(n => {
    if (window.WsBoardAnchor) window.WsBoardAnchor.select(n, { smooth: false });
    for (const details of n.querySelectorAll('div.entry-panel')) window.wbPanel.setOpen(details, true);
  });
}

// Brings the panel's frame into view (the board virtualizes offscreen frames)
// and waits until the host has sized it.
async function panelFrame(session, id) {
  const entry = session.locator('#' + id + ' > .entry-body');
  await entry.locator('> .doc-frame').first().scrollIntoViewIfNeeded();
  const frame = entry.locator('> iframe.doc-frame:not(.doc-frame-next)');
  await frame.waitFor();
  await session.waitForFunction(id => {
    const f = document.querySelector('#' + id + ' > .entry-body > iframe.doc-frame:not(.doc-frame-next)');
    return f && parseFloat(f.style.height) > 500;
  }, id);
  const content = await (await frame.elementHandle()).contentFrame();
  assert(content, 'sandbox document mounted for ' + id);
  return content;
}

async function maximize(session, article) {
  await session.locator('#p1 > .entry-panel-tools > .d-max').click();
  await session.waitForFunction(isMaximized);
  await article.waitForFunction(() => document.documentElement.hasAttribute('data-wb-max'));
}

const focusArticle = article => article.locator('.wsv-deep-trigger').first().click();

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: 'dark', reducedMotion: 'reduce' });
    applyDefaultTimeouts(context);
    const errors = [], external = [];
    context.on('page', page => page.on('pageerror', error => { errors.push(error.message); console.error('PAGE ERROR', error.message); }));
    await context.addInitScript(() => {
      if (self !== top || !navigator.serviceWorker) return;
      Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw new Error('No service workers in browser fixture'); };
    });
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== new URL(base).origin) { external.push(url.href); return route.abort(); }
      return route.continue();
    });

    const host = await context.newPage();
    await host.goto(base + '/s/articlehosts');
    const session = await (await host.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await showBoard(session);
    const other = await panelFrame(session, 'p2');
    const article = await panelFrame(session, 'p1');
    await article.locator('.wsv-art-root').waitFor();

    await session.evaluate(() => {
      window.__escapeLog = [];
      window.__barriers = 0;
      window.addEventListener('message', e => {
        if (e.data && e.data.testBarrier) window.__barriers = e.data.testBarrier;
        if (e.data && e.data.wbDoc === 'escape') {
          console.log('ws-escape-received');
          window.__escapeLog.push({
            docKey: e.data.docKey,
            isActive: navigator.userActivation?.isActive,
            hasBeenActive: navigator.userActivation?.hasBeenActive,
          });
        }
      }, true);
    });
    const escapeCount = () => session.evaluate(() => window.__escapeLog.length);
    // Messages from one frame arrive in order, so once the barrier is in, any
    // Escape relay the article posted before it has been received too.
    let barrier = 0;
    async function assertNotRelayed(before, label) {
      barrier++;
      await article.evaluate(n => parent.postMessage({ testBarrier: n }, '*'), barrier);
      await session.waitForFunction(n => window.__barriers === n, barrier);
      assert.equal(await escapeCount(), before, label + ': no Escape relay');
      assert.equal(await session.evaluate(isMaximized), true, label + ': panel stays maximized');
    }

    // 1. Immediate Escape.
    await maximize(session, article);
    await focusArticle(article);
    await host.keyboard.press('Escape');
    await session.waitForFunction(isRestored);
    console.log('PASS immediate Escape restores');

    // 1. Escape after the host's transient activation expired.
    await maximize(session, article);
    await focusArticle(article);
    const beforeExpired = await escapeCount();
    await session.waitForFunction(() => !!navigator.userActivation && navigator.userActivation.hasBeenActive === true && navigator.userActivation.isActive === false);
    // Every evaluation activates the page, and the sandboxed frame's message
    // arrives after the key press returns. Wait for its receipt on a console
    // event, which reaches Node without touching the page.
    const received = host.waitForEvent('console', m => m.text() === 'ws-escape-received');
    await host.keyboard.press('Escape');
    await received;
    await session.waitForFunction(isRestored);
    const expired = (await session.evaluate(() => window.__escapeLog)).slice(beforeExpired);
    assert.deepEqual(expired, [{ docKey: 'entry:e1', isActive: false, hasBeenActive: true }]);
    console.log('PASS expired-activation Escape restores', JSON.stringify(expired));

    // 2. A frame outside the maximized panel cannot restore it.
    await maximize(session, article);
    assert.equal(await session.evaluate(() => {
      const f = document.querySelector('#p2 > .entry-body > iframe.doc-frame');
      return !!f && f.isConnected && !f.hidden && !f.wbNext && f.getClientRects().length > 0;
    }), true, 'the other panel frame passes the host visibility guards');
    const beforeOther = await escapeCount();
    await other.evaluate(() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })));
    await session.waitForFunction(n => window.__escapeLog.length > n, beforeOther);
    assert.equal((await session.evaluate(() => window.__escapeLog.at(-1))).docKey, 'entry:e2');
    assert.equal(await session.evaluate(isMaximized), true, 'foreign frame Escape keeps the panel maximized');
    console.log('PASS Escape from another panel is ignored');

    // 3a. An article listener that prevents default.
    await focusArticle(article);
    let before = await escapeCount();
    await article.evaluate(() => document.addEventListener('keydown', e => {
      e.preventDefault();
      window.__handledEsc = true;
    }, { capture: true, once: true }));
    await host.keyboard.press('Escape');
    await article.waitForFunction(() => window.__handledEsc === true);
    await assertNotRelayed(before, 'preventDefault');

    // 3b. The static zoom overlay.
    await article.evaluate(() => {
      window.__expandDiagram = window.wbDocExpandDiagram;
      window.wbDocExpandDiagram = (snapshot, fallback) => fallback();
    });
    await article.locator('[data-cam="zoom"]').first().click();
    await article.locator('.wsv-zoom-overlay:not([hidden])').waitFor();
    before = await escapeCount();
    await host.keyboard.press('Escape');
    await article.locator('.wsv-zoom-overlay[hidden]').waitFor({ state: 'attached' });
    await assertNotRelayed(before, 'zoom overlay');
    await article.evaluate(() => { window.wbDocExpandDiagram = window.__expandDiagram; });

    // 3c. A paused animation.
    await focusArticle(article);
    before = await escapeCount();
    await article.evaluate(() => {
      document.documentElement.setAttribute('data-animation-paused', '1');
      window.__pausedEsc = false;
      window.addEventListener('keydown', () => { window.__pausedEsc = true; }, { once: true });
    });
    await host.keyboard.press('Escape');
    await article.waitForFunction(() => window.__pausedEsc === true);
    await assertNotRelayed(before, 'paused animation');
    await article.evaluate(() => document.documentElement.removeAttribute('data-animation-paused'));

    // 3d. Diagram fullscreen, then the next Escape from the article restores.
    await article.locator('[data-cam="zoom"]').first().click();
    await host.locator('.wsv-fullscreen').waitFor();
    await host.keyboard.press('Escape');
    await host.locator('.wsv-fullscreen').waitFor({ state: 'detached' });
    assert.equal(await session.evaluate(isMaximized), true, 'closing fullscreen keeps the panel maximized');
    await focusArticle(article);
    await host.keyboard.press('Escape');
    await session.waitForFunction(isRestored);
    console.log('PASS in-article handled Escape keeps the panel maximized');
    await host.screenshot({ path: path.join(artifacts, 'restored.png') });
    await host.close();

    // 4. Mini chat: the first Escape restores, the second reaches the mini host.
    await context.route('**/__mini-escape-host', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><body style="margin:0"><script>window.__miniEscapes=[];addEventListener("message",e=>{if(e.data&&e.data.wsMiniFrame==="escape")window.__miniEscapes.push(e.data)})</script><iframe id="mini" src="/s/articlehosts?frame=1&compact=1&hide_composer=1" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe></body>' }));
    const miniHost = await context.newPage();
    await miniHost.goto(base + '/__mini-escape-host');
    const mini = await (await miniHost.locator('#mini').elementHandle()).contentFrame();
    await mini.locator('#bcol').waitFor({ state: 'attached' });
    await miniHost.evaluate(() => document.querySelector('#mini').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    await mini.waitForFunction(() => !!window.WsMiniFrameEmitter);
    // Compact chat deliberately hides the board and its tab controls. Expose
    // the fixture board to exercise a real maximized article with the mini
    // emitter active; Escape routing and card state stay production-owned.
    await mini.addStyleTag({ content: `
      :root[data-compact="1"] #bcol { display: block !important; flex: 1; min-height: 0; }
      :root[data-compact="1"] .conv-gal { display: none !important; }
    ` });
    await showBoard(mini);
    const miniArticle = await panelFrame(mini, 'p1');
    await maximize(mini, miniArticle);
    await focusArticle(miniArticle);
    await miniHost.keyboard.press('Escape');
    await mini.waitForFunction(isRestored);
    await mini.waitForFunction(() => document.activeElement === document.querySelector('#p1 > .entry-panel-tools > .d-max'));
    assert.equal(await miniHost.evaluate(() => window.__miniEscapes.length), 0, 'restoring consumes the first Escape');
    await miniHost.keyboard.press('Escape');
    await miniHost.waitForFunction(() => window.__miniEscapes.length === 1);
    assert.equal(await miniHost.evaluate(() => window.__miniEscapes[0].rid), 'articlehosts');
    console.log('PASS mini chat two-Escape sequence');

    assert.deepEqual(external, [], 'assets stay on the daemon origin');
    assert.deepEqual(errors, [], 'no browser errors');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
