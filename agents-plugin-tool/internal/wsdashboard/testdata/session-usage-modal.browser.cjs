// Chromium acceptance for the session telemetry modal (session-usage-modal.ts):
// the context bar click opens a body-level dialog with the session tree badge,
// range switching over real ledger rows, View D's ten-column table, SSE swap
// survival, focus in/trap/restore, Escape and backdrop close, 404/error/empty
// states, the compact ring, and reduced motion. argv: <base> [captureDir]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { costFixture, assertVisibleCosts } = require('./usage-token-fixture.cjs');
const base = process.argv[2];
const captureDir = process.argv[3] || '';
const until = (frame, fn, arg) => frame.waitForFunction(fn, arg);
const isOpen = state => {
 const b = document.querySelector('.ssu-back');
 return !!b && b.classList.contains('open') && (!state || b.getAttribute('data-state') === state);
};
const isClosed = () => {
 const b = document.querySelector('.ssu-back');
 return !b || !b.classList.contains('open');
};
const openEvent = id => document.dispatchEvent(new CustomEvent('ws:session-usage-open', { detail: { replyId: id } }));

async function openFrame(tab, id) {
 await tab.goto(base + '/s/' + id);
 const frameEl = tab.locator('iframe.sframe.on');
 await frameEl.waitFor({ state: 'visible' });
 const page = await (await frameEl.elementHandle()).contentFrame();
 await page.locator('#r-ctx .sb-top .sb-ctx').waitFor();
 await page.waitForFunction(() => document.querySelectorAll('#r-ctx .sb-segment').length > 0);
 return page;
}

// hostFrame mounts a framed session page in a same-origin iframe (a top-level
// load serves the shell), as the Companion host does.
async function hostFrame(tab, src, style) {
 await tab.route('**/qa-host', r => r.fulfill({ contentType: 'text/html', body: '<!doctype html><body style="margin:0"></body>' }));
 await tab.goto(base + '/qa-host', { waitUntil: 'domcontentloaded' });
 await tab.evaluate(([s, css]) => {
  const f = document.createElement('iframe');
  f.id = 'hf';
  f.style.cssText = css;
  f.src = s;
  document.body.appendChild(f);
 }, [src, style || 'display:block;width:100vw;height:100vh;border:0']);
 const frame = await (await tab.waitForSelector('#hf')).contentFrame();
 await frame.locator('#r-ctx .sb-ctx').waitFor({ state: 'attached' });
 return frame;
}

// Everything the assertions read from the open dialog.
const modalFacts = () => {
 const back = document.querySelector('.ssu-back');
 const pop = back.querySelector('[role="dialog"]');
 const kpis = Array.from(back.querySelectorAll('.ssu-kpi')).map(k => ({ label: k.querySelector('span').textContent, value: k.querySelector('b').textContent, title: k.querySelector('b').title }));
 return {
  parent: back.parentElement === document.body, inCtx: document.getElementById('r-ctx').contains(back),
  modal: pop.getAttribute('aria-modal'), title: document.getElementById(pop.getAttribute('aria-labelledby')).textContent,
  badge: back.querySelector('.ssu-scope').textContent, badgeHidden: back.querySelector('.ssu-scope').hidden,
  pressed: Array.from(back.querySelectorAll('[data-range][aria-pressed="true"]')).map(b => b.getAttribute('data-range')),
  ranges: Array.from(back.querySelectorAll('[data-range]')).map(b => b.textContent),
  kpis, text: back.textContent, heads: back.querySelectorAll('.up-tv-d-table thead th').length,
  rows: Array.from(back.querySelectorAll('.up-tv-d-row')).filter(r => r.offsetParent).map(r => r.getAttribute('data-harness')),
  foot: (back.querySelector('.up-tv-d-table tfoot td') || {}).textContent,
  spark: back.querySelectorAll('.ssu-spark .up-tv-d-bar').length, sparkLabel: back.querySelector('.ssu-spark > span').textContent,
  note: (back.querySelector('.ssu-note-scope') || {}).textContent,
  status: back.querySelector('.ssu-status').hidden ? '' : back.querySelector('.ssu-status').textContent,
  content: !back.querySelector('.ssu-content').hidden,
  focusIn: back.contains(document.activeElement), focus: document.activeElement && document.activeElement.className,
 };
};

const RANGE_TOTALS = { all: '223,000', '5h': '37,000', '24h': '43,000', '7d': '103,000' };
const RANGE_ACTIVE = { all: '2 / 2', '5h': '1 / 2', '24h': '1 / 2', '7d': '2 / 2' };

(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  const ctx = await browser.newContext({ locale: 'ko-KR', viewport: { width: 1280, height: 860 } });
  applyDefaultTimeouts(ctx);
  const tab = await ctx.newPage();
  const page = await openFrame(tab, 'livesession');
  const row = page.locator('#r-ctx .sb-top');
  const pristine = await page.evaluate(() => document.getElementById('r-ctx').innerHTML);
  let fetches = 0;
  tab.on('request', r => { if (/\/s\/[^/]+\/usage$/.test(new URL(r.url()).pathname)) fetches++; });

  // The hover strip stays self-only while the modal is the tree.
  const strip = await page.evaluate(() => Array.from(document.querySelectorAll('#r-ctx .sb-half .sb-sub')).map(s => s.textContent));
  assert.equal(strip.length, 2, JSON.stringify(strip));
  for (const s of strip) assert.match(s, /이 세션 단독/);

  // A .sb-top click opens the modal with the tree badge.
  let rb = await row.boundingBox();
  await tab.mouse.click(rb.x + rb.width / 2, rb.y + 16);
  await until(page, isOpen, 'data');
  let m = await page.evaluate(modalFacts);
  assert.equal(m.parent, true, 'modal not on body');
  assert.equal(m.inCtx, false, 'modal inside #r-ctx');
  assert.equal(m.modal, 'true');
  assert.equal(m.title, '세션 텔레메트리');
  assert.equal(m.badge, '현재 세션 + 하위 1개 재귀 집계');
  assert.equal(m.badgeHidden, false);
  assert.deepEqual(m.ranges, ['세션 전체', '5H', '24H', '7D']);
  assert.deepEqual(m.pressed, ['all']);
  assert.equal(m.focusIn, true, 'focus did not move into the dialog ' + m.focus);
  assert.ok(!/세션 트리별|하네스·모델별/.test(m.text), 'tree/harness toggle present');
  assert.equal(m.heads, 10, 'table columns ' + m.heads);
  assert.deepEqual(m.kpis.map(k => k.label), ['합계 · 세션 전체', '입력', '출력', '캐시 적중', '턴', '활성 세션', '합산 비용 ($)']);
  assert.ok(m.rows.includes('claude') && m.rows.includes('codex'), JSON.stringify(m.rows));
  assert.equal(fetches, 1, 'fetches per open');

  // Range buttons switch every KPI to that window.
  for (const r of ['5h', '24h', '7d', 'all']) {
   await page.click(`.ssu-back [data-range="${r}"]`);
   m = await page.evaluate(modalFacts);
   assert.deepEqual(m.pressed, [r]);
   assert.equal(m.kpis[0].title, RANGE_TOTALS[r], `${r} total ${JSON.stringify(m.kpis)}`);
   assert.equal(m.kpis[5].value, RANGE_ACTIVE[r], `${r} active`);
   const amount = await page.locator('.ssu-kpi-usd .d-price-value').textContent();
   assert.match(amount, /^\$[\d,.]+/);
   assert.ok(Number.parseFloat(amount.slice(1)) > 0, `${r} has priced usage`);
   assert.equal(amount.endsWith(' · 일부 산정'), r === 'all');
   assert.equal(await page.locator('.ssu-back [data-source="unmatched"] .d-price-amount').textContent(), r === 'all' ? '120,000' : '0');
   assert.match(m.kpis[6].value, /커버/);
   assert.ok(m.foot.endsWith(r === 'all' ? '세션 전체' : r.toUpperCase()), m.foot);
   assert.ok(m.spark >= 1, 'spark bars');
  }
  m = await page.evaluate(modalFacts);
  assert.match(m.sparkLabel, /세션 수명 \d+일 · 일 단위/);
  assert.match(m.note, /하위 1개 세션 누적/);
  assert.equal(fetches, 1, 'range switch refetched');

  // An SSE-style #r-ctx swap leaves the dialog open with its range and focus.
  await page.click('.ssu-back [data-range="24h"]');
  await page.evaluate(html => new Promise(resolve => {
   const ctx = document.getElementById('r-ctx');
   const observer = new MutationObserver(() => { observer.disconnect(); resolve(); });
   observer.observe(ctx, { childList: true });
   ctx.innerHTML = html;
  }), pristine);
  m = await page.evaluate(modalFacts);
  assert.deepEqual(m.pressed, ['24h'], 'swap reset the range');
  assert.equal(m.kpis[0].title, RANGE_TOTALS['24h']);
  assert.equal(m.focusIn, true, 'swap moved focus out');
  assert.equal(await page.evaluate(isOpen, 'data'), true, 'swap closed the modal');

  // Tab stays inside the dialog.
  for (let i = 0; i < 40; i++) {
   await tab.keyboard.press(i % 7 === 6 ? 'Shift+Tab' : 'Tab');
   assert.equal(await page.evaluate(() => document.querySelector('.ssu-back').contains(document.activeElement)), true, 'focus escaped at ' + i);
  }

  // Escape closes; focus returns to the meter.
  await tab.keyboard.press('Escape');
  await until(page, isClosed);
  assert.equal(await page.evaluate(() => document.activeElement === document.querySelector('#r-ctx .sb-ctx')), true, 'focus not restored');

  // Keyboard open from the meter, then a backdrop click closes it.
  await page.locator('#r-ctx .sb-ctx').focus();
  await tab.keyboard.press('Enter');
  await until(page, isOpen, 'data');
  m = await page.evaluate(modalFacts);
  assert.deepEqual(m.pressed, ['24h'], 'range kept across close');
  assert.equal(fetches, 2, 'one fetch per open');
  // The dialog leaves at least 8px beside it and 42px below it inside the frame.
  const fb = await tab.locator('iframe.sframe.on').boundingBox();
  await tab.mouse.click(fb.x + 4, fb.y + fb.height - 6);
  await until(page, isClosed);
  assert.equal(await page.evaluate(() => document.activeElement === document.querySelector('#r-ctx .sb-ctx')), true, 'focus not restored after backdrop');

  // 404: unavailable, never the global usage data.
  await page.evaluate(openEvent, 'ghostsession');
  await until(page, isOpen, 'unavailable');
  m = await page.evaluate(modalFacts);
  assert.match(m.status, /사용할 수 없습니다/);
  assert.equal(m.content, false, 'unavailable shows data');
  assert.equal(m.badgeHidden, true);
  await tab.keyboard.press('Escape');
  await until(page, isClosed);

  // Network error, then a 200 with no usage (empty).
  await tab.route('**/s/livesession/usage', r => r.abort());
  await page.evaluate(openEvent, 'livesession');
  await until(page, isOpen, 'error');
  assert.match((await page.evaluate(modalFacts)).status, /불러오지 못했습니다/);
  await tab.keyboard.press('Escape');
  await until(page, isClosed);
  await tab.unroute('**/s/livesession/usage');
  await tab.route('**/s/livesession/usage', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({
   schemaVersion: 1, scope: 'session_tree', rootReplyId: 'livesession', descendantCount: 0, self: {},
   treeMatrix: { schemaVersion: 1, scope: 'session_tree', pricing: {}, activeSessionsAll: 0, activeSessionsRolling: {}, hourlyStart: 0, hourlyCount: 840, hourly: [], harnesses: {} } }) }));
  await page.evaluate(openEvent, 'livesession');
  await until(page, isOpen, 'empty');
  m = await page.evaluate(modalFacts);
  assert.match(m.status, /토큰 사용이 없습니다/);
  assert.equal(m.badge, '현재 세션 · 하위 세션 없음');
  await tab.keyboard.press('Escape');
  await until(page, isClosed);
  await tab.unroute('**/s/livesession/usage');

  // Reduced motion: the dialog does not animate.
  await tab.emulateMedia({ reducedMotion: 'reduce' });
  await page.evaluate(openEvent, 'livesession');
  await until(page, isOpen, 'data');
  const motion = await page.evaluate(() => ['.ssu-back', '.ssu-pop'].map(s =>
   getComputedStyle(document.querySelector(s)).transitionDuration.split(',').every(d => parseFloat(d) === 0)));
  assert.ok(motion.every(Boolean), 'reduced motion still animates ' + JSON.stringify(motion));
  await tab.keyboard.press('Escape');
  await until(page, isClosed);
  await tab.emulateMedia({ reducedMotion: 'no-preference' });

  // The compact ring (Companion messenger iframe) opens the same modal.
  {
   const host = await ctx.newPage();
   const cp = await hostFrame(host, '/s/livesession?frame=1&compact=1', 'width:420px;height:640px;border:0');
   await cp.waitForFunction(() => document.documentElement.getAttribute('data-compact') === '1' &&
    document.querySelector('#r-ctx .sb-ctx').getBoundingClientRect().width > 0);
   const box = await cp.locator('#r-ctx .sb-ctx').boundingBox();
   await host.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
   await until(cp, isOpen, 'data');
   const cm = await cp.evaluate(modalFacts);
   assert.equal(cm.badge, '현재 세션 + 하위 1개 재귀 집계');
   assert.equal(cm.inCtx, false);
   assert.equal(cm.heads, 10);
   await host.keyboard.press('Escape');
   await until(cp, isClosed);
   await host.close();
  }

  // Use the same explicit source split as the global telemetry captures.
  {
   const cap = await ctx.newPage();
   const { session } = costFixture(Date.now());
   await cap.route('**/s/livesession/usage', route => route.fulfill({ json: session }));
   await cap.setViewportSize({ width: 1280, height: 860 });
   const cf = await hostFrame(cap, '/s/livesession?frame=1');
   await cf.waitForFunction(() => document.querySelectorAll('#r-ctx .sb-segment').length > 0);
   for (const width of captureDir ? [1280, 960, 760, 420] : [1280, 420]) {
    await cap.setViewportSize({ width, height: 860 });
    await cf.evaluate(openEvent, 'livesession');
    await until(cf, isOpen, 'data');
    await cf.click('.ssu-back [data-range="all"]');
    await cap.mouse.move(0, 0);
    const dialog = cf.locator('.ssu-back.open');
    await dialog.evaluate(async back => {
     await document.fonts.ready;
     await Promise.all(back.getAnimations({ subtree: true }).filter(a => a instanceof CSSTransition).map(a => a.finished));
    });
    await assertVisibleCosts(dialog);
    assert.equal(await dialog.locator('.ssu-kpi-usd small').innerText(), '커버 60.0%');
    if (captureDir) await cap.screenshot({ path: path.join(captureDir, `ssu-impl-${width}.png`) });
    await dialog.locator('[data-range="5h"]').click();
    assert.equal(await dialog.locator('.ssu-kpi-usd .d-price-value').innerText(), '$0.00');
    assert.equal(await dialog.locator('.ssu-kpi-usd small').innerText(), '커버 —');
    await cap.keyboard.press('Escape');
    await until(cf, isClosed);
   }
   await cap.close();
  }
  // Mockup reference captures (showcase "modal" mode).
  if (captureDir && process.env.WS_CTX_BAR_MOCKUP) {
   for (const width of [1280, 960, 760]) {
    const mp = await ctx.newPage();
    await mp.setViewportSize({ width, height: 860 });
    await mp.goto('file://' + process.env.WS_CTX_BAR_MOCKUP);
    await mp.click('.show [data-mode="modal"]');
    await mp.locator('.mback.open [role="dialog"]').waitFor();
    await mp.screenshot({ animations: 'disabled', path: path.join(captureDir, `ssu-mock-${width}.png`) });
    await mp.close();
   }
  }
  if (captureDir) console.log('captures:', fs.readdirSync(captureDir).join(' '));
  console.log('session usage modal: ok');
 } finally {
  await browser.close();
 }
})().catch(err => {
 console.error(err);
 process.exit(1);
});
