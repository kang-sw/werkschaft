(() => {
'use strict';
const $=s=>document.querySelector(s), $$=s=>[...document.querySelectorAll(s)], clone=o=>JSON.parse(JSON.stringify(o));
const base={hips:[320,290,0],spine:[320,250,0],chest:[320,215,0],upperChest:[320,195,0],neck:[320,172,0],head:[320,135,0],leftEye:[309,130,17],rightEye:[331,130,17],jaw:[320,150,16],
leftShoulder:[291,198,0],leftUpperArm:[272,207,0],leftLowerArm:[253,270,0],leftHand:[271,304,28],rightShoulder:[349,198,0],rightUpperArm:[369,207,0],rightLowerArm:[404,246,12],rightHand:[377,202,65],
leftUpperLeg:[300,300,0],leftLowerLeg:[295,380,0],leftFoot:[290,453,12],leftToes:[289,460,30],rightUpperLeg:[340,300,0],rightLowerLeg:[351,380,0],rightFoot:[358,453,12],rightToes:[359,460,30]};
for(const side of ['left','right']) for(const [f,idx] of ['Thumb','Index','Middle','Ring','Little'].map((f,i)=>[f,i])) for(const [j,k] of ['Proximal','Intermediate','Distal'].map((v,i)=>[v,i])) {const h=base[side+'Hand'];base[side+f+j]=[h[0]+(idx-2)*4,h[1]+8+k*6,h[2]+k*4];}
const bones=Object.keys(base);
let state={clip:null,t:.85,selected:'rightHand',pose:{rightHand:{r:[-18,12,28],p:[0,0,0]}},mode:'rotate',axis:'Local',camera:1,grid:true,auto:false,dirty:false,snapshot:false,excluded:[],playing:false},history=[],future=[],copied=null,drag=null;
const chains=[['hips','spine','chest','upperChest','neck','head'],...['left','right'].flatMap(s=>[[s+'Shoulder',s+'UpperArm',s+'LowerArm',s+'Hand'],['upperChest',s+'Shoulder'],['hips',s+'UpperLeg',s+'LowerLeg',s+'Foot',s+'Toes']])];
const value=n=>state.pose[n]||{r:[0,0,0],p:[0,0,0]};
function remember(){history.push(clone(state));if(history.length>80)history.shift();future=[];}
function toast(t){$('#toast').textContent=t;$('#toast').classList.add('show');clearTimeout(toast.timer);toast.timer=setTimeout(()=>$('#toast').classList.remove('show'),2200);}
function point(n){
 let name=n==='prop:phone'?'rightHand':n.replace('ik:',''),b=base[name]||base.rightHand,v=value(n),out=[b[0]+v.p[0]*70,b[1]-v.p[1]*70,b[2]+v.p[2]*70];
 const affected=chains.find(c=>c.includes(name));
 if(affected){for(const ancestor of affected.slice(0,affected.indexOf(name))){const a=value(ancestor).r,z=a[2]*Math.PI/180,o=base[ancestor],dx=out[0]-o[0],dy=out[1]-o[1];out[0]=o[0]+dx*Math.cos(z)-dy*Math.sin(z);out[1]=o[1]+dx*Math.sin(z)+dy*Math.cos(z);out[2]+=a[1]*.5;}}
 if(n==='rightHand'&&state.pose['ik:rightHand']){const ik=value('ik:rightHand');out[0]+=ik.p[0]*70+ik.r[2]*.3;out[1]-=ik.p[1]*70;out[2]+=ik.p[2]*70;}out[0]+=v.r[2]*.2;out[0]+=v.r[1]*.15;out[1]-=v.r[0]*.12;out[2]+=v.r[0]*.3;
 if(n==='prop:phone'){out[0]+=7;out[1]-=18;out[2]+=12;}return out;
}
const proj=(p,view)=> view==='side'?[320+p[2]*1.3,p[1]]:view==='top'?[p[0],265-p[2]*1.3]:view==='front'?[p[0],p[1]]:[p[0]+p[2]*.25,p[1]-p[2]*.12];
function scene(view='perspective',interactive=true){
 const P=n=>proj(point(n),view),line=(a,b,w,col)=>{const p=P(a),q=P(b);return '<path d="M'+p+' L'+q+'" stroke="'+col+'" stroke-width="'+w+'" stroke-linecap="round"/>';};
 let svg='<defs><linearGradient id="suit'+view+'" x2="1" y2="1"><stop stop-color="#7b839d"/><stop offset="1" stop-color="#343b52"/></linearGradient></defs>';
 if(state.grid){svg+='<g stroke="var(--rs-fg3)" opacity=".14">';for(let i=-8;i<=8;i++)svg+='<path d="M'+(320+i*45)+' 480L'+(320+i*10)+' 325M0 '+(340+(i+8)*11)+'H640" fill="none"/>';svg+='</g>';}
 svg+='<ellipse cx="326" cy="463" rx="83" ry="14" fill="#000" opacity=".15"/>';
 const torso=P('chest'),hips=P('hips'),head=P('head');
 svg+='<path d="M'+(torso[0]-39)+','+(torso[1]-20)+' Q'+torso[0]+','+(torso[1]-32)+' '+(torso[0]+39)+','+(torso[1]-20)+' L'+(hips[0]+25)+','+(hips[1]+4)+' Q'+hips[0]+','+(hips[1]+20)+' '+(hips[0]-25)+','+(hips[1]+4)+'Z" fill="url(#suit'+view+')"/>';
 for(const side of ['left','right']){svg+=line(side+'UpperLeg',side+'LowerLeg',29,'#3b4258')+line(side+'LowerLeg',side+'Foot',23,'#4b526a')+line(side+'Foot',side+'Toes',24,'#a5a8b6');svg+=line(side+'UpperArm',side+'LowerArm',24,'#6b728c')+line(side+'LowerArm',side+'Hand',18,'#e1b4a4');const h=P(side+'Hand');svg+='<ellipse cx="'+h[0]+'" cy="'+h[1]+'" rx="9" ry="12" fill="#e1b4a4"/>';}
 svg+='<path d="M'+(head[0]-15)+','+(head[1]+35)+'h30v18h-30Z" fill="#c69c90"/><ellipse cx="'+head[0]+'" cy="'+head[1]+'" rx="'+(view==='side'?25:31)+'" ry="39" fill="#e1b4a4"/><path d="M'+(head[0]-33)+','+(head[1]+5)+' Q'+(head[0]-43)+','+(head[1]-51)+' '+head[0]+','+(head[1]-45)+' Q'+(head[0]+42)+','+(head[1]-44)+' '+(head[0]+34)+','+(head[1]+17)+' L'+(head[0]+20)+','+(head[1]-18)+' Q'+head[0]+','+(head[1]+1)+' '+(head[0]-23)+','+(head[1]-12)+'Z" fill="#293044"/>';
 if(view!=='top')svg+='<path d="M'+(head[0]-13)+','+(head[1]+4)+'h4m18 0h4" stroke="#464355" stroke-width="4" stroke-linecap="round"/>';
 const phone=P('prop:phone'),rot=value('prop:phone').r[2];
 svg+='<g data-joint="prop:phone" class="joint" transform="translate('+phone+') rotate('+(-14+rot)+')"><rect x="-12" y="-25" width="27" height="48" rx="5" fill="#202838"/><rect x="-9" y="-20" width="21" height="35" rx="2" fill="#7aa2ff"/><path d="M-5 -12h12m-12 6h8" stroke="#c9d7fa" stroke-width="2"/></g>';
 if(interactive){
 for(const n of bones.filter(n=>!(/Eye|jaw|Toes|Intermediate|Distal|Proximal/.test(n)))){const q=P(n);svg+='<circle class="joint" data-joint="'+n+'" cx="'+q[0]+'" cy="'+q[1]+'" r="'+(n===state.selected?6:3)+'" fill="'+(n===state.selected?'var(--rs-accent)':'#b0bace')+'" opacity=".8"/>';}
 const q=P(state.selected);svg+='<g class="gizmo" data-gizmo="true" transform="translate('+q+')">';
 if(state.mode==='rotate')svg+='<ellipse data-axis="0" rx="41" ry="16" fill="none" stroke="#ee8b87" stroke-width="3" transform="rotate(-35)"/><ellipse data-axis="1" rx="16" ry="41" fill="none" stroke="#86cda9" stroke-width="3" transform="rotate(-20)"/><circle data-axis="2" r="39" fill="none" stroke="#7aa2ff" stroke-width="4"/>';
 else svg+='<g transform="rotate('+(state.axis==='Local'?value(state.selected).r[2]:0)+')"><path data-axis="0" d="M0 0H66l-10 -6m10 6l-10 6" stroke="#ee8b87" stroke-width="4" fill="none"/><path data-axis="1" d="M0 0V-66l-6 10m6 -10l6 10" stroke="#86cda9" stroke-width="4" fill="none"/><path data-axis="2" d="M0 0L-40 40l2 -12m-2 12l12 -2" stroke="#7aa2ff" stroke-width="4" fill="none"/></g>';
 svg+='<circle r="6" fill="var(--rs-accent)" data-axis="2"/></g>';
 }
 return svg;
}
function cameraTransform(){const targets={1:[1,0,0],2:[1.7,-224,-130],3:[3,-640,-140],4:[3,-493,-600],5:[3,-811,-310]};const [z,x,y]=targets[state.camera];return 'translate('+x+' '+y+') scale('+z+')';}
function renderStage(){ let group=$('#stage .rig-body');if(!group){$('#stage').innerHTML='<g class="rig-body"></g>';group=$('#stage .rig-body');}group.style.transform=cameraTransform();group.innerHTML=scene();renderMap();}
function renderMap(){let svg='<g transform="translate(-55 -35) scale(.52)">';for(const c of chains)for(let i=1;i<c.length;i++)svg+='<path d="M'+base[c[i-1]].slice(0,2)+'L'+base[c[i]].slice(0,2)+'" stroke="var(--rs-fg3)" stroke-width="5"/>';for(const n of bones.filter(n=>!(/Eye|jaw|Toes|Intermediate|Distal|Proximal/.test(n)))){const b=base[n];svg+='<circle tabindex="0" role="button" aria-label="'+n+'" class="joint" data-joint="'+n+'" cx="'+b[0]+'" cy="'+b[1]+'" r="9" fill="'+(state.selected===n?'var(--rs-accent)':'var(--rs-fg2)')+'"><title>'+n+'</title></circle>';}$('#rigMap').innerHTML=svg+'</g><text x="110" y="275" text-anchor="middle" fill="var(--rs-fg2)" font-size="11">'+state.selected+'</text>';}
function key(){return state.clip.keys.find(k=>Math.abs(k.t-state.t)<.014);}
function bake(){return {schema:'clip/v2',name:state.clip.name,duration:2.74,loop:state.clip.loop,hips:value('hips').p,pose:Object.fromEntries(Object.entries(state.pose).filter(([n])=>!n.includes(':')).map(([n,v])=>[n,{euler:v.r,translation:v.p}])),prop:{phone:value('prop:phone')},keys:state.clip.keys.map(k=>({t:k.t,locked:k.locked,easing:k.easing,pose:k.pose}))};}
function packet(){return {clip:state.clip.name,time:state.t,selection:state.selected,lockedKeys:state.clip.keys.filter(k=>k.locked).map(k=>k.t),snapshot:state.snapshot,snapshotPNG:state.snapshotPNG||null};}
function render(){
 renderStage();$('#time').textContent=state.t.toFixed(2)+'s';$('#modified').textContent=state.dirty?'· 수정됨':'';$('#saveState').textContent=state.dirty?'● 미확정 포즈':'모든 변경사항 반영됨';$('#selectionLabel').textContent=state.selected+' · '+(state.selected.includes('ik:')?'IK':state.selected.includes('prop:')?'PROP':'FK');$('#boneName').textContent=state.selected;$('.inspector>p').textContent=(state.selected.startsWith('ik:')?'IK effector':state.selected.startsWith('prop:')?'PROP':'FK')+' · 로컬 축 · 드래그로 미세 조정';
 $('#allBones').value=bones.includes(state.selected)?state.selected:'rightHand';
 if(!drag?.field)$('#fields').innerHTML=['회전 / °','이동 / m'].map((label,g)=>'<div class="field-label">'+label+'</div>'+['X','Y','Z'].map((a,i)=>'<label class="field">'+a+'<input aria-label="'+label+' '+a+'" type="range" data-field="'+(g?'p':'r')+'" data-i="'+i+'" min="'+(g?-1:-180)+'" max="'+(g?1:180)+'" step="'+(g?.01:1)+'" value="'+value(state.selected)[g?'p':'r'][i]+'"><input aria-label="'+label+' '+a+' 값" type="number" data-field="'+(g?'p':'r')+'" data-i="'+i+'" step="'+(g?.01:1)+'" value="'+value(state.selected)[g?'p':'r'][i]+'"></label>').join('')).join('');
 $('#json').textContent=JSON.stringify(bake(),null,2);$('#keys').innerHTML=state.clip.keys.map((k,i)=>'<button class="key '+(key()===k?'on':'')+'" data-key="'+i+'" style="left:'+Math.min(98,Math.max(2,k.t/2.74*100))+'%" title="'+k.t.toFixed(2)+'s · '+(k.locked?'Locked':'Unlocked')+'">◆<small>'+k.t.toFixed(2)+(k.locked?' 🔒':'')+'</small></button>').join('');
 $('#playhead').style.left=state.t/2.74*100+'%';$('#keyInfo').textContent=key()?(key().locked?'앵커 잠김':'키 선택됨'):'키 없음 · K로 추가';$('#lock').textContent=key()?.locked?'🔓 고정 해제':'🔒 고정';$('#easing').value=key()?.easing||'Ease-In-Out';$('#auto').textContent='Auto-Key '+(state.auto?'ON':'OFF');$('#auto').classList.toggle('on',state.auto);$('#axis').textContent=state.axis+' 축';
 const data=packet(),chips={clip:'clip: '+data.clip,time:'t = '+data.time.toFixed(2)+'s',selection:'선택: '+data.selection,lockedKeys:'잠금 키: '+data.lockedKeys.map(t=>t.toFixed(2)+'s').join(', ')};if(state.snapshot)chips.snapshot='▦ 4분할 스냅샷 PNG';
 $('#chips').innerHTML=(state.snapshotPNG&&!state.excluded.includes('snapshot')?'<img class="snapshot-thumb" src="'+state.snapshotPNG+'" alt="첨부된 4분할 PNG">':'')+Object.entries(chips).filter(([k])=>!state.excluded.includes(k)).map(([k,v])=>'<button data-chip="'+k+'">'+v+' ×</button>').join('');
 $$('[data-mode]').forEach(b=>b.classList.toggle('on',b.dataset.mode===state.mode));$$('[data-camera]').forEach(b=>b.classList.toggle('on',+b.dataset.camera===state.camera));
 if($('#quadDialog').open)quadRender();
}
function select(n){state.selected=n;render();}
function edit(field,i,v){if(key()?.locked){toast('잠금 앵커입니다. 고정 해제 후 편집하세요.');render();return;}state.pose[state.selected]=clone(value(state.selected));state.pose[state.selected][field][i]=v;state.dirty=true;if(state.auto)commitKey();render();}
function commitKey(){if(key()?.locked){toast('잠금 키는 유지됩니다');return;}let k=key();if(!k){k={t:+state.t.toFixed(2),locked:false,easing:$('#easing').value,pose:{}};state.clip.keys.push(k);}k.pose=clone(state.pose);state.clip.keys.sort((a,b)=>a.t-b.t);state.dirty=false;}
function seek(t){state.t=Math.max(0,Math.min(2.74,+t.toFixed(2)));if(key()?.pose&&Object.keys(key().pose).length)state.pose=clone(key().pose);state.dirty=false;render();}
const actions={
 undo(){if(history.length){future.push(clone(state));state=history.pop();render();}},
 redo(){if(future.length){history.push(clone(state));state=future.pop();render();}},
 prev(){seek([...state.clip.keys].reverse().find(k=>k.t<state.t-.015)?.t??0);},
 next(){seek(state.clip.keys.find(k=>k.t>state.t+.015)?.t??2.74);},
 key(){remember();commitKey();render();},
 lock(){remember();if(!key())commitKey();key().locked=!key().locked;render();},
 duplicate(){remember();const src=clone(key()||{pose:state.pose,easing:'Ease-In-Out'});let t=Math.min(2.74,state.t+.1);while(state.clip.keys.some(k=>Math.abs(k.t-t)<.014)&&t<2.74)t+=.02;if(t>=2.74){toast('복제할 시간 공간이 없습니다');return;}src.t=+t.toFixed(2);src.locked=false;state.clip.keys.push(src);state.clip.keys.sort((a,b)=>a.t-b.t);seek(src.t);},
 delete(){if(key()?.locked){toast('잠금 키는 삭제할 수 없습니다');return;}remember();state.clip.keys=state.clip.keys.filter(k=>k!==key());render();},
 reset(){remember();edit('r',0,0);if(!key()?.locked){state.pose[state.selected]={r:[0,0,0],p:[0,0,0]};render();}},
 resetAll(){if(key()?.locked)return toast('잠금 앵커를 먼저 해제하세요');remember();state.pose={};state.dirty=true;if(state.auto)commitKey();render();},
 copy(){copied=clone(state.pose);toast('포즈 복사됨');},
 paste(){if(key()?.locked)return toast('잠금 앵커를 먼저 해제하세요');if(copied){remember();state.pose=clone(copied);state.dirty=true;if(state.auto)commitKey();render();}},
 mirror(){mirror(false);},flip(){mirror(true);},
 seam(){const first=state.clip.keys[0],last=state.clip.keys.at(-1);if(last.locked)return toast('끝 키가 잠겨 있습니다');remember();last.pose=clone(first.pose);render();toast('첫 키와 끝 키 포즈를 맞췄습니다');}
};
function mirror(flip){if(key()?.locked)return toast('잠금 앵커를 먼저 해제하세요');remember();const old=clone(state.pose);for(const n of bones){if(n.startsWith('left')||(flip&&n.startsWith('right'))){const dest=n.replace(/^left/,'RIGHT').replace(/^right/,'left').replace(/^RIGHT/,'right');const v=old[n]||{r:[0,0,0],p:[0,0,0]};state.pose[dest]={r:[v.r[0],-v.r[1],-v.r[2]],p:[-v.p[0],v.p[1],v.p[2]]};}}state.dirty=true;if(state.auto)commitKey();render();}
function quadRender(){$('#quadHud').textContent=state.clip.name+' · t='+state.t.toFixed(2)+'s · target=(0.06, 1.24, 0.22)';$('#quadViews').innerHTML=[['현재 뷰 · Perspective','perspective'],['정면 · Front Ortho','front'],['측면 · Side Ortho / 깊이 점검','side'],['상단 · Top Ortho','top']].map(([title,view])=>'<div class="quad-view"><span>'+title+'</span><svg viewBox="150 75 340 415">'+(view==='perspective'?'<g transform="'+cameraTransform()+'">'+scene(view,false)+'</g>':scene(view,false))+'</svg></div>').join('');}
function openQuad(){state.playing=false;$('#play').textContent='▶';quadRender();$('#quadDialog').showModal();}
function capturePNG(){
 const canvas=document.createElement('canvas');canvas.width=960;canvas.height=640;const ctx=canvas.getContext('2d');ctx.fillStyle='#16181c';ctx.fillRect(0,0,960,640);
 Promise.all(['perspective','front','side','top'].map((view,i)=>new Promise(resolve=>{
 const img=new Image();img.onload=()=>{ctx.drawImage(img,(i%2)*480,Math.floor(i/2)*320,480,320);ctx.fillStyle='#a2a6ad';ctx.font='14px sans-serif';ctx.fillText(view,16+(i%2)*480,23+Math.floor(i/2)*320);resolve();};img.onerror=resolve;
 const markup='<svg xmlns="http://www.w3.org/2000/svg" viewBox="130 60 380 430">'+scene(view,false).replaceAll('var(--rs-fg3)','#6c707d')+'</svg>';img.src='data:image/svg+xml;charset=utf-8,'+encodeURIComponent(markup);
 }))).then(()=>{state.snapshotPNG=canvas.toDataURL('image/png');render();});
}
function attach(){capturePNG();state.snapshot=true;state.excluded=state.excluded.filter(k=>k!=='snapshot');render();toast('4분할 스냅샷이 인지 패킷에 첨부되었습니다');}
function message(text,human){const el=document.createElement('article');if(human)el.className='human';const label=document.createElement('small');label.textContent=human?'YOU · HUMAN':'STUDIO AI · SIMULATED';const p=document.createElement('p');p.textContent=text;el.append(label,p);$('#chatLog').append(el);$('#chatLog').scrollTop=1e6;}
async function send(text,review=false){const context=packet();for(const k of state.excluded)delete context[k];context.review=review;$('#requestState').textContent='컨텍스트 전달 중…';$('#send').disabled=true;message(text,true);try{const result=await MockAPI.coauthor({message:text,context});if(result.error)throw Error(result.error.message);message(result.data.reply,false);$('#requestState').textContent='응답 완료 · 제안만 표시됨';}catch(e){$('#requestState').textContent=e.message;}finally{$('#send').disabled=false;}}
document.addEventListener('click',e=>{
 const b=e.target.closest('button');if(!b)return;
 if(b.dataset.act)actions[b.dataset.act]?.();if(b.dataset.select)select(b.dataset.select);
 if(b.dataset.mode){state.mode=b.dataset.mode;render();}
 if(b.dataset.camera){state.camera=+b.dataset.camera;render();}
 if(b.dataset.preview){$('#previewTitle').textContent=b.dataset.preview;$('#preview').hidden=false;}
 if(b.dataset.chip){state.excluded.push(b.dataset.chip);render();}
 if(b.dataset.clip)load(b.dataset.clip);
});
$('#rigMap').addEventListener('click',e=>{if(e.target.dataset.joint)select(e.target.dataset.joint);});
$('#rigMap').addEventListener('keydown',e=>{if(e.key==='Enter'&&e.target.dataset.joint)select(e.target.dataset.joint);});
$('#allBones').onchange=e=>select(e.target.value);
$('#fields').addEventListener('change',e=>{if(e.target.dataset.field){remember();edit(e.target.dataset.field,+e.target.dataset.i,+e.target.value);}});
$('#fields').addEventListener('input',e=>{if(e.target.type==='range'){if(!drag){remember();drag={field:true};}edit(e.target.dataset.field,+e.target.dataset.i,+e.target.value);}});
document.addEventListener('pointerup',()=>{const refresh=drag?.field;drag=null;if(refresh)render();});
$('#stage').addEventListener('pointerdown',e=>{
 const g=e.target.closest('[data-gizmo]'),joint=e.target.closest('[data-joint]');
 if(joint&&!g){select(joint.dataset.joint);return;}if(!g)return;
 if(key()?.locked)return toast('잠금 앵커를 먼저 해제하세요');remember();drag={x:e.clientX,y:e.clientY,v:clone(value(state.selected)),axis:+(e.target.dataset.axis??2)};$('#stage').setPointerCapture(e.pointerId);
});
$('#stage').addEventListener('pointermove',e=>{if(!drag||drag.field)return;const f=state.mode==='rotate'?'r':'p';edit(f,drag.axis,+(drag.v[f][drag.axis]+(e.clientX-drag.x-(e.clientY-drag.y))*(f==='r'?.6:.003)).toFixed(2));});
$('#track').addEventListener('pointerdown',e=>{
 const b=e.target.closest('[data-key]'),rect=$('#track').getBoundingClientRect();if(b){seek(state.clip.keys[+b.dataset.key].t);if(key().locked)return toast('잠금 키는 이동할 수 없습니다');remember();drag={key:key()};}else seek((e.clientX-rect.left)/rect.width*2.74);
 $('#track').setPointerCapture(e.pointerId);
});
$('#track').addEventListener('pointermove',e=>{if(!drag?.key)return;const r=$('#track').getBoundingClientRect(),t=+Math.max(.02,Math.min(2.72,(e.clientX-r.left)/r.width*2.74)).toFixed(2);if(state.clip.keys.some(k=>k!==drag.key&&Math.abs(k.t-t)<.02))return;drag.key.t=t;state.t=t;state.clip.keys.sort((a,b)=>a.t-b.t);render();});
$('#easing').onchange=()=>{if(key()?.locked){toast('잠금 키의 이징은 유지됩니다');render();return;}remember();if(key())key().easing=$('#easing').value;render();};
$('#auto').onclick=()=>{state.auto=!state.auto;render();};$('#axis').onclick=()=>{state.axis=state.axis==='Local'?'World':'Local';render();};
$('#grid').onclick=()=>{state.grid=!state.grid;$('#grid').classList.toggle('on',state.grid);renderStage();};
$('#theme').onclick=()=>{const light=document.documentElement.dataset.theme!=='light';document.documentElement.dataset.theme=light?'light':'dark';$('#theme').textContent=light?'☾ 다크':'☀ 라이트';};
$('#quad').onclick=openQuad;$('#closeQuad').onclick=()=>$('#quadDialog').close();$('#attach').onclick=()=>{attach();$('#quadDialog').close();};
$('#previewClose').onclick=()=>$('#preview').hidden=true;$('#restore').onclick=()=>{state.excluded=[];render();};
$('#handoff').onclick=()=>{remember();if(!key())commitKey();key().locked=true;state.excluded=[];attach();send('이 포즈(t='+state.t.toFixed(2)+'s) 고정 + 다음 프레임 생성. 잠금 앵커와 4분할을 유지해 주세요.');};
$('#check').onclick=()=>{attach();openQuad();send('4분할로 관통·손 위치 점검',true);};
$('#send').onclick=()=>{const text=$('#composer').value;$('#composer').value='';send(text);};
$('#play').onclick=()=>{state.playing=!state.playing;$('#play').textContent=state.playing?'Ⅱ':'▶';};
let last=0;function tick(now){const dt=Math.min(.05,(now-last)/1000);last=now;if(state.playing&&state.clip){let t=state.t+dt*parseFloat($('#speed').value);if(t>2.2)t=.85;seek(t);}requestAnimationFrame(tick);}requestAnimationFrame(tick);
document.addEventListener('keydown',e=>{if(/INPUT|TEXTAREA|SELECT/.test(e.target.tagName))return;const k=e.key.toLowerCase();if(e.ctrlKey||e.metaKey){if(k==='z'){e.preventDefault();actions[e.shiftKey?'redo':'undo']();}return;}if(k===' '){e.preventDefault();$('#play').click();}else if('12345'.includes(k)){state.camera=+k;render();}else if(k==='w'||k==='e'){state.mode=k==='w'?'translate':'rotate';render();}else if(k==='k')actions.key();else if(k==='r')actions.reset();else if(k==='m')actions.mirror();else if(k===',')actions.prev();else if(k==='.')actions.next();else if(k==='p'){$('#previewTitle').textContent='전신 핀 · Pin-and-Pull';$('#preview').hidden=false;}});
async function load(name){const result=await MockAPI.loadClip({name});state.clip=result.data;state.t=.85;state.pose={rightHand:{r:[-18,12,28],p:[0,0,0]}};state.clip.keys.forEach(k=>k.pose=clone(state.pose));state.dirty=false;$('#clips').innerHTML=['phone_check','idle','laptop_work'].map(n=>'<button data-clip="'+n+'" class="'+(n===name?'on':'')+'">'+(n===name?'◉ ':'▷ ')+n+(n==='laptop_work'?' <small>sentinel</small>':'')+'</button>').join('');render();}
$('#cameras').innerHTML=['전신','상반신','얼굴','왼손','오른손'].map((n,i)=>'<button data-camera="'+(i+1)+'">'+(i+1)+' '+n+'</button>').join('');
$('#allBones').innerHTML=bones.map(n=>'<option>'+n+'</option>').join('');
$('#ruler').innerHTML=['0.00','.45','.85','1.50','2.20','2.74'].map(t=>'<span>'+t+'</span>').join('');
window.studio={get state(){return state;},bake,actions,select,seek,edit,openQuad,packet};
load('phone_check');
})();
