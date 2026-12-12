// Chromium acceptance: the session telemetry modal (.ssu-back.open, local
// z-index 70 inside the session iframe) must lift the shell frame above the
// outer rail (data-fdim) and, on close, lower it so the rail is usable again.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots] = process.argv.slice(2);
// WS_SSU_DIM_SOFT=1 reports a failed check and goes on (the before capture).
const soft = process.env.WS_SSU_DIM_SOFT === '1';
const check = (ok, msg) => { if (soft && !ok) console.log('FAILED: ' + msg); else assert.ok(ok, msg); };
const shot = (page, name) => shots ? (fs.mkdirSync(shots, { recursive: true }), page.screenshot({ path: path.join(shots, name + '.png') })) : Promise.resolve();

// What owns the point at the rail's centre in the outer shell document.
const railProbe = page => page.evaluate(() => {
  const r = document.querySelector('#rail').getBoundingClientRect();
  const hit = document.elementFromPoint(r.x + Math.min(r.width / 2, 40), Math.min(r.y + r.height / 2, innerHeight - 80));
  return {
    fdim: document.documentElement.hasAttribute('data-fdim'),
    hitFrame: !!(hit && hit.closest('.frames')),
    hitRail: !!(hit && hit.closest('#rail')),
    hit: hit ? hit.tagName + '.' + hit.className + '#' + hit.id : null,
    railPE: getComputedStyle(document.querySelector('#rail')).pointerEvents,
    framesZ: getComputedStyle(document.querySelector('.frames')).zIndex,
  };
});

async function openModal(frame) {
  await frame.waitForFunction(() => document.querySelectorAll('#r-ctx .sb-segment').length > 0, null, { timeout: 10000 });
  await frame.locator('#r-ctx .sb-top').click({ position: { x: 40, y: 12 } });
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const vp of [{ width: 1440, height: 900 }, { width: 1920, height: 1080 }, { width: 420, height: 800 }]) {
      const context = await browser.newContext({ viewport: vp });
      await context.addInitScript(() => {
        if (self !== top) return;
        const w = navigator.serviceWorker;
        if (w) Object.getPrototypeOf(w).register = async () => { throw new Error('No service workers in fixture'); };
      });
      await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort());
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto(base + '/s/livesession');
      const tag = `${vp.width}`;
      const frameEl = page.locator('iframe.sframe.on');
      await frameEl.waitFor({ state: 'attached', timeout: 10000 });
      const frame = await (await frameEl.elementHandle()).contentFrame();
      await frame.locator('#r-ctx .sb-ctx').waitFor({ timeout: 10000 });
      await page.waitForTimeout(400);
      const shell = await page.evaluate(() => !!document.querySelector('#rail') && getComputedStyle(document.querySelector('#rail')).display !== 'none');
      console.log(`${tag}: rail present=${shell}`);
      const before = shell ? await railProbe(page) : null;
      if (before) check(!before.fdim && before.railPE === 'auto', `${tag}: calm shell has no data-fdim and a usable rail (${JSON.stringify(before)})`);

      await openModal(frame);
      await frame.waitForFunction(() => document.querySelector('.ssu-back.open'), null, { timeout: 5000 });
      // Below 1600px the rail is a drawer; open it behind the modal so its layer is observable.
      if (shell && vp.width < 1600) await page.evaluate(() => document.documentElement.classList.add('rail-open'));
      await page.waitForTimeout(500);
      await shot(page, `ssu-dim-open-${tag}`);
      if (shell) {
        const open = await railProbe(page);
        console.log(`${tag}: open ${JSON.stringify(open)}`);
        check(open.fdim, `${tag}: opening the modal sets data-fdim`);
        check(open.hitFrame && !open.hitRail, `${tag}: the frame (modal) is above the rail while open`);
        check(open.railPE === 'none', `${tag}: rail is inert behind the modal`);
      }

      // Close by Escape (the modal's own lifecycle).
      await page.keyboard.press('Escape');
      await frame.waitForFunction(() => !document.querySelector('.ssu-back.open'), null, { timeout: 5000 });
      await page.waitForTimeout(500);
      await shot(page, `ssu-dim-closed-${tag}`);
      if (shell) {
        const closed = await railProbe(page);
        console.log(`${tag}: closed ${JSON.stringify(closed)}`);
        check(!closed.fdim, `${tag}: closing clears data-fdim`);
        check(closed.hitRail && closed.railPE === 'auto', `${tag}: the rail is usable again after close`);
      }

      // Reopen and close by backdrop click.
      await page.evaluate(() => document.documentElement.classList.remove('rail-open'));
      await openModal(frame);
      await frame.waitForFunction(() => document.querySelector('.ssu-back.open'), null, { timeout: 5000 });
      await frame.evaluate(() => document.querySelector('.ssu-back').dispatchEvent(new MouseEvent('click', { bubbles: true })));
      await frame.waitForFunction(() => !document.querySelector('.ssu-back.open'), null, { timeout: 5000 });
      await page.waitForTimeout(500);
      if (shell) check(!(await railProbe(page)).fdim, `${tag}: backdrop close clears data-fdim`);
      assert.deepEqual(errors, [], `${tag}: page errors`);
      await context.close();
    }
    console.log('shell usage modal dim: ok');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
