'use strict';
// Port of desktop/src/browser/guard.rs tests.
const test = require('node:test');
const assert = require('node:assert/strict');
const guard = require('../electron/browser-guard.cjs');

const PIN = 'http://127.0.0.1:49015/';
const verdict = (raw) => guard.check(raw, PIN);

test('public http and https pages are allowed', () => {
  for (const raw of [
    'https://example.com/', 'http://example.com/path?q=1#frag', 'https://www.example.co.kr:8443/a/b',
    'https://sub.domain.example.org/', 'http://93.184.216.34/', 'https://[2606:4700:4700::1111]/',
    'https://1.1.1.1/', 'http://8.8.8.8:8080/', 'https://172.15.0.1/', 'https://172.32.0.1/',
    'https://100.63.255.255/', 'https://100.128.0.1/', 'https://192.169.0.1/',
    'https://localhost.example.com/', 'https://notlocal.com/', 'https://lan.example.com/',
    'https://corp.example.com/', 'https://home.example.com/', 'https://private.example.com/',
    'https://notcorp.com/', 'https://[2001:4860:4860::8888]/',
  ]) {
    assert.equal(verdict(raw), null, raw);
  }
});

test('engine navigations pass the two inert about documents and nothing else extra', () => {
  for (const raw of ['about:blank', 'about:srcdoc']) assert.equal(guard.allowsNavigation(raw, PIN), null, raw);
  assert.equal(guard.allowsNavigation('https://example.com/', PIN), null);
  for (const [raw, why] of [
    ['about:config', 'scheme'], ['about:blank#x', 'scheme'], ['data:text/html,x', 'scheme'],
    ['javascript:alert(1)', 'scheme'], ['http://127.0.0.1:49015/', 'dashboard_port'],
    ['http://127.0.0.1:3000/', 'private_address'], ['https://example.com:49015/', 'dashboard_port'],
  ]) {
    assert.equal(guard.allowsNavigation(raw, PIN), why, raw);
  }
  assert.equal(guard.allowsNavigation('not a url', PIN), 'invalid', 'fails closed');
  assert.equal(guard.allowsNavigation(undefined, PIN), 'invalid');
});

test('schemes other than http and https are refused', () => {
  for (const raw of [
    'file:///etc/passwd', 'file://localhost/etc/passwd', 'tauri://localhost/index.html', 'ipc://localhost/cmd',
    'ws://example.com/', 'wss://example.com/', 'javascript:alert(1)', 'data:text/html,<h1>x</h1>',
    'blob:https://example.com/uuid', 'about:blank', 'mailto:a@example.com', 'ftp://example.com/',
    'view-source:https://example.com/', 'chrome://settings', 'devtools://devtools/bundled/x.html',
  ]) {
    assert.equal(verdict(raw), 'scheme', raw);
  }
});

test('credentials in the url are refused', () => {
  for (const raw of ['https://user@example.com/', 'https://user:secret@example.com/', 'https://:secret@example.com/']) {
    assert.equal(verdict(raw), 'credentials', raw);
  }
});

test('loopback hosts in every spelling are refused', () => {
  for (const raw of [
    'http://localhost/', 'http://localhost:3000/', 'http://LOCALHOST/', 'http://localhost./',
    'http://app.localhost/', 'https://tauri.localhost/index.html', 'http://ipc.localhost/cmd',
    'http://127.0.0.1/', 'http://127.0.0.1:3000/', 'http://127.255.255.254/', 'http://127.1/',
    'http://0x7f.0.0.1/', 'http://0177.0.0.1/', 'http://2130706433/', 'http://[::1]/', 'http://[::1]:3000/',
    'http://[0:0:0:0:0:0:0:1]/', 'http://[::ffff:127.0.0.1]/', 'http://[::ffff:7f00:1]/',
    'http://0.0.0.0/', 'http://0.0.0.0:3000/', 'http://[::]/', 'http://0/',
  ]) {
    assert.notEqual(verdict(raw), null, raw);
  }
  assert.equal(verdict('http://127.0.0.1/'), 'private_address');
  assert.equal(verdict('http://localhost/'), 'local_name');
});

test('private, link-local and shared ranges are refused', () => {
  for (const raw of [
    'http://10.0.0.1/', 'http://10.255.255.255/', 'http://172.16.0.1/', 'http://172.31.255.255/',
    'http://192.168.0.1/', 'http://192.168.255.255:8080/', 'http://169.254.0.1/',
    'http://169.254.169.254/latest/meta-data/', 'http://100.64.0.1/', 'http://100.127.255.255/',
    'http://192.0.0.1/', 'http://192.0.2.1/', 'http://198.18.0.1/', 'http://198.19.255.255/',
    'http://198.51.100.1/', 'http://203.0.113.1/', 'http://224.0.0.1/', 'http://239.255.255.250/',
    'http://240.0.0.1/', 'http://255.255.255.255/', 'http://[fe80::1]/', 'http://[febf::1]/',
    'http://[fc00::1]/', 'http://[fd12:3456:789a::1]/', 'http://[fec0::1]/', 'http://[ff02::1]/',
    'http://[2001:db8::1]/', 'http://[2001:0:4136:e378::1]/', 'http://[100::1]/',
    'http://[::ffff:10.0.0.1]/', 'http://[::ffff:192.168.1.1]/', 'http://[64:ff9b::7f00:1]/',
    'http://[64:ff9b::a00:1]/', 'http://[2002:7f00:1::]/', 'http://[2002:c0a8:101::1]/',
  ]) {
    assert.equal(verdict(raw), 'private_address', raw);
  }
});

test('reserved and embedded forms are refused and their neighbours are not', () => {
  for (const raw of [
    'http://192.88.99.1/', 'http://192.88.99.255/', 'http://[3fff::1]/', 'http://[3fff:fff:ffff::1]/',
    'http://[64:ff9b:1::1]/', 'http://[64:ff9b:1:ffff::1]/', 'http://[::ffff:0:7f00:1]/',
    'http://[::ffff:0:a00:1]/', 'http://[::ffff:0:192.168.1.1]/',
  ]) {
    assert.equal(verdict(raw), 'private_address', raw);
  }
  for (const raw of [
    'https://192.88.98.1/', 'https://192.88.100.1/', 'https://[3ffe::1]/', 'https://[3fff:1000::1]/',
    'https://[64:ff9b:2::1]/', 'https://[::ffff:0:808:808]/',
  ]) {
    assert.equal(verdict(raw), null, raw);
  }
});

test('local names are refused', () => {
  for (const raw of [
    'http://wiki.corp/', 'http://nas.home/', 'http://db.private/', 'http://A.B.CORP./', 'http://corp/',
    'http://router/', 'http://intranet/', 'http://printer.local/', 'http://nas.localdomain/',
    'http://service.internal/', 'http://wiki.intranet/', 'http://host.lan/', 'http://x.home.arpa/',
    'http://HOST.LAN./',
  ]) {
    assert.equal(verdict(raw), 'local_name', raw);
  }
});

test("the dashboard's own port is refused for every host", () => {
  assert.equal(verdict('https://example.com:49015/'), 'dashboard_port');
  assert.equal(verdict('http://example.com:49015/'), 'dashboard_port');
  assert.equal(verdict('https://example.com:49016/'), null);
  assert.equal(guard.check('http://example.com/', 'http://127.0.0.1:80/'), 'dashboard_port');
  assert.equal(guard.check('https://example.com:49015/', null), null, 'no pin, nothing to compare');
  assert.equal(guard.check('https://example.com:49015/', new URL(PIN)), 'dashboard_port');
});

test('parse judges the text it is given and normalizes it', () => {
  assert.equal(guard.parse(' https://example.com/a ', PIN).url.href, 'https://example.com/a');
  assert.equal(guard.parse('HTTPS://Example.COM:443/a b', PIN).url.href, 'https://example.com/a%20b');
  assert.deepEqual(guard.parse('not a url', null), { code: 'invalid' });
  assert.deepEqual(guard.parse('', null), { code: 'invalid' });
  assert.deepEqual(guard.parse(42, null), { code: 'invalid' });
  assert.deepEqual(guard.parse('mailto:a@example.com', null), { code: 'scheme' });
  assert.deepEqual(guard.parse('tel:+8212345678', null), { code: 'scheme' });
  assert.deepEqual(guard.parse('myapp://open', null), { code: 'scheme' });
  assert.deepEqual(guard.parse('http://localhost/', null), { code: 'local_name' });
  const long = `https://example.com/${'a'.repeat(guard.MAX_URL)}`;
  assert.deepEqual(guard.parse(long, null), { code: 'too_long' });
});

test('refusal codes are stable words and clip counts characters', () => {
  assert.deepEqual(Object.values(guard.Refusal).sort(), [
    'credentials', 'dashboard_port', 'invalid', 'local_name', 'no_host', 'private_address', 'scheme', 'too_long',
  ]);
  assert.equal(Array.from(guard.clip('é'.repeat(300), 200)).length, 200);
  assert.equal(Array.from(guard.clip('😀'.repeat(300), 200)).length, 200, 'never splits a surrogate pair');
  assert.equal(guard.clip(undefined, 5), '');
});
