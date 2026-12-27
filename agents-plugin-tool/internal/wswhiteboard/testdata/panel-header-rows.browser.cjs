const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const baseURL = process.argv[2];
const shotsDir = process.argv[3] || '';
if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });

async function mountFramesAndFoldSecondPanel(page) {
  await page.evaluate(() => {
    // Collapse p2 so captures & assertions cover both expanded (p1) and
    // collapsed (p2, historical p1 v1) panels simultaneously.
    const p2 = document.getElementById('p2');
    if (p2) window.wbPanel.setOpen(p2, false);

    function mount(root) {
      root.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        for (let n = p.parentElement; n; n = n.parentElement) if (n.tagName === 'DETAILS' ? !n.open : n.hidden) return;
        const f = document.createElement('iframe');
        for (const a of p.attributes) if (a.name !== 'data-sandbox') f.setAttribute(a.name, a.value);
        f.setAttribute('sandbox', p.dataset.sandbox);
        f.srcdoc = p.dataset.srcdoc;
        p.replaceWith(f);
      });
    }
    document.addEventListener('toggle', e => { if (e.target.open || e.target.hasAttribute('data-open')) mount(e.target); }, true);
    window.addEventListener('message', e => {
      if (!e.data || e.data.wbDoc !== 'height') return;
      const f = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === e.source);
      if (f) f.style.height = e.data.height + 'px';
    });
    mount(document);
  });
  await page.waitForTimeout(350);
}

async function settlePanelHeader(page, selector = '#p1 > .entry-panel-head') {
  await page.locator(selector).evaluate(async sum => {
    const chev = sum.parentElement.querySelector(':scope > .entry-panel-tools > .pchev');
    await Promise.all(chev.getAnimations().map(a => a.finished.catch(() => {})));
    // Reopening restores the two-row header before the rail compacts it.
    // Mouse coordinates must come from the settled compact header.
    let last = '', stable = 0;
    for (let i = 0; i < 120; i++) {
      await new Promise(requestAnimationFrame);
      const r = sum.getBoundingClientRect();
      const key = [r.x, r.y, r.width, r.height, sum.classList.contains('wb-panel-stuck')].join(',');
      stable = key === last ? stable + 1 : 0;
      if (stable >= 3) return;
      last = key;
    }
    throw new Error('panel header did not settle');
  });
}

async function assertPencilOrder(page, label) {
  await settlePanelHeader(page);
  assert.equal(await page.locator('.pflink, .pfmenu').count(), 0, label + ': copy-link removed');
  const checks = await page.locator('div.entry-panel:not(.msg) > .entry-panel-tools').evaluateAll(sets => sets.map(tools => {
    const pen = tools.querySelector(':scope > .pfmention'), chev = tools.querySelector(':scope > .pchev');
    const p = pen.getBoundingClientRect(), c = chev.getBoundingClientRect();
    const controls = [...tools.querySelectorAll('.ppin,.d-max,.d-min,.d-zoom-grp')].map(el => el.getBoundingClientRect()).filter(r => r.width > 0);
    return { adjacent: pen.nextElementSibling === chev && tools.lastElementChild === chev, visible: p.width > 0,
      sameRow: Math.abs((p.top + p.bottom) / 2 - (c.top + c.bottom) / 2) <= 1, gap: c.left - p.right,
      controlsBefore: controls.every(r => r.right <= p.left + 1) };
  }));
  const panels = await page.locator('div.entry-panel:not(.msg)').count();
  assert(panels > 0 && checks.length === panels, label + ': every panel has its tools');
  for (const check of checks) {
    assert(check.adjacent && check.visible && check.sameRow && check.controlsBefore && check.gap >= -1 && check.gap <= 8,
      label + ': pencil immediately before chevron ' + JSON.stringify(check));
  }
}

async function assertTwoRowPanels(page, label, expectDashboardControls) {
  const metrics = await page.evaluate((expectDash) => {
    const docOverflow = document.documentElement.scrollWidth - window.innerWidth;
    const panels = [...document.querySelectorAll('.wb-entry.panel')].map(article => {
      const panel = article.querySelector('.entry-panel');
      const sum = panel.querySelector(':scope > .entry-panel-head');
      const tools = panel.querySelector(':scope > .entry-panel-tools');
      const recap = sum.querySelector(':scope > .entry-recap');
      const pmeta = sum.querySelector(':scope > .pmeta');
      const pmark = sum.querySelector(':scope > .pmark');
      const pchev = tools.querySelector(':scope > .pchev');
      const dmax = tools.querySelector(':scope > .d-max');
      const rPanel = panel.getBoundingClientRect();
      const rTools = tools.getBoundingClientRect();
      const rSum = sum.getBoundingClientRect();
      const rRecap = recap.getBoundingClientRect();
      const rMeta = pmeta.getBoundingClientRect();
      const rMark = pmark ? pmark.getBoundingClientRect() : null;
      const rChev = pchev ? pchev.getBoundingClientRect() : null;
      const rDmax = dmax ? dmax.getBoundingClientRect() : null;
      return {
        id: article.id,
        panelId: article.getAttribute('data-panel'),
        open: window.wbPanel.isOpen(panel),
        msg: panel.classList.contains('msg'),
        historical: article.classList.contains('historical'),
        panelWidth: rPanel.width,
        toolsFit: rTools.left >= rSum.right - 1 && rTools.right <= rPanel.right + 1 && Math.abs(rTools.top - rSum.top) <= 1,
        toolsOverflow: tools.scrollWidth - tools.clientWidth,
        sumOverflow: sum.scrollWidth - sum.clientWidth,
        articleOverflow: article.scrollWidth - article.clientWidth,
        chipOverlaps: [...tools.querySelectorAll(':scope > :is(.pdg-chip, .pfnewer, .mref)')].flatMap(chip => {
          const c = chip.getBoundingClientRect();
          return !c.width ? [] : [recap, ...pmeta.querySelectorAll('.pmeta-info > *')].filter(el => {
            const r = el.getBoundingClientRect();
            return r.width > 0 && c.left < r.right && c.right > r.left && c.top < r.bottom && c.bottom > r.top;
          }).map(el => `${chip.className} over ${el.className}`);
        }),
        recap: { left: rRecap.left, right: rRecap.right, top: rRecap.top, bottom: rRecap.bottom, width: rRecap.width, height: rRecap.height },
        pmeta: { left: rMeta.left, right: rMeta.right, top: rMeta.top, bottom: rMeta.bottom, width: rMeta.width, height: rMeta.height },
        pmarkVisible: !!(rMark && rMark.width > 0),
        pchev: rChev ? { left: rChev.left, right: rChev.right, top: rChev.top, bottom: rChev.bottom, width: rChev.width } : null,
        dmax: rDmax ? { left: rDmax.left, right: rDmax.right, top: rDmax.top, bottom: rDmax.bottom, width: rDmax.width } : null,
        expectDash,
      };
    });
    return { docOverflow, panels };
  }, expectDashboardControls);

  assert(metrics.docOverflow <= 1, `${label}: document horizontal overflow ${metrics.docOverflow}`);
  assert(metrics.panels.length >= 3, `${label}: expected >= 3 panels, got ${metrics.panels.length}`);

  for (const p of metrics.panels) {
    assert(p.sumOverflow <= 1, `${label} ${p.id}: header horizontal overflow ${p.sumOverflow}`);
    assert(p.toolsOverflow <= 1, `${label} ${p.id}: tools horizontal overflow ${p.toolsOverflow}`);
    assert(p.toolsFit, `${label} ${p.id}: tools share the header row inside the panel`);
    assert(p.articleOverflow <= 1, `${label} ${p.id}: article horizontal overflow ${p.articleOverflow}`);
    assert(p.pmeta.top >= p.recap.bottom - 1, `${label} ${p.id}: .pmeta (${p.pmeta.top}) must sit on row 2 below .entry-recap (${p.recap.bottom})`);
    assert(p.recap.width >= p.panelWidth * 0.62, `${label} ${p.id}: .entry-recap width (${p.recap.width}) squeezed relative to panel (${p.panelWidth})`);
    assert.deepEqual(p.chipOverlaps, [], `${label} ${p.id}: version chips stay clear of the title and meta text`);
    assert(p.pmeta.left >= p.recap.left - 1, `${label} ${p.id}: .pmeta left (${p.pmeta.left}) aligned under .entry-recap (${p.recap.left})`);
    if (!p.msg) {
      assert(p.pmarkVisible, `${label} ${p.id}: .pmark should be visible`);
      assert(p.pchev && p.pchev.width > 0, `${label} ${p.id}: .pchev should be visible`);
      assert(p.pchev.left >= p.recap.right - 1, `${label} ${p.id}: .pchev (${p.pchev.left}) must not overlap .entry-recap (${p.recap.right})`);
      assert(p.pchev.bottom <= p.pmeta.top + 2, `${label} ${p.id}: .pchev (${p.pchev.bottom}) stays on row 1 above .pmeta (${p.pmeta.top})`);
      if (expectDashboardControls) {
        assert(p.dmax && p.dmax.width > 0, `${label} ${p.id}: .d-max visible in dashboard pane`);
        assert(p.dmax.left >= p.recap.right - 1 && p.dmax.right <= p.pchev.left + 1, `${label} ${p.id}: .d-max sits between title and chevron on row 1`);
      } else if (p.dmax) {
        assert.equal(p.dmax.width, 0, `${label} ${p.id}: .d-max hidden in standalone page`);
      }
    }
  }
}

async function assertPanelMeasurementCost(page) {
  const client = await page.context().newCDPSession(page);
  await client.send('Performance.enable');
  await page.evaluate(async () => {
    const source = document.querySelector('#p1');
    window.__costPanels = [];
    for (let i = 0; i < 12; i++) {
      const article = source.parentElement.cloneNode(false);
      article.removeAttribute('id');
      const panel = source.cloneNode(false);
      panel.removeAttribute('id');
      const sum = source.querySelector(':scope > .entry-panel-head').cloneNode(true);
      const tools = source.querySelector(':scope > .entry-panel-tools').cloneNode(true);
      sum.classList.remove('wb-panel-stuck');
      for (const part of [sum, tools]) part.querySelectorAll('[id]').forEach(el => el.removeAttribute('id'));
      const body = document.createElement('div');
      body.className = 'entry-body doc-body'; body.style.height = '100px';
      panel.append(sum, tools, body); article.append(panel);
      source.parentElement.parentElement.append(article);
      window.__costPanels.push(article);
    }
    window.wbRail.refresh();
    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
    window.__probeCount = 0;
    window.__probeObserver = new MutationObserver(records => {
      for (const record of records) for (const node of record.addedNodes)
        if (node.nodeType === 1 && node.matches('div.entry-panel') && node.style.position === 'absolute') window.__probeCount++;
    });
    window.__probeObserver.observe(document.querySelector('#bcol'), { childList: true, subtree: true });
  });
  const layouts = async () => (await client.send('Performance.getMetrics')).metrics.find(m => m.name === 'LayoutCount').value;
  const before = await layouts();
  await page.evaluate(async () => {
    for (const article of window.__costPanels)
      article.querySelector('.entry-recap').textContent += ' refreshed';
    window.wbRail.refresh();
    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
  });
  const delta = await layouts() - before;
  assert(delta <= 6, 'twelve changed headers batch layout work: ' + delta);
  assert.equal(await page.evaluate(() => window.__probeCount), 24, 'one resting/compact probe pair per changed header');
  await page.evaluate(async () => {
    window.__probeCount = 0;
    window.__costPanels[0].querySelector('.entry-body').style.height = '120px';
    window.wbRail.refresh();
    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
  });
  assert.equal(await page.evaluate(() => window.__probeCount), 0, 'body-only refresh reuses cached header sizes');
  await page.evaluate(async () => {
    window.__probeObserver.disconnect();
    window.__costPanels.forEach(article => article.remove());
    window.wbRail.refresh();
    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
  });
  await client.detach();
}

async function assertInvariantScroll(page, label) {
  const result = await page.evaluate(async () => {
    const tick = () => new Promise(resolve => requestAnimationFrame(resolve));
    const settle = async () => { for (let i = 0; i < 4; i++) await tick(); };
    window.scrollTo({ top: 0, behavior: 'instant' });
    await settle();
    const p = document.querySelector('#p1'), sum = p.querySelector(':scope > .entry-panel-head');
    const tools = p.querySelector(':scope > .entry-panel-tools'), body = p.querySelector(':scope > .entry-body');
    const headerBottom = () => Math.max(sum.getBoundingClientRect().bottom, tools.getBoundingClientRect().bottom);
    const head = p.closest('.topic').querySelector('.tophead').offsetHeight;
    const start = p.parentElement.getBoundingClientRect().top + scrollY - head;
    const entryRange = Math.max(60, Math.ceil(sum.getBoundingClientRect().height) + 2);
    const end = p.getBoundingClientRect().bottom + scrollY - head;
    // Ensure the bottom-exit range is reachable even in short fixtures.
    const spacer = document.createElement('div');
    spacer.style.height = '2000px';
    document.body.append(spacer);
    await settle();
    const height = document.scrollingElement.scrollHeight;
    const failures = [];
    let entered = false;
    let previous = false;
    const offsets = [];
    for (let x = start; x <= start + entryRange; x++) offsets.push(x);
    for (let x = end - 60; x <= end + 40; x++) offsets.push(x);
    // Also exercise reverse re-entry and exit.
    offsets.push(...offsets.slice().reverse());
    for (const top of offsets) {
      window.scrollTo({ top, behavior: 'instant' });
      await settle();
      const stuck = sum.classList.contains('wb-panel-stuck');
      if (Math.abs(document.scrollingElement.scrollHeight - height) > 1) failures.push(JSON.stringify({top, delta: document.scrollingElement.scrollHeight-height, h:sum.getBoundingClientRect().height, comp:p.style.getPropertyValue('--wb-stuck-comp'), margin:getComputedStyle(body).marginTop, panel:p.getBoundingClientRect().height}));
      if (stuck && !previous && top <= start + entryRange) {
        entered = true;
        if (body.getBoundingClientRect().top - headerBottom() > 1) failures.push('entry gap');
        if (Math.abs(tools.getBoundingClientRect().top - sum.getBoundingClientRect().top) > 1) failures.push('tools leave the header row');
      }
      previous = stuck;
      if (failures.length) break;
    }
    for (let top = failures.length ? end + 6 : end - 15; top <= end + 5; top++) {
      window.scrollTo({ top, behavior: 'instant' });
      await settle();
      const y = scrollY, state = sum.classList.contains('wb-panel-stuck');
      // Observe twelve consecutive paints at each formerly unstable position.
      for (let i = 0; i < 12; i++) {
        await tick();
        if (sum.classList.contains('wb-panel-stuck') !== state) failures.push('class toggle at ' + top);
        if (scrollY !== y) failures.push('scroll drift at ' + top);
        if (Math.abs(document.scrollingElement.scrollHeight - height) > 1) failures.push('held scrollHeight');
      }
    }
    spacer.remove();
    window.scrollTo({ top: 0, behavior: 'instant' });
    await settle();
    return { failures, entered };
  });
  assert(result.entered, label + ': entry range reaches compact header');
  assert.deepEqual(result.failures, [], label + ': invariant scroll geometry');
}

async function assertStickyPanel(page, label) {
  await page.evaluate(() => {
    window.scrollTo({ top: 0, behavior: 'instant' });
    const panel = document.querySelector('#p1');
    window.wbPanel.setOpen(panel, true);
    // The fixture supplies dashboard CSS without mounting the cards controller.
    // Supply its pin control so compact geometry covers the complete action row.
    if (document.body.classList.contains('dash') && !panel.querySelector('.ppin')) {
      const pin = document.createElement('button');
      pin.type = 'button'; pin.className = 'ibtn ppin'; pin.textContent = 'Pin';
      panel.querySelector(':scope > .entry-panel-tools').insertBefore(pin, panel.querySelector('.pfmention'));
    }
    window.__panelBody = panel.querySelector(':scope > .entry-body');
    window.__panelBodyHTML = window.__panelBody.innerHTML;
    window.__panelBodyHeight = window.__panelBody.getBoundingClientRect().height;
    window.scrollTo({ top: window.scrollY + panel.parentElement.getBoundingClientRect().top + 180, behavior: 'instant' });
  });
  try {
    await page.waitForFunction(() => document.querySelector('#p1 > .entry-panel-head').classList.contains('wb-panel-stuck'));
  } catch (error) {
    console.error(label, await page.evaluate(() => {
      const rect = el => el && { top: el.getBoundingClientRect().top, bottom: el.getBoundingClientRect().bottom, height: el.getBoundingClientRect().height };
      const panel = document.querySelector('#p1'), host = document.querySelector('#bcol');
      return { scrollY, innerHeight, scrollHeight: document.scrollingElement.scrollHeight,
        panel: rect(panel), article: rect(panel.parentElement), body: rect(panel.querySelector('.entry-body')),
        header: rect(panel.querySelector('.entry-panel-head')), head: rect(panel.closest('.topic').querySelector('.tophead')),
        open: window.wbPanel.isOpen(panel), rail: !!window.wbRail, hostClass: host.className,
        hostOverflow: getComputedStyle(host).overflowY, hostScroll: host.scrollTop, hostHeight: host.clientHeight,
        headerStyle: getComputedStyle(panel.querySelector('.entry-panel-head')).position };
    }));
    throw error;
  }
  const m = await page.locator('#p1 > .entry-panel-head').evaluate(sum => {
    const panel = sum.parentElement, tools = panel.querySelector(':scope > .entry-panel-tools');
    const title = sum.querySelector('.entry-recap'), mention = tools.querySelector('.pfmention');
    return { height: Math.max(sum.getBoundingClientRect().height, tools.getBoundingClientRect().height), toolsTop: tools.getBoundingClientRect().top, titleHeight: title.getBoundingClientRect().height,
      stickyTop: sum.getBoundingClientRect().top,
      headBottom: sum.closest('.topic').querySelector('.tophead').getBoundingClientRect().bottom,
      ellipsis: getComputedStyle(title).textOverflow, nowrap: getComputedStyle(title).whiteSpace,
      hiddenMeta: [...panel.querySelectorAll(':scope > .entry-panel-head :is(.pfname, .pfver), :scope > .entry-panel-tools > :is(.mref, .pdg-chip)')].every(el => !el.getClientRects().length),
      controls: ['.pmark', '.pchev', '.pfmention'].concat(document.body.classList.contains('dash') ? ['.ppin', '.d-max'] : []).map(sel => [sel, panel.querySelector(sel).getBoundingClientRect().width]),
      line: parseFloat(getComputedStyle(title).lineHeight), mentionOpacity: getComputedStyle(mention).opacity,
      mentionWidth: mention.getBoundingClientRect().width, bodySame: window.__panelBody === panel.querySelector(':scope > .entry-body'),
      bodyHTML: window.__panelBody.innerHTML === window.__panelBodyHTML,
      bodyHeight: window.__panelBody.getBoundingClientRect().height, originalHeight: window.__panelBodyHeight };
  });
  assert(Math.abs(m.stickyTop - m.headBottom) <= 2, `${label}: header sticks directly below topic head: ${JSON.stringify(m)}`);
  assert(Math.abs(m.toolsTop - m.stickyTop) <= 1, `${label}: tools stick with the header: ${JSON.stringify(m)}`);
  assert(m.hiddenMeta, `${label}: compact header hides secondary metadata`);
  assert.equal(m.ellipsis, 'ellipsis');
  assert.equal(m.nowrap, 'nowrap');
  assert(m.controls.every(([, width]) => width > 0), `${label}: compact controls remain visible`);
  assert(m.titleHeight <= m.line + 2, `${label}: stuck title is one line: ${JSON.stringify(m)}`);
  assert(m.height <= m.line + 26, `${label}: compact header: ${JSON.stringify(m)}`);
  assert.equal(m.mentionOpacity, '1', `${label}: stuck mention always visible`);
  assert(m.mentionWidth > 0);
  assert(m.bodySame && m.bodyHTML, `${label}: compact header preserves body nodes/content`);
  assert(Math.abs(m.bodyHeight - m.originalHeight) <= 1, `${label}: body height unchanged`);
  // Make scrolled content compete in the parent stacking context, including
  // a real iframe. Without body isolation these layers cover the sticky head.
  for (const kind of ['positioned', 'iframe']) {
    await page.evaluate(kind => {
      const child = document.createElement(kind === 'iframe' ? 'iframe' : 'div');
      child.id = 'stacking-probe';
      child.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;z-index:60;background:red';
      if (kind === 'iframe') child.srcdoc = '<body style="background:red">view content</body>';
      window.__panelBody.append(child);
    }, kind);
    const layers = await page.locator('#p1 > .entry-panel-head').evaluate(sum => {
      const panel = sum.parentElement, tools = panel.querySelector(':scope > .entry-panel-tools');
      const alphaOf = el => {
        const color = getComputedStyle(el).backgroundColor;
        return color.startsWith('color(')
          ? Number((color.match(/\/\s*([\d.]+)/) || [0, 1])[1])
          : Number((color.match(/rgba\([^,]+,[^,]+,[^,]+,\s*([\d.]+)/) || [0, 1])[1]);
      };
      return { alpha: Math.min(alphaOf(sum), alphaOf(tools)), z: Math.max(...[sum, tools].map(el => Number(getComputedStyle(el).zIndex))),
        topic: Number(getComputedStyle(sum.closest('.topic').querySelector('.tophead')).zIndex),
        hits: ['.entry-recap', '.pchev', '.pfmention', '.pmark'].concat(document.body.classList.contains('dash') ? ['.ppin', '.d-max'] : []).map(sel => {
          const el = panel.querySelector(sel), r = el.getBoundingClientRect();
          const hit = document.elementFromPoint(r.x + (sel === '.entry-recap' ? 3 : r.width / 2), r.y + r.height / 2);
          return [sel, sum.contains(hit) || tools.contains(hit), hit && hit.outerHTML.slice(0, 250)];
        }) };
    });
    assert.equal(layers.alpha, 1, `${label}: opaque sticky background`);
    assert(layers.z < layers.topic && layers.z < 4, `${label}: header below topic and jump bar`);
    assert(layers.hits.every(([, hit]) => hit), `${label} ${kind}: header hit targets ${JSON.stringify(layers)}`);
    await page.evaluate(() => {
      window.__mentions = [];
      window.wbOpenBoardNote = pen => window.__mentions.push(pen);
    });
    await page.locator('#p1 > .entry-panel-tools > .pfmention').click();
    assert.equal(await page.evaluate(() => window.__mentions.length), 1, `${label}: scrolled pen reaches popup`);
    await page.locator('#p1 > .entry-panel-tools > .pchev').click();
    assert.equal(await page.locator('#p1').evaluate(p => window.wbPanel.isOpen(p)), false, `${label}: scrolled fold click works`);
    await page.evaluate(() => {
      document.querySelector('#stacking-probe').remove();
      const p = document.querySelector('#p1'); window.wbPanel.setOpen(p, true);
      window.scrollTo({ top: window.scrollY + p.parentElement.getBoundingClientRect().top + 500, behavior: 'instant' });
    });
    await page.waitForFunction(() => document.querySelector('#p1 > .entry-panel-head').classList.contains('wb-panel-stuck'));
  }
  await assertPencilOrder(page, label + ' sticky');
  const stickyActionPoints = await page.locator('#p1 > .entry-panel-tools').evaluate(tools => {
    const controls = ['.ppin', '.d-max', '.pfmention']
      .map(selector => ({ selector, rect: tools.querySelector(selector)?.getBoundingClientRect() }))
      .filter(({ rect }) => rect && rect.width > 0 && rect.height > 0)
      .sort((a, b) => a.rect.left - b.rect.left);
    const points = [];
    if (controls.length) {
      const first = controls[0].rect;
      points.push({ x: first.left - 4, y: first.top + first.height / 2, name: 'buffer' });
      for (let i = 1; i < controls.length; i++) {
        const previous = controls[i - 1].rect;
        const current = controls[i].rect;
        if (current.left > previous.right) {
          points.push({ x: (previous.right + current.left) / 2, y: current.top + current.height / 2, name: `${controls[i - 1].selector}/${controls[i].selector} gap` });
        }
      }
    }
    return points;
  });
  for (const point of stickyActionPoints) {
    const before = await page.evaluate(() => scrollY);
    await page.mouse.click(point.x, point.y);
    assert.equal(await page.locator('#p1').evaluate(p => window.wbPanel.isOpen(p)), true, `${label}: sticky action ${point.name} preserves panel`);
    assert.equal(await page.evaluate(() => scrollY), before, `${label}: guarded gap does not align`);
  }
  await settlePanelHeader(page);
  const visibleTitlePoint = await page.locator('#p1 > .entry-panel-head > .entry-recap').evaluate(recap => {
    const box = recap.getBoundingClientRect();
    const range = document.createRange(); range.selectNodeContents(recap);
    for (const r of range.getClientRects()) {
      const left = Math.max(r.left, box.left);
      const right = Math.min(r.right, box.right);
      const top = Math.max(r.top, box.top);
      const bottom = Math.min(r.bottom, box.bottom);
      if (right > left && bottom > top) return { x: left + Math.min(2, (right - left) / 2), y: top + (bottom - top) / 2 };
    }
    throw new Error('sticky title has no visible clipped text rect');
  });
  const selected = await page.locator('#p1 .entry-recap').evaluate(title => {
    const range = document.createRange(); range.selectNodeContents(title);
    const selection = getSelection(); selection.removeAllRanges(); selection.addRange(range);
    const before = scrollY; title.click();
    const result = { before, after: scrollY, open: window.wbPanel.isOpen(title.closest('.entry-panel')) };
    selection.removeAllRanges(); return result;
  });
  assert.equal(selected.after, selected.before, label + ': selection prevents alignment');
  assert.equal(selected.open, true, label + ': selection preserves open panel');
  await page.mouse.click(visibleTitlePoint.x, visibleTitlePoint.y);
  assert.equal(await page.locator('#p1').evaluate(p => window.wbPanel.isOpen(p)), true, `${label}: visible clipped sticky title stays open`);
  await assertHeaderAligned(page, label);
  // Mention checks above can leave the shared note editor over the header.
  await page.evaluate(() => BoardPopupComposer.shared().close('fold-fixture'));
  for (const target of ['.entry-recap', '.ptime', ':scope']) {
    await page.evaluate(() => {
      getSelection().removeAllRanges();
      const p = document.querySelector('#p1');
      window.scrollTo({ top: scrollY + p.parentElement.getBoundingClientRect().top + 180, behavior: 'instant' });
    });
    await page.waitForFunction(() => document.querySelector('#p1 > .entry-panel-head').classList.contains('wb-panel-stuck'));
    await settlePanelHeader(page);
    const sum = page.locator('#p1 > .entry-panel-head');
    const point = await sum.evaluate((sum, target) => {
      const node = target === ':scope' ? sum : sum.querySelector(target);
      const r = node.getBoundingClientRect();
      if (target === '.entry-recap' || target === '.ptime') {
        const range = document.createRange(); range.selectNodeContents(node);
        const text = range.getClientRects()[0];
        return { x: Math.max(text.left, r.left) + 2, y: Math.max(text.top, r.top) + Math.min(text.height, r.height) / 2 };
      }
      return { x: target === ':scope' ? r.left + 2 : r.left + r.width / 2, y: target === ':scope' ? r.bottom - 2 : r.top + r.height / 2 };
    }, target);
    await page.mouse.click(point.x, point.y);
    assert.equal(await page.locator('#p1').evaluate(p => window.wbPanel.isOpen(p)), true, `${label}: header ${target} stays open`);
    await assertHeaderAligned(page, label + target);
  }
  const bodyClick = await page.locator('#p1 > .entry-body').evaluate(body => {
    const before = window.scrollY, panel = body.parentElement;
    body.click();
    return { before, after: window.scrollY, open: window.wbPanel.isOpen(panel) };
  });
  assert.equal(bodyClick.after, bodyClick.before, `${label}: body click leaves scrolling untouched`);
  assert.equal(bodyClick.open, true, `${label}: body click leaves panel open`);
  await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }));
  await page.waitForFunction(() => !document.querySelector('#p1 > .entry-panel-head').classList.contains('wb-panel-stuck'));
}

async function assertHeaderAligned(page, label) {
  try { await page.waitForFunction(() => {
    const panel = document.querySelector('#p1');
    const head = panel.closest('.topic').querySelector(':scope > .tophead');
    const clear = (parseFloat(getComputedStyle(head).getPropertyValue('--wb-rail-top')) || 0) + head.offsetHeight;
    return Math.abs(panel.parentElement.getBoundingClientRect().top - clear) <= 2;
  });
  } catch (error) {
    console.error(label, await page.locator('#p1').evaluate(p => ({top:p.parentElement.getBoundingClientRect().top, scrollY, header:p.querySelector('.entry-panel-head').outerHTML, head:p.closest('.topic').querySelector('.tophead').getBoundingClientRect().bottom})));
    throw error;
  }
  assert.equal(await page.locator('#p1').evaluate(p => window.wbPanel.isOpen(p)), true, label + ': aligned panel remains open');
}

async function assertInventoryAdmission(page) {
  // Hydration must restore an explicitly expanded panel, independent of prior fold checks.
  await page.locator('#p1').evaluate(p => window.wbPanel.setOpen(p, false));
  await page.locator('#p1 > .entry-panel-tools > .pchev').click();
  await page.waitForFunction(() => window.wbPanel.isOpen(document.querySelector('#p1')));
  await page.addScriptTag({ url: baseURL + '/virtual.js' });
  await page.evaluate(async () => {
    const host = document.querySelector('#bcol');
    window.wbRail.off();
    host.style.cssText = 'height:650px;overflow-y:auto;position:relative';

    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
  });
  await page.addScriptTag({ url: baseURL + '/rail.js' });
  // Re-run the real fragment chain on the same host/session. form.js
  // replaces wbBindBoard each time; rail must reinstall its admission hook.
  await page.addScriptTag({ url: baseURL + '/form.js' });
  await page.addScriptTag({ url: baseURL + '/form.js' });
  // rail.js registers wbRail.refresh inside wsReadPhase(setup) on the next frame.
  await page.waitForFunction(() => !!(window.wbRail && typeof window.wbRail.refresh === 'function'));
  for (const mode of ['children', 'stashed', 'history', 'bind']) {
    await page.evaluate(async mode => {
      const host = document.querySelector('#bcol'), p = document.querySelector('#p1');
      host.scrollTop = 0;
      const topic = p.closest('.topic'), head = topic.querySelector(':scope > .tophead');
      topic.style.minHeight = topic.getBoundingClientRect().height + 'px';
      window.__shellHeight = topic.style.minHeight;
      const children = [...topic.childNodes].filter(n => n !== head);
      const incoming = topic.cloneNode(true);
      children.forEach(n => n.remove());
      window.wbRail.refresh();
      for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
      if (mode === 'children' || mode === 'stashed') {
        topic.setAttribute('data-wb-virtual', '1');
        window.seedHydration(topic, mode === 'children' ? { children } : { stashed: incoming });
        window.WsBoardVirtual.hydrate(topic, { fromReconcile: true });
      } else {
        children.forEach(n => topic.append(n));
        if (mode === 'bind') window.wbBindBoard(topic);
        else topic.dispatchEvent(new CustomEvent('wbhistoryload', { bubbles: true, detail: { root: topic } }));
      }
      for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
      if (topic.style.minHeight !== window.__shellHeight) throw Error('shell height changed');
      const panel = document.querySelector('#p1');
      host.scrollTop += panel.parentElement.getBoundingClientRect().top - host.getBoundingClientRect().top + 180;
    }, mode);
    try { await page.waitForFunction(() => document.querySelector('#p1 > .entry-panel-head').classList.contains('wb-panel-stuck')); } catch (e) { console.error(mode, await page.evaluate(() => { const p=document.querySelector('#p1'), h=document.querySelector('#bcol'); return {open:window.wbPanel.isOpen(p), top:p.getBoundingClientRect().top, hostTop:h.getBoundingClientRect().top, scroll:h.scrollTop, height:h.scrollHeight, client:h.clientHeight, header:p.querySelector('.entry-panel-head').outerHTML}; })); throw e; }
    const result = await page.evaluate(async () => {
      const host = document.querySelector('#bcol'), sum = document.querySelector('#p1 > .entry-panel-head');
      const tools = document.querySelector('#p1 > .entry-panel-tools');
      let wrap = host.querySelector('.oq-wrap.wb-oq-top');
      if (!wrap) { wrap = document.createElement('div'); wrap.className = 'oq-wrap wb-oq-top'; host.prepend(wrap); }
      wrap.innerHTML = '<button class="oq-pill">↑</button>';
      wrap.style.visibility = 'visible';
      window.wbRail.refresh();
      for (let i = 0; i < 8; i++) await new Promise(requestAnimationFrame);
      const overlap = wrap.querySelector('.oq-pill').getBoundingClientRect().top < sum.getBoundingClientRect().bottom;
      const hidden = [...tools.querySelectorAll('.mref')].every(n => !n.getClientRects().length);
      const oneRow = Math.max(sum.getBoundingClientRect().height, tools.getBoundingClientRect().height) <= parseFloat(getComputedStyle(sum.querySelector('.entry-recap')).lineHeight) + 26;
      host.scrollTop = 0;
      for (let i = 0; i < 8; i++) await new Promise(requestAnimationFrame);
      const clearance = parseFloat(wrap.style.getPropertyValue('--wb-rail-h'));
      const headHeight = sum.closest('.topic').querySelector('.tophead').offsetHeight;
      return { overlap, hidden, oneRow, unstuck: !sum.classList.contains('wb-panel-stuck'), clearance, headHeight };
    });
    assert(!result.overlap && result.hidden && result.oneRow && result.unstuck, mode + ': ' + JSON.stringify(result));
    assert(Math.abs(result.clearance - result.headHeight) <= 2, mode + ': resting pill clears only topic head');
  }
}

// Controlled geometry exercises the production capture handler with real
// pointer events. The panel is 300px wide with its tools in the last 110px;
// every x below is written for ltr and mirrored for rtl.
// The zoom group is pinned visible: the dashboard hides it on closed panels.
async function assertPointerGeometry(page) {
  for (const rtl of [false, true]) {
    const side = rtl ? 'rtl' : 'ltr';
    await page.evaluate(rtl => {
      const start = rtl ? 'right' : 'left', end = rtl ? 'left' : 'right';
      const p = document.createElement('div'); p.id = 'pointer-probe'; p.className = 'entry-panel'; p.dir = rtl ? 'rtl' : 'ltr';
      p.style.cssText = 'position:fixed;top:100px;left:0;width:300px;z-index:9999;background:var(--wb-card)';
      p.innerHTML = `<button type="button" class="entry-panel-head" aria-expanded="false" style="display:block;position:relative;height:190px;padding:0">
          <span class="entry-recap" style="position:absolute;top:45px;${start}:8px;width:180px;word-break:break-all">Short</span>
        </button><span class="entry-panel-tools" style="display:block;position:relative;box-sizing:border-box;width:110px;height:190px;padding:0">
          <button type="button" class="pdg-chip" style="position:absolute;top:104px;${end}:24px;width:40px;height:24px;margin:0">chip</button>
          <a class="mref" href="#probe" style="position:absolute;top:104px;${end}:75px;width:30px;height:24px;margin:0">ref</a>
          <span class="d-zoom-grp" style="display:block;position:absolute;top:45px;${end}:24px;width:40px;height:24px"><button type="button" class="d-min">−</button></span>
          <button type="button" class="d-max" style="display:none">hidden</button>
          <button type="button" class="pchev" aria-expanded="false" style="position:absolute;top:4px;${end}:2px"></button>
        </span><div class="entry-body" hidden>body</div>`;
      document.body.append(p);
      p.querySelector('.entry-panel-tools').addEventListener('click', e => {
        window.probePrevented = e.defaultPrevented;
        if (e.target.closest('a')) e.preventDefault();
      });
    }, rtl);
    const probe = page.locator('#pointer-probe');
    const isOpen = () => probe.evaluate(p => window.wbPanel.isOpen(p));
    const set = open => probe.evaluate((p, open) => { getSelection().removeAllRanges(); window.wbPanel.setOpen(p, open); }, open);
    const click = (x, y) => page.mouse.click(rtl ? 300 - x : x, y);
    // The leftmost tool starts at 195 and the tools span 145..228 vertically,
    // so 175..195 by 133..240 is the misclick buffer beside them.
    const buffer = [[185, 158], [177, 200], [185, 235]];
    for (const [x, y] of buffer) {
      await click(x, y);
      assert.equal(await isOpen(), false, `${side}: buffer beside the tools absorbs ${x},${y}`);
    }
    for (const [x, y] of [[282, 158], [230, 185], [205, 158]]) {
      await click(x, y);
      assert.equal(await isOpen(), false, `${side}: a gap between tools does nothing at ${x},${y}`);
    }
    for (const [x, y] of [[185, 250], [185, 120], [168, 200], [60, 220]]) {
      await set(false);
      await click(x, y);
      assert.equal(await isOpen(), true, `${side}: header outside the buffer opens at ${x},${y}`);
      await click(x, y);
      assert.equal(await isOpen(), true, `${side}: header never folds at ${x},${y}`);
    }
    for (const open of [false, true]) {
      await set(open);
      for (const selector of ['.mref', '.pdg-chip', '.d-min']) {
        const r = await page.locator('#pointer-probe ' + selector).boundingBox();
        await page.evaluate(() => { window.probePrevented = null; });
        await page.mouse.click(r.x + r.width / 2, r.y + r.height / 2);
        assert.equal(await page.evaluate(() => window.probePrevented), false, `${side}: ${selector} arrives uncancelled`);
        assert.equal(await isOpen(), open, `${side}: ${selector} never toggles`);
      }
    }
    await page.locator('#pointer-probe .entry-recap').evaluate(n => { n.textContent = 'Wrapped title words on several lines that end'; });
    const lines = await page.locator('#pointer-probe .entry-recap').evaluate((n, rtl) => {
      const range = document.createRange(); range.selectNodeContents(n);
      return [...range.getClientRects()].map(r => ({ start: rtl ? 300 - r.right : r.left, end: rtl ? 300 - r.left : r.right, y: r.top + r.height / 2 }));
    }, rtl);
    assert(lines.length > 1, side + ': title wraps');
    assert(lines[0].end - 2 > 175 && lines[lines.length - 1].end < 175, side + ': only full title lines reach the buffer ' + JSON.stringify(lines));
    for (const line of lines) {
      await set(false);
      await click(line.start + 2, line.y);
      assert.equal(await isOpen(), true, side + ': each title line opens');
    }
    // Text wins over the buffer; the empty rest of the last line does not.
    await set(false);
    await click(lines[0].end - 2, lines[0].y);
    assert.equal(await isOpen(), true, side + ': title text inside the buffer opens');
    await set(false);
    await click(185, lines[lines.length - 1].y);
    assert.equal(await isOpen(), false, side + ': blank space after the last title line stays absorbed');
    await probe.evaluate(p => p.remove());
  }
}

(async () => {
  const browser = await chromium.launch();
  const errors = [];
  try {
    const scenarios = [
      { name: 'wide-light-1280', route: '/standalone', width: 1280, height: 1100, theme: 'light', dash: false },
      { name: 'wide-dark-1280', route: '/standalone', width: 1280, height: 1100, theme: 'dark', dash: false },
      { name: 'narrow-light-420', route: '/standalone', width: 420, height: 1100, theme: 'light', dash: false },
      { name: 'narrow-dark-420', route: '/standalone', width: 420, height: 1100, theme: 'dark', dash: false },
      { name: 'docked-dashboard-light-1280', route: '/docked', width: 1280, height: 1100, theme: 'light', dash: true },
      { name: 'docked-dashboard-dark-1280', route: '/docked', width: 1280, height: 1100, theme: 'dark', dash: true },
      { name: 'docked-dashboard-light-420', route: '/docked', width: 420, height: 1100, theme: 'light', dash: true },
      { name: 'docked-dashboard-dark-420', route: '/docked', width: 420, height: 1100, theme: 'dark', dash: true },
      { name: 'docked-dashboard-light-360', route: '/docked', width: 360, height: 1100, theme: 'light', dash: true },
      { name: 'docked-dashboard-dark-360', route: '/docked', width: 360, height: 1100, theme: 'dark', dash: true },
    ];
    for (const sc of scenarios) {
      const page = await browser.newPage({ viewport: { width: sc.width, height: sc.height }, colorScheme: sc.theme });
      page.on('pageerror', e => errors.push(`${sc.name}: ${e.message}`));
      await page.goto(baseURL + sc.route);
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), sc.theme);
      await assertPointerGeometry(page);
      await mountFramesAndFoldSecondPanel(page);
      await assertTwoRowPanels(page, sc.name, sc.dash);
      await assertPencilOrder(page, sc.name + ' normal');

      // Use a short title so the generous buffer can be measured independently of text.
      const originalTitle = await page.locator('#p2 .entry-recap').innerHTML();
      await page.locator('#p2 .entry-recap').evaluate(el => { el.textContent = 'Title'; });
      const tools2 = page.locator('#p2 > .entry-panel-tools');
      const p2Open = () => page.locator('#p2').evaluate(p => window.wbPanel.isOpen(p));
      const setP2 = open => page.locator('#p2').evaluate((p, open) => window.wbPanel.setOpen(p, open), open);
      // The header's empty space 16px beside the outermost visible tool.
      const leftBuffer = async () => {
        await tools2.scrollIntoViewIfNeeded();
        const zone = await tools2.evaluate(tools => {
          const first = [...tools.children].filter(el => !el.matches('.pchev') && el.getBoundingClientRect().width > 0)
            .map(el => el.getBoundingClientRect()).sort((a, b) => a.left - b.left)[0];
          const point = { x: first.left - 16, y: first.top + first.height / 2 };
          const hit = document.elementFromPoint(point.x, point.y);
          return { ...point, hit: hit ? hit.outerHTML.slice(0, 120) : null,
            header: !!hit && (tools === hit || tools.parentElement.querySelector(':scope > .entry-panel-head').contains(hit)) };
        });
        assert.equal(zone.header, true, `${sc.name}: the buffer lies on the header row ${JSON.stringify(zone)}`);
        await page.mouse.click(zone.x, zone.y);
      };
      await leftBuffer();
      assert.equal(await p2Open(), false, `${sc.name}: action left buffer absorbs click`);
      if (sc.dash) {
        await tools2.evaluate(tools => {
          const pin = document.createElement('button');
          pin.className = 'ppin'; pin.textContent = 'Pin';
          tools.insertBefore(pin, tools.querySelector('.pfmention'));
          window.__actionHits = [];
          for (const selector of ['.ppin', '.d-max']) tools.querySelector(selector).addEventListener('click', () => window.__actionHits.push(selector));
        });
        await leftBuffer();
        assert.equal(await p2Open(), false, `${sc.name}: pinned action left buffer`);
        for (const selector of ['.ppin', '.d-max']) {
          await tools2.locator(selector).click();
          assert.equal(await p2Open(), false, `${sc.name}: ${selector} does not fold`);
        }
        await assertPencilOrder(page, sc.name + ' pinned');
        assert.deepEqual(await page.evaluate(() => window.__actionHits), ['.ppin', '.d-max'], 'action handlers still receive clicks');
        const between = await tools2.evaluate(tools => {
          const box = tools.getBoundingClientRect();
          const rects = ['.d-max', '.ppin', '.pfmention', '.pchev'].map(selector => tools.querySelector(selector).getBoundingClientRect());
          const points = [{ x: box.right - 2, y: rects[3].top + rects[3].height / 2 }];
          rects.slice(1).forEach((r, i) => {
            if (r.left > rects[i].right) points.push({ x: (rects[i].right + r.left) / 2, y: r.top + r.height / 2 });
          });
          return points;
        });
        assert(between.length > 1, `${sc.name}: tools leave gaps to test`);
        for (const pt of between) {
          await page.mouse.click(pt.x, pt.y);
          assert.equal(await p2Open(), false, `${sc.name}: cluster gap absorbs click`);
        }
        await tools2.locator('.ppin').evaluate(el => el.remove());
      }
      await page.locator('#p2 .entry-recap').evaluate((el, html) => { el.innerHTML = html; }, originalTitle);

      // Verify click targets: .pfmention does not toggle panel open/close;
      // closed headers expand, open headers align, and dedicated controls fold.
      const head2 = page.locator('#p2 > .entry-panel-head');
      const chevron = page.locator('#p2 > .entry-panel-tools > .pchev');
      const expectP2 = async (open, what) => {
        const state = await page.locator('#p2').evaluate(p => [window.wbPanel.isOpen(p), ...[':scope > .entry-panel-head', ':scope > .entry-panel-tools > .pchev'].map(s => p.querySelector(s).getAttribute('aria-expanded'))]);
        assert.deepEqual(state, [open, String(open), String(open)], `${sc.name}: ${what}`);
      };
      await expectP2(false, 'p2 starts collapsed');
      await page.locator('#p2 .pfmention').click({ force: true });
      await expectP2(false, 'mention button does not toggle p2');
      await page.locator('#p2 .entry-recap').click();
      await expectP2(true, 'recap opens collapsed panel');
      await page.locator('#p2 .entry-recap').click();
      await expectP2(true, 'recap keeps panel open');
      await setP2(false);
      await page.mouse.move(0, 0);
      assert.equal(await page.locator('#p2 .pfmention').evaluate(el => getComputedStyle(el).opacity), '1', `${sc.name}: mention visible without hover`);
      await page.evaluate(() => getSelection().removeAllRanges());
      await page.locator('#p2 > .entry-panel-head').scrollIntoViewIfNeeded();
      await settlePanelHeader(page, '#p2 > .entry-panel-head');
      const empty = await head2.evaluate(sum => {
        const r = sum.getBoundingClientRect();
        for (let y = r.top + 3; y < r.bottom - 2; y += 4)
          for (let x = r.left + 3; x < r.left + r.width / 2; x += 4)
            if (document.elementFromPoint(x, y) === sum) return {x, y};
        throw Error('no visible empty header point');
      });
      await page.mouse.click(empty.x, empty.y);
      await expectP2(true, 'empty closed header expands');
      await setP2(false);
      // The mail mark is a plain status icon on the header body: a pointer
      // opens and never folds, and it takes no focus or role of its own.
      const mark = page.locator('#p2 > .entry-panel-head > .pmark');
      assert.deepEqual(await mark.evaluate(el => [el.getAttribute('role'), el.getAttribute('tabindex'), el.getAttribute('aria-expanded'), el.tabIndex]),
        [null, null, null, -1], `${sc.name}: .pmark is no control`);
      await mark.click();
      await expectP2(true, '.pmark click opens');
      await mark.click();
      await expectP2(true, '.pmark click never folds');
      for (const key of ['Enter', 'Space']) {
        await setP2(false);
        await head2.focus();
        await page.keyboard.press(key);
        await expectP2(true, `header ${key} opens`);
        await page.keyboard.press(key);
        await expectP2(true, `header ${key} never folds`);
      }
      await setP2(false);
      await chevron.click();
      await expectP2(true, '.pchev click opens');
      await chevron.click();
      await expectP2(false, '.pchev click closes');
      for (const key of ['Enter', 'Space']) {
        await chevron.focus();
        await page.keyboard.press(key);
        await expectP2(true, `.pchev ${key} opens once`);
        await page.keyboard.press(key);
        await expectP2(false, `.pchev ${key} closes once`);
      }
      await assertStickyPanel(page, sc.name);
      await assertInvariantScroll(page, sc.name);
      if (sc.name === 'wide-light-1280') { await assertPanelMeasurementCost(page); await assertInventoryAdmission(page); }
      if (sc.width === 360) {
        const geometry = await page.locator('#p2').evaluate(panel => {
          const topic = panel.closest('section.topic').getAttribute('data-topic');
          const key = 'panel:' + topic + ':p2';
          // Earlier pointer checks may open this panel's editor, which hides its pill.
          BoardPopupComposer.shared().close('geometry-fixture');
          WsBoardNotes.set(key, {text: 'Long panel note '.repeat(12)});
          WsBoardNotes.syncPills(document);
          const parts = Array.from(panel.querySelectorAll(':scope > .entry-panel-head, :scope > .entry-panel-tools, :scope > [data-panel-note-slot]')), bounds = panel.getBoundingClientRect();
          const controls = Array.from(panel.querySelectorAll(':scope > .entry-panel-tools > :is(.ppin,.d-max,.pfmention,.pchev)'))
            .map(el => el.getBoundingClientRect()).filter(r => r.width && r.height);
          const pill = panel.querySelector(':scope > [data-panel-note-slot] .bpc-pending-pill').getBoundingClientRect();
          return {
            overflow: parts.length !== 3 || [panel, ...parts].some(el => el.scrollWidth > el.clientWidth + 1),
            pillFits: pill.width > 0 && pill.left >= bounds.left && pill.right <= bounds.right + 1,
            controlsFit: controls.every(r => r.left >= bounds.left && r.right <= bounds.right + 1),
            noOverlap: controls.every((r,i) => controls.slice(i+1).every(o => r.right <= o.left || o.right <= r.left || r.bottom <= o.top || o.bottom <= r.top))
          };
        });
        assert.deepEqual(geometry, {overflow:false,pillFits:true,controlsFit:true,noOverlap:true}, sc.name + ': long panel note fits narrow card and preserves controls');
      }


      if (shotsDir) {
        await page.mouse.move(0, 0);
        await page.locator('.wb-history').screenshot({ path: path.join(shotsDir, sc.name + '.png') });
        if (sc.width === 420 && sc.dash) {
          await page.locator('#p1').hover();
          await page.waitForTimeout(200);
          await page.locator('#p1 > .entry-panel-head').screenshot({ path: path.join(shotsDir, sc.name + '-hover.png') });
        }
      }
      console.log(sc.name + ': passed');
      await page.close();
    }
    assert.deepEqual(errors, [], 'browser page errors');
    console.log('panel-header-rows browser acceptance passed');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
