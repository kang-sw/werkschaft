'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const about = require('../electron/about.cjs');
const { LEGAL_COPYRIGHT } = require('../scripts/package-app.cjs');

test('runtime copyright equals the packaging copyright', () => {
  assert.equal(about.LEGAL_COPYRIGHT, LEGAL_COPYRIGHT);
});

test('noticesPath prefers resources, falls back to the repo root only in dev', () => {
  const res = path.join('r', 'THIRD_PARTY_NOTICES.md'), dev = path.join('d', 'THIRD_PARTY_NOTICES.md');
  const only = (...files) => (file) => files.includes(file);
  assert.equal(about.noticesPath({ isPackaged: true, resourcesPath: 'r', devRoot: 'd', existsSync: only(res, dev) }), res);
  assert.equal(about.noticesPath({ isPackaged: false, resourcesPath: 'r', devRoot: 'd', existsSync: only(dev) }), dev);
  assert.equal(about.noticesPath({ isPackaged: true, resourcesPath: 'r', devRoot: 'd', existsSync: only(dev) }), null);
  assert.equal(about.noticesPath({ isPackaged: true, existsSync: () => { throw new Error('x'); } }), null);
});
