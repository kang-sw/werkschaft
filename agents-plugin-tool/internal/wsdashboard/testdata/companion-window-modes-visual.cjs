// Visual and performance companion to companion-window-modes.browser.cjs, run
// only with WS_WINDOW_MODES_CAPTURE=<dir> (keep it outside the repository).
// Writes the live rail per mode, theme and scroll preset, the Mode 4 portrait
// scenes, the approved mockup in each matching mode, side-by-side composites
// for review, and a perf.json of long animation frames plus forced
// synchronous layouts (from a Chromium trace) for scroll, resize and switches.
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');

const MOCKUP = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261202/companion-window-modes/index.html');
const PRESETS = { top: 1, mid: 0.5, bottom: 0 }; // fraction of the scroll range left below
const MODE_NUMBER = { bottom: 1, 'scene-front': 2, 'menu-slot': 3, 'menu-full': 4 };

const frames = (page, n = 3) => page.evaluate(n => new Promise(resolve => {
  const step = () => (--n <= 0 ? resolve() : requestAnimationFrame(step));
  requestAnimationFrame(step);
}), n);

// Both stages render a scroll synchronously and a static 3D scene stops its
// clock when idle, so a few animation frames let the compositor present.
const settle = page => frames(page, 4);

function railClip(page) {
  return page.evaluate(() => {
    const r = document.getElementById('rail').getBoundingClientRect();
    return { x: r.left, y: r.top, width: r.width, height: r.height };
  });
}

async function capture(page, apply, scrollTo, dir, name, scene, mode, preset) {
  await apply(page, scene, mode);
  const { max } = await scrollTo(page, 0);
  await scrollTo(page, max * PRESETS[preset]);
  await settle(page);
  const file = path.join(dir, `${name}.png`);
  await page.screenshot({ path: file, clip: await railClip(page) });
  return file;
}

async function composite(browser, file, title, rows) {
  const page = await browser.newPage({ viewport: { width: 400, height: 400 } });
  const cell = ([label, src]) => `<figure><figcaption>${label}</figcaption><img src="data:image/png;base64,${fs.readFileSync(src).toString('base64')}"></figure>`;
  await page.setContent(`<style>body{margin:8px;background:#222;color:#eee;font:12px sans-serif}
    .row{display:flex;gap:8px;margin-bottom:8px;align-items:flex-start}figure{margin:0}img{display:block;height:640px}</style>
    <h3>${title}</h3>${rows.map(row => `<div class="row">${row.map(cell).join('')}</div>`).join('')}`);
  await page.evaluate(() => Promise.all([...document.images].map(img => img.decode())));
  await page.screenshot({ path: file, fullPage: true });
  await page.close();
}

let pageSource = null;
async function traced(browser, page, name, run) {
  // Dashboard assets are inlined into the page, so page frames are keyed by
  // their source line text for attribution. Fetched outside the measured window.
  pageSource ??= await page.evaluate(() => fetch(location.href).then(r => r.text()));
  await frames(page, 4);
  const loafStart = await page.evaluate(() => modeQA.loaf.length);
  await browser.startTracing(page, { categories: ['devtools.timeline', 'disabled-by-default-devtools.timeline', 'disabled-by-default-devtools.timeline.stack'] });
  await run();
  await frames(page, 4);
  const trace = JSON.parse((await browser.stopTracing()).toString());
  const events = trace.traceEvents || trace;
  const lines = pageSource.split('\n');
  const pageURL = page.url();
  const forced = {};
  let total = 0, companion = 0;
  for (const e of events) {
    if (e.name !== 'Layout' && e.name !== 'UpdateLayoutTree') continue;
    const stack = e.args?.beginData?.stackTrace;
    if (!stack?.length) continue;
    total++;
    const top = stack[0], inline = top.url === pageURL;
    const where = inline ? (lines[top.lineNumber - 1] || '').trim().slice(0, 100) : '';
    const key = `${e.name} ${path.basename(top.url || '?')}:${top.functionName || '?'}:${top.lineNumber} ${where}`;
    forced[key] = (forced[key] || 0) + 1;
    if (stack.some(f => /companion/.test(f.url || ''))) companion++;
  }
  const loaf = await page.evaluate(start => modeQA.loaf.slice(start), loafStart);
  const companionScripts = loaf.flatMap(f => f.scripts).filter(s => /companion/.test(s.url || ''));
  const longest = loaf.reduce((a, f) => (!a || f.duration > a.duration ? f : a), null);
  return {
    phase: name, loafCount: loaf.length, maxLoaf: Math.max(0, ...loaf.map(f => f.duration)),
    longestScripts: (longest?.scripts || []).map(s => `${s.invoker} ${path.basename(s.url || '?')}:${s.fn || '?'} ${s.duration.toFixed(1)}ms forced ${(s.forced || 0).toFixed(1)}ms`),
    maxBlocking: Math.max(0, ...loaf.map(f => f.blocking)),
    companionForcedMs: companionScripts.reduce((sum, s) => sum + (s.forced || 0), 0),
    forcedLayouts: total, companionForcedLayouts: companion, forcedTop: forced,
  };
}

module.exports = async function visual({ browser, page, dir, apply, scrollTo, drag, ready }) {
  fs.mkdirSync(dir, { recursive: true });
  await page.evaluate(() => { localStorage.removeItem('ws.companion.sceneBayHeight'); localStorage.removeItem('ws.companion.vrmHeight'); });
  await page.reload();
  await ready(page);
  const theme = name => page.evaluate(name => { document.documentElement.dataset.theme = name; }, name);
  const live = {};
  for (const t of ['dark', 'light']) {
    await theme(t);
    for (const scene of t === 'dark' ? ['meadow', 'colosseum'] : ['meadow']) {
      for (const mode of Object.keys(MODE_NUMBER)) {
        for (const preset of Object.keys(PRESETS)) {
          const name = `live-${t}-${scene}-${mode}-${preset}`;
          live[name] = await capture(page, apply, scrollTo, dir, name, scene, mode, preset);
        }
      }
    }
  }
  // Mode 4 portrait: the full-panel scene with and without the card rail.
  await theme('dark');
  const portrait = [];
  for (const scene of ['meadow', 'cloud', 'colosseum', 'moraine']) {
    portrait.push([scene, await capture(page, apply, scrollTo, dir, `portrait-${scene}`, scene, 'menu-full', 'top')]);
    await page.evaluate(() => { document.getElementById('rlist').style.visibility = 'hidden'; });
    await settle(page);
    const bare = path.join(dir, `portrait-${scene}-bare.png`);
    await page.screenshot({ path: bare, clip: await railClip(page) });
    await page.evaluate(() => { document.getElementById('rlist').style.visibility = ''; });
    portrait.push([scene + ' bare', bare]);
  }

  // The approved mockup (dark only) in each mode and scroll preset.
  const mock = await browser.newPage({ viewport: { width: 1680, height: 960 } });
  await mock.goto('file://' + MOCKUP);
  const mocks = {};
  for (const [mode, n] of Object.entries(MODE_NUMBER)) {
    await mock.click(`[data-mode-pick="${n}"]`);
    for (const preset of Object.keys(PRESETS)) {
      await mock.click(`[data-scroll-preset="${preset}"]`);
      await frames(mock, 4);
      const file = path.join(dir, `mock-${mode}-${preset}.png`);
      await mock.locator('.shell-frame .rail').first().screenshot({ path: file });
      mocks[`${mode}-${preset}`] = file;
    }
  }
  await mock.close();

  const compare = [];
  for (const mode of Object.keys(MODE_NUMBER)) {
    const file = path.join(dir, `compare-${mode}.png`);
    const presets = Object.keys(PRESETS);
    await composite(browser, file, `${mode}: live dark meadow / live dark colosseum / mockup (top, mid, bottom)`, [
      presets.map(p => [`live meadow ${p}`, live[`live-dark-meadow-${mode}-${p}`]]),
      presets.map(p => [`live colosseum ${p}`, live[`live-dark-colosseum-${mode}-${p}`]]),
      presets.map(p => [`mockup ${p}`, mocks[`${mode}-${p}`]]),
    ]);
    compare.push(file);
  }
  const light = path.join(dir, 'compare-light.png');
  await composite(browser, light, 'light theme meadow (top, mid, bottom) per mode', Object.keys(MODE_NUMBER).map(mode =>
    Object.keys(PRESETS).map(p => [`${mode} ${p}`, live[`live-light-meadow-${mode}-${p}`]])));
  const portraitFile = path.join(dir, 'compare-portrait.png');
  await composite(browser, portraitFile, 'menu-full portrait scenes (dark)', [portrait.slice(0, 4), portrait.slice(4)]);
  console.log('captures: ' + [...compare, light, portraitFile].join(' '));

  // Performance: wheel scroll in every mode, bay/crown/grip drags, mode switches.
  const perf = [];
  const wheel = async () => {
    const box = await page.locator('#rlist').boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + 120);
    for (const dy of [200, 200, 200, -200, -200, -200, 400, -400]) {
      await page.mouse.wheel(0, dy);
      await frames(page, 2);
    }
  };
  for (const scene of ['meadow', 'colosseum']) {
    for (const mode of Object.keys(MODE_NUMBER)) {
      await apply(page, scene, mode);
      await scrollTo(page, 0);
      perf.push(await traced(browser, page, `scroll ${scene} ${mode}`, wheel));
    }
  }
  await apply(page, 'colosseum', 'scene-front');
  perf.push(await traced(browser, page, 'resize colosseum scene-front grip+crown', async () => {
    await drag(page, '.ws-companion-resize', -120);
    await drag(page, '.ws-companion-resize', 120);
    await drag(page, '.ws-companion-crown-resize', -30);
    await drag(page, '.ws-companion-crown-resize', 30);
  }));
  await apply(page, 'colosseum', 'bottom');
  perf.push(await traced(browser, page, 'resize colosseum bottom grip', async () => {
    await drag(page, '.ws-companion-resize', -40);
    await drag(page, '.ws-companion-resize', 40);
  }));
  for (const scene of ['meadow', 'colosseum']) {
    perf.push(await traced(browser, page, `switch ${scene} 1-2-3-4-2-1`, async () => {
      for (const mode of ['scene-front', 'menu-slot', 'menu-full', 'scene-front', 'bottom']) {
        await apply(page, scene, mode);
        await settle(page);
      }
    }));
  }
  fs.writeFileSync(path.join(dir, 'perf.json'), JSON.stringify(perf, null, 2) + '\n');
  for (const p of perf) {
    console.log(`perf ${p.phase}: LoAF n=${p.loafCount} max=${p.maxLoaf.toFixed(1)}ms blocking=${p.maxBlocking.toFixed(1)}ms ` +
      `forced layouts=${p.forcedLayouts} (companion module ${p.companionForcedLayouts}, LoAF companion forced ${p.companionForcedMs.toFixed(1)}ms)` +
      (p.longestScripts.length ? ` longest: ${p.longestScripts.join('; ')}` : ''));
  }
  assert.ok(perf.length > 0);
};
