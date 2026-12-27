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
    if (p2) p2.open = false;

    function mount(root) {
      root.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        for (let n = p.parentElement; n; n = n.parentElement) if (n.tagName === 'DETAILS' && !n.open) return;
        const f = document.createElement('iframe');
        for (const a of p.attributes) if (a.name !== 'data-sandbox') f.setAttribute(a.name, a.value);
        f.setAttribute('sandbox', p.dataset.sandbox);
        f.srcdoc = p.dataset.srcdoc;
        p.replaceWith(f);
      });
    }
    document.addEventListener('toggle', e => { if (e.target.open) mount(e.target); }, true);
    window.addEventListener('message', e => {
      if (!e.data || e.data.wbDoc !== 'height') return;
      const f = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === e.source);
      if (f) f.style.height = e.data.height + 'px';
    });
    mount(document);
  });
  await page.waitForTimeout(350);
}

async function settlePanelHeader(page, selector = '#p1 > summary') {
  await page.locator(selector).evaluate(async sum => {
    const chev = sum.querySelector('.pchev');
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
  const checks = await page.locator('details.entry-panel:not(.msg) > summary').evaluateAll(sums => sums.map(sum => {
    const pen = sum.querySelector('.pfmention'), chev = sum.querySelector('.pchev');
    const p = pen.getBoundingClientRect(), c = chev.getBoundingClientRect();
    const controls = [...sum.querySelectorAll('.ppin,.d-max,.d-min,.d-zoom-grp')].map(el => el.getBoundingClientRect()).filter(r => r.width > 0);
    return { adjacent: pen.nextElementSibling === chev, visible: p.width > 0,
      sameRow: Math.abs((p.top + p.bottom) / 2 - (c.top + c.bottom) / 2) <= 1, gap: c.left - p.right,
      controlsBefore: controls.every(r => r.right <= p.left + 1) };
  }));
  for (const check of checks) {
    assert(check.adjacent && check.visible && check.sameRow && check.controlsBefore && check.gap >= -1 && check.gap <= 8,
      label + ': pencil immediately before chevron ' + JSON.stringify(check));
  }
}

async function assertTwoRowPanels(page, label, expectDashboardControls) {
  const metrics = await page.evaluate((expectDash) => {
    const docOverflow = document.documentElement.scrollWidth - window.innerWidth;
    const panels = [...document.querySelectorAll('.wb-entry.panel')].map(article => {
      const details = article.querySelector('.entry-panel');
      const sum = details.querySelector(':scope > summary');
      const recap = sum.querySelector(':scope > .entry-recap');
      const pmeta = sum.querySelector(':scope > .pmeta');
      const pmark = sum.querySelector(':scope > .pmark');
      const pchev = sum.querySelector(':scope > .pchev');
      const dmax = sum.querySelector(':scope > .d-max');
      const rSum = sum.getBoundingClientRect();
      const rRecap = recap.getBoundingClientRect();
      const rMeta = pmeta.getBoundingClientRect();
      const rMark = pmark ? pmark.getBoundingClientRect() : null;
      const rChev = pchev ? pchev.getBoundingClientRect() : null;
      const rDmax = dmax ? dmax.getBoundingClientRect() : null;
      return {
        id: article.id,
        panelId: article.getAttribute('data-panel'),
        open: details.open,
        msg: details.classList.contains('msg'),
        historical: article.classList.contains('historical'),
        sumWidth: rSum.width,
        sumOverflow: sum.scrollWidth - sum.clientWidth,
        articleOverflow: article.scrollWidth - article.clientWidth,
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
    assert(p.sumOverflow <= 1, `${label} ${p.id}: summary horizontal overflow ${p.sumOverflow}`);
    assert(p.articleOverflow <= 1, `${label} ${p.id}: article horizontal overflow ${p.articleOverflow}`);
    assert(p.pmeta.top >= p.recap.bottom - 1, `${label} ${p.id}: .pmeta (${p.pmeta.top}) must sit on row 2 below .entry-recap (${p.recap.bottom})`);
    assert(p.recap.width >= p.sumWidth * 0.62, `${label} ${p.id}: .entry-recap width (${p.recap.width}) squeezed relative to summary (${p.sumWidth})`);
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
      const sum = source.querySelector('summary').cloneNode(true);
      sum.classList.remove('wb-panel-stuck');
      sum.querySelectorAll('[id]').forEach(el => el.removeAttribute('id'));
      const body = document.createElement('div');
      body.className = 'entry-body doc-body'; body.style.height = '100px';
      panel.append(sum, body); article.append(panel);
      source.parentElement.parentElement.append(article);
      window.__costPanels.push(article);
    }
    window.wbRail.refresh();
    for (let i = 0; i < 6; i++) await new Promise(requestAnimationFrame);
    window.__probeCount = 0;
    window.__probeObserver = new MutationObserver(records => {
      for (const record of records) for (const node of record.addedNodes)
        if (node.nodeType === 1 && node.matches('details.entry-panel') && node.style.position === 'absolute') window.__probeCount++;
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
    const p = document.querySelector('#p1'), sum = p.querySelector('summary');
    const body = p.querySelector(':scope > .entry-body');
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
        if (body.getBoundingClientRect().top - sum.getBoundingClientRect().bottom > 1) failures.push('entry gap');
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
    panel.open = true;
    // The fixture supplies dashboard CSS without mounting the cards controller.
    // Supply its pin control so compact geometry covers the complete action row.
    if (document.body.classList.contains('dash') && !panel.querySelector('.ppin')) {
      const pin = document.createElement('button');
      pin.type = 'button'; pin.className = 'ibtn ppin'; pin.textContent = 'Pin';
      panel.querySelector('summary').insertBefore(pin, panel.querySelector('.pfmention'));
    }
    window.__panelBody = panel.querySelector(':scope > .entry-body');
    window.__panelBodyHTML = window.__panelBody.innerHTML;
    window.__panelBodyHeight = window.__panelBody.getBoundingClientRect().height;
    window.scrollTo({ top: window.scrollY + panel.parentElement.getBoundingClientRect().top + 180, behavior: 'instant' });
  });
  try {
    await page.waitForFunction(() => document.querySelector('#p1 > summary').classList.contains('wb-panel-stuck'));
  } catch (error) {
    console.error(label, await page.evaluate(() => {
      const rect = el => el && { top: el.getBoundingClientRect().top, bottom: el.getBoundingClientRect().bottom, height: el.getBoundingClientRect().height };
      const panel = document.querySelector('#p1'), host = document.querySelector('#bcol');
      return { scrollY, innerHeight, scrollHeight: document.scrollingElement.scrollHeight,
        panel: rect(panel), article: rect(panel.parentElement), body: rect(panel.querySelector('.entry-body')),
        summary: rect(panel.querySelector('summary')), head: rect(panel.closest('.topic').querySelector('.tophead')),
        open: panel.open, rail: !!window.wbRail, hostClass: host.className,
        hostOverflow: getComputedStyle(host).overflowY, hostScroll: host.scrollTop, hostHeight: host.clientHeight,
        summaryStyle: getComputedStyle(panel.querySelector('summary')).position };
    }));
    throw error;
  }
  const m = await page.locator('#p1 > summary').evaluate(sum => {
    const title = sum.querySelector('.entry-recap'), mention = sum.querySelector('.pfmention');
    return { height: sum.getBoundingClientRect().height, titleHeight: title.getBoundingClientRect().height,
      stickyTop: sum.getBoundingClientRect().top,
      headBottom: sum.closest('.topic').querySelector('.tophead').getBoundingClientRect().bottom,
      ellipsis: getComputedStyle(title).textOverflow, nowrap: getComputedStyle(title).whiteSpace,
      hiddenMeta: [...sum.querySelectorAll('.pfname, .mref, .pfver, .pdg-chip')].every(el => !el.getClientRects().length),
      controls: ['.pmark', '.pchev', '.pfmention'].concat(document.body.classList.contains('dash') ? ['.ppin', '.d-max'] : []).map(sel => [sel, sum.querySelector(sel).getBoundingClientRect().width]),
      line: parseFloat(getComputedStyle(title).lineHeight), mentionOpacity: getComputedStyle(mention).opacity,
      mentionWidth: mention.getBoundingClientRect().width, bodySame: window.__panelBody === sum.parentElement.querySelector(':scope > .entry-body'),
      bodyHTML: window.__panelBody.innerHTML === window.__panelBodyHTML,
      bodyHeight: window.__panelBody.getBoundingClientRect().height, originalHeight: window.__panelBodyHeight };
  });
  assert(Math.abs(m.stickyTop - m.headBottom) <= 2, `${label}: summary sticks directly below topic head: ${JSON.stringify(m)}`);
  assert(m.hiddenMeta, `${label}: compact header hides secondary metadata`);
  assert.equal(m.ellipsis, 'ellipsis');
  assert.equal(m.nowrap, 'nowrap');
  assert(m.controls.every(([, width]) => width > 0), `${label}: compact controls remain visible`);
  assert(m.titleHeight <= m.line + 2, `${label}: stuck title is one line: ${JSON.stringify(m)}`);
  assert(m.height <= m.line + 26, `${label}: compact summary: ${JSON.stringify(m)}`);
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
    const layers = await page.locator('#p1 > summary').evaluate(sum => {
      const css = getComputedStyle(sum);
      const alpha = css.backgroundColor.startsWith('color(')
        ? Number((css.backgroundColor.match(/\/\s*([\d.]+)/) || [0, 1])[1])
        : Number((css.backgroundColor.match(/rgba\([^,]+,[^,]+,[^,]+,\s*([\d.]+)/) || [0, 1])[1]);
      return { alpha, z: Number(css.zIndex), topic: Number(getComputedStyle(sum.closest('.topic').querySelector('.tophead')).zIndex),
        hits: ['.entry-recap', '.pchev', '.pfmention', '.pmark'].concat(document.body.classList.contains('dash') ? ['.ppin', '.d-max'] : []).map(sel => {
          const el = sum.querySelector(sel), r = el.getBoundingClientRect();
          const hit = document.elementFromPoint(r.x + (sel === '.entry-recap' ? 3 : r.width / 2), r.y + r.height / 2);
          return [sel, sum.contains(hit), hit && hit.outerHTML.slice(0, 250)];
        }) };
    });
    assert.equal(layers.alpha, 1, `${label}: opaque sticky background`);
    assert(layers.z < layers.topic && layers.z < 4, `${label}: header below topic and jump bar`);
    assert(layers.hits.every(([, hit]) => hit), `${label} ${kind}: header hit targets ${JSON.stringify(layers)}`);
    await page.evaluate(() => {
      window.__mentions = [];
      window.wbOpenBoardNote = pen => window.__mentions.push(pen);
    });
    await page.locator('#p1 > summary .pfmention').click();
    assert.equal(await page.evaluate(() => window.__mentions.length), 1, `${label}: scrolled pen reaches popup`);
    await page.locator('#p1 > summary .pchev').click();
    assert.equal(await page.locator('#p1').evaluate(p => p.open), false, `${label}: scrolled fold click works`);
    await page.evaluate(() => {
      document.querySelector('#stacking-probe').remove();
      const p = document.querySelector('#p1'); p.open = true;
      window.scrollTo({ top: window.scrollY + p.parentElement.getBoundingClientRect().top + 500, behavior: 'instant' });
    });
    await page.waitForFunction(() => document.querySelector('#p1 > summary').classList.contains('wb-panel-stuck'));
  }
  await assertPencilOrder(page, label + ' sticky');
  const stickyActionPoints = await page.locator('#p1 > summary').evaluate(sum => {
    const controls = ['.ppin', '.d-max', '.pfmention']
      .map(selector => ({ selector, rect: sum.querySelector(selector)?.getBoundingClientRect() }))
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
    assert.equal(await page.locator('#p1').evaluate(p => p.open), true, `${label}: sticky action ${point.name} preserves panel`);
    assert.equal(await page.evaluate(() => scrollY), before, `${label}: guarded gap does not align`);
  }
  await settlePanelHeader(page);
  const visibleTitlePoint = await page.locator('#p1 > summary .entry-recap').evaluate(recap => {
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
    const result = { before, after: scrollY, open: title.closest('details').open };
    selection.removeAllRanges(); return result;
  });
  assert.equal(selected.after, selected.before, label + ': selection prevents alignment');
  assert.equal(selected.open, true, label + ': selection preserves open panel');
  await page.mouse.click(visibleTitlePoint.x, visibleTitlePoint.y);
  assert.equal(await page.locator('#p1').evaluate(p => p.open), true, `${label}: visible clipped sticky title stays open`);
  await assertHeaderAligned(page, label);
  // Mention checks above can leave the shared note editor over the header.
  await page.evaluate(() => BoardPopupComposer.shared().close('fold-fixture'));
  for (const target of ['.entry-recap', '.ptime', ':scope']) {
    await page.evaluate(() => {
      getSelection().removeAllRanges();
      const p = document.querySelector('#p1');
      window.scrollTo({ top: scrollY + p.parentElement.getBoundingClientRect().top + 180, behavior: 'instant' });
    });
    await page.waitForFunction(() => document.querySelector('#p1 > summary').classList.contains('wb-panel-stuck'));
    await settlePanelHeader(page);
    const sum = page.locator('#p1 > summary');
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
    assert.equal(await page.locator('#p1').evaluate(p => p.open), true, `${label}: header ${target} stays open`);
    await assertHeaderAligned(page, label + target);
  }
  const bodyClick = await page.locator('#p1 > .entry-body').evaluate(body => {
    const before = window.scrollY, panel = body.parentElement;
    body.click();
    return { before, after: window.scrollY, open: panel.open };
  });
  assert.equal(bodyClick.after, bodyClick.before, `${label}: body click leaves scrolling untouched`);
  assert.equal(bodyClick.open, true, `${label}: body click leaves panel open`);
  await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }));
  await page.waitForFunction(() => !document.querySelector('#p1 > summary').classList.contains('wb-panel-stuck'));
}

async function assertHeaderAligned(page, label) {
  try { await page.waitForFunction(() => {
    const panel = document.querySelector('#p1');
    const head = panel.closest('.topic').querySelector(':scope > .tophead');
    const clear = (parseFloat(getComputedStyle(head).getPropertyValue('--wb-rail-top')) || 0) + head.offsetHeight;
    return Math.abs(panel.parentElement.getBoundingClientRect().top - clear) <= 2;
  });
  } catch (error) {
    console.error(label, await page.locator('#p1').evaluate(p => ({top:p.parentElement.getBoundingClientRect().top, scrollY, summary:p.querySelector('summary').outerHTML, head:p.closest('.topic').querySelector('.tophead').getBoundingClientRect().bottom})));
    throw error;
  }
  assert.equal(await page.locator('#p1').evaluate(p => p.open), true, label + ': aligned panel remains open');
}

async function assertInventoryAdmission(page) {
  // Hydration must restore an explicitly expanded panel, independent of prior fold checks.
  await page.locator('#p1').evaluate(p => { p.open = false; });
  await page.locator('#p1 > summary .pchev').click();
  await page.waitForFunction(() => document.querySelector('#p1').open);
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
    try { await page.waitForFunction(() => document.querySelector('#p1 > summary').classList.contains('wb-panel-stuck')); } catch (e) { console.error(mode, await page.evaluate(() => { const p=document.querySelector('#p1'), h=document.querySelector('#bcol'); return {open:p.open, top:p.getBoundingClientRect().top, hostTop:h.getBoundingClientRect().top, scroll:h.scrollTop, height:h.scrollHeight, client:h.clientHeight, summary:p.querySelector('summary').outerHTML}; })); throw e; }
    const result = await page.evaluate(async () => {
      const host = document.querySelector('#bcol'), sum = document.querySelector('#p1 > summary');
      let wrap = host.querySelector('.oq-wrap.wb-oq-top');
      if (!wrap) { wrap = document.createElement('div'); wrap.className = 'oq-wrap wb-oq-top'; host.prepend(wrap); }
      wrap.innerHTML = '<button class="oq-pill">↑</button>';
      wrap.style.visibility = 'visible';
      window.wbRail.refresh();
      for (let i = 0; i < 8; i++) await new Promise(requestAnimationFrame);
      const overlap = wrap.querySelector('.oq-pill').getBoundingClientRect().top < sum.getBoundingClientRect().bottom;
      const hidden = [...sum.querySelectorAll('.mref')].every(n => !n.getClientRects().length);
      const oneRow = sum.getBoundingClientRect().height <= parseFloat(getComputedStyle(sum.querySelector('.entry-recap')).lineHeight) + 26;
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

// Controlled geometry exercises the production capture handler with real pointer events.
async function assertPointerGeometry(page) {
  for (const rtl of [false, true]) {
    await page.evaluate(rtl => {
      const p = document.createElement('details'); p.id = 'pointer-probe'; p.className = 'entry-panel'; p.open = true;
      p.style.cssText = 'position:fixed;top:100px;left:0;width:300px;z-index:9999;background:var(--wb-card)';
      p.innerHTML = `<summary dir="${rtl ? 'rtl' : 'ltr'}" style="display:block;position:relative;height:150px;padding:0">
        <span class="entry-recap" style="position:absolute;top:4px;${rtl ? 'right' : 'left'}:8px;width:110px;white-space:normal">Short</span>
        <span class="pmeta-info" style="position:absolute;top:110px;${rtl ? 'right' : 'left'}:8px"><a class="mref" href="#probe">ref</a><button class="pdg-chip">chip</button></span>
        <span class="d-zoom-grp" style="position:absolute;top:45px;${rtl ? 'left' : 'right'}:24px;width:40px;height:24px"><button class="d-min">−</button></span>
        <button class="d-max" style="display:none">hidden</button>
      </summary>`;
      document.body.append(p);
      p.querySelector('summary').addEventListener('click', e => {
        window.probePrevented = e.defaultPrevented;
        if (e.target.closest('a')) e.preventDefault();
      });
    }, rtl);
    const flipX = x => rtl ? 300 - x : x;
    for (const x of [220, 282, 270]) {
      await page.mouse.click(flipX(x), 158);
      assert.equal(await page.locator('#pointer-probe').evaluate(p => p.open), true, 'action buffers and wrapper preserve panel');
    }
    await page.mouse.click(150, 220);
    assert.equal(await page.locator('#pointer-probe').evaluate(p => p.open), true, 'middle space with left controls stays open');
    await page.locator('#pointer-probe').evaluate(p => { p.open = true; });
    for (const selector of ['.mref', '.pdg-chip', '.d-min']) {
      const r = await page.locator('#pointer-probe ' + selector).boundingBox();
      await page.mouse.click(r.x + r.width / 2, r.y + r.height / 2);
      assert.equal(await page.evaluate(() => window.probePrevented), false, 'native control arrives uncancelled');
      assert.equal(await page.locator('#pointer-probe').evaluate(p => p.open), true);
    }
    await page.locator('#pointer-probe .entry-recap').evaluate(n => { n.innerHTML = '<a class="pfexact" href="#probe">exact</a> <a class="inline-recap" href="#probe">inline</a>'; });
    for (const selector of ['.pfexact', '.inline-recap']) {
      const r = await page.locator('#pointer-probe ' + selector).boundingBox();
      await page.mouse.click(r.x + r.width / 2, r.y + r.height / 2);
      assert.equal(await page.evaluate(() => window.probePrevented), false, 'recap link arrives uncancelled');
      assert.equal(await page.locator('#pointer-probe').evaluate(p => p.open), true);
    }
    await page.locator('#pointer-probe .entry-recap').evaluate(n => { n.textContent = 'Wrapped title words on several lines'; });
    const lines = await page.locator('#pointer-probe .entry-recap').evaluate(n => {
      const range = document.createRange(); range.selectNodeContents(n);
      return [...range.getClientRects()].map(r => ({ x: r.left + 2, y: r.top + r.height / 2 }));
    });
    assert(lines.length > 1, 'title wraps');
    for (const point of lines) {
      await page.mouse.click(point.x, point.y);
      assert.equal(await page.locator('#pointer-probe').evaluate(p => p.open), true, 'each title line stays open');
      await page.locator('#pointer-probe').evaluate(p => { p.open = true; });
    }
    await page.locator('#pointer-probe').evaluate(p => p.remove());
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
      const sum2 = page.locator('#p2 > summary');
      const zone = await sum2.evaluate(sum => {
        const r = sum.querySelector('.pfmention').getBoundingClientRect();
        return { x: r.left - 16, y: r.top + r.height / 2 };
      });
      await page.mouse.click(zone.x, zone.y);
      assert.equal(await page.locator('#p2').evaluate(p => p.open), false, `${sc.name}: action left buffer absorbs click`);
      if (sc.dash) {
        await sum2.evaluate(sum => {
          const pin = document.createElement('button');
          pin.className = 'ppin'; pin.textContent = 'Pin';
          sum.insertBefore(pin, sum.querySelector('.pfmention'));
          window.__actionHits = [];
          for (const selector of ['.ppin', '.d-max']) sum.querySelector(selector).addEventListener('click', () => window.__actionHits.push(selector));
        });
        for (const selector of ['.ppin', '.d-max']) {
          const r = await sum2.locator(selector).boundingBox();
          await page.mouse.click(r.x - 16, r.y + r.height / 2);
          assert.equal(await page.locator('#p2').evaluate(p => p.open), false, `${sc.name}: ${selector} left buffer`);
          await sum2.locator(selector).click();
          assert.equal(await page.locator('#p2').evaluate(p => p.open), false, `${sc.name}: ${selector} does not fold`);
        }
        await assertPencilOrder(page, sc.name + ' pinned');
        // A buffered point may hit an adjacent control; it must still deliver that action.
        const hits = await page.evaluate(() => window.__actionHits);
        assert(hits.includes('.ppin') && hits.includes('.d-max'), 'action handlers still receive clicks');
        const between = await sum2.evaluate(sum => {
          const pin = sum.querySelector('.ppin').getBoundingClientRect();
          const max = sum.querySelector('.d-max').getBoundingClientRect();
          const meta = sum.querySelector('.pfmention').getBoundingClientRect();
          return [
            { x: (pin.right + max.left) / 2, y: pin.top + pin.height / 2 },
            { x: meta.left + 2, y: (max.bottom + meta.top) / 2 }
          ];
        });
        for (const pt of between) {
          await page.mouse.click(pt.x, pt.y);
          assert.equal(await page.locator('#p2').evaluate(p => p.open), false, `${sc.name}: cluster gap absorbs click`);
        }
        await sum2.locator('.ppin').evaluate(el => el.remove());
      }
      await page.locator('#p2 .entry-recap').evaluate((el, html) => { el.innerHTML = html; }, originalTitle);

      // Verify click targets: .pfmention does not toggle panel open/close;
      // closed headers expand, open headers align, and dedicated controls fold.
      const p2 = page.locator('#p2');
      assert.equal(await p2.evaluate(el => el.open), false, `${sc.name}: p2 starts collapsed`);
      await page.locator('#p2 .pfmention').click({ force: true });
      assert.equal(await p2.evaluate(el => el.open), false, `${sc.name}: mention button does not toggle p2`);
      await page.locator('#p2 .entry-recap').click();
      assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: recap opens collapsed panel`);
      await page.locator('#p2 .entry-recap').click();
      assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: recap keeps panel open`);
      await p2.evaluate(p => { p.open = false; });
      await page.mouse.move(0, 0);
      assert.equal(await page.locator('#p2 .pfmention').evaluate(el => getComputedStyle(el).opacity), '1', `${sc.name}: mention visible without hover`);
      await page.evaluate(() => getSelection().removeAllRanges());
      await page.locator('#p2 > summary').scrollIntoViewIfNeeded();
      await settlePanelHeader(page, '#p2 > summary');
      const empty = await page.locator('#p2 > summary').evaluate(sum => {
        const r = sum.getBoundingClientRect();
        for (let y = r.top + 3; y < r.bottom - 2; y += 4)
          for (let x = r.left + 3; x < r.left + r.width / 2; x += 4)
            if (document.elementFromPoint(x, y) === sum) return {x, y};
        throw Error('no visible empty summary point');
      });
      await page.mouse.click(empty.x, empty.y);
      assert.equal(await p2.evaluate(p => p.open), true, sc.name + ': empty closed header expands');
      await p2.evaluate(p => { p.open = false; });
      // The mail mark is header body: it opens and never folds.
      const mark = page.locator('#p2 > summary .pmark');
      await mark.click();
      assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pmark click opens`);
      await mark.click();
      assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pmark click never folds`);
      for (const key of ['Enter', 'Space']) {
        await p2.evaluate(p => { p.open = false; });
        await mark.focus();
        await page.keyboard.press(key);
        assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pmark ${key} opens`);
        await page.keyboard.press(key);
        assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pmark ${key} never folds`);
      }
      await p2.evaluate(p => { p.open = false; });
      const chevron = page.locator('#p2 > summary .pchev');
      await chevron.click();
      assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pchev click opens`);
      await chevron.click();
      assert.equal(await p2.evaluate(el => el.open), false, `${sc.name}: .pchev click closes`);
      for (const key of ['Enter', 'Space']) {
        await chevron.focus();
        await page.keyboard.press(key);
        assert.equal(await p2.evaluate(el => el.open), true, `${sc.name}: .pchev ${key} opens once`);
        await page.keyboard.press(key);
        assert.equal(await p2.evaluate(el => el.open), false, `${sc.name}: .pchev ${key} closes once`);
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
          const sum = panel.querySelector('summary'), bounds = sum.getBoundingClientRect();
          const controls = Array.from(sum.querySelectorAll('.ppin,.d-max,.pfmention'))
            .map(el => el.getBoundingClientRect()).filter(r => r.width && r.height);
          const pill = sum.querySelector('.bpc-pending-pill').getBoundingClientRect();
          return {
            overflow: sum.scrollWidth > sum.clientWidth + 1,
            pillFits: pill.left >= bounds.left && pill.right <= bounds.right + 1,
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
          await page.locator('#p1 > summary').screenshot({ path: path.join(shotsDir, sc.name + '-hover.png') });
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
