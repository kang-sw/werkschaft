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

async function inspectSystems(page, key) {
  return page.locator('[data-entry="' + key + '"]').evaluate(root => ({
    users: [...root.querySelectorAll('.msg.user .bub')].map(n => n.textContent),
    rows: [...root.querySelectorAll('details.delivered-system[data-system-kind]')].map(n => {
      const style = getComputedStyle(n);
      return {
        kind: n.dataset.systemKind, title: n.querySelector('.delivered-system-title').textContent,
        text: n.textContent, direct: n.parentElement === root && root.classList.contains('user-batch'),
        inUser: !!n.closest('.msg.user'), open: n.open,
        borders: [style.borderTopWidth, style.borderRightWidth, style.borderBottomWidth, style.borderLeftWidth],
        shadow: style.boxShadow, background: style.backgroundColor,
      };
    }),
  }));
}

async function checkProjection(page, key, want, labels, userBackground) {
  const root = page.locator('[data-entry="' + key + '"]');
  if (want.systems) {
    const actual = await inspectSystems(page, key);
    assert.deepEqual(actual.users, want.users, want.name + ': neighboring prose');
    assert.equal(actual.rows.length, want.systems.length, want.name + ': system row count');
    const copyResponse = await page.request.get(origin + '/s/self/entry?key=' + encodeURIComponent(key));
    assert(copyResponse.ok());
    const copy = await copyResponse.json();
    assert.deepEqual(copy.blocks || [], want.users, want.name + ': Copy block indices');
    for (let i = 0; i < want.systems.length; i++) {
      const expected = want.systems[i], row = actual.rows[i];
      assert.equal(row.kind, expected.Kind);
      const labelKey = expected.Kind === 'grant' ? expected.BodyKey : 'entry.system.' + expected.Kind;
      assert(row.title.startsWith(labels[labelKey]), 'localized summary: ' + want.name);
      for (const value of [expected.ID, expected.Name, expected.At, expected.Items, expected.Body, expected.Note]) {
        if (value) assert(row.text.includes(value), want.name + ': lost ' + value);
      }
      for (const alarm of expected.Alarms || []) {
        for (const value of [alarm.ID, alarm.Condition, alarm.Reason, alarm.Evidence]) {
          if (value) assert(row.text.includes(value), 'alarm lost ' + value);
        }
        assert(row.text.includes(labels['entry.system.alarm.' + (alarm.Urgency === 'alarm' ? 'urgent' : 'normal')]));
      }
      assert(row.direct && !row.inUser, 'system details must be direct batch children');
      assert.deepEqual(row.borders, ['0px', '0px', '0px', '0px']);
      assert.equal(row.shadow, 'none');
      assert.notEqual(row.background, 'rgba(0, 0, 0, 0)', 'system row lost its tonal fill');
      assert.notEqual(row.background, userBackground, 'system row looks like a user bubble');
      assert.equal(row.open, false, 'system disclosure starts collapsed');
      const details = root.locator(':scope > details.delivered-system').nth(i);
      const body = details.locator(':scope > .delivered-system-details');
      assert.equal(await body.isVisible(), false);
      await details.locator(':scope > summary').click();
      await body.waitFor({state: 'visible'});
      assert.equal(await details.evaluate(n => n.open), true);
      await details.locator(':scope > summary').press('Enter');
      await body.waitFor({state: 'hidden'});
      assert.equal(await details.evaluate(n => n.open), false);
    }
    assert.equal(await root.locator('details.exec-notice').count(), 0, 'user text gained trusted exec authority');
  } else if (want.alert) {
    const expected = want.alert;
    const details = root.locator('xpath=self::details[contains(@class,"exec-notice")]');
    assert.equal(await details.count(), 1, want.name + ': structured completion missing');
    assert.equal(await details.getAttribute('data-exec-id'), expected.id);
    assert.equal(await details.locator('.msg.user').count(), 0);
    // Operational rows keep their inline source hidden and clone it into the conversation popup.
    const summary = details.locator(':scope > summary');
    const body = page.locator('#d-conv-pop[data-pop-kind="exec"] .d-conv-pop-exec');
    assert.equal(await details.locator(':scope > .row-details').isVisible(), false);
    assert.equal(await body.isVisible(), false);
    await summary.click();
    await body.waitFor({state: 'visible'});
    assert.equal(await summary.getAttribute('aria-expanded'), 'true');
    assert.equal(await body.locator('.exec-details-cmd > code').textContent(), expected.command);
    const pre = body.locator(':scope > pre.wake-body');
    assert.equal(await pre.first().textContent(), expected.context, 'call_user context must remain in its own disclosure pre');
    const text = await body.textContent();
    assert(text.includes(expected.output), want.name + ': output lost');
    assert(text.includes(expected.diagnostic), want.name + ': diagnostics lost');
    if (expected.output) assert.equal(await pre.last().textContent(), expected.output);
    await summary.press('Enter');
    await body.waitFor({state: 'hidden'});
  } else if (want.fallback) {
    assert.equal(await root.locator('details.exec-notice').count(), 0);
    const body = page.locator('#d-conv-pop[data-pop-kind="subagent"] .d-conv-pop-section > pre.wake-body');
    const summary = root.locator(':scope > summary');
    await summary.click();
    await body.waitFor({state: 'visible'});
    assert.equal(await summary.getAttribute('aria-expanded'), 'true');
    assert.equal(await body.textContent(), want.fallback, 'mismatched wake lost raw diagnostics');
  }
  assert.equal(await root.locator('script').count(), 0, 'producer text became executable HTML');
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
            const expectedResponse = await page.request.get(origin + '/fixture/expected');
            assert(expectedResponse.ok());
            const expected = await expectedResponse.json();
            assert.equal(ring.length, expected.length);
            assert(ring.length > 8, 'Phase 2 fixture was not included');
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
            const userBackground = await ordinary.locator('.bub').evaluate(n => getComputedStyle(n).backgroundColor);
            // Leave follow mode before inspecting older rows. Playwright's automatic
            // scroll alone lets pointerup pin the conversation past the popup trigger.
            await page.locator('#convo').hover();
            await page.mouse.wheel(0, -650);
            await page.waitForFunction(() => {
              const c = document.getElementById('convo');
              return c.dataset.scroll === 'reading' && c.scrollTop + c.clientHeight < c.scrollHeight;
            });
            for (let i = 8; i < ring.length; i++) {
              await checkProjection(page, ring[i].Name, expected[i], labels, userBackground);
            }
            assert.equal(await page.locator('#r-entries [data-entry]').count(), ring.length, 'one stream key per retained entry');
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
