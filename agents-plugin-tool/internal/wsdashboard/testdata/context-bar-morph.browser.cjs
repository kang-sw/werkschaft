// Chromium acceptance for the morphing context bar (context-bar-morph.ts):
// strict 32px hover boundary, inert reveal, no layout shift, callout
// geometry, SSE swap survival, high-fill chip, compact mode, the click spine,
// and reduced motion. argv: <base> [captureDir]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const base = process.argv[2];
const captureDir = process.argv[3] || '';
const until = (frame, fn, arg) => frame.waitForFunction(fn, arg, { timeout: 5000 });

async function openFrame(tab, id) {
 await tab.goto(base + '/s/' + id);
 const frameEl = tab.locator('iframe.sframe.on');
 await frameEl.waitFor({ state: 'visible' });
 const page = await (await frameEl.elementHandle()).contentFrame();
 await page.locator('#r-ctx .sb-top .sb-ctx').waitFor();
 await page.waitForFunction(() => document.querySelectorAll('#r-ctx .sb-segment').length > 0);
 return page;
}

// hostFrame mounts a framed session page in a same-origin iframe filling the
// viewport (a top-level load serves the shell), as the Companion host does.
async function hostFrame(tab, src) {
 await tab.route('**/qa-host', r => r.fulfill({ contentType: 'text/html', body: '<!doctype html><body style="margin:0"></body>' }));
 await tab.goto(base + '/qa-host', { waitUntil: 'domcontentloaded' });
 await tab.evaluate(s => {
  const f = document.createElement('iframe');
  f.id = 'hf';
  f.style.cssText = 'display:block;width:100vw;height:100vh;border:0';
  f.src = s;
  document.body.appendChild(f);
 }, src);
 const frame = await (await tab.waitForSelector('#hf')).contentFrame();
 await frame.waitForFunction(() => document.querySelectorAll('#r-ctx .sb-segment').length > 0);
 return frame;
}

// Rects of everything that must not move when the bar opens.
const layoutBoxes = () => {
 const box = el => { const r = el.getBoundingClientRect(); return [r.left, r.top, r.width, r.height].map(v => Math.round(v * 10) / 10); };
 const q = s => document.querySelector(s);
 return { convo: box(q('#convo')), composer: box(q('#composer')), region: box(q('#r-ctx')), row: box(q('#r-ctx .sb-top')),
  scroll: document.scrollingElement.scrollTop };
};

// Per-lane callout geometry: rects plus the anchor x of the segment each
// callout names; zero overlap and monotone anchors mean zero crossing.
const lanes = () => ['top', 'bot'].map(side => {
 const cos = Array.from(document.querySelectorAll('#r-ctx .sb-lane.' + side + ' .sb-co')).map(co => {
  const r = co.getBoundingClientRect();
  const k = co.getAttribute('data-k') || (Array.from(co.classList).find(c => c.startsWith('cbd-k-')) || '').slice(6);
  const seg = document.querySelector('#r-ctx .sb-segment[data-k="' + k + '"]').getBoundingClientRect();
  return { k, left: r.left, right: r.right, top: r.top, bottom: r.bottom, anchor: seg.left + seg.width / 2 };
 }).sort((a, b) => a.left - b.left);
 return { side, cos };
});

function assertLanes(ls, label) {
 let total = 0;
 for (const { side, cos } of ls) {
  total += cos.length;
  for (let i = 1; i < cos.length; i++) {
   const a = cos[i - 1], b = cos[i];
   assert.ok(a.right <= b.left + 0.5, `${label}: ${side} callouts ${a.k}/${b.k} overlap ${JSON.stringify([a, b])}`);
   assert.ok(a.anchor < b.anchor, `${label}: ${side} leaders ${a.k}/${b.k} cross ${JSON.stringify([a, b])}`);
  }
 }
 return total;
}

// Collect ws:session-usage-open details dispatched on the document.
const armSpine = () => {
 window.__usage = [];
 if (!window.__usageArmed) {
  window.__usageArmed = true;
  document.addEventListener('ws:session-usage-open', e => window.__usage.push(e.detail));
 }
};

(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  const ctx = await browser.newContext({ locale: 'ko-KR', viewport: { width: 1280, height: 860 } });
  const tab = await ctx.newPage();
  const page = await openFrame(tab, 'livesession');
  const row = page.locator('#r-ctx .sb-top');

  // Region identity, fixed row height, spine attributes.
  const facts = await page.evaluate(() => {
   const r = document.querySelector('#r-ctx .sb-top');
   return { ctx: !!document.querySelector('#r-ctx .sb-ctx'), h: r.getBoundingClientRect().height, reply: r.getAttribute('data-reply-id'),
    described: document.querySelector('#r-ctx .sb-ctx').getAttribute('aria-describedby'), hint: !!document.getElementById('sb-open-hint'),
    scope: Array.from(document.querySelectorAll('#r-ctx .sb-half .sb-sub')).map(s => s.textContent),
    labels: Array.from(document.querySelectorAll('#r-ctx .sb-half .sb-lbl')).map(s => s.textContent),
    cue: (document.querySelector('#r-ctx .sb-cue') || {}).textContent };
  });
  assert.ok(facts.ctx, '#r-ctx .sb-ctx missing');
  assert.equal(facts.h, 32, 'row height ' + facts.h);
  assert.equal(facts.reply, 'livesession');
  assert.equal(facts.described, 'sb-open-hint');
  assert.ok(facts.hint);
  assert.equal(facts.scope.length, 2, JSON.stringify(facts));
  for (const s of facts.scope) assert.match(s, /이 세션 단독/, JSON.stringify(facts));
  assert.deepEqual(facts.labels, ['이 세션 누적', '이 세션 최근 5시간']);
  assert.match(facts.cue, /클릭 → 세션 텔레메트리/);
  const pristine = await page.evaluate(() => document.getElementById('r-ctx').innerHTML);

  for (const width of [1280, 960, 760]) {
   await tab.setViewportSize({ width, height: 860 });
   await tab.mouse.move(2, 2);
   await until(page, () => !document.getElementById('r-ctx').classList.contains('sb-open'));
   const before = await page.evaluate(layoutBoxes);
   const rb = await row.boundingBox();
   const cx = rb.x + rb.width / 2;

   // Strict 32px boundary: one pixel above the row (inside the would-be sheet) stays closed.
   await tab.mouse.move(cx, rb.y - 1);
   await tab.mouse.move(cx, rb.y - 40);
   await page.waitForTimeout(80);
   assert.equal(await page.evaluate(() => document.getElementById('r-ctx').classList.contains('sb-open')), false, `${width}: opened outside the row`);
   await tab.mouse.move(cx, rb.y + 1);
   await until(page, () => document.getElementById('r-ctx').classList.contains('sb-open'));
   await page.waitForTimeout(700); // 0.44s morph + staggered callouts
   const after = await page.evaluate(layoutBoxes);
   assert.deepEqual(after, before, `${width}: opening shifted layout`);

   const inert = await page.evaluate(() => {
    const pe = s => Array.from(document.querySelectorAll(s)).map(e => getComputedStyle(e).pointerEvents);
    const r = document.querySelector('#r-ctx .sb-top').getBoundingClientRect();
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top - 50);
    return { pe: [...pe('#r-ctx .sb-reveal'), ...pe('#r-ctx .sb-sheet'), ...pe('#r-ctx .sb-strip'), ...pe('#r-ctx .sb-lane'), ...pe('#r-ctx .sb-co'), ...pe('#r-ctx .sb-lens')],
     sheetHit: !!(hit && hit.closest('#r-ctx .sb-reveal')), barH: document.querySelector('#r-ctx .sb-bar').getBoundingClientRect().height,
     sheetVis: getComputedStyle(document.querySelector('#r-ctx .sb-sheet')).visibility, chip: !!document.querySelector('#r-ctx .sb-ro.chip'),
     fit: document.querySelectorAll('#r-ctx .sb-sl.fit').length, data: { ...document.querySelector('#r-ctx .sb-top').dataset },
     ro: document.querySelector('#r-ctx .sb-ro').textContent };
   });
   assert.ok(inert.pe.length >= 6 && inert.pe.every(v => v === 'none'), `${width}: reveal not inert ${JSON.stringify(inert)}`);
   assert.equal(inert.sheetHit, false, `${width}: sheet is hit-testable`);
   assert.equal(inert.barH, 30, `${width}: open bar height ${inert.barH}`);
   assert.equal(inert.sheetVis, 'visible');
   assert.equal(inert.chip, false, `${width}: chip at moderate fill ${JSON.stringify(inert)}`);
   assert.ok(inert.fit > 0, `${width}: no inline label fits`);
   const callouts = assertLanes(await page.evaluate(lanes), `${width}`);
   assert.ok(callouts > 0, `${width}: no callouts`);

   // Leaving the row for the sheet area closes it: hover binds only to the row.
   await tab.mouse.move(cx, rb.y - 50);
   await until(page, () => !document.getElementById('r-ctx').classList.contains('sb-open'));
  }

  // SSE swap while open: the persistent region keeps the open state and the
  // fresh children are laid out again without animating.
  await tab.setViewportSize({ width: 1280, height: 860 });
  let rb = await row.boundingBox();
  await tab.mouse.move(rb.x + rb.width / 2, rb.y + 16);
  await until(page, () => document.getElementById('r-ctx').classList.contains('sb-open'));
  await page.waitForTimeout(600);
  const swap = await page.evaluate(html => {
   const region = document.getElementById('r-ctx');
   region.innerHTML = html;
   // The swap observer runs at the next microtask checkpoint.
   return Promise.resolve().then(() => ({ instant: region.classList.contains('sb-instant') }));
  }, pristine);
  await until(page, () => document.querySelectorAll('#r-ctx .sb-lane .sb-co').length > 0 && document.querySelectorAll('#r-ctx .sb-sl.fit').length > 0);
  await until(page, () => !document.getElementById('r-ctx').classList.contains('sb-instant'));
  const swapped = await page.evaluate(() => ({ open: document.getElementById('r-ctx').classList.contains('sb-open'),
   bar: document.querySelector('#r-ctx .sb-bar').getBoundingClientRect().height, ro: document.querySelector('#r-ctx .sb-ro').textContent }));
  assert.equal(swapped.open, true, 'swap closed the bar');
  assert.equal(swapped.bar, 30, 'swap lost the open geometry');
  assert.ok(swapped.ro.length > 0, 'swap lost the readout');
  assertLanes(await page.evaluate(lanes), 'after swap');
  assert.equal(swap.instant, true, 'swap re-render animated');

  // Click spine: full-mode row click carries the reply id.
  await page.evaluate(armSpine);
  await tab.mouse.click(rb.x + rb.width / 2, rb.y + 16);
  let got = await page.evaluate(() => window.__usage);
  assert.deepEqual(got, [{ replyId: 'livesession' }], 'row click dispatch ' + JSON.stringify(got));
  // The dispatch opens the session usage modal, which takes focus; Escape
  // closes it so the meter is reachable again.
  const dismissModal = async () => {
   await until(page, () => !!document.querySelector('.ssu-back.open'));
   await tab.keyboard.press('Escape');
   await until(page, () => !document.querySelector('.ssu-back.open'));
  };
  await dismissModal();
  // Enter and Space on the focused meter.
  await page.evaluate(armSpine);
  await page.locator('#r-ctx .sb-ctx').focus();
  await tab.keyboard.press('Enter');
  await dismissModal();
  await page.locator('#r-ctx .sb-ctx').focus();
  await tab.keyboard.press(' ');
  await dismissModal();
  got = await page.evaluate(() => window.__usage);
  assert.deepEqual(got, [{ replyId: 'livesession' }, { replyId: 'livesession' }], 'keyboard dispatch ' + JSON.stringify(got));
  await page.evaluate(() => document.activeElement.blur());

  // Compact mode (the server-rendered compact page) keeps the ring, shows no
  // reveal, and its click still dispatches.
  {
   // The Companion messenger mounts the compact page in a same-origin iframe
   // (a top-level load serves the shell), so host it the same way.
   const host = await ctx.newPage();
   await host.route('**/qa-host', r => r.fulfill({ contentType: 'text/html', body: '<!doctype html><body style="margin:0"></body>' }));
   await host.goto(base + '/qa-host', { waitUntil: 'domcontentloaded' });
   await host.evaluate(src => {
    const f = document.createElement('iframe');
    f.id = 'cf';
    f.style.cssText = 'width:420px;height:640px;border:0';
    f.src = src;
    document.body.appendChild(f);
   }, '/s/livesession?frame=1&compact=1');
   const cp = await (await host.waitForSelector('#cf')).contentFrame();
   await cp.locator('#r-ctx .sb-ctx').waitFor({ state: 'attached' });
   await cp.waitForFunction(() => document.documentElement.getAttribute('data-compact') === '1' &&
    document.querySelector('#r-ctx .sb-ctx').getBoundingClientRect().width > 0);
   await cp.evaluate(armSpine);
   const ctxBox = await cp.locator('#r-ctx .sb-ctx').boundingBox();
   assert.ok(ctxBox && ctxBox.width > 0 && ctxBox.height > 0, 'compact ring hidden');
   await host.mouse.move(ctxBox.x + ctxBox.width / 2, ctxBox.y + ctxBox.height / 2);
   await cp.waitForTimeout(80);
   const compact = await cp.evaluate(() => ({ open: document.getElementById('r-ctx').classList.contains('sb-open'),
    reveal: getComputedStyle(document.querySelector('#r-ctx .sb-reveal')).display }));
   assert.deepEqual(compact, { open: false, reveal: 'none' }, 'compact reveal');
   await host.mouse.click(ctxBox.x + ctxBox.width / 2, ctxBox.y + ctxBox.height / 2);
   got = await cp.evaluate(() => window.__usage);
   assert.deepEqual(got, [{ replyId: 'livesession' }], 'compact click dispatch ' + JSON.stringify({ got, ctxBox }));
   await host.close();
  }

  // Reduced motion: no morph transition at all.
  await tab.emulateMedia({ reducedMotion: 'reduce' });
  rb = await row.boundingBox();
  await tab.mouse.move(rb.x + rb.width / 2, rb.y + 16);
  await until(page, () => document.getElementById('r-ctx').classList.contains('sb-open'));
  const motion = await page.evaluate(() => ['.sb-bar', '.sb-sheet', '.sb-pct', '.sb-lane'].map(s =>
   getComputedStyle(document.querySelector('#r-ctx ' + s)).transitionDuration.split(',').every(d => parseFloat(d) === 0)));
  assert.ok(motion.every(Boolean), 'reduced motion still animates ' + JSON.stringify(motion));
  await tab.mouse.move(2, 2);
  await tab.emulateMedia({ reducedMotion: 'no-preference' });

  // Scrubbed readout fit (review finding): with a gutter that holds the resting
  // "NN%" but no scrub variant, scrubbing a segment must switch to the in-fill
  // chip, never clip the readout, and keep labels and callouts apart.
  {
   await tab.setViewportSize({ width: 760, height: 860 });
   await tab.mouse.move(2, 2);
   await until(page, () => !document.getElementById('r-ctx').classList.contains('sb-open'));
   const gutter = await page.evaluate(() => {
    const row = document.querySelector('#r-ctx .sb-top');
    const W = document.querySelector('#r-ctx .sb-ctx').clientWidth;
    const fill = 54;
    // Gutter = soft marker - 8 - (fill end + 10); aim for about 40px (the real "NN%" is wider than 24px).
    const softFrac = (W * fill / 100 + 10 + 40 + 8) / W;
    row.dataset.fill = String(fill);
    row.dataset.track = '1000000';
    row.dataset.soft = String(Math.round(softFrac * 1000000));
    row.dataset.used = '540000';
    return { W, softFrac };
   });
   // A synthetic mouseover opens the bar without a pointer position, so the
   // resting readout is observable before any scrub.
   await page.evaluate(() => document.querySelector('#r-ctx .sb-top').dispatchEvent(new MouseEvent('mouseover', { bubbles: true })));
   await until(page, () => document.getElementById('r-ctx').classList.contains('sb-open'));
   await page.waitForTimeout(600);
   const rest = await page.evaluate(() => ({ ds: { ...document.querySelector('#r-ctx .sb-top').dataset }, ro: [document.querySelector('#r-ctx .sb-ro').style.left, document.querySelector('#r-ctx .sb-ro').style.width], chip: document.querySelector('#r-ctx .sb-ro').classList.contains('chip'), text: document.querySelector('#r-ctx .sb-ro').textContent }));
   assert.equal(rest.chip, false, `resting readout should fit the narrow gutter ${JSON.stringify({ rest, gutter })}`);
   const segBoxes = await page.evaluate(() => Array.from(document.querySelectorAll('#r-ctx .sb-segment')).map(e => { const r = e.getBoundingClientRect(); return { k: e.dataset.k, x: r.left + r.width / 2, y: r.top + r.height / 2, w: r.width }; }).filter(b => b.w > 1));
   let chips = 0;
   for (const b of segBoxes) {
    await tab.mouse.move(b.x, b.y);
    await page.waitForTimeout(250);
    const got = await page.evaluate(() => {
     const ro = document.querySelector('#r-ctx .sb-ro');
     const r = ro.getBoundingClientRect();
     const bar = document.querySelector('#r-ctx .sb-ctx').getBoundingClientRect();
     const labels = Array.from(document.querySelectorAll('#r-ctx .sb-sl.fit')).filter(sl => {
      const s = sl.getBoundingClientRect();
      return s.width > 0 && s.right > r.left && s.left < r.right;
     }).length;
     return { text: ro.textContent, chip: ro.classList.contains('chip'), clipped: ro.scrollWidth > ro.clientWidth + 0.5, inside: r.left >= bar.left - 0.5 && r.right <= bar.right + 0.5, labels };
    });
    assert.ok(got.text.length > 0, `${b.k}: empty scrub readout ${JSON.stringify(got)}`);
    assert.equal(got.clipped, false, `${b.k}: scrub readout clipped ${JSON.stringify(got)}`);
    assert.ok(got.inside, `${b.k}: scrub readout outside bar ${JSON.stringify(got)}`);
    assert.equal(got.labels, 0, `${b.k}: inline label under scrub readout ${JSON.stringify(got)}`);
    assertLanes(await page.evaluate(lanes), `scrub ${b.k}`);
    if (got.chip) chips++;
   }
   assert.ok(chips >= 1, 'no scrubbed segment fell back to the chip ' + JSON.stringify(gutter));
   // Leaving the row restores the resting plan.
   await tab.mouse.move(2, 2);
   await until(page, () => !document.getElementById('r-ctx').classList.contains('sb-open'));
   await page.evaluate(html => { document.getElementById('r-ctx').innerHTML = html; }, pristine);
   await tab.setViewportSize({ width: 1280, height: 860 });
  }

  // High fill: the readout cannot fit the gutter and becomes a chip inside the fill.
  // Host the framed page directly (the shell keeps the first session's frame).
  const high = await hostFrame(tab, '/s/boardsession?frame=1');
  const hrow = high.locator('#r-ctx .sb-top');
  for (const width of [1280, 760]) {
   await tab.setViewportSize({ width, height: 860 });
   await tab.mouse.move(2, 2);
   const hb = await hrow.boundingBox();
   await tab.mouse.move(hb.x + hb.width / 2, hb.y + 16);
   await until(high, () => document.getElementById('r-ctx').classList.contains('sb-open'));
   await high.waitForTimeout(600);
   const chip = await high.evaluate(() => {
    const ro = document.querySelector('#r-ctx .sb-ro');
    const fill = document.querySelector('#r-ctx .sb-bar .fill').getBoundingClientRect();
    const r = ro.getBoundingClientRect();
    const hidden = Array.from(document.querySelectorAll('#r-ctx .sb-sl.fit')).filter(sl => {
     const s = sl.getBoundingClientRect();
     return s.right > r.left && s.left < r.right;
    }).length;
    return { chip: ro.classList.contains('chip'), inFill: r.right <= fill.right + 0.5 && r.left >= fill.left, hidden, text: ro.textContent };
   });
   assert.equal(chip.chip, true, `${width}: high fill without chip ${JSON.stringify(chip)}`);
   assert.ok(chip.inFill, `${width}: chip outside fill ${JSON.stringify(chip)}`);
   assert.equal(chip.hidden, 0, `${width}: inline labels under chip ${JSON.stringify(chip)}`);
   assertLanes(await high.evaluate(lanes), `${width} high fill`);
  }
  await tab.mouse.move(2, 2);

  // Implementation captures: the framed page at full viewport width, so the
  // bar spans the same width as the mockup's.
  if (captureDir) {
   const cap = await ctx.newPage();
   const cf = await hostFrame(cap, '/s/livesession?frame=1');
   for (const width of [1280, 960, 760]) {
    await cap.setViewportSize({ width, height: 860 });
    await cap.mouse.move(2, 2);
    await until(cf, () => !document.getElementById('r-ctx').classList.contains('sb-open'));
    const b = await cf.locator('#r-ctx .sb-top').boundingBox();
    await cap.mouse.move(b.x + b.width / 2, b.y + 16);
    await until(cf, () => document.getElementById('r-ctx').classList.contains('sb-open'));
    await cap.waitForTimeout(800);
    assertLanes(await cf.evaluate(lanes), `${width} full width`);
    await cap.screenshot({ path: path.join(captureDir, `impl-${width}.png`),
     clip: { x: Math.max(0, b.x - 20), y: Math.max(0, b.y - 116), width: Math.min(width, b.width + 40), height: 32 + 116 + 46 } });
   }
   await cap.close();
  }

  // Mockup reference captures for the visual comparison.
  if (captureDir && process.env.WS_CTX_BAR_MOCKUP) {
   for (const width of [1280, 960, 760]) {
    const m = await ctx.newPage();
    await m.setViewportSize({ width, height: 860 });
    await m.goto('file://' + process.env.WS_CTX_BAR_MOCKUP);
    const hit = m.locator('#hit');
    await hit.waitFor();
    const b = await hit.boundingBox();
    await m.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await m.waitForTimeout(800);
    const bb = await hit.boundingBox();
    await m.screenshot({ path: path.join(captureDir, `mock-${width}.png`),
     clip: { x: Math.max(0, bb.x - 20), y: Math.max(0, bb.y - 116), width: Math.min(width, bb.width + 40), height: 32 + 116 + 46 } });
    await m.close();
   }
  }
  if (captureDir) console.log('captures:', fs.readdirSync(captureDir).join(' '));
  console.log('context bar morph PASS');
 } finally {
  await browser.close();
 }
})().catch(err => {
 console.error(err);
 process.exit(1);
});
