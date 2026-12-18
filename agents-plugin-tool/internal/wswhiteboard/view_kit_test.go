package wswhiteboard

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// The clock and layout are controlled independently: scroll events are delivered
// explicitly, as in browsers where a synchronous write reports asynchronously.
const viewKitPrelude = `
var bad = [];
function check(what, got, want) { if (JSON.stringify(got) !== JSON.stringify(want)) bad.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want)); }
var now = 0, timers = [], tid = 0;
function setTimeout(fn, ms) { var id = ++tid; timers.push({ id: id, at: now + (ms || 0), fn: fn }); return id; }
function clearTimeout(id) { timers = timers.filter(function (t) { return t.id !== id; }); }
function advance(ms) {
  var end = now + ms;
  for (;;) {
    timers.sort(function (a, b) { return a.at - b.at || a.id - b.id; });
    var t = timers[0]; if (!t || t.at > end) break;
    timers.shift(); now = t.at; t.fn();
  }
  now = end;
}
var all = [], writes = 0, moList = [];
function notifyMutation(rec) {
  moList.forEach(function (m) {
    if (!m.active || !m.opts) return;
    var o = m.opts;
    if (rec.type === 'childList' && !o.childList) return;
    if (rec.type === 'attributes' && (!o.attributes || (o.attributeFilter && o.attributeFilter.indexOf(rec.attributeName) < 0))) return;
    if (!o.subtree) { if (m.target !== rec.target) return; }
    else if (!(m.target === rec.target || (m.target.contains && m.target.contains(rec.target)))) return;
    m.records.push(rec);
  });
}
function MO(cb) { this.cb = cb; this.records = []; this.target = null; this.opts = null; this.active = false; moList.push(this); }
MO.prototype.observe = function (target, opt) { this.target = target; this.opts = opt; this.active = true; };
MO.prototype.disconnect = function () { this.active = false; this.records = []; };
MO.prototype.takeRecords = function () { var r = this.records; this.records = []; return r; };
function deliverMutations() {
  moList.slice().forEach(function (m) {
    if (m.active && m.cb && m.records.length) { var r = m.takeRecords(); m.cb(r, m); }
  });
}
function makeClassList(el) {
  function words() { return el._className ? el._className.split(/\s+/).filter(Boolean) : []; }
  return {
    contains: function (c) { return words().indexOf(c) >= 0; },
    add: function (c) { var l = words(); if (l.indexOf(c) < 0) { l.push(c); el.className = l.join(' '); } },
    remove: function (c) { el.className = words().filter(function (x) { return x !== c; }).join(' '); },
    toggle: function (c, force) { var has = this.contains(c), want = force === undefined ? !has : !!force; if (want && !has) this.add(c); else if (!want && has) this.remove(c); return want; }
  };
}
function setConnected(n, v) { n.connected = v; (n.children || []).forEach(function (c) { setConnected(c, v); }); }
function El(name) {
  all.push(this); this.name = name; this.id = name; this.children = []; this.parentElement = null; this.style = {};
  this._className = ''; this.classList = makeClassList(this);
  this.oy = 'visible'; this.ty = 0; this.y = 0; this.top = 0; this.height = 40; this._scroll = 0;
  this.scrollHeight = 0; this.clientHeight = 0; this.clientWidth = 500; this.clientTop = 0; this.connected = true; this.on = {}; this.attrs = {};
}
Object.defineProperty(El.prototype, 'isConnected', { get: function () { return this.connected; } });
Object.defineProperty(El.prototype, 'className', {
  get: function () { return this._className; },
  set: function (v) { var old = this._className; this._className = String(v); if (old !== this._className) notifyMutation({ type: 'attributes', target: this, attributeName: 'class', oldValue: old }); }
});
Object.defineProperty(El.prototype, 'scrollTop', { get: function () { return this._scroll; }, set: function (v) { writes++; this._scroll = v; } });
El.prototype.insertBefore = function (n, ref) {
  var old = n.parentElement, oldIndex = old ? old.children.indexOf(n) : -1;
  if (old && oldIndex >= 0) old.children.splice(oldIndex, 1);
  var idx = ref ? this.children.indexOf(ref) : this.children.length;
  if (idx < 0) idx = this.children.length;
  this.children.splice(idx, 0, n); n.parentElement = this;
  setConnected(n, this.connected);
  if (old && old !== this) notifyMutation({ type: 'childList', target: old, addedNodes: [], removedNodes: [n], previousSibling: null, nextSibling: null });
  notifyMutation({ type: 'childList', target: this, addedNodes: [n], removedNodes: old === this ? [n] : [], previousSibling: this.children[idx - 1] || null, nextSibling: this.children[idx + 1] || null });
  return n;
};
El.prototype.appendChild = function (n) { return this.insertBefore(n, null); };
El.prototype.add = function (n) { return this.insertBefore(n, null); };
El.prototype.removeChild = function (n) {
  var i = this.children.indexOf(n);
  if (i >= 0) this.children.splice(i, 1);
  n.parentElement = null; setConnected(n, false);
  notifyMutation({ type: 'childList', target: this, addedNodes: [], removedNodes: [n], previousSibling: null, nextSibling: null });
  return n;
};
El.prototype.contains = function (n) { for (; n; n = n.parentElement) if (n === this) return true; return false; };
El.prototype.closest = function (sel) { for (var n = this; n; n = n.parentElement) if (sel === '.topic' && n.isTopic || sel === '.entry-panel' && n.panel) return n; return null; };
El.prototype.matches = function (sel) {
  var self = this;
  return String(sel).split(',').some(function (part) {
    part = part.trim();
    if (part === '.tophead') return !!(self.classList && self.classList.contains('tophead'));
    if (part === '.bc-hd') return !!(self.classList && self.classList.contains('bc-hd'));
    if (part === '.doc-frame') return !!self.frame;
    if (part === '.entry-panel') return !!self.panel;
    if (part === '.topic') return !!self.isTopic;
    return false;
  });
};
El.prototype.getAttribute = function (name) { return this.attrs[name] || null; };
function fakeQueryMatch(n, sel) {
  if (sel.indexOf('.tophead') >= 0) return n.matches(sel);
  if (sel === '.doc-frame[data-doc-key]') return !!n.frame;
  return !!n.candidate;
}
El.prototype.querySelectorAll = function (sel) {
  var out = [];
  function walk(node) {
    (node.children || []).forEach(function (c) {
      if (c.connected && fakeQueryMatch(c, sel)) out.push(c);
      walk(c);
    });
  }
  walk(this);
  return out;
};
El.prototype.addEventListener = function (t, f) { (this.on[t] = this.on[t] || []).push(f); };
El.prototype.removeEventListener = function (t, f) { var l = this.on[t] || [], i = l.indexOf(f); if (i >= 0) l.splice(i, 1); };
El.prototype.fire = function (t, e) { (this.on[t] || []).slice().forEach(function (f) { f(e || {}); }); };
El.prototype.getBoundingClientRect = function () {
  var y = this.top, h = this.clientHeight || this.height;
  if (this.sc) { y = (this.sc === html ? 0 : this.sc.top) + this.y - this.sc.scrollTop; h = this.height;
    for (var p = this; p && p !== this.sc; p = p.parentElement) y += p.ty;
    if (this.stick !== undefined) y = Math.max(y, (this.sc === html ? 0 : this.sc.top) + this.stick);
  }
  return { top: y, bottom: y + h, height: h, left: 0, right: 500, width: 500 };
};
var html = new El('html'), body = html.add(new El('body'));
var document = { documentElement: html, body: body, scrollingElement: html,
  querySelectorAll: function (sel) { return html.querySelectorAll(sel); },
  getElementById: function (id) { return all.find(function (n) { return n.id === id && n.connected; }) || null; }
};
var winOn = {}, ios = [], ros = [];
function IO(cb, opt) { this.cb = cb; this.opt = opt; this.obs = []; this.log = []; ios.push(this); }
IO.prototype.observe = function (n) { this.obs.push(n); this.log.push('observe:' + n.name); };
IO.prototype.unobserve = function (n) { this.obs = this.obs.filter(function (x) { return x !== n; }); this.log.push('unobserve:' + n.name); };
IO.prototype.report = function (n, ratio) { this.cb([{ target: n, intersectionRatio: ratio, boundingClientRect: n.getBoundingClientRect() }]); };
function RO(cb) { this.cb = cb; this.obs = []; this.off = false; ros.push(this); }
RO.prototype.observe = function (n) { this.obs.push(n.name); };
RO.prototype.disconnect = function () { this.off = true; };
RO.prototype.fire = function () { if (!this.off) this.cb([]); };
var win = {
  document: document, innerHeight: 800, performance: { now: function () { return now; } },
  IntersectionObserver: IO, ResizeObserver: RO, MutationObserver: MO, setTimeout: setTimeout, clearTimeout: clearTimeout,
  requestAnimationFrame: function (fn) { return setTimeout(function () { fn(now); }, 16); }, cancelAnimationFrame: clearTimeout,
  getComputedStyle: function (el) { return { overflowY: el.oy, scrollPaddingTop: el.padding || '0', position: el.sticky ? 'sticky' : 'static', top: el.stick !== undefined ? el.stick + 'px' : '0', transform: el.ty ? 'matrix(1,0,0,1,0,' + el.ty + ')' : 'none' }; },
  addEventListener: function (t, f) { (winOn[t] = winOn[t] || []).push(f); },
  removeEventListener: function (t, f) { var l = winOn[t] || [], i = l.indexOf(f); if (i >= 0) l.splice(i, 1); }
};
function winFire(t, e) { (winOn[t] || []).slice().forEach(function (f) { f(e || {}); }); }
var bcol = body.add(new El('bcol')); bcol.oy = 'auto'; bcol.scrollHeight = 4000; bcol.clientHeight = 500; bcol.top = 50;
var board = bcol.add(new El('board'));
var bpins = body.add(new El('bpins')); bpins.oy = 'auto'; bpins.scrollHeight = 2000; bpins.clientHeight = 400; bpins.top = 60;
var plain = body.add(new El('plain'));
html.scrollHeight = 5000; html.clientHeight = 800;
function topic(parent, name, sc, y) { var n = parent.add(new El(name)); n.sc = sc; n.y = y; n.candidate = true; return n; }
`

func runViewKit(t *testing.T, cases string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := whiteboardTestAsset("stream.js")
	if err != nil {
		t.Fatal(err)
	}
	kit := regexp.MustCompile(`(?s)\n  function viewKit\(win\) \{.*?\n  \}\n`).FindString(string(data))
	if kit == "" {
		t.Fatal("stream.js holds no viewKit")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := nodeScript(node, viewKitPrelude+`var window = win; var requestAnimationFrame = win.requestAnimationFrame, cancelAnimationFrame = win.cancelAnimationFrame;
`+schedulerHarness(t)+kit+cases+`process.stdout.write(bad.join("\n"));`).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("view kit cases failed:\n%s", s)
	}
}

func TestViewKitUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
var k = viewKit(win), a = topic(board, 'a', bcol, 70), b = topic(board, 'b', bcol, 150);
var p = topic(bpins, 'p', bpins, 100), d = topic(plain, 'd', html, 100);
[[a,bcol], [p,bpins], [d,html]].forEach(function (pair) {
  var h = k.keep(pair[0]); check('actual scroller ' + pair[0].name, h.scroller.name, pair[1].name); h.end();
});
check('owned native anchoring remains disabled', [bcol.style.overflowAnchor, bpins.style.overflowAnchor, html.style.overflowAnchor], ['none','none','none']);
// A sliver of the previous panel must not compete with a panel at the reading line.
a.y = -39; b.y = 20; var h = k.keep(a); b.y += 60; a.y += 60; writes = 0; h.apply(); h.apply();
check('gap selects next panel, one instant write', [bcol.scrollTop, writes, k.keeping(bcol)], [60,1,null]);
// Sticky clearance picks the inner panel below the head, not the earlier sliver.
bcol.scrollTop = 0; var head = topic(board, 'head', bcol, 0); head.candidate = false; head.className = 'tophead'; head.sticky = true; head.height = 30;
a.y = 0; a.height = 29; b.y = 30; h = k.keep(a); b.y += 80; h.apply();
check('reading line below sticky head', bcol.scrollTop, 80); head.className = ''; head.sticky = false;
// Each transaction captures afresh. Nested known mutations correct only at the outer boundary.
bcol.scrollTop = 0; a.y = 10; a.height = 80; b.y = 120;
h = k.keep(b); var nested = k.keep(a); a.y += 25; b.y += 25; writes = 0; nested.apply();
check('nested mutation has no early writer', writes, 0); h.apply();
check('outer mutation writes once', [bcol.scrollTop,writes], [25,1]);
var before = bcol.scrollTop; a.y += 50;
check('no ordinary resize session/observer', [bcol.scrollTop, ros.length], [before,0]);
// Same identity after morph/reparent, but never substitute another reference.
bcol.scrollTop = 0; a.y = 10; h = k.keep(a); a.connected = false;
var replacement = topic(board, 'new-a', bcol, 70); replacement.id = 'a'; h.apply();
check('same ID replacement resolves', bcol.scrollTop,60);
bcol.scrollTop = 0; replacement.y = 10; h = k.keep(replacement); replacement.connected = false; b.y = 80; writes=0; h.apply();
check('removed reference has no fallback writer', writes,0); a.connected=true; a.y=10;
// Visibility includes exactly one pixel, clips history, and uses the pinned root separately.
var inspect = k.keep(a,{capture:false}); a.y=-39; a.height=40;
check('one exposed pixel',inspect.visible(a),true); a.y=-40; check('fully out',inspect.visible(a),false);
var clip=board.add(new El('clip')); clip.sc=bcol; clip.y=10; clip.height=20; clip.oy='hidden';
var inside=topic(clip,'inside',bcol,35); check('history clip excludes hidden rows',inspect.visible(inside),false);
p.y=10; h=k.keep(p); p.y+=40; writes=0; h.apply();
check('independent pinned correction',[bpins.scrollTop,bcol.scrollTop,writes],[40,0,1]);
// Scroll intent cancels the capture before mutation. Momentum extends the 200 ms cooldown.
a.y=10; h=k.keep(a); bcol.fire('wheel'); a.y+=100; writes=0; h.apply();
check('intent cancels before a scroll',writes,0);
advance(150); bcol.scrollTop=20; bcol.fire('scroll'); advance(199); h=k.keep(a); a.y+=20; writes=0; h.apply();
check('momentum extends cooldown',writes,0); advance(1); a.y=30; h=k.keep(a); a.y+=30; writes=0; h.apply();
check('capture resumes after 200ms',[bcol.scrollTop,writes],[50,1]); bcol.fire('scroll');
h=k.keep(a); a.y+=10; writes=0; h.apply(); check('manager write does not start cooldown',writes,1);
['touchstart','touchmove','pointerdown'].forEach(function (type) {
  advance(201); h=k.keep(a); bcol.fire(type); a.y+=10; writes=0; h.apply(); check(type+' cancels',writes,0);
});
advance(201); h=k.keep(a); winFire('keydown',{key:'PageDown',target:a}); a.y+=10; writes=0; h.apply(); check('scroll key cancels',writes,0);
// Visibility source still retains independent subscriptions and bounded sweep.
var outs=[], w1=k.watch(a,{onOut:function(){outs.push(1);}}), io=ios[0];
io.report(a,0); io.report(a,1); var w2=k.watch(a,{onOut:function(){outs.push(2);}}); io.report(a,1); io.report(a,0);
check('shared visibility subscriptions',outs,[1,2]); w1.unwatch(); a.connected=false; k.sweep();
check('sweep removes disconnected subscriptions',io.obs.length,0);
`)
}

func TestViewKitVisibilityUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
var k=viewKit(win), a=topic(board,'a',bcol,100), reports=[], outs=[];
var w1=k.watch(a,{onChange:function(r){reports.push(r.ratio);},onOut:function(){outs.push(1);}}),io=ios[0];
check('root/threshold/margin',[io.opt.root,io.opt.threshold,io.opt.rootMargin],[null,[0],'0px']);
io.report(a,0);check('initial zero is not out',outs,[]);
var w2=k.watch(a,{onOut:function(){outs.push(2);}});
check('new subscription reobserves',io.log.slice(-3),['observe:a','unobserve:a','observe:a']);
io.report(a,.5);io.report(a,0);io.report(a,0);
check('each subscriber exits once',outs,[1,2]);check('seen report',[k.seen(a).ratio,k.seen(a).visible],[0,false]);
k.unwatch(w1);io.report(a,1);check('unwatched hears no report',reports.length,4);
check('other subscriber retains observation',io.obs.includes(a),true);w2.unwatch();check('last subscriber unobserves',io.obs.length,0);
var x=topic(board,'x',bcol,100),heard=[],wy;
k.watch(x,{onChange:function(){heard.push(1);wy.unwatch();}});wy=k.watch(x,{onChange:function(){heard.push(2);}});io.report(x,1);
check('callback can remove another subscriber',heard,[1]);
var gone=topic(board,'gone',bcol,200),wide=0;
k.watch(gone);k.watch(gone,{margin:'200px',onChange:function(){wide++;}});
check('one observer per margin',[ios.length,ios[1].opt.rootMargin],[2,'200px']);
gone.connected=false;k.sweep();ios[1].report(gone,1);check('sweep drops all subscriptions',[ios[1].obs.length,wide],[0,0]);
check('no scroll-margin support means no bands',k.bands,false);
function SIO(cb,opt){IO.call(this,cb,opt);}SIO.prototype=Object.create(IO.prototype);SIO.prototype.scrollMargin='';
win.IntersectionObserver=SIO;var kb=viewKit(win);kb.watch(a,{margin:'100% 0px'});var opt=ios.at(-1).opt;
check('supported scroll margins reach inner clips',[kb.bands,opt.rootMargin,opt.scrollMargin],[true,'100% 0px','100% 0px']);
`)
}

func TestViewKitJumpFollowUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
var reduced=false, animate=false, jumps=[], stopped=0;
win.matchMedia=function(){return {matches:reduced};};
El.prototype.scrollIntoView=function(){throw new Error('navigation must target only its resolved scroller');};
El.prototype.scrollTo=function(opt){
  if ('left' in opt) { stopped++; this.scrollTop=opt.top; return; }
  jumps.push([this.name,opt.top,opt.behavior]); if(animate && opt.behavior==='smooth')return;
  this.scrollTop=Math.max(0,Math.min(this.scrollHeight-this.clientHeight,opt.top));
};
var k=viewKit(win), a=topic(board,'a',bcol,1000), b=topic(board,'b',bcol,2200);
var h=k.jump(a,{behavior:'smooth'}), nHooks=(winOn.keydown||[]).length;
check('initial navigation',jumps,[['bcol',770,'smooth']]);
check('inspection remains available during jump',typeof k.keep(b,{capture:false}).visible,'function');
check('ordinary capture cannot replace jump',k.keep(b)===h,true); h.end();
advance(80); a.y+=200; ros[ros.length-1].fire();
check('late layout corrected instantly',[bcol.scrollTop,jumps[jumps.length-1]],[970,['bcol',970,'instant']]);
advance(149); check('no settlement before150ms',!!k.keeping(bcol),true); advance(100);
check('settled jump cleans async work',[k.keeping(bcol),timers.length,bcol.style.overflowAnchor],[null,0,'none']);
// No stale pre-jump restoration after settle.
a.y+=40; advance(250); check('no follow after settlement',bcol.scrollTop,970);
// Initial smooth motion alone is not a layout mutation.
animate=true; jumps=[]; k.jump(a,{behavior:'smooth'});
for(var i=0;i<8;i++){bcol.scrollTop-=20;bcol.fire('scroll');advance(16);}
check('smooth motion is not user intent',[jumps.length,!!k.keeping(bcol)],[1,true]);
a.y+=60;advance(16);check('smooth layout corrected instantly',jumps[jumps.length-1][2],'instant');advance(250);animate=false;
// Mutations and ordinary keeps do not renew the hard cap.
k.jump(a);for(var i=0;i<24;i++){a.y+=10;k.keep(b).apply();advance(80);}
advance(79);check('before cap',!!k.keeping(bcol),true);advance(1);check('non-renewing2s cap',[k.keeping(bcol),timers.length],[null,0]);
['wheel','touchstart','touchmove','pointerdown'].forEach(function(type){
  k.jump(a,{behavior:'smooth'});bcol.fire(type);var before=bcol.scrollTop;a.y+=100;advance(250);
  check(type+' immediately cancels',[k.keeping(bcol),bcol.scrollTop,timers.length],[null,before,0]);
});
['ArrowUp','ArrowDown','ArrowLeft','ArrowRight','PageUp','PageDown','Home','End',' ','Spacebar'].forEach(function(key){
  k.jump(a);winFire('keydown',{key:'x',target:a});check('non-scroll key',!!k.keeping(bcol),true);
  winFire('keydown',{key:key,target:a});check(key+' cancels',[k.keeping(bcol),timers.length],[null,0]);
});
check('smooth navigation stopped on intent',stopped,14);
reduced=true;k.jump(a,{behavior:'smooth'});check('reduced motion',jumps[jumps.length-1][2],'instant');bcol.fire('wheel');reduced=false;
a.y=10;k.jump(a);advance(250);check('clamped edge settles',[bcol.scrollTop,k.keeping(bcol)],[0,null]);
a.y=1000;k.jump(a);advance(80);a.connected=false;
var replacement=topic(board,'replacement',bcol,1300);replacement.id='a';advance(16);
check('replacement target follows',bcol.scrollTop,1070);replacement.connected=false;advance(16);
check('removed jump target ends',[k.keeping(bcol),timers.length],[null,0]);
var d=topic(plain,'document',html,900),p=topic(bpins,'pin',bpins,700);
k.jump(d);d.y+=100;advance(16);check('document correction',html.scrollTop,620);winFire('touchstart');
k.jump(p,{block:'start'});p.y+=80;advance(16);check('pinned correction',bpins.scrollTop,780);bpins.fire('pointerdown');
check('jumps do not add permanent input hooks',(winOn.keydown||[]).length,nHooks+2);
`)
}

// Centered navigation re-measures every frame, so its destination must not
// depend on where its own scroll leaves a sticky head. A 40px head sticking
// at 46px sits 105px above a 40px target; landing centered (clearance 124
// below 50px scroll padding) brings the head to 95px, within the old scan's
// adoption line (50 + 46 + 1), whose larger top moved the destination back
// to 399.5, where the head no longer qualified: 405 and 399.5 alternated
// every frame until the 2 s cap. The top pill hiding at home closed the same
// loop through the caller's clearance.
func TestViewKitCenterClearanceUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
win.matchMedia=function(){return {matches:false};};
var lands=[];
El.prototype.scrollTo=function(opt){lands.push(opt.top);this.scrollTop=opt.top;};
var nav=body.add(new El('nav'));nav.oy='auto';nav.scrollHeight=4000;nav.clientHeight=700;nav.padding='50px';
var navBoard=nav.add(new El('navBoard'));
var head=topic(navBoard,'navHead',nav,500);head.candidate=false;head.className='tophead';head.sticky=true;head.stick=46;
var target=topic(navBoard,'navTarget',nav,797);
var k=viewKit(win), ends=[];
function go(clearance){lands=[];ends=[];k.jump(target,{centerVisible:true,clearance:clearance,onEnd:function(r){ends.push(r);}});advance(2100);}
go(function(){return 124;});
check('approaching sticky head does not move the destination',[lands,nav.scrollTop,ends],[[405],405,['settled']]);
// Rail capsules set the head's sticky top and the pill's top from the topics
// above, which the jump changes: the caller's clearance is latched when the
// jump starts and read once more when the landing settles (146 centers at
// 394, back under 400, where it is not read again).
var reads=0;
nav.scrollTop=0;
go(function(){reads++;return nav.scrollTop>=400?146:124;});
check('scroll-dependent clearance corrects once',[lands,nav.scrollTop,ends,reads],[[405,394],394,['settled'],2]);
nav.scrollTop=1500;
go(function(){return nav.scrollTop>1000?168:124;});
check('the destination clearance replaces the origin one',[lands,nav.scrollTop,ends],[[383,405],405,['settled']]);
// Late layout still moves the target and is followed.
nav.scrollTop=0;setTimeout(function(){target.y+=80;},67);
go(function(){return 124;});
check('late layout is followed',[lands,nav.scrollTop,ends],[[405,485],485,['settled']]);
target.y=797;
// The top pill (top 56, 28px) hides at the scroller's home with nothing
// above: clearance 84 clamps a target at 365 to 0, where the pill hides and
// clearance 0 centers it at 10, where the pill shows again. 0 and 10
// alternated every frame until the cap. Navigation reserves the pill's slot
// while hidden (stream-navigation.js), and the kit bounds a clearance that
// still follows it to one correction.
head.connected=false;target.y=365;
function pill(){return nav.scrollTop>4?84:0;}
nav.scrollTop=600;go(pill);
check('pill shown at the start: one correction',[lands,nav.scrollTop,ends],[[0,10],10,['settled']]);
nav.scrollTop=0;go(function(){return 84;});
check('reserved pill slot: home stays put',[lands,nav.scrollTop,ends],[[0],0,['settled']]);
`)
}

func TestViewKitHomeReleaseUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
var reduced=false, lands=[];
win.matchMedia=function(){return {matches:reduced};};
El.prototype.scrollTo=function(opt){lands.push({top:opt.top,behavior:opt.behavior});this.scrollTop=opt.top;};
var k=viewKit(win), a=topic(board,'home',bcol,100), b=topic(board,'reading',bcol,400);
bcol.scrollTop=200;
var capture=k.keep(b), pin=k.pin(b), prepared=0;
writes=0;
k.jump(a,{top:0,behavior:'smooth',prepare:function(){
  prepared++;
  a.y+=300;b.y+=300;
  capture.apply();pin.apply();k.keep(b).apply();
  check('release morph cannot write a keep/pin correction',writes,0);
}});
check('one owner releases then navigates',[prepared,writes,lands],[1,1,[{top:0,behavior:'smooth'}]]);
a.y+=800;b.y+=800;ros.forEach(function(r){r.fire();});advance(48);
check('absolute home ignores layout during navigation',[bcol.scrollTop,writes],[0,1]);
advance(400);check('home navigation settles',k.keeping(bcol),null);
// Replacing an already-running explicit follow must end its observer before
// preparing the release; the old destination cannot write during the morph.
k.jump(b,{offset:0});
var oldRO=ros[ros.length-1];writes=0;lands=[];reduced=true;
k.jump(a,{top:0,behavior:'smooth',prepare:function(){b.y+=99;k.keep(b).apply();}});
oldRO.fire();advance(48);
check('replacement/reduced home has one instant writer',[oldRO.off,writes,lands],[true,1,[{top:0,behavior:'instant'}]]);
advance(400);
var d=topic(plain,'document-home',html,200);html.scrollTop=500;lands=[];
k.jump(d,{top:0,behavior:'smooth'});d.y+=100;advance(48);
check('document root uses the same absolute home owner',[html.scrollTop,lands],[0,[{top:0,behavior:'instant'}]]);
`)
}

// Overview's enter, pick and exit place a card at an offset right away. The
// click that asked for it already started the user-scroll cooldown, so place
// must write through it (keep would only record a capture), hold the card
// while late layout above it settles, and yield to the user's next scroll.
func TestViewKitPlaceUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
win.matchMedia = function () { return { matches: false }; };
El.prototype.scrollTo = function (opt) { this.scrollTop = opt.top; };
var k = viewKit(win), a = topic(board, 'a', bcol, 900), b = topic(board, 'b', bcol, 2400);
k.keep(a, { capture: false });
bcol.fire('pointerdown');
k.place(b, { offset: 30 });
check('place writes through the click cooldown', bcol.scrollTop, 2400 - 30);
bcol.fire('scroll'); b.y += 176; advance(48);
check('late layout above is followed', bcol.scrollTop, 2576 - 30);
advance(400);
check('it settles and releases the scroller', k.keeping(bcol), null);
var h = k.keep(b); b.y += 40; writes = 0; h.apply();
check('a capture after it settles writes again', writes, 1);
k.place(a, { offset: 0 }); var held = bcol.scrollTop; bcol.fire('wheel'); a.y += 60; advance(48);
check('the user scroll ends the hold', [bcol.scrollTop, k.keeping(bcol)], [held, null]);
`)
}

// Gallery cards own transient inner scrollers even when the dashboard stays mounted.
func TestViewKitSweepsDetachedScrollOwners(t *testing.T) {
	runViewKit(t, `
El.prototype.scrollTo = function (opt) { this.scrollTop = opt.top; };
var k=viewKit(win);
k.own([bcol]);
var baseline=(winOn.keydown || []).length;
for (var i=0;i<4;i++) {
  var sc=body.add(new El('card'+i)); sc.oy='auto'; sc.clientHeight=400; sc.scrollHeight=1200;
  var row=topic(sc,'row'+i,sc,100);
  k.own([sc]);
  var pin=k.pin(row);
  var keep=k.keep(row,{offset:100});
  check('transient owner adds one window handler',winOn.keydown.length,baseline+1);
  sc.connected=false; row.connected=false;
  k.sweep(); k.sweep();
  check('sweep releases window handler',winOn.keydown.length,baseline);
  check('sweep releases owner input and scroll handlers',Object.keys(sc.on).reduce(function(n,t){return n+sc.on[t].length;},0),0);
  check('sweep clears owner marker and pin', [!!sc.wbScrollOwner,k.pinning()],[false,0]);
  var before=writes; keep.apply(); advance(1600);
  check('retired owner performs no late scroll writes',writes,before);
  sc.connected=row.connected=true;
  k.place(row,{offset:0});
  var ro=ros[ros.length-1];
  check('live jump schedules follow and cap',!!k.keeping(sc) && timers.length > 0,true);
  sc.connected=row.connected=false;
  k.sweep();
  check('sweep cancels jump, observer and timers',[k.keeping(sc),ro.off,timers.length,winOn.keydown.length],[null,true,0,baseline]);
  before=writes; row.y+=100; ro.fire(); advance(2100);
  check('retired jump cannot write later',writes,before);
}
check('connected owner stays installed',bcol.wbScrollOwner,true);
`)
}

func TestViewKitPanelTopAlignmentUnderNode(t *testing.T) {
	runViewKit(t, `
win.matchMedia=function(){return {matches:false};};
El.prototype.scrollTo=function(o){this.scrollTop=o.top;};
var k=viewKit(win), a=topic(board,'panel',bcol,1000), c=80;
k.jump(a,{centerVisible:true,alignTop:true,clearance:function(){return c;}});
check('short panel flush below clearance',bcol.scrollTop,920);
c=110;advance(2100);
check('destination clearance rechecked',bcol.scrollTop,890);
a.y+=70;k.jump(a,{centerVisible:true,alignTop:true,clearance:110});
a.y+=50;advance(48);check('late layout follows top alignment',bcol.scrollTop,1010);advance(2100);
a.y=20;k.jump(a,{centerVisible:true,alignTop:true,clearance:110});check('home clamp',bcol.scrollTop,0);advance(2100);
a.y=5000;k.jump(a,{centerVisible:true,alignTop:true,clearance:110});check('end clamp',bcol.scrollTop,3500);advance(2100);
a.y=1000;k.jump(a,{centerVisible:true,clearance:80});check('question remains centered',bcol.scrollTop,730);advance(2100);
var landed=[], recheck;
win.WsBoardAnchor={free:function(){return true;},land:function(n,y,s,o,r){landed.push(y);recheck=r;return true;}};
c=80;k.jump(a,{centerVisible:true,alignTop:true,clearance:function(){return c;}});
check('free canvas top alignment',landed,[920]);c=110;check('free canvas recheck',recheck(),890);
win.WsBoardAnchor=null;
win.WsBoardScroll={owns:function(s){return s===bcol;},jump:function(y){landed.push(y);},keep:function(){return {};},keeping:function(){return null;}};
k.jump(a,{centerVisible:true,alignTop:true,clearance:110});check('board owner top alignment',landed,[920,890]);
`)
}

func TestViewKitOverflowGenerationUnderNode(t *testing.T) {
	runViewKit(t, `
var box = body.add(new El('speculative')), leaf = box.add(new El('leaf'));
box.oy = 'auto'; box.scrollHeight = 80; box.clientHeight = 100;
var reads = 0, originalStyle = win.getComputedStyle;
win.getComputedStyle = function (el) { if (el === box) reads++; return originalStyle(el); };
var k = viewKit(win);
function discover() { check('speculative document scroller', k.snapshot().scroller(leaf) === html, true); }
discover(); check('first overflow read', reads, 1);
advance(50); discover(); check('elapsed time reuses style', reads, 1);
k.invalidate(); discover(); check('explicit generation', reads, 2);
winFire('resize'); discover(); check('resize generation', reads, 3);
box.className = 'changed'; discover(); check('class change', reads, 4);
box.attrs.style = 'overflow-y:auto'; discover(); check('style change', reads, 5);
var mutation, options;
win.MutationObserver = function (cb) { mutation = cb; this.observe = function (node, opt) { check('observer root', node === html, true); options = opt; }; };
k = viewKit(win); discover();
check('observer attributes', options, { attributes:true, subtree:true, attributeFilter:['data-max','data-overview','data-overview-live','data-docked','data-board-free'] });
mutation(); discover(); check('attribute generation', reads, 7);
`)
}

func TestViewKitSnapshotScrollerShortCircuitUnderNode(t *testing.T) {
	runViewKit(t, `
var styleReads = 0, geomReads = 0, originalStyle = win.getComputedStyle;
win.getComputedStyle = function (el) { styleReads++; return originalStyle(el); };
function instrumentGeom(el, sh, ch) {
  el._sh = sh; el._ch = ch;
  Object.defineProperty(el, 'scrollHeight', { get: function () { geomReads++; return this._sh; }, configurable: true });
  Object.defineProperty(el, 'clientHeight', { get: function () { geomReads++; return this._ch; }, configurable: true });
}
var gal = body.add(new El('gal')); gal.className = 'gal-pbody'; gal.oy = 'auto';
gal.classList = { contains: function (c) { return c === 'gal-pbody'; } };
instrumentGeom(gal, 2000, 400);
var card = gal.add(new El('card'));
var bc = body.add(new El('bc')); bc.className = 'bc-body'; bc.oy = 'auto';
bc.classList = { contains: function (c) { return c === 'bc-body'; } };
instrumentGeom(bc, 1600, 300);
var bcItem = bc.add(new El('bcItem'));
instrumentGeom(bcol, 4000, 500);
var rboard = bcol.add(new El('r-board'));
var bItem = rboard.add(new El('bItem'));
var grid = body.add(new El('grid')); grid.mode = 'live'; grid.classList = { contains: function (c) { return c === 'dgrid' || c === grid.mode; } };
grid.add(bcol);

var k = viewKit(win);
// 1) Before wbScrollOwner is set, ownsBody(p) is checked before scrollHeight/clientHeight.
styleReads = 0; geomReads = 0;
check('gal owner without forced geom', k.snapshot().scroller(card) === gal, true);
check('ownsBody skips scrollHeight/clientHeight on first walk', geomReads, 0);
check('overflowYOf runs once on unowned first walk', styleReads, 1);

// 2) Repeated snapshot().scroller() reuses persistent scrollerCache with 0 style and 0 geom reads.
styleReads = 0; geomReads = 0;
check('cached gal scroller across fresh snapshot', k.snapshot().scroller(card) === gal, true);
check('persistent cache skips getComputedStyle', styleReads, 0);
check('persistent cache skips scrollHeight/clientHeight', geomReads, 0);

// 3) Known body owners with wbScrollOwner skip both getComputedStyle and forced layout even on cold cache.
k.own([gal, bc, bcol]);
k.invalidate();
styleReads = 0; geomReads = 0;
var snap = k.snapshot();
check('owned gal fast path', snap.scroller(card) === gal, true);
check('owned bc fast path', snap.scroller(bcItem) === bc, true);
check('owned bcol fast path', snap.scroller(bItem) === bcol, true);
check('fast scroll owners perform zero getComputedStyle reads', styleReads, 0);
check('fast scroll owners perform zero scrollHeight/clientHeight reads', geomReads, 0);

// Board-first pages keep #bcol as an owned anchor, but the document is the
// actual scroller. The shared cache must follow the live/board transition
// without probing styles or geometry on either known path.
grid.mode = 'board';
styleReads = 0; geomReads = 0;
snap = k.snapshot();
check('document-flow board uses document scroller', snap.scroller(bItem) === html, true);
check('document-flow keep exposes document scroller', k.keep(bItem, { capture: false }).scroller === html, true);
check('document-flow fast path performs zero getComputedStyle reads', styleReads, 0);
check('document-flow fast path performs zero scrollHeight/clientHeight reads', geomReads, 0);

grid.mode = 'live';
styleReads = 0; geomReads = 0;
check('live transition restores bounded column', k.snapshot().scroller(bItem) === bcol, true);
check('live transition keeps zero fast-path reads', [styleReads, geomReads], [0, 0]);
`)
}

// A snapshot-local suffix is valid only for that read pass, never as a
// persistent ancestry proof after a subtree moves.
func TestViewKitSnapshotMovedSubtreeUnderNode(t *testing.T) {
	runViewKit(t, `
var a = body.add(new El('ownerA')), b = body.add(new El('ownerB'));
a.wbScrollOwner = b.wbScrollOwner = true;
a.classList = b.classList = {contains:function(c){return c === 'bc-body';}};
var shared = a.add(new El('shared')), first = shared.add(new El('first'));
var branch = shared.add(new El('branch')), second = branch.add(new El('second'));
var k = viewKit(win), snap = k.snapshot();
check('first seeds shared ancestry', snap.scroller(first) === a, true);
check('deeper sibling uses local suffix', snap.scroller(second) === a, true);
b.add(branch);
check('fresh snapshot follows moved branch', k.snapshot().scroller(second) === b, true);
check('direct lookup follows moved branch', k.keep(second, {capture:false}).scroller === b, true);
`)
}

// Sticky-head discovery is indexed once per document and maintained from
// subtree and class mutations. Captures keep style, visibility and geometry
// fresh, in document order, with scroller containment checked at capture.
func TestViewKitStickyHeadIndexUnderNode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runViewKit(t, `
var k = viewKit(win);
var stickyScans = 0, originalDocQSA = document.querySelectorAll;
document.querySelectorAll = function (sel) {
  if (sel.indexOf('.tophead') >= 0) stickyScans++;
  return originalDocQSA.call(document, sel);
};
function stickyHead(parent, name, sc, y, cls, height) {
  var n = parent.add(new El(name));
  n.sc = sc; n.y = y; n.className = cls; n.sticky = true; n.height = height; n.candidate = false;
  return n;
}
function oldTop(scroller) {
  var main = scroller === (document.scrollingElement || document.documentElement);
  var r = main ? { top: 0, bottom: win.innerHeight || scroller.clientHeight } : scroller.getBoundingClientRect();
  var top = Math.max(0, r.top + (main ? 0 : scroller.clientTop || 0));
  var bottom = Math.min(win.innerHeight || scroller.clientHeight, main ? r.bottom : r.top + (scroller.clientTop || 0) + scroller.clientHeight);
  var style = win.getComputedStyle(scroller);
  top += parseFloat(style.scrollPaddingTop) || 0;
  var heads = main ? originalDocQSA.call(document, '.tophead, .bc-hd') : scroller.querySelectorAll('.tophead, .bc-hd');
  heads.filter(k.rendered).forEach(function (head) {
    var hs = win.getComputedStyle(head), h = head.getBoundingClientRect();
    if (hs.position === 'sticky' && h.height && h.top <= top + (parseFloat(hs.top) || 0) + 1 && h.bottom > top) top = Math.max(top, h.bottom);
  });
  return top;
}
function vp(scroller) { return k.keep(body, { scroller: scroller, capture: false }).viewport().top; }
var h1 = stickyHead(board, 'h1', bcol, 0, 'tophead', 30);
var h2 = stickyHead(board, 'h2', bcol, 30, 'bc-hd', 50);
var probe = board.add(new El('probe')); probe.sc = bcol; probe.y = 10; probe.height = 20;
check('initial document-order sticky top', vp(bcol), 130);
check('first capture seeds once', stickyScans, 1);
check('initial parity', vp(bcol), oldTop(bcol));
for (var i = 0; i < 3; i++) { vp(bcol); k.keep(probe, { capture: false }).viewport(); }
check('repeated captures do not rescan', stickyScans, 1);
// Fresh style and geometry reads without membership churn.
h2.y = 200; check('fresh geometry drops out-of-range head', vp(bcol), 80);
h2.y = 30; h1.sticky = false; check('fresh style skips non-sticky head', vp(bcol), 50);
h1.sticky = true; check('style restore', vp(bcol), 130);
// Same-task reorder is seen through takeRecords and reads in document order.
var reads = [], r1 = h1.getBoundingClientRect, r2 = h2.getBoundingClientRect;
h1.getBoundingClientRect = function () { reads.push('h1'); return r1.call(h1); };
h2.getBoundingClientRect = function () { reads.push('h2'); return r2.call(h2); };
board.insertBefore(h2, h1);
reads = [];
check('same-task reorder reaches capture', vp(bcol), 80);
check('reordered heads read in document order', reads, ['h2', 'h1']);
check('reorder parity', vp(bcol), oldTop(bcol));
board.insertBefore(h1, h2);
check('same-task reorder back', vp(bcol), 130);
reads = []; vp(bcol);
check('restored read order', reads, ['h1', 'h2']);
h1.getBoundingClientRect = r1; h2.getBoundingClientRect = r2;
// Class changes enter and leave membership in the same task, and via callback.
var h3 = board.add(new El('h3')); h3.sc = bcol; h3.y = 80; h3.height = 40; h3.sticky = true; h3.className = 'other'; h3.candidate = false;
check('unmatched class is excluded', vp(bcol), 130);
h3.classList.add('tophead');
check('same-task class add reaches capture', vp(bcol), 170);
check('class add parity', vp(bcol), oldTop(bcol));
h3.className = 'other';
check('same-task class remove reaches capture', vp(bcol), 130);
h3.className = 'tophead'; deliverMutations();
check('observer callback class add', vp(bcol), 170);
h3.className = 'other'; deliverMutations();
check('observer callback class remove', vp(bcol), 130);
// Insertion, wrapper subtrees, removal and disconnected entries.
var nest = body.add(new El('nest')); nest.oy = 'auto'; nest.scrollHeight = 2000; nest.clientHeight = 400; nest.top = 100;
var nprobe = nest.add(new El('nprobe')); nprobe.sc = nest; nprobe.y = 10; nprobe.height = 20;
check('empty nested scroller top', vp(nest), 100);
check('empty nested parity', vp(nest), oldTop(nest));
var h5 = stickyHead(nest, 'h5', nest, 0, 'bc-hd', 30);
check('inserted nested head same task', vp(nest), 130);
check('nested parity', vp(nest), oldTop(nest));
var wrap2 = nest.add(new El('wrap2')); wrap2.sc = nest; wrap2.y = 30;
var h6 = stickyHead(wrap2, 'h6', nest, 30, 'tophead', 20);
check('inserted wrapper head same task', vp(nest), 150);
check('wrapper parity', vp(nest), oldTop(nest));
nest.removeChild(wrap2);
check('removed subtree head same task', vp(nest), 130);
check('removed subtree parity', vp(nest), oldTop(nest));
nest.removeChild(h5);
check('removed head same task', vp(nest), 100);
nest.appendChild(h5);
check('reinserted head returns', vp(nest), 130);
h5.connected = false;
check('disconnected entry purged at capture', vp(nest), 100);
h5.connected = true;
check('direct reconnect without insertion stays out', vp(nest), 100);
nest.appendChild(h5);
check('insertion restores purged head', vp(nest), 130);
// Nested scroller containment checks at capture, including moves.
var s1 = body.add(new El('s1')); s1.oy = 'auto'; s1.scrollHeight = 2000; s1.clientHeight = 400; s1.top = 100;
var s2 = body.add(new El('s2')); s2.oy = 'auto'; s2.scrollHeight = 2000; s2.clientHeight = 400; s2.top = 200;
var s1probe = s1.add(new El('s1probe')); s1probe.sc = s1; s1probe.y = 10; s1probe.height = 20;
var s2probe = s2.add(new El('s2probe')); s2probe.sc = s2; s2probe.y = 10; s2probe.height = 20;
var s1head = stickyHead(s1, 's1head', s1, 0, 'tophead', 200);
check('nested scroller head included', vp(s1), 300);
check('nested scroller excludes other scroller heads', vp(s2), 200);
check('nested containment parity s2', vp(s2), oldTop(s2));
s2.appendChild(s1head); s1head.sc = s2; s1head.y = 0;
check('moved head leaves old scroller same task', vp(s1), 100);
check('moved head enters new scroller same task', vp(s2), 400);
check('moved containment parity', vp(s2), oldTop(s2));
var m1 = stickyHead(plain, 'm1', html, 0, 'tophead', 30);
check('main document includes document heads', vp(html), 30);
check('main document parity', vp(html), oldTop(html));
check('main inclusion does not scan again', stickyScans, 1);
// Unrelated churn must not read style/geometry or rescan the document.
var styleReads = 0, rectReads = 0;
var origStyle = win.getComputedStyle, origRect = El.prototype.getBoundingClientRect;
win.getComputedStyle = function (el) { styleReads++; return origStyle(el); };
El.prototype.getBoundingClientRect = function () { rectReads++; return origRect.call(this); };
var scansBeforeChurn = stickyScans;
var other = board.add(new El('other')); other.sc = bcol; other.y = 10; other.className = 'noise';
other.className = 'noise-2'; other.classList.add('noise-3'); other.classList.remove('noise-3');
var otherWrap = board.add(new El('otherWrap'));
var otherLeaf = otherWrap.add(new El('otherLeaf'));
otherLeaf.className = 'noise-4';
board.removeChild(otherWrap);
board.insertBefore(other, h1);
deliverMutations();
check('unrelated churn does not read style or geometry', [styleReads, rectReads], [0, 0]);
check('unrelated churn does not rescan document', stickyScans, scansBeforeChurn);
win.getComputedStyle = origStyle; El.prototype.getBoundingClientRect = origRect;
check('unrelated churn keeps parity', vp(bcol), oldTop(bcol));
// One seed per document across viewKit instances; disposal releases it.
function stickyObservers() { return moList.filter(function (m) { return m.opts && m.opts.childList && m.opts.attributeFilter && m.opts.attributeFilter.indexOf('class') >= 0; }); }
var obs = stickyObservers();
check('one sticky observer for document', obs.length, 1);
var shared = viewKit(win);
var shareSc = body.add(new El('shareSc')); shareSc.oy = 'auto'; shareSc.scrollHeight = 1000; shareSc.clientHeight = 200; shareSc.top = 60;
check('second viewKit reuses document seed', [shared.keep(body, { scroller: shareSc, capture: false }).viewport().top, stickyScans, stickyObservers().length], [60, 1, 1]);
shared.dispose();
check('disposing one viewKit keeps shared index alive', [obs[0].active, stickyScans], [true, 1]);
var stickyKey = typeof Symbol === 'function' ? Symbol.for('ws.viewKit.stickyHeads') : '__wsViewKitStickyHeads';
k.dispose();
check('disposal disconnects sticky observer and drops index', [obs[0].active, document[stickyKey]], [false, undefined]);
var beforeReuse = stickyScans;
check('reuse after disposal seeds once', [vp(bcol), stickyScans], [oldTop(bcol), beforeReuse + 1]);
`)
}
