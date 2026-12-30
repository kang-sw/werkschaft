'use strict';
// Ports every test of desktop/src/navigation.rs, plus the Electron file: base.
const test = require('node:test');
const assert = require('node:assert/strict');
const nav = require('../electron/navigation.cjs');

const { Destination, Popup, CONNECT_VIEW, PYTHON_VIEW } = nav;
const PIN = 'http://127.0.0.1:39417/';
const TAURI_ORIGINS = ['tauri://localhost', 'http://tauri.localhost'];
const FILE_BASE = 'file:///Applications/Werkschaft.app/Contents/Resources/app/ui';

test('popups_open_separately', () => {
  const target = 'http://127.0.0.1:39417/s/session?tab=terminal';
  assert.equal(nav.popup(target, PIN, TAURI_ORIGINS[0]), Popup.Secondary);
  assert.equal(nav.popup(target, 'http://127.0.0.1:39418/', TAURI_ORIGINS[0]), Popup.Browser);
  assert.equal(nav.popup(target, null, TAURI_ORIGINS[0]), Popup.Browser);
  assert.equal(nav.popup('https://example.com/', PIN, TAURI_ORIGINS[0]), Popup.Browser);
  for (const origin of TAURI_ORIGINS) {
    assert.equal(nav.popup(`${origin}${CONNECT_VIEW}`, PIN, origin), Popup.Block);
  }
  assert.equal(nav.popup('about:blank', PIN, TAURI_ORIGINS[0]), Popup.Block);
  assert.equal(nav.popup('http://user@127.0.0.1:39417/s/session', PIN, TAURI_ORIGINS[0]), Popup.Block);
});

test('only_the_exact_dashboard_origin_is_trusted', () => {
  for (const path of ['/', '/s/session?tab=terminal#tail', '/file-preview/a']) {
    const url = `http://127.0.0.1:39417${path}`;
    assert.equal(nav.classify(url, PIN, TAURI_ORIGINS[0]), Destination.Dashboard, url);
    assert.ok(nav.frameAllowed(url, PIN, TAURI_ORIGINS[0]), url);
  }
  for (const url of [
    'http://127.0.0.1:39418/',
    'http://localhost:39417/',
    'http://[::1]:39417/',
    'https://127.0.0.1:39417/',
    'http://127.0.0.1.evil.example:39417/',
    'https://example.com/',
  ]) {
    assert.equal(nav.classify(url, PIN, TAURI_ORIGINS[0]), Destination.Browser, url);
    assert.ok(!nav.frameAllowed(url, PIN, TAURI_ORIGINS[0]), url);
  }
  assert.equal(nav.classify(PIN, null, TAURI_ORIGINS[0]), Destination.Browser);
});

test('only_approved_local_pages_are_local', () => {
  for (const origin of TAURI_ORIGINS) {
    for (const path of [CONNECT_VIEW, PYTHON_VIEW]) {
      const url = `${origin}${path}`;
      assert.equal(nav.classify(url, null, origin), Destination.Local, url);
      assert.ok(!nav.frameAllowed(url, PIN, origin), url);
    }
    for (const path of ['/other', '/index.html?cmd=retry', '/index.html#retry']) {
      assert.equal(nav.classify(`${origin}${path}`, PIN, origin), Destination.Block, `${origin}${path}`);
    }
  }
});

test('blank_and_srcdoc_frames_are_allowed_but_never_destinations', () => {
  for (const url of ['about:blank', 'about:srcdoc']) {
    assert.equal(nav.classify(url, PIN, TAURI_ORIGINS[0]), Destination.Block, url);
    assert.ok(nav.frameAllowed(url, PIN, TAURI_ORIGINS[0]), url);
  }
});

test('unsafe_schemes_credentials_and_reserved_hosts_are_blocked', () => {
  for (const url of [
    'javascript:alert(1)',
    'data:text/html,hi',
    'file:///etc/passwd',
    'mailto:someone@example.com',
    'ws://127.0.0.1:39417/',
    'blob:http://127.0.0.1:39417/0f0f',
    'https://user:secret@example.com/',
    'http://user@127.0.0.1:39417/',
    'https://tauri.localhost/index.html',
  ]) {
    assert.equal(nav.classify(url, PIN, TAURI_ORIGINS[0]), Destination.Block, url);
    assert.ok(!nav.frameAllowed(url, PIN, TAURI_ORIGINS[0]), url);
  }
});

test('electron file base: only the exact bundled views are local', () => {
  assert.equal(nav.classify(`${FILE_BASE}${CONNECT_VIEW}`, PIN, FILE_BASE), Destination.Local);
  assert.equal(nav.classify(`${FILE_BASE}${PYTHON_VIEW}`, PIN, FILE_BASE), Destination.Local);
  for (const url of [
    `${FILE_BASE}/recovery.js`,
    `${FILE_BASE}/strip.html`,
    `${FILE_BASE}${CONNECT_VIEW}?cmd=retry`,
    `${FILE_BASE}${CONNECT_VIEW}#retry`,
    'file:///etc/passwd',
    `${TAURI_ORIGINS[0]}${CONNECT_VIEW}`,
    `${TAURI_ORIGINS[1]}${CONNECT_VIEW}`,
  ]) {
    assert.equal(nav.classify(url, PIN, FILE_BASE), Destination.Block, url);
  }
  assert.equal(nav.popup(`${FILE_BASE}${CONNECT_VIEW}`, PIN, FILE_BASE), Popup.Block);
});

test('setLocalBase drops the trailing slash and becomes the default base', () => {
  const before = nav.localBase();
  try {
    assert.equal(nav.setLocalBase(`${FILE_BASE}/`), FILE_BASE);
    assert.equal(nav.localView(CONNECT_VIEW), `${FILE_BASE}${CONNECT_VIEW}`);
    assert.equal(nav.destination(`${FILE_BASE}${CONNECT_VIEW}`, PIN), Destination.Local);
    assert.throws(() => nav.setLocalBase('not a url'));
  } finally {
    nav.setLocalBase(before);
  }
});

test('URL objects, missing input and originOf', () => {
  assert.equal(nav.classify(new URL('http://127.0.0.1:39417/x'), new URL(PIN)), Destination.Dashboard);
  assert.equal(nav.classify(undefined, PIN), Destination.Block);
  assert.equal(nav.classify('not a url', PIN), Destination.Block);
  assert.ok(!nav.frameAllowed(null, PIN));
  assert.equal(nav.originOf('http://127.0.0.1:39417/s/x?y#z'), 'http://127.0.0.1:39417');
  assert.equal(nav.originOf('file:///x'), null);
  assert.equal(nav.originOf('junk'), null);
});

test('webcard candidate origins never widen the existing frame or popup policy', () => {
  for (const origin of ['http://127.0.0.1:41001', 'http://localhost:41001', 'http://[::1]:41001', 'http://0123456789abcdef01234567.localhost:41001']) {
    assert.equal(nav.webcardOrigin(origin + '/page?q=1'), origin);
    assert.equal(nav.frameAllowed(origin + '/page', PIN), false);
    assert.equal(nav.popup(origin, PIN), Popup.Browser);
  }
  for (const url of ['https://localhost:41001', 'http://example.com:41001', 'http://bad.localhost:41001',
    'http://127.0.0.2:41001', 'http://user@localhost:41001', 'blob:http://localhost:41001/x', 'about:blank']) {
    assert.equal(nav.webcardOrigin(url), null, url);
  }
});
