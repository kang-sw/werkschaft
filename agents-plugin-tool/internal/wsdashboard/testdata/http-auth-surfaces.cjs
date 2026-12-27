// Runs before the destructive cases in http-auth-capture.browser.cjs. Each
// context reviews the same seeded proposals and leaves them undecided.
const assert = require('node:assert/strict');

module.exports = async function surfaces({
  open, base, seed, openSettings, openQueue, clickToOpenModal, cardKey, ha, secretIn, fits, count,
}) {
  async function inspect(root, name, theme, controls) {
    await fits(root, name);
    assert.equal(await root.evaluate(() => document.documentElement.dataset.theme || 'dark'), theme);
    assert.equal(await root.locator('[title], [aria-description], button button').count(), 0, name);
    assert.doesNotMatch(await root.innerText(), /default-shared|explicit-grant/, name);
    assert.ok(await root.locator(controls).evaluateAll(nodes =>
      nodes.length > 0 && nodes.every(el => el.closest('[data-ws-dom-exclude="1"]'))), name);
  }

  async function help(page, host, modal) {
    const q = host.locator('.lmenu-q').first();
    const tip = host.locator('.lmenu-tooltip').first();
    await q.hover();
    await tip.waitFor();
    await page.mouse.move(1, 1);
    await tip.waitFor({ state: 'hidden' });
    await q.focus();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Tab');
    await tip.waitFor();
    await q.click();
    await page.mouse.move(1, 1);
    assert.ok(await tip.evaluate((el, modal) => {
      const r = el.getBoundingClientRect();
      const scrim = el.closest('.d-ha-scrim');
      if (modal && (!scrim || Number(getComputedStyle(scrim).zIndex) !== 70 ||
          Number(getComputedStyle(el).zIndex) <= 70)) return false;
      return !el.hidden && [r.left + 10, r.right - 10].every(x =>
        [r.top + 10, r.bottom - 10].every(y => el.contains(document.elementFromPoint(x, y))));
    }, modal), 'pinned tooltip paints above the entire surface');
    await page.keyboard.press('Escape');
    assert.ok(await tip.isHidden());
    assert.ok(await host.isVisible(), 'Escape dismisses only the tooltip');
  }

  async function red(modal) {
    const changed = modal.locator('[data-ha-changed="1"]');
    assert.ok(await changed.evaluateAll(nodes => nodes.length && nodes.every(el => {
      const [r, g, b] = getComputedStyle(el).color.match(/\d+/g).map(Number);
      for (let n = el; n; n = n.parentElement) if (getComputedStyle(n).opacity !== '1') return false;
      return el.checkVisibility() && r > g && r > b && !el.closest('[role="tooltip"]');
    })), 'red, visible mutation diff');
  }

  for (const theme of ['dark', 'light']) for (const width of [1440, 390]) {
    const context = await open('ko', theme);
    const errors = [];
    context.on('console', m => { if (m.type() === 'error') errors.push(m.location().url.split('?')[0]); });
    context.on('weberror', () => errors.push('pageerror'));
    await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
    const page = await context.newPage();
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
    const store = await openSettings(page);
    const root = store.locator('.hs-store');
    await inspect(root, 'store', theme, '.hs-acts button, .hs-row-acts button');
    await help(page, root.locator('.hs-envelope'), false);
    const modal = store.locator('.d-ha-modal');
    const target = 'https://api.example.test/' + 'segment'.repeat(15);
    async function banner(dialog, name, url) {
      await inspect(dialog, name, theme, 'input, button');
      assert.equal(await dialog.locator('.d-ha-lock-url').innerText(), url);
      assert.ok(await dialog.locator('.d-ha-lock').evaluate(el =>
        el.checkVisibility() && !el.closest('details, [role="tooltip"]') &&
        el.querySelector('.inj').textContent && el.querySelector('.d-ha-lock-kv > :nth-child(6)').textContent &&
        el.scrollWidth <= el.clientWidth + 1 && el.scrollHeight <= el.clientHeight + 1), name);
    }
    await clickToOpenModal(store, '[data-hs-add]');
    await store.locator(ha('url')).fill(target);
    await store.locator(ha('slot')).fill('example');
    await banner(modal, 'add', target);
    await help(page, modal.locator('.d-ha-lock'), true);
    const input = store.locator(secretIn('value'));
    await input.fill(seed.typed.bearer);
    const eye = modal.locator('.d-ha-ibtn');
    await eye.evaluate(el => el.click());
    assert.equal(await input.getAttribute('type'), 'password');
    await eye.click();
    assert.equal(await input.getAttribute('type'), 'text');
    await store.locator(ha('vis-default-shared')).click();
    assert.equal(await input.getAttribute('type'), 'password');
    const saves = count('/save');
    await store.locator(ha('save') + ':enabled').evaluate(el => el.click());
    await modal.locator('.d-ha-err:visible').first().waitFor();
    assert.equal(count('/save'), saves);
    await store.locator(ha('cancel')).click();

    const id = seed.slots['webhook-q'];
    await clickToOpenModal(store, '[data-hs-key="edit:' + id + '"]');
    await banner(modal, 'edit', 'https://hooks.partner.example/');
    assert.ok(await modal.locator('.d-ha-masked').isVisible());
    await store.locator(ha('vis-default-shared')).click();
    await red(modal);
    await store.locator(ha('cancel')).click();
    await clickToOpenModal(store, '[data-hs-key="rotate:' + id + '"]');
    await banner(modal, 'replace', 'https://hooks.partner.example/');
    await red(modal);
    assert.equal(await input.getAttribute('type'), 'password');
    await store.locator(ha('cancel')).click();
    await clickToOpenModal(store, '[data-hs-sign-in]');
    await banner(modal, 'login', 'https://api.github.com/');
    await store.locator(ha('cancel')).click();

    await page.goto(base + '/s/livesession');
    await openQueue(page);
    await inspect(page.locator('.d-hq-pop'), 'requests', theme, 'button');
    await help(page, page.locator('.d-hq-card').first(), false);
    await clickToOpenModal(page, cardKey('review', seed.requests.mutation));
    const mutation = page.locator('.d-ha-modal');
    await banner(mutation, 'mutation', 'https://proxy.untrusted.example/github');
    await red(mutation);
    const ack = page.locator(ha('mut-ack'));
    await ack.evaluate(el => el.click());
    assert.ok(!await ack.isChecked());
    await ack.click();
    assert.ok(await ack.isChecked());
    await page.locator(ha('later')).click();
    await context.close();
    assert.deepEqual(errors, [], theme + ' ' + width);
    console.log('HTTP auth surfaces passed', theme, width);
  }
};
