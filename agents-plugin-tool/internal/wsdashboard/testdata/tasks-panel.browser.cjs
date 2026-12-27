'use strict';

const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { install, read, advance, until, settle, quiet, remember, released } = require('./tasks-panel-probe.cjs');
const { intercept } = require('./tasks-panel-telemetry.cjs');

const { layouts, reference, painted } = require('./tasks-panel-captures.cjs');

const [base, remote, scenario] = process.argv.slice(2);
const card = '.gal-global-card[data-kind="tasks"]';
const picker = '[data-launch="dock-tasks-006c006f00630061006c"]';
const drawer = '#tasksdrawer.tasks-drawer[open]';
const rows = '.tasks-process-row';
const row = pid => rows + '[data-pid="' + pid + '"]';
const metric = key => '.tasks-metric[data-metric="' + key + '"]';
const state = (f, name) => f.locator('.tasks-status[data-state="' + name + '"]').waitFor();
const errors = [];

async function open(browser, origin = base, rid = 'livesession') {
  const context = await browser.newContext({
    viewport: { width: 2560, height: 960 }, reducedMotion: 'reduce', locale: 'en-US', colorScheme: 'dark',
  });
  applyDefaultTimeouts(context);
  await context.addInitScript(install);
  const source = await intercept(context, errors);
  await context.addCookies([{ url: origin, name: 'ws_dashboard_theme', value: 'dark' }]);
  const tab = await context.newPage();
  tab.on('pageerror', e => { console.error(e); errors.push(e.message); });
  tab.on('console', msg => {
    if (msg.type() === 'error' && /DockLifecycle|Global docking|Activity lease|Tasks panel/i.test(msg.text())) {
      errors.push(msg.text());
      console.error(msg.text());
    }
  });
  await tab.goto(origin + '/s/' + rid, { waitUntil: 'domcontentloaded' });
  return { context, source, tab, f: await session(tab) };
}

async function session(tab) {
  const host = await tab.locator('iframe.sframe.on').elementHandle();
  const f = await host.contentFrame();
  await host.dispose();
  await f.waitForFunction(() => window.WsCards?.bound() && WsCards.gallery() && !window.wsDashboardBooting);
  return f;
}

async function catalog(f) {
  return f.evaluate(async () => {
    const res = await fetch('/api/gallery/global-panels', { cache: 'no-store' });
    if (!res.ok) throw new Error('catalog ' + res.status);
    return (await res.json()).panels.filter(p => p.kind === 'tasks');
  });
}

async function launch(f) {
  console.log('launch from global picker');
  await f.locator('#bgal .gal-dot.empty').click();
  const plus = f.locator('#bgal .gal-plus[data-active]');
  await plus.locator('.gl-target-btn[data-target="global"]:enabled').press('Enter');
  await plus.locator(picker).press('Enter');
  await f.locator(card + ' .bc-acts > .tasks-controls').waitFor();
  const panels = await catalog(f);
  assert.equal(panels.length, 1);
  assert.deepEqual(panels[0].data, { host_id: 'local' });
  assert.ok(!panels[0].title);
  return panels[0].id;
}

async function poll(f, query, expected = 'live') {
  await until(f, 'armed pull', s => s.leases === 1 && s.timers === 1 && s.active === 0);
  const before = await read(f);
  const [delay] = before.due;
  assert.ok(delay >= 0 && delay <= 2000, JSON.stringify(before));
  if (delay) {
    await advance(f, delay - 1);
    assert.equal((await read(f)).starts.length, before.starts.length);
  }
  await advance(f, delay ? 1 : 0);
  if (expected) {
    await state(f, expected);
    await until(f, 'request settled', s => s.active === 0 && s.due.every(ms => ms <= 2000));
  }
  const s = await read(f);
  assert.equal(s.starts.length, before.starts.length + 1);
  assert.equal(s.starts.at(-1).query, query);
  assert.equal(s.overlap, 1);
  for (let i = 1; i < s.starts.length; i++) assert.ok(s.starts[i].at - s.starts[i - 1].at >= 2000);
}

async function transfer(f, floating) {
  await f.locator('.tasks-transfer').click();
  const host = floating ? drawer + ' .tasks-drawer-actions' : card + ' .bc-acts';
  await f.locator(host + ' > .tasks-controls').waitFor();
  await until(f, 'transferred lease', s => s.leases === 1);
  assert.equal(await f.locator('.tasks-host > .tasks-panel').count(), 1);
}

const { scroll, cycles } = require('./tasks-panel-measure.cjs');

const shellHidden = (f, hidden) => f.evaluate(hidden => {
  document.documentElement.toggleAttribute('data-animation-paused', hidden);
  document.dispatchEvent(new CustomEvent('ws-page-visibility'));
}, hidden);

async function tree(f, cdp) {
  console.log('process tree');
  assert.equal(await f.locator('.tasks-process-count').textContent(), '300');
  assert.match(await f.locator('.tasks-process-notice').textContent(), /·/);
  assert.match(await f.locator(row(-10843)).textContent(), /101/);
  assert.equal(await f.locator(row(2931)).locator('td').evaluateAll(cells =>
    cells.slice(2).filter(c => c.textContent === '—').length), 4);
  assert.equal(await f.locator(rows).last().getAttribute('data-pid'), '2931');
  assert.equal(await f.locator(rows).nth(1).getAttribute('data-pid'), '2801');
  await f.locator(row(2710) + ' .tasks-process-name').click();
  assert.match(await f.locator('.tasks-process-detail').textContent(), /935/);
  const search = f.locator('.tasks-process-search input');
  for (const value of ['typescript', '2803']) {
    await search.fill(value);
    assert.deepEqual(await f.locator(rows).evaluateAll(els => els.map(el => Number(el.dataset.pid))), [2710, 2801, 2802, 2803]);
  }
  await search.fill('');
  assert.equal(await f.locator(row(2803)).count(), 0);
  await f.locator('.tasks-process-expand').click();
  assert.equal(await f.locator(rows).count(), 200);
  const keys = await f.evaluateHandle(() => new Map([...document.querySelectorAll('.tasks-process-row')].map(el => [el.dataset.pid, el])));
  const rss = await f.locator(row(2710)).locator('td').nth(3).textContent();
  await poll(f, '?history=1');
  assert.notEqual(await f.locator(row(2710)).locator('td').nth(3).textContent(), rss);
  await f.locator('th button[data-key="pid"]').click();
  assert.equal(await keys.evaluate(map => [...document.querySelectorAll('.tasks-process-row')].filter(el =>
    map.get(el.dataset.pid) === el).length), 200);
  await keys.dispose();
  assert.equal((await read(f)).rows, 200);
  await scroll(f, cdp);
}

async function charts(f) {
  console.log('metrics and interactions');
  assert.deepEqual(await f.locator('.tasks-metrics > .tasks-metric').evaluateAll(cards =>
    cards.map(c => c.dataset.metric)), ['cpu', 'ram', 'disk', 'network', 'gpu']);
  for (const key of ['ram', 'disk', 'network']) {
    console.log('select', key);
    await painted(f, () => f.locator(metric(key)).click());
    if (key === 'ram') await f.locator('.tasks-composition').waitFor();
    if (key === 'disk') await f.locator('.tasks-caveat').waitFor();
  }
  await f.locator(metric('gpu')).click();
  await f.locator('.tasks-notice').waitFor();
  assert.equal(await f.locator(metric('gpu')).getAttribute('data-status'), 'unsupported');
  await painted(f, () => f.locator(metric('cpu')).click());
  console.log('splitter');
  const split = f.locator('.tasks-split[role="separator"]');
  const box = await split.boundingBox();
  const mouse = f.page().mouse;
  await mouse.move(box.x + 40, box.y + box.height / 2);
  await mouse.down();
  await painted(f, async () => { await mouse.move(box.x + 40, box.y + box.height / 2 + 30); await mouse.up(); });
  assert.equal(await split.getAttribute('aria-valuenow'), '206');
  await painted(f, () => split.dblclick());
  assert.equal(await split.getAttribute('aria-valuenow'), '176');
  await painted(f, () => split.press('ArrowDown'));
  assert.equal(await split.getAttribute('aria-valuenow'), '190');
  await painted(f, () => f.locator('.tasks-projection label').nth(1).click());
  const chart = f.locator('.tasks-chart');
  const position = { x: 45, y: 31 };
  console.log('grid tooltip');
  await chart.hover({ position });
  await f.locator('.tasks-tip[data-pinned="false"]').waitFor();
  await chart.click({ position });
  await f.locator('.tasks-tip[data-pinned="true"]').waitFor();
  await mouse.move(100, 100);
  await f.locator('.tasks-pause').click();
  await state(f, 'paused');
  await quiet(f, 'paused interaction', true);
  const before = await read(f);
  assert.equal(before.timers, 0);
  await advance(f, 5000);
  assert.deepEqual(await read(f), before);
}

async function preservation(f, cdp) {
  console.log('state across hosts');
  const check = async floating => {
    await state(f, 'paused');
    await f.locator('.tasks-tip[data-pinned="true"]').waitFor();
    assert.equal(await f.locator('.tasks-projection input[value="grid"]').isChecked(), true);
    assert.equal(await f.locator('th[aria-sort="ascending"] button').getAttribute('data-key'), 'pid');
    assert.equal(await f.locator(rows).count(), 200);
    assert.equal(await f.locator('.tasks-process-detail').isVisible(), true);
    assert.equal(await f.locator('.tasks-split').isVisible(), true);
    if (!floating) await f.locator('.tasks-split[aria-valuenow="190"]').waitFor();
    const s = await read(f);
    assert.equal(s.timers + s.active, 0);
  };
  await check(false);
  await f.locator(metric('cpu')).click();
  await f.locator('.tasks-graph').waitFor({ state: 'hidden' });
  await transfer(f, true);
  await state(f, 'paused');
  assert.equal(await f.locator('.tasks-graph').isVisible(), false);
  await transfer(f, false);
  await state(f, 'paused');
  assert.equal(await f.locator('.tasks-graph').isVisible(), false);
  await painted(f, () => f.locator(metric('cpu')).click());
  await check(false);
  const starts = (await read(f)).starts;
  await cycles(f, cdp, transfer, hidden => shellHidden(f, hidden), check);
  assert.deepEqual((await read(f)).starts, starts);
  const panels = await catalog(f);
  assert.equal(panels.length, 1);
  assert.deepEqual(panels[0].data, { host_id: 'local' });
  await f.page().reload({ waitUntil: 'domcontentloaded' });
  const fresh = await session(f.page());
  await fresh.locator('#bgal .gal-dot.global').click();
  await poll(fresh, '?history=1');
  await fresh.locator('.tasks-split[aria-valuenow="176"]').waitFor();
  assert.equal(await fresh.locator('.tasks-projection input[value="iso"]').isChecked(), true);
  assert.equal(await fresh.locator('th[aria-sort="descending"] button').getAttribute('data-key'), 'cpu');
  assert.equal(await fresh.locator('.tasks-tip').isVisible(), false);
  assert.equal(await fresh.locator(row(2803)).count(), 0);
  assert.equal(await fresh.locator('.tasks-process-detail').isVisible(), false);
}

async function visibility(f, source) {
  await f.locator('.tasks-pause').click();
  await state(f, 'paused');
  await advance(f, 1000);
  await f.locator('.tasks-pause').click();
  assert.deepEqual((await read(f)).due, [1000]);
  await poll(f, '?history=1');
  const hidden = hidden => shellHidden(f, hidden);
  const collapsed = hidden => f.evaluate(value => { WsCards.gallery().hidden = value; }, hidden);
  const page = hidden => f.locator(hidden ? '#bgal .gal-dot.page' : '#bgal .gal-dot.global').first().click();
  for (const [label, toggle] of [['hidden shell', hidden], ['other page', page], ['collapsed gallery', collapsed]]) {
    await remember(f);
    source.next = 'hold';
    await poll(f, '?processes=0', null);
    await waitUntil('open snapshot', () => !!source.release);
    const before = await read(f);
    await advance(f, 4500);
    assert.deepEqual((await read(f)).starts, before.starts, 'no overlapping poll');
    await toggle(true);
    await quiet(f, label);
    assert.equal((await read(f)).aborted, before.aborted + 1);
    await source.release();
    delete source.release;
    await toggle(false);
    await poll(f, '?history=1');
    await f.waitForFunction(() => document.querySelector('.tasks-chart')?.width > 0);
  }

  await remember(f);
  await f.locator(card + ' .bc-close').click();
  await f.locator('.tasks-host').waitFor({ state: 'detached' });
  await quiet(f, 'unmounted global');
  assert.deepEqual(await catalog(f), []);
  await launch(f);
  await poll(f, '?history=1');
  await transfer(f, true);
  await poll(f, '?history=1');
  await remember(f);
  await f.page().keyboard.press('Escape');
  await f.locator('#tasksdrawer').waitFor({ state: 'detached' });
  await quiet(f, 'closed drawer');
  assert.deepEqual(await catalog(f), []);
}

async function failures(f, source) {
  console.log('retry and terminal responses');
  for (const code of [401, 403, 404]) {
    await launch(f);
    if (code === 403) await transfer(f, true);
    if (code === 401) {
      source.next = 'network';
      await poll(f, '?history=1', 'failed');
      source.next = 'limited';
      await poll(f, '?processes=0');
      for (const [key, status] of [['disk', 'unsupported'], ['network', 'warming'], ['ram', 'failed']]) {
        await f.locator(metric(key) + '[data-status="' + status + '"]').waitFor();
      }
      source.next = 503;
      await poll(f, '', 'stale');
      await poll(f, '?processes=0');
      await poll(f, '');
      await f.locator(row(2710)).waitFor();
    }
    // The dashboard reloads its shell on login_required. A no-content
    // navigation acknowledges the real reload and leaves the old document
    // available to check the handle until the gate replaces that document.
    let reloads = 0;
    const navigation = async route => {
      assert.ok(route.request().isNavigationRequest());
      reloads++;
      await route.fulfill({ status: 204 });
    };
    await f.page().route(base + '/s/livesession', navigation);
    source.next = code;
    const terminal = code === 404 ? 'unsupported' : 'denied';
    await poll(f, code === 401 ? '?processes=0' : '?history=1', terminal);
    if (code === 401) await waitUntil('login gate reload', () => reloads === 1);
    const before = (await read(f)).starts;
    for (const floating of [code !== 403, code === 403]) {
      await transfer(f, floating);
      await shellHidden(f, true);
      await until(f, 'terminal lease suspended', s => !s.leases);
      await shellHidden(f, false);
      await state(f, terminal);
      assert.equal(await f.locator('.tasks-pause').isDisabled(), true);
      await f.locator('.tasks-message').waitFor();
      await advance(f, 6000);
      const s = await read(f);
      assert.equal(s.timers, 0);
      assert.deepEqual(s.starts, before);
    }
    assert.equal(reloads, code === 401 ? 1 : 0);
    await f.page().unroute(base + '/s/livesession', navigation);
    await f.locator(code === 403 ? '.tasks-drawer-close' : card + ' .bc-close').click();
    await f.locator('.tasks-host').waitFor({ state: 'detached' });
    assert.deepEqual(await catalog(f), []);
  }
  await launch(f);
  await poll(f, '?history=1');
}

async function restricted(browser) {
  for (const [origin, rid, reason] of [[remote, 'livesession', 'remote'], [base, 'histsession', 'history']]) {
    const { f, source, context } = await open(browser, origin, rid);
    await f.locator('#bgal .gal-dot.global').click();
    await f.locator(card + ' .gal-global-unavail[data-reason="' + reason + '"]').waitFor();
    assert.equal(await f.locator('.tasks-controls:visible,.tasks-panel:visible,#tasksdrawer:visible').count(), 0);
    await quiet(f, reason);
    await f.locator('#bgal .gal-dot.empty').click();
    await f.locator('#bgal .gal-plus[data-active]').waitFor();
    const global = f.locator('.gl-target-btn[data-target="global"]:enabled');
    if (await global.isVisible()) await global.press('Enter');
    assert.equal(await f.locator(picker + ':visible').count(), 0);
    assert.deepEqual(source.calls, []);
    assert.equal(source.modules, 0);
    await context.close();
  }
}

async function main(browser) {
  const { f, source, tab } = await open(browser);
  await f.evaluate(() => WsCards.open('scratchpad', { title: 'Notes', text: '' }).pin(true));
  assert.equal(await f.evaluate(() => WsCards.galleryWidth()), 540);
  assert.equal(source.modules, 0);
  assert.deepEqual(source.calls, []);
  await launch(f);
  assert.equal(source.modules, 1);
  await poll(f, '?history=1');
  await f.locator('.tasks-chart').waitFor();
  if (scenario === 'visibility') {
    await restricted(browser);
    await visibility(f, source);
    await failures(f, source);
    return;
  }
  assert.equal(scenario, 'render');
  await quiet(f, 'live between samples', true);
  assert.equal((await read(f)).draws, 1);
  for (const query of ['?processes=0', '', '?processes=0', '']) {
    const before = await read(f);
    await poll(f, query);
    await until(f, 'sample drawn', s => s.draws > before.draws);
    const after = await read(f);
    assert.equal(after.draws, before.draws + 1);
    assert.equal(after.sparks, before.sparks + 4);
    assert.equal(after.starts.at(-1).at - before.starts.at(-1).at, 2000);
  }
  assert.deepEqual(source.calls, ['?history=1', '?processes=0', '', '?processes=0', '']);
  const totals = await read(f);
  assert.equal(totals.draws, totals.starts.length);
  console.log('visible polling', JSON.stringify(totals));
  await layouts(f, transfer);
  const cdp = await tab.context().newCDPSession(tab);
  await tree(f, cdp);
  await charts(f);
  await preservation(f, cdp);
  await reference(browser);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await main(browser);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
