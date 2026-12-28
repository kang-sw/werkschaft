// Run by TestRailHoverUpdatesBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1800, height: 1000 }, locale: 'en-US' });
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.addInitScript(() => {
      window.railWire = [];
      const Native = window.WebSocket;
      window.WebSocket = class extends Native {
        constructor(...args) {
          super(...args);
          this.addEventListener('message', e => {
            const m = JSON.parse(e.data);
            if (m.event === 'rail-rows' || (m.event === 'region' && m.data.name === 'rail')) window.railWire.push(m);
          });
        }
      };
    });
    await page.goto(base + '/');
    const row = page.locator('#r-rail .rs[data-rid="livesession"]');
    await row.locator('.hbr').waitFor();
    await page.waitForTimeout(300);
    async function tabFocus(locator) {
      const targetHandle = await locator.elementHandle();
      const key = await page.evaluate(target => {
        const focusables = Array.from(document.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]), summary, [tabindex]:not([tabindex="-1"])'))
          .filter(el => el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden');
        const idx = focusables.indexOf(target);
        if (idx > 0) { focusables[idx - 1].focus(); return 'Tab'; }
        if (idx >= 0 && idx + 1 < focusables.length) { focusables[idx + 1].focus(); return 'Shift+Tab'; }
        return 'Tab';
      }, targetHandle);
      for (let i = 0; i < 10; i++) {
        await page.keyboard.press(key);
        if (await locator.evaluate(el => el === document.activeElement)) return;
      }
      throw new Error('tabFocus did not reach target');
    }
    assert.equal(await row.locator('.shp-source').count(), 0, 'initial hover source stays lazy');
    await update(); // establish the child/ask fixture before recording row identity
    assert.equal(await row.locator('.shp-source').count(), 0, 'unhovered delta does not materialize its source');
    await row.locator('.rl').focus();
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.evaluate(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; }), true, 'programmatic focus alone must not open hover card');
    await tabFocus(row.locator('.rl'));
    assert.equal(await row.locator('.rl').evaluate(el => el === document.activeElement && el.matches(':focus-visible')), true, 'Tab focus landed on .rl with :focus-visible');
    await page.locator('.shp').waitFor({ state: 'visible' });
    await page.evaluate(() => {
      const rail = document.querySelector('#r-rail');
      const ract = rail.querySelector('.rs[data-rid="livesession"] .ract');
      window.railBefore = {
        row: rail.querySelector('.rs[data-rid="livesession"]'),
        spinner: rail.querySelector('.rs[data-rid="livesession"] .hbr'),
        ract,
        ractAct: ract ? ract.getAttribute('data-act') : null,
        ractText: ract ? ract.textContent : null,
        ractMutations: 0,
        list: rail.querySelector('#rlist'), focus: document.activeElement,
        other: rail.querySelector('.rs[data-rid="boardsession"]'),
        hash: rail.getAttribute('data-h'), classMutations: 0
      };
      window.railObserver = new MutationObserver(ms => {
        window.railBefore.classMutations += ms.filter(m => m.type === 'attributes').length;
      });
      window.railObserver.observe(rail, { subtree: true, attributes: true, attributeFilter: ['class'] });
      window.ractObserver = new MutationObserver(ms => {
        window.railBefore.ractMutations += ms.length;
      });
      if (ract) window.ractObserver.observe(ract, { attributes: true, childList: true, characterData: true, subtree: true });
    });
    async function update(query = '') {
      const { at } = await (await fetch(updates + query)).json();
      await page.waitForFunction(at => {
        const applied = document.querySelector('#r-rail').getAttribute('data-h');
        return window.railWire.some(m => m.data.hash === applied &&
          (m.data.html?.includes(at) || m.data.rows?.some(r => r.html.includes(at))));
      }, at);
      return at;
    }
    const at = await update();
    await page.waitForFunction(at => document.querySelector('.shp').innerHTML.includes(at), at);
    assert.deepEqual(await page.evaluate(() => {
      const r = document.querySelector('#r-rail'), b = window.railBefore;
      return [r.querySelector('.rs[data-rid="livesession"]') === b.row,
        r.querySelector('.rs[data-rid="livesession"] .hbr') === b.spinner,
        r.querySelector('#rlist') === b.list, document.activeElement === b.focus,
        r.getAttribute('data-h') !== b.hash, b.classMutations];
    }), [true, true, true, true, true, 0], 'hover-only push keeps rows, spinner, scroll container and focus without re-marking');
    assert.deepEqual(await page.evaluate(() => {
      const ract = document.querySelector('#r-rail .rs[data-rid="livesession"] .ract');
      const b = window.railBefore;
      return [ract === b.ract, ract.getAttribute('data-act') === b.ractAct, ract.textContent === b.ractText, b.ractMutations];
    }), [true, true, true, 0], 'hover-only push leaves .ract untouched');
    await page.evaluate(() => { window.railObserver.disconnect(); window.ractObserver.disconnect(); });
    // Opening after another push also reads current evidence, not a cached card.
    await page.locator('body').click({ position: { x: 1000, y: 800 } });
    const reopenedAt = await update();
    await tabFocus(row.locator('.rl'));
    await page.waitForFunction(at => !document.querySelector('.shp').hidden && document.querySelector('.shp').innerHTML.includes(at), reopenedAt);
    // A genuine status change still lands, and becomes the next comparison baseline.
    await update('?idle=1');
    assert.equal(await page.evaluate(() => document.querySelector('#r-rail .rs[data-rid="boardsession"]') === window.railBefore.other), true, 'unchanged row survives a visible status delta');
    assert.equal(await row.locator('.hbr').count(), 0, 'real row update removes working state');
    assert.equal(await page.evaluate(() => document.querySelector('#r-rail .rs[data-rid="livesession"]') === window.railBefore.row), false);
    await update();
    await row.locator('.hbr').waitFor();
    await page.evaluate(() => { window.nextSpinner = document.querySelector('#r-rail .rs[data-rid="livesession"] .hbr'); });
    await update();
    assert.equal(await page.evaluate(() => document.querySelector('#r-rail .rs[data-rid="livesession"] .hbr') === window.nextSpinner), true);

    assert.ok(await page.evaluate(() => window.railWire.some(m => m.event === 'rail-rows' && m.data.rows.length === 1 && m.data.rows[0].key === 'livesession')), 'production connection opted into changed-row events');
    // Hidden tabs accumulate canonical inputs, not patches against stale DOM.
    await page.evaluate(() => {
      window.testHidden = true;
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => window.testHidden });
      // docHidden() (dashboard.js, ee85400c5) counts a document.hidden page as visible while it has
      // system focus, because a truly hidden tab or minimized window never does. Headless Chromium
      // always reports focus, so the stand-in for a real hide must drop focus along with visibility.
      document.hasFocus = () => !window.testHidden;
      // A real window hide also blurs the window; rail.js clearWindowFocus listens for window blur.
      window.dispatchEvent(new Event('blur'));
    });
    let finalAt;
    for (const query of ['?idle=1', '', '?idle=1']) {
      const { at } = await (await fetch(updates + query)).json(); finalAt = at;
      await page.waitForFunction(at => window.railWire.some(m => m.event === 'rail-rows' && m.data.rows.some(r => r.html.includes(at))), at);
    }
    assert.equal(await row.locator('.hbr').count(), 1, 'hidden deltas did not touch live DOM');
    await page.evaluate(() => { window.testHidden = false; document.dispatchEvent(new Event('visibilitychange')); });
    await page.waitForFunction(at => {
      const applied = document.querySelector('#r-rail').getAttribute('data-h');
      return window.railWire.some(m => m.data.hash === applied &&
        (m.data.html?.includes(at) || m.data.rows?.some(r => r.html.includes(at))));
    }, finalAt);
    assert.equal(await row.locator('.shp-source').count(), 0, 'hidden recovery keeps unhovered source lazy');
    await row.hover();
    await page.waitForFunction(at => document.querySelector('.shp')?.innerHTML.includes(at), finalAt);
    assert.equal(await row.locator('.hbr').count(), 0, 'newest hidden status applied');
    assert.equal(await page.evaluate(() => document.querySelector('#r-rail .rs[data-rid="boardsession"]') === window.railBefore.other), true, 'hidden accumulation keeps unchanged rows');

    // Synthetic helper fixtures demand sources through the document hover handler.
    await page.evaluate(() => {
      window.railTestDemand = row => {
        const matches = row.matches;
        row.matches = function(sel) { return sel === ':hover' || matches.call(this, sel); };
        row.dispatchEvent(new MouseEvent('mouseover', {bubbles: true}));
        row.matches = matches;
      };
    });
    // Exercise the helper with escaped content, reordered sources, and changed
    // hover attributes, independently of the fixture's particular row shape.
    await page.evaluate(() => {
      const root = document.createElement('div');
      const html = (a, b, stale = '', label = 'A') => '<div class="rs" data-rid="a"><b>' + label + '</b><template class="shp-source"' + stale + '>' + a + '</template></div>' +
        '<div class="rs" data-rid="b"><template class="shp-source">' + b + '</template></div>';
      root.hidden = true; document.body.appendChild(root);
      root.innerHTML = html('old A', 'old B');
      const patch = window.WsRail.hoverUpdates(root), a = root.children[0], b = root.children[1];
      a.classList.add('cur'); // client marks never become the comparison baseline
      root.insertBefore(b, a); // matching sources are keyed, not zipped in DOM order
      if (!patch(html('&lt;script&gt;A&lt;/script&gt;', 'new B', ' data-stale="1"'))) throw Error('hover update not handled');
      if (root.children[0] !== b || root.children[1] !== a || !a.classList.contains('cur')) throw Error('client state lost');
      if (a.querySelector('template') || b.querySelector('template')) throw Error('undemanded sources materialized');
      window.railTestDemand(a); window.railTestDemand(b);
      if (a.querySelector('template').content.textContent !== '<script>A</script>' || !a.querySelector('template').hasAttribute('data-stale')) throw Error('hover evidence/attributes stale');
      if (b.querySelector('template').innerHTML !== 'new B') throw Error('source assigned to wrong row');
      if (patch(html('A', 'B', '', 'changed'))) throw Error('real markup change swallowed');
      root.innerHTML = html('A', 'B', '', 'changed');
      if (!patch(html('new A', 'new B', '', 'changed'))) throw Error('full swap did not reset baseline');
      if (patch(html('newer A', 'newer B', '', 'changed').replace(/<template class="shp-source">newer A<\/template>/, ''))) throw Error('removed server source did not fall back');
      root.querySelector('template').remove();
      if (patch(html('newer A', 'newer B', '', 'changed'))) throw Error('missing source did not fall back');
      root.remove();
    });
    await page.evaluate(() => {
      const R = window.WsRail, doc = document;
      const row = (id, label, hover) => '<div class="rs" data-rid="' + id + '"><b>' + label + '</b><template class="shp-source">' + hover + '</template></div>';
      const raw = '<section>' + row('a', 'A', 'old') + row('b', 'B', 'old') + '</section>';
      const input = R.rowInputFull(raw, doc), root = doc.createElement('div'); root.innerHTML = raw;
      const a = root.querySelector('[data-rid="a"]'), b = root.querySelector('[data-rid="b"]');
      a.classList.add('cur');
      const next = R.rowInputPatch(input, { hash: 'next', order: ['a', 'b'], rows: [{ key: 'a', hash: 'a2', html: row('a', 'A', '&lt;script&gt;safe&lt;/script&gt;') }] }, doc);
      if (!next || R.mergeRows(root, input, next) !== false || root.querySelector('[data-rid="a"]') !== a || !a.classList.contains('cur') || root.querySelector('[data-rid="b"]') !== b) throw Error('hover delta lost client state');
      if (a.querySelector('template').content.textContent !== '<script>safe</script>' || root.querySelector('script')) throw Error('hover escaping lost');
      const reordered = R.rowInputPatch(next, { hash: 'order', order: ['b', 'a'], rows: [] }, doc);
      if (R.mergeRows(root, next, reordered) !== true || root.querySelector('section').firstChild !== b) throw Error('order-only delta lost keyed identity');
      if (input.rows.a.html.includes('safe') || next.order[0] !== 'a') throw Error('canonical input mutated');
      const bad = [null, { hash: 'x', order: ['a', 'a'], rows: [] }, { hash: 'x', order: ['a', 'missing'], rows: [] },
        { hash: 'x', order: ['a', 'b'], rows: [{ key: 'a', hash: 'h', html: row('b', 'wrong key', '') }] },
        { hash: 'x', order: ['a', 'b'], rows: [{ key: 'a', hash: 'h', html: row('a', 'A', '') + '<p>extra</p>' }] },
        { hash: 'x', order: ['a', 'b'], rows: [{ key: 'a', hash: 'h', html: row('a', 'A', '') }, { key: 'a', hash: 'h', html: row('a', 'A', '') }] }];
      if (bad.some(ev => R.rowInputPatch(input, ev, doc) !== null) || R.rowInputPatch(null, { hash: 'h', order: [], rows: [] }, doc) !== null) throw Error('uncertain baseline admitted');
      const changedShell = R.rowInputFull('<aside>' + row('a', 'A', '') + row('b', 'B', '') + '</aside>', doc);
      if (R.mergeRows(root, reordered, changedShell) !== null) throw Error('changed shell did not fall back');
      b.remove();
      if (R.mergeRows(root, reordered, next) !== null) throw Error('missing live row did not fall back');
      if (R.rowInputHTML(input) !== raw) throw Error('canonical full HTML not preserved');

      // Direct WsRail.mergeRows unit assertions for .ract in-place patching and fallback guards.
      const actRow = (id, { act = null, text = '', extraAttr = '', inner = null, ractCls = 'ract', working = true, lastTool = 1000, hover = 'h1', includeRact = true } = {}) => {
        const hbr = working ? '<span class="hbr"><svg class="ws-ring-svg" viewBox="0 0 28 19" aria-hidden="true">' +
          ['ws-ring-trk', 'ws-ring-tail', 'ws-ring-head'].map(cls =>
            '<rect class="' + cls + '" x="0.75" y="0.75" width="26.5" height="17.5" rx="5.75" pathLength="80"></rect>').join('') +
          '</svg></span>' : '';
        const attr = (act !== null ? ' data-act="' + act + '"' : '') + extraAttr;
        const body = inner !== null ? inner : text;
        const ractHtml = includeRact ? '<span class="' + ractCls + '"' + attr + '>' + body + '</span>' : '';
        return '<div class="rs" data-rid="' + id + '"><div class="drbody"><div class="s1">' +
          '<a class="rl" href="/s/' + id + '"><span class="hb" data-h="pi">' + hbr + '</span><span class="rid">' + id + '</span></a>' +
          '<a class="drtail" href="/s/' + id + '">' + ractHtml + '<span class="drslot"><time class="when t" data-ms="' + lastTool + '">1m</time></span></a>' +
          '</div></div><template class="shp-source">' + hover + '</template></div>';
      };
      const wrap = (aHtml, bHtml) => '<section>' + aHtml + bHtml + '</section>';
      const root2 = doc.createElement('div');
      doc.body.appendChild(root2);
      try {
        const raw2 = wrap(actRow('a', { act: 'working', text: 'Working', hover: 'h0' }), actRow('b', { act: null, text: '', working: false, hover: 'hb0' }));
        root2.innerHTML = raw2;
        let curInput = R.rowInputFull(raw2, doc);
        const rowA = root2.querySelector('[data-rid="a"]');
        const hbrA = rowA.querySelector('.hbr');
        const headA = hbrA.querySelector('.ws-ring-head');
        if (hbrA.querySelectorAll('rect[pathLength="80"]').length !== 3) throw Error('working fixture lacks SVG track/tail/head');
        const ractA = rowA.querySelector('.ract');
        const rlA = rowA.querySelector('.rl');
        rowA.classList.add('cur');
        rlA.focus();
        let classMuts = 0;
        const clsObs = new MutationObserver(ms => { classMuts += ms.length; });
        clsObs.observe(root2, { subtree: true, attributes: true, attributeFilter: ['class'] });

        // Stage transitions patch .ract in-place without replacing .rs/.hbr or mutating class.
        for (const [stageAct, stageText, hoverVal] of [
          ['tool', 'Running tool', 'h1'],
          ['reply', 'Replying', 'h2'],
          ['compacting', 'Compacting', 'h3'],
          ['subagent', 'Subagent', 'h3'], // same template.shp-source: template node stays untouched!
          [null, '', 'h4'],
          ['working', 'Working', 'h5'],
        ]) {
          const prevTpl = rowA.querySelector(':scope > template.shp-source');
          const sameHover = prevTpl.innerHTML === hoverVal;
          const nextIn = R.rowInputPatch(curInput, {
            hash: 's-' + stageAct + '-' + hoverVal,
            order: ['a', 'b'],
            rows: [{ key: 'a', hash: 'ra-' + stageAct, html: actRow('a', { act: stageAct, text: stageText, hover: hoverVal }) }]
          }, doc);
          if (!nextIn || R.mergeRows(root2, curInput, nextIn) !== false) throw Error('stage transition did not patch in-place: ' + stageAct);
          if (root2.querySelector('[data-rid="a"]') !== rowA) throw Error('stage transition replaced .rs: ' + stageAct);
          if (rowA.querySelector('.hbr') !== hbrA) throw Error('stage transition replaced .hbr: ' + stageAct);
          if (rowA.querySelector('.ws-ring-head') !== headA) throw Error('stage transition replaced SVG chase head: ' + stageAct);
          if (rowA.querySelector('.ract') !== ractA) throw Error('stage transition replaced .ract: ' + stageAct);
          if (!rowA.classList.contains('cur')) throw Error('stage transition lost .cur: ' + stageAct);
          if (doc.activeElement !== rlA) throw Error('stage transition lost .rl focus: ' + stageAct);
          if (ractA.getAttribute('data-act') !== stageAct || ractA.textContent !== stageText) throw Error('stage transition content mismatch: ' + stageAct);
          if (sameHover && rowA.querySelector(':scope > template.shp-source') !== prevTpl) throw Error('unchanged shp-source was unnecessarily replaced');
          if (!sameHover && rowA.querySelector(':scope > template.shp-source').innerHTML !== hoverVal) throw Error('changed shp-source not updated');
          curInput = nextIn;
        }
        if (clsObs.takeRecords().length + classMuts !== 0) throw Error('stage transitions mutated class attribute');
        clsObs.disconnect();

        // Hover-only push leaves .ract untouched (zero mutations on .ract).
        const ractObs = new MutationObserver(() => {});
        ractObs.observe(ractA, { attributes: true, childList: true, characterData: true, subtree: true });
        const hoverOnlyIn = R.rowInputPatch(curInput, {
          hash: 'h-only', order: ['a', 'b'],
          rows: [{ key: 'a', hash: 'ra-ho', html: actRow('a', { act: 'working', text: 'Working', hover: 'h6' }) }]
        }, doc);
        if (R.mergeRows(root2, curInput, hoverOnlyIn) !== false) throw Error('hover-only with .ract fell back');
        if (ractObs.takeRecords().length !== 0) throw Error('hover-only mutated .ract');
        ractObs.disconnect();
        curInput = hoverOnlyIn;

        // Validate-before-mutate: if row b fails validation, row a's .ract is not mutated.
        const badB = { shell: curInput.shell, order: ['a', 'b'], rows: { a: { html: actRow('a', { act: 'reply', text: 'Replying', hover: 'h7' }) }, b: { html: '<p>bad</p>' } } };
        if (R.mergeRows(root2, curInput, badB) !== null) throw Error('invalid sibling row did not abort mergeRows');
        if (ractA.getAttribute('data-act') !== 'working' || ractA.textContent !== 'Working') throw Error('aborted mergeRows mutated row a');

        // Fallbacks to full .rs replacement (returns true, replaces .rs):
        const assertFallback = (label, nextOpts, beforeMut) => {
          const prevNode = root2.querySelector('[data-rid="a"]');
          if (beforeMut) beforeMut(prevNode);
          const patched = R.rowInputPatch(curInput, {
            hash: 'fb-' + label, order: ['a', 'b'],
            rows: [{ key: 'a', hash: 'ra-' + label, html: actRow('a', nextOpts) }]
          }, doc);
          if (!patched) throw Error('patch invalid for fallback ' + label);
          const res = R.mergeRows(root2, curInput, patched);
          if (res !== true) throw Error('expected full .rs fallback (true) for ' + label + ', got ' + res);
          if (root2.querySelector('[data-rid="a"]') === prevNode) throw Error('expected .rs replacement for ' + label);
          curInput = patched;
        };
        assertFallback('extra-attr', { act: 'tool', text: 'Running tool', extraAttr: ' title="nope"', hover: 'h8' });
        assertFallback('reset-1', { act: 'working', text: 'Working', hover: 'h9' });
        assertFallback('element-child', { act: 'tool', text: '', inner: '<b>Running</b>', hover: 'h10' });
        assertFallback('reset-2', { act: 'working', text: 'Working', hover: 'h11' });
        assertFallback('missing-live-ract', { act: 'reply', text: 'Replying', hover: 'h12' }, node => node.querySelector('.ract').remove());
        assertFallback('drifted-live-class', { act: 'compacting', text: 'Compacting', hover: 'h13' }, node => node.querySelector('.ract').classList.add('extra'));
        assertFallback('lasttool-advance', { act: 'compacting', text: 'Compacting', lastTool: 2000, hover: 'h14' });
        assertFallback('working-to-idle', { act: null, text: '', working: false, lastTool: 2000, hover: 'h15' });
        assertFallback('idle-to-working', { act: 'working', text: 'Working', working: true, lastTool: 2000, hover: 'h16' });
        assertFallback('stray-live-attr', { act: 'reply', text: 'Replying', working: true, lastTool: 2000, hover: 'h16' }, node => node.querySelector('.ract').setAttribute('title', 'unexpected'));
        const replacedRact = root2.querySelector('[data-rid="a"] .ract');
        if (!replacedRact || replacedRact.hasAttribute('title') || replacedRact.getAttribute('data-act') !== 'reply' || replacedRact.textContent !== 'Replying') {
          throw Error('stray live .ract attribute was not cleared by full .rs replacement');
        }
      } finally {
        root2.remove();
      }
    });

    // Live fixture .ract stage transitions with LastTool held fixed: thinking -> toolprep -> tool -> reply -> compacting -> thinking,
    // plus subagent transitions (tool -> subagent -> compacting -> subagent) and fallback on LastTool advance & working->idle.
    await update('?stage=thinking');
    await row.locator('.hbr').waitFor();
    assert.deepEqual(await row.locator('.ract').evaluate(e => [e.getAttribute('data-act'), e.textContent]), ['working', 'Working'], 'baseline working stage');
    await row.locator('.rl').focus();
    await page.evaluate(() => {
      const rail = document.querySelector('#r-rail');
      const rs = rail.querySelector('.rs[data-rid="livesession"]');
      window.stageBefore = {
        row: rs, spinner: rs.querySelector('.hbr'), ract: rs.querySelector('.ract'),
        list: rail.querySelector('#rlist'), focus: document.activeElement, classMutations: 0,
      };
      window.stageObs = new MutationObserver(ms => {
        window.stageBefore.classMutations += ms.filter(m => m.type === 'attributes').length;
      });
      window.stageObs.observe(rail, { subtree: true, attributes: true, attributeFilter: ['class'] });
    });
    for (const [q, wantAct, wantText] of [
      ['?stage=toolprep', 'tool', 'Running tool'],
      ['?stage=tool', 'tool', 'Running tool'],
      ['?stage=reply', 'reply', 'Replying'],
      ['?stage=compacting', 'compacting', 'Compacting'],
      ['?stage=thinking', 'working', 'Working'],
    ]) {
      await update(q);
      assert.deepEqual(await page.evaluate(() => {
        const rail = document.querySelector('#r-rail'), b = window.stageBefore;
        const rs = rail.querySelector('.rs[data-rid="livesession"]');
        const ract = rs.querySelector('.ract');
        return [rs === b.row, rs.querySelector('.hbr') === b.spinner, ract === b.ract,
          rail.querySelector('#rlist') === b.list, document.activeElement === b.focus,
          b.classMutations, ract.getAttribute('data-act'), ract.textContent];
      }), [true, true, true, true, true, 0, wantAct, wantText], 'live stage transition ' + q + ' patches .ract in-place');
    }
    await page.evaluate(() => window.stageObs.disconnect());

    // Live subagent transitions with steady subagent badge and fixed LastTool.
    await update('?stage=tool_sub');
    await row.locator('.sbn').waitFor();
    await row.locator('.rl').focus();
    await page.evaluate(() => {
      const rail = document.querySelector('#r-rail');
      const rs = rail.querySelector('.rs[data-rid="livesession"]');
      window.subBefore = {
        row: rs, spinner: rs.querySelector('.hbr'), ract: rs.querySelector('.ract'),
        focus: document.activeElement, classMutations: 0,
      };
      window.subObs = new MutationObserver(ms => {
        window.subBefore.classMutations += ms.filter(m => m.type === 'attributes').length;
      });
      window.subObs.observe(rail, { subtree: true, attributes: true, attributeFilter: ['class'] });
    });
    for (const [q, wantAct, wantText] of [
      ['?stage=subagent', 'subagent', 'Subagent'],
      ['?stage=compacting_sub', 'compacting', 'Compacting'],
      ['?stage=subagent', 'subagent', 'Subagent'],
    ]) {
      await update(q);
      assert.deepEqual(await page.evaluate(() => {
        const rail = document.querySelector('#r-rail'), b = window.subBefore;
        const rs = rail.querySelector('.rs[data-rid="livesession"]');
        const ract = rs.querySelector('.ract');
        return [rs === b.row, rs.querySelector('.hbr') === b.spinner, ract === b.ract,
          document.activeElement === b.focus, b.classMutations,
          ract.getAttribute('data-act'), ract.textContent];
      }), [true, true, true, true, 0, wantAct, wantText], 'live subagent transition ' + q + ' patches .ract in-place');
    }
    await page.evaluate(() => window.subObs.disconnect());

    // LastTool data-ms advance falls back to full .rs replacement.
    await update('?stage=subagent&lasttool=advance');
    assert.equal(await page.evaluate(() => document.querySelector('#r-rail .rs[data-rid="livesession"]') === window.subBefore.row), false, 'LastTool advance replaces .rs');

    // Working -> idle with fixed LastTool falls back to full .rs replacement and clears .ract.
    await update('?stage=thinking');
    await page.evaluate(() => { window.beforeIdleRow = document.querySelector('#r-rail .rs[data-rid="livesession"]'); });
    await update('?stage=idle_fixed');
    assert.deepEqual(await page.evaluate(() => {
      const rs = document.querySelector('#r-rail .rs[data-rid="livesession"]');
      const ract = rs.querySelector('.ract');
      return [rs === window.beforeIdleRow, rs.querySelectorAll('.hbr').length, ract.getAttribute('data-act'), ract.textContent];
    }), [false, 0, null, ''], 'working->idle replaces .rs and clears .ract');

    await row.locator('.rl').hover();
    await update('?asks=2');
    await page.waitForFunction(() => document.querySelector('.shp .rhc-metric.asks b')?.textContent === '2');
    assert.equal(await page.locator('.shp .rhc-metric.sub + .rhc-metric.asks').count(), 1);
    assert.ok(await page.locator('.shp .rhc-metric.asks').evaluate(n => {
      const a = n.getBoundingClientRect(), b = n.previousElementSibling.getBoundingClientRect();
      const css = getComputedStyle(n);
      return a.left >= b.right && Math.abs(a.top - b.top) < 2 && css.backgroundColor === 'rgb(91, 58, 28)' && css.borderTopWidth === '0px';
    }), 'amber capsule follows children on the same line');

    // Clicking .rl with pointer moved away must NOT open .rpop.shp (even across SSE updates).
    await page.mouse.move(1000, 800);
    await page.waitForFunction(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; });
    await row.locator('.rl').click();
    await page.mouse.move(1000, 800);
    await update('?asks=1');
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.evaluate(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; }), true, 'clicking .rl with pointer outside rail keeps hover card hidden');

    // Genuine Tab focus opens .rpop.shp, and blur -> window reactivation focusin keeps it hidden.
    await tabFocus(row.locator('.rl'));
    await page.locator('.shp').waitFor({ state: 'visible' });
    await page.mouse.move(1000, 800);
    await page.evaluate(() => {
      window.dispatchEvent(new Event('blur'));
      window.dispatchEvent(new Event('focus'));
      const link = document.querySelector('#r-rail .rs[data-rid="livesession"] .rl');
      if (link) link.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    });
    await update('?asks=2');
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.evaluate(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; }), true, 'blur/refocus with pointer outside rail keeps hover card hidden');

    // Genuine hover still opens .rpop.shp and moving pointer away hides it.
    await row.locator('.rl').hover();
    await page.locator('.shp').waitFor({ state: 'visible' });
    await page.mouse.move(1000, 800);
    await page.waitForFunction(() => { const p = document.querySelector('.rpop.shp'); return !p || p.hidden; });

    assert.deepEqual(errors, []);
    console.log('PASS: keyed deltas preserve unchanged rows, order and hidden accumulation; hover-only updates keep row/spinner identity and fresh cards; real changes still swap');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
