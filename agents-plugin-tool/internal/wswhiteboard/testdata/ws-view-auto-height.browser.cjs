'use strict';
const assert = require('node:assert/strict');

module.exports = async function ({page, open, ready}) {
  async function dimensions(frame) {
    return frame.evaluate(() => {
      const shell = document.querySelector('.wsv-canvas-shell');
      const viewport = shell.querySelector('.wsv-cam-viewport');
      const world = shell.querySelector('.wsv-cam-world');
      const svg = shell.querySelector('.wsv-mmd-svg svg');
      const v = viewport.getBoundingClientRect(), w = world.getBoundingClientRect();
      return {
        height: parseInt(shell.style.getPropertyValue('--wsv-canvas-h'), 10),
        shellH: shell.getBoundingClientRect().height,
        naturalH: Math.ceil(svg.viewBox.baseVal.height) + 38 + 56 + 32,
        worldH: w.height, viewportH: v.height,
        top: w.top - v.top, left: w.left - v.left, right: w.right - v.left,
        viewportW: v.width,
        pannable: viewport.classList.contains('wsv-pannable'),
        minimap: !shell.querySelector('.wsv-minimap').hidden,
        mode: shell.querySelector('[data-dock="fit"]').dataset.mode,
        transform: world.style.transform
      };
    });
  }

  // Observe multiple painted frames after readiness, and count rather than
  // sleep: settled canvases must cause no height writes or doc-frame messages.
  async function stable(frame) {
    const state = await frame.evaluate(async () => {
      const shell = document.querySelector('.wsv-canvas-shell');
      let changes = 0, previous = shell.style.getPropertyValue('--wsv-canvas-h');
      const observer = new MutationObserver(() => {
        const next = shell.style.getPropertyValue('--wsv-canvas-h');
        if (next !== previous) { changes++; previous = next; }
      });
      observer.observe(shell, {attributes: true, attributeFilter: ['style']});
      for (let i = 0; i < 20; i++) await new Promise(requestAnimationFrame);
      observer.disconnect();
      return changes;
    });
    assert.equal(state, 0, 'settled canvas has no height oscillation');
  }

  for (const name of ['auto-small', 'auto-token', 'auto-medium', 'auto-tall', 'auto-explicit', 'auto-explicit-px', 'auto-beats']) {
    const f = await open(name, name === 'auto-beats' ? 640 : 800);
    await ready(f);
    const shell = f.locator('.wsv-canvas-shell');
    const d = await dimensions(f);
    assert.equal(d.mode, '100', name + ' starts readable');
    assert.equal(d.shellH, d.height, name + ' uses pixel height inside article/doc-frame');
    assert.equal(await shell.locator('.wsv-glass-popover,.wsv-side-sheet').count(), 0);
    if (name.startsWith('auto-explicit')) {
      assert.equal(d.height, 480, name + ' preserves LR and explicit height');
      assert(d.right > d.viewportW, 'authored LR remains horizontal');
    } else {
      const floor = name === 'auto-beats' ? 440 : 360;
      assert.equal(d.height, Math.max(floor, Math.min(720, d.naturalH)), JSON.stringify(d));
      if (name === 'auto-small' || name === 'auto-token') assert.equal(d.height, 360);
      if (name === 'auto-medium') assert(d.height > 360 && d.height < 720, JSON.stringify(d));
      if (name !== 'auto-tall' && name !== 'auto-beats') {
        assert.equal(d.pannable, false, 'no spurious overflow ' + JSON.stringify(d));
        assert.equal(d.minimap, false);
        assert(d.top >= 38 && d.top + d.worldH <= d.viewportH - 56, JSON.stringify(d));
        assert(Math.abs(d.top - (38 + (d.viewportH - 38 - 56 - d.worldH) / 2)) < 1, 'centered at 100%');
        assert(d.left >= 24 && d.right <= d.viewportW - 24, 'no horizontal clipping');
      }
    }
    await stable(f);

    if (name === 'auto-medium') {
      // D1: a later card growth batch must recompute natural height after Dagre
      // retries settle, while retaining the original tile DOM.
      await f.evaluate(() => {
        const extra = document.createElement('div');
        extra.style.height = '70px';
        extra.textContent = 'Late card content';
        document.querySelector('.wsv-tile').appendChild(extra);
      });
      await f.waitForFunction(before => parseInt(document.querySelector('.wsv-canvas-shell').style.getPropertyValue('--wsv-canvas-h'), 10) > before, d.height);
      await ready(f);
      const grown = await dimensions(f);
      assert.equal(grown.height, Math.min(720, grown.naturalH));
      assert.equal(grown.pannable, false);
      await stable(f);
      // A valid theme rerender must keep the resolved height and camera stable.
      await page.evaluate(() => switchTheme('light'));
      await f.waitForFunction(() => document.documentElement.dataset.theme === 'light');
      await ready(f);
      assert.equal((await dimensions(f)).height, grown.height);
      await stable(f);
    }
    if (name === 'auto-tall') {
      assert.equal(d.height, 720);
      assert.equal(d.pannable, true);
      assert.equal(d.minimap, true);
      const vp = shell.locator('.wsv-cam-viewport');
      const box = await vp.boundingBox();
      await page.mouse.move(box.x + 45, box.y + 170);
      await page.mouse.down();
      await page.mouse.move(box.x + 45, box.y + 70, {steps: 5});
      await page.mouse.up();
      assert.notEqual((await dimensions(f)).transform, d.transform, 'tall graph pans');
      await shell.press('f');
      await f.waitForFunction(() => document.querySelector('[data-dock="fit"]').dataset.mode === 'fit');
      assert.equal((await dimensions(f)).minimap, false);
      // Standalone fallback expand keeps the oversized diagram reachable.
      await shell.locator('[data-cam="zoom"]').click();
      await f.locator('.wsv-zoom-overlay').waitFor({state: 'visible'});
      await f.locator('.wsv-zoom-overlay').press('Escape');
    }
    if (name === 'auto-beats') {
      assert(d.height >= 440 && d.height <= 720);
      await shell.press('ArrowDown');
      assert.match(await shell.locator('.wsv-beat[data-ws-active="true"]').textContent(), /Last narrative/);
      const before = await page.evaluate(() => events.filter(e => e.wbDoc === 'height').length);
      await stable(f);
      assert.equal(await page.evaluate(() => events.filter(e => e.wbDoc === 'height').length), before, 'doc-frame height transport settles');
      await page.setViewportSize({width: 1280, height: 1200});
      await f.waitForFunction(() => document.querySelector('.wsv-cam-viewport').clientHeight === parseInt(document.querySelector('.wsv-canvas-shell').style.getPropertyValue('--wsv-canvas-h'), 10));
      assert.equal((await dimensions(f)).height, d.height, 'wide beat mode keeps natural height');
      await stable(f);
    }
    console.log('AUTO_HEIGHT', name, JSON.stringify(d));
  }
  const hidden = await open('auto-medium', 800, 'dark', 'display');
  assert.equal(await hidden.locator('.wsv-mmd-svg svg').count(), 0);
  await page.evaluate(() => reveal());
  await ready(hidden);
  const revealed = await dimensions(hidden);
  assert.equal(revealed.height, revealed.naturalH, 'hidden reveal computes exact natural height');
  await stable(hidden);
};
