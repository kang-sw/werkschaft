// The modal lives in the session iframe. Probe both documents at the same
// point to catch a rail painted or hit-tested above its backdrop.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

async function checkLayer(page, width, open) {
  await page.waitForFunction(expected => {
    const style = getComputedStyle(document.querySelector('#rail'));
    return document.documentElement.hasAttribute('data-fdim') === expected &&
      style.visibility === 'visible' && style.transform === 'none';
  }, open);
  const state = await page.evaluate(() => {
    const rail = document.querySelector('#rail');
    const r = rail.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    const hit = document.elementFromPoint(x, y);
    const frame = document.querySelector('iframe.sframe.on');
    const f = frame.getBoundingClientRect();
    const inside = frame.contentDocument.elementFromPoint(x - f.left, y - f.top);
    return {
      dim: document.documentElement.hasAttribute('data-fdim'),
      brightness: Number(document.documentElement.style.getPropertyValue('--fdim')),
      z: getComputedStyle(frame.parentElement).zIndex,
      railEvents: getComputedStyle(rail).pointerEvents,
      overModal: hit === frame && !!inside?.closest('.ssu-back.open'),
      overRail: rail.contains(hit),
    };
  });
  console.log(width, open ? 'open' : 'closed', JSON.stringify(state));
  assert.equal(state.dim, open);
  assert.equal(state.railEvents, open ? 'none' : 'auto');
  assert.equal(state.overModal, open);
  assert.equal(state.overRail, !open);
  if (open) assert.ok(state.brightness > 0 && state.brightness < 1);
}

async function exercise(page, width) {
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.goto(base + '/s/livesession');
  const frame = page.frameLocator('iframe.sframe.on');
  await frame.locator('#r-ctx .sb-segment').first().waitFor({ state: 'attached' });
  const drawer = width < 1600;
  const rail = page.locator('#rail');
  assert.equal(await rail.isVisible(), !drawer, 'initial rail mode');
  assert.equal(await page.locator('html[data-fdim]').count(), 0);

  async function open() {
    await frame.locator('#r-ctx .sb-top').click({ position: { x: 40, y: 12 } });
    await frame.locator('.ssu-back.open[data-state="data"] .ssu-pop').waitFor();
    await page.locator('html[data-fdim]').waitFor();
  }

  // Normal Escape must work without changing the initial rail mode.
  await open();
  assert.equal(await rail.isVisible(), !drawer);
  assert.equal(await rail.evaluate(el => getComputedStyle(el).pointerEvents), 'none');
  await page.keyboard.press('Escape');
  await frame.locator('.ssu-back').waitFor({ state: 'hidden' });
  await page.locator('html[data-fdim]').waitFor({ state: 'detached' });
  assert.equal(await rail.isVisible(), !drawer);
  assert.equal(await rail.evaluate(el => getComputedStyle(el).pointerEvents), 'auto');

  // Reopening reuses the backdrop. Exercise the overlapping drawer on
  // this pass because its memo field takes focus on narrow screens.
  await open();
  if (drawer) await page.keyboard.press('Control+Backquote');
  await checkLayer(page, width, true);
  if (shots) await page.screenshot({ path: path.join(shots, 'ssu-dim-open-' + width + '.png'), animations: 'disabled' });
  await frame.locator('.ssu-back').click({ position: { x: 5, y: 5 } });
  await frame.locator('.ssu-back').waitFor({ state: 'hidden' });
  await checkLayer(page, width, false);
  if (shots) await page.screenshot({ path: path.join(shots, 'ssu-dim-closed-' + width + '.png'), animations: 'disabled' });
  await page.locator('#rail .rs[data-rid="boardsession"] .rl').click();
  await page.waitForURL(base + '/s/boardsession');
  console.log(width, 'rail navigation restored');
  assert.deepEqual(errors, []);
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    for (const viewport of [{ width: 1440, height: 900 }, { width: 1920, height: 1080 }, { width: 420, height: 800 }]) {
      const context = await browser.newContext({ viewport, serviceWorkers: 'block' });
      context.setDefaultTimeout(10000);
      await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort());
      try {
        await exercise(await context.newPage(), viewport.width);
      } finally {
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
