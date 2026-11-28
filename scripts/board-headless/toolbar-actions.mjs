export function createToolbarActions({ overviewReady, qa, compactToolbar, waitQuiet, ovAt, capture, readWebPopover, assertWebContainment }) {
async function scenarioToolbar(ctx) {
  const { page, tab, kind, browser } = await overviewReady(ctx);
  const first = await page.evaluate(() => {
    const b = __bh.board_(), t = b.querySelector('.board-toolbar');
    return { first: b.firstElementChild === t, next: t.nextElementSibling.id, rail: t.hasAttribute('data-rail'), card: t.hasAttribute('data-card'), pos: getComputedStyle(t).position,
      terminal: !!document.querySelector('.tnew'), capable: document.documentElement.hasAttribute('data-term'), files: !!document.querySelector('.board-files'), pane: !!document.querySelector('.fpane'),
      order: [...t.querySelectorAll('button.board-action')].map((n) => n.className), old: !!document.querySelector('#tslot,.tslot.tfix,.composer .tnew'),
      labels: [...t.querySelectorAll('.board-label')].map((n) => ({ overview: !!n.closest('.board-overview'), shown: getComputedStyle(n).display !== 'none' })),
      width: t.clientWidth, hint: getComputedStyle(t.querySelector('kbd')).display };
  });
  qa(first.first && (!first.capable || first.terminal) && first.terminal === first.capable && first.files === first.pane && !first.old && !first.rail && !first.card && first.pos === 'sticky', 'toolbar is first, non-card/non-rail/sticky, with capability-gated actions', first);
  if (ctx.width < 1600) qa(first.next === 'bpins', 'normal-width pin list follows toolbar');
  const expected = ['board-overview', ...(first.terminal ? ['tnew'] : []), ...(first.order.some((s) => /wnew/.test(s)) ? ['wnew'] : []), 'board-search', ...(first.files ? ['board-files'] : [])];
  qa(first.order.length === expected.length && expected.every((s, i) => first.order[i].includes(s)), 'toolbar action order', first.order);
  qa(first.labels.every((x) => x.shown === (x.overview || first.width > 540)) && (first.width > 540 || first.hint === 'none'), 'label collapse keys on toolbar width, preserving Overview', first);
  await compactToolbar(ctx, { page, tab, kind });
  if (first.files) {
    // File responses are browser-local fixtures; no host files or native
    // actions are opened. Exercise the mounted explorer, not a replacement.
    await tab.route('**/fs/**', async (route) => {
      const u = new URL(route.request().url()), op = u.pathname.split('/').pop();
      let body;
      if (op === 'list') {
        const dir = u.searchParams.get('dir') || '';
        body = { root: '/fixture', name: 'fixture', session: true, abs: '/fixture' + (dir ? '/' + dir : ''), sep: '/',
          entries: dir ? [{ name: 'main.go' }] : [{ name: 'src', dir: true }, ...Array.from({ length: 100 }, (_, i) => ({ name: `file-${i}.txt` }))] };
      } else if (op === 'find') body = { items: [{ path: 'src/main.go', name: 'main.go' }] };
      else if (op === 'preview') body = { kind: 'text', text: 'Files toolbar preview fixture' };
      else return route.continue();
      await route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
    });
    await page.evaluate(() => {
      __bh.filesNode = document.querySelector('#files');
      __bh.filesParent = __bh.filesNode.parentNode;
      __bh.filesTabs = ['data-tab', 'data-ctab'].map((k) => document.querySelector('#grid').getAttribute(k));
    });
    const opened = () => page.evaluate(() => document.querySelector('#files').hasAttribute('data-max'));
    const restored = () => page.evaluate(() => {
      const n = document.querySelector('#files');
      return n === __bh.filesNode && n.parentNode === __bh.filesParent && !n.hasAttribute('data-max') &&
        JSON.stringify(__bh.filesTabs) === JSON.stringify(['data-tab', 'data-ctab'].map((k) => document.querySelector('#grid').getAttribute(k))) &&
        document.activeElement.matches('.board-files') && !!document.querySelector('#chead .fsum .froot');
    });
    await page.click('.board-files');
    await page.waitForSelector('#files .fr[data-path="src"]');
    qa(await page.evaluate(() => {
      const n = document.querySelector('#files'), r = n.getBoundingClientRect();
      return n === __bh.filesNode && n.parentNode === __bh.filesParent && getComputedStyle(n).position === 'fixed' &&
        document.activeElement.matches('#files .fq') && document.querySelectorAll('#files').length === 1 &&
        document.querySelector('#files .fhd .froot') && r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight && r.height > 100;
    }), 'Files toolbar opens the same explorer as a viewport-fitting floating sheet and focuses search');
    await page.fill('#files .fq', 'main');
    await page.waitForSelector('#files .hit');
    await page.click('.board-files');
    qa(await restored() && await page.inputValue('#files .fq') === 'main', 'second Files click closes, preserves query/tab/placement and returns label/focus');
    await page.click('.board-files');
    await page.click('#files .fhd button:last-child');
    await tab.keyboard.press('Escape');
    qa(await opened() && await page.evaluate(() => !document.querySelector('#files .fpop:not([hidden])')), 'dropdown consumes Escape before Files sheet');
    await page.focus('#files .fq'); await tab.keyboard.press('Escape');
    qa(await opened() && await page.inputValue('#files .fq') === '', 'search Escape clears query before closing Files');
    await page.click('#files .fr[data-path="src"]');
    await page.waitForSelector('#files .fr[data-path="src/main.go"]');
    await page.click('#files .fr[data-path="src/main.go"]', { button: 'right' });
    qa(await page.evaluate(() => {
      const n = document.querySelector('.fmenu'), r = n.getBoundingClientRect();
      return n && n.contains(document.elementFromPoint(r.left + 10, r.top + 10));
    }), 'existing row menu remains above floating Files');
    await tab.keyboard.press('Escape');
    qa(await opened() && await page.evaluate(() => !document.querySelector('.fmenu') && document.activeElement.matches('#files .fr[data-path="src/main.go"]')), 'row-menu Escape consumes the event and restores its row');
    // Let the native scroll event reach the explorer's existing scroll
    // memory before hiding it (a synthetic assignment is not a user scroll).
    await page.evaluate(() => new Promise((resolve) => {
      document.querySelector('#files .ftree').scrollTop = 100;
      requestAnimationFrame(() => requestAnimationFrame(resolve));
    }));
    await tab.keyboard.press('Escape');
    qa(await restored(), 'unconsumed Escape dismisses Files and restores focus and original tabs');
    await page.click('.board-files');
    qa(await page.evaluate(() => document.querySelector('#files .fr[data-path="src"]').getAttribute('aria-expanded') === 'true' && document.querySelector('#files .ftree').scrollTop === 100), 'reopening preserves expanded folders and tree scroll');
    await page.evaluate(() => { document.querySelector('#files .ftree').scrollTop = 0; });
    await page.click('#files .fr[data-path="src/main.go"]');
    await page.waitForSelector('.pv-txt');
    qa(!await opened() && await page.textContent('.pv-txt') === 'Files toolbar preview fixture', 'file preview remains visible in the established board slot, dismissing Files');
    await ovAt(page, 'top');
    await page.evaluate(() => document.querySelector('#ctabs [data-ctab="files"]').click());
    await page.evaluate(() => { __bh.filesTabs = ['data-tab', 'data-ctab'].map((k) => document.querySelector('#grid').getAttribute(k)); });
    await page.click('.board-files'); await tab.keyboard.press('Escape');
    qa(await restored() && await page.evaluate(() => document.querySelector('#grid').getAttribute('data-ctab') === 'files'), 'original Files-tab access and selection survive floating dismissal');
    await page.evaluate(() => document.querySelector('#ctabs [data-ctab="convo"]').click());
    await page.evaluate(() => { document.querySelector('#r-board section.topic .d-max').click(); document.querySelector('.board-files').click(); });
    qa(await opened() && await page.evaluate(() => !document.querySelector('section.topic[data-max]')), 'Files uses shared maximize exclusivity');
    await page.evaluate(() => document.querySelector('#r-board section.topic .d-max').click());
    qa(!await opened() && await page.evaluate(() => !!document.querySelector('section.topic[data-max]')), 'another maximized sheet dismisses and restores Files');
    await tab.keyboard.press('Escape');
    // Board swaps run the same decorate/follow path as production.
    await page.click('.board-files');
    await page.evaluate(async () => { const b = await __bh.baseBoard(); __bh.ovRegion(b.html); });
    await waitQuiet(page);
    qa(await opened(), 'board updates do not dismiss the borrowed explorer as a missing topic');
    await tab.keyboard.press('Escape');
    await tab.unroute('**/fs/**');
    await ovAt(page, 'top');
  }
  await capture(ctx, tab, kind + '-normal');
  await ovAt(page, 'middle');
  qa(await page.evaluate(() => Math.abs(__bh.toolbarMeasure().face.y - __bh.toolbarMeasure().stickyTop) <= 1), 'floating face sticks to the active viewport');
  await ovAt(page, 'top');
  if (first.terminal) {
    await page.click('.tnew');
    await page.waitForFunction(() => document.querySelectorAll('.topts .topt').length >= 1);
    const folders = await page.evaluate(async () => (await (await fetch(location.pathname + '/terminals')).json()).folders);
    const pop = await page.evaluate(() => { const n = document.querySelector('.tpop'), b = document.querySelector('.tnew'), r = n.getBoundingClientRect(); return { open: !n.hidden, below: r.top >= b.getBoundingClientRect().bottom, left: r.left, right: r.right, bottom: r.bottom, options: n.querySelectorAll('.topt').length, path: !!n.querySelector('input') }; });
    qa(pop.open && pop.below && pop.left >= 0 && pop.right <= ctx.width && pop.bottom <= ctx.height && pop.path && pop.options === (folders.root ? 2 : 1), 'terminal popover below toolbar fits viewport with worktree/path and root when available', { pop, folders });
    await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => document.querySelector('.tpop').hidden && document.activeElement.matches('.tnew')), 'popover Escape restores trigger focus');
    // No PTY is started: test the real UI callback against a terminal-route
    // refusal first, then a valid exited TerminalInfo response. Backend PTY
    // lifecycle is outside this browser harness (and needs process cleanup).
    let created = false, request = null;
    await tab.route('**/terminals', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      request = route.request().postDataJSON();
      if (request.folder === 'path') return route.fulfill({ status: 400, body: 'not_absolute' });
      created = true;
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify({ id: 'bh-exited-terminal', session: new URL(ctx.args.url).pathname.split('/').pop(), cwd: '/tmp', state: 'exited', rows: 14, cols: 80, exit_code: 0 }) });
    });
    await page.click('.tnew'); await page.fill('.tpop input', 'relative'); await page.click('.tprow button');
    await page.waitForFunction(() => document.querySelector('.tpop .ferr').textContent.length > 0);
    qa(await page.evaluate(() => !document.querySelector('.tpop').hidden && document.activeElement.matches('.tpop input')), 'folder refusal stays inline and focuses typed path');
    await page.click('.topts .topt:first-child');
    await page.waitForFunction(() => WsCards.list('terminal').some((c) => c.data.tid === 'bh-exited-terminal'));
    qa(created && request.folder === 'worktree' && await page.evaluate(() => __bh.board_().querySelector(':scope > .bcard, :scope > section.topic').dataset.kind === 'terminal'), 'worktree pick opens terminal at head of unpinned flow (browser-local POST fixture)', request);
  }
  if (first.order.some((x) => /wnew/.test(x))) {
    await page.focus('.wnew'); await tab.keyboard.press('Enter');
    await page.waitForSelector('.wpop:not([hidden])');
    const webPop = await readWebPopover(page);
    await assertWebContainment(ctx, webPop);
    await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => document.querySelector('.wpop').hidden && document.activeElement.matches('.wnew')), 'Web Escape restores opener focus');
  }
  // Land a board event with a closed section and localized remainder text.
  const base = await page.evaluate(() => __bh.baseBoard());
  await page.evaluate((html) => __bh.ovRegion(html + '<section class="topic closed" data-topic="BHCLOSED"><div class="tophead"><div class="tbar">Closed fixture</div></div></section><button class="closed-more" data-closed-next="1" data-closed-more="7">not a parseable count</button>'), base.html);
  const count = await page.evaluate(() => { const all = __bh.ovItems().filter((n) => n.matches('section.topic')); return { text: document.querySelector('.board-count').textContent, open: all.filter((n) => !n.classList.contains('closed')).length, closed: all.filter((n) => n.classList.contains('closed')).length + 7, first: __bh.board_().firstElementChild.matches('.board-toolbar') }; });
  qa(count.first && count.text === `open ${count.open} · closed ${count.closed}`, 'landed swap count includes pinned, shown closed and data-closed-more remainder (not localized text)', count);
  // Close only browser-local cards, never a real daemon terminal or process.
  await page.evaluate(() => {
    WsCards.list().forEach((c) => c.close());
    [...document.querySelector('#bpins').children].forEach((n) => WsCards.move(n, { pin: false }));
    __bh.ovRegion('<div class="empty">No board items</div>');
    __bh.scroller().scrollTop = 0;
  });
  await waitQuiet(page);
  const empty = await page.evaluate(() => { const e = document.querySelector('#r-board > .empty'), b = __bh.board_(), r = e.getBoundingClientRect(), s = document.querySelector('#tabbar') ? document.querySelector('#bcol') : document.scrollingElement; return { first: b.firstElementChild.matches('.board-toolbar'), selector: e.matches('.r-board:not(:has(> .topic, > .bcard)) > .empty'), display: getComputedStyle(e).display, height: r.height, bottom: r.bottom, max: __bh.viewBottom(s), overflow: s.scrollHeight - s.clientHeight }; });
  qa(empty.first && empty.selector && empty.display !== 'none' && empty.height >= 54 && (kind !== 'adapter' || (Math.abs(empty.bottom - empty.max) <= 16 && empty.overflow <= 1)), 'topicless placeholder fills remaining column without toolbar overflow', empty);
  await capture(ctx, tab, kind + '-empty');
  // Server-rendered no-data-term document, not deleting a mounted button.
  const noTerm = await browser.newPage({ viewport: { width: ctx.width, height: ctx.height } });
  await noTerm.route('**/*', async (route) => {
    if (!route.request().isNavigationRequest()) return route.continue();
    const response = await route.fetch();
    const body = (await response.text()).replace(/\sdata-term="[^"]*"/g, '');
    await route.fulfill({ response, body });
  });
  await noTerm.goto(ctx.args.url); await noTerm.waitForTimeout(500);
  const frame = noTerm.frames().find((f) => /[?&]frame=1/.test(f.url())) || noTerm;
  await frame.waitForSelector('.board-toolbar', { state: 'attached' });
  qa(await frame.evaluate(() => !document.documentElement.hasAttribute('data-term') && !document.querySelector('.tnew,#tslot,.tfix')), 'no data-term means no terminal entry (server-document fixture)');
  await noTerm.close();
  if (first.files) {
    for (const absent of ['pane', 'module']) {
      const p = await browser.newPage({ viewport: { width: ctx.width, height: ctx.height } });
      await p.route('**/*', async (route) => {
        if (!route.request().isNavigationRequest()) return route.continue();
        const response = await route.fetch();
        let body = await response.text();
        body = absent === 'pane' ? body.replace(/<section id="files"[^>]*><\/section>/, '') : body.replace('window.WsFiles = {', 'window.__bhDisabledFiles = {');
        await route.fulfill({ response, body });
      });
      await p.goto(ctx.args.url); await p.waitForTimeout(500);
      const f = p.frames().find((f) => /[?&]frame=1/.test(f.url())) || p;
      await f.waitForSelector('.board-toolbar', { state: 'attached' });
      qa(await f.evaluate(() => !document.querySelector('.board-files')), `Files toolbar absent without ${absent} (server-document fixture)`);
      await p.close();
    }
  }
}

return { scenarioToolbar };
}
