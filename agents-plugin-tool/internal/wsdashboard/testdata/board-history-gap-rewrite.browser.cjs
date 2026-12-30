const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    for (const keyed of [true, false]) {
      const context = await browser.newContext({viewport:{width:1440,height:1000},reducedMotion:'reduce'});
      await context.addInitScript(on => {
        if (on) localStorage.removeItem('ws.boardJson');
        else localStorage.setItem('ws.boardJson','0');
      }, keyed);
      const tab = await context.newPage();
      require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(tab);
      const errors = [];
      tab.on('pageerror', e => errors.push(e.message));
      await tab.addInitScript(require('./board-json-retained.browser.cjs').boardProbe, true);
      const update = async op => assert.equal((await fetch(controls+'?op='+op)).status,204);
      const source = async () => (await fetch(controls+'?op=source')).text();
      await update('gap-history');
      const before = await source();
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on'); await host.waitFor();
      const page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.WsBoardAnchor?.select && window.wbHistory);
      if (keyed) await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots === 1);
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => WsBoardAnchor.select(el,{smooth:false}));
      // An old ask is visible in the hydrated board but only exists in
      // template.content on the server. A hold echo must compare it too.
      const reader = await page.evaluate(src => {
        const doc = new DOMParser().parseFromString(src,'text/html');
        const shown = new Set([...doc.querySelectorAll('.wb-entry[id]')].map(r => r.id));
        return [...doc.querySelectorAll('template[data-history-gap]')]
          .flatMap(t => [...t.content.querySelectorAll('.timeline-ask[id]')])
          .find(r => !shown.has(r.id) && r.querySelector('.original-question'))?.id;
      }, before);
      assert(reader,'the settled ask is only in the inert non-lazy gap');
      const row = page.locator('#'+reader);
      // Open the older-history disclosure holding the reader and bring it on screen.
      await page.evaluate(id => window.wbHistory.loadTarget(document,id),reader);
      await row.scrollIntoViewIfNeeded();
      await page.waitForFunction(id => {
        const row = document.getElementById(id), box = document.querySelector('#bcol');
        const r = row.getBoundingClientRect(), b = box.getBoundingClientRect();
        return r.height > 0 && r.bottom > b.top && r.top < b.bottom;
      },reader).catch(async e => {
        console.log('READER '+JSON.stringify(await page.evaluate(id => {
          const row = document.getElementById(id), box = document.querySelector('#bcol'), r = row.getBoundingClientRect(), b = box.getBoundingClientRect();
          const chain = []; for (let n = row; n && chain.length < 12; n = n.parentElement) chain.push(n.tagName+'.'+[...n.classList].join('.')+(n.tagName==='DETAILS'?'[open='+n.open+']':'')+' d='+getComputedStyle(n).display+' h='+Math.round(n.getBoundingClientRect().height));
          return {r:[r.top,r.bottom,r.height], b:[b.top,b.bottom], rendered: window.wbHistory.rendered ? window.wbHistory.rendered(row) : null, chain};
        },reader)));
        throw e;
      });
      const title = row.locator('.original-question .wb-hmain a');
      assert.equal(await title.textContent(), 'Original choice');
      await row.evaluate(entry => {
        window.readerBefore = {entry, body:entry.querySelector('.wb-hitem'), section:entry.closest('section.topic')};
      });
      // The topic revision (data-th) is what an applied update installs.
      const thOf = html => page.evaluate(src => new DOMParser().parseFromString(src,'text/html')
        .querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th'), html);
      const liveTh = () => page.evaluate(() => document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th'));
      const oldTh = await thOf(before);
      assert.equal(await liveTh(),oldTh,'the live topic shows the starting revision');
      const count = await page.evaluate(() => window.__wsBoardJsonStats?.deltas || 0);
      await update('gap-rewrite');
      const after = await source();
      // DOM queries deliberately skip template contents, exactly like the
      // canonical shown-row shortcut. No current-window byte may change.
      assert.deepEqual(await page.evaluate(([a,b]) => {
        const shown = html => [...new DOMParser().parseFromString(html,'text/html')
          .querySelectorAll('.entry-panel, .wb-entry:not(.panel), .doc-frame')]
          .filter(p => !p.classList.contains('doc-frame') || !p.closest('.entry-panel'))
          .map(p => p.outerHTML);
        const x = shown(a), y = shown(b);
        return [x.length > 0,JSON.stringify(x) === JSON.stringify(y)];
      }, [before,after]),[true,true],'canonical shown rows stay byte-identical');
      assert(after.includes('Revised history choice'));
      const newTh = await thOf(after);
      assert.notEqual(oldTh,newTh,'the gap rewrite changes the topic revision');
      if (keyed) await page.waitForFunction(n => window.__wsBoardJsonStats.deltas > n,count);
      await page.waitForFunction(t =>
        document.querySelector('section.topic[data-topic="alpha"]')?.getAttribute('data-th') === t, newTh);
      await title.filter({hasText:'Revised history choice'}).waitFor();
      assert.equal(await title.textContent(), 'Revised history choice');
      assert.equal(await page.locator('#item-1').count(), 1);
      assert.equal(await row.count(), 1);
      if (keyed) {
        assert.deepEqual(await row.evaluate(entry => [
          entry === readerBefore.entry, entry.querySelector('.wb-hitem') === readerBefore.body,
          entry.closest('section.topic') === readerBefore.section, __wsBoardJsonStats.fallback
        ]), [true,true,true,0], 'derived history title updates in its original body');
      }
      assert.deepEqual(await page.evaluate(() => WsBoardState().pending), []);
      assert.deepEqual(errors, []);
      console.log((keyed?'keyed':'legacy')+' SSE updated hydrated gap reader '+reader+' to '+newTh);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1)});
