'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');
const { findForbiddenHas } = require('./css-forbidden-has.cjs');

const assets = path.join(__dirname, '../assets');
const railPart1 = fs.readFileSync(path.join(assets, 'dashboard-rail.css'), 'utf8');
const railPart2 = fs.readFileSync(path.join(assets, 'dashboard-rail-tree.css'), 'utf8');
const railCSS = readAssetSource('wsdashboard', 'dashboard-rail.css');
const overlayCSS = fs.readFileSync(path.join(assets, 'dashboard-rail-overlays.css'), 'utf8');
const popCSS = fs.readFileSync(path.join(assets, 'dashboard-rail-popovers.css'), 'utf8');

const rule = (css, selector) => {
  const found = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(m => m[1].trim().split(/,\s*/).includes(selector));
  assert.ok(found.length, selector);
  return found.map(m => m[2]).join(' ');
};

test('rail list prevents horizontal scroll and constrains descendant widths', () => {
  const rlist = rule(railCSS, '.rail .rlist');
  assert.match(rlist, /overflow-x:\s*hidden;/);
  assert.match(rlist, /overflow-y:\s*auto;/);
  assert.match(rlist, /min-width:\s*0;/);

  const nm = rule(railCSS, '.rail .wsbar .nm');
  assert.match(nm, /min-width:\s*0;/);
  assert.match(nm, /overflow:\s*hidden;/);
  assert.match(nm, /text-overflow:\s*ellipsis;/);
  assert.match(nm, /white-space:\s*nowrap;/);

  assert.match(rule(railCSS, '.rail .wstog'), /overflow:\s*hidden;/);

  const wthd = rule(railCSS, '.rail .wthd');
  assert.match(wthd, /min-width:\s*0;/);
  assert.match(wthd, /max-width:\s*100%;/);
  assert.match(wthd, /box-sizing:\s*border-box;/);
  assert.match(wthd, /outline-offset:\s*-2px;/);

  for (const sel of ['.rail .rl', '.rail .drtail', '.rail .drmsg']) {
    const body = rule(railCSS, sel);
    assert.match(body, /min-width:\s*0;/, sel);
    assert.match(body, /overflow:\s*hidden;/, sel);
  }
  assert.match(rule(railCSS, '.rail .rl'), /flex:\s*0 1 auto;/);
  assert.match(rule(railCSS, '.rail .drtail'), /flex:\s*1 1 0;/);

  assert.match(rule(popCSS, '.rail .unreg-filter'), /box-sizing:\s*border-box;/);
});

test('session links retain their left overhang room, squad leader badge, and clipping boundary', () => {
  const rl = rule(railCSS, '.rail .rl');
  assert.match(rl, /overflow:\s*hidden;/, 'session link still clips its row contents');
  assert.match(rl, /padding:\s*5px 0 5px 5px;/, 'left padding preserves the spinner/badge overhang room');
  assert.match(rl, /margin-left:\s*-5px;/, 'negative margin preserves the row width after adding left room');

  const sqov = rule(railCSS, '.rail .sq-ov');
  assert.match(sqov, /position:\s*absolute;/, 'squad leader overlay causes zero layout shift');
  assert.match(sqov, /top:\s*-4\.5px;/, 'squad leader overlay sits within .rl top padding');
  assert.match(sqov, /left:\s*-4\.5px;/, 'squad leader overlay sits within .rl left padding');
  assert.match(sqov, /z-index:\s*4;/, 'squad leader overlay sits above .hbr and .remote-dot');
  assert.doesNotMatch(railCSS, /\.rail\s+\.sqb\b/, 'obsolete .sqb CSS removed');
  assert.doesNotMatch(railCSS, /\.rail\s+\.hstar\b/, 'retired favorite badge CSS removed');
});

test('rail stylesheets stay below 40,960 B and avoid high-cost :has() selectors', () => {
  assert.ok(Buffer.byteLength(railPart1) < 40960, `dashboard-rail.css is ${Buffer.byteLength(railPart1)} B`);
  assert.ok(Buffer.byteLength(railPart2) < 40960, `dashboard-rail-tree.css is ${Buffer.byteLength(railPart2)} B`);
  assert.ok(Buffer.byteLength(overlayCSS) < 40960, `dashboard-rail-overlays.css is ${Buffer.byteLength(overlayCSS)} B`);
  assert.ok(Buffer.byteLength(popCSS) < 40960, `dashboard-rail-popovers.css is ${Buffer.byteLength(popCSS)} B`);
  assert.deepEqual(findForbiddenHas(railCSS, 'dashboard-rail.css'), []);
  assert.deepEqual(findForbiddenHas(overlayCSS, 'dashboard-rail-overlays.css'), []);
  assert.deepEqual(findForbiddenHas(popCSS, 'dashboard-rail-popovers.css'), []);
});
