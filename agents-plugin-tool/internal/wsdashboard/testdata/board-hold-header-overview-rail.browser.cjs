// Run by TestBoardHoldHeaderOverviewRailBrowser against a live isolated daemon.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots] = process.argv.slice(2);

async function settle(target, ms = 120) {
  await target.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  if (ms > 0) await new Promise(r => setTimeout(r, ms));
}

async function activeFrame(tab, rid) {
  await tab.waitForFunction(rid => {
    const f = document.querySelector('iframe.sframe.on');
    return !!(f && f.contentDocument?.documentElement?.dataset.rid === rid && f.contentWindow?.wbPill && f.contentWindow?.WsOverview);
  }, rid);
  return (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
}

async function readTbar(frame, selector) {
  return frame.evaluate(sel => {
    const tbar = document.querySelector(sel);
    if (!tbar) return null;
    const chip = k => {
      const el = tbar.querySelector(`[data-tbar-ask="${k}"]`);
      if (!el) return null;
      const r = el.getBoundingClientRect();
      const cs = getComputedStyle(el);
      return {
        hidden: el.hidden || cs.display === 'none',
        n: el.getAttribute('data-status-count'),
        glyph: el.textContent.trim(),
        title: el.title, aria: el.getAttribute('aria-label'), tag: el.tagName,
        radius: cs.borderRadius,
        lbl: el.getAttribute('data-status-label'),
        w: r.width,
        h: r.height,
        bg: cs.backgroundColor,
        color: cs.color,
        bulk: el.getAttribute('data-bulk') || ''
      };
    };
    const ok = tbar.querySelector('.chip.ok');
    return {
      open: chip('open'),
      ans: chip('ans'),
      held: chip('held'),
      ok: chip('ack')
    };
  }, selector);
}

function parseCssColor(str) {
  let m = /^rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:[\s,/]+([\d.]+%?))?\s*\)$/i.exec(str);
  if (m) {
    const a = m[4] === undefined ? 1 : (m[4].endsWith('%') ? parseFloat(m[4]) / 100 : parseFloat(m[4]));
    return [parseFloat(m[1]) / 255, parseFloat(m[2]) / 255, parseFloat(m[3]) / 255, a];
  }
  m = /^color\(\s*srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)(?:\s*\/\s*([\d.]+%?))?\s*\)$/i.exec(str);
  if (m) {
    const a = m[4] === undefined ? 1 : (m[4].endsWith('%') ? parseFloat(m[4]) / 100 : parseFloat(m[4]));
    return [parseFloat(m[1]), parseFloat(m[2]), parseFloat(m[3]), a];
  }
  throw new Error(`unparsed CSS color: ${str}`);
}

function compositeOver(fg, bg) {
  const a = fg[3];
  return [fg[0] * a + bg[0] * (1 - a), fg[1] * a + bg[1] * (1 - a), fg[2] * a + bg[2] * (1 - a), 1];
}

function luminance([r, g, b]) {
  const lin = c => (c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4));
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrastRatio(fgStr, bgStr, underStr) {
  const under = parseCssColor(underStr);
  const bg = compositeOver(parseCssColor(bgStr), under);
  const fg = compositeOver(parseCssColor(fgStr), bg);
  const l1 = luminance(fg), l2 = luminance(bg);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

async function readOverviewBadges(frame, selector) {
  return frame.evaluate(sel => {
    const box = document.querySelector(sel);
    if (!box) return null;
    const card = box.closest('.d-ov-card');
    const cardBg = card ? getComputedStyle(card).backgroundColor : 'rgb(0, 0, 0)';
    const badges = [...box.children];
    return {
      buttonCount: box.querySelectorAll('button').length,
      tags: badges.map(el => el.tagName),
      overflow: box.scrollWidth > box.clientWidth,
      cardBg,
      badges: badges.map(el => {
        const cs = getComputedStyle(el);
        const r = el.getBoundingClientRect();
        return {
          key: el.getAttribute('data-tbar-ask'),
          count: el.getAttribute('data-status-count'),
          text: el.querySelector('.d-ov-badge-count')?.textContent || '',
          title: el.title,
          aria: el.getAttribute('aria-label'),
          icon: el.querySelector('use')?.getAttribute('href') || '',
          bg: cs.backgroundColor,
          color: cs.color,
          borderTopWidth: cs.borderTopWidth,
          borderStyle: cs.borderStyle,
          height: r.height,
          overflow: el.scrollWidth > el.clientWidth + 1
        };
      })
    };
  }, selector);
}

async function runTheme(browser, theme) {
  const context = await browser.newContext({ viewport: { width: 2240, height: 960 }, colorScheme: theme, reducedMotion: 'reduce' });
  context.setDefaultTimeout(12000);
  await context.addInitScript(() => {
    if (self.origin === 'null') return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    // Instrument localStorage to prove zero ws.wb.holds.* reads or writes.
    window.__wsHoldStorageCalls = [];
    const proto = Storage.prototype;
    for (const fn of ['getItem', 'setItem', 'removeItem']) {
      const orig = proto[fn];
      proto[fn] = function(k) {
        if (this === window.localStorage && String(k).indexOf('ws.wb.holds.') === 0) {
          window.__wsHoldStorageCalls.push([fn, String(k)]);
        }
        return orig.apply(this, arguments);
      };
    }
  });
  await context.route('**/*', route => {
    const u = new URL(route.request().url());
    if (u.origin !== base) return route.abort();
    if (u.pathname === '/favicon.ico') return route.fulfill({ status: 204 });
    if (u.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
    return route.continue();
  });

  const tab = await context.newPage();
  const errors = [];
  tab.on('pageerror', e => errors.push(`shell pageerror: ${e.message}`));
  tab.on('console', msg => {
    if (msg.type() === 'error' && !/status of 404/.test(msg.text())) {
      errors.push(`shell console.error: ${msg.text()}`);
    }
  });

  await tab.goto(base + '/s/sessone');
  let frame = await activeFrame(tab, 'sessone');
  await settle(frame, 180);

  // Check initial rail state: both sessone and sesstwo have visible .qbn, while the aggregate rail and session-topbar policy chips stay absent.
  const initialRail = await tab.evaluate(() => ({
    sessoneDot: !!document.querySelector('.rs[data-rid="sessone"] .qbn'),
    sesstwoDot: !!document.querySelector('.rs[data-rid="sesstwo"] .qbn'),
    headerPolicy: !!document.querySelector('.rhd .chip.policy')
  }));
  const initialHead = await frame.evaluate(() => ({
    policy: !!document.querySelector('.tph-chips .chip.policy'),
    counts: !!document.querySelector('.tph-chips .counts'),
    ack: !!document.querySelector('.tph-chips .counts .chip.ok')
  }));
  assert.equal(initialRail.sessoneDot, true, `${theme}: initial sessone .qbn visible`);
  assert.equal(initialRail.sesstwoDot, true, `${theme}: initial sesstwo .qbn visible`);
  assert.equal(initialRail.headerPolicy, false, `${theme}: aggregate rail policy chip absent`);
  assert.equal(initialHead.policy, false, `${theme}: session topbar policy chip absent`);
  assert.equal(initialHead.counts, true, `${theme}: session topbar counts retained for acknowledgements`);
  assert.equal(initialHead.ack, true, `${theme}: session topbar acknowledgement chip retained`);

  // 1) Initial board .tbar on topic "design": open=4, ans hidden, held hidden, ack chip=1.
  const designTbarSel = '#bcol .topic[data-topic="design"] > .tophead > .tbar';
  let tbar = await readTbar(frame, designTbarSel);
  assert.equal(tbar.open.hidden, false, `${theme}: initial open chip visible`);
  assert.equal(tbar.open.n, '4', `${theme}: initial open count = 4`);
  assert.equal(tbar.open.bulk, '', `${theme}: no bulk mutation action`);
  assert.equal(tbar.ans.hidden, true, `${theme}: initial answered chip hidden`);
  assert.equal(tbar.held.hidden, true, `${theme}: initial held chip hidden`);
  assert.equal(tbar.ok.glyph, '!', `${theme}: acknowledgement glyph`);

  // 2) Hold item-1 (policy) -> open=3, held=1; per-session .qbn remains visible because other open asks are still present.
  await frame.locator('#bcol #item-1 .wb-hold-toggle').click();
  await frame.waitForFunction(sel => {
    const h = document.querySelector(`${sel} [data-tbar-ask="held"]`);
    return h && !h.hidden && h.getAttribute('data-status-count') === '1';
  }, designTbarSel);
  await tab.waitForFunction(() => !document.querySelector('.rhd .chip.policy'));

  // 3) Stage option a on item-2 (policy) -> open=2, ans=1, held=1 (all 3 chips simultaneously visible!).
  await frame.locator('#bcol #item-2 .opt[data-opt="a"]').click();
  await frame.waitForFunction(sel => {
    const a = document.querySelector(`${sel} [data-tbar-ask="ans"]`);
    return a && !a.hidden && a.getAttribute('data-status-count') === '1';
  }, designTbarSel);
  await settle(frame, 120);

  tbar = await readTbar(frame, designTbarSel);
  assert.equal(tbar.open.hidden, false, `${theme}: open chip visible in 3-way split`);
  assert.equal(tbar.open.n, '2', `${theme}: open=2 in 3-way split`);
  assert.equal(tbar.ans.hidden, false, `${theme}: answered chip visible in 3-way split`);
  assert.equal(tbar.ans.n, '1', `${theme}: ans=1 in 3-way split`);
  assert.equal(tbar.held.hidden, false, `${theme}: held chip visible in 3-way split`);
  assert.equal(tbar.held.n, '1', `${theme}: held=1 in 3-way split`);
  assert.ok(tbar.open.w >= 18 && tbar.open.h >= 18, `${theme}: open chip rendered (${tbar.open.w}x${tbar.open.h})`);
  assert.ok(tbar.ans.w >= 18 && tbar.ans.h >= 18, `${theme}: ans chip rendered (${tbar.ans.w}x${tbar.ans.h})`);
  assert.ok(tbar.held.w >= 18 && tbar.held.h >= 18, `${theme}: held chip rendered (${tbar.held.w}x${tbar.held.h})`);
  assert.notEqual(tbar.open.bg, tbar.ans.bg, `${theme}: open and answered chips have distinct backgrounds`);
  assert.notEqual(tbar.open.bg, tbar.held.bg, `${theme}: open and held chips have distinct backgrounds`);
  assert.notEqual(tbar.ans.bg, tbar.held.bg, `${theme}: answered and held chips have distinct backgrounds`);

  if (shots) {
    fs.mkdirSync(shots, { recursive: true });
    await tab.screenshot({ path: path.join(shots, `board-tbar-split-${theme}.png`) });
  }

  // Each status navigates to its first matching question without staging answers.
  await frame.evaluate(() => {
    const h = window.wbHistory, navigate = h.navigate;
    window.__statusVisits = [];
    window.__statusBehaviors = [];
    h.navigate = function(target, opts) {
      window.__statusVisits.push(target.id);
      window.__statusBehaviors.push(opts && opts.behavior);
      return navigate.call(this, target, opts);
    };
  });
  const answerState = () => frame.evaluate(() => Array.from(document.querySelectorAll('#bcol .topic[data-topic="design"] input, #bcol .topic[data-topic="design"] textarea, #bcol .topic[data-topic="design"] .opt')).map(el => [el.checked, el.value, el.getAttribute('aria-pressed')]));
  const before = await answerState();
  for (const [kind, target, glyph] of [['open','item-3','?'], ['ans','item-2','✓'], ['held','item-1','..'], ['ack','item-5','!']]) {
    const badge = frame.locator(designTbarSel + ' [data-tbar-ask="' + kind + '"]');
    const metadata = await badge.evaluate(el => {
      const r = el.getBoundingClientRect();
      return {tag:el.tagName, glyph:el.textContent.trim(), label:el.dataset.statusLabel, count:el.dataset.statusCount,
        title:el.title, aria:el.getAttribute('aria-label'), countChild:!!el.querySelector('.n'),
        width:r.width, height:r.height, radius:getComputedStyle(el).borderRadius};
    });
    assert.equal(metadata.tag, 'BUTTON');
    assert.equal(metadata.glyph, glyph);
    assert.equal(metadata.title, metadata.label + ' · ' + metadata.count);
    assert.equal(metadata.aria, metadata.title);
    assert.equal(metadata.countChild, false);
    assert.ok(metadata.width >= 18 && metadata.width <= 20);
    assert.ok(Math.abs(metadata.width - metadata.height) <= 1);
    assert.ok(parseFloat(metadata.radius) >= metadata.height / 2);
    await frame.locator('#bcol .topic[data-topic="design"] .topic-state').click();
    await frame.waitForFunction(() => document.querySelector('#bcol .topic[data-topic="design"]').dataset.size === 'fold');
    await badge.click();
    await frame.waitForFunction(() => document.querySelector('#bcol .topic[data-topic="design"]').dataset.size !== 'fold');
    assert.equal(await frame.evaluate(() => window.__statusVisits.at(-1)), target);
    // Header chips jump instantly; only the open-question bar scrolls smoothly.
    assert.equal(await frame.evaluate(() => window.__statusBehaviors.at(-1)), 'instant', `${kind} chip jumps instantly`);
    assert.equal(await frame.evaluate(() => document.activeElement.id), target);
    assert.deepEqual(await answerState(), before);
  }
  // Stage the policy explicitly for the following Overview count-sync assertions.
  await frame.locator('#item-3 .opt[data-opt="b"]').click();
  await frame.waitForFunction(sel => document.querySelector(sel + ' [data-tbar-ask="ans"]')?.dataset.statusCount === '2', designTbarSel);

  // 5) Open Overview -> verify translucent overlay summary card AND Quick Look placeholder
  // mirror open=1, ans=2, held=1, ack=1, and update live when unholding inside Quick Look!
  await frame.locator('.board-overview').click();
  await frame.waitForFunction(() => document.documentElement.hasAttribute('data-overview'));
  await settle(frame, 180);

  const ovCardSel = '.d-ov-card[data-ov-topic="design"] .d-ov-badges';
  const phTbarSel = '#bcol .overview-placeholder[data-overview-target-topic="design"] > .tophead > .tbar';
  let ovCard = await readTbar(frame, ovCardSel);
  assert.ok(ovCard, `${theme}: Overview overlay summary card rendered for design`);
  assert.equal(ovCard.open.n, '1', `${theme}: Overview summary card open=1`);
  assert.equal(ovCard.ans.n, '2', `${theme}: Overview summary card ans=2`);
  assert.equal(ovCard.held.n, '1', `${theme}: Overview summary card held=1`);
  assert.equal(ovCard.ok.n, '1', `${theme}: Overview summary card ack count=1`);
  const ovBadges = await readOverviewBadges(frame, ovCardSel);
  assert.equal(ovBadges.buttonCount, 0, `${theme}: Overview badges contain no nested buttons`);
  assert.deepEqual(ovBadges.tags, ['SPAN', 'SPAN', 'SPAN', 'SPAN'], `${theme}: Overview badges are spans`);
  assert.equal(ovBadges.overflow, false, `${theme}: Overview badges fit their card`);
  assert.deepEqual(ovBadges.badges.map(b => [b.key, b.icon, b.count, b.text]), [
    ['open', '#i-ask', '1', '1'],
    ['ans', '#i-box-done', '2', '2'],
    ['held', '#i-pause', '1', '1'],
    ['ack', '#i-check', '1', '1']
  ], `${theme}: Overview badges show semantic SVG icons and numeric counts`);
  for (const badge of ovBadges.badges) {
    assert.equal(badge.borderTopWidth, '0px', `${theme}: Overview badge has no UA border`);
    assert.equal(badge.borderStyle, 'none', `${theme}: Overview badge border style is none`);
    assert.equal(badge.height, 20, `${theme}: Overview badge height is 20px`);
    assert.equal(badge.overflow, false, `${theme}: Overview badge contents do not overflow`);
    assert.ok(badge.title && badge.aria, `${theme}: Overview badge tooltip attributes preserved`);
    assert.notEqual(badge.bg, ovBadges.cardBg, `${theme}: Overview badge ${badge.key} has tonal fill distinct from card surface`);
    const cr = contrastRatio(badge.color, badge.bg, ovBadges.cardBg);
    assert.ok(cr >= 4.5, `${theme}: Overview badge ${badge.key} contrast ${cr.toFixed(2)} < 4.5 (${badge.color} on ${badge.bg})`);
  }
  assert.equal(new Set(ovBadges.badges.map(b => b.bg)).size, 4, `${theme}: Overview badge tones are distinct across open/ans/held/ack`);

  // Narrow-card + multi-digit counts stay legible and unclipped without overlapping the title.
  const narrowCheck = await frame.evaluate(sel => {
    const panel = document.querySelector('.d-ov-panel');
    const box = document.querySelector(sel);
    const card = box.closest('.d-ov-card');
    const title = card.querySelector('.d-ov-title');
    const prevWidth = panel.style.getPropertyValue('--ov-width');
    const countEls = [...box.querySelectorAll('.d-ov-badge-count')];
    const prevCounts = countEls.map(el => el.textContent);
    try {
      panel.style.setProperty('--ov-width', '360px');
      const samples = ['12', '34', '56', '78'];
      countEls.forEach((el, i) => { el.textContent = samples[i] || '99'; });
      const cardRect = card.getBoundingClientRect();
      const boxRect = box.getBoundingClientRect();
      const titleRect = title.getBoundingClientRect();
      return {
        // The panel also spans the related-agents gutter; its backdrop is --ov-width wide.
        panelWidth: Math.round(panel.querySelector('.d-ov-panel-bg').getBoundingClientRect().width),
        boxOverflow: box.scrollWidth > box.clientWidth + 1,
        titleWidth: titleRect.width,
        titleClearOfBadges: titleRect.right <= boxRect.left + 1,
        badgesWithinCard: boxRect.right <= cardRect.right + 1,
        perBadgeOverflow: [...box.children].map(el => el.scrollWidth > el.clientWidth + 1)
      };
    } finally {
      countEls.forEach((el, i) => { el.textContent = prevCounts[i]; });
      if (prevWidth) panel.style.setProperty('--ov-width', prevWidth);
      else panel.style.removeProperty('--ov-width');
    }
  }, ovCardSel);
  assert.equal(narrowCheck.panelWidth, 360, `${theme}: narrow panel probe measured at 360px`);
  assert.equal(narrowCheck.boxOverflow, false, `${theme}: narrow-card multi-digit badges do not overflow badge box`);
  assert.equal(narrowCheck.badgesWithinCard, true, `${theme}: narrow-card multi-digit badges stay inside card bounds`);
  assert.equal(narrowCheck.titleClearOfBadges, true, `${theme}: narrow-card title does not overlap badges`);
  assert.ok(narrowCheck.titleWidth >= 40, `${theme}: narrow-card title retains readable width (${narrowCheck.titleWidth})`);
  assert.deepEqual(narrowCheck.perBadgeOverflow, [false, false, false, false], `${theme}: no multi-digit badge clips its text`);

  const alreadyPreviewed = await frame.locator(phTbarSel).count();
  if (!alreadyPreviewed) {
    await frame.locator('.d-ov-card[data-ov-topic="design"]').hover();
  }
  await frame.waitForSelector(phTbarSel, { state: 'attached' });
  await frame.waitForSelector('#bgal .overview-preview #item-1 .wb-hold-toggle', { state: 'visible' });
  await settle(frame, 120);

  let phTbar = await readTbar(frame, phTbarSel);
  assert.ok(phTbar, `${theme}: Overview placeholder rendered for design`);
  assert.equal(phTbar.open.hidden, false, `${theme}: Overview placeholder open visible`);
  assert.equal(phTbar.open.n, '1', `${theme}: Overview placeholder open=1`);
  assert.equal(phTbar.ans.hidden, false, `${theme}: Overview placeholder ans visible`);
  assert.equal(phTbar.ans.n, '2', `${theme}: Overview placeholder ans=2`);
  assert.equal(phTbar.held.hidden, false, `${theme}: Overview placeholder held visible`);
  assert.equal(phTbar.held.n, '1', `${theme}: Overview placeholder held=1`);
  assert.equal(phTbar.ok.glyph, '!', `${theme}: Overview placeholder preserves ack chip`);

  if (shots) {
    await tab.screenshot({ path: path.join(shots, `overview-placeholder-${theme}.png`) });
  }

  // Unhold item-1 inside Quick Look preview -> preview, overlay summary card, and placeholder update live!
  await frame.locator('#bgal .overview-preview #item-1 .wb-hold-toggle').click();
  await frame.waitForFunction(({ phSel, cardSel }) => {
    const o = document.querySelector(`${phSel} [data-tbar-ask="open"]`);
    const h = document.querySelector(`${phSel} [data-tbar-ask="held"]`);
    const co = document.querySelector(`${cardSel} [data-tbar-ask="open"]`);
    const ch = document.querySelector(`${cardSel} [data-tbar-ask="held"]`);
    return o?.dataset.statusCount === '2' && h && h.hidden && co?.dataset.statusCount === '2' && ch && ch.hidden;
  }, { phSel: phTbarSel, cardSel: ovCardSel });
  await settle(frame, 120);

  // Close Overview.
  await frame.locator('.board-overview').click();
  await frame.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));

  // 6) Switch to sesstwo via left rail, hold its sole ask -> rail .qbn hides, data-asks stays "1",
  // persists across switching back to sessone and returning to sesstwo, then unhold restores .qbn.
  await tab.locator('.rs[data-rid="sesstwo"] .rl').click();
  const frame2 = await activeFrame(tab, 'sesstwo');
  await settle(frame2, 150);

  await frame2.locator('#bcol #item-1 .wb-hold-toggle').click();
  await frame2.waitForFunction(() => {
    const tbar = document.querySelector('#bcol .topic[data-topic="triage"] > .tophead > .tbar');
    const o = tbar?.querySelector('[data-tbar-ask="open"]');
    const h = tbar?.querySelector('[data-tbar-ask="held"]');
    return o?.hidden && h && !h.hidden && h.getAttribute('data-status-count') === '1';
  });
  await tab.waitForFunction(() => {
    const row = document.querySelector('.rs[data-rid="sesstwo"]');
    return row && row.getAttribute('data-asks') === '1' && !row.querySelector('.qbn');
  });

  // Switch back to sessone and confirm sesstwo stays without .qbn while sessone keeps its .qbn.
  await tab.locator('.rs[data-rid="sessone"] .rl').click();
  frame = await activeFrame(tab, 'sessone');
  await settle(frame, 120);
  const afterSwitchBack = await tab.evaluate(() => ({
    sessoneDot: !!document.querySelector('.rs[data-rid="sessone"] .qbn'),
    sesstwoDot: !!document.querySelector('.rs[data-rid="sesstwo"] .qbn'),
    sesstwoAsks: document.querySelector('.rs[data-rid="sesstwo"]')?.getAttribute('data-asks')
  }));
  assert.equal(afterSwitchBack.sessoneDot, true, `${theme}: sessone keeps .qbn after switching back`);
  assert.equal(afterSwitchBack.sesstwoDot, false, `${theme}: sesstwo .qbn stays hidden while inactive`);
  assert.equal(afterSwitchBack.sesstwoAsks, '1', `${theme}: sesstwo data-asks preserved`);

  // Switch to sesstwo again and unhold -> .qbn returns cleanly for next theme run.
  await tab.locator('.rs[data-rid="sesstwo"] .rl').click();
  const frame2Again = await activeFrame(tab, 'sesstwo');
  await frame2Again.locator('#bcol #item-1 .wb-hold-toggle').click();
  await tab.waitForFunction(() => !!document.querySelector('.rs[data-rid="sesstwo"] .qbn'));

  // Zero localStorage hold reads or writes across both shell and session frames.
  const shellCalls = await tab.evaluate(() => window.__wsHoldStorageCalls || []);
  const frameCalls = await frame2Again.evaluate(() => window.__wsHoldStorageCalls || []);
  assert.deepEqual(shellCalls, [], `${theme}: shell made no ws.wb.holds.* localStorage calls`);
  assert.deepEqual(frameCalls, [], `${theme}: session frame made no ws.wb.holds.* localStorage calls`);
  assert.deepEqual(errors, [], `${theme}: expected zero page/console errors`);

  console.log(`${theme}: board header 3-way split, status navigation without mutations, Overview placeholder live sync, rail .qbn across session switches, and zero localStorage hold access passed.`);
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runTheme(browser, 'dark');
    await runTheme(browser, 'light');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
