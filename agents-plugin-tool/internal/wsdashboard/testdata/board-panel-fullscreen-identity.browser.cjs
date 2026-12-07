// Real history exits and pinned-card body replacement, on both viewer owners.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;
const modal = '.wsv-fullscreen-frame:not([data-wsv-staged])';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    const original = await (await context.request.get(updates)).json();
    const builder = await context.newPage();
    const initial = await builder.evaluate(html => {
      const t = document.createElement('template'); t.innerHTML = html;
      t.content.querySelectorAll('template[data-history-gap]').forEach(g => { g.parentElement.before(g.content); g.parentElement.remove(); });
      const row = t.content.querySelector('#e1').closest('.timeline-row');
      const gap = document.createElement('div'); gap.className = 'history-gap';
      gap.dataset.count = row.dataset.count || '1';
      gap.innerHTML = '<button data-load="up">Load</button><span class="gap-label"></span><span class="gap-sep"></span><span class="gap-range"></span><button data-load="down" hidden>Load</button><template data-history-gap></template>';
      row.before(gap); gap.querySelector('template').content.append(row);
      return t.innerHTML;
    }, original);
    await builder.close();
    async function publish(html) {
      assert.equal((await context.request.post(updates, { data: JSON.stringify(html), headers: { 'Content-Type': 'application/json' } })).status(), 204);
    }
    for (const broker of [true, false]) {
      for (const kind of ['sheet', 'diagram', 'pinned-close', 'pinned-empty']) {
        await publish(initial);
        const tab = await context.newPage(); tab.setDefaultTimeout(budget);
        const errors = []; tab.on('pageerror', e => errors.push(e.message));
        await tab.goto(base + '/s/livesession');
        const active = tab.locator('iframe.sframe.on'); await active.waitFor();
        const page = await (await active.elementHandle()).contentFrame();
        const overlay = broker ? tab : page;
        await page.waitForFunction(() => window.WsBoardAnchor?.free() && window.WsOverlayBroker?.openDiagram).catch(async e => { console.error('startup', await page.evaluate(() => ({ url: location.href, anchor: !!window.WsBoardAnchor, free: window.WsBoardAnchor?.free(), broker: !!window.WsOverlayBroker })), errors); throw e; });
        await page.evaluate(broker => { window.modalDocument = broker ? window.top.document : document; }, broker);
        if (!broker) await page.evaluate(() => { window.WsOverlayBroker = undefined; });
        await page.locator('section[data-topic="identity-panel"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
        assert.equal(await page.evaluate(() => window.WsWhiteboardViewer.diagramSource()), null);
        if (kind === 'sheet' || kind === 'diagram') {
          await page.evaluate(() => window.wbHistory.loadTarget(document.querySelector('#r-board'), 'e1'));
          const panel = page.locator('details[data-key="entry:e1:history"]');
          await panel.locator('iframe').waitFor();
          await page.evaluate(() => {
            const source = document.querySelector('details[data-key="entry:e1:history"] iframe');
            const row = source.closest('.timeline-row'), section = row.closest('section.topic');
            // The initial fill can win the explicit load. A released hold is
            // always an ordinary loaded row, using the production lifecycle.
            window.wbHistory.hold(row, {}); window.wbHistory.release(row);
            window.foldProbe = { source, row, section, history: row.closest('.wb-history'), exits: 0, visible: false };
            window.wbHistory.watch(section, {
              onChange(r) { foldProbe.visible = r.visible; },
              onOut() { foldProbe.exits++; },
            });
          });
          if (kind === 'sheet') await panel.locator('summary > .d-max').click();
          else {
            await panel.frameLocator('iframe').locator('[data-cam="zoom"]').first().evaluate(b => b.click());
            await overlay.locator(modal).contentFrame().getByText('OriginalPinnedDiagram', { exact: true }).first().waitFor();
            assert.equal(await page.evaluate(() => window.WsWhiteboardViewer.diagramSource() === foldProbe.source), true);
          }
          await page.waitForFunction(() => foldProbe.visible);
          assert.equal(await page.evaluate(() => window.wbHistory.capture(foldProbe.section)[0].loaded.includes(foldProbe.row.dataset.row)), true, 'the guarded row is eligible for refold');
          await page.evaluate(() => { foldProbe.section.style.position = 'relative'; foldProbe.section.style.top = '100000px'; });
          await page.waitForFunction(() => foldProbe.exits === 1);
          assert.equal(await page.evaluate(() => foldProbe.row.isConnected && foldProbe.row.parentElement.matches('.history-live') && !foldProbe.history._wbHistoryFoldRetry), true, 'protected exit does not fold or arm a retry');
          if (kind === 'sheet') {
            assert.equal(await panel.getAttribute('data-max'), '');
            await panel.locator('summary > .d-min').evaluate(b => b.click());
          } else {
            await overlay.locator('.wsv-fullscreen-close').click();
            assert.equal(await page.evaluate(() => window.WsWhiteboardViewer.diagramSource()), null);
          }
          // Focusout reaches the existing retry callback while the card is out.
          // It must remain live until another visible -> out transition.
          await page.evaluate(() => { document.activeElement.blur(); return new Promise(r => setTimeout(r, 0)); });
          assert.equal(await page.evaluate(() => foldProbe.row.parentElement.matches('.history-live')), true, 'close does not retry the consumed exit');
          await page.evaluate(() => { foldProbe.section.style.top = ''; });
          await page.waitForFunction(() => foldProbe.visible);
          await page.evaluate(() => { foldProbe.section.style.top = '100000px'; });
          await page.waitForFunction(() => foldProbe.exits >= 2 && !foldProbe.row.isConnected).catch(async e => {
            console.error('later exit', await page.evaluate(() => ({ exits: foldProbe.exits, visible: foldProbe.visible,
              connected: foldProbe.row.isConnected, out: foldProbe.history._wbHistoryOut, retry: foldProbe.history._wbHistoryFoldRetry,
              loaded: window.wbHistory.capture(foldProbe.section), pending: foldProbe.history._wbHistoryPending?.map(p => ({ loaded: p.loaded, row: p.row?.dataset.row })),
              guards: foldProbe.section.querySelectorAll('[data-max], [data-has-panel-max], [data-wb-held]').length,
              source: !!window.WsWhiteboardViewer.diagramSource(), focus: document.activeElement?.outerHTML.slice(0, 200) }))); throw e;
          });
          assert.equal(await page.evaluate(() => [...foldProbe.history.querySelectorAll('template[data-history-gap]')].some(t => t.content.contains(foldProbe.row))), true, 'later exit folds back into the gap');
        } else {
          await page.evaluate(() => {
            window.pinned = window.WsCards.open('panel', { topic: 'identity-panel', panel: 'p2' });
            window.WsCards.move(pinned.el, { pin: true });
            window.WsCards.activate(pinned.el);
          });
          const card = page.locator('.bcard[data-kind="panel"]');
          await card.locator('.panel-card-doc iframe').waitFor();
          await card.frameLocator('iframe').locator('[data-cam="zoom"]').first().evaluate(b => b.click());
          await overlay.locator(modal).contentFrame().getByText('OriginalPinnedDiagram', { exact: true }).first().waitFor();
          await page.evaluate(() => {
            window.identityProbe = { source: window.WsWhiteboardViewer.diagramSource(), frame: modalDocument.querySelector('.wsv-fullscreen-frame'), queries: [], replacements: 0 };
            const fetcher = window.wbHistoryFetch;
            window.wbHistoryFetch = function (query) { identityProbe.queries.push(query); return fetcher.apply(this, arguments); };
            new MutationObserver(records => records.forEach(r => [...r.addedNodes].forEach(n => {
              if (n.matches?.('.wsv-fullscreen-frame')) identityProbe.replacements++;
            }))).observe(modalDocument.body, { childList: true, subtree: true });
          });
          assert.equal(await page.evaluate(() => identityProbe.source === document.querySelector('.panel-card-doc iframe')), true);
          const unrelated = await page.evaluate(html => {
            const t = document.createElement('template'); t.innerHTML = html;
            t.content.querySelector('section[data-topic="unrelated"]').dataset.th = '501';
            return t.innerHTML;
          }, initial);
          await publish(unrelated);
          await page.waitForFunction(() => document.querySelector('section[data-topic="unrelated"]')?.dataset.th === '501');
          assert.deepEqual(await page.evaluate(() => ({ frame: identityProbe.frame === modalDocument.querySelector('.wsv-fullscreen-frame'), source: identityProbe.source === window.WsWhiteboardViewer.diagramSource(), queries: identityProbe.queries, replacements: identityProbe.replacements })), { frame: true, source: true, queries: [], replacements: 0 }, 'unrelated topic leaves the modal and source untouched');
          const updated = await page.evaluate(html => {
            const t = document.createElement('template'); t.innerHTML = html;
            t.content.querySelector('section[data-topic="identity-panel"]').dataset.th = '502';
            const panel = t.content.querySelector('#p2'); panel.dataset.key = 'entry:e6';
            const entry = panel.closest('.wb-entry'); entry.id = 'e6'; entry.dataset.entry = 'e6';
            panel.querySelectorAll('[data-srcdoc]').forEach(f => {
              f.dataset.srcdoc = f.dataset.srcdoc.replaceAll('OriginalPinnedDiagram', 'UpdatedPinnedDiagram').replaceAll('entry:e2', 'entry:e6');
              f.dataset.docKey = 'entry:e6'; f.dataset.entry = 'e6';
            });
            return t.innerHTML;
          }, unrelated);
          await publish(updated);
          await overlay.locator(modal).contentFrame().getByText('UpdatedPinnedDiagram', { exact: true }).first().waitFor();
          await page.waitForFunction(() => modalDocument.querySelectorAll('.wsv-fullscreen-frame').length === 1 && !identityProbe.frame.isConnected);
          assert.equal(await page.evaluate(() => window.WsWhiteboardViewer.diagramSource() === document.querySelector('.panel-card-doc iframe') && window.WsWhiteboardViewer.diagramSource() !== identityProbe.source && !identityProbe.source.isConnected), true, 'query follows the new pinned card source');
          if (kind === 'pinned-close') await page.evaluate(() => pinned.close());
          else {
            const missing = await page.evaluate(html => {
              const t = document.createElement('template'); t.innerHTML = html;
              const section = t.content.querySelector('section[data-topic="identity-panel"]'); section.dataset.th = '503';
              section.querySelector('[data-panel="p2"]').closest('.timeline-row').remove();
              return t.innerHTML;
            }, updated);
            await publish(missing);
            await card.locator('.panel-card-empty').waitFor({ state: 'attached' });
          }
          await page.waitForFunction(() => !modalDocument.querySelector('.wsv-fullscreen, .wsv-fullscreen-frame, [data-wsv-staged]') && window.WsWhiteboardViewer.diagramSource() === null);
        }
        assert.deepEqual(errors, []);
        console.log((broker ? 'broker' : 'fallback') + ': ' + kind);
        await tab.close();
      }
    }
    await context.close();
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
