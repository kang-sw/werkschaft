'use strict';

const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

async function assertRailBounds(page, label) {
  const rlist = page.locator('#rlist');
  await rlist.waitFor({ state: 'visible' });
  const box = await rlist.boundingBox();
  assert.ok(box && box.width > 0, `${label}: #rlist has non-zero box`);
  await page.mouse.move(box.x + box.width / 2, box.y + Math.min(box.height / 2, 120));
  await page.mouse.wheel(240, 0);

  const metrics = await page.evaluate(() => {
    const rl = document.getElementById('rlist');
    rl.scrollLeft = 120;
    const r = rl.getBoundingClientRect();
    const foldBtns = [...rl.querySelectorAll('.rfh')].map(el => ({
      kind: el.getAttribute('data-k'),
      rect: el.getBoundingClientRect().toJSON(),
    }));
    const controls = [...rl.querySelectorAll('.rfh, .rpwt, .rnew, .rdel, .r-config-gear, .wsbar .ct, .rrev, .drtail')]
      .filter(el => {
        const er = el.getBoundingClientRect();
        return er.width > 0 && er.height > 0;
      })
      .map(el => ({
        cls: el.className,
        right: el.getBoundingClientRect().right,
      }));
    return {
      scrollWidth: rl.scrollWidth,
      clientWidth: rl.clientWidth,
      scrollLeft: rl.scrollLeft,
      rlistRight: r.right,
      foldBtns,
      controls,
    };
  });

  assert.ok(
    metrics.scrollWidth <= metrics.clientWidth,
    `${label}: expected #rlist.scrollWidth (${metrics.scrollWidth}) <= clientWidth (${metrics.clientWidth})`
  );
  assert.equal(metrics.scrollLeft, 0, `${label}: #rlist.scrollLeft must remain 0 after horizontal scroll`);
  assert.ok(metrics.foldBtns.length >= 4, `${label}: expected worktree and plain-folder archive/trash buttons in #rlist`);
  for (const btn of metrics.foldBtns) {
    assert.ok(
      btn.rect.right <= metrics.rlistRight + 0.5,
      `${label}: archive/trash button (${btn.kind}) right=${btn.rect.right} exceeds #rlist right=${metrics.rlistRight}`
    );
  }
  for (const ctl of metrics.controls) {
    assert.ok(
      ctl.right <= metrics.rlistRight + 0.5,
      `${label}: control "${ctl.cls}" right=${ctl.right} exceeds #rlist right=${metrics.rlistRight}`
    );
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({ viewport: { width: 1680, height: 900 }, reducedMotion: 'reduce' });
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => {
      if (!String(e.message).includes('isValidTextAttachmentName')) errors.push(e.message);
    });
    await page.goto(base + '/');
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'attached' });
    if (!await page.locator('#rlist').isVisible()) await page.locator('#railbtn').click();
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'visible' });
    await page.locator('#rlist .rkids .rs[data-rid="kidlong"]').waitFor({ state: 'visible' });

    await assertRailBounds(page, 'docked-280px');
    await page.evaluate(() => document.documentElement.style.setProperty('--rail-w', '220px'));
    await assertRailBounds(page, 'docked-220px');

    await page.evaluate(() => document.documentElement.style.removeProperty('--rail-w'));
    await page.setViewportSize({ width: 1200, height: 800 });
    await page.evaluate(() => document.documentElement.classList.add('rail-open'));
    await page.locator('#rlist .rwt .rficons .rfh').first().waitFor({ state: 'visible' });
    await assertRailBounds(page, 'overlay-280px');

    assert.deepEqual(errors, [], 'unexpected pageerror: ' + errors.join('; '));
  } finally {
    await browser.close();
  }
})();
