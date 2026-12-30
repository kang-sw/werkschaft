'use strict';
// Actual production controls, HTTP requests and topics=1 websocket updates.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [origin, output] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless: true, args: ['--disable-background-networking', '--no-proxy-server']});
  const report = {cases: [], errors: []};
  let page;
  try {
    for (const mode of ['visible', 'pinned', 'sole', 'failure']) {
      const context = await browser.newContext({viewport: {width: 1800, height: 1100}, locale: 'en-US', reducedMotion: 'reduce'});
      await context.route('**/*', route => route.request().url().startsWith(origin + '/') ? route.continue() : route.abort());
      await context.addInitScript(() => {
        window.__closeEvents = [];
        document.addEventListener('wb-topic-close-admission', e => window.__closeEvents.push(e.detail));
      });
      page = await context.newPage();
      page.on('pageerror', e => report.errors.push(e.stack || e.message));
      const reset = await page.request.post(origin + '/reset?' + (mode === 'sole' ? 'sole=1' : mode === 'failure' ? 'fail=1' : ''));
      assert.equal(reset.ok(), true);
      let socketURL;
      page.on('websocket', socket => {socketURL = socket.url();});
      await page.goto(origin + '/s/closeadmission', {waitUntil: 'domcontentloaded'});
      await page.waitForFunction(() => window.wbPill && document.querySelector('[data-region="board"][data-h]') && document.querySelector('section.topic[data-topic="T01"]'));
      assert.match(socketURL, /[?&]topics=1(?:&|$)/);
      if (!(await page.locator('#bcol').isVisible())) await page.locator('#conv-right-group [data-cv-right="board"]').click();
      const topic = page.locator('section.topic[data-topic="T01"]');
      await topic.scrollIntoViewIfNeeded();
      if (mode === 'pinned') {
        await topic.locator('.tophead').hover();
        await page.waitForFunction(() => {
          const b = document.querySelector('section.topic[data-topic="T01"] .tpin');
          return b.getBoundingClientRect().width >= 24 && getComputedStyle(b).pointerEvents === 'auto';
        });
        await topic.locator('.tpin').click();
        await page.waitForFunction(() => window.WsCards.isDocked(document.querySelector('section.topic[data-topic="T01"]')));
      }
      const panel = topic.locator('div.entry-panel');
      if (await panel.getAttribute('data-open') === null) await panel.locator('.entry-panel-head').click();
      await topic.locator('iframe.doc-frame').first().waitFor({state: 'visible'});
      assert.equal(await topic.evaluate(n => {const r = n.getBoundingClientRect(); return r.top < innerHeight && r.bottom > 0;}), true, 'reader is exposed');
      assert.equal(await topic.evaluate(n => n.classList.contains('closed')), false);
      let releaseReceipt;
      if (mode === 'visible') {
        // Hold the successful POST response until the real stream has
        // applied the close, including the new panel inside the old section.
        await panel.evaluate(p => { window.__beforeClose = { section: p.closest('.topic'), panel: p }; });
        let release;
        const gate = new Promise(resolve => { release = resolve; });
        await page.route('**/board/close', async route => {
          const result = await route.fetch();
          await gate;
          await route.fulfill({ response: result });
        });
        releaseReceipt = release;
      }
      const before = await page.locator('section.topic:not(.closed)').count();
      const response = page.waitForResponse(r => r.url().endsWith('/board/close') && r.request().method() === 'POST');
      response.catch(() => {});
      // Desktop hover exposes actions and hides the chevron before targeting X.
      await topic.locator('.tophead').hover();
      await page.waitForFunction(() => {
        const b = document.querySelector('section.topic[data-topic="T01"] .wb-topic-close');
        return b.getBoundingClientRect().width >= 24 && getComputedStyle(b).pointerEvents === 'auto';
      });
      await topic.locator('button.wb-topic-close').click();
      console.log(mode + ': X clicked');
      await page.locator('.wb-topic-close-confirm').click();
      console.log(mode + ': confirm clicked');
      if (releaseReceipt) {
        try {
          await page.waitForFunction(() => document.querySelector('section.topic[data-topic="T01"].closed'));
          assert.deepEqual(await page.evaluate(() => window.__closeEvents.map(e => e.phase)), ['start']);
          assert.equal(await panel.evaluate(p => p.closest('.topic') === window.__beforeClose.section &&
            p !== window.__beforeClose.panel && window.wbPanel.isOpen(p)), true, 'pending close keeps the replacement panel open');
        } finally { releaseReceipt(); }
      }
      const receipt = await response;
      console.log(mode + ': close response ' + receipt.status());
      assert.deepEqual(receipt.request().postDataJSON(), {topic: 'T01', incarnation: 'close-generation'});
      if (mode === 'failure') {
        assert.equal(receipt.status(), 500);
        await page.locator('.wb-topic-close-error').waitFor({state: 'visible'});
        assert.equal(await topic.locator('button.wb-topic-close').isEnabled(), true);
        assert.equal(await topic.evaluate(n => n.classList.contains('closed')), false);
        assert.deepEqual(await page.evaluate(() => window.__closeEvents.map(e => e.phase)), ['start', 'cancel']);
        await page.locator('.wb-topic-close-cancel').click();
        // After cancellation an agent close updates state but leaves the exposed panel open.
        const update = await page.request.post(origin + '/update?topic=T01&close=1');
        assert.equal(update.ok(), true);
        const data = await update.json();
        assert.equal(data.event, 'board-topics');
        await page.waitForFunction(hash => document.querySelector('[data-region="board"]').getAttribute('data-h') === hash, data.hash);
        await page.waitForFunction(() => document.querySelector('section.topic[data-topic="T01"].closed'));
        assert.equal(await panel.evaluate(p => window.wbPanel.isOpen(p)), true, 'agent close preserves the exposed panel');
        assert.equal(await topic.locator('iframe.doc-frame').first().isVisible(), true);
      } else {
        assert.equal(receipt.status(), 200);
        assert.equal((await receipt.json()).event, 'board-topics');
        await page.waitForFunction(() => document.querySelector('section.topic[data-topic="T01"]')?.classList.contains('closed'));
        assert.equal(await topic.locator('button.wb-topic-close').count(), 0, 'closed topic loses X');
        assert.equal(await page.locator('section.topic:not(.closed)').count(), before - 1, 'open topic list updates');
        await page.waitForFunction(() => window.__closeEvents.some(e => e.phase === 'confirmed'));
        if (mode === 'visible') assert.equal(await topic.evaluate(n => n === window.__beforeClose.section), true);
        assert.equal(await panel.evaluate(p => window.wbPanel.isOpen(p)), false, 'confirmed user close folds the panel immediately');
        assert.deepEqual(await page.evaluate(() => window.__closeEvents.map(e => e.phase)), ['start', 'confirmed']);
      }
      assert.deepEqual(await page.evaluate(() => WsBoardState().pending), [], 'the close is applied without a pending action');
      assert.equal(await page.evaluate(() => window.__closeEvents.every(e => e.rid === 'closeadmission' && e.incarnation === 'close-generation' && e.topic === 'T01')), true);
      report.cases.push({mode, status: 'PASS'});
      console.log('PASS ' + mode);
      await context.close();
    }
    assert.deepEqual(report.errors, [], 'no browser errors');
  } catch (e) {
    report.failure = {message: e.message, stack: e.stack};
    if (page && !page.isClosed()) {
      await page.screenshot({path: path.join(output, 'failure.png')});
      fs.writeFileSync(path.join(output, 'failure.html'), await page.content());
    }
    throw e;
  } finally {
    fs.writeFileSync(path.join(output, 'browser-report.json'), JSON.stringify(report, null, 2));
    await browser.close();
  }
})().catch(e => {console.error(e.stack || e); process.exitCode = 1;});
