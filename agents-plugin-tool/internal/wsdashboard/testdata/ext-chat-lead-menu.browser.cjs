// Run by TestExtChatLeadMenuBrowser against an isolated live dashboard daemon.
// argv: <base> <ctrlUrl>
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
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
  await row.locator('.rl').waitFor({ state: 'visible', timeout: 10000 });
  await row.locator('.rl').click({ button: 'right' });
  const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator(waitSelector) });
  await pop.waitFor({ state: 'visible', timeout: 10000 });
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
    effectivePrefix: 'Active in session schema:',
    restartMsg: 'Stop and restart required for schema update',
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
    effectivePrefix: '세션 도구 목록 활성:',
    restartMsg: '스키마 반영을 위해 중지 후 재시작 필요',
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
      const errors = [];
      page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });

      // 1. Open lead menu on /s/leadsess and verify plugin list + localized strings.
      await page.goto(base + '/s/leadsess');
      let pop = await openRowMenu(page, 'leadsess', '.pmstate');
      const sec = pop.locator('[data-ext-chat-access-section="1"]');
      await sec.waitFor({ state: 'visible', timeout: 10000 });
      const mockBtn = sec.locator('[data-ext-chat-plugin="mock-chat"]');
      const slackBtn = sec.locator('[data-ext-chat-plugin="slack"]');
      await mockBtn.waitFor({ state: 'visible', timeout: 10000 });
      await slackBtn.waitFor({ state: 'visible', timeout: 10000 });

      const secText = await sec.textContent();
      assert(secText.includes(loc.title), `${loc.lang}: missing localized title in ${secText}`);
      assert(!secText.includes('js.lead.ext_chat'), `${loc.lang}: raw i18n key leaked: ${secText}`);
      assert((await slackBtn.textContent()).includes(loc.stoppedBadge), `${loc.lang}: stopped badge rendered`);

      // Verify tooltip text renders without raw i18n key.
      await sec.locator('.lmenu-q').click();
      const tip = sec.locator('.lmenu-tooltip:not([hidden])');
      await tip.waitFor({ state: 'visible', timeout: 5000 });
      const tipText = await tip.textContent();
      assert(tipText.includes(loc.hintPart) && !tipText.includes('js.lead.ext_chat'), `${loc.lang}: tooltip localized: ${tipText}`);
      await page.keyboard.press('Escape'); // closes tooltip only

      const effLine = sec.locator('[data-ext-chat-effective="1"]');
      const banner = sec.locator('[data-ext-chat-restart-banner="1"]');
      const stopNow = sec.locator('[data-ext-chat-stop-now="1"]');
      assert.equal(await mockBtn.getAttribute('aria-checked'), 'false', `${loc.lang}: mock-chat starts OFF`);
      assert.equal(await effLine.isVisible(), false, `${loc.lang}: effective summary starts hidden`);
      assert.equal(await banner.isVisible(), false, `${loc.lang}: restart banner starts hidden`);

      // 2. Toggle Mock Chat ON on running lead -> settings persisted + effective + restart banner.
      await mockBtn.click();
      await banner.waitFor({ state: 'visible', timeout: 10000 });
      await effLine.waitFor({ state: 'visible', timeout: 10000 });
      assert.equal(await mockBtn.getAttribute('aria-checked'), 'true', `${loc.lang}: mock-chat toggled ON`);

      const effEnableTxt = await effLine.textContent();
      const bannerTxt = await banner.textContent();
      assert(effEnableTxt.includes(loc.effectivePrefix) && !effEnableTxt.includes('js.lead.ext_chat'), `${loc.lang}: effective line: ${effEnableTxt}`);
      assert(bannerTxt.includes(loc.restartMsg) && !bannerTxt.includes('js.lead.ext_chat'), `${loc.lang}: restart banner: ${bannerTxt}`);
      assert.equal((await stopNow.textContent()).trim(), loc.stopNow, `${loc.lang}: Stop now localized`);

      let calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: ['mock-chat'] } }]);

      // 3. Click Stop now -> /stop clears restart banner & effective mismatch.
      await stopNow.click();
      await banner.waitFor({ state: 'hidden', timeout: 10000 });
      assert.equal(await effLine.isVisible(), false, `${loc.lang}: effective mismatch clears after stop`);
      calls = await getJSON(ctrlUrl + '/calls');
      assert.equal(calls.length, 2);
      assert.equal(calls[1].path, '/agents/leadsess/stop');
      assert.deepEqual(calls[1].body, { safe_only: true });

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden', timeout: 5000 }).catch(() => {});

      // 4. Simulate restarted running lead with effective=["mock-chat"], then revoke to empty.
      await postJSON(ctrlUrl + '/restart');
      pop = await openRowMenu(page, 'leadsess', '.pmstate');
      const secAfterRestart = pop.locator('[data-ext-chat-access-section="1"]');
      const mockBtnAfter = secAfterRestart.locator('[data-ext-chat-plugin="mock-chat"]');
      await mockBtnAfter.waitFor({ state: 'visible', timeout: 10000 });
      assert.equal(await mockBtnAfter.getAttribute('aria-checked'), 'true');
      assert.equal(await secAfterRestart.locator('[data-ext-chat-restart-banner="1"]').isVisible(), false);

      await mockBtnAfter.click();
      const revokeBanner = secAfterRestart.locator('[data-ext-chat-restart-banner="1"]');
      const revokeEff = secAfterRestart.locator('[data-ext-chat-effective="1"]');
      await revokeBanner.waitFor({ state: 'visible', timeout: 10000 });
      await revokeEff.waitFor({ state: 'visible', timeout: 10000 });
      const revokeEffTxt = await revokeEff.textContent();
      assert(revokeEffTxt.includes('Mock Chat'), `${loc.lang}: effective summary names Mock Chat on revoke: ${revokeEffTxt}`);
      calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: [] } }]);

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden', timeout: 5000 }).catch(() => {});

      // 5. Uninstalled/stale granted plugin remains visible so the owner can revoke it.
      await postJSON(ctrlUrl + '/seed-stale-grant');
      pop = await openRowMenu(page, 'leadsess', '.pmstate');
      const staleBtn = pop.locator('[data-ext-chat-plugin="gone-plugin"]');
      await staleBtn.waitFor({ state: 'visible', timeout: 10000 });
      assert.equal(await staleBtn.getAttribute('aria-checked'), 'true');
      assert((await staleBtn.textContent()).includes(loc.unavailableBadge), `${loc.lang}: unavailable badge rendered`);
      await staleBtn.click();
      await staleBtn.waitFor({ state: 'hidden', timeout: 10000 }).catch(async () => {
        // Detached from DOM once revoked when not installed.
        await page.waitForFunction(() => !document.querySelector('[data-ext-chat-plugin="gone-plugin"]'), { timeout: 10000 });
      });
      calls = await getJSON(ctrlUrl + '/calls');
      assert.deepEqual(calls, [{ method: 'POST', path: '/agents/leadsess/settings', body: { ext_chat_access: [] } }]);

      await page.keyboard.press('Escape');
      await pop.waitFor({ state: 'hidden', timeout: 5000 }).catch(() => {});

      // 6. Child session hides the external chat access control completely.
      const childRow = page.locator('.rail .rs[data-rid="childsess"]');
      if (!await childRow.isVisible()) {
        const kidTog = page.locator('.rail .rs[data-rid="leadsess"] .kidtog');
        if (await kidTog.count()) await kidTog.click();
      }
      pop = await openRowMenu(page, 'childsess', '.lmenu-readonly-note');
      assert.equal(await pop.locator('[data-ext-chat-access-section="1"]').isVisible(), false, `${loc.lang}: child session hides ext_chat_access`);

      assert.deepEqual(errors, [], `${loc.lang}: zero page errors`);
      await context.close();
    }
    console.log('ext-chat lead menu browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
