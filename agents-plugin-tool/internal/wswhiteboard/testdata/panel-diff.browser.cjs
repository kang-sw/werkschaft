const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const url = process.argv[2], shots = process.argv[3];
const latest = '#e6', panel = latest + ' .entry-panel';

async function shot(page, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png'), fullPage: true });
}

// RenderRegions emits inert frame placeholders. This is the dashboard's
// mounting contract, including the height message that lets the host size a
// frame to its rendered body.
async function mountFrames(page) {
  await page.evaluate(() => {
    addEventListener('message', event => {
      if (!event.data || event.data.wbDoc !== 'height') return;
      const frame = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === event.source);
      if (frame) frame.style.height = event.data.height + 'px';
    });
    function mount() {
      document.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        const frame = document.createElement('iframe');
        for (const attr of p.attributes) if (attr.name !== 'data-sandbox') frame.setAttribute(attr.name, attr.value);
        frame.setAttribute('sandbox', p.dataset.sandbox);
        frame.srcdoc = p.dataset.srcdoc;
        frame.style.height = '1px';
        p.replaceWith(frame);
      });
    }
    new MutationObserver(mount).observe(document, { childList: true, subtree: true });
    mount();
  });
}

function frame(page, selector = latest) {
  return page.frameLocator(selector + ' iframe.doc-frame');
}

async function waitMarks(page, selector = latest) {
  await frame(page, selector).locator('.pdg-hit').first().waitFor({ state: 'attached' });
  await page.waitForTimeout(150);
}

async function compare(page, selector, on) {
  const chip = page.locator(selector + ' .pdg-chip');
  if ((await chip.getAttribute('aria-pressed')) === String(on)) return;
  await chip.click();
  assert.equal(await chip.getAttribute('aria-pressed'), String(on));
}

async function loadTarget(page, id) {
  await page.evaluate(id => window.wbHistory.loadTarget(document, id), id);
  await page.waitForTimeout(100);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) {
      const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: theme });
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto(url);
      await mountFrames(page);
      await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
      await waitMarks(page);
      // SSR version references keep exact local hover data on the clock itself.
      const versionClocks = page.locator('.pfprev time.entry-at, .pfnewer time.entry-at, .pfoldnote time.entry-at');
      assert.ok(await versionClocks.count() > 0);
      for (const clock of await versionClocks.all()) {
        assert.match(await clock.getAttribute('title'), /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
        assert.equal(await clock.getAttribute('title'), await clock.getAttribute('data-stamp'));
        assert.ok(Number(await clock.getAttribute('data-at')) > 0);
      }
      const body = frame(page);
      assert.equal(await body.locator('.pdg-hit').count(), 3);
      assert.equal(await frame(page, '.historical').locator('.pdg-hit, .pdg-chip').count(), 0);
      assert.equal(await page.locator(panel + ' .pdg-chip').innerText(), 'v2 대비\n+1\n~1\n−1');
      assert.equal(await body.locator('.pdg-gone').isVisible(), false);
      await body.locator('.pdg-hit.mod').hover();
      assert.equal(await page.locator('.pdg-pop, .pdg-tip').count(), 0, 'sandboxed frames do not host overlays');

      await compare(page, panel, true);
      await body.locator('.pdg-diffview .pdg-gone').waitFor();
      assert.equal(await body.locator('del.pdg-w').innerText(), '1시간');
      assert.equal(await body.locator('.pdg-gone').isVisible(), true);
      await shot(page, theme + '-compare');
      await page.locator(panel + ' .pdg-off').click();
      await body.locator('.pdg-diffview').waitFor({ state: 'detached' });
      assert.equal(await page.locator(panel + ' .pdg-chip').getAttribute('aria-pressed'), 'false');

      // A repeated shared-script load remains idempotent, and a streamed
      // topic replacement mounts the new production frame before binding it.
      await page.evaluate(source => { window.wbBindBoard = function () {}; (0, eval)(source); }, fs.readFileSync(path.join(__dirname, '../assets/panel-diff.js'), 'utf8'));
      await page.evaluate(async () => {
        const html = await (await fetch('/live')).text();
        const incoming = new DOMParser().parseFromString(html, 'text/html').querySelector('.topic');
        document.querySelector('.topic').replaceWith(document.importNode(incoming, true));
        window.wbHistory.init(document);
        window.wbBindBoard(document);
      });
      await waitMarks(page, '#e8');
      const liveBody = frame(page, '#e8');
      assert.equal(await liveBody.locator('.pdg-hit').count(), 1, 'v4 compares only against v3');
      assert.equal(await page.locator('#e8 .pdg-chip').innerText(), 'v3 대비\n+0\n~1\n−0');
      assert.equal(await liveBody.locator('.pdg-pop, .pdg-tip').count(), 0);
      assert.deepEqual(errors, []);
      await page.close();
    }

    // The edge fixture exercises current framed behavior for deletion-only,
    // list, code, nested, paragraph, and raw-HTML blocks.
    const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
    const frameErrors = [];
    page.on('pageerror', e => frameErrors.push(e.message));
    await page.goto(url + '/edge');
    await mountFrames(page);
    await page.evaluate(() => {
      document.querySelectorAll('.entry-panel').forEach(p => { p.open = true; });
      window.wbBindBoard(document);
    });
    await loadTarget(page, 'e2');
    await waitMarks(page, '#e2');
    await compare(page, '#p1', true);
    assert.equal(await frame(page, '#e2').locator('.pdg-gone').innerText(), 'all removed', 'deletion-only panel has a body');
    await loadTarget(page, 'e4');
    await compare(page, '#p2', true);
    assert.equal(await frame(page, '#e4').locator('.doc-body > ul > li.pdg-gone').count(), 2, 'trailing removed items remain inside their list');
    assert.equal(await frame(page, '#e4').locator('.doc-body > li').count(), 0);
    await loadTarget(page, 'e6');
    await frame(page, '#e6').locator('.pdg-hit.mod').waitFor();
    assert.equal(await frame(page, '#e6').locator('.pdg-ins').innerText(), '2');
    await loadTarget(page, 'e8');
    await frame(page, '#e8').locator('.pdg-hit.mod').hover();
    assert.equal(await frame(page, '#e8').locator('.pdg-pop, .pdg-tip').count(), 0);
    await compare(page, '#p4', true);
    assert.equal(await frame(page, '#e8').locator('.doc-body ul ul li').count(), 1);
    assert.equal(await frame(page, '#e8').locator('.pdg-ins').innerText(), 'changed');
    await loadTarget(page, 'e10');
    await compare(page, '#p5', true);
    assert.equal(await frame(page, '#e10').locator('.pdg-gone').innerText(), 'second');
    await loadTarget(page, 'e12');
    await frame(page, '#e12').locator('.pdg-hit.mod').waitFor();
    assert.equal(await frame(page, '#e12').locator('.pdg-ins').innerText(), 'new');
    assert.deepEqual(frameErrors, []);


    for (const theme of ['light', 'dark']) {
      await page.goto(url + '/ws-view');
      await mountFrames(page);
      await page.evaluate(theme => {
        document.documentElement.dataset.theme = theme;
        document.querySelectorAll('iframe').forEach(f => f.contentWindow.postMessage({ wbDoc: 'theme', theme }, '*'));
      }, theme);
      // e2 is a paired modified <ws:view> (Phase 2 sub-block mark on .wsv-card);
      // e4 (added <ws:view>) and e8 (del-before-view) retain Phase 1 div.wsv-mount anchoring.
      for (const [id, kind, targetSel] of [
        ['e2', 'mod', '.wsv-card'],
        ['e4', 'new', '.wsv-mount'],
        ['e8', 'del', '.wsv-mount'],
      ]) {
        await page.evaluate(id => window.wbHistory.loadTarget(document, id), id);
        const f = frame(page, '#' + id);
        await f.locator('.wsv-mount.pdg-end').waitFor();
        await f.locator('button.pdg-hit.' + kind).waitFor();
        const hit = f.locator('button.pdg-hit.' + kind);
        await hit.evaluate((el, arg) => new Promise(resolve => {
          function check() {
            const target = document.querySelector(arg.targetSel);
            if (!target) { requestAnimationFrame(check); return; }
            const m = target.getBoundingClientRect(), h = el.getBoundingClientRect();
            const ok = m.height > 12 && (arg.kind === 'del'
              ? Math.abs(h.top + h.height / 2 - m.top) <= 4
              : Math.abs(h.top - m.top) <= 4 && Math.abs(h.height - m.height) <= 4);
            if (ok) resolve();
            else requestAnimationFrame(check);
          }
          check();
        }), { kind, targetSel });
        assert.equal(await f.locator('script.pdg-b, script.pdg-mod, script.pdg-new, script.pdg-end').count(), 0);
        if (kind !== 'del') assert.equal(await f.locator(targetSel + '.pdg-b.pdg-' + kind).count(), 1);
        assert.equal(await page.locator('#' + id + ' iframe').getAttribute('sandbox'), 'allow-scripts allow-popups allow-popups-to-escape-sandbox');
        await compare(page, '#' + id + ' .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        if (kind === 'del') await f.locator('.pdg-gone').waitFor();
        await page.locator('#' + id + ' .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }
      await page.evaluate(() => window.wbHistory.loadTarget(document, 'e6'));
      await compare(page, '#e6 .entry-panel', true);
      const removed = frame(page, '#e6');
      await removed.locator('.pdg-gone pre, pre.pdg-gone').waitFor();
      assert.match(await removed.locator('.pdg-gone').innerText(), /<ws:view>/);
      assert.equal(await removed.locator('.pdg-gone .wsv-mount, .pdg-gone script').count(), 0);
      // Reinitialize after mounting: init must discover the existing mount itself (Phase 1 whole-view added panel).
      await page.evaluate(() => window.wbHistory.loadTarget(document, 'e4'));
      await frame(page, '#e4').locator('.wsv-mount').evaluate(mount => {
        const body = mount.closest('.doc-body'), state = body.wbPanelDiff;
        state.observer.disconnect(); state.layer.remove();
        delete body.wbPanelDiff;
        mount.classList.remove('pdg-b', 'pdg-new', 'pdg-end');
        window.wbPanelDiff.init(document);
      });
      await frame(page, '#e4').locator('.wsv-mount.pdg-b.pdg-new.pdg-end').waitFor();
      assert.equal(await page.locator('.pdg-pop, .pdg-tip').count(), 0);
      for (const id of ['e2', 'e4', 'e6', 'e8']) assert.equal(await frame(page, '#' + id).locator('.pdg-pop, .pdg-tip').count(), 0);
      assert.deepEqual(frameErrors, []);
    }

    // Phase 2 sub-block <ws:view> diff gutter acceptance in BOTH light and dark themes.
    async function waitHitMatches(f, hitSel, targetSel, mode = 'box') {
      await f.locator(hitSel).first().waitFor({ state: 'attached' });
      await f.locator(targetSel).first().waitFor({ state: 'attached' });
      await f.locator('.doc-body').evaluate((_, arg) => new Promise((resolve, reject) => {
        const deadline = performance.now() + 8000;
        function check() {
          const hit = document.querySelector(arg.hitSel);
          const target = document.querySelector(arg.targetSel);
          if (hit && target && !hit.hidden) {
            const h = hit.getBoundingClientRect(), t = target.getBoundingClientRect();
            const ok = t.height > 4 && (arg.mode === 'del-top'
              ? Math.abs(h.top + h.height / 2 - t.top) <= 4
              : Math.abs(h.top - t.top) <= 4 && Math.abs(h.height - t.height) <= 4);
            if (ok) { resolve(); return; }
          }
          if (performance.now() > deadline) {
            const hit = document.querySelector(arg.hitSel);
            const target = document.querySelector(arg.targetSel);
            reject(new Error('timeout matching ' + arg.hitSel + ' -> ' + arg.targetSel +
              ' hit=' + JSON.stringify(hit ? { hidden: hit.hidden, rect: hit.getBoundingClientRect() } : null) +
              ' target=' + JSON.stringify(target ? target.getBoundingClientRect() : null)));
            return;
          }
          requestAnimationFrame(check);
        }
        check();
      }), { hitSel, targetSel, mode });
    }

    async function waitCond(f, fn, arg, msg) {
      await f.locator('.doc-body').evaluate((_, payload) => new Promise((resolve, reject) => {
        const checkFn = new Function('arg', 'return (' + payload.src + ')(arg);');
        const deadline = performance.now() + 8000;
        function poll() {
          const res = checkFn(payload.arg);
          if (res) { resolve(res); return; }
          if (performance.now() > deadline) { reject(new Error('timeout: ' + payload.msg)); return; }
          requestAnimationFrame(poll);
        }
        poll();
      }), { src: fn.toString(), arg, msg });
    }

    for (const theme of ['light', 'dark']) {
      const subPage = await browser.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: theme });
      const subErrors = [];
      subPage.on('pageerror', e => subErrors.push(e.message));
      await subPage.goto(url + '/ws-view-subblock');
      await subPage.evaluate(t => {
        document.documentElement.dataset.theme = t;
        addEventListener('message', event => {
          if (!event.data || event.data.wbDoc !== 'height' || !event.source) return;
          event.source.postMessage({ wbDoc: 'theme', docKey: event.data.docKey, theme: document.documentElement.dataset.theme }, '*');
        });
      }, theme);
      await mountFrames(subPage);
      const applyThemeToFrame = async (id) => {
        await subPage.evaluate(id => window.wbHistory.loadTarget(document, id), id);
        await subPage.locator('#' + id + ' iframe.doc-frame').waitFor();
        const f = frame(subPage, '#' + id);
        await f.locator('.doc-body').waitFor();
        await subPage.evaluate(({ id, t }) => {
          const ifr = document.querySelector('#' + id + ' iframe.doc-frame');
          if (ifr && ifr.contentWindow) ifr.contentWindow.postMessage({ wbDoc: 'theme', docKey: ifr.dataset.docKey, theme: t }, '*');
        }, { id, t: theme });
        await waitCond(f, t => document.documentElement.getAttribute('data-theme') === t, theme, 'frame theme ' + theme);
        return f;
      };

      // 1. Single <v:beat> edit + <v:article> Markdown word-diff + card bullet preservation
      {
        const f = await applyThemeToFrame('e2');
        await waitHitMatches(f, '.pdg-hit.mod', '#b1 p.pdg-b.pdg-mod');
        assert.equal(await f.locator('.pdg-hit').count(), 1);
        assert.equal(await f.locator('#b2.pdg-b, #b2 .pdg-b').count(), 0, 'unchanged sibling beat must have no .pdg-b');
        assert.equal(await f.locator('#b1.pdg-b').count(), 0, 'beat section itself not double-marked');
        assert.equal(await f.locator('#b1 .pdg-ins').innerText(), 'New');
        assert.match(await subPage.locator('#e2 .pdg-chip').innerText(), /\+0\s*~1\s*−0/);
        // Preserve .wsv-art-root .wsv-card-body > ul > li::before circular bullet geometry
        const bullet = await f.locator('.wsv-art-root .wsv-card-body > ul > li').first().evaluate(el => {
          const cs = getComputedStyle(el, '::before');
          return { width: cs.width, height: cs.height, radius: cs.borderRadius };
        });
        assert.equal(bullet.width, '5px');
        assert.equal(bullet.height, '5px');
        assert.equal(bullet.radius, '50%');
        await compare(subPage, '#e2 .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        assert.equal(await f.locator('#b1 del.pdg-w').innerText(), 'Old');
        assert.equal(await f.locator('#b1 del.pdg-w').isVisible(), true);
        await subPage.locator('#e2 .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }

      // 2. Added/removed <v:card>, <v:callout>, <v:step> + .pdg-gone escaped <pre> + compare wash on callout
      {
        const f = await applyThemeToFrame('e4');
        await waitHitMatches(f, '.pdg-hit.new', '.wsv-callout.pdg-b.pdg-new');
        assert.match(await subPage.locator('#e4 .pdg-chip').innerText(), /\+2\s*~0\s*−2/);
        assert.equal(await f.locator('.pdg-hit.new').count(), 2);
        assert.equal(await f.locator('.pdg-hit.del').count(), 2);
        const calloutBefore = await f.locator('.wsv-callout.pdg-b.pdg-new').evaluate(el => {
          const cs = getComputedStyle(el);
          return { bg: cs.backgroundColor, shadow: cs.boxShadow };
        });
        await compare(subPage, '#e4 .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        await subPage.evaluate(({ id, t }) => {
          const ifr = document.querySelector('#' + id + ' iframe.doc-frame');
          if (ifr && ifr.contentWindow) ifr.contentWindow.postMessage({ wbDoc: 'theme', docKey: ifr.dataset.docKey, theme: t }, '*');
        }, { id: 'e4', t: theme });
        await waitCond(f, t => document.documentElement.getAttribute('data-theme') === t, theme, 'e4 compare theme');
        await f.locator('.pdg-diffview pre.pdg-gone').first().waitFor({ state: 'visible' });
        const goneTexts = await f.locator('pre.pdg-gone').allInnerTexts();
        assert.ok(goneTexts.some(tx => tx.includes('<v:card')), 'removed <v:card> escaped in <pre>');
        assert.ok(goneTexts.some(tx => tx.includes('<v:step')), 'removed <v:step> escaped in <pre>');
        assert.equal(await f.locator('.pdg-gone .wsv-card, .pdg-gone .wsv-step').count(), 0, 'no live compiled widgets inside .pdg-gone');
        const calloutAfter = await f.locator('.wsv-callout.pdg-b.pdg-new').evaluate(el => {
          const cs = getComputedStyle(el);
          return { bg: cs.backgroundColor, shadow: cs.boxShadow };
        });
        assert.notEqual(calloutAfter.bg + '|' + calloutAfter.shadow, calloutBefore.bg + '|' + calloutBefore.shadow, 'callout compare wash visible in ' + theme);
        await subPage.locator('#e4 .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }

      // 3. Mixed edit (<v:card> + <v:tab label> + <v:kv>) + compare-mode wash on .wsv-card
      {
        const f = await applyThemeToFrame('e6');
        await waitHitMatches(f, '.pdg-hit.mod', '.wsv-tabs.pdg-b.pdg-mod');
        assert.match(await subPage.locator('#e6 .pdg-chip').innerText(), /\+0\s*~3\s*−0/);
        assert.equal(await f.locator('.pdg-hit.mod').count(), 3);
        assert.equal(await f.locator('.wsv-tabs.pdg-b.pdg-mod').count(), 1);
        assert.equal(await f.locator('.wsv-card.pdg-b.pdg-mod').count(), 1);
        assert.equal(await f.locator('.wsv-kv.pdg-b.pdg-mod').count(), 1);
        const cardBefore = await f.locator('.wsv-card.pdg-b.pdg-mod').evaluate(el => {
          const cs = getComputedStyle(el);
          return { bg: cs.backgroundColor, bgImg: cs.backgroundImage, shadow: cs.boxShadow };
        });
        await compare(subPage, '#e6 .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        await subPage.evaluate(({ id, t }) => {
          const ifr = document.querySelector('#' + id + ' iframe.doc-frame');
          if (ifr && ifr.contentWindow) ifr.contentWindow.postMessage({ wbDoc: 'theme', docKey: ifr.dataset.docKey, theme: t }, '*');
        }, { id: 'e6', t: theme });
        await waitCond(f, t => document.documentElement.getAttribute('data-theme') === t, theme, 'e6 compare theme');
        const cardAfter = await f.locator('.wsv-card.pdg-b.pdg-mod').evaluate(el => {
          const cs = getComputedStyle(el);
          return { bg: cs.backgroundColor, bgImg: cs.backgroundImage, shadow: cs.boxShadow };
        });
        assert.notEqual(
          cardAfter.bg + '|' + cardAfter.bgImg + '|' + cardAfter.shadow,
          cardBefore.bg + '|' + cardBefore.bgImg + '|' + cardBefore.shadow,
          'card compare wash visible in ' + theme
        );
        await subPage.locator('#e6 .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }

      // 4. Hidden containers: inactive <v:tab>, false <v:when>, closed <v:drawer>
      {
        const f = await applyThemeToFrame('e8');
        await waitCond(f, () => {
          const hits = [...document.querySelectorAll('.pdg-hit.mod')];
          if (hits.length !== 3) return false;
          const visible = hits.filter(h => !h.hidden);
          if (visible.length !== 1) return false;
          const wrap = document.querySelector('.wsv-tabs-wrap');
          if (!wrap) return false;
          const hr = visible[0].getBoundingClientRect(), wr = wrap.getBoundingClientRect();
          return wr.height > 12 && Math.abs(hr.top - wr.top) <= 4 && Math.abs(hr.height - wr.height) <= 4;
        }, null, 'inactive tab redirects to .wsv-tabs-wrap while when/drawer hide');

        // Click Tab Two -> hit snaps to edited card inside Tab Two
        await f.locator('.wsv-tab', { hasText: 'Tab Two' }).click();
        await waitCond(f, () => {
          const hits = [...document.querySelectorAll('.pdg-hit.mod')].filter(h => !h.hidden);
          const card = document.querySelector('.wsv-tab-panel:not([hidden]) .wsv-card.pdg-b.pdg-mod');
          if (hits.length !== 1 || !card) return false;
          const hr = hits[0].getBoundingClientRect(), cr = card.getBoundingClientRect();
          return cr.height > 12 && Math.abs(hr.top - cr.top) <= 4 && Math.abs(hr.height - cr.height) <= 4;
        }, null, 'tab switch snaps hit to edited card');

        // Toggle <v:when> -> second hit appears aligned to when card
        await f.locator('.wsv-trigger', { hasText: 'Toggle When' }).click();
        await waitCond(f, () => {
          const hits = [...document.querySelectorAll('.pdg-hit.mod')].filter(h => !h.hidden);
          const card = document.querySelector('.wsv-when:not([hidden]) .wsv-card.pdg-b.pdg-mod');
          if (hits.length !== 2 || !card) return false;
          const cr = card.getBoundingClientRect();
          return cr.height > 12 && hits.some(h => {
            const hr = h.getBoundingClientRect();
            return Math.abs(hr.top - cr.top) <= 4 && Math.abs(hr.height - cr.height) <= 4;
          });
        }, null, 'when reveal aligns hit to when card');

        // Toggle <v:drawer> -> third hit appears aligned to drawer card after drawer opens
        await f.locator('.wsv-trigger', { hasText: 'Toggle Drawer' }).click();
        await waitCond(f, () => {
          const hits = [...document.querySelectorAll('.pdg-hit.mod')].filter(h => !h.hidden);
          const dr = document.querySelector('.wsv-drawer[data-ws-open="true"]');
          const card = dr && dr.querySelector('.wsv-card.pdg-b.pdg-mod');
          if (hits.length !== 3 || !card) return false;
          const cr = card.getBoundingClientRect(), drr = dr.getBoundingClientRect();
          return drr.height >= cr.height && cr.height > 12 && hits.some(h => {
            const hr = h.getBoundingClientRect();
            return Math.abs(hr.top - cr.top) <= 4 && Math.abs(hr.height - cr.height) <= 4;
          });
        }, null, 'drawer open aligns hit to drawer card');
      }

      // 5. <v:mermaid> opaque edit + compare-mode ::after wash on .wsv-canvas-shell
      {
        const f = await applyThemeToFrame('e10');
        await waitHitMatches(f, '.pdg-hit.mod', '.wsv-canvas-shell.pdg-b.pdg-mod');
        assert.equal(await f.locator('.pdg-hit').count(), 1);
        assert.equal(await f.locator('.wsv-canvas-shell .pdg-b').count(), 0, 'zero sub-marks inside diagram');
        await compare(subPage, '#e10 .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        await subPage.evaluate(({ id, t }) => {
          const ifr = document.querySelector('#' + id + ' iframe.doc-frame');
          if (ifr && ifr.contentWindow) ifr.contentWindow.postMessage({ wbDoc: 'theme', docKey: ifr.dataset.docKey, theme: t }, '*');
        }, { id: 'e10', t: theme });
        await waitCond(f, t => document.documentElement.getAttribute('data-theme') === t, theme, 'e10 compare theme');
        const shellAfter = await f.locator('.wsv-canvas-shell.pdg-b.pdg-mod').evaluate(el => {
          const cs = getComputedStyle(el, '::after');
          return { content: cs.content, bg: cs.backgroundColor, shadow: cs.boxShadow, pe: cs.pointerEvents };
        });
        assert.notEqual(shellAfter.content, 'none', 'canvas compare overlay ::after present in ' + theme);
        assert.notEqual(shellAfter.bg, 'rgba(0, 0, 0, 0)', 'canvas compare wash non-transparent in ' + theme);
        assert.equal(shellAfter.pe, 'none', 'canvas compare overlay does not block interaction');
        await subPage.locator('#e10 .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }

      // 6. <v:deep> expand/collapse reflow + compare-mode wash on .wsv-deep-rail
      {
        const f = await applyThemeToFrame('e12');
        await waitCond(f, () => {
          const hits = [...document.querySelectorAll('.pdg-hit.mod')].filter(h => !h.hidden);
          const card = document.querySelector('.wsv-card.pdg-b.pdg-mod');
          if (hits.length !== 2 || !card) return false;
          const cr = card.getBoundingClientRect();
          return cr.height > 12 && hits.some(h => Math.abs(h.getBoundingClientRect().top - cr.top) <= 4);
        }, null, 'deep initial alignment');

        const collapsedCardTop = await f.locator('.wsv-card.pdg-b.pdg-mod').evaluate(el => el.getBoundingClientRect().top);
        await f.locator('.wsv-deep-trigger').click();
        await waitCond(f, baseTop => {
          const card = document.querySelector('.wsv-card.pdg-b.pdg-mod');
          const hits = [...document.querySelectorAll('.pdg-hit.mod')];
          if (!card || hits.length !== 2) return false;
          const cr = card.getBoundingClientRect();
          if (cr.top <= baseTop + 40) return false;
          return hits.some(h => Math.abs(h.getBoundingClientRect().top - cr.top) <= 4 && Math.abs(h.getBoundingClientRect().height - cr.height) <= 4);
        }, collapsedCardTop, 'deep expand reflows downstream hit');

        await f.locator('.wsv-deep-trigger').click();
        await waitCond(f, baseTop => {
          const card = document.querySelector('.wsv-card.pdg-b.pdg-mod');
          const hits = [...document.querySelectorAll('.pdg-hit.mod')];
          if (!card || hits.length !== 2) return false;
          const cr = card.getBoundingClientRect();
          if (Math.abs(cr.top - baseTop) > 4) return false;
          return hits.some(h => Math.abs(h.getBoundingClientRect().top - cr.top) <= 4 && Math.abs(h.getBoundingClientRect().height - cr.height) <= 4);
        }, collapsedCardTop, 'deep collapse reflows downstream hit');

        const trigBefore = await f.locator('.wsv-deep-rail.pdg-b.pdg-mod > .wsv-deep-trigger').evaluate(el => {
          const cs = getComputedStyle(el);
          return cs.backgroundColor + '|' + cs.boxShadow;
        });
        await compare(subPage, '#e12 .entry-panel', true);
        await f.locator('.pdg-diffview').waitFor();
        await subPage.evaluate(({ id, t }) => {
          const ifr = document.querySelector('#' + id + ' iframe.doc-frame');
          if (ifr && ifr.contentWindow) ifr.contentWindow.postMessage({ wbDoc: 'theme', docKey: ifr.dataset.docKey, theme: t }, '*');
        }, { id: 'e12', t: theme });
        await waitCond(f, t => document.documentElement.getAttribute('data-theme') === t, theme, 'e12 compare theme');
        const trigAfter = await f.locator('.wsv-deep-rail.pdg-b.pdg-mod > .wsv-deep-trigger').evaluate(el => {
          const cs = getComputedStyle(el);
          return cs.backgroundColor + '|' + cs.boxShadow;
        });
        assert.notEqual(trigAfter, trigBefore, 'deep rail compare wash visible in ' + theme);
        await subPage.locator('#e12 .pdg-off').click();
        await f.locator('.pdg-diffview').waitFor({ state: 'detached' });
      }

      // 7. Author-supplied data-wsv-diff spoof (both paired panel e14 and single-version panel e15)
      {
        const f14 = await applyThemeToFrame('e14');
        await waitHitMatches(f14, '.pdg-hit.mod', '.wsv-view > p.pdg-b.pdg-mod');
        assert.equal(await f14.locator('.pdg-hit').count(), 1);
        assert.equal(await f14.locator('.wsv-card.pdg-b').count(), 0, 'spoofed card not marked');
        assert.equal(await f14.locator('.wsv-mount [data-wsv-diff]').count(), 0, 'author data-wsv-diff stripped');

        const f15 = await applyThemeToFrame('e15');
        await f15.locator('.wsv-mount .wsv-card').waitFor();
        assert.equal(await f15.locator('.pdg-b, .pdg-hit').count(), 0, 'single-version spoofed view has zero marks');
        assert.equal(await f15.locator('.wsv-mount [data-wsv-diff]').count(), 0);
      }

      // 8. Root-residue whole-view div.wsv-mount mark (loc: "")
      {
        const f17 = await applyThemeToFrame('e17');
        await waitHitMatches(f17, '.pdg-hit.mod', '.wsv-mount.pdg-b.pdg-mod');
        assert.equal(await f17.locator('.pdg-hit').count(), 1);
        assert.equal(await f17.locator('.wsv-mount.pdg-b.pdg-mod').count(), 1);
      }

      assert.deepEqual(subErrors, [], 'zero pageerrors in ' + theme + ' subblock suite');
      await subPage.close();
    }
    // The dedicated framed route remains sandboxed and uses the same host
    // chip to enter comparison mode in its opaque-origin document.
    await page.goto(url + '/framed');
    await mountFrames(page);
    await waitMarks(page);
    assert.equal(await page.locator(latest + ' iframe').getAttribute('sandbox'), 'allow-scripts allow-popups allow-popups-to-escape-sandbox');
    await compare(page, panel, true);
    await frame(page).locator('.pdg-diffview .pdg-gone').waitFor();
    await page.locator(panel + ' .pdg-off').click();
    await frame(page).locator('.pdg-diffview').waitFor({ state: 'detached' });
    console.log('PASS: framed marks, no cross-origin overlays, compare mode, live replacement, and edge cases');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
