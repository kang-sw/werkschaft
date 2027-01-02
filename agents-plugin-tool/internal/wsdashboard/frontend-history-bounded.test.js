// Pure Node: bounded automatic history reads (stream-range.js) on the
// whiteboard's lazy-history DOM fixture (wswhiteboard/stream_lazy_target_test.go).
// A host with window.wbHistoryRange answers tail=, before=/limit= and entry=;
// automatic flows never ask a whole topic, explicit flows still do.
const { test } = require('node:test');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const wb = path.join(__dirname, '../wswhiteboard');
const prelude = fs.readFileSync(path.join(wb, 'check_form_test.go'), 'utf8').split('const formPrelude = `')[1].split('`')[0];
const region = fs.readFileSync(path.join(wb, 'stream_lazy_target_test.go'), 'utf8').split('script := `')[1].split('` + cases')[0];
const [head, rest] = region.split('` + formPrelude + `');
const [mid, tail] = rest.split('` + string(encoded) + `');
// History fixtures need the page's layout scheduler before the stream (mirrors
// wswhiteboard whiteboardTestAsset); production scheduling is unconditional.
const asset = readAssetSource('wswhiteboard', 'layout-phase.js') + '\n' + readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;');
const harness = head + prelude + mid.replace('window.historyKit = {', 'window.historyKit = {visible:function(){return false;},') + JSON.stringify(asset) + tail + `
var ranges=[];
window.wbHistoryRange=function(query){return new Promise(resolve=>ranges.push({query:query,resolve:resolve}));};
var keep=window.historyKit.keep;window.historyKit.keep=function(){var k=keep.apply(this,arguments);k.visible=function(){return false;};return k;};
function lgap(after,before,count){return '<div class="history-gap" data-lazy data-after="'+after+'" data-before="'+before+'" data-count="'+count+'" data-from="" data-to=""><span class="gap-label"></span><span class="gap-range"></span><button data-load="up"></button><button data-load="down" hidden></button><template data-history-gap></template></div>';}
function lsec(name,after,before,count,rows){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+lgap(after,before,count)+(rows||row(before))+'</div></div></section>';}
function fsec(name,n){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+gap(false,row(n-3)+row(n-2)+row(n-1))+row(n)+'</div></div></section>';}
function lrows(from,to){var s='';for(var i=from;i<=to;i++)s+=row(i);return s;}
function topicOf(name){return root.querySelectorAll('section.topic').find(s=>s.getAttribute('data-topic')===name);}
function fold(a,b){var s='<div class="timeline-row" data-row="e'+a+'" data-count="'+(b-a+1)+'" data-from="c'+a+'" data-to="c'+b+'"><details class="system-run" data-key="system:e'+a+'" data-history-anchor="e'+a+'"><summary><span class="rl"></span><span class="lbl"></span></summary>';for(var i=a;i<=b;i++)s+='<article class="wb-entry system" data-entry="e'+i+'" id="e'+i+'"><div class="entry-line"><time class="entry-at">c'+i+'</time></div></article>';return s+'</details></div>';}
function full(name,live){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+live+'</div></div></section>';}
function entryIds(sec){var out=sec.querySelectorAll('.wb-entry[data-entry]').map(e=>e.getAttribute('data-entry'));sec.querySelectorAll('template').forEach(t=>t.content&&t.content.querySelectorAll('.wb-entry[data-entry]').forEach(e=>out.push(e.getAttribute('data-entry'))));return out;}
function notOnce(sec,a,b){var got=entryIds(sec),out=[];for(var i=a;i<=b;i++){var n=got.filter(x=>x==='e'+i).length;if(n!==1)out.push('e'+i+'x'+n);}return out;}
function foldOf(r){var f=r.querySelector('details.system-run');return [r.getAttribute('data-row'),r.getAttribute('data-count'),r.getAttribute('data-from'),r.getAttribute('data-to'),f.getAttribute('data-key'),f.getAttribute('data-history-anchor'),f.querySelector('.lbl').textContent,f.querySelectorAll('.wb-entry').length];}
function heldRows(g){var t=g.querySelector('template');return t?Array.from(t.content.children):[];}
function done(){scriptDone=true;if(bad.length)throw Error(bad.join('\\n'));}
`;

function runCase(name, body) {
  const r = spawnSync(process.execPath, ['-'], { input: harness + body + '\n})().catch(e=>{console.error(e);process.exitCode=1;});', encoding: 'utf8', timeout: 60000 });
  assert.equal(r.status, 0, name + '\n' + r.stdout + r.stderr);
}

test('a restored deferred topic materializes from tail=, then one clamped before page; never a whole topic', () => {
  runCase('deferred-restore', `(async function(){
  root=templates(parse('<template data-history-topic="d" data-lazy></template>'));
  var saved={key:'d',shown:true,rows:['e2','e3','e4','e5','e6','e9'],entries:['e2','e3','e4','e5','e6','e9'],loaded:[],folds:[],pending:[],panels:[],systems:[]};
  window.wbHistory.init(root);window.wbHistory.restore(root,[saved]);await drain();
  check('deferred restore asks tail',requests.map(r=>r.query),['name=d&tail=50']);
  requests[0].resolve([{name:'d',html:lsec('d',0,7,6,row(7)+row(8)+row(9))}]);await drain();
  var sec=topicOf('d');
  check('tail section materialized',!!sec,true);
  check('one clamped before page',ranges.map(r=>r.query),['name=d&before=7&limit=50&stubs=1']);
  check('no whole-topic request',requests.length,1);
  ranges[0].resolve({topic:'d',rows_html:lrows(2,6),first_seq:2,last_seq:6,remaining:1,incarnation:'',revision:1});await drain();
  check('restored rows inserted',['e2','e6'].map(id=>!!root.querySelector('[id="'+id+'"]')),[true,true]);
  check('gap stays with the rest',sec.querySelector('.history-gap').getAttribute('data-before'),'2');
  check('gap count drops',sec.querySelector('.history-gap').getAttribute('data-count'),'1');
  check('no second page',ranges.length,1);
  done();`);
});

test('restore limit is the missing entry count clamped to [50, 200]', () => {
  runCase('clamp', `(async function(){
  for (const [missing, limit, shown] of [[120,120,false],[900,200,false],[130,130,true],[20,50,true]]) {
    root=templates(parse(lsec('t',0,1000,999)));ranges=[];requests=[];
    var rows=[];for(var i=1;i<=missing;i++)rows.push('e'+i);
    window.wbHistory.init(root);
    // A shown topic counts its missing entries (rows hold several), not rows.
    window.wbHistory.restore(root,[{key:'t',shown:shown,rows:shown?['e1']:rows,loaded:rows,entries:shown?rows:[],folds:[],pending:[],panels:[],systems:[]}]);await drain();
    check('limit for '+missing+(shown?' shown':''),ranges.map(r=>r.query),['name=t&before=1000&limit='+limit+'&stubs=1']);
    check('no whole topic for '+missing,requests.length,0);
    ranges[0].resolve(null);await drain();
    check('failed page leaves the gap lazy',!!topicOf('t').querySelector('.history-gap[data-lazy]'),true);
  }
  done();`);
});

test('visibility fill stops on the first page when visible rows cover the window', () => {
  runCase('fill', `(async function(){
  root=templates(parse(lsec('a',0,90,89)));
  window.wbHistory.init(root);await drain();
  check('one fill page',ranges.map(r=>r.query),['name=a&before=90&limit=50&stubs=1']);
  check('no whole-topic fill',requests.length,0);
  ranges[0].resolve({topic:'a',rows_html:lrows(40,89),first_seq:40,last_seq:89,remaining:39,incarnation:'',revision:1});await drain();
  check('page rows inserted',!!root.querySelector('[id="e40"]'),true);
  var g=topicOf('a').querySelector('.history-gap');
  check('gap still lazy',g.hasAttribute('data-lazy'),true);
  check('gap cursor advanced',g.getAttribute('data-before'),'40');
  window.wbHistory.init(root);
  await drain();
  check('still one page',ranges.length,1);
  check('placeholder cleared',topicOf('a').querySelector('.wb-history').hasAttribute('data-loading'),false);
  done();`);
});

test('500 collapsed logs stop at four pages per binding and per click, then exhaust in order', () => {
  runCase('dense', `(async function(){
  window.setTimeout=setImmediate;window.clearTimeout=clearImmediate;
  function logs(a,b){return fold(a,b).replace('class="system-run"', 'class="system-run wb-lfold"').replaceAll('wb-entry system','wb-entry agent');}
  root=templates(parse(lsec('dense',0,451,450,logs(451,500))));
  const host=root.querySelector('.wb-history'), gap=host.querySelector('.history-gap');
  const rect=E.prototype.getBoundingClientRect;
  E.prototype.getBoundingClientRect=function(){
    if(!this.matches('.timeline-row'))return rect.call(this);
    const height=this.querySelector('details').open?1800:35;
    return {top:0,bottom:height,height};
  };
  async function serve(index){
    const before=451-index*50, first=before-50;
    require('node:assert/strict').equal(ranges.length,index+1,'single advancing request '+index);
    check('raw cursor '+index,ranges[index].query,'name=dense&before='+before+'&limit=50&stubs=1');
    ranges[index].resolve({topic:'dense',rows_html:logs(first,before-1),first_seq:first,last_seq:before-1,remaining:first-1});
    await drain();
  }
  window.wbHistory.init(root);await drain();
  for(let i=0;i<4;i++)await serve(i);
  const binding=host._wbRangeSettled;
  check('automatic ceiling',[ranges.length,host._wbHistoryFilling,gap.getAttribute('data-count'),gap.hasAttribute('data-loading')],[4,false,'250',false]);
  check('latched binding',!!binding,true);
  check('pages merge across SSR seam up to 200 then start a new fold',host.querySelectorAll('.timeline-row').map(r=>r.getAttribute('data-count')),['50','200']);
  window.wbHistory.init(root);await drain();
  check('re-init does not retry',ranges.length,4);
  click(gap.querySelector('[data-load="up"]'));
  for(let i=4;i<8;i++)await serve(i);
  check('independent click ceiling',[ranges.length,gap.getAttribute('data-before'),gap.hasAttribute('data-loading'),host._wbRangeSettled],[8,'51',false,binding]);
  click(gap.querySelector('[data-load="up"]'));await serve(8);
  check('exhaustion',[ranges.length,gap.isConnected,requests.length],[9,false,0]);
  check('every log once in order',entryIds(host),Array.from({length:500},(_,i)=>'e'+(i+1)));
  check('folds stay shut',host.querySelectorAll('details').every(f=>!f.open),true);
  done();`);
});

test('a complete answer still fills a gap a fill page narrowed', () => {
  runCase('narrowed', `(async function(){
  root=templates(parse(lsec('a',0,90,89)));
  window.wbHistory.init(root);await drain();
  ranges[0].resolve({topic:'a',rows_html:lrows(40,89),first_seq:40,last_seq:89,remaining:39,incarnation:'',revision:1});await drain();
  check('gap narrowed',topicOf('a').querySelector('.history-gap').getAttribute('data-before'),'40');
  var all=window.wbHistory.hydrateAll(root);await drain();
  check('explicit flow asks the whole topic',requests.map(r=>r.query),['name=a']);
  requests[0].resolve([{name:'a',html:'<section class="topic" data-topic="a"><div class="wb-history" data-history="a"><div class="history-live">'+gap(false,lrows(1,89))+row(90)+'</div></div></section>'}]);await all;await drain();
  var g=topicOf('a').querySelector('.history-gap');
  check('narrowed gap no longer lazy',g.hasAttribute('data-lazy'),false);
  var held=g.querySelector('template');
  var ids=held?Array.from(held.content.children).map(r=>r.getAttribute('data-row')):[];
  check('gap holds only the rows before its cursor',[ids.length,ids[0],ids[ids.length-1]],[39,'e1','e39']);
  done();`);
});

test('a page through a system run, then a target jump and palette: the cut fold rejoins the page fold, every entry once', () => {
  runCase('fold-chain', `(async function(){
  root=templates(parse(lsec('a',0,91,90)));
  window.wbHistory.init(root);await drain();
  check('one fill page',ranges.map(r=>r.query),['name=a&before=91&limit=50&stubs=1']);
  ranges[0].resolve({topic:'a',rows_html:fold(40,70)+lrows(71,90),first_seq:40,last_seq:90,remaining:39,incarnation:'',revision:1});await drain();
  var sec=topicOf('a'),g=sec.querySelector('.history-gap');
  check('page narrowed the gap into the run',[g.getAttribute('data-before'),g.hasAttribute('data-lazy')],['40',true]);
  check('target misses before the jump',window.wbHistory.loadTarget(root,'e20'),null);
  var wait=window.wbHistory.loading('e20');await drain();
  var asked=requests.find(r=>/^target=e20/.test(r.query))||requests[0];
  check('target asks the complete topic',!!asked,true);
  asked.resolve([{name:'a',html:full('a',gap(false,lrows(1,9)+fold(10,70)+lrows(71,90))+row(91))}]);
  requests.filter(r=>r!==asked).forEach(r=>r.resolve([]));await wait;await drain();
  check('every entry once after the jump',notOnce(sec,1,91),[]);
  var live=sec.querySelectorAll('.history-live > .timeline-row');
  check('one live fold, rejoined at the seam',live.filter(r=>r.querySelector('details.system-run')).map(foldOf),[['e10','61','c10','c70','system:e10','e10','61 · c10–c70',61]]);
  check('target reachable',(window.wbHistory.loadTarget(root,'e20')||{}).id,'e20');
  check('gap complete with the rows before the run',[g.isConnected,g.hasAttribute('data-lazy'),heldRows(g).map(r=>r.getAttribute('data-row')).join(),g.getAttribute('data-count')],[true,false,'e1,e2,e3,e4,e5,e6,e7,e8,e9','9']);
  var n=requests.length,all=window.wbHistory.hydrateAll(root);await drain();
  requests.slice(n).forEach(r=>r.resolve([{name:'a',html:full('a',gap(false,lrows(1,9)+fold(10,70)+lrows(71,90))+row(91))}]));await all;await drain();
  check('palette keeps every entry once',notOnce(sec,1,91),[]);
  check('palette leaves the rejoined fold',sec.querySelectorAll('details.system-run').map(f=>f.querySelectorAll('.wb-entry').length),[61]);
  check('nothing still lazy',!!sec.querySelector('.history-gap[data-lazy]'),false);
  done();`);
});

test('a complete fold cut at an SSR seam merges into the SSR fold; a non-fold overlap is refused', () => {
  runCase('fold-seam', `(async function(){
  root=templates(parse(lsec('b',0,40,39,fold(40,70)+lrows(71,80))));
  window.wbHistory.init(root);await drain();ranges.forEach(r=>r.resolve(null));await drain();
  var sec=topicOf('b'),g=sec.querySelector('.history-gap');
  var all=window.wbHistory.hydrateAll(root);await drain();
  requests.forEach(r=>r.resolve([{name:'b',html:full('b',gap(false,lrows(1,9)+fold(10,70)+lrows(71,79))+row(80))}]));await all;await drain();
  check('every entry once',notOnce(sec,1,80),[]);
  var held=heldRows(g);
  check('gap holds only the rows before the merged fold',[held.length,held[0].getAttribute('data-row'),held[held.length-1].getAttribute('data-row')],[9,'e1','e9']);
  check('cut fold merged into SSR fold',foldOf(sec.querySelector('.history-live > .timeline-row')),['e10','61','c10','c70','system:e10','e10','61 · c10–c70',61]);
  check('gap complete',[g.hasAttribute('data-lazy'),g.getAttribute('data-count'),g.getAttribute('data-from'),g.getAttribute('data-to')],[false,'9','','']);
  root=templates(parse(lsec('c',0,10,9,row(3)+row(10))));requests=[];ranges=[];
  window.wbHistory.init(root);await drain();ranges.forEach(r=>r.resolve(null));await drain();
  var pair='<div class="timeline-row" data-row="e2"><article class="wb-entry agent" data-entry="e2" id="e2"></article><article class="wb-entry agent" data-entry="e3" id="e3"></article></div>';
  all=window.wbHistory.hydrateAll(root);await drain();
  requests.forEach(r=>r.resolve([{name:'c',html:full('c',gap(false,row(1)+pair+lrows(4,9))+row(10))}]));await all;await drain();
  var c=topicOf('c').querySelector('.history-gap');
  check('non-fold overlap refused: gap stays lazy and empty',[c.hasAttribute('data-lazy'),heldRows(c).length],[true,0]);
  done();`);
});

test('an earlier panel body opens through entry=, dropping a stale incarnation', () => {
  runCase('entry', `(async function(){
  var panel='<div class="timeline-row" data-row="e3"><article class="wb-entry panel" data-entry="e3" id="e3"><div class="entry-panel"><button class="entry-panel-head"></button><div class="entry-body" data-lazy hidden></div></div></article></div>';
  document.documentElement.setAttribute('data-board-incarnation','inc1');
  root=templates(parse('<section class="topic" data-topic="p"><div class="wb-history" data-history="p"><div class="history-live">'+panel+row(4)+'</div></div></section>'));
  window.wbHistory.init(root);await drain();
  var d=root.querySelector('div.entry-panel'), body=d.querySelector('.entry-body');
  d.setAttribute('data-open','');body.hidden=false;document.on.toggle.forEach(fn=>fn({target:d}));
  check('entry read',ranges.map(r=>r.query),['name=p&entry=e3']);
  check('no whole-topic read',requests.length,0);
  check('body loading',body.getAttribute('data-loading'),'1');
  document.on.toggle.forEach(fn=>fn({target:d}));
  check('in-flight body dedup',ranges.length,1);
  ranges[0].resolve({topic:'p',entry:'e3',body_html:'<p>old</p>',incarnation:'inc0',revision:1});await drain();
  check('stale incarnation dropped',body.hasAttribute('data-lazy'),true);
  check('loading cleared',body.hasAttribute('data-loading'),false);
  document.on.toggle.forEach(fn=>fn({target:d}));
  ranges[1].resolve({topic:'p',entry:'e3',body_html:'<p>v1 body</p>',incarnation:'inc1',revision:1});await drain();
  check('body filled',[body.hasAttribute('data-lazy'),body.innerHTML],[false,'<p>v1 body</p>']);
  done();`);
});

test('a tail-filled deferred topic still hydrates completely for palette search and is never cached', () => {
  runCase('palette', `(async function(){
  var puts=[];window.wbHistoryCache={get:function(){},put:function(n){puts.push(n);}};
  root=templates(parse('<template data-history-topic="d" data-lazy></template>'));
  window.wbHistory.init(root);
  window.wbHistory.restore(root,[{key:'d',shown:false,rows:[],loaded:['e1'],entries:[],folds:[],pending:[],panels:[],systems:[]}]);await drain();
  requests[0].resolve([{name:'d',html:lsec('d',0,10,3)}]);await drain();
  var tpl=root.querySelector('template[data-history-topic]');
  ranges.forEach(r=>r.resolve(null));await drain();
  check('tail answer not cached',puts,[]);
  if(tpl){
    check('template filled, no longer lazy',tpl.hasAttribute('data-lazy'),false);
  }
  requests=[];
  var all=window.wbHistory.hydrateAll(root);await drain();
  check('palette asks the whole topic',requests.map(r=>r.query),['name=d']);
  requests[0].resolve([{name:'d',html:fsec('d',10)}]);await all;await drain();
  done();`);
});

test('a host without bounded reads keeps the whole-topic fill', () => {
  runCase('legacy', `(async function(){
  delete window.wbHistoryRange;
  root=templates(parse(lsec('a',0,90,89)));
  window.wbHistory.init(root);await drain();
  watches.filter(w=>w.opt.margin==='800px').forEach(w=>w.opt.onChange({visible:true}));await drain();
  check('legacy name request',requests.map(r=>r.query),['name=a']);
  check('no range',ranges.length,0);
  requests[0].resolve([]);await drain();
  done();`);
});

// A served fold stub: exact sparse members, no mounted bodies.
const stubFixture = `
function spread(first,count,step){return Array.from({length:count},(_,i)=>first+i*step);}
function eids(ids){return ids.map(n=>'e'+n);}
function stub(ids){
  const a=ids[0],z=ids.at(-1);
  return '<div class="timeline-row" data-row="e'+a+'" data-count="'+ids.length+'" data-from="c'+a+'" data-to="c'+z+'"><details class="system-run wb-lfold" data-stub="1" data-key="system:e'+a+'" data-history-anchor="e'+a+
    '" data-first="e'+a+'" data-last="e'+z+'" data-count="'+ids.length+'" data-log-count="0" data-from="c'+a+'" data-to="c'+z+'" data-preview="" data-items="" data-entries="'+eids(ids).join(' ')+'" data-routes="'+ids.map(()=>'0').join(' ')+
    '"><summary><span class="rl"></span><span class="lbl"></span></summary></details></div>';
}
`;

test('restore counts each saved stub once, however many of its members are missing', () => {
  runCase('stub-units', `(async function(){` + stubFixture + `
  const older=spread(301,60,3), newer=spread(601,60,3), plain=spread(1001,120,2), all=[...older,...newer,...plain,3000];
  const saved=ids=>['system:e'+ids[0],{first:ids[0],last:ids.at(-1),stub:true,open:false,show:false}];
  for(const [name,entries,folds,rows,extra,limit] of [
    ['two stubs and 120 rows',all,[saved(older),saved(newer)],row(3000),0,122],
    ['swap order does not matter',all,[saved(newer),saved(older)],row(3000),0,122],
    // The newer half of one stub survived. Its missing half is still one unit.
    ['a cut stub',all,[saved(older),saved(newer)],stub(newer.slice(30))+row(3000),0,122],
    ['a whole surviving stub',all,[saved(older),saved(newer)],stub(newer)+row(3000),0,121],
    ['an eager fold keeps member units',all,[saved(older),['system:e601',{...saved(newer)[1],stub:false}]],row(3000),0,181],
    // A pruned keyed patch still reports its members by row count.
    ['pruned members',all,[saved(older),saved(newer)],row(3000),5,127],
    ['stubs alone stay at the floor',[...older,...newer,3000],[saved(older),saved(newer)],row(3000),0,50],
    ['the ceiling still holds',[...older,...spread(4000,400,2),3000],[saved(older)],row(3000),0,200]
  ]){
    root=templates(parse(lsec('t',0,5000,4999,rows)));ranges=[];requests=[];
    window.wbHistory.init(root);
    window.wbHistory.restore(root,[{key:'t',shown:true,rows:eids([older[0],3000]),entries:eids(entries),entryCount:entries.length+extra,loaded:[],folds,pending:[],panels:[]}]);await drain();
    check(name,ranges.map(r=>r.query),['name=t&before=5000&limit='+limit+'&stubs=1']);
    ranges[0].resolve(null);await drain();
    check(name+' asks nothing else',[ranges.length,requests.length],[1,0]);
  }
  // Everything present, in a stub: no page at all.
  root=templates(parse(lsec('t',0,300,299,stub(older)+row(3000))));ranges=[];
  window.wbHistory.init(root);await drain();ranges.forEach(r=>r.resolve(null));await drain();ranges=[];
  window.wbHistory.restore(root,[{key:'t',shown:true,rows:eids([older[0],3000]),entries:eids([...older,3000]),entryCount:61,loaded:[],folds:[saved(older)],pending:[],panels:[]}]);await drain();
  check('present stub members need no page',ranges.map(r=>r.query),[]);
  done();`);
});

test('sparse stub pages keep the four-page ceiling and member counts, and never fetch closed members', () => {
  runCase('stub-dense', `(async function(){` + stubFixture + `
  window.setTimeout=setImmediate;window.clearTimeout=clearImmediate;
  // Each page scans 800 raw records and serves one bar of 40 members.
  const pageIds=i=>spread(7201-800*i,40,20);
  root=templates(parse(lsec('dense',0,8001,400)));
  const host=root.querySelector('.wb-history'), gap=host.querySelector('.history-gap'), rect=E.prototype.getBoundingClientRect;
  E.prototype.getBoundingClientRect=function(){return this.matches('.timeline-row')?{top:0,bottom:35,height:35}:rect.call(this);};
  async function serve(i){
    const before=8001-800*i;
    require('node:assert/strict').deepEqual([ranges.length,ranges[i].query],[i+1,'name=dense&before='+before+'&limit=50&stubs=1']);
    ranges[i].resolve({topic:'dense',rows_html:stub(pageIds(i)),first_seq:before-800,last_seq:before-1,remaining:before-801});await drain();
  }
  const counts=()=>host.querySelectorAll('.timeline-row').filter(r=>r.querySelector('details')).map(r=>r.getAttribute('data-count'));
  window.wbHistory.init(root);await drain();
  for(let i=0;i<4;i++)await serve(i);
  check('automatic ceiling',[ranges.length,host._wbHistoryFilling,gap.getAttribute('data-count'),gap.getAttribute('data-before'),counts()],[4,false,'240','4801',['160']]);
  window.wbHistory.init(root);await drain();
  check('no fifth automatic page',ranges.length,4);
  click(gap.querySelector('[data-load="up"]'));
  for(let i=4;i<8;i++)await serve(i);
  check('click ceiling, split at 200 members',[ranges.length,gap.getAttribute('data-count'),gap.hasAttribute('data-loading'),counts()],[8,'80',false,['120','200']]);
  const ids=host.querySelectorAll('details').flatMap(f=>f.getAttribute('data-entries').split(' '));
  check('exact members in order',ids,[7,6,5,4,3,2,1,0].flatMap(i=>eids(pageIds(i))));
  check('one span per page',host.querySelectorAll('details').map(f=>f.getAttribute('data-segments').split(' ').length),[3,5]);
  check('closed members stay unmounted',[entryIds(host),requests.length],[['e8001'],0]);
  done();`);
});
