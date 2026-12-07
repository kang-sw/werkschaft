const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const base = process.argv[2];

async function hitClick(locator) {
  assert(await locator.evaluate(el => {
    const r = el.getBoundingClientRect();
    return r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight &&
      el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
  }), 'control fits viewport and wins pointer hit testing');
  await locator.click();
}


async function assertMermaidArticleState(frame, label, { expectMax, minWidth, marker = 'Surrounding beat prose after diagram.' }) {
  const snap = await frame.evaluate(() => {
    const pick = (el) => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      const cs = getComputedStyle(el);
      return {
        x: r.x,
        y: r.y,
        w: r.width,
        h: r.height,
        right: r.right,
        bottom: r.bottom,
        display: cs.display,
        visibility: cs.visibility,
        opacity: cs.opacity,
      };
    };
    const shells = [...document.querySelectorAll('.wsv-canvas-shell')].map((shell) => {
      const main = shell.querySelector('.wsv-canvas-main');
      const vp = shell.querySelector('.wsv-cam-viewport');
      const svg = shell.querySelector('.wsv-mmd-svg svg');
      const camBar = shell.querySelector('.wsv-cam-bar');
      const sceneBar = shell.querySelector('.wsv-scene-bar');
      const zoomBtn = shell.querySelector('[data-cam="zoom"]');
      const slotLayer = shell.querySelector('.wsv-slot-layer');
      return {
        label: shell.getAttribute('aria-label') || '',
        shell: pick(shell),
        main: pick(main),
        vp: pick(vp),
        svg: svg ? {
          ...pick(svg),
          paths: svg.querySelectorAll('path').length,
          nodes: svg.querySelectorAll('.node').length,
        } : null,
        camBar: pick(camBar),
        zoomBtn: pick(zoomBtn),
        scenePillCount: sceneBar ? sceneBar.querySelectorAll('button').length : 0,
        sceneBar: pick(sceneBar),
        slotVisible: slotLayer ? getComputedStyle(slotLayer).visibility : '',
        tileCount: shell.querySelectorAll('.wsv-slot-item').length,
      };
    });
    const beats = [...document.querySelectorAll('.wsv-beat-section')].map((el) => ({
      text: el.textContent.trim(),
      ...pick(el),
    }));
    return {
      wbMax: document.documentElement.hasAttribute('data-wb-max'),
      shells,
      beats,
    };
  });

  assert.equal(snap.wbMax, expectMax, `${label}: expected data-wb-max=${expectMax}`);
  assert.equal(snap.shells.length, 2, `${label}: expected both Mermaid diagrams`);
  assert.equal(snap.beats.length, 2, `${label}: expected both surrounding article beats`);

  for (const beat of snap.beats) {
    assert.equal(beat.visibility, 'visible', `${label}: beat visibility`);
    assert(beat.w >= minWidth, `${label}: beat width ${beat.w} < ${minWidth}`);
    assert(beat.h >= 200, `${label}: beat height ${beat.h} < 200`);
  }
  assert(snap.beats[0].text.includes(marker), `${label}: beat 1 prose`);
  assert(snap.beats[1].text.includes('Trailing beat text stays visible.'), `${label}: beat 2 prose`);

  for (const d of snap.shells) {
    for (const [partName, box] of [['shell', d.shell], ['main', d.main], ['vp', d.vp], ['svg', d.svg], ['camBar', d.camBar], ['zoomBtn', d.zoomBtn]]) {
      assert(box, `${label} (${d.label}): missing ${partName}`);
      assert.equal(box.visibility, 'visible', `${label} (${d.label}): ${partName} visibility`);
      assert.equal(box.opacity, '1', `${label} (${d.label}): ${partName} opacity`);
    }
    assert.equal(d.shell.display, 'grid', `${label} (${d.label}): shell must stay CSS grid`);
    assert(d.shell.w >= minWidth && d.shell.h >= 200, `${label} (${d.label}): shell rect ${d.shell.w}x${d.shell.h}`);
    assert(d.main.w >= minWidth && d.main.h >= 200, `${label} (${d.label}): main rect ${d.main.w}x${d.main.h}`);
    assert(d.vp.w >= minWidth && d.vp.h >= 200, `${label} (${d.label}): viewport rect ${d.vp.w}x${d.vp.h}`);
    assert(d.svg.w > 50 && d.svg.h > 20, `${label} (${d.label}): svg rect ${d.svg.w}x${d.svg.h}`);
    assert(d.svg.paths >= 1 && d.svg.nodes >= 2, `${label} (${d.label}): paths=${d.svg.paths} nodes=${d.svg.nodes}`);
    // Verify SVG and toolbar are inside the non-collapsed viewport bounds (not clipped at x=-35 or w=0).
    assert(d.svg.right > d.vp.x + 20 && d.svg.x < d.vp.right - 20, `${label} (${d.label}): svg outside viewport`);
    assert(d.camBar.w > 10 && d.camBar.h > 10, `${label} (${d.label}): camBar rect ${d.camBar.w}x${d.camBar.h}`);
    assert(d.camBar.x >= d.main.x && d.camBar.right <= d.main.right + 1, `${label} (${d.label}): camBar clipped outside main`);
    assert(d.zoomBtn.w > 10 && d.zoomBtn.h > 10, `${label} (${d.label}): zoomBtn rect ${d.zoomBtn.w}x${d.zoomBtn.h}`);
  }

  // First diagram includes <v:scene> + <v:node> tiles.
  assert(snap.shells[0].scenePillCount >= 1, `${label}: expected scene lens pill`);
  assert(snap.shells[0].sceneBar.w > 10 && snap.shells[0].sceneBar.x >= snap.shells[0].main.x, `${label}: sceneBar clipped`);
  assert.equal(snap.shells[0].slotVisible, 'visible', `${label}: slotLayer visible`);
  assert.equal(snap.shells[0].tileCount, 2, `${label}: 2 custom node tiles`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    // Sandbox documents cannot be inspected from their parent. Sample their
    // rendered focused SVG each animation frame and identify the sender by its
    // WindowProxy in the parent; staged and ordinary source frames are ignored.
    await context.addInitScript(() => {
      if (window === window.top) return;
      function sample() {
        const focused = document.querySelector('.wsv-focused-diagram');
        const svg = focused && focused.querySelector('svg');
        const r = svg && svg.getBoundingClientRect();
        parent.postMessage({ modalPaintSample: true, rendered: !!r && r.width > 0 && r.height > 0 }, '*');
        requestAnimationFrame(sample);
      }
      requestAnimationFrame(sample);
    });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
    page.on('console', (m) => { if (m.type() === 'error') errors.push('console: ' + m.text()); });

    await page.goto(base + '/s/wbfull');
    await page.waitForSelector('details.entry-panel#p1 iframe.doc-frame');

    const originalFrame = await page.locator('details.entry-panel#p1 iframe.doc-frame').elementHandle();
    let frame = await originalFrame.contentFrame();
    await frame.waitForFunction(() => document.querySelectorAll('.wsv-mmd-svg svg').length === 2);

    await assertMermaidArticleState(frame, 'before-max', { expectMax: false, minWidth: 400 });

    // Maximize panel via fullscreen button
    await page.locator('details.entry-panel#p1 > summary > .d-max').click();
    await page.waitForFunction(() => document.querySelector('details.entry-panel#p1').hasAttribute('data-max'));
    await frame.waitForFunction(() => {
      if (!document.documentElement.hasAttribute('data-wb-max')) return false;
      const vp = document.querySelector('.wsv-cam-viewport');
      return vp && vp.getBoundingClientRect().width >= 900;
    });

    await assertMermaidArticleState(frame, 'during-max', { expectMax: true, minWidth: 900 });

    await frame.locator('[data-cam="zoom"]').first().click();
    await page.locator('.wsv-fullscreen').waitFor();
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().locator('.wsv-focused-diagram').waitFor();
    await page.evaluate(() => {
      window.modalSamples = [];
      window.sampleModal = true;
      window.modalPaintSamples = [];
      window.addEventListener('message', e => {
        if (!window.sampleModal || !e.data?.modalPaintSample) return;
        const f = document.querySelector('.wsv-fullscreen-frame:not([data-wsv-staged])');
        if (f && e.source === f.contentWindow) window.modalPaintSamples.push(e.data.rendered);
      });
      window.beforeModalFrame = document.querySelector('.wsv-fullscreen-frame');
      function sample() {
        if (!window.sampleModal) return;
        const f = document.querySelector('.wsv-fullscreen-frame:not([data-wsv-staged])');
        const r = f && f.getBoundingClientRect();
        window.modalSamples.push(document.querySelectorAll('.wsv-fullscreen-frame:not([data-wsv-staged])').length === 1 && !!r && r.width > 0 && r.height > 0);
        requestAnimationFrame(sample);
      }
      requestAnimationFrame(sample);
    });
    // A live board update replaces the fullscreen panel without waiting for
    // the update pill and keeps the Mermaid frame in its maximized size.
    assert.equal(await page.evaluate(() => fetch('/s/wbfull/update', { method: 'POST' }).then(r => r.status)), 204);
    await page.waitForFunction(() => document.querySelector('details.entry-panel#p1[data-max]'));
    await page.waitForFunction(() => document.querySelectorAll('#p1 iframe').length === 1 && document.querySelector('#p1[data-max] iframe:not(.doc-frame-next)')?.dataset.docKey === 'entry:e2');
    const updatedFrame = await (await page.locator('details.entry-panel#p1 iframe.doc-frame').elementHandle()).contentFrame();
    await page.waitForFunction(() => {
      const f = document.querySelector('.wsv-fullscreen-frame:not([data-wsv-staged])');
      return f && f !== window.beforeModalFrame && f.srcdoc.includes('A[Updated]') &&
        document.querySelectorAll('.wsv-fullscreen-frame').length === 1;
    });
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().locator('.wsv-focused-diagram .wsv-mmd-svg svg').first().waitFor();
    assert(await page.evaluate(() => {
      window.sampleModal = false;
      return window.modalSamples.length > 0 && window.modalSamples.every(Boolean) &&
        window.modalPaintSamples.length > 0 && window.modalPaintSamples.every(Boolean);
    }), 'every animation frame retains a visible modal box and rendered focused diagram');
    assert.equal(await page.evaluate(() => window.beforeModalFrame.isConnected), false, 'promoted document removes the original modal iframe');
    console.log('diagram modal: live update retains painted focused diagram through promotion');
    await page.locator('.wsv-fullscreen-close').click();
    // The old document remains available through the history row's own frame.
    assert.equal(await originalFrame.evaluate(f => f.isConnected), false, 'the superseded iframe is removed on reveal');
    const history = page.locator('details[data-key="entry:e1:history"]');
    await history.evaluate(d => { d.open = true; d.dispatchEvent(new Event('toggle', { bubbles: true })); });
    const historyFrame = history.frameLocator('iframe:not(.doc-frame-next)');
    await historyFrame.locator('[data-cam="zoom"]').first().evaluate(btn => btn.click());
    await page.locator('.wsv-fullscreen').waitFor();
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().getByText('Start', { exact: true }).first().waitFor();
    await page.locator('.wsv-fullscreen-close').click();
    frame = updatedFrame;
    await updatedFrame.waitForFunction(() => document.documentElement.hasAttribute('data-wb-max'));
    await updatedFrame.waitForFunction(() => document.body.textContent.includes('Updated panel marker stays live.'));
    await updatedFrame.waitForFunction(() => {
      const vp = document.querySelector('.wsv-cam-viewport');
      return vp && vp.getBoundingClientRect().width >= 900;
    });
    assert.equal(await page.locator('.wb-oq-top .oq-updates:visible').count(), 0, 'fullscreen panel update bypasses the update pill');

    assert.equal(await page.locator('details.entry-panel[data-max]').getAttribute('data-key'), 'entry:e2');
    // The real unified selection-note popup must retain its draft, mention,
    // open state, and editor focus while the maximized panel morphs.
    await updatedFrame.locator('body').evaluate(() => {
      const node = document.body.querySelector('p'), text = node && node.firstChild;
      if (!text) throw new Error('panel selection text missing');
      const range = document.createRange();
      range.setStart(text, 0); range.setEnd(text, Math.min(8, text.length));
      const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(range);
    });
    await page.locator('.wbsel-chip').waitFor({ state: 'visible' });
    await hitClick(page.locator('[data-wbsel-memo]'));
    const popup = page.locator('.bpc-pop');
    await popup.waitFor({ state: 'visible' });
    const editor = page.locator('.bpc-flow .wsc-editor, .bpc-flow textarea:visible').first();
    await editor.fill('fullscreen draft with mention');
    await page.evaluate(() => {
      const p = window.BoardPopupComposer.shared(), h = p.getEditorHandle();
      if (!h || typeof h.setMentions !== 'function') throw new Error('unified editor mention bridge missing');
      h.setMentions([{ id: 'fixture-mention', label: 'fixture mention' }]);
    });
    const popupBefore = await page.evaluate(() => {
      const p = window.BoardPopupComposer.shared(), h = p.getEditorHandle(), e = p.getEditorElement();
      return { open: p.isOpen(), text: p.getValue(), mentions: h.getMentions(), focused: e === document.activeElement || e.contains(document.activeElement) };
    });
    assert.equal(popupBefore.open, true);
    assert.equal(popupBefore.text, 'fullscreen draft with mention');
    assert.equal(popupBefore.mentions.length, 1);
    assert.equal(popupBefore.focused, true);
    assert.equal(await page.evaluate(() => fetch('/s/wbfull/update', { method: 'POST' }).then(r => r.status)), 204);
    await page.waitForFunction(() => document.querySelectorAll('#p1 iframe').length === 1 && document.querySelector('#p1[data-max] iframe:not(.doc-frame-next)')?.dataset.docKey === 'entry:e3');
    const popupAfter = await page.evaluate(() => {
      const p = window.BoardPopupComposer.shared(), h = p.getEditorHandle(), e = p.getEditorElement();
      return { open: p.isOpen(), text: p.getValue(), mentions: h.getMentions(), focused: e === document.activeElement || e.contains(document.activeElement), max: !!document.querySelector('details.entry-panel#p1[data-max]') };
    });
    assert.deepEqual(popupAfter, { open: true, text: 'fullscreen draft with mention', mentions: [{ id: 'fixture-mention', label: 'fixture mention' }], focused: true, max: true }, 'fullscreen morph preserves the unified popup');
    frame = await (await page.locator('details.entry-panel#p1 iframe.doc-frame').elementHandle()).contentFrame();
    await hitClick(popup.locator('.bpc-close'));

    // A diagram modal follows the same logical panel through another append.
    await frame.locator('[data-cam="zoom"]').first().click();
    await page.locator('.wsv-fullscreen').waitFor();
    assert.equal(await page.evaluate(() => fetch('/s/wbfull/update', { method: 'POST' }).then(r => r.status)), 204);
    await page.waitForFunction(() => document.querySelectorAll('#p1 iframe').length === 1 && document.querySelector('#p1[data-max] iframe:not(.doc-frame-next)')?.dataset.docKey === 'entry:e4');
    await page.locator('.wsv-fullscreen').waitFor();
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().locator('.wsv-focused-diagram').waitFor();
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().getByText('RefreshedDiagram', {exact:true}).waitFor();
    await page.locator('.wsv-fullscreen-close').click();
    frame = await (await page.locator('details.entry-panel#p1 iframe.doc-frame').elementHandle()).contentFrame();

    // Un-maximize panel
    await page.locator('details.entry-panel#p1 > summary > .d-min').click();
    await page.waitForFunction(() => !document.querySelector('details.entry-panel#p1').hasAttribute('data-max'));
    await frame.waitForFunction(() => {
      if (document.documentElement.hasAttribute('data-wb-max')) return false;
      const vp = document.querySelector('.wsv-cam-viewport');
      const w = vp ? vp.getBoundingClientRect().width : 0;
      return w >= 400 && w < 900;
    });

    await assertMermaidArticleState(frame, 'after-unmax', { expectMax: false, minWidth: 400, marker: 'Updated panel marker stays live again.' });

    // Leaving fullscreen restores the normal exposed-panel deferral.
    assert.equal(await page.evaluate(() => fetch('/s/wbfull/update', { method: 'POST' }).then(r => r.status)), 204);
    await page.waitForFunction(() => [...document.querySelectorAll('.wb-oq-top .oq-updates')].some(b => !b.hidden));
    await page.locator('.wb-oq-top .oq-updates:visible').click();
    await page.waitForFunction(() => !document.querySelector('.doc-frame-next'));

    // A maximized topic card is not an individual panel exemption.
    await page.locator('section.topic[data-topic="fullscreen-repro"] > .tophead .d-max').dispatchEvent('click');
    await page.waitForFunction(() => document.querySelector('section.topic[data-max]'));
    assert.equal(await page.evaluate(() => fetch('/s/wbfull/update', { method: 'POST' }).then(r => r.status)), 204);
    await page.waitForFunction(() => [...document.querySelectorAll('.wb-oq-top .oq-updates')].some(b => !b.hidden));
    assert.equal(await page.locator('section.topic[data-max]').count(), 1, 'topic card remains maximized while its update is pending');
    await page.locator('section.topic[data-max] > .tophead .d-min').dispatchEvent('click');
    await page.locator('.wb-oq-top .oq-updates:visible').click();
    await page.locator('details.entry-panel#p1 > summary > .d-max').click();
    for (const action of ['unrelated', 'sibling']) {
      await page.evaluate(action => fetch('/s/wbfull/update?action=' + action, { method: 'POST' }), action);
      await page.waitForFunction(() => !!document.querySelector('details.entry-panel[data-max]'));
    }
    const source = page.locator('#p1 iframe.doc-frame:not(.doc-frame-next)');
    await source.contentFrame().locator('[data-cam="zoom"]').first().evaluate(b => b.click());
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().locator('.wsv-focused-diagram').waitFor();
    // Admit the second source only after the first staged frame is connected,
    // in the mutation delivery before any paint or ready message can reveal it.
    await source.evaluate(f => {
      const original = f.srcdoc, key = f.dataset.docKey;
      const replace = label => {
        const n = f.cloneNode(false);
        n.dataset.docKey = label;
        n.srcdoc = original.replaceAll(key, label).replaceAll('Entry node', label);
        f.replaceWith(n);
        f = n;
      };
      const observer = new MutationObserver(() => {
        const staged = document.querySelector('[data-wsv-staged]');
        if (!staged) return;
        observer.disconnect();
        window.supersededModalFrame = staged;
        window.retainedModalFrame = document.querySelector('.wsv-fullscreen-frame:not([data-wsv-staged])');
        replace('LatestDiagram');
      });
      observer.observe(document.body, { childList: true, subtree: true });
      replace('IntermediateDiagram');
    });
    await page.locator('.wsv-fullscreen-frame:not([data-wsv-staged])').contentFrame().getByText('LatestDiagram', { exact: true }).first().waitFor();
    await page.waitForFunction(() => document.querySelectorAll('.wsv-fullscreen-frame').length === 1);
    assert(await page.evaluate(() => window.supersededModalFrame &&
      !window.supersededModalFrame.isConnected && !window.retainedModalFrame.isConnected &&
      document.querySelector('.wsv-fullscreen-frame').srcdoc.includes('LatestDiagram')),
    'in-flight first stage discarded; only latest document promoted');
    console.log('diagram modal: in-flight supersession settles to exactly one latest frame');
    await source.evaluate(f => {
      const observer = new MutationObserver(() => {
        if (!document.querySelector('[data-wsv-staged]')) return;
        observer.disconnect();
        window.closingModalStage = document.querySelector('[data-wsv-staged]');
        document.querySelector('.wsv-fullscreen-close').click();
      });
      observer.observe(document.body, { childList: true, subtree: true });
      const n = f.cloneNode(false);
      n.dataset.docKey = 'ClosingDiagram';
      n.srcdoc = f.srcdoc.replaceAll(f.dataset.docKey, 'ClosingDiagram');
      f.replaceWith(n);
    });
    await page.waitForFunction(() => !document.querySelector('.wsv-fullscreen-frame'));
    assert(await page.evaluate(() => window.closingModalStage && !window.closingModalStage.isConnected),
      'closing during stage discards the pending iframe');
    console.log('diagram modal: close mid-stage leaves no frame');
    await page.evaluate(() => fetch('/s/wbfull/update?action=remove', { method: 'POST' }));
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-board-max'));
    assert.deepEqual(errors, [], 'unexpected console/page errors: ' + JSON.stringify(errors));
  } finally {
    await browser.close();
  }
})();
