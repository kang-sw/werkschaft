const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 640, height: 700 } });
    const errors = [], fetched = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('request', r => { if (r.url().includes('/board/ref?')) fetched.push(new URL(r.url()).searchParams.get('target')); });
    await page.goto(process.argv[2]);
    const pop = page.locator('#wbref-summary');
    await pop.waitFor({state:'attached'});
    async function dismiss() { await page.keyboard.press('Escape'); await pop.waitFor({state:'hidden'}); await page.mouse.move(620, 10); }
    for (const surface of ['.chat', '#r-board']) {
      for (const kind of ['q','p','topic','e']) {
        const chip = page.locator(`${surface} .wbref[data-kind="${kind}"]`).first();
        await chip.hover(); await pop.waitFor({state:'visible'});
        assert.equal(await pop.evaluate(n => n.parentNode === document.body), true);
        assert.match(await pop.textContent(), kind === 'q' ? /DOM-first summary/ : kind === 'e' ? /Retained entry summary/ : /Panel summary/);
        const box = await pop.boundingBox(); assert(box.x >= 10 && box.y >= 10 && box.x+box.width <= 631 && box.y+box.height <= 691);
        assert.match(await chip.getAttribute('aria-describedby'), /wbref-summary/);
        await dismiss();
      }
      const named = page.locator(`${surface} .wbref[data-kind="topic"][data-wb-nav="p2"]`);
      assert.match(await named.textContent(), /Current plan · state/);
      await named.hover(); await pop.waitFor({state:'visible'}); assert.match(await pop.textContent(), /Panel summary/); await dismiss();
    }
    assert(!fetched.includes('item-42'), 'DOM preview performs zero requests');
    for (const id of ['p2','e8','topic-706c616e']) assert.equal(fetched.filter(x => x === id).length, 1, `fallback ${id} cached across chat and board`);
    // Board ticks invalidate future lookups without dismissing a connected chat
    // anchor. A frame boundary lets the MutationObserver deliver before checking.
    const stable = page.locator('.chat .wbref[data-kind="p"]').first();
    await stable.hover(); await pop.waitFor({state:'visible'});
    const before = fetched.filter(x => x === 'p2').length;
    await page.evaluate(async () => {
      document.getElementById('r-board').appendChild(document.createElement('span'));
      await new Promise(requestAnimationFrame);
      document.getElementById('r-board').dispatchEvent(new Event('scroll'));
    });
    assert.equal(await pop.isVisible(),true,'board ticks and unrelated scroll preserve chat preview');
    await dismiss();
    await stable.hover(); await pop.waitFor({state:'visible'});
    assert.equal(fetched.filter(x => x === 'p2').length,before+1,'tick invalidates the next lookup');
    await page.locator('.chat').dispatchEvent('scroll');
    await pop.waitFor({state:'hidden'});
    await dismiss();
    await stable.hover(); await pop.waitFor({state:'visible'});
    const anchorBox = await stable.boundingBox(), previewBox = await pop.boundingBox();
    const below = await pop.getAttribute('data-side') === 'bottom';
    await page.mouse.move(Math.max(anchorBox.x, previewBox.x)+2, below ? previewBox.y-4 : previewBox.y+previewBox.height+4);
    // Observe beyond the 240ms exit grace: the bridge must cancel dismissal.
    await page.waitForTimeout(300);
    assert.equal(await pop.isVisible(),true,'gap bridge keeps hover alive');
    await dismiss();
    await stable.hover(); await pop.waitFor({state:'visible'});
    await stable.evaluate(n => n.replaceWith(n.cloneNode(true)));
    await pop.waitFor({state:'hidden'});
    await dismiss();
    // Sandboxed panel bodies use the production document relay and host tooltip.
    await page.evaluate(() => window.postMessage({wbDoc:'ref-preview',docKey:'entry:e9',target:'e8',rect:{left:1,top:1,right:10,bottom:10}},'*'));
    await page.waitForTimeout(160); assert.equal(await pop.isVisible(),false,'page cannot impersonate a document frame');
    const frame = page.frameLocator('iframe');
    // Focus/Escape/pointer exit emit overlapping hides: the next hover must
    // cancel every pending close, including across distinct targets in one frame.
    for (const kind of ['q','p','topic','e']) {
      await frame.locator(`.wbref[data-kind="${kind}"]`).first().hover();
      await pop.waitFor({state:'visible'});
      const refBox = await frame.locator(`.wbref[data-kind="${kind}"]`).first().boundingBox();
      const previewBox = await pop.boundingBox();
      assert(previewBox.y+previewBox.height <= refBox.y || previewBox.y >= refBox.y+refBox.height,'frame preview never covers its reference');
      assert.match(await pop.textContent(),kind==='q'?/DOM-first summary/:kind==='e'?/Retained entry summary/:/Panel summary/);
      await frame.locator(`.wbref[data-kind="${kind}"]`).first().focus();
      await page.keyboard.press('Escape'); await pop.waitFor({state:'hidden'}); await page.mouse.move(620,10);
    }
    // Pointer exit alone dismisses a frame preview, without an Escape signal.
    await frame.locator('.wbref[data-kind="q"]').first().hover(); await pop.waitFor({state:'visible'});
    await page.mouse.move(620,10); await pop.waitFor({state:'hidden'});
    // The same singleton handles keyboard focus and cancels pending hover.
    const entry = page.locator('.chat .wbref[data-kind="e"]:not(.is-paired)');
    // Returning from the low iframe scrolls natively after focusin; keep the
    // pending keyboard preview through that scroll.
    await entry.focus(); await pop.waitFor({state:'visible'}); await dismiss();
    await entry.dispatchEvent('mouseover'); await entry.dispatchEvent('mouseout'); await page.waitForTimeout(300); assert.equal(await pop.isVisible(),false);
    for (const theme of ['dark','light']) {
      await page.evaluate(t => document.documentElement.setAttribute('data-theme',t),theme);
      const styles = await page.locator('.chat .wbref.is-paired[data-kind="topic"], .chat .wbref.is-inline').evaluateAll(nodes => nodes.map(n => {
        const s=getComputedStyle(n); const range=document.createRange(); range.selectNodeContents(n.querySelector('.wbref-lbl'));
        return {display:s.display, clone:s.boxDecorationBreak, decoration:s.textDecorationLine, offset:s.textUnderlineOffset,
          joiner:n.querySelector('.wbref-lbl').textContent.charCodeAt(0), lines:range.getClientRects().length, overflow:n.scrollWidth>n.clientWidth};
      }));
      assert.equal(styles.length,4);
      for (const style of styles) {
        assert.equal(style.display,'inline'); assert.equal(style.clone,'clone'); assert.equal(style.decoration,'underline');
        assert.equal(style.offset,'3px'); assert.equal(style.joiner,0x2060); assert(style.lines>1, 'long Korean/English labels wrap');
      }
      for (const kind of ['q','p','e']) {
        const pill = page.locator(`.chat .wbref[data-kind="${kind}"].is-paired:not(.is-inline)`);
        assert.equal(await pill.evaluate(n => getComputedStyle(n).display),'inline-flex');
        assert.equal(await pill.locator('.wbref-lbl').evaluate(n => n.textContent.charCodeAt(0)),0x34);
      }
    }
    await page.evaluate(() => document.getElementById('r-board').insertAdjacentHTML('beforeend','<article id="e8"><span class="entry-text">Fresh DOM entry</span></article>'));
    await entry.hover(); await pop.waitFor({state:'visible'}); assert.match(await pop.textContent(),/Fresh DOM entry/); await dismiss();
    const entryRequests = fetched.filter(x=>x==='e8').length;
    await page.evaluate(() => document.getElementById('e8').remove());
    await entry.hover(); await pop.waitFor({state:'visible'}); assert.equal(fetched.filter(x=>x==='e8').length,entryRequests+1); await dismiss();
    await page.route('**/board/ref?*', route => route.fulfill({json:{title:'<img src=x onerror=alert(1)>',summary:'<script>bad()</script>',status:'closed'}}));
    await page.evaluate(() => document.getElementById('r-board').setAttribute('data-th','new'));
    await entry.hover(); await pop.waitFor({state:'visible'}); assert.equal(await pop.locator('img,script').count(),0); await dismiss();
    assert.deepEqual(errors,[]);
    console.log('PASS: q/p/topic/e/named-panel hover in chat+board; DOM-first zero requests; cached memory fallback; iframe hover/focus/Escape/pointer exit; keyboard/Escape/cancellation; viewport clamp; dark/light inline wrapping+word joiner and short numeric paired pills; live invalidation without dismissal; unrelated/ancestor scroll; detached anchor; hover bridge; frame non-overlap; escaped summary');
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
