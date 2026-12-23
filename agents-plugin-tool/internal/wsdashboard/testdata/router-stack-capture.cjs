// Optional visual comparison for TestRouterStackBrowser. Read the reference's
// rendered history so the screenshots share its actual queries and timestamps.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

module.exports = async function capture(browser, { page, frame, publish }, viewport, dir) {
  const reference = await browser.newPage({ viewport, locale: 'ko-KR', timezoneId: 'Asia/Seoul',
    colorScheme: 'dark', reducedMotion: 'reduce' });
  applyDefaultTimeouts(reference);
  const source = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261217/user-message-ephemeral-router/index.html');
  await reference.goto(pathToFileURL(source).href);
  await reference.locator('#scbadge').click();
  await reference.locator('.hrow').first().waitFor();
  const cards = await reference.evaluate(async () => {
    const entries = [];
    for (const button of document.querySelectorAll('.hrow [data-hact=preview]')) {
      const id = button.dataset.id;
      const current = () => document.querySelector('[data-hact=preview][data-id="' + id + '"]');
      current().click();
      await Promise.resolve();
      const row = current().closest('.hrow');
      const [hour, minute] = row.querySelector('.hrow-time').textContent.split(':').map(Number);
      const kind = row.dataset.route;
      entries.push({
        id, agent: kind === 'sidecar' ? 'whiteboard-executor' : kind === 'explore-a' ? 'explore-a01' : 'explore-b02',
        route: kind === 'sidecar' ? 'sidecar-direct' : kind === 'explore-a' ? 'explore_reuse(explore-a01)' : 'explore_new',
        query: row.querySelector('.hrow-q').textContent, status: 'done',
        dismissed: !!row.querySelector('.is-archived'), sent_at: new Date(2026, 11, 17, hour, minute).getTime(),
        answer: Array.from(row.querySelectorAll('.hrow-preview > div:not(.cite-chips)'), n => n.textContent).join('\n'),
        citations: Array.from(row.querySelectorAll('.cite-chip'), n => n.textContent),
      });
      current().click();
      await Promise.resolve();
    }
    return entries.reverse();
  });
  assert.equal(cards.length, 4);
  assert.ok(cards.every(c => c.answer && c.citations.length && Number.isFinite(c.sent_at)));
  await reference.locator('#spop-close').click();
  // Explore A already existed before the mockup's oldest retained B query.
  // Let it acquire its slot, then evict that early request in the next snapshot.
  const seed = { ...cards.at(-1), id: 'previous', route: 'explore_new', dismissed: true };
  await publish({ generation: 'capture', revision: 1, cards: [seed] });
  await frame.waitForFunction(() => document.querySelector('#scbadge-cnt').textContent === '0/1');
  await publish({ generation: 'capture', revision: 2, cards });
  await frame.waitForFunction(() => {
    const dock = document.querySelector('#erouter-dock');
    return document.querySelector('#scbadge-cnt').textContent === '2/4' &&
      parseFloat(document.querySelector('#convo').style.paddingBottom) >= dock.getBoundingClientRect().height;
  });
  await fs.mkdir(dir, { recursive: true });
  assert.equal(await reference.locator('#scbadge-cnt').textContent(), '2');
  for (const view of [frame, reference]) {
    await view.evaluate(() => document.fonts.ready.then(() => true));
    assert.equal(await view.locator('#spop-stats').textContent(), '전체 4 · 보관 2');
    assert.deepEqual(await view.locator('#erouter-scroll .ecard-query').allTextContents(),
      cards.filter(c => !c.dismissed).reverse().map(c => c.query));
  }
  for (const [tag, tab, view] of [['reference', reference, reference], ['actual', page, frame]]) {
    await tab.mouse.move(0, 0);
    await tab.screenshot({ path: path.join(dir, tag + '-dock.png'), animations: 'disabled' });
    await view.locator('#scbadge').click();
    await view.locator('#sidecar-hist-pop .hrow').first().waitFor();
    assert.deepEqual(await view.locator('.hrow-q').allTextContents(), [...cards].reverse().map(c => c.query));
    await tab.mouse.move(0, 0);
    await tab.screenshot({ path: path.join(dir, tag + '-history.png'), animations: 'disabled' });
    await view.locator('#spop-close').click();
  }
  await reference.close();
  // Capture BOTH localized failure-toast deltas over the settled dock without
  // altering the baseline dock or history comparison images.
  const clearToasts = () => frame.evaluate(() => {
    document.querySelectorAll('#wstoasts .wstoast').forEach(n => n.remove());
  });
  const toast = frame.locator('#wstoasts .wstoast.warn');

  // 1. Actionable Tier routing failure toast (explore_spec_failed + tier_resolution).
  await clearToasts();
  await publish({
    generation: 'capture',
    revision: 3,
    cards,
    runtime_failure: { id: 'capture-rf-tier', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' },
  });
  await toast.locator('.wst-act').waitFor({ state: 'visible' });
  assert.equal(await toast.count(), 1);
  assert.equal(await toast.locator('.wst-body').textContent(), '사전 라우터가 실패했습니다. 티어 라우팅 설정을 확인해 주세요.');
  assert.equal(await toast.locator('.wst-act').count(), 1);
  assert.equal(await toast.locator('.wst-act').textContent(), '티어 라우팅');
  assert.equal(await toast.getAttribute('role'), 'button');
  assert.equal(await toast.evaluate(el => el.classList.contains('click')), true);
  await page.mouse.move(0, 0);
  await page.screenshot({ path: path.join(dir, 'actual-failure-toast.png'), animations: 'disabled' });
  await clearToasts();

  // 2. General pre-router failure toast without Tier routing action (explore_spec_failed + parent_permission_ceiling).
  await publish({
    generation: 'capture',
    revision: 4,
    cards,
    runtime_failure: { id: 'capture-rf-runtime', reason: 'explore_spec_failed', sub_reason: 'parent_permission_ceiling' },
  });
  await toast.waitFor({ state: 'visible' });
  assert.equal(await toast.count(), 1);
  assert.equal(await toast.locator('.wst-body').textContent(), '사전 라우터가 실패했습니다.');
  assert.equal(await toast.locator('.wst-acts').count(), 0);
  assert.equal(await toast.locator('.wst-act').count(), 0);
  assert.equal(await toast.getAttribute('role'), null);
  assert.equal(await toast.evaluate(el => el.classList.contains('click')), false);
  await page.mouse.move(0, 0);
  await page.screenshot({ path: path.join(dir, 'actual-runtime-failure-toast.png'), animations: 'disabled' });
  await clearToasts();

  await fs.writeFile(path.join(dir, 'index.html'), [
    '<!doctype html><meta charset="utf-8"><title>Router stack comparison</title>',
    '<style>body{background:#141518;color:#e7e7e4;font:16px system-ui}main{display:grid;grid-template-columns:1fr 1fr;gap:8px}img{width:100%}</style>',
    '<p>Both history menus show 4 total and 2 dismissed. Bottom row compares the actionable Tier-routing failure toast and the general non-tier failure toast side by side over the unchanged dock. Select an image for full size.</p><main>',
    '<b>Approved mockup · badge shows 2 dismissed</b><b>Dashboard · badge shows 2 active / 4 total</b>',
    ...['reference-dock', 'actual-dock', 'reference-history', 'actual-history'].map(name =>
      '<a href="' + name + '.png"><img src="' + name + '.png" alt="' + name + '"></a>'),
    '<b>Tier-routing failure toast · actionable</b><b>General pre-router failure toast · no Tier routing action</b>',
    ...['actual-failure-toast', 'actual-runtime-failure-toast'].map(name =>
      '<a href="' + name + '.png"><img src="' + name + '.png" alt="' + name + '"></a>'),
    '</main>',
  ].join('\n'));
  console.log('Router stack comparison', path.resolve(dir, 'index.html'));
};
