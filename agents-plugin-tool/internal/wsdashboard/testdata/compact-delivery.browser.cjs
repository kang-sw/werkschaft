const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, adapter] = process.argv.slice(2);
const captureDir = process.env.WS_CAPTURE_DIR;
const presets = ['default', 'butter', 'skyline', 'channel', 'mint', 'forest'];
const deliveryCSS = fs.readFileSync(path.join(__dirname, '../assets/dashboard-compact-delivery.css'), 'utf8');

async function mount(context, compact, studio = false) {
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  page.setDefaultNavigationTimeout(15000);
  console.log('mount', compact, studio);
  await page.route('**/delivery-host', route => route.fulfill({
    contentType: 'text/html',
    body: '<!doctype html><body style="margin:0"><iframe id="frame" style="border:0;width:360px;height:600px" src="/s/livesession?frame=1' +
      (compact ? '&compact=1' : '') + (studio ? '&studio=1' : '') + '"></iframe></body>'
  }));
  await page.goto(base + '/delivery-host');
  console.log('host loaded');
  const frame = await (await page.locator('#frame').elementHandle()).contentFrame();
  await frame.locator('#ctext').waitFor({ state: 'attached' });
  return { page, frame };
}
async function appearance(page, frame, preset, scheme) {
  await page.evaluate(({preset, scheme}) => {
    const w = document.querySelector('#frame').contentWindow;
    w.postMessage({wsShell: 'theme', theme: scheme}, location.origin);
    w.postMessage({wsShell: 'appearance', cmTheme: preset}, location.origin);
  }, {preset, scheme});
  await frame.waitForFunction(({preset, scheme}) => {
    const r = document.documentElement;
    return r.dataset.cmTheme === preset && r.dataset.theme === scheme;
  }, {preset, scheme});
}
async function sample(frame, text, held) {
  return frame.evaluate(({text, held}) => {
    const rows = Array.from(document.querySelectorAll('.msg.user' + (held ? '.held' : ':not(.held)')));
    const row = rows.find(el => el.querySelector('.bub')?.textContent.trim() === text);
    if (!row) throw new Error('row missing: ' + text);
    const bub = row.querySelector('.bub');
    const pick = (el, pseudo) => {
      const s = getComputedStyle(el, pseudo);
      return {content: s.content, mask: s.maskImage, bg: s.backgroundColor, color: s.color,
        width: s.width, height: s.height, pointer: s.pointerEvents, padding: s.padding, shadow: s.boxShadow};
    };
    return {row: pick(row), bubble: pick(bub), before: pick(row, '::before'),
      outside: pick(row, '::after'), inside: pick(bub, '::after'),
      accent: getComputedStyle(row).getPropertyValue('--cm-accent').trim(),
      check: getComputedStyle(row).getPropertyValue('--cm-check-fg').trim()};
  }, {text, held});
}
function marker(s, preset, held, unread = 'Unread', read = 'Read') {
  if (preset === 'mint') {
    assert.equal(s.outside.content, '"' + (held ? unread : read) + '"');
    assert.equal(s.outside.pointer, 'none');
    assert.equal(s.inside.content, 'none');
  } else if (preset === 'forest' || held) {
    assert.match(s.inside.mask, /data:image\/svg\+xml/);
    assert.equal(s.inside.width, '13px');
    assert.equal(s.inside.pointer, 'none');
    assert.notEqual(s.inside.bg, 'rgba(0, 0, 0, 0)');
    assert.match(decodeURIComponent(s.inside.mask), preset === 'forest'
      ? (held ? /M2 13l4 4L15 8/ : /M9 13l4 4L22 8/) : /circle/);
    assert.ok(s.inside.content.startsWith('""'), s.inside.content);
  } else {
    assert.equal(s.inside.content, 'none');
    assert.equal(s.outside.content, 'none');
  }
  if (preset === 'channel') assert.equal(s.before.content, '"U"', 'avatar retained');
}
async function toggleCSS(frame, enabled) {
  await frame.evaluate(({css, enabled}) => {
    if (!window.deliveryRules) {
      const parsed = new CSSStyleSheet();
      parsed.replaceSync(css);
      const texts = new Set(Array.from(parsed.cssRules, r => r.cssText));
      window.deliveryRules = [];
      for (const sheet of document.styleSheets) for (const r of sheet.cssRules) {
        if (texts.has(r.cssText)) window.deliveryRules.push([r, r.style.cssText]);
      }
      if (window.deliveryRules.length !== parsed.cssRules.length) throw new Error('delivery rule inventory mismatch');
    }
    for (const [rule, text] of window.deliveryRules) rule.style.cssText = enabled ? text : '';
  }, {css: deliveryCSS, enabled});
}
async function screenshot(page, name) {
  if (captureDir) await page.locator('#frame').screenshot({path: path.join(captureDir, name + '.png')});
}
async function send(context, frame, text) {
  let started, release;
  const entered = new Promise(r => { started = r; });
  const gate = new Promise(r => { release = r; });
  await context.route('**/s/livesession/message', async route => {
    started();
    await gate;
    console.log('POST released');
    const response = await route.fetch();
    assert.equal(response.ok(), true, await response.text());
    await route.fulfill({response});
  });
  await frame.evaluate(text => {
    const field = document.querySelector('#ctext');
    field.value = text;
    field.dispatchEvent(new Event('input', {bubbles:true}));
  }, text);
  await frame.locator('#csend').click();
  await entered;
  console.log('POST entered');
  await frame.locator('.d-outbox-row').waitFor({state:'visible'});
  assert.equal(await frame.locator('.msg.user.held').count(), 0, 'posting has no held mark');
  release();
  await frame.locator('.msg.user.held .bub').filter({hasText:text}).waitFor();
  await context.unroute('**/s/livesession/message');
}
async function receive(context, frame, text) {
  const response = await context.request.post(adapter, {timeout:15000});
  assert.equal(response.status(), 204, await response.text());
  await frame.waitForFunction(text => !document.querySelector('.msg.user.held') &&
    Array.from(document.querySelectorAll('.msg.user:not(.held) .bub')).some(e => e.textContent.trim() === text), text);
}
async function noLabelLeak(frame) {
  assert.deepEqual(await frame.evaluate(() => ['--ws-cm-dl-unread', '--ws-cm-dl-read'].map(k =>
    getComputedStyle(document.documentElement).getPropertyValue(k))), ['', '']);
}

(async () => {
  if (captureDir) fs.mkdirSync(captureDir, {recursive:true});
  const browser = await chromium.launch({headless:true});
  try {
    for (const scheme of ['dark', 'light']) {
      const context = await browser.newContext({viewport:{width:420,height:640},
        colorScheme:scheme, reducedMotion:'reduce', hasTouch:true, isMobile:true});
      await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
      const {page: fullPage, frame: full} = await mount(context, false);
      const fullErrors = [];
      fullPage.on('pageerror', e => fullErrors.push(e.message));
      await full.locator('.msg.user .bub').first().waitFor();
      for (const preset of presets) {
        const {page, frame} = await mount(context, true);
        const errors = [];
        page.on('pageerror', e => errors.push(e.message));
        assert.equal(await frame.locator('html').getAttribute('data-cm-theme'), 'default', 'unset config first paint');
        await frame.evaluate(() => {window.deliveryNavigation = 'alive';});
        await appearance(page, frame, preset, scheme);
        assert.equal(await frame.evaluate(() => window.deliveryNavigation), 'alive');
        const text = 'Delivery ' + preset + ' ' + scheme;
        console.log(text, 'posting');
        await send(context, frame, text);
        console.log(text, 'queued');
        const queued = await sample(frame, text, true);
        marker(queued, preset, true);
        if (['default','butter','skyline','channel'].includes(preset)) {
          await toggleCSS(frame, false);
          const before = await sample(frame, text, true);
          await toggleCSS(frame, true);
          assert.notEqual(queued.bubble.bg, before.bubble.bg, 'held fill differs from baseline');
        }
        await screenshot(page, 'queued-' + preset + '-' + scheme);
        // Removing the boot properties must not suppress glyph painting.
        if (preset !== 'mint') {
          await frame.evaluate(() => {
            window.labelValues = ['--ws-cm-dl-unread','--ws-cm-dl-read'].map(k => document.documentElement.style.getPropertyValue(k));
            ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach(k => document.documentElement.style.removeProperty(k));
          });
          marker(await sample(frame, text, true), preset, true);
          await frame.evaluate(() => ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach((k,i) =>
            document.documentElement.style.setProperty(k, window.labelValues[i])));
        }
        // A fresh compact frame proves the server-held path has the same mark.
        const {page: serverPage, frame: serverFrame} = await mount(context, true, true);
        await appearance(serverPage, serverFrame, preset, scheme);
        marker(await sample(serverFrame, text, true), preset, true);
        await serverPage.close();
        console.log(text, 'receiving');
        await receive(context, frame, text);
        console.log(text, 'received');
        const received = await sample(frame, text, false);
        marker(received, preset, false);
        if (preset === 'forest') {
          assert.equal(received.inside.bg, scheme === 'dark' ? 'rgb(83, 189, 235)' : 'rgb(52, 183, 241)');
          await frame.evaluate(() => ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach(k => document.documentElement.style.removeProperty(k)));
          marker(await sample(frame, text, false), preset, false);
        }
        if (['default','butter','skyline','channel'].includes(preset)) {
          await toggleCSS(frame, false);
          assert.deepEqual(received, await sample(frame, text, false), 'received bubble unchanged');
          await toggleCSS(frame, true);
        }
        if (preset === 'mint') {
          const geometry = await frame.evaluate(text => {
            const row = Array.from(document.querySelectorAll('.msg.user:not(.held)')).find(e => e.querySelector('.bub')?.textContent.trim() === text);
            const r = row.getBoundingClientRect(), b = row.querySelector('.bub').getBoundingClientRect();
            const a = row.querySelector('.d-acts').getBoundingClientRect(), s = getComputedStyle(row,'::after');
            const canvas = document.createElement('canvas'), ctx = canvas.getContext('2d');
            ctx.font = s.font;
            const w = ctx.measureText(s.content.slice(1,-1)).width;
            const label = {left:r.left - 6 - w, right:r.left - 6, bottom:r.bottom - parseFloat(s.bottom)};
            return {label, toolbar:{left:a.left,right:a.right,top:a.top,bottom:a.bottom},
              bubbleBottom:b.bottom, hoverNone:matchMedia('(hover: none)').matches};
          }, text);
          assert.equal(geometry.hoverNone, true);
          assert.ok(geometry.label.right <= geometry.toolbar.left || geometry.label.bottom <= geometry.toolbar.top);
          assert.ok(geometry.label.left >= 0, 'outside label stays inside narrow frame');
          assert.ok(Math.abs(geometry.label.bottom - geometry.bubbleBottom) <= 2);
        }
        if (['mint','forest'].includes(preset)) await screenshot(page, 'received-' + preset + '-' + scheme);
        // Every full-page preset stays identical with and without the delivery sheet.
        await full.evaluate(({preset,scheme}) => {
          document.documentElement.dataset.cmTheme = preset;
          document.documentElement.dataset.theme = scheme;
        }, {preset,scheme});
        const fullText = await full.locator('.msg.user .bub').first().textContent();
        const fullBefore = await sample(full, fullText.trim(), false);
        await toggleCSS(full, false);
        assert.deepEqual(await sample(full, fullText.trim(), false), fullBefore);
        await toggleCSS(full, true);
        await noLabelLeak(full);
        const docEl = frame.locator('iframe.doc-frame').first();
        await docEl.waitFor({state:'attached'});
        await noLabelLeak(await (await docEl.elementHandle()).contentFrame());
        await appearance(page, frame, 'default', scheme);
        assert.equal(await frame.locator('html').getAttribute('data-cm-theme'), 'default');
        assert.deepEqual(errors, []);
        await page.close();
      }
      assert.deepEqual(fullErrors, []);
      await context.close();
    }
    const ko = await browser.newContext({viewport:{width:420,height:640}, locale:'ko-KR'});
    await ko.addCookies([{name:'ws_dashboard_lang',value:'ko',url:base}]);
    const {page, frame} = await mount(ko, true);
    await appearance(page, frame, 'mint', 'dark');
    const text = 'Localized delivery';
    await send(ko, frame, text);
    marker(await sample(frame,text,true), 'mint', true, '안 읽음','읽음');
    await receive(ko,frame,text);
    marker(await sample(frame,text,false), 'mint', false, '안 읽음','읽음');
    await ko.close();
    if (captureDir) {
      const context = await browser.newContext({viewport:{width:1680,height:1000}});
      const mock = await context.newPage();
      await mock.goto(pathToFileURL(path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html')).href);
      await mock.addStyleTag({content:'*,*::before,*::after{transition:none!important;animation:none!important}'});
      for (const scheme of ['dark','light']) for (const preset of ['mint','forest']) {
        await mock.evaluate(({scheme,preset}) => {
          document.documentElement.dataset.theme = scheme;
          document.documentElement.dataset.cmTheme = preset;
          document.querySelector('#live-cm-popup').dataset.cmTheme = preset;
        }, {scheme,preset});
        await mock.locator('#live-cm-popup').screenshot({path:path.join(captureDir,'reference-'+preset+'-'+scheme+'.png')});
      }
      await context.close();
    }
    console.log('PASS: sending/queued/received 6x2; server-held and studio; first-paint glyphs; default/unset/live switch; touch geometry; ko; received baselines; full-page and document isolation');
  } finally {await browser.close();}
})().catch(e => {console.error(e);process.exitCode=1;});
