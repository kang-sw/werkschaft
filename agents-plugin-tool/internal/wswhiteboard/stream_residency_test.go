package wswhiteboard

import (
	"os/exec"
	"strings"
	"testing"
)

// Each subtest starts a fresh document and drives the real scheduler and
// ledger. The DOM fixture supplies geometry, not elapsed browser timing.
func TestHistoryResidencyRollingUnderNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	asset, err := whiteboardTestAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := embeddedAsset("residency-ledger.js")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Replace(string(asset), "var kit = viewKit(window);", "var kit = window.historyKit;", 1)
	source = strings.Replace(source, `h._wbHistoryFilling = true;
      if (topicVisible(h, snap)) resume(h); else fillLater(h);`, "", 1)
	source = strings.Replace(source, "window.wbHistory = {", "window.rowResidencyTest = {rangeRows:rangeRows}; window.wbHistory = {", 1)
	for _, tc := range []struct{ name, body string }{
		{"directions_and_bytes", `
var h=fixture(rows(1,12,200),800), original=liveIDs(h), originalHeight=size(h), removalOrder=[];
var remove=E.prototype.remove;
E.prototype.remove=function(){if(this.matches('.timeline-row')&&this.isConnected)removalOrder.push(this.getAttribute('data-row'));return remove.call(this);};
window.wsResidencyLedger.configure({whiteboardRows:4,cacheBytes:1});
window.wbHistory.init(document);settle();
check('farthest first above and below',removalOrder,['e12','e11','e1','e10','e2','e9','e3','e8']);
check('reading window',liveIDs(h),['e4','e5','e6','e7']);
var sp=h.querySelector('.wb-history-spacer');
check('one range spacer per evicted run',h.querySelectorAll('.wb-history-spacer').map(function(n){return n.getAttribute('data-wb-history-cache').split(' ').length;}),[3,5]);
check('range spacer has no controls or presentation',[sp.getAttribute('data-row'),sp.getAttribute('data-height'),sp.style.height,sp.getAttribute('aria-hidden'),sp.children.length,sp.textContent,sp.matches('.history-gap'),sp.getAttribute('data-count'),sp.getAttribute('data-from'),sp.getAttribute('data-to')],['e1','600','600px','true',0,'',false,'3','10:00','10:01']);
check('spacer preserves total height',size(h),originalHeight);
var snap=window.wsResidencyLedger.snapshot(), cache=window.wsResidencyLedger.createByteCache('whiteboard',{name:'whiteboard-row-html',droppable:false});
check('cache stores only strings',cache.keys().every(function(k){return typeof cache.peek(k)==='string';}),true);
check('bytes are counted and cannot drop over cap',snap.cachedBytes.whiteboard,cache.keys().reduce(function(n,k){return n+cache.peek(k).length*2;},0));
check('cache retains every evicted row despite one-byte limit',snap.cachedBytes.entries.whiteboard,8);
check('eviction does not retain template DOM',snap.detachedNodes.total,0);
check('mounted nodes reported honestly',snap.connectedNodes.whiteboard,h.querySelector('.history-live').children.reduce(function(n,r){return n+window.wsResidencyLedger.countDomNodes(r);},0));
removalOrder=[];move(1600);settle();
check('forward traversal rolls both edges',liveIDs(h),['e8','e9','e10','e11']);
check('forward eviction is farthest first',removalOrder,['e4','e5','e6','e7']);
removalOrder=[];move(0);settle();
check('backward traversal rehydrates original keys',liveIDs(h),['e1','e2','e3','e4']);
check('backward eviction is farthest first',removalOrder,['e11','e10','e9','e8']);
check('height survives both directions',size(h),originalHeight);
check('scalar capture serializes without DOM',JSON.parse(JSON.stringify(window.wbHistory.capture(document)))[0].evicted.length,8);
`},
		{"rehydration_and_anchor", `
var h=fixture(rows(1,8,200),800);
window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
var cache=window.wsResidencyLedger.createByteCache('whiteboard',{name:'whiteboard-row-html',droppable:false}), token=tokenFor(h,'e3'), exact=cache.peek(token);
// Re-layout can change a cached row's natural height. The scalar spacer
// remains at its measured 200px until a read/write correction above anchor.
cache.set(token,exact.replace('data-height="200"','data-height="260"'));
move(600);settle();
check('near row restores before entering viewport',h.querySelector('[data-row="e3"]').matches('.timeline-row'),true);
check('above-anchor height correction',root.scrollTop,660);
check('restoration uses exact cached HTML',h.querySelector('[data-row="e3"]').outerHTML,exact.replace('data-height="200"','data-height="260"'));
check('native anchoring suppression restored',root.style.overflowAnchor,'auto');
// A size change below the reading line cannot alter scrollTop.
var bt=tokenFor(h,'e7');
if(bt)cache.set(bt,cache.peek(bt).replace('data-height="200"','data-height="290"'));
move(1000);settle();check('below-anchor rehydration does not compensate',root.scrollTop,1000);
`},
		{"protection_and_force", `
var content=row(1,200,'<article id="e1"><input></article>')+row(2,200,'<article id="e2">selection</article>')+row(3,200,'<article id="e3"><textarea></textarea></article>')+row(4,200,'<article id="e4"><div class="wb-asks">open</div></article>')+rows(5,9,200);
var h=fixture(content,1000), input=h.querySelector('input'), draft=h.querySelector('textarea');
document.activeElement=input;draft.value='unsaved';draft.defaultValue='';
window.getSelection=function(){return {isCollapsed:false,anchorNode:byId('e2'),focusNode:byId('e2')};};
window.wsResidencyLedger.configure({whiteboardRows:1});window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{offscreenTopic:true,force:true});settle();
check('focus selection draft and live ask remain mounted',liveIDs(h),['e1','e2','e3','e4']);
var leases=window.wsResidencyLedger.snapshot().protectedResidency;
check('all protections have reasoned leases',[leases.byReason['focus-ime'].leases,leases.byReason.selection.leases,leases.byReason['open-ask'].leases],[2,1,1]);
// Composition remains protected after focus leaves, until compositionend.
notifyDocument('compositionstart',{target:input,bubbles:false});document.activeElement=null;
notifyDocument('selectionchange',{target:document,bubbles:false});window.getSelection=function(){return {isCollapsed:true};};
draft.value='';h.querySelector('.wb-asks').remove();
window.wbHistory.evictOffscreen(h,{offscreenTopic:true,force:true});settle();
check('IME island remains after focus leaves',liveIDs(h),['e1']);
notifyDocument('compositionend',{target:input,bubbles:false});h.closest('.topic').setAttribute('data-wb-offwindow','parked');window.wbHistory.evictOffscreen(h,{offscreenTopic:true,force:true});settle();
check('force evicts every unprotected row below window size',liveIDs(h),[]);
check('protection leases end exactly',window.wsResidencyLedger.snapshot().protectedResidency.leaseCount,0);
`},
		{"swap_and_gc", `
var h=fixture(gap(rows(1,10,200),true)+row(11,200),0);
window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);
click(h.querySelector('[data-load="up"]'));settle();
move(1200);settle();var saved=JSON.parse(JSON.stringify(window.wbHistory.capture(document))), expected=liveIDs(h), evicted=saved[0].evicted.map(function(r){return r.key;});
var old=h;h=fixture(gap(rows(1,10,200),true)+row(11,200),1200);
var geometry=E.prototype.getBoundingClientRect;E.prototype.getBoundingClientRect=function(){throw Error('prepare reads geometry');};
window.wbHistory.prepare(document,saved);window.wbHistory.prepare(document,saved);E.prototype.getBoundingClientRect=geometry;
window.wbHistory.restore(document,saved);settle();
check('swap preserves exact mounted membership',liveIDs(h),expected);
check('swap preserves exact evicted membership',window.wbHistory.capture(document)[0].evicted.map(function(r){return r.key;}),evicted);
check('swap preserves exact row order',window.wbHistory.capture(document)[0].order,saved[0].order);
check('evicted rows never return to gap templates',h.querySelectorAll('template[data-history-gap]').every(function(t){return !t.content.querySelector('.wb-history-spacer');}),true);
var bytes=window.wsResidencyLedger.snapshot().cachedBytes.whiteboard, topic=h.closest('.topic');
// Model board scalar collapse: its string contains the spacers, and only
// the section marker remains connected. No detached row tree is retained.
var live=h.querySelector('.history-live'), scalar=live.outerHTML;
topic.setAttribute('data-wb-virtual','');h.remove();
window.wbHistory.sweep();window.wbHistory.forgetTopic('t');
check('collapsed board HTML keeps row strings recoverable',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,bytes);
topic.removeAttribute('data-wb-virtual');topic.innerHTML='<div class="wb-history" data-history="t">'+scalar+'</div>';
h=topic.querySelector('.wb-history');window.wbHistory.init(topic);settle();
var restored=window.wbHistory.loadTarget(document,evicted[0]);check('collapsed spacers restore by stable target',restored&&restored.id,evicted[0]);
topic.remove();window.wbHistory.sweep();
check('genuinely dropped topics purge bytes',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,0);
check('dropped hosts release connected counters',window.wsResidencyLedger.snapshot().connectedNodes.whiteboard,0);
`},
		{"forced_forget_on_body_drop", `
var h=fixture(rows(1,8,200),10000);window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{force:true,offscreenTopic:true});settle();
var bytes=window.wsResidencyLedger.snapshot().cachedBytes.whiteboard;
check('evicted rows are cached',bytes>0,true);
window.wbHistory.forgetTopic('t',{force:true});
check('connected spacers keep restorable strings under force',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,bytes);
var target=window.wbHistory.loadTarget(document,'e2');check('connected spacer still restores',target&&target.id,'e2');
window.wbHistory.reset();h=fixture(rows(1,8,200),10000);window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{force:true,offscreenTopic:true});settle();
bytes=window.wsResidencyLedger.snapshot().cachedBytes.whiteboard;var topic=h.closest('.topic');
topic.setAttribute('data-wb-virtual','');h.remove();
window.wbHistory.sweep();window.wbHistory.forgetTopic('t');
check('a collapsed body keeps its strings',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,bytes);
window.wbHistory.forgetTopic('t',{force:true});
check('a dropped collapsed body releases its strings',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,0);
`},
		{"scoped_protection_events", `
var h=fixture(row(1,200,'<article id="e1"><textarea></textarea></article>')+rows(2,8,200),0), second=h.cloneNode(true);second.setAttribute('data-history','u');h.closest('.topic').appendChild(second);
window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
var draft=h.querySelector('textarea'), reads=0, probes=0, geometry=E.prototype.getBoundingClientRect;
E.prototype.getBoundingClientRect=function(){reads++;return geometry.apply(this,arguments);};
['querySelector','querySelectorAll'].forEach(function(name){var original=second[name];second[name]=function(){probes++;return original.apply(this,arguments);};});
notifyDocument('input',{target:root,bubbles:false});
check('a non-history target with no held host queues nothing',frames.length,0);
draft.value='unsaved';draft.defaultValue='';notifyDocument('input',{target:draft,bubbles:false});settle();
check('a draft takes a focus-ime lease',window.wsResidencyLedger.snapshot().protectedResidency.byReason['focus-ime'].leases,1);
check('a protection gain reads no geometry',reads,0);
check('the other host is not rescanned',probes,0);
draft.value='';notifyDocument('input',{target:draft,bubbles:false});settle();
check('a released protection ends its lease',window.wsResidencyLedger.snapshot().protectedResidency.leaseCount,0);
check('a release runs the full geometry pass',reads>0,true);
check('the other host stays untouched',probes,0);
`},
		{"plateau_and_pause", `
var h=fixture(rows(1,200,200),0);window.wsResidencyLedger.configure({whiteboardRows:8});window.wbHistory.init(document);settle();
// Range spacers: the start has one; after a jump the window may keep two
// islands of mounted rows (still at most 8), so up to three ranges remain:
// the ceiling is the initial count plus two spacer nodes.
var peak=0,nodeCeiling=window.wsResidencyLedger.countDomNodes(root)+2;
for(var round=0;round<6;round++){
  for(var pos of [0,800,1600,4000,8000,20000,38000,20000,8000,4000,1600,800,0]){move(pos);settle();peak=Math.max(peak,liveIDs(h).length);check('connected DOM plateaus across traversal '+round+'/'+pos,window.wsResidencyLedger.countDomNodes(root)<=nodeCeiling,true);}
  check('mounted window plateau round '+round,liveIDs(h).length<=8,true);
  check('obsolete string copies do not accumulate round '+round,window.wsResidencyLedger.snapshot().cachedBytes.entries.whiteboard<=200,true);
}
check('all traversal peaks stay bounded',peak<=8,true);
check('whole history remains recoverable',window.wbHistory.capture(document)[0].order.join(),rows(1,200,200).match(/data-row="e\d+"/g).map(function(m){return m.slice(10,-1);}).join());
check('range spacers stay bounded by mounted rows',h.querySelectorAll('.wb-history-spacer').length<=liveIDs(h).length+1,true);
check('settled detached DOM is zero',window.wsResidencyLedger.snapshot().detachedNodes.total,0);
window.wbHistory.reset();h=fixture(gap(rows(1,10,200),true)+row(11,200),0);
window.wsResidencyLedger.configure({connectedNodes:1});var lease=window.wsResidencyLedger.acquireLease({owner:'editor',surface:'other',reason:'focus-ime',nodes:1});
window.wbHistory.init(document);h._wbHistoryFilling=true;h._wbHistoryObserver.fn();settle();
check('exhaustion pauses optional initial history',liveIDs(h),['e11']);
click(h.querySelector('[data-load="up"]'));settle();
check('explicit owner gap load bypasses exhaustion',liveIDs(h).length>1,true);
lease.release();
`},
		{"legacy_fallback", `
var h=fixture(rows(1,100,200),10000);window.wbHistory.init(document);settle();
check('ledger-free rolling window defaults to eighty rows',liveIDs(h).length,80);
window.wbHistory.evictOffscreen(h,{force:true});settle();
check('force still preserves viewport rows',liveIDs(h),['e51','e52']);
window.wbHistory.reset();h=fixture(row(1,12000)+rows(2,4,200),1000);window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{force:true});settle();
check('partially visible giant row remains whole',liveIDs(h),['e1']);
`},
		{"lazy_swap_and_range_dedup", `
var h=fixture(rows(1,8,200),10000);window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{force:true,offscreenTopic:true});settle();
var saved=JSON.parse(JSON.stringify(window.wbHistory.capture(document)));
h=fixture('<div class="history-gap" data-lazy data-after="0" data-before="8"><span class="gap-label"></span><span class="gap-range"></span><button data-load="up"></button><template data-history-gap></template></div>'+row(8,200),10000);
var fetched=0;window.wbHistoryFetch=function(){fetched++;return Promise.resolve([]);};
window.wbHistory.prepare(document,saved);window.wbHistory.restore(document,saved);settle();
check('lazy swap recreates every cached row in exact order',window.wbHistory.capture(document)[0].evicted.map(function(r){return r.key;}),['e1','e2','e3','e4','e5','e6','e7','e8']);
check('lazy swap coalesces into one range spacer',h.querySelectorAll('.wb-history-spacer').length,1);
check('evicted membership does not need topic fetch',fetched,0);
check('later range pages cannot duplicate cached rows',window.rowResidencyTest.rangeRows(h,[parse(row(1,200)).firstElementChild],0,8).rows.length,0);
var target=window.wbHistory.loadTarget(document,'e2');check('lazy swap cache remains synchronously recoverable',target&&target.id,'e2');
`},
		{"shared_anchor_and_disposal", `
var h=fixture(rows(1,8,200),800), second=h.cloneNode(true);second.setAttribute('data-history','u');h.closest('.topic').appendChild(second);
window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
var cache=window.wsResidencyLedger.createByteCache('whiteboard',{name:'whiteboard-row-html',droppable:false});
[h,second].forEach(function(host){var token=tokenFor(host,'e3');cache.set(token,cache.peek(token).replace('data-height="200"','data-height="230"'));});
move(600);settle();
check('two hosts sharing a scroller combine anchor corrections',root.scrollTop,660);
check('last correction restores original native anchoring',root.style.overflowAnchor,'auto');
window.wbHistory.reset();check('reset releases all leases',window.wsResidencyLedger.snapshot().protectedResidency.leaseCount,0);
check('reset drops cached strings',window.wsResidencyLedger.snapshot().cachedBytes.whiteboard,0);
`},
		{"mass_eviction_bounded", `
// Only residency watches (rows and range spacers) are counted.
var N=2000,h=fixture(rows(1,N,200),0),live=new Map(),kw=window.historyKit.watch;
window.historyKit.watch=function(n,o){var hd=kw(n,o),id={};if(n.matches('.timeline-row, .wb-history-spacer'))live.set(id,n);return {unwatch:function(){live.delete(id);hd.unwatch();}};};
window.historyKit.unwatch=function(hd){if(hd&&hd.unwatch)hd.unwatch();};
window.wsResidencyLedger.configure({whiteboardRows:8});window.wbHistory.init(document);settle();
var peakSpacers=0,peakWatch=0;
for(var pos of [0,40000,200000,399000,120000,0]){
  move(pos);settle();
  var spacers=h.querySelectorAll('.wb-history-spacer').length,mounted=liveIDs(h).length;
  var watching=live.size;peakSpacers=Math.max(peakSpacers,spacers);peakWatch=Math.max(peakWatch,watching);
  check('spacer count bounded by mounted rows at '+pos,spacers<=mounted+1,true);
  check('watches bounded by mounted rows and ranges at '+pos,watching<=mounted+spacers,true);
  check('no watch outlives its node at '+pos,Array.from(live.values()).every(function(n){return n.isConnected;}),true);
  check('total placeholder height exact at '+pos,size(h),N*200);
}
var saved=window.wbHistory.capture(document)[0];
check('every row keeps its exact order',saved.order.join(),keysIn(N));
check('every unmounted row is evicted membership',saved.evicted.length,N-liveIDs(h).length);
check('peaks stay small',[peakSpacers<=3,peakWatch<=11],[true,true]);
console.log('mass eviction peaks: spacers='+peakSpacers+' watches='+peakWatch);
`},
		{"pass_cost_independent_of_history", `
function measure(N){
  window.wbHistory.reset();var h=fixture(rows(1,N,200),0);window.wsResidencyLedger.configure({whiteboardRows:8});window.wbHistory.init(document);settle();
  var mid=N*100;move(mid);settle();move(mid+200);settle();
  var rects=0,probes=0,counts=0,geometry=E.prototype.getBoundingClientRect,qs=E.prototype.querySelector,qsa=E.prototype.querySelectorAll,cd=window.wsResidencyLedger.countDomNodes;
  E.prototype.getBoundingClientRect=function(){rects++;return geometry.apply(this,arguments);};
  E.prototype.querySelector=function(){if(this.matches('.timeline-row'))probes++;return qs.apply(this,arguments);};
  E.prototype.querySelectorAll=function(){if(this.matches('.timeline-row'))probes++;return qsa.apply(this,arguments);};
  window.wsResidencyLedger.countDomNodes=function(n){counts++;return cd.apply(this,arguments);};
  move(mid+400);settle();
  E.prototype.getBoundingClientRect=geometry;E.prototype.querySelector=qs;E.prototype.querySelectorAll=qsa;window.wsResidencyLedger.countDomNodes=cd;
  check('history '+N+' stays a bounded window',[liveIDs(h).length<=8,h.querySelectorAll('.wb-history-spacer').length<=2],[true,true]);
  return [rects,probes,counts];
}
var small=measure(200),large=measure(2000);
console.log('one scroll step [rects,row probes,countDomNodes]: N=200 '+small+' N=2000 '+large);
check('one scroll step costs the same for 200 and 2000 rows',large,small);
check('one scroll step reads bounded geometry',small[0]<=40,true);
`},
		{"unrelated_events_do_no_work", `
var h=fixture(row(1,200,'<article id="e1"><textarea></textarea></article>')+rows(2,12,200),0),outside=new E('input');h.closest('.topic').appendChild(outside);
window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
var draft=h.querySelector('textarea'),reads=0,probed=[],geometry=E.prototype.getBoundingClientRect,qs=E.prototype.querySelector,qsa=E.prototype.querySelectorAll;
E.prototype.getBoundingClientRect=function(){reads++;return geometry.apply(this,arguments);};
E.prototype.querySelector=function(){if(this.matches('.timeline-row'))probed.push(this.getAttribute('data-row'));return qs.apply(this,arguments);};
E.prototype.querySelectorAll=function(){if(this.matches('.timeline-row'))probed.push(this.getAttribute('data-row'));return qsa.apply(this,arguments);};
window.getSelection=function(){return {isCollapsed:true,anchorNode:outside,focusNode:outside};};
function unrelated(){['input','focusin','focusout','change'].forEach(function(t){notifyDocument(t,{target:outside,bubbles:false});});notifyDocument('selectionchange',{target:document,bubbles:false});}
unrelated();
check('unrelated events queue no frames',frames.length,0);
check('unrelated events probe no rows',probed.length,0);
draft.value='unsaved';draft.defaultValue='';notifyDocument('input',{target:draft,bubbles:false});settle();
check('the draft row holds a lease',window.wsResidencyLedger.snapshot().protectedResidency.leaseCount,1);
reads=0;probed=[];unrelated();settle();
check('a held host rescans only its leased row',Array.from(new Set(probed)),['e1']);
check('a lease pass reads no geometry',reads,0);
check('the lease survives unrelated events',window.wsResidencyLedger.snapshot().protectedResidency.leaseCount,1);
reads=0;probed=[];notifyDocument('input',{target:h.querySelector('[data-row="e2"]').children[0],bubbles:false});settle();
check('a history event probes only its target and leased rows',Array.from(new Set(probed)).sort(),['e1','e2']);
`},
		{"lazy_restore_linear", `
var E_ROWS=1000,h=fixture(rows(1,E_ROWS,200),10000000);window.wsResidencyLedger.configure({whiteboardRows:4});window.wbHistory.init(document);settle();
window.wbHistory.evictOffscreen(h,{force:true,offscreenTopic:true});settle();
var saved=JSON.parse(JSON.stringify(window.wbHistory.capture(document)));
check('every row was evicted',saved[0].evicted.length,E_ROWS);
h=fixture('<div class="history-gap" data-lazy data-after="0" data-before="'+E_ROWS+'"><span class="gap-label"></span><span class="gap-range"></span><button data-load="up"></button><template data-history-gap></template></div>'+row(E_ROWS,200),10000000);
window.wbHistoryFetch=function(){return Promise.resolve([]);};
var reads=0,ga=E.prototype.getAttribute;E.prototype.getAttribute=function(){reads++;return ga.apply(this,arguments);};
window.wbHistory.prepare(document,saved);
E.prototype.getAttribute=ga;
console.log('lazy restore getAttribute calls for '+E_ROWS+' rows: '+reads);
check('lazy restore reads attributes linearly',reads<10*E_ROWS,true);
var after=window.wbHistory.capture(document)[0];
check('lazy restore keeps exact order',after.order.join(),keysIn(E_ROWS));
check('lazy restore keeps exact evicted membership',after.evicted.map(function(r){return r.key;}).join(),keysIn(E_ROWS));
check('lazy restore coalesces one range',h.querySelectorAll('.wb-history-spacer').length,1);
check('lazy restore preserves exact height',size(h.querySelector('.wb-history-spacer')),E_ROWS*200);
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledgerSource := string(ledger)
			if tc.name == "legacy_fallback" {
				ledgerSource = ""
			}
			script := `var BOARD='',BODY_CLASS='';` + formPrelude + historyDOMPrelude + historyResidencyGeometry + ledgerSource + source + tc.body + `
if(bad.length)throw Error(bad.join('\n'));
console.log('residency assertions passed');
`
			out, err := nodeScript(node, script).CombinedOutput()
			if err != nil {
				t.Fatalf("history residency: %v\n%s", err, out)
			}
			if testing.Verbose() {
				t.Logf("%s", out) // measured counts from the regression subtests
			}
		})
	}
}

const historyResidencyGeometry = `
window.innerHeight=400;
function notifyDocument(type,e){(document.on[type]||[]).slice().forEach(function(fn){fn(e);});}
function fixture(html,scroll){var h=board(html);root.scrollTop=scroll;root.style.overflowAnchor='auto';document.scrollingElement=root;return h;}
function tokenFor(h,key){var c=window.wsResidencyLedger.createByteCache('whiteboard',{name:'whiteboard-row-html',droppable:false}),hit=null;h.querySelectorAll('.wb-history-spacer').forEach(function(sp){sp.getAttribute('data-wb-history-cache').split(' ').forEach(function(t){var s=c.peek(t);if(typeof s==='string'&&s.indexOf('data-row="'+key+'"')>=0)hit=t;});});return hit;}
function keysIn(n){return rows(1,n,200).match(/data-row="e\d+"/g).map(function(m){return m.slice(10,-1);}).join();}
function settle(){for(var i=0;i<30&&frames.length;i++)flush();if(frames.length)throw Error('scheduler failed to settle');}
function move(top){root.scrollTop=top;watches.slice().forEach(function(w){if(w[1].onChange)w[1].onChange({visible:true});});}
E.prototype.getBoundingClientRect=function(){
  if(window.wsLayoutScheduler&&window.wsLayoutScheduler.phase()==='write')throw Error('geometry in write phase');
  var top=0;if(this.matches('.timeline-row, .wb-history-spacer')){var siblings=this.parent.children;for(var n of siblings){if(n===this)break;top+=size(n);}}
  top-=root.scrollTop||0;var height=size(this);return {top:top,bottom:top+height,height:height,left:0,right:500,width:500};
};
// All fixture mutations in the new scheduler must happen in writes. Existing
// synchronous public prepare/restore calls run outside a scheduled read pass.
for(var method of ['insertBefore','remove','setAttribute','removeAttribute']){
  (function(name,original){E.prototype[name]=function(){if(window.wsLayoutScheduler&&window.wsLayoutScheduler.phase()==='read')throw Error('mutation in read phase: '+name);return original.apply(this,arguments);};})(method,E.prototype[method]);
}
`
