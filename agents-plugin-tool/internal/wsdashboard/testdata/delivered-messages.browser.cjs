'use strict';

const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const catalogs = {
  en: require('../../wsi18n/tables/en.json'),
  ko: require('../../wsi18n/tables/ko.json'),
};
const origin = process.argv[2];
const capsule = '.delivered-stamps > .rs-cap.delivered-stamp';

// Reusable for Phase 2: every special row must remain outside user bubbles;
// mixed prose is a direct sibling so navigation and Copy retain their order.
async function inspectRow(page, key) {
  return page.locator('[data-entry="' + key + '"]').evaluate(root => {
    const caps = [...root.querySelectorAll('.delivered-stamps > .rs-cap.delivered-stamp')];
    return {
      users: root.querySelectorAll(':scope > .msg.user').length,
      text: [...root.querySelectorAll('.msg.user .bub')].map(n => n.textContent),
      capsules: caps.map(n => {
        const style = getComputedStyle(n);
        return {
          label: n.querySelector('.rs-cap-badge').textContent,
          topic: n.querySelector('.rs-cap-topic').textContent,
          title: n.querySelector('.rs-cap-topic').title,
          enable: n.classList.contains('is-enable'),
          disable: n.classList.contains('is-disable'),
          direct: n.parentElement.parentElement === root,
          inUser: !!n.closest('.msg.user'),
          borders: [style.borderTopWidth, style.borderRightWidth, style.borderBottomWidth, style.borderLeftWidth],
          shadow: style.boxShadow,
          background: style.backgroundColor,
          visible: n.getBoundingClientRect().width > 0 && n.getBoundingClientRect().height > 0,
        };
      }),
    };
  });
}

(async () => {
  const browser = await chromium.launch({headless: true, args: ['--disable-background-networking', '--no-proxy-server']});
  try {
    for (const mode of ['delivered', 'history']) {
      for (const lang of ['en', 'ko']) {
        for (const theme of ['light', 'dark']) {
          const context = await browser.newContext({
            locale: lang === 'ko' ? 'ko-KR' : 'en-US', colorScheme: theme,
            reducedMotion: 'reduce', viewport: {width: 1440, height: 1100},
          });
          applyDefaultTimeouts(context);
          await context.route('**/*', route => route.request().url().startsWith(origin + '/') ? route.continue() : route.abort());
          try {
            const page = await context.newPage();
            const errors = [];
            page.on('pageerror', e => errors.push(e.message));
            const response = await page.request.get(origin + '/fixture/entries');
            assert(response.ok());
            const ring = await response.json();
            assert.equal(ring.length, 8);
            await page.goto(origin + '/s/self?mode=' + mode + '&lang=' + lang + '&theme=' + theme, {waitUntil: 'domcontentloaded'});
            await page.locator('#grid:not([inert])').waitFor();
            await page.locator('#r-entries ' + capsule).first().waitFor();
            await page.waitForFunction(() =>
              [...document.querySelectorAll('.delivered-stamp')].length === 7 &&
              [...document.querySelectorAll('.delivered-stamp')].every(n => getComputedStyle(n).borderTopWidth === '0px'));
            const labels = catalogs[lang];
            const states = ['ON', 'OFF', 'ON', 'OFF', 'ON', '', ''];
            for (let i = 0; i < 7; i++) {
              const row = await inspectRow(page, ring[i].Name);
              assert.equal(row.capsules.length, 1, mode + '/' + lang + '/' + theme + '/row ' + i);
              assert.equal(row.users, i === 4 ? 1 : 0, 'capsule-only row created a user bubble');
              assert.deepEqual(row.text, i === 4 ? ['neighbor before\nneighbor after'] : []);
              const c = row.capsules[0], state = states[i], generic = i === 6;
              const labelKey = generic ? 'entry.action.requested' :
                'entry.stamp.requested' + (state ? '.' + state.toLowerCase() : '');
              assert.equal(c.label, labels[labelKey] + (generic ? ' future_action' : ''));
              assert.equal(c.topic, i < 2 || i === 4 || i === 5 ? 'Review "quoted" <topic> & neighbors' : generic ? 'future' : 'plan');
              assert.equal(c.title, c.topic);
              assert.equal(c.enable, state === 'ON');
              assert.equal(c.disable, state === 'OFF');
              assert(c.direct && !c.inUser && c.visible, 'capsule must be visible outside the user bubble');
              assert.deepEqual(c.borders, ['0px', '0px', '0px', '0px']);
              assert.equal(c.shadow, 'none');
              assert.notEqual(c.background, 'rgba(0, 0, 0, 0)', 'capsule lost its tonal fill');
            }
            const ordinary = page.locator('[data-entry="' + ring[7].Name + '"]');
            assert.equal(await ordinary.locator(capsule).count(), 0);
            assert.equal(await ordinary.locator('.bub').textContent(), 'ordinary neighboring user message');
            assert.equal(await page.locator('#r-entries [data-entry]').count(), 8, 'one stream key per retained entry');
            assert.deepEqual(errors, [], 'page boot errors');
            console.log('delivered messages: ' + mode + '/' + lang + '/' + theme + ' passed');
          } finally {
            await context.close();
          }
        }
      }
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error.stack || error); process.exitCode = 1; });
