const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    const tab = await browser.newPage({viewport:{width:1440,height:1000},reducedMotion:'reduce'});
    require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(tab);
    const errors = [], consoleErrors = [];
    tab.on('pageerror', e => { errors.push(e.stack || e.message); console.error('pageerror',e.stack || e.message); });
    tab.on('console', m => { if (m.type() === 'error') { consoleErrors.push({text:m.text(),location:m.location()}); console.error('console error',m.text(),m.location()); } });
    await tab.addInitScript(require('./board-json-retained.browser.cjs').boardProbe, false);
    await tab.addInitScript(() => {
      const Native = window.WebSocket;
      window.__richQueries = []; window.__richMessages = [];
      window.WebSocket = class extends Native {
        constructor(url, protocols) {
          super(url, protocols);
          window.__richQueries.push(String(url));
          this.addEventListener('message', ev => {
            try { const m = JSON.parse(ev.data); window.__richMessages.push({event:m.event,rev:m.data?.rev}); } catch (_) {}
          });
        }
      };
    });
    const update = async op => assert.equal((await fetch(controls+'?op='+op)).status, 204);
    let page;
    async function open(op) {
      if (op) await update(op);
      try {
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on');
      await host.waitFor();
      page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots === 1);
      await page.waitForFunction(() => window.WsBoardAnchor?.select);
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => window.WsBoardAnchor.select(el,{smooth:false}));
      } catch (error) {
        console.error('setup diagnostics', await page.evaluate(() => ({
          bcol:!!document.getElementById('bcol'), board:!!document.querySelector('[data-region=board],#board,#r-board'),
          anchor:!!window.WsBoardAnchor,stats:window.__wsBoardJsonStats,href:location.href,
          module:document.documentElement.dataset.boardJsonModule,optOut:localStorage.getItem('ws.boardJson'),
          queries:window.__richQueries,messages:window.__richMessages,body:document.body.textContent.slice(-800)
        })),{errors,consoleErrors});
        throw error;
      }
    }
    async function delta(op) {
      const before = await page.evaluate(() => __wsBoardJsonStats.deltas);
      await update(op);
      await page.waitForFunction(n => __wsBoardJsonStats.deltas > n &&
        WsBoardState().renderedHash === __richMessages.findLast(m => m.event === 'board-json-delta')?.rev, before);
    }
    const unique = async () => assert.deepEqual(await page.evaluate(() => {
      const ids = [...document.querySelectorAll('[id]')].map(el => el.id).filter(id => /^[ep]\d+$/.test(id));
      return ids.filter((id,i) => ids.indexOf(id) !== i);
    }), [], 'entry and panel anchors are unique');

    // Version skew and initialization failures must preserve the legacy stream.
    await tab.goto(base);
    for (const moduleBody of [
      null, // Identical setup, established opt-out is the behavioral baseline.
      'export {};',
      // An older module can initialize successfully while missing the transition helpers.
      'export function patchBoardShell(){} export function createCompositionTracker(){return {dispose(){}}} export function defaultIsProtected(){} export function createBoardJson(){return {rev(){return ""}}}',
      'export function patchBoardShell(){} export function createCompositionTracker(){return {isComposing:()=>false,dispose(){}}} export function createBoardJson(){throw Error("skew")}',
      'export function patchBoardShell(){} export function createCompositionTracker(){throw Error("skew")} export function createBoardJson(){}'
    ]) {
      await update('reset');
      await tab.evaluate(off => { if (off) localStorage.setItem('ws.boardJson','0'); else localStorage.removeItem('ws.boardJson'); }, moduleBody === null);
      if (moduleBody !== null) await tab.route('**/board-json*.mjs', route => route.fulfill({contentType:'text/javascript',body:moduleBody}));
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on'); await host.waitFor();
      page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.__richQueries?.length > 0);
      assert.equal(await page.evaluate(() => __richQueries.some(q => q.includes('board_json_v1'))), false);
      await page.waitForFunction(() => window.WsBoardAnchor?.select);
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => WsBoardAnchor.select(el,{smooth:false}));
      await update('append');
      try {
        // The appended log lands folded in a 1-line fold run; its visible
        // witness is the run's summary preview.
        await page.locator('details.wb-lfold .wb-fpv').filter({hasText:'Append'}).waitFor();
      }
      catch (error) {
        console.error('legacy diagnostics',await page.evaluate(() => ({queries:__richQueries,messages:__richMessages,
          stats:__wsBoardJsonStats,body:document.querySelector('#r-board')?.textContent})));
        throw error;
      }
      assert.equal(await page.evaluate(() => __wsBoardJsonStats.snapshots), 0);
      await tab.unroute('**/board-json*.mjs');
    }
    console.log('module skew: empty and throwing modules keep legacy updates streaming');

    // Drag across real glyphs. The panel's sandbox reports the selection to
    // the dashboard through wbDoc, even on a session without a composer.
    async function selectedUpdate(panel) {
      await open(panel ? 'sheet' : 'reset');
      const host = page.locator('#p1 iframe.doc-frame');
      const reader = panel ? await (await host.elementHandle()).contentFrame() : page;
      const target = reader.locator(panel ? '.doc-body p' : '#e1 strong').first();
      await target.scrollIntoViewIfNeeded();
      await page.evaluate(() => {
        window.held = {section:document.querySelector('section.topic[data-topic="alpha"]'),
          entry:document.querySelector('#e1'),frame:document.querySelector('#p1 iframe'),
          slow:__wsBoardJsonStats.slow, deferred:__wsBoardJsonStats.deferred};
        held.th = held.section.dataset.th;
        held.advances = 0;
        new MutationObserver(records => held.advances += records.length)
          .observe(held.section, {attributes:true,attributeFilter:['data-th']});
        if (held.frame) addEventListener('message', e => {
          if (e.source === held.frame.contentWindow && e.data?.wbDoc === 'sel') held.report = e.data.text;
        });
      });
      const expected = panel ? 'Version one' : 'reply';
      const points = await target.evaluate((el, text) => {
        const node = el.firstChild, range = document.createRange(), box = el.getBoundingClientRect();
        if (!node.data.startsWith(text)) throw Error('unexpected drag source: '+el.textContent);
        range.setStart(node, 0);
        range.setEnd(node, text.length);
        const rect = range.getBoundingClientRect();
        window.selectedNode = node;
        return [rect.left-box.left+0.5, rect.right-box.left-0.5, rect.top-box.top+rect.height/2];
      }, expected);
      const box = await target.boundingBox();
      await tab.mouse.move(box.x+points[0], box.y+points[2]);
      await tab.mouse.down();
      await tab.mouse.move(box.x+points[1], box.y+points[2], {steps:8});
      await tab.mouse.up();
      if (panel) await page.waitForFunction(text => held.report === text && WsBoardSelection.frameActive(held.frame), expected);
      await reader.evaluate(() => {
        const s = getSelection();
        if (!s.rangeCount || !s.getRangeAt(0).intersectsNode(selectedNode)) throw Error('drag missed its source');
        window.endpoints = [s.anchorNode, s.focusNode];
      });
      const selection = () => reader.evaluate(() => {
        const s = getSelection();
        return [s.isCollapsed, s.toString(), s.anchorNode === endpoints[0], s.focusNode === endpoints[1]];
      });
      assert.deepEqual(await selection(), [false,expected,true,true]);
      // Only the panel changes under selection. The immutable reply has no
      // hold and the sibling lands immediately in either case.
      const last = 6;
      for (let i=2;i<=last;i++) {
        await delta(panel ? 'selection-panel' : 'selection');
        await page.waitForFunction(i => held.section.textContent.includes('Sibling '+i+'.'), i);
        assert.deepEqual(await selection(), [false,expected,true,true], 'original text and endpoints survive '+i);
        assert.deepEqual(await page.evaluate(() => [
          document.querySelector('section.topic[data-topic="alpha"]') === held.section,
          document.querySelector('#e1') === held.entry, held.section.dataset.th === held.th,
          document.querySelector('#p1 iframe') === held.frame, !!document.querySelector('.doc-frame-next,.wb-csr-conflict'),
          __wsBoardJsonStats.slow-held.slow, WsBoardState().pending
        ]), [true,true,panel,true,false,0,panel ? [{key:'alpha',reason:'selection'}] : []]);
      }
      const shots = process.env.WS_BOARD_HOLD_SHOTS;
      if (shots) await tab.screenshot({path:require('node:path').join(shots, panel?'board-panel-selection.png':'board-host-selection.png')});
      // No new event or pill action may be needed to flush the newest body.
      await reader.evaluate(() => getSelection().collapseToEnd());
      await page.waitForFunction(() => !WsBoardState().pending.length && held.section.dataset.th !== held.th);
      if (panel) {
        await page.waitForFunction(() => held.report === '' && !held.frame.isConnected && !document.querySelector('.doc-frame-next'));
        // data-srcdoc retains the published document even when the host inlines frame assets.
        const theme = await page.evaluate(() => document.documentElement.dataset.theme || 'dark');
        const source = await fetch(controls+'?op=source&theme='+theme);
        assert.equal(source.status, 200);
        const published = await page.evaluate(html => new DOMParser().parseFromString(html,'text/html')
          .querySelector('#p1 .doc-frame').getAttribute('data-srcdoc'), await source.text());
        assert(published, 'the published panel has a framed document');
        assert.equal(await host.getAttribute('data-srcdoc'), published, 'the replacement frame uses the latest published source');
        const current = await (await host.elementHandle()).contentFrame();
        const paragraphs = current.locator('.doc-body p');
        assert.equal(await paragraphs.first().evaluate(p => {
          const current = p.cloneNode(true);
          current.querySelectorAll('del.pdg-w').forEach(n => n.remove());
          return current.textContent;
        }), 'Replacement '+last+'.');
        assert.equal(await paragraphs.count(), 16, 'the full sheet survives replacement');
      } else {
        assert.equal(await page.locator('#e1 strong').textContent(),'reply');
      }
      assert.deepEqual(await page.evaluate(() => [__wsBoardJsonStats.slow-held.slow, held.advances]),
        [0,panel ? 1 : last-1], 'only the selected panel waits for collapse before advancing');
      await unique();
    }
    await selectedUpdate(false);
    await selectedUpdate(true);

    // A new current line changes only the previous log's derived tag.
    // Keep the reader's system events unfolded through successive edits.
    await open('reset');
    const e2fold = page.locator('details.wb-lfold').filter({has:page.locator('#e2')});
    await e2fold.locator(':scope > summary').click();
    await e2fold.locator('.wb-fsys').click();
    await page.locator('#e2').scrollIntoViewIfNeeded();
    for (let i=2;i<=3;i++) {
      await page.evaluate(() => {
        const section = document.querySelector('section.topic[data-topic="alpha"]');
        const entry = section.querySelector('.wb-entry.current');
        if (!entry.querySelector('.ptag')) throw Error('missing current tag');
        window.exposed = {section,entry,body:entry.querySelector('.entry-text'),th:section.dataset.th,
          sibling:document.querySelector('#e1 strong'),slow:__wsBoardJsonStats.slow,patched:__wsBoardJsonStats.patched};
      });
      await delta('rewrite');
      assert.deepEqual(await page.evaluate(i => [
        exposed.section === document.querySelector('section.topic[data-topic="alpha"]'),
        exposed.section.dataset.th !== exposed.th, exposed.sibling === document.querySelector('#e1 strong'),
        exposed.entry === document.getElementById(exposed.entry.id),
        exposed.body === exposed.entry.querySelector('.entry-text'), exposed.entry.classList.contains('current'),
        !!exposed.entry.querySelector('.ptag'), exposed.section.querySelectorAll('.wb-entry.current .ptag').length,
        exposed.section.querySelector('.wb-entry.current')?.textContent.includes('New current line '+i),
        __wsBoardJsonStats.slow === exposed.slow, __wsBoardJsonStats.patched > exposed.patched, WsBoardState().pending
      ],i), [true,true,true,true,true,false,false,1,true,true,true,[]], 'exposed current tag advances in place');
      assert(await page.locator('#e2').isVisible());
    }
    console.log('host and frame selection, latest release and immediate current tag changes');
    await open('reset');
    await page.evaluate(() => window.replyBody = document.querySelector('#e1 strong'));
    await delta('repeat');
    assert.equal(await page.evaluate(() => replyBody === document.querySelector('#e1 strong')),true,
      'deduplicated body fragments never steal a surviving entry body');
    assert.equal(await page.locator('.wb-entry.agent strong').count(),2);
    await open('pair-start');
    await page.evaluate(() => {
      const body = document.querySelector('.wb-rbody');
      window.pair = {reply:body.closest('.wb-entry'),body,word:body.querySelector('strong')};
    });
    await delta('pair');
    await page.locator('.wb-pair-reply').waitFor();
    assert.deepEqual(await page.evaluate(() => {
      const shell = document.querySelector('#p1');
      pair.panel = shell.closest('.wb-entry');
      pair.panelBody = shell.querySelector('.entry-body');
      return [pair.reply === shell.querySelector('.wb-pair-reply'),pair.body === shell.querySelector('.wb-rbody'),
        pair.word === shell.querySelector('.wb-rbody strong'),!!pair.panelBody];
    }), [true,true,true,true], 'pairing reuses the dangling entry and reply body');
    await unique();
    // An immutable reply stays bound to the first matching panel version.
    await delta('version');
    assert.deepEqual(await page.evaluate(() => [
      pair.panel === document.getElementById(pair.panel.id), pair.panel.classList.contains('historical'),
      pair.panelBody === pair.panel.querySelector('.entry-body'),
      pair.reply === pair.panel.querySelector('.wb-pair-reply'), pair.body === pair.reply.querySelector('.wb-rbody'),
      pair.word === pair.body.querySelector('strong'), document.querySelector('#p1').closest('.wb-entry') !== pair.panel,
      !!document.querySelector('#p1 .wb-pair-reply'), __wsBoardJsonStats.slow, __wsBoardJsonStats.fallback
    ]), [true,true,true,true,true,true,true,false,0,0], 'the paired reply and old body stay with the historical version');
    await unique();
    console.log('pair and revised panel retained unique reply and panel bodies');

    await open('sheet');
    const panel = page.locator('#p1');
    await panel.locator('iframe').waitFor();
    await panel.locator('.entry-panel-tools > .d-max').click();
    // The shell maximizes the session iframe after the panel sets data-max.
    // Its viewport must finish resizing before we sample sheet dimensions.
    await page.waitForFunction(() => document.querySelector('#p1')?.hasAttribute('data-max') &&
      innerWidth === top.innerWidth && innerHeight === top.innerHeight);
    await page.evaluate(() => {
      const shell = document.querySelector('#p1'), frame = shell.querySelector('iframe');
      const b = shell.getBoundingClientRect();
      window.sheet = {shell,frame,w:b.width,h:b.height,loads:0,view:frame.contentWindow,
        section:shell.closest('section.topic'),max:shell.querySelector('.entry-panel-tools > .d-max')};
      frame.addEventListener('load', () => sheet.loads++);
    });
    await delta('append');
    assert.deepEqual(await page.evaluate(() => {
      const shell = document.querySelector('#p1'), b = shell.getBoundingClientRect();
      return [shell===sheet.shell,shell.querySelector('iframe')===sheet.frame,b.width===sheet.w,b.height===sheet.h,sheet.loads];
    }), [true,true,true,true,0], 'same-topic append preserves connected sheet and dimensions');
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow), 0);
    await page.evaluate(() => {
      sheet.stats = {mutations:__wsBoardJsonStats.mutations,patched:__wsBoardJsonStats.patched};
      window.revealGate = {raf:window.requestAnimationFrame,timer:window.setTimeout,callbacks:[]};
      window.requestAnimationFrame = function(fn) {
        if (String(fn).includes('frameReveal(f)')) { revealGate.callbacks.push(fn); return 0; }
        return revealGate.raf.call(window,fn);
      };
      window.setTimeout = function(fn,ms,...args) {
        if (String(fn).includes('frameReveal(nf)')) return 0;
        return revealGate.timer.call(window,fn,ms,...args);
      };
    });
    await delta('version');
    await page.waitForFunction(() => document.querySelector('#p1 .doc-frame-next')?.wbShowing);
    assert.deepEqual(await page.evaluate(() => {
      const panel = document.querySelector('#p1'), next = panel.querySelector('.doc-frame-next');
      const box = sheet.frame.getBoundingClientRect(), incoming = next.getBoundingClientRect();
      return [panel===sheet.shell,sheet.frame.isConnected,box.width===incoming.width,box.height===incoming.height,panel.hasAttribute('data-max')];
    }), [true,true,true,true,true], 'double buffer paints at final sheet dimensions');
    const version = await page.evaluate(() => {
      const s = __wsBoardJsonStats;
      sheet.next = sheet.shell.querySelector('.doc-frame-next');
      sheet.nextView = sheet.next.contentWindow;
      return {slow:s.slow,fallback:s.fallback,reason:s.slowReasons.panelVersion,
        patched:s.patched-sheet.stats.patched,mutations:s.mutations-sheet.stats.mutations,
        loads:sheet.loads,entry:sheet.shell.closest('[data-entry]').id,
        retained:sheet.shell.closest('section.topic') === sheet.section &&
          sheet.max === sheet.shell.querySelector('.entry-panel-tools > .d-max') &&
          sheet.next.wbOld === sheet.frame && sheet.view === sheet.frame.contentWindow};
    });
    const publishedSheet = await fetch(controls+'?op=source');
    assert.equal(publishedSheet.status, 200);
    const currentEntry = await page.evaluate(html => new DOMParser().parseFromString(html,'text/html')
      .querySelector('#p1').closest('[data-entry]').id, await publishedSheet.text());
    assert.notEqual(currentEntry, 'e1');
    assert(version.mutations > 0);
    assert.deepEqual(version, {slow:0,fallback:0,reason:0,patched:1,mutations:version.mutations,
      loads:0,entry:currentEntry,retained:true}, 'keyed version retains the outgoing browsing context until paint');
    await page.evaluate(() => {
      window.requestAnimationFrame = revealGate.raf; window.setTimeout = revealGate.timer;
      revealGate.callbacks.splice(0).forEach(fn => fn());
    });
    await page.waitForFunction(() => !sheet.frame.isConnected && !document.querySelector('#p1 .doc-frame-next'));
    const checkSheetHistory = async label => {
      await unique();
      assert.deepEqual(await page.evaluate(() => [
        document.querySelector('#p1') === sheet.shell, document.querySelector('#p1 iframe') === sheet.next,
        sheet.next.contentWindow === sheet.nextView, sheet.next.wbOld, !!sheet.next.wbCancelReveal,
        document.querySelector('#e1 iframe') !== sheet.next, sheet.loads
      ]), [true,true,true,null,false,true,0], label);
      const historical = await (await page.locator('#e1 .entry-body iframe').elementHandle()).contentFrame();
      assert.equal(await historical.locator('.doc-body p').first().textContent(), 'Version one.');
      const promoted = await (await panel.locator('iframe').elementHandle()).contentFrame();
      assert.equal(await promoted.locator('.doc-body p').first().evaluate(p => {
        // The diff keeps the previous word in a deletion alongside the inserted one.
        const current = p.cloneNode(true);
        current.querySelectorAll('del.pdg-w').forEach(n => n.remove());
        return current.textContent;
      }), 'Version two.');
    };
    const historicalOpenState = () => page.locator('#e1 .entry-panel').evaluate(el => {
      const body = el.querySelector(':scope > .entry-body');
      const buttons = [...el.querySelectorAll(':scope > .entry-panel-head, :scope > .entry-panel-tools > .pchev')];
      return {
        open: el.hasAttribute('data-open'),
        hidden: body ? body.hidden : null,
        hasButtons: buttons.length > 0,
        expanded: buttons.map(b => b.getAttribute('aria-expanded')),
      };
    });
    await page.locator('#e1 .entry-body iframe').waitFor({state:'attached'});
    const retainedHistory = await historicalOpenState();
    assert.equal(retainedHistory.open, true, 'version promotion keeps historical #e1 panel open');
    assert.equal(retainedHistory.hidden, false, 'retained historical #e1 body stays visible');
    assert.equal(retainedHistory.hasButtons, true, 'historical #e1 panel has disclosure controls');
    assert.equal(retainedHistory.expanded.every(v => v === 'true'), true, 'retained historical #e1 disclosure controls stay aria-expanded="true"');
    await checkSheetHistory('retained history stays independent of the promoted document');

    await page.locator('.entry-panel[data-max] > .entry-panel-tools > .d-min').click();
    await page.waitForFunction(() => !document.querySelector('#p1')?.hasAttribute('data-max'));
    await page.locator('#e1 .entry-panel > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(() => {
      const p = document.querySelector('#e1 .entry-panel');
      if (!p || p.hasAttribute('data-open')) return false;
      if (p.querySelector(':scope > .entry-body')?.hidden !== true) return false;
      const buttons = [...p.querySelectorAll(':scope > .entry-panel-head, :scope > .entry-panel-tools > .pchev')];
      return buttons.length > 0 && buttons.every(b => b.getAttribute('aria-expanded') === 'false');
    });
    await page.evaluate(() => { location.hash = '#e1'; });
    await page.locator('#e1').waitFor({state:'attached'});
    await page.waitForFunction(() => {
      const p = document.querySelector('#e1 .entry-panel');
      return !!p && p.hasAttribute('data-open') && p.querySelector(':scope > .entry-body')?.hidden === false;
    });
    await page.locator('#e1 .entry-body iframe').waitFor({state:'attached'});
    assert.equal(await page.locator('#e1').evaluate(el => {
      for (let p=el;p;p=p.parentElement) if (p.tagName==='DETAILS' && !p.open || p.matches('div.entry-panel:not([data-open])')) return false;
      return true;
    }), true, 'historical version deep link opens its disclosure ancestors');
    await checkSheetHistory('history opens independently of the promoted document');
    console.log('sheet version, double buffer and historical eN link', JSON.stringify(version));

    await open('ordered');
    const orderedFrame = page.locator('#p1 iframe.doc-frame');
    const reader = await (await orderedFrame.elementHandle()).contentFrame();
    await reader.getByText('Ordered sheet.').waitFor();
    await page.evaluate(() => {
      const frame = document.querySelector('#p1 iframe');
      window.orderProbe = {frame, view:frame.contentWindow, loads:0, moves:0,
        sections:[...document.querySelectorAll('#r-board > section.topic')], mutations:__wsBoardJsonStats.mutations};
      frame.addEventListener('load', () => orderProbe.loads++);
      const observer = new MutationObserver(records => {
        for (const r of records) for (const n of r.addedNodes) if (n === orderProbe.sections[1]) orderProbe.moves++;
      });
      observer.observe(document.querySelector('#r-board'), {childList:true});
      orderProbe.observer = observer;
    });
    assert.deepEqual(await page.evaluate(() => orderProbe.sections.map(n => n.dataset.topic)), ['beta','alpha']);
    await delta('reverse');
    // Explicit Home reconciles any visible topics frozen at their reading positions.
    await page.evaluate(() => wbPill.home());
    await page.waitForFunction(() => document.querySelector('#r-board > section.topic')?.dataset.topic === 'alpha');
    assert.deepEqual(await page.evaluate(() => {
      const s = __wsBoardJsonStats, probe = orderProbe;
      probe.observer.disconnect();
      const sections = document.querySelectorAll('#r-board > section.topic');
      return [sections[0] === probe.sections[1], sections[1] === probe.sections[0], probe.moves,
        document.querySelector('#p1 iframe') === probe.frame, probe.frame.contentWindow === probe.view,
        probe.loads,s.slow,s.fallback,s.slowReasons.order,s.mutations-probe.mutations,WsBoardState().pending.length];
    }), [true,true,1,true,true,0,0,0,0,0,0], 'one connected topic move without rewriting either topic');

    // Simulate a missing beta header on the first patch. Restore the
    // fixture on the error signal so the immediate keyed resync can locate
    // it again. Alpha must keep its original frame and its applied revision.
    await page.evaluate(() => {
      const [beta, alpha] = orderProbe.sections;
      const header = beta.querySelector(':scope > .tophead');
      header.remove();
      const report = console.error;
      console.error = function(...args) {
        report.apply(this,args);
        if (!__wsBoardJsonStats.fallback) return;
        console.error = report;
        beta.prepend(header);
      };
      orderProbe.advances = 0;
      new MutationObserver(rs => orderProbe.advances += rs.length)
        .observe(alpha,{attributes:true,attributeFilter:['data-th']});
      orderProbe.patched = __wsBoardJsonStats.patched;
    });
    await delta('both-headers');
    await page.waitForFunction(() => ['alpha','beta'].every(name =>
      document.querySelector('section.topic[data-topic="'+name+'"] > .tophead')?.textContent.includes('Updated '+name)));
    assert.deepEqual(await page.evaluate(() => {
      const s = __wsBoardJsonStats, [beta, alpha] = orderProbe.sections;
      return [s.slow,s.fallback,s.slowReasons.history+s.slowReasons.projection,s.patched>orderProbe.patched,
        orderProbe.advances,alpha.isConnected,beta.isConnected,document.querySelector('#p1 iframe') === orderProbe.frame,
        orderProbe.frame.contentWindow === orderProbe.view,orderProbe.loads,WsBoardState().pending.length];
    }), [0,1,0,true,1,true,true,true,true,0,0], 'resync recovers beta and preserves the applied alpha');
    await unique();
    console.log('order reconciled, keyed resync recovered the missing header');

    await open('reset');
    await delta('rich');
    await page.locator('pre.mermaid[data-processed]').waitFor();
    await page.locator('.ws-math[data-math-rendered]').waitFor();
    await page.evaluate(() => {
      window.rich = {diagram:document.querySelector('pre.mermaid'),math:document.querySelector('.ws-math'),changes:0};
      new MutationObserver(rs => rich.changes += rs.length).observe(rich.diagram,{subtree:true,childList:true,attributes:true});
      new MutationObserver(rs => rich.changes += rs.length).observe(rich.math,{subtree:true,childList:true,attributes:true});
    });
    await delta('append');
    assert.deepEqual(await page.evaluate(() => [rich.diagram===document.querySelector('pre.mermaid'),rich.math===document.querySelector('.ws-math'),rich.changes]), [true,true,0]);
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow),0);
    console.log('Mermaid/math: hydrate new roots once; unchanged nodes untouched');

    await open('reset');
    let relays = 0;
    tab.on('request', req => { if (req.url().includes('/image?') && req.url().includes('relay.png')) relays++; });
    await delta('relay');
    const imageHost = page.locator('#p1 iframe.doc-frame');
    await imageHost.waitFor();
    const imageFrame = await (await imageHost.elementHandle()).contentFrame();
    await imageFrame.waitForFunction(() => [...document.images].some(i => i.naturalWidth === 160 && i.complete));
    assert((await imageHost.getAttribute('data-relay')).includes('/s/boardsession/image?'));
    assert.equal(await imageFrame.locator('img').evaluate(i => i.src.startsWith('data:image/png;base64,')), true);
    assert.equal(relays, 1, 'one same-origin image relay request');
    await page.evaluate(() => window.relayFrame = document.querySelector('#p1 iframe'));
    await delta('append');
    assert.equal(await page.evaluate(() => relayFrame === document.querySelector('#p1 iframe')), true);
    assert.equal(relays, 1, 'reusing an image frame does not relay twice');
    assert.equal(await page.evaluate(() => window.__wsBoardJsonStats.slow), 0);
    console.log('data-relay: inserted frame decodes image once; append preserves iframe');

    await open('history');
    assert.equal(await page.locator('#e1').count(), 0, 'old history starts deferred');
    await page.evaluate(() => { location.hash = '#e1'; });
    await page.locator('#e1').waitFor({state:'attached'});
    assert.equal(await page.locator('#e1').evaluate(el => {
      for (let p=el;p;p=p.parentElement) if (p.tagName==='DETAILS' && !p.open || p.matches('div.entry-panel:not([data-open])')) return false;
      const fold=el.closest('.wb-lfold');
      return !fold || fold.getAttribute('data-sys') !== '0';
    }), true, 'deep link unfolds the deferred system event');
    await unique();
    // Attachment precedes landTarget, rolling history reads, and the
    // IntersectionObserver callbacks caused by the jump. Start counting
    // geometry only after navigation and its follow-up frames are idle.
    await page.locator('#e1.flash').waitFor({state:'visible'});
    await page.waitForFunction(() => {
      const h = document.querySelector('#e1')?.closest('.wb-history');
      const p = wsLayoutScheduler.pending();
      const idle = h && !h._wbHistoryPending?.length && !h._wbHistoryFilling &&
        !wbHistory.pinning() && !WsBoardScroll.active() && !WsBoardScroll.scrolling() &&
        // A static history fixture can settle in IDLE without a reading anchor.
        (WsBoardScroll.ready() || WsBoardScroll.state() === 'IDLE') &&
        !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
      window.historyIdleFrames = idle ? (window.historyIdleFrames || 0) + 1 : 0;
      return window.historyIdleFrames >= 3;
    });
    await page.evaluate(() => {
      window.historyNode = document.querySelector('#e1');
      window.historyBefore = {entries:document.querySelectorAll('.wb-history .wb-entry').length,
        gaps:document.querySelectorAll('.wb-history .history-gap').length,
        slow:__wsBoardJsonStats.slow,patched:__wsBoardJsonStats.patched,reads:0};
      const original = Element.prototype.getBoundingClientRect;
      window.historyRect = original;
      Element.prototype.getBoundingClientRect = function() {
        if (this.id === 'bcol' || this.id === 'r-board') historyBefore.reads++;
        return original.call(this);
      };
    });
    await delta('metadata');
    assert.deepEqual(await page.evaluate(() => {
      Element.prototype.getBoundingClientRect = historyRect;
      return [historyNode === document.querySelector('#e1'),
        document.querySelectorAll('.wb-history .wb-entry').length === historyBefore.entries,
        document.querySelectorAll('.wb-history .history-gap').length === historyBefore.gaps,
        __wsBoardJsonStats.slow - historyBefore.slow,
        __wsBoardJsonStats.patched > historyBefore.patched,historyBefore.reads];
    }),[true,true,true,0,true,0], 'metadata skips hydrated history and all board layout reads');
    await delta('append');
    assert.deepEqual(await page.evaluate(() => [
      historyNode === document.querySelector('#e1'), !!historyNode.closest('details[open]'),
      __wsBoardJsonStats.slow, __wsBoardJsonStats.fallback
    ]), [true,true,0,0], 'history remains open on the keyed path without another load');
    console.log('history target: lazy hydration survives JSON delta');

    await open('reset');
    await delta('items');
    for (const target of ['item-1','check-2']) {
      await page.evaluate(id => { location.hash = '#'+id; },target);
      const resolved = target === 'check-2' ? 'item-2' : target;
      await page.locator('#'+resolved).waitFor({state:'attached'});
      assert.equal(await page.evaluate(id => location.hash === '#'+id,target), true);
    }
    assert.equal(await page.evaluate(() => __wsBoardJsonStats.slow),0,'item/check navigation stays on keyed projection');
    assert.equal(await page.evaluate(() => __wsBoardJsonStats.slowReasons.shell),0);
    await delta('answer');
    await page.locator('#item-1').waitFor({state:'attached'});
    await delta('metadata');
    assert.deepEqual(await page.evaluate(() => ({slow:__wsBoardJsonStats.slow,shell:__wsBoardJsonStats.slowReasons.shell})),{slow:0,shell:0},'item status and metadata never swap the board shell');
    await open('closed');
    await page.locator('button.closed-more').first().evaluate(el => { el.click(); return el.wbClosedLoad; });
    await page.locator('.closed-page').waitFor({state:'attached'});
    const names = await page.locator('.closed-page section.topic').evaluateAll(ns => ns.map(n=>n.dataset.topic));
    await delta('append');
    assert.deepEqual(await page.locator('.closed-page section.topic').evaluateAll(ns=>ns.map(n=>n.dataset.topic)), names);
    assert.equal(await page.evaluate(() => __wsBoardJsonStats.slow === 0 ||
      Object.values(__wsBoardJsonStats.slowReasons).some(n => n > 0)), true);
    await open('churn');
    await page.waitForFunction(() => document.querySelectorAll('section.topic[data-wb-stub]').length > 0);
    const churn = await page.evaluate(() => ({
      stored:WsBoardVirtual.collapsedCount(),stubs:document.querySelectorAll('section.topic[data-wb-stub]').length,
      cache:__wsBoardJsonStats.cache()
    }));
    assert(churn.stored <= 20 && churn.stubs >= 20, JSON.stringify(churn));
    assert(churn.cache.appliedCount < churn.cache.topicCount, 'virtual eviction releases applied projections');
    for (let i=0;i<3;i++) await delta('metadata');
    assert.equal(await page.evaluate(() => WsBoardVirtual.collapsedCount() <= 20), true);
    const cache = await page.evaluate(() => window.__wsBoardJsonStats.cache());
    assert(cache.unprotectedEntries <= 512 && cache.unprotectedBytes <= 4*1024*1024);
    assert.deepEqual(errors,[]);
    console.log('closed pagination retained; fragment cache within 512 / 4 MiB');
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1)});
