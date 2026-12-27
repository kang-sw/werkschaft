const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const context = await browser.newContext({viewport:{width:1600,height:1000}});
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    async function ready() {
      await page.waitForFunction(() => {
        const on = window.WsShellState?.().on;
        return on?.ready && on.shownSent && !on.el.inert && !!on.el.contentWindow.wsPrepareSessionSwap;
      });
    }
    async function open(id) {
      await page.evaluate(id => {
        const a = document.createElement('a'); a.href = '/s/' + id;
        document.body.append(a); a.click(); a.remove();
      }, id);
    }
    await page.goto(base + '/s/livesession'); await ready();
    await page.evaluate(() => {
      const el = window.WsShellState().on.el;
      window.originalFrame = el; window.originalWindow = el.contentWindow;
      window.originalDocument = el.contentDocument;
      const t = el.contentDocument.getElementById('ctext');
      t.value = 'persist me'; t.dispatchEvent(new Event('input', {bubbles:true}));
    });
    for (const id of ['livepeer', 'livesession']) {
      await open(id);
      await page.waitForFunction(id => {
        const on = window.WsShellState().on;
        return on?.rid === id && !on.swapping && !on.el.inert &&
          on.el.contentDocument.documentElement.getAttribute('data-rid') === id;
      }, id);
      assert.equal(await page.evaluate(() => {
        const el = window.WsShellState().on.el;
        return el === originalFrame && el.contentWindow === originalWindow && el.contentDocument === originalDocument;
      }), true, 'durable composer uses CSR without reloading');
    }
    await page.waitForFunction(() => window.WsShellState().on.el.contentDocument.getElementById('ctext').value === 'persist me');
    for (const blocker of ['note', 'popup', 'preview', 'outbox', 'failure', 'timeout']) {
      await page.goto(base + '/s/livesession'); await ready();
      await page.evaluate(blocker => {
        const w = window.WsShellState().on.el.contentWindow;
        window.leaveCount = 0; window.confirmCount = 0;
        window.wsConfirm = async () => { window.confirmCount++; return false; };
        const prepare = w.wsPrepareSessionLeave;
        w.wsPrepareSessionLeave = function(options) {
          if (!options?.status) { window.leaveCount++; return Promise.resolve(true); }
          if (blocker === 'failure') return Promise.resolve({saved:false});
          if (blocker === 'timeout') return new Promise(() => {});
          return prepare.call(w, options);
        };
        if (blocker === 'note') w.WsBoardNotes.entries = () => [{key:'panel:deferred:missing',text:'unsaved note'}];
        if (blocker === 'popup') {
          const shared = w.BoardPopupComposer.shared();
          shared.isOpen = () => true;
          shared.currentTarget = () => ({topic: 'gate'});
        }
        if (blocker === 'preview') w.WsPreview = {hasDirty:() => true};
        // A failed delivery is retained by the real outbox; override its
        // public persistence status because the delivery closure is private.
        if (blocker === 'outbox') {
          w.wsPrepareSessionLeave = options => {
            if (!options?.status) { window.leaveCount++; return Promise.resolve(true); }
            return Promise.resolve({saved:true,needsDecision:true,answers:{}});
          };
        }
      }, blocker);
      await open('livepeer');
      await page.waitForFunction(() => window.leaveCount === 1 && window.confirmCount === 1 && !window.WsShellState().on.el.inert);
      assert.equal(await page.evaluate(() => window.WsShellState().on.rid), 'livesession', blocker + ' falls back to leave and preserves source on Stay');
    }
    assert.deepEqual(errors, []);
    console.log('PASS safe CSR saved draft identity/restoration and blocker/failure/timeout leave fallbacks');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
