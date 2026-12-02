const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.join(__dirname, '../assets');
const source = fs.readFileSync(path.join(assets, 'dashboard-shell-host.js'), 'utf8');
const block = source.slice(source.indexOf('  var shCaptionInset'), source.indexOf('  var shSettingsDialog'));
const events = {}, clicks = {}, attrs = new Set(), properties = new Map();
let writes = 0, broadcasts = 0, home = 0, popup;
const context = { shell: true, Number, root: {
  hasAttribute: key => attrs.has(key), removeAttribute: key => attrs.delete(key),
  style: {setProperty: (key, value) => { properties.set(key, value); writes++; }}
}, $: id => ({addEventListener: (_, fn) => {clicks[id] = fn;}, getBoundingClientRect: () => ({left: 12, bottom: 36})}),
window: {addEventListener: (name, fn) => {events[name] = fn;}, __wsDesktopTitlebar: {popup: value => {popup = value;}}},
railHome: () => {home++;}, shTop: {style: {transform: 'translateY(-100px)'}},
shFrames: [{id: 1}, {id: 2}], shSettings: () => {broadcasts++;}, shSettingsEntry: null };
vm.createContext(context); vm.runInContext(block, context);
const change = detail => events['ws-titlebar-change']({detail});
change({inset: 138}); clicks['desktop-home'](); clicks['desktop-menu']();
assert.equal(writes, 0); assert.equal(home, 0); assert.equal(popup, undefined);
attrs.add('data-desktop-titlebar'); attrs.add('data-fscrolled');
change({inset: 138, height: 36, maximized: false});
assert.equal(properties.get('--desktop-caption-inset'), '138px');
assert.equal(broadcasts, 2); assert.equal(context.shTop.style.transform, '');
assert.equal(attrs.has('data-fscrolled'), false);
change({inset: 138, height: 36, maximized: true});
assert.equal(writes, 1); assert.equal(broadcasts, 2);
for (const inset of [-1, NaN, Infinity, 'invalid']) change({inset});
assert.equal(writes, 1);
change({inset: 92}); assert.equal(writes, 2); assert.equal(broadcasts, 4);
clicks['desktop-home'](); clicks['desktop-menu']();
assert.equal(home, 1); assert.equal(popup.x, 12); assert.equal(popup.y, 36);
console.log('titlebar gating, zoom, duplicate-update cost, Home and popup passed');

const scrollSource = source.slice(source.indexOf('  function shScroll(ent)'), source.indexOf('  function shSearch()'));
let scrollWrites = 0;
context.shTop.style = {get transform() {return '';}, set transform(value) {scrollWrites++;}};
context.shBody = null;
vm.runInContext(scrollSource, context);
context.shScroll({y: 100}); context.shScroll({y: 200});
assert.equal(scrollWrites, 0, 'unified scrolling leaves settled topbar untouched');
