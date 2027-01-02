'use strict';
// Run through TestDashboardHistoryWaterfallBrowser against its temporary
// daemon. Session switches (cold, then warm) through the real shell rail
// never click ▲: every automatic /topic read must be bounded (before+limit,
// tail or entry), its answer within 200 logical units per topic or one body, and
// L8's counters must show no snapshot, full-board view or full-entry scan.
// Then the explicit flows: earlier panel body (entry=), deferred reveal
// (tail=), fill (up to four pages), live derived refresh (50 eager entries),
// restore on remount (one clamped page), and the target jump,
// remote panel card on the legacy whole-topic shape; the Ctrl+K palette
// asks GET /board/search and reads no /topic or /board/topics.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, side, A, B] = process.argv.slice(2);
const sleep = ms => new Promise(r => setTimeout(r, ms));
const counts = async () => (await fetch(side + '/__l8_counts')).json();
const reset = () => fetch(side + '/__l8_reset', {method: 'POST'});
const table = [], log = [];
// The "fill" topic (waterfallBoard): e5801..e7210 in batches of fillRun
// (15). Each batch starts with an owner input. The live batch ends
// with a reply outside the fold. Row 7 is the deep-history needle.
const FILL_FIRST = 2100 + 1200 + 1200 + 1300 + 1, FILL_LAST = FILL_FIRST + 1409, FILL_RUN = 15;
const unitsIn = html => (html.match(/class="timeline-row"/g) || []).length;
const membersIn = html => entriesIn(html) + [...html.matchAll(/\bdata-entries="([^"]+)"/g)]
  .reduce((n, match) => n + match[1].split(' ').length, 0);
const entriesIn = html => (String(html || '').match(/<article[^>]*\bdata-entry="e\d+"/g) || []).length;

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    const context = await browser.newContext({viewport: {width: 1440, height: 1000}, locale: 'en-US', reducedMotion: 'reduce'});
    // A cached topic can remount without a board/topics fetch. Observe
    // the history host at dispatch so only a real remount resets a cursor.
    await context.addInitScript(() => {
      const fetch = window.fetch;
      window.fetch = function (url, init) {
        if (typeof url === 'string' && /^\/s\/[^/]+\/topic\?.*&before=/.test(url)) {
          const query = new URL(url, location.href).searchParams;
          const name = query.get('name');
          const host = document.querySelector('.wb-history[data-history="' + CSS.escape(name) + '"]');
          if (host?._wbRollingOwner) {
            const headers = new Headers(init?.headers);
            headers.set('X-Test-History', host._wbRollingOwner);
            // A neighbor can lose its entire history host while the read is in flight.
            if (name === 'panels' && !query.has('stubs') && !query.has('fold')) {
              const id = 'e' + (Number(query.get('before')) - 1);
              headers.set('X-Test-Panel-Target', id + '/' + host.querySelectorAll('#' + id).length);
            }
            init = { ...init, headers };
          }
        }
        return fetch.call(this, url, init);
      };
    });
    await context.addCookies([JSON.parse(process.env.WS_WHITEBOARD_TEST_COOKIE)]);
    const tab = await context.newPage(), errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    let inflight = 0, last = Date.now();
    const watched = r => /\/s\/[^/]+\/(?:fragment|topic|board\/topics|board\/search)\b/.test(new URL(r.url()).pathname);
    tab.on('request', r => {
      if (!watched(r)) return;
      inflight++; last = Date.now();
      const u = new URL(r.url());
      r._rec = {path: u.pathname, query: u.search.slice(1), kind: u.pathname.replace(/^\/s\/[^/]+\//, ''), rid: u.pathname.split('/')[2], start: Date.now()};
      r._rec.owner = r.headers()['x-test-history'];
      r._rec.panelTarget = r.headers()['x-test-panel-target'];
      log.push(r._rec);
    });
    const finish = async (r, failed) => {
      if (!r._rec) return;
      const rec = r._rec;
      try {
        const res = failed ? null : await r.response();
        if (res) {
          rec.status = res.status();
          rec.serverTiming = res.headers()['server-timing'] || '';
          const t = r.timing();
          rec.ttfb = t.responseStart >= 0 && t.requestStart >= 0 ? +(t.responseStart - t.requestStart).toFixed(1) : null;
          rec.wire = (await r.sizes()).responseBodySize;
          const body = await res.body().catch(() => Buffer.alloc(0));
          rec.bytes = body.length;
          if (rec.kind === 'topic' || rec.kind === 'board/search') { try { rec.body = JSON.parse(body.toString('utf8')); } catch {} }
        } else rec.failed = true;
        rec.total = Date.now() - rec.start;
      } finally { inflight--; last = Date.now(); }
    };
    const sockets = [];
    tab.on('websocket', ws => {
      const rec = {url: ws.url(), frames: []};
      sockets.push(rec);
      ws.on('framereceived', f => { const s = String(f.payload); const m = s.match(/"name":"([^"]+)"/); rec.frames.push((m ? m[1] : '?') + ':' + s.length + (/restore-trigger-line/.test(s) ? ':TRIGGER' : '')); });
    });
    tab.on('requestfinished', r => finish(r, false));
    tab.on('requestfailed', r => finish(r, true));
    const frame = async () => (await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame());
    async function settle(quiet = 1500, max = 90000) {
      const t0 = Date.now();
      for (;;) {
        await sleep(100);
        if (inflight === 0 && Date.now() - last >= quiet) {
          const f = await frame();
          const busy = await f.evaluate(() => !!document.querySelector('[data-loading], [data-wb-history-placeholder]')).catch(() => true);
          if (!busy) return;
        }
        assert(Date.now() - t0 < max, 'page settles');
      }
    }
    async function open(rid) {
      const row = tab.locator(`.rs[data-rid="${rid}"] .rl`);
      if (!await row.isVisible() && await tab.locator('#railbtn').isVisible()) await tab.locator('#railbtn').click();
      await row.click();
      await tab.waitForFunction(rid => {
        const f = document.querySelector('iframe.sframe.on');
        return f && f.contentDocument && f.contentDocument.documentElement.getAttribute('data-rid') === rid &&
          f.contentDocument.querySelector('section.topic[data-topic]');
      }, rid, {timeout: 60000});
      await settle();
    }
    // Scroll the board as a reader does until a topic is in view; a
    // virtualized board keeps far topics out of the DOM.
    async function toTopic(name, block) {
      const where = () => page.evaluate(n => {
        const s = document.querySelector(`section.topic[data-topic="${n}"]`), c = document.getElementById('bcol');
        const r = s && s.getBoundingClientRect();
        return {seen: !!r && r.height > 0 && r.bottom > 0 && r.top < innerHeight, top: c.scrollTop, max: c.scrollHeight - c.clientHeight};
      }, name);
      let w = await where();
      for (let i = 0; i < 40 && !w.seen && w.top > 0; i++) { await tab.mouse.move(700, 500); await tab.mouse.wheel(0, -4000); await sleep(200); w = await where(); }
      for (let i = 0; i < 80 && !w.seen; i++) { await tab.mouse.move(700, 500); await tab.mouse.wheel(0, 500); await sleep(150); w = await where(); }
      assert(w.seen, name + ' scrolled into view');
      await page.evaluate(([n, b]) => document.querySelector(`section.topic[data-topic="${n}"]`).scrollIntoView({block: b}), [name, block || 'end']);
      await settle();
    }
    const topicReads = list => list.filter(r => r.kind === 'topic');
    const shape = r => {
      const q = new URLSearchParams(r.query), keys = [...new Set(q.keys())].sort().join(',');
      if (q.has('fold')) return 'fold';
      if (q.has('entry')) return 'entry';
      if (q.has('tail')) return 'tail';
      if (keys === 'before,limit,name' && [...q].length === 3) return 'derived';
      if (q.has('before') && q.has('limit')) return 'before';
      if (q.has('after') && q.has('limit')) return 'after';
      if (q.has('target')) return 'target';
      return keys === 'name' ? 'full' : 'other:' + keys;
    };
    // The eager tail is bounded in entries. A range is bounded in
    // logical units, each stub accounting for at most 200 members.
    function bounded(r) {
      const b = r.body || {};
      switch (shape(r)) {
        case 'entry': return typeof b.body_html === 'string' && !b.topics && !b.rows_html;
        case 'tail': return Array.isArray(b.topics) && b.topics.every(t => entriesIn(t.html) <= 200);
        case 'derived': {
          const q = new URLSearchParams(r.query), html = b.rows_html;
          // Both fixture topics have contiguous, renderable events.
          // A stub would omit the target of the derived patch.
          const last = +q.get('before') - 1;
          return q.get('limit') === '50' && b.topic === q.get('name') && !b.fold && !b.topics &&
            b.last_seq === last && b.first_seq === last - 49 &&
            typeof html === 'string' && entriesIn(html) === 50 && membersIn(html) === 50 &&
            html.includes('id="e' + last + '"') && r.bytes > 0 && r.bytes <= 128 * 1024;
        }
        case 'before': case 'after': {
          const q = new URLSearchParams(r.query), html = b.rows_html;
          return q.get('stubs') === '1' && !b.fold && !b.topics && typeof html === 'string' &&
            r.bytes > 0 && r.bytes <= 1024 * 1024 &&
            unitsIn(html) <= Math.min(200, +q.get('limit')) && membersIn(html) <= 800 &&
            [...html.matchAll(/\bdata-entries="([^"]+)"/g)].every(m => m[1].split(' ').length <= 200);
        }
        default: return false;
      }
    }
    const phaseCounts = {};
    function zero(c, phase) {
      phaseCounts[phase] = c;
      const bad = [];
      for (const s of ['state-snapshot', 'entries-full-load', 'display-summary-rebuild']) if (c.board[s]) bad.push('board ' + s + '=' + c.board[s]);
      for (const s of ['build-view/full', 'build-projected-view/full']) if (c.source[s] || c.board[s]) bad.push(s + '=' + (c.source[s] || 0) + '/' + (c.board[s] || 0));
      if (c.rows['topic-entries-read']) bad.push('topic-entries-read=' + c.rows['topic-entries-read']);
      assert.deepEqual(bad, [], phase + ': no snapshot, full-board view or full-entry scan ' + JSON.stringify(c));
    }
    function checkFill(pages, name, phase) {
      assert(pages.length > 0 && pages.length <= 4, phase + ': ' + name + ' page ceiling');
      let before, units = 0;
      for (const page of pages) {
        const q = new URLSearchParams(page.query);
        assert.equal(q.get('name'), name);
        assert.equal(shape(page), 'before');
        assert.equal(q.get('limit'), '50');
        assert.equal(page.status, 200);
        assert(bounded(page), phase + ': bounded response');
        if (before !== undefined) assert.equal(+q.get('before'), before, 'next request follows the raw cursor');
        before = page.body.first_seq;
        assert(before > 0 && before < +q.get('before'), 'page advances the raw cursor');
        units += unitsIn(page.body.rows_html);
      }
      assert(units <= 200, phase + ': logical unit ceiling');
    }
    const filled = new Set();
    function automatic(list, phase) {
      for (const r of topicReads(list)) {
        assert(['entry', 'tail', 'before'].includes(shape(r)), `${phase}: automatic /topic is bounded: ${r.query}`);
        assert.equal(r.status, 200, `${phase}: ${r.query} answered`);
        assert(bounded(r), `${phase}: ${r.query} answer within its bound`);
      }
      // Scrolling can evict and remount a topic in the same phase.
      // Each unit has its own fill budget. A remounted topic can instead
      // restore its previously loaded entries in one clamped request.
      const pages = new Map(), remounted = new Set();
      function check(name) {
        const reads = pages.get(name);
        if (!reads) return;
        pages.delete(name);
        const limit = +new URLSearchParams(reads[0].query).get('limit');
        if (phase === 'restore' || (limit !== 50 && remounted.has(name) && filled.has(name))) {
          assert.equal(reads.length, 1, phase + ': one restore page for ' + name);
          assert(limit >= 50 && limit <= 200, phase + ': clamped restore for ' + name);
          return;
        }
        checkFill(reads, name, phase);
        if (reads.length > 1) filled.add(name);
      }
      for (const r of list) {
        const q = new URLSearchParams(r.query);
        if (r.kind === 'board/topics') {
          for (const name of q.getAll('name')) {
            check(name);
            remounted.add(name);
          }
        } else if (r.kind === 'topic' && shape(r) === 'before') {
          const name = q.get('name');
          const prior = pages.get(name)?.at(-1);
          if (prior?.owner && r.owner && prior.owner !== r.owner) {
            console.log('REMOUNT', name, prior.owner, r.owner, prior.query, r.query);
            check(name);
            remounted.add(name);
          }
          if (!pages.has(name)) pages.set(name, []);
          pages.get(name).push(r);
        }
      }
      for (const name of pages.keys()) check(name);
    }
    const record = (phase, list) => list.forEach(r => table.push({phase, kind: r.kind, query: r.query, status: r.status, ttfb: r.ttfb, total: r.total, bytes: r.bytes, wire: r.wire, serverTiming: r.serverTiming,
      answer: r.kind === 'topic' ? (r.body && r.body.topics ? r.body.topics.map(t => t.name + ':' + entriesIn(t.html)).join(' ') : r.body && r.body.rows_html !== undefined ? 'units:' + unitsIn(r.body.rows_html) + ',members:' + membersIn(r.body.rows_html) : r.body && r.body.body_html !== undefined ? 'body:' + String(r.body.body_html).length : '') : ''}));

    // Start on the small session; then the measured session, cold.
    await tab.goto(base + '/s/' + B, {waitUntil: 'domcontentloaded'});
    await tab.locator('iframe.sframe.on').waitFor();
    await settle();
    await reset();
    let mark = log.length;
    await open(A);
    const cold = log.slice(mark), coldCounts = await counts();
    record('cold', cold);
    automatic(cold, 'cold');
    zero(coldCounts, 'cold');
    assert(cold.some(r => r.kind === 'fragment' || r.kind === 'board/topics'), 'cold switch reads the session fragment or board units');

    // Warm: away and back.
    await open(B);
    await reset();
    mark = log.length;
    await open(A);
    const warm = log.slice(mark), warmCounts = await counts();
    record('warm', warm);
    automatic(warm, 'warm');
    zero(warmCounts, 'warm');

    let page = await frame();
    const deferred = await page.evaluate(() => [...document.querySelectorAll('template[data-history-topic]')].map(t => [t.getAttribute('data-history-topic'), t.hasAttribute('data-lazy')]));
    assert(deferred.length > 0, 'the board defers closed topics past the cap');

    // Deferred closed topics: revealed at the board bottom, they arrive as
    // tail sections only.
    await reset();
    mark = log.length;
    const stateTrigger = page.locator('.board-state-trigger');
    if (await stateTrigger.isVisible()) await stateTrigger.click();
    await page.locator('[role="radio"][data-filter="all"]:visible').click();
    // The reader scrolls the board to its end: the deferred chain's host
    // (the closed-more button) enters the window and its watch fires.
    for (let i = 0; i < 20 && await page.evaluate(() => !!document.querySelector('template[data-history-topic][data-lazy]')); i++) {
      await tab.mouse.move(700, 500);
      await tab.mouse.wheel(0, 4000);
      await sleep(250);
    }
    await settle();
    const reveal = log.slice(mark);
    record('deferred-reveal', reveal);
    automatic(reveal, 'deferred reveal');
    zero(await counts(), 'deferred reveal');
    const tails = topicReads(cold.concat(warm, reveal)).filter(r => shape(r) === 'tail');
    const asked = new Set(tails.flatMap(r => new URLSearchParams(r.query).getAll('name')));
    assert(deferred.every(([n]) => asked.has(n)), 'every deferred closed topic was asked by tail=: ' + [...asked].join(','));
    assert(tails.every(r => new URLSearchParams(r.query).get('tail') === '50' && new URLSearchParams(r.query).getAll('name').length <= 256), 'tail=50, at most 256 names');
    assert.equal(await page.evaluate(() => document.querySelectorAll('template[data-history-topic][data-lazy]').length), 0, 'deferred templates materialized');

    // Fill: the "fill" topic, revealed, fills to visible height or its ceiling.
    await reset();
    mark = log.length;
    await toTopic('fill');
    const fillReveal = log.slice(mark);
    record('fill-reveal', fillReveal);
    automatic(fillReveal, 'fill reveal');
    zero(await counts(), 'fill reveal');
    assert(filled.has('long-a') || filled.has('long-b'), 'short summaries continue past one 800-row scan in a single fill');
    assert(topicReads(cold.concat(warm, reveal, fillReveal)).some(r => shape(r) === 'before' &&
      new URLSearchParams(r.query).get('name') === 'fill' && unitsIn(r.body.rows_html) === 50 &&
      membersIn(r.body.rows_html) === 50 * FILL_RUN), 'a 50-unit fill represents 750 entries');
    // Earlier panel version: entry= only. The served tail holds anchors
    // (the current line, the latest panel); the reader's ▲ brings the earlier
    // versions in bounded before= pages, with lazy bodies.
    await reset();
    mark = log.length;
    await toTopic('panels');
    const panelsReveal = log.slice(mark);
    record('panels-reveal', panelsReveal);
    automatic(panelsReveal, 'panels reveal');
    zero(await counts(), 'panels reveal');
    await reset();
    mark = log.length;
    await page.locator('section.topic[data-topic="panels"] .history-live > .history-gap[data-lazy] button[data-load="up"]').last().click();
    await settle();
    const up = log.slice(mark);
    record('panels-up', up);
    checkFill(topicReads(up), 'panels', '▲');
    zero(await counts(), 'panels ▲');
    await reset();
    // v1 came from the explicit range (eager panel markup). Scroll back
    // to the served tail for lazy v2, which may now be in a row spacer.
    assert(topicReads(up).some(r => r.body.rows_html.includes('id="e5621"')));
    await page.locator('section.topic[data-topic="panels"] .history-live').evaluate(n => n.scrollIntoView({block: 'end'}));
    await page.locator('#e5799 .entry-body[data-lazy]').waitFor({state: 'attached'});
    const lazyBodies = await page.evaluate(() => document.querySelectorAll('section.topic[data-topic="panels"] .entry-body[data-lazy]').length);
    assert(lazyBodies >= 1, 'earlier panel versions render lazy bodies');
    const fold = page.locator('section.topic[data-topic="panels"] div.entry-panel:has(> .entry-body[data-lazy]) > .entry-panel-head').first();
    await fold.scrollIntoViewIfNeeded();
    await settle();
    mark = log.length;
    await fold.click();
    await settle();
    const opened = log.slice(mark);
    record('panel-version', opened);
    assert.deepEqual(topicReads(opened).map(shape), ['entry'], 'opening an earlier version reads only its entry body: ' + opened.map(r => r.query).join(' | '));
    assert.equal(topicReads(opened)[0].query, 'name=panels&entry=e5799');
    assert(bounded(topicReads(opened)[0]), 'one body');
    assert.equal(await page.evaluate(() => {
      const d = [...document.querySelectorAll('section.topic[data-topic="panels"] div.entry-panel[data-open]')].find(d => d.querySelector(':scope > .entry-body'));
      const b = d && d.querySelector(':scope > .entry-body');
      return !!b && !b.hasAttribute('data-lazy') && /plan-version-[12]-needle/.test(b.innerHTML);
    }), true, 'the earlier version body is filled');
    zero(await counts(), 'panel version');

    // Back at the fill topic: the reader reads its bottom when the write lands.
    await toTopic('fill');
    // Expose the reply that the write will move behind the gap, including
    // when it initially sits inside a collapsed run.
    const tail = page.locator('section.topic[data-topic="fill"] .history-live');
    const reply = tail.locator('.wb-entry.agent').last();
    const closed = reply.locator('xpath=ancestor::details[not(@open)]/summary');
    if (await closed.count()) await closed.first().click();
    await reply.waitFor({state: 'visible'});
    await reply.evaluate(el => el.scrollIntoView({block: 'end'}));
    await settle();
    const fillState = () => page.evaluate(() => {
      const s = document.querySelector('section.topic[data-topic="fill"]');
      const live = s.querySelector('.history-live');
      return {entries: [...live.querySelectorAll('details[data-stub="1"], .wb-entry[id]')]
          .flatMap(n => n.dataset.entries ? n.dataset.entries.split(' ') : n.closest('[data-stub]') ? [] : [n.id]),
        rows: [...live.children].filter(n => n.matches('.timeline-row')).map(n => n.getAttribute('data-row')),
        gap: (g => g && [g.getAttribute('data-before'), g.hasAttribute('data-lazy')])(live.querySelector(':scope > .history-gap')),
        bottom: [...live.children].filter(n => n.matches('.timeline-row')).slice(-3).map(n => n.getAttribute('data-row'))};
    });
    const beforeUpdate = await fillState();
    assert.equal(beforeUpdate.entries.length, 51 * FILL_RUN, '50 stubs plus the live batch');
    assert.equal(new Set(beforeUpdate.entries).size, beforeUpdate.entries.length);
    assert(beforeUpdate.gap && beforeUpdate.gap[1], 'a gap still lazy after bounded fill stays the ▲ affordance');

    // A live append keeps the existing history in place. Check the actual
    // nodes as well as the ordered membership, including collapsed stubs.
    const panels = page.locator('section.topic[data-topic="panels"]');
    const panelHash = await panels.evaluateAll(([s]) => s?.dataset.th);
    const retained = await tail.evaluateHandle(live => ({
      live, rows: [...live.children].filter(n => n.matches('.timeline-row')),
      entries: [...live.querySelectorAll('.wb-entry[id]')]
    }));
    await reset();
    mark = log.length;
    const upd = await fetch(side + '/__update', {method: 'POST'});
    assert.equal(upd.status, 204, 'board update committed: ' + await upd.text());
    // Delivery must update the live tail while the reader stays in view.
    await page.waitForFunction(() => /restore-trigger-line/.test(document.querySelector('section.topic[data-topic="fill"]').textContent)).catch(async e => {
      console.error('SOCKETS ' + JSON.stringify(sockets.map(s => [s.url, s.frames.slice(-12)])));
      console.error('FILL ' + JSON.stringify(await page.evaluate(() => { const s = document.querySelector('section.topic[data-topic="fill"]'); return [s ? s.textContent.slice(-300) : 'absent', (document.querySelector('[data-region="board"]') || {getAttribute() {}}).getAttribute('data-h'), document.body.textContent.includes('restore-trigger-line'), document.documentElement.getAttribute('data-rid')]; })));
      console.error('ERRORS ' + JSON.stringify(errors));
      throw e;
    });
    await settle();
    const append = log.slice(mark);
    record('append', append);
    const refresh = topicReads(append);
    // The neighboring panel window can shift as layout settles. Bound it
    // to two distinct targets in addition to the single previous reply.
    assert(refresh.length <= 3, 'append refresh budget: ' + refresh.map(r => r.query));
    const refreshed = new Set();
    for (const r of refresh) {
      assert.equal(shape(r), 'derived', r.query);
      assert.equal(r.status, 200);
      assert(bounded(r), 'bounded derived response: ' + r.query);
      const name = r.body.topic;
      assert(!refreshed.has(r.body.last_seq), 'no repeated refresh: ' + r.query);
      refreshed.add(r.body.last_seq);
      if (name === 'fill') assert.equal(r.body.last_seq, FILL_LAST);
      else {
        // A neighboring section can intersect the viewport as the board
        // changes. Only a changed projection may refresh a mounted entry.
        assert.equal(name, 'panels');
        assert(panelHash, 'previous panel projection');
        assert.notEqual(await panels.getAttribute('data-th'), panelHash, 'panel projection changed');
        assert.equal(await panels.locator('#e' + r.body.last_seq).count(), 1, 'mounted panel target');
      }
    }
    assert(refreshed.has(FILL_LAST), 'refresh the previous tail reply');
    const appendCounts = await counts();
    zero(appendCounts, 'append');
    assert((appendCounts.rows['entry-range-read'] || 0) <= 50 * refresh.length, 'refresh raw scan ceiling');
    assert(await retained.evaluate(({live, rows, entries}) => live.isConnected &&
      [...rows, ...entries].every(node => live.contains(node))), 'original history, rows and entries stay mounted');
    await retained.dispose();
    const afterUpdate = await fillState();
    assert.equal(new Set(afterUpdate.entries).size, afterUpdate.entries.length, 'no duplicates on append');
    assert.deepEqual(afterUpdate.entries.slice(0, beforeUpdate.entries.length), beforeUpdate.entries, 'all previous entries stay in order');
    const added = afterUpdate.entries.slice(beforeUpdate.entries.length);
    assert(added.length && added.every(id => +id.slice(1) > FILL_LAST), 'only new entries follow the retained history');
    // The bottom window renders as before: the old last rows stand in order,
    // and only rows the write added follow them.
    const at = afterUpdate.rows.indexOf(beforeUpdate.bottom[0]);
    assert.deepEqual(afterUpdate.rows.slice(at, at + beforeUpdate.bottom.length), beforeUpdate.bottom, 'bottom rows stand in order: ' + JSON.stringify(afterUpdate.bottom));
    const below = afterUpdate.rows.slice(at + beforeUpdate.bottom.length);
    assert(below.length >= 1 && below.every(r => !beforeUpdate.rows.includes(r)), 'only new rows below the old bottom: ' + JSON.stringify(below));

    // Exercise the separate restore path on a cold history host. Remount
    // the served tail after checking identity on the production live path.
    await reset();
    mark = log.length;
    await page.evaluate(async () => {
      const section = document.querySelector('section.topic[data-topic="fill"]');
      const saved = window.wbHistory.capture(section);
      const {topics} = await window.wbHistoryRange('name=fill&tail=50');
      const tpl = document.createElement('template');
      tpl.innerHTML = topics.find(t => t.name === 'fill').html;
      const previous = section.querySelector('.wb-history');
      const incoming = tpl.content.querySelector('.wb-history');
      previous.replaceWith(incoming);
      window.wbHistory.releasePending(previous);
      // Keep the reader at the bottom of the shorter tail. Neighbors can
      // enter the viewport while the previous rows are restored.
      incoming.scrollIntoView({block: 'end'});
      window.wbHistory.restore(section, saved);
    });
    await settle();
    const restore = log.slice(mark);
    record('restore', restore);
    const restorePages = [], neighborPages = [], panelRefresh = [];
    for (const r of topicReads(restore)) {
      const name = new URLSearchParams(r.query).get('name');
      if (name === 'fill') restorePages.push(r);
      else if (name === 'long-a') neighborPages.push(r);
      else {
        assert.equal(name, 'panels', 'unexpected restore neighbor: ' + r.query);
        panelRefresh.push(r);
      }
    }
    automatic(restorePages, 'restore');
    if (neighborPages.length) {
      // Compat Row 164 anchors long-a's 50-entry eager tail before /__update;
      // after /__update imports legacy Body as an EntryPanel, remounting long-a
      // legitimately issues one clamped restore page ([50, 200]) under
      // automatic()'s contract (eager folds retain member units).
      if (filled.has('long-a') && neighborPages.length === 1 && +new URLSearchParams(neighborPages[0].query).get('limit') !== 50) {
        automatic(neighborPages, 'restore');
      } else {
        checkFill(neighborPages, 'long-a', 'restore neighbor');
      }
    }
    // A changed panel projection may still have off-tail targets that
    // were outside the viewport on append. Never refresh a target twice.
    assert(panelRefresh.length <= 2, 'panel refresh budget: ' + panelRefresh.map(r => r.query));
    for (const r of panelRefresh) {
      assert.equal(shape(r), 'derived', r.query);
      assert.equal(r.status, 200);
      assert(bounded(r), 'bounded panel refresh: ' + r.query);
      assert(panelHash, 'previous panel projection');
      const currentHash = await panels.getAttribute('data-th');
      assert(currentHash && currentHash !== panelHash, 'panel projection changed');
      const target = r.body.last_seq;
      assert(!refreshed.has(target), 'no repeated refresh: ' + r.query);
      refreshed.add(target);
      assert.equal(r.panelTarget, 'e' + target + '/1', 'single mounted panel target at dispatch');
      const settled = await panels.evaluate((section, id) => ({
        collapsed: section.hasAttribute('data-wb-virtual') && !section.querySelector('.wb-history'),
        count: section.querySelectorAll('#' + id).length
      }), 'e' + target);
      assert.equal(settled.count, settled.collapsed ? 0 : 1, 'panel target after restore');
    }
    const restoreCounts = await counts();
    zero(restoreCounts, 'restore');
    const rawLimit = 800 * (1 + neighborPages.length) + 50 * panelRefresh.length;
    assert((restoreCounts.rows['entry-range-read'] || 0) <= rawLimit, 'restore raw scan ceiling');
    assert.deepEqual(restorePages.map(shape), ['tail', 'before'], 'one restore page: ' + restorePages.map(r => r.query));
    const cursor = new URLSearchParams(restorePages[1].query);
    assert.equal(cursor.get('name'), 'fill');
    assert.equal('e' + cursor.get('before'), added[0], 'restore starts at the new tail');
    assert(restorePages[1].body.first_seq <= FILL_LAST, 'restore advances the raw cursor');
    const restored = await fillState();
    assert.equal(new Set(restored.entries).size, restored.entries.length, 'no duplicates on restore');
    assert.deepEqual(afterUpdate.entries.filter(id => !restored.entries.includes(id)), [], 'no lost rows on restore');

    // Concurrent identical misses coalesce to one projection.
    await reset();
    const probe = base + '/s/' + A + '/topic?name=long-a&before=600&limit=50';
    const answers = await Promise.all(Array.from({length: 8}, () => context.request.get(probe).then(r => r.text())));
    const coalesce = await counts();
    phaseCounts.coalesce = coalesce;
    assert(answers.every(a => a === answers[0]) && answers[0].includes('rows_html'), 'identical answers');
    assert.equal(coalesce.source['topic-history-build'], 1, 'one projection for 8 identical misses: ' + JSON.stringify(coalesce.source));

    // Explicit flows keep the legacy whole-topic shape and complete results.
    // Target jump into the older, missing part of the system run the
    // restore scan cut: the complete answer places every entry once and
    // the run reads as the server's one fold.
    const goTo = id => page.evaluate(id => {
      const a = document.createElement('a');
      a.href = '#' + id;
      document.querySelector('section.topic[data-topic="fill"]').append(a);
      a.click();
      a.remove();
    }, id);
    const seam = await page.evaluate(() => {
      const g = document.querySelector('section.topic[data-topic="fill"] .history-live > .history-gap[data-lazy]');
      const n = g && g.nextElementSibling, f = n && n.firstElementChild;
      return g && {before: +g.getAttribute('data-before'), row: n.getAttribute('data-row'), fold: !!f && f.matches('details.system-run')};
    });
    assert(seam && seam.row === 'e' + seam.before && seam.fold && (seam.before - FILL_FIRST) % FILL_RUN > 0,
      'the restore scan cut a system run at the lazy gap: ' + JSON.stringify(seam));
    const runFrom = seam.before - (seam.before - FILL_FIRST) % FILL_RUN;
    const missingId = 'e' + (seam.before - 1);
    await reset();
    mark = log.length;
    await goTo(missingId);
    await page.waitForFunction(id => !!document.querySelector(`section.topic[data-topic="fill"] [id="${id}"]`), missingId, {timeout: 30000});
    await settle();
    const seamJump = topicReads(log.slice(mark));
    record('target-jump', log.slice(mark));
    const topicJump = seamJump.filter(r => shape(r) !== 'fold');
    assert(topicJump.length >= 1 && topicJump.every(r => ['target', 'full'].includes(shape(r))), 'target jump reads the legacy whole-topic shape: ' + seamJump.map(r => r.query).join(' | '));
    // Joining the missing eager prefix to the retained stub leaves only
    // its original suffix to expand for the landing.
    const end = runFrom + FILL_RUN - 1;
    assert.deepEqual(seamJump.filter(r => shape(r) === 'fold').map(r => r.query),
      [`name=fill&fold=e${seam.before}&through=e${end}&before=${end + 1}&limit=200`]);
    const placed = await page.evaluate(() => {
      const out = [], walk = r => {
        r.querySelectorAll('details[data-stub="1"]').forEach(f => out.push(...f.dataset.entries.split(' ')));
        r.querySelectorAll('.wb-entry[data-entry]').forEach(e => { if (!e.closest('[data-stub]')) out.push(e.dataset.entry); });
        r.querySelectorAll('template').forEach(t => walk(t.content));
      };
      const s = document.querySelector('section.topic[data-topic="fill"]');
      walk(s);
      return {ids: out, lazy: s.querySelectorAll('.history-gap[data-lazy]').length};
    });
    const seen = new Map();
    placed.ids.forEach(id => seen.set(id, (seen.get(id) || 0) + 1));
    const notOnce = [];
    for (let id = FILL_FIRST; id <= FILL_LAST; id++) if (seen.get('e' + id) !== 1) notOnce.push('e' + id + 'x' + (seen.get('e' + id) || 0));
    assert.deepEqual([notOnce, placed.lazy], [[], 0], 'every fill entry placed exactly once, no lazy gap left');
    // The run's row equals the complete render's row (a cut part merged at
    // its seam with the page's fold).
    const fullHtml = seamJump.flatMap(r => (r.body && r.body.topics) || []).find(t => t.name === 'fill').html;
    const [run, eager] = await page.evaluate(([id, html]) => {
      const find = r => r.querySelector(`[id="${id}"]`) || [...r.querySelectorAll('template')].map(t => find(t.content)).find(Boolean) || null;
      const rowOf = r => {
        const e = find(r), row = e && e.closest('.timeline-row'), f = row && row.querySelector(':scope > details.system-run');
        // ago.js ages the live fold's .wb-range-at text to relative time while
        // the detached server template keeps the served clock range, so
        // compare the label with its range text placeholder-normalized and
        // carry the seam invariants - data-from-at/data-to-at/title - beside it.
        const lbl = f && f.querySelector(':scope > summary .lbl'), at = lbl && lbl.querySelector('.wb-range-at');
        let label = null;
        if (f) {
          const copy = lbl.cloneNode(true), cAt = copy.querySelector('.wb-range-at');
          if (cAt) cAt.textContent = 'range';
          label = copy.textContent;
        }
        return row && {row: row.getAttribute('data-row'), count: row.getAttribute('data-count'), from: row.getAttribute('data-from'), to: row.getAttribute('data-to'),
          key: f && f.getAttribute('data-key'), label, rangeAt: at && {from: at.getAttribute('data-from-at'), to: at.getAttribute('data-to-at'), title: at.getAttribute('title')},
          entries: f ? [...f.querySelectorAll(':scope > .wb-entry')].map(n => n.id) : []};
      };
      const t = document.createElement('template');
      t.innerHTML = html;
      return [rowOf(document.querySelector('section.topic[data-topic="fill"]')), rowOf(t.content)];
    }, [missingId, fullHtml]);
    assert(eager && eager.row === 'e' + runFrom && eager.entries.includes('e' + seam.before), 'the complete render folds the cut run as one: ' + JSON.stringify(eager));
    assert.deepEqual(run, eager, 'the run rejoined at the seam as the complete render folds it');

    // Target jump to a row behind the fill gap: the topic is complete now,
    // so any read keeps the legacy whole-topic shape.
    await reset();
    mark = log.length;
    // closed 35x60, long-a/long-b 1200 each, panels 1300: fill row 7.
    await goTo('e' + (FILL_FIRST + 7));
    await page.waitForFunction(() => /deep-history-needle/.test(document.querySelector('section.topic[data-topic="fill"]').textContent), null, {timeout: 30000}).catch(async e => {
      const t = log.slice(mark).filter(r => r.kind === 'topic').map(r => [r.query, r.status, r.body && r.body.topics && r.body.topics.map(x => [x.name, entriesIn(x.html), /deep-history-needle/.test(x.html)])]);
      console.error('TARGET ' + JSON.stringify(t) + ' dom ' + JSON.stringify(await page.evaluate(() => { const n = document.getElementById('e5808'); const s = document.querySelector('section.topic[data-topic="fill"]'); return [!!n, n && (n.closest('section.topic') || {}).getAttribute && n.closest('section.topic').getAttribute('data-topic'), n && n.textContent.slice(0, 80), s && s.querySelectorAll('.wb-entry').length, s && [...s.querySelectorAll('.history-gap')].map(g => g.getAttribute('data-before') + '/' + g.hasAttribute('data-lazy'))]; })));
      throw e;
    });
    await settle();
    const jump = topicReads(log.slice(mark));
    record('target-needle', log.slice(mark));
    assert(jump.every(r => ['target', 'full'].includes(shape(r))), 'needle jump reads the legacy whole-topic shape: ' + jump.map(r => r.query).join(' | '));
    // Remote panel card for a panel in a closed topic.
    mark = log.length;
    await page.evaluate(() => {
      document.querySelectorAll('section.topic[data-topic="closed-00"]').forEach(s => s.remove());
      window.WsPanelCard.toggle('p2', '');
    });
    await tab.waitForFunction(() => {
      const docs = [document].concat([...document.querySelectorAll('iframe')].map(f => f.contentDocument).filter(Boolean));
      return docs.some(d => /closed-panel-needle/.test(d.body.innerHTML.replace(/<template[\s\S]*?<\/template>/g, '')) || [...d.querySelectorAll('iframe')].some(f => /closed-panel-needle/.test(f.getAttribute('srcdoc') || '')));
    }, null, {timeout: 30000}).catch(() => {});
    await settle();
    const card = topicReads(log.slice(mark));
    record('panel-card', log.slice(mark));
    assert(card.length >= 1 && card.every(r => shape(r) === 'target'), 'remote panel card reads target=: ' + card.map(r => r.query).join(' | '));
    assert(card.some(r => (r.body.topics || []).some(t => /closed-panel-needle/.test(t.html) && !/class="history-gap[^"]*"[^>]*data-lazy/.test(t.html))), 'the card answer is the complete topic');
    // Ctrl+K palette: the server searches the whole board, so it finds a row
    // only the full history holds and no topic is hydrated.
    mark = log.length;
    await page.locator('body').click({position: {x: 5, y: 5}}).catch(() => {});
    await tab.keyboard.press('Control+k');
    // The central command modal lives in the shell frame.
    const input = tab.locator('.cq .wsc-editor');
    await input.waitFor({state: 'visible', timeout: 10000});
    const searched = tab.waitForResponse(r => {
      const u = new URL(r.url());
      return u.pathname.endsWith('/board/search') && (u.searchParams.get('q') || '').includes('long-b agent line 3');
    });
    await input.fill('@ long-b agent line 3');
    await searched;
    await settle();
    await tab.locator('.cq-res-list .cq-row').first().waitFor({state: 'visible', timeout: 10000});
    const palette = log.slice(mark);
    record('palette', palette);
    const hydrated = palette.filter(r => r.kind === 'topic' || r.kind === 'board/topics');
    assert.deepEqual(hydrated.map(r => r.kind + '?' + r.query), [], 'palette search reads no topics');
    const hits = palette.filter(r => r.kind === 'board/search').flatMap(r => (r.body && r.body.results) || []);
    assert(hits.some(h => h.topic === 'long-b' && /long-b agent line 3/.test(h.title + ' ' + h.hint)), 'the /board/search answer holds the long-b row: ' + JSON.stringify(hits.slice(0, 5)));
    assert.deepEqual(errors, [], 'no page errors');
    // Explicit flows read whole topics by design; their counts are reported.
    phaseCounts.explicit = await counts();
    console.log('TABLE ' + JSON.stringify(table));
    console.log('COUNTS ' + JSON.stringify(phaseCounts));
    console.log('waterfall ok');
  } finally { await browser.close(); }
})().catch(e => {
  console.error(e);
  console.error('REQUESTS ' + JSON.stringify(log.map(r => [r.kind, r.query, r.status])));
  process.exit(1);
});
