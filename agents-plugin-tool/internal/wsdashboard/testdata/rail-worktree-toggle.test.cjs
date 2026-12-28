'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');

const assets = path.join(__dirname, '../assets');

test('worktree parallel-mode toggle sits in the right-aligned heading action cluster', () => {
  const css = readAssetSource('wsdashboard', 'dashboard-rail.css');
  const tmpl = fs.readFileSync(path.join(assets, 'dashboard.tmpl'), 'utf8');
  const rficons = css.match(/\.rail \.wthd \.rficons \{([^}]*)\}/);
  assert.ok(rficons, 'heading fold icons have a dedicated rule');
  assert.match(rficons[1], /margin-left\s*:\s*0\b/, 'the cluster adds no gap of its own');
  assert.match(readAssetSource('wsdashboard', 'dashboard-rail-overlays.css'), /\.rail \.wthd \.d-wtspace \{[^}]*flex: 1 1 0;/, 'a growing spacer flushes the right-side heading cluster to the right edge');
  assert.match(tmpl, /<span class="d-wtspace"><\/span>(?:(?!class="wthd)[^\n])*\{\{template "rficons" \.\}\}<button type="button" class="rpwt\b/, 'the spacer precedes the cluster in its heading');
  const rule = css.match(/\.rail \.wthd \.rpwt \{([^}]*)\}/);
  assert.ok(rule, 'worktree toggle has a dedicated heading rule');
  assert.doesNotMatch(rule[1], /:has\s*\(/, 'toggle rule does not add :has()');
  assert.match(tmpl, /\{\{template "rficons" \.\}\}<button type="button" class="rpwt\b/, 'toggle immediately follows the right-aligned fold icons in DOM order');
});
