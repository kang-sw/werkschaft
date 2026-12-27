// Run by TestExtChatLeadMenuBrowser against an isolated live dashboard daemon.
// argv: <base> <ctrlUrl>
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, ctrlUrl] = process.argv.slice(2);

async function postJSON(url, body) {
  const r = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {})
  });
  if (!r.ok && r.status !== 204) throw new Error(`POST ${url}: HTTP ${r.status}`);
  return r.status === 204 ? null : r.json();
}

async function getJSON(url) {
  const r = await fetch(url);
  if (!r.ok) throw new Error(`GET ${url}: HTTP ${r.status}`);
  return r.json();
}

async function ensureRailOpen(page) {
  if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
    await page.locator('#railbtn').click();
  }
}

async function openRowMenu(page, rid, waitSelector) {
  await ensureRailOpen(page);
  const row = page.locator(`.rail .rs[data-rid="${rid}"]`);
  await row.locator('.rl').waitFor({ state: 'visible' });
  await row.locator('.rl').click({ button: 'right' });
  await page.locator(waitSelector === '.d-session-controls' ? '.rmenu .lmenu-open-console' : '.rmenu .lmenu-open-model').click();
  const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator(waitSelector) });
  await pop.waitFor({ state: 'visible' });
  return pop;
}

const LOCALES = [
  {
    lang: 'en',
    browserLocale: 'en-US',
    theme: 'dark',
    title: 'External chat access',
    hintPart: 'ext.chat.*',
    stoppedBadge: 'Stopped',
    unavailableBadge: 'Unavailable',
    restartBadge: 'Restart needed',
    stopNow: 'Stop now'
  },
  {
    lang: 'ko',
    browserLocale: 'ko-KR',
    theme: 'light',
    title: '외부 메신저 접근 권한',
    hintPart: 'ext.chat.*',
    stoppedBadge: '중지됨',
    unavailableBadge: '사용 불가',
    restartBadge: '재시작 필요',
    stopNow: '지금 중지'
  }
];

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const loc of LOCALES) {
      await postJSON(ctrlUrl + '/reset');
      const context = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        colorScheme: loc.theme,
        locale: loc.browserLocale,
        serviceWorkers: 'block'
      });
      await context.addCookies([{ name: 'ws_dashboard_lang', value: loc.lang, url: base }]);
      const page = await context.newPage();
      applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });

      // 1. Open lead menu on /s/leadsess and verify shared console plugin list + localized strings.
      await page.goto(base + '/s/leadsess');
      let pop = await openRowMenu(page, 'leadsess', '.d-session-controls');
      const panel = pop.locator('[data-surface="rail"]');
      await panel.waitFor({ state: 'visible' });
      const chat = panel.locator('[data-control="extChat"]');
      await chat.waitFor({ state: 'visible' });
      const panelText = await panel.textContent();
      assert(panelText.includes(loc.title), `${loc.lang}: missing localized title in ${panelText}`);
      assert(!panelText.includes('js.lead.ext_chat') && !panelText.includes('js.controls.'), `${loc.lang}: raw i18n key leaked: ${panelText}`);
      const chatHint = await chat.locator('..').locator('.lmenu-tooltip').textContent();
      assert(chatHint && chatHint.includes(loc.hintPart) && !chatHint.includes('js.lead.ext_chat'), `${loc.lang}: hint localized: ${chatHint}`);

      await chat.click();
      await page.waitForFunction(() => document.querySelector('[data-surface="rail"] [data-control="extChat"]')?.getAttribute('aria-expanded') === 'true');
      const mockBtn = panel.locator('[data-plugin-id="mock-chat"]');
      const slackBtn = panel.locator('[data-plugin-id="slack"]');
      await mockBtn.waitFor({ state: 'visible' });
      await slackBtn.waitFor({ state: 'visible' });
      assert((await slackBtn.locator('..').locator('.d-sc-hint').textContent()).includes(loc.stoppedBadge), `${loc.lang}: stopped badge rendered`);

      const band = panel.locator('.d-sc-restart:has([data-restart="extChat"])');
      const stopNow = panel.locator('[data-stop="extChat"]');
      assert.equal(await mockBtn.getAttribute('aria-checked'), 'false', `${loc.lang}: mock-chat starts OFF`);
      assert.equal(await band.isVisible(), false, `${loc.lang}: restart band starts hidden`);
      assert.equal(await stopNow.isVisible(), false, `${loc.lang}: Stop now starts hidden`);

      // 2. Toggle Mock Chat ON on running lead -> settings persisted + restart badge + Stop now.
      await mockBtn.click();
      await band.waitFor({ state: 'visible' });
      assert.equal(await mockBtn.getAttribute('aria-checked'), 'true', `${loc.lang}: mock-chat toggled ON`);
      const badgeTxt = await panel.locator('[data-restart="extChat"]').textContent();
      assert(badgeTxt.includes(loc.restartBadge) && !badgeTxt.includes('js.'), `${loc.lang}: restart badge localized: ${badgeTxt}`);
      assert.equal((await stopNow.textContent()).trim(), loc.stopNow, `${loc.lang}: Stop now localized`);
      assert.equal(await stopNow.isVisible(), true, `${loc.lang}: Stop now visible on mismatch`);

      let calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: ['mock-chat'] } }]);

      // 3. Click Stop now -> /stop clears restart band and effective mismatch.
      await stopNow.click();
      await band.waitFor({ state: 'hidden' });
      assert.equal(await stopNow.isVisible(), false, `${loc.lang}: Stop now hides after stop`);
      calls = await getJSON(ctrlUrl + '/calls');
      assert.equal(calls.length, 2);
      assert.equal(calls[1].path, '/agents/leadsess/stop');
      assert.deepEqual(calls[1].body, { safe_only: true });

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden' }).catch(() => {});

      // 4. Simulate restarted running lead with effective=["mock-chat"], then revoke to empty.
      await postJSON(ctrlUrl + '/restart');
      pop = await openRowMenu(page, 'leadsess', '.d-session-controls');
      const panelAfterRestart = pop.locator('[data-surface="rail"]');
      await panelAfterRestart.waitFor({ state: 'visible' });
      await panelAfterRestart.locator('[data-control="extChat"]').click();
      const mockBtnAfter = panelAfterRestart.locator('[data-plugin-id="mock-chat"]');
      await mockBtnAfter.waitFor({ state: 'visible' });
      assert.equal(await mockBtnAfter.getAttribute('aria-checked'), 'true');
      assert.equal(await panelAfterRestart.locator('.d-sc-restart:has([data-restart="extChat"])').isVisible(), false);

      await mockBtnAfter.click();
      const revokeBand = panelAfterRestart.locator('.d-sc-restart:has([data-restart="extChat"])');
      await revokeBand.waitFor({ state: 'visible' });
      assert.equal(await mockBtnAfter.getAttribute('aria-checked'), 'false', `${loc.lang}: mock-chat toggled OFF on revoke`);
      calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: [] } }]);

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden' }).catch(() => {});

      // 5. Uninstalled/stale granted plugin remains visible so the owner can revoke it.
      await postJSON(ctrlUrl + '/seed-stale-grant');
      pop = await openRowMenu(page, 'leadsess', '.d-session-controls');
      const panelStale = pop.locator('[data-surface="rail"]');
      await panelStale.waitFor({ state: 'visible' });
      await panelStale.locator('[data-control="extChat"]').click();
      const staleBtn = panelStale.locator('[data-plugin-id="gone-plugin"]');
      await staleBtn.waitFor({ state: 'visible' });
      assert.equal(await staleBtn.getAttribute('aria-checked'), 'true');
      assert((await staleBtn.locator('..').locator('.d-sc-hint').textContent()).includes(loc.unavailableBadge), `${loc.lang}: unavailable badge rendered`);
      await staleBtn.click();
      await page.waitForFunction(() => !document.querySelector('[data-plugin-id="gone-plugin"]'));
      calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: [] } }]);

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden' }).catch(() => {});

      // 6. Child session hides the shared console (and ext_chat_access) completely.
      const childRow = page.locator('.rail .rs[data-rid="childsess"]');
      if (!await childRow.isVisible()) {
        const kidTog = page.locator('.rail .rs[data-rid="leadsess"] .kidtog');
        if (await kidTog.count()) await kidTog.click();
      }
      pop = await openRowMenu(page, 'childsess', '.lmenu-readonly-note');
      await page.waitForFunction(() => !document.querySelector('.rpop:not([hidden]) [data-surface="rail"]'));
      assert.equal(await pop.locator('[data-control="extChat"]').count(), 0, `${loc.lang}: child session hides ext_chat_access`);

      assert.deepEqual(errors, [], `${loc.lang}: zero page errors`);
      await context.close();
    }
    console.log('ext-chat lead menu browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
