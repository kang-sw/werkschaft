'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ui = path.join(__dirname, '../ui');
const read = name => fs.readFileSync(path.join(ui, name), 'utf8');
const css = read('titlebar.css');
const rule = selector => {
  const start = css.indexOf(selector + ' {');
  assert.ok(start >= 0, selector);
  return css.slice(start + selector.length + 2, css.indexOf('}', start));
};

test('native drag declarations belong exclusively to the empty leaf rule', () => {
  const regions = [...css.matchAll(/([^{}]+)\{([^{}]*app-region\s*:[^{}]*)\}/g)];
  assert.equal(regions.length, 1);
  assert.equal(regions[0][1].trim().split('\n').at(-1), '.tb-drag');
  assert.match(regions[0][2], /-webkit-app-region:\s*drag/);
  assert.match(regions[0][2], /(?:^|;)\s*app-region:\s*drag/);
  for (const name of fs.readdirSync(ui).filter(name => /\.(css|html)$/.test(name) && name !== 'titlebar.css')) {
    assert.doesNotMatch(read(name), /app-region\s*:/, name);
  }
});

test('every desktop titlebar places one empty drag leaf beside its controls', () => {
  for (const name of ['index.html', 'python-missing.html', 'strip.html']) {
    const html = read(name);
    assert.match(html, /href="titlebar.css"/);
    assert.equal((html.match(/class="tb-drag"/g) || []).length, 1);
    assert.match(html, /<div class="tb-drag" aria-hidden="true"><\/div>/);
    if (name === 'strip.html') {
      assert.match(html, /<\/div>\s*<div class="tb-drag" aria-hidden="true"><\/div>\s*<div class="caps">/);
    } else {
      assert.match(html, /<\/button><span>Werkschaft<\/span><div class="tb-drag" aria-hidden="true"><\/div><\/header>/);
    }
  }
});

test('flex geometry reserves controls and caption inset before allocating drag space', () => {
  const leaf = rule('.tb-drag');
  assert.match(leaf, /flex:\s*1 1 0/);
  assert.match(leaf, /min-width:\s*0/);
  assert.match(leaf, /align-self:\s*stretch/);
  assert.doesNotMatch(leaf, /position:|inset:|margin:|transform:/);
  const local = rule(':root[data-desktop-titlebar] .local-titlebar');
  assert.match(local, /display:\s*flex/);
  assert.match(local, /align-items:\s*stretch/);
  assert.match(local, /box-sizing:\s*border-box/);
  assert.match(local, /padding:\s*0 calc\(var\(--desktop-caption-inset, 138px\) \+ 8px\) 0 8px/);
  assert.match(rule(':root[data-desktop-titlebar] .local-titlebar > :not(.tb-drag)'), /flex:\s*none/);
  const strip = read('strip.css');
  assert.match(strip, /\.caps\s*\{[^}]*flex:\s*none/);
  assert.match(strip, /\.menus\s*\{[^}]*flex:\s*none/);
  assert.match(strip, /\.caps\s*\{[^}]*visibility:\s*hidden;\s*min-width:\s*138px/);
});
