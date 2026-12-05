(function(){
'use strict';
var $=function(s,r){return (r||document).querySelector(s)};
var $$=function(s,r){return Array.prototype.slice.call((r||document).querySelectorAll(s))};
var NS='http://www.w3.org/2000/svg';
var fmt=function(n){return n.toLocaleString('en-US')};

/* ---------- data (spike numbers; harness rows illustrative) ---------- */
var H=[
 {n:'Claude',c:'var(--wb-primary)',s:1204,tps:58.2,err:2.1,p50:31,p95:212,i:9.8,c2:5210,o:1.9,cost:812,sp:[50,54,57,55,60,62,58,61,59,63,57,60,64,58]},
 {n:'Codex', c:'var(--wb-ok)',     s:1688,tps:71.4,err:3.9,p50:19,p95:148,i:14.2,c2:2640,o:1.2,cost:604,sp:[70,66,72,75,69,71,74,70,68,73,72,76,70,71]},
 {n:'AGY',   c:'var(--wb-hot)',    s:392, tps:96.7,err:5.6,p50:12,p95:96, i:6.1,c2:880, o:0.7,cost:207,sp:[90,95,99,92,97,101,94,98,96,100,93,97,99,96]},
 {n:'Werk',  c:'var(--wb-think)',  s:174, tps:44.0,err:1.4,p50:24,p95:154,i:5.9,c2:318, o:0.5,cost:219,sp:[40,43,45,42,46,44,41,47,45,43,44,46,42,44]}
];
var HOURS_W=[584,367,222,162,118,213,227,230,117,110,205,150,96,93,92,84,79,94,128,194,224,573,833,790];
var HOURS_L=[52,18,3,0,0,17,32,0,7,8,12,21,19,22,8,11,13,24,29,32,59,76,98,60];
var DAYS=[49,9,9,15,52,108,54,94,21,2,16,79,68,45];
var TOOLS=[['ws/agenda_set',2683,.8],['ws/whiteboard_update',1962,1.9],['ws/mailbox_send',1892,.6],['Bash',1385,4.2],['read_file',912,2.7],['ws/agent_spawn',610,3.4],['ws/exec_shell',37471,3.6],['read_file (워커)',50242,1.4],['ws/exec_run',34962,4.8]];
var FUNNEL=[['idea',65,'var(--wb-muted-fg)'],['todo',63,'var(--wb-primary)'],['ready',17,'var(--wb-warn)'],['.done',1203,'var(--wb-ok)'],['.dropped',348,'var(--wb-fail)']];
var VERD=[['PASS',1433,'var(--wb-ok)'],['NEEDS_FIX',13,'var(--wb-warn)'],['BLOCK',23,'var(--wb-hot)']];
var FRIC=[['도구 실패 군집',41,'var(--wb-fail)'],['백그라운드 exec 실패',28,'var(--wb-warn)'],['리뷰 재작업',14,'var(--wb-hot)'],['컴팩션 타이밍',10,'var(--wb-compact)'],['크로스OS 레이아웃 회귀',7,'var(--wb-primary)']];

function el(t,a,p){var e=document.createElementNS(NS,t);for(var k in a)e.setAttribute(k,a[k]);if(p)p.appendChild(e);return e}
function txt(p,x,y,s,anchor,extra){var t=el('text',Object.assign({x:x,y:y,'text-anchor':anchor||'start'},extra||{}),p);t.textContent=s;return t}

/* ---------- sparkline ---------- */
function spark(svg,vals,color,w,h){
  w=w||120;h=h||24;var mx=Math.max.apply(0,vals),mn=Math.min.apply(0,vals),r=(mx-mn)||1;
  var pts=vals.map(function(v,i){return [i*(w/(vals.length-1)),h-3-((v-mn)/r)*(h-6)]});
  var d=pts.map(function(p,i){return (i?'L':'M')+p[0].toFixed(1)+' '+p[1].toFixed(1)}).join('');
  el('path',{d:d+'L'+w+' '+h+'L0 '+h+'Z',fill:color,opacity:.12},svg);
  el('path',{d:d,fill:'none',stroke:color,'stroke-width':1.6,'stroke-linejoin':'round','vector-effect':'non-scaling-stroke'},svg);
}
$$('[data-spark]').forEach(function(s){
  var c={primary:'var(--wb-primary)',reply:'var(--wb-reply)'}[s.dataset.c]||'var(--wb-primary)';
  spark(s,s.dataset.spark.split(',').map(Number),c,120,24);
});

/* ---------- harness table ---------- */
function harnessTable(t){
  var rows=H.map(function(h){
    var tot=h.i+h.c2/ 1000*0+h.o; var ci=h.c2/1000; var sum=h.i+ci+h.o;
    var sv=document.createElementNS(NS,'svg');sv.setAttribute('width',70);sv.setAttribute('height',22);sv.setAttribute('viewBox','0 0 70 22');spark(sv,h.sp,h.c,70,22);
    return {h:h,sv:sv,bar:[h.i/sum,ci/sum,h.o/sum]};
  });
  var head='<thead><tr><th>하네스</th><th>세션</th><th>TPS</th><th>오류율</th><th>p50</th><th>p95</th><th>토큰 구성</th><th>입력/캐시/출력 (M)</th><th>비용 <span class="chip warn">추정치</span></th><th>추이</th></tr></thead>';
  var body=document.createElement('tbody');
  rows.forEach(function(r){
    var h=r.h,tr=document.createElement('tr');
    var ec=h.err>4?'fail':h.err>3?'warn':'';
    tr.innerHTML='<td><span class="nm"><i class="sw" style="background:'+h.c+'"></i>'+h.n+'</span></td>'+
      '<td class="num">'+fmt(h.s)+'</td><td class="num">'+h.tps.toFixed(1)+'</td><td class="num '+ec+'">'+h.err.toFixed(1)+'%</td>'+
      '<td class="num">'+h.p50+'s</td><td class="num">'+h.p95+'s</td>'+
      '<td><div class="mbar"><i style="width:'+(r.bar[0]*100)+'%;background:var(--wb-primary)"></i><i style="width:'+(r.bar[1]*100)+'%;background:var(--wb-ok)"></i><i style="width:'+(r.bar[2]*100)+'%;background:var(--wb-hot)"></i></div></td>'+
      '<td class="num">'+h.i.toFixed(1)+' / '+(h.c2).toFixed(0)+' / '+h.o.toFixed(1)+'</td><td class="num">$'+fmt(h.cost)+'</td><td class="sp"></td>';
    $('.sp',tr).appendChild(r.sv);body.appendChild(tr);
  });
  t.innerHTML=head;t.appendChild(body);
}
harnessTable($('#harness'));harnessTable($('#harness2'));

/* ---------- charts ---------- */
function hbars(svg,items,max,colorKey,unit){
  var rowH=26;svg.setAttribute('viewBox','0 0 300 '+(items.length*rowH+4));
  items.forEach(function(it,i){
    var y=i*rowH+2;
    txt(svg,0,y+14,it.n,'start',{style:'fill:var(--wb-fg);font-size:11px;font-weight:600'});
    el('rect',{x:62,y:y+5,width:170,height:9,rx:4.5,fill:'var(--wb-muted)'},svg);
    el('rect',{x:62,y:y+5,width:Math.max(3,170*it.v/max),height:9,rx:4.5,fill:it.c},svg);
    txt(svg,298,y+14,it.l,'end',{style:'fill:var(--wb-fg);font-size:11px;font-weight:700'});
  });
}
var charts={
 costbars:function(s){hbars(s,H.map(function(h){return{n:h.n,v:h.cost,c:h.c,l:'$'+h.cost}}),812)},
 errbars:function(s){hbars(s,H.map(function(h){return{n:h.n,v:h.err,c:h.err>4?'var(--wb-fail)':h.err>3?'var(--wb-warn)':h.c,l:h.err.toFixed(1)+'%'}}),6)},
 latbars:function(s){
  var rowH=26;s.setAttribute('viewBox','0 0 300 '+(H.length*rowH+4));
  H.forEach(function(h,i){var y=i*rowH+2;
    txt(s,0,y+14,h.n,'start',{style:'fill:var(--wb-fg);font-size:11px;font-weight:600'});
    el('rect',{x:62,y:y+5,width:170,height:9,rx:4.5,fill:'var(--wb-muted)'},s);
    el('rect',{x:62,y:y+5,width:170*h.p95/230,height:9,rx:4.5,fill:h.c,opacity:.35},s);
    el('rect',{x:62,y:y+5,width:170*h.p50/230,height:9,rx:4.5,fill:h.c},s);
    txt(s,298,y+14,h.p50+' / '+h.p95,'end',{style:'fill:var(--wb-fg);font-size:11px;font-weight:700'});});
 },
 hours:function(s){
  var W=640,Hh=170,pl=8,pr=8,pt=10,pb=22,bw=(W-pl-pr)/24,mx=833+52;
  [0,.5,1].forEach(function(f){var y=pt+(Hh-pt-pb)*(1-f);el('line',{x1:pl,x2:W-pr,y1:y,y2:y,stroke:'var(--wb-line)','stroke-width':.6,opacity:.6},s)});
  for(var i=0;i<24;i++){
    var x=pl+i*bw+3,w=bw-6,ch=Hh-pt-pb;
    var hw=ch*HOURS_W[i]/mx,hl=ch*HOURS_L[i]/mx;
    var peak=(i>=21&&i<=23);
    el('rect',{x:x,y:pt+ch-hw,width:w,height:Math.max(hw,0),rx:3,fill:'var(--wb-primary)',opacity:peak?1:.55},s);
    el('rect',{x:x,y:pt+ch-hw-hl-1,width:w,height:Math.max(hl,0),rx:3,fill:'var(--wb-think)'},s);
    if(i%3===0)txt(s,x+w/2,Hh-6,(i<10?'0':'')+i,'middle');
  }
  txt(s,pl+22*bw+bw/2,pt+2,'833','middle',{style:'fill:var(--wb-fg);font-weight:700'});
 },
 fan:function(s){var v=[3,4,2,6,5,8,4,7,3,2,6,11,9,5],w=300/v.length;v.forEach(function(n,i){var h=62*n/11;el('rect',{x:i*w+2,y:70-h,width:w-4,height:h,rx:3,fill:'var(--wb-primary)',opacity:n===11?1:.55},s)});txt(s,0,80,'11/15','start');txt(s,300,80,'12/05','end')},
 peak:function(s){var mx=833,pts=HOURS_W.map(function(v,i){return [6+i*(288/23),66-58*v/mx]});var d=pts.map(function(p,i){return (i?'L':'M')+p[0].toFixed(1)+' '+p[1].toFixed(1)}).join('');el('rect',{x:6+21*(288/23)-5,y:4,width:2*(288/23)+10,height:62,rx:6,fill:'var(--wb-primary)',opacity:.14},s);el('path',{d:d+'L294 70L6 70Z',fill:'var(--wb-primary)',opacity:.14},s);el('path',{d:d,fill:'none',stroke:'var(--wb-primary)','stroke-width':1.8,'stroke-linejoin':'round'},s);[0,6,12,18,23].forEach(function(h){txt(s,6+h*(288/23),79,(h<10?'0':'')+h,'middle')})},
 days:function(s){var mx=108,w=300/DAYS.length;DAYS.forEach(function(v,i){var h=44*v/mx;el('rect',{x:i*w+2,y:48-h,width:w-4,height:Math.max(h,1.5),rx:2.5,fill:'var(--wb-think)',opacity:.85},s)});txt(s,0,53,'11/15','start');txt(s,300,53,'12/03','end')},
 reflog:function(s){var v=[194,33,49,106,62],l=['11/29','11/30','12/01','12/02','12/03'],mx=194,w=300/5;v.forEach(function(n,i){var h=46*n/mx;el('rect',{x:i*w+10,y:50-h,width:w-20,height:h,rx:4,fill:'var(--wb-ok)',opacity:.8},s);txt(s,i*w+w/2,63,l[i],'middle');txt(s,i*w+w/2,46-h,String(n),'middle',{style:'fill:var(--wb-fg);font-weight:700'})})},
 compact:function(s){var v=[210,180,240,310,260,190,247];var w=300/v.length,mx=310;v.forEach(function(n,i){var h=36*n/mx;el('rect',{x:i*w+8,y:42-h,width:w-16,height:h,rx:4,fill:'var(--wb-compact)',opacity:.8},s);if(i===3)txt(s,i*w+w/2,42-h-3,'310','middle',{style:'fill:var(--wb-fg);font-weight:700'})});txt(s,0,50,'11/29','start');txt(s,300,50,'12/05','end')}
};
$$('[data-chart]').forEach(function(s){charts[s.dataset.chart](s)});

/* tools */
(function(){var box=$('#tools');var mx=Math.max.apply(0,TOOLS.map(function(t){return t[1]}));
 TOOLS.forEach(function(t){var d=document.createElement('div');d.className='hb';
  var wFull=Math.max(2,100*t[1]/mx);var f=wFull*t[2]/8;
  d.innerHTML='<span class="n" title="'+t[0]+'">'+t[0]+'</span><div class="tr"><i style="width:'+wFull+'%"></i><u style="width:'+f+'%"></u></div><span class="c num">'+fmt(t[1])+'<em class="'+(t[2]>4?'fail':t[2]>3?'warn':'')+'">'+t[2]+'%</em></span>';
  box.appendChild(d)})})();

/* funnel / verdicts */
function funnel(box){var mx=Math.log(1203+1);FUNNEL.forEach(function(f){var d=document.createElement('div');d.className='row';
  d.innerHTML='<span class="muted">'+f[0]+'</span><div class="tr"><i style="width:'+(100*Math.log(f[1]+1)/mx)+'%;background:'+f[2]+'"></i></div><b class="num">'+fmt(f[1])+'</b>';box.appendChild(d)});
  var n=document.createElement('div');n.className='note';n.textContent='막대 길이는 로그 스케일';box.appendChild(n)}
funnel($('#funnel'));
function verd(box){VERD.forEach(function(v){var d=document.createElement('div');d.className='hb';d.style.gridTemplateColumns='90px 1fr 56px';
  d.innerHTML='<span class="n">'+v[0]+'</span><div class="tr"><i style="width:'+Math.max(1.5,100*v[1]/1433)+'%;background:'+v[2]+'"></i></div><span class="c num">'+fmt(v[1])+'</span>';box.appendChild(d)})}
verd($('#verd'));
(function(){var box=$('#fricbars');FRIC.forEach(function(f){var d=document.createElement('div');d.className='hb';d.style.gridTemplateColumns='170px 1fr 48px';d.innerHTML='<span class="n" style="font-family:var(--wb-sans);font-size:12px">'+f[0]+'</span><div class="tr"><i style="width:'+(f[1]/41*100)+'%;background:'+f[2]+'"></i></div><span class="c num">'+f[1]+'%</span>';box.appendChild(d)})})();

/* ---------- interactions ---------- */
var variant='full';
function setVariant(v){variant=v;var d=$('#doc');d.dataset.variant=v;$$('#variant button').forEach(function(b){b.classList.toggle('on',b.dataset.var===v)});$('#varNote').textContent=v==='share'?'8섹션 중 7섹션 · 개인 원문 · Fun Ending 숨김':'전체 8섹션 · 개인 마찰 원문 · Fun Ending 포함';$('#presetChip').textContent=v==='share'?'제출·공유용':'개인 분석 풀버전';$('#presetChip').className='chip '+(v==='share'?'ok':'p');recount()}
$$('#variant button').forEach(function(b){b.addEventListener('click',function(){setVariant(b.dataset.var)})});
function go(id){
  $$('.view').forEach(function(v){v.classList.toggle('on',v.id===id)});
  $$('.tab').forEach(function(t){t.classList.toggle('on',t.dataset.view===id)});
  $('.stage').scrollTop=0;
}
$$('.tab').forEach(function(t){t.addEventListener('click',function(){go(t.dataset.view)})});
$$('[data-goto]').forEach(function(b){b.addEventListener('click',function(){go(b.dataset.goto)})});
$$('[data-open]').forEach(function(b){b.addEventListener('click',function(){setVariant(b.dataset.open);go('v3')})});
$$('[data-copy]').forEach(function(b){b.addEventListener('click',function(){var t=b.closest('.rxc').querySelector('pre').textContent;function ok(){b.textContent='복사됨 ✓';setTimeout(function(){b.textContent='복사'},1400)}
  function fb(){var a=document.createElement('textarea');a.value=t;a.style.cssText='position:fixed;opacity:0';document.body.appendChild(a);a.select();try{document.execCommand('copy')}catch(e){}a.remove();ok()}
  if(navigator.clipboard&&navigator.clipboard.writeText){navigator.clipboard.writeText(t).then(ok,fb)}else fb()})});

$$('#theme button').forEach(function(b){b.addEventListener('click',function(){
  document.documentElement.setAttribute('data-theme',b.dataset.t);
  $$('#theme button').forEach(function(x){x.classList.toggle('on',x===b)});
})});

$$('[data-seg]').forEach(function(g){$$('button',g).forEach(function(b){b.addEventListener('click',function(){
  $$('button',g).forEach(function(x){x.classList.toggle('on',x===b)});
  if(g.id==='preset')applyPreset(b.textContent);
})})});

/* section review toggles */
function recount(){
  var c={keep:0,hold:0,cut:0},c3={keep:0,hold:0,cut:0};
  $$('#v1 [data-sec]').forEach(function(s){c[$('.eval button.on',s).dataset.v]++});
  $$('#v3 [data-sec]').forEach(function(s){if(variant==='share'&&s.classList.contains('full-only'))return;c3[$('.eval button.on',s).dataset.v]++});
  $('#c3-keep').textContent='유지 '+c3.keep;$('#c3-hold').textContent='보류 '+c3.hold;$('#c3-cut').textContent='컷 '+c3.cut;
  $('#c-keep').textContent='유지 '+c.keep;$('#c-hold').textContent='보류 '+c.hold;$('#c-cut').textContent='컷 '+c.cut;
}
$$('[data-sec]').forEach(function(s){$$('.eval button',s).forEach(function(b){b.addEventListener('click',function(){
  $$('.eval button',s).forEach(function(x){x.classList.toggle('on',x===b)});
  s.classList.toggle('hold',b.dataset.v==='hold');s.classList.toggle('cut',b.dataset.v==='cut');recount();
})})});

/* drawer */
var wrap=$('#galwrap');
function openDrawer(){go('v2');wrap.classList.add('open')}
$('#ctaNew').addEventListener('click',openDrawer);
$('#ctaNew2').addEventListener('click',function(){wrap.classList.toggle('open')});
$('#ctaNew3').addEventListener('click',openDrawer);
$('#drawerX').addEventListener('click',function(){wrap.classList.remove('open')});
$('#genCancel').addEventListener('click',function(){wrap.classList.remove('open')});
$('#genGo').addEventListener('click',function(){var b=$('#genGo');b.textContent='생성 중…';setTimeout(function(){b.textContent='생성';wrap.classList.remove('open');setVariant($('#preset .on').textContent.indexOf('제출')>=0?'share':'full');go('v3')},700)});
var llm=$('#llmT');
function toggleLlm(){var on=llm.classList.toggle('on');llm.setAttribute('aria-checked',on);$('#llmS').textContent=on?'토큰 소모 · 예상 약 38K tok / 1–2분':'0-토큰 · 즉시 생성 (정적 통계만)'}
llm.addEventListener('click',toggleLlm);llm.addEventListener('keydown',function(e){if(e.key===' '||e.key==='Enter'){e.preventDefault();toggleLlm()}});
function applyPreset(name){
  var share=name.indexOf('제출')>=0;
  $('#presetNote').textContent=share?'요약 중심 · 세션 ID/경로 마스킹 · 마찰 상세 제외':'모든 섹션 · 마찰/실패 상세 포함 · 내부 세션 ID 노출';
  $$('[data-s]').forEach(function(c){c.checked=share?c.dataset.s!=='D':true});
  if(share!==!llm.classList.contains('on')) {}
  if(share&&llm.classList.contains('on'))toggleLlm();
  if(!share&&!llm.classList.contains('on'))toggleLlm();
}
/* hold-to-confirm delete (1.5s) */
$$('[data-hold]').forEach(function(b){var t=null,lab=b.textContent;
  function stop(){clearTimeout(t);b.style.background='';b.textContent=lab}
  b.addEventListener('pointerdown',function(){b.textContent='길게 눌러 삭제…';b.style.background='color-mix(in srgb,var(--wb-fail) 28%,var(--wb-muted))';
    t=setTimeout(function(){var c=b.closest('.card');c.style.opacity=.25;c.style.pointerEvents='none'},1500)});
  ['pointerup','pointerleave','blur'].forEach(function(ev){b.addEventListener(ev,stop)});
});
})();
