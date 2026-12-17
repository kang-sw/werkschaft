'use strict';
// Shared fakes for the Stage E1 shell tests (native bridges, close, strip,
// local pages): an Electron-free ipcMain, webContents, windows, dialogs,
// notifications and a manual clock. Not a test file itself.
const { EventEmitter } = require('node:events');
const Module = require('node:module');
const path = require('node:path');

class FakeIpcMain extends EventEmitter {
  constructor() {
    super();
    this.handlers = new Map();
  }
  handle(channel, fn) {
    if (this.handlers.has(channel)) throw new Error(`second handler for ${channel}`);
    this.handlers.set(channel, fn);
  }
  removeHandler(channel) { this.handlers.delete(channel); }
  invoke(channel, event, payload) {
    const fn = this.handlers.get(channel);
    if (!fn) throw new Error(`no handler for ${channel}`);
    return Promise.resolve(fn(event, payload));
  }
  // ipcRenderer.send parity: every listener, synchronously.
  deliver(channel, event, payload) { this.emit(channel, event, payload); }
  sendSync(channel, event) {
    this.emit(channel, event);
    return event.returnValue;
  }
}

class FakeWebContents extends EventEmitter {
  constructor(url = 'about:blank') {
    super();
    this.url = url;
    this.sent = [];
    this.destroyed = false;
    this.mainFrame = { url };
    this.scripts = [];
    this.focused = 0;
    this.evaluate = async () => undefined;
  }
  getURL() { return this.url; }
  navigate(url) { this.url = url; this.mainFrame.url = url; }
  isDestroyed() { return this.destroyed; }
  send(channel, payload) { this.sent.push([channel, payload]); }
  sentOn(channel) { return this.sent.filter(([name]) => name === channel).map(([, value]) => value); }
  executeJavaScript(script) {
    this.scripts.push(script);
    return this.evaluate(script);
  }
  focus() { this.focused++; }
}

class FakeWindow extends EventEmitter {
  constructor(contents = new FakeWebContents()) {
    super();
    this.webContents = contents;
    this.calls = [];
    this.title = 'Werkschaft';
    this.maximized = false;
    this.minimized = false;
    this.destroyed = false;
    this.bounds = { x: 0, y: 0, width: 1200, height: 800 };
    this.children = [];
    this.contentView = {
      addChildView: (view) => this.children.push(view),
      removeChildView: (view) => { this.children = this.children.filter((v) => v !== view); },
    };
  }
  isDestroyed() { return this.destroyed; }
  getTitle() { return this.title; }
  setTitle(title) { this.title = title; this.calls.push(['setTitle', title]); }
  show() { this.calls.push(['show']); }
  focus() { this.calls.push(['focus']); }
  restore() { this.minimized = false; this.calls.push(['restore']); }
  isMinimized() { return this.minimized; }
  minimize() { this.minimized = true; this.calls.push(['minimize']); }
  isMaximized() { return this.maximized; }
  maximize() { this.maximized = true; this.calls.push(['maximize']); }
  unmaximize() { this.maximized = false; this.calls.push(['unmaximize']); }
  close() { this.calls.push(['close']); }
  isFocused() { return true; }
  isVisible() { return !this.minimized; }
  getContentBounds() { return { ...this.bounds }; }
}

// A sender event as Electron gives an IPC handler.
function senderEvent(contents, frame = contents.mainFrame) {
  return { sender: contents, senderFrame: frame, returnValue: undefined };
}

// A manual clock: timers fire only through `fireNext` / `advance`.
class FakeClock {
  constructor(start = 1_000_000) {
    this.time = start;
    this.timers = [];
    this.seq = 0;
    this.setTimeout = (fn, ms = 0) => {
      const timer = { id: ++this.seq, at: this.time + Math.max(0, ms), fn };
      this.timers.push(timer);
      return timer.id;
    };
    this.clearTimeout = (id) => { this.timers = this.timers.filter((timer) => timer.id !== id); };
    this.now = () => this.time;
  }
  get pending() { return this.timers.length; }
  fireNext() {
    if (!this.timers.length) return false;
    this.timers.sort((a, b) => a.at - b.at || a.id - b.id);
    const timer = this.timers.shift();
    this.time = Math.max(this.time, timer.at);
    timer.fn();
    return true;
  }
  advance(ms) {
    const until = this.time + ms;
    for (;;) {
      this.timers.sort((a, b) => a.at - b.at || a.id - b.id);
      if (!this.timers.length || this.timers[0].at > until) break;
      this.fireNext();
    }
    this.time = until;
  }
}

const tick = () => new Promise((resolve) => setImmediate(resolve));

// Settles `promise`, firing the clock's timers whenever nothing else moves.
async function drive(promise, clock, limit = 10_000) {
  let done = false;
  let value;
  let error;
  promise.then((v) => { done = true; value = v; }, (e) => { done = true; error = e; });
  for (let i = 0; i < limit && !done; i++) {
    await tick();
    if (!done && !clock.fireNext()) await tick();
  }
  if (!done) throw new Error('drive: the promise never settled');
  if (error) throw error;
  return value;
}

class FakeNotification extends EventEmitter {
  constructor(options) {
    super();
    this.options = options;
    FakeNotification.created.push(this);
  }
  static isSupported() { return FakeNotification.supported; }
  show() {
    this.shown = true;
    const outcome = FakeNotification.outcome;
    if (outcome === 'show') queueMicrotask(() => this.emit('show'));
    else if (outcome === 'failed') queueMicrotask(() => this.emit('failed', {}, 'refused'));
    else if (outcome === 'throw') throw new Error('no toast');
  }
  static reset(outcome = 'show') {
    FakeNotification.created = [];
    FakeNotification.supported = true;
    FakeNotification.outcome = outcome;
  }
}
FakeNotification.reset();

// dialog.showMessageBox: answers from `responses` in order (default 0).
function fakeDialog(responses = []) {
  const shown = [];
  return {
    shown,
    async showMessageBox(parent, options) {
      const opts = options || parent;
      shown.push(opts);
      const next = responses.length ? responses.shift() : 0;
      if (next instanceof Error) throw next;
      return { response: next };
    },
  };
}

// Loads a preload file with a fake 'electron' module (contextBridge +
// ipcRenderer) and returns what it exposed.
function loadPreload(file, { sendSync = () => null, invoke = null, globals = {} } = {}) {
  const exposed = {};
  const sent = [];
  const listeners = new Map();
  const ipcRenderer = {
    send: (channel, ...args) => sent.push([channel, ...args]),
    sendSync: (channel, ...args) => sendSync(channel, ...args),
    invoke: (channel, ...args) => { sent.push([channel, ...args]); return invoke ? invoke(channel, ...args) : Promise.resolve(true); },
    on: (channel, fn) => { listeners.set(channel, [...(listeners.get(channel) || []), fn]); },
  };
  const electron = { contextBridge: { exposeInMainWorld: (key, value) => { exposed[key] = value; } }, ipcRenderer };
  const resolved = path.resolve(file);
  const saved = {};
  for (const [key, value] of Object.entries(globals)) {
    saved[key] = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  }
  const original = Module._load;
  Module._load = function load(request, parent, isMain) {
    if (request === 'electron') return electron;
    return original.call(this, request, parent, isMain);
  };
  let exported;
  try {
    delete require.cache[resolved];
    exported = require(resolved);
  } finally {
    Module._load = original;
    delete require.cache[resolved];
    for (const [key, descriptor] of Object.entries(saved)) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete globalThis[key];
    }
  }
  const push = (channel, value) => { for (const fn of listeners.get(channel) || []) fn({}, value); };
  return { exposed, sent, push, exported, listeners };
}

module.exports = {
  FakeIpcMain, FakeWebContents, FakeWindow, FakeClock, FakeNotification,
  senderEvent, tick, drive, fakeDialog, loadPreload,
};

// Ordinary ZIP/PE/AppImage fixture contracts shared by focused updater tests.
function zipArchive(entries) {
  const { crc32 } = require('../electron/zip-reader.cjs');
  const chunks = [], directory = [];
  let offset = 0;
  for (const entry of entries) {
    const name = Buffer.from(entry.name), body = Buffer.from(entry.body || '');
    const method = entry.method || 0;
    const data = method === 8 ? require('node:zlib').deflateRawSync(body) : body;
    const local = Buffer.alloc(30), central = Buffer.alloc(46);
    local.writeUInt32LE(0x04034b50); local.writeUInt16LE(20, 4); local.writeUInt16LE(0x800, 6);
    local.writeUInt16LE(method, 8); local.writeUInt32LE(crc32(body), 14);
    local.writeUInt32LE(data.length, 18); local.writeUInt32LE(body.length, 22); local.writeUInt16LE(name.length, 26);
    central.writeUInt32LE(0x02014b50); central.writeUInt16LE(0x314, 4); central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x800, 8); central.writeUInt16LE(method, 10); central.writeUInt32LE(crc32(body), 16);
    central.writeUInt32LE(data.length, 20); central.writeUInt32LE(body.length, 24); central.writeUInt16LE(name.length, 28);
    const mode = entry.mode ?? (entry.name.endsWith('/') ? 0o40755 : 0o100644);
    central.writeUInt32LE((mode << 16) >>> 0, 38); central.writeUInt32LE(offset, 42);
    chunks.push(local, name, data); directory.push(central, name); offset += local.length + name.length + data.length;
  }
  const central = Buffer.concat(directory), end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50); end.writeUInt16LE(entries.length, 8); end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(central.length, 12); end.writeUInt32LE(offset, 16);
  return Buffer.concat([...chunks, central, end]);
}

function peExecutable() {
  const bytes = Buffer.alloc(256);
  bytes.write('MZ'); bytes.writeUInt32LE(128, 60); bytes.write('PE\0\0', 128);
  bytes.writeUInt16LE(0x8664, 132); bytes.writeUInt16LE(0x20b, 152);
  return bytes;
}

function appImageBytes() {
  const bytes = Buffer.alloc(256);
  Buffer.from([127, 69, 76, 70, 2, 1, 1, 0, 65, 73, 2]).copy(bytes);
  bytes.writeUInt16LE(3, 16); bytes.writeUInt16LE(62, 18);
  return bytes;
}

module.exports.zipArchive = zipArchive;
module.exports.peExecutable = peExecutable;
module.exports.appImageBytes = appImageBytes;
