// Run by TestShellTopbarBrowser with real pages and disposable stores.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, mockup, titlebarMockup, titlebarOnly] = process.argv.slice(2);

const at = Date.now();
const usage = { warnPercent: 80, critPercent: 95, entries: [
  { harness: 'claude', source: 'fixture', asOf: at - 42 * 60000, windows: [
    { kind: 'five_hour', percent: 26, asOf: at - 42 * 60000, resetsAt: at + 2 * 3600000 },
    { kind: 'seven_day', percent: 53, asOf: at - 42 * 60000, resetsAt: at + 3 * 86400000 }] },
  { harness: 'codex', source: 'fixture', asOf: at, windows: [
    { kind: 'seven_day', percent: 79, asOf: at, resetsAt: at + 2 * 86400000 }] }] };

function shot(page, name, opts) {
  if (!shots) return Promise.resolve();
  fs.mkdirSync(shots, { recursive: true });
  return page.screenshot(Object.assign({ path: path.join(shots, name + '.png') }, opts || {}));
}

// geometry reads the shell's strip, its items, the rail and the framed
// page's right-end handles (the frame fills the window, so its coordinates
// are the shell's).
function geometry(page) {
  return page.evaluate(() => {
    const box = el => {
      if (!el) return null;
      const b = el.getBoundingClientRect(), cs = getComputedStyle(el);
      if (!(b.width || b.height) || cs.visibility === 'hidden' || cs.display === 'none') return null;
      return { l: b.left, t: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height };
    };
    const top = document.querySelector('.dwrap > .top'), cs = getComputedStyle(top);
    const left = top.querySelector(':scope > .top-left') || top;
    const center = top.querySelector(':scope > .top-center');
    const items = [...left.querySelectorAll(':scope > :not(.r-head), :scope > .r-head > *')]
      .map(e => ({ cls: e.className, box: box(e) })).filter(i => i.box);
    const fdoc = document.querySelector('.sframe.on').contentDocument;
    const handles = [...fdoc.querySelectorAll('.tk-handle, .dr-search-handle')].map(box).filter(Boolean);
    const rail = document.querySelector('#rail');
    return { vw: innerWidth, vh: innerHeight, top: box(top), left: box(left), center: box(center), padR: parseFloat(cs.paddingRight), cls: top.className,
      rail: box(rail), railZ: getComputedStyle(rail).zIndex, railbtn: box(document.querySelector('#railbtn')),
      search: box(document.querySelector('#qsslot #tkqs')),
      usage: box(document.querySelector('.usage-toggle')), sse: box(document.querySelector('.top #sse')),
      items, handles, open: document.documentElement.classList.contains('rail-open') };
  });
}

function checkStrip(label, g) {
  assert.ok(g.top, label + ': header shows');
  assert.equal(g.top.t, 0, label + ': header hangs from the top edge');
  assert.equal(g.top.h, 36, label + ': header is one 36px strip');
  const end = g.left ? g.left.r : g.top.r - g.padR;
  for (const it of g.items) {
    if (!/\b(tph|back|tcen)\b/.test(it.cls)) continue;
    assert.ok(it.box.t >= 0 && it.box.b <= 36.5, `${label}: ${it.cls} stays inside 36px strip (${it.box.t}..${it.box.b})`);
    assert.ok(it.box.h >= 20 && it.box.h <= 36, `${label}: ${it.cls} fits inside 36px strip (h=${it.box.h})`);
    assert.ok(it.box.r <= end + 0.5, `${label}: ${it.cls} ends at ${it.box.r}, past left zone ${end}`);
    if (g.search) assert.ok(it.box.r <= g.search.l + 0.5, `${label}: ${it.cls} (${it.box.r}) collides with centered search at ${g.search.l}`);
    for (const h of g.handles) assert.ok(it.box.r <= h.l + 0.5, `${label}: ${it.cls} (${it.box.r}) collides with a right-end handle at ${h.l}`);
  }
  if (g.search) {
    assert.ok(g.search.t >= 0 && g.search.b <= 36.5, `${label}: centered search stays inside 36px strip`);
    for (const h of g.handles) assert.ok(g.search.r <= h.l + 0.5, `${label}: centered search (${g.search.r}) collides with right-end handle at ${h.l}`);
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const report = [];
  try {
    if (mockup && shots && !titlebarOnly) {
      // The approved mockup's states, for the side-by-side look.
      const page = await browser.newPage({ viewport: { width: 1680, height: 900 } });
      await page.goto(pathToFileURL(mockup).href);
      const frame = page.locator('.sr4-frame');
      await frame.screenshot({ path: path.join(shots, 'mockup-wide.png') });
      await page.locator('.sr4-h[data-a="usage"]').click();
      await frame.screenshot({ path: path.join(shots, 'mockup-wide-usage.png') });
      await page.locator('.sr4-cb[data-k="narrow"]').click();
      await frame.screenshot({ path: path.join(shots, 'mockup-narrow.png') });
      await page.locator('.sr4-h[data-a="tg"]').click();
      await frame.screenshot({ path: path.join(shots, 'mockup-narrow-open.png') });
      await page.close();
    }
    if (titlebarMockup && shots) {
      const reference = await browser.newPage({viewport: {width: 1920, height: 1200}});
      await reference.goto(pathToFileURL(titlebarMockup).href);
      for (const osMode of ['win', 'linux']) {
        const osBtn = reference.locator('[data-ctl="os"][data-val="' + osMode + '"]');
        if (await osBtn.count()) await osBtn.click();
        for (const surface of ['shell', 'fallback']) {
          await reference.locator('[data-ctl="surface"][data-val="' + surface + '"]').click();
          for (const theme of ['dark', 'light']) {
            await reference.locator('[data-ctl="theme"][data-val="' + theme + '"]').click();
            for (const width of [1680, 1280, 960, 800]) {
              await reference.locator('[data-ctl="width"][data-val="' + width + '"]').click();
              const basePrefix = surface === 'shell' ? 'titlebar-reference-' : 'titlebar-fallback-reference-';
              const prefix = osMode === 'linux' ? basePrefix + 'linux-' : basePrefix;
              await shot(reference, prefix + theme + '-' + width);
            }
          }
        }
      }
      await reference.close();
    }
    for (const theme of ['dark', 'light']) {
      const context = await browser.newContext({ viewport: { width: 1920, height: 900 }, colorScheme: theme });
      await context.addInitScript(() => {
        if (self !== top) return;
        const workers = navigator.serviceWorker;
        if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
      });
      await context.route('**/*', route => {
        const url = new URL(route.request().url());
        if (url.origin !== base) return route.abort();
        if (url.pathname === '/rail/usage') return route.fulfill({ json: usage });
        return route.continue();
      });
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto(base + '/s/livesession');
      await page.waitForFunction(() => document.querySelector('.dwrap > .top').style.minHeight !== '');
      await page.frameLocator('.sframe.on').locator('#grid').waitFor();
      await page.locator('.usage-number').first().waitFor();
      await page.waitForTimeout(300);

      if (titlebarOnly) {
        // Negotiate chrome independently of historical legacy layout assertions.
        await page.setViewportSize({ width: 1280, height: 900 });
        assert.equal(await page.locator('#desktop-home').isVisible(), false);
        assert.equal(await page.locator('#desktop-caps').isVisible(), false);
        await page.evaluate(() => {
          document.documentElement.setAttribute('data-desktop-titlebar', 'win32');
          window.titlebarCmds = [];
          window.__wsDesktopTitlebar = {
            popup: p => { window.titlebarPopup = p; },
            minimize: () => { window.titlebarCmds.push('minimize'); },
            toggleMaximize: () => { window.titlebarCmds.push('toggleMaximize'); },
            close: () => { window.titlebarCmds.push('close'); },
          };
          window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: false}}));
        });
        assert.equal(await page.locator('#desktop-home').isVisible(), true);
        assert.equal(await page.locator('#desktop-caps').isVisible(), false, 'Windows keeps OS overlay and hides custom caps');
        await page.waitForFunction(() => {
          const root = document.querySelector('.sframe.on').contentDocument.documentElement;
          return root.style.getPropertyValue('--desktop-caption-inset') === '138px';
        });
        await page.evaluate(() => window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 92, height: 36, maximized: false}})));
        await page.waitForFunction(() => document.querySelector('.sframe.on').contentDocument.documentElement.style.getPropertyValue('--desktop-caption-inset') === '92px');

        await page.locator('#desktop-menu').click();
        assert.ok(await page.evaluate(() => window.titlebarPopup.y > 0 && window.titlebarPopup.y <= 36));
        const drag = await page.evaluate(() => {
          const css = el => getComputedStyle(el).getPropertyValue('-webkit-app-region');
          const top = document.querySelector('.dwrap > .top');
          return {top: css(top.querySelector('.desktop-drag-strip')), menu: css(document.getElementById('desktop-menu')),
            reserved: getComputedStyle(document.getElementById('rc-trigger-btn')).getPropertyValue('-webkit-app-region')};
        });
        assert.deepEqual(drag, {top: 'drag', menu: 'no-drag', reserved: 'no-drag'});
        for (const attr of ['data-fpopover', 'data-fdim']) {
          assert.equal(await page.evaluate(attr => {
            document.documentElement.setAttribute(attr, '');
            const result = getComputedStyle(document.querySelector('.dwrap > .top')).getPropertyValue('-webkit-app-region');
            document.documentElement.removeAttribute(attr); return result;
          }, attr), 'no-drag');
        }
        await page.waitForFunction(() => {
          const f = document.querySelector('.sframe.on');
          return f?.contentDocument.querySelector('#tkadd') && parseFloat(document.querySelector('.top').style.getPropertyValue('--sh-right-w')) > 0;
        });
        const hits = await page.evaluate(() => {
          const frame = document.querySelector('.sframe.on'), doc = frame.contentDocument;
          const hit = el => {
            const b = el.getBoundingClientRect(), x = b.left + b.width / 2, y = b.top + b.height / 2;
            return document.elementFromPoint(x, y) === frame && !!doc.elementFromPoint(x, y)?.closest('#' + el.id);
          };
          const handles = [doc.querySelector('#tkadd'), doc.querySelector('[id^="tkh-"]')];
          const btn = document.getElementById('rc-trigger-btn'), r = btn.getBoundingClientRect();
          const strip = document.querySelector('.desktop-drag-strip'), b = strip.getBoundingClientRect();
          let empty = false;
          for (let x = b.left; x < b.right; x += 4) {
            if (document.elementFromPoint(x, 18) === strip) { empty = true; break; }
          }
          return {handles: handles.map(el => !!el && hit(el)), bubble: !!document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)?.closest('#rc-trigger-btn'),
            empty, pointer: getComputedStyle(strip).pointerEvents, drag: getComputedStyle(strip).getPropertyValue('-webkit-app-region')};
        });
        assert.deepEqual(hits, {handles: [true, true], bubble: true, empty: true, pointer: 'auto', drag: 'drag'});
        assert.equal(await page.locator('#railbtn .rail-panel-icon').isVisible(), true);
        await page.evaluate(() => window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: false}})));
        await page.waitForFunction(() => document.querySelector('.sframe.on').contentDocument.documentElement.style.getPropertyValue('--desktop-caption-inset') === '138px');
        for (const width of [1680, 1280, 960, 800]) {
          await page.setViewportSize({width, height: 900});
          await shot(page, 'titlebar-unified-' + theme + '-' + width);
        }
        const headerlessControls = await page.evaluate(() => {
          const root = document.documentElement;
          const top = document.querySelector('.dwrap > .top'), strip = top.querySelector(':scope > .desktop-drag-strip');
          const own = top.classList.contains('sh-own'), titlebar = root.getAttribute('data-desktop-titlebar');
          const stripState = () => {
            const style = getComputedStyle(strip), rect = strip.getBoundingClientRect();
            let empty = false;
            for (let x = rect.left; x < rect.right; x += 4) {
              if (document.elementFromPoint(x, 18) === strip) { empty = true; break; }
            }
            return {display: style.display, width: rect.width, height: rect.height, empty,
              pointer: style.pointerEvents, appRegion: style.getPropertyValue('-webkit-app-region')};
          };
          const shown = ['desktop-home', 'desktop-menu'].map(id => {
            const el = document.getElementById(id), style = getComputedStyle(el), rect = el.getBoundingClientRect();
            return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
          });
          top.classList.add('sh-own');
          root.removeAttribute('data-desktop-titlebar');
          const outside = stripState();
          root.setAttribute('data-desktop-titlebar', titlebar);
          const inside = stripState();
          top.classList.toggle('sh-own', own);
          if (titlebar === null) root.removeAttribute('data-desktop-titlebar');
          return {shown, outside, inside};
        });
        assert.deepEqual(headerlessControls.shown, [true, true], 'headerless Home keeps unified app controls visible');
        assert.equal(headerlessControls.outside.display, 'none', 'headerless strip stays hidden outside desktop titlebar');
        assert.notEqual(headerlessControls.inside.display, 'none', 'headerless strip is visible inside desktop titlebar');
        assert.ok(headerlessControls.inside.width > 0 && headerlessControls.inside.height > 0, 'headerless strip has non-zero geometry');
        assert.equal(headerlessControls.inside.empty, true, 'headerless strip receives empty titlebar hit-testing');
        assert.equal(headerlessControls.inside.appRegion, 'drag', 'headerless strip carries native drag region');
        assert.equal(headerlessControls.inside.pointer, 'auto', 'headerless strip accepts pointer hit-testing');

        // Phase 2: Linux frameless custom 46px caption controls geometry, commands, maximized toggle, and stacking.
        await page.setViewportSize({ width: 1280, height: 900 });
        await page.evaluate(() => {
          document.documentElement.setAttribute('data-desktop-titlebar', 'linux');
          window.titlebarCmds = [];
          window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: false}}));
        });
        assert.equal(await page.locator('#desktop-caps').isVisible(), true, 'Linux shows custom caption controls');
        const capGeom = await page.evaluate(() => {
          const caps = document.getElementById('desktop-caps');
          const r = caps.getBoundingClientRect();
          const btns = [...caps.querySelectorAll('.desktop-cap')].map(b => {
            const br = b.getBoundingClientRect(), cs = getComputedStyle(b);
            return { cap: b.dataset.cap, w: Math.round(br.width), h: Math.round(br.height), radius: cs.borderRadius };
          });
          return { outsideDwrap: !caps.closest('.dwrap'), top: Math.round(r.top), right: Math.round(r.right), vw: innerWidth, w: Math.round(r.width), h: Math.round(r.height), btns };
        });
        assert.deepEqual(capGeom, {
          outsideDwrap: true, top: 0, right: 1280, vw: 1280, w: 138, h: 36,
          btns: [
            { cap: 'minimize', w: 46, h: 36, radius: '0px' },
            { cap: 'toggle-maximize', w: 46, h: 36, radius: '0px' },
            { cap: 'close', w: 46, h: 36, radius: '0px' },
          ],
        });
        await page.locator('#desktop-caps .desktop-cap.min').click();
        await page.locator('#desktop-caps .desktop-cap.max').click();
        await page.locator('#desktop-caps .desktop-cap-close').click();
        assert.deepEqual(await page.evaluate(() => window.titlebarCmds), ['minimize', 'toggleMaximize', 'close']);

        // Maximized state toggles maximize/restore SVG glyphs and aria-label without re-sending inset.
        await page.evaluate(() => window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: true}})));
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max').getAttribute('aria-label'), 'Restore');
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max .restore').isVisible(), true);
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max .maximize').isVisible(), false);
        await page.evaluate(() => window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: false}})));
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max').getAttribute('aria-label'), 'Maximize');
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max .maximize').isVisible(), true);
        assert.equal(await page.locator('#desktop-caps .desktop-cap.max .restore').isVisible(), false);

        // Usable over data-fpopover and data-fdim scrims.
        for (const attr of ['data-fpopover', 'data-fdim']) {
          await page.evaluate(a => { window.titlebarCmds = []; document.documentElement.setAttribute(a, ''); }, attr);
          const hit = await page.evaluate(() => {
            const b = document.querySelector('#desktop-caps .desktop-cap.min').getBoundingClientRect();
            const el = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
            return !!(el && el.closest('#desktop-caps .desktop-cap.min'));
          });
          assert.equal(hit, true, attr + ': Linux caption control stays hit-testable above .frames');
          await page.locator('#desktop-caps .desktop-cap.min').click();
          assert.deepEqual(await page.evaluate(() => window.titlebarCmds), ['minimize'], attr + ': Linux caption click fires');
          await page.evaluate(a => document.documentElement.removeAttribute(a), attr);
        }

        // Usable above a modal <dialog> in the shell document (top layer, not inert) and survives close+remove.
        await page.evaluate(() => {
          window.titlebarCmds = [];
          let dlg = document.getElementById('workflow-settings');
          if (!dlg) {
            dlg = document.createElement('dialog');
            dlg.id = 'test-shell-modal';
            document.body.appendChild(dlg);
          }
          dlg.showModal();
          window.__testModal = dlg;
        });
        const modalHit = await page.evaluate(() => {
          const b = document.querySelector('#desktop-caps .desktop-cap-close').getBoundingClientRect();
          const el = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
          return !!(el && el.closest('#desktop-caps .desktop-cap-close'));
        });
        assert.equal(modalHit, true, 'Linux caption control stays above modal <dialog> top layer');
        await page.locator('#desktop-caps .desktop-cap-close').click();
        assert.deepEqual(await page.evaluate(() => window.titlebarCmds), ['close'], 'Linux caption control stays clickable (not inert) over modal <dialog>');
        // Nested transient confirm dialog calling close() + remove() evacuates #desktop-caps cleanly.
        await page.evaluate(() => {
          window.titlebarCmds = [];
          const transient = document.createElement('dialog');
          document.body.appendChild(transient);
          transient.showModal();
          transient.close();
          transient.remove();
          window.__testModal.close();
          if (window.__testModal.id === 'test-shell-modal') window.__testModal.remove();
          delete window.__testModal;
        });
        assert.equal(await page.evaluate(() => document.getElementById('desktop-caps')?.parentNode === document.body), true, '#desktop-caps returns to body after modal dialogs close');
        await page.locator('#desktop-caps .desktop-cap.min').click();
        assert.deepEqual(await page.evaluate(() => window.titlebarCmds), ['minimize']);

        for (const width of [1680, 1280, 960, 800]) {
          await page.setViewportSize({width, height: 900});
          await shot(page, 'titlebar-unified-linux-' + theme + '-' + width);
        }

        await page.locator('#desktop-home').click();
        await page.waitForURL(url => url.pathname === '/');

        assert.deepEqual(errors, [], theme + ': page errors');
        await context.close();
        continue;
      }
      // Wide: the Variant D topbar spans full width (0..vw) while the docked rail
      // sits flush on the left below the 36px topbar and ends above the 26px bottom bar;
      // The docked rail hides #railbtn; narrow and collapsed states expose it.
      let g = await geometry(page);
      checkStrip(`${theme}/1920`, g);
      assert.deepEqual([g.rail.l, g.rail.t, g.rail.b], [0, 36, g.vh - 26], `${theme}/1920: rail spans flush left between 36px topbar and 26px bottom bar`);
      assert.equal(g.rail.w, 280, `${theme}/1920: default rail width is 280px`);
      assert.equal(Math.round(g.top.l), 0, `${theme}/1920: full-width topbar starts at x=0`);
      assert.equal(Math.round(g.top.w), g.vw, `${theme}/1920: full-width topbar spans viewport`);
      assert.equal(g.railbtn, null, `${theme}/1920: docked rail hides its redundant toggle`);
      assert.ok(g.search && Math.abs((g.search.l + g.search.r) / 2 - g.vw / 2) <= 2, `${theme}/1920: search pill is centered at vw/2`);
      assert.equal(await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu')), false, `${theme}/1920: plan usage shows in full in bottom bar`);
      // The badge mark and its stale clock stay clear of the columns inside the bottom bar.
      const marks = await page.evaluate(() => [...document.querySelectorAll('#shell-bottom .usage-harness')].map(h => {
        const mark = h.querySelector('.usage-mark').getBoundingClientRect(), cols = h.querySelector('.usage-columns').getBoundingClientRect();
        const clock = h.querySelector('.usage-clock'), badge = h.querySelector('.usage-mark .hb');
        return { mark: mark.right, clock: clock ? clock.getBoundingClientRect().right : null, cols: cols.left, badge: [badge.offsetWidth, badge.offsetHeight] };
      }));
      assert.equal(marks.length, 2);
      for (const m of marks) {
        assert.deepEqual(m.badge, [19, 12], `${theme}: usage mark is the small badge`);
        assert.ok(m.mark <= m.cols + 1 && (m.clock === null || m.clock <= m.cols + 1), `${theme}: usage mark overlaps its columns ${JSON.stringify(m)}`);
      }
      report.push({ theme, width: 1920, rail: g.rail, top: g.top, items: g.items.map(i => i.cls) });
      await shot(page, `${theme}-wide`);
      await shot(page, `${theme}-wide-strip`, { clip: { x: 0, y: 0, width: 1920, height: 60 } });
      // The usage popover opens upward above the bottom-right handle, clamped inside the viewport.
      await page.locator('#shell-bottom .usage-toggle').click();
      const dialog = page.locator('.usage-pop');
      await dialog.waitFor({ state: 'visible' });
      const pop = await dialog.boundingBox(), handle = await page.locator('#shell-bottom .usage-toggle').boundingBox();
      assert.ok(pop.y + pop.height <= handle.y + 1, `${theme}: usage popover opens upward above its handle`);
      assert.ok(pop.x >= 8 && pop.x + pop.width <= g.vw - 7, `${theme}: usage popover stays clamped horizontally`);
      assert.equal(await page.locator('#shell-bottom .usage-toggle').getAttribute('aria-expanded'), 'true');
      await shot(page, `${theme}-wide-usage`);
      await page.keyboard.press('Escape');
      await dialog.waitFor({ state: 'hidden' });

      if (theme === 'dark') {
        // From 1600px the rail stays permanently docked (never evicted on pin).
        await page.setViewportSize({ width: 1800, height: 900 });
        await page.evaluate(() => document.documentElement.setAttribute('data-gal', 'narrow'));
        await page.waitForTimeout(100);
        g = await geometry(page);
        checkStrip('dark/1800/narrow', g);
        assert.equal(g.railbtn, null, 'dark/1800/narrow: docked rail hides its redundant toggle');
        assert.equal(g.rail.l, 0, 'dark/1800/narrow: rail stays docked flush at left edge');
        assert.notEqual(g.railZ, '45', 'dark/1800/narrow: rail is not an overlay');
        await page.evaluate(() => document.documentElement.removeAttribute('data-gal'));

        // Narrow: the rail button sits at Top-Left inside the 36px bar; the open
        // rail and its scrim cover the strip.
        await page.setViewportSize({ width: 1280, height: 900 });
        await page.waitForTimeout(200);
        g = await geometry(page);
        checkStrip('dark/1280', g);
        assert.deepEqual([Math.round(g.railbtn.l), Math.round(g.railbtn.t), Math.round(g.railbtn.w), Math.round(g.railbtn.h)], [8, 5, 26, 26], 'dark/1280: rail button is a 26px flat handle inside the 36px top-left');
        await shot(page, 'dark-narrow');
        await shot(page, 'dark-narrow-strip', { clip: { x: 0, y: 0, width: 1280, height: 60 } });
        await page.locator('#railbtn').click();
        await page.waitForTimeout(400);
        g = await geometry(page);
        assert.ok(g.open, 'dark/1280: rail button opens the rail');
        assert.deepEqual([g.rail.l, g.rail.t], [12, 12], 'dark/1280: overlay rail sits 12px in');
        const covered = await page.evaluate(() => {
          const b = document.querySelector('#railbtn').getBoundingClientRect(), u = document.querySelector('#shell-bottom .usage-toggle').getBoundingClientRect();
          const hit = (x, y, sel) => { const e = document.elementFromPoint(x, y); return e && e.closest(sel) ? true : (e ? e.tagName + '.' + e.className + '#' + e.id : 'none'); };
          return [hit(b.left + b.width / 2, b.top + b.height / 2, '#rail, #rscrim, #memo-pad'), hit(u.left + u.width / 2, u.top + u.height / 2, '#shell-bottom')];
        });
        assert.deepEqual(covered, [true, true], 'dark/1280: open rail covers topbar #railbtn while #shell-bottom stays above rail: ' + JSON.stringify(covered));
        await shot(page, 'dark-narrow-open');
        // Global controls (Home, global settings, #gear) live in #slot-bot-left and fit at 360px; .rfoot is retired.
        await page.setViewportSize({ width: 360, height: 760 });
        await page.waitForTimeout(300);
        const foot = await page.evaluate(() => {
          const f = document.querySelector('#slot-bot-left');
          return {
            retiredRfoot: document.querySelectorAll('#rail .rfoot').length,
            fits: f.scrollWidth <= f.clientWidth,
            kids: [...f.children].map(c => c.className)
          };
        });
        assert.equal(foot.retiredRfoot, 0, '.rfoot is retired from shell rail');
        assert.ok(foot.fits, 'bottom-left bar fits at 360px');
        assert.deepEqual(foot.kids, ['bot-btn rail-home', 'bot-btn memo-count', 'bot-btn r-config-global', 'bot-btn settings-toggle'], 'bottom-left bar is Home, memo, global settings, then #gear');
        await page.keyboard.press('Escape');
        await page.waitForTimeout(300);

        // 760px, the desktop shell's minimum: the strip ellipsizes and hides
        // low-priority chips cleanly while usage stays unclipped in #shell-bottom.
        await page.setViewportSize({ width: 760, height: 700 });
        await page.waitForTimeout(300);
        g = await geometry(page);
        checkStrip('dark/760', g);
        const steps = [
          [0, null, null],
          [1, 'livesession-renamed-with-a-much-longer-label', null],
          [2, 'livesession-renamed-with-a-much-longer-label', 'a-project-folder-with-an-unusually-long-name-for-the-header-strip'],
        ];
        let state = null;
        for (const [step, label, project] of steps) {
          await page.evaluate(({ label, project }) => {
            const top = document.querySelector('.dwrap > .top');
            if (label) top.querySelector('.snm').textContent = label;
            if (project) {
              top.querySelector('.tph-r1').textContent = project;
              top.querySelector('.tph-chips').insertAdjacentHTML('afterbegin', '<span class="nolive">stores only</span><span class="ended-chip">ended</span>');
            }
          }, { label, project });
          await page.waitForTimeout(150);
          g = await geometry(page);
          checkStrip(`dark/760/step${step}`, g);
          state = await page.evaluate(() => {
            const top = document.querySelector('.dwrap > .top'), id = top.querySelector('.tph-id');
            const clip = e => e.scrollWidth > e.clientWidth + 0.5;
            return { tch: top.classList.contains('tch'), clipped: clip(id) || [...id.querySelectorAll('.snm, .tph-r1')].some(clip) };
          });
          for (const [name, b] of [['railbtn', g.railbtn], ['usage', g.usage], ['sse', g.sse]]) {
            assert.ok(b && b.w > 0 && b.l >= 0 && b.r <= g.vw, `dark/760/step${step}: ${name} shows unclipped`);
          }
          await shot(page, `dark-760-step${step}-strip`, { clip: { x: 0, y: 0, width: 760, height: 60 } });
          report.push({ width: 760, step, state, items: g.items.map(i => [i.cls, Math.round(i.box.l), Math.round(i.box.r)]), handles: g.handles.map(h => Math.round(h.l)) });
        }
        assert.ok(state.tch, 'dark/760: the longest head hides chips ' + JSON.stringify(state));
        await shot(page, 'dark-760');
        await shot(page, 'dark-760-strip', { clip: { x: 0, y: 0, width: 760, height: 60 } });
        await page.locator('#shell-bottom .usage-toggle').click();
        await page.locator('.usage-pop').waitFor({ state: 'visible' });
        await shot(page, 'dark-760-usage');
        await page.keyboard.press('Escape');
        // Widening back restores the full handle in #shell-bottom.
        await page.setViewportSize({ width: 1920, height: 900 });
        await page.waitForTimeout(300);
        assert.equal(await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu')), false, 'dark/1920 again: plan usage shows in full');
      }
      assert.deepEqual(errors, [], theme + ': page errors ' + JSON.stringify(errors));
      await context.close();
    }
    console.log(JSON.stringify(report));
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
