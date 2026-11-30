'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');

const assets = path.join(__dirname, '../assets');

test('worktree parallel-mode toggle is the rightmost visual heading action', () => {
  const css = fs.readFileSync(path.join(assets, 'dashboard-rail.css'), 'utf8');
  const rule = css.match(/\.rail \.wthd \.rpwt \{([^}]*)\}/);
  assert.ok(rule, 'worktree toggle has a dedicated heading rule');
  assert.match(rule[1], /\border\s*:\s*1\b/, 'toggle follows the heading action cluster visually');
  assert.match(rule[1], /margin-left\s*:\s*auto\b/, 'toggle is flushed to the heading right edge');
  assert.doesNotMatch(rule[1], /:has\s*\(/, 'toggle rule does not add :has()');
});
