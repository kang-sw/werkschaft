'use strict';

const { feedback, hold, busy, desktop, phone } = require('./hold-gestures.cjs');
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource: asset } = require('./asset-source.cjs');
const PLAYWRIGHT_MODULE = process.env.WS_PLAYWRIGHT_MODULE;
const { chromium } = PLAYWRIGHT_MODULE ? require(PLAYWRIGHT_MODULE) : {};

function agentData(endedCount = 5, canControl = true) {
  const now = Date.now();
  const ended = Array.from({ length: endedCount }, (_, i) => ({
    replyId: 'ended-' + i, label: ['Implementation', 'Review correctness', 'Explore telemetry', 'Review tests', 'Review fit'][i % 5],
    role: ['implementer', 'reviewer', 'explorer'][i % 3], status: i === 2 ? 'failed' : 'done',
    model: 'GPT-6', activeMs: 186000 + i * 45000,
    lastTurn: i === 2 ? { error: 'Build failed: missing cached dependency' } : { summary: 'Verified the related agent layout and behavior.' },
  }));
  const active = {
    replyId: 'active-1', label: 'Overview gutter implementation', role: 'implementer',
    status: 'running', phase: 'tool', harness: 'codex', model: 'GPT-6', tier: 'large',
    tool: 'exec.run', activity: 'Running Chromium acceptance suite', contextPct: 65, compactions: 2,
    git: { worktree: 'gizmo-amuck-dial', branch: 'impl/overview', dirty: 3, ahead: 2 },
    rssBytes: 384 * 1024 * 1024, startedAtMs: now - 425000,
    usage: { input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: true },
    children: [{ replyId: 'child-1', label: 'Inspect browser geometry', role: 'explorer', status: 'running', phase: 'thinking', tool: 'read', startedAtMs: now - 58000 }],
  };
  const topics = {
    'topic-1': { active: [active], ended },
    'topic-2': { active: [{ ...active, replyId: 'active-2', label: 'Quick Inspector review', contextPct: 85, children: [], usage: { input: 900, output: 80, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0.03, priced: false } }], ended: ended.slice(0, 2).map((a, i) => ({ ...a, replyId: 'review-ended-' + i })) },
    'topic-3': { active: [], ended: ended.map((a, i) => ({ ...a, replyId: 'history-' + i })) },
    'topic-4': { active: [{ replyId: 'uncached', label: 'Uncached workspace', role: 'explorer', status: 'running', phase: 'thinking', git: { worktree: 'new-worktree' } }], ended: [] },
    'topic-5': { active: [{ ...active, replyId: 'normal', label: 'Documentation checks', contextPct: 64, children: [] }], ended: [] },
  };
  return { owner: 'overview-test', canControl, topics };
}

const titles = ['Overview related agents gutter', 'Unified Quick Inspector', 'Completed agent history', 'Uncached workspace telemetry', 'Documentation and accessibility', 'Session navigation', 'Board rendering', 'Theme tokens', 'Reduced motion', 'Keyboard focus', 'Release verification', 'Follow-up notes'];

function fixtureHTML({ columns, stageFill, theme, canControl }) {
  // Only shell geometry and fixture content are synthetic. All component styles,
  // tokens, sprites and both Overview implementations are the shipped assets.
  const css = asset('wswhiteboard', 'page.css') + asset('wsdashboard', 'dashboard.css');
  return `<!doctype html><html data-theme="${theme}" data-mode="live"${canControl ? ' data-can-control="1"' : ''}${stageFill ? ' data-stage-fill' : ''}><head><meta charset="utf-8"><style>${css}
html, body { margin:0; height:100%; overflow:hidden; }
.dbody { display:flex; height:100vh; width:100vw; }
#rail { position:relative; display:block; flex:0 0 180px; width:180px; padding:20px 12px; box-sizing:border-box; background:var(--wb-card); }
#grid.dgrid { display:grid; flex:1; min-width:0; height:100%; grid-template-columns:repeat(${columns},minmax(0,1fr)); gap:12px; padding:12px; box-sizing:border-box; }
.fixture-pane { overflow:hidden; padding:12px; background:var(--wb-muted); border-radius:12px; }
#bcol { grid-column:${columns}; min-width:0; width:auto; height:100%; overflow-y:auto; position:relative; }
#r-board { display:flex; flex-direction:column; gap:12px; }
#r-board > .topic { flex:none; min-height:190px; }
</style></head><body>${asset('wsdashboard', 'sprite.svg')}
<div class="dbody"><aside id="rail"><strong>Werkschaft</strong><p>Overview workspace</p><p>● Lead session</p><p>Related agents</p></aside>
<main id="grid" class="dgrid live" data-layout="grid">
${Array.from({ length: columns - 1 }, (_, i) => `<section class="fixture-pane"><h3>${i ? 'Conversation' : 'Sessions'}</h3><p>Overview gutter verification</p><p>Inspecting active and completed work across the board.</p></section>`).join('')}
<div id="bcol"><div id="r-board" class="r-board">${titles.map((title, i) => `<section class="topic" id="topic-${i + 1}" data-topic="topic-${i + 1}" data-state="${i === 2 ? 'closed' : i % 2 ? 'researching' : 'implementing'}">
<div class="tophead"><div class="tbar"><span class="tname">${title}</span><span class="chip policy"><span class="n">1</span></span></div><div class="trecap"><div class="rtext">Review live agents, session history and the next verification steps for ${title.toLowerCase()}.</div></div></div><div class="tbody"><p>Live board discussion and implementation notes.</p></div><div class="topic-stream"><div class="wb-history"><div class="history-live">${[0, 4, 5].includes(i) ? '<article class="wb-entry log"><div class="entry-line"><span class="entry-text">Recent context: confirm the Overview card remains aligned.</span></div></article><article class="wb-entry log"><div class="entry-line"><span class="entry-text">Recent context: keep the agent gutter compact.</span></div></article>' : ''}</div></div></div></section>`).join('')}</div></div>
</main></div></body></html>`;
}

async function frames(page, count = 2) {
  await page.evaluate(n => new Promise(resolve => {
    const step = () => --n <= 0 ? resolve() : requestAnimationFrame(step);
    requestAnimationFrame(step);
  }), count);
}

async function openHarness(browser, options = {}) {
  const opts = { width: 1920, height: 900, columns: 3, stageFill: false, theme: 'dark', canControl: true, payloadControl: true, endedCount: 5, ...options };
  const ctx = await browser.newContext({ viewport: { width: opts.width, height: opts.height }, deviceScaleFactor: opts.deviceScaleFactor || 1, colorScheme: opts.theme });
  const page = await ctx.newPage();
  require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  const payload = agentData(opts.endedCount, opts.payloadControl);
  await page.route('http://overview.test/**', route => {
    if (new URL(route.request().url()).pathname.endsWith('/board/overview-agents')) {
      return route.fulfill({ json: payload });
    }
    return route.fulfill({ contentType: 'text/html', body: fixtureHTML(opts) });
  });
  await page.goto('http://overview.test/s/overview-test');
  await page.addScriptTag({ content: asset('wsdashboard', 'hold-confirm.js') });
  await page.addScriptTag({ content: opts.moduleSource || asset('wsdashboard', 'generated/overview-agents-classic.mjs') });
  if (opts.phaseAssert) await page.evaluate(mode => { window.wsLayoutPhaseAssert = mode; }, opts.phaseAssert);
  await page.addScriptTag({ content: asset('wsdashboard', 'wb/layout-phase.js') });
  await page.addScriptTag({ content: asset('wsdashboard', 'overview.js') });
  await page.evaluate(() => {
    window.__calls = { open: [], jump: [], interrupt: [], close: [] };
    window.WsBoardAnchor = { free: () => false, bounded: () => false, select: n => window.__calls.jump.push(n.dataset.topic) };
    window.WsOverview.mount({
      rid: 'overview-test', board: document.getElementById('r-board'),
      place() {}, keep() {}, canControl: () => document.documentElement.getAttribute('data-can-control') === '1',
      openSession: id => window.__calls.open.push(id),
      interruptAgent: async id => { window.__calls.interrupt.push(id); await window.interruptGate; },
      closeAgent: (id, label, state, trigger) => window.__calls.close.push({ id, label, state, button: trigger.tagName }),
    });
    window.WsOverview.toggle();
  });
  await page.waitForSelector('[data-ov-agent-id="active-1"]');
  await frames(page);
  await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 0; });
  await frames(page);
  assert.deepEqual(errors, [], 'real module bootstrap has no page errors');
  return { ctx, page, errors };
}

const row = topic => `.d-ov-row:has(.d-ov-card[data-ov-topic="${topic}"])`;
const active = '[data-ov-agent-id="active-1"]';
async function openAgain(page) {
  await page.evaluate(() => { if (!window.WsOverview.active()) window.WsOverview.toggle(); });
  await page.waitForSelector(active);
  await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 0; });
  await frames(page);
}
async function assertActive(page) {
  assert.equal(await page.evaluate(() => window.WsOverview.active()), true);
  assert.deepEqual(await page.evaluate(() => window.__calls.jump), [], 'agent interaction never selects the topic');
}


async function refreshRegressions(browser, moduleSource) {
  const { ctx, page } = await openHarness(browser, { moduleSource, endedCount: 12 });
  try {
    await page.evaluate(() => {
      window.__fetches = [];
      window.fetch = (url, opts) => new Promise(resolve => window.__fetches.push({ resolve, signal: opts.signal }));
    });
    let count = 0;
    for (const selector of ['.d-ov-ribbon', '.d-ov-child-chip', '.d-ov-echip:not([hidden])']) {
      await page.locator(row('topic-1') + ' ' + selector).first().evaluate(n => { n.focus(); window.__focused = n; });
      await page.evaluate(() => window.WsOverview.notifyAgentsChanged());
      await page.waitForFunction(n => window.__fetches.length === n, ++count);
      await page.evaluate(() => { for (let i = 0; i < 5; i++) window.WsOverview.notifyAgentsChanged(); });
      assert.equal(await page.evaluate(() => window.__fetches.some(f => f.signal.aborted)), false);
      const payload = agentData(12);
      const a = payload.topics['topic-1'].active[0];
      a.activity = 'Changed ' + count; a.contextPct = 91; a.unreadMail = count;
      a.children[0].tool = 'child-' + count;
      payload.topics['topic-1'].ended[0].label = 'Ended ' + count;
      payload.topics['topic-1'].ended[0].activeMs += count * 60000;
      const release = payload => page.evaluate(payload => {
        const f = window.__fetches.find(f => !f.done); f.done = true;
        f.resolve(new Response(JSON.stringify(payload)));
      }, payload);
      await release(payload);
      await page.waitForFunction(text => document.querySelector('.d-ov-activity').textContent === text, a.activity);
      assert.equal(await page.evaluate(() => document.activeElement === window.__focused), true);
      assert.match(await page.locator('.d-ov-child-chip').first().textContent(), new RegExp(a.children[0].tool));
      assert.equal(await page.locator('.d-ov-echip').first().getAttribute('title'), 'Ended ' + count);
      await page.waitForFunction(n => window.__fetches.length === n, ++count);
      a.activity = 'Newer ' + count;
      await release(payload);
      await page.waitForFunction(text => document.querySelector('.d-ov-activity').textContent === text, a.activity);
      assert.equal(await page.evaluate(() => document.activeElement === window.__focused), true);
    }
    await page.locator(active).click();
    assert.equal(await page.locator('[data-ov-action="interrupt"], [data-ov-action="delete"]').count(), 2);
    await page.keyboard.press('Escape');
    for (const selector of ['.d-ov-echip:not([hidden])', '.d-ov-ended-summary', '.d-ov-echip-more']) {
      await page.locator(row('topic-1') + ' ' + selector).first().click();
      if (selector !== '.d-ov-echip:not([hidden])') await page.locator('.d-ov-pop-ended-row').first().click();
      assert.equal(await page.locator('[data-ov-action="interrupt"], [data-ov-action="delete"]').count(), 0);
      await page.keyboard.press('Escape');
    }
  } finally { await ctx.close(); }
}
if (require.main === module) test('Overview related agents: real Chromium V4-B acceptance', { skip: !PLAYWRIGHT_MODULE }, async t => {
  const browser = await chromium.launch({ headless: true });
  t.after(() => browser.close());
  async function harness(sub, opts) {
    const h = await openHarness(browser, opts);
    sub.after(async () => {
      await h.ctx.close();
      assert.deepEqual(h.errors, [], 'no browser runtime errors');
    });
    return h.page;
  }

  await t.test('refresh and focus regressions', () => refreshRegressions(browser));

  await t.test('2/3/4 columns with stage-fill on/off: bounded gutter, same-task scroll, click classification', async sub => {
    for (const columns of [2, 3, 4]) for (const stageFill of [false, true]) {
      const page = await harness(sub, { columns, stageFill, width: columns === 2 ? 1440 : columns === 3 ? 1920 : 2560 });
      const geometry = await page.evaluate(() => {
        const panel = document.querySelector('.d-ov-panel'), gutter = document.querySelector('.d-ov-gutter'), card = document.querySelector('.d-ov-card');
        return { mode: panel.dataset.ovGutter, width: parseFloat(panel.style.getPropertyValue('--ov-gutter')),
          left: gutter.getBoundingClientRect().left, right: gutter.getBoundingClientRect().right, cardLeft: card.getBoundingClientRect().left,
          railRight: document.getElementById('rail').getBoundingClientRect().right,
          stageFill: document.documentElement.hasAttribute('data-stage-fill') };
      });
      assert.equal(geometry.mode, 'side');
      assert.equal(geometry.stageFill, stageFill);
      assert.ok(geometry.width > 0 && geometry.width <= 790);
      if (columns >= 3) assert.equal(geometry.width, 790, 'wide gutters reach the cap');
      assert.ok(geometry.left >= geometry.railRight + 8);
      assert.ok(geometry.right <= geometry.cardLeft);
      // Read immediately in the same JS task as the scroll write, then sample
      // every animation frame: a follower synchronized by rAF would fail here.
      const samples = await page.evaluate(async () => {
        const scroll = document.querySelector('.d-ov-scroll');
        const gutter = document.querySelector('.d-ov-gutter'), card = document.querySelector('.d-ov-card');
        const gt = gutter.getBoundingClientRect().top, ct = card.getBoundingClientRect().top, before = scroll.scrollTop;
        scroll.scrollTop = before + 107;
        const read = () => ({ g: gutter.getBoundingClientRect().top - gt, c: card.getBoundingClientRect().top - ct, delta: before - scroll.scrollTop });
        const out = [read()];
        for (let i = 0; i < 3; i++) { await new Promise(requestAnimationFrame); out.push(read()); }
        return out;
      });
      for (const s of samples) { assert.equal(s.g, s.c, '0px gutter/card drift'); assert.equal(s.g, s.delta); assert.notEqual(s.delta, 0); }
      await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 0; });
      await page.locator(active).click();
      await assertActive(page);
      await page.keyboard.press('Escape');
      // Blank padding at the right of a gutter is outside every interactive shell.
      await page.locator(row('topic-1') + ' .d-ov-gutter').click({ position: { x: geometry.width - 3, y: 2 } });
      assert.equal(await page.evaluate(() => window.WsOverview.active()), false);
    }
  });

  await t.test('narrow/one-column and tabs fallback: footer pills inspect without navigation', async sub => {
    for (const opts of [{ width: 700, columns: 1 }, { width: 1920, columns: 3, tabs: true }]) {
      const page = await harness(sub, opts);
      if (opts.tabs) await page.evaluate(() => { document.getElementById('grid').dataset.layout = 'tabs'; window.WsOverview.syncPreview(); });
      await page.waitForSelector('.d-ov-panel[data-ov-gutter="inline"] .d-ov-card-agents');
      assert.equal(await page.locator('.d-ov-panel').evaluate(n => n.style.getPropertyValue('--ov-gutter')), '0px');
      assert.equal(await page.locator('.d-ov-gutter').first().isVisible(), false);
      assert.equal(await page.locator(row('topic-1') + ' .d-ov-card > .d-ov-card-agents').isVisible(), true);
      const before = await page.locator('#bcol').evaluate(n => n.scrollTop);
      await page.locator(active).click();
      assert.equal(await page.locator('.d-ov-pop-title').textContent(), 'Overview gutter implementation');
      await assertActive(page);
      assert.equal(await page.locator('#bcol').evaluate(n => n.scrollTop), before);
    }
  });

  await t.test('A1 telemetry, exact context thresholds, uncached omission and nested child details', async sub => {
    const page = await harness(sub);
    const ribbon = page.locator(active);
    assert.equal(await ribbon.getAttribute('data-tone'), 'tool');
    for (const [selector, text] of [['.d-ov-role', 'impl'], ['.d-ov-name', 'Overview gutter implementation'], ['.d-ov-model', 'large'], ['.d-ov-tool', 'exec.run'], ['.d-ov-activity', 'Chromium'], ['.d-ov-compactions', '2×'], ['.d-ov-git', '3 dirty'], ['.d-ov-rss', '384 MB'], ['.d-ov-state', 'Running tool']]) {
      assert.ok((await ribbon.locator(selector).textContent()).includes(text), selector);
    }
    assert.ok((await ribbon.locator('.d-ov-git').textContent()).includes('impl/overview'));
    assert.ok((await ribbon.locator('.d-ov-git').textContent()).includes('↑2'));
    assert.deepEqual(await ribbon.locator('.d-ov-ctx svg').evaluate(n => ({ w: n.getBoundingClientRect().width, h: n.getBoundingClientRect().height, circles: n.querySelectorAll('circle').length })), { w: 16, h: 16, circles: 2 });
    for (const [id, tone] of [['active-1', 'warm'], ['active-2', 'hot'], ['normal', 'normal']]) {
      assert.equal(await page.locator(`[data-ov-agent-id="${id}"] .d-ov-ctx-${tone}`).count(), 1);
    }
    const uncached = page.locator('[data-ov-agent-id="uncached"]');
    assert.equal(await uncached.locator('.d-ov-ctx, .d-ov-rss, .d-ov-compactions, .d-ov-queue').count(), 0);
    assert.equal(await uncached.locator('.d-ov-git').textContent(), 'new-worktree');
    assert.doesNotMatch(await uncached.textContent(), /NaN|undefined|spinner|0 dirty|↑0|0 MB/);
    const child = page.locator('.d-ov-gutter .d-ov-child-strip [data-ov-agent-id="child-1"]');
    const nesting = await child.evaluate(n => {
      const strip = n.parentElement, parent = strip.previousElementSibling;
      return { sameGroup: parent.matches('.d-ov-ribbon') && parent.parentElement === strip.parentElement,
        below: strip.getBoundingClientRect().top >= parent.getBoundingClientRect().bottom,
        indented: strip.getBoundingClientRect().left > parent.getBoundingClientRect().left };
    });
    assert.deepEqual(nesting, { sameGroup: true, below: true, indented: true });
    await child.click();
    assert.equal(await page.locator('.d-ov-pop-title').textContent(), 'Inspect browser geometry');
    await assertActive(page);
  });

  await t.test('V4-B card stretch: normal rows stay compact and tall gutters reveal board context', async sub => {
    const page = await harness(sub, { width: 1440, columns: 2, endedCount: 12 });
    const metrics = await page.evaluate(async () => {
      const nextFrames = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const measure = topic => {
        const card = [...document.querySelectorAll('.d-ov-card')].find(n => n.dataset.ovTopic === topic);
        const gutter = card.parentElement.querySelector('.d-ov-gutter');
        const slot = card.querySelector('.d-ov-context-slot');
        const r = n => n.getBoundingClientRect();
        const cr = r(card), gr = r(gutter);
        return { card: cr, gutter: gr, row: r(card.parentElement), context: [...card.querySelectorAll('.d-ov-context-item')].map(n => r(n)),
          slot: r(slot), slotHidden: slot.hidden, overflow: card.scrollHeight - card.clientHeight };
      };
      const withHistory = { zero: measure('topic-6'), one: measure('topic-5'), tall: measure('topic-1') };
      for (const topic of ['topic-5', 'topic-6']) {
        document.querySelector(`[data-topic="${topic}"] .wb-history`).textContent = '';
      }
      window.WsOverview.refresh({ focus: false });
      await nextFrames();
      const withoutHistory = { zero: measure('topic-6'), one: measure('topic-5') };

      // Remove the tall gutter after measuring it, while topic-1's rendered
      // history remains present. This models the gutter shrinking under a
      // stable board card and catches a visible divider/gap in the 0px slot.
      const tallGutter = document.querySelector('.d-ov-card[data-ov-topic="topic-1"]')
        .parentElement.querySelector('.d-ov-gutter');
      tallGutter.textContent = '';
      const transitioned = measure('topic-1');
      document.querySelector('[data-topic="topic-1"] .wb-history').textContent = '';
      window.WsOverview.refresh({ focus: false });
      await nextFrames();
      const noContextGutter = document.querySelector('.d-ov-card[data-ov-topic="topic-1"]')
        .parentElement.querySelector('.d-ov-gutter');
      noContextGutter.textContent = '';
      const noContext = measure('topic-1');
      return { withHistory, withoutHistory, transitioned, noContext };
    });
    for (const topic of ['zero', 'one']) {
      assert.ok(metrics.withHistory[topic].context.length >= 2, `${topic} compact card has rendered context`);
      assert.ok(Math.abs(metrics.withHistory[topic].row.height - metrics.withoutHistory[topic].row.height) <= 0.5,
        `${topic} row has 0px intrinsic inflation from a populated context slot`);
      assert.ok(Math.abs(metrics.withHistory[topic].card.height - metrics.withoutHistory[topic].card.height) <= 0.5,
        `${topic} card keeps its exact compact height with context`);
      assert.equal(metrics.withHistory[topic].slotHidden, false, `${topic} populated slot remains available to stretch`);
      assert.equal(metrics.withHistory[topic].overflow, 0, `${topic} compact card has no overflow`);
    }
    assert.ok(metrics.withHistory.tall.gutter.height > metrics.withHistory.zero.card.height + 20, 'multi-ribbon gutter is taller than a compact row');
    assert.ok(Math.abs(metrics.withHistory.tall.gutter.height - metrics.withHistory.tall.card.height) <= 0.5, 'card stretches to the tall gutter');
    assert.ok(metrics.withHistory.tall.context.length >= 2, 'stretched card contains recent rendered board context');
    assert.ok(metrics.withHistory.tall.context.some(n => n.top < metrics.withHistory.tall.card.bottom && n.bottom > metrics.withHistory.tall.card.top), 'context is revealed inside the card');
    assert.equal(metrics.withHistory.tall.overflow, 0, 'stretched card clips no content outside its own bounds');
    assert.ok(metrics.withHistory.tall.gutter.right <= metrics.withHistory.tall.card.left + 0.5, 'card left edge remains after the gutter');
    assert.equal(metrics.transitioned.context.length, metrics.withHistory.tall.context.length, 'gutter transition retains rendered context');
    assert.ok(metrics.transitioned.slot.height <= 0.5, 'collapsed context slot remains 0px after gutter shrink');
    assert.equal(metrics.transitioned.slotHidden, false, 'context slot stays populated during gutter shrink');
    assert.ok(Math.abs(metrics.transitioned.row.height - metrics.transitioned.card.height) <= 0.5, 'gutter shrink has no row/card gap inflation');
    assert.ok(Math.abs(metrics.transitioned.card.height - metrics.noContext.card.height) <= 0.5, 'gutter shrink has no visible divider inflation');
    assert.equal(metrics.transitioned.overflow, 0, 'gutter shrink keeps context clipped inside the card');
  });

  await t.test('V4-B fixed 28px strip: hover/focus expand with zero following-row jitter and exact +N overflow', async sub => {
    const page = await harness(sub, { width: 1440, columns: 2, endedCount: 12 });
    const strip = page.locator(row('topic-1') + ' .d-ov-ended-strip');
    const chip = strip.locator('.d-ov-echip:visible').first();
    const measure = () => page.evaluate(() => {
      const rows = [...document.querySelectorAll('.d-ov-row')];
      return { heights: [...document.querySelectorAll('.d-ov-ended-strip')].map(n => n.getBoundingClientRect().height),
        tops: rows.slice(1).map(n => n.getBoundingClientRect().top) };
    });
    const before = await measure();
    for (const h of before.heights) assert.ok(Math.abs(h - 28) <= 0.5, 'exact 28px before hover');
    const collapsed = await chip.locator('.d-ov-echip-expand').evaluate(n => n.getBoundingClientRect().width);
    assert.equal(collapsed, 0);
    for (const interaction of ['hover', 'focus']) {
      if (interaction === 'hover') await chip.hover();
      else { await page.mouse.move(0, 0); await chip.focus(); }
      await page.waitForFunction(() => {
        const n = document.querySelector('.d-ov-echip:not([hidden]) .d-ov-echip-expand');
        return n.getBoundingClientRect().width > 0 && Number(getComputedStyle(n).opacity) > 0;
      });
      const during = await measure();
      assert.deepEqual(during.tops, before.tops, '0px vertical jitter across all following rows');
      for (const h of during.heights) assert.ok(Math.abs(h - 28) <= 0.5, 'exact 28px during expansion');
    }
    const overflow = await strip.evaluate(n => {
      const pills = [...n.querySelectorAll('.d-ov-echip:not([hidden])')], more = n.querySelector('.d-ov-echip-more');
      return { visible: pills.length, hidden: n.querySelectorAll('.d-ov-echip[hidden]').length,
        more: more.textContent, moreHidden: more.hidden,
        centers: [...pills, more].map(p => p.getBoundingClientRect().top + p.getBoundingClientRect().height / 2),
        right: more.getBoundingClientRect().right, stripRight: n.getBoundingClientRect().right };
    });
    assert.ok(overflow.visible > 0 && overflow.hidden > 0);
    assert.equal(overflow.moreHidden, false);
    assert.equal(overflow.visible + overflow.hidden, 12);
    assert.equal(overflow.more, '+' + overflow.hidden);
    assert.ok(Math.max(...overflow.centers) - Math.min(...overflow.centers) <= 0.5, 'all pills remain in one row');
    assert.ok(overflow.right <= overflow.stripRight, 'overflow pill remains unclipped');
    assert.match(await strip.locator('.d-ov-ended-summary').textContent(), /12 ended · 1 failed/);
    await chip.click();
    await assertActive(page);
    assert.equal(await page.locator('.d-ov-agent-pop').count(), 1);
  });

  await t.test('interrupt requires a hold in both Overview layouts', async sub => {
    for (const size of [desktop, phone]) {
      const page = await harness(sub, { ...size, columns: size === desktop ? 2 : 1 });
      await page.locator(active).click();
      const selector = '[data-ov-action="interrupt"]';
      const check = async () => assert.deepEqual(await page.evaluate(() => window.__calls.interrupt), []);
      await feedback(page, selector, 'overview', { sizes: [size], check });
      await page.evaluate(() => {
        window.interruptGate = new Promise(resolve => { window.releaseInterrupt = resolve; });
      });
      await hold(page, selector, { key: size === desktop ? 'Enter' : undefined, ready: check });
      await busy(page, selector);
      assert.deepEqual(await page.evaluate(() => window.__calls.interrupt), ['active-1']);
      await page.evaluate(() => window.releaseInterrupt());
      await page.locator(selector + ':enabled').waitFor();
      await page.locator(selector).click();
      await page.locator('.d-hold-reject-badge').waitFor();
      await page.evaluate(() => window.WsOverview.toggle());
      assert.equal(await page.locator('.d-hold-reject-badge').count(), 0);
    }
  });

  await t.test('unified inspector: portal/clamping, ended list/back, navigation, Escape and mutation gates', async sub => {
    const page = await harness(sub, { endedCount: 12 });
    await page.locator(active).click();
    const portal = await page.locator('.d-ov-agent-pop').evaluate(n => {
      const r = n.getBoundingClientRect(), layer = document.querySelector('.d-ov-layer');
      return { body: n.parentElement === document.body, above: +getComputedStyle(n).zIndex > +getComputedStyle(layer).zIndex,
        clamped: r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight,
        unclipped: !n.closest('.d-ov-scroll'), hit: n.contains(document.elementFromPoint(r.left + 20, r.top + 20)) };
    });
    assert.deepEqual(portal, { body: true, above: true, clamped: true, unclipped: true, hit: true });
    await assertActive(page);
    assert.equal(await page.locator('[data-ov-action="open"]').getAttribute('href'), '/s/active-1');
    await hold(page, '[data-ov-action="interrupt"]', {
      ready: async () => assert.deepEqual(await page.evaluate(() => window.__calls.interrupt), []),
    });
    await page.waitForFunction(() => window.__calls.interrupt.length === 1);
    await page.locator('[data-ov-action="delete"]').click();
    assert.deepEqual(await page.evaluate(() => window.__calls.close), [{ id: 'active-1', label: 'Overview gutter implementation', state: 'tool', button: 'BUTTON' }]);
    assert.deepEqual(await page.evaluate(() => window.__calls.interrupt), ['active-1']);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('.d-ov-agent-pop').count(), 0);
    await assertActive(page);
    await page.keyboard.press('Escape');
    assert.equal(await page.evaluate(() => window.WsOverview.active()), false);
    for (const selector of ['.d-ov-ended-summary', '.d-ov-echip-more']) {
      await openAgain(page);
      await page.locator(row('topic-1') + ' ' + selector).click();
      assert.equal(await page.locator('.d-ov-pop-ended-row').count(), 12);
      await assertActive(page);
      await page.locator('.d-ov-pop-ended-row').nth(2).click();
      assert.equal(await page.locator('.d-ov-pop-title').textContent(), 'Explore telemetry');
      assert.ok((await page.locator('.d-ov-agent-pop').textContent()).includes('Build failed'));
      await page.locator('[data-ov-action="back"]').click();
      assert.equal(await page.locator('.d-ov-pop-ended-row').count(), 12);
      await page.keyboard.press('Escape');
    }
    await page.locator(active).click();
    await page.locator('[data-ov-action="open"]').click();
    assert.deepEqual(await page.evaluate(() => window.__calls.open), ['active-1']);
    assert.equal(await page.evaluate(() => window.WsOverview.active()), false);
    await openAgain(page);
    await page.locator(active).click();
    await page.locator('[data-ov-action="jump"]').click();
    assert.equal(await page.evaluate(() => window.WsOverview.active()), false);
    assert.deepEqual(await page.evaluate(() => window.__calls.jump), ['topic-1']);
    for (const opts of [{ canControl: false }, { payloadControl: false }]) {
      const readonly = await harness(sub, opts);
      await readonly.locator(active).click();
      assert.equal(await readonly.locator('[data-ov-action="interrupt"], [data-ov-action="delete"]').count(), 0);
      assert.deepEqual(await readonly.evaluate(() => [window.__calls.interrupt, window.__calls.close]), [[], []]);
    }
  });

  await t.test('inspector usage line: one clipped-free line under the context bar, partial and absent fallbacks', async sub => {
    const shots = process.env.OVERVIEW_USAGE_SHOTS;
    const page = await harness(sub);
    const usageFacts = () => page.locator('.d-ov-agent-pop').evaluate(pop => {
      const u = pop.querySelector('.d-ov-usage'), track = pop.querySelector('.d-ov-ctx-track');
      const r = u.getBoundingClientRect(), box = pop.getBoundingClientRect();
      return { text: u.textContent, title: u.title, wrap: getComputedStyle(u).whiteSpace, h: Math.round(r.height), fit: u.scrollWidth <= u.clientWidth + 1,
        inside: r.left >= box.left && r.right <= box.right && r.bottom <= box.bottom + 1, below: track ? r.top >= track.getBoundingClientRect().bottom - 1 : null,
        count: pop.querySelectorAll('.d-ov-usage').length };
    });
    await page.locator(active).click();
    const full = await usageFacts();
    assert.equal(full.text, '↑ 12.3K / ↓ 4.1K · Cache 71% · ~$0.42');
    assert.deepEqual([full.wrap, full.fit, full.inside, full.below, full.count, full.h <= 16], ['nowrap', true, true, true, 1, true], JSON.stringify(full));
    assert.match(full.title, /12,300/);
    if (shots) await page.locator('.d-ov-agent-pop').screenshot({ path: shots + '/overview-usage-priced.png' });
    await page.keyboard.press('Escape');
    await page.locator('[data-ov-agent-id="active-2"]').click();
    const part = await usageFacts();
    assert.equal(part.text, '↑ 900 / ↓ 80 · Cache 0% · ~$0.03+');
    assert.ok(part.fit && part.inside);
    if (shots) await page.locator('.d-ov-agent-pop').screenshot({ path: shots + '/overview-usage-partial.png' });
    await page.keyboard.press('Escape');
    await page.locator('[data-ov-agent-id="uncached"]').click();
    const absent = await usageFacts();
    assert.equal(absent.text, '↑ — / ↓ — · Cache — · —');
    assert.ok(absent.fit && absent.inside && absent.h === full.h);
    if (shots) await page.locator('.d-ov-agent-pop').screenshot({ path: shots + '/overview-usage-absent.png' });
  });

  await t.test('cold ended inspector selection requests ?selected= warm and updates to totals', async sub => {
    const page = await harness(sub);
    const seen = [];
    let warmed = false;
    await page.route('http://overview.test/s/overview-test/board/overview-agents*', route => {
      const url = new URL(route.request().url());
      seen.push(url.search);
      if (url.searchParams.get('selected') === 'ended-0') {
        warmed = true;
        return route.fulfill({ status: 304, body: '' });
      }
      const next = agentData();
      if (warmed) {
        next.topics['topic-1'].ended[0].usage = { input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: true };
      }
      return route.fulfill({ json: next });
    });
    await page.locator(row('topic-1') + ' .d-ov-echip:not([hidden])').first().click();
    await page.waitForFunction(() => document.querySelector('.d-ov-usage')?.textContent === '↑ 12.3K / ↓ 4.1K · Cache 71% · ~$0.42');
    assert.deepEqual(seen, ['?selected=ended-0', '']);
  });

  await t.test('reduced motion, global animation pause, and legible dark/light tonal surfaces', async sub => {
    const page = await harness(sub);
    const animation = () => page.locator(active + ' .d-ov-status-dot').evaluate(n => {
      const s = getComputedStyle(n, '::after'); return { name: s.animationName, state: s.animationPlayState };
    });
    assert.equal((await animation()).name, 'ws-step-rot', 'fixture really exercises a running animation');
    await page.emulateMedia({ reducedMotion: 'reduce' });
    assert.equal((await animation()).state, 'paused');
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.evaluate(() => document.documentElement.setAttribute('data-animation-paused', ''));
    assert.equal((await animation()).state, 'paused');
    await page.evaluate(() => document.documentElement.removeAttribute('data-animation-paused'));
    await page.locator(active).click();
    const themeColors = [];
    for (const theme of ['dark', 'light']) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      await page.evaluate(() => Promise.all(
        [...document.querySelectorAll('.d-ov-ribbon, .d-ov-ended-chips, .d-ov-agent-pop')]
          .flatMap(n => n.getAnimations()).map(a => a.finished.catch(() => {}))
      ));
      const surfaces = await page.evaluate(() => {
        // Canvas normalizes color(srgb)/color-mix values to pixel RGBA. Composite
        // translucent tonal fills over the real canvas before measuring contrast.
        const c = document.createElement('canvas'); c.width = c.height = 1;
        const ctx = c.getContext('2d');
        const rgba = value => { ctx.clearRect(0, 0, 1, 1); ctx.fillStyle = value; ctx.fillRect(0, 0, 1, 1); return [...ctx.getImageData(0, 0, 1, 1).data]; };
        const blend = (fg, bg) => fg.slice(0, 3).map((v, i) => v * fg[3] / 255 + bg[i] * (1 - fg[3] / 255));
        const luminance = rgb => rgb.map(v => { v /= 255; return v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }).reduce((s, v, i) => s + v * [.2126, .7152, .0722][i], 0);
        const root = rgba(getComputedStyle(document.documentElement).getPropertyValue('--wb-bg'));
        return ['.d-ov-ribbon', '.d-ov-ended-chips', '.d-ov-agent-pop'].map(selector => {
          const s = getComputedStyle(document.querySelector(selector)), bg = rgba(s.backgroundColor), fg = rgba(s.color);
          const a = luminance(blend(fg, blend(bg, root))), b = luminance(blend(bg, root));
          return { selector, alpha: bg[3], contrast: (Math.max(a, b) + .05) / (Math.min(a, b) + .05), bg: bg.slice(0, 3) };
        });
      });
      for (const s of surfaces) { assert.ok(s.alpha > 0, s.selector + ' nontransparent surface'); assert.ok(s.contrast >= 4.5, theme + ' ' + s.selector + ' contrast ' + s.contrast); }
      themeColors.push(surfaces.map(s => s.bg));
    }
    assert.notDeepEqual(themeColors[0], themeColors[1], 'both themes resolve distinct tonal surfaces');
  });

  await t.test('inline agent control focus survives default/keyed refresh and deliberate focus is not stolen', async sub => {
    const page = await harness(sub, { width: 700, columns: 1, endedCount: 5 });
    const inlineActive = '.d-ov-panel[data-ov-gutter="inline"] .d-ov-card-agents [data-ov-agent-id="active-1"]';
    const inlineSummary = row('topic-1') + ' .d-ov-card-agents .d-ov-ended-summary';
    await page.waitForSelector(inlineActive);
    await page.waitForSelector(inlineSummary);
    const refreshDone = async () => {
      await page.evaluate(() => { window.__refreshDone = 0; window.WsOverview.refresh({ after: () => { window.__refreshDone++; } }); });
      await page.waitForFunction(() => window.__refreshDone === 1);
    };
    await page.locator(inlineActive).evaluate(n => { n.focus(); window.__inlineFocus = n; });
    assert.equal(await page.evaluate(() => document.activeElement === window.__inlineFocus && window.__inlineFocus.closest('.d-ov-card-agents') !== null), true);
    await refreshDone();
    assert.equal(await page.evaluate(() => document.activeElement === window.__inlineFocus && window.__inlineFocus.isConnected), true,
      'default refresh keeps the actual inline agent button focused');
    await page.evaluate(() => {
      const board = document.getElementById('r-board');
      const first = board.querySelector('[data-topic="topic-1"]');
      const second = board.querySelector('[data-topic="topic-2"]');
      board.insertBefore(second, first);
    });
    await refreshDone();
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.d-ov-card')].map(n => n.dataset.ovTopic).slice(0, 2)),
      ['topic-2', 'topic-1'], 'pre-keyed refresh places topic-2 row before topic-1');
    await page.evaluate(() => {
      const board = document.getElementById('r-board');
      const first = board.querySelector('[data-topic="topic-1"]');
      const second = board.querySelector('[data-topic="topic-2"]');
      board.insertBefore(first, second);
      first.setAttribute('data-th', 'keyed-move');
      const recap = second.querySelector('.trecap .rtext');
      if (recap) recap.textContent = 'Keyed delta content refresh';
    });
    await refreshDone();
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.d-ov-card')].map(n => n.dataset.ovTopic).slice(0, 2)),
      ['topic-1', 'topic-2'], 'keyed move returns topic-1 ahead of topic-2');
    assert.equal(await page.evaluate(() => document.activeElement === window.__inlineFocus && window.__inlineFocus.isConnected &&
      window.__inlineFocus.closest('.d-ov-card[data-ov-topic="topic-1"]') !== null), true,
      'keyed refresh with detached/reinserted focused row keeps the surviving inline agent button focused');
    await page.locator(inlineSummary).evaluate(n => { n.focus(); window.__inlineFocus = n; });
    await refreshDone();
    assert.equal(await page.evaluate(() => document.activeElement === window.__inlineFocus && window.__inlineFocus.isConnected), true,
      'keyed refresh keeps the inline ended-summary button focused');
    await page.evaluate(() => {
      const outside = document.createElement('button');
      outside.id = 'outside-focus'; outside.type = 'button'; outside.textContent = 'outside';
      document.body.append(outside); outside.focus();
    });
    await refreshDone();
    assert.equal(await page.evaluate(() => document.activeElement === document.getElementById('outside-focus')), true,
      'refresh does not steal deliberate focus outside the list');
  });

  await t.test('ended-strip fitting uses scheduler phase order and stays idle on unchanged-window scroll', async sub => {
    const page = await harness(sub, { width: 1920, columns: 3, endedCount: 12, phaseAssert: 'record' });
    const stripSel = row('topic-1') + ' .d-ov-ended-strip';
    await page.waitForSelector(stripSel);
    await page.waitForFunction(sel => {
      const strip = document.querySelector(sel);
      if (!strip) return false;
      const hidden = strip.querySelectorAll('.d-ov-echip[hidden]').length;
      const visible = strip.querySelectorAll('.d-ov-echip:not([hidden])').length;
      const more = strip.querySelector('.d-ov-echip-more');
      return visible > 0 && hidden > 0 && !!more && !more.hidden;
    }, stripSel);
    await page.waitForFunction(() => {
      const p = window.wsLayoutScheduler.pending();
      return !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.flushing;
    });
    await page.evaluate(() => {
      window.__agentRuns = [];
      window.__gutterAriaMutations = 0;
      if (window.__gutterObserver) window.__gutterObserver.disconnect();
      window.__gutterObserver = new MutationObserver(records => {
        for (const r of records) if (r.type === 'attributes' && r.attributeName === 'aria-label' && r.target.classList?.contains('d-ov-gutter')) window.__gutterAriaMutations++;
      });
      window.__gutterObserver.observe(document.querySelector('.d-ov-list'), { subtree: true, attributes: true, attributeFilter: ['aria-label'] });
      const s = window.wsLayoutScheduler;
      const read = s.readPhase, write = s.writePhase;
      const wrap = (phase, fn, job) => {
        if (!job || job.owner !== 'overview-agents') return fn;
        return () => { const result = fn(); window.__agentRuns.push({ phase, key: job.key }); return result; };
      };
      s.readPhase = function (fn, job) { return read.call(s, wrap('read', fn, job), job); };
      s.writePhase = function (fn, job) { return write.call(s, wrap('write', fn, job), job); };
      s.violations.length = 0;
    });
    const scrolled = await page.evaluate(async () => {
      const sc = document.querySelector('.d-ov-scroll');
      const before = sc.scrollTop;
      await new Promise(resolve => {
        const onScroll = () => {
          window.wsLayoutScheduler.readPhase(() => {
            window.wsLayoutScheduler.writePhase(() => resolve(), { owner: 'test-scroll', key: 'barrier' });
          }, { owner: 'test-scroll', key: 'barrier-read' });
        };
        sc.addEventListener('scroll', onScroll, { once: true, passive: true });
        sc.scrollTop = before + 40;
      });
      return { before, after: sc.scrollTop };
    });
    assert.ok(scrolled.after > scrolled.before, 'overlay scroll moved within the unchanged window');
    await page.waitForFunction(() => {
      const p = window.wsLayoutScheduler.pending();
      return !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.flushing;
    });
    assert.deepEqual(await page.evaluate(() => window.__agentRuns), [], 'unchanged-window scroll performs no agent reconciliation or fitting work');
    assert.equal(await page.evaluate(() => {
      if (window.__gutterObserver) { window.__gutterObserver.disconnect(); window.__gutterObserver = null; }
      return window.__gutterAriaMutations;
    }), 0, 'unchanged-window scroll does not reconcile agent gutter rows');
    await page.setViewportSize({ width: 1200, height: 900 });
    await page.waitForFunction(() => {
      const runs = window.__agentRuns;
      return runs.filter(r => r.key === 'fit' && r.phase === 'read').length >= 1 &&
        runs.filter(r => r.key === 'fit' && r.phase === 'write').length >= 2;
    });
    const runs = await page.evaluate(() => window.__agentRuns.slice());
    const fitPhases = runs.filter(r => r.key === 'fit').map(r => r.phase);
    assert.deepEqual(fitPhases.slice(0, 3), ['write', 'read', 'write'], 'fitting runs write prepare -> read measure -> write apply');
    assert.deepEqual(await page.evaluate(() => window.wsLayoutScheduler.violations.slice()), [], 'fitting phases stay read-only/write-only');
  });
});

module.exports = { openHarness, agentData, frames, refreshRegressions };
