import { assert, assertChanged, growFrame, sleep, waitQuiet } from "./helpers.mjs";

// History probes use the real host's wbHistory, event delegation, DOM and
// styles. Only payload height arrival and stream updates are synthetic.
const HISTORY_PAGE = () => {
  const bh = window.__bh;
  bh.samplePostPaint = true;
  bh.history = (name = 'HISTORY') => Array.from(document.querySelectorAll('.wb-history')).find((h) => h.dataset.history === name);
  bh.historyState = (name = 'HISTORY') => {
    const h = bh.history(name), live = h.querySelector('.history-live'), clip = h.querySelector('.history-clip');
    const r = clip.getBoundingClientRect();
    const panels = Array.from(live.querySelectorAll(':scope > .wb-entry.panel'));
    const entries = Array.from(live.querySelectorAll('.wb-entry:not(.historical)'));
    return { includedRows: entries.length - entries.findIndex((e) => e.id === h._wbHistoryChunks.at(-1)), steps: h._wbHistorySteps, chunks: h._wbHistoryChunks.slice(), pending: !!h._wbHistoryPending,
      visiblePanels: panels.filter((p) => p.getBoundingClientRect().height > 0).length,
      excludedRows: live.querySelectorAll(':scope > [data-wb-history-before]').length,
      whole: Array.from(live.children).filter((n) => n.getBoundingClientRect().height > 0).every((n) => {
        const b = n.getBoundingClientRect(); return b.top >= r.top - 1 && b.bottom <= r.bottom + 1;
      }),
      fade: getComputedStyle(clip, '::after').content,
      pages: h.querySelectorAll('template[data-history-page]').length,
      rows: live.querySelectorAll('.wb-entry').length, live: live.scrollHeight, height: r.height,
      top: r.top, bottom: r.bottom, scrollTop: clip.scrollTop,
      maxHeight: getComputedStyle(clip).maxHeight, overflow: getComputedStyle(h).overflowY,
      button: !h.querySelector('.history-older').hidden,
      latest: Array.from(live.children).filter((n) => n.matches('.wb-entry')).at(-1)?.id,
      folds: Array.from(live.querySelectorAll('details[data-key], div.entry-panel[data-key]')).map((d) => [d.dataset.key, d.tagName === 'DETAILS' ? d.open : d.hasAttribute('data-open')]) };
  };
  bh.arrivalProbe = (id) => {
    const h = bh.history(), topic = h.closest('.topic'), head = topic.querySelector('.tophead'), s = bh.scroller();
    const node = id && document.getElementById(id), control = node && (node.querySelector(':scope > .entry-panel-head, summary') || node);
    const rect = (n) => n && n.getBoundingClientRect().toJSON();
    const cr = rect(control), x = cr && (cr.left + cr.right) / 2, y = cr && (cr.top + cr.bottom) / 2;
    let owner = cr && document.elementFromPoint(x, y), ancestry = [];
    for (let p = owner; p && ancestry.length < 7; p = p.parentElement) ancestry.push({ tag: p.tagName, id: p.id, cls: p.className });
    const hs = getComputedStyle(head), keep = bh.keeping(), column = document.querySelector('#bcol');
    return { id, target: rect(node), control: cr, point: { x, y }, ancestry,
      head: { rect: rect(head), position: hs.position, styleTop: hs.top, railTop: hs.getPropertyValue('--wb-rail-top'), height: head.offsetHeight },
      computedNavigateOffset: 12 + (hs.position === 'sticky' ? (parseFloat(hs.top) || 0) + head.offsetHeight : 0),
      face: rect(document.querySelector('.board-toolbar-face')), toolbar: rect(document.querySelector('.board-toolbar')),
      floating: document.querySelector('.board-toolbar')?.hasAttribute('data-floating'),
      railInset: column ? getComputedStyle(column).getPropertyValue('--wb-rail-inset') : null, padding: getComputedStyle(s).scrollPaddingTop,
      keeping: !!keep, targetOffsetObserved: node && node.getBoundingClientRect().top - bh.viewTop(s), scrollTop: s.scrollTop };
  };
  // The clip lands 100px below the view top, but never so low that HISTORY's
  // own top drops into view: a sliver of the preceding topic left in view
  // would anchor the view, so its growth (and HISTORY's) could push HISTORY
  // out. The clip's offset within its topic follows the history header.
  bh.positionHistory = () => {
    const s = bh.scroller(), h = bh.history(), r = h.querySelector('.history-clip').getBoundingClientRect();
    const head = r.top - h.closest('.topic').getBoundingClientRect().top;
    s.scrollTop += r.top - bh.viewTop(s) - Math.min(100, head);
  };
};

async function growEntry(page, id, px) {
  await page.evaluate(([id, px]) => window.__bh.mark(`late payload height (${id} +${px}px)`), [id, px]);
  const excluded = await page.evaluate(([id, px]) => {
    const entry = document.getElementById(id);
    if (!entry?.closest('[data-wb-history-before]')) return false;
    const body = entry.querySelector('.entry-body');
    if (!body || entry.getBoundingClientRect().height !== 0) throw new Error('excluded whole-entry growth fixture is not actually hidden');
    body.style.paddingBottom = (parseFloat(getComputedStyle(body).paddingBottom) + px) + 'px';
    if (entry.getBoundingClientRect().height !== 0) throw new Error('excluded payload growth leaked a partial entry');
    return true;
  }, [id, px]);
  if (excluded) return; // no rendered height can arrive from a display:none prefix
  const selector = `#${id} .entry-body iframe.doc-frame`;
  const framed = await page.locator(selector).count();
  if (framed) return growFrame(page, id, px, selector);
  // The true standalone renderer deliberately has no doc-frame iframes.
  // Grow its actual inline payload, giving ResizeObserver the same late
  // layout change; do not substitute dashboard markup for the full file.
  const delta = await page.evaluate(([id, px]) => {
    const body = document.querySelector(`#${id} .entry-body`);
    if (!body) throw new Error(`no entry body for ${id}`);
    const before = body.getBoundingClientRect().height;
    // Padding simulates payload growth without changing paragraph margin
    // collapse (an appended sibling would add a second, unrelated delta).
    body.style.paddingBottom = (parseFloat(getComputedStyle(body).paddingBottom) + px) + 'px';
    return body.getBoundingClientRect().height - before;
  }, [id, px]);
  assert(Math.abs(delta - px) <= 1, `${id}'s inline payload grew ${delta}px, expected ${px}px`);
}


async function runHistoryCards({ page, kind, width, measure, stable, capture }) {
  await page.evaluate(() => window.__bh.positionHistory());
  await waitQuiet(page);
  const first = await page.evaluate(() => window.__bh.historyState());
  measure('initial', first);
  assert(first.steps === 1 && !first.pending && first.visiblePanels >= 1 && first.visiblePanels <= 3 &&
    (first.height <= 1000 || first.visiblePanels === 1), `invalid first panel chunk: ${JSON.stringify(first)}`);
  assert(first.pages >= 2 && first.rows === 50, 'need 50 live entries and at least two inert older pages');
  assert(first.overflow !== 'auto' && first.overflow !== 'scroll' && first.scrollTop === 0 && first.maxHeight === 'none' && first.whole && (first.fade === 'none' || first.fade === 'normal'), 'history must show whole entries without an inner scroll, height clip or fade');
  await capture('before-load-more');

  // Watch the oldest intersecting row and the newest row through a real
  // button click. No Playwright auto-scroll is allowed to move the anchor.
  const ids = await page.evaluate(() => {
    const h = window.__bh.history(), clip = h.querySelector('.history-clip').getBoundingClientRect();
    const entries = Array.from(h.querySelectorAll('.history-live > .wb-entry'));
    return [entries.find((e) => e.getBoundingClientRect().bottom > clip.top).id, entries.at(-1).id];
  });
  await page.evaluate((ids) => window.__bh.startSampler(ids), ids);
  const click = await page.evaluate(() => {
    const bh = window.__bh, before = bh.historyState();
    bh.history().querySelector('.history-older').click();
    return { before, after: bh.historyState() };
  });
  await sleep(180);
  await capture('after-load-more');
  stable('expand-anchor', await page.evaluate(() => window.__bh.stopSampler()), ids);
  assert(click.after.steps === 2 && click.after.chunks[0] === first.chunks[0] && click.after.height > first.height,
    'load-more did not preserve the first boundary and add an older chunk');
  assert(click.before.pages - click.after.pages <= 1, 'one click synchronously loaded more than one page');

  // Add successive panel chunks until an embedded page is needed. Record
  // the synchronous boundary separately from ResizeObserver's later work.
  const paging = [];
  for (let i = 0; i < 20; i++) {
    const r = await page.evaluate(() => {
      const bh = window.__bh, before = bh.historyState();
      bh.history().querySelector('.history-older').click();
      return { before, after: bh.historyState() };
    });
    paging.push(r);
    assert(r.before.pages - r.after.pages <= 1, 'one click synchronously loaded multiple pages');
    assert(r.after.chunks.slice(0, -1).join() === r.before.chunks.join(), 'expansion recut an existing chunk');
    assert(r.after.steps === r.before.steps + 1, 'clip did not step by one');
    await sleep(100);
    r.settled = await page.evaluate(() => window.__bh.historyState());
    assert(!r.settled.pending && r.settled.chunks.slice(0, -1).join() === r.before.chunks.join(), 'late layout recut a finalized chunk');
    if (r.after.pages < r.before.pages) break;
  }
  measure('paging', { clicks: paging.map((r) => ({ steps: r.after.steps, pagesBefore: r.before.pages, pagesSync: r.after.pages, pagesAfterResize: r.settled.pages, liveBefore: r.before.live })) });
  assert(paging.some((r) => r.after.pages < r.before.pages), 'no embedded page was materialized');

  // An excluded whole payload remains excluded through payload growth,
  // before and after keep's quiet window. Its rendered height is zero;
  // genuine visible inline/frame height arrivals are covered below.
  const older = await page.evaluate(() => {
    const entries = Array.from(window.__bh.history().querySelectorAll('.history-live > .wb-entry'));
    const d = entries[0].querySelector('details, .entry-panel');
    if (d.tagName === 'DETAILS') d.open = true; else window.wbPanel.setOpen(d, true);
    return entries[0].id;
  });
  await sleep(150);
  await page.evaluate((id) => window.__bh.startSampler([id]), first.latest);
  await growEntry(page, older, 240);
  await sleep(750);
  await growEntry(page, older, 180);
  await sleep(200);
  stable('latest-late-heights', await page.evaluate(() => window.__bh.stopSampler()), [first.latest]);

  if (kind !== 'standalone') {
    // Expansion and the existing swap compensation must use the SAME
    // handle, not merely two sessions that happen to produce equal y.
    await waitQuiet(page);
    const res = await page.evaluate(async () => {
      const bh = window.__bh;
      const above = bh.layout().filter((t) => t.where === 'above' && t.name !== 'HISTORY');
      const name = above[0]?.name || bh.topics().find((n) => n.dataset.topic !== 'HISTORY').dataset.topic;
      const before = bh.historyState(), r = await bh.update(['HISTORY', name]);
      const swap = bh.keeping();
      bh.history().querySelector('.history-older').click();
      return { name, r, same: !!swap && swap === bh.keeping(), before, after: bh.historyState() };
    });
    assertChanged(res.r, ['HISTORY', res.name]);
    measure('expanded-swap-overlap', { sameSession: res.same, stepsBefore: res.before.steps, stepsAfter: res.after.steps, rowsBefore: res.before.rows, rowsAfter: res.after.rows });
    assert(res.same, 'history expansion did not merge into the existing swap keep session');
    assert(res.after.steps === res.before.steps + 1 && res.after.rows >= res.before.rows, 'swap lost expanded history');
    await waitQuiet(page);
  }

  // A fully out card collapses once it has been in view. Its materialized
  // entries and disclosure choices must survive; the next visible topic
  // must not jump when the card above it shrinks.
  await page.evaluate(() => window.__bh.positionHistory());
  await waitQuiet(page);
  const collapseProbe = await page.evaluate(() => {
    const bh = window.__bh, h = bh.history(), topic = h.closest('.topic'), s = bh.scroller();
    const next = bh.topics()[bh.topics().indexOf(topic) + 1];
    if (!next) throw new Error('need a topic below HISTORY');
    const before = bh.historyState();
    s.scrollTop += topic.getBoundingClientRect().bottom - bh.viewTop(s) + 20;
    bh.startSampler([next.dataset.topic]);
    return { name: next.dataset.topic, before };
  });
  await page.waitForFunction(() => window.__bh.history()._wbHistorySteps === 1, null, { timeout: 3000 });
  await sleep(160);
  stable('collapse-anchor', await page.evaluate(() => window.__bh.stopSampler()), [collapseProbe.name]);
  const collapsed = await page.evaluate(() => window.__bh.historyState());
  measure('collapsed', collapsed);
  assert(collapsed.rows === collapseProbe.before.rows && collapsed.pages === collapseProbe.before.pages, 'collapse discarded materialized history');
  assert(JSON.stringify(collapsed.folds) === JSON.stringify(collapseProbe.before.folds), 'collapse changed open/closed folds');

  // Dedicated fully-above expansion: unlike the first visible-clip click,
  // this button is deliberately clicked while its whole card is out above.
  const aboveExpansion = await page.evaluate((name) => {
    const bh = window.__bh, topic = bh.history().closest('.topic');
    const above = topic.getBoundingClientRect().bottom <= bh.viewTop(bh.scroller());
    bh.startSampler([name]);
    bh.history().querySelector('.history-older').click();
    return { above, steps: bh.historyState().steps };
  }, collapseProbe.name);
  assert(aboveExpansion.above && aboveExpansion.steps === 2, 'fully-above expansion fixture was not above or did not expand');
  await sleep(160);
  stable('fully-above-expansion', await page.evaluate(() => window.__bh.stopSampler()), [collapseProbe.name]);

  // Arm by showing the expanded card, then scroll the other way until it
  // is fully BELOW. A tall real preceding payload supplies scroll range;
  // shrinking a card below must not move that visible preceding topic.
  await page.evaluate(() => window.__bh.positionHistory());
  await page.waitForFunction(() => window.wbHistory.seen(window.__bh.history().closest('.topic'), '0px')?.visible, null, { timeout: 2000 });
  const prior = await page.evaluate(() => {
    const bh = window.__bh, topics = bh.topics();
    return topics[topics.indexOf(bh.history().closest('.topic')) - 1]?.dataset.topic;
  });
  assert(prior, 'need a topic before HISTORY for the below-collapse probe');
  if (kind !== 'standalone') await growFrame(page, prior, 1000);
  else await page.evaluate((name) => {
    const body = window.__bh.section(name).querySelector('.tdoc > .doc-body, .history-live');
    if (!body) throw new Error('preceding topic has no inline body or log payload');
    body.style.paddingBottom = (parseFloat(getComputedStyle(body).paddingBottom) + 1000) + 'px';
  }, prior);
  await waitQuiet(page);
  const belowCollapse = await page.evaluate((name) => {
    const bh = window.__bh, topic = bh.history().closest('.topic'), s = bh.scroller();
    const before = bh.historyState();
    s.scrollTop += topic.getBoundingClientRect().top - bh.viewBottom(s) - 40;
    bh.startSampler([name]);
    return { below: topic.getBoundingClientRect().top >= bh.viewBottom(s), before };
  }, prior);
  measure('below-collapse-start', belowCollapse);
  assert(belowCollapse.below && belowCollapse.before.steps === 2, 'below-collapse fixture was not expanded below the viewport');
  await page.waitForFunction(() => window.__bh.history()._wbHistorySteps === 1, null, { timeout: 3000 });
  await sleep(160);
  stable('below-viewport-collapse', await page.evaluate(() => window.__bh.stopSampler()), [prior]);
  const belowAfter = await page.evaluate(() => window.__bh.historyState());
  assert(belowAfter.rows === belowCollapse.before.rows && JSON.stringify(belowAfter.folds) === JSON.stringify(belowCollapse.before.folds),
    'below collapse lost rows or disclosure choices');

  if (kind !== 'standalone') await runPinnedSetup({ page, kind, width, measure });
}

// Shared by the full history scenario and the comparable A/B arrival probe.
// No TASK3-only whole-entry/count precheck belongs in this host setup.
async function runPinnedSetup({ page, kind, width, measure }) {
    assert(kind !== 'standalone' && width >= 1600, 'history dashboard pinned-column check requires --width 1800');
    await page.evaluate(() => {
      const bh = window.__bh, topic = bh.history().closest('.topic');
      // A single panel chunk may fit the column. Pin a tall peer as well,
      // so #bpins is already an overflowing scroller BEFORE keep chooses
      // the anchor's scroller (not only after the expansion).
      const peer = bh.topics().find((n) => n !== topic && n.querySelector('iframe.doc-frame'));
      if (!peer) throw new Error('need a tall peer for the pinned-column probe');
      bh.pinPeer = peer.dataset.topic;
      peer.querySelector('.tpin').click(); topic.querySelector('.tpin').click();
    });
    await page.waitForFunction(() => {
      const bh = window.__bh, pins = bh.history().closest('#bpins');
      return pins && document.documentElement.hasAttribute('data-pincol') && pins.scrollHeight > pins.clientHeight;
    }, null, { timeout: 3000 });
    await page.evaluate(() => { window.__bh.focus = window.__bh.history(); window.__bh.positionHistory(); });
    await waitQuiet(page);
    const pin = await page.evaluate(() => {
      const bh = window.__bh, h = bh.history(), s = bh.scroller(), before = bh.historyState();
      h.querySelector('.history-older').click();
      return { scroller: s.id, sameScroller: window.wbHistory.keeping(s)?.scroller === s, before: before.steps, after: bh.historyState().steps };
    });
    measure('pinned-column', pin);
    assert(pin.scroller === 'bpins' && pin.sameScroller && pin.after === pin.before + 1, 'pinned topic expansion did not keep in #bpins');
    await page.evaluate(() => {
      const bh = window.__bh;
      bh.history().closest('.topic').querySelector('.tpin').click();
      bh.section(bh.pinPeer).querySelector('.tpin').click(); bh.focus = null;
    });
    await waitQuiet(page);
}

export { HISTORY_PAGE, growEntry, runHistoryCards, runPinnedSetup };
