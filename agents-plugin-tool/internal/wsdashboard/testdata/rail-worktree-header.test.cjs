'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');

const assets = path.join(__dirname, '../assets');
const css = readAssetSource('wsdashboard', 'dashboard-rail.css');
const template = fs.readFileSync(path.join(assets, 'dashboard.tmpl'), 'utf8');
const rule = selector => {
  const found = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(m => m[1].trim().split(/,\s*/).includes(selector));
  assert.ok(found.length, selector);
  return found.at(-1)[2];
};

test('worktree close stays dimly visible and brightens with danger ink on hover and focus', () => {
  const resting = rule('.rail .wthd .rdel');
  assert.match(resting, /opacity: \.6;/);
  assert.match(resting, /color: var\(--wb-muted-fg\)/);
  assert.doesNotMatch(resting, /display: none|visibility: hidden/);
  for (const state of [':hover', ':focus-visible']) {
    const active = rule('.rail .wthd .rdel' + state);
    assert.match(active, /opacity: 1;/);
    assert.match(active, /color: var\(--wb-fail\)/);
  }
});

test('non-removable rows omit the close button rather than rendering an empty slot', () => {
  assert.match(template, /{{if and \.Deletable \$\.CanAdd}}<button[^>]*class="rdel"[^>]*>{{icon "x"}}<\/button>{{end}}/);
  assert.doesNotMatch(template, /class="rdel"[^>]*(?:hidden|disabled|style=)/);
  assert.doesNotMatch(css, /\.rdel[^{}]*\{[^}]*(?:visibility:\s*hidden|display:\s*none)/);
});

test('all worktree labels share a bounded container separate from actions', () => {
  const labels = [...template.matchAll(/<span class="wt-label">(.*?)<\/span><\/span>/g)];
  assert.equal(labels.length, 3, 'accepted, rejected and pending worktrees');
  for (const [, label] of labels) {
    assert.match(label, /^<span class="br">/);
    assert.match(label, /<span class="wf">/);
    assert.doesNotMatch(label, /<button|rficons/);
  }
  const container = rule('.rail .wthd .wt-label');
  assert.match(container, /flex: 0 1 auto;/);
  assert.match(container, /min-width: 0;/);
  assert.match(container, /overflow: hidden;/);
  assert.match(rule('.rail .rficons'), /flex: none;/);
});

test('branch keeps its intrinsic width until it alone fills the label container', () => {
  const branch = rule('.rail .wthd .br');
  // The folder shrinks 1000 times as fast, so it gives up its width first.
  assert.match(branch, /flex: 0 1000 auto;/);
  assert.match(branch, /max-width: 100%;/);
  const folder = rule('.rail .wthd .wf');
  assert.match(folder, /flex: 0 1000000 auto;/);
  for (const label of [branch, folder]) {
    assert.match(label, /min-width: 0;/);
    assert.match(label, /overflow: hidden;/);
    assert.match(label, /text-overflow: ellipsis;/);
    assert.match(label, /white-space: nowrap;/);
  }
});
