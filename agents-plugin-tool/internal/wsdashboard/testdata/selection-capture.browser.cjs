// Run by TestSelectionCaptureBrowser: real pointer drags inside a topic body
// frame; the attached source must equal the frame's own selection text.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const selectionSource = require('./asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-composer-selections.js');
const selectionMentionsSource = selectionSource.slice(selectionSource.indexOf('  function selectionMentions('), selectionSource.indexOf('  // hostMention'));


(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    const tab = await context.newPage(), sent = [];
    tab.on('pageerror',e=>console.error('PAGE ERROR',e.stack));
    tab.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/message')) sent.push(r.postDataJSON()); });
    await tab.goto(base + '/s/livesession');
    const el = tab.locator('iframe.sframe.on');
    await el.waitFor({ state: 'visible' });
    let page = await (await el.elementHandle()).contentFrame();
    await page.locator('iframe.doc-frame').first().waitFor();
    const frameHandle = await page.locator('iframe.doc-frame').first().elementHandle();
    const frame = await frameHandle.contentFrame();
    await frame.locator('.doc-body').waitFor();
    let pop = page.locator('.wbsel-chip');
    await page.evaluate(() => {
      window.diagramSelections = [];
      window.addEventListener('message', e => {
        if (e.data && e.data.wbDoc === 'sel') window.diagramSelections.push(e.data.text);
      });
    });
    await frame.evaluate(() => {
      const fixture = document.createElement('div');
      fixture.id = 'diagram-selection-fixture';
      fixture.innerHTML = '<p>First paragraph</p><p>Second<br>line</p><div class="wsv-cam-viewport"><svg><foreignObject><span>SVG LABEL</span></foreignObject></svg></div>';
      document.querySelector('.doc-body').appendChild(fixture);
      const range = document.createRange();
      range.setStart(fixture.querySelector('p').firstChild, 0);
      range.setEnd(fixture.querySelector('.wsv-cam-viewport span').firstChild, 9);
      getSelection().removeAllRanges();
      getSelection().addRange(range);
    });
    await page.waitForFunction(() => window.diagramSelections.includes('First paragraph\n\nSecond\nline'));
    const filteredHostText = await frame.evaluate(source => {
      const fixture = document.querySelector('#diagram-selection-fixture');
      const topic = document.createElement('section');
      topic.setAttribute('data-topic', 'test');
      // Run the production no-entry path against real DOM ranges and fragments.
      const mentions = new Function('doc', 'boardQ', 'inBoard', 'mentionOf', 'itemIdAt',
        source + '; return selectionMentions;')(document,
        selector => Array.from(fixture.querySelectorAll(selector)), node => fixture.contains(node),
        (topic, start, end, text) => ({ topic, text: text.trim() }), () => '');
      return mentions(getSelection().getRangeAt(0), topic, topic, 'ignored')[0].text;
    }, selectionMentionsSource);
    assert.equal(filteredHostText, ['First paragraph', '', 'Second', 'line'].join(String.fromCharCode(10)));
    const hiddenHostText = await frame.evaluate(source => {
      const fixture = document.querySelector('#diagram-selection-fixture');
      const hidden = document.createElement('div');
      hidden.innerHTML = '<span hidden>internal text</span><script type="application/json">embedded source</script><style>.selection-css-hidden { display: none } .selection-invisible { visibility: hidden }</style><template>template source</template><noscript>noscript source</noscript><p class="selection-css-hidden">CSS hidden paragraph</p><span class="selection-invisible">invisible text</span><span style="display:none">inline hidden</span>';
      fixture.insertBefore(hidden, fixture.querySelector('.wsv-cam-viewport'));
      const range = document.createRange();
      range.setStart(fixture.querySelector('p').firstChild, 0);
      range.setEnd(fixture.querySelector('.wsv-cam-viewport span').firstChild, 9);
      const topic = document.createElement('section');
      topic.setAttribute('data-topic', 'test');
      const mentions = new Function('doc', 'boardQ', 'inBoard', 'mentionOf', 'itemIdAt',
        source + '; return selectionMentions;')(document,
        selector => Array.from(fixture.querySelectorAll(selector)), node => fixture.contains(node),
        (topic, start, end, text) => ({ topic, text: text.trim() }), () => '');
      const crossing = mentions(range, topic, topic, 'ignored')[0].text;
      const first = fixture.querySelector('.wsv-cam-viewport');
      const middle = document.createElement('p');
      middle.textContent = 'Between diagrams';
      const second = first.cloneNode(true);
      fixture.append(middle, second);
      range.setStart(first.querySelector('span').firstChild, 2);
      range.setEnd(second.querySelector('span').firstChild, 4);
      const sandwich = mentions(range, topic, topic, 'ignored')[0].text;
      middle.remove();
      second.remove();
      return { crossing, sandwich };
    }, selectionMentionsSource);
    assert.equal(hiddenHostText.crossing, ['First paragraph', '', 'Second', 'line'].join(String.fromCharCode(10)), 'crossing mention contains only visible prose and retains paragraph/br boundaries');
    assert.equal(hiddenHostText.sandwich, 'Between diagrams', 'selection between two diagrams retains only the intervening prose');
    // Exercise the actual iframe selectionchange -> wbDoc message path too.
    await page.evaluate(() => { window.diagramSelections = []; });
    await frame.evaluate(() => {
      const fixture = document.querySelector('#diagram-selection-fixture');
      const tail = document.createElement('p');
      tail.textContent = 'After diagram';
      fixture.appendChild(tail);
      const range = document.createRange();
      range.setStart(fixture.querySelector('p').firstChild, 0);
      range.setEnd(tail.firstChild, tail.textContent.length);
      getSelection().removeAllRanges();
      getSelection().addRange(range);
    });
    const visibleCrossing = ['First paragraph', '', 'Second', 'line', '', 'After diagram'].join(String.fromCharCode(10));
    await page.waitForFunction(() => window.diagramSelections.length > 0);
    assert.equal(await page.evaluate(() => window.diagramSelections.at(-1)), visibleCrossing,
      'actual frame selection report excludes hidden/source/CSS-hidden text across a diagram');
    for (const open of [false, true]) {
      await page.evaluate(() => { window.diagramSelections = []; });
      const disclosureHostText = await frame.evaluate(({ source, open }) => {
        const fixture = document.querySelector('#diagram-selection-fixture');
        let details = fixture.querySelector('details');
        if (!details) {
          details = document.createElement('details');
          details.innerHTML = '<summary>More</summary><p>HIDDEN BODY</p>';
          fixture.insertBefore(details, fixture.querySelector('.wsv-cam-viewport'));
        }
        details.open = open;
        const tail = fixture.lastChild;
        const range = document.createRange();
        range.setStart(fixture.querySelector('p').firstChild, 0);
        range.setEnd(tail.firstChild, tail.textContent.length);
        getSelection().removeAllRanges();
        getSelection().addRange(range);
        const topic = document.createElement('section');
        topic.setAttribute('data-topic', 'test');
        const mentions = new Function('doc', 'boardQ', 'inBoard', 'mentionOf', 'itemIdAt',
          source + '; return selectionMentions;')(document,
          selector => Array.from(fixture.querySelectorAll(selector)), node => fixture.contains(node),
          (topic, start, end, text) => ({ topic, text: text.trim() }), () => '');
        return mentions(range, topic, topic, 'ignored')[0].text;
      }, { source: selectionMentionsSource, open });
      const lines = ['First paragraph', '', 'Second', 'line', '', 'More', ''];
      if (open) lines.push('HIDDEN BODY', '');
      lines.push('After diagram');
      const expected = lines.join(String.fromCharCode(10));
      assert.equal(disclosureHostText, expected, 'host respects disclosure open=' + open);
      await page.waitForFunction(() => window.diagramSelections.length > 0);
      assert.equal(await page.evaluate(() => window.diagramSelections.at(-1)), expected,
        'actual frame report respects disclosure open=' + open);
    }
    await frame.evaluate(() => {
      const range = document.createRange();
      range.selectNodeContents(document.querySelector('#diagram-selection-fixture .wsv-cam-viewport span'));
      getSelection().removeAllRanges();
      getSelection().addRange(range);
    });
    await page.waitForFunction(() => window.diagramSelections.at(-1) === '');
    await pop.waitFor({ state: 'hidden' });
    await frame.evaluate(() => {
      getSelection().removeAllRanges();
      document.querySelector('#diagram-selection-fixture').remove();
    });
    const cases = [
      ['mid paragraph plain', 'Second paragraph: alpha beta', 'p:nth-of-type(2)'],
      ['across inline markup', 'bold words** and', 'p:nth-of-type(1)'],
    ];
    // Drag from the middle of one word range to another using real coordinates.
    async function drag(startText, endText) {
      const pts = await frame.evaluate(([a, b]) => {
        const w = document.createTreeWalker(document.querySelector('.doc-body'), 4); let n, s, e;
        while ((n = w.nextNode())) {
          let i = n.nodeValue.indexOf(a); if (i >= 0 && !s) { const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + 1); s = r.getBoundingClientRect(); s = { x: s.left + 0.5, y: s.top + s.height / 2 }; }
          let j = n.nodeValue.indexOf(b); if (j >= 0 && !e) { const r = document.createRange(); r.setStart(n, j + b.length - 1); r.setEnd(n, j + b.length); e = r.getBoundingClientRect(); e = { x: e.right - 0.5, y: e.top + e.height / 2 }; }
        }
        return { s, e };
      }, [startText, endText]);
      const off = await frameHandle.boundingBox();
      await tab.mouse.move(off.x + pts.s.x, off.y + pts.s.y);
      await tab.mouse.down();
      await tab.mouse.move(off.x + pts.e.x, off.y + pts.e.y, { steps: 8 });
      await tab.mouse.up();
    }
    // Attached selections become inline tokens beside the user's prose.
    const composerEditor = page.locator('#composer .wsc-editor, .composer .wsc-editor').first();
    await composerEditor.fill('prior text');
    const composerText = () => page.evaluate(() => document.querySelector('#ctext').value);
    assert.equal(await composerText(), 'prior text');
    const results = [];
    let n = 0;
    for (const [a, b] of [['alpha', 'delta.'], ['bold', 'inline code'], ['First paragraph', 'here.'], ['alpha', 'list two']]) {
      await drag(a, b);
      await pop.waitFor({ state: 'visible' });
      // The frame reports each selection change asynchronously; let the final
      // report land before the memo input takes focus and locks the capture.
      await page.waitForTimeout(400);
      const want = (await frame.evaluate(() => getSelection().toString())).trim();
      await page.locator('[data-wbsel-memo]').click();
      const note = page.locator('.bpc-flow .wsc-editor, .bpc-flow textarea:not(.wsc-backing)').first();
      const memo = 'memo ' + (++n);
      await note.fill(memo);
      await note.press('Control+Enter');
      await page.waitForTimeout(150);
      assert((await composerText()).startsWith('prior text '));
      const capsules = page.locator('#ctext + .wsc-editor .wsc-mention');
      assert.equal(await capsules.count(), n, 'each push is an inline capsule');
      assert.equal(await capsules.nth(n - 1).evaluate(el => JSON.parse(el.getAttribute('data-wsc-payload')).selection.comment), memo);
      assert.equal(await page.locator('#cchips').evaluate(el => el.children.length), 0);
      results.push({ a, b, want, memo });
    }
    await page.locator('#csend').click();
    await page.waitForTimeout(500);
    assert.equal(sent.length, 1, 'one send');
    const un = t => t.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&amp;/g, '&');
    const groups = [...sent[0].text.matchAll(/<wb:selection>\n([\s\S]*?)<\/wb:selection>/g)].map(m => m[1]);
    assert.equal(groups.length, results.length, 'one selection element per push');
    groups.forEach((g, i) => {
      const mentions = [...g.matchAll(/<wb:mention[^>]*>([\s\S]*?)<\/wb:mention>/g)].map(m => un(m[1]));
      const comments = [...g.matchAll(/<wb:comment>([\s\S]*?)<\/wb:comment>/g)].map(m => un(m[1]));
      assert.deepEqual(mentions, [results[i].want], 'block ' + i + ' is exactly the selected text');
      assert.deepEqual(comments, [results[i].memo], 'comment ' + i + ' is that push\'s own memo');
    });
    assert.equal(sent[0].text.replace(/<wb:selection>[\s\S]*?<\/wb:selection>\s*/g, '').trim(), 'prior text', 'only the typed text remains outside the selection elements');
    assert.deepEqual(sent[0].mentions || [], [], 'no loose legacy mentions beside the groups');
    // Exercise production selection capture in each fullscreen stacking context.
    // The host fixture supplies the same trusted wrappers as the board renderer.
    for (const kind of ['panel', 'topic', 'pinned']) {
      for (const source of ['native', 'frame']) {
        await tab.reload();
        await tab.locator('iframe.sframe.on').waitFor({state:'visible'});
        page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
        pop = page.locator('.wbsel-chip');
        await page.locator('iframe.doc-frame').first().waitFor();

        await page.evaluate(({kind, source}) => {
          const board = document.querySelector('section.topic[data-topic]').parentElement;
          const box = document.createElement(kind === 'panel' ? 'div' : kind === 'topic' ? 'section' : 'article');
          box.id = 'fullscreen-selection-fixture';
          box.dataset.topic = 'fullscreen-selection';
          box.dataset.entry = 'e91';
          box.setAttribute('data-max', '');
          document.documentElement.setAttribute('data-board-max', '');
          if (kind === 'panel') { box.className = 'entry-panel'; box.setAttribute('data-open', ''); }
          if (kind === 'topic') box.className = 'topic';
          if (kind === 'pinned') { box.className = 'bcard'; box.dataset.kind = 'panel'; }
          box.innerHTML = kind === 'pinned' ? '<div class="bc-in"><div class="bc-body"></div></div>' : '<div class="fixture-body"></div>';
          if (kind === 'panel') {
            const topic = document.createElement('section');
            topic.className = 'topic'; topic.dataset.topic = 'fullscreen-selection';
            topic.id = 'fullscreen-fixture-topic';
            topic.setAttribute('data-has-panel-max', '');
            topic.appendChild(box); board.appendChild(topic);
          } else board.appendChild(box);
          const body = box.querySelector('.bc-body, .fixture-body');
          body.style.padding = '80px 24px';
          if (source === 'native') body.innerHTML = '<p id="fullscreen-selection-text">Fullscreen selection source text for quote and memo.</p>';
          else {
            const original = document.querySelector('iframe.doc-frame');
            const clone = document.createElement('div');
            for (const attr of original.attributes) {
              if (attr.name !== 'srcdoc' && attr.name !== 'sandbox') clone.setAttribute(attr.name, attr.value);
            }
            clone.setAttribute('data-sandbox', original.getAttribute('sandbox'));
            clone.removeAttribute('id');
            clone.dataset.topic = 'fullscreen-selection';
            clone.dataset.entry = 'e91';
            body.appendChild(clone);
            document.dispatchEvent(new CustomEvent('wbhistoryload', {detail:{root:box}}));
          }
        }, {kind, source});
        console.log('fullscreen case', kind, source);
        const box = page.locator('#fullscreen-selection-fixture');
        let selectionFrame = page, text = box.locator('#fullscreen-selection-text');
        if (source === 'frame') {
          selectionFrame = await (await box.locator('iframe').elementHandle()).contentFrame();
          text = selectionFrame.locator('.doc-body p').first();
        }
        await text.waitFor({state:'visible'});
        await selectionFrame.waitForFunction(() => document.readyState === 'complete');
        async function hit(locator) {
          assert(await locator.evaluate(el => {
            const r = el.getBoundingClientRect();
            return r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight &&
              el.contains(document.elementFromPoint(r.x + r.width/2, r.y + r.height/2));
          }), kind + '/' + source + ': pointer target is visible and clamped');
          await locator.click();
        }
        for (const action of ['quote', 'memo']) {
          const before = await page.locator('#ctext + .wsc-editor .wsc-mention').count();
          // Bound the drag within one text node; paragraph triple-click may
          // extend its focus into the following topic outside the fixture.
          await text.click();
          const points = await text.evaluate(el => {
            const n = document.createTreeWalker(el, NodeFilter.SHOW_TEXT).nextNode();
            const r = document.createRange(), box = el.getBoundingClientRect();
            r.setStart(n, 0); r.setEnd(n, 1);
            const a = r.getBoundingClientRect();
            r.setStart(n, Math.min(15, n.length - 1)); r.setEnd(n, Math.min(16, n.length));
            const b = r.getBoundingClientRect();
            return {x1:a.left-box.left+.2, y1:a.top-box.top+a.height/2,
              x2:b.right-box.left-.2, y2:b.top-box.top+b.height/2};
          });
          const rect = await text.boundingBox();
          await tab.mouse.move(rect.x+points.x1, rect.y+points.y1);
          await tab.mouse.down();
          await tab.mouse.move(rect.x+points.x2, rect.y+points.y2, {steps:8});
          await tab.mouse.up();
          await pop.waitFor({state:'visible'});
          await hit(page.locator('[data-wbsel-' + action + ']'));
          if (action === 'memo') {
            const popup = page.locator('.bpc-pop');
            await popup.waitFor({state:'visible'});
            const editor = popup.locator('.wsc-editor').first();
            await hit(editor);
            await editor.fill('fullscreen memo');
            await hit(popup.locator('.bpc-apply'));
            await popup.waitFor({state:'hidden'});
          }
          await page.waitForFunction(n => document.querySelectorAll('#ctext + .wsc-editor .wsc-mention').length === n + 1, before);
          const bundle = await page.locator('#ctext + .wsc-editor .wsc-mention').last().evaluate(el => JSON.parse(el.dataset.wscPayload).selection);
          assert.equal(bundle.mentions[0].topic, 'fullscreen-selection');
          assert.equal(bundle.mentions[0].entry, 'e91');
          assert(bundle.mentions[0].text.length > 0);
          assert.equal(bundle.comment || '', action === 'memo' ? 'fullscreen memo' : '');
          assert.equal(await box.getAttribute('data-max'), '', 'attaching preserves fullscreen');
        }
        await box.evaluate(el => { const parent = el.parentElement; el.remove(); if (parent.id === 'fullscreen-fixture-topic') parent.remove(); });
      }
    }

  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
