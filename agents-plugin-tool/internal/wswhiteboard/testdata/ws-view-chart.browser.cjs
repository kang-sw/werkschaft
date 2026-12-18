// <v:chart> Chromium acceptance (ws_view_chart_browser_test.go). One browser
// launch; every wait is condition-based and inherits Playwright's default
// timeout.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, chartAsset, shotsDir] = process.argv.slice(2);
const PURE_WHITE = /^(#fff|#ffffff|white|rgb\(255,\s*255,\s*255\))$/i;

// Next two rendering updates of a frame: a causal barrier for ResizeObserver
// delivery (observations are broadcast inside the rendering update).
const renderBarrier = f => f.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

(async () => {
  const browser = await chromium.launch({ headless: true, args: ['--disable-features=IsolateSandboxedIframes'] });
  const routed = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1100, height: 1000 }, reducedMotion: 'reduce' });
    // Any escape to an external host is recorded and aborted, never fetched.
    await context.route(/\.invalid\//, r => { routed.push(r.request().url()); return r.abort(); });

    async function open(name, opts = {}) {
      const page = await context.newPage();
      const log = { requests: [], errors: [], popups: [] };
      page.on('request', r => log.requests.push(r.url()));
      page.on('console', m => { if (m.type() === 'error') log.errors.push('console: ' + m.text()); });
      page.on('pageerror', e => log.errors.push('pageerror: ' + e.message));
      page.on('popup', p => log.popups.push(p));
      const q = new URLSearchParams({ w: String(opts.w || 760), theme: opts.theme || 'dark', csp: opts.csp ? '1' : '0' });
      await page.goto(base + '/' + name + '?' + q);
      await page.waitForFunction(() => window.frameMounted === true);
      const frameEl = page.locator('iframe#frame');
      const frame = await (await frameEl.elementHandle()).contentFrame();
      await frame.locator('.wsv-view').waitFor({ state: 'attached' });
      return { page, frame, frameEl, log };
    }

    // A marker from the same frame drains earlier postMessages, including when no report is expected.
    async function renderReports(page, frame) {
      await frame.evaluate(() => parent.postMessage({ chartReportsDone: true }, '*'));
      await page.waitForFunction(() => window.events.some(m => m?.chartReportsDone));
      return page.evaluate(() => window.events.filter(m => m?.wbDoc === 'render-error'));
    }

    async function chartMetrics(frame) {
      return frame.evaluate(() => {
        const union = rects => rects.reduce((u, r) => u ? { left: Math.min(u.left, r.left), top: Math.min(u.top, r.top), right: Math.max(u.right, r.right), bottom: Math.max(u.bottom, r.bottom) } : { left: r.left, top: r.top, right: r.right, bottom: r.bottom }, null);
        const attr = (svg, sel, name) => { const el = svg && svg.querySelector(sel); return el ? el.getAttribute(name) : null; };
        return [...document.querySelectorAll('.wsv-chart-shell')].map(shell => {
          const stage = shell.querySelector('.wsv-chart-stage');
          const svg = stage && stage.querySelector('svg');
          const legend = svg && svg.querySelector('.role-legend');
          return {
            title: (shell.querySelector('.wsv-chart-title') || {}).textContent || '',
            svg: !!svg, canvas: !!(stage && stage.querySelector('canvas')), err: !!shell.querySelector('.wsv-chart-err'),
            svgW: svg ? svg.getBoundingClientRect().width : 0, svgH: svg ? svg.getBoundingClientRect().height : 0,
            viewBox: svg ? svg.getAttribute('viewBox') : null,
            stageW: stage ? stage.clientWidth : 0, stageScroll: stage ? stage.scrollWidth : 0,
            shellRight: shell.getBoundingClientRect().right, vw: document.documentElement.clientWidth,
            docScroll: document.documentElement.scrollWidth,
            marks: svg ? union([...svg.querySelectorAll('.role-mark')].map(g => g.getBoundingClientRect())) : null,
            markItems: svg ? svg.querySelectorAll('.role-mark path, .role-mark line, .role-mark circle').length : 0,
            legend: legend ? (r => ({ left: r.left, top: r.top, right: r.right, bottom: r.bottom }))(legend.getBoundingClientRect()) : null,
            labelFill: attr(svg, '.role-axis-label text', 'fill'),
            titleFill: attr(svg, '.role-axis-title text', 'fill'),
            gridStroke: attr(svg, '.role-axis-grid line', 'stroke'),
            domainStroke: attr(svg, '.role-axis-domain line', 'stroke'),
            legendLabelFill: attr(svg, '.role-legend-label text', 'fill'),
          };
        });
      });
    }

    function assertNoOverflow(m, where) {
      for (const c of m) {
        assert(c.stageScroll <= c.stageW + 1, where + ' stage overflow ' + JSON.stringify(c));
        assert(c.svgW <= c.stageW + 1 && c.svgW >= c.stageW - 6, where + ' svg fills the stage ' + JSON.stringify(c));
        assert(c.shellRight <= c.vw + 0.5, where + ' bubble overflow ' + JSON.stringify(c));
        assert(c.docScroll <= c.vw + 1, where + ' document overflow ' + JSON.stringify(c));
      }
    }

    async function assertHarnessClean(t, where) {
      const s = await t.frame.evaluate(() => ({ csp: window.__csp, errors: window.__errors, stub: window.__evalStubHits, before: window.__wbVegaLiteLoadedBeforeStub, bridge: !!window.__wbVegaLite, errCards: [...document.querySelectorAll('.wsv-chart-err')].map(e => e.textContent) }));
      assert.deepEqual(s.csp, [], where + ' securitypolicyviolation events');
      assert.deepEqual(s.errors, [], where + ' frame errors');
      assert.deepEqual(s.stub, [], where + ' Function/eval stub hits');
      assert.equal(s.before, true, where + ' stubs installed after wb-vega-lite loaded');
      assert.equal(s.bridge, true, where + ' bridge published');
      assert.deepEqual(s.errCards, [], where + ' chart error cards');
      assert(!s.errCards.join(' ').includes('EvalError'));
      assert.deepEqual(t.log.errors, [], where + ' console errors');
    }

    async function policyOf(t) {
      const policy = await t.page.evaluate(() => ({ policy: window.harnessPolicy, injected: window.harnessInjected }));
      assert.equal(policy.injected, true, 'harness CSP and stub injected');
      assert.match(policy.policy, new RegExp('^script-src ' + base.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '(?: \'sha256-[^\']+\')*; connect-src \'none\'; object-src \'none\'$'));
      assert(!/unsafe-eval|'self'/.test(policy.policy), policy.policy);
      return policy.policy;
    }

    // 1. Wide (>= 700px) dark: crisp SVG for bar/line/layered, harness CSP clean.
    const wide = await open('charts', { w: 760, csp: true });
    console.log('POLICY', await policyOf(wide));
    await wide.frame.locator('.wsv-chart-stage svg').nth(2).waitFor();
    await renderBarrier(wide.frame);
    let m = await chartMetrics(wide.frame);
    console.log('WIDE_DARK', JSON.stringify(m));
    assert.deepEqual(m.map(c => c.title), ['Latency by phase', 'Daily p50', 'p50 vs p95']);
    for (const c of m) {
      assert(c.svg && !c.canvas && !c.err, 'vector SVG renderer ' + JSON.stringify(c));
      assert(c.stageW >= 680, 'wide stage ' + c.stageW);
      assert(c.markItems > 0 && c.viewBox, 'marks and viewBox ' + JSON.stringify(c));
      assert(c.labelFill && !PURE_WHITE.test(c.labelFill), 'dark axis label ink ' + c.labelFill);
      assert(c.titleFill && !PURE_WHITE.test(c.titleFill), 'dark axis title ink ' + c.titleFill);
    }
    assert.equal(await wide.frame.locator('.wsv-chart-shell').nth(0).locator('.role-mark path').count(), 4, 'four bars');
    assert(m[2].legend && m[2].legend.left >= m[2].marks.right - 1, 'wide legend sits right of the plot ' + JSON.stringify(m[2]));
    assertNoOverflow(m, 'wide');
    await assertHarnessClean(wide, 'wide dark');
    const dark = m;
    if (shotsDir) { fs.mkdirSync(shotsDir, { recursive: true }); await wide.frameEl.screenshot({ path: path.join(shotsDir, 'chart-dark-760.png') }); }

    // 2. Live dark -> light -> dark theme toggle re-renders ink/grid/axis colors.
    await wide.page.evaluate(() => switchTheme('light'));
    await wide.frame.waitForFunction(prev => {
      const shells = [...document.querySelectorAll('.wsv-chart-shell')];
      return shells.length === 3 && shells.every((s, i) => { const t = s.querySelector('.role-axis-label text'); return t && t.getAttribute('fill') !== prev[i]; });
    }, dark.map(c => c.labelFill));
    await renderBarrier(wide.frame);
    m = await chartMetrics(wide.frame);
    console.log('WIDE_LIGHT', JSON.stringify(m));
    for (let i = 0; i < m.length; i++) {
      assert(m[i].svg && !m[i].err);
      assert.notEqual(m[i].labelFill, dark[i].labelFill, 'label ink follows theme');
      assert.notEqual(m[i].titleFill, dark[i].titleFill, 'title ink follows theme');
      assert.notEqual(m[i].gridStroke, dark[i].gridStroke, 'grid follows theme');
      assert.notEqual(m[i].domainStroke, dark[i].domainStroke, 'domain follows theme');
    }
    assert.notEqual(m[2].legendLabelFill, dark[2].legendLabelFill, 'legend ink follows theme');
    assertNoOverflow(m, 'wide light');
    if (shotsDir) await wide.frameEl.screenshot({ path: path.join(shotsDir, 'chart-light-760.png') });
    const light = m;
    await wide.page.evaluate(() => switchTheme('dark'));
    await wide.frame.waitForFunction(prev => [...document.querySelectorAll('.wsv-chart-shell .role-axis-label text')].length > 0 &&
      [...document.querySelectorAll('.wsv-chart-shell')].every((s, i) => { const t = s.querySelector('.role-axis-label text'); return t && t.getAttribute('fill') === prev[i]; }), dark.map(c => c.labelFill));
    await assertHarnessClean(wide, 'theme toggle');
    console.log('THEME', JSON.stringify({ dark: { label: dark[0].labelFill, grid: dark[0].gridStroke, domain: dark[0].domainStroke }, light: { label: light[0].labelFill, grid: light[0].gridStroke, domain: light[0].domainStroke } }));

    // 3. Positive control: the harness CSP is live in this very frame.
    await wide.page.evaluate(() => document.getElementById('frame').contentWindow.postMessage({ chartHarnessProbe: 1 }, '*'));
    await wide.frame.waitForFunction(() => window.__probe && window.__csp.some(v => /^script-src/.test(v.d) && v.b === 'eval') && window.__csp.some(v => /^connect-src/.test(v.d)));
    const probe = await wide.frame.evaluate(() => ({ probe: window.__probe, csp: window.__csp }));
    console.log('CSP_CONTROL', JSON.stringify(probe));
    assert.deepEqual(probe.probe, { eval: 'EvalError', connect: 'TypeError' });
    assert(!wide.log.requests.some(u => u.includes('/__csp-probe')), 'blocked connect never reached the network');
    await wide.page.close();

    // 4. Compact Messenger width (300px): no overflow, bottom legend, CSP clean.
    for (const w of [300, 340]) {
      const compact = await open('charts', { w, csp: true });
      await compact.frame.locator('.wsv-chart-stage svg').nth(2).waitFor();
      await renderBarrier(compact.frame);
      m = await chartMetrics(compact.frame);
      console.log('COMPACT_' + w, JSON.stringify(m));
      for (const c of m) {
        assert(c.svg && !c.canvas && !c.err);
        assert(c.stageW < 400 && c.stageW > 200, 'compact stage ' + c.stageW);
      }
      assert(m[2].legend && m[2].legend.top >= m[2].marks.bottom - 1, 'compact legend below the plot ' + JSON.stringify(m[2]));
      assertNoOverflow(m, 'compact ' + w);
      await assertHarnessClean(compact, 'compact ' + w);
      if (shotsDir && w === 300) await compact.frameEl.screenshot({ path: path.join(shotsDir, 'chart-compact-300.png') });
      await compact.page.close();
    }

    // 5. Malformed JSON, data.url and an <input type=image onerror> bind: error
    //    cards, zero outbound requests (production-like frame without the
    //    harness CSP, so a leak would show).
    const bad = await open('bad', { w: 760 });
    await bad.frame.locator('.wsv-chart-err').nth(2).waitFor();
    await renderBarrier(bad.frame);
    const badState = await bad.frame.evaluate(() => ({ reasons: [...document.querySelectorAll('.wsv-chart-err-reason')].map(e => e.textContent), svgs: document.querySelectorAll('.wsv-chart-stage svg').length, details: document.querySelectorAll('.wsv-chart-err details').length, inputs: document.querySelectorAll('input').length, pwned: window.__pwned }));
    console.log('BAD', JSON.stringify(badState));
    assert.equal(badState.reasons.length, 3);
    assert.equal(badState.svgs, 0);
    assert.equal(badState.details, 3, 'raw spec preview');
    assert.match(badState.reasons[1], /url/i);
    assert.match(badState.reasons[2], /bind input type "image"/);
    assert.equal(badState.inputs, 0, 'no bind inputs');
    assert.equal(badState.pwned, undefined, 'bind handler never ran');
    const docKey = await bad.frame.locator('meta[name="wb-doc-key"]').evaluate(meta => meta.content);
    assert.match(docKey, /^entry:e[1-9][0-9]*$/);
    const report = { wbDoc: 'render-error', docKey, kind: 'chart', view: 1 };
    assert.deepEqual(await renderReports(bad.page, bad.frame), [
      { ...report, chart: 1, error: 'invalid JSON' },
      { ...report, chart: 2, error: badState.reasons[1] },
      { ...report, chart: 3, error: badState.reasons[2] }
    ], 'one report per chart, without JSON previews or stacks');
    const srcdoc = await bad.page.evaluate(() => window.frameSrcdoc);
    const own = new Set([...srcdoc.matchAll(/(?:src|href)="([^"]+)"/g)].map(x => new URL(x[1], base + '/').href));
    assert([...own].some(u => u.includes(chartAsset)), 'chart frame loads its bundle');
    const stray = bad.log.requests.filter(u => !own.has(u) && !u.startsWith(base + '/bad?'));
    assert.deepEqual(stray, [], 'requests beyond the frame\'s own assets');
    assert.deepEqual(bad.log.errors, [], 'bad spec console errors');
    await bad.page.close();

    // Vega can log an invalid axis format while fulfilling runAsync.
    const axis = await open('axis');
    const shells = axis.frame.locator('.wsv-chart-shell');
    const bars = shells.nth(0).locator('.wsv-chart-stage svg .role-mark path');
    const fallback = shells.nth(1).locator('.wsv-chart-err-reason');
    await bars.nth(1).waitFor();
    await fallback.waitFor();
    await renderBarrier(axis.frame);
    const axisKey = await axis.frame.locator('meta[name="wb-doc-key"]').evaluate(meta => meta.content);
    assert.match(axisKey, /^entry:e[1-9][0-9]*$/);
    const reason = 'render failed: invalid format: #,##0.00';
    assert.deepEqual(await renderReports(axis.page, axis.frame), [
      { wbDoc: 'render-error', docKey: axisKey, kind: 'chart', view: 1, chart: 2, error: reason }
    ], 'only the failed chart reports a single bounded diagnostic');
    assert.equal(await fallback.textContent(), reason);
    assert.equal(await shells.nth(1).locator('.wsv-chart-stage svg').count(), 0);
    assert.equal(await bars.count(), 2, 'valid .2f sibling draws both bars');
    assert.equal(await shells.nth(0).locator('.wsv-chart-err').count(), 0);
    await axis.page.close();

    // Currency in the article must not consume markup through the chart's "$schema" key.
    const currency = await open('currency', { csp: true });
    const article = currency.frame.locator('article.wsv-art-root');
    await article.locator('.wsv-chart-stage svg .role-mark path').nth(3).waitFor();
    assert.equal(await article.locator('.wsv-em').textContent(), '$1.26');
    assert.equal(await article.locator('.wsv-metric-value').textContent(), '$0.268');
    assert.equal(await article.locator('.ws-math, .katex').count(), 0);
    assert.equal(await article.locator('.wsv-chart-title').textContent(), 'Spend');
    assert.deepEqual(await renderReports(currency.page, currency.frame), []);
    await assertHarnessClean(currency, 'currency article');
    await currency.page.close();

    // 6. Field-bound javascript: href refused by loader.sanitize; the safe
    //    sibling proves the click -> sanitize -> open path is wired.
    const href = await open('href', { w: 760 });
    await href.frame.locator('.wsv-chart-stage svg .role-mark path').nth(1).waitFor();
    await renderBarrier(href.frame);
    const labels = await href.frame.locator('.wsv-chart-stage svg .role-mark path').evaluateAll(ps => ps.map(p => p.getAttribute('aria-label') || ''));
    console.log('HREF_MARKS', JSON.stringify(labels));
    const evil = labels.findIndex(l => /evil/.test(l)), safe = labels.findIndex(l => /safe/.test(l));
    assert(evil >= 0 && safe >= 0, 'bars identified by aria-label');
    await href.frame.locator('.wsv-chart-stage svg .role-mark path').nth(evil).click();
    // The safe link's popup request is the causal barrier for the earlier click:
    // both clicks resolve through the same loader.sanitize promise chain.
    const safeRequest = context.waitForEvent('request', { predicate: r => r.url().includes('chart-href.invalid/ok') });
    await href.frame.locator('.wsv-chart-stage svg .role-mark path').nth(safe).click();
    await safeRequest;
    const after = await href.frame.evaluate(() => ({ pwned: window.__pwned, url: location.href }));
    console.log('HREF', JSON.stringify({ after, routed, popups: href.log.popups.map(p => p.url()) }));
    assert.equal(after.pwned, undefined, 'javascript: never executed');
    assert.equal(after.url, 'about:srcdoc', 'frame never navigated');
    assert.equal(await href.page.evaluate(() => window.__pwned), undefined);
    assert(routed.every(u => u.includes('chart-href.invalid/ok')), 'only the safe href opened ' + JSON.stringify(routed));
    for (const p of href.log.popups) assert(!/^javascript:/i.test(p.url()), 'no javascript: popup');
    assert.deepEqual(href.log.errors.filter(e => !/chart-href\.invalid/.test(e)), [], 'href console errors');
    await href.page.close();

    // 7. Chart inside an initially display:none tab panel: no render until shown.
    const hidden = await open('hidden', { w: 760, csp: true });
    await hidden.frame.locator('.wsv-chart-shell').waitFor({ state: 'attached' });
    await renderBarrier(hidden.frame);
    await renderBarrier(hidden.frame);
    const before = await hidden.frame.evaluate(() => { const s = document.querySelector('.wsv-chart-stage'); return { children: s.childElementCount, svg: !!s.querySelector('svg'), width: s.clientWidth, panelHidden: !!s.closest('[hidden]') }; });
    console.log('HIDDEN_BEFORE', JSON.stringify(before));
    assert.deepEqual(before, { children: 0, svg: false, width: 0, panelHidden: true });
    await hidden.frame.locator('[role=tab]', { hasText: 'Chart' }).click();
    await hidden.frame.locator('.wsv-chart-stage svg').waitFor();
    m = await chartMetrics(hidden.frame);
    assert(m[0].svg && m[0].stageW >= 600, 'renders once shown ' + JSON.stringify(m[0]));
    assertNoOverflow(m, 'hidden reveal');
    await assertHarnessClean(hidden, 'hidden');
    await hidden.page.close();

    // 8. Non-chart <ws:view> frames never request the chart bundle.
    const plain = await open('plain', { w: 760 });
    await plain.frame.locator('.wsv-view .wsv-card, .wsv-view [class*=card]').first().waitFor();
    await renderBarrier(plain.frame);
    assert(!(await plain.page.evaluate(() => window.frameSrcdoc)).includes('wb-vega-lite-'));
    assert.deepEqual(plain.log.requests.filter(u => /wb-vega-lite-/.test(u)), [], 'non-chart frame chart bundle requests');
    assert.equal(await plain.frame.evaluate(() => typeof window.__wbVegaLite), 'undefined');
    assert.deepEqual(plain.log.errors, []);
    await plain.page.close();

    // 9. Remote Chat: collapsed <details> fallback under VIEW_FRAME_CSP.
    const rpage = await context.newPage();
    const rlog = { requests: [], errors: [] };
    rpage.on('request', r => rlog.requests.push(r.url()));
    rpage.on('console', msg => { if (msg.type() === 'error') rlog.errors.push(msg.text()); });
    rpage.on('pageerror', e => rlog.errors.push(e.message));
    await rpage.goto(base + '/remote');
    await rpage.waitForFunction(() => window.frameMounted === true);
    const rcsp = await rpage.evaluate(() => window.remoteCSP);
    assert.equal(rcsp, "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'");
    const rsrcdoc = await rpage.locator('#frame').getAttribute('srcdoc');
    assert(rsrcdoc.includes('<meta http-equiv="Content-Security-Policy" content="' + rcsp + '">'), 'frame carries VIEW_FRAME_CSP');
    assert(!/<script[^>]+src=/i.test(rsrcdoc), 'no external scripts in Remote Chat frames');
    const rframe = await (await rpage.locator('#frame').elementHandle()).contentFrame();
    await rframe.locator('.wsv-view details').waitFor({ state: 'attached' });
    const rstate = await rframe.evaluate(() => {
      const d = document.querySelector('.wsv-view details');
      return { open: d.open, summary: d.querySelector('summary').textContent, note: (d.querySelector('.wsv-muted') || {}).textContent, code: (d.querySelector('pre code') || {}).textContent, shells: document.querySelectorAll('.wsv-chart-shell').length, stages: document.querySelectorAll('.wsv-chart-stage').length, bridge: typeof window.__wbVegaLite };
    });
    console.log('REMOTE', JSON.stringify(Object.assign({}, rstate, { code: rstate.code && rstate.code.slice(0, 60) })));
    assert.equal(rstate.open, false, 'collapsed');
    assert.match(rstate.summary, /Latency by phase/);
    assert.match(rstate.summary, /Fallback/);
    assert.match(rstate.note, /Vega-Lite spec/);
    const spec = JSON.parse(rstate.code);
    assert.equal(spec.mark, 'bar');
    assert.equal(spec.data.values.length, 4);
    assert.equal(rstate.shells, 0);
    assert.equal(rstate.stages, 0);
    assert.equal(rstate.bridge, 'undefined');
    assert.equal(await rframe.locator('meta[name="wb-doc-key"]').count(), 0);
    assert.deepEqual(await renderReports(rpage, rframe), [], 'Remote Chat fallback stays local');
    assert.deepEqual(rlog.requests.filter(u => !u.startsWith(base + '/remote') && !u.startsWith(base + '/__remote-chat.mjs')), [], 'Remote Chat requests');
    assert.deepEqual(rlog.errors, [], 'Remote Chat console errors');
    await rpage.close();

    // Optional high-DPI screenshots for the visual check (not assertions).
    if (shotsDir) {
      const hi = await browser.newContext({ viewport: { width: 1100, height: 1000 }, deviceScaleFactor: 2, reducedMotion: 'reduce' });
      for (const [file, q] of [['chart-dark-760@2x.png', 'w=760&theme=dark'], ['chart-light-760@2x.png', 'w=760&theme=light'], ['chart-compact-300@2x.png', 'w=300&theme=dark'], ['chart-compact-300-light@2x.png', 'w=300&theme=light']]) {
        const p = await hi.newPage();
        await p.goto(base + '/charts?' + q);
        await p.waitForFunction(() => window.frameMounted === true);
        const f = await (await p.locator('iframe#frame').elementHandle()).contentFrame();
        await f.locator('.wsv-chart-stage svg').nth(2).waitFor();
        await renderBarrier(f);
        await p.locator('iframe#frame').screenshot({ path: path.join(shotsDir, file) });
        await p.close();
      }
      await hi.close();
    }
    console.log('CHART_BROWSER passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
