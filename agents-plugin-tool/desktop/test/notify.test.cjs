'use strict';
// notify.rs tests ported to electron/notify.cjs, plus the main-side half of
// scripts/test-notify-bridge.cjs (bounded fields, failed delivery => false).
const test = require('node:test');
const assert = require('node:assert/strict');
const { parseNotice, clip, Showing, createNotifier, MAX_MESSAGE, TITLE_MAX, BODY_MAX, TAG_MAX, SHOW_WAIT_MS } = require('../electron/notify.cjs');
const { FakeNotification, FakeClock, drive, tick } = require('./e1-fakes.cjs');

test('a bridge request is bounded and needs a title and tag', () => {
  assert.deepEqual(parseNotice({ title: ' ws/lead finished ', body: 'line one\nline two', tag: 'ws-idle:lead:1' }), {
    title: 'ws/lead finished', body: 'line one\nline two', tag: 'ws-idle:lead:1',
  });
  const long = parseNotice({ title: 't'.repeat(500), body: 'b'.repeat(1500), tag: 'g'.repeat(400) });
  assert.deepEqual([long.title.length, long.body.length, long.tag.length], [TITLE_MAX, BODY_MAX, TAG_MAX]);
  assert.equal(parseNotice({ title: 'a\u0007b\tc', tag: 'x' }).title, 'abc');
  for (const bad of [
    { title: '', tag: 'x' },
    { title: 't', tag: ' ' },
    { title: 't' },
    { tag: 'x' },
    { title: 5, tag: 'x' },
    { title: 't', tag: 'x', body: 7 },
    'werkschaft:update:check',
    null,
    ['t', 'x'],
    { title: 't'.repeat(MAX_MESSAGE), tag: 'x' },
  ]) {
    assert.equal(parseNotice(bad), null, JSON.stringify(bad).slice(0, 80));
  }
});

test('clipping counts code points and never splits a surrogate pair', () => {
  const emoji = clip('\u{1F600}'.repeat(300), TITLE_MAX);
  assert.equal(Array.from(emoji).length, TITLE_MAX);
  assert.ok(emoji.endsWith('\u{1F600}'));
  assert.ok(!/[\uD800-\uDBFF](?![\uDC00-\uDFFF])/.test(emoji));
  assert.equal(clip('  a\u0085b\u007fc\nd  ', 10), 'abc\nd');
});

test('a tag is held only while it is shown', () => {
  const showing = new Showing();
  assert.ok(showing.begin('ws-approval:a\nBash\ngo test'));
  assert.ok(!showing.begin('ws-approval:a\nBash\ngo test'));
  assert.ok(showing.begin('ws-ask:a:1'));
  showing.end('ws-approval:a\nBash\ngo test');
  assert.ok(showing.begin('ws-approval:a\nBash\ngo test'));
  showing.end('ws-approval:a\nBash\ngo test');
  showing.end('ws-ask:a:1');
  assert.equal(showing.tags.size, 0);
});

test('a shown notification answers true; a refused or throwing one false', async () => {
  const clock = new FakeClock();
  for (const [outcome, expected] of [['show', true], ['failed', false], ['throw', false]]) {
    FakeNotification.reset(outcome);
    const notifier = createNotifier({ Notification: FakeNotification, timers: clock, platform: 'darwin' });
    assert.equal(await drive(notifier.notify({ title: 'T', body: 'B', tag: outcome }), clock), expected, outcome);
    assert.deepEqual(FakeNotification.created[0].options, { title: 'T', body: 'B' });
  }
  FakeNotification.reset();
  FakeNotification.supported = false;
  assert.equal(await createNotifier({ Notification: FakeNotification, timers: clock }).notify({ title: 'T', tag: 'x' }), false);
  assert.equal(await createNotifier({ timers: clock }).notify({ title: 'T', tag: 'x' }), false);
  assert.equal(await createNotifier({ Notification: FakeNotification, timers: clock }).notify({ title: '', tag: 'x' }), false);
});

test('a show with no event counts as shown after the wait', async () => {
  FakeNotification.reset('silent');
  const clock = new FakeClock();
  const notifier = createNotifier({ Notification: FakeNotification, timers: clock });
  const pending = notifier.notify({ title: 'T', tag: 'x' });
  await tick();
  assert.equal(clock.pending, 1);
  assert.equal(clock.timers[0].at - clock.time, SHOW_WAIT_MS);
  clock.advance(SHOW_WAIT_MS);
  assert.equal(await pending, true);
});

test('one event posted twice at once shows once', async () => {
  FakeNotification.reset('silent');
  const clock = new FakeClock();
  const notifier = createNotifier({ Notification: FakeNotification, timers: clock });
  const first = notifier.notify({ title: 'T', tag: 'same' });
  const second = notifier.notify({ title: 'T', tag: 'same' });
  assert.equal(await second, true);
  assert.equal(FakeNotification.created.length, 1);
  clock.advance(SHOW_WAIT_MS);
  assert.equal(await first, true);
  // The tag is released once shown: a later event shows again.
  FakeNotification.reset('show');
  assert.equal(await notifier.notify({ title: 'T', tag: 'same' }), true);
  assert.equal(FakeNotification.created.length, 1);
});

test('Windows toasts carry the AUMID and a click runs the handler', async () => {
  FakeNotification.reset('show');
  const ids = [];
  const app = { setAppUserModelId: (id) => ids.push(id) };
  const clock = new FakeClock();
  const notifier = createNotifier({ Notification: FakeNotification, platform: 'win32', app, aumid: 'dev.werkschaft.desktop', timers: clock });
  assert.deepEqual(ids, ['dev.werkschaft.desktop']);
  let clicked = 0;
  assert.equal(await notifier.notify({ title: 'T', tag: 'x' }, { onClick: () => clicked++ }), true);
  FakeNotification.created[0].emit('click');
  assert.equal(clicked, 1);
  createNotifier({ Notification: FakeNotification, platform: 'darwin', app, aumid: 'x', timers: clock });
  assert.equal(ids.length, 1);
});

test('unpaired surrogate input becomes well-formed without splitting emoji', () => {
  const { clip } = require('../electron/notify.cjs');
  assert.equal(clip('a\ud800b\udfff😀', 10), 'a�b�😀');
});

test('additive notice metadata is typed, bounded, sanitized and delivered on click', async () => {
  const base = { title: 'T', tag: 'x' };
  for (const key of ['urgency', 'sessionId', 'topic']) {
    assert.equal(parseNotice({ ...base, [key]: 42 }), null);
  }
  assert.equal(parseNotice({ ...base, urgency: 'future' }).urgency, 'normal');
  const notice = parseNotice({ ...base, urgency: 'alarm', sessionId: '\n\u0000' + '😀'.repeat(140), topic: '\n\u0085' + '😀'.repeat(270) });
  assert.equal(Array.from(notice.sessionId).length, 128);
  assert.equal(Array.from(notice.topic).length, 256);
  assert.ok(!/[\u0000-\u001f\u007f-\u009f]/u.test(notice.sessionId + notice.topic));
  assert.equal(parseNotice({ ...base, topic: '😀'.repeat(MAX_MESSAGE) }), null);
  for (const urgency of ['alarm', 'normal']) {
    FakeNotification.reset('show');
    const notifier = createNotifier({ Notification: FakeNotification, timers: new FakeClock() });
    let clicked;
    const payload = { ...base, urgency, sessionId: 'abc', topic: 'topic' };
    assert.equal(await notifier.notify(payload, { onClick: (n) => { clicked = n; } }), true);
    const note = FakeNotification.created[0];
    assert.equal(note.options.urgency, urgency === 'alarm' ? 'critical' : 'normal');
    note.emit('click');
    assert.deepEqual(clicked, parseNotice(payload));
  }
});
