(function(){
const api=MockAPI,$=s=>document.querySelector(s);
let state=api.snapshot(),draft=structuredClone(state.newSessionDefaults),icon=0,pending=false,pop=true;
let effective={conv_history_access:false,ext_chat_access:[]};
const modes=[['whiteboard_only','화이트보드 전용'],['whiteboard_sidecar','사이드카 에이전트 사용'],['user_input_router','사용자 입력 라우터 사용']];
const perms=[['dashboard_control_access','대시보드 제어 (MCP)'],['conv_history_access','전체 대화 기록 접근'],['ext_chat_access','외부 메신저 접근'],['computer_use_access','컴퓨터 사용'],['hiring','세션 요청 허용']];
const icons=['<path d="M2 4h12M2 11h12M5 1v6M10 8v6"/>','<rect x="1" y="4" width="14" height="8" rx="4"/><circle cx="5" cy="8" r="2"/>','<path d="m1 5 7-4 7 4-7 4zM1 9l7 4 7-4M1 12l7 4 7-4"/>'];
function notice(t){$('#notice').textContent=t;}
function on(s,k){return Array.isArray(s[k])?s[k].length>0:!!s[k];}
function row(k,label,s,scope,sub=false){
const isNew=scope==='new',v=on(s,k),side=k==='whiteboard_sidecar';
let disabled=pending||(!isNew&&side&&state.busy)||side&&!s.whiteboard_only||k==='hiring'&&!state.root;
const restart=!isNew&&['conv_history_access','ext_chat_access'].includes(k)&&JSON.stringify(s[k])!==JSON.stringify(effective[k]);
let hint=side&&!isNew&&state.busy?'세션이 유휴 상태일 때만 전환 가능':k==='user_input_router'?'확장 슬롯 · 세션별 적용':k==='hiring'?'루트 리드 전용':k==='whiteboard_only'&&v&&!isNew?'1.5초 길게 눌러 해제':'';
return '<div class="row '+(sub?'sub':'')+'"><div class="left"><span class="label">'+label+'</span>'+(hint?'<small>'+hint+'</small>':'')+'</div>'+(restart?'<span class="badge">재시작 필요</span>':'')+'<button type="button" class="switch" role="switch" aria-label="'+label+'" aria-checked="'+v+'" data-key="'+k+'" data-scope="'+scope+'" '+(disabled?'disabled':'')+'></button><span class="holdbar"></span></div>';
}
function controls(s,scope){
let out='<section class="control-section"><div class="sectionhead"><strong>모드 · 워크플로</strong>'+(scope==='new'?'<small>직전 선택 자동 기억</small>':'')+'</div>';
for(const [k,l]of modes){if(k==='whiteboard_sidecar'&&!s.whiteboard_only)continue;out+=row(k,l,s,scope,k==='whiteboard_sidecar');}
out+='</section><section class="control-section"><div class="sectionhead"><strong>고영향 권한</strong>'+(scope==='new'?'<small>매 새 세션 기본 꺼짐 · 안전 기준</small>':'')+'</div>';
for(const [k,l]of perms){out+=row(k,l,s,scope);if(k==='ext_chat_access'&&on(s,k))for(const m of ['Telegram','Slack','Discord'])out+=row('messenger:'+m,m,{['messenger:'+m]:s.ext_chat_access.includes(m)},scope,true);}
return out+'</section>';
}
function render(){
document.querySelectorAll('[data-controls]').forEach(el=>el.innerHTML=controls(el.dataset.controls==='new'?draft:state.session,el.dataset.controls));
const count=perms.filter(([k])=>on(state.session,k)).length;
$('#mode').innerHTML='<svg viewBox="0 0 16 17" aria-hidden="true">'+icons[icon]+'</svg>'+(state.session.whiteboard_only?'<i class="dot"></i>':'')+'세션 모드'+(state.session.whiteboard_only&&state.session.whiteboard_sidecar?'<small>＋</small>':'')+(count?'<span class="badge">권한 '+count+'</span>':'');
$('#mode').classList.toggle('active',state.session.whiteboard_only);
$('#mode').setAttribute('aria-expanded',pop);
$('#popover').hidden=!pop;
$('#revision').textContent='공유 상태 · rev '+state.rev+(pending?' · 저장 중…':'');
$('#busy').value=state.busy?'1':'0';$('#root').checked=state.root;
$('#requests').textContent=state.log.map(r=>r.method+' '+r.path+' → '+r.status+' · rev '+r.rev+'\n'+JSON.stringify(r.body)).join('\n\n')||'요청 없음';
}
async function change(scope,k){
if(pending)return;
let s=scope==='new'?draft:state.session,patch={};
if(k.startsWith('messenger:')){const m=k.slice(10);patch.ext_chat_access=s.ext_chat_access.includes(m)?s.ext_chat_access.filter(x=>x!==m):[...s.ext_chat_access,m];}
else patch[k]=k==='ext_chat_access'?(on(s,k)?[]:['Telegram']):!s[k];
if(scope==='new'){Object.assign(draft,patch);render();return;}
let path='/agents/lead/settings',body=patch;
if(k==='whiteboard_only')path='/s/preview/whiteboard-only';
if(k==='dashboard_control_access')path='/agents/lead/settings/dashboard-control';
if(k==='hiring'){path='/s/preview/hiring';body={enabled:patch.hiring};}
pending=true;render();
const answer=await api.request('POST',path,body);pending=false;
if(answer.rev>=state.rev)state=api.snapshot();
notice(answer.ok?'변경 사항이 입력창과 세션 메뉴에 함께 반영되었습니다.':answer.error.message);render();
}
let hold=null;
function start(b){
if(hold||b.disabled||b.dataset.key!=='whiteboard_only'||b.dataset.scope==='new'||!state.session.whiteboard_only)return;
hold={b,start:performance.now(),frame:0};b.closest('.row').classList.add('holding');
function tick(now){if(!hold)return;if(now-hold.start>=1500){const h=hold;hold=null;h.b.dataset.confirmed='1';change(h.b.dataset.scope,h.b.dataset.key);}else hold.frame=requestAnimationFrame(tick);}
hold.frame=requestAnimationFrame(tick);
}
function cancel(){if(!hold)return;cancelAnimationFrame(hold.frame);hold.b.closest('.row').classList.remove('holding');hold=null;notice('1.5초 길게 눌러 해제');}
document.addEventListener('pointerdown',e=>{const b=e.target.closest('.switch');if(b){b.setPointerCapture(e.pointerId);start(b);}});
document.addEventListener('pointerup',cancel);document.addEventListener('pointercancel',cancel);
document.addEventListener('keydown',e=>{const b=e.target.closest('.switch');if(b&&[' ','Enter'].includes(e.key)){e.preventDefault();if(!e.repeat)start(b);}});
document.addEventListener('keyup',e=>{const b=e.target.closest('.switch');if(b&&[' ','Enter'].includes(e.key)){e.preventDefault();if(hold){cancel();return;}b.click();}});
window.addEventListener('blur',cancel);
document.addEventListener('click',e=>{
const b=e.target.closest('.switch');if(!b)return;
if(b.dataset.confirmed){delete b.dataset.confirmed;return;}
if(b.dataset.key==='whiteboard_only'&&b.dataset.scope!=='new'&&state.session.whiteboard_only){notice('1.5초 길게 눌러 해제');return;}
change(b.dataset.scope,b.dataset.key);
});
api.subscribe(s=>{if(s.rev>=state.rev){state=s;render();}});
$('#mode').onclick=()=>{pop=!pop;render();};$('#closepop').onclick=()=>{pop=false;render();};
document.addEventListener('keydown',e=>{if(e.key==='Escape'){pop=false;render();$('#mode').focus();}});
$('#icon').onchange=e=>{icon=+e.target.value;render();};
$('#busy').onchange=e=>api.setBusy(e.target.value==='1');$('#root').onchange=e=>api.setRoot(e.target.checked);
$('#fault').onclick=()=>{api.failNext();notice('다음 저장 요청에 연결 오류를 시뮬레이션합니다.');};
$('#conflict').onclick=async()=>{api.setBusy(true);const r=await api.request('POST','/agents/lead/settings',{whiteboard_sidecar:!state.session.whiteboard_sidecar});notice('HTTP '+r.status+' · '+r.error.message);};
$('#reset').onclick=()=>{effective={conv_history_access:false,ext_chat_access:[]};api.reset();draft=structuredClone(api.snapshot().newSessionDefaults);$('#created').textContent='초기 상태로 돌아왔습니다.';render();notice('모든 상태를 초기화했습니다.');};
$('#tabs').onclick=e=>{if(!e.target.dataset.view)return;$('main').dataset.view=e.target.dataset.view;document.querySelectorAll('#tabs button').forEach(b=>b.classList.toggle('selected',b===e.target));};
$('#railrow').oncontextmenu=e=>{e.preventDefault();$('#railmenu').hidden=false;};$('#railrow').onclick=()=>$('#railmenu').hidden=!$('#railmenu').hidden;
document.querySelectorAll('[data-action]').forEach(b=>b.onclick=()=>{if(b.dataset.action==='rename'){const name=prompt('세션 이름','세션 컨트롤 통합');if(name)$('#railrow').firstChild.textContent='● '+name;}else notice(b.textContent+' · 프리뷰 동작');});
document.querySelectorAll('[data-life]').forEach(b=>b.onclick=()=>{if(b.dataset.life==='restart'){effective={conv_history_access:state.session.conv_history_access,ext_chat_access:[...state.session.ext_chat_access]};api.setBusy(false);render();notice('재시작 완료 · 대기 중인 권한 변경을 적용했습니다.');}else if(b.dataset.life==='stop'){api.setBusy(false);notice('세션을 중지했습니다.');}else{$('#railmenu').hidden=true;notice('세션 '+b.textContent+' · 프리뷰 동작');}});
$('#create').onclick=async()=>{
const b=$('#create');b.disabled=true;b.textContent='생성 중…';
const result=await api.request('POST','/agents/leads',{root:$('#path').value,harness:$('#harness').value,model:'Gemini 4',effort:'xhigh',plugin_isolation:$('#isolation').checked?'isolated':'default',...draft});
if(result.ok){draft=structuredClone(api.snapshot().newSessionDefaults);$('#created').textContent='생성 완료 → 다시 열림 · 모드 3개 기억 / 고영향 권한 5개 모두 꺼짐';notice('새 세션 생성 완료 · 라이브 세션 설정은 유지됩니다.');}else notice(result.error.message);
b.disabled=false;b.textContent='새 세션 생성 → 다시 열기 시뮬레이션';render();
};
render();
})();
