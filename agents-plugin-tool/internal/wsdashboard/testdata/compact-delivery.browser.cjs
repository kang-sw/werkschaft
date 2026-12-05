const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, adapter] = process.argv.slice(2);
const captureDir = process.env.WS_CAPTURE_DIR;
const presets = ['default', 'butter', 'skyline', 'channel', 'mint', 'forest'];
const deliveryCSS = fs.readFileSync(path.join(__dirname, '../assets/dashboard-compact-delivery.css'), 'utf8');
const wsViewClassic = fs.readFileSync(path.join(__dirname, '../assets/generated/ws-view-classic.mjs'), 'utf8');

async function mount(context, compact, studio = false, frameWidth = 360) {
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  page.setDefaultNavigationTimeout(15000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/delivery-host', route => route.fulfill({
    contentType: 'text/html',
    body: '<!doctype html><body style="margin:0"><iframe id="frame" style="border:0;width:' + frameWidth + 'px;height:600px" src="/s/livesession?frame=1' +
      (compact ? '&compact=1' : '') + (studio ? '&studio=1' : '') + '"></iframe></body>'
  }));
  await page.goto(base + '/delivery-host');
  const frame = await (await page.locator('#frame').elementHandle()).contentFrame();
  await frame.locator('#grid:not([inert])').waitFor();
  await frame.locator('#ctext').waitFor({ state: 'attached' });
  assert.deepEqual(errors, [], 'pageerror during mount: ' + errors.join('; '));
  return { page, frame, errors };
}
async function appearance(page, frame, preset, scheme) {
  await page.evaluate(({preset, scheme}) => {
    const w = document.querySelector('#frame').contentWindow;
    w.postMessage({wsShell: 'theme', theme: scheme}, location.origin);
    w.postMessage({wsShell: 'appearance', fontMessenger: '', cmTheme: preset}, location.origin);
  }, {preset, scheme});
  await frame.waitForFunction(({preset, scheme}) => {
    const r = document.documentElement;
    return r.dataset.cmTheme === preset && r.dataset.theme === scheme;
  }, {preset, scheme});
}
async function sample(frame, text, held) {
  return frame.evaluate(({text, held}) => {
    const rows = Array.from(document.querySelectorAll('.msg.user' + (held ? '.held' : ':not(.held)')));
    const row = rows.find(el => el.querySelector('.bub')?.textContent.trim() === text);
    if (!row) throw new Error('row missing: ' + text);
    const bub = row.querySelector('.bub');
    const pick = (el, pseudo) => {
      const s = getComputedStyle(el, pseudo);
      return {content: s.content, mask: s.maskImage, bg: s.backgroundColor, color: s.color,
        width: s.width, height: s.height, pointer: s.pointerEvents, padding: s.padding, shadow: s.boxShadow};
    };
    return {row: pick(row), bubble: pick(bub), before: pick(row, '::before'),
      outside: pick(row, '::after'), inside: pick(bub, '::after'),
      accent: getComputedStyle(row).getPropertyValue('--cm-accent').trim(),
      check: getComputedStyle(row).getPropertyValue('--cm-check-fg').trim()};
  }, {text, held});
}
function marker(s, preset, held, unread = 'Unread', read = 'Read') {
  if (preset === 'mint') {
    assert.equal(s.outside.content, '"' + (held ? unread : read) + '"');
    assert.equal(s.outside.pointer, 'none');
    assert.equal(s.inside.content, 'none');
  } else if (preset === 'forest' || held) {
    assert.match(s.inside.mask, /data:image\/svg\+xml/);
    assert.equal(s.inside.width, '13px');
    assert.equal(s.inside.pointer, 'none');
    assert.notEqual(s.inside.bg, 'rgba(0, 0, 0, 0)');
    assert.match(decodeURIComponent(s.inside.mask), preset === 'forest'
      ? (held ? /M2 13l4 4L15 8/ : /M9 13l4 4L22 8/) : /circle/);
    assert.ok(s.inside.content.startsWith('""'), s.inside.content);
  } else {
    assert.equal(s.inside.content, 'none');
    assert.equal(s.outside.content, 'none');
  }
  if (preset === 'channel') assert.equal(s.before.content, '"U"', 'avatar retained');
}
async function toggleCSS(frame, enabled) {
  await frame.evaluate(({css, enabled}) => {
    if (!window.deliveryRules) {
      const parsed = new CSSStyleSheet();
      parsed.replaceSync(css);
      const texts = new Set(Array.from(parsed.cssRules, r => r.cssText));
      window.deliveryRules = [];
      for (const sheet of document.styleSheets) for (const r of sheet.cssRules) {
        if (texts.has(r.cssText)) window.deliveryRules.push([r, r.style.cssText]);
      }
      if (window.deliveryRules.length !== parsed.cssRules.length) throw new Error('delivery rule inventory mismatch');
    }
    for (const [rule, text] of window.deliveryRules) rule.style.cssText = enabled ? text : '';
  }, {css: deliveryCSS, enabled});
}
async function screenshot(page, name) {
  if (captureDir) await page.locator('#frame').screenshot({path: path.join(captureDir, name + '.png')});
}
async function send(context, page, frame, text) {
  let started, release;
  const entered = new Promise(r => { started = r; });
  const gate = new Promise(r => { release = r; });
  const seenRequests = [];
  const onReq = req => {
    if (req.method() !== 'GET') seenRequests.push(req.method() + ' ' + req.url());
  };
  page.on('request', onReq);
  await context.route('**/s/livesession/message', async route => {
    started();
    await gate;
    const response = await route.fetch();
    assert.equal(response.ok(), true, await response.text());
    await route.fulfill({response});
  });
  try {
    await frame.evaluate(text => {
      const field = document.querySelector('#ctext');
      field.value = text;
      field.dispatchEvent(new Event('input', {bubbles:true}));
    }, text);
    await frame.locator('#csend').click();
    let timer;
    const timeout = new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error('POST /s/livesession/message not intercepted within 10s')), 10000);
    });
    try {
      await Promise.race([entered, timeout]);
    } catch (err) {
      const diag = await frame.evaluate(() => {
        const grid = document.querySelector('#grid');
        const ctext = document.querySelector('#ctext');
        const csend = document.querySelector('#csend');
        return {
          gridInert: grid ? grid.inert : null,
          ctextValue: ctext ? ctext.value : null,
          csendDisabled: csend ? csend.disabled : null,
          outboxRows: document.querySelectorAll('.d-outbox-row').length,
          heldCount: document.querySelectorAll('.msg.user.held').length,
          toast: document.querySelector('#toast')?.textContent || '',
          readyState: document.readyState
        };
      });
      throw new Error(err.message + ' diag=' + JSON.stringify({ diag, seenRequests }));
    } finally {
      clearTimeout(timer);
    }
    await frame.locator('.d-outbox-row').waitFor({state:'visible'});
    assert.equal(await frame.locator('.msg.user.held').count(), 0, 'posting has no held mark');
    release();
    await frame.locator('.msg.user.held .bub').filter({hasText:text}).waitFor();
  } finally {
    release();
    page.off('request', onReq);
    await context.unroute('**/s/livesession/message');
  }
}
async function receive(context, frame, text) {
  const response = await context.request.post(adapter, {timeout:15000});
  assert.equal(response.status(), 204, await response.text());
  await frame.waitForFunction(text => !document.querySelector('.msg.user.held') &&
    Array.from(document.querySelectorAll('.msg.user:not(.held) .bub')).some(e => e.textContent.trim() === text), text);
}
async function noLabelLeak(frame) {
  assert.deepEqual(await frame.evaluate(() => ['--ws-cm-dl-unread', '--ws-cm-dl-read'].map(k =>
    getComputedStyle(document.documentElement).getPropertyValue(k))), ['', '']);
}
async function mountWidthProbe(frame) {
  await frame.evaluate(source => {
    if (!window.WsView || typeof window.WsView.mount !== 'function') {
      const script = document.createElement('script');
      script.textContent = source;
      document.head.appendChild(script);
    }
    const conv = document.querySelector('.conv');
    if (!conv || !window.WsView || typeof window.WsView.mount !== 'function') {
      throw new Error('compact ws:view runtime unavailable');
    }
    const plainRow = document.createElement('div');
    plainRow.className = 'msg fromlead';
    plainRow.dataset.compactWidthProbe = 'plain';
    const plainBubble = document.createElement('div');
    plainBubble.className = 'bub';
    plainBubble.textContent = 'Compact plain sibling';
    plainRow.appendChild(plainBubble);
    const viewRow = document.createElement('div');
    viewRow.className = 'msg fromlead';
    viewRow.dataset.compactWidthProbe = 'view';
    const viewBubble = document.createElement('div');
    viewBubble.className = 'bub';
    const mount = document.createElement('div');
    mount.className = 'wsv-mount';
    viewBubble.appendChild(mount);
    viewRow.appendChild(viewBubble);
    conv.append(plainRow, viewRow);
    window.WsView.mount('<ws:view><v:article><v:beat><v:card title="Width probe">Document isolation sample</v:card></v:beat></v:article></ws:view>', mount);
  }, wsViewClassic);
}
async function mountDocFrameWidthProbe(frame) {
  await frame.evaluate(() => {
    const conv = document.querySelector('.conv');
    if (!conv) throw new Error('compact document width probe conversation missing');
    const addRow = (probe, parent) => {
      const row = document.createElement('div');
      row.className = 'msg fromlead';
      row.dataset.compactDocFrameProbe = probe;
      const bubble = document.createElement('div');
      bubble.className = 'bub';
      const docFrame = document.createElement('iframe');
      docFrame.className = 'doc-frame';
      // Leave width unset: Chromium's 300px iframe intrinsic width is the
      // production failure mode this probe must catch.
      bubble.appendChild(docFrame);
      row.appendChild(bubble);
      parent.appendChild(row);
    };
    addRow('standalone', conv);
    const batch = document.createElement('div');
    batch.className = 'reply-batch';
    batch.dataset.compactDocFrameProbe = 'batch';
    addRow('batched', batch);
    conv.appendChild(batch);
  });
}
async function measureDocFrameWidths(frame) {
  return frame.evaluate(() => {
    const conv = document.querySelector('.conv');
    const convRect = conv.getBoundingClientRect();
    const convStyle = getComputedStyle(conv);
    const trackWidth = convRect.width - parseFloat(convStyle.paddingLeft) - parseFloat(convStyle.paddingRight);
    const rect = el => {
      const b = el.getBoundingClientRect();
      return {width: b.width, left: b.left, right: b.right};
    };
    const probes = ['standalone', 'batched'].map(probe => {
      const row = document.querySelector('[data-compact-doc-frame-probe="' + probe + '"]');
      const bubble = row.querySelector('.bub');
      const docFrame = row.querySelector('.doc-frame');
      const rowRect = rect(row);
      const bubbleStyle = getComputedStyle(bubble);
      const rowStyle = getComputedStyle(row);
      const available = rowRect.width - parseFloat(rowStyle.paddingLeft) - parseFloat(rowStyle.paddingRight) -
        parseFloat(bubbleStyle.marginLeft) - parseFloat(bubbleStyle.marginRight);
      const bubbleRect = rect(bubble);
      const docAvailable = bubbleRect.width - parseFloat(bubbleStyle.paddingLeft) - parseFloat(bubbleStyle.paddingRight);
      return {probe, row: rowRect, bubble: bubbleRect, docFrame: rect(docFrame), available, docAvailable};
    });
    return {feed: rect(conv), trackWidth, probes};
  });
}
async function measureViewWidths(frame) {
  return frame.evaluate(() => {
    const viewRow = document.querySelector('.msg.fromlead[data-compact-width-probe="view"]');
    const plainRow = document.querySelector('.msg.fromlead[data-compact-width-probe="plain"]');
    const conv = document.querySelector('.conv');
    if (!viewRow || !plainRow || !conv) throw new Error('compact width probe rows missing');
    const rect = el => { const b = el.getBoundingClientRect(); return { width: b.width, left: b.left, right: b.right }; };
    const convRect = rect(conv);
    const cs = getComputedStyle(conv);
    const trackWidth = convRect.width - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    const bubbleStyle = getComputedStyle(viewRow.querySelector('.bub'));
    const rowStyle = getComputedStyle(viewRow);
    return {
      theme: document.documentElement.dataset.cmTheme,
      trackWidth,
      feed: rect(conv),
      viewRow: rect(viewRow),
      viewBubble: rect(viewRow.querySelector('.bub')),
      mount: rect(viewRow.querySelector('.wsv-mount')),
      view: rect(viewRow.querySelector('.wsv-view')),
      plainRow: rect(plainRow),
      plainBubble: rect(plainRow.querySelector('.bub')),
      bubbleMargins: { left: parseFloat(bubbleStyle.marginLeft), right: parseFloat(bubbleStyle.marginRight) },
      rowPadding: { left: parseFloat(rowStyle.paddingLeft), right: parseFloat(rowStyle.paddingRight) }
    };
  });
}
async function measureViewWidthsWithoutContainmentFix(frame) {
  return frame.evaluate(() => {
    const style = document.createElement('style');
    style.id = 'compact-ws-view-width-baseline';
    style.textContent = `
      :root[data-compact="1"] .msg.fromlead:has(.wsv-mount),
      :root[data-compact="1"] .msg.fromlead:has(.wsv-view) {
        align-self: flex-start !important;
        width: auto !important;
        max-width: 94% !important;
      }
      :root[data-compact="1"] .msg.fromlead:has(.wsv-mount) > .bub,
      :root[data-compact="1"] .msg.fromlead:has(.wsv-view) > .bub,
      :root[data-compact="1"] .msg.fromlead:has(.wsv-mount) .wsv-mount,
      :root[data-compact="1"] .msg.fromlead:has(.wsv-mount) .wsv-view,
      :root[data-compact="1"] .msg.fromlead:has(.wsv-view) .wsv-view {
        width: auto !important;
      }`;
    document.head.appendChild(style);
    const viewRow = document.querySelector('.msg.fromlead[data-compact-width-probe="view"]');
    const bubble = viewRow.querySelector('.bub');
    const track = document.querySelector('.conv');
    const cs = getComputedStyle(track);
    const trackWidth = track.getBoundingClientRect().width - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    const before = { row: viewRow.getBoundingClientRect().width, bubble: bubble.getBoundingClientRect().width, trackWidth };
    style.remove();
    return before;
  });
}

(async () => {
  if (captureDir) fs.mkdirSync(captureDir, {recursive:true});
  const browser = await chromium.launch({headless:true});
  try {
    for (const scheme of ['dark', 'light']) {
      const context = await browser.newContext({viewport:{width:420,height:640},
        colorScheme:scheme, reducedMotion:'reduce'});
      await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
      const {page: fullPage, frame: full, errors: fullErrors} = await mount(context, false);
      await full.locator('.msg.user .bub').first().waitFor();
      for (const preset of presets) {
        const {page, frame, errors} = await mount(context, true);
        assert.equal(await frame.locator('html').getAttribute('data-cm-theme'), 'default', 'unset config first paint');
        if (preset === 'channel') await appearance(page, frame, preset, scheme);
        if (preset === 'default' || preset === 'channel') {
          await mountWidthProbe(frame);
          const before = preset === 'default' && scheme === 'dark'
            ? await measureViewWidthsWithoutContainmentFix(frame) : null;
          const after = await measureViewWidths(frame);
          if (before) {
            assert.ok(before.bubble < before.trackWidth * 0.7,
              'without the width fix, the contained view bubble remains collapsed: ' + JSON.stringify(before));
          }
          if (preset === 'default') {
            assert.ok(after.viewRow.width >= after.trackWidth * 0.99 && after.viewRow.width <= after.trackWidth + 1,
              'default view row fills the compact message track: ' + JSON.stringify(after));
            assert.ok(after.plainBubble.width < after.trackWidth * 0.7,
              'default plain lead bubble remains shrink-to-fit: ' + JSON.stringify(after));
          } else {
            const available = after.viewRow.width - after.rowPadding.left - after.rowPadding.right -
              after.bubbleMargins.left - after.bubbleMargins.right;
            assert.ok(after.viewBubble.right <= after.viewRow.right + 1,
              'channel view bubble respects the row right edge: ' + JSON.stringify(after));
            assert.ok(after.view.width <= after.feed.right - after.view.left + 1 && after.view.right <= after.feed.right + 1,
              'channel view stays inside the feed right edge: ' + JSON.stringify(after));
            assert.ok(after.viewBubble.width >= available - 1 && after.viewBubble.width <= available + 1,
              'channel view bubble uses available gutter-adjusted width: ' + JSON.stringify({after, available}));
          }
          assert.ok(after.viewBubble.width > 0 && after.view.width > 0,
            'view bubble and view have measurable width: ' + JSON.stringify(after));
          console.log('compact ws:view widths', JSON.stringify({before, after}));
        }
        await frame.evaluate(() => {window.deliveryNavigation = 'alive';});
        await appearance(page, frame, preset, scheme);
        assert.equal(await frame.evaluate(() => window.deliveryNavigation), 'alive');
        const text = 'Delivery ' + preset + ' ' + scheme;
        await send(context, page, frame, text);
        const queued = await sample(frame, text, true);
        marker(queued, preset, true);
        if (['default','butter','skyline','channel'].includes(preset)) {
          await toggleCSS(frame, false);
          const before = await sample(frame, text, true);
          await toggleCSS(frame, true);
          assert.notEqual(queued.bubble.bg, before.bubble.bg, 'held fill differs from baseline');
        }
        await screenshot(page, 'queued-' + preset + '-' + scheme);
        // Removing the boot properties must not suppress glyph painting.
        if (preset !== 'mint') {
          await frame.evaluate(() => {
            window.labelValues = ['--ws-cm-dl-unread','--ws-cm-dl-read'].map(k => document.documentElement.style.getPropertyValue(k));
            ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach(k => document.documentElement.style.removeProperty(k));
          });
          marker(await sample(frame, text, true), preset, true);
          await frame.evaluate(() => ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach((k,i) =>
            document.documentElement.style.setProperty(k, window.labelValues[i])));
        }
        // Live switch from a non-default preset back to default must apply default's held treatment.
        if (preset === 'mint') {
          await appearance(page, frame, 'default', scheme);
          assert.equal(await frame.locator('html').getAttribute('data-cm-theme'), 'default');
          marker(await sample(frame, text, true), 'default', true);
          await appearance(page, frame, preset, scheme);
          marker(await sample(frame, text, true), preset, true);
          assert.equal(await frame.evaluate(() => window.deliveryNavigation), 'alive');
        }
        // Full-page held bubble stays identical with and without the delivery sheet.
        await full.locator('.msg.user.held .bub').filter({hasText:text}).waitFor();
        await full.evaluate(({preset,scheme}) => {
          document.documentElement.dataset.cmTheme = preset;
          document.documentElement.dataset.theme = scheme;
        }, {preset,scheme});
        const fullHeldBefore = await sample(full, text, true);
        await toggleCSS(full, false);
        assert.deepEqual(await sample(full, text, true), fullHeldBefore, 'full-page held unchanged');
        await toggleCSS(full, true);
        // A fresh studio compact frame proves the server-held path and studio=1 share the same mark.
        const {page: serverPage, frame: serverFrame, errors: serverErrors} = await mount(context, true, true);
        assert.equal(await serverFrame.locator('html').getAttribute('data-cm-theme'), 'default', 'studio unset config first paint');
        await appearance(serverPage, serverFrame, preset, scheme);
        marker(await sample(serverFrame, text, true), preset, true);
        assert.deepEqual(serverErrors, []);
        await serverPage.close();
        await receive(context, frame, text);
        const received = await sample(frame, text, false);
        marker(received, preset, false);
        if (preset === 'forest') {
          assert.equal(received.inside.bg, scheme === 'dark' ? 'rgb(83, 189, 235)' : 'rgb(52, 183, 241)');
          // Hovering a forest received message must reveal .d-acts without overlapping the in-bubble check.
          const forestRow = frame.locator('.msg.user:not(.held)').filter({hasText: text}).first();
          await forestRow.hover();
          await frame.waitForFunction(text => {
            const row = Array.from(document.querySelectorAll('.msg.user:not(.held)')).find(e => e.querySelector('.bub')?.textContent.trim() === text);
            return row && parseFloat(getComputedStyle(row.querySelector('.d-acts')).opacity) > 0.5;
          }, text);
          const hoverGeom = await frame.evaluate(text => {
            const row = Array.from(document.querySelectorAll('.msg.user:not(.held)')).find(e => e.querySelector('.bub')?.textContent.trim() === text);
            const b = row.querySelector('.bub').getBoundingClientRect();
            const a = row.querySelector('.d-acts').getBoundingClientRect();
            const as = getComputedStyle(row.querySelector('.d-acts'));
            const s = getComputedStyle(row.querySelector('.bub'), '::after');
            const w = parseFloat(s.width), h = parseFloat(s.height);
            const r = parseFloat(s.right), bot = parseFloat(s.bottom);
            const check = {left: b.right - r - w, right: b.right - r, top: b.bottom - bot - h, bottom: b.bottom - bot};
            return {check, toolbar: {left: a.left, right: a.right, top: a.top, bottom: a.bottom}, opacity: parseFloat(as.opacity)};
          }, text);
          assert.ok(hoverGeom.opacity > 0.5, 'forest hover reveals .d-acts: ' + JSON.stringify(hoverGeom));
          assert.ok(hoverGeom.toolbar.right <= hoverGeom.check.left || hoverGeom.toolbar.left >= hoverGeom.check.right ||
            hoverGeom.toolbar.bottom <= hoverGeom.check.top || hoverGeom.toolbar.top >= hoverGeom.check.bottom,
            'forest hover .d-acts overlaps check: ' + JSON.stringify(hoverGeom));
          assert.ok(hoverGeom.toolbar.left >= 0, 'forest .d-acts stays inside frame: ' + JSON.stringify(hoverGeom));
          await page.mouse.move(1, 1);
          await frame.evaluate(() => ['--ws-cm-dl-unread','--ws-cm-dl-read'].forEach(k => document.documentElement.style.removeProperty(k)));
          marker(await sample(frame, text, false), preset, false);
        }
        if (['default','butter','skyline','channel'].includes(preset)) {
          await toggleCSS(frame, false);
          assert.deepEqual(received, await sample(frame, text, false), 'received bubble unchanged');
          await toggleCSS(frame, true);
        }
        if (['mint','forest'].includes(preset)) await screenshot(page, 'received-' + preset + '-' + scheme);
        // Every full-page preset stays identical with and without the delivery sheet.
        await full.evaluate(({preset,scheme}) => {
          document.documentElement.dataset.cmTheme = preset;
          document.documentElement.dataset.theme = scheme;
        }, {preset,scheme});
        const fullText = await full.locator('.msg.user:not(.held) .bub').first().textContent();
        const fullBefore = await sample(full, fullText.trim(), false);
        await toggleCSS(full, false);
        assert.deepEqual(await sample(full, fullText.trim(), false), fullBefore, 'full-page received unchanged');
        await toggleCSS(full, true);
        await noLabelLeak(full);
        const docEl = frame.locator('iframe.doc-frame').first();
        await docEl.waitFor({state:'attached'});
        await noLabelLeak(await (await docEl.elementHandle()).contentFrame());
        await appearance(page, frame, 'default', scheme);
        assert.equal(await frame.locator('html').getAttribute('data-cm-theme'), 'default');
        assert.deepEqual(errors, []);
        await page.close();
      }
      const widthProbes = (process.env.WS_COMPACT_DELIVERY_WIDTHS || '360,540')
        .split(',').map(value => Number(value.trim())).filter(Number.isFinite);
      for (const width of widthProbes) {
        for (const preset of presets) {
          const {page, frame, errors} = await mount(context, true, false, width);
          await appearance(page, frame, preset, scheme);
          await mountDocFrameWidthProbe(frame);
          const geometry = await measureDocFrameWidths(frame);
          for (const probe of geometry.probes) {
            assert.ok(probe.row.width >= geometry.trackWidth * 0.99,
              'production doc-frame row fills the compact track: ' + JSON.stringify({width, scheme, preset, geometry}));
            assert.ok(probe.bubble.width >= probe.available - 0.5 && probe.bubble.width <= probe.available + 0.5,
              'production doc-frame bubble fills its gutter-adjusted row: ' + JSON.stringify({width, scheme, preset, geometry}));
            assert.ok(probe.docFrame.width >= probe.docAvailable - 0.5 && probe.docFrame.width <= probe.docAvailable + 0.5,
              'production doc-frame fills its bubble: ' + JSON.stringify({width, scheme, preset, geometry}));
            if (width >= 540) {
              assert.ok(probe.bubble.width >= geometry.trackWidth * 0.85,
                'doc-frame bubble fills the wide compact track: ' + JSON.stringify({width, scheme, preset, geometry}));
              assert.ok(probe.docFrame.width >= geometry.trackWidth * 0.85,
                'doc-frame fills the wide compact track: ' + JSON.stringify({width, scheme, preset, geometry}));
            }
            if (preset === 'channel') {
              assert.ok(probe.bubble.right <= geometry.feed.right + 0.01,
                'channel doc-frame bubble does not overflow the feed: ' + JSON.stringify({width, scheme, probe, geometry}));
              assert.ok(probe.docFrame.right <= geometry.feed.right + 0.01,
                'channel doc-frame does not overflow the feed: ' + JSON.stringify({width, scheme, probe, geometry}));
            }
          }
          assert.deepEqual(errors, []);
          await page.close();
        }
      }
      assert.deepEqual(fullErrors, []);
      await context.close();
    }
    // Touch/hover-none geometry check: mint label never intersects the visible .d-acts toolbar.
    for (const scheme of ['dark', 'light']) {
      const touch = await browser.newContext({viewport:{width:420,height:640},
        colorScheme:scheme, reducedMotion:'reduce', hasTouch:true, isMobile:true});
      await touch.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
      const {page, frame, errors} = await mount(touch, true);
      await appearance(page, frame, 'mint', scheme);
      const text = 'Delivery mint ' + scheme;
      const geometry = await frame.evaluate(text => {
        const row = Array.from(document.querySelectorAll('.msg.user:not(.held)')).find(e => e.querySelector('.bub')?.textContent.trim() === text);
        if (!row) throw new Error('mint row missing: ' + text);
        const r = row.getBoundingClientRect(), b = row.querySelector('.bub').getBoundingClientRect();
        const a = row.querySelector('.d-acts').getBoundingClientRect(), s = getComputedStyle(row,'::after');
        const canvas = document.createElement('canvas'), ctx = canvas.getContext('2d');
        ctx.font = s.font;
        const w = ctx.measureText(s.content.slice(1,-1)).width;
        const label = {left:r.left - 6 - w, right:r.left - 6, bottom:r.bottom - parseFloat(s.bottom)};
        return {label, toolbar:{left:a.left,right:a.right,top:a.top,bottom:a.bottom},
          bubbleBottom:b.bottom, hoverNone:matchMedia('(hover: none)').matches};
      }, text);
      assert.equal(geometry.hoverNone, true);
      assert.ok(geometry.label.right <= geometry.toolbar.left || geometry.label.bottom <= geometry.toolbar.top);
      assert.ok(geometry.label.left >= 0, 'outside label stays inside narrow frame');
      assert.ok(Math.abs(geometry.label.bottom - geometry.bubbleBottom) <= 2);
      // Forest touch/hover-none check: visible .d-acts never overlaps the bottom-right double check.
      await appearance(page, frame, 'forest', scheme);
      const forestText = 'Delivery forest ' + scheme;
      const forestTouch = await frame.evaluate(text => {
        const row = Array.from(document.querySelectorAll('.msg.user:not(.held)')).find(e => e.querySelector('.bub')?.textContent.trim() === text);
        if (!row) throw new Error('forest row missing: ' + text);
        const b = row.querySelector('.bub').getBoundingClientRect();
        const a = row.querySelector('.d-acts').getBoundingClientRect();
        const s = getComputedStyle(row.querySelector('.bub'), '::after');
        const w = parseFloat(s.width), h = parseFloat(s.height);
        const r = parseFloat(s.right), bot = parseFloat(s.bottom);
        const check = {left: b.right - r - w, right: b.right - r, top: b.bottom - bot - h, bottom: b.bottom - bot};
        return {check, toolbar: {left: a.left, right: a.right, top: a.top, bottom: a.bottom}, hoverNone: matchMedia('(hover: none)').matches};
      }, forestText);
      assert.equal(forestTouch.hoverNone, true);
      assert.ok(forestTouch.toolbar.right <= forestTouch.check.left || forestTouch.toolbar.left >= forestTouch.check.right ||
        forestTouch.toolbar.bottom <= forestTouch.check.top || forestTouch.toolbar.top >= forestTouch.check.bottom,
        'forest touch .d-acts overlaps check: ' + JSON.stringify(forestTouch));
      assert.ok(forestTouch.toolbar.left >= 0, 'forest touch .d-acts stays inside frame');
      assert.deepEqual(errors, []);
      await touch.close();
    }
    const ko = await browser.newContext({viewport:{width:420,height:640}, locale:'ko-KR'});
    await ko.addCookies([{name:'ws_dashboard_lang',value:'ko',url:base}]);
    const {page, frame, errors: koErrors} = await mount(ko, true);
    await appearance(page, frame, 'mint', 'dark');
    const text = 'Localized delivery';
    await send(ko, page, frame, text);
    marker(await sample(frame,text,true), 'mint', true, '안 읽음','읽음');
    await receive(ko,frame,text);
    marker(await sample(frame,text,false), 'mint', false, '안 읽음','읽음');
    assert.deepEqual(koErrors, []);
    await ko.close();
    if (captureDir) {
      const context = await browser.newContext({viewport:{width:1680,height:1000}});
      const mock = await context.newPage();
      await mock.goto(pathToFileURL(path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html')).href);
      await mock.addStyleTag({content:'*,*::before,*::after{transition:none!important;animation:none!important}'});
      for (const scheme of ['dark','light']) for (const preset of ['mint','forest']) {
        await mock.evaluate(({scheme,preset}) => {
          document.documentElement.dataset.theme = scheme;
          document.documentElement.dataset.cmTheme = preset;
          document.querySelector('#live-cm-popup').dataset.cmTheme = preset;
        }, {scheme,preset});
        await mock.locator('#live-cm-popup').screenshot({path:path.join(captureDir,'reference-'+preset+'-'+scheme+'.png')});
      }
      await context.close();
    }
    console.log('PASS: sending/queued/received 6x2; server-held and studio; first-paint glyphs; default/unset/live switch; touch geometry; ko; received baselines; full-page and document isolation');
  } finally {await browser.close();}
})().catch(e => {console.error(e);process.exitCode=1;});
