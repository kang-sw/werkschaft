// TestArticleMathAndStickyHostsBrowser: no renderer replacement or relay injection.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, artifacts] = process.argv.slice(2);
assert.equal(new URL(base).hostname, '127.0.0.1');
assert.notEqual(new URL(base).port, '29417');

async function contentFrame(locator) {
  await locator.waitFor();
  const frame = await (await locator.elementHandle()).contentFrame();
  assert(frame, 'sandbox document mounted');
  await frame.locator('.wsv-art-root').waitFor();
  await frame.locator('.wsv-depth-sticky').waitFor();
  await locator.evaluate(n => new Promise(resolve => {
    if (parseFloat(n.style.height) > 500) return resolve();
    const observer = new MutationObserver(() => {
      if (parseFloat(n.style.height) > 500) { clearTimeout(deadline); observer.disconnect(); resolve(); }
    });
    const deadline = setTimeout(() => { observer.disconnect(); resolve(); }, 15000);
    observer.observe(n, { attributes: true, attributeFilter: ['style'] });
  }));
  assert(await locator.evaluate(n => parseFloat(n.style.height) > 500), 'host sizes the production article frame');
  return frame;
}

// Scroll the actual host, then observe the sandbox's production viewport relay.
// Geometry is in frame-local coordinates; no forged postMessage sets the bar.
async function stickyInHost(frame, locator, scroller, name) {
  const natural = await frame.locator('.wsv-depth-sticky').evaluate(n => {
    const transform = getComputedStyle(n).transform;
    const dy = transform === 'none' ? 0 : new DOMMatrixReadOnly(transform).m42;
    return n.getBoundingClientRect().top - dy;
  });
  for (const [phase, offset] of [['middle', natural + 120], ['article-end', null]]) {
    const target = offset === null
      ? await frame.locator('.wsv-art-root').evaluate(n => n.getBoundingClientRect().bottom - 10)
      : offset;
    const frameTop = await locator.evaluate(n => n.getBoundingClientRect().top);
    await scroller.evaluate((n, target) => {
      n.scrollTop += target.frameTop + target.top - n.getBoundingClientRect().top - n.clientTop;
    }, { frameTop, top: target });
    const clipTop = await scroller.evaluate(n => n.getBoundingClientRect().top + n.clientTop);
    const frameRect = await locator.evaluate(n => ({ y: n.getBoundingClientRect().top }));
    const visibleTop = Math.max(0, Math.round(clipTop - frameRect.y));
    assert(visibleTop > natural + 50, name + ' host scrolled past article bar');
    await frame.waitForFunction(({ visibleTop, natural }) => {
      const bar = document.querySelector('.wsv-depth-sticky');
      const article = document.querySelector('.wsv-art-root');
      const b = bar.getBoundingClientRect(), a = article.getBoundingClientRect();
      const expected = Math.max(natural, Math.min(visibleTop, a.bottom - b.height));
      return Math.abs(b.top - expected) <= 2 && bar.style.transform !== '';
    }, { visibleTop, natural }).catch(async error => {
      console.error('STICKY FAILURE',name,phase,JSON.stringify({visibleTop,natural,
        host:await scroller.evaluate(n=>({top:n.getBoundingClientRect().top,scroll:n.scrollTop,height:n.clientHeight,total:n.scrollHeight})),
        frame:await locator.evaluate(n=>({top:n.getBoundingClientRect().top,height:n.clientHeight,parked:n.wbParked,vp:n.wbLastVpTop})),
        inner:await frame.evaluate(()=>({top:document.querySelector('.wsv-depth-sticky').getBoundingClientRect().top,bottom:document.querySelector('.wsv-art-root').getBoundingClientRect().bottom,vp:window.__wbViewportTop}))}));
      throw error;
    });
    const geometry = await frame.evaluate(() => {
      const bar = document.querySelector('.wsv-depth-sticky').getBoundingClientRect();
      const article = document.querySelector('.wsv-art-root').getBoundingClientRect();
      return { barTop: bar.top, barBottom: bar.bottom, articleBottom: article.bottom };
    });
    assert(geometry.barBottom <= geometry.articleBottom + 2, name + ' bar is clamped to article');
    if (phase === 'article-end') assert(Math.abs(geometry.barBottom - geometry.articleBottom) <= 2, name + ' host reached article-end clamp');
    if (phase === 'middle') await locator.page().screenshot({ path: path.join(artifacts, name.replace(/[^a-z0-9]+/gi, '-') + '-sticky-middle.png') });
    console.log('PASS sticky', name, phase, JSON.stringify({ visibleTop, ...geometry }));
  }
}

async function plainMath(page, selector) {
  const bubble = page.locator(selector).filter({ hasText: 'Plain math acceptance' });
  await bubble.locator('math').first().waitFor({ state: 'attached' });
  assert.equal(await bubble.locator('.ws-math math').count(), 3, 'inline, display and untrusted TeX hydrate');
  assert.equal(await bubble.locator('.ws-math-block math').count(), 1, 'display equation stays block math');
  assert((await bubble.innerText()).includes('$5 and $10'), 'currency is literal');
  assert.equal(await page.locator('a[href^="javascript:"]').count(), 0, 'trust:false creates no executable link');
  assert.equal(await page.evaluate(() => window.ATTACK), undefined, 'raw script cannot execute');
  const sizes = await bubble.evaluate(n => ({
    headings: [1, 2, 3, 4, 5, 6].map(i => parseFloat(getComputedStyle(n.querySelector('h' + i)).fontSize)),
    wordBreak: getComputedStyle(n).wordBreak,
    paragraphBreak: getComputedStyle(n.querySelector('p')).wordBreak,
  }));
  for (let i = 1; i < 6; i++) assert(sizes.headings[i - 1] > sizes.headings[i], JSON.stringify(sizes));
  assert.equal(sizes.wordBreak, 'keep-all');
  assert.equal(sizes.paragraphBreak, 'keep-all');
  // Computed max-width resolves ch to px; inspect the loaded production rules
  // too, so a Latin-width regression cannot hide behind unit conversion.
  const badMeasure = await page.evaluate(() => {
    const bad = [];
    const visit = rules => {
      for (const rule of rules) {
        if (rule.cssRules) visit(rule.cssRules);
        if (rule.selectorText && !/\b(?:th|td)\b/.test(rule.selectorText) && /\.md(?:\W|$)/.test(rule.selectorText) && /\b[\d.]+ch\b/.test(rule.style?.maxWidth || ''))
          bad.push(rule.cssText);
      }
    };
    for (const sheet of document.styleSheets) { try { visit(sheet.cssRules); } catch (_) {} }
    return bad;
  });
  assert.deepEqual(badMeasure, [], 'no ch measure in Markdown rules');
  console.log('PASS plain Markdown MathML, currency, XSS, descending headings and CJK', JSON.stringify(sizes));
}

async function compactCSS(page) {
  // Isolated markup probes in the real served page use its unmodified styles.
  // These cover compact contexts without requiring a separate tracker store.
  const styles = await page.evaluate(() => {
    const probe = document.createElement('div');
    probe.style.cssText = 'position:fixed;left:-2000px;width:320px';
    probe.innerHTML = '<div class="wbupdate-panel-body md"></div><div class="tk"><div class="timeline"><div class="cmt"><div class="ctext md"></div></div></div></div><div class="opt"><div class="md"></div></div>';
    for (const n of probe.querySelectorAll('.md')) n.innerHTML = '<p>Before</p>' + [1,2,3,4,5,6].map(i => '<h' + i + '>Compact heading</h' + i + '>').join('') + '<p>After</p>';
    document.body.append(probe);
    const result = [...probe.querySelectorAll('.md')].map(n => ({
      context: n.className, body: parseFloat(getComputedStyle(n).fontSize),
      headings: [...n.querySelectorAll('h1,h2,h3,h4,h5,h6')].map(h => {
        const cs = getComputedStyle(h);
        return { size: parseFloat(cs.fontSize), top: parseFloat(cs.marginTop), bottom: parseFloat(cs.marginBottom) };
      }),
    }));
    probe.remove();
    return result;
  });
  for (const context of styles) for (const h of context.headings) {
    assert.equal(h.size, context.body, 'compact heading matches body: ' + JSON.stringify(context));
    assert(h.top <= 4 && h.bottom <= 4, 'compact heading margins stay tight: ' + JSON.stringify(context));
  }
  console.log('PASS compact production CSS', JSON.stringify(styles));
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: 'dark', reducedMotion: 'reduce' });
    context.setDefaultTimeout(15000);
    const errors = [], external = [], requests = [];
    context.on('page', page => page.on('pageerror', error => { errors.push(error.message); console.error('PAGE ERROR', error.message); }));
    await context.addInitScript(() => {
      if (self !== top || !navigator.serviceWorker) return;
      Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw new Error('No service workers in browser fixture'); };
    });
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (/wb-katex-[a-f0-9]{12}\.js/.test(url.pathname)) requests.push(url.href);
      if (url.origin !== new URL(base).origin) { external.push(url.href); return route.abort(); }
      return route.continue();
    });

    // A fresh context and a rendered math-free reply establish the lazy-load
    // boundary before any article or math page can put KaTeX in the cache.
    await context.route('**/__article-math-empty', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><body style="margin:0"><iframe id="session" src="/s/chatempty?frame=1" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe></body>' }));
    const empty = await context.newPage();
    await empty.goto(base + '/__article-math-empty');
    const emptySession = await (await empty.locator('#session').elementHandle()).contentFrame();
    await emptySession.locator('#convo').waitFor({ state: 'attached' });
    await empty.evaluate(() => document.querySelector('#session').contentWindow.postMessage({wsShell:'shown',shown:true},location.origin));
    await emptySession.locator('#convo').waitFor({ state: 'attached' });
    if (!(await emptySession.locator('#convo').isVisible())) await emptySession.locator('[data-tab="chat"]').first().click();
    await emptySession.locator('.msg .bub.md').filter({ hasText: 'Plain reply without math or views' }).waitFor();
    await emptySession.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(requests.length, 0, 'math-free chatempty makes zero wb-katex network requests');
    console.log('PASS math-free production page: zero KaTeX requests');
    await empty.close();

    const host = await context.newPage();
    await host.goto(base + '/s/articlehosts');
    const session = await (await host.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await session.locator('#bcol').waitFor({ state: 'attached' });
    if (!(await session.locator('#bcol').isVisible())) await session.locator('[data-tab="board"]').first().click();
    await session.locator('#bcol').waitFor();
    const topic = session.locator('section.topic[data-topic="orbital"]');
    await topic.evaluate(n => {
      if (window.WsBoardAnchor) window.WsBoardAnchor.select(n, { smooth: false });
      for (const details of n.querySelectorAll('details.entry-panel')) details.open = true;
    });
    // Warm the real footer frame first so its initial height publication does
    // not move the board's reading anchor during the clamp measurement.
    await topic.locator('#p2 > .entry-body > .doc-frame').first().scrollIntoViewIfNeeded();
    await session.waitForFunction(()=>{
      const f=document.querySelector('#p2 > .entry-body > iframe.doc-frame');
      return f && parseFloat(f.style.height)>1500;
    });
    // The board virtualizes offscreen frames; bring the source placeholder
    // into view before waiting for its production iframe replacement.
    await topic.locator('#p1 > .entry-body > .doc-frame').first().scrollIntoViewIfNeeded();
    const boardFrame = topic.locator('#p1 > .entry-body > iframe.doc-frame:not(.doc-frame-next)');
    await boardFrame.waitFor();
    const boardArticle = await contentFrame(boardFrame);
    await boardArticle.locator('.wsv-deep-rail math').first().waitFor({ state: 'attached' });
    await stickyInHost(boardArticle, boardFrame, session.locator('#bcol'), 'board panel');
    await host.screenshot({ path: path.join(artifacts, 'board-sticky.png') });

    await topic.locator('#p1 > summary > .d-max').click();
    await boardArticle.waitForFunction(() => document.documentElement.hasAttribute('data-wb-max'));
    await boardArticle.locator('.doc-body').evaluate(n => { n.scrollTop = 240; });
    await boardArticle.waitForFunction(() => {
      const body = document.querySelector('.doc-body'), bar = document.querySelector('.wsv-depth-sticky');
      return body.scrollTop >= 200 && bar.style.transform === '' &&
        Math.abs(bar.getBoundingClientRect().top - body.getBoundingClientRect().top) <= 2;
    });
    assert.equal(await boardArticle.locator('.wsv-depth-sticky').evaluate(n => getComputedStyle(n).position), 'sticky');
    console.log('PASS maximized panel native sticky, doc-body scroll and empty transform');
    await host.screenshot({ path: path.join(artifacts, 'board-native-sticky.png') });
    await host.keyboard.press('Escape');

    if (!(await session.locator('#convo').isVisible())) await session.locator('[data-tab="chat"]').first().click();
    await plainMath(session, '.msg .bub.md');
    await compactCSS(session);
    const chatFrame = session.locator('#r-entries iframe.doc-frame').first();
    await chatFrame.scrollIntoViewIfNeeded();
    const chatArticle = await contentFrame(chatFrame);
    await stickyInHost(chatArticle, chatFrame, session.locator('#convo'), 'chat reply');
    await host.screenshot({ path: path.join(artifacts, 'chat-sticky.png') });
    assert(requests.length > 0, 'math pages request the content-hashed local KaTeX bundle');

    await host.evaluate(() => localStorage.setItem('ws.companion.messenger.size', JSON.stringify({ width: 320, height: 680 })));
    await host.reload();
    await host.locator('#companion-narrow-entry').click();
    await host.locator('#companion-messenger:not(.is-closed)').waitFor();
    const popup = await host.locator('#companion-messenger').boundingBox();
    assert(Math.abs(popup.width - 320) <= 1, 'real Messenger width is 320px: ' + JSON.stringify(popup));
    const thread = host.locator('.ws-cm-thread');
    await thread.waitFor();
    const companionFrame = thread.locator('iframe.ws-cm-doc').first();
    const companionArticle = await contentFrame(companionFrame);
    assert(!(await companionFrame.getAttribute('sandbox')).includes('allow-same-origin'), 'bubble frame keeps opaque origin');
    const chip = companionArticle.locator('.wsv-term-chip').first();
    await chip.click();
    await companionArticle.locator('.wsv-term-inline-card').waitFor();
    await companionArticle.locator('.wsv-term-inline-card math').waitFor({ state: 'attached' });
    assert.equal(await companionArticle.locator('.wsv-term-popover:not([hidden])').count(), 0, 'narrow term uses inline card');
    await companionArticle.locator('.wsv-term-inline-card [data-term-close]').click();
    await stickyInHost(companionArticle, companionFrame, thread, '320px Companion bubble');
    const plain = thread.locator('.ws-cm-bubble').filter({ hasText: 'Companion plain math' });
    await plain.locator('math').first().waitFor({ state: 'attached' });
    assert.equal(await plain.locator('math').count(), 2, 'plain Companion inline and display math hydrate');
    assert.equal(await plain.locator('.ws-math-block math').count(), 1);
    assert((await plain.innerText()).includes('$5 and $10'), 'Companion currency remains literal');
    await host.screenshot({ path: path.join(artifacts, 'companion-320-sticky.png') });
    assert.deepEqual(external, [], 'all article/math assets stay offline on the daemon origin');
    assert.deepEqual(errors, [], 'production hosts have no browser errors');
    console.log('PASS real 320px Companion article, inline term, plain MathML and currency');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
