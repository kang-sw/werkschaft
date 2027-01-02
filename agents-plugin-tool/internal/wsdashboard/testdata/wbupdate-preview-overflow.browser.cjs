'use strict';
// Run through TestWbUpdatePreviewOverflowBrowser on an isolated daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [base, controlUrl, visualOut] = process.argv.slice(2);
const parsed = new URL(base);
assert(['localhost', '127.0.0.1', '[::1]'].includes(parsed.hostname) && parsed.port !== '29417');

async function activeSessionFrame(tab) {
  await tab.waitForFunction(() => {
    const el = document.querySelector('iframe.sframe.on');
    return Boolean(el && el.contentDocument && el.contentDocument.documentElement?.getAttribute('data-mode') === 'history');
  });
  const handle = await tab.locator('iframe.sframe.on').elementHandle();
  assert(handle, 'active sframe handle missing');
  const frame = await handle.contentFrame();
  assert(frame, 'active sframe contentFrame missing');
  return frame;
}

async function waitForOverflowState(page, panelId, expected) {
  await page.waitForFunction(([id, want]) => {
    const card = document.querySelector(`[data-wb-element="${id}"]`);
    const body = card ? card.querySelector('.wbupdate-panel-body') : null;
    if (!body) return false;
    const hasAttr = body.getAttribute('data-overflow') === '1';
    const afterDisplay = getComputedStyle(body, '::after').display;
    return want ? (hasAttr && afterDisplay === 'block') : (!hasAttr && afterDisplay === 'none');
  }, [panelId, expected]);
}

async function readCardMetrics(page, panelId) {
  return page.evaluate(id => {
    const card = document.querySelector(`[data-wb-element="${id}"]`);
    if (!card) return null;
    const body = card.querySelector('.wbupdate-panel-body');
    const kicker = body ? body.querySelector('p.wbupdate-preview-kicker') : null;
    const csBody = body ? getComputedStyle(body) : null;
    const csAfter = body ? getComputedStyle(body, '::after') : null;
    const csKicker = kicker ? getComputedStyle(kicker) : null;
    return {
      isPair: card.classList.contains('wbupdate-pair'),
      hasBody: Boolean(body),
      scrollHeight: body ? body.scrollHeight : 0,
      clientHeight: body ? body.clientHeight : 0,
      dataOverflow: body ? body.getAttribute('data-overflow') : null,
      afterDisplay: csAfter ? csAfter.display : null,
      afterBg: csAfter ? csAfter.backgroundImage : null,
      paddingTop: csBody ? csBody.paddingTop : null,
      paddingBottom: csBody ? csBody.paddingBottom : null,
      maxHeight: csBody ? csBody.maxHeight : null,
      bodyText: body ? body.textContent : '',
      hasKicker: Boolean(kicker),
      kickerText: kicker ? kicker.textContent : null,
      kickerFontSize: csKicker ? csKicker.fontSize : null,
      kickerLineHeight: csKicker ? csKicker.lineHeight : null,
      kickerWhiteSpace: csKicker ? csKicker.whiteSpace : null,
      kickerTextOverflow: csKicker ? csKicker.textOverflow : null,
      kickerMarginBottom: csKicker ? csKicker.marginBottom : null,
      kickerColor: csKicker ? csKicker.color : null,
      bodyColor: csBody ? csBody.color : null,
    };
  }, panelId);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 1100 },
      reducedMotion: 'reduce',
      locale: 'ko-KR',
      colorScheme: 'dark',
    });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    const tab = await context.newPage();
    applyDefaultTimeouts(tab);
    const errors = [];
    const consoleErrors = [];
    tab.on('console', m => {
      if (m.type() === 'error' && !/\/api\/(locks|alerts\/history)\b/.test(m.location().url || '')) {
        consoleErrors.push(m.text() + ' ' + JSON.stringify(m.location()));
      }
    });
    tab.on('pageerror', e => errors.push(e.message));
    await tab.route('**/favicon.ico', route => route.fulfill({ status: 204 }));
    await tab.route('**/api/config/snapshot?**', route => route.fulfill({
      json: { entries: [], scope: new URL(route.request().url()).searchParams.get('scope') },
    }));

    const t0 = Date.now();
    const mark = msg => console.log(`[+${Date.now() - t0}ms] ${msg}`);
    mark('goto start');
    await tab.goto(base + '/s/overflowsession');
    mark('goto done');
    const page = await activeSessionFrame(tab);
    mark('frame ready');
    const convo = page.locator('#convo');
    if (!(await convo.isVisible())) {
      await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
    }
    await convo.waitFor({ state: 'visible' });
    mark('convo visible');
    await tab.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
    await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));

    // Wait for all 8 fixture cards and the standalone overflow module to settle.
    for (const id of ['p871', 'p903', 'p932', 'p948', 'p949', 'p951', 'p960', 'p970']) {
      await page.locator(`[data-wb-element="${id}"] .wbupdate-panel-body`).waitFor({ state: 'attached' });
    }
    await waitForOverflowState(page, 'p949', true);
    await waitForOverflowState(page, 'p960', true);
    await waitForOverflowState(page, 'p871', false);
    await waitForOverflowState(page, 'p903', false);
    await waitForOverflowState(page, 'p932', false);
    await waitForOverflowState(page, 'p948', false);
    await waitForOverflowState(page, 'p951', false);
    mark('initial states settled');

    // 1. Verify Option 1 kicker styling and clean body ink on all 4 archetypes + overflowing cards.
    for (const id of ['p871', 'p903', 'p932', 'p948', 'p949', 'p960']) {
      const m = await readCardMetrics(page, id);
      assert(m && m.hasKicker, `${id}: missing Option 1 kicker`);
      assert.equal(m.kickerFontSize, '11px', `${id}: kicker font-size`);
      assert.equal(m.kickerLineHeight, '15px', `${id}: kicker line-height`);
      assert.equal(m.kickerWhiteSpace, 'nowrap', `${id}: kicker white-space`);
      assert.equal(m.kickerTextOverflow, 'ellipsis', `${id}: kicker text-overflow`);
      assert.equal(m.kickerMarginBottom, '1px', `${id}: kicker margin-bottom must beat .wbupdate-panel-body.md :is(p, ...)`);
      assert.notEqual(m.kickerColor, m.bodyColor, `${id}: kicker uses muted ink distinct from body ink`);
      assert(!/(^|\n)[+-]\s/.test(m.bodyText), `${id}: no raw +/- diff markers`);
    }

    const m871 = await readCardMetrics(page, 'p871');
    const m903 = await readCardMetrics(page, 'p903');
    const m932 = await readCardMetrics(page, 'p932');
    const m948 = await readCardMetrics(page, 'p948');
    const m949 = await readCardMetrics(page, 'p949');
    const m951 = await readCardMetrics(page, 'p951');
    const m960 = await readCardMetrics(page, 'p960');
    console.log('metrics', JSON.stringify({ m871, m903, m932, m948, m949, m951, m960 }));

    assert(m871.kickerText.includes('3. 롤아웃 단계'), 'p871 kicker');
    assert(m903.kickerText.includes('검증 항목 표'), 'p903 kicker');
    assert(m932.isPair && m932.kickerText.includes('메모리·힙'), 'p932 paired ws:view kicker');
    assert(m948.kickerText.includes('외 ') && m948.kickerText.includes('곳 변경'), 'p948 localized other_changes in kicker: ' + m948.kickerText);
    assert(m949.kickerText.includes('4. 세부 체크리스트'), 'p949 standalone overflowing kicker');
    assert(m960.isPair && m960.kickerText.includes('4. 세부 체크리스트'), 'p960 paired overflowing kicker');
    assert(!m951.hasKicker && m951.bodyText.includes('미리보기 추출 방식'), 'p951 top-lead fallback');

    // 2. Non-overflowing cards keep fade hidden; overflowing cards (standalone & paired) show fade.
    for (const id of ['p871', 'p903', 'p932', 'p948', 'p951']) {
      const m = await readCardMetrics(page, id);
      assert.equal(m.dataOverflow, null, `${id}: non-overflowing card must not set data-overflow`);
      assert.equal(m.afterDisplay, 'none', `${id}: non-overflowing fade must be display:none`);
    }
    for (const id of ['p949', 'p960']) {
      const m = await readCardMetrics(page, id);
      assert.equal(m.dataOverflow, '1', `${id}: overflowing card must set data-overflow="1"`);
      assert.equal(m.afterDisplay, 'block', `${id}: overflowing fade must be display:block`);
    }

    // Optional visual capture BEFORE synthetic DOM mutations / resizes.
    if (visualOut) {
      mark('visual capture start');
      fs.mkdirSync(path.dirname(visualOut), { recursive: true });
      await page.evaluate(() => {
        const convoEl = document.querySelector('#convo');
        if (convoEl) convoEl.scrollTop = 0;
      });
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      await page.locator('#convo').screenshot({ path: visualOut, animations: 'disabled' });
      mark('captured visual: ' + visualOut);
    }

    // 3. Resize toggle: p970 starts non-overflowing on wide viewport, overflows on narrow viewport, returns on wide.
    mark('resize start');
    await tab.setViewportSize({ width: 1400, height: 1100 });
    await page.evaluate(() => {
      const card = document.querySelector('[data-wb-element="p970"]');
      if (card) card.style.width = '720px';
    });
    await waitForOverflowState(page, 'p970', false);
    await page.evaluate(() => {
      const card = document.querySelector('[data-wb-element="p970"]');
      if (card) card.style.width = '240px';
    });
    await waitForOverflowState(page, 'p970', true);
    await page.evaluate(() => {
      const card = document.querySelector('[data-wb-element="p970"]');
      if (card) card.style.width = '720px';
    });
    await waitForOverflowState(page, 'p970', false);
    mark('resize done');

    // 4. Real SSE append adds an overflowing card and sets data-overflow="1".
    mark('sse_append start');
    const res = await fetch(controlUrl + '?action=sse_append', { method: 'POST' });
    assert.equal(res.status, 200, 'sse_append HTTP 200');
    await waitForOverflowState(page, 'p990', true);
    mark('sse_append done');

    // 5. /history-style prepend at top of #r-entries updates data-overflow="1" cleanly.
    mark('prepend start');
    await page.evaluate(() => {
      const entries = document.querySelector('#r-entries') || document.querySelector('#convo');
      const source = document.querySelector('[data-wb-element="p949"]')?.closest('article.wbeffects');
      if (!entries || !source) throw new Error('missing entries or source card');
      const clone = source.cloneNode(true);
      const wrap = clone.querySelector('[data-wb-element="p949"]');
      wrap.setAttribute('data-wb-element', 'p995');
      const body = wrap.querySelector('.wbupdate-panel-body');
      body.removeAttribute('data-overflow');
      entries.prepend(clone);
    });
    await waitForOverflowState(page, 'p995', true);
    mark('prepend done');

    assert.deepEqual(errors, [], 'zero pageerrors');
    assert.deepEqual(consoleErrors, [], 'zero console errors');
    console.log('PASS wbupdate preview overflow browser');
    await context.close();
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
