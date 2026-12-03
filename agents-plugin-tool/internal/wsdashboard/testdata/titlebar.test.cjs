const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.join(__dirname, '../assets');
const source = fs.readFileSync(path.join(assets, 'dashboard-shell-host.js'), 'utf8');
const block = source.slice(source.indexOf('  var shCaptionInset'), source.indexOf('  var shSettingsDialog'));
const events = {}, clicks = {}, attrs = new Map(), properties = new Map(), maxAttrs = new Map();
let writes = 0, broadcasts = 0, home = 0, popup, capCalls = [];
const maxBtn = { setAttribute: (k, v) => maxAttrs.set(k, v) };
const context = { shell: true, Number, root: {
  hasAttribute: key => attrs.has(key),
  getAttribute: key => (attrs.has(key) ? attrs.get(key) : null),
  setAttribute: (key, value) => attrs.set(key, String(value)),
  removeAttribute: key => attrs.delete(key),
  style: {setProperty: (key, value) => { properties.set(key, value); writes++; }}
}, $: id => ({
  addEventListener: (_, fn) => {clicks[id] = fn;},
  getBoundingClientRect: () => ({left: 12, bottom: 36}),
  querySelector: sel => (id === 'desktop-caps' && sel === '.desktop-cap.max' ? maxBtn : null),
}),
window: {addEventListener: (name, fn) => {events[name] = fn;}, __wsDesktopTitlebar: {
  popup: value => {popup = value;},
  minimize: () => {capCalls.push('minimize');},
  toggleMaximize: () => {capCalls.push('toggleMaximize');},
  close: () => {capCalls.push('close');},
}},
railHome: () => {home++;}, shTop: {style: {transform: 'translateY(-100px)'}},
shFrames: [{id: 1}, {id: 2}], shSettings: () => {broadcasts++;}, shSettingsEntry: null };
vm.createContext(context); vm.runInContext(block, context);
const change = detail => events['ws-titlebar-change']({detail});
change({inset: 138}); clicks['desktop-home'](); clicks['desktop-menu']();
clicks['desktop-caps']({target: {closest: () => ({getAttribute: () => 'minimize'})}});
assert.equal(writes, 0); assert.equal(home, 0); assert.equal(popup, undefined); assert.deepEqual(capCalls, []);
attrs.set('data-desktop-titlebar', 'win32'); attrs.set('data-fscrolled', '');
change({inset: 138, height: 36, maximized: false});
assert.equal(properties.get('--desktop-caption-inset'), '138px');
assert.equal(broadcasts, 2); assert.equal(context.shTop.style.transform, '');
assert.equal(attrs.has('data-fscrolled'), false);
assert.equal(attrs.has('data-desktop-maximized'), false);
assert.equal(maxAttrs.get('aria-label'), 'Maximize');
change({inset: 138, height: 36, maximized: true});
assert.equal(writes, 1); assert.equal(broadcasts, 2);
assert.equal(attrs.get('data-desktop-maximized'), '1');
assert.equal(maxAttrs.get('aria-label'), 'Restore');
clicks['desktop-caps']({target: {closest: () => ({getAttribute: () => 'minimize'})}});
assert.deepEqual(capCalls, [], 'Windows mode ignores Linux caption clicks');
attrs.set('data-desktop-titlebar', 'linux');
for (const cap of ['minimize', 'toggle-maximize', 'close']) {
  clicks['desktop-caps']({target: {closest: () => ({getAttribute: () => cap})}});
}
assert.deepEqual(capCalls, ['minimize', 'toggleMaximize', 'close']);
for (const inset of [-1, NaN, Infinity, 'invalid']) change({inset});
assert.equal(writes, 1);
change({inset: 92}); assert.equal(writes, 2); assert.equal(broadcasts, 4);
clicks['desktop-home'](); clicks['desktop-menu']();
assert.equal(home, 1); assert.equal(popup.x, 12); assert.equal(popup.y, 36);
console.log('titlebar gating, zoom, duplicate-update cost, Home, popup and Linux caps passed');

const scrollSource = source.slice(source.indexOf('  function shScroll(ent)'), source.indexOf('  function shSearch()'));
let scrollWrites = 0;
context.shTop.style = {get transform() {return '';}, set transform(value) {scrollWrites++;}};
context.shBody = null;
vm.runInContext(scrollSource, context);
context.shScroll({y: 100}); context.shScroll({y: 200});
assert.equal(scrollWrites, 0, 'unified scrolling leaves settled topbar untouched');

const test = require('node:test');
const css = fs.readFileSync(path.join(assets, 'dashboard-ide-shell.css'), 'utf8');
const shellCSS = fs.readFileSync(path.join(assets, 'dashboard-shell.css'), 'utf8');
const captionCSS = [
  fs.readFileSync(path.join(assets, 'dashboard-companion-rig-studio.css'), 'utf8'),
  fs.readFileSync(path.join(assets, 'login-gate.css'), 'utf8'),
  fs.readFileSync(path.join(__dirname, '../../../desktop/ui/titlebar.css'), 'utf8'),
];
const rules = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)];
const shellRules = [...shellCSS.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)];
function rule(selector) {
  const found = rules.find(r => r[1].trim() === selector || r[1].trim().split(/,\s*(?=:root)/).includes(selector));
  assert.ok(found, selector);
  return found[2];
}
function shellRule(selector) {
  const found = shellRules.find(r => r[1].trim() === selector || r[1].trim().split(/,\s*/).includes(selector));
  assert.ok(found, selector);
  return found[2];
}
function selectorSpecificity(selector) {
  const withoutPseudoElements = selector.replace(/::[-\w]+/g, '');
  const ids = (withoutPseudoElements.match(/#[\w-]+/g) || []).length;
  const classes = (withoutPseudoElements.match(/\.[\w-]+|\[[^\]]+\]|:(?!:)[\w-]+(?:\([^)]*\))?/g) || []).length;
  const elements = (withoutPseudoElements.replace(/#[\w-]+|\.[\w-]+|\[[^\]]+\]|:(?!:)[\w-]+(?:\([^)]*\))?/g, ' ').match(/\b[a-zA-Z][\w-]*/g) || []).length;
  return [ids, classes, elements];
}
function specificityAtLeast(close, generic) {
  const a = selectorSpecificity(close), b = selectorSpecificity(generic);
  return a[0] > b[0] || (a[0] === b[0] && (a[1] > b[1] || (a[1] === b[1] && a[2] >= b[2])));
}
const desktop = ':root[data-shell][data-desktop-titlebar]';
test('left client island is bounded by content and accepts input without ancestor clipping', () => {
  const left = rule(desktop + ' .dwrap > .top > .top-left');
  for (const declaration of ['justify-self: start', 'width: fit-content', 'max-width: 100%', 'overflow: visible', 'pointer-events: auto', '-webkit-app-region: no-drag']) {
    assert.ok(left.includes(declaration), declaration);
  }
  assert.match(rule(desktop + ' .top-left *'), /-webkit-app-region: no-drag/);
  // The wildcard includes nested spans as well as buttons and dynamically
  // mirrored or editing controls; no tag/role allowlist can omit a status.
  const template = fs.readFileSync(path.join(assets, 'dashboard.tmpl'), 'utf8');
  for (const item of ['desktop-home', 'desktop-menu', 'tph-id', 'tph-branch', 'tph-chips', 'chip policy', 'sse', 'snm', 'sren']) {
    assert.ok(template.includes(item), item + ' still exists in the covered titlebar');
  }
  assert.match(rule(desktop + '[data-fdim] .dwrap > .top > .top-left'), /pointer-events: none/);
});
test('empty titlebar space drags while search and iframe handles retain client hit targets', () => {
  assert.match(rule(desktop + ' .dwrap > .top'), /pointer-events: none/);
  const strip = rule(desktop + ' .dwrap > .top > .desktop-drag-strip');
  assert.match(strip, /pointer-events: auto/);
  assert.match(strip, /-webkit-app-region: drag/);
  assert.ok(strip.includes('var(--sh-right-w, 0px) + 34px'));
  for (const selector of [' .dwrap > .top > .top-center']) {
    assert.match(rule(desktop + selector), /pointer-events: auto/);
    assert.match(rule(desktop + '[data-fdim]' + selector), /pointer-events: none/);
  }
  const template = fs.readFileSync(path.join(assets, 'dashboard.tmpl'), 'utf8');
  assert.match(template, /<button[^>]+id="tkqs"/);
  assert.match(css, /\.top :is\(button, a, input, select, textarea, \[role="button"\], \[contenteditable\]\) \{ -webkit-app-region: no-drag/);
  assert.match(rule(':root[data-shell] .dwrap > .top > .top-right'), /pointer-events: none/);
  assert.match(shellCSS, /\.top-center > \* \{ pointer-events: auto/);
  const bridge = fs.readFileSync(path.join(assets, 'dashboard-shell-bridge.js'), 'utf8');
  assert.ok(bridge.includes('if (t.closest("#tkqs")) { e.preventDefault(); shSearch(); return; }'));
});

test('headerless shell-owned titlebar keeps the drag strip scoped to desktop chrome', () => {
  const ownHide = shellRule(':root[data-shell] .dwrap > .top.sh-own > :not(.back):not(.tcen):not(.top-left):not(.top-center):not(.top-right):not(.desktop-drag-strip)');
  assert.match(ownHide, /display: none/);
  assert.match(rule('.desktop-drag-strip'), /display: none/);
  const desktopStrip = rule(desktop + ' .dwrap > .top > .desktop-drag-strip');
  assert.match(desktopStrip, /display: block/);
  assert.match(desktopStrip, /pointer-events: auto/);
  assert.match(desktopStrip, /-webkit-app-region: drag/);
  assert.match(desktopStrip, /position: absolute/);
  assert.match(desktopStrip, /left: 0/);
  assert.match(desktopStrip, /top: 0/);
  assert.match(desktopStrip, /bottom: 0/);
});
test('mirrored header keeps delegated copy and rename behavior after replacement', () => {
  const actions = fs.readFileSync(path.join(assets, 'dashboard-actions.js'), 'utf8');
  const fn = actions.slice(actions.indexOf('  function labelClick(t)'), actions.indexOf('  // labelHead is'));
  const calls = [];
  const sn = {};
  const env = {copyText: v => calls.push(['copy', v]), labelHead: v => v, labelStart: v => calls.push(['rename', v])};
  vm.createContext(env); vm.runInContext(fn, env);
  for (let replacement = 0; replacement < 2; replacement++) {
    env.labelClick({closest: s => s === '.sname' ? sn : s === '.snm' ? {getAttribute: () => 'session-address'} : null});
    env.labelClick({closest: s => s === '.sname' ? sn : s === '.sren' ? {} : null});
  }
  assert.equal(calls.length, 4);
  assert.deepEqual(calls[0], ['copy', 'session-address']);
  assert.deepEqual(calls[1], ['rename', sn]);
  assert.ok(actions.includes('if (h && h.contains(e.target)) labelClick(e.target);'));
  assert.ok(source.includes('swap("head", "f" + shSeq, html);'));
});


test('frame popovers keep their stacking and disable native drag hit testing', () => {
  for (const state of ['data-fpopover', 'data-fdim']) {
    assert.ok(shellCSS.includes(':root[data-shell][' + state + '] .frames { z-index: var(--z-'));
  }
  const inactive = rule(`${desktop}:is([data-fpopover], [data-fdim]) .top,
${desktop}:is([data-fpopover], [data-fdim]) .top *`);
  assert.match(inactive, /-webkit-app-region: no-drag/);
});

test('Linux custom caption controls live outside .dwrap above --z-modal with 46px rectangular geometry', () => {
  const template = fs.readFileSync(path.join(assets, 'dashboard.tmpl'), 'utf8');
  const shellTmpl = template.slice(template.indexOf('{{define "shell"}}'), template.indexOf('{{define "railbtn"}}'));
  const dwrapClose = shellTmpl.indexOf('{{template "memopad"}}</div></div>');
  const capsAt = shellTmpl.indexOf('id="desktop-caps"');
  assert.ok(dwrapClose > 0 && capsAt > dwrapClose, 'desktop-caps lives outside .dwrap');
  assert.match(rule('.desktop-caps'), /display: none/);
  const caps = rule(':root[data-desktop-titlebar="linux"] .desktop-caps');
  for (const decl of ['position: fixed', 'top: 0', 'right: 0', 'z-index: calc(var(--z-modal, 70) + 10)', 'pointer-events: auto', '-webkit-app-region: no-drag']) {
    assert.ok(caps.includes(decl), decl);
  }
  const cap = rule(':root[data-desktop-titlebar="linux"] .desktop-cap');
  for (const decl of ['width: 46px', 'height: 100%', 'border-radius: 0', '-webkit-app-region: no-drag']) {
    assert.ok(cap.includes(decl), decl);
  }
  assert.match(rule(':root[data-desktop-titlebar="linux"] .desktop-cap.desktop-cap-close:hover'), /background: #c42b1c/);
});

test('Linux close caption keeps generic hover/active specificity in light and dark themes', () => {
  const genericLight = ':root[data-desktop-titlebar="linux"] .desktop-cap:hover';
  const genericDark = ':root:not([data-theme="light"])[data-desktop-titlebar="linux"] .desktop-cap:hover';
  const closeLight = ':root[data-desktop-titlebar="linux"] .desktop-cap.desktop-cap-close:hover';
  const closeActive = ':root[data-desktop-titlebar="linux"] .desktop-cap.desktop-cap-close:active';
  assert.ok(specificityAtLeast(closeLight, genericLight));
  assert.ok(specificityAtLeast(closeActive, ':root[data-desktop-titlebar="linux"] .desktop-cap:active'));
  assert.ok(specificityAtLeast(closeLight, genericDark));
  for (const cssText of [css, ...captionCSS]) {
    assert.ok(cssText.includes(closeLight), 'close hover selector keeps both cap classes');
    assert.ok(cssText.includes(closeActive), 'close active selector keeps both cap classes');
  }
  assert.ok(captionCSS[2].includes(genericDark), 'desktop fallback keeps its dark generic rule');
});
