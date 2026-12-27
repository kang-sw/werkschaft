// Runtime integration of the silence-chunked voice capture
// (window.WsVoiceChunker) with the classic composer and field voice fragments.
// Everything is driven by fakes: frames are pushed into a fake ScriptProcessor,
// uploads are deferred promises the test settles in order.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const assetsDir = path.join(__dirname, 'assets');
const chunkerPath = path.join(assetsDir, 'generated', 'voice-chunker-classic.mjs');
const voicePttJS = readAssetSource('wsdashboard', 'dashboard-voice-ptt.js');
const voiceJS = readAssetSource('wsdashboard', 'dashboard-voice.js');
const voiceFieldJS = fs.readFileSync(path.join(assetsDir, 'dashboard-voice-field.js'), 'utf8');

const chunkerBuilt = fs.existsSync(chunkerPath);
if (!chunkerBuilt && process.env.WS_REQUIRE_FRONTEND_BUILD === '1') {
  throw new Error(`${chunkerPath} is missing: run node agents-plugin-tool/frontend/build.mjs`);
}
const chunkerJS = chunkerBuilt ? fs.readFileSync(chunkerPath, 'utf8') : '';
const needsChunker = chunkerBuilt ? {} : { skip: 'voice-chunker-classic.mjs not built (node agents-plugin-tool/frontend/build.mjs)' };

class FakeElement {
  constructor(tag, id, cls) {
    this.nodeType = 1;
    this.tagName = String(tag || 'div').toUpperCase();
    this.id = id || '';
    this.className = cls || '';
    this.attrs = new Map();
    this.listeners = new Map();
    this.children = [];
    this.parentNode = null;
    this.style = {};
    this.hidden = false;
    this.disabled = false;
    this.type = '';
    this._text = '';
    this.value = '';
    this.selectionStart = 0;
    this.selectionEnd = 0;
    this.rangeEdits = 0;
    this.rect = { left: 100, top: 10, width: 400, height: 60 };
  }
  get childNodes() { return this.children; }
  get textContent() { return this._text; }
  set textContent(v) {
    this._text = String(v == null ? '' : v);
    if (this._text === '') this.children = [];
  }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(child) { child.parentNode = this; this.children.push(child); return child; }
  insertBefore(child, ref) {
    child.parentNode = this;
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx >= 0) this.children.splice(idx, 0, child);
    else this.children.push(child);
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) this.children.splice(idx, 1);
    child.parentNode = null;
    return child;
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  contains(node) { return node === this || this.children.some((c) => c.contains && c.contains(node)); }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }
  removeEventListener(type, fn) {
    const arr = this.listeners.get(type);
    if (!arr) return;
    const idx = arr.indexOf(fn);
    if (idx >= 0) arr.splice(idx, 1);
  }
  dispatchEvent(ev) {
    const type = typeof ev === 'string' ? ev : ev.type;
    for (const fn of (this.listeners.get(type) || []).slice()) fn(ev);
    return true;
  }
  click() { this.dispatchEvent({ type: 'click', preventDefault() {} }); }
  focus() {}
  getBoundingClientRect() { return this.rect; }
  setRangeText(replacement, start, end, selectMode) {
    const a = typeof start === 'number' ? start : this.selectionStart;
    const b = typeof end === 'number' ? end : this.selectionEnd;
    this.value = this.value.slice(0, a) + replacement + this.value.slice(b);
    if (selectMode === 'end') this.selectionStart = this.selectionEnd = a + replacement.length;
    this.rangeEdits++;
  }
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
  querySelector(sel) {
    const cls = sel.startsWith('.') ? sel.slice(1) : null;
    const walk = (node) => {
      for (const child of node.children) {
        if (cls && child.className.split(/\s+/).includes(cls)) return child;
        const nested = walk(child);
        if (nested) return nested;
      }
      return null;
    };
    return walk(this);
  }
}

class FakeFormData {
  constructor() { this.entries = []; }
  append(name, value, filename) { this.entries.push({ name, value, filename }); }
  get(name) { const hit = this.entries.find((e) => e.name === name); return hit ? hit.value : null; }
  getEntry(name) { return this.entries.find((e) => e.name === name) || null; }
}

class FakeEvent {
  constructor(type, init) { this.type = type; Object.assign(this, init || {}); }
}

const CAPS = {
  backends: [{ id: 'openai_api', kind: 'external', available: true, models: [{ id: 'gpt-4o-transcribe' }] }],
  selected: { backend: 'openai_api', model: 'gpt-4o-transcribe' },
  order: ['openai_api']
};

function makeServer(caps) {
  const uploads = [];
  const server = {
    caps: caps || CAPS,
    uploads,
    fetch(url, init) {
      if (url === '/api/voice/capabilities') return Promise.resolve({ ok: true, json: async () => server.caps });
      if (url !== '/api/voice/transcribe') return Promise.reject(new Error('unexpected url ' + url));
      return new Promise((resolve, reject) => {
        const form = init.body;
        const entry = form.getEntry('audio');
        const up = {
          audio: entry.value, filename: entry.filename, model: form.get('model'), backend: form.get('backend'),
          signal: init.signal, aborted: false, resolve, reject
        };
        if (init.signal) {
          init.signal.addEventListener('abort', () => {
            up.aborted = true;
            const err = new Error('aborted');
            err.name = 'AbortError';
            reject(err);
          });
        }
        uploads.push(up);
      });
    }
  };
  return server;
}

function ok(up, text) {
  up.resolve({ ok: true, status: 200, headers: { get: () => 'application/json' }, json: async () => ({ text }) });
}

function fail(up) {
  up.resolve({ ok: false, status: 502, headers: { get: () => 'application/json' }, json: async () => ({ code: 'upstream_error' }) });
}

// streamed(up) answers with an SSE body whose frames the test pushes one by one.
function streamed(up) {
  const enc = new TextEncoder();
  const queued = [];
  let waiter = null;
  let closed = false;
  const push = (item) => {
    if (waiter) { const w = waiter; waiter = null; w(item); } else queued.push(item);
  };
  const frame = (name, payload) => push({ done: false, value: enc.encode(`event: ${name}\ndata: ${JSON.stringify(payload)}\n\n`) });
  up.resolve({
    ok: true,
    status: 200,
    headers: { get: (k) => (k.toLowerCase() === 'content-type' ? 'text/event-stream' : '') },
    body: {
      getReader() {
        return {
          read() {
            if (queued.length) return Promise.resolve(queued.shift());
            if (closed) return Promise.resolve({ done: true, value: undefined });
            return new Promise((r) => { waiter = r; });
          },
          cancel() { closed = true; push({ done: true, value: undefined }); return Promise.resolve(); }
        };
      }
    }
  });
  return {
    delta(d) { frame('transcript.text.delta', { delta: d }); },
    done(text) { frame('transcript.text.done', { text }); closed = true; push({ done: true, value: undefined }); },
    error(code) { frame('error', { code: code || 'upstream_error' }); closed = true; push({ done: true, value: undefined }); }
  };
}

function makeMedia() {
  const tracks = [];
  const contexts = [];
  class FakeAudioContext {
    constructor() {
      this.sampleRate = 16000;
      this.destination = {};
      this.closed = false;
      this.processor = null;
      contexts.push(this);
    }
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
    createGain() { return { gain: { value: 1 }, connect() {}, disconnect() {} }; }
    createScriptProcessor() {
      this.processor = { onaudioprocess: null, connect() {}, disconnect() {} };
      return this.processor;
    }
    resume() { return Promise.resolve(); }
    close() { this.closed = true; return Promise.resolve(); }
  }
  class FakeMediaRecorder {
    static isTypeSupported(mime) { return mime === 'audio/webm;codecs=opus'; }
    constructor(stream, opts) { this.mimeType = (opts && opts.mimeType) || 'audio/webm'; this.state = 'inactive'; }
    start() { this.state = 'recording'; }
    stop() {
      this.state = 'inactive';
      if (this.ondataavailable) this.ondataavailable({ data: new Blob([new Uint8Array([1, 2, 3, 4])], { type: this.mimeType }) });
      if (this.onstop) this.onstop();
    }
  }
  return {
    tracks,
    contexts,
    AudioContext: FakeAudioContext,
    MediaRecorder: FakeMediaRecorder,
    mediaDevices: {
      getUserMedia() {
        const track = { stopped: false, stop() { this.stopped = true; } };
        tracks.push(track);
        return Promise.resolve({ getTracks() { return [track]; } });
      }
    }
  };
}

// feed pushes ms of 1 kHz speech-band tone (or silence when amp === 0) in 100 ms
// frames to the live ScriptProcessor; false once capture stopped listening.
function feed(media, amp, ms) {
  const ctx = media.contexts[media.contexts.length - 1];
  for (let t = 0; t < ms; t += 100) {
    const p = ctx && ctx.processor;
    if (!p || typeof p.onaudioprocess !== 'function') return false;
    const data = new Float32Array(1600);
    if (amp !== 0) {
      const peak = amp * Math.SQRT2;
      for (let i = 0; i < data.length; i++) {
        data[i] = peak * Math.sin((2 * Math.PI * 1000 * i) / 16000);
      }
    }
    p.onaudioprocess({ inputBuffer: { getChannelData: () => data } });
  }
  return true;
}
const speak = (media, ms) => feed(media, 0.2, ms);
const silence = (media, ms) => feed(media, 0, ms);
// One utterance: 300 ms of speech then the default 500 ms silence seals a chunk.
const utterance = (media) => speak(media, 300) && silence(media, 500);

async function settle() {
  for (let i = 0; i < 25; i++) await new Promise((r) => setImmediate(r));
}

function createEnv(o = {}) {
  const root = new FakeElement('html');
  const body = new FakeElement('body');
  const composer = new FakeElement('div', 'composer', 'composer');
  const field = new FakeElement('div', '', 'cfield');
  const ctext = new FakeElement('textarea', 'ctext');
  const editor = new FakeElement('div', '', 'wsc-editor');
  editor.setAttribute('contenteditable', 'true');
  ctext.wsc = { editor, anchor(pos) { return { x: 140 + pos * 4, top: 18, bottom: 36 }; } };
  const cap = new FakeElement('div', 'cvox-cap', 'cvox-cap');
  cap.hidden = true;
  field.appendChild(ctext);
  field.appendChild(cap);
  const btn = new FakeElement('button', 'cvox', 'cvox');
  btn.hidden = true;
  const csend = new FakeElement('button', 'csend', 'csend');
  composer.appendChild(field);
  composer.appendChild(btn);
  composer.appendChild(csend);

  const listenersOf = () => {
    const map = new Map();
    return {
      addEventListener(t, fn) { if (!map.has(t)) map.set(t, []); map.get(t).push(fn); },
      removeEventListener(t, fn) { const a = map.get(t); if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
      dispatchEvent(ev) { for (const fn of (map.get(ev.type) || []).slice()) fn(ev); return true; }
    };
  };
  const byId = { composer, ctext, csend, cvox: btn, 'cvox-cap': cap };
  const doc = Object.assign(listenersOf(), {
    hidden: false,
    documentElement: root,
    body,
    getElementById(id) { return byId[id] || null; },
    createElement(tag) { return new FakeElement(tag); }
  });
  const server = makeServer(o.caps);
  const media = makeMedia();
  const badge = [];
  const windowObj = Object.assign(listenersOf(), {
    document: doc,
    navigator: { mediaDevices: media.mediaDevices },
    wsT: (k) => k,
    innerWidth: 1024,
    innerHeight: 768,
    fetch: (url, init) => server.fetch(url, init),
    AudioContext: media.AudioContext,
    WsComposer: { setVoiceInput(v) { badge.push(v); } },
    __wsVoiceNativeNoAuto: true
  });
  windowObj.top = windowObj;

  const ctx = {
    window: windowObj, document: doc, navigator: windowObj.navigator, Blob, FormData: FakeFormData, Event: FakeEvent,
    TextDecoder, TextEncoder, AbortController, ArrayBuffer, DataView, Float32Array, Uint8Array, console, setTimeout, clearTimeout
  };
  vm.createContext(ctx);
  const liveGetById = doc.getElementById;
  if (o.local !== false) root.setAttribute('data-sysopen', '1');
  if (!o.autoAttach) doc.getElementById = () => null;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-frontend-capture.js'), ctx);
  if (o.chunker !== false && chunkerBuilt) vm.runInContext(chunkerJS, ctx);
  vm.runInContext(voicePttJS, ctx);
  vm.runInContext(voiceJS, ctx);
  if (o.field) vm.runInContext(voiceFieldJS, ctx);
  doc.getElementById = liveGetById;

  return { ctx, window: windowObj, doc, body, composer, ctext, editor, cap, btn, csend, server, media, badge };
}

async function attach(env, extra) {
  const handle = env.window.WsVoiceInput.attachComposer(Object.assign({
    document: env.doc, window: env.window, autoDiscover: false, fetch: env.window.fetch,
    mediaDevices: env.media.mediaDevices, AudioContext: env.media.AudioContext, MediaRecorder: null
  }, extra || {}));
  await handle.controller.refreshCapabilities();
  return handle;
}

function walk(node, out = []) {
  for (const child of node.children) { out.push(child); walk(child, out); }
  return out;
}
const voiceSpan = (editor) => walk(editor).find((n) => n.hasAttribute('data-voice-span')) || null;
const capActions = (cap) => walk(cap).filter((n) => n.hasAttribute('data-voice-action')).map((n) => n.getAttribute('data-voice-action'));
function clickAction(cap, action) {
  const b = walk(cap).find((n) => n.getAttribute('data-voice-action') === action);
  assert.ok(b, `capsule has a ${action} button`);
  b.click();
}

// startTake clicks the mic and waits for capture to run.
async function startTake(env, handle) {
  const before = env.media.contexts.length;
  env.btn.click();
  await settle();
  assert.equal(handle.controller.getState(), 'recording');
  assert.equal(env.media.contexts.length, before + 1, 'chunked capture opened one AudioContext');
}

// partialFailure: chunk 0 settles "Hello world.", chunk 1 streams a partial
// delta then fails, the user stops, and showError rolls the span back to
// settled text.
async function partialFailure(env, handle) {
  await startTake(env, handle);
  utterance(env.media);
  await settle();
  ok(env.server.uploads.at(-1), 'Hello world.');
  await settle();
  utterance(env.media);
  await settle();
  const s1 = streamed(env.server.uploads.at(-1));
  s1.delta('uncommitted...');
  await settle();
  assert.equal(voiceSpan(env.editor).textContent, 'Hello world. uncommitted...', 'chunk 1 partial enters the live span before failing');
  s1.error('upstream_error');
  await settle();
  env.btn.click();
  await settle();
  assert.equal(handle.controller.getState(), 'error');
  assert.equal(voiceSpan(env.editor).textContent, 'Hello world.', 'showError rolls uncommitted chunk 1 partial back to settled text');
}

test('a: chunks upload in order, stream into the live span and commit once', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await startTake(env, handle);
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), true);

  assert.ok(utterance(env.media));
  await settle();
  assert.equal(env.server.uploads.length, 1);
  const up0 = env.server.uploads[0];
  assert.equal(up0.model, 'gpt-4o-transcribe');
  assert.equal(up0.backend, 'openai_api');
  assert.equal(up0.filename, 'recording.wav');
  ok(up0, 'Hello world.');
  await settle();
  assert.equal(voiceSpan(env.editor).textContent, 'Hello world.');

  utterance(env.media);
  await settle();
  const s1 = streamed(env.server.uploads[1]);
  s1.delta('How');
  await settle();
  assert.equal(voiceSpan(env.editor).textContent, 'Hello world. How');
  s1.delta(' are you?');
  await settle();
  assert.equal(voiceSpan(env.editor).textContent, 'Hello world. How are you?');
  s1.done('How are you?');
  await settle();

  speak(env.media, 300);
  env.btn.click();
  await settle();
  assert.equal(handle.controller.getState(), 'transcribing');
  assert.equal(env.server.uploads.length, 3, 'stop flushes the speech tail as its own chunk');
  ok(env.server.uploads[2], 'Bye.');
  await settle();

  assert.equal(handle.controller.getState(), 'idle');
  assert.equal(env.ctext.value, 'Hello world. How are you? Bye.');
  assert.equal(env.ctext.rangeEdits, 1, 'one commit edit for the whole take');
  assert.deepEqual(env.badge, [true]);
  assert.equal(voiceSpan(env.editor), null);
  assert.equal(env.composer.getAttribute('data-voice-locked'), null);
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), false);
  assert.equal(env.media.tracks[0].stopped, true);
  assert.equal(env.media.contexts[0].closed, true);
});

test('b: a single utterance uploads once; quiet audio still uploads its raw take', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await startTake(env, handle);
  speak(env.media, 300);
  env.btn.click();
  await settle();
  assert.equal(env.server.uploads.length, 1);
  ok(env.server.uploads[0], 'Hi.');
  await settle();
  assert.equal(env.ctext.value, 'Hi.');

  env.btn.click();
  await settle();
  feed(env.media, 0.005, 500);
  env.btn.click();
  await settle();
  assert.equal(env.server.uploads.length, 2, 'below-threshold audio falls back to one raw chunk');
  ok(env.server.uploads[1], 'whisper');
  await settle();
  assert.equal(env.ctext.value, 'Hi. whisper');
});

test('c: capabilities default, clamp and forward the silence settings', async (t) => {
  for (const chunker of chunkerBuilt ? [true, false] : [false]) {
    await t.test(chunker ? 'with chunker' : 'without chunker', async () => {
      const env = createEnv({ chunker });
      const api = env.window.WsVoiceInput;
      const discover = async (extra) => {
        env.server.caps = Object.assign({}, CAPS, extra);
        return api.discoverCapabilities({ fetch: env.window.fetch });
      };
      let caps = await discover({});
      assert.equal(caps.silenceChunking, true);
      assert.equal(caps.silenceThresholdMs, 500);
      assert.equal((await discover({ silence_threshold_ms: 50 })).silenceThresholdMs, 200);
      assert.equal((await discover({ silence_threshold_ms: 99999 })).silenceThresholdMs, 3000);
      assert.equal((await discover({ silence_threshold_ms: '800' })).silenceThresholdMs, 800);
      caps = await discover({ silence_chunking: false, silence_threshold_ms: 1200 });
      assert.equal(caps.silenceChunking, false);
      assert.equal(caps.silenceThresholdMs, 1200);

      const seen = [];
      api.registerBackend({
        id: 'fake', kind: 'native', available: () => true,
        start(ctx) { seen.push({ silenceChunking: ctx.silenceChunking, silenceThresholdMs: ctx.silenceThresholdMs }); return Promise.resolve(); },
        stop() { return Promise.resolve({ text: '' }); },
        cancel() {}
      });
      const controller = api.createController({});
      controller.setCapabilities({ selected: 'fake', order: ['fake'], silenceChunking: false, silenceThresholdMs: 1200 });
      await controller.start();
      controller.cancel();
      controller.setCapabilities({ selected: 'fake', order: ['fake'], silence_threshold_ms: 50 });
      await controller.start();
      controller.cancel();
      assert.deepEqual(seen, [{ silenceChunking: false, silenceThresholdMs: 1200 }, { silenceChunking: true, silenceThresholdMs: 200 }]);
    });
  }
});

test('d: a failure after a settled chunk keeps the span and offers resend, keep settled and dismiss', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await partialFailure(env, handle);
  assert.equal(env.cap.hidden, false);
  assert.equal(env.cap.getAttribute('data-state'), 'error');
  assert.deepEqual(capActions(env.cap), ['resend', 'keep-settled', 'dismiss']);
  const span = voiceSpan(env.editor);
  assert.ok(span, 'live span survives the partial failure');
  assert.equal(span.getAttribute('data-voice-span'), 'error');
  assert.equal(span.textContent, 'Hello world.');
  assert.equal(handle.controller.canKeepSettled(), true);
  assert.equal(handle.controller.getSettledText(), 'Hello world.');
  assert.equal(env.composer.getAttribute('data-voice-locked'), null, 'the error banner does not lock the composer');
});

test('e: a failure with nothing settled offers resend and dismiss only, without a span', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await startTake(env, handle);
  utterance(env.media);
  await settle();
  fail(env.server.uploads[0]);
  await settle();
  env.btn.click();
  await settle();
  assert.equal(handle.controller.getState(), 'error');
  assert.deepEqual(capActions(env.cap), ['resend', 'dismiss']);
  assert.equal(voiceSpan(env.editor), null);
  assert.equal(handle.controller.canKeepSettled(), false);
});

test('f: resend re-uploads the same failed chunk only and commits the whole take', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await partialFailure(env, handle);
  clickAction(env.cap, 'resend');
  await settle();
  assert.equal(handle.controller.getState(), 'transcribing');
  assert.equal(env.server.uploads.length, 3, 'settled chunk 0 is not uploaded again');
  assert.equal(env.server.uploads[2].audio, env.server.uploads[1].audio, 'the failed chunk blob is re-sent as is');
  assert.equal(voiceSpan(env.editor).getAttribute('data-voice-span'), 'refining');
  ok(env.server.uploads[2], 'How are you?');
  await settle();
  assert.equal(handle.controller.getState(), 'idle');
  assert.equal(env.ctext.value, 'Hello world. How are you?');
  assert.deepEqual(env.badge, [true]);
  assert.equal(voiceSpan(env.editor), null);
});

test('g: keep settled commits the settled text without another upload', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await partialFailure(env, handle);
  clickAction(env.cap, 'keep-settled');
  await settle();
  assert.equal(handle.controller.getState(), 'idle');
  assert.equal(env.ctext.value, 'Hello world.');
  assert.equal(env.server.uploads.length, 2);
  assert.deepEqual(env.badge, [true]);
  assert.equal(voiceSpan(env.editor), null);
  assert.equal(env.cap.hidden, true);
  assert.equal(handle.controller.canKeepSettled(), false);
  assert.equal(handle.controller.canRetry(), false);
});

test('h: dismiss drops the whole take', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env);
  await partialFailure(env, handle);
  clickAction(env.cap, 'dismiss');
  await settle();
  assert.equal(handle.controller.getState(), 'idle');
  assert.equal(env.ctext.value, '');
  assert.equal(voiceSpan(env.editor), null);
  assert.equal(env.cap.hidden, true);
  assert.deepEqual(env.badge, []);
  assert.equal(handle.controller.canKeepSettled(), false);
  assert.equal(handle.controller.canRetry(), false);
  assert.equal(env.server.uploads.length, 2);
});

test('i: a saturated queue stops the mic, shows the notice and commits once drained', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env, { chunkTuning: { maxChunks: 2 } });
  await startTake(env, handle);
  utterance(env.media);
  await settle();
  utterance(env.media);
  await settle();
  assert.equal(handle.controller.getState(), 'transcribing');
  assert.equal(env.cap.getAttribute('data-state'), 'saturated');
  assert.equal(env.cap.querySelector('.cvox-text').textContent, 'js.voice.queue_saturated');
  assert.deepEqual(capActions(env.cap), ['cancel']);
  assert.equal(voiceSpan(env.editor).getAttribute('data-voice-span'), 'refining');
  assert.equal(env.media.tracks[0].stopped, true, 'saturation stops the microphone');
  assert.equal(env.media.contexts[0].closed, true);
  assert.equal(feed(env.media, 0.2, 100), false, 'no frame is captured after saturation');
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');

  ok(env.server.uploads[0], 'One.');
  await settle();
  assert.equal(env.cap.getAttribute('data-state'), 'saturated', 'the notice stays while chunks drain');
  assert.equal(voiceSpan(env.editor).textContent, 'One.');
  ok(env.server.uploads[1], 'Two.');
  await settle();
  assert.equal(handle.controller.getState(), 'idle');
  assert.equal(env.ctext.value, 'One. Two.');
  assert.equal(env.server.uploads.length, 2);
  assert.deepEqual(env.badge, [true]);
  assert.equal(env.cap.hidden, true);
});

test('j: a saturated drain that fails falls into the partial-failure banner', needsChunker, async () => {
  const env = createEnv();
  const handle = await attach(env, { chunkTuning: { maxChunks: 2 } });
  await startTake(env, handle);
  utterance(env.media);
  await settle();
  utterance(env.media);
  await settle();
  ok(env.server.uploads[0], 'One.');
  await settle();
  fail(env.server.uploads[1]);
  await settle();
  assert.equal(handle.controller.getState(), 'error');
  assert.deepEqual(capActions(env.cap), ['resend', 'keep-settled', 'dismiss']);
  const span = voiceSpan(env.editor);
  assert.equal(span.getAttribute('data-voice-span'), 'error');
  assert.equal(span.textContent, 'One.');
});

test('k: Escape, hidden page, pagehide and resetSession abort the in-flight chunk', needsChunker, async (t) => {
  const triggers = {
    escape: (env) => env.doc.dispatchEvent({ type: 'keydown', key: 'Escape', preventDefault() {} }),
    visibilitychange: (env) => { env.doc.hidden = true; env.doc.dispatchEvent({ type: 'visibilitychange' }); },
    pagehide: (env) => env.window.dispatchEvent({ type: 'pagehide' }),
    resetSession: (env) => env.window.WsVoiceInput.resetSession()
  };
  for (const [name, trigger] of Object.entries(triggers)) {
    await t.test(name, async () => {
      const auto = name === 'resetSession';
      const env = createEnv({ autoAttach: auto });
      let state;
      if (auto) {
        await settle();
        state = () => env.btn.getAttribute('data-state');
        env.btn.click();
        await settle();
        assert.equal(state(), 'recording');
      } else {
        const handle = await attach(env);
        state = () => handle.controller.getState();
        await startTake(env, handle);
      }
      utterance(env.media);
      await settle();
      const up = env.server.uploads[0];
      assert.ok(up && !up.aborted);
      trigger(env);
      await settle();
      assert.equal(up.aborted, true, 'in-flight chunk upload aborted');
      assert.notEqual(state(), 'recording');
      assert.notEqual(state(), 'transcribing');
      assert.equal(env.media.tracks[0].stopped, true);
      assert.equal(env.media.contexts[0].closed, true);
      assert.equal(voiceSpan(env.editor), null);
      assert.equal(env.cap.hidden, true);
      assert.equal(feed(env.media, 0.2, 800), false, 'later frames are ignored');
      await settle();
      assert.equal(env.server.uploads.length, 1);
      assert.equal(env.ctext.value, '');
      assert.deepEqual(env.badge, []);
      assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), false);
    });
  }
});

test('l: chunking off, or no chunker loaded, keeps single-shot recorder upload', async (t) => {
  const cases = [['silence_chunking false', { caps: Object.assign({}, CAPS, { silence_chunking: false }) }], ['chunker absent', { chunker: false }]];
  for (const [name, o] of cases) {
    await t.test(name, async () => {
      const env = createEnv(o);
      const handle = await attach(env, { MediaRecorder: env.media.MediaRecorder });
      env.btn.click();
      await settle();
      assert.equal(handle.controller.getState(), 'recording');
      env.btn.click();
      await settle();
      assert.equal(env.server.uploads.length, 1);
      assert.equal(env.server.uploads[0].filename, 'recording.webm');
      assert.equal(env.media.contexts.length, 0);
      ok(env.server.uploads[0], 'single shot');
      await settle();
      assert.equal(env.ctext.value, 'single shot');
      assert.deepEqual(env.badge, [true]);
    });
  }
});

test('m: a native backend never touches the chunker', needsChunker, async () => {
  const env = createEnv({ caps: { backends: [], selected: { backend: 'native' }, order: ['native'] } });
  let partial = null;
  env.window.WsVoiceInput.registerBackend({
    id: 'native', kind: 'native', available: () => true,
    onPartial(cb) { partial = cb; },
    start() { return Promise.resolve(); },
    stop() { return Promise.resolve({ text: 'native words' }); },
    cancel() {}
  });
  const handle = await attach(env);
  env.btn.click();
  await settle();
  assert.equal(handle.controller.getState(), 'recording');
  partial('native');
  assert.equal(voiceSpan(env.editor).textContent, 'native');
  env.btn.click();
  await settle();
  assert.equal(env.ctext.value, 'native words');
  assert.equal(env.server.uploads.length, 0);
  assert.equal(env.media.contexts.length, 0);
  assert.deepEqual(env.badge, [true]);
});

test('n: a field keeps its settled text without the composer badge', needsChunker, async () => {
  const env = createEnv({ field: true });
  const el = new FakeElement('textarea');
  const editor = new FakeElement('div', '', 'wsc-editor');
  el.ownerDocument = env.doc;
  el.wsc = { editor };
  const fieldHandle = env.window.WsVoiceInput.attachField(el);
  assert.ok(fieldHandle);
  await settle();
  fieldHandle.toggle();
  await settle();
  assert.equal(fieldHandle.isLive(), true);
  assert.equal(el.getAttribute('data-voice-locked'), '1');
  utterance(env.media);
  await settle();
  ok(env.server.uploads[0], 'Hello world.');
  await settle();
  utterance(env.media);
  await settle();
  fail(env.server.uploads[1]);
  await settle();
  fieldHandle.toggle();
  await settle();

  const cap = env.body.children.find((n) => n.className === 'cvox-cap');
  assert.ok(cap, 'floating field capsule');
  assert.equal(cap.getAttribute('data-state'), 'error');
  assert.deepEqual(capActions(cap), ['resend', 'keep-settled', 'dismiss']);
  assert.equal(voiceSpan(editor).textContent, 'Hello world.');
  clickAction(cap, 'keep-settled');
  await settle();
  assert.equal(el.value, 'Hello world.');
  assert.equal(el.getAttribute('data-voice-locked'), null);
  assert.equal(voiceSpan(editor), null);
  assert.deepEqual(env.badge, [], 'fields never mark the composer as voice input');
  assert.equal(env.server.uploads.length, 2);
});

test('o: stale composer error capsule cannot abort, steal settled text from, or dismiss a live field take', needsChunker, async () => {
  const env = createEnv({ field: true });
  const composerHandle = await attach(env);
  const el = new FakeElement('textarea');
  const editor = new FakeElement('div', '', 'wsc-editor');
  el.ownerDocument = env.doc;
  el.wsc = { editor };
  const fieldHandle = env.window.WsVoiceInput.attachField(el);
  await settle();
  const hub = env.doc.__wsVoiceFieldHub;
  assert.equal(composerHandle.controller.getResolvedBackend(), hub.controller.getResolvedBackend(), 'composer and field share singleton external backend');

  // 1) Composer fails after chunk 0, leaving its error capsule visible and lock released.
  await partialFailure(env, composerHandle);
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), false);
  assert.deepEqual(capActions(env.cap), ['resend', 'keep-settled', 'dismiss']);

  // 2) Field starts recording on the same shared external backend and settles chunk 0.
  fieldHandle.toggle();
  await settle();
  assert.equal(fieldHandle.isLive(), true);
  assert.equal(el.getAttribute('data-voice-locked'), '1');
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), true);
  utterance(env.media);
  await settle();
  ok(env.server.uploads[2], 'Field note.');
  await settle();
  assert.equal(voiceSpan(editor).textContent, 'Field note.');

  // 3) Composer's ownership checks reject the field's session; clicking keep-settled/resend/dismiss never disrupts the field.
  assert.equal(composerHandle.controller.canKeepSettled(), false);
  assert.equal(composerHandle.controller.getSettledText(), '');
  assert.equal(composerHandle.controller.canRetry(), false);

  clickAction(env.cap, 'keep-settled');
  await settle();
  assert.equal(env.ctext.value, '', 'composer must not steal field settled text');
  assert.deepEqual(env.badge, [], 'composer badge stays unset');
  assert.equal(fieldHandle.isLive(), true, 'field stays recording after stale keep-settled');
  assert.equal(env.media.tracks[1].stopped, false, 'field mic track stays live');
  assert.equal(el.getAttribute('data-voice-locked'), '1');

  clickAction(env.cap, 'resend');
  await settle();
  assert.equal(env.server.uploads.length, 3, 'stale composer resend triggers no upload');
  assert.equal(fieldHandle.isLive(), true);

  clickAction(env.cap, 'dismiss');
  await settle();
  assert.equal(composerHandle.controller.getState(), 'idle');
  assert.equal(env.cap.hidden, true, 'composer dismiss still closes its own stale capsule');
  assert.equal(fieldHandle.isLive(), true, 'composer dismiss must not abort field live session');
  assert.equal(env.media.tracks[1].stopped, false, 'field mic stays live after composer dismiss');
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), true);

  // 4) Field finishes normally, commits into its own textarea, and releases the lock.
  fieldHandle.toggle();
  await settle();
  assert.equal(fieldHandle.isLive(), false);
  assert.equal(el.value, 'Field note.');
  assert.equal(el.getAttribute('data-voice-locked'), null);
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), false);
  assert.equal(env.ctext.value, '');

  // 5) Even when composer owns its own external session, keepSettled honors lockBusy() if another controller holds the lock on another backend.
  await partialFailure(env, composerHandle);
  assert.equal(composerHandle.controller.canKeepSettled(), true);
  env.window.WsVoiceInput.registerBackend({
    id: 'other', kind: 'native', available: () => true,
    start() { return Promise.resolve(); },
    stop() { return Promise.resolve({ text: 'other' }); },
    cancel() {}
  });
  const otherCtrl = env.window.WsVoiceInput.createController({});
  otherCtrl.setCapabilities({ selected: 'other', order: ['other'] });
  await otherCtrl.start();
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), true);
  const kept = await composerHandle.controller.keepSettled();
  assert.equal(kept, null, 'keepSettled refuses while another controller holds the recorder lock');
  assert.equal(env.ctext.value, '');
  assert.equal(otherCtrl.getState(), 'recording');
  otherCtrl.cancel();
  assert.equal(env.window.WsVoiceInput.hasActiveRecorderLock(), false);
});

test('p: secondary field saturation and multi-field hub.active ownership', needsChunker, async () => {
  const env = createEnv({ field: true });
  const makeField = () => {
    const el = new FakeElement('textarea');
    const editor = new FakeElement('div', '', 'wsc-editor');
    el.ownerDocument = env.doc;
    el.wsc = { editor };
    return { el, editor, handle: env.window.WsVoiceInput.attachField(el) };
  };
  const fieldA = makeField();
  const fieldB = makeField();
  await settle();
  // Install external backend with small maxChunks to exercise field saturation.
  env.window.WsVoiceInput.registerBackend(env.window.WsVoiceInput.createExternalBackend(CAPS.backends[0], {
    fetch: env.window.fetch, mediaDevices: env.media.mediaDevices, AudioContext: env.media.AudioContext, MediaRecorder: null,
    chunkTuning: { maxChunks: 2 }
  }));
  const hub = env.doc.__wsVoiceFieldHub;

  // 1) Saturation on fieldA stops mic, shows saturated notice, and commits into fieldA on drain.
  fieldA.handle.toggle();
  await settle();
  assert.equal(hub.active.el, fieldA.el);
  utterance(env.media);
  await settle();
  utterance(env.media);
  await settle();
  const capA = hub.fields[0].cap;
  assert.equal(hub.controller.getState(), 'transcribing');
  assert.equal(capA.getAttribute('data-state'), 'saturated');
  assert.equal(capA.querySelector('.cvox-text').textContent, 'js.voice.queue_saturated');
  assert.equal(voiceSpan(fieldA.editor).getAttribute('data-voice-span'), 'refining');
  assert.equal(env.media.tracks[0].stopped, true, 'field saturation stops the mic');
  assert.equal(fieldA.el.getAttribute('data-voice-locked'), '1');
  ok(env.server.uploads[0], 'One.');
  await settle();
  ok(env.server.uploads[1], 'Two.');
  await settle();
  assert.equal(fieldA.el.value, 'One. Two.');
  assert.equal(fieldA.el.getAttribute('data-voice-locked'), null);
  assert.equal(capA.hidden, true);
  assert.deepEqual(env.badge, []);

  // 2) Multi-field hub.active ownership: fieldA fails with settled text, fieldB takes over.
  fieldA.handle.toggle();
  await settle();
  utterance(env.media);
  await settle();
  ok(env.server.uploads[2], 'Alpha.');
  await settle();
  utterance(env.media);
  await settle();
  fail(env.server.uploads[3]);
  await settle();
  fieldA.handle.toggle();
  await settle();
  assert.equal(hub.controller.getState(), 'error');
  assert.equal(capA.getAttribute('data-state'), 'error');
  // Retain fieldA's stale action buttons before fieldB resets fieldA's capsule.
  const staleKeepA = walk(capA).find((n) => n.getAttribute('data-voice-action') === 'keep-settled');
  const staleRetryA = walk(capA).find((n) => n.getAttribute('data-voice-action') === 'resend');
  assert.ok(staleKeepA && staleRetryA);

  fieldB.handle.toggle();
  await settle();
  assert.equal(hub.active.el, fieldB.el, 'hub.active switched to fieldB');
  assert.equal(capA.hidden, true, 'starting fieldB resets fieldA error capsule');
  assert.equal(voiceSpan(fieldA.editor), null);
  utterance(env.media);
  await settle();
  ok(env.server.uploads[4], 'Beta.');
  await settle();
  utterance(env.media);
  await settle();
  fail(env.server.uploads[5]);
  await settle();
  fieldB.handle.toggle();
  await settle();
  const capB = hub.fields[1].cap;
  assert.equal(hub.controller.getState(), 'error');
  assert.equal(capB.getAttribute('data-state'), 'error');

  // Stale actions on fieldA are rejected by hub.active === field ownership guard.
  staleKeepA.click();
  staleRetryA.click();
  await settle();
  assert.equal(fieldA.el.value, 'One. Two.', 'fieldA stale keep-settled did not steal fieldB text');
  assert.equal(fieldB.el.value, '');
  assert.equal(env.server.uploads.length, 6, 'fieldA stale retry triggered no upload');

  // fieldB keeps its own settled text cleanly.
  clickAction(capB, 'keep-settled');
  await settle();
  assert.equal(fieldB.el.value, 'Beta.');
  assert.equal(fieldA.el.value, 'One. Two.');
  assert.equal(capB.hidden, true);
  assert.deepEqual(env.badge, []);
});
