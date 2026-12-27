// Offline Chromium acceptance for the pinned-gallery Ctrl+wheel zoom-notch separation.
// Run through TestWheelZoomBrowser, which sets WS_PLAYWRIGHT_MODULE (and probes
// PLAYWRIGHT_BROWSERS_PATH). Only this process's ephemeral HTTP server and headless
// Chromium are started; there is no daemon. The dashboard shell below mirrors the proven
// fullscreen-width fixture; the sandboxed preview iframe runs the production bridge script
// extracted verbatim from fs_capability.go, so the iframe case exercises the real
// wheel -> parent.postMessage({wsPreviewZoom,deltaY,deltaMode}) path, not a re-implementation.
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const read = name => readAssetSource('wsdashboard', name);

// The production sandboxed-iframe bridge, embedded verbatim so the iframe case tests the real
// wheel -> postMessage path from fs_capability.go (the Go const has no trailing ';': ASI).
const fsCap = fs.readFileSync(path.join(__dirname, '..', 'fs_capability.go'), 'utf8');
const bridgeMatch = fsCap.match(/previewZoomBridgeScript\s*=\s*`([^`]*)`/);
assert(bridgeMatch, 'fs_capability.go previewZoomBridgeScript literal not found');
const bridgeScript = bridgeMatch[1];

const translations = fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'en.json'), 'utf8');
const iconDir = path.join(__dirname, '..', 'assets', 'lucide', 'icons');
const sprite = fs.readdirSync(iconDir).filter(n => n.endsWith('.svg')).map(n => {
  return `<symbol id="l-${n.slice(0, -4)}" viewBox="0 0 24 24">${read('lucide/icons/' + n).match(/<svg\b[^>]*>([\s\S]*)<\/svg>/)[1]}</symbol>`;
}).join('');

const html = `<!doctype html><html data-rid="fixture" data-theme="light"><head><meta charset="utf-8">
<link rel="stylesheet" href="/page.css"><link rel="stylesheet" href="/dashboard.css"></head>
<body class="dash live"><svg width="0" height="0" style="position:absolute">${sprite}</svg>
<div class="dwrap"><div class="top"><h1>Wheel zoom — isolated fixture</h1></div><div class="dbody">
<aside class="rail" id="rail">Session rail / isolated fixture</aside><div class="rscrim"></div>
<main class="dgrid live" id="grid" data-tab="board" data-layout="split"><div class="r-tree">Session / fixture</div><div class="thead chead">Conversation / Files</div>
<div class="convo" id="convo"><p>Owning conversation column</p></div><div class="composer">Fixture — no daemon, terminal or provider</div>
<div class="bcol" id="bcol"><div class="r-board" id="r-board"><section class="topic" data-topic="wheel"><div class="tophead"><div class="tbar"><b>Wheel zoom fixture</b></div></div>
<div class="tdoc"><p>Topic owns its category; this fixture only mounts a preview card.</p></div></section></div></div></main></div></div>
<section class="fpane" id="toolbar-files" hidden><div class="fhd">Files / fixture</div></section>
<script>const translations=${translations}; function wsT(k,a,b){return translations[k]||k;}</script>
<script src="/layout-phase.js"></script><script src="/gallery.js"></script><script src="/cards.js"></script><script src="/preview.js"></script><script src="/panelcard.js"></script>
<script>
var W=window.WsCards, board=document.getElementById('r-board');
var files=document.getElementById('toolbar-files'), counters={shown:0,hidden:0,sized:0};
['terminal','web','approval','system','other'].forEach(function(k){W.register(k,{open:function(c){c.title({name:k});},sized:function(){counters.sized++;}});});
window.WsOverview={holding:function(){return false;},after:function(f){f();}};
W.mount(board,{key:'wheel-fixture',load:function(k){return sessionStorage.getItem(k);},save:function(k,v){if(v===null)sessionStorage.removeItem(k);else sessionStorage.setItem(k,v);},host:document.querySelector('.dbody'),
 mode:function(){return {width:innerWidth,tabs:false};},layout:function(s){
   var root=document.documentElement;
   root.toggleAttribute('data-pincol',!!s.column);
   var mode=s.narrow?'narrow':s.column?'col':s.empty?'empty':'';
   if(mode)root.setAttribute('data-gal',mode);else root.removeAttribute('data-gal');
 },
 toolbar:{files:{el:files,shown:function(){counters.shown++;},hidden:function(){counters.hidden++;}}}});
window.fixtureReady=true;
</script></body></html>`;

const server = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://fixture');
  if (u.pathname === '/') { res.setHeader('Content-Type', 'text/html'); res.end(html); return; }
  const assets = {
    '/layout-phase.js': readAssetSource('wswhiteboard', 'layout-phase.js'),
    '/panelcard.js': read('panelcard.js'), '/gallery.js': read('gallery.js'), '/cards.js': read('cards.js'), '/preview.js': read('preview.js'),
    '/dashboard.css': read('dashboard.css'), '/page.css': readAssetSource('wswhiteboard', 'page.css')
  };
  if (assets[u.pathname]) { res.setHeader('Content-Type', u.pathname.endsWith('.css') ? 'text/css' : 'text/javascript'); res.end(assets[u.pathname]); return; }
  if (u.pathname === '/frame') { res.setHeader('Content-Type', 'text/html'); res.end(`<!doctype html><html><body><div class="doc" style="width:3000px;height:3000px">sandboxed preview frame</div>${bridgeScript}</body></html>`); return; }
  res.writeHead(404); res.end();
});

let browser;
let assertions = 0;
function ok(cond, name) { assertions++; assert(cond, name); }
// Waits until the preview stage's data-zoom attribute equals `expected` ("100" when the
// attribute is absent, which is how 100% is represented). Polls the real DOM, not a delay.
async function waitStageZoom(page, expected) {
  await page.waitForFunction(want => {
    const s = document.querySelector('.pv-sand-stage');
    const got = s ? (s.hasAttribute('data-zoom') ? s.getAttribute('data-zoom') : '100') : null;
    return got === want;
  }, expected, { timeout: 8000 });
}
async function hostWheel(page, deltaY, deltaMode) {
  await page.evaluate(({ deltaY, deltaMode }) => {
    const hd = window.activeCard.el.querySelector('.bc-hd') || window.activeCard.el;
    hd.dispatchEvent(new WheelEvent('wheel', { deltaY, deltaMode, ctrlKey: true, bubbles: true, cancelable: true }));
  }, { deltaY, deltaMode });
}
async function getPreviewFrame(page) {
  for (let i = 0; i < 100; i++) {
    const f = page.frames().find(fr => fr !== page.mainFrame() && fr.url().includes('/frame'));
    if (f) {
      try { if (await f.evaluate(() => !!document.body)) return f; } catch (e) { /* not navigated yet */ }
    }
    await new Promise(r => setTimeout(r, 50));
  }
  throw new Error('preview /frame iframe not ready');
}

(async () => {
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1600, height: 900 }, reducedMotion: 'reduce' });
  await context.route('**/*', route => route.request().url().startsWith(origin) ? route.continue() : route.abort());
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.goto(origin);
  await page.waitForFunction(() => window.fixtureReady);

  // Open a kept frame preview card whose sandboxed iframe runs the production bridge script.
  await page.evaluate(() => { window.activeCard = WsPreview.open('demo.html', { keep: true, answer: { kind: 'frame', frame: '/frame' } }); });
  await page.waitForFunction(() => {
    const c = window.activeCard;
    return c && c.el && c.el.querySelector('.pv-sand-stage iframe');
  });

  // 1. Discrete Windows mouse notch (deltaY=-120, deltaMode=0) from 100% steps ONE ladder notch
  //    to 125% — the regression that used to jump straight to 200% via the continuous exponential.
  await hostWheel(page, -120, 0);
  await waitStageZoom(page, '125');
  ok(true, 'mouse notch -120 mode0 steps 100% -> 125%');

  // 2. The opposite notch steps back down one notch to 100%.
  await hostWheel(page, 120, 0);
  await waitStageZoom(page, '100');
  ok(true, 'mouse notch +120 mode0 steps 125% -> 100%');

  // 3. Line-mode notch (deltaMode=1, deltaY=-3) is discrete too: 100% -> 125%, then back down.
  await hostWheel(page, -3, 1);
  await waitStageZoom(page, '125');
  ok(true, 'line-mode notch deltaY=-3 mode1 steps 100% -> 125%');
  await hostWheel(page, 3, 1);
  await waitStageZoom(page, '100');
  ok(true, 'line-mode notch deltaY=+3 mode1 steps 125% -> 100%');

  // 4. Smooth trackpad pinch (|deltaY| < 48, deltaMode=0) stays continuous: 10x -2 -> ~117%.
  for (let i = 0; i < 10; i++) await hostWheel(page, -2, 0);
  await waitStageZoom(page, '117');
  ok(true, '10x pinch deltaY=-2 mode0 continuous -> 117%');

  // 5. Interleaved pinch -> mouse notch -> pinch never snaps back to a stale fractional value:
  //    notch from 117% steps to 125% (not 200%), then a pinch continues from the stepped 125%.
  await hostWheel(page, -120, 0);
  await waitStageZoom(page, '125');
  ok(true, 'notch from 117% -> 125% (raw accumulator synced, no jump to 200%)');
  await hostWheel(page, -2, 0);
  await waitStageZoom(page, '127');
  ok(true, 'pinch after notch continues from stepped 125% -> 127% (no snapback)');

  // 6. Real sandboxed-iframe bridge: reset, then a Ctrl+wheel notch inside the iframe runs the
  //    production bridge script, which posts to the parent and steps the preview stage one notch.
  await page.evaluate(() => { const b = window.activeCard.el.querySelector('.pv-cap .d-zoom-pct'); if (b) b.click(); });
  await waitStageZoom(page, '100');
  const frame = await getPreviewFrame(page);
  await frame.evaluate(() => {
    (document.body || document.documentElement).dispatchEvent(new WheelEvent('wheel', { deltaY: -120, deltaMode: 0, ctrlKey: true, bubbles: true, cancelable: true }));
  });
  await waitStageZoom(page, '125');
  ok(true, 'iframe bridge notch posts to parent and steps 100% -> 125%');

  // Build the panel through the production renderer and card API. This fixture's
  // mount adapter only supplies the HTTP iframe; panelcard.js owns the flex chain.
  await page.evaluate(() => {
    window.activeCard.el.querySelector('.pv-cap .d-zoom-pct').click();
    WsPanelCard.setup({mountFrames(root) {
      root.querySelectorAll('div.doc-frame').forEach(ph => {
        const fr = document.createElement('iframe');
        fr.className = ph.className;
        fr.setAttribute('sandbox', ph.getAttribute('data-sandbox'));
        fr.setAttribute('data-doc-key', ph.getAttribute('data-doc-key'));
        fr.src = ph.getAttribute('data-mockup-src');
        ph.replaceWith(fr);
      });
    }});
    const art = document.createElement('article');
    art.className = 'wb-entry panel';
    art.dataset.panel = 'zoom-panel';
    art.innerHTML = '<div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true"><span class="entry-recap">Zoom panel</span></button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="doc-body entry-body"><div class="doc-frame mockup-frame" data-doc-key="zoom-mockup" data-mockup-src="/frame?mockup" data-sandbox="allow-scripts"></div></div></div>';
    document.querySelector('#r-board section.topic').appendChild(art);
    window.panelCard = WsPanelCard.toggle('zoom-panel', 'wheel', art);
    window.panelCard.show();
    const ordinary = document.createElement('iframe');
    ordinary.id = 'ordinary-view';
    ordinary.className = 'doc-frame';
    ordinary.style.cssText = 'width:300px;height:200px;border:0';
    ordinary.srcdoc = '<p>ordinary ws:view</p>';
    document.body.appendChild(ordinary);
  });
  const ordinary = await (await page.locator('#ordinary-view').elementHandle()).contentFrame();
  await ordinary.waitForLoadState();
  const ordinaryWidth = await ordinary.evaluate(() => innerWidth);
  const settle = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  for (const kind of ['preview', 'panel']) {
    const selector = kind === 'preview' ? '.pv-sand-stage' : '.bcard[data-kind="panel"] .mockup-wrap';
    const iframe = page.locator(selector + ' > iframe');
    const child = await (await iframe.elementHandle()).contentFrame();
    await child.waitForLoadState();
    const setZoom = async zoom => {
      await page.evaluate(({kind, zoom}) => {
        if (kind === 'panel') WsCards.setMockupZoom('zoom-mockup', zoom);
        else {
          const el = window.activeCard.el;
          el.querySelector('.pv-cap .d-zoom-pct').click();
          const steps = zoom === .9 ? 1 : zoom === 1.25 ? 1 : zoom === 2 ? 3 : 0;
          for (let i = 0; i < steps; i++) el.querySelector(zoom < 1 ? '.pv-cap .d-zoom-out' : '.pv-cap .d-zoom-in').click();
        }
      }, {kind, zoom});
      await settle();
    };
    const geometry = () => iframe.evaluate(e => {
      const rect = el => { const r = el.getBoundingClientRect(); return {x:r.x,y:r.y,width:r.width,height:r.height}; };
      const c = getComputedStyle(e);
      return {zoom:Number(c.zoom),transform:c.transform,frame:rect(e),wrapper:rect(e.parentElement),card:rect(e.closest('.bc-in'))};
    });
    let restored;
    for (const state of ['normal', 'maximized', 'restored']) {
      await page.evaluate(({kind,state}) => {
        const card = kind === 'preview' ? window.activeCard : window.panelCard;
        card.show();
        if (state !== 'normal') card.el.querySelector(state === 'maximized' ? '.bc-max' : '.bc-min').click();
      }, {kind,state});
      await setZoom(1);
      ok(await iframe.evaluate(e => e.closest('.bcard').hasAttribute('data-max')) === (state === 'maximized'), kind + ' enters ' + state);
      const baseline = await geometry();
      ok(baseline.wrapper.width > 0 && baseline.wrapper.height > 0, kind + ' ' + state + ' positive wrapper');
      if (state === 'normal') restored = baseline;
      if (state === 'restored') {
        ok(['width','height'].every(k => Math.abs(baseline.wrapper[k] - restored.wrapper[k]) <= 1.5), kind + ' restores wrapper size');
      }
      for (const zoom of [.9, 1, 1.25, 2]) {
        await setZoom(zoom);
        const m = await geometry();
        const inner = await child.evaluate(() => {
          let blocked = false;
          try { void parent.document.body; } catch (_) { blocked = true; }
          return {width:innerWidth,height:innerHeight,blocked};
        });
        const label = kind + ' ' + state + ' ' + zoom;
        ok(m.transform === 'none' && Math.abs(m.zoom - zoom) < .01, label + ' native zoom');
        ok(['x','y','width','height'].every(k => Math.abs(m.frame[k] - m.wrapper[k]) <= 1.5), label + ' aligned iframe edges: ' + JSON.stringify(m));
        ok(m.wrapper.x >= m.card.x - 1.5 && m.wrapper.y >= m.card.y - 1.5 && m.wrapper.x + m.wrapper.width <= m.card.x + m.card.width + 1.5 && m.wrapper.y + m.wrapper.height <= m.card.y + m.card.height + 1.5, label + ' wrapper stays inside card');
        ok(['card','wrapper'].every(box => ['width','height'].every(k => Math.abs(m[box][k] - baseline[box][k]) <= 1.5)), label + ' stable outer layout');
        ok(Math.abs(inner.width - m.wrapper.width / zoom) <= 2 && Math.abs(inner.height - m.wrapper.height / zoom) <= 2, label + ' inverse child viewport');
        ok(inner.blocked && await iframe.getAttribute('sandbox') === 'allow-scripts', label + ' sandbox isolation');
        ok(await ordinary.evaluate(() => innerWidth) === ordinaryWidth && await page.locator('#ordinary-view').evaluate(e => Number(getComputedStyle(e).zoom) === 1), label + ' ordinary srcdoc unaffected');
        if (zoom === 1) ok(await iframe.evaluate(e => !e.parentElement.hasAttribute('data-zoom') && !e.parentElement.style.getPropertyValue('--wb-zoom')), label + ' clears custom zoom state');
        console.log('Native zoom ' + label + ': ' + JSON.stringify({wrapper:[m.wrapper.width,m.wrapper.height],frame:[m.frame.width,m.frame.height],card:[m.card.width,m.card.height],inner}));
      }
      // A real lifecycle transition: retain a valid non-zero scroll offset from
      // 90% through the production zoom reset control, then re-read after layout.
      await setZoom(.9);
      await child.evaluate(() => scrollTo(120, 180));
      await child.waitForFunction(() => scrollX === 120 && scrollY === 180);
      await setZoom(1);
      ok(await child.evaluate(() => scrollX === 120 && scrollY === 180), kind + ' ' + state + ' preserves scroll across reset');
    }
  }

  ok(errors.length === 0, 'no uncaught page errors: ' + errors.join('; '));
  console.log(`PASS: ${assertions} wheel-zoom browser assertions, 0 skipped`);
})().catch(e => { console.error(e.stack); process.exitCode = 1; }).finally(async () => {
  if (browser) await browser.close();
  await new Promise(resolve => server.close(resolve));
});