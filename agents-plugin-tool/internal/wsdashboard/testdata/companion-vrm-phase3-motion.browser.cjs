// Run by TestCompanionVrmPhase3MotionBrowser against the live Werkschaft dashboard shell.
// Phase 3 verification & Real-VRM 0.x/1.0 Visual QA:
//   - Dark & Light themes at 220 / 280 / 360px rail widths (zero blank frames lit > 1200)
//   - Soul 5-axis mood ambient bridge (sleepy <=0.35, upbeat-warm rapport, tense-focused stress)
//   - Live bleed (reactive knock recoil + directed bleed, <= +48px clamped inside chrome)
//   - Live roam (directed roam stepping out of #rail-companion-slot into viewport & returning)
//   - All 5 interruption guards (<1600px narrow, rail-collapsed, [data-fdim] modal,
//     visibilitychange hidden, session switch): immediate return to docked, shrink-clear,
//     zero ghost pixels outside active scissor, zero .shell-bottom overlap, zero console/page errors
//   - Seamless (1798)=a overlay contracts preserved (.ws-companion-laptop-hit, .ws-companion-quip)
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots, vrm0ID, vrm1ID] = process.argv.slice(2);
const WIDTHS = [220, 280, 360];
const THEMES = ['dark', 'light'];

async function composeGrid(browser, outPath, title, panels, opts = {}) {
  if (!outPath || !panels.length) return;
  fs.mkdirSync(path.dirname(outPath), { recursive: true });
  const cols = opts.cols || panels.length;
  const page = await browser.newPage({ viewport: { width: 2400, height: 1400 }, deviceScaleFactor: 1 });
  const imgData = panels.map(p => ({ label: p.label, src: 'data:image/png;base64,' + p.buf.toString('base64'), maxW: p.maxW || 0 }));
  await page.setContent(`<!doctype html><html><head><style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body { background: #0f1116; color: #e8ecf4; font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", sans-serif; padding: 18px; display: inline-block; }
    h1 { font-size: 15px; font-weight: 700; margin-bottom: 12px; color: #c7d2fe; }
    .grid { display: grid; grid-template-columns: repeat(${cols}, auto); gap: 14px; align-items: start; }
    .card { background: #171a22; border: 1px solid #2b3140; border-radius: 10px; overflow: hidden; display: inline-flex; flex-direction: column; }
    .cap { padding: 7px 11px; font-size: 12px; font-weight: 600; color: #d8dee9; border-bottom: 1px solid #262c3a; background: #1b1f29; max-width: 640px; }
    .card img { display: block; height: auto; image-rendering: auto; }
  </style></head><body><h1>${title}</h1><div class="grid" id="g"></div></body></html>`);
  await page.evaluate(async items => {
    const g = document.getElementById('g');
    for (const it of items) {
      const card = document.createElement('div');
      card.className = 'card';
      const cap = document.createElement('div');
      cap.className = 'cap';
      cap.textContent = it.label;
      const img = document.createElement('img');
      if (it.maxW) img.style.width = it.maxW + 'px';
      await new Promise((res, rej) => { img.onload = res; img.onerror = rej; img.src = it.src; });
      card.append(cap, img);
      g.append(card);
    }
  }, imgData);
  const bodyBox = await page.locator('body').boundingBox();
  await page.setViewportSize({ width: Math.ceil(bodyBox.width), height: Math.ceil(bodyBox.height) });
  await page.screenshot({ path: outPath, fullPage: true });
  await page.close();
}

async function analyzeCanvasDiff(analysisPage, withBuf, withoutBuf, clip, scissor, botbarTop) {
  return analysisPage.evaluate(async ([a, b, cl, sc, botTop]) => {
    const load = async b64 => {
      const blob = await (await fetch('data:image/png;base64,' + b64)).blob();
      const bmp = await createImageBitmap(blob);
      const cv = new OffscreenCanvas(bmp.width, bmp.height);
      const ctx = cv.getContext('2d');
      ctx.drawImage(bmp, 0, 0);
      return ctx.getImageData(0, 0, bmp.width, bmp.height);
    };
    const A = await load(a);
    const B = await load(b);
    const w = A.width, h = A.height;
    let lit = 0, ghostOutside = 0, botOverlap = 0;
    const scLeft = sc ? Math.floor(sc.left - cl.x) - 2 : 0;
    const scTop = sc ? Math.floor(sc.top - cl.y) - 2 : 0;
    const scRight = sc ? Math.ceil(sc.left + sc.width - cl.x) + 2 : w;
    const scBottom = sc ? Math.ceil(sc.top + sc.height - cl.y) + 2 : h;
    const botRelY = Number.isFinite(botTop) ? Math.floor(botTop - cl.y) : h + 10;

    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        const i = (y * w + x) * 4;
        const d = Math.abs(A.data[i] - B.data[i]) + Math.abs(A.data[i + 1] - B.data[i + 1]) + Math.abs(A.data[i + 2] - B.data[i + 2]);
        if (d <= 36) continue;
        lit++;
        if (sc && (x < scLeft || x > scRight || y < scTop || y > scBottom)) ghostOutside++;
        if (y >= botRelY) botOverlap++;
      }
    }
    return { lit, ghostOutside, botOverlap, w, h };
  }, [withBuf.toString('base64'), withoutBuf.toString('base64'), clip, scissor, botbarTop]);
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark', deviceScaleFactor: 1 });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const pageErrors = [];
    const consoleErrors = [];
    const page = await context.newPage();
    page.on('pageerror', e => pageErrors.push(e.message));
    page.on('console', msg => {
      if (msg.type() === 'error') {
        const txt = msg.text();
        if (!txt.includes('404 (Not Found)')) consoleErrors.push(txt);
      }
    });
    const analysisPage = await browser.newPage();
    await analysisPage.setContent('<!doctype html><html><body></body></html>');

    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();

    const applyPack = async packId => {
      await page.evaluate(id => {
        document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: true, director: 'rules', pack: id, preset: '' } }));
      }, packId);
      await page.waitForFunction(id => {
        const st = window.WsCompanion?.debugStage?.();
        return st && st.renderer === 'vrm' && st.pack === id && st.vrm?.loaded && st.vrm.framesRendered >= 6;
      }, packId, { timeout: 30000 });
      await page.waitForTimeout(250);
    };

    const setTheme = async theme => {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(t => { document.documentElement.dataset.theme = t; }, theme);
      await page.waitForFunction(t => window.WsCompanion?.debugStage?.()?.vrm?.studio?.mode === t, theme, { timeout: 3000 });
    };

    const setWidth = async w => {
      await page.evaluate(v => {
        if (window.WsIdeShell) window.WsIdeShell.setWidth(v);
        else document.documentElement.style.setProperty('--rail-w', `${v}px`);
      }, w);
      await page.waitForFunction(v => {
        const slot = document.getElementById('rail-companion-slot')?.getBoundingClientRect();
        return !!(slot && Math.abs(slot.width - v) <= 2);
      }, w, { timeout: 4000 });
      await page.waitForTimeout(200);
    };

    const waitFrames = async n => {
      const start = await page.evaluate(() => window.WsCompanion.debugStage()?.vrm?.framesRendered || 0);
      await page.waitForFunction(target => (window.WsCompanion.debugStage()?.vrm?.framesRendered || 0) >= target, start + n, { timeout: 10000 });
    };

    const captureRegionDiff = async clip => {
      const meta = await page.evaluate(() => {
        const m = window.WsCompanion.getVrmRenderMetrics();
        const bot = document.querySelector('.shell-bottom')?.getBoundingClientRect();
        return { scissor: m?.scissorRect || null, botTop: bot ? bot.top : 9999 };
      });
      const withBuf = await page.screenshot({ clip });
      await page.evaluate(() => { for (const c of document.querySelectorAll('.ws-companion-vrm-canvas')) c.style.visibility = 'hidden'; });
      const withoutBuf = await page.screenshot({ clip });
      await page.evaluate(() => { for (const c of document.querySelectorAll('.ws-companion-vrm-canvas')) c.style.visibility = ''; });
      const stats = await analyzeCanvasDiff(analysisPage, withBuf, withoutBuf, clip, meta.scissor, meta.botTop);
      return { withBuf, stats, scissor: meta.scissor, botTop: meta.botTop };
    };

    const failures = [];
    const check = (cond, msg) => { if (!cond) failures.push(msg); };
    const checkEq = (a, b, msg) => { if (a !== b) failures.push(`${msg} (got ${JSON.stringify(a)}, want ${JSON.stringify(b)})`); };
    const breakoutShots = { dark: [], light: [] };
    const sweepShots = { dark: [], light: [] };
    const summary = {};

    for (const entry of [{ id: vrm1ID, tag: 'VRM 1.0' }, { id: vrm0ID, tag: 'VRM 0.x' }]) {
      await applyPack(entry.id);
      summary[entry.tag] = { themes: {} };

      for (const theme of THEMES) {
        await setTheme(theme);
        summary[entry.tag].themes[theme] = { widths: {}, breakout: {} };

        // 1. Width sweep at 220 / 280 / 360px verifying zero blank frames & zero botbar overlap.
        for (const w of WIDTHS) {
          await setWidth(w);
          await page.evaluate(() => {
            window.WsCompanion.abortVrmBreakout('qa-reset');
            window.WsCompanion.setCoLeadBeat('typing');
          });
          await waitFrames(4);
          const clip = await page.evaluate(() => {
            const a = window.WsCompanion.getVrmRenderMetrics().anchorRect;
            return { x: Math.max(0, Math.round(a.left)), y: Math.max(0, Math.round(a.top)), width: Math.round(a.width), height: Math.round(a.height) };
          });
          const { withBuf, stats } = await captureRegionDiff(clip);
          summary[entry.tag].themes[theme].widths[w] = { lit: stats.lit, ghost: stats.ghostOutside, botOverlap: stats.botOverlap };
          check(stats.lit > 1200, `${entry.tag} ${theme} ${w}px docked blank frame (lit=${stats.lit})`);
          checkEq(stats.ghostOutside, 0, `${entry.tag} ${theme} ${w}px docked ghost pixels`);
          checkEq(stats.botOverlap, 0, `${entry.tag} ${theme} ${w}px docked .shell-bottom overlap`);
          if (shots) {
            sweepShots[theme].push({
              label: `${entry.tag} ${theme} ${w}px · docked · lit=${stats.lit}`,
              buf: withBuf,
              maxW: Math.round(w * 1.15)
            });
          }
        }

        // 2. Focus on 280px for Soul mood + live bleed + live roam visual QA.
        await setWidth(280);
        await page.evaluate(() => {
          window.WsCompanion.setCoLeadBeat('auto');
          window.WsCompanion.setCompanionMood({ energy: 0.22, focus: 0.4, rapport: 0.5, stress: 0.1, empathy: 0.4 });
        });
        await page.waitForTimeout(350);
        await waitFrames(8);
        const sleepyState = await page.evaluate(() => window.WsCompanion.debugStage()?.vrm?.coLead || {});
        checkEq(sleepyState.mood?.label, 'sleepy', `${entry.tag} ${theme}: Soul mood sleepy label`);
        check(sleepyState.sleepyWeight > 0.12, `${entry.tag} ${theme}: low energy mood raises sleepyWeight (${sleepyState.sleepyWeight})`);

        await page.evaluate(() => {
          window.WsCompanion.setCompanionMood({ energy: 0.85, focus: 0.65, rapport: 0.92, stress: 0.1, empathy: 0.7 });
        });
        await waitFrames(8);
        const warmState = await page.evaluate(() => window.WsCompanion.debugStage()?.vrm?.coLead || {});
        checkEq(warmState.mood?.label, 'upbeat-warm', `${entry.tag} ${theme}: Soul mood upbeat-warm label`);

        // 3. Live BLEED choreography (directed bleed -> expanded scissor <= +48px clamped inside chrome).
        await page.evaluate(() => {
          window.WsCompanion.triggerVrmBreakout('bleed', { reason: 'rail-alert', target: 'rail-alert', duration: 6.0 });
        });
        await page.waitForFunction(() => {
          const b = window.WsCompanion.debugStage()?.vrm?.coLead?.breakout;
          return b && b.mode === 'bleed' && b.phase === 'hold';
        }, null, { timeout: 6000 });
        await waitFrames(3);
        const bleedMetrics = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(bleedMetrics.mode, 'bleed', `${entry.tag} ${theme}: mode must enter bleed`);
        check(bleedMetrics.scissorRect.width >= bleedMetrics.anchorRect.width + 32, `${entry.tag} ${theme}: bleed scissor must expand`);
        check(bleedMetrics.scissorRect.top >= bleedMetrics.topbarHeight - 1, `${entry.tag} ${theme}: bleed scissor must stay below topbar`);
        check(bleedMetrics.scissorRect.top + bleedMetrics.scissorRect.height <= bleedMetrics.viewport.height - bleedMetrics.botbarHeight + 1,
          `${entry.tag} ${theme}: bleed scissor must stay above .shell-bottom`);

        const bleedClip = { x: 0, y: Math.max(0, Math.round(bleedMetrics.anchorRect.top - 72)), width: 460, height: Math.min(540, Math.round(960 - Math.max(0, bleedMetrics.anchorRect.top - 72))) };
        const bleedCap = await captureRegionDiff(bleedClip);
        check(bleedCap.stats.lit > 1200, `${entry.tag} ${theme}: bleed blank frame (lit=${bleedCap.stats.lit})`);
        checkEq(bleedCap.stats.ghostOutside, 0, `${entry.tag} ${theme}: bleed ghost pixels outside scissor`);
        checkEq(bleedCap.stats.botOverlap, 0, `${entry.tag} ${theme}: bleed .shell-bottom overlap`);
        summary[entry.tag].themes[theme].breakout.bleed = { lit: bleedCap.stats.lit, ghost: bleedCap.stats.ghostOutside, scissorW: Math.round(bleedMetrics.scissorRect.width), anchorW: Math.round(bleedMetrics.anchorRect.width) };
        if (shots) {
          breakoutShots[theme].push({
            label: `${entry.tag} ${theme} · BLEED (+${Math.round(bleedMetrics.scissorRect.width - bleedMetrics.anchorRect.width)}px) · lit=${bleedCap.stats.lit} · ghost=${bleedCap.stats.ghostOutside}`,
            buf: bleedCap.withBuf,
            maxW: 460
          });
        }

        // 4. Live ROAM choreography (steps out of #rail-companion-slot into viewport).
        const preRoamDock = await page.evaluate(() => ({
          dock: document.querySelector('.ws-companion-dock').getBoundingClientRect().toJSON(),
          gear: document.querySelector('.ws-companion-gear').getBoundingClientRect().toJSON(),
          resize: document.querySelector('.ws-companion-resize').getBoundingClientRect().toJSON()
        }));
        await page.evaluate(() => {
          window.WsCompanion.triggerVrmBreakout('roam', { reason: 'directed-roam', target: 'prop-fetch', duration: 6.0 });
        });
        await page.waitForFunction(() => {
          const b = window.WsCompanion.debugStage()?.vrm?.coLead?.breakout;
          return b && b.mode === 'roam' && b.phase === 'hold' && (b.worldOffset?.dx || 0) >= 0.34;
        }, null, { timeout: 8000 });
        await waitFrames(3);
        const roamDock = await page.evaluate(() => {
          const dockEl = document.querySelector('.ws-companion-dock');
          const gearEl = document.querySelector('.ws-companion-gear');
          const resizeEl = document.querySelector('.ws-companion-resize');
          const hitEl = document.querySelector('.ws-companion-hit');
          return {
            dock: dockEl.getBoundingClientRect().toJSON(),
            gear: gearEl.getBoundingClientRect().toJSON(),
            resize: resizeEl.getBoundingClientRect().toJSON(),
            hit: hitEl.getBoundingClientRect().toJSON(),
            slot: document.getElementById('rail-companion-slot').getBoundingClientRect().toJSON(),
            dockOutsideHit: !hitEl.contains(dockEl),
            gearOutsideHit: !hitEl.contains(gearEl),
            resizeOutsideHit: !hitEl.contains(resizeEl)
          };
        });
        check(roamDock.dockOutsideHit && roamDock.gearOutsideHit && roamDock.resizeOutsideHit,
          `${entry.tag} ${theme}: dock controls and resize grip must live outside .ws-companion-hit`);
        check(roamDock.hit.left > roamDock.slot.left + 40,
          `${entry.tag} ${theme}: .ws-companion-hit must translate right during roam (hit.left=${roamDock.hit.left}, slot.left=${roamDock.slot.left})`);
        check(Math.abs(roamDock.dock.left - preRoamDock.dock.left) < 1 && Math.abs(roamDock.dock.top - preRoamDock.dock.top) < 1,
          `${entry.tag} ${theme}: .ws-companion-dock must not move during roam (${JSON.stringify(preRoamDock.dock)} vs ${JSON.stringify(roamDock.dock)})`);
        check(Math.abs(roamDock.gear.left - preRoamDock.gear.left) < 1 && Math.abs(roamDock.gear.top - preRoamDock.gear.top) < 1,
          `${entry.tag} ${theme}: .ws-companion-gear must not move during roam (${JSON.stringify(preRoamDock.gear)} vs ${JSON.stringify(roamDock.gear)})`);
        check(Math.abs(roamDock.resize.left - preRoamDock.resize.left) < 1 && Math.abs(roamDock.resize.top - preRoamDock.resize.top) < 1,
          `${entry.tag} ${theme}: .ws-companion-resize must not move during roam`);
        check(roamDock.gear.right <= roamDock.resize.left - 4,
          `${entry.tag} ${theme}: .ws-companion-gear and .ws-companion-resize must not overlap`);
        const roamMetrics = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(roamMetrics.mode, 'roam', `${entry.tag} ${theme}: mode must enter roam`);
        check(roamMetrics.scissorRect.width > roamMetrics.anchorRect.width + 80, `${entry.tag} ${theme}: roam scissor must open into viewport`);
        const roamClip = { x: 0, y: Math.max(0, Math.round(roamMetrics.anchorRect.top - 96)), width: 640, height: Math.min(560, Math.round(960 - Math.max(0, roamMetrics.anchorRect.top - 96))) };
        const roamCap = await captureRegionDiff(roamClip);
        check(roamCap.stats.lit > 1200, `${entry.tag} ${theme}: roam blank frame (lit=${roamCap.stats.lit})`);
        checkEq(roamCap.stats.ghostOutside, 0, `${entry.tag} ${theme}: roam ghost pixels outside scissor`);
        checkEq(roamCap.stats.botOverlap, 0, `${entry.tag} ${theme}: roam .shell-bottom overlap`);
        summary[entry.tag].themes[theme].breakout.roam = { lit: roamCap.stats.lit, ghost: roamCap.stats.ghostOutside, scissorW: Math.round(roamMetrics.scissorRect.width) };
        if (shots) {
          breakoutShots[theme].push({
            label: `${entry.tag} ${theme} · ROAM (scissor ${Math.round(roamMetrics.scissorRect.width)}px) · lit=${roamCap.stats.lit} · ghost=${roamCap.stats.ghostOutside}`,
            buf: roamCap.withBuf,
            maxW: 540
          });
        }

        // 5. Return to docked cleanly via abort and verify zero ghost pixels outside docked scissor.
        await page.evaluate(() => window.WsCompanion.abortVrmBreakout('qa-return'));
        await waitFrames(4);
        const postDockedCap = await captureRegionDiff(roamClip);
        check(postDockedCap.stats.lit > 1200, `${entry.tag} ${theme}: post-roam docked frame blank (lit=${postDockedCap.stats.lit})`);
        checkEq(postDockedCap.stats.ghostOutside, 0, `${entry.tag} ${theme}: post-roam ghost pixels outside docked scissor`);
      }

      // 6. Test all 5 live interruption guards on VRM 1.0 (Dark 280px).
      if (entry.tag === 'VRM 1.0') {
        await setTheme('dark');
        await setWidth(280);

        const armRoam = async () => {
          await page.evaluate(() => window.WsCompanion.triggerVrmBreakout('roam', { target: 'prop-fetch', duration: 8.0 }));
          await waitFrames(6);
          const m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
          checkEq(m.mode, 'roam', 'armRoam must enter roam');
          return m.shrinkClearCount || 0;
        };

        // Guard A: :root[data-fdim] modal dim open.
        const scA = await armRoam();
        await page.evaluate(() => document.documentElement.setAttribute('data-fdim', ''));
        await waitFrames(3);
        let m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(m.mode, 'docked', 'guard [data-fdim] modal must abort roam to docked');
        check((m.shrinkClearCount || 0) > scA, 'guard [data-fdim] must trigger shrink-clear');
        await page.evaluate(() => document.documentElement.removeAttribute('data-fdim'));

        // Guard B: rail collapse (data-rail-collapsed="true") pauses rAF & aborts roam.
        await armRoam();
        await page.evaluate(() => document.documentElement.setAttribute('data-rail-collapsed', 'true'));
        await page.waitForTimeout(150);
        m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        const stCollapsed = await page.evaluate(() => window.WsCompanion.debugStage());
        checkEq(m.mode, 'docked', 'guard rail-collapsed must abort roam to docked');
        checkEq(stCollapsed?.vrmRailVisible, false, 'guard rail-collapsed must pause VRM rail visibility');
        await page.evaluate(() => document.documentElement.removeAttribute('data-rail-collapsed'));
        await waitFrames(3);

        // Guard C: narrow viewport (< 1600px).
        await armRoam();
        await page.setViewportSize({ width: 1480, height: 960 });
        await page.waitForTimeout(250);
        m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(m.mode, 'docked', 'guard narrow viewport (<1600px) must abort roam to docked');
        await page.setViewportSize({ width: 1680, height: 960 });
        await waitFrames(4);

        // Guard D: session switch.
        await armRoam();
        await page.locator('.rs[data-rid="alpha02"]').click();
        await waitFrames(4);
        m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(m.mode, 'docked', 'guard session switch must abort roam to docked');
        const hitCheck = await page.evaluate(() => {
          const slot = document.getElementById('rail-companion-slot')?.getBoundingClientRect();
          const hit = document.querySelector('.ws-companion-hit')?.getBoundingClientRect();
          const laptopHit = document.querySelector('.ws-companion-laptop-hit');
          const quip = document.querySelector('.ws-companion-quip');
          return {
            hitDx: slot && hit ? Math.abs(hit.left - slot.left) : 999,
            hasLaptopHit: !!laptopHit,
            quipPointerEvents: quip ? getComputedStyle(quip).pointerEvents : 'none'
          };
        });
        check(hitCheck.hitDx <= 3, `no lingering hit-box offset after roam abort (dx=${hitCheck.hitDx})`);
        check(hitCheck.hasLaptopHit, '(1798)=a .ws-companion-laptop-hit contract preserved');
        checkEq(hitCheck.quipPointerEvents, 'none', '(1798)=a .ws-companion-quip pointer-events: none preserved');

        // Guard E: document.hidden visibilitychange.
        await armRoam();
        await page.evaluate(() => {
          const orig = Object.getOwnPropertyDescriptor(Document.prototype, 'hidden');
          Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
          document.dispatchEvent(new Event('visibilitychange'));
          if (orig) Object.defineProperty(document, 'hidden', orig);
          else delete document.hidden;
        });
        await page.waitForTimeout(120);
        m = await page.evaluate(() => window.WsCompanion.getVrmRenderMetrics());
        checkEq(m.mode, 'docked', 'guard document.hidden must abort roam to docked');
        // Resume visibility so rAF resumes for the natural roam->docked expiry check.
        await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));

        // Natural roam -> docked expiry (no manual abort) must restore docked hit & .ws-companion-laptop-hit geometry.
        // Wait for both the legacy swap and mixer base, then compare projected
        // laptop bounds. A fading base still exposes the DOM fallback hit rect.
        await page.waitForFunction(() => {
          const d = window.WsCompanion.debugStage?.()?.vrm, st = d?.coLead;
          return st && !st.swapActive && Math.abs(st.liveLaptopOffsetY || 0) < 0.002 && Math.abs(st.liveLaptopOffsetX || 0) < 0.002
            && d.laptopBounds && (!d.layers?.length || d.layers.some(l => l.id === 'base'
              && l.key !== 'laptop_swap' && l.weight > .99 && !l.fadingOut));
        }, null, { timeout: 5000 });
        await waitFrames(3);
        const beforeNatural = await page.evaluate(() => {
          const slot = document.getElementById('rail-companion-slot')?.getBoundingClientRect();
          const lh = document.querySelector('.ws-companion-laptop-hit')?.getBoundingClientRect();
          return { slot, lh };
        });
        await page.evaluate(() => window.WsCompanion.triggerVrmBreakout('roam', { target: 'prop-fetch', duration: 1.8 }));
        await page.waitForFunction(() => window.WsCompanion.getVrmRenderMetrics()?.mode === 'roam', null, { timeout: 4000 });
        await page.waitForFunction(() => window.WsCompanion.getVrmRenderMetrics()?.mode === 'docked', null, { timeout: 6000 });
        await waitFrames(2);
        const afterNatural = await page.evaluate(() => {
          const slot = document.getElementById('rail-companion-slot')?.getBoundingClientRect();
          const hit = document.querySelector('.ws-companion-hit')?.getBoundingClientRect();
          const lhEl = document.querySelector('.ws-companion-laptop-hit');
          const lh = lhEl?.getBoundingClientRect();
          return {
            slot,
            hit,
            lhHidden: !lhEl || lhEl.hidden,
            lhSource: lhEl?.dataset.source || '',
            lh
          };
        });
        checkEq(afterNatural.lhHidden, false, 'natural roam->docked must unhide .ws-companion-laptop-hit');
        checkEq(afterNatural.lhSource, 'projected', 'natural roam->docked must keep projected .ws-companion-laptop-hit');
        check(afterNatural.hit && afterNatural.slot && Math.abs(afterNatural.hit.left - afterNatural.slot.left) <= 3,
          `natural roam->docked hit left must align with docked slot (got ${JSON.stringify(afterNatural.hit)} vs ${JSON.stringify(afterNatural.slot)})`);
        check(beforeNatural.lh && afterNatural.lh && Math.abs(afterNatural.lh.left - beforeNatural.lh.left) <= 3 && Math.abs(afterNatural.lh.width - beforeNatural.lh.width) <= 3,
          `natural roam->docked laptop-hit must restore docked rect (before=${JSON.stringify(beforeNatural.lh)}, after=${JSON.stringify(afterNatural.lh)})`);
      }
    }

    if (shots) {
      await composeGrid(browser, path.join(shots, 'p3-01-breakout-dark.png'), 'Phase 3 · Live Bleed & Roam Metafiction — VRM 1.0 / VRM 0.x (Dark)', breakoutShots.dark, { cols: 2 });
      await composeGrid(browser, path.join(shots, 'p3-02-breakout-light.png'), 'Phase 3 · Live Bleed & Roam Metafiction — VRM 1.0 / VRM 0.x (Light)', breakoutShots.light, { cols: 2 });
      await composeGrid(browser, path.join(shots, 'p3-03-widths-dark.png'), 'Phase 3 · 220 / 280 / 360px Docked Sweep — Dark', sweepShots.dark, { cols: 3 });
      await composeGrid(browser, path.join(shots, 'p3-04-widths-light.png'), 'Phase 3 · 220 / 280 / 360px Docked Sweep — Light', sweepShots.light, { cols: 3 });
      fs.writeFileSync(path.join(shots, 'p3-summary.json'), JSON.stringify({ summary, failures }, null, 1));
    }

    console.log('phase3 summary', JSON.stringify(summary));
    assert.deepEqual(failures, [], `Phase 3 invariants failed:\n  ${failures.join('\n  ')}`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${JSON.stringify(pageErrors)}`);
    assert.deepEqual(consoleErrors, [], `unexpected console errors: ${JSON.stringify(consoleErrors)}`);
    console.log('companion vrm phase3 motion browser: ok');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
