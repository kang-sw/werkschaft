const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    const tab = await browser.newPage({viewport:{width:1440,height:1000},reducedMotion:'reduce'});
    const errors = [], consoleErrors = [];
    tab.on('pageerror', e => { errors.push(e.stack || e.message); console.error('pageerror',e.stack || e.message); });
    tab.on('console', m => { if (m.type() === 'error') { consoleErrors.push({text:m.text(),location:m.location()}); console.error('console error',m.text(),m.location()); } });
    const update = async op => assert.equal((await fetch(controls+'?op='+op)).status, 204);
    let page;
    async function open(op) {
      if (op) await update(op);
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on');
      await host.waitFor();
      page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots === 1);
      await page.waitForFunction(() => window.WsBoardAnchor?.select).catch(async error => {
        console.error('setup diagnostics', await page.evaluate(() => ({
          bcol:!!document.getElementById('bcol'), board:!!document.querySelector('[data-region=board],#board,#r-board'),
          anchor:!!window.WsBoardAnchor,stats:window.__wsBoardJsonStats,href:location.href
        })),{errors,consoleErrors});
        throw error;
      });
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => window.WsBoardAnchor.select(el,{smooth:false}));
    }
    async function delta(op) {
      const before = await page.evaluate(() => window.__wsBoardJsonStats.deltas);
      await update(op);
      await page.waitForFunction(n => window.__wsBoardJsonStats.deltas > n, before);
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    }
    const unique = async () => assert.deepEqual(await page.evaluate(() => {
      const ids = [...document.querySelectorAll('[id]')].map(el => el.id).filter(id => /^[ep]\d+$/.test(id));
      return ids.filter((id,i) => ids.indexOf(id) !== i);
    }), [], 'entry and panel anchors are unique');

    await open();
    await page.evaluate(() => window.replyBody = document.querySelector('#e1 strong'));
    await delta('pair');
    await page.locator('.wb-pair-reply').waitFor();
    assert.equal(await page.evaluate(() => window.replyBody === document.querySelector('.wb-pair-reply strong')), true, 'pair reuses reply body');
    await unique();
    await page.evaluate(() => window.panelBody = document.querySelector('#p1 .entry-body').firstElementChild);
    await delta('unpair');
    assert.equal(await page.evaluate(() => window.replyBody === document.querySelector('#e1 strong')), true, 'unpair reuses reply body');
    assert.equal(await page.evaluate(() => window.panelBody === document.querySelector('#p1 .entry-body').firstElementChild), true, 'unpair reuses panel body');
    await unique();
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow), 0, 'pairing uses keyed path');
    console.log('pair/unpair: reused reply/panel bodies; unique eN/pN; keyed path');

    await open('sheet');
    const panel = page.locator('#p1');
    await panel.locator('iframe').waitFor();
    await panel.locator('summary > .d-max').click();
    await page.waitForFunction(() => document.querySelector('#p1')?.hasAttribute('data-max'));
    await page.evaluate(() => {
      const shell = document.querySelector('#p1'), frame = shell.querySelector('iframe');
      const b = shell.getBoundingClientRect();
      window.sheet = {shell,frame,w:b.width,h:b.height,loads:0};
      frame.addEventListener('load', () => sheet.loads++);
    });
    await delta('append');
    assert.deepEqual(await page.evaluate(() => {
      const shell = document.querySelector('#p1'), b = shell.getBoundingClientRect();
      return [shell===sheet.shell,shell.querySelector('iframe')===sheet.frame,b.width===sheet.w,b.height===sheet.h,sheet.loads];
    }), [true,true,true,true,0], 'same-topic append preserves connected sheet and dimensions');
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow), 0);
    await page.evaluate(() => {
      window.revealGate = {raf:window.requestAnimationFrame,timer:window.setTimeout,callbacks:[]};
      window.requestAnimationFrame = function(fn) {
        if (String(fn).includes('frameReveal(f)')) { revealGate.callbacks.push(fn); return 0; }
        return revealGate.raf.call(window,fn);
      };
      window.setTimeout = function(fn,ms,...args) {
        if (String(fn).includes('frameReveal(nf)')) return 0;
        return revealGate.timer.call(window,fn,ms,...args);
      };
    });
    await delta('version');
    await page.waitForFunction(() => document.querySelector('#p1 .doc-frame-next')?.wbShowing);
    assert.deepEqual(await page.evaluate(() => {
      const panel = document.querySelector('#p1'), next = panel.querySelector('.doc-frame-next');
      const box = sheet.frame.getBoundingClientRect(), incoming = next.getBoundingClientRect();
      return [panel===sheet.shell,sheet.frame.isConnected,box.width===incoming.width,box.height===incoming.height,panel.hasAttribute('data-max')];
    }), [true,true,true,true,true], 'double buffer paints at final sheet dimensions');
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slowReasons.panelVersion), 1);
    await page.evaluate(() => {
      window.requestAnimationFrame = revealGate.raf; window.setTimeout = revealGate.timer;
      revealGate.callbacks.splice(0).forEach(fn => fn());
    });
    await page.waitForFunction(() => !sheet.frame.isConnected && !document.querySelector('#p1 .doc-frame-next'));
    console.log('sheet append: keyed identity/dimensions; version: explicit panelVersion fallback and double buffer');

    await open('reset');
    await delta('rich');
    await page.locator('pre.mermaid[data-processed]').waitFor();
    await page.locator('.ws-math[data-math-rendered]').waitFor();
    await page.evaluate(() => {
      window.rich = {diagram:document.querySelector('pre.mermaid'),math:document.querySelector('.ws-math'),changes:0};
      new MutationObserver(rs => rich.changes += rs.length).observe(rich.diagram,{subtree:true,childList:true,attributes:true});
      new MutationObserver(rs => rich.changes += rs.length).observe(rich.math,{subtree:true,childList:true,attributes:true});
    });
    await delta('append');
    assert.deepEqual(await page.evaluate(() => [rich.diagram===document.querySelector('pre.mermaid'),rich.math===document.querySelector('.ws-math'),rich.changes]), [true,true,0]);
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow),0);
    console.log('Mermaid/math: hydrate new roots once; unchanged nodes untouched');

    await open('history');
    await page.evaluate(() => window.wbHistory.loadTarget(document,'e1'));
    await page.locator('#e1').waitFor({state:'attached'});
    await unique();
    await delta('append');
    await page.evaluate(() => window.wbHistory.loadTarget(document,'e1'));
    await page.locator('#e1').waitFor({state:'attached'});
    assert(await page.evaluate(() => window.__wsBoardJsonStats.patched+window.__wsBoardJsonStats.slow>0));
    console.log('history target: lazy hydration survives JSON delta');

    await open('closed');
    await page.locator('button.closed-more').first().evaluate(el => el.click());
    await page.locator('.closed-page').waitFor({state:'attached'});
    const names = await page.locator('.closed-page section.topic').evaluateAll(ns => ns.map(n=>n.dataset.topic));
    await delta('append');
    assert.deepEqual(await page.locator('.closed-page section.topic').evaluateAll(ns=>ns.map(n=>n.dataset.topic)), names);
    const cache = await page.evaluate(() => window.__wsBoardJsonStats.cache());
    assert(cache.unprotectedEntries <= 512 && cache.unprotectedBytes <= 4*1024*1024);
    assert.deepEqual(errors,[]);
    console.log('closed pagination retained; fragment cache within 512 / 4 MiB');
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1)});
