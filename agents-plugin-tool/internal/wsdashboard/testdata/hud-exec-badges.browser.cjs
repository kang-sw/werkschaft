'use strict';

// Agent Tree HUD background exec badge acceptance (TestHUDExecBadgesBrowser).
// usage: node hud-exec-badges.browser.cjs <base> <ctl> [shotsDir]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, ctl, shotsDir] = process.argv.slice(2);
if (!base || !ctl) throw new Error('usage: node hud-exec-badges.browser.cjs <base> <ctl> [shotsDir]');

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const badge = (id) => `#agcompact .hud-node.xk[data-id="${id}"]`;
const agentNode = (id) => `#agcompact .hud-node[data-id="${id}"]`;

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
const counts = async () => (await ctlGet('/stats')).counts;
const listResponse = (page) => page.waitForResponse((r) => r.url().endsWith('/exec/bg/jobs') && r.ok(), { timeout: 5000 });

async function openSessionFrame(context, url, errors) {
  const page = await context.newPage();
  page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
  page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
  page.on('console', (m) => {
    if (m.type() === 'error' && !/status of (404|503)/.test(m.text())) errors.push('console: ' + m.text() + ' ' + m.location().url);
  });
  await page.goto(url);
  let view = null;
  for (let i = 0; i < 100 && !view; i++) {
    view = page.frames().find((x) => x !== page.mainFrame() && x.url().includes('/s/livesession'));
    if (!view) await sleep(150);
  }
  assert.ok(view, 'expected session iframe for /s/livesession');
  await view.waitForSelector('#composer[data-cexec="1"]', { state: 'attached', timeout: 15000 });
  await view.waitForSelector('#agisland[data-mode="compact"]:not([hidden])', { timeout: 15000 }).catch((e) => {
    throw new Error(`${e.message}\nerrors so far: ${JSON.stringify(errors)}`);
  });
  return { page, view };
}

async function chooseTheme(tab, frame, theme) {
  const openedRail = !await tab.locator('#gear').isVisible();
  if (openedRail) await tab.locator('#railbtn').click();
  await tab.locator('#gear').click();
  await tab.locator(`#gmenu [data-theme-set="${theme}"]`).click();
  await tab.locator(`html[data-theme="${theme}"]`).waitFor();
  await frame.locator(`html[data-theme="${theme}"]`).waitFor();
  await tab.keyboard.press('Escape');
  if (openedRail) {
    await tab.keyboard.press('Escape');
    await tab.locator('html:not(.rail-open)').waitFor();
  }
}

function shellShown(page, shown) {
  return page.evaluate((shown) => {
    const f = [...document.querySelectorAll('iframe')].find((el) => (el.src || '').includes('/s/livesession'));
    if (!f || !f.contentWindow) throw new Error('missing session iframe element');
    f.contentWindow.postMessage({ wsShell: 'shown', shown }, location.origin);
  }, shown);
}

async function main() {
  if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });
  const browser = await chromium.launch({ headless: true, args: ['--no-proxy-server'] });
  try {
    const errors = [];
    const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, locale: 'en-US', colorScheme: 'dark' });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
    const { page, view } = await openSessionFrame(context, `${base}/s/livesession`, errors);

    // 1. Groups >= 1m render under their owners; the 5s job stays hidden.
    await view.waitForSelector(badge('x:childa1|locked'), { timeout: 10000 });
    await view.waitForSelector(badge('x:granda2|ssh'), { timeout: 10000 });
    assert.equal(await view.locator(badge('x:childa1|shell')).count(), 0, '< 1m shell job must not render a badge');
    assert.equal((await counts()).bgOutput || 0, 0, 'zero output-tail reads while #bgpop is closed');

    // 2. 24x24 Recessed Flat Cell parity with the agent node on the same row.
    const geo = await view.evaluate(({ a2, lock, ssh }) => {
      const box = (el) => { const r = el.getBoundingClientRect(); return { top: r.top, w: r.width, h: r.height }; };
      const agent = document.querySelector(a2), cell = document.querySelector(lock), cs = getComputedStyle(cell);
      const sshCell = document.querySelector(ssh);
      return {
        agent: box(agent), cell: box(cell), radius: cs.borderRadius, agentRadius: getComputedStyle(agent).borderRadius, shadow: cs.boxShadow,
        lockKids: agent.closest('.tree-kids') === cell.closest('.tree-kids'),
        sshUnderA2: !!sshCell && sshCell.closest('.tree-kids')?.parentElement === agent.closest('.tree-node'),
        glyph: box(cell.querySelector('.xk-glyph')),
      };
    }, { a2: agentNode('a2'), lock: badge('x:childa1|locked'), ssh: badge('x:granda2|ssh') });
    assert.deepEqual([geo.cell.w, geo.cell.h], [24, 24], `exec cell must be 24x24, got ${JSON.stringify(geo.cell)}`);
    assert.deepEqual([geo.agent.w, geo.agent.h], [24, 24], 'agent node stays 24x24');
    assert.ok(Math.abs(geo.agent.top - geo.cell.top) < 0.05, `row misalignment ${geo.agent.top} vs ${geo.cell.top}`);
    assert.equal(geo.radius, geo.agentRadius, 'exec cell keeps the agent node radius');
    assert.equal(geo.shadow, 'none', 'recessed cell has no shadow');
    assert.ok(geo.lockKids, 'a1 exec group sits beside a1 agent children in .tree-kids');
    assert.ok(geo.sshUnderA2, 'a2 (no agent children) gains .tree-kids for its exec group');
    assert.deepEqual([geo.glyph.w, geo.glyph.h], [14, 14], '14x14 glyph');

    // 3. Queued: dashed ring, static cursor.
    const q = await view.evaluate((sel) => {
      const el = document.querySelector(sel);
      return {
        dash: getComputedStyle(el.querySelector('.xk-qring rect')).strokeDasharray,
        anim: getComputedStyle(el.querySelector('.xk-cur')).animationName,
        state: el.getAttribute('data-state'),
      };
    }, badge('x:childa1|locked'));
    assert.equal(q.state, 'queued');
    assert.match(q.dash, /^2\.5(px)?,?\s+2\.5(px)?$/, `queued dashed ring, got ${q.dash}`);
    assert.equal(q.anim, 'none', 'queued cursor is static');

    // 4. Running: steps(1) binary Cursor Blink; reduced motion stops it.
    const blink = await view.evaluate(async (sel) => {
      const cur = document.querySelector(sel + ' .xk-cur'), cs = getComputedStyle(cur), seen = new Set();
      for (let i = 0; i < 30; i++) {
        seen.add(getComputedStyle(cur).opacity);
        await new Promise((r) => setTimeout(r, 45));
      }
      return { name: cs.animationName, timing: cs.animationTimingFunction, seen: [...seen].sort() };
    }, badge('x:granda2|ssh'));
    assert.equal(blink.name, 'xk-cursor-blink');
    assert.match(blink.timing, /^steps\(1(, end)?\)$/, `discrete steps(1) timing, got ${blink.timing}`);
    assert.deepEqual(blink.seen, ['0', '1'], `binary toggle only, got ${blink.seen}`);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    assert.equal(await view.locator(badge('x:granda2|ssh') + ' .xk-cur').evaluate((el) => getComputedStyle(el).animationName), 'none', 'reduced motion stops the blink');
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    assert.equal(await view.locator(badge('x:granda2|ssh') + ' .xk-cur').evaluate((el) => getComputedStyle(el).animationName), 'xk-cursor-blink');

    // 5. Threshold crossing without reload or poll: a 58.8s job appears at 1m on a client timer.
    await ctlPost('/reset');
    const crossRead = listResponse(page);
    await ctlPost('/add-job', { Owner: 'childa1', ID: 'exec_a1_cross', Command: 'go vet ./...', AgeMs: 58800 });
    await (await crossRead).finished();
    await view.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(await view.locator(badge('x:childa1|shell')).count(), 0, 'job just under 1m stays hidden');
    const readsBefore = (await counts()).bgList || 0;
    assert.ok(readsBefore >= 1 && readsBefore <= 1, `one list read per SSE revision, got ${readsBefore}`);
    await view.waitForSelector(badge('x:childa1|shell'), { timeout: 5000 });
    const afterCross = await counts();
    assert.equal(afterCross.bgList || 0, readsBefore, 'the crossing is a client timer, not a poll');
    assert.equal(afterCross.bgOutput || 0, 0, 'zero output-tail reads while closed');

    // 6. Lead-owned groups lead .hud-roots without re-inserting or re-phasing agents.
    await view.evaluate((sel) => {
      const n = document.querySelector(sel);
      window.__a1 = n;
      window.__a1Wrap = n.closest('.tree-node');
      window.__a1Phase = n.querySelector('.hud-ring')?.style.getPropertyValue('--ws-phase') || '';
    }, agentNode('a1'));
    await ctlPost('/add-job', { Owner: 'livesession', ID: 'exec_lead_old', Command: 'go build ./...', AgeMs: 120000 });
    await ctlPost('/add-job', { Owner: 'livesession', ID: 'exec_lead_new', Command: 'go test ./internal/... -run TestLong', AgeMs: 90000 });
    await view.waitForSelector(badge('x:livesession|shell') + ' .xk-n', { timeout: 5000 });
    const lead = await view.evaluate(({ leadSel, a1Sel }) => {
      const roots = document.querySelector('#agcompact .hud-roots'), cell = document.querySelector(leadSel), a1 = document.querySelector(a1Sel);
      const kids = [...roots.children];
      return {
        first: kids[0] && kids[0].contains(cell),
        a1After: kids.indexOf(a1.closest('.tree-node')) > 0,
        same: a1 === window.__a1 && a1.closest('.tree-node') === window.__a1Wrap,
        phase: (a1.querySelector('.hud-ring')?.style.getPropertyValue('--ws-phase') || '') === window.__a1Phase,
        count: cell.querySelector('.xk-n').textContent,
        aria: cell.getAttribute('aria-label'),
        dy: Math.abs(cell.getBoundingClientRect().top - a1.getBoundingClientRect().top),
      };
    }, { leadSel: badge('x:livesession|shell'), a1Sel: agentNode('a1') });
    assert.ok(lead.first, 'lead group is the leading sibling in .hud-roots');
    assert.ok(lead.a1After, 'agent root follows the lead group');
    assert.ok(lead.same, 'agent node is not re-inserted');
    assert.ok(lead.phase, 'agent ring phase is unchanged');
    assert.equal(lead.count, '×2');
    assert.match(lead.aria, /×2/);
    assert.ok(lead.dy < 0.05, `lead group row misalignment ${lead.dy}`);

    if (shotsDir) await view.locator('#agisland').screenshot({ path: path.join(shotsDir, 'hud-xk-dark.png') });

    // 7. Tooltip: the exec card, not the agent card, even right after an agent card.
    await view.locator(agentNode('a1')).hover();
    await view.waitForSelector('#hud-tooltip[data-card="agent"]:not([hidden]) .v-run', { timeout: 3000 });
    await view.locator(badge('x:livesession|shell')).hover();
    await view.waitForSelector('#hud-tooltip:not([hidden]) .tt-xcmds', { timeout: 3000 });
    const tip = await view.evaluate(() => {
      const tt = document.getElementById('hud-tooltip');
      return { rows: tt.querySelectorAll('.tt-xcmd').length, pill: tt.querySelector('.tt-pill').getAttribute('data-state'), text: tt.textContent,
        card: tt.getAttribute('data-card'), border: getComputedStyle(tt).borderTopWidth };
    });
    assert.equal(tip.card, null, 'the exec tooltip drops the agent card mark');
    assert.equal(tip.border, '1px', 'the exec tooltip keeps the classic card styling');
    assert.equal(tip.rows, 2);
    assert.equal(tip.pill, 'running');
    assert.match(tip.text, /TestLong/);
    if (shotsDir) await view.locator('#agisland').screenshot({ path: path.join(shotsDir, 'hud-xk-dark-tooltip.png') });
    await page.mouse.move(5, 5);

    // 8. xN click opens #bgpop, selects the newest running job, highlights both rows, scrolls them in.
    assert.equal((await counts()).bgOutput || 0, 0, 'zero output-tail reads before the click');
    await view.locator(badge('x:livesession|shell')).click();
    await view.waitForSelector('#bgpop:not([hidden])', { timeout: 5000 });
    await view.waitForFunction(() => document.querySelectorAll('#bgpop .bgp-row.is-group').length === 2, null, { timeout: 5000 });
    await view.waitForSelector('#bgpop .bgp-row.is-selected[data-bg-id="exec_lead_new"]', { timeout: 5000 });
    const scroll = await view.evaluate(() => {
      const list = document.querySelector('#bgpop .bgp-list'), row = list.querySelector('.bgp-row.is-group');
      const l = list.getBoundingClientRect(), r = row.getBoundingClientRect();
      return { top: list.scrollTop, inView: r.top >= l.top - 0.5 && r.bottom <= l.bottom + 0.5, ids: [...list.querySelectorAll('.bgp-row.is-group')].map((x) => x.getAttribute('data-bg-id')).sort() };
    });
    assert.deepEqual(scroll.ids, ['exec_lead_new', 'exec_lead_old']);
    assert.ok(scroll.top > 0, 'the list scrolled to the group');
    assert.ok(scroll.inView, 'first group row is in view');
    await view.locator('#bgpop .bgp-row[data-bg-id="exec_fill_00"]').click();
    await view.waitForFunction(() => document.querySelectorAll('#bgpop .bgp-row.is-group').length === 0, null, { timeout: 3000 });
    await view.locator('#bgpop').focus().catch(() => {});
    await page.keyboard.press('Escape');
    await view.waitForFunction(() => document.getElementById('bgpop')?.hidden === true, null, { timeout: 3000 });

    // 9. Closed popup: one list read per SSE revision, no output tail, no idle polling.
    await sleep(300);
    await ctlPost('/reset');
    const bumpRead = listResponse(page);
    await ctlPost('/bump');
    await (await bumpRead).finished();
    await sleep(400);
    const bumped = await counts();
    assert.equal(bumped.bgList || 0, 1, 'one closed-popup list read for one SSE revision');
    assert.equal(bumped.bgOutput || 0, 0, 'zero output-tail reads while closed');
    await ctlPost('/reset');
    await sleep(1500);
    assert.equal((await counts()).bgList || 0, 0, 'zero periodic list polling while idle');

    // 10. Hidden cached iframe: zero list reads on SSE revisions; one read on show.
    await shellShown(page, false);
    await sleep(250);
    await ctlPost('/reset');
    await ctlPost('/bump');
    await ctlPost('/bump');
    await sleep(900);
    assert.equal((await counts()).bgList || 0, 0, 'zero bg/jobs reads from a hidden cached session iframe');
    const showRead = listResponse(page);
    await shellShown(page, true);
    await (await showRead).finished();
    await sleep(300);
    assert.equal((await counts()).bgList || 0, 1, 'a hidden page reads the stale list once on show');

    // 10b. A failed closed-popup read keeps the badges stale without a retry
    //     loop after a second wake; a fresh wake retries and visibility resumes reads.
    let listRequests = 0;
    const countList = (req) => { if (req.url().endsWith('/exec/bg/jobs')) listRequests++; };
    page.on('request', countList);
    let releaseFailure, markPending;
    const pendingRead = new Promise((resolve) => { markPending = resolve; });
    const failureGate = new Promise((resolve) => { releaseFailure = resolve; });
    await context.route('**/exec/bg/jobs', async (route) => {
      markPending();
      await failureGate;
      await route.fulfill({ status: 503, body: 'unavailable' });
    });
    const failedRead = page.waitForResponse((r) => r.url().endsWith('/exec/bg/jobs') && r.status() === 503, { timeout: 5000 });
    await ctlPost('/finish', { ID: 'exec_a1_cross' });
    await pendingRead;
    await ctlPost('/bump');
    await sleep(400); // Deliver the second revision while the list is pending.
    assert.equal(listRequests, 1, 'pending list coalesces the second wake');
    releaseFailure();
    await (await failedRead).finished();
    const afterFail = listRequests;
    await ctlPost('/snap');
    await ctlPost('/snap');
    await sleep(900);
    assert.equal(listRequests, afterFail, 'HUD projections must not retry a failed list read');
    assert.equal(await view.locator(badge('x:childa1|shell')).count(), 1, 'the badge stays until a read succeeds');
    await context.unroute('**/exec/bg/jobs');
    const wakeRead = listResponse(page);
    await ctlPost('/bump');
    await (await wakeRead).finished();
    assert.equal(listRequests, afterFail + 1, 'a fresh wake retries the failed read once');
    await shellShown(page, false);
    await ctlPost('/bump');
    await sleep(200);
    const recoverRead = listResponse(page);
    await shellShown(page, true);
    await (await recoverRead).finished();
    await view.waitForSelector(badge('x:childa1|shell'), { state: 'detached', timeout: 3000 });
    page.off('request', countList);

    // 11. Light theme parity.
    const darkBg = await view.locator(badge('x:childa1|locked')).evaluate((el) => getComputedStyle(el).backgroundColor);
    await chooseTheme(page, view, 'light');
    const light = await view.evaluate(({ lock, a2 }) => {
      const r = (s) => document.querySelector(s).getBoundingClientRect();
      return { bg: getComputedStyle(document.querySelector(lock)).backgroundColor, w: r(lock).width, dy: Math.abs(r(lock).top - r(a2).top) };
    }, { lock: badge('x:childa1|locked'), a2: agentNode('a2') });
    assert.notEqual(light.bg, darkBg, 'light theme recess token applies');
    assert.equal(light.w, 24);
    assert.ok(light.dy < 0.05, `light row misalignment ${light.dy}`);
    if (shotsDir) await view.locator('#agisland').screenshot({ path: path.join(shotsDir, 'hud-xk-light.png') });

    assert.deepEqual(errors, [], 'zero console/page errors');
    console.log('hud exec badges browser acceptance: ok');
  } finally {
    await browser.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
