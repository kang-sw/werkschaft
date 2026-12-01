'use strict';
// daemon-version.cjs: version cores and SemVer 2.0 precedence.
const test = require('node:test');
const assert = require('node:assert/strict');
const { versionCore, parseVersion, comparePrecedence } = require('../electron/daemon-version.cjs');

test('semver.org §11 precedence chain, every pair', () => {
  const chain = ['1.0.0-alpha', '1.0.0-alpha.1', '1.0.0-alpha.beta', '1.0.0-beta', '1.0.0-beta.2', '1.0.0-beta.11',
    '1.0.0-rc.1', '1.0.0', '2.0.0', '2.1.0', '2.1.1'];
  for (let i = 0; i < chain.length; i++) {
    for (let j = 0; j < chain.length; j++) {
      assert.equal(comparePrecedence(chain[i], chain[j]), Math.sign(i - j), `${chain[i]} vs ${chain[j]}`);
    }
  }
});

test('comparator table', () => {
  const table = [
    // cores compare numerically, before any prerelease
    ['1.9.0', '1.10.0', -1], ['1.0.10', '1.0.9', 1], ['2.0.0-alpha', '1.99.99', 1],
    // release above prerelease of the same core
    ['0.55.1', '0.55.1-canary.3', 1], ['0.55.1-canary.4', '0.55.1', -1], ['0.50.1', '0.50.1-dev', 1],
    // numeric identifiers by value
    ['0.55.1-canary.2', '0.55.1-canary.10', -1], ['0.55.1-canary.1', '0.55.1-canary.2', -1],
    ['1.0.0-99999999999999999999', '1.0.0-100000000000000000000', -1],
    // numeric below alphanumeric; alphanumerics ASCII lexical
    ['1.0.0-1', '1.0.0-a', -1], ['1.0.0-Z', '1.0.0-a', -1], ['1.0.0-alpha', '1.0.0-beta', -1], ['1.0.0-canary.x', '1.0.0-canary.9', 1],
    // more identifiers outrank fewer when the shared ones are equal
    ['1.0.0-canary', '1.0.0-canary.1', -1], ['1.0.0-a.b.c', '1.0.0-a.b', 1],
    // build metadata is ignored; a leading v is accepted (as versionCore does)
    ['1.0.0+build.1', '1.0.0+build.2', 0], ['1.0.0-rc.1+x', '1.0.0-rc.1', 0], ['v1.2.3', '1.2.3', 0],
    ['1.0.0-dev', '1.0.0-dev', 0],
  ];
  for (const [a, b, expected] of table) {
    assert.equal(comparePrecedence(a, b), expected, `${a} vs ${b}`);
    assert.equal(comparePrecedence(b, a), -expected || 0, `${b} vs ${a}`);
  }
});

test('unparseable versions compare as null', () => {
  for (const bad of ['', '1.2', '1.2.3.4', '1.2.x', '1.2.3-', '1.2.3+', '1.2.3-a..b', '1.2.3+build..x', '01.2.3', '1.2.3-01', '1.2.3-a b', null, undefined, 7]) {
    assert.equal(comparePrecedence(bad, '1.2.3'), null, String(bad));
    assert.equal(comparePrecedence('1.2.3', bad), null, String(bad));
  }
});

test('parseVersion accepts whatever versionCore accepts', () => {
  for (const text of ['0.50.1-dev', 'v1.2.3', '1.2.3-canary.1', '1.2.3-a-b.c']) {
    assert.ok(versionCore(text), text);
    assert.deepEqual(parseVersion(text).core, versionCore(text));
  }
  assert.deepEqual(parseVersion('1.2.3-canary.4+sha.abc'), { core: [1, 2, 3], prerelease: ['canary', '4'] });
  assert.deepEqual(parseVersion('1.2.3'), { core: [1, 2, 3], prerelease: [] });
});
