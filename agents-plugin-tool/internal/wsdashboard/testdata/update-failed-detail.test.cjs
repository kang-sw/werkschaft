// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/update-failed-detail.test.cjs
// The desktop update check-error toast in dashboard-lifecycle.js: a
// non-empty status message renders the *_detail key with the detail, an
// empty one keeps the placeholder-less fallback key, for canary,
// stable-return, and generic checks. dashboard-lifecycle.js is an IIFE
// fragment (not standalone-parseable), so desktopUpdate is extracted by
// indentation and mounted in a VM with stub elements/bridge/toast.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');

const ASSETS = path.join(__dirname, '..', 'assets');
const read = name => fs.readFileSync(path.join(ASSETS, name), 'utf8');

function fn(file, name) {
  const m = read(file).match(new RegExp('^(  +)function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^\\1\\}', 'm'));
  assert.ok(m, name);
  return m[0];
}

function element() {
  const seen = new Map();
  return {
    children: [], className: '', textContent: '', id: '', type: '', title: '', hidden: false, innerHTML: '',
    querySelector(sel) {
      if (!seen.has(sel)) seen.set(sel, element());
      return seen.get(sel);
    },
    insertBefore(child) { this.children.push(child); return child; },
    appendChild(child) { this.children.push(child); return child; },
    addEventListener() {},
  };
}

test('update check-error toast shows the detail message or the plain fallback', () => {
  const card = element();
  const toasts = [], wsTCalls = [];
  let onStatus = null;
  const c = {
    desktopUpdateMounted: false,
    doc: { createElement: () => element() },
    gmenu: { querySelector: () => card },
    wsT(key, ...args) {
      wsTCalls.push([key, ...args]);
      return args.length ? `${key}(${args.join(',')})` : key;
    },
    WsToast: {
      show(text, opts) { toasts.push({ text, opts }); return { close() {} }; },
    },
    werkschaftDesktop: {
      update: {
        onStatus(cb) { onStatus = cb; },
        check() {}, restart() {}, download() {}, skip() {},
      },
    },
  };
  c.window = c;
  c.top = c;
  vm.createContext(c);
  vm.runInContext(fn('dashboard-lifecycle.js', 'desktopUpdate'), c);
  vm.runInContext('desktopUpdate()', c);
  assert.equal(typeof onStatus, 'function');

  const cases = [
    [{ state: 'error', action: 'canary', message: 'Timed out contacting the update feed.' },
      ['js.update.canary.failed_detail', 'Timed out contacting the update feed.']],
    [{ state: 'error', action: 'canary', message: '' },
      ['js.update.canary.failed']],
    [{ state: 'error', action: 'canary' },
      ['js.update.canary.failed']],
    [{ state: 'error', action: 'stable-return', message: 'GitHub API rate limit exceeded (HTTP 429). Retry later.' },
      ['js.update.stable.failed_detail', 'GitHub API rate limit exceeded (HTTP 429). Retry later.']],
    [{ state: 'error', action: 'stable-return', message: '' },
      ['js.update.stable.failed']],
    [{ state: 'error', message: 'The update server refused the request (HTTP 500).' },
      ['js.update.failed_detail', 'The update server refused the request (HTTP 500).']],
    [{ state: 'error', message: '' },
      ['js.update.failed']],
    [{ state: 'error' },
      ['js.update.failed']],
  ];
  for (const [status, expectedCall] of cases) {
    wsTCalls.length = 0;
    toasts.length = 0;
    onStatus(status);
    assert.deepEqual(wsTCalls, [expectedCall], JSON.stringify(status));
    assert.equal(toasts.length, 1, JSON.stringify(status));
    assert.equal(toasts[0].opts.kind, 'warn');
    assert.equal(toasts[0].text,
      expectedCall.length > 1 ? `${expectedCall[0]}(${expectedCall[1]})` : expectedCall[0]);
  }
});

test('every locale detail string is the failed string, a separator, and {0}', () => {
  // The mocked wsT above cannot catch malformed table values, so pin the
  // shape directly: detail == failed + separator-only + {0} in all locales.
  const locales = ['de', 'en', 'es', 'fr', 'it', 'ja', 'ko', 'pt-BR', 'ru', 'zh-Hans', 'zh-Hant'];
  const bases = ['js.update.canary.failed', 'js.update.stable.failed', 'js.update.failed'];
  for (const locale of locales) {
    const table = JSON.parse(fs.readFileSync(
      path.join(__dirname, '..', '..', 'wsi18n', 'tables', locale + '.json'), 'utf8'));
    for (const base of bases) {
      const detail = table[base + '_detail'];
      assert.equal(typeof detail, 'string', `${locale} ${base}_detail`);
      assert.ok(detail.startsWith(table[base]), `${locale} ${base}_detail prefix`);
      const middle = detail.slice(table[base].length, -'{0}'.length);
      assert.match(middle, /^\s*[:：]\s*$/, `${locale} ${base}_detail separator ${JSON.stringify(middle)}`);
      assert.ok(detail.endsWith('{0}'), `${locale} ${base}_detail placeholder`);
    }
  }
});
