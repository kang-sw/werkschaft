// Compact Companion chat: the Extra Motion overlay must not collapse in the
// column-flex layout and its ink must paint over the live .activity row.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [base, shotDir] = process.argv.slice(2);

(async () => {
  if (shotDir) fs.mkdirSync(shotDir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({ viewport: { width: 380, height: 640 }, colorScheme: 'dark', reducedMotion: 'no-preference' });
    applyDefaultTimeouts(ctx);
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text() + ' ' + m.location().url); });
    page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    // The Companion messenger mounts the compact page in a same-origin iframe
    // (a top-level load would serve the shell), so host it the same way.
    await page.route('**/qa-host', r => r.fulfill({ contentType: 'text/html', body: '<!doctype html><body></body>' }));
    await page.goto(base + '/qa-host', { waitUntil: 'domcontentloaded' });
    await page.evaluate(src => {
      document.body.innerHTML = '';
      document.body.style.margin = '0';
      const f = document.createElement('iframe');
      f.id = 'cf';
      f.style.cssText = 'width:380px;height:640px;border:0';
      f.src = src;
      document.body.appendChild(f);
    }, '/s/livesession?frame=1&compact=1');
    const frame = await (await page.waitForSelector('#cf')).contentFrame();
    await frame.waitForSelector('#r-convlive .clive .activity');
    await frame.waitForSelector('.d-conv-motion-overlay:not([hidden])');
    const painted = await frame.waitForFunction(() => {
      const state = window.WsConvMotion?.getInstance()?.getState();
      if (!state?.rafActive) return false;
      if (state.engine !== 'worker') throw new Error('Expected motion worker, got ' + state.engine);
      if (state.canvasHidden || state.runnerMode !== 'thinking') return false;
      const r = el => { const b = el.getBoundingClientRect(); return { x: b.x, y: b.y, w: b.width, h: b.height }; };
      const ov = document.querySelector('.d-conv-motion-overlay');
      const cv = ov.querySelector('canvas');
      const act = document.querySelector('.clive .activity');
      const spin = act.querySelector('.spin');
      const ar = spin.getBoundingClientRect();
      const cr = cv.getBoundingClientRect();
      if (!cv.width || !cv.height || !cr.width || !cr.height) return false;
      // The worker owns the source context. Read its presented bitmap on a separate surface.
      const scratch = document.createElement('canvas');
      scratch.width = cv.width;
      scratch.height = cv.height;
      const ctx2 = scratch.getContext('2d');
      ctx2.drawImage(cv, 0, 0);
      const data = ctx2.getImageData(0, 0, cv.width, cv.height).data;
      const sx = cv.width / cr.width, sy = cv.height / cr.height;
      // ink near the spin anchor (+-40 css px)
      const cx = (ar.x + ar.width / 2 - cr.x) * sx, cy = (ar.y + ar.height / 2 - cr.y) * sy;
      let total = 0, near = 0;
      for (let y = 0; y < cv.height; y++) for (let x = 0; x < cv.width; x++) {
        if (data[(y * cv.width + x) * 4 + 3] > 12) {
          total++;
          if (Math.abs(x - cx) < 40 * sx && Math.abs(y - cy) < 40 * sy) near++;
        }
      }
      if (total <= 20 || near <= 10) return false;
      return { engine: state.engine, overlay: r(ov), canvas: r(cv), activity: r(act), spin: r(spin), motionActive: act.dataset.motionActive, total, near, text: act.textContent.trim() };
    });
    const m = await painted.jsonValue();
    console.log(JSON.stringify(m));
    assert.equal(m.motionActive, '1', 'thinking spinner uses the motion overlay');
    assert.ok(m.overlay.w > 100 && m.overlay.h > 100, 'overlay has real size');
    assert.ok(m.canvas.w > 100 && m.canvas.h > 100, 'canvas has real size');
    assert.ok(m.spin.w > 0 && m.spin.y >= m.overlay.y && m.spin.y + m.spin.h <= m.overlay.y + m.overlay.h, 'spin anchor inside overlay');
    assert.ok(m.total > 20, 'canvas painted ink: ' + m.total);
    assert.ok(m.near > 10, 'ink aligned with .activity spin anchor: ' + m.near);
    if (shotDir) await page.screenshot({ path: path.join(shotDir, '01-compact-thinking-spinner.png') });
    assert.deepEqual(errors, [], 'no console errors');
    console.log('OK');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
