const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, workBase, root] = process.argv.slice(2);
async function settleBulkLayout(page) {
 await page.evaluate(() => { window.__bulkQuietFrames = 0; });
 await page.waitForFunction(() => {
  const p = window.wsLayoutScheduler?.pending?.();
  const s = window.WsBoardScroll;
  if (!p || !s) return false;
  const idle = (s.ready() || s.state() === 'IDLE') && !s.active() && !s.scrolling() && !s.keeping() &&
   !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
  const col = document.getElementById('bcol'), c = col.getBoundingClientRect();
  const measured = Array.from(col.querySelectorAll('.doc-frame[data-srcdoc]')).every(f => {
   const r = f.getBoundingClientRect();
   return r.bottom <= c.top || r.top >= c.bottom || parseFloat(f.style.height) > 0;
  });
  window.__bulkQuietFrames = idle && measured ? window.__bulkQuietFrames + 1 : 0;
  return window.__bulkQuietFrames >= 3;
 });
}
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
   // Hold all's scope is server-backed: folded C, virtualized E and closed-details F count too.
   assert.equal(await button.getAttribute('title'), 'Hold 7 open asks for later');
   await page.locator('#item-3 .opt[data-opt]').first().click();
   assert.equal(await page.locator('section.topic[data-topic="D"]').getAttribute('data-state-filtered'), '');
   await page.waitForFunction(() => document.querySelector('.board-hold-all').title.includes('6'));
   assert.equal(await page.locator('#bgal #item-4').count(), 1);
   assert.equal(await page.locator('section.topic[data-topic="C"]').getAttribute('data-size'), 'fold');
   // Virtualize E (body detached, server head chips remain) and close F's ack inside <details>.
   await page.evaluate(() => {
    const e = document.querySelector('section.topic[data-topic="E"]');
    e.setAttribute('data-wb-virtual', '1');
    document.getElementById('item-7').remove();
    const ack = document.getElementById('item-8'), det = document.createElement('details');
    ack.before(det); det.append(ack);
    window.WsCards.syncHoldAll();
   });
   assert.equal(await page.locator('#item-7').count(), 0);
   assert.equal(await page.locator('details:not([open]) #item-8').count(), 1);
   assert.equal(await button.getAttribute('title'), 'Hold 6 open asks for later');
   const dialog = page.locator('dialog.rdeldlg.ws-confirm');
   async function open(copy) {
    await button.click(); await dialog.waitFor({state:'visible'});
    assert.equal(await dialog.locator('h2').innerText(), copy || 'Hold 6 open asks for later? 1 more open ask in topics hidden by the filter stays open.');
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
   // The server holds the drafted #item-3 too; its explicit answer clears that hold once.
   const draftRelease = tab.waitForRequest(r => r.method()==='POST' && new URL(r.url()).pathname.endsWith('/board/hold') && r.postDataJSON().id==='3');
   await dialog.locator('.pbtn.go').click();
   const saved = await response; assert.equal(saved.status(),200);
   assert.deepEqual((await saved.json()).held.sort(), ['1','2','3','4','5','7','8']);
   assert(posts[0].url.endsWith('/board/holds'));
   // Virtualized E counts by head chip only, so the bound carries no max_id.
   assert.deepEqual(Object.keys(posts[0].body).sort(), ['all_open','expect_count','held','topics']);
   assert.equal(posts[0].body.all_open, true); assert.equal(posts[0].body.held, true); assert.equal(posts[0].body.expect_count, 7);
   // The bound names every visible (filter-matching) topic, so the ask-free
   // runway topic G is in scope too; filtered D stays out.
   assert.deepEqual(posts[0].body.topics.slice().sort(), ['A','B','C','E','F','G']);
   assert.deepEqual((await draftRelease).postDataJSON(), {id:'3', held:false});
   assert.equal(posts.length,2);
   await page.waitForFunction(() => document.querySelector('.board-hold-all').disabled);
   for (const id of [1,2,4,5,8]) assert(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held') || e.hasAttribute('data-wb-held')));
   for (const id of [3,6]) assert.equal(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held') || e.hasAttribute('data-wb-held')), false);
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
    // The head's action tray expands on hover/focus only; measure it expanded.
    await page.locator('section.topic[data-topic="A"] > .tophead').hover();
    await page.waitForFunction(() => document.querySelector('section.topic[data-topic="A"] .wb-topic-hold').getBoundingClientRect().width > 0);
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
   // The simulated answers above drop A's hold styling locally; resync both asks through
   // the explicit-ids batch route (release, then hold) so the board reconciles from the server.
   for (const held of [false, true]) {
    const sync = await context.request.post(base+'/s/'+theme+'/board/holds', {data:{ids:['1','2'],held},headers:{Origin:base}});
    assert.equal(sync.status(), 200);
    await page.waitForFunction(h => ['item-1','item-2'].every(id => document.getElementById(id).classList.contains('wb-held') === h), held);
   }
   console.log(theme + ': per-topic resume/hold and sibling isolation passed');
   // The open-question dock keeps a topic's asks on screen while the topic is in
   // view, so scroll A wholly above the viewport to exercise the real floating capsule.
   await settleBulkLayout(page);
   const scrollPlan = await page.evaluate(() => {
    const a = document.querySelector('#bcol section.topic[data-topic=A]');
    const g = document.querySelector('#bcol section.topic[data-topic=G]');
    let s = document.getElementById('bcol');
    while (s && s !== document.scrollingElement && !(s.scrollHeight > s.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(s).overflowY))) s = s.parentElement;
    s = s || document.scrollingElement;
    window.__bulkScroller = s;
    const ar = a.getBoundingClientRect(), gr = g.getBoundingClientRect();
    const top = s === document.scrollingElement ? 0 : s.getBoundingClientRect().top;
    return {
     aBottom: ar.bottom, gTop: gr.top, gBottom: gr.bottom,
     target: s.scrollTop + ar.bottom - top + 1,
     maxScrollTop: Math.max(0, s.scrollHeight - s.clientHeight),
    };
   });
   assert(scrollPlan.gTop >= scrollPlan.aBottom - 2, 'G must remain below A before the bulk scroll');
   assert(scrollPlan.gBottom > scrollPlan.target, 'G must provide trailing scroll extent');
   assert(scrollPlan.target <= scrollPlan.maxScrollTop, 'A scroll target must fit within the scroller');
   await page.evaluate(({target}) => {
    window.__bulkScroller.scrollTop = target;
    window.wbPill.update();
   }, scrollPlan);
   await settleBulkLayout(page);
   await page.waitForFunction(() => {
    const s = window.__bulkScroller, top = s === document.scrollingElement ? 0 : s.getBoundingClientRect().top;
    return document.querySelector('#bcol section.topic[data-topic="A"]').getBoundingClientRect().bottom <= top;
    });
   await page.waitForFunction(() => {
    const count = cls => Array.from(document.querySelectorAll('.oq-seg.'+cls+' .n')).some(e => Number(e.textContent) >= (cls === 'ans' ? 1 : 2));
    return count('ans') && count('wb-oq-held');
   });
   assert.deepEqual(await page.evaluate(() => window.wbPill.visibleOpenAsks().map(x => x.id)), []);
   await button.evaluate(e => e.click()); assert.equal(await dialog.count(),0);
   await tab.locator('.rs[data-rid="'+theme+'"] .qbn').waitFor();
   // Clear the protected draft before the clean all-held rail sub-check; drafts automatically clear holds.
   await page.locator('#item-3 .opt[aria-pressed="true"]').click();
   await page.waitForFunction(() => window.wbPill.holdAllScope().count === 1 && window.wbPill.holdAllScope().hidden === 1);
   // Unfiltered view: Hold all covers the whole board without a topics scope or disclosure.
   if (await page.locator('.board-state-trigger').isVisible()) {
    await page.locator('.board-state-trigger').click();
    await page.locator('.board-state-option[data-filter="all"]').click();
   } else await page.locator('.board-state-radio[data-filter="all"]').click();
   await page.waitForFunction(() => !document.querySelector('section.topic[data-topic="D"]').hasAttribute('data-state-filtered'));
   await page.waitForFunction(() => document.querySelector('.board-hold-all').title === 'Hold 2 open asks for later');
   await open('Hold 2 open asks for later?');
   // Another tab releases #item-1 while the confirm is open: the confirmed bound
   // no longer matches, so nothing is held until the user re-confirms 3.
   const release = await context.request.post(base+'/s/'+theme+'/board/holds', {data:{ids:['1'],held:false},headers:{Origin:base}});
   assert.equal(release.status(), 200);
   const conflict = tab.waitForResponse(r => r.url().endsWith('/board/holds') && r.request().method()==='POST');
   await dialog.locator('.pbtn.go').click();
   const stale = await conflict; assert.equal(stale.status(), 409);
   assert.deepEqual(posts.at(-1).body, {all_open:true, held:true, expect_count:2, max_id:6});
   assert.deepEqual(await stale.json(), {count:3, max_id:6});
   await page.waitForFunction(() => Array.from(document.querySelectorAll('dialog.ws-confirm')).some(d => d.open && d.querySelector('h2').textContent === 'Hold 3 open asks for later?'));
   for (const id of [3,6]) assert.equal(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held')), false);
   const allResponse = tab.waitForResponse(r => r.url().endsWith('/board/holds') && r.request().method()==='POST');
   await page.locator('dialog.ws-confirm[open] .pbtn.go').click();
   const all = await allResponse; assert.equal(all.status(),200);
   assert.deepEqual(posts.at(-1).body, {all_open:true, held:true, expect_count:3, max_id:6});
   assert.deepEqual((await all.json()).changed.sort(), ['1','3','6']);
   await page.waitForFunction(() => document.querySelector('.board-hold-all').disabled);
   for (const id of [1,3,6]) assert(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held')));
   await tab.locator('.rs[data-rid="'+theme+'"] .qbn').waitFor({state:'detached'});
   assert.deepEqual(errors,[]);
   // A draft note and sent marks on held asks are not explicit answers: after a
   // pill update and redraw they stay held and post no unhold.
   const marked = posts.length;
   await page.evaluate(() => {
    window.WsBoardNotes.set('item:' + document.getElementById('item-1').getAttribute('data-id'), 'looks good');
    document.getElementById('item-3').classList.add('sent-held');
    document.getElementById('item-6').classList.add('sent-sent');
    window.wbPill.update();
   });
   // Barrier: frames for the redraw, then a page request ordered after any unhold POST.
   await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
   await page.evaluate(() => fetch(location.href, {method:'HEAD'}).then(r => r.status));
   for (const id of [1,3,6]) assert(await page.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held')), 'draft/sent mark kept the hold on #item-'+id);
   assert.deepEqual(posts.slice(marked), []);
   // Revealed again from server HTML, the folded, virtualized and closed-details asks render held.
   await tab.reload();
   await tab.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('#item-7'));
   const fresh = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
   for (const id of [5,7,8]) assert(await fresh.locator('#item-'+id).evaluate(e => e.classList.contains('wb-held')), 'server-rendered hold on #item-'+id);
   assert.deepEqual(errors,[]);
   console.log(theme + ': initial toolbar, gallery/fold/virtual/details/filter/draft, cancel/focus, scoped and unfiltered all_open holds, disclosure, chips, disabled, rail SSE and reveal passed');
   // A fresh page: the reloaded session tab may still be settling its own navigation.
   const wtab = await context.newPage();
   await wtab.goto(workBase+'/w/'+root.replace(/\\/g,'/').replace(/^\//,'').split('/').map(encodeURIComponent).join('/').replace(/^([A-Za-z])%3A/,'$1:'));
   await wtab.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('.board-acts'));
   const work = await (await wtab.locator('iframe.sframe.on').elementHandle()).contentFrame();
   assert.equal(await work.locator('.board-acts .board-hold-all').count(),0);
   console.log(theme + ': worktree omission passed');
   await context.close();
  }
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode=1; });
