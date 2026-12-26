// Run by TestParentSessionBrowser with real pages and disposable stores.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

// strip reads the shell's header strip, the parent pill and the identity.
function strip(page) {
  return page.evaluate(() => {
    const box = el => {
      if (!el) return null;
      const b = el.getBoundingClientRect(), cs = getComputedStyle(el);
      if (!(b.width || b.height) || cs.display === 'none') return null;
      return { l: b.left, t: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height };
    };
    const top = document.querySelector('.dwrap > .top'), cs = getComputedStyle(top);
    const left = top.querySelector('.top-left') || top;
    const pill = top.querySelector('.tph-parent'), name = pill && pill.querySelector('.tph-pn');
    const items = [...left.querySelectorAll(':scope > :not(.r-head), :scope > .r-head > *')].map(e => ({ cls: e.className, box: box(e) })).filter(i => i.box);
    const headKids = [...left.querySelectorAll(':scope > .r-head > *')];
    return {
      top: box(top), left: box(left), padR: parseFloat(cs.paddingRight), pill: box(pill), id: box(top.querySelector('.tph-id')),
      tag: pill && pill.tagName, href: pill && pill.getAttribute('href'), cls: pill && pill.className,
      title: pill && pill.getAttribute('title'), label: pill && pill.querySelector('.tph-r1').textContent,
      name: name && name.textContent, nameClipped: name ? name.scrollWidth > name.clientWidth : null,
      pillClipped: pill ? pill.scrollWidth > pill.clientWidth + 0.5 : null,
      pillFirst: pill ? headKids[0] === pill : null,
      idFirst: headKids.length > 0 && headKids[0].classList.contains('tph-id'),
      cursor: pill && getComputedStyle(pill).cursor, opacity: pill && getComputedStyle(pill).opacity,
      items,
    };
  });
}

function checkStrip(label, g) {
  assert.ok(g.top, label + ': header shows');
  assert.equal(g.top.h, 36, label + ': header is one 36px strip');
  const end = g.left ? g.left.r : g.top.r - g.padR;
  for (const it of g.items) {
    if (!/\b(tph|back|tcen)\b/.test(it.cls)) continue;
    assert.ok(it.box.t >= 0 && it.box.b <= 36.5, `${label}: ${it.cls} stays inside 36px strip (${it.box.t}..${it.box.b})`);
    assert.ok(it.box.h >= 20 && it.box.h <= 36, `${label}: ${it.cls} fits inside 36px strip (h=${it.box.h})`);
    assert.ok(it.box.r <= end + 0.5, `${label}: ${it.cls} ends at ${it.box.r}, past the left zone ${end}`);
  }
}

async function open(page, rid) {
  await page.goto(base + '/s/' + rid);
  await page.waitForFunction(rid => {
    const f = document.querySelector('.sframe.on');
    return f && f.contentWindow.location.pathname === '/s/' + rid && document.querySelector('.top').style.minHeight !== '';
  }, rid);
  await page.waitForTimeout(250);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [1280, 760]) {
      for (const theme of ['light', 'dark']) {
        const label = `${theme} ${width}px`;
        const context = await browser.newContext({ viewport: { width, height: 800 }, colorScheme: theme });
        await context.addInitScript(() => {
          const workers = navigator.serviceWorker;
          if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
        });
        await context.route('**/*', route => {
          const url = new URL(route.request().url());
          if (url.origin !== base) return route.abort();
          if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
          return route.continue();
        });
        const page = await context.newPage();
        const errors = [];
        // Sandboxed board frames have no service worker; that noise is not the head's.
        page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.message); });

        // A child: the pill sits left of the identity, whole, in the strip.
        await open(page, 'kidsession');
        let g = await strip(page);
        checkStrip(label + ' kid', g);
        assert.ok(g.pill, label + ': the child shows the parent pill');
        assert.equal(g.tag, 'A', label + ': a served parent is a link');
        assert.equal(g.href, '/s/parentsession');
        assert.equal(g.label, 'Parent');
        assert.equal(g.name, 'Parent Label');
        assert.ok(g.pill.t >= 0 && g.pill.b <= 36.5 && g.pill.h >= 24 && g.pill.h <= 36, label + ': pill fits cleanly inside 36px topbar');
        assert.ok(g.pillFirst, label + ': the pill leads the head');
        assert.ok(g.pill.r <= g.id.l + 0.5, `${label}: pill (${g.pill.r}) is left of the identity (${g.id.l})`);
        assert.ok(!g.nameClipped && !g.pillClipped, label + ': a short parent name is not clipped');
        assert.ok(g.id.w > 40, `${label}: the identity keeps room (${g.id.w}px)`);
        if (shots) { fs.mkdirSync(shots, { recursive: true }); await page.screenshot({ path: path.join(shots, `kid-${theme}-${width}.png`), clip: { x: 0, y: 0, width, height: 60 } }); }

        // A child whose parent is also a child has the same frame capabilities.
        // Crossing to a root parent intentionally keeps its kind fallback.
        await open(page, 'deepsession');
        await page.waitForFunction(() => {
          const f = document.querySelector('.sframe.on');
          const on = window.WsShellState?.().on;
          return on?.ready && on.shownSent && f?.contentWindow.wsCanSwapSession?.();
        }).catch(async err => {
          console.error('navigation readiness', JSON.stringify(await page.evaluate(() => {
            const w = document.querySelector('.sframe.on')?.contentWindow;
            return { path: w?.location.href, capability: typeof w?.wsCanSwapSession, draft: w?.wsHoldsDraft?.(),
              state: w?.WsSessionState?.(), root: w?.document.documentElement.outerHTML.slice(0, 1200) };
          })), errors);
          throw err;
        });
        await page.evaluate(() => {
          const f = document.querySelector('.sframe.on');
          window.__noReload = 1;
          const fw = f.contentWindow, recorder = fw.WsJank;
          fw.__navigationIdentity = 'child-document';
          fw.__swapGeometry = [];
          let applying = false;
          const begin = recorder.begin, end = recorder.end;
          recorder.begin = function (kind, op, only) {
            const token = begin(kind, op, only);
            if (kind === 'session-swap' && op === 'applySwapContent') {
              applying = true; token.navigationApply = true;
            }
            return token;
          };
          recorder.end = function (token, extra) {
            if (token?.navigationApply) applying = false;
            return end(token, extra);
          };
          const note = name => { if (applying) fw.__swapGeometry.push({ name, stack: new Error().stack }); };
          for (const name of ['getBoundingClientRect', 'getClientRects']) {
            const original = fw.Element.prototype[name];
            fw.Element.prototype[name] = function (...args) { note(name); return original.apply(this, args); };
          }
          for (const [proto, names] of [[fw.Element.prototype, ['clientWidth', 'clientHeight', 'scrollTop', 'scrollHeight']],
            [fw.HTMLElement.prototype, ['offsetWidth', 'offsetHeight']]]) {
            for (const name of names) {
              const descriptor = Object.getOwnPropertyDescriptor(proto, name);
              if (descriptor?.get) Object.defineProperty(proto, name, { ...descriptor,
                get() { note(name); return descriptor.get.call(this); }
              });
            }
          }
          const computed = fw.getComputedStyle;
          fw.getComputedStyle = function (...args) { note('getComputedStyle'); return computed.apply(this, args); };
          // Inspect production crumbs from this click onward; no elapsed-time
          // assertion depends on host speed.
          window.__navCrumbStart = performance.now();
          window.__frameCrumbStart = f.contentWindow.performance.now();
        });
        await page.locator('.dwrap > .top .tph-parent').click();
        await page.waitForFunction(() => {
          const f = document.querySelector('.sframe.on');
          return location.pathname === '/s/kidsession' && f && f.contentWindow.location.pathname === '/s/kidsession' && document.querySelector('.top .tph-parent')?.getAttribute('href') === '/s/parentsession';
        });
        assert.equal(await page.evaluate(() => window.__noReload), 1, label + ': the shell switched in place, not by a reload');
        await page.waitForFunction(() => {
          const f = document.querySelector('.sframe.on');
          return f?.contentWindow.WsJank?.getCrumbs().some(c => c.kind === 'swap' && c.op === 'postSwap' && c.ts >= window.__frameCrumbStart);
        });
        const navigation = await page.evaluate(() => {
          const f = document.querySelector('.sframe.on');
          return {
            identity: f.contentWindow.__navigationIdentity,
            geometry: f.contentWindow.__swapGeometry,
            shell: window.WsJank.getCrumbs().filter(c => c.kind === 'session-swap' && c.ts >= window.__navCrumbStart).map(c => c.op),
            frame: f.contentWindow.WsJank.getCrumbs().filter(c => (c.kind === 'session-swap' || (c.kind === 'swap' && c.op === 'postSwap')) && c.ts >= window.__frameCrumbStart).map(c => c.op)
          };
        });
        assert.equal(navigation.identity, 'child-document', label + ': parent reuses the child document');
        assert.deepEqual(navigation.geometry, [], label + ': JSON apply callback performs no geometry reads');
        assert.ok(navigation.shell.includes('click') && navigation.shell.includes('dispatch'), JSON.stringify(navigation));
        for (const op of ['start', 'fetch', 'applySwapContent', 'postSwap']) assert.ok(navigation.frame.includes(op), op + ': ' + JSON.stringify(navigation));
        await page.goBack();
        await page.waitForFunction(() => location.pathname === '/s/deepsession' && document.querySelector('.top .tph-parent')?.getAttribute('href') === '/s/kidsession');
        assert.equal(await page.evaluate(() => document.querySelector('.sframe.on').contentWindow.__navigationIdentity), 'child-document', label + ': child return also reuses the document');

        // Root/child pages have different immutable capability layouts
        // (frameKind includes IsChild). Preserve that safe same-frame fallback.
        await open(page, 'kidsession');
        await page.locator('.dwrap > .top .tph-parent').click();
        await page.waitForFunction(() => location.pathname === '/s/parentsession' && !document.querySelector('.top .tph-parent'));
        g = await strip(page);
        checkStrip(label + ' parent', g);
        assert.equal(g.pill, null, label + ': the root parent shows no pill');
        assert.ok(g.idFirst, label + ': the identity leads a root session');
        await page.goBack();
        await page.waitForFunction(() => location.pathname === '/s/kidsession' && !!document.querySelector('.top .tph-parent'));

        // A modified click leaves the shell where it is and opens a tab.
        const popup = context.waitForEvent('page');
        await page.locator('.dwrap > .top .tph-parent').click({ modifiers: ['ControlOrMeta'] });
        const tab = await Promise.race([popup, new Promise(r => setTimeout(() => r(null), 5000))]);
        assert.ok(tab, label + ': a modified click opens a new tab');
        await tab.waitForURL(/\/s\/parentsession$/, { timeout: 5000 }).catch(() => {});
        assert.ok(tab.url().endsWith('/s/parentsession'), label + ': the new tab is the parent: ' + tab.url());
        assert.equal(new URL(page.url()).pathname, '/s/kidsession', label + ': the shell stayed on the child');
        await tab.close();

        // A grandchild with a long label: the immediate parent, the chain in
        // the tooltip, the name ellipsized inside the same strip.
        await open(page, 'deepsession');
        g = await strip(page);
        checkStrip(label + ' deep', g);
        assert.equal(g.href, '/s/kidsession');
        assert.equal(g.name, 'Kid Label');
        assert.ok(g.title.includes('Parent Label › Kid Label'), label + ': the tooltip names the chain: ' + g.title);
        assert.ok(g.pill.r <= g.id.l + 0.5);

        // A pruned parent: the same pill, muted and inert.
        await open(page, 'orphankid');
        g = await strip(page);
        checkStrip(label + ' orphan', g);
        assert.equal(g.tag, 'SPAN', label + ': a pruned parent is not a link');
        assert.ok(/\bdead\b/.test(g.cls) && g.href === null);
        assert.ok(parseFloat(g.opacity) < 1, label + ': the dead pill is muted');
        assert.notEqual(g.cursor, 'pointer');
        await page.locator('.dwrap > .top .tph-parent').click({ force: true });
        await page.waitForTimeout(300);
        assert.equal(new URL(page.url()).pathname, '/s/orphankid', label + ': an inert pill never navigates');
        if (shots) await page.screenshot({ path: path.join(shots, `orphan-${theme}-${width}.png`), clip: { x: 0, y: 0, width, height: 60 } });

        assert.deepEqual(errors, [], label + ': page errors');
        await context.close();
        console.log('ok', label);
      }
    }
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
