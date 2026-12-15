// Real Chromium acceptance & optional visual-capture harness for Extra Motion
// in the real shell + session iframe layout.
// Run via TestConvExtraMotionBrowser when WS_PLAYWRIGHT_MODULE is set.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [base, mockupPath] = process.argv.slice(2);
const shotDir = process.env.WS_MOTION_SHOT_DIR || '';

async function waitSessionFrame(page) {
  await page.waitForSelector('iframe.sframe.on');
  const handle = await page.locator('iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.waitForSelector('#r-convlive .clive .activity');
  return frame;
}

async function waitForWorkerPaint(frame, theme) {
  const paint = await frame.waitForFunction(theme => {
    if ((document.documentElement.dataset.theme || 'dark') !== theme) return false;
    const state = window.WsConvMotion?.getInstance()?.getState();
    if (!state?.rafActive || state.canvasHidden) return false;
    if (state.engine !== 'worker') throw new Error('Expected motion worker, got ' + state.engine);
    const c = document.querySelector('.d-conv-motion-canvas');
    if (!c?.clientWidth || !c.clientHeight || !c.width || !c.height) return false;
    // The source is transferred. Read only the bitmap presented to Chromium.
    const scratch = document.createElement('canvas');
    scratch.width = c.width;
    scratch.height = c.height;
    const ctx = scratch.getContext('2d');
    ctx.drawImage(c, 0, 0);
    const data = ctx.getImageData(0, 0, c.width, c.height).data;
    let n = 0;
    for (let i = 3; i < data.length; i += 4) {
      if (data[i] > 12) n++;
    }
    return n > 40 && n;
  }, theme);
  console.log(theme, 'worker paint pixels', await paint.jsonValue());
}

async function checkPulse(frame, mode, page, shot) {
  async function waitForImpact(active) {
    const observed = await frame.waitForFunction(active => {
      const state = window.WsConvMotion.getInstance().getState();
      if (state.engine !== 'worker' || !state.rafActive || state.canvasHidden) {
        throw new Error('Lost live worker during pulse: ' + JSON.stringify(state));
      }
      return (active ? state.impacts > 0 : state.impacts === 0) && state;
    }, active);
    return (await observed.jsonValue()).impacts;
  }

  const before = await waitForImpact(false);
  const accepted = await frame.evaluate(mode => {
    const eng = window.WsConvMotion.getInstance();
    const sent = eng.pulseAnchor(mode);
    eng.relayout();
    return sent;
  }, mode);
  assert.ok(accepted, 'live anchor must accept ' + mode + ' pulse');
  const peak = await waitForImpact(true);
  if (shotDir) await page.screenshot({ path: path.join(shotDir, shot) });
  const retired = await waitForImpact(false);
  console.log(shot, 'worker impacts', before, peak, retired);
}

(async () => {
  if (shotDir) fs.mkdirSync(shotDir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    // 1. Dark mode (default) — full live motion, in-place anchor pulse, hover-revealed
    // hold-to-mute pill, shell<->frame Settings sync
    const darkCtx = await browser.newContext({ viewport: { width: 1700, height: 900 }, colorScheme: 'dark', reducedMotion: 'no-preference' });
    applyDefaultTimeouts(darkCtx);
    const page = await darkCtx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
    const frame = await waitSessionFrame(page);

    async function openSettings() {
      const gear = page.locator('.settings-toggle');
      if (!await gear.isVisible()) await page.locator('#railbtn').click();
      await gear.click();
      await page.waitForSelector('#gmenu:not([hidden])');
    }
    async function closeSettings() {
      await page.keyboard.press('Escape');
      await page.waitForSelector('#gmenu[hidden]', { state: 'attached' });
    }

    // Verify shell Settings popover: no layout switcher, Extra Motion present and default ON
    await openSettings();
    assert.equal(await page.locator('#gmenu [data-layout]').count(), 0, 'obsolete layout switcher must be absent');
    assert.equal(await page.locator('#gmenu [data-extra-motion="on"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('#gmenu [data-extra-motion="off"]').getAttribute('aria-pressed'), 'false');
    assert.equal(await frame.locator('#grid').getAttribute('data-layout'), 'auto');

    await page.locator('#gmenu [data-theme-set="dark"][aria-pressed="true"]').waitFor();
    await waitForWorkerPaint(frame, 'dark');
    if (shotDir) {
      await page.screenshot({ path: path.join(shotDir, 'dark-settings-and-sway.png') });
    }
    await closeSettings();

    // Reveal the mute button before starting each short-lived ring.
    const muteSel = '#r-convlive .clive .activity [data-motion-mute]';
    await frame.hover('#r-convlive .clive .activity');
    await frame.waitForFunction(selector => {
      const el = document.querySelector(selector);
      return el && parseFloat(getComputedStyle(el).opacity) > 0.85;
    }, muteSel);
    await checkPulse(frame, 'ok', page, 'dark-ok-pulse-and-hover-mute.png');
    await checkPulse(frame, 'fail', page, 'dark-fail-pulse.png');

    // Single short click on the inline pill must NOT mute (1s hold-gated)
    await frame.hover('#r-convlive .clive .activity');
    await frame.click(muteSel);
    // The delegated pointer release clears the hold state synchronously.
    await frame.locator(muteSel + ':not([data-hold-state])').waitFor();
    const afterClick = await frame.evaluate(() => ({
      st: window.WsConvMotion.getInstance().getState(),
      ls: localStorage.getItem('ws.dashboard.extraMotion')
    }));
    assert.equal(afterClick.st.rafActive, true, 'plain click must not stop rAF');
    assert.equal(afterClick.st.canvasHidden, false, 'plain click must not hide canvas');
    assert.notEqual(afterClick.ls, 'off', 'plain click must not persist off');

    // 1s press-and-hold + release inside bounds -> turns off Extra Motion, 0 rAF,
    // hides canvas, syncs shell Settings + localStorage
    await frame.hover(muteSel);
    await page.mouse.down();
    await frame.locator(muteSel + '[data-hold-state="holding"]').waitFor();
    const midHold = await frame.evaluate(() => {
      const el = document.querySelector('#r-convlive .clive .activity [data-motion-mute]');
      const before = getComputedStyle(el, '::before');
      return {
        state: el.getAttribute('data-hold-state'),
        opacity: parseFloat(getComputedStyle(el).opacity),
        anim: before.animationName,
        dur: before.animationDuration
      };
    });
    assert.equal(midHold.state, 'holding', 'mid-hold reports holding state');
    assert.ok(midHold.opacity > 0.85, `pill must stay visible mid-hold, opacity=${midHold.opacity}`);
    assert.equal(midHold.anim, 'd-hold-bar', 'hold bar keyframes must run on ::before');
    assert.equal(midHold.dur, '1s', 'hold bar duration must match the 1000ms hold');
    await frame.locator(muteSel + '[data-hold-state="ready"]').waitFor();
    await page.mouse.up();
    await frame.waitForFunction(() => !window.WsConvMotion.getInstance().getState().rafActive);
    await page.locator('#gmenu [data-extra-motion="off"][aria-pressed="true"]').waitFor({ state: 'attached' });
    const afterMuteFrame = await frame.evaluate(() => ({
      st: window.WsConvMotion.getInstance().getState(),
      ls: localStorage.getItem('ws.dashboard.extraMotion'),
      fallback: document.querySelector('#r-convlive .clive .activity').getAttribute('data-motion-fallback')
    }));
    const afterMuteShell = await page.evaluate(() => ({
      ls: localStorage.getItem('ws.dashboard.extraMotion'),
      offPressed: document.querySelector('#gmenu [data-extra-motion="off"]').getAttribute('aria-pressed'),
      onPressed: document.querySelector('#gmenu [data-extra-motion="on"]').getAttribute('aria-pressed')
    }));
    assert.equal(afterMuteFrame.st.rafActive, false, 'mute must stop rAF');
    assert.equal(afterMuteFrame.st.canvasHidden, true, 'mute must hide canvas');
    assert.equal(afterMuteFrame.ls, 'off', 'frame localStorage persisted off');
    assert.equal(afterMuteShell.ls, 'off', 'shell localStorage synced off');
    assert.equal(afterMuteShell.offPressed, 'true', 'shell Settings OFF button synced');
    assert.equal(afterMuteShell.onPressed, 'false', 'shell Settings ON button synced');
    assert.equal(afterMuteFrame.fallback, '1', 'static semantic dot fallback active');

    // Re-enable from shell Settings popover -> resumes frame motion
    await openSettings();
    await page.click('#gmenu [data-extra-motion="on"]');
    await waitForWorkerPaint(frame, 'dark');
    const afterReenable = await frame.evaluate(() => window.WsConvMotion.getInstance().getState());
    assert.equal(afterReenable.rafActive, true, 're-enabling via shell Settings resumes rAF');
    assert.equal(afterReenable.canvasHidden, false, 're-enabling via shell Settings unhides canvas');

    // 2. Light mode visual check
    await page.click('#gmenu [data-theme-set="light"]');
    await page.locator('html[data-theme="light"]').waitFor();
    await frame.locator('html[data-theme="light"]').waitFor();
    await checkPulse(frame, 'ok', page, 'light-settings-and-motion.png');
    // Wait through a full worker pulse after the theme change before sampling sway.
    await waitForWorkerPaint(frame, 'light');
    assert.deepEqual(errors, [], `unexpected page errors in dark/light run: ${errors.join('; ')}`);
    await darkCtx.close();

    // 3. prefers-reduced-motion: reduce — strict 0 rAF + static semantic dot fallback
    const redCtx = await browser.newContext({ viewport: { width: 1320, height: 860 }, colorScheme: 'dark', reducedMotion: 'reduce' });
    applyDefaultTimeouts(redCtx);
    const rpage = await redCtx.newPage();
    const rErrors = [];
    rpage.on('pageerror', e => rErrors.push(e.message));
    await rpage.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
    const rframe = await waitSessionFrame(rpage);
    await rframe.locator('#r-convlive .clive .activity[data-motion-fallback="1"]').waitFor();
    const redState = await rframe.evaluate(() => ({
      st: window.WsConvMotion.getInstance().getState(),
      fallback: document.querySelector('#r-convlive .clive .activity').getAttribute('data-motion-fallback')
    }));
    assert.equal(redState.st.reducedMotion, true);
    assert.equal(redState.st.rafActive, false, 'reduced-motion must enforce 0 rAF');
    assert.equal(redState.st.canvasHidden, true, 'reduced-motion must hide canvas');
    assert.equal(redState.fallback, '1', 'reduced-motion must show static semantic dot fallback');
    if (shotDir) {
      await rpage.screenshot({ path: path.join(shotDir, 'reduced-motion-fallback.png') });
    }
    assert.deepEqual(rErrors, [], `unexpected page errors in reduced-motion run: ${rErrors.join('; ')}`);
    await redCtx.close();

    // 4. Optional mockup.html reference screenshot for visual diffing
    if (shotDir) {
      assert.ok(mockupPath && fs.existsSync(mockupPath), `mockup reference file missing: ${mockupPath}`);
      const mCtx = await browser.newContext({ viewport: { width: 1320, height: 860 }, colorScheme: 'dark', reducedMotion: 'no-preference' });
      applyDefaultTimeouts(mCtx);
      const mPage = await mCtx.newPage();
      const mErrors = [];
      mPage.on('pageerror', e => mErrors.push(e.message));
      await mPage.goto(pathToFileURL(mockupPath).href, { waitUntil: 'domcontentloaded' });
      assert.deepEqual(mErrors, [], `unexpected page errors on mockup load: ${mErrors.join('; ')}`);
      await mPage.locator('#wbv10-root .wbv10-settings-card').waitFor();
      const refPaint = await mPage.waitForFunction(async () => {
        await document.fonts.ready;
        const settings = document.querySelector('#wbv10-root .wbv10-settings-card');
        const motionOn = document.querySelector('#wbv10-motion-on');
        const rafText = document.querySelector('#wbv10-raf-text');
        const stageTag = document.querySelector('#wbv10-stage-tag');
        if (!settings || !motionOn?.classList.contains('is-active') || motionOn.getAttribute('aria-checked') !== 'true' || !rafText?.textContent?.trim() || !stageTag?.textContent?.trim()) {
          return false;
        }
        const sRect = settings.getBoundingClientRect();
        if (sRect.width <= 0 || sRect.height <= 0) return false;
        const c = document.querySelector('#wbv10-canvas');
        if (!c || !c.clientWidth || !c.clientHeight || !c.width || !c.height) return false;
        // Read presented pixels via a separate scratch canvas to avoid touching target canvas context state.
        const scratch = document.createElement('canvas');
        scratch.width = c.width;
        scratch.height = c.height;
        const ctx = scratch.getContext('2d');
        if (!ctx) return false;
        ctx.drawImage(c, 0, 0);
        const data = ctx.getImageData(0, 0, scratch.width, scratch.height).data;
        let n = 0;
        for (let i = 3; i < data.length; i += 4) {
          if (data[i] > 12) n++;
        }
        return n > 40 && n;
      });
      console.log('mockup reference paint pixels', await refPaint.jsonValue());
      assert.deepEqual(mErrors, [], `unexpected page errors in mockup reference run: ${mErrors.join('; ')}`);
      await mPage.screenshot({ path: path.join(shotDir, 'mockup-reference.png') });
      await mCtx.close();
    }

    console.log('Conv Extra Motion browser acceptance (dark, light, hold-to-mute, shell<->frame Settings sync, reduced-motion) passed.');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
