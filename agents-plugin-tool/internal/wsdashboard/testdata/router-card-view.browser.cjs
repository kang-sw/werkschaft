'use strict';

// Rich router card: the server-rendered answer_html mounts its <ws:view> in a
// sandboxed doc-frame through the main frame pipeline. The fixture answer is
// rendered by wsdashboard.RenderRouterAnswer in the Go driver, so this checks
// the real markup, frame assets and classic ws-view bundle end to end.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');

const QUERY = '리치 카드 질문';
const dockFrames = '#erouter-dock iframe';

module.exports = async function routerCardView(browser, { openFixture, editor, cardSelector }) {
  const fixture = JSON.parse(fs.readFileSync(process.env.WS_ROUTER_RICH_FIXTURE, 'utf8'));
  assert.ok(fixture.html.includes('doc-frame') && fixture.html.includes('data-srcdoc='), 'server render emits a doc-frame placeholder');
  assert.doesNotMatch(fixture.html, /allow-same-origin/);
  const f = await openFixture(browser);
  const { page, frame } = f;
  const capture = process.env.WS_ROUTER_CAPTURE_DIR;
  const card = id => frame.locator(cardSelector + '[data-id="' + id + '"]');
  let revision = 0;
  const rich = (id, extra = {}) => ({ id, route: 'explore_new', agent: 'explore-a01', query: QUERY,
    sent_at: Date.UTC(2026, 11, 25, 2, 0), status: 'done', answer: fixture.answer, answer_html: fixture.html, ...extra });
  const snap = (cards, generation = 'rich-g1') => ({ generation, revision: ++revision, cards });
  const frameCount = () => frame.locator(dockFrames).count();
  const settledFrames = async (want, label) => {
    await frame.waitForFunction(n => document.querySelectorAll('#erouter-dock iframe').length === n, want);
    await waitUntil(label, () => page.frames().length === baseline + want);
  };
  const child = async id => {
    const handle = await card(id).locator('.ecard-answer.is-rich iframe.doc-frame').elementHandle();
    const c = await handle.contentFrame();
    await c.waitForFunction(() => !!window.WsView && !!document.querySelector('.wsv-tab'));
    return c;
  };
  const baseline = page.frames().length;
  try {
    await f.publish(snap([rich('rich-1')]));
    await card('rich-1').waitFor();
    assert.equal(await card('rich-1').locator('.ecard-answer.is-rich').count(), 1);
    assert.equal(await card('rich-1').locator('.ecard-answer.is-rich').evaluate(n => getComputedStyle(n).whiteSpace), 'normal');
    await settledFrames(1, 'rich frame attached');
    const iframe = card('rich-1').locator('iframe.doc-frame');
    const sandbox = await iframe.getAttribute('sandbox');
    assert.ok(sandbox.includes('allow-scripts') && !sandbox.includes('allow-same-origin'), sandbox);
    assert.equal(await iframe.evaluate(n => n.contentDocument), null, 'the parent cannot reach the opaque document');
    const view = await child('rich-1');
    assert.equal(await view.evaluate(() => self.origin), 'null');
    // Summary text is prose only; the view DSL lives in the frame.
    const gist = await card('rich-1').locator('.ecard-gist').textContent();
    assert.ok(gist.includes('리치 답변 도입부') && !gist.includes('ws:view') && !gist.includes('v:tab'), gist);
    await frame.waitForFunction(() => parseFloat(document.querySelector('#erouter-dock iframe').style.height) > 0);
    const shortHeight = await iframe.evaluate(n => parseFloat(n.style.height));

    // An interaction inside the frame grows it past the scrollport.
    await view.locator('.wsv-tab', { hasText: 'Details' }).click();
    await frame.waitForFunction(h => {
      const n = document.querySelector('#erouter-dock iframe');
      return parseFloat(n.style.height) > Math.max(h, document.getElementById('erouter-scroll').clientHeight + 200);
    }, shortHeight);
    const scroll = frame.locator('#erouter-scroll');
    assert.equal(await scroll.evaluate(n => n.scrollHeight > n.clientHeight + 200), true, 'tall view overflows the stack');

    // Wheel over the frame chains back to the stack scroller.
    await scroll.evaluate(n => { n.scrollTop = 0; });
    const box = await scroll.boundingBox();
    const point = { x: box.x + box.width / 2, y: box.y + box.height - 24 };
    assert.equal(await frame.evaluate(p => document.elementFromPoint(p.x, p.y)?.tagName, point), 'IFRAME');
    await page.mouse.move(point.x, point.y);
    await page.mouse.wheel(0, 240);
    await frame.waitForFunction(() => document.getElementById('erouter-scroll').scrollTop > 0);

    // The sticky bar stays pinned and on top of the frame while scrolled.
    await scroll.evaluate(n => { n.scrollTop = 220; });
    const pinned = await frame.evaluate(() => {
      const sc = document.getElementById('erouter-scroll').getBoundingClientRect();
      const bar = document.querySelector('#erouter-scroll .ecard[data-id="rich-1"] .ecard-bar').getBoundingClientRect();
      const hit = document.elementFromPoint(bar.left + bar.width / 2, bar.top + bar.height / 2);
      return { offset: Math.round(bar.top - sc.top), onBar: !!hit?.closest('.ecard-bar') };
    });
    assert.ok(Math.abs(pinned.offset) <= 4 && pinned.onBar, JSON.stringify(pinned));
    if (capture) {
      fs.mkdirSync(capture, { recursive: true });
      await page.screenshot({ path: path.join(capture, 'router-rich-card-scrolled.png') });
    }
    await scroll.evaluate(n => { n.scrollTop = 0; });

    // A later revision with the same render keeps the live frame and its state.
    await iframe.evaluate(n => { n.richMark = 1; });
    await f.publish(snap([rich('rich-1')]));
    assert.equal(await iframe.evaluate(n => n.richMark), 1, 'same render, same iframe');
    assert.equal(view.isDetached(), false);
    assert.equal(await frameCount(), 1);
    if (capture) await page.screenshot({ path: path.join(capture, 'router-rich-card.png') });

    // Handoff only: the capsule sends the card id directly to the Lead with a
    // compact localized gist, never the pre-router header or view markup.
    const sendHandoff = async (keys, n) => {
      await editor(frame).fill('');
      await card('rich-1').locator('[data-act=handoff]').click();
      assert.equal(await frame.locator('.wsc-capsule.wsc-handoff').count(), 1);
      const id = '20261225T000000.00000000' + n + 'Z-0000000' + n;
      await frame.evaluate(r => { window.routerFixture.receipt = r; }, { id });
      const before = (await f.sends()).length;
      await editor(frame).press(keys);
      await frame.waitForFunction(k => window.routerFixture.sends.length > k && !document.querySelector('#ctext').value, before);
      return (await f.sends())[before];
    };
    const plain = await sendHandoff('Control+Enter', 1);
    assert.equal(plain.header, null);
    assert.equal(plain.body.router_card_id, 'rich-1');
    assert.equal(plain.body.direct_lead, true);
    assert.notEqual(plain.body.steer, true);
    const text = plain.body.text;
    assert.ok(text.includes(QUERY) && text.includes('리치 답변 도입부'), text);
    assert.ok(!/@lead|<ws:view|v:tab|\[handoff\]/.test(text) && text.length < 800, text);
    const steered = await sendHandoff('Control+Shift+Enter', 2);
    assert.equal(steered.header, null);
    assert.equal(steered.body.router_card_id, 'rich-1');
    assert.equal(steered.body.direct_lead, true);
    assert.equal(steered.body.steer, true, 'Control+Shift+Enter steers the handoff');

    // Collapse releases the frame; expanding mounts a fresh one.
    const toggle = card('rich-1').locator('[data-act=toggle]');
    await toggle.click();
    await settledFrames(0, 'collapse released the frame');
    await toggle.click();
    await settledFrames(1, 'expand remounted the frame');
    assert.equal(await card('rich-1').locator('iframe.doc-frame').evaluate(n => n.richMark), undefined);

    // A changed render replaces the frame without leaking the old one.
    await card('rich-1').locator('iframe.doc-frame').evaluate(n => { n.richMark = 2; });
    await f.publish(snap([rich('rich-1', { answer_html: fixture.html + '<p>갱신</p>' })]));
    await frame.waitForFunction(() => !!document.querySelector('#erouter-dock .ecard-answer.is-rich p:last-child')?.textContent.includes('갱신'));
    await settledFrames(1, 'changed render holds one frame');
    assert.equal(await card('rich-1').locator('iframe.doc-frame').evaluate(n => n.richMark), undefined);

    // Inside the frame, pagehide destroys every view once; bfcache hides keep them.
    const destroyed = await (await child('rich-1')).evaluate(() => {
      const removed = [];
      const remove = document.removeEventListener.bind(document);
      document.removeEventListener = (type, fn, opts) => { removed.push(type); return remove(type, fn, opts); };
      window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }));
      const kept = removed.length;
      window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: false }));
      const first = removed.slice();
      window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: false }));
      return { kept, first, again: removed.length - first.length };
    });
    assert.equal(destroyed.kept, 0, 'persisted pagehide keeps the views');
    assert.ok(destroyed.first.includes('click') && destroyed.first.includes('keydown'), destroyed.first.join());
    assert.equal(destroyed.again, 0, 'release runs once');

    // Dismissal evicts the card and its frame.
    await card('rich-1').locator('[data-act=dismiss]').click();
    await card('rich-1').waitFor({ state: 'detached' });
    await settledFrames(0, 'eviction released the frame');

    // A generation change clears the previous generation's frames.
    await f.publish(snap([rich('rich-2')], 'rich-g2'));
    await settledFrames(1, 'second generation mounted');
    await f.publish(snap([rich('rich-3')], 'rich-g3'));
    await card('rich-3').waitFor();
    await settledFrames(1, 'generation change released the old frame');
    assert.equal(await card('rich-2').count(), 0);
    await f.publish(snap([], 'rich-g4'));
    await settledFrames(0, 'empty generation holds no frames');
    assert.deepEqual(f.errors, []);
  } finally {
    await page.close();
  }
};
