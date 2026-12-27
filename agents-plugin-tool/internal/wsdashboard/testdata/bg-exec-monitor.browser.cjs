'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, ctl, shotsDir, lanToken] = process.argv.slice(2);
if (!base || !ctl) throw new Error('usage: node bg-exec-monitor.browser.cjs <base> <ctl> [shotsDir]');

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function ctlGet(p) {
  const r = await fetch(ctl + p);
  if (!r.ok) throw new Error(`${p} -> ${r.status}`);
  return r.json();
}
async function ctlPost(p, body) {
  const r = await fetch(ctl + p, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
  if (!r.ok) throw new Error(`${p} -> ${r.status}`);
  return r.json();
}


async function chooseTheme(page, view, theme) {
  // Use the shipped preference: media colorScheme does not select the app theme.
  const openedRail = !await page.locator('#gear').isVisible();
  if (openedRail) await page.locator('#railbtn').click();
  await page.locator('#gear').click();
  await page.locator(`#gmenu [data-theme-set="${theme}"]`).click();
  await page.locator(`html[data-theme="${theme}"]`).waitFor();
  await view.locator(`html[data-theme="${theme}"]`).waitFor();
  await page.keyboard.press('Escape');
  if (openedRail) {
    await page.keyboard.press('Escape');
    await page.locator('html:not(.rail-open)').waitFor();
  }
  page.hudCaptureTheme = theme;
}

async function assertTheme(page, view, name) {
  const theme = page.hudCaptureTheme;
  assert.ok(theme === 'light' || theme === 'dark', 'capture theme was selected through the gear menu');
  const palette = theme === 'light' ? ['#f3f3f0', '#ffffff', '#1b1d21'] : ['#141518', '#1e2024', '#e7e7e4'];
  const sample = () => {
    const root = document.documentElement, css = getComputedStyle(root);
    const surfaces = {};
    for (const selector of ['#rail', '#composer', '.xchip', '.xpeek', '#bgpop', '.bgp-tail']) {
      const node = [...document.querySelectorAll(selector)].find(n => !n.closest('[hidden]') && n.getClientRects().length);
      if (node) {
        const style = getComputedStyle(node);
        surfaces[selector] = { background: style.backgroundColor, color: style.color };
      }
    }
    return {
      theme: root.getAttribute('data-theme'),
      palette: ['--wb-bg', '--wb-card', '--wb-fg'].map(key => css.getPropertyValue(key).trim().toLowerCase()),
      colorScheme: css.colorScheme,
      surfaces,
    };
  };
  const shell = await page.evaluate(sample), frame = await view.evaluate(sample);
  for (const [where, actual] of [['shell', shell], ['frame', frame]]) {
    assert.equal(actual.theme, theme, name + ' ' + where + ' data-theme');
    assert.deepEqual(actual.palette, palette, name + ' ' + where + ' computed palette');
    assert.equal(actual.colorScheme, theme, name + ' ' + where + ' computed color-scheme');
  }
  console.log('CAPTURE_THEME ' + JSON.stringify({ name, theme, shell, frame }));
}

async function openSessionFrame(context, url, errors) {
  const page = await context.newPage();
  page.on('response', r => { if (r.status() >= 400) console.error('HTTP', r.status(), r.url()); });
  page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
  page.on('console', (m) => {
    if (m.type() === 'error' && !/status of (404|503)/.test(m.text())) {
      errors.push('console: ' + m.text());
    }
  });
  await page.goto(url);
  let view = null;
  for (let i = 0; i < 100 && !view; i++) {
    view = page.frames().find((x) => x !== page.mainFrame() && x.url().includes('/s/livesession'));
    if (!view) await sleep(150);
  }
  assert.ok(view, 'expected session iframe for /s/livesession');
  await view.waitForSelector('#composer[data-cexec="1"]', { state: 'attached', timeout: 15000 });
  return { page, view };
}

async function main() {
  if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });
  const browser = await chromium.launch({
    headless: true,
    args: ['--host-resolver-rules=MAP dashboard-lan.test 127.0.0.1', '--no-proxy-server'],
  });
  try {
    const errors = [];
    const context = await browser.newContext({
      viewport: { width: 1280, height: 860 },
      locale: 'en-US',
      colorScheme: 'dark',
    });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);

    const lan = await browser.newContext();
    const lanURL = new URL(base);
    lanURL.hostname = 'dashboard-lan.test';
    await lan.addCookies([{ name: 'ws_dashboard_token', value: lanToken, url: lanURL.origin }]);
    const lanErrors = [];
    const { view: lanView } = await openSessionFrame(lan, lanURL.origin + '/s/livesession', lanErrors);
    const lanBadge = lanView.locator('#bgbadge:not([hidden])');
    await lanBadge.waitFor({ timeout: 10000 });
    assert.equal(await lanBadge.evaluate((el) => el.tagName), 'SPAN', 'LAN gets a non-interactive background count');
    assert.match(await lanBadge.locator('.blabel').textContent(), /3/);
    assert.equal(await lanBadge.getAttribute('aria-haspopup'), null);
    await lanBadge.click();
    assert.equal(await lanView.locator('#bgpop').count(), 0);
    for (const [method, endpoint, status] of [
      ['GET', 'jobs', 404], ['GET', 'exec_l2_run/output', 404], ['POST', 'exec_l2_run/stop', 403],
    ]) {
      const actual = await lanView.evaluate(async ({ method, endpoint }) => {
        const response = await fetch('/s/livesession/exec/bg/' + endpoint, { method });
        return response.status;
      }, { method, endpoint });
      assert.equal(actual, status, `authenticated LAN ${method} ${endpoint}`);
    }
    await lan.close();
    assert.deepEqual(lanErrors.filter((err) => !err.includes('status of 403')), []);

    const { page, view } = await openSessionFrame(context, `${base}/s/livesession`, errors);
    await chooseTheme(page, view, 'dark');
    await view.waitForSelector('#bgbadge:not([hidden])', { timeout: 10000 });
    await view.waitForSelector('.xgroup .xchip', { timeout: 10000 });

    // 1. Verify #bgbadge displays agent exec count and user exec HUD stays separate.
    const badgeText = await view.locator('#bgbadge .blabel').textContent();
    assert.match(badgeText, /3/, `expected 3 background jobs on #bgbadge, got: ${badgeText}`);
    const badgeHasExec = await view.locator('#bgbadge').evaluate((el) => el.classList.contains('has-exec'));
    assert.equal(badgeHasExec, true, '#bgbadge should carry .has-exec');

    const userChip = view.locator('.xgroup .xchip[data-xid="exec_user_cmd"]');
    assert.equal(await userChip.count(), 1, 'expected user-origin chip in .xgroup');

    // 2. While the popover is closed: zero output-tail reads ever; list reads only
    //    follow SSE exec revisions (bounded, one per revision at most) and only when
    //    the Agent Tree HUD shows agents. This fixture has no HUD agents, so zero.
    await sleep(1200);
    const closedStats = await ctlGet('/stats');
    assert.equal(closedStats.counts.bgList || 0, 0, 'zero bg/jobs reads while closed without HUD agents');
    assert.equal(closedStats.counts.bgOutput || 0, 0, 'zero bg/output requests while closed');
    await ctlPost('/reset');
    await ctlPost('/syncsnap');
    await ctlPost('/syncsnap');
    await sleep(600);
    const bumped = await ctlGet('/stats');
    assert.ok((bumped.counts.bgList || 0) <= 2, `closed list reads must stay bounded by SSE revisions, got ${bumped.counts.bgList}`);
    assert.equal(bumped.counts.bgOutput || 0, 0, 'zero bg/output requests while closed after SSE revisions');
    await ctlPost('/reset');
    await sleep(1200);
    const idle = await ctlGet('/stats');
    assert.equal(idle.counts.bgList || 0, 0, 'zero periodic bg/jobs polling while closed and idle');

    // 3. Open C-variant popover by clicking #bgbadge.
    await view.locator('#bgbadge').click();
    await view.waitForSelector('#bgpop:not([hidden])', { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-row', { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-tail .bgp-line', { timeout: 5000 });

    const ariaExpanded = await view.locator('#bgbadge').getAttribute('aria-expanded');
    assert.equal(ariaExpanded, 'true', '#bgbadge aria-expanded should be true while open');

    // Verify split pill and 3-level hierarchy rows (excluding origin=user).
    const popText = await view.locator('#bgpop').textContent();
    assert.match(popText, /Self 1 · Desc 2/, `expected split pill "Self 1 · Desc 2" in header, got: ${popText}`);
    assert.ok(!popText.includes('npm run dev'), 'origin=user job must never appear in #bgpop');

    const rows = view.locator('#bgpop .bgp-row');
    assert.equal(await rows.count(), 4, 'expected 3 running + 1 finished agent jobs');

    const subs = await view.locator('#bgpop .bgp-sub').allTextContents();
    assert.ok(subs.some((t) => t.includes('L2') && t.includes('worker-alpha › verify-e2e')), `missing L2 breadcrumb: ${subs}`);
    assert.ok(subs.some((t) => t.includes('L1') && t.includes('worker-alpha')), `missing L1 breadcrumb: ${subs}`);
    assert.ok(subs.some((t) => t.includes('Self')), `missing Self breadcrumb: ${subs}`);

    // First row is newest running (L2 grandchild); verify stdout, stderr styling, and XSS escaping.
    const tailHTML = await view.locator('#bgpop .bgp-tail').innerHTML();
    assert.ok(!tailHTML.includes('<script>alert'), 'raw <script> must be escaped as text');
    const tailText = await view.locator('#bgpop .bgp-tail').textContent();
    assert.ok(tailText.includes('<script>alert(1)</script>'), 'literal script text should render safely');
    assert.equal(await view.locator('#bgpop .bgp-tail .bgp-line.is-err').count(), 1, 'stderr line should have .is-err');

    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base });
    await view.locator('#bgpop .bgp-act').click();
    const clipboard = await page.evaluate(() => navigator.clipboard.readText());
    assert.equal(clipboard, 'checking viewport 1180x820 <script>alert(1)</script>\nstderr: retrying font metrics check\nok: 0 horizontal overflow detected\n');

    await view.waitForFunction(() => document.querySelector('#bgpop .bgp-act')?.textContent === 'Copied');
    await page.keyboard.press('Escape');
    await view.locator('#bgbadge').click();
    assert.equal(await view.locator('#bgpop .bgp-act').textContent(), 'Copy', 'reopening resets the Copy feedback');
    await view.locator('#bgpop .bgp-tail .bgp-line').first().waitFor();

    // Capture AFTER screenshot 1: dark desktop popover open with live tail + user HUD chip.
    if (shotsDir) {
      await assertTheme(page, view, 'after-dark-popover-open');
      await page.screenshot({ path: path.join(shotsDir, 'after-dark-popover-open.png') });
    }

    // 4. Incremental tail append while open.
    await ctlPost('/append', { ID: 'exec_l2_run', Stream: 'stdout', Text: 'tail-increment-ok\n' });
    await view.waitForFunction(
      () => (document.querySelector('#bgpop .bgp-tail')?.textContent || '').includes('tail-increment-ok'),
      null,
      { timeout: 6000 },
    );

    // Keep one line and one text node through repeated carriage-return progress writes.
    for (let i = 0; i < 6; i++) {
      const marker = `[progress-${i}]`;
      await ctlPost('/append', { ID: 'exec_l2_run', Stream: 'stdout', Text: '🟢'.repeat(3000) + '\r' + marker });
      await view.waitForFunction((mark) => document.querySelector('#bgpop .bgp-tail')?.textContent.endsWith(mark), marker);
      const retained = await view.locator('#bgpop .bgp-tail').evaluate((el) => ({
        bytes: new TextEncoder().encode(el.textContent).length,
        textNodes: el.lastElementChild.childNodes.length,
        corrupt: el.textContent.includes('�'),
      }));
      assert.ok(retained.bytes <= 16384, `tail retained ${retained.bytes} UTF-8 bytes`);
      assert.equal(retained.textNodes, 1, 'append to the existing open-line text node');
      assert.equal(retained.corrupt, false, 'trimming must preserve UTF-8 character boundaries');
    }

    // 5. Switch selected row to L1 and verify tail switches cleanly.
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_l1_run"]').click();
    await view.waitForFunction(
      () => (document.querySelector('#bgpop .bgp-tail')?.textContent || '').includes('[vite] building'),
      null,
      { timeout: 5000 },
    );

    // 6. Narrow 480px viewport responsiveness check (zero horizontal overflow).
    await page.setViewportSize({ width: 480, height: 860 });
    await sleep(250);
    const narrowGeom = await view.evaluate(() => {
      const pop = document.getElementById('bgpop').getBoundingClientRect();
      return {
        left: pop.left,
        right: pop.right,
        width: pop.width,
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
      };
    });
    assert.ok(narrowGeom.left >= 0, `popover left clipped: ${JSON.stringify(narrowGeom)}`);
    assert.ok(narrowGeom.right <= narrowGeom.innerWidth + 0.5, `popover right overflow: ${JSON.stringify(narrowGeom)}`);
    assert.ok(narrowGeom.scrollWidth <= narrowGeom.innerWidth, `document horizontal overflow: ${JSON.stringify(narrowGeom)}`);

    if (shotsDir) {
      await assertTheme(page, view, 'after-dark-narrow-480');
      await page.screenshot({ path: path.join(shotsDir, 'after-dark-narrow-480.png') });
    }

    // 6b. 1600x900 docked-rail + narrow split conversation column:
    //     #bgpop must clear #rail on the left, stay within viewport on the right,
    //     reposition when rail width changes while open, and toggle shell data-fpopover.
    await page.setViewportSize({ width: 1600, height: 900 });
    await page.evaluate(() => {
      if (window.WsIdeShell) {
        window.WsIdeShell.setCollapsed(false);
        window.WsIdeShell.setWidth(280);
      }
    });
    await view.evaluate(() => {
      const grid = document.querySelector('.dgrid.live');
      if (grid) grid.setAttribute('data-layout', 'split');
      document.documentElement.setAttribute('data-convow', '');
      document.documentElement.style.setProperty('--convow', '320px');
    });
    await page.waitForFunction(() => {
      const rail = document.getElementById('rail');
      return !!rail && rail.getBoundingClientRect().width >= 200 && document.documentElement.hasAttribute('data-fpopover');
    }, null, { timeout: 5000 });
    await view.waitForFunction(() => {
      const pop = document.getElementById('bgpop');
      return !!pop && pop.getBoundingClientRect().left >= 280;
    }, null, { timeout: 5000 });
    const railRect = await page.locator('#rail').boundingBox();
    const dockedGeom = await view.evaluate(() => {
      const pop = document.getElementById('bgpop').getBoundingClientRect();
      return { left: pop.left, right: pop.right, width: pop.width, innerWidth: window.innerWidth };
    });
    assert.ok(railRect && railRect.width >= 200, `expected docked rail at 1600x900: ${JSON.stringify(railRect)}`);
    assert.ok(dockedGeom.left >= (railRect.x + railRect.width) - 0.5, `popover occluded by docked rail: pop=${JSON.stringify(dockedGeom)} rail=${JSON.stringify(railRect)}`);
    assert.ok(dockedGeom.right <= dockedGeom.innerWidth + 0.5, `popover right overflow at 1600x900: ${JSON.stringify(dockedGeom)}`);

    // Widening the docked rail while #bgpop is open must reposition #bgpop clear of the rail.
    await page.evaluate(() => { window.WsIdeShell?.setWidth?.(340); });
    await view.waitForFunction(() => {
      const pop = document.getElementById('bgpop');
      return !!pop && pop.getBoundingClientRect().left >= 340;
    }, null, { timeout: 5000 });
    const wideRailRect = await page.locator('#rail').boundingBox();
    const widePopRect = await view.evaluate(() => document.getElementById('bgpop').getBoundingClientRect().toJSON());
    assert.ok(widePopRect.left >= (wideRailRect.x + wideRailRect.width) - 0.5, `popover must reposition past widened rail: pop=${JSON.stringify(widePopRect)} rail=${JSON.stringify(wideRailRect)}`);

    // Closing #bgpop clears shell data-fpopover; reopening sets it again and preserves rail clearance.
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_l1_run"]').focus();
    await page.keyboard.press('Escape');
    await view.waitForFunction(() => document.getElementById('bgpop')?.hidden === true, null, { timeout: 3000 });
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-fpopover'), null, { timeout: 3000 });
    await view.locator('#bgbadge').click();
    await view.waitForSelector('#bgpop:not([hidden])', { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-row', { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-tail .bgp-line', { timeout: 5000 });
    await page.waitForFunction(() => document.documentElement.hasAttribute('data-fpopover'), null, { timeout: 3000 });
    const reopenPopRect = await view.evaluate(() => document.getElementById('bgpop').getBoundingClientRect().toJSON());
    assert.ok(reopenPopRect.left >= (wideRailRect.x + wideRailRect.width) - 0.5, `reopened popover occluded by rail: pop=${JSON.stringify(reopenPopRect)} rail=${JSON.stringify(wideRailRect)}`);

    // Restore default split/rail/viewport before light theme + hold-to-stop + readonly tests.
    await page.evaluate(() => { window.WsIdeShell?.setWidth?.(280); });
    await view.evaluate(() => {
      const grid = document.querySelector('.dgrid.live');
      if (grid) grid.removeAttribute('data-layout');
      document.documentElement.removeAttribute('data-convow');
      document.documentElement.style.removeProperty('--convow');
    });
    await page.setViewportSize({ width: 1280, height: 860 });
    await view.waitForFunction(() => window.innerWidth === 1280, null, { timeout: 3000 });
    await sleep(150);

    // 7. Light theme parity screenshot.
    // The shell menu can close a frame popover. Reopen through its real badge
    // and prove the selected job and tail survived before capture/Stop controls.
    const selectedBeforeTheme = await view.locator('#bgpop .bgp-row.is-selected').getAttribute('data-bg-id');
    assert.equal(selectedBeforeTheme, 'exec_l1_run');
    for (const theme of ['light', 'dark']) {
      await chooseTheme(page, view, theme);
      if (!await view.locator('#bgpop').isVisible()) await view.locator('#bgbadge').click();
      await view.locator('#bgpop:not([hidden]) .bgp-row.is-selected[data-bg-id="exec_l1_run"]').waitFor();
      await view.waitForFunction(() => document.querySelector('#bgpop .bgp-tail')?.textContent.includes('[vite] building'));
      assert.equal(await view.locator('#bgbadge').getAttribute('aria-expanded'), 'true');
      await assertTheme(page, view, 'after-' + theme + '-popover-open');
      assert.equal(await view.locator('#bgpop').evaluate(el => getComputedStyle(el).backgroundColor),
        theme === 'light' ? 'rgb(255, 255, 255)' : 'rgb(30, 32, 36)', 'actual popover surface');
      const tail = await view.locator('#bgpop .bgp-tail').evaluate(el => {
        const rect = el.getBoundingClientRect();
        const point = { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
        return { ...point, unobscured: el.contains(document.elementFromPoint(point.x, point.y)) };
      });
      assert.equal(tail.unobscured, true, 'tail unobscured in the live frame');
      const frameElement = await view.frameElement();
      assert.equal(await frameElement.evaluate((el, point) => {
        const rect = el.getBoundingClientRect();
        return document.elementFromPoint(rect.left + point.x, rect.top + point.y) === el;
      }, tail), true, 'shell menu/rail does not obscure the live tail');
      console.log('THEME_MONITOR ' + JSON.stringify({ theme, selected: selectedBeforeTheme, tail: '[vite] building', unobscured: true }));
      if (shotsDir && theme === 'light') {
        await page.screenshot({ path: path.join(shotsDir, 'after-light-popover-open.png') });
      }
    }

    // 8. Hold-to-stop via WsHoldConfirm (1.5s): short click does NOT stop; 1.75s hold DOES stop.
    const stopBtn = view.locator('#bgpop .bgp-stop');
    assert.equal(await stopBtn.count(), 1, 'hold-to-stop button must exist when can_control=true');
    await stopBtn.click();
    await sleep(250);
    const afterShort = await ctlGet('/stats');
    assert.equal(afterShort.counts.bgStop || 0, 0, 'short click must not stop job');

    const box = await stopBtn.boundingBox();
    assert.ok(box, 'stop button must have bounding box');
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await stopBtn.focus();
    await view.evaluate(() => {
      const pop = document.getElementById('bgpop');
      window.stopBeforePeer = pop.querySelector('.bgp-stop');
      window.rowsBeforePeer = [...pop.querySelectorAll('.bgp-row')];
      window.rowMutations = 0;
      new MutationObserver((records) => { window.rowMutations += records.length; })
        .observe(pop.querySelector('.bgp-list'), { childList: true, subtree: true });
    });
    await page.mouse.down();
    const peerList = page.waitForResponse((r) => r.url().endsWith('/exec/bg/jobs') && r.ok(), { timeout: 1250 });
    await ctlPost('/peer-job');
    await (await peerList).finished();
    await view.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(await view.evaluate(() => {
      const pop = document.getElementById('bgpop');
      return window.stopBeforePeer === pop.querySelector('.bgp-stop') &&
        window.stopBeforePeer === document.activeElement &&
        window.rowsBeforePeer.every((row, i) => row === pop.querySelectorAll('.bgp-row')[i]) &&
        window.rowMutations === 0;
    }), true, 'a peer tree revision must preserve the active Stop hold and leave its rows untouched');
    await sleep(1750);
    await page.mouse.up();

    await view.waitForFunction(
      () => !document.querySelector('#bgpop .bgp-stop'),
      null,
      { timeout: 5000 },
    );
    const afterHold = await ctlGet('/stats');
    assert.equal(afterHold.counts['bgStop:exec_l1_run'], 1, '1.5s hold must invoke POST /exec/bg/exec_l1_run/stop');
    await ctlPost('/syncsnap');

    // 9. Escape closes popover; with no HUD agents and no new SSE revision, zero
    //    /exec/bg/* requests happen after closing (no polling, no output tail).
    await view.locator('#bgpop').focus().catch(() => {});
    await page.keyboard.press('Escape');
    await view.waitForFunction(() => document.getElementById('bgpop')?.hidden === true, null, { timeout: 3000 });
    await ctlPost('/reset');
    await sleep(1500);
    const quietStats = await ctlGet('/stats');
    assert.equal(quietStats.counts.bgList || 0, 0, 'zero bg/jobs requests after close');
    assert.equal(quietStats.counts.bgOutput || 0, 0, 'zero bg/output requests after close');

    // 10. A list response that withdraws control removes the hold control.
    await context.route('**/exec/bg/jobs', async (route) => {
      const resp = await route.fetch();
      const body = await resp.json();
      body.can_control = false;
      await route.fulfill({ response: resp, body: JSON.stringify(body), contentType: 'application/json' });
    });
    await view.locator('#bgbadge').click();
    await view.waitForSelector('#bgpop:not([hidden])', { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-row', { timeout: 5000 });
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_l2_run"]').click();
    await view.waitForSelector('#bgpop .bgp-tail .bgp-line', { timeout: 5000 });
    assert.equal(await view.locator('#bgpop .bgp-stop').count(), 0, 'hold-to-stop must be completely hidden when can_control=false');
    const metaText = await view.locator('#bgpop .bgp-dock-meta').textContent();
    assert.match(metaText, /Read-only view/, `expected read-only pill in dock meta, got: ${metaText}`);

    if (shotsDir) {
      await assertTheme(page, view, 'after-dark-readonly');
      await page.screenshot({ path: path.join(shotsDir, 'after-dark-readonly.png') });
    }

    // 11. Cached-iframe shell hide (ws-page-visibility / shHidden=true while doc.hidden=false)
    //     pauses live-tail delivery and 1s elapsed ticker, then resumes cleanly on show.
    await ctlPost('/reset');
    await page.evaluate(() => {
      const f = [...document.querySelectorAll('iframe')].find((el) => (el.src || '').includes('/s/livesession'));
      if (!f || !f.contentWindow) throw new Error('missing session iframe element');
      f.contentWindow.postMessage({ wsShell: 'shown', shown: false }, location.origin);
    });
    await sleep(250);
    await ctlPost('/reset');
    const elBefore = await view.locator('#bgpop .bgp-row[data-bg-id="exec_l2_run"] .bgp-el').textContent();
    await sleep(1600);
    const hiddenStats = await ctlGet('/stats');
    assert.equal(hiddenStats.counts.bgOutput || 0, 0, 'zero bg/output reads while cached iframe is hidden (shHidden=true)');
    const elAfter = await view.locator('#bgpop .bgp-row[data-bg-id="exec_l2_run"] .bgp-el').textContent();
    assert.equal(elAfter, elBefore, '1s elapsed ticker must pause while cached iframe is hidden');

    // Resume shell visibility -> the tail reconnects and picks up appended tail output.
    await ctlPost('/append', { ID: 'exec_l2_run', Stream: 'stdout', Text: 'resumed-after-shell-show\n' });
    await page.evaluate(() => {
      const f = [...document.querySelectorAll('iframe')].find((el) => (el.src || '').includes('/s/livesession'));
      f.contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
    });
    await view.waitForFunction(
      () => (document.querySelector('#bgpop .bgp-tail')?.textContent || '').includes('resumed-after-shell-show'),
      null,
      { timeout: 5000 },
    );

    // Browser-hidden tabs keep the main revision stream open but defer the popup's job list.
    await view.evaluate(() => {
      const fetchList = window.fetch;
      window.listFetches = 0;
      window.listAborted = false;
      window.fetch = function (url, opts) {
        if (!String(url).endsWith('/exec/bg/jobs')) return fetchList.call(this, url, opts);
        if (++window.listFetches !== 1) return fetchList.call(this, url, opts);
        return new Promise((_, reject) => opts.signal.addEventListener('abort', () => {
          window.listAborted = true;
          reject(new DOMException('Aborted', 'AbortError'));
        }, { once: true }));
      };
    });
    await ctlPost('/syncsnap');
    await view.waitForFunction(() => window.listFetches === 1);
    // A frame defers to its top window's visibility, so a hidden tab hides
    // both documents and the top loses system focus.
    const topHidden = (hidden) => page.evaluate((hidden) => {
      if (hidden) {
        Object.defineProperty(document, 'hidden', { configurable: true, value: true });
        document.hasFocus = () => false;
      } else {
        delete document.hidden;
        delete document.hasFocus;
      }
    }, hidden);
    await topHidden(true);
    await view.evaluate(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal(await view.evaluate(() => window.listAborted), true, 'hiding the tab aborts its pending list request');
    await ctlPost('/syncsnap');
    await ctlPost('/syncsnap');
    await sleep(300);
    assert.equal(await view.evaluate(() => window.listFetches), 1, 'hidden browser tab does not fetch after job revisions');
    const showList = page.waitForResponse((r) => r.url().endsWith('/exec/bg/jobs') && r.ok());
    await topHidden(false);
    await view.evaluate(() => {
      delete document.hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await (await showList).finished();
    await sleep(300);
    assert.equal(await view.evaluate(() => window.listFetches), 2, 'showing the tab refreshes the latest revision once');

    // 12. Evicted output footer formats written & trimmed sizes cleanly with no duplicate "bytes" unit.
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_lead_run"]').click();
    await view.waitForFunction(
      () => (document.querySelector('#bgpop .bgp-foot-r')?.textContent || '').includes('trimmed'),
      null,
      { timeout: 5000 },
    );
    const footText = await view.locator('#bgpop .bgp-foot-r').textContent();
    assert.match(footText, /2\.0 KiB \(512 B trimmed\)/, `unexpected evicted footer format: ${footText}`);
    assert.ok(!/bytes/i.test(footText), `evicted footer must not duplicate "bytes" unit: ${footText}`);

    // 13. HTTP 404 on tail output stops reconnection (no retries) and refreshes job list.
    let out404Count = 0;
    await context.route('**/exec/bg/exec_l2_run/output*', async (route) => {
      out404Count++;
      await route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
    });
    await ctlPost('/reset');
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_l2_run"]').click();
    await sleep(1600);
    assert.equal(out404Count, 1, 'tail must stop immediately after HTTP 404 without retrying');
    const after404Stats = await ctlGet('/stats');
    assert.ok((after404Stats.counts.bgList || 0) >= 1, 'HTTP 404 on tail output should refresh job list');

    assert.deepEqual(errors, [], `unexpected browser errors: ${errors.join('; ')}`);
    console.log('bg-exec-monitor browser acceptance passed');
  } finally {
    await browser.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
