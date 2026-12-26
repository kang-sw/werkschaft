// Run by TestShellTopbarBrowser with real pages and disposable stores.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, mockup, titlebarMockup, titlebarOnly, loginBase] = process.argv.slice(2);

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
    const left = top.querySelector('.top-left') || top;
    const center = top.querySelector('.top-center');
    const items = [...left.querySelectorAll(':scope > :not(.r-head), :scope > .r-head > *')]
      .map(e => ({ cls: e.className, box: box(e) })).filter(i => i.box);
    const fdoc = document.querySelector('.sframe.on').contentDocument;
    const handles = [...fdoc.querySelectorAll('.tk-handle')].map(box).filter(Boolean);
    const rail = document.querySelector('#rail');
    return { vw: innerWidth, vh: innerHeight, top: box(top), left: box(left), center: box(center), padR: parseFloat(cs.paddingRight), cls: top.className,
      rail: box(rail), railZ: getComputedStyle(rail).zIndex, railbtn: box(document.querySelector('#railbtn')),
      search: box(document.querySelector('#qsslot #tkqs')), qs: box(document.querySelector('#qsslot')), bell: box(document.querySelector('#ah-btn')),
      cc: center && (b => { const s = getComputedStyle(center); return { l: b.left + parseFloat(s.paddingLeft), r: b.right - parseFloat(s.paddingRight) }; })(center.getBoundingClientRect()),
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
  if (g.bell) {
    assert.ok(g.bell.t >= 0 && g.bell.b <= 36.5, `${label}: bell stays inside 36px strip`);
    assert.ok(g.qs && Math.abs(g.bell.l - g.qs.r - 6) <= 0.5, `${label}: bell sits 6px right of #qsslot (${g.qs && g.qs.r} -> ${g.bell.l})`);
    for (const h of g.handles) assert.ok(g.bell.r <= h.l + 0.5, `${label}: bell (${g.bell.r}) collides with right-end handle at ${h.l}`);
  }
}

// Read rectangles before testing the native mask: browser hit-testing and
// z-index cannot establish that Electron's native drag rectangles are disjoint.
function titlebarGeometry(page) {
  return page.evaluate(() => {
    const root = document.documentElement;
    const top = document.querySelector('.dwrap > .top, .desktop-fallback');
    const rect = el => {
      const r = el.getBoundingClientRect();
      return {l: r.left, t: r.top, r: r.right, b: r.bottom, w: r.width, h: r.height};
    };
    const visible = el => {
      const s = getComputedStyle(el), r = rect(el);
      return s.display !== 'none' && s.visibility === 'visible' && r.w > 0 && r.h > 0;
    };
    const name = el => el.tagName.toLowerCase() + (el.id ? '#' + el.id : '.' + String(el.className).replace(/\s+/g, '.'));
    const item = el => ({name: name(el), rect: rect(el)});
    const region = el => getComputedStyle(el).getPropertyValue('app-region') || getComputedStyle(el).getPropertyValue('-webkit-app-region');
    // document order, deliberately without z-index sorting or elementFromPoint.
    const regions = [...document.querySelectorAll('*')].filter(el => visible(el) && getComputedStyle(el).pointerEvents !== 'none')
      .map(el => ({...item(el), region: region(el)})).filter(e => e.region === 'drag' || e.region === 'no-drag');
    const controls = [...document.querySelectorAll('button, a, input, select, textarea, [role="button"], [contenteditable], [tabindex], .sname, .snm, .sren, .tph-branch, .chip, #sse')]
      .filter(el => visible(el) && getComputedStyle(el).pointerEvents !== 'none' && rect(el).t < 36 && rect(el).b > 0).map(item);
    const frame = document.querySelector('.sframe.on');
    const handles = [];
    if (frame?.contentDocument) {
      const fr = rect(frame), win = frame.contentWindow;
      for (const el of frame.contentDocument.querySelectorAll('.tk-handle, #tkadd, [id^="tkh-"]')) {
        const s = win.getComputedStyle(el), r = el.getBoundingClientRect();
        if (s.display === 'none' || s.visibility !== 'visible' || s.pointerEvents === 'none' || r.width <= 0 || r.height <= 0) continue;
        const sx = fr.w / frame.clientWidth, sy = fr.h / frame.clientHeight;
        handles.push({name: 'iframe ' + name(el), rect: {l: fr.l + r.left * sx, t: fr.t + r.top * sy,
          r: fr.l + r.right * sx, b: fr.t + r.bottom * sy, w: r.width * sx, h: r.height * sy}});
      }
    }
    const leaves = [...top.querySelectorAll('.tb-drag')].map(el => ({...item(el), visible: visible(el),
      empty: el.childNodes.length === 0, region: region(el), position: getComputedStyle(el).position}));
    const reservations = [...top.querySelectorAll('.tb-caption-inset, .tb-frame-inset')].filter(visible).map(item);
    const inset = parseFloat(root.style.getPropertyValue('--desktop-caption-inset')) || 0;
    const os = root.getAttribute('data-desktop-titlebar');
    if (os === 'win32' || os === 'linux') {
      const width = os === 'linux' ? Math.max(138, inset) : inset;
      reservations.push({name: 'native caption rectangle', rect: {l: innerWidth - width, t: 0, r: innerWidth, b: 36, w: width, h: 36}});
    }
    return {regions, controls, handles, leaves, reservations, os, railOpen: root.classList.contains('rail-open'), top: rect(top),
      own: top.classList.contains('sh-own'), frameInset: top.querySelector('.tb-frame-inset') ? rect(top.querySelector('.tb-frame-inset')) : null,
      frameMetrics: frame?.contentDocument ? {
        shellRightWidth: top.style.getPropertyValue('--sh-right-w'),
        captionInset: root.style.getPropertyValue('--desktop-caption-inset'),
        tkhw: frame.contentWindow.getComputedStyle(frame.contentDocument.documentElement).getPropertyValue('--tkhw'),
        drhw: frame.contentWindow.getComputedStyle(frame.contentDocument.documentElement).getPropertyValue('--drhw'),
        triggerInset: frame.contentWindow.getComputedStyle(frame.contentDocument.documentElement).getPropertyValue('--rc-trigger-inset')
      } : null,
      layout: [...top.querySelectorAll('.top-start, .top-left, .top-center, .top-end, .top-right, .tb-drag, .tb-frame-inset, .tb-caption-inset')].map(item)};
  });
}

function intersection(a, b) {
  const l = Math.max(a.l, b.l), t = Math.max(a.t, b.t), r = Math.min(a.r, b.r), bottom = Math.min(a.b, b.b);
  return r > l && bottom > t ? {l, t, r, b: bottom} : null;
}

function subtractRect(a, b) {
  const i = intersection(a, b);
  if (!i) return [a];
  return [{l: a.l, t: a.t, r: a.r, b: i.t}, {l: a.l, t: i.b, r: a.r, b: a.b},
    {l: a.l, t: i.t, r: i.l, b: i.b}, {l: i.r, t: i.t, r: a.r, b: i.b}]
    .filter(r => r.r > r.l && r.b > r.t);
}

function effectiveDragMask(regions) {
  let mask = [];
  for (const {region, rect} of regions) {
    // Union a drag rectangle; subtract a client rectangle from the union.
    mask = mask.flatMap(r => subtractRect(r, rect));
    if (region === 'drag') mask.push(rect);
  }
  return mask;
}

function checkTitlebar(label, g, {active, shell = true} = {}) {
  assert.equal(g.top.t, 0, label + ': titlebar starts at top');
  assert.equal(g.top.h, 36, label + ': titlebar preserves 36px height');
  assert.equal(g.leaves.length, shell ? 2 : 1, label + ': empty filler count');
  const drags = g.regions.filter(r => r.region === 'drag');
  const protectedRects = [...g.controls, ...g.handles, ...g.reservations];
  for (const a of drags) {
    assert.ok(g.leaves.some(l => l.name === a.name), label + ': only filler leaves declare drag: ' + a.name);
    for (const b of protectedRects) {
      assert.equal(intersection(a.rect, b.rect), null,
        label + ': native drag overlaps ' + b.name + ' (stacking cannot repair this): ' + JSON.stringify({drag: a, protected: b}));
    }
  }
  for (let i = 0; i < drags.length; i++) for (let j = i + 1; j < drags.length; j++) {
    assert.equal(intersection(drags[i].rect, drags[j].rect), null, label + ': fillers overlap each other');
  }
  const mask = effectiveDragMask(g.regions);
  const inMask = r => mask.some(m => {
    const x = (r.l + r.r) / 2, y = (r.t + r.b) / 2;
    return x >= m.l && x < m.r && y >= m.t && y < m.b;
  });
  for (const c of protectedRects) assert.equal(inMask(c.rect), false, label + ': client center in native drag mask: ' + c.name);
  for (const filler of g.leaves) {
    assert.equal(filler.empty, true, label + ': filler is an empty leaf');
    assert.ok(!['absolute', 'fixed'].includes(filler.position), label + ': filler participates in layout');
    if (active && filler.rect.w > 0 && filler.rect.h > 0) {
      assert.equal(filler.visible, true, label + ': filler visible');
      assert.equal(filler.region, 'drag', label + ': filler drags');
      assert.equal(inMask(filler.rect), true, label + ': filler center belongs to native mask');
    } else {
      assert.equal(inMask(filler.rect), false, label + ': inactive filler center clear');
    }
  }
  if (active) assert.ok(drags.length > 0, label + ': has usable native drag area');
  else assert.equal(drags.length, 0, label + ': no native drag rectangles');
  if (shell) {
    assert.ok(g.frameInset, label + ': explicit iframe reservation exists');
    for (const h of g.handles) {
      assert.ok(h.rect.l >= g.frameInset.l - 0.5 && h.rect.r <= g.frameInset.r + 0.5,
        label + ': iframe handle lies in its reservation: ' + JSON.stringify({handle: h, reservation: g.frameInset, frameMetrics: g.frameMetrics, layout: g.layout}));
    }
  }
}

// Prove the oracle catches the historical full-width negative-z-index strip,
// even when a later client rectangle subtracts the button from the final mask.
function titlebarOracleRegression() {
  const wide = {l: 0, t: 0, r: 800, b: 36, w: 800, h: 36};
  const button = {l: 20, t: 4, r: 48, b: 32, w: 28, h: 28};
  const sample = {top: wide, leaves: [{name: 'div.tb-drag', rect: wide, empty: true, visible: true, region: 'drag', position: 'static'}],
    regions: [{name: 'div.tb-drag', rect: wide, region: 'drag', zIndex: '-1'}, {name: 'button', rect: button, region: 'no-drag'}],
    controls: [{name: 'button', rect: button}], handles: [], reservations: []};
  assert.throws(() => checkTitlebar('overlaid strip regression', sample, {active: true, shell: false}), /native drag overlaps button/);
  const mask = effectiveDragMask(sample.regions);
  assert.equal(mask.some(r => intersection(r, button)), false, 'client region subtracts from preceding drag union');
  const reversed = effectiveDragMask([...sample.regions].reverse());
  assert.ok(reversed.some(r => intersection(r, button)), 'later drag union restores previously subtracted pixels');
  for (const protectedKind of ['handles', 'reservations']) {
    const changed = {...sample, controls: [], [protectedKind]: [{name: protectedKind, rect: button}]};
    assert.throws(() => checkTitlebar('reserved overlap regression', changed, {active: true, shell: false}), /native drag overlaps/);
  }
}

async function titlebarMode(page, os, inset) {
  // A fresh browser page has no desktop inset. Reset through the real host
  // event before removing its attribute, so its frame receives that reset too.
  const appliedInset = os === 'browser' ? 0 : inset;
  await page.evaluate(({os, inset}) => {
    const root = document.documentElement;
    root.setAttribute('data-desktop-titlebar', os === 'browser' ? 'win32' : os);
    window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset, height: 36, maximized: false}}));
  }, {os, inset: appliedInset});
  await page.waitForFunction(({os, inset}) => {
    if (os === 'linux' && document.documentElement.hasAttribute('data-shell')) inset = Math.max(138, inset);
    const frame = document.querySelector('.sframe.on');
    return document.documentElement.style.getPropertyValue('--desktop-caption-inset') === inset + 'px'
      && (!frame || frame.contentDocument.documentElement.style.getPropertyValue('--desktop-caption-inset') === inset + 'px');
  }, {os, inset: appliedInset});
  if (os === 'browser') await page.evaluate(() => document.documentElement.removeAttribute('data-desktop-titlebar'));
}

async function settleTitlebar(page) {
  // ResizeObserver and shell/frame postMessage updates finish before sampling.
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}

async function titlebarMatrix(page, theme, report) {
  const original = await page.evaluate(() => [...document.querySelectorAll('.top .snm, .top .tph-r1')].map(el => el.textContent));
  let cases = 0, handleCases = 0;
  for (const width of [800, 960, 1280, 1680]) {
    await page.setViewportSize({width, height: 900});
    // Darwin is simulated CSS coverage. The shipping macOS window uses its
    // native frame and does not negotiate data-desktop-titlebar.
    for (const os of ['win32', 'linux', 'darwin', 'browser']) for (const inset of [92, 138]) {
      await titlebarMode(page, os, inset);
      for (const breadcrumb of ['short', 'long']) for (const railOpen of [false, true]) {
        await page.evaluate(({breadcrumb, railOpen}) => {
          document.documentElement.classList.toggle('rail-open', railOpen);
          for (const el of document.querySelectorAll('.top .snm, .top .tph-r1')) {
            el.textContent = breadcrumb === 'short' ? 'ws' : 'a-very-long-project-and-session-breadcrumb-that-must-ellipsize-without-entering-drag-space';
          }
        }, {breadcrumb, railOpen});
        await settleTitlebar(page);
        const normal = await titlebarGeometry(page);
        for (const overlay of ['', 'data-fdim', 'data-fpopover']) {
          await page.evaluate(overlay => {
            const root = document.documentElement;
            root.removeAttribute('data-fdim'); root.removeAttribute('data-fpopover');
            if (overlay) root.setAttribute(overlay, '');
          }, overlay);
          const g = await titlebarGeometry(page);
          const label = [theme, width, os, inset, breadcrumb, railOpen ? 'rail-open' : 'rail-closed', overlay || 'normal'].join('/');
          checkTitlebar(label, g, {active: os !== 'browser' && !overlay && !railOpen});
          // Hiding native drag must not move any grid track or reservation.
          assert.deepEqual(g.layout, normal.layout, label + ': overlays preserve titlebar geometry');
          if (shots && [800, 1280].includes(width) && os === 'linux' && inset === 138 && breadcrumb === 'short' && !railOpen) {
            await shot(page, 'titlebar-zones-' + theme + '-' + width + '-' + (overlay || 'normal'));
          }
          if (g.handles.length) handleCases++;
          cases++;
        }
        await page.evaluate(() => {
          document.documentElement.removeAttribute('data-fdim'); document.documentElement.removeAttribute('data-fpopover');
        });
      }
    }
  }
  assert.ok(handleCases > 0, theme + ': matrix exercises real iframe handles');
  report.push({theme, titlebarMatrix: cases, handleCases});
  await page.evaluate(original => {
    document.documentElement.classList.remove('rail-open');
    [...document.querySelectorAll('.top .snm, .top .tph-r1')].forEach((el, i) => { el.textContent = original[i]; });
  }, original);
}

async function headerlessTitlebars(page, theme, report) {
  let cases = 0;
  for (const route of ['Home', 'Drawer']) {
    if (route === 'Drawer') {
      await page.locator('#qsslot #tkqs').click();
      // Home mounts the standalone tracker palette below the topbar; it
      // has no session #drawer and does not necessarily lift its frame.
      await page.locator('#cq-modal').waitFor({state: 'visible'});
    }
    for (const width of [800, 960, 1280, 1680]) {
      await page.setViewportSize({width, height: 900});
      for (const os of ['win32', 'linux', 'darwin', 'browser']) for (const inset of [92, 138]) {
        await titlebarMode(page, os, inset);
        await settleTitlebar(page);
        const g = await titlebarGeometry(page);
        assert.equal(g.own, true, route + ': real route uses shell-owned header');
        const lifted = await page.evaluate(() => document.documentElement.hasAttribute('data-fpopover') || document.documentElement.hasAttribute('data-fdim'));
        if (route === 'Drawer') assert.equal(await page.locator('#cq-modal').isVisible(), true, 'Drawer keeps its actual search palette open');
        checkTitlebar([theme, route, width, os, inset].join('/'), g, {active: os !== 'browser' && !lifted && !g.railOpen});
        if (os !== 'browser') for (const id of ['#desktop-home', '#desktop-menu']) assert.equal(await page.locator(id).isVisible(), true, route + ': ' + id);
        if (shots && [800, 1280].includes(width) && os === 'linux' && inset === 138) await shot(page, 'titlebar-' + route.toLowerCase() + '-' + theme + '-' + width);
        cases++;
      }
    }
  }
  report.push({theme, headerlessMatrix: cases});
}

async function fallbackTitlebars(page, route, theme, report) {
  let cases = 0;
  for (const width of [800, 960, 1280, 1680]) {
    await page.setViewportSize({width, height: 900});
    for (const os of ['win32', 'linux', 'darwin', 'browser']) for (const inset of [92, 138]) {
      await titlebarMode(page, os, inset);
      const g = await titlebarGeometry(page);
      if (os === 'browser') {
        assert.equal(await page.locator('.desktop-fallback').isVisible(), false, route + ': browser hides fallback chrome');
        assert.equal(g.regions.length, 0, route + ': browser has no native drag mask');
      } else checkTitlebar([theme, route, width, os, inset].join('/'), g, {active: true, shell: false});
      if (shots && [800, 1280].includes(width) && os === 'linux' && inset === 138) await shot(page, 'titlebar-secondary-' + route.split('/').pop() + '-' + theme + '-' + width);
      cases++;
    }
  }
  report.push({theme, route, fallbackMatrix: cases});
}

(async () => {
  titlebarOracleRegression();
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
      const context = await browser.newContext({ viewport: { width: 1920, height: 900 }, colorScheme: theme, reducedMotion: titlebarOnly ? 'reduce' : 'no-preference' });
      // The dashboard's saved choice is cookie-driven; OS colorScheme
      // does not select the served light theme.
      await context.addCookies([{name: 'ws_dashboard_theme', value: theme, url: base}]);
      await context.addInitScript(() => {
        if (self !== top) return;
        const workers = navigator.serviceWorker;
        if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
      });
      await context.route('**/*', route => {
        const url = new URL(route.request().url());
        if (url.origin !== base && url.origin !== loginBase) return route.abort();
        if (url.pathname === '/rail/usage') return route.fulfill({ json: usage });
        return route.continue();
      });
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto(base + '/s/livesession');
      await page.waitForFunction(() => document.querySelector('.dwrap > .top').style.minHeight !== '');
      await page.frameLocator('.sframe.on').locator('#grid').waitFor();
      await page.locator('.usage-meter').first().waitFor();
      await page.locator('#ah-btn').waitFor({ state: 'visible' });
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
        await page.waitForFunction(() => {
          const f = document.querySelector('.sframe.on');
          return f?.contentDocument.querySelector('#tkadd') && parseFloat(document.querySelector('.top').style.getPropertyValue('--sh-right-w')) > 0;
        });
        await titlebarMatrix(page, theme, report);
        await page.evaluate(() => {
          document.documentElement.setAttribute('data-desktop-titlebar', 'win32');
          window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36}}));
        });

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
        await page.waitForFunction(() => document.querySelector('.dwrap > .top')?.classList.contains('sh-own'));
        await headerlessTitlebars(page, theme, report);

        // These are real secondary documents, each with its own fallback header.
        // The login gate intentionally returns 401 and needs no asset credentials.
        for (const route of ['/login', '/companion/studio']) {
          const secondary = await context.newPage();
          await secondary.goto(route === '/login' ? loginBase : base + route);
          await secondary.locator('.desktop-fallback').waitFor({state: 'attached'});
          await fallbackTitlebars(secondary, route, theme, report);
          await secondary.close();
        }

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
      // D9: the centered group (search pill + bell) is .top-center's content box.
      assert.ok(g.cc && Math.abs((g.cc.l + g.cc.r) / 2 - g.vw / 2) <= 2, `${theme}/1920: .top-center content box is centered at vw/2`);
      assert.ok(g.search && g.bell, `${theme}/1920: search pill and alarm-history bell show`);
      assert.equal(await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu-compact') || el.classList.contains('bu')), false, `${theme}/1920: plan usage shows in full in bottom bar`);
      // The badge mark and its stale clock stay clear of the meters inside the bottom bar.
      const marks = await page.evaluate(() => [...document.querySelectorAll('#shell-bottom .usage-harness')].map(h => {
        const mark = h.querySelector('.usage-mark').getBoundingClientRect(), meter = h.querySelector('.usage-meter').getBoundingClientRect();
        const clock = h.querySelector('.usage-clock'), badge = h.querySelector('.usage-mark .hb');
        return { mark: mark.right, clock: clock ? clock.getBoundingClientRect().right : null, meter: meter.left, badge: [badge.offsetWidth, badge.offsetHeight] };
      }));
      assert.equal(marks.length, 2);
      for (const m of marks) {
        assert.deepEqual(m.badge, [19, 12], `${theme}: usage mark is the small badge`);
        assert.ok(m.mark <= m.meter + 1 && (m.clock === null || m.clock <= m.meter + 1), `${theme}: usage mark overlaps its meters ${JSON.stringify(m)}`);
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
      // The alarm-history popover opens under the bell, clamped, with its rows; Escape returns focus.
      assert.equal(await page.locator('#ah-btn').getAttribute('data-state'), 'alarm', `${theme}: urgent unread paints the bell amber`);
      await page.locator('#ah-btn').click();
      const ahPop = page.locator('#ah-pop');
      await ahPop.waitFor({ state: 'visible' });
      const ah = await ahPop.boundingBox(), bellBox = await page.locator('#ah-btn').boundingBox();
      assert.ok(ah.y >= bellBox.y + bellBox.height && ah.x >= 8 && ah.x + ah.width <= g.vw - 7, `${theme}: alarm-history popover sits under the bell, clamped`);
      assert.equal(await page.locator('#ah-list .ah-li').count(), 2, `${theme}: popover lists the seeded history`);
      await shot(page, `${theme}-wide-alert-history`);
      await page.keyboard.press('Escape');
      await ahPop.waitFor({ state: 'hidden' });
      assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.id), 'ah-btn', `${theme}: Escape returns focus to the bell`);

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
        assert.deepEqual(foot.kids, ['bot-btn rail-home', 'bot-btn memo-count', 'bot-btn r-config-global', 'bot-btn settings-toggle', 'bot-btn up-toggle', 'bot-btn camera-toggle'], 'bottom-left bar is Home, memo, global settings, #gear, Updates, then the (Desktop-only) window camera');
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
          for (const [name, b] of [['railbtn', g.railbtn], ['usage', g.usage], ['sse', g.sse], ['bell', g.bell]]) {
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
        assert.equal(await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu-compact') || el.classList.contains('bu')), false, 'dark/1920 again: plan usage shows in full');
      }
      assert.deepEqual(errors, [], theme + ': page errors ' + JSON.stringify(errors));
      await context.close();
    }
    console.log(JSON.stringify(report));
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
