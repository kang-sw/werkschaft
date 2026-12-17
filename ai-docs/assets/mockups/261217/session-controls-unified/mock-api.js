/* In-memory transport adapter. No storage, network or UI dependencies.
   rev is the mock reconciliation envelope; production whiteboard replies also
   expose whiteboard_only_rev. Router is a proposed extension field. */
(function(g){
const blank=()=>({whiteboard_only:false,whiteboard_sidecar:false,user_input_router:false,dashboard_control_access:false,conv_history_access:false,ext_chat_access:[],computer_use_access:false,hiring:false});
let rev=0,live=blank(),defaults=blank(),busy=false,root=true,fail=false;
const listeners=new Set(),log=[];
const copy=x=>JSON.parse(JSON.stringify(x));
function snapshot(){return {rev,session:copy(live),newSessionDefaults:copy(defaults),busy,root,log:copy(log)};}
function emit(){listeners.forEach(f=>f(snapshot()));}
function error(status,message){return {ok:false,status,rev,error:{message}};}
async function request(method,path,body={}){
await Promise.resolve();
let result;
if(fail){fail=false;result=error(503,'일시적으로 연결할 수 없습니다. 다시 시도해 주세요.');}
else if(method!=='POST')result=error(405,'지원하지 않는 요청입니다.');
else if(path==='/agents/leads'){
defaults=blank();for(const k of ['whiteboard_only','whiteboard_sidecar','user_input_router'])defaults[k]=!!body[k];
rev++;result={ok:true,status:201,rev,data:{id:'preview-'+rev,...copy(body)}};
}else{
let patch={};
if(path==='/s/preview/whiteboard-only')patch.whiteboard_only=!!body.whiteboard_only;
else if(path==='/agents/lead/settings/dashboard-control')patch.dashboard_control_access=!!body.dashboard_control_access;
else if(path==='/s/preview/hiring'){if(!root)result=error(403,'루트 리드에서만 변경할 수 있습니다.');else patch.hiring=!!body.enabled;}
else if(path==='/agents/lead/settings'){
if('whiteboard_sidecar' in body && busy)result=error(409,'세션이 유휴 상태일 때만 전환 가능');
else if(body.whiteboard_sidecar && !live.whiteboard_only)result=error(409,'화이트보드 전용을 먼저 켜 주세요.');
else for(const k of ['whiteboard_sidecar','user_input_router','conv_history_access','ext_chat_access','computer_use_access'])if(k in body)patch[k]=copy(body[k]);
}else result=error(404,'요청 경로를 찾을 수 없습니다.');
if(!result){Object.assign(live,patch);rev++;result={ok:true,status:200,rev,whiteboard_only:live.whiteboard_only,whiteboard_only_rev:rev,data:copy(live)};}
}
log.unshift({method,path,body:copy(body),status:result.status,rev:result.rev});log.splice(8);emit();return result;
}
g.MockAPI={request,snapshot,subscribe(f){listeners.add(f);return()=>listeners.delete(f);},setBusy(v){busy=v;emit();},setRoot(v){root=v;emit();},failNext(){fail=true;},reset(){live=blank();defaults=blank();busy=false;root=true;rev++;log.length=0;emit();}};
})(globalThis);
