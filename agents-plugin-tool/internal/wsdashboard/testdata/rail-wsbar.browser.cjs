// Run by TestRailWsbarGearLayoutBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, shortWS] = process.argv.slice(2);
const origin = new URL(base).origin;
const { settle, stubRoutes, applyDefaultTimeouts } = require('./onboarding-browser-helpers.cjs')(origin);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (shots) fs.mkdirSync(shots, { recursive: true });
    const errors = [];
    for (const theme of ['dark', 'light']) {
      const ctx = await browser.newContext({
        viewport: { width: 1680, height: 1000 },
        deviceScaleFactor: 2,
        locale: 'en-US',
        colorScheme: theme,
      });
      await ctx.addCookies([
        { name: 'ws_dashboard_theme', value: theme, url: base },
        { name: 'ws_dashboard_lang', value: 'en', url: base },
      ]);
      await stubRoutes(ctx, { accountStatus: { harness_auth: [], pi_runtime: { installed: false, installing: false } } });
      const page = await ctx.newPage();
      applyDefaultTimeouts(page);
      page.on('pageerror', e => errors.push(`${theme} pageerror: ${e.message}`));
      page.on('console', msg => {
        if (msg.type() === 'error') errors.push(`${theme} console.error: ${msg.text()}`);
      });
      page.on('response', res => {
        if (res.status() >= 400) {
          const u = new URL(res.url());
          errors.push(`${theme} http ${res.status()} ${res.request().method()} ${u.pathname}${u.search}`);
        }
      });

      await page.goto(base + '/');
      const shortBar = page.locator(`.rws[data-ws=${JSON.stringify(shortWS)}] > .wsbar`);
      await shortBar.waitFor({ state: 'visible' });

      // Move pointer well away from the rail so idle captures have no hover state.
      await page.mouse.move(1200, 500);
      await page.waitForFunction(ws => {
        const gear = document.querySelector(`.rws[data-ws=${JSON.stringify(ws)}] > .wsbar .r-config-gear`);
        return !!gear && parseFloat(getComputedStyle(gear).opacity) === 0;
      }, shortWS);
      await settle(page);

      const measure = () => shortBar.evaluate(bar => {
        const rail = document.getElementById('rail');
        const gear = bar.querySelector('.r-config-gear');
        const memo = bar.querySelector('.memo-count');
        const ct = bar.querySelector('.ct');
        const tog = bar.querySelector('.wstog');
        const r = el => el.getBoundingClientRect();
        const b = r(bar), g = r(gear), c = r(ct), t = r(tog);
        const padRight = parseFloat(getComputedStyle(bar).paddingRight);
        return {
          hasMemoCount: !!memo,
          gearDisplay: getComputedStyle(gear).display,
          gearOpacity: parseFloat(getComputedStyle(gear).opacity),
          barRect: { left: b.left, right: b.right, width: b.width },
          padRight,
          togRect: { left: t.left, right: t.right },
          gearRect: { left: g.left, right: g.right, width: g.width },
          ctRect: { left: c.left, right: c.right, width: c.width },
          overflowDoc: document.documentElement.scrollWidth > window.innerWidth,
          overflowRail: rail.scrollWidth > rail.clientWidth,
        };
      });

      const idle = await measure();
      assert.equal(idle.overflowDoc, false, `${theme} idle: no document horizontal overflow`);
      assert.equal(idle.overflowRail, false, `${theme} idle: no rail horizontal overflow`);
      assert.equal(idle.hasMemoCount, false, `${theme} idle: wsbar has no per-workspace memo-count`);
      assert.equal(idle.gearOpacity, 0, `${theme} idle: gear starts hidden`);
      assert.ok(idle.gearRect.right < idle.ctRect.left, `${theme} idle: gear precedes ct`);
      assert.ok(Math.abs((idle.barRect.right - idle.padRight) - idle.ctRect.right) <= 1,
        `${theme} idle: expected ct flush at right edge of wsbar`);

      // Default (Scenery-off) card rail: rounded borderless --wb-card cards on a
      // deeper --wb-bg backdrop, with equal gutters and no horizontal overflow.
      const card = await page.evaluate(() => {
        const rail = document.getElementById('rail');
        const list = document.getElementById('rlist');
        const ws = list.querySelector(':scope > .rws');
        const probe = document.createElement('div');
        const tone = token => {
          probe.style.background = token;
          list.append(probe);
          const c = getComputedStyle(probe).backgroundColor;
          probe.remove();
          return c;
        };
        const cs = getComputedStyle(ws), lr = list.getBoundingClientRect(), wr = ws.getBoundingClientRect();
        return {
          mode: rail.dataset.companionWindowMode || '',
          railBg: getComputedStyle(rail).backgroundColor, cardBg: cs.backgroundColor,
          bgToken: tone('var(--wb-bg)'), cardToken: tone('var(--wb-card)'),
          radius: cs.borderRadius, border: ['Top', 'Right', 'Bottom', 'Left'].map(s => cs['border' + s + 'Width']).join(' '),
          ring: cs.boxShadow, left: wr.left - lr.left, right: lr.right - wr.right,
          gap: parseFloat(getComputedStyle(list).rowGap), listOverflowX: list.scrollWidth > list.clientWidth,
        };
      });
      if (card.mode !== 'menu-slot' && card.mode !== 'menu-full') {
        assert.equal(card.cardBg, card.cardToken, `${theme} default: .rws paints --wb-card`);
        assert.equal(card.railBg, card.bgToken, `${theme} default: rail backdrop steps down to --wb-bg`);
        assert.notEqual(card.railBg, card.cardBg, `${theme} default: rail and card tones differ`);
        assert.equal(card.radius, '10px', `${theme} default: .rws is a rounded card`);
        assert.equal(card.border, '0px 0px 0px 0px', `${theme} default: .rws has no border hairline`);
        assert.ok(!/inset/.test(card.ring), `${theme} default: .rws has no inset rim (${card.ring})`);
        assert.equal(card.gap, 8, `${theme} default: card gap`);
        assert.ok(Math.abs(card.left - 8) <= 0.5, `${theme} default: left gutter ${card.left}`);
        assert.ok(Math.abs(card.right - card.left) <= 0.5, `${theme} default: symmetric gutters ${card.left}/${card.right}`);
        assert.equal(card.listOverflowX, false, `${theme} default: no #rlist horizontal overflow`);
      }

      if (shots) {
        await page.locator('#rail').screenshot({ path: path.join(shots, `rail-wsbar-idle-${theme}.png`) });
      }

      // Hover the project gear inside the short workspace bar.
      await shortBar.locator('.r-config-gear').hover();
      await page.waitForFunction(ws => {
        const gear = document.querySelector(`.rws[data-ws=${JSON.stringify(ws)}] > .wsbar .r-config-gear`);
        return !!gear && parseFloat(getComputedStyle(gear).opacity) >= 0.8;
      }, shortWS);
      await settle(page);
      const hovered = await measure();
      assert.ok(hovered.gearOpacity >= 0.8, `${theme} hover: gear reveals (opacity=${hovered.gearOpacity})`);
      assert.ok(Math.abs(hovered.togRect.right - idle.togRect.right) < 0.1, `${theme} hover: wstog must not shift`);
      assert.ok(Math.abs(hovered.gearRect.left - idle.gearRect.left) < 0.1, `${theme} hover: gear must not shift`);
      assert.ok(Math.abs(hovered.ctRect.left - idle.ctRect.left) < 0.1, `${theme} hover: ct must not shift`);

      if (shots) {
        await page.locator('#rail').screenshot({ path: path.join(shots, `rail-wsbar-hover-${theme}.png`) });
      }

      // Without data-can-control, gear is display:none and ct remains flush at right edge.
      await page.mouse.move(1200, 500);
      await page.evaluate(() => document.documentElement.removeAttribute('data-can-control'));
      await page.waitForFunction(ws => {
        const gear = document.querySelector(`.rws[data-ws=${JSON.stringify(ws)}] > .wsbar .r-config-gear`);
        return !!gear && getComputedStyle(gear).display === 'none';
      }, shortWS);
      const readonly = await measure();
      assert.equal(readonly.gearDisplay, 'none', `${theme} readonly: gear is hidden from layout`);
      assert.ok(Math.abs((readonly.barRect.right - readonly.padRight) - readonly.ctRect.right) <= 1,
        `${theme} readonly: ct stays flush at right edge`);
      await page.evaluate(() => document.documentElement.setAttribute('data-can-control', '1'));

      await ctx.close();
    }
    assert.deepEqual(errors, [], `unexpected browser errors: ${errors.join('; ')}`);
    console.log('PASS: rail wsbar gear-left-of-memo layout verified across dark/light, idle/hover, and readonly');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
