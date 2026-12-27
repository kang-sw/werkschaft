import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { assert, log, run, segments, sleep, waitQuiet } from "./helpers.mjs";
import { HISTORY_PAGE, growEntry, runHistoryCards, runPinnedSetup } from "./history-cards.mjs";

function arrivalChecks(v) {
  return { clip: v.y >= v.clipTop - 1 && v.y < v.clipBottom, viewport: v.y >= v.viewTop && v.y < v.viewBottom,
    face: v.y >= v.faceBottom && v.controlTop >= v.faceBottom, control: v.controlBottom <= v.viewBottom,
    ownership: v.controlOwnsPoint, innerScroll: v.clipScrollTop === 0 };
}

async function runHistoryNavigation(ctx, { openBoard, REPO, LOGIC_ONLY, arrivalBaseline, dir }) {
  const opened = await openBoard(ctx), { page, tab, kind } = opened;
  fs.mkdirSync(dir, { recursive: true });
  const report = { url: ctx.args.url, kind, viewport: [ctx.width, ctx.height], measurements: [], omissions: [
    'Size-neutral log-chain and keyboard regressions run separately in history-regressions.',
    'Standalone has no stream, swap, pinned column or doc-frame iframes; its real inline payload layout is used for late heights.'
  ] };
  if (kind !== 'standalone') report.omissions.pop();
  const measure = (label, data) => { report.measurements.push({ label, ...data }); log(`${label}: ${JSON.stringify(data)}`); };
  const stable = (label, samples, ids) => {
    fs.writeFileSync(path.join(dir, `${label}.json`), JSON.stringify(samples, null, 2));
    const painted = samples.filter((s) => s.mark || s.phase !== 'raf');
    const worstOf = (list) => Math.max(0, ...segments(list, ids).flatMap((s) => ids.map((id) => s.worst[id]?.d || 0)));
    const worst = worstOf(painted), rafWorst = worstOf(samples.filter((s) => s.mark || s.phase !== 'post-paint'));
    assert(painted.some((s) => s.phase === 'post-paint'), `${label}: no post-paint samples`);
    assert(painted.filter((s) => s.y).every((s) => ids.every((id) => s.y[id] != null)), `${label}: a tracked anchor disappeared`);
    measure(label, { maxDy: worst, rafMaxDy: rafWorst, frames: painted.filter((s) => s.y).length });
    assert(worst <= 1, `${label}: post-paint screen y moved ${worst.toFixed(2)}px (>1px); evidence ${dir}/${label}.json`);
  };
  const capture = async (name) => { if (LOGIC_ONLY) return; const p = path.join(dir, `${kind}-${name}.png`); await tab.screenshot({ path: p }); log(`capture: ${p}`); };
  try {
    if (ctx.args['verify-ref']) {
      const html = await page.evaluate(async () => (await fetch(location.href)).text());
      report.sourceCoverage = {};
      for (const f of ['wsdashboard/assets/cards.js', 'wsdashboard/assets/dashboard.css', 'wsdashboard/assets/overview.js', 'wsdashboard/assets/terminal.js', 'wswhiteboard/assets/rail.js']) {
        const relative = 'agents-plugin-tool/internal/' + f, source = run('git', ['show', ctx.args['verify-ref'] + ':' + relative], { cwd: REPO });
        assert(html.includes(source), 'actual baseline daemon did not serve exact ref asset ' + relative);
        report.sourceCoverage[relative] = createHash('sha256').update(source).digest('hex');
      }
    }
    await page.evaluate(HISTORY_PAGE);
    if (ctx.args['face-width']) await page.evaluate((width) => {
      const bar = document.querySelector('.board-toolbar'); bar.style.width = width + 'px'; bar.style.maxWidth = '100%';
    }, +ctx.args['face-width']);
    assert(await page.evaluate(() => !!window.__bh.history()), 'seed HISTORY with serve --history-entries 180');
    if (ctx.pinnedArrivalOnly) await runPinnedSetup({ page, kind, width: ctx.width, measure });
    else if (ctx.navigationOnly) {
      // Recreate the previous 214px rAF excursion's near-full clip: load a
      // page and let an older payload grow before navigating. This is fixture
      // setup, not an alternative history implementation or keep session.
      const older = await page.evaluate(() => {
        const bh = window.__bh, h = bh.history();
        h.querySelector('.history-older').click(); h.querySelector('.history-older').click();
        const row = h.querySelector('.history-live > .wb-entry.panel');
        window.wbPanel.setOpen(row.querySelector('.entry-panel'), true);
        return row.id;
      });
      await growEntry(page, older, 420);
      await waitQuiet(page);
    } else await runHistoryCards({ page, kind, width: ctx.width, measure, stable, capture });
    if (ctx.cardsOnly) {
      report.omissions.push('history-cards intentionally excludes navigation/control/live probes; run history for those checks.');
      return;
    }

    // Force an actual first IO zero on the newly armed deep-link watch by
    // positioning the fixture card horizontally outside the viewport. The
    // real observer still runs, and vertical keep writes are not intercepted.
    const target = await page.evaluate(() => {
      const bh = window.__bh, h = bh.history(), topic = h.closest('.topic');
      const pages = h.querySelectorAll('template[data-history-page]');
      const panel = pages[pages.length - 1]?.content.querySelector('.entry-panel[id]');
      if (!panel) throw new Error('need an older deep-link target');
      bh.arrivalBefore = bh.arrivalProbe();
      topic.style.transform = 'translateX(10000px)';
      const a = document.createElement('a'); a.href = '#' + panel.id; a.textContent = 'history target'; topic.appendChild(a); a.click(); a.remove();
      bh.arrivalAfterClick = bh.arrivalProbe(panel.id);
      return panel.id;
    });
    await page.waitForFunction(() => { const bh = window.__bh, r = window.wbHistory.seen(bh.history().closest('.topic'), '0px'); return r && !r.visible; }, null, { timeout: 2000 });
    const zero = await page.evaluate(() => window.__bh.historyState());
    assert(zero.steps > 1, 'first observer zero collapsed the deep-linked card');
    measure('deep-link-initial-zero', { target, steps: zero.steps, clipScrollTop: zero.scrollTop,
      diagnostics: await page.evaluate((id) => ({ before: __bh.arrivalBefore, afterClick: __bh.arrivalAfterClick, firstIOZero: __bh.arrivalProbe(id) }), target) });
    await page.evaluate(() => { window.__bh.history().closest('.topic').style.transform = ''; });
    await page.waitForFunction(() => window.wbHistory.seen(window.__bh.history().closest('.topic'), '0px')?.visible, null, { timeout: 2000 });
    const visible = await page.evaluate((id) => {
      const node = document.getElementById(id), r = node.getBoundingClientRect(), clip = node.closest('.wb-history').querySelector('.history-clip').getBoundingClientRect(), bh = window.__bh;
      const face = document.querySelector('.board-toolbar-face')?.getBoundingClientRect();
      const control = node.querySelector(':scope > .entry-panel-head, summary') || node, cr = control.getBoundingClientRect();
      const hit = document.elementFromPoint((cr.left + cr.right) / 2, (cr.top + cr.bottom) / 2);
      return { diagnostics: bh.arrivalProbe(id), y: r.top, faceBottom: face?.bottom || 0, controlTop: cr.top, controlBottom: cr.bottom, controlOwnsPoint: !!hit && (control === hit || control.contains(hit)),
        clipTop: clip.top, clipBottom: clip.bottom, viewTop: bh.viewTop(bh.scroller()), viewBottom: bh.viewBottom(bh.scroller()), clipScrollTop: node.closest('.history-clip').scrollTop };
    }, target);
    measure('deep-link-visible', visible);
    await capture('deep-link-visible');
    const checks = arrivalChecks(visible);
    try { assert(Object.values(checks).every(Boolean), 'deep-link target not revealed in the bottom-anchored clip'); }
    catch (failure) {
      if (!arrivalBaseline) throw failure;
      const b = arrivalBaseline.measurements.find((m) => m.label === 'deep-link-visible');
      const initial = report.measurements.find((m) => m.label === 'deep-link-initial-zero');
      const baseInitial = arrivalBaseline.measurements.find((m) => m.label === 'deep-link-initial-zero');
      const failed = (v) => Object.entries(arrivalChecks(v)).filter(([, ok]) => !ok).map(([k]) => k).join();
      const d = visible.diagnostics, bd = b?.diagnostics;
      const lag = (m) => m.diagnostics.firstIOZero.computedNavigateOffset - m.diagnostics.afterClick.computedNavigateOffset;
      const equivalent = b && bd && arrivalBaseline.kind === kind && JSON.stringify(arrivalBaseline.viewport) === JSON.stringify(report.viewport) &&
        Object.keys(arrivalBaseline.sourceCoverage || {}).length === 5 && failed(visible) === 'ownership' && failed(b) === 'ownership' &&
        JSON.stringify(d.ancestry.map((n) => [n.tag, n.cls])) === JSON.stringify(bd.ancestry.map((n) => [n.tag, n.cls])) &&
        Math.abs(d.control.width - bd.control.width) < .1 && Math.abs(d.control.height - bd.control.height) < .1 &&
        Math.abs((d.control.top - d.head.rect.top) - (bd.control.top - bd.head.rect.top)) < .1 &&
        Math.abs((d.targetOffsetObserved - bd.targetOffsetObserved) - (parseFloat(d.head.styleTop) - parseFloat(bd.head.styleTop))) < .1 &&
        Math.abs(lag(initial) - 44) < .1 && Math.abs(lag(baseInitial) - 44) < .1 &&
        Math.abs((parseFloat(d.head.styleTop) - parseFloat(bd.head.styleTop)) - ((parseFloat(d.railInset) || 0) - (parseFloat(bd.railInset) || 0))) < .1;
      const classification = { assertion: failure.message, candidateChecks: checks, baselineChecks: b && arrivalChecks(b), equivalent: !!equivalent,
        verdict: equivalent ? 'known-baseline-failure' : 'regression-or-unclassified', baseline: arrivalBaseline,
        attributionLimit: 'Only matching stale-capsule-offset ownership is classified; every other predicate remains required.' };
      fs.writeFileSync(path.join(dir, 'history-arrival-comparison.json'), JSON.stringify(classification, null, 2));
      measure('history-arrival-classification', { verdict: classification.verdict, candidateChecks: checks, equivalent: !!equivalent });
      if (!equivalent) throw failure;
      (ctx.knownBaselineFailures ||= []).push(classification);
    }
    if (ctx.args.case === 'arrival' || ctx.pinnedArrivalOnly) {
      report.omissions.push('Focused arrival case excludes subsequent late-height, collapse and live-arrival assertions.');
      return;
    }
    const late = await page.evaluate((id) => {
      const entry = document.getElementById(id).closest('.wb-entry');
      let next = entry.nextElementSibling;
      while (next && !next.matches('.wb-entry.panel')) next = next.nextElementSibling;
      if (!next) throw new Error('need a panel payload below the deep-link target');
      window.wbPanel.setOpen(next.querySelector('.entry-panel'), true);
      return next.id;
    }, target);
    await sleep(100);
    await page.evaluate((id) => window.__bh.startSampler([id]), target);
    const arrivals = [];
    for (const px of [240, 180]) {
      const before = await page.evaluate(() => ({ t: performance.now(), keep: !!window.__bh.keeping(),
        target: window.__bh.history()._wbHistoryTarget?.id }));
      assert(before.keep && before.target === target, 'deep-link height report did not arrive during the open navigation session');
      if (arrivals.length) assert(before.t - arrivals.at(-1).t <= 300, 'deep-link height reports were more than 300ms apart');
      await growEntry(page, late, px);
      const after = await page.evaluate(() => ({ t: performance.now(), keep: !!window.__bh.keeping(), target: window.__bh.history()._wbHistoryTarget?.id }));
      // Actual arrival lies between before/after. This conservative upper
      // bound proves the reports themselves, not just our calls, are <=300ms.
      if (arrivals.length) assert(after.t - arrivals.at(-1).t <= 300, 'actual deep-link report spacing could exceed 300ms');
      assert(after.keep && after.target === target, 'navigation session ended while the height report was arriving');
      arrivals.push({ ...before, px, after });
      await sleep(150);
    }
    stable('deep-link-late-heights', await page.evaluate(() => window.__bh.stopSampler()), [target]);
    measure('deep-link-open-session-reports', { arrivals, gapsMs: arrivals.slice(1).map((r, i) => r.t - arrivals[i].t) });

    // Quiet/cap/user end is the existing shared helper's authority. A later
    // report may move the target, but must not resurrect navigation or raise
    // its clip. Wait for actual end, never infer it from a fixed sleep.
    await page.waitForFunction(() => !window.__bh.keeping() && window.__bh.history()._wbHistoryTarget === null, null, { timeout: 6000 });
    const ended = await page.evaluate((id) => ({ steps: window.__bh.historyState().steps,
      y: document.getElementById(id).getBoundingClientRect().top }), target);
    await page.evaluate((id) => window.__bh.startSampler([id]), target);
    await growEntry(page, late, 600);
    await sleep(200);
    const postEnd = await page.evaluate((id) => ({ steps: window.__bh.historyState().steps,
      target: window.__bh.history()._wbHistoryTarget, keep: !!window.__bh.keeping(),
      y: document.getElementById(id).getBoundingClientRect().top,
      samples: window.__bh.stopSampler() }), target);
    fs.writeFileSync(path.join(dir, 'deep-link-post-end.json'), JSON.stringify(postEnd.samples, null, 2));
    measure('deep-link-post-end', { before: ended, steps: postEnd.steps, target: postEnd.target, keep: postEnd.keep,
      dyAllowed: postEnd.y - ended.y });
    assert(postEnd.steps === ended.steps && postEnd.target === null && !postEnd.keep && postEnd.samples.filter((s) => s.y).every((s) =>
      !s.keep && s.history.steps === ended.steps && s.history.target === null),
      'post-session height report re-revealed, re-armed or resurrected navigation');

    // The deep-linked card has now really been in view: its next complete
    // exit must collapse, preserving folds, just like a manually expanded card.
    await page.evaluate(() => {
      const bh = window.__bh, s = bh.scroller(), topic = bh.history().closest('.topic');
      bh.deepFolds = bh.historyState().folds;
      s.scrollTop += topic.getBoundingClientRect().bottom - bh.viewTop(s) + 20;
    });
    await page.waitForFunction(() => window.__bh.history()._wbHistorySteps === 1, null, { timeout: 3000 });
    const deepCollapse = await page.evaluate(() => ({ steps: window.__bh.historyState().steps,
      preserved: JSON.stringify(window.__bh.deepFolds) === JSON.stringify(window.__bh.historyState().folds) }));
    measure('deep-link-in-to-out-collapse', deepCollapse);
    assert(deepCollapse.preserved, 'deep-link collapse changed disclosure choices');

    // Deep-link materialization exhausted the embedded pages. A collapsed
    // history still needs its button; repeated clicks add older panel chunks
    // until all content fits, at which point the button must hide.
    await page.evaluate(() => window.__bh.positionHistory());
    await waitQuiet(page);
    const exhausted = await page.evaluate(() => window.__bh.historyState());
    assert(exhausted.pages === 0 && exhausted.button && exhausted.includedRows < exhausted.rows && exhausted.excludedRows > 0, 'exhausted pages hid the button while excluded whole entries remained');
    let fitted = exhausted, controlClicks = 0;
    while (fitted.button && controlClicks < 100) {
      const before = fitted;
      await page.evaluate(() => window.__bh.history().querySelector('.history-older').click());
      await sleep(20);
      fitted = await page.evaluate(() => window.__bh.historyState());
      assert(fitted.pages === 0 && fitted.steps === before.steps + 1, 'exhausted-page click changed more than the clip step');
      controlClicks++;
    }
    measure('exhausted-controls', { clicks: controlClicks, steps: fitted.steps, live: fitted.live, button: fitted.button });
    const exhaustedGeometry = await page.evaluate(() => {
      const bh = window.__bh, h = bh.history(), live = h.querySelector('.history-live'), clip = h.querySelector('.history-clip');
      const boundary = document.getElementById(h._wbHistoryChunks.at(-1)), cr = clip.getBoundingClientRect(), lr = live.getBoundingClientRect(), br = boundary.getBoundingClientRect();
      return { boundary: boundary.id, first: live.querySelector('.wb-entry').id,
        boundaryTop: br.top, boundaryBottom: br.bottom, clipTop: cr.top, clipBottom: cr.bottom,
        liveBottom: lr.bottom, leadingMargin: br.top - lr.top, clipScrollTop: clip.scrollTop };
    });
    measure('exhausted-boundary', exhaustedGeometry);
    assert(fitted.pages === 0 && !fitted.button && fitted.includedRows === fitted.rows &&
      exhaustedGeometry.boundary === exhaustedGeometry.first && exhaustedGeometry.boundaryTop >= exhaustedGeometry.clipTop - 1 &&
      exhaustedGeometry.boundaryBottom <= exhaustedGeometry.clipBottom + 1 &&
      Math.abs(exhaustedGeometry.liveBottom - exhaustedGeometry.clipBottom) <= 1 && exhaustedGeometry.clipScrollTop === 0,
      'exhausted history did not expose every entry at the exact first-entry boundary');

    // Return to the latest window through a real viewport exit. Then append
    // one cloned, rendered system-event chip as a faithful live-arrival HTML
    // fixture: no copied stream helpers or fabricated CSS, on either host.
    await page.evaluate(() => {
      const bh = window.__bh, s = bh.scroller();
      s.scrollTop += bh.history().closest('.topic').getBoundingClientRect().bottom - bh.viewTop(s) + 20;
    });
    await page.waitForFunction(() => window.__bh.history()._wbHistorySteps === 1, null, { timeout: 3000 });
    await page.evaluate(() => window.__bh.positionHistory());
    await waitQuiet(page);
    const arrivalBefore = await page.evaluate(() => {
      const bh = window.__bh, h = bh.history(), live = h.querySelector('.history-live'), before = bh.historyState();
      const src = Array.from(live.children).find((n) => n.matches('.system-run'));
      if (!src) throw new Error('no rendered system event for the arrival fixture');
      const chip = src.cloneNode(true), entry = chip.querySelector('.wb-entry'), old = entry.id;
      chip.innerHTML = chip.innerHTML.replaceAll(old, 'e999001');
      chip.dataset.key = 'system:e999001'; chip.dataset.historyAnchor = 'e999001'; chip.open = false;
      chip.removeAttribute('data-wb-history-before'); // a fresh server row has no private prefix marker
      chip.querySelector('.entry-text').textContent = 'Live arrival fixture';
      chip.id = 'bh-live-chip'; live.appendChild(chip);
      return before;
    });
    await sleep(100);
    const arrival = await page.evaluate(() => {
      const bh = window.__bh, h = bh.history(), clip = h.querySelector('.history-clip').getBoundingClientRect(), chip = document.getElementById('bh-live-chip');
      return { ...bh.historyState(), newestAtBottom: Math.abs(chip.getBoundingClientRect().bottom - clip.bottom) <= 1 };
    });
    measure('live-arrival-fixture', { stepsBefore: arrivalBefore.steps, stepsAfter: arrival.steps,
      rowsAdded: arrival.rows - arrivalBefore.rows, newestAtBottom: arrival.newestAtBottom, clipScrollTop: arrival.scrollTop });
    assert(arrival.steps === arrivalBefore.steps && arrival.rows === arrivalBefore.rows + 1 && arrival.newestAtBottom && arrival.scrollTop === 0,
      'live arrival did not stay at the bottom of an unchanged clip');
    const observerErrors = await page.evaluate(() => window.__bh.observerErrors);
    assert(observerErrors.length === 0, `native ResizeObserver loop errors: ${observerErrors.join(' | ')}`);
  } catch (e) {
    report.failure = e.message;
    report.omissions.push('Stopped at the recorded failure; subsequent checks in the scenario were not run.');
    throw e;
  } finally {
    report.errors = ctx.errors; report.failures = ctx.failures;
    report.native = await page.evaluate(() => ({ observerErrors: window.__bh.observerErrors,
      observerErrorDetails: window.__bh.observerErrorDetails })).catch(() => null);
    fs.writeFileSync(path.join(dir, 'measurements.json'), JSON.stringify(report, null, 2));
    log(`history artifacts: ${dir}`);
  }
}

export { arrivalChecks, runHistoryNavigation };
