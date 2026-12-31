'use strict';
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2];

async function landed(page, id) {
  await page.waitForFunction(id => {
    const node = document.getElementById(id);
    return location.hash === '#' + id && node && Math.abs(node.getBoundingClientRect().bottom - innerHeight) <= 1;
  }, id);
}

async function standalone(page) {
  await page.addInitScript(() => {
    window.writes = [];
    window.positions = [];
    window.addEventListener('scroll', () => positions.push(scrollY));
    const scroll = Element.prototype.scrollTo;
    Element.prototype.scrollTo = function (options) {
      if (this === document.scrollingElement) writes.push(options.top);
      return scroll.apply(this, arguments);
    };
  });
  await page.goto(base + '/#topic-74');
  await landed(page, 'topic-74');
  const css = await page.evaluate(() => {
    const topic = document.getElementById('topic-74'), root = getComputedStyle(document.documentElement);
    return [root.scrollPaddingTop, getComputedStyle(topic).scrollMarginBottom, root.overflowAnchor,
      topic.getBoundingClientRect().top < 0, topic.querySelector('.wb-pg-bar').offsetHeight];
  });
  assert.deepEqual(css, ['57px', '83px', 'none', true, 36]);
  await page.evaluate(() => { location.hash = '#topic-73'; });
  await landed(page, 'topic-73');
  assert.ok(await page.evaluate(() => document.getElementById('topic-73').getBoundingClientRect().top >= 57));

  await page.evaluate(() => { window.dispatchEvent(new WheelEvent('wheel')); window.scrollTo(0, 120); });
  await page.addScriptTag({ url: base + '/form.js' });
  await page.evaluate(() => window.wsLayoutScheduler.flush());
  assert.equal(await page.evaluate(() => scrollY), 120, 'running the form again leaves the reader in place');
  await page.locator('a[href="#topic-73"]').click();
  await landed(page, 'topic-73');
  assert.equal(await page.evaluate(() => document.activeElement.getAttribute('href')), '#topic-73');
  assert.ok(await page.evaluate(() => {
    const before = scrollY;
    document.querySelector('#topic-74 .topic-state').focus({ preventScroll: true });
    return document.activeElement.closest('.topic')?.id === 'topic-74' && scrollY === before;
  }), 'moving focus independently leaves the landing intact');
  await page.locator('a[href="#item-1"]').click();
  await page.waitForFunction(() => document.getElementById('item-1').classList.contains('flash'));
  assert.equal(await page.evaluate(() => location.hash), '#topic-73', 'the exact item keeps its local handler');

  // Reload from a position unrelated to the target, after the prior jump
  // has yielded to input. The browser must not restore it over the landing.
  await page.evaluate(() => { window.dispatchEvent(new WheelEvent('wheel')); window.scrollTo(0, 411); });
  await page.waitForFunction(() => positions.at(-1) === 411);
  await page.reload();
  await landed(page, 'topic-73');
  await page.waitForFunction(() => !wbHistory.keeping(document.scrollingElement));
  const reloaded = await page.evaluate(() => ({ positions, writes, y: scrollY, bottom: document.getElementById('topic-73').getBoundingClientRect().bottom }));
  assert.equal(reloaded.writes.length, 1, JSON.stringify(reloaded));
  assert.ok(!reloaded.positions.includes(411), JSON.stringify(reloaded));
  assert.ok(Math.abs(reloaded.bottom - page.viewportSize().height) <= 1, JSON.stringify(reloaded));

  await page.evaluate(() => { history.replaceState(history.state, '', location.pathname); });
  await page.evaluate(() => window.scrollTo(0, 377));
  await page.waitForFunction(() => positions.at(-1) === 377);
  await page.reload();
  await page.waitForFunction(() => scrollY === 377);
  assert.deepEqual(await page.evaluate(() => [history.scrollRestoration, writes]), ['auto', []]);
}

async function surfaces(page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + '/?surfaces');
  await page.evaluate(() => {
    window.topic = document.getElementById('topic-74');
    window.pane = topic;
    window.selections = [];
    window.activations = 0;
    window.WsBoardAnchor = { owner: () => topic, select: (_, options) => selections.push(options) };
    window.WsCards = { activate: () => activations++, unfoldTopic: () => { throw Error('unexpected unfold'); } };
    window.land = () => wbHistory.navigate(topic, { alignBottom: true, behavior: 'instant', keep: true });
    topic.setAttribute('data-max', '');
    window.wsWritePhase(land);
  });
  const atEnd = () => page.waitForFunction(() => pane.scrollTop > 0 && pane.scrollTop === pane.scrollHeight - pane.clientHeight);
  await atEnd();
  assert.deepEqual(await page.evaluate(() => [scrollY, topic.getBoundingClientRect().bottom, selections]), [0, 836, []]);
  await page.evaluate(() => {
    topic.removeAttribute('data-max');
    const stage = document.createElement('div');
    stage.className = 'overview-preview-stage';
    document.body.prepend(stage);
    stage.append(topic);
    topic.setAttribute('data-overview-live', '');
    topic.scrollTop = 0;
    land();
  });
  await atEnd();
  assert.deepEqual(await page.evaluate(() => [scrollY, activations, selections]), [0, 0, []]);
  await page.evaluate(() => { topic.querySelector('.topic-stream').style.paddingTop = '210px'; });
  await atEnd();
  await page.evaluate(() => {
    topic.dispatchEvent(new WheelEvent('wheel'));
    topic.scrollTop = 30;
    topic.querySelector('.topic-stream').style.paddingTop = '320px';
  });
  assert.deepEqual(await page.evaluate(() => [topic.scrollTop, !!wbHistory.keeping(topic)]), [30, false]);
  await page.evaluate(() => {
    land();
    document.getElementById('bcol').append(topic);
    land(); // The Overview lease can outlive the preview stage.
  });
  await page.waitForFunction(() => !wbHistory.keeping(topic));
  assert.equal(await page.evaluate(() => !!topic.wbViewOwner), false, 'the preview released its input owner');
  assert.deepEqual(await page.evaluate(() => selections), [{ smooth: false, keep: true, alignBottom: true }]);
  await page.evaluate(() => {
    topic.removeAttribute('data-overview-live');
    window.pane = document.createElement('div');
    pane.className = 'gal-pbody';
    pane.append(...Array.from(topic.children).filter(n => !n.matches('.tophead')));
    topic.append(pane);
    land();
  });
  await atEnd();
  assert.deepEqual(await page.evaluate(() => [scrollY, selections.length, activations]), [0, 1, 2]);
  await page.evaluate(() => {
    window.wsWritePhase(() => wbHistory.jump(document.getElementById('topic-73'), {
      alignBottom: true, scroller: document.scrollingElement, behavior: 'instant', bandBottom: () => {
        assertRead();
        return innerHeight - 63;
      }
    }));
    function assertRead() {
      if (wsLayoutScheduler.phase() !== 'read') throw Error('document band read outside scheduler read');
    }
  });
  await page.waitForFunction(() => Math.abs(document.getElementById('topic-73').getBoundingClientRect().bottom - innerHeight + 63) <= 1);
  assert.ok(await page.evaluate(() => {
    let generation = 1;
    window.WsBoardViewport = { generation: () => generation };
    const before = scrollY;
    wbHistory.jump(topic, { scroller: document.scrollingElement, alignBottom: true, behavior: 'instant' });
    generation++;
    wsLayoutScheduler.flush();
    return scrollY === before && !wbHistory.keeping(document.scrollingElement);
  }), 'a board generation change cancels the queued document landing');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 960, height: 740 } });
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await standalone(page);
    await surfaces(page);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
