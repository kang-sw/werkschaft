const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

const presets = ['ocean', 'meadow', 'city', 'cloud', 'forest', 'earth'];
const hour = value => new Date(2026, 10, 30, value);
const median = values => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];

module.exports = async function verifyVisual({ page, browser, dir, select, floor }) {
  assert.ok(path.isAbsolute(dir), 'WS_STAGE_VISUAL_DIR must be an absolute temporary directory');
  await fs.mkdir(dir, { recursive: true });
  const reference = await browser.newPage();
  const origin = 'https://stage-reference.invalid';
  const root = path.resolve('../../../ai-docs/assets/mockups/261130/companion-rail-window-stage-v3');
  await reference.route(origin + '/**', route => {
    const name = new URL(route.request().url()).pathname.slice(1);
    return route.fulfill({ path: path.join(root, path.basename(name)) });
  });
  await reference.goto(origin + '/index.html');
  const glInfo = await page.evaluate(() => {
    const { gl } = stageProbe;
    const ext = gl.getExtension('WEBGL_debug_renderer_info');
    return {
      renderer: ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER),
      timer: !!gl.getExtension('EXT_disjoint_timer_query_webgl2'),
    };
  });
  console.log('Stage GPU', JSON.stringify(glInfo));
  const hardware = glInfo.timer && !/software|swiftshader|llvmpipe/i.test(glInfo.renderer);

  async function capture(preset, elev, localHour) {
    await page.clock.setFixedTime(hour(localHour));
    await select(page, preset);
    await floor(page, elev);
    return page.evaluate(() => {
      // Trigger a new static frame after setting the clock, even at an
      // unchanged scroll position. Capture inside the same browser task.
      document.dispatchEvent(new Event('visibilitychange'));
      const { gl, win } = stageProbe;
      return { win, height: gl.canvas.height, dpr: Math.min(devicePixelRatio, 1.25), clip: Array.from(gl.getParameter(gl.SCISSOR_BOX)), png: gl.canvas.toDataURL() };
    });
  }

  function save(name, png) {
    return fs.writeFile(path.join(dir, name + '.png'), Buffer.from(png.split(',')[1], 'base64'));
  }

  async function referencePNG(preset, live, localHour) {
    return reference.evaluate(({ preset, win, dpr, y, localHour }) => {
      if (!window.referenceStage) {
        const canvas = document.createElement('canvas');
        window.referenceStage = { canvas, renderer: CrsScenes.create(canvas) };
      }
      const { canvas, renderer } = referenceStage;
      if (renderer.api !== 'WebGL2') throw new Error(renderer.message || renderer.api);
      renderer.resize(win[0], win[1], dpr);
      renderer.render({ preset, time: 0, timeOfDay: localHour, win, visFrom: y / dpr });
      return canvas.toDataURL();
    }, { preset: presets.indexOf(preset), win: live.win, dpr: live.dpr, y: live.clip[1], localHour });
  }

  async function inspect(main, compare, clip) {
    return reference.evaluate(async ({ main, compare, clip }) => {
      async function pixels(src) {
        const img = new Image();
        img.src = src;
        await img.decode();
        const canvas = document.createElement('canvas');
        canvas.width = img.width;
        canvas.height = img.height;
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0);
        return ctx.getImageData(0, 0, img.width, img.height);
      }
      const a = await pixels(main), b = compare && await pixels(compare);
      const start = a.height - clip[1] - clip[3], end = start + clip[3];
      const rows = [];
      let difference = 0, count = 0;
      for (let y = start + 1; y < end - 1; y++) {
        let luminance = 0, blueGreen = 0;
        for (let x = 0; x < a.width; x++) {
          const i = (y * a.width + x) * 4;
          if (b) {
            const j = (y * b.width + x) * 4;
            for (let c = 0; c < 3; c++) difference += Math.abs(a.data[i + c] - b.data[j + c]);
          }
          count++;
          luminance += 0.2126 * a.data[i] + 0.7152 * a.data[i + 1] + 0.0722 * a.data[i + 2];
          blueGreen += a.data[i + 2] - a.data[i + 1];
        }
        rows.push([luminance / a.width, blueGreen / a.width]);
      }
      return { rgbDifference: difference / (count * 3), rows };
    }, { main, compare, clip });
  }

  await page.emulateMedia({ reducedMotion: 'reduce' });
  const matches = [];
  for (const preset of presets) {
    for (const elev of [0, 0.6]) {
      const live = await capture(preset, elev, 12);
      assert.ok(Math.abs(live.win[3] - elev) < 0.005, preset);
      const expected = await referencePNG(preset, live, 12);
      const name = preset + '-' + elev;
      await Promise.all([
        save(name + '-live', live.png),
        save(name + '-reference', expected),
        page.locator('#rail').screenshot({ path: path.join(dir, name + '-rail.png') }),
      ]);
      const { rgbDifference } = await inspect(live.png, expected, live.clip);
      matches.push({ preset, elev, rgbDifference: +rgbDifference.toFixed(3) });
    }
  }
  console.log('Stage reference comparison', JSON.stringify(matches));
  for (const item of matches) assert.ok(Number.isFinite(item.rgbDifference) && item.rgbDifference < 3, JSON.stringify(item));

  const water = [];
  for (const localHour of [12, 23]) {
    let previous = 0;
    for (const elev of [0, 0.3, 0.6, 1]) {
      const live = await capture('midwater', elev, localHour);
      assert.ok(Math.abs(live.win[3] - elev) < 0.005, JSON.stringify(live.win));
      const name = 'midwater-' + localHour + '-' + elev;
      await save(name, live.png);
      if (elev === 0 || elev === 0.6) await page.locator('#rail').screenshot({ path: path.join(dir, name + '-rail.png') });
      const { rows } = await inspect(live.png, null, live.clip);
      const coverage = rows.map((_, i) => i / (rows.length - 1));
      const band = (channel, start, end) => {
        const values = rows.filter((_, i) => coverage[i] >= start && coverage[i] <= end);
        return values.reduce((acc, row) => acc + row[channel], 0) / values.length;
      };
      const separation = Math.hypot(band(0, 0, 0.12) - band(0, 0.88, 1), band(1, 0, 0.12) - band(1, 0.88, 1));
      const lineInPane = (0.46 + 0.525 * elev + 0.04 * elev * (1 - elev)) * live.height;
      const expectedLine = 1 - (lineInPane - live.clip[1]) / live.clip[3];
      let line = 0, edge = -1;
      for (let i = 2; i < rows.length - 2; i++) {
        if (Math.abs(coverage[i] - expectedLine) > 0.10) continue;
        const strength = Math.abs(rows[i + 2][0] - rows[i - 2][0]) + Math.abs(rows[i + 2][1] - rows[i - 2][1]);
        if (strength > edge) { edge = strength; line = coverage[i]; }
      }
      const below = 1 - line;
      water.push({ localHour, elev, separation: +separation.toFixed(2), below: +below.toFixed(3), edge: +edge.toFixed(2) });
      assert.ok(separation >= 5 && edge >= 2 && below > previous, JSON.stringify(water.at(-1)));
      previous = below;
    }
  }
  console.log('Stage midwater separation and underwater fraction', JSON.stringify(water));

  const fullWater = await capture('midwater', 0, 12);
  await page.locator('#rlist').evaluate((list, height) => {
    list.style.maxHeight = height * 0.78 + 'px';
  }, fullWater.win[1]);
  const clippedWater = await capture('midwater', 0, 12);
  await page.locator('#rlist').evaluate(list => list.style.removeProperty('max-height'));
  assert.deepEqual(clippedWater.win, fullWater.win);
  assert.equal(clippedWater.clip[1], fullWater.clip[1]);
  assert.ok(clippedWater.clip[3] < fullWater.clip[3] - 40);
  const overlap = await inspect(clippedWater.png, fullWater.png, clippedWater.clip);
  assert.ok(overlap.rgbDifference < 0.01, 'midwater and fish stay fixed when the clip changes');

  const still = await capture('midwater', 0.3, 12);
  await page.waitForTimeout(1100);
  assert.equal(await page.evaluate(() => stageProbe.gl.canvas.toDataURL()), still.png, 'reduced motion held the static local-time frame');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const moving = await page.evaluate(() => stageProbe.gl.canvas.toDataURL());
  await page.waitForTimeout(1100);
  assert.notEqual(await page.evaluate(() => stageProbe.gl.canvas.toDataURL()), moving, 'live water and fish animate');

  const measurements = [];
  await page.evaluate(() => {
    document.documentElement.style.setProperty('--rail-w', '335px');
  });
  for (const preset of [...presets, 'midwater']) {
    await select(page, preset);
    await page.locator('.rail-companion-window').evaluate(bay => { bay.style.height = '335px'; });
    await floor(page);
    await page.waitForFunction(() => Math.abs(stageProbe.win[0] - 335) <= 2 && stageProbe.win[1] === 335);
    await page.evaluate(() => {
      stageProbe.timing.gpu.length = stageProbe.timing.js.length = 0;
      stageProbe.timing.enabled = true;
    });
    await page.waitForFunction(hardware => (hardware ? stageProbe.timing.gpu : stageProbe.timing.js).length >= 16, hardware);
    const timing = await page.evaluate(() => {
      stageProbe.timing.enabled = false;
      return { ...stageProbe.timing, size: stageProbe.win.slice(0, 2) };
    });
    // Drop the first sample because a query can complete on a later frame.
    measurements.push({ preset, size: timing.size, gpu: median(timing.gpu.slice(1)) ?? null, js: median(timing.js.slice(1)) });
  }
  console.log('Stage timing medians (ms)', JSON.stringify({ hardware, measurements }));
  if (hardware) {
    for (const value of measurements) assert.ok(value.gpu <= 1.2, JSON.stringify(value));
  }

  await select(page, 'off');
  await page.locator('#rail').screenshot({ path: path.join(dir, 'off-rail.png') });
  await select(page, 'ocean', 'messenger');
  await page.locator('#rail').screenshot({ path: path.join(dir, 'messenger-rail.png') });
  await select(page, 'ocean');
  await page.waitForFunction(() => window.WsCompanion?.debugStage?.()?.vrm?.loaded);
  await page.locator('.rail-companion-window').waitFor();
  await floor(page);
  await reference.close();
};
