'use strict';
// Helper regressions for Rig Studio shared backdrop cycling, theme follow,
// 1024x1024 background/snapshot/ink layers, zoom=1 50% pan bounds, and
// controlled-swatch sRGB parity between live WebGL and frozen first pane.
const assert = require('node:assert/strict');

const BACKDROP_CYCLE = ['viewport', 'mid-gray', 'light', 'dark'];

async function fullCanvasHash(page, selector) {
  return page.evaluate(sel => {
    const cv = document.querySelector(sel);
    if (!cv || cv.width <= 0 || cv.height <= 0) return null;
    const data = cv.getContext('2d').getImageData(0, 0, cv.width, cv.height).data;
    let hash = 2166136261;
    let nonZeroAlpha = 0;
    for (let i = 0; i < data.length; i += 4) {
      const a = data[i + 3];
      if (a > 0) nonZeroAlpha++;
      hash = Math.imul(hash ^ data[i], 16777619) >>> 0;
      hash = Math.imul(hash ^ data[i + 1], 16777619) >>> 0;
      hash = Math.imul(hash ^ data[i + 2], 16777619) >>> 0;
      hash = Math.imul(hash ^ a, 16777619) >>> 0;
    }
    return { width: cv.width, height: cv.height, nonZeroAlpha, hash };
  }, selector);
}

function luma([r, g, b]) {
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function assertRgbNear(actual, expected, tol, label) {
  for (let i = 0; i < 3; i++) {
    assert.ok(Math.abs(actual[i] - expected[i]) <= tol,
      `${label}: channel ${i} expected ${expected[i]}±${tol}, got ${JSON.stringify(actual)}`);
  }
  if (expected.length > 3) {
    assert.ok(Math.abs(actual[3] - expected[3]) <= tol,
      `${label}: alpha expected ${expected[3]}±${tol}, got ${JSON.stringify(actual)}`);
  }
}

async function sampleBackdropPoints(page, selector = '#studioMarkupBackground') {
  return page.evaluate(sel => {
    const cv = document.querySelector(sel);
    const ctx = cv.getContext('2d');
    const px = (x, y) => Array.from(ctx.getImageData(x, y, 1, 1).data);
    const midDarkX = 512 + Math.round(0.62 * 512 * Math.SQRT2);
    const midLightX = 512 + Math.round(0.68 * 512 * Math.SQRT2);
    return {
      width: cv.width,
      height: cv.height,
      center: px(512, 430),
      midDark: px(midDarkX, 430),
      midLight: px(midLightX, 430),
      corner: px(0, 1023),
      headerCorner: px(1012, 16),
    };
  }, selector);
}

function assertBackdropPixels(samples, id, theme) {
  assert.equal(samples.width, 1024);
  assert.equal(samples.height, 1024);
  if (id === 'mid-gray') {
    assertRgbNear(samples.center, [92, 98, 112, 255], 2, 'mid-gray center');
    assertRgbNear(samples.corner, [67, 72, 84, 255], 2, 'mid-gray corner');
    assert.ok(luma(samples.center) > luma(samples.corner),
      `mid-gray gradient monotonic: ${JSON.stringify(samples)}`);
    return;
  }
  const effectiveTheme = id === 'light' || id === 'dark' ? id : theme;
  if (effectiveTheme === 'light') {
    assertRgbNear(samples.center, [244, 244, 239, 255], 2, `${id} light center`);
    assertRgbNear(samples.midLight, [228, 229, 224, 255], 2, `${id} light 68%`);
    assertRgbNear(samples.corner, [218, 219, 213, 255], 2, `${id} light corner`);
    assert.ok(luma(samples.center) > luma(samples.midLight) && luma(samples.midLight) > luma(samples.corner),
      `${id} light gradient monotonic: ${JSON.stringify(samples)}`);
  } else {
    assertRgbNear(samples.center, [35, 39, 50, 255], 2, `${id} dark center`);
    assertRgbNear(samples.midDark, [22, 24, 31, 255], 2, `${id} dark 62%`);
    assertRgbNear(samples.corner, [17, 18, 22, 255], 2, `${id} dark corner`);
    assert.ok(luma(samples.center) > luma(samples.midDark) && luma(samples.midDark) > luma(samples.corner),
      `${id} dark gradient monotonic: ${JSON.stringify(samples)}`);
  }
}

async function readBackdropDomState(page) {
  return page.evaluate(() => {
    const btn = document.querySelector('#btnStudioBackdrop');
    const vp = document.querySelector('#vp');
    const markupBtn = document.querySelector('#studioMarkup [data-markup="backdrop"]');
    return {
      btnId: btn?.dataset.backgroundId ?? null,
      vpId: vp?.dataset.backgroundId ?? null,
      markupId: markupBtn?.dataset.backgroundId ?? null,
      btnVar: btn?.style.getPropertyValue('--rsa-backdrop') ?? '',
      vpBg: vp?.style.background ?? '',
      markupVar: markupBtn?.style.getPropertyValue('--rsa-backdrop') ?? '',
    };
  });
}

async function verifyLiveBackdropCycle(page, { setTheme, enterMarkup, settle }) {
  const init = await readBackdropDomState(page);
  assert.equal(init.btnId, 'viewport', '#btnStudioBackdrop defaults to viewport');
  assert.equal(init.vpId, 'viewport', '#vp defaults to viewport');
  assert.match(init.vpBg, /radial-gradient\(/);

  for (const expectedId of ['mid-gray', 'light', 'dark', 'viewport']) {
    await page.locator('#btnStudioBackdrop').click();
    await settle(page);
    const st = await readBackdropDomState(page);
    assert.equal(st.btnId, expectedId, `live cycle button dataset.backgroundId -> ${expectedId}`);
    assert.equal(st.vpId, expectedId, `live cycle #vp dataset.backgroundId -> ${expectedId}`);
    assert.match(st.vpBg, /radial-gradient\(/);
    if (expectedId === 'mid-gray') assert.match(st.vpBg, /#5c6270|rgb\(92,\s*98,\s*112\)/i);
    if (expectedId === 'light') assert.match(st.vpBg, /#f4f4ef|rgb\(244,\s*244,\s*239\)/i);
    if (expectedId === 'dark') assert.match(st.vpBg, /#232732|rgb\(35,\s*39,\s*50\)/i);
  }

  // Theme follow while viewport backdrop is active.
  await setTheme(page, 'light');
  await settle(page);
  const lightVp = await readBackdropDomState(page);
  assert.equal(lightVp.btnId, 'viewport');
  assert.match(lightVp.vpBg, /#f4f4ef|rgb\(244,\s*244,\s*239\)/i);
  await setTheme(page, 'dark');
  await settle(page);
  const darkVp = await readBackdropDomState(page);
  assert.equal(darkVp.btnId, 'viewport');
  assert.match(darkVp.vpBg, /#232732|rgb\(35,\s*39,\s*50\)/i);

  // Live selection carries into markup, and markup [data-markup="backdrop"] shares back to live.
  await page.locator('#btnStudioBackdrop').click();
  assert.equal((await readBackdropDomState(page)).btnId, 'mid-gray');
  await enterMarkup(page);
  assert.equal((await readBackdropDomState(page)).markupId, 'mid-gray');
  assertBackdropPixels(await sampleBackdropPoints(page), 'mid-gray', 'dark');
  for (const expected of ['light', 'dark', 'viewport']) {
    await page.locator('[data-markup="backdrop"]').click();
    await settle(page);
    const st = await readBackdropDomState(page);
    assert.equal(st.btnId, expected);
    assert.equal(st.vpId, expected);
    assert.equal(st.markupId, expected);
    assert.ok(st.markupVar.length > 0);
  }
  await page.locator('[data-markup="cancel"]').click();
  await page.locator('#studioMarkup').waitFor({ state: 'hidden' });
  assert.equal((await readBackdropDomState(page)).btnId, 'viewport');
}

async function verifyMarkupLayersAndBackdrop(page, { setTheme, settle, inkStats }) {
  const layers = await page.evaluate(() => {
    const sheet = document.querySelector('#studioMarkupSheet');
    const bg = document.querySelector('#studioMarkupBackground');
    const snap = document.querySelector('#studioMarkupSnapshot');
    const ink = document.querySelector('#studioMarkupInk');
    const ids = sheet ? Array.from(sheet.children).map(c => c.id) : [];
    const sCtx = snap.getContext('2d');
    const clearBand = sCtx.getImageData(900, 8, 120, 32).data;
    let maxHeaderRightAlpha = 0;
    for (let i = 3; i < clearBand.length; i += 4) {
      if (clearBand[i] > maxHeaderRightAlpha) maxHeaderRightAlpha = clearBand[i];
    }
    return {
      ids,
      bgDims: bg ? [bg.width, bg.height] : null,
      snapDims: snap ? [snap.width, snap.height] : null,
      inkDims: ink ? [ink.width, ink.height] : null,
      maxHeaderRightAlpha,
    };
  });
  assert.deepEqual(layers.ids, ['studioMarkupBackground', 'studioMarkupSnapshot', 'studioMarkupInk']);
  assert.deepEqual(layers.bgDims, [1024, 1024]);
  assert.deepEqual(layers.snapDims, [1024, 1024]);
  assert.deepEqual(layers.inkDims, [1024, 1024]);
  assert.equal(layers.maxHeaderRightAlpha, 0, '#studioMarkupSnapshot must be transparent outside labels/views');

  const inkHashBefore = await fullCanvasHash(page, '#studioMarkupInk');
  const inkBefore = await inkStats(page);
  const snapHashBefore = await fullCanvasHash(page, '#studioMarkupSnapshot');
  assert.ok(inkHashBefore.nonZeroAlpha > 0, 'ink must have pixels before backdrop stress check');

  // Default viewport dark gradient + theme-follow to light and back to dark.
  await setTheme(page, 'dark');
  await settle(page);
  assert.equal((await readBackdropDomState(page)).btnId, 'viewport');
  assertBackdropPixels(await sampleBackdropPoints(page), 'viewport', 'dark');

  await setTheme(page, 'light');
  await settle(page);
  assert.equal((await readBackdropDomState(page)).btnId, 'viewport');
  assertBackdropPixels(await sampleBackdropPoints(page), 'viewport', 'light');

  await setTheme(page, 'dark');
  await settle(page);
  assertBackdropPixels(await sampleBackdropPoints(page), 'viewport', 'dark');

  // Cycle [data-markup=backdrop]: mid-gray (theme-independent), light, dark, viewport.
  await page.locator('[data-markup="backdrop"]').click();
  await settle(page);
  assert.equal((await readBackdropDomState(page)).markupId, 'mid-gray');
  assertBackdropPixels(await sampleBackdropPoints(page), 'mid-gray', 'dark');
  await setTheme(page, 'light');
  await settle(page);
  assertBackdropPixels(await sampleBackdropPoints(page), 'mid-gray', 'light');
  await setTheme(page, 'dark');
  await settle(page);

  await page.locator('[data-markup="backdrop"]').click();
  await settle(page);
  assert.equal((await readBackdropDomState(page)).markupId, 'light');
  assertBackdropPixels(await sampleBackdropPoints(page), 'light', 'dark');

  await page.locator('[data-markup="backdrop"]').click();
  await settle(page);
  assert.equal((await readBackdropDomState(page)).markupId, 'dark');
  assertBackdropPixels(await sampleBackdropPoints(page), 'dark', 'dark');

  await page.locator('[data-markup="backdrop"]').click();
  await settle(page);
  assert.equal((await readBackdropDomState(page)).markupId, 'viewport');
  assertBackdropPixels(await sampleBackdropPoints(page), 'viewport', 'dark');

  assert.deepEqual(await fullCanvasHash(page, '#studioMarkupInk'), inkHashBefore,
    '#studioMarkupInk full hash must be preserved after live backdrop and theme changes');
  assert.deepEqual(await inkStats(page), inkBefore,
    'inkStats must be preserved after live backdrop and theme changes');
  assert.deepEqual(await fullCanvasHash(page, '#studioMarkupSnapshot'), snapHashBefore,
    '#studioMarkupSnapshot full hash must be preserved across backdrop changes');
}

async function waitSheetCenter(page, targetCx, targetCy, tol = 1) {
  await page.waitForFunction(({ cx, cy, tol }) => {
    const sheet = document.querySelector('#studioMarkupSheet');
    if (!sheet) return false;
    const r = sheet.getBoundingClientRect();
    return Math.abs((r.left + r.width / 2) - cx) <= tol &&
      Math.abs((r.top + r.height / 2) - cy) <= tol;
  }, { cx: targetCx, cy: targetCy, tol }, { timeout: 10000 });
}

async function verifyZoom1PanBounds(page, { drawLine, settle }) {
  assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false, 'must start at zoom=1');
  const stageBox = await page.locator('#studioMarkupStage').boundingBox();
  const sheetStart = await page.locator('#studioMarkupSheet').boundingBox();
  const rendered = sheetStart.width;
  const limitX = Math.max(0, (rendered - stageBox.width) / 2) + 0.5 * Math.min(stageBox.width, rendered);
  const limitY = Math.max(0, (rendered - stageBox.height) / 2) + 0.5 * Math.min(stageBox.height, rendered);
  assert.ok(limitX >= rendered * 0.49 && limitY >= rendered * 0.49,
    `expected 50% pan margin at zoom=1: limitX=${limitX} limitY=${limitY} rendered=${rendered}`);

  const inkBefore = await fullCanvasHash(page, '#studioMarkupInk');
  const cx = stageBox.x + stageBox.width / 2;
  const cy = stageBox.y + stageBox.height / 2;
  const startCx = sheetStart.x + sheetStart.width / 2;
  const startCy = sheetStart.y + sheetStart.height / 2;

  await page.keyboard.down('Space');
  const canPanAtZoom1 = await page.evaluate(() =>
    document.querySelector('#studioMarkupStage')?.classList.contains('can-pan') ?? false);
  assert.equal(canPanAtZoom1, true, 'Space at zoom=1 must enable .can-pan');

  await drawLine(page, cx, cy, cx + 45, cy + 30, 6);
  await settle(page);
  const moved = await page.locator('#studioMarkupSheet').boundingBox();
  const dx1 = (moved.x + moved.width / 2) - startCx;
  const dy1 = (moved.y + moved.height / 2) - startCy;
  assert.ok(Math.abs(dx1 - 45) <= 3 && Math.abs(dy1 - 30) <= 3,
    `zoom=1 Space+drag should pan by (+45,+30), got (${dx1},${dy1})`);

  // Saturate positive 50% pan bound.
  await drawLine(page, cx, cy, cx + 2000, cy + 2000, 6);
  await settle(page);
  const maxPos = await page.locator('#studioMarkupSheet').boundingBox();
  const dxMax = (maxPos.x + maxPos.width / 2) - startCx;
  const dyMax = (maxPos.y + maxPos.height / 2) - startCy;
  assert.ok(Math.abs(dxMax - limitX) <= 2.5 && Math.abs(dyMax - limitY) <= 2.5,
    `zoom=1 positive pan bound expected (${limitX},${limitY}), got (${dxMax},${dyMax})`);

  // Saturate negative 50% pan bound.
  await drawLine(page, cx, cy, cx - 2000, cy - 2000, 6);
  await settle(page);
  const maxNeg = await page.locator('#studioMarkupSheet').boundingBox();
  const dxMin = (maxNeg.x + maxNeg.width / 2) - startCx;
  const dyMin = (maxNeg.y + maxNeg.height / 2) - startCy;
  assert.ok(Math.abs(dxMin + limitX) <= 2.5 && Math.abs(dyMin + limitY) <= 2.5,
    `zoom=1 negative pan bound expected (${-limitX},${-limitY}), got (${dxMin},${dyMin})`);

  await page.keyboard.up('Space');
  await page.keyboard.press('0');
  await waitSheetCenter(page, startCx, startCy, 1);
  await settle(page);
  const resetBox = await page.locator('#studioMarkupSheet').boundingBox();
  const dxReset = (resetBox.x + resetBox.width / 2) - startCx;
  const dyReset = (resetBox.y + resetBox.height / 2) - startCy;
  assert.ok(Math.abs(dxReset) <= 2 && Math.abs(dyReset) <= 2,
    `0 key must reset zoom=1 pan to center, got (${dxReset},${dyReset})`);
  assert.deepEqual(await fullCanvasHash(page, '#studioMarkupInk'), inkBefore,
    'zoom=1 Space+drag pan must not alter ink');
}

async function restoreSwatchStage(page) {
  await page.evaluate(() => {
    const saved = window.__markupParityRestore;
    if (!saved) return;
    delete window.__markupParityRestore;
    try {
      const S = window.WsCompanion?._rigStudio;
      const inputs = S?.stage?.getCaptureInputs?.();
      if (saved.probe && inputs?.scene) inputs.scene.remove(saved.probe);
      for (const geo of saved.geos || []) { try { geo.dispose?.(); } catch (_) {} }
      for (const mat of saved.mats || []) { try { mat.dispose?.(); } catch (_) {} }
      for (const [obj, vis] of saved.visibility || []) {
        if (obj) obj.visible = vis;
      }
      if (saved.rendererState && inputs?.renderer) {
        const r = inputs.renderer, st = saved.rendererState;
        r.setRenderTarget(st.target, st.face, st.level);
        r.setViewport(st.viewport.x, st.viewport.y, st.viewport.z, st.viewport.w);
        r.setScissor(st.scissor.x, st.scissor.y, st.scissor.z, st.scissor.w);
        r.setScissorTest(st.scissorTest);
        r.setClearColor(st.clear, st.alpha);
        r.autoClear = st.autoClear;
        r.outputColorSpace = st.outputColorSpace;
        r.toneMapping = st.toneMapping;
      }
      S?.stage?.markActive?.();
    } catch (_) {}
  });
}

async function verifyCaptureSrgbParity(page, { enterMarkup, settle, snapshotStage }) {
  const before = await snapshotStage(page);
  const preVis = await page.evaluate(() => {
    const inputs = window.WsCompanion._rigStudio.stage.getCaptureInputs();
    return {
      sceneChildren: inputs.scene.children.length,
      modelVisible: inputs.model.visible,
      propsVisible: inputs.props.map(o => o.visible),
      helpersVisible: inputs.helpers.map(o => o.visible),
    };
  });

  try {
    const live = await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio;
      const inputs = S.stage.getCaptureInputs();
      const { THREE, renderer, scene, camera, model, props, helpers } = inputs;
      const visibility = [[model, model.visible]];
      for (const o of props) visibility.push([o, o.visible]);
      for (const o of helpers) visibility.push([o, o.visible]);

      const rendererState = {
        target: renderer.getRenderTarget(),
        face: renderer.getActiveCubeFace?.(),
        level: renderer.getActiveMipmapLevel?.(),
        viewport: renderer.getViewport(new THREE.Vector4()),
        scissor: renderer.getScissor(new THREE.Vector4()),
        scissorTest: renderer.getScissorTest(),
        clear: renderer.getClearColor(new THREE.Color()),
        alpha: renderer.getClearAlpha(),
        autoClear: renderer.autoClear,
        outputColorSpace: renderer.outputColorSpace,
        toneMapping: renderer.toneMapping,
      };

      model.visible = false;
      for (const o of props) o.visible = false;
      for (const o of helpers) o.visible = false;

      scene.updateMatrixWorld(true);
      camera.updateMatrixWorld(true);
      const dist = 1.5;
      const halfH = dist * Math.tan(THREE.MathUtils.degToRad((camera.fov || 26) * 0.5));
      const aspect = camera.aspect || 1;
      const side = halfH * 0.16;
      const probe = new THREE.Group();
      probe.name = '__paritySwatchProbe';
      const geos = [], mats = [];
      const specs = [
        { id: 'transOverOpaqueBack', ndcX: -0.5, ndcY: 0, dist: 1.55, order: 1, color: 0x203048, opacity: 1, transparent: false },
        { id: 'transOverOpaqueFront', ndcX: -0.5, ndcY: 0, dist: 1.45, order: 2, color: 0xe89040, opacity: 0.5, transparent: true },
        { id: 'opaqueDark', ndcX: -0.25, ndcY: 0, dist: 1.5, order: 0, color: 0x283244, opacity: 1, transparent: false },
        { id: 'opaqueMid', ndcX: 0, ndcY: 0, dist: 1.5, order: 0, color: 0x6a7b8c, opacity: 1, transparent: false },
        { id: 'translucent', ndcX: 0.25, ndcY: 0, dist: 1.5, order: 0, color: 0xe89040, opacity: 0.5, transparent: true },
        { id: 'transOverTransBack', ndcX: 0.5, ndcY: 0, dist: 1.55, order: 1, color: 0x3080e0, opacity: 0.5, transparent: true },
        { id: 'transOverTransFront', ndcX: 0.5, ndcY: 0, dist: 1.45, order: 2, color: 0xe89040, opacity: 0.5, transparent: true },
      ];
      for (const spec of specs) {
        const d = spec.dist;
        const scale = d / dist;
        const geo = new THREE.PlaneGeometry(side * scale, side * scale);
        const mat = new THREE.MeshBasicMaterial({
          color: spec.color,
          transparent: spec.transparent,
          opacity: spec.opacity,
          depthWrite: !spec.transparent,
          side: THREE.DoubleSide,
          toneMapped: false,
        });
        const mesh = new THREE.Mesh(geo, mat);
        mesh.renderOrder = spec.order;
        const local = new THREE.Vector3(spec.ndcX * halfH * aspect * scale, spec.ndcY * halfH * scale, -d);
        mesh.position.copy(camera.localToWorld(local));
        mesh.quaternion.copy(camera.quaternion);
        probe.add(mesh);
        geos.push(geo);
        mats.push(mat);
      }
      scene.add(probe);
      scene.updateMatrixWorld(true);

      window.__markupParityRestore = { probe, geos, mats, visibility, rendererState };

      // Render synchronously to default framebuffer and read WebGL context pixels.
      const size = renderer.getSize(new THREE.Vector2());
      renderer.setRenderTarget(null);
      renderer.setScissorTest(false);
      renderer.setViewport(0, 0, size.x, size.y);
      renderer.autoClear = true;
      renderer.outputColorSpace = THREE.SRGBColorSpace;
      renderer.toneMapping = THREE.NoToneMapping;
      renderer.setClearColor(0x000000, 0);
      renderer.clear();
      renderer.render(scene, camera);

      const gl = renderer.getContext();
      const dbW = gl.drawingBufferWidth, dbH = gl.drawingBufferHeight;
      const readLive = (ndcX, ndcY) => {
        const px = Math.max(0, Math.min(dbW - 1, Math.round((ndcX * 0.5 + 0.5) * dbW)));
        const py = Math.max(0, Math.min(dbH - 1, Math.round((ndcY * 0.5 + 0.5) * dbH)));
        const buf = new Uint8Array(4);
        gl.readPixels(px, py, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, buf);
        return Array.from(buf);
      };
      const out = {
        aspect,
        transOverOpaque: readLive(-0.5, 0),
        opaqueDark: readLive(-0.25, 0),
        opaqueMid: readLive(0, 0),
        translucent: readLive(0.25, 0),
        transOverTrans: readLive(0.5, 0),
        empty: readLive(0, 0.65),
      };

      // Restore renderer state before captureQuad reads its own previous state.
      renderer.setRenderTarget(rendererState.target, rendererState.face, rendererState.level);
      renderer.setViewport(rendererState.viewport.x, rendererState.viewport.y, rendererState.viewport.z, rendererState.viewport.w);
      renderer.setScissor(rendererState.scissor.x, rendererState.scissor.y, rendererState.scissor.z, rendererState.scissor.w);
      renderer.setScissorTest(rendererState.scissorTest);
      renderer.setClearColor(rendererState.clear, rendererState.alpha);
      renderer.autoClear = rendererState.autoClear;
      renderer.outputColorSpace = rendererState.outputColorSpace;
      renderer.toneMapping = rendererState.toneMapping;
      return out;
    });

    await enterMarkup(page);

    const captured = await page.evaluate(aspect => {
      const snap = document.querySelector('#studioMarkupSnapshot');
      const ctx = snap.getContext('2d');
      const tile = 512, imageHeight = 464, headerY = 72;
      const w = Math.min(tile, imageHeight * aspect), h = Math.min(imageHeight, tile / aspect);
      const vx = (tile - w) / 2, vy = (imageHeight - h) / 2;
      const readSnap = (ndcX, ndcY) => {
        const x = Math.round(vx + (ndcX * 0.5 + 0.5) * w);
        const y = Math.round(headerY + vy + (0.5 - ndcY * 0.5) * h);
        return Array.from(ctx.getImageData(x, y, 1, 1).data);
      };
      return {
        opaqueDark: readSnap(-0.25, 0),
        transOverOpaque: readSnap(-0.5, 0),
        opaqueMid: readSnap(0, 0),
        translucent: readSnap(0.25, 0),
        transOverTrans: readSnap(0.5, 0),
        empty: readSnap(0, 0.65),
      };
    }, live.aspect);

    assert.equal(live.empty[3], 0, `live empty pixel must have alpha=0, got ${JSON.stringify(live.empty)}`);
    assert.equal(captured.empty[3], 0, `captured empty pixel must have alpha=0, got ${JSON.stringify(captured.empty)}`);

    // Opaque swatches: exact sRGB brightness parity between live WebGL and capture foreground.
    assert.equal(captured.opaqueDark[3], 255);
    assert.equal(captured.opaqueMid[3], 255);
    assertRgbNear(live.opaqueDark, [40, 50, 68, 255], 3, 'live opaqueDark');
    assertRgbNear(captured.opaqueDark, live.opaqueDark, 3, 'capture vs live opaqueDark');
    assertRgbNear(live.opaqueMid, [106, 123, 140, 255], 3, 'live opaqueMid');
    assertRgbNear(captured.opaqueMid, live.opaqueMid, 3, 'capture vs live opaqueMid');
    assert.ok(Math.abs(luma(captured.opaqueDark) - luma(live.opaqueDark)) / 255 <= 0.015,
      `opaqueDark luminance mismatch: live=${live.opaqueDark} cap=${captured.opaqueDark}`);
    assert.ok(Math.abs(luma(captured.opaqueMid) - luma(live.opaqueMid)) / 255 <= 0.015,
      `opaqueMid luminance mismatch: live=${live.opaqueMid} cap=${captured.opaqueMid}`);

    // Translucent swatch: capture foreground stores straight sRGB (un-premultiplied) matching live un-premultiplied sRGB.
    assert.ok(captured.translucent[3] >= 120 && captured.translucent[3] <= 136,
      `captured translucent alpha ~128, got ${JSON.stringify(captured.translucent)}`);
    assertRgbNear(captured.translucent, [232, 144, 64], 6, 'captured translucent straight sRGB');
    const unpremul = px => (px[3] > 0 ? [0, 1, 2].map(i => Math.round(px[i] * 255 / px[3])) : [0, 0, 0]);
    const liveUnpremul = unpremul(live.translucent);
    assertRgbNear(captured.translucent, liveUnpremul, 6, 'capture vs live translucent straight sRGB');
    assert.ok(Math.abs(luma(captured.translucent) - luma(liveUnpremul)) / 255 <= 0.025,
      `translucent luminance mismatch: live=${liveUnpremul} cap=${captured.translucent}`);

    // Overlapping translucent-over-opaque (-0.5) and translucent-over-translucent (+0.5): multi-layer sRGB blend parity.
    assert.equal(captured.transOverOpaque[3], 255);
    assertRgbNear(captured.transOverOpaque, live.transOverOpaque, 4, 'capture vs live translucent-over-opaque');
    assert.ok(Math.abs(luma(captured.transOverOpaque) - luma(live.transOverOpaque)) / 255 <= 0.015,
      `transOverOpaque luminance mismatch: live=${live.transOverOpaque} cap=${captured.transOverOpaque}`);

    assert.ok(captured.transOverTrans[3] >= 184 && captured.transOverTrans[3] <= 198,
      `captured transOverTrans alpha ~191, got ${JSON.stringify(captured.transOverTrans)}`);
    const liveOverTransUnpremul = unpremul(live.transOverTrans);
    assertRgbNear(captured.transOverTrans, liveOverTransUnpremul, 6, 'capture vs live translucent-over-translucent straight sRGB');
    assert.ok(Math.abs(luma(captured.transOverTrans) - luma(liveOverTransUnpremul)) / 255 <= 0.025,
      `transOverTrans luminance mismatch: live=${liveOverTransUnpremul} cap=${captured.transOverTrans}`);

    await page.locator('[data-markup="cancel"]').click();
    await page.locator('#studioMarkup').waitFor({ state: 'hidden' });
  } finally {
    if (await page.locator('#studioMarkup').isVisible().catch(() => false)) {
      await page.locator('[data-markup="cancel"]').click().catch(() => {});
    }
    await restoreSwatchStage(page);
    await settle(page);
  }

  const postVis = await page.evaluate(() => {
    const inputs = window.WsCompanion._rigStudio.stage.getCaptureInputs();
    return {
      sceneChildren: inputs.scene.children.length,
      hasProbe: inputs.scene.children.some(c => c.name === '__paritySwatchProbe'),
      modelVisible: inputs.model.visible,
      propsVisible: inputs.props.map(o => o.visible),
      helpersVisible: inputs.helpers.map(o => o.visible),
    };
  });
  assert.equal(postVis.hasProbe, false, 'temporary swatch probe removed');
  assert.deepEqual(
    { sceneChildren: postVis.sceneChildren, modelVisible: postVis.modelVisible, propsVisible: postVis.propsVisible, helpersVisible: postVis.helpersVisible },
    preVis,
    'stage visibility and scene objects restored exactly');
  assert.deepEqual(await snapshotStage(page), before, 'editor stage state unchanged after sRGB parity probe');
}

module.exports = {
  BACKDROP_CYCLE,
  fullCanvasHash,
  sampleBackdropPoints,
  verifyLiveBackdropCycle,
  verifyMarkupLayersAndBackdrop,
  verifyZoom1PanBounds,
  verifyCaptureSrgbParity,
};
