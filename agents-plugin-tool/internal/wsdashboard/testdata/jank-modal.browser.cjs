'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const read = f => fs.readFileSync(path.join(__dirname, '../assets', f), 'utf8');
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const width of [1280, 600]) for (const theme of ['dark', 'light']) {
   const page = await browser.newPage({viewport:{width,height:800}});
   await page.setContent('<html data-theme="' + theme + '"><body></body></html>');
   await page.addStyleTag({content:fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/page.css'), 'utf8')});
   await page.addStyleTag({content:read('dashboard-jank.css')});
   const dashboard = read('dashboard.js') + read('dashboard-layout-answers.js');
   await page.addScriptTag({content:`
    var doc=document, shHidden=false;
    function docHidden(){return false}
    function q(s,e){return Array.from((e||doc).querySelectorAll(s))}
    var wsI18n={lang:'en'};
    function wsT(k,n){return k==='js.relago.now'?'just now':n+' minutes ago'}
    function wsDtf(){return new Intl.DateTimeFormat('en',{timeStyle:'medium'})}
    ` + dashboard.slice(dashboard.indexOf('  function dur('), dashboard.indexOf("  // A usage limit's pace:")) + read('dashboard-ticks.js')});
   await page.addScriptTag({content:readAssetSource('wsdashboard', 'dashboard-jank.js')});
   await page.evaluate(() => {WsJank.stop(); WsJank.clear(); WsJank.openModal()});
   assert.deepEqual(await page.evaluate(() => ['.d-jank-empty','.d-jank-body'].map(s=>getComputedStyle(document.querySelector(s)).display)), ['grid','none']);
   for (const count of [1,10]) {
    await page.evaluate(count => {
     WsJank.clear();
     for(let i=0;i<count;i++) WsJank.ingest({id:'fixture-'+i,wallTs:Date.now()-180000-i*1000,startPerf:i*1000,durMs:500+i,source:'loaf',frameKind:'dash',scripts:[]});
    }, count);
    assert.equal(await page.locator('.d-jank-item').count(), count);
    assert.equal(await page.locator('.d-jank-empty').evaluate(e=>getComputedStyle(e).display), 'none');
    assert.equal(await page.locator('.d-jank-body').evaluate(e=>getComputedStyle(e).display), 'grid');
    for (const text of await page.locator('.d-jank-item time[data-ms]').allTextContents()) assert.equal(text,'3 minutes ago');
    assert.equal(await page.locator('.d-jank-time').count(), count);
    await page.locator('.d-jank-item').last().click();
    assert.equal(await page.locator('.d-jank-item').last().getAttribute('aria-selected'), 'true');
    assert.match(await page.locator('.d-jank-detail').textContent(), /500ms/);
    assert.ok(await page.locator('.d-jank-body').evaluate(e => {
     const r=e.getBoundingClientRect(), m=e.closest('.d-jank-modal').getBoundingClientRect();
     return r.height>100 && r.bottom<=m.bottom && e.scrollWidth<=e.clientWidth;
    }));
    assert.ok(await page.locator('.d-jank-list').evaluate(e=>e.clientHeight>0 && getComputedStyle(e).overflowY==='auto'));
   }
   // Ingest a <60s stall so deadline-based dashboard-ticks.js uses 1s ticks below 60s (instead of 60s buckets above).
   await page.evaluate(() => {
    WsJank.clear();
    WsJank.ingest({id:'fixture-tick',wallTs:Date.now()-57500,startPerf:0,durMs:500,source:'loaf',frameKind:'dash',scripts:[]});
   });
   assert.equal(await page.locator('.d-jank-item time[data-ms]').textContent(), 'just now');
   await page.waitForFunction(() => document.querySelector('.d-jank-item time[data-ms]').textContent === '1 minutes ago');
   await page.close();
  }
  console.log('Chromium PASS: 0/1/10 stalls, desktop/mobile, dark/light, selection, initial and live relative times');
 } finally { await browser.close() }
})().catch(e=>{console.error(e);process.exitCode=1});
