// Run by TestRailWorktreeFoldBrowser against disposable fixture sessions.
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const cfg = JSON.parse(process.argv[2]);

function parseMatrixAngleSin(transform) {
  const m = /^matrix\(([^)]+)\)/.exec(transform || '');
  if (!m) return null;
  const nums = m[1].split(',').map(v => Number.parseFloat(v.trim()));
  return { a: nums[0], b: nums[1], c: nums[2], d: nums[3] };
}

async function waitOpacity(page, sel, expected, label) {
  await page.waitForFunction(
    ([s, exp]) => {
      const el = document.querySelector(s);
      if (!el) return false;
      return Math.abs(Number.parseFloat(getComputedStyle(el).opacity) - exp) < 0.03;
    },
    [sel, expected],
    { timeout: 5000 }
  ).catch(async err => {
    const actual = await page.evaluate(s => {
      const el = document.querySelector(s);
      return el ? getComputedStyle(el).opacity : null;
    }, sel);
    throw new Error(`${label}: expected opacity ${expected}, got ${actual}: ${err.message}`);
  });
}

async function settleIdle(page) {
  await page.mouse.move(1200, 800);
  await page.evaluate(() => {
    if (document.activeElement && typeof document.activeElement.blur === 'function') {
      document.activeElement.blur();
    }
  });
}

async function checkHeadingBoxes(page, wtSel, expectHover) {
  if (!expectHover) {
    // At rest the new-session action stays visible; the non-current gear is
    // transparent if it is laid out at all.
    await waitOpacity(page, wtSel + ' > .wthd > .rnew', 0.7, 'collapsed idle .rnew');
    const gearSel = wtSel + ' > .wthd > .r-config-gear';
    if (await page.evaluate(s => document.querySelector(s).getClientRects().length > 0, gearSel)) {
      await waitOpacity(page, gearSel, 0, 'collapsed idle gear');
    }
  }
  const info = await page.evaluate(([sel, hover]) => {
    const wthd = document.querySelector(sel + ' > .wthd');
    const hr = wthd.getBoundingClientRect();
    const label = wthd.querySelector('.wt-label');
    const rollup = wthd.querySelector('.wt-rollup');
    const items = [];
    for (const cls of ['.wt-label', '.wt-rollup', '.rnew', '.r-config-gear', '.rficons', '.rpwt', '.rdel', '.gs']) {
      const el = wthd.querySelector(cls);
      if (!el) continue;
      const st = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      items.push({
        cls,
        display: st.display,
        left: r.left,
        right: r.right,
        top: r.top,
        bottom: r.bottom,
        width: r.width,
        height: r.height,
        order: st.order,
      });
    }
    return {
      heading: { left: hr.left, right: hr.right, top: hr.top, bottom: hr.bottom, width: hr.width },
      rollupDisplay: rollup ? getComputedStyle(rollup).display : null,
      labelPresent: !!label,
      items,
      hover,
    };
  }, [wtSel, expectHover]);

  if (expectHover) {
    assert.equal(info.rollupDisplay, 'none', 'collapsed hover: .wt-rollup must be display:none');
  } else {
    assert.ok(
      info.rollupDisplay === 'flex' || info.rollupDisplay === 'inline-flex',
      `collapsed idle: .wt-rollup must be visible flex/inline-flex, got ${info.rollupDisplay}`
    );
  }

  const visible = info.items.filter(it => it.display !== 'none' && it.width > 0.1 && it.height > 0.1);
  if (expectHover) {
    for (const cls of ['.rnew', '.r-config-gear', '.rficons', '.rpwt', '.rdel', '.gs']) {
      assert.ok(visible.some(it => it.cls === cls), `collapsed hover: expected ${cls} visible`);
    }
    assert.ok(!visible.some(it => it.cls === '.wt-rollup'), 'collapsed hover: rollup must be hidden');
  } else {
    assert.ok(visible.some(it => it.cls === '.wt-rollup'), 'collapsed idle: rollup must be visible');
    for (const cls of ['.rnew', '.rficons', '.rpwt', '.rdel', '.gs']) {
      assert.ok(visible.some(it => it.cls === cls), `collapsed idle: ${cls} must remain laid out`);
    }
  }

  visible.sort((a, b) => a.left - b.left);
  for (let i = 0; i < visible.length; i++) {
    const it = visible[i];
    assert.ok(
      it.left >= info.heading.left - 0.5 && it.right <= info.heading.right + 0.5,
      `${it.cls} (${it.left}..${it.right}) must fit inside heading (${info.heading.left}..${info.heading.right})`
    );
    if (i > 0) {
      const prev = visible[i - 1];
      assert.ok(
        prev.right <= it.left + 0.6,
        `overlap between ${prev.cls} (right=${prev.right}) and ${it.cls} (left=${it.left})`
      );
    }
  }
  return info;
}

// Compare actual pixels with only the pill/ring hidden. Computed backgrounds
// alone cannot detect a negative-z visual painting behind an opaque heading.
async function checkPaintedToggle(page, wtSel, mode) {
  const hd = page.locator(wtSel + ' > .wthd');
  const toggle = hd.locator('.wthd-tog');
  await hd.evaluate((el, selected) => el.classList.toggle('worktree-selected', selected), mode === 'selected hover');
  if (mode === 'collapsed focus') {
    await settleIdle(page);
    await page.keyboard.press('Tab');
    await toggle.focus();
    assert.equal(await toggle.evaluate(el => el.matches(':focus-visible')), true);
  } else {
    await toggle.hover();
  }
  // Expanded reveal specificity currently holds hover at .82. Exercise full
  // opacity too, where opacity itself no longer supplies a stacking context.
  if (mode === 'selected hover') await toggle.evaluate(el => { el.style.opacity = '1'; });
  await waitOpacity(page, wtSel + ' > .wthd > .wthd-tog', 1, mode);
  const box = await toggle.boundingBox();
  const clip = { x: box.x - 3, y: box.y + box.height / 2 - 12, width: 24, height: 24 };
  const painted = await page.screenshot({ clip, animations: 'disabled' });
  await toggle.evaluate(el => el.classList.add('wt-visual-probe-hidden'));
  const hidden = await page.screenshot({ clip, animations: 'disabled' });
  await toggle.evaluate(el => el.classList.remove('wt-visual-probe-hidden'));
  assert.notDeepEqual(painted, hidden, mode + ': pill/focus pixels must paint above heading');
  await toggle.evaluate(el => el.style.removeProperty('opacity'));
  await hd.evaluate(el => el.classList.remove('worktree-selected'));
}

async function captureRail(page, dir, filename) {
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  const clip = await page.evaluate(() => {
    const rail = document.querySelector('#rail');
    const r = rail.getBoundingClientRect();
    const list = rail.querySelector('#rlist');
    const ws = rail.querySelector('.rws');
    const wr = ws ? ws.getBoundingClientRect() : r;
    const h = Math.min(r.height, Math.max(260, (wr.bottom - r.top) + 14));
    return { x: Math.max(0, r.left), y: Math.max(0, r.top), width: r.width, height: h };
  });
  await page.screenshot({ path: path.join(dir, filename), clip });
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  try {
    const ctx = await browser.newContext({
      viewport: { width: 1800, height: 1000 },
      locale: 'en-US',
      colorScheme: 'dark',
    });
    await ctx.addCookies([
      { name: 'ws_dashboard_theme', value: 'dark', url: cfg.base },
      { name: 'ws_dashboard_lang', value: 'en', url: cfg.base },
    ]);
    const page = await ctx.newPage();
    page.on('pageerror', e => errors.push(`pageerror: ${e.message}`));
    page.on('console', msg => {
      if (msg.type() === 'error') {
        const u = msg.location()?.url || '';
        errors.push(`console.error: ${msg.text()} (${u})`);
      }
    });

    await page.goto(`${cfg.base}/s/${cfg.rootSess}`);
    const alphaSel = `#r-rail .rwt[data-g=${JSON.stringify(cfg.alphaPath)}]`;
    const workSel = `#r-rail .rwt[data-g=${JSON.stringify(cfg.workPath)}]`;
    const emptySel = `#r-rail .rwt[data-g=${JSON.stringify(cfg.emptyPath)}]`;

    await page.locator(alphaSel + ' > .wthd').waitFor({ state: 'visible' });
    await page.locator(alphaSel + ' > .wthd > .wthd-tog').waitFor({ state: 'attached' });
    await page.locator(workSel + ' > .wthd').waitFor({ state: 'visible' });
    await page.locator(emptySel + ' > .wthd').waitFor({ state: 'visible' });
    await settleIdle(page);
    await waitOpacity(page, alphaSel + ' > .wthd > .wthd-tog', 0, 'initial expanded idle');

    // Probe both far-left corners: pseudo-element hits must resolve to the button.
    const initialURL = page.url();
    for (const edge of ['top', 'bottom']) {
      const point = await page.evaluate(([sel, edge]) => {
        const hd = document.querySelector(sel + ' > .wthd');
        const r = hd.getBoundingClientRect();
        const x = r.left + 0.5;
        const y = edge === 'top' ? r.top + 0.5 : r.bottom - 0.5;
        return { x, y, hit: document.elementFromPoint(x, y) === hd.querySelector('.wthd-tog') };
      }, [alphaSel, edge]);
      assert.equal(point.hit, true, edge + ' gutter must hit fold button');
      await page.mouse.move(point.x, point.y);
      assert.equal(await page.locator(alphaSel + ' .wthd-tog').evaluate(el => el.matches(':hover')), true);
      await page.mouse.click(point.x, point.y);
      assert.equal(await page.locator(alphaSel).evaluate(el => el.classList.contains('wtcol')), edge === 'top');
      assert.equal(page.url(), initialURL, 'gutter click must suppress navigation');
    }
    // The chevron transitions when the fold changes; measure its settled geometry.
    await page.locator(alphaSel + ' > .wthd .wthd-tog .i').evaluate(el =>
      Promise.all(el.getAnimations().map(animation => animation.finished)));
    const boundaries = await page.evaluate(sel => {
      const hd = document.querySelector(sel + ' > .wthd');
      const toggle = hd.querySelector('.wthd-tog');
      const title = hd.querySelector('.wt-label');
      const r = title.getBoundingClientRect();
      const pin = hd.querySelector('.rpwt').getBoundingClientRect();
      const visual = getComputedStyle(toggle, '::after');
      const tr = toggle.getBoundingClientRect();
      const hr = hd.getBoundingClientRect();
      const ir = toggle.querySelector('.i').getBoundingClientRect();
      return {
        visual: [visual.width, visual.height, visual.borderTopLeftRadius],
        icon: [ir.width, ir.height, ir.left - hr.left, ir.top + ir.height / 2 - (hr.top + hr.height / 2)],
        target: [tr.left - hr.left, tr.right - hr.left, tr.height - hr.height],
        titleHit: document.elementFromPoint(r.left + 1, r.top + r.height / 2)?.closest('.wthd-tog') === toggle,
        pinHit: document.elementFromPoint(pin.left + pin.width / 2, pin.top + pin.height / 2)?.closest('.wthd-tog') === toggle,
        overflow: [...document.querySelectorAll('#rail, #rlist, .wthd')].some(el => el.scrollWidth > el.clientWidth),
      };
    }, alphaSel);
    assert.deepEqual(boundaries, { visual: ['18px', '18px', '5px'], icon: [12, 12, 10, 0], target: [7, 25, 0], titleHit: false, pinHit: false, overflow: false });
    await settleIdle(page);

    await page.addStyleTag({ content: '.wt-visual-probe-hidden::after { visibility: hidden !important; }' });
    await checkPaintedToggle(page, alphaSel, 'selected hover');
    await page.locator(alphaSel + ' .wthd-tog').click();
    await checkPaintedToggle(page, alphaSel, 'collapsed hover');
    await checkPaintedToggle(page, alphaSel, 'collapsed focus');
    await page.locator(alphaSel + ' .wthd-tog').click();
    await settleIdle(page);

    // Verify ~280px docked rail and zero toggle on empty worktree.
    const railGeometry = await page.evaluate(([aSel, eSel]) => {
      const rail = document.querySelector('#rail');
      const rRect = rail.getBoundingClientRect();
      const emptyTog = document.querySelector(eSel + ' > .wthd > .wthd-tog');
      const alphaHd = document.querySelector(aSel + ' > .wthd');
      const emptyHd = document.querySelector(eSel + ' > .wthd');
      const alphaIcon = alphaHd.querySelector(':scope > svg.i');
      const emptyIcon = emptyHd.querySelector(':scope > svg.i');
      return {
        railWidth: rRect.width,
        hasEmptyToggle: !!emptyTog,
        alphaPadLeft: getComputedStyle(alphaHd).paddingLeft,
        alphaIconOffset: alphaIcon.getBoundingClientRect().left - alphaHd.getBoundingClientRect().left,
        alphaIconX: alphaIcon.getBoundingClientRect().left,
        emptyIconX: emptyIcon.getBoundingClientRect().left,
      };
    }, [alphaSel, emptySel]);

    assert.ok(
      railGeometry.railWidth >= 278 && railGeometry.railWidth <= 286,
      `expected ~280px docked rail width, got ${railGeometry.railWidth}`
    );
    assert.equal(railGeometry.hasEmptyToggle, false, 'empty worktree must omit .wthd-tog');
    assert.equal(railGeometry.alphaPadLeft, '28px');
    assert.ok(
      Math.abs(railGeometry.alphaIconOffset - 28) <= 0.5,
      `expected branch icon offset ~28px, got ${railGeometry.alphaIconOffset}`
    );
    assert.ok(
      Math.abs(railGeometry.alphaIconX - railGeometry.emptyIconX) <= 0.1,
      `branch icon X mismatch between non-empty (${railGeometry.alphaIconX}) and empty (${railGeometry.emptyIconX})`
    );

    await captureRail(page, cfg.captures, 'rail-expanded-idle.png');

    // Hover expanded heading (over .wt-label so we observe the 0.82 reveal on .wthd:hover > .wthd-tog).
    await page.locator(alphaSel + ' > .wthd > .wt-label').hover();
    await waitOpacity(page, alphaSel + ' > .wthd > .wthd-tog', 0.82, 'expanded hover');
    const hoveredIconX = await page.evaluate(s => {
      return document.querySelector(s + ' > .wthd > svg.i').getBoundingClientRect().left;
    }, alphaSel);
    assert.ok(Math.abs(hoveredIconX - railGeometry.alphaIconX) <= 0.1, 'branch icon shifted on hover');

    await captureRail(page, cfg.captures, 'rail-expanded-hover.png');

    // Focus-visible also reveals toggle at 0.82.
    await settleIdle(page);
    await waitOpacity(page, alphaSel + ' > .wthd > .wthd-tog', 0, 'expanded return to idle');
    await page.evaluate(s => {
      document.querySelector(s + ' > .wthd > .wthd-tog').focus();
    }, alphaSel);
    // Simulate keyboard navigation so :focus-visible engages cleanly.
    await page.keyboard.press('Tab');
    await page.keyboard.press('Shift+Tab');
    await waitOpacity(page, alphaSel + ' > .wthd > .wthd-tog', 0.82, 'focus-visible');

    // Monitor URL and drag classes while clicking toggle to collapse.
    const urlBefore = page.url();
    await page.evaluate(() => {
      window.__sawDrag = false;
      window.__dragObs = new MutationObserver(() => {
        const html = document.documentElement;
        if (html.classList.contains('rdrag') || document.querySelector('.rs.rdragging, .rs.rdrag')) {
          window.__sawDrag = true;
        }
      });
      window.__dragObs.observe(document.documentElement, {
        subtree: true,
        attributes: true,
        attributeFilter: ['class'],
      });
    });

    const togLoc = page.locator(alphaSel + ' > .wthd > .wthd-tog');
    const togBox = await togLoc.boundingBox();
    assert.ok(togBox, 'toggle bounding box present');
    await page.mouse.move(togBox.x + togBox.width / 2, togBox.y + togBox.height / 2);
    await page.mouse.down();
    await page.mouse.move(togBox.x + togBox.width / 2 + 4, togBox.y + togBox.height / 2);
    await page.mouse.up();

    await page.locator(alphaSel + '.wtcol').waitFor({ state: 'attached', timeout: 5000 });
    assert.equal(page.url(), urlBefore, 'toggle click must not navigate to worktree page');
    const sawDrag = await page.evaluate(() => {
      window.__dragObs.disconnect();
      return window.__sawDrag;
    });
    assert.equal(sawDrag, false, 'toggle click must not start a row drag');

    // Collapsed hover screenshot + non-overlapping hover controls check.
    await page.locator(alphaSel + ' > .wthd > .wt-label').hover();
    await page.waitForTimeout(180);
    await checkHeadingBoxes(page, alphaSel, true);
    await captureRail(page, cfg.captures, 'rail-collapsed-hover.png');

    // Move mouse away & blur -> collapsed idle with roll-up visible.
    await settleIdle(page);
    await page.waitForTimeout(180);
    await waitOpacity(page, alphaSel + ' > .wthd > .wthd-tog', 1, 'collapsed idle toggle opacity');

    const collapsedState = await page.evaluate(s => {
      const wt = document.querySelector(s);
      const hd = wt.querySelector(':scope > .wthd');
      const tog = hd.querySelector(':scope > .wthd-tog');
      const chev = tog.querySelector('.i');
      const icon = hd.querySelector(':scope > svg.i');
      const sess = wt.querySelector(':scope > .rsessions');
      const rollup = hd.querySelector(':scope > .wt-rollup');
      return {
        hasWtcol: wt.classList.contains('wtcol'),
        hasWtcur: wt.classList.contains('wtcur'),
        ariaExpanded: tog.getAttribute('aria-expanded'),
        chevronTransform: getComputedStyle(chev).transform,
        hdRadius: getComputedStyle(hd).borderTopLeftRadius,
        hdBg: getComputedStyle(hd).backgroundColor,
        togBg: getComputedStyle(tog, '::after').backgroundColor,
        sessDisplay: getComputedStyle(sess).display,
        iconX: icon.getBoundingClientRect().left,
        storage: localStorage.getItem('ws.dashboard.railwtcol'),
        rollupCnt: rollup.querySelector('.wt-rollup-cnt')?.textContent ?? null,
        hasDot: !!rollup.querySelector('.wt-rollup-dot'),
        hasRun: !!rollup.querySelector('.wt-rollup-run'),
        sbnText: rollup.querySelector('.wt-rollup-sbn')?.textContent ?? null,
        hasSbnSvg: !!rollup.querySelector('.wt-rollup-sbn svg'),
      };
    }, alphaSel);

    assert.equal(collapsedState.hasWtcol, true);
    assert.equal(collapsedState.hasWtcur, false);
    assert.equal(collapsedState.ariaExpanded, 'false');
    assert.equal(collapsedState.hdRadius, '6px');
    assert.notEqual(collapsedState.hdBg, 'rgba(0, 0, 0, 0)');
    assert.notEqual(collapsedState.togBg, 'rgba(0, 0, 0, 0)');
    assert.equal(collapsedState.sessDisplay, 'none');
    assert.ok(Math.abs(collapsedState.iconX - railGeometry.alphaIconX) <= 0.1, 'branch icon shifted when collapsed');
    const rot = parseMatrixAngleSin(collapsedState.chevronTransform);
    assert.ok(rot && Math.abs(rot.b + 1) < 0.02 && Math.abs(rot.c - 1) < 0.02, `expected -90deg chevron, got ${collapsedState.chevronTransform}`);
    assert.ok(JSON.parse(collapsedState.storage || '[]').includes(cfg.alphaPath), 'localStorage must persist collapsed worktree');
    assert.equal(collapsedState.rollupCnt, '2', 'roll-up count covers hidden rows');
    assert.equal(collapsedState.hasDot, true, 'roll-up attention dot shown for qbn row');
    assert.equal(collapsedState.hasRun, false, 'working dot omitted when subagent badge or attention dot shown');
    assert.equal(collapsedState.sbnText, '2', 'roll-up subagent badge shows total running subagents');
    assert.equal(collapsedState.hasSbnSvg, true, 'roll-up subagent badge includes robot svg');

    await checkHeadingBoxes(page, alphaSel, false);

    // Also collapse feat/work (which has 1 working session, no attention, no subagents) -> verifies .wt-rollup-run!
    await page.locator(workSel + ' > .wthd > .wthd-tog').click();
    await page.locator(workSel + '.wtcol').waitFor({ state: 'attached', timeout: 5000 });
    await settleIdle(page);
    await page.waitForTimeout(180);

    const workRollup = await page.evaluate(s => {
      const r = document.querySelector(s + ' > .wthd > .wt-rollup');
      return {
        cnt: r.querySelector('.wt-rollup-cnt')?.textContent ?? null,
        hasDot: !!r.querySelector('.wt-rollup-dot'),
        hasRun: !!r.querySelector('.wt-rollup-run'),
        hasSbn: !!r.querySelector('.wt-rollup-sbn'),
      };
    }, workSel);
    assert.deepEqual(workRollup, { cnt: '1', hasDot: false, hasRun: true, hasSbn: false });

    await captureRail(page, cfg.captures, 'rail-collapsed-idle-rollup.png');

    // Reload persistence test.
    await page.reload();
    await page.locator(alphaSel + '.wtcol > .wthd > .wt-rollup > .wt-rollup-cnt').waitFor({ state: 'visible', timeout: 5000 });
    await page.locator(workSel + '.wtcol > .wthd > .wt-rollup > .wt-rollup-run').waitFor({ state: 'visible', timeout: 5000 });
    // The pre-paint marks builds the roll-up before i18n loads; after the
    // page initializes, the localized labels must be present, not cached away.
    await page.waitForFunction(([a, w]) => {
      const ar = document.querySelector(a + ' > .wthd > .wt-rollup');
      const wr = document.querySelector(w + ' > .wthd > .wt-rollup');
      return !!ar && !!wr && ar.getAttribute('aria-label') && wr.getAttribute('aria-label');
    }, [alphaSel, workSel], { timeout: 5000 }).catch(() => {});
    const reloadLabels = await page.evaluate(([a, w]) => {
      const ar = document.querySelector(a + ' > .wthd > .wt-rollup');
      const wr = document.querySelector(w + ' > .wthd > .wt-rollup');
      return {
        alphaRole: ar.getAttribute('role'),
        alphaLabel: ar.getAttribute('aria-label'),
        alphaTitle: ar.getAttribute('title'),
        workLabel: wr.getAttribute('aria-label'),
        runTitle: wr.querySelector('.wt-rollup-run')?.getAttribute('title') ?? null,
      };
    }, [alphaSel, workSel]);
    assert.deepEqual(reloadLabels, {
      alphaRole: 'img',
      alphaLabel: '2 hidden sessions',
      alphaTitle: '2 hidden sessions',
      workLabel: '1 hidden session',
      runTitle: 'A hidden session is working',
    }, 'roll-up labels must be localized after reload (pre-paint build precedes i18n)');
    await checkHeadingBoxes(page, alphaSel, false);

    // SSE / rail-rows swap persistence test: update attnsess change count ±3 -> ±4 via /swap.
    const swapRes = await fetch(cfg.ctrl + '/swap');
    assert.equal(swapRes.ok, true);
    await page.waitForFunction(s => {
      const gs = document.querySelector(s + ' > .wthd > .gs');
      return gs && gs.textContent.trim() === '±4';
    }, alphaSel, { timeout: 10000 });
    await page.waitForTimeout(150);
    const afterSwap = await page.evaluate(s => ({
      wtcol: document.querySelector(s).classList.contains('wtcol'),
      expanded: document.querySelector(s + ' > .wthd > .wthd-tog').getAttribute('aria-expanded'),
      cnt: document.querySelector(s + ' > .wthd > .wt-rollup > .wt-rollup-cnt')?.textContent ?? null,
      gs: document.querySelector(s + ' > .wthd > .gs')?.textContent.trim(),
    }), alphaSel);
    assert.deepEqual(afterSwap, { wtcol: true, expanded: 'false', cnt: '2', gs: '±4' }, 'fold and roll-up must survive SSE rail swap');

    // has-cur (.wtcur) test: navigate to a session inside collapsed feat/alpha.
    await page.goto(`${cfg.base}/s/${cfg.attnSess}`);
    await page.locator(alphaSel + '.wtcol.wtcur').waitFor({ state: 'attached', timeout: 5000 });
    await settleIdle(page);
    await page.waitForTimeout(180);
    const hasCurStyle = await page.evaluate(s => {
      const hd = document.querySelector(s + ' > .wthd');
      const bar = getComputedStyle(hd, '::before');
      return {
        hdBg: getComputedStyle(hd).backgroundColor,
        barContent: bar.content,
        barWidth: bar.width,
        barBg: bar.backgroundColor,
      };
    }, alphaSel);
    assert.notEqual(hasCurStyle.barContent, 'none', 'wtcur ::before indicator bar must render');
    assert.equal(hasCurStyle.barWidth, '2.5px');
    assert.notEqual(hasCurStyle.barBg, 'rgba(0, 0, 0, 0)');
    await captureRail(page, cfg.captures, 'rail-collapsed-has-cur.png');

    // Expand feat/alpha via toggle -> roll-up and wtcur both clear cleanly.
    await page.locator(alphaSel + ' > .wthd > .wthd-tog').click();
    await page.waitForFunction(s => {
      const wt = document.querySelector(s);
      return wt && !wt.classList.contains('wtcol') && !wt.classList.contains('wtcur');
    }, alphaSel, { timeout: 5000 });
    const expandedRollup = await page.evaluate(s => {
      return getComputedStyle(document.querySelector(s + ' > .wthd > .wt-rollup')).display;
    }, alphaSel);
    assert.equal(expandedRollup, 'none', 'roll-up must hide on expand');

    // Conversation reveal expands collapsed worktree: return to rootsess, collapse feat/alpha, send conv-reveal for attnsess.
    await page.goto(`${cfg.base}/s/${cfg.rootSess}`);
    await page.locator(alphaSel + ' > .wthd').waitFor({ state: 'visible' });
    await page.locator(alphaSel + ' > .wthd > .wthd-tog').waitFor({ state: 'attached' });
    await page.locator(workSel + ' > .wthd').waitFor({ state: 'visible' });
    await page.locator(emptySel + ' > .wthd').waitFor({ state: 'visible' });
    await page.locator(alphaSel + ' > .wthd > .wthd-tog').click();
    await page.locator(alphaSel + '.wtcol').waitFor({ state: 'attached', timeout: 5000 });
    const revRes = await fetch(cfg.ctrl + '/reveal', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ replyId: cfg.attnSess, entryId: 'entry-1', focus: false, reason: 'found in search' }),
    });
    assert.equal(revRes.ok, true);
    await page.locator(`${alphaSel} .rs[data-rid="${cfg.attnSess}"] .conv-reveal-jump`).waitFor({ state: 'visible', timeout: 10000 });
    const afterReveal = await page.evaluate(s => ({
      wtcol: document.querySelector(s).classList.contains('wtcol'),
      expanded: document.querySelector(s + ' > .wthd > .wthd-tog').getAttribute('aria-expanded'),
      storage: JSON.parse(localStorage.getItem('ws.dashboard.railwtcol') || '[]'),
    }), alphaSel);
    assert.equal(afterReveal.wtcol, false, 'conv-reveal must expand collapsed worktree');
    assert.equal(afterReveal.expanded, 'true');
    assert.equal(afterReveal.storage.includes(cfg.alphaPath), false, 'conv-reveal must persist cleared fold in localStorage');

    assert.deepEqual(errors, [], `unexpected browser errors: ${errors.join('\n')}`);
    console.log('rail-worktree-fold: PASS');
  } finally {
    await browser.close();
  }
})();
