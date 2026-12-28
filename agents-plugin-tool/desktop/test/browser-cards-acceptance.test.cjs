'use strict';
// The parts of the native browser-card acceptance that need no Electron: its
// synthetic site, what its evidence keeps, the order it accepts as proof, and
// the queries it sends to a page.
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { EventEmitter } = require('node:events');
const { ORIGIN, DEMO, browserPages, traceEvent, hidOnAnswer, assertReveal, cardTools, sendWheelNotch } = require('./acceptance/browser-cards.electron.cjs');

test('the synthetic site answers only its own host', async () => {
  const pages = browserPages();
  assert.equal(new URL(ORIGIN).hostname.endsWith('.invalid'), true);
  assert.equal(pages.respond({ url: 'https://camera-card.invalid/' }), undefined);
  const plain = await pages.respond({ url: ORIGIN + '/alpha' }).text();
  assert.equal(plain.includes('id="field"'), false);
  const form = await pages.respond({ url: ORIGIN + '/alpha/form' }).text();
  assert.equal(form.includes('id="field"'), true);
  assert.equal(form.includes(DEMO), false, 'only a restored page can hold the demo input');
});

test('the failing page fails only while it is broken', () => {
  const pages = browserPages();
  assert.equal(pages.respond({ url: ORIGIN + '/alpha/broken' }).type, 'default');
  pages.state.broken = true;
  assert.equal(pages.respond({ url: ORIGIN + '/alpha/broken' }).type, 'error');
  assert.equal(pages.respond({ url: ORIGIN + '/alpha' }).type, 'default');
});

test('evidence keeps no still, page text or address', () => {
  const secret = 'data:image/jpeg;base64,AAAA';
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'snapshot', gen: 3, dataUrl: secret }), { id: 'f1-c1', event: 'snapshot', gen: 3, jpeg: true });
  assert.equal(traceEvent({ id: 'f1-c1', event: 'snapshot', gen: 3, dataUrl: 'data:image/png;base64,AAAA' }).jpeg, false);
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'context-menu', x: 1, y: 2, linkUrl: ORIGIN, pageUrl: ORIGIN, selectionText: DEMO, isEditable: true }),
    { id: 'f1-c1', event: 'context-menu', x: 1, y: 2 });
  assert.deepEqual(traceEvent({ id: 'f1-c1', event: 'load-failed', url: ORIGIN, code: -2, description: 'ERR_FAILED' }),
    { id: 'f1-c1', event: 'load-failed', code: -2 });
});

test('a hide counts only after the answer for the still that was sent', () => {
  const sent = { event: 'snapshot', gen: 4, jpeg: true }, ready = { op: 'snapshotReady', gen: 4 }, hide = { visible: false };
  assert.equal(hidOnAnswer([sent, ready, hide]), true);
  assert.equal(hidOnAnswer([sent, hide, ready]), false, 'the time limit hid it first');
  assert.equal(hidOnAnswer([sent, hide]), false);
  assert.equal(hidOnAnswer([{ ...sent, gen: 3 }, ready, hide]), false);
  assert.equal(hidOnAnswer([{ ...sent, jpeg: false }, ready, hide]), false);
  assert.equal(hidOnAnswer([sent, ready]), false, 'nothing was hidden');
});

test('a reveal is announced, shown and confirmed as one generation', () => {
  const reveal = { event: 'reveal', gen: 5 }, show = { visible: true }, shown = { event: 'shown', gen: 5 };
  assertReveal([reveal, show, shown]);
  assert.throws(() => assertReveal([show, reveal, shown]));
  assert.throws(() => assertReveal([reveal, shown, show]));
  assert.throws(() => assertReveal([reveal, show, { ...shown, gen: 6 }]));
});

// The tools over a dashboard document that holds one card, `alpha`. The source
// they generate really runs, in a realm of its own, and answers by copy.
function dashboard() {
  const events = [], sent = [];
  class KeyboardEvent {
    constructor(type, init) { Object.assign(this, { type }, init); }
  }
  const page = { KeyboardEvent, document: {}, WsWeb: { ready: () => true } };
  page.document.defaultView = page;
  const bar = { value: '', ownerDocument: page.document, dispatchEvent(event) { events.push({ event, value: bar.value }); return true; } };
  page.document.activeElement = bar;
  page.wsCardAcceptance = { alpha: { disposed: false, w: { bar, ext: { live: () => true, c: { slot: {} } } } } };
  // Like the engine's, these methods are no constructors.
  const document = {
    querySelector: (selector) => (selector === 'iframe.sframe.on' ? { contentDocument: page.document } : null),
    hasFocus: () => true,
  };
  const context = vm.createContext({ document, WsNativeBrowser: { ready: () => true } });
  const ctx = {
    wc: { context }, main: {}, cards: { _pool: { entries: () => [] } }, traffic: new EventEmitter(),
    receiver: `document.querySelector('iframe.sframe.on').contentDocument`,
    async js(target, source, gesture) {
      sent.push({ source, gesture });
      return structuredClone(await vm.runInContext(source, target.context));
    },
  };
  return { ctx, KeyboardEvent, events, sent, tools: cardTools(ctx) };
}
async function reported(work) {
  const error = await work.then(() => assert.fail('the query did not fail'), (e) => e);
  const at = error.message.indexOf('; {');
  assert(at > 0, error.message);
  return { error, report: JSON.parse(error.message.slice(at + 2)) };
}

test('an address is entered with a key event of the page that owns the bar', async () => {
  const { tools, KeyboardEvent, events, sent } = dashboard();
  await tools.address('alpha', ORIGIN + '/alpha/broken');
  await tools.address('alpha', ORIGIN + '/alpha/form');
  assert.deepEqual(events.map((e) => e.value), [ORIGIN + '/alpha/broken', ORIGIN + '/alpha/form']);
  for (const { event } of events) {
    assert(event instanceof KeyboardEvent);
    assert.deepEqual({ ...event }, { type: 'keydown', key: 'Enter', bubbles: true, cancelable: true });
  }
  assert.deepEqual(sent.map((s) => s.gesture), [true, true]);
});

test('a query keeps the type of its answer and waits for a promise', async () => {
  const { tools, sent } = dashboard();
  for (const [expression, value] of [['null', null], ['undefined', undefined], ['false', false], ['0', 0], [`''`, ''],
    ['[1, { a: null }]', [1, { a: null }]], ['Promise.resolve(7)', 7], ['new Promise((done) => done([true]))', [true]],
    ['(() => { const n = 2; return n; })()', 2], ['3 // three', 3]]) {
    assert.deepEqual(await tools.query('value', expression), value, expression);
  }
  assert(sent.every((s) => s.gesture === false));
});

test('a query that throws tells what, where and which handles were there', async () => {
  const { ctx, tools } = dashboard();
  // The fault this harness once had: `new` bound to the query, not to the class.
  const bound = await reported(tools.query('bound', `new ${ctx.receiver}.defaultView.KeyboardEvent('keydown')`, { card: 'alpha' }));
  assert.match(bound.error.message, /^card query failed: bound; /);
  assert.equal(bound.report.ok, false);
  assert.equal(bound.report.error, 'TypeError: document.querySelector is not a constructor');
  assert(bound.report.stack.length > 0 && bound.report.stack.every((at) => /^[\w$.<> ]*query:\d+:\d+$/.test(at)), JSON.stringify(bound.report.stack));
  assert.deepEqual(bound.report.state, { frame: true, web: true, bridge: true, card: true, disposed: false,
    bar: true, slot: true, child: true, open: true, focus: true, active: true });

  const missing = await reported(tools.address('beta', ORIGIN + '/beta'));
  assert.match(missing.report.error, /^TypeError: Cannot read properties of undefined \(reading 'w'\)$/);
  assert.equal(missing.report.state.frame, true);
  assert.equal(missing.report.state.card, false);
  assert.equal(missing.report.state.bar, false);

  const late = await reported(tools.query('late', 'Promise.reject(null)'));
  assert.equal(late.report.error, 'Error: message withheld (0 characters)');
});

test('a query to a card page reports that page', async () => {
  const { tools } = dashboard();
  const field = { get value() { throw new RangeError('private words'); } };
  const document = { readyState: 'complete', hasFocus: () => false, querySelector: () => field };
  const { report } = await reported(tools.query('child', `document.querySelector('#field').value`, { target: { context: vm.createContext({ document }) } }));
  assert.equal(report.error, 'RangeError: message withheld (13 characters)');
  assert.deepEqual(report.state, { focus: false, loaded: true, field: true });
});

test('a failed query leaks no address, page text, input or source', async () => {
  const { ctx, tools } = dashboard();
  const secrets = [DEMO, ORIGIN, 'login=token', 'data:image/jpeg;base64,AAAA', 'pageState', 'words'];
  const clean = ({ error }) => {
    for (const secret of secrets) assert.equal(error.stack.includes(secret), false, secret);
    assert.equal(error.cause, undefined);
    assert(error.message.length < 1000, String(error.message.length));
  };
  const text = JSON.stringify(secrets.join(' ') + '\n    at words (' + ORIGIN + '/words.js?login=token:1:2)\n' + 'x'.repeat(9000));
  for (const thrown of [
    `new Error(${text})`, text, `{ name: ${text}, message: ${text}, stack: ${text} }`,
    `Object.assign(new Error('a'), { message: ${text} })`, `Object.assign(new Error('a'), { name: ${text} })`,
    `Object.assign(new Error('a'), { stack: 'Error: a\\n    at f (${ORIGIN}/words/webcard.js?login=token:12:3)' })`,
  ]) clean(await reported(tools.query('throws', `(() => { throw ${thrown}; })()`, { card: 'alpha' })));

  const statements = await reported(tools.query('statements', `document.title = ${JSON.stringify(DEMO)}; true`));
  assert.equal(statements.report.error, 'SyntaxError: not one expression');
  clean(statements);

  for (const [message, kind] of [['Render frame was disposed before WebFrameMain could be accessed', 'Render frame was disposed'],
    ['stalled at executeJavaScript ' + DEMO, 'stalled at'], ['anything else', 'unknown']]) {
    ctx.js = async () => { throw new Error(`renderer 1 at ${ORIGIN}: '${DEMO}'; ${message}`); };
    const lost = await reported(tools.query('lost', '1'));
    assert.equal(lost.report.error, 'transport: ' + kind);
    clean(lost);
  }
});

test('an injected wheel notch is one zoom step in each direction', () => {
  // The two phases Electron makes of one injected wheel, and Chromium's steps
  // for their ticks: the sum rounds with ties away from zero, and each whole
  // step is taken off it.
  const sent = [];
  const wc = { sendInputEvent: (event) => sent.push(event, { ...event, deltaX: 0, deltaY: 0 }) };
  const rounded = (ticks) => Math.sign(ticks) * Math.round(Math.abs(ticks));
  let residual = 0;
  const stepsOf = (phases) => phases.flatMap(({ wheelTicksY }) => {
    residual += wheelTicksY;
    const whole = rounded(residual);
    residual -= whole;
    return whole ? [whole] : [];
  });
  for (const platform of ['win32', 'linux']) {
    for (const sign of [1, -1]) {
      sendWheelNotch(wc, sign, 'control', platform);
      const phases = sent.splice(0);
      assert.equal(phases[0].type, 'mouseWheel');
      assert.equal(phases[0].deltaY, 120 * sign);
      assert.deepEqual(phases[0].modifiers, ['control']);
      assert.equal(phases[0].wheelTicksY + phases[1].wheelTicksY, sign, 'one tick across both phases');
      assert.deepEqual(stepsOf(phases), [sign]);
      assert.equal(residual, 0, 'the notch leaves nothing for the next one');
    }
  }
  assert.deepEqual(stepsOf([{ wheelTicksY: 1 }, { wheelTicksY: 1 }]), [1, 1], 'a whole tick a phase steps twice');
  sendWheelNotch(wc, -1, 'meta', 'darwin');
  assert.equal(sent[0].wheelTicksY, -1);
  assert.deepEqual(sent[0].modifiers, ['meta']);
});

test('a stack keeps names and places of the page scripts only', async () => {
  const { tools } = dashboard();
  const { report } = await reported(tools.query('stack', `(() => { throw Object.assign(new TypeError('x.y is not a function'), { stack:
    'TypeError: x.y is not a function\\n    at Object.go (http://127.0.0.1:1/assets/webcard.js?v=1:12:3)\\n    at ${ORIGIN}/alpha:4:5' }); })()`));
  assert.equal(report.error, 'TypeError: x.y is not a function');
  assert.deepEqual(report.stack, ['Object.go webcard.js:12:3', 'query:4:5']);
});
