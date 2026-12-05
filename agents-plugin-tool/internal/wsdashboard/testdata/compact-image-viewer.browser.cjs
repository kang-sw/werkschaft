
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const wb = n => fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets', n), 'utf8');
const dash = n => fs.readFileSync(path.join(__dirname, '../assets', n), 'utf8');
const img = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=';
const scripts = '<script>' + wb('svg-view.js') + wb('viewer.js') + '</script>';
const bridgeSource = dash('dashboard-shell-bridge.js');
const begin = bridgeSource.indexOf('if (e.origin !== location.origin) return;');
const end = bridgeSource.indexOf('var m = window.WsShell.message', begin);
const bridge = '<script>function shEnt(source) { return [...document.querySelectorAll(".sframe")].find(f => f.contentWindow === source); } window.addEventListener("message", function(e) {' + bridgeSource.slice(begin, end) + '});</script>';
const body = '<div class="bub"><img id="sent" src="' + img + '"></div><span class="ichip" data-icapsule tabindex="0"><img src="' + img + '"><button id="remove" onclick="this.parentNode.remove()">×</button></span><img class="icapsule-pop-img" src="' + img + '">';
function html(content) { return '<!doctype html><meta charset="utf-8"><style>img { width:64px;height:64px; } ' + wb('page-sticky.css') + wb('viewer.css') + '</style><body>' + content + scripts; }
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
 const page = await browser.newPage({viewport:{width:1200,height:900}});
 await page.route('http://viewer.test/**', route => {
  const url = new URL(route.request().url());
  const content = url.pathname === '/nested' ? html('<iframe class="sframe" src="/host?frame=1"></iframe>') + bridge : url.pathname === '/host' ? html('<iframe class="sframe" style="width:320px;height:340px" src="/child?frame=1&compact=1"></iframe>') + bridge : html(body);
  return route.fulfill({contentType:'text/html', body:content});
 });
 await page.goto('http://viewer.test/host');
 const child = page.frameLocator('.sframe');
 for (const [selector, close] of [['#sent','button'],['.ichip img','backdrop'],['.icapsule-pop-img','escape']]) {
  await child.locator(selector).click();
  await page.locator('.wbv:not([hidden])').waitFor();
  assert.deepEqual(await page.locator('.wbv').boundingBox(), {x:0,y:0,width:1200,height:900});
  assert.equal(await child.locator('.wbv').count(),0);
  if(close === 'button') await page.locator('[data-act="close"]').click();
  else if(close === 'backdrop') await page.locator('.wbv-stage').click({position:{x:2,y:2}});
  else await page.keyboard.press('Escape');
  await page.locator('.wbv[hidden]').waitFor({state:'attached'});
 }
 assert.equal(await page.evaluate(() => document.activeElement === document.querySelector('iframe')), true, 'close restores frame focus');
 await child.locator('#remove').click();
 assert.equal(await child.locator('.ichip').count(),0);
 await page.evaluate(src => {
  const source = document.querySelector('iframe').contentWindow;
  for(const [origin, from, image] of [
   ['https://evil.test',source,{src}], [location.origin,window,{src}],
   [location.origin,source,{src:'javascript:alert(1)'}],
   [location.origin,source,{src:'data:text/html,<script>alert(1)</script>'}]
  ]) window.dispatchEvent(new MessageEvent('message',{origin,source:from,data:{wsImageViewer:'open',image}}));
 },img);
 assert.equal(await page.locator('.wbv:not([hidden])').count(),0);
 await page.goto('http://viewer.test/nested');
 await page.frameLocator('.sframe').frameLocator('.sframe').locator('#sent').click();
 await page.locator('.wbv:not([hidden])').waitFor();
 assert.deepEqual(await page.locator('.wbv').boundingBox(), {x:0,y:0,width:1200,height:900});
 await page.keyboard.press('Escape');
 await page.goto('http://viewer.test/host');
 const docChild = page.frames().find(f => f.url().includes('/child'));
 await docChild.evaluate(src => {
   const frame = document.createElement('iframe');
   frame.className = 'doc-frame';
   frame.setAttribute('sandbox', 'allow-scripts');
   frame.srcdoc = '<script>parent.postMessage({wbDoc:"view",kind:"img",src:' + JSON.stringify(src) + '}, "*")<\/script>';
   document.body.append(frame);
 }, img);
 await page.locator('.wbv:not([hidden])').waitFor();
 assert.deepEqual(await page.locator('.wbv').boundingBox(), {x:0,y:0,width:1200,height:900});
 await page.keyboard.press('Escape');
 await page.goto('http://viewer.test/child');
 await page.locator('#sent').click();
 await page.locator('.wbv:not([hidden])').waitFor();
 await page.keyboard.press('Escape');
 await page.locator('.wbv[hidden]').waitFor({state:'attached'});
 await page.evaluate(() => {
   const dialog = document.createElement('dialog');
   dialog.innerHTML = '<button id="modal-opener">Open image</button>';
   document.body.append(dialog); dialog.showModal();
   document.querySelector('#modal-opener').focus();
 });
 await page.evaluate(src => window.WsWhiteboardViewer.open({src}), img);
 await page.locator('dialog:modal .wbv:not([hidden])').waitFor();
 assert.equal(await page.evaluate(() => document.querySelector('.wbv').contains(document.activeElement)), true);
 await page.keyboard.press('Escape');
 assert.equal(await page.locator('dialog:modal').count(), 1, 'Escape leaves Settings open');
 assert.equal(await page.evaluate(() => document.activeElement.id), 'modal-opener');
 await page.evaluate(() => document.querySelector('dialog').close());
 await page.evaluate(src => window.WsWhiteboardViewer.open({src}), img);
 assert.equal(await page.locator('body > .wbv:not([hidden])').count(), 1, 'next open returns to body');
 console.log('PASS modal dialog image viewer layering, focus, Escape and reparenting');
 console.log('PASS compact sent/attached/popover images: top viewport, close/backdrop/Escape, remove, trust/scheme checks, standalone');
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode=1; });
