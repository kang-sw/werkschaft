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

      const away = () => page.mouse.move(1200, 500);
      const toggle = shortBar.locator('.wstog');
      const more = shortBar.locator('.rmore');
      const tray = shortBar.locator('.ws-tray');
      const menu = page.locator('body > .rpop.rmenu [role=menu]');
      const items = menu.locator('[role=menuitem]');
      const focused = el => el.evaluate(b => document.activeElement === b);
      const geometry = () => shortBar.evaluate(bar => ['.wstog', '.nm', '.pp'].map(sel => {
        const { left, right } = bar.querySelector(sel).getBoundingClientRect();
        return [left, right];
      }));
      const state = async (name, shown, count) => {
        await settle(page);
        assert.deepEqual(await tray.evaluate(t => [getComputedStyle(t).opacity, getComputedStyle(t).pointerEvents]),
          shown ? ['1', 'auto'] : ['0', 'none'], name);
        assert.equal(await shortBar.locator('.ct').isVisible(), count, name);
        assert.equal(await shortBar.locator('.ws-drops').isVisible(), false);
        if (shots && name) {
          const clip = await shortBar.boundingBox();
          if (name === 'menu') {
            const box = await page.locator('body > .rpop.rmenu').boundingBox();
            clip.width = Math.max(clip.width, box.x + box.width - clip.x);
            clip.height = box.y + box.height - clip.y;
          }
          await page.screenshot({ path: path.join(shots, 'live-' + theme + '-' + name + '.png'), clip, scale: 'css' });
        }
      };
      await away();
      await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '260px'));
      await state('expanded', false, false);
      const idle = await geometry();
      assert.ok(Math.abs((await page.locator('#rail').boundingBox()).width - 260) <= 1);
      assert.equal(await shortBar.locator('.memo-count').count(), 0);
      assert.deepEqual(await tray.locator('button').evaluateAll(bs => bs.map(b => b.className)), ['rnew', 'rmore', 'rforget']);
      assert.ok(await shortBar.evaluate(bar => {
        const rail = document.getElementById('rail');
        return document.documentElement.scrollWidth <= window.innerWidth && rail.scrollWidth <= rail.clientWidth &&
          Math.abs(bar.getBoundingClientRect().right - parseFloat(getComputedStyle(bar).paddingRight) -
            bar.querySelector('.wstog').getBoundingClientRect().right) < 1;
      }), 'expanded toggle fills the bar without overflow');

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

      await shortBar.hover();
      await state('hover', true, false);
      assert.deepEqual(await geometry(), idle);
      await toggle.click();
      await away();
      await state('collapsed', false, true);
      const collapsed = await geometry();
      await shortBar.hover();
      await state('collapsed-hover', true, false);
      assert.deepEqual(await geometry(), collapsed);
      await more.click();
      await away();
      await menu.waitFor();
      await state('menu', true, false);
      assert.deepEqual(await geometry(), collapsed);
      assert.equal(await shortBar.getAttribute('data-menu-open'), '1');
      assert.equal(await more.getAttribute('aria-expanded'), 'true');
      assert.equal(await items.count(), 6);
      assert.deepEqual(await items.evaluateAll(bs => bs.map(b => b.dataset.k || b.dataset.scopeEntry ||
        (b.hasAttribute('data-git-init') ? 'init' : b.querySelector('use').getAttribute('href')))),
        ['arch', 'del', 'init', 'project', '#i-folder', '#i-copy']);
      const labels = await items.allTextContents();
      assert.match(labels[3], /settings/i);
      assert.ok(labels.every(text => !text.includes('js.')));
      assert.ok(await focused(items.first()));
      for (const [key, index] of [['ArrowUp',5], ['Home',0], ['End',5], ['ArrowDown',0]]) {
        await page.keyboard.press(key);
        assert.ok(await focused(items.nth(index)), key);
      }
      await page.keyboard.press('Escape');
      assert.ok(await focused(more));
      await state('', true, false);
      assert.equal(await more.getAttribute('aria-expanded'), 'false');
      assert.equal(await shortBar.getAttribute('data-menu-open'), null);
      await more.press('Space');
      await menu.waitFor();
      await more.click();
      await menu.waitFor({ state: 'detached' });
      await toggle.click({ button: 'right' });
      assert.deepEqual(await items.allTextContents(), labels);
      await page.mouse.click(1200, 500);
      assert.ok(!(await focused(more)), 'outside click keeps its own focus');
      await menu.waitFor({ state: 'detached' });
      await toggle.press('Shift+F10');
      assert.deepEqual(await items.allTextContents(), labels);
      await items.first().click();
      const popup = page.locator('.rfpop:not([hidden])');
      await popup.locator('.rfq:focus').waitFor();
      await popup.locator('.rftab[data-k=del]').click();
      await page.keyboard.press('Escape');
      assert.ok(await focused(more));
      await shortBar.hover();
      const forget = tray.locator('.rforget');
      await forget.hover();
      await page.mouse.down();
      const hold = await forget.evaluate(b => {
        const s = getComputedStyle(b);
        return [s.position, s.overflow, s.isolation, s.getPropertyValue('--d-hold-dur'), getComputedStyle(b, '::before').animationName];
      });
      await page.mouse.up();
      assert.deepEqual(hold, ['relative', 'hidden', 'isolate', '1500ms', 'd-hold-radial']);
      await shortBar.evaluate(bar => {
        const chip = document.createElement('span');
        chip.className = 'chip perm';
        chip.textContent = '3';
        bar.appendChild(chip);
        bar.querySelector('.rmore').setAttribute('aria-current', 'page');
      });
      await more.press('Enter');
      assert.equal(await menu.locator('[data-scope-entry=project]').getAttribute('aria-current'), 'page');
      assert.ok(await shortBar.evaluate(bar => {
        const chip = bar.querySelector('.chip.perm').getBoundingClientRect();
        return chip.width > 0 && chip.right <= bar.getBoundingClientRect().right &&
          chip.left >= bar.querySelector('.ws-tray').getBoundingClientRect().right;
      }));
      await page.keyboard.press('Escape');
      await page.evaluate(() => {
        document.documentElement.removeAttribute('data-can-control');
        document.documentElement.removeAttribute('data-sysopen');
      });
      await shortBar.hover();
      await more.click();
      await menu.waitFor();
      assert.deepEqual(await items.allTextContents(), [labels[0], labels[1], labels[5]]);
      assert.equal(await menu.locator('[role=separator]').count(), 1);
      await items.nth(1).click();
      await popup.locator('.rftab[data-k=del][aria-selected=true]').waitFor();
      await page.keyboard.press('Escape');
      assert.ok(await focused(more));
      await ctx.close();
    }
    assert.deepEqual(errors, [], `unexpected browser errors: ${errors.join('; ')}`);
    console.log('PASS: rail wsbar overlay, counts, keyboard menu, hold, and viewer gates verified across dark/light');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
