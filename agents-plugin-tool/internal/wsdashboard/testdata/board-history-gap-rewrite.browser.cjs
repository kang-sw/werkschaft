const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    for (const keyed of [false, true]) {
      const context = await browser.newContext({viewport:{width:1440,height:1000},reducedMotion:'reduce'});
      await context.addInitScript(on => {
        if (on) localStorage.removeItem('ws.boardJson');
        else localStorage.setItem('ws.boardJson','0');
      }, keyed);
      const tab = await context.newPage();
      const update = async op => assert.equal((await fetch(controls+'?op='+op)).status,204);
      const source = async () => (await fetch(controls+'?op=source')).text();
      await update('history');
      const before = await source();
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on'); await host.waitFor();
      const page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.WsBoardAnchor?.select && window.wbHistory);
      if (keyed) await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots === 1);
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => WsBoardAnchor.select(el,{smooth:false}));
      // The client hydrates a non-lazy gap at load: its rows are mounted while
      // the canonical snapshot keeps them inside <template data-history-gap>,
      // outside the shown rows the staging shortcut compares.
      const reader = await page.evaluate(src => {
        const doc = new DOMParser().parseFromString(src,'text/html');
        const shown = new Set([...doc.querySelectorAll('.wb-entry[id]')].map(r => r.id));
        const rows = [...doc.querySelectorAll('template[data-history-gap]')]
          .flatMap(t => [...t.content.querySelectorAll('.wb-entry[id]')])
          .filter(r => !shown.has(r.id) && document.getElementById(r.id));
        return rows[Math.floor(rows.length / 2)]?.id;
      }, before);
      assert(reader,'a row of the inert non-lazy gap is hydrated in the live board');
      const row = page.locator('#'+reader);
      // Open the older-history disclosure holding the reader and bring it on screen.
      await page.evaluate(id => window.wbHistory.loadTarget(document,id),reader);
      await row.scrollIntoViewIfNeeded();
      await page.waitForFunction(id => {
        const row = document.getElementById(id), box = document.querySelector('#bcol');
        const r = row.getBoundingClientRect(), b = box.getBoundingClientRect();
        return r.height > 0 && r.bottom > b.top && r.top < b.bottom;
      },reader,{timeout:10000}).catch(async e => {
        console.log('READER '+JSON.stringify(await page.evaluate(id => {
          const row = document.getElementById(id), box = document.querySelector('#bcol'), r = row.getBoundingClientRect(), b = box.getBoundingClientRect();
          const chain = []; for (let n = row; n && chain.length < 12; n = n.parentElement) chain.push(n.tagName+'.'+[...n.classList].join('.')+(n.tagName==='DETAILS'?'[open='+n.open+']':'')+' d='+getComputedStyle(n).display+' h='+Math.round(n.getBoundingClientRect().height));
          return {r:[r.top,r.bottom,r.height], b:[b.top,b.bottom], rendered: window.wbHistory.rendered ? window.wbHistory.rendered(row) : null, chain};
        },reader)));
        throw e;
      });
      const oldText = await row.textContent();
      assert(oldText.includes('History '),'mounted reader has original text');
      // The topic revision (data-th) is what an applied update installs.
      const thOf = html => page.evaluate(src => new DOMParser().parseFromString(src,'text/html')
        .querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th'), html);
      const liveTh = () => page.evaluate(() => document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th'));
      const oldTh = await thOf(before);
      assert.equal(await liveTh(),oldTh,'the live topic shows the starting revision');
      const count = await page.evaluate(() => window.__wsBoardJsonStats?.deltas || 0);
      await update('gap-rewrite-'+(Number(reader.slice(1))-1));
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
      assert(after.includes('Rewritten history reader'));
      const newTh = await thOf(after);
      assert.notEqual(oldTh,newTh,'the gap rewrite changes the topic revision');
      if (keyed) await page.waitForFunction(n => window.__wsBoardJsonStats.deltas > n,count);
      // Wait for either outcome (staged, or applied under the reader) so the
      // broken shortcut fails an explicit staging assertion, not a timeout.
      await page.waitForFunction(t => window.wbPill?.pending > 0 ||
        document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th') === t,newTh);
      assert.equal(await page.evaluate(() => window.wbPill?.pending > 0),true,
        'exposed hydrated history rewrite must stage behind the pending pill ('+(keyed?'keyed':'legacy')+')');
      assert.equal(await liveTh(),oldTh,'staged topic keeps its displayed revision');
      assert.equal(await row.textContent(),oldText,'staged reader retains old text');
      await page.evaluate(() => window.wbPill.apply());
      await page.waitForFunction(t => !(window.wbPill.pending > 0) &&
        document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th') === t,newTh);
      console.log((keyed?'keyed':'legacy')+': hydrated gap reader '+reader+' staged with old revision and text; pill applied '+newTh);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1)});
