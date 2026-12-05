// Compare sequential real-VRM sessions; the reference suppresses clip selection only.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, pack] = process.argv.slice(2);
const errors = [];
async function setup(context, procedural) {
  const page = await context.newPage();
  await page.bringToFront();
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  page.on('response', r => { if (r.status() >= 400) errors.push(r.status() + ' ' + r.url()); });
  await page.goto(base + '/s/alpha01');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.evaluate(procedural => {
    const C = window.WsCompanion;
    window.qa = { refs: [], errors: [] };
    const create = C.clipV2.createRuntime;
    C.clipV2.createRuntime = (...args) => {
      const rt = create(...args), sync = rt.sync;
      rt.sync = (action, sentinel, ...rest) => {
        window.qa.sentinel = sentinel;
        const selected = sync(action, procedural ? '' : sentinel, ...rest);
        if (selected?.clipEntry?.ref) window.qa.refs.push(selected.clipEntry.ref);
        return selected;
      };
      return rt;
    };
    const make = C.makeVrmRig;
    C.makeVrmRig = (pack, options) => make(pack, { ...options, onClipError: e => window.qa.errors.push(e.message) });
  }, procedural);
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' }
  })), pack);
  await page.waitForFunction(pack => {
    const s = window.WsCompanion.debugStage();
    return s.pack === pack && s.vrm?.loaded && s.vrm.framesRendered > 5 && s.vrm.triangles > 100;
  }, pack, { timeout: 45000 }).catch(async e => { throw new Error("setup " + procedural + ": " + JSON.stringify(await page.evaluate(() => window.WsCompanion.debugStage())), {cause:e}); });
  return page;
}
async function capture(page, beat, procedural) {
  await page.bringToFront();
  await page.evaluate(beat => {
    window.qa.refs.length = 0;
    window.qa.start = window.WsCompanion.debugStage().vrm.framesRendered;
    window.WsCompanion.setCoLeadBeat(beat.replaceAll('_', '-'));
  }, beat);
  await page.waitForFunction(({ beat, procedural }) => {
    const s = window.WsCompanion.debugStage().vrm;
    return s.activeSentinel === beat && s.framesRendered > window.qa.start + 15 &&
      (procedural ? !s.activeClip : s.activeClip?.key === beat && s.activeClip.schema === 'ws-companion-clip/v2' && s.activeClip.time > .35);
  }, { beat, procedural }, { timeout: 20000 }).catch(async e => {
    throw new Error(beat + ': ' + JSON.stringify(await page.evaluate(() => ({ state: window.WsCompanion.debugStage(), qa: window.qa }))), { cause: e });
  });
  const evidence = await page.evaluate(() => ({ vrm: window.WsCompanion.debugStage().vrm, sentinel: window.qa.sentinel, refs: [...new Set(window.qa.refs)], errors: window.qa.errors }));
  assert.equal(evidence.sentinel, beat);
  if (!procedural) assert.ok(evidence.refs.includes('std:motion/' + beat));
  assert.deepEqual(evidence.errors, []);
  assert.ok(evidence.vrm.drawCalls > 0 && evidence.vrm.triangles > 100 && evidence.vrm.projectedBounds);
  const buffer = await page.locator('#rail-companion-slot').screenshot({ path: path.join(shots, beat + (procedural ? '-procedural' : '-std') + '.png') });
  return { evidence, buffer };
}
(async () => {
  fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true, args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'] });
  try {
    const beats = ['phone_typing', 'dizzy', 'sleepy', 'annoyed_tap'];
    const captures = { std: {}, procedural: {} };
    // Headless software rendering can starve a second live VRM context. Dispose
    // the first session before loading the reference, retaining only PNG bytes.
    for (const procedural of [false, true]) {
      const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
      try {
        await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
        await context.route(base + '/favicon.ico', route => route.fulfill({ status: 204 }));
        await context.addInitScript(() => {
          if (self !== top) return;
          if (navigator.serviceWorker) Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw new Error('No service workers in fixture'); };
        });
        const page = await setup(context, procedural);
        for (const beat of beats) {
          captures[procedural ? 'procedural' : 'std'][beat] = await capture(page, beat, procedural);
        }
      } finally { await context.close(); }
    }
    const compare = await browser.newPage({ viewport: { width: 800, height: 400 } });
    const summary = {};
    for (const beat of beats) {
      const actual = captures.std[beat], reference = captures.procedural[beat];
      await compare.setContent(`<body style="margin:20px;background:#171a20;color:#e4e7ec;font:18px system-ui"><h2>${beat}</h2><div style="display:flex;gap:24px;width:max-content"><div>Clip V2 std<br><img src="data:image/png;base64,${actual.buffer.toString('base64')}"></div><div>Procedural reference<br><img src="data:image/png;base64,${reference.buffer.toString('base64')}"></div></div></body>`);
      const visible = await compare.evaluate(async () => {
        const counts = [];
        for (const img of document.images) {
          await img.decode();
          const c = document.createElement('canvas'); c.width = img.naturalWidth; c.height = img.naturalHeight;
          const ctx = c.getContext('2d'); ctx.drawImage(img, 0, 0);
          const pixels = ctx.getImageData(0, 0, c.width, c.height).data;
          let count = 0;
          for (let i=0; i<pixels.length; i+=4) if (Math.max(pixels[i], pixels[i+1], pixels[i+2]) > 65 && pixels[i+3]) count++;
          counts.push(count);
        }
        return counts;
      });
      assert.ok(visible.every(count => count > 1000), 'blank geometry: ' + visible);
      await compare.locator('body').screenshot({ path: path.join(shots, beat + '.png') });
      summary[beat] = { std: actual.evidence, procedural: reference.evidence, visiblePixels: visible };
      console.log(beat + ': sentinel/std ref and procedural fallback rendered; visible pixels ' + visible);
    }
    assert.deepEqual(errors, []);
    fs.writeFileSync(path.join(shots, 'evidence.json'), JSON.stringify(summary, null, 2));
  } finally { await browser.close(); }
})().catch(e => { console.error(errors, e); process.exitCode = 1; });
