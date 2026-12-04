const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, workBase, root] = process.argv.slice(2);
(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  for (const theme of ['dark', 'light']) {
   const context = await browser.newContext({ viewport: { width: 1600, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
   context.setDefaultTimeout(15000);
   await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
   await context.addInitScript(rid => {
    if (self.origin === "null") return;
    localStorage.setItem('ws.dashboard.cards.' + rid + '.state-filter', 'discussing');
    localStorage.setItem('ws.dashboard.cards.' + rid, JSON.stringify({cards: [], topics: [{n:'B',p:1}, {n:'C',f:true}], bb:500, cw:380}));
   }, theme);
   const tab = await context.newPage();
   const posts = [], errors = [];
   tab.on('pageerror', e => errors.push(e.message));
   tab.on('request', r => { if (r.method() === 'POST' && /\/board\/holds?$/.test(new URL(r.url()).pathname)) posts.push({url:r.url(), body:r.postDataJSON()}); });
   await tab.goto(base + '/s/' + theme);
   await tab.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('.board-hold-all'));
   const page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
   const button = page.locator('.board-hold-all');
   await page.waitForFunction(() => !document.querySelector('.board-hold-all').disabled);
   assert(await button.isVisible());
   assert.equal(await button.evaluate(e => e.previousElementSibling.id), 'board-audit-slot');
   assert.equal(await button.locator('use').getAttribute('href'), '#i-pause');
   // Initial load must synchronize without requiring a toolbar click.
   assert.equal(await button.getAttribute('title'), await button.getAttribute('aria-label'));
   assert.equal(await button.getAttribute('title'), 'Hold 4 visible open asks for later');
   await page.locator('#item-3 .opt[data-opt]').first().click();
   assert.equal(await page.locator('section.topic[data-topic="D"]').getAttribute('data-state-filtered'), '');
   await page.waitForFunction(() => document.querySelector('.board-hold-all').title.includes('3'));
   assert.equal(await page.locator('#bgal #item-4').count(), 1);
   assert.equal(await page.locator('section.topic[data-topic="C"]').getAttribute('data-size'), 'fold');
   const dialog = page.locator('dialog.rdeldlg.ws-confirm');
   async function open() {
    await button.click(); await dialog.waitFor({state:'visible'});
    assert.equal(await dialog.locator('h2').innerText(), 'Hold 3 visible open asks for later?');
    assert(await dialog.locator('.pbtn.go').isVisible());
    assert(await dialog.locator('.pbtn:not(.go)').evaluate(e => e === document.activeElement));
    const colors = await dialog.locator('.pbtn.go').evaluate(e => ({fg:getComputedStyle(e).color,bg:getComputedStyle(e).backgroundColor}));
    assert.notEqual(colors.fg, colors.bg);
   }
   await open(); await tab.keyboard.press('Escape');
   await dialog.waitFor({state:'detached'});
   assert(await button.evaluate(e => e === document.activeElement)); assert.equal(posts.length,0);
   await open();
   const rect = await dialog.boundingBox();
   const frameRect = await tab.locator('iframe.sframe.on').boundingBox();
   await tab.mouse.click(frameRect.x + Math.max(1,rect.x-10), frameRect.y + Math.max(1,rect.y-10));
   await dialog.waitFor({state:'detached'});
   assert(await button.evaluate(e => e === document.activeElement)); assert.equal(posts.length,0);
   await open();
   const response = tab.waitForResponse(r => r.url().endsWith('/board/holds') && r.request().method()==='POST');
   await dialog.locator('.pbtn.go').click();
   const saved = await response; assert.equal(saved.status(),200);
   assert.deepEqual((await saved.json()).held.sort(), ['1','2','4']);
   assert.equal(posts.length,1); assert(posts[0].url.endsWith('/board/holds'));
   assert.deepEqual(posts[0].body.ids.sort(), ['1','2','4']);
   await page.waitForFunction(() => document.querySelector('.board-hold-all').disabled);
   for (const id of [1,2,4]) assert(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held') || e.hasAttribute('data-wb-held')));
   for (const id of [3,5,6]) assert.equal(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held') || e.hasAttribute('data-wb-held')), false);
   assert.equal(await page.locator('#item-3 .opt[aria-pressed="true"]').count(), 1);
   for (const [topic, held, answered] of [['A',2,1],['B',1,0]]) {
    const bar = page.locator('section.topic[data-topic="'+topic+'"] .tophead .tbar');
    assert.equal(await bar.locator('.chip.policy').getAttribute('data-status-count'),'0');
    assert.equal(await bar.locator('.wb-chip-held').getAttribute('data-status-count'),String(held));
    assert.equal(await bar.locator('.wb-chip-ans').getAttribute('data-status-count'),String(answered));
   }
   const topicHold = page.locator('section.topic[data-topic="A"] .wb-topic-hold');
   assert.equal(await topicHold.getAttribute('data-hold-action'), 'resume');
   async function assertTopicGeometry() {
    const geometry = await topicHold.evaluate(el => {
      const r = el.getBoundingClientRect();
      const neighbors = Array.from(el.parentElement.querySelectorAll('.wb-topic-close, .tnote-toggle')).map(n => n.getBoundingClientRect());
      return { width:r.width, overlap:neighbors.some(n => r.left < n.right && r.right > n.left && r.top < n.bottom && r.bottom > n.top) };
    });
    assert.equal(geometry.width, 24);
    assert.equal(geometry.overlap, false);
    assert.equal(await topicHold.locator('.wb-hold-play').isVisible(), true);
    assert.equal(await topicHold.locator('.wb-hold-pause').isVisible(), false);
   }
   await assertTopicGeometry();

   let topicResponse = tab.waitForResponse(r => r.url().endsWith('/board/holds') && r.request().method()==='POST');
   await topicHold.click();
   assert.equal((await topicResponse).status(), 200);
   await page.waitForFunction(() => document.querySelector('section.topic[data-topic="A"] .wb-topic-hold').getAttribute('data-hold-action') === 'hold');
   assert.deepEqual(posts.at(-1).body, {ids:['1','2'], held:false});
   assert(await page.locator('#item-4').evaluate(e => e.classList.contains('wb-held') || e.hasAttribute('data-wb-held')));
   assert.equal(await button.isEnabled(), true);
   // Restore just one ask, leaving a mixed topic before the topic-wide Hold.
   const one = await context.request.post(base+'/s/'+theme+'/board/holds', {data:{ids:['1'],held:true},headers:{Origin:base}});
   assert.equal(one.status(), 200);
   await page.waitForFunction(() => document.querySelector('#item-1').classList.contains('wb-held'));
   assert.equal(await topicHold.getAttribute('data-hold-action'), 'hold');
   topicResponse = tab.waitForResponse(r => r.url().endsWith('/board/holds') && r.request().method()==='POST');
   await topicHold.click();
   assert.equal((await topicResponse).status(), 200);
   await page.waitForFunction(() => document.querySelector('section.topic[data-topic="A"] .wb-topic-hold').getAttribute('data-hold-action') === 'resume');
   assert.deepEqual(posts.at(-1).body, {ids:['2'], held:true});
   assert(await page.locator('#item-4').evaluate(e => e.classList.contains('wb-held')));
   await page.waitForFunction(() => document.querySelector('.board-hold-all').disabled);
   await topicHold.evaluate(el => {
     for (const item of el.closest('section.topic').querySelectorAll('.card.policy')) {
       const opt = item.querySelector('.opt');
       if (opt) opt.setAttribute('aria-pressed', 'true');
     }
     for (const input of el.closest('section.topic').querySelectorAll('.ckrow input')) input.checked = true;
     window.wbPill.syncTopicBars();
   });
   assert.equal(await topicHold.isVisible(), true);
   assert.equal(await topicHold.isDisabled(), true);
   assert.equal(await topicHold.locator('.wb-hold-pause').isVisible(), true);
   assert.equal(await topicHold.evaluate(el => getComputedStyle(el).opacity), '0.45');
   await topicHold.evaluate(el => {
     for (const opt of el.closest('section.topic').querySelectorAll('#item-1 .opt')) opt.setAttribute('aria-pressed', 'false');
     for (const input of el.closest('section.topic').querySelectorAll('.ckrow input')) input.checked = false;
     window.wbPill.syncTopicBars();
   });
   console.log(theme + ': per-topic resume/hold and sibling isolation passed');
   // Put A's asks below the viewport to exercise the real floating capsule.
   await page.evaluate(() => { document.getElementById('bcol').scrollTop = 0; window.wbPill.update(); });
   await page.waitForFunction(() => {
    const count = cls => Array.from(document.querySelectorAll('.oq-seg.'+cls+' .n')).some(e => Number(e.textContent) >= (cls === 'ans' ? 1 : 2));
    return count('ans') && count('wb-oq-held');
   });
   assert.equal(await page.evaluate(() => window.wbPill.visibleOpenAsks().length), 0);
   await button.evaluate(e => e.click()); assert.equal(await dialog.count(),0);
   await tab.locator('.rs[data-rid="'+theme+'"] .qdot').waitFor();
   // Clear the protected draft before the clean all-held rail sub-check; drafts automatically clear holds.
   await page.locator('#item-3 .opt[aria-pressed="true"]').click();
   // A clean second step holds the remaining server-open asks to prove rail SSE clears.
   const all = await context.request.post(base+'/s/'+theme+'/board/holds', {data:{ids:['3','5','6'],held:true},headers:{Origin:base}});
   assert.equal(all.status(),200);
   await tab.locator('.rs[data-rid="'+theme+'"] .qdot').waitFor({state:'detached'});
   assert.deepEqual(errors,[]);
   console.log(theme + ': initial toolbar, gallery/fold/filter/draft, cancel/focus, one batch, persisted holds, chips, disabled and rail SSE passed');
   await tab.goto(workBase+'/w/'+root.replace(/\\/g,'/').replace(/^\//,'').split('/').map(encodeURIComponent).join('/').replace(/^([A-Za-z])%3A/,'$1:'));
   await tab.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('.board-acts'));
   const work = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
   assert.equal(await work.locator('.board-acts .board-hold-all').count(),0);
   console.log(theme + ': worktree omission passed');
   await context.close();
  }
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode=1; });
