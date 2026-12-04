'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const speech = require('../electron/speech-loader.cjs');
// Exercise supported native backends independently of the CI host OS.
const loadSpeech = options => speech.loadSpeech({ platform: 'darwin', ...options });

function fakeAddon(extra = {}) {
  const calls = [];
  let emit = null;
  const addon = {
    start: (...a) => calls.push(['start', ...a]),
    stop: () => calls.push(['stop']),
    cancel: () => calls.push(['cancel']),
    status: (...a) => calls.push(['status', ...a]),
    onEvent: (cb) => { emit = cb; },
    ...extra,
  };
  return { addon, calls, emit: (d) => emit(d) };
}

const notFound = (name) => Object.assign(new Error(`Cannot find module '${name}'`), { code: 'MODULE_NOT_FOUND' });

function loader(table) {
  const tried = [];
  return {
    tried,
    require: (name) => {
      tried.push(name);
      if (Object.hasOwn(table, name)) {
        const value = table[name];
        if (value instanceof Error) throw value;
        return value;
      }
      throw notFound(name);
    },
  };
}

test('sanitizeLocale follows speech.rs', () => {
  assert.equal(speech.sanitizeLocale(undefined), undefined);
  assert.equal(speech.sanitizeLocale('  '), undefined);
  assert.equal(speech.sanitizeLocale(' de_DE '), 'de-DE');
  assert.equal(speech.sanitizeLocale('en-US'), 'en-US');
  assert.equal(speech.sanitizeLocale('x'.repeat(35)), 'x'.repeat(35));
  assert.equal(speech.sanitizeLocale('x'.repeat(36)), null);
  assert.equal(speech.sanitizeLocale('en US'), null);
  assert.equal(speech.sanitizeLocale('ko-KR;drop'), null);
  assert.equal(speech.sanitizeLocale(42), null);
});

test('normalizeEvent keeps known shapes only', () => {
  assert.equal(speech.normalizeEvent(null), null);
  assert.equal(speech.normalizeEvent({ type: 'other' }), null);
  assert.deepEqual(speech.normalizeEvent({ type: 'ready', available: 1, on_device: true, locale: 'en-US', extra: 1 }),
    { type: 'ready', available: false, on_device: true, locale: 'en-US' });
  assert.deepEqual(speech.normalizeEvent({ type: 'partial', text: 5 }), { type: 'partial', text: '' });
  assert.deepEqual(speech.normalizeEvent({ type: 'final', text: 'hi' }), { type: 'final', text: 'hi' });
  assert.deepEqual(speech.normalizeEvent({ type: 'error' }), { type: 'error', code: 'unavailable' });
  assert.deepEqual(speech.normalizeEvent({ type: 'hidden', reason: 'tray' }), { type: 'hidden', reason: 'tray' });
});

test('no addon anywhere => null; candidates in order', () => {
  const l = loader({});
  const logs = [];
  assert.equal(loadSpeech({ resourcesDir: '/res', env: { WERKSCHAFT_SPEECH_ADDON: '/env.node' },
    modulePath: '/explicit.node', require: l.require, log: (m) => logs.push(m) }), null);
  assert.deepEqual(l.tried, ['/explicit.node', '/env.node', path.join('/res', 'native', speech.ADDON_FILE), speech.PACKAGE_NAME]);
  assert.deepEqual(logs, [], 'a missing addon is not an error');
});

test('WERKSCHAFT_DISABLE_NATIVE_SPEECH=1 turns it off', () => {
  const l = loader({ [speech.PACKAGE_NAME]: fakeAddon().addon });
  assert.equal(loadSpeech({ env: { WERKSCHAFT_DISABLE_NATIVE_SPEECH: '1' }, require: l.require }), null);
  assert.deepEqual(l.tried, []);
});

test('broken candidates are skipped and logged; available() false => null', () => {
  const logs = [];
  const good = fakeAddon();
  const l = loader({
    '/a.node': new Error('dlopen failed'),
    '/env.node': { start() {} },
    [speech.PACKAGE_NAME]: good.addon,
  });
  const facade = loadSpeech({ modulePath: '/a.node', env: { WERKSCHAFT_SPEECH_ADDON: '/env.node' }, require: l.require, log: (m) => logs.push(m) });
  assert.ok(facade);
  assert.match(logs[0], /failed to load: dlopen failed/);
  assert.match(logs[1], /lacks the expected interface/);
  const off = loader({ '/x.node': fakeAddon({ available: () => false }).addon });
  assert.equal(loadSpeech({ modulePath: '/x.node', env: {}, require: off.require }), null);
});

test('create() factories are used', () => {
  const inner = fakeAddon();
  const l = loader({ '/x.node': { create: () => inner.addon } });
  const facade = loadSpeech({ modulePath: '/x.node', env: {}, require: l.require });
  facade.start();
  assert.deepEqual(inner.calls, [['start']]);
});

test('the facade sanitizes locales, forwards events and emulates teardown', () => {
  const f = fakeAddon();
  const l = loader({ '/x.node': f.addon });
  const facade = loadSpeech({ modulePath: '/x.node', env: {}, require: l.require });
  assert.ok(Object.isFrozen(facade));
  assert.equal(facade.start(' de_DE '), true);
  assert.equal(facade.status(), true);
  assert.equal(facade.start('bad locale!'), false);
  facade.stop();
  assert.deepEqual(f.calls, [['start', 'de-DE'], ['status'], ['stop']]);

  const events = [];
  const unsubscribe = facade.onEvent((e) => events.push(e));
  f.emit({ type: 'partial', text: 'he' });
  f.emit({ type: 'bogus' });
  assert.equal(facade.teardown('tray'), true);
  unsubscribe();
  f.emit({ type: 'final', text: 'hello' });
  assert.deepEqual(events, [{ type: 'partial', text: 'he' }, { type: 'hidden', reason: 'tray' }]);
  assert.deepEqual(f.calls.at(-1), ['cancel']);
});

test('native teardown / shutdown are used when present; addon throws become false', () => {
  const f = fakeAddon({
    teardown: (r) => f.calls.push(['teardown', r]),
    shutdown: () => f.calls.push(['shutdown']),
    stop: () => { throw new Error('not recording'); },
  });
  const logs = [];
  const l = loader({ '/x.node': f.addon });
  const facade = loadSpeech({ modulePath: '/x.node', env: {}, require: l.require, log: (m) => logs.push(m) });
  facade.teardown('navigation');
  facade.shutdown();
  assert.equal(facade.stop(), false);
  assert.deepEqual(f.calls, [['teardown', 'navigation'], ['shutdown']]);
  assert.match(logs[0], /Speech stop failed: not recording/);
  assert.equal(typeof facade.onEvent('nope'), 'function');
});


test('Linux omits native speech without probing or loading any addon', () => {
  const l = loader({ [speech.PACKAGE_NAME]: fakeAddon().addon });
  assert.equal(speech.loadSpeech({ platform: 'linux', require: l.require }), null);
  assert.deepEqual(l.tried, []);
});

test('audio duck loading ignores native speech availability, disable flag and speech initialization', () => {
  for (const platform of ['darwin', 'win32']) {
    const calls = [];
    const addon = {
      available() { calls.push(['available']); return false; },
      create() { throw new Error('speech initialization must not run'); },
      audioDuck(percent) { assert.equal(this, addon); calls.push(['duck', percent]); return 4294967295; },
      audioRestore(token) { assert.equal(this, addon); calls.push(['restore', token]); return token === 4294967295; },
    };
    const facade = speech.loadAudioDuck({ platform, env: { WERKSCHAFT_DISABLE_NATIVE_SPEECH: '1' }, require: () => addon });
    assert.ok(Object.isFrozen(facade));
    assert.deepEqual(Object.keys(facade).sort(), ['duck', 'restore', 'shutdown']);
    assert.equal(facade.duck(15), 4294967295, 'native u32 tokens stay JS numbers');
    assert.equal(facade.restore(4294967295), true);
    assert.equal(facade.restore(), false);
    assert.equal(facade.restore(null), false);
    facade.shutdown();
    assert.deepEqual(calls, [['duck', 15], ['restore', 4294967295], ['restore', null], ['restore', null], ['restore', null]]);
  }
});

test('audio duck supports snake_case exports and catches native exceptions', () => {
  const addon = { audio_duck: () => 3, audio_restore: () => true };
  const facade = speech.loadAudioDuck({ platform: 'darwin', require: () => addon });
  assert.equal(facade.duck(0), 3);
  assert.equal(facade.restore(3), true);
  const broken = speech.loadAudioDuck({ platform: 'win32', require: () => ({
    audioDuck() { throw new Error('unavailable'); },
    audioRestore() { throw new Error('device gone'); },
  }) });
  assert.equal(broken.duck(15), null);
  assert.equal(broken.restore(3), false);
  assert.doesNotThrow(() => broken.shutdown());
});

test('audio duck skips missing or incomplete addons, honors candidate order and platform gate', () => {
  const l = loader({
    '/explicit.node': new Error('dlopen failed'),
    '/env.node': { audioDuck() {} },
    [path.join('/res', 'native', speech.ADDON_FILE)]: { audioRestore() {} },
    [speech.PACKAGE_NAME]: { audioDuck: () => 1, audioRestore: () => true },
  });
  const logs = [];
  assert.ok(speech.loadAudioDuck({ platform: 'darwin', modulePath: '/explicit.node', resourcesDir: '/res',
    env: { WERKSCHAFT_SPEECH_ADDON: '/env.node' }, require: l.require, log: text => logs.push(text) }));
  assert.deepEqual(l.tried, ['/explicit.node', '/env.node', path.join('/res', 'native', speech.ADDON_FILE), speech.PACKAGE_NAME]);
  assert.match(logs[0], /failed to load: dlopen failed/);
  const missing = loader({});
  assert.equal(speech.loadAudioDuck({ platform: 'win32', env: {}, require: missing.require }), null);
  for (const platform of ['linux', 'freebsd']) {
    assert.equal(speech.loadAudioDuck({ platform, require: () => assert.fail('unsupported OS must not load') }), null);
  }
});

test('audio duck normalizes native return values without accepting BigInt tokens', () => {
  for (const token of [null, undefined, 0, -1, 2.5, '2', 2n, Infinity, NaN]) {
    const facade = speech.loadAudioDuck({ platform: 'darwin', require: () => ({
      audioDuck: () => token, audioRestore: () => undefined,
    }) });
    assert.equal(facade.duck(15), null);
    assert.equal(facade.restore(), false);
  }
});
