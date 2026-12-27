const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const assetsDir = path.join(__dirname, 'assets');
const voicePttJS = readAssetSource('wsdashboard', 'dashboard-voice-ptt.js');
const voiceJS = readAssetSource('wsdashboard', 'dashboard-voice.js');
const voiceNativeJS = readAssetSource('wsdashboard', 'dashboard-voice-native.js');
const deliveryJS = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');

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
    this.title = '';
    this.type = '';
    this._text = '';
    this.value = '';
    this.selectionStart = 0;
    this.selectionEnd = 0;
    this.focused = false;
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
  appendChild(child) {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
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
  remove() {
    if (this.parentNode) this.parentNode.removeChild(this);
  }
  contains(node) {
    if (node === this) return true;
    for (const child of this.children) {
      if (child === node || (typeof child.contains === 'function' && child.contains(node))) return true;
    }
    return false;
  }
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
    const arr = (this.listeners.get(type) || []).slice();
    for (const fn of arr) fn(ev);
    return true;
  }
  click() {
    this.dispatchEvent({ type: 'click', preventDefault() {} });
  }
  focus() { this.focused = true; }
  getBoundingClientRect() { return this.rect; }
  setRangeText(replacement, start, end, selectMode) {
    const a = typeof start === 'number' ? start : this.selectionStart;
    const b = typeof end === 'number' ? end : this.selectionEnd;
    this.value = this.value.slice(0, a) + replacement + this.value.slice(b);
    if (selectMode === 'end') {
      this.selectionStart = this.selectionEnd = a + replacement.length;
    }
    this.lastSetRangeText = { replacement, start: a, end: b, selectMode };
  }
  setSelectionRange(a, b) {
    this.selectionStart = a;
    this.selectionEnd = b;
  }
  querySelector(sel) {
    const matches = (el) => {
      if (sel.startsWith('.')) {
        const cls = sel.slice(1);
        return el.className.split(/\s+/).includes(cls);
      }
      const attrMatch = sel.match(/^\[([^=\]]+)="([^"]*)"\]$/);
      if (attrMatch) return el.getAttribute(attrMatch[1]) === attrMatch[2];
      const attrPresence = sel.match(/^\[([^=\]]+)\]$/);
      if (attrPresence) return el.hasAttribute(attrPresence[1]);
      return false;
    };
    const walk = (node) => {
      for (const child of node.children) {
        if (matches(child)) return child;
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
  get(name) { const hit = this.entries.find(e => e.name === name); return hit ? hit.value : null; }
  getEntry(name) { return this.entries.find(e => e.name === name) || null; }
}

class FakeEvent {
  constructor(type, init) { this.type = type; Object.assign(this, init || {}); }
}

function createEnv(sharedTop) {
  const root = new FakeElement('html');
  root.setAttribute('data-sysopen', '1');
  const composer = new FakeElement('div', 'composer', 'composer');
  const field = new FakeElement('div', '', 'cfield');
  const ctext = new FakeElement('textarea', 'ctext');
  const editor = new FakeElement('div', '', 'wsc-editor');
  editor.setAttribute('contenteditable', 'true');
  ctext.wsc = {
    editor,
    anchor(pos) { return { x: 140 + pos * 4, top: 18, bottom: 36 }; }
  };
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

  const docListeners = new Map();
  const winListeners = new Map();
  const doc = {
    hidden: false,
    documentElement: root,
    getElementById(id) {
      if (id === 'composer') return composer;
      if (id === 'ctext') return ctext;
      if (id === 'csend') return csend;
      if (id === 'cvox') return btn;
      if (id === 'cvox-cap') return cap;
      return null;
    },
    createElement(tag) { return new FakeElement(tag); },
    addEventListener(t, fn) {
      if (!docListeners.has(t)) docListeners.set(t, []);
      docListeners.get(t).push(fn);
    },
    removeEventListener(t, fn) {
      const a = docListeners.get(t);
      if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); }
    },
    dispatchEvent(ev) {
      const t = typeof ev === 'string' ? ev : ev.type;
      for (const fn of (docListeners.get(t) || []).slice()) fn(ev);
    }
  };

  const windowObj = {
    document: doc,
    navigator: {},
    wsT: (k) => k,
    addEventListener(t, fn) {
      if (!winListeners.has(t)) winListeners.set(t, []);
      winListeners.get(t).push(fn);
    },
    removeEventListener(t, fn) {
      const a = winListeners.get(t);
      if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); }
    },
    dispatchEvent(ev) {
      const t = typeof ev === 'string' ? ev : ev.type;
      for (const fn of (winListeners.get(t) || []).slice()) fn(ev);
    }
  };
  windowObj.top = sharedTop || windowObj;

  const ctx = {
    window: windowObj,
    document: doc,
    navigator: windowObj.navigator,
    Blob,
    FormData: FakeFormData,
    Event: FakeEvent,
    TextDecoder,
    TextEncoder,
    AbortController,
    ArrayBuffer,
    DataView,
    Float32Array,
    Uint8Array,
    Promise,
    Error,
    Math,
    JSON,
    Object,
    String,
    Array,
    console,
    setTimeout,
    clearTimeout
  };
  vm.createContext(ctx);
  // Prevent auto-attach before test configures mocks by returning null during initial script eval.
  const origGetById = doc.getElementById;
  doc.getElementById = () => null;
  windowObj.__wsVoiceNativeNoAuto = true;
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-frontend-capture.js'), ctx);
  vm.runInContext(voicePttJS, ctx);
  vm.runInContext(voiceJS, ctx);
  vm.runInContext(voiceNativeJS, ctx);
  doc.getElementById = origGetById;

  return { ctx, window: windowObj, doc, root, composer, field, ctext, editor, cap, btn, csend };
}

function makeFakeMedia(supportedMime = 'audio/webm;codecs=opus') {
  const tracks = [];
  let gumCalls = 0;
  let lastRecorder = null;
  const mediaDevices = {
    getUserMedia(constraints) {
      gumCalls++;
      const track = { stopped: false, stop() { this.stopped = true; } };
      tracks.push(track);
      return Promise.resolve({ constraints, getTracks() { return [track]; } });
    }
  };
  class FakeMediaRecorder {
    static isTypeSupported(mime) { return mime === supportedMime; }
    constructor(stream, opts) {
      this.stream = stream;
      this.mimeType = (opts && opts.mimeType) || supportedMime;
      this.state = 'inactive';
      lastRecorder = this;
    }
    start() { this.state = 'recording'; }
    stop() {
      this.state = 'inactive';
      if (this.ondataavailable) {
        this.ondataavailable({ data: new Blob([new Uint8Array([1, 2, 3, 4])], { type: this.mimeType }) });
      }
      if (this.onstop) this.onstop();
    }
  }
  return {
    mediaDevices,
    MediaRecorder: FakeMediaRecorder,
    get gumCalls() { return gumCalls; },
    get tracks() { return tracks; },
    get lastRecorder() { return lastRecorder; }
  };
}

function makeSSEResponse(chunks) {
  const enc = new TextEncoder();
  let idx = 0;
  return {
    ok: true,
    status: 200,
    headers: { get(k) { return k.toLowerCase() === 'content-type' ? 'text/event-stream' : ''; } },
    body: {
      getReader() {
        return {
          read() {
            if (idx >= chunks.length) return Promise.resolve({ done: true, value: undefined });
            const value = enc.encode(chunks[idx++]);
            return Promise.resolve({ done: false, value });
          },
          cancel() { idx = chunks.length; return Promise.resolve(); }
        };
      }
    }
  };
}

const flush = () => new Promise(r => setImmediate(r));

test('mic button stays hidden when ineligible, shows unconfigured when eligible without usable backend, and activates once usable', async () => {
  const env = createEnv();
  let capOk = false;
  let capResponse = { backends: [], selected: null };
  const fakeFetch = async (url) => {
    assert.equal(url, '/api/voice/capabilities');
    return { ok: capOk, json: async () => capResponse };
  };

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    autoDiscover: false
  });

  await handle.controller.refreshCapabilities();
  assert.equal(env.btn.hidden, true, 'hidden when capabilities request is rejected (non-local / 404)');

  capOk = true;
  await handle.controller.refreshCapabilities();
  assert.equal(env.btn.hidden, false, 'visible when eligible even with no backends');
  assert.equal(env.btn.getAttribute('data-state'), 'unconfigured');

  capResponse = {
    backends: [{ id: 'openai_api', kind: 'external', label: 'OpenAI Platform', available: false }],
    selected: null
  };
  await handle.controller.refreshCapabilities();
  assert.equal(env.btn.hidden, false, 'visible as unconfigured when selected backend is unavailable');
  assert.equal(env.btn.getAttribute('data-state'), 'unconfigured');

  capResponse = {
    backends: [{ id: 'openai_api', kind: 'external', label: 'OpenAI Platform', available: false }],
    selected: { backend: 'openai_api', model: 'gpt-transcribe' }
  };
  await handle.controller.refreshCapabilities();
  assert.equal(env.btn.hidden, false, 'visible as unconfigured when selected object names an unavailable backend');
  assert.equal(env.btn.getAttribute('data-state'), 'unconfigured');

  capResponse = {
    backends: [{ id: 'openai_api', kind: 'external', label: 'OpenAI Platform', available: true, models: [{ id: 'gpt-transcribe', streaming: true, language_field: 'languages' }] }],
    selected: { backend: 'openai_api', model: 'gpt-transcribe', language: 'en' }
  };
  await handle.controller.refreshCapabilities();
  assert.equal(env.btn.hidden, false, 'visible once selected object names a usable backend');
  assert.equal(env.btn.getAttribute('data-state'), null, 'clears unconfigured state once usable');
  handle.destroy();
});

test('common WsVoiceInput interface accepts pluggable native backends identically to external backends', async () => {
  const env = createEnv();
  env.ctext.value = 'hi !';
  env.ctext.selectionStart = 3;
  env.ctext.selectionEnd = 3;

  let emitPartial = null;
  let started = false;
  env.window.WsVoiceInput.registerBackend({
    id: 'apple-speech',
    label: 'Apple Speech',
    kind: 'native',
    available: () => true,
    onPartial: (cb) => { emitPartial = cb; },
    start: () => { started = true; return Promise.resolve(); },
    stop: () => Promise.resolve({ text: 'world' }),
    cancel: () => {}
  });

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    autoDiscover: false
  });
  handle.controller.setCapabilities({ selected: 'apple-speech', backends: [] });
  assert.equal(env.btn.hidden, false);

  env.btn.click();
  assert.equal(started, true);
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');
  emitPartial('wor');
  const liveSpan = env.editor.querySelector('[data-voice-span]');
  assert.ok(liveSpan, 'inline [data-voice-span] rendered inside WsCapsules editor');
  assert.equal(liveSpan.textContent, 'wor');
  assert.equal(env.ctext.value, 'hi !', 'interim partial must not touch composer text');

  env.btn.click();
  await flush();
  assert.equal(env.ctext.value, 'hi world!');
  assert.equal(env.composer.hasAttribute('data-voice-locked'), false);
  assert.equal(env.editor.querySelector('[data-voice-span]'), null);
  assert.equal(env.cap.hidden, true);
  handle.destroy();
});

test('push-to-talk calls getUserMedia synchronously, streams SSE preview in inline span, and inserts final text via setRangeText', async () => {
  const env = createEnv();
  const media = makeFakeMedia('audio/webm;codecs=opus');
  env.ctext.value = 'prefix suffix';
  env.ctext.selectionStart = 7;
  env.ctext.selectionEnd = 7;

  let inputEvents = 0;
  env.ctext.addEventListener('input', () => { inputEvents++; });

  let resolveSecondChunk;
  const secondChunkGate = new Promise(r => { resolveSecondChunk = r; });
  let uploadCount = 0;
  let lastForm = null;

  const fakeFetch = async (url, init) => {
    if (url === '/api/voice/capabilities') {
      return {
        ok: true,
        json: async () => ({
          backends: [{ id: 'openai_api', kind: 'external', label: 'OpenAI Platform', available: true, models: [{ id: 'gpt-4o-mini-transcribe', streaming: true, language_field: 'language' }] }],
          selected: { backend: 'openai_api', model: 'gpt-4o-mini-transcribe', language: 'en' }
        })
      };
    }
    assert.equal(url, '/api/voice/transcribe');
    uploadCount++;
    lastForm = init.body;
    const enc = new TextEncoder();
    const frames = [
      'event: transcript.text.delta\ndata: {"type":"transcript.text.delta","delta":"hello "}\n\n',
      'event: transcript.text.delta\ndata: {"type":"transcript.text.delta","delta":"voice"}\n\n',
      'data: [DONE]\n\n',
      'event: transcript.text.done\ndata: {"type":"transcript.text.done","text":"hello voice!"}\n\n'
    ];
    let i = 0;
    return {
      ok: true,
      status: 200,
      headers: { get(k) { return k.toLowerCase() === 'content-type' ? 'text/event-stream' : ''; } },
      body: {
        getReader() {
          return {
            async read() {
              if (i === 1) await secondChunkGate;
              if (i >= frames.length) return { done: true, value: undefined };
              return { done: false, value: enc.encode(frames[i++]) };
            },
            cancel() { i = frames.length; return Promise.resolve(); }
          };
        }
      }
    };
  };

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    mediaDevices: media.mediaDevices,
    MediaRecorder: media.MediaRecorder,
    autoDiscover: false
  });
  await handle.controller.refreshCapabilities();

  // Synchronous getUserMedia inside click gesture (no awaits before click returns).
  env.btn.click();
  assert.equal(media.gumCalls, 1, 'getUserMedia must fire synchronously inside click gesture');
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');
  assert.equal(env.ctext.disabled, true);
  assert.equal(env.csend.disabled, true);
  assert.equal(env.editor.getAttribute('contenteditable'), 'false');
  const recSpan = env.editor.querySelector('[data-voice-span]');
  assert.ok(recSpan, 'inline span inserted inside editor during recording');
  assert.equal(recSpan.getAttribute('data-voice-span'), 'listening');
  assert.equal(env.cap.hidden, true);

  await flush();
  // Stop recording -> starts upload & SSE stream.
  env.btn.click();
  await flush();
  await flush();

  assert.equal(uploadCount, 1);
  assert.equal(lastForm.getEntry('audio').filename, 'recording.webm');
  assert.equal(lastForm.get('backend'), 'openai_api');
  assert.equal(lastForm.get('model'), 'gpt-4o-mini-transcribe');
  assert.equal(lastForm.get('language'), 'en');
  assert.equal(media.tracks[0].stopped, true, 'microphone tracks released on stop');

  // While streaming, partial text appears only inside inline span; composer stays untouched.
  assert.equal(env.editor.querySelector('[data-voice-span]').getAttribute('data-voice-span'), 'refining');
  assert.equal(env.editor.querySelector('[data-voice-span]').textContent, 'hello ');
  assert.equal(env.ctext.value, 'prefix suffix');
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');

  // Finish stream.
  resolveSecondChunk();
  await flush();
  await flush();
  await flush();

  // The commit swallows the typed space before the caret and re-adds exactly one.
  assert.equal(env.ctext.lastSetRangeText.replacement, ' hello voice!');
  assert.equal(env.ctext.lastSetRangeText.start, 6);
  assert.equal(env.ctext.lastSetRangeText.end, 7);
  assert.equal(env.ctext.value, 'prefix hello voice!suffix');
  assert.equal(inputEvents, 1);
  assert.equal(env.composer.hasAttribute('data-voice-locked'), false);
  assert.equal(env.ctext.disabled, false);
  assert.equal(env.csend.disabled, false);
  assert.equal(env.editor.getAttribute('contenteditable'), 'true');
  assert.equal(env.cap.hidden, true);
  handle.destroy();
});

test('non-streaming JSON response inserts final text at captured caret', async () => {
  const env = createEnv();
  const media = makeFakeMedia('audio/mp4');
  env.ctext.value = 'abc';
  env.ctext.selectionStart = 1;
  env.ctext.selectionEnd = 2;

  const fakeFetch = async (url, init) => {
    if (url === '/api/voice/capabilities') {
      return {
        ok: true,
        json: async () => ({
          backends: [{ id: 'groq', kind: 'external', available: true, models: [{ id: 'whisper-large-v3-turbo', streaming: false, language_field: 'language' }] }],
          selected: { backend: 'groq', model: 'whisper-large-v3-turbo' }
        })
      };
    }
    assert.equal(init.body.getEntry('audio').filename, 'recording.m4a');
    return {
      ok: true,
      status: 200,
      headers: { get() { return 'application/json'; } },
      json: async () => ({ text: 'XYZ' })
    };
  };

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    mediaDevices: media.mediaDevices,
    MediaRecorder: media.MediaRecorder,
    autoDiscover: false
  });
  await handle.controller.refreshCapabilities();

  env.btn.click();
  await flush();
  env.btn.click();
  await flush();
  await flush();

  assert.equal(env.ctext.value, 'a XYZc', 'dictation after text on the line gets exactly one separating space');
  assert.equal(env.composer.hasAttribute('data-voice-locked'), false);
  handle.destroy();
});

test('memory-only last recording supports resend on failure and discards on new recording, unload, or page hide', async () => {
  const env = createEnv();
  const media = makeFakeMedia('audio/webm;codecs=opus');
  env.ctext.value = '';

  let attempt = 0;
  const fakeFetch = async (url) => {
    if (url === '/api/voice/capabilities') {
      return {
        ok: true,
        json: async () => ({
          backends: [{ id: 'openai_api', kind: 'external', available: true, models: [{ id: 'gpt-4o-mini-transcribe', streaming: true, language_field: 'language' }] }],
          selected: { backend: 'openai_api', model: 'gpt-4o-mini-transcribe' }
        })
      };
    }
    attempt++;
    if (attempt === 1) {
      return {
        ok: false,
        status: 504,
        headers: { get() { return 'application/json'; } },
        json: async () => ({ code: 'upstream_timeout', message: 'timeout' })
      };
    }
    return makeSSEResponse([
      'event: transcript.text.done\ndata: {"type":"transcript.text.done","text":"retried ok"}\n\n'
    ]);
  };

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    mediaDevices: media.mediaDevices,
    MediaRecorder: media.MediaRecorder,
    autoDiscover: false
  });
  await handle.controller.refreshCapabilities();

  // First attempt fails -> composer unlocks, Resend button appears, audio kept in memory.
  env.btn.click();
  await flush();
  env.btn.click();
  await flush();
  await flush();

  assert.equal(env.composer.hasAttribute('data-voice-locked'), false, 'composer unlocks on provider error');
  assert.equal(env.cap.getAttribute('data-state'), 'error');
  assert.equal(env.cap.querySelector('.cvox-text').textContent, 'js.voice.err.timeout');
  assert.equal(handle.controller.canRetry(), true);
  const resendBtn = env.cap.querySelector('[data-voice-action="resend"]');
  assert.ok(resendBtn, 'resend button rendered');

  // Resend re-uploads without invoking getUserMedia again.
  resendBtn.click();
  await flush();
  await flush();
  await flush();
  assert.equal(media.gumCalls, 1, 'resend must not re-record audio');
  assert.equal(env.ctext.value, 'retried ok');
  assert.equal(handle.controller.canRetry(), false, 'last audio discarded after successful resend');

  // Now test visibility hide (data-animation-paused) cancels active recording, releases mic, drops lock & last audio.
  env.btn.click();
  await flush();
  assert.equal(env.composer.getAttribute('data-voice-locked'), '1');
  assert.equal(media.tracks[1].stopped, false);

  env.root.setAttribute('data-animation-paused', '');
  env.doc.dispatchEvent({ type: 'ws-page-visibility' });
  assert.equal(media.tracks[1].stopped, true, 'page hide/tray must stop mic track immediately');
  assert.equal(env.composer.hasAttribute('data-voice-locked'), false);
  assert.equal(env.cap.hidden, true);
  assert.equal(handle.controller.canRetry(), false);

  // Also test discard on pagehide after an error.
  env.root.removeAttribute('data-animation-paused');
  attempt = 0; // next upload will fail again
  env.btn.click();
  await flush();
  env.btn.click();
  await flush();
  await flush();
  assert.equal(handle.controller.canRetry(), true);
  env.window.dispatchEvent({ type: 'pagehide' });
  assert.equal(handle.controller.canRetry(), false, 'pagehide discards in-memory last recording');
  assert.equal(env.cap.hidden, true);
  handle.destroy();
});

test('single-recorder guard refuses concurrent recording across composers sharing window.top', async () => {
  const sharedTop = { document: {} };
  const envA = createEnv(sharedTop);
  const envB = createEnv(sharedTop);
  const mediaA = makeFakeMedia();
  const mediaB = makeFakeMedia();

  const capsFetch = async () => ({
    ok: true,
    json: async () => ({
      backends: [{ id: 'openai_api', kind: 'external', available: true, models: [{ id: 'gpt-4o-mini-transcribe', streaming: true, language_field: 'language' }] }],
      selected: { backend: 'openai_api', model: 'gpt-4o-mini-transcribe' }
    })
  });

  const handleA = envA.window.WsVoiceInput.attachComposer({
    document: envA.doc, fetch: capsFetch, mediaDevices: mediaA.mediaDevices, MediaRecorder: mediaA.MediaRecorder, autoDiscover: false
  });
  const handleB = envB.window.WsVoiceInput.attachComposer({
    document: envB.doc, fetch: capsFetch, mediaDevices: mediaB.mediaDevices, MediaRecorder: mediaB.MediaRecorder, autoDiscover: false
  });
  await handleA.controller.refreshCapabilities();
  await handleB.controller.refreshCapabilities();

  // Start A.
  envA.btn.click();
  await flush();
  assert.equal(mediaA.gumCalls, 1);
  assert.equal(envA.window.WsVoiceInput.hasActiveRecorderLock(), true);

  // Attempt B while A holds the lock -> refused with recorder_busy without calling getUserMedia.
  envB.btn.click();
  await flush();
  assert.equal(mediaB.gumCalls, 0, 'second composer must not open mic while first holds lock');
  assert.equal(envB.cap.getAttribute('data-state'), 'error');
  assert.equal(envB.cap.querySelector('.cvox-text').textContent, 'js.voice.err.busy');

  // Cancel A -> lock released -> B can start.
  handleA.controller.cancel({ discardLast: true });
  assert.equal(envA.window.WsVoiceInput.hasActiveRecorderLock(), false);
  envB.btn.click();
  await flush();
  assert.equal(mediaB.gumCalls, 1);

  handleA.destroy();
  handleB.destroy();
});

test('codec negotiation, PCM16 WAV fallback encoding, and delivery lock guard', async () => {
  const env = createEnv();
  const api = env.window.WsVoiceInput;

  assert.deepEqual(
    { ...api.selectRecorderCodec({ isTypeSupported: (m) => m === 'audio/ogg;codecs=opus' }) },
    { mode: 'recorder', mime: 'audio/ogg;codecs=opus', ext: 'ogg' }
  );
  assert.deepEqual(
    { ...api.selectRecorderCodec({ isTypeSupported: () => false }) },
    { mode: 'pcm', mime: 'audio/wav', ext: 'wav' }
  );
  assert.deepEqual(
    { ...api.selectRecorderCodec(null) },
    { mode: 'pcm', mime: 'audio/wav', ext: 'wav' }
  );

  const wavBlob = api.encodeWavPCM16([new Float32Array([0, 0.5, -0.5, 1.0])], 16000);
  assert.equal(wavBlob.type, 'audio/wav');
  const buf = new Uint8Array(await wavBlob.arrayBuffer());
  assert.equal(buf.length, 44 + 4 * 2);
  assert.equal(String.fromCharCode(buf[0], buf[1], buf[2], buf[3]), 'RIFF');
  assert.equal(String.fromCharCode(buf[8], buf[9], buf[10], buf[11]), 'WAVE');

  // End-to-end PCM16 fallback upload when MediaRecorder is unavailable.
  const media = makeFakeMedia();
  let uploadedFilename = '';
  const fakeFetch = async (url, init) => {
    if (url === '/api/voice/capabilities') {
      return {
        ok: true,
        json: async () => ({
          backends: [{ id: 'local/whisper', kind: 'external', available: true, models: [{ id: 'whisper-1', streaming: false, language_field: 'language' }] }],
          selected: { backend: 'local/whisper', model: 'whisper-1' }
        })
      };
    }
    uploadedFilename = init.body.getEntry('audio').filename;
    return { ok: true, status: 200, headers: { get() { return 'application/json'; } }, json: async () => ({ text: 'wav ok' }) };
  };
  class FakeAudioContext {
    constructor() { this.sampleRate = 16000; this.destination = {}; }
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
    createScriptProcessor() {
      const proc = {
        connect() {
          if (proc.onaudioprocess) {
            proc.onaudioprocess({ inputBuffer: { getChannelData() { return new Float32Array([0.1, -0.1]); } } });
          }
        },
        disconnect() {}
      };
      return proc;
    }
    close() {}
  }

  const handle = api.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    mediaDevices: media.mediaDevices,
    MediaRecorder: null,
    AudioContext: FakeAudioContext,
    autoDiscover: false
  });
  await handle.controller.refreshCapabilities();
  env.btn.click();
  await flush();
  env.btn.click();
  await flush();
  await flush();
  assert.equal(uploadedFilename, 'recording.wav');
  assert.equal(env.ctext.value, 'wav ok');
  handle.destroy();

  // Verify dashboard-composer-delivery.js guards sendMessage while data-voice-locked.
  assert.match(deliveryJS, /data-voice-locked/);
});

test('incomplete SSE stream without transcript.text.done never commits partial text and preserves resend audio', async () => {
  const env = createEnv();
  const media = makeFakeMedia('audio/webm;codecs=opus');
  env.ctext.value = 'keep me';
  env.ctext.selectionStart = 7;
  env.ctext.selectionEnd = 7;

  let attempts = 0;
  const fakeFetch = async (url) => {
    if (url === '/api/voice/capabilities') {
      return {
        ok: true,
        json: async () => ({
          backends: [{ id: 'openai_api', kind: 'external', available: true, models: [{ id: 'gpt-transcribe', streaming: true, language_field: 'languages' }] }],
          selected: { backend: 'openai_api', model: 'gpt-transcribe' }
        })
      };
    }
    attempts++;
    if (attempts === 1) {
      // Mid-stream EOF after delta without transcript.text.done or error.
      return makeSSEResponse([
        'event: transcript.text.delta\ndata: {"type":"transcript.text.delta","delta":"partial only"}\n\n'
      ]);
    }
    return makeSSEResponse([
      'event: transcript.text.delta\ndata: {"type":"transcript.text.delta","delta":" full"}\n\n',
      'event: transcript.text.done\ndata: {"type":"transcript.text.done","text":" full"}\n\n'
    ]);
  };

  const handle = env.window.WsVoiceInput.attachComposer({
    document: env.doc,
    fetch: fakeFetch,
    mediaDevices: media.mediaDevices,
    MediaRecorder: media.MediaRecorder,
    autoDiscover: false
  });
  await handle.controller.refreshCapabilities();

  env.btn.click();
  await flush();
  env.btn.click();
  await flush();
  await flush();
  await flush();

  assert.equal(env.ctext.value, 'keep me', 'incomplete stream must never commit partial text');
  assert.equal(env.composer.hasAttribute('data-voice-locked'), false, 'composer unlocks after incomplete stream');
  assert.equal(env.cap.getAttribute('data-state'), 'error');
  assert.equal(handle.controller.canRetry(), true, 'in-memory last recording preserved for resend');
  const resendBtn = env.cap.querySelector('[data-voice-action="resend"]');
  assert.ok(resendBtn, 'resend button offered on incomplete stream');

  resendBtn.click();
  await flush();
  await flush();
  await flush();
  assert.equal(env.ctext.value, 'keep me full');
  assert.equal(handle.controller.canRetry(), false);
  handle.destroy();
});

// Manual clocks establish ordering without a wall-clock observation window.
function duckClock() {
  let id = 0;
  const jobs = new Map();
  return {
    jobs,
    setInterval(fn, ms) { jobs.set(++id, { fn, ms }); return id; },
    clearInterval(id) { jobs.delete(id); },
    tick() { [...jobs.values()].forEach(j => j.fn()); }
  };
}
const deferredDuck = () => { let resolve, reject; const promise = new Promise((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; };
const plain = value => JSON.parse(JSON.stringify(value));
const micConstraints = { audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } };

test('capture constraints are synchronous, retry once only for constraint/device errors', async () => {
  for (const name of ['OverconstrainedError', 'NotFoundError', 'NotAllowedError', 'AbortError']) {
    for (const secondFails of [false, true]) {
      const env = createEnv(), media = makeFakeMedia(), calls = [];
      const backend = env.window.WsVoiceInput.createExternalBackend({ id: 'mic', available: true }, {
        MediaRecorder: media.MediaRecorder,
        mediaDevices: { getUserMedia(c) {
          calls.push(plain(c));
          if (calls.length === 1 || secondFails) return Promise.reject({ name });
          return media.mediaDevices.getUserMedia(c);
        } }
      });
      const p = backend.start();
      assert.deepEqual(calls, [micConstraints], 'inside start call stack');
      const retry = /Overconstrained|NotFound/.test(name);
      if (!retry || secondFails) await assert.rejects(p, e => e.code === 'mic_denied');
      else await p;
      assert.deepEqual(calls, retry ? [micConstraints, { audio: true }] : [micConstraints]);
      backend.cancel();
    }
  }
  const env = createEnv(), first = deferredDuck();
  let calls = 0;
  const b = env.window.WsVoiceInput.createExternalBackend({ id: 'cancel' }, {
    mediaDevices: { getUserMedia() { calls++; return first.promise; } }
  });
  const p = b.start(); b.cancel(); first.reject({ name: 'OverconstrainedError' });
  await assert.rejects(p, e => e.code === 'mic_denied');
  assert.equal(calls, 1, 'cancelled capture cannot retry');
});

test('capabilities normalize duck percent including missing, invalid, zero and bounds', async () => {
  const env = createEnv();
  for (const [value, want] of [[undefined, 15], [null, 15], ['0', 15], [NaN, 15], [0, 0], [-1, 0], [101, 100], [14.6, 15]]) {
    const caps = await env.window.WsVoiceInput.discoverCapabilities({ fetch: async () => ({ ok: true, json: async () => ({ ptt_duck_volume_percent: value }) }) });
    assert.equal(caps.pttDuckVolumePercent, want);
    assert.equal(env.window.WsVoiceAudioDuck.normalizePercent(value), want);
  }
});

function duckController(percent = 15, delayed) {
  const env = createEnv(), clock = duckClock(), calls = [], callbacks = {};
  const backend = { id: 'duck-test', available: () => true,
    start() { calls.push(['start']); return Promise.resolve(); },
    stop() { return new Promise(() => {}); }, cancel() {},
    onError(fn) { callbacks.error = fn; }, onHidden(fn) { callbacks.hidden = fn; },
    onAutoFinal(fn) { callbacks.final = fn; }
  };
  env.window.WsVoiceInput.registerBackend(backend);
  const bridge = {
    duck(p) { calls.push(['duck', p]); return delayed ? delayed.promise : { ok: true, token: 7 }; },
    heartbeat(t) { calls.push(['heartbeat', t]); }, restore(t) { calls.push(['restore', t]); }
  };
  const controller = env.window.WsVoiceInput.createController({
    window: env.window, document: env.doc, audioDuck: bridge,
    setInterval: clock.setInterval, clearInterval: clock.clearInterval
  });
  controller.setCapabilities({ selected: backend.id, ptt_duck_volume_percent: percent });
  return { env, clock, calls, callbacks, backend, controller, bridge };
}

test('recording owns one 5s heartbeat and restores immediately on every exit', async () => {
  for (const exit of ['stop', 'cancel', 'error', 'hidden', 'final', 'refining', 'visibilitychange', 'pagehide', 'beforeunload', 'destroy']) {
    const f = duckController();
    const p = f.controller.start();
    assert.deepEqual(f.calls, [['start'], ['duck', 15]]);
    await p; await flush();
    assert.deepEqual([...f.clock.jobs.values()].map(j => j.ms), [5000]);
    f.clock.tick();
    assert.deepEqual(f.calls.at(-1), ['heartbeat', 7]);
    if (exit === 'error') f.callbacks.error({ code: 'mic_denied' });
    else if (exit === 'hidden') f.callbacks.hidden();
    else if (exit === 'final' || exit === 'refining') {
      if (exit === 'refining') f.env.window.WsVoiceInput.setPostProcess(() => new Promise(() => {}));
      f.callbacks.final('done');
    }
    else if (exit === 'visibilitychange') { f.env.doc.hidden = true; f.env.doc.dispatchEvent({ type: exit }); }
    else if (exit === 'pagehide' || exit === 'beforeunload') f.env.window.dispatchEvent({ type: exit });
    else f.controller[exit]();
    assert.deepEqual(f.calls.at(-1), ['restore', 7], exit);
    assert.equal(f.clock.jobs.size, 0, exit);
    f.controller.destroy(); f.controller.destroy();
    assert.equal(f.calls.filter(c => c[0] === 'restore').length, 1);
  }
});

test('100 disables ducking, 0 mutes, and synchronous start failures never duck', async () => {
  for (const percent of [100, 0]) {
    const f = duckController(percent);
    f.controller.setCapabilities({ selected: 'duck-test', pttDuckVolumePercent: percent });
    await f.controller.start(); await flush();
    assert.deepEqual(f.calls, percent === 100 ? [['start']] : [['start'], ['duck', 0]]);
    assert.equal(f.clock.jobs.size, percent === 100 ? 0 : 1);
    f.controller.destroy();
  }
  const f = duckController();
  f.backend.start = () => { throw new Error('sync'); };
  await assert.rejects(f.controller.start(), /sync/);
  assert.equal(f.calls.length, 0);
  f.controller.destroy();
});

test('late duck tokens restore after stop, Escape cancel, mic rejection and destroy', async () => {
  for (const exit of ['stop', 'escape', 'mic', 'destroy']) {
    const d = deferredDuck(), f = duckController(15, d);
    const mic = deferredDuck();
    if (exit === 'mic') f.backend.start = () => mic.promise;
    const p = f.controller.start();
    if (exit === 'mic') { mic.reject({ code: 'mic_denied' }); await p; }
    else if (exit === 'escape') f.controller.cancel();
    else f.controller[exit]();
    d.resolve({ ok: true, token: 8 });
    await p; await flush();
    assert.equal(f.calls.filter(c => c[0] === 'restore' && c[1] === 8).length, 1);
    assert.equal(f.clock.jobs.size, 0, exit);
    f.controller.destroy();
  }
});

test('plain or gated bridge no-ops; controller resolves the native helper lazily', async () => {
  const f = duckController();
  const api = f.env.window.WsVoiceAudioDuck;
  delete f.env.window.WsVoiceAudioDuck;
  await f.controller.start(); f.controller.cancel();
  f.env.window.WsVoiceAudioDuck = api;
  await f.controller.start(); await flush();
  assert.deepEqual(f.calls.filter(c => c[0] === 'duck'), [['duck', 15]]);
  f.controller.destroy();
  for (const gated of [false, true]) {
    const env = createEnv();
    env.window.WsDesktopCaps = { present: () => gated, has: () => false };
    if (gated) env.window.werkschaftAudioDuck = { duck() { throw new Error('gated'); } };
    const a = env.window.WsVoiceAudioDuck.create({ window: env.window });
    assert.equal(a.available(), false);
    for (const op of ['duck', 'heartbeat', 'restore']) assert.deepEqual(plain(await a[op](15)), { ok: false, token: null });
    a.destroy();
  }
});


test('mic gesture captures before ducking; blur/PTT release and Escape restore including a pending lease', async () => {
  for (const exit of ['blur', 'pointerup', 'Escape']) {
    const env = createEnv(), media = makeFakeMedia(), clock = duckClock(), d = deferredDuck(), calls = [];
    env.window.WsVoiceInput.registerBackend(env.window.WsVoiceInput.createExternalBackend({ id: 'mic', available: true }, {
      mediaDevices: { getUserMedia(c) { calls.push('capture'); assert.deepEqual(plain(c), micConstraints); return media.mediaDevices.getUserMedia(c); } },
      MediaRecorder: media.MediaRecorder
    }));
    const h = env.window.WsVoiceInput.attachComposer({
      window: env.window, document: env.doc, autoDiscover: false,
      setTimeout: clock.setInterval, clearTimeout: clock.clearInterval,
      setInterval: clock.setInterval, clearInterval: clock.clearInterval,
      audioDuck: { duck() { calls.push('duck'); return exit === 'Escape' ? d.promise : 9; },
        heartbeat() {}, restore(t) { calls.push(t); } }
    });
    h.controller.setCapabilities({ selected: 'mic' });
    env.btn.dispatchEvent({ type: 'pointerdown', button: 0, pointerId: 1, preventDefault() {} });
    clock.tick();
    assert.deepEqual(calls, ['capture', 'duck']);
    await flush();
    if (exit === 'Escape') env.doc.dispatchEvent({ type: 'keydown', key: exit, preventDefault() {} });
    else env.window.dispatchEvent({ type: exit, pointerId: 1, preventDefault() {} });
    if (exit === 'Escape') { d.resolve(9); await flush(); }
    assert.equal(calls.at(-1), 9);
    assert.equal([...clock.jobs.values()].filter(j => j.ms === 5000).length, 0);
    h.destroy();
    assert.equal(clock.jobs.size, 0);
  }
});

test('native fallback preserves a single duck lease, including synchronous unavailability', async () => {
  for (const sync of [false, true]) {
    const f = duckController(), vi = f.env.window.WsVoiceInput;
    vi.registerBackend({ id: 'native', available: () => true, start() {
      if (sync) throw { code: 'unavailable' };
      return Promise.reject({ code: 'unavailable' });
    } });
    f.controller.setCapabilities({ order: ['native', 'duck-test'] });
    await f.controller.start(); await flush();
    assert.equal(f.controller.getState(), 'recording');
    assert.equal(f.calls.filter(c => c[0] === 'duck').length, 1);
    assert.equal(f.calls.filter(c => c[0] === 'restore').length, 0);
    f.controller.stop();
    assert.deepEqual(f.calls.at(-1), ['restore', 7]);
    f.controller.destroy();
  }
});

test('compact attachField click and held microphone PTT acquire and restore ducking', async () => {
  for (const held of [false, true]) {
    const env = createEnv(), clock = duckClock(), calls = [];
    env.doc.defaultView = env.window;
    env.ctext.ownerDocument = env.doc;
    env.window.setInterval = clock.setInterval;
    env.window.clearInterval = clock.clearInterval;
    env.ctx.setTimeout = clock.setInterval;
    env.ctx.clearTimeout = clock.clearInterval;
    Object.assign(env.window.WsVoiceAudioDuck, {
      duck(p) { calls.push(['duck', p]); return 51; },
      heartbeat() {}, restore(t) { calls.push(['restore', t]); }
    });
    env.window.WsVoiceInput.registerBackend({
      id: 'compact-test', available: () => true,
      start() { return Promise.resolve(); }, stop() { return Promise.resolve({ text: '' }); }, cancel() {}
    });
    vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-voice-field.js'), 'utf8'), env.ctx);
    const h = env.window.WsVoiceInput.attachField(env.ctext, { button: env.btn });
    await flush();
    env.doc.__wsVoiceFieldHub.controller.setCapabilities({ selected: 'compact-test', ptt_duck_volume_percent: 13 });
    if (held) {
      env.btn.dispatchEvent({ type: 'pointerdown', button: 0, pointerId: 1, preventDefault() {} });
      clock.tick();
    } else h.toggle();
    await flush();
    assert.deepEqual(calls, [['duck', 13]]);
    if (held) env.window.dispatchEvent({ type: 'pointerup', pointerId: 1, preventDefault() {} });
    else h.toggle();
    await flush();
    assert.deepEqual(calls.at(-1), ['restore', 51]);
    h.destroy();
  }
});
