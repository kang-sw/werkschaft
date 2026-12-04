'use strict';

const assert = require('node:assert/strict');

function createTierRoutingHelpers(page, origin, frame, card, ws1ID, wt1ID) {
  const settle = ms => page.waitForTimeout(ms || 250);
  const badge = () => card.locator('.scope-badge').first().getAttribute('data-state');
  const view = async (sc = 'global', h = 'claude', lh = '') => (await page.request.get(
    `${origin}/api/config/tier-routing?scope=${sc}&harness=${h}&lead_harness=${lh}&worktree=${wt1ID}${sc === 'project' ? '&target=' + ws1ID : ''}`
  )).json();

  async function setScope(scope) {
    if (await card.locator('[data-tier-inspector]').count()) await card.locator('[data-tier-inspector] .close').click();
    await frame.locator(`[data-settings-precedence] [data-settings-scope=${scope}]`).click();
    if (scope === 'global' || scope === 'project') {
      await card.locator(`[data-tier-scope-ident=${scope}]`).waitFor();
      await card.locator('.node').first().waitFor();
    }
    await settle(300);
  }

  async function drag(from, to, opts = {}) {
    const current = card.locator('[data-tier-inspector]');
    if (await current.count()) await current.locator('.close').click();
    await from.evaluate((el, toHandle) => {
      const box = el.closest('.scontent');
      const a = el.getBoundingClientRect(), b = toHandle.getBoundingClientRect(), c = box.getBoundingClientRect();
      box.scrollTop += (a.top + b.bottom) / 2 - (c.top + c.height / 2);
    }, await to.elementHandle());
    await settle(120);
    const a = await from.boundingBox(), b = await to.boundingBox();
    assert.ok(a && b, 'drag endpoints are on screen');
    await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
    await page.mouse.down();
    await page.mouse.move(a.x + a.width / 2 + 9, a.y + a.height / 2 + 9, { steps: 3 });
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 14 });
    if (opts.hold) await opts.hold();
    if (opts.cancel) { await page.keyboard.press('Escape'); await page.mouse.up(); return; }
    await page.mouse.up();
    await settle(300);
  }

  async function save() {
    const wrote = page.waitForResponse(r => /\/api\/config\/(set|reset)$/.test(new URL(r.url()).pathname));
    const reread = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing' && r.request().method() === 'GET');
    await card.locator('.dock .tr-save').click();
    const res = await wrote;
    assert.equal(res.status(), 200, await res.text());
    await reread;
    await settle(300);
  }

  return { view, settle, badge, setScope, drag, save };
}

module.exports = { createTierRoutingHelpers };
