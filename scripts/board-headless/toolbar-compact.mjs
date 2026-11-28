import fs from 'node:fs';
import path from 'node:path';

export function createToolbarCompact({ overviewReady, waitQuiet, assert, capture, qa, log, ovAt, ovDone }) {
async function readWebPopover(page) {
  return page.evaluate(() => {
    const p = document.querySelector('.wpop'), r = p.getBoundingClientRect(), b = document.querySelector('.wnew').getBoundingClientRect();
    return { focused: document.activeElement === p.querySelector('input'), left: r.left, right: r.right, top: r.top, bottom: r.bottom,
      buttonBottom: b.bottom, buttonWidth: b.width, menuWidth: r.width, menuHeight: r.height, viewport: [innerWidth, innerHeight] };
  });
}
function webContained(p) {
  return p.focused && p.left >= 0 && p.right <= p.viewport[0] && p.top >= p.buttonBottom && p.bottom <= p.viewport[1];
}
async function baselineWeb(ctx) {
  // Chromium treats route.fulfill documents as non-local address space and
  // blocks their loopback WebSockets. This static containment probe uses no
  // stream/keep/swap assertion; candidate integration still requires a socket.
  const baseline = { ...ctx, assetRef: ctx.args['baseline-ref'], requireStream: false, requireFrameHeights: false, errors: [] };
  const { browser, page, tab, kind } = await overviewReady(baseline);
  try {
    await page.evaluate((width) => {
      const bar = document.querySelector('.board-toolbar');
      if (width) { bar.style.width = width + 'px'; bar.style.maxWidth = '100%'; }
      __bh.scroller().scrollTop = 0;
    }, +(ctx.args['face-width'] || 0));
    await waitQuiet(page);
    await page.focus('.wnew'); await tab.keyboard.press('Enter');
    await page.waitForSelector('.wpop:not([hidden])');
    const p = await readWebPopover(page);
    const replacements = [...new Set(baseline.assetReplacements)];
    assert(replacements.length === 5, 'baseline must substitute every changed production asset: ' + replacements.join(', '));
    assert(!baseline.errors.length, 'baseline page errors: ' + baseline.errors.join(' | '));
    await capture(ctx, tab, kind + '-web-baseline', { ref: baseline.assetRef, replacements, predicate: webContained(p), bounds: p });
    return { ref: baseline.assetRef, replacements, hashes: baseline.assetHashes, predicate: webContained(p), bounds: p,
      limit: 'Baseline-only static Web UI probe; route-fulfilled baseline has no live WebSocket acceptance.' };
  } finally { await browser.close(); }
}
async function assertWebContainment(ctx, p) {
  const label = 'Web Enter opens the real viewport-fitting URL/path popover';
  try { qa(webContained(p), label, p); }
  catch (failure) {
    if (!ctx.args['baseline-ref']) throw failure;
    const baseline = await baselineWeb(ctx), b = baseline.bounds;
    // Exact width/kind/face evidence only. Compare horizontal coordinates,
    // intrinsic menu layout, focus and failing overflow edges. Absolute y is
    // intentionally not equated: the floating face changes that coordinate.
    const fields = ['left', 'right', 'buttonWidth', 'menuWidth', 'menuHeight'];
    const equivalent = !baseline.predicate && p.focused === b.focused &&
      JSON.stringify(p.viewport) === JSON.stringify(b.viewport) && fields.every((k) => Math.abs(p[k] - b[k]) <= .1) &&
      (p.left < 0) === (b.left < 0) && (p.right > p.viewport[0]) === (b.right > b.viewport[0]) &&
      (p.top < p.buttonBottom) === (b.top < b.buttonBottom) && (p.bottom > p.viewport[1]) === (b.bottom > b.viewport[1]);
    const report = { assertion: label, candidatePredicate: false, candidate: p, baseline, comparedFields: fields, equivalent,
      verdict: equivalent ? 'known-baseline-failure' : 'regression-or-unclassified',
      attributionLimit: 'Equivalence establishes only this containment defect, not absence of other regressions.' };
    const dir = ctx.args['capture-dir'];
    assert(dir, '--baseline-ref requires --capture-dir so every classification retains exact evidence');
    fs.mkdirSync(path.resolve(dir), { recursive: true });
    const output = path.join(path.resolve(dir), 'web-containment-comparison.json');
    fs.writeFileSync(output, JSON.stringify(report, null, 2));
    log(`${report.verdict}: ${JSON.stringify(report)}; evidence ${output}`);
    if (!equivalent) throw failure;
    (ctx.knownBaselineFailures ||= []).push(report);
  }
}
async function scenarioWebContainment(ctx) {
  const { page, tab, kind } = await overviewReady(ctx);
  await page.evaluate((width) => {
    if (width) { const bar = document.querySelector('.board-toolbar'); bar.style.width = width + 'px'; bar.style.maxWidth = '100%'; }
    __bh.scroller().scrollTop = 0;
  }, +(ctx.args['face-width'] || 0));
  await waitQuiet(page);
  await page.focus('.wnew'); await tab.keyboard.press('Enter'); await page.waitForSelector('.wpop:not([hidden])');
  const p = await readWebPopover(page);
  await capture(ctx, tab, kind + '-web-current', { predicate: webContained(p), bounds: p });
  await assertWebContainment(ctx, p);
}

// Measurements deliberately use production typography. The reference's 46/28,
// 76/48 and 82/60 are comparison evidence, not asserted production heights.
async function compactToolbar(ctx, { page, tab, kind }) {
  const evidence = { kind, viewport: [ctx.width, ctx.height], faceWidth: ctx.args['face-width'] || 'natural',
    referenceOnly: { desktop: [46, 28], wrap: [76, 48], fragment266: [82, 60] }, measurements: [] };
  try {
    await tab.emulateMedia({ reducedMotion: 'reduce' });
    await page.evaluate((width) => {
      const bar = document.querySelector('.board-toolbar');
      if (width) { bar.style.width = width + 'px'; bar.style.maxWidth = '100%'; }
      __bh.toolbarIdentity = { bar, face: bar.firstElementChild, row: bar.querySelector('.board-tools'), buttons: [...bar.querySelectorAll('.board-action')],
        frames: [...document.querySelectorAll('iframe.doc-frame')].map((n) => [n, n.contentWindow]) };
      __bh.toolbarMeasure = () => {
        const r = (n) => { const v = n.getBoundingClientRect(); return { x: v.x, y: v.y, width: v.width, height: v.height, bottom: v.bottom, right: v.right }; };
        const face = bar.firstElementChild, s = __bh.scroller(), row = bar.querySelector('.board-tools');
        return { floating: bar.hasAttribute('data-floating'), wrappedActions: bar.hasAttribute('data-wrapped-actions'),
          face: r(face), slot: r(bar), scrollTop: s.scrollTop, viewTop: __bh.viewTop(s), scroller: s === document.scrollingElement ? 'document' : s.id,
          stickyInset: parseFloat(getComputedStyle(bar).top) || 0,
          stickyTop: __bh.viewTop(s) + (parseFloat(getComputedStyle(bar).top) || 0) + (s === document.scrollingElement ? 0 : parseFloat(getComputedStyle(s).paddingTop) || 0),
          padding: parseFloat(getComputedStyle(s).scrollPaddingTop), railInset: parseFloat(getComputedStyle(document.querySelector('#bcol')).getPropertyValue('--wb-rail-inset')),
          counts: { text: bar.querySelector('.board-count').textContent, rect: r(bar.querySelector('.board-count')), font: getComputedStyle(bar.querySelector('.board-count')).fontSize },
          buttons: [...bar.querySelectorAll('.board-action')].map((n) => {
            const label = n.querySelector('.board-label'), icon = n.querySelector('.li'), kbd = n.querySelector('kbd');
            return { cls: n.className, ...r(n), label: getComputedStyle(label).display, font: getComputedStyle(label).fontSize,
              kbd: kbd && { display: getComputedStyle(kbd).display, font: getComputedStyle(kbd).fontSize },
              icon: r(icon), iconBox: [getComputedStyle(icon).width, getComputedStyle(icon).height],
              clipped: label.getClientRects().length > 0 && label.getBoundingClientRect().width > n.clientWidth };
          }), overflow: Math.max(document.documentElement.scrollWidth - innerWidth, s.scrollWidth - s.clientWidth),
          transition: [getComputedStyle(bar).transitionDuration, getComputedStyle(face).transitionDuration, getComputedStyle(row).transitionDuration] };
      };
      __bh.toolbarSame = () => {
        const i = __bh.toolbarIdentity;
        return i.bar === document.querySelector('.board-toolbar') && i.face === i.bar.firstElementChild && i.row === i.face.firstElementChild &&
          i.buttons.every((b, k) => b === i.bar.querySelectorAll('.board-action')[k]) && document.querySelectorAll('.board-toolbar').length === 1;
      };
    }, +(ctx.args['face-width'] || 0));
    await ovAt(page, 'top');
    const top = await page.evaluate(() => __bh.toolbarMeasure()); evidence.measurements.push({ phase: 'top', ...top });
    const actionCount = await page.evaluate(() => 2 + Number(document.documentElement.hasAttribute('data-term')) + Number(document.documentElement.hasAttribute('data-sysopen')) + Number(!!document.querySelector('.fpane')));
    qa(top.buttons.length === actionCount, 'source fixture offers every available original action', top);
    qa(top.buttons.every((b) => b.height === 30 && b.icon.height === 14 && b.icon.width === 14 && !b.clipped), 'nonfloating original 30px controls, uniform 14px glyphs, readable labels', top);
    await capture(ctx, tab, kind + '-compact-top', top);
    // Real keyboard traversal in both directions, including conditional slots.
    await page.focus('.board-overview');
    for (let k = 0; k < actionCount; k++) {
      qa(await page.evaluate((k) => document.activeElement === __bh.toolbarIdentity.buttons[k], k), 'forward Tab action ' + k);
      if (k < actionCount - 1) await tab.keyboard.press('Tab');
    }
    for (let k = actionCount - 1; k >= 0; k--) {
      qa(await page.evaluate((k) => document.activeElement === __bh.toolbarIdentity.buttons[k], k), 'reverse Tab action ' + k);
      if (k) await tab.keyboard.press('Shift+Tab');
    }
    await tab.keyboard.press('Tab');
    await ovAt(page, 'middle');
    const floating = await page.evaluate(() => __bh.toolbarMeasure()); evidence.measurements.push({ phase: 'floating', ...floating });
    qa(await page.evaluate(() => document.activeElement.matches('.tnew') && __bh.toolbarSame() && getComputedStyle(document.activeElement).outlineWidth === '2px'), 'floating transition retains mounted controls and visible keyboard focus');
    qa(floating.floating && Math.abs(floating.face.y - floating.stickyTop) <= 1 && Math.abs(floating.slot.height - top.slot.height) <= 1, 'sticky face reserves the original wrapped slot', { top, floating });
    qa(floating.face.height < top.face.height && floating.buttons.every((b, k) => b.height === 24 && Math.abs(b.icon.height - 12) < .01 && Math.abs(b.icon.width - 12) < .01 && b.iconBox.every((x) => x === '14px') && b.font === top.buttons[k].font && JSON.stringify(b.kbd) === JSON.stringify(top.buttons[k].kbd) && b.label === top.buttons[k].label && Math.abs(b.x - top.buttons[k].x) < .1 && Math.abs(b.width - top.buttons[k].width) < .1), 'compact vertical geometry preserves horizontal boxes, typography, labels and shortcuts', { top, floating });
    qa(floating.counts.text === top.counts.text && floating.counts.font === top.counts.font && Math.abs(floating.counts.rect.x - top.counts.rect.x) <= .1 && Math.abs(floating.counts.rect.width - top.counts.rect.width) <= .1 && floating.overflow <= 1 && floating.transition.every((x) => x === '0s'), 'counts/horizontal fit preserved without geometry animations', floating);
    qa(Math.abs(floating.padding - floating.stickyInset - floating.face.height - 10) < .1 && Math.abs(floating.railInset - floating.stickyInset - floating.face.height - 6) < .1, 'live face publishes navigation and rail clearances', floating);
    const hits = await page.evaluate(() => {
      const buttons = __bh.toolbarIdentity.buttons, errors = [], rects = [];
      buttons.forEach((b, i) => {
        const r = b.getBoundingClientRect(), hit = { left: r.left, right: r.right, top: r.top - 1, bottom: r.bottom + 5 }; rects.push(hit);
        if (hit.top < __bh.viewTop(__bh.scroller()) || hit.bottom > __bh.viewBottom(__bh.scroller())) errors.push({ i, outside: hit });
        // Match the approved rounded hit shape, not its excluded corner
        // triangles. Half-pixel edge probes also avoid subpixel rounding
        // outside Chromium's device-pixel hit grid.
        for (const x of [r.left + r.width * .25, (r.left + r.right) / 2, r.left + r.width * .75]) {
          for (const y of [hit.top + .5, r.top, (r.top + r.bottom) / 2, r.bottom + .5, hit.bottom - .5]) {
            const owner = document.elementFromPoint(x, y)?.closest('.board-action');
            if (owner !== b) errors.push({ i, x, y, owner: owner?.className || document.elementFromPoint(x, y)?.className });
          }
        }
        for (const x of [r.left + .5, r.right - .5]) {
          if (document.elementFromPoint(x, (r.top + r.bottom) / 2)?.closest('.board-action') !== b) errors.push({ i, horizontalEdge: x });
        }
      });
      rects.forEach((a, i) => rects.slice(i + 1).forEach((b, k) => {
        if (Math.min(a.right, b.right) > Math.max(a.left, b.left) && Math.min(a.bottom, b.bottom) >= Math.max(a.top, b.top)) errors.push({ overlap: [i, k + i + 1], a, b });
      }));
      const count = document.querySelector('.board-count'), counts = count.getBoundingClientRect().toJSON();
      for (const x of [.25, .5, .75]) {
        const owner = document.elementFromPoint(counts.left + counts.width * x, counts.top + counts.height / 2);
        if (owner !== count && !count.contains(owner)) errors.push({ countsOwner: owner?.className, x });
      }
      const fixed = [...document.querySelectorAll('.tk-handle,.gh,.dr-handle')].filter((n) => n.getClientRects().length).map((n) => ({ cls: n.className, ...n.getBoundingClientRect().toJSON() }));
      for (const handle of fixed) for (const r of rects.concat([counts])) {
        if (Math.min(r.right, handle.right) > Math.max(r.left, handle.left) && Math.min(r.bottom, handle.bottom) > Math.max(r.top, handle.top)) errors.push({ fixedCollision: handle, r });
      }
      return { errors, rects, counts, fixed, samples: buttons.length * 17 };
    }); evidence.hits = hits;
    qa(!hits.errors.length, `all ${hits.samples} edge/interior points belong to viewport-visible disjoint rounded 30px targets; counts clear fixed controls`, hits);
    await capture(ctx, tab, kind + '-compact-floating', floating);
    await page.focus('.board-overview');
    for (let k = 0; k < actionCount; k++) {
      qa(await page.evaluate((k) => document.activeElement === __bh.toolbarIdentity.buttons[k], k), 'floating forward Tab action ' + k);
      if (k < actionCount - 1) await tab.keyboard.press('Tab');
    }
    for (let k = actionCount - 1; k >= 0; k--) {
      qa(await page.evaluate((k) => document.activeElement === __bh.toolbarIdentity.buttons[k], k), 'floating reverse Tab action ' + k);
      if (k) await tab.keyboard.press('Shift+Tab');
    }
    await tab.keyboard.press('Tab'); await tab.keyboard.press('Enter');
    await page.waitForSelector('#board-term-slot .tpop:not([hidden])'); await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => document.activeElement.matches('.tnew')), 'terminal Enter/Escape preserves keyboard opener focus');
    const terminal = floating.buttons[1];
    await tab.mouse.click(terminal.x + terminal.width / 2, terminal.bottom + 4.5);
    await page.waitForSelector('#board-term-slot .tpop:not([hidden])');
    const menu = () => page.evaluate(() => {
      const p = document.querySelector('#board-term-slot .tpop'), r = p.getBoundingClientRect(), b = document.querySelector('.tnew').getBoundingClientRect();
      return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, gap: r.top - b.bottom, height: b.height, viewport: innerHeight };
    });
    const smallMenu = await menu(); evidence.smallMenu = smallMenu;
    qa(smallMenu.gap >= 0 && smallMenu.left >= 0 && smallMenu.right <= ctx.width && smallMenu.bottom <= ctx.height, 'actual lower-hit extension opens contained terminal/profile menu', smallMenu);
    await ovAt(page, 'top');
    await page.waitForFunction(() => { const p = document.querySelector('#board-term-slot .tpop'), b = document.querySelector('.tnew'); return Math.abs(p.getBoundingClientRect().top - b.getBoundingClientRect().bottom - 8) < 1; });
    evidence.restoredMenu = await menu();
    qa(evidence.restoredMenu.height === 30, 'open terminal menu reanchors after its button resizes', evidence.restoredMenu);
    await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => document.activeElement.matches('.tnew') && document.querySelector('#board-term-slot .tpop').hidden), 'terminal Escape consumes dismissal and restores opener');
    // Actual Files explorer against the isolated project's real filesystem,
    // before the legacy toolbar scenario installs its deterministic fs routes.
    if (await page.locator('.board-files').count()) {
      await page.focus('.board-files'); await tab.keyboard.press('Enter');
      await page.waitForSelector('#files .fr');
      qa(await page.evaluate(() => document.querySelector('#files').hasAttribute('data-max') && document.activeElement.matches('#files .fq')), 'real Files explorer opens and focuses search');
      await page.click('#files .fr[data-path="ai-docs"]');
      await page.waitForSelector('#files .fr[data-path="ai-docs/_index.md"]');
      await page.click('#files .fr[data-path="ai-docs/_index.md"]', { button: 'right' });
      await page.waitForSelector('.fmenu'); await tab.keyboard.press('Escape');
      qa(await page.evaluate(() => document.querySelector('#files').hasAttribute('data-max') && !document.querySelector('.fmenu')), 'real Files row menu consumes Escape before the sheet');
      await page.focus('#files .fq'); await tab.keyboard.press('Escape');
      qa(await page.evaluate(() => !document.querySelector('#files').hasAttribute('data-max') && document.activeElement.matches('.board-files')), 'Files dismissal restores original opener');
    }
    // Full Enter activation of the remaining actions at their real controls.
    await page.focus('.board-search'); await tab.keyboard.press('Enter');
    await page.waitForSelector('#tkqpop[open]'); await tab.keyboard.press('Escape');
    await page.focus('.wnew'); await tab.keyboard.press('Enter');
    await page.waitForSelector('.wpop:not([hidden])'); await tab.keyboard.press('Escape');
    // Focus before the reading-position baseline: native focus() may scroll
    // an ancestor to reveal a previously clipped descendant of a sticky slot.
    // This probe measures Overview's restoration, not that browser focus step.
    await page.focus('.board-overview');
    await ovAt(page, 'middle');
    const beforeOverview = await page.evaluate(() => __bh.ovState());
    evidence.overviewBefore = beforeOverview;
    const anchorMetrics = () => page.evaluate((key) => {
      const n = __bh.ovFind(key), s = __bh.scroller(), top = __bh.viewTop(s);
      return { key, y: n?.getBoundingClientRect().top, offset: n && n.getBoundingClientRect().top - top, keeping: !!__bh.keeping(),
        framesAbove: [...document.querySelectorAll('#r-board .doc-frame')].filter((f) => f.getBoundingClientRect().bottom <= top).map((f) => ({ key: f.dataset.docKey, height: f.getBoundingClientRect().height })) };
    }, beforeOverview.key);
    evidence.overviewAnchorBefore = await anchorMetrics();
    await capture(ctx, tab, kind + '-compact-before-overview', beforeOverview);
    evidence.overviewAfterFocus = await page.evaluate(() => __bh.ovState());
    await tab.keyboard.press('Enter'); await ovDone(page, true);
    evidence.overviewEntered = await page.evaluate(() => ({ state: __bh.ovState(), stored: sessionStorage.getItem('ws.dashboard.overview.' + document.documentElement.dataset.rid) }));
    qa(await page.evaluate(() => !!document.querySelector('.overview-here')), 'floating Overview Enter retains an exposed reading anchor');
    await tab.keyboard.press('Escape'); await ovDone(page, false); await waitQuiet(page);
    evidence.overviewAfter = await page.evaluate(() => __bh.ovState());
    evidence.overviewAnchorAfter = await anchorMetrics();
    qa(evidence.overviewAnchorBefore.key === evidence.overviewAnchorAfter.key && Math.abs(evidence.overviewAnchorBefore.offset - evidence.overviewAnchorAfter.offset) <= 1 && beforeOverview.storage === evidence.overviewAfter.storage,
      'floating overview preserves original reading anchor/offset and card storage (scrollTop may track frame remeasurement)', { before: evidence.overviewAnchorBefore, after: evidence.overviewAnchorAfter, entry: evidence.overviewEntered, scroll: [beforeOverview.st, evidence.overviewAfter.st] });
    // Native browser target arrival honors the currently published padding.
    await page.evaluate(() => __bh.topics()[Math.floor(__bh.topics().length / 2)].scrollIntoView({ block: 'start' }));
    await waitQuiet(page);
    const arrival = await page.evaluate(() => {
      const target = __bh.topics()[Math.floor(__bh.topics().length / 2)], face = document.querySelector('.board-toolbar-face').getBoundingClientRect();
      return { target: target.getBoundingClientRect().top, faceBottom: face.bottom, padding: getComputedStyle(__bh.scroller()).scrollPaddingTop };
    }); evidence.nativeArrival = arrival;
    qa(arrival.target >= arrival.faceBottom, 'native scrollIntoView target remains reachable below the face', arrival);
    await ovAt(page, 'top');
    const restored = await page.evaluate(() => __bh.toolbarMeasure()); evidence.measurements.push({ phase: 'restored', ...restored });
    qa(!restored.floating && Math.abs(restored.face.height - top.face.height) <= 1 && Math.abs(restored.slot.height - top.slot.height) <= 1 && await page.evaluate(() => __bh.toolbarSame()), 'return-to-top restores full original geometry and identity', restored);
    // Unchanged body frames must survive a maximize cycle and board swap.
    const target = await page.evaluate(() => {
      const n = __bh.topics().find((n) => n.querySelector('iframe.doc-frame')); __bh.toolbarFrame = n.querySelector('iframe.doc-frame'); __bh.toolbarWindow = __bh.toolbarFrame.contentWindow; return n.dataset.topic;
    });
    await page.locator(`section.topic[data-topic="${target}"] .d-max`).click(); await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => __bh.toolbarFrame.isConnected && __bh.toolbarFrame.contentWindow === __bh.toolbarWindow), 'maximize/restore preserves iframe identity');
    await page.evaluate(async () => { const base = await __bh.baseBoard(); __bh.ovRegion(base.html); });
    await waitQuiet(page);
    qa(await page.evaluate(() => __bh.toolbarSame() && __bh.toolbarFrame.isConnected && __bh.toolbarFrame.contentWindow === __bh.toolbarWindow), 'live board event preserves face/buttons and unchanged iframe browsing context');
    await ovAt(page, 'top');
    const transitionAnchor = await page.evaluate(() => {
      const bh = __bh, s = bh.scroller(), n = bh.topics().find((n) => !n.closest('#bpins'));
      bh.toolbarTransitionAnchor = n;
      return { natural: n.getBoundingClientRect().top + s.scrollTop, threshold: Math.max(0, bh.board_().getBoundingClientRect().top - bh.viewTop(s) - (s === document.scrollingElement ? parseFloat(getComputedStyle(document.querySelector('.board-toolbar')).top) || 0 : 0)) };
    });
    evidence.transitions = [];
    for (const st of [0, Math.max(0, transitionAnchor.threshold - 1), transitionAnchor.threshold + 1, transitionAnchor.threshold + 20, Math.max(0, transitionAnchor.threshold - 1), 0]) {
      await page.evaluate((st) => { __bh.scroller().scrollTop = st; }, st); await waitQuiet(page);
      const sample = await page.evaluate(() => ({ geometry: __bh.toolbarMeasure(), natural: __bh.toolbarTransitionAnchor.getBoundingClientRect().top + __bh.scroller().scrollTop }));
      evidence.transitions.push(sample);
      qa(Math.abs(sample.natural - transitionAnchor.natural) <= 1 && Math.abs(sample.geometry.slot.height - top.slot.height) <= 1, 'transition keeps reading geometry and reserved wrapped slot', sample);
    }
    qa(evidence.transitions[0].geometry.floating === false && evidence.transitions.some((s) => s.geometry.floating) && evidence.transitions.at(-1).geometry.floating === false,
      'transition precondition actually traverses nonfloating/floating/nonfloating', evidence.transitions.map((s) => ({ st: s.geometry.scrollTop, floating: s.geometry.floating })));
    evidence.pageErrors = ctx.errors;
    log('production compact measurements (not reference parity): ' + JSON.stringify({ kind, viewport: evidence.viewport, faceWidth: evidence.faceWidth,
      measurements: evidence.measurements.map((m) => ({ phase: m.phase, face: m.face, slot: m.slot.height, padding: m.padding, overflow: m.overflow, wrappedActions: m.wrappedActions, counts: m.counts.text })),
      transitions: evidence.transitions.map((s) => ({ scrollTop: s.geometry.scrollTop, floating: s.geometry.floating, slot: s.geometry.slot.height, natural: s.natural })),
      hits: evidence.hits, overviewOffset: [evidence.overviewAnchorBefore.offset, evidence.overviewAnchorAfter.offset], nativeArrival: evidence.nativeArrival }));
  } finally {
    await capture(ctx, tab, kind + '-compact-result', evidence);
  }
}

return { readWebPopover, assertWebContainment, compactToolbar, scenarioWebContainment };
}
