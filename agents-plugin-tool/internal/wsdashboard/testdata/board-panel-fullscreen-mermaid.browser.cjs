const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const base = process.argv[2];

async function assertMermaidArticleState(frame, label, { expectMax, minWidth }) {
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
  assert(snap.beats[0].text.includes('Surrounding beat prose after diagram.'), `${label}: beat 1 prose`);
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
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', (e) => errors.push('pageerror: ' + e.message));
    page.on('console', (m) => { if (m.type() === 'error') errors.push('console: ' + m.text()); });

    await page.goto(base + '/s/wbfull');
    await page.waitForSelector('details.entry-panel iframe.doc-frame');

    const frame = await (await page.locator('details.entry-panel iframe.doc-frame').elementHandle()).contentFrame();
    await frame.waitForFunction(() => document.querySelectorAll('.wsv-mmd-svg svg').length === 2);

    await assertMermaidArticleState(frame, 'before-max', { expectMax: false, minWidth: 400 });

    // Maximize panel via fullscreen button
    await page.locator('details.entry-panel > summary > .d-max').click();
    await page.waitForFunction(() => document.querySelector('details.entry-panel').hasAttribute('data-max'));
    await frame.waitForFunction(() => {
      if (!document.documentElement.hasAttribute('data-wb-max')) return false;
      const vp = document.querySelector('.wsv-cam-viewport');
      return vp && vp.getBoundingClientRect().width >= 900;
    });

    await assertMermaidArticleState(frame, 'during-max', { expectMax: true, minWidth: 900 });

    // Un-maximize panel
    await page.locator('details.entry-panel > summary > .d-min').click();
    await page.waitForFunction(() => !document.querySelector('details.entry-panel').hasAttribute('data-max'));
    await frame.waitForFunction(() => {
      if (document.documentElement.hasAttribute('data-wb-max')) return false;
      const vp = document.querySelector('.wsv-cam-viewport');
      const w = vp ? vp.getBoundingClientRect().width : 0;
      return w >= 400 && w < 900;
    });

    await assertMermaidArticleState(frame, 'after-unmax', { expectMax: false, minWidth: 400 });
    assert.deepEqual(errors, [], 'unexpected console/page errors: ' + JSON.stringify(errors));
  } finally {
    await browser.close();
  }
})();
