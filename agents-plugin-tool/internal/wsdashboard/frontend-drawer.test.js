const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const js = fs.readFileSync(path.join(__dirname, 'assets/dashboard-drawer.js'), 'utf8');
const css = fs.readFileSync(path.join(__dirname, 'assets/dashboard-drawer.css'), 'utf8');
function section(start, end) {
  const a = js.indexOf(start), b = js.indexOf(end, a);
  assert.ok(a >= 0 && b > a, start);
  return js.slice(a, b);
}

test('tracker geometry retains header and composer clearance', () => {
  let bottom = 48, top = 800, shown = true;
  const c = vm.createContext({ drheader: { getBoundingClientRect: () => ({ bottom }) },
    window: { innerHeight: 1080 }, $: () => ({ getBoundingClientRect: () => ({ top }) }), visible: () => shown });
  vm.runInContext(section('  function drHeaderBottom()', '  function drAnnounce()'), c);
  assert.equal(c.drHeaderBottom(), 48);
  assert.equal(c.drMax(), 712);
  bottom = 80; assert.equal(c.drMax(), 680);
  shown = false; assert.equal(c.drMax(), 1000);
  shown = true; top = 90; assert.equal(c.drMax(), 0);
  c.drheader = null; assert.equal(c.drHeaderBottom(), 0);
});

test('tracker coordination announces once without mounting retired search chrome', () => {
  const events = [], writes = [];
  const c = vm.createContext({ doc: { querySelector: () => null, dispatchEvent: e => events.push(e.type),
    documentElement: { style: { setProperty: (...args) => writes.push(args) } } }, CustomEvent: function(type) { this.type = type; } });
  vm.runInContext(js, c);
  c.drAnnounce();
  assert.deepEqual(events, ['ws:drawer-open']);
  assert.deepEqual(writes, [['--drhw', '0px']]);
  const tmpl = fs.readFileSync(path.join(__dirname, 'assets/dashboard.tmpl'), 'utf8');
  assert.doesNotMatch(tmpl, /id="(?:drawer|shandle|drclip|drsheet|drfold|tkqpop)"/);
  assert.doesNotMatch(js + css, /shandle|drfold|\.drawer\.open\.search/);
  assert.match(css, /@media \(min-width: 1600px\)\s*{\s*\.dash:not\(\.index\) { --tkmaxw: none; }/);
});
