'use strict';
const assert = require('node:assert/strict');

// Preserve the actual roots so a detach/reinsert of the same node is visible
// even when its final position and identity happen to match.
async function watch(page, names) {
  await page.evaluate(names => {
    window.__watch?.observer.disconnect();
    const roots = names.map(__topic);
    const moved = [];
    const observer = new MutationObserver(records => {
      for (const r of records) for (const node of r.removedNodes) {
        for (const root of roots) if (node.contains(root)) moved.push(root.dataset.topic);
      }
    });
    observer.observe(document.querySelector('#r-board'), {childList: true, subtree: true});
    window.__watch = {observer, roots, moved};
  }, names);
  const measure = () => page.evaluate(() => __read(() => {
    const {roots, moved} = __watch;
    const col = __holdScroller().getBoundingClientRect();
    const top = Math.max(col.top, document.querySelector('.board-toolbar')?.getBoundingClientRect().bottom || 0);
    const bottom = Math.min(col.bottom, document.querySelector('#r-board > .reply')?.getBoundingClientRect().top || innerHeight);
    return {
      moved, order: [...document.querySelectorAll('#r-board section.topic')].filter(n => roots.includes(n)).map(n => n.dataset.topic),
      rects: roots.map(n => {
        const r = n.getBoundingClientRect();
        return {x: r.x, y: r.y, same: n.isConnected && n === __topic(n.dataset.topic),
          visible: r.height > 0 && r.bottom > top && r.top < bottom && r.right > col.left && r.left < col.right};
      }),
    };
  }));
  const before = await measure();
  assert.deepEqual(before.order, names);
  assert(before.rects.every(r => r.visible && r.same), JSON.stringify(before));
  return async () => assert.deepEqual(await measure(), before, 'overlapping topics keep position, order and identity');
}

// Sample the destination before the scroll handler can release the old view.
// The surviving card must stay there even if the released card above it folds
// or vanishes. Leave enough content below to avoid the bottom clamp.
async function leave({page, idle}, names) {
  const target = await page.evaluate(() => __read(() => {
    const s = __holdScroller(), r = __topic('T07').getBoundingClientRect();
    const y = Math.round(r.top - s.getBoundingClientRect().top - 310);
    if (!r.height || s.scrollTop + y >= s.scrollHeight - s.clientHeight) throw Error('unreachable T07');
    return {scroll: s.scrollTop + y, y: r.top - y};
  }));
  await page.evaluate(top => { __holdScroller().scrollTop = top; }, target.scroll);
  await idle();
  const after = await page.evaluate(names => __read(() => {
    const col = __holdScroller().getBoundingClientRect();
    const y = __topic('T07').getBoundingClientRect().top;
    return {y, visible: y > col.top && y < col.bottom, left: names.every(name => {
      const r = __topic(name)?.getBoundingClientRect();
      return !r || r.bottom <= col.top || r.top >= col.bottom;
    })};
  }), names);
  assert.equal(await page.evaluate(() => WsBoardScroll.captureReading(__holdScroller())?.key), 't:T07');
  assert.deepEqual(after, {y: target.y, visible: true, left: true}, 'offscreen release preserves the destination');
}

const orderOf = page => page.locator('#r-board section.topic').evaluateAll(nodes => nodes.map(n => n.dataset.topic));

exports.order = async env => {
  const {page, update, section, pill, idle} = env;
  // Bring the destination into the measured range first. Otherwise its
  // unmeasured overscan estimate includes a different card height.
  await env.scroll('T07', 310);
  const pair = ['T01', 'T02'];
  await page.evaluate(() => { __holdScroller().scrollTop = 48; });
  await idle();
  const unchanged = await watch(page, pair);
  async function promote(name) {
    const receipt = await update(name, 'label', true);
    assert.equal(await section(name).locator('.tophead .tname').first().textContent(), receipt.label);
    assert.equal(receipt.order[0], name, 'server promotes the edited topic');
    return receipt.order;
  }
  await promote('T01');
  await unchanged();
  const canonical = await promote('T02');
  await unchanged();
  await update('T03', 'label');
  await unchanged();
  assert.deepEqual((await orderOf(page)).slice(0, 2), pair);
  const firstY = await page.evaluate(() => __read(() => __topic('T01').getBoundingClientRect().top + __holdScroller().scrollTop));
  await page.evaluate(() => {
    __watch.observer.disconnect();
    __hold.setters.length = 0;
    __hold.scrolls.length = 0;
  });
  // This listener runs after the production pill handler in the same event.
  // A delayed order fix would otherwise be invisible after Playwright returns.
  await pill.evaluate(el => el.addEventListener('click', () => {
    __hold.atHome = [document.querySelector('#r-board section.topic').dataset.topic, WsBoardScroll.selectedKey()];
  }, {once: true}));
  await pill.locator('.oq-arr').click();
  assert.deepEqual(await page.evaluate(() => __hold.atHome), ['T02', 't:T02']);
  const landing = () => page.evaluate(() => __read(() => ({
    key: WsBoardScroll.selectedKey(), scroll: __holdScroller().scrollTop,
    top: __topic('T02').getBoundingClientRect().top, writes: __hold.setters.map(s => s.value)
  })));
  const landed = await landing();
  await idle();
  assert.deepEqual(await landing(), landed, 'Home has no second scroll correction');
  assert.deepEqual(await orderOf(page), canonical);
  assert.equal(landed.key, 't:T02');
  assert.equal(landed.top, firstY);
  assert.equal(landed.scroll, 0);
  assert(landed.writes.length <= 1 && landed.writes.every(y => y === 0), JSON.stringify(landed));
  assert(await page.evaluate(() => __watch.roots.every(n => n === __topic(n.dataset.topic))));
  const frozenAgain = await watch(page, ['T02', 'T01']);
  const next = await promote('T01');
  await frozenAgain();
  await leave(env, pair);
  assert.deepEqual(await orderOf(page), next, 'passive scroll releases the incompatible order');
};

exports.departure = async env => {
  const {page, section, scroll, update, idle} = env;
  await scroll('T07', 310);
  await scroll('T04');
  const topic = section('T04');
  await topic.locator('iframe.doc-frame').first().waitFor();
  await topic.evaluate(n => {
    const detail = n.querySelector('details.wb-lfold');
    detail.open = true;
    const panel = n.querySelector('.entry-panel');
    window.__open = {detail, panel, frame: panel.querySelector('iframe.doc-frame')};
  });
  await idle();
  const open = () => page.evaluate(() => __read(() => {
    const {detail, panel, frame} = __open, n = __topic('T04');
    const col = __holdScroller().getBoundingClientRect();
    return [detail, panel, frame].every(el => {
      const r = el.getBoundingClientRect();
      return n.contains(el) && r.height > 0 && r.bottom > col.top && r.top < col.bottom;
    }) && detail.open && panel.hasAttribute('data-open');
  }));
  assert(await open(), 'both disclosures start open and visible');
  const unchanged = await watch(page, ['T04']);
  const close = await update('T04', 'close');
  assert.equal(close.order.at(-1), 'T04');
  assert(await topic.evaluate(n => n.classList.contains('closed')), 'closed state is live');
  await unchanged();
  assert(await open(), 'the same details and frame remain open while reading');
  await leave(env, ['T04']);
  assert.deepEqual(await orderOf(page), close.order);
  await scroll('T04');
  assert.deepEqual(await topic.evaluate(n => [
    n.classList.contains('closed'), n.querySelector('details.wb-lfold')?.open,
    n.querySelector('.entry-panel')?.hasAttribute('data-open'),
  ]), [true, false, false], 'returning after full exit shows folded details and panel');

  await scroll('T03');
  const retained = await watch(page, ['T03']);
  const missing = await update('T03', 'remove');
  assert(!missing.order.includes('T03'));
  await retained();
  await update('T05', 'label');
  await retained();
  await leave(env, ['T03']);
  assert.deepEqual(await orderOf(page), missing.order);
  assert.equal(await section('T03').count(), 0);

  await scroll('T02');
  const card = section('T02').locator('.card.policy');
  await card.locator('.note-toggle').click();
  await page.waitForFunction(() => BoardPopupComposer.shared().getElement()?.contains(document.activeElement));
  const key = await page.evaluate(() => BoardPopupComposer.shared().currentTarget().key);
  await page.keyboard.insertText('unsent answer');
  await page.keyboard.press('Escape');
  await page.waitForFunction(k => !BoardPopupComposer.shared().isOpen() && WsBoardNotes.get(k)?.text === 'unsent answer', key);
  await idle();
  // Escape restores focus to the note trigger. Move it away so only the
  // saved answer protects this departure, independent of the focus guard.
  const releaseFocus = () => page.evaluate(() => document.activeElement.blur());
  await releaseFocus();
  const held = await watch(page, ['T02']);
  const answer = await card.elementHandle();
  const removed = await update('T02', 'remove');
  assert(!removed.order.includes('T02'));
  await held();
  await leave(env, ['T02']);
  await update('T06', 'label');
  assert(await card.evaluate((n, original) => n === original, answer));
  assert.equal(await page.evaluate(k => WsBoardNotes.get(k)?.text, key), 'unsent answer');
  assert.deepEqual(await page.evaluate(() => WsBoardState().pending), [{key: 'T02', reason: 'edit'}]);
  // Invoke the real controls without Playwright scrolling the owner back in.
  await card.locator('.bpc-pending-pill').evaluate(n => n.click());
  assert.equal(await page.evaluate(() => BoardPopupComposer.shared().getValue()), 'unsent answer');
  await page.evaluate(() => BoardPopupComposer.shared().discard());
  assert.equal(await page.evaluate(k => WsBoardNotes.get(k), key), null);
  assert(await page.evaluate(() => __topic('T02').contains(document.activeElement)), 'discard restores trigger focus');
  await releaseFocus();
  await page.waitForFunction(() => !__topic('T02') && !WsBoardState().pending.length);
  await idle();
  assert.deepEqual(await orderOf(page), removed.order);
};

exports.editors = async ({page, section, scroll, update}) => {
  const cdp = await page.context().newCDPSession(page);
  for (const popup of [false, true]) {
    const name = popup ? 'T02' : 'T01';
    const topic = section(name);
    if (popup) await scroll(name);
    await topic.locator(popup ? '.card.policy .note-toggle' : '.wb-treply-trigger').click();
    await page.waitForFunction(popup => {
      const host = popup ? BoardPopupComposer.shared().getElement() : WsTopicReply.activeBar();
      return host?.contains(document.activeElement);
    }, popup);
    await page.evaluate(({popup, name}) => {
      const owner = popup ? BoardPopupComposer.shared() : WsTopicReply;
      const host = popup ? owner.getElement() : owner.activeBar();
      const selector = popup ? '.bpc-input' : '.wb-treply-input';
      const editor = document.activeElement, input = host.querySelector(selector);
      if (!input) throw Error('missing ' + selector);
      const events = [];
      for (const type of ['blur', 'compositionstart', 'compositionend']) {
        editor.addEventListener(type, () => events.push(type));
      }
      const key = popup ? owner.currentTarget().key : owner.activeKey();
      const root = __topic(name);
      window.__editorState = () => {
        const selection = getSelection();
        const range = editor.isContentEditable ?
          [selection.anchorOffset, selection.focusOffset, selection.toString()] :
          [editor.selectionStart, editor.selectionEnd, editor.value.slice(editor.selectionStart, editor.selectionEnd)];
        const target = popup && owner.currentTarget();
        return {
          same: root === __topic(name) && host.isConnected && host.querySelector(selector) === input &&
            document.activeElement === editor && host.contains(editor),
          anchored: popup ? host.parentNode === document.body && target?.key === key &&
            target.anchorEl === root.querySelector('.card.policy .note-toggle') :
            owner.activeKey() === key && owner.activeBar() === host && root.contains(host),
          events, range, text: editor.value ?? editor.textContent,
        };
      };
    }, {popup, name});
    const state = () => page.evaluate(() => __editorState());
    await page.keyboard.type('draft go');
    await page.keyboard.press('Shift+ArrowLeft');
    await page.keyboard.press('Shift+ArrowLeft');
    const selected = await state();
    assert(selected.same && selected.anchored, JSON.stringify(selected));
    assert.equal(selected.range[2], 'go');
    assert.deepEqual(selected.events, []);
    const changed = await update(name, 'label');
    assert.equal(await topic.locator('.tophead .tname').first().textContent(), changed.label);
    assert.deepEqual(await state(), selected, name + ' keeps the selected text and its endpoints');

    // Replace the selected suffix, then extend and commit the same native
    // composition after an actual history append in the owning topic.
    const compose = text => cdp.send('Input.imeSetComposition', {
      text, selectionStart: text.length, selectionEnd: text.length,
    });
    await compose('ㅎ');
    await compose('한');
    const composing = await state();
    assert.equal(composing.text, 'draft 한');
    assert.deepEqual(composing.events, ['compositionstart']);
    await update(name);
    assert.match(await topic.textContent(), /Live review update/);
    assert.deepEqual(await state(), composing, name + ' keeps native IME active across a live append');
    await compose('한글');
    await cdp.send('Input.insertText', {text: '한글'});
    await page.keyboard.type('!');
    const committed = await state();
    assert.deepEqual(committed.events, ['compositionstart', 'compositionend']);
    assert(committed.same && committed.anchored);
    assert.equal(committed.text, 'draft 한글!');
    assert.equal(await page.evaluate(popup => (popup ? BoardPopupComposer.shared() : WsTopicReply).getValue(), popup), committed.text);
    await page.evaluate(popup => (popup ? BoardPopupComposer.shared() : WsTopicReply).discard(), popup);
  }
  await cdp.detach();
};
