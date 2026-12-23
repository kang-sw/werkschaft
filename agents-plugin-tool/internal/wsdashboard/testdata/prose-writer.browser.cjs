// Run by TestProseWriterRoutingBrowser with a disposable production daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
const { stubRoutes, homeFrame, toc, settle, applyDefaultTimeouts } = require('./onboarding-browser-helpers.cjs')(origin, shots);

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    let authCookies;
    for (const [lang, expected] of [['en', 'Design & writing'], ['de', 'Design & Schreiben'], ['ko', '디자인·작문']]) {
      const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: lang, reducedMotion: 'reduce', serviceWorkers: 'block' });
      if (authCookies) await context.addCookies(authCookies);
      await context.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: origin }]);
      await stubRoutes(context);
      const page = await context.newPage();
      applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      if (!authCookies) {
        await page.goto(login);
        authCookies = (await context.cookies()).filter(c => c.name !== 'ws_dashboard_lang');
      }
      await page.goto(origin + '/');
      const home = await homeFrame(page);
      await toc(home, 'tier-routing').click();
      const pill = home.locator('[data-wob-scenario="design"]');
      await pill.click();
      assert.equal(await pill.textContent(), expected);
      assert.match(await home.locator('.wob-rt-explain').textContent(), lang === 'ko' ? /시각 디자인과 문서 작문/ : lang === 'de' ? /Gestaltung und Texte/ : /design and reader-facing writing/);
      for (const width of [1440, 1024]) {
        await page.setViewportSize({ width, height: 1000 });
        await settle(page, home);
        const box = await pill.evaluate(el => {
          const r = el.getBoundingClientRect(), bar = el.parentElement.getBoundingClientRect();
          return { width: el.clientWidth, text: el.scrollWidth, left: r.left, right: r.right, barLeft: bar.left, barRight: bar.right };
        });
        assert.ok(box.text <= box.width, lang + ': pill text clipped ' + JSON.stringify(box));
        assert.ok(box.left >= box.barLeft - 1 && box.right <= box.barRight + 1, lang + ': pill overflows scenario bar');
        if (shots) await home.locator('[data-wob-rt-diagram]').screenshot({ path: path.join(shots, lang + '-' + width + '.png') });
        console.log(lang + ' ' + width + ': ' + expected + ', no truncation or overflow');
      }
      await page.goto(origin + '/settings?section=tier_routing');
      const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
      const card = frame.locator('[data-tier-routing]');
      const role = card.locator('[data-node="prose-writer"]');
      await role.waitFor();
      assert.equal((await card.locator('[data-node="design"] .nm').textContent()).trim(), 'design');
      await card.locator('.wire[data-key="prose-writer>n:design>*"]').waitFor({ state: 'attached' });
      if (shots) await card.screenshot({ path: path.join(shots, lang + '-settings.png') });
      assert.deepEqual(errors, []);
      console.log(lang + ': Settings keeps raw design group with prose-writer role attached');
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
