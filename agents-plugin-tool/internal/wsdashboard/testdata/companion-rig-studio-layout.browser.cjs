'use strict';
// Run by TestCompanionRigStudioLayoutBrowser: layout invariants of the clean-v2
// Studio across three viewports in Dark and Light. Optional shots dir (absolute)
// receives one PNG per viewport/theme plus the 960x720 popover and card states.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, vrm1, shots] = process.argv.slice(2);
const key = 'layout_probe';
const clip = { schema: 'ws-companion-clip/v2', key, dur: 2,
  steps: [['at', 0], ['blend', 'std:pose/idle-relaxed', { dur: 0.5 }], ['at', 1], ['blend', 'std:pose/idle-relaxed', { dur: 0.5 }]] };
const viewports = [[1440, 900], [1280, 800], [960, 720]];
const captions = ['Current Perspective', 'Front', 'Side', 'Top'];
const problems = [];
let phase = 'load';

// Every response status is checked. Chromium also reports net::ERR_ABORTED when a
// response that already arrived has its body dropped (an unread ok-checked body,
// an SSE stream), and the test's own reload cancels in-flight requests by design.
// Only those ERR_ABORTED cases are exempt; any other failure (a body that breaks
// after headers, e.g. ERR_CONTENT_LENGTH_MISMATCH or a reset) always counts.
function requestFailureCounts(errorText, answered, during) {
  if (errorText !== 'net::ERR_ABORTED') return true;
  return !answered && during !== 'reload';
}
assert.equal(requestFailureCounts('net::ERR_CONTENT_LENGTH_MISMATCH', true, 'load'), true, 'body failure after headers counts');
assert.equal(requestFailureCounts('net::ERR_CONNECTION_RESET', true, 'reload'), true, 'reset during reload counts');
assert.equal(requestFailureCounts('net::ERR_ABORTED', true, 'load'), false, 'dropped answered body is exempt');
assert.equal(requestFailureCounts('net::ERR_ABORTED', false, 'reload'), false, 'reload cancellation is exempt');
assert.equal(requestFailureCounts('net::ERR_ABORTED', false, 'load'), true, 'unanswered abort counts');
function observe(page) {
  const answered = new WeakSet();
  page.on('pageerror', e => problems.push('pageerror: ' + e.message + ' @' + phase));
  page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text() + ' @' + phase); });
  page.on('response', r => {
    answered.add(r.request());
    if (r.status() >= 400) problems.push('http ' + r.status() + ': ' + r.request().method() + ' ' + r.url() + ' @' + phase);
  });
  page.on('requestfailed', r => {
    if (requestFailureCounts(r.failure()?.errorText || '', answered.has(r), phase)) problems.push('requestfailed: ' + r.method() + ' ' + r.url() + ' ' + (r.failure()?.errorText || '') + ' @' + phase);
  });
}
async function ready(page) {
  // The spinner clears before the remembered clip finishes loading. The fixture
  // PUT must wait for that read so it cannot invalidate its revision in flight.
  await page.waitForFunction(id => window.WsRigStudio?.getState().packId === id &&
    window.WsRigStudio.getStageDebug()?.ready && document.querySelector('#vpLoading').hidden &&
    window.WsCompanion._rigStudio.getSelectedItem()?.v2Asset &&
    document.querySelector('#studioChat').getAttribute('src'), vrm1, { timeout: 60000 });
}
// A fresh load at the current size: the chat auto-collapse below 1100px applies only at load.
async function open(page) {
  const was = phase;
  phase = 'reload';
  await page.reload();
  phase = was + ' reloaded';
  await ready(page);
  await page.locator('[data-deck-key="' + key + '"]').click({ timeout: 30000 });
  await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem()?.v2Asset && document.querySelector('#w2Lanes .w2-dia[data-at]'));
}
// Rotation numbers fit "-180.000"; a longer probe proves the overflow measure is live.
async function rotationFits(page, label) {
  const bone = await page.evaluate(() => [...document.querySelectorAll('#studioAuthoringBone option')]
    .find(o => o.value && !o.disabled && (o.value === 'head' || !document.querySelector('#studioAuthoringBone option[value="head"]:not(:disabled)')))?.value);
  assert.ok(bone, label + ' an authorable bone');
  await page.locator('#studioAuthoringBone').selectOption(bone);
  await page.locator('#studioAuthoring-rotation-0').waitFor({ state: 'visible' });
  const fits = await page.evaluate(() => [...document.querySelectorAll('.rsa-authoring-axis input[type="number"]')].filter(i => i.offsetWidth)
    .map(input => { const old = input.value, out = [];
      for (const value of ['-180.000', '-180.000000000']) { input.value = value; out.push(input.scrollWidth <= input.clientWidth); }
      input.value = old; return out; }));
  assert.ok(fits.length >= 3, label + ' rotation inputs visible');
  for (const [short, long] of fits) { assert.equal(short, true, label + ' "-180.000" clipped'); assert.equal(long, false, label + ' overflow probe'); }
}
async function settle(page) {
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
}
async function shot(page, name) {
  if (!shots) return;
  await settle(page);
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, 'impl-' + name + '.png'), animations: 'disabled' });
}
async function theme(page, value) {
  if (await page.evaluate(() => document.documentElement.dataset.theme) !== value) await page.locator('#btnThemeToggle').click();
  await page.waitForFunction(v => document.documentElement.dataset.theme === v, value);
  // The embedded composer follows the dashboard theme, not the Studio toggle; mirror it for the card check.
  await page.evaluate(v => { document.querySelector('#studioChat').contentDocument.documentElement.dataset.theme = v; }, value);
}
// Bars are <=44px and every visible control sits inside the bar on one shared row.
async function bars(page, label) {
  const result = await page.evaluate(() => ['.rs-top', '#studioViewportToolbar', '#studioDrawer .rs-drawer-bar'].map(selector => {
    const bar = document.querySelector(selector), b = bar.getBoundingClientRect();
    const controls = [...bar.querySelectorAll('button, input, select, [role="tab"], .rs-tl-time')].map(node => {
      const r = node.getBoundingClientRect();
      let clipped = r.left < 0 || r.top < 0 || r.right > innerWidth || r.bottom > innerHeight;
      for (let parent = node.parentElement; parent; parent = parent.parentElement) {
        const style = getComputedStyle(parent), box = parent.getBoundingClientRect();
        if (/(hidden|clip|auto|scroll)/.test(style.overflowX) && (r.left < box.left - 1 || r.right > box.right + 1)) clipped = true;
        if (/(hidden|clip|auto|scroll)/.test(style.overflowY) && (r.top < box.top - 1 || r.bottom > box.bottom + 1)) clipped = true;
      }
      const inset = Math.min(6, r.width / 4, r.height / 4);
      const reachable = [[r.left + inset, r.top + inset], [r.right - inset, r.bottom - inset], [r.x + r.width / 2, r.y + r.height / 2]]
        .every(([x, y]) => node.contains(document.elementFromPoint(x, y)));
      return { clipped, reachable, id: node.id || node.className, x: r.x, y: r.y, w: r.width, h: r.height, shown: r.width > 0 && r.height > 0 && getComputedStyle(node).visibility !== 'hidden' };
    }).filter(c => c.shown);
    return { selector, x: b.x, y: b.y, w: b.width, h: b.height, controls };
  }));
  for (const bar of result) {
    const where = label + ' ' + bar.selector;
    assert.ok(bar.h > 0 && bar.h <= 44, where + ' height ' + bar.h);
    assert.ok(bar.controls.length > 0, where + ' has controls');
    for (const c of bar.controls) {
      assert.equal(c.clipped, false, where + ' clipped control ' + c.id);
      assert.equal(c.reachable, true, where + ' covered control ' + c.id);
      assert.ok(c.x >= bar.x - 1 && c.x + c.w <= bar.x + bar.w + 1 && c.y >= bar.y - 1 && c.y + c.h <= bar.y + bar.h + 1,
        where + ' control outside bar: ' + JSON.stringify({ c, bar: { x: bar.x, y: bar.y, w: bar.w, h: bar.h } }));
    }
    const top = Math.max(...bar.controls.map(c => c.y)), bottom = Math.min(...bar.controls.map(c => c.y + c.h));
    assert.ok(top < bottom, where + ' controls wrap to a second row: ' + JSON.stringify(bar.controls));
  }
  const compact = await page.evaluate(() => {
    const bar = document.querySelector('#studioViewportToolbar');
    if (bar.clientWidth > 440) return null;
    return [...bar.querySelectorAll('[data-xform-mode] kbd')].map(kbd => {
      const r = kbd.getBoundingClientRect(), style = getComputedStyle(kbd);
      return { text: kbd.textContent, visible: r.width > 0 && r.height > 0 && style.display !== 'none' && parseFloat(style.fontSize) > 0 };
    });
  });
  if (compact) assert.deepEqual(compact, [{ text: 'E', visible: true }, { text: 'W', visible: true }], label + ' compact transform labels readable');
}
// Real pointer clicks must land on every enabled control. Suppress application
// handlers during this probe so destructive buttons and transport do not mutate
// the fixture; the menu checks below exercise their normal application handlers.
async function clickBars(page, label) {
  const controls = page.locator('.rs-top button, #studioViewportToolbar button, #studioDrawer .rs-drawer-bar button');
  for (const control of await controls.all()) {
    if (!await control.isVisible() || !await control.isEnabled()) continue;
    await control.evaluate(node => {
      node.dataset.reachabilityClicks = '0';
      node._reachabilityProbe = event => {
        event.preventDefault(); event.stopImmediatePropagation();
        node.dataset.reachabilityClicks = String(Number(node.dataset.reachabilityClicks) + 1);
      };
      node.addEventListener('click', node._reachabilityProbe, true);
    });
    try {
      await control.click({ timeout: 5000 });
      assert.equal(await control.getAttribute('data-reachability-clicks'), '1', label + ' pointer click received');
    } finally {
      await control.evaluate(node => {
        node.removeEventListener('click', node._reachabilityProbe, true);
        delete node._reachabilityProbe;
        delete node.dataset.reachabilityClicks;
      });
    }
  }
}
async function popover(page, anchor, pop, label) {
  await page.locator(anchor).click();
  await page.locator(pop).waitFor({ state: 'visible' });
  await settle(page);
  const r = await page.locator(pop).evaluate(node => {
    const b = node.getBoundingClientRect();
    return { x: b.x, y: b.y, r: b.right, b: b.bottom, vw: innerWidth, vh: innerHeight, scroll: node.scrollHeight - node.clientHeight };
  });
  assert.ok(r.x >= 0 && r.y >= 0 && r.r <= r.vw && r.b <= r.vh, label + ' ' + pop + ' clipped: ' + JSON.stringify(r));
  return r;
}
async function closePopover(page, pop) {
  await page.keyboard.press('Escape');
  await page.locator(pop).waitFor({ state: 'hidden' });
}
async function inspectorClosed(page) {
  if (await page.locator('#btnInspectorToggle').getAttribute('aria-expanded') === 'true') await page.locator('#btnInspectorToggle').click();
  await page.waitForFunction(() => document.querySelector('#studioInspectorPane').hidden);
}
// Exercise the persistent banner through its unchanged API and real button handlers.
async function errorToast(page, label) {
  const before = await page.locator('#studioWork').evaluate(n => n.getBoundingClientRect().top);
  await page.evaluate(() => window.WsCompanion._rigStudio.showBanner(
    ('Invalid clip: ' + 'parse_error'.repeat(100) + '\n').repeat(30), { error: true, reload: true }));
  const geometry = await page.evaluate(() => {
    const rect = selector => {
      const r = document.querySelector(selector).getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, height: r.height };
    };
    const text = document.querySelector('#studioBannerText');
    return { work: rect('#studioWork'), banner: rect('#studioBanner'), vp: rect('.rs-viewport'),
      pip: rect('#pipView'), drawer: rect('#studioDrawer'), textHeight: text.clientHeight,
      scrollHeight: text.scrollHeight, scrollWidth: text.scrollWidth, textWidth: text.clientWidth };
  });
  const { banner, vp, pip, drawer } = geometry;
  assert.equal(geometry.work.top, before, label + ' error causes exactly 0px layout shift');
  assert.ok(banner.left >= vp.left && banner.left <= vp.left + 13, label + ' bottom-left anchor');
  assert.ok(banner.top >= vp.top && banner.bottom <= vp.bottom, label + ' inside viewport');
  assert.ok(banner.right <= pip.left, label + ' clear of PiP');
  assert.ok(banner.bottom <= drawer.top, label + ' clear of timeline');
  assert.ok(geometry.textHeight <= 140 && geometry.scrollHeight > geometry.textHeight, label + ' scrollable long error');
  assert.ok(geometry.scrollWidth <= geometry.textWidth, label + ' unbroken parse text wraps');
  await page.locator('#studioBannerDismiss').click();
  assert.equal(await page.locator('#studioBanner').isVisible(), false, label + ' dismiss works');
  await page.evaluate(() => window.WsCompanion._rigStudio.showBanner('Reload probe', { error: true, reload: true }));
  if (label === '960x720-light') await page.locator('#studioBannerReload').click();
  else {
    await page.locator('#studioBannerReload').click({ trial: true });
    await page.evaluate(() => window.WsCompanion._rigStudio.hideBanner());
  }
  await page.waitForFunction(() => document.querySelector('#studioBanner').hidden);
  await ready(page);
  assert.equal(await page.locator('#studioWork').evaluate(n => n.getBoundingClientRect().top), before, label + ' recovery causes 0px shift');
  await page.locator('[data-deck-key="' + key + '"]').click();
  await page.waitForFunction(() => document.querySelector('#w2Lanes .w2-dia[data-at]'));
}
async function card(page, value, label) {
  await page.waitForFunction(() => document.querySelector('#studioChat').contentDocument.querySelector('#cimgs .ichip.iquad'));
  const r = await page.evaluate(() => {
    const doc = document.querySelector('#studioChat').contentDocument, chip = doc.querySelector('#cimgs .ichip.iquad');
    const rect = node => { const b = node.getBoundingClientRect(); return { x: b.x, y: b.y, r: b.right, b: b.bottom, w: b.width, h: b.height }; };
    const tiles = [...chip.querySelectorAll('.iq')].map(tile => {
      const cap = tile.querySelector('.iq-cap'), range = doc.createRange(); range.selectNodeContents(cap);
      return { tile: rect(tile), image: rect(tile.querySelector('.iq-im')), cap: rect(cap), text: rect(range), label: cap.textContent,
        bg: getComputedStyle(tile).backgroundColor, color: getComputedStyle(cap).color };
    });
    return { chip: rect(chip), tiles, theme: doc.documentElement.dataset.theme, row: rect(doc.querySelector('#cimgs')) };
  });
  const where = label + ' card';
  assert.equal(r.theme, value, where);
  assert.deepEqual(r.tiles.map(t => t.label), captions, where + ' caption order');
  assert.ok(r.chip.w > 0 && r.chip.r <= r.row.r + 1, where + ' fits its row: ' + JSON.stringify(r.chip));
  r.tiles.forEach((t, i) => {
    assert.ok(t.image.w > 20 && t.image.h > 15, where + ' tile image ' + i);
    assert.ok(t.cap.y >= t.image.b - 0.5, where + ' caption below image ' + i);
    assert.ok(t.text.x >= t.tile.x - 0.5 && t.text.r <= t.tile.r + 0.5 && t.text.b <= t.tile.b + 0.5, where + ' caption inside tile ' + i + ': ' + JSON.stringify(t));
    const next = r.tiles[i + 1];
    if (next) assert.ok(t.tile.r <= next.tile.x + 0.5 && t.text.r <= next.text.x, where + ' captions overlap ' + i);
    assert.notEqual(t.bg, 'rgba(0, 0, 0, 0)', where + ' tonal tile');
  });
  return r;
}

(async () => {
  const browser = await chromium.launch({ headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'] });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark' });
  const page = await context.newPage();
  observe(page);
  try {
    // Exercise the actual retry path before a valid pack has ever booted.
    await page.goto(base + '/companion/studio?pack=missing-regression-pack');
    await page.locator('#studioError').waitFor({ state: 'visible' });
    assert.equal(await page.locator('#studioWork').evaluate(n => n.hidden), true);
    const failCatalog = route => route.fulfill({ status: 503, body: 'catalog unavailable' });
    await page.route('**/api/companion/packs', failCatalog);
    await page.locator('#errPackList button').filter({ hasText: '(' + vrm1 + ')' }).click();
    await page.locator('#studioBanner').waitFor({ state: 'visible' });
    const failedBanner = await page.locator('#studioBanner').evaluate(n => {
      const r = n.getBoundingClientRect();
      return { width: r.width, height: r.height, display: getComputedStyle(n).display };
    });
    assert.ok(failedBanner.width > 0 && failedBanner.height > 0);
    assert.notEqual(failedBanner.display, 'none');
    assert.equal(await page.locator('#studioWork').evaluate(n => n.hidden), true);
    await page.unroute('**/api/companion/packs', failCatalog);
    const retryCatalog = page.waitForRequest(r => new URL(r.url()).pathname === '/api/companion/packs');
    await page.locator('#studioBannerReload').click();
    await retryCatalog;
    await ready(page);
    assert.equal(await page.locator('#studioBanner').isVisible(), false);
    assert.equal(await page.locator('#studioError').isVisible(), false);
    assert.equal(await page.locator('#studioWork').isVisible(), true);
    assert.equal(problems.filter(p => p.startsWith('http 503: GET ') && p.includes('/api/companion/packs')).length, 1);
    problems.splice(problems.findIndex(p => p.startsWith('http 503: GET ')), 1);
    // Chromium logs the deliberately refused request as a resource error.
    for (let i = problems.length - 1; i >= 0; i--) {
      if (problems[i].startsWith('console.error: Failed to load resource:') && problems[i].includes('503')) problems.splice(i, 1);
    }
    console.log('Error-screen catalog retry banner visible; Reload fetched catalog and recovered workspace');
    await page.evaluate(async ({ id, clip }) => {
      const { packs } = await (await fetch('/api/companion/packs')).json();
      const rev = packs.find(p => p.id === id).rev;
      const res = await fetch('/api/companion/packs/' + id + '/clips-v2/' + clip.key, { method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'If-Match': '"' + rev + '"' },
        body: JSON.stringify({ clip, entry: { key: clip.key, expose: true } }) });
      if (!res.ok) throw new Error(res.status + ' ' + await res.text());
    }, { id: vrm1, clip });
    await open(page);
    assert.equal(await page.locator('#btnPhase2Tools').count(), 0, 'retired Phase 2 tools button is absent');
    assert.equal(await page.locator('#track').isVisible(), false, 'multi-row is the default');
    assert.equal(await page.locator('#w2Lanes > .w2-lane').count(), 8);

    // Joint dots default OFF and toggle ON live through 보기 ▾.
    const dots = () => page.evaluate(() => ({ stage: window.WsCompanion._rigStudio.stage.isJointDotsVisible(),
      aria: document.querySelector('#btnJointDots').getAttribute('aria-checked') }));
    assert.deepEqual(await dots(), { stage: false, aria: 'false' }, 'joint dots default off');
    await page.locator('#btnViewMenu').click();
    await page.locator('#btnJointDots').click();
    assert.deepEqual(await dots(), { stage: true, aria: 'true' }, 'joint dots toggle on');
    await page.locator('#btnJointDots').click();
    await closePopover(page, '#popView');
    assert.deepEqual(await dots(), { stage: false, aria: 'false' }, 'joint dots toggle back off');

    // A single 4-View capture reaches the embedded composer as a captioned card.
    const childFrame = await (await page.locator('#studioChat').elementHandle()).contentFrame();
    await childFrame.locator('#ctext').waitFor({ state: 'attached', timeout: 30000 });
    await childFrame.evaluate(() => parent.postMessage({ wsCompanionCompact: 'agent-state',
      rid: location.pathname.split('/').pop(), status: 'idle', process: true, running: false, canControl: true }, location.origin));
    await page.waitForFunction(() => document.querySelector('#studioAgentStatus').dataset.state === 'idle' && !document.querySelector('#btnQuadCapture').disabled);
    const upload = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/studio/capture') && r.request().method() === 'POST');
    await page.locator('#btnQuadCapture').click();
    assert.equal((await upload).status(), 200);

    for (const [width, height] of viewports) {
      await page.setViewportSize({ width, height });
      if (width < 1100) {
        // Persisted explicit chatCollapsed:false from earlier wide-viewport interactions overrides the <1100px default.
        await open(page);
        assert.equal(await page.locator('#studioApp').evaluate(n => n.classList.contains('rsa-chat-collapsed')), false, width + ' retains persisted explicit chatCollapsed:false over responsive default');
        // Cold default with clean layout preference loads with the chat collapsed below 1100px.
        await page.evaluate(() => {
          localStorage.removeItem('ws.rig-studio.layout.v1');
          window.addEventListener('pagehide', () => localStorage.removeItem('ws.rig-studio.layout.v1'));
        });
        await open(page);
        assert.equal(await page.locator('#studioApp').evaluate(n => n.classList.contains('rsa-chat-collapsed')), true, width + ' loads with the chat collapsed');
      }
      for (const value of ['dark', 'light']) {
        const label = width + 'x' + height + '-' + value;
        phase = label;
        await theme(page, value);
        await inspectorClosed(page);
        // Restore chat even at 960px; retain a wide resized chat at 1280px.
        if (await page.locator('#studioChatToggle').getAttribute('aria-pressed') !== 'true') await page.locator('#studioChatToggle').click();
        await page.locator('#studioApp').evaluate((node, width) => node.style.setProperty('--chat-w', width === 1280 ? '480px' : '344px'), width);
        await settle(page);
        if (width === 1280) assert.equal(await page.locator('.rsa-chat-pane').evaluate(n => n.getBoundingClientRect().width), 480, label + ' resized chat width');
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
        assert.ok(overflow <= 0, label + ' horizontal overflow ' + overflow);
        await errorToast(page, label);
        await bars(page, label);
        const laneBounds = await page.locator('#w2Grid').evaluate(grid => {
          const box = grid.getBoundingClientRect(), rows = [...grid.querySelectorAll('.w2-lane')];
          return { height: box.height, bottom: box.bottom, last: rows.at(-1).getBoundingClientRect().bottom,
            drawer: document.querySelector('#studioDrawer').getBoundingClientRect().bottom };
        });
        assert.ok(laneBounds.height >= 150 && laneBounds.last <= laneBounds.bottom + 1 && laneBounds.bottom <= laneBounds.drawer,
          label + ' eight rows fill the existing drawer: ' + JSON.stringify(laneBounds));
        const drawer = () => page.locator('#studioDrawer').evaluate(n => { const b = n.getBoundingClientRect(); return { w: b.width, h: b.height }; });
        const before = await drawer();
        await page.locator('#w2Lanes .w2-dia[data-at]').first().click();
        assert.equal(await page.locator('#studioInspectorPane').evaluate(n => n.hidden), true, label + ' keyframe keeps Inspector closed');
        assert.equal(await page.locator('#btnInspectorToggle').getAttribute('aria-expanded'), 'false');
        await page.locator('#btnInspectorToggle').click();
        await page.waitForFunction(() => !document.querySelector('#studioInspectorPane').hidden &&
          document.querySelector('#btnInspectorToggle').getAttribute('aria-expanded') === 'true');
        await settle(page);
        assert.deepEqual(await drawer(), before, label + ' explicit toggle opens the Inspector without shrinking the drawer');
        await rotationFits(page, label);
        await shot(page, label);
        await bars(page, label + ' chat + inspector');
        await clickBars(page, label + ' chat + inspector');
        for (const [anchor, pop] of [['#btnViewMenu', '#popView'], ['#btnQuadCaptureMenu', '#studioCaptureMenu'],
          ['#btnSpeed', '#popSpeed'], ['#btnDrawerMore', '#popTimelineMore']]) {
          await popover(page, anchor, pop, label);
          if (width === 960 && pop !== '#studioCaptureMenu') await shot(page, label + '-' + pop.slice(1));
          await closePopover(page, pop);
        }
        if (width >= 1100) {
          await card(page, value, label);
          if (shots) await page.frameLocator('#studioChat').locator('#cimgs .ichip.iquad').screenshot({ path: path.join(shots, 'impl-card-' + label + '.png') });
        }
      }
    }
    assert.deepEqual(problems, [], 'console errors, page errors, or failed requests');
    console.log('Rig Studio layout invariants held across ' + viewports.length * 2 + ' viewport/theme states');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
