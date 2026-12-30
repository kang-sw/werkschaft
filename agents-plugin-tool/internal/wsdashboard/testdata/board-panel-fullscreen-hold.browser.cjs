// Controlled lazy board payloads exercise held rows independently of projection policy.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const request = await browser.newContext();
    const original = await (await request.request.get(updates)).json();
    let revision = 100;
    async function publish(html) {
      assert.equal((await request.request.post(updates, { data: JSON.stringify(html), headers: { 'Content-Type': 'application/json' } })).status(), 204);
    }
    // Every case starts with fully present rows; the update explicitly hides
    // one behind an empty lazy gap, even if current projection keeps it live.
    const setup = await request.newPage();
    const initial = await setup.evaluate(html => {
      const t = document.createElement('template'); t.innerHTML = html;
      t.content.querySelectorAll('template[data-history-gap]').forEach(g => {
        g.parentElement.before(g.content); g.parentElement.remove();
      });
      return t.innerHTML;
    }, original);
    await setup.close();
    for (const historical of [false, true]) {
      for (const outcome of ['found-log', 'found-panel', 'absent', 'failure', 'deleted', 'unrelated', 'release', 'epoch', 'nonlazy', 'changed', 'recap-only']) {
        await publish(initial);
        const tab = await request.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
        applyDefaultTimeouts(tab);
        const errors = [];
        tab.on('pageerror', e => errors.push(e.message));
        await tab.goto(base + '/s/livesession');
        const active = tab.locator('iframe.sframe.on'); await active.waitFor();
        const page = await (await active.elementHandle()).contentFrame();
        await page.waitForFunction(() => window.WsBoardAnchor?.free());
        if (outcome === 'deleted') {
          // Provide enough reading content to scroll the departing topic fully out.
          await page.addStyleTag({ content: 'section[data-topic="unrelated"] { min-height: 200vh; }' });
        }
        await page.locator('section.topic[data-topic="held-panel"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
        const id = historical ? 'e1' : 'p2';
        const key = historical ? 'entry:e1:history' : 'entry:e2';
        await page.evaluate(id => window.wbHistory.loadTarget(document.querySelector('#r-board'), id), id);
        const panel = page.locator('div.entry-panel[data-key="' + key + '"]');
        await panel.locator('iframe').waitFor();
        await panel.locator('.entry-panel-tools > .d-max').click();
        await page.evaluate(({ key, id }) => {
          const shell = [...document.querySelectorAll('div.entry-panel')].find(n => n.dataset.key === key);
          const row = shell.closest('.timeline-row'), section = shell.closest('section.topic');
          window.holdProbe = { shell, row, section, frame: shell.querySelector('iframe'), scrim: document.querySelector('.bc-scrim'), samples: [], queries: [], run: true, id };
          const p = holdProbe;
          p.calls = [];
          const decorate = window.WsCards.decorate;
          window.WsCards.decorate = function (scope) {
            p.calls.push(['decorate', scope?.nodeName, scope?.dataset.topic, scope?.isConnected, scope?.contains(p.shell)]);
            return decorate.apply(this, arguments);
          };
          for (const name of ['loadTarget', 'target']) {
            const original = window.wbHistory[name];
            window.wbHistory[name] = function (...args) {
              p.calls.push([name, name === 'target' ? args[0] : args[1], args[0]?.isConnected]);
              return original.apply(this, args);
            };
          }
          window.wbHistoryFetch = query => {
            p.queries.push(query);
            if (!query.startsWith('target=')) return Promise.resolve([]);
            return new Promise((resolve, reject) => { p.resolve = resolve; p.reject = reject; });
          };
          function sample() {
            if (!p.run) return;
            p.samples.push(p.shell.isConnected && p.shell.hasAttribute('data-max') && !p.scrim.hidden && p.frame.isConnected);
            requestAnimationFrame(sample);
          }
          requestAnimationFrame(sample);
        }, { key, id });
        const change = await page.evaluate(({ html, key, outcome, revision }) => {
          const t = document.createElement('template'); t.innerHTML = html;
          const sec = t.content.querySelector('section[data-topic="held-panel"]');
          const other = t.content.querySelector('section[data-topic="unrelated"]');
          const shell = [...sec.querySelectorAll('div.entry-panel')].find(n => n.dataset.key === key);
          const row = shell.closest('.timeline-row');
          const snapshot = sec.cloneNode(true);
          snapshot.querySelectorAll('[data-srcdoc]').forEach(f => {
            f.dataset.srcdoc = f.dataset.srcdoc.replace('<html>', '<html data-theme="' + (document.documentElement.dataset.theme || 'dark') + '">');
          });
          const full = snapshot.outerHTML;
          if (outcome === 'unrelated') other.dataset.th = String(revision);
          else if (outcome === 'deleted') {
            other.dataset.th = String(revision);
            sec.remove();
          }
          else {
            sec.dataset.th = String(revision);
            const gap = document.createElement('div');
            gap.className = 'history-gap'; gap.dataset.lazy = '';
            gap.dataset.count = row.dataset.count || '1';
            const number = Number(row.dataset.row.slice(1));
            gap.dataset.after = String(number - 1); gap.dataset.before = String(number + 1);
            gap.dataset.from = row.dataset.from || ''; gap.dataset.to = row.dataset.to || '';
            gap.innerHTML = '<button data-load="up">Load</button><span class="gap-label"></span><span class="gap-sep"></span><span class="gap-range"></span><button data-load="down" hidden>Load</button><template data-history-gap></template>';
            row.before(gap);
            if (outcome === 'nonlazy') {
              gap.removeAttribute('data-lazy');
              gap.querySelector('template').content.append(row);
            } else row.remove();
            const appended = (outcome === 'found-panel' ? sec.querySelector('#p1') : sec.querySelector('#e4')).closest('.timeline-row').cloneNode(true);
            appended.dataset.row = 'e6';
            const entry = appended.querySelector('.wb-entry');
            entry.id = 'e6'; entry.dataset.entry = 'e6';
            if (outcome === 'found-panel') {
              entry.dataset.panel = 'p3';
              const p = entry.querySelector('.entry-panel');
              p.id = 'p3'; p.dataset.key = 'entry:e6';
              p.querySelector('.entry-recap').textContent = 'New sibling panel';
            } else entry.append(document.createTextNode(' Same topic appended log'));
            sec.querySelector('.history-live').append(appended);
          }
          return { html: t.innerHTML, full };
        }, { html: initial, key, outcome, revision: ++revision });
        await publish(change.html);
        if (outcome === 'deleted') {
          await page.waitForFunction(v => document.querySelector('section[data-topic="unrelated"]').dataset.th === String(v), revision);
          const retained = await page.evaluate(() => {
            const p = holdProbe;
            return {
              owner: WsBoardAnchor.captureOrder().get('held-panel') === p.section,
              sheet: p.section.isConnected && p.section.contains(p.shell) && p.shell.hasAttribute('data-max'),
              frame: p.frame === p.shell.querySelector('iframe') && p.frame.isConnected,
              overlay: !p.scrim.hidden && document.documentElement.hasAttribute('data-board-max'),
              uninterrupted: p.samples.every(Boolean),
            };
          });
          assert.deepEqual(retained, { owner: true, sheet: true, frame: true, overlay: true, uninterrupted: true });
          await panel.locator('.entry-panel-tools > .d-min').click();
          await page.waitForFunction(() => !document.documentElement.hasAttribute('data-board-max') &&
            !holdProbe.shell.hasAttribute('data-max') && holdProbe.scrim.hidden);
          await page.evaluate(() => {
            const other = document.querySelector('section[data-topic="unrelated"]');
            const below = holdProbe.section.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING;
            WsBoardScroll.jump(below ? document.getElementById('bcol').scrollHeight : 0, { behavior: 'instant', force: true });
          });
          await page.waitForFunction(() => !holdProbe.section.isConnected && !holdProbe.frame.isConnected);
          assert.equal(await page.locator('section[data-topic="held-panel"], #r-board [data-max]').count(), 0);
        } else if (outcome === 'unrelated') {
          await page.waitForFunction(v => document.querySelector('section[data-topic="unrelated"]').dataset.th === String(v), revision);
          assert.deepEqual(await page.evaluate(() => ({ same: holdProbe.shell === document.querySelector('#p2') || holdProbe.shell.dataset.key === 'entry:e1:history' && holdProbe.shell.isConnected, frame: holdProbe.frame === holdProbe.shell.querySelector('iframe'), queries: holdProbe.queries })), { same: true, frame: true, queries: [] });
        } else if (outcome === 'nonlazy') {
          await page.waitForFunction(v => document.querySelector('section[data-topic="held-panel"]').dataset.th === String(v), revision);
          await page.waitForFunction(() => !document.querySelector('[data-wb-held]'));
          assert.equal(await page.evaluate(() => holdProbe.shell.isConnected && holdProbe.frame === holdProbe.shell.querySelector('iframe')), true, 'non-lazy dedup preserves shell and iframe');
          assert.equal(await panel.locator('iframe').count(), 1);
        } else {
          await page.waitForFunction(() => holdProbe.resolve && holdProbe.row.hasAttribute('data-wb-held')).catch(async e => {
            console.error('hold state', await page.evaluate(() => ({ calls: holdProbe.calls, queries: holdProbe.queries, connected: holdProbe.shell.isConnected, row: holdProbe.row.outerHTML.slice(0, 600), topic: holdProbe.section.dataset.th, live: holdProbe.section.querySelector('.history-live')?.innerHTML.slice(0, 1500), max: document.querySelectorAll('[data-max]').length, pending: window.WsBoardState?.().pending })), errors); throw e;
          });
          assert.equal(await page.evaluate(() => holdProbe.queries.filter(q => q === 'target=' + holdProbe.id).length), 1, 'one confirming fetch per hold');
          assert.equal(await page.evaluate(() => holdProbe.shell.isConnected && holdProbe.frame === holdProbe.shell.querySelector('iframe') && !holdProbe.scrim.hidden), true, outcome + ' keeps nodes through pending lookup');
          await page.evaluate(({ outcome, full }) => {
            if (outcome === 'failure') holdProbe.reject(new Error('controlled confirming failure'));
            else if (outcome === 'epoch') { window.wbHistory.reset(); holdProbe.resolve([]); }
            else if (outcome === 'release') {
              holdProbe.shell.querySelector('.entry-panel-tools > .d-min').click();
              holdProbe.resolve([]);
            } else if (outcome === 'absent') holdProbe.resolve([]);
            else {
              if (outcome === 'changed' || outcome === 'recap-only') {
                const t = document.createElement('template'); t.innerHTML = full;
                const p = [...t.content.querySelectorAll('div.entry-panel')].find(n => n.dataset.key === holdProbe.shell.dataset.key);
                if (outcome === 'changed') p.querySelector('.doc-frame').dataset.srcdoc += '<p>Changed hydrated document</p>';
                else {
                  p.querySelector('.doc-body').remove();
                  p.querySelector('.entry-recap').textContent = 'Authoritative recap only';
                  // Current panels follow panel identity across entry versions.
                  if (!p.dataset.key.endsWith(':history')) {
                    p.dataset.key = 'entry:e7';
                    const a = p.closest('.wb-entry');
                    a.dataset.entry = 'e7'; a.id = 'e7';
                  }
                }
                full = t.innerHTML;
              }
              holdProbe.resolve([{ name: 'held-panel', html: full }]);
            }
          }, { outcome, full: change.full });
          if (outcome === 'absent' || outcome === 'release') {
            await page.waitForFunction(() => !document.documentElement.hasAttribute('data-board-max'));
            if (outcome === 'absent') assert.equal(await page.evaluate(() => holdProbe.row.isConnected), false);
            else assert.equal(await page.evaluate(() => holdProbe.row.isConnected && !holdProbe.row.hasAttribute('data-wb-held') && window.wbHistory.capture(holdProbe.section)[0].loaded.includes(holdProbe.row.dataset.row)), true, 'exit releases to ordinary loaded row');
          } else if (outcome === 'recap-only') {
            await page.waitForFunction(() => !holdProbe.row.isConnected && !document.querySelector('[data-wb-held]'));
            assert.equal(await page.evaluate(() => holdProbe.frame.isConnected || holdProbe.shell.isConnected), false, 'stale shell and body removed');
            const replacement = page.locator('[data-row="' + await page.evaluate(() => holdProbe.row.dataset.row) + '"]');
            assert.equal(await replacement.count(), 1, 'one authoritative row');
            assert.equal(await replacement.locator('.doc-frame').count(), 0, 'recap has no obsolete body');
            assert.equal(await replacement.locator('.entry-recap').textContent(), 'Authoritative recap only');
            if (!historical) assert.equal(await replacement.locator('.wb-entry').getAttribute('data-entry'), 'e7', 'new version adopted');
            assert.equal(await page.evaluate(() => document.documentElement.hasAttribute('data-board-max')), false, 'fullscreen controller closes automatically');
            assert.equal(await page.locator('.bc-scrim').evaluate(n => n.hidden), true, 'scrim released automatically');
            assert.equal(await page.locator('#r-board [data-has-panel-max], #r-board [data-max]').count(), 0, 'fullscreen host markers cleared automatically');
          } else if (outcome === 'failure' || outcome === 'epoch') {
            await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
            assert.equal(await panel.getAttribute('data-max'), '');
          } else {
            await page.waitForFunction(() => !holdProbe.row.hasAttribute('data-wb-held'));
            if (outcome === 'changed') {
              await page.waitForFunction(() => !holdProbe.shell.querySelector('.doc-frame-next') && !holdProbe.frame.isConnected);
              assert.equal(await page.evaluate(() => holdProbe.shell.isConnected && holdProbe.shell.hasAttribute('data-max')), true, 'changed hydration retains shell');
            } else assert.equal(await page.evaluate(() => holdProbe.frame === holdProbe.shell.querySelector('iframe')), true, 'equal hydrated document keeps iframe');
            const state = await page.evaluate(() => ({ calls: holdProbe.calls, row: holdProbe.row.outerHTML.slice(0, 160), connected: holdProbe.row.isConnected, shell: holdProbe.shell.isConnected, scrim: holdProbe.scrim.hidden, topic: holdProbe.section.innerHTML.slice(-1200) }));
            assert.equal(await page.locator('[data-row="' + await page.evaluate(() => holdProbe.row.dataset.row) + '"]').count(), 1, JSON.stringify(state));
            assert.equal(await panel.locator('iframe').count(), 1, 'one live iframe after dedup ' + JSON.stringify(await page.evaluate(() => [...holdProbe.shell.querySelectorAll('.doc-frame')].map(f => ({ next: f.className, key: f.dataset.docKey, len: f.dataset.srcdoc?.length, head: f.dataset.srcdoc?.slice(0, 140), tail: f.dataset.srcdoc?.slice(-140) })))));
          }
        }
        if (['absent', 'deleted', 'release', 'recap-only'].includes(outcome)) {
          assert.equal(await page.locator('[data-wb-held], .doc-frame-next, [data-has-panel-max]').count(), 0);
          assert.equal(await page.locator('.bc-scrim').evaluate(n => n.hidden), true);
        } else if (outcome !== 'changed') {
          assert.deepEqual(await page.evaluate(() => holdProbe.samples.filter(n => !n)), [], 'every paint retains shell, frame and scrim');
        }
        await page.evaluate(() => { holdProbe.run = false; });
        assert.deepEqual(errors, []);
        console.log((historical ? 'historical' : 'current distinct') + ': ' + outcome);
        await tab.close();
      }
    }
    await request.close();
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
