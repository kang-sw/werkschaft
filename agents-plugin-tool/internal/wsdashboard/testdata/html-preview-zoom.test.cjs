'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const {
  makeDomEnv,
  zoomButtons,
  makeTopicPanel,
  previewSrc,
  framesSrc,
  boardSrc,
  boardCss
} = require('./html-preview-zoom-dom.cjs');

test('whiteboard mockup panel zoom controls, summary placement, propagation guard, bounds, and markdown exclusion', () => {
  const dom = makeDomEnv();
  const { win, FakeEvent } = dom;
  const liveMock = makeTopicPanel(dom, {
    topicName: 't-alpha',
    entryID: 'e1',
    panelKey: 'p-live',
    docKey: 'doc-live-1',
    isMockup: true,
    open: true,
    historical: false
  });
  const histMock = makeTopicPanel(dom, {
    topicName: 't-alpha',
    entryID: 'e2',
    panelKey: 'p-hist',
    docKey: 'doc-hist-2',
    isMockup: true,
    open: true,
    historical: true
  });
  const mdPanel = makeTopicPanel(dom, {
    topicName: 't-alpha',
    entryID: 'e3',
    panelKey: 'p-md',
    docKey: 'doc-md-3',
    isMockup: false,
    open: true,
    historical: false
  });

  win.WsCards.decorate();

  // Live mockup panel gets .d-zoom-grp inserted immediately before .d-max and .ppin after title.
  const grp = liveMock.sum.querySelector('.d-zoom-grp');
  assert.ok(grp, 'live mockup summary receives .d-zoom-grp');
  assert.equal(liveMock.det.getAttribute('data-zoom-ctrl'), '');
  assert.equal(liveMock.det.getAttribute('data-zoom-pin'), '');
  assert.equal(grp.nextSibling, liveMock.maxBtn, '.d-zoom-grp sits right before .d-max');

  // Historical mockup panel ALSO gets .d-zoom-grp (with data-zoom-ctrl, without data-zoom-pin since historical panels have no .ppin).
  const histGrp = histMock.sum.querySelector('.d-zoom-grp');
  assert.ok(histGrp, 'historical mockup summary still receives .d-zoom-grp');
  assert.equal(histMock.det.getAttribute('data-zoom-ctrl'), '');
  assert.equal(histMock.det.hasAttribute('data-zoom-pin'), false);

  // Markdown srcdoc panel NEVER gets zoom controls or data-zoom.
  assert.equal(mdPanel.sum.querySelector('.d-zoom-grp'), null, 'srcdoc panel must not get .d-zoom-grp');
  assert.equal(mdPanel.wrap.hasAttribute('data-zoom'), false);
  assert.equal(mdPanel.wrap.style.getPropertyValue('--wb-zoom'), '');

  // Stepping zoom up, down, to bounds, and resetting.
  const [btnOut, btnPct, btnIn] = zoomButtons(grp);
  assert.equal(btnPct.textContent, '100%');
  assert.equal(btnOut.disabled, false);
  assert.equal(btnIn.disabled, false);

  const clickEv = new FakeEvent('click');
  btnIn.dispatchEvent(clickEv);
  assert.equal(clickEv.defaultPrevented, true, 'zoom button click prevents summary toggle');
  assert.equal(clickEv._stopped, true, 'zoom button click stops propagation');
  assert.equal(btnPct.textContent, '125%');
  assert.equal(liveMock.wrap.getAttribute('data-zoom'), '125');
  assert.equal(liveMock.wrap.style.getPropertyValue('--wb-zoom'), '1.25');

  // Step up to 200% upper bound -> + button disabled.
  btnIn.dispatchEvent(new FakeEvent('click'));
  btnIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(btnPct.textContent, '200%');
  assert.equal(liveMock.wrap.getAttribute('data-zoom'), '200');
  assert.equal(liveMock.wrap.style.getPropertyValue('--wb-zoom'), '2');
  assert.equal(btnIn.disabled, true);
  assert.equal(btnOut.disabled, false);

  // Clicking readout resets cleanly to 100% and removes data-zoom / --wb-zoom.
  btnPct.dispatchEvent(new FakeEvent('click'));
  assert.equal(btnPct.textContent, '100%');
  assert.equal(liveMock.wrap.hasAttribute('data-zoom'), false);
  assert.equal(liveMock.wrap.style.getPropertyValue('--wb-zoom'), '');

  // Step down to 25% lower bound -> - button disabled.
  for (let i = 0; i < 10; i++) btnOut.dispatchEvent(new FakeEvent('click'));
  assert.equal(btnPct.textContent, '25%');
  assert.equal(liveMock.wrap.getAttribute('data-zoom'), '25');
  assert.equal(liveMock.wrap.style.getPropertyValue('--wb-zoom'), '0.25');
  assert.equal(btnOut.disabled, true);
  assert.equal(btnIn.disabled, false);

  // Maximized mockup panel retains zoom controls and toggles data-has-sheet-width cleanly.
  liveMock.maxBtn.dispatchEvent(new FakeEvent('click'));
  assert.equal(liveMock.det.hasAttribute('data-max'), true);
  assert.equal(liveMock.wrap.getAttribute('data-zoom'), '25');
  assert.ok(liveMock.sum.querySelector('.d-zoom-grp'));
  dom.doc.dispatchEvent(new FakeEvent('keydown', { key: 'Escape' }));
  assert.equal(liveMock.det.hasAttribute('data-max'), false);
  assert.equal(liveMock.det.hasAttribute('data-has-sheet-width'), false);
});

test('WsPanelCard gallery card mirrors zoom with live panel and omits controls for non-mockup cards', () => {
  const dom = makeDomEnv();
  const { win, FakeEvent } = dom;
  const mock = makeTopicPanel(dom, {
    topicName: 't-sync',
    entryID: 'e10',
    panelKey: 'p-sync',
    docKey: 'shared-mock-key',
    isMockup: true,
    open: true
  });
  const md = makeTopicPanel(dom, {
    topicName: 't-sync',
    entryID: 'e11',
    panelKey: 'p-md',
    docKey: 'shared-md-key',
    isMockup: false,
    open: true
  });
  win.WsCards.decorate();

  const mockCard = win.WsPanelCard.toggle('p-sync', 't-sync', mock.art);
  const mdCard = win.WsPanelCard.toggle('p-md', 't-sync', md.art);
  assert.ok(mockCard && mdCard);

  // Check WsPanelCard header actions (.bc-acts).
  const mockActs = mockCard.el.querySelector('.bc-acts');
  const mockCardGrp = mockActs.querySelector('.d-zoom-grp');
  assert.ok(mockCardGrp, 'WsPanelCard for mockup gets .d-zoom-grp in .bc-acts');
  assert.equal(mdCard.el.querySelector('.bc-acts .d-zoom-grp'), null, 'WsPanelCard for markdown srcdoc omits .d-zoom-grp');

  const cardWrap = mockCard.body.querySelector('.mockup-wrap');
  const cardIframe = mockCard.body.querySelector('iframe.mockup-frame');
  assert.ok(cardWrap && cardIframe);
  const srcBefore = mock.iframe.src;
  const cardSrcBefore = cardIframe.src;

  // Adjust zoom on panel card -> live panel mirrors immediately without reloading iframe src.
  const [, cardPct, cardIn] = zoomButtons(mockCardGrp);
  cardIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(cardPct.textContent, '125%');
  assert.equal(cardWrap.getAttribute('data-zoom'), '125');
  assert.equal(mock.sum.querySelector('.d-zoom-pct').textContent, '125%');
  assert.equal(mock.wrap.getAttribute('data-zoom'), '125');
  assert.equal(mock.wrap.style.getPropertyValue('--wb-zoom'), '1.25');
  assert.equal(mock.iframe.src, srcBefore, 'live mockup src unchanged on zoom');
  assert.equal(cardIframe.src, cardSrcBefore, 'card mockup src unchanged on zoom');

  // Re-syncing a freshly morphed / kept frame element via syncMockupElement preserves scale without reload.
  const keptWrap = dom.doc.createElement('div');
  keptWrap.className = 'mockup-wrap';
  const keptFrame = dom.doc.createElement('iframe');
  keptFrame.className = 'doc-frame mockup-frame';
  keptFrame.setAttribute('data-doc-key', 'shared-mock-key');
  keptWrap.appendChild(keptFrame);
  win.WsCards.syncMockupElement(keptFrame);
  assert.equal(keptWrap.getAttribute('data-zoom'), '125');
  assert.equal(keptWrap.style.getPropertyValue('--wb-zoom'), '1.25');
});

test('preview.js HTML capability card and createPane wrap stage, expose .d-zoom-grp, and carry zoom across Keep', async () => {
  const dom = makeDomEnv();
  const { win, FakeEvent, doc } = dom;
  win.WsPreview.setup({});

  const paneEl = doc.createElement('section');
  paneEl.className = 'file-preview-pane';
  dom.body.appendChild(paneEl);
  let closedCount = 0;
  const pane = win.WsPreview.createPane(paneEl, () => { closedCount++; });

  const frameAnswer = { kind: 'frame', frame: '/s/s1/fs/cap/abc/demo.html', mime: 'text/html' };
  pane.open('demo.html', { answer: frameAnswer });
  await new Promise(r => setTimeout(r, 0));

  const paneCap = paneEl.querySelector('.pv-cap');
  const paneStage = paneEl.querySelector('.pv-sand-stage');
  const paneFrame = paneStage && paneStage.querySelector('iframe');
  assert.ok(paneCap && paneCap.querySelector('.pv-cap-txt'), '.pv-cap contains .pv-cap-txt');
  assert.ok(paneStage && paneFrame, 'iframe wrapped inside .pv-sand-stage');
  assert.equal(paneFrame.getAttribute('sandbox'), 'allow-scripts');

  const paneGrp = paneCap.querySelector('.d-zoom-grp');
  assert.ok(paneGrp, 'pane HTML preview gets .d-zoom-grp');
  const [, panePct, paneIn] = zoomButtons(paneGrp);
  paneIn.dispatchEvent(new FakeEvent('click'));
  paneIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(panePct.textContent, '150%');
  assert.equal(paneStage.getAttribute('data-zoom'), '150');
  assert.equal(paneStage.style.getPropertyValue('--wb-zoom'), '1.5');

  // Seed cached answer for Keep transfer so WsPreview.open opens card with same zoom.
  win.fetch = () => Promise.resolve({ ok: true, json: () => Promise.resolve(frameAnswer) });
  const keepBtn = paneEl.querySelector('.file-preview-head .btn');
  keepBtn.dispatchEvent(new FakeEvent('click'));
  assert.equal(closedCount, 1);
  await new Promise(r => setTimeout(r, 0));

  const cards = win.WsCards.list('preview');
  assert.equal(cards.length, 1);
  const card = cards[0];
  const cardStage = card.body.querySelector('.pv-sand-stage');
  const cardPct = card.body.querySelector('.pv-cap .d-zoom-pct');
  assert.ok(cardStage && cardPct);
  assert.equal(cardPct.textContent, '150%', 'pane zoom transfers to kept preview card');
  assert.equal(cardStage.getAttribute('data-zoom'), '150');
  assert.equal(cardStage.style.getPropertyValue('--wb-zoom'), '1.5');

  // Text/markdown preview does NOT get zoom controls or .pv-sand-stage.
  win.WsPreview.open('notes.md', { keep: true, answer: { kind: 'markdown', html: '<p>hi</p>' } });
  await new Promise(r => setTimeout(r, 0));
  const mdCard = win.WsCards.list('preview')[1];
  assert.equal(mdCard.body.querySelector('.d-zoom-grp'), null);
  assert.equal(mdCard.body.querySelector('.pv-sand-stage'), null);
});

test('Ctrl/Cmd + wheel zoom on host chrome & containers steps zoom cleanly and ignores non-modifier wheel', async () => {
  const dom = makeDomEnv();
  const { win, FakeEvent, doc } = dom;
  win.WsPreview.setup({});

  // Mockup panel: closed ignores Ctrl+wheel, open steps with Ctrl and Cmd (metaKey), ignores plain wheel & md panel.
  const openMock = makeTopicPanel(dom, {
    topicName: 't-wheel',
    entryID: 'ew1',
    panelKey: 'pw1',
    docKey: 'wheel-mock-key',
    isMockup: true,
    open: true
  });
  const closedMock = makeTopicPanel(dom, {
    topicName: 't-wheel',
    entryID: 'ew2',
    panelKey: 'pw2',
    docKey: 'wheel-closed-key',
    isMockup: true,
    open: false
  });
  const md = makeTopicPanel(dom, {
    topicName: 't-wheel',
    entryID: 'ew3',
    panelKey: 'pw3',
    docKey: 'wheel-md-key',
    isMockup: false,
    open: true
  });
  win.WsCards.decorate();

  const noMod = new FakeEvent('wheel', { ctrlKey: false, metaKey: false, deltaY: -120 });
  openMock.wrap.dispatchEvent(noMod);
  assert.equal(noMod.defaultPrevented, false);
  assert.equal(openMock.wrap.hasAttribute('data-zoom'), false);

  // 10 fractional deltaY=-2, deltaMode=0 events scale continuously to ~117% (not 200%).
  for (let i = 0; i < 10; i++) {
    const fracIn = new FakeEvent('wheel', { ctrlKey: true, deltaY: -2, deltaMode: 0 });
    openMock.sum.dispatchEvent(fracIn);
    assert.equal(fracIn.defaultPrevented, true);
  }
  assert.equal(openMock.sum.querySelector('.d-zoom-pct').textContent, '117%');
  assert.equal(openMock.wrap.getAttribute('data-zoom'), '117');
  assert.equal(openMock.wrap.style.getPropertyValue('--wb-zoom'), '1.17');

  // Toolbar +/- from intermediate continuous zoom steps cleanly along ladder; 100% button resets.
  const [mockOut, mockPct, mockIn] = zoomButtons(openMock.sum.querySelector('.d-zoom-grp'));
  mockIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(mockPct.textContent, '125%');
  mockOut.dispatchEvent(new FakeEvent('click'));
  assert.equal(mockPct.textContent, '100%');
  assert.equal(openMock.wrap.hasAttribute('data-zoom'), false);

  // Discrete mouse-wheel notches step ONE ZOOM_STEPS notch (line/page deltaMode, or >=48px in
  // pixel mode), matching the toolbar +/- ladder instead of the old continuous exponential that
  // jumped a single Windows notch (deltaY=-120) from 82% straight to 200%.
  const lineOut = new FakeEvent('wheel', { metaKey: true, deltaY: 2, deltaMode: 1 }); // one notch DOWN: 100% -> 90%
  openMock.wrap.dispatchEvent(lineOut);
  assert.equal(lineOut.defaultPrevented, true);
  assert.equal(openMock.wrap.getAttribute('data-zoom'), '90');
  assert.equal(openMock.wrap.style.getPropertyValue('--wb-zoom'), '0.9');

  const pageIn = new FakeEvent('wheel', { ctrlKey: true, deltaY: -1, deltaMode: 2 }); // one notch UP: 90% -> 100%
  openMock.wrap.dispatchEvent(pageIn);
  assert.equal(openMock.wrap.hasAttribute('data-zoom'), false);

  const pageOut = new FakeEvent('wheel', { ctrlKey: true, deltaY: 1, deltaMode: 2 }); // one notch DOWN: 100% -> 90%
  openMock.wrap.dispatchEvent(pageOut);
  assert.equal(openMock.wrap.getAttribute('data-zoom'), '90');
  assert.equal(openMock.wrap.style.getPropertyValue('--wb-zoom'), '0.9');

  // Continuous trackpad pinch (|deltaY| < 48, deltaMode=0) still accumulates fractionally and can
  // escape the 25% floor: drive to 25% via toolbar, then two small pinches nudge to 26%, then reset.
  for (let i = 0; i < 5; i++) mockOut.dispatchEvent(new FakeEvent('click')); // 90% -> 25%
  assert.equal(openMock.wrap.getAttribute('data-zoom'), '25');
  openMock.wrap.dispatchEvent(new FakeEvent('wheel', { ctrlKey: true, deltaY: -2, deltaMode: 0 }));
  openMock.wrap.dispatchEvent(new FakeEvent('wheel', { ctrlKey: true, deltaY: -2, deltaMode: 0 }));
  assert.equal(openMock.wrap.getAttribute('data-zoom'), '26');
  mockPct.dispatchEvent(new FakeEvent('click'));
  assert.equal(openMock.wrap.hasAttribute('data-zoom'), false);

  const zeroDelta = new FakeEvent('wheel', { ctrlKey: true, deltaY: 0 });
  openMock.wrap.dispatchEvent(zeroDelta);
  assert.equal(zeroDelta.defaultPrevented, true);
  assert.equal(openMock.wrap.hasAttribute('data-zoom'), false);

  // Closed mockup panel does not zoom on Ctrl+wheel.
  const closedWheel = new FakeEvent('wheel', { ctrlKey: true, deltaY: -100 });
  closedMock.sum.dispatchEvent(closedWheel);
  assert.equal(closedWheel.defaultPrevented, false);
  assert.equal(closedMock.wrap.hasAttribute('data-zoom'), false);

  // Markdown srcdoc panel does not zoom on Ctrl+wheel.
  const mdWheel = new FakeEvent('wheel', { ctrlKey: true, deltaY: -100 });
  md.wrap.dispatchEvent(mdWheel);
  assert.equal(mdWheel.defaultPrevented, false);

  // Preview card host chrome (.bc-hd) and .pv-sand handle Ctrl/Cmd + wheel without double-zooming when bubbling.
  win.WsPreview.open('app.html', { keep: true, answer: { kind: 'frame', frame: '/s/s1/fs/cap/x/app.html' } });
  await new Promise(r => setTimeout(r, 0));
  const card = win.WsCards.list('preview')[0];
  const sand = card.body.querySelector('.pv-sand');
  const stage = card.body.querySelector('.pv-sand-stage');
  const hd = card.el.querySelector('.bc-hd');

  const sandWheel = new FakeEvent('wheel', { ctrlKey: true, deltaY: -20, deltaMode: 0 });
  sandWheel.preventDefault = () => {}; // Intentionally keep defaultPrevented=false to verify _wsZoomHandled dedup.
  sand.dispatchEvent(sandWheel);
  assert.equal(stage.getAttribute('data-zoom'), '117', 'bubbling from .pv-sand to card.el must zoom once (~117%), not twice (138%)');

  // 10 fractional -2 mode=0 events on preview host chrome scale continuously (~117% from 100%) and not 200%.
  const [pvOut, pvPct, pvIn] = zoomButtons(card.body.querySelector('.pv-cap .d-zoom-grp'));
  pvPct.dispatchEvent(new FakeEvent('click'));
  assert.equal(stage.hasAttribute('data-zoom'), false);
  for (let i = 0; i < 10; i++) {
    const hdFrac = new FakeEvent('wheel', { metaKey: true, deltaY: -2, deltaMode: 0 });
    hd.dispatchEvent(hdFrac);
    assert.equal(hdFrac.defaultPrevented, true);
  }
  assert.equal(pvPct.textContent, '117%');
  assert.equal(stage.getAttribute('data-zoom'), '117');
  assert.equal(stage.style.getPropertyValue('--wb-zoom'), '1.17');

  // Regression: a discrete mouse-wheel notch on the preview card host chrome (|deltaY| >= 48)
  // steps ONE ladder notch (117% -> 125%), not the old continuous jump toward 200%; the opposite
  // notch steps back down (125% -> 100%).
  const notchIn = new FakeEvent('wheel', { ctrlKey: true, deltaY: -120, deltaMode: 0 });
  hd.dispatchEvent(notchIn);
  assert.equal(notchIn.defaultPrevented, true);
  assert.equal(stage.getAttribute('data-zoom'), '125', 'mouse notch from 117% steps to 125%, not 200%');
  const notchOut = new FakeEvent('wheel', { ctrlKey: true, deltaY: 120, deltaMode: 0 });
  hd.dispatchEvent(notchOut);
  assert.equal(stage.hasAttribute('data-zoom'), false, 'mouse notch down from 125% resets to 100%');

  // Preview toolbar +/- ladder and reset still work unchanged around continuous zoom.
  pvIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(pvPct.textContent, '125%');
  pvOut.dispatchEvent(new FakeEvent('click'));
  assert.equal(pvPct.textContent, '100%');
  assert.equal(stage.hasAttribute('data-zoom'), false);

  // Non-frame preview card does not preventDefault Ctrl+wheel.
  win.WsPreview.open('plain.txt', { keep: true, answer: { kind: 'text', text: 'hello' } });
  await new Promise(r => setTimeout(r, 0));
  const txtCard = win.WsCards.list('preview')[1];
  const txtWheel = new FakeEvent('wheel', { ctrlKey: true, deltaY: -120 });
  txtCard.body.dispatchEvent(txtWheel);
  assert.equal(txtWheel.defaultPrevented, false);
});

test('window message listener handles continuous deltaY, omitted-delta ladder fallback, and 0 reset for matching e.source', async () => {
  const dom = makeDomEnv();
  const { win } = dom;
  win.WsPreview.setup({});

  const mock = makeTopicPanel(dom, {
    topicName: 't-msg',
    entryID: 'em1',
    panelKey: 'pm1',
    docKey: 'msg-mock-key',
    isMockup: true,
    open: true
  });
  const md = makeTopicPanel(dom, {
    topicName: 't-msg',
    entryID: 'em2',
    panelKey: 'pm2',
    docKey: 'msg-md-key',
    isMockup: false,
    open: true
  });
  win.WsCards.decorate();

  win.WsPreview.open('embed.html', { keep: true, answer: { kind: 'frame', frame: '/s/s1/fs/cap/y/embed.html' } });
  await new Promise(r => setTimeout(r, 0));
  const pvCard = win.WsCards.list('preview')[0];
  const pvStage = pvCard.body.querySelector('.pv-sand-stage');
  const pvIframe = pvStage.querySelector('iframe');

  // Foreign / null / markdown sources and bogus payloads are ignored.
  const foreignWin = { id: Symbol('foreign') };
  win.dispatchMessage({ wsPreviewZoom: 1 }, null);
  win.dispatchMessage({ wsPreviewZoom: 1 }, foreignWin);
  win.dispatchMessage({ wsPreviewZoom: 1 }, md.iframe.contentWindow);
  win.dispatchMessage({ wsPreviewZoom: 99 }, mock.iframe.contentWindow);
  win.dispatchMessage('wsPreviewZoom', pvIframe.contentWindow);
  assert.equal(mock.wrap.hasAttribute('data-zoom'), false);
  assert.equal(pvStage.hasAttribute('data-zoom'), false);

  // Matching mockup iframe source: 10 fractional deltaY=-2, deltaMode=0 messages scale to ~117% (not 200%).
  for (let i = 0; i < 10; i++) {
    win.dispatchMessage({ wsPreviewZoom: 1, deltaY: -2, deltaMode: 0 }, mock.iframe.contentWindow);
  }
  assert.equal(mock.wrap.getAttribute('data-zoom'), '117');
  assert.equal(mock.wrap.style.getPropertyValue('--wb-zoom'), '1.17');
  assert.equal(pvStage.hasAttribute('data-zoom'), false);

  // Explicit numeric deltaY=0 is a no-op, while {wsPreviewZoom: 0} (Ctrl/Cmd+0) resets to 100%.
  win.dispatchMessage({ wsPreviewZoom: 1, deltaY: 0, deltaMode: 0 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.getAttribute('data-zoom'), '117');
  win.dispatchMessage({ wsPreviewZoom: 0 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.hasAttribute('data-zoom'), false);

  // Omitted deltaY falls back to discrete ladder on mockup iframe.
  win.dispatchMessage({ wsPreviewZoom: 1 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.getAttribute('data-zoom'), '125');
  win.dispatchMessage({ wsPreviewZoom: 0 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.hasAttribute('data-zoom'), false);

  // Discrete mouse-wheel notch through the iframe bridge (|deltaY| >= 48) steps ONE ladder notch
  // on the mockup, not the old continuous jump; line mode (deltaMode=1) also steps one notch.
  win.dispatchMessage({ wsPreviewZoom: 1, deltaY: -120, deltaMode: 0 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.getAttribute('data-zoom'), '125');
  win.dispatchMessage({ wsPreviewZoom: 1, deltaY: -3, deltaMode: 1 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.getAttribute('data-zoom'), '150');
  win.dispatchMessage({ wsPreviewZoom: 0 }, mock.iframe.contentWindow);
  assert.equal(mock.wrap.hasAttribute('data-zoom'), false);

  // Matching preview card iframe: 10 fractional deltaY=-2, deltaMode=0 messages scale to ~117%, Ctrl/Cmd+0 resets to 100%.
  for (let i = 0; i < 10; i++) {
    win.dispatchMessage({ wsPreviewZoom: 1, deltaY: -2, deltaMode: 0 }, pvIframe.contentWindow);
  }
  assert.equal(pvStage.getAttribute('data-zoom'), '117');
  assert.equal(pvStage.style.getPropertyValue('--wb-zoom'), '1.17');
  win.dispatchMessage({ wsPreviewZoom: 0 }, pvIframe.contentWindow);
  assert.equal(pvStage.hasAttribute('data-zoom'), false);

  // Omitted deltaY on preview iframe falls back to ladder (-1, +1, +1 -> 90 -> 100 -> 125), then 0 reset.
  win.dispatchMessage({ wsPreviewZoom: -1 }, pvIframe.contentWindow);
  assert.equal(pvStage.getAttribute('data-zoom'), '90');
  win.dispatchMessage({ wsPreviewZoom: 1 }, pvIframe.contentWindow);
  win.dispatchMessage({ wsPreviewZoom: 1 }, pvIframe.contentWindow);
  assert.equal(pvStage.getAttribute('data-zoom'), '125');
  win.dispatchMessage({ wsPreviewZoom: 0 }, pvIframe.contentWindow);
  assert.equal(pvStage.hasAttribute('data-zoom'), false);

  // Discrete notch through the preview iframe bridge steps one ladder notch on the preview stage.
  win.dispatchMessage({ wsPreviewZoom: 1, deltaY: -120, deltaMode: 0 }, pvIframe.contentWindow);
  assert.equal(pvStage.getAttribute('data-zoom'), '125');
  win.dispatchMessage({ wsPreviewZoom: 0 }, pvIframe.contentWindow);
  assert.equal(pvStage.hasAttribute('data-zoom'), false);
});

test('continuous normZoom clamps without snapping to ladder and transfers fractional zoom across Keep', async () => {
  const dom = makeDomEnv();
  const { win, FakeEvent, doc } = dom;
  win.WsPreview.setup({});

  assert.equal(win.WsCards.normZoom(1.1735), 1.17);
  assert.equal(win.WsCards.normZoom(0.1), 0.25);
  assert.equal(win.WsCards.normZoom(5), 2);
  assert.equal(win.WsCards.stepZoom(1, 1), 1.25);
  assert.equal(win.WsCards.stepZoom(1, -1), 0.9);
  assert.equal(win.WsCards.stepZoom(1.6, 1), 2);
  assert.equal(win.WsCards.stepZoom(1.6, -1), 1.5);

  // WsCards.wheelZoom splits discrete mouse-wheel notches from continuous trackpad pinch: pixel
  // notches (|deltaY| >= 48), line mode (deltaMode=1) and page mode (deltaMode=2) each step one
  // ZOOM_STEPS notch; sub-48px pixel deltas stay continuous (exponential).
  assert.equal(win.WsCards.wheelZoom(0.82, -120, 0), 0.9);   // Windows notch: 82% -> 90%
  assert.equal(win.WsCards.wheelZoom(0.9, -100, 0), 1);      // 90% -> 100%
  assert.equal(win.WsCards.wheelZoom(1, -120, 0), 1.25);     // 100% -> 125%
  assert.equal(win.WsCards.wheelZoom(0.9, 120, 0), 0.75);    // notch down: 90% -> 75%
  assert.equal(win.WsCards.wheelZoom(1, -3, 1), 1.25);       // line mode: one notch up
  assert.equal(win.WsCards.wheelZoom(1, -1, 2), 1.25);       // page mode: one notch up
  assert.ok(Math.abs(win.WsCards.wheelZoom(1, -47, 0) - Math.exp(0.376)) < 1e-3, '47px stays continuous (~146%)');
  assert.equal(win.WsCards.wheelZoom(1, -48, 0), 1.25);      // 48px boundary flips to discrete

  const paneEl = doc.createElement('section');
  paneEl.className = 'file-preview-pane';
  doc.body.appendChild(paneEl);
  const pane = win.WsPreview.createPane(paneEl);
  const frameAnswer = { kind: 'frame', frame: '/s/s1/fs/cap/z/demo.html', mime: 'text/html' };
  pane.open('demo.html', { answer: frameAnswer });
  await new Promise(r => setTimeout(r, 0));

  for (let i = 0; i < 10; i++) {
    paneEl.dispatchEvent(new FakeEvent('wheel', { ctrlKey: true, deltaY: -2, deltaMode: 0 }));
  }
  const paneStage = paneEl.querySelector('.pv-sand-stage');
  assert.equal(paneStage.getAttribute('data-zoom'), '117');

  win.fetch = () => Promise.resolve({ ok: true, json: () => Promise.resolve(frameAnswer) });
  paneEl.querySelector('.file-preview-head .btn').dispatchEvent(new FakeEvent('click'));
  await new Promise(r => setTimeout(r, 0));

  const kept = win.WsCards.list('preview')[0];
  const keptStage = kept.body.querySelector('.pv-sand-stage');
  assert.equal(keptStage.getAttribute('data-zoom'), '117', 'Keep preserves continuous fractional zoom without snapping to 125%');
  assert.equal(keptStage.style.getPropertyValue('--wb-zoom'), '1.17');

  // Full toolbar -/+ ladder stays unchanged [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.25, 1.5, 2].
  const ladderMock = makeTopicPanel(dom, {
    topicName: 't-ladder',
    entryID: 'el1',
    panelKey: 'pl1',
    docKey: 'ladder-mock-key',
    isMockup: true,
    open: true
  });
  win.WsCards.decorate();
  const [lOut, lPct, lIn] = zoomButtons(ladderMock.sum.querySelector('.d-zoom-grp'));
  lPct.dispatchEvent(new FakeEvent('click'));
  const upExpected = ['125%', '150%', '200%'];
  for (const want of upExpected) {
    lIn.dispatchEvent(new FakeEvent('click'));
    assert.equal(lPct.textContent, want);
  }
  const downExpected = ['150%', '125%', '100%', '90%', '75%', '67%', '50%', '33%', '25%'];
  for (const want of downExpected) {
    lOut.dispatchEvent(new FakeEvent('click'));
    assert.equal(lPct.textContent, want);
  }
});

test('preview.js standalone fallback (without WsCards zoom helpers) handles continuous wheel, ladder +/-, and reset', async () => {
  const dom = makeDomEnv();
  const { doc, FakeEvent } = dom;
  // Minimal WsCards mock without normZoom/stepZoom/buildZoomGroup/applyZoomGroup/applyZoomTarget.
  const cardsList = [];
  const standaloneCtx = vm.createContext({
    document: doc,
    window: null,
    Element: dom.El,
    Map,
    Set,
    WeakMap,
    Promise,
    JSON,
    Math,
    Object,
    Array,
    Number,
    String,
    isFinite,
    wsT: (k) => k,
    fetch: () => Promise.reject(new Error('unexpected fetch')),
    addEventListener: dom.win.addEventListener,
    removeEventListener: dom.win.removeEventListener,
    WsCards: {
      register: (name, kind) => { standaloneCtx._kind = kind; },
      icon: (n) => '<svg>' + n + '</svg>',
      list: () => cardsList,
      relayout: () => {},
      open: (kind, data) => {
        const card = {
          data,
          el: doc.createElement('div'),
          body: doc.createElement('div'),
          name: doc.createElement('span'),
          title: () => {},
          actions: () => {},
          paint: () => {},
          bump: () => {},
          fold: () => {},
          show: () => {},
          save: () => {}
        };
        card.el.appendChild(card.name);
        card.el.appendChild(card.body);
        doc.body.appendChild(card.el);
        cardsList.push(card);
        standaloneCtx._kind.open(card);
        return card;
      }
    }
  });
  standaloneCtx.window = standaloneCtx;
  vm.runInContext(previewSrc, standaloneCtx);
  standaloneCtx.WsPreview.setup({});

  const paneEl = doc.createElement('section');
  doc.body.appendChild(paneEl);
  const pane = standaloneCtx.WsPreview.createPane(paneEl);
  pane.open('standalone.html', { answer: { kind: 'frame', frame: '/s/s1/fs/cap/st/standalone.html' } });
  await new Promise(r => setTimeout(r, 0));

  for (let i = 0; i < 10; i++) {
    paneEl.dispatchEvent(new FakeEvent('wheel', { ctrlKey: true, deltaY: -2, deltaMode: 0 }));
  }
  const stage = paneEl.querySelector('.pv-sand-stage');
  const [btnOut, btnPct, btnIn] = zoomButtons(paneEl.querySelector('.pv-cap .d-zoom-grp'));
  assert.equal(btnPct.textContent, '117%');
  assert.equal(stage.getAttribute('data-zoom'), '117');
  btnIn.dispatchEvent(new FakeEvent('click'));
  assert.equal(btnPct.textContent, '125%');
  btnOut.dispatchEvent(new FakeEvent('click'));
  assert.equal(btnPct.textContent, '100%');
  assert.equal(stage.hasAttribute('data-zoom'), false);

  // The standalone fallback (no WsCards.wheelZoom) must apply the SAME discrete-vs-continuous
  // split: a mouse-wheel notch steps one ladder notch, line mode steps one, and the opposite
  // notch steps back down.
  const stNotch = new FakeEvent('wheel', { ctrlKey: true, deltaY: -120, deltaMode: 0 });
  paneEl.dispatchEvent(stNotch);
  assert.equal(stage.getAttribute('data-zoom'), '125', 'standalone notch from 100% steps to 125%');
  const stLine = new FakeEvent('wheel', { ctrlKey: true, deltaY: -3, deltaMode: 1 });
  paneEl.dispatchEvent(stLine);
  assert.equal(stage.getAttribute('data-zoom'), '150', 'standalone line-mode notch from 125% steps to 150%');
  const stDown = new FakeEvent('wheel', { ctrlKey: true, deltaY: 120, deltaMode: 0 });
  paneEl.dispatchEvent(stDown);
  assert.equal(stage.getAttribute('data-zoom'), '125', 'standalone notch down from 150% steps to 125%');
});

test('CSS and frame/morph asset contracts stay intact without new :has() rules', () => {
  assert.ok(boardCss.includes('.d-zoom-grp'), 'dashboard-board.css defines .d-zoom-grp');
  assert.ok(boardCss.includes('.pv-sand-stage'), 'dashboard-board.css defines .pv-sand-stage');
  assert.ok(boardCss.includes('.mockup-wrap[data-zoom] > iframe'), 'CSS scales mockup wrap iframe');
  assert.ok(boardCss.includes('.pv-sand-stage[data-zoom] > iframe'), 'CSS scales preview stage iframe');
  for (const selector of ['.mockup-wrap[data-zoom] > iframe.doc-frame', '.pv-sand-stage[data-zoom] > iframe']) {
    const rule = boardCss.slice(boardCss.indexOf(selector)).split('}')[0];
    assert.ok(rule.includes('zoom: var(--wb-zoom, 1)'), selector + ' uses native zoom');
    assert.equal(rule.includes('transform:'), false, selector + ' avoids compositor scaling');
  }
  assert.equal(/summary:has\([^)]*d-zoom-grp/i.test(boardCss), false, 'no :has(.d-zoom-grp) selector in CSS');
  assert.ok(framesSrc.includes('WsCards.syncMockupElement'), 'mountFrame re-syncs mockup zoom');
  assert.ok(boardSrc.includes('WsCards.syncMockupElement'), 'frameKept re-syncs kept mockup zoom');
});

test('preview.js stays under the 40 KiB asset size guard with LF line endings', () => {
  const raw = fs.readFileSync(path.join(__dirname, '..', 'assets', 'preview.js'));
  assert.ok(raw.length < 40960, 'preview.js must stay under 40960 bytes (got ' + raw.length + ')');
  assert.ok(raw.toString('utf8').indexOf('\r') === -1, 'preview.js must use LF line endings (no CR byte)');
});
