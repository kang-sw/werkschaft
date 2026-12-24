const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-voice-meeting.js'), 'utf8');

class Element {
  constructor(tag = 'div') { this.tagName = tag; this.children = []; this.attrs = new Map(); this.listeners = {}; this.style = {}; this.inert = false; this.isConnected = true; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.get(k) ?? null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  addEventListener(k, fn) { (this.listeners[k] ||= []).push(fn); }
  removeEventListener(k, fn) { this.listeners[k] = (this.listeners[k] || []).filter(x => x !== fn); }
  emit(type, extra = {}) {
    const e = { type, target: this, defaultPrevented: false, clientX: 200, clientY: 300,
      preventDefault() { this.defaultPrevented = true; }, ...extra };
    for (const fn of [...(this.listeners[type] || [])]) fn(e);
    return e;
  }
  appendChild(el) { this.children.push(el); el.parentNode = this; return el; }
  remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(x => x !== this); this.parentNode = null; this.isConnected = false; }
  contains(el) { return el === this || this.children.some(x => x.contains(el)); }
  focus() { this.focused = true; if (this.ownerDocument) this.ownerDocument.activeElement = this; }
  querySelectorAll(sel) { return this.children.flatMap(x => ((sel === 'iframe' && x.tagName === 'iframe') || (sel === '[role="menuitem"]' && x.getAttribute('role') === 'menuitem') ? [x] : []).concat(x.querySelectorAll(sel))); }
}
function fixture({ eligible = true, secure = true, hostname = '127.0.0.1', markers = ['data-hosted', 'data-sysopen'], boot = true } = {}) {
  const root = new Element('html'), body = new Element('body');
  for (const k of markers) root.setAttribute(k, '1');
  root.setAttribute('data-rid', 'lead-fixture');
  const composer = new Element(), mic = new Element('button'), input = new Element('textarea');
  body.appendChild(composer); composer.appendChild(input); composer.appendChild(mic);
  const document = new Element(); document.documentElement = root; document.body = body;
  document.getElementById = id => boot ? ({ composer, cvox: mic }[id] || null) : null;
  document.createElement = tag => { const el = new Element(tag); el.ownerDocument = document; return el; };
  mic.ownerDocument = document;
  document.querySelectorAll = sel => body.querySelectorAll(sel);
  const timers = new Map(), observers = [], calls = [];
  const win = new Element(); win.document = document; win.top = win; win.isSecureContext = secure;
  win.location = { origin: 'http://127.0.0.1:8787', hostname }; win.navigator = { mediaDevices: { getUserMedia() {} } };
  win.innerWidth = 900; win.innerHeight = 600;
  let timerID = 0, options, state;
  win.setTimeout = fn => { timers.set(++timerID, fn); return timerID; };
  win.clearTimeout = id => timers.delete(id);
  win.MutationObserver = class { constructor(fn) { this.fn = fn; observers.push(this); } observe() {} disconnect() { this.dead = true; } };
  win.WsVoiceInput = { discoverCapabilities: async () => ({ eligible }), hasActiveRecorderLock: () => false };
  win.werkschaftMeetingRecording = { start: async () => { calls.push('indicator-start'); return { token: 'native-token' }; },
    heartbeat: async t => calls.push(['heartbeat', t]), stop: async t => calls.push(['indicator-stop', t]) };
  const snapshot = patch => Object.assign(state, patch);
  const publish = patch => { snapshot(patch); options.onChange({ ...state }); };
  win.WsVoiceChunker = { createMeetingSession(opts) {
    options = opts;
    state = { elapsedMs: 0, utterances: 0, speakers: null, diarized: false, latestText: '', state: 'starting', error: null };
    return {
      async start() { calls.push('capture-start'); publish({ state: 'starting' }); publish({ state: 'active' }); },
      pause() { calls.push('capture-pause'); publish({ state: 'paused' }); },
      async resume() { calls.push('capture-resume'); publish({ state: 'active', error: null }); },
      async stop() { calls.push('capture-stop'); publish({ state: 'ended' }); },
      pagehide() { calls.push('capture-unload'); publish({ state: 'ended' }); },
      snapshot: () => ({ ...state })
    };
  } };
  vm.runInNewContext(source, { window: win, document, wsT: key => key, Map, Promise,
    requestAnimationFrame() { throw Error('idle frame scheduled'); }, setInterval() { throw Error('UI clock scheduled'); } });
  const find = cls => {
    function walk(el) { return el.className === cls ? el : el.children.map(walk).find(Boolean); }
    return walk(body);
  };
  const handler = boot ? null : win.WsVoiceMeeting.attach({ window: win, document, composer, button: mic, t: k => k });
  return { root, body, document, win, composer, mic, input, calls, timers, observers, find, publish,
    heartbeat: () => options.onHeartbeat(), options: () => options, handler };
}
const flush = async () => { for (let n = 0; n < 8; n++) await Promise.resolve(); };
async function start(f) {
  f.mic.emit('contextmenu'); await flush();
  f.find('voice-meeting-menu').children[0].emit('click'); await flush();
}

test('menu needs contextmenu, a hosted top-level lead, secure loopback and capabilities', async () => {
  const f = fixture();
  f.mic.emit('click'); f.mic.emit('pointerdown', { button: 0 }); await flush();
  assert.equal(f.find('voice-meeting-menu'), undefined);
  assert.equal(f.calls.length, 0);
  assert.equal(f.timers.size, 0, 'no timers or frames outside an active meeting');
  f.mic.emit('contextmenu'); await flush();
  assert.equal(f.find('voice-meeting-menu').children[0].textContent, 'js.voice.meeting.start');
  for (const opts of [{ markers: [] }, { markers: ['data-hosted', 'data-sysopen', 'data-child'] },
    { markers: ['data-hosted', 'data-sysopen', 'data-handed'] }, { markers: ['data-sysopen'] },
    { secure: false, hostname: '192.168.1.2' }, { hostname: '192.168.1.2' }, { eligible: false }]) {
    const excluded = fixture(opts);
    excluded.mic.emit('contextmenu'); await flush();
    assert.equal(excluded.find('voice-meeting-menu'), undefined, JSON.stringify(opts));
  }
  const held = fixture();
  held.mic.emit('contextmenu', { defaultPrevented: true }); await flush();
  assert.equal(held.find('voice-meeting-menu'), undefined, 'primary PTT hold owns its contextmenu suppression');
});

test('snapshot counters, speakerless fallback, preview, pause/resume and stop restore composer', async () => {
  const f = fixture(); await start(f);
  assert.equal(f.options().conversation, 'lead-fixture');
  assert.equal(f.composer.hasAttribute('data-ws-meeting-active'), true);
  assert.equal(f.input.inert, true); assert.equal(f.mic.inert, true);
  f.publish({ elapsedMs: 125000, utterances: 17, speakers: 3, latestText: '<b>literal transcript</b>' });
  const stats = f.find('voice-meeting-stats');
  assert.deepEqual(stats.children.map(g => g.children[1].textContent), ['02:05', '17', '3']);
  assert.equal(f.find('voice-meeting-preview').textContent, '<b>literal transcript</b>');
  let previewWrites = 0, previewValue = f.find('voice-meeting-preview').textContent;
  Object.defineProperty(f.find('voice-meeting-preview'), 'textContent', {
    get: () => previewValue, set: value => { previewWrites++; previewValue = value; }
  });
  f.publish({ elapsedMs: 126000 });
  assert.equal(previewWrites, 0, 'elapsed ticks leave unchanged transcript nodes alone');
  f.publish({ speakers: null, diarized: false });
  assert.equal(stats.children[2].children[1].textContent, '—');
  f.heartbeat(); await flush();
  assert.ok(f.calls.some(c => Array.isArray(c) && c[0] === 'heartbeat'));
  f.find('voice-meeting-actions').children[0].emit('click'); await flush();
  assert.equal(f.find('voice-meeting-actions').children[0].textContent, 'js.voice.meeting.resume');
  f.find('voice-meeting-actions').children[0].emit('click'); await flush();
  assert.equal(f.find('voice-meeting-actions').children[0].textContent, 'js.voice.meeting.pause');
  f.find('voice-meeting').emit('contextmenu'); await flush();
  assert.equal(f.find('voice-meeting-menu').children[0].textContent, 'js.voice.meeting.end');
  f.find('voice-meeting-menu').children[0].emit('click'); await flush();
  assert.ok(f.calls.includes('capture-stop'));
  assert.equal(f.find('voice-meeting'), undefined);
  assert.equal(f.composer.hasAttribute('data-ws-meeting-active'), false);
  assert.equal(f.input.inert, false); assert.equal(f.mic.inert, false);
  assert.equal(f.timers.size, 0);
});

test('daemon 410 snapshot clears indicator, composer and capture UI with an inline notice', async () => {
  const f = fixture(); await start(f);
  // meeting.ts endElsewhere() releases capture/tracks before publishing this snapshot.
  // The real 410, five-minute paused keepalive and hidden clock are tested in meeting.test.ts.
  f.publish({ state: 'ended', error: 'ended-elsewhere' }); await flush();
  assert.equal(f.find('voice-meeting'), undefined);
  assert.equal(f.composer.hasAttribute('data-ws-meeting-active'), false);
  assert.equal(f.mic.inert, false);
  assert.equal(f.find('voice-meeting-notice').textContent, 'js.voice.meeting.ended_elsewhere');
  assert.ok(f.calls.some(c => Array.isArray(c) && c[0] === 'indicator-stop'));
  assert.equal(f.calls.filter(c => c === 'capture-start').length, 1, 'no auto-restart');
});

test('unavailable start restores composer; saturated capture offers resume; pagehide unloads', async () => {
  const f = fixture(); await start(f);
  f.publish({ state: 'saturated', error: 'queue_saturated' }); await flush();
  assert.equal(f.find('voice-meeting-error').textContent, 'js.voice.meeting.saturated');
  assert.equal(f.find('voice-meeting-actions').children[0].textContent, 'js.voice.meeting.resume');
  f.win.emit('pagehide'); await flush();
  assert.ok(f.calls.includes('capture-unload'));
  assert.equal(f.find('voice-meeting'), undefined);
  const old = fixture();
  old.win.WsVoiceChunker.createMeetingSession = opts => ({
    async start() { opts.onChange({ state: 'error', error: 'unavailable' }); throw Error('404'); }
  });
  await start(old);
  assert.equal(old.find('voice-meeting-notice').textContent, 'js.voice.meeting.unavailable');
  assert.equal(old.composer.hasAttribute('data-ws-meeting-active'), false);
});

test('late native start is stopped after pagehide; absent bridge skips silently', async () => {
  const f = fixture();
  let resolve;
  f.win.werkschaftMeetingRecording.start = () => new Promise(r => { resolve = r; });
  await start(f);
  f.win.emit('pagehide');
  resolve({ token: 'late' }); await flush();
  assert.ok(f.calls.some(c => Array.isArray(c) && c[0] === 'indicator-stop' && c[1] === 'late'));
  const browser = fixture(); delete browser.win.werkschaftMeetingRecording;
  await start(browser); browser.win.emit('pagehide'); await flush();
  assert.equal(browser.find('voice-meeting'), undefined);
});

test('relay rejects forged origins, detached/non-child sources and wrong-owner tokens', async () => {
  const f = fixture({ boot: false });
  const replies = [], child = { postMessage: msg => replies.push(msg) }, other = { postMessage: msg => replies.push(msg) };
  const frame = f.body.appendChild(new Element('iframe')); frame.contentWindow = child;
  const frame2 = f.body.appendChild(new Element('iframe')); frame2.contentWindow = other;
  const send = (source, op, token, origin = f.win.location.origin) => f.win.emit('message',
    { source, origin, data: { wsMeetingRecordingRelay: true, reqId: 1, op, token } });
  send(child, 'start', null, 'https://attacker.test'); send({}, 'start'); await flush();
  assert.equal(f.calls.length, 0);
  send(child, 'start'); await flush();
  assert.equal(replies[0].result.token, 'native-token');
  send(other, 'stop', 'native-token'); send(child, 'heartbeat', 'forged'); await flush();
  assert.equal(f.calls.length, 1);
  send(child, 'heartbeat', 'native-token'); await flush();
  assert.deepEqual(f.calls[1], ['heartbeat', 'native-token']);
  frame.remove();
  f.observers.forEach(o => { if (!o.dead) o.fn(); }); await flush();
  assert.deepEqual(f.calls[2], ['indicator-stop', 'native-token']);
});

test('relay restores late start when its frame detaches before native reply', async () => {
  const f = fixture({ boot: false }); let resolve;
  f.win.werkschaftMeetingRecording.start = () => new Promise(r => { resolve = r; });
  const child = { postMessage() {} }, frame = f.body.appendChild(new Element('iframe')); frame.contentWindow = child;
  f.win.emit('message', { source: child, origin: f.win.location.origin, data: { wsMeetingRecordingRelay: true, reqId: 1, op: 'start' } });
  frame.remove(); f.observers.forEach(o => { if (!o.dead) o.fn(); });
  resolve({ token: 'late-frame' }); await flush();
  assert.deepEqual(f.calls[0], ['indicator-stop', 'late-frame']);
});

test('meeting CSS uses static tonal surfaces, one-line preview and no :has selectors', () => {
  const css = fs.readFileSync(path.join(__dirname, 'assets/dashboard-voice.css'), 'utf8');
  assert.doesNotMatch(css, /:has\s*\(/);
  const meeting = css.slice(css.indexOf('/* Meeting snapshots'));
  assert.doesNotMatch(meeting, /animation:|requestAnimationFrame/);
  assert.match(meeting, /text-overflow: ellipsis/);
  assert.match(meeting, /background: var\(--wb-card\)/);
  for (const locale of fs.readdirSync(path.join(__dirname, '../wsi18n/tables'))) {
    const table = JSON.parse(fs.readFileSync(path.join(__dirname, '../wsi18n/tables', locale), 'utf8'));
    for (const k of ['start', 'end', 'title', 'elapsed', 'turns', 'speakers', 'pause', 'resume', 'stop', 'listening', 'ended_elsewhere', 'unavailable', 'saturated', 'error']) {
      assert.ok(table['js.voice.meeting.' + k], locale + ':' + k);
      assert.ok(table['js.settings.title'], locale + ':settings');
    }
  }
});

test('framed transport relays start, capture heartbeat and stop to the top window', async () => {
  const host = fixture({ boot: false }), child = fixture({ boot: false });
  const origin = host.win.location.origin;
  const topProxy = { postMessage(data) { host.win.emit('message', { source: child.win, origin, data }); } };
  child.win.top = topProxy;
  child.win.postMessage = data => child.win.emit('message', { source: topProxy, origin, data });
  const frame = host.body.appendChild(new Element('iframe')); frame.contentWindow = child.win;
  const transport = child.win.WsVoiceMeeting.createIndicator(child.win, child.document);
  assert.equal((await transport.start()).token, 'native-token');
  await transport.heartbeat('native-token');
  await transport.stop('native-token');
  assert.deepEqual(host.calls, ['indicator-start', ['heartbeat', 'native-token'], ['indicator-stop', 'native-token']]);
  assert.equal(child.timers.size, 0);
  transport.destroy();
});

test('framed timeout still releases a late start token, and declared missing capability skips bridge', async () => {
  const child = fixture({ boot: false }), messages = [], origin = child.win.location.origin;
  child.win.top = { postMessage: data => messages.push(data) };
  const transport = child.win.WsVoiceMeeting.createIndicator(child.win, child.document);
  const started = transport.start(), reqId = messages[0].reqId;
  child.timers.values().next().value();
  assert.equal(await started, null);
  child.win.emit('message', { source: child.win.top, origin, data: {
    wsMeetingRecordingRelay: true, type: 'reply', op: 'start', reqId, result: { token: 'late-relay' }
  } });
  assert.equal(messages[1].op, 'stop'); assert.equal(messages[1].token, 'late-relay');
  transport.destroy();
  assert.equal(child.timers.size, 0);
  const absent = fixture();
  absent.win.WsDesktopCaps = { present: () => true, has: () => false };
  await start(absent);
  assert.equal(absent.calls.includes('indicator-start'), false);
  absent.win.emit('pagehide');
});

test('A Stop -> B Start -> A late ended snapshot cannot disconnect B', async () => {
  const f = fixture(); await start(f);
  const retired = f.options();
  f.find('voice-meeting-actions').children[1].emit('click'); await flush();
  await start(f);
  const current = f.options();
  assert.notEqual(current, retired);
  const overlay = f.find('voice-meeting');
  const indicatorStops = f.calls.filter(c => Array.isArray(c) && c[0] === 'indicator-stop').length;
  const heartbeats = f.calls.filter(c => Array.isArray(c) && c[0] === 'heartbeat').length;
  retired.onChange({ state: 'ended', error: 'ended-elsewhere' });
  retired.onHeartbeat();
  await flush();
  assert.equal(f.find('voice-meeting'), overlay);
  assert.equal(f.find('voice-meeting-notice'), undefined);
  assert.equal(f.composer.hasAttribute('data-ws-meeting-active'), true);
  assert.equal(f.input.inert, true);
  assert.equal(f.calls.filter(c => Array.isArray(c) && c[0] === 'indicator-stop').length, indicatorStops);
  assert.equal(f.calls.filter(c => Array.isArray(c) && c[0] === 'heartbeat').length, heartbeats);
  f.find('voice-meeting-actions').children[1].emit('click'); await flush();
  assert.equal(f.calls.filter(c => c === 'capture-stop').length, 2, 'B remains connected to its Stop action');
  assert.equal(f.input.inert, false);
});


test('Settings follows Meeting Minutes, closes before opening and works without PTT', async () => {
  const f = fixture();
  f.win.wsOpenSettings = (url, opener) => {
    assert.equal(f.find('voice-meeting-menu'), undefined);
    assert.equal(url, '/settings?section=voice');
    assert.equal(opener, f.mic);
    f.calls.push('settings');
  };
  f.mic.emit('contextmenu'); await flush();
  const menu = f.find('voice-meeting-menu');
  assert.deepEqual(menu.children.map(x => [x.textContent, x.getAttribute('role')]), [
    ['js.voice.meeting.start', 'menuitem'], ['js.settings.title', 'menuitem']
  ]);
  menu.children[1].emit('click');
  assert.deepEqual(f.calls, ['settings']);
});

test('Settings reuses PTT navigation including top-level and framed fallback', async () => {
  const ptt = readAssetSource('wsdashboard', 'dashboard-voice-ptt.js');
  const pages = fs.readFileSync(path.join(__dirname, 'pages.go'), 'utf8');
  assert.ok(pages.indexOf('"dashboard-voice-ptt.js"') < pages.indexOf('"dashboard-voice-meeting.js"'));
  for (const mode of ['shell', 'top', 'frame']) {
    const f = fixture();
    vm.runInNewContext(ptt, { window: f.win });
    if (mode === 'shell') f.win.wsOpenSettings = (url, opener) => {
      assert.equal(f.find('voice-meeting-menu'), undefined);
      assert.equal(opener, f.mic); f.calls.push(url);
    };
    if (mode === 'frame') f.win.parent = { postMessage: (msg, origin) => {
      assert.equal(msg.wsShell, 'nav');
      assert.equal(msg.href, f.win.location.origin + '/settings?section=voice');
      assert.equal(origin, f.win.location.origin); f.calls.push('frame');
    } };
    f.mic.emit('contextmenu'); await flush();
    f.find('voice-meeting-menu').children[1].emit('click');
    assert.equal(f.find('voice-meeting-menu'), undefined);
    if (mode === 'top') assert.equal(f.win.location.href, '/settings?section=voice');
    else assert.deepEqual(f.calls, [mode === 'shell' ? '/settings?section=voice' : 'frame']);
  }
});

test('menu arrows wrap, Home/End select endpoints and Escape restores focus', async () => {
  const f = fixture();
  f.mic.emit('contextmenu'); await flush();
  const items = f.find('voice-meeting-menu').children;
  assert.equal(f.document.activeElement, items[0]);
  for (const [key, expected] of [['ArrowDown', 1], ['ArrowDown', 0], ['ArrowUp', 1], ['Home', 0], ['End', 1]]) {
    const event = f.document.emit('keydown', { key, target: f.document.activeElement });
    assert.equal(event.defaultPrevented, true);
    assert.equal(f.document.activeElement, items[expected]);
  }
  f.document.emit('keydown', { key: 'Escape', target: items[1] });
  assert.equal(f.find('voice-meeting-menu'), undefined);
  assert.equal(f.document.activeElement, f.mic);
  await start(f);
  f.find('voice-meeting').emit('contextmenu'); await flush();
  f.document.emit('keydown', { key: 'Escape' });
  assert.equal(f.document.activeElement, f.find('voice-meeting-actions').children[0]);
});


test('meeting-only Settings preserves top-level and framed navigation without either helper', async () => {
  for (const framed of [false, true]) {
    const f = fixture();
    assert.equal(f.win.WsVoicePTT, undefined);
    assert.equal(f.win.wsOpenSettings, undefined);
    const messages = [];
    if (framed) f.win.parent = { postMessage: (msg, origin) => {
      assert.equal(f.find('voice-meeting-menu'), undefined);
      messages.push([msg.wsShell, msg.href, origin]);
    } };
    else f.win.parent = f.win;
    f.mic.emit('contextmenu'); await flush();
    f.find('voice-meeting-menu').children[1].emit('click');
    assert.equal(f.find('voice-meeting-menu'), undefined);
    if (framed) assert.deepEqual(messages, [['nav', f.win.location.origin + '/settings?section=voice', f.win.location.origin]]);
    else assert.equal(f.win.location.href, '/settings?section=voice');
  }
});

test('Tab dismisses the menu without preventing native focus traversal', async () => {
  for (const shiftKey of [false, true]) {
    const f = fixture();
    f.mic.emit('contextmenu'); await flush();
    const event = f.document.emit('keydown', { key: 'Tab', shiftKey, target: f.document.activeElement });
    assert.equal(f.find('voice-meeting-menu'), undefined);
    assert.equal(event.defaultPrevented, false);
    assert.equal(f.calls.length, 0);
  }
});
