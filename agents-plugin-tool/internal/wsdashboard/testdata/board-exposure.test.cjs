// Offline contracts: only shipped JS in node:vm, no daemon or child process.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const sharedGo = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/view_kit_test.go'), 'utf8');
const prelude = sharedGo.match(/const viewKitPrelude = `([\s\S]*?)\n`/)[1];
function funcs(source, names) {
  return names.map(name => {
    const found = source.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
    assert.ok(found, 'missing shipped function ' + name);
    return found[0];
  }).join('');
}
function fixture(stream = readAssetSource('wswhiteboard', 'stream.js')) {
  const c = vm.createContext({ assert, console, Map, Set, WeakSet, });
  vm.runInContext(prelude + ';var window = win;', c);
  vm.runInContext(require('./scheduler-source.cjs')(), c);
  vm.runInContext(funcs(stream, ['viewKit']) + ';var k = viewKit(win);', c);
  return c;
}
function hiddenContract(stream) {
  const c = fixture(stream);
  vm.runInContext(`
    var hiddenReads = 0;
    var versions = board.add(new El('versions')); versions.tagName='DETAILS'; versions.open=false; versions.sc=bcol; versions.y=10;
    var summary = versions.add(new El('summary')); summary.tagName='SUMMARY';
    summary.sc=bcol; summary.y=10; summary.candidate=true;
    var caption=topic(summary,'summary-caption',bcol,10);
    var inner=versions.add(new El('hidden-content'));
    var hidden=topic(inner,'hidden-version',bcol,10);
    hidden.getBoundingClientRect=function(){hiddenReads++;throw Error('hidden geometry was measured');};
    var inspect=k.keep(summary,{capture:false});
    assert.equal(inspect.visible(hidden),false,'reject closed ancestry before geometry');
    assert.equal(k.snapshot().visible(hidden),false,'snapshot rejects hidden nodes before scroller lookup');
    var oldStyle=win.getComputedStyle;
    win.getComputedStyle=function(n){assert.notEqual(n,hidden);assert.notEqual(n,inner);return oldStyle(n);};
    k.watch(hidden); // Native IO may observe closed content without inspecting its scroller.
    win.getComputedStyle=oldStyle;
    assert.equal(inspect.visible(summary),true,'the closed details own summary still renders');
    assert.equal(inspect.visible(caption),true,'nested content in the own summary still renders');
    assert.equal(inspect.visible(versions),true,'a closed details box itself still renders');
    var second=versions.add(new El('second-summary'));second.tagName='SUMMARY';second.candidate=true;
    second.getBoundingClientRect=hidden.getBoundingClientRect;
    assert.equal(inspect.visible(second),false,'only the first own summary is displayed');
    var nested=inner.add(new El('nested-details'));nested.tagName='DETAILS';nested.open=false;
    var nestedSummary=nested.add(new El('nested-summary'));nestedSummary.tagName='SUMMARY';
    nestedSummary.getBoundingClientRect=hidden.getBoundingClientRect;
    assert.equal(inspect.visible(nestedSummary),false,'an inner summary cannot escape an outer closed content subtree');
    var gone=topic(board,'display-none',bcol,20);gone.checkVisibility=function(){return false;};
    gone.getBoundingClientRect=hidden.getBoundingClientRect;
    assert.equal(inspect.visible(gone),false,'style-only checkVisibility rejects non-rendered content');
    var displayParent=board.add(new El('display-none-parent'));displayParent.display='none';
    var displayChild=topic(displayParent,'display-none-child',bcol,30);displayChild.getBoundingClientRect=hidden.getBoundingClientRect;
    var computed=win.getComputedStyle;
    win.getComputedStyle=function(n){return Object.assign(computed(n),{display:n.display||'block',visibility:n.visibility||'visible',contentVisibility:n.contentVisibility||'visible'});};
    assert.equal(inspect.visible(displayChild),false,'old-engine fallback rejects display:none ancestry');
    var locked=board.add(new El('display-lock'));locked.contentVisibility='hidden';
    var lockChild=topic(locked,'locked-child',bcol,30);lockChild.getBoundingClientRect=hidden.getBoundingClientRect;
    assert.equal(inspect.visible(lockChild),false,'old-engine fallback rejects display-locked ancestry');
    var hiddenInk=board.add(new El('hidden-ink'));hiddenInk.visibility='hidden';
    var visibleInk=topic(hiddenInk,'visible-ink',bcol,30);visibleInk.visibility='visible';
    assert.equal(inspect.visible(visibleInk),true,'visibility:visible descendant can override inherited hidden ink');
    var attrHidden=board.add(new El('hidden-attribute'));attrHidden.hidden=true;
    var child=topic(attrHidden,'hidden-child',bcol,30);child.getBoundingClientRect=hidden.getBoundingClientRect;
    assert.equal(inspect.visible(child),false);
    // This enters the shared reading() path used by frame-height capture.
    var visible=topic(board,'visible',bcol,100);
    var h=k.keep(visible);h.end();
    assert.equal(hiddenReads,0,'reading fallback never probes hidden versions/system runs');
    versions.open=true;second.candidate=false;
    // Hide the throwing nodes explicitly before testing the newly opened path.
    hidden.hidden=true;nestedSummary.hidden=true;
    assert.equal(k.rendered(caption),true);
  `, c);
}
function readingCount() {
  const c = fixture();
  vm.runInContext(`
    var reads=0, hiddenReads=0, styleReads=0;
    var oldRect=El.prototype.getBoundingClientRect,oldStyle=win.getComputedStyle;
    El.prototype.getBoundingClientRect=function(){reads++;return oldRect.call(this);};
    win.getComputedStyle=function(n){styleReads++;return oldStyle(n);};
    var units=[];
    for(var i=0;i<1000;i++) {
      var parent=board;
      if(i>=950){parent=board.add(new El('closed'+i));parent.tagName='DETAILS';parent.open=false;}
      var n=topic(parent,'entry'+i,bcol,i*40);units.push(n);
      n.matches=function(s){return s.includes('.entry-panel')?this.candidate:false;};
      if(i>=950)n.getBoundingClientRect=function(){hiddenReads++;throw Error('hidden version layout');};
    }
    document.elementFromPoint=function(){return units[0];};
    window.wbHistory=k;
    function boardBoxes(){return [board];}
    function region(){return null;}
    function anchorCurrent(){return null;}
    function anchorOwner(){return null;}
    function boardLandingMeasured() {}
    var frameSizes=new Map(),frameSizeFrame=0,themes=0,shHidden=false;
    function convoFrameHeights(){}
    function routerFrameHeights(){}
    function postTheme(){themes++;}
    units.forEach(function(n){n.style.height='40px';frameSizes.set(n,120);});
    units[0].wbGrow=true;
  ` + funcs(readAssetSource('wsdashboard', 'dashboard.js'), ['boardKeep', 'applyFrameHeights']) + `
    applyFrameHeights();
    wsLayoutFlush();
    assert.equal(themes,1000,'actual frame-height batch applied');
    assert.ok(units.every(function(n){return n.style.height==='120px';}));
    assert.equal(hiddenReads,0);
    assert.ok(reads<=8,'1000-frame capture uses one reading hit-test, not a full scan: '+reads);
    assert.ok(styleReads<8000,'batch shares ancestor/scroller lookup: '+styleReads);
    globalThis.countReceipt={units:1000,closed:50,readingCaptureReads:reads};
  `, c);
  return JSON.parse(JSON.stringify(c.countReceipt));
}
function existingViewContracts() {
  const cases = [...sharedGo.matchAll(/runViewKit\(t, `([\s\S]*?)`\)/g)].map(m => m[1]);
  assert.ok(cases.length >= 4);
  for (const code of cases) {
    const c = fixture();
    vm.runInContext(code, c);
    assert.deepEqual(JSON.parse(JSON.stringify(c.bad)), [], 'existing shared viewport/keep/watch/pin/jump contract');
  }
}
function run() {
  new vm.Script(readAssetSource('wsdashboard', 'dashboard.js'));
  new vm.Script(readAssetSource('wswhiteboard', 'stream.js'));
  hiddenContract();
  existingViewContracts();
  return readingCount();
}
module.exports = run;
module.exports.hiddenContract = hiddenContract;
if (require.main === module) {
  const test = require('node:test');
  test('hidden-ancestry/rendered contract and capture read counts of the shared view kit', () => {
    console.log('layout-read counts:', run());
  });
}
