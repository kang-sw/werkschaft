// Pure Node: reuse the existing whiteboard DOM fixture, never a ws executable.
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const path = require('node:path');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const wb = path.join(__dirname, '../wswhiteboard');
const prelude = fs.readFileSync(path.join(wb, 'check_form_test.go'), 'utf8').split('const formPrelude = `')[1].split('`')[0];
const contract = fs.readFileSync(path.join(wb, 'stream_script_test.go'), 'utf8');
const domPrelude = contract.split('const historyDOMPrelude = `')[1].split('`')[0];
const setup = domPrelude + contract.split('` + historyDOMPrelude + `')[1].split('` + string(asset) + `')[0];
const regression = contract.split('` + string(asset) + `')[1].split('\n`')[0];
const scheduler = readAssetSource('wswhiteboard', 'layout-phase.js') + '\n';
const asset = scheduler + readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;');
// The timeout guards one synchronous VM entry against a hang; it is not a budget
// for a whole scenario, whose fake-DOM cost grows with rows and host load.
const guard = { timeout: 10000 };
function run(source) { vm.runInNewContext(source, { console }, guard); }

test('history retains gap, pending-height, navigation, restore and auto-fold contracts', () => {
  run("var BOARD='',BODY_CLASS='';" + prelude + setup + asset.replace('h._wbHistoryFilling = true;\n      if (topicVisible(h, snap)) resume(h); else fillLater(h);', '') + regression);
});

test('watchBoard subscriptions defer visibility and scroller probes into one read phase', () => {
  const frames = [], order = [];
  const style = { set overflowAnchor(value) { order.push('write:owner'); } };
  const scroller = { style, scrollTop: 0, addEventListener() {} };
  const body = {}, documentElement = { style };
  const window = { document: { body, documentElement, scrollingElement: scroller },
    requestAnimationFrame(fn) { frames.push(fn); }, addEventListener() {},
    IntersectionObserver: class { observe() {} unobserve() {} },
    getComputedStyle() { order.push('read:scroller'); return { overflowY: 'auto' }; }
  };
  const context = { window }; vm.createContext(context);
  // The same viewKit cut as runViewKit in view_kit_test.go.
  vm.runInContext(scheduler + asset.match(/\n  function viewKit\(win\) \{[^]*?\n  \}\n/)[0] + '\nthis.kit = viewKit(window);', context);
  const parent = { parentElement: body, scrollHeight: 1000, clientHeight: 100, classList: { contains: () => false } };
  for (let i = 0; i < 27; i++) context.kit.watch({ isConnected: true, parentElement: parent, checkVisibility() { order.push('read:visibility'); return true; } });
  assert.deepEqual(order, []);
  assert.equal(frames.length, 1);
  parent.style = style; parent.scrollTop = 0; parent.addEventListener = () => {};
  frames.shift()();
  assert.equal(order.filter(x => x === 'read:visibility').length, 27);
  assert.equal(order.at(-1), 'write:owner');
  assert.equal(order.filter(x => x === 'write:owner').length, 1);
});

test('27-topic initial history batches writes before reads and coalesces late resumes', () => {
  const context = vm.createContext({ console });
  const step = source => vm.runInContext(source, context, guard);
  step("var BOARD='',BODY_CLASS='';" + prelude + setup + `
var histories=[];for(var i=0;i<27;i++)histories.push(board(gap(rows(1,200,7),true)+row(201,20)));
// A browser frame handle is truthy and cancellable, and the 4 ms measurement
// budget reads a frozen clock, so only the 64-row budget bounds a round.
var rafs=new Map(),rafID=0;
window.requestAnimationFrame=function(fn){rafs.set(++rafID,fn);frames.push(fn);return rafID;};
window.cancelAnimationFrame=function(id){var i=frames.indexOf(rafs.get(id));rafs.delete(id);if(i>=0)frames.splice(i,1);};
window.performance={now:function(){return 0;}};
root=new E('div');histories.forEach(function(h){root.appendChild(h.closest('.topic'));});
var dirty=false,flushes=0,reads=0,baseInsert=E.prototype.insertBefore,baseRect=E.prototype.getBoundingClientRect;
E.prototype.insertBefore=function(n,b){dirty=true;return baseInsert.call(this,n,b);};
E.prototype.getBoundingClientRect=function(){reads++;if(dirty){flushes++;dirty=false;}return baseRect.call(this);};
` + asset + `
flush();
// Each topic's own tail read spends the same budget first: 27 + 32 + 5 = 64.
check('round 1 shares 64 measured rows across topics',histories.map(function(h){return liveIDs(h).length;}),[33,6].concat(Array(25).fill(1)));
`);
  // At most a resume frame and a scheduler frame per 64-row round, plus two:
  // a fill that never settles fails here instead of running into the guard.
  const cap = 2 * Math.ceil(27 * 140 / 64) + 2;
  for (let i = 0; i < cap && context.frames.length; i++) step('flush()');
  step(`
var queued=window.wsLayoutScheduler.pending();
check('initial fill settles within its frame cap',[frames.length,queued.reads,queued.writes,queued.postReads,queued.trailingWrites,queued.frame],[0,0,0,0,0,false]);
check('27 exact bottom windows',histories.map(function(h){return liveIDs(h).length;}),Array(27).fill(141));
// Each global-budget round batches admission and anchor compensation.
check('batch layout flushes bounded per 64-row round',flushes<=2*Math.ceil(27*140/64)+2,true);
check('history events fired after sliced fill',loads>=27,true);
var prior=loads;histories.forEach(function(h){h._wbHistoryObserver.fn();h._wbHistoryObserver.fn();});flush();flush();
check('settled resize does not add rows or notifications',loads,prior);
// A pending frame stays the final admitted row; repeated resize reports share its frames.
var panel='<article class="wb-entry panel" id="e12" data-entry="e12"><div class="entry-panel" data-open><div class="entry-body"><iframe class="doc-frame"></iframe></div></div></article>';
h=board(gap(row(11,600)+row(12,500,panel)+row(13,100),true)+row(14,50));window.wbHistory.init(document);
flush();
check('unknown height returns speculative older rows',liveIDs(h),['e12','e13','e14']);
flush();var start=frames.length;h.querySelector('.doc-frame').style.height='500px';h._wbHistoryObserver.fn();var first=frames.length;h._wbHistoryObserver.fn();
// One frame resumes the fill and one is the scheduler's rolling read; a repeat adds neither.
check('late height reports coalesce',[first-start,frames.length-first],[2,0]);flush();flush();
check('late height reaches exact window',liveIDs(h),['e11','e12','e13','e14']);
if(bad.length)throw Error(bad.join('\\n'));
`);
});
