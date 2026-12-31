// args: base-url ids-json [shots-dir]. The paired reply card: header
// disclosure, the reply band that stays visible when folded, full-width
// placement, header tools, body mount on expand, re:#pN chips that scroll
// and flash without unfolding, the inert pending chip, unpaired panels, and
// #eR arrival on the band, eager and lazy, dark and light.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2], ids = JSON.parse(process.argv[3]), shots = process.argv[4] || '';
const topic = '.topic[data-topic="pair"]';
const errors = [];
async function shot(p, sel, name) {
  if (!shots) return;
  await p.mouse.move(0, 0); // no hover tint in a capture
  await p.locator(sel).first().screenshot({ path: path.join(shots, name + '.png') });
}
async function open(p, route, theme) {
  await p.goto(base + route);
  await p.evaluate(theme => {
    document.documentElement.setAttribute('data-theme', theme);
    // The dashboard mounts body frames once their disclosure is open and
    // sizes them from their messages, answering each with the pinned theme;
    // the paired card opens by data-open.
    function closed(n) { return n.tagName === 'DETAILS' ? !n.open : n.hasAttribute('hidden'); }
    function mount(root) {
      root.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        for (let n = p.parentElement; n; n = n.parentElement) if (closed(n)) return;
        const f = document.createElement('iframe');
        for (const a of p.attributes) if (a.name !== 'data-sandbox') f.setAttribute(a.name, a.value);
        f.setAttribute('sandbox', p.dataset.sandbox);
        f.srcdoc = p.dataset.srcdoc;
        p.replaceWith(f);
      });
    }
    const previous = window.wbBindBoard;
    window.wbBindBoard = root => { previous(root); mount(root); };
    document.addEventListener('toggle', e => { if (e.target.open || e.target.hasAttribute('data-open')) mount(e.target); }, true);
    window.addEventListener('message', e => {
      if (!e.data || e.data.wbDoc !== 'height') return;
      const f = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === e.source);
      if (f) f.style.height = e.data.height + 'px';
      if (f) e.source.postMessage({ wbDoc: 'theme', docKey: e.data.docKey, theme }, '*');
    });
    mount(document);
    // The dashboard owns fragment routing; exercise its shared loader here.
    document.addEventListener('click', e => {
      const a = e.target.closest('a[href^="#"]');
      if (!a || e.defaultPrevented) return;
      const id = a.getAttribute('href').slice(1);
      if (!/^(?:e|p)[1-9][0-9]*$/.test(id)) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      window.wbHistory.loadTarget(document, id);
    }, true);
  }, theme);
  await p.waitForTimeout(400);
}
async function loadAll(p) {
  for (let i = 0; i < 20; i++) {
    const up = p.locator(`${topic} .history-gap [data-load="up"]:not([hidden])`);
    if (!await up.count()) return;
    await up.first().click();
    await p.waitForTimeout(150);
  }
  assert.fail('history gaps never finished loading');
}
async function tab(b, width, theme) {
  const p = await b.newPage({ viewport: { width, height: 900 }, colorScheme: theme });
  p.on('pageerror', e => errors.push(e.message));
  return p;
}
// The card's observable state; a missing card reads as absent.
const card = (p, id) => p.evaluate(id => {
  const a = document.getElementById(id), d = a && a.querySelector(':scope > .entry-panel');
  if (!d) return null;
  const r = d.getBoundingClientRect(), live = d.closest('.history-live').getBoundingClientRect();
  const head = d.querySelector(':scope > .entry-panel-head'), body = d.querySelector(':scope > .entry-body');
  const band = d.querySelector(':scope > .wb-pair-reply'), bandRect = band && band.getBoundingClientRect();
  return {
    tag: d.tagName, paired: a.classList.contains('wb-paired-b'), open: window.wbPanel.isOpen(d),
    expanded: head && head.getAttribute('aria-expanded'), chevron: d.querySelector(':scope > .entry-panel-tools > .pchev')?.getAttribute('aria-expanded'), hidden: body ? body.hidden : null,
    bodyHeight: body ? body.getBoundingClientRect().height : null,
    band: bandRect ? { height: bandRect.height, display: getComputedStyle(band).display } : null,
    flash: d.classList.contains('flash'), inView: r.top >= 0 && r.top < innerHeight,
    notes: [...d.querySelectorAll(':scope > .pfprev, :scope > .pfoldnote')].filter(n => n.getBoundingClientRect().height > 0).length,
    left: r.left - live.left, width: r.width - live.width,
  };
}, id);
const clearFlash = p => p.evaluate(() => document.querySelectorAll('.flash').forEach(n => n.classList.remove('flash')));
const scrollTop = p => p.evaluate(() => { scrollTo(0, 0); document.querySelectorAll('.wb-history, .history-live').forEach(n => { n.scrollTop = 0; }); });
async function assertPairedNoteHeaderRow(p, ids, tag) {
  const inset = p.viewportSize().width <= 560 ? 10 : 14;
  const longNote = 'Long paired panel note '.repeat(10).trim();
  const cases = [
    { name: 'open', id: ids.v2, open: true },
    { name: 'folded', id: ids.v2, open: false },
    { name: 'msg', id: ids.msg, open: null },
  ];
  for (const tc of cases) {
    if (tc.open !== null) {
      await p.evaluate(([id, wantOpen]) => {
        const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
        window.wbPanel.setOpen(panel, wantOpen);
      }, [tc.id, tc.open]);
    }
    const emptyGeo = await p.evaluate(id => {
      const a = document.getElementById(id);
      const panel = a.querySelector(':scope > .entry-panel');
      const head = panel.querySelector(':scope > .entry-panel-head');
      const tools = panel.querySelector(':scope > .entry-panel-tools');
      const slot = panel.querySelector(':scope > [data-panel-note-slot]');
      const recap = head.querySelector('.entry-recap');
      const band = panel.querySelector(':scope > .wb-pair-reply');
      const h = head.getBoundingClientRect(), t = tools.getBoundingClientRect();
      const s = slot.getBoundingClientRect(), b = band.getBoundingClientRect();
      return {
        slotParent: slot.parentElement === panel,
        slotAfterTools: tools.nextElementSibling === slot,
        slotBeforeBand: slot.nextElementSibling === band,
        slotInTools: !!tools.querySelector('[data-panel-note-slot]'),
        slotDisplay: getComputedStyle(slot).display,
        slotHeight: s.height,
        bandTopDelta: b.top - Math.max(h.bottom, t.bottom),
        recapWidth: recap.getBoundingClientRect().width,
        bpcKey: slot.getAttribute('data-bpc-key'),
      };
    }, tc.id);
    assert.equal(emptyGeo.slotParent, true, `${tag} ${tc.name}: slot is direct child of .entry-panel`);
    assert.equal(emptyGeo.slotAfterTools && emptyGeo.slotBeforeBand, true, `${tag} ${tc.name}: slot sits between tools and band`);
    assert.equal(emptyGeo.slotInTools, false, `${tag} ${tc.name}: slot is outside .entry-panel-tools`);
    assert.equal(emptyGeo.slotDisplay, 'none', `${tag} ${tc.name}: empty slot is display:none`);
    assert.equal(emptyGeo.slotHeight, 0, `${tag} ${tc.name}: empty slot has zero height`);
    assert(Math.abs(emptyGeo.bandTopDelta - inset) <= 1, `${tag} ${tc.name}: empty slot preserves the reply inset (${emptyGeo.bandTopDelta})`);
    assert(emptyGeo.bpcKey && emptyGeo.bpcKey.startsWith('panel:pair:'), `${tag} ${tc.name}: form.js bound data-bpc-key (${emptyGeo.bpcKey})`);

    await p.evaluate(([id, text]) => {
      const a = document.getElementById(id);
      const slot = a.querySelector('[data-panel-note-slot]');
      const key = slot.getAttribute('data-bpc-key');
      window.BoardPopupComposer.shared().close('paired-note-fixture');
      window.WsBoardNotes.set(key, { text });
      window.WsBoardNotes.syncPills(document);
    }, [tc.id, longNote]);
    await waitUntil(`${tag} ${tc.name}: header and note slot tint settle`, () => p.evaluate(id => {
      const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
      const head = panel.querySelector(':scope > .entry-panel-head');
      const slot = panel.querySelector(':scope > [data-panel-note-slot]');
      return getComputedStyle(slot).backgroundColor === getComputedStyle(head).backgroundColor;
    }, tc.id));

    const noteGeo = await p.evaluate(id => {
      const a = document.getElementById(id);
      const panel = a.querySelector(':scope > .entry-panel');
      const head = panel.querySelector(':scope > .entry-panel-head');
      const tools = panel.querySelector(':scope > .entry-panel-tools');
      const slot = panel.querySelector(':scope > [data-panel-note-slot]');
      const pill = slot.querySelector('.bpc-pending-pill');
      const recap = head.querySelector('.entry-recap');
      const band = panel.querySelector(':scope > .wb-pair-reply');
      const pr = panel.getBoundingClientRect();
      const h = head.getBoundingClientRect(), t = tools.getBoundingClientRect();
      const s = slot.getBoundingClientRect(), pl = pill.getBoundingClientRect();
      const rc = recap.getBoundingClientRect(), b = band.getBoundingClientRect();
      return {
        panelOverflow: panel.scrollWidth - panel.clientWidth,
        slotOverflow: slot.scrollWidth - slot.clientWidth,
        headRowSame: Math.abs(h.top - t.top) <= 1,
        slotBelowRow1: s.top >= Math.max(h.bottom, t.bottom) - 1,
        bandBelowSlot: b.top >= s.bottom - 1,
        slotFullWidth: Math.abs(s.left - pr.left) <= 4 && Math.abs(s.right - pr.right) <= 2,
        pillLeftAligned: Math.abs(pl.left - rc.left) <= 2,
        pillFits: pl.right <= pr.right + 1,
        recapWidth: rc.width,
        headWidth: h.width,
        pillHeight: pl.height,
        tintMatch: getComputedStyle(slot).backgroundColor === getComputedStyle(head).backgroundColor,
      };
    }, tc.id);
    assert(noteGeo.panelOverflow <= 1, `${tag} ${tc.name}: panel no horizontal overflow (${noteGeo.panelOverflow})`);
    assert(noteGeo.slotOverflow <= 1, `${tag} ${tc.name}: note slot no horizontal overflow (${noteGeo.slotOverflow})`);
    assert.equal(noteGeo.headRowSame, true, `${tag} ${tc.name}: head and tools stay on row 1`);
    assert.equal(noteGeo.slotBelowRow1, true, `${tag} ${tc.name}: note slot sits below row 1`);
    assert.equal(noteGeo.bandBelowSlot, true, `${tag} ${tc.name}: reply band sits below note slot`);
    assert.equal(noteGeo.slotFullWidth, true, `${tag} ${tc.name}: note slot spans full card width (${JSON.stringify(noteGeo)})`);
    assert.equal(noteGeo.pillLeftAligned, true, `${tag} ${tc.name}: note pill aligns under .entry-recap`);
    assert.equal(noteGeo.pillFits, true, `${tag} ${tc.name}: note pill fits inside card`);
    assert(noteGeo.pillHeight > 0, `${tag} ${tc.name}: note pill is visible`);
    assert(Math.abs(noteGeo.recapWidth - emptyGeo.recapWidth) <= 1, `${tag} ${tc.name}: title width preserved (${noteGeo.recapWidth} vs ${emptyGeo.recapWidth})`);
    assert(noteGeo.recapWidth >= noteGeo.headWidth * 0.45, `${tag} ${tc.name}: title width not squeezed (${noteGeo.recapWidth} / ${noteGeo.headWidth})`);
    assert.equal(noteGeo.tintMatch, true, `${tag} ${tc.name}: note slot matches header tint`);

    // Clicking inside the note slot (outside or on the pill) must not toggle disclosure.
    const openBefore = await p.evaluate(id => document.getElementById(id).querySelector(':scope > .entry-panel').hasAttribute('data-open'), tc.id);
    const slotBox = await p.locator(`#${tc.id} > .entry-panel > [data-panel-note-slot]`).boundingBox();
    await p.mouse.click(slotBox.x + 4, slotBox.y + slotBox.height / 2);
    const openAfterSlot = await p.evaluate(id => document.getElementById(id).querySelector(':scope > .entry-panel').hasAttribute('data-open'), tc.id);
    assert.equal(openAfterSlot, openBefore, `${tag} ${tc.name}: clicking note slot area does not toggle panel`);

    await p.locator(`#${tc.id} > .entry-panel > [data-panel-note-slot] .bpc-pending-pill`).click();
    await waitUntil(`${tag} ${tc.name}: popup composer opens`, () => p.evaluate(() => window.BoardPopupComposer.shared().isOpen()));
    const openAfterPill = await p.evaluate(id => document.getElementById(id).querySelector(':scope > .entry-panel').hasAttribute('data-open'), tc.id);
    assert.equal(openAfterPill, openBefore, `${tag} ${tc.name}: clicking note pill does not toggle panel`);
    await p.evaluate(() => window.BoardPopupComposer.shared().close('paired-note-fixture'));

    if (tc.name === 'open') {
      await shot(p, `#${tc.id}`, `pair-long-note-${tag}`);
      if (tag.endsWith('-420')) {
        await p.setViewportSize({ width: 360, height: 900 });
        const narrow360 = await p.evaluate(id => {
          const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
          const head = panel.querySelector(':scope > .entry-panel-head');
          const slot = panel.querySelector(':scope > [data-panel-note-slot]');
          const pill = slot.querySelector('.bpc-pending-pill');
          const band = panel.querySelector(':scope > .wb-pair-reply');
          const pr = panel.getBoundingClientRect(), h = head.getBoundingClientRect();
          const s = slot.getBoundingClientRect(), pl = pill.getBoundingClientRect(), b = band.getBoundingClientRect();
          const rc = head.querySelector('.entry-recap').getBoundingClientRect();
          return {
            overflow: panel.scrollWidth - panel.clientWidth,
            slotBelowRow1: s.top >= h.bottom - 1,
            bandBelowSlot: b.top >= s.bottom - 1,
            pillFits: pl.left >= pr.left && pl.right <= pr.right + 1,
            recapWidth: rc.width,
            headWidth: h.width,
          };
        }, tc.id);
        assert(narrow360.overflow <= 1 && narrow360.slotBelowRow1 && narrow360.bandBelowSlot && narrow360.pillFits && narrow360.recapWidth >= narrow360.headWidth * 0.40, `${tag} 360px narrow: ${JSON.stringify(narrow360)}`);
        await p.setViewportSize({ width: 420, height: 900 });
      }
    }
    await p.evaluate(id => {
      const slot = document.getElementById(id).querySelector('[data-panel-note-slot]');
      const key = slot.getAttribute('data-bpc-key');
      window.WsBoardNotes.set(key, { text: '' });
      window.WsBoardNotes.syncPills(document);
    }, tc.id);
  }

  // Sticky rail with wrapped title (comp > 0) + long note: verify scrollHeight
  // invariance and the same reply inset below the note slot.
  await p.evaluate(([id, text]) => {
    const a = document.getElementById(id);
    const panel = a.querySelector(':scope > .entry-panel');
    window.wbPanel.setOpen(panel, true);
    panel.querySelector(':scope > .entry-body').style.minHeight = '1400px';
    const recap = panel.querySelector('.entry-recap');
    panel._origRecap = recap.textContent;
    recap.textContent = 'Very long wrapped paired panel title that occupies multiple lines when resting at the top of the card before compacting into a single sticky header line';
    let spacer = document.getElementById('wb-test-sticky-spacer');
    if (!spacer) {
      spacer = document.createElement('div');
      spacer.id = 'wb-test-sticky-spacer';
      spacer.style.height = '1800px';
      document.body.append(spacer);
    }
    const key = panel.querySelector('[data-panel-note-slot]').getAttribute('data-bpc-key');
    window.WsBoardNotes.set(key, { text });
    window.WsBoardNotes.syncPills(document);
    if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
  }, [ids.v2, longNote]);

  await waitUntil(`${tag}: rail settled at top`, () => p.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(true))))));
  const restMetrics = await p.evaluate(id => {
    const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
    return {
      scrollHeight: document.scrollingElement.scrollHeight,
      start: panel.parentElement.getBoundingClientRect().top + scrollY,
      headH: panel.closest('section.topic').querySelector('.tophead').offsetHeight,
      recapH: panel.querySelector('.entry-recap').getBoundingClientRect().height,
    };
  }, ids.v2);
  assert(restMetrics.recapH > 26, `${tag}: resting wrapped title spans multiple lines (${restMetrics.recapH})`);

  await p.evaluate(({ start, headH, recapH }) => {
    window.scrollTo({ top: start - headH + Math.max(120, Math.ceil(recapH) + 40), behavior: 'instant' });
  }, restMetrics);
  await waitUntil(`${tag}: paired head sticks with long note`, () => p.evaluate(id => {
    const head = document.getElementById(id).querySelector(':scope > .entry-panel > .entry-panel-head');
    return head.classList.contains('wb-panel-stuck');
  }, ids.v2));
  await p.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

  const stuckMetrics = await p.evaluate(id => {
    const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
    const head = panel.querySelector(':scope > .entry-panel-head');
    const tools = panel.querySelector(':scope > .entry-panel-tools');
    const slot = panel.querySelector(':scope > [data-panel-note-slot]');
    const band = panel.querySelector(':scope > .wb-pair-reply');
    const recap = head.querySelector('.entry-recap');
    const h = head.getBoundingClientRect(), t = tools.getBoundingClientRect();
    const s = slot.getBoundingClientRect(), b = band.getBoundingClientRect();
    return {
      scrollHeight: document.scrollingElement.scrollHeight,
      comp: parseFloat(panel.style.getPropertyValue('--wb-stuck-comp')) || 0,
      slotMarginTop: parseFloat(getComputedStyle(slot).marginTop) || 0,
      bandMarginTop: parseFloat(getComputedStyle(band).marginTop) || 0,
      slotBandGap: b.top - s.bottom,
      sameRow: Math.abs(h.top - t.top) <= 1,
      headPosition: getComputedStyle(head).position,
      toolsPosition: getComputedStyle(tools).position,
      panelOverflow: panel.scrollWidth - panel.clientWidth,
      recapWidth: recap.getBoundingClientRect().width,
      recapEllipsis: getComputedStyle(recap).textOverflow,
      recapNowrap: getComputedStyle(recap).whiteSpace,
    };
  }, ids.v2);
  assert(stuckMetrics.comp > 0, `${tag}: wrapped resting title yields positive sticky compensation (${stuckMetrics.comp})`);
  assert(Math.abs(stuckMetrics.scrollHeight - restMetrics.scrollHeight) <= 1, `${tag}: scrollHeight invariant with long note (${stuckMetrics.scrollHeight} vs ${restMetrics.scrollHeight})`);
  assert(Math.abs(stuckMetrics.slotMarginTop - stuckMetrics.comp) <= 1, `${tag}: note slot takes --wb-stuck-comp (${stuckMetrics.slotMarginTop} vs ${stuckMetrics.comp})`);
  assert.equal(stuckMetrics.bandMarginTop, inset, `${tag}: reply band keeps only its inset when note slot is populated`);
  assert(Math.abs(stuckMetrics.slotBandGap - inset) <= 1, `${tag}: inset between note slot and reply band (${stuckMetrics.slotBandGap})`);
  assert.equal(stuckMetrics.sameRow, true, `${tag}: stuck head and tools stay on row 1`);
  assert.equal(stuckMetrics.headPosition, 'sticky');
  assert.equal(stuckMetrics.toolsPosition, 'sticky');
  assert(stuckMetrics.panelOverflow <= 1, `${tag}: stuck paired panel has no horizontal overflow`);
  assert(stuckMetrics.recapWidth >= 40, `${tag}: stuck title keeps positive width (${stuckMetrics.recapWidth})`);
  assert.equal(stuckMetrics.recapEllipsis, 'ellipsis');
  assert.equal(stuckMetrics.recapNowrap, 'nowrap');
  await shot(p, `#${ids.v2}`, `pair-sticky-long-note-${tag}`);

  await p.evaluate(id => {
    const a = document.getElementById(id);
    const panel = a.querySelector(':scope > .entry-panel');
    if (panel._origRecap) panel.querySelector('.entry-recap').textContent = panel._origRecap;
    const body = panel.querySelector(':scope > .entry-body');
    if (body) body.style.minHeight = '';
    const key = panel.querySelector('[data-panel-note-slot]').getAttribute('data-bpc-key');
    window.WsBoardNotes.set(key, { text: '' });
    window.WsBoardNotes.syncPills(document);
    const spacer = document.getElementById('wb-test-sticky-spacer');
    if (spacer) spacer.remove();
    window.scrollTo({ top: 0, behavior: 'instant' });
    if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
  }, ids.v2);
  await waitUntil(`${tag}: paired head unstuck`, () => p.evaluate(id => {
    const head = document.getElementById(id).querySelector(':scope > .entry-panel > .entry-panel-head');
    return !head.classList.contains('wb-panel-stuck');
  }, ids.v2));
}

async function clickChip(p, from, jump) {
  const chip = p.locator(`#${from} .wb-rechip`);
  await chip.scrollIntoViewIfNeeded();
  if (jump) assert.equal(await chip.getAttribute('data-jump'), jump, `${from} chip target`);
  await scrollTop(p);
  await chip.click();
  await p.waitForTimeout(400);
}

// A held navigation can admit a different target than the one visible at
// click time. Let the real history loader fetch that band from the lazy gap.
async function latestPair(b) {
  const p = await tab(b, 806, 'dark');
  const warnings = [];
  p.on('console', msg => { if (msg.type() === 'warning') warnings.push(msg.text()); });
  await p.goto(base + '/lazy?hold');
  const section = p.locator(topic);
  assert.equal(await section.getAttribute('data-latest-message-entry'), ids.ghost);
  assert.equal(await card(p, ids.v1), null, 'paired target starts in a lazy gap');
  await p.evaluate(topic => {
    const scope = document.querySelector(topic);
    const history = window.wbHistory, load = history.loadTarget, loading = history.loading;
    window.calls = [];
    window.wbPill.beforeNavigate = admit => { window.admit = admit; return false; };
    history.loadTarget = function (root, id, unfold, fetched, opts) {
      window.calls.push([root === scope, id, fetched, opts?.keep]);
      return load.apply(this, arguments);
    };
    history.loading = id => { window.calls.push(id); return loading(id); };
  }, topic);
  await section.locator(':scope > .wb-pg-bar > .wb-pg-jump').click();
  assert.deepEqual(await p.evaluate(() => window.calls), [], 'gate holds the lookup');
  await section.evaluate((t, id) => {
    t.dataset.latestMessageEntry = id;
    window.admit();
  }, ids.r1);
  await waitUntil('latest jump flashes the fetched reply band', () => p.evaluate(id => {
    const band = document.getElementById(id);
    if (!band?.matches('.wb-pair-reply.flash') || band.dataset.entry !== id) return false;
    const r = band.getBoundingClientRect();
    return r.height > 0 && r.top >= 0 && r.top < innerHeight;
  }, ids.r1));
  assert.deepEqual(await p.evaluate(() => window.calls), [
    [true, ids.r1, false, true], ids.r1, [true, ids.r1, true, true],
  ], 'one claim and one post-load landing on the admitted topic');
  assert.deepEqual(await p.evaluate(() => window.wbQueries.filter(q => q.startsWith('target='))), ['target=' + ids.r1]);
  const pair = await card(p, ids.v1);
  assert(!pair.open && pair.hidden && !pair.flash && pair.bodyHeight === 0, JSON.stringify(pair));
  assert.equal(await section.locator(`#${ids.v1} .entry-body iframe.doc-frame`).count(), 0);
  assert.deepEqual(warnings, [], 'no diagnostic on a claimed successful jump');
  await p.close();
}

(async () => {
  const b = await chromium.launch();
  try {
    await latestPair(b);
    for (const theme of ['dark', 'light']) for (const width of [806, 420]) {
      const tag = `${theme}-${width}`;
      let p = await tab(b, width, theme);
      await open(p, '/', theme);

      // Placement: the paired card spans the live column; its header holds
      // the disclosure and the tools on one row, maximize controls hidden.
      let v2 = await card(p, ids.v2);
      assert(v2 && v2.tag === 'DIV' && v2.paired && v2.open && v2.expanded === 'true' && v2.chevron === 'true' && !v2.hidden, `latest pair opens: ${JSON.stringify(v2)}`);
      assert(Math.abs(v2.left) <= 1 && Math.abs(v2.width) <= 1, `full width at 0 offset: ${JSON.stringify(v2)}`);
      const header = await p.evaluate(id => {
        const d = document.getElementById(id).querySelector(':scope > .entry-panel');
        const h = d.querySelector(':scope > .entry-panel-head').getBoundingClientRect(), t = d.querySelector(':scope > .entry-panel-tools');
        const tr = t.getBoundingClientRect(), band = d.querySelector(':scope > .wb-pair-reply').getBoundingClientRect();
        const shown = s => { const n = t.querySelector(s); return n ? getComputedStyle(n).display !== 'none' : null; };
        return {
          row: Math.abs(h.top - tr.top) <= 1 && band.top >= Math.max(h.bottom, tr.bottom) - 1,
          max: shown('.d-max'), min: shown('.d-min'), mention: shown('.pfmention'), diff: shown('.pdg-chip'),
          about: !!d.querySelector('.wb-pair-reply .wb-rabout'),
          tint: getComputedStyle(d.querySelector(':scope > .entry-panel-head')).backgroundColor === getComputedStyle(t).backgroundColor,
        };
      }, ids.v2);
      assert.deepEqual(header, { row: true, max: false, min: false, mention: true, diff: true, about: true, tint: true }, 'header row');
      await shot(p, `#${ids.v2}`, `pair-open-${tag}`);
      await assertPairedNoteHeaderRow(p, ids, tag);

      // Header tools: version links, the diff chip, the note button.
      const links = await p.evaluate(([v2, panel]) => {
        const d = document.getElementById(v2);
        return { mref: d.querySelector('.entry-panel-tools .mref').getAttribute('href'), prev: d.querySelector('.pfprev a').getAttribute('href'), name: d.querySelector('.pfname').textContent };
      }, [ids.v2, ids.panel]);
      assert.deepEqual(links, { mref: '#' + ids.panel, prev: '#' + ids.v1, name: 'analysis' });
      const diff = p.locator(`#${ids.v2} .pdg-chip`);
      await diff.click();
      assert.equal(await diff.getAttribute('aria-pressed'), 'true', 'diff chip toggles on');
      await diff.click();
      assert.equal(await diff.getAttribute('aria-pressed'), 'false', 'diff chip toggles off');
      await p.locator(`#${ids.v2} .entry-panel-tools .pfmention`).click();
      await p.waitForTimeout(150);
      await p.keyboard.press('Escape');
      assert.equal((await card(p, ids.v2)).open, true, 'header tools never toggle the card');

      // The open header body never folds: it keeps the card open and scrolls
      // it to the top. The chevron folds the body; the reply stays.
      await p.evaluate(() => scrollTo({ top: 0, behavior: 'instant' }));
      await p.locator(`#${ids.v2} .entry-panel-head .entry-recap`).click();
      await waitUntil(`${tag}: open header scrolls the card to the top`, () => p.evaluate(id => Math.abs(document.getElementById(id).getBoundingClientRect().top) <= document.querySelector('.topic[data-topic="pair"] > .tophead').offsetHeight + 24, ids.v2));
      assert.equal((await card(p, ids.v2)).open, true, 'header body never folds an open card');
      await p.locator(`#${ids.v2} .entry-panel-tools > .pchev`).click();
      await p.waitForTimeout(100);
      v2 = await card(p, ids.v2);
      assert(!v2.open && v2.expanded === 'false' && v2.chevron === 'false' && v2.hidden && v2.bodyHeight === 0 && v2.band.height > 0 && v2.band.display !== 'none' && v2.notes === 0, `folded: ${JSON.stringify(v2)}`);
      await shot(p, `#${ids.v2}`, `pair-folded-${tag}`);
      await p.locator(`#${ids.v2} .entry-panel-head`).focus();
      await p.keyboard.press('Enter');
      await p.waitForTimeout(100);
      v2 = await card(p, ids.v2);
      assert(v2.open && v2.expanded === 'true' && v2.chevron === 'true' && !v2.hidden && v2.bodyHeight > 0, `keyboard reopens: ${JSON.stringify(v2)}`);

      // re:#pN to a loaded card: scrolls and flashes it, leaves it folded.
      await p.locator(`#${ids.v2} .entry-panel-tools > .pchev`).click();
      await clearFlash(p);
      await clickChip(p, ids.second, ids.v2);
      v2 = await card(p, ids.v2);
      assert(v2.flash && v2.inView && !v2.open && v2.hidden, `loaded chip target: ${JSON.stringify(v2)}`);
      await shot(p, `#${ids.v2}`, `chip-flash-${tag}`);

      // re:#pN to a card still in the history gap: materialized, scrolled,
      // flashed, its disclosure as served.
      assert.equal(await card(p, ids.notes), null, 'notes starts in the gap');
      const served = await p.evaluate(id => {
        for (const t of document.querySelectorAll('template[data-history-gap]')) {
          const a = t.content.querySelector('[id="' + id + '"] .entry-panel');
          if (a) return a.hasAttribute('data-open');
        }
        return null;
      }, ids.notes);
      assert.notEqual(served, null, 'notes is held in a gap template');
      await clearFlash(p);
      await clickChip(p, ids.toNotes, ids.notes);
      let notes = await card(p, ids.notes);
      assert(notes && notes.tag === 'DIV' && !notes.paired && notes.flash && notes.inView && notes.open === served, `gap chip target: ${JSON.stringify(notes)}`);

      // An unpaired panel shares the disclosure (and capture long-note row for comparison).
      await p.evaluate(([id, text]) => {
        const slot = document.getElementById(id).querySelector('[data-panel-note-slot]');
        window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text });
        window.WsBoardNotes.syncPills(document);
      }, [ids.notes, 'Long paired panel note '.repeat(10).trim()]);
      await shot(p, `#${ids.notes}`, `unpaired-long-note-${tag}`);
      await p.evaluate(id => {
        const slot = document.getElementById(id).querySelector('[data-panel-note-slot]');
        window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text: '' });
        window.WsBoardNotes.syncPills(document);
      }, ids.notes);
      // The mail mark is header body: it opens a closed panel and never folds
      // an open one. Only the chevron toggles.
      await p.locator(`#${ids.notes} .pmark`).click();
      assert.equal((await card(p, ids.notes)).open, true, 'unpaired mail mark opens or keeps open');
      await p.locator(`#${ids.notes} .pmark`).click();
      await p.waitForTimeout(100);
      assert.equal((await card(p, ids.notes)).open, true, 'unpaired mail mark never folds');
      await p.locator(`#${ids.notes} .pchev`).click();
      assert.equal((await card(p, ids.notes)).open, false, 'unpaired chevron folds');
      if (served) await p.locator(`#${ids.notes} .pchev`).click();

      // The pending chip is inert.
      await clearFlash(p);
      const pending = p.locator(`#${ids.ghost} .wb-rechip.pending`);
      await pending.scrollIntoViewIfNeeded();
      const before = await p.evaluate(() => [scrollX, scrollY]);
      await pending.click({ force: true });
      await p.waitForTimeout(300);
      assert.deepEqual(await p.evaluate(() => [scrollX, scrollY, document.querySelectorAll('.flash').length]), [...before, 0], 'pending chip inert');
      await shot(p, `#${ids.ghost}`, `chip-pending-${tag}`);

      // Ordinary #eN navigation opens a folded historical pair in place.
      await p.locator(`#${ids.v2} .entry-panel-head`).click();
      await p.locator(`#${ids.v2} .pfprev a`).click();
      await p.waitForTimeout(300);
      let v1 = await card(p, ids.v1);
      assert(v1 && v1.open && v1.flash && !v1.hidden, `#eN opens the pair: ${JSON.stringify(v1)}`);
      await p.locator(`#${ids.v1} .entry-panel-tools > .pchev`).click();
      await p.waitForTimeout(100);
      v1 = await card(p, ids.v1);
      assert(!v1.open && v1.hidden && v1.band.height > 0 && v1.notes === 0, `historical fold: ${JSON.stringify(v1)}`);
      await shot(p, `#${ids.v1}`, `pair-historical-${tag}`);
      // Historical pair with a long note keeps title width and dedicated note row.
      await p.evaluate(([id]) => {
        const slot = document.getElementById(id).querySelector('[data-panel-note-slot]');
        window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text: 'Historical long panel note '.repeat(8).trim() });
        window.WsBoardNotes.syncPills(document);
      }, [ids.v1]);
      const histNote = await p.evaluate(id => {
        const panel = document.getElementById(id).querySelector(':scope > .entry-panel');
        const h = panel.querySelector(':scope > .entry-panel-head').getBoundingClientRect();
        const s = panel.querySelector(':scope > [data-panel-note-slot]').getBoundingClientRect();
        const b = panel.querySelector(':scope > .wb-pair-reply').getBoundingClientRect();
        const rc = panel.querySelector('.entry-recap').getBoundingClientRect();
        return { belowHead: s.top >= h.bottom - 1, aboveBand: b.top >= s.bottom - 1, recapWidth: rc.width, headWidth: h.width, overflow: panel.scrollWidth - panel.clientWidth };
      }, ids.v1);
      assert(histNote.belowHead && histNote.aboveBand && histNote.recapWidth >= histNote.headWidth * 0.45 && histNote.overflow <= 1, `${tag} historical long note: ${JSON.stringify(histNote)}`);
      await p.evaluate(id => {
        const slot = document.getElementById(id).querySelector('[data-panel-note-slot]');
        window.WsBoardNotes.set(slot.getAttribute('data-bpc-key'), { text: '' });
        window.WsBoardNotes.syncPills(document);
      }, ids.v1);
      await p.close();

      // #eR lands on the band: loaded, then inside the gap.
      p = await tab(b, width, theme);
      await open(p, '/', theme);
      for (const id of [ids.r2, ids.r1]) {
        await scrollTop(p);
        await p.evaluate(id => window.wbHistory.loadTarget(document, id), id);
        await p.waitForTimeout(300);
        const band = await p.evaluate(id => { const n = document.getElementById(id), r = n && n.getBoundingClientRect(); return n && { band: n.matches('.wb-pair-reply'), flash: n.classList.contains('flash'), inView: r.top >= 0 && r.top < innerHeight }; }, id);
        assert.deepEqual(band, { band: true, flash: true, inView: true }, `#${id} lands on the band`);
      }
      // A historical pair's body mounts its frame once expanded.
      assert.equal(await p.locator(`#${ids.v1} .entry-body iframe.doc-frame`).count(), 0, 'folded body stays unmounted');
      await p.locator(`#${ids.v1} .entry-panel-head`).click();
      await p.waitForTimeout(300);
      assert((await p.frameLocator(`#${ids.v1} iframe.doc-frame`).locator('.doc-body').innerText()).includes('analysis-v1-marker'), 'expanded historical body mounts');
      await p.close();

      // Lazy board: #eR fetches target=eR and lands on the band; the
      // historical body fills and mounts on expand; a chip into a lazy gap
      // lands without unfolding.
      p = await tab(b, width, theme);
      await open(p, '/lazy?hold', theme);
      assert.equal(await card(p, ids.v1), null, 'lazy pair is not served');
      await p.evaluate(id => window.wbHistory.loadTarget(document, id), ids.r1);
      await p.waitForFunction(id => { const n = document.getElementById(id); return n && n.classList.contains('flash'); }, ids.r1, { timeout: 5000 });
      const queries = await p.evaluate(() => window.wbQueries);
      assert(queries.includes('target=' + ids.r1), `target=eR fetch: ${JSON.stringify(queries)}`);
      const lazyBand = await p.evaluate(id => { const r = document.getElementById(id).getBoundingClientRect(); return r.top >= 0 && r.top < innerHeight; }, ids.r1);
      assert(lazyBand, 'lazy #eR band in view');
      await p.locator(`#${ids.v1} .entry-panel-head`).click();
      await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] .entry-body iframe.doc-frame'), ids.v1, { timeout: 5000 });
      await p.waitForTimeout(300);
      assert((await p.frameLocator(`#${ids.v1} iframe.doc-frame`).locator('.doc-body').innerText()).includes('analysis-v1-marker'), 'lazy body mounts on expand');
      await p.close();
      p = await tab(b, width, theme);
      await open(p, '/lazy', theme);
      const notesChip = p.locator(`#${ids.toNotes} .wb-rechip`);
      await waitUntil(`${tag}: lazy reply chip visible`, () => notesChip.isVisible());
      await clearFlash(p);
      await clickChip(p, ids.toNotes, ids.notes);
      await p.waitForFunction(id => { const a = document.getElementById(id), d = a && a.querySelector('.entry-panel'); return d && d.classList.contains('flash'); }, ids.notes, { timeout: 5000 });
      notes = await card(p, ids.notes);
      assert(notes.inView && notes.open === served, `lazy gap chip target: ${JSON.stringify(notes)}`);
      await p.close();
      console.log(tag, 'ok');
    }
    assert.deepEqual(errors, [], 'browser script errors');
    console.log('ok');
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
