import fs from 'node:fs';
import path from 'node:path';
import { createHash } from 'node:crypto';

export function createOverviewFocus({ overviewReady, waitQuiet, capture, qa, log, setOverviewFace, assert, ovDone, run, REPO, loadPlaywright, BROWSERS, openBoard }) {
async function scenarioRecapJitter(ctx) {
  const { page, tab, kind } = await overviewReady(ctx, { seed: false });
  if (ctx.args.theme) await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, ctx.args.theme);
  const key = 'LOGCHAIN';
  // Use renderer-produced agent recap and history markup. Only the text changes
  // in browser-local stream events; the server and disclosure logic stay intact.
  const base = await page.evaluate(() => __bh.baseBoard());
  await page.evaluate(({ html, key }) => {
    const t = document.createElement('template'); t.innerHTML = html;
    const n = t.content.querySelector(`section.topic[data-topic="${key}"]`);
    if (!n?.querySelector('.tsub > .trecap .rtext')) throw new Error('serve --history-entries 60 is required');
    __bh.recapLong = 'Long recap with enough wrapped text to exceed four lines, retained in the hover title. '.repeat(30);
    const text = n.querySelector('.rtext'); text.textContent = text.title = __bh.recapLong;
    n.dataset.th = 'recap-seed';
    __bh.ovRegion(t.innerHTML);
  }, { html: base.html, key });
  await waitQuiet(page);
  await page.evaluate((key) => {
    const n = document.querySelector(`section.topic[data-topic="${key}"]`);
    WsCards.move(n, { pin: true, index: 0 });
    // The target's folded log is short; real body topics below it make the
    // pinned column overflow so scroll/stick assertions cannot pass vacuously.
    for (const [index, topic] of ['T18', 'T17'].entries()) {
      const tail = document.querySelector(`section.topic[data-topic="${topic}"]`);
      if (!tail) throw new Error('serve --topics 18 is required');
      WsCards.move(tail, { pin: true, index: index + 1 });
    }
  }, key);
  await waitQuiet(page);
  await page.evaluate((key) => {
    const n = document.querySelector(`section.topic[data-topic="${key}"]`);
    __bh.focus = n;
    __bh.scroller().scrollTop = 0;
  }, key);
  await waitQuiet(page);
  await capture(ctx, tab, kind + '-recap-unstuck');
  const result = await page.evaluate(async (key) => {
    const bh = __bh, samples = [], updates = [], started = performance.now(), s = bh.scroller();
    const find = () => document.querySelector(`section.topic[data-topic="${key}"]`);
    const sample = (phase) => {
      const n = find(), head = n.querySelector('.tophead'), slot = n.querySelector('.tsub > .trecap');
      samples.push({ t: performance.now() - started, phase, scroll: s.scrollTop,
        // Wide pins have CSS-only sticky heads (no rail/wb-stuck class).
        stuck: head.getBoundingClientRect().top > n.getBoundingClientRect().top + 1,
        slot: slot.getBoundingClientRect().height,
        head: head.getBoundingClientRect().height, topic: n.getBoundingClientRect().height,
        line: parseFloat(getComputedStyle(slot).lineHeight), clamp: getComputedStyle(slot).webkitLineClamp,
        title: slot.querySelector('.rtext').title.length,
        fill: getComputedStyle(slot).backgroundColor });
    };
    const update = (index) => {
      const t = document.createElement('template'); t.innerHTML = bh.board.html;
      const n = t.content.querySelector(`section.topic[data-topic="${key}"]`), text = n.querySelector('.rtext');
      text.textContent = text.title = index % 2 ? bh.recapLong : 'Short recap.';
      n.dataset.th = 'recap-update-' + index;
      bh.ovRegion(t.innerHTML); updates.push(index);
    };
    sample('baseline');
    await new Promise((resolve) => {
      let next = 0;
      function tick() {
        const elapsed = performance.now() - started;
        // Exercise both stick transitions without reaching the topic's end.
        s.scrollTop = elapsed < 300 ? 0 : elapsed < 1500 ? 120 : elapsed < 1900 ? 0 : 120;
        if (next < 4 && elapsed >= 550 + next * 650) update(next++);
        sample('raf');
        if (elapsed >= 3300) resolve(); else requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    });
    // Content updates may change height; only equal-content sticky transitions
    // must remain stable. Compare short and long recaps independently.
    const groups = [...new Set(samples.map(r => r.title))].map(title => samples.filter(r => r.title === title));
    const delta = name => Math.max(...groups.map(rows => Math.max(...rows.map(r => r[name])) - Math.min(...rows.map(r => r[name]))));
    return { samples, updates, delta: { slot: delta('slot'), head: delta('head'), topic: delta('topic') },
      stuck: samples.filter((r) => r.stuck).length, unstuck: samples.filter((r) => !r.stuck).length,
      pincol: document.documentElement.hasAttribute('data-pincol'), scroller: s.id || s.tagName, viewHeight: s.clientHeight };
  }, key);
  await capture(ctx, tab, kind + '-recap-stuck', result);
  qa(ctx.width >= 1600 ? result.pincol && result.scroller === 'bpins' : !result.pincol && result.scroller === 'bcol', 'uses the responsive adapter pinned layout', result.scroller);
  qa(result.samples.every((r) => result.viewHeight >= r.head), 'pinned viewport can display the full recap/header', { viewHeight: result.viewHeight, head: result.samples[0].head });
  qa(result.stuck > 0 && result.unstuck > 0 && result.updates.length === 4 && new Set(result.samples.map((r) => r.title)).size === 2,
    'samples stuck/unstuck states and four live region updates with short/long recap text', { stuck: result.stuck, unstuck: result.unstuck, updates: result.updates });
  qa(result.samples.every((r) => r.clamp === '4' && Math.abs(r.slot - (r.title === 'Short recap.'.length ? 1 : 4) * r.line) <= 1), 'short recap shrinks to one line; long recap caps at four');
  qa(result.samples.every(r => r.fill === 'rgba(0, 0, 0, 0)'), 'header recap has no highlight background');
  qa(Object.values(result.delta).every((d) => d <= 1), 'same-content recap/header/topic has no sticky jitter above 1px', result.delta);
  log('recap jitter max deltas (px): ' + JSON.stringify(result.delta));
}

async function scenarioOverviewFocus(ctx) {
  const { page, tab, kind } = await overviewReady(ctx);
  await setOverviewFace(page, ctx.args['face-width']);
  const evidence = { kind, width: ctx.width, faceWidth: ctx.args['face-width'] || 'natural', modes: [] };
  try {
    for (const mode of ['reduce', 'no-preference']) {
      await tab.emulateMedia({ reducedMotion: mode });
      await page.focus('.board-overview');
      await page.evaluate(() => {
        const n = __bh.section('T18');
        if (!n) throw new Error('focus fixture requires real T18 topic');
        const s = __bh.ovScroller(n), v = __bh.ovViewport(s);
        s.scrollTop += n.getBoundingClientRect().top - v.top + 36;
      });
      await waitQuiet(page);
      const before = await page.evaluate(() => __bh.ovState());
      assert(before.key === 'topic:T18', 'focus fixture must begin at the genuine T18 reading anchor');
      const run = { mode, before, keys: [] }; evidence.modes.push(run);
      await tab.keyboard.press('Enter'); await ovDone(page, true);
      run.entry = await page.evaluate(() => __bh.ovHeadState());
      qa(run.entry.key === before.key && run.entry.focused && run.entry.exposed && run.entry.ownsCenter,
        mode + ' real Overview entry exposes the focused title head below face/host', run.entry);
      run.saved = await page.evaluate(() => JSON.parse(sessionStorage.getItem('ws.dashboard.overview.' + document.documentElement.dataset.rid)));
      qa(Math.abs(run.saved.offset - (before.y - before.top)) <= 1, mode + ' entry preserves the original return offset');
      for (const key of ['ArrowUp', 'ArrowDown', 'ArrowUp', 'ArrowDown', 'ArrowDown', 'ArrowUp']) {
        const expected = await page.evaluate((key) => {
          const list = __bh.ovItems().filter((n) => __bh.board_().contains(n)), i = list.indexOf(document.activeElement);
          return __bh.ovId(list[Math.max(0, Math.min(list.length - 1, i + (key === 'ArrowDown' ? 1 : -1)))]);
        }, key);
        await tab.keyboard.press(key);
        await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => setTimeout(done, 0))));
        const state = await page.evaluate(() => ({ ...__bh.ovHeadState(), active: WsOverview.active(), floating: document.querySelector('.board-toolbar').hasAttribute('data-floating') }));
        run.keys.push({ key, expected, ...state });
        qa(state.key === expected && state.focused && state.active && state.floating && state.exposed && state.ownsCenter,
          mode + ' ' + key + ' exposes the exact focused title head, not the full-item center', state);
      }
      await tab.keyboard.press('Escape'); await ovDone(page, false); await waitQuiet(page);
      run.restored = await page.evaluate((key) => {
        const n = __bh.ovFind(key), s = __bh.ovScroller(n), v = __bh.ovViewport(s);
        return { key: __bh.ovId(n), offset: n.getBoundingClientRect().top - v.top, state: __bh.ovState() };
      }, before.key);
      qa(run.restored.key === before.key && Math.abs(run.restored.offset - (before.y - before.top)) <= 1 && run.restored.state.storage === before.storage,
        mode + ' Escape restores original reading identity/offset and card storage', run.restored);
      await capture(ctx, tab, kind + '-focus-' + mode, run);
    }
  } finally {
    await capture(ctx, tab, kind + '-focus-result', evidence);
    if (ctx.closeTab) await tab.close();
  }
}

// One explicitly allocated heavy-job slot: one Node/Chromium process, serial
// contexts only. No subprocess browser runner, build or broad suite is started.
async function scenarioOverviewFinal(ctx) {
  const dir = path.resolve(ctx.args['capture-dir']); fs.mkdirSync(dir, { recursive: true });
  const sources = ['wsdashboard/assets/cards.js', 'wsdashboard/assets/dashboard.css', 'wsdashboard/assets/overview.js', 'wsdashboard/assets/terminal.js', 'wswhiteboard/assets/rail.js'];
  const urls = { adapter: ctx.args.url, board: ctx.args['other-url'] };
  assert(urls.board, 'overview-final requires --other-url document-scroller fixture');
  const manifest = { candidate: '8a295b2b825cd65af372cfae004659e0aa454fbc', coverage: [], focus: [], owner: [], browserInstances: 1 };
  const save = () => fs.writeFileSync(path.join(dir, 'FINAL8a295-manifest.json'), JSON.stringify(manifest, null, 2));
  try {
    // Fetch/byte-match before Chromium launch. A stale daemon fails rather
    // than quietly rebuilding or switching any runtime under this slot.
    for (const [kind, url] of Object.entries(urls)) {
      const target = new URL(url); target.searchParams.set('frame', '1');
      const html = await (await fetch(target)).text(), hashes = {};
      for (const f of sources) {
        const relative = 'agents-plugin-tool/internal/' + f, ref = f.endsWith('/overview.js') ? manifest.candidate : '1975e3be465d3bde667529b5bc0af497e8fdf3bf';
        const expected = run('git', ['show', ref + ':' + relative], { cwd: REPO });
        assert(html.includes(expected), 'served source prerequisite mismatch (no build authorized): ' + kind + ' ' + relative);
        hashes[relative] = { ref, sha256: createHash('sha256').update(expected).digest('hex') };
      }
      manifest.coverage.push({ kind, url: target.href, hashes });
    }
    save(); log('SOURCE PREFLIGHT PASS: ' + JSON.stringify(manifest.coverage));
    const { chromium } = await loadPlaywright(), browser = await chromium.launch({ headless: true }); BROWSERS.push(browser);
    for (const [kind, url] of Object.entries(urls)) for (const face of [null, 330]) {
      const name = `FINAL8a295-focus-${kind}-${face ? 'wrap330' : 'normal'}`;
      const sub = { ...ctx, browser, closeTab: true, width: 800, errors: [], args: { ...ctx.args, _: ['FINAL8a295-focus'], url, 'face-width': face, 'capture-dir': path.join(dir, name) } };
      manifest.phase = name; save();
      await scenarioOverviewFocus(sub);
      assert(!sub.errors.length, name + ' page errors: ' + sub.errors.join(' | '));
      manifest.focus.push({ name, kind, width: 800, face, modes: ['reduce', 'no-preference'], verdict: 'pass' }); save();
    }
    for (const [kind, candidateURL] of Object.entries(urls)) for (const width of [1280, 800, 320]) for (const revision of ['baseline', 'candidate']) {
      const url = revision === 'baseline' ? ctx.args['baseline-base'] + new URL(candidateURL).pathname : candidateURL;
      const sub = { ...ctx, browser, width, language: 'ko', errors: [], args: { ...ctx.args, url } };
      manifest.phase = `FINAL8a295-owner-${kind}-${width}-${revision}`; save();
      const { page, tab } = await openBoard(sub);
      try {
        const checks = page.locator('#r-board .ckrow[data-id] label.ck > input');
        await page.waitForFunction(() => document.querySelectorAll('#r-board .ckrow[data-id] label.ck > input').length >= 3);
        for (let i = 0; i < 3; i++) await checks.nth(i).check();
        const controls = await checks.evaluateAll((ns) => ns.slice(0, 3).map((n) => ({ id: n.closest('[data-id]').dataset.id, checked: n.checked, topic: n.closest('[data-topic]').dataset.topic })));
        assert(controls.every((n) => n.checked), 'owner capture must use genuinely checked production inputs');
        for (const state of ['top', 'floating']) {
          await page.evaluate((state) => {
            const bh = __bh, s = bh.scroller();
            if (state === 'top') s.scrollTop = 0;
            else {
              const rows = [...document.querySelectorAll('#r-board .ckrow[data-id]')].filter((n) => n.querySelector('label.ck > input')?.checked);
              s.scrollTop += Math.max(...rows.map((n) => n.getBoundingClientRect().bottom)) - bh.viewTop(s) + 200;
            }
          }, state);
          await waitQuiet(page);
          await page.waitForFunction(() => [...document.querySelectorAll('.oq-seg.ans')].some((n) => n.getClientRects().length && /응답/.test(n.textContent) && n.querySelector('.n')?.textContent.trim() === '3'));
          const metrics = await page.evaluate(() => {
            const bar = document.querySelector('.board-toolbar'), face = bar.querySelector('.board-toolbar-face') || bar, f = face.getBoundingClientRect();
            const badges = [...document.querySelectorAll('.oq-seg.ans')].filter((n) => n.getClientRects().length && /응답/.test(n.textContent)).map((n) => {
              const r = n.getBoundingClientRect();
              return { text: n.textContent, edge: n.closest('.oq-wrap').className, rect: r.toJSON(), overlap: { width: Math.max(0, Math.min(f.right, r.right) - Math.max(f.left, r.left)), height: Math.max(0, Math.min(f.bottom, r.bottom) - Math.max(f.top, r.top)) },
                owned: [.25, .5, .75].map((x) => !!document.elementFromPoint(r.left + r.width * x, (r.top + r.bottom) / 2)?.closest('.oq-seg.ans')) };
            });
            return { face: f.toJSON(), slot: bar.getBoundingClientRect().toJSON(), floating: bar.hasAttribute('data-floating'), badges };
          });
          assert(metrics.badges.length && metrics.badges.every((b) => (!b.overlap.width || !b.overlap.height) && b.owned.every(Boolean)), 'owner badge collision/ownership: ' + JSON.stringify(metrics));
          assert(!sub.errors.length, 'owner page errors: ' + sub.errors.join(' | '));
          const stem = `FINAL8a295-owner-${kind}-${width}-${revision}-${state}`;
          const row = { stem, kind, width, revision, state, controls, metrics, errors: sub.errors, capture: path.join(dir, stem + '.png') };
          await tab.screenshot({ path: row.capture }); fs.writeFileSync(path.join(dir, stem + '.json'), JSON.stringify(row, null, 2));
          manifest.owner.push(row); save(); log('OWNER PASS: ' + JSON.stringify({ stem, face: metrics.face, badges: metrics.badges }));
        }
      } finally { await tab.close(); }
    }
    manifest.verdict = 'pass'; delete manifest.phase; save();
  } catch (e) { manifest.verdict = 'fail'; manifest.failure = e.message; save(); throw e; }
}

return { scenarioRecapJitter, scenarioOverviewFocus, scenarioOverviewFinal };
}
