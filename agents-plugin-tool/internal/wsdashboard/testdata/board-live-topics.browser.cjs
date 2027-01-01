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
    assert.equal(receipt.order[0], name, 'a reopen puts the topic first');
    return receipt.order;
  }
  await update('T01', 'label');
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

// The order key and time a topic carries, and the last update its bar shows.
const placeOf = (section, name) => section(name).evaluate(n => ({
  seq: n.getAttribute('data-order-seq'), at: n.getAttribute('data-order-at'),
  closed: n.classList.contains('closed'),
  updated: +n.querySelector('.tbar time.tago[data-at]')?.getAttribute('data-at') || 0,
}));

// Only a creation, a reopen, a close or a legacy topic's first entry changes
// the order. The subject stays below the view, where no reading hold could
// keep a wrong order from showing.
exports.stable = async ({page, update, section}) => {
  const place = name => placeOf(section, name);
  const initial = ['T01', 'T02', 'T03', 'T04', 'T05', 'T06', 'T07', 'T08', 'T10', 'T09'];
  const without = (order, ...names) => order.filter(name => !names.includes(name));
  async function ordered(name, op, want) {
    const receipt = await update(name, op);
    assert.deepEqual(receipt.order, want, `${op} ${name}: served order`);
    assert.deepEqual(await orderOf(page), want, `${op} ${name}: live order`);
  }
  assert.deepEqual(await orderOf(page), initial);
  const origin = await place('T08');
  assert(+origin.seq > 0 && +origin.at > 0, JSON.stringify(origin));
  let updated = origin.updated;
  for (const op of ['ask', 'patch', 'answer', 'reply', 'panel', 'log', 'body', 'recap', 'state', 'waiting_on', 'relate', 'nudge']) {
    await ordered('T08', op, initial);
    const now = await place('T08');
    assert.deepEqual([now.seq, now.at, now.closed], [origin.seq, origin.at, false], op + ' keeps the order coordinates');
    // A nudge receipt is hidden; everything else shows as a later update.
    if (op !== 'nudge') assert(now.updated > updated, op + ' reaches the live bar');
    updated = now.updated;
  }

  let order = ['NEW', ...initial];
  await ordered('NEW', 'log', order);
  const created = await place('NEW');
  assert(+created.seq > +origin.seq);
  order = [...without(order, 'T08'), 'T08'];
  await ordered('T08', 'close', order);
  assert((await place('T08')).closed);
  order = [...without(order, 'T06', 'T08'), 'T06', 'T08'];
  await ordered('T06', 'close', order);
  order = ['T08', ...without(order, 'T08')];
  await ordered('T08', 'log', order);
  const reopened = await place('T08');
  assert(!reopened.closed && +reopened.seq > +created.seq && +reopened.at > +created.at, JSON.stringify(reopened));
  await ordered('T08', 'reply', order);
  await ordered('NEW', 'log', order);
  assert.deepEqual([(await place('T08')).seq, (await place('NEW')).seq], [reopened.seq, created.seq]);

  // A topic from before durable entries has no key. Its first entry is the one
  // ordinary update that moves a topic, and it does so once.
  await ordered('T09', 'recap', order);
  const legacy = await place('T09');
  assert.deepEqual([legacy.seq, legacy.at], [null, null]);
  order = ['T09', ...without(order, 'T09')];
  await ordered('T09', 'log', order);
  const entered = await place('T09');
  assert(+entered.seq > +reopened.seq && +entered.at > 0, JSON.stringify(entered));
  for (const op of ['log', 'reply', 'recap']) await ordered('T09', op, order);
  await ordered('T08', 'log', order);
  assert.equal((await place('T09')).seq, entered.seq);
  assert.equal((await place('T10')).seq, null, 'an untouched legacy topic keeps its place');
};

// The reader's own placement over the same live updates: docking, dragging
// back, and a hand move, which only its topic's close or reopen ends.
exports.placement = async ({page, update, section, idle}) => {
  const docked = name => section(name).evaluate(n => !document.querySelector('#r-board').contains(n) && !!n.closest('#bgal'));
  async function pin(name, on) {
    await section(name).locator('.tophead .tpin').evaluate(n => n.click());
    await idle();
    assert.equal(await docked(name), on);
  }
  const move = async (name, after, before) => {
    await page.evaluate(([name, after, before]) => {
      WsCards.move(__topic(name), {pin: false, after: after && __topic(after), before: before && __topic(before)});
    }, [name, after, before]);
    await idle();
  };
  const without = (order, name) => order.filter(n => n !== name);

  // Wide enough for the gallery to stand beside the board, not over it.
  await page.setViewportSize({width: 2560, height: 900});
  await idle();
  const node = await section('T05').elementHandle();
  await pin('T05', true);
  await update('T05');
  let {order} = await update('NEW');
  assert(await docked('T05'), 'a docked topic stays docked through updates');
  assert.match(await section('T05').textContent(), /Live review update/);
  assert.deepEqual(await orderOf(page), without(order, 'T05'));
  // Drag the docked header back with the real pointer.
  const from = await section('T05').locator('.tophead .tbar').evaluate(bar => {
    const r = bar.getBoundingClientRect(), y = r.top + r.height / 2;
    for (let x = r.left + 4; x < r.right - 4; x += 4) {
      const hit = document.elementFromPoint(x, y);
      if (hit && bar.contains(hit) && !hit.closest('button, a, input, textarea, select, summary, label, [role="button"]')) return {x, y};
    }
    throw Error('no header grip');
  });
  const column = await page.locator('#bcol').boundingBox();
  const pane = await section('T05').boundingBox();
  assert(column.x + column.width <= pane.x || pane.x + pane.width <= column.x, 'the board column is in view beside the pane');
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 14, from.y + 14, {steps: 4});
  await page.mouse.move(column.x + column.width / 2, column.y + column.height / 2, {steps: 8});
  await page.mouse.up();
  await page.waitForFunction(() => document.querySelector('#r-board').contains(__topic('T05')));
  await idle();
  assert.deepEqual(await orderOf(page), order, 'a dragged-out topic returns to its served place, not its update time');
  assert(await section('T05').evaluate((n, old) => n === old, node));
  await pin('T05', true);
  await pin('T05', false);
  assert.deepEqual(await orderOf(page), order, 'the pin button seats it the same way');

  // A move downward, below the last open topic, lands there and stays.
  assert.equal(await section(order.at(-1)).evaluate(n => n.classList.contains('closed')), false);
  await move('T07', order.at(-1), null);
  const lowered = [...without(order, 'T07'), 'T07'];
  assert.deepEqual(await orderOf(page), lowered, 'a downward hand move lands below the last open topic');
  assert.deepEqual((await update('T07', 'log')).order, order);
  assert.deepEqual(await orderOf(page), lowered, 'an ordinary edit keeps the downward move');

  // Ordinary updates keep a hand move; a close ends it.
  await move('T07', null, 'NEW');
  const moved = ['T07', ...without(order, 'T07')];
  assert.deepEqual(await orderOf(page), moved);
  for (const [name, op] of [['T07', 'log'], ['T07', 'reply'], ['T08', 'log'], ['T07', 'recap']]) {
    assert.deepEqual((await update(name, op)).order, order);
    assert.deepEqual(await orderOf(page), moved, `${op} ${name} keeps the hand move`);
  }
  ({order} = await update('T07', 'close'));
  assert.equal(order.at(-1), 'T07');
  assert.deepEqual(await orderOf(page), order, 'a close ends the hand move');

  // A reopen can leave the served order as it was, and must still end a move:
  // NEW then stands by its reopen time, below a card opened after it.
  const flow = () => page.evaluate(() => [...document.querySelectorAll('#r-board > section.topic, #r-board > .bcard')]
    .slice(0, 2).map(n => n.dataset.topic || 'card'));
  await page.evaluate(() => {
    WsCards.register('order-probe', {open(card) { card.title('Probe'); }});
    WsCards.open('order-probe', {});
  });
  await idle();
  assert.deepEqual(await flow(), ['card', 'NEW']);
  await page.evaluate(() => WsCards.move(__topic('NEW'), {pin: false, after: null, before: document.querySelector('#r-board > .bcard')}));
  await idle();
  await update('NEW');
  assert.deepEqual(await flow(), ['NEW', 'card'], 'an ordinary update keeps the topic above the card');
  const before = await placeOf(section, 'NEW');
  assert.deepEqual((await update('NEW', 'log', true)).order, order, 'the reopened topic was already first');
  assert(+(await placeOf(section, 'NEW')).seq > +before.seq);
  assert.deepEqual(await flow(), ['card', 'NEW'], 'a reopen at the same index ends the hand move');
  assert.deepEqual(await orderOf(page), order);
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
