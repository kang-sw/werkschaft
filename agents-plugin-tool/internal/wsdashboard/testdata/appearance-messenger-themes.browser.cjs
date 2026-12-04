const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);
const captureDir = process.env.WS_CAPTURE_DIR || '';
const PRESETS = ['default', 'butter', 'skyline', 'channel', 'mint', 'forest'];
const FONT_AREAS = ['ui', 'chat', 'code', 'term', 'messenger'];
const FONT_KEY = 'ws_dashboard_fonts';

const OPTIONAL_SELECTORS = [
  '.ws-cm-channel-hash',
  '.ws-cm-date-divider',
  '.ws-cm-msg-av.user-av',
  '.ws-cm-inline-time',
  '.ws-cm-inbubble-meta',
  '.ws-cm-sent-check',
  '.ws-cm-send-lbl',
];

async function setColorScheme(page, scheme) {
  await page.evaluate(s => {
    document.documentElement.setAttribute('data-theme', s);
    window.WsCompanionMessenger?.syncTheme?.(s);
    const sf = document.querySelector('iframe.sframe.on');
    sf?.contentWindow?.postMessage({ wsShell: 'theme', theme: s }, location.origin);
  }, scheme);
  await page.waitForFunction(s => document.documentElement.getAttribute('data-theme') === s, scheme);
}

async function waitBrainTheme(brain, scheme, preset) {
  await brain.waitForFunction(({ scheme, preset }) =>
    document.documentElement.getAttribute('data-theme') === scheme &&
    document.documentElement.getAttribute('data-cm-theme') === preset,
    { scheme, preset }
  );
}

async function samplePopup(page) {
  return page.evaluate(() => {
    const pick = (sel, props) => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const cs = getComputedStyle(el);
      const out = {};
      for (const p of props) out[p] = cs[p];
      return out;
    };
    const sendSel = document.querySelector('.ws-cm-popup .cc-send') ? '.ws-cm-popup .cc-send' : '.ws-cm-popup .ws-cm-send-btn';
    const compSel = document.querySelector('.ws-cm-popup .ws-cm-cc') ? '.ws-cm-popup .ws-cm-cc' : '.ws-cm-popup .ws-cm-composer';
    return {
      popup: pick('.ws-cm-popup', ['backgroundColor', 'backgroundImage', 'borderRadius']),
      header: pick('.ws-cm-popup .ws-cm-header', ['backgroundColor', 'color']),
      avatar: pick('.ws-cm-popup .ws-cm-avatar', ['display']),
      hash: pick('.ws-cm-popup .ws-cm-channel-hash', ['display']),
      aiBubble: pick('.ws-cm-popup .ws-cm-msg.ai .ws-cm-bubble', ['backgroundColor', 'color', 'borderRadius']),
      userBubble: pick('.ws-cm-popup .ws-cm-msg.user .ws-cm-bubble', ['backgroundColor', 'color', 'borderRadius']),
      userAv: pick('.ws-cm-popup .ws-cm-msg-av.user-av', ['display']),
      inlineTime: pick('.ws-cm-popup .ws-cm-inline-time', ['display']),
      outMeta: pick('.ws-cm-popup .ws-cm-out-meta', ['display']),
      inMeta: pick('.ws-cm-popup .ws-cm-inbubble-meta', ['display']),
      sentCheck: pick('.ws-cm-popup .ws-cm-msg.user .ws-cm-sent-check', ['display']),
      sendLbl: pick('.ws-cm-popup .ws-cm-send-lbl', ['display']),
      sendSvg: pick(sendSel + ' svg', ['display']),
      composer: pick(compSel, ['backgroundColor', 'borderRadius']),
      send: pick(sendSel, ['backgroundColor', 'color', 'borderRadius']),
      dateDivider: pick('.ws-cm-popup .ws-cm-date-divider', ['display']),
      time: pick('.ws-cm-popup .ws-cm-time', ['color', 'fontSize']),
    };
  });
}

async function sampleBrain(brain) {
  return brain.evaluate(() => {
    const pick = (sel, props) => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const cs = getComputedStyle(el);
      const out = {};
      for (const p of props) out[p] = cs[p];
      return out;
    };
    return {
      canvas: pick('.dwrap', ['backgroundColor', 'backgroundImage']),
      aiBubble: pick('.msg.fromlead .bub', ['backgroundColor', 'color', 'borderRadius']),
      userBubble: pick('.msg.user .bub', ['backgroundColor', 'color', 'borderRadius']),
      composer: pick('.dgrid.live > .composer', ['backgroundColor', 'borderRadius']),
      send: pick('.composer .csend', ['backgroundColor', 'color', 'borderRadius']),
      userMh: pick('.msg.user .mh', ['display', 'justifyContent']),
    };
  });
}

async function readDocIsolation(frame) {
  return frame.evaluate(areas => {
    const root = document.documentElement;
    const cs = getComputedStyle(root);
    const leaked = [];
    for (let i = 0; i < root.style.length; i++) {
      const prop = root.style[i];
      if (prop.startsWith('--cm-') || prop.startsWith('--ws-cm-') || prop.startsWith('--ws-font-')) leaked.push(prop);
    }
    const probeNames = [
      '--cm-bg', '--cm-header', '--cm-bubble-ai', '--cm-bubble-user',
      '--ws-cm-bg', '--ws-cm-header', '--ws-cm-bubble-ai', '--ws-cm-bubble-user',
      ...areas.map(a => '--ws-font-' + a),
    ];
    for (const p of probeNames) {
      if (cs.getPropertyValue(p).trim()) leaked.push(p);
    }
    return {
      cmThemeAttr: root.getAttribute('data-cm-theme'),
      leaked,
      bodyFont: getComputedStyle(document.body).fontFamily,
    };
  }, FONT_AREAS);
}

async function readHostOutsideStyles(page, session) {
  const hostRail = await page.evaluate(() => {
    const rail = document.querySelector('.rail');
    const body = document.body;
    const rs = rail ? getComputedStyle(rail) : null;
    const bs = getComputedStyle(body);
    return {
      bodyBg: bs.backgroundColor,
      railBg: rs?.backgroundColor || '',
      railColor: rs?.color || '',
    };
  });
  const convoBoard = await session.evaluate(() => {
    const pick = sel => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const cs = getComputedStyle(el);
      return {
        bg: cs.backgroundColor,
        color: cs.color,
        radius: cs.borderRadius,
      };
    };
    return {
      convo: pick('.convo'),
      aiBub: pick('.msg.fromlead .bub'),
      userBub: pick('.msg.user .bub'),
      composer: pick('#composer'),
      bcol: pick('#bcol'),
    };
  });
  return { hostRail, convoBoard };
}

(async () => {
  if (captureDir) fs.mkdirSync(captureDir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1680, height: 1000 },
      locale: 'en-US',
      reducedMotion: 'reduce',
    });

    // 1. First paint: compact iframe rendered by server already carries data-cm-theme="forest"
    //    and computed forest canvas styles before any host postMessage arrives.
    await context.route('**/compact-first-paint-host', route =>
      route.fulfill({
        contentType: 'text/html',
        body: '<!doctype html><html><body style="margin:0"><iframe id="fp" src="/s/boardsession?frame=1&compact=1" style="width:360px;height:480px;border:0"></iframe></body></html>',
      })
    );
    const firstPaintPage = await context.newPage();
    await firstPaintPage.goto(base + '/compact-first-paint-host');
    const fpFrame = await (await firstPaintPage.locator('iframe#fp').elementHandle()).contentFrame();
    await fpFrame.locator('.dwrap').waitFor();
    const firstPaint = await fpFrame.evaluate(() => ({
      compact: document.documentElement.getAttribute('data-compact'),
      cmTheme: document.documentElement.getAttribute('data-cm-theme'),
      bg: getComputedStyle(document.querySelector('.dwrap')).backgroundColor,
      bgImg: getComputedStyle(document.querySelector('.dwrap')).backgroundImage,
    }));
    assert.equal(firstPaint.compact, '1', 'compact attribute rendered by server');
    assert.equal(firstPaint.cmTheme, 'forest', 'compact frame first paint carries configured preset');
    assert.match(firstPaint.bgImg, /data:image\/svg\+xml/, 'compact frame first paint already renders forest inline SVG tile');
    await firstPaintPage.close();

    // 2. Main shell page: Brain mode + host conversation/board + doc-frame isolation.
    await context.route('**/appearance-writer', route =>
      route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>Writer</title>' })
    );
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(base + '/s/livesession');

    const session = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await session.locator('#ctext').waitFor({ state: 'attached' });
    await session.locator('.msg.fromlead .bub').first().waitFor();
    const docFrameEl = session.locator('iframe.doc-frame').first();
    await docFrameEl.waitFor({ state: 'attached' });
    const sessionDoc = await (await docFrameEl.elementHandle()).contentFrame();
    await sessionDoc.waitForFunction(() => document.body?.textContent.includes('Document isolation sample'));

    // Capture baseline doc-frame isolation and host outside styles BEFORE touching any theme/font.
    const docBaseline = await readDocIsolation(sessionDoc);
    assert.equal(docBaseline.cmThemeAttr, null, 'doc-frame starts without data-cm-theme');
    assert.deepEqual(docBaseline.leaked, [], 'doc-frame starts without leaked custom properties');

    await page.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
    // Host popup mounted with configured initial preset ("forest").
    assert.equal(
      await page.evaluate(() => document.querySelector('#companion-messenger')?.getAttribute('data-cm-theme')),
      'forest',
      'host popup mounts with window.wsCompanionConfig.messengerTheme'
    );

    await page.evaluate(() => window.WsCompanionMessenger.open());
    await page.locator('iframe.ws-cm-frame').waitFor();
    const brain = await (await page.locator('iframe.ws-cm-frame').elementHandle()).contentFrame();
    await brain.locator('.msg.fromlead .bub').first().waitFor();
    await brain.locator('.msg.user .bub').first().waitFor();
    await brain.locator('#ctext').waitFor({ state: 'attached' });

    // Plant navigation-survival marker in Brain iframe to prove postMessage switches never reload it.
    await brain.evaluate(() => { window.__brainNavMarker = 'alive-no-reload'; });

    // 3. Also prepare a dedicated host-popup legacy page (Brain 404 -> legacy thread + ws-cm-doc frame).
    const legacyPage = await context.newPage();
    legacyPage.on('pageerror', e => errors.push('legacy: ' + e.message));
    const docSrcdoc = await session.locator('iframe.doc-frame').first().getAttribute('srcdoc');
    const docSandbox = await session.locator('iframe.doc-frame').first().getAttribute('sandbox');
    const now = Date.now();
    const legacyMsgs = [
      { id: 'lg-1', sender: 'companion', text: 'Reviewed `dashboard-compact-themes.css` — all six presets are wired cleanly.', createdAt: now - 180000 },
      { id: 'lg-2', sender: 'user', text: 'Great! Let us verify Dark and Light palettes side by side.', createdAt: now - 120000 },
      { id: 'lg-3', sender: 'companion', text: '<ws:view><v:card title="Popup doc">Isolated popup doc</v:card></ws:view>', createdAt: now - 60000 },
    ];
    await legacyPage.route('**/api/companion/brain', route => route.fulfill({ status: 404, contentType: 'application/json', body: '{}' }));
    await legacyPage.route('**/api/companion/phone/thread', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ seq: 1, state: 'laptop_ambient', posture: 'laptop', messages: legacyMsgs, unreadClient: 0, unreadAgent: 0, tier1Summary: [] }),
    }));
    await legacyPage.route('**/api/companion/phone/render*', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        html: `<div class="doc-frame" data-doc-key="popup-doc-1" data-sandbox="${(docSandbox || '').replace(/"/g, '&quot;')}" data-srcdoc="${(docSrcdoc || '').replace(/&/g, '&amp;').replace(/"/g, '&quot;')}"></div>`,
      }),
    }));
    await legacyPage.goto(base + '/s/livesession');
    await legacyPage.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
    await legacyPage.evaluate(() => window.WsCompanionMessenger.open());
    await legacyPage.locator('#companion-messenger .ws-cm-msg.user .ws-cm-bubble').waitFor();
    await legacyPage.locator('#companion-messenger iframe.ws-cm-doc').waitFor({ state: 'attached' });
    const popupDoc = await (await legacyPage.locator('#companion-messenger iframe.ws-cm-doc').elementHandle()).contentFrame();
    await popupDoc.waitForFunction(() => document.body?.textContent.includes('Document isolation sample'));
    const popupDocBaseline = await readDocIsolation(popupDoc);
    assert.equal(popupDocBaseline.cmThemeAttr, null, 'ws-cm-doc starts without data-cm-theme');
    assert.deepEqual(popupDocBaseline.leaked, [], 'ws-cm-doc starts without leaked custom properties');

    // 4. Test every preset x Dark/Light on both Brain iframe and host legacy popup.
    for (const scheme of ['dark', 'light']) {
      await setColorScheme(page, scheme);
      await setColorScheme(legacyPage, scheme);
      await waitBrainTheme(brain, scheme, await page.evaluate(() => document.querySelector('#companion-messenger').getAttribute('data-cm-theme')));
      const outsideBefore = await readHostOutsideStyles(page, session);

      const popupSigs = new Map();
      const brainSigs = new Map();

      for (const preset of PRESETS) {
        // Trigger live config update through the host messenger API (same path as shCompanionConfigure).
        await page.evaluate(p => {
          window.wsCompanionConfig = { ...(window.wsCompanionConfig || {}), messengerTheme: p };
          window.WsCompanionMessenger.syncMessengerTheme(p);
        }, preset);
        await legacyPage.evaluate(p => {
          window.wsCompanionConfig = { ...(window.wsCompanionConfig || {}), messengerTheme: p };
          window.WsCompanionMessenger.syncMessengerTheme(p);
        }, preset);
        await waitBrainTheme(brain, scheme, preset);

        // Verify Brain iframe was NOT reloaded.
        assert.equal(await brain.evaluate(() => window.__brainNavMarker), 'alive-no-reload', `Brain must not reload on ${scheme}/${preset}`);

        const pSample = await samplePopup(legacyPage);
        const bSample = await sampleBrain(brain);

        // Popup & Brain matching elements must have identical computed colors.
        assert.equal(bSample.canvas.backgroundColor, pSample.popup.backgroundColor, `${scheme}/${preset}: canvas bg matches popup`);
        assert.equal(bSample.aiBubble.backgroundColor, pSample.aiBubble.backgroundColor, `${scheme}/${preset}: AI bubble bg matches`);
        assert.equal(bSample.aiBubble.color, pSample.aiBubble.color, `${scheme}/${preset}: AI bubble fg matches`);
        assert.equal(bSample.userBubble.backgroundColor, pSample.userBubble.backgroundColor, `${scheme}/${preset}: user bubble bg matches`);
        assert.equal(bSample.userBubble.color, pSample.userBubble.color, `${scheme}/${preset}: user bubble fg matches`);
        if (preset !== 'default') {
          assert.equal(bSample.composer.backgroundColor, pSample.composer.backgroundColor, `${scheme}/${preset}: composer bg matches`);
          assert.equal(bSample.send.backgroundColor, pSample.send.backgroundColor, `${scheme}/${preset}: send bg matches`);
          assert.equal(bSample.send.color, pSample.send.color, `${scheme}/${preset}: send fg matches`);
        }

        // Preset-specific structural checks.
        if (preset === 'forest') {
          assert.match(pSample.popup.backgroundImage, /data:image\/svg\+xml/, `${scheme}/forest popup has inline SVG tile`);
          assert.match(bSample.canvas.backgroundImage, /data:image\/svg\+xml/, `${scheme}/forest Brain has inline SVG tile`);
          assert.notEqual(pSample.inMeta.display, 'none', `${scheme}/forest shows in-bubble meta`);
          assert.equal(pSample.outMeta.display, 'none', `${scheme}/forest hides outside meta`);
          assert.notEqual(pSample.sentCheck.display, 'none', `${scheme}/forest shows single sent check on user rows`);
        } else if (preset === 'skyline') {
          assert.notEqual(pSample.inMeta.display, 'none', `${scheme}/skyline shows in-bubble meta`);
          assert.equal(pSample.outMeta.display, 'none', `${scheme}/skyline hides outside meta`);
          assert.equal(pSample.sentCheck.display, 'none', `${scheme}/skyline hides sent check`);
        } else if (preset === 'channel') {
          assert.equal(pSample.avatar.display, 'none', `${scheme}/channel hides header avatar`);
          assert.notEqual(pSample.hash.display, 'none', `${scheme}/channel shows # header mark`);
          assert.equal(pSample.userAv.display, 'grid', `${scheme}/channel shows user avatar`);
          assert.notEqual(pSample.inlineTime.display, 'none', `${scheme}/channel shows inline header timestamp`);
          assert.equal(pSample.aiBubble.backgroundColor, 'rgba(0, 0, 0, 0)', `${scheme}/channel AI bubble transparent`);
          assert.equal(bSample.userMh.display, 'flex', `${scheme}/channel Brain shows user header`);
          assert.equal(bSample.userMh.justifyContent, 'flex-start', `${scheme}/channel Brain left-aligns user header`);
        } else if (preset === 'butter') {
          assert.notEqual(pSample.sendLbl.display, 'none', `${scheme}/butter shows Send text label`);
          assert.equal(pSample.sendSvg.display, 'none', `${scheme}/butter hides Send icon`);
        }

        const pSig = JSON.stringify([
          pSample.popup.backgroundColor, pSample.header.backgroundColor,
          pSample.aiBubble.backgroundColor, pSample.userBubble.backgroundColor,
          pSample.send.backgroundColor, pSample.popup.borderRadius,
        ]);
        const bSig = JSON.stringify([
          bSample.canvas.backgroundColor, bSample.aiBubble.backgroundColor,
          bSample.userBubble.backgroundColor, bSample.send.backgroundColor,
        ]);
        for (const [prevPreset, prevSig] of popupSigs) {
          assert.notEqual(pSig, prevSig, `${scheme}: popup preset ${preset} must differ from ${prevPreset}`);
        }
        for (const [prevPreset, prevSig] of brainSigs) {
          assert.notEqual(bSig, prevSig, `${scheme}: Brain preset ${preset} must differ from ${prevPreset}`);
        }
        popupSigs.set(preset, pSig);
        brainSigs.set(preset, bSig);

        // Host conversation & board outside .ws-cm-popup must remain completely unchanged.
        assert.deepEqual(await readHostOutsideStyles(page, session), outsideBefore, `${scheme}/${preset}: host outside styles unchanged`);

        if (captureDir) {
          // Hide ws-cm-doc message during capture of legacy popup? Keep clean realistic thread screenshot.
          await legacyPage.locator('#companion-messenger').screenshot({ path: path.join(captureDir, `popup-${preset}-${scheme}.png`) });
          await page.locator('#companion-messenger').screenshot({ path: path.join(captureDir, `brain-${preset}-${scheme}.png`) });
        }
      }

      // 5. default vs unset attribute: identical computed styles + all optional nodes display:none.
      await page.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('default'));
      await legacyPage.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('default'));
      await waitBrainTheme(brain, scheme, 'default');
      const popupWithDefault = await samplePopup(legacyPage);
      const brainWithDefault = await sampleBrain(brain);

      // Verify all optional nodes are display:none in default.
      const defaultOptDisplays = await legacyPage.evaluate(sels =>
        sels.map(sel => [sel, getComputedStyle(document.querySelector('#companion-messenger ' + sel)).display]),
        OPTIONAL_SELECTORS
      );
      for (const [sel, disp] of defaultOptDisplays) {
        assert.equal(disp, 'none', `${scheme}/default: optional node ${sel} must be display:none`);
      }

      // Remove data-cm-theme attribute and compare.
      await legacyPage.evaluate(() => document.querySelector('#companion-messenger').removeAttribute('data-cm-theme'));
      await brain.evaluate(() => document.documentElement.removeAttribute('data-cm-theme'));
      const popupUnset = await samplePopup(legacyPage);
      const brainUnset = await sampleBrain(brain);
      assert.deepEqual(popupWithDefault, popupUnset, `${scheme}: popup default vs unset attribute must have identical computed styles`);
      assert.deepEqual(brainWithDefault, brainUnset, `${scheme}: Brain default vs unset attribute must have identical computed styles`);

      // Restore data-cm-theme="default" before the next color-scheme iteration.
      await page.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('default'));
      await legacyPage.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('default'));
      await waitBrainTheme(brain, scheme, 'default');
    }

    // 6. Invalid cmTheme via postMessage normalizes to default without reloading Brain.
    await page.evaluate(() => {
      document.querySelector('iframe.ws-cm-frame').contentWindow.postMessage({ wsShell: 'appearance', cmTheme: 'not-a-real-preset' }, location.origin);
    });
    await brain.waitForFunction(() => document.documentElement.getAttribute('data-cm-theme') === 'default');
    assert.equal(await brain.evaluate(() => window.__brainNavMarker), 'alive-no-reload');

    // 7. Isolation lock under all font areas + presets on BOTH iframe.doc-frame and iframe.ws-cm-doc.
    const writer = await context.newPage();
    await writer.goto(base + '/appearance-writer');
    const allFonts = { ui: 'serif', chat: 'cursive', code: 'fantasy', term: 'monospace', messenger: 'Georgia' };
    await writer.evaluate(({ k, v }) => localStorage.setItem(k, JSON.stringify(v)), { k: FONT_KEY, v: allFonts });
    await page.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('forest'));
    await legacyPage.evaluate(() => window.WsCompanionMessenger.syncMessengerTheme('forest'));
    await brain.waitForFunction(() => getComputedStyle(document.querySelector('.bub')).fontFamily === 'Georgia');

    assert.deepEqual(await readDocIsolation(sessionDoc), docBaseline, 'iframe.doc-frame fully isolated from all presets and font areas');
    assert.deepEqual(await readDocIsolation(popupDoc), popupDocBaseline, 'iframe.ws-cm-doc fully isolated from all presets and font areas');

    // 8. Optional mockup reference captures when WS_CAPTURE_DIR is set.
    if (captureDir) {
      const mockupHtml = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html');
      if (fs.existsSync(mockupHtml)) {
        const mockPage = await context.newPage();
        await mockPage.goto(pathToFileURL(mockupHtml).href);
        await mockPage.addStyleTag({ content: '*, *::before, *::after { transition: none !important; animation: none !important; }' });
        await mockPage.locator('#live-cm-popup').waitFor();
        for (const scheme of ['dark', 'light']) {
          await mockPage.evaluate(s => {
            document.documentElement.setAttribute('data-theme', s);
          }, scheme);
          for (const preset of PRESETS) {
            await mockPage.evaluate(p => {
              document.documentElement.setAttribute('data-cm-theme', p);
              const el = document.querySelector('#live-cm-popup');
              if (el) el.setAttribute('data-cm-theme', p);
            }, preset);
            await mockPage.locator('#live-cm-popup').scrollIntoViewIfNeeded();
            await mockPage.locator('#live-cm-popup').screenshot({ path: path.join(captureDir, `mockup-${preset}-${scheme}.png`) });
          }
        }
        await mockPage.close();
      }
    }

    assert.deepEqual(errors, [], 'no uncaught page errors');
    console.log('messenger themes: first-paint, 6x2 presets on popup+Brain, live postMessage without reload, default==unset, and doc/host isolation: PASS');
    await context.close();
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
