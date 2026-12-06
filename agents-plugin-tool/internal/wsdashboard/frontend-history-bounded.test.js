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
const asset = readAssetSource('wswhiteboard', 'stream.js').replace('var kit = viewKit(window);', 'var kit = window.historyKit;');
const harness = head + prelude + mid.replace('window.historyKit = {', 'window.historyKit = {visible:function(){return false;},') + JSON.stringify(asset) + tail + `
var ranges=[];
window.wbHistoryRange=function(query){return new Promise(resolve=>ranges.push({query:query,resolve:resolve}));};
var keep=window.historyKit.keep;window.historyKit.keep=function(){var k=keep.apply(this,arguments);k.visible=function(){return false;};return k;};
function lgap(after,before,count){return '<div class="history-gap" data-lazy data-after="'+after+'" data-before="'+before+'" data-count="'+count+'" data-from="" data-to=""><span class="gap-label"></span><span class="gap-range"></span><button data-load="up"></button><button data-load="down" hidden></button><template data-history-gap></template></div>';}
function lsec(name,after,before,count,rows){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+lgap(after,before,count)+(rows||row(before))+'</div></div></section>';}
function fsec(name,n){return '<section class="topic" data-topic="'+name+'"><div class="wb-history" data-history="'+name+'"><div class="history-live">'+gap(false,row(n-3)+row(n-2)+row(n-1))+row(n)+'</div></div></section>';}
function lrows(from,to){var s='';for(var i=from;i<=to;i++)s+=row(i);return s;}
function topicOf(name){return root.querySelectorAll('section.topic').find(s=>s.getAttribute('data-topic')===name);}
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
  check('one clamped before page',ranges.map(r=>r.query),['name=d&before=7&limit=50']);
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
    check('limit for '+missing+(shown?' shown':''),ranges.map(r=>r.query),['name=t&before=1000&limit='+limit]);
    check('no whole topic for '+missing,requests.length,0);
    ranges[0].resolve(null);await drain();
    check('failed page leaves the gap lazy',!!topicOf('t').querySelector('.history-gap[data-lazy]'),true);
  }
  done();`);
});

test('visibility fill asks at most one before page per history and keeps the gap as an affordance', () => {
  runCase('fill', `(async function(){
  root=templates(parse(lsec('a',0,90,89)));
  window.wbHistory.init(root);await drain();
  check('one fill page',ranges.map(r=>r.query),['name=a&before=90&limit=50']);
  check('no whole-topic fill',requests.length,0);
  ranges[0].resolve({topic:'a',rows_html:lrows(40,89),first_seq:40,last_seq:89,remaining:39,incarnation:'',revision:1});await drain();
  check('page rows inserted',!!root.querySelector('[id="e40"]'),true);
  var g=topicOf('a').querySelector('.history-gap');
  check('gap still lazy',g.hasAttribute('data-lazy'),true);
  check('gap cursor advanced',g.getAttribute('data-before'),'40');
  // Another fill round of the same binding asks nothing more.
  window.wbHistory.init(root);topicOf('a').querySelector('.wb-history')._wbHistoryFilling=true;
  await drain();
  check('still one page',ranges.length,1);
  check('placeholder cleared',topicOf('a').querySelector('.wb-history').hasAttribute('data-loading'),false);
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

test('an earlier panel body opens through entry=, dropping a stale incarnation', () => {
  runCase('entry', `(async function(){
  var panel='<div class="timeline-row" data-row="e3"><article class="wb-entry panel" data-entry="e3" id="e3"><details class="entry-panel"><summary></summary><div class="entry-body" data-lazy></div></details></article></div>';
  document.documentElement.setAttribute('data-board-incarnation','inc1');
  root=templates(parse('<section class="topic" data-topic="p"><div class="wb-history" data-history="p"><div class="history-live">'+panel+row(4)+'</div></div></section>'));
  window.wbHistory.init(root);await drain();
  var d=root.querySelector('details.entry-panel'), body=d.querySelector('.entry-body');
  d.open=true;document.on.toggle.forEach(fn=>fn({target:d}));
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
