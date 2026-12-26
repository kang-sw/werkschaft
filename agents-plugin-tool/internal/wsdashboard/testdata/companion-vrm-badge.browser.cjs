// Werkschaft CI 3D lapel pin: real-VRM browser QA (VRM 0.x + 1.0).
//   - the live dashboard overlay fits the pin once by surface raycast on the
//     upperChest/chest bone, on the wearer's left, facing front, for both VRM
//     versions, with sane depth/tilt diagnostics;
//   - Rig Studio "Werkschaft CI Badge" section: toggle, offset/scale sliders and
//     Reset to Auto-Raycast drive the live stage; Save writes calibration.badge
//     and the dashboard overlay rig picks it up.
// When an output dir is passed, writes close-up lapel, oblique, half-body and
// dashboard idle/typing PNGs plus the Studio calibration UI (never committed).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, outDir, vrm0ID, vrm1ID] = process.argv.slice(2);
const shot = name => (outDir ? path.join(outDir, name) : '');

// In-page close-up renderer built from the shipped modules (runtime + WsCompanion
// studio lighting + badge controller) so the camera can frame the lapel freely.
async function renderCloseups(page, runtimeUrl, modelUrl, theme) {
  return page.evaluate(async ({ runtimeUrl, modelUrl, theme }) => {
    const C = window.WsCompanion;
    const rt = await import(runtimeUrl);
    const { THREE, GLTFLoader, VRMLoaderPlugin, VRMUtils } = rt;
    const W = 1000, H = 1000;
    const canvas = document.createElement('canvas');
    canvas.width = W; canvas.height = H;
    const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true, preserveDrawingBuffer: true });
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    renderer.toneMapping = THREE.NoToneMapping;
    renderer.setClearColor(theme === 'dark' ? 0x14171f : 0xe9ecf2, 1);
    const scene = new THREE.Scene();
    const camera = new THREE.PerspectiveCamera(24, 1, 0.01, 20);
    const studio = C.vrmStudio.createStudioLighting({ THREE, scene, renderer });
    studio.applyTheme(theme);
    const loader = new GLTFLoader();
    loader.register(p => new VRMLoaderPlugin(p));
    const buf = await (await fetch(modelUrl, { credentials: 'same-origin' })).arrayBuffer();
    const gltf = await loader.parseAsync(buf, '');
    const vrm = gltf.userData.vrm;
    VRMUtils.removeUnnecessaryVertices(gltf.scene);
    VRMUtils.combineSkeletons(gltf.scene);
    VRMUtils.rotateVRM0(vrm);
    scene.add(vrm.scene);
    const conj = String(vrm.meta?.metaVersion ?? '') === '0' ? -1 : 1;
    const h = vrm.humanoid;
    const rot = (n, x, y, z) => { const b = h.getNormalizedBoneNode(n); if (b) b.rotation.set(conj * x, y, conj * z); };
    rot('leftUpperArm', 0, 0, -1.2);
    rot('rightUpperArm', 0, 0, 1.2);
    rot('leftLowerArm', 0, -0.25, 0);
    rot('rightLowerArm', 0, 0.25, 0);
    vrm.update(0);
    vrm.scene.updateMatrixWorld(true);
    const badge = C.vrmBadge.createBadgeController({ THREE });
    const diag = badge.attach(vrm, {});
    studio.attachPropEnvironment(badge.getPropObjects());
    const out = { diag };
    const P = new THREE.Vector3(...diag.worldPosition);
    const N = new THREE.Vector3(...diag.worldNormal);
    const up = new THREE.Vector3(0, 1, 0);
    const side = new THREE.Vector3().crossVectors(up, N).normalize();
    const snap = (eye, target, fov) => {
      camera.fov = fov;
      camera.position.copy(eye);
      camera.lookAt(target);
      camera.updateProjectionMatrix();
      vrm.update(0);
      renderer.render(scene, camera);
      return canvas.toDataURL('image/png').split(',')[1];
    };
    out.closeup = snap(P.clone().addScaledVector(N, 0.2).addScaledVector(up, 0.02), P, 22);
    out.oblique = snap(P.clone().addScaledVector(N, 0.15).addScaledVector(side, 0.14).addScaledVector(up, 0.03), P, 22);
    out.profile = snap(P.clone().addScaledVector(side, 0.16).addScaledVector(N, 0.03), P, 18);
    const chest = h.getNormalizedBoneNode('upperChest') || h.getNormalizedBoneNode('chest');
    const cpos = chest.getWorldPosition(new THREE.Vector3());
    out.halfbody = snap(new THREE.Vector3(cpos.x, cpos.y + 0.05, cpos.z + 1.25), new THREE.Vector3(cpos.x, cpos.y - 0.02, cpos.z), 30);
    // Spin the chest bone: the pin must stay glued without any per-frame call.
    const raw = h.getRawBoneNode(diag.bone);
    const before = badge.getObject().getWorldPosition(new THREE.Vector3()).sub(raw.getWorldPosition(new THREE.Vector3())).length();
    rot(diag.bone, 0.15, 0.4, 0);
    vrm.update(0);
    vrm.scene.updateMatrixWorld(true);
    const after = badge.getObject().getWorldPosition(new THREE.Vector3()).sub(raw.getWorldPosition(new THREE.Vector3())).length();
    out.rigid = Math.abs(after - before);
    out.drawCalls = renderer.info.render.calls;
    badge.dispose();
    studio.dispose();
    VRMUtils.deepDispose(vrm.scene);
    renderer.dispose();
    return out;
  }, { runtimeUrl, modelUrl, theme });
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  const failures = [];
  const check = (cond, msg) => { if (!cond) failures.push(msg); };
  const summary = {};
  try {
    if (outDir) fs.mkdirSync(outDir, { recursive: true });
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark', deviceScaleFactor: 2 });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const errors = [];
    const page = await context.newPage();
    page.on('pageerror', e => errors.push('dash pageerror: ' + e.message));
    page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    page.on('console', m => { if (m.type() === 'error' && !m.text().includes('404 (Not Found)')) errors.push('dash console: ' + m.location().url + ' ' + m.text()); });
    let runtimeUrl = '';
    const modelUrls = {};
    page.on('request', req => {
      const u = new URL(req.url());
      if (!/\/assets\//.test(u.pathname) || !/\.vrm$/i.test(decodeURIComponent(u.pathname))) return;
      for (const id of [vrm0ID, vrm1ID]) if (u.pathname.includes(encodeURIComponent(id))) modelUrls[id] = u.href;
    });
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });

    const applyPack = async id => {
      await page.evaluate(pid => {
        document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: true, director: 'rules', pack: pid, preset: '' } }));
      }, id);
      await page.waitForFunction(pid => {
        const st = window.WsCompanion?.debugStage?.();
        return st && st.renderer === 'vrm' && st.pack === pid && st.vrm?.loaded && st.vrm.framesRendered >= 6 && st.vrm.badge;
      }, id, { timeout: 60000 });
    };
    const setWidth = async w => {
      await page.evaluate(v => {
        if (window.WsIdeShell) window.WsIdeShell.setWidth(v);
        else document.documentElement.style.setProperty('--rail-w', `${v}px`);
      }, w);
      await page.waitForTimeout(400);
      await page.waitForFunction(() => {
        const v = window.WsCompanion?.debugStage?.()?.vrm;
        return !v || !v.loaded || v.headroomCalibPending === false;
      }, null, { timeout: 8000 }).catch(() => {});
    };
    const settleBeat = async (beat, ms) => {
      for (let i = 0; i < 8; i++) { await page.mouse.move(900 + (i % 3) * 14, 180); await page.waitForTimeout(Math.round(ms / 8)); }
    };
    const anchorClip = async () => page.evaluate(() => {
      const a = window.WsCompanion.getVrmRenderMetrics().anchorRect;
      return { x: Math.round(a.left), y: Math.round(a.top), width: Math.round(a.width), height: Math.round(a.height) };
    });

    const entries = [{ id: vrm1ID, tag: 'vrm1' }, { id: vrm0ID, tag: 'vrm0x' }];
    for (const e of entries) {
      await applyPack(e.id);
      const v = await page.evaluate(() => window.WsCompanion.debugStage().vrm);
      const d = v.badge;
      if (!runtimeUrl) runtimeUrl = await page.evaluate(() => new URL(window.wsCompanionVrmRuntime, location.href).href);
      summary[e.tag] = { dashboard: d, vrmVersion: v.vrmVersion };
      const realSample = process.env[e.tag === 'vrm1' ? 'WS_VRM1_SAMPLE' : 'WS_VRM0_SAMPLE'];
      // Synthetic fixtures have rigid meshes and no skinned chest surface.
      const expectedMethod = realSample ? 'raycast' : 'fallback';
      check(d.attached && d.method === expectedMethod, `${e.tag}: dashboard pin raycast-fitted (${JSON.stringify(d)})`);
      check(['upperChest', 'chest'].includes(d.bone), `${e.tag}: parent bone ${d.bone}`);
      check(d.worldPosition[0] > 0.02, `${e.tag}: wearer's left lapel (+X) x=${d.worldPosition[0]}`);
      check(d.tiltDeg <= 35.01 && d.worldNormal[2] > 0.6, `${e.tag}: faces front within the 35 deg bone-forward clamp n=${d.worldNormal} tilt=${d.tiltDeg}`);
      check(realSample ? d.hits >= 5 : d.hits === 0 && d.meshes === 0, `${e.tag}: >= 5/9 rays hit (${d.hits})`);
      check(realSample ? d.surfaceDepth > 0.02 && d.surfaceDepth < 0.25 : d.surfaceDepth === null, `${e.tag}: chest surface depth ${d.surfaceDepth}`);
      await setWidth(360);
      for (const beat of ['auto', 'typing']) {
        await settleBeat(beat, 900);
        const clip = await anchorClip();
        if (outDir) await page.screenshot({ path: shot(`dash-${e.tag}-${beat === 'auto' ? 'idle' : 'typing'}-360px.png`), clip });
      }
      const modelUrl = modelUrls[e.id];
      check(!!runtimeUrl && !!modelUrl, `${e.tag}: runtime/model URLs captured (${runtimeUrl} ${modelUrl})`);
      if (runtimeUrl && modelUrl) {
        for (const theme of ['dark', 'light']) {
          const r = await renderCloseups(page, runtimeUrl, modelUrl, theme);
          summary[e.tag]['closeup_' + theme] = { diag: r.diag, rigid: r.rigid, drawCalls: r.drawCalls };
          check(r.rigid < 1e-6, `${e.tag}: pin glued to the bone under rotation (${r.rigid})`);
          if (outDir) {
            for (const k of ['closeup', 'oblique', 'profile', 'halfbody']) {
              if (theme === 'light' && k !== 'closeup' && k !== 'halfbody') continue;
              fs.writeFileSync(shot(`${e.tag}-${theme}-${k}.png`), Buffer.from(r[k], 'base64'));
            }
          }
        }
      }
    }

    // ---- Rig Studio calibration UI ------------------------------------------
    const studio = await context.newPage();
    await studio.setViewportSize({ width: 1440, height: 900 });
    studio.on('pageerror', e => errors.push('studio pageerror: ' + e.message));
    studio.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    // The fixture has no remote bridge or Studio agent-session backend.
    studio.on('console', m => { if (m.type() === 'error' && !m.text().includes('404 (Not Found)') && !(['/api/remote/sessions', '/api/companion/studio/session'].includes(new URL(m.location().url || base).pathname) && m.text().includes('503'))) errors.push('studio console: ' + m.location().url + ' ' + m.text()); });
    await studio.goto(base + '/companion/studio?pack=' + encodeURIComponent(vrm0ID));
    await studio.waitForFunction(() => {
      const s = window.WsRigStudio?.getState();
      return s && window.WsRigStudio.getStageDebug() && window.WsRigStudio.getStageDebug().ready && window.WsRigStudio.getStageDebug().renderCount >= 3 && window.WsRigStudio.getStageDebug().badge;
    }, null, { timeout: 60000 });
    await studio.locator('[data-drawer-tab="calibration"]').click();
    await studio.locator('[data-cal-target="ci_badge"]').click();
    await studio.locator('#calibrationStrip').waitFor();
    const stDiag = () => studio.evaluate(() => window.WsRigStudio.getStageDebug().badge);
    const d0 = await stDiag();
    summary.studio = { auto: d0 };
    check(d0.attached && d0.method === (process.env.WS_VRM0_SAMPLE ? 'raycast' : 'fallback'), `studio: auto raycast fit (${JSON.stringify(d0)})`);
    check((await studio.locator('#calibrationStrip .rsa-cal-note').textContent()).length > 0, 'studio: badge attachment status line');
    const setSlider = async (i, val) => studio.evaluate(([idx, v]) => {
      const inp = document.querySelectorAll('#calibrationStrip input[type="range"]')[idx];
      inp.value = String(v);
      inp.dispatchEvent(new Event('input', { bubbles: true }));
      inp.dispatchEvent(new Event('change', { bubbles: true }));
    }, [i, val]);
    // Offset sliders edit whole millimetres; calibration stores metres.
    await setSlider(0, 12);
    await setSlider(1, 6);
    await setSlider(3, 1.2);
    check(/12mm/.test(await studio.locator('#calibrationStrip .rsa-cal-val').first().textContent()), 'studio: offset readout in mm');
    const clipped = await studio.evaluate(() => [...document.querySelectorAll('#calibrationStrip .rsa-cal-row > span:first-child')].filter(l => l.scrollWidth > l.clientWidth + 1).map(l => l.textContent));
    check(clipped.length === 0, `studio: slider labels fit the label column (${clipped})`);
    const d1 = await stDiag();
    check(Math.abs(d1.calibration.offset[0] - 0.012) < 1e-6 && Math.abs(d1.calibration.scale - 1.2) < 1e-6, `studio: sliders drive the stage (${JSON.stringify(d1.calibration)})`);
    check(d1.worldPosition[0] > d0.worldPosition[0] + 0.008, 'studio: X offset slides toward the wearer\'s left');
    if (outDir) await studio.screenshot({ path: shot('studio-calibration-ui.png') });
    const panel = studio.locator('#calibrationStrip');
    if (outDir) await panel.screenshot({ path: shot('studio-calibration-panel.png') });
    await studio.locator('#calibrationStrip input[type="checkbox"]').click({ force: true });
    check((await stDiag()).attached === false, 'studio: toggle hides the pin');
    await studio.locator('#calibrationStrip input[type="checkbox"]').click({ force: true });
    check((await stDiag()).attached === true, 'studio: toggle restores the pin');
    await studio.locator('[data-cal-action="reset"]').click();
    const d2 = await stDiag();
    check(JSON.stringify(d2.localPosition) === JSON.stringify(d0.localPosition), 'studio: Reset to Auto-Raycast restores the auto fit');
    summary.studio.calibrationAfterReset = d2.calibration;
    check((await studio.evaluate(() => window.WsRigStudio.getState().dirtyCount)) === 0, 'studio: reset to defaults is not dirty (pruned)');
    // Save a manual offset and confirm the live dashboard overlay re-fits with it.
    await setSlider(1, -10);
    check((await studio.evaluate(() => window.WsRigStudio.getState().dirtyCount)) === 1, 'studio: manual offset marks calibration dirty');
    const revBefore = await studio.evaluate(() => window.WsRigStudio.getState().rev);
    await studio.locator('#btnSave').click();
    await studio.waitForFunction(prev => {
      const s = window.WsRigStudio.getState();
      return s.dirtyCount === 0 && s.rev !== prev;
    }, revBefore, { timeout: 15000 });
    await applyPack(vrm1ID);
    await applyPack(vrm0ID);
    await page.waitForFunction(() => {
      const b = window.WsCompanion.debugStage()?.vrm?.badge;
      return b && b.calibration && Math.abs(b.calibration.offset[1] + 0.01) < 1e-6;
    }, null, { timeout: 30000 }).catch(() => {});
    const dashAfter = await page.evaluate(() => window.WsCompanion.debugStage().vrm.badge);
    summary.studio.dashboardAfterSave = dashAfter.calibration;
    check(Math.abs(dashAfter.calibration.offset[1] + 0.01) < 1e-6, `dashboard overlay picks up calibration.badge (${JSON.stringify(dashAfter.calibration)})`);
    check(errors.length === 0, 'no page errors: ' + errors.join(' | '));
  } finally {
    await browser.close();
  }
  console.log('BADGE_QA_SUMMARY ' + JSON.stringify(summary));
  if (failures.length) {
    console.error('companion vrm badge browser: FAIL\n - ' + failures.join('\n - '));
    process.exit(1);
  }
  assert.ok(true);
  console.log('companion vrm badge browser: ok');
})().catch(err => { console.error(err); process.exit(1); });
