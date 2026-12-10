// Real-browser check of the context meter breakdown popover: hover tip kept,
// click/Enter opens a viewport-clamped popover with the SVG donut + legend,
// SSE-style #r-ctx swaps keep it open without flicker, Esc / outside click /
// second click close it, hover cards never open it, no console errors.
// Run: WS_PLAYWRIGHT_MODULE=<abs playwright> node testdata/ctx-breakdown.browser.cjs <popover.json> <shots-dir>
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { assetBundle, meterMarkup } = require('./composer-meter-fixture.cjs');

const [fixturePath, output] = process.argv.slice(2);
assert.ok(fixturePath && output, 'pass popover fixture JSON and output directory');
const FIX = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const ASSETS = assetBundle();
const METER = { cur: 140400, soft: 110000, hard: 180000, native: 1000000 };

function meterWith(tpl) {
  const m = meterMarkup(METER);
  return m.replace(/<\/div>$/, tpl + '</div>');
}

function pageHtml({ theme, tpl, top }) {
  return `<!doctype html><html data-theme="${theme}" data-mode="live" data-rid="sess1" data-lang="en"><head><style>${ASSETS.css}</style><style>
    body { margin: 0; padding: 16px; min-height: 100vh; box-sizing: border-box; display: flex; flex-direction: column; justify-content: ${top ? 'flex-start' : 'flex-end'}; background: var(--wb-bg); color: var(--wb-fg); }
    .stage { width: 520px; max-width: 100%; }
  </style></head><body>${ASSETS.sprite}
  <div class="dwrap"><div class="top"><span id="r-head" class="region r-head"></span><span class="tcen"><button class="usage-toggle" type="button"></button><span id="talert" hidden></span></span></div><aside id="rail" hidden><div id="r-rail"><div class="rfoot"></div></div></aside></div>
  <div class="stage"><div id="composer" class="composer"><div id="r-ctx" class="region r-ctx" data-region="ctx">${meterWith(tpl)}</div><div class="crow"><div class="cfield"><textarea id="ctext" rows="1"></textarea></div><button type="button" class="csend" id="csend">Send</button></div></div></div>
  <div id="elsewhere" style="height:40px;width:40px;position:fixed;right:4px;top:4px"></div></body></html>`;
}

async function boot(ctx, opts) {
  const page = await ctx.newPage(), errors = [];
  page.on('pageerror', e => errors.push('pageerror: ' + e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });
  await page.setContent(pageHtml(opts));
  await page.evaluate(({ en }) => { window.wsI18n = { lang: 'en', t: en }; window.wsT = k => en[k] || k; window.wsTn = k => k; window.WebSocket = undefined; }, { en: ASSETS.en });
  await page.addScriptTag({ content: fs.readFileSync(path.resolve(__dirname, '../assets/generated/textfile-classic.mjs'), 'utf8') + '\n' + fs.readFileSync(path.resolve(__dirname, '../assets/ws-input.js'), 'utf8') + '\n' + fs.readFileSync(path.resolve(__dirname, '../assets/dashboard-compact-composer.js'), 'utf8') + '\n' + ASSETS.dashJs });
  return { page, errors };
}

const open = page => page.evaluate(() => { const e = document.querySelector('.ctx-bd'); return !!e && !e.hidden && getComputedStyle(e).display !== 'none'; });
const inViewport = async page => {
  const b = await page.locator('.ctx-bd').boundingBox(), v = page.viewportSize();
  return b.x >= 0 && b.y >= 0 && b.x + b.width <= v.width + 0.5 && b.y + b.height <= v.height + 0.5;
};
// swapCtx replaces the r-ctx region's innerHTML as the SSE swap does.
const swapCtx = (page, tpl) => page.evaluate(html => { document.getElementById('r-ctx').innerHTML = html; }, meterWith(tpl));
const raf = page => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

(async () => {
  fs.mkdirSync(output, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    for (const [theme, vw, vh] of [['dark', 1280, 900], ['light', 1280, 900], ['dark', 320, 700]]) {
      const label = `${theme}/${vw}`;
      const ctx = await browser.newContext({ viewport: { width: vw, height: vh }, colorScheme: theme, serviceWorkers: 'block' });
      const { page, errors } = await boot(ctx, { theme, tpl: FIX.available });
      const meter = page.locator('#r-ctx .sb-ctx');

      // Production-rendered meter keeps bucket colors through every threshold.
      await page.locator('#r-ctx').evaluate((e, html) => { e.innerHTML = html; }, FIX.meter);
      const segClasses = await page.locator('.sb-segment').evaluateAll(es => es.map(e => Array.from(e.classList).find(c => c.startsWith('cbd-k-'))));
      assert.deepEqual(segClasses, ['cbd-k-ws_prompt', 'cbd-k-compaction', 'cbd-k-base', 'cbd-k-ws', 'cbd-k-file', 'cbd-k-exec', 'cbd-k-agent', 'cbd-k-mailbox', 'cbd-k-other'], `${label}: WS prompt precedes gray base`);
      const baseline = await page.locator('.sb-segment').evaluateAll(es => es.map(e => getComputedStyle(e).backgroundColor));
      assert.equal(baseline.length, 9);
      assert.equal(new Set(baseline).size, 9, `${label}: compaction color distinct`);
      assert.ok(!/rgba\(0, 0, 0, 0\)|transparent/.test(baseline[1]), `${label}: compaction segment painted`);
      for (const level of ['', 'warn', 'd-hot', 'crit']) {
        await meter.evaluate((e, level) => { e.className = 'sb-ctx ' + level; }, level);
        assert.deepEqual(await page.locator('.sb-segment').evaluateAll(es => es.map(e => getComputedStyle(e).backgroundColor)), baseline);
        const state = await meter.evaluate(e => {
          const cs = s => getComputedStyle(e.querySelector(s));
          return {pct:cs('.sb-pct').color, tok:cs('.sb-tok').color, cache:cs('.sb-cache').color, glow:cs('.sb-bar').boxShadow};
        });
        if (level) {
          assert.equal(state.pct, state.tok);
          assert.equal(state.pct, state.cache);
          assert.notEqual(state.glow, 'none');
          assert.ok(state.glow.includes('px'));
        } else {
          assert.notEqual(state.pct, state.tok);
          assert.equal(state.glow, 'none');
        }
      }
      await meter.click();
      const legend = await page.locator('.ctx-bd .cbd-sw').evaluateAll(es => es.map(e => getComputedStyle(e).backgroundColor));
      assert.deepEqual(baseline, legend);
      await page.keyboard.press('Escape');
      await swapCtx(page, FIX.available);

      // 1. Hover keeps the compact tip; the popover stays closed.
      await meter.hover();
      assert.equal(await page.locator('.ctx-tip').evaluate(e => getComputedStyle(e).visibility), 'visible', `${label}: hover shows .ctx-tip`);
      assert.equal(await open(page), false, `${label}: hover alone must not open the popover`);
      assert.equal(await page.locator('.ctx-bd-src').evaluate(e => getComputedStyle(e).display), 'none', `${label}: source template is inert`);

      // 2. Click opens popover: donut + legend rows; tip hidden while open.
      await meter.click();
      assert.equal(await open(page), true, `${label}: click opens`);
      assert.equal(await page.locator('.ctx-bd svg.cbd-donut').count(), 1);
      assert.equal(await page.locator('.ctx-bd .cbd-arc').count(), 8, `${label}: 8 slices (no empty other)`);
      assert.equal(await page.locator('.ctx-bd .cbd-row').count(), 8);
      const rows = await page.locator('.ctx-bd .cbd-lbl').allTextContents();
      assert.deepEqual(rows, ['WS Prompt', 'Compaction', 'Base / unattributed', 'ws tool I/O', 'File inputs', 'Exec / shell outputs', 'Agent messages', 'Mailbox']);
      assert.equal(await page.locator('.ctx-bd .cbd-row[data-k="compaction"]').isVisible(), true, `${label}: compaction legend row visible`);
      assert.equal(await page.locator('.ctx-bd .cbd-arc[data-k="compaction"]').count(), 1);
      assert.match(await page.locator('.ctx-bd .cbd-tok').first().textContent(), /^~2\.0K$/);
      assert.equal(await page.locator('.ctx-bd .cbd-note:not(.cbd-na)').count(), 1, `${label}: footnote present`);
      assert.ok((await page.locator('.ctx-bd .cbd-grid').textContent()).includes('Hard compact') || (await page.locator('.ctx-bd .cbd-grid').textContent()).length > 20, `${label}: numeric summary present`);
      assert.equal(await page.locator('.ctx-tip').evaluate(e => getComputedStyle(e).display), 'none', `${label}: tip hidden while open`);
      assert.equal(await page.evaluate(() => document.getElementById('r-ctx').classList.contains('cbd-open')), true);
      assert.equal(await page.locator('.ctx-bd').evaluate(e => getComputedStyle(e).position), 'fixed');
      assert.equal(await page.locator('.ctx-bd').evaluate(e => e.parentElement === document.body), true, 'portaled to <body>');
      assert.equal(await inViewport(page), true, `${label}: popover inside viewport`);
      const pb = await page.locator('.ctx-bd').boundingBox(), mb = await meter.boundingBox();
      assert.ok(pb.y + pb.height <= mb.y + 1, `${label}: popover sits above the meter`);
      assert.equal(await page.locator('.ctx-bd').evaluate(e => getComputedStyle(e).borderTopWidth), '0px', 'borderless');
      assert.equal(await page.locator('.ctx-bd').evaluate(e => getComputedStyle(e).borderRadius), '10px');
      assert.ok((await page.locator('.ctx-bd').evaluate(e => getComputedStyle(e).fontVariantNumeric)).includes('tabular-nums'));

      // 3. Legend hover dims the other slices.
      await page.locator('.ctx-bd .cbd-row[data-k="file"]').hover();
      assert.equal(await page.locator('.ctx-bd .cbd-arc.cbd-dim').count(), 7, `${label}: other arcs dimmed`);
      assert.equal(await page.locator('.ctx-bd .cbd-arc[data-k="file"]').evaluate(e => e.classList.contains('cbd-dim')), false);
      await page.mouse.move(pb.x + pb.width / 2, pb.y + 4);
      await page.mouse.move(2, 2);
      await page.screenshot({ path: path.join(output, `popover-${theme}-${vw}.png`) });

      // 4. SSE-style swap: popover stays open, no hidden toggle, content refreshed.
      await page.evaluate(() => {
        window.__hid = 0;
        new MutationObserver(ms => ms.forEach(m => { if (m.attributeName === 'hidden') window.__hid++; })).observe(document.querySelector('.ctx-bd'), { attributes: true });
      });
      await swapCtx(page, FIX.changed);
      await raf(page);
      assert.equal(await open(page), true, `${label}: stays open across swap`);
      assert.equal(await page.evaluate(() => window.__hid), 0, `${label}: no hide/show flicker`);
      assert.equal(await page.locator('.ctx-bd .cbd-row').count(), 9, `${label}: refreshed legend (other now listed)`);
      assert.equal(await page.locator('.ctx-tip').evaluate(e => getComputedStyle(e).display), 'none', `${label}: tip still hidden`);
      assert.equal(await page.evaluate(() => document.getElementById('r-ctx').classList.contains('cbd-open')), true, 'cbd-open reapplied');
      assert.equal(await inViewport(page), true);
      // unavailable fallback via swap
      await swapCtx(page, FIX.na);
      await raf(page);
      assert.equal(await page.locator('.ctx-bd svg').count(), 0, `${label}: no donut without telemetry`);
      assert.equal(await page.locator('.ctx-bd .cbd-na').count(), 1);
      assert.match(await page.locator('.ctx-bd .cbd-na').textContent(), /unavailable \(total only\)/);
      await page.screenshot({ path: path.join(output, `popover-na-${theme}-${vw}.png`) });
      await swapCtx(page, FIX.available);
      await raf(page);
      assert.equal(await page.locator('.ctx-bd svg.cbd-donut').count(), 1);
      assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.classList.contains('sb-ctx')), true, `${label}: meter focus follows the swap`);

      // 5. Escape closes and returns focus to the meter.
      await page.keyboard.press('Escape');
      assert.equal(await open(page), false, `${label}: Escape closes`);
      assert.equal(await page.evaluate(() => document.getElementById('r-ctx').classList.contains('cbd-open')), false);
      assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.classList.contains('sb-ctx')), true, 'focus returns to meter');

      // 6. Keyboard open (Enter / Space), then outside click closes.
      await page.keyboard.press('Enter');
      assert.equal(await open(page), true, `${label}: Enter opens`);
      await page.locator('#elsewhere').click({ force: true });
      assert.equal(await open(page), false, `${label}: outside click closes`);
      await page.locator('#r-ctx .sb-ctx').focus();
      await page.keyboard.press('Space');
      assert.equal(await open(page), true, `${label}: Space opens`);
      await page.keyboard.press('Space');
      assert.equal(await open(page), false, `${label}: Space again closes`);

      // 7. Second click closes; click inside the popover keeps it open.
      await page.locator('#r-ctx .sb-ctx').click();
      assert.equal(await open(page), true);
      await page.locator('.ctx-bd .cbd-head').click();
      assert.equal(await open(page), true, `${label}: click inside stays open`);
      await page.locator('#r-ctx .sb-ctx').click();
      assert.equal(await open(page), false, `${label}: second click closes`);

      // 8. Resize while open re-clamps; viewport scroll keeps it attached.
      await page.locator('#r-ctx .sb-ctx').click();
      await page.setViewportSize({ width: Math.max(300, vw - 20), height: vh - 40 });
      await raf(page);
      assert.equal(await inViewport(page), true, `${label}: re-clamped after resize`);
      await page.keyboard.press('Escape');

      assert.deepEqual(errors, [], `${label}: console errors`);
      await ctx.close();
    }

    // Meter near the top: popover flips below and stays on screen.
    {
      const ctx = await browser.newContext({ viewport: { width: 900, height: 600 }, colorScheme: 'dark', serviceWorkers: 'block' });
      const { page, errors } = await boot(ctx, { theme: 'dark', tpl: FIX.available, top: true });
      await page.locator('#r-ctx .sb-ctx').click();
      assert.equal(await open(page), true);
      assert.equal(await inViewport(page), true, 'flipped popover inside viewport');
      const pb = await page.locator('.ctx-bd').boundingBox(), mb = await page.locator('#r-ctx .sb-ctx').boundingBox();
      assert.ok(pb.y >= mb.y + mb.height - 1, 'popover flips below the meter ' + JSON.stringify({ pb, mb }));
      assert.deepEqual(errors, []);
      await ctx.close();
    }

    // Hover-card preview (.shp) never opens the popover and never renders it.
    {
      const ctx = await browser.newContext({ viewport: { width: 900, height: 600 }, colorScheme: 'dark', serviceWorkers: 'block' });
      const { page, errors } = await boot(ctx, { theme: 'dark', tpl: '' });
      await page.evaluate(html => { document.body.insertAdjacentHTML('beforeend', '<div class="shp" id="shp" style="width:260px;padding:10px">' + html + '</div>'); }, meterMarkup(METER));
      await page.locator('#shp .sb-ctx').click();
      assert.equal(await open(page), false, '.shp meter click is inert');
      assert.equal(await page.locator('#shp .ctx-bd-src').count(), 0);
      assert.deepEqual(errors, []);
      await ctx.close();
    }
    console.log('ctx breakdown popover: all Playwright checks passed; PNGs in ' + path.resolve(output));
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
