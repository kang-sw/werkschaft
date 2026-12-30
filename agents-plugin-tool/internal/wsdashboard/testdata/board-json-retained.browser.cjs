const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

// As in board-json-live, pass the server's named SSE events through the
// dashboard socket interface. Leave the WebSocket transport intact for
// the rich fixture's module-skew and frame lifecycle comparisons.
function boardProbe(sse) {
  const badge = '.oq-updates, .oq-pull, .board-hold-tag, .board-updated';
  new MutationObserver((records, observer) => {
    for (const record of records) for (const node of record.addedNodes) {
      if (node.nodeType !== 1 || !(node.matches(badge) || node.querySelector(badge))) continue;
      observer.disconnect();
      throw Error('Board update badge mounted');
    }
  }).observe(document, {subtree:true, childList:true});
  if (!sse) return;
  window.boardEvents = [];
  window.WebSocket = class {
    static OPEN = 1; static CLOSED = 3;
    readyState = 0;
    constructor(url) {
      this.source = new EventSource(url.replace(/^ws/, 'http'));
      this.source.onopen = () => { this.readyState = 1; this.onopen?.(); };
      this.source.onerror = () => this.onerror?.();
      for (const event of ['region','resumed','board-topics','board-json-snapshot','board-json-delta',
        'rail-rows','tree-rows','entry-rows','panel-rows','tracker','wb-items','companion']) {
        this.source.addEventListener(event, ev => {
          if (event.startsWith('board-')) boardEvents.push(event);
          this.onmessage?.({data:JSON.stringify({event,data:JSON.parse(ev.data)})});
        });
      }
    }
    send() {}
    close() { this.readyState = 3; this.source.close(); }
  };
}
module.exports = {boardProbe};

async function retained() {
  const [base, controls] = process.argv.slice(2);
  const browser = await chromium.launch({headless:true});
  try {
    const tab = await browser.newPage({viewport:{width:1440,height:900},reducedMotion:'reduce'});
    applyDefaultTimeouts(tab);
    await tab.addInitScript(boardProbe, true);
    const errors = [], submits = [], ranges = [];
    tab.on('pageerror', e => errors.push(e.message));
    tab.on('request', req => {
      const url = new URL(req.url());
      if (req.method() === 'POST' && /\/(message|steer|steer-all|answer|reply)$/.test(url.pathname)) submits.push(url.pathname);
      if (url.pathname.endsWith('/topic') && url.searchParams.has('before')) ranges.push(url.search);
    });
    const update = async op => assert.equal((await fetch(controls+'?op='+op)).status, 204);
    const alpha = 'section.topic[data-topic="alpha"]';
    let page;
    const select = name => page.locator('section.topic[data-topic="'+name+'"]').evaluate(el => WsBoardAnchor.select(el,{smooth:false}));
    async function open() {
      await tab.goto(base+'/s/boardsession');
      const host = tab.locator('iframe.sframe.on');
      await host.waitFor();
      page = await (await host.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.WsBoardAnchor?.select && window.__wsBoardJsonStats?.snapshots === 1);
      await select('alpha');
      assert(await page.evaluate(() => boardEvents.includes('board-json-snapshot')));
    }
    async function delta(op) {
      const n = await page.evaluate(() => __wsBoardJsonStats.deltas);
      await update(op);
      await page.waitForFunction(n => __wsBoardJsonStats.deltas > n, n);
      assert.equal(await page.evaluate(() => boardEvents.filter(e => e === 'board-json-delta').length), n+1);
    }
    await open();
    const topic = page.locator(alpha);
    const replies = topic.locator('.wb-rbody');
    // Admission takes more than one range page. Click through any remaining
    // gap after the initial automatic fill.
    await page.waitForFunction(() => {
      const h = document.querySelector('[data-history="alpha"]');
      return h && !h._wbHistoryFilling && !h._wbHistoryPending?.length && !h._wbFillPending;
    });
    await topic.locator('.history-gap [data-load="up"]').evaluateAll(buttons => buttons.forEach(b => b.click()));
    await page.waitForFunction(() => document.querySelectorAll('[data-history="alpha"] .wb-rbody').length === 54);
    await topic.locator('.wb-lfold:not([open]) > summary').click();
    await topic.locator('.wb-entry.system').waitFor();
    assert(ranges.length >= 2, 'older replies came from bounded range reads');
    await replies.nth(26).evaluate(el => el.scrollIntoView({block:'center',behavior:'instant'}));
    await page.waitForFunction(() => {
      const box = document.getElementById('bcol').getBoundingClientRect();
      const r = document.querySelectorAll('[data-history="alpha"] .wb-rbody')[26].getBoundingClientRect();
      return r.top >= box.top && r.bottom <= box.bottom && !WsBoardScroll.scrolling();
    });
    const original = await topic.evaluate(section => {
      window.beforeSlide = {section, state:section.querySelector('.wb-entry.system'), rows:[...section.querySelectorAll('.wb-rbody')].map(body => ({
        entry:body.closest('.wb-entry'), body, word:body.querySelector('strong')
      }))};
      return beforeSlide.rows.map(({entry,body}) => [entry.id,body.textContent.trim()]);
    });
    assert.deepEqual(original.map(row => row[1]), Array.from({length:54}, (_,i) => 'Reading row '+String(i+1).padStart(2,'0')));
    await delta('slide');
    await replies.filter({hasText:'Slide complete'}).waitFor({state:'attached'});
    const published = await (await fetch(controls+'?op=source')).text();
    const tail = await page.evaluate(html => {
      const doc = new DOMParser().parseFromString(html,'text/html');
      const live = doc.querySelector('[data-history="alpha"] .history-live');
      return [live.querySelectorAll('.wb-entry').length, Number(live.querySelector('.history-gap').dataset.count)];
    }, published);
    assert.deepEqual(tail, [50,57], 'server slid past the state event, 54 loaded replies and two new logs');
    assert.deepEqual(await topic.evaluate(section => {
      const {section:old,rows} = beforeSlide;
      return [section === old && beforeSlide.state.isConnected, rows.filter(({entry,body,word}) => entry !== document.getElementById(entry.id) ||
        entry.querySelector('.wb-rbody') !== body || body.querySelector('strong') !== word).map(r => r.entry.id),
        __wsBoardJsonStats.slow, __wsBoardJsonStats.fallback, WsBoardState().pending];
    }), [true,[],0,0,[]], 'every loaded reply keeps its entry, body and text node');
    async function membership() {
      return topic.evaluate(section => {
        const entries = [...section.querySelectorAll('.history-live .wb-entry')];
        const replies = entries.filter(e => e.querySelector('.wb-rbody'));
        return {
          ids:[...section.querySelectorAll('.history-live .timeline-row')].flatMap(row => {
            const stub = row.querySelector('.wb-lfold[data-stub="1"]');
            return stub ? stub.dataset.entries.split(' ') : [...row.querySelectorAll('.wb-entry')].map(e => e.id);
          }),
          duplicates:entries.length - new Set(entries.map(e => e.id)).size,
          rows:replies.map(e => [e.id,e.querySelector('.wb-rbody').textContent.trim()]),
          stateOpen:!!section.querySelector('.wb-lfold[open] .wb-entry.system'),
          folded:replies.filter(e => e.closest('details:not([open]), .history-gap, [hidden]')).map(e => e.id),
          gaps:[...section.querySelectorAll('.history-gap')].map(g => Number(g.dataset.count))
        };
      });
    }
    const shown = await membership();
    assert.deepEqual(shown.rows.slice(0,-1), original);
    assert.equal(shown.rows.at(-1)[1], 'Slide complete');
    assert(shown.stateOpen);
    assert.equal(shown.duplicates, 0);
    assert.deepEqual(shown.folded, []);
    assert.deepEqual(shown.gaps, [2], 'only the two unseen logs are behind a gap');
    const first = Number(original[0][0].slice(1));
    const allIDs = Array.from({length:107}, (_,i) => 'e'+(first+i));
    const admitted = allIDs.slice(0,55).concat(allIDs.slice(57));
    assert.deepEqual(shown.ids, admitted, 'no duplicate or missing admitted entries after slide');
    await select('other-0');
    await page.waitForFunction(() => beforeSlide.section.hasAttribute('data-wb-virtual') &&
      beforeSlide.rows.every(r => !r.entry.isConnected));
    await select('alpha');
    await replies.first().waitFor({state:'attached'});
    await page.waitForFunction(() => document.querySelectorAll('[data-history="alpha"] .wb-rbody').length >= 55);
    const restored = await membership();
    // Restore may auto-fill the previously unseen pair of logs. No other
    // difference in entry order or disclosure is permissible.
    assert.deepEqual(restored, restored.gaps.length ? shown : {...shown, ids:allIDs, gaps:[]},
      'restored topic has the same ordered, unfolded membership');
    console.log('SSE tail slide preserved 54 loaded replies through offscreen release and restore');

    await tab.goto('about:blank');
    await update('reset');
    await update('items');
    await open();
    const card = page.locator('#item-1.card.policy');
    const title = card.locator('.cbar .title');
    await card.evaluate(el => window.noteKey = 'item:'+el.dataset.id);
    await title.evaluate(el => {
      getSelection().selectAllChildren(el);
      window.selectedTitle = el;
    });
    await delta('edit-ask');
    await page.waitForFunction(() => WsBoardState().pending.length || __wsBoardJsonStats.patched > 0);
    assert((await page.locator('.wb-rbody').allTextContents()).includes('Ask sibling 3'));
    assert.deepEqual(await page.evaluate(() => [selectedTitle.isConnected, getSelection().toString(),
      WsBoardState().pending]), [true,'Choose',[{key:'alpha',reason:'selection'}]]);
    await page.evaluate(() => getSelection().removeAllRanges());
    await title.filter({hasText:'Revised choice 3'}).waitFor();
    assert.deepEqual(await page.evaluate(() => WsBoardState().pending), [], 'release flushes without another board event');

    // Exercise the real popup and saved note owner. Only the clipboard
    // boundary is local to the page, so the host clipboard stays untouched.
    await page.evaluate(() => {
      window.copies = [];
      Object.defineProperty(navigator,'clipboard',{value:{async writeText(text) { copies.push(text); }}});
    });
    for (const action of ['copy','dismiss']) {
      const draft = 'My unsent answer for '+action;
      await card.locator('.note-toggle').click();
      const input = await page.evaluateHandle(() => BoardPopupComposer.shared().getEditorElement());
      await input.fill(draft);
      await tab.keyboard.press('Escape');
      await page.waitForFunction(text => !BoardPopupComposer.shared().isOpen() && WsBoardNotes.get(noteKey)?.text === text, draft);
      await card.evaluate(el => window.draftCard = el);
      const copying = action === 'copy';
      await delta(copying ? 'edit-ask' : 'answer');
      await card.locator('[data-wb-csr-conflict-kind="'+(copying?'changed':'settled')+'"]').waitFor();
      assert.deepEqual(await card.evaluate(el => [el === draftCard, WsBoardNotes.get(noteKey)?.text,
        el.querySelector('.cbar .title').textContent]), [true,draft,copying?'Revised choice 3':'Revised choice 4']);
      await card.locator('.wb-csr-conflict-copy').waitFor();
      await card.locator('.wb-csr-conflict-'+action).click();
      await page.waitForFunction(() => !document.querySelector('.wb-csr-conflict') &&
        !WsBoardNotes.has(noteKey) && !WsBoardState().pending.length);
      if (copying) await title.filter({hasText:'Revised choice 4'}).waitFor();
      else {
        assert.equal(await card.count(), 0);
        assert.equal(await page.locator('#item-1.original-question').count(), 1);
      }
      assert.deepEqual(await page.evaluate(() => copies), ['My unsent answer for copy']);
    }
    assert.deepEqual(submits, []);
    assert.deepEqual(errors, []);
    console.log('SSE selection release, Copy and Discard applied the held item without submission or badge');
  } finally { await browser.close(); }
}

if (require.main === module) retained().catch(e => {console.error(e);process.exit(1)});
